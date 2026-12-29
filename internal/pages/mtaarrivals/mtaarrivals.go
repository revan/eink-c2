// Package mtaarrivals is a page showing upcoming NYC subway trains at a
// station, from the MTA's GTFS-Realtime feeds.
package mtaarrivals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/revan/eink-c2/internal/pages"
)

// Params are the page's config params.
type Params struct {
	// Title names the station on screen.
	Title string `json:"title"`
	// Stations are GTFS station IDs, without the N/S platform suffix. A
	// physical station can have several, one per line group: Court Sq is
	// F09 (E, M), G22 (G) and 719 (7).
	Stations []string `json:"stations"`
	// Lines are the rows to show, one per line and direction.
	Lines []LineDirection `json:"lines"`
	// MinMinutes leaves out trains arriving sooner than this after the
	// fetch, such as the walk to the platform.
	MinMinutes int `json:"min_minutes"`
}

// LineDirection is one row: a line, by GTFS route ID, and a direction,
// "N" or "S" as in the platform IDs.
type LineDirection struct {
	Line      string `json:"line"`
	Direction string `json:"direction"`
}

const (
	defaultBaseURL = "https://api-endpoint.mta.info/Dataservice/mtagtfsfeeds/nyct%2F"
	maxFeedBytes   = 8 << 20
	// maxArrivals bounds what a row keeps; more never fit on screen.
	maxArrivals = 16
)

// New is the page's factory.
func New(raw json.RawMessage, env pages.Env) (pages.Page, error) {
	var p Params
	if err := pages.DecodeParams(raw, &p); err != nil {
		return nil, err
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("mta-arrivals: %w", err)
	}
	client := env.HTTP
	if client == nil {
		client = pages.NewHTTPClient()
	}
	loc := env.Location
	if loc == nil {
		loc = time.UTC
	}
	return &Page{params: p, client: client, loc: loc, baseURL: defaultBaseURL, now: time.Now}, nil
}

func (p *Params) validate() error {
	var errs []error
	if strings.TrimSpace(p.Title) == "" {
		errs = append(errs, errors.New("title is required"))
	}
	if len(p.Stations) == 0 {
		errs = append(errs, errors.New("stations is required"))
	}
	for _, s := range p.Stations {
		if _, ok := stations[s]; ok {
			continue
		}
		if _, ok := stations[stationOf(s)]; ok && len(s) == 4 {
			errs = append(errs, fmt.Errorf("station %q: give the station ID %q; direction goes in lines", s, stationOf(s)))
		} else {
			errs = append(errs, fmt.Errorf("unknown station %q", s))
		}
	}
	if len(p.Lines) == 0 || len(p.Lines) > maxRows {
		errs = append(errs, fmt.Errorf("lines must have 1-%d entries, got %d", maxRows, len(p.Lines)))
	}
	seen := map[LineDirection]bool{}
	for _, ld := range p.Lines {
		if _, ok := lines[ld.Line]; !ok {
			hint := ""
			if ld.Line == "S" {
				hint = "; shuttles are GS (42 St), FS (Franklin Av) and H (Rockaway Park)"
			}
			errs = append(errs, fmt.Errorf("unknown line %q (have %s)%s", ld.Line, strings.Join(slices.Sorted(maps.Keys(lines)), " "), hint))
		}
		if ld.Direction != "N" && ld.Direction != "S" {
			errs = append(errs, fmt.Errorf("line %s: direction must be \"N\" or \"S\", got %q", ld.Line, ld.Direction))
		}
		if seen[ld] {
			errs = append(errs, fmt.Errorf("line %s %s listed twice", ld.Line, ld.Direction))
		}
		seen[ld] = true
	}
	if p.MinMinutes < 0 || p.MinMinutes > 120 {
		errs = append(errs, fmt.Errorf("min_minutes must be 0-120, got %d", p.MinMinutes))
	}
	return errors.Join(errs...)
}

// Page is the MTA arrivals page.
type Page struct {
	params  Params
	client  *http.Client
	loc     *time.Location
	baseURL string
	now     func() time.Time
}

// Data is what Fetch returns and Render draws.
type Data struct {
	Title string
	// Updated is when the oldest of the feeds used was generated.
	Updated time.Time
	Rows    []Row
}

// Row is one line and direction's upcoming trains.
type Row struct {
	// Line is the configured line, a GTFS route ID.
	Line      string
	Direction string // "N" or "S"
	Arrivals  []Arrival
}

// Arrival is a train arriving at one of the stations.
type Arrival struct {
	Time time.Time
	// Destination is the name of the trip's last stop.
	Destination string
}

// Fetch downloads each feed the lines need and picks out their trains.
func (p *Page) Fetch(ctx context.Context) (any, error) {
	var names []string
	for _, ld := range p.params.Lines {
		if f := lines[ld.Line].feed; !slices.Contains(names, f) {
			names = append(names, f)
		}
	}
	feeds := make([]*Feed, len(names))
	errs := make([]error, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			feeds[i], errs[i] = p.feed(ctx, name)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return Select(p.params, feeds, p.now(), p.loc), nil
}

func (p *Page) feed(ctx context.Context, name string) (*Feed, error) {
	u := p.baseURL + name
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
		return nil, fmt.Errorf("feed %s: %s", name, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("feed %s: %w", name, err)
	}
	if len(b) > maxFeedBytes {
		return nil, fmt.Errorf("feed %s: over %d bytes", name, maxFeedBytes)
	}
	f, err := ParseFeed(b)
	if err != nil {
		return nil, fmt.Errorf("feed %s: %w", name, err)
	}
	return f, nil
}

// Select picks each row's trains from the feeds: trips on the row's line
// stopping at one of the stations in the row's direction, no sooner than
// min_minutes after now, soonest first. Trips that end at the station are
// left out. Times are in loc.
func Select(p Params, feeds []*Feed, now time.Time, loc *time.Location) Data {
	d := Data{Title: p.Title}
	for _, f := range feeds {
		if f.Timestamp == 0 {
			continue
		}
		if t := time.Unix(f.Timestamp, 0); d.Updated.IsZero() || t.Before(d.Updated) {
			d.Updated = t
		}
	}
	if d.Updated.IsZero() {
		d.Updated = now
	}
	d.Updated = d.Updated.In(loc)

	earliest := now.Add(time.Duration(p.MinMinutes) * time.Minute).Unix()
	for _, ld := range p.Lines {
		l := lines[ld.Line]
		row := Row{Line: ld.Line, Direction: ld.Direction}
		seen := map[string]bool{}
		for _, f := range feeds {
			for _, t := range f.Trips {
				if !slices.Contains(l.routes, t.RouteID) || len(t.Stops) == 0 || seen[t.ID] {
					continue
				}
				// The last stop is left out: a train ending its run
				// there can't be boarded.
				for _, st := range t.Stops[:len(t.Stops)-1] {
					if st.Time < earliest || !strings.HasSuffix(st.StopID, ld.Direction) ||
						!slices.Contains(p.Stations, stationOf(st.StopID)) {
						continue
					}
					seen[t.ID] = true
					last := t.Stops[len(t.Stops)-1].StopID
					row.Arrivals = append(row.Arrivals, Arrival{
						Time:        time.Unix(st.Time, 0).In(loc),
						Destination: cmp.Or(stations[stationOf(last)], last),
					})
					break
				}
			}
		}
		slices.SortStableFunc(row.Arrivals, func(a, b Arrival) int { return a.Time.Compare(b.Time) })
		row.Arrivals = row.Arrivals[:min(len(row.Arrivals), maxArrivals)]
		d.Rows = append(d.Rows, row)
	}
	return d
}
