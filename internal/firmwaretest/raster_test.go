package firmwaretest

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var readme = flag.Bool("readme", false, "draw the ESP32 screens of README.md into docs/ from the recorded draw operations")

// readmeScreens are the cases that README.md shows as pictures, with the
// color depth of the board's frame buffer.
var readmeScreens = []struct {
	name  string
	path  string // relative to the repository root
	depth int
}{
	// The CYD keeps 8 bits per pixel (color_depth in esphome/boards/cyd.yaml).
	{name: "readme", path: "docs/hvv-anzeiger-preview.png", depth: 8},
	// The JC3248W535 keeps 16 (esphome/boards/jc3248w535.yaml).
	{name: "readme-large", path: "docs/hvv-anzeiger-jc3248w535.png", depth: 16},
}

// A fontSet rasterizes the text of the draw operations with the font files
// that the firmware's fonts are built from.
type fontSet struct {
	files    [2]*opentype.Font // regular, bold
	faces    map[string]font.Face
	advances map[string]map[string]int
}

// newFontSet loads the fonts and the glyph advances of testdata/metrics.json.
func newFontSet(t *testing.T) *fontSet {
	t.Helper()
	fs := &fontSet{faces: make(map[string]font.Face)}
	for i, name := range []string{"DejaVuSans.ttf", "DejaVuSans-Bold.ttf"} {
		path := filepath.Join(repoRoot, "esphome", "fonts", name)
		f, err := opentype.Parse(readFile(t, path))
		if err != nil {
			t.Fatalf("opentype.Parse(%s) = %v", path, err)
		}
		fs.files[i] = f
	}
	if err := json.Unmarshal(readFile(t, filepath.Join("testdata", "metrics.json")), &fs.advances); err != nil {
		t.Fatalf("json.Unmarshal(testdata/metrics.json) = %v", err)
	}
	return fs
}

// fontKey names a font like testdata/metrics.json does: "<bold 0|1>:<size>".
func fontKey(bold bool, size int) string {
	weight := 0
	if bold {
		weight = 1
	}
	return fmt.Sprintf("%d:%d", weight, size)
}

