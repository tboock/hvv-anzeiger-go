package webauth

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

// The keys of the web.env file.
const (
	keyPasswordHash = "HVV_WEB_PASSWORD_HASH"
	keyMustChange   = "HVV_WEB_PASSWORD_MUST_CHANGE"
	keyDeviceToken  = "HVV_ESPHOME_API_TOKEN"
)

// maxSettingsChars is the largest web.env file, in characters, that is read.
const maxSettingsChars = 8192

// Settings are the access settings stored in the web.env file.
type Settings struct {
	// PasswordHash is the web password in the form [HashPassword] returns.
	// If it is empty, the web interface asks for no password.
	PasswordHash string

	// MustChange reports that the web password has to be replaced before
	// the web interface can be used.
	MustChange bool

	// DeviceToken grants read access to the device feed. If it is empty,
	// the device feed is closed.
	DeviceToken string
}

// LoadSettings reads the web.env file at path. A missing file yields the zero
// Settings.
//
// The file holds one KEY=VALUE pair per line. Only the three keys this package
// writes are read; all other lines are ignored. Values may be wrapped in one
// pair of single or double quotes. Nothing is expanded or unescaped, so "$"
// and "\" are ordinary characters.
//
// LoadSettings fails rather than guess if the file is larger than 8192
// characters, is not valid UTF-8 or sets a key more than once.
func LoadSettings(path string) (Settings, error) {
	lines, err := readLines(path)
	if err != nil {
		return Settings{}, err
	}
	values := make(map[string]string)
	for _, line := range lines {
		key, value, found := strings.Cut(line, "=")
		key = trimSpace(key)
		if !found || (key != keyPasswordHash && key != keyMustChange && key != keyDeviceToken) {
			continue
		}
		if _, repeated := values[key]; repeated {
			return Settings{}, fmt.Errorf("Web-EnvironmentFile enthält %s mehrfach", key)
		}
		values[key] = unquote(trimSpace(value))
	}
	return Settings{
		PasswordHash: values[keyPasswordHash],
		MustChange:   values[keyMustChange] == "1",
		DeviceToken:  values[keyDeviceToken],
	}, nil
}

// Save writes s to the web.env file at path, replacing the file in one step.
// The file is readable by its owner only.
//
// Save refuses settings without a password hash, because the written file
// would switch off the password, and values that [LoadSettings] could not read
// back unchanged: text with a line break or text that is not valid UTF-8.
func (s Settings) Save(path string) error {
	switch {
	case s.PasswordHash == "":
		return errors.New("web settings without a password hash are not saved")
	case !storable(s.PasswordHash):
		return fmt.Errorf("value of %s cannot be stored in web.env", keyPasswordHash)
	case !storable(s.DeviceToken):
		return fmt.Errorf("value of %s cannot be stored in web.env", keyDeviceToken)
	}
	mustChange := "0"
	if s.MustChange {
		mustChange = "1"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s=\"%s\"\n", keyPasswordHash, s.PasswordHash)
	fmt.Fprintf(&b, "%s=\"%s\"\n", keyMustChange, mustChange)
	if s.DeviceToken != "" {
		fmt.Fprintf(&b, "%s=\"%s\"\n", keyDeviceToken, s.DeviceToken)
	}
	return atomicfile.Write(path, []byte(b.String()))
}

// storable reports whether value survives being written between double quotes
// on one line and read back: it must be valid UTF-8 without anything that ends
// a line. Quotes and backslashes are fine, because nothing is unescaped and
// only the outermost pair of quotes is removed when reading.
func storable(value string) bool {
	return utf8.ValidString(value) &&
		!strings.ContainsRune(value, '\r') &&
		!strings.ContainsFunc(value, isLineBreak)
}

// readLines returns the lines of the web.env file at path, or no lines if the
// file does not exist.
func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// A character takes at most utf8.UTFMax bytes, so a file of this many
	// bytes holds more than maxSettingsChars characters whatever it contains.
	const maxBytes = (maxSettingsChars + 1) * utf8.UTFMax
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, err
	}
	if len(data) == maxBytes {
		return nil, errors.New("Web-EnvironmentFile ist zu groß")
	}
	if !utf8.Valid(data) {
		return nil, errors.New("Web-EnvironmentFile enthält kein gültiges UTF-8")
	}
	// A Windows line ending counts as one character.
	text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	if utf8.RuneCountInString(text) > maxSettingsChars {
		return nil, errors.New("Web-EnvironmentFile ist zu groß")
	}
	return strings.FieldsFunc(text, isLineBreak), nil
}

// isLineBreak reports whether r ends a line. Besides the line feed these are
// the vertical tab, the form feed, the file, group and record separators, the
// next-line control and the Unicode line and paragraph separators.
func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029':
		return true
	}
	return false
}

// trimSpace removes leading and trailing white space, including the
// information separators U+001C to U+001F that unicode.IsSpace leaves out.
func trimSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || ('\x1c' <= r && r <= '\x1f')
	})
}

// unquote removes one pair of matching single or double quotes around s.
func unquote(s string) string {
	if n := len(s); n >= 2 && s[0] == s[n-1] && (s[0] == '"' || s[0] == '\'') {
		return s[1 : n-1]
	}
	return s
}

// storedDeviceToken returns the device token in the web.env file at path, or
// "" if the file or the token is missing.
//
// It is more forgiving than LoadSettings, because it runs just before the
// file is rewritten and must not lose a token over a formatting detail: the
// last of several token lines wins and every surrounding quote is removed.
// Only a key at the very start of a line counts.
func storedDeviceToken(path string) (string, error) {
	lines, err := readLines(path)
	if err != nil {
		return "", err
	}
	token := ""
	for _, line := range lines {
		if value, found := strings.CutPrefix(line, keyDeviceToken+"="); found {
			token = strings.Trim(trimSpace(value), `"'`)
		}
	}
	return token, nil
}
