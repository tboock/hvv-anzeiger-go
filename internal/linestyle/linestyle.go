// Package linestyle maps public transport lines to a fixed catalog of badge
// styles.
//
// Line names and product codes come from an external service. Every input is
// reduced to one of sixteen allowlisted styles, so that no external text ever
// reaches a stylesheet or a display payload as a color, shape or class name.
// The web pages and the display contract for ESP32 boards share this catalog.
package linestyle

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// Shape is the outline of a line badge.
type Shape string

// The badge outlines in use.
const (
	Pointed   Shape = "pointed"   // parallelogram, used for buses and ferries
	Circle    Shape = "circle"    // used for S-Bahn and AKN
	Rectangle Shape = "rectangle" // used for U-Bahn and regional trains
	Rounded   Shape = "rounded"   // fallback for everything else
)

// declaration returns the CSS declaration that draws the outline.
func (s Shape) declaration() string {
	switch s {
	case Pointed:
		return "clip-path:polygon(12% 0,100% 0,88% 100%,0 100%);"
	case Circle:
		return "border-radius:999px;"
	case Rectangle:
		return "border-radius:3px;"
	}
	return "border-radius:7px;" // Rounded
}

// Style describes how to draw the badge of a line.
type Style struct {
	// Token identifies the style. It is safe to use as a CSS class suffix.
	Token string
	Shape Shape
	// Background and Foreground are colors in 0xRRGGBB form.
	Background uint32
	Foreground uint32
}

const (
	red   = 0xd52b2f
	white = 0xffffff
	black = 0x090b0d
)

// Positions in catalog. The order is the order of the rules in [CSS].
const (
	bus = iota
	u1
	u2
	u3
	u4
	sbahn
	s2
	s3
	s5
	s7
	akn
	regional
	xpress
	night
	ferry
	neutral
)

// catalog holds every style. It is never modified.
var catalog = [...]Style{
	bus:      {Token: "bus", Shape: Pointed, Background: red, Foreground: white},
	u1:       {Token: "u1", Shape: Rectangle, Background: 0x1d75b8, Foreground: white},
	u2:       {Token: "u2", Shape: Rectangle, Background: red, Foreground: white},
	u3:       {Token: "u3", Shape: Rectangle, Background: 0xf4c20d, Foreground: black},
	u4:       {Token: "u4", Shape: Rectangle, Background: 0x00a6d6, Foreground: white},
	sbahn:    {Token: "sbahn", Shape: Circle, Background: 0x168447, Foreground: white},
	s2:       {Token: "s2", Shape: Circle, Background: 0xc2188b, Foreground: white},
	s3:       {Token: "s3", Shape: Circle, Background: 0x7b3f98, Foreground: white},
	s5:       {Token: "s5", Shape: Circle, Background: 0x154273, Foreground: white},
	s7:       {Token: "s7", Shape: Circle, Background: 0xe87511, Foreground: white},
	akn:      {Token: "akn", Shape: Circle, Background: 0xe87511, Foreground: white},
	regional: {Token: "regional", Shape: Rectangle, Background: 0x59636e, Foreground: white},
	xpress:   {Token: "xpress", Shape: Pointed, Background: 0x006a9b, Foreground: white},
	night:    {Token: "night", Shape: Pointed, Background: 0x473b8f, Foreground: white},
	ferry:    {Token: "ferry", Shape: Pointed, Background: 0x007c91, Foreground: white},
	neutral:  {Token: "neutral", Shape: Rounded, Background: 0x59636e, Foreground: white},
}

// For returns the style for a line name such as "U3" or "X35" and the product
// code reported with it, such as "METROBUS". The product may be empty.
//
// Case, spaces and punctuation are ignored. Input that matches no rule,
// including an empty line name, gets the neutral style.
func For(line, product string) Style {
	return catalog[match(key(line), key(product))]
}

// All returns every style in the order of the rules in [CSS].
func All() []Style {
	return slices.Clone(catalog[:])
}

// CSS returns one rule per style for the class "line-badge-" followed by the
// style's token.
func CSS() string {
	var b strings.Builder
	for _, s := range catalog {
		fmt.Fprintf(&b, ".line-badge-%s{background:#%06x;color:#%06x;%s}",
			s.Token, s.Background, s.Foreground, s.Shape.declaration())
	}
	return b.String()
}

