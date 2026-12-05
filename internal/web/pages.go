package web

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/linestyle"
)

// content holds the page templates and the style sheets and scripts that the
// pages carry inline.
//
//go:embed templates/*.gohtml assets/*.css assets/*.js
var content embed.FS

// The names of the page templates under templates/.
const (
	pageError       = "error"
	pagePassword    = "password"
	pageBackup      = "backup"
	pagePreview     = "preview"
	pageSettings    = "settings"
	pageDashboard   = "dashboard"
	pageDisplay     = "display"
	pageDiagnostics = "diagnostics"
)

// A pageSet holds the parsed templates and the inline assets they share.
type pageSet struct {
	templates map[string]*template.Template
	// style is the first style element of every page: the base rules, the
	// line badges and the display mode.
	style template.CSS
	// components is the second style element of every page.
	components template.CSS
	// Scripts of individual pages.
	settingsScript template.JS
	backupScript   template.JS
	displayScript  template.JS
	// board renders the list of departures on its own, for clients that
	// replace the list of a page they already show.
	board *template.Template
}

// loadPages parses every page template together with the shell they share.
func loadPages() (*pageSet, error) {
	p := &pageSet{templates: make(map[string]*template.Template)}
	names := []string{
		pageError, pagePassword, pageBackup, pagePreview, pageSettings,
		pageDashboard, pageDisplay, pageDiagnostics,
	}
	for _, name := range names {
		t, err := template.ParseFS(content, "templates/shell.gohtml", "templates/board.gohtml", "templates/"+name+".gohtml")
		if err != nil {
			return nil, err
		}
		p.templates[name] = t
	}
	board, err := template.ParseFS(content, "templates/board.gohtml")
	if err != nil {
		return nil, err
	}
	p.board = board
	assets := make(map[string]string)
	for _, name := range []string{"base.css", "display.css", "components.css", "settings.js", "config-backup.js", "display.js"} {
		data, err := content.ReadFile("assets/" + name)
		if err != nil {
			return nil, err
		}
		assets[name] = string(data)
	}
	// The assets are part of this program, not input, so they are trusted.
	p.style = template.CSS(assets["base.css"] + linestyle.CSS() + assets["display.css"])
	p.components = template.CSS(assets["components.css"])
	p.settingsScript = template.JS(assets["settings.js"])
	p.displayScript = template.JS(assets["display.js"])
	p.backupScript = template.JS(strings.ReplaceAll(
		assets["config-backup.js"], "__MAX_CONFIG_BYTES__", strconv.Itoa(config.MaxBytes)))
	return p, nil
}

// shell is the data of the frame around every page.
type shell struct {
	frame
	Style      template.CSS
	Components template.CSS
	// Page is the data of the page inside the frame.
	Page any
}

// A frame names a page in the browser and selects its layout.
type frame struct {
	// Title is shown in the browser tab, followed by the product name.
	Title string
	// BodyClass is the class of the body element, if the page needs one.
	BodyClass string
}

// page sends a rendered page. The page is rendered completely before the
// first byte is sent, so a failure never leaves half a page behind.
func (s *Server) page(w http.ResponseWriter, status int, name string, f frame, data any) {
	var buf bytes.Buffer
	err := s.pages.templates[name].ExecuteTemplate(&buf, "shell", shell{
		frame:      f,
		Style:      s.pages.style,
		Components: s.pages.components,
		Page:       data,
	})
	if err != nil {
		// Only a defect in a template or its data leads here.
		s.log.Error("render page", "page", name, "error", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

// errorData is the data of the error page.
type errorData struct {
	Heading string
	Message string
	// LinkURL and LinkText offer a way out, if set.
	LinkURL  string
	LinkText string
}

// errorHeadings are the headings of the error page by status.
var errorHeadings = map[int]string{
	http.StatusForbidden:             "Zugriff verweigert",
	http.StatusNotFound:              "Seite nicht gefunden",
	http.StatusMethodNotAllowed:      "Methode nicht erlaubt",
	http.StatusRequestEntityTooLarge: "Anfrage ist zu groß",
	http.StatusInternalServerError:   "Interner Fehler",
}

// errorPage sends the error page for status with an optional explanation.
func (s *Server) errorPage(w http.ResponseWriter, status int, message string) {
	heading, ok := errorHeadings[status]
	if !ok {
		heading = "Fehler"
	}
	s.page(w, status, pageError, frame{Title: "Fehler"}, errorData{Heading: heading, Message: message})
}
