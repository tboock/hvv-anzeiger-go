package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
)

// statusWriteTimeout is short: monitoring must not wait for an answer.
const statusWriteTimeout = 2 * time.Second

// healthStatus is the status code that tells monitoring how the service is
// doing without reading the document.
func healthStatus(health board.Health) int {
	switch health {
	case board.Healthy:
		return http.StatusOK
	case board.Degraded:
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

// statusAllowed applies the limit for status requests. If it reports false,
// the request has been answered.
func (s *Server) statusAllowed(w http.ResponseWriter) bool {
	if s.statusLimit.allow() {
		return true
	}
	w.Header().Set("Retry-After", "1")
	s.writeJSON(w, http.StatusTooManyRequests, errorDocument{Error: "Zu viele Statusabfragen"})
	return false
}

// serveHealth sends the status of the service with a status code that
// reflects it, for monitoring that only looks at the code.
func (s *Server) serveHealth(w http.ResponseWriter, r *http.Request) {
	if !s.statusAllowed(w) {
		return
	}
	status := s.board.Status()
	s.writeJSON(w, healthStatus(status.Health), status)
}

// serveDiagnostics sends the status of the service, always with 200, for
// clients that read the document, such as Home Assistant.
func (s *Server) serveDiagnostics(w http.ResponseWriter, r *http.Request) {
	if !s.statusAllowed(w) {
		return
	}
	s.writeJSON(w, http.StatusOK, s.board.Status())
}

// diagnosticsData is the data of the diagnostics page.
type diagnosticsData struct {
	Headline string
	Cards    []diagnosticsCard
	// JSON is the status document, indented for reading.
	JSON string
}

// A diagnosticsCard shows one value of the status.
type diagnosticsCard struct {
	Label string
	Value string
}

// showDiagnostics sends the status of the service as a page.
func (s *Server) showDiagnostics(w http.ResponseWriter, r *http.Request) {
	if !s.statusAllowed(w) {
		return
	}
	status := s.board.Status()
	var document bytes.Buffer
	encoder := json.NewEncoder(&document)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(status); err != nil {
		// Only a defect in the status type leads here.
		s.log.Error("encode the status", "error", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	s.page(w, http.StatusOK, pageDiagnostics, frame{Title: "Gesundheit & Diagnose"}, diagnosticsData{
		Headline: healthLabels[status.Health],
		Cards:    diagnosticsCards(status),
		JSON:     string(bytes.TrimSuffix(document.Bytes(), []byte("\n"))),
	})
}

// healthLabels names the grades of the service in German.
var healthLabels = map[board.Health]string{
	board.Healthy:     "Gesund",
	board.Degraded:    "Veraltet / eingeschränkt",
	board.Unavailable: "Nicht funktionsfähig",
}

// errorKindLabels names the kinds of failed fetches in German.
var errorKindLabels = map[string]string{
	"none":           "Keiner",
	"technical":      "Technischer Fehler",
	"temporary":      "Vorübergehend nicht erreichbar",
	"rate_limit":     "Anfragelimit erreicht",
	"authentication": "Anmeldung abgelehnt",
}

// diagnosticsCards puts every value of the status into words.
func diagnosticsCards(status board.Status) []diagnosticsCard {
	lastFetch := "Noch kein Abruf bekannt"
	if !status.LastSuccessfulFetch.IsZero() {
		lastFetch = status.LastSuccessfulFetch.UTC().Format("02.01.2006, 15:04:05")
	}
	errorKind, ok := errorKindLabels[status.ErrorKind]
	if !ok {
		errorKind = status.ErrorKind
	}
	return []diagnosticsCard{
		{Label: "Version", Value: status.Version},
		{Label: "Laufzeit des Dienstes", Value: durationLabel(status.Uptime)},
		{Label: "Konfiguration gültig", Value: yesNo(status.ConfigurationValid)},
		{Label: "Geofox-Zugangsdaten hinterlegt", Value: yesNo(status.CredentialsConfigured)},
		{Label: "Nachtruhe aktiv", Value: yesNo(status.NightShutdown)},
		{Label: "Zeit seit der letzten Abfrage der Abfahrten", Value: ageLabel(status.ConsumerIdle)},
		{Label: "Letzter erfolgreicher Geofox-Abruf (UTC)", Value: lastFetch},
		{Label: "Datenalter", Value: ageLabel(status.DataAge)},
		{Label: "Daten veraltet", Value: yesNo(status.Stale)},
		{Label: "Fehlgeschlagene Abrufe in Folge", Value: strconv.Itoa(status.ConsecutiveFailures)},
		{Label: "Letzter Abruffehler", Value: errorKind},
		{Label: "Nächster Abruf / Wiederholungsversuch", Value: durationLabel(status.RetryIn)},
		{Label: "Rate-Limit aktiv", Value: yesNo(status.RateLimitRemaining > 0)},
		{Label: "Verbleibende Rate-Limit-Pause", Value: durationLabel(status.RateLimitRemaining)},
	}
}

func yesNo(value bool) string {
	if value {
		return "Ja"
	}
	return "Nein"
}

// ageLabel puts an age into words.
func ageLabel(age board.Age) string {
	if !age.Known {
		return "Unbekannt"
	}
	return durationLabel(time.Duration(age.Seconds) * time.Second)
}

// durationLabel puts a duration into words, in its two largest units.
func durationLabel(d time.Duration) string {
	total := int(d / time.Second)
	days, hours, minutes, seconds := total/86400, total/3600%24, total/60%60, total%60
	switch {
	case days == 1:
		return "1 Tag " + strconv.Itoa(hours) + " Std."
	case days > 1:
		return strconv.Itoa(days) + " Tage " + strconv.Itoa(hours) + " Std."
	case hours > 0:
		return strconv.Itoa(hours) + " Std. " + strconv.Itoa(minutes) + " Min."
	case minutes > 0:
		return strconv.Itoa(minutes) + " Min. " + strconv.Itoa(seconds) + " Sek."
	}
	return strconv.Itoa(seconds) + " Sekunden"
}
