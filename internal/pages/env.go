package pages

import (
	"net/http"
	"time"
)

// userAgent identifies the server to the sites pages fetch from.
const userAgent = "eink-c2 (+https://github.com/revan/eink-c2)"

// NewHTTPClient returns the client pages use: a timeout, and a User-Agent
// on every request.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: uaTransport{http.DefaultTransport},
	}
}

type uaTransport struct{ next http.RoundTripper }

func (t uaTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", userAgent)
	}
	return t.next.RoundTrip(r)
}
