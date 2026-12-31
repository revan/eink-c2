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
  shorthands), interpreted in the config's global `timezone`. It may be a
  list of expressions, firing whenever any of them does, so one device can
  refresh often at some hours and rarely at others
  (`["*/3 6-9 * * mon-fri", "0 * * * *"]`).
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
(charge below a configurable threshold, default 20%, with 5 points of
hysteresis) share one corner of the screen. Charge is taken to be linear in
the reported voltage, from 0% at 3.0 V to 100% at 4.2 V. Battery is per
device, so markers are drawn at request time over a copy of the shared image,
and the result is cached by (base image, marker set).

## Configuration

HuJSON (JSON with comments and trailing commas), read once at startup.
Unknown fields are rejected.

```jsonc
{
  "listen": ":8080",
  "base_url": "http://byos.lan:8080",
  "timezone": "America/New_York",
  "low_battery_percent": 20,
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

## MTA arrivals page

Upcoming subway trains at one station, from the MTA's GTFS-Realtime feeds
(`api-endpoint.mta.info/Dataservice/mtagtfsfeeds/nyct%2F<feed>`, no API key).

```jsonc
"params": {
  "title": "Court Sq",
  "stations": ["F09", "G22", "719"],
  "lines": [{"line": "7", "direction": "S"}, {"line": "G", "direction": "S"}],
  "min_minutes": 3,
}
```

- A physical station can have several GTFS station IDs, one per line group
  (Court Sq is F09 for the E and M, G22 for the G, 719 for the 7), so
  `stations` is a list and `title` names the place.
- Each `lines` entry is a row. `line` is a GTFS route ID. A built-in table
  maps lines to feeds (`gtfs`, `gtfs-ace`, `gtfs-bdfm`, `gtfs-g`, `gtfs-jz`,
  `gtfs-l`, `gtfs-nqrw`, `gtfs-si`), so each needed feed is fetched once.
  The E is in the ACE feed but the M, at the same stop, is in BDFM.
  Express variants count as their line (6X, 7X, FX). The shuttles all
  show as "S" but are separate routes, so they are configured as GS, FS
  and H. `direction` is the platform suffix, N or S.
- The feeds are protobuf. The page reads only the fields it needs with
  `protowire`, without generated code: feed timestamp, trip ID and route,
  and each stop's ID and arrival (or departure) time. Canceled trips and
  skipped stops are dropped.
- A row's trains are the trips on its line that call at one of the
  stations in its direction, at least `min_minutes` after the fetch,
  soonest first. A trip ending at the station is left out (it can't be
  boarded: the northbound G at Court Sq). If any feed fails, the page
  fails, rather than showing lines with no trains.
- Station names are embedded from the static GTFS (`stops.tsv`, parent
  stations only, about 8 KB), generated by `go generate` from
  `gtfs_subway.zip`. They validate `stations` at boot and name each
  train's destination: its trip's last stop.
- Times are clock times, not countdowns, so a board that is a few minutes
  old is still right. The header shows when the oldest feed used was
  generated.
- Bullets copy the MTA's: Helvetica-style capitals about 0.6 of the
  diameter, white (black on yellow), on a disc in the line's brand color
  (hex values hard-coded from the MTA's brand color sheet). The color
  becomes its luma, ordered-dithered between the two nearest palette
  grays. The glyphs are pre-rendered by `tools/genbullets` from TeX Gyre
  Heros Bold (a free Helvetica clone) at fixed diameters (20-64 px) into
  `bullets.png` (7.5 KB, 1-bit), so the server embeds no font; the page
  uses the largest size that fits the row. The generator lives in the
  tools module to keep font packages out of the server's dependencies.
- Layout: one row per line and direction, with the line's bullet, the
  row's usual destination, and as many times as fit. With few rows the
  destination sits over large times; with many it is a column beside
  them. The usual destination is the one most of the row's trains go
  to; trains going elsewhere (a short turn, another branch) are not
  marked. Up to 12 rows.
- Tests encode synthetic feeds with `protowire`, plus a real G feed
  fixture for the decoder.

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
internal/pages/mtaarrivals/  (genstops/ regenerates stops.tsv)
tools/genbullets/            pre-renders mta-arrivals bullet glyphs
```

## Testing

- `go test -race ./...`. Scheduler and backoff tests use `testing/synctest`
  for virtual time.
- Golden images with synthetic fixtures (widget responses copying the real
  markup, generated covers), compared by decoded pixels. Run `make golden` (sets `UPDATE_GOLDEN=1`) to
  update them. A mismatch writes the actual image and a diff image to a temp
  directory.
- Every golden image is also checked against the size cap.
- The cron parser, BDF loader, widget parser and GTFS-Realtime decoder have
  fuzz tests.

## Dependencies

`golang.org/x/image` (scaling), `github.com/tailscale/hujson` (config) and
`google.golang.org/protobuf` (only `encoding/protowire`, for GTFS-Realtime).
Lint and vulnerability tools live in `tools/go.mod`, out of the server's
module.

## Docker

The `Dockerfile` builds a static binary and copies it onto
`gcr.io/distroless/static-debian12:nonroot`, which has CA certificates and
runs as UID 65532. There is no shell. `compose.yaml` builds the image on the
host and runs it with a read-only root filesystem, no capabilities and a
128 MB memory limit (it uses about 15 MB). There is no healthcheck:
`restart: unless-stopped` covers crashes.

```sh
cp eink-c2.example.hujson eink-c2.hujson   # gitignored; edit it
docker compose up -d --build                # deploy or update
docker compose restart                      # after editing the config
docker compose logs -f
```

The config is bind-mounted read-only at `/config/eink-c2.hujson`. In a
container:

- `listen` is the address inside the container. Leave it at `":8080"` and
  change the host port in `compose.yaml` (`"9000:8080"`).
- `base_url` is the URL the device uses to reach the host: the host's LAN
  name or IP and the published port, e.g. `http://192.168.1.20:8080`. Not
  `localhost` or the container name. Point the device's custom server URL at
  the same address.
- `timezone` alone sets the schedule zone; the container's `TZ` is ignored.
- The file must be readable by UID 65532 (`chmod 644`).
- A bad config makes the server exit at startup, and the container
  restarts in a loop. `docker compose logs` shows the error.

## Deferred

gokrazy packaging.
