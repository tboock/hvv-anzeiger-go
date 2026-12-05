package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/subcommands"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/discovery"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/web"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// Defaults of the serve flags when neither a flag nor the environment
// variable named in its description says otherwise.
const (
	defaultHost           = "127.0.0.1"
	defaultCredentials    = "var/credentials.env"
	defaultStationCache   = "var/stations.json"
	defaultDepartureCache = "var/departures.json"
	rateLimitFileName     = "geofox-rate-limit.json"

	// timetableZone is the time zone of the timetable and of every time the
	// service displays.
	timetableZone = "Europe/Berlin"

	// discoverySetupTimeout bounds how long the start waits for the
	// announcement on the local network.
	discoverySetupTimeout = 5 * time.Second
)

// serveCommand implements "serve": it runs the web service until the process
// is asked to stop.
type serveCommand struct {
	env env

	active            activeFile
	host              string
	port              string
	credentials       string
	stationCache      string
	departureCache    string
	rateLimitFile     string
	webEnv            string
	certFile          string
	keyFile           string
	plainHTTP         bool
	discovery         bool
	discoveryHostname string
}

func (*serveCommand) Name() string { return "serve" }

func (*serveCommand) Synopsis() string {
	return "Webdienst mit Weboberfläche und Schnittstellen starten"
}

func (*serveCommand) Usage() string {
	return `serve [Optionen]
  Startet den Webdienst und beendet ihn geordnet bei SIGINT oder SIGTERM.
  Jede Option hat eine Umgebungsvariable als Vorgabe. Ist der Dienst aus dem
  Netz erreichbar, verlangt er ein Webpasswort (siehe "init") und TLS mit
  Zertifikat und Schlüssel. Übernimmt ein Reverse-Proxy vor dem Dienst TLS,
  erlaubt --plain_http stattdessen unverschlüsseltes HTTP. Mit --discovery
  kündigt sich der Dienst im lokalen Netz über mDNS an, damit Home Assistant
  ihn findet.
`
}

func (c *serveCommand) SetFlags(f *flag.FlagSet) {
	e := c.env
	c.active.setFlag(f, e)
	f.StringVar(&c.host, "host", envOr(e, "HVV_WEB_HOST", defaultHost), "Adresse, auf der der Dienst lauscht (Vorgabe aus HVV_WEB_HOST)")
	f.StringVar(&c.port, "port", envOr(e, "HVV_WEB_PORT", defaultPort), "Port des Dienstes (Vorgabe aus HVV_WEB_PORT)")
	f.StringVar(&c.credentials, "credentials", envOr(e, "HVV_CREDENTIALS_FILE", defaultCredentials), "Datei mit den Geofox-Zugangsdaten (Vorgabe aus HVV_CREDENTIALS_FILE)")
	f.StringVar(&c.stationCache, "station_cache", envOr(e, "HVV_STATION_CACHE", defaultStationCache), "Zwischenspeicher der Haltestellen-IDs (Vorgabe aus HVV_STATION_CACHE)")
	f.StringVar(&c.departureCache, "departure_cache", envOr(e, "HVV_DEPARTURE_CACHE", defaultDepartureCache), "Zwischenspeicher der letzten Abfahrten (Vorgabe aus HVV_DEPARTURE_CACHE)")
	f.StringVar(&c.rateLimitFile, "rate_limit_file", e.getenv("HVV_GEOFOX_RATE_LIMIT_FILE"), "Zustand des Geofox-Anfragelimits (Vorgabe aus HVV_GEOFOX_RATE_LIMIT_FILE, sonst neben dem Abfahrtsspeicher)")
	f.StringVar(&c.webEnv, "web_env", envOr(e, "HVV_WEB_ENV_FILE", defaultWebEnv), "Pfad der Zugangsdatei (Vorgabe aus HVV_WEB_ENV_FILE)")
	f.StringVar(&c.certFile, "tls_certfile", e.getenv("HVV_WEB_TLS_CERTFILE"), "TLS-Zertifikat mit Kette (Vorgabe aus HVV_WEB_TLS_CERTFILE)")
	f.StringVar(&c.keyFile, "tls_keyfile", e.getenv("HVV_WEB_TLS_KEYFILE"), "privater TLS-Schlüssel (Vorgabe aus HVV_WEB_TLS_KEYFILE)")
	f.BoolVar(&c.plainHTTP, "plain_http", e.getenv("HVV_WEB_PLAIN_HTTP") == "1", "auch an einer Netzadresse unverschlüsselt sprechen, für den Betrieb hinter einem Reverse-Proxy, der TLS übernimmt (Vorgabe: HVV_WEB_PLAIN_HTTP=1)")
	f.BoolVar(&c.discovery, "discovery", e.getenv("HVV_WEB_DISCOVERY") == "1", "Dienst im lokalen Netz über mDNS für Home Assistant ankündigen (Vorgabe: HVV_WEB_DISCOVERY=1)")
	f.StringVar(&c.discoveryHostname, "discovery_hostname", e.getenv("HVV_WEB_DISCOVERY_HOSTNAME"), "Hostname in der Ankündigung, wenn er vom Namen des Rechners abweicht (Vorgabe aus HVV_WEB_DISCOVERY_HOSTNAME)")
}

