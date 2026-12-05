package board

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// A source fingerprint as fingerprint returns it.
const testSource = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// testSnapshot returns a snapshot fetched at the given time.
func testSnapshot(fetchedAt time.Time) snapshot {
	return snapshot{
		fetchedAt: fetchedAt,
		departures: []geofox.Departure{
			{Line: "184", Destination: "S Halstenbek", Time: fetchedAt.Add(8 * time.Minute), DelaySeconds: 120, StationLabel: "W", Product: "BUS"},
			{Line: "U2", Destination: "Niendorf <Nord> & \"Süd\"", Time: fetchedAt.Add(10 * time.Minute), DelaySeconds: -60, Cancelled: true},
		},
	}
}

// writeSigned stores payload in the cache file of c, signed with c's key, as
// if c had saved it without validating it.
func writeSigned(t *testing.T, c *cache, payload cachePayload) {
	t.Helper()
	key, err := c.ensureKey()
	if err != nil {
		t.Fatalf("ensureKey() = %v", err)
	}
	encoded := encodeJSON(payload)
	writeFile(t, c.path, string(encodeJSON(cacheFile{SchemaVersion: cacheSchema, Payload: encoded, MAC: hex.EncodeToString(sign(key, encoded))})))
}

func TestCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "departures.json")
	fetchedAt := time.Date(2026, 7, 27, 12, 0, 3, 123456000, berlin(t))
	want := testSnapshot(fetchedAt)

	if err := newCache(path).save(want, testSource); err != nil {
		t.Fatalf("save() = %v", err)
	}
	// Another instance stands for the process after a restart.
	got, err := newCache(path).load(testSource, fetchedAt.Add(time.Minute))
	if err != nil {
		t.Fatalf("load() = %v", err)
	}

	if diff := cmp.Diff(want.departures, got.departures); diff != "" {
		t.Errorf("load() returned other departures than were saved (-want +got):\n%s", diff)
	}
	if !got.fetchedAt.Equal(fetchedAt) {
		t.Errorf("load() fetch time = %v, want %v", got.fetchedAt, fetchedAt)
	}
	for _, name := range []string{"departures.json", "departures.key"} {
		info, err := os.Stat(filepath.Join(dir, "state", name))
		if err != nil {
			t.Fatalf("os.Stat(%s) = %v", name, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s has mode %v, want 0600", name, got)
		}
	}
	if key, err := os.ReadFile(filepath.Join(dir, "state", "departures.key")); err != nil || len(key) != keySize {
		t.Errorf("key file holds %d bytes (error %v), want %d", len(key), err, keySize)
	}
}

func TestCacheSaveKeepsKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "departures.json")
	c := newCache(path)
	now := time.Now()
	if err := c.save(testSnapshot(now), testSource); err != nil {
		t.Fatalf("first save() = %v", err)
	}
	first, err := os.ReadFile(c.keyPath)
	if err != nil {
		t.Fatalf("os.ReadFile(key) = %v", err)
	}

	if err := c.save(snapshot{fetchedAt: now}, testSource); err != nil {
		t.Fatalf("second save() = %v", err)
	}

	second, err := os.ReadFile(c.keyPath)
	if err != nil {
		t.Fatalf("os.ReadFile(key) = %v", err)
	}
	if string(first) != string(second) {
		t.Errorf("save() replaced a valid key")
	}
	got, err := c.load(testSource, now)
	if err != nil || len(got.departures) != 0 {
		t.Errorf("load() of an empty snapshot = %d departures, %v; want none and no error", len(got.departures), err)
	}
}

