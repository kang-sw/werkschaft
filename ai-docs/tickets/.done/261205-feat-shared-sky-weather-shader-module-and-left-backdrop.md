---
title: 좌·우 공용 하늘·구름·날씨 셰이더 모듈 분리 및 좌측 컴패니언 5씬 적용
related:
  261204-feat-pinned-gallery-new-page-3d-terrace-window: source of the Gallery scenery sky/cloud/weather engine (v4.3)
  261203-feat-companion-weather-season-backdrop: source of daemon /api/weather/state service and gal-launch-weather.js bridge
  261130-feat-ws-companion-rail-window-stage: defines existing Left Companion 7-preset WebGL2 stage (including above-cloud-sea cloud preset)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 13caeb862a552753
sage-review-completeness-reviewed: 13caeb862a552753
completed: 2026-12-05
---

# Shared Sky, Cloud, and Weather Shader Module for Companion Backdrop and Pinned Gallery

## Background

Both the Right Pinned Gallery scenery (`agents-plugin-tool/frontend/src/scenery/`) and the Left Companion ordinary backdrops (`agents-plugin-tool/frontend/src/companion-stage/`) run on raw WebGL2, yet they maintain separate sky and cloud pipelines:

- The Right Pinned Gallery has a modular GPU-baked angular cloud layer engine (`sky-base.ts`), 7-weather / 4-season / 4-time-of-day presets (`sky-presets.ts`), instanced precipitation shaders (rain/snow/thunderstorm), HDR-to-display `skyGrade`, and `/api/weather/state` integration.
- The Left Companion ordinary scenes (`ocean`, `meadow`, `city`, `forest`) evaluate procedural overhead cloud noise on every display frame (in `ocean`, separate sky and water-reflection branches call `skyClouds`; `agents-plugin-tool/frontend/src/companion-stage/shader-sky.ts#L112-L132`), while `cloud` is an above-the-cloud-sea aerial preset with distant mountain ridges, a 7-slice downward cloud deck (`rd.y < -1e-4`), crepuscular shafts, and night aurora (`agents-plugin-tool/frontend/src/companion-stage/shader-sky.ts#L150-L237`); all five rely only on a continuous local-clock palette (`palette.ts`) with no weather or season feed.

Unifying full terrains across both surfaces is undesirable because their camera geometries diverge sharply: Right Gallery meadow's `52°` vertical FOV (neutral uses `50°`; agents-plugin-tool/frontend/src/scenery/ground-meadow.ts#L59-L59, agents-plugin-tool/frontend/src/scenery/ground-neutral.ts#L200-L200) shrinks to `27°` horizontal FOV at `1:2` and `18.5°` at `1:3`, cropping scenic landmarks and clashing with left-rail VRM avatar/laptop occlusion. Instead, unifying **only the sky, cloud, and weather shader/environment module** while keeping **terrains and foregrounds developed independently per surface** gives both panes consistent weather, lighting, and lightweight baked clouds without sacrificing portrait or landscape composition.

## Decisions

- **Shared Sky/Cloud/Weather Core with Independent Terrains (Owner `(2359)=a`):**
  - Extract and share the raw WebGL2 sky, GPU-baked cloud layers, precipitation/weather shaders, presets, and `/api/weather/state` blending (`frontend/src/scenery/`) across both Right Pinned Gallery and Left Companion terrestrial scenes (`cloud`, `ocean`, `meadow`, `city`, `forest`).
  - Keep terrain/foreground geometry and camera framing developed independently for each surface so Right Gallery keeps its wide landscape terrains (`meadow`, future right terrains) and Left Companion keeps its portrait-framed foregrounds (`cloud` above-the-cloud-sea deck, `ocean`, `meadow`, `city`, `forest`).
  - *Rejected:* Unifying full terrain scenes across left and right surfaces. Rejected because fixed landscape vertical FOV collapses on tall/narrow portrait slots (`1:2` / `1:3`), foregrounds collide with VRM avatar/laptop framing, and full terrain unification triples scope (`16–26` files) for worse portrait composition.

- **Strict Exclusion of Colosseum, Moraine Lake, and Non-Terrestrial Scenes (Owner 2026-12-05):**
  - Leave `colosseum`, `moraine`, the entire `frontend/src/companion-scene/` Three.js backend, and `frontend/src/companion-stage/window-geometry.ts` (imported by `companion-scene/controller.ts:1`) completely untouched.
  - Keep non-terrestrial left scenes (`midwater` underwater, `earth` space orbit) and `off` independent of the terrestrial sky/weather module.
  - *Rejected:* Editing `window-geometry.ts` in place or migrating Three.js 3D showcase scenes into the shared WebGL2 sky core.

