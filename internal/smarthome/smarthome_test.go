package smarthome

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // The tests must not depend on the host's zone database.

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// A tableRow is a departure in the JSON form of the public API, as
// testdata/payloads.json holds it.
type tableRow struct {
	Line          string  `json:"line"`
	Product       *string `json:"product"`
	Destination   string  `json:"destination"`
	Station       string  `json:"station"`
	Time          string  `json:"time"`
	DepartureTime string  `json:"departure_time"`
	DisplayTime   string  `json:"display_time"`
	Minutes       int     `json:"minutes"`
	TimeMode      string  `json:"time_mode"`
	DelaySeconds  int     `json:"delay_seconds"`
	Cancelled     bool    `json:"cancelled"`
}

// A tableView is the state of the board a case of testdata/payloads.json
// starts from.
type tableView struct {
	Departures     []tableRow `json:"departures"`
	Error          *string    `json:"error"`
	DataAgeSeconds *int       `json:"data_age_seconds"`
	Stale          bool       `json:"stale"`
	Expired        bool       `json:"expired"`
	LastUpdated    *string    `json:"last_updated"`
}

// parseTime parses a time in the form testdata/payloads.json uses.
func parseTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("time.Parse(%q) = %v", value, err)
	}
	return at
}

// berlin returns the time zone of the timetable.
func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("time.LoadLocation(Europe/Berlin) = %v", err)
	}
	return loc
}

// view returns the state in the form Build takes.
func (v tableView) view(t *testing.T, loc *time.Location) board.View {
	t.Helper()
	view := board.View{Stale: v.Stale, Expired: v.Expired}
	for _, d := range v.Departures {
		row := board.Row{
			Line:          d.Line,
			Destination:   d.Destination,
			Station:       d.Station,
			Time:          d.Time,
			DepartureTime: parseTime(t, d.DepartureTime).In(loc),
			DisplayTime:   d.DisplayTime,
			Minutes:       d.Minutes,
			TimeMode:      d.TimeMode,
			DelaySeconds:  d.DelaySeconds,
			Cancelled:     d.Cancelled,
		}
		if d.Product != nil {
			row.Product = *d.Product
		}
		view.Rows = append(view.Rows, row)
	}
	if v.Error != nil {
		view.Error = *v.Error
	}
	if v.DataAgeSeconds != nil {
		view.DataAge = board.Age{Seconds: *v.DataAgeSeconds, Known: true}
	}
	if v.LastUpdated != nil {
		view.LastUpdated = parseTime(t, *v.LastUpdated).In(loc)
	}
	return view
}

// decoded returns the generic form of a JSON document, for comparisons that
// ignore the order of object keys.
func decoded(t *testing.T, document []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(document, &value); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", document, err)
	}
	return value
}

