// Package geofoxtest provides a scripted stand-in for the Geofox GTI service.
//
// A [Server] speaks TLS as gti.geofox.de with its own certificate. Its
// [Server.Client] connects every request to the stand-in and trusts that
// certificate, so the production Geofox client runs unchanged against it,
// including its HTTPS URL validation.
//
//	srv := geofoxtest.NewServer(t)
//	srv.Respond("departureList", geofoxtest.Response{Body: `{"returnCode":"OK"}`})
//	client, err := geofox.NewClient(geofox.Options{
//		BaseURL:    geofoxtest.BaseURL,
//		HTTPClient: srv.Client(),
//		// ...
//	})
package geofoxtest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"sync"
	"testing"
	"time"
)

// Host is the name the stand-in's certificate is issued for.
const Host = "gti.geofox.de"

// BaseURL is the production base URL; requests to it reach the stand-in when
// they are sent through [Server.Client].
const BaseURL = "https://" + Host + "/gti/public"

// A Request is one call the stand-in received.
type Request struct {
	// Endpoint is the GTI method, the last element of the URL path, such as
	// "departureList".
	Endpoint string
	Method   string
	Path     string
	Header   http.Header
	Body     []byte
}

// A Response describes how the stand-in answers one call.
type Response struct {
	// Status is the HTTP status code. Zero means 200.
	Status int
	Header http.Header
	Body   string
}

// A Handler computes the answer to one call.
//
// The context ends when the client goes away or the server closes, which lets
// a handler block deliberately without outliving its test.
type Handler func(ctx context.Context, r Request) Response

// A Server is a running stand-in. It is safe for use by multiple goroutines.
//
// Calls to endpoints without a scripted answer receive HTTP 404.
type Server struct {
	http *httptest.Server
	pool *x509.CertPool

	mu       sync.Mutex
	handlers map[string]Handler
	requests []Request
}

// Start launches a stand-in. The caller must call [Server.Close] when done.
// Tests should prefer [NewServer].
func Start() (*Server, error) {
	cert, pool, err := certificate()
	if err != nil {
		return nil, fmt.Errorf("create certificate for %s: %w", Host, err)
	}
	s := &Server{pool: pool, handlers: make(map[string]Handler)}
	s.http = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.http.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	// Tests provoke broken connections on purpose; their noise helps nobody.
	s.http.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.http.StartTLS()
	return s, nil
}

// NewServer launches a stand-in that closes when the test ends.
func NewServer(t testing.TB) *Server {
	t.Helper()
	s, err := Start()
	if err != nil {
		t.Fatalf("geofoxtest.Start() = %v, want a running stand-in", err)
	}
	t.Cleanup(s.Close)
	return s
}

// Close shuts the stand-in down and waits for outstanding calls to finish.
func (s *Server) Close() {
	s.http.CloseClientConnections()
	s.http.Close()
}

// Client returns an HTTP client whose connections all end at the stand-in,
// whatever address a request names, and which accepts only the stand-in's
// certificate for [Host].
func (s *Server) Client() *http.Client {
	addr := s.http.Listener.Addr().String()
	var dialer net.Dialer
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{RootCAs: s.pool},
		IdleConnTimeout: time.Second,
	}}
}

// Respond scripts the answers for endpoint. Successive calls receive the
// responses in order; the last one repeats. Respond replaces earlier
// scripting for the same endpoint.
func (s *Server) Respond(endpoint string, responses ...Response) {
	if len(responses) == 0 {
		s.HandleFunc(endpoint, nil)
		return
	}
	next := 0
	// The server's mutex guards next: handlers run with it held.
	s.HandleFunc(endpoint, func(context.Context, Request) Response {
		r := responses[next]
		if next < len(responses)-1 {
			next++
		}
		return r
	})
}

// HandleFunc scripts endpoint with a function. A nil handler removes the
// scripting. Handlers for one server never run concurrently unless they are
// registered with [Server.HandleConcurrent].
func (s *Server) HandleFunc(endpoint string, h Handler) {
	if h != nil {
		inner := h
		h = func(ctx context.Context, r Request) Response {
			s.mu.Lock()
			defer s.mu.Unlock()
			return inner(ctx, r)
		}
	}
	s.HandleConcurrent(endpoint, h)
}

// HandleConcurrent scripts endpoint with a function that may run for several
// calls at once and may block, for example to observe how a client
// serializes its requests. A nil handler removes the scripting.
func (s *Server) HandleConcurrent(endpoint string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h == nil {
		delete(s.handlers, endpoint)
		return
	}
	s.handlers[endpoint] = h
}

// Requests returns the calls received so far, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read request body", http.StatusBadRequest)
		return
	}
	request := Request{
		Endpoint: path.Base(r.URL.Path),
		Method:   r.Method,
		Path:     r.URL.Path,
		Header:   r.Header.Clone(),
		Body:     body,
	}
	s.mu.Lock()
	s.requests = append(s.requests, request)
	handler := s.handlers[request.Endpoint]
	s.mu.Unlock()
	if handler == nil {
		http.NotFound(w, r)
		return
	}
	response := handler(r.Context(), request)
	for name, values := range response.Header {
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	}
	status := response.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	// A failed write means the client is gone; it observes that itself.
	io.WriteString(w, response.Body)
}

// certificate issues a short-lived self-signed certificate for Host.
func certificate() (tls.Certificate, *x509.CertPool, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: Host},
		DNSNames:              []string{Host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, pool, nil
}
