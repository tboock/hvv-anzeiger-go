package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
	"github.com/tboock/hvv-anzeiger-go/internal/geofox"
)

// Limits of the station fields, shared with the suggestion routes.
const (
	maxQueryLength     = 120
	maxCityLength      = 80
	maxStationIDLength = 160
)

const msgSettingsSaved = "Gespeichert. Die laufende Anwendung übernimmt die Änderung bei der nächsten Aktualisierung; ein Neustart ist nicht nötig."

// Field names of the settings form that do not belong to the configuration.
// They double as the names of their error markers.
const (
	fieldWebPassword    = "web_password"
	fieldGeofoxUser     = "user"
	fieldGeofoxPassword = "password"
)

// settingsData is the data of the settings page.
type settingsData struct {
	Notice string
	// DeviceToken is shown so that it can be copied to an ESP32 profile.
	DeviceToken string
	GeofoxUser  string
	// Errors holds the messages of the three fields outside the
	// configuration, by field name.
	Errors   map[string]string
	API      []settingField
	Display  []settingField
	Night    []settingField
	Stations []stationCard
	// Revision is the revision of the configuration file the page shows.
	Revision string
	// ConfigJSON is the configuration the script completes on submit.
	ConfigJSON string
	CSRF       string
	Script     template.JS
}

// The kinds of controls a setting can have.
const (
	controlInput     = "input"
	controlCheckbox  = "checkbox"
	controlYesNo     = "yesno"
	controlTimeMode  = "time_mode"
	controlMinuteFmt = "minute_unit"
)

// A settingField is one scalar setting with its control.
type settingField struct {
	// Path is the setting in the notation "section.key". It is the ID of
	// the control and the name of its error marker.
	Path        string
	Label       string
	Description string
	Control     string
	// InputType is the type of an input control: text, number or time.
	InputType string
	// Value and Default are the texts of an input control.
	Value   string
	Default string
	// On is the state of a checkbox or a yes/no selection.
	On    bool
	Error string
}

// A stationCard is one configured station with its routes.
type stationCard struct {
	Number int
	// Valid reports whether the station carries a Geofox ID.
	Valid        bool
	Name         string
	City         string
	ID           string
	Label        string
	ServiceTypes string // JSON list
	// SelectedLines is the JSON list of the routes that were chosen from
	// the Geofox line catalog.
	SelectedLines string
	Routes        []routeRow
	// ErrorField and RoutesErrorField name the error markers of the card.
	ErrorField       string
	Error            string
	RoutesErrorField string
	RoutesError      string

	// Length limits of the text inputs.
	MaxQueryLength     int
	MaxCityLength      int
	MaxStationIDLength int
}

// A routeRow is one route of a station.
type routeRow struct {
	Line        string
	Destination string
	LineID      string
	Product     string
	FilterMode  string
	FilterIDs   string // JSON list
}

// selectedLine is an entry of stationCard.SelectedLines, in the shape the
// page script expects.
type selectedLine struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Product          string   `json:"product"`
	FilterMode       string   `json:"filterMode"`
	FilterStationIDs []string `json:"filterStationIds"`
}

// showSettings sends the settings page for the active configuration.
func (s *Server) showSettings(w http.ResponseWriter, r *http.Request) {
	notice := ""
	if savedNotice(r) {
		notice = msgSettingsSaved
	}
	s.settingsPage(w, http.StatusOK, notice, nil)
}

