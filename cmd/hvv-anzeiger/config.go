package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// defaultConfig is the configuration file when neither the flag nor
// HVV_CONFIG says otherwise.
const defaultConfig = "config.json"

// An activeFile is the --config flag that the configuration commands share.
type activeFile struct {
	path string
}

func (a *activeFile) setFlag(f *flag.FlagSet, e env) {
	path := e.getenv("HVV_CONFIG")
	if path == "" {
		path = defaultConfig
	}
	f.StringVar(&a.path, "config", path, "Pfad der aktiven Konfigurationsdatei (Vorgabe aus HVV_CONFIG)")
}

// store returns the store that guards the active file.
func (a *activeFile) store(e env) (*config.Store, error) {
	return config.NewStore(a.path, config.StoreOptions{ProducerVersion: version, Logger: e.log})
}

// A candidateSource is the pair of flags that names the configuration to
// preview or apply: a backup file or a private backup of the store.
type candidateSource struct {
	file     string
	backupID string
}

func (s *candidateSource) setFlags(f *flag.FlagSet) {
	f.StringVar(&s.file, "file", "", "exportierte Sicherungsdatei")
	f.StringVar(&s.backupID, "backup_id", "", "Name einer internen Sicherung, siehe config-backups")
}

// valid reports whether exactly one of the two flags is set.
func (s *candidateSource) valid() bool {
	return (s.file == "") != (s.backupID == "")
}

// read returns the configuration the flags name.
func (s *candidateSource) read(store *config.Store) (*config.Config, error) {
	if s.file != "" {
		return config.ImportFile(s.file)
	}
	return store.BackupCandidate(s.backupID)
}

// configFailure prints why a configuration command did not succeed and
// returns the exit status for it: 3 if the configuration changed or is being
// changed by someone else, otherwise 2.
func (e env) configFailure(err error) subcommands.ExitStatus {
	var rejection *config.ValidationError
	isRejection := errors.As(err, &rejection)
	switch {
	case errors.Is(err, config.ErrConflict):
		fmt.Fprintf(e.stderr, "Konflikt: %v\n", err)
		return exitConflict
	case isRejection:
		fmt.Fprintf(e.stderr, "Nicht angewendet: %s\n", rejection.Message)
		return exitRejected
	}
	fmt.Fprintf(e.stderr, "Dateizugriff fehlgeschlagen; aktive Konfiguration bleibt erhalten (%v)\n", err)
	return exitRejected
}

// outputFailure prints that the result of a command could not be written to
// standard output and returns the exit status for it. What the command did
// before stays done.
func (e env) outputFailure(err error) subcommands.ExitStatus {
	fmt.Fprintf(e.stderr, "Ausgabe fehlgeschlagen: %v\n", err)
	return exitRejected
}

// exportCommand implements "config-export".
type exportCommand struct {
	env env

	active   activeFile
	output   string
	backupID string
}

func (*exportCommand) Name() string { return "config-export" }

func (*exportCommand) Synopsis() string {
	return "Konfiguration als Sicherungsdatei ohne Zugangsdaten ausgeben"
}

func (*exportCommand) Usage() string {
	return `config-export [--config <Datei>] [--backup_id <Name>] [--output <Datei>]
  Gibt die aktive Konfiguration oder eine interne Sicherung als Sicherungsdatei
  aus. Mit --output entsteht eine neue Datei, die nur ihr Eigentümer lesen
  kann; eine vorhandene Datei wird nie überschrieben.
`
}

func (c *exportCommand) SetFlags(f *flag.FlagSet) {
	c.active.setFlag(f, c.env)
	f.StringVar(&c.output, "output", "", "neue Datei für die Sicherung; ohne Angabe Standardausgabe")
	f.StringVar(&c.backupID, "backup_id", "", "interne Sicherung statt der aktiven Konfiguration exportieren")
}

func (c *exportCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	payload, err := c.export()
	if err != nil {
		return c.env.configFailure(err)
	}
	if c.output == "" {
		if _, err := c.env.stdout.Write(payload); err != nil {
			return c.env.outputFailure(err)
		}
		return subcommands.ExitSuccess
	}
	if err := writeNewFile(c.output, payload); err != nil {
		return c.env.configFailure(err)
	}
	return subcommands.ExitSuccess
}

