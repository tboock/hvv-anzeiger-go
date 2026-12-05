package webauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"sync"
	"unicode/utf8"
)

// An Authenticator decides whether a request may use the web interface or the
// device feed, and replaces the web password.
//
// Verifying a password is deliberately expensive. An Authenticator therefore
// remembers a keyed digest of the last password it accepted, never the
// password itself, and accepts the same password again without repeating the
// work. Wrong passwords always cost the full work and are checked one at a
// time, so a burst of bad logins occupies one processor core at most.
//
// An Authenticator is safe for concurrent use by multiple goroutines.
type Authenticator struct {
	path string // the web.env file

	// digestKey keys the digests of accepted passwords. It exists only in
	// this process, so a digest is useless outside of it.
	digestKey [sha256.Size]byte

	// check and hash are VerifyPassword and HashPassword. Tests replace
	// them to observe and to shorten the expensive work.
	check func(password, encoded string) bool
	hash  func(password string) (string, error)

	// derivation serializes the expensive password checks and hashes. It is
	// acquired before mu when both are held.
	derivation sync.Mutex

	mu       sync.RWMutex // guards the fields below
	settings Settings
	// accepted is the digest of the last password that matched
	// settings.PasswordHash, or nil.
	accepted []byte
}

// NewAuthenticator returns an Authenticator that starts with the given
// settings and saves a new web password to the web.env file at path.
func NewAuthenticator(s Settings, path string) *Authenticator {
	a := &Authenticator{path: path, check: VerifyPassword, hash: HashPassword, settings: s}
	rand.Read(a.digestKey[:]) // never fails, see crypto/rand
	return a
}

// Open reports whether the web interface is open to everyone because no
// password hash is configured. The caller must make sure that an open web
// interface is reachable from the local machine only.
func (a *Authenticator) Open() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings.PasswordHash == ""
}

// MustChange reports whether the web password has to be replaced with
// [Authenticator.SetPassword] before the web interface can be used.
func (a *Authenticator) MustChange() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings.MustChange
}

// DeviceToken returns the token that [Authenticator.Device] accepts, or "" if
// the device feed is closed.
func (a *Authenticator) DeviceToken() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.settings.DeviceToken
}

// UsesInitialPassword reports whether the web password is still the publicly
// documented [InitialPassword].
func (a *Authenticator) UsesInitialPassword() bool {
	return !a.Open() && a.verify(InitialPassword)
}

// Basic reports whether authorization, the value of an Authorization header,
// carries HTTP Basic credentials for [Username] with the web password. It
// always reports true while the web interface is open, see
// [Authenticator.Open].
func (a *Authenticator) Basic(authorization string) bool {
	if a.Open() {
		return true
	}
	password, ok := basicPassword(authorization)
	return ok && a.verify(password)
}

// basicPassword extracts the password from Basic credentials for Username.
func basicPassword(authorization string) (password string, ok bool) {
	encoded, found := strings.CutPrefix(authorization, "Basic ")
	// The decoder would skip line breaks; they are not part of base64.
	if !found || strings.ContainsAny(encoded, "\r\n") {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !utf8.Valid(decoded) {
		return "", false
	}
	user, password, found := strings.Cut(string(decoded), ":")
	if !found || user != Username {
		return "", false
	}
	return password, true
}

// Device reports whether authorization, the value of an Authorization header,
// carries the device token as a Bearer token. It reports false while no
// device token is configured.
func (a *Authenticator) Device(authorization string) bool {
	token := a.DeviceToken()
	supplied, found := strings.CutPrefix(authorization, "Bearer ")
	if token == "" || !found || supplied == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(supplied), []byte(token)) == 1
}

// verify reports whether password is the web password. The caller has
// checked that a password hash is configured.
func (a *Authenticator) verify(password string) bool {
	if a.remembered(password) {
		return true
	}

	a.derivation.Lock()
	defer a.derivation.Unlock()
	// Another request may have verified the same password while this one
	// waited for its turn.
	if a.remembered(password) {
		return true
	}
	a.mu.RLock()
	hash := a.settings.PasswordHash
	a.mu.RUnlock()
	if !a.check(password, hash) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Do not remember a password for a hash that was replaced meanwhile.
	if a.settings.PasswordHash == hash {
		a.accepted = a.digest(hash, password)
	}
	return true
}

// remembered reports whether password is the last password that matched the
// current password hash.
func (a *Authenticator) remembered(password string) bool {
	a.mu.RLock()
	hash, accepted := a.settings.PasswordHash, a.accepted
	a.mu.RUnlock()
	return accepted != nil && hmac.Equal(a.digest(hash, password), accepted)
}

// digest returns a keyed digest that identifies password as the match for
// hash without revealing either.
func (a *Authenticator) digest(hash, password string) []byte {
	mac := hmac.New(sha256.New, a.digestKey[:])
	// The length keeps the boundary between hash and password unambiguous.
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(hash)))
	mac.Write(length[:])
	mac.Write([]byte(hash))
	mac.Write([]byte(password))
	return mac.Sum(nil)
}

// SetPassword makes password the web password and clears the obligation to
// change it. The new password is stored in the web.env file before it takes
// effect, so it survives a restart; the previous password stops working at
// once.
//
// If password violates the policy of [CheckPolicy], SetPassword returns a
// [*PolicyError] and changes nothing. Any other error means that the file
// could not be written; the previous password then stays in effect.
//
// The device token is kept. If none is in use, a token found in the existing
// file is carried over to the new file, but stays inactive until the settings
// are loaded again.
func (a *Authenticator) SetPassword(password string) error {
	if err := CheckPolicy(password); err != nil {
		return err
	}
	a.derivation.Lock()
	hash, err := a.hash(password)
	a.derivation.Unlock()
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	token := a.settings.DeviceToken
	if token == "" {
		if token, err = storedDeviceToken(a.path); err != nil {
			return err
		}
	}
	saved := Settings{PasswordHash: hash, DeviceToken: token}
	if err := saved.Save(a.path); err != nil {
		return err
	}
	a.settings.PasswordHash = hash
	a.settings.MustChange = false
	a.accepted = nil
	return nil
}
