package config

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestDiff(t *testing.T) {
	var pairs []struct {
		Name    string  `json:"name"`
		Before  *string `json:"before"`
		After   string  `json:"after"`
		Changes []struct {
			Field  string `json:"field"`
			Before any    `json:"before"`
			After  any    `json:"after"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(readGolden(t, "diff.json"), &pairs); err != nil {
		t.Fatalf("parse diff.json: %v", err)
	}
	// JSON has one number type, so the values in diff.json are float64.
	number := func(value any) any {
		if n, ok := value.(int); ok {
			return float64(n)
		}
		return value
	}
	for _, pair := range pairs {
		t.Run(pair.Name, func(t *testing.T) {
			var before *Config
			if pair.Before != nil {
				var err error
				if before, err = Parse([]byte(*pair.Before)); err != nil {
					t.Fatalf("Parse(before) = %v", err)
				}
			}
			after, err := Parse([]byte(pair.After))
			if err != nil {
				t.Fatalf("Parse(after) = %v", err)
			}
			want := []Change{}
			for _, change := range pair.Changes {
				want = append(want, Change{Field: change.Field, Before: change.Before, After: change.After})
			}
			got := Diff(before, after)
			for i := range got {
				got[i].Before, got[i].After = number(got[i].Before), number(got[i].After)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Diff() (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDiffTreatsNilAsEmpty(t *testing.T) {
	config := exampleConfig(t)

	if got := Diff(config, config); len(got) != 0 || got == nil {
		t.Errorf("Diff(config, config) = %#v, want an empty, non-nil list", got)
	}
	added := Diff(nil, config)
	removed := Diff(config, nil)
	if len(added) == 0 || len(added) != len(removed) {
		t.Fatalf("Diff(nil, config) lists %d settings and Diff(config, nil) %d, want the same non-zero count", len(added), len(removed))
	}
	for i := range added {
		if added[i].Before != nil || removed[i].After != nil || added[i].Field != removed[i].Field {
			t.Errorf("setting %d: added %+v, removed %+v; want mirrored entries", i, added[i], removed[i])
		}
	}
	data, err := json.Marshal(Diff(config, config))
	if err != nil || string(data) != "[]" {
		t.Errorf("json.Marshal(Diff(config, config)) = %s, %v; want []", data, err)
	}
}
