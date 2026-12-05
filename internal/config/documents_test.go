package config

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "record what the readers return as the expectations in testdata/documents.json")

// documentsPath is the file that TestDocuments reads and, with -update,
// rewrites.
var documentsPath = filepath.Join("testdata", "documents.json")

// A document is one entry of testdata/documents.json: an input and what each
// reader makes of it.
//
// The file holds one document per line. To add a document, append a line with
// its name and input, run
//
//	go test ./internal/config -run TestDocuments -update
//
// and review the recorded expectations like any other change.
type document struct {
	Name string `json:"name"`
	// Input is the content of the document. Content that is not valid UTF-8
	// is given as InputBase64 instead.
	Input       string `json:"input"`
	InputBase64 string `json:"input_base64"`
	// PadSpaces is the number of spaces that follow the input, for documents
	// at the size limit.
	PadSpaces int `json:"pad_spaces"`

	// WantParse is what Parse returns for the input.
	WantParse result `json:"want_parse"`
	// WantImport is what Import returns for the input.
	WantImport result `json:"want_import"`
}

// content returns the bytes of the document.
func (d document) content() ([]byte, error) {
	data := []byte(d.Input)
	if d.InputBase64 != "" {
		var err error
		if data, err = base64.StdEncoding.DecodeString(d.InputBase64); err != nil {
			return nil, fmt.Errorf("input_base64: %v", err)
		}
	}
	return append(data, strings.Repeat(" ", d.PadSpaces)...), nil
}

// A result is the outcome of reading a document: either the configuration
// that was read, or the rejection.
type result struct {
	// Config is the configuration as Encode writes it.
	Config fileText `json:"config"`
	// Message and Field are those of the *ValidationError.
	Message string `json:"message"`
	Field   string `json:"field"`
}

// fileText is the content of a configuration file. In documents.json it is
// stored as a JSON value instead of as a string full of escapes.
type fileText string

func (f *fileText) UnmarshalJSON(data []byte) error {
	var text bytes.Buffer
	if err := json.Indent(&text, data, "", "  "); err != nil {
		return err
	}
	text.WriteByte('\n')
	*f = fileText(text.String())
	return nil
}

// node returns the result as it is stored in documents.json.
func (r result) node() (node, error) {
	if r.Config == "" {
		stored := objectNode(member{"message", stringNode(r.Message)})
		if r.Field != "" {
			stored.set("field", stringNode(r.Field))
		}
		return stored, nil
	}
	config, err := decode([]byte(r.Config), MaxBytes)
	if err != nil {
		return node{}, err
	}
	return objectNode(member{"config", config}), nil
}

// resultOf turns what a reader returned into a result. It fails for errors
// that are not a rejection of the document.
func resultOf(config *Config, err error) (result, error) {
	if err != nil {
		var rejection *ValidationError
		if !errors.As(err, &rejection) {
			return result{}, fmt.Errorf("error = %v, want a *ValidationError", err)
		}
		return result{Message: rejection.Message, Field: rejection.Field}, nil
	}
	text, err := Encode(config)
	if err != nil {
		return result{}, fmt.Errorf("returned a configuration that Encode rejects: %v", err)
	}
	return result{Config: fileText(text)}, nil
}

func loadDocuments(tb testing.TB) []document {
	tb.Helper()
	data, err := os.ReadFile(documentsPath)
	if err != nil {
		tb.Fatalf("read documents.json: %v", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var documents []document
	if err := decoder.Decode(&documents); err != nil {
		tb.Fatalf("parse documents.json: %v", err)
	}
	names := make(map[string]bool)
	for _, doc := range documents {
		if names[doc.Name] {
			tb.Fatalf("documents.json names %q twice", doc.Name)
		}
		names[doc.Name] = true
	}
	return documents
}

// line returns the document as one line of documents.json. The line is
// written with the encoder of this package: encoding/json would escape
// characters of a recorded configuration that Encode writes as they are.
func (d document) line() ([]byte, error) {
	stored := objectNode(member{"name", stringNode(d.Name)})
	if d.Input != "" {
		stored.set("input", stringNode(d.Input))
	}
	if d.InputBase64 != "" {
		stored.set("input_base64", stringNode(d.InputBase64))
	}
	if d.PadSpaces != 0 {
		stored.set("pad_spaces", intNode(d.PadSpaces))
	}
	for _, want := range []struct {
		key    string
		result result
	}{
		{key: "want_parse", result: d.WantParse},
		{key: "want_import", result: d.WantImport},
	} {
		recorded, err := want.result.node()
		if err != nil {
			return nil, fmt.Errorf("%s of %q: %v", want.key, d.Name, err)
		}
		stored.set(want.key, recorded)
	}
	return appendCompact(nil, stored), nil
}

// writeDocuments stores the documents one per line, so that an update changes
// exactly the lines of the documents whose results changed.
func writeDocuments(path string, documents []document) error {
	var file bytes.Buffer
	file.WriteString("[\n")
	for i, doc := range documents {
		line, err := doc.line()
		if err != nil {
			return err
		}
		file.Write(line)
		if i < len(documents)-1 {
			file.WriteByte(',')
		}
		file.WriteByte('\n')
	}
	file.WriteString("]\n")
	return os.WriteFile(path, file.Bytes(), 0o644)
}

func TestDocuments(t *testing.T) {
	documents := loadDocuments(t)
	for i := range documents {
		doc := &documents[i]
		t.Run(doc.Name, func(t *testing.T) {
			input, err := doc.content()
			if err != nil {
				t.Fatalf("documents.json: %v", err)
			}
			readers := []struct {
				name string
				read func([]byte) (*Config, error)
				want *result
			}{
				{name: "Parse", read: Parse, want: &doc.WantParse},
				{name: "Import", read: Import, want: &doc.WantImport},
			}
			for _, reader := range readers {
				got, err := resultOf(reader.read(input))
				if err != nil {
					t.Errorf("%s() %v", reader.name, err)
					continue
				}
				if *update {
					*reader.want = got
					continue
				}
				if diff := cmp.Diff(*reader.want, got); diff != "" {
					t.Errorf("%s() (-want +got):\n%s", reader.name, diff)
				}
			}
		})
	}
	if !*update {
		return
	}
	if t.Failed() {
		t.Fatalf("documents.json not updated: some results cannot be recorded")
	}
	if err := writeDocuments(documentsPath, documents); err != nil {
		t.Fatalf("update documents.json: %v", err)
	}
}
