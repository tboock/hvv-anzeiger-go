package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// minimal is the smallest valid document of the current schema.
const minimal = `{
  "api": {"base_url": "https://gti.geofox.de/gti/public"},
  "display": {},
  "stations": [{"name": "Hafen", "routes": [{"line": "62", "destination": "Finkenwerder"}]}]
}`

func TestParseAppliesSchemaDefaults(t *testing.T) {
	got, err := Parse([]byte(minimal))

	if err != nil {
		t.Fatalf("Parse(minimal) = %v, want nil", err)
	}
	want := &Config{
		API: API{
			BaseURL:               "https://gti.geofox.de/gti/public",
			Version:               63,
			RefreshSeconds:        15,
			RequestTimeoutSeconds: 8,
			MaxDepartures:         5,
			MaxTimeOffsetMinutes:  90,
			MaxStaleAgeMinutes:    5,
		},
		Display:       Display{ShowStationLabel: true, TimeMode: "countdown", MinuteUnit: "min"},
		NightShutdown: NightShutdown{Start: "21:00", End: "06:30"},
		Stations: []Station{{
			Name:   "Hafen",
			City:   "Hamburg",
			Label:  "H",
			Routes: []Route{{Line: "62", Destination: "Finkenwerder"}},
		}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Parse(minimal) (-want +got):\n%s", diff)
	}
}

// edit returns the minimal document with one piece of text replaced.
func edit(t *testing.T, old, replacement string) []byte {
	t.Helper()
	if !strings.Contains(minimal, old) {
		t.Fatalf("minimal document does not contain %q", old)
	}
	return []byte(strings.Replace(minimal, old, replacement, 1))
}

func TestFieldsOutsideSchemaAreRejected(t *testing.T) {
	tests := []struct {
		name      string
		old       string
		new       string
		wantField string // the object that holds the stray field
		wantName  string // the stray field itself
	}{
		{
			name: "top level", old: `"display": {}`, new: `"display": {}, "credentials": {"password": "secret"}`,
			wantField: "", wantName: "credentials",
		},
		{
			name: "section", old: `"api": {`, new: `"api": {"application_id": "secret", `,
			wantField: "api", wantName: "api.application_id",
		},
		{
			name: "station", old: `{"name": "Hafen"`, new: `{"token": "secret", "name": "Hafen"`,
			wantField: "stations[0]", wantName: "stations[0].token",
		},
		{
			name: "route", old: `{"line": "62"`, new: `{"token": "secret", "line": "62"`,
			wantField: "stations[0].routes", wantName: "stations[0].routes.token",
		},
		{
			name: "name that needs quoting", old: `"display": {}`, new: `"display": {"zeile\n2": 1}`,
			wantField: "display", wantName: `display.zeile\n2`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload := edit(t, test.old, test.new)

			// A document that may come from anywhere is rejected without
			// repeating what it contains.
			_, err := Parse(payload)
			var rejection *ValidationError
			if !errors.As(err, &rejection) {
				t.Fatalf("Parse() error = %v, want *ValidationError", err)
			}
			if rejection.Message != msgUnknownFields || rejection.Field != test.wantField {
				t.Errorf("Parse() rejection = %q at %q, want %q at %q", rejection.Message, rejection.Field, msgUnknownFields, test.wantField)
			}

			// The active file is the operator's own; they are told what to
			// remove and how a file of an earlier format is converted.
			want := `Konfigurationsdatei enthält das unbekannte Feld "` + test.wantName + `"; ` +
				"Dateien eines früheren Formats wandelt hvv-anzeiger config-convert um"
			store := newTestStore(t, payload)
			_, err = Load(store.Path())
			if got := messageOf(err); got != want {
				t.Errorf("Load() message = %q, want %q", got, want)
			}
			_, _, err = store.Current()
			if !errors.As(err, &rejection) {
				t.Fatalf("Current() error = %v, want *ValidationError", err)
			}
			if rejection.Message != want || rejection.Field != test.wantField {
				t.Errorf("Current() rejection = %q at %q, want %q at %q", rejection.Message, rejection.Field, want, test.wantField)
			}
		})
	}
}

