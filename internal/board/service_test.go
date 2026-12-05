package board

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

func TestNewRequiresItsOptions(t *testing.T) {
	complete := Options{
		ConfigPath:       "config.json",
		CredentialsPath:  "credentials.env",
		StationCachePath: "var/stations.json",
		Gate:             geofox.NewGate("gate.json", 0),
		Location:         time.UTC,
	}
	tests := []struct {
		name string
		omit func(*Options)
	}{
		{name: "configuration path", omit: func(o *Options) { o.ConfigPath = "" }},
		{name: "credentials path", omit: func(o *Options) { o.CredentialsPath = "" }},
		{name: "station cache path", omit: func(o *Options) { o.StationCachePath = "" }},
		{name: "gate", omit: func(o *Options) { o.Gate = nil }},
		{name: "location", omit: func(o *Options) { o.Location = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := complete
			test.omit(&opts)
			if service, err := New(opts); err == nil {
				t.Errorf("New() without %s = %v, nil, want an error", test.name, service)
			}
		})
	}

	service, err := New(complete)
	if err != nil {
		t.Fatalf("New(complete options) = %v", err)
	}
	if got, want := service.cache.path, "var/departures.json"; got != want {
		t.Errorf("departure cache path = %q, want %q next to the station cache", got, want)
	}
}

func TestViewShowsDeparturesOfGeofox(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t,
			scripted{Line: "21", Direction: "U Niendorf Nord", StationID: "Master:82015", Offset: 12},
			scripted{Offset: 4, Delay: 180},
			scripted{Line: "184", Direction: "S Halstenbek", StationID: "Master:82039", Offset: 7, Cancelled: true},
		))

		got := f.service.View(context.Background())

		at := func(minute int) time.Time { return time.Date(2026, 7, 27, 12, minute, 0, 0, f.loc) }
		want := View{
			Rows: []Row{
				{Line: "186", Product: "UNKNOWN", Destination: "S Othmarschen", Station: "W", Time: "12:07", DepartureTime: at(7), DisplayTime: "7 min", Minutes: 7, TimeMode: "countdown", DelaySeconds: 180},
				{Line: "184", Product: "UNKNOWN", Destination: "S Halstenbek", Station: "W", Time: "12:07", DepartureTime: at(7), DisplayTime: "AUS", Minutes: 7, TimeMode: "countdown", Cancelled: true},
				{Line: "21", Product: "UNKNOWN", Destination: "U Niendorf Nord", Station: "R", Time: "12:12", DepartureTime: at(12), DisplayTime: "12 min", Minutes: 12, TimeMode: "countdown"},
			},
			DataAge:          Age{Seconds: 0, Known: true},
			LastUpdated:      noon(t),
			LastUpdatedLabel: "27.07.2026 12:00:00",
			MaxAgeSeconds:    300,
			RetryInSeconds:   15,
			State:            "Daten aktuell.",
			Signal:           `[["186", "S Othmarschen", "12:07", 180, false], ["184", "S Halstenbek", "12:07", 0, true]]`,
			ChangeSummary:    "Abfahrtsstatus geändert: 1 Ausfälle, 1 Verspätungen.",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("View() differs (-want +got):\n%s", diff)
		}
	})
}

func TestViewSharesOneFetchUntilRefreshIsDue(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

		for range 3 {
			f.service.View(context.Background())
		}
		if got := f.requests("departureList"); got != 1 {
			t.Errorf("3 calls of View() at once sent %d requests, want 1", got)
		}

		time.Sleep(14 * time.Second)
		aged := f.service.View(context.Background())
		if got := f.requests("departureList"); got != 1 {
			t.Errorf("View() after 14 s sent a request, %d in total, want still 1", got)
		}
		if want := (Age{Seconds: 14, Known: true}); aged.DataAge != want || aged.RetryInSeconds != 1 {
			t.Errorf("View() after 14 s = data age %+v, retry in %d s; want %+v and 1 s", aged.DataAge, aged.RetryInSeconds, want)
		}

		time.Sleep(time.Second)
		f.service.View(context.Background())
		if got := f.requests("departureList"); got != 2 {
			t.Errorf("View() after the refresh interval: %d requests in total, want 2", got)
		}
	})
}

