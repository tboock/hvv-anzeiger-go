package config

import (
	"errors"
	"fmt"
)

// ErrConflict reports that a change was refused because the active
// configuration changed, or is being changed, by someone else.
//
// Errors of this category are returned as [*ValidationError]; test for them
// with [errors.Is].
var ErrConflict = errors.New("configuration conflict")

// ErrUnsupportedSchema reports a backup that is not written in
// [CurrentSchemaVersion]: one of another schema version, or one in a format
// that declares none.
//
// Errors of this category are returned as [*ValidationError]; test for them
// with [errors.Is].
var ErrUnsupportedSchema = errors.New("unsupported configuration schema")

// A ValidationError explains why a configuration document, a backup or a
// change was not accepted.
//
// It may wrap [ErrConflict], [ErrUnsupportedSchema] or [fs.ErrNotExist].
type ValidationError struct {
	// Field is the path of the offending setting in the notation of the
	// settings page, such as "api.refresh_seconds", "stations[0].label" or
	// "stations[0].routes.filter_mode". It is empty when the problem cannot
	// be attributed to one setting.
	Field string
	// Message is the German text shown to the user.
	Message string

	cause error
	// unknown is the path of the member that the schema does not have, if
	// that is why a document was rejected.
	unknown string
}

// Error returns the German user message.
func (e *ValidationError) Error() string { return e.Message }

// Unwrap returns the category of the rejection, if it has one.
func (e *ValidationError) Unwrap() error { return e.cause }

// German messages that occur in more than one place.
const (
	msgInvalidJSON     = "Datei enthält kein gültiges UTF-8-JSON"
	msgNeedsSections   = "Konfiguration benötigt api, display und stations"
	msgUnknownFields   = "Datei enthält unbekannte Felder oder Zugangsdaten"
	msgInvalidValues   = "Konfiguration enthält ungültige Werte oder Datentypen"
	msgNotRegular      = "Nur reguläre Dateien sind zulässig"
	msgCorruptSnapshot = "Interne Sicherung ist beschädigt"
	msgUnknownSchema   = "Unbekanntes Sicherungsschema; nicht angewendet"
)

func invalid(field, format string, args ...any) *ValidationError {
	return &ValidationError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// unknownField rejects the member name of the object at path, which the
// schema does not have. The message does not repeat the name: the document may
// come from anywhere.
func unknownField(path, name string) *ValidationError {
	rejection := invalid(path, msgUnknownFields)
	rejection.unknown = name
	if path != "" {
		rejection.unknown = path + "." + name
	}
	return rejection
}

func conflict(message string) *ValidationError {
	return &ValidationError{Message: message, cause: ErrConflict}
}

func unsupportedSchema(message string) *ValidationError {
	return &ValidationError{Message: message, cause: ErrUnsupportedSchema}
}

func tooLarge(limit int) *ValidationError {
	return invalid("", "Datei ist zu groß (höchstens %d KiB)", limit/1024)
}
