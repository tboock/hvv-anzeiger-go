package firmwaretest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestProducerRebuildsSnapshot(t *testing.T) {
	in := loadInputs(t)
	// tests/firmware/test_board.cpp reads this file and expects exactly the
	// departures it describes.
	want := string(readFile(t, filepath.Join("testdata", "snapshot.json")))

	got, err := in.displayPayload(in.Snapshot.Now, in.Snapshot.Departures)

	if err != nil {
		t.Fatalf("displayPayload(snapshot) = %v", err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("displayPayload(snapshot) differs from testdata/snapshot.json (-want +got):\n%s", diff)
	}
}

func TestProducerRebuildsRenderInputs(t *testing.T) {
	in := loadInputs(t)

	for _, c := range in.Visual.Cases {
		t.Run(c.Name, func(t *testing.T) {
			path := filepath.Join("testdata", "cases", c.Name+".input.json")
			var want any
			if err := json.Unmarshal(readFile(t, path), &want); err != nil {
				t.Fatalf("json.Unmarshal(%s) = %v", path, err)
			}

			input, err := in.renderInput(c)
			if err != nil {
				t.Fatalf("renderInput(%q) = %v", c.Name, err)
			}
			got, err := decoded(input)
			if err != nil {
				t.Fatalf("decoded(renderInput(%q)) = %v", c.Name, err)
			}

			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("renderInput(%q) differs from %s (-want +got):\n%s", c.Name, path, diff)
			}
		})
	}
}

func TestEveryRecordedCaseHasInputs(t *testing.T) {
	in := loadInputs(t)
	var want []string
	for _, c := range in.Visual.Cases {
		want = append(want, c.Name+".input.json", c.Name+".ops.json")
	}
	slices.Sort(want)

	paths, err := filepath.Glob(filepath.Join("testdata", "cases", "*"))
	if err != nil {
		t.Fatalf("filepath.Glob(testdata/cases/*) = %v", err)
	}
	var got []string
	for _, path := range paths {
		got = append(got, filepath.Base(path))
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("files in testdata/cases do not match the cases of testdata/inputs.json (-want +got):\n%s", diff)
	}
}

func TestFontsMatchFrozenMetrics(t *testing.T) {
	// The firmware truncates text by glyph advances. The host programs take
	// them from testdata/metrics.json, which was measured from these fonts.
	path := filepath.Join("testdata", "fonts.json")
	var fonts map[string]struct {
		SHA256 string `json:"sha256"`
		Bytes  int    `json:"bytes"`
	}
	if err := json.Unmarshal(readFile(t, path), &fonts); err != nil {
		t.Fatalf("json.Unmarshal(%s) = %v", path, err)
	}
	if len(fonts) == 0 {
		t.Fatalf("%s lists no fonts", path)
	}

	for name, want := range fonts {
		data := readFile(t, filepath.Join(repoRoot, filepath.FromSlash(name)))
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want.SHA256 || len(data) != want.Bytes {
			t.Errorf("%s has SHA-256 %s and %d bytes, want %s and %d as recorded in %s.\n%s",
				name, got, len(data), want.SHA256, want.Bytes, path, strings.Join([]string{
					"The glyph advances in testdata/metrics.json were measured from the recorded font and are stale now.",
					"Measure the advance of every glyph listed there again for the new font, as ESPHome renders it",
					"(FreeType, whole pixels, no kerning), update metrics.json and fonts.json, and record the draw",
					"operations again as described in doc.go.",
				}, "\n"))
		}
	}
}
