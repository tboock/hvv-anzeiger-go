package board

import (
	"encoding/json"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// StatusSchemaVersion is the version of the JSON form of [Status].
const StatusSchemaVersion = 2

// Health grades the service in a [Status].
type Health string

const (
	// Healthy means the service works, or idles because nobody asks.
	Healthy Health = "healthy"
	// Degraded means consumers currently get old data or none.
	Degraded Health = "degraded"
	// Unavailable means the service cannot work until someone fixes the
	// configuration or the Geofox credentials.
	Unavailable Health = "unavailable"
)

// The values of Status.ErrorKind.
const (
	errorKindNone           = "none"
	errorKindTechnical      = "technical"
	errorKindTemporary      = "temporary"
	errorKindRateLimit      = "rate_limit"
	errorKindAuthentication = "authentication"
)

// minConsumerIdle is the shortest time without a View after which nobody
// counts as watching the board.
const minConsumerIdle = 90 * time.Second

// A Status describes the service for monitoring.
type Status struct {
	// Version is the release of the backend.
	Version string
	Health  Health
	Uptime  time.Duration
	// ConfigurationValid reports whether the configuration file can be
	// read and is valid.
	ConfigurationValid bool
	// CredentialsConfigured reports whether a Geofox user and password are
	// set. Whether Geofox accepts them shows in ErrorKind.
	CredentialsConfigured bool
	// NightShutdown reports whether the configured night window is active.
	NightShutdown bool
	// ConsumerIdle is the time since the board was last asked for. It is
	// unknown if nobody asked since the start.
	ConsumerIdle Age
	// LastSuccessfulFetch is zero if no fetch succeeded yet for the
	// current configuration, not even before a restart.
	LastSuccessfulFetch time.Time
	DataAge             Age
	// Stale reports that there is no data, that it is older than two
	// refresh intervals or that the last fetch failed.
	Stale               bool
	ConsecutiveFailures int
	// ErrorKind classifies the last fetch: "none", "technical",
	// "temporary", "rate_limit" or "authentication".
	ErrorKind string
	// RetryIn is the time until the next fetch may happen.
	RetryIn time.Duration
	// RateLimitRemaining is what is left of a pause that Geofox asked for,
	// or zero.
	RateLimitRemaining time.Duration
}

// MarshalJSON writes the status in its published form, schema version 2:
// durations as whole seconds, the last fetch as UTC time and unknown values
// as null.
func (s Status) MarshalJSON() ([]byte, error) {
	var lastFetch *string
	if !s.LastSuccessfulFetch.IsZero() {
		formatted := s.LastSuccessfulFetch.UTC().Format(time.RFC3339)
		lastFetch = &formatted
	}
	return json.Marshal(struct {
		SchemaVersion             int     `json:"schema_version"`
		Version                   string  `json:"version"`
		Status                    Health  `json:"status"`
		UptimeSeconds             int     `json:"uptime_seconds"`
		ConfigurationValid        bool    `json:"configuration_valid"`
		CredentialsConfigured     bool    `json:"credentials_configured"`
		NightShutdown             bool    `json:"night_shutdown"`
		ConsumerIdleSeconds       Age     `json:"consumer_idle_seconds"`
		LastSuccessfulFetch       *string `json:"last_successful_fetch"`
		DataAgeSeconds            Age     `json:"data_age_seconds"`
		Stale                     bool    `json:"stale"`
		ConsecutiveFailures       int     `json:"consecutive_failures"`
		ErrorKind                 string  `json:"error_kind"`
		RetryInSeconds            int     `json:"retry_in_seconds"`
		RateLimitActive           bool    `json:"rate_limit_active"`
		RateLimitRemainingSeconds int     `json:"rate_limit_remaining_seconds"`
	}{
		SchemaVersion:             StatusSchemaVersion,
		Version:                   s.Version,
		Status:                    s.Health,
		UptimeSeconds:             int(s.Uptime / time.Second),
		ConfigurationValid:        s.ConfigurationValid,
		CredentialsConfigured:     s.CredentialsConfigured,
		NightShutdown:             s.NightShutdown,
		ConsumerIdleSeconds:       s.ConsumerIdle,
		LastSuccessfulFetch:       lastFetch,
		DataAgeSeconds:            s.DataAge,
		Stale:                     s.Stale,
		ConsecutiveFailures:       s.ConsecutiveFailures,
		ErrorKind:                 s.ErrorKind,
		RetryInSeconds:            wholeSeconds(s.RetryIn),
		RateLimitActive:           s.RateLimitRemaining > 0,
		RateLimitRemainingSeconds: wholeSeconds(s.RateLimitRemaining),
	})
}

// wholeSeconds rounds a remaining time up, so that it reaches zero only
// when the time is over.
func wholeSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// Status describes the service as it is now. It reads the configuration and
// the credentials file but never contacts Geofox, and it does not wait for
// a fetch that is under way.
//
// The service is [Unavailable] if the configuration is invalid, the
// credentials are missing or Geofox refused them. It is [Degraded] if,
// outside the night window, someone watches the board and the data is
// stale, a fetch failed or Geofox asked for a pause. Otherwise it is
// [Healthy]: without consumers nothing is fetched, so old data is no fault.
func (s *Service) Status() Status {
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()

	now := time.Now()
	status := Status{
		Version:             s.version,
		Health:              Unavailable,
		Uptime:              now.Sub(s.started),
		LastSuccessfulFetch: st.lastUpdated,
		Stale:               true,
		ConsecutiveFailures: st.failures,
		ErrorKind:           st.errKind,
		RetryIn:             max(0, st.nextFetch.Sub(now)),
		RateLimitRemaining:  max(0, st.pauseUntil.Sub(now)),
	}
	if status.ErrorKind == "" {
		status.ErrorKind = errorKindNone
	}
	if !st.lastView.IsZero() {
		status.ConsumerIdle = Age{Seconds: ageSeconds(st.lastView, now), Known: true}
	}
	if !st.lastUpdated.IsZero() {
		status.DataAge = Age{Seconds: ageSeconds(st.lastUpdated, now), Known: true}
	}
	if credentials, err := geofox.LoadCredentials(s.credentialsPath, s.getenv); err == nil {
		status.CredentialsConfigured = credentials.User != "" && credentials.Password != ""
	}
	cfg, err := config.Load(s.configPath)
	if err != nil {
		return status
	}
	status.ConfigurationValid = true
	status.NightShutdown = cfg.NightShutdown.Active(now.In(s.loc))
	status.Stale = st.errText != "" || !status.DataAge.Known || isStale(cfg, status.DataAge)

	idleLimit := max(minConsumerIdle, 3*time.Duration(cfg.API.RefreshSeconds)*time.Second)
	watched := !st.lastView.IsZero() && now.Sub(st.lastView) < idleLimit
	troubled := status.Stale || status.RateLimitRemaining > 0 || st.failures > 0
	switch {
	case !status.CredentialsConfigured || st.errKind == errorKindAuthentication:
		status.Health = Unavailable
	case !status.NightShutdown && watched && troubled:
		status.Health = Degraded
	default:
		status.Health = Healthy
	}
	return status
}
