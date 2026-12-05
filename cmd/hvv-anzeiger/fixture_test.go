package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// configFile returns a configuration file in the current schema, exactly as
// the commands write one. Some of its settings differ from their default, so
// that a command cannot lose one unnoticed. The tests vary one setting,
// api.refresh_seconds.
func configFile(refreshSeconds int) string {
	return fmt.Sprintf(`{
  "api": {
    "base_url": "https://gti.geofox.de/gti/public",
    "version": 63,
    "refresh_seconds": %d,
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
      "name": "Musterplatz",
      "city": "Hamburg",
      "id": null,
      "label": "M",
      "serviceTypes": [],
      "routes": [
        {
          "line": "5",
          "destination": "Beispielallee",
          "line_id": null,
          "product": null,
          "filter_mode": null,
          "filter_station_ids": []
        }
      ]
    }
  ]
}
`, refreshSeconds)
}

// backupFile returns the configuration of configFile as a backup file,
// exactly as config-export writes one.
func backupFile(refreshSeconds int) string {
	return fmt.Sprintf(`{
  "format": "hvv-anzeiger-config",
  "schema_version": 2,
  "config": {
    "api": {
      "base_url": "https://gti.geofox.de/gti/public",
      "version": 63,
      "refresh_seconds": %d,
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
        "name": "Musterplatz",
        "city": "Hamburg",
        "id": null,
        "label": "M",
        "serviceTypes": [],
        "routes": [
          {
            "line": "5",
            "destination": "Beispielallee",
            "line_id": null,
            "product": null,
            "filter_mode": null,
            "filter_station_ids": []
          }
        ]
      }
    ]
  }
}
`, refreshSeconds)
}

// handwrittenConfig holds the settings of configFile(15) as a person might
// write them: on one line and without those that are at their default.
const handwrittenConfig = `{"api": {"base_url": "https://gti.geofox.de/gti/public", "max_departures": 4}, ` +
	`"display": {"minute_unit": "m"}, "night_shutdown": {"enabled": true, "start": "22:00", "end": "05:30"}, ` +
	`"stations": [{"name": "Musterplatz", "routes": [{"line": "5", "destination": "Beispielallee"}]}]}` + "\n"

// Names for private backups in tests that need to know which one is newer.
// The names carry the time at which a backup was made.
const (
	olderBackup = "backup-20260101T000000000000Z-000000000000.json"
	newerBackup = "backup-20260102T000000000000Z-111111111111.json"
)

// workIn makes a new directory the working directory of the test and fills
// it with files, given by their path below the directory. It returns the
// directory without symbolic links, the form in which the commands print it.
func workIn(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("filepath.EvalSymlinks() = %v", err)
	}
	t.Chdir(dir)
	writeFiles(t, dir, files)
	return dir
}

// writeFiles creates or replaces files below dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("os.MkdirAll(%q) = %v", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("os.WriteFile(%q) = %v", path, err)
		}
	}
}

// saveBackupAs makes a private backup of the configuration file in dir, the
// working directory, with config-backup and gives the backup another name.
func saveBackupAs(t *testing.T, dir, name string) {
	t.Helper()
	saved := invoke(nil, "config-backup")
	if saved.Status != 0 {
		t.Fatalf("config-backup = %+v, want status 0", saved)
	}
	backups := filepath.Join(dir, "var", "config-backups")
	made := filepath.Join(backups, strings.TrimSuffix(saved.Stdout, "\n"))
	if err := os.Rename(made, filepath.Join(backups, name)); err != nil {
		t.Fatalf("os.Rename(%q, %q) = %v", made, name, err)
	}
}

// privateBackups returns the names of the private backups of the
// configuration file in dir, oldest first.
func privateBackups(dir string) ([]string, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "var", "config-backups", "backup-*.json"))
	names := make([]string, 0, len(paths))
	for _, path := range paths {
		names = append(names, filepath.Base(path))
	}
	return names, err
}

var newBackupName = regexp.MustCompile(`backup-\d{8}T\d{12}Z-[a-f0-9]{12}\.json`)

// withoutBackupNames returns text with every name of a private backup
// replaced by "<backup>". A new backup is named after the time of the run.
func withoutBackupNames(text string) string {
	return newBackupName.ReplaceAllString(text, "<backup>")
}

// sameMessage reports whether got is the message want. A want that ends in
// "…" stands for every message that begins with the text before it; what
// follows is worded by the operating system or a library.
func sameMessage(got, want string) bool {
	if beginning, open := strings.CutSuffix(want, "…"); open {
		return strings.HasPrefix(got, beginning)
	}
	return got == want
}
