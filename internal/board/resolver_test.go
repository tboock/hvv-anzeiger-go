package board

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// weistritzAnswer is what Geofox says to a search for Weistritzstraße.
const weistritzAnswer = `{"returnCode":"OK","results":[` +
	`{"id":"Master:82039","name":"Weistritzstraße","city":"Hamburg","combinedName":"Hamburg, Weistritzstraße","type":"STATION"}]}`

// withoutStationID returns the example configuration with a first station
// that is configured by name only.
func withoutStationID(t *testing.T) string {
	t.Helper()
	return editedConfig(t, func(config map[string]any) {
		delete(config["stations"].([]any)[0].(map[string]any), "id")
	})
}

// requestedStationIDs returns the station IDs of the last departure listing
// the stand-in was asked for.
func requestedStationIDs(t *testing.T, f *fixture) []string {
	t.Helper()
	var last []byte
	for _, r := range f.geofox.Requests() {
		if r.Endpoint == "departureList" {
			last = r.Body
		}
	}
	var listing struct {
		Stations []struct {
			ID string `json:"id"`
		} `json:"stations"`
	}
	if err := json.Unmarshal(last, &listing); err != nil {
		t.Fatalf("json.Unmarshal(departureList request %s) = %v", last, err)
	}
	var ids []string
	for _, s := range listing.Stations {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestConfiguredStationIDNeedsNoLookup(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		// Not even a broken cache file matters.
		writeFile(t, f.path("stations.json"), "{broken")

		f.service.View(context.Background())

		if got := f.requests("checkName"); got != 0 {
			t.Errorf("View() looked up %d stations that have an ID, want 0", got)
		}
		if got := readFile(t, f.path("stations.json")); got != "{broken" {
			t.Errorf("station cache was rewritten to %q without need", got)
		}
		if got := f.log.count("WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert"); got != 0 {
			t.Errorf("station cache was read %d times without need", got)
		}
	})
}

func TestStationIsLookedUpOnceAndRemembered(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("config.json"), withoutStationID(t))
		f.geofox.Respond("checkName", geofoxtest.Response{Body: weistritzAnswer})
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

		first := f.service.View(context.Background())
		time.Sleep(15 * time.Second)
		f.newService(t).View(context.Background())

		if len(first.Rows) != 1 {
			t.Fatalf("View() = %d rows, error %q; want 1 row", len(first.Rows), first.Error)
		}
		if got := f.requests("checkName"); got != 1 {
			t.Errorf("two fetches, one after a restart, looked the station up %d times, want once", got)
		}
		if diff := cmp.Diff([]string{"Master:82039", "Master:82015"}, requestedStationIDs(t, f)); diff != "" {
			t.Errorf("departures were requested for other stations (-want +got):\n%s", diff)
		}
		want := "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n"
		if got := readFile(t, f.path("stations.json")); got != want {
			t.Errorf("station cache = %q, want %q", got, want)
		}
		if info, err := os.Stat(f.path("stations.json")); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("station cache has mode %v (error %v), want 0600", info.Mode().Perm(), err)
		}
	})
}

