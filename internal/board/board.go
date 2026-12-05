// Package board keeps the departure board that every consumer of the backend
// shows: the web pages, the Home Assistant feed and the ESP32 displays.
//
// A [Service] fetches departures from Geofox only when someone asks for the
// board and the previous answer is old enough, so any number of consumers
// share one request. It backs off after failures, keeps showing the last
// answer until it is too old to trust, and remembers that answer across
// restarts in a signed cache file.
//
// The service also answers the lookups of the settings page (stations, lines
// and routes) and checks a new configuration against Geofox.
package board

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

const (
	// maxFetched is the largest number of departures requested and kept.
	maxFetched = 30
	// catalogIdle is how long an unused line catalog stays in memory.
	catalogIdle = 15 * time.Minute
	// catalogBudget bounds the download of the line catalog, which can be
	// several megabytes.
	catalogBudget = 2 * time.Minute
)

// Options configure a [Service].
type Options struct {
	// ConfigPath is the active configuration file. It is read again for
	// every call, so changes take effect without a restart.
	ConfigPath string
	// CredentialsPath is the environment file with the Geofox credentials.
	CredentialsPath string
	// StationCachePath is the file that remembers the Geofox IDs of stations
	// configured by name only.
	StationCachePath string
	// DepartureCachePath is the file that keeps the last departures across
	// restarts. Its key is stored next to it as departures.key. If empty,
	// departures.json next to the station cache is used.
	DepartureCachePath string
	// Gate paces all Geofox requests of the process and is required.
	Gate *geofox.Gate
	// HTTPClient sends the Geofox requests. Nil means a client with the
	// default transport.
	HTTPClient *http.Client
	// Location is the time zone of the timetable and of all displayed
	// times. It is required; production code passes Europe/Berlin.
	Location *time.Location
	// Getenv looks up GEOFOX_USER and GEOFOX_PASSWORD for values that the
	// credentials file does not set. Nil means there is no environment.
	Getenv func(string) string
	// Logger receives failed fetches and problems with the cache files.
	// Nil discards them.
	Logger *slog.Logger
	// Version is the release reported by [Service.Status].
	Version string
}

// A Service holds the current departure board. It is safe for concurrent use
// by multiple goroutines.
type Service struct {
	configPath       string
	credentialsPath  string
	stationCachePath string
	cache            *cache
	gate             *geofox.Gate
	httpClient       *http.Client
	loc              *time.Location
	getenv           func(string) string
	log              *slog.Logger
	version          string
	started          time.Time

	// viewMu serializes View, so that at most one departure request runs
	// and every caller sees its result. It is acquired before mu.
	viewMu sync.Mutex

	mu    sync.Mutex // guards state; never held during a Geofox request
	state state

	catalogMu    sync.Mutex // guards the fields below
	catalog      *geofox.Catalog
	catalogUsed  time.Time
	catalogTimer *time.Timer
}

// state is what the service knows about its data. View works on a copy and
// publishes it when done; Status only reads it.
type state struct {
	// source identifies the configuration and credentials the rest of the
	// state belongs to. Nil means that nothing is known yet.
	source      *source
	departures  []geofox.Departure
	lastUpdated time.Time // zero until a fetch succeeded
	nextFetch   time.Time // zero means now
	failures    int       // consecutive failed fetches
	errText     string    // German sentence for the last failed fetch
	errKind     string    // Status.ErrorKind of the last fetch
	pauseUntil  time.Time // end of a pause Geofox or the gate asked for
	lastView    time.Time // last call of View; zero if there was none
	// cacheErr is the last logged failure to save the cache. It keeps a
	// persistent problem from being logged with every fetch.
	cacheErr string
}

// source identifies what a set of departures was fetched for.
type source struct {
	config      *config.Config
	credentials fileStamp
}

// fileStamp tells whether a file changed.
type fileStamp struct {
	exists  bool
	modTime time.Time
	size    int64
}

