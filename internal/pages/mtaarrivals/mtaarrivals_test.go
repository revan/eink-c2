package mtaarrivals

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

// now is the tests' clock: Monday morning in New York.
var now = time.Date(2026, 12, 28, 7, 42, 0, 0, ny)

var ny = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// at returns the Unix time m minutes after now.
func at(m int) int64 { return now.Add(time.Duration(m) * time.Minute).Unix() }

// tTrip and tStop describe a trip update for encodeFeed.
type tTrip struct {
	id, route string
	canceled  bool
	stops     []tStop
}

type tStop struct {
	id       string
	arr, dep int64
	skipped  bool
}

// encodeFeed builds a GTFS-Realtime FeedMessage, with NYCT-style extension
// fields the parser must skip.
func encodeFeed(ts int64, trips ...tTrip) []byte {
	bytesF := func(b []byte, num protowire.Number, v []byte) []byte {
		b = protowire.AppendTag(b, num, protowire.BytesType)
		return protowire.AppendBytes(b, v)
	}
	varintF := func(b []byte, num protowire.Number, v uint64) []byte {
		b = protowire.AppendTag(b, num, protowire.VarintType)
		return protowire.AppendVarint(b, v)
	}
	ext := bytesF(nil, 1001, []byte("\x0a\x05train"))

	var header []byte
	header = bytesF(header, 1, []byte("1.0"))
	header = varintF(header, feedHeaderTimestamp, uint64(ts))
	header = append(header, ext...)
	msg := bytesF(nil, feedMessageHeader, header)

	for i, t := range trips {
		var td []byte
		td = bytesF(td, tripDescriptorTripID, []byte(t.id))
		td = bytesF(td, 3, []byte("20261228"))
		td = bytesF(td, tripDescriptorRouteID, []byte(t.route))
		if t.canceled {
			td = varintF(td, tripDescriptorScheduleRelationship, tripCanceled)
		}
		td = append(td, ext...)
		tu := bytesF(nil, tripUpdateTrip, td)
		for _, s := range t.stops {
			var st []byte
			if s.arr != 0 {
				st = bytesF(st, stopTimeUpdateArrival, varintF(nil, stopTimeEventTime, uint64(s.arr)))
			}
			if s.dep != 0 {
				st = bytesF(st, stopTimeUpdateDeparture, varintF(nil, stopTimeEventTime, uint64(s.dep)))
			}
			st = bytesF(st, stopTimeUpdateStopID, []byte(s.id))
			if s.skipped {
				st = varintF(st, stopTimeUpdateScheduleRelationship, stopSkipped)
			}
			st = append(st, ext...)
			tu = bytesF(tu, tripUpdateStopTimeUpdate, st)
		}
		var ent []byte
		ent = bytesF(ent, 1, fmt.Appendf(nil, "%06d", i))
		ent = bytesF(ent, feedEntityTripUpdate, tu)
		msg = bytesF(msg, feedMessageEntity, ent)
		// A vehicle position entity, which the parser skips.
		msg = bytesF(msg, feedMessageEntity, bytesF(bytesF(nil, 1, []byte("v")), 4, td))
	}
	return msg
}

// run builds a trip calling at stop m minutes from now, then at last
// (its terminal) ten minutes later. stop and last are platform IDs.
func run(id, route, stop string, m int, last string) tTrip {
	return tTrip{id: id, route: route, stops: []tStop{
		{id: stop, arr: at(m), dep: at(m)},
		{id: last, arr: at(m + 10)},
	}}
}

