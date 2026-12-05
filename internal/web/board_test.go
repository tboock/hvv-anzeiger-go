package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// oneDeparture is a Geofox answer with a bus that matches the second route
// of the first station of the test configuration and leaves in five minutes.
const oneDeparture = `{"returnCode":"OK","departures":[{
	"line":{"name":"184","id":"line:184","direction":"S Halstenbek","type":{"simpleType":"BUS"}},
	"timeOffset":5,"delay":120,"station":{"id":"Master:82039"}}]}`

// get sends a GET from the given client host with the web password.
func (f *fixture) get(target, host string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.RemoteAddr = host + ":40000"
	request.Header.Set("Authorization", basic(testPassword))
	if strings.HasPrefix(target, deviceFeedPath) {
		request.Header.Set("Authorization", "Bearer "+testDeviceToken)
	}
	recorder := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestBoardRoutesShowDeparturesFromGeofox(t *testing.T) {
	f := newFixture(t, protected())
	f.geofox.Respond("departureList", geofoxtest.Response{Body: oneDeparture})

	api := f.get("/api/display", "127.0.0.1")
	if api.Code != http.StatusOK {
		t.Fatalf("GET /api/display status = %d, want %d", api.Code, http.StatusOK)
	}
	var doc struct {
		Departures []struct {
			Line         string `json:"line"`
			Product      string `json:"product"`
			Destination  string `json:"destination"`
			Station      string `json:"station"`
			DisplayTime  string `json:"display_time"`
			DelaySeconds int    `json:"delay_seconds"`
		} `json:"departures"`
		Error     *string `json:"error"`
		Stale     bool    `json:"stale"`
		State     string  `json:"state"`
		BoardHTML string  `json:"board_html"`
	}
	if err := json.Unmarshal(api.Body.Bytes(), &doc); err != nil {
		t.Fatalf("GET /api/display body: %v", err)
	}
	if doc.Error != nil || doc.Stale || doc.State != "Daten aktuell." {
		t.Errorf("GET /api/display = error %v, stale %t, state %q; want fresh data", doc.Error, doc.Stale, doc.State)
	}
	if len(doc.Departures) != 1 {
		t.Fatalf("GET /api/display has %d departures, want 1", len(doc.Departures))
	}
	got := doc.Departures[0]
	if got.Line != "184" || got.Product != "BUS" || got.Destination != "S Halstenbek" || got.Station != "W" || got.DelaySeconds != 120 {
		t.Errorf("GET /api/display departure = %+v, want line 184 to S Halstenbek at station W with 120 s delay", got)
	}
	rendered, err := parseDocument("<html><body><main>" + doc.BoardHTML + "</main></body></html>")
	if err != nil {
		t.Fatalf("GET /api/display board_html: %v", err)
	}
	if !strings.Contains(doc.BoardHTML, `line-badge-bus`) || !strings.Contains(textOf(rendered.main), "Verspätung: +2 min") {
		t.Errorf("GET /api/display board_html lacks the bus badge or the delay:\n%s", doc.BoardHTML)
	}

	for _, target := range []string{"/", "/display"} {
		page := f.get(target, "127.0.0.1")
		if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "S Halstenbek") {
			t.Errorf("GET %s = %d, want %d and the destination on the page", target, page.Code, http.StatusOK)
		}
	}
	if n := f.requests("departureList"); n != 1 {
		t.Errorf("Geofox received %d departure requests for four consumers, want 1", n)
	}
}

func TestBoardRoutesReportGeofoxFailure(t *testing.T) {
	f := newFixture(t, protected())
	f.geofox.Respond("departureList", geofoxtest.Response{Status: http.StatusUnauthorized})

	api := f.get("/api/departures", "127.0.0.1")
	if api.Code != http.StatusOK {
		t.Errorf("GET /api/departures status = %d, want %d even when Geofox fails", api.Code, http.StatusOK)
	}
	var doc struct {
		Error *string `json:"error"`
		Stale bool    `json:"stale"`
	}
	if err := json.Unmarshal(api.Body.Bytes(), &doc); err != nil {
		t.Fatalf("GET /api/departures body: %v", err)
	}
	if doc.Error == nil || *doc.Error != "Geofox-Anmeldung fehlgeschlagen." || !doc.Stale {
		t.Errorf("GET /api/departures = error %v, stale %t; want the refused login and stale data", doc.Error, doc.Stale)
	}
	if strings.Contains(api.Body.String(), "board_html") {
		t.Error("GET /api/departures carries board_html, which belongs to /api/display only")
	}
	if notice := noticeOf(f.get("/", "127.0.0.1").Body.String()); notice != "Geofox-Anmeldung fehlgeschlagen." {
		t.Errorf("dashboard notice = %q, want the refused login", notice)
	}
}

