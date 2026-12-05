package board

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

func TestDisplayTime(t *testing.T) {
	var cases []struct {
		DepartureTime string `json:"departure_time"`
		Now           string `json:"now"`
		TimeMode      string `json:"time_mode"`
		MinuteUnit    string `json:"minute_unit"`
		Cancelled     bool   `json:"cancelled"`
		Want          string `json:"want"`
		Minutes       int    `json:"minutes"`
	}
	readTable(t, "time_format.json", &cases)

	for _, c := range cases {
		departure := parseTime(t, c.DepartureTime)
		now := parseTime(t, c.Now)
		if got := displayTime(departure, now, c.TimeMode, c.MinuteUnit, c.Cancelled); got != c.Want {
			t.Errorf("displayTime(%s, %s, %q, %q, %t) = %q, want %q",
				c.DepartureTime, c.Now, c.TimeMode, c.MinuteUnit, c.Cancelled, got, c.Want)
		}
		if got := minutesUntil(departure, now); got != c.Minutes {
			t.Errorf("minutesUntil(%s, %s) = %d, want %d", c.DepartureTime, c.Now, got, c.Minutes)
		}
	}
}

func TestRefreshDelay(t *testing.T) {
	var cases []struct {
		RefreshSeconds    int  `json:"refresh_seconds"`
		Failures          int  `json:"failures"`
		RetryAfterSeconds *int `json:"retry_after_seconds"`
		Want              int  `json:"want"`
	}
	readTable(t, "refresh_delay.json", &cases)

	for _, c := range cases {
		var retryAfter time.Duration
		if c.RetryAfterSeconds != nil {
			retryAfter = time.Duration(*c.RetryAfterSeconds) * time.Second
		}
		want := time.Duration(c.Want) * time.Second
		if got := refreshDelay(c.RefreshSeconds, c.Failures, retryAfter); got != want {
			t.Errorf("refreshDelay(%d, %d, %v) = %v, want %v", c.RefreshSeconds, c.Failures, retryAfter, got, want)
		}
	}
}

func TestVisibleDepartures(t *testing.T) {
	var cases []struct {
		Now                string  `json:"now"`
		LastUpdated        *string `json:"last_updated"`
		Stale              bool    `json:"stale"`
		MaxStaleAgeMinutes int     `json:"max_stale_age_minutes"`
		Visible            bool    `json:"visible"`
	}
	readTable(t, "visible.json", &cases)
	departures := []geofox.Departure{{Line: "U1", Destination: "Ziel"}}

	for _, c := range cases {
		var lastUpdated time.Time
		if c.LastUpdated != nil {
			lastUpdated = parseTime(t, *c.LastUpdated)
		}
		got := visibleDepartures(departures, parseTime(t, c.Now), lastUpdated, c.Stale, c.MaxStaleAgeMinutes)
		if visible := len(got) > 0; visible != c.Visible {
			t.Errorf("visibleDepartures(now %s, last updated %v, stale %t, max %d min) shows departures: %t, want %t",
				c.Now, lastUpdated, c.Stale, c.MaxStaleAgeMinutes, visible, c.Visible)
		}
	}
}

func TestStationKey(t *testing.T) {
	var cases []struct {
		City string `json:"city"`
		Name string `json:"name"`
		Key  string `json:"key"`
	}
	readTable(t, "station_keys.json", &cases)

	for _, c := range cases {
		if got := stationKey(c.City, c.Name); got != c.Key {
			t.Errorf("stationKey(%q, %q) = %q, want %q", c.City, c.Name, got, c.Key)
		}
	}
}

func TestTimestamp(t *testing.T) {
	var cases []struct {
		UnixMicro     int64  `json:"unix_micro"`
		OffsetSeconds int    `json:"offset_seconds"`
		Timestamp     string `json:"timestamp"`
	}
	readTable(t, "timestamps.json", &cases)

	for _, c := range cases {
		at := time.UnixMicro(c.UnixMicro).In(time.FixedZone("", c.OffsetSeconds))
		if got := Timestamp(at); got != c.Timestamp {
			t.Errorf("Timestamp(%v) = %q, want %q", at, got, c.Timestamp)
		}
	}
}

// A goldenDeparture is a departure as the tables of testdata hold it.
type goldenDeparture struct {
	Line          string  `json:"line"`
	Destination   string  `json:"destination"`
	DepartureTime string  `json:"departure_time"`
	DelaySeconds  int     `json:"delay_seconds"`
	Cancelled     bool    `json:"cancelled"`
	StationLabel  string  `json:"station_label"`
	Product       *string `json:"product"`
}

