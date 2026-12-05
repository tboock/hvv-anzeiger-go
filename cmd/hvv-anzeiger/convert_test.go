package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// originalBackup holds the settings of configFile(15) as the original
// project exported them: in schema 1, here without the settings that are at
// their default and with a rotated display.
const originalBackup = `{"format": "hvv-anzeiger-config", "schema_version": 1, "config": {` +
	`"api": {"base_url": "https://gti.geofox.de/gti/public", "max_departures": 4}, ` +
	`"display": {"rotate": 2, "minute_unit": "m"}, "night_shutdown": {"enabled": true, "start": "22:00", "end": "05:30"}, ` +
	`"stations": [{"name": "Musterplatz", "routes": [{"line": "5", "destination": "Beispielallee"}]}]}}`

// TestConvert converts the documents of the original project in
// testdata/convert. See the README there for where they come from.
func TestConvert(t *testing.T) {
	tests := []struct {
		name string
		file string // in testdata/convert
		// wantFile is the file in testdata/convert with the expected output.
		wantFile   string
		wantStderr string
	}{
		{
			name:     "example configuration of release 3.0.1",
			file:     "upstream-config.json",
			wantFile: "upstream-config.converted.json",
		},
		{
			name:     "the same settings as an exported backup",
			file:     "upstream-export.json",
			wantFile: "upstream-export.converted.json",
		},
		{
			name:     "backup with nothing but the required settings",
			file:     "upstream-minimal.json",
			wantFile: "upstream-minimal.converted.json",
		},
		{
			name:     "configuration with changed display settings",
			file:     "rotated.json",
			wantFile: "rotated.converted.json",
			wantStderr: "Nicht übernommen: display.spi_device = 1\n" +
				"Nicht übernommen: display.rotate = 2\n" +
				"Nicht übernommen: display.bgr = true\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wantPath := filepath.Join("testdata", "convert", test.wantFile)
			want, err := os.ReadFile(wantPath)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", wantPath, err)
			}

			got := invoke(nil, "config-convert", "--file", filepath.Join("testdata", "convert", test.file))

			if diff := cmp.Diff(result{Stdout: string(want), Stderr: test.wantStderr}, got); diff != "" {
				t.Errorf("config-convert --file %s (-want +got):\n%s", test.file, diff)
			}
		})
	}
}

func TestConvertAcceptsByteOrderMark(t *testing.T) {
	workIn(t, map[string]string{"original.json": "\xef\xbb\xbf" + originalBackup})

	got := invoke(nil, "config-convert", "--file", "original.json")

	want := result{Stdout: backupFile(15), Stderr: "Nicht übernommen: display.rotate = 2\n"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("config-convert --file original.json (-want +got):\n%s", diff)
	}
}

