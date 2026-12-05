package webauth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

// cases is the content of testdata/webauth.json: inputs together with the
// results this package has to produce for them.
type cases struct {
	Hashes []struct {
		Password   string `json:"password"`
		SaltBase64 string `json:"salt_base64"`
		Iterations int    `json:"iterations"`
		Encoded    string `json:"encoded"`
	} `json:"hashes"`
	Verify []struct {
		Name     string `json:"name"`
		Password string `json:"password"`
		Encoded  string `json:"encoded"`
		Valid    bool   `json:"valid"`
	} `json:"verify"`
	Policy []struct {
		Password string  `json:"password"`
		Message  *string `json:"message"` // nil if the password is acceptable
	} `json:"policy"`
	Saved []struct {
		Name           string  `json:"name"`
		Password       string  `json:"password"`
		MemoryToken    string  `json:"memory_token"`
		ExistingBase64 *string `json:"existing_base64"` // nil if there is no file yet
		Encoded        string  `json:"encoded"`
		File           string  `json:"file"`
	} `json:"saved"`
	Environment   []environmentCase `json:"environment"`
	BasicPassword string            `json:"basic_password"`
	BasicHash     string            `json:"basic_hash"`
	Basic         []struct {
		Name       string `json:"name"`
		Header     string `json:"header"`
		Authorized bool   `json:"authorized"`
	} `json:"basic"`
	Device []struct {
		Name       string `json:"name"`
		Token      string `json:"token"`
		Header     string `json:"header"`
		Authorized bool   `json:"authorized"`
	} `json:"device"`
}

// environmentCase is a web.env file and what LoadSettings reads from it. The
// content is either given in full or as a unit repeated between a head and a
// tail, which keeps the cases around the size limit small.
type environmentCase struct {
	Name          string            `json:"name"`
	ContentBase64 *string           `json:"content_base64"`
	HeadBase64    string            `json:"head_base64"`
	UnitBase64    string            `json:"unit_base64"`
	Count         int               `json:"count"`
	TailBase64    string            `json:"tail_base64"`
	Values        map[string]string `json:"values"`
	Error         *string           `json:"error"` // nil if the file is readable
}

func loadCases(t *testing.T) cases {
	t.Helper()
	const path = "testdata/webauth.json"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	var c cases
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	return c
}

// decode returns the bytes of standard base64 text from testdata/webauth.json.
func decode(t *testing.T, encoded string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64.StdEncoding.DecodeString(%q) = %v", encoded, err)
	}
	return data
}

// content returns the web.env file of an environment case.
func (c environmentCase) content(t *testing.T) []byte {
	t.Helper()
	if c.ContentBase64 != nil {
		return decode(t, *c.ContentBase64)
	}
	var b bytes.Buffer
	b.Write(decode(t, c.HeadBase64))
	b.Write(bytes.Repeat(decode(t, c.UnitBase64), c.Count))
	b.Write(decode(t, c.TailBase64))
	return b.Bytes()
}

// fastHash returns a hash of password that is cheap to verify.
func fastHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := hashWithSalt(password, []byte("sixteen byte salt"), 1000)
	if err != nil {
		t.Fatalf("hashWithSalt(%q) = %v", password, err)
	}
	return hash
}
