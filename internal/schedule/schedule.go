// Package schedule parses 5-field cron expressions and finds when they next
// match.
package schedule

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule is one or more parsed cron expressions. It fires whenever any of
// them does.
type Schedule struct {
	crons []*cron
}

// String returns the expressions as given, joined by ", ".
func (s *Schedule) String() string {
	exprs := make([]string, len(s.crons))
	for i, c := range s.crons {
		exprs[i] = c.expr
	}
	return strings.Join(exprs, ", ")
}

// Parse parses one or more cron expressions (see parseCron) into a schedule
// that fires whenever any of them does.
func Parse(exprs ...string) (*Schedule, error) {
	if len(exprs) == 0 {
		return nil, errors.New("no cron expressions")
	}
	s := &Schedule{}
	for _, e := range exprs {
		c, err := parseCron(e)
		if err != nil {
			return nil, err
		}
		s.crons = append(s.crons, c)
	}
	return s, nil
}

// Next returns the first time after t that matches any of s's expressions,
// in t's location, or the zero time if there is none within searchYears.
func (s *Schedule) Next(t time.Time) time.Time {
	var best time.Time
	for _, c := range s.crons {
		if n := c.next(t); !n.IsZero() && (best.IsZero() || n.Before(best)) {
			best = n
		}
	}
	return best
}

// cron is one parsed cron expression.
type cron struct {
	expr                         string
	minute, hour, dom, month, dw uint64 // bit n set: value n matches
	// domStar and dowStar record whether the day fields were unrestricted
	// ("*" or "*/n"). As in Vixie cron, when both are restricted a day
	// matches if either matches.
	domStar, dowStar bool
}

var shorthands = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

type field struct {
	name     string
	min, max int
	names    []string // names[i] stands for min+i
}

var fields = [5]field{
	{name: "minute", min: 0, max: 59},
	{name: "hour", min: 0, max: 23},
	{name: "day of month", min: 1, max: 31},
	{name: "month", min: 1, max: 12, names: []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	// 7 is also Sunday; it is folded into 0 after parsing.
	{name: "day of week", min: 0, max: 7, names: []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

// parseCron parses a cron expression: minute, hour, day of month, month and day
// of week, each a "*", a value, a range "a-b", or a list of these joined by
// commas, optionally with a step "/n". Months and weekdays accept
// three-letter English names. The shorthands @yearly, @annually, @monthly,
// @weekly, @daily, @midnight and @hourly are also accepted.
func parseCron(expr string) (*cron, error) {
	src := strings.TrimSpace(expr)
	if sh, ok := shorthands[strings.ToLower(src)]; ok {
		src = sh
	}
	parts := strings.Fields(src)
	if len(parts) != 5 {
		return nil, fmt.Errorf("cron %q: want 5 fields, got %d", expr, len(parts))
	}
	s := &cron{expr: expr}
	dst := [5]*uint64{&s.minute, &s.hour, &s.dom, &s.month, &s.dw}
	for i, p := range parts {
		bits, err := fields[i].parse(p)
		if err != nil {
			return nil, fmt.Errorf("cron %q: %s: %w", expr, fields[i].name, err)
		}
		*dst[i] = bits
	}
	if s.dw&(1<<7) != 0 {
		s.dw = s.dw&^(1<<7) | 1
	}
	s.domStar = strings.HasPrefix(parts[2], "*")
	s.dowStar = strings.HasPrefix(parts[4], "*")
	// Reject schedules that can never fire, such as February 30.
	if s.next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)).IsZero() {
		return nil, fmt.Errorf("cron %q never matches", expr)
	}
	return s, nil
}

func (f field) parse(s string) (uint64, error) {
	var bits uint64
	for item := range strings.SplitSeq(s, ",") {
		rng, stepStr, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			var err error
			if step, err = strconv.Atoi(stepStr); err != nil || step < 1 || step > f.max {
				return 0, fmt.Errorf("bad step %q", stepStr)
			}
		}
		lo, hi := f.min, f.max
		switch {
		case rng == "*":
			if f.max == 7 {
				hi = 6 // "*" for weekdays is 0-6, so a step doesn't hit Sunday twice
			}
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			var err error
			if lo, err = f.value(a); err != nil {
				return 0, err
			}
			if hi, err = f.value(b); err != nil {
				return 0, err
			}
			if lo > hi {
				return 0, fmt.Errorf("bad range %q", rng)
			}
		default:
			var err error
			if lo, err = f.value(rng); err != nil {
				return 0, err
			}
			hi = lo
			if hasStep {
				hi = f.max // "a/n" means from a to the end, every n
			}
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	return bits, nil
}

func (f field) value(s string) (int, error) {
	for i, n := range f.names {
		if strings.EqualFold(s, n) {
			return f.min + i, nil
		}
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < f.min || v > f.max {
		return 0, fmt.Errorf("bad value %q (want %d-%d)", s, f.min, f.max)
	}
	return v, nil
}

// searchYears bounds how far Next looks ahead. Every valid schedule fires
// within a leap cycle (8 years spans the 1900/2100-style skipped leap day).
const searchYears = 9

// next returns the first time after t that matches s, in t's location, or
// the zero time if there is none within searchYears.
//
// Matching is by wall-clock time. A time that does not exist because of a
// daylight-saving jump forward is skipped; a time that occurs twice because
// of a jump back matches only once.
func (s *cron) next(t time.Time) time.Time {
	loc := t.Location()
	// c walks forward through wall-clock times, represented in UTC so that
	// arithmetic on it is plain calendar arithmetic.
	c := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC).Add(time.Minute)
	end := c.AddDate(searchYears, 0, 0)
	for c.Before(end) {
		switch {
		case s.month&(1<<uint(c.Month())) == 0:
			c = time.Date(c.Year(), c.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		case !s.dayMatches(c):
			c = time.Date(c.Year(), c.Month(), c.Day()+1, 0, 0, 0, 0, time.UTC)
		case s.hour&(1<<uint(c.Hour())) == 0:
			c = c.Truncate(time.Hour).Add(time.Hour)
		case s.minute&(1<<uint(c.Minute())) == 0:
			c = c.Add(time.Minute)
		default:
			r := time.Date(c.Year(), c.Month(), c.Day(), c.Hour(), c.Minute(), 0, 0, loc)
			if r.Hour() == c.Hour() && r.Minute() == c.Minute() && r.After(t) {
				return r
			}
			c = c.Add(time.Minute)
		}
	}
	return time.Time{}
}

func (s *cron) dayMatches(c time.Time) bool {
	dom := s.dom&(1<<uint(c.Day())) != 0
	dow := s.dw&(1<<uint(c.Weekday())) != 0
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}