func TestConvertRejectsFile(t *testing.T) {
	// fromTestdata returns the content of a file in testdata/convert.
	fromTestdata := func(name string) string {
		t.Helper()
		path := filepath.Join("testdata", "convert", name)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("os.ReadFile(%q) = %v", path, err)
		}
		return string(data)
	}
	const api = `"api": {"base_url": "https://gti.geofox.de/gti/public"}`
	const stations = `"stations": [{"name": "Musterplatz", "routes": [{"line": "5", "destination": "Beispielallee"}]}]`
	const noBackup = "Nicht umgewandelt: Keine unterstützte HVV-Konfigurationssicherung\n"
	const unknownSchema = "Nicht umgewandelt: Unbekanntes Sicherungsschema; umgewandelt wird nur Schema 1\n"

	tests := []struct {
		name string
		// original is the content of original.json. Without it the file does
		// not exist.
		original   string
		wantStderr string
	}{
		{
			name:       "field outside the schema",
			original:   fromTestdata("unknown-field.json"),
			wantStderr: "Nicht umgewandelt: Datei enthält unbekannte Felder oder Zugangsdaten\n",
		},
		{
			name:       "backup in the current schema",
			original:   fromTestdata("current.json"),
			wantStderr: "Nicht umgewandelt: Sicherung hat bereits Schema 2; config-preview und config-apply lesen sie ohne Umwandlung\n",
		},
		{
			name:       "not JSON",
			original:   fromTestdata("garbage.json"),
			wantStderr: "Nicht umgewandelt: Datei enthält kein JSON-Objekt\n",
		},
		{
			name:       "JSON array",
			original:   `[]`,
			wantStderr: "Nicht umgewandelt: Datei enthält kein JSON-Objekt\n",
		},
		{
			name:       "object without settings",
			original:   `{}`,
			wantStderr: "Nicht umgewandelt: Konfiguration benötigt api, display und stations\n",
		},
		{
			name:       "configuration without stations",
			original:   `{` + api + `, "display": {"rotate": 0}}`,
			wantStderr: "Nicht umgewandelt: stations muss eine Liste sein\n",
		},
		{
			name:       "display settings are no object",
			original:   `{` + api + `, "display": [], ` + stations + `}`,
			wantStderr: "Nicht umgewandelt: Konfigurationsabschnitt muss ein JSON-Objekt sein\n",
		},
		{
			name:       "value out of range",
			original:   `{"api": {"base_url": "https://gti.geofox.de/gti/public", "refresh_seconds": 1}, "display": {"rotate": 2}, ` + stations + `}`,
			wantStderr: "Nicht umgewandelt: api.refresh_seconds muss mindestens 15 sein\n",
		},
		{
			name:       "text that is not UTF-8",
			original:   `{` + api + `, "display": {}, "stations": [{"name": "Muster` + "\xff" + `platz", "routes": [{"line": "5"}]}]}`,
			wantStderr: "Nicht umgewandelt: Datei enthält kein gültiges UTF-8-JSON\n",
		},
		{
			name:       "backup of a newer schema",
			original:   `{"format": "hvv-anzeiger-config", "schema_version": 99, "config": {` + api + `, "display": {}, ` + stations + `}}`,
			wantStderr: unknownSchema,
		},
		{
			name:       "schema version is no number",
			original:   `{"format": "hvv-anzeiger-config", "schema_version": "1", "config": {` + api + `, "display": {}, ` + stations + `}}`,
			wantStderr: unknownSchema,
		},
		{
			name:       "backup without its format",
			original:   `{"schema_version": 1, "config": {` + api + `, "display": {}, ` + stations + `}}`,
			wantStderr: noBackup,
		},
		{
			name:       "private backup",
			original:   `{"format": "hvv-anzeiger-private-backup", "schema_version": 1, "payload_base64": ""}`,
			wantStderr: noBackup,
		},
		{
			name:       "backup with a fourth member",
			original:   `{"format": "hvv-anzeiger-config", "schema_version": 1, "config": {` + api + `, "display": {}, ` + stations + `}, "extra": 1}`,
			wantStderr: noBackup,
		},
		{
			name:       "backup whose configuration is no object",
			original:   `{"format": "hvv-anzeiger-config", "schema_version": 1, "config": []}`,
			wantStderr: noBackup,
		},
		{
			name:       "file too large",
			original:   originalBackup + strings.Repeat(" ", config.MaxBytes),
			wantStderr: "Nicht umgewandelt: original.json ist größer als 256 KiB\n",
		},
		{
			name:       "no file",
			wantStderr: "Nicht umgewandelt: Datei nicht gefunden: original.json\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{}
			if test.original != "" {
				files["original.json"] = test.original
			}
			dir := workIn(t, files)

			got := invoke(nil, "config-convert", "--file", "original.json", "--output", "converted.json")

			want := result{Status: int(exitRejected), Stderr: test.wantStderr}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("config-convert --file original.json --output converted.json (-want +got):\n%s", diff)
			}
			if _, err := os.Stat(filepath.Join(dir, "converted.json")); !os.IsNotExist(err) {
				t.Errorf("os.Stat(converted.json) = %v, want no file after a rejected conversion", err)
			}
		})
	}
}

func TestConvertCommandLineAndFileErrors(t *testing.T) {
	workIn(t, map[string]string{"original.json": originalBackup})

	tests := []struct {
		name string
		args []string
		want result // a Stderr that ends in "…" is the beginning of the message
	}{
		{
			name: "no file",
			args: []string{"config-convert"},
			want: result{Status: int(subcommands.ExitUsageError), Stderr: "--file ist erforderlich\n"},
		},
		{
			name: "file is a directory",
			args: []string{"config-convert", "--file", "."},
			want: result{Status: int(exitRejected), Stderr: "Nicht umgewandelt: read .: …"},
		},
		{
			name: "output in a directory that does not exist",
			args: []string{"config-convert", "--file", "original.json", "--output", filepath.Join("nowhere", "converted.json")},
			want: result{Status: int(exitRejected), Stderr: "Nicht umgewandelt: open …"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(nil, test.args...)
			if got.Status != test.want.Status || got.Stdout != "" || !sameMessage(got.Stderr, test.want.Stderr) {
				t.Errorf("%v = %+v, want %+v", test.args, got, test.want)
			}
		})
	}
}