- **Explicit Quality Profiles (`full` vs `rail-compact`) and Shared Cadence:**
  - Because Left Companion VRM (Three.js), Left Backdrop (WebGL2), and Right Gallery (WebGL2) run in 3 separate WebGL contexts (WebGL textures cannot be shared across contexts), full-resolution Gallery cloud buffers (`1024×256`–`2048×512` × 4 transition targets A/B/S/D + `256×256` shadow ≈ `41 MiB`) must not be duplicated verbatim into the narrow left rail.
  - Parameterize the shared sky/weather core with explicit quality profiles:
    - `full` (Right Gallery): preserves current layer sizes, up to `2.1M` backing pixels, and full precipitation particle budget (`2,800`).
    - `rail-compact` (Left Companion rail): half-resolution cloud layers (`512×128`–`1024×256`) and `128×128` shadow (~`10 MiB`, ~75% VRAM reduction), scaled precipitation particle count, DPR ≤ `1.25`.
  - Port Left's idle `6 FPS` downshift cadence (`companion-stage-window.ts` schedules 6/30 FPS using `cadence.ts`'s `dueSlot`; agents-plugin-tool/frontend/src/companion-stage-window.ts#L124-L150) and `ResizeObserver`-cached container sizing to the shared host so both Left and Right avoid unnecessary idle GPU work and per-frame DOM layout reads.
  - *Rejected:* Duplicating `41 MiB` cloud targets into the left rail (~`82 MiB` combined VRAM), or merging Left/Right/Avatar into a single shared WebGL context (high lifecycle and compositor coupling risk).

- **Sky-to-Terrain Environment Lighting Contract:**
  - Expose a typed read-only atmosphere/lighting snapshot from the shared sky/weather core (sun/moon direction & color, horizon tint, sky ambient, fog/haze color & density, overcast/rain/snow intensity, and baked sky-layer sampling hook for reflections).
  - Left foreground/terrain shaders (`cloud`, `ocean`, `meadow`, `city`, `forest`) consume this contract so the above-cloud-sea deck, water reflections, grass, buildings, trees, and mist harmonize with active weather, season, and time-of-day without coupling terrain geometry into the sky module.
  - *Rejected:* Compositing shared clouds above unmodified `palette.ts` local-clock ground colors (produces mismatched lighting and seams under overcast/storm/sunset weather).

- **Compatibility Tier: T0 Transparent:**
  - Preserve all existing scene IDs (`off`, `ocean`, `midwater`, `meadow`, `city`, `cloud`, `forest`, `earth`, `colosseum`, `moraine`), persisted settings keys, `/api/weather/state` wire contract, and classic JS bridge entry points (`WsGalLaunchWeather`, `C.stageWindow`). All new shared module exports, quality-profile options, and weather-feed hooks are internal and additive.

- **`(2365)` [policy] `cloud` Preset Above-Cloud-Sea Identity & Scene-Level Layer-Descriptor Modularization (Owner `(2365)=a`):**
  - Modularize `agents-plugin-tool/frontend/src/scenery/` cloud layers via scene-level layer descriptors / `enabledLayers` profile applied **before** render-target allocation and bake scheduling (saving GPU bake time and VRAM, with clean sampler remapping or stable transparent/white fallback bindings in the compositor):
    - *Ground profile* (Right Pinned Gallery + Left `ocean`, `meadow`, `city`, `forest`): `["cirrus", "hero", "bank", "near", "shadow"]`.
    - *Above-cloud-sea profile* (Left `cloud`): `["cirrus"]` ONLY overhead (reusing the `9,400 m` high-altitude wispy cirrus layer while skipping allocation and baking of low-altitude `hero`, `bank`, `near`, and `shadow` targets).
  - Preserve `FRAG_CLOUD`'s iconic above-the-cloud-sea foreground (distant snow-capped mountain range, 7-slice downward volumetric cloud deck for `rd.y < -1e-4`, crepuscular shafts, and night aurora), driving its upper sky dome (`rd.y >= 0`), sun/moon lighting, deck shading/haze, and overcast/aurora attenuation from the shared `rail-compact` core (`SkyEnvironmentFrame`), while keeping precipitation dry or mist-only above the cloud deck.
  - *Rejected:* Excluding `cloud` from the shared core alongside `midwater`/`earth` (narrows Left integration to 4 scenes), or replacing `FRAG_CLOUD`'s above-the-cloud-sea foreground with an upward-only sky dome (reverses `261130-feat-ws-companion-rail-window-stage` Decisions `(28)=a/(36)=a`).

