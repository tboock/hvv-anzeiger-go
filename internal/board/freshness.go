package board

import (
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// maxBackoff bounds the pause between fetches after repeated failures,
// unless Geofox itself asks for a longer one.
const maxBackoff = 300 * time.Second

// refreshDelay returns how long to wait before the next fetch.
//
// Without failures that is the configured refresh interval. Each consecutive
// failure doubles it, up to five times and up to maxBackoff; a pause that
// Geofox asked for extends it further.
func refreshDelay(refreshSeconds, failures int, retryAfter time.Duration) time.Duration {
	refresh := time.Duration(refreshSeconds) * time.Second
	if failures <= 0 {
		return refresh
	}
	return max(min(maxBackoff, refresh<<min(failures, 5)), retryAfter)
}

// isStale reports whether data of the given age is older than a healthy
// service would show: two refresh intervals, or the maximum age if that is
// shorter. Data of unknown age is not stale by this rule.
func isStale(cfg *config.Config, age Age) bool {
	return age.Known && age.Seconds >= min(cfg.API.RefreshSeconds*2, cfg.API.MaxStaleAgeMinutes*60)
}

// visibleDepartures returns the departures that may still be shown: all of
// them while the data is fresh, and none once stale data has reached the
// maximum age or has no known age at all.
func visibleDepartures(departures []geofox.Departure, now, lastUpdated time.Time, stale bool, maxStaleAgeMinutes int) []geofox.Departure {
	if !stale {
		return departures
	}
	if lastUpdated.IsZero() || now.Sub(lastUpdated) >= time.Duration(maxStaleAgeMinutes)*time.Minute {
		return nil
	}
	return departures
}
