package webauth

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// basicHeader returns the Authorization header value for user and password.
func basicHeader(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// fastAuthenticator returns an Authenticator for password whose expensive
// work is cut down, together with a counter of the password checks that were
// not answered from memory.
func fastAuthenticator(t *testing.T, password, path string) (*Authenticator, *atomic.Int64) {
	t.Helper()
	a := NewAuthenticator(Settings{PasswordHash: fastHash(t, password)}, path)
	checks := new(atomic.Int64)
	a.check = func(password, encoded string) bool {
		checks.Add(1)
		return VerifyPassword(password, encoded)
	}
	a.hash = func(password string) (string, error) {
		return hashWithSalt(password, []byte("another 16b salt"), 1000)
	}
	return a, checks
}

func TestBasic(t *testing.T) {
	c := loadCases(t)
	a := NewAuthenticator(Settings{PasswordHash: c.BasicHash}, "")

	for _, test := range c.Basic {
		if got := a.Basic(test.Header); got != test.Authorized {
			t.Errorf("%s: Basic(%q) = %t, want %t", test.Name, test.Header, got, test.Authorized)
		}
	}
	// The verdicts must not depend on what was accepted before.
	for _, test := range c.Basic {
		if got := a.Basic(test.Header); got != test.Authorized {
			t.Errorf("%s: second Basic(%q) = %t, want %t", test.Name, test.Header, got, test.Authorized)
		}
	}
}

func TestDevice(t *testing.T) {
	for _, test := range loadCases(t).Device {
		a := NewAuthenticator(Settings{DeviceToken: test.Token}, "")

		if got := a.Device(test.Header); got != test.Authorized {
			t.Errorf("%s: Device(%q) with token %q = %t, want %t",
				test.Name, test.Header, test.Token, got, test.Authorized)
		}
	}
}

func TestDeviceComparesNonASCIITokens(t *testing.T) {
	// A token outside ASCII gets a verdict like any other.
	a := NewAuthenticator(Settings{DeviceToken: "tökén"}, "")

	if !a.Device("Bearer tökén") {
		t.Error(`Device("Bearer tökén") = false, want true for the configured token`)
	}
	if a.Device("Bearer tökèn") {
		t.Error(`Device("Bearer tökèn") = true, want false`)
	}
	if a.Device("Bearer t\xffk\xffn") {
		t.Error(`Device() with invalid UTF-8 = true, want false`)
	}
}

func TestOpenWithoutPasswordHash(t *testing.T) {
	open := NewAuthenticator(Settings{DeviceToken: "device-token"}, "")
	if !open.Open() {
		t.Error("Open() = false, want true without a password hash")
	}
	for _, header := range []string{"", "Basic !!!!", basicHeader(Username, "anything")} {
		if !open.Basic(header) {
			t.Errorf("Basic(%q) = false, want true while the web interface is open", header)
		}
	}
	if open.UsesInitialPassword() {
		t.Error("UsesInitialPassword() = true, want false without a password hash")
	}
	if open.Device("") {
		t.Error(`Device("") = true, want false: the device feed is never open`)
	}

	protected := NewAuthenticator(Settings{PasswordHash: fastHash(t, "secret-password")}, "")
	if protected.Open() {
		t.Error("Open() = true, want false with a password hash")
	}
}

func TestSettingsAccessors(t *testing.T) {
	a := NewAuthenticator(Settings{PasswordHash: "hash", MustChange: true, DeviceToken: "device-token"}, "")

	if !a.MustChange() {
		t.Error("MustChange() = false, want true")
	}
	if got, want := a.DeviceToken(), "device-token"; got != want {
		t.Errorf("DeviceToken() = %q, want %q", got, want)
	}
}

func TestUsesInitialPassword(t *testing.T) {
	tests := []struct {
		password string
		want     bool
	}{
		{password: InitialPassword, want: true},
		{password: "an individual password", want: false},
	}
	for _, test := range tests {
		a := NewAuthenticator(Settings{PasswordHash: fastHash(t, test.password)}, "")

		if got := a.UsesInitialPassword(); got != test.want {
			t.Errorf("UsesInitialPassword() with the password %q = %t, want %t", test.password, got, test.want)
		}
	}
}

func TestBasicRemembersOnlyAcceptedPassword(t *testing.T) {
	const password = "secret-password"
	a, checks := fastAuthenticator(t, password, "")
	right, wrong := basicHeader(Username, password), basicHeader(Username, "wrong-password")

	for range 5 {
		if !a.Basic(right) {
			t.Fatal("Basic() = false for the web password, want true")
		}
	}
	if got := checks.Load(); got != 1 {
		t.Errorf("five logins with the web password ran %d full checks, want 1", got)
	}

	for range 3 {
		if a.Basic(wrong) {
			t.Fatal("Basic() = true for a wrong password, want false")
		}
	}
	if got := checks.Load(); got != 4 {
		t.Errorf("three wrong logins raised the full checks to %d, want 4: a rejection is never remembered", got)
	}

	if !a.Basic(right) {
		t.Fatal("Basic() = false for the web password after wrong logins, want true")
	}
	if got := checks.Load(); got != 4 {
		t.Errorf("full checks after another login with the web password = %d, want 4: wrong logins must not evict it", got)
	}
}

func TestBasicSharesOneCheckBetweenSimultaneousLogins(t *testing.T) {
	const password = "secret-password"
	a, checks := fastAuthenticator(t, password, "")
	header := basicHeader(Username, password)

	var rejected atomic.Int64
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if !a.Basic(header) {
				rejected.Add(1)
			}
		})
	}
	wg.Wait()

	if got := rejected.Load(); got != 0 {
		t.Errorf("%d of 16 simultaneous logins with the web password were rejected, want 0", got)
	}
	if got := checks.Load(); got != 1 {
		t.Errorf("16 simultaneous logins ran %d full checks, want 1", got)
	}
}

