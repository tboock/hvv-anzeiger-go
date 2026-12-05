package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // The tests must not depend on the host's zone database.

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// readTable decodes the file name of testdata, which holds the cases of a
// table test or a document they refer to. Fields that v has no place for are
// an error, so that a misspelled expectation is not skipped silently.
func readTable(t *testing.T, name string, v any) {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(readTestdata(t, name)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		t.Fatalf("decode testdata/%s: %v", name, err)
	}
}

// readTestdata returns the content of the file name of testdata.
func readTestdata(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("testdata", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	return string(data)
}

// berlin returns the time zone of the timetable.
func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("time.LoadLocation(Europe/Berlin) = %v", err)
	}
	return loc
}

// parseTime parses a time in the form the tables of testdata use.
func parseTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatalf("time.Parse(%q) = %v", value, err)
	}
	return at
}

// writeFile creates a private file with the given content.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) = %v", path, err)
	}
}

// messageOf returns the German text that a user is shown for err. For an
// error without such a text, and for nil, it returns a description in angle
// brackets, which never equals a real message.
func messageOf(err error) string {
	var input *InputError
	var invalid *config.ValidationError
	var failure *geofox.Error
	switch {
	case errors.As(err, &input):
		return input.Message
	case errors.As(err, &invalid):
		return invalid.Message
	case errors.As(err, &failure):
		return failure.UserMessage()
	}
	return fmt.Sprintf("<%T: %v>", err, err)
}

// A failure is an error in the form the tables of testdata describe it.
type failure struct {
	// Type is "input" for an *InputError, "validation" for a
	// *config.ValidationError and "geofox" for a *geofox.Error.
	Type string `json:"type"`
	// Message is the German text a user is shown.
	Message string `json:"message"`
	// Field is the setting a validation error blames, if any.
	Field string `json:"field"`
	// Kind and Status are the kind and the HTTP status of a Geofox error.
	Kind   string `json:"kind"`
	Status int    `json:"status"`
}

// failureOf describes err as a table would. It returns nil for a nil error;
// an error that no table can describe gets a type of its own.
func failureOf(err error) *failure {
	var input *InputError
	var invalid *config.ValidationError
	var failed *geofox.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &input):
		return &failure{Type: "input", Message: input.Message}
	case errors.As(err, &invalid):
		return &failure{Type: "validation", Message: invalid.Message, Field: invalid.Field}
	case errors.As(err, &failed):
		return &failure{Type: "geofox", Message: failed.UserMessage(), Kind: failed.Kind.String(), Status: failed.HTTPStatus}
	}
	return &failure{Type: fmt.Sprintf("%T", err), Message: err.Error()}
}
