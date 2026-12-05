package config

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CurrentSchemaVersion is the schema of every document this release reads
// and writes.
//
// The number only grows and is never reused. Adding, renaming or removing a
// setting needs the next number, because a reader refuses every other version
// rather than guess what its settings meant. The fixture of the schema,
// testdata/v2-minimal.json with testdata/v2-expected.json, is frozen with it.
const CurrentSchemaVersion = 2

// Formats of the two kinds of backup envelopes.
const (
	exportFormat  = "hvv-anzeiger-config"
	privateFormat = "hvv-anzeiger-private-backup"
)

// kindSet is the set of JSON kinds a field accepts.
type kindSet uint8

func kinds(accepted ...kind) kindSet {
	var set kindSet
	for _, k := range accepted {
		set |= 1 << k
	}
	return set
}

func (s kindSet) has(k kind) bool { return s&(1<<k) != 0 }

// fieldSpec names one setting and the JSON kinds it may hold.
type fieldSpec struct {
	name  string
	kinds kindSet
}

// sectionSpec describes one top-level object of the schema. The defaults are
// part of the schema: they say what an omitted setting means.
type sectionSpec struct {
	name     string
	fields   []fieldSpec
	defaults []member
}

// schema is the field allowlist of a configuration document. A document
// consists of the sections and the list "stations".
type schema struct {
	sections []sectionSpec
	station  []fieldSpec
	route    []fieldSpec
}

// currentSchema returns the schema with the number [CurrentSchemaVersion].
//
// A station without "city" is in Hamburg, and one without "label" is labeled
// with the first letter of its name; see [schema.read] for these and the
// other defaults inside stations.
func currentSchema() schema {
	integer, text, boolean, list := kinds(kindInt), kinds(kindString), kinds(kindBool), kinds(kindList)
	optionalText := kinds(kindString, kindNull)
	return schema{
		sections: []sectionSpec{
			{
				name: "api",
				fields: []fieldSpec{
					{"base_url", text},
					{"version", integer},
					{"refresh_seconds", integer},
					{"request_timeout_seconds", kinds(kindInt, kindFloat)},
					{"max_departures", integer},
					{"max_time_offset_minutes", integer},
					{"max_stale_age_minutes", integer},
				},
				defaults: []member{
					{"version", intNode(63)},
					{"refresh_seconds", intNode(15)},
					{"request_timeout_seconds", intNode(8)},
					{"max_departures", intNode(5)},
					{"max_time_offset_minutes", intNode(90)},
					{"max_stale_age_minutes", intNode(5)},
				},
			},
			{
				name: "display",
				fields: []fieldSpec{
					{"show_station_label", boolean},
					{"time_mode", text},
					{"minute_unit", text},
				},
				defaults: []member{
					{"show_station_label", boolNode(true)},
					{"time_mode", stringNode("countdown")},
					{"minute_unit", stringNode("min")},
				},
			},
			{
				name: "night_shutdown",
				fields: []fieldSpec{
					{"enabled", boolean},
					{"start", text},
					{"end", text},
				},
				defaults: []member{
					{"enabled", boolNode(false)},
					{"start", stringNode("21:00")},
					{"end", stringNode("06:30")},
				},
			},
		},
		station: []fieldSpec{
			{"name", text},
			{"city", text},
			{"id", optionalText},
			{"label", text},
			{"serviceTypes", list},
			{"routes", list},
		},
		route: []fieldSpec{
			{"line", text},
			{"destination", text},
			{"line_id", optionalText},
			{"product", optionalText},
			{"filter_mode", optionalText},
			{"filter_station_ids", list},
		},
	}
}

