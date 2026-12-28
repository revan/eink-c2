// Package pages defines what a page is and holds the registry of page
// implementations.
package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"net/http"
	"time"
)

// A Page produces one screen. Fetch and Render are separate so rendering
// can be tested against fixtures and retried without network calls.
type Page interface {
	// Fetch gets the page's data from external sources.
	Fetch(ctx context.Context) (any, error)
	// Render draws data, as returned by Fetch, at the given size using the
	// render.Gray4 palette.
	Render(data any, size image.Point) (*image.Paletted, error)
}

// Env is what the server gives every page.
type Env struct {
	// HTTP is the client for outbound requests. It has a timeout set.
	HTTP *http.Client
	// Location is the configured time zone, for formatting dates.
	Location *time.Location
}

// A Factory builds a page from a device's params. It runs at startup and
// should reject bad params, so a bad config fails at boot.
type Factory func(params json.RawMessage, env Env) (Page, error)

// Registry maps page names, as used in the config, to factories.
type Registry map[string]Factory

// DecodeParams decodes params into v, rejecting unknown fields. Empty
// params decode as {}.
func DecodeParams(params json.RawMessage, v any) error {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
