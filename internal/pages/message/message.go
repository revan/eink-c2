// Package message is a page that shows fixed text. It needs no network, so
// it is useful for bringing up a device.
package message

import (
	"context"
	"encoding/json"
	"errors"
	"image"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
)

// Params are the page's config params.
type Params struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// New is the page's factory.
func New(raw json.RawMessage, _ pages.Env) (pages.Page, error) {
	var p Params
	if err := pages.DecodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.Title == "" && p.Text == "" {
		return nil, errors.New("message: title or text is required")
	}
	return page{p}, nil
}

type page struct{ p Params }

func (pg page) Fetch(context.Context) (any, error) { return pg.p, nil }

func (page) Render(data any, size image.Point) (*image.Paletted, error) {
	p, ok := data.(Params)
	if !ok {
		return nil, errors.New("message: unexpected data")
	}
	return Draw(size, p.Title, p.Text), nil
}

const margin = 40

// Draw renders a title (bold, 3x) above wrapped text (2x), centered on the
// screen. The server uses it for its own screens too.
func Draw(size image.Point, title, text string) *image.Paletted {
	img := render.New(size)
	width := size.X - 2*margin
	titleFace := font.Face{Font: font.Bold(), Scale: 3}
	textFace := font.Face{Font: font.Regular(), Scale: 2}

	var titleLines, textLines []string
	if title != "" {
		titleLines = titleFace.Wrap(title, width, 2)
	}
	if text != "" {
		textLines = textFace.Wrap(text, width, 0)
	}
	gap := 0
	if len(titleLines) > 0 && len(textLines) > 0 {
		gap = textFace.LineHeight()
	}
	h := len(titleLines)*titleFace.LineHeight() + gap + len(textLines)*textFace.LineHeight()
	y := max((size.Y-h)/2, margin)
	for _, l := range titleLines {
		titleFace.Draw(img, image.Pt((size.X-titleFace.Measure(l))/2, y), l, render.Black)
		y += titleFace.LineHeight()
	}
	y += gap
	for _, l := range textLines {
		if y+textFace.LineHeight() > size.Y-margin/2 {
			break
		}
		textFace.Draw(img, image.Pt((size.X-textFace.Measure(l))/2, y), l, render.Black)
		y += textFace.LineHeight()
	}
	return img
}