// projectFields copies the members of raw in the order of fields. A member
// that is not among fields is an error: that is how credentials and stray
// settings never become part of a configuration.
func projectFields(raw node, fields []fieldSpec, path string) (node, error) {
	if raw.kind != kindObject {
		return node{}, invalid(path, "Konfigurationsabschnitt muss ein JSON-Objekt sein")
	}
	for _, m := range raw.members {
		if !hasField(fields, m.key) {
			return node{}, unknownField(path, m.key)
		}
	}
	result := node{kind: kindObject}
	for _, field := range fields {
		value, ok := raw.lookup(field.name)
		if !ok {
			continue
		}
		if !field.kinds.has(value.kind) {
			return node{}, invalid(path+"."+field.name, "Ungültiger Datentyp für %s", field.name)
		}
		if value.lone || hasLoneItem(value) {
			return node{}, invalid(path+"."+field.name, "Text enthält ungültige Unicode-Zeichen")
		}
		result.members = append(result.members, member{key: field.name, value: value})
	}
	return result, nil
}

func hasField(fields []fieldSpec, name string) bool {
	for _, field := range fields {
		if field.name == name {
			return true
		}
	}
	return false
}

func hasLoneItem(list node) bool {
	for _, item := range list.items {
		if item.lone {
			return true
		}
	}
	return false
}

func allStrings(list node) bool {
	for _, item := range list.items {
		if item.kind != kindString {
			return false
		}
	}
	return true
}

// project reduces a document, which must be a JSON object, to the fields of
// the schema in their order.
func (s schema) project(raw node) (node, error) {
	for _, m := range raw.members {
		if m.key != "stations" && !s.hasSection(m.key) {
			return node{}, unknownField("", m.key)
		}
	}
	result := node{kind: kindObject}
	for _, section := range s.sections {
		value, ok := raw.lookup(section.name)
		if !ok {
			continue
		}
		projected, err := projectFields(value, section.fields, section.name)
		if err != nil {
			return node{}, err
		}
		result.members = append(result.members, member{key: section.name, value: projected})
	}
	stations, _ := raw.lookup("stations")
	if stations.kind != kindList {
		return node{}, invalid("stations", "stations muss eine Liste sein")
	}
	projectedStations := node{kind: kindList}
	for i, station := range stations.items {
		path := fmt.Sprintf("stations[%d]", i)
		cleaned, err := projectFields(station, s.station, path)
		if err != nil {
			return node{}, err
		}
		if types, ok := cleaned.lookup("serviceTypes"); ok && !allStrings(types) {
			return node{}, invalid(path+".serviceTypes", "Verkehrsmittel müssen Textwerte sein")
		}
		routes, _ := cleaned.lookup("routes")
		projectedRoutes := node{kind: kindList}
		for _, route := range routes.items {
			item, err := projectFields(route, s.route, path+".routes")
			if err != nil {
				return node{}, err
			}
			if ids, ok := item.lookup("filter_station_ids"); ok && !allStrings(ids) {
				return node{}, invalid(path+".routes.filter_station_ids", "Filter-IDs müssen Textwerte sein")
			}
			projectedRoutes.items = append(projectedRoutes.items, item)
		}
		cleaned.set("routes", projectedRoutes)
		projectedStations.items = append(projectedStations.items, cleaned)
	}
	result.members = append(result.members, member{key: "stations", value: projectedStations})
	return result, nil
}

func (s schema) hasSection(name string) bool {
	for _, section := range s.sections {
		if section.name == name {
			return true
		}
	}
	return false
}