func TestViewSharesOneFetchAmongConcurrentCallers(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))

		views := make([]View, 8)
		var callers sync.WaitGroup
		for i := range views {
			callers.Go(func() { views[i] = f.service.View(context.Background()) })
		}
		callers.Wait()

		if got := f.requests("departureList"); got != 1 {
			t.Errorf("8 concurrent calls of View() sent %d requests, want 1", got)
		}
		// Each caller owns its rows.
		views[0].Rows[0].Line = "changed"
		if got := views[1].Rows[0].Line; got != "186" {
			t.Errorf("changing the rows of one View changed another: line = %q, want %q", got, "186")
		}
	})
}

func TestViewDropsDeparturesOfAnotherConfiguration(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		f.service.View(context.Background())

		// Another station, and Geofox is down: nothing fits any more.
		writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
			config["stations"].([]any)[0].(map[string]any)["name"] = "Andere Station"
		}))
		f.network.offline.Store(true)
		got := f.service.View(context.Background())
		if len(got.Rows) != 0 || !got.LastUpdated.IsZero() || got.DataAge.Known {
			t.Errorf("View() after a change of stations = %d rows, last updated %v, data age %+v; want nothing of the previous configuration",
				len(got.Rows), got.LastUpdated, got.DataAge)
		}
		if want := "Daten veraltet. Geofox ist nicht erreichbar – letzter Stand wird verwendet."; got.State != want {
			t.Errorf("View().State = %q, want %q", got.State, want)
		}

		writeFile(t, f.path("config.json"), "invalid")
		got = f.service.View(context.Background())
		want := View{
			Rows:             []Row{},
			Error:            "Konfiguration oder Datenquelle nicht verfügbar.",
			LastUpdatedLabel: "Kein gültiger Datenstand",
			MaxAgeSeconds:    300,
			RetryInSeconds:   60,
			Stale:            true,
			State:            "Daten veraltet. Konfiguration oder Datenquelle nicht verfügbar.",
			Signal:           "[]",
			ChangeSummary:    "Abfahrtsstatus geändert: 0 Ausfälle, 0 Verspätungen.",
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("View() with an unreadable configuration differs (-want +got):\n%s", diff)
		}

		// Once the configuration is back, the service starts over.
		writeFile(t, f.path("config.json"), exampleConfig(t))
		f.network.offline.Store(false)
		if got := f.service.View(context.Background()); len(got.Rows) != 1 || got.Stale {
			t.Errorf("View() with the configuration restored = %d rows, stale %t; want 1 fresh row", len(got.Rows), got.Stale)
		}
	})
}

func TestViewChangeOfDisplaySettingsKeepsDepartures(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		f.service.View(context.Background())

		// The same stations, shown differently, while Geofox is down: the
		// cache still fits and bridges the gap.
		writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
			config["display"].(map[string]any)["time_mode"] = "departure_time"
		}))
		f.network.offline.Store(true)
		time.Sleep(5 * time.Second)

		got := f.service.View(context.Background())
		if len(got.Rows) != 1 || got.Rows[0].DisplayTime != "12:04" {
			t.Fatalf("View() after a change of the time mode = rows %+v, want the cached departure shown as 12:04", got.Rows)
		}
		if want := (Age{Seconds: 5, Known: true}); got.DataAge != want || !got.Stale {
			t.Errorf("View() = data age %+v, stale %t; want %+v and stale", got.DataAge, got.Stale, want)
		}
	})
}

