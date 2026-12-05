//go:build live

package geofox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestLiveService talks to the real Geofox service. It runs only with the
// build tag "live" and with credentials in the file named by
// HVV_CREDENTIALS_FILE or in data/credentials.env at the repository root:
//
//	go test -tags live -run TestLiveService -v ./internal/geofox
//
// It sends three requests, paced like production, and never logs
// credentials or signatures.
func TestLiveService(t *testing.T) {
	path := os.Getenv("HVV_CREDENTIALS_FILE")
	if path == "" {
		path = filepath.Join("..", "..", "data", "credentials.env")
	}
	credentials, err := LoadCredentials(path, nil)
	if err != nil {
		t.Fatalf("LoadCredentials() failed: %v", err)
	}
	if credentials.User == "" || credentials.Password == "" {
		t.Skip("no Geofox credentials configured; see the comment on TestLiveService")
	}
	client, err := NewClient(Options{
		BaseURL:     "https://gti.geofox.de/gti/public",
		Credentials: credentials,
		Gate:        NewGate(filepath.Join(t.TempDir(), "gate.json"), DefaultMinInterval),
	})
	if err != nil {
		t.Fatalf("NewClient() = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	station, err := client.FindStation(ctx, "Jungfernstieg", "Hamburg")
	if err != nil {
		t.Fatalf("FindStation(Jungfernstieg, Hamburg) = %v", err)
	}
	if station.ID == "" || station.Name == "" {
		t.Fatalf("FindStation() = %+v, want a station with ID and name", station)
	}
	t.Logf("checkName: %s (%s), %d service types", station.CombinedName, station.ID, len(station.ServiceTypes))

	started := time.Now()
	catalog, err := client.Lines(ctx)
	if err != nil {
		t.Fatalf("Lines() = %v", err)
	}
	lines := catalog.LinesAt(station.ID)
	t.Logf("listLines: %d lines, %d distinct stops, loaded in %v; %d lines at the station",
		catalog.Len(), len(catalog.stops), time.Since(started).Round(time.Millisecond), len(lines))
	if catalog.Len() == 0 || len(lines) == 0 {
		t.Fatalf("catalog holds %d lines, %d of them at %s; want both above zero", catalog.Len(), len(lines), station.ID)
	}
	var routes []Route
	for _, line := range lines {
		if line.Name == "" || line.Product == "" {
			t.Errorf("line option %+v lacks a name or product", line)
		}
		routes = append(routes, Route{Line: line.Name, LineID: line.ID})
		if len(routes) == 5 {
			break
		}
	}
	if options := catalog.RouteOptions(station.ID, lines[0].ID); len(options) == 0 {
		t.Errorf("RouteOptions(%s, %s) is empty, want at least one direction", station.ID, lines[0].ID)
	}

	now := time.Now()
	departures, err := client.Departures(ctx, DepartureRequest{
		Stations:             []Station{{Name: station.Name, City: station.City, ID: station.ID, Label: "J", Routes: routes}},
		Now:                  now,
		MaxList:              30,
		MaxTimeOffsetMinutes: 120,
	})
	if err != nil {
		t.Fatalf("Departures() = %v", err)
	}
	t.Logf("departureList: %d departures for %d lines", len(departures), len(routes))
	for _, d := range departures {
		if d.Line == "" || d.Time.Before(now.Add(-time.Hour)) || d.Time.After(now.Add(4*time.Hour)) {
			t.Errorf("departure %+v is implausible for a request at %s", d, now.Format(time.RFC3339))
		}
	}
}
