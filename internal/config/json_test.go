package config

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestDecodeRejectsWhatEncodingJSONWouldRepair(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantOK  bool
	}{
		{name: "object", payload: `{"a": [1, 2.5, "x", true, false, null]}`, wantOK: true},
		{name: "byte order mark", payload: "\xef\xbb\xbf{}", wantOK: true},
		{name: "two byte order marks", payload: "\xef\xbb\xbf\xef\xbb\xbf{}", wantOK: false},
		{name: "duplicate key", payload: `{"a": 1, "a": 2}`, wantOK: false},
		{name: "duplicate key in nested object", payload: `{"a": [{"b": 1, "b": 1}]}`, wantOK: false},
		{name: "same key in sibling objects", payload: `[{"a": 1}, {"a": 2}]`, wantOK: true},
		{name: "invalid UTF-8", payload: "{\"a\": \"\xff\"}", wantOK: false},
		{name: "not a number", payload: `{"a": NaN}`, wantOK: false},
		{name: "infinity", payload: `{"a": -Infinity}`, wantOK: false},
		{name: "trailing data", payload: `{} {}`, wantOK: false},
		{name: "trailing comma", payload: `[1,]`, wantOK: false},
		{name: "empty", payload: ``, wantOK: false},
		{name: "nesting at the limit", payload: strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth), wantOK: true},
		{name: "nesting beyond the limit", payload: strings.Repeat("[", maxDepth+1) + strings.Repeat("]", maxDepth+1), wantOK: false},
		{name: "object nesting beyond the limit", payload: strings.Repeat(`{"a":`, maxDepth+1) + "1" + strings.Repeat("}", maxDepth+1), wantOK: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := decode([]byte(test.payload), MaxBytes)
			if test.wantOK && err != nil {
				t.Errorf("decode() = %v, want nil", err)
			}
			if !test.wantOK {
				if got := messageOf(err); got != msgInvalidJSON {
					t.Errorf("decode() message = %q, want %q", got, msgInvalidJSON)
				}
			}
		})
	}
}

func TestDecodeDistinguishesIntegersFromOtherNumbers(t *testing.T) {
	root, err := decode([]byte(`[8, -0, 8.0, 1e2, 1E2, 12345678901234567890]`), MaxBytes)
	if err != nil {
		t.Fatalf("decode() = %v", err)
	}
	want := []kind{kindInt, kindInt, kindFloat, kindFloat, kindFloat, kindInt}
	var got []kind
	for _, item := range root.items {
		got = append(got, item.kind)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("kinds of [8, -0, 8.0, 1e2, 1E2, 12345678901234567890] (-want +got):\n%s", diff)
	}
}

func TestDecodeFlagsLoneSurrogates(t *testing.T) {
	// ~ stands for the two characters that introduce a UTF-16 escape.
	const escape = "\x5cu"
	tests := []struct {
		literal string
		want    bool
	}{
		{literal: `"plain"`, want: false},
		{literal: `"~d83d~de8c"`, want: false},
		{literal: `"~D83D~DE8C"`, want: false},
		{literal: `"bus ~d83d~de8c stop"`, want: false},
		{literal: `"~00e4~00DF"`, want: false},
		{literal: `"\\ud800"`, want: false},
		{literal: `"~d800"`, want: true},
		{literal: `"~dc00"`, want: true},
		{literal: `"~d83d"`, want: true},
		{literal: `"~d83dx"`, want: true},
		{literal: `"~d83d\n"`, want: true},
		{literal: `"~d83d~0041"`, want: true},
		{literal: `"~d83d~d83d"`, want: true},
		{literal: `"~de8c~d83d"`, want: true},
		{literal: `"\\~d800"`, want: true},
	}
	for _, test := range tests {
		literal := strings.ReplaceAll(test.literal, "~", escape)
		// The literal follows a key, so the scan starts behind separators.
		root, err := decode([]byte(`{"key" : `+literal+`, "list": ["ok", `+literal+`]}`), MaxBytes)
		if err != nil {
			t.Errorf("decode(%s) = %v, want nil", literal, err)
			continue
		}
		value, _ := root.lookup("key")
		if value.lone != test.want {
			t.Errorf("decode(%s) flags a lone surrogate = %t, want %t", literal, value.lone, test.want)
		}
		list, _ := root.lookup("list")
		if list.items[0].lone || list.items[1].lone != test.want {
			t.Errorf("decode(%s) in a list flags %t and %t, want false and %t",
				literal, list.items[0].lone, list.items[1].lone, test.want)
		}
	}
}

func TestEncodeFileEscapesOnlyWhatJSONRequires(t *testing.T) {
	const lineSeparator = "\xe2\x80\xa8" // U+2028, legal in JSON text
	doc := objectNode(
		member{"text", stringNode("quote \" backslash \\ \b\f\n\r\t \x01\x1f \x7f <&> " + lineSeparator + " ä 🚌")},
		member{"empty list", listNode()},
		member{"empty object", objectNode()},
		member{"numbers", listNode(intNode(-3), floatNode(2), floatNode(2.5))},
		member{"null", node{}},
	)

	got, err := encodeFile(doc, MaxBytes)

	if err != nil {
		t.Fatalf("encodeFile() = %v", err)
	}
	const escape = "\x5cu"
	want := "{\n" +
		`  "text": "quote \" backslash \\ \b\f\n\r\t ` + escape + "0001" + escape + "001f \x7f <&> " + lineSeparator + " ä 🚌\",\n" +
		`  "empty list": [],` + "\n" +
		`  "empty object": {},` + "\n" +
		`  "numbers": [` + "\n    -3,\n    2,\n    2.5\n  ],\n" +
		`  "null": null` + "\n}\n"
	if diff := cmp.Diff(want, string(got)); diff != "" {
		t.Errorf("encodeFile() (-want +got):\n%s", diff)
	}
	if again, err := decode(got, MaxBytes); err != nil || !cmp.Equal(generic(doc), generic(again)) {
		t.Errorf("decode(encodeFile(doc)) = %v, %v; want the document back", generic(again), err)
	}

	_, err = encodeFile(doc, 10)
	if got := messageOf(err); got != "Datei ist zu groß (höchstens 0 KiB)" {
		t.Errorf("encodeFile(limit 10) message = %q, want %q", got, "Datei ist zu groß (höchstens 0 KiB)")
	}
}
