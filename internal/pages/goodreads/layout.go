package goodreads

import (
	"errors"
	"image"
	"time"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
)

// Layout, for 800x480: the featured book in a left column, and a 3x2 grid
// of recently read covers, each over its read date, on the right.
const (
	margin     = 16
	leftWidth  = 280
	columnGap  = 24
	gridCols   = 3
	gridRows   = 2
	gridGapX   = 8
	gridGapY   = 12
	coverPad   = 4 // between a cover and its caption
	featureTop = 12
)

var (
	labelFace   = font.Face{Font: font.Regular(), Scale: 2}
	titleFace   = font.Face{Font: font.Bold(), Scale: 2}
	authorFace  = font.Face{Font: font.Regular(), Scale: 2}
	captionFace = font.Face{Font: font.Regular(), Scale: 2}
	emptyFace   = font.Face{Font: font.Bold(), Scale: 3}
	// placeholderFace labels a missing cover.
	placeholderFace = font.Face{Font: font.Regular(), Scale: 1}
)

// Render draws the page.
func (p *Page) Render(data any, size image.Point) (*image.Paletted, error) {
	d, ok := data.(Data)
	if !ok {
		return nil, errors.New("goodreads: unexpected data")
	}
	return Draw(d, size), nil
}

// Draw renders d. It is separate from Render so tests can draw fixtures.
func Draw(d Data, size image.Point) *image.Paletted {
	img := render.New(size)
	loc := d.Location
	if loc == nil {
		loc = time.UTC
	}
	if d.Featured == nil {
		// Both shelves empty: one centered line.
		const msg = "Not reading anything"
		y := (size.Y - emptyFace.LineHeight()) / 2
		centered(img, emptyFace, 0, size.X, y, msg)
		return img
	}
	left := image.Rect(margin, margin, margin+leftWidth, size.Y-margin)
	right := image.Rect(left.Max.X+columnGap, margin, size.X-margin, size.Y-margin)
	drawFeatured(img, left, d)
	drawGrid(img, right, d.Recent, loc)
	return img
}

func drawFeatured(img *image.Paletted, r image.Rectangle, d Data) {
	var label string
	switch {
	case d.UserName != "" && d.Reading:
		label = d.UserName + " is reading"
	case d.UserName != "":
		label = d.UserName + " last read"
	case d.Reading:
		label = "Reading"
	default:
		label = "Last read"
	}
	y := r.Min.Y
	centered(img, labelFace, r.Min.X, r.Dx(), y, labelFace.Truncate(label, r.Dx()))
	y += labelFace.LineHeight() + featureTop
	b := d.Featured

	// Title (up to 2 lines) and author sit at the bottom; the cover takes
	// the space between.
	titleLines := titleFace.Wrap(b.Title, r.Dx(), 2)
	textH := len(titleLines)*titleFace.LineHeight() + authorFace.LineHeight() + featureTop
	coverBox := image.Rect(r.Min.X, y, r.Max.X, r.Max.Y-textH)
	coverRect := drawCover(img, coverBox, b)

	y = coverRect.Max.Y + featureTop
	for _, l := range titleLines {
		centered(img, titleFace, r.Min.X, r.Dx(), y, l)
		y += titleFace.LineHeight()
	}
	centered(img, authorFace, r.Min.X, r.Dx(), y, authorFace.Truncate(b.Author, r.Dx()))
}

func drawGrid(img *image.Paletted, r image.Rectangle, books []Book, loc *time.Location) {
	cellW := (r.Dx() - (gridCols-1)*gridGapX) / gridCols
	cellH := (r.Dy() - (gridRows-1)*gridGapY) / gridRows
	for i, b := range books {
		if i >= gridCols*gridRows {
			break
		}
		col, row := i%gridCols, i/gridCols
		cell := image.Rect(0, 0, cellW, cellH).Add(image.Pt(r.Min.X+col*(cellW+gridGapX), r.Min.Y+row*(cellH+gridGapY)))
		box := cell
		box.Max.Y -= captionFace.LineHeight() + coverPad
		cover := drawCover(img, box, &b)
		if !b.ReadAt.IsZero() {
			centered(img, captionFace, cell.Min.X, cell.Dx(), cover.Max.Y+coverPad, b.ReadAt.In(loc).Format("Jan 2"))
		}
	}
}

// coverAspect is the usual book cover shape (2:3), for placeholders.
var coverAspect = image.Pt(2, 3)

// drawCover draws b's cover fit into box, or a placeholder of cover shape
// with the title in it, and returns the rectangle it used.
func drawCover(img *image.Paletted, box image.Rectangle, b *Book) image.Rectangle {
	if b.Cover != nil {
		r := render.Contain(b.Cover.Bounds().Size(), box)
		render.Photo(img, r, b.Cover)
		return r
	}
	r := render.Contain(coverAspect, box)
	render.Outline(img, r, 2, render.Black)
	inner := r.Inset(8)
	lines := placeholderFace.Wrap(b.Title, inner.Dx(), inner.Dy()/placeholderFace.LineHeight())
	y := inner.Min.Y + (inner.Dy()-len(lines)*placeholderFace.LineHeight())/2
	for _, l := range lines {
		centered(img, placeholderFace, inner.Min.X, inner.Dx(), y, l)
		y += placeholderFace.LineHeight()
	}
	return r
}

// centered draws s centered in the span [x, x+width) with its line box top
// at y.
func centered(img *image.Paletted, face font.Face, x, width, y int, s string) {
	face.Draw(img, image.Pt(x+(width-face.Measure(s))/2, y), s, render.Black)
}
