// Package goodreads is a page showing a Goodreads user's current book and
// recently read covers, from the user's public shelf RSS feeds.
package goodreads

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // covers come as JPEG, sometimes PNG or GIF
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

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
	maxFeedBytes  = 4 << 20
	maxCoverBytes = 4 << 20
	maxCoverSide  = 4000
	coverWorkers  = 4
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
	loc := env.Location
	if loc == nil {
		loc = time.UTC
	}
	return &Page{params: p, client: client, loc: loc, baseURL: defaultBaseURL, covers: map[string]image.Image{}}, nil
}

// Page is the Goodreads page.
type Page struct {
	params  Params
	client  *http.Client
	loc     *time.Location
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
	// ReadAt is when the user finished the book; zero if unknown.
	ReadAt time.Time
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
	// Location is the time zone for dates.
	Location *time.Location
}

// Fetch reads both shelves and downloads their covers.
func (p *Page) Fetch(ctx context.Context) (any, error) {
	reading, err := p.shelf(ctx, "currently-reading", "date_added")
	if err != nil {
		return nil, err
	}
	read, err := p.shelf(ctx, "read", "date_read")
	if err != nil {
		return nil, err
	}
	d := Arrange(reading, read)
	d.Location = p.loc
	p.loadCovers(ctx, &d)
	return d, nil
}

// Arrange picks what to show from the two shelves, newest first: the
// current book if any, else the latest read; then the next gridSize read.
func Arrange(reading, read []Item) Data {
	var d Data
	switch {
	case len(reading) > 0:
		d.UserName = reading[0].UserName
	case len(read) > 0:
		d.UserName = read[0].UserName
	}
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

// Item is one book from a shelf's RSS feed.
type Item struct {
	Title      string `xml:"title"`
	AuthorName string `xml:"author_name"`
	ImageURL   string `xml:"book_large_image_url"`
	UserName   string `xml:"user_name"`
	UserReadAt string `xml:"user_read_at"`
}

// Book converts a feed item to a Book. Titles are cut at the first ":",
// dropping subtitles.
func (it Item) Book() Book {
	title, _, _ := strings.Cut(it.Title, ":")
	b := Book{
		Title:    strings.TrimSpace(title),
		Author:   strings.TrimSpace(it.AuthorName),
		CoverURL: strings.TrimSpace(it.ImageURL),
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, strings.TrimSpace(it.UserReadAt)); err == nil {
			b.ReadAt = t
			break
		}
	}
	return b
}

type feed struct {
	Items []Item `xml:"channel>item"`
}

// ParseFeed parses a shelf's RSS feed.
func ParseFeed(r io.Reader) ([]Item, error) {
	var f feed
	if err := xml.NewDecoder(r).Decode(&f); err != nil {
		return nil, fmt.Errorf("parse feed: %w", err)
	}
	return f.Items, nil
}

func (p *Page) shelf(ctx context.Context, shelf, sort string) ([]Item, error) {
	u := p.baseURL + "/review/list_rss/" + url.PathEscape(p.params.UserID) + "?" + url.Values{
		"shelf": {shelf}, "sort": {sort}, "order": {"d"},
	}.Encode()
	body, err := p.get(ctx, u, maxFeedBytes)
	if err != nil {
		var se statusError
		if errors.As(err, &se) && se.code == http.StatusNotFound {
			// Goodreads also answers 404 to requests from datacenter IPs.
			return nil, fmt.Errorf("shelf %s: not found (bad user ID, private profile, or Goodreads blocking this network): %w", shelf, err)
		}
		return nil, fmt.Errorf("shelf %s: %w", shelf, err)
	}
	items, err := ParseFeed(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("shelf %s: %w", shelf, err)
	}
	return items, nil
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
			fresh[b.CoverURL] = img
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
