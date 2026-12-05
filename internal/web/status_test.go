package web

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/net/html"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// statusDocument is what the tests read from the status routes.
type statusDocument struct {
	SchemaVersion         int    `json:"schema_version"`
	Version               string `json:"version"`
	Status                string `json:"status"`
	ConfigurationValid    bool   `json:"configuration_valid"`
	CredentialsConfigured bool   `json:"credentials_configured"`
	ErrorKind             string `json:"error_kind"`
}

func TestStatusRoutes(t *testing.T) {
	tests := []struct {
		name string
		// arrange puts the service into the state under test.
		arrange    func(t *testing.T, f *fixture)
		wantStatus string
		wantCode   int // of /api/health
		wantLabel  string
	}{
		{
			name:       "idle service is healthy",
			arrange:    func(*testing.T, *fixture) {},
			wantStatus: "healthy", wantCode: http.StatusOK, wantLabel: "Gesund",
		},
		{
			name: "consumers with failing fetches degrade it",
			arrange: func(t *testing.T, f *fixture) {
				f.geofox.Respond("departureList", geofoxtest.Response{Status: http.StatusServiceUnavailable})
				f.get("/api/display", "127.0.0.1")
			},
			wantStatus: "degraded", wantCode: http.StatusServiceUnavailable, wantLabel: "Veraltet / eingeschränkt",
		},
		{
			name: "missing credentials make it unavailable",
			arrange: func(t *testing.T, f *fixture) {
				if err := removeFile(f.path("credentials.env")); err != nil {
					t.Fatalf("remove the credentials: %v", err)
				}
			},
			wantStatus: "unavailable", wantCode: http.StatusInternalServerError, wantLabel: "Nicht funktionsfähig",
		},
		{
			name: "damaged configuration makes it unavailable",
			arrange: func(t *testing.T, f *fixture) {
				f.write(t, "config.json", []byte("{damaged\n"))
			},
			wantStatus: "unavailable", wantCode: http.StatusInternalServerError, wantLabel: "Nicht funktionsfähig",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t, protected())
			test.arrange(t, f)
			before := len(f.geofox.Requests())

			for _, target := range []string{"/api/health", "/api/diagnostics"} {
				got := f.get(target, "127.0.0.1")
				wantCode := http.StatusOK
				if target == "/api/health" {
					wantCode = test.wantCode
				}
				if got.Code != wantCode {
					t.Errorf("GET %s status = %d, want %d", target, got.Code, wantCode)
				}
				var doc statusDocument
				if err := json.Unmarshal(got.Body.Bytes(), &doc); err != nil {
					t.Fatalf("GET %s body: %v", target, err)
				}
				if doc.SchemaVersion != board.StatusSchemaVersion || doc.Version != "test" || doc.Status != test.wantStatus {
					t.Errorf("GET %s = schema %d, version %q, status %q; want schema %d, version %q, status %q",
						target, doc.SchemaVersion, doc.Version, doc.Status, board.StatusSchemaVersion, "test", test.wantStatus)
				}
			}

			page := f.get("/diagnostics", "127.0.0.1")
			if page.Code != http.StatusOK {
				t.Fatalf("GET /diagnostics status = %d, want %d", page.Code, http.StatusOK)
			}
			doc, err := parseDocument(page.Body.String())
			if err != nil {
				t.Fatalf("GET /diagnostics: %v", err)
			}
			headline := findFirst(doc.main, func(n *html.Node) bool { return isElement(n, "h2") })
			if headline == nil || textOf(headline) != test.wantLabel {
				t.Errorf("GET /diagnostics headline = %v, want %q", headline, test.wantLabel)
			}
			if after := len(f.geofox.Requests()); after != before {
				t.Errorf("the status routes caused %d Geofox requests, want none", after-before)
			}
		})
	}
}