func TestValidationErrorNamesFieldAndMessage(t *testing.T) {
	tests := []struct {
		name        string
		old         string
		new         string
		wantField   string
		wantMessage string
	}{
		{
			name: "missing base URL", old: `"base_url": "https://gti.geofox.de/gti/public"`, new: `"version": 63`,
			wantField: "api.base_url", wantMessage: "Pflichtfeld api.base_url fehlt",
		},
		{
			name: "foreign host", old: "gti.geofox.de", new: "example.test",
			wantField: "api.base_url", wantMessage: msgBaseURL,
		},
		{
			name: "unparsable port", old: "gti.geofox.de", new: "gti.geofox.de:https",
			wantField: "api.base_url", wantMessage: "api.base_url ist keine gültige URL",
		},
		{
			name: "port with a sign", old: "gti.geofox.de", new: "gti.geofox.de:+443",
			wantField: "api.base_url", wantMessage: "api.base_url ist keine gültige URL",
		},
		{
			name: "IPv6 literal", old: "gti.geofox.de", new: "[::1]",
			wantField: "api.base_url", wantMessage: "api.base_url ist keine gültige URL",
		},
		{
			name: "scheme with an invalid character", old: "https://", new: "h_ttps://",
			wantField: "api.base_url", wantMessage: msgBaseURL,
		},
		{
			name: "scheme starting with a digit", old: "https://", new: "1https://",
			wantField: "api.base_url", wantMessage: msgBaseURL,
		},
		{
			name: "wrong type in section", old: `"api": {`, new: `"api": {"refresh_seconds": "15", `,
			wantField: "api.refresh_seconds", wantMessage: "Ungültiger Datentyp für refresh_seconds",
		},
		{
			name: "refresh below limit", old: `"api": {`, new: `"api": {"refresh_seconds": 14, `,
			wantField: "api.refresh_seconds", wantMessage: "api.refresh_seconds muss mindestens 15 sein",
		},
		{
			name: "timeout too small to represent", old: `"api": {`, new: `"api": {"request_timeout_seconds": 1e-400, `,
			wantField: "api.request_timeout_seconds", wantMessage: "api.request_timeout_seconds muss größer als 0 sein",
		},
		{
			name: "integer timeout beyond float64", old: `"api": {`, new: `"api": {"request_timeout_seconds": 1` + strings.Repeat("0", 400) + `, `,
			wantField: "api.request_timeout_seconds", wantMessage: msgInvalidValues,
		},
		{
			name: "section is a list", old: `"display": {}`, new: `"display": []`,
			wantField: "display", wantMessage: "Konfigurationsabschnitt muss ein JSON-Objekt sein",
		},
		{
			name: "time mode", old: `"display": {}`, new: `"display": {"time_mode": "clock"}`,
			wantField: "display.time_mode", wantMessage: "display.time_mode muss countdown oder departure_time sein",
		},
		{
			name: "night start", old: `"display": {}`, new: `"display": {}, "night_shutdown": {"start": "9:00"}`,
			wantField: "night_shutdown.start", wantMessage: "night_shutdown.start muss als HH:MM angegeben werden",
		},
		{
			name: "night end with letters", old: `"display": {}`, new: `"display": {}, "night_shutdown": {"end": "ab:cd"}`,
			wantField: "night_shutdown.end", wantMessage: "night_shutdown.end muss als HH:MM angegeben werden",
		},
		{
			name: "night without separator", old: `"display": {}`, new: `"display": {}, "night_shutdown": {"end": "06-30"}`,
			wantField: "night_shutdown.end", wantMessage: "night_shutdown.end muss als HH:MM angegeben werden",
		},
		{
			name: "empty window", old: `"display": {}`, new: `"display": {}, "night_shutdown": {"start": "06:30"}`,
			wantField: "night_shutdown.end", wantMessage: "night_shutdown.start und night_shutdown.end müssen verschieden sein",
		},
		{
			name: "stations is an object", old: `[{"name": "Hafen", "routes": [{"line": "62", "destination": "Finkenwerder"}]}]`, new: `{}`,
			wantField: "stations", wantMessage: "stations muss eine Liste sein",
		},
		{
			name: "no stations", old: `[{"name": "Hafen", "routes": [{"line": "62", "destination": "Finkenwerder"}]}]`, new: `[]`,
			wantField: "stations", wantMessage: "Mindestens eine Haltestelle muss konfiguriert sein",
		},
		{
			name: "station without name", old: `"name": "Hafen", `, new: ``,
			wantField: "stations[0].name", wantMessage: "Pflichtfeld stations[0].name fehlt",
		},
		{
			name: "label too long", old: `"name": "Hafen"`, new: `"name": "Hafen", "label": "LANG"`,
			wantField: "stations[0].label", wantMessage: "stations[0].label muss zwischen 1 und 3 Zeichen lang sein",
		},
		{
			name: "service type is a number", old: `"name": "Hafen"`, new: `"name": "Hafen", "serviceTypes": [1]`,
			wantField: "stations[0].serviceTypes", wantMessage: "Verkehrsmittel müssen Textwerte sein",
		},
		{
			name: "no routes", old: `[{"line": "62", "destination": "Finkenwerder"}]`, new: `[]`,
			wantField: "stations[0].routes", wantMessage: "stations[0].routes darf nicht leer sein",
		},
		{
			name: "route is not an object", old: `{"line": "62", "destination": "Finkenwerder"}`, new: `null`,
			wantField: "stations[0].routes", wantMessage: "Konfigurationsabschnitt muss ein JSON-Objekt sein",
		},
		{
			name: "route without line", old: `"line": "62", `, new: ``,
			wantField: "stations[0].routes.line", wantMessage: "Pflichtfeld stations[0].routes.line fehlt",
		},
		{
			name: "route without destination", old: `, "destination": "Finkenwerder"`, new: ``,
			wantField: "stations[0].routes.destination", wantMessage: "stations[0].routes.destination oder line_id muss gesetzt sein",
		},
		{
			name: "unknown filter mode", old: `"line": "62"`, new: `"line": "62", "filter_mode": "via", "filter_station_ids": ["Master:1"]`,
			wantField: "stations[0].routes.filter_mode", wantMessage: "stations[0].routes.filter_mode muss direction oder destination sein",
		},
		{
			name: "filter without stops", old: `"line": "62"`, new: `"line": "62", "filter_mode": "direction"`,
			wantField: "stations[0].routes.filter_station_ids", wantMessage: "stations[0].routes.filter_station_ids muss für einen Filter gesetzt sein",
		},
		{
			name: "stops without filter", old: `"line": "62"`, new: `"line": "62", "filter_station_ids": ["Master:1"]`,
			wantField: "stations[0].routes.filter_mode", wantMessage: "stations[0].routes.filter_mode muss für filter_station_ids gesetzt sein",
		},
		{
			name: "filter stop is a number", old: `"line": "62"`, new: `"line": "62", "filter_station_ids": [1]`,
			wantField: "stations[0].routes.filter_station_ids", wantMessage: "Filter-IDs müssen Textwerte sein",
		},
		{
			name: "text with a lone surrogate", old: `"Hafen"`, new: "\"Hafen\x5cud83d\"",
			wantField: "stations[0].name", wantMessage: "Text enthält ungültige Unicode-Zeichen",
		},
		{
			name:      "duplicate labels",
			old:       `{"name": "Hafen", "routes": [{"line": "62", "destination": "Finkenwerder"}]}`,
			new:       `{"name": "Hafen", "routes": [{"line": "62", "destination": "Finkenwerder"}]}, {"name": "Hauptbahnhof", "routes": [{"line": "U1", "destination": "Ohlstedt"}]}`,
			wantField: "stations", wantMessage: "stations[].label muss pro Haltestelle eindeutig sein",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Parse(edit(t, test.old, test.new))

			var rejection *ValidationError
			if !errors.As(err, &rejection) {
				t.Fatalf("Parse() error = %v, want *ValidationError", err)
			}
			if rejection.Field != test.wantField {
				t.Errorf("Parse() error field = %q, want %q", rejection.Field, test.wantField)
			}
			if rejection.Message != test.wantMessage || err.Error() != test.wantMessage {
				t.Errorf("Parse() error message = %q, want %q", rejection.Message, test.wantMessage)
			}
		})
	}
}