// settingsPage sends the settings page for the active configuration with an
// optional notice. fieldErrors maps the names of error markers, as
// errorMarkers returns them, to the messages shown next to the fields.
//
// If the configuration cannot be read, there is nothing to edit; the answer
// is then an error page that points to the backups.
func (s *Server) settingsPage(w http.ResponseWriter, status int, notice string, fieldErrors map[string]string) {
	cfg, revision, err := s.store.Current()
	if err != nil {
		s.page(w, http.StatusInternalServerError, pageError, frame{Title: "Fehler"}, errorData{
			Heading:  "Konfiguration nicht lesbar",
			Message:  s.unreadableConfig(err),
			LinkURL:  "/config-backup",
			LinkText: "Sicherung & Wiederherstellung",
		})
		return
	}
	// The application ID is only a convenience on this page; if the file is
	// unreadable, saving will report it.
	credentials, err := geofox.LoadCredentials(s.credentialsPath, s.getenv)
	if err != nil {
		s.log.Warn("read the Geofox credentials for the settings page", "error", err)
	}
	data := settingsData{
		Notice:      notice,
		DeviceToken: s.auth.DeviceToken(),
		GeofoxUser:  credentials.User,
		Errors:      fieldErrors,
		API:         apiFields(cfg.API, fieldErrors),
		Display:     displayFields(cfg.Display, fieldErrors),
		Night:       nightFields(cfg.NightShutdown, fieldErrors),
		Revision:    revision,
		ConfigJSON:  compactJSON(cfg),
		CSRF:        s.csrf,
		Script:      s.pages.settingsScript,
	}
	for i, station := range cfg.Stations {
		data.Stations = append(data.Stations, newStationCard(station, i, fieldErrors))
	}
	if len(data.Stations) == 0 {
		// The script clones the first card to add a station.
		data.Stations = []stationCard{newStationCard(config.Station{City: "Hamburg"}, 0, fieldErrors)}
	}
	s.page(w, status, pageSettings, frame{Title: "Einstellungen"}, data)
}

// unreadableConfig explains in German why the active configuration cannot be
// shown.
func (s *Server) unreadableConfig(err error) string {
	var invalid *config.ValidationError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// The message of the error names a local path.
		return msgConfigMissing
	case errors.As(err, &invalid):
		return invalid.Message
	}
	s.log.Error("read the configuration for the settings page", "error", err)
	return "Die Konfigurationsdatei ist nicht lesbar."
}

// errorMarkers returns the names of the markers on the settings page that
// show a message about field, a setting in the notation of
// [config.ValidationError].
//
// A problem inside a station is shown on its card; a problem with its routes
// is shown there and next to the routes. The result is empty if the page has
// no marker for the field; the message then only appears in the notice.
func errorMarkers(field string) []string {
	if rest, found := strings.CutPrefix(field, "stations["); found {
		index, tail, found := strings.Cut(rest, "]")
		if !found {
			return nil
		}
		if _, err := strconv.Atoi(index); err != nil {
			return nil
		}
		station := "stations[" + index + "]"
		if strings.HasPrefix(tail, ".routes") {
			return []string{station, station + ".routes"}
		}
		return []string{station}
	}
	switch field {
	case fieldWebPassword, fieldGeofoxUser, fieldGeofoxPassword:
		return []string{field}
	}
	if _, known := settingDescriptions[field]; known {
		return []string{field}
	}
	return nil
}

// settingDescriptions explains every scalar setting below its control.
var settingDescriptions = map[string]string{
	"api.base_url":                "Offizielle HTTPS-Adresse der Geofox-Schnittstelle.",
	"api.version":                 "API-Version des Geofox-Vertrags.",
	"api.refresh_seconds":         "Sekunden zwischen Abfragen; mindestens 15.",
	"api.request_timeout_seconds": "Maximale Wartezeit pro Anfrage.",
	"api.max_departures":          "Sichtbare Abfahrten; 1 bis 5.",
	"api.max_time_offset_minutes": "Wie weit in die Zukunft gesucht wird.",
	"api.max_stale_age_minutes":   "Wie lange alte Daten sichtbar bleiben.",
	"display.show_station_label":  "Blendet das blaue Haltestellen-Kürzel bei jeder Abfahrt aus. Bei mehreren Haltestellen ist dann nicht mehr direkt erkennbar, zu welcher Haltestelle eine Abfahrt gehört.",
	"display.time_mode":           "Minuten bis Abfahrt oder konkrete Abfahrtszeit; gilt für Dashboard und angeschlossene Anzeigen. Der reine Web-Displaymodus zeigt immer die absolute Abfahrtszeit.",
	"display.minute_unit":         "Einheit für den Countdown; bei Abfahrtszeit nicht relevant.",
	"night_shutdown.enabled":      "Pausiert nachts Abfragen für angeschlossene Anzeigen.",
	"night_shutdown.start":        "Beginn in Hamburger Ortszeit (HH:MM).",
	"night_shutdown.end":          "Ende in Hamburger Ortszeit (HH:MM).",
}

