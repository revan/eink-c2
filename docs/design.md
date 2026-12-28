# eink-c2 design

A small Go server that renders pages to images and serves them to TRMNL OG
devices (800x480, 2-bit grayscale) over the TRMNL BYOS API. Pages are Go code;
there are no user plugins, templates, playlists or authentication. It is meant
to run on a resource-constrained Docker host or on gokrazy.

## BYOS API

| Endpoint | Behavior |
|---|---|
| `GET /api/setup` | Returns `status: 200`, a fixed `api_key`, and the MAC's last 6 hex digits as `friendly_id`. |
| `GET /api/display` | Returns the device's current image. `refresh_rate` is a JSON number. |
| `POST /api/log` | Stores entries in a per-device in-memory ring buffer. |
| `GET /images/<filename>.png` | Serves an encoded image from memory as `image/png`. Images stay downloadable for 2 hours after they were last handed out. |
| `GET /status` | HTML status page: devices, pages, recent device and server logs. |
| `GET /preview/<device>` | The device's current image, for layout work in a browser. |

- `Access-Token` is ignored. The server never sends `reset_firmware: true` or
  offers firmware updates. `special_function` is always `none`.
- `image_url` is built from `base_url` in the config, falling back to the
  request's `Host` header.
- An unknown MAC gets a "not configured" screen showing its MAC, refreshing
  hourly (not `202`, which makes the device poll every few seconds).

### Filenames

The device caches images by `filename` and skips the download if it already
has that name. Names are `<8 hex content hash>-<unix time of first render>`
(19 characters, under the 31-character limit, ending in a 10-digit
timestamp). An identical re-render keeps its name, so the device downloads
nothing.

## Rendering

- Pages draw directly onto an `image.Paletted` with a 4-gray palette. No
  browser, HTML or templates.
- Text uses the Scientifica bitmap font (OFL), embedded as BDF and drawn at
  integer scales (1x = 11px, 2x, 3x) with no anti-aliasing. Glyphs missing
  from the font are drawn as a placeholder box.
- Photos (covers) are scaled with `x/image/draw` and dithered to 4 grays.
- Output is a 2-bit PNG (the standard library chooses the bit depth from the
  palette size). Every encode is checked against the OG's 90,000-byte cap; an
  image over it is re-rendered at 1-bit (48,000 bytes raw) and the fallback
  is logged.

## Pages

```go
// A Factory decodes and validates a device's params; it runs at startup, so a
// bad config fails at boot.
type Factory func(params json.RawMessage) (Page, error)

type Page interface {
    Fetch(ctx context.Context) (any, error)        // external data
    Render(data any, size image.Point) (*image.Paletted, error)
}
```

Factories register by name. Fetch and Render are separate so rendering can be
tested against fixtures and retried without network calls.

## Scheduling and caching

- Each device has a cron `schedule` (5-field, plus `@daily`-style
  shorthands), interpreted in the config's global `timezone`.
- A render key is (page, params). Devices with the same key share one fetch
  and render.
- At each scheduled time the server fetches and renders the key. On startup
  every key is rendered at once. Failures retry with backoff; the clock may not
  be set at early boot on gokrazy, so TLS can fail for a while.
- `refresh_rate` is the seconds until the next refresh attempt for the
  device's key (its next scheduled time, or a sooner retry after a failure)
  plus 30 s of slack, with a floor of 60 s. A device that wakes early gets the
  same filename and a short `refresh_rate`.
- Waits are taken in steps of at most a minute against the wall clock, so a
  clock jump (NTP setting the time at boot, suspend) is noticed promptly.
- All state is in memory. Until the first fetch succeeds a device gets a
  "starting up" screen with a short refresh; after 3 failed attempts with no
  success it gets an error screen showing the error.

### Markers

A stale marker (two scheduled refreshes have passed, plus 10 minutes, since
the last success) and a low-battery marker
(voltage below a configurable threshold, default 3.5 V, with 0.1 V hysteresis)
share one corner of the screen. Battery is per device, so markers are drawn at
request time over a copy of the shared image, and the result is cached by
(base image, marker set).

## Configuration

HuJSON (JSON with comments and trailing commas), read once at startup.
Unknown fields are rejected.

```jsonc
{
  "listen": ":8080",
  "base_url": "http://byos.lan:8080",
  "timezone": "America/New_York",
  "low_battery_volts": 3.5,
  "devices": {
    "AA:BB:CC:DD:EE:FF": {
      "page": "goodreads",
      "schedule": "0 7 * * *",
      "params": { "user_id": "60777804" },
    },
  },
}
```

## Goodreads page

A port of `trmnl-goodreads`. Goodreads retired its shelf RSS feeds, so the
data comes from the "custom widget" endpoint
(`/review/custom_widget/<user id>?shelf=...&num_books=...`). It returns
JavaScript that assigns fixed HTML to `widget_code`: a "<name>'s books"
header, then one block per book with cover, rating stars, title and author.
The page decodes the JS string literal and pulls fields out with regular
expressions keyed on the widget's `gr_custom_*` classes.

- It fetches the currently-reading shelf (1 book, by date added) and the read
  shelf (7 books, by date read).
- If something is being read, that book is featured and the grid shows the six
  most recently read. Otherwise the latest finished book is featured and the
  grid shows the next six.
- Titles are cut at the first `:`.
- The widget has no read dates, so grid covers have no captions.
- Widget cover URLs are 98px wide (`._SX98_`). The page rewrites them to
  `._SX318_`, fetches them from `i.gr-assets.com`, and caches them by URL. A
  "nophoto" placeholder or a failed download is drawn as an outlined box with
  the title.
- Goodreads caches a widget's settings under its `widget_id` for the user: the
  first request for an ID fixes them, and later parameters are ignored. The
  page derives `widget_id` from a hash of the other parameters, so changing
  any of them gets a fresh widget.
- An unknown user or a private profile gets HTTP 200 with "widget is not
  correct" text; the page reports it as an error.
- Tests use synthetic widget responses that copy the real markup, with
  made-up books.

## Layout

```
cmd/eink-c2/                 server
cmd/render/                  dev CLI: render a page to a PNG
internal/config/             config types, loading, validation
internal/byos/               HTTP handlers, markers, status page
internal/schedule/           cron parsing and next-time computation
internal/scheduler/          refresh loop, render cache, backoff
internal/render/             palette, dither, encode, layout helpers
internal/render/font/        BDF loader and text drawing
internal/render/rendertest/  golden image comparison
internal/status/             telemetry, battery hysteresis, log ring buffers
internal/pages/              Page interface, HTTP client
internal/pages/all/          registry of every page
internal/pages/message/      fixed-text page; also draws system screens
internal/pages/goodreads/
```

## Testing

- `go test -race ./...`. Scheduler and backoff tests use `testing/synctest`
  for virtual time.
- Golden images with synthetic fixtures (widget responses copying the real
  markup, generated covers), compared by decoded pixels. Run `make golden` (sets `UPDATE_GOLDEN=1`) to
  update them. A mismatch writes the actual image and a diff image to a temp
  directory.
- Every golden image is also checked against the size cap.
- The cron parser, BDF loader and widget parser have fuzz tests.

## Dependencies

`golang.org/x/image` (scaling) and `github.com/tailscale/hujson` (config).
Lint and vulnerability tools live in `tools/go.mod`, out of the server's
module.

## Deferred

gokrazy and Docker packaging.
