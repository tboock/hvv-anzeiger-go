package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// accessFailure is how the configuration commands report a file they could
// not read or write. The cause follows in parentheses.
const accessFailure = "Dateizugriff fehlgeschlagen; aktive Konfiguration bleibt erhalten (…"

func TestExportPrintsBackupFile(t *testing.T) {
	tests := []struct {
		name   string
		active string // content of config.json
		want   string
	}{
		{name: "file as the commands write it", active: configFile(15), want: backupFile(15)},
		{name: "file written by hand", active: handwrittenConfig, want: backupFile(15)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			workIn(t, map[string]string{"config.json": test.active})

			got := invoke(nil, "config-export")

			if diff := cmp.Diff(result{Stdout: test.want}, got); diff != "" {
				t.Errorf("config-export (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExportOfPrivateBackup(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	saveBackupAs(t, dir, olderBackup)
	// The active configuration has changed since the backup was made.
	writeFiles(t, dir, map[string]string{"config.json": configFile(30)})

	got := invoke(nil, "config-export", "--backup_id", olderBackup)

	if diff := cmp.Diff(result{Stdout: backupFile(15)}, got); diff != "" {
		t.Errorf("config-export --backup_id %s (-want +got):\n%s", olderBackup, diff)
	}
}

func TestExportCreatesPrivateFileAndNeverOverwrites(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	path := filepath.Join(dir, "new.json")

	created := invoke(nil, "config-export", "--output", "new.json")

	if diff := cmp.Diff(result{}, created); diff != "" {
		t.Errorf("config-export --output new.json (-want +got):\n%s", diff)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if diff := cmp.Diff(backupFile(15), string(content)); diff != "" {
		t.Errorf("exported file (-want +got):\n%s", diff)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("mode of the exported file = %v, want %v", got, want)
	}

	// The file stays as it is, also when there is something else to export.
	writeFiles(t, dir, map[string]string{"config.json": configFile(30)})
	again := invoke(nil, "config-export", "--output", "new.json")
	if again.Status != int(exitRejected) || again.Stdout != "" || !sameMessage(again.Stderr, accessFailure) {
		t.Errorf("second export to the same file = %+v, want status %d and the message %q", again, exitRejected, accessFailure)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if string(after) != backupFile(15) {
		t.Errorf("second export changed the existing file:\n%s", after)
	}
}

func TestBackupsListsNewestFirst(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})

	none := invoke(nil, "config-backups")
	if diff := cmp.Diff(result{Stdout: "[]\n"}, none); diff != "" {
		t.Errorf("config-backups before the first backup (-want +got):\n%s", diff)
	}

	saveBackupAs(t, dir, newerBackup)
	saveBackupAs(t, dir, olderBackup)
	got := invoke(nil, "config-backups")
	want := result{Stdout: `["backup-20260102T000000000000Z-111111111111.json","backup-20260101T000000000000Z-000000000000.json"]` + "\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config-backups with two backups (-want +got):\n%s", diff)
	}
}

func TestBackupsWithoutConfigurationFile(t *testing.T) {
	workIn(t, nil)

	got := invoke(nil, "config-backups")

	if diff := cmp.Diff(result{Stdout: "[]\n"}, got); diff != "" {
		t.Errorf("config-backups (-want +got):\n%s", diff)
	}
}

func TestBackupSavesActiveConfiguration(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": handwrittenConfig})

	got := invoke(nil, "config-backup")

	want := result{Stdout: "<backup>\n"}
	if diff := cmp.Diff(want, result{Status: got.Status, Stdout: withoutBackupNames(got.Stdout), Stderr: got.Stderr}); diff != "" {
		t.Errorf("config-backup (-want +got):\n%s", diff)
	}
	name := strings.TrimSuffix(got.Stdout, "\n")
	names, err := privateBackups(dir)
	if err != nil || len(names) != 1 || names[0] != name {
		t.Errorf("private backups = %v (error %v), want only %q, which config-backup printed", names, err, name)
	}
	exported := invoke(nil, "config-export", "--backup_id", name)
	if diff := cmp.Diff(result{Stdout: backupFile(15)}, exported); diff != "" {
		t.Errorf("config-export --backup_id %s (-want +got):\n%s", name, diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if string(active) != handwrittenConfig {
		t.Errorf("config-backup changed the active configuration:\n%s", active)
	}
}

// previewLayout is what config-preview prints. Its verbs stand for the
// revision of the active file, the revision of the candidate and the list of
// changes.
const previewLayout = `{
  "base_revision": %q,
  "candidate_revision": %q,
  "current_invalid": false,
  "changes": %s
}
`

// previewOf decodes the output of config-preview.
func previewOf(output string) (previewOutput, error) {
	var preview previewOutput
	err := json.Unmarshal([]byte(output), &preview)
	return preview, err
}

func TestPreviewOfBackupFile(t *testing.T) {
	const refreshRaised = `[
    {
      "field": "api.refresh_seconds",
      "before": 15,
      "after": 30
    }
  ]`
	tests := []struct {
		name   string
		active string // content of config.json
		file   string // content of the backup file
		// candidate is the configuration file that the backup would become.
		// candidate_revision identifies it.
		candidate   string
		wantChanges string // the list "changes" as it is printed
	}{
		{
			name:        "one setting differs",
			active:      configFile(15),
			file:        backupFile(30),
			candidate:   configFile(30),
			wantChanges: refreshRaised,
		},
		{
			name:        "nothing differs",
			active:      configFile(15),
			file:        backupFile(15),
			candidate:   configFile(15),
			wantChanges: "[]",
		},
		{
			name:        "active file written by hand",
			active:      handwrittenConfig,
			file:        backupFile(30),
			candidate:   configFile(30),
			wantChanges: refreshRaised,
		},
		{
			name:        "backup written by hand",
			active:      configFile(15),
			file:        `{"format": "hvv-anzeiger-config", "schema_version": 2, "config": ` + handwrittenConfig + `}`,
			candidate:   configFile(15),
			wantChanges: "[]",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := workIn(t, map[string]string{"config.json": test.active, "candidate.json": test.file})

			got := invoke(nil, "config-preview", "--file", "candidate.json")

			want := result{Stdout: fmt.Sprintf(previewLayout,
				config.Revision([]byte(test.active)), config.Revision([]byte(test.candidate)), test.wantChanges)}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("config-preview --file candidate.json (-want +got):\n%s", diff)
			}
			active, err := os.ReadFile(filepath.Join(dir, "config.json"))
			if err != nil {
				t.Fatalf("os.ReadFile(config.json) = %v", err)
			}
			if string(active) != test.active {
				t.Errorf("config-preview changed the active configuration:\n%s", active)
			}
			if names, err := privateBackups(dir); err != nil || len(names) != 0 {
				t.Errorf("private backups after config-preview = %v (error %v), want none", names, err)
			}
		})
	}
}

func TestPreviewOfPrivateBackup(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	saveBackupAs(t, dir, olderBackup)
	// The active configuration has changed since the backup was made.
	writeFiles(t, dir, map[string]string{"config.json": configFile(30)})

	got := invoke(nil, "config-preview", "--backup_id", olderBackup)

	want := result{Stdout: fmt.Sprintf(previewLayout,
		config.Revision([]byte(configFile(30))), config.Revision([]byte(configFile(15))), `[
    {
      "field": "api.refresh_seconds",
      "before": 30,
      "after": 15
    }
  ]`)}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config-preview --backup_id %s (-want +got):\n%s", olderBackup, diff)
	}
}

// TestPrivateBackupWithoutEnvelopeIsRefused puts a configuration file where
// the private backups are. The commands list it, since its name fits, and
// refuse to read it.
func TestPrivateBackupWithoutEnvelopeIsRefused(t *testing.T) {
	stray := filepath.Join("var", "config-backups", olderBackup)
	dir := workIn(t, map[string]string{"config.json": configFile(30), stray: configFile(15)})
	const refusal = "Nicht angewendet: Interne Sicherung hat kein unterstütztes Format\n"

	tests := []struct {
		name string
		args []string
		want result
	}{
		{name: "list", args: []string{"config-backups"}, want: result{Stdout: `["` + olderBackup + `"]` + "\n"}},
		{
			name: "export",
			args: []string{"config-export", "--backup_id", olderBackup},
			want: result{Status: int(exitRejected), Stderr: refusal},
		},
		{
			name: "preview",
			args: []string{"config-preview", "--backup_id", olderBackup},
			want: result{Status: int(exitRejected), Stderr: refusal},
		},
		{
			name: "apply",
			args: []string{"config-apply", "--backup_id", olderBackup, "--base_revision", "a", "--candidate_revision", "b", "--confirm"},
			want: result{Status: int(exitRejected), Stderr: refusal},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(nil, test.args...)

			if diff := cmp.Diff(test.want, got); diff != "" {
				t.Errorf("%v (-want +got):\n%s", test.args, diff)
			}
		})
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if string(active) != configFile(30) {
		t.Errorf("the refused backup changed the active configuration:\n%s", active)
	}
}

func TestConfigCommandsRejectInput(t *testing.T) {
	// backup returns a backup file that declares the schema version and
	// holds the api settings besides one station.
	backup := func(schema int, api string) string {
		return fmt.Sprintf(`{"format": "hvv-anzeiger-config", "schema_version": %d, "config": {"api": %s, "display": {}, `+
			`"stations": [{"name": "Musterplatz", "routes": [{"line": "5", "destination": "Beispielallee"}]}]}}`, schema, api)
	}
	tests := []struct {
		name string
		// files are the files in the working directory. A test without
		// config.json runs without an active configuration.
		files      map[string]string
		args       []string
		wantStderr string
	}{
		{
			name:       "preview: backup name leaves the backup directory",
			files:      map[string]string{"config.json": configFile(15)},
			args:       []string{"config-preview", "--backup_id", "../config.json"},
			wantStderr: "Nicht angewendet: Ungültige Sicherungs-ID\n",
		},
		{
			name:       "preview: no private backup of that name",
			files:      map[string]string{"config.json": configFile(15)},
			args:       []string{"config-preview", "--backup_id", olderBackup},
			wantStderr: accessFailure,
		},
		{
			name:       "preview: file is not JSON",
			files:      map[string]string{"config.json": configFile(15), "candidate.json": "not json"},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Datei enthält kein gültiges UTF-8-JSON\n",
		},
		{
			name:       "preview: file is no backup",
			files:      map[string]string{"config.json": configFile(15), "candidate.json": `{"hello": 1}`},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Keine unterstützte HVV-Konfigurationssicherung\n",
		},
		{
			name: "preview: backup with a field outside the schema",
			files: map[string]string{
				"config.json":    configFile(15),
				"candidate.json": backup(2, `{"base_url": "https://gti.geofox.de/gti/public", "token": "secret"}`),
			},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Datei enthält unbekannte Felder oder Zugangsdaten\n",
		},
		{
			name: "preview: backup of a newer schema",
			files: map[string]string{
				"config.json":    configFile(15),
				"candidate.json": backup(99, `{"base_url": "https://gti.geofox.de/gti/public"}`),
			},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Unbekanntes Sicherungsschema; nicht angewendet\n",
		},
		{
			name: "preview: backup of an earlier schema",
			files: map[string]string{
				"config.json":    configFile(15),
				"candidate.json": backup(1, `{"base_url": "https://gti.geofox.de/gti/public"}`),
			},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Sicherung hat ein früheres Schema; hvv-anzeiger config-convert wandelt sie in das aktuelle um\n",
		},
		{
			name:  "preview: configuration file instead of a backup",
			files: map[string]string{"config.json": configFile(15), "candidate.json": configFile(30)},
			args:  []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: Datei ist eine Konfigurationsdatei und keine exportierte Sicherung. " +
				"Sie kann config.json direkt ersetzen; ein früheres Format wandelt hvv-anzeiger config-convert vorher um\n",
		},
		{
			name: "preview: backup with a value out of range",
			files: map[string]string{
				"config.json":    configFile(15),
				"candidate.json": backup(2, `{"base_url": "https://gti.geofox.de/gti/public", "refresh_seconds": 1}`),
			},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: "Nicht angewendet: api.refresh_seconds muss mindestens 15 sein\n",
		},
		{
			name:       "preview: file does not exist",
			files:      map[string]string{"config.json": configFile(15)},
			args:       []string{"config-preview", "--file", "missing.json"},
			wantStderr: accessFailure,
		},
		{
			name:       "preview: no configuration file",
			files:      map[string]string{"candidate.json": backupFile(30)},
			args:       []string{"config-preview", "--file", "candidate.json"},
			wantStderr: accessFailure,
		},
		{
			name:       "apply: file is not JSON",
			files:      map[string]string{"config.json": configFile(15), "candidate.json": "not json"},
			args:       []string{"config-apply", "--file", "candidate.json", "--base_revision", "a", "--candidate_revision", "b", "--confirm"},
			wantStderr: "Nicht angewendet: Datei enthält kein gültiges UTF-8-JSON\n",
		},
		{
			name:       "export: backup name leaves the backup directory",
			files:      map[string]string{"config.json": configFile(15)},
			args:       []string{"config-export", "--backup_id", "../config.json"},
			wantStderr: "Nicht angewendet: Ungültige Sicherungs-ID\n",
		},
		{
			name: "export: configuration file with a field outside the schema",
			files: map[string]string{
				"config.json": strings.Replace(configFile(15), `"show_station_label": true,`, `"show_station_label": true, "brightness": 3,`, 1),
			},
			args: []string{"config-export"},
			wantStderr: `Nicht angewendet: Konfigurationsdatei enthält das unbekannte Feld "display.brightness"; ` +
				"Dateien eines früheren Formats wandelt hvv-anzeiger config-convert um\n",
		},
		{
			name:       "export: output file exists",
			files:      map[string]string{"config.json": configFile(15), "exists.json": "{}"},
			args:       []string{"config-export", "--output", "exists.json"},
			wantStderr: accessFailure,
		},
		{
			name:       "export: no configuration file",
			args:       []string{"config-export"},
			wantStderr: accessFailure,
		},
		{
			name:       "backup: no configuration file",
			args:       []string{"config-backup"},
			wantStderr: accessFailure,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := workIn(t, test.files)

			got := invoke(nil, test.args...)

			if got.Status != int(exitRejected) || got.Stdout != "" || !sameMessage(got.Stderr, test.wantStderr) {
				t.Errorf("%v = %+v, want status %d, no output and the message %q", test.args, got, exitRejected, test.wantStderr)
			}
			for name, want := range test.files {
				content, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatalf("os.ReadFile(%s) = %v", name, err)
				}
				if string(content) != want {
					t.Errorf("%v changed %s:\n%s", test.args, name, content)
				}
			}
			if names, err := privateBackups(dir); err != nil || len(names) != 0 {
				t.Errorf("private backups after %v = %v (error %v), want none", test.args, names, err)
			}
		})
	}
}