// nightConfig returns the test configuration with a night window that is
// active now.
func nightConfig(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(testConfig)
	if err != nil {
		t.Fatalf("read the test configuration: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("test configuration: %v", err)
	}
	location, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("time.LoadLocation() = %v", err)
	}
	now := time.Now().In(location)
	cfg["night_shutdown"] = map[string]any{
		"enabled": true,
		"start":   now.Add(-2 * time.Hour).Format("15:04"),
		"end":     now.Add(2 * time.Hour).Format("15:04"),
	}
	data, err = json.Marshal(cfg)
	if err != nil {
		t.Fatalf("encode the night configuration: %v", err)
	}
	return data
}

func TestNightShutdownKeepsFeedsFromGeofox(t *testing.T) {
	f := newFixture(t, protected())
	f.write(t, "config.json", nightConfig(t))
	f.geofox.Respond("departureList", geofoxtest.Response{Body: oneDeparture})

	for _, target := range []string{"/api/smart-home", deviceFeedPath} {
		got := f.get(target, "127.0.0.1")
		var doc struct {
			State      string            `json:"state"`
			Departures []json.RawMessage `json:"departures"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &doc); err != nil {
			t.Fatalf("GET %s body: %v", target, err)
		}
		if got.Code != http.StatusOK || doc.State != "night" || len(doc.Departures) != 0 {
			t.Errorf("GET %s at night = %d with state %q and %d departures, want %d, night and none",
				target, got.Code, doc.State, len(doc.Departures), http.StatusOK)
		}
	}
	if n := len(f.geofox.Requests()); n != 0 {
		t.Errorf("the feeds caused %d Geofox requests at night, want none", n)
	}

	// People looking at the web pages still get departures at night.
	if got := f.get("/api/display", "127.0.0.1"); !strings.Contains(got.Body.String(), "S Halstenbek") {
		t.Errorf("GET /api/display at night lacks the departure:\n%s", summarize(got.Body.String()))
	}
	if n := f.requests("departureList"); n != 1 {
		t.Errorf("GET /api/display at night caused %d departure requests, want 1", n)
	}
}

func TestConcurrentConsumersShareOneFetch(t *testing.T) {
	f := newFixture(t, protected())
	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	f.geofox.HandleConcurrent("departureList", func(ctx context.Context, _ geofoxtest.Request) geofoxtest.Response {
		select {
		case arrived <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return geofoxtest.Response{Body: oneDeparture}
	})

	const consumers = 24
	codes := make([]int, consumers)
	var done sync.WaitGroup
	for i := range consumers {
		done.Go(func() {
			target := "/api/display"
			if i%2 == 1 {
				target = "/api/smart-home"
			}
			// Every consumer is another client, so the limit per client
			// does not interfere.
			codes[i] = f.get(target, "192.0.2."+strconv.Itoa(i+1)).Code
		})
	}
	// Let the first request reach Geofox, give the others time to queue up
	// behind it, then let Geofox answer.
	<-arrived
	time.Sleep(200 * time.Millisecond)
	close(release)
	done.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Errorf("consumer %d got status %d, want %d", i, code, http.StatusOK)
		}
	}
	if n := f.requests("departureList"); n != 1 {
		t.Errorf("%d concurrent consumers caused %d departure requests, want 1", consumers, n)
	}
}

func TestSnapshotWithoutConfiguration(t *testing.T) {
	f := newFixture(t, protected())
	f.write(t, "config.json", []byte("{damaged\n"))

	got := f.get("/api/smart-home", "127.0.0.1")
	var doc struct {
		State string `json:"state"`
		Stale bool   `json:"stale"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &doc); err != nil {
		t.Fatalf("GET /api/smart-home body: %v", err)
	}
	if got.Code != http.StatusOK || doc.State != "unavailable" || !doc.Stale {
		t.Errorf("GET /api/smart-home without configuration = %d, state %q, stale %t; want %d, unavailable, stale",
			got.Code, doc.State, doc.Stale, http.StatusOK)
	}
	if n := len(f.geofox.Requests()); n != 0 {
		t.Errorf("a snapshot without configuration caused %d Geofox requests, want none", n)
	}
}

func TestDeviceFeedIsTheDisplayPayload(t *testing.T) {
	f := newFixture(t, protected())
	f.geofox.Respond("departureList", geofoxtest.Response{Body: oneDeparture})

	var snapshot struct {
		DisplayPayload string `json:"display_payload"`
	}
	if err := json.Unmarshal(f.get("/api/smart-home", "127.0.0.1").Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("GET /api/smart-home body: %v", err)
	}
	feed := f.get(deviceFeedPath, "127.0.0.1")

	// Both were built within the same second from the same fetch, apart
	// from the time of generation.
	var want, got map[string]any
	if err := json.Unmarshal([]byte(snapshot.DisplayPayload), &want); err != nil {
		t.Fatalf("display_payload: %v", err)
	}
	if err := json.Unmarshal(feed.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET %s body: %v", deviceFeedPath, err)
	}
	delete(want, "generated_at")
	delete(got, "generated_at")
	delete(want, "valid_for_seconds")
	delete(got, "valid_for_seconds")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("GET %s differs from display_payload of /api/smart-home (-want +got):\n%s", deviceFeedPath, diff)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, feed.Body.Bytes()); err != nil || compact.String() != feed.Body.String() {
		t.Errorf("GET %s is not a compact JSON document (json.Compact error: %v):\n%s", deviceFeedPath, err, feed.Body.String())
	}
	if length := feed.Header().Get("Content-Length"); length != strconv.Itoa(feed.Body.Len()) {
		t.Errorf("GET %s Content-Length = %q, want %d", deviceFeedPath, length, feed.Body.Len())
	}
}