func TestBasicChecksOnePasswordAtATime(t *testing.T) {
	a := NewAuthenticator(Settings{PasswordHash: fastHash(t, "secret-password")}, "")
	var running, most atomic.Int64
	a.check = func(password, encoded string) bool {
		now := running.Add(1)
		for {
			seen := most.Load()
			if now <= seen || most.CompareAndSwap(seen, now) {
				break
			}
		}
		time.Sleep(time.Millisecond) // give other logins the chance to overlap
		running.Add(-1)
		return false
	}

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			a.Basic(basicHeader(Username, strings.Repeat("x", i+1)))
		})
	}
	wg.Wait()

	if got := most.Load(); got != 1 {
		t.Errorf("up to %d wrong passwords were checked at the same time, want 1", got)
	}
}

func TestSetPassword(t *testing.T) {
	t.Parallel() // slow: hashes and verifies with the production iteration count
	path := filepath.Join(t.TempDir(), "var", "web.env")
	a := NewAuthenticator(Settings{
		PasswordHash: fastHash(t, InitialPassword),
		MustChange:   true,
		DeviceToken:  "device-token",
	}, path)
	const password = "a-new-web-password"

	if err := a.SetPassword(password); err != nil {
		t.Fatalf("SetPassword(%q) = %v, want nil", password, err)
	}

	if a.MustChange() {
		t.Error("MustChange() after SetPassword = true, want false")
	}
	if !a.Basic(basicHeader(Username, password)) {
		t.Error("Basic() with the new password = false, want true")
	}
	if a.Basic(basicHeader(Username, InitialPassword)) {
		t.Error("Basic() with the previous password = true, want false")
	}
	if got, want := a.DeviceToken(), "device-token"; got != want {
		t.Errorf("DeviceToken() after SetPassword = %q, want %q", got, want)
	}

	saved, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings(%q) = %v, want nil", path, err)
	}
	if !strings.HasPrefix(saved.PasswordHash, "pbkdf2-sha256$600000$") {
		t.Errorf("saved password hash = %q, want a hash with the production iteration count", saved.PasswordHash)
	}
	saved.PasswordHash = ""
	if diff := cmp.Diff(Settings{DeviceToken: "device-token"}, saved); diff != "" {
		t.Errorf("saved settings besides the hash (-want +got):\n%s", diff)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("os.Stat(%q) = %v", path, err)
	}
	if got, want := info.Mode().Perm(), fs.FileMode(0o600); got != want {
		t.Errorf("mode of %s = %v, want %v", path, got, want)
	}

	// The saved file must let a restarted process accept the new password.
	restarted := NewAuthenticator(mustLoad(t, path), path)
	if !restarted.Basic(basicHeader(Username, password)) {
		t.Error("Basic() with the new password after reloading web.env = false, want true")
	}
}

