package config_test

import (
	"strings"
	"testing"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/message"
)

var reg = pages.Registry{"message": message.New}

const valid = `{
	// Comments and trailing commas are allowed.
	"base_url": "http://byos.lan:8080/",
	"timezone": "America/New_York",
	"devices": {
		"aa:bb:cc:dd:ee:01": {
			"name": "kitchen",
			"page": "message",
			"schedule": "@daily",
			"params": {"title": "Hi", "text": "there"},
		},
		"AA-BB-CC-DD-EE-02": {
			"page": "message",
			"schedule": "@daily",
			"params": {"text": "there", "title": "Hi"},
		},
		"AA:BB:CC:DD:EE:03": {
			"page": "message",
			"schedule": "0 7 * * *",
			"params": {"title": "Hi", "text": "there"},
		},
		"AA:BB:CC:DD:EE:04": {
			"page": "message",
			"schedule": ["*/3 6-9 * * mon-fri", "0 * * * *"],
			"params": {"title": "Hi", "text": "there"},
		},
	},
}`

func TestParse(t *testing.T) {
	cfg, err := config.Parse([]byte(valid), reg, pages.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != ":8080" || cfg.BaseURL != "http://byos.lan:8080" || cfg.LowBatteryPercent != 20 {
		t.Errorf("defaults: %+v", cfg)
	}
	if cfg.Location.String() != "America/New_York" {
		t.Errorf("location = %v", cfg.Location)
	}
	d1, d2, d3 := cfg.Devices["AA:BB:CC:DD:EE:01"], cfg.Devices["AA:BB:CC:DD:EE:02"], cfg.Devices["AA:BB:CC:DD:EE:03"]
	if d1 == nil || d2 == nil || d3 == nil {
		t.Fatalf("devices = %v", cfg.Devices)
	}
	if d1.Name != "kitchen" || d1.PageName != "message" || d1.Schedule.String() != "@daily" {
		t.Errorf("d1 = %+v", d1)
	}
	if d1.Key != d2.Key {
		t.Errorf("same page, schedule and params (keys reordered) got different keys:\n%s\n%s", d1.Key, d2.Key)
	}
	if d1.Key == d3.Key {
		t.Error("different schedules got the same key")
	}
	d4 := cfg.Devices["AA:BB:CC:DD:EE:04"]
	if d4 == nil || d4.Schedule.String() != "*/3 6-9 * * mon-fri, 0 * * * *" {
		t.Errorf("d4 = %+v", d4)
	}
}

func TestParseErrors(t *testing.T) {
	dev := func(body string) string {
		return `{"devices": {"AA:BB:CC:DD:EE:01": {` + body + `}}}`
	}
	ok := `"page": "message", "schedule": "@daily", "params": {"text": "x"}`
	cases := map[string]string{
		"not json":        `{`,
		"unknown field":   `{"listne": ":80"}`,
		"bad timezone":    `{"timezone": "Mars/Base"}`,
		"bad base_url":    `{"base_url": "byos.lan"}`,
		"bad battery":     `{"low_battery_percent": 101}`,
		"bad MAC":         `{"devices": {"nope": {` + ok + `}}}`,
		"duplicate MAC":   `{"devices": {"aa:bb:cc:dd:ee:01": {` + ok + `}, "AA:BB:CC:DD:EE:01": {` + ok + `}}}`,
		"unknown page":    dev(`"page": "nope", "schedule": "@daily"`),
		"no schedule":     dev(`"page": "message", "params": {"text": "x"}`),
		"bad schedule":    dev(`"page": "message", "schedule": "61 * * * *", "params": {"text": "x"}`),
		"empty schedules": dev(`"page": "message", "schedule": [], "params": {"text": "x"}`),
		"bad in list":     dev(`"page": "message", "schedule": ["@daily", "61 * * * *"], "params": {"text": "x"}`),
		"schedule number": dev(`"page": "message", "schedule": 5, "params": {"text": "x"}`),
		"bad params":      dev(`"page": "message", "schedule": "@daily", "params": {"txt": "x"}`),
		"unknown dev key": dev(ok + `, "pgae": "x"`),
	}
	for name, src := range cases {
		_, err := config.Parse([]byte(src), reg, pages.Env{})
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		t.Logf("%s: %v", name, err)
	}
}

func TestParseReportsEveryDevice(t *testing.T) {
	src := `{"devices": {
		"AA:BB:CC:DD:EE:01": {"page": "nope", "schedule": "@daily"},
		"AA:BB:CC:DD:EE:02": {"page": "message", "schedule": "bad"},
	}}`
	_, err := config.Parse([]byte(src), reg, pages.Env{})
	if err == nil || !strings.Contains(err.Error(), "EE:01") || !strings.Contains(err.Error(), "EE:02") {
		t.Errorf("err = %v; want both devices reported", err)
	}
}
