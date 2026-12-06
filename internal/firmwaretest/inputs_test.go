package firmwaretest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata" // The tests must not depend on the host's zone database.

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/smarthome"
)

// repoRoot leads from this package to the root of the repository.
const repoRoot = "../.."

// inputs is testdata/inputs.json: what the producer is given for the snapshot
// and for every rendering case.
type inputs struct {
	Timezone string `json:"timezone"`
	Config   struct {
		// ReadByProducer lists the settings that reach the display payload.
		ReadByProducer struct {
			MaxStaleAgeMinutes int    `json:"api.max_stale_age_minutes"`
			TimeMode           string `json:"display.time_mode"`
			MinuteUnit         string `json:"display.minute_unit"`
		} `json:"read_by_producer"`
	} `json:"config"`
	RowOptions struct {
		ShowStationLabel bool `json:"show_station_label"`
	} `json:"row_options"`
	View struct {
		DataAgeSeconds int     `json:"data_age_seconds"`
		Stale          bool    `json:"stale"`
		Expired        bool    `json:"expired"`
		Error          *string `json:"error"`
		NightShutdown  bool    `json:"night_shutdown"`
	} `json:"view"`
	Snapshot struct {
		Now        time.Time   `json:"now"`
		Departures []departure `json:"departures"`
	} `json:"snapshot"`
	Visual struct {
		Now   time.Time    `json:"now"`
		Cases []visualCase `json:"cases"`
	} `json:"visual"`

	zone *time.Location // Timezone, loaded
}

// A departure is one row of the board before formatting.
type departure struct {
	Line        string `json:"line"`
	Destination string `json:"destination"`
	// OffsetMinutes is the departure relative to now. The delay is already
	// part of it.
	OffsetMinutes int    `json:"offset_minutes"`
	DelaySeconds  int    `json:"delay_seconds"`
	Cancelled     bool   `json:"cancelled"`
	StationLabel  string `json:"station_label"`
	// StationName is the full name of the station. The producer of the
	// backend leaves it out; the firmware's Geofox client adds it, and so
	// does renderInput.
	StationName string  `json:"station_name,omitempty"`
	Product     *string `json:"product"`
}

// A visualCase is one screen that the firmware is asked to draw.
type visualCase struct {
	Name       string      `json:"name"`
	Departures []departure `json:"departures"`
	// PayloadOverrides replace fields of the produced display payload, to
	// reach screens the producer does not emit for these departures.
	PayloadOverrides map[string]any `json:"payload_overrides"`
	Clock            string         `json:"clock"`
	NoClock          bool           `json:"no_clock"`
	Disabled         bool           `json:"disabled"`
	Elapsed          int            `json:"elapsed"`
	// Width and Height are the size of the display; zero means 320x240.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// Scaled draws the layout grown to the size of the display.
	Scaled bool `json:"scaled,omitempty"`
	// RequestElapsed is how many milliseconds ago the request timer fired,
	// RequestPeriod how often it fires; zero means no timer is known.
	RequestElapsed int `json:"request_elapsed,omitempty"`
	RequestPeriod  int `json:"request_period,omitempty"`
	// RequestingElapsed is how many milliseconds ago the request in flight
	// started; zero means no request runs.
	RequestingElapsed int `json:"requesting_elapsed,omitempty"`
}

// A renderInput is what tests/firmware/render_board.cpp reads.
type renderInput struct {
	// Metrics holds the glyph advances per font. The recorded inputs leave
	// them out, because they are the same for every case.
	Metrics  json.RawMessage `json:"metrics,omitempty"`
	Payload  map[string]any  `json:"payload"`
	Clock    string          `json:"clock"`
	NoClock  bool            `json:"no_clock"`
	Disabled bool            `json:"disabled"`
	Elapsed  int             `json:"elapsed"`
	Width    int             `json:"width,omitempty"`
	Height   int             `json:"height,omitempty"`
	Scaled   bool            `json:"scaled,omitempty"`

	RequestElapsed    int `json:"request_elapsed,omitempty"`
	RequestPeriod     int `json:"request_period,omitempty"`
	RequestingElapsed int `json:"requesting_elapsed,omitempty"`
}

// readFile returns the content of a file below this package's directory.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	return data
}

