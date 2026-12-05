package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}
}

func readFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read test file: %v", err)
	}
	return data
}

// readGolden returns the content of a file in testdata.
func readGolden(tb testing.TB, name string) []byte {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatalf("read test data: %v", err)
	}
	return data
}

// exampleFile returns the content of a configuration file with two stations.
func exampleFile(t *testing.T) []byte {
	t.Helper()
	return readGolden(t, "config-example.json")
}

// exampleConfig returns the configuration that exampleFile holds.
func exampleConfig(t *testing.T) *Config {
	t.Helper()
	config, err := Parse(exampleFile(t))
	if err != nil {
		t.Fatalf("Parse(example) = %v", err)
	}
	return config
}

// messageOf returns the user message of a rejected document. For any other
// error, and for nil, it returns a description in angle brackets, which never
// equals a real message.
func messageOf(err error) string {
	var rejection *ValidationError
	if !errors.As(err, &rejection) {
		return fmt.Sprintf("<%T: %v>", err, err)
	}
	return rejection.Message
}

// generic converts a node to the shape encoding/json decodes into.
func generic(n node) any {
	switch n.kind {
	case kindList:
		list := []any{}
		for _, item := range n.items {
			list = append(list, generic(item))
		}
		return list
	case kindObject:
		object := map[string]any{}
		for _, m := range n.members {
			object[m.key] = generic(m.value)
		}
		return object
	case kindInt, kindFloat:
		value, _ := n.number()
		return value
	}
	return n.plain()
}
