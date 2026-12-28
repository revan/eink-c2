package pages

import (
	"net/http"
	"time"
)

// NewHTTPClient returns the client pages use, with a timeout.
//
// Requests carry Go's default User-Agent (Go-http-client/1.1). Don't strip
// it: Goodreads answers 403 to requests with no User-Agent.
func NewHTTPClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second}
}
