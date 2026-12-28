package byos

import (
	"image"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
)

// drawMarkers draws marks (staleness, low battery) as white-on-black lines
// in a box in the top-right corner, with a white border to separate it from
// whatever is underneath.
func drawMarkers(dst *image.Paletted, marks []string) {
	if len(marks) == 0 {
		return
	}
	face := font.Face{Font: font.Bold(), Scale: 2}
	const pad, border = 6, 2
	w := 0
	for _, m := range marks {
		w = max(w, face.Measure(m))
	}
	h := len(marks) * face.LineHeight()
	box := image.Rect(dst.Rect.Max.X-w-2*pad, 0, dst.Rect.Max.X, h+2*pad)
	render.Fill(dst, box.Add(image.Pt(-border, 0)).Union(box.Add(image.Pt(0, border))), render.White)
	render.Fill(dst, box, render.Black)
	y := box.Min.Y + pad
	for _, m := range marks {
		face.Draw(dst, image.Pt(box.Max.X-pad-face.Measure(m), y), m, render.White)
		y += face.LineHeight()
	}
}