// match returns the catalog position for a line and a product that were both
// reduced with key. The first matching rule wins, so the order matters.
func match(line, product string) int {
	if line == "" {
		return neutral
	}
	switch line {
	case "U1":
		return u1
	case "U2":
		return u2
	case "U3":
		return u3
	case "U4":
		return u4
	case "S2":
		return s2
	case "S3":
		return s3
	case "S5":
		return s5
	case "S7":
		return s7
	}
	switch {
	case numbered(line, "U", 1) || product == "U" || product == "UBAHN" || product == "SUBWAY":
		return u1
	case numbered(line, "S", 1) || product == "S" || product == "SBAHN" || product == "SBAN":
		return sbahn
	case numbered(line, "A", 1) || product == "A" || product == "AKN":
		return akn
	case numbered(line, "RE", 0) || numbered(line, "RB", 0) ||
		product == "RE" || product == "RB" || product == "REGIONAL" || product == "REGIONALBAHN":
		return regional
	case product == "FAEHRE" || product == "FAHRE" || product == "FERRY" || product == "HAFENFAEHRE":
		return ferry
	case product == "XPRESS" || product == "XPRESSBUS" || product == "XBUS" || numbered(line, "X", 1):
		return xpress
	case product == "NACHT" || product == "NACHTBUS" || product == "NIGHTBUS" || numbered(line, "N", 1):
		return night
	case product == "BUS" || product == "METROBUS" || busNumber(line):
		return bus
	}
	return neutral
}

// numbered reports whether s is prefix followed by nothing but decimal digits,
// and by at least minDigits of them.
func numbered(s, prefix string, minDigits int) bool {
	rest, found := strings.CutPrefix(s, prefix)
	if !found {
		return false
	}
	n, ok := countDigits(rest)
	return ok && n >= minDigits
}

// busNumber reports whether s is a bus line: an optional "M", one to four
// decimal digits and an optional letter from A to Z, as in "M5", "184" or
// "17A".
func busNumber(s string) bool {
	s = strings.TrimPrefix(s, "M")
	if n := len(s); n > 0 && 'A' <= s[n-1] && s[n-1] <= 'Z' {
		s = s[:n-1]
	}
	n, ok := countDigits(s)
	return ok && 1 <= n && n <= 4
}

// countDigits returns the number of characters in s and whether all of them
// are decimal digits. Digits of every script count, not only "0" to "9".
func countDigits(s string) (n int, ok bool) {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return 0, false
		}
		n++
	}
	return n, true
}

// key reduces external text to the form the rules in match compare against:
// upper case, with everything but letters and numbers removed.
func key(s string) string {
	var b strings.Builder
	for _, r := range s {
		if expansion, ok := asciiUpper[r]; ok {
			b.WriteString(expansion)
			continue
		}
		if r = unicode.ToUpper(r); unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// asciiUpper lists the characters whose full Unicode upper-case mapping is one
// or more ASCII letters once combining marks are removed. unicode.ToUpper maps
// a character to a single character and leaves these unchanged, which would
// keep "xpreß" from matching XPRESS and "12ẗ" from matching a bus number.
//
// Every other character with a multi-character upper-case mapping yields a
// letter outside ASCII with and without that mapping, so it can never satisfy
// a rule and needs no entry.
//
// The map is never modified.
var asciiUpper = map[rune]string{
	'\u00df': "SS",  // ß
	'\u01f0': "J",   // ǰ
	'\u1e96': "H",   // ẖ
	'\u1e97': "T",   // ẗ
	'\u1e98': "W",   // ẘ
	'\u1e99': "Y",   // ẙ
	'\ufb00': "FF",  // ﬀ
	'\ufb01': "FI",  // ﬁ
	'\ufb02': "FL",  // ﬂ
	'\ufb03': "FFI", // ﬃ
	'\ufb04': "FFL", // ﬄ
	'\ufb05': "ST",  // ﬅ
	'\ufb06': "ST",  // ﬆ
}
