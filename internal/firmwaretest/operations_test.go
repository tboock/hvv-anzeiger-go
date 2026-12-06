package firmwaretest

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An operation is one call of the firmware's drawing code, as the display
// adapter in tests/firmware/esphome.h records it.
type operation struct {
	// Kind is "fill", "rectangle", "triangle", "circle", "text", "clip" or
	// "unclip".
	Kind   string `json:"kind"`
	Color  [3]int `json:"color"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Radius int    `json:"radius"`
	Points []int  `json:"points"`
	Box    []int  `json:"box"`
	Size   int    `json:"size"`
	Bold   bool   `json:"bold"`
	Text   string `json:"text"`
}

// decodeOperations parses the JSON list that render_board.cpp prints.
func decodeOperations(data []byte) ([]operation, error) {
	var ops []operation
	if err := json.Unmarshal(data, &ops); err != nil {
		return nil, err
	}
	return ops, nil
}

// texts returns what the operations print, in drawing order.
func texts(ops []operation) []string {
	var printed []string
	for _, op := range ops {
		if op.Kind == "text" {
			printed = append(printed, op.Text)
		}
	}
	return printed
}

// isRectangle reports whether op fills exactly the given rectangle.
func (op operation) isRectangle(color [3]int, x, y, w, h int) bool {
	return op.Kind == "rectangle" && op.Color == color && op.X == x && op.Y == y && op.W == w && op.H == h
}

// background returns the last fill or rectangle that covers the pixel (x, y)
// and is drawn outside a clipping region.
//
// On the recorded screens this operation decides the color of the pixels the
// rules ask about: clipping regions only ever hold text, and no circle,
// triangle or text reaches those pixels.
func background(ops []operation, x, y int) (op operation, ok bool) {
	clipped := false
	for _, candidate := range ops {
		switch candidate.Kind {
		case "clip":
			clipped = true
		case "unclip":
			clipped = false
		case "fill":
			if !clipped {
				op, ok = candidate, true
			}
		case "rectangle":
			inside := candidate.X <= x && x < candidate.X+candidate.W &&
				candidate.Y <= y && y < candidate.Y+candidate.H
			if !clipped && inside {
				op, ok = candidate, true
			}
		}
	}
	return op, ok
}

// printsAt returns nil if some operation prints text at the height y.
func printsAt(ops []operation, text string, y int) error {
	for _, op := range ops {
		if op.Kind == "text" && op.Text == text && op.Y == y {
			return nil
		}
	}
	return fmt.Errorf("no text %q at y %d; texts are %q", text, y, texts(ops))
}

// rectanglesIn returns the rectangles drawn in color, in drawing order.
func rectanglesIn(ops []operation, color [3]int) []operation {
	var found []operation
	for _, op := range ops {
		if op.Kind == "rectangle" && op.Color == color {
			found = append(found, op)
		}
	}
	return found
}

// separatorsAt returns nil if the separator lines of a scaled board are
// exactly the lines of width 459 at x 11 and the heights ys.
func separatorsAt(ops []operation, color [3]int, ys ...int) error {
	lines := rectanglesIn(ops, color)
	var got []int
	for _, op := range lines {
		if op.X != 11 || op.W != 459 || op.H != 1 {
			return fmt.Errorf("separator %+v is not a line of width 459 at x 11", op)
		}
		got = append(got, op.Y)
	}
	if !slices.Equal(got, ys) {
		return fmt.Errorf("separators at y %v, want %v", got, ys)
	}
	return nil
}

// barSegments returns the filled parts of the request bar of a 480x320
// board: the rectangles at its height except the track.
func barSegments(ops []operation, track [3]int) []operation {
	var segments []operation
	for _, op := range ops {
		if op.Kind == "rectangle" && op.Y == 313 && op.H == 7 && op.Color != track {
			segments = append(segments, op)
		}
	}
	return segments
}

// A rule is one statement about what the firmware draws in some cases,
// expressed on draw operations.
type rule struct {
	name  string
	cases []string
	// check returns nil if the operations of one case obey the rule.
	check func(ops []operation) error
}

// rules lists every statement that the recorded and the freshly rendered
// operations must satisfy.
func rules() []rule {
	// Colors of the firmware's palette that the rules name.
	var (
		black     = [3]int{0, 0, 0}
		alarmRed  = [3]int{213, 43, 47}
		separator = [3]int{72, 81, 90}
		muted     = [3]int{185, 192, 199}
		aknOrange = [3]int{246, 135, 18}
		// Colors of the header and of the request bar of the scaled layout.
		headerBlue  = [3]int{0, 60, 120}
		barTrack    = [3]int{24, 30, 38}
		darkBlue    = [3]int{0, 32, 91}
		cobalt      = [3]int{0, 71, 171}
		lightCobalt = [3]int{77, 141, 255}
	)
	return []rule{
		{
			name:  "the header shows the clock",
			cases: []string{"mockup", "delay-cancel", "long-text", "empty", "absolute", "stale", "expired"},
			check: func(ops []operation) error { return printsAt(ops, "12:08", 5) },
		},
		{
			name:  "without a clock the header shows a placeholder",
			cases: []string{"no-clock"},
			check: func(ops []operation) error { return printsAt(ops, "--:--", 5) },
		},
		{
			name:  "a dark display draws nothing but black and no text",
			cases: []string{"night", "disabled"},
			check: func(ops []operation) error {
				if printed := texts(ops); len(printed) > 0 {
					return fmt.Errorf("texts %q are printed", printed)
				}
				for _, op := range ops {
					if op.Kind != "clip" && op.Kind != "unclip" && op.Color != black {
						return fmt.Errorf("%s is drawn in color %v", op.Kind, op.Color)
					}
				}
				return nil
			},
		},
		{
			name:  "an immediate departure reads sofort, a cancelled one AUS, and the delay is not printed",
			cases: []string{"delay-cancel"},
			check: func(ops []operation) error {
				printed := texts(ops)
				for _, want := range []string{"sofort", "AUS"} {
					if !slices.Contains(printed, want) {
						return fmt.Errorf("no text %q; texts are %q", want, printed)
					}
				}
				for _, text := range printed {
					if strings.Contains(text, "+2") {
						return fmt.Errorf("text %q shows the delay", text)
					}
				}
				return nil
			},
		},
		{
			name:  "the departure time mode shows no countdown",
			cases: []string{"absolute"},
			check: func(ops []operation) error {
				for _, text := range texts(ops) {
					if strings.HasSuffix(text, " min") {
						return fmt.Errorf("text %q is a countdown", text)
					}
				}
				return nil
			},
		},
		{
			name:  "departures are hidden once the data expired or the time is unknown",
			cases: []string{"expired", "no-clock"},
			check: func(ops []operation) error {
				if slices.Contains(texts(ops), "Hauptbahnhof") {
					return errors.New(`the destination "Hauptbahnhof" is printed`)
				}
				return nil
			},
		},
		{
			name:  "stale data is announced in a red banner at the bottom",
			cases: []string{"stale"},
			check: func(ops []operation) error {
				announced := slices.ContainsFunc(texts(ops), func(text string) bool {
					return strings.Contains(text, "Veraltete Daten")
				})
				if !announced {
					return fmt.Errorf(`no text contains "Veraltete Daten"; texts are %q`, texts(ops))
				}
				// The bottom left pixel belongs to the banner.
				op, _ := background(ops, 0, 239)
				if !op.isRectangle(alarmRed, 0, 226, 320, 14) {
					return fmt.Errorf("pixel (0,239) is covered by %+v, want the red banner at y 226 with height 14", op)
				}
				return nil
			},
		},
		{
			name:  "text that does not fit ends with an ellipsis",
			cases: []string{"long-text"},
			check: func(ops []operation) error {
				ends := slices.ContainsFunc(texts(ops), func(text string) bool {
					return strings.HasSuffix(text, "…")
				})
				if !ends {
					return fmt.Errorf("no text ends with an ellipsis; texts are %q", texts(ops))
				}
				return nil
			},
		},
		{
			name:  "five rows are divided by separator lines",
			cases: []string{"mockup"},
			check: func(ops []operation) error {
				for _, y := range []int{80, 119, 158, 197, 236} {
					op, _ := background(ops, 8, y)
					if !op.isRectangle(separator, 8, y, 304, 1) {
						return fmt.Errorf("pixel (8,%d) is covered by %+v, want a separator line of width 304", y, op)
					}
				}
				return nil
			},
		},
		{
			name:  "the flat scaled header shows only the clock",
			cases: []string{"large", "large-requesting"},
			check: func(ops []operation) error {
				if !slices.ContainsFunc(ops, func(op operation) bool { return op.isRectangle(headerBlue, 0, 0, 480, 40) }) {
					return errors.New("no header rectangle of height 40 across the width")
				}
				if slices.Contains(texts(ops), "HVV  ABFAHRT") {
					return errors.New(`the title "HVV  ABFAHRT" is printed`)
				}
				for _, op := range ops {
					if op.Kind == "text" && op.Text == "12:08" && op.Y == 4 && op.Size == 29 && op.Bold {
						return nil
					}
				}
				return fmt.Errorf("no bold text \"12:08\" of size 29 at y 4; texts are %q", texts(ops))
			},
		},
		{
			name:  "separators stand only between the five scaled rows",
			cases: []string{"large"},
			check: func(ops []operation) error { return separatorsAt(ops, separator, 93, 147, 201, 255) },
		},
		{
			name:  "two scaled rows have one separator between them",
			cases: []string{"large-requesting"},
			check: func(ops []operation) error { return separatorsAt(ops, separator, 93) },
		},
		{
			name:  "the bar along the bottom fills up until the next request",
			cases: []string{"large"},
			check: func(ops []operation) error {
				if !slices.ContainsFunc(ops, func(op operation) bool { return op.isRectangle(barTrack, 0, 313, 480, 7) }) {
					return errors.New("no track of the request bar along the bottom")
				}
				if len(rectanglesIn(ops, lightCobalt)) > 0 {
					return errors.New("the bar is drawn in light cobalt, as while a request runs")
				}
				segments := barSegments(ops, barTrack)
				if len(segments) == 0 {
					return errors.New("the request bar is empty")
				}
				first, last := segments[0], segments[len(segments)-1]
				// 9 of 15 seconds fill 60 % of the 480 pixels.
				if first.X != 0 || first.Color != darkBlue || last.X+last.W != 288 {
					return fmt.Errorf("the bar runs from %+v to %+v, want from x 0 in %v to x 288", first, last, darkBlue)
				}
				return nil
			},
		},
		{
			name:  "while a request runs the bar is full and brighter",
			cases: []string{"large-requesting"},
			check: func(ops []operation) error {
				segments := barSegments(ops, barTrack)
				if len(segments) == 0 {
					return errors.New("the request bar is empty")
				}
				first, last := segments[0], segments[len(segments)-1]
				if first.X != 0 || first.Color != cobalt || last.X+last.W != 480 || last.Color != lightCobalt {
					return fmt.Errorf("the bar runs from %+v to %+v, want from x 0 in %v to x 480 in %v", first, last, cobalt, lightCobalt)
				}
				return nil
			},
		},
		{
			name:  "the full station name stands in grey under the destination",
			cases: []string{"large"},
			check: func(ops []operation) error {
				if err := printsAt(ops, "Teufelsbrück (Fähre)", 44); err != nil {
					return err
				}
				named, shortened := false, false
				for _, op := range ops {
					if op.Kind != "text" || op.Color != muted {
						continue
					}
					named = named || (op.Text == "Eidelstedter Brook" && op.Y == 72)
					shortened = shortened || strings.HasPrefix(op.Text, "Bahnhof Barmbek") && strings.HasSuffix(op.Text, "…")
				}
				if !named || !shortened {
					return fmt.Errorf("want grey texts \"Eidelstedter Brook\" at y 72 and a shortened \"Bahnhof Barmbek…\"; texts are %q", texts(ops))
				}
				for _, label := range []string{"E", "W", "H", "B"} {
					if slices.Contains(texts(ops), label) {
						return fmt.Errorf("the label %q of a row with a station name is printed", label)
					}
				}
				if !slices.Contains(texts(ops), "K") {
					return fmt.Errorf("the label \"K\" of the row without a station name is missing")
				}
				return nil
			},
		},
		{
			name:  "the destination takes the extra width",
			cases: []string{"large"},
			check: func(ops []operation) error {
				for _, op := range ops {
					// Without the extra width the scaled column would end at x 320.
					if op.Kind == "clip" && len(op.Box) == 4 && op.Box[0] == 101 && op.Box[2] > 360 {
						return nil
					}
				}
				return errors.New("no clip box of a destination runs from x 101 beyond x 360")
			},
		},
		{
			name:  "AKN lines have an orange badge",
			cases: []string{"large"},
			check: func(ops []operation) error {
				for _, op := range ops {
					if op.Color == aknOrange && op.Kind != "text" {
						return nil
					}
				}
				return fmt.Errorf("no badge is drawn in %v", aknOrange)
			},
		},
	}
}

// violations returns how the operations of the named case break the rules
// that apply to it.
func violations(name string, ops []operation) []error {
	var broken []error
	for _, r := range rules() {
		if !slices.Contains(r.cases, name) {
			continue
		}
		if err := r.check(ops); err != nil {
			broken = append(broken, fmt.Errorf("%s: %v", r.name, err))
		}
	}
	return broken
}

func TestRulesNameKnownCases(t *testing.T) {
	in := loadInputs(t)
	var known []string
	for _, c := range in.Visual.Cases {
		known = append(known, c.Name)
	}

	covered := make(map[string]bool)
	for _, r := range rules() {
		for _, name := range r.cases {
			if !slices.Contains(known, name) {
				t.Errorf("rule %q names the case %q, which testdata/inputs.json does not have", r.name, name)
			}
			covered[name] = true
		}
	}
	for _, name := range known {
		if !covered[name] {
			t.Errorf("no rule says what the case %q is meant to show", name)
		}
	}
}

func TestRecordedOperationsKeepTheirMeaning(t *testing.T) {
	in := loadInputs(t)

	for _, c := range in.Visual.Cases {
		t.Run(c.Name, func(t *testing.T) {
			path := filepath.Join("testdata", "cases", c.Name+".ops.json")
			ops, err := decodeOperations(readFile(t, path))
			if err != nil {
				t.Fatalf("decodeOperations(%s) = %v", path, err)
			}
			if len(ops) == 0 {
				t.Fatalf("%s records no operation", path)
			}

			for _, err := range violations(c.Name, ops) {
				t.Errorf("%s: %v", path, err)
			}
		})
	}
}
