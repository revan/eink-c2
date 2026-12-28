// Package render holds what pages need to draw a screen: a 4-gray palette,
// shape and photo drawing, and PNG encoding within the device's size limit.
package render

import (
	"image"
	"image/color"
)

// Palette indexes, darkest first.
const (
	Black uint8 = iota
	DarkGray
	LightGray
	White
)

// Gray4 is the palette for 2-bit images. With four colors, image/png writes
// a 2-bit PNG.
var Gray4 = color.Palette{
	color.Gray{Y: 0x00},
	color.Gray{Y: 0x55},
	color.Gray{Y: 0xAA},
	color.Gray{Y: 0xFF},
}

// Gray1 is the palette for 1-bit images.
var Gray1 = color.Palette{color.Gray{Y: 0x00}, color.Gray{Y: 0xFF}}

// OG is the TRMNL OG's screen size.
var OG = image.Pt(800, 480)

// New returns a white image of the given size with the Gray4 palette.
func New(size image.Point) *image.Paletted {
	img := image.NewPaletted(image.Rectangle{Max: size}, Gray4)
	Fill(img, img.Rect, White)
	return img
}

// Fill sets every pixel of r (clipped to dst) to palette index c.
func Fill(dst *image.Paletted, r image.Rectangle, c uint8) {
	r = r.Intersect(dst.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := dst.PixOffset(r.Min.X, y)
		row := dst.Pix[i : i+r.Dx()]
		for j := range row {
			row[j] = c
		}
	}
}

// Outline draws a border of the given thickness just inside r.
func Outline(dst *image.Paletted, r image.Rectangle, thickness int, c uint8) {
	t := thickness
	Fill(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+t), c)
	Fill(dst, image.Rect(r.Min.X, r.Max.Y-t, r.Max.X, r.Max.Y), c)
	Fill(dst, image.Rect(r.Min.X, r.Min.Y, r.Min.X+t, r.Max.Y), c)
	Fill(dst, image.Rect(r.Max.X-t, r.Min.Y, r.Max.X, r.Max.Y), c)
}

// Contain returns the largest rectangle with the aspect ratio of size that
// fits in box, centered horizontally and aligned to the top of box.
func Contain(size image.Point, box image.Rectangle) image.Rectangle {
	if size.X <= 0 || size.Y <= 0 || box.Empty() {
		return image.Rectangle{}
	}
	w, h := box.Dx(), box.Dy()
	if size.X*h > size.Y*w {
		h = size.Y * w / size.X
	} else {
		w = size.X * h / size.Y
	}
	x := box.Min.X + (box.Dx()-w)/2
	return image.Rect(x, box.Min.Y, x+w, box.Min.Y+h)
}
