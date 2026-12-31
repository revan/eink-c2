package byos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/font"
	"github.com/revan/eink-c2/internal/render/rendertest"
	"github.com/revan/eink-c2/internal/scheduler"
	"github.com/revan/eink-c2/internal/status"
)

const (
	mac     = "AA:BB:CC:DD:EE:01"
	unknown = "AA:BB:CC:DD:EE:99"
)

// fakePage draws a fixed pattern, or fails when told to.
type fakePage struct {
	mu   sync.Mutex
	fail bool
}

func (p *fakePage) setFail(v bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fail = v
}

func (p *fakePage) Fetch(context.Context) (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail {
		return nil, errors.New("upstream down")
	}
	return nil, nil
}

func (p *fakePage) Render(_ any, size image.Point) (*image.Paletted, error) {
	img := render.New(size)
	for i := range 8 {
		render.Fill(img, image.Rect(i*100, 0, i*100+100, size.Y), uint8(i%4))
	}
	font.Face{Font: font.Bold(), Scale: 3}.Draw(img, image.Pt(20, 200), "fake page", render.Black)
	return img, nil
}

type fixture struct {
	page   *fakePage
	cfg    *config.Config
	sched  *scheduler.Scheduler
	srv    *Server
	h      http.Handler
	cancel context.CancelFunc
}

// newFixture builds a server for one device on an hourly fake page. If
// run, the scheduler is started and its first refresh has finished.
func newFixture(t *testing.T, run bool) *fixture {
	t.Helper()
	f := &fixture{page: &fakePage{}}
	reg := pages.Registry{"fake": func(json.RawMessage, pages.Env) (pages.Page, error) { return f.page, nil }}
	cfg, err := config.Parse([]byte(`{
		"base_url": "http://byos.lan:8080",
		"devices": {"`+mac+`": {"name": "test", "page": "fake", "schedule": "0 * * * *"}},
	}`), reg, pages.Env{})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := status.NewStore(cfg.LowBatteryPercent)
	f.cfg, f.sched = cfg, scheduler.New(cfg, log)
	f.srv = New(cfg, f.sched, st, log)
	f.h = f.srv.Handler()
	if run {
		var ctx context.Context
		ctx, f.cancel = context.WithCancel(t.Context())
		go f.sched.Run(ctx)
		synctest.Wait()
	}
	return f
}

func (f *fixture) stop() {
	if f.cancel != nil {
		f.cancel()
	}
}

func (f *fixture) get(t *testing.T, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

// display calls /api/display and returns the decoded response, checking
// that refresh_rate is a JSON number.
func (f *fixture) display(t *testing.T, headers map[string]string) displayResponse {
	t.Helper()
	w := f.get(t, "/api/display", headers)
	if w.Code != http.StatusOK {
		t.Fatalf("display: %d %s", w.Code, w.Body)
	}
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["refresh_rate"].(float64); !ok {
		t.Errorf("refresh_rate is %T, want a JSON number", raw["refresh_rate"])
	}
	var resp displayResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

// download fetches a display response's image and checks how it is served.
func (f *fixture) download(t *testing.T, resp displayResponse) *image.Paletted {
	t.Helper()
	path := strings.TrimPrefix(resp.ImageURL, "http://byos.lan:8080")
	if path == resp.ImageURL {
		t.Fatalf("image_url %q doesn't use base_url", resp.ImageURL)
	}
	w := f.get(t, path, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("GET %s: %d %q", path, w.Code, w.Header().Get("Content-Type"))
	}
	if w.Body.Len() > render.MaxBytes {
		t.Errorf("image is %d bytes", w.Body.Len())
	}
	img, err := png.Decode(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return img.(*image.Paletted)
}

func TestSetup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true)
		defer f.stop()
		w := f.get(t, "/api/setup", map[string]string{"ID": "aa:bb:cc:dd:ee:01", "FW-Version": "1.6.0"})
		var resp setupResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Status != 200 || resp.APIKey == "" || resp.FriendlyID != "DDEE01" || !strings.HasPrefix(resp.ImageURL, "http://byos.lan:8080/images/") {
			t.Errorf("setup = %+v", resp)
		}
	})
}

func TestMissingID(t *testing.T) {
	f := newFixture(t, false)
	for _, path := range []string{"/api/setup", "/api/display"} {
		if w := f.get(t, path, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s without ID: %d", path, w.Code)
		}
	}
}

