package web

import (
	"bytes"
	"html/template"
	"math"
	"net/http"
	"strconv"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/linestyle"
)

// A rowView is one departure as the list shows it.
type rowView struct {
	// Style is the token of the line badge style.
	Style       string
	Line        string
	Station     string
	Destination string
	// Delay is the note about a delay, or empty.
	Delay     string
	Cancelled bool
	// Time is the text of the time column and DateTime its exact value.
	Time     string
	DateTime string
	// Countdown is the note below the time, or empty.
	Countdown string
}

// rowViews prepares departures for the list. With absolute set, the time
// column shows the clock time whatever the configured time mode is, as
// displays that are read from a distance need it.
func rowViews(rows []board.Row, absolute bool) []rowView {
	views := make([]rowView, 0, len(rows))
	for _, row := range rows {
		view := rowView{
			Style:       linestyle.For(row.Line, row.Product).Token,
			Line:        row.Line,
			Station:     row.Station,
			Destination: row.Destination,
			Cancelled:   row.Cancelled,
			Time:        row.DisplayTime,
			DateTime:    board.Timestamp(row.DepartureTime),
		}
		if row.DelaySeconds > 0 {
			minutes := max(1, int(math.Ceil(float64(row.DelaySeconds)/60)))
			view.Delay = "Verspätung: +" + strconv.Itoa(minutes) + " min"
		}
		if absolute {
			view.Time = row.Time
		} else if row.TimeMode != "departure_time" && row.Minutes != 0 {
			view.Countdown = "in " + strconv.Itoa(row.Minutes) + " min"
		}
		views = append(views, view)
	}
	return views
}

// boardView is the list of departures of the display mode.
type boardView struct {
	// Expired reports that the data is too old to show.
	Expired bool
	Rows    []rowView
}

func newBoardView(view board.View) boardView {
	return boardView{Expired: view.Expired, Rows: rowViews(view.Rows, true)}
}

// boardHTML renders the list of departures of the display mode on its own.
// The display page replaces its list with it on every refresh.
func (s *Server) boardHTML(view board.View) (string, error) {
	var buf bytes.Buffer
	if err := s.pages.board.ExecuteTemplate(&buf, "board", newBoardView(view)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// ageSeconds returns an age as a number of seconds, or the fallback if it is
// not known.
func ageSeconds(age board.Age, unknown string) string {
	if !age.Known {
		return unknown
	}
	return strconv.Itoa(age.Seconds)
}

// dashboardData is the data of the dashboard.
type dashboardData struct {
	Error       string
	State       string
	LastUpdated string
	// Age is the age of the data in seconds, or a word if it is unknown.
	Age     string
	RetryIn int
	Rows    []rowView
}

// showDashboard sends the page with the departures in the configured time
// mode.
func (s *Server) showDashboard(w http.ResponseWriter, r *http.Request) {
	view := s.board.View(r.Context())
	s.page(w, http.StatusOK, pageDashboard, frame{Title: "Abfahrten"}, dashboardData{
		Error:       view.Error,
		State:       view.State,
		LastUpdated: view.LastUpdatedLabel,
		Age:         ageSeconds(view.DataAge, "unbekannt"),
		RetryIn:     view.RetryInSeconds,
		Rows:        rowViews(view.Rows, false),
	})
}

// displayData is the data of the display mode.
type displayData struct {
	State       string
	LastUpdated string
	// Age is the age of the data in words; AgeSeconds is its number of
	// seconds for the script, or empty if it is unknown.
	Age        string
	AgeSeconds string
	MaxAge     int
	RetryIn    int
	Signal     string
	Board      boardView
	Script     template.JS
}

// showDisplay sends the page for wall displays, which refreshes itself.
func (s *Server) showDisplay(w http.ResponseWriter, r *http.Request) {
	view := s.board.View(r.Context())
	age := "unbekannt"
	if view.DataAge.Known {
		age = strconv.Itoa(view.DataAge.Seconds) + " Sekunden"
	}
	s.page(w, http.StatusOK, pageDisplay, frame{Title: "Displaymodus", BodyClass: "display-page"}, displayData{
		State:       view.State,
		LastUpdated: view.LastUpdatedLabel,
		Age:         age,
		AgeSeconds:  ageSeconds(view.DataAge, ""),
		MaxAge:      view.MaxAgeSeconds,
		RetryIn:     view.RetryInSeconds,
		Signal:      view.Signal,
		Board:       newBoardView(view),
		Script:      s.pages.displayScript,
	})
}