- **`(2366)` [policy] Right Pinned Gallery Active vs `6 FPS` Idle Cadence Trigger (Owner `(2366)=a`):**
  - Downshift Right Pinned Gallery (`scenery-host.ts`) from `30 FPS` to `6 FPS` after `5s` (`5000 ms`, matching Left's `VRM_IDLE_AFTER_MS`) of no pointer, keyboard, or resize activity on `.gal-plus` (plus an optional `isIdle?: () => boolean` host hook in `HostOptions`), **while holding `30 FPS`** during: (1) damped pointer parallax settling, (2) active cloud burst-bake or weather cross-fade transitions, and (3) active precipitation (`rain`, `snow`, `thunderstorm`).
  - *Rejected:* Strict `6 FPS` downshift during active precipitation (causes visible stepping in falling rain/snow), or leaving Right Gallery permanently at `30 FPS` whenever visible (forgoes idle iGPU savings on calm skies).

- **`(2367)` [policy] Analytical Night Moon Lighting & Lunar Disc in Shared Sky Core (Owner `(2367)=a`):**
  - Add a lightweight analytical moon model to the shared sky core and `SkyEnvironmentFrame`: `moonDir`, `moonColor`, dominant `keyDir`/`keyCol` switching sun → moon at night, and a subtle cloud-occluded lunar disc/halo in the shared sky shader when `nightFactor > 0.05`. This preserves Left's night lunar disc and moonlit ocean glitter while keeping Right Gallery visually coherent at night without duplicating celestial math.
  - *Rejected:* Keeping the shared sky core sun+stars-only with a separate Left-local moon helper (duplicated celestial math and Left/Right sky divergence), or retiring Left's lunar disc and moonlit glitter on terrestrial scenes.

- **`(2368)` [policy] Default-OFF Meteorological Calendar Seasons on Left Companion (Owner `(2368)=a`):**
  - Adopt `runtime-blend.ts`'s zero-network meteorological calendar seasons (spring/summer/autumn/winter tint and winter snow cue) and daily-seeded `partly_cloudy` sky on Left Companion terrestrial scenes even while `dashboard.weather_enabled = false` (default OFF), matching Right Pinned Gallery (`261204` Decision 2) so Left and Right skies and seasons always agree out of the box with zero outbound network calls.
  - *Rejected:* Keeping Left Companion terrestrial foregrounds season-neutral while `weather_enabled = false` (creates visible seasonal mismatch between Left and Right on default installs).

- **`(2369)` [technical] Single Classic Browser Weather Feed Across Unsplit ESM Bundles:**
  - Keep `agents-plugin-tool/frontend/src/scenery/` pure and fetch-free (`applyWeatherState(payload | null)` only), because `agents-plugin-tool/frontend/build.mjs#L68,L160` compiles `gallery-scenery.ts` and `companion-stage-window.ts` into two separate unsplit ESM bundles that would otherwise duplicate module-level fetch/cache state at runtime.
  - Extract a single classic weather feed coordinator (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-weather-feed.js`, exposing `window.WsWeatherFeed`, reusing `window.top.WsWeatherFeed` across same-origin dashboard/session iframes, and wired via `agents-plugin-tool/internal/wsdashboard/pages.go`) that owns the single on-demand `GET /api/weather/state?tz=<Intl>` fetch, `BroadcastChannel("ws-weather-config")` and `storage` (`ws.weather.config.changed.v1`) invalidation, and `adaptState()` payload normalization.
  - Fan out normalized payloads to both `gal-launch-weather.js` (preserving `window.WsGalLaunchWeather` `{attach, adaptState}`, `.gl-weather-hint`, and the strict OFF = 0-fetch lazy invariant) and `dashboard-companion-stage-window.js` (subscribing only while an integrated terrestrial Left scene is mounted and visible; calling `applyWeatherState(null)` on disable/error fallback).
  - *Rejected:* Embedding `/api/weather/state` fetch/cache state inside `frontend/src/scenery/` (instantiates twice across the two unsplit ESM bundles and conflicts with `gal-launch-weather.js`'s `.gl-weather-hint` and `BroadcastChannel` lifecycle).

- **`(2370)` [technical] Left `+Z` Scroll-Shear Projection Adapter, Linear-HDR-Before-`finish()` Grading & Excluded-Scene Isolation:**
  - Sample `sampleBakedSkyRGBA` in **linear HDR radiance** inside Left terrestrial base fragment shaders by mapping Left's `+Z`-forward asymmetric scroll-shear ray `viewRay(q, tilt)` (and `ocean` reflection ray `r`) into `scenery`'s `-Z`-forward hemisphere via a deterministic Z-flip (`vec3(rd.x, rd.y, -rd.z)`), with matching Z-flipped light direction vectors in the Left consumer's `SkyEnvironmentFrame` view so rail scroll-shear (`uWin.z`/`uWin.w`), `projectWin()`, and `ocean` reflection azimuth remain locked with zero edits to `window-geometry.ts`.
  - Adapt linear HDR sky radiance into Left's linear exposure domain before Left's single `finish()` pass (rather than calling Right's `skyGrade()` gamma-`1/2.2` fullscreen pass directly), preventing tone-map and rail-vignette seams against Left instanced meshes and fog.
  - Render Left precipitation in a Left-projected pass driven by `SkyEnvironmentFrame` (`precipType`, `precipIntensity`, `windVec`, lighting) and graded through `finish()`, handling depthless base passes (`ocean`, and `cloud` if applicable) without `depthFromVz` occlusion glitches.
  - Keep `palette.ts`, `shader-common.ts`, and `renderer.ts` uniform bindings strictly isolated/additive for excluded `midwater` and `earth` so those presets produce unchanged output.
  - *Rejected:* Calling `drawSkyBackdrop`/`drawPrecipitation` directly on the Left canvas with a symmetric `-Z` camera and `skyGrade()` (breaks scroll-shear horizon alignment, mirrors Z-azimuth reflections, mismatches `depthFromVz`, and seams against `finish()` meshes).

- **`(2371)` [technical] Non-DOM Frame Counter & On-Change Debug Attributes in `scenery-host.ts`:**
  - Remove per-frame `canvas.setAttribute('data-scenery-frames', ...)` DOM writes from `agents-plugin-tool/frontend/src/scenery/scenery-host.ts#L99-L104,L146` and expose a lightweight non-DOM read-only stats hook (`handle.getStats()` plus a read-only canvas property/getter for Playwright checks), while retaining **on-change-only** `data-scenery-seed` and `data-scenery-archetype` attributes updated only on init, reseed, or weather override changes.
  - Update the 3 existing Gallery verification suites (`agents-plugin-tool/frontend/src/scenery/scenery-host.test.ts`, `agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.browser.cjs`, `agents-plugin-tool/internal/wsdashboard/testdata/gallery-dock.browser.cjs`) in Phase 1 to assert frame increments via the non-DOM counter with zero per-frame DOM attribute writes.
  - *Rejected:* Dropping observability hooks outright (breaks the 3 existing Gallery suites) or retaining per-frame DOM attribute writes (violates `performance.md`).

- **`(2372)` [technical] Full `SkyQualityProfile` Parameterization (`texelRad`, Shadow Extent, Burst/Fade Amortization & 3D Noise Budget):**
  - Place quality profile definitions in a dedicated module (`agents-plugin-tool/frontend/src/scenery/sky-profile.ts`, keeping `sky-base.ts` under `40,960 B`) parameterizing per-layer dimensions (`w`, `h`), matching angular `texelRad` (doubled at half resolution in `rail-compact`), shadow map resolution (`256` vs `128`), shadow world-extent uniform/constant (replacing hardcoded `4000.0` in `sky-shaders-bake.ts#L603-L604`), tile bake budgets, amortized burst/fade work (`previewAll()` and fade composites on `rail-compact`), and precipitation particle count (`2,800` for `full` vs scaled `rail-compact` budget).
  - Include the 3D noise texture (`64^3` RGBA8 ~`1.33 MiB` with mipmaps, or profile-scaled `32^3` ~`0.17 MiB`) explicitly in the deterministic VRAM accounting helper and unit-test assertion (`full` ~`42 MiB` vs `rail-compact` `<= 12 MiB` / ~`10 MiB` class, `>= 70%` VRAM reduction).
  - *Rejected:* Only halving texture sizes while leaving module-level `LAYERS[].texelRad`, hardcoded bake extent, unthrottled transition fades, and untracked 3D noise VRAM unparameterized.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Implementation Conventions Manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `generated_assets.go`)
  - `ai-docs/manuals/performance.md` (File Access > CPU > Memory; zero per-frame file I/O; eliminate per-frame DOM reads via `ResizeObserver`; preserve `2.1M` pixel cap and idle throttling)
  - `ai-docs/manuals/dashboard-style.md` (dark/light theme contrast and scrim harmony)
  - `ai-docs/manuals/release-compatibility.md` (T0 transparent)
  - `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/testing.md`
- **Absolute Non-Touch Boundary:** Do not edit `frontend/src/companion-scene-colosseum.ts`, `frontend/src/companion-scene-moraine.ts`, `frontend/src/companion-scene/**`, or `frontend/src/companion-stage/window-geometry.ts`.
- **Avatar Renderer Isolation:** Keep the Three.js VRM avatar renderer (`dashboard-companion-vrm.js`, sRGB, `NoToneMapping`) separate; never apply Gallery HDR `skyGrade` to already-graded avatar output.
- **File Hygiene:** Non-exempt source files `< 40,960` bytes, LF-only line endings, never modify `.gitattributes`.
- **Out of Scope (deferred):** Migrating `midwater`/`earth`, authoring new Right Gallery terrains (e.g., ocean terrace), unifying Left/Right terrain geometry, consolidating separate WebGL contexts into one context, or adding an optional `hero`-top clipped layer / experimental downward volumetric cloud-sea replacement (future extensions that can plug into the `(2365)` `enabledLayers` descriptor architecture without re-architecting `sky-base.ts`).

## Prior Decisions

- 261204-feat-pinned-gallery-new-page-3d-terrace-window (2026-12-05, Result): "Strict TypeScript WebGL2 scenery engine under agents-plugin-tool/frontend/src/scenery/" — bearing: supports
- e12993ee (2026-12-05, commit): "Weather payloads replace retained overrides per dimension; explicit seed remains authoritative until replacement/reset, while user reseeds survive reset." — bearing: constrains
- 261203-feat-companion-weather-season-backdrop (2026-12-03, Decisions): "One daemon-side fetch & RAM-only cache (internal/wsweather/) shared across all dashboard/browser clients via GET /api/weather/state" — bearing: constrains
- 261130-feat-ws-companion-rail-window-stage (2026-11-30, Decisions): "Ship a 7-preset WebGL2 3D gallery" — bearing: constrains
- 6989cee3 (2026-12-05, commit): "Reuse the shared camera for terrain, sky and analytic lake reflection rather than adding a mirror camera." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery/, agents-plugin-tool/frontend/src/companion-stage/, agents-plugin-tool/internal/wsdashboard/{pages.go,assets/dashboard-weather-feed.js,assets/gal-launch-weather.js,assets/dashboard-companion-stage-window.js} |
| scope.surface | cross-module | Shared scenery core consumed by companion-stage, classic browser weather feed coordinator across unsplit ESM bundles, classic JS bridges preserved |
| scope.new_public_symbol | no | New exports are internal frontend modules and internal `window.WsWeatherFeed` coordinator; no external API addition |
| scope.new_type_contract | yes | `SkyQualityProfile` (with `enabledLayers` scene layer descriptors) and `SkyEnvironmentFrame` (including analytical moon / dominant `keyDir`/`keyCol`) extend existing `EnvironmentState` and sky sampler contracts in `agents-plugin-tool/frontend/src/scenery/` |
| scope.test_surface | new-files | Extends existing `sky-base.test.ts`, `scenery-host.test.ts`, `runtime-blend.test.ts`, `cadence.test.ts`, `gallery-launch.test.cjs`, `gallery-launch.browser.cjs`, `gallery-dock.browser.cjs`; adds `scenery/sky-profile.test.ts` and `companion-stage-window.test.ts` (plus weather-feed unit tests) |
| complexity.reuse_points | confirmed | Read `createSkyBase`, `getEnvironmentState`, `bindSamplers`, `scenery-host`, `gal-launch-weather.js`, `dashboard-companion-stage-window.js`, `palette` and `dueSlot`; ground separation already exists |
| complexity.side_effect_risk | high | GL allocation, bake cadence, cross-bundle weather fan-out and disposal change on two simultaneous hosts |
| risk.correctness | high | `+Z`/`-Z` projection adaptation, linear-HDR-before-`finish()` grading, `enabledLayers` sampler fallback, ocean reflection sampling and cross-context resource lifetimes |
| risk.fit | moderate | Existing `GroundAdapter`, `EnvironmentState`, and `gal-launch-weather.js` support reuse; new `sky-profile.ts` (with `enabledLayers` descriptors) and `dashboard-weather-feed.js` keep `sky-base.ts` (34.4 KB) and `pages.go` (35.9 KB) under 40,960 B |
| risk.test | high | Hardware Chromium visual/performance acceptance across all 5 integrated Left scenes, Right Gallery, and multiple aspect ratios |
| risk.security_or_contract | moderate | Preserve weather override/reset, OFF=0-fetch lazy-load behavior, `.gl-weather-hint`, and classic bridges across consumers |

## Phases

### Phase 1: Shared Sky, Cloud, and Weather Core with Quality Profiles & Lighting Contract

Refactor `agents-plugin-tool/frontend/src/scenery/` so its sky, GPU-baked cloud layers, precipitation/weather shaders, presets, and runtime blending operate as a reusable atmosphere core decoupled from `ground-meadow` / `ground-neutral` terrains, while extracting the single browser-side weather feed coordinator:

1. **Quality Profiles & Scene-Level Layer Descriptors (`full` vs `rail-compact`, `(2365)`, `(2372)`):**
   - Add `agents-plugin-tool/frontend/src/scenery/sky-profile.ts` defining `SkyQualityProfile` (`full` vs `rail-compact`) and scene-level `enabledLayers` descriptors (`["cirrus", "hero", "bank", "near", "shadow"]` for ground views vs `["cirrus"]` for above-cloud-sea views), wired into `createSkyBase(gl, { profile, enabledLayers })` (keeping `sky-base.ts` `< 40,960 B`).
   - Apply `enabledLayers` **before** render-target allocation and bake scheduling so disabled layers allocate zero FBO/texture VRAM and perform zero bake work, binding safe transparent/white fallbacks (`fallbackLayer` / `fallbackShadow`) or clean sampler remapping in the compositor.
   - Parameterize active cloud layer dimensions (`w`, `h`), matching angular `texelRad`, shadow map resolution (`256` vs `128`), shadow world-extent uniform (`4000.0` parameterized in `sky-shaders-bake.ts`), tile bake budgets, amortized burst/fade work on `rail-compact`, precipitation particle counts (`2,800` vs scaled `rail-compact` budget), and 3D noise texture VRAM accounting (`full` preserves Gallery defaults ~`42 MiB`; `rail-compact` ground stays `<= 12 MiB` / ~`10 MiB` class, `>= 70%` VRAM reduction; `rail-compact` `["cirrus"]`-only is even smaller).
2. **Typed Environment Lighting Contract (`SkyEnvironmentFrame`) & Analytical Night Moon (`(2367)`, `(2368)`):**
   - Emit a read-only `SkyEnvironmentFrame` each update containing sun direction & color, analytical moon lighting (`moonDir`, `moonColor`, dominant `keyDir`/`keyCol` switching sun → moon at night), horizon tint, ambient/sky color, fog/haze color & density, overcast/wetness/rain/snow intensity, meteorological calendar season tint/snow (active even when `dashboard.weather_enabled = false`), and access to active baked sky samplers for terrain reflections.
   - Render a subtle cloud-occluded lunar disc/halo in the shared sky shader when `nightFactor > 0.05` so both Right Gallery and Left Companion share a single coherent night sky model.
3. **Shared Host Efficiency, Right `6 FPS` Idle Cadence, Non-DOM Observability & Browser Weather Feed (`(2366)`, `(2369)`, `(2371)`):**
   - Extract `agents-plugin-tool/internal/wsdashboard/assets/dashboard-weather-feed.js` (`window.WsWeatherFeed`, sharing `window.top.WsWeatherFeed` across same-origin iframes, wired via `pages.go`) owning the single on-demand `GET /api/weather/state?tz=<Intl>` fetch, `BroadcastChannel("ws-weather-config")` / `storage` invalidation, and `adaptState()` normalization; adapt `gal-launch-weather.js` to consume it while preserving `WsGalLaunchWeather` `{attach, adaptState}`, `.gl-weather-hint`, and OFF = 0-fetch. Keep `frontend/src/scenery/` pure and fetch-free.
   - Cache viewport dimensions via `ResizeObserver` instead of per-frame `getBoundingClientRect()` reads in `scenery-host.ts`, replace per-frame `data-scenery-frames` DOM writes with a non-DOM read-only stats counter (retaining on-change-only `data-scenery-seed`/`data-scenery-archetype`), and implement Right Gallery's `30 FPS` → `6 FPS` idle cadence downshift (`5s` of no pointer/keyboard/resize activity on `.gal-plus`, plus optional `isIdle?: () => boolean` host hook, while holding `30 FPS` during damped pointer parallax settling, active cloud burst-bake/weather cross-fades, and active precipitation) while preserving the `2.1M` backing-pixel cap and reduced-motion static rendering.
4. **Verification (Phase 1):**
   - Frontend typecheck, build & bundle (`npm run verify` / `npm run build` in `agents-plugin-tool/frontend/`).
   - Unit tests (`scenery/sky-profile.test.ts`, `scenery/sky-base.test.ts`, `scenery/scenery-host.test.ts`, `scenery/runtime-blend.test.ts`, `testdata/gallery-launch.test.cjs`) verifying `full` vs `rail-compact` dimensions, `texelRad`, `enabledLayers: ["cirrus"]` skipping non-cirrus FBO/texture allocation and bake scheduling with safe fallback bindings, deterministic VRAM budget (`<= 12 MiB` including 3D noise texture for `rail-compact` ground), `SkyEnvironmentFrame` + analytical moon `keyDir`/`keyCol` invariants across all 7 weather states × 4 seasons × 4 times of day, Right `30 <-> 6 FPS` idle downshift and hold triggers (parallax, transition, precipitation), zero per-frame DOM attribute writes, and `WsWeatherFeed` single-fetch / `BroadcastChannel` / OFF=0-fetch behavior.
   - Update `gallery-launch.browser.cjs` and `gallery-dock.browser.cjs` to read the non-DOM frame counter and verify zero regression on Right Pinned Gallery (`meadow` and `neutral`) in Chromium.

### Result (d152d53e) - 2026-12-05

- **Landed:**
  - Added `agents-plugin-tool/frontend/src/scenery/sky-profile.ts` defining `full` and `rail-compact` quality profiles (`512×128`–`1024×256`, doubled `texelRad`, `128×128` shadow, `32^3` 3D noise, `burstTiles: 1`, `maxFadesPerFrame: 2`, `precipCount: 900`), scene-level `enabledLayers` descriptors (`GROUND_ENABLED_LAYERS`, `ABOVE_CLOUD_SEA_ENABLED_LAYERS`), and deterministic VRAM accounting (`full` ~42.14 MiB vs `rail-compact` ground ~10.39 MiB, 75.3% reduction; `cirrus`-only ~1.14 MiB).
  - Parameterized `sky-base.ts`, `sky-gl.ts`, `sky-bake-setup.ts`, `sky-draw.ts`, `sky-shaders-bake.ts` (`uShadowExtentM`), and `sky-shaders-contract.ts` (`uMoonDir`, `uMoonColor`, `uCloudDeckEnabled`) to skip FBO/texture allocation and bake scheduling for disabled layers, suppress the procedural low-altitude cloud deck when `cirrus`-only, and avoid holding `isTransitioning()` for ambient slow-morph fades (`e84d39df`, `3f2464c0`, `a7630400`, `d152d53e`).
  - Added analytical night moon lighting (`computeMoonLighting`), cloud-occluded lunar disc/halo, and read-only `SkyEnvironmentFrame` (`getEnvironmentFrame()`) across all 7 weathers × 4 seasons × 4 ToDs.
  - Updated `scenery-host.ts` to cache viewport dimensions via `ResizeObserver`, remove per-frame `data-scenery-frames` DOM writes in favor of non-DOM `getStats()` / `canvas.__wsSceneryStats` (keeping on-change `data-scenery-seed`/`data-scenery-archetype`), and implement `30 <-> 6 FPS` idle cadence with 5s timeout, `isIdle` hook, and parallax/transition/precipitation holds (`ccd02eb1`).
  - Extracted classic `agents-plugin-tool/internal/wsdashboard/assets/dashboard-weather-feed.js` (`window.WsWeatherFeed`, `window.top` sharing, single `/api/weather/state` flight, `BroadcastChannel`/`storage` invalidation, error null-fallback) wired in `pages.go` and consumed by `gal-launch-weather.js` (`ccd02eb1`, `e90c48f7`).
- **Verification:** `npm run verify` (1,058 passed, 2 skipped, 0 failed), `node build.mjs --check` (30 bundles), `gallery-launch.test.cjs` (33 passed), `TestDashboardAssetSourceAssembly`, `TestGalleryModel`, `TestGalleryBrowser`, `TestGalleryLaunchBrowser` (including `gallery-dock.browser.cjs`), and `TestWeatherBrowser` all passed.
- **Decisions:** Tracked burst-promoted fades (`burstFade[]`) separately from ambient slow-morph fades so calm idle skies downshift to 6 FPS (`a7630400`); gated `sampleBakedSkyRGBA` low-altitude procedural deck on `uCloudDeckEnabled` per `code-review-lite` (`d152d53e`).

### Phase 2: Integrate Shared Sky/Weather Core into Left Companion Terrestrial Scenes

Wire all 5 Left Companion terrestrial scenes (`cloud`, `ocean`, `meadow`, `city`, `forest`) in `agents-plugin-tool/frontend/src/companion-stage/` to consume the shared `rail-compact` sky/cloud/weather core while keeping every scene's independent portrait foreground/terrain and preserving `midwater`, `earth`, `colosseum`, `moraine`, and `window-geometry.ts` untouched:

1. **Shared Sky + Weather Backdrop, Layer-Descriptor Routing, Projection Adapter & Precipitation (`(2365)`, `(2369)`, `(2370)`):**
   - Route ground terrestrial presets (`ocean`, `meadow`, `city`, `forest`) through `rail-compact` with ground `enabledLayers: ["cirrus", "hero", "bank", "near", "shadow"]`, and route `cloud` through `rail-compact` with above-cloud-sea `enabledLayers: ["cirrus"]` only overhead (preserving `FRAG_CLOUD`'s distant mountains, 7-slice downward volumetric cloud deck, crepuscular shafts, and night aurora, while avoiding allocation/baking of unused low-altitude layers).
   - Sample linear HDR sky radiance inside Left terrestrial base shaders via the `+Z` → `-Z` ray/light adapter (`vec3(rd.x, rd.y, -rd.z)`), graded through Left's single `finish()` pass to preserve rail scroll-shear alignment and avoid tone-map/vignette seams.
   - Render Left precipitation through a Left-projected pass driven by `SkyEnvironmentFrame` and graded through `finish()` for the 4 ground terrestrial scenes (`ocean`, `meadow`, `city`, `forest`), while keeping `cloud` dry or mist-only above the cloud deck.
   - Connect `dashboard-companion-stage-window.js` to `window.WsWeatherFeed` (subscribing only while an integrated terrestrial scene is mounted and visible; falling back cleanly to `applyWeatherState(null)` / local-clock + meteorological calendar blending per `(2368)` when disabled or unavailable).
   - Keep `off`, `midwater`, `earth`, `colosseum`, and `moraine` on their existing untouched paths with strictly isolated `palette.ts` / `shader-common.ts` / `renderer.ts` uniform bindings, and cleanly dispose/recreate or lazily manage sky-core instances across preset profile switches (`cloud` ↔ `ocean`/`meadow`/`city`/`forest` ↔ `colosseum`/`moraine`/`midwater`/`earth`/`off`).
2. **Independent Left Terrain Lighting, Moonlit Reflection & Calendar Season Harmony (`(2365)`, `(2367)`, `(2368)`):**
   - Feed `SkyEnvironmentFrame` (Z-adapted sun/moon/dominant `keyDir`/`keyCol`, horizon, ambient, fog, overcast/wetness, and zero-network meteorological calendar season tint/snow even when `weather_enabled = false`) into Left foreground shaders (`shader-sky.ts` ocean water and `cloud` above-deck lighting/haze/aurora attenuation, `shader-meadow.ts`, `shader-city.ts`, `shader-forest.ts`).
   - Replace `ocean`'s display-time procedural cloud reflection (`skyClouds`) with baked sky-layer sampling via the Z-flipped reflection ray while preserving moonlit ocean glitter via `SkyEnvironmentFrame`'s `moonDir`/`moonColor`.
3. **Verification (Phase 2):**
   - Confirm via `git diff` that `companion-scene*` (Colosseum, Moraine) and `companion-stage/window-geometry.ts` have zero edits, and every touched/added covered source file stays `< 40,960 B` with LF-only line endings.
   - Unit tests (`companion-stage-window.test.ts`, `companion-stage/cadence.test.ts`, plus weather-feed bridge tests) for scene dispatch routing (including `cloud` `["cirrus"]`-only vs ground 5-layer allocation), `midwater`/`earth` isolation, default-OFF calendar season blending, weather-state fallback, single shared `/api/weather/state` fetch across Left + Right, and GL resource disposal on scene switches (`cloud` ↔ `ocean` ↔ `colosseum` ↔ `moraine` ↔ `off`).
   - Chromium visual & performance verification with BOTH Left Companion backdrop (`240×280` / `1:2` / `1:3`) and Right Pinned Gallery active simultaneously: verify zero WebGL/console errors, rail scroll-shear horizon lock, `cloud` above-cloud-sea deck + cirrus upper sky + aurora attenuation, night moon disc & moonlit ocean glitter, weather & default-OFF season harmony across `cloud`/`ocean`/`meadow`/`city`/`forest`, active vs idle frame throttling on both hosts, and unchanged `midwater`/`earth`/`colosseum`/`moraine` captures.

### Result (d152d53e) - 2026-12-05

- **Landed:**
  - Added `agents-plugin-tool/frontend/src/companion-stage/sky-adapter.ts` and `sky-precip.ts`, and integrated `renderer.ts`, `shader-sky.ts`, `shader-meadow.ts`, `shader-city.ts`, `shader-forest.ts`, and `companion-stage-window.ts` (`dac35dd8`, `d152d53e`).
  - Routed `ocean`/`meadow`/`city`/`forest` through `rail-compact` 5-layer ground profile and `cloud` through `rail-compact` `['cirrus']`-only profile (preserving `FRAG_CLOUD`'s distant mountains, 7-slice downward cloud deck, crepuscular shafts, and overcast-attenuated night aurora while suppressing the low overhead deck), with strict zero-allocation isolation and disposal on `midwater`/`earth`.
  - Implemented the `+Z -> -Z` ray/light adapter (`sampleStageSkyLinear`, `stageSunDir`, `stageMoonDir`) graded through Left's single `finish()` pass, baked cloud reflections + moonlit glitter on `ocean`, Left-projected `finish()`-compatible precipitation (`sky-precip.ts`, depth-safe on depthless `ocean`, dry on `cloud`), and default-OFF calendar season tint/snow via `evaluateRuntimeBlend`.
  - Connected `dashboard-companion-stage-window.js` to `window.WsWeatherFeed` gated by measured stage visibility (`onVisibility`/`isVisible` in `companion-stage-window.ts`, unsubscribing on collapsed narrow rail, offscreen bay, excluded scenes, `off`, dock-off, or dispose) with null fallback (`dac35dd8`, `e90c48f7`, `d152d53e`).
- **Verification:** `git diff` confirmed zero edits to `companion-scene*`, `window-geometry.ts`, `palette.ts`, `shader-common.ts`, `shader-midwater.ts`, `shader-earth.ts`, and `go.mod` (`go 1.23.0`); all touched files `< 40,960 B`, LF-only, zero `time.Sleep`; `npm run verify` (1,058 passed), `frontend-companion-stage-window.test.js` + `frontend-companion-window-modes.test.js` + `gallery-launch.test.cjs` (70 passed), `TestCompanionWindowModesBrowser` (4 modes on `meadow` & `colosseum`), Chromium 7-preset × 3-size GLSL smoke with exact `midwater`/`earth` pixel parity (268,800 channels), and simultaneous Left+Right Chromium acceptance (zero console/GL errors, single `/api/weather/state` fetch, 30 FPS rain hold, 6 FPS calm idle downshift, all 7 presets × 3 slot sizes) passed.
- **Decisions:** Emitted null/error fallback snapshots from `WsWeatherFeed` on HTTP/network failure (`e90c48f7`) and wired `onVisibility`/`isVisible` from `companion-stage-window.ts` into `dashboard-companion-stage-window.js` per `code-review-lite` (`d152d53e`).


## Resolution (2026-12-05)

Implemented shared sky/cloud/weather core with full vs rail-compact quality profiles, enabledLayers descriptors, analytical night moon, Right Gallery idle cadence & non-DOM stats, classic WsWeatherFeed coordinator, and Left Companion 5 terrestrial scenes integration; verified with unit, Go, and Chromium tests plus independent code-review-lite.