func TestParseRejectsDocumentsThatAreNotConfigurations(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    string
	}{
		{name: "not JSON", payload: "invalid", want: msgInvalidJSON},
		{name: "list", payload: "[]", want: msgNeedsSections},
		{name: "empty object", payload: "{}", want: msgNeedsSections},
		{name: "oversized", payload: strings.Repeat(" ", MaxBytes+1), want: "Datei ist zu groß (höchstens 256 KiB)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Parse([]byte(test.payload))
			if got := messageOf(err); got != test.want {
				t.Errorf("Parse() message = %q, want %q", got, test.want)
			}
		})
	}
}

func TestEncodeNormalizesAndRoundTrips(t *testing.T) {
	config := &Config{
		API: API{
			BaseURL:               "https://gti.geofox.de/gti/public/",
			Version:               63,
			RefreshSeconds:        30,
			RequestTimeoutSeconds: 2.5,
			MaxDepartures:         4,
			MaxTimeOffsetMinutes:  60,
			MaxStaleAgeMinutes:    3,
		},
		Display:       Display{TimeMode: " departure_time ", MinuteUnit: "none"},
		NightShutdown: NightShutdown{Enabled: true, Start: "23:00", End: "05:00"},
		Stations: []Station{{
			Name:  "Landungsbrücken",
			City:  "Hamburg",
			ID:    "Master:10952",
			Label: " l ",
			Routes: []Route{{
				Line:             " U3 ",
				LineID:           "HHA-U:U3_HHA-U",
				Product:          "UBAHN",
				FilterMode:       "direction",
				FilterStationIDs: []string{" Master:1 ", "", "Master:2"},
			}},
		}},
	}

	data, err := Encode(config)

	if err != nil {
		t.Fatalf("Encode() = %v, want nil", err)
	}
	want := `{
  "api": {
    "base_url": "https://gti.geofox.de/gti/public",
    "version": 63,
    "refresh_seconds": 30,
    "request_timeout_seconds": 2.5,
    "max_departures": 4,
    "max_time_offset_minutes": 60,
    "max_stale_age_minutes": 3
  },
  "display": {
    "show_station_label": false,
    "time_mode": "departure_time",
    "minute_unit": "none"
  },
  "night_shutdown": {
    "enabled": true,
    "start": "23:00",
    "end": "05:00"
  },
  "stations": [
    {
      "name": "Landungsbrücken",
      "city": "Hamburg",
      "id": "Master:10952",
      "label": "L",
      "serviceTypes": [],
      "routes": [
        {
          "line": "U3",
          "destination": "",
          "line_id": "HHA-U:U3_HHA-U",
          "product": "UBAHN",
          "filter_mode": "direction",
          "filter_station_ids": [
            "Master:1",
            "Master:2"
          ]
        }
      ]
    }
  ]
}
`
	if diff := cmp.Diff(want, string(data)); diff != "" {
		t.Errorf("Encode() (-want +got):\n%s", diff)
	}
	if config.Stations[0].Label != " l " {
		t.Errorf("Encode() modified its argument: label = %q", config.Stations[0].Label)
	}

	parsed, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse(Encode(config)) = %v", err)
	}
	again, err := Encode(parsed)
	if err != nil {
		t.Fatalf("Encode(Parse(...)) = %v", err)
	}
	if string(again) != string(data) {
		t.Errorf("encoding is not stable:\n%s", cmp.Diff(string(data), string(again)))
	}
}