// New returns a service for the files and the gate in opts. It reads nothing
// yet; problems with the configuration show up in the first [Service.View].
func New(opts Options) (*Service, error) {
	switch {
	case opts.ConfigPath == "":
		return nil, errors.New("board: Options.ConfigPath is required")
	case opts.CredentialsPath == "":
		return nil, errors.New("board: Options.CredentialsPath is required")
	case opts.StationCachePath == "":
		return nil, errors.New("board: Options.StationCachePath is required")
	case opts.Gate == nil:
		return nil, errors.New("board: Options.Gate is required")
	case opts.Location == nil:
		return nil, errors.New("board: Options.Location is required")
	}
	cachePath := opts.DepartureCachePath
	if cachePath == "" {
		cachePath = filepath.Join(filepath.Dir(opts.StationCachePath), "departures.json")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Service{
		configPath:       opts.ConfigPath,
		credentialsPath:  opts.CredentialsPath,
		stationCachePath: opts.StationCachePath,
		cache:            newCache(cachePath),
		gate:             opts.Gate,
		httpClient:       opts.HTTPClient,
		loc:              opts.Location,
		getenv:           opts.Getenv,
		log:              logger,
		version:          opts.Version,
		started:          time.Now(),
	}, nil
}

// View returns the current board. If the data is due for a refresh, View
// fetches departures from Geofox first; concurrent callers wait for that one
// request and share its result.
//
// View never fails: a broken configuration, missing credentials and an
// unreachable Geofox are part of the returned View, which then keeps the
// last departures for as long as the configuration allows.
//
// Cancelling ctx does not interrupt a fetch that this call started, because
// its result serves every later caller. The fetch is bounded by the
// configured request timeout instead.
func (s *Service) View(ctx context.Context) View {
	s.viewMu.Lock()
	defer s.viewMu.Unlock()

	s.mu.Lock()
	s.state.lastView = time.Now()
	st := s.state
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.state = st
		s.mu.Unlock()
	}()

	cfg, err := config.Load(s.configPath)
	var stamp fileStamp
	if err == nil {
		stamp, err = stampOf(s.credentialsPath)
	}
	if err != nil {
		// Nothing that was fetched for another configuration may be shown
		// once the configuration is readable again.
		st.source = nil
		st.departures = nil
		st.lastUpdated = time.Time{}
		return unavailableView()
	}

	if st.source == nil || !st.source.equal(cfg, stamp) {
		st = state{source: &source{config: cfg, credentials: stamp}, lastView: st.lastView, cacheErr: st.cacheErr}
		if cached, ok := s.loadCache(cfg); ok {
			st.departures = cached.departures
			st.lastUpdated = cached.fetchedAt.In(s.loc)
		}
	}

	if !time.Now().Before(st.nextFetch) {
		s.refresh(ctx, cfg, &st)
	}
	return s.view(cfg, &st, time.Now().In(s.loc))
}

// refresh fetches the departures for cfg and records the outcome in st.
func (s *Service) refresh(ctx context.Context, cfg *config.Config, st *state) {
	departures, err := s.fetch(ctx, cfg)
	now := time.Now()
	if err != nil {
		var retryAfter time.Duration
		st.failures++
		st.errText, st.errKind, retryAfter = classify(err)
		if retryAfter > 0 {
			st.pauseUntil = now.Add(retryAfter)
		}
		st.nextFetch = now.Add(refreshDelay(cfg.API.RefreshSeconds, st.failures, retryAfter))
		s.log.Warn("Abfahrten konnten nicht abgerufen werden", "error", err, "failures", st.failures)
		return
	}
	st.departures = departures
	st.lastUpdated = now.In(s.loc)
	st.failures = 0
	st.errText = ""
	st.errKind = errorKindNone
	st.pauseUntil = time.Time{}
	st.nextFetch = now.Add(refreshDelay(cfg.API.RefreshSeconds, 0, 0))
	s.saveCache(cfg, st)
}

// fetch asks Geofox for the departures of the configured stations.
func (s *Service) fetch(ctx context.Context, cfg *config.Config) ([]geofox.Departure, error) {
	credentials, err := geofox.LoadCredentials(s.credentialsPath, s.getenv)
	if err != nil {
		return nil, err
	}
	client, err := s.newClient(cfg, credentials)
	if err != nil {
		return nil, err
	}
	// Each station may need one lookup of its ID before the listing itself.
	budget := time.Duration(len(cfg.Stations)+1)*(requestTimeout(cfg)+geofox.DefaultMinInterval) + requestTimeout(cfg)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
	defer cancel()

	stations, err := s.resolve(ctx, client, cfg.Stations)
	if err != nil {
		return nil, err
	}
	departures, err := client.Departures(ctx, geofox.DepartureRequest{
		Stations:             stations,
		Now:                  time.Now().In(s.loc),
		MaxList:              maxFetched,
		MaxTimeOffsetMinutes: cfg.API.MaxTimeOffsetMinutes,
	})
	if err != nil {
		return nil, err
	}
	if len(departures) > maxFetched {
		departures = departures[:maxFetched]
	}
	return departures, nil
}

