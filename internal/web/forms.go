package web

import (
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// maxPasswordFormBytes bounds the password form.
const maxPasswordFormBytes = 4096

var (
	// errFormTooLarge reports a form beyond the limit of its route.
	errFormTooLarge = errors.New("form exceeds the size limit")
	// errFormMalformed reports a form that is not URL-encoded.
	errFormMalformed = errors.New("form is not URL-encoded")
	// errCSRF reports a form without the token of this process.
	errCSRF = errors.New("form carries no valid CSRF token")
)

// German messages that several pages show.
const (
	msgCSRF          = "Ungültige Sitzungsbestätigung"
	msgFormTooLarge  = "Anfrage ist zu groß"
	msgFormMalformed = "Ungültige Anfrage"
)

// A form holds the fields of a submitted page.
type form struct {
	values url.Values
}

// field returns the first value of a field, or "" if it was not sent. Bytes
// that are not UTF-8 are replaced, so every value is valid text.
func (f form) field(name string) string {
	return strings.ToValidUTF8(f.values.Get(name), "�")
}

// readForm reads a URL-encoded form of at most limit bytes.
//
// It returns errFormTooLarge or errFormMalformed for input that cannot be
// used. A body that is not UTF-8 is read as Latin-1, the encoding browsers
// fall back to for a form whose page declares none.
func readForm(w http.ResponseWriter, r *http.Request, limit int64) (form, error) {
	if r.ContentLength > limit {
		return form{}, errFormTooLarge
	}
	// A deadline is optional; test recorders and old transports lack it.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyReadTimeout))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return form{}, errFormTooLarge
		}
		return form{}, errFormMalformed
	}
	text := string(body)
	if !utf8.Valid(body) {
		text = latin1(body)
	}
	values, err := url.ParseQuery(text)
	if err != nil {
		return form{}, errFormMalformed
	}
	return form{values: values}, nil
}

// latin1 decodes ISO 8859-1, in which every byte is the code point of the
// same number.
func latin1(data []byte) string {
	var b strings.Builder
	for _, c := range data {
		b.WriteRune(rune(c))
	}
	return b.String()
}

// readProtectedForm reads a form and checks that it carries the CSRF token of
// this process. Besides the errors of readForm it returns errCSRF.
func (s *Server) readProtectedForm(w http.ResponseWriter, r *http.Request, limit int64) (form, error) {
	f, err := readForm(w, r, limit)
	if err != nil {
		return form{}, err
	}
	if subtle.ConstantTimeCompare([]byte(f.field("csrf_token")), []byte(s.csrf)) != 1 {
		return form{}, errCSRF
	}
	return f, nil
}