func TestExportWritesEnvelopeInFileLayout(t *testing.T) {
	got, err := Export(exampleConfig(t))
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}
	if diff := cmp.Diff(string(readGolden(t, "export-example.json")), string(got)); diff != "" {
		t.Errorf("Export() (-want +got):\n%s", diff)
	}
}

func TestEncodeAndExportRejectInvalidOrOversizedConfigurations(t *testing.T) {
	invalid := exampleConfig(t)
	invalid.API.MaxDepartures = 6
	huge := exampleConfig(t)
	huge.Stations[0].Name = strings.Repeat("x", MaxBytes)
	tests := []struct {
		name   string
		config *Config
		want   string
	}{
		{name: "invalid", config: invalid, want: "api.max_departures muss zwischen 1 und 5 liegen"},
		{name: "oversized", config: huge, want: "Datei ist zu groß (höchstens 256 KiB)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Encode(test.config)
			if got := messageOf(err); got != test.want {
				t.Errorf("Encode() message = %q, want %q", got, test.want)
			}
			_, err = Export(test.config)
			if got := messageOf(err); got != test.want {
				t.Errorf("Export() message = %q, want %q", got, test.want)
			}
		})
	}
}

func TestTimeoutIsWrittenAsShortestNumber(t *testing.T) {
	tests := []struct {
		timeout float64
		want    string
	}{
		{timeout: 8, want: `"request_timeout_seconds": 8,`},
		{timeout: 8.5, want: `"request_timeout_seconds": 8.5,`},
		{timeout: 0.25, want: `"request_timeout_seconds": 0.25,`},
		{timeout: 1e-7, want: `"request_timeout_seconds": 1e-07,`},
		{timeout: 3e21, want: `"request_timeout_seconds": 3e+21,`},
	}
	for _, test := range tests {
		config := exampleConfig(t)
		config.API.RequestTimeoutSeconds = test.timeout
		data, err := Encode(config)
		if err != nil {
			t.Errorf("Encode(timeout %v) = %v, want nil", test.timeout, err)
			continue
		}
		if !strings.Contains(string(data), test.want) {
			t.Errorf("Encode(timeout %v) does not contain %s", test.timeout, test.want)
		}
		parsed, err := Parse(data)
		if err != nil {
			t.Errorf("Parse(Encode(timeout %v)) = %v", test.timeout, err)
			continue
		}
		if got := parsed.API.RequestTimeoutSeconds; got != test.timeout {
			t.Errorf("timeout after a round trip = %v, want %v", got, test.timeout)
		}
	}
}

