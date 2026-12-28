package render

import (
	"image"

	xdraw "golang.org/x/image/draw"
)

// levels are the gray values of Gray4's entries, indexed by palette index.
var levels = [4]int32{0x00, 0x55, 0xAA, 0xFF}

// Photo scales src to fill r and dithers it onto dst's four grays with
// serpentine Floyd-Steinberg error diffusion. To keep src's aspect ratio,
// pass a rectangle from Contain.
func Photo(dst *image.Paletted, r image.Rectangle, src image.Image) {
	r = r.Intersect(dst.Rect)
	if r.Empty() || src.Bounds().Empty() {
		return
	}
	gray := image.NewGray(image.Rectangle{Max: r.Size()})
	xdraw.CatmullRom.Scale(gray, gray.Rect, src, src.Bounds(), xdraw.Src, nil)
	dither(dst, r.Min, gray)
}

// dither writes gray onto dst at offset, quantized to Gray4.
func dither(dst *image.Paletted, offset image.Point, gray *image.Gray) {
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	// Error diffused into the current and next rows, in sixteenths of a gray
	// value, with one cell of padding at each end so neighbors need no
	// bounds checks.
	cur := make([]int32, w+2)
	next := make([]int32, w+2)
	for y := range h {
		dir := 1
		if y%2 == 1 {
			dir = -1
		}
		for i := range w {
			x := i
			if dir < 0 {
				x = w - 1 - i
			}
			v := int32(gray.Pix[y*gray.Stride+x]) + cur[x+1]/16
			idx := quantize(v)
			dst.Pix[dst.PixOffset(offset.X+x, offset.Y+y)] = idx
			e := v - levels[idx]
			// Neighbors in scan direction: ahead on this row; behind, below
			// and ahead on the next.
			cur[x+1+dir] += e * 7
			next[x+1-dir] += e * 3
			next[x+1] += e * 5
			next[x+1+dir] += e
		}
		cur, next = next, cur
		clear(next)
	}
}

// quantize returns the palette index of the gray level nearest v.
func quantize(v int32) uint8 {
	switch {
	case v < 0x2B:
		return Black
	case v < 0x80:
		return DarkGray
	case v < 0xD5:
		return LightGray
	default:
		return White
	}
}
