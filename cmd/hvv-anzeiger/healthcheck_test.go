package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// healthz answers like the web service: 204 for /_healthz, 404 otherwise.
func healthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/_healthz" {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// newTLSServer starts a TLS server that keeps the handshakes its clients
// abort, which several tests provoke, out of the test log.
func newTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// portOf returns the port a test server listens on. The servers of httptest
// listen on 127.0.0.1, the only address healthcheck asks.
func portOf(srv *httptest.Server) string {
	address, err := url.Parse(srv.URL)
	if err != nil {
		return ""
	}
	return address.Port()
}

// certificateFile writes blocks as a PEM file and returns its path.
func certificateFile(t *testing.T, blocks ...*pem.Block) string {
	t.Helper()
	var content []byte
	for _, block := range blocks {
		content = append(content, pem.EncodeToMemory(block)...)
	}
	path := filepath.Join(t.TempDir(), "tls.crt")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}
	return path
}

// otherCertificate returns a certificate that no test server presents.
func otherCertificate(t *testing.T) *pem.Block {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey() = %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "another service"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("x509.CreateCertificate() = %v", err)
	}
	return &pem.Block{Type: "CERTIFICATE", Bytes: der}
}

func TestHealthcheckOverHTTP(t *testing.T) {
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantStderr string
	}{
		{name: "healthy", handler: healthz},
		{
			name: "authentication demanded",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
			wantStatus: 1,
			wantStderr: "Healthcheck fehlgeschlagen: /_healthz antwortet mit Status 401 statt 204\n",
		},
		{
			name: "success with content",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte("ok"))
			},
			wantStatus: 1,
			wantStderr: "Healthcheck fehlgeschlagen: /_healthz antwortet mit Status 200 statt 204\n",
		},
		{
			name: "redirect to a healthy address",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/_healthz" {
					http.Redirect(w, r, "/elsewhere", http.StatusFound)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			},
			wantStatus: 1,
			wantStderr: "Healthcheck fehlgeschlagen: /_healthz antwortet mit Status 302 statt 204\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(test.handler)
			t.Cleanup(srv.Close)

			got := invoke(nil, "healthcheck", "--port", portOf(srv))

			want := result{Status: test.wantStatus, Stderr: test.wantStderr}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("healthcheck (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHealthcheckOverTLS(t *testing.T) {
	srv := newTLSServer(t, http.HandlerFunc(healthz))
	presented := &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}
	plain := httptest.NewServer(http.HandlerFunc(healthz))
	t.Cleanup(plain.Close)
	missing := filepath.Join(t.TempDir(), "missing.crt")

	tests := []struct {
		name       string
		port       string
		certFile   string
		wantStatus int
		wantStderr string // a part of the message
	}{
		{name: "configured certificate", port: portOf(srv), certFile: certificateFile(t, presented)},
		{
			name: "configured certificate behind other blocks and before its chain",
			port: portOf(srv),
			certFile: certificateFile(t,
				&pem.Block{Type: "EC PARAMETERS", Bytes: []byte{1, 2, 3}},
				presented,
				otherCertificate(t)),
		},
		{
			name:       "another certificate",
			port:       portOf(srv),
			certFile:   certificateFile(t, otherCertificate(t)),
			wantStatus: 1,
			wantStderr: "der Dienst zeigt ein anderes Zertifikat als das konfigurierte",
		},
		{
			name:       "chain in the wrong order",
			port:       portOf(srv),
			certFile:   certificateFile(t, otherCertificate(t), presented),
			wantStatus: 1,
			wantStderr: "der Dienst zeigt ein anderes Zertifikat als das konfigurierte",
		},
		{
			name:       "file without certificate",
			port:       portOf(srv),
			certFile:   certificateFile(t, &pem.Block{Type: "PRIVATE KEY", Bytes: []byte{1}}),
			wantStatus: 1,
			wantStderr: "enthält kein Zertifikat",
		},
		{
			name:       "missing file",
			port:       portOf(srv),
			certFile:   missing,
			wantStatus: 1,
			wantStderr: "Healthcheck fehlgeschlagen: open " + missing,
		},
		{
			name:       "service without TLS",
			port:       portOf(plain),
			certFile:   certificateFile(t, presented),
			wantStatus: 1,
			wantStderr: "Healthcheck fehlgeschlagen: ",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(nil, "healthcheck", "--port", test.port, "--tls_certfile", test.certFile)

			if got.Status != test.wantStatus {
				t.Errorf("status = %d, want %d", got.Status, test.wantStatus)
			}
			if !strings.Contains(got.Stderr, test.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", got.Stderr, test.wantStderr)
			}
			if test.wantStatus == 0 && got.Stderr != "" {
				t.Errorf("stderr = %q, want nothing on success", got.Stderr)
			}
			if strings.Count(got.Stderr, "\n") > 1 {
				t.Errorf("stderr has more than one line: %q", got.Stderr)
			}
			if got.Stdout != "" {
				t.Errorf("stdout = %q, want nothing", got.Stdout)
			}
		})
	}
}