// TestApplyReplacesOnlyWhatWasPreviewed walks through one change: applying
// it without confirmation, with a candidate and an active configuration other
// than the previewed ones, successfully, and twice more after it took effect.
func TestApplyReplacesOnlyWhatWasPreviewed(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15), "candidate.json": backupFile(30)})
	before := config.Revision([]byte(configFile(15)))
	after := config.Revision([]byte(configFile(30)))
	other := strings.Repeat("0", 64)

	steps := []struct {
		name string
		args []string
		// want is the result with the name of a new backup replaced by
		// "<backup>".
		want       result
		wantActive string // content of config.json after the step
	}{
		{
			name:       "without --confirm",
			args:       []string{"--base_revision", before, "--candidate_revision", after},
			want:       result{Status: int(exitRejected), Stderr: "Nicht angewendet: Anwenden benötigt --confirm nach geprüfter Vorschau\n"},
			wantActive: configFile(15),
		},
		{
			name:       "candidate is not the previewed one",
			args:       []string{"--base_revision", before, "--candidate_revision", other, "--confirm"},
			want:       result{Status: int(exitConflict), Stderr: "Konflikt: Importdatei wurde seit der Vorschau verändert\n"},
			wantActive: configFile(15),
		},
		{
			name:       "active configuration is not the previewed one",
			args:       []string{"--base_revision", other, "--candidate_revision", after, "--confirm"},
			want:       result{Status: int(exitConflict), Stderr: "Konflikt: Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen\n"},
			wantActive: configFile(15),
		},
		{
			name:       "confirmed",
			args:       []string{"--base_revision", before, "--candidate_revision", after, "--confirm"},
			want:       result{Stdout: `{"backup":"<backup>"}` + "\n"},
			wantActive: configFile(30),
		},
		{
			name:       "confirmed again for the replaced configuration",
			args:       []string{"--base_revision", before, "--candidate_revision", after, "--confirm"},
			want:       result{Status: int(exitConflict), Stderr: "Konflikt: Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen\n"},
			wantActive: configFile(30),
		},
		{
			name:       "content the file already has",
			args:       []string{"--base_revision", after, "--candidate_revision", after, "--confirm"},
			want:       result{Stdout: `{"backup":null}` + "\n"},
			wantActive: configFile(30),
		},
	}
	for _, step := range steps {
		got := invoke(nil, append([]string{"config-apply", "--file", "candidate.json"}, step.args...)...)
		got.Stdout = withoutBackupNames(got.Stdout)
		if diff := cmp.Diff(step.want, got); diff != "" {
			t.Errorf("config-apply %s (-want +got):\n%s", step.name, diff)
		}
		active, err := os.ReadFile(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Fatalf("os.ReadFile(config.json) = %v", err)
		}
		if diff := cmp.Diff(step.wantActive, string(active)); diff != "" {
			t.Errorf("config.json after config-apply %s (-want +got):\n%s", step.name, diff)
		}
	}

	// Only the successful step saved the configuration it replaced.
	names, err := privateBackups(dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("private backups = %v (error %v), want exactly one", names, err)
	}
	exported := invoke(nil, "config-export", "--backup_id", names[0])
	if diff := cmp.Diff(result{Stdout: backupFile(15)}, exported); diff != "" {
		t.Errorf("config-export --backup_id %s (-want +got):\n%s", names[0], diff)
	}
}