func TestCacheLoadWithoutUsableFile(t *testing.T) {
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	other := strings.Repeat("f", 64)
	tests := []struct {
		name string
		// damage changes the files of a cache that holds a valid snapshot
		// fetched at now.
		damage func(t *testing.T, c *cache)
		source string
		// wantNone reports that the outcome is the expected absence of a
		// cache rather than a fault.
		wantNone bool
	}{
		{
			name:     "no file",
			damage:   func(t *testing.T, c *cache) { removeFile(t, c.path) },
			wantNone: true,
		},
		{
			name:     "file of another schema version",
			damage:   func(t *testing.T, c *cache) { writeFile(t, c.path, `{"schema_version":3}`) },
			wantNone: true,
		},
		{
			name:   "other configuration",
			damage: func(*testing.T, *cache) {},
			source: other,
		},
		{
			name:   "not JSON",
			damage: func(t *testing.T, c *cache) { writeFile(t, c.path, "{broken") },
		},
		{
			name:   "not an object",
			damage: func(t *testing.T, c *cache) { writeFile(t, c.path, "[]") },
		},
		{
			name:   "too large",
			damage: func(t *testing.T, c *cache) { writeFile(t, c.path, strings.Repeat(" ", maxCacheBytes+1)) },
		},
		{
			name: "changed payload",
			damage: func(t *testing.T, c *cache) {
				content := readFile(t, c.path)
				// Flip one character of the base64 payload.
				at := strings.Index(content, `"payload":"`) + len(`"payload":"`)
				flipped := "A"
				if content[at] == 'A' {
					flipped = "B"
				}
				writeFile(t, c.path, content[:at]+flipped+content[at+1:])
			},
		},
		{
			name: "signature that is not hexadecimal",
			damage: func(t *testing.T, c *cache) {
				writeFile(t, c.path, `{"schema_version":2,"payload":"e30=","mac":"not hex"}`)
			},
		},
		{
			name:   "no key",
			damage: func(t *testing.T, c *cache) { removeFile(t, c.keyPath) },
		},
		{
			name:   "short key",
			damage: func(t *testing.T, c *cache) { writeFile(t, c.keyPath, "short") },
		},
		{
			name:   "key of another installation",
			damage: func(t *testing.T, c *cache) { writeFile(t, c.keyPath, strings.Repeat("k", keySize)) },
		},
		{
			name: "payload that is not an object",
			damage: func(t *testing.T, c *cache) {
				key, err := c.loadKey()
				if err != nil {
					t.Fatalf("loadKey() = %v", err)
				}
				payload := []byte("[]")
				writeFile(t, c.path, string(encodeJSON(cacheFile{SchemaVersion: cacheSchema, Payload: payload, MAC: hex.EncodeToString(sign(key, payload))})))
			},
		},
		{
			name: "fetched in the future",
			damage: func(t *testing.T, c *cache) {
				writeSigned(t, c, cachePayload{Source: testSource, FetchedAt: now.Add(6 * time.Second).Format(time.RFC3339Nano)})
			},
		},
		{
			name: "fetch time without zone",
			damage: func(t *testing.T, c *cache) {
				writeSigned(t, c, cachePayload{Source: testSource, FetchedAt: "2026-07-27T12:00:00"})
			},
		},
		{
			name: "too many departures",
			damage: func(t *testing.T, c *cache) {
				writeSigned(t, c, cachePayload{
					Source:     testSource,
					FetchedAt:  now.Format(time.RFC3339Nano),
					Departures: make([]cachedDeparture, maxFetched+1),
				})
			},
		},
	}
	// Each of these departures is signed correctly but must not be shown.
	valid := cachedDeparture{Line: "U2", Destination: "Niendorf Nord", DepartureTime: now.Add(time.Minute).Format(time.RFC3339Nano)}
	for name, spoil := range map[string]func(d *cachedDeparture){
		"blank line":                      func(d *cachedDeparture) { d.Line = "  " },
		"empty destination":               func(d *cachedDeparture) { d.Destination = "" },
		"control character":               func(d *cachedDeparture) { d.Destination = "Niendorf\x00Nord" },
		"line break in the station label": func(d *cachedDeparture) { d.StationLabel = "W\n" },
		"overlong product":                func(d *cachedDeparture) { d.Product = strings.Repeat("ü", maxCacheText+1) },
		"departure time without zone":     func(d *cachedDeparture) { d.DepartureTime = "2026-07-27T12:01:00" },
		"delay of more than a day":        func(d *cachedDeparture) { d.DelaySeconds = maxCacheDelay + 1 },
		"negative delay beyond a day":     func(d *cachedDeparture) { d.DelaySeconds = -maxCacheDelay - 1 },
	} {
		tests = append(tests, struct {
			name     string
			damage   func(t *testing.T, c *cache)
			source   string
			wantNone bool
		}{
			name: "departure with " + name,
			damage: func(t *testing.T, c *cache) {
				departure := valid
				spoil(&departure)
				writeSigned(t, c, cachePayload{Source: testSource, FetchedAt: now.Format(time.RFC3339Nano), Departures: []cachedDeparture{valid, departure}})
			},
		})
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := newCache(filepath.Join(t.TempDir(), "departures.json"))
			if err := c.save(testSnapshot(now), testSource); err != nil {
				t.Fatalf("save() = %v", err)
			}
			test.damage(t, c)
			source := test.source
			if source == "" {
				source = testSource
			}

			got, err := c.load(source, now)

			if err == nil {
				t.Fatalf("load() = %+v, nil; want an error", got)
			}
			if none := errors.Is(err, errNoCache); none != test.wantNone {
				t.Errorf("load() = %v; reports the absence of a cache: %t, want %t", err, none, test.wantNone)
			}
		})
	}
}

