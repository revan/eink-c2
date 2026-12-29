// Package all lists every page implementation.
package all

import (
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/goodreads"
	"github.com/revan/eink-c2/internal/pages/message"
	"github.com/revan/eink-c2/internal/pages/mtaarrivals"
)

// Registry returns every page, by the name the config uses.
func Registry() pages.Registry {
	return pages.Registry{
		"goodreads":    goodreads.New,
		"message":      message.New,
		"mta-arrivals": mtaarrivals.New,
	}
}
