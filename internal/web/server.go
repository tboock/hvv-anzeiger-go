// Package web serves the pages and JSON interfaces of the departure board.
//
// Every request passes the same gates in a fixed order: security headers,
// load limits, the local health probe, authentication and the forced password
// change. Only then is it routed, so an unauthenticated client cannot even
// learn which paths exist.
//
// Handlers report expected failures, such as an unreadable configuration or
// an unreachable timetable service, as pages or JSON documents. A panic in a
// handler is a defect and is not recovered here.
//
// Pages are rendered from embedded templates; their style sheets and scripts
// are embedded files that are sent inline, as the content security policy
// expects. All texts shown to users are German.
package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

const (
	// readHeaderTimeout bounds how long a client may take to send its
	// request line and headers.
	readHeaderTimeout = 5 * time.Second
	// idleTimeout closes kept-alive connections that send nothing.
	idleTimeout = 60 * time.Second
	// maxHeaderBytes is ample for a browser with Basic credentials.
	maxHeaderBytes = 16 << 10
	// maxConnections caps the open connections, idle ones included.
	maxConnections = 128
	// shutdownGrace is how long Serve waits for requests in flight.
	shutdownGrace = 8 * time.Second
)

// Options configure a [Server].
type Options struct {
	// Store reads and changes the active configuration. Required.
	Store *config.Store
	// Auth decides who may use the web interface and the device feed.
	// Required.
	Auth *webauth.Authenticator
	// Board supplies the departures, the lookups of the settings page and
	// the status for monitoring. Required.
	Board *board.Service
	// CredentialsPath is the credentials.env file with the Geofox access
	// data. The settings page shows the application ID stored there.
	CredentialsPath string
	// Getenv looks up an environment variable; it supplies Geofox access
	// data that the credentials file does not mention. Nil means there is
	// no environment.
	Getenv func(string) string
	// Location is the time zone of the timetable, Europe/Berlin in
	// production. Required.
	Location *time.Location
	// Logger receives problems that cannot be reported to a client and, at
	// debug level, one record per request. Nil discards them.
	Logger *slog.Logger
}

// A Server answers the requests of browsers, Home Assistant and ESP32 boards.
// It is safe for concurrent use.
type Server struct {
	store           *config.Store
	auth            *webauth.Authenticator
	board           *board.Service
	credentialsPath string
	getenv          func(string) string
	location        *time.Location
	log             *slog.Logger

	// csrf is the token every form of this process carries.
	csrf   string
	pages  *pageSet
	plans  *planStore
	limits *limiter
	// statusLimit bounds the requests for the status, which monitoring
	// polls and which need no credentials check beyond the usual one.
	statusLimit *rateWindow
	handler     http.Handler
}

// NewServer returns a server for the given configuration store and
// authenticator. It fails if a required option is missing or an embedded
// template does not parse.
func NewServer(opts Options) (*Server, error) {
	switch {
	case opts.Store == nil:
		return nil, errors.New("web: Options.Store is required")
	case opts.Auth == nil:
		return nil, errors.New("web: Options.Auth is required")
	case opts.Board == nil:
		return nil, errors.New("web: Options.Board is required")
	case opts.Location == nil:
		return nil, errors.New("web: Options.Location is required")
	}
	pages, err := loadPages()
	if err != nil {
		return nil, fmt.Errorf("load page templates: %w", err)
	}
	s := &Server{
		store:           opts.Store,
		auth:            opts.Auth,
		board:           opts.Board,
		credentialsPath: opts.CredentialsPath,
		getenv:          opts.Getenv,
		location:        opts.Location,
		log:             opts.Logger,
		csrf:            webauth.NewToken(),
		pages:           pages,
		plans:           newPlanStore(),
		limits:          newLimiter(maxInFlight, maxInFlightPerClient),
		statusLimit:     newRateWindow(maxStatusRequestsPerSecond),
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	s.handler = s.chain(s.router())
	return s, nil
}

// Handler returns the handler that answers all requests, including the
// gates that precede routing.
func (s *Server) Handler() http.Handler { return s.handler }

// Serve answers requests on l until ctx is cancelled. It then stops accepting
// connections, waits a few seconds for requests in flight and returns nil.
// Any other end of the listener is returned as an error.
//
// Serve speaks HTTP/1.1 only. For HTTPS, pass a listener that terminates TLS,
// such as one from [crypto/tls.NewListener]. Serve closes l before it returns.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		Protocols:         &protocols,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelDebug),
	}
	shutdown := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		// ctx is already cancelled; the grace period needs its own deadline.
		grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownGrace)
		defer cancel()
		shutdown <- srv.Shutdown(grace)
	})
	err := srv.Serve(newLimitListener(l, maxConnections))
	if !errors.Is(err, http.ErrServerClosed) {
		stop()
		return err
	}
	if err := <-shutdown; err != nil {
		// Requests outlived the grace period; drop their connections.
		srv.Close()
		return fmt.Errorf("shut down the web server: %w", err)
	}
	return nil
}

// An ExposureError explains why the web interface must not listen on a host.
type ExposureError struct {
	// Message is German and meant for the operator who starts the service.
	Message string
}

func (e *ExposureError) Error() string { return e.Message }

// A Transport says how requests reach the web interface.
type Transport int

const (
	// PlainHTTP is unencrypted HTTP. It is acceptable on the local machine
	// only.
	PlainHTTP Transport = iota
	// TLS means that the service terminates TLS itself.
	TLS
	// ProxiedHTTP is unencrypted HTTP that the operator has allowed on a
	// network address, because a reverse proxy in front of the service
	// terminates TLS. The service cannot check that such a proxy exists.
	ProxiedHTTP
)

// CheckExposure returns nil if the web interface may listen on host.
//
// On the local machine anything goes. Any other host requires a web password,
// a transport other than [PlainHTTP] and either a password other than the
// publicly documented initial one or a pending obligation to change it.
// Otherwise the returned error is an [*ExposureError].
func CheckExposure(host string, auth *webauth.Authenticator, transport Transport) error {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return nil
	}
	switch {
	case auth.Open():
		return &ExposureError{Message: "Für einen nicht-lokalen Webhost muss HVV_WEB_PASSWORD_HASH gesetzt sein"}
	case !auth.MustChange() && auth.UsesInitialPassword():
		return &ExposureError{Message: "Vor dem LAN-Start ein individuelles Webpasswort einrichten"}
	case transport == PlainHTTP:
		return &ExposureError{Message: "Für einen nicht-lokalen Webhost muss TLS mit Zertifikat und Schlüssel aktiviert sein; " +
			"übernimmt ein Reverse-Proxy vor dem Dienst TLS, erlaubt --plain_http unverschlüsseltes HTTP"}
	}
	return nil
}

// limitListener accepts at most a fixed number of simultaneous connections.
// Further clients wait in the backlog of the operating system.
type limitListener struct {
	net.Listener
	slots     chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func newLimitListener(l net.Listener, limit int) *limitListener {
	return &limitListener{Listener: l, slots: make(chan struct{}, limit), done: make(chan struct{})}
}

// Accept waits for a free slot and then for the next connection.
func (l *limitListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &limitedConn{Conn: conn, release: func() { <-l.slots }}, nil
}

// Close stops accepting connections, including callers waiting for a slot.
func (l *limitListener) Close() error {
	err := l.Listener.Close()
	l.closeOnce.Do(func() { close(l.done) })
	return err
}

// limitedConn gives its slot back when it is closed.
type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