// A goldenRow is a row in its JSON form, as the tables of testdata hold it.
type goldenRow struct {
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

// row converts the row into the form this package produces.
func (g goldenRow) row(t *testing.T, loc *time.Location) Row {
	t.Helper()
	product := ""
	if g.Product != nil {
		product = *g.Product
	}
	return Row{
		Line:          g.Line,
		Product:       product,
		Destination:   g.Destination,
		Station:       g.Station,
		Time:          g.Time,
		DepartureTime: parseTime(t, g.DepartureTime).In(loc),
		DisplayTime:   g.DisplayTime,
		Minutes:       g.Minutes,
		TimeMode:      g.TimeMode,
		DelaySeconds:  g.DelaySeconds,
		Cancelled:     g.Cancelled,
	}
}

func TestRows(t *testing.T) {
	var cases []struct {
		Name             string            `json:"name"`
		Now              string            `json:"now"`
		TimeMode         string            `json:"time_mode"`
		MinuteUnit       string            `json:"minute_unit"`
		ShowStationLabel bool              `json:"show_station_label"`
		Departures       []goldenDeparture `json:"departures"`
		Rows             []goldenRow       `json:"rows"`
	}
	readTable(t, "rows.json", &cases)
	loc := berlin(t)

	for _, c := range cases {
		name := fmt.Sprintf("%s/%s/%s/labels=%t/%s", c.Name, c.TimeMode, c.MinuteUnit, c.ShowStationLabel, c.Now)
		t.Run(name, func(t *testing.T) {
			var departures []geofox.Departure
			for _, d := range c.Departures {
				departure := geofox.Departure{
					Line:         d.Line,
					Destination:  d.Destination,
					Time:         parseTime(t, d.DepartureTime),
					DelaySeconds: d.DelaySeconds,
					Cancelled:    d.Cancelled,
					StationLabel: d.StationLabel,
				}
				if d.Product != nil {
					departure.Product = *d.Product
				}
				departures = append(departures, departure)
			}
			display := config.Display{ShowStationLabel: c.ShowStationLabel, TimeMode: c.TimeMode, MinuteUnit: c.MinuteUnit}

			got := rows(departures, parseTime(t, c.Now).In(loc), display, loc)

			want := []Row{}
			for _, r := range c.Rows {
				want = append(want, r.row(t, loc))
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("rows() differ (-want +got):\n%s", diff)
			}
			// The JSON form is what clients see; compare it as well.
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("json.Marshal(rows) = %v", err)
			}
			var decoded []goldenRow
			if err := json.Unmarshal(gotJSON, &decoded); err != nil {
				t.Fatalf("json.Unmarshal(%s) = %v", gotJSON, err)
			}
			if diff := cmp.Diff(c.Rows, decoded); diff != "" {
				t.Errorf("JSON of rows() differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestViewTexts(t *testing.T) {
	var cases []struct {
		Name           string      `json:"name"`
		Rows           []goldenRow `json:"rows"`
		Error          *string     `json:"error"`
		Stale          bool        `json:"stale"`
		Expired        bool        `json:"expired"`
		RetryInSeconds int         `json:"retry_in_seconds"`
		State          string      `json:"state"`
		Signal         string      `json:"signal"`
		ChangeSummary  string      `json:"change_summary"`
	}
	readTable(t, "view_texts.json", &cases)
	loc := berlin(t)

	for _, c := range cases {
		problem := ""
		if c.Error != nil {
			problem = *c.Error
		}
		var boardRows []Row
		for _, r := range c.Rows {
			boardRows = append(boardRows, r.row(t, loc))
		}
		if got := stateText(c.Stale, problem, c.Expired, c.RetryInSeconds); got != c.State {
			t.Errorf("stateText(%t, %q, %t, %d) = %q, want %q", c.Stale, problem, c.Expired, c.RetryInSeconds, got, c.State)
		}
		if got := signal(boardRows); got != c.Signal {
			t.Errorf("signal(rows %q) = %s, want %s", c.Name, got, c.Signal)
		}
		if got := changeSummary(boardRows); got != c.ChangeSummary {
			t.Errorf("changeSummary(rows %q) = %q, want %q", c.Name, got, c.ChangeSummary)
		}
	}
}
