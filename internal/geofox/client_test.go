package geofox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

func TestNewClientValidatesOptions(t *testing.T) {
	gate := newGate(t)
	complete := Credentials{User: "user", Password: "secret"}
	tests := []struct {
		name string
		opts Options
		want *failure // nil means an error that is not an *Error
	}{
		{
			name: "user is missing",
			opts: Options{BaseURL: geofoxtest.BaseURL, Credentials: Credentials{Password: "secret"}, Gate: gate},
			want: &failure{Message: "GEOFOX_USER und GEOFOX_PASSWORD müssen gesetzt sein", Kind: "credentials", HTTPStatus: 401},
		},
		{
			name: "password is missing",
			opts: Options{BaseURL: geofoxtest.BaseURL, Credentials: Credentials{User: "user"}, Gate: gate},
			want: &failure{Message: "GEOFOX_USER und GEOFOX_PASSWORD müssen gesetzt sein", Kind: "credentials", HTTPStatus: 401},
		},
		{
			name: "credentials are checked before the URL",
			opts: Options{BaseURL: "http://example.test", Gate: gate},
			want: &failure{Message: "GEOFOX_USER und GEOFOX_PASSWORD müssen gesetzt sein", Kind: "credentials", HTTPStatus: 401},
		},
		{
			name: "plain HTTP",
			opts: Options{BaseURL: "http://gti.geofox.de/gti/public", Credentials: complete, Gate: gate},
			want: &failure{Message: "Geofox-Basis-URL muss eine sichere HTTPS-URL sein", Kind: "technical"},
		},
		{
			name: "unparsable URL",
			opts: Options{BaseURL: "https://gti.geofox.de:port", Credentials: complete, Gate: gate},
			want: &failure{Message: "Geofox-Basis-URL ist ungültig", Kind: "technical"},
		},
		{
			name: "gate is missing",
			opts: Options{BaseURL: geofoxtest.BaseURL, Credentials: complete},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, err := NewClient(test.opts)
			if err == nil {
				t.Fatalf("NewClient() = %v, want an error", client)
			}
			var geofoxErr *Error
			if test.want == nil {
				if errors.As(err, &geofoxErr) {
					t.Errorf("NewClient() = %v, want a plain error about the missing gate", err)
				}
				return
			}
			if diff := cmp.Diff(test.want, failureOf(err)); diff != "" {
				t.Errorf("NewClient() error (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHTTPSBaseURL(t *testing.T) {
	var cases []struct {
		In      string `json:"in"`
		Out     string `json:"out"`
		Message string `json:"message"`
	}
	readTestdata(t, "base_urls.json", &cases)
	for _, c := range cases {
		got, err := httpsBaseURL(c.In)
		message := ""
		if f := failureOf(err); f != nil {
			message = f.Message
		}
		if got != c.Out || message != c.Message {
			t.Errorf("httpsBaseURL(%q) = %q, message %q; want %q, message %q", c.In, got, message, c.Out, c.Message)
		}
	}
}

func TestNewClientFillsDefaults(t *testing.T) {
	client, err := NewClient(Options{
		BaseURL:     geofoxtest.BaseURL + "//",
		Credentials: Credentials{User: "user", Password: "secret"},
		Gate:        newGate(t),
	})
	if err != nil {
		t.Fatalf("NewClient() = %v, want nil", err)
	}
	if client.baseURL != geofoxtest.BaseURL {
		t.Errorf("base URL = %q, want %q", client.baseURL, geofoxtest.BaseURL)
	}
	if client.version != 63 {
		t.Errorf("version = %d, want 63", client.version)
	}
	if client.timeout != 8*time.Second {
		t.Errorf("timeout = %v, want 8s", client.timeout)
	}
	if got := client.zone.String(); got != "Europe/Berlin" {
		t.Errorf("zone = %q, want Europe/Berlin", got)
	}
	if client.http.CheckRedirect == nil {
		t.Error("the default HTTP client follows redirects, want them refused")
	}
}

func TestNewClientKeepsCallersHTTPClientUnchanged(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	shared := srv.Client()
	newClient(t, srv, Options{HTTPClient: shared})
	if shared.CheckRedirect != nil {
		t.Error("NewClient changed the redirect policy of the caller's HTTP client")
	}
}

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestRequestForEveryEndpoint checks address, headers, signature and the
// exact body of the requests listed in testdata/requests.json.
//
// The host test of the ESP32 firmware reads the same table, see
// internal/firmwaretest: a change of a row is also a statement about the
// firmware's own client.
func TestRequestForEveryEndpoint(t *testing.T) {
	var cases []struct {
		Name          string            `json:"name"`
		Endpoint      string            `json:"endpoint"`
		User          string            `json:"user"`
		Password      string            `json:"password"`
		Version       int               `json:"version"`
		StationName   string            `json:"station_name"`
		City          string            `json:"city"`
		Stations      []stationJSON     `json:"stations"`
		Now           string            `json:"now"`
		MaxList       int               `json:"max_list"`
		MaxTimeOffset int               `json:"max_time_offset"`
		URL           string            `json:"url"`
		Method        string            `json:"method"`
		Body          string            `json:"body"`
		Headers       map[string]string `json:"headers"`
	}
	readTestdata(t, "requests.json", &cases)
	srv := geofoxtest.NewServer(t)
	for _, endpoint := range []string{"checkName", "listLines", "departureList"} {
		srv.Respond(endpoint, geofoxtest.Response{Body: okBody})
	}
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			client := newClient(t, srv, Options{
				Version:     c.Version,
				Credentials: Credentials{User: c.User, Password: c.Password},
			})
			var err error
			switch c.Endpoint {
			case "checkName":
				_, err = client.FindStations(ctx, c.StationName, c.City)
			case "listLines":
				_, err = client.Lines(ctx)
			case "departureList":
				_, err = client.Departures(ctx, DepartureRequest{
					Stations:             stationsOf(c.Stations),
					Now:                  mustParseTime(t, c.Now),
					MaxList:              c.MaxList,
					MaxTimeOffsetMinutes: c.MaxTimeOffset,
				})
			default:
				t.Fatalf("testdata/requests.json names the unknown endpoint %q", c.Endpoint)
			}
			if err != nil {
				t.Fatalf("%s request failed: %v", c.Endpoint, err)
			}
			requests := srv.Requests()
			got := requests[len(requests)-1]

			if got.Method != c.Method {
				t.Errorf("method = %q, want %q", got.Method, c.Method)
			}
			if gotURL := "https://" + geofoxtest.Host + got.Path; gotURL != c.URL {
				t.Errorf("URL = %q, want %q", gotURL, c.URL)
			}
			if diff := cmp.Diff(c.Body, string(got.Body)); diff != "" {
				t.Errorf("body differs (-want +got):\n%s", diff)
			}
			for name, want := range c.Headers {
				if value := got.Header.Get(name); value != want {
					t.Errorf("header %s = %q, want %q", name, value, want)
				}
			}
			mac := hmac.New(sha1.New, []byte(c.Password))
			mac.Write(got.Body)
			if want := base64.StdEncoding.EncodeToString(mac.Sum(nil)); got.Header.Get("geofox-auth-signature") != want {
				t.Errorf("signature = %q, want the HMAC-SHA1 of the sent body, %q", got.Header.Get("geofox-auth-signature"), want)
			}
			if id := got.Header.Get("X-TraceId"); !traceIDPattern.MatchString(id) {
				t.Errorf("X-TraceId = %q, want a version 4 UUID", id)
			}
			if encodings := got.Header.Get("Accept-Encoding"); !strings.Contains(encodings, "gzip") {
				t.Errorf("Accept-Encoding = %q, want gzip to be offered", encodings)
			}
		})
	}
}

// TestErrorForEveryResponse answers a station search with the responses of
// testdata/errors.json and checks the failure reported for each.
func TestErrorForEveryResponse(t *testing.T) {
	var cases []struct {
		Name      string            `json:"name"`
		Status    int               `json:"status"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
		BodyBytes int               `json:"body_bytes"`
		Want      failure           `json:"want"` // the zero value if the response is usable
	}
	readTestdata(t, "errors.json", &cases)
	srv := geofoxtest.NewServer(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			response := geofoxtest.Response{Status: c.Status, Header: make(http.Header), Body: c.Body}
			if c.BodyBytes > 0 {
				response.Body = strings.Repeat("x", c.BodyBytes)
			}
			for name, value := range c.Headers {
				response.Header.Set(name, value)
			}
			srv.Respond("checkName", response)
			client := newClient(t, srv, Options{})

			_, err := client.FindStations(context.Background(), "Test", "Hamburg")

			var want *failure
			if c.Want != (failure{}) {
				want = &c.Want
			}
			if diff := cmp.Diff(want, failureOf(err)); diff != "" {
				t.Errorf("FindStations() error differs (-want +got):\n%s", diff)
			}
		})
	}
}

func TestPauseRequestedByGeofoxIsRemembered(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{
		Status: http.StatusTooManyRequests,
		Header: http.Header{"Retry-After": {"600"}},
	})
	gatePath := filepath.Join(t.TempDir(), "gate.json")
	ctx := context.Background()

	first := newClient(t, srv, Options{Gate: NewGate(gatePath, 0)})
	_, err := first.FindStations(ctx, "Test", "Hamburg")
	want := &failure{
		Message:           "Geofox-Anfragelimit erreicht – bitte später erneut versuchen.",
		Kind:              "rate_limit",
		HTTPStatus:        429,
		RetryAfterSeconds: 600,
	}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("first request error (-want +got):\n%s", diff)
	}
	if _, retryUntil := readGateState(t, gatePath); retryUntil <= unixSeconds(time.Now()) {
		t.Errorf("stored retry_until = %f, want a time in the future", retryUntil)
	}

	// A new gate on the same file stands for a restarted process.
	second := newClient(t, srv, Options{Gate: NewGate(gatePath, 0)})
	_, err = second.FindStations(ctx, "Test", "Hamburg")
	got := failureOf(err)
	if got == nil || got.Kind != "rate_limit" || got.HTTPStatus != 429 ||
		got.Message != "Geofox-Anfragelimit aktiv – erneuter Versuch nach Wartezeit." ||
		got.RetryAfterSeconds < 599 || got.RetryAfterSeconds > 600 {
		t.Errorf("second request error = %+v, want a locally postponed request with about 600 s to wait", got)
	}
	if n := len(srv.Requests()); n != 1 {
		t.Errorf("Geofox received %d requests, want only the first", n)
	}
}

func TestPauseIsReportedEvenIfItCannotBeStored(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("os.Mkdir(%q) = %v", dir, err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	srv := geofoxtest.NewServer(t)
	srv.HandleFunc("checkName", func(context.Context, geofoxtest.Request) geofoxtest.Response {
		// The state was stored when the request started; now it cannot be.
		os.Chmod(dir, 0o500)
		return geofoxtest.Response{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"30"}}}
	})
	client := newClient(t, srv, Options{Gate: NewGate(filepath.Join(dir, "gate.json"), 0)})

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")

	var geofoxErr *Error
	if !errors.As(err, &geofoxErr) || geofoxErr.Kind != KindRateLimit || geofoxErr.RetryAfter != 30*time.Second {
		t.Fatalf("FindStations() = %v, want a rate limit error with 30s to wait", err)
	}
	if errors.Unwrap(err) == nil || !strings.Contains(err.Error(), "remember the pause") {
		t.Errorf("FindStations() = %v, want it to mention that the pause could not be stored", err)
	}
}

func TestUnusableGateBlocksTheRequest(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{Body: okBody})
	client := newClient(t, srv, Options{Gate: NewGate(t.TempDir(), 0)})

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")

	want := &failure{Message: "Geofox-Anfrage derzeit nicht möglich.", Kind: "temporary"}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("Geofox received %d requests, want none without a working gate", n)
	}
}

func TestRequestsOfAllClientsAreSentOneAtATime(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	srv.HandleConcurrent("checkName", func(ctx context.Context, _ geofoxtest.Request) geofoxtest.Response {
		arrived <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return geofoxtest.Response{Body: okBody}
	})
	gate := newGate(t)
	results := make(chan error, 2)
	for range 2 {
		client := newClient(t, srv, Options{Gate: gate})
		go func() {
			_, err := client.FindStations(context.Background(), "Test", "Hamburg")
			results <- err
		}()
	}

	<-arrived
	select {
	case <-arrived:
		t.Error("the second request reached Geofox while the first was still in flight")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Errorf("FindStations() = %v, want nil", err)
		}
	}
	if n := len(srv.Requests()); n != 2 {
		t.Errorf("Geofox received %d requests, want 2", n)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{
		Status: http.StatusFound,
		Header: http.Header{"Location": {geofoxtest.BaseURL + "/listLines"}},
	})
	srv.Respond("listLines", geofoxtest.Response{Body: okBody})
	client := newClient(t, srv, Options{})

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")

	want := &failure{Message: "Geofox antwortet mit HTTP 302", Kind: "technical", HTTPStatus: 302}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
	if n := len(srv.Requests()); n != 1 {
		t.Errorf("Geofox received %d requests, want the redirect not to be followed", n)
	}
}

func TestUnreachableServiceIsATemporaryFailure(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := newClient(t, srv, Options{})
	srv.Close()

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")

	want := &failure{Message: "Geofox ist aktuell nicht erreichbar.", Kind: "temporary"}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
	if errors.Unwrap(err) == nil {
		t.Errorf("FindStations() = %v, want it to wrap the transport error", err)
	}
}

func TestStalledResponseTimesOut(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.HandleConcurrent("checkName", func(ctx context.Context, _ geofoxtest.Request) geofoxtest.Response {
		<-ctx.Done()
		return geofoxtest.Response{}
	})
	client := newClient(t, srv, Options{Timeout: 50 * time.Millisecond})

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")

	want := &failure{Message: "Geofox ist aktuell nicht erreichbar.", Kind: "temporary"}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
	if !errors.Is(err, errIdle) {
		t.Errorf("FindStations() = %v, want it to name the idle timeout", err)
	}
}

func TestCanceledContextStopsARequest(t *testing.T) {
	t.Run("before it is sent", func(t *testing.T) {
		srv := geofoxtest.NewServer(t)
		srv.Respond("checkName", geofoxtest.Response{Body: okBody})
		client := newClient(t, srv, Options{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := client.FindStations(ctx, "Test", "Hamburg")

		if !errors.Is(err, context.Canceled) {
			t.Errorf("FindStations() = %v, want it to wrap context.Canceled", err)
		}
		if got := failureOf(err); got.Kind != "temporary" {
			t.Errorf("FindStations() kind = %q, want temporary", got.Kind)
		}
		if n := len(srv.Requests()); n != 0 {
			t.Errorf("Geofox received %d requests, want none", n)
		}
	})
	t.Run("while Geofox is answering", func(t *testing.T) {
		srv := geofoxtest.NewServer(t)
		ctx, cancel := context.WithCancel(context.Background())
		srv.HandleConcurrent("checkName", func(requestCtx context.Context, _ geofoxtest.Request) geofoxtest.Response {
			cancel()
			<-requestCtx.Done()
			return geofoxtest.Response{}
		})
		client := newClient(t, srv, Options{})

		_, err := client.FindStations(ctx, "Test", "Hamburg")

		if !errors.Is(err, context.Canceled) {
			t.Errorf("FindStations() = %v, want it to wrap context.Canceled", err)
		}
		if errors.Is(err, errIdle) {
			t.Errorf("FindStations() = %v, want the cancellation, not a timeout", err)
		}
	})
}

func gzipped(t *testing.T, content string) string {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatalf("compress test body: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("compress test body: %v", err)
	}
	return buf.String()
}

func TestCompressedResponsesAreBoundedAfterDecompression(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := newClient(t, srv, Options{})
	header := http.Header{"Content-Encoding": {"gzip"}}

	srv.Respond("checkName", geofoxtest.Response{
		Header: header,
		Body:   gzipped(t, `{"returnCode":"OK","results":[{"type":"STATION","id":"Master:1","name":"Markt"}]}`),
	})
	stations, err := client.FindStations(context.Background(), "Markt", "Hamburg")
	if err != nil || len(stations) != 1 {
		t.Errorf("FindStations() = %v, %v; want one station from the compressed response", stations, err)
	}

	bomb := gzipped(t, `{"returnCode":"OK","padding":"`+strings.Repeat("x", maxResponseBytes)+`"}`)
	if len(bomb) > maxResponseBytes/10 {
		t.Fatalf("test body compresses to %d bytes, want far less than the limit", len(bomb))
	}
	srv.Respond("checkName", geofoxtest.Response{Header: header, Body: bomb})
	_, err = client.FindStations(context.Background(), "Markt", "Hamburg")
	want := &failure{Message: "Geofox liefert eine zu große Antwort", Kind: "technical"}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error for an oversized compressed response (-want +got):\n%s", diff)
	}
}

func TestResponsesMustBeUTF8(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := newClient(t, srv, Options{})
	want := &failure{Message: "Geofox liefert eine ungültige Antwort", Kind: "technical"}
	for _, body := range []string{
		"{\"returnCode\":\"OK\",\"results\":[],\"note\":\"\xff\"}",
		"{\"returnCode\":\"OK\",\"results\":[],\"note\":\"cut off \xe2\x82",
	} {
		srv.Respond("checkName", geofoxtest.Response{Body: body})
		_, err := client.FindStations(context.Background(), "Test", "Hamburg")
		if diff := cmp.Diff(want, failureOf(err)); diff != "" {
			t.Errorf("FindStations() error for body %q (-want +got):\n%s", body, diff)
		}
		srv.Respond("listLines", geofoxtest.Response{Body: body})
		_, err = client.Lines(context.Background())
		if diff := cmp.Diff(want, failureOf(err)); diff != "" {
			t.Errorf("Lines() error for body %q (-want +got):\n%s", body, diff)
		}
	}
}

func TestResponseBodyChecksUTF8AcrossReads(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr error
	}{
		{name: "characters split by every read", content: "häßlich € 🚍 日本"},
		{name: "empty"},
		{name: "invalid byte", content: "ab\xffcd", wantErr: errInvalidUTF8},
		{name: "stray continuation bytes", content: "ab\x80\x80\x80", wantErr: errInvalidUTF8},
		{name: "character cut off at the end", content: "ab\xf0\x9f\x9a", wantErr: errInvalidUTF8},
		{name: "overlong encoding", content: "\xc0\xaf", wantErr: errInvalidUTF8},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			idle := time.NewTimer(time.Hour)
			defer idle.Stop()
			body := &responseBody{
				source:    iotest.OneByteReader(strings.NewReader(test.content)),
				remaining: 1 << 10,
				idle:      idle,
				timeout:   time.Hour,
			}
			got, err := io.ReadAll(body)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("io.ReadAll() error = %v, want %v", err, test.wantErr)
			}
			if test.wantErr == nil && string(got) != test.content {
				t.Errorf("io.ReadAll() = %q, want %q", got, test.content)
			}
			if _, again := body.Read(make([]byte, 1)); test.wantErr != nil && !errors.Is(again, test.wantErr) {
				t.Errorf("Read() after a failure = %v, want the failure to stick", again)
			}
		})
	}
}

func TestResponseBodyReportsTransportFailures(t *testing.T) {
	idle := time.NewTimer(time.Hour)
	defer idle.Stop()
	broken := errors.New("connection reset")
	body := &responseBody{
		source:    io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(broken)),
		remaining: 1 << 10,
		idle:      idle,
		timeout:   time.Hour,
	}
	if _, err := io.ReadAll(body); !errors.Is(err, broken) {
		t.Errorf("io.ReadAll() = %v, want %v", err, broken)
	}
	if !errors.Is(body.err, broken) {
		t.Errorf("body.err = %v, want the transport failure recorded", body.err)
	}
}

func TestConnectionLostWhileReadingIsATemporaryFailure(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	// The stand-in promises more bytes than it sends and drops the connection.
	truncated := geofoxtest.Response{Header: http.Header{"Content-Length": {"4096"}}, Body: `{"returnCode":"OK","lines":[`}
	srv.Respond("checkName", truncated)
	srv.Respond("listLines", truncated)
	client := newClient(t, srv, Options{})
	want := &failure{Message: "Geofox ist aktuell nicht erreichbar.", Kind: "temporary"}

	_, err := client.FindStations(context.Background(), "Test", "Hamburg")
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
	_, err = client.Lines(context.Background())
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("Lines() error (-want +got):\n%s", diff)
	}
}

func TestSuccessWithoutContentIsInvalid(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{Status: http.StatusNoContent})
	_, err := newClient(t, srv, Options{}).FindStations(context.Background(), "Test", "Hamburg")
	want := &failure{Message: "Geofox liefert eine ungültige Antwort", Kind: "technical"}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
}

func TestErrorsCarryTheTraceIDOfTheirRequest(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := newClient(t, srv, Options{})
	responses := []geofoxtest.Response{
		{Status: http.StatusInternalServerError},
		{Status: http.StatusBadRequest, Body: `{"returnCode":"START_NOT_FOUND"}`},
		{Body: `{"returnCode":"ERROR_COMM"}`},
		{Body: `not json`},
		{Body: `[]`},
	}
	seen := make(map[string]bool)
	for i, response := range responses {
		srv.Respond("checkName", response)
		_, err := client.FindStations(context.Background(), "Test", "Hamburg")
		var geofoxErr *Error
		if !errors.As(err, &geofoxErr) {
			t.Fatalf("FindStations() = %v, want an *Error", err)
		}
		sent := srv.Requests()[i].Header.Get("X-TraceId")
		if geofoxErr.TraceID != sent {
			t.Errorf("response %+v: TraceID = %q, want the sent X-TraceId %q", response, geofoxErr.TraceID, sent)
		}
		if seen[sent] {
			t.Errorf("trace ID %q was used for more than one request", sent)
		}
		seen[sent] = true
	}
}

func TestLinesAcceptsALargeButBoundedResponse(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := newClient(t, srv, Options{})
	line := `{"id":"line:5","name":"5","sublines":[]}`
	tooLarge := &failure{Message: "Geofox liefert eine zu große Antwort", Kind: "technical"}
	tests := []struct {
		name string
		body string
		want *failure
	}{
		{
			name: "larger than an ordinary response",
			body: `{"returnCode":"OK","lines":[` + line + `],"padding":"` + strings.Repeat("x", maxResponseBytes) + `"}`,
		},
		{
			name: "garbage beyond the limit",
			body: strings.Repeat("x", maxCatalogResponseBytes+1),
			want: tooLarge,
		},
		{
			name: "valid document with padding beyond the limit",
			body: `{"returnCode":"OK","lines":[` + line + `]}` + strings.Repeat(" ", maxCatalogResponseBytes),
			want: tooLarge,
		},
		{
			name: "valid document exactly at the limit",
			body: `{"returnCode":"OK","lines":[` + line + `]}` + strings.Repeat(" ", maxCatalogResponseBytes-len(`{"returnCode":"OK","lines":[`+line+`]}`)),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			srv.Respond("listLines", geofoxtest.Response{Body: test.body})
			catalog, err := client.Lines(context.Background())
			if diff := cmp.Diff(test.want, failureOf(err)); diff != "" {
				t.Fatalf("Lines() error (-want +got):\n%s", diff)
			}
			if test.want == nil && catalog.Len() != 1 {
				t.Errorf("Lines() returned %d lines, want 1", catalog.Len())
			}
		})
	}
}

func TestRejectionBodyIsBounded(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{
		Status: http.StatusBadRequest,
		Body:   `{"returnCode":"START_NOT_FOUND","padding":"` + strings.Repeat("x", maxResponseBytes) + `"}`,
	})
	_, err := newClient(t, srv, Options{}).FindStations(context.Background(), "Test", "Hamburg")
	want := &failure{Message: "Geofox antwortet mit HTTP 400", Kind: "technical", HTTPStatus: 400}
	if diff := cmp.Diff(want, failureOf(err)); diff != "" {
		t.Errorf("FindStations() error (-want +got):\n%s", diff)
	}
}