// input returns a setting with a text, number or time input.
func input(path, inputType, value, fallback string, fieldErrors map[string]string) settingField {
	return settingField{
		Path:        path,
		Label:       path,
		Description: settingDescriptions[path],
		Control:     controlInput,
		InputType:   inputType,
		Value:       value,
		Default:     fallback,
		Error:       fieldErrors[path],
	}
}

// choice returns a setting with a control other than an input.
func choice(path, control, value string, on bool, fieldErrors map[string]string) settingField {
	return settingField{
		Path:        path,
		Label:       path,
		Description: settingDescriptions[path],
		Control:     control,
		Value:       value,
		On:          on,
		Error:       fieldErrors[path],
	}
}

func apiFields(api config.API, fieldErrors map[string]string) []settingField {
	timeout := strconv.FormatFloat(api.RequestTimeoutSeconds, 'g', -1, 64)
	return []settingField{
		input("api.base_url", "text", api.BaseURL, "https://gti.geofox.de/gti/public", fieldErrors),
		input("api.version", "number", strconv.Itoa(api.Version), "63", fieldErrors),
		input("api.refresh_seconds", "number", strconv.Itoa(api.RefreshSeconds), "15", fieldErrors),
		input("api.request_timeout_seconds", "number", timeout, "8", fieldErrors),
		input("api.max_departures", "number", strconv.Itoa(api.MaxDepartures), "5", fieldErrors),
		input("api.max_time_offset_minutes", "number", strconv.Itoa(api.MaxTimeOffsetMinutes), "90", fieldErrors),
		input("api.max_stale_age_minutes", "number", strconv.Itoa(api.MaxStaleAgeMinutes), "5", fieldErrors),
	}
}

func displayFields(display config.Display, fieldErrors map[string]string) []settingField {
	label := choice("display.show_station_label", controlCheckbox, "", display.ShowStationLabel, fieldErrors)
	label.Label = "Haltestellen-Label anzeigen"
	return []settingField{
		label,
		choice("display.time_mode", controlTimeMode, display.TimeMode, false, fieldErrors),
		choice("display.minute_unit", controlMinuteFmt, display.MinuteUnit, false, fieldErrors),
	}
}

func nightFields(night config.NightShutdown, fieldErrors map[string]string) []settingField {
	return []settingField{
		choice("night_shutdown.enabled", controlYesNo, "", night.Enabled, fieldErrors),
		input("night_shutdown.start", "time", night.Start, "21:00", fieldErrors),
		input("night_shutdown.end", "time", night.End, "06:30", fieldErrors),
	}
}

// newStationCard describes the station at position index of the list.
func newStationCard(station config.Station, index int, fieldErrors map[string]string) stationCard {
	marker := "stations[" + strconv.Itoa(index) + "]"
	card := stationCard{
		Number:           index + 1,
		Valid:            station.ID != "",
		Name:             station.Name,
		City:             station.City,
		ID:               station.ID,
		Label:            station.Label,
		ServiceTypes:     compactJSON(nonNil(station.ServiceTypes)),
		ErrorField:       marker,
		Error:            fieldErrors[marker],
		RoutesErrorField: marker + ".routes",
		RoutesError:      fieldErrors[marker+".routes"],

		MaxQueryLength:     maxQueryLength,
		MaxCityLength:      maxCityLength,
		MaxStationIDLength: maxStationIDLength,
	}
	selected := []selectedLine{}
	for _, route := range station.Routes {
		card.Routes = append(card.Routes, routeRow{
			Line:        route.Line,
			Destination: route.Destination,
			LineID:      route.LineID,
			Product:     route.Product,
			FilterMode:  route.FilterMode,
			FilterIDs:   compactJSON(nonNil(route.FilterStationIDs)),
		})
		if route.LineID != "" {
			selected = append(selected, selectedLine{
				ID:               route.LineID,
				Name:             route.Line,
				Product:          route.Product,
				FilterMode:       route.FilterMode,
				FilterStationIDs: nonNil(route.FilterStationIDs),
			})
		}
	}
	card.SelectedLines = compactJSON(selected)
	return card
}

// nonNil returns list, or an empty list in place of nil, so that it encodes
// as a JSON list.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// compactJSON encodes a value of the page for its script. Characters that
// matter to HTML are left alone; the template escapes them for their place.
func compactJSON(v any) string {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		// Only values that always encode are passed in.
		return "null"
	}
	return strings.TrimSuffix(buf.String(), "\n")
}
