package board

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

func TestStatusBeforeAnyoneAsks(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		time.Sleep(42 * time.Second)

		got := f.service.Status()

		want := Status{
			Version:               "0.1.0-test",
			Health:                Healthy,
			Uptime:                42 * time.Second,
			ConfigurationValid:    true,
			CredentialsConfigured: true,
			Stale:                 true,
			ErrorKind:             "none",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Status() differs (-want +got):\n%s", diff)
		}
		if got := len(f.geofox.Requests()); got != 0 {
			t.Errorf("Status() sent %d Geofox requests, want 0", got)
		}
	})
}

func TestStatusFollowsTheBoard(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		f.service.View(context.Background())
		time.Sleep(10 * time.Second)

		fresh := f.service.Status()
		want := Status{
			Version:               "0.1.0-test",
			Health:                Healthy,
			Uptime:                10 * time.Second,
			ConfigurationValid:    true,
			CredentialsConfigured: true,
			ConsumerIdle:          Age{Seconds: 10, Known: true},
			LastSuccessfulFetch:   noon(t),
			DataAge:               Age{Seconds: 10, Known: true},
			ErrorKind:             "none",
			RetryIn:               5 * time.Second,
		}
		if diff := cmp.Diff(want, fresh); diff != "" {
			t.Errorf("Status() after a fetch differs (-want +got):\n%s", diff)
		}

		// Geofox goes away while someone keeps watching.
		f.network.offline.Store(true)
		time.Sleep(5 * time.Second)
		f.service.View(context.Background())
		failing := f.service.Status()
		want = Status{
			Version:               "0.1.0-test",
			Health:                Degraded,
			Uptime:                15 * time.Second,
			ConfigurationValid:    true,
			CredentialsConfigured: true,
			ConsumerIdle:          Age{Seconds: 0, Known: true},
			LastSuccessfulFetch:   noon(t),
			DataAge:               Age{Seconds: 15, Known: true},
			Stale:                 true,
			ConsecutiveFailures:   1,
			ErrorKind:             "temporary",
			RetryIn:               30 * time.Second,
		}
		if diff := cmp.Diff(want, failing); diff != "" {
			t.Errorf("Status() during an outage differs (-want +got):\n%s", diff)
		}

		// Nobody watches any more: old data is no fault.
		time.Sleep(90 * time.Second)
		if got := f.service.Status(); got.Health != Healthy || !got.Stale || got.ConsumerIdle.Seconds != 90 {
			t.Errorf("Status() 90 s after the last View = health %q, stale %t, consumer idle %+v; want healthy, stale, 90 s",
				got.Health, got.Stale, got.ConsumerIdle)
		}
	})
}

