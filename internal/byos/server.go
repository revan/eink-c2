// Package byos serves the TRMNL BYOS API, plus a status page and image
// previews.
package byos

import (
	"encoding/json"
	"fmt"
	"image"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages/message"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/scheduler"
	"github.com/revan/eink-c2/internal/status"
)

const (
	// unconfiguredRefresh is how often a device missing from the config
	// checks back.
	unconfiguredRefresh = time.Hour
	// minRefresh is the shortest refresh_rate sent, so a device that wakes
	// a little early doesn't come straight back.
	minRefresh = time.Minute
	// refreshSlack is added to a scheduled time, so the device wakes after
	// the refresh has had time to finish.
	refreshSlack = 30 * time.Second
	// startupFailures is how many failed attempts a key may have, with no
	// image yet, before devices see an error screen instead of "starting".
	startupFailures = 3
	// imageTTL is how long an image no longer handed out stays
	// downloadable, for a device that got its URL just before a refresh.
	imageTTL   = 2 * time.Hour
	maxLogBody = 64 << 10
	maxScreens = 64
)

// Server is the HTTP side of the app.
type Server struct {
	cfg    *config.Config
	sched  *scheduler.Scheduler
	status *status.Store
	log    *slog.Logger
	start  time.Time

	mu      sync.Mutex
	images  map[string]*stored          // by filename
	screens map[string]*scheduler.Image // system screens and marker overlays, by cache key
}

type stored struct {
	img      *scheduler.Image
	lastUsed time.Time
}

// New returns a server for cfg.
func New(cfg *config.Config, sched *scheduler.Scheduler, st *status.Store, log *slog.Logger) *Server {
	return &Server{
		cfg: cfg, sched: sched, status: st, log: log, start: time.Now(),
		images:  map[string]*stored{},
		screens: map[string]*scheduler.Image{},
	}
}

// Handler returns the server's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/setup", s.setup)
	mux.HandleFunc("GET /api/display", s.display)
	mux.HandleFunc("POST /api/log", s.deviceLog)
	mux.HandleFunc("GET /images/{name}", s.image)
	mux.HandleFunc("GET /preview/{mac}", s.preview)
	mux.HandleFunc("GET /status", s.statusPage)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/status", http.StatusFound)
	})
	return mux
}

// setupResponse is what /api/setup returns.
type setupResponse struct {
	Status     int    `json:"status"`
	APIKey     string `json:"api_key"`
	FriendlyID string `json:"friendly_id"`
	ImageURL   string `json:"image_url"`
	Message    string `json:"message"`
}

// apiKey is returned by setup and ignored afterwards; the server has no
// authentication.
const apiKey = "eink-c2"

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	mac, err := config.CanonicalMAC(r.Header.Get("ID"))
	if err != nil {
		http.Error(w, "missing or bad ID header", http.StatusBadRequest)
		return
	}
	img, err := s.deviceImage(time.Now().In(s.cfg.Location), mac)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("setup", "mac", mac, "fw", r.Header.Get("FW-Version"), "model", r.Header.Get("Model"))
	writeJSON(w, setupResponse{
		Status:     200,
		APIKey:     apiKey,
		FriendlyID: strings.ReplaceAll(mac, ":", "")[6:],
		ImageURL:   s.imageURL(r, img.Filename),
		Message:    "Device " + mac + " registered with eink-c2",
	})
}

// displayResponse is what /api/display returns. refresh_rate must be a JSON
// number: the firmware reads a string as 0 and wakes immediately.
type displayResponse struct {
	Status          int     `json:"status"`
	ImageURL        string  `json:"image_url"`
	Filename        string  `json:"filename"`
	RefreshRate     int     `json:"refresh_rate"`
	ResetFirmware   bool    `json:"reset_firmware"`
	UpdateFirmware  bool    `json:"update_firmware"`
	FirmwareURL     *string `json:"firmware_url"`
	SpecialFunction string  `json:"special_function"`
}

func (s *Server) display(w http.ResponseWriter, r *http.Request) {
	mac, err := config.CanonicalMAC(r.Header.Get("ID"))
	if err != nil {
		http.Error(w, "missing or bad ID header", http.StatusBadRequest)
		return
	}
	now := time.Now().In(s.cfg.Location)
	_, configured := s.cfg.Devices[mac]
	battery, _ := strconv.ParseFloat(r.Header.Get("Battery-Voltage"), 64)
	rssi, _ := strconv.Atoi(r.Header.Get("RSSI"))
	low := s.status.Update(now, status.Seen{
		MAC: mac, Configured: configured, Battery: battery, RSSI: rssi,
		Firmware: r.Header.Get("FW-Version"), Model: r.Header.Get("Model"),
	})

	img, refresh, err := s.screen(now, mac, low)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.status.Sent(mac, img.Filename, refresh)
	writeJSON(w, displayResponse{
		Status:          0,
		ImageURL:        s.imageURL(r, img.Filename),
		Filename:        img.Filename,
		RefreshRate:     refresh,
		SpecialFunction: "none",
	})
}

// deviceImage returns what mac would be shown now, without recording
// anything about the device.
func (s *Server) deviceImage(now time.Time, mac string) (*scheduler.Image, error) {
	low := false
	for _, d := range s.status.Devices() {
		if d.MAC == mac {
			low = d.LowBattery
		}
	}
	img, _, err := s.screen(now, mac, low)
	return img, err
}