func TestApplyRestoresPrivateBackup(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	saveBackupAs(t, dir, olderBackup)
	// The active configuration has changed since the backup was made.
	writeFiles(t, dir, map[string]string{"config.json": configFile(30)})

	got := invoke(nil, "config-apply", "--backup_id", olderBackup,
		"--base_revision", config.Revision([]byte(configFile(30))),
		"--candidate_revision", config.Revision([]byte(configFile(15))),
		"--confirm")

	want := result{Stdout: `{"backup":"<backup>"}` + "\n"}
	if diff := cmp.Diff(want, result{Status: got.Status, Stdout: withoutBackupNames(got.Stdout), Stderr: got.Stderr}); diff != "" {
		t.Errorf("config-apply --backup_id %s (-want +got):\n%s", olderBackup, diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if diff := cmp.Diff(configFile(15), string(active)); diff != "" {
		t.Errorf("config.json after the restore (-want +got):\n%s", diff)
	}
	if names, err := privateBackups(dir); err != nil || len(names) != 2 {
		t.Errorf("private backups = %v (error %v), want the restored one and one of the replaced configuration", names, err)
	}
}

func TestDamagedConfigurationCanBeReplaced(t *testing.T) {
	const damaged = "{\"api\": \n"
	dir := workIn(t, map[string]string{"config.json": damaged, "candidate.json": backupFile(15)})
	base := config.Revision([]byte(damaged))
	candidate := config.Revision([]byte(configFile(15)))

	previewed := invoke(nil, "config-preview", "--file", "candidate.json")

	preview, err := previewOf(previewed.Stdout)
	if err != nil {
		t.Fatalf("config-preview printed no JSON: %v\n%s", err, previewed.Stdout+previewed.Stderr)
	}
	if preview.BaseRevision != base || preview.CandidateRevision != candidate || !preview.CurrentInvalid {
		t.Errorf("config-preview = base %s, candidate %s, current_invalid %t, want base %s, candidate %s and current_invalid true",
			preview.BaseRevision, preview.CandidateRevision, preview.CurrentInvalid, base, candidate)
	}
	// Every setting of the candidate counts as new.
	wantFirst := config.Change{Field: "api.base_url", Before: nil, After: "https://gti.geofox.de/gti/public"}
	if len(preview.Changes) != 22 || preview.Changes[0] != wantFirst {
		t.Errorf("config-preview lists %d changes beginning with %+v, want 22 beginning with %+v", len(preview.Changes), preview.Changes, wantFirst)
	}

	applied := invoke(nil, "config-apply", "--file", "candidate.json", "--base_revision", base, "--candidate_revision", candidate, "--confirm")

	want := result{Stdout: `{"backup":"<backup>"}` + "\n"}
	if diff := cmp.Diff(want, result{Status: applied.Status, Stdout: withoutBackupNames(applied.Stdout), Stderr: applied.Stderr}); diff != "" {
		t.Errorf("config-apply (-want +got):\n%s", diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if diff := cmp.Diff(configFile(15), string(active)); diff != "" {
		t.Errorf("config.json after config-apply (-want +got):\n%s", diff)
	}
}

func TestConfigCommandLineErrors(t *testing.T) {
	workIn(t, map[string]string{"config.json": configFile(15), "candidate.json": backupFile(30)})
	const source = "Genau eine Quelle angeben: --file oder --backup_id\n"
	const revisions = "--base_revision und --candidate_revision aus config-preview sind erforderlich\n"

	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{name: "preview without source", args: []string{"config-preview"}, wantStderr: source},
		{name: "preview with two sources", args: []string{"config-preview", "--file", "candidate.json", "--backup_id", "x"}, wantStderr: source},
		{name: "apply without source", args: []string{"config-apply", "--base_revision", "a", "--candidate_revision", "b", "--confirm"}, wantStderr: source},
		{name: "apply without base revision", args: []string{"config-apply", "--file", "candidate.json", "--candidate_revision", "b", "--confirm"}, wantStderr: revisions},
		{name: "apply without candidate revision", args: []string{"config-apply", "--file", "candidate.json", "--base_revision", "a", "--confirm"}, wantStderr: revisions},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(nil, test.args...)
			want := result{Status: int(subcommands.ExitUsageError), Stderr: test.wantStderr}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("%v (-want +got):\n%s", test.args, diff)
			}
		})
	}
}