func TestCacheAcceptsLimits(t *testing.T) {
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	c := newCache(filepath.Join(t.TempDir(), "departures.json"))
	// The longest texts in the widest encoding, the largest delays and a
	// clock that is slightly behind the one that wrote the cache.
	wide := strings.Repeat("😀", maxCacheText)
	full := snapshot{fetchedAt: now.Add(maxFutureSkew)}
	for i := range maxFetched {
		delay := maxCacheDelay
		if i%2 == 1 {
			delay = -maxCacheDelay
		}
		full.departures = append(full.departures, geofox.Departure{
			Line: wide, Destination: wide, StationLabel: wide, Product: wide,
			Time: now.Add(time.Duration(i) * time.Minute), DelaySeconds: delay, Cancelled: i%3 == 0,
		})
	}

	if err := c.save(full, testSource); err != nil {
		t.Fatalf("save(largest snapshot) = %v", err)
	}
	got, err := c.load(testSource, now)
	if err != nil {
		t.Fatalf("load(largest snapshot) = %v", err)
	}

	if diff := cmp.Diff(full.departures, got.departures); diff != "" {
		t.Errorf("load() returned other departures than were saved (-want +got):\n%s", diff)
	}
	if info, err := os.Stat(c.path); err != nil || info.Size() > maxCacheBytes {
		t.Errorf("largest cache file has %d bytes (error %v), want at most %d", info.Size(), err, maxCacheBytes)
	}
}

func TestCacheSaveRejectsWhatItCouldNotLoad(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name     string
		snapshot snapshot
	}{
		{name: "too many departures", snapshot: snapshot{fetchedAt: now, departures: make([]geofox.Departure, maxFetched+1)}},
		{name: "departure without destination", snapshot: snapshot{fetchedAt: now, departures: []geofox.Departure{{Line: "U2", Time: now}}}},
		{name: "departure with a control character", snapshot: snapshot{fetchedAt: now, departures: []geofox.Departure{{Line: "U\t2", Destination: "Ziel", Time: now}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := newCache(filepath.Join(t.TempDir(), "departures.json"))
			previous := testSnapshot(now)
			if err := c.save(previous, testSource); err != nil {
				t.Fatalf("save(valid snapshot) = %v", err)
			}

			if err := c.save(test.snapshot, testSource); err == nil {
				t.Errorf("save() = nil, want an error")
			}

			got, err := c.load(testSource, now)
			if err != nil {
				t.Fatalf("load() after a refused save = %v, want the previous snapshot", err)
			}
			if diff := cmp.Diff(previous.departures, got.departures); diff != "" {
				t.Errorf("a refused save changed the cache (-want +got):\n%s", diff)
			}
		})
	}
}

func TestCacheSaveReplacesUnusableKey(t *testing.T) {
	c := newCache(filepath.Join(t.TempDir(), "departures.json"))
	// As after a first start that was interrupted while writing the key.
	writeFile(t, c.keyPath, "partial")
	now := time.Now()

	if err := c.save(testSnapshot(now), testSource); err != nil {
		t.Fatalf("save() = %v", err)
	}

	if _, err := c.load(testSource, now); err != nil {
		t.Errorf("load() after the key was replaced = %v", err)
	}
}