// read projects a document to the schema and fills in the defaults of the
// settings it omits. The result has every section and every field, ready for
// [build].
func (s schema) read(raw node) (node, error) {
	if raw.kind != kindObject || !raw.has("api") || !raw.has("display") {
		return node{}, invalid("", msgNeedsSections)
	}
	result, err := s.project(raw)
	if err != nil {
		return node{}, err
	}
	for _, section := range s.sections {
		merged := objectNode(append([]member(nil), section.defaults...)...)
		given, _ := result.lookup(section.name)
		for _, m := range given.members {
			merged.set(m.key, m.value)
		}
		result.set(section.name, merged)
	}
	stations, _ := result.lookup("stations")
	for i := range stations.items {
		station := &stations.items[i]
		station.setDefault("city", stringNode("Hamburg"))
		station.setDefault("id", node{})
		label, _ := station.lookup("label")
		if label.text == "" {
			name, _ := station.lookup("name")
			label.text = firstRune(name.text)
		}
		station.set("label", stringNode(labelText(label.text)))
		station.setDefault("serviceTypes", listNode())
		routes, _ := station.lookup("routes")
		for j := range routes.items {
			route := &routes.items[j]
			route.setDefault("destination", stringNode(""))
			route.setDefault("line_id", node{})
			route.setDefault("product", node{})
			route.setDefault("filter_mode", node{})
			route.setDefault("filter_station_ids", listNode())
		}
	}
	return result, nil
}

// parse validates a decoded document and returns its configuration. This is
// the one check behind every reader and writer, so nothing can be imported or
// saved that the service would refuse to load.
func parse(raw node) (*Config, error) {
	doc, err := currentSchema().read(raw)
	if err != nil {
		return nil, err
	}
	return build(doc)
}

// normalize validates a configuration that may have been assembled or edited
// in memory and returns it in canonical form.
func normalize(config *Config) (*Config, error) {
	return parse(config.tree())
}

// importDocument reads an exported backup of the current schema.
func importDocument(data []byte) (*Config, error) {
	raw, err := decode(data, MaxBytes)
	if err != nil {
		return nil, err
	}
	format, hasFormat := raw.lookup("format")
	version, hasVersion := raw.lookup("schema_version")
	config, hasConfig := raw.lookup("config")
	if raw.has("api") && raw.has("display") && raw.has("stations") && !hasFormat && !hasVersion {
		return nil, unsupportedSchema("Datei ist eine Konfigurationsdatei und keine exportierte Sicherung. " +
			"Sie kann config.json direkt ersetzen; ein früheres Format wandelt hvv-anzeiger config-convert vorher um")
	}
	if raw.kind != kindObject || len(raw.members) != 3 || !hasVersion || !hasConfig ||
		format.kind != kindString || format.lone || format.text != exportFormat {
		return nil, invalid("", "Keine unterstützte HVV-Konfigurationssicherung")
	}
	switch declared := schemaNumber(version); {
	case declared == CurrentSchemaVersion:
		return parse(config)
	case declared > 0 && declared < CurrentSchemaVersion:
		return nil, unsupportedSchema("Sicherung hat ein früheres Schema; hvv-anzeiger config-convert wandelt sie in das aktuelle um")
	}
	return nil, unsupportedSchema(msgUnknownSchema)
}

// schemaNumber returns the version a backup declares, or 0 if the value is
// not an integer; no schema has that number.
func schemaNumber(version node) int {
	if version.kind != kindInt {
		return 0
	}
	number, err := strconv.Atoi(version.literal)
	if err != nil {
		return 0
	}
	return number
}

// export renders a validated configuration as a backup file.
func export(config *Config) ([]byte, error) {
	envelope := objectNode(
		member{"format", stringNode(exportFormat)},
		member{"schema_version", intNode(CurrentSchemaVersion)},
		member{"config", config.tree()},
	)
	return encodeFile(envelope, MaxBytes)
}

// trimSpace removes white space from both ends of s. Besides Unicode white
// space that covers the four ASCII separator controls, which configuration
// files have always been read without.
func trimSpace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
	})
}

// labelText normalizes a station label for the display.
func labelText(label string) string {
	// strings.ToUpper maps rune by rune and keeps ß, which has been written
	// as SS in upper case since the first release.
	return strings.ReplaceAll(strings.ToUpper(trimSpace(label)), "ß", "SS")
}

func firstRune(s string) string {
	_, size := utf8.DecodeRuneInString(s)
	return s[:size]
}