func TestDisplayUnknownDevice(t *testing.T) {
	f := newFixture(t, false)
	resp := f.display(t, map[string]string{"ID": unknown})
	if resp.RefreshRate != 3600 || resp.Status != 0 || resp.ResetFirmware {
		t.Errorf("display = %+v", resp)
	}
	rendertest.Golden(t, "not-configured", f.download(t, resp))
}

func TestDisplayStartingUp(t *testing.T) {
	f := newFixture(t, false) // scheduler never runs
	resp := f.display(t, map[string]string{"ID": mac})
	if resp.RefreshRate != 60 {
		t.Errorf("refresh_rate = %d, want the 60s floor", resp.RefreshRate)
	}
	rendertest.Golden(t, "starting-up", f.download(t, resp))
}

func TestDisplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true)
		defer f.stop()
		time.Sleep(15 * time.Minute) // 00:15; next refresh at 01:00
		st, _ := f.sched.State(f.cfg.Devices[mac].Key)

		resp := f.display(t, map[string]string{"ID": mac, "Battery-Voltage": "4.1"})
		if resp.Filename != st.Image.Filename {
			t.Errorf("filename = %s, want %s", resp.Filename, st.Image.Filename)
		}
		if want := 45*60 + 30; resp.RefreshRate != want {
			t.Errorf("refresh_rate = %d, want %d (to 01:00 plus slack)", resp.RefreshRate, want)
		}
		f.download(t, resp)

		// Low battery: same content with a marker, under a new filename.
		low := f.display(t, map[string]string{"ID": mac, "Battery-Voltage": "3.2"})
		if low.Filename == resp.Filename {
			t.Error("low battery didn't change the filename")
		}
		rendertest.Golden(t, "low-battery", f.download(t, low))
		if again := f.display(t, map[string]string{"ID": mac, "Battery-Voltage": "3.2"}); again.Filename != low.Filename {
			t.Error("marked image not cached: filename changed")
		}

		// Upstream fails: the device is told to come back at the retry.
		f.page.setFail(true)
		time.Sleep(45 * time.Minute) // 01:00 refresh fails; retry at 01:00:10
		synctest.Wait()
		resp = f.display(t, map[string]string{"ID": mac, "Battery-Voltage": "4.1"})
		if want := 60; resp.RefreshRate != want {
			t.Errorf("after failure refresh_rate = %d, want %d (retry in 10s, raised to the floor)", resp.RefreshRate, want)
		}

		// After two missed refreshes, the stale marker shows.
		time.Sleep(time.Hour + 11*time.Minute)
		synctest.Wait()
		stale := f.display(t, map[string]string{"ID": mac})
		rendertest.Golden(t, "stale", f.download(t, stale))
	})
}

func TestDeviceLogAndStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, true)
		defer f.stop()
		f.display(t, map[string]string{"ID": mac, "Battery-Voltage": "3.9", "RSSI": "-61", "FW-Version": "1.6.2"})

		body := `{"logs": [{"message": "download failed", "creation_timestamp": 1}]}`
		req := httptest.NewRequest(http.MethodPost, "/api/log", strings.NewReader(body))
		req.Header.Set("ID", mac)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("log: %d %s", w.Code, w.Body)
		}

		page := f.get(t, "/status", nil).Body.String()
		for _, want := range []string{mac, "test", "Battery: 75%", "-61 dBm", "1.6.2", "download failed", "0 * * * *"} {
			if !strings.Contains(page, want) {
				t.Errorf("status page missing %q", want)
			}
		}
		if w := f.get(t, "/preview/"+mac, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
			t.Errorf("preview: %d", w.Code)
		}
	})
}

func TestStatusLogTimezone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, false)
		// synctest starts at midnight UTC; use a zone no host is likely to be in.
		f.cfg.Location = time.FixedZone("test", 13*3600+7*60)
		slog.New(f.srv.status.LogHandler(slog.DiscardHandler, slog.LevelInfo)).Info("server line")

		req := httptest.NewRequest(http.MethodPost, "/api/log", strings.NewReader(`{"logs": [{"message": "device line"}]}`))
		req.Header.Set("ID", mac)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("log: %d %s", w.Code, w.Body)
		}

		page := f.get(t, "/status", nil).Body.String()
		for _, want := range []string{
			`<td class="muted">Jan 1 13:07:00</td><td>INFO</td><td>server line`,
			`<td class="muted">Jan 1 13:07:00</td><td>device line`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("status page missing %q", want)
			}
		}
	})
}
