---
title: "실시간 날씨·계절·일출일몰 배경 연동 (Open-Meteo · 설정 UI · .gal-plus)"
blocked-by: 261204-feat-pinned-gallery-new-page-3d-terrace-window
related:
  261123-bug-ws-dashboard-webview-idle-cpu: idle CPU/GPU budget and frame-free quiescence; follow-up tickets (separate scope) will wire Companion HDR scenes (colosseum, moraine) and an Electron native OS location bridge to /api/weather/state
---

# Real-Time Weather, Season, and Sunrise/Sunset Backdrop Service & Settings UI

## Background

The Werkschaft dashboard renders scenic 3D environments — starting with the `.gal-plus` full-height 3D meadow/lake terrace window (`261204-feat-pinned-gallery-new-page-3d-terrace-window`) and later the Companion rail HDR scenes (`colosseum` and `moraine`) — using fixed local-clock time-of-day anchors with no awareness of real outdoor weather, sunrise/sunset, or season.

This feature introduces a daemon-owned, privacy-safe, strictly opt-in weather & astronomical backdrop service (`internal/wsweather/`), shared HTTP read/refresh endpoints (`/api/weather/state`, `/api/weather/refresh`), canonical Settings/Onboarding controls, and Phase 2 wiring to the `.gal-plus` terrace window consumer (`applyWeatherState` / `wmoToWeatherState`).

## Decisions

All policy questions are closed (owner decisions `(2281)`–`(2286)`):

- **`(2281)=a` Provider & Pluggable Interface:**
  - Open-Meteo is the default weather (and explicit-search geocoding) provider: free, no API key required, HTTPS-only, neutral `User-Agent`, `wsnetguard.Control(wsnetguard.RefuseLocalAndPrivate)` dial-time guard (`agents-plugin-tool/internal/wsnetguard/guard.go:38-53,70-75`), bounded request timeout, bounded redirects, and bounded response body cap modeled on `companionFetcher` (`agents-plugin-tool/internal/wsdashboard/companion_pack_fetch.go:37-42,534-549,575-650`).
  - Isolate provider access behind a clean Go `WeatherProvider` interface in `internal/wsweather/` so alternative providers (e.g., MSN Weather, enterprise/custom endpoints) can plug in without modifying HTTP routes or frontend consumers.
- **`(2282)=a` + `(2285)=c` Location Resolution & Strict Privacy Invariant:**
  - **Strict privacy invariant:** Weather integration is **default OFF**, and **OFF means zero outbound network calls** (zero weather fetches, zero geocoding calls, zero background timers).
  - **Location priority (Phase 1):** **Manual city selection > Zero-permission OS IANA timezone inference > local-clock fallback**.
    - Built-in compact IANA timezone → coarse representative city/coordinate table (`~0.1°` rounded lat/lon, e.g. `Asia/Seoul`, `Asia/Tokyo`, `America/New_York`, `America/Los_Angeles`, `Europe/London`, and other major IANA zones) requiring zero IP geolocation lookups and zero OS location permission prompts.
    - Manual city override via a curated/searchable city list or Open-Meteo geocoding lookup triggered **only** on explicit user search action while enabled, persisting only the rounded `~0.1°` city/lat/lon (never raw GPS).
    - All weather/location config keys (`dashboard.weather_*`) are classified **non-portable / machine-local** in `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:9-176` so config export/transfer never leaks a user's city or coordinates.