// mustLoad returns the settings stored at path.
func mustLoad(t *testing.T, path string) Settings {
	t.Helper()
	settings, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("LoadSettings(%q) = %v, want nil", path, err)
	}
	return settings
}

func TestSetPasswordForgetsRememberedPassword(t *testing.T) {
	const previous = "previous-password"
	a, _ := fastAuthenticator(t, previous, filepath.Join(t.TempDir(), "web.env"))
	header := basicHeader(Username, previous)
	if !a.Basic(header) {
		t.Fatal("Basic() = false for the web password, want true")
	}

	if err := a.SetPassword("a-new-web-password"); err != nil {
		t.Fatalf("SetPassword() = %v, want nil", err)
	}

	if a.Basic(header) {
		t.Error("Basic() with the remembered previous password = true, want false after SetPassword")
	}
	if !a.Basic(basicHeader(Username, "a-new-web-password")) {
		t.Error("Basic() with the new password = false, want true")
	}
}

// TestSetPasswordWritesFile checks the exact file after a password change,
// including the ways a device token is picked up from an existing file.
func TestSetPasswordWritesFile(t *testing.T) {
	for _, test := range loadCases(t).Saved {
		t.Run(test.Name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "web.env")
			if test.ExistingBase64 != nil {
				if err := os.WriteFile(path, decode(t, *test.ExistingBase64), 0o600); err != nil {
					t.Fatalf("os.WriteFile(%q) = %v", path, err)
				}
			}
			a, _ := fastAuthenticator(t, "previous-password", path)
			a.settings.DeviceToken = test.MemoryToken
			a.settings.MustChange = true

			if err := a.SetPassword(test.Password); err != nil {
				t.Fatalf("SetPassword(%q) = %v, want nil", test.Password, err)
			}

			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", path, err)
			}
			// The salt is random; compare everything but the hash itself.
			hash := mustLoad(t, path).PasswordHash
			if !VerifyPassword(test.Password, hash) {
				t.Errorf("saved hash %q does not match the new password %q", hash, test.Password)
			}
			got := strings.Replace(string(written), hash, test.Encoded, 1)
			if diff := cmp.Diff(test.File, got); diff != "" {
				t.Errorf("web.env after SetPassword(%q) differs (-want +got):\n%s", test.Password, diff)
			}
			if got := a.DeviceToken(); got != test.MemoryToken {
				t.Errorf("DeviceToken() after SetPassword = %q, want it unchanged at %q", got, test.MemoryToken)
			}
		})
	}
}

func TestSetPasswordRejectsPolicyViolations(t *testing.T) {
	const previous = "previous-password"
	path := filepath.Join(t.TempDir(), "web.env")
	a, _ := fastAuthenticator(t, previous, path)
	a.settings.MustChange = true

	for _, test := range loadCases(t).Policy {
		if test.Message == nil {
			continue
		}
		err := a.SetPassword(test.Password)

		var policy *PolicyError
		if !errors.As(err, &policy) || policy.Message != *test.Message {
			t.Errorf("SetPassword(%q) = %v, want a *PolicyError with message %q", test.Password, err, *test.Message)
		}
	}

	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("os.Stat(%q) = %v, want no file after rejected passwords", path, err)
	}
	if !a.MustChange() {
		t.Error("MustChange() after rejected passwords = false, want it unchanged")
	}
	if !a.Basic(basicHeader(Username, previous)) {
		t.Error("Basic() with the previous password after rejected passwords = false, want true")
	}
}