func TestRowViews(t *testing.T) {
	departure := time.Date(2026, 7, 27, 12, 4, 0, 0, time.FixedZone("", 2*3600))
	base := board.Row{
		Line: "U3", Product: "UBAHN", Destination: "Barmbek", Station: "W",
		Time: "12:04", DepartureTime: departure, DisplayTime: "4 min", Minutes: 4, TimeMode: "countdown",
	}
	with := func(change func(*board.Row)) board.Row {
		row := base
		change(&row)
		return row
	}
	want := rowView{
		Style: "u3", Line: "U3", Station: "W", Destination: "Barmbek",
		Time: "4 min", DateTime: "2026-07-27T12:04:00+02:00", Countdown: "in 4 min",
	}
	expect := func(change func(*rowView)) rowView {
		view := want
		change(&view)
		return view
	}

	tests := []struct {
		name     string
		row      board.Row
		absolute bool
		want     rowView
	}{
		{name: "countdown", row: base, want: want},
		{
			name:     "absolute time shows the clock and no countdown",
			row:      base,
			absolute: true,
			want:     expect(func(v *rowView) { v.Time, v.Countdown = "12:04", "" }),
		},
		{
			name: "departure time mode has no countdown",
			row:  with(func(r *board.Row) { r.TimeMode, r.DisplayTime = "departure_time", "12:04" }),
			want: expect(func(v *rowView) { v.Time, v.Countdown = "12:04", "" }),
		},
		{
			name: "leaving now has no countdown",
			row:  with(func(r *board.Row) { r.Minutes, r.DisplayTime = 0, "sofort" }),
			want: expect(func(v *rowView) { v.Time, v.Countdown = "sofort", "" }),
		},
		{
			name: "short delay counts as one minute",
			row:  with(func(r *board.Row) { r.DelaySeconds = 20 }),
			want: expect(func(v *rowView) { v.Delay = "Verspätung: +1 min" }),
		},
		{
			name: "delay is rounded up",
			row:  with(func(r *board.Row) { r.DelaySeconds = 121 }),
			want: expect(func(v *rowView) { v.Delay = "Verspätung: +3 min" }),
		},
		{
			name: "running early is no delay",
			row:  with(func(r *board.Row) { r.DelaySeconds = -60 }),
			want: want,
		},
		{
			name: "cancelled",
			row:  with(func(r *board.Row) { r.Cancelled, r.DisplayTime = true, "AUS" }),
			want: expect(func(v *rowView) { v.Cancelled, v.Time = true, "AUS" }),
		},
		{
			name: "unknown line gets the neutral badge",
			row:  with(func(r *board.Row) { r.Line, r.Product = "Sonderzug", "" }),
			want: expect(func(v *rowView) { v.Line, v.Style = "Sonderzug", "neutral" }),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := rowViews([]board.Row{test.row}, test.absolute)
			if diff := cmp.Diff([]rowView{test.want}, got); diff != "" {
				t.Errorf("rowViews(absolute=%t) differs (-want +got):\n%s", test.absolute, diff)
			}
		})
	}
}

