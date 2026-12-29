package mtaarrivals

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"sync"

	"github.com/revan/eink-c2/internal/render"
)

//go:generate go run -C ../../../tools ./genbullets -o ../internal/pages/mtaarrivals

// bulletSheet is bulletsPNG, decoded.
var bulletSheet = sync.OnceValue(func() image.Image {
	img, err := png.Decode(bytes.NewReader(bulletsPNG))
	if err != nil {
		panic("mtaarrivals: bullets.png: " + err.Error())
	}
	return img
})

// bulletSize returns the largest pre-rendered bullet diameter no bigger
// than d, or the smallest if none is.
func bulletSize(d int) int {
	best := bulletSizes[0]
	for _, s := range bulletSizes {
		if s <= d {
			best = s
		}
	}
	return best
}

// drawBullet draws l's bullet with diameter size (one of bulletSizes),
// centered at c: a disc in the gray closest to the line's color, dithered
// between the palette's grays, with the pre-rendered text in white, or
// black on light colors (the MTA's yellow).
func drawBullet(img *image.Paletted, c image.Point, size int, l line) {
	row := slices.Index(bulletSizes, size)
	col := slices.Index(bulletTexts, l.badge)
	if row < 0 || col < 0 {
		return
	}
	y0 := 0
	for _, s := range bulletSizes[:row] {
		y0 += s
	}
	sheet := bulletSheet()
	shade := luma(l.color)
	text := render.White
	if shade >= 160 {
		text = render.Black
	}
	origin := c.Sub(image.Pt(size/2, size/2))
	r2 := size * size // (2r)², with coordinates doubled to stay in integers
	for y := range size {
		for x := range size {
			dx, dy := 2*x+1-size, 2*y+1-size
			if dx*dx+dy*dy > r2 {
				continue
			}
			p := origin.Add(image.Pt(x, y))
			if !p.In(img.Rect) {
				continue
			}
			if g := color.GrayModel.Convert(sheet.At(col*size+x, y0+y)).(color.Gray); g.Y < 0x80 {
				img.SetColorIndex(p.X, p.Y, text)
			} else {
				img.SetColorIndex(p.X, p.Y, dithered(shade, p))
			}
		}
	}
}

// luma is c's brightness, 0-255 (Rec. 601 weights, as for grayscale
// printing).
func luma(c color.RGBA) uint8 {
	return uint8((299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000) //nolint:gosec // at most 255
}

// bayer4 is a 4×4 ordered-dither threshold matrix.
var bayer4 = [4][4]int{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// dithered returns the palette index for gray v at p: one of the two
// palette grays around v, in proportion, by an ordered dither aligned to
// the screen so neighboring bullets share a pattern.
func dithered(v uint8, p image.Point) uint8 {
	const step = 0xFF / 3 // the palette's grays are 0, 85, 170, 255
	lo := min(int(v)/step, 2)
	frac := int(v) - lo*step // 0-85
	if frac*32 > (2*bayer4[p.Y&3][p.X&3]+1)*step {
		return uint8(lo + 1) //nolint:gosec // at most 3
	}
	return uint8(lo) //nolint:gosec // at most 2
}
