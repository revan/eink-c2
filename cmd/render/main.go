// Command render fetches and renders one page to a PNG file, for working on
// layouts without a device.
//
//	go run ./cmd/render -page message -params '{"text": "hi"}' -o out.png
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"
	_ "time/tzdata"

	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/all"
	"github.com/revan/eink-c2/internal/render"
)

func main() {
	page := flag.String("page", "", "page name")
	params := flag.String("params", "{}", "page params, as JSON")
	tz := flag.String("timezone", "UTC", "time zone for dates")
	out := flag.String("o", "out.png", "output file")
	flag.Parse()
	if err := run(*page, *params, *tz, *out); err != nil {
		fmt.Fprintln(os.Stderr, "render:", err)
		os.Exit(1)
	}
}

func run(name, params, tz, out string) error {
	reg := all.Registry()
	factory, ok := reg[name]
	if !ok {
		return fmt.Errorf("unknown page %q", name)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return err
	}
	p, err := factory(json.RawMessage(params), pages.Env{HTTP: pages.NewHTTPClient(), Location: loc})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := p.Fetch(ctx)
	if err != nil {
		return err
	}
	img, err := p.Render(data, render.OG)
	if err != nil {
		return err
	}
	enc, err := render.Encode(img)
	if err != nil {
		return err
	}
	if enc.OneBit {
		fmt.Fprintln(os.Stderr, "render: over the size limit at 2 bits; wrote 1-bit")
	}
	fmt.Printf("%s: %d bytes\n", out, len(enc.PNG))
	return os.WriteFile(out, enc.PNG, 0o600)
}