func TestDiagnosticsPage(t *testing.T) {
	f := newFixture(t, protected())
	got := f.get("/diagnostics", "127.0.0.1")
	doc, err := parseDocument(got.Body.String())
	if err != nil {
		t.Fatalf("GET /diagnostics: %v", err)
	}

	cards := findFirst(doc.main, func(n *html.Node) bool { return attribute(n, "aria-label") == "Diagnosedaten" })
	if cards == nil {
		t.Fatalf("GET /diagnostics has no region Diagnosedaten:\n%s", summarize(got.Body.String()))
	}
	shown := make(map[string]string)
	for _, card := range findAll(cards, func(n *html.Node) bool { return isElement(n, "div") }) {
		value := findFirst(card, func(n *html.Node) bool { return isElement(n, "strong") })
		if value == nil || card.FirstChild == nil {
			t.Errorf("card without value: %s", textOf(card))
			continue
		}
		shown[strings.TrimSpace(card.FirstChild.Data)] = textOf(value)
	}
	want := map[string]string{
		"Version":                                     "test",
		"Konfiguration gültig":                        "Ja",
		"Geofox-Zugangsdaten hinterlegt":              "Ja",
		"Nachtruhe aktiv":                             "Nein",
		"Zeit seit der letzten Abfrage der Abfahrten": "Unbekannt",
		"Letzter erfolgreicher Geofox-Abruf (UTC)":    "Noch kein Abruf bekannt",
		"Datenalter":                                  "Unbekannt",
		"Daten veraltet":                              "Ja",
		"Fehlgeschlagene Abrufe in Folge":             "0",
		"Letzter Abruffehler":                         "Keiner",
		"Rate-Limit aktiv":                            "Nein",
		"Verbleibende Rate-Limit-Pause":               "0 Sekunden",
	}
	// The two durations change with the clock; only their presence counts.
	for _, label := range []string{"Laufzeit des Dienstes", "Nächster Abruf / Wiederholungsversuch"} {
		if _, ok := shown[label]; !ok {
			t.Errorf("GET /diagnostics has no card %q", label)
		}
		delete(shown, label)
	}
	if diff := cmp.Diff(want, shown); diff != "" {
		t.Errorf("GET /diagnostics cards differ (-want +got):\n%s", diff)
	}

	// The page shows the same document that /api/diagnostics serves.
	document := findFirst(doc.main, func(n *html.Node) bool { return isElement(n, "pre") })
	if document == nil {
		t.Fatal("GET /diagnostics has no JSON document")
	}
	var status statusDocument
	if err := json.Unmarshal([]byte(document.FirstChild.Data), &status); err != nil {
		t.Fatalf("JSON document of the page: %v", err)
	}
	if status.SchemaVersion != board.StatusSchemaVersion || status.Status != "healthy" {
		t.Errorf("JSON document of the page = schema %d, status %q; want schema %d, healthy", status.SchemaVersion, status.Status, board.StatusSchemaVersion)
	}
	for _, word := range []string{"Anzeigedienst", "WLAN", "Lebenszeichen", "Systemzeit"} {
		if strings.Contains(got.Body.String(), word) {
			t.Errorf("GET /diagnostics mentions %q, which belongs to the removed display service", word)
		}
	}
}

func TestStatusRoutesAreLimited(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	synctest.Test(t, func(t *testing.T) {
		f := newFixtureFor(t, webauth.Settings{}, srv, srv.Client().Transport)
		targets := []string{"/api/health", "/api/diagnostics", "/diagnostics"}

		for i := range maxStatusRequestsPerSecond {
			target := targets[i%len(targets)]
			if got := f.get(target, "127.0.0.1"); got.Code != http.StatusOK {
				t.Fatalf("request %d, GET %s: status = %d, want %d", i+1, target, got.Code, http.StatusOK)
			}
		}
		for _, target := range targets {
			got := f.get(target, "127.0.0.1")
			if got.Code != http.StatusTooManyRequests {
				t.Errorf("GET %s beyond the limit: status = %d, want %d", target, got.Code, http.StatusTooManyRequests)
			}
			if got.Header().Get("Retry-After") != "1" {
				t.Errorf("GET %s beyond the limit: Retry-After = %q, want %q", target, got.Header().Get("Retry-After"), "1")
			}
			if want := `{"error":"Zu viele Statusabfragen"}`; got.Body.String() != want {
				t.Errorf("GET %s beyond the limit: body = %s, want %s", target, got.Body.String(), want)
			}
		}

		// Other routes are not affected, and a second later the status is
		// available again.
		if got := f.get("/config-backup", "127.0.0.1"); got.Code != http.StatusOK {
			t.Errorf("GET /config-backup while the status is limited: status = %d, want %d", got.Code, http.StatusOK)
		}
		time.Sleep(time.Second)
		if got := f.get("/api/health", "127.0.0.1"); got.Code != http.StatusOK {
			t.Errorf("GET /api/health a second later: status = %d, want %d", got.Code, http.StatusOK)
		}
	})
}

func TestRateWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window := newRateWindow(3)
		admitted := func(n int) int {
			count := 0
			for range n {
				if window.allow() {
					count++
				}
			}
			return count
		}

		if got := admitted(5); got != 3 {
			t.Errorf("admitted %d of 5 events at once, want 3", got)
		}
		time.Sleep(999 * time.Millisecond)
		if got := admitted(1); got != 0 {
			t.Errorf("admitted %d events just before the second ended, want 0", got)
		}
		time.Sleep(time.Millisecond)
		if got := admitted(5); got != 3 {
			t.Errorf("admitted %d of 5 events a second later, want 3", got)
		}
		// Events spread over time are admitted as soon as the oldest of the
		// last three is a second old.
		time.Sleep(600 * time.Millisecond)
		if got := admitted(1); got != 0 {
			t.Errorf("admitted %d events 600 ms after a full burst, want 0", got)
		}
		time.Sleep(400 * time.Millisecond)
		if got := admitted(2); got != 2 {
			t.Errorf("admitted %d of 2 events after the burst left the window, want 2", got)
		}
	})
}

