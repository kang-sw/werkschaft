---
title: "실시간 날씨·계절·일출일몰 배경 연동 (Open-Meteo · 설정 UI · .gal-plus)"
blocked-by: 261204-feat-pinned-gallery-new-page-3d-terrace-window
related:
  261204-feat-pinned-gallery-new-page-3d-terrace-window: prerequisite — delivers the .gal-plus v4.3 3D meadow/sky terrace host and gallery-scenery.ts applyWeatherState/wmoToWeatherState exports (merged to develop in ready/ at 05bd035e3 from 78764d357)
  261123-bug-ws-dashboard-webview-idle-cpu: idle CPU/GPU budget and frame-free quiescence; follow-up tickets (separate scope) will wire Companion HDR scenes (colosseum, moraine) and an Electron native OS location bridge to /api/weather/state
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2d8ab017b00f41de
sage-review-completeness-reviewed: 2d8ab017b00f41de
completed: 2026-12-05
---

# Real-Time Weather, Season, and Sunrise/Sunset Backdrop Service & Settings UI

## Background

The Werkschaft dashboard renders scenic 3D environments — starting with the `.gal-plus` full-height 3D meadow/lake terrace window (`261204-feat-pinned-gallery-new-page-3d-terrace-window`) and later the Companion rail HDR scenes (`colosseum` and `moraine`) — using fixed local-clock time-of-day anchors with no awareness of real outdoor weather, sunrise/sunset, or season (agents-plugin-tool/frontend/src/companion-scene/controller.ts#L112-L116); the terrace consumer is pending (pending 261204-feat-pinned-gallery-new-page-3d-terrace-window).

This feature introduces a daemon-owned, privacy-safe, strictly opt-in weather & astronomical backdrop service (`internal/wsweather/`), shared HTTP read/refresh endpoints (`/api/weather/state`, `/api/weather/refresh`), canonical Settings/Onboarding controls, and Phase 2 wiring to the `.gal-plus` terrace window consumer (`applyWeatherState` / `wmoToWeatherState`).

## Decisions

All policy questions are closed (owner decisions `(2281)`–`(2286)`):

- **`(2281)=a` Provider & Pluggable Interface:**
  - Open-Meteo is the default weather (and explicit-search geocoding) provider: free, no API key required, HTTPS-only, neutral `User-Agent`, `wsnetguard.Control(wsnetguard.RefuseLocalAndPrivate)` dial-time guard (`agents-plugin-tool/internal/wsnetguard/guard.go:38-53,70-75`), bounded request timeout, bounded redirects, and bounded response body cap modeled on `companionFetcher` (agents-plugin-tool/internal/wsdashboard/companion_pack_fetch.go#L425-L464, agents-plugin-tool/internal/wsdashboard/companion_pack_fetch.go#L534-L625).
  - Isolate provider access behind a clean Go `WeatherProvider` interface in `internal/wsweather/` so alternative providers (e.g., MSN Weather, enterprise/custom endpoints) can plug in without modifying HTTP routes or frontend consumers.
- **`(2282)=a` + `(2285)=c` Location Resolution & Strict Privacy Invariant:**
  - **Strict privacy invariant:** Weather integration is **default OFF**, and **OFF means zero outbound network calls** (zero weather fetches, zero geocoding calls, zero background timers).
  - **Location priority (Phase 1):** **Manual city selection > Zero-permission OS IANA timezone inference > local-clock fallback**.
    - Built-in compact IANA timezone → coarse representative city/coordinate table (`~0.1°` rounded lat/lon, e.g. `Asia/Seoul`, `Asia/Tokyo`, `America/New_York`, `America/Los_Angeles`, `Europe/London`, and other major IANA zones) requiring zero IP geolocation lookups and zero OS location permission prompts.
    - Manual city override via a curated/searchable city list or Open-Meteo geocoding lookup triggered **only** on explicit user search action while enabled, persisting only the rounded `~0.1°` city/lat/lon (never raw GPS).
    - All weather/location config keys (`dashboard.weather_*`) are classified **non-portable / machine-local** in `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:9-176` so config export/transfer never leaks a user's city or coordinates (pending 261203-feat-companion-weather-season-backdrop#phase1).
- **`(2283)=b` Shared Daemon Weather API & Consumer Rollout:**
  - One daemon-side fetch & RAM-only cache (`internal/wsweather/`) shared across all dashboard/browser clients via `GET /api/weather/state` and `POST /api/weather/refresh`. Browsers **never** call external weather or geocoding providers directly.
  - Normalized payload fields: `enabled`, `locationMode`, `locationUnset`, `wmoCode`, `weather` category, `cloudCover` (`0..100`%), `windSpeed` (`m/s`), `windDirection` (`deg`), `precipitation` (`mm/h`), `snowDepth` (`m`), `snowCover` (`0..1` normalized fraction), `visibilityKm`, `isDay`, `sunrise`, `sunset`, `season`, `source` (`"disabled"|"provider"|"cache"|"fallback_clock"`), `cityLabel`, `fetchedAt`, `nextRefreshAt`, `stale`, `fallback`, plus `cooldownRemainingSec`.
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
- **`(2287)` Acyclic Landing Order (`261204` first → `261203` second):**
  - `261204-feat-pinned-gallery-new-page-3d-terrace-window` is promoted to `ready/` and merged into `develop` (`05bd035e3`, settled at `78764d357` with Design and Completeness Sage reviews both `completed`), superseding its earlier `idea/` `(02)=a` ordering: it carries no `blocked-by: 261203`, lists `261203` under `related:` as a follow-up consumer, and ships `gallery-scenery.ts` exporting `mount`, `applyWeatherState(payload)` (both module-level fan-out/pending storage with zero WebGL/lazy-load side effects while OFF, and per-host handle method), and `wmoToWeatherState(code, overrides?)` with full-replace per-dimension override semantics (`applyWeatherState(null)` clears back to runtime calendar/clock blending while preserving user-reseeded seed).
  - Keep `blocked-by: 261204-feat-pinned-gallery-new-page-3d-terrace-window` on `261203` so `261204` lands first and `261203` lands second across its two phases (Phase 1 backend/config/routes, Phase 2 Settings Appearance + Tutorial Hub Chapter 3 + `.gal-plus` live weather bridge & hint) with no circular dependency and no dangling Phase 3.
  - *Rejected:* removing `blocked-by: 261204` to ship `261203` ahead of `261204` with a deferred Phase 3 or splitting `.gal-plus` weather wiring out of `261203`.
- **`(2288)` [technical] OS IANA Timezone Ownership (Daemon-Host Primary + Validated Client `Intl` Fallback):**
  - Daemon-host OS IANA timezone detection is primary (`TZ` env → Unix `/etc/localtime` symlink or `/etc/timezone` → Windows `TimeZoneKeyName`→IANA mapping table) so headless/direct local HTTP callers work out of the box without a browser. When daemon-host detection cannot resolve a known IANA zone (e.g., Go `time.Local.String()` returning `"Local"` in minimal containers or unmapped Windows locales), both `GET /api/weather/state` and `POST /api/weather/refresh` accept an optional client-supplied `?tz=<IANA>` (or refresh request body `tz`) hint from `Intl.DateTimeFormat().resolvedOptions().timeZone`, validated strictly against the finite built-in IANA lookup table (unknown strings ignored; never used as unbounded cache keys; strictly zero outbound calls when `dashboard.weather_enabled=false`). Uncertainty: uncommon/legacy Windows `TimeZoneKeyName` aliases absent from the compact mapping table rely on the browser `?tz=` fallback or local-clock mode.
  - *Rejected:* Browser-only timezone ownership (breaks non-browser/direct local callers and allows concurrent tabs/clients to race on the single daemon cache); daemon `time.Local.String()` alone without OS zoneinfo/Windows lookup or client fallback (commonly returns `"Local"` on macOS/Windows/Linux, silently breaking `auto_tz`).
- **`(2289)` [technical] Real Sunrise/Sunset Re-Anchoring in `runtime-blend.ts` (T0 Additive Extension to `261204`):**
  - Extend `261204`'s `applyWeatherState(payload)` and `frontend/src/scenery/runtime-blend.ts` additively (T0) in Phase 2 to accept optional `sunriseHour` and `sunsetHour` (fractional local hours in `[0, 24)`, parsed from `/api/weather/state`'s `sunrise`/`sunset` timestamps in the active location/host local clock).
  - When valid (`0 < sunriseHour < sunsetHour < 24` with monotonic anchor clamping around midday so short/polar day lengths never invert or collapse anchors — e.g., dawn onset `max(0, sunriseHour - 1.5)`, dawn peak `sunriseHour`, day plateau `min(midday, sunriseHour + 1.5)`, golden onset `max(midday, sunsetHour - 1.5)`, golden peak `sunsetHour`, blue plateau `min(24, sunsetHour + 1.5)`, wrapping continuously across `00:00`), `runtime-blend.ts` dynamically re-anchors its continuous `smoothstep` `blue -> dawn -> day -> golden -> blue` curve around real astronomical sunrise/sunset while `.gal-plus` leaves `payload.tod` omitted so continuous per-frame blending runs smoothly with zero discrete preset stepping.
  - When `sunriseHour`/`sunsetHour` are omitted, invalid, or cleared via `applyWeatherState(null)` (such as when `dashboard.weather_enabled` switches OFF), `runtime-blend.ts` reverts cleanly to `261204`'s fixed `05:00`/`06:30`/`08:30`/`17:30`/`19:00`/`20:30` anchors while preserving any user-reseeded sky seed; an explicit `payload.tod` continues to take precedence per `261204` Decision 2.
  - *Rejected:* leaving `.gal-plus` permanently on fixed `05:00`/`17:30` anchors (breaks the promised real sunrise/sunset backdrop sync); passing discrete `tod` strings (`dawn`/`day`/`golden`/`blue`) from a 2-hour cache or client timer (reverses `261204` Decision 2's rejection of preset stepping and causes visible sky freezes/snaps).
- **Deferred Follow-Ups (Explicitly Out of Scope):**
  - Wiring Companion rail HDR scenes (`colosseum`, `moraine`) to `/api/weather/state`.
  - Electron native OS geolocation bridge (CoreLocation / WinRT / GeoClue).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Compatibility Tier — T0 Transparent (`ai-docs/manuals/release-compatibility.md`):**
  - New `dashboard.weather_*` keys live in `agents-plugin-wsflow/dashboard-config-manifest.json` (namespace `dashboard.`, `default_scope: "global"`, weather enabled defaulting to `false`). Do **not** add new JSON fields to `configManifestKey` (`agents-plugin-tool/internal/mcp/config_manifest.go:62-78,181-187` uses `DisallowUnknownFields()`, which would create a T3 boundary per `ai-docs/manuals/config-settings-ui.md:63`).
  - Older binaries store/preserve unknown keys in `Config.Overrides` (`wsconfig/config.go:47`, `wsconfig/resolver.go:339-358`), ignore keys absent from their embedded manifest, and fall back to defaults for missing or invalid values of known catalog keys (agents-plugin-tool/internal/mcp/dashboard_settings_config.go#L269-L282); this resolver does not establish behavior for arbitrary unknown catalog keys.
  - New HTTP routes (`/api/weather/state`, `/api/weather/refresh`, `/api/weather/cities?q=...` (the Phase 1 explicit-search route)) and additive JSON fields are ignored by older clients; new frontend degrades gracefully if an older daemon returns `404`.
  - All `dashboard.weather_*` keys omit themselves from `transferPortableKeys` and are explicitly excluded in `transferExcludedKey` (`agents-plugin-tool/internal/wsconfigservice/transfer_portability.go:9-176`) (pending 261203-feat-companion-weather-season-backdrop#phase1).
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

## Prior Decisions

- 261204-feat-pinned-gallery-new-page-3d-terrace-window (`develop` `05bd035e3` / `78764d357`, 2026-12-05, ready/ Decisions 2 & 4): "Supersedes earlier idea/ `(02)=a` follow-up order; ships standalone `gallery-scenery.ts` exporting `mount`, `applyWeatherState(payload)` (full-replace per-dimension override, `null` reset preserving reseeded seed, zero lazy-load while OFF), and `wmoToWeatherState(code, overrides?)`; gates `.gal-plus` controls in `.gl-scenery-bar` on `host.classList.contains(\"gal-plus\")` and `ws.gallery.scenery.v1 === \"1\"` without editing `cards-gallery.js` or `dashboard-gallery.css`" — bearing: constrains
- ca0d2acb29b (2026-12-05, commit): "Leaf 3 follows ticket decision (2323), T0 additive: older readers preserve unknown scalar overrides and new readers default missing settings to 15." — bearing: supports
- 261204-feat-voice-ptt-audio-ducking-and-mic-constraints (2026-12-05, Resolution): "Implemented Phase 1 end to end across the Rust napi speech addon (CoreAudio + WASAPI), Electron IPC/watchdog/lifecycle teardown" — bearing: constrains
- 261204-feat-werk-web-research-tool-and-playbook (2026-12-05, Resolution): "Completed Phases 1 and 2 on impl/develop/gout-send-coma: bundled web-research playbook, tiered 4-harness web-only sandbox" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsweather/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsi18n/tables/ |
| scope.surface | cross-module | New wsweather package, daemon HTTP routes, settings catalog and frontend consumers |
| scope.new_public_symbol | yes | WeatherProvider, WeatherState, ResolveLocation, Service; /api/weather/state, /api/weather/refresh, /api/weather/cities |
| scope.new_type_contract | yes | WeatherProvider interface and normalized WeatherState payload in Phase 1 |
| scope.test_surface | new-files | New wsweather tests required; existing frontend-settings-search.test.js, testdata/onboarding.test.cjs, testdata/gallery-launch.test.cjs also apply |
| complexity.reuse_points | confirmed | Read wsnetguard.Control, companionFetcher HTTP limits, transfer classification, config resolver, Appearance and onboarding entry points |
| complexity.side_effect_risk | high | External provider access, location privacy, config invalidation and lazy WebGL mounting |
| risk.correctness | high | Cache TTL, cooldown, failure backoff, astronomical fallback and concurrent client access |
| risk.fit | moderate | Prerequisite 261204 is merged into develop in ready/ (05bd035e3 / 78764d357) with acyclic 261204 -> 261203 order; Phase 2 additively extends runtime-blend.ts with optional sunriseHour/sunsetHour (2289); dashboard-settings-appearance.js (37,084 B) and gal-launch.js (36,988 B) sit near the 40,960 B guard and use modular helpers |
| risk.test | high | Requires network-isolated backend tests plus multi-client, theme, lifecycle and browser verification |
| risk.security_or_contract | high | Coarse location disclosure, SSRF guards, transfer exclusions and additive HTTP/config contracts |

## Phases

### Phase 1: Daemon `wsweather` Package, Open-Meteo Provider, Config/Portability Registration & HTTP Routes

**Goal:** Deliver the complete Go backend weather & astronomical service, T0 config keys, non-portable classification, and local daemon HTTP API with zero outbound calls when disabled.

**Scope & Implementation:**
1. **New `agents-plugin-tool/internal/wsweather/` package:**
   - Define `WeatherProvider` (and optional `CityGeocoder`) interfaces, normalized `WeatherState` struct (`enabled`, `locationMode`, `locationUnset`, `wmoCode`, `weather`, `cloudCover` in `0..100`%, `windSpeed` in `m/s`, `windDirection` in degrees, `precipitation` in `mm/h`, `snowDepth` in meters, `snowCover` normalized `[0,1]` derived from `snowDepth` e.g. `clamp(snowDepth/0.25, 0, 1)`, `visibilityKm`, `isDay`, `sunrise`, `sunset`, `season`, `source` in `"disabled"|"provider"|"cache"|"fallback_clock"`, `cityLabel`, `fetchedAt`, `nextRefreshAt`, `stale`, `fallback`, `cooldownRemainingSec`), and `ResolveLocation` priority (**manual rounded `~0.1°` city > OS IANA timezone lookup table > local-clock fallback**).
   - Ship a compact built-in IANA timezone → coarse representative city/coordinate table (`~0.1°` rounded lat/lon covering major global IANA zones, handling aliases/DST cleanly), daemon-host OS IANA detection (`TZ` env → Unix `/etc/localtime` symlink or `/etc/timezone` → Windows `TimeZoneKeyName`→IANA lookup) with validated optional client `?tz=<IANA>` fallback per `(2288)`, plus local astronomical sunrise/sunset/season calculator for offline/unconfigured/error fallback.
   - Implement the Open-Meteo HTTPS provider (requesting `wind_speed_unit=ms` or normalizing `km/h` → `m/s` so `windSpeed` is always `m/s`, and rounding geocoding result coordinates to `0.1°` before returning) using a hardened `http.Client` with `wsnetguard.Control(wsnetguard.RefuseLocalAndPrivate)` (HTTPS only, neutral `User-Agent`, bounded timeout, bounded redirects with scheme/credential checks, bounded response body size via `io.LimitReader`).
   - Implement the RAM-only cache/service (`Service`):
     - **Default OFF invariant:** when disabled, `State()` returns local-clock/disabled state (`enabled: false`, `source: "disabled"`) immediately with **zero** outbound HTTP calls and **zero** background goroutines/timers; `Refresh()` returns a clean disabled/noop status without touching the network.
     - **2-hour TTL (`2h`)** for on-demand refresh while enabled; **15-minute manual refresh cooldown (`15m`)** on explicit refresh requests returning cached state + `cooldownRemainingSec` / `nextRefreshAt`; bounded exponential failure backoff falling back to cached or local-clock state.
     - **Location/config reset:** changing `dashboard.weather_location_mode`, `dashboard.weather_city`, `dashboard.weather_coords`, or `dashboard.weather_provider` invalidates the cached snapshot and resets the 15-minute manual refresh cooldown so the newly chosen city refreshes cleanly on next read/refresh.
2. **Config keys, global-only enforcement, portability & catalog alignment:**
   - Declare global-only `dashboard.weather_*` keys in `agents-plugin-wsflow/dashboard-config-manifest.json` (`dashboard.weather_enabled` boolean default `false`, `dashboard.weather_location_mode` enum `auto_tz|manual` default `auto_tz`, `dashboard.weather_city` string default `""`, `dashboard.weather_coords` string default `""` validated to coarse `~0.1°` `lat,lon`, `dashboard.weather_provider` enum `open-meteo` default `open-meteo`).
   - **Enforce true global-only scope:** register every `dashboard.weather_*` key in `manifestGlobalOnlyKeys` (`agents-plugin-tool/internal/mcp/dashboard_config.go#L83-L102` so `wsconfig.RegisterGlobalOnly` rejects project/repo/session overrides that could otherwise store coordinates or silently enable outbound network calls).
   - **Validate `dashboard.weather_coords` with 400 error mapping:** validate finite `lat,lon` (`[-90,90]`, `[-180,180]`, at most 1 decimal place / `~0.1°` step) via a validator wrapping `wsconfigservice.InvalidValue` so `config_routes.go` returns HTTP 400 rather than HTTP 500.
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py` to sync embedded package assets.
   - Mark all `dashboard.weather_*` keys as non-portable / excluded in `agents-plugin-tool/internal/wsconfigservice/transfer_portability.go` (`transferExcludedKey`) so export/import never leaks user location.
   - Register the catalog rows in `dashboard-settings-catalog.json` under `"section": "appearance"` (extending `dashboard_settings_ui_catalog_test.go#L106-L108`), add **all 11 locale** translations for the Phase 1 `js.settings.key.dashboard.weather_*.{label,description}` keys in `wsi18n/tables/*.json` immediately in Phase 1 (do not stage unused Phase 2 UI keys in `en.json` during Phase 1, per `wsi18n/keys_test.go`), and update the hardcoded key counts/digests/inventories in `internal/mcp` (`dashboard_config_test.go`, `dashboard_settings_config_test.go`, `settings_description_digest_test.go`, `config_transfer_audit_test.go`).
   - Add all `dashboard.weather_*` keys to `wsdashboard.IsDaemonGlobalConfigKey` (`companion_config.go#L100-L102`), `handleConfigMutation` (`config_routes.go`), and `refreshMatchingCompanion` so both dashboard `/api/config/set`/`/api/config/reset` and MCP `config.tune` (`/config/companion-changed`) invalidate the daemon's in-memory `wsweather` config view.
3. **Daemon HTTP endpoints (`wsdashboard`):**
   - Register `GET /api/weather/state` (local browse viewer; accepts optional `?tz=<IANA>` hint validated against the built-in IANA table only as fallback when daemon-host OS IANA detection cannot resolve a known zone), `POST /api/weather/refresh` (local trusted write; also accepts optional validated `?tz=<IANA>` / JSON `tz` fallback per `(2288)`), and explicit-search `GET /api/weather/cities?q=...` (local browse viewer; returns curated matches plus Open-Meteo geocoding with `0.1°`-rounded coordinates ONLY when enabled and non-empty query is explicitly submitted) in `daemon_http.go`.
   - Enforce `"Cache-Control: no-store"` and return normalized JSON without leaking any raw coordinates finer than `~0.1°`.

**Verification Boundary (Phase 1):**
- `go -C agents-plugin-tool test -race ./internal/wsweather/... ./internal/wsconfigservice/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/wsdashboard -run 'Weather|Transfer|Settings|Manifest|Catalog'` using `httptest` mock servers (never real external network):
  - Verify OFF = 0 outbound HTTP calls across `GET /api/weather/state`, `POST /api/weather/refresh`, and city lookup.
  - Verify IANA TZ resolution (including validated `?tz=` fallback on both `GET /api/weather/state` and `POST /api/weather/refresh`), manual `~0.1°` rounding, `dashboard.weather_coords` HTTP 400 validation (`wsconfigservice.InvalidValue`), `manifestGlobalOnlyKeys` rejection of project/repo/session scopes, `IsDaemonGlobalConfigKey` invalidation + location-change cache/cooldown reset, 2h cache hit, 15m manual cooldown enforcement, bounded backoff & offline local-clock fallback, and `RefuseLocalAndPrivate` blocking loopback/private targets.
  - Verify `generate-package-assets.py --check`, `wsi18n` 11-locale parity for Phase 1 `js.settings.key.dashboard.weather_*` keys, and T0 config round-trip preservation + non-portable export exclusion.

### Result (cd2eca9f) - 2026-12-05

- **Landed:**
  - Created `agents-plugin-tool/internal/wsweather/` (`c8fba616`): pluggable `WeatherProvider` / `CityGeocoder` interfaces, normalized `WeatherState`, finite 63-zone IANA + legacy alias + Windows `TimeZoneKeyName` lookup table, daemon-host OS IANA detection with validated client `tz` hint fallback (`(2288)`), coarse `0.1°` coordinate validation/rounding, offline astronomical sunrise/sunset/season calculator (with longitude-offset solar zone for offline manual coordinates in `f3cd8e5c`), hardened Open-Meteo HTTPS client (`wsnetguard.RefuseLocalAndPrivate`, neutral `User-Agent`, bounded timeout/redirects/body), and RAM-only `Service` (0 outbound calls when OFF, 2h TTL, 15m manual cooldown, bounded exponential backoff, location-change cache/cooldown reset).
  - Registered global-only T0 `dashboard.weather_*` keys in `agents-plugin-wsflow/dashboard-config-manifest.json` without adding new `configManifestKey` fields (`cd2eca9f`), synced embedded assets, enforced `manifestGlobalOnlyKeys`, validated `dashboard.weather_coords` via `wsconfigservice.InvalidValue` (HTTP 400), excluded all 5 keys in `transfer_portability.go`, added Appearance catalog rows + 11-locale Phase 1 i18n keys, wired `IsDaemonGlobalConfigKey` / `/api/config/set` / `/api/config/reset` / `/config/companion-changed` invalidation, and shipped `GET /api/weather/state`, `POST /api/weather/refresh`, and `GET /api/weather/cities` with `Cache-Control: no-store` and local guards.
- **Verification:**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass.
  - `TMPDIR=/private/tmp go -C agents-plugin-tool test -race -count=1 ./internal/wsweather/... ./internal/wsconfigservice/... ./internal/wspackage/...`: pass.
  - `go -C agents-plugin-tool test -count=1 ./internal/wsi18n/...`: pass (all 11 locales).
  - `TMPDIR=/private/tmp go -C agents-plugin-tool test -race -count=1 ./internal/mcp -run 'Weather|Transfer|Settings|Manifest|Catalog|DashboardConfig|GlobalOnly|Coords|Digest'`: pass.
  - `TMPDIR=/private/tmp go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'Weather|Onboarding|GalleryLaunch|Launch|SettingsAppearance|SettingsCatalog|SettingsSearch|PageAssets|DashboardAssets'`: pass.
  - `GOOS=windows go -C agents-plugin-tool vet ./...`: pass.
- **Decisions:** Placed `dashboard.weather_coords` validation in shared `declaredConfigKey.normalize` (`config_manifest.go`) to keep already->40 KiB `config_registry.go` untouched.

### Phase 2: Settings Appearance UI, Tutorial Hub Chapter 3 Card, `.gal-plus` Weather Bridge & Browser Verification

**Prerequisite:** Phase 1 landed AND `261204-feat-pinned-gallery-new-page-3d-terrace-window` landed (providing the `.gal-plus` 3D terrace window and its `applyWeatherState(payload)` / `wmoToWeatherState(code)` hook) (pending 261204-feat-pinned-gallery-new-page-3d-terrace-window).

**Goal:** Surface the 3 cohesive UI touchpoints, wire `.gal-plus` to `/api/weather/state`, complete all 11 locale translations, and verify end-to-end behavior in Playwright Chromium (Dark & Light themes).

**Scope & Implementation:**
1. **`/settings → Appearance` Weather & Backdrop Card (`dashboard-settings-appearance.js` + dedicated modular helper `dashboard-settings-weather.js` to keep every file `< 40,960 B`, since `dashboard-settings-appearance.js` is already 37,084 B):**
   - **Do not edit `dashboard-settings.js`** (already 54,874 B > 40,960 B guard; its `renderCounts()` already auto-counts `section === "appearance"` entries). Wire `dashboard-settings-weather.js` into `pages.go` (`//go:embed` + `SettingsScript` at `pages.go#L776`) and `frontend-settings-search.test.js`.
   - Add a dedicated Weather & Location card inside the Appearance view (`dashboard-settings-appearance.js` delegating to `dashboard-settings-weather.js`, plus `searchEntries` entries so `/settings` search jumps directly to it).
   - Controls: Enable toggle (`dashboard.weather_enabled`), location mode segmented control (`auto_tz` vs `manual`), curated/searchable city picker (calling `/api/weather/cities?q=...` only on explicit user search when enabled and writing `0.1°`-rounded city/coords), live weather status badge (condition, city label, source, stale/fallback indicator, last updated), and manual Refresh button (`POST /api/weather/refresh`, passing client `Intl` `tz` fallback per `(2288)`) displaying the 15-minute cooldown countdown when throttled.
   - Broadcast a zero-idle-cost client weather-config-changed notification (e.g., `BroadcastChannel("ws-weather-config")` / `localStorage` event) after saving `dashboard.weather_*` changes from Settings or Onboarding Chapter 3 so mounted `.gal-plus` hosts update live without polling.
   - Follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surfaces in Dark and Light themes.
2. **Home Tutorial Hub Chapter 3 Optional Card (`dashboard-onboarding-vrm.js`):**
   - Add an optional, compact "Environment & Weather Backdrop" card inside Chapter 3 (`vrm`) showing the inferred OS-timezone city (or selected manual city) and a quick opt-in toggle (`dashboard.weather_enabled`, default OFF) plus a link to `/settings?section=appearance` for full city selection; emit the same client weather-config-changed notification on toggle.
   - Must keep zero onboarding friction: `dashboard-onboarding.js` Chapter 3 completion status (`status.vrm`) remains strictly independent of weather enablement.
3. **`.gal-plus` Weather Bridge & Subtle Hint (`gal-launch.js` + dedicated modular helper `gal-launch-weather.js` to keep `gal-launch.js` (36,988 B) `< 40,960 B`, without editing `cards-gallery.js` or `dashboard-gallery.css`):**
   - Wire `gal-launch-weather.js` into `pages.go` (explicit `//go:embed` list at `pages.go#L29` + `cardsLeadParts` at `pages.go#L698`) and CommonJS loading/guards in `testdata/gallery-launch.test.cjs`.
   - Gate all weather-bridge subscription and hint DOM strictly on `host.classList && host.classList.contains("gal-plus")` (leaving non-`.gal-plus` `WsGalLaunch.attach()` hosts untouched per `261204` Decision 4).
   - Subscribe the `.gal-plus` terrace host to daemon `/api/weather/state` (passing client `Intl` `?tz=` hint per `(2288)`) only when `.gal-plus` scenery is ON (`ws.gallery.scenery.v1 === "1"`) and visible, and re-sync on client weather-config-changed notifications (`BroadcastChannel` / `storage`) plus `.gal-plus` activation / `"ws-page-visibility"` with zero background polling timers.
   - Adapt the normalized daemon JSON into `261204`'s `gallery-scenery.ts` `applyWeatherState(payload)` / `wmoToWeatherState(code, overrides?)` full-replace per-dimension contract with unit-safe mapping matching `sky-base.js#L1299-L1318`:
     - `wmoCode`, `weather`, `cloudCover` (`0..100`%) → `coverage` (`0..1`), `windSpeed` (`m/s`, clamped `[0,30]`), `windDirection` → `windAngleDeg`, `snowCover` (`0..1`), `visibilityKm`;
     - `precipitation` (`mm/h`) → pass normalized `precipIntensity` in `(0,1]` ONLY when `precipitation > 0` (omit when `0`/absent so `wmoToWeatherState`'s rain/snow defaults are never zeroed out);
     - `season` when derived from coarse hemisphere latitude;
     - **Astronomical sunrise/sunset re-anchoring (`(2289)`):** extend `261204`'s `applyWeatherState(payload)` and `frontend/src/scenery/runtime-blend.ts` additively (T0) with optional `sunriseHour` / `sunsetHour` (fractional local hours in `[0, 24)` parsed from `/api/weather/state`'s `sunrise`/`sunset` timestamps in the active location/host local clock). Pass `sunriseHour` and `sunsetHour` while leaving `payload.tod` omitted so `runtime-blend.ts` dynamically re-anchors its continuous `smoothstep` `blue -> dawn -> day -> golden -> blue` curve around real astronomical sunrise/sunset (with monotonic midday clamping so short/polar days never invert anchors, and reverting to `261204`'s fixed `05:00`/`06:30`/`08:30`/`17:30`/`19:00`/`20:30` anchors when omitted, invalid, or on `applyWeatherState(null)`).
     - When `state.enabled === false` (`source === "disabled"`), call `applyWeatherState(null)` so any mounted host clears weather and sunrise/sunset overrides while preserving user-reseeded seed.
   - **Strict lazy-load invariant:** when `.gal-plus` scenery is OFF, never fetch `/api/weather/state` and never trigger lazy WebGL module loading.
   - When `.gal-plus` scenery is ON (`ws.gallery.scenery.v1 === "1"`) and `state.enabled === false` or `state.locationUnset === true` (distinguished cleanly from temporary offline provider fallback via `enabled`/`locationUnset`/`source`), render a subtle, non-intrusive hint link inside `.gl-scenery-bar` on `.gal-plus` deep-linking to `/settings?section=appearance` (no full weather HUD sliders on `.gal-plus`, preserving rect-based drag-drop hit-testing and `:root[data-bdrag]` dimming).
4. **11-Locale `wsi18n` Translations & Size Guard:**
   - Add all new Phase 2 Appearance card, Onboarding Chapter 3, and `.gal-plus` hint strings across all 11 locale JSON tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) (Phase 1 already landed all 11 locale entries for `js.settings.key.dashboard.weather_*`).
   - Verify every touched `.go`, `.ts`, `.js`, `.cjs`, `.css` file stays strictly `< 40,960 B` (and confirm `dashboard-settings.js`, `cards-gallery.js`, and `dashboard-gallery.css` have no diff).

**Verification Boundary (Phase 2):**
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `npm --prefix agents-plugin-tool/frontend run verify` (covering the `runtime-blend.ts` `sunriseHour`/`sunsetHour` extension unit tests: dynamic re-anchoring for short winter vs long summer days with continuous `00:00` wrap and zero preset stepping, invalid/inverted/extreme-latitude safe fallback/clamping, `applyWeatherState(null)` restoring fixed `05:00`/`17:30` anchors while preserving user-reseeded seed, and explicit `payload.tod` precedence) and existing JS `node:test` / `vm` unit tests for settings search, appearance, onboarding, and `gal-launch`.
- Go + Playwright Chromium E2E tests against a local mock-provider daemon (Dark & Light themes):
  - Confirm `weather_enabled=false` triggers **0** outbound provider calls and leaves `.gal-plus` scenery on default fixed-anchor local-clock blending.
  - Confirm toggling ON via `/settings?section=appearance` (and via Onboarding Chapter 3) fetches cached state from `/api/weather/state`, applies normalized weather + shifted astronomical `sunrise`/`sunset` (`sunriseHour`/`sunsetHour`) to `.gal-plus` via `applyWeatherState` (observing shifted solar lighting/ToD anchors compared to fixed-anchor fallback, and reverting via `applyWeatherState(null)` when toggled back OFF), and respects the 15-minute cooldown on repeated Refresh clicks.
  - Confirm `.gal-plus` scenery OFF triggers zero lazy WebGL loads and zero weather fetches, while scenery ON + weather OFF shows the subtle Appearance settings link without blocking launcher cards or drag-drop.
  - Confirm idle `.gal-plus` / Settings views remain frame-free (`261123-bug-ws-dashboard-webview-idle-cpu`).

### Result (f3cd8e5c) - 2026-12-05

- **Landed:**
  - Extended `frontend/src/scenery/types.ts` and `runtime-blend.ts` (`fd8b9b44`, `f3cd8e5c`) additively (T0) with optional `sunriseHour`, `sunsetHour`, and `utcOffsetMin` monotonic astronomical re-anchoring around midday with continuous `00:00` wrap, location-clock `Date` alignment across timezones, explicit `payload.tod` precedence, and clean `applyWeatherState(null)` fallback preserving `userSeed`.
  - Delivered `/settings → Appearance` Weather & Backdrop card (`dashboard-settings-weather.js`, `dashboard-settings-weather.css`, `dashboard-settings-appearance.js`), Onboarding Chapter 3 optional Weather Backdrop card (`dashboard-onboarding-vrm.js`, strictly independent of `status.vrm`), `.gal-plus` event-driven weather bridge & subtle `.gl-scenery-bar` Appearance hint (`gal-launch-weather.js`, minimal hook in `gal-launch.js`, `dashboard-gallery-launch.css`, `pages.go`), and complete 11-locale `wsi18n` translations (`bc3f8f71`), keeping every non-exempt source file `< 40,960 B`, LF-only, and leaving `dashboard-settings.js`, `cards-gallery.js`, `dashboard-gallery.css`, and `.gitattributes` untouched.
  - Added Playwright Chromium E2E acceptance (`weather_browser_test.go`, `testdata/weather.browser.cjs` in `38d1c1ac`, `4ee80bad`, `f3cd8e5c`) covering Dark & Light themes, zero outbound calls when OFF, lazy-load invariant when scenery OFF, hint + drag-drop passthrough when scenery ON + weather OFF, manual city search + `0.1°` rounding, 15m cooldown, Onboarding Ch.3 toggle/broadcast/independence, shifted solar anchors + clean revert, cross-timezone UTC-browser viewing Seoul `+09:00`, and frame-free idle quiescence.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs`: pass (both typechecks, 858 tests, 27 bundles; no generated outputs committed).
  - `node --test` (`frontend-settings-search.test.js`, `frontend-settings-weather.test.js`, `testdata/onboarding.test.cjs`, `testdata/gallery-launch.test.cjs`): 71/71 pass.
  - Real Chromium `TestWeatherBrowser` (`WS_PLAYWRIGHT_MODULE` + `WS_CHROMIUM_EXECUTABLE`): pass (48.23s, not skipped — Dark, Light, and UTC→Seoul cross-timezone regression).
  - `go -C agents-plugin-tool test -count=1 ./internal/wsi18n/...`, scoped `wsweather`/`wsconfigservice`/`wspackage`/`wsdashboard`/`mcp` `-race` tests, `GOOS=windows go -C agents-plugin-tool vet ./...`, `generate-package-assets.py --check`, and 49/49 non-exempt source files `< 40,960 B` / LF-only: all pass.
  - `code-review-lite` (`2a4b2a70-01-findings.md`): 0 Critical, 1 Important (cross-timezone anchor/clock alignment + offline manual-coordinate timezone), 0 Minor — resolved in `f3cd8e5c` and re-verified cleanly.


## Resolution (2026-12-05)

Implemented Phases 1 and 2 end-to-end on branch `impl/develop/theft-onto-lure` (`c8fba616`..`f3cd8e5c`): daemon RAM-only `internal/wsweather/` service with hardened Open-Meteo client, OS IANA timezone + validated client `?tz=` fallback, coarse `0.1°` coordinate validation and non-portable transfer exclusions, global-only T0 manifest/catalog/11-locale i18n, `/api/weather/{state,refresh,cities}` routes, `runtime-blend.ts` astronomical `sunriseHour`/`sunsetHour`/`utcOffsetMin` re-anchoring, `/settings → Appearance` Weather & Backdrop card, Onboarding Chapter 3 optional card, `.gal-plus` lazy-safe weather bridge & subtle Appearance hint, and Dark/Light/cross-timezone Playwright Chromium E2E acceptance. One-pass `code-review-lite` (`2a4b2a70-01-findings.md`) surfaced 1 Important cross-timezone clock/anchor finding (0 Critical, 0 Minor), resolved in `f3cd8e5c` and re-verified cleanly across Go `-race`, `wsi18n`, `GOOS=windows go vet`, `frontend npm run verify`, JS tests, asset parity, and real Chromium.
