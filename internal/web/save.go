package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

const (
	// maxSettingsFormBytes bounds the settings form.
	maxSettingsFormBytes = 1_000_000
	// settingsWriteTimeout is generous: saving asks Geofox about every
	// station and may download the line catalog first.
	settingsWriteTimeout = 3 * time.Minute
)

// German messages of the settings form.
const (
	msgNotSaved             = "Nicht gespeichert: "
	msgCandidateInvalid     = "Konfiguration enthält ungültige Werte oder Datentypen"
	msgCredentialsLineBreak = "Geofox-Zugangsdaten dürfen keine Zeilenumbrüche enthalten"
	msgStorageFailed        = "Dateizugriff fehlgeschlagen; es wurde nichts geändert."
	msgCredentialsNotSaved  = "Die Konfiguration wurde gespeichert, die Geofox-Zugangsdaten aber nicht: Dateizugriff fehlgeschlagen."
	msgPasswordNotSaved     = "Die Konfiguration wurde gespeichert, das neue Webpasswort aber nicht: Dateizugriff fehlgeschlagen."
)

// A partialSave reports that the configuration was saved but a later file
// was not. Its message tells the user what is in effect now.
type partialSave struct {
	message string
	cause   error
}

func (e *partialSave) Error() string { return e.message + ": " + e.cause.Error() }
func (e *partialSave) Unwrap() error { return e.cause }

// saveSettings stores the submitted settings: the configuration, the Geofox
// credentials and the web password.
func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	err := s.applySettings(w, r)
	if err == nil {
		w.Header().Set("Location", "/settings?saved=1")
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	f, markers := s.settingsFailure(err)
	setRetryAfter(w, f.retryAfter)
	s.settingsPage(w, f.status, f.message, markers)
}

// applySettings validates everything a settings form carries and only then
// writes. A rejection therefore leaves all three files as they were.
//
// The stations are checked against Geofox with the submitted credentials, so
// that wrong credentials are noticed before they are saved.
func (s *Server) applySettings(w http.ResponseWriter, r *http.Request) error {
	f, err := s.readProtectedForm(w, r, maxSettingsFormBytes)
	if err != nil {
		return err
	}
	candidate, err := decodeCandidate(f.field("config_json"))
	if err != nil {
		return err
	}
	stored, err := geofox.LoadCredentials(s.credentialsPath, s.getenv)
	if err != nil {
		return err
	}
	supplied := f.field("password")
	credentials := geofox.Credentials{User: strings.TrimSpace(f.field("user")), Password: supplied}
	if credentials.Password == "" {
		credentials.Password = stored.Password
	}

	// The request of the browser must not end the check halfway: its
	// result is the same for the next attempt.
	completed, err := s.board.CheckStations(context.WithoutCancel(r.Context()), candidate, credentials)
	if err != nil {
		return err
	}
	if _, err := config.Encode(completed); err != nil {
		return err
	}
	password := f.field(fieldWebPassword)
	if password != "" {
		if err := webauth.CheckPolicy(password); err != nil {
			return err
		}
	}
	saveCredentials := supplied != "" || credentials.User != stored.User
	if saveCredentials && strings.ContainsAny(credentials.User+credentials.Password, "\r\n\x00") {
		return &rejection{status: http.StatusBadRequest, message: msgCredentialsLineBreak}
	}

	// From here on files change. The configuration comes first: it is the
	// only write that can still be refused, by a revision conflict.
	if _, err := s.store.Apply(completed, f.field("config_revision")); err != nil {
		return err
	}
	if saveCredentials {
		if err := geofox.SaveCredentials(s.credentialsPath, credentials); err != nil {
			return &partialSave{message: msgCredentialsNotSaved, cause: err}
		}
	}
	if password != "" {
		if err := s.auth.SetPassword(password); err != nil {
			return &partialSave{message: msgPasswordNotSaved, cause: err}
		}
	}
	return nil
}

// decodeCandidate reads the configuration a settings form submits.
//
// The values are not validated yet, because the check against Geofox
// completes the stations first. Only the shape must fit: a document with
// unknown settings or values of the wrong type is rejected with the message
// of the configuration reader.
func decodeCandidate(document string) (*config.Config, error) {
	// The configuration reader accepts a byte order mark; so does this.
	decoder := json.NewDecoder(strings.NewReader(strings.TrimPrefix(document, "\uFEFF")))
	decoder.DisallowUnknownFields()
	var candidate config.Config
	if err := decoder.Decode(&candidate); err == nil {
		if _, err := decoder.Token(); err == io.EOF {
			return &candidate, nil
		}
	}
	// The configuration reader knows the German words for what is wrong.
	if _, err := config.Parse([]byte(document)); err != nil {
		return nil, err
	}
	return nil, &rejection{status: http.StatusBadRequest, message: msgCandidateInvalid}
}

// settingsFailure translates an error of applySettings into the answer and
// the error markers of the settings page.
func (s *Server) settingsFailure(err error) (failure, map[string]string) {
	var rejected *rejection
	var service *geofox.Error
	var invalid *config.ValidationError
	var policy *webauth.PolicyError
	var partial *partialSave
	switch {
	case errors.Is(err, errFormTooLarge):
		return failure{status: http.StatusRequestEntityTooLarge, message: msgNotSaved + msgFormTooLarge}, nil
	case errors.Is(err, errCSRF):
		return failure{status: http.StatusBadRequest, message: msgNotSaved + msgCSRF}, nil
	case errors.Is(err, errFormMalformed):
		return failure{status: http.StatusBadRequest, message: msgNotSaved + msgFormMalformed}, nil
	case errors.As(err, &rejected):
		return failure{status: rejected.status, message: msgNotSaved + rejected.message}, nil
	case errors.As(err, &partial):
		s.log.Error("save the settings", "error", err)
		return failure{status: http.StatusInternalServerError, message: partial.message}, nil
	case errors.As(err, &service):
		return failure{
			status:     geofoxStatus(service),
			message:    msgNotSaved + service.UserMessage(),
			retryAfter: service.RetryAfter,
		}, nil
	case errors.As(err, &policy):
		return failure{status: http.StatusBadRequest, message: msgNotSaved + policy.Message},
			map[string]string{fieldWebPassword: policy.Message}
	case errors.Is(err, config.ErrConflict) && errors.As(err, &invalid):
		// Someone else changed the configuration; the page shows it now.
		return failure{status: http.StatusConflict, message: invalid.Message}, nil
	case errors.As(err, &invalid):
		markers := make(map[string]string)
		for _, marker := range errorMarkers(invalid.Field) {
			markers[marker] = invalid.Message
		}
		return failure{status: http.StatusBadRequest, message: msgNotSaved + invalid.Message}, markers
	}
	s.log.Error("save the settings", "error", err)
	return failure{status: http.StatusInternalServerError, message: msgNotSaved + msgStorageFailed}, nil
}
