package mtaarrivals

import (
	"errors"
	"image"
	"math"
	"time"

	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
)

// Layout: a header with the title and the feed time over a rule, then one
// row per line and direction. A row has the line's bullet, the usual
// destination, and as many times as fit. Times for trains going somewhere
// else carry a letter, explained in notes at the bottom.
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
	noteGap      = 28
	notesTop     = 6
)

var (
	titleFace   = font.Face{Font: font.Bold(), Scale: 3}
	updatedFace = font.Face{Font: font.Regular(), Scale: 2}
	destFace    = font.Face{Font: font.Regular(), Scale: 2}
	emptyFace   = font.Face{Font: font.Regular(), Scale: 2}
	noteFace    = font.Face{Font: font.Regular(), Scale: 2}
	noteKeyFace = font.Face{Font: font.Bold(), Scale: 2}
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

	// Notes take space from the rows, and the rows decide which notes are
	// needed: lay out once without notes to find them, then again with
	// room for them.
	var n notes
	drawRows(nil, body, d.Rows, &n)
	var noteLines [][]note
	if len(n.list) > 0 {
		noteLines = wrapNotes(n.list, body.Dx())
		body.Max.Y -= notesTop + len(noteLines)*noteFace.LineHeight()
		reserved := len(noteLines)
		n = notes{}
		drawRows(img, body, d.Rows, &n)
		noteLines = wrapNotes(n.list, body.Dx())
		noteLines = noteLines[:min(len(noteLines), reserved)]
	} else {
		drawRows(img, body, d.Rows, &n)
	}
	drawNotes(img, image.Pt(body.Min.X, body.Max.Y+notesTop), noteLines)
	return img
}

// drawRows lays out rows in r, drawing them if img isn't nil, and records
// the notes the drawn times need.
func drawRows(img *image.Paletted, r image.Rectangle, rows []Row, n *notes) {
	if len(rows) == 0 {
		return
	}
	rowH := min(r.Dy()/len(rows), maxRowH)
	for i, row := range rows {
		rr := image.Rect(r.Min.X, r.Min.Y+i*rowH, r.Max.X, r.Min.Y+(i+1)*rowH)
		if img != nil && i > 0 {
			render.Fill(img, image.Rect(rr.Min.X, rr.Min.Y-sepH/2, rr.Max.X, rr.Min.Y+sepH-sepH/2), render.LightGray)
		}
		drawRow(img, rr, row, n)
	}
}

func drawRow(img *image.Paletted, rr image.Rectangle, row Row, n *notes) {
	in := image.Rect(rr.Min.X, rr.Min.Y+rowPad, rr.Max.X, rr.Max.Y-rowPad)
	main := mainDestination(row)
	label := main
	if label == "" {
		label = map[string]string{"N": "Northbound", "S": "Southbound"}[row.Direction]
	}
	stacked := rr.Dy() >= stackedMinH

	d := min(in.Dy(), maxBadgeFlat)
	if stacked {
		d = min(in.Dy(), maxBadge)
	}
	if img != nil {
		drawBadge(img, image.Pt(in.Min.X+d/2, in.Min.Y+in.Dy()/2), d, row.Badge)
	}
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
		if img != nil {
			destFace.Draw(img, image.Pt(x, top), destFace.Truncate(label, in.Max.X-x), render.Black)
		}
		timesX, timesY = x, top+destFace.LineHeight()+6
	} else {
		timeFace = font.Face{Font: font.Regular(), Scale: 2}
		if in.Dy() >= 36 {
			timeFace.Scale = 3
		}
		timesY = in.Min.Y + (in.Dy()-timeFace.LineHeight())/2
		if img != nil {
			// Baselines of the destination and times line up.
			y := timesY + timeFace.Ascent() - destFace.Ascent()
			destFace.Draw(img, image.Pt(x, y), destFace.Truncate(label, destColumn), render.Black)
		}
		timesX = x + destColumn + badgeGap
	}
	drawTimes(img, row, main, image.Pt(timesX, timesY), in.Max.X, timeFace, n)
}

