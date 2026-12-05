// Package webauth protects the web interface with a password and the device
// feed with a token.
//
// It hashes and verifies the web password, reads and writes the private
// web.env file that stores the access settings, and decides whether the
// Authorization header of a request grants access.
package webauth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// Username is the only user name the web interface accepts.
	Username = "hvv-anzeiger"

	// InitialPassword is the publicly documented password of a new
	// installation. It must be replaced before the web interface is used.
	InitialPassword = "hvv-anzeiger"

	algorithm  = "pbkdf2-sha256"
	iterations = 600_000
	saltSize   = 16

	// maxIterations bounds the work a stored hash can demand per login.
	maxIterations = 10_000_000

	minPasswordLength = 12
	tokenSize         = 32
)

// HashPassword returns a salted hash of password in the form
//
//	pbkdf2-sha256$600000$<salt>$<digest>
//
// where salt and digest are URL-safe base64 with padding. Each call uses a new
// random salt, so hashing the same password twice gives different results.
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltSize)
	rand.Read(salt) // never fails, see crypto/rand
	return hashWithSalt(password, salt, iterations)
}

// hashWithSalt encodes the PBKDF2-HMAC-SHA256 key of password.
func hashWithSalt(password string, salt []byte, iterations int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{
		algorithm,
		strconv.Itoa(iterations),
		base64.URLEncoding.EncodeToString(salt),
		base64.URLEncoding.EncodeToString(key),
	}, "$"), nil
}

// VerifyPassword reports whether password matches encoded, a hash in the form
// that [HashPassword] returns.
//
// The iteration count is taken from encoded, so hashes made with another
// count keep working. A hash that is malformed, names another algorithm or
// asks for more than ten million iterations matches no password.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != algorithm {
		return false
	}
	count, ok := parseIterations(parts[1])
	if !ok {
		return false
	}
	salt, err := decodeBase64(parts[2])
	if err != nil {
		return false
	}
	want, err := decodeBase64(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, count, sha256.Size)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// parseIterations parses a positive decimal iteration count of at most
// maxIterations.
func parseIterations(s string) (count int, ok bool) {
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	count, err := strconv.Atoi(s)
	if err != nil || count < 1 || count > maxIterations {
		return 0, false
	}
	return count, true
}

// decodeBase64 decodes URL-safe base64 with or without padding.
func decodeBase64(s string) ([]byte, error) {
	if strings.HasSuffix(s, "=") {
		return base64.URLEncoding.DecodeString(s)
	}
	return base64.RawURLEncoding.DecodeString(s)
}

// PolicyError reports why a new web password was rejected.
type PolicyError struct {
	// Message explains the rejection in German. It is meant to be shown to
	// the person who chose the password.
	Message string
}

func (e *PolicyError) Error() string { return e.Message }

// CheckPolicy returns nil if password may become the web password.
//
// Otherwise the returned error is a [*PolicyError]. A password is rejected if
// it is the [InitialPassword], has fewer than twelve characters, or contains a
// character that the web.env file or an Authorization header cannot carry.
func CheckPolicy(password string) error {
	switch {
	case password == InitialPassword:
		return &PolicyError{Message: "Ein individuelles Webpasswort statt des früheren Erstpassworts wählen"}
	case utf8.RuneCountInString(password) < minPasswordLength:
		return &PolicyError{Message: "Das Webpasswort muss mindestens 12 Zeichen enthalten"}
	case strings.ContainsAny(password, "\r\n\x00\"\\") || !utf8.ValidString(password):
		return &PolicyError{Message: "Das Webpasswort darf nicht leer sein oder Sonderzeichen für die Env-Datei enthalten"}
	}
	return nil
}

// NewToken returns a new random device token: 43 characters from the
// URL-safe base64 alphabet, carrying 256 bits of entropy.
func NewToken() string {
	raw := make([]byte, tokenSize)
	rand.Read(raw) // never fails, see crypto/rand
	return base64.RawURLEncoding.EncodeToString(raw)
}