func TestFingerprint(t *testing.T) {
	base := func() *config.Config {
		return &config.Config{
			API: config.API{BaseURL: "https://gti.geofox.de/gti/public", Version: 63, MaxTimeOffsetMinutes: 90, RefreshSeconds: 15},
			Stations: []config.Station{{
				Name: "Weistritzstraße", City: "Hamburg", ID: "Master:82039", Label: "W",
				Routes: []config.Route{{Line: "186", Destination: "S Othmarschen", FilterStationIDs: []string{"a", "b"}}},
			}},
		}
	}
	reference := fingerprint(base())
	if len(reference) != 64 || strings.Trim(reference, "0123456789abcdef") != "" {
		t.Fatalf("fingerprint() = %q, want 64 hexadecimal digits", reference)
	}

	changes := []struct {
		name string
		edit func(c *config.Config)
		// wantSame reports that the edit does not change what Geofox is
		// asked, so the cached departures stay valid.
		wantSame bool
	}{
		{name: "base URL", edit: func(c *config.Config) { c.API.BaseURL += "/v2" }},
		{name: "protocol version", edit: func(c *config.Config) { c.API.Version = 64 }},
		{name: "time offset", edit: func(c *config.Config) { c.API.MaxTimeOffsetMinutes = 60 }},
		{name: "station name", edit: func(c *config.Config) { c.Stations[0].Name = "Andere" }},
		{name: "station city", edit: func(c *config.Config) { c.Stations[0].City = "Kiel" }},
		{name: "station ID", edit: func(c *config.Config) { c.Stations[0].ID = "Master:1" }},
		{name: "station label", edit: func(c *config.Config) { c.Stations[0].Label = "X" }},
		{name: "route line", edit: func(c *config.Config) { c.Stations[0].Routes[0].Line = "184" }},
		{name: "route destination", edit: func(c *config.Config) { c.Stations[0].Routes[0].Destination = "Ziel" }},
		{name: "route line ID", edit: func(c *config.Config) { c.Stations[0].Routes[0].LineID = "line:186" }},
		{name: "route product", edit: func(c *config.Config) { c.Stations[0].Routes[0].Product = "BUS" }},
		{name: "route filter mode", edit: func(c *config.Config) { c.Stations[0].Routes[0].FilterMode = "direction" }},
		{name: "filter stations", edit: func(c *config.Config) { c.Stations[0].Routes[0].FilterStationIDs = []string{"ab"} }},
		{name: "another route", edit: func(c *config.Config) { c.Stations[0].Routes = append(c.Stations[0].Routes, config.Route{Line: "184"}) }},
		{name: "another station", edit: func(c *config.Config) { c.Stations = append(c.Stations, config.Station{Name: "Zweite"}) }},
		{name: "text moved between fields", edit: func(c *config.Config) {
			c.Stations[0].Name, c.Stations[0].City = "Weistritzstraß", "eHamburg"
		}},
		{name: "refresh interval", edit: func(c *config.Config) { c.API.RefreshSeconds = 60 }, wantSame: true},
		{name: "display", edit: func(c *config.Config) { c.Display.TimeMode = "departure_time" }, wantSame: true},
		{name: "night window", edit: func(c *config.Config) { c.NightShutdown.Enabled = true }, wantSame: true},
		{name: "service types", edit: func(c *config.Config) { c.Stations[0].ServiceTypes = []string{"bus"} }, wantSame: true},
	}
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			changed := base()
			change.edit(changed)
			if same := fingerprint(changed) == reference; same != change.wantSame {
				t.Errorf("fingerprint() after a change of the %s stays the same: %t, want %t", change.name, same, change.wantSame)
			}
		})
	}
}

// removeFile deletes a file that must exist.
func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("os.Remove(%q) = %v", path, err)
	}
}

// readFile returns the content of a file that must exist.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	return string(data)
}
