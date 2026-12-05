package web

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	// maxInFlight is the number of requests answered at the same time.
	maxInFlight = 32
	// maxInFlightPerClient keeps one client from using all of them.
	maxInFlightPerClient = 8
	// maxStatusRequestsPerSecond bounds the status routes for all clients
	// together.
	maxStatusRequestsPerSecond = 20

	healthPath         = "/_healthz"
	deviceFeedPath     = "/api/esphome"
	passwordChangePath = "/change-password"

	contentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; " +
		"script-src 'unsafe-inline'; img-src 'self' data:; " +
		"connect-src 'self'; base-uri 'none'; form-action 'self'; " +
		"frame-ancestors 'none'"
)

// chain wraps the router in the gates every request passes, outermost first:
// the access log, security headers, load limits, the local health probe,
// authentication and the forced password change.
func (s *Server) chain(router http.Handler) http.Handler {
	h := s.forcePasswordChange(router)
	h = s.authenticate(h)
	h = answerHealthProbe(h)
	h = s.limitInFlight(h)
	h = setSecurityHeaders(h)
	return s.logRequests(h)
}

// statusWriter remembers the status of a response.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// unlogged are the paths that monitoring polls every few seconds. They would
// drown everything else in the access log.
var unlogged = map[string]bool{
	healthPath:         true,
	"/api/health":      true,
	"/api/diagnostics": true,
	"/diagnostics":     true,
}

// logRequests writes one debug record per request: method, path without
// query, status and duration. Queries and headers may carry secrets and are
// never logged.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unlogged[r.URL.Path] || !s.log.Enabled(r.Context(), slog.LevelDebug) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		tracked := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(tracked, r)
		s.log.Debug("request", "method", r.Method, "path", r.URL.Path,
			"status", tracked.status, "duration", time.Since(start))
	})
}

// setSecurityHeaders adds the browser restrictions to every response.
func setSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// A limiter counts the requests in flight, in total and per client.
type limiter struct {
	total, perClient int

	mu      sync.Mutex
	active  int
	clients map[string]int
}

func newLimiter(total, perClient int) *limiter {
	return &limiter{total: total, perClient: perClient, clients: make(map[string]int)}
}

// acquire reserves a slot for client. If it reports true, the caller must
// call release with the same client.
func (l *limiter) acquire(client string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active >= l.total || l.clients[client] >= l.perClient {
		return false
	}
	l.active++
	l.clients[client]++
	return true
}

func (l *limiter) release(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	if l.clients[client] <= 1 {
		delete(l.clients, client)
	} else {
		l.clients[client]--
	}
}

// A rateWindow admits a fixed number of events per second, counted over all
// callers. It is safe for concurrent use.
type rateWindow struct {
	mu sync.Mutex
	// admitted holds the times of the most recent admitted events as a
	// ring; next is the position of the oldest one.
	admitted []time.Time
	next     int
}

func newRateWindow(perSecond int) *rateWindow {
	return &rateWindow{admitted: make([]time.Time, perSecond)}
}

// allow reports whether another event may happen now, and counts it if so.
func (r *rateWindow) allow() bool {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if oldest := r.admitted[r.next]; !oldest.IsZero() && now.Sub(oldest) < time.Second {
		return false
	}
	r.admitted[r.next] = now
	r.next = (r.next + 1) % len(r.admitted)
	return true
}

// limitInFlight answers requests beyond the load limits with 503 instead of
// queueing them.
func (s *Server) limitInFlight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := clientHost(r)
		if !s.limits.acquire(client) {
			w.Header().Set("Retry-After", "1")
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("Zu viele gleichzeitige Anfragen; bitte gleich erneut versuchen.\n"))
			return
		}
		defer s.limits.release(client)
		next.ServeHTTP(w, r)
	})
}

// clientHost returns the address of the peer without its port.
func clientHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// fromLoopback reports whether the request comes from this machine.
func fromLoopback(r *http.Request) bool {
	addr, err := netip.ParseAddr(clientHost(r))
	return err == nil && addr.Unmap().IsLoopback()
}

// answerHealthProbe answers the container health check from the local
// machine without credentials. Other clients find no trace of the probe.
func answerHealthProbe(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == healthPath && fromLoopback(r) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// readsDeviceFeed reports whether the request reads the feed for ESP32
// boards, which is protected by the device token instead of the password.
func readsDeviceFeed(r *http.Request) bool {
	return r.URL.Path == deviceFeedPath && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

// authenticate lets only authorized requests reach the router. It runs
// before routing, so every path looks the same to a stranger.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization := r.Header.Get("Authorization")
		if readsDeviceFeed(r) {
			if !s.auth.Device(authorization) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="hvv-anzeiger-cyd"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		} else if !s.auth.Basic(authorization) {
			w.Header().Set("WWW-Authenticate", `Basic realm="hvv-anzeiger"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// forcePasswordChange confines the web interface to the password form while
// the initial password is still in use. The device feed is not affected.
func (s *Server) forcePasswordChange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !s.auth.MustChange(), readsDeviceFeed(r), r.URL.Path == passwordChangePath:
			next.ServeHTTP(w, r)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			w.Header().Set("Location", passwordChangePath)
			w.WriteHeader(http.StatusSeeOther)
		default:
			s.errorPage(w, http.StatusForbidden, "")
		}
	})
}