func TestStatusHealth(t *testing.T) {
	// A window around the start of the bubble, and one that is over.
	night := map[string]any{"enabled": true, "start": "11:00", "end": "13:00"}
	day := map[string]any{"enabled": true, "start": "01:00", "end": "02:00"}

	tests := []struct {
		name string
		// arrange prepares the files and the stand-in.
		arrange func(t *testing.T, f *fixture)
		// view reports whether someone asks for the board.
		view bool
		// wait passes between the View and the Status.
		wait              time.Duration
		wantHealth        Health
		wantKind          string
		wantRateLimit     time.Duration
		wantNight         bool
		wantInvalidConfig bool
		wantNoCredentials bool
		wantStale         bool
		wantFailures      int
		// wantRetryIn is what is left of the backoff after the wait.
		wantRetryIn time.Duration
	}{
		{
			name: "fresh data",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
			},
			view:        true,
			wantHealth:  Healthy,
			wantKind:    "none",
			wantRetryIn: 15 * time.Second,
		},
		{
			name: "fresh data grown old while watched",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
			},
			view:       true,
			wait:       30 * time.Second,
			wantHealth: Degraded,
			wantKind:   "none",
			wantStale:  true,
		},
		{
			name: "credentials refused",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", geofoxtest.Response{Status: 401})
			},
			view:         true,
			wantHealth:   Unavailable,
			wantKind:     "authentication",
			wantStale:    true,
			wantFailures: 1,
			wantRetryIn:  30 * time.Second,
		},
		{
			name: "pause requested",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", geofoxtest.Response{Status: 429, Header: map[string][]string{"Retry-After": {"120"}}})
			},
			view:          true,
			wait:          20 * time.Second,
			wantHealth:    Degraded,
			wantKind:      "rate_limit",
			wantRateLimit: 100 * time.Second,
			wantStale:     true,
			wantFailures:  1,
			wantRetryIn:   100 * time.Second,
		},
		{
			name: "malformed answer",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", geofoxtest.Response{Body: "no json"})
			},
			view:         true,
			wantHealth:   Degraded,
			wantKind:     "technical",
			wantStale:    true,
			wantFailures: 1,
			wantRetryIn:  30 * time.Second,
		},
		{
			name: "outage at night",
			arrange: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) { config["night_shutdown"] = night }))
				f.network.offline.Store(true)
			},
			view:         true,
			wantHealth:   Healthy,
			wantKind:     "temporary",
			wantNight:    true,
			wantStale:    true,
			wantFailures: 1,
			wantRetryIn:  30 * time.Second,
		},
		{
			name: "outage outside the night window",
			arrange: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) { config["night_shutdown"] = day }))
				f.network.offline.Store(true)
			},
			view:         true,
			wantHealth:   Degraded,
			wantKind:     "temporary",
			wantStale:    true,
			wantFailures: 1,
			wantRetryIn:  30 * time.Second,
		},
		{
			name: "outage with a long refresh interval, still watched",
			arrange: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
					config["api"].(map[string]any)["refresh_seconds"] = 60
				}))
				f.network.offline.Store(true)
			},
			view:         true,
			wait:         179 * time.Second,
			wantHealth:   Degraded,
			wantKind:     "temporary",
			wantStale:    true,
			wantFailures: 1,
		},
		{
			name: "no credentials",
			arrange: func(t *testing.T, f *fixture) {
				if err := os.Remove(f.path("credentials.env")); err != nil {
					t.Fatalf("os.Remove(credentials.env) = %v", err)
				}
			},
			wantHealth:        Unavailable,
			wantKind:          "none",
			wantNoCredentials: true,
			wantStale:         true,
		},
		{
			name: "half of the credentials",
			arrange: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("credentials.env"), "GEOFOX_USER=user\n")
			},
			wantHealth:        Unavailable,
			wantKind:          "none",
			wantNoCredentials: true,
			wantStale:         true,
		},
		{
			name: "invalid configuration",
			arrange: func(t *testing.T, f *fixture) {
				writeFile(t, f.path("config.json"), "{}")
			},
			view:              true,
			wantHealth:        Unavailable,
			wantKind:          "none",
			wantInvalidConfig: true,
			wantStale:         true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inBubble(t, noon(t), func(t *testing.T, f *fixture) {
				test.arrange(t, f)
				if test.view {
					f.service.View(context.Background())
				}
				time.Sleep(test.wait)

				got := f.service.Status()

				type essentials struct {
					Health                Health
					ErrorKind             string
					RateLimitRemaining    time.Duration
					NightShutdown         bool
					ConfigurationValid    bool
					CredentialsConfigured bool
					Stale                 bool
					ConsecutiveFailures   int
					RetryIn               time.Duration
				}
				want := essentials{
					Health:                test.wantHealth,
					ErrorKind:             test.wantKind,
					RateLimitRemaining:    test.wantRateLimit,
					NightShutdown:         test.wantNight,
					ConfigurationValid:    !test.wantInvalidConfig,
					CredentialsConfigured: !test.wantNoCredentials,
					Stale:                 test.wantStale,
					ConsecutiveFailures:   test.wantFailures,
					RetryIn:               test.wantRetryIn,
				}
				gotEssentials := essentials{
					Health:                got.Health,
					ErrorKind:             got.ErrorKind,
					RateLimitRemaining:    got.RateLimitRemaining,
					NightShutdown:         got.NightShutdown,
					ConfigurationValid:    got.ConfigurationValid,
					CredentialsConfigured: got.CredentialsConfigured,
					Stale:                 got.Stale,
					ConsecutiveFailures:   got.ConsecutiveFailures,
					RetryIn:               got.RetryIn,
				}
				if diff := cmp.Diff(want, gotEssentials); diff != "" {
					t.Errorf("Status() differs (-want +got):\n%s", diff)
				}
			})
		})
	}
}

