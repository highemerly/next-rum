# rum-collector

Self-hosted Real User Monitoring for a personal Fediverse / web service fleet.
Collects Core Web Vitals, Navigation Timing, and Cloudflare cache status from the
browser and aggregates them at `rum.piyo.me`, feeding an existing
VictoriaMetrics + Loki + Grafana stack.

Design: see the `rum-design.md` design document (kept alongside this repo).
Section references below (§5, §8, §14, …) point into it.

## What it does

- Serves a one-line loader (`beacon.js`) deployable verbatim on every service —
  service identity and URL grouping come from `rum-config.json`, not the tag.
- Ingests beacons on `POST /collect` (single event or a batched array), records
  bounded-cardinality histograms and counters for VictoriaMetrics to scrape at
  `/metrics`, and pushes detailed logs to Loki.
- Privacy-first: no user/session IDs, cookies, IPs, URL paths (only the
  `path_group` leaves the browser), query strings, or raw UA string. Only coarse
  `device` / `os` / `browser` are derived from UA-CH, plus visitor `country` /
  `asn` read server-side from Cloudflare edge headers (the IP itself is never
  read or stored). More signals (versions, viewport, UTM, …) are sent only for
  services that opt in, each named in that service's privacy policy first.
  Browsers with Global Privacy Control send nothing, or — where the service opts
  in — only page-view counts and performance histograms (see below). See
  design §5.

### Beacon batching

Web Vitals finalize at different times, so the loader does not POST per metric.
It coalesces into at most **two** `/collect` beacons (each a JSON array):

1. a **load batch** flushed at **3s**, or when the load event has finished if
   that is later (but no later than 10s after navigation start) —
   `navigation` + `TTFB` + `FCP`, the metrics that finalize during load;
2. a **tail batch** flushed when the page is hidden/unloaded
   (`visibilitychange`→hidden / `pagehide`) — `LCP` (finalizes on first input),
   `INP`, `CLS`.

Buffering the tail until hide minimizes requests; a metric that never reaches the
server (e.g. the tab crashes before hide) is acceptable loss for RUM. The
collector accepts a single event object or an array.

### SPA route changes

In client-side-routed apps (Misskey, Mastodon's `/web`, Next.js) the loader also
watches `history.pushState` / `replaceState` / `popstate`. Each change of
`location.pathname` sends a `soft_navigation` event with the new `path_group`
(the path itself never leaves the browser; query- or hash-only changes are
ignored, and a pushState followed at once by a replaceState counts once). The collector counts it as a page view,
`rum_pageview_total{nav_type="soft"}`, and writes it to Loki; it has no timings,
so it does not touch the Navigation Timing histograms or the cache / country /
ASN counters. Web Vitals stay attributed to the document that was actually
loaded — splitting LCP/INP/CLS per route needs the Soft Navigations API, which is
not available across browsers.

### Page load time

Every service's `navigation` event also carries `dcl_ms` (navigation start to
the end of DOMContentLoaded) and `load_ms` (to the end of the load event — the
page-load time), measured from activation for a prerendered page. They feed
`rum_nav_dcl_milliseconds` / `rum_nav_load_milliseconds`
`{service,path_group,device,protocol}` and the Loki line. A page hidden before
it got there sends 0, which is neither observed nor logged. TTFB, FCP and LCP
come from web-vitals as before.

### OS / browser

`os` (`windows`/`macos`/`ios`/`android`/`linux`/`chromeos`/`other`) and `browser`
(`chrome`/`firefox`/`safari`/`edge`/`opera`/…) are kept **off the latency
histograms** to protect their cardinality. They land in Loki and in a dedicated
counter `rum_pageview_total{service,path_group,device,os,browser,nav_type}`
(one increment per page load with `nav_type="load"`, plus one per SPA route
change with `nav_type="soft"`) for distribution panels. The collector sets
`nav_type` from the event kind; how a page was opened (navigate / reload /
back-forward) does not leave the browser.