// envOr returns the value of the environment variable name, or fallback if
// it is not set or empty.
func envOr(e env, name, fallback string) string {
	if value := e.getenv(name); value != "" {
		return value
	}
	return fallback
}

func (c *serveCommand) Execute(ctx context.Context, f *flag.FlagSet, _ ...any) subcommands.ExitStatus {
	if status, rejected := c.env.rejectArguments(f); rejected {
		return status
	}
	svc, err := c.open(ctx)
	if err != nil {
		fmt.Fprintf(c.env.stderr, "Dienst kann nicht starten: %v\n", err)
		return subcommands.ExitFailure
	}
	if err := svc.run(ctx); err != nil {
		fmt.Fprintf(c.env.stderr, "Dienst wurde unerwartet beendet: %v\n", err)
		return subcommands.ExitFailure
	}
	return subcommands.ExitSuccess
}

// A service is a web service that is ready to answer requests.
type service struct {
	server     *web.Server
	listener   net.Listener
	advertiser *discovery.Advertiser // nil if the service is not announced
}

// open prepares the web service and starts listening. The caller must call
// run, which releases the listener and the announcement.
func (c *serveCommand) open(ctx context.Context) (*service, error) {
	if (c.certFile == "") != (c.keyFile == "") {
		return nil, errors.New("TLS-Zertifikat und TLS-Schlüssel müssen gemeinsam gesetzt sein")
	}
	port, err := strconv.Atoi(c.port)
	if err != nil || port < 0 || port > 65535 {
		return nil, fmt.Errorf("--port %q ist kein gültiger Port", c.port)
	}
	tlsEnabled := c.certFile != ""
	switch {
	case c.plainHTTP && tlsEnabled:
		return nil, errors.New("--plain_http und ein TLS-Zertifikat schließen sich aus")
	case c.discovery && loopbackHost(c.host):
		return nil, fmt.Errorf("--discovery kündigt einen Dienst im Netz an, er ist mit --host %s aber nur von diesem Rechner erreichbar", c.host)
	case c.discovery && c.plainHTTP:
		return nil, errors.New("--discovery und --plain_http schließen sich aus: Die Ankündigung nennt die Adresse des Dienstes, nicht die des Reverse-Proxys")
	}
	transport := web.PlainHTTP
	switch {
	case tlsEnabled:
		transport = web.TLS
	case c.plainHTTP:
		transport = web.ProxiedHTTP
	}
	zone, err := time.LoadLocation(timetableZone)
	if err != nil {
		return nil, fmt.Errorf("die Zeitzone %s ist nicht verfügbar: %w", timetableZone, err)
	}

	settings, err := c.accessSettings()
	if err != nil {
		return nil, err
	}
	auth := webauth.NewAuthenticator(settings, c.webEnv)
	if err := web.CheckExposure(c.host, auth, transport); err != nil {
		return nil, err
	}

	store, err := config.NewStore(c.active.path, config.StoreOptions{ProducerVersion: version, Logger: c.env.log})
	if err != nil {
		return nil, fmt.Errorf("die Konfigurationsdatei %s ist nicht nutzbar: %w", c.active.path, err)
	}
	rateLimitFile := c.rateLimitFile
	if rateLimitFile == "" {
		rateLimitFile = filepath.Join(filepath.Dir(c.departureCache), rateLimitFileName)
	}
	departures, err := board.New(board.Options{
		ConfigPath:         c.active.path,
		CredentialsPath:    c.credentials,
		StationCachePath:   c.stationCache,
		DepartureCachePath: c.departureCache,
		Gate:               geofox.NewGate(rateLimitFile, geofox.DefaultMinInterval),
		Location:           zone,
		Getenv:             c.env.getenv,
		Logger:             c.env.log,
		Version:            version,
	})
	if err != nil {
		return nil, err
	}
	server, err := web.NewServer(web.Options{
		Store:           store,
		Auth:            auth,
		Board:           departures,
		CredentialsPath: c.credentials,
		Getenv:          c.env.getenv,
		Location:        zone,
		Logger:          c.env.log,
	})
	if err != nil {
		return nil, err
	}

	listener, err := c.listen(ctx, port)
	if err != nil {
		return nil, err
	}
	scheme := "http"
	if tlsEnabled {
		scheme = "https"
	}
	svc := &service{server: server, listener: listener}
	if c.discovery {
		svc.advertiser = c.advertise(ctx, listener, scheme)
	}
	c.env.log.Info("Weboberfläche erreichbar", "adresse", scheme+"://"+listener.Addr().String())
	if transport == web.ProxiedHTTP && !loopbackHost(c.host) {
		c.env.log.Info("Der Dienst spricht unverschlüsselt; TLS muss ein Reverse-Proxy vor ihm übernehmen")
	}
	return svc, nil
}

