// Package goodreads is a page showing a Goodreads user's current book and
// recently read covers, from the user's public shelf widgets.
package goodreads

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif" // covers come as JPEG, sometimes PNG or GIF
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/revan/eink-c2/internal/pages"
)

// Params are the page's config params.
type Params struct {
	// UserID is the numeric Goodreads user ID, from the profile URL.
	UserID string `json:"user_id"`
}

const (
	defaultBaseURL = "https://www.goodreads.com"
	// gridSize is how many recently read covers the grid shows.
	gridSize = 6
	// Limits on what is downloaded and decoded.
	maxWidgetBytes = 1 << 20
	maxCoverBytes  = 4 << 20
	maxCoverSide   = 4000
	coverWorkers   = 4
)

// New is the page's factory.
func New(raw json.RawMessage, env pages.Env) (pages.Page, error) {
	var p Params
	if err := pages.DecodeParams(raw, &p); err != nil {
		return nil, err
	}
	if p.UserID == "" || strings.Trim(p.UserID, "0123456789") != "" {
		return nil, fmt.Errorf("goodreads: user_id must be a numeric Goodreads user ID, got %q", p.UserID)
	}
	client := env.HTTP
	if client == nil {
		client = pages.NewHTTPClient()
	}
	return &Page{params: p, client: client, baseURL: defaultBaseURL, covers: map[string]image.Image{}}, nil
}

// Page is the Goodreads page.
type Page struct {
	params  Params
	client  *http.Client
	baseURL string

	mu     sync.Mutex
	covers map[string]image.Image // decoded covers by URL, from the last fetch
}

// Book is one book as shown.
type Book struct {
	Title  string
	Author string
	// CoverURL is empty, or Goodreads' "nophoto" placeholder, when the
	// book has no cover.
	CoverURL string
	// Cover is nil if there is no cover or it couldn't be loaded.
	Cover image.Image
	// Rating is the user's rating, 0 (none) to 5.
	Rating int
}

// Data is what Fetch returns and Render draws.
type Data struct {
	UserName string
	// Featured is the book being read, or if none, the most recently
	// read; nil if both shelves are empty.
	Featured *Book
	// Reading reports whether Featured is being read.
	Reading bool
	// Recent are up to gridSize recently read books, excluding Featured.
	Recent []Book
}

// Fetch reads both shelves and downloads their covers.
func (p *Page) Fetch(ctx context.Context) (any, error) {
	// The current book, by date added; then enough read books to feature
	// one and fill the grid, newest first.
	readingName, reading, err := p.shelf(ctx, "currently-reading", "date_added", 1)
	if err != nil {
		return nil, err
	}
	readName, read, err := p.shelf(ctx, "read", "date_read", gridSize+1)
	if err != nil {
		return nil, err
	}
	d := Arrange(reading, read)
	d.UserName = cmp.Or(readingName, readName)
	p.loadCovers(ctx, &d)
	return d, nil
}

// Arrange picks what to show from the two shelves, newest first: the
// current book if any, else the latest read; then the next gridSize read.
func Arrange(reading, read []Item) Data {
	var d Data
	books := make([]Book, 0, len(read))
	for _, it := range read {
		books = append(books, it.Book())
	}
	if len(reading) > 0 {
		b := reading[0].Book()
		d.Featured, d.Reading = &b, true
	} else if len(books) > 0 {
		d.Featured, books = &books[0], books[1:]
	}
	d.Recent = books[:min(len(books), gridSize)]
	return d
}

// Book converts a widget item to a Book. Titles are cut at the first ":",
// dropping subtitles.
func (it Item) Book() Book {
	title, _, _ := strings.Cut(it.Title, ":")
	return Book{
		Title:    strings.TrimSpace(title),
		Author:   it.Author,
		CoverURL: it.CoverURL,
		Rating:   it.Rating,
	}
}

