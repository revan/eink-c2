package font

import (
	"image"
	"strings"
	"unicode/utf8"
)

// Face is a font drawn at an integer scale.
type Face struct {
	Font  *Font
	Scale int
}

// Ascent is the face's height above the baseline, in pixels.
func (f Face) Ascent() int { return f.Font.Ascent * f.Scale }

// LineHeight is the distance between the tops of consecutive lines: the
// font's ascent and descent plus one pixel of leading, all scaled.
func (f Face) LineHeight() int {
	return (f.Font.Ascent + f.Font.Descent + 1) * f.Scale
}

func (f Face) advance(r rune) int {
	if g, ok := f.Font.glyphs[r]; ok {
		return g.Advance * f.Scale
	}
	return f.Font.Cell * f.Scale
}

// Measure returns the width of s in pixels, including the advance of its
// last glyph.
func (f Face) Measure(s string) int {
	w := 0
	for _, r := range s {
		w += f.advance(r)
	}
	return w
}

// Draw draws one line of s with the top of its line box at pt, setting
// covered pixels to palette index c. Glyphs the font lacks are drawn as an
// outlined box. It returns the x coordinate after the last glyph. Pixels
// outside dst's bounds are clipped.
func (f Face) Draw(dst *image.Paletted, pt image.Point, s string, c uint8) int {
	x, baseline := pt.X, pt.Y+f.Ascent()
	for _, r := range s {
		if g, ok := f.Font.glyphs[r]; ok {
			f.drawGlyph(dst, x, baseline, g, c)
			x += g.Advance * f.Scale
			continue
		}
		f.drawMissing(dst, x, baseline, c)
		x += f.Font.Cell * f.Scale
	}
	return x
}

func (f Face) drawGlyph(dst *image.Paletted, x, baseline int, g *Glyph, c uint8) {
	s := f.Scale
	for row, bits := range g.Rows {
		for col := 0; bits != 0; col++ {
			if bits&(1<<63) != 0 {
				fill(dst, image.Rect(0, 0, s, s).Add(image.Pt(x+(g.X+col)*s, baseline+(g.Y+row)*s)), c)
			}
			bits <<= 1
		}
	}
}

// drawMissing draws an outlined box one pixel narrower than the cell,
// spanning the font's ascent.
func (f Face) drawMissing(dst *image.Paletted, x, baseline int, c uint8) {
	s := f.Scale
	r := image.Rect(x, baseline-(f.Font.Ascent-1)*s, x+(f.Font.Cell-1)*s, baseline)
	fill(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+s), c)
	fill(dst, image.Rect(r.Min.X, r.Max.Y-s, r.Max.X, r.Max.Y), c)
	fill(dst, image.Rect(r.Min.X, r.Min.Y, r.Min.X+s, r.Max.Y), c)
	fill(dst, image.Rect(r.Max.X-s, r.Min.Y, r.Max.X, r.Max.Y), c)
}

func fill(dst *image.Paletted, r image.Rectangle, c uint8) {
	r = r.Intersect(dst.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := dst.PixOffset(r.Min.X, y)
		row := dst.Pix[i : i+r.Dx()]
		for j := range row {
			row[j] = c
		}
	}
}

// Ellipsis ends a line that Wrap cut short.
const Ellipsis = "…"

// Wrap breaks s into lines no wider than width, breaking at spaces and at
// newlines in s. A word wider than width is broken between characters. If
// the text needs more than maxLines lines, the last line is cut and ends in
// an ellipsis. maxLines <= 0 means no limit.
func (f Face) Wrap(s string, width, maxLines int) []string {
	var lines []string
	full := func() bool { return maxLines > 0 && len(lines) >= maxLines }
	truncated := false
	for para := range strings.SplitSeq(s, "\n") {
		if full() {
			truncated = true
			break
		}
		var cur strings.Builder
		curW := 0
		for word := range strings.FieldsSeq(para) {
			wordW := f.Measure(word)
			sepW := 0
			if cur.Len() > 0 {
				sepW = f.advance(' ')
			}
			if curW+sepW+wordW <= width {
				if sepW > 0 {
					cur.WriteByte(' ')
				}
				cur.WriteString(word)
				curW += sepW + wordW
				continue
			}
			if cur.Len() > 0 {
				lines = append(lines, cur.String())
				cur.Reset()
				curW = 0
				if full() {
					truncated = true
					break
				}
			}
			// Break a word too wide for a line on its own.
			for wordW > width {
				head, tail := f.split(word, width)
				lines = append(lines, head)
				word, wordW = tail, f.Measure(tail)
				if full() {
					truncated = true
					break
				}
			}
			if truncated {
				break
			}
			cur.WriteString(word)
			curW = wordW
		}
		if truncated {
			break
		}
		lines = append(lines, cur.String())
	}
	if truncated && len(lines) > 0 {
		lines[len(lines)-1] = f.ellipsize(lines[len(lines)-1], width)
	}
	return lines
}

// split returns the longest prefix of s no wider than width (at least one
// character), and the rest.
func (f Face) split(s string, width int) (string, string) {
	w := 0
	for i, r := range s {
		w += f.advance(r)
		if w > width && i > 0 {
			return s[:i], s[i:]
		}
	}
	return s, ""
}

// ellipsize appends an ellipsis to s, dropping characters from its end until
// both fit in width.
func (f Face) ellipsize(s string, width int) string {
	ew := f.Measure(Ellipsis)
	s = strings.TrimRight(s, " ")
	for s != "" && f.Measure(s)+ew > width {
		_, n := utf8.DecodeLastRuneInString(s)
		s = strings.TrimRight(s[:len(s)-n], " ")
	}
	return s + Ellipsis
}

// Truncate returns s unchanged if it fits in width, or cut short with an
// ellipsis if not.
func (f Face) Truncate(s string, width int) string {
	if f.Measure(s) <= width {
		return s
	}
	return f.ellipsize(s, width)
}
