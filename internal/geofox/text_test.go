package geofox

import (
	"encoding/json"
	"testing"
)

func TestIsTruthy(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{raw: ``, want: false},
		{raw: `  `, want: false},
		{raw: `null`, want: false},
		{raw: `false`, want: false},
		{raw: `true`, want: true},
		{raw: `0`, want: false},
		{raw: `-0.0`, want: false},
		{raw: `0e5`, want: false},
		{raw: `1`, want: true},
		{raw: `-0.5`, want: true},
		{raw: `1e400`, want: true},
		{raw: `""`, want: false},
		{raw: `" "`, want: true},
		{raw: `"\u0000"`, want: true},
		{raw: `[]`, want: false},
		{raw: `[ ]`, want: false},
		{raw: `[0]`, want: true},
		{raw: `{}`, want: false},
		{raw: ` { } `, want: false},
		{raw: `{"a":null}`, want: true},
	}
	for _, test := range tests {
		if got := isTruthy(json.RawMessage(test.raw)); got != test.want {
			t.Errorf("isTruthy(%s) = %t, want %t", test.raw, got, test.want)
		}
	}
}

func TestTextOf(t *testing.T) {
	tests := []struct {
		raw        string
		want       string // textOf
		wantString string // stringOf
	}{
		{raw: ``},
		{raw: `null`},
		{raw: `true`},
		{raw: `false`},
		{raw: `[1]`},
		{raw: `{"a":1}`},
		{raw: `"Stra\u00dfe \"A\""`, want: `Straße "A"`, wantString: `Straße "A"`},
		{raw: ` "padded" `, want: "padded", wantString: "padded"},
		{raw: `"unterminated`},
		{raw: `42`, want: "42"},
		{raw: `-1.5`, want: "-1.5"},
	}
	for _, test := range tests {
		if got := textOf(json.RawMessage(test.raw)); got != test.want {
			t.Errorf("textOf(%s) = %q, want %q", test.raw, got, test.want)
		}
		if got := stringOf(json.RawMessage(test.raw)); got != test.wantString {
			t.Errorf("stringOf(%s) = %q, want %q", test.raw, got, test.wantString)
		}
	}
}

func TestElements(t *testing.T) {
	tests := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{raw: `[]`, want: 0, wantOK: true},
		{raw: ` [1, "a", {"b":[2]}, null] `, want: 4, wantOK: true},
		{raw: ``, wantOK: false},
		{raw: `{}`, wantOK: false},
		{raw: `"[1]"`, wantOK: false},
		{raw: `[1,`, wantOK: false},
	}
	for _, test := range tests {
		got, ok := elements(json.RawMessage(test.raw))
		if len(got) != test.want || ok != test.wantOK {
			t.Errorf("elements(%s) = %d elements, %t; want %d, %t", test.raw, len(got), ok, test.want, test.wantOK)
		}
	}
}

func TestIsStringOrInteger(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{raw: `"BUS"`, want: true},
		{raw: `7`, want: true},
		{raw: `-7`, want: true},
		{raw: `7.0`, want: false},
		{raw: `7e0`, want: false},
		{raw: `7E0`, want: false},
		{raw: `true`, want: false},
		{raw: `null`, want: false},
		{raw: `[]`, want: false},
		{raw: `{}`, want: false},
		{raw: ``, want: false},
	}
	for _, test := range tests {
		if got := isStringOrInteger(json.RawMessage(test.raw)); got != test.want {
			t.Errorf("isStringOrInteger(%s) = %t, want %t", test.raw, got, test.want)
		}
	}
}

func TestWholeNumber(t *testing.T) {
	tests := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{raw: `8`, want: 8, wantOK: true},
		{raw: `-8`, want: -8, wantOK: true},
		{raw: `8.9`, want: 8, wantOK: true},
		{raw: `-8.9`, want: -8, wantOK: true},
		{raw: `1e2`, want: 100, wantOK: true},
		{raw: ` 0 `, want: 0, wantOK: true},
		{raw: `2097152`, want: 2097152, wantOK: true},
		{raw: `2097153`, wantOK: false},
		{raw: `-1e30`, wantOK: false},
		{raw: `"8"`, wantOK: false},
		{raw: `true`, wantOK: false},
		{raw: `null`, wantOK: false},
		{raw: `[8]`, wantOK: false},
		{raw: ``, wantOK: false},
		{raw: `-`, wantOK: false},
	}
	for _, test := range tests {
		got, ok := wholeNumber(json.RawMessage(test.raw))
		if got != test.want || ok != test.wantOK {
			t.Errorf("wholeNumber(%s) = %d, %t; want %d, %t", test.raw, got, ok, test.want, test.wantOK)
		}
	}
}

func TestSafeText(t *testing.T) {
	var cases []struct {
		In    string `json:"in"`
		Limit int    `json:"limit"`
		Out   string `json:"out"`
	}
	readTestdata(t, "safe_text.json", &cases)
	for _, c := range cases {
		if got := safeText(c.In, c.Limit); got != c.Out {
			t.Errorf("safeText(%q, %d) = %q, want %q", c.In, c.Limit, got, c.Out)
		}
	}
}

func TestSafeTextWithoutRoom(t *testing.T) {
	if got := safeText("  text  ", 0); got != "" {
		t.Errorf(`safeText("  text  ", 0) = %q, want ""`, got)
	}
}

func TestNormalize(t *testing.T) {
	var cases []struct {
		In  string `json:"in"`
		Out string `json:"out"`
	}
	readTestdata(t, "normalize.json", &cases)
	for _, c := range cases {
		if got := Normalize(c.In); got != c.Out {
			t.Errorf("Normalize(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
}

func TestNormalizeTreatsPlainAndAccentedTextsAlike(t *testing.T) {
	tests := []struct {
		a, b string
	}{
		{a: "S  Elbgaustraße", b: "s elbgaustrasse"},
		{a: "MÜMMELMANNSBERG", b: "Mummelmannsberg"},
		{a: "Café\tCrème", b: " cafe creme "},
		{a: "U\x1cBahn", b: "u bahn"},
	}
	for _, test := range tests {
		if got, want := Normalize(test.a), Normalize(test.b); got != want {
			t.Errorf("Normalize(%q) = %q, Normalize(%q) = %q; want them equal", test.a, got, test.b, want)
		}
	}
}
