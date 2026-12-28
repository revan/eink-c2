package goodreads

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

// fakeGoodreads serves shelf feeds and generated covers in place of
// www.goodreads.com and i.gr-assets.com.
type fakeGoodreads struct {
	feeds       map[string]string // by shelf
	coverFetchs atomic.Int32
}

func (f *fakeGoodreads) RoundTrip(r *http.Request) (*http.Response, error) {
	respond := func(code int, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	}
	switch {
	case r.URL.Host == "www.goodreads.com" && strings.HasPrefix(r.URL.Path, "/review/list_rss/"):
		feed, ok := f.feeds[r.URL.Query().Get("shelf")]
		if !ok || r.URL.Path != "/review/list_rss/1" {
			return respond(http.StatusNotFound, nil)
		}
		return respond(http.StatusOK, []byte(feed))
	case r.URL.Host == "i.gr-assets.com" && !strings.Contains(r.URL.Path, "missing"):
		f.coverFetchs.Add(1)
		var buf bytes.Buffer
		if err := png.Encode(&buf, syntheticCover(r.URL.Path)); err != nil {
			return nil, err
		}
		return respond(http.StatusOK, buf.Bytes())
	}
	return respond(http.StatusNotFound, nil)
}

// syntheticCover draws a cover-shaped test pattern that varies with key:
// a vertical gradient, a band of stripes, and a dark frame, at one of a few
// sizes and aspect ratios.
func syntheticCover(key string) image.Image {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	n := h.Sum32()
	sizes := []image.Point{{318, 475}, {318, 500}, {300, 300}, {200, 320}}
	size := sizes[n%uint32(len(sizes))]
	img := image.NewGray(image.Rectangle{Max: size})
	period := 8 + int(n>>8)%24
	for y := range size.Y {
		for x := range size.X {
			v := uint8(40 + 200*y/size.Y)
			switch {
			case x < 10 || y < 10 || x >= size.X-10 || y >= size.Y-10:
				v = 20
			case y > size.Y/3 && y < size.Y/2 && (x/period)%2 == 0:
				v = 255 - v
			}
			img.SetGray(x, y, color.Gray{Y: v})
		}
	}
	return img
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// rss builds a minimal feed of items with title|author|cover|read-at.
func rss(items ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><rss version="2.0"><channel>`)
	for _, it := range items {
		f := strings.Split(it, "|")
		fmt.Fprintf(&b, `<item><title><![CDATA[%s]]></title><author_name>%s</author_name>`+
			`<book_large_image_url>https://i.gr-assets.com/%s</book_large_image_url>`+
			`<user_name>Ada</user_name><user_read_at>%s</user_read_at></item>`, f[0], f[1], f[2], f[3])
	}
	b.WriteString(`</channel></rss>`)
	return b.String()
}

func newPage(t *testing.T, fake *fakeGoodreads) *Page {
	t.Helper()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(json.RawMessage(`{"user_id": "1"}`), pages.Env{HTTP: &http.Client{Transport: fake}, Location: ny})
	if err != nil {
		t.Fatal(err)
	}
	return p.(*Page)
}

func fetchAndRender(t *testing.T, p *Page) (Data, *image.Paletted) {
	t.Helper()
	data, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	img, err := p.Render(data, render.OG)
	if err != nil {
		t.Fatal(err)
	}
	return data.(Data), img
}

func TestReading(t *testing.T) {
	fake := &fakeGoodreads{feeds: map[string]string{
		"currently-reading": readFixture(t, "currently-reading.xml"),
		"read":              readFixture(t, "read.xml"),
	}}
	p := newPage(t, fake)
	d, img := fetchAndRender(t, p)

	if !d.Reading || d.UserName != "Ada" || d.Featured.Title != "The Left Hand of Darkness" || d.Featured.Author != "Ursula K. Le Guin" {
		t.Errorf("featured = %+v, reading %v, user %q", d.Featured, d.Reading, d.UserName)
	}
	if len(d.Recent) != 6 || d.Recent[0].Title != "Piranesi" || d.Recent[1].Title != "Łódź Stories" {
		t.Errorf("recent = %+v", d.Recent)
	}
	if d.Recent[2].Cover != nil || d.Recent[4].Cover != nil {
		t.Error("nophoto and failed covers should be nil")
	}
	if !d.Recent[5].ReadAt.IsZero() {
		t.Error("empty user_read_at should be zero")
	}
	rendertest.Golden(t, "reading", img)

	// A second fetch reuses downloaded covers.
	before := fake.coverFetchs.Load()
	fetchAndRender(t, p)
	if got := fake.coverFetchs.Load(); got != before {
		t.Errorf("second fetch downloaded %d covers, want 0", got-before)
	}
}

func TestNotReading(t *testing.T) {
	fake := &fakeGoodreads{feeds: map[string]string{
		"currently-reading": rss(),
		"read":              readFixture(t, "read.xml"),
	}}
	d, img := fetchAndRender(t, newPage(t, fake))
	// The latest read book is featured; the grid shifts to the next six.
	if d.Reading || d.Featured.Title != "Piranesi" || len(d.Recent) != 6 || d.Recent[5].Title != "Never Shown" {
		t.Errorf("featured %+v, recent %+v", d.Featured, d.Recent)
	}
	rendertest.Golden(t, "not-reading", img)
}

func TestEmpty(t *testing.T) {
	fake := &fakeGoodreads{feeds: map[string]string{"currently-reading": rss(), "read": rss()}}
	d, img := fetchAndRender(t, newPage(t, fake))
	if d.Featured != nil || len(d.Recent) != 0 {
		t.Errorf("data = %+v", d)
	}
	rendertest.Golden(t, "empty", img)
}

func TestFewBooksLongTitle(t *testing.T) {
	fake := &fakeGoodreads{feeds: map[string]string{
		"currently-reading": rss("The Extraordinarily Long and Winding Title of a Book That Never Seems to End|An Author With A Rather Long Name Indeed|long._SX318_.jpg|"),
		"read":              rss("Only One|Someone|one._SX318_.jpg|Tue, 01 Dec 2026 23:30:00 -0800"),
	}}
	d, img := fetchAndRender(t, newPage(t, fake))
	if len(d.Recent) != 1 {
		t.Errorf("recent = %+v", d.Recent)
	}
	// 23:30 Pacific on Dec 1 is Dec 2 in New York, the configured zone.
	if got := d.Recent[0].ReadAt.In(d.Location).Format("Jan 2"); got != "Dec 2" {
		t.Errorf("read date = %s, want Dec 2", got)
	}
	rendertest.Golden(t, "few-books-long-title", img)
}

func TestFeedErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"404":     {"read": rss()},
		"bad xml": {"currently-reading": "<rss><channel><item>", "read": rss()},
	}
	for name, feeds := range cases {
		_, err := newPage(t, &fakeGoodreads{feeds: feeds}).Fetch(context.Background())
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParams(t *testing.T) {
	for _, raw := range []string{`{}`, `{"user_id": ""}`, `{"user_id": "abc"}`, `{"user_id": "1/../2"}`, `{"user": "1"}`} {
		if _, err := New(json.RawMessage(raw), pages.Env{}); err == nil {
			t.Errorf("New(%s): no error", raw)
		}
	}
}

func FuzzParseFeed(f *testing.F) {
	f.Add(rss("A: B|C|d.jpg|Tue, 01 Dec 2026 23:30:00 -0800"))
	f.Add(rss())
	f.Fuzz(func(t *testing.T, src string) {
		items, err := ParseFeed(strings.NewReader(src))
		if err != nil {
			return
		}
		Draw(Arrange(items, items), render.OG)
	})
}
