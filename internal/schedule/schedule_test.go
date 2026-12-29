package schedule

import (
	"testing"
	"time"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestNext(t *testing.T) {
	utc := time.UTC
	at := func(y int, mo time.Month, d, h, mi int) time.Time { return time.Date(y, mo, d, h, mi, 0, 0, utc) }
	// 2026-12-28 is a Monday.
	cases := []struct {
		expr string
		from time.Time
		want time.Time
	}{
		{"* * * * *", at(2026, 12, 28, 10, 0), at(2026, 12, 28, 10, 1)},
		{"0 7 * * *", at(2026, 12, 28, 6, 59), at(2026, 12, 28, 7, 0)},
		{"0 7 * * *", at(2026, 12, 28, 7, 0), at(2026, 12, 29, 7, 0)}, // strictly after
		{"@daily", at(2026, 12, 31, 12, 0), at(2027, 1, 1, 0, 0)},
		{"@hourly", at(2026, 12, 28, 10, 30), at(2026, 12, 28, 11, 0)},
		{"*/15 * * * *", at(2026, 12, 28, 10, 16), at(2026, 12, 28, 10, 30)},
		{"5/20 * * * *", at(2026, 12, 28, 10, 26), at(2026, 12, 28, 10, 45)},
		{"0 9-17/4 * * *", at(2026, 12, 28, 14, 0), at(2026, 12, 28, 17, 0)},
		{"0 8 * * mon-fri", at(2026, 12, 31, 9, 0), at(2027, 1, 1, 8, 0)},
		{"0 8 * * sat,sun", at(2026, 12, 28, 9, 0), at(2027, 1, 2, 8, 0)},
		{"0 8 * * 7", at(2026, 12, 28, 9, 0), at(2027, 1, 3, 8, 0)}, // 7 is Sunday
		{"0 0 29 feb *", at(2026, 12, 28, 0, 0), at(2028, 2, 29, 0, 0)},
		{"0 0 31 * *", at(2027, 1, 31, 1, 0), at(2027, 3, 31, 0, 0)},
		// Both day fields restricted: either matches (the 1st, or a Friday).
		{"0 0 1 * fri", at(2026, 12, 28, 0, 0), at(2027, 1, 1, 0, 0)},
		{"0 0 1 * fri", at(2027, 1, 1, 1, 0), at(2027, 1, 8, 0, 0)},
		// Day of month restricted, weekday "*": only the day of month.
		{"0 0 1 * *", at(2026, 12, 28, 0, 0), at(2027, 1, 1, 0, 0)},
		{"0 12 * JAN *", at(2026, 12, 28, 0, 0), at(2027, 1, 1, 12, 0)},
		// Seconds in from are ignored, but the result is still after from.
		{"* * * * *", time.Date(2026, 12, 28, 10, 0, 59, 0, utc), at(2026, 12, 28, 10, 1)},
	}
	for _, c := range cases {
		s, err := Parse(c.expr)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.expr, err)
			continue
		}
		if got := s.Next(c.from); !got.Equal(c.want) {
			t.Errorf("%q.Next(%v) = %v, want %v", c.expr, c.from, got, c.want)
		}
	}
}

func TestNextDST(t *testing.T) {
	ny := mustLoad(t, "America/New_York")
	at := func(y int, mo time.Month, d, h, mi int) time.Time { return time.Date(y, mo, d, h, mi, 0, 0, ny) }

	// 2027-03-14: 02:00 EST jumps to 03:00 EDT. 02:30 doesn't exist that
	// day and is skipped.
	s, _ := Parse("30 2 * * *")
	if got, want := s.Next(at(2027, 3, 14, 1, 0)), at(2027, 3, 15, 2, 30); !got.Equal(want) {
		t.Errorf("spring forward: got %v, want %v", got, want)
	}
	// Daily at 7 stays at 7 local across the change.
	s, _ = Parse("0 7 * * *")
	if got, want := s.Next(at(2027, 3, 13, 8, 0)), at(2027, 3, 14, 7, 0); !got.Equal(want) || got.Hour() != 7 {
		t.Errorf("across spring forward: got %v, want %v", got, want)
	}

	// 2027-11-07: 02:00 EDT falls back to 01:00 EST, so 01:30 happens twice.
	// It matches once.
	s, _ = Parse("30 1 * * *")
	first := s.Next(at(2027, 11, 7, 0, 0))
	if first.Hour() != 1 || first.Minute() != 30 {
		t.Fatalf("fall back: first = %v", first)
	}
	if got, want := s.Next(first), at(2027, 11, 8, 1, 30); !got.Equal(want) {
		t.Errorf("fall back: after %v got %v, want %v", first, got, want)
	}
	// Every-minute schedules still advance through the repeated hour.
	s, _ = Parse("* * * * *")
	firstEST := time.Date(2027, 11, 7, 6, 10, 0, 0, time.UTC).In(ny) // 01:10 EST, the second pass
	if got := s.Next(firstEST); !got.After(firstEST) {
		t.Errorf("every minute after %v: got %v", firstEST, got)
	}
}

func TestNextUnion(t *testing.T) {
	at := func(d, h, mi int) time.Time { return time.Date(2026, 12, d, h, mi, 0, 0, time.UTC) }
	// Every 3 minutes on weekday mornings, hourly otherwise. 2026-12-28 is
	// a Monday.
	s, err := Parse("*/3 6-9 * * mon-fri", "0 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.String(); got != "*/3 6-9 * * mon-fri, 0 * * * *" {
		t.Errorf("String() = %q", got)
	}
	cases := []struct{ from, want time.Time }{
		{at(28, 5, 10), at(28, 6, 0)},
		{at(28, 6, 0), at(28, 6, 3)},
		{at(28, 9, 58), at(28, 10, 0)},
		{at(28, 10, 0), at(28, 11, 0)},
		{at(26, 6, 10), at(26, 7, 0)}, // Saturday: hourly only
	}
	for _, c := range cases {
		if got := s.Next(c.from); !got.Equal(c.want) {
			t.Errorf("Next(%v) = %v, want %v", c.from, got, c.want)
		}
	}
	if _, err := Parse(); err == nil {
		t.Error("Parse(): no error")
	}
	if _, err := Parse("@daily", "bad"); err == nil {
		t.Error(`Parse("@daily", "bad"): no error`)
	}
}

func TestParseErrors(t *testing.T) {
	for _, expr := range []string{
		"",
		"* * * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"5-1 * * * *",
		"a * * * *",
		"1,,2 * * * *",
		"@reboot",
		"0 0 30 feb *",
	} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("Parse(%q): no error", expr)
		}
	}
}

func FuzzNext(f *testing.F) {
	for _, s := range []string{"0 7 * * *", "*/5 1-3 * jan-mar mon", "@weekly", "0 0 29 2 *", "1,2,3 4/5 6-7/2 * 0,7"} {
		f.Add(s, int64(1798000000))
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, expr string, unix int64) {
		s, err := Parse(expr)
		if err != nil {
			return
		}
		from := time.Unix(unix%(1<<34), 0).In(ny)
		next := s.Next(from)
		if next.IsZero() {
			// A valid schedule fires within its search window, except
			// near the far end of time where the window runs out.
			if from.Year() < 2500 {
				t.Fatalf("%q.Next(%v) = zero", expr, from)
			}
			return
		}
		if !next.After(from) {
			t.Fatalf("%q.Next(%v) = %v, not after", expr, from, next)
		}
	})
}
