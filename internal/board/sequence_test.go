package board

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// withoutRows makes a comparison of two views skip the rows and what is
// derived from them, for tests that are about the state of the board.
var withoutRows = cmpopts.IgnoreFields(View{}, "Rows", "Signal", "ChangeSummary")

// lists makes Geofox list n departures of the first configured route.
func lists(n int) func(*testing.T, *fixture) {
	return func(t *testing.T, f *fixture) {
		departures := make([]scripted, n)
		for i := range departures {
			departures[i].Offset = 4 + 3*i
		}
		f.network.offline.Store(false)
		f.geofox.Respond("departureList", departureList(t, departures...))
	}
}

// answers makes Geofox answer every request for departures with response.
func answers(response geofoxtest.Response) func(*testing.T, *fixture) {
	return func(_ *testing.T, f *fixture) {
		f.network.offline.Store(false)
		f.geofox.Respond("departureList", response)
	}
}

// cut takes the network down.
func cut(_ *testing.T, f *fixture) { f.network.offline.Store(true) }

// listingRequest is what the service asks Geofox for with the example
// configuration, apart from the time of the request.
const listingRequest = `{
	"version": 63,
	"language": "de",
	"maxList": 30,
	"maxTimeOffset": 90,
	"useRealtime": true,
	"stations": [
		{"name": "Weistritzstraße", "city": "Hamburg", "id": "Master:82039", "type": "STATION"},
		{"name": "Recknitzstraße", "city": "Hamburg", "id": "Master:82015", "type": "STATION"}
	]
}`

// splitListing takes the time out of the body of a request for departures.
// It returns the time as "DD.MM.YYYY HH:MM" and the rest of the document.
func splitListing(body []byte) (when string, rest map[string]any, err error) {
	if err := json.Unmarshal(body, &rest); err != nil {
		return "", nil, err
	}
	at, ok := rest["time"].(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("request has no time: %s", body)
	}
	delete(rest, "time")
	return fmt.Sprintf("%v %v", at["date"], at["time"]), rest, nil
}

