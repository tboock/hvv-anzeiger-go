package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// oneStation is a stations file with a single station.
const oneStation = `[{"name": "Teststraße", "city": "Hamburg", "label": "T", "routes": [{"line": "1", "destination": "Testzentrum"}]}]`

// withOneStation is configFile(15) after config-stations replaced its
// stations by the one of oneStation.
const withOneStation = `{
  "api": {
    "base_url": "https://gti.geofox.de/gti/public",
    "version": 63,
    "refresh_seconds": 15,
    "request_timeout_seconds": 8,
    "max_departures": 4,
    "max_time_offset_minutes": 90,
    "max_stale_age_minutes": 5
  },
  "display": {
    "show_station_label": true,
    "time_mode": "countdown",
    "minute_unit": "m"
  },
  "night_shutdown": {
    "enabled": true,
    "start": "22:00",
    "end": "05:30"
  },
  "stations": [
    {
      "name": "Teststraße",
      "city": "Hamburg",
      "id": null,
      "label": "T",
      "serviceTypes": [],
      "routes": [
        {
          "line": "1",
          "destination": "Testzentrum",
          "line_id": null,
          "product": null,
          "filter_mode": null,
          "filter_station_ids": []
        }
      ]
    }
  ]
}
`

func TestStationsPreviewPrintsConfiguration(t *testing.T) {
	tests := []struct {
		name     string
		stations string // content of the stations file
	}{
		{name: "array of stations", stations: oneStation},
		{name: "object with stations", stations: `{"stations": ` + oneStation + `}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := workIn(t, map[string]string{"config.json": configFile(15), "stations.json": test.stations})

			got := invoke(nil, "config-stations", "--stations_file", "stations.json")

			if diff := cmp.Diff(result{Stdout: withOneStation}, got); diff != "" {
				t.Errorf("config-stations (-want +got):\n%s", diff)
			}
			active, err := os.ReadFile(filepath.Join(dir, "config.json"))
			if err != nil {
				t.Fatalf("os.ReadFile(config.json) = %v", err)
			}
			if string(active) != configFile(15) {
				t.Errorf("config-stations without --write changed the active configuration:\n%s", active)
			}
			if names, err := privateBackups(dir); err != nil || len(names) != 0 {
				t.Errorf("private backups after config-stations without --write = %v (error %v), want none", names, err)
			}
		})
	}
}

func TestStationsWrite(t *testing.T) {
	dir := workIn(t, map[string]string{"config.json": configFile(15), "stations.json": oneStation})

	written := invoke(nil, "config-stations", "--stations_file", "stations.json", "--write")

	// The message names the backup with the directory it is in.
	want := result{Stdout: "Konfiguration aktualisiert. Sicherung: " + filepath.Join(dir, "var", "config-backups", "<backup>") + "\n"}
	if diff := cmp.Diff(want, result{Status: written.Status, Stdout: withoutBackupNames(written.Stdout), Stderr: written.Stderr}); diff != "" {
		t.Errorf("config-stations --write (-want +got):\n%s", diff)
	}
	active, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("os.ReadFile(config.json) = %v", err)
	}
	if diff := cmp.Diff(withOneStation, string(active)); diff != "" {
		t.Errorf("config.json after config-stations --write (-want +got):\n%s", diff)
	}
	names, err := privateBackups(dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("private backups = %v (error %v), want exactly one", names, err)
	}
	exported := invoke(nil, "config-export", "--backup_id", names[0])
	if diff := cmp.Diff(result{Stdout: backupFile(15)}, exported); diff != "" {
		t.Errorf("config-export --backup_id %s (-want +got):\n%s", names[0], diff)
	}

	again := invoke(nil, "config-stations", "--stations_file", "stations.json", "--write")
	if diff := cmp.Diff(result{Stdout: "Konfiguration unverändert.\n"}, again); diff != "" {
		t.Errorf("second config-stations --write (-want +got):\n%s", diff)
	}
	if names, err := privateBackups(dir); err != nil || len(names) != 1 {
		t.Errorf("private backups after the second write = %v (error %v), want still one", names, err)
	}
}

func TestStationsRejectsFile(t *testing.T) {
	const shape = "Fehler: Die Haltestellendatei muss ein nicht leeres JSON-Array oder " +
		"ein Objekt mit einem nicht leeren Feld 'stations' enthalten.\n"
	tests := []struct {
		name string
		// stations is the content of stations.json. Without it the file
		// does not exist.
		stations   string
		wantStderr string
	}{
		{name: "empty array", stations: `[]`, wantStderr: shape},
		{name: "object without stations", stations: `{}`, wantStderr: shape},
		{name: "field name in another case", stations: `{"Stations": ` + oneStation + `}`, wantStderr: shape},
		{name: "stations are null", stations: `{"stations": null}`, wantStderr: shape},
		{name: "neither array nor object", stations: `"stations"`, wantStderr: shape},
		{name: "array of numbers", stations: `[1]`, wantStderr: "Fehler: Jede Haltestelle muss ein JSON-Objekt sein.\n"},
		{name: "not JSON", stations: `{nope`, wantStderr: "Fehler: Ungültiges JSON in stations.json: …"},
		{name: "no file", wantStderr: "Fehler: Datei nicht gefunden: stations.json\n"},
		{
			name:       "file too large",
			stations:   "[" + strings.Repeat(" ", config.MaxBytes) + "]",
			wantStderr: "Fehler: stations.json ist größer als 256 KiB\n",
		},
		{
			name:       "label with four characters",
			stations:   `[{"name": "Teststraße", "city": "Hamburg", "label": "LANG", "routes": [{"line": "1", "destination": "Testzentrum"}]}]`,
			wantStderr: "Fehler: Konfiguration ist ungültig: stations[0].label muss zwischen 1 und 3 Zeichen lang sein\n",
		},
		{
			name:       "station without routes",
			stations:   `[{"name": "Teststraße", "city": "Hamburg", "label": "T", "routes": []}]`,
			wantStderr: "Fehler: Konfiguration ist ungültig: stations[0].routes darf nicht leer sein\n",
		},
		{
			name:       "field outside the schema",
			stations:   `[{"name": "Teststraße", "city": "Hamburg", "label": "T", "routes": [{"line": "1", "destination": "Testzentrum"}], "password": "secret"}]`,
			wantStderr: "Fehler: Konfiguration ist ungültig: Datei enthält unbekannte Felder oder Zugangsdaten\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			files := map[string]string{"config.json": configFile(15)}
			if test.stations != "" {
				files["stations.json"] = test.stations
			}
			dir := workIn(t, files)

			got := invoke(nil, "config-stations", "--stations_file", "stations.json", "--write")

			if got.Status != int(exitRejected) || got.Stdout != "" || !sameMessage(got.Stderr, test.wantStderr) {
				t.Errorf("config-stations --write = %+v, want status %d, no output and the message %q", got, exitRejected, test.wantStderr)
			}
			active, err := os.ReadFile(filepath.Join(dir, "config.json"))
			if err != nil {
				t.Fatalf("os.ReadFile(config.json) = %v", err)
			}
			if string(active) != configFile(15) {
				t.Errorf("rejected stations changed the active configuration:\n%s", active)
			}
			if names, err := privateBackups(dir); err != nil || len(names) != 0 {
				t.Errorf("private backups after rejected stations = %v (error %v), want none", names, err)
			}
		})
	}
}

func TestStationsCommandLineAndFileErrors(t *testing.T) {
	workIn(t, map[string]string{"config.json": configFile(15), "stations.json": oneStation})

	tests := []struct {
		name string
		args []string
		want result
	}{
		{
			name: "no stations file",
			args: []string{"config-stations"},
			want: result{Status: int(subcommands.ExitUsageError), Stderr: "--stations_file ist erforderlich\n"},
		},
		{
			name: "stations file is a directory",
			args: []string{"config-stations", "--stations_file", "."},
			want: result{Status: int(exitRejected), Stderr: "Fehler: read .: is a directory\n"},
		},
		{
			name: "no configuration file",
			args: []string{"config-stations", "--config", "missing.json", "--stations_file", "stations.json"},
			want: result{Status: int(exitRejected), Stderr: "Fehler: Datei nicht gefunden: missing.json\n"},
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
}
