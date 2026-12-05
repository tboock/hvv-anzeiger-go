package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
)

// writeJSON sends v as a JSON document. Characters that matter to HTML are
// not escaped: the documents are never embedded in a page.
func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		// Only a defect in the encoded types leads here.
		s.log.Error("encode a JSON answer", "error", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	writeJSONBytes(w, status, bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// writeJSONBytes sends an encoded JSON document.
func writeJSONBytes(w http.ResponseWriter, status int, document []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(document)))
	w.WriteHeader(status)
	w.Write(document)
}

// setRetryAfter tells the client how long to wait, in whole seconds.
func setRetryAfter(w http.ResponseWriter, wait time.Duration) {
	if wait <= 0 {
		return
	}
	seconds := int((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
}

// boardDocument is the JSON form of the departure board. The order of the
// fields is part of the published format.
type boardDocument struct {
	Departures       []board.Row `json:"departures"`
	Error            *string     `json:"error"`
	DataAgeSeconds   board.Age   `json:"data_age_seconds"`
	LastUpdatedLabel string      `json:"last_updated_label"`
	MaxAgeSeconds    int         `json:"max_age_seconds"`
	RetryInSeconds   int         `json:"retry_in_seconds"`
	Expired          bool        `json:"expired"`
	Stale            bool        `json:"stale"`
	LastUpdated      *string     `json:"last_updated"`
	State            string      `json:"state"`
	// BoardHTML is the rendered list for the display page. Other clients
	// get the document without it.
	BoardHTML     *string `json:"board_html,omitempty"`
	Signal        string  `json:"signal"`
	ChangeSummary string  `json:"change_summary"`
}

func newBoardDocument(view board.View) boardDocument {
	doc := boardDocument{
		Departures:       view.Rows,
		DataAgeSeconds:   view.DataAge,
		LastUpdatedLabel: view.LastUpdatedLabel,
		MaxAgeSeconds:    view.MaxAgeSeconds,
		RetryInSeconds:   view.RetryInSeconds,
		Expired:          view.Expired,
		Stale:            view.Stale,
		State:            view.State,
		Signal:           view.Signal,
		ChangeSummary:    view.ChangeSummary,
	}
	if doc.Departures == nil {
		doc.Departures = []board.Row{} // a list, not null
	}
	if view.Error != "" {
		doc.Error = &view.Error
	}
	if !view.LastUpdated.IsZero() {
		updated := board.Timestamp(view.LastUpdated)
		doc.LastUpdated = &updated
	}
	return doc
}

// serveDepartures sends the board as data. It always answers 200: problems
// with the configuration or the timetable service are part of the board.
func (s *Server) serveDepartures(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, newBoardDocument(s.board.View(r.Context())))
}

// serveDisplay sends the board as data together with the rendered list, for
// the display page.
func (s *Server) serveDisplay(w http.ResponseWriter, r *http.Request) {
	view := s.board.View(r.Context())
	rendered, err := s.boardHTML(view)
	if err != nil {
		// Only a defect in the template leads here.
		s.log.Error("render the departure list", "error", err)
		http.Error(w, "Interner Fehler", http.StatusInternalServerError)
		return
	}
	doc := newBoardDocument(view)
	doc.BoardHTML = &rendered
	s.writeJSON(w, http.StatusOK, doc)
}
