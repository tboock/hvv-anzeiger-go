package geofox

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

var testStation = Station{Name: "Test", City: "Hamburg", ID: "Master:1", Label: "T", Routes: []Route{{Line: "1", Destination: "Ziel"}}}

func testRequest(stations ...Station) DepartureRequest {
	return DepartureRequest{
		Stations:             stations,
		Now:                  time.Date(2026, 7, 27, 10, 0, 0, 0, time.UTC),
		MaxList:              30,
		MaxTimeOffsetMinutes: 90,
	}
}

// departureJSON is a Departure as testdata/departures.json spells it.
type departureJSON struct {
	Line         string `json:"line"`
	Destination  string `json:"destination"`
	Time         string `json:"time"`
	DelaySeconds int    `json:"delay_seconds"`
	Cancelled    bool   `json:"cancelled"`
	StationLabel string `json:"station_label"`
	Product      string `json:"product"`
}

func departuresJSON(departures []Departure) []departureJSON {
	var listed []departureJSON
	for _, d := range departures {
		listed = append(listed, departureJSON{
			Line:         d.Line,
			Destination:  d.Destination,
			Time:         d.Time.Format("2006-01-02T15:04:05-07:00"),
			DelaySeconds: d.DelaySeconds,
			Cancelled:    d.Cancelled,
			StationLabel: d.StationLabel,
			Product:      d.Product,
		})
	}
	return listed
}

func TestDepartures(t *testing.T) {
	var cases []struct {
		Name     string        `json:"name"`
		Stations []stationJSON `json:"stations"`
		Now      string        `json:"now"`
		Response string        `json:"response"`
		Want     struct {
			Error      *failure        `json:"error"`
			Departures []departureJSON `json:"departures"`
		} `json:"want"`
	}
	readTestdata(t, "departures.json", &cases)
	srv := geofoxtest.NewServer(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			srv.Respond("departureList", geofoxtest.Response{Body: c.Response})
			client := newClient(t, srv, Options{})

			got, err := client.Departures(context.Background(), DepartureRequest{
				Stations:             stationsOf(c.Stations),
				Now:                  mustParseTime(t, c.Now),
				MaxList:              30,
				MaxTimeOffsetMinutes: 90,
			})

			if diff := cmp.Diff(c.Want.Error, failureOf(err)); diff != "" {
				t.Errorf("Departures() error differs (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(c.Want.Departures, departuresJSON(got), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Departures() differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestRoutesMatch(t *testing.T) {
	var cases []struct {
		LineName  string      `json:"line_name"`
		Direction string      `json:"direction"`
		LineID    string      `json:"line_id"`
		Routes    []routeJSON `json:"routes"`
		Want      bool        `json:"want"`
	}
	readTestdata(t, "route_matches.json", &cases)
	for _, c := range cases {
		routes := routesOf(c.Routes)
		got := routesMatch(normalizeRoutes(routes), Normalize(c.LineName), Normalize(c.Direction), c.LineID)
		if got != c.Want {
			t.Errorf("routesMatch(%+v, %q, %q, %q) = %t, want %t", routes, c.LineName, c.Direction, c.LineID, got, c.Want)
		}
	}
}

func TestDeparturesNeedStationIDs(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("departureList", geofoxtest.Response{Body: okBody})
	client := newClient(t, srv, Options{})
	unresolved := Station{Name: "Ohne ID", City: "Hamburg", Routes: testStation.Routes}

	_, err := client.Departures(context.Background(), testRequest(testStation, unresolved))

	var geofoxErr *Error
	if err == nil || errors.As(err, &geofoxErr) {
		t.Errorf("Departures() = %v, want a plain error about the station without ID", err)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("Geofox received %d requests, want none", n)
	}
}

func TestDeparturesReportServiceFailures(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("departureList", geofoxtest.Response{Status: http.StatusServiceUnavailable})

	got, err := newClient(t, srv, Options{}).Departures(context.Background(), testRequest(testStation))

	want := &failure{Message: "Geofox ist aktuell nicht erreichbar.", Kind: "temporary", HTTPStatus: 503}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("Departures() error (-want +got):\n%s", diff)
	}
	if got != nil {
		t.Errorf("Departures() = %+v, want no departures with an error", got)
	}
}

func TestDeparturesFromTheFixture(t *testing.T) {
	path := filepath.Join("testdata", "departure_list.json")
	fixture, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	srv := geofoxtest.NewServer(t)
	srv.Respond("departureList", geofoxtest.Response{Body: string(fixture)})
	stations := []Station{
		{Name: "Weistritzstraße", City: "Hamburg", ID: "Master:82039", Label: "W", Routes: []Route{
			{Line: "186", Destination: "S Othmarschen"}, {Line: "184", Destination: "S Halstenbek"}, {Line: "384", Destination: "S Elbgaustraße"},
		}},
		{Name: "Recknitzstraße", City: "Hamburg", ID: "Master:82015", Label: "R", Routes: []Route{{Line: "21", Destination: "U Niendorf Nord"}}},
	}

	got, err := newClient(t, srv, Options{}).Departures(context.Background(), testRequest(stations...))
	if err != nil {
		t.Fatalf("Departures() = %v, want nil", err)
	}

	type row struct {
		Line, Label, Time string
		Cancelled         bool
	}
	want := []row{
		{Line: "21", Label: "R", Time: "12:03"},
		{Line: "186", Label: "W", Time: "12:05"},
		{Line: "184", Label: "W", Time: "12:10"},
		{Line: "384", Label: "W", Time: "12:12", Cancelled: true},
	}
	var rows []row
	for _, d := range got {
		rows = append(rows, row{Line: d.Line, Label: d.StationLabel, Time: d.Time.Format("15:04"), Cancelled: d.Cancelled})
	}
	if diff := cmp.Diff(want, rows); diff != "" {
		t.Errorf("Departures() (-want +got):\n%s", diff)
	}
}

// A recorder collects the messages a client logs.
type recorder struct {
	slog.Handler
	mu      sync.Mutex
	reasons []string
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, record slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "reason" {
			r.reasons = append(r.reasons, attr.Value.String())
		}
		return true
	})
	return nil
}

