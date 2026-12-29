# eink-c2

An opinionated lightweight Go server for a self-hosted BYOD/BYOS [TRMNL](https://usetrmnl.com) setup.

I glued the [TRMNL 7.5" OG DIY Kit](https://www.seeedstudio.com/TRMNL-7-5-Inch-OG-DIY-Kit-p-6481.html) into a [4"x6" IKEA RÖDALM frame](https://www.ikea.com/us/en/p/roedalm-frame-black-00548863/) but found the BYOS options bloated. While most implementations render liquid templates to HTML and screenshot with Chromium before converting with ImageMagick, eink-c2 builds the bitmaps directly in code. While most implementations use an external database, eink-c2 persists no state.

The resulting image is under 20MB and takes under 20MB of memory.

## Features
- Supports multiple timezone-aware crontabs (ex: every 5 minutes on weekday mornings, else hourly)
- The dashboards I happen to use:
    - Goodreads<br><img src="docs/goodreads.png" alt="Goodreads page showing the current book and six recent covers" width="400">
    - NYC subway arrival times<br><img src="docs/mta-arrivals.png" alt="Subway arrival times at Court Sq" width="400">

## Non-goals
- Resolutions other than the OG 800x480
- Users and authentication (only deploy this on private networks!)
- Settings UI
- Plugins
- OTA Firmware updates
- Playlists and mashups

## Setup
```sh
git clone https://github.com/revan/eink-c2.git
cd eink-c2
cp eink-c2.example.hujson eink-c2.hujson
chmod 644 eink-c2.hujson
docker compose up -d --build
```
View `/status` for logs and render previews.

Reset the display device, connect to its broadcast WiFi and enter the WiFi details.
Under advanced settings, set the custom server to the address of eink-c2.

Once connected, the device will display its MAC on screen.
Update `eink-c2.hujson` to map this MAC to a page and schedule, then `docker compose restart` to pick up the change.  
