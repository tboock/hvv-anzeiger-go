package geofox

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/tboock/hvv-anzeiger-go/internal/atomicfile"
)

const (
	userVariable     = "GEOFOX_USER"
	passwordVariable = "GEOFOX_PASSWORD"

	// maxCredentialsBytes bounds the credentials file.
	maxCredentialsBytes = 64 << 10
)

// LoadCredentials reads the Geofox credentials from the environment file at
// path and fills what the file does not mention from the environment.
//
// The file holds GEOFOX_USER=... and GEOFOX_PASSWORD=... lines; other lines
// are ignored. Values are trimmed and one pair of surrounding quotes is
// removed, without any unescaping. A variable the file sets, even to
// nothing, is not taken from the environment. A missing file is not an
// error. getenv looks up an environment variable, typically [os.Getenv]; nil
// means there is no environment.
//
// The result may be incomplete; [NewClient] rejects incomplete credentials.
func LoadCredentials(path string, getenv func(string) string) (Credentials, error) {
	values := make(map[string]string)
	content, err := readCredentials(path)
	if err != nil {
		return Credentials{}, err
	}
	for _, line := range splitLines(content) {
		key, value, found := strings.Cut(line, "=")
		key = trimSpace(key)
		if found && (key == userVariable || key == passwordVariable) {
			values[key] = unquote(value)
		}
	}
	if getenv != nil {
		for _, key := range []string{userVariable, passwordVariable} {
			if _, set := values[key]; !set {
				values[key] = getenv(key)
			}
		}
	}
	return Credentials{User: values[userVariable], Password: values[passwordVariable]}, nil
}

// readCredentials returns the text of the file at path, or "" if there is
// no such file.
func readCredentials(path string) (string, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", nil
	case err != nil:
		return "", err
	case !info.Mode().IsRegular():
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCredentialsBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxCredentialsBytes {
		return "", fmt.Errorf("credentials file %s holds more than %d bytes", path, maxCredentialsBytes)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("credentials file %s is not valid UTF-8", path)
	}
	return string(data), nil
}

// splitLines splits text at every line boundary, including the vertical
// tab, form feed, the information separators and the Unicode line and
// paragraph separators, as environment files written elsewhere may use them.
func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			return true
		}
		return false
	})
}

// unquote trims value and removes one pair of matching quotes around it.
func unquote(value string) string {
	value = trimSpace(value)
	if len(value) >= 2 && value[0] == value[len(value)-1] && (value[0] == '"' || value[0] == '\'') {
		return value[1 : len(value)-1]
	}
	return value
}

// SaveCredentials replaces the environment file at path with c, readable by
// the owner only.
//
// It returns an [*Error] of [KindValidation] if a value is missing or
// contains a line break. The user is stored trimmed.
func SaveCredentials(path string, c Credentials) error {
	user := trimSpace(c.User)
	if user == "" || c.Password == "" {
		return &Error{
			Kind:    KindValidation,
			message: "Geofox-Anwendungs-ID und Passwort müssen ausgefüllt sein",
			detail:  "credentials are incomplete",
		}
	}
	if strings.ContainsAny(c.User+c.Password, "\r\n\x00") {
		return &Error{
			Kind:    KindValidation,
			message: "Geofox-Zugangsdaten dürfen keine Zeilenumbrüche enthalten",
			detail:  "credentials contain a line break",
		}
	}
	content := userVariable + "=" + user + "\n" + passwordVariable + "=" + c.Password + "\n"
	return atomicfile.Write(path, []byte(content))
}
