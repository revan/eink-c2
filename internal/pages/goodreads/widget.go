package goodreads

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Goodreads retired its shelf RSS feeds. The data comes instead from the
// "custom widget" endpoint, which returns JavaScript of the form
//
//	var widget_code = '<div class="gr_custom_container_N">...</div>'
//	var widget_div = document.getElementById('gr_custom_widget_N')
//	...
//
// The string holds fixed HTML: a header naming the user, then one
// gr_custom_each_container_N block per book with a cover image, rating
// stars, title and author. N is the request's widget_id. The widget has no
// read dates.

// Item is one book from a shelf widget.
type Item struct {
	Title    string
	Author   string
	CoverURL string
	// Rating is the user's rating, 0 (none) to 5.
	Rating int
}

// errNoWidget means Goodreads answered with its "widget is not correct"
// text, which it sends for an unknown user or a private profile.
var errNoWidget = errors.New("goodreads sent no shelf (bad user ID or private profile?)")

var (
	headerRe = regexp.MustCompile(`(?s)class="gr_custom_header_\d+">.*?<a[^>]*>(.*?)</a>`)
	coverRe  = regexp.MustCompile(`(?s)class="gr_custom_book_container_\d+">.*?<img[^>]*\ssrc="([^"]*)"`)
	titleRe  = regexp.MustCompile(`(?s)class="gr_custom_title_\d+">\s*<a[^>]*>(.*?)</a>`)
	authorRe = regexp.MustCompile(`(?s)class="gr_custom_author_\d+">.*?<a[^>]*>(.*?)</a>`)
	tagRe    = regexp.MustCompile(`<[^>]*>`)
	// sizeRe matches the size part of a cover URL, as in
	// ".../252701820._SX98_.jpg".
	sizeRe = regexp.MustCompile(`\._S[XY]\d+_\.`)
)

const (
	bookMarker = `class="gr_custom_each_container_`
	activeStar = "gr_flat_red_star_active"
	// coverWidth is the cover size requested. The widget links 98px-wide
	// images; 318px matches what the page draws (and what the RSS feed
	// used to link) without downloading the much larger original.
	coverWidth = "318"
)

// ParseWidget parses a shelf widget response into the user's name (from
// the "<name>'s books" header, or "" if it doesn't match) and the books,
// in the widget's order.
func ParseWidget(js []byte) (string, []Item, error) {
	h, err := widgetHTML(string(js))
	if err != nil {
		return "", nil, err
	}
	if !strings.Contains(h, `class="gr_custom_container_`) {
		return "", nil, errNoWidget
	}
	name := ""
	if m := headerRe.FindStringSubmatch(h); m != nil {
		name = userName(text(m[1]))
	}
	blocks := strings.Split(h, bookMarker)
	items := make([]Item, 0, len(blocks)-1)
	for _, b := range blocks[1:] {
		it := Item{Rating: min(strings.Count(b, activeStar), 5)}
		if m := titleRe.FindStringSubmatch(b); m != nil {
			it.Title = text(m[1])
		}
		if m := authorRe.FindStringSubmatch(b); m != nil {
			it.Author = text(m[1])
		}
		if m := coverRe.FindStringSubmatch(b); m != nil {
			it.CoverURL = sizeRe.ReplaceAllLiteralString(html.UnescapeString(m[1]), "._SX"+coverWidth+"_.")
		}
		if it.Title == "" {
			return "", nil, fmt.Errorf("book %d has no title; widget format changed?", len(items)+1)
		}
		items = append(items, it)
	}
	return name, items, nil
}

// widgetHTML extracts and decodes the widget_code string literal.
func widgetHTML(js string) (string, error) {
	const start = "widget_code = '"
	i := strings.Index(js, start)
	if i < 0 {
		return "", errors.New("no widget_code in response; widget format changed?")
	}
	s, ok := unquoteJS(js[i+len(start):])
	if !ok {
		return "", errors.New("unterminated widget_code string")
	}
	return s, nil
}

// unquoteJS decodes a single-quoted JavaScript string literal whose opening
// quote has been consumed, up to its closing quote.
func unquoteJS(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\'':
			return b.String(), true
		case c != '\\':
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			return "", false
		}
		e := s[i+1]
		i += 2
		switch e {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case '0':
			b.WriteByte(0)
		case 'x', 'u':
			n := 2
			if e == 'u' {
				n = 4
			}
			if i+n > len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i:i+n], 16, 32)
			if err != nil {
				return "", false
			}
			r := rune(v) //nolint:gosec // at most 4 hex digits
			i += n
			// Join a UTF-16 surrogate pair.
			if e == 'u' && r >= 0xD800 && r < 0xDC00 && i+6 <= len(s) && s[i] == '\\' && s[i+1] == 'u' {
				if lo, err := strconv.ParseUint(s[i+2:i+6], 16, 32); err == nil && lo >= 0xDC00 && lo < 0xE000 {
					r = 0x10000 + (r-0xD800)<<10 + rune(lo-0xDC00)
					i += 6
				}
			}
			if !utf8.ValidRune(r) {
				r = utf8.RuneError
			}
			b.WriteRune(r)
		case '\n':
			// Line continuation.
		default:
			// \' \" \\ \/ and any other escaped character stand for
			// themselves.
			b.WriteByte(e)
		}
	}
	return "", false
}

// text converts an HTML fragment to plain text: tags dropped, entities
// decoded, whitespace collapsed.
func text(frag string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(frag, ""))), " ")
}

// userName extracts the name from a "<name>'s books" header.
func userName(header string) string {
	for _, suffix := range []string{"'s books", "’s books"} {
		if name, ok := strings.CutSuffix(header, suffix); ok {
			return name
		}
	}
	return ""
}
