// Package status keeps recent device telemetry and logs in memory for the
// status page.
package status

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"
)

// Ring is a fixed-size buffer keeping the most recent items.
type Ring[T any] struct {
	items []T
	next  int
	full  bool
}

// NewRing returns a ring holding up to n items.
func NewRing[T any](n int) *Ring[T] { return &Ring[T]{items: make([]T, n)} }

// Add appends v, dropping the oldest item if the ring is full.
func (r *Ring[T]) Add(v T) {
	r.items[r.next] = v
	r.next = (r.next + 1) % len(r.items)
	if r.next == 0 {
		r.full = true
	}
}

// Items returns the items, oldest first.
func (r *Ring[T]) Items() []T {
	if !r.full {
		return append([]T(nil), r.items[:r.next]...)
	}
	return append(append([]T(nil), r.items[r.next:]...), r.items[:r.next]...)
}

// LogEntry is one log line from a device or the server.
type LogEntry struct {
	Time    time.Time
	Level   string
	Message string
	// Detail holds the rest: a device's raw JSON entry, or a server log
	// line's attributes.
	Detail string
}

// Device is what the server last heard from a device.
type Device struct {
	MAC         string
	Configured  bool
	LastSeen    time.Time
	Battery     float64 // volts; 0 if never reported
	LowBattery  bool
	RSSI        int
	Firmware    string
	Model       string
	Filename    string // last filename sent
	RefreshRate int    // last refresh_rate sent
	Logs        []LogEntry
}

type device struct {
	Device // Logs unused; see logs
	logs   *Ring[LogEntry]
}

const (
	deviceLogSize = 50
	serverLogSize = 200
	// A battery is taken to be empty at emptyVolts and full at fullVolts.
	emptyVolts = 3.0
	fullVolts  = 4.2
	// hysteresis is how many percentage points above the threshold a
	// battery must read before the low-battery marker clears, so a reading
	// hovering at the threshold doesn't toggle it (and the filename) on
	// every wake.
	hysteresis = 5
)

// BatteryPercent is the battery's charge, from 0 to 100, taking it to be
// linear in voltage. It is meaningless if Battery is 0.
func (d Device) BatteryPercent() int {
	frac := (d.Battery - emptyVolts) / (fullVolts - emptyVolts)
	return int(math.Round(100 * min(max(frac, 0), 1)))
}

// Store holds status for all devices and recent server logs.
type Store struct {
	mu         sync.Mutex
	lowPercent int
	devices    map[string]*device
	serverLogs *Ring[LogEntry]
}

// NewStore returns a store that flags batteries below lowPercent.
func NewStore(lowPercent int) *Store {
	return &Store{lowPercent: lowPercent, devices: map[string]*device{}, serverLogs: NewRing[LogEntry](serverLogSize)}
}

// Seen is what a device reported on one request.
type Seen struct {
	MAC        string
	Configured bool
	// Battery is in volts, or 0 if the request had no Battery-Voltage header.
	Battery  float64
	RSSI     int
	Firmware string
	Model    string
}

// Update records a request from a device and returns whether its battery
// is low, applying hysteresis.
func (s *Store) Update(now time.Time, r Seen) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.device(r.MAC)
	d.LastSeen = now
	d.Configured = r.Configured
	d.RSSI = r.RSSI
	if r.Firmware != "" {
		d.Firmware = r.Firmware
	}
	if r.Model != "" {
		d.Model = r.Model
	}
	if r.Battery > 0 {
		d.Battery = r.Battery
		switch pct := d.BatteryPercent(); {
		case pct < s.lowPercent:
			d.LowBattery = true
		case pct >= min(s.lowPercent+hysteresis, 100):
			d.LowBattery = false
		}
	}
	return d.LowBattery
}

// Sent records the image and refresh rate sent to a device.
func (s *Store) Sent(mac, filename string, refreshRate int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.device(mac)
	d.Filename, d.RefreshRate = filename, refreshRate
}

// DeviceLog records a log entry sent by a device.
func (s *Store) DeviceLog(mac string, e LogEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.device(mac).logs.Add(e)
}

func (s *Store) device(mac string) *device {
	d, ok := s.devices[mac]
	if !ok {
		d = &device{Device: Device{MAC: mac}, logs: NewRing[LogEntry](deviceLogSize)}
		s.devices[mac] = d
	}
	return d
}

// Devices returns a copy of every device's status.
func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Device, 0, len(s.devices))
	for _, d := range s.devices {
		c := d.Device
		c.Logs = d.logs.Items()
		out = append(out, c)
	}
	return out
}

// ServerLogs returns recent server log entries, oldest first.
func (s *Store) ServerLogs() []LogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverLogs.Items()
}

// LogHandler returns a slog.Handler that passes records to next and also
// keeps those at level min or above for the status page.
func (s *Store) LogHandler(next slog.Handler, min slog.Level) slog.Handler {
	return &logHandler{next: next, store: s, min: min}
}

type logHandler struct {
	next  slog.Handler
	store *Store
	min   slog.Level
	attrs []slog.Attr
}

func (h *logHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.min || h.next.Enabled(ctx, l)
}

func (h *logHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= h.min {
		detail := ""
		add := func(a slog.Attr) bool {
			if detail != "" {
				detail += " "
			}
			detail += a.String()
			return true
		}
		for _, a := range h.attrs {
			add(a)
		}
		r.Attrs(add)
		h.store.mu.Lock()
		h.store.serverLogs.Add(LogEntry{Time: r.Time, Level: r.Level.String(), Message: r.Message, Detail: detail})
		h.store.mu.Unlock()
	}
	if h.next.Enabled(ctx, r.Level) {
		return h.next.Handle(ctx, r)
	}
	return nil
}

func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &logHandler{next: h.next.WithAttrs(attrs), store: h.store, min: h.min, attrs: append(append([]slog.Attr(nil), h.attrs...), attrs...)}
}

func (h *logHandler) WithGroup(name string) slog.Handler {
	return &logHandler{next: h.next.WithGroup(name), store: h.store, min: h.min, attrs: h.attrs}
}