func TestParseFeed(t *testing.T) {
	b := encodeFeed(at(0),
		tTrip{id: "t1", route: "7", stops: []tStop{
			{id: "701S", dep: at(1)}, // origin: departure only
			{id: "719S", arr: at(5), dep: at(6)},
			{id: "718S", arr: at(4), skipped: true},
			{id: "726S"}, // no times
		}},
		tTrip{id: "t2", route: "7", canceled: true, stops: []tStop{{id: "719S", arr: at(9)}}},
	)
	f, err := ParseFeed(b)
	if err != nil {
		t.Fatal(err)
	}
	want := &Feed{Timestamp: at(0), Trips: []Trip{{ID: "t1", RouteID: "7", Stops: []StopTime{
		{"701S", at(1)}, {"719S", at(5)}, {"726S", 0},
	}}}}
	if fmt.Sprint(f) != fmt.Sprint(want) {
		t.Errorf("got  %+v\nwant %+v", f, want)
	}

	if _, err := ParseFeed([]byte{0x12, 0x10, 0x01}); err == nil {
		t.Error("truncated entity: no error")
	}
}

// testdata/gtfs-g.pb is a real G train feed, as fetched on 2026-12-28.
func TestParseRealFeed(t *testing.T) {
	b, err := os.ReadFile("testdata/gtfs-g.pb")
	if err != nil {
		t.Fatal(err)
	}
	f, err := ParseFeed(b)
	if err != nil {
		t.Fatal(err)
	}
	if f.Timestamp < 1.7e9 || len(f.Trips) < 10 {
		t.Fatalf("timestamp %d, %d trips", f.Timestamp, len(f.Trips))
	}
	for _, tr := range f.Trips {
		if tr.RouteID != "G" || tr.ID == "" {
			t.Errorf("trip %+v", tr)
		}
		for _, s := range tr.Stops {
			if _, ok := stations[stationOf(s.StopID)]; !ok || len(s.StopID) != 4 {
				t.Errorf("trip %s: stop %q", tr.ID, s.StopID)
			}
			if s.Time < f.Timestamp-3600 || s.Time > f.Timestamp+6*3600 {
				t.Errorf("trip %s: stop %s at %d, feed at %d", tr.ID, s.StopID, s.Time, f.Timestamp)
			}
		}
	}
	// The page reads it end to end.
	p := Params{Title: "Court Sq", Stations: []string{"G22"}, Lines: []LineDirection{{"G", "S"}}}
	d := Select(p, []*Feed{f}, time.Unix(f.Timestamp, 0), ny)
	if len(d.Rows[0].Arrivals) == 0 {
		t.Error("no southbound G trains at Court Sq")
	}
}

func TestSelect(t *testing.T) {
	numbered := mustParse(t, encodeFeed(at(-1),
		run("7a", "7", "719S", 6, "726S"),
		run("7b", "7X", "719S", 3, "726S"), // express counts as the 7
		run("7c", "7", "719N", 2, "701N"),  // wrong direction
		run("7d", "7", "719S", 1, "725S"),  // sooner than min_minutes
		run("7e", "7", "718S", 4, "726S"),  // another station
		run("6a", "6", "631S", 4, "640S"),  // another line
		// A trip listing the station twice is shown once.
		tTrip{id: "7f", route: "7", stops: []tStop{{id: "719S", arr: at(9)}, {id: "719S", arr: at(11)}, {id: "726S", arr: at(20)}}},
	))
	g := mustParse(t, encodeFeed(at(-2),
		run("ga", "G", "G22S", 5, "F27S"),
		// Northbound G trains end at Court Sq: they can't be boarded.
		tTrip{id: "gb", route: "G", stops: []tStop{{id: "G24N", arr: at(2)}, {id: "G22N", arr: at(4)}}},
		run("gc", "G", "G22N", 7, "G26N"),
	))
	p := Params{
		Title:      "Court Sq",
		Stations:   []string{"719", "G22"},
		Lines:      []LineDirection{{"7", "S"}, {"G", "S"}, {"G", "N"}},
		MinMinutes: 2,
	}
	d := Select(p, []*Feed{numbered, g}, now, ny)

	if want := time.Unix(at(-2), 0); !d.Updated.Equal(want) || d.Updated.Location() != ny {
		t.Errorf("Updated = %v, want the older feed's %v in New York", d.Updated, want)
	}
	got := map[string]string{}
	for _, r := range d.Rows {
		var s []string
		for _, a := range r.Arrivals {
			s = append(s, fmt.Sprintf("%s>%s", clock(a.Time), a.Destination))
		}
		got[r.Line+r.Direction] = strings.Join(s, " ")
	}
	want := map[string]string{
		"7S": "7:45>34 St-Hudson Yards 7:48>34 St-Hudson Yards 7:51>34 St-Hudson Yards",
		"GS": "7:47>Church Av",
		"GN": "7:49>Greenpoint Av",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rows:\n got %v\nwant %v", got, want)
	}

	// Without feed timestamps, Updated is the fetch time.
	if d := Select(p, []*Feed{{}}, now, ny); !d.Updated.Equal(now) {
		t.Errorf("Updated = %v, want now", d.Updated)
	}
}

