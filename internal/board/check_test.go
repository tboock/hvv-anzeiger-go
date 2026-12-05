package board

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// TestCheckStations runs the cases of testdata/check_stations.json: a
// candidate configuration, the credentials that come with it, how Geofox
// answers, and the completed configuration or the error that results.
func TestCheckStations(t *testing.T) {
	var tests []struct {
		Name string `json:"name"`
		// NoCredentials reports that no Geofox credentials are stored.
		NoCredentials bool          `json:"no_credentials"`
		Candidate     config.Config `json:"candidate"`
		// Credentials are passed to CheckStations.
		Credentials struct {
			User     string `json:"user"`
			Password string `json:"password"`
		} `json:"credentials"`
		script
		// Want is the completed configuration, and Error the failure if
		// there is none.
		Want  *config.Config `json:"want"`
		Error *failure       `json:"error"`
	}
	readTable(t, "check_stations.json", &tests)

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				if test.NoCredentials {
					removeFile(t, f.path("credentials.env"))
				}
				test.script.apply(t, f)
				creds := geofox.Credentials{User: test.Credentials.User, Password: test.Credentials.Password}

				got, err := f.service.CheckStations(context.Background(), &test.Candidate, creds)

				if diff := cmp.Diff(test.Error, failureOf(err)); diff != "" {
					t.Errorf("CheckStations() = _, %v; the error differs (-want +got):\n%s", err, diff)
				}
				if diff := cmp.Diff(test.Want, got, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("CheckStations() differs (-want +got):\n%s", diff)
				}
				requests, _ := f.network.sent(0)
				if diff := cmp.Diff(test.Requests, requests, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("CheckStations() sent other requests to Geofox (-want +got):\n%s", diff)
				}
			})
		})
	}
}

// A branching catalog: line U1 runs from Kellinghusenstraße (K) either to
// Ohlsdorf (O) and on to Norderstedt (N), or to Ohlsdorf and on to the
// airport, where Ohlsdorf has another name on the second branch.
const branchingCatalog = `{"returnCode":"OK","lines":[` +
	`{"id":"line:U1","name":"U1","type":{"simpleType":"TRAIN"},"sublines":[` +
	`{"vehicleType":"UBAHN","stationSequence":[{"id":"K","name":"Kellinghusenstraße"},{"id":"O","name":"Ohlsdorf"},{"id":"N","name":"Norderstedt Mitte"}]},` +
	`{"vehicleType":"UBAHN","stationSequence":[{"id":"K","name":"Kellinghusenstraße"},{"id":"O","name":"Ohlsdorf (Flughafenzug)"},{"id":"A","name":"Hamburg Airport"}]}]},` +
	`{"id":"line:25","name":"25","type":{"simpleType":"BUS"},"sublines":[` +
	`{"vehicleType":"METROBUS","stationSequence":[{"id":"K","name":"Kellinghusenstraße"},{"id":"W","name":"Winterhude"}]}]}]}`

const kellinghusenAnswer = `{"returnCode":"OK","results":[` +
	`{"id":"K","name":"Kellinghusenstraße","city":"Hamburg","combinedName":"Hamburg, Kellinghusenstraße","type":"STATION","serviceTypes":["u","bus"]}]}`

