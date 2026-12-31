// Package config loads the server's HuJSON config file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tailscale/hujson"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/schedule"
)

// File is the config file's shape.
type File struct {
	// Listen is the address to serve on. Default ":8080".
	Listen string `json:"listen"`
	// BaseURL is the server's URL as devices reach it, used to build
	// image_url. If empty, it is taken from each request's Host header.
	BaseURL string `json:"base_url"`
	// Timezone is an IANA zone name for schedules and dates. Default UTC.
	Timezone string `json:"timezone"`
	// LowBatteryPercent is the battery percentage below which a device's
	// screen shows a low-battery marker. Default 20.
	LowBatteryPercent int `json:"low_battery_percent"`
	// Devices maps MAC addresses to what they show.
	Devices map[string]DeviceFile `json:"devices"`
}

// DeviceFile is one device's entry in the config file.
type DeviceFile struct {
	// Name is a label for the status page.
	Name string `json:"name"`
	Page string `json:"page"`
	// Schedule is a cron expression, or a list of them; the device
	// refreshes whenever any of them fires.
	Schedule Crons           `json:"schedule"`
	Params   json.RawMessage `json:"params"`
}

// Crons is a list of cron expressions. In JSON it is a string or an array
// of strings.
type Crons []string

// UnmarshalJSON accepts a string or an array of strings.
func (c *Crons) UnmarshalJSON(b []byte) error {
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*c = Crons{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err != nil {
		return errors.New("schedule: want a cron expression or a list of them")
	}
	*c = many
	return nil
}

// Config is a loaded, validated config.
type Config struct {
	Listen            string
	BaseURL           string // no trailing slash
	Location          *time.Location
	LowBatteryPercent int
	// Devices is keyed by MAC address in canonical form (see CanonicalMAC).
	Devices map[string]*Device
}

// Device is a configured device.
type Device struct {
	MAC      string
	Name     string
	PageName string
	Page     pages.Page
	Schedule *schedule.Schedule
	// Key identifies what the device shows: devices with equal keys share
	// one fetch and render.
	Key string
}

// Load reads and validates the config at path. env is passed to page
// factories, with Location filled in from the config.
func Load(path string, reg pages.Registry, env pages.Env) (*Config, error) {
	b, err := os.ReadFile(path) //nolint:gosec // path is the operator-supplied config flag
	if err != nil {
		return nil, err
	}
	cfg, err := Parse(b, reg, env)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse validates a config from HuJSON source.
func Parse(src []byte, reg pages.Registry, env pages.Env) (*Config, error) {
	std, err := hujson.Standardize(src)
	if err != nil {
		return nil, err
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(std))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, err
	}

	cfg := &Config{
		Listen:            f.Listen,
		BaseURL:           strings.TrimSuffix(f.BaseURL, "/"),
		LowBatteryPercent: f.LowBatteryPercent,
		Devices:           map[string]*Device{},
	}
	if cfg.Listen == "" {
		cfg.Listen = ":8080"
	}
	if cfg.LowBatteryPercent == 0 {
		cfg.LowBatteryPercent = 20
	}
	if cfg.LowBatteryPercent < 0 || cfg.LowBatteryPercent > 100 {
		return nil, fmt.Errorf("low_battery_percent %d: want 1 to 100", f.LowBatteryPercent)
	}
	if cfg.BaseURL != "" {
		u, err := url.Parse(cfg.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("base_url %q: want an http or https URL", f.BaseURL)
		}
	}
	tz := f.Timezone
	if tz == "" {
		tz = "UTC"
	}
	if cfg.Location, err = time.LoadLocation(tz); err != nil {
		return nil, fmt.Errorf("timezone: %w", err)
	}
	env.Location = cfg.Location

	var errs []error
	for _, rawMAC := range slices.Sorted(maps.Keys(f.Devices)) {
		d, err := device(rawMAC, f.Devices[rawMAC], reg, env)
		if err != nil {
			errs = append(errs, fmt.Errorf("device %s: %w", rawMAC, err))
			continue
		}
		if _, dup := cfg.Devices[d.MAC]; dup {
			errs = append(errs, fmt.Errorf("device %s: listed twice", rawMAC))
			continue
		}
		cfg.Devices[d.MAC] = d
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return cfg, nil
}

func device(rawMAC string, df DeviceFile, reg pages.Registry, env pages.Env) (*Device, error) {
	mac, err := CanonicalMAC(rawMAC)
	if err != nil {
		return nil, err
	}
	factory, ok := reg[df.Page]
	if !ok {
		return nil, fmt.Errorf("unknown page %q (have %s)", df.Page, strings.Join(slices.Sorted(maps.Keys(reg)), ", "))
	}
	if len(df.Schedule) == 0 || slices.Contains(df.Schedule, "") {
		return nil, errors.New("schedule is required")
	}
	sched, err := schedule.Parse(df.Schedule...)
	if err != nil {
		return nil, err
	}
	pg, err := factory(df.Params, env)
	if err != nil {
		return nil, fmt.Errorf("page %s: %w", df.Page, err)
	}
	// Canonical params JSON (sorted keys, no whitespace) so equivalent
	// params share a key.
	var params any
	if len(df.Params) > 0 {
		if err := json.Unmarshal(df.Params, &params); err != nil {
			return nil, err
		}
	}
	canon, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return &Device{
		MAC:      mac,
		Name:     df.Name,
		PageName: df.Page,
		Page:     pg,
		Schedule: sched,
		Key:      df.Page + " " + sched.String() + " " + string(canon),
	}, nil
}

// CanonicalMAC returns a MAC address as upper-case colon-separated hex,
// the form TRMNL firmware sends in its ID header.
func CanonicalMAC(s string) (string, error) {
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return "", fmt.Errorf("bad MAC address %q", s)
	}
	return strings.ToUpper(hw.String()), nil
}