func TestHealthcheckWithoutTLSFailsAgainstTLSService(t *testing.T) {
	srv := newTLSServer(t, http.HandlerFunc(healthz))

	got := invoke(nil, "healthcheck", "--port", portOf(srv))

	if got.Status != 1 {
		t.Errorf("healthcheck over HTTP against a TLS service: status %d, want 1 (stderr %q)", got.Status, got.Stderr)
	}
}

func TestHealthcheckTakesDefaultsFromEnvironment(t *testing.T) {
	srv := newTLSServer(t, http.HandlerFunc(healthz))
	vars := map[string]string{
		"HVV_WEB_PORT":         portOf(srv),
		"HVV_WEB_TLS_CERTFILE": certificateFile(t, &pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}),
	}

	got := invoke(vars, "healthcheck")

	if diff := cmp.Diff(result{}, got); diff != "" {
		t.Errorf("healthcheck with HVV_WEB_PORT and HVV_WEB_TLS_CERTFILE (-want +got):\n%s", diff)
	}
}

func TestHealthcheckRejectsBadSettings(t *testing.T) {
	tests := []struct {
		name       string
		vars       map[string]string
		args       []string
		wantStderr string
	}{
		{
			name:       "port is not a number",
			vars:       map[string]string{"HVV_WEB_PORT": "http"},
			wantStderr: "Healthcheck fehlgeschlagen: \"http\" ist kein gültiger Port\n",
		},
		{
			name:       "port zero",
			args:       []string{"--port", "0"},
			wantStderr: "Healthcheck fehlgeschlagen: \"0\" ist kein gültiger Port\n",
		},
		{
			name:       "port too large",
			args:       []string{"--port", "65536"},
			wantStderr: "Healthcheck fehlgeschlagen: \"65536\" ist kein gültiger Port\n",
		},
		{
			name:       "no time to wait",
			args:       []string{"--timeout", "0s"},
			wantStderr: "Healthcheck fehlgeschlagen: --timeout 0s muss größer als null sein\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := invoke(test.vars, append([]string{"healthcheck"}, test.args...)...)
			want := result{Status: 1, Stderr: test.wantStderr}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("healthcheck (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHealthcheckGivesUpAfterTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	// The server waits for its handlers when it closes, so release them first.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	start := time.Now()
	got := invoke(nil, "healthcheck", "--port", portOf(srv), "--timeout", "50ms")

	if got.Status != 1 || !strings.HasPrefix(got.Stderr, "Healthcheck fehlgeschlagen: ") {
		t.Errorf("healthcheck against a silent service: status %d, stderr %q, want status 1 and the reason", got.Status, got.Stderr)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("healthcheck took %v with a timeout of 50ms", elapsed)
	}
}

func TestHealthcheckFailsWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(healthz))
	port := portOf(srv)
	srv.Close()

	got := invoke(nil, "healthcheck", "--port", port)

	if got.Status != 1 || !strings.HasPrefix(got.Stderr, "Healthcheck fehlgeschlagen: ") {
		t.Errorf("healthcheck against a closed port: status %d, stderr %q, want status 1 and the reason", got.Status, got.Stderr)
	}
}