- **`(2283)=b` Shared Daemon Weather API & Consumer Rollout:**
  - One daemon-side fetch & RAM-only cache (`internal/wsweather/`) shared across all dashboard/browser clients via `GET /api/weather/state` and `POST /api/weather/refresh`. Browsers **never** call external weather or geocoding providers directly.
  - Normalized payload fields: `wmoCode`, `weather` category, `cloudCover`, `windSpeed`, `windDirection`, `precipitation`, `snowDepth`/`snowCover`, `visibilityKm`, `isDay`, `sunrise`, `sunset`, `season`, `source`, `cityLabel`, `fetchedAt`, `nextRefreshAt`, `stale`, `fallback`, plus `cooldownRemainingSec`.
  - When offline, unconfigured, or on provider error, local sunrise/sunset/season derivation from coarse latitude + local clock provides a seamless fallback without blocking UI or triggering retries.
  - **Phase 1 consumer (wired in Phase 2):** `.gal-plus` v4.3 sky/meadow terrace window (delivered by `261204-feat-pinned-gallery-new-page-3d-terrace-window`), calling its exported `applyWeatherState(payload)` / `wmoToWeatherState(code)` hook while respecting per-dimension replace semantics and **never** triggering lazy WebGL mount while `.gal-plus` scenery is OFF.
- **`(2284)=a` Cache TTL, Manual Cooldown & Backoff:**
  - **2-hour auto-refresh TTL** held in daemon memory (`atomic.Pointer` / locked cache), fetched only on demand while enabled and requested — zero background polling storms when idle or OFF.
  - **15-minute manual refresh cooldown:** `POST /api/weather/refresh` within the 15-minute window returns the cached state with `cooldownRemainingSec` / `nextRefreshAt` without contacting the upstream provider.
  - Bounded exponential failure backoff (no retry storms) with automatic fallback to cached or local-clock-derived state.
- **`(2286)=a` UI Placement (3 cohesive touchpoints):**
  1. **Home Tutorial Hub Chapter 3** (Companion & visual environment, `dashboard-onboarding-vrm.js`): optional compact City / Weather backdrop card (default OFF, zero onboarding friction — must not gate Chapter 3 completion status; displays inferred OS-timezone city or lets user pick a manual city and toggle ON).
  2. **`/settings → Appearance`** (`dashboard-settings-appearance.js` + `dashboard-settings-catalog.json` + `dashboard-config-manifest.json` + all 11 `wsi18n/tables/*.json`): canonical full weather & location controls (enabled toggle, location mode `auto_tz` vs `manual`, city selector/search, live weather status badge + Refresh button showing 15m cooldown state).
  3. **`.gal-plus` scenery ON hint** (`gal-launch.js`): subtle, non-intrusive link/hint shown only when `.gal-plus` scenery is ON and weather sync is OFF or city is unset, deep-linking to `/settings?section=appearance` weather section (no full weather HUD sliders on `.gal-plus`).
- **Deferred Follow-Ups (Explicitly Out of Scope):**
  - Wiring Companion rail HDR scenes (`colosseum`, `moraine`) to `/api/weather/state`.
  - Electron native OS geolocation bridge (CoreLocation / WinRT / GeoClue).

## Constraints

- **Compatibility Tier — T0 Transparent (`ai-docs/manuals/release-compatibility.md`):**
  - New `dashboard.weather_*` keys live in `agents-plugin-wsflow/dashboard-config-manifest.json` (namespace `dashboard.`, `default_scope: "global"`, weather enabled defaulting to `false`). Do **not** add new JSON fields to `configManifestKey` (`agents-plugin-tool/internal/mcp/config_manifest.go:62-75,181-187` uses `DisallowUnknownFields()`, which would create a T3 boundary per `ai-docs/manuals/config-settings-ui.md:63`).
  - Older binaries store/preserve unknown keys in `Config.Overrides` (`wsconfig/config.go:47`, `wsconfig/resolver.go:339-358`), ignore keys absent from their embedded manifest, and fall back to defaults cleanly on invalid/unknown values (`mcp/dashboard_settings_config.go:272-280`).
  - New HTTP routes (`/api/weather/state`, `/api/weather/refresh`, optional `/api/weather/geocode`) and additive JSON fields are ignored by older clients; new frontend degrades gracefully if an older daemon returns `404`.
  - All `dashboard.weather_*` keys omit themselves from `transferPortableKeys` and are explicitly excluded in `transferExcludedKey` (`agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:9-176`).
