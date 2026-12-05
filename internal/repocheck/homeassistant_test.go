package repocheck

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"go.yaml.in/yaml/v3"

	"github.com/tboock/hvv-anzeiger-go/internal/board"
	"github.com/tboock/hvv-anzeiger-go/internal/smarthome"
	"github.com/tboock/hvv-anzeiger-go/internal/webauth"
)

// packageDir holds the files that users copy into Home Assistant.
var packageDir = filepath.Join("..", "..", "home-assistant")

// readYAML decodes a file of the Home Assistant package. Values with the
// "!secret" tag decode as the name of the secret.
func readYAML(t *testing.T, name string) map[string]any {
	t.Helper()
	path := filepath.Join(packageDir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("yaml.Unmarshal(%s) = %v", path, err)
	}
	return document
}

// keysOf returns the names of the fields that v has as a JSON object.
func keysOf(v any) ([]string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("%T does not marshal to a JSON object: %v", v, err)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// restSensor returns the REST sensor called name.
func restSensor(document map[string]any, name string) (map[string]any, error) {
	sensors, _ := document["sensor"].([]any)
	for _, entry := range sensors {
		sensor, _ := entry.(map[string]any)
		if sensor["name"] == name {
			return sensor, nil
		}
	}
	return nil, fmt.Errorf("no sensor named %q", name)
}

// stringsIn returns every string below v, in document order.
func stringsIn(v any) []string {
	switch v := v.(type) {
	case string:
		return []string{v}
	case []any:
		var all []string
		for _, item := range v {
			all = append(all, stringsIn(item)...)
		}
		return all
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var all []string
		for _, key := range keys {
			all = append(all, stringsIn(v[key])...)
		}
		return all
	}
	return nil
}

// unknown returns the entries of used that are missing from known.
func unknown(used, known []string) []string {
	var missing []string
	for _, name := range used {
		if !slices.Contains(known, name) && !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// submatches returns the first group of every match of pattern in texts.
func submatches(pattern *regexp.Regexp, texts ...string) []string {
	var found []string
	for _, text := range texts {
		for _, match := range pattern.FindAllStringSubmatch(text, -1) {
			found = append(found, match[1])
		}
	}
	return found
}

func TestRESTSensorsKeepTLSAndAuthentication(t *testing.T) {
	document := readYAML(t, "hvv.yaml")

	for _, name := range []string{"HVV Board", "HVV Diagnostics"} {
		sensor, err := restSensor(document, name)
		if err != nil {
			t.Errorf("hvv.yaml: %v", err)
			continue
		}
		got := map[string]any{
			"platform":       sensor["platform"],
			"authentication": sensor["authentication"],
			"username":       sensor["username"],
			"verify_ssl":     sensor["verify_ssl"],
		}
		want := map[string]any{
			"platform":       "rest",
			"authentication": "basic",
			"username":       webauth.Username,
			"verify_ssl":     true,
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("sensor %q transport (-want +got):\n%s", name, diff)
		}
		for _, key := range []string{"resource", "password"} {
			if value, _ := sensor[key].(string); !strings.HasPrefix(value, "hvv_") {
				t.Errorf("sensor %q: %s = %v, want a reference to a secret named hvv_…", name, key, sensor[key])
			}
		}
	}
}

func TestRESTSensorsReadFieldsTheBackendWrites(t *testing.T) {
	document := readYAML(t, "hvv.yaml")
	snapshot, err := smarthome.Build(board.View{}, nil, time.Unix(1_800_000_000, 0), false)
	if err != nil {
		t.Fatalf("smarthome.Build() = %v", err)
	}
	valueField := regexp.MustCompile(`value_json\.(\w+)`)

	tests := []struct {
		sensor  string
		payload any
	}{
		{sensor: "HVV Board", payload: snapshot},
		{sensor: "HVV Diagnostics", payload: board.Status{}},
	}
	for _, test := range tests {
		t.Run(test.sensor, func(t *testing.T) {
			sensor, err := restSensor(document, test.sensor)
			if err != nil {
				t.Fatalf("hvv.yaml: %v", err)
			}
			written, err := keysOf(test.payload)
			if err != nil {
				t.Fatalf("keysOf(%T) = %v", test.payload, err)
			}
			template, _ := sensor["value_template"].(string)
			read := submatches(valueField, template)
			if len(read) == 0 {
				t.Errorf("value_template %q reads no field of the answer", template)
			}
			read = append(read, stringsIn(sensor["json_attributes"])...)

			if missing := unknown(read, written); len(missing) > 0 {
				t.Errorf("sensor reads fields %v that %T does not write; it writes %v", missing, test.payload, written)
			}
		})
	}
}

func TestTemplatesReadFieldsOfDepartureRows(t *testing.T) {
	written, err := keysOf(board.Row{})
	if err != nil {
		t.Fatalf("keysOf(board.Row) = %v", err)
	}
	texts := stringsIn(readYAML(t, "hvv.yaml")["template"])
	texts = append(texts, stringsIn(readYAML(t, "dashboard.yaml")["content"])...)
	rowField := regexp.MustCompile(`\brows?(?:\[0\])?\.(\w+)`)

	read := submatches(rowField, texts...)

	if len(read) == 0 {
		t.Fatal("the templates read no field of a departure row; the test no longer matches them")
	}
	if missing := unknown(read, written); len(missing) > 0 {
		t.Errorf("templates read row fields %v that board.Row does not write; it writes %v", missing, written)
	}
}

func TestTemplatesCompareWithStatesTheBackendReports(t *testing.T) {
	known := []string{
		smarthome.StateOK, smarthome.StateStale, smarthome.StateExpired, smarthome.StateNight, smarthome.StateUnavailable,
		string(board.Healthy), string(board.Degraded), string(board.Unavailable),
		// States that Home Assistant itself assigns to an entity.
		"unknown", "unavailable",
	}
	texts := stringsIn(readYAML(t, "hvv.yaml")["template"])
	texts = append(texts, stringsIn(readYAML(t, "dashboard.yaml")["content"])...)
	comparison := regexp.MustCompile(`(?:==|!=|\bin)\s*(\[[^\]]*\]|'[^']*')`)
	quoted := regexp.MustCompile(`'([^']*)'`)

	compared := submatches(quoted, submatches(comparison, texts...)...)

	if len(compared) == 0 {
		t.Fatal("the templates compare with no state; the test no longer matches them")
	}
	if missing := unknown(compared, known); len(missing) > 0 {
		t.Errorf("templates compare with states %v that the backend never reports", missing)
	}
}
