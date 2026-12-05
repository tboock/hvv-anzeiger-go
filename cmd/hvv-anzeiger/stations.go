package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// stationsCommand implements "config-stations": it replaces the stations of
// the configuration and leaves every other setting as it is.
type stationsCommand struct {
	env env

	active       activeFile
	stationsFile string
	write        bool
}

func (*stationsCommand) Name() string { return "config-stations" }

func (*stationsCommand) Synopsis() string {
	return "Haltestellen der Konfiguration ersetzen"
}

func (*stationsCommand) Usage() string {
	return `config-stations [--config <Datei>] --stations_file <Datei> [--write]
  Ersetzt die Haltestellen durch die aus der JSON-Datei, einem Array von
  Haltestellen oder einem Objekt mit dem Feld "stations", und prüft die
  vollständige Konfiguration. Ohne --write wird das Ergebnis nur ausgegeben.
  Mit --write wird es geschrieben und die bisherige Konfiguration vorher
  intern gesichert.
`
}

func (c *stationsCommand) SetFlags(f *flag.FlagSet) {
	c.active.setFlag(f, c.env)
	f.StringVar(&c.stationsFile, "stations_file", "", "JSON-Datei mit den neuen Haltestellen")
	f.BoolVar(&c.write, "write", false, "geprüfte Konfiguration schreiben und die bisherige vorher sichern")
}

func (c *stationsCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	if c.stationsFile == "" {
		return c.env.usageError("--stations_file ist erforderlich")
	}
	result, err := c.replace()
	if err != nil {
		fmt.Fprintf(c.env.stderr, "Fehler: %v\n", err)
		if errors.Is(err, config.ErrConflict) {
			return exitConflict
		}
		return exitRejected
	}
	if _, err := io.WriteString(c.env.stdout, result); err != nil {
		return c.env.outputFailure(err)
	}
	return subcommands.ExitSuccess
}

// replace builds the configuration with the new stations and returns what to
// print: the configuration itself, or what was written. Its errors carry a
// German message for the person running the command.
func (c *stationsCommand) replace() (string, error) {
	store, err := c.active.store(c.env)
	if err != nil {
		return "", err
	}
	// The revision ties the change to the content it was derived from.
	current, revision, err := store.Current()
	if errors.Is(err, fs.ErrNotExist) {
		return "", rejectf("Datei nicht gefunden: %s", c.active.path)
	}
	if err != nil {
		return "", err
	}
	stations, err := readStations(c.stationsFile)
	if err != nil {
		return "", err
	}
	candidate, err := withStations(current, stations)
	if err != nil {
		return "", err
	}
	if !c.write {
		encoded, err := config.Encode(candidate)
		if err != nil {
			return "", err
		}
		return string(encoded), nil
	}
	backup, err := store.Apply(candidate, revision)
	if err != nil {
		return "", err
	}
	if backup == "" {
		return "Konfiguration unverändert.\n", nil
	}
	return fmt.Sprintf("Konfiguration aktualisiert. Sicherung: %s\n", filepath.Join(store.BackupDir(), backup)), nil
}

// readStations returns the JSON array of stations in the file at path. The
// file holds either that array or an object whose field "stations" does.
// The stations themselves are checked later, as part of a configuration.
func readStations(path string) (json.RawMessage, error) {
	data, err := readLimited(path, config.MaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, rejectf("Datei nicht gefunden: %s", path)
	}
	if err != nil {
		return nil, err
	}
	var document json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, rejectf("Ungültiges JSON in %s: %v", path, err)
	}

	const shape = "Die Haltestellendatei muss ein nicht leeres JSON-Array oder " +
		"ein Objekt mit einem nicht leeren Feld 'stations' enthalten."
	if kind(document) == '{' {
		// Decoding into a map keeps the field name case-sensitive.
		var object map[string]json.RawMessage
		if err := json.Unmarshal(document, &object); err != nil {
			return nil, rejectf(shape)
		}
		document = object["stations"]
	}
	if kind(document) != '[' {
		return nil, rejectf(shape)
	}
	var stations []json.RawMessage
	if err := json.Unmarshal(document, &stations); err != nil || len(stations) == 0 {
		return nil, rejectf(shape)
	}
	for _, station := range stations {
		if kind(station) != '{' {
			return nil, rejectf("Jede Haltestelle muss ein JSON-Objekt sein.")
		}
	}
	return document, nil
}

// An inputError tells the person running a command, in German, why the
// command did not accept its input. Its text is printed as it is.
type inputError struct {
	message string
	// cause is the error that message explains, if any.
	cause error
}

func (e *inputError) Error() string { return e.message }
func (e *inputError) Unwrap() error { return e.cause }

// rejectf returns an inputError with a formatted message.
func rejectf(format string, args ...any) error {
	return &inputError{message: fmt.Sprintf(format, args...)}
}

// kind returns the first significant byte of a JSON value, which tells its
// type: '{' for an object, '[' for an array. It returns 0 for no value.
func kind(value json.RawMessage) byte {
	value = bytes.TrimLeft(value, " \t\r\n")
	if len(value) == 0 {
		return 0
	}
	return value[0]
}

// withStations returns current with its stations replaced by the JSON array
// stations. The result went through the same strict checks as a
// configuration that the settings page submits.
func withStations(current *config.Config, stations json.RawMessage) (*config.Config, error) {
	encoded, err := config.Encode(current)
	if err != nil {
		return nil, err
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &document); err != nil {
		return nil, err
	}
	document["stations"] = stations
	combined, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	candidate, err := config.Parse(combined)
	if err != nil {
		return nil, &inputError{message: "Konfiguration ist ungültig: " + err.Error(), cause: err}
	}
	return candidate, nil
}

// readLimited returns the content of the file at path, which may be a
// symbolic link. It fails if the file holds more than limit bytes.
func readLimited(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s ist größer als %d KiB", path, limit/1024)
	}
	return data, nil
}
