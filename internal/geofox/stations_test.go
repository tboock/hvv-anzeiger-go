package geofox

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// candidateJSON is a StationCandidate as testdata/stations.json spells it.
type candidateJSON struct {
	Name         string   `json:"name"`
	City         string   `json:"city"`
	ID           string   `json:"id"`
	CombinedName string   `json:"combinedName"`
	ServiceTypes []string `json:"serviceTypes"`
}

// TestFindStations runs every search of testdata/stations.json twice: for all
// candidates and for the one station that FindStation settles on.
func TestFindStations(t *testing.T) {
	var cases []struct {
		Name     string `json:"name"`
		Query    string `json:"query"`
		City     string `json:"city"`
		Response string `json:"response"`
		Want     struct {
			Stations     []candidateJSON `json:"stations"`
			Error        *failure        `json:"error"`
			Station      candidateJSON   `json:"station"` // the zero value if the search fails
			StationError *failure        `json:"station_error"`
		} `json:"want"`
	}
	readTestdata(t, "stations.json", &cases)
	srv := geofoxtest.NewServer(t)
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			srv.Respond("checkName", geofoxtest.Response{Body: c.Response})
			client := newClient(t, srv, Options{})

			stations, err := client.FindStations(ctx, c.Query, c.City)
			if diff := cmp.Diff(c.Want.Error, failureOf(err)); diff != "" {
				t.Errorf("FindStations(%q, %q) error differs (-want +got):\n%s", c.Query, c.City, diff)
			}
			var got []candidateJSON
			for _, s := range stations {
				got = append(got, candidateJSON(s))
			}
			if diff := cmp.Diff(c.Want.Stations, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("FindStations(%q, %q) differs (-want +got):\n%s", c.Query, c.City, diff)
			}

			station, err := client.FindStation(ctx, c.Query, c.City)
			if diff := cmp.Diff(c.Want.StationError, failureOf(err)); diff != "" {
				t.Errorf("FindStation(%q, %q) error differs (-want +got):\n%s", c.Query, c.City, diff)
			}
			if diff := cmp.Diff(c.Want.Station, candidateJSON(station), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("FindStation(%q, %q) differs (-want +got):\n%s", c.Query, c.City, diff)
			}
		})
	}
}