func TestSetPasswordKeepsPreviousPasswordWhenNothingIsSaved(t *testing.T) {
	const previous = "previous-password"
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", blocker, err)
	}
	oversized := filepath.Join(dir, "oversized.env")
	if err := os.WriteFile(oversized, []byte(strings.Repeat("#", maxSettingsChars+1)), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", oversized, err)
	}

	tests := []struct {
		name      string
		path      string
		token     string
		failingAt string // "hash" makes the hashing itself fail
	}{
		{name: "file cannot be written", path: filepath.Join(blocker, "web.env"), token: "device-token"},
		{name: "existing file cannot be searched for a token", path: oversized},
		{name: "password cannot be hashed", path: filepath.Join(dir, "web.env"), failingAt: "hash"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a, _ := fastAuthenticator(t, previous, test.path)
			a.settings.DeviceToken = test.token
			a.settings.MustChange = true
			if test.failingAt == "hash" {
				a.hash = func(string) (string, error) { return "", errors.New("no entropy") }
			}

			err := a.SetPassword("a-new-web-password")

			var policy *PolicyError
			if err == nil || errors.As(err, &policy) {
				t.Errorf("SetPassword() = %v, want an error that is not a *PolicyError", err)
			}
			if !a.MustChange() {
				t.Error("MustChange() after failed SetPassword = false, want it unchanged")
			}
			if !a.Basic(basicHeader(Username, previous)) {
				t.Error("Basic() with the previous password after failed SetPassword = false, want true")
			}
			if a.Basic(basicHeader(Username, "a-new-web-password")) {
				t.Error("Basic() with the unsaved new password = true, want false")
			}
		})
	}
}

func TestSetPasswordDoesNotRememberPasswordForReplacedHash(t *testing.T) {
	// A login with the previous password is being checked while the password
	// changes. Whatever the verdict, the previous password must not be
	// remembered for the new hash.
	const previous = "previous-password"
	a, _ := fastAuthenticator(t, previous, filepath.Join(t.TempDir(), "web.env"))
	checking, changed := make(chan struct{}), make(chan struct{})
	a.check = func(password, encoded string) bool {
		close(checking)
		<-changed
		return VerifyPassword(password, encoded)
	}

	verdict := make(chan bool)
	go func() { verdict <- a.Basic(basicHeader(Username, previous)) }()
	<-checking
	// SetPassword waits for the running check before it hashes, so only
	// publish the new hash by hand here, the way SetPassword does.
	a.mu.Lock()
	a.settings.PasswordHash = fastHash(t, "a-new-web-password")
	a.accepted = nil
	a.mu.Unlock()
	close(changed)
	<-verdict

	a.check = VerifyPassword
	if a.Basic(basicHeader(Username, previous)) {
		t.Error("Basic() with the previous password after the change = true, want false")
	}
}

func TestConcurrentUse(t *testing.T) {
	// Run with the race detector: logins, accessors and password changes
	// happen at the same time.
	const first, second = "the-first-password", "the-second-password"
	a, _ := fastAuthenticator(t, first, filepath.Join(t.TempDir(), "web.env"))
	a.settings.DeviceToken = "device-token"

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				a.Basic(basicHeader(Username, first))
				a.Basic(basicHeader(Username, second))
				a.Device("Bearer device-token")
				a.MustChange()
				a.Open()
				a.UsesInitialPassword()
			}
		})
	}
	var failed atomic.Int64
	wg.Go(func() {
		for _, password := range []string{second, first, second} {
			if err := a.SetPassword(password); err != nil {
				failed.Add(1)
			}
		}
	})
	wg.Wait()

	if got := failed.Load(); got != 0 {
		t.Errorf("%d of 3 password changes failed, want 0", got)
	}
	if !a.Basic(basicHeader(Username, second)) {
		t.Error("Basic() with the last password set = false, want true")
	}
	if a.Basic(basicHeader(Username, first)) {
		t.Error("Basic() with an earlier password = true, want false")
	}
}

func BenchmarkBasic(b *testing.B) {
	const password = "correct horse battery staple"
	hash, err := HashPassword(password)
	if err != nil {
		b.Fatalf("HashPassword() = %v", err)
	}

	b.Run("remembered password", func(b *testing.B) {
		a := NewAuthenticator(Settings{PasswordHash: hash}, "")
		header := basicHeader(Username, password)
		if !a.Basic(header) {
			b.Fatal("Basic() = false for the web password, want true")
		}
		for b.Loop() {
			a.Basic(header)
		}
	})
	b.Run("wrong password", func(b *testing.B) {
		a := NewAuthenticator(Settings{PasswordHash: hash}, "")
		header := basicHeader(Username, "a wrong password")
		for b.Loop() {
			a.Basic(header)
		}
	})
}
