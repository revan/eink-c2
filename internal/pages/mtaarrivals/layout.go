package mtaarrivals

import (
	"errors"
	"image"
	"time"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
)

// Layout: a header with the title and the feed time over a rule, then one
// row per line and direction. A row has the line's bullet, the usual
// destination, and as many times as fit.
//
// Tall rows (few lines) stack the destination over large times; short
// rows put the destination in a column left of the times.
const (
	margin    = 16
	headerGap = 8
	ruleH     = 2
	sepH      = 2
	rowPad    = 6
	// maxRows is the most lines a page takes; rows stay 34px or taller.
	maxRows = 12
	maxRowH = 120
	// stackedMinH is the shortest row that stacks: destination and times
	// at scale 3, with padding.
	stackedMinH  = 2*rowPad + 24 + 6 + 36
	maxBadge     = 64
	maxBadgeFlat = 40
	badgeGap     = 16
	destColumn   = 230
)

var (
	titleFace   = font.Face{Font: font.Bold(), Scale: 3}
	updatedFace = font.Face{Font: font.Regular(), Scale: 2}
	destFace    = font.Face{Font: font.Regular(), Scale: 2}
	emptyFace   = font.Face{Font: font.Regular(), Scale: 2}
)

// Render draws the page.
func (p *Page) Render(data any, size image.Point) (*image.Paletted, error) {
	d, ok := data.(Data)
	if !ok {
		return nil, errors.New("mta-arrivals: unexpected data")
	}
	return Draw(d, size), nil
}

// Draw renders d. It is separate from Render so tests can draw fixtures.
func Draw(d Data, size image.Point) *image.Paletted {
	img := render.New(size)

	updated := "Updated " + clock(d.Updated)
	uw := updatedFace.Measure(updated)
	y := margin
	updatedFace.Draw(img, image.Pt(size.X-margin-uw, y+titleFace.Ascent()-updatedFace.Ascent()), updated, render.Black)
	titleFace.Draw(img, image.Pt(margin, y), titleFace.Truncate(d.Title, size.X-2*margin-uw-24), render.Black)
	y += titleFace.LineHeight() + headerGap
	render.Fill(img, image.Rect(margin, y, size.X-margin, y+ruleH), render.Black)
	y += ruleH
	body := image.Rect(margin, y, size.X-margin, size.Y-margin)

	drawRows(img, body, d.Rows)
	return img
}

// drawRows draws rows in r, top-aligned, sharing its height.
func drawRows(img *image.Paletted, r image.Rectangle, rows []Row) {
	if len(rows) == 0 {
		return
	}
	rowH := min(r.Dy()/len(rows), maxRowH)
	for i, row := range rows {
		rr := image.Rect(r.Min.X, r.Min.Y+i*rowH, r.Max.X, r.Min.Y+(i+1)*rowH)
		if i > 0 {
			render.Fill(img, image.Rect(rr.Min.X, rr.Min.Y-sepH/2, rr.Max.X, rr.Min.Y+sepH-sepH/2), render.LightGray)
		}
		drawRow(img, rr, row)
	}
}

func drawRow(img *image.Paletted, rr image.Rectangle, row Row) {
	in := image.Rect(rr.Min.X, rr.Min.Y+rowPad, rr.Max.X, rr.Max.Y-rowPad)
	label := mainDestination(row)
	if label == "" {
		label = map[string]string{"N": "Northbound", "S": "Southbound"}[row.Direction]
	}
	stacked := rr.Dy() >= stackedMinH

	d := bulletSize(min(in.Dy(), maxBadgeFlat))
	if stacked {
		d = bulletSize(min(in.Dy(), maxBadge))
	}
	drawBullet(img, image.Pt(in.Min.X+d/2, in.Min.Y+in.Dy()/2), d, lines[row.Line])
	x := in.Min.X + d + badgeGap

	var timeFace font.Face
	var timesX, timesY int
	if stacked {
		timeFace = font.Face{Font: font.Regular(), Scale: 3}
		if in.Dy() >= destFace.LineHeight()+6+48 {
			timeFace.Scale = 4
		}
		h := destFace.LineHeight() + 6 + timeFace.LineHeight()
		top := in.Min.Y + (in.Dy()-h)/2
		destFace.Draw(img, image.Pt(x, top), destFace.Truncate(label, in.Max.X-x), render.Black)
		timesX, timesY = x, top+destFace.LineHeight()+6
	} else {
		timeFace = font.Face{Font: font.Regular(), Scale: 2}
		if in.Dy() >= 36 {
			timeFace.Scale = 3
		}
		timesY = in.Min.Y + (in.Dy()-timeFace.LineHeight())/2
		// Baselines of the destination and times line up.
		y := timesY + timeFace.Ascent() - destFace.Ascent()
		destFace.Draw(img, image.Pt(x, y), destFace.Truncate(label, destColumn), render.Black)
		timesX = x + destColumn + badgeGap
	}
	drawTimes(img, row, image.Pt(timesX, timesY), in.Max.X, timeFace)
}

// drawTimes draws a row's times from pt, as many as fit before right.
func drawTimes(img *image.Paletted, row Row, pt image.Point, right int, face font.Face) {
	if len(row.Arrivals) == 0 {
		y := pt.Y + face.Ascent() - emptyFace.Ascent()
		emptyFace.Draw(img, image.Pt(pt.X, y), "No trains", render.DarkGray)
		return
	}
	gap := 8 * face.Scale
	x := pt.X
	for _, a := range row.Arrivals {
		s := clock(a.Time)
		if x+face.Measure(s) > right {
			break
		}
		x = face.Draw(img, image.Pt(x, pt.Y), s, render.Black) + gap
	}
}

// mainDestination is the destination most of a row's trains go to, the
// soonest train's on a tie, or "" if there are none.
func mainDestination(row Row) string {
	count := map[string]int{}
	best := ""
	for _, a := range row.Arrivals {
		count[a.Destination]++
		if count[a.Destination] > count[best] {
			best = a.Destination
		}
	}
	return best
}

// clock formats t as a 12-hour time without am/pm, like 7:05.
func clock(t time.Time) string {
	return t.Format("3:04")
}