func TestCheckStationsCompletesRoutes(t *testing.T) {
	station := func(routes ...config.Route) *config.Config {
		return &config.Config{
			API:      config.API{RefreshSeconds: 20},
			Stations: []config.Station{{Name: " kellinghusenstraße ", ID: " K ", Label: "K", Routes: routes}},
		}
	}
	tests := []struct {
		name      string
		candidate *config.Config
		want      []config.Route
	}{
		{
			name:      "direction",
			candidate: station(config.Route{Line: "u1", Destination: "vom Browser", LineID: " line:U1 ", FilterMode: " direction ", FilterStationIDs: []string{" O ", "", "N"}}),
			want: []config.Route{
				{Line: "U1", Destination: "Richtung Norderstedt Mitte", LineID: "line:U1", Product: "UBAHN", FilterMode: "direction", FilterStationIDs: []string{"O", "N"}},
			},
		},
		{
			name:      "target station",
			candidate: station(config.Route{Line: "?", LineID: "line:U1", FilterMode: "destination", FilterStationIDs: []string{"A"}}),
			want: []config.Route{
				{Line: "U1", Destination: "Hamburg Airport", LineID: "line:U1", Product: "UBAHN", FilterMode: "destination", FilterStationIDs: []string{"A"}},
			},
		},
		{
			name:      "target station on two branches takes the name of the last",
			candidate: station(config.Route{Line: "U1", LineID: "line:U1", FilterMode: "destination", FilterStationIDs: []string{"O"}}),
			want: []config.Route{
				{Line: "U1", Destination: "Ohlsdorf (Flughafenzug)", LineID: "line:U1", Product: "UBAHN", FilterMode: "destination", FilterStationIDs: []string{"O"}},
			},
		},
		{
			name: "routes by name next to a selected line stay as they are",
			candidate: station(
				config.Route{Line: "6", Destination: "Borgweg"},
				config.Route{Line: "x", LineID: "line:25", FilterMode: "destination", FilterStationIDs: []string{"W"}},
			),
			want: []config.Route{
				{Line: "6", Destination: "Borgweg"},
				{Line: "25", Destination: "Winterhude", LineID: "line:25", Product: "METROBUS", FilterMode: "destination", FilterStationIDs: []string{"W"}},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				f.geofox.Respond("checkName", geofoxtest.Response{Body: kellinghusenAnswer})
				f.geofox.Respond("listLines", geofoxtest.Response{Body: branchingCatalog})
				before, err := json.Marshal(test.candidate)
				if err != nil {
					t.Fatalf("json.Marshal(candidate) = %v", err)
				}

				got, err := f.service.CheckStations(context.Background(), test.candidate, geofox.Credentials{})

				if err != nil {
					t.Fatalf("CheckStations() = %v", err)
				}
				want := &config.Config{
					API: config.API{RefreshSeconds: 20},
					Stations: []config.Station{{
						Name: "Kellinghusenstraße", City: "Hamburg", ID: "K", Label: "K", ServiceTypes: []string{"u", "bus"}, Routes: test.want,
					}},
				}
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("CheckStations() differs (-want +got):\n%s", diff)
				}
				if after, err := json.Marshal(test.candidate); err != nil || string(after) != string(before) {
					t.Errorf("CheckStations() changed its argument: %s (error %v), want %s", after, err, before)
				}
				// The search uses the trimmed name and the default city.
				name := struct {
					TheName struct{ Name, City string } `json:"theName"`
				}{}
				if err := json.Unmarshal(f.geofox.Requests()[0].Body, &name); err != nil {
					t.Fatalf("json.Unmarshal(checkName request) = %v", err)
				}
				if name.TheName.Name != "kellinghusenstraße" || name.TheName.City != "Hamburg" {
					t.Errorf("checkName asked for %q in %q, want %q in %q", name.TheName.Name, name.TheName.City, "kellinghusenstraße", "Hamburg")
				}
			})
		})
	}
}

func TestCheckStationsRejections(t *testing.T) {
	route := func(edit func(r *config.Route)) []config.Route {
		r := config.Route{Line: "U1", LineID: "line:U1", FilterMode: "direction", FilterStationIDs: []string{"O", "N"}}
		edit(&r)
		return []config.Route{r}
	}
	long := strings.Repeat("ß", 161)
	tests := []struct {
		name      string
		station   config.Station
		wantField string
		want      string
	}{
		{name: "no name", station: config.Station{ID: "K"}, wantField: "stations[1]", want: "Haltestelle 2: Bitte einen Geofox-Vorschlag auswählen"},
		{name: "long name", station: config.Station{Name: long[:121*2], ID: "K"}, wantField: "stations[1]", want: "Haltestelle 2: Eingabe ist zu lang"},
		{name: "long city", station: config.Station{Name: "K", City: long[:81*2], ID: "K"}, wantField: "stations[1]", want: "Haltestelle 2: Eingabe ist zu lang"},
		{name: "long ID", station: config.Station{Name: "K", ID: long}, wantField: "stations[1]", want: "Haltestelle 2: Eingabe ist zu lang"},
		{name: "ID that Geofox does not return", station: config.Station{Name: "Kellinghusenstraße", ID: "other"}, wantField: "stations[1]", want: "Haltestelle 2: Geofox findet die ausgewählte Haltestelle nicht mehr"},
		{name: "no routes", station: config.Station{Name: "Kellinghusenstraße", ID: "K"}, wantField: "stations[1].routes", want: "Haltestelle 2: Mindestens eine Linie auswählen"},
		{
			name: "filter without line",
			station: config.Station{Name: "K", ID: "K", Routes: []config.Route{
				{Line: "25", LineID: "line:25", FilterMode: "destination", FilterStationIDs: []string{"W"}},
				{Line: "6", FilterStationIDs: []string{"W"}},
			}},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Filter benötigt eine Geofox-Linien-ID",
		},
		{
			name: "filter mode without line",
			station: config.Station{Name: "K", ID: "K", Routes: []config.Route{
				{Line: "25", LineID: "line:25", FilterMode: "destination", FilterStationIDs: []string{"W"}},
				{Line: "6", FilterMode: "direction"},
			}},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Filter benötigt eine Geofox-Linien-ID",
		},
		{
			name:      "line that does not call",
			station:   config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) { r.LineID = "line:U3" })},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Linie ist an dieser Haltestelle nicht verfügbar",
		},
		{
			name:      "no filter mode",
			station:   config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) { r.FilterMode = "" })},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Für Linie U1 Richtung oder Zielstation auswählen",
		},
		{
			name:      "unknown filter mode",
			station:   config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) { r.FilterMode = "via" })},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Für Linie U1 Richtung oder Zielstation auswählen",
		},
		{
			name:      "no filter stations",
			station:   config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) { r.FilterStationIDs = nil })},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Filter für Linie U1 ist ungültig",
		},
		{
			name:      "direction that is no branch",
			station:   config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) { r.FilterStationIDs = []string{"O"} })},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Die gewählte Richtung konnte für U1 nicht eindeutig bestimmt werden",
		},
		{
			name: "two target stations",
			station: config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) {
				r.FilterMode = "destination"
			})},
			wantField: "stations[1]",
			want:      "Haltestelle 2: Eine Zielstation auswählen",
		},
		{
			name: "blank target station",
			station: config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) {
				r.FilterMode, r.FilterStationIDs = "destination", []string{" "}
			})},
			wantField: "stations[1]",
			want:      "Haltestelle 2: Eine Zielstation auswählen",
		},
		{
			name: "target station off the line",
			station: config.Station{Name: "K", ID: "K", Routes: route(func(r *config.Route) {
				r.FilterMode, r.FilterStationIDs = "destination", []string{"W"}
			})},
			wantField: "stations[1].routes",
			want:      "Haltestelle 2: Zielstation liegt ab dieser Haltestelle nicht auf Linie U1",
		},
	}
	valid := config.Station{Name: "Kellinghusenstraße", ID: "K", Routes: []config.Route{{Line: "6", Destination: "Borgweg"}}}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				f.geofox.Respond("checkName", geofoxtest.Response{Body: kellinghusenAnswer})
				f.geofox.Respond("listLines", geofoxtest.Response{Body: branchingCatalog})
				candidate := &config.Config{Stations: []config.Station{valid, test.station}}

				got, err := f.service.CheckStations(context.Background(), candidate, geofox.Credentials{})

				var rejected *config.ValidationError
				if !errors.As(err, &rejected) {
					t.Fatalf("CheckStations() = %v, %v; want a *config.ValidationError", got, err)
				}
				if rejected.Field != test.wantField || rejected.Message != test.want {
					t.Errorf("CheckStations() rejects field %q with %q, want field %q with %q", rejected.Field, rejected.Message, test.wantField, test.want)
				}
			})
		})
	}
}