- **Performance & Memory-First (`ai-docs/manuals/performance.md`, `261123-bug-ws-dashboard-webview-idle-cpu`):**
  - RAM-only weather snapshot cache (`atomic.Pointer` / mutex-guarded memory cache); zero disk writes or file touches on weather reads/refreshes.
  - Zero background timers/tickers when weather is OFF or no client has requested state; zero `requestAnimationFrame` loops or forced layout reads on idle Settings / Onboarding / `.gal-plus` surfaces.
- **Visual Style & Frontend Build (`ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`):**
  - Settings Appearance cards, Onboarding cards, and `.gal-plus` subtle hint follow borderless Material tonal surface tokens (`--wb-card`, `--wb-muted`, `--wb-line`, `--wb-primary`) in both Dark and Light themes.
  - Any new independent pure-logic frontend module (e.g. weather formatting / WMO helpers if authored as ES module) belongs under `agents-plugin-tool/frontend/src/*.ts` and compiles via `node build.mjs` into `assets/generated/` (never commit generated artifacts other than `PLACEHOLDER`).
- **Source File Size Guard (`agents-plugin-tool/internal/mcp/git_merge_size.go:20-73`):**
  - Keep every modified or added source file (`.go`, `.ts`, `.js`, `.cjs`, `.css`) under **40,960 B** (`git.merge_size_soft_bytes`).
- **Settings Catalog & Package Asset Parity (`ai-docs/manuals/config-settings-ui.md`):**
  - After editing `agents-plugin-wsflow/dashboard-config-manifest.json`, regenerate embedded assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py`) and ensure `dashboard-settings-catalog.json`, `dashboard_settings_ui_catalog_test.go`, and all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files stay in sync.

## Prior Art & Live Entry Points

- Outbound HTTP hardening & dial guard: `agents-plugin-tool/internal/wsdashboard/companion_pack_fetch.go:37-42,534-549,575-650` and `agents-plugin-tool/internal/wsnetguard/guard.go:38-53,70-75` (`RefuseLocalAndPrivate`).
- Portability allowlist & exclusions: `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:9-176`.
- Config manifest & registry: `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_manifest.go:181-187`, `agents-plugin-tool/internal/wsdashboard/companion_config.go:85-102`.
- Dashboard config & HTTP routes: `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/daemon_http.go:77-92`.
- Appearance settings & search ownership: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-nav.js:7-16`, `dashboard-settings.js:583-594,668,684-689,791-800`, `dashboard-settings-appearance.js:240-265,838-972`, `dashboard-settings-search.js:197-199`, `dashboard.tmpl:740-753`.
- Onboarding Chapter 3 & `.gal-plus` launcher: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js:29-37,148-157`, `dashboard-onboarding-vrm.js:98-117,630-658`, `gal-launch.js:194-288`, `cards-gallery.js:551-558`, `cards-gallery-global.js:640-676`.

## Phases

### Phase 1: Daemon `wsweather` Package, Open-Meteo Provider, Config/Portability Registration & HTTP Routes

**Goal:** Deliver the complete Go backend weather & astronomical service, T0 config keys, non-portable classification, and local daemon HTTP API with zero outbound calls when disabled.

**Scope & Implementation:**
1. **New `agents-plugin-tool/internal/wsweather/` package:**
   - Define `WeatherProvider` (and optional `CityGeocoder`) interfaces, normalized `WeatherState` struct (`wmoCode`, `weather`, `cloudCover`, `windSpeed`, `windDirection`, `precipitation`, `snowDepth`, `snowCover`, `visibilityKm`, `isDay`, `sunrise`, `sunset`, `season`, `source`, `cityLabel`, `fetchedAt`, `nextRefreshAt`, `stale`, `fallback`, `cooldownRemainingSec`), and `ResolveLocation` priority (**manual rounded `~0.1°` city > OS IANA timezone lookup table > local-clock fallback**).
   - Ship a compact built-in IANA timezone → coarse representative city/coordinate table (`~0.1°` rounded lat/lon covering major global IANA zones, handling aliases/DST cleanly) plus local astronomical sunrise/sunset/season calculator for offline/unconfigured/error fallback.
   - Implement the Open-Meteo HTTPS provider (and explicit-search city geocoder) using a hardened `http.Client` with `wsnetguard.Control(wsnetguard.RefuseLocalAndPrivate)` (HTTPS only, neutral `User-Agent`, bounded timeout, bounded redirects with scheme/credential checks, bounded response body size via `io.LimitReader`).
   - Implement the RAM-only cache/service (`Service`):
     - **Default OFF invariant:** when disabled, `State()` returns local-clock/disabled state immediately with **zero** outbound HTTP calls and **zero** background goroutines/timers; `Refresh()` returns a clean disabled/noop status without touching the network.
     - **2-hour TTL (`2h`)** for on-demand refresh while enabled; **15-minute manual refresh cooldown (`15m`)** on explicit refresh requests returning cached state + `cooldownRemainingSec` / `nextRefreshAt`; bounded exponential failure backoff falling back to cached or local-clock state.
2. **Config keys, portability & catalog alignment:**
   - Declare global-only `dashboard.weather_*` keys in `agents-plugin-wsflow/dashboard-config-manifest.json` (e.g., `dashboard.weather_enabled` boolean default `false`, `dashboard.weather_location_mode` enum `auto_tz|manual` default `auto_tz`, `dashboard.weather_city` string default `""`, `dashboard.weather_coords` string default `""` validated to coarse `~0.1°` `lat,lon`, `dashboard.weather_provider` enum `open-meteo` default `open-meteo`).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py` to sync embedded package assets.
   - Mark all `dashboard.weather_*` keys as non-portable / excluded in `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go` (`transferExcludedKey`) so export/import never leaks user location.
   - Register the catalog rows in `dashboard-settings-catalog.json` under `"section": "appearance"` (alongside `dashboard.companion_messenger_theme` in `dashboard_settings_ui_catalog_test.go`, adding `"appearance"` catalog validation and matching `js.settings.key.dashboard.weather_*.{label,description}` keys in `wsi18n/tables/*.json` or staging placeholders validated by `wsi18n` tests).
   - Invalidate/refresh the daemon's in-memory `wsweather` config view when `dashboard.weather_*` changes via `/api/config/set` / `/api/config/reset` / `/config/companion-changed` (`config_routes.go` / `companion_config.go`).
