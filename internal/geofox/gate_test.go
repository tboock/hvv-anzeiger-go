package geofox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

// writeGateState stores a gate state relative to the current time.
func writeGateState(t *testing.T, path string, lastRequestAgo, retryIn time.Duration) {
	t.Helper()
	now := unixSeconds(time.Now())
	retryUntil := 0.0
	if retryIn != 0 {
		retryUntil = now + retryIn.Seconds()
	}
	content := fmt.Sprintf(`{"last_request_at":%f,"retry_until":%f}`, now-lastRequestAgo.Seconds(), retryUntil)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}
}

func readGateState(t *testing.T, path string) (lastRequest, retryUntil float64) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	var state struct {
		LastRequest float64 `json:"last_request_at"`
		RetryUntil  float64 `json:"retry_until"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("gate state %q is not valid JSON: %v", data, err)
	}
	return state.LastRequest, state.RetryUntil
}

func TestGateWaitsOnlyForTheRemainingInterval(t *testing.T) {
	tests := []struct {
		name           string
		lastRequestAgo time.Duration
		want           time.Duration
	}{
		{name: "a quarter of the interval has passed", lastRequestAgo: 250 * time.Millisecond, want: 750 * time.Millisecond},
		{name: "the interval has passed", lastRequestAgo: 2 * time.Second, want: 0},
		{name: "the stored time lies in the future", lastRequestAgo: -24 * time.Hour, want: time.Second},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gate.json")
			synctest.Test(t, func(t *testing.T) {
				writeGateState(t, path, test.lastRequestAgo, 0)
				gate := NewGate(path, time.Second)
				start := time.Now()

				if err := gate.enter(context.Background()); err != nil {
					t.Fatalf("enter() = %v, want nil", err)
				}
				gate.leave()

				if got := time.Since(start); (got - test.want).Abs() > time.Millisecond {
					t.Errorf("enter() waited %v, want %v", got, test.want)
				}
				lastRequest, _ := readGateState(t, path)
				if now := unixSeconds(time.Now()); lastRequest < now-0.001 || lastRequest > now {
					t.Errorf("stored last_request_at = %f, want the time of the request, %f", lastRequest, now)
				}
			})
		})
	}
}

func TestGateRefusesRequestsDuringAStoredPause(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	synctest.Test(t, func(t *testing.T) {
		writeGateState(t, path, time.Hour, 600*time.Second)
		gate := NewGate(path, time.Second)
		start := time.Now()

		for range 2 {
			err := gate.enter(context.Background())
			var postponed *postponedError
			if !errors.As(err, &postponed) {
				t.Fatalf("enter() = %v, want a *postponedError", err)
			}
			if postponed.retryAfter != 600*time.Second {
				t.Errorf("retryAfter = %v, want 10m0s", postponed.retryAfter)
			}
			if !strings.Contains(postponed.Error(), "10m0s") {
				t.Errorf("Error() = %q, want it to name the pause", postponed.Error())
			}
		}
		if waited := time.Since(start); waited != 0 {
			t.Errorf("refused requests took %v, want no waiting", waited)
		}

		// When the pause is over, requests pass again.
		time.Sleep(601 * time.Second)
		if err := gate.enter(context.Background()); err != nil {
			t.Fatalf("enter() after the pause = %v, want nil", err)
		}
		gate.leave()
	})
}

func TestGateReportsAtLeastOneSecondOfPause(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	synctest.Test(t, func(t *testing.T) {
		writeGateState(t, path, time.Hour, 200*time.Millisecond)
		err := NewGate(path, 0).enter(context.Background())
		var postponed *postponedError
		if !errors.As(err, &postponed) || postponed.retryAfter != time.Second {
			t.Errorf("enter() = %v, want a pause of 1s", err)
		}
	})
}

func TestGateReplacesUnusableState(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "empty", content: ""},
		{name: "truncated", content: "{"},
		{name: "array", content: "[]"},
		{name: "wrong type", content: `{"last_request_at":"bad","retry_until":99999999999}`},
		{name: "negative", content: `{"last_request_at":-5,"retry_until":-1}`},
		{name: "oversized", content: `{"last_request_at":1,"padding":"` + strings.Repeat("x", maxGateStateBytes) + `"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gate.json")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", path, err)
			}
			gate := NewGate(path, time.Hour)

			if err := gate.enter(context.Background()); err != nil {
				t.Fatalf("enter() = %v, want nil", err)
			}
			gate.leave()

			lastRequest, retryUntil := readGateState(t, path)
			if lastRequest <= 0 || retryUntil != 0 {
				t.Errorf("stored state = (%f, %f), want a fresh request time and no pause", lastRequest, retryUntil)
			}
		})
	}
}

func TestGateStoresPrivateStateAsJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "gate.json")
	gate := NewGate(path, 0)
	if err := gate.enter(context.Background()); err != nil {
		t.Fatalf("enter() = %v, want nil", err)
	}
	if err := gate.postpone(90 * time.Second); err != nil {
		t.Fatalf("postpone() = %v, want nil", err)
	}
	gate.leave()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	format := regexp.MustCompile(`^\{"last_request_at":\d+\.\d+,"retry_until":\d+\.\d+\}$`)
	if !format.Match(data) {
		t.Errorf("state file = %s, want it to match %s", data, format)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("state file mode = %v, want -rw-------", got)
	}
}

func TestFormatSeconds(t *testing.T) {
	tests := []struct {
		seconds float64
		want    string
	}{
		{seconds: 0, want: "0.0"},
		{seconds: 1764064992, want: "1764064992.0"},
		{seconds: 1764064992.5, want: "1764064992.5"},
	}
	for _, test := range tests {
		if got := formatSeconds(test.seconds); got != test.want {
			t.Errorf("formatSeconds(%v) = %q, want %q", test.seconds, got, test.want)
		}
	}
}

func TestGatePostponeNeverShortensAPause(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	synctest.Test(t, func(t *testing.T) {
		gate := NewGate(path, 0)
		if err := gate.enter(context.Background()); err != nil {
			t.Fatalf("enter() = %v, want nil", err)
		}
		now := unixSeconds(time.Now())
		for _, pause := range []time.Duration{600 * time.Second, 30 * time.Second} {
			if err := gate.postpone(pause); err != nil {
				t.Fatalf("postpone(%v) = %v, want nil", pause, err)
			}
		}
		gate.leave()

		if _, retryUntil := readGateState(t, path); retryUntil != now+600 {
			t.Errorf("stored retry_until = %f, want %f", retryUntil, now+600)
		}
	})
}

func TestGateAdmitsOneRequestAtATime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate.json")
	synctest.Test(t, func(t *testing.T) {
		gate := NewGate(path, 0)
		if err := gate.enter(context.Background()); err != nil {
			t.Fatalf("first enter() = %v, want nil", err)
		}
		entered := make(chan error, 1)
		go func() { entered <- gate.enter(context.Background()) }()

		synctest.Wait()
		select {
		case err := <-entered:
			t.Fatalf("second enter() returned %v while the first request was in flight", err)
		default:
		}

		gate.leave()
		if err := <-entered; err != nil {
			t.Fatalf("second enter() = %v, want nil", err)
		}
		gate.leave()
	})
}

func TestGateStopsWaitingWhenTheContextEnds(t *testing.T) {
	t.Run("while another request is in flight", func(t *testing.T) {
		gate := newGate(t)
		if err := gate.enter(context.Background()); err != nil {
			t.Fatalf("enter() = %v, want nil", err)
		}
		defer gate.leave()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := gate.enter(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("enter(canceled) = %v, want context.Canceled", err)
		}
	})
	t.Run("while pacing", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "gate.json")
		synctest.Test(t, func(t *testing.T) {
			writeGateState(t, path, 0, 0)
			gate := NewGate(path, time.Minute)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()

			if err := gate.enter(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("enter() = %v, want context.DeadlineExceeded", err)
			}
			// The failed attempt must not keep the gate.
			time.Sleep(time.Minute)
			if err := gate.enter(context.Background()); err != nil {
				t.Fatalf("enter() after the interval = %v, want nil", err)
			}
			gate.leave()
		})
	})
}

func TestGateFailsWithoutAUsableFile(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
	}
	tests := []struct {
		name string
		path string
		want error
	}{
		{name: "state path is a directory", path: dir, want: atomicfile.ErrNotRegular},
		{name: "parent is a file", path: filepath.Join(blocker, "gate.json"), want: fs.ErrNotExist},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			gate := NewGate(test.path, 0)
			err := gate.enter(context.Background())
			if err == nil {
				gate.leave()
				t.Fatalf("enter() = nil, want an error")
			}
			if test.want == atomicfile.ErrNotRegular && !errors.Is(err, test.want) {
				t.Errorf("enter() = %v, want %v", err, test.want)
			}
			// The gate is free again: a second attempt fails the same way
			// instead of blocking.
			if err := gate.enter(context.Background()); err == nil {
				gate.leave()
				t.Errorf("second enter() = nil, want an error")
			}
		})
	}
}

func TestGateFailsIfTheRequestCannotBeRecorded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("os.Mkdir(%q) = %v", dir, err)
	}
	path := filepath.Join(dir, "gate.json")
	if err := os.WriteFile(path, []byte(`{"last_request_at":1.0,"retry_until":0.0}`), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("os.Chmod(%q) = %v", dir, err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	gate := NewGate(path, 0)

	err := gate.enter(context.Background())

	if err == nil {
		gate.leave()
		t.Fatal("enter() = nil, want an error because the state file cannot be replaced")
	}
	if lastRequest, _ := readGateState(t, path); lastRequest != 1 {
		t.Errorf("stored last_request_at = %f, want the old state untouched", lastRequest)
	}
}

// newGate returns a gate with its own state file that does not pace.
func newGate(t *testing.T) *Gate {
	t.Helper()
	return NewGate(filepath.Join(t.TempDir(), "gate.json"), 0)
}
