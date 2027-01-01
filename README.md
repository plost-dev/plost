**English** · [简体中文](README.zh-CN.md)

<p align="center">
  <a href="https://plo.st"><img src="docs/assets/plost-logo.svg" width="240" alt="Plost"></a>
</p>

<p align="center"><b>Self-hosted website analytics in one Go binary.</b></p>

<p align="center">
  <a href="https://go.dev/"><img alt="Go 1.27" src="https://img.shields.io/badge/Go-1.27-18181b?style=flat-square&logo=go&logoColor=white&labelColor=27272a"></a>
  <a href="https://github.com/gentpan/OpenDB"><img alt="OpenDB" src="https://img.shields.io/badge/OpenDB-Embedded-18181b?style=flat-square&labelColor=27272a"></a>
  <a href="LICENSE"><img alt="MIT License" src="https://img.shields.io/badge/License-MIT-18181b?style=flat-square&labelColor=27272a"></a>
</p>

<p align="center">
  <a href="https://plo.st">Website</a> ·
  <a href="https://github.com/plost-dev/plost">Source</a> ·
  <a href="docs/guide.md">Operations guide (中文)</a>
</p>

Plost counts who visited, where they came from, and which pages they opened. It is one Go program with the dashboard and tracker embedded. A new installation stores its data in [OpenDB](https://github.com/gentpan/OpenDB), an embedded database that Plost loads from one native library file kept beside the program. SQLite (built in, nothing else to install) and PostgreSQL are supported as well. None of them needs Node.js, Bun, or a Go runtime on the server. One administrator owns the instance and can track many sites. Public signup does not exist; the first launch creates the only account.

The numbers follow the same visitor and visit rules as Umami, so the two can be compared. Raw IP addresses are not stored.

<p align="center">
  <img src="docs/screenshots/sites.png" alt="Sites overview: visitors, visits, pageviews, and who is online" width="880">
</p>

<p align="center">
  <img src="docs/screenshots/site.png" alt="A site report with the traffic trend and visitor map" width="880">
</p>

## Features

- **Traffic.** Visitors, visits, pageviews, pageviews per visit, bounce rate, visit duration, and who is online in the last five minutes.
- **Trend.** Visitors and pageviews on one chart (line or bar). Visits can be turned on from the legend. The choice stays in the browser.
- **Breakdowns.** Referrer sites, campaign tags, pages, countries, regions, cities, browsers, operating systems, devices, languages, and screen sizes. One filter per dimension, and they stack.
- **Live overview.** A home page for every site: the last 24 hours, a rolling update time, and a map of people online in the last five minutes.
- **Events.** Outbound clicks and file downloads are recorded by the tracker. `plost.track()` records anything else you name.
- **Site checks.** Optional HTTP checks, a 90-day uptime strip, and certificate plus domain expiry (RDAP, CNNIC WHOIS for `.cn`, then [who.ga](https://who.ga)).
- **Notifications.** Daily email summaries via SMTP or Resend, and Telegram alerts for sustained downtime and recovery. Site checks support required response content as well as HTTP status. Configure under Settings → Notifications.
- **Sharing.** A public dashboard switch, and one revocable read-only link per site. Read-only API keys for the same numbers.
- **Sign-in.** Password, authenticator two-factor with recovery codes, and passkeys.
- **Backups.** Encrypted `.plostbk` files (scrypt and AES-256-GCM), on demand or on a schedule, with optional Cloudflare R2 or S3. Restore checks the file and keeps a snapshot of the current database first.
- **Interface.** Twelve languages, light and dark, four accent colors, and a layout that works on a phone. The language button is in the footer; a signed-out browser remembers the choice, and a signed-in account stores it.

The default dashboard stays lean; revenue, goals and funnels, retention and journeys, anomalies and annotations, auto-events, Web Vitals, AI insights, AI crawler and GEO, SEO, notifications, third-party maps, data import, cloud backup, and MCP ship as optional bundled plugins (off by default under Settings → Plugins). Plost does not include multi-user accounts or teams.

## Quick start

You need Go 1.27 or newer for Plost and a stable Rust toolchain for the OpenDB library. The repository already contains the built web assets.

```sh
# 1. The OpenDB native library
git clone https://github.com/gentpan/OpenDB.git
(cd OpenDB && cargo build --release -p opendb-ffi)

# 2. Plost, with the library beside it (.so on Linux, .dylib on macOS)
git clone https://github.com/plost-dev/plost.git
cd plost
go build -trimpath -ldflags='-s -w' -o plost ./cmd/plost
cp ../OpenDB/target/release/libopendb_ffi.* .

# 3. First local installation
./plost -install -listen 127.0.0.1:3101 -data ./data -env-file ./plost.env
```

The local wizard recommends **OpenDB for up to 10,000 daily pageviews** across all sites and **PostgreSQL above 10,000**. Leave the estimate blank to start with OpenDB, or select any engine manually. Later, start with `./plost -data ./data -env-file ./plost.env` without `-install`.

For OpenDB upgrades, install the Plost executable and its matching native library together. Plost checks for `odb_read_snapshot_with_budget` before opening the SQL database. Older libraries without this function cannot enforce the read snapshot memory budget and startup will stop.

Without Rust, `./plost -database sqlite -listen 127.0.0.1:3101 -data ./data` runs on the built-in SQLite and needs nothing but the Go build.

Open <http://127.0.0.1:3101/install>, choose storage, create the administrator, and add a site. The password is at least 8 characters, with no character-class rules, and at most 72 bytes (the bcrypt limit). After that account exists, `/setup` is gone for good.

There are no published release binaries in this repository. [Building from source](#building-from-source) is how you get the program, including the Linux and macOS binaries from `./build.sh`.

## Installation

### Choose a database

| Engine | Select it with | Needs | Data |
| --- | --- | --- | --- |
| **OpenDB** (default for a new installation) | nothing, or `-database opendb` | The native library `libopendb_ffi.so` (`.dylib` on macOS), built from [gentpan/OpenDB](https://github.com/gentpan/OpenDB) | `plost.odb` in the data directory |
| **SQLite** | `-database sqlite` | Nothing. The driver is compiled in | `plost.db` in the data directory |
| **PostgreSQL** | `PLOST_DATABASE_DRIVER=postgres` and `PLOST_DATABASE_URL` | A dedicated database you run | In that database |

With no engine named, Plost looks at the data directory. A directory that already holds an installation keeps its engine, so an existing SQLite installation starts with the same command as before and is never switched or migrated on its own. An empty directory becomes an OpenDB installation.

Plost finds the OpenDB library beside the `plost` program or in the working directory. Anywhere else, pass `-opendb-library /absolute/path/libopendb_ffi.so` or set `PLOST_OPENDB_LIBRARY`. If the library is missing, Plost stops with a message that says so; it does not fall back to another engine. Build the library from OpenDB's `main` branch and update it together with Plost: an older library can refuse a database file written by a newer one.

Use `-install` only on a trusted local machine, with a fresh data directory and a new configuration file. It accepts loopback connections only. For PostgreSQL, provide a dedicated empty database. For a server or advanced connection options, use `./plost -configure -env-file ./plost.env -data ./data` in the terminal. Both wizards save your choice to the private configuration file. Keep the same `-env-file` and `-data` on restart.

Changing the engine does not move data. Use a separate data directory and import a backup, or convert a SQLite installation with `plost-migrate-opendb`. See the [database guide](docs/guide.md#选择数据库) and [OpenDB setup and migration](docs/opendb.md) (both in Chinese).

### A reverse proxy

Keep Plost on localhost and terminate TLS in front of it. Set `-origin` to the public URL so the session cookie is `Secure` and the host is checked.

```sh
./plost \
  -listen 127.0.0.1:3101 \
  -data /var/lib/plost \
  -origin https://stats.example.com \
  -env-file /etc/plost/plost.env
```

[`deploy/plost.service`](deploy/plost.service) is a systemd unit (user `plost`, state directory `/var/lib/plost`, env file `/etc/plost/plost.env`). [`deploy/Caddyfile`](deploy/Caddyfile) is a matching Caddy site. nginx or any other proxy works the same way: forward the site, and forward `/api/send`, `/api/event`, and `/e` unchanged so the tracker can post.

Plost does not publish prebuilt Docker images; official support is the binary plus a reverse proxy. The binary is static (`CGO_ENABLED=0`), and reference [deploy/Dockerfile](deploy/Dockerfile) and [deploy/docker-compose.yml](deploy/docker-compose.yml) files are included for building your own SQLite container (an OpenDB installation also needs the native library in the image).

### Visitor IP and proxies

With no extra flags, Plost picks a visitor address the way Umami does: a single CDN header (`CF-Connecting-IP`, `True-Client-IP`, `Ali-CDN-Real-IP`, `EO-Connecting-IP`, `Fastly-Client-IP`), then the first public address in `X-Forwarded-For`, then `Forwarded`, then `X-Real-IP`, then the TCP peer. Country prefers `CF-IPCountry` or `CloudFront-Viewer-Country`.

Those headers affect only that visitor's own deduplication and country. Login and restore rate limits always use the real peer, so a forged header cannot bypass them.

`-trusted-proxies` switches to a strict reading: only listed proxies may supply the address, and `X-Forwarded-For` is walked from the right, skipping trusted hops. Values are `loopback`, `private` (LAN and Docker), `cloudflare`, a CIDR or address, or `@file` (one entry per line, `#` comments). `0.0.0.0/0` is rejected. `-client-ip-header` names a single-address CDN header, and it applies only together with `-trusted-proxies`. `-trust-proxy` is the old name for `-trusted-proxies loopback`.

## Configuration

### Flags

| Flag | Default | |
| --- | --- | --- |
| `-install` | `false` | Choose storage in a local browser, then create the administrator |
| `-configure` | `false` | Choose a database, save configuration, and exit |
| `-database` | empty | `opendb`, `sqlite`, or `postgres`. Empty: an existing data directory keeps its engine, a new one uses `opendb` |
| `-opendb-library` | empty | Path of the OpenDB native library. Empty: the one beside the program |
| `-listen` | `127.0.0.1:3101` | HTTP listen address |
| `-data` | `./data` | Private data directory |
| `-origin` | empty | Public origin, for example `https://stats.example.com`. Sets `Secure` cookies and rejects other hosts |
| `-trusted-proxies` | empty | Proxies whose forwarding headers count. See above |
| `-trust-proxy` | `false` | Same as `-trusted-proxies loopback` |
| `-client-ip-header` | empty | Header a trusted proxy sets to the visitor address alone |
| `-geoip-db` | empty | MaxMind-format database you update yourself. Turns off the built-in download |
| `-env-file` | `$PLOST_ENV_FILE` | Env file the settings pages write. Needs to be writable by the process |
| `-allow-outbound` | empty | Extra CIDRs that site checks and cloud backups may dial, for a local proxy's fake-IP range such as `198.18.0.0/15`. Not a switch in the UI, and not `0.0.0.0/0` |
| `-memory` | `64` | Soft memory limit for the Go runtime, in MiB. Not a hard cap on the process |
| `-version` | | Print the version and exit |

### Environment

Secrets are read from the environment or env file, not stored in the application database. With `-env-file` set, the settings pages write the matching line and apply it without a restart. Leave a field blank to keep the current value.

| Variable | |
| --- | --- |
| `PLOST_DATABASE_DRIVER` | `opendb`, `sqlite`, or `postgres`. Unset: an existing data directory keeps its engine, a new one uses `opendb` |
| `PLOST_DATABASE_URL` | Dedicated PostgreSQL database URL |
| `PLOST_OPENDB_LIBRARY` | Absolute path of the OpenDB native library, when it is not beside the program |
| `PLOST_ENV_FILE` | Path of the env file when `-env-file` is not passed |
| `PLOST_MAPBOX_TOKEN` | Public Mapbox token (`pk.`). A secret `sk.` token is rejected |
| `PLOST_GOOGLE_MAPS_KEY` | Google Maps JavaScript API key (`AIza`) |
| `PLOST_BACKUP_ACCESS_KEY` | R2 or S3 access key |
| `PLOST_BACKUP_SECRET_KEY` | R2 or S3 secret key |
| `PLOST_BACKUP_PASSWORD` | Password for scheduled backups, 12 to 256 bytes. No quotes, backslashes, `$`, newlines, or surrounding spaces, because systemd rewrites those |
| `UMAMI_DATABASE_URL` | Read by `plost-import-umami` only. Not a flag |

A bad value for a map key or the backup password stops the process at startup and names the variable.

### Data directory

| Path | |
| --- | --- |
| `plost.odb` | OpenDB database, the default for a new installation. `.plost-opendb` marks the directory. Do not remove its WAL while the app is running |
| `plost.db` | SQLite database, when that engine is used. `plost.db-wal` and `plost.db-shm` may appear beside it |
| `plost.lock` | Held while the process is running |
| `backups/` | Manual exports, scheduled copies, and the snapshot taken before a restore |
| `geoip/GeoLite2.mmdb` | City database, when Plost downloads it |

Do not commit or publish this directory. It holds accounts, sessions, and analytics.

## Optional plugins

Open **Settings → Plugins** to install and enable bundled features. A fresh installation and an upgrade without a plugin selection both start with no plugins installed. Check prior integrations after upgrading, especially scheduled cloud uploads, notifications and revenue ingestion. Local backups and traffic analytics remain available. Pausing or uninstalling a plugin keeps its settings and historical data. Site monitoring is a separate opt-in under site settings.

See the [plugin development guide](docs/plugin-development.md) for a working server-side integration and a walkthrough for contributing a bundled plugin.

## Add the tracker

In the site's `<head>`, once:

```html
<script defer data-domain="example.com" src="https://stats.example.com/script.js"></script>
```

The site's installation page prints the real snippet. `/js/script.js` and `/tracker.js` serve the same file. `window.plost` and `window.litestats` are the same object, and the anonymous id is stored on the measured site as `litestats:visitor-id`.

```html
<script>
  window.addEventListener("DOMContentLoaded", () => {
    // Send this when the visitor actually completes a signup.
    plost.track("Signup", { plan: "pro" });
  });
</script>
```

`data-outbound="false"` and `data-file-downloads="false"` turn those automatic events off. `data-api` sends the older body to a different URL.

The first pageview waits until `document.readyState` is `complete`. A browser with `navigator.webdriver` sends nothing. The server drops empty user agents and known bots, previewers, monitors, and script clients. A normal hit is a JSON `POST` to `/api/send` (`{"type":"event","payload":{...}}`), which is also what an Umami tracker posts, so those scripts can point here. If `fetch` is blocked in the browser, the same event is retried at `/e` (a 1×1 image, then Beacon). The server keeps the event id for 15 minutes and does not store the duplicate.

The tracker does not set cookies. The dashboard login does.

## How a visitor is counted

- **Visitor.** HMAC of site, IP, user agent, and UTC month. A new IP is a new visitor. The next month is a new visitor. The raw IP is not kept. If the real address is not known, the browser id is used instead, so a reverse proxy cannot collapse everyone into one person.
- **Visit.** The same visitor, continued until 30 minutes pass with no event.
- **Pageview.** Every load, including a refresh.
- **Bounce.** A visit with a single pageview.
- **Duration.** Time from the first pageview of a visit to the last. There is no heartbeat, so time on the final page is not measured.
- **Online.** Distinct visitors with an event in the last five minutes.

## HTTP API

Create a key under **Settings → API**. It looks like `plst_` plus 48 hex characters, is stored only as a hash, and is shown in full once. Each key is scoped to one site. Enabling revenue or crawler ingestion also lets site keys submit those records.

```sh
curl --fail-with-body 'https://stats.example.com/api/v1/stats?period=summary' \
  -H "Authorization: Bearer $PLOST_TOKEN"
```

`period` is `summary` (default), `live`, `today`, or `yesterday`. Optional `domain` must be the key's site. Each credential is limited to 60 reads a minute. A share-link token is still accepted as the bearer, for keys created before API keys existed. The response keeps `apiVersion`, `site`, `period`, `generatedAt`, `onlineWindowSeconds`, and `data`.

`GET /api/v1/openapi.json` describes all read-only v1 routes: `/api/v1/stats`, `/api/v1/metrics` (exact Unix window), `/api/v1/pages`, `/api/v1/top` (15 dimensions including `channels`, `ai_sources`, `utm_*`, plus dashboard filters), `/api/v1/badge.svg`, and `/api/v1/mcp` (JSON-RPC 2.0 MCP tools). The longer guide is on the website: <https://plo.st/self-hosted-docs.html#api>. Signed in, `/docs/api` opens **Settings → API**; signed out, it sends you to that page.

Share links and the public dashboard are read-only reports (including trend annotations and configured goals/funnels). They cannot open the activity log, the account, backups, or site checks.

Signed-in administrators can export aggregated reports (`GET /api/export/{domain}`), export raw events (`GET /api/sites/{domain}/events.csv`), import historical Plost/Plausible CSVs (`POST /api/import/csv`), manage site goals/funnels and trend annotations, inspect system status (`GET /api/system/status`), configure data retention (`PUT /api/retention`), and receive daily digests plus uptime, SSL/domain expiry, zero-traffic, and traffic-spike alerts over SMTP/Resend, Telegram, or Webhooks (Discord, Feishu, DingTalk, Bark, or custom JSON). See [deploy/Dockerfile](deploy/Dockerfile) and [deploy/docker-compose.yml](deploy/docker-compose.yml) for container deployment.

## Backups

**Settings → Backup and restore** downloads a `.plostbk` file. The password is separate from the account password, at least 12 bytes, and is not stored next to the file. Recovery needs the account password, the backup password, and the confirmation text `RESTORE`. Plost keeps a pre-restore snapshot, then restores the database. All storage engines use a local portable SQLite snapshot under `backups/before-restore-*.db`. Sessions are dropped; sign in with the account that was inside the backup.

Scheduled backups use the same file format, live in `backups/scheduled/`, and can be uploaded to R2 or S3 over HTTPS on a public address. Plost does not delete old objects in the bucket.

OpenDB, SQLite and PostgreSQL share the Go edition’s `.plostbk` format. Web downloads and local backup/restore stream data without a fixed 1 GiB limit, checking available disk space. Cloud uploads currently use a single S3 PUT with a separate 5 GB boundary.

A `.lsb` file from the older PostgreSQL and ClickHouse edition cannot be restored directly into the Go edition. The formats are not compatible.

## GeoIP

With no `-geoip-db`, Plost downloads GeoLite2-City from <https://ipdata.plost.io/>, checks the published SHA-256, and replaces `geoip/GeoLite2.mmdb` by rename. It looks for a new build once a day. **Settings → IP database** shows the version and an Update button.

Mainland China province and city names come from [cnip.io](https://cnip.io) (ip2region). That query sends the visitor IP to cnip.io; the same address is asked at most once a day. The settings page says so. A database download does not include visitor addresses. Events already stored are never looked up again, because the raw IP was never saved.

`-geoip-db /path/GeoLite2-City.mmdb` uses your file and never downloads. Replace it by writing a new file and renaming it over the old one.

## Import from Umami

The simplest way is **Settings → Data import** in the admin: enter Umami's PostgreSQL URL, pick the websites and the Plost site each goes into, and start. Plost keeps running and keeps collecting while the import writes in short batches. A site that already has events collected by Plost only receives Umami events from before its first live event, so nothing is counted twice. Each day is then compared with Umami; if anything disagrees, the events this run wrote are removed again. Repeating an import skips events already there, and the same page deletes a site's imported events without touching what Plost collected.

The command-line program below is for when entering the database URL in a web page is not convenient.

`plost-import-umami` is a separate offline program. The server also includes the driver for optional PostgreSQL storage. It only reads Umami and applies imports only while the target Plost instance is stopped. SQLite, PostgreSQL and OpenDB targets are supported; pass `-env-file` to select the target database configuration. `import` is a dry run until `-apply`. After writing, it compares each day and rolls the whole import back if the counts disagree.

```sh
export UMAMI_DATABASE_URL='postgres://umami@db.example.com/umami?sslmode=require'
./plost-import-umami list
./plost-import-umami import -data /var/lib/plost -site <umami-id>=example.com -create-sites -timezone Asia/Shanghai
# stop Plost, then:
./plost-import-umami import -data /var/lib/plost -site <umami-id>=example.com -apply
```

`./plost-import-umami` with no arguments prints the flags in English and Chinese. Progress lines are Chinese. The connection string is an environment variable only. Details, including what is not imported, are in [docs/guide.md](docs/guide.md).

## Building from source

The UI is React, Vite, and Tailwind, and it is compiled into the binary. You need Bun only when the interface changes. Go alone is enough to compile a checkout, because `internal/plost/web` is already built.

```sh
cd frontend
bun install --frozen-lockfile
bun run build
bun run typecheck
bun run check:locales
cd ..
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o plost ./cmd/plost
```

- **Install / upgrade script.** `sh deploy/install.sh` fetches the matching release binary and `libopendb_ffi` library for Linux (`amd64`/`arm64`) or macOS (`arm64`), verifies `SHA256SUMS.txt`, and replaces files atomically.
- **Offline account recovery.** Stop Plost first, then run `./plost -reset-password -data /var/lib/plost -env-file /etc/plost/plost.env` or `./plost -disable-2fa -data /var/lib/plost -env-file /etc/plost/plost.env`. Works across OpenDB, SQLite, and PostgreSQL, clears active sessions, and records a CLI audit entry without raw IPs.
- **Scoped API keys.** Keys can be scoped to `read` (statistics, badge, metrics, MCP), `ingest` (revenue & AI bot hits), or `all` (default for backward compatibility).

`./build.sh` cross-compiles `plost` and `plost-import-umami` for `darwin/arm64`, `linux/amd64`, and `linux/arm64` with `CGO_ENABLED=0` and embeds the Git version via `-X main.version`. It does not build the OpenDB library; build that with `cargo` on the system it will run on. Set `PLOST_REBUILD_UI=1` to rebuild the UI first.

Production builds group the application routes into a few minified, content-hashed files. Ordinary pages load four scripts (including the blocking theme bootstrap) and one stylesheet; optional map and language modules remain lazy. `bun run build` checks this request budget, the compressed sizes, and the generated icon inventory. Development retains individual modules for hot reload.

`bun run audit:css` scans the stylesheet import graph and exact duplicate rules. Four shared transition recipes live in `frontend/src/styles/motion.css`; their original parameters and reduced-motion guards are preserved. `bun run icons:build` regenerates the Font Awesome CSS inventory from `UIIcon.tsx`, retaining the original font data, shapes and license. The unpruned upstream stylesheet is kept under `frontend/vendor/fontawesome/`.

```sh
go test ./...
go test -race ./...
go vet ./...
```

Tests create temporary databases and do not open an existing one. By default they run on SQLite, which needs no library; `PLOST_TEST_BACKEND=opendb OPENDB_TEST_LIBRARY=/absolute/path/libopendb_ffi.so go test ./internal/plost` runs the same tests on OpenDB. The Umami importer's integration test runs only when `UMAMI_TEST_DATABASE_URL` points at an empty disposable PostgreSQL.

## Tech stack

- **Server.** Go 1.27, OpenDB through its C ABI (loaded with `purego`, no cgo), `modernc.org/sqlite`, `go-webauthn` for passkeys, standard-library HTTP.
- **UI.** React 19, TanStack Router, Vite, Tailwind CSS 4. The built files are embedded with `go:embed`.
- **Maps.** A built-in world map. Optional Mapbox GL or Google Maps, one at a time.
- **Storage.** OpenDB for a new installation, or SQLite, or a dedicated PostgreSQL database. Analytics, accounts, sessions, shares, API-key hashes, site checks, and icons live there. Map and backup secrets do not.

## Compared with Plausible and Umami

| | Plost | Umami | Plausible |
| --- | --- | --- | --- |
| Process | One Go binary and the OpenDB library file; SQLite or PostgreSQL instead if you prefer | Application plus PostgreSQL | Application plus PostgreSQL and ClickHouse |
| Visitor | Hash of site, IP, user agent, and month | Same idea | Cookieless, its own model |
| Visit | 30 minutes idle | 30 minutes idle | Session model of its own |
| Accounts | One administrator, no public signup | Many users | Many users |
| Tracker | Umami-shaped `POST /api/send`, plus a retry | Umami script | Plausible script |

Plost is a small installation: one program, one database, one owner. Umami is the closer cousin for definitions and for moving history across. Plausible is a different product, with a different stack and a different way of counting.

## Language

The interface ships in twelve languages: Simplified Chinese, Traditional Chinese, English, Japanese, Korean, Russian, German, French, Spanish, Indonesian, Thai, and Vietnamese. Simplified Chinese is the source text; English and the other catalogs translate it. With nothing saved, Plost follows the browser (it reads `navigator.languages`, not an `Accept-Language` header). English browsers land on English, Chinese browsers on Chinese, and an unrecognized language on Simplified Chinese. The footer language button changes it immediately. Creating the administrator saves the language that is on screen, so the dashboard does not jump back to Chinese. Traditional Chinese is generated with OpenCC; do not edit `frontend/src/locales/zh-TW.json` by hand.

## License

[MIT](LICENSE). Copyright 2026 gentpan.

Some icons, fonts, and map previews under `frontend/public/` carry their own notices. See the `LICENSE` and `SOURCES` files next to them.