func TestViewAfterRestartUsesCacheWhileGeofoxPostpones(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		f.service.View(context.Background())

		time.Sleep(30 * time.Second)
		limited := geofoxtest.Response{Status: 429, Header: map[string][]string{"Retry-After": {"600"}}}
		f.geofox.Respond("departureList", limited)
		restarted := f.newService(t)
		got := restarted.View(context.Background())

		if len(got.Rows) != 1 || got.Rows[0].Line != "186" {
			t.Fatalf("View() after a restart = rows %+v, want the cached departure of line 186", got.Rows)
		}
		want := View{
			Error:            "Geofox begrenzt Anfragen; erneuter Versuch nach Wartezeit.",
			DataAge:          Age{Seconds: 30, Known: true},
			LastUpdated:      noon(t),
			LastUpdatedLabel: "27.07.2026 12:00:00",
			MaxAgeSeconds:    300,
			RetryInSeconds:   600,
			Stale:            true,
			State:            "Daten veraltet. Geofox begrenzt Anfragen; erneuter Versuch nach Wartezeit.",
		}
		if diff := cmp.Diff(want, got, withoutRows); diff != "" {
			t.Errorf("View() after a restart differs (-want +got):\n%s", diff)
		}

		// Reloading the page must not get around the pause.
		time.Sleep(300 * time.Second)
		expired := restarted.View(context.Background())
		if got := f.requests("departureList"); got != 2 {
			t.Errorf("View() during the pause sent a request, %d in total, want 2", got)
		}
		wantState := "Daten veraltet – letzter Stand zu alt; Abfahrten ausgeblendet. Nächster Versuch in 300 Sekunden."
		if len(expired.Rows) != 0 || !expired.Expired || expired.State != wantState {
			t.Errorf("View() of expired data = %d rows, expired %t, state %q; want no rows, expired, state %q",
				len(expired.Rows), expired.Expired, expired.State, wantState)
		}
	})
}

func TestViewShowsFreshDeparturesWhenCacheCannotBeSaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns every directory")
	}
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		// A directory that others may write is no place for the cache key.
		if err := os.Chmod(f.dir, 0o777); err != nil {
			t.Fatalf("os.Chmod(%q) = %v", f.dir, err)
		}

		for range 3 {
			got := f.service.View(context.Background())
			if len(got.Rows) != 1 || got.Stale || got.Error != "" {
				t.Fatalf("View() = %d rows, stale %t, error %q; want 1 fresh row", len(got.Rows), got.Stale, got.Error)
			}
			time.Sleep(15 * time.Second)
		}

		if _, err := os.Stat(f.path("departures.json")); err == nil {
			t.Errorf("the cache was written into a directory that is not private")
		}
		const warning = "WARN Abfahrtscache konnte nicht gespeichert werden"
		if got := f.log.count(warning); got != 1 {
			t.Errorf("logged %q %d times for 3 fetches, want once", warning, got)
		}
	})
}

func TestViewIgnoresDamagedCache(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		f.service.View(context.Background())
		writeFile(t, f.path("departures.json"), `{"schema_version":2,"payload":"e30=","mac":"00"}`)
		f.network.offline.Store(true)

		got := f.newService(t).View(context.Background())

		if len(got.Rows) != 0 || got.DataAge.Known {
			t.Errorf("View() with a forged cache = %d rows, data age %+v; want none", len(got.Rows), got.DataAge)
		}
		const warning = "WARN Abfahrtscache ignoriert"
		if got := f.log.count(warning); got != 1 {
			t.Errorf("logged %q %d times, want once", warning, got)
		}
	})
}

func TestViewIgnoresCacheOfAnotherSchemaSilently(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("departures.json"), `{"schema_version":3,"fetched_at":"2026-07-27T11:59:00+02:00"}`)
		f.network.offline.Store(true)

		got := f.service.View(context.Background())

		if got.DataAge.Known {
			t.Errorf("View() read a cache of another schema version: data age %+v, want unknown", got.DataAge)
		}
		if got := f.log.count("WARN Abfahrtscache ignoriert"); got != 0 {
			t.Errorf("a cache of another schema version was reported as a problem %d times, want 0", got)
		}
	})
}