// TestViewSequences follows the board through fetches, failures and the
// pauses after them. Each step asks for the board once and states what a
// consumer is told and what Geofox was asked for it.
func TestViewSequences(t *testing.T) {
	const (
		unreachable = "Geofox ist nicht erreichbar – letzter Stand wird verwendet."
		refused     = "Geofox-Anmeldung fehlgeschlagen."
		limited     = "Geofox begrenzt Anfragen; erneuter Versuch nach Wartezeit."
		noConfig    = "Konfiguration oder Datenquelle nicht verfügbar."
	)
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 7, 27, hour, minute, second, 0, berlin(t))
	}
	// fresh is the board right after a successful fetch at noon.
	fresh := View{
		DataAge:          Age{Known: true},
		LastUpdated:      at(12, 0, 0),
		LastUpdatedLabel: "27.07.2026 12:00:00",
		MaxAgeSeconds:    300,
		RetryInSeconds:   15,
		State:            "Daten aktuell.",
	}
	// unconfigured is the board without a readable configuration.
	unconfigured := View{
		Error:            noConfig,
		LastUpdatedLabel: "Kein gültiger Datenstand",
		MaxAgeSeconds:    300,
		RetryInSeconds:   60,
		Stale:            true,
		State:            "Daten veraltet. " + noConfig,
	}
	// A step lets time pass, changes how Geofox behaves and asks for the
	// board, in this order.
	type step struct {
		wait    time.Duration
		arrange func(t *testing.T, f *fixture) // nil keeps Geofox as it is
		// want is the board without its rows, which wantRows counts.
		want     View
		wantRows int
		// wantAsked holds the time of every request for departures the
		// step caused, as Geofox was told it.
		wantAsked []string
	}
	tests := []struct {
		name string
		// prepare changes the files of the fixture before the first step.
		prepare func(t *testing.T, f *fixture)
		steps   []step
	}{
		{
			name: "one fetch serves everyone who asks",
			steps: []step{
				{arrange: lists(3), want: fresh, wantRows: 3, wantAsked: []string{"27.07.2026 12:00"}},
				{want: fresh, wantRows: 3},
				{want: fresh, wantRows: 3},
			},
		},
		{
			name: "no departures",
			steps: []step{
				{arrange: lists(0), want: fresh, wantAsked: []string{"27.07.2026 12:00"}},
			},
		},
		{
			name: "more departures than configured rows",
			prepare: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
					config["api"].(map[string]any)["max_departures"] = 2
				}))
			},
			steps: []step{
				{arrange: lists(5), want: fresh, wantRows: 2, wantAsked: []string{"27.07.2026 12:00"}},
			},
		},
		{
			name: "outage: stale, then hidden, then back",
			steps: []step{
				{arrange: lists(3), want: fresh, wantRows: 3, wantAsked: []string{"27.07.2026 12:00"}},
				{
					wait:    20 * time.Second,
					arrange: cut,
					want: View{
						Error:            unreachable,
						DataAge:          Age{Seconds: 20, Known: true},
						LastUpdated:      at(12, 0, 0),
						LastUpdatedLabel: "27.07.2026 12:00:00",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + unreachable,
					},
					wantRows:  3,
					wantAsked: []string{"27.07.2026 12:00"},
				},
				{
					// The next attempt is not due yet.
					wait: 10 * time.Second,
					want: View{
						Error:            unreachable,
						DataAge:          Age{Seconds: 30, Known: true},
						LastUpdated:      at(12, 0, 0),
						LastUpdatedLabel: "27.07.2026 12:00:00",
						MaxAgeSeconds:    300,
						RetryInSeconds:   20,
						Stale:            true,
						State:            "Daten veraltet. " + unreachable,
					},
					wantRows: 3,
				},
				{
					// The data reaches its maximum age; the second failure
					// doubles the pause again.
					wait: 270 * time.Second,
					want: View{
						Error:            unreachable,
						DataAge:          Age{Seconds: 300, Known: true},
						LastUpdated:      at(12, 0, 0),
						LastUpdatedLabel: "27.07.2026 12:00:00",
						MaxAgeSeconds:    300,
						RetryInSeconds:   60,
						Expired:          true,
						Stale:            true,
						State:            "Daten veraltet – letzter Stand zu alt; Abfahrten ausgeblendet. Nächster Versuch in 60 Sekunden.",
					},
					wantAsked: []string{"27.07.2026 12:05"},
				},
				{
					wait:    400 * time.Second,
					arrange: lists(3),
					want: View{
						DataAge:          Age{Known: true},
						LastUpdated:      at(12, 11, 40),
						LastUpdatedLabel: "27.07.2026 12:11:40",
						MaxAgeSeconds:    300,
						RetryInSeconds:   15,
						State:            "Daten aktuell.",
					},
					wantRows:  3,
					wantAsked: []string{"27.07.2026 12:11"},
				},
			},
		},
		{
			name: "credentials refused: each failure doubles the pause",
			steps: []step{
				{
					arrange: answers(geofoxtest.Response{Status: 401}),
					want: View{
						Error:            refused,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + refused,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
				{
					wait: 30 * time.Second,
					want: View{
						Error:            refused,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   60,
						Stale:            true,
						State:            "Daten veraltet. " + refused,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
			},
		},
		{
			name: "pause that Geofox asks for",
			steps: []step{
				{
					arrange: answers(geofoxtest.Response{Status: 429, Header: map[string][]string{"Retry-After": {"120"}}}),
					want: View{
						Error:            limited,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   120,
						Stale:            true,
						State:            "Daten veraltet. " + limited,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
				{
					wait: 60 * time.Second,
					want: View{
						Error:            limited,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   60,
						Stale:            true,
						State:            "Daten veraltet. " + limited,
					},
				},
				{
					wait:    61 * time.Second,
					arrange: lists(3),
					want: View{
						DataAge:          Age{Known: true},
						LastUpdated:      at(12, 2, 1),
						LastUpdatedLabel: "27.07.2026 12:02:01",
						MaxAgeSeconds:    300,
						RetryInSeconds:   15,
						State:            "Daten aktuell.",
					},
					wantRows:  3,
					wantAsked: []string{"27.07.2026 12:02"},
				},
			},
		},
		{
			name: "network down before the first fetch",
			steps: []step{
				{
					arrange: cut,
					want: View{
						Error:            unreachable,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + unreachable,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
			},
		},
		{
			name: "Geofox out of service",
			steps: []step{
				{
					arrange: answers(geofoxtest.Response{Status: 503}),
					want: View{
						Error:            unreachable,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + unreachable,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
			},
		},
		{
			name: "request that Geofox rejects",
			steps: []step{
				{
					arrange: answers(geofoxtest.Response{Body: `{"returnCode":"ERROR_TEXT","errorText":"ungültige Anfrage"}`}),
					want: View{
						Error:            unreachable,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + unreachable,
					},
					wantAsked: []string{"27.07.2026 12:00"},
				},
			},
		},
		{
			name:    "no credentials",
			prepare: func(t *testing.T, f *fixture) { removeFile(t, f.path("credentials.env")) },
			steps: []step{
				{
					arrange: lists(3),
					want: View{
						Error:            refused,
						LastUpdatedLabel: "Noch kein erfolgreicher Abruf",
						MaxAgeSeconds:    300,
						RetryInSeconds:   30,
						Stale:            true,
						State:            "Daten veraltet. " + refused,
					},
				},
			},
		},
		{
			name:    "configuration that is not JSON",
			prepare: func(t *testing.T, f *fixture) { writeFile(t, f.path("config.json"), "{not json\n") },
			steps:   []step{{arrange: lists(3), want: unconfigured}},
		},
		{
			name: "configuration with an invalid setting",
			prepare: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
					config["api"].(map[string]any)["refresh_seconds"] = 5
				}))
			},
			steps: []step{{arrange: lists(3), want: unconfigured}},
		},
		{
			name:    "no configuration",
			prepare: func(t *testing.T, f *fixture) { removeFile(t, f.path("config.json")) },
			steps:   []step{{arrange: lists(3), want: unconfigured}},
		},
		{
			// Whether a consumer shows the board at night is its own
			// business; whoever asks gets current departures.
			name: "night window",
			prepare: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
					config["night_shutdown"] = map[string]any{"enabled": true, "start": "11:00", "end": "13:00"}
				}))
			},
			steps: []step{
				{arrange: lists(3), want: fresh, wantRows: 3, wantAsked: []string{"27.07.2026 12:00"}},
			},
		},
	}
	var wantListing map[string]any
	if err := json.Unmarshal([]byte(listingRequest), &wantListing); err != nil {
		t.Fatalf("json.Unmarshal(listingRequest) = %v", err)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				if test.prepare != nil {
					test.prepare(t, f)
				}
				for i, step := range test.steps {
					time.Sleep(step.wait)
					if step.arrange != nil {
						step.arrange(t, f)
					}
					_, before := f.network.sent(0)

					got := f.service.View(context.Background())

					if diff := cmp.Diff(step.want, got, withoutRows); diff != "" {
						t.Errorf("step %d: View() differs (-want +got):\n%s", i, diff)
					}
					if len(got.Rows) != step.wantRows {
						t.Errorf("step %d: View() has %d rows, want %d", i, len(got.Rows), step.wantRows)
					}
					var asked []string
					for _, body := range f.network.bodies("departureList", before) {
						when, listing, err := splitListing(body)
						if err != nil {
							t.Fatalf("step %d: request for departures: %v", i, err)
						}
						asked = append(asked, when)
						if diff := cmp.Diff(wantListing, listing); diff != "" {
							t.Errorf("step %d: View() asked Geofox for other departures (-want +got):\n%s", i, diff)
						}
					}
					if diff := cmp.Diff(step.wantAsked, asked); diff != "" {
						t.Errorf("step %d: View() asked Geofox for departures at other times (-want +got):\n%s", i, diff)
					}
					// Nothing else is requested: all stations have their ID.
					wantRequests := map[string]int{}
					if n := len(step.wantAsked); n > 0 {
						wantRequests["departureList"] = n
					}
					requests, _ := f.network.sent(before)
					if diff := cmp.Diff(wantRequests, requests); diff != "" {
						t.Errorf("step %d: View() sent other requests to Geofox (-want +got):\n%s", i, diff)
					}
				}
			})
		})
	}
}
