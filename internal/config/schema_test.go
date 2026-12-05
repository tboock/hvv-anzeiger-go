package config

// Tests of what a stored document promises: the schema names every setting of
// the Go types, the fixture of the schema keeps its meaning, and a document
// of another schema version is refused instead of being guessed at.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func fieldNames(fields []fieldSpec) []string {
	var names []string
	for _, field := range fields {
		names = append(names, field.name)
	}
	sort.Strings(names)
	return names
}

// jsonFields returns the names a struct uses in JSON.
func jsonFields(value any) []string {
	var names []string
	typ := reflect.TypeOf(value)
	for i := range typ.NumField() {
		names = append(names, typ.Field(i).Tag.Get("json"))
	}
	sort.Strings(names)
	return names
}

func TestNewConfigurationFieldsRequireSchemaChange(t *testing.T) {
	current := currentSchema()
	types := map[string]any{"api": API{}, "display": Display{}, "night_shutdown": NightShutdown{}}
	parts := []string{"stations"}
	for _, section := range current.sections {
		parts = append(parts, section.name)
		model, ok := types[section.name]
		if !ok {
			t.Errorf("schema section %q has no Go type", section.name)
			continue
		}
		if diff := cmp.Diff(fieldNames(section.fields), jsonFields(model)); diff != "" {
			t.Errorf("fields of %s differ from the Go type (-schema +type):\n%s", section.name, diff)
		}
	}
	sort.Strings(parts)
	if diff := cmp.Diff(parts, jsonFields(Config{})); diff != "" {
		t.Errorf("sections differ from Config (-schema +type):\n%s", diff)
	}
	if diff := cmp.Diff(fieldNames(current.station), jsonFields(Station{})); diff != "" {
		t.Errorf("station fields differ from Station (-schema +type):\n%s", diff)
	}
	if diff := cmp.Diff(fieldNames(current.route), jsonFields(Route{})); diff != "" {
		t.Errorf("route fields differ from Route (-schema +type):\n%s", diff)
	}
}

// TestFixtureIsReadAsRecorded reads the fixture of the schema: an export that
// leaves out every optional setting, v2-minimal.json, and the configuration
// file it stands for, v2-expected.json.
func TestFixtureIsReadAsRecorded(t *testing.T) {
	minimal := readGolden(t, "v2-minimal.json")
	var envelope struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(minimal, &envelope); err != nil {
		t.Fatalf("parse v2-minimal.json: %v", err)
	}
	if envelope.SchemaVersion != CurrentSchemaVersion {
		t.Errorf("v2-minimal.json declares schema %d, want %d", envelope.SchemaVersion, CurrentSchemaVersion)
	}

	config, err := Import(minimal)
	if err != nil {
		t.Fatalf("Import(v2-minimal.json) = %v, want nil", err)
	}
	encoded, err := Encode(config)
	if err != nil {
		t.Fatalf("Encode(Import(v2-minimal.json)) = %v", err)
	}

	var got, want any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("parse the encoded configuration: %v", err)
	}
	if err := json.Unmarshal(readGolden(t, "v2-expected.json"), &want); err != nil {
		t.Fatalf("parse v2-expected.json: %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Import(v2-minimal.json) differs from v2-expected.json (-want +got):\n%s", diff)
	}
}

func TestPublishedFixturesAreFrozen(t *testing.T) {
	// The fixture documents what a released version wrote and read. Changing
	// it hides an incompatibility instead of fixing it; add a new schema.
	frozen := map[string]string{
		"v2-minimal.json":  "320a24b9da12822895ed0fde9877c58aaa58d966558993ff1033037abbb81ec9",
		"v2-expected.json": "58e89dc5ed48c8cf1d3f80f2bf93fd55669cbdc4b86427fbdfc8e14f8e1374f9",
	}
	for name, want := range frozen {
		sum := sha256.Sum256(readGolden(t, name))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("SHA-256 of %s = %s, want %s", name, got, want)
		}
	}
}

func TestImportRejectsWhatIsNotABackupOfTheCurrentSchema(t *testing.T) {
	const (
		unknown = "Unbekanntes Sicherungsschema; nicht angewendet"
		earlier = "Sicherung hat ein früheres Schema; hvv-anzeiger config-convert wandelt sie in das aktuelle um"
		bare    = "Datei ist eine Konfigurationsdatei und keine exportierte Sicherung. " +
			"Sie kann config.json direkt ersetzen; ein früheres Format wandelt hvv-anzeiger config-convert vorher um"
	)
	// declaring returns the fixture with another value as its schema version.
	declaring := func(version string) []byte {
		return []byte(strings.Replace(string(readGolden(t, "v2-minimal.json")),
			`"schema_version": 2`, `"schema_version": `+version, 1))
	}
	tests := []struct {
		name    string
		payload []byte
		want    string
	}{
		{name: "next version", payload: declaring("3"), want: unknown},
		{name: "distant version", payload: declaring("999"), want: unknown},
		{name: "version beyond int", payload: declaring("99999999999999999999"), want: unknown},
		{name: "earlier version", payload: declaring("1"), want: earlier},
		{name: "version zero", payload: declaring("0"), want: unknown},
		{name: "negative version", payload: declaring("-1"), want: unknown},
		{name: "version as text", payload: declaring(`"2"`), want: unknown},
		{name: "version with a fraction", payload: declaring("2.0"), want: unknown},
		{name: "configuration file without envelope", payload: exampleFile(t), want: bare},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Import(test.payload)

			var rejection *ValidationError
			if !errors.As(err, &rejection) || !errors.Is(err, ErrUnsupportedSchema) {
				t.Fatalf("Import() error = %v, want a *ValidationError wrapping ErrUnsupportedSchema", err)
			}
			if rejection.Message != test.want {
				t.Errorf("Import() message = %q, want %q", rejection.Message, test.want)
			}
		})
	}
}

func TestImportReadsWhatExportWrote(t *testing.T) {
	example := exampleConfig(t)
	exported, err := Export(example)
	if err != nil {
		t.Fatalf("Export() = %v", err)
	}

	got, err := Import(exported)

	if err != nil {
		t.Fatalf("Import(Export(config)) = %v, want nil", err)
	}
	if diff := cmp.Diff(example, got); diff != "" {
		t.Errorf("Import(Export(config)) (-want +got):\n%s", diff)
	}
}
