package linestyle

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestFor(t *testing.T) {
	tests := []struct {
		line      string
		product   string
		wantToken string
		wantShape Shape
	}{
		{line: "5", product: "BUS", wantToken: "bus", wantShape: Pointed},
		{line: "5", product: "METROBUS", wantToken: "bus", wantShape: Pointed},
		{line: "M5", wantToken: "bus", wantShape: Pointed},
		{line: "17A", wantToken: "bus", wantShape: Pointed},
		{line: "U2", wantToken: "u2", wantShape: Rectangle},
		{line: "U3", product: "UBAHN", wantToken: "u3", wantShape: Rectangle},
		{line: "U4", wantToken: "u4", wantShape: Rectangle},
		{line: "u 1", wantToken: "u1", wantShape: Rectangle},
		{line: "U9", wantToken: "u1", wantShape: Rectangle},
		{line: "10", product: "U", wantToken: "u1", wantShape: Rectangle},
		{line: "S1", product: "SBAHN", wantToken: "sbahn", wantShape: Circle},
		{line: "S2", wantToken: "s2", wantShape: Circle},
		{line: "S3", wantToken: "s3", wantShape: Circle},
		{line: "S5", wantToken: "s5", wantShape: Circle},
		{line: "S7", wantToken: "s7", wantShape: Circle},
		{line: "S9", wantToken: "sbahn", wantShape: Circle},
		{line: "10", product: "S", wantToken: "sbahn", wantShape: Circle},
		{line: "A1", wantToken: "akn", wantShape: Circle},
		{line: "10", product: "AKN", wantToken: "akn", wantShape: Circle},
		{line: "10", product: "A", wantToken: "akn", wantShape: Circle},
		{line: "RE1", wantToken: "regional", wantShape: Rectangle},
		{line: "RB", wantToken: "regional", wantShape: Rectangle},
		{line: "RB81", product: "REGIONAL", wantToken: "regional", wantShape: Rectangle},
		{line: "Fähre", product: "FERRY", wantToken: "ferry", wantShape: Pointed},
		{line: "10", product: "FAEHRE", wantToken: "ferry", wantShape: Pointed},
		{line: "X10", wantToken: "xpress", wantShape: Pointed},
		{line: "10", product: "XPRESSBUS", wantToken: "xpress", wantShape: Pointed},
		{line: "N42", wantToken: "night", wantShape: Pointed},
		{line: "10", product: "NACHTBUS", wantToken: "night", wantShape: Pointed},
		{line: "future-value", product: "unknown", wantToken: "neutral", wantShape: Rounded},
		{line: "unknown", product: "unknown", wantToken: "neutral", wantShape: Rounded},
		{line: "<script>alert(1)</script>", wantToken: "neutral", wantShape: Rounded},
		{line: "12345", wantToken: "neutral", wantShape: Rounded},
		{line: "", product: "BUS", wantToken: "neutral", wantShape: Rounded},
		{line: " - ", product: "BUS", wantToken: "neutral", wantShape: Rounded},
		// A rule that names the line wins over a later rule that names the product.
		{line: "U1", product: "SBAHN", wantToken: "u1", wantShape: Rectangle},
		{line: "S1", product: "BUS", wantToken: "sbahn", wantShape: Circle},
		// Digits of every script count as digits; these are fullwidth "21".
		{line: "S\uff12\uff11", wantToken: "sbahn", wantShape: Circle},
		// Full upper-case mappings apply: "ß" becomes "SS".
		{line: "zz", product: "xpreß", wantToken: "xpress", wantShape: Pointed},
		{line: "12ẗ", wantToken: "bus", wantShape: Pointed},
		{line: "5\xff", wantToken: "bus", wantShape: Pointed}, // invalid UTF-8 is dropped
	}
	for _, test := range tests {
		got := For(test.line, test.product)
		if got.Token != test.wantToken || got.Shape != test.wantShape {
			t.Errorf("For(%q, %q) = {Token: %q, Shape: %q}, want {Token: %q, Shape: %q}",
				test.line, test.product, got.Token, got.Shape, test.wantToken, test.wantShape)
		}
	}
}

