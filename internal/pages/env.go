package pages

import (
	"net/http"
	"time"
)

// userAgent is a desktop Chrome User-Agent, so requests don't identify
// this server or its owner. Sending none isn't an option: Goodreads
// answers 403 to requests without a User-Agent.
const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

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
