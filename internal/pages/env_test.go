package pages

import (
	"net/http"
	"strings"
	"testing"
)

type recordUA struct{ got string }

func (r *recordUA) RoundTrip(req *http.Request) (*http.Response, error) {
	r.got = req.Header.Get("User-Agent")
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: req}, nil
}

func TestUserAgent(t *testing.T) {
	rec := &recordUA{}
	c := &http.Client{Transport: uaTransport{rec}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !strings.Contains(rec.got, "Chrome/") || strings.Contains(rec.got, "eink-c2") {
		t.Errorf("User-Agent = %q", rec.got)
	}
}