// drawTimes draws a row's times from pt, as many as fit before right.
func drawTimes(img *image.Paletted, row Row, main string, pt image.Point, right int, face font.Face, n *notes) {
	if len(row.Arrivals) == 0 {
		if img != nil {
			y := pt.Y + face.Ascent() - emptyFace.Ascent()
			emptyFace.Draw(img, image.Pt(pt.X, y), "No trains", render.DarkGray)
		}
		return
	}
	key := font.Face{Font: font.Bold(), Scale: max(1, face.Scale/2)}
	gap := 8 * face.Scale
	x := pt.X
	for _, a := range row.Arrivals {
		s := clock(a.Time)
		w := face.Measure(s)
		var letter string
		if a.Destination != main {
			letter = n.peek(a.Destination)
			w += key.Measure(letter)
		}
		if x+w > right {
			break
		}
		if letter != "" {
			n.add(a.Destination)
		}
		if img != nil {
			end := face.Draw(img, image.Pt(x, pt.Y), s, render.Black)
			if letter != "" {
				// A superscript: tops of the letter and the digits line up.
				key.Draw(img, image.Pt(end, pt.Y+face.Scale), letter, render.Black)
			}
		}
		x += w + gap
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

// note explains a letter on a time: the train's destination.
type note struct {
	key, destination string
}

// notes assigns letters to destinations in the order they're drawn.
type notes struct {
	list []note
}

func (n *notes) peek(dest string) string {
	for _, e := range n.list {
		if e.destination == dest {
			return e.key
		}
	}
	const keys = "abcdefghijklmnopqrstuvwxyz"
	if len(n.list) < len(keys) {
		return keys[len(n.list) : len(n.list)+1]
	}
	return "*"
}

func (n *notes) add(dest string) {
	for _, e := range n.list {
		if e.destination == dest {
			return
		}
	}
	n.list = append(n.list, note{n.peek(dest), dest})
}

func noteWidth(e note) int {
	return noteKeyFace.Measure(e.key+" ") + noteFace.Measure(e.destination)
}

// wrapNotes groups notes into lines no wider than width.
func wrapNotes(list []note, width int) [][]note {
	var lines [][]note
	w := 0
	for _, e := range list {
		ew := noteWidth(e)
		if len(lines) == 0 || w+noteGap+ew > width {
			lines = append(lines, nil)
			w = -noteGap
		}
		lines[len(lines)-1] = append(lines[len(lines)-1], e)
		w += noteGap + ew
	}
	return lines
}

func drawNotes(img *image.Paletted, pt image.Point, lines [][]note) {
	y := pt.Y
	for _, line := range lines {
		x := pt.X
		for _, e := range line {
			x = noteKeyFace.Draw(img, image.Pt(x, y), e.key+" ", render.Black)
			x = noteFace.Draw(img, image.Pt(x, y), e.destination, render.Black)
			x += noteGap
		}
		y += noteFace.LineHeight()
	}
}

// drawBadge draws a line's bullet: a black disc of diameter d centered at
// c, with the text in white.
func drawBadge(img *image.Paletted, c image.Point, d int, text string) {
	r := float64(d) / 2
	for dy := range d {
		fy := float64(dy) + 0.5 - r
		half := math.Sqrt(max(0, r*r-fy*fy))
		x0 := int(math.Round(float64(c.X) - half))
		x1 := int(math.Round(float64(c.X) + half))
		y := c.Y - d/2 + dy
		render.Fill(img, image.Rect(x0, y, x1, y+1), render.Black)
	}
	// The largest scale that fits inside the disc.
	face := font.Face{Font: font.Bold(), Scale: 1}
	for s := 4; s > 1; s-- {
		f := font.Face{Font: font.Bold(), Scale: s}
		if f.Measure(text) <= d*7/10 && f.Ascent() <= d*6/10 {
			face = f
			break
		}
	}
	// Measure includes the last glyph's trailing pixel column; the
	// ascent includes a row above the capitals.
	w := face.Measure(text) - face.Scale
	asc := face.Ascent() - face.Scale
	face.Draw(img, image.Pt(c.X-w/2, c.Y-asc/2-face.Scale), text, render.White)
}

// clock formats t as a 12-hour time without am/pm, like 7:05.
func clock(t time.Time) string {
	return t.Format("3:04")
}
