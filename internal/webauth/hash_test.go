package webauth

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

func TestHashWithSalt(t *testing.T) {
	for _, vector := range loadCases(t).Hashes {
		t.Run(fmt.Sprintf("%q with %d iterations", vector.Password, vector.Iterations), func(t *testing.T) {
			t.Parallel() // the vectors with the production iteration count are slow
			salt := decode(t, vector.SaltBase64)

			got, err := hashWithSalt(vector.Password, salt, vector.Iterations)
			if err != nil {
				t.Fatalf("hashWithSalt(%q, %x, %d) = %v, want nil", vector.Password, salt, vector.Iterations, err)
			}
			if got != vector.Encoded {
				t.Errorf("hashWithSalt(%q, %x, %d) = %q, want %q",
					vector.Password, salt, vector.Iterations, got, vector.Encoded)
			}
		})
	}
}

// TestVerifyPassword includes other spellings of a valid hash, such as an
// iteration count with a sign or a digest in the standard base64 alphabet:
// only the spelling that HashPassword produces is accepted.
func TestVerifyPassword(t *testing.T) {
	c := loadCases(t)

	for _, vector := range c.Hashes {
		if vector.Iterations == iterations {
			// Slow, and covered: TestHashWithSalt derives the same
			// string and TestHashPassword verifies such a hash.
			continue
		}
		if !VerifyPassword(vector.Password, vector.Encoded) {
			t.Errorf("VerifyPassword(%q, %q) = false, want true", vector.Password, vector.Encoded)
		}
	}
	for _, test := range c.Verify {
		if got := VerifyPassword(test.Password, test.Encoded); got != test.Valid {
			t.Errorf("%s: VerifyPassword(%q, %q) = %t, want %t",
				test.Name, test.Password, test.Encoded, got, test.Valid)
		}
	}
}

func TestVerifyPasswordBoundsIterations(t *testing.T) {
	// parts are the algorithm, the iteration count, the salt and the digest.
	parts := strings.Split(fastHash(t, "secret-password"), "$")
	saltAndDigest := parts[2] + "$" + parts[3]

	tests := []struct {
		name       string
		iterations string
	}{
		{name: "one above the limit", iterations: "10000001"},
		{name: "far above the limit", iterations: "2000000000"},
		{name: "beyond the integer range", iterations: "99999999999999999999999999"},
	}
	for _, test := range tests {
		encoded := algorithm + "$" + test.iterations + "$" + saltAndDigest
		if VerifyPassword("secret-password", encoded) {
			t.Errorf("%s: VerifyPassword(%q) = true, want false", test.name, encoded)
		}
	}
}

func TestHashPassword(t *testing.T) {
	t.Parallel() // slow: uses the production iteration count
	const password = "correct horse battery staple"

	first, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword(%q) = %v, want nil", password, err)
	}
	second, err := HashPassword(password)
	if err != nil {
		t.Fatalf("second HashPassword(%q) = %v, want nil", password, err)
	}

	form := regexp.MustCompile(`^pbkdf2-sha256\$600000\$[A-Za-z0-9_-]{22}==\$[A-Za-z0-9_-]{43}=$`)
	if !form.MatchString(first) {
		t.Errorf("HashPassword(%q) = %q, want the form %s", password, first, form)
	}
	if first == second {
		t.Errorf("HashPassword(%q) returned %q twice, want a new salt for every call", password, first)
	}
	if !VerifyPassword(password, first) {
		t.Errorf("VerifyPassword(%q, %q) = false, want true", password, first)
	}
}

func TestCheckPolicy(t *testing.T) {
	for _, test := range loadCases(t).Policy {
		err := CheckPolicy(test.Password)

		if test.Message == nil {
			if err != nil {
				t.Errorf("CheckPolicy(%q) = %v, want nil", test.Password, err)
			}
			continue
		}
		var policy *PolicyError
		if !errors.As(err, &policy) {
			t.Errorf("CheckPolicy(%q) = %v, want a *PolicyError with message %q", test.Password, err, *test.Message)
			continue
		}
		if policy.Message != *test.Message || err.Error() != *test.Message {
			t.Errorf("CheckPolicy(%q) = %q, want %q", test.Password, err, *test.Message)
		}
	}
}

func TestCheckPolicyRejectsInvalidUTF8(t *testing.T) {
	// Such a password could never be sent in an Authorization header.
	const password = "long enough but \xff broken"

	var policy *PolicyError
	if err := CheckPolicy(password); !errors.As(err, &policy) {
		t.Errorf("CheckPolicy(%q) = %v, want a *PolicyError", password, err)
	}
}

func TestNewToken(t *testing.T) {
	first, second := NewToken(), NewToken()

	form := regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	if !form.MatchString(first) {
		t.Errorf("NewToken() = %q, want the form %s", first, form)
	}
	if first == second {
		t.Errorf("NewToken() returned %q twice, want a new token for every call", first)
	}
}