// WidgetURL returns the widget endpoint URL for a user's shelf.
//
// Goodreads caches a widget's settings under its widget_id for the user:
// once an ID has been requested, later requests with that ID get the first
// request's settings (num_books included) whatever their own parameters
// say. So the ID is derived from a hash of the other parameters, and
// changing any of them gets a fresh widget.
func WidgetURL(base, userID, shelf, sort string, numBooks int) string {
	q := url.Values{
		"cover_position":    {"left"},
		"cover_size":        {"medium"},
		"num_books":         {strconv.Itoa(numBooks)},
		"order":             {"d"},
		"shelf":             {shelf},
		"show_author":       {"1"},
		"show_cover":        {"1"},
		"show_rating":       {"1"},
		"show_review":       {"0"},
		"show_tags":         {"0"},
		"show_title":        {"1"},
		"sort":              {sort},
		"widget_title_size": {"medium"},
		"widget_width":      {"full"},
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(q.Encode()))
	// Offset past the small IDs a user's own widgets are likely to have.
	q.Set("widget_id", strconv.FormatUint(uint64(h.Sum32()%900_000_000)+100_000_000, 10))
	return base + "/review/custom_widget/" + url.PathEscape(userID) + "?" + q.Encode()
}

func (p *Page) shelf(ctx context.Context, shelf, sort string, n int) (string, []Item, error) {
	body, err := p.get(ctx, WidgetURL(p.baseURL, p.params.UserID, shelf, sort, n), maxWidgetBytes)
	if err != nil {
		return "", nil, fmt.Errorf("shelf %s: %w", shelf, err)
	}
	name, items, err := ParseWidget(body)
	if err != nil {
		return "", nil, fmt.Errorf("shelf %s: %w", shelf, err)
	}
	return name, items, nil
}

type statusError struct {
	code int
	url  string
}

func (e statusError) Error() string { return fmt.Sprintf("GET %s: %s", e.url, http.StatusText(e.code)) }

func (p *Page) get(ctx context.Context, u string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError{resp.StatusCode, u}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("GET %s: response over %d bytes", u, limit)
	}
	return b, nil
}

// hasCover reports whether url is a real cover rather than Goodreads'
// placeholder.
func hasCover(url string) bool {
	return url != "" && !strings.Contains(url, "/nophoto/")
}

// loadCovers fills in d's covers, reusing ones already downloaded. A cover
// that fails to load is left nil and drawn as a placeholder; it doesn't
// fail the page.
func (p *Page) loadCovers(ctx context.Context, d *Data) {
	books := make([]*Book, 0, 1+len(d.Recent))
	if d.Featured != nil {
		books = append(books, d.Featured)
	}
	for i := range d.Recent {
		books = append(books, &d.Recent[i])
	}

	p.mu.Lock()
	old := p.covers
	p.mu.Unlock()
	fresh := map[string]image.Image{}
	var mu sync.Mutex
	sem := make(chan struct{}, coverWorkers)
	var wg sync.WaitGroup
	for _, b := range books {
		if !hasCover(b.CoverURL) {
			continue
		}
		if img, ok := old[b.CoverURL]; ok {
			b.Cover = img
			mu.Lock() // downloads started earlier in the loop write fresh too
			fresh[b.CoverURL] = img
			mu.Unlock()
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			img, err := p.cover(ctx, b.CoverURL)
			if err != nil {
				return
			}
			b.Cover = img
			mu.Lock()
			fresh[b.CoverURL] = img
			mu.Unlock()
		})
	}
	wg.Wait()
	// Keep only covers still on screen.
	p.mu.Lock()
	p.covers = fresh
	p.mu.Unlock()
}

func (p *Page) cover(ctx context.Context, u string) (image.Image, error) {
	b, err := p.get(ctx, u, maxCoverBytes)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width > maxCoverSide || cfg.Height > maxCoverSide {
		return nil, fmt.Errorf("cover %s is %dx%d", u, cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}
