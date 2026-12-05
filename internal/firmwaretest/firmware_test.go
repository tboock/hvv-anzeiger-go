//go:build firmware

package firmwaretest

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "record the draw operations of the current firmware in testdata/cases/*.ops.json")

// A toolchain builds the host programs of the firmware.
type toolchain struct {
	// compiler is the C++ compiler command.
	compiler string
	// arduinoJSON is the src directory of the ArduinoJson library.
	arduinoJSON string
}

// hostToolchain returns the toolchain that the environment names. It skips
// the test if no ArduinoJson directory is given.
func hostToolchain(t *testing.T) toolchain {
	t.Helper()
	dir := os.Getenv("HVV_ARDUINOJSON")
	if dir == "" {
		t.Skip("HVV_ARDUINOJSON is not set; set it to the src directory of ArduinoJson v7 to build the firmware host programs (see doc.go)")
	}
	if _, err := os.Stat(filepath.Join(dir, "ArduinoJson.h")); err != nil {
		t.Fatalf("HVV_ARDUINOJSON=%q is not the src directory of ArduinoJson: %v", dir, err)
	}
	compiler := os.Getenv("CXX")
	if compiler == "" {
		compiler = "g++"
	}
	return toolchain{compiler: compiler, arduinoJSON: dir}
}

// build compiles the host program tests/firmware/<source> with the flags of
// the CI and returns the path of the executable, which lives as long as the
// test.
func (tc toolchain) build(t *testing.T, source string) string {
	t.Helper()
	harness := filepath.Join(repoRoot, "tests", "firmware")
	executable := filepath.Join(t.TempDir(), strings.TrimSuffix(source, ".cpp"))
	// Compiler commands such as "ccache g++" carry arguments of their own.
	command := strings.Fields(tc.compiler)
	command = append(command,
		"-std=c++17", "-Wall", "-Wextra", "-Werror",
		"-I", harness,
		"-I", tc.arduinoJSON,
		filepath.Join(harness, source),
		"-o", executable,
	)
	output, err := exec.CommandContext(t.Context(), command[0], command[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s = %v\n%s", strings.Join(command, " "), err, output)
	}
	return executable
}

func TestHostPrograms(t *testing.T) {
	tc := hostToolchain(t)

	tests := []struct {
		name   string
		source string
		// input returns the path of the file the program reads.
		input func(t *testing.T) string
		// env holds environment variables the program needs.
		env []string
	}{
		{
			name:   "board protocol with the snapshot of the backend",
			source: "test_board.cpp",
			input:  func(*testing.T) string { return filepath.Join("testdata", "snapshot.json") },
		},
		{
			name:   "Geofox client with the request table of the backend",
			source: "test_geofox.cpp",
			input:  geofoxCasesFile,
			// The firmware formats request times in the zone its clock is
			// configured with, see esphome/packages/geofox.yaml.
			env: []string{"TZ=Europe/Berlin"},
		},
		{
			name:   "line styles with the matrix of the backend",
			source: "test_linestyle.cpp",
			input: func(*testing.T) string {
				return filepath.Join(repoRoot, "internal", "linestyle", "testdata", "styles.json")
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			program := tc.build(t, test.source)
			input := test.input(t)

			command := exec.CommandContext(t.Context(), program, input)
			command.Env = append(os.Environ(), test.env...)
			output, err := command.CombinedOutput()

			if err != nil {
				t.Errorf("%s %s = %v, want exit status 0\n%s", test.source, input, err, output)
			}
		})
	}
}

func TestDrawOperations(t *testing.T) {
	tc := hostToolchain(t)
	render := tc.build(t, "render_board.cpp")
	in := loadInputs(t)
	metrics := readFile(t, filepath.Join("testdata", "metrics.json"))

	for _, c := range in.Visual.Cases {
		t.Run(c.Name, func(t *testing.T) {
			input, err := in.renderInput(c)
			if err != nil {
				t.Fatalf("renderInput(%q) = %v", c.Name, err)
			}
			input.Metrics = metrics
			document, err := json.Marshal(input)
			if err != nil {
				t.Fatalf("json.Marshal(renderInput(%q)) = %v", c.Name, err)
			}
			inputPath := filepath.Join(t.TempDir(), c.Name+".json")
			if err := os.WriteFile(inputPath, document, 0o600); err != nil {
				t.Fatalf("os.WriteFile(%q) = %v", inputPath, err)
			}

			var stderr bytes.Buffer
			command := exec.CommandContext(t.Context(), render, inputPath)
			command.Stderr = &stderr
			output, err := command.Output()
			if err != nil {
				t.Fatalf("render_board %s = %v\n%s", c.Name, err, stderr.String())
			}

			ops, err := decodeOperations(output)
			if err != nil {
				t.Fatalf("decodeOperations(output of render_board %s) = %v\n%s", c.Name, err, output)
			}
			for _, err := range violations(c.Name, ops) {
				t.Errorf("render_board %s: %v", c.Name, err)
			}

			recorded := filepath.Join("testdata", "cases", c.Name+".ops.json")
			if *update {
				formatted, err := formatOperations(output)
				if err != nil {
					t.Fatalf("formatOperations(output of render_board %s) = %v", c.Name, err)
				}
				if err := os.WriteFile(recorded, formatted, 0o644); err != nil {
					t.Fatalf("os.WriteFile(%q) = %v", recorded, err)
				}
				return
			}
			var want, got any
			if err := json.Unmarshal(readFile(t, recorded), &want); err != nil {
				t.Fatalf("json.Unmarshal(%s) = %v", recorded, err)
			}
			if err := json.Unmarshal(output, &got); err != nil {
				t.Fatalf("json.Unmarshal(output of render_board %s) = %v", c.Name, err)
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("render_board %s draws other operations than %s records (-want +got):\n%s\n"+
					"If the firmware changed on purpose, record them again with -update (see doc.go).", c.Name, recorded, diff)
			}
		})
	}
}

// formatOperations returns the JSON list that render_board.cpp prints in the
// layout of the recorded files: one operation per line, each exactly as the
// firmware's display adapter wrote it.
func formatOperations(output []byte) ([]byte, error) {
	var ops []json.RawMessage
	if err := json.Unmarshal(output, &ops); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("[\n")
	for i, op := range ops {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.Write(op)
	}
	b.WriteString("\n]\n")
	return b.Bytes(), nil
}