func TestMarshalJSONWritesNullsAndEmptyLists(t *testing.T) {
	config := &Config{
		API:      API{BaseURL: "https://gti.geofox.de/gti/public", Version: 63, RequestTimeoutSeconds: 8},
		Stations: []Station{{Name: "<Hafen> & \"Kai\"", Routes: []Route{{Line: "62"}}}},
	}

	data, err := json.Marshal(config)

	if err != nil {
		t.Fatalf("json.Marshal(config) = %v", err)
	}
	// encoding/json escapes <, > and & of what a Marshaler returns.
	const escape = "\x5cu"
	want := `{"api":{"base_url":"https://gti.geofox.de/gti/public","version":63,"refresh_seconds":0,` +
		`"request_timeout_seconds":8,"max_departures":0,"max_time_offset_minutes":0,"max_stale_age_minutes":0},` +
		`"display":{"show_station_label":false,"time_mode":"","minute_unit":""},` +
		`"night_shutdown":{"enabled":false,"start":"","end":""},` +
		`"stations":[{"name":"` + escape + "003cHafen" + escape + "003e " + escape + `0026 \"Kai\"","city":"","id":null,"label":"","serviceTypes":[],` +
		`"routes":[{"line":"62","destination":"","line_id":null,"product":null,"filter_mode":null,"filter_station_ids":[]}]}]}`
	if diff := cmp.Diff(want, string(data)); diff != "" {
		t.Errorf("json.Marshal(config) (-want +got):\n%s", diff)
	}

	station, err := json.Marshal(config.Stations[0])
	if err != nil {
		t.Fatalf("json.Marshal(station) = %v", err)
	}
	if !strings.Contains(string(station), `"id":null`) || !strings.Contains(string(station), `"serviceTypes":[]`) {
		t.Errorf("json.Marshal(station) = %s, want null id and empty list", station)
	}
	route, err := json.Marshal(Route{Line: "62", LineID: "line:62"})
	if err != nil {
		t.Fatalf("json.Marshal(route) = %v", err)
	}
	if want := `{"line":"62","destination":"","line_id":"line:62","product":null,"filter_mode":null,"filter_station_ids":[]}`; string(route) != want {
		t.Errorf("json.Marshal(route) = %s, want %s", route, want)
	}

	// The tags let other packages decode fragments such as a station list.
	var decoded []Station
	if err := json.Unmarshal([]byte(`[{"name":"Hafen","id":null,"routes":[{"line":"62","line_id":null}]}]`), &decoded); err != nil {
		t.Fatalf("json.Unmarshal(stations) = %v", err)
	}
	wantStations := []Station{{Name: "Hafen", Routes: []Route{{Line: "62"}}}}
	if diff := cmp.Diff(wantStations, decoded); diff != "" {
		t.Errorf("json.Unmarshal(stations) (-want +got):\n%s", diff)
	}
}

