package status

import (
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"
)

func TestRing(t *testing.T) {
	r := NewRing[int](3)
	if got := r.Items(); len(got) != 0 {
		t.Errorf("empty = %v", got)
	}
	for i := 1; i <= 5; i++ {
		r.Add(i)
	}
	if got := r.Items(); !slices.Equal(got, []int{3, 4, 5}) {
		t.Errorf("Items = %v, want [3 4 5]", got)
	}
}

func TestLowBatteryHysteresis(t *testing.T) {
	s := NewStore(3.5)
	now := time.Now()
	steps := []struct {
		volts float64
		want  bool
	}{
		{3.8, false},
		{3.49, true},
		{3.55, true}, // above threshold but within hysteresis
		{0, true},    // no reading: unchanged
		{3.61, false},
		{3.52, false},
	}
	for _, st := range steps {
		if got := s.Update(now, Seen{MAC: "AA", Battery: st.volts}); got != st.want {
			t.Errorf("%.2f V: low = %v, want %v", st.volts, got, st.want)
		}
	}
}

func TestLogHandler(t *testing.T) {
	s := NewStore(3.5)
	log := slog.New(s.LogHandler(slog.NewTextHandler(io.Discard, nil), slog.LevelInfo)).With("page", "x")
	log.Debug("hidden")
	log.Warn("refresh failed", "err", "boom")
	got := s.ServerLogs()
	if len(got) != 1 || got[0].Message != "refresh failed" || got[0].Detail != "page=x err=boom" || got[0].Level != "WARN" {
		t.Errorf("logs = %+v", got)
	}
}