// classify translates a failed fetch into the sentence shown on the board,
// the error kind reported by Status and the pause the service asked for.
func classify(err error) (text, kind string, retryAfter time.Duration) {
	var failure *geofox.Error
	if !errors.As(err, &failure) {
		return "Geofox ist nicht erreichbar – letzter Stand wird verwendet.", errorKindTechnical, 0
	}
	retryAfter = failure.RetryAfter
	switch failure.HTTPStatus {
	case http.StatusUnauthorized, http.StatusForbidden:
		return "Geofox-Anmeldung fehlgeschlagen.", errorKindAuthentication, retryAfter
	case http.StatusTooManyRequests:
		return "Geofox begrenzt Anfragen; erneuter Versuch nach Wartezeit.", errorKindRateLimit, retryAfter
	}
	kind = errorKindTechnical
	if failure.Kind == geofox.KindTemporary {
		kind = errorKindTemporary
	}
	return "Geofox ist nicht erreichbar – letzter Stand wird verwendet.", kind, retryAfter
}

// Client returns a Geofox client for the active configuration.
//
// If creds is the zero value, the stored credentials are used; otherwise
// creds replaces them, which lets the settings page try credentials before
// saving them. A configuration that cannot be read is reported as a
// [*config.ValidationError] and incomplete credentials as a
// [*geofox.Error].
func (s *Service) Client(creds geofox.Credentials) (*geofox.Client, error) {
	cfg, err := config.Load(s.configPath)
	if err != nil {
		return nil, err
	}
	if creds == (geofox.Credentials{}) {
		creds, err = geofox.LoadCredentials(s.credentialsPath, s.getenv)
		if err != nil {
			return nil, err
		}
	}
	return s.newClient(cfg, creds)
}

func (s *Service) newClient(cfg *config.Config, creds geofox.Credentials) (*geofox.Client, error) {
	return geofox.NewClient(geofox.Options{
		BaseURL:     cfg.API.BaseURL,
		Version:     cfg.API.Version,
		Timeout:     requestTimeout(cfg),
		Credentials: creds,
		HTTPClient:  s.httpClient,
		Gate:        s.gate,
		Location:    s.loc,
		Logger:      s.log,
	})
}

// requestTimeout returns how long a Geofox request may make no progress.
func requestTimeout(cfg *config.Config) time.Duration {
	return time.Duration(cfg.API.RequestTimeoutSeconds * float64(time.Second))
}

func (a *source) equal(cfg *config.Config, credentials fileStamp) bool {
	return a.credentials.equal(credentials) && reflect.DeepEqual(a.config, cfg)
}

func (a fileStamp) equal(b fileStamp) bool {
	return a.exists == b.exists && a.size == b.size && a.modTime.Equal(b.modTime)
}

// stampOf describes the file at path. A missing file is not an error.
func stampOf(path string) (fileStamp, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fileStamp{}, nil
	}
	if err != nil {
		return fileStamp{}, fmt.Errorf("inspect credentials file: %w", err)
	}
	return fileStamp{exists: true, modTime: info.ModTime(), size: info.Size()}, nil
}

// loadCache returns the departures remembered for cfg, if they can be
// trusted.
func (s *Service) loadCache(cfg *config.Config) (snapshot, bool) {
	cached, err := s.cache.load(fingerprint(cfg), time.Now())
	switch {
	case err == nil:
		return cached, true
	case errors.Is(err, errNoCache):
		// Nothing was cached in a format this release reads.
	default:
		s.log.Warn("Abfahrtscache ignoriert", "error", err)
	}
	return snapshot{}, false
}

// saveCache remembers the departures in st across restarts. The cache is a
// convenience: failing to write it must not hide fresh departures.
func (s *Service) saveCache(cfg *config.Config, st *state) {
	err := s.cache.save(snapshot{departures: st.departures, fetchedAt: st.lastUpdated}, fingerprint(cfg))
	if err == nil {
		st.cacheErr = ""
		return
	}
	if message := err.Error(); message != st.cacheErr {
		st.cacheErr = message
		s.log.Warn("Abfahrtscache konnte nicht gespeichert werden", "error", err)
	}
}
