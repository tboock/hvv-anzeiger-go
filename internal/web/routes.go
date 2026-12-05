package web

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// pageWriteTimeout bounds how long sending an ordinary answer may take.
	pageWriteTimeout = 30 * time.Second
	// lookupWriteTimeout covers the first lookup after a start, which
	// downloads the line catalog of the whole network.
	lookupWriteTimeout = 90 * time.Second
	// bodyReadTimeout bounds how long a client may take to send a form.
	bodyReadTimeout = 15 * time.Second
)

// A route binds one method and one exact path to a handler.
type route struct {
	method  string
	path    string
	handler http.HandlerFunc
	// writeTimeout bounds how long the answer may take to reach the client,
	// counted from the start of the handler.
	writeTimeout time.Duration
}

// routes lists what the server answers. Paths match exactly; a trailing slash
// makes a different, unknown path.
func (s *Server) routes() []route {
	return []route{
		{method: http.MethodGet, path: passwordChangePath, handler: s.showPasswordChange, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: passwordChangePath, handler: s.changePassword, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/config-backup", handler: s.showBackups, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/config/export", handler: s.exportConfig, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: "/config/preview", handler: s.previewImport, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: "/config/apply", handler: s.applyImport, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: "/config/cancel", handler: s.cancelImport, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: "/config/backup", handler: s.backUpConfig, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/settings", handler: s.showSettings, writeTimeout: pageWriteTimeout},
		{method: http.MethodPost, path: "/settings", handler: s.saveSettings, writeTimeout: settingsWriteTimeout},

		{method: http.MethodGet, path: "/", handler: s.showDashboard, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/display", handler: s.showDisplay, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/api/display", handler: s.serveDisplay, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/api/departures", handler: s.serveDepartures, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: "/api/smart-home", handler: s.serveSmartHome, writeTimeout: pageWriteTimeout},
		{method: http.MethodGet, path: deviceFeedPath, handler: s.serveDeviceFeed, writeTimeout: pageWriteTimeout},

		{method: http.MethodGet, path: "/api/stations", handler: s.suggestStations, writeTimeout: lookupWriteTimeout},
		{method: http.MethodGet, path: "/api/lines", handler: s.suggestLines, writeTimeout: lookupWriteTimeout},
		{method: http.MethodGet, path: "/api/line-routes", handler: s.suggestRoutes, writeTimeout: lookupWriteTimeout},
		{method: http.MethodGet, path: "/api/line-stations", handler: s.suggestRouteStations, writeTimeout: lookupWriteTimeout},

		{method: http.MethodGet, path: "/api/health", handler: s.serveHealth, writeTimeout: statusWriteTimeout},
		{method: http.MethodGet, path: "/api/diagnostics", handler: s.serveDiagnostics, writeTimeout: statusWriteTimeout},
		{method: http.MethodGet, path: "/diagnostics", handler: s.showDiagnostics, writeTimeout: statusWriteTimeout},
	}
}

// router returns the handler that dispatches authenticated requests.
func (s *Server) router() http.Handler {
	mux := http.NewServeMux()
	methods := make(map[string][]string)
	for _, r := range s.routes() {
		pattern := r.method + " " + r.path
		if r.path == "/" {
			pattern += "{$}" // the root only, not everything below it
		}
		mux.Handle(pattern, withWriteTimeout(r.writeTimeout, r.handler))
		methods[r.path] = append(methods[r.path], r.method)
		if r.method == http.MethodGet {
			// ServeMux answers HEAD with the handler registered for GET.
			methods[r.path] = append(methods[r.path], http.MethodHead)
		}
	}
	// allow maps every known path to the value of its Allow header.
	allow := make(map[string]string)
	for path, list := range methods {
		slices.Sort(list)
		allow[path] = strings.Join(list, ", ")
	}
	// The catch-all also receives known paths with a method nobody
	// registered, so that the answer is one of our pages.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		allowed, known := allow[r.URL.Path]
		if !known {
			s.errorPage(w, http.StatusNotFound, "")
			return
		}
		w.Header().Set("Allow", allowed)
		s.errorPage(w, http.StatusMethodNotAllowed, "")
	})
	return mux
}

// withWriteTimeout gives the handler a deadline for sending its answer.
func withWriteTimeout(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A deadline is optional: test recorders do not support one, and on
		// a broken connection the write itself reports the problem.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout))
		next.ServeHTTP(w, r)
	})
}