// face returns the font of the given weight at size pixels per em, which is
// what ESPHome makes of the size of a font.
func (fs *fontSet) face(bold bool, size int) (font.Face, error) {
	key := fontKey(bold, size)
	if face, ok := fs.faces[key]; ok {
		return face, nil
	}
	file := fs.files[0]
	if bold {
		file = fs.files[1]
	}
	face, err := opentype.NewFace(file, &opentype.FaceOptions{Size: float64(size), DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	fs.faces[key] = face
	return face, nil
}

// baseline returns how far below the top of a text its baseline lies:
// ESPHome rounds the ascender of the font up to whole pixels.
func (fs *fontSet) baseline(bold bool, size int) (int, error) {
	face, err := fs.face(bold, size)
	if err != nil {
		return 0, err
	}
	return face.Metrics().Ascent.Ceil(), nil
}

// advance returns how far the firmware moves on after glyph r: the advance
// measured in testdata/metrics.json, or else the font's own, rounded up like
// ESPHome does.
func (fs *fontSet) advance(bold bool, size int, r rune, own fixed.Int26_6) int {
	if advance, ok := fs.advances[fontKey(bold, size)][string(r)]; ok {
		return advance
	}
	return own.Ceil()
}

// A screen is a frame buffer that carries out draw operations the way
// ESPHome's display component does.
type screen struct {
	img   *image.RGBA
	clips []image.Rectangle
	fonts *fontSet
}

func newScreen(width, height int, fonts *fontSet) *screen {
	return &screen{img: image.NewRGBA(image.Rect(0, 0, width, height)), fonts: fonts}
}

// pixel sets one pixel unless it lies outside the display or the clip box.
func (s *screen) pixel(x, y int, c [3]int) {
	p := image.Pt(x, y)
	if !p.In(s.img.Rect) {
		return
	}
	if n := len(s.clips); n > 0 && !p.In(s.clips[n-1]) {
		return
	}
	s.img.SetRGBA(x, y, color.RGBA{R: uint8(c[0]), G: uint8(c[1]), B: uint8(c[2]), A: 255})
}

func (s *screen) horizontalLine(x, y, width int, c [3]int) {
	for i := x; i < x+width; i++ {
		s.pixel(i, y, c)
	}
}

func (s *screen) rectangle(x, y, width, height int, c [3]int) {
	for i := y; i < y+height; i++ {
		s.horizontalLine(x, i, width, c)
	}
}

// draw carries out one operation.
func (s *screen) draw(op operation) error {
	switch op.Kind {
	case "fill":
		s.rectangle(0, 0, s.img.Rect.Dx(), s.img.Rect.Dy(), op.Color)
	case "rectangle":
		s.rectangle(op.X, op.Y, op.W, op.H, op.Color)
	case "circle":
		s.circle(op.X, op.Y, op.Radius, op.Color)
	case "triangle":
		if len(op.Points) != 6 {
			return fmt.Errorf("triangle has %d coordinates, want 6", len(op.Points))
		}
		p := op.Points
		s.triangle(p[0], p[1], p[2], p[3], p[4], p[5], op.Color)
	case "clip":
		if len(op.Box) != 4 {
			return fmt.Errorf("clip box has %d coordinates, want 4", len(op.Box))
		}
		box := image.Rect(op.Box[0], op.Box[1], op.Box[2], op.Box[3])
		if n := len(s.clips); n > 0 {
			box = box.Intersect(s.clips[n-1])
		}
		s.clips = append(s.clips, box)
	case "unclip":
		if len(s.clips) == 0 {
			return errors.New("unclip without a clip box")
		}
		s.clips = s.clips[:len(s.clips)-1]
	case "text":
		return s.text(op)
	default:
		return fmt.Errorf("unknown kind %q", op.Kind)
	}
	return nil
}

// circle is Display::filled_circle.
func (s *screen) circle(cx, cy, radius int, c [3]int) {
	dx, dy := -radius, 0
	err := 2 - 2*radius
	for {
		s.pixel(cx-dx, cy+dy, c)
		s.pixel(cx+dx, cy+dy, c)
		s.pixel(cx+dx, cy-dy, c)
		s.pixel(cx-dx, cy-dy, c)
		s.horizontalLine(cx+dx, cy+dy, 2*-dx+1, c)
		s.horizontalLine(cx+dx, cy-dy, 2*-dx+1, c)
		e2 := err
		if e2 < dy {
			dy++
			err += dy*2 + 1
			if -dx == dy && e2 <= dx {
				e2 = 0
			}
		}
		if e2 > dx {
			dx++
			err += dx*2 + 1
		}
		if dx > 0 {
			return
		}
	}
}

// triangle is Display::filled_triangle: it splits the triangle into one with
// a flat bottom and one with a flat top.
func (s *screen) triangle(x1, y1, x2, y2, x3, y3 int, c [3]int) {
	if y1 > y2 {
		x1, y1, x2, y2 = x2, y2, x1, y1
	}
	if y1 > y3 {
		x1, y1, x3, y3 = x3, y3, x1, y1
	}
	if y2 > y3 {
		x2, y2, x3, y3 = x3, y3, x2, y2
	}
	switch {
	case y2 == y3:
		s.flatSideTriangle(x1, y1, x2, y2, x3, y3, c)
	case y1 == y2:
		s.flatSideTriangle(x3, y3, x1, y1, x2, y2, c)
	default:
		xTemp := int(float32(x1) + float32(y2-y1)/float32(y3-y1)*float32(x3-x1))
		s.flatSideTriangle(x1, y1, x2, y2, xTemp, y2, c)
		s.flatSideTriangle(x3, y3, x2, y2, xTemp, y2, c)
	}
}

// A bresenham walks one side of a triangle.
type bresenham struct {
	x, y, dx, dy, signX, signY, err int
	swap                            bool
}

func newBresenham(x1, y1, x2, y2 int) *bresenham {
	b := &bresenham{x: x1, y: y1, dx: abs(x2 - x1), dy: abs(y2 - y1), signX: 1, signY: 1}
	if x2 < x1 {
		b.signX = -1
	}
	if y2 < y1 {
		b.signY = -1
	}
	if b.dy > b.dx {
		b.dx, b.dy, b.swap = b.dy, b.dx, true
	}
	b.err = 2*b.dy - b.dx
	return b
}

func (b *bresenham) step() {
	for b.err >= 0 {
		if b.swap {
			b.x += b.signX
		} else {
			b.y += b.signY
		}
		b.err -= 2 * b.dx
	}
	if b.swap {
		b.y += b.signY
	} else {
		b.x += b.signX
	}
	b.err += 2 * b.dy
}

// flatSideTriangle is Display::filled_flat_side_triangle_; y2 equals y3.
func (s *screen) flatSideTriangle(x1, y1, x2, y2, x3, y3 int, c [3]int) {
	s1 := newBresenham(x1, y1, x2, y2)
	s2 := newBresenham(x1, y1, x3, y3)
	for i := 0; i <= s1.dx; i++ {
		if s1.x <= s2.x {
			s.horizontalLine(s1.x, s1.y, s2.x-s1.x+1, c)
		} else {
			s.horizontalLine(s2.x, s2.y, s1.x-s2.x+1, c)
		}
		s1.step()
		for s2.y != s1.y {
			s2.step()
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// text is Font::print with the 4 bits per pixel the firmware's fonts keep:
// edge pixels are blended towards black, as the firmware passes no
// background color.
func (s *screen) text(op operation) error {
	face, err := s.fonts.face(op.Bold, op.Size)
	if err != nil {
		return err
	}
	baseline, err := s.fonts.baseline(op.Bold, op.Size)
	if err != nil {
		return err
	}
	x := op.X
	for _, r := range op.Text {
		dr, mask, mp, own, ok := face.Glyph(fixed.P(x, op.Y+baseline), r)
		if !ok {
			return fmt.Errorf("font %s has no glyph %q", fontKey(op.Bold, op.Size), r)
		}
		for py := dr.Min.Y; py < dr.Max.Y; py++ {
			for px := dr.Min.X; px < dr.Max.X; px++ {
				_, _, _, a := mask.At(mp.X+px-dr.Min.X, mp.Y+py-dr.Min.Y).RGBA()
				// ESPHome keeps the upper 4 of FreeType's 8 bits of coverage.
				level := int(a>>8) / 16
				switch {
				case level == 15:
					s.pixel(px, py, op.Color)
				case level > 0:
					on := float32(level) / 15
					var blended [3]int
					for i, v := range op.Color {
						blended[i] = int(uint8(float32(v) * on))
					}
					s.pixel(px, py, blended)
				}
			}
		}
		x += s.fonts.advance(op.Bold, op.Size, r, own)
	}
	return nil
}

// quantize reduces the colors to what the panel shows: RGB565, after RGB332
// on a board with 8 bits per pixel, converted back with ESPHome's ColorUtil.
func quantize(img *image.RGBA, depth int) {
	scale := func(v uint8, maxValue int) uint8 { return uint8(255 * int(v) / maxValue) }
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b := img.Pix[i], img.Pix[i+1], img.Pix[i+2]
		if depth == 8 {
			r, g, b = scale(r>>5, 7), scale(g>>5, 7), scale(b>>6, 3)
		}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2] = scale(r>>3, 31), scale(g>>2, 63), scale(b>>3, 31)
	}
}

// rasterize draws the recorded operations of a case.
func rasterize(t *testing.T, fonts *fontSet, c visualCase) (*image.RGBA, error) {
	t.Helper()
	path := filepath.Join("testdata", "cases", c.Name+".ops.json")
	ops, err := decodeOperations(readFile(t, path))
	if err != nil {
		return nil, fmt.Errorf("decodeOperations(%s) = %v", path, err)
	}
	width, height := c.Width, c.Height
	if width == 0 {
		width, height = 320, 240
	}
	s := newScreen(width, height, fonts)
	for i, op := range ops {
		if err := s.draw(op); err != nil {
			return nil, fmt.Errorf("operation %d of %s: %v", i, path, err)
		}
	}
	if len(s.clips) > 0 {
		return nil, fmt.Errorf("%s leaves %d clip boxes open", path, len(s.clips))
	}
	return s.img, nil
}

func TestBaselinesMatchESPHome(t *testing.T) {
	// The baselines that ESPHome 2026.9.1 compiled into the fonts of
	// esphome/hvv-jc3248w535.yaml, by weight and size.
	want := map[bool]map[int]int{
		false: {10: 10, 13: 13, 14: 13, 15: 14, 16: 15, 17: 16, 18: 17, 19: 18, 20: 19, 21: 20, 22: 21, 23: 22, 24: 23},
		true: {8: 8, 9: 9, 10: 10, 11: 11, 12: 12, 13: 13, 14: 13, 15: 14, 16: 15, 17: 16, 18: 17, 19: 18,
			20: 19, 21: 20, 22: 21, 23: 22, 24: 23, 25: 24, 29: 27, 33: 31},
	}
	fonts := newFontSet(t)

	for bold, sizes := range want {
		for size, baseline := range sizes {
			got, err := fonts.baseline(bold, size)
			if err != nil {
				t.Fatalf("baseline(%s) = %v", fontKey(bold, size), err)
			}
			if got != baseline {
				t.Errorf("baseline(%s) = %d, want %d as ESPHome has it", fontKey(bold, size), got, baseline)
			}
		}
	}
}

func TestRasterizeRecordedOperations(t *testing.T) {
	in := loadInputs(t)
	fonts := newFontSet(t)

	for _, c := range in.Visual.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if _, err := rasterize(t, fonts, c); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestReadmeScreens(t *testing.T) {
	in := loadInputs(t)
	fonts := newFontSet(t)
	cases := make(map[string]visualCase)
	for _, c := range in.Visual.Cases {
		cases[c.Name] = c
	}

	for _, shot := range readmeScreens {
		t.Run(shot.name, func(t *testing.T) {
			c, ok := cases[shot.name]
			if !ok {
				t.Fatalf("testdata/inputs.json has no case %q", shot.name)
			}
			path := filepath.Join(repoRoot, filepath.FromSlash(shot.path))
			if !*readme {
				// Without -readme the picture must at least be there in the
				// size of the screen.
				f, err := os.Open(path)
				if err != nil {
					t.Fatalf("os.Open(%s) = %v; draw it with -readme (see doc.go)", shot.path, err)
				}
				defer f.Close()
				got, err := png.DecodeConfig(f)
				if err != nil {
					t.Fatalf("png.DecodeConfig(%s) = %v", shot.path, err)
				}
				width, height := c.Width, c.Height
				if width == 0 {
					width, height = 320, 240
				}
				if got.Width != width || got.Height != height {
					t.Errorf("%s is %dx%d, want %dx%d", shot.path, got.Width, got.Height, width, height)
				}
				return
			}
			img, err := rasterize(t, fonts, c)
			if err != nil {
				t.Fatal(err)
			}
			quantize(img, shot.depth)
			f, err := os.Create(path)
			if err != nil {
				t.Fatalf("os.Create(%s) = %v", shot.path, err)
			}
			encoder := png.Encoder{CompressionLevel: png.BestCompression}
			if err := encoder.Encode(f, img); err != nil {
				f.Close()
				t.Fatalf("png.Encode(%s) = %v", shot.path, err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("Close(%s) = %v", shot.path, err)
			}
		})
	}
}
