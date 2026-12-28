package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
)

// fakePage renders a gray level chosen by the test, or fails.
type fakePage struct {
	mu      sync.Mutex
	level   uint8
	fail    bool
	fetches int
}

func (p *fakePage) set(level uint8, fail bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.level, p.fail = level, fail
}

func (p *fakePage) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fetches
}

func (p *fakePage) Fetch(context.Context) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fetches++
	if p.fail {
		return nil, errors.New("upstream down")
	}
	return p.level, nil
}

func (p *fakePage) Render(data any, size image.Point) (*image.Paletted, error) {
	img := render.New(size)
	render.Fill(img, image.Rect(0, 0, 10, 10), data.(uint8))
	return img, nil
}

func setup(t *testing.T, sched string) (*Scheduler, *fakePage, string) {
	t.Helper()
	p := &fakePage{level: render.Black}
	reg := pages.Registry{"fake": func(json.RawMessage, pages.Env) (pages.Page, error) { return p, nil }}
	cfg, err := config.Parse([]byte(`{"devices": {
		"AA:BB:CC:DD:EE:01": {"page": "fake", "schedule": "`+sched+`"},
		"AA:BB:CC:DD:EE:02": {"page": "fake", "schedule": "`+sched+`"},
	}}`), reg, pages.Env{})
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if len(s.jobs) != 1 {
		t.Fatalf("%d jobs, want 1 shared by both devices", len(s.jobs))
	}
	return s, p, cfg.Devices["AA:BB:CC:DD:EE:01"].Key
}

func TestScheduler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p, key := setup(t, "0 * * * *") // hourly; the bubble starts at midnight
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go s.Run(ctx)

		// Renders immediately at startup.
		synctest.Wait()
		st, _ := s.State(key)
		if st.Image == nil || p.count() != 1 {
			t.Fatalf("after start: image %v, fetches %d", st.Image, p.count())
		}
		first := st.Image.Filename
		start := time.Now()
		if want := start.Truncate(time.Hour).Add(time.Hour); !st.NextAttempt.Equal(want) {
			t.Errorf("NextAttempt = %v, want %v", st.NextAttempt, want)
		}

		// Unchanged content keeps its filename.
		time.Sleep(time.Hour)
		synctest.Wait()
		st, _ = s.State(key)
		if p.count() != 2 || st.Image.Filename != first {
			t.Errorf("same content: fetches %d, filename %s, want 2, %s", p.count(), st.Image.Filename, first)
		}

		// New content gets a new filename.
		p.set(render.DarkGray, false)
		time.Sleep(time.Hour)
		synctest.Wait()
		st, _ = s.State(key)
		if st.Image.Filename == first {
			t.Error("new content kept the old filename")
		}
		good, lastSuccess := st.Image.Filename, st.LastSuccess

		// Failures keep the last good image and retry with backoff
		// (10s, 20s, 40s, ...) until the next scheduled time.
		p.set(render.LightGray, true)
		time.Sleep(time.Hour)
		synctest.Wait()
		st, _ = s.State(key)
		if st.Image.Filename != good || st.Failures != 1 || st.LastErr == nil {
			t.Errorf("after failure: filename %s, failures %d, err %v", st.Image.Filename, st.Failures, st.LastErr)
		}
		if got := time.Until(st.NextAttempt); got != 10*time.Second {
			t.Errorf("first retry in %v, want 10s", got)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		st, _ = s.State(key)
		if got := time.Until(st.NextAttempt); st.Failures != 2 || got != 20*time.Second {
			t.Errorf("second retry: failures %d, in %v; want 2, 20s", st.Failures, got)
		}

		// Not stale until two scheduled refreshes have passed, plus grace.
		if st.Stale(time.Now()) {
			t.Error("stale after one missed refresh")
		}
		if !st.Stale(lastSuccess.Add(2*time.Hour + staleGrace + time.Second)) {
			t.Error("not stale after two missed refreshes")
		}

		// Recovery resets failures.
		p.set(render.LightGray, false)
		time.Sleep(20 * time.Second)
		synctest.Wait()
		st, _ = s.State(key)
		if st.Failures != 0 || st.LastErr != nil || st.Image.Filename == good {
			t.Errorf("after recovery: failures %d, err %v, filename %s", st.Failures, st.LastErr, st.Image.Filename)
		}
		cancel()
	})
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second}
	for i, w := range want {
		if got := backoff(i + 1); got != w {
			t.Errorf("backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if got := backoff(100); got != maxBackoff {
		t.Errorf("backoff(100) = %v, want %v", got, maxBackoff)
	}
}

func TestFilename(t *testing.T) {
	f := Filename([]byte("png"), time.Unix(1798000000, 0))
	if len(f) != 19 || f[8:] != "-1798000000" {
		t.Errorf("Filename = %q", f)
	}
}
