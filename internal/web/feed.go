package web

import (
	"context"
	"net/http"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/smarthome"
)

// snapshot builds the snapshot of the board for Home Assistant and displays.
//
// During the configured night window it does not ask for the board, so that
// no display keeps the timetable service busy while it shows nothing.
func (s *Server) snapshot(ctx context.Context) (smarthome.Payload, error) {
	now := time.Now().In(s.location)
	cfg, _, err := s.store.Current()
	if err != nil {
		// Without a configuration there is nothing to show; the snapshot
		// says so. The settings page explains what is wrong with the file.
		return smarthome.Build(board.View{}, nil, now, false)
	}
	if cfg.NightShutdown.Active(now) {
		return smarthome.Build(board.View{}, cfg, now, true)
	}
	view := s.board.View(ctx)
	return smarthome.Build(view, cfg, time.Now().In(s.location), false)
}

// snapshotFailed answers a snapshot that could not be built. That only
// happens if the display payload exceeds the size display firmware accepts.
func (s *Server) snapshotFailed(w http.ResponseWriter, err error) {
	s.log.Error("build the snapshot for displays", "error", err)
	s.writeJSON(w, http.StatusInternalServerError, errorDocument{Error: "Anzeigedaten sind zu groß"})
}

// errorDocument is a JSON answer that only carries a German message.
type errorDocument struct {
	Error string `json:"error"`
}

// serveSmartHome sends the snapshot for Home Assistant.
func (s *Server) serveSmartHome(w http.ResponseWriter, r *http.Request) {
	payload, err := s.snapshot(r.Context())
	if err != nil {
		s.snapshotFailed(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, payload)
}

// serveDeviceFeed sends the display payload of the snapshot as it is, for
// ESP32 boards that poll the backend directly.
func (s *Server) serveDeviceFeed(w http.ResponseWriter, r *http.Request) {
	payload, err := s.snapshot(r.Context())
	if err != nil {
		s.snapshotFailed(w, err)
		return
	}
	writeJSONBytes(w, http.StatusOK, []byte(payload.DisplayPayload))
}