func TestViewFetchesAgainWhenCredentialsChange(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", geofoxtest.Response{Status: 401})
		rejected := f.service.View(context.Background())
		if want := "Geofox-Anmeldung fehlgeschlagen."; rejected.Error != want || rejected.RetryInSeconds != 30 {
			t.Fatalf("View() with refused credentials = error %q, retry in %d s; want %q and 30 s", rejected.Error, rejected.RetryInSeconds, want)
		}

		// New credentials end the backoff at once.
		time.Sleep(time.Second)
		writeFile(t, f.path("credentials.env"), "GEOFOX_USER=other\nGEOFOX_PASSWORD=better-password\n")
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		accepted := f.service.View(context.Background())

		if len(accepted.Rows) != 1 || accepted.Error != "" {
			t.Errorf("View() after new credentials = %d rows, error %q; want 1 row and no error", len(accepted.Rows), accepted.Error)
		}
		requests := f.geofox.Requests()
		if got := requests[len(requests)-1].Header.Get("geofox-auth-user"); got != "other" {
			t.Errorf("request after new credentials was sent as user %q, want %q", got, "other")
		}
	})
}

func TestViewReportsUnreadableCredentialsAsOutage(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("credentials.env"), "GEOFOX_USER=\xff\n")

		got := f.service.View(context.Background())

		if want := "Geofox ist nicht erreichbar – letzter Stand wird verwendet."; got.Error != want {
			t.Errorf("View().Error = %q, want %q", got.Error, want)
		}
		if got := f.requests("departureList"); got != 0 {
			t.Errorf("View() sent %d requests without credentials, want 0", got)
		}
	})
}

func TestViewFetchOutlivesItsCaller(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		gone, cancel := context.WithCancel(context.Background())
		cancel()

		got := f.service.View(gone)

		if len(got.Rows) != 1 || got.Error != "" {
			t.Errorf("View(cancelled context) = %d rows, error %q; want the fetch to complete for later callers", len(got.Rows), got.Error)
		}
	})
}

func TestViewFallsBackToEnvironmentCredentials(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		if err := os.Remove(f.path("credentials.env")); err != nil {
			t.Fatalf("os.Remove(credentials.env) = %v", err)
		}
		f.geofox.Respond("departureList", departureList(t, scripted{Offset: 4}))
		service, err := New(Options{
			ConfigPath:       f.path("config.json"),
			CredentialsPath:  f.path("credentials.env"),
			StationCachePath: f.path("stations.json"),
			Gate:             geofox.NewGate(f.path("gate.json"), 0),
			HTTPClient:       f.service.httpClient,
			Location:         f.loc,
			Getenv: func(name string) string {
				return map[string]string{"GEOFOX_USER": "from-env", "GEOFOX_PASSWORD": "secret"}[name]
			},
		})
		if err != nil {
			t.Fatalf("New() = %v", err)
		}

		if got := service.View(context.Background()); len(got.Rows) != 1 {
			t.Fatalf("View() with credentials from the environment = %d rows, error %q; want 1 row", len(got.Rows), got.Error)
		}
		if got := f.geofox.Requests()[0].Header.Get("geofox-auth-user"); got != "from-env" {
			t.Errorf("request was sent as user %q, want %q", got, "from-env")
		}
	})
}

func TestViewCutsRowsToConfiguredNumber(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		writeFile(t, f.path("config.json"), editedConfig(t, func(config map[string]any) {
			config["api"].(map[string]any)["max_departures"] = 2
		}))
		many := make([]scripted, 40)
		for i := range many {
			many[i].Offset = i
		}
		f.geofox.Respond("departureList", departureList(t, many...))

		got := f.service.View(context.Background())

		if len(got.Rows) != 2 {
			t.Errorf("View() = %d rows, want 2", len(got.Rows))
		}
		if got := len(f.service.state.departures); got != maxFetched {
			t.Errorf("service keeps %d departures of 40 offered, want %d", got, maxFetched)
		}
	})
}