func TestCheckStationsWithoutStations(t *testing.T) {
	f := newFixture(t, geofoxtest.NewServer(t), time.Now())

	got, err := f.service.CheckStations(context.Background(), &config.Config{}, geofox.Credentials{})

	var rejected *config.ValidationError
	if !errors.As(err, &rejected) || rejected.Field != "" || rejected.Message != "Mindestens eine Haltestelle muss konfiguriert sein" {
		t.Errorf("CheckStations(no stations) = %v, %v; want the validation error about a missing station", got, err)
	}
}

func TestCheckStationsUsesGivenCredentials(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("checkName", geofoxtest.Response{Body: kellinghusenAnswer})
		f.geofox.Respond("listLines", geofoxtest.Response{Body: branchingCatalog})
		candidate := &config.Config{Stations: []config.Station{{
			Name: "Kellinghusenstraße", ID: "K",
			Routes: []config.Route{{LineID: "line:25", FilterMode: "destination", FilterStationIDs: []string{"W"}}},
		}}}

		if _, err := f.service.CheckStations(context.Background(), candidate, geofox.Credentials{User: "candidate", Password: "candidate-password"}); err != nil {
			t.Fatalf("CheckStations() = %v", err)
		}

		var users []string
		for _, r := range f.geofox.Requests() {
			users = append(users, r.Endpoint+" as "+r.Header.Get("geofox-auth-user"))
		}
		if want := []string{"checkName as candidate", "listLines as candidate"}; !slices.Equal(users, want) {
			t.Errorf("CheckStations() sent %q, want %q", users, want)
		}
	})
}

func TestCheckStationsPassesFailuresOn(t *testing.T) {
	candidate := func() *config.Config {
		return &config.Config{Stations: []config.Station{{
			Name: "Kellinghusenstraße", ID: "K",
			Routes: []config.Route{{LineID: "line:25", FilterMode: "destination", FilterStationIDs: []string{"W"}}},
		}}}
	}
	t.Run("catalog", func(t *testing.T) {
		inBubble(t, noon(t), func(t *testing.T, f *fixture) {
			f.geofox.Respond("checkName", geofoxtest.Response{Body: kellinghusenAnswer})
			f.geofox.Respond("listLines", geofoxtest.Response{Status: 503})

			_, err := f.service.CheckStations(context.Background(), candidate(), geofox.Credentials{})

			var failure *geofox.Error
			if !errors.As(err, &failure) || failure.Kind != geofox.KindTemporary {
				t.Errorf("CheckStations() with a failing catalog = %v, want a temporary *geofox.Error", err)
			}
		})
	})
	t.Run("configuration", func(t *testing.T) {
		inBubble(t, noon(t), func(t *testing.T, f *fixture) {
			writeFile(t, f.path("config.json"), "{}")

			_, err := f.service.CheckStations(context.Background(), candidate(), geofox.Credentials{})

			if got, want := messageOf(err), "Konfiguration benötigt api, display und stations"; got != want {
				t.Errorf("CheckStations() with an invalid active configuration: message = %q, want %q", got, want)
			}
		})
	})
}