iPadOS Safari presents itself as a Mac; the loader tells it apart by its touch
points and reports `os="ios"`, `device="tablet"`. On iOS every browser is WebKit
and names itself `CriOS` / `FxiOS` / `EdgiOS`; these count as chrome / firefox /
edge.

### Country / ASN (Cloudflare edge geo)

The collector reads the visitor `country` (`CF-IPCountry`, a CF default header)
and `asn` (`HAN-CF-ASN`, injected by a CF Transform Rule) from request headers —
**Cloudflare resolves geo at the edge and we read only the coarse code; the IP is
never read or stored.** Both land in Loki and in dedicated counters
`rum_country_total{service,country}` / `rum_asn_total{service,asn}` (kept separate
so their large value spaces don't multiply other labels). The header names are
configurable (`GEO_COUNTRY_HEADER` / `GEO_ASN_HEADER`) so the CF rule can be
renamed without a rebuild. Setup: `deploy/cloudflare/transform-rules.md`.

### Opt-in signals

These signals are **off unless a service lists them** under `features` in
`rum-config.json`. Each one is a data item the service's privacy policy has to
name first, so the switch sits in the config, per service; the loader does not
send them and the collector ignores them for any service that has not opted in.
None of them is ever sent from a browser with Global Privacy Control.

```json
"features": {
  "hosteka": ["referrer", "auth", "attribution", "versions", "viewport", "utm", "engagement", "gpc_counts"]
}
```

A collector rejects a config naming a feature it does not know (a typo would
otherwise leave it silently off), so roll out the image that knows a new
feature before adding it to the ConfigMap.

- **`referrer`** — on a document load, the loader sends only the **host** of
  `document.referrer` (never its path or query). The metric
  `rum_referrer_total{service,path_group,referrer}` carries **one of four
  values**, so a client posting made-up hosts cannot mint new series:
  - `direct` — no referrer (typed URL, bookmark, app, or the source withheld it)
  - `internal` — the service's own host
  - `search` — a web search results page: Google (any country domain, and its
    Android app), Bing, Yahoo! JAPAN and Yahoo, DuckDuckGo, Japanese portals
    (goo, BIGLOBE, @nifty, Rakuten, docomo, au), Brave, Ecosia, Startpage,
    Qwant, Kagi and regional engines. The list and its tests live in
    `internal/referrer`; AI assistants are not in it.
  - `other` — everything else, including the operator's other services

  The Loki line carries the same label as `referrer` and the normalized host
  as `referrer_host` (omitted when there is none or it is not a host name), so
  `other` can be broken down there. Sent for a fresh navigation only — a
  reload or back/forward keeps the original referrer and would count the same
  arrival again, so the loader leaves the field out there (it decides this in
  the browser; the navigation type itself is not sent). Whether a referrer arrives at all is up to the linking site's
  Referrer-Policy (e.g. a `same-origin` site sends none, and apps send none), so
  `direct` also holds visitors whose source was hidden.
- **`auth`** — the page declares the viewer's login state with
  `<html data-rum-auth="in">` / `"out"`; the loader reads it at each page view
  (document load and SPA route change), so a page that updates the attribute on
  login/logout is followed. Anything else is `unknown`. Counted in
  `rum_pageview_auth_total{service,path_group,auth,nav_type}` and added to the
  Loki line. It is a yes/no, not an identity.
- **`attribution`** — the Web Vitals breakdown, from the web-vitals attribution
  build (`/web-vitals.attribution.js`, loaded instead of the plain build). Loki
  only, under `attribution` on the `web_vitals` line:
  - LCP: `target`, `lcp_type` (`resource` / `text` — never the resource URL),
    `ttfb`, `load_delay`, `load_duration`, `render_delay`
  - INP: `target`, `interaction` (`pointer` / `keyboard`), `input_delay`,
    `processing`, `presentation`, `load_state`
  - CLS: `target`, `shift_value`, `load_state`
  - FCP: `ttfb`, `first_byte_to_fcp`, `load_state`
  - TTFB: `waiting`, `cache`, `dns`, `connection`, `request`

  `target` is web-vitals' CSS selector reduced to tag names and classes: an id
  (which often holds a post or user id) becomes a bare `#`, runs of four or more
  digits become `N`, anything outside a plain selector is dropped, 100
  characters at most. The loader reduces it and the collector repeats the rules.
- **`versions`** — the major version of the browser and of the OS on each
  document load, in `rum_browser_version_total{service,browser,major}` and
  `rum_os_version_total{service,os,major}` (kept off the other metrics) and the
  Loki line (`browser_major`, `os_major`). The reduced UA string keeps the
  browser's major version but freezes the OS version, so on Chromium the OS
  version comes from the high-entropy UA-CH hint `platformVersion` (Windows:
  13 and up is `11`, below is `10`). Firefox (no UA-CH) cannot tell Windows 10
  from 11 or name the macOS version, and Safari cannot name the macOS version:
  those are `unknown`. On iOS, Safari's major version is the iOS version (the UA
  string's OS version is frozen at 18_6 from iOS 26). The collector accepts
  1–299 for a browser and 1–99 for an OS.
- **`viewport`** — the viewport width at load as `0-639` / `640-1023` /
  `1024-1439` / `1440+`, in `rum_viewport_total{service,device,viewport}` and
  the Loki line.
- **`utm`** — `utm_source` / `utm_medium` / `utm_campaign` of a fresh document
  load (not a reload or back/forward), reduced to `[a-z0-9._-]` and 64 characters. Loki
  only (free text would be unbounded as a label). No other query parameter
  leaves the browser.
- **`engagement`** — how long each page view (a document load, then each SPA
  route change) was visible. The loader reports the visible time at every page
  hide and when a route change ends the view; the collector adds it to
  `rum_engagement_seconds_total{service,path_group}` (divide by page views for
  the average) and counts `rum_engagement_reached_total{service,path_group,ge}`
  once when the view's total first reaches 10 / 30 / 60 / 180 / 600 seconds.
  Metrics only, no Loki line. An `engagement` event for a service without the
  feature is counted as `rum_collector_received_total{status="feature_off"}`.
- **`gpc_counts`** — see below.

### Global Privacy Control

A browser with GPC (`navigator.globalPrivacyControl === true`) sends nothing
unless the service lists `gpc_counts`. With it, the loader sends only what the
performance histograms and the page-view count need, plus `"gpc": true`:

| event | fields |
|---|---|
| `navigation` | service, path_group, device, dns/tcp/tls/request/response ms, transfer_size, protocol, cf_cache |
| `web_vitals` | service, path_group, device, name, value, rating |
| `soft_navigation` | service, path_group, device |

No OS, browser, connection, timestamp, metric id, geo, load time or opt-in
signal; no engagement. The collector records these into the same Web Vitals
and navigation-timing histograms as everyone else and counts the page view in
`rum_pageview_gpc_total{service,path_group,nav_type}` (add it to
`rum_pageview_total` for all page views). Nothing reaches Loki, and the geo
headers are not read.

The collector enforces this itself: a request with the `Sec-GPC: 1` header, or
an event with `"gpc": true`, takes this path whatever else it carries (a browser
can send the header without exposing `navigator.globalPrivacyControl`). For a
service without `gpc_counts` it is dropped and counted as
`rum_collector_received_total{status="gpc_dropped"}`.

## Layout

```
assets/                  embedded client assets
  beacon.js              loader (config fetch, GPC gate, web-vitals, sendBeacon)
  web-vitals.js          GoogleChrome/web-vitals v4.2.4 (ESM)
  web-vitals.attribution.js  the same release's attribution build
  rum-config.json        single source: host->service, path->path_group
cmd/rum-collector/       main: env, config hot-reload, graceful shutdown
internal/
  config/                rum-config.json compile, glob, label validation (+tests)
  metrics/               Prometheus histograms/counters (design §8)
  referrer/              referrer host -> direct/internal/search/other (+tests)
  loki/                  batched /loki/api/v1/push client
  collect/               POST /collect handler (+tests)
  server/                routes, CORS, embedded-asset serving
embed.go                 //go:embed of assets into the binary
deploy/
  traefik/               rewriteBody injection middleware (Mastodon/handon.club)
  cloudflare-worker/     HTMLRewriter injection (Misskey/mi.hiyoko.club)
  cloudflare/            Transform Rules for Server-Timing (cache visibility)
  snippets/              direct <head> inject examples (Next.js etc.)
  grafana/               dashboard JSON
  vmalert/               alert rules
```

## Endpoints

| Method | Path               | Purpose                       | CORS                |
|--------|--------------------|-------------------------------|---------------------|
| GET    | `/beacon.js`       | loader JS                     | ACAO `*`            |
| GET    | `/web-vitals.js`   | web-vitals (module import)    | ACAO `*`            |
| GET    | `/web-vitals.attribution.js` | web-vitals attribution build (`attribution` feature) | ACAO `*` |
| GET    | `/rum-config.json` | live config                   | ACAO `*`            |
| POST   | `/collect`         | beacon intake (204)           | ACAO = allowed origin |
| GET    | `/metrics`         | Prometheus (internal only)    | —                   |
| GET    | `/healthz`         | liveness                      | —                   |

## Develop

Once per clone, enable the hook that refuses commits on `main` and commit with
the GitHub noreply address (see [docs/development.md](docs/development.md)):

```bash
git config core.hooksPath .githooks
git config user.email 3039555+highemerly@users.noreply.github.com
```

```bash
# Run locally against the checked-in config (Loki disabled).
CONFIG_PATH=assets/rum-config.json LISTEN_ADDR=:8080 go run ./cmd/rum-collector

# In another shell:
curl -s localhost:8080/healthz
curl -s -X POST localhost:8080/collect -H 'Content-Type: text/plain' \
  -d '{"kind":"web_vitals","service":"handon","path_group":"web_ui","name":"LCP","value":2341,"rating":"good","device":"mobile"}'
curl -s localhost:8080/metrics | grep web_vitals_lcp

go test ./...
```

### Local end-to-end in a real browser

`beacon.js` derives the collector origin from its own `src`, so the same file
works locally. No Loki needed (`LOKI_URL` unset disables push).

```bash
# 1. Collector on :8080 with a dev config that maps localhost -> "dev"
CONFIG_PATH=testdata/rum-config.dev.json LISTEN_ADDR=:8080 go run ./cmd/rum-collector

# 2. Serve the demo page on :8000 (separate shell). It loads
#    http://localhost:8080/beacon.js and needs an http origin (not file://).
cd testdata && python3 -m http.server 8000

# 3. Open http://localhost:8000/demo.html in Chrome.
#    DevTools > Network: one /rum-config.json, one /web-vitals.js, and several
#    /collect beacons (navigation + web_vitals: LCP/FCP/TTFB; click the button
#    for INP). Then check the metrics:
curl -s http://localhost:8080/metrics | grep 'service="dev"'
```

CLS/LCP/INP report on real interaction and tab-hide, so click the button and
switch tabs (or close the page) to flush the final values.

### Environment

| Var                     | Default                       | Notes                                    |
|-------------------------|-------------------------------|------------------------------------------|
| `LISTEN_ADDR`           | `:8080`                       |                                          |
| `CONFIG_PATH`           | `assets/rum-config.json`      | ConfigMap mount in production            |
| `LOKI_URL`              | (empty)                       | empty disables Loki push                 |
| `ASSET_MAX_AGE_SECONDS` | `300`                         | Cache-Control for static assets          |
| `CONFIG_RELOAD_SECONDS` | `60`                          | hot-reload interval for `rum-config.json`|
| `GEO_COUNTRY_HEADER`    | `CF-IPCountry`                | request header carrying the country code |
| `GEO_ASN_HEADER`        | `HAN-CF-ASN`                  | request header carrying the AS number    |

## Inject the loader

One line, identical on every service:

```html
<script async src="https://rum.piyo.me/beacon.js"></script>
```

- Self-hosted apps: write it into `<head>` (`deploy/snippets/`).
- Mastodon (`handon.club`): Traefik `rewriteBody` middleware (`deploy/traefik/`).
- Misskey (`mi.hiyoko.club`): Cloudflare Worker (`deploy/cloudflare-worker/`).
- Every zone: add the Server-Timing Transform Rule (`deploy/cloudflare/`) so cache
  status is visible to the browser.
- Login state (only with the `auth` feature): set `data-rum-auth="in"` / `"out"`
  on `<html>` before the loader reads it, and update it when the state changes
  without a page load.

## Release / deploy

Tag-driven, same flow as the other services (movapic-neo / nmd). Changes reach
`main` only through squash-merged PRs (branch rules and setup:
[docs/development.md](docs/development.md)). To release, run **Tag a release**
(`.github/workflows/tag-release.yml`) from the Actions tab on `main` and pick
the bump: `patch` for fixes and dependency updates only, `minor` for new
features, `major` for breaking changes. It tags the head of `main` and runs the
release below. Pushing a tag by hand does the same:

```bash
git switch main && git pull
git tag v0.1.6 && git push origin v0.1.6
```

`.github/workflows/docker-build.yml` runs `checks` (gofmt/vet/test) and
`build` (pushes to ghcr.io, `linux/amd64`) in parallel, then the E2E smoke tests
against the pushed image. When all are green it creates a GitHub Release with
auto-generated notes (the PRs merged since the previous tag, grouped by
`.github/release.yml` into Changes and Dependencies) and opens a PR against the
manifest repository bumping the `image:` line, with the same notes in its body
(label `app-update`, assigned to the owner). Merging that PR lets Flux roll it
out.

The Kubernetes manifests (Deployment, ConfigMap, IngressRoute, VMServiceScrape)
and the cluster-side runbook (first-time setup, rollout checks, rollback) live
in that repository, which is private. This repository is public and so are its
Actions logs, so the workflow reads the repository name and paths from secrets:

| Secret | Value |
|---|---|
| `K8SG1_REPO` | the manifest repository (`owner/name`) |
| `K8SG1_MANIFEST_PATHS` | the prd manifests whose `image:` line to bump (space-separated) |
| `K8SG1_PAT` | a token that can open PRs there (Contents and Pull requests: read and write) |

Production mounts `rum-config.json` from that ConfigMap, so an image bump does
not change it. When you edit `assets/rum-config.json`, mirror it to the
ConfigMap by hand; no test here can see that copy.

After a rollout, check it from the edge:

```bash
curl -s https://rum.piyo.me/healthz
curl -sI https://rum.piyo.me/beacon.js | grep -i 'access-control\|cache-control'
curl -s https://rum.piyo.me/rum-config.json | head
```

Branch pushes (not `main`) run `ci.yml`: the same `checks.yml` plus the smoke
test on an image built without push, each only when the diff can affect it. See
[docs/development.md](docs/development.md#ci) (also how to run the smoke test
locally with `docker compose`).

Local image build (arm64 Mac → amd64 node needs the platform flag):

```bash
docker build --platform linux/amd64 -t ghcr.io/highemerly/next-rum:dev .
```

## Roadmap

Phase 2 (not implemented): NEL via `POST /report`, CSP violation reports, JS error
collection, Long Tasks, Resource Timing. See design §14.
