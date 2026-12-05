package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"

	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// The original project, Ben1991/hvv-anzeiger, wrote its configuration in
// schema 1 up to its last release, 3.0.1. Schema 1 is the current schema with
// seven more settings for a display wired to the machine that runs the
// program. This file is the only part of the program that knows that format.

// originalSchema is the schema version of the original project's backups.
const originalSchema = 1

// backupFormat marks an exported backup, of the original project and of this
// one.
const backupFormat = "hvv-anzeiger-config"

// byteOrderMark may precede a document that an editor saved as UTF-8.
const byteOrderMark = "\xef\xbb\xbf"

// A removedSetting is a display setting of the original project that the
// current schema does not have.
type removedSetting struct {
	name string
	// preset is the JSON text of the value the setting had unless someone
	// changed it.
	preset string
}

// removedSettings are the settings of the wired display, in the order in
// which the original project wrote them.
var removedSettings = []removedSetting{
	{name: "spi_port", preset: "0"},
	{name: "spi_device", preset: "0"},
	{name: "gpio_dc", preset: "24"},
	{name: "gpio_reset", preset: "25"},
	{name: "rotate", preset: "0"},
	{name: "bus_speed_hz", preset: "16000000"},
	{name: "bgr", preset: "false"},
}

// convertCommand implements "config-convert": it turns a configuration file
// or an exported backup of the original project into the current format. It
// neither reads nor changes the active configuration.
type convertCommand struct {
	env env

	file   string
	output string
}

func (*convertCommand) Name() string { return "config-convert" }

func (*convertCommand) Synopsis() string {
	return "Konfiguration des ursprünglichen Projekts umwandeln"
}

func (*convertCommand) Usage() string {
	return `config-convert --file <Datei> [--output <Datei>]
  Wandelt eine Konfigurationsdatei oder exportierte Sicherung des
  ursprünglichen Projekts Ben1991/hvv-anzeiger (Schema 1) in das aktuelle
  Format um. Aus einer Konfigurationsdatei wird eine Konfigurationsdatei, aus
  einer Sicherung eine Sicherung für config-preview und config-apply. Die
  Einstellungen für ein direkt angeschlossenes Display (spi_port, spi_device,
  gpio_dc, gpio_reset, rotate, bus_speed_hz, bgr) entfallen; war eine davon
  geändert, nennt die Fehlerausgabe sie. Mit --output entsteht eine neue
  Datei, die nur ihr Eigentümer lesen kann; eine vorhandene Datei wird nie
  überschrieben. Die aktive Konfiguration bleibt unverändert.
`
}

func (c *convertCommand) SetFlags(f *flag.FlagSet) {
	f.StringVar(&c.file, "file", "", "Konfigurationsdatei oder exportierte Sicherung des ursprünglichen Projekts")
	f.StringVar(&c.output, "output", "", "neue Datei für das Ergebnis; ohne Angabe Standardausgabe")
}

func (c *convertCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	if c.file == "" {
		return c.env.usageError("--file ist erforderlich")
	}
	converted, changed, err := c.convertFile()
	if err != nil {
		return c.failure(err)
	}
	if c.output == "" {
		if _, err := c.env.stdout.Write(converted); err != nil {
			return c.env.outputFailure(err)
		}
	} else if err := writeNewFile(c.output, converted); err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = rejectf("%s existiert bereits; vorhandene Dateien werden nie überschrieben", c.output)
		}
		return c.failure(err)
	}
	for _, setting := range changed {
		fmt.Fprintf(c.env.stderr, "Nicht übernommen: %s\n", setting)
	}
	return subcommands.ExitSuccess
}

// failure prints why nothing was converted and returns the exit status for
// it.
func (c *convertCommand) failure(err error) subcommands.ExitStatus {
	fmt.Fprintf(c.env.stderr, "Nicht umgewandelt: %v\n", err)
	return exitRejected
}

// convertFile returns what [convert] makes of the file to convert. Its errors
// carry a German message for the person running the command.
func (c *convertCommand) convertFile() (converted []byte, changed []string, err error) {
	data, err := readLimited(c.file, config.MaxBytes)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, rejectf("Datei nicht gefunden: %s", c.file)
	}
	if err != nil {
		return nil, nil, err
	}
	return convert(data)
}

// convert returns the document of the original project in data in the
// current schema: a configuration file as a configuration file, an exported
// backup as an exported backup. changed lists the removed settings that were
// not at their preset, each as "display.<name> = <value>".
//
// Apart from the removed settings the result went through the same strict
// checks as a configuration that the settings page submits. Only the objects
// that are taken apart here, the document itself, the configuration inside a
// backup and the section "display", may name a member twice; the last one
// then counts.
func convert(data []byte) (converted []byte, changed []string, err error) {
	var document map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte(byteOrderMark)), &document); err != nil {
		return nil, nil, rejectf("Datei enthält kein JSON-Objekt")
	}
	_, hasFormat := document["format"]
	_, hasVersion := document["schema_version"]
	isBackup := hasFormat || hasVersion
	if isBackup {
		if document, err = backupSettings(document); err != nil {
			return nil, nil, err
		}
	}
	changed, err = dropRemovedSettings(document)
	if err != nil {
		return nil, nil, err
	}
	current, err := json.Marshal(document)
	if err != nil {
		return nil, nil, err
	}
	settings, err := config.Parse(current)
	if err != nil {
		return nil, nil, err
	}
	if isBackup {
		converted, err = config.Export(settings)
	} else {
		converted, err = config.Encode(settings)
	}
	if err != nil {
		return nil, nil, err
	}
	return converted, changed, nil
}

// backupSettings returns the configuration inside an exported backup of the
// original project.
func backupSettings(backup map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	const unsupported = "Keine unterstützte HVV-Konfigurationssicherung"
	var format string
	if err := json.Unmarshal(backup["format"], &format); err != nil || format != backupFormat || len(backup) != 3 {
		return nil, rejectf(unsupported)
	}
	var version int
	if err := json.Unmarshal(backup["schema_version"], &version); err != nil {
		// Not a whole number; no schema has such a version.
		version = 0
	}
	switch {
	case version > originalSchema && version <= config.CurrentSchemaVersion:
		return nil, rejectf("Sicherung hat bereits Schema %d; config-preview und config-apply lesen sie ohne Umwandlung", version)
	case version != originalSchema:
		return nil, rejectf("Unbekanntes Sicherungsschema; umgewandelt wird nur Schema %d", originalSchema)
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(backup["config"], &settings); err != nil {
		return nil, rejectf(unsupported)
	}
	return settings, nil
}

// dropRemovedSettings deletes the removed settings from the section
// "display" of document and returns those that were not at their preset,
// each as "display.<name> = <value>".
func dropRemovedSettings(document map[string]json.RawMessage) ([]string, error) {
	var display map[string]json.RawMessage
	if err := json.Unmarshal(document["display"], &display); err != nil || display == nil {
		// There is no section to take the settings from. The strict reader
		// says what is wrong with the document.
		return nil, nil
	}
	var changed []string
	for _, setting := range removedSettings {
		value, ok := display[setting.name]
		if !ok {
			continue
		}
		delete(display, setting.name)
		if string(value) != setting.preset {
			changed = append(changed, fmt.Sprintf("display.%s = %s", setting.name, value))
		}
	}
	section, err := json.Marshal(display)
	if err != nil {
		return nil, err
	}
	document["display"] = section
	return changed, nil
}