3. **Daemon HTTP endpoints (`wsdashboard`):**
   - Register `GET /api/weather/state` (local browse viewer), `POST /api/weather/refresh` (local trusted write), and explicit-search `GET /api/weather/cities?q=...` (local browse viewer; returns curated matches plus Open-Meteo geocoding ONLY when enabled and non-empty query is explicitly submitted) in `daemon_http.go`.
   - Enforce `"Cache-Control: no-store"` and return normalized JSON without leaking any raw coordinates finer than `~0.1°`.

**Verification Boundary (Phase 1):**
- `go -C agents-plugin-tool test -race ./internal/wsweather/... ./internal/wsconfigservice/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/wsdashboard -run 'Weather|Transfer|Settings|Manifest|Catalog'` using `httptest` mock servers (never real external network):
  - Verify OFF = 0 outbound HTTP calls across `GET /api/weather/state`, `POST /api/weather/refresh`, and city lookup.
  - Verify IANA TZ resolution, manual `~0.1°` rounding, 2h cache hit, 15m manual cooldown enforcement, bounded backoff & offline local-clock fallback, and `RefuseLocalAndPrivate` blocking loopback/private targets.
  - Verify `generate-package-assets.py --check` and T0 config round-trip preservation + non-portable export exclusion.

### Phase 2: Settings Appearance UI, Tutorial Hub Chapter 3 Card, `.gal-plus` Weather Bridge & Browser Verification

**Prerequisite:** Phase 1 landed AND `261204-feat-pinned-gallery-new-page-3d-terrace-window` landed (providing the `.gal-plus` 3D terrace window and its `applyWeatherState(payload)` / `wmoToWeatherState(code)` hook).

**Goal:** Surface the 3 cohesive UI touchpoints, wire `.gal-plus` to `/api/weather/state`, complete all 11 locale translations, and verify end-to-end behavior in Playwright Chromium (Dark & Light themes).