func (c *exportCommand) export() ([]byte, error) {
	store, err := c.active.store(c.env)
	if err != nil {
		return nil, err
	}
	var selected *config.Config
	if c.backupID != "" {
		selected, err = store.BackupCandidate(c.backupID)
	} else {
		selected, _, err = store.Current()
	}
	if err != nil {
		return nil, err
	}
	return config.Export(selected)
}

// writeNewFile creates the file at path with content, readable by its owner
// only. It fails if anything exists at path, so that an export never
// replaces another file.
func writeNewFile(path string, content []byte) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			// An incomplete export must not look like a backup.
			os.Remove(path)
		}
	}()
	if _, err := file.Write(content); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// backupsCommand implements "config-backups".
type backupsCommand struct {
	env env

	active activeFile
}

func (*backupsCommand) Name() string { return "config-backups" }

func (*backupsCommand) Synopsis() string {
	return "interne Sicherungen auflisten, neueste zuerst"
}

func (*backupsCommand) Usage() string {
	return `config-backups [--config <Datei>]
  Gibt die Namen der internen Sicherungen als JSON-Liste aus, neueste zuerst.
`
}

func (c *backupsCommand) SetFlags(f *flag.FlagSet) { c.active.setFlag(f, c.env) }

func (c *backupsCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	store, err := c.active.store(c.env)
	if err != nil {
		return c.env.configFailure(err)
	}
	names, err := store.Backups()
	if err != nil {
		return c.env.configFailure(err)
	}
	if names == nil {
		// Print an empty list as [], not as null.
		names = []string{}
	}
	if err := writeJSON(c.env.stdout, names, ""); err != nil {
		return c.env.outputFailure(err)
	}
	return subcommands.ExitSuccess
}

// writeJSON prints v as JSON followed by a line break. With an empty indent
// the value takes one line; otherwise nested values are indented by it.
// Characters such as "<" are written as they are, not as escape sequences.
func writeJSON(w io.Writer, v any, indent string) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	return encoder.Encode(v)
}

// backupCommand implements "config-backup".
type backupCommand struct {
	env env

	active activeFile
}

func (*backupCommand) Name() string { return "config-backup" }

func (*backupCommand) Synopsis() string {
	return "aktive Konfiguration als interne Sicherung ablegen"
}

func (*backupCommand) Usage() string {
	return `config-backup [--config <Datei>]
  Legt eine interne Sicherung der aktiven Konfiguration an und gibt ihren
  Namen aus.
`
}

func (c *backupCommand) SetFlags(f *flag.FlagSet) { c.active.setFlag(f, c.env) }

func (c *backupCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	store, err := c.active.store(c.env)
	if err != nil {
		return c.env.configFailure(err)
	}
	name, err := store.Backup()
	if err != nil {
		return c.env.configFailure(err)
	}
	if _, err := fmt.Fprintln(c.env.stdout, name); err != nil {
		return c.env.outputFailure(err)
	}
	return subcommands.ExitSuccess
}

// previewCommand implements "config-preview".
type previewCommand struct {
	env env

	active activeFile
	source candidateSource
}

func (*previewCommand) Name() string { return "config-preview" }

func (*previewCommand) Synopsis() string {
	return "zeigen, was eine Sicherung an der Konfiguration ändern würde"
}

func (*previewCommand) Usage() string {
	return `config-preview [--config <Datei>] (--file <Datei> | --backup_id <Name>)
  Vergleicht eine Sicherung mit der aktiven Konfiguration, ohne etwas zu
  schreiben. Die Ausgabe nennt base_revision und candidate_revision für
  config-apply und die Änderungen (changes).
`
}

func (c *previewCommand) SetFlags(f *flag.FlagSet) {
	c.active.setFlag(f, c.env)
	c.source.setFlags(f)
}

// previewOutput is what config-preview prints.
type previewOutput struct {
	BaseRevision      string          `json:"base_revision"`
	CandidateRevision string          `json:"candidate_revision"`
	CurrentInvalid    bool            `json:"current_invalid"`
	Changes           []config.Change `json:"changes"`
}