func TestDurationLabel(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{d: 0, want: "0 Sekunden"},
		{d: 59 * time.Second, want: "59 Sekunden"},
		{d: 61 * time.Second, want: "1 Min. 1 Sek."},
		{d: time.Hour, want: "1 Std. 0 Min."},
		{d: 25*time.Hour + 30*time.Minute, want: "1 Tag 1 Std."},
		{d: 49 * time.Hour, want: "2 Tage 1 Std."},
		{d: 1500 * time.Millisecond, want: "1 Sekunden"},
	}
	for _, test := range tests {
		if got := durationLabel(test.d); got != test.want {
			t.Errorf("durationLabel(%v) = %q, want %q", test.d, got, test.want)
		}
	}
}

func TestDiagnosticsCardsNameEveryErrorKind(t *testing.T) {
	tests := []struct {
		kind string
		want string
	}{
		{kind: "none", want: "Keiner"},
		{kind: "technical", want: "Technischer Fehler"},
		{kind: "temporary", want: "Vorübergehend nicht erreichbar"},
		{kind: "rate_limit", want: "Anfragelimit erreicht"},
		{kind: "authentication", want: "Anmeldung abgelehnt"},
		{kind: "something_new", want: "something_new"},
	}
	for _, test := range tests {
		status := board.Status{
			ErrorKind:           test.kind,
			LastSuccessfulFetch: time.Date(2026, 7, 27, 10, 0, 3, 0, time.UTC),
			DataAge:             board.Age{Seconds: 75, Known: true},
			RateLimitRemaining:  90 * time.Second,
		}
		shown := make(map[string]string)
		for _, card := range diagnosticsCards(status) {
			shown[card.Label] = card.Value
		}
		want := map[string]string{
			"Letzter Abruffehler":                      test.want,
			"Letzter erfolgreicher Geofox-Abruf (UTC)": "27.07.2026, 10:00:03",
			"Datenalter":                               "1 Min. 15 Sek.",
			"Rate-Limit aktiv":                         "Ja",
			"Verbleibende Rate-Limit-Pause":            "1 Min. 30 Sek.",
		}
		for label, value := range want {
			if shown[label] != value {
				t.Errorf("diagnosticsCards(error kind %q)[%q] = %q, want %q", test.kind, label, shown[label], value)
			}
		}
	}
}

func TestAccessLog(t *testing.T) {
	f := newFixture(t, protected())
	var lines strings.Builder
	f.server.log = slog.New(slog.NewTextHandler(&lines, &slog.HandlerOptions{Level: slog.LevelDebug}))

	f.get("/settings?saved=1&secret=geheim", "127.0.0.1")
	f.get("/config/export", "127.0.0.1") // answers without an explicit status
	for _, target := range []string{"/api/health", "/api/diagnostics", "/diagnostics"} {
		f.get(target, "127.0.0.1")
	}
	request := httptest.NewRequest(http.MethodGet, healthPath, nil)
	request.RemoteAddr = "127.0.0.1:40000"
	f.server.Handler().ServeHTTP(httptest.NewRecorder(), request)

	logged := lines.String()
	if n := strings.Count(logged, "msg=request"); n != 2 {
		t.Errorf("the access log has %d records for two pages and four status requests, want 2:\n%s", n, logged)
	}
	if n := strings.Count(logged, "status=200"); n != 2 {
		t.Errorf("the access log has %d records with status 200, want 2:\n%s", n, logged)
	}
	if !strings.Contains(logged, "path=/settings") || !strings.Contains(logged, "status=200") || !strings.Contains(logged, "method=GET") {
		t.Errorf("the access log lacks method, path or status of the page request:\n%s", logged)
	}
	for _, secret := range []string{"geheim", "saved", testPassword, "Basic"} {
		if strings.Contains(logged, secret) {
			t.Errorf("the access log contains %q:\n%s", secret, logged)
		}
	}
}

func TestAccessLogIsOffAboveDebug(t *testing.T) {
	f := newFixture(t, protected())
	var lines strings.Builder
	f.server.log = slog.New(slog.NewTextHandler(&lines, &slog.HandlerOptions{Level: slog.LevelInfo}))

	f.get("/settings", "127.0.0.1")

	if lines.Len() != 0 {
		t.Errorf("a request was logged at level info:\n%s", lines.String())
	}
}
