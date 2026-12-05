package config

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// FuzzDecode checks the strict decoder against encoding/json: it never
// accepts what the standard library calls invalid, and what it accepts
// survives a round trip through the encoder.
func FuzzDecode(f *testing.F) {
	for _, entry := range seeds(f) {
		f.Add(entry)
	}
	f.Add([]byte(`{"a":"🚌","b":[1e2,-0,null,true],"c":{}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		root, err := decode(data, MaxBytes)
		if err != nil {
			return
		}
		if !json.Valid(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))) {
			t.Fatalf("decode() accepted input that encoding/json rejects")
		}
		encoded, err := encodeFile(root, maxSnapshotBytes*8)
		if err != nil {
			t.Fatalf("encodeFile(decoded) = %v", err)
		}
		again, err := decode(encoded, maxSnapshotBytes*8)
		if err != nil {
			t.Fatalf("decode(encodeFile(decoded)) = %v\n%s", err, encoded)
		}
		if diff := cmp.Diff(generic(root), generic(again)); diff != "" {
			t.Fatalf("document changed in a round trip (-first +second):\n%s", diff)
		}
	})
}

// FuzzParse checks that every accepted configuration can be written and read
// back unchanged, whichever way it came in.
func FuzzParse(f *testing.F) {
	for _, entry := range seeds(f) {
		f.Add(entry)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for name, parse := range map[string]func([]byte) (*Config, error){
			"Parse":  Parse,
			"Import": Import,
		} {
			config, err := parse(data)
			if err != nil {
				continue
			}
			encoded, err := Encode(config)
			if err != nil {
				t.Fatalf("Encode(%s(data)) = %v", name, err)
			}
			again, err := Parse(encoded)
			if err != nil {
				t.Fatalf("Parse(Encode(%s(data))) = %v\n%s", name, err, encoded)
			}
			if diff := cmp.Diff(config, again); diff != "" {
				t.Fatalf("configuration changed in a round trip through %s (-first +second):\n%s", name, diff)
			}
		}
	})
}

// seeds returns the documents of testdata/documents.json as fuzz seeds.
func seeds(f *testing.F) [][]byte {
	f.Helper()
	var inputs [][]byte
	for _, doc := range loadDocuments(f) {
		// Seeds stay small; the documents at the size limit are padded.
		if doc.PadSpaces > 0 || len(doc.Input) >= 4096 {
			continue
		}
		input, err := doc.content()
		if err != nil {
			f.Fatalf("documents.json: %s: %v", doc.Name, err)
		}
		inputs = append(inputs, input)
	}
	return inputs
}
