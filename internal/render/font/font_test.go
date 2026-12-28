package font_test

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

// A two-glyph font: space, and "A" as a 3x2 bitmap sitting on the baseline
// with an inflated DWIDTH like Scientifica's.
const tiny = `STARTFONT 2.1
FONT tiny
STARTPROPERTIES 3
SPACING "C"
FONT_ASCENT 3
FONT_DESCENT 1
ENDPROPERTIES
CHARS 3
STARTCHAR space
ENCODING 32
DWIDTH 4 0
BBX 0 0 0 0
BITMAP
ENDCHAR
STARTCHAR A
ENCODING 65
DWIDTH 9 0
BBX 3 2 0 0
BITMAP
A0
E0
ENDCHAR
STARTCHAR unencoded
ENCODING -1
DWIDTH 4 0
BBX 1 1 0 0
BITMAP
80
ENDCHAR
ENDFONT
`

func TestParse(t *testing.T) {
	f, err := font.Parse(strings.NewReader(tiny))
	if err != nil {
		t.Fatal(err)
	}
	if f.Ascent != 3 || f.Descent != 1 || f.Cell != 4 {
		t.Errorf("ascent, descent, cell = %d, %d, %d; want 3, 1, 4", f.Ascent, f.Descent, f.Cell)
	}
	g, ok := f.Glyph('A')
	if !ok {
		t.Fatal("no glyph for A")
	}
	// DWIDTH 9 is clamped to the 4-pixel cell because the bitmap fits.
	if g.Advance != 4 || g.X != 0 || g.Y != -2 || g.W != 3 || g.H != 2 {
		t.Errorf("A = %+v", g)
	}
	want := []uint64{0b101 << 61, 0b111 << 61}
	if !slices.Equal(g.Rows, want) {
		t.Errorf("A rows = %064b, want %064b", g.Rows, want)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"empty":       "",
		"no ENDFONT":  strings.TrimSuffix(tiny, "ENDFONT\n"),
		"no space":    strings.Replace(tiny, "ENCODING 32", "ENCODING 33", 1),
		"short row":   strings.Replace(tiny, "A0\n", "A\n", 1),
		"bad hex":     strings.Replace(tiny, "A0\n", "ZZ\n", 1),
		"huge BBX":    strings.Replace(tiny, "BBX 3 2 0 0", "BBX 3 2000 0 0", 1),
		"no BBX":      strings.Replace(tiny, "BBX 3 2 0 0\n", "", 1),
		"no ascent":   strings.Replace(tiny, "FONT_ASCENT 3\n", "", 1),
		"bad DWIDTH":  strings.Replace(tiny, "DWIDTH 9 0", "DWIDTH x 0", 1),
		"no keywords": "hello\n",
	}
	for name, src := range cases {
		if _, err := font.Parse(strings.NewReader(src)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(tiny)
	f.Fuzz(func(t *testing.T, src string) {
		fnt, err := font.Parse(strings.NewReader(src))
		if err != nil {
			return
		}
		// Whatever parses must draw without panicking.
		img := render.New(image.Pt(32, 16))
		font.Face{Font: fnt, Scale: 2}.Draw(img, image.Pt(-3, -3), "A Aé", render.Black)
	})
}

func TestScientifica(t *testing.T) {
	for name, f := range map[string]*font.Font{"regular": font.Regular(), "bold": font.Bold()} {
		if f.Ascent != 9 || f.Descent != 2 || f.Cell != 5 {
			t.Errorf("%s: ascent, descent, cell = %d, %d, %d; want 9, 2, 5", name, f.Ascent, f.Descent, f.Cell)
		}
		// Latin-1 and Latin Extended-A, plus typographic punctuation, all
		// present at the cell width.
		for r := rune(0x20); r < 0x180; r++ {
			if r >= 0x7F && r < 0xA0 {
				continue
			}
			g, ok := f.Glyph(r)
			if !ok {
				t.Errorf("%s: missing %q", name, r)
				continue
			}
			if g.Advance != 5 {
				t.Errorf("%s: %q advance = %d, want 5", name, r, g.Advance)
			}
		}
		for _, r := range "‘’“”–—…•" {
			if _, ok := f.Glyph(r); !ok {
				t.Errorf("%s: missing %q", name, r)
			}
		}
	}
}

func TestWrap(t *testing.T) {
	face := font.Face{Font: font.Regular(), Scale: 1} // 5 px per character
	cases := []struct {
		s        string
		width    int
		maxLines int
		want     []string
	}{
		{"", 50, 0, []string{""}},
		{"short", 50, 0, []string{"short"}},
		{"the quick brown fox", 50, 0, []string{"the quick", "brown fox"}},
		{"  extra   spaces  ", 50, 0, []string{"extra", "spaces"}},
		{"one\ntwo", 50, 0, []string{"one", "two"}},
		{"abcdefghijklmno", 50, 0, []string{"abcdefghij", "klmno"}},
		{"the quick brown fox jumps", 50, 2, []string{"the quick", "brown fox…"}},
		{"one\ntwo\nthree", 50, 2, []string{"one", "two…"}},
		{"abcdefghijklmnopqrstuvwxyz", 50, 2, []string{"abcdefghij", "klmnopqrs…"}},
		{"Łódź café", 50, 0, []string{"Łódź café"}},
	}
	for _, c := range cases {
		got := face.Wrap(c.s, c.width, c.maxLines)
		if !slices.Equal(got, c.want) {
			t.Errorf("Wrap(%q, %d, %d) = %q, want %q", c.s, c.width, c.maxLines, got, c.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	face := font.Face{Font: font.Regular(), Scale: 2} // 10 px per character
	if got := face.Truncate("fits", 40); got != "fits" {
		t.Errorf("got %q", got)
	}
	if got := face.Truncate("too long", 40); got != "too…" {
		t.Errorf("got %q", got)
	}
}

// TestSpecimen renders each face at the scales pages use, including accents,
// punctuation and a glyph the font lacks.
func TestSpecimen(t *testing.T) {
	img := render.New(image.Pt(400, 200))
	y := 4
	for _, f := range []*font.Font{font.Regular(), font.Bold()} {
		for scale := 1; scale <= 3; scale++ {
			face := font.Face{Font: f, Scale: scale}
			face.Draw(img, image.Pt(4, y), "Łódź “café” — naïve… 日", render.Black)
			y += face.LineHeight()
		}
	}
	rendertest.Golden(t, "specimen", img)
}