func TestConvertCreatesPrivateFileAndNeverOverwrites(t *testing.T) {
	dir := workIn(t, map[string]string{"original.json": originalBackup})
	path := filepath.Join(dir, "converted.json")

	created := invoke(nil, "config-convert", "--file", "original.json", "--output", "converted.json")

	if diff := cmp.Diff(result{Stderr: "Nicht übernommen: display.rotate = 2\n"}, created); diff != "" {
		t.Errorf("config-convert --output converted.json (-want +got):\n%s", diff)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if diff := cmp.Diff(backupFile(15), string(content)); diff != "" {
		t.Errorf("converted file (-want +got):\n%s", diff)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("mode of the converted file = %v, want %v", got, want)
	}

	// The input itself is the nearest existing file to aim at by mistake.
	again := invoke(nil, "config-convert", "--file", "original.json", "--output", "original.json")
	want := result{
		Status: int(exitRejected),
		Stderr: "Nicht umgewandelt: original.json existiert bereits; vorhandene Dateien werden nie überschrieben\n",
	}
	if diff := cmp.Diff(want, again); diff != "" {
		t.Errorf("config-convert --output original.json (-want +got):\n%s", diff)
	}
	original, err := os.ReadFile(filepath.Join(dir, "original.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(original.json) = %v", err)
	}
	if string(original) != originalBackup {
		t.Errorf("config-convert changed the file it was told not to overwrite:\n%s", original)
	}
}

// TestConvertedBackupPassesPreviewAndApply takes an export of the original
// project the whole way into an installation of this one.
func TestConvertedBackupPassesPreviewAndApply(t *testing.T) {
	export, err := os.ReadFile(filepath.Join("testdata", "convert", "upstream-export.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(upstream-export.json) = %v", err)
	}
	// The converted example configuration holds the same settings as the
	// export, in the form of a configuration file.
	wantActive, err := os.ReadFile(filepath.Join("testdata", "convert", "upstream-config.converted.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(upstream-config.converted.json) = %v", err)
	}
	dir := workIn(t, map[string]string{"config.json": configFile(15), "original.json": string(export)})

	converted := invoke(nil, "config-convert", "--file", "original.json", "--output", "converted.json")
	if diff := cmp.Diff(result{}, converted); diff != "" {
		t.Fatalf("config-convert --output converted.json (-want +got):\n%s", diff)
	}
	previewed := invoke(nil, "config-preview", "--file", "converted.json")
	preview, err := previewOf(previewed.Stdout)
	if err != nil {
		t.Fatalf("config-preview printed no JSON: %v\n%s", err, previewed.Stdout+previewed.Stderr)
	}
	if got, want := preview.CandidateRevision, config.Revision(wantActive); got != want {
		t.Errorf("config-preview: candidate_revision = %s, want %s, the revision of the converted configuration", got, want)
	}
	applied := invoke(nil, "config-apply", "--file", "converted.json",
		"--base_revision", preview.BaseRevision, "--candidate_revision", preview.CandidateRevision, "--confirm")

	want := result{Stdout: `{"backup":"<backup>"}` + "\n"}
	if diff := cmp.Diff(want, result{Status: applied.Status, Stdout: withoutBackupNames(applied.Stdout), Stderr: applied.Stderr}); diff != "" {
		t.Errorf("config-apply --file converted.json (-want +got):\n%s", diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if diff := cmp.Diff(string(wantActive), string(active)); diff != "" {
		t.Errorf("config.json after config-apply (-want +got):\n%s", diff)
	}
}

// TestConvertedConfigurationFileIsValidActiveConfiguration puts the
// converted configuration file of the original project where the service
// reads its configuration.
func TestConvertedConfigurationFileIsValidActiveConfiguration(t *testing.T) {
	original, err := os.ReadFile(filepath.Join("testdata", "convert", "upstream-config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(upstream-config.json) = %v", err)
	}
	// The converted export holds the same settings as a backup file.
	wantExport, err := os.ReadFile(filepath.Join("testdata", "convert", "upstream-export.converted.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(upstream-export.converted.json) = %v", err)
	}
	dir := workIn(t, map[string]string{"original.json": string(original)})

	converted := invoke(nil, "config-convert", "--file", "original.json", "--output", "config.json")
	if diff := cmp.Diff(result{}, converted); diff != "" {
		t.Fatalf("config-convert --output config.json (-want +got):\n%s", diff)
	}

	active, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("config.Load(config.json) = %v, want the converted file to be a valid configuration", err)
	}
	var stations []string
	for _, station := range active.Stations {
		stations = append(stations, station.Name)
	}
	if diff := cmp.Diff([]string{"Weistritzstraße", "Recknitzstraße"}, stations); diff != "" {
		t.Errorf("stations of the converted configuration (-want +got):\n%s", diff)
	}
	exported := invoke(nil, "config-export")
	if diff := cmp.Diff(result{Stdout: string(wantExport)}, exported); diff != "" {
		t.Errorf("config-export of the converted configuration (-want +got):\n%s", diff)
	}
}