// Geofox sends numbers and booleans. A number written as a text, or anything
// but a boolean where a cancellation is flagged, is taken as malformed.
func TestDeparturesReadNumbersAndBooleansStrictly(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("departureList", geofoxtest.Response{Body: `{"returnCode":"OK","departures":[
		{"line":{"name":"1","direction":"Ziel A"},"timeOffset":"8"},
		{"line":{"name":"1","direction":"Ziel B"},"timeOffset":true},
		{"line":{"name":"1","direction":"Ziel C"},"timeOffset":3,"delay":"60"},
		{"line":{"name":"1","direction":"Ziel D"},"timeOffset":1e30},
		{"line":{"name":"1","direction":"Ziel E"},"timeOffset":4,"cancelled":"false"},
		{"line":{"name":"1","direction":"Ziel F"},"timeOffset":5,"cancelled":1},
		{"line":{"name":"1","direction":"Ziel G"},"timeOffset":6,"cancelled":true,"delay":""},
		{"line":"invalid","timeOffset":7},
		"invalid",
		{"line":{"name":"9","direction":"Anderswo"},"timeOffset":"not checked"}
	]}`})
	logged := new(recorder)
	client := newClient(t, srv, Options{Logger: slog.New(logged)})

	got, err := client.Departures(context.Background(), testRequest(testStation))
	if err != nil {
		t.Fatalf("Departures() = %v, want nil", err)
	}

	type row struct {
		Destination string
		Minute      int
		Cancelled   bool
	}
	want := []row{{Destination: "Ziel E", Minute: 4}, {Destination: "Ziel F", Minute: 5}, {Destination: "Ziel G", Minute: 6, Cancelled: true}}
	var rows []row
	for _, d := range got {
		rows = append(rows, row{Destination: d.Destination, Minute: d.Time.Minute(), Cancelled: d.Cancelled})
	}
	if diff := cmp.Diff(want, rows); diff != "" {
		t.Errorf("Departures() (-want +got):\n%s", diff)
	}
	wantReasons := []string{skipNoTime, skipNoTime, skipNoTime, skipNoTime, skipNoLine, skipNoObject}
	if diff := cmp.Diff(wantReasons, logged.reasons); diff != "" {
		t.Errorf("logged reasons for skipped departures (-want +got):\n%s", diff)
	}
}

func TestDeparturesAreInTheTimetableZone(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("departureList", geofoxtest.Response{Body: `{"returnCode":"OK","departures":[{"line":{"name":"1","direction":"Ziel"},"timeOffset":2}]}`})
	tokyo := time.FixedZone("UTC+9", 9*60*60)

	tests := []struct {
		name     string
		location *time.Location
		wantBody string
		wantTime string
	}{
		{name: "default zone", wantBody: `"time":{"date":"27.07.2026","time":"12:00"}`, wantTime: "2026-07-27T12:02:00+02:00"},
		{name: "configured zone", location: tokyo, wantBody: `"time":{"date":"27.07.2026","time":"19:00"}`, wantTime: "2026-07-27T19:02:00+09:00"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := newClient(t, srv, Options{Location: test.location})
			got, err := client.Departures(context.Background(), testRequest(testStation))
			if err != nil || len(got) != 1 {
				t.Fatalf("Departures() = %v, %v; want one departure", got, err)
			}
			if formatted := got[0].Time.Format(time.RFC3339); formatted != test.wantTime {
				t.Errorf("departure time = %s, want %s", formatted, test.wantTime)
			}
			requests := srv.Requests()
			if body := string(requests[len(requests)-1].Body); !strings.Contains(body, test.wantBody) {
				t.Errorf("request body = %s, want it to contain %s", body, test.wantBody)
			}
		})
	}
}
