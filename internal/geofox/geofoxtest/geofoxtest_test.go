package geofoxtest_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/tboock/hvv-anzeiger-go/internal/geofox/geofoxtest"
)

// post sends body to an endpoint of the stand-in and returns status and
// response body.
func post(t *testing.T, client *http.Client, endpoint, body string) (int, string) {
	t.Helper()
	resp, err := client.Post(geofoxtest.BaseURL+"/"+endpoint, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s = %v", endpoint, err)
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response of %s: %v", endpoint, err)
	}
	return resp.StatusCode, string(content)
}

func TestRespondReplaysItsScriptAndRepeatsTheLastAnswer(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := srv.Client()
	srv.Respond("checkName",
		geofoxtest.Response{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"3"}}},
		geofoxtest.Response{Body: `{"returnCode":"OK"}`},
	)

	type answer struct {
		Status int
		Body   string
	}
	var got []answer
	for range 3 {
		status, body := post(t, client, "checkName", `{}`)
		got = append(got, answer{Status: status, Body: body})
	}
	want := []answer{
		{Status: 429},
		{Status: 200, Body: `{"returnCode":"OK"}`},
		{Status: 200, Body: `{"returnCode":"OK"}`},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("answers (-want +got):\n%s", diff)
	}
}

func TestUnscriptedEndpointsAnswerNotFound(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	client := srv.Client()
	if status, _ := post(t, client, "departureList", `{}`); status != http.StatusNotFound {
		t.Errorf("unscripted endpoint answered %d, want 404", status)
	}

	srv.Respond("departureList", geofoxtest.Response{Body: `{}`})
	if status, _ := post(t, client, "departureList", `{}`); status != http.StatusOK {
		t.Errorf("scripted endpoint answered %d, want 200", status)
	}
	srv.Respond("departureList")
	if status, _ := post(t, client, "departureList", `{}`); status != http.StatusNotFound {
		t.Errorf("endpoint answered %d after its script was removed, want 404", status)
	}
}

func TestRequestsAreRecordedAndPassedToHandlers(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.HandleFunc("listLines", func(_ context.Context, r geofoxtest.Request) geofoxtest.Response {
		return geofoxtest.Response{
			Status: http.StatusAccepted,
			Header: http.Header{"Content-Type": {"text/plain"}, "X-Echo": {r.Header.Get("X-Test")}},
			Body:   "echo " + string(r.Body),
		}
	})
	request, err := http.NewRequest(http.MethodPost, geofoxtest.BaseURL+"/listLines", strings.NewReader("payload"))
	if err != nil {
		t.Fatalf("http.NewRequest() = %v", err)
	}
	request.Header.Set("X-Test", "value")

	resp, err := srv.Client().Do(request)
	if err != nil {
		t.Fatalf("POST listLines = %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}

	if resp.StatusCode != http.StatusAccepted || string(body) != "echo payload" {
		t.Errorf("response = %d %q, want 202 %q", resp.StatusCode, body, "echo payload")
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain" {
		t.Errorf("Content-Type = %q, want the handler's value", got)
	}
	if got := resp.Header.Get("X-Echo"); got != "value" {
		t.Errorf("X-Echo = %q, want the request header echoed", got)
	}
	requests := srv.Requests()
	if len(requests) != 1 {
		t.Fatalf("Requests() returned %d requests, want 1", len(requests))
	}
	got := requests[0]
	if got.Endpoint != "listLines" || got.Method != http.MethodPost || got.Path != "/gti/public/listLines" || string(got.Body) != "payload" {
		t.Errorf("recorded request = %+v, want the POST to listLines with its body", got)
	}
}

func TestClientReachesOnlyTheStandIn(t *testing.T) {
	srv := geofoxtest.NewServer(t)
	srv.Respond("checkName", geofoxtest.Response{Body: `{}`})
	client := srv.Client()

	// Whatever port the URL names, the connection ends at the stand-in.
	resp, err := client.Post("https://"+geofoxtest.Host+":443/gti/public/checkName", "application/json", nil)
	if err != nil {
		t.Fatalf("POST to %s = %v, want the stand-in to answer", geofoxtest.Host, err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Content-Type"); got != "application/json;charset=UTF-8" {
		t.Errorf("default Content-Type = %q, want JSON", got)
	}

	// Its certificate is good for the Geofox host only.
	if resp, err := client.Get("https://example.org/"); err == nil {
		resp.Body.Close()
		t.Error("GET https://example.org/ succeeded, want a certificate error")
	}
}

func TestBlockingHandlersEndWithTheServer(t *testing.T) {
	srv, err := geofoxtest.Start()
	if err != nil {
		t.Fatalf("geofoxtest.Start() = %v", err)
	}
	arrived := make(chan struct{})
	srv.HandleConcurrent("checkName", func(ctx context.Context, _ geofoxtest.Request) geofoxtest.Response {
		close(arrived)
		<-ctx.Done()
		return geofoxtest.Response{}
	})
	failed := make(chan error, 1)
	go func() {
		resp, err := srv.Client().Post(geofoxtest.BaseURL+"/checkName", "application/json", nil)
		if err == nil {
			resp.Body.Close()
		}
		failed <- err
	}()

	<-arrived
	srv.Close()

	if err := <-failed; err == nil {
		t.Error("request to a closed stand-in succeeded, want an error")
	}
	srv.HandleConcurrent("checkName", nil)
}