// screen picks the image for a device and its refresh_rate in seconds, and
// makes the image downloadable.
func (s *Server) screen(now time.Time, mac string, lowBattery bool) (*scheduler.Image, int, error) {
	img, refresh, err := s.pick(now, mac, lowBattery)
	if err != nil {
		return nil, 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.images[img.Filename] = &stored{img: img, lastUsed: now}
	for name, st := range s.images {
		if now.Sub(st.lastUsed) > imageTTL {
			delete(s.images, name)
		}
	}
	return img, seconds(refresh), nil
}

func (s *Server) pick(now time.Time, mac string, lowBattery bool) (*scheduler.Image, time.Duration, error) {
	dev, ok := s.cfg.Devices[mac]
	if !ok {
		img, err := s.system(now, "Not configured", "Add this device to the eink-c2 config:\n\n"+mac)
		return img, unconfiguredRefresh, err
	}
	st, _ := s.sched.State(dev.Key)

	// Wake for the next scheduled refresh, or sooner for a pending retry.
	// While a refresh is running, NextAttempt is in the past, so the
	// device comes back after minRefresh.
	// An unset NextAttempt means the first refresh hasn't started yet.
	wake := dev.Schedule.Next(now)
	if st.NextAttempt.Before(wake) || wake.IsZero() {
		wake = st.NextAttempt
	}
	refresh := max(wake.Sub(now)+refreshSlack, minRefresh)

	if st.Image == nil {
		if st.Failures >= startupFailures {
			img, err := s.system(now, "Can't load "+dev.PageName, errText(st.LastErr))
			return img, refresh, err
		}
		img, err := s.system(now, "Starting up", "Loading "+dev.PageName+"…")
		return img, refresh, err
	}
	var marks []string
	if st.Stale(now) {
		marks = append(marks, "Data from "+st.LastSuccess.Format("Jan 2 15:04"))
	}
	if lowBattery {
		marks = append(marks, "Low battery")
	}
	if len(marks) == 0 {
		return st.Image, refresh, nil
	}
	img, err := s.marked(st.Image, marks)
	return img, refresh, err
}

// system returns a cached message screen.
func (s *Server) system(now time.Time, title, text string) (*scheduler.Image, error) {
	key := "system\x00" + title + "\x00" + text
	s.mu.Lock()
	img, ok := s.screens[key]
	s.mu.Unlock()
	if ok {
		return img, nil
	}
	img, err := scheduler.NewImage(message.Draw(render.OG, title, text), now)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screens[key] = img
	return img, nil
}

// marked returns base with markers drawn over it, cached.
func (s *Server) marked(base *scheduler.Image, marks []string) (*scheduler.Image, error) {
	key := "marked\x00" + base.Filename + "\x00" + strings.Join(marks, "\x00")
	s.mu.Lock()
	img, ok := s.screens[key]
	s.mu.Unlock()
	if ok {
		return img, nil
	}
	pal := image.NewPaletted(base.Paletted.Rect, base.Paletted.Palette)
	copy(pal.Pix, base.Paletted.Pix)
	drawMarkers(pal, marks)
	img, err := scheduler.NewImage(pal, base.Created)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Overlays change only when a key's image, staleness or a device's
	// battery state does, so a handful is plenty; past that, start over.
	if len(s.screens) > maxScreens {
		for k := range s.screens {
			if strings.HasPrefix(k, "marked\x00") {
				delete(s.screens, k)
			}
		}
	}
	s.screens[key] = img
	return img, nil
}

func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(r.PathValue("name"), ".png")
	s.mu.Lock()
	st, ok := s.images[name]
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	writePNG(w, st.img.PNG)
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	mac, err := config.CanonicalMAC(r.PathValue("mac"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	img, err := s.deviceImage(time.Now().In(s.cfg.Location), mac)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writePNG(w, img.PNG)
}

// LogRequest is the body of POST /api/log.
type LogRequest struct {
	Logs []json.RawMessage `json:"logs"`
}

func (s *Server) deviceLog(w http.ResponseWriter, r *http.Request) {
	mac, err := config.CanonicalMAC(r.Header.Get("ID"))
	if err != nil {
		http.Error(w, "missing or bad ID header", http.StatusBadRequest)
		return
	}
	var req LogRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLogBody)).Decode(&req); err != nil {
		http.Error(w, "bad log body: "+err.Error(), http.StatusBadRequest)
		return
	}
	now := time.Now()
	for _, raw := range req.Logs {
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		msg := ""
		for _, k := range []string{"message", "log_message"} {
			if v, ok := fields[k].(string); ok {
				msg = v
				break
			}
		}
		s.status.DeviceLog(mac, status.LogEntry{Time: now, Message: msg, Detail: string(raw)})
		s.log.Info("device log", "mac", mac, "message", msg)
	}
	writeJSON(w, map[string]int{"status": 200})
}

// imageURL builds an absolute URL for filename, from base_url or else the
// request's host.
func (s *Server) imageURL(r *http.Request, filename string) string {
	base := s.cfg.BaseURL
	if base == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + "/images/" + filename + ".png"
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// writePNG serves an image. The firmware picks its decoder from
// Content-Type, so it must be exactly image/png.
func writePNG(w http.ResponseWriter, b []byte) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

func seconds(d time.Duration) int { return int(math.Ceil(d.Seconds())) }

func errText(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprint(err)
}