func (c *previewCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	if !c.source.valid() {
		return c.env.usageError("Genau eine Quelle angeben: --file oder --backup_id")
	}
	output, err := c.preview()
	if err != nil {
		return c.env.configFailure(err)
	}
	if err := writeJSON(c.env.stdout, output, "  "); err != nil {
		return c.env.outputFailure(err)
	}
	return subcommands.ExitSuccess
}

func (c *previewCommand) preview() (previewOutput, error) {
	store, err := c.active.store(c.env)
	if err != nil {
		return previewOutput{}, err
	}
	candidate, err := c.source.read(store)
	if err != nil {
		return previewOutput{}, err
	}
	preview, err := store.Preview(candidate)
	if err != nil {
		return previewOutput{}, err
	}
	output := previewOutput{
		BaseRevision:      preview.BaseRevision,
		CandidateRevision: preview.CandidateRevision,
		CurrentInvalid:    preview.CurrentInvalid,
		// The list is printed as [], never as null.
		Changes: []config.Change{},
	}
	output.Changes = append(output.Changes, preview.Changes...)
	return output, nil
}

// applyCommand implements "config-apply".
type applyCommand struct {
	env env

	active            activeFile
	source            candidateSource
	baseRevision      string
	candidateRevision string
	confirm           bool
}

func (*applyCommand) Name() string { return "config-apply" }

func (*applyCommand) Synopsis() string {
	return "geprüfte Sicherung als aktive Konfiguration übernehmen"
}

func (*applyCommand) Usage() string {
	return `config-apply [--config <Datei>] (--file <Datei> | --backup_id <Name>)
    --base_revision <Wert> --candidate_revision <Wert> --confirm
  Übernimmt eine Sicherung, wenn die aktive Konfiguration und die Sicherung
  noch den Revisionen aus config-preview entsprechen. Vorher wird die aktive
  Konfiguration intern gesichert; die Ausgabe nennt diese Sicherung.
`
}

func (c *applyCommand) SetFlags(f *flag.FlagSet) {
	c.active.setFlag(f, c.env)
	c.source.setFlags(f)
	f.StringVar(&c.baseRevision, "base_revision", "", "base_revision aus config-preview")
	f.StringVar(&c.candidateRevision, "candidate_revision", "", "candidate_revision aus config-preview")
	f.BoolVar(&c.confirm, "confirm", false, "die geprüften Änderungen ausdrücklich bestätigen")
}

func (c *applyCommand) Execute(_ context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	if !c.source.valid() {
		return c.env.usageError("Genau eine Quelle angeben: --file oder --backup_id")
	}
	if c.baseRevision == "" || c.candidateRevision == "" {
		return c.env.usageError("--base_revision und --candidate_revision aus config-preview sind erforderlich")
	}

	store, err := c.active.store(c.env)
	if err != nil {
		return c.env.configFailure(err)
	}
	candidate, err := c.source.read(store)
	if err != nil {
		return c.env.configFailure(err)
	}
	if !c.confirm {
		fmt.Fprintln(c.env.stderr, "Nicht angewendet: Anwenden benötigt --confirm nach geprüfter Vorschau")
		return exitRejected
	}
	encoded, err := config.Encode(candidate)
	if err != nil {
		return c.env.configFailure(err)
	}
	if config.Revision(encoded) != c.candidateRevision {
		fmt.Fprintln(c.env.stderr, "Konflikt: Importdatei wurde seit der Vorschau verändert")
		return exitConflict
	}
	backup, err := store.Apply(candidate, c.baseRevision)
	if err != nil {
		return c.env.configFailure(err)
	}
	var output applyOutput
	if backup != "" {
		output.Backup = &backup
	}
	if err := writeJSON(c.env.stdout, output, ""); err != nil {
		return c.env.outputFailure(err)
	}
	return subcommands.ExitSuccess
}

// applyOutput is what config-apply prints.
type applyOutput struct {
	// Backup names the private backup of the replaced content. It is null
	// if the file already had the applied content and nothing was written.
	Backup *string `json:"backup"`
}