func mustParse(t testing.TB, b []byte) *Feed {
	t.Helper()
	f, err := ParseFeed(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestParams(t *testing.T) {
	ok := `"title": "Court Sq", "stations": ["F09"], "lines": [{"line": "E", "direction": "S"}]`
	if _, err := New(json.RawMessage(`{`+ok+`}`), pages.Env{}); err != nil {
		t.Fatalf("valid params: %v", err)
	}
	cases := map[string]string{
		"empty":            `{}`,
		"unknown field":    `{` + ok + `, "station": "F09"}`,
		"no title":         `{"stations": ["F09"], "lines": [{"line": "E", "direction": "S"}]}`,
		"no stations":      `{"title": "x", "lines": [{"line": "E", "direction": "S"}]}`,
		"unknown station":  `{"title": "x", "stations": ["Z99"], "lines": [{"line": "E", "direction": "S"}]}`,
		"platform ID":      `{"title": "x", "stations": ["F09S"], "lines": [{"line": "E", "direction": "S"}]}`,
		"no lines":         `{"title": "x", "stations": ["F09"]}`,
		"unknown line":     `{"title": "x", "stations": ["F09"], "lines": [{"line": "K", "direction": "S"}]}`,
		"ambiguous S":      `{"title": "x", "stations": ["F09"], "lines": [{"line": "S", "direction": "S"}]}`,
		"bad direction":    `{"title": "x", "stations": ["F09"], "lines": [{"line": "E", "direction": "uptown"}]}`,
		"duplicate line":   `{"title": "x", "stations": ["F09"], "lines": [{"line": "E", "direction": "S"}, {"line": "E", "direction": "S"}]}`,
		"negative minutes": `{` + ok + `, "min_minutes": -1}`,
		"too many lines": `{"title": "x", "stations": ["F09"], "lines": [` + strings.Repeat(`{"line": "E", "direction": "S"},`, maxRows) +
			`{"line": "E", "direction": "N"}]}`,
	}
	for name, src := range cases {
		_, err := New(json.RawMessage(src), pages.Env{})
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		t.Logf("%s: %v", name, err)
	}
}

// fakeMTA serves feeds by name in place of api-endpoint.mta.info.
type fakeMTA struct {
	feeds map[string][]byte
	mu    sync.Mutex
	got   []string
}

func (f *fakeMTA) RoundTrip(r *http.Request) (*http.Response, error) {
	name, ok := strings.CutPrefix(r.URL.EscapedPath(), "/Dataservice/mtagtfsfeeds/nyct%2F")
	f.mu.Lock()
	f.got = append(f.got, name)
	f.mu.Unlock()
	code, body := http.StatusNotFound, []byte(nil)
	if b, found := f.feeds[name]; ok && r.URL.Host == "api-endpoint.mta.info" && found {
		code, body = http.StatusOK, b
	}
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

func newPage(t *testing.T, params string, fake *fakeMTA) *Page {
	t.Helper()
	pg, err := New(json.RawMessage(params), pages.Env{HTTP: &http.Client{Transport: fake}, Location: ny})
	if err != nil {
		t.Fatal(err)
	}
	p := pg.(*Page)
	p.now = func() time.Time { return now }
	return p
}

func TestFetch(t *testing.T) {
	fake := &fakeMTA{feeds: map[string][]byte{
		"gtfs":      encodeFeed(at(0), run("7a", "7", "719S", 3, "726S")),
		"gtfs-ace":  encodeFeed(at(0), run("ea", "E", "F09S", 4, "E01S")),
		"gtfs-bdfm": encodeFeed(at(0), run("ma", "M", "F09S", 5, "M01S")),
	}}
	p := newPage(t, `{"title": "Court Sq", "stations": ["F09", "719"], "lines": [
		{"line": "7", "direction": "S"}, {"line": "E", "direction": "S"},
		{"line": "M", "direction": "S"}, {"line": "E", "direction": "N"}]}`, fake)
	data, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(fake.got)
	if want := []string{"gtfs", "gtfs-ace", "gtfs-bdfm"}; !slices.Equal(fake.got, want) {
		t.Errorf("fetched %v, want each needed feed once: %v", fake.got, want)
	}
	d := data.(Data)
	if len(d.Rows) != 4 || len(d.Rows[0].Arrivals) != 1 || len(d.Rows[3].Arrivals) != 0 {
		t.Errorf("rows = %+v", d.Rows)
	}

	// Any feed failing fails the page, rather than showing some lines
	// with no trains.
	delete(fake.feeds, "gtfs-bdfm")
	if _, err := p.Fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "gtfs-bdfm") {
		t.Errorf("err = %v, want gtfs-bdfm failure", err)
	}
	fake.feeds["gtfs-bdfm"] = []byte{0x0a, 0x7f}
	if _, err := p.Fetch(context.Background()); err == nil {
		t.Error("malformed feed: no error")
	}
}

// every returns trips on route from stop to last, the first in first
// minutes and then every gap minutes, n of them.
func every(route, stop, last string, first, gap, n int) []tTrip {
	var ts []tTrip
	for i := range n {
		ts = append(ts, run(fmt.Sprintf("%s-%s-%d", route, stop, i), route, stop, first+i*gap, last))
	}
	return ts
}

func drawFeeds(t *testing.T, params string, feeds ...[]tTrip) Data {
	t.Helper()
	var p Params
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	var fs []*Feed
	for _, trips := range feeds {
		fs = append(fs, mustParse(t, encodeFeed(at(-1), trips...)))
	}
	return Select(p, fs, now, ny)
}

func TestCourtSquare(t *testing.T) {
	seven := every("7", "719S", "726S", 2, 4, 12)
	// A short turn and an express.
	seven[2] = run("7st", "7", "719S", 10, "725S")
	seven = append(seven, run("7x", "7X", "719S", 12, "726S"))
	d := drawFeeds(t, `{"title": "Court Sq", "stations": ["F09", "G22", "719"], "lines": [
		{"line": "7", "direction": "S"}, {"line": "E", "direction": "S"},
		{"line": "M", "direction": "S"}, {"line": "G", "direction": "S"}]}`,
		seven,
		every("E", "F09S", "E01S", 3, 5, 12),
		every("M", "F09S", "M01S", 6, 10, 6),
		every("G", "G22S", "F27S", 5, 9, 8),
	)
	rendertest.Golden(t, "court-sq", Draw(d, render.OG))
}

func TestManyLines(t *testing.T) {
	a := every("A", "A51S", "H11S", 1, 6, 16)
	a[1] = run("al1", "A", "A51S", 7, "A65S")
	a[4] = run("al2", "A", "A51S", 25, "A65S")
	a[3] = run("ar", "A", "A51S", 19, "H15S")
	d := drawFeeds(t, `{"title": "Broadway Junction", "stations": ["A51", "J27", "L22"], "min_minutes": 3, "lines": [
		{"line": "A", "direction": "S"}, {"line": "A", "direction": "N"},
		{"line": "C", "direction": "S"}, {"line": "C", "direction": "N"},
		{"line": "J", "direction": "N"}, {"line": "Z", "direction": "N"},
		{"line": "L", "direction": "N"}, {"line": "L", "direction": "S"}]}`,
		slices.Concat(a, every("A", "A51N", "A02N", 2, 7, 16),
			every("C", "A51S", "A55S", 4, 10, 10), every("C", "A51N", "A09N", 6, 10, 10)),
		every("J", "J27N", "G05N", 3, 8, 12),
		slices.Concat(every("L", "L22N", "L01N", 1, 4, 20), every("L", "L22S", "L29S", 2, 4, 20)),
	)
	rendertest.Golden(t, "many-lines", Draw(d, render.OG))
}

func TestOneLine(t *testing.T) {
	d := drawFeeds(t, `{"title": "Sutphin Blvd-Archer Av-JFK Airport and a very long title", "stations": ["G06"],
		"lines": [{"line": "E", "direction": "S"}]}`,
		every("E", "G06S", "E01S", 2, 6, 10),
	)
	rendertest.Golden(t, "one-line", Draw(d, render.OG))
}

func TestNoTrains(t *testing.T) {
	d := drawFeeds(t, `{"title": "Rockaway Park", "stations": ["H15", "H14"],
		"lines": [{"line": "H", "direction": "N"}, {"line": "A", "direction": "N"}]}`,
		nil,
	)
	rendertest.Golden(t, "no-trains", Draw(d, render.OG))
}

func FuzzParseFeed(f *testing.F) {
	sample, err := os.ReadFile("testdata/gtfs-g.pb")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(sample[:4096])
	f.Add(encodeFeed(at(0), run("7a", "7", "719S", 3, "726S")))
	p := Params{Title: "x", Stations: []string{"719", "G22"}, Lines: []LineDirection{{"7", "S"}, {"G", "N"}}}
	f.Fuzz(func(t *testing.T, b []byte) {
		feed, err := ParseFeed(b)
		if err != nil {
			return
		}
		Draw(Select(p, []*Feed{feed}, now, ny), render.OG)
	})
}

func TestBullets(t *testing.T) {
	for id, l := range lines {
		if !slices.Contains(bulletTexts, l.badge) {
			t.Errorf("line %s: no pre-rendered bullet %q; add it to tools/genbullets and run go generate", id, l.badge)
		}
	}
	b := bulletSheet().Bounds()
	h := 0
	for _, s := range bulletSizes {
		h += s
	}
	if b.Dy() != h || b.Dx() < len(bulletTexts)*bulletSizes[len(bulletSizes)-1] {
		t.Errorf("bullets.png is %v; want %d tall and %d wide", b.Size(), h, len(bulletTexts)*bulletSizes[len(bulletSizes)-1])
	}
	for _, c := range []struct{ d, want int }{{10, 20}, {20, 20}, {39, 32}, {40, 40}, {100, 64}} {
		if got := bulletSize(c.d); got != c.want {
			t.Errorf("bulletSize(%d) = %d, want %d", c.d, got, c.want)
		}
	}
}

// TestBulletSheet draws every bullet at every size, for checking the
// glyphs and shades by eye.
func TestBulletSheet(t *testing.T) {
	img := render.New(render.OG)
	ids := slices.Sorted(maps.Keys(lines))
	y := 8
	for _, d := range bulletSizes {
		x := 8
		for _, id := range ids {
			if x+d > render.OG.X {
				break
			}
			drawBullet(img, image.Pt(x+d/2, y+d/2), d, lines[id])
			x += d + 4
		}
		y += d + 6
	}
	rendertest.Golden(t, "bullets", img)
}