func TestClassify(t *testing.T) {
	const unreachable = "Geofox ist nicht erreichbar – letzter Stand wird verwendet."
	tests := []struct {
		name      string
		err       error
		wantText  string
		wantKind  string
		wantRetry time.Duration
	}{
		{name: "refused", err: &geofox.Error{Kind: geofox.KindCredentials, HTTPStatus: 401}, wantText: "Geofox-Anmeldung fehlgeschlagen.", wantKind: "authentication"},
		{name: "forbidden", err: &geofox.Error{Kind: geofox.KindCredentials, HTTPStatus: 403}, wantText: "Geofox-Anmeldung fehlgeschlagen.", wantKind: "authentication"},
		{name: "limited", err: &geofox.Error{Kind: geofox.KindRateLimit, HTTPStatus: 429, RetryAfter: time.Minute}, wantText: "Geofox begrenzt Anfragen; erneuter Versuch nach Wartezeit.", wantKind: "rate_limit", wantRetry: time.Minute},
		{name: "down", err: &geofox.Error{Kind: geofox.KindTemporary, HTTPStatus: 503}, wantText: unreachable, wantKind: "temporary"},
		{name: "rejected", err: &geofox.Error{Kind: geofox.KindValidation, HTTPStatus: 400, RetryAfter: time.Second}, wantText: unreachable, wantKind: "technical", wantRetry: time.Second},
		{name: "malformed", err: &geofox.Error{Kind: geofox.KindTechnical}, wantText: unreachable, wantKind: "technical"},
		{name: "local", err: os.ErrPermission, wantText: unreachable, wantKind: "technical"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			text, kind, retry := classify(test.err)
			if text != test.wantText || kind != test.wantKind || retry != test.wantRetry {
				t.Errorf("classify(%v) = %q, %q, %v; want %q, %q, %v", test.err, text, kind, retry, test.wantText, test.wantKind, test.wantRetry)
			}
		})
	}
}

func TestClient(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		f.geofox.Respond("checkName", geofoxtest.Response{Body: `{"returnCode":"OK","results":[]}`})

		stored, err := f.service.Client(geofox.Credentials{})
		if err != nil {
			t.Fatalf("Client(stored credentials) = %v", err)
		}
		if _, err := stored.FindStations(context.Background(), "Weis", "Hamburg"); err != nil {
			t.Fatalf("FindStations() = %v", err)
		}
		given, err := f.service.Client(geofox.Credentials{User: "candidate", Password: "candidate-password"})
		if err != nil {
			t.Fatalf("Client(given credentials) = %v", err)
		}
		if _, err := given.FindStations(context.Background(), "Weis", "Hamburg"); err != nil {
			t.Fatalf("FindStations() = %v", err)
		}

		var users []string
		for _, r := range f.geofox.Requests() {
			users = append(users, r.Header.Get("geofox-auth-user"))
		}
		if diff := cmp.Diff([]string{"fake-geofox-user", "candidate"}, users); diff != "" {
			t.Errorf("requests were sent as other users (-want +got):\n%s", diff)
		}

		if _, err := f.service.Client(geofox.Credentials{User: "only-user"}); messageOf(err) != "GEOFOX_USER und GEOFOX_PASSWORD müssen gesetzt sein" {
			t.Errorf("Client(user without password) error = %v, want the message about missing credentials", err)
		}
		writeFile(t, f.path("credentials.env"), "GEOFOX_USER=\xff\n")
		if _, err := f.service.Client(geofox.Credentials{}); err == nil {
			t.Errorf("Client() with an unreadable credentials file = nil error, want an error")
		}
		writeFile(t, f.path("config.json"), "{}")
		if _, err := f.service.Client(geofox.Credentials{}); messageOf(err) != "Konfiguration benötigt api, display und stations" {
			t.Errorf("Client() with an empty configuration error = %v, want the validation message", err)
		}
	})
}

func TestViewWithInaccessibleCredentialsFile(t *testing.T) {
	inBubble(t, noon(t), func(t *testing.T, f *fixture) {
		// A path below a regular file can never be inspected.
		service, err := New(Options{
			ConfigPath:       f.path("config.json"),
			CredentialsPath:  f.path("config.json/credentials.env"),
			StationCachePath: f.path("stations.json"),
			Gate:             geofox.NewGate(f.path("gate.json"), 0),
			HTTPClient:       f.service.httpClient,
			Location:         f.loc,
		})
		if err != nil {
			t.Fatalf("New() = %v", err)
		}

		got := service.View(context.Background())

		if want := "Konfiguration oder Datenquelle nicht verfügbar."; got.Error != want || got.RetryInSeconds != 60 {
			t.Errorf("View() = error %q, retry in %d s; want %q and 60 s", got.Error, got.RetryInSeconds, want)
		}
	})
}