func TestStatusDoesNotWaitForAFetch(t *testing.T) {
	// The stand-in runs outside of the bubble, so the channels it uses must
	// not belong to the bubble either.
	arrived := make(chan struct{})
	release := make(chan struct{})
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		answer := departureList(t, scripted{Offset: 4})
		f.geofox.HandleConcurrent("departureList", func(context.Context, geofoxtest.Request) geofoxtest.Response {
			close(arrived)
			<-release
			return answer
		})
		done := make(chan View)
		go func() { done <- f.service.View(context.Background()) }()
		<-arrived

		got := f.service.Status()

		if !got.ConsumerIdle.Known || got.LastSuccessfulFetch != (time.Time{}) {
			t.Errorf("Status() during a fetch = consumer idle %+v, last fetch %v; want a known consumer and no fetch yet", got.ConsumerIdle, got.LastSuccessfulFetch)
		}
		close(release)
		if view := <-done; len(view.Rows) != 1 {
			t.Errorf("View() = %d rows, want 1", len(view.Rows))
		}
	})
}

func TestStatusJSON(t *testing.T) {
	tests := []struct {
		name   string
		status Status
		want   string
	}{
		{
			name:   "nothing known",
			status: Status{Version: "0.1.0", Health: Unavailable, Stale: true, ErrorKind: "none"},
			want: `{"schema_version":2,"version":"0.1.0","status":"unavailable","uptime_seconds":0,` +
				`"configuration_valid":false,"credentials_configured":false,"night_shutdown":false,` +
				`"consumer_idle_seconds":null,"last_successful_fetch":null,"data_age_seconds":null,"stale":true,` +
				`"consecutive_failures":0,"error_kind":"none","retry_in_seconds":0,` +
				`"rate_limit_active":false,"rate_limit_remaining_seconds":0}`,
		},
		{
			name: "everything known",
			status: Status{
				Version:               "0.1.0",
				Health:                Degraded,
				Uptime:                90*time.Minute + 999*time.Millisecond,
				ConfigurationValid:    true,
				CredentialsConfigured: true,
				NightShutdown:         true,
				ConsumerIdle:          Age{Seconds: 3, Known: true},
				LastSuccessfulFetch:   time.Date(2026, 7, 27, 12, 0, 0, 500, time.FixedZone("CEST", 7200)),
				DataAge:               Age{Seconds: 0, Known: true},
				ConsecutiveFailures:   2,
				ErrorKind:             "rate_limit",
				RetryIn:               1500 * time.Millisecond,
				RateLimitRemaining:    time.Nanosecond,
			},
			want: `{"schema_version":2,"version":"0.1.0","status":"degraded","uptime_seconds":5400,` +
				`"configuration_valid":true,"credentials_configured":true,"night_shutdown":true,` +
				`"consumer_idle_seconds":3,"last_successful_fetch":"2026-07-27T10:00:00Z","data_age_seconds":0,"stale":false,` +
				`"consecutive_failures":2,"error_kind":"rate_limit","retry_in_seconds":2,` +
				`"rate_limit_active":true,"rate_limit_remaining_seconds":1}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := json.Marshal(test.status)
			if err != nil {
				t.Fatalf("json.Marshal(%+v) = %v", test.status, err)
			}
			if diff := cmp.Diff(test.want, string(got)); diff != "" {
				t.Errorf("json.Marshal(Status) differs (-want +got):\n%s", diff)
			}
		})
	}
}

func ExampleStatus() {
	status := Status{Version: "0.1.0", Health: Healthy, ConfigurationValid: true, CredentialsConfigured: true, ErrorKind: "none"}
	encoded, _ := json.Marshal(status)
	fmt.Println(string(encoded))
	// Output:
	// {"schema_version":2,"version":"0.1.0","status":"healthy","uptime_seconds":0,"configuration_valid":true,"credentials_configured":true,"night_shutdown":false,"consumer_idle_seconds":null,"last_successful_fetch":null,"data_age_seconds":null,"stale":false,"consecutive_failures":0,"error_kind":"none","retry_in_seconds":0,"rate_limit_active":false,"rate_limit_remaining_seconds":0}
}