// styleTable is the content of testdata/styles.json: the expected catalog,
// stylesheet and style of many lines.
type styleTable struct {
	Styles []struct {
		Token      string `json:"token"`
		Shape      string `json:"shape"`
		Background string `json:"background"`
		Foreground string `json:"foreground"`
	} `json:"styles"`
	CSS      string   `json:"css"`
	Lines    []string `json:"lines"`
	Products []string `json:"products"`
	// Matrix has one string per line with one hexadecimal digit per product:
	// the position of the expected style in Styles.
	Matrix  []string `json:"matrix"`
	Special []struct {
		Line    string `json:"line"`
		Product string `json:"product"`
		Token   string `json:"token"`
	} `json:"special"`
}

func loadStyleTable(t *testing.T) styleTable {
	t.Helper()
	const path = "testdata/styles.json"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) = %v", path, err)
	}
	var table styleTable
	if err := json.Unmarshal(data, &table); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	if len(table.Matrix) != len(table.Lines) {
		t.Fatalf("%s: matrix has %d rows for %d lines", path, len(table.Matrix), len(table.Lines))
	}
	return table
}

// parseColor converts "#rrggbb" to 0xRRGGBB.
func parseColor(s string) (uint32, error) {
	hex, found := strings.CutPrefix(s, "#")
	if !found || len(hex) != 6 {
		return 0, fmt.Errorf("color %q is not of the form #rrggbb", s)
	}
	value, err := strconv.ParseUint(hex, 16, 32)
	return uint32(value), err
}

func TestAllReturnsCatalogInStylesheetOrder(t *testing.T) {
	table := loadStyleTable(t)
	var want []Style
	for _, s := range table.Styles {
		background, err := parseColor(s.Background)
		if err != nil {
			t.Fatalf("style %q background: %v", s.Token, err)
		}
		foreground, err := parseColor(s.Foreground)
		if err != nil {
			t.Fatalf("style %q foreground: %v", s.Token, err)
		}
		want = append(want, Style{Token: s.Token, Shape: Shape(s.Shape), Background: background, Foreground: foreground})
	}

	if diff := cmp.Diff(want, All()); diff != "" {
		t.Errorf("All() differs from the catalog in testdata/styles.json (-want +got):\n%s", diff)
	}
}

func TestAllReturnsIndependentCopy(t *testing.T) {
	first := All()
	first[0] = Style{Token: "changed"}

	if got := All()[0].Token; got != "bus" {
		t.Errorf("All()[0].Token after modifying an earlier result = %q, want %q", got, "bus")
	}
	if got := For("5", "BUS").Token; got != "bus" {
		t.Errorf(`For("5", "BUS").Token after modifying a result of All = %q, want "bus"`, got)
	}
}

func TestCSS(t *testing.T) {
	table := loadStyleTable(t)

	if diff := cmp.Diff(table.CSS, CSS()); diff != "" {
		t.Errorf("CSS() differs from the stylesheet in testdata/styles.json (-want +got):\n%s", diff)
	}
}

// TestForEveryLineAndProduct checks the style of every combination of the
// lines and products in testdata/styles.json.
func TestForEveryLineAndProduct(t *testing.T) {
	table := loadStyleTable(t)

	for i, line := range table.Lines {
		row := table.Matrix[i]
		if len(row) != len(table.Products) {
			t.Fatalf("matrix row %d has %d entries for %d products", i, len(row), len(table.Products))
		}
		for j, product := range table.Products {
			position, err := strconv.ParseUint(row[j:j+1], 16, 8)
			if err != nil || int(position) >= len(table.Styles) {
				t.Fatalf("matrix row %d, column %d: invalid style position %q", i, j, row[j:j+1])
			}
			want := table.Styles[position].Token
			if got := For(line, product).Token; got != want {
				t.Errorf("For(%q, %q).Token = %q, want %q", line, product, got, want)
			}
		}
	}
}

// TestForSpecialCasing covers every character whose Unicode upper-case
// mapping is longer than one character, in the positions where the mapping
// could complete or break a rule.
func TestForSpecialCasing(t *testing.T) {
	table := loadStyleTable(t)
	if len(table.Special) == 0 {
		t.Fatal("testdata/styles.json holds no special-casing cases")
	}

	for _, c := range table.Special {
		if got := For(c.Line, c.Product).Token; got != c.Token {
			t.Errorf("For(%q, %q).Token = %q, want %q", c.Line, c.Product, got, c.Token)
		}
	}
}

func BenchmarkFor(b *testing.B) {
	for b.Loop() {
		For("X35", "XPRESSBUS")
	}
}
