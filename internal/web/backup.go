package web

import (
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

// maxImportFormBytes bounds the import form. A file of the largest size may
// triple when it is URL-encoded.
const maxImportFormBytes = config.MaxBytes*3 + 4096

// German messages of the backup pages.
const (
	msgBackupSaved    = "Gespeichert. Die laufende Anwendung übernimmt die Konfiguration bei der nächsten Aktualisierung."
	msgExportFailed   = "Export nicht möglich: Konfiguration oder Sicherung ist ungültig oder nicht lesbar."
	msgNotAuthorized  = "Anfrage nicht autorisiert oder Dateizugriff verweigert; nicht angewendet."
	msgImportTooLarge = "Import ist zu groß; nicht angewendet."
	msgFileAccess     = "Dateizugriff fehlgeschlagen; bestehende Konfiguration bleibt erhalten."
	msgOneSource      = "Genau eine Sicherungsdatei oder gespeicherte Sicherung auswählen"
	msgTooManyPlans   = "Zu viele offene Vorschauen; eine Vorschau abbrechen oder zehn Minuten warten"
	msgUnconfirmed    = "Die Änderungen müssen ausdrücklich bestätigt werden"
	msgPlanGone       = "Vorschau ist abgelaufen oder wurde bereits verwendet; erneut prüfen"
)

// A rejection is a request the user has to correct. Its message is German
// and shown on the page.
type rejection struct {
	status  int
	message string
}

func (e *rejection) Error() string { return e.message }

// backupFailure translates an error of the backup routes into the status and
// the German message of the answer.
func (s *Server) backupFailure(err error) (status int, message string) {
	var rejected *rejection
	var invalid *config.ValidationError
	switch {
	case errors.As(err, &rejected):
		return rejected.status, rejected.message
	case errors.Is(err, errCSRF), errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden, msgNotAuthorized
	case errors.Is(err, errFormTooLarge):
		return http.StatusRequestEntityTooLarge, msgImportTooLarge
	case errors.Is(err, errFormMalformed):
		return http.StatusBadRequest, msgFormMalformed
	case errors.Is(err, fs.ErrNotExist):
		// The message of the underlying error names a local path.
		return http.StatusBadRequest, msgFileAccess
	case errors.Is(err, config.ErrConflict) && errors.As(err, &invalid):
		return http.StatusConflict, invalid.Message
	case errors.As(err, &invalid):
		return http.StatusBadRequest, invalid.Message
	}
	s.log.Error("backup route failed", "error", err)
	return http.StatusBadRequest, msgFileAccess
}

// backupData is the data of the backup page.
type backupData struct {
	Notice  string
	CSRF    string
	Backups []backupEntry
	Script  template.JS
}

// A backupEntry is one private backup in the list.
type backupEntry struct {
	Name string
	// Taken is when the backup was made, in UTC.
	Taken string
}

// backupNameTime extracts the timestamp from the name of a private backup,
// such as backup-20260727T100000000000Z-0123456789ab.json.
var backupNameTime = regexp.MustCompile(`^backup-(\d{8}T\d{6})\d{6}Z-`)

// backupPage sends the backup page with an optional notice.
func (s *Server) backupPage(w http.ResponseWriter, status int, notice string) {
	names, err := s.store.Backups()
	if err != nil {
		// The page still offers export and import.
		s.log.Warn("list configuration backups", "error", err)
	}
	data := backupData{Notice: notice, CSRF: s.csrf, Script: s.pages.backupScript}
	for _, name := range names {
		entry := backupEntry{Name: name, Taken: name}
		if m := backupNameTime.FindStringSubmatch(name); m != nil {
			if taken, err := time.Parse("20060102T150405", m[1]); err == nil {
				entry.Taken = taken.Format("02.01.2006, 15:04:05")
			}
		}
		data.Backups = append(data.Backups, entry)
	}
	s.page(w, status, pageBackup, frame{Title: "Sicherung & Wiederherstellung"}, data)
}

// savedNotice reports whether the request asks for the confirmation of a
// completed change.
func savedNotice(r *http.Request) bool {
	return r.URL.Query().Get("saved") == "1"
}

func (s *Server) showBackups(w http.ResponseWriter, r *http.Request) {
	notice := ""
	if savedNotice(r) {
		notice = msgBackupSaved
	}
	s.backupPage(w, http.StatusOK, notice)
}

// exportConfig sends the active configuration, or a private backup, as a
// download without credentials.
func (s *Server) exportConfig(w http.ResponseWriter, r *http.Request) {
	payload, err := s.exportPayload(r.URL.Query().Get("backup_id"))
	if err != nil {
		var invalid *config.ValidationError
		if !errors.As(err, &invalid) {
			s.log.Warn("export the configuration", "error", err)
		}
		s.backupPage(w, http.StatusBadRequest, msgExportFailed)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="hvv-konfiguration.json"`)
	h.Set("Content-Length", strconv.Itoa(len(payload)))
	w.Write(payload)
}

// exportPayload returns the download for the named private backup, or for
// the active configuration if the name is empty.
func (s *Server) exportPayload(backup string) ([]byte, error) {
	var cfg *config.Config
	var err error
	if backup != "" {
		cfg, err = s.store.BackupCandidate(backup)
	} else {
		cfg, _, err = s.store.Current()
	}
	if err != nil {
		return nil, err
	}
	return config.Export(cfg)
}

// backupError sends the backup page with the explanation for err.
func (s *Server) backupError(w http.ResponseWriter, err error) {
	status, message := s.backupFailure(err)
	s.backupPage(w, status, message)
}

// redirectToBackups sends the browser back to the backup page.
func redirectToBackups(w http.ResponseWriter, saved bool) {
	target := "/config-backup"
	if saved {
		target += "?saved=1"
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusSeeOther)
}

// previewImport shows what an uploaded backup, or a private backup, would
// change. Nothing is written until the preview is applied.
func (s *Server) previewImport(w http.ResponseWriter, r *http.Request) {
	data, err := s.prepareImport(w, r)
	if err != nil {
		s.backupError(w, err)
		return
	}
	s.page(w, http.StatusOK, pagePreview, frame{Title: "Änderungen prüfen"}, data)
}

// prepareImport reads the candidate of an import request, compares it with
// the active configuration and keeps it as a plan.
func (s *Server) prepareImport(w http.ResponseWriter, r *http.Request) (previewData, error) {
	f, err := s.readProtectedForm(w, r, maxImportFormBytes)
	if err != nil {
		return previewData{}, err
	}
	name, payload := f.field("backup_id"), f.field("config_data")
	if (name == "") == (payload == "") {
		return previewData{}, &rejection{status: http.StatusBadRequest, message: msgOneSource}
	}
	var candidate *config.Config
	if name != "" {
		candidate, err = s.store.BackupCandidate(name)
	} else {
		candidate, err = config.Import([]byte(payload))
	}
	if err != nil {
		return previewData{}, err
	}
	preview, err := s.store.Preview(candidate)
	if err != nil {
		return previewData{}, err
	}
	token, ok := s.plans.add(candidate, preview.BaseRevision)
	if !ok {
		return previewData{}, &rejection{status: http.StatusBadRequest, message: msgTooManyPlans}
	}
	return previewData{
		Changes:        describeChanges(preview.Changes),
		CurrentInvalid: preview.CurrentInvalid,
		CSRF:           s.csrf,
		Token:          token,
	}, nil
}

// applyImport makes a previewed candidate the active configuration.
func (s *Server) applyImport(w http.ResponseWriter, r *http.Request) {
	if err := s.redeemPlan(w, r); err != nil {
		s.backupError(w, err)
		return
	}
	redirectToBackups(w, true)
}

// redeemPlan applies the plan an apply request names, once.
func (s *Server) redeemPlan(w http.ResponseWriter, r *http.Request) error {
	f, err := s.readProtectedForm(w, r, maxImportFormBytes)
	if err != nil {
		return err
	}
	if f.field("confirmed") != "yes" {
		// The plan stays, so that the user can confirm after all.
		return &rejection{status: http.StatusBadRequest, message: msgUnconfirmed}
	}
	kept, ok := s.plans.take(f.field("token"))
	if !ok {
		return &rejection{status: http.StatusConflict, message: msgPlanGone}
	}
	_, err = s.store.Apply(kept.candidate, kept.baseRevision)
	return err
}

// cancelImport discards a previewed candidate.
func (s *Server) cancelImport(w http.ResponseWriter, r *http.Request) {
	f, err := s.readProtectedForm(w, r, maxImportFormBytes)
	if err != nil {
		s.backupError(w, err)
		return
	}
	s.plans.drop(f.field("token"))
	redirectToBackups(w, false)
}

// backUpConfig saves the active configuration as a private backup.
func (s *Server) backUpConfig(w http.ResponseWriter, r *http.Request) {
	if _, err := s.readProtectedForm(w, r, maxImportFormBytes); err != nil {
		s.backupError(w, err)
		return
	}
	if _, err := s.store.Backup(); err != nil {
		s.backupError(w, err)
		return
	}
	redirectToBackups(w, false)
}

// previewData is the data of the preview page.
type previewData struct {
	Changes        []changeRow
	CurrentInvalid bool
	CSRF           string
	Token          string
}

// A changeRow is one setting in the preview, in words.
type changeRow struct {
	Label  string
	Before string
	After  string
}

// describeChanges puts changes into words for the preview.
func describeChanges(changes []config.Change) []changeRow {
	var rows []changeRow
	for _, c := range changes {
		rows = append(rows, changeRow{
			Label:  fieldLabel(c.Field),
			Before: valueLabel(c.Before),
			After:  valueLabel(c.After),
		})
	}
	return rows
}

// fieldLabels names the parts of a setting path in German.
var fieldLabels = map[string]string{
	"api":                     "API",
	"display":                 "Anzeige",
	"night_shutdown":          "Nachtruhe",
	"stations":                "Haltestellen",
	"base_url":                "API-Adresse",
	"version":                 "API-Version",
	"refresh_seconds":         "Abfrageabstand (Sekunden)",
	"request_timeout_seconds": "Anfrage-Timeout (Sekunden)",
	"max_departures":          "Anzahl Abfahrten",
	"max_time_offset_minutes": "Vorschauzeit (Minuten)",
	"max_stale_age_minutes":   "Maximales Datenalter (Minuten)",
	"show_station_label":      "Haltestellen-Label anzeigen",
	"time_mode":               "Zeitdarstellung",
	"minute_unit":             "Minuteneinheit",
	"enabled":                 "Aktiv",
	"start":                   "Beginn",
	"end":                     "Ende",
	"name":                    "Name",
	"city":                    "Stadt",
	"id":                      "Haltestellen-ID",
	"label":                   "Label",
	"routes":                  "Linien",
	"line":                    "Linie",
	"destination":             "Ziel",
	"line_id":                 "Linien-ID",
	"product":                 "Verkehrsmittel",
	"filter_mode":             "Filterart",
	"filter_station_ids":      "Filter-Haltestellen",
	"serviceTypes":            "Verkehrsmittel",
}

// valueLabels names setting values that are codes in German.
var valueLabels = map[string]string{
	"countdown":      "Minuten bis Abfahrt",
	"departure_time": "Abfahrtszeit",
	"none":           "Keine Einheit",
	"direction":      "Richtung",
	"destination":    "Zielstation",
}

// pathPart matches one step of a setting path: a name or an index in
// brackets.
var pathPart = regexp.MustCompile(`([^.\[\]]+)|\[(\d+)\]`)

// fieldLabel turns a setting path such as "stations[1].routes[0].line" into
// "Haltestellen → 2 → Linien → 1 → Linie". Unknown names are kept as they
// are.
func fieldLabel(field string) string {
	var parts []string
	for _, m := range pathPart.FindAllStringSubmatch(field, -1) {
		if m[1] == "" {
			index, err := strconv.Atoi(m[2])
			if err != nil {
				parts = append(parts, m[2])
				continue
			}
			parts = append(parts, strconv.Itoa(index+1))
			continue
		}
		if label, ok := fieldLabels[m[1]]; ok {
			parts = append(parts, label)
			continue
		}
		parts = append(parts, m[1])
	}
	return strings.Join(parts, " → ")
}

// valueLabel puts the value of a setting into words.
func valueLabel(v any) string {
	switch v := v.(type) {
	case nil:
		return "Nicht gesetzt"
	case bool:
		if v {
			return "Ja"
		}
		return "Nein"
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case string:
		if label, ok := valueLabels[v]; ok {
			return label
		}
		return v
	}
	return fmt.Sprint(v)
}