**Scope & Implementation:**
1. **`/settings → Appearance` Weather & Backdrop Card (`dashboard-settings-appearance.js` + new modular helper if needed to stay `< 40,960 B`):**
   - Add a dedicated Weather & Location card inside the Appearance view (`dashboard-settings-appearance.js`, plus `searchEntries` entries so `/settings` search jumps directly to it, and keep `dashboard-settings.js` `appearance` override badge count accurate).
   - Controls: Enable toggle (`dashboard.weather_enabled`), location mode segmented control (`auto_tz` vs `manual`), curated/searchable city picker (calling `/api/weather/cities?q=...` only on explicit user search when enabled and writing rounded `~0.1°` city/coords), live weather status badge (condition, city label, source, stale/fallback indicator, last updated), and manual Refresh button (`POST /api/weather/refresh`) displaying the 15-minute cooldown countdown when throttled.
   - Follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surfaces in Dark and Light themes.
2. **Home Tutorial Hub Chapter 3 Optional Card (`dashboard-onboarding-vrm.js`):**
   - Add an optional, compact "Environment & Weather Backdrop" card inside Chapter 3 (`vrm`) showing the inferred OS-timezone city (or selected manual city) and a quick opt-in toggle (`dashboard.weather_enabled`, default OFF) plus a link to `/settings?section=appearance` for full city selection.
   - Must keep zero onboarding friction: `dashboard-onboarding.js` Chapter 3 completion status (`status.vrm`) remains strictly independent of weather enablement.
3. **`.gal-plus` Weather Bridge & Subtle Hint (`gal-launch.js` / `cards-gallery.js` / terrace host):**
   - Subscribe the `.gal-plus` terrace host to daemon `/api/weather/state` when `.gal-plus` scenery is active and visible, feeding the normalized payload into `261204-feat-pinned-gallery-new-page-3d-terrace-window`'s `applyWeatherState(payload)` / `wmoToWeatherState(code)` hook while preserving per-dimension replace semantics.
   - **Strict lazy-load invariant:** when `.gal-plus` scenery is OFF, never fetch `/api/weather/state` and never trigger lazy WebGL module loading.
   - When `.gal-plus` scenery is ON and weather sync is OFF (or city/location is unset), render a subtle, non-intrusive hint link inside `.gal-plus` (`gal-launch.js` / `.gl-wrap`) deep-linking to `/settings?section=appearance` (no full weather HUD sliders on `.gal-plus`).
4. **11-Locale `wsi18n` Translations & Size Guard:**
   - Add all new `js.settings.key.dashboard.weather_*`, Appearance card, Onboarding Chapter 3, and `.gal-plus` hint strings across all 11 locale JSON tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
   - Verify every touched `.go`, `.ts`, `.js`, `.cjs`, `.css` file stays strictly `< 40,960 B`.

**Verification Boundary (Phase 2):**
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `npm --prefix agents-plugin-tool/frontend run verify` (if TypeScript modules are added/updated) and existing JS `node:test` / `vm` unit tests for settings search, appearance, onboarding, and `gal-launch`.
- Go + Playwright Chromium E2E tests against a local mock-provider daemon (Dark & Light themes):
  - Confirm `weather_enabled=false` triggers **0** outbound provider calls and leaves `.gal-plus` scenery on local-clock fallback.
  - Confirm toggling ON via `/settings?section=appearance` (and via Onboarding Chapter 3) fetches cached state from `/api/weather/state`, applies normalized state to `.gal-plus` via `applyWeatherState`, and respects the 15-minute cooldown on repeated Refresh clicks.
  - Confirm `.gal-plus` scenery OFF triggers zero lazy WebGL loads and zero weather fetches, while scenery ON + weather OFF shows the subtle Appearance settings link without blocking launcher cards or drag-drop.
  - Confirm idle `.gal-plus` / Settings views remain frame-free (`261123-bug-ws-dashboard-webview-idle-cpu`).
