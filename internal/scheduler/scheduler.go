// Package scheduler fetches and renders each page on its schedule and keeps
// the latest good image in memory.
package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/schedule"
)

// Image is a rendered, encoded screen.
type Image struct {
	// Filename is what the device caches the image under:
	// <8 hex digits of content hash>-<unix time first rendered>.
	Filename string
	PNG      []byte
	// OneBit reports the image was over the size limit at 2 bits.
	OneBit bool
	// Paletted is the image before encoding, for drawing markers over.
	Paletted *image.Paletted
	// Created is when this content was first rendered.
	Created time.Time
}

// NewImage encodes img and names it by content hash and created time.
func NewImage(img *image.Paletted, created time.Time) (*Image, error) {
	enc, err := render.Encode(img)
	if err != nil {
		return nil, err
	}
	return &Image{
		Filename: Filename(enc.PNG, created),
		PNG:      enc.PNG,
		OneBit:   enc.OneBit,
		Paletted: img,
		Created:  created,
	}, nil
}

// Filename returns <8 hex digits of png's SHA-256>-<created as unix time>:
// 19 characters, within the firmware's 31, and ending in the 10-digit
// timestamp it expects.
func Filename(png []byte, created time.Time) string {
	sum := sha256.Sum256(png)
	return hex.EncodeToString(sum[:4]) + "-" + strconv.FormatInt(created.Unix(), 10)
}

// State is a render key's current state.
type State struct {
	// Image is the latest good render, or nil if there hasn't been one.
	Image *Image
	// LastSuccess is when Image's data was last fetched.
	LastSuccess time.Time
	// LastErr is the error from the latest attempt, if it failed.
	LastErr error
	// Failures counts consecutive failed attempts.
	Failures int
	// NextAttempt is when the next refresh will start: the next scheduled
	// time, or a retry after a failure. While a refresh runs it is the
	// time that refresh started.
	NextAttempt time.Time
	Schedule    *schedule.Schedule
	PageName    string
}

// Stale reports whether the key's data is old enough to flag: two
// scheduled refreshes have come and gone (plus grace for a slow fetch)
// since the last success.
func (s State) Stale(now time.Time) bool {
	if s.Image == nil {
		return false
	}
	second := s.Schedule.Next(s.Schedule.Next(s.LastSuccess))
	return !second.IsZero() && now.After(second.Add(staleGrace))
}

const (
	staleGrace   = 10 * time.Minute
	fetchTimeout = time.Minute
	minBackoff   = 10 * time.Second
	maxBackoff   = 30 * time.Minute
	// maxSleep bounds each wait, so a wall-clock jump (NTP at boot,
	// suspend) is noticed within this long.
	maxSleep = time.Minute
)

func backoff(failures int) time.Duration {
	d := minBackoff
	for i := 1; i < failures && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

type job struct {
	key   string
	page  pages.Page
	sched *schedule.Schedule
	name  string

	mu    sync.Mutex
	state State
}

// Scheduler refreshes every render key in a config.
type Scheduler struct {
	loc  *time.Location
	log  *slog.Logger
	size image.Point
	jobs map[string]*job
}

// New returns a scheduler for cfg's devices. It does nothing until Run.
func New(cfg *config.Config, log *slog.Logger) *Scheduler {
	s := &Scheduler{loc: cfg.Location, log: log, size: render.OG, jobs: map[string]*job{}}
	for _, d := range cfg.Devices {
		if _, ok := s.jobs[d.Key]; ok {
			continue
		}
		s.jobs[d.Key] = &job{
			key: d.Key, page: d.Page, sched: d.Schedule, name: d.PageName,
			state: State{Schedule: d.Schedule, PageName: d.PageName},
		}
	}
	return s
}

// Run refreshes every key immediately, then on its schedule, until ctx is
// done.
func (s *Scheduler) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, j := range s.jobs {
		wg.Go(func() { s.loop(ctx, j) })
	}
	wg.Wait()
}

// State returns key's state; ok is false for an unknown key.
func (s *Scheduler) State(key string) (State, bool) {
	j, ok := s.jobs[key]
	if !ok {
		return State{}, false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state, true
}

// States returns every key's state, keyed by render key.
func (s *Scheduler) States() map[string]State {
	out := make(map[string]State, len(s.jobs))
	for k := range s.jobs {
		out[k], _ = s.State(k)
	}
	return out
}

func (s *Scheduler) loop(ctx context.Context, j *job) {
	for {
		now := time.Now().In(s.loc)
		j.mu.Lock()
		j.state.NextAttempt = now
		j.mu.Unlock()

		err := s.refresh(ctx, j, now)
		if ctx.Err() != nil {
			return
		}

		now = time.Now().In(s.loc)
		j.mu.Lock()
		next := j.sched.Next(now)
		if err != nil {
			j.state.LastErr = err
			j.state.Failures++
			if retry := now.Add(backoff(j.state.Failures)); next.IsZero() || retry.Before(next) {
				next = retry
			}
			s.log.Warn("refresh failed", "page", j.name, "key", j.key, "failures", j.state.Failures, "retry", next.Format(time.DateTime), "err", err)
		} else {
			j.state.LastErr = nil
			j.state.Failures = 0
		}
		j.state.NextAttempt = next
		j.mu.Unlock()

		if !sleepUntil(ctx, next) {
			return
		}
	}
}

func (s *Scheduler) refresh(ctx context.Context, j *job, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	data, err := j.page.Fetch(ctx)
	if err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	pal, err := j.page.Render(data, s.size)
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	img, err := NewImage(pal, now)
	if err != nil {
		return fmt.Errorf("encode: %w", err)
	}

	j.mu.Lock()
	defer j.mu.Unlock()
	if old := j.state.Image; old != nil && hashPart(old.Filename) == hashPart(img.Filename) {
		// Same content: keep the old filename so devices skip the download.
		img = old
	} else if img.OneBit {
		s.log.Warn("image over size limit at 2 bits; sent as 1-bit", "page", j.name, "key", j.key)
	}
	j.state.Image = img
	j.state.LastSuccess = now
	s.log.Info("refreshed", "page", j.name, "key", j.key, "filename", img.Filename, "bytes", len(img.PNG))
	return nil
}

func hashPart(filename string) string { return filename[:8] }

// sleepUntil waits until the wall clock reaches t or ctx is done, and
// reports whether it reached t.
func sleepUntil(ctx context.Context, t time.Time) bool {
	for {
		d := time.Until(t)
		if d <= 0 {
			return true
		}
		timer := time.NewTimer(min(d, maxSleep))
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}