// TestBuildPayloads runs the cases of testdata/payloads.json, which pin the
// display payload byte for byte: display firmware parses exactly this form.
func TestBuildPayloads(t *testing.T) {
	var table struct {
		Rows  map[string][]tableRow `json:"rows"`
		Cases []struct {
			Name   string    `json:"name"`
			Rows   *string   `json:"rows"`
			View   tableView `json:"view"`
			Config *struct {
				MaxStaleAgeMinutes int    `json:"max_stale_age_minutes"`
				TimeMode           string `json:"time_mode"`
				MinuteUnit         string `json:"minute_unit"`
			} `json:"config"`
			Now     string `json:"now"`
			Night   bool   `json:"night"`
			Payload struct {
				SchemaVersion  int     `json:"schema_version"`
				State          string  `json:"state"`
				GeneratedAt    string  `json:"generated_at"`
				LastUpdated    *string `json:"last_updated"`
				DataAgeSeconds *int    `json:"data_age_seconds"`
				Stale          bool    `json:"stale"`
				NightShutdown  bool    `json:"night_shutdown"`
				// Departures is "all" if the payload repeats the rows of
				// the view and "none" if it has none.
				Departures     string `json:"departures"`
				DisplayPayload string `json:"display_payload"`
			} `json:"payload"`
		} `json:"cases"`
	}
	path := filepath.Join("testdata", "payloads.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", path, err)
	}
	loc := berlin(t)

	for _, c := range table.Cases {
		t.Run(c.Name, func(t *testing.T) {
			state := c.View
			if c.Rows != nil {
				state.Departures = table.Rows[*c.Rows]
			}
			view := state.view(t, loc)
			var cfg *config.Config
			if c.Config != nil {
				cfg = &config.Config{
					API:     config.API{MaxStaleAgeMinutes: c.Config.MaxStaleAgeMinutes},
					Display: config.Display{TimeMode: c.Config.TimeMode, MinuteUnit: c.Config.MinuteUnit},
				}
			}
			now := parseTime(t, c.Now).In(loc)

			got, err := Build(view, cfg, now, c.Night)

			if err != nil {
				t.Fatalf("Build() = %v", err)
			}
			if got.DisplayPayload != c.Payload.DisplayPayload {
				t.Errorf("Build().DisplayPayload differs:\n got: %s\nwant: %s", got.DisplayPayload, c.Payload.DisplayPayload)
			}
			// Compare the document Home Assistant receives as a whole.
			want := map[string]any{
				"schema_version":   float64(c.Payload.SchemaVersion),
				"state":            c.Payload.State,
				"generated_at":     c.Payload.GeneratedAt,
				"last_updated":     nil,
				"data_age_seconds": nil,
				"stale":            c.Payload.Stale,
				"night_shutdown":   c.Payload.NightShutdown,
				"departures":       []any{},
				"display_payload":  c.Payload.DisplayPayload,
			}
			if c.Payload.LastUpdated != nil {
				want["last_updated"] = *c.Payload.LastUpdated
			}
			if c.Payload.DataAgeSeconds != nil {
				want["data_age_seconds"] = float64(*c.Payload.DataAgeSeconds)
			}
			if c.Payload.Departures == "all" {
				rows, err := json.Marshal(state.Departures)
				if err != nil {
					t.Fatalf("json.Marshal(rows of the case) = %v", err)
				}
				want["departures"] = decoded(t, rows)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("json.Marshal(Build()) = %v", err)
			}
			if diff := cmp.Diff(want, decoded(t, encoded)); diff != "" {
				t.Errorf("JSON of Build() differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBuildRejectsOversizedDisplayPayload(t *testing.T) {
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	view := board.View{DataAge: board.Age{Known: true}}
	cfg := &config.Config{API: config.API{MaxStaleAgeMinutes: 5}, Display: config.Display{TimeMode: "countdown", MinuteUnit: "min"}}
	const want = `{"schema_version":1,"generated_at":1785153600,"state":"ok","valid_for_seconds":300,"time_mode":"countdown","minute_unit":"min","departures":[]}`

	fits, err := build(view, cfg, now, false, len(want))
	if err != nil || fits.DisplayPayload != want {
		t.Fatalf("build(limit %d) = %q, %v; want %q", len(want), fits.DisplayPayload, err, want)
	}
	if got, err := build(view, cfg, now, false, len(want)-1); err == nil {
		t.Errorf("build(limit %d) = %+v, nil; want an error for a payload of %d bytes", len(want)-1, got, len(want))
	}
}

func TestBuildStaysBelowTheLimit(t *testing.T) {
	// The widest characters and the ones with the longest escapes, in every
	// field and in more rows than fit.
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{API: config.API{MaxStaleAgeMinutes: 5}, Display: config.Display{TimeMode: "departure_time", MinuteUnit: "none"}}
	for _, filler := range []string{"😀", "\x01", `"`} {
		text := strings.Repeat(filler, 200)
		view := board.View{DataAge: board.Age{Known: true}}
		for range 50 {
			view.Rows = append(view.Rows, board.Row{Line: text, Destination: text, Station: text, Time: "12:00", DepartureTime: now, DelaySeconds: -86400, Cancelled: true})
		}

		got, err := Build(view, cfg, now, false)

		if err != nil {
			t.Fatalf("Build(rows of %q) = %v", filler, err)
		}
		if size := len(got.DisplayPayload); size > MaxDisplayBytes {
			t.Errorf("Build(rows of %q) made a display payload of %d bytes, want at most %d", filler, size, MaxDisplayBytes)
		}
		var display struct {
			Departures []struct {
				Line, Destination, Station string
			} `json:"departures"`
		}
		if err := json.Unmarshal([]byte(got.DisplayPayload), &display); err != nil {
			t.Fatalf("json.Unmarshal(display payload) = %v", err)
		}
		if len(display.Departures) != 5 {
			t.Fatalf("display payload has %d rows, want 5", len(display.Departures))
		}
		first := display.Departures[0]
		if got, want := [3]int{len([]rune(first.Line)), len([]rune(first.Destination)), len([]rune(first.Station))}, [3]int{12, 64, 12}; got != want {
			t.Errorf("display row of %q has texts of %v characters, want %v", filler, got, want)
		}
		if len(got.Departures) != 50 {
			t.Errorf("payload for Home Assistant has %d departures, want all 50", len(got.Departures))
		}
	}
}

func TestBuildReplacesInvalidText(t *testing.T) {
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, time.UTC)
	view := board.View{
		DataAge: board.Age{Known: true},
		Rows:    []board.Row{{Line: "U\xff1", Destination: "a\xc3", Time: "12:00", DepartureTime: now}},
	}

	got, err := Build(view, &config.Config{API: config.API{MaxStaleAgeMinutes: 5}}, now, false)

	if err != nil {
		t.Fatalf("Build() = %v", err)
	}
	if !json.Valid([]byte(got.DisplayPayload)) {
		t.Fatalf("display payload is not valid JSON: %q", got.DisplayPayload)
	}
	if !strings.Contains(got.DisplayPayload, `"line":"U�1","destination":"a�"`) {
		t.Errorf("display payload = %s, want invalid bytes replaced by U+FFFD", got.DisplayPayload)
	}
}

func TestPayloadJSON(t *testing.T) {
	loc := time.FixedZone("CEST", 2*60*60)
	payload := Payload{
		State:          StateStale,
		GeneratedAt:    time.Date(2026, 7, 27, 12, 0, 20, 0, loc),
		LastUpdated:    time.Date(2026, 7, 27, 12, 0, 0, 123456000, loc),
		DataAge:        board.Age{Seconds: 20, Known: true},
		Stale:          true,
		DisplayPayload: `{"x":"<>&"}`,
		Departures: []board.Row{{
			Line: "U2", Destination: "Niendorf <Nord>", Station: "W", Time: "12:04",
			DepartureTime: time.Date(2026, 7, 27, 12, 4, 0, 0, loc), DisplayTime: "4 min", Minutes: 4, TimeMode: "countdown",
		}},
	}
	tests := []struct {
		name    string
		payload Payload
		want    string
	}{
		{
			name:    "with data",
			payload: payload,
			want: `{"schema_version":1,"state":"stale","generated_at":"2026-07-27T12:00:20+02:00",` +
				`"last_updated":"2026-07-27T12:00:00.123456+02:00","data_age_seconds":20,"stale":true,"night_shutdown":false,` +
				`"departures":[{"line":"U2","product":null,"destination":"Niendorf <Nord>","station":"W","time":"12:04",` +
				`"departure_time":"2026-07-27T12:04:00+02:00","display_time":"4 min","minutes":4,"time_mode":"countdown",` +
				`"delay_seconds":0,"cancelled":false}],"display_payload":"{\"x\":\"<>&\"}"}`,
		},
		{
			name:    "without data",
			payload: Payload{State: StateNight, GeneratedAt: time.Date(2026, 7, 27, 23, 0, 0, 0, time.UTC), NightShutdown: true, DisplayPayload: "{}"},
			want: `{"schema_version":1,"state":"night","generated_at":"2026-07-27T23:00:00+00:00",` +
				`"last_updated":null,"data_age_seconds":null,"stale":false,"night_shutdown":true,"departures":[],"display_payload":"{}"}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var encoded strings.Builder
			encoder := json.NewEncoder(&encoded)
			// As the web server writes it.
			encoder.SetEscapeHTML(false)
			if err := encoder.Encode(test.payload); err != nil {
				t.Fatalf("Encode(%+v) = %v", test.payload, err)
			}
			if diff := cmp.Diff(test.want+"\n", encoded.String()); diff != "" {
				t.Errorf("JSON of Payload differs (-want +got):\n%s", diff)
			}
		})
	}
}

func ExampleBuild() {
	loc := time.FixedZone("CEST", 2*60*60)
	now := time.Date(2026, 7, 27, 12, 0, 0, 0, loc)
	view := board.View{
		DataAge:     board.Age{Seconds: 10, Known: true},
		LastUpdated: now.Add(-10 * time.Second),
		Rows: []board.Row{{
			Line: "U3", Product: "UBAHN", Destination: "Barmbek", Station: "W",
			Time: "12:04", DepartureTime: now.Add(4 * time.Minute), DisplayTime: "4 min", Minutes: 4, TimeMode: "countdown",
		}},
	}
	cfg := &config.Config{
		API:     config.API{MaxStaleAgeMinutes: 5},
		Display: config.Display{TimeMode: "countdown", MinuteUnit: "min"},
	}

	payload, err := Build(view, cfg, now, false)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(payload.State)
	fmt.Println(payload.DisplayPayload)
	// Output:
	// ok
	// {"schema_version":1,"generated_at":1785146400,"state":"ok","valid_for_seconds":290,"time_mode":"countdown","minute_unit":"min","departures":[{"line":"U3","destination":"Barmbek","station":"W","time":"12:04","departure_epoch":1785146640,"cancelled":false,"delay_seconds":0,"background":16040461,"foreground":592653,"shape":"rectangle"}]}
}
