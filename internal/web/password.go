package web

import (
	"errors"
	"net/http"

	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// passwordData is the data of the password change page.
type passwordData struct {
	Notice string
	CSRF   string
}

// passwordPage sends the form that replaces the initial password.
func (s *Server) passwordPage(w http.ResponseWriter, status int, notice string) {
	s.page(w, status, pagePassword, frame{Title: "Erstpasswort ändern"},
		passwordData{Notice: notice, CSRF: s.csrf})
}

func (s *Server) showPasswordChange(w http.ResponseWriter, r *http.Request) {
	s.passwordPage(w, http.StatusOK, "")
}

// changePassword replaces the initial password. Once that has happened the
// form no longer accepts anything; passwords are then changed in the
// settings.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	if !s.auth.MustChange() {
		s.errorPage(w, http.StatusNotFound, "")
		return
	}
	f, err := s.readProtectedForm(w, r, maxPasswordFormBytes)
	switch {
	case errors.Is(err, errFormTooLarge):
		s.errorPage(w, http.StatusRequestEntityTooLarge, "")
		return
	case errors.Is(err, errCSRF):
		s.passwordPage(w, http.StatusBadRequest, msgCSRF)
		return
	case err != nil:
		s.passwordPage(w, http.StatusBadRequest, msgFormMalformed)
		return
	}
	password := f.field("new_password")
	if password != f.field("confirmation") {
		s.passwordPage(w, http.StatusBadRequest, "Die beiden Passwörter stimmen nicht überein.")
		return
	}
	if err := s.auth.SetPassword(password); err != nil {
		var policy *webauth.PolicyError
		if errors.As(err, &policy) {
			s.passwordPage(w, http.StatusBadRequest, policy.Message)
			return
		}
		s.log.Error("save the web password", "error", err)
		s.passwordPage(w, http.StatusBadRequest, "Speichern fehlgeschlagen.")
		return
	}
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
}
