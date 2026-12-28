// Package font loads BDF bitmap fonts and draws text onto paletted images
// at integer scales, without anti-aliasing.
package font

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Limits on what Parse accepts, so a malformed file cannot make it allocate
// without bound.
const (
	maxGlyphSize = 64 // pixels, either dimension; a row must fit a uint64
	maxGlyphs    = 1 << 16
)

// Glyph is one character's bitmap.
type Glyph struct {
	// Advance is how far the pen moves after this glyph, in pixels.
	Advance int
	// X is the bitmap's left edge relative to the pen position. Y is its top
	// edge relative to the baseline (negative is above it).
	X, Y int
	W, H int
	// Rows holds one row per pixel row; bit 63 is the leftmost pixel.
	Rows []uint64
}

// Font is a parsed bitmap font.
type Font struct {
	Ascent, Descent int
	// Cell is the advance of a space, used for glyphs the font lacks.
	Cell   int
	glyphs map[rune]*Glyph
}

// Glyph returns the glyph for r, if the font has one.
func (f *Font) Glyph(r rune) (*Glyph, bool) {
	g, ok := f.glyphs[r]
	return g, ok
}

// Parse reads a BDF 2.1 font. Glyphs without a Unicode encoding (ENCODING
// -1) are skipped.
//
// In a character-cell font (SPACING "C" or "M"), a glyph whose bitmap fits in
// the cell gets the cell's advance whatever its DWIDTH says. Some exports
// (Scientifica 2.3 among them) give hundreds of ordinary glyphs a
// double-width DWIDTH, which would otherwise leave gaps inside words.
func Parse(r io.Reader) (*Font, error) {
	p := parser{sc: bufio.NewScanner(r)}
	f, err := p.parse()
	if err != nil {
		return nil, fmt.Errorf("bdf line %d: %w", p.line, err)
	}
	return f, nil
}

type parser struct {
	sc   *bufio.Scanner
	line int
}

// next returns the next non-empty line split into keyword and fields.
func (p *parser) next() (string, []string, error) {
	for p.sc.Scan() {
		p.line++
		fields := strings.Fields(p.sc.Text())
		if len(fields) > 0 {
			return fields[0], fields[1:], nil
		}
	}
	if err := p.sc.Err(); err != nil {
		return "", nil, err
	}
	return "", nil, io.ErrUnexpectedEOF
}

func (p *parser) parse() (*Font, error) {
	kw, _, err := p.next()
	if err != nil {
		return nil, err
	}
	if kw != "STARTFONT" {
		return nil, errors.New("missing STARTFONT")
	}
	f := &Font{glyphs: map[rune]*Glyph{}}
	charCell := false
	for {
		kw, args, err := p.next()
		if err != nil {
			return nil, err
		}
		switch kw {
		case "FONT_ASCENT":
			if f.Ascent, err = intArg(args, 0); err != nil {
				return nil, err
			}
		case "FONT_DESCENT":
			if f.Descent, err = intArg(args, 0); err != nil {
				return nil, err
			}
		case "SPACING":
			s := strings.Trim(strings.Join(args, " "), `"`)
			charCell = s == "C" || s == "M"
		case "STARTCHAR":
			if len(f.glyphs) >= maxGlyphs {
				return nil, errors.New("too many glyphs")
			}
			r, g, err := p.glyph()
			if err != nil {
				return nil, err
			}
			if r >= 0 {
				f.glyphs[r] = g
			}
		case "ENDFONT":
			return f.finish(charCell)
		}
	}
}

func (f *Font) finish(charCell bool) (*Font, error) {
	if f.Ascent <= 0 || f.Descent < 0 || f.Ascent+f.Descent > maxGlyphSize {
		return nil, fmt.Errorf("bad FONT_ASCENT/FONT_DESCENT %d/%d", f.Ascent, f.Descent)
	}
	space, ok := f.glyphs[' ']
	if !ok || space.Advance <= 0 {
		return nil, errors.New("font has no space glyph")
	}
	f.Cell = space.Advance
	if charCell {
		for _, g := range f.glyphs {
			if g.Advance > f.Cell && g.X >= 0 && g.X+g.W <= f.Cell {
				g.Advance = f.Cell
			}
		}
	}
	return f, nil
}

// glyph parses from after STARTCHAR through ENDCHAR. It returns rune -1 for a
// glyph with no Unicode encoding.
func (p *parser) glyph() (rune, *Glyph, error) {
	enc := -1
	g := &Glyph{}
	haveBBX := false
	for {
		kw, args, err := p.next()
		if err != nil {
			return 0, nil, err
		}
		switch kw {
		case "ENCODING":
			if enc, err = intArg(args, 0); err != nil {
				return 0, nil, err
			}
		case "DWIDTH":
			if g.Advance, err = intArg(args, 0); err != nil {
				return 0, nil, err
			}
			if g.Advance < 0 || g.Advance > maxGlyphSize {
				return 0, nil, fmt.Errorf("bad DWIDTH %d", g.Advance)
			}
		case "BBX":
			var v [4]int
			for i := range v {
				if v[i], err = intArg(args, i); err != nil {
					return 0, nil, err
				}
			}
			g.W, g.H, g.X = v[0], v[1], v[2]
			if g.W < 0 || g.W > maxGlyphSize || g.H < 0 || g.H > maxGlyphSize ||
				g.X < -maxGlyphSize || g.X > maxGlyphSize || v[3] < -maxGlyphSize || v[3] > maxGlyphSize {
				return 0, nil, fmt.Errorf("bad BBX %v", v)
			}
			// BDF gives the bitmap's bottom edge relative to the baseline,
			// with y up; convert to its top edge with y down.
			g.Y = -(v[3] + g.H)
			haveBBX = true
		case "BITMAP":
			if !haveBBX {
				return 0, nil, errors.New("BITMAP before BBX")
			}
			if err := p.bitmap(g); err != nil {
				return 0, nil, err
			}
		case "ENDCHAR":
			if !haveBBX || g.Rows == nil && g.H > 0 {
				return 0, nil, errors.New("glyph missing BBX or BITMAP")
			}
			if enc < 0 || enc > 0x10FFFF {
				return -1, nil, nil
			}
			return rune(enc), g, nil
		}
	}
}

func (p *parser) bitmap(g *Glyph) error {
	g.Rows = make([]uint64, g.H)
	hexLen := (g.W + 7) / 8 * 2
	for i := range g.Rows {
		kw, _, err := p.next()
		if err != nil {
			return err
		}
		if len(kw) < hexLen || len(kw) > 16 {
			return fmt.Errorf("bitmap row %q: want %d hex digits", kw, hexLen)
		}
		v, err := strconv.ParseUint(kw, 16, 64)
		if err != nil {
			return fmt.Errorf("bitmap row %q: %w", kw, err)
		}
		// Left-align the row's bits, then drop any padding past the width.
		v <<= 64 - 4*uint(len(kw))
		if g.W < 64 {
			v &^= ^uint64(0) >> uint(g.W)
		}
		g.Rows[i] = v
	}
	return nil
}

func intArg(args []string, i int) (int, error) {
	if i >= len(args) {
		return 0, errors.New("missing argument")
	}
	return strconv.Atoi(args[i])
}
