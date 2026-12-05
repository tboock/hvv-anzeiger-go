package board

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// A lookupStep is one lookup of the settings page in a sequence of
// testdata/lookups.json.
type lookupStep struct {
	// Lookup names the method: "stations", "lines", "routes" or
	// "route_stations".
	Lookup string `json:"lookup"`
	// Query, City, Station and Line are the arguments the method takes.
	Query   string `json:"query"`
	City    string `json:"city"`
	Station string `json:"station"`
	Line    string `json:"line"`
	script
	// Want is the list the lookup returns, and Error the failure if there
	// is none.
	Want  *lookupResult `json:"want"`
	Error *failure      `json:"error"`
}

// A lookupResult is what one of the lookups returned, in the list that
// belongs to it.
type lookupResult struct {
	Stations []geofox.StationCandidate `json:"stations"`
	Lines    []geofox.LineOption       `json:"lines"`
	Routes   []geofox.RouteOption      `json:"routes"`
	Stops    []geofox.Stop             `json:"stops"`
}

// TestLookups runs the sequences of testdata/lookups.json. The steps of a
// sequence share one service, so a later step finds what an earlier one
// left behind: the line catalog in memory, or a pause Geofox asked for.
func TestLookups(t *testing.T) {
	var tests []struct {
		Name string `json:"name"`
		// Config is the content of the configuration file, if it is not
		// the example configuration.
		Config *string `json:"config"`
		// NoCredentials reports that no Geofox credentials are stored.
		NoCredentials bool         `json:"no_credentials"`
		Steps         []lookupStep `json:"steps"`
	}
	readTable(t, "lookups.json", &tests)

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				if test.Config != nil {
					writeFile(t, f.path("config.json"), *test.Config)
				}
				if test.NoCredentials {
					removeFile(t, f.path("credentials.env"))
				}
				ctx := context.Background()
				for i, step := range test.Steps {
					step.script.apply(t, f)
					_, before := f.network.sent(0)

					var got *lookupResult
					var err error
					var call string
					switch step.Lookup {
					case "stations":
						call = fmt.Sprintf("Stations(%q, %q)", step.Query, step.City)
						var stations []geofox.StationCandidate
						if stations, err = f.service.Stations(ctx, step.Query, step.City); err == nil {
							got = &lookupResult{Stations: stations}
						}
					case "lines":
						call = fmt.Sprintf("Lines(%q)", step.Station)
						var lines []geofox.LineOption
						if lines, err = f.service.Lines(ctx, step.Station); err == nil {
							got = &lookupResult{Lines: lines}
						}
					case "routes":
						call = fmt.Sprintf("Routes(%q, %q)", step.Station, step.Line)
						var routes []geofox.RouteOption
						if routes, err = f.service.Routes(ctx, step.Station, step.Line); err == nil {
							got = &lookupResult{Routes: routes}
						}
					case "route_stations":
						call = fmt.Sprintf("RouteStations(%q, %q, %q)", step.Station, step.Line, step.Query)
						var stops []geofox.Stop
						if stops, err = f.service.RouteStations(ctx, step.Station, step.Line, step.Query); err == nil {
							got = &lookupResult{Stops: stops}
						}
					default:
						t.Fatalf("step %d: lookups.json names the unknown lookup %q", i, step.Lookup)
					}

					if diff := cmp.Diff(step.Error, failureOf(err)); diff != "" {
						t.Errorf("step %d: %s = _, %v; the error differs (-want +got):\n%s", i, call, err, diff)
					}
					if diff := cmp.Diff(step.Want, got, cmpopts.EquateEmpty()); diff != "" {
						t.Errorf("step %d: %s differs (-want +got):\n%s", i, call, diff)
					}
					requests, _ := f.network.sent(before)
					if diff := cmp.Diff(step.Requests, requests, cmpopts.EquateEmpty()); diff != "" {
						t.Errorf("step %d: %s sent other requests to Geofox (-want +got):\n%s", i, call, diff)
					}
				}
			})
		})
	}
}