// accessSettings returns the access settings from the web.env file with the
// overrides from the environment: a password hash in the environment wins
// over the file, the obligation to change the password holds if either source
// says so, and a device token in the environment is used only if the file has
// none.
func (c *serveCommand) accessSettings() (webauth.Settings, error) {
	settings, err := webauth.LoadSettings(c.webEnv)
	if err != nil {
		return webauth.Settings{}, fmt.Errorf("die Zugangsdatei %s ist nicht lesbar: %w", c.webEnv, err)
	}
	if hash := c.env.getenv("HVV_WEB_PASSWORD_HASH"); hash != "" {
		settings.PasswordHash = hash
	}
	if c.env.getenv("HVV_WEB_PASSWORD_MUST_CHANGE") == "1" {
		settings.MustChange = true
	}
	if settings.DeviceToken == "" {
		settings.DeviceToken = c.env.getenv("HVV_ESPHOME_API_TOKEN")
	}
	return settings, nil
}

// listen opens the TCP port of the service, with TLS if a certificate is
// configured.
func (c *serveCommand) listen(ctx context.Context, port int) (net.Listener, error) {
	var certificate tls.Certificate
	if c.certFile != "" {
		var err error
		// Load the key pair first: a wrong file is reported without having
		// occupied the port.
		certificate, err = tls.LoadX509KeyPair(c.certFile, c.keyFile)
		if err != nil {
			return nil, fmt.Errorf("das TLS-Zertifikat passt nicht zum Schlüssel oder ist nicht lesbar: %w", err)
		}
	}
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", net.JoinHostPort(c.host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	if c.certFile == "" {
		return listener, nil
	}
	return tls.NewListener(listener, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{certificate},
		// The server speaks HTTP/1.1 only, see web.Server.Serve.
		NextProtos: []string{"http/1.1"},
	}), nil
}

// advertise announces the service to Home Assistant on the local network.
// If the announcement cannot be set up, the service runs without it and
// advertise returns nil: the address can still be entered by hand.
func (c *serveCommand) advertise(ctx context.Context, listener net.Listener, scheme string) *discovery.Advertiser {
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, discoverySetupTimeout)
	defer cancel()
	advertiser, err := discovery.Advertise(ctx, discovery.Options{
		Port:     address.Port,
		Scheme:   scheme,
		Hostname: c.discoveryHostname,
		Logger:   c.env.log,
	})
	if err != nil {
		c.env.log.Warn("Erkennung durch Home Assistant über mDNS ist nicht aktiv", "fehler", err)
		return nil
	}
	c.env.log.Info("Erkennung durch Home Assistant über mDNS aktiviert")
	return advertiser
}

// run answers requests until ctx is cancelled and then withdraws the
// announcement. It returns nil after an orderly stop.
func (s *service) run(ctx context.Context) error {
	err := s.server.Serve(ctx, s.listener)
	if s.advertiser != nil {
		if closeErr := s.advertiser.Close(); err == nil {
			err = closeErr
		}
	}
	return err
}

// loopbackHost reports whether a service listening on host can only be
// reached from this machine. The names are the ones web.CheckExposure treats
// as local.
func loopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
