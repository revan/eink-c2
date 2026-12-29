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
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

// fakeGoodreads serves shelf widgets and generated covers in place of
// www.goodreads.com and i.gr-assets.com.
type fakeGoodreads struct {
	widgets     map[string]string // response body by shelf
	coverFetchs atomic.Int32
}

func (f *fakeGoodreads) RoundTrip(r *http.Request) (*http.Response, error) {
	respond := func(code int, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	}
	switch {
	case r.URL.Host == "www.goodreads.com" && r.URL.Path == "/review/custom_widget/1":
		// Like Goodreads: an unknown shelf still gets 200, with an error
		// message in place of the widget.
		body, ok := f.widgets[r.URL.Query().Get("shelf")]
		if !ok {
			body = fixture("not-correct.js")
		}
		return respond(http.StatusOK, []byte(body))
	case r.URL.Host == "www.goodreads.com":
		return respond(http.StatusNotFound, nil)
	case r.URL.Host == "i.gr-assets.com" && strings.Contains(r.URL.Path, "._SX318_.") && !strings.Contains(r.URL.Path, "missing"):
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

// fixture returns a file from testdata. The widget fixtures copy the
// markup of real responses, with made-up books and user.
func fixture(name string) string {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// widget builds a minimal shelf widget in the real format, from books
// given as "title|author|cover path".
func widget(books ...string) string {
	var b strings.Builder
	b.WriteString(`  var widget_code = '<div class=\"gr_custom_container_9\"><h2 class=\"gr_custom_header_9\"><a href=\"x\">Ada&#39;s books<\/a><\/h2>`)
	for _, bk := range books {
		f := strings.Split(bk, "|")
		fmt.Fprintf(&b, `<div class=\"gr_custom_each_container_9\"><div class=\"gr_custom_book_container_9\"><a href=\"x\">`+
			`<img alt=\"\" src=\"https://i.gr-assets.com/%s\" /><\/a><\/div>`+
			`<div class=\"gr_custom_title_9\"><a href=\"x\">%s<\/a><\/div>`+
			`<div class=\"gr_custom_author_9\">by <a href=\"x\">%s<\/a><\/div><\/div>`, f[2], f[0], f[1])
	}
	b.WriteString(`<\/div>'\n  var widget_div = document.getElementById('gr_custom_widget_9')`)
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
	fake := &fakeGoodreads{widgets: map[string]string{
		"currently-reading": fixture("currently-reading.js"),
		"read":              fixture("read.js"),
	}}
	p := newPage(t, fake)
	d, img := fetchAndRender(t, p)

	if !d.Reading || d.UserName != "Ada" || d.Featured.Title != "The Left Hand of Darkness" || d.Featured.Author != "Ursula K. Le Guin" {
		t.Errorf("featured = %+v, reading %v, user %q", d.Featured, d.Reading, d.UserName)
	}
	if len(d.Recent) != 6 || d.Recent[0].Title != "Piranesi" || d.Recent[1].Title != "Łódź Stories" ||
		d.Recent[5].Title != "Salt & Light — Essays" || d.Recent[5].Author != "Café Writers" {
		t.Errorf("recent = %+v", d.Recent)
	}
	if d.Recent[0].Rating != 5 || d.Recent[2].Rating != 0 || d.Recent[3].Rating != 3 {
		t.Errorf("ratings = %d %d %d", d.Recent[0].Rating, d.Recent[2].Rating, d.Recent[3].Rating)
	}
	if d.Recent[0].Cover == nil {
		t.Error("cover not loaded (the fake serves only upsized _SX318_ URLs)")
	}
	if d.Recent[2].Cover != nil || d.Recent[4].Cover != nil {
		t.Error("nophoto and failed covers should be nil")
	}
	rendertest.Golden(t, "reading", img)

	// A second fetch reuses downloaded covers.
	before := fake.coverFetchs.Load()
	fetchAndRender(t, p)
	if got := fake.coverFetchs.Load(); got != before {
		t.Errorf("second fetch downloaded %d covers, want 0", got-before)
	}
}

// TestNewCoverWithCachedCovers downloads one new cover while the rest come
// from the cache. The race detector checks that both paths can record covers
// at once.
func TestNewCoverWithCachedCovers(t *testing.T) {
	read := make([]string, gridSize)
	for i := range read {
		read[i] = fmt.Sprintf("Read %d|Someone|read%d._SX98_.jpg", i, i)
	}
	fake := &fakeGoodreads{widgets: map[string]string{
		"currently-reading": widget("First|Someone|first._SX98_.jpg"),
		"read":              widget(read...),
	}}
	p := newPage(t, fake)
	fetchAndRender(t, p)

	before := fake.coverFetchs.Load()
	fake.widgets["currently-reading"] = widget("Second|Someone|second._SX98_.jpg")
	fetchAndRender(t, p)
	if got := fake.coverFetchs.Load() - before; got != 1 {
		t.Errorf("downloaded %d covers, want 1", got)
	}
	if len(p.covers) != 1+gridSize {
		t.Errorf("%d covers cached, want %d", len(p.covers), 1+gridSize)
	}
}

func TestNotReading(t *testing.T) {
	fake := &fakeGoodreads{widgets: map[string]string{
		"currently-reading": fixture("empty.js"),
		"read":              fixture("read.js"),
	}}
	d, img := fetchAndRender(t, newPage(t, fake))
	// The latest read book is featured; the grid shifts to the next six.
	if d.Reading || d.Featured.Title != "Piranesi" || len(d.Recent) != 6 || d.Recent[5].Title != "Never Shown" {
		t.Errorf("featured %+v, recent %+v", d.Featured, d.Recent)
	}
	rendertest.Golden(t, "not-reading", img)
}

func TestEmpty(t *testing.T) {
	fake := &fakeGoodreads{widgets: map[string]string{"currently-reading": fixture("empty.js"), "read": fixture("empty.js")}}
	d, img := fetchAndRender(t, newPage(t, fake))
	if d.Featured != nil || len(d.Recent) != 0 {
		t.Errorf("data = %+v", d)
	}
	rendertest.Golden(t, "empty", img)
}

func TestFewBooksLongTitle(t *testing.T) {
	fake := &fakeGoodreads{widgets: map[string]string{
		"currently-reading": widget("The Extraordinarily Long and Winding Title of a Book That Never Seems to End|An Author With A Rather Long Name Indeed|long._SX98_.jpg"),
		"read":              widget("Only One|Someone|one._SX98_.jpg"),
	}}
	d, img := fetchAndRender(t, newPage(t, fake))
	if len(d.Recent) != 1 {
		t.Errorf("recent = %+v", d.Recent)
	}
	rendertest.Golden(t, "few-books-long-title", img)
}

func TestFeedErrors(t *testing.T) {
	cases := map[string]map[string]string{
		"not correct":  {"read": fixture("empty.js")}, // currently-reading gets not-correct.js
		"not js":       {"currently-reading": "<html>oops</html>", "read": fixture("empty.js")},
		"unterminated": {"currently-reading": "var widget_code = '<div class=\\\"gr_custom_container_1", "read": fixture("empty.js")},
		"no title":     {"currently-reading": widget("|Someone|x._SX98_.jpg"), "read": fixture("empty.js")},
	}
	for name, widgets := range cases {
		_, err := newPage(t, &fakeGoodreads{widgets: widgets}).Fetch(context.Background())
		if err == nil {
			t.Errorf("%s: no error", name)
		} else {
			t.Logf("%s: %v", name, err)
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

func TestParseWidget(t *testing.T) {
	name, items, err := ParseWidget([]byte(fixture("read.js")))
	if err != nil {
		t.Fatal(err)
	}
	if name != "Ada" || len(items) != 7 {
		t.Fatalf("name %q, %d items", name, len(items))
	}
	want := Item{
		Title:    "Łódź Stories: Tales from a City",
		Author:   "Zofia Nałkowska",
		CoverURL: "https://i.gr-assets.com/images/S/compressed.photo.goodreads.com/books/1700000003l/3._SX318_.jpg",
		Rating:   4,
	}
	if items[1] != want {
		t.Errorf("item 2 = %+v\nwant     %+v", items[1], want)
	}
	if !strings.Contains(items[2].CoverURL, "/nophoto/") {
		t.Errorf("nophoto URL changed: %s", items[2].CoverURL)
	}
}

func TestUnquoteJS(t *testing.T) {
	cases := map[string]string{
		`plain'rest`:                  "plain",
		`a\'b\"c\\d\/e'`:              `a'b"c\d/e`,
		`\n\t\x41\u00e9'`:             "\n\tAé",
		`\ud83d\udcda'`:               "📚",
		`\u0141\u00f3d\u017a'`:        "Łódź",
		"raw — utf8'":                 "raw — utf8",
		`line\` + "\n" + `continued'`: "linecontinued",
	}
	for in, want := range cases {
		got, ok := unquoteJS(in)
		if !ok || got != want {
			t.Errorf("unquoteJS(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{`no end`, `bad \u12'`, `trailing \`} {
		if _, ok := unquoteJS(in); ok {
			t.Errorf("unquoteJS(%q) ok", in)
		}
	}
}

func TestWidgetURL(t *testing.T) {
	a := WidgetURL("https://www.goodreads.com", "1", "read", "date_read", 7)
	b := WidgetURL("https://www.goodreads.com", "1", "read", "date_read", 8)
	u, err := url.Parse(a)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Path != "/review/custom_widget/1" || q.Get("shelf") != "read" || q.Get("num_books") != "7" || q.Get("sort") != "date_read" {
		t.Errorf("url = %s", a)
	}
	if id, _ := strconv.Atoi(q.Get("widget_id")); id < 100_000_000 {
		t.Errorf("widget_id = %q", q.Get("widget_id"))
	}
	if a != WidgetURL("https://www.goodreads.com", "1", "read", "date_read", 7) {
		t.Error("widget_id not stable")
	}
	if idOf(t, a) == idOf(t, b) {
		t.Error("changing num_books kept the widget_id, so Goodreads would serve the cached setting")
	}
}

func idOf(t *testing.T, s string) string {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query().Get("widget_id")
}

func FuzzParseWidget(f *testing.F) {
	f.Add(fixture("read.js"))
	f.Add(fixture("empty.js"))
	f.Add(fixture("not-correct.js"))
	f.Fuzz(func(t *testing.T, src string) {
		_, items, err := ParseWidget([]byte(src))
		if err != nil {
			return
		}
		Draw(Arrange(items, items), render.OG)
	})
}
