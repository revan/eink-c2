package message_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/message"
	"github.com/revan/eink-c2/internal/render"
	"github.com/revan/eink-c2/internal/render/rendertest"
)

func TestMessage(t *testing.T) {
	p, err := message.New(json.RawMessage(`{
		"title": "Hello from eink-c2",
		"text": "This device is set up. Edit the config to choose a page.\nAccents work: Łódź, café, naïve."
	}`), pages.Env{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := p.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	img, err := p.Render(data, render.OG)
	if err != nil {
		t.Fatal(err)
	}
	rendertest.Golden(t, "message", img)
}

func TestMessageParams(t *testing.T) {
	for _, raw := range []string{``, `{}`, `{"text": 1}`, `{"txt": "typo"}`} {
		if _, err := message.New(json.RawMessage(raw), pages.Env{}); err == nil {
			t.Errorf("New(%q): no error", raw)
		}
	}
}
