package geofox

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

// DefaultMinInterval is the pause to keep between two Geofox requests.
const DefaultMinInterval = 1050 * time.Millisecond

// maxGateStateBytes bounds the state file. A larger file is not ours.
const maxGateStateBytes = 4096

// A Gate paces all Geofox requests of a process and remembers a pause that
// Geofox asked for.
//
// It lets one request through at a time, keeps a minimum interval between
// two requests and refuses requests while a Retry-After pause lasts. The
// time of the last request and the end of the pause are stored in a file, so
// that a restart neither bursts nor forgets the pause. Deleting the file
// clears both.
//
// A Gate is safe for concurrent use and must be created with [NewGate]. All
// clients of a process should share one Gate.
type Gate struct {
	path     string
	interval time.Duration
	// slot holds a token while a request is in flight. Its owner alone
	// reads and writes state.
	slot  chan struct{}
	state gateState
}

// gateState is the content of the state file, in Unix seconds.
type gateState struct {
	lastRequest float64
	retryUntil  float64
}

// NewGate returns a gate that stores its state at path and keeps
// minInterval between two requests. Production code passes
// [DefaultMinInterval].
func NewGate(path string, minInterval time.Duration) *Gate {
	return &Gate{path: path, interval: minInterval, slot: make(chan struct{}, 1)}
}

// A postponedError reports that a stored pause forbids a request for now.
type postponedError struct {
	retryAfter time.Duration
}

func (e *postponedError) Error() string {
	return "requests are postponed for " + e.retryAfter.String()
}

// enter waits until the caller may send a request and records the request.
// On success the caller owns the gate until it calls leave.
//
// enter returns a *postponedError without waiting if a stored pause is in
// effect, the context's error if ctx ends first, and a file error if the
// state cannot be read or stored; no request may be sent in these cases.
func (g *Gate) enter(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case g.slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := g.admit(ctx); err != nil {
		<-g.slot
		return err
	}
	return nil
}

// leave ends the request started by a successful enter.
func (g *Gate) leave() {
	<-g.slot
}

func (g *Gate) admit(ctx context.Context) error {
	state, err := g.load()
	if err != nil {
		return err
	}
	// A timestamp from the future, as after a clock correction, must not
	// delay requests by more than one interval.
	state.lastRequest = math.Min(state.lastRequest, unixSeconds(time.Now()))
	for {
		now := unixSeconds(time.Now())
		if state.retryUntil > now {
			wait := math.Max(1, math.Ceil(state.retryUntil-now))
			return &postponedError{retryAfter: time.Duration(wait) * time.Second}
		}
		next := state.lastRequest + g.interval.Seconds()
		if next <= now {
			break
		}
		if err := sleep(ctx, time.Duration(math.Ceil((next-now)*float64(time.Second)))); err != nil {
			return err
		}
	}
	state.lastRequest = unixSeconds(time.Now())
	if err := g.store(state); err != nil {
		return err
	}
	g.state = state
	return nil
}

// postpone forbids requests for at least d from now. Only the owner of the
// gate may call it, between enter and leave.
func (g *Gate) postpone(d time.Duration) error {
	g.state.retryUntil = math.Max(g.state.retryUntil, unixSeconds(time.Now())+d.Seconds())
	return g.store(g.state)
}

// load reads the state file. A missing or unreadable content counts as no
// state; only a failure to access the file is an error.
func (g *Gate) load() (gateState, error) {
	var state gateState
	data, err := atomicfile.ReadLimited(g.path, maxGateStateBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, atomicfile.ErrTooLarge):
		return state, nil
	case err != nil:
		return state, err
	}
	var stored struct {
		LastRequest float64 `json:"last_request_at"`
		RetryUntil  float64 `json:"retry_until"`
	}
	if err := json.Unmarshal(data, &stored); err != nil {
		return state, nil
	}
	state.lastRequest = math.Max(0, stored.LastRequest)
	state.retryUntil = math.Max(0, stored.RetryUntil)
	return state, nil
}

func (g *Gate) store(state gateState) error {
	content := `{"last_request_at":` + formatSeconds(state.lastRequest) +
		`,"retry_until":` + formatSeconds(state.retryUntil) + `}`
	return atomicfile.Write(g.path, []byte(content))
}

// formatSeconds writes v the way the state file always has: as a decimal
// number with a fractional part.
func formatSeconds(v float64) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func unixSeconds(t time.Time) float64 {
	return float64(t.UnixNano()) / float64(time.Second)
}

// sleep pauses for d or until ctx ends, whichever comes first.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