func TestStationCacheEntries(t *testing.T) {
	tests := []struct {
		name  string
		cache string
		// wantLookup reports whether Geofox has to be asked.
		wantLookup bool
		// wantCache is the file afterwards; empty means unchanged.
		wantCache   string
		wantWarning string
	}{
		{
			name:  "remembered ID",
			cache: `{"hamburg|weistritzstrasse": "Master:82039"}`,
		},
		{
			name:  "remembered under another spelling",
			cache: `{"HAMBURG|Weistritzstraße": "Master:82039"}`,
			// Keys are compared as they are; only new keys are folded.
			wantLookup: true,
			wantCache:  "{\n  \"HAMBURG|Weistritzstraße\": \"Master:82039\",\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
		},
		{
			name:       "foreign entries are kept",
			cache:      `{"zebra": ["a", {"b": 1}], "hamburg|weistritzstrasse": "  ", "kiel|hbf <süd> & co": "Master:1", "zebra": null}`,
			wantLookup: true,
			wantCache:  "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\",\n  \"kiel|hbf <süd> & co\": \"Master:1\",\n  \"zebra\": null\n}\n",
		},
		{
			name:       "ID of the wrong type",
			cache:      `{"hamburg|weistritzstrasse": 82039}`,
			wantLookup: true,
			wantCache:  "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
		},
		{
			name:        "list instead of object",
			cache:       `["Master:82039"]`,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert",
		},
		{
			name:        "truncated file",
			cache:       `{"hamburg|weistritzstrasse": "Master:8`,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert",
		},
		{
			name:        "JSON null",
			cache:       `null`,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert",
		},
		{
			name:        "empty file",
			cache:       ``,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert",
		},
		{
			name:        "two documents",
			cache:       `{"a": "b"} {"c": "d"}`,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache hat ein ungültiges Format und wird ignoriert",
		},
		{
			name:        "huge file",
			cache:       `{"a": "` + strings.Repeat("x", maxStationCacheBytes) + `"}`,
			wantLookup:  true,
			wantCache:   "{\n  \"hamburg|weistritzstrasse\": \"Master:82039\"\n}\n",
			wantWarning: "WARN Haltestellen-Cache wird ignoriert",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), withoutStationID(t))
				writeFile(t, f.path("stations.json"), test.cache)
				f.geofox.Respond("checkName", geofoxtest.Response{Body: weistritzAnswer})
				f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

				got := f.service.View(context.Background())

				if len(got.Rows) != 1 {
					t.Fatalf("View() = %d rows, error %q; want 1 row", len(got.Rows), got.Error)
				}
				if looked := f.requests("checkName") == 1; looked != test.wantLookup {
					t.Errorf("View() asked Geofox for the station: %t, want %t", looked, test.wantLookup)
				}
				wantCache := test.wantCache
				if wantCache == "" {
					wantCache = test.cache
				}
				if got := readFile(t, f.path("stations.json")); got != wantCache {
					t.Errorf("station cache = %q, want %q", got, wantCache)
				}
				if test.wantWarning != "" && f.log.count(test.wantWarning) != 1 {
					t.Errorf("log lacks the message %q", test.wantWarning)
				}
			})
		})
	}
}

func TestStationLookupWorksWithoutWritableCache(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("config.json"), withoutStationID(t))
		// A directory in place of the file can neither be read nor replaced.
		if err := os.MkdirAll(f.path("stations.json/occupied"), 0o700); err != nil {
			t.Fatalf("os.MkdirAll = %v", err)
		}
		f.geofox.Respond("checkName", geofoxtest.Response{Body: weistritzAnswer})
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

		got := f.service.View(context.Background())

		if len(got.Rows) != 1 || got.Error != "" {
			t.Errorf("View() = %d rows, error %q; want 1 row despite the unusable station cache", len(got.Rows), got.Error)
		}
		for _, warning := range []string{"WARN Haltestellen-Cache wird ignoriert", "WARN Haltestellen-Cache konnte nicht gespeichert werden"} {
			if f.log.count(warning) != 1 {
				t.Errorf("log lacks the message %q", warning)
			}
		}
	})
}

func TestUnknownStationFailsTheFetch(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("config.json"), withoutStationID(t))
		f.geofox.Respond("checkName", geofoxtest.Response{Body: `{"returnCode":"OK","results":[]}`})
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

		got := f.service.View(context.Background())

		if want := "Geofox ist nicht erreichbar – letzter Stand wird verwendet."; got.Error != want || len(got.Rows) != 0 {
			t.Errorf("View() = %d rows, error %q; want no rows and %q", len(got.Rows), got.Error, want)
		}
		if got := f.requests("departureList"); got != 0 {
			t.Errorf("View() requested departures %d times without knowing the station, want 0", got)
		}
		if _, err := os.Stat(f.path("stations.json")); err == nil {
			t.Errorf("a failed lookup wrote the station cache")
		}
	})
}