func TestLookupInputIsCheckedBeforeGeofoxIsAsked(t *testing.T) {
	long := strings.Repeat("ü", 121)
	tests := []struct {
		name string
		call func(ctx context.Context, s *Service) error
		want string
	}{
		{
			name: "one character",
			call: func(ctx context.Context, s *Service) error { _, err := s.Stations(ctx, " x ", "Hamburg"); return err },
			want: "Bitte mindestens zwei Zeichen eingeben",
		},
		{
			name: "long query",
			call: func(ctx context.Context, s *Service) error { _, err := s.Stations(ctx, long, ""); return err },
			want: "Suchbegriff oder Stadt ist zu lang",
		},
		{
			name: "long city",
			call: func(ctx context.Context, s *Service) error { _, err := s.Stations(ctx, "ab", long[:81*2]); return err },
			want: "Suchbegriff oder Stadt ist zu lang",
		},
		{
			name: "no station",
			call: func(ctx context.Context, s *Service) error { _, err := s.Lines(ctx, "  "); return err },
			want: "Geofox-ID ist ungültig",
		},
		{
			name: "station with a line break",
			call: func(ctx context.Context, s *Service) error { _, err := s.Lines(ctx, "Master\n1"); return err },
			want: "Geofox-ID ist ungültig",
		},
		{
			name: "station with a NUL",
			call: func(ctx context.Context, s *Service) error {
				_, err := s.Routes(ctx, "Master\x001", "line:1")
				return err
			},
			want: "Geofox-ID ist ungültig",
		},
		{
			name: "long station",
			call: func(ctx context.Context, s *Service) error {
				_, err := s.RouteStations(ctx, strings.Repeat("x", 161), "line:1", "")
				return err
			},
			want: "Geofox-ID ist ungültig",
		},
		{
			name: "no line",
			call: func(ctx context.Context, s *Service) error { _, err := s.Routes(ctx, "Master:1", ""); return err },
			want: "Linien-ID ist ungültig",
		},
		{
			name: "line with a carriage return",
			call: func(ctx context.Context, s *Service) error {
				_, err := s.RouteStations(ctx, "Master:1", "line\r1", "")
				return err
			},
			want: "Linien-ID ist ungültig",
		},
		{
			name: "long filter",
			call: func(ctx context.Context, s *Service) error {
				_, err := s.RouteStations(ctx, "Master:1", "line:1", long)
				return err
			},
			want: "Suchbegriff ist zu lang",
		},
	}
	f := newFixture(t, geofoxtest.NewServer(t), time.Now())
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.call(context.Background(), f.service)

			var rejected *InputError
			if !errors.As(err, &rejected) {
				t.Fatalf("lookup error = %v, want an *InputError", err)
			}
			if rejected.Message != test.want || rejected.Error() != test.want {
				t.Errorf("lookup error message = %q, want %q", rejected.Message, test.want)
			}
		})
	}
	if _, total := f.network.sent(0); total != 0 {
		t.Errorf("rejected input caused %d Geofox requests, want 0", total)
	}
}

// catalogAnswer is a small line catalog: line U2 from Jungfernstieg to
// Niendorf Nord.
const catalogAnswer = `{"returnCode":"OK","lines":[{"id":"line:U2","name":"U2","type":{"simpleType":"TRAIN"},"sublines":[` +
	`{"vehicleType":"UBAHN","stationSequence":[{"id":"Master:1","name":"Jungfernstieg"},{"id":"Master:2","name":"Niendorf Markt"},{"id":"Master:3","name":"Niendorf Nord"}]}]}]}`

func TestLookupsKeepCatalogUntilItIsIdle(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("listLines", geofoxtest.Response{Body: catalogAnswer})
		ctx := context.Background()
		calls := func() int {
			sent, _ := f.network.sent(0)
			return sent["listLines"]
		}

		if lines, err := f.service.Lines(ctx, "Master:1"); err != nil || len(lines) != 1 {
			t.Fatalf("Lines(Master:1) = %v, %v; want one line", lines, err)
		}
		if routes, err := f.service.Routes(ctx, "Master:1", "line:U2"); err != nil || len(routes) != 1 || routes[0].Label != "Richtung Niendorf Nord" {
			t.Fatalf("Routes(Master:1, line:U2) = %v, %v; want the direction Niendorf Nord", routes, err)
		}
		stops, err := f.service.RouteStations(ctx, "Master:1", "line:U2", " nord ")
		if err != nil {
			t.Fatalf("RouteStations() = %v", err)
		}
		if diff := cmp.Diff([]geofox.Stop{{ID: "Master:3", Name: "Niendorf Nord"}}, stops); diff != "" {
			t.Errorf("RouteStations(Master:1, line:U2, nord) differs (-want +got):\n%s", diff)
		}
		if got := calls(); got != 1 {
			t.Errorf("three lookups downloaded the catalog %d times, want once", got)
		}

		// Every use starts the idle time anew.
		time.Sleep(catalogIdle - time.Second)
		if _, err := f.service.Lines(ctx, "Master:1"); err != nil {
			t.Fatalf("Lines() = %v", err)
		}
		time.Sleep(catalogIdle - time.Second)
		if _, err := f.service.Lines(ctx, "Master:1"); err != nil {
			t.Fatalf("Lines() = %v", err)
		}
		if got := calls(); got != 1 {
			t.Errorf("a catalog in use was downloaded again: %d downloads, want 1", got)
		}

		time.Sleep(catalogIdle)
		synctest.Wait() // let the idle timer finish its work
		f.service.catalogMu.Lock()
		kept := f.service.catalog != nil
		f.service.catalogMu.Unlock()
		if kept {
			t.Errorf("the catalog is still in memory %v after its last use", catalogIdle)
		}
		if _, err := f.service.Lines(ctx, "Master:1"); err != nil {
			t.Fatalf("Lines() = %v", err)
		}
		if got := calls(); got != 2 {
			t.Errorf("lookup after the idle time: %d downloads in total, want 2", got)
		}
	})
}

func TestCatalogDownloadOutlivesItsCaller(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("listLines", geofoxtest.Response{Body: catalogAnswer})
		gone, cancel := context.WithCancel(context.Background())
		cancel()

		lines, err := f.service.Lines(gone, "Master:1")

		if err != nil || len(lines) != 1 {
			t.Errorf("Lines(cancelled context) = %v, %v; want the download to complete for later callers", lines, err)
		}
	})
}

func TestStationsStopsWithItsCaller(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("checkName", geofoxtest.Response{Body: `{"returnCode":"OK","results":[]}`})
		gone, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := f.service.Stations(gone, "Weis", "Hamburg")

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stations(cancelled context) = %v, want an error wrapping context.Canceled", err)
		}
	})
}
