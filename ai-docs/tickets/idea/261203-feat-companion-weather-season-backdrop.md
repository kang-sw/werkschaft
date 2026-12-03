---
title: "컴패니언 배경 셰이더 날씨·계절·일출일몰 연동"
related:
  261123-bug-ws-dashboard-webview-idle-cpu: idle CPU and GPU budget target for the companion stage
---

# Companion Stage Backdrop Weather, Season, and Sunrise/Sunset Integration

## Background

The Werkschaft Lead Companion rail footer already renders a Three.js HDR scene bay (`colosseum` and `moraine`) beneath the transparent VRM avatar canvas, complete with procedural sky, clouds, stars, haze, sun positioning, time-of-day (ToD) presets, and automatic scene-to-avatar lighting snapshots. Currently, ToD uses fixed local-clock anchors (`5:00`, `6:30`, `13:20`, `19:06`, `20:41`) and has no awareness of real sunrise/sunset times, season, or outdoor weather.

This low-priority cosmetic idea explores optionally reflecting real local sunrise/sunset, season, cloud cover, and subtle precipitation (rain/snow) in the companion HDR scene backdrop — while keeping weather fetching strictly decoupled behind a pluggable Go interface, privacy-safe (opt-in, coarse location only, non-portable), and well within the `261123-bug-ws-dashboard-webview-idle-cpu` idle CPU/GPU budget.

## Verified Exploratory Findings (Non-Binding)

The following codebase facts were verified during initial exploration (2026-12-03) so future design work does not need to re-derive them:

- **Existing HDR scene engine (`agents-plugin-tool/frontend/src/companion-scene/`):**
  - Runs for `colosseum` and `moraine` (`SceneId` in `types.ts`); seven legacy scenes (`ocean`, `midwater`, `meadow`, `city`, `cloud`, `forest`, `earth`) use a separate legacy backend that does not share this pipeline.
  - `tod.ts` (`TodPreset`, `TOD_ANCHORS`, `sampleTod`, `applyTod`, `lightingSnapshot`) drives sun elevation/azimuth, sky zenith/horizon/glow, haze, `cloudLit`/`cloudShadow`, `cirrus`, `stars`, `night`, `lamp`, and post-grade uniforms every frame, and pushes lighting to the VRM avatar via `onLighting` -> `rig.setSceneLighting`.
  - `sky.ts` already exposes `uCirrus`, `uStars`, and `CloudCluster.density`; `particles.ts` emits petals and motes on `FX_LAYER` scaled by `QUALITY[...].particles`.
  - `scheduler.ts` already enforces 30 fps active / 6 fps idle (with `frame.dt = 0` when idle) and quality tiers (`low`, `balanced`, `high`).
- **Daemon outbound HTTP & memory-first storage conventions:**
  - `internal/wsdashboard/companion_pack_fetch.go` (`companionFetcher`) establishes the hardened HTTPS-only pattern: neutral User-Agent, 60s timeout, bounded redirects, `http.ProxyFromEnvironment`, `io.LimitReader`, and `wsnetguard.Control` (prefer `RefuseLocalAndPrivate` for public weather APIs).
  - No geolocation or weather client exists today; this would be the first user-location outbound call in `wsdashboard`.
  - Per `ai-docs/manuals/performance.md`, live state belongs in RAM (`atomic.Pointer[WeatherSnapshot]`), flushed at most once per local day for restart recovery, with zero file I/O on interactive/render paths.
- **Companion config surface:**
  - Companion visual toggles (`dashboard.companion_stage_scene`, `_scene_view`, `_scene_tod`, `_scene_quality`, `_window_mode`) follow a multi-file registration pattern across `companion_config.go`, `dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, `dashboard-settings-companion.js`, all 11 `wsi18n/tables/*.json`, `transfer_portability.go`, `settings-description-digests.json`, and `dashboard_settings_ui_catalog_test.go`.

## Proposed Architecture Direction (Unsettled — For Future Design)

- **Pluggable daemon interfaces (decoupled from any single provider):**
  ```go
  type WeatherGetter interface {
      Get(ctx context.Context, loc Coord, day civil.Date) (WeatherDay, error)
  }
  type Locator interface {
      Locate(ctx context.Context) (Coord, error)
  }
  ```
  - Provider adapters (e.g., Open-Meteo, MSN Weather, fake test backend) live in isolated sub-packages; switching or retiring a provider never touches the scene engine or daemon service.
  - Season is derived locally from hemisphere + date rather than fetched.
- **Daemon service & delivery:**
  - Single background fetch per local day; silent fallback to existing fixed-anchor local-clock ToD on offline/proxy/provider errors (no retry storms).
  - Delivered to the browser as a small read-only field in the existing RAM-backed companion payload (`stageSceneWeather` alongside `stageSceneTod`), never fetched directly from the browser.
- **Shader & particle integration:**
  - Shift `TOD_ANCHORS` dynamically from daily sunrise/sunset (handling midnight/polar edge cases).
  - Map `CloudCover` to `cirrus`, cloud `density`, and sun/exposure dimming; add optional rain/snow particle styles disabled at `low` quality, `prefers-reduced-motion`, and idle (`frame.dt == 0`).
- **Suggested vertical slice staging:**
  1. Network-free shader/particle prototype with `debug.weather` override (`__wsCompanionSceneDebug`) and idle CPU/GPU verification against `261123`.
  2. `WeatherGetter` / `Locator` interfaces + fake backend + once-daily RAM/cache service.
  3. Opt-in real provider adapter + settings UI controls.

## Open Questions (To Settle Before Moving to `todo/`)

- **Privacy & location source:** Manual city/rounded coordinate (`~0.1°`) only vs optional opt-in coarse IP geolocation? Confirm default `off` and non-portable classification in `transfer_portability.go`.
- **Default provider & licensing:** Which first real backend (e.g., Open-Meteo vs MSN vs user-configured endpoint) satisfies commercial/corporate distribution terms and proxy environments?
- **Legacy scenes scope:** Restrict weather effects to HDR scenes (`colosseum`, `moraine`) only, or also add tinted fallback to legacy 2D scenes?
- **Refresh cadence:** Strictly once per local day (sunrise/sunset + daily condition) vs lightweight 2–3 hour weather-condition refresh?
- **Compatibility tier:** Confirm T0 behavior for new manifest keys (`dashboard.companion_stage_weather`, location, provider) and unknown-enum fallback on older binaries.