func TestBoardHTML(t *testing.T) {
	f := newFixture(t, protected())
	departure := time.Date(2026, 7, 27, 12, 4, 0, 0, time.UTC)
	rows := []board.Row{{Line: "<U3>", Destination: "A & B", Time: "12:04", DepartureTime: departure, DisplayTime: "4 min"}}

	tests := []struct {
		name string
		view board.View
		want string // text of the rendered list
	}{
		{name: "rows", view: board.View{Rows: rows}, want: "Linie <U3>A & B12:04"},
		{name: "no rows", view: board.View{}, want: "Keine passende Abfahrt verfügbar."},
		{name: "expired", view: board.View{Rows: rows, Expired: true}, want: "Letzter Stand zu alt; Abfahrten ausgeblendet."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rendered, err := f.server.boardHTML(test.view)
			if err != nil {
				t.Fatalf("boardHTML() = %v", err)
			}
			doc, err := parseDocument("<html><body><main>" + rendered + "</main></body></html>")
			if err != nil {
				t.Fatalf("rendered board: %v", err)
			}
			if got := textOf(doc.main); got != test.want {
				t.Errorf("boardHTML() shows %q, want %q; rendered: %s", got, test.want, rendered)
			}
		})
	}
}

func TestGeofoxStatus(t *testing.T) {
	tests := []struct {
		name string
		err  geofox.Error
		want int
	}{
		{name: "rate limit", err: geofox.Error{Kind: geofox.KindRateLimit, HTTPStatus: 429}, want: http.StatusTooManyRequests},
		{name: "refused credentials", err: geofox.Error{Kind: geofox.KindCredentials, HTTPStatus: 401}, want: http.StatusBadGateway},
		{name: "forbidden", err: geofox.Error{Kind: geofox.KindCredentials, HTTPStatus: 403}, want: http.StatusBadGateway},
		{name: "unreachable", err: geofox.Error{Kind: geofox.KindTemporary}, want: http.StatusServiceUnavailable},
		{name: "server error", err: geofox.Error{HTTPStatus: 500}, want: http.StatusServiceUnavailable},
		{name: "maintenance", err: geofox.Error{HTTPStatus: 503}, want: http.StatusServiceUnavailable},
		{name: "rejected request", err: geofox.Error{Kind: geofox.KindValidation, HTTPStatus: 400}, want: http.StatusBadRequest},
		{name: "unexpected answer", err: geofox.Error{Kind: geofox.KindTechnical, HTTPStatus: 404}, want: http.StatusBadRequest},
	}
	for _, test := range tests {
		if got := geofoxStatus(&test.err); got != test.want {
			t.Errorf("geofoxStatus(%s) = %d, want %d", test.name, got, test.want)
		}
	}
}

func TestSetRetryAfter(t *testing.T) {
	tests := []struct {
		wait time.Duration
		want string
	}{
		{wait: 0, want: ""},
		{wait: -time.Second, want: ""},
		{wait: time.Millisecond, want: "1"},
		{wait: 30 * time.Second, want: "30"},
		{wait: 30*time.Second + time.Millisecond, want: "31"},
	}
	for _, test := range tests {
		recorder := httptest.NewRecorder()
		setRetryAfter(recorder, test.wait)
		if got := recorder.Header().Get("Retry-After"); got != test.want {
			t.Errorf("setRetryAfter(%v) sets Retry-After = %q, want %q", test.wait, got, test.want)
		}
	}
}

func TestFirstValue(t *testing.T) {
	query := url.Values{"q": {"", "ab", "cd"}, "city": {""}}
	tests := []struct {
		name string
		want string
	}{
		{name: "q", want: "ab"},
		{name: "city", want: ""},
		{name: "missing", want: ""},
	}
	for _, test := range tests {
		if got := firstValue(query, test.name); got != test.want {
			t.Errorf("firstValue(%q) = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestLookupWithoutConfiguration(t *testing.T) {
	f := newFixture(t, webauth.Settings{})
	if err := removeFile(f.path("config.json")); err != nil {
		t.Fatalf("remove the configuration: %v", err)
	}

	got := f.get("/api/stations?q=Weis", "127.0.0.1")

	if got.Code != http.StatusBadRequest {
		t.Errorf("GET /api/stations status = %d, want %d", got.Code, http.StatusBadRequest)
	}
	want := `{"stations":[],"error":"` + msgConfigMissing + `"}`
	if got.Body.String() != want {
		t.Errorf("GET /api/stations body = %s, want %s", got.Body.String(), want)
	}
	if strings.Contains(got.Body.String(), f.dir) {
		t.Error("the answer reveals the state directory")
	}
}
