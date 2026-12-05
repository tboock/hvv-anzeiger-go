package geofox

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// caseFold folds case for comparisons. The folding Caser is stateless and
// safe for concurrent use, so one value serves the whole package.
var caseFold = cases.Fold()

// Normalize returns s in the form used to compare station, line and
// destination names: case folded (with ß as ss), compatibility decomposed
// with combining marks removed, and with every run of white space collapsed
// to one space. "S Elbgaustraße" and "s  elbgaustrasse" normalize alike.
func Normalize(s string) string {
	if isASCII(s) {
		return collapseSpace(strings.ToLower(s))
	}
	decomposed := norm.NFKD.String(caseFold.String(s))
	var b strings.Builder
	b.Grow(len(decomposed))
	for i := 0; i < len(decomposed); {
		_, size := utf8.DecodeRuneInString(decomposed[i:])
		if norm.NFKD.PropertiesString(decomposed[i:]).CCC() == 0 {
			b.WriteString(decomposed[i : i+size])
		}
		i += size
	}
	return collapseSpace(b.String())
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// collapseSpace trims s and replaces each run of white space by one space.
func collapseSpace(s string) string {
	return strings.Join(strings.FieldsFunc(s, isSpace), " ")
}

// isSpace reports whether r is white space for trimming and splitting. Beyond
// [unicode.IsSpace] it covers the information separators U+001C to U+001F,
// which the files and responses handled here have always treated as space.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func trimSpace(s string) string {
	return strings.TrimFunc(s, isSpace)
}

// safeText makes text from Geofox fit for display and logs: every
// non-printable character becomes a space, the result is trimmed and cut to
// at most limit characters.
func safeText(s string, limit int) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, s)
	cleaned = strings.Trim(cleaned, " ")
	if utf8.RuneCountInString(cleaned) <= limit {
		return cleaned
	}
	end := 0
	for range limit {
		_, size := utf8.DecodeRuneInString(cleaned[end:])
		end += size
	}
	return cleaned[:end]
}

// isTruthy reports whether the JSON value raw counts as present: it is not
// missing, null, false, zero, an empty string, an empty array or an empty
// object. Geofox responses are read with this leniency throughout.
func isTruthy(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case 'n', 'f':
		return false
	case 't':
		return true
	case '"':
		return len(raw) > 2
	case '[', '{':
		return len(bytes.TrimSpace(raw[1:len(raw)-1])) > 0
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err != nil {
		return true
	}
	return number != 0
}

// textOf returns the text of a JSON string or number; every other value
// yields the empty string.
func textOf(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return ""
		}
		return s
	case 'n', 't', 'f', '[', '{':
		return ""
	}
	return string(raw)
}

// isObject reports whether raw holds a JSON object.
func isObject(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && raw[0] == '{'
}

// elements returns the elements of a JSON array. The second result is false
// if raw is not an array.
func elements(raw json.RawMessage) ([]json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, false
	}
	return items, true
}