func TestMarshalJSONWritesWhatEncodeWrites(t *testing.T) {
	config := exampleConfig(t)
	file, err := Encode(config)
	if err != nil {
		t.Fatalf("Encode(config) = %v", err)
	}

	data, err := json.Marshal(config)

	if err != nil {
		t.Fatalf("json.Marshal(config) = %v", err)
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, data, "", "  "); err != nil {
		t.Fatalf("indent json.Marshal(config): %v", err)
	}
	indented.WriteByte('\n')
	if diff := cmp.Diff(string(file), indented.String()); diff != "" {
		t.Errorf("json.Marshal(config), indented, differs from Encode(config) (-encode +marshal):\n%s", diff)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "config.json")
	writeFile(t, valid, exampleFile(t))
	link := filepath.Join(dir, "mounted.json")
	if err := os.Symlink("config.json", link); err != nil {
		t.Fatalf("create link: %v", err)
	}
	large := filepath.Join(dir, "large.json")
	writeFile(t, large, []byte(strings.Repeat(" ", MaxBytes+1)))
	broken := filepath.Join(dir, "broken.json")
	writeFile(t, broken, []byte("{"))
	missing := filepath.Join(dir, "missing.json")

	for _, path := range []string{valid, link} {
		got, err := Load(path)
		if err != nil {
			t.Errorf("Load(%q) = %v, want nil", path, err)
			continue
		}
		if diff := cmp.Diff(exampleConfig(t), got); diff != "" {
			t.Errorf("Load(%q) (-want +got):\n%s", path, diff)
		}
	}

	_, err := Load(missing)
	if got := messageOf(err); got != "Konfiguration nicht gefunden: "+missing {
		t.Errorf("Load(missing) message = %q, want %q", got, "Konfiguration nicht gefunden: "+missing)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load(missing) error = %v, want it to wrap fs.ErrNotExist", err)
	}
	_, err = Load(dir)
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("Load(directory) message = %q, want %q", got, msgNotRegular)
	}
	_, err = Load(large)
	if got := messageOf(err); got != "Datei ist zu groß (höchstens 256 KiB)" {
		t.Errorf("Load(large) message = %q, want %q", got, "Datei ist zu groß (höchstens 256 KiB)")
	}
	_, err = Load(broken)
	if got := messageOf(err); got != msgInvalidJSON {
		t.Errorf("Load(broken) message = %q, want %q", got, msgInvalidJSON)
	}
}

func TestImportFile(t *testing.T) {
	dir := t.TempDir()
	exported, err := Export(exampleConfig(t))
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}
	path := filepath.Join(dir, "export.json")
	writeFile(t, path, exported)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink("export.json", link); err != nil {
		t.Fatalf("create link: %v", err)
	}

	got, err := ImportFile(path)
	if err != nil {
		t.Fatalf("ImportFile(%q) = %v, want nil", path, err)
	}
	if diff := cmp.Diff(exampleConfig(t), got); diff != "" {
		t.Errorf("ImportFile() (-want +got):\n%s", diff)
	}

	// An import comes from outside; unlike the active file it must be a
	// plain file.
	_, err = ImportFile(link)
	if got := messageOf(err); got != msgNotRegular {
		t.Errorf("ImportFile(link) message = %q, want %q", got, msgNotRegular)
	}
	if _, err := ImportFile(filepath.Join(dir, "missing.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ImportFile(missing) error = %v, want fs.ErrNotExist", err)
	}
}

func TestRevision(t *testing.T) {
	// SHA-256 of the empty input, the well-known test vector.
	const want = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := Revision(nil); got != want {
		t.Errorf("Revision(nil) = %q, want %q", got, want)
	}
	if Revision([]byte("a")) == Revision([]byte("b")) {
		t.Errorf("Revision() is equal for different content")
	}
}

func TestNightShutdownActiveNeedsEnabledValidWindow(t *testing.T) {
	night := time.Date(2026, 7, 27, 23, 30, 0, 0, time.UTC)
	tests := []struct {
		name   string
		window NightShutdown
		want   bool
	}{
		{name: "enabled", window: NightShutdown{Enabled: true, Start: "21:00", End: "06:30"}, want: true},
		{name: "disabled", window: NightShutdown{Start: "21:00", End: "06:30"}, want: false},
		{name: "zero value", window: NightShutdown{Enabled: true}, want: false},
		{name: "invalid end", window: NightShutdown{Enabled: true, Start: "21:00", End: "24:00"}, want: false},
		{name: "invalid minute", window: NightShutdown{Enabled: true, Start: "21:60", End: "06:30"}, want: false},
	}
	for _, test := range tests {
		if got := test.window.Active(night); got != test.want {
			t.Errorf("%s: %+v.Active(23:30) = %t, want %t", test.name, test.window, got, test.want)
		}
	}
}

func TestNightShutdownActive(t *testing.T) {
	var rows []struct {
		Start  string `json:"start"`
		End    string `json:"end"`
		Now    string `json:"now"`
		Active bool   `json:"active"`
	}
	if err := json.Unmarshal(readGolden(t, "night.json"), &rows); err != nil {
		t.Fatalf("parse night.json: %v", err)
	}
	for _, row := range rows {
		now, err := time.Parse(time.RFC3339, row.Now)
		if err != nil {
			t.Fatalf("parse time %q: %v", row.Now, err)
		}
		window := NightShutdown{Enabled: true, Start: row.Start, End: row.End}
		if got := window.Active(now); got != row.Active {
			t.Errorf("NightShutdown{%s-%s}.Active(%s) = %t, want %t", row.Start, row.End, row.Now, got, row.Active)
		}
	}
}
