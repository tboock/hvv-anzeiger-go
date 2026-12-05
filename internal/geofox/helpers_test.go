package geofox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	_ "time/tzdata" // The tests must not depend on the host's zone database.

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// readTestdata decodes the JSON file name of testdata into v.
func readTestdata(t *testing.T, name string, v any) {
	t.Helper()
	path := filepath.Join("testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", path, err)
	}
}

// newClient returns a client that talks to srv. The zero values of opts are
// filled with settings that suit most tests.
func newClient(t *testing.T, srv *geofoxtest.Server, opts Options) *Client {
	t.Helper()
	if opts.BaseURL == "" {
		opts.BaseURL = geofoxtest.BaseURL
	}
	if opts.Credentials == (Credentials{}) {
		opts.Credentials = Credentials{User: "user", Password: "secret"}
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = srv.Client()
	}
	if opts.Gate == nil {
		opts.Gate = newGate(t)
	}
	client, err := NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient(%+v) = %v", opts, err)
	}
	return client
}

// routeJSON is a Route as the files of testdata spell it.
type routeJSON struct {
	Line             string   `json:"line"`
	Destination      string   `json:"destination"`
	LineID           string   `json:"line_id"`
	FilterStationIDs []string `json:"filter_station_ids"`
}

// stationJSON is a Station as the files of testdata spell it.
type stationJSON struct {
	Name   string      `json:"name"`
	City   string      `json:"city"`
	ID     string      `json:"id"`
	Label  string      `json:"label"`
	Routes []routeJSON `json:"routes"`
}

func routesOf(listed []routeJSON) []Route {
	var routes []Route
	for _, r := range listed {
		routes = append(routes, Route(r))
	}
	return routes
}

func stationsOf(listed []stationJSON) []Station {
	var stations []Station
	for _, s := range listed {
		stations = append(stations, Station{Name: s.Name, City: s.City, ID: s.ID, Label: s.Label, Routes: routesOf(s.Routes)})
	}
	return stations
}

func mustParseTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("time.Parse(%q) = %v", value, err)
	}
	return at
}

const okBody = `{"returnCode":"OK"}`