func TestConfigPathFromEnvironmentAndFlag(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	saveBackupAs(t, dir, olderBackup)
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	path := filepath.Join(dir, "config.json")
	want := result{Stdout: `["backup-20260101T000000000000Z-000000000000.json"]` + "\n"}

	fromEnvironment := invoke(map[string]string{"HVV_CONFIG": path}, "config-backups")
	if diff := cmp.Diff(want, fromEnvironment); diff != "" {
		t.Errorf("config-backups with HVV_CONFIG (-want +got):\n%s", diff)
	}

	fromFlag := invoke(map[string]string{"HVV_CONFIG": filepath.Join(elsewhere, "other.json")}, "config-backups", "--config", path)
	if diff := cmp.Diff(want, fromFlag); diff != "" {
		t.Errorf("config-backups --config (-want +got):\n%s", diff)
	}
}

func TestConfigFailureSortsErrors(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15)})
	store, err := config.NewStore(filepath.Join(dir, "config.json"), config.StoreOptions{})
	if err != nil {
		t.Fatalf("config.NewStore() = %v", err)
	}
	current, _, err := store.Current()
	if err != nil {
		t.Fatalf("Store.Current() = %v", err)
	}
	_, conflict := store.Apply(current, strings.Repeat("0", 64))
	_, notFound := os.ReadFile(filepath.Join(dir, "missing.json"))
	_, rejected := config.Parse([]byte("no json"))

	tests := []struct {
		name       string
		err        error
		wantStatus subcommands.ExitStatus
		wantPrefix string
	}{
		{name: "conflict", err: conflict, wantStatus: exitConflict, wantPrefix: "Konflikt: Konfiguration wurde inzwischen geändert; Vorschau erneut öffnen\n"},
		{name: "wrapped conflict", err: fmt.Errorf("apply: %w", conflict), wantStatus: exitConflict, wantPrefix: "Konflikt: apply: Konfiguration wurde inzwischen geändert"},
		{name: "rejected document", err: rejected, wantStatus: exitRejected, wantPrefix: "Nicht angewendet: Datei enthält kein gültiges UTF-8-JSON\n"},
		{name: "missing file", err: notFound, wantStatus: exitRejected, wantPrefix: "Dateizugriff fehlgeschlagen; aktive Konfiguration bleibt erhalten ("},
		{name: "operating system", err: errors.New("disk on fire"), wantStatus: exitRejected, wantPrefix: "Dateizugriff fehlgeschlagen; aktive Konfiguration bleibt erhalten (disk on fire)\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.err == nil {
				t.Fatalf("setup produced no error to sort")
			}
			var stderr bytes.Buffer
			got := env{stderr: &stderr}.configFailure(test.err)
			if got != test.wantStatus || !strings.HasPrefix(stderr.String(), test.wantPrefix) {
				t.Errorf("configFailure(%v) = %d with message %q, want %d with %q", test.err, got, stderr.String(), test.wantStatus, test.wantPrefix)
			}
		})
	}
}