// loadInputs reads testdata/inputs.json.
func loadInputs(t *testing.T) *inputs {
	t.Helper()
	path := filepath.Join("testdata", "inputs.json")
	in := new(inputs)
	if err := json.Unmarshal(readFile(t, path), in); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", path, err)
	}
	zone, err := time.LoadLocation(in.Timezone)
	if err != nil {
		t.Fatalf("time.LoadLocation(%q) = %v", in.Timezone, err)
	}
	in.zone = zone
	return in
}

// displayPayload runs the producer for departures at the time now and
// returns the document it hands to display firmware.
func (in *inputs) displayPayload(now time.Time, departures []departure) (string, error) {
	var rows []board.Row
	for _, d := range departures {
		at := now.Add(time.Duration(d.OffsetMinutes) * time.Minute).In(in.zone)
		// Only the fields that the display payload reads are filled in.
		row := board.Row{
			Line:          d.Line,
			Destination:   d.Destination,
			Time:          at.Format("15:04"),
			DepartureTime: at,
			TimeMode:      in.Config.ReadByProducer.TimeMode,
			DelaySeconds:  d.DelaySeconds,
			Cancelled:     d.Cancelled,
		}
		if d.Product != nil {
			row.Product = *d.Product
		}
		if in.RowOptions.ShowStationLabel {
			row.Station = d.StationLabel
		}
		rows = append(rows, row)
	}
	view := board.View{
		Rows:        rows,
		DataAge:     board.Age{Seconds: in.View.DataAgeSeconds, Known: true},
		LastUpdated: now.Add(-time.Duration(in.View.DataAgeSeconds) * time.Second),
		Stale:       in.View.Stale,
		Expired:     in.View.Expired,
	}
	if in.View.Error != nil {
		view.Error = *in.View.Error
	}
	cfg := &config.Config{
		API: config.API{MaxStaleAgeMinutes: in.Config.ReadByProducer.MaxStaleAgeMinutes},
		Display: config.Display{
			ShowStationLabel: in.RowOptions.ShowStationLabel,
			TimeMode:         in.Config.ReadByProducer.TimeMode,
			MinuteUnit:       in.Config.ReadByProducer.MinuteUnit,
		},
	}
	payload, err := smarthome.Build(view, cfg, now, in.View.NightShutdown)
	if err != nil {
		return "", err
	}
	return payload.DisplayPayload, nil
}

// renderInput returns what render_board.cpp is given for c, without the
// glyph metrics: the display payload of the producer with the overrides of
// the case, and the state of the device.
func (in *inputs) renderInput(c visualCase) (renderInput, error) {
	document, err := in.displayPayload(in.Visual.Now, c.Departures)
	if err != nil {
		return renderInput{}, err
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(document), &payload); err != nil {
		return renderInput{}, err
	}
	if err := addStationNames(payload, c.Departures); err != nil {
		return renderInput{}, err
	}
	maps.Copy(payload, c.PayloadOverrides)
	return renderInput{
		Payload:  payload,
		Clock:    c.Clock,
		NoClock:  c.NoClock,
		Disabled: c.Disabled,
		Elapsed:  c.Elapsed,
		Width:    c.Width,
		Height:   c.Height,
		Scaled:   c.Scaled,

		RequestElapsed:    c.RequestElapsed,
		RequestPeriod:     c.RequestPeriod,
		RequestingElapsed: c.RequestingElapsed,
	}, nil
}

// addStationNames writes the full station names of departures into the rows
// of a display payload, as the firmware's Geofox client does. The producer
// keeps the order of the departures, so row i belongs to departure i.
func addStationNames(payload map[string]any, departures []departure) error {
	rows, _ := payload["departures"].([]any)
	for i, d := range departures {
		if d.StationName == "" {
			continue
		}
		if i >= len(rows) {
			return fmt.Errorf("departure %d (%s) has a station name but no row in the payload", i, d.Line)
		}
		row, ok := rows[i].(map[string]any)
		if !ok {
			return fmt.Errorf("row %d of the payload is %T, want an object", i, rows[i])
		}
		row["station_name"] = d.StationName
	}
	return nil
}

// decoded returns v as the JSON value it encodes to, so that documents from
// different sources compare by content.
func decoded(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	return value, nil
}
