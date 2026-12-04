---
title: "고정 갤러리 새 탭(+) 3D 초원·하늘 테라스 배경 (기본 OFF · 지연 로딩)"
sage-review-design: completed
sage-review-completeness: completed
related:
  261203-feat-companion-weather-season-backdrop: follow-up hook — a later weather ticket feeds applyWeatherState(payload) / wmoToWeatherState(code); this ticket ships the entry points with no sky refactor needed
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: sibling — also edits gal-launch.js and dashboard-gallery-launch.css plus cards-gallery.js / dashboard-gallery.css; this ticket avoids cards-gallery.js and dashboard-gallery.css completely and keeps its gal-launch.js / dashboard-gallery-launch.css additions self-contained so either ticket can land first
  261204-feat-unified-card-dashboard-and-gallery-scroll-conversation: sibling — generalizes WsGalLaunch.attach() in gal-launch.js for non-.gal-plus hosts (#conv-strip); this ticket gates all scenery DOM/controls/GL strictly on host.classList.contains("gal-plus")
  261123-bug-ws-dashboard-webview-idle-cpu: constraint — idle CPU/GPU budget; 0 FPS whenever the stage is not visible or in a cached hidden session iframe
sage-review-design-reviewed: db095422350b578c
sage-review-completeness-reviewed: db095422350b578c
---

# Pinned Gallery New Tab (+) 3D Alpine Meadow & Sky Terrace Backdrop (Default OFF, Lazy-Loaded)

## Background

The trailing `+` page of the Pinned Gallery (`div.gal-page.gal-plus[data-page="+"]`, built at `cards-gallery.js:533-535`) is a mostly empty pane holding the quick-launch cards from `gal-launch.js` (`attach` at `gal-launch.js:57-83`, mounted at `cards-gallery.js:538-544`). This ticket adds an optional, user-enabled panoramic scenery behind those cards: the approved v4.3 WebGL2 sky plus alpine meadow, mountains, lake and birds (`ai-docs/assets/mockups/261204/sky-base-meadow-v4/`, commit `d06cfa700`). The owner approved the visual baseline `(2278)=ok`.

The scenery is **default OFF**. While OFF it loads 0 bytes of scenery JS and creates 0 WebGL contexts. The owner chose this because the target is corporate iGPU laptops (`ai-docs/manuals/performance.md:45-65`, `261123-bug-ws-dashboard-webview-idle-cpu`).

Mockup facts that drive the plan (measured on this checkout):

| Mockup file | Bytes | Consequence |
| --- | --- | --- |
| `sky-base.js` | 85,553 | exceeds the 40,960 B file guard; split in the TS port |
| `ground-meadow.js` | 75,409 | exceeds the guard; split |
| `sky-shaders.js` | 53,187 | exceeds the guard; split |
| `ground-neutral.js` | 8,692 | exists already; likely the second `GroundAdapter` implementation, usable as the registry's fallback or test double |
| `math-utils.js` | 6,684 | fits |

The mockup already exposes `applyWeatherState(payload)` as a returned sky-instance method and a shell debug hook (`ai-docs/assets/mockups/261204/sky-base-meadow-v4/sky-base.js#L1240-L1243`, `ai-docs/assets/mockups/261204/sky-base-meadow-v4/sky-base.js#L2113-L2113`; `app.js:631,899`), `wmoToWeatherState` (`sky-base.js:218`), `defaultDailySeed` (`sky-base.js:62`), `SKY_ARCHETYPES` (`sky-base.js:31`), `webglcontextlost` handling (`sky-base.js:1086`, `app.js:851`), and `DPR_CAP=1.25` / `PIXEL_BUDGET=2.1M` (`app.js:2`). The port keeps these contracts.

## Decisions

1. **Scenario #1 is the approved v4.3 mockup, verbatim (`(2278)=ok`).** Port the v4.3 sky shaders and the 7 daily-seed archetypes (`mega_anvil`, `cumulus_street`, `billowing_wall`, `sky_sea_deck`, `flanking_drama`, `high_cirrus_scattered`, `alpine_lenticular`) without redesigning the sky.
   - *Rejected:* reusing the Three.js `companion-scene/` engine (`frontend/src/companion-scene/*`, `tod.ts`). The idea draft proposed it, but the approved mockup is raw WebGL2 with its own cloud pipeline. Merging the two means a rewrite and a Three.js dependency on a tiny page.
   - *Rejected:* a 2D animated wallpaper. It was the exploratory prototype and the owner moved past it.
2. **Runtime continuous atmosphere blending (`(2278)=ok`).** `runtime-blend.ts` drifts slow parameters only: gentle cloud-base altitude breathing, slow wind/evolution drift, daily seed from local `YYYYMMDD`, and smooth local-clock `smoothstep` interpolation across `blue -> dawn -> day -> golden -> blue` (local-hour anchors: `05:00` dawn onset, `06:30` dawn peak, `08:30` day plateau, `17:30` golden onset, `19:00` golden peak, `20:30` blue plateau, wrapping continuously across `00:00`, inspired by `companion-scene/tod.ts` `TOD_ANCHORS` without coupling to it). Without geolocation (privacy-safe, zero-network baseline), it maps local `dayOfYear` onto the 4 meteorological seasons (Mar–May `spring` center Apr 15, Jun–Aug `summer` center Jul 15, Sep–Nov `autumn` center Oct 15, Dec–Feb `winter` center Jan 15, wrapping continuously across Dec 31 ↔ Jan 1): `seasonTint` RGB and `baseSnow` interpolate smoothly via `smoothstep` across month/year boundaries, while the nearest discrete `season` id (`0..3`) feeds `uSeasonTint.w` so the v4.3 `applySeasonMeadow` shaders stay verbatim (decision 1). `wmoToWeatherState(code, overrides?)` is re-exported directly from `gallery-scenery.ts`; `applyWeatherState(payload)` is exposed both on each mounted host handle and as a module-level export on `gallery-scenery.ts` that retains the latest override in module state and fans it out to all currently mounted hosts (storing the pending override with zero WebGL/load side effects when 0 hosts are mounted or OFF and applying it on next `mount()`) so `261203-feat-companion-weather-season-backdrop` plugs in with no sky changes.
   - **Override precedence & replace semantics (`applyWeatherState(payload)` vs `runtime-blend.ts`):** each non-null call **replaces** the retained override (resolving `wmoCode` via `wmoToWeatherState(payload.wmoCode, payload)` when present, matching `sky-base.js#L1242`) rather than merging with prior calls, preventing stale precipitation/ToD/season fields from leaking across updates. Layering is **per dimension**:
     - *Weather fields* (`weather`, `wmoCode`, `coverage`, `cloudBaseM`, `windSpeed`, `windAngleDeg`, `haze`, `overcast`, `fogBoost`, `wetness`, `snowCover`, `precipType`, `precipIntensity`, `visibilityKm`): override the default weather baseline; `runtime-blend.ts` continues applying subtle slow cloud-base breathing and wind/evolution drift as additive deltas relative to the active weather baseline.
     - *ToD (`tod`)*: overrides local-clock ToD interpolation only when `payload.tod` is explicitly present; when omitted (e.g., `wmoToWeatherState(code)`), smooth local-clock `blue -> dawn -> day -> golden -> blue` blending continues.
     - *Season (`season`)*: overrides calendar `seasonTint`/`baseSnow`/`uSeasonTint.w` only when `payload.season` is explicitly present; when omitted, smooth meteorological calendar blending continues (combining with weather `snowCover` via `max`, matching `sky-base.js#L1207`).
     - *Seed / archetype (`seed`, `archetype`)*: overrides only when explicitly present; otherwise keeps the daily seed or user-reseeded value.
     - *`applyWeatherState(null)`*: clears the retained override back to runtime calendar/clock/default-weather blending while preserving any user-reseeded sky seed.
   - *Rejected:* stepping between presets on a timer, which pops visibly. *Rejected:* a Settings weather/ToD HUD (see decision 5). *Rejected:* geolocation-based hemisphere detection (violates zero-network baseline). *Rejected:* dropping the module-level `applyWeatherState` export or letting it implicitly trigger lazy loading while OFF. *Rejected:* suspending clock/calendar blending on partial weather-only payloads (would freeze day/night and seasons whenever live weather is active) or merging consecutive payloads implicitly (risks stale field retention).
3. **Pluggable ground (`(2278)=ok`).** `sky-base.ts` knows nothing about scenery. A `GroundAdapter` interface plus `ground-registry.ts` registers `"meadow"` (`ground-meadow.ts`) as Scenario #1, so a future landscape or 3D mesh set registers itself without touching sky code.
   - *Rejected:* introducing a direct import of ground code inside sky code; the mockup already keeps ground imports in its shell (`ai-docs/assets/mockups/261204/sky-base-meadow-v4/sky-base.js#L9-L18`, `ai-docs/assets/mockups/261204/sky-base-meadow-v4/app.js#L6-L13`).
4. **Placement and low-conflict decoupling (`(2278)=ok`, `(2279)=a`, `(2280)=a`).**
   - Mount **only** on `.gal-plus`. The host lives in `gal-launch.js` (8,051 B) and `dashboard-gallery-launch.css` (3,722 B), and gates all scenery DOM, controls, `localStorage` access, observers, and lazy `import()` strictly on `host.classList && host.classList.contains("gal-plus")`: non-`.gal-plus` callers of `WsGalLaunch.attach()` (such as the `#conv-strip` launcher popover planned by `261204-feat-unified-card-dashboard-and-gallery-scroll-conversation`) remain completely scenery-free. Do **not** edit `cards-gallery.js` (33,189 B) or `dashboard-gallery.css` (38,000 B): both are near the 40,960 B guard and heavily edited by sibling `261204-feat-pinned-gallery-new-panel-and-3-section-rail`. Because the sibling's Phase 2 also touches `gal-launch.js` and `dashboard-gallery-launch.css`, keep this ticket's additions self-contained and additive (a dedicated `.gl-scenery-bar` after `.gl-cards` and stage `div.gl-scenery-bg` inserted before `.gl-wrap`, preserving `attach()`'s `{reset, refresh, cards, form, input}` return contract with an optional additive `dispose()`), with no `blocked-by` dependency so either ticket can land first with a small rebase.
   - Stage: `div.gl-scenery-bg` holding a `<canvas>`, a child of `.gal-plus` placed before `.gl-wrap`. Canvas is `pointer-events:none`; the page remains hit-tested by its rect as the file header of `gal-launch.js:1-7` requires. Use `border-radius: inherit; overflow: clip` so the dashed page outline (`dashboard-gallery.css:149-152`) stays visible. Dim the stage during drags with `:root[data-bdrag] .gl-scenery-bg { opacity: .35 }`, because the page's drag wash (`dashboard-gallery.css:151-152`) is painted under the canvas, and dim/disable pointer events on `.gl-scenery-bar` during drags just like `.gl-card` (`dashboard-gallery-launch.css:33`).
   - Persistent-frame lifecycle (`6d6a0fc1`): `buildGalleryEl` attaches `gal-launch.js` once per persistent frame; `reset()` on warm session swap (`cards-mount.js#L196`) preserves the user's scenery ON/OFF state and mounted stage while immediately re-evaluating visibility/pause state (so ancestor `#bgal[inert]` / `[data-session-hold]` pauses at 0 FPS across the swap), and `dispose()` / `pagehide` releases GL resources and disconnects observers.
   - Legibility: when active (`.gal-plus[data-scenery]`), `.gl-card`, `.gl-form` and `.gl-hint` get a quiet frosted/tonal scrim in both Dark and Light themes. It uses `color-mix()` over `--wb-card`, and a `backdrop-filter` blur only if the idle-CPU check allows it (`dashboard-style.md` rule: tonal, borderless).
   - **Default OFF, per-device `localStorage` (`(2279)=a`).** Key `ws.gallery.scenery.v1`, value `"1"` for ON, read in `try/catch`, written the same way. This follows `dashboard-companion-stage.js:240` (read) and `:346` (write) for `ws.companion.characterHidden`.
   - **Controls (`(2280)=a`).** Directly below `.gl-cards`, inside `.gl-wrap`, one compact toggle pill: `풍경 활성화` when OFF, `풍경 끄기` when ON. When ON, a second compact `🎲 새 하늘` pill sits beside it and reseeds the sky. No weather/ToD/slider HUD on `.gal-plus`. Both are real `<button type="button">` elements (keyboard-accessible, `aria-pressed` on the toggle), localized through `t()` in all 11 `wsi18n` tables.
   - *Rejected:* a Settings (`dashboard.*`) key. It would touch the config manifest and its UI (`config-settings-ui.md`). A per-device client key avoids that and lets low-power browsers stay OFF independently.
   - *Rejected:* default ON.
5. **Lazy load and the 0-FPS discipline (decision 5 of the owner list).**
   - Source: `frontend/src/scenery/{math-utils,sky-shaders,sky-base,ground-registry,ground-meadow,runtime-blend,scenery-host}.ts`, each strictly `< 40,960 B`. Split `sky-shaders.ts` (mockup source is 53,187 B) and `ground-meadow.ts` (75,409 B) into sub-files; `sky-base.ts` likewise if needed.
   - Entry file: `frontend/src/gallery-scenery.ts`, which re-exports `mount()` from `scenery/scenery-host.ts`. **No `build.mjs` edit is needed:** `entryPoints()` (`build.mjs:68-74`) turns every top-level non-test `src/*.ts` into an entry, and subdirectories are not entries (`frontend-typescript.md:23,30`). The output is `generated/gallery-scenery.mjs`, and `pruneStale` (`build.mjs:77-87`) covers it automatically.
   - Serving follows the `board-audit` pattern verbatim, content-hashed and behind the existing guard: new `gallery_scenery_asset.go` (copy of `board_audit_asset.go:1-18`, using `hashFrontendModule`, `companion_vrm_asset.go:77-83`), a route block next to `page_routes.go:262-267`, `GallerySceneryFile` in the assets struct (`pages.go:520`), resolved at `pages.go:662`, assigned at `pages.go:763`, and a `data-gallery-scenery-module="/s/{{...}}"` attribute on `<html>` in `dashboard.tmpl:33`.
   - Client load follows `cards-toolbar.js:37-48`: read the attribute, `import(url)` once, cache the promise, `.catch` to `null` and clear the cache on failure so a later call can retry (`agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js#L37-L46`). A failed or missing module leaves the CSS fallback and no uncaught error.
   - OFF means no `import()`, no `<canvas>`, no observers, no timers.
   - ON: caps are `DPR <= 1.25`, `<= 2.1 MP`, `<= 7` draw calls dry and `<= 8` with precipitation (mockup `app.js:2,243,345-362`). `webglcontextlost` / WebGL2-unavailable gives a clean CSS fallback with zero uncaught errors. Frames run only while **all** of these hold:
     1. `!document.hidden` **and** `!document.documentElement.hasAttribute("data-animation-paused")` (the dashboard's canonical pause signal for cached hidden session iframes whose `visibility: hidden` leaves `document.hidden === false` and `IntersectionObserver` intersecting: `dashboard-shell.css#L28-L30`, `dashboard-shell-bridge.js#L530-L553`, `dashboard.js#L115-L121`, `261123-bug-ws-dashboard-webview-idle-cpu`),
     2. `.gal-plus` has `data-active` and is not `inert` or translated off via `--gal-off` (`cards-gallery.js:433-446`), **and** its ancestor `#bgal` (when present) is neither `inert`, `[hidden]`, `[data-away]`, nor `[data-session-hold]` (warm session swap hold at `cards-mount.js#L237-L238`),
     3. `IntersectionObserver` reports `.gal-plus` visible with non-zero size, and
     4. `prefers-reduced-motion` is not `reduce` (same query as `cards-gallery.js:138`). With reduced motion the host draws one static frame and runs no continuous `requestAnimationFrame`. Toggling OFF or unmounting disposes GL resources and calls `WEBGL_lose_context.loseContext()`.
   - The host cannot edit `cards-gallery.js`, so it learns about visibility and activation changes by combining: (a) `document` `"ws-page-visibility"` and `"visibilitychange"` listeners (plus checking `:root[data-animation-paused]`), (b) `MutationObserver` on `.gal-plus` (`data-active`, `inert`, `style`) and on ancestor `#bgal` (`inert`, `hidden`, `data-away`, `data-session-hold`) when present, (c) `IntersectionObserver` on `.gal-plus`, and (d) explicit re-evaluation on `launchUI.reset()`. All listeners and observers are created only while ON and cleaned up on OFF / `dispose()`.
   - *Rejected:* a shipped always-loaded script. *Rejected:* keeping a paused context after page-leave on low-power devices; ON keeps the context paused at 0 FPS (cheaper than rebuilding programs per visit), but toggling OFF or unmounting releases it.
6. **Compatibility tier T0 transparent, additive only.** Evidence:
   - The tier definition is `release-compatibility.md:62` (the old binary ignores additions) and `:76` (a new optional addition is T0).
   - New generated module and route: purely additive. The hashed name is derived at render time, and nothing reads it unless the attribute exists (`cards-toolbar.js:37-48` shape).
   - New `localStorage` key `ws.gallery.scenery.v1`: client-only, ignored by any other version (`dashboard-companion-stage.js:240` precedent).
   - New `wsi18n` keys: JSON tables (`wsi18n/tables/en.json:2036-2043` is the neighboring block); no wire or store format.
   - No MCP tool or argument, no config registry/manifest field, no `/mcp` hello change, no persisted store or tracker event shape change. The implementer must restate this against the diff in the Phase 2 Result.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- `config-settings-ui.md` does not apply because no `dashboard.*` setting or config manifest key is added.
- **File size:** every covered source file (`.go`, `.ts`, `.js`, `.cjs`, `.css`) touched or added by this ticket stays `< 40,960 B` (below the merge guard's 40,960 B soft advisory threshold; hard threshold 81,920 B: `agents-plugin-tool/internal/mcp/git_merge_size.go#L20-L70`, `agents-plugin-tool/internal/mcp/git_merge_size_bytes_test.go#L12-L41`; `ai-docs/manuals/release-compatibility.md#L128-L128` records the byte-guard migration). `dashboard.tmpl` (169,521 B) and `wsi18n/tables/*.json` (396,518–571,194 B) are excluded by `defaultMergeSizeExtensions` (`git_merge_size.go#L69`) and receive minimal additive edits only. `cards-gallery.js` and `dashboard-gallery.css` are not edited at all.
- **TypeScript rule:** strict ESM under `frontend/src/`; relative imports spell `.ts`; no enums or parameter properties (`erasableSyntaxOnly`, `frontend/tsconfig.json`). Compiled output is never committed except `PLACEHOLDER` (`frontend-typescript.md:77-82`). `gal-launch.js` stays a classic script and is not converted (`frontend-typescript.md:14-17`).
- **Idle budget:** no stage frame work when hidden, invisible, or reduced-motion (`performance.md:45-65`). No `innerHTML` rebuilds on refresh; patch the toggle and reseed buttons by reference (`performance.md:61-63`).
- **Style:** borderless Material tonal surfaces and `--wb-*` tokens only; no new hairlines; pills follow the "Compact Controls & Pills" pattern (`dashboard-style.md:151`).
- **Tests:** event-driven synchronization and CI-aware bounded waits (`testing.md:12-63`); no sleeps. Playwright checks wait on observable state (attribute, GL context count, fetch count).
- **Shipped text:** strings the module emits to the UI are localized keys; no ticket stems or repo paths in them (`shipped-surface-boundary.md:20-38`).
- **`gal-launch.js` contract:** the cards, form and hint DOM and the `{reset, refresh, cards, form, input}` return shape (`gal-launch.js:176-179`) stay unchanged (an optional additive `dispose()` may be added); the scenery controls are additive, and the page's drop hit-testing stays rect-based.

## Prior Art

- `ai-docs/assets/mockups/261204/sky-base-meadow-v4/` (`index.html`, `app.js`, `sky-base.js`, `sky-shaders.js`, `ground-meadow.js`, `ground-neutral.js`, `math-utils.js`): the approved baseline. The port keeps its exports and caps. The exploratory ocean prototypes (`ocean-terrace-volumetric/`, `ocean-terrace-v3-layered/`) stay untouched as references; the wavy ocean was deferred `(12)=a` as too GPU-heavy.
- `board-audit` lazy module: `board_audit_asset.go`, `page_routes.go:262-267`, `pages.go:520,662,763`, `dashboard.tmpl:33`, `cards-toolbar.js:37-48`, `frontend/src/board-audit.ts` (+ `board-audit.test.ts`).
- `generated_assets.go:39-59`: allow-list regex `^[A-Za-z0-9._-]+\.mjs$`, `generatedAsset` / `generatedAssetFrom`, dev root vs embedded.
- `frontend/src/companion-stage/shader-meadow.ts`, `shader-sky.ts` and `companion-scene/tod.ts` (`TOD_ANCHORS`): other sky/meadow work in this repo. Consult for anchors and naming, but do not couple to them (decision 1).
- `testdata/gallery-launch.test.cjs` (CommonJS unit tests with a fake DOM, requiring `gal-launch.js` at `:30-31`, reading the CSS at `:316`; `agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs#L5-L31`) and `testdata/gallery-launch.browser.cjs` (Playwright): extend these for the host.
- `.gal-plus` visibility mechanics: `cards-gallery.js:433-454` (`data-active`, `--gal-off`, `inert`, `aria-hidden`), `dashboard-gallery.css:109-110` (viewport clip, `translateY(--gal-off)`).

## Prior Decisions

- d06cfa70 (2026-12-04, commit): "Replaced hardcoded flanking cumulus towers (-50deg/78deg) with a seeded procedural composition generator" — bearing: supports
- c1815616 (2026-12-04, commit): "Owner approved (2271)=a and (2272)=a for modular dynamic sky-base.js + swappable ground scenarios" — bearing: supports
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, commit): "261204-feat-pinned-gallery-new-panel-and-3-section-rail: moved todo -> ready" — bearing: constrains
- 6db6a362 (2026-12-03, commit): "Follow the existing generated module cache, hashed filename and guarded immutable route pattern, including graceful absence without a frontend build and a tracked dev-root regression." — bearing: supports
- e037e8a0 (2026-12-02, commit): "Older pages ignore unknown events; older binaries ignore additive UI markup. No stored schema or MCP argument changes." — bearing: supports
- 6d6a0fc1 (2026-11-30, commit): "The persistent frame introduced by d7270f2bc outlives each session. Keep its infrastructure once while explicitly ending card, adapter, overview, and transient scroller lifetimes" — bearing: constrains
- 9a590a3c (2026-11-29, commit): "Launch styles live in their own dashboard-gallery-launch.css to keep dashboard-gallery.css (37.9 KB) under the 40,960 B budget" — bearing: supports
- ffafaf2e (2026-11-29, commit): "drag-hint dedup is CSS only: .gl-hint shows at rest with cards, .gl-drop (Drop here to pin) shows during a drag or with no cards" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery/*.ts, frontend/src/gallery-scenery.ts, internal/wsdashboard/{gallery_scenery_asset.go,page_routes.go,pages.go}, assets/{gal-launch.js,dashboard-gallery-launch.css,dashboard.tmpl}, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | New generated ES module, guarded HTTP asset route, classic launcher bridge and locale tables |
| scope.new_public_symbol | yes | gallery-scenery.ts exports mount, applyWeatherState and wmoToWeatherState; pages.go adds GallerySceneryFile |
| scope.new_type_contract | yes | GroundAdapter and mount({ host, t, reduced, onFallback }) returning setActive, reseed, applyWeatherState and dispose |
| scope.test_surface | new-files | Phase 1 adds *.test.ts and a tracked Go asset test; Phase 2 extends existing internal/wsdashboard/testdata/gallery-launch.test.cjs and gallery-launch.browser.cjs |
| complexity.reuse_points | confirmed | Read board_audit_asset.go#L1-L18, generated_assets.go#L39-L59, build.mjs#L68-L87, gal-launch.js#L57-L83 and mockup sky/ground exports |
| complexity.side_effect_risk | high | GPU context and observer lifetimes span async loading, page activation and persistent gallery chrome |
| risk.correctness | high | Large shader port, continuous calendar blending and OFF/unmount/context-loss races require coordinated lifecycle behavior |
| risk.fit | moderate | Sibling ready ticket also edits gal-launch.js and dashboard-gallery-launch.css (both small; additive edits keep rebase clean); covered source files stay under 40,960 B while .tmpl/.json are outside defaultMergeSizeExtensions |
| risk.test | high | Fake GL cannot establish real GPU cost, visual parity, frame cessation or context loss; Chromium and both themes are required |
| risk.security_or_contract | moderate | Additive asset route must retain existing access guard; new weather exports and GroundAdapter define contracts across modules |

## Phases

### Phase 1: Strict TypeScript scenery engine, adapter registry and asset route

- Port the mockup to `frontend/src/scenery/*.ts` (decision 5), preserving the v4.3 shaders and 7 archetypes. Add `GroundAdapter` and `ground-registry.ts` with `"meadow"` registered; `sky-base.ts` imports no ground code (decision 3).
- Add `runtime-blend.ts` (decision 2) and export `applyWeatherState` / `wmoToWeatherState` from `gallery-scenery.ts` implementing decision 2's full-replace, per-dimension override contract (weather fields override weather baseline with additive breathing/drift; `tod`, `season`, `seed`/`archetype` override only when explicitly present; module-level `applyWeatherState` stores latest override and fans out to mounted instances without triggering lazy load while OFF; `null` clears back to runtime calendar/clock blending while keeping user-reseeded seed).
- `scenery-host.ts` exposes `mount({ host, t, reduced, onFallback })` returning `{ setActive(bool), reseed(), applyWeatherState(payload), dispose() }` with the caps, full visibility gating (including `:root[data-animation-paused]` / `"ws-page-visibility"` and `#bgal` `inert`/`hidden`/`data-away`/`data-session-hold`), and context-loss handling from decision 5.
- Add `gallery_scenery_asset.go`, the `page_routes.go` route, the `pages.go` field and assignment, and the `dashboard.tmpl` attribute, following the `board-audit` shape.
- Verification:
  - `npm run typecheck` and `npm run build` in `agents-plugin-tool/frontend/`; confirm `generated/gallery-scenery.mjs` appears with no `build.mjs` change.
  - Node unit tests (`*.test.ts`, run by `npm test`) for: daily seed from local `YYYYMMDD` is stable within a day and varies across days; each of the 7 archetypes resolves; runtime blend is continuous (no step discontinuity across ToD anchors/midnight wrap and across meteorological month/year boundaries for `seasonTint` RGB and `baseSnow`); `applyWeatherState` before mount, while OFF, across multiple mounts, partial weather-only payload preserving local-clock ToD and calendar season progression, full-replace semantics across consecutive calls (no stale field leak), and `null` reset preserving user-reseeded seed; ground registry register/lookup/duplicate/unknown-id; host lifecycle with a fake GL (zero rAF when `document.hidden`, `:root[data-animation-paused]` / `"ws-page-visibility"`, ancestor `#bgal[data-session-hold]` or `inert`, `.gal-plus` inactive, or reduced-motion; one static frame when reduced; `loseContext` on dispose).
  - A tracked Go test reads the module through `generatedAssetFrom` with a temp dev root (`frontend-typescript.md:69-75`, `generated_assets_test.go`) and checks the hashed name, the route, and the `dashboard.tmpl` attribute.
  - File-size check: every new `.ts` file under `frontend/src/scenery/` and `gallery-scenery.ts` is `< 40,960 B`.

### Phase 2: `.gal-plus` host, default-OFF toggle, scrim, i18n and browser verification

- In `gal-launch.js`, gate all scenery logic strictly on `host.classList && host.classList.contains("gal-plus")` (leaving non-`.gal-plus` hosts scenery-free). On `.gal-plus`, add the toggle pill and (when ON) the `🎲 새 하늘` pill in `.gl-scenery-bar` below `.gl-cards` inside `.gl-wrap`. Read and write `ws.gallery.scenery.v1`. Create `div.gl-scenery-bg`, `<canvas>`, `"ws-page-visibility"` listener, and the `.gal-plus` / ancestor `#bgal` / `IntersectionObserver` observers only when ON. Set `data-scenery` on `host` when active. Re-evaluate visibility in `reset()`; release GL and listeners/observers in `dispose()` and `pagehide`. The cached `import()` follows `cards-toolbar.js:37-48`. Keep `refresh()` free of scenery work.
- In `dashboard-gallery-launch.css`, add the stage layering (`z-index`, `pointer-events:none`, `border-radius: inherit`, drag dim for `.gl-scenery-bg` and `.gl-scenery-bar`), the scrim for `.gl-card` / `.gl-form` / `.gl-hint` under `[data-scenery]` in Dark and Light, and the pill styles.
- Add the toggle-on, toggle-off and reseed label keys to all 11 `wsi18n` tables next to `wsi18n/tables/*.json:2036-2043` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`). Run `go test ./internal/wsi18n/...` for key-parity checks.
- Extend `testdata/gallery-launch.test.cjs` (default OFF: no `import`, no canvas, no localStorage write; ON persists; failed `import()` leaves fallback; non-`.gal-plus` host creates no `.gl-scenery-bar` or `.gl-scenery-bg` even when `ws.gallery.scenery.v1 === "1"`; `:root[data-animation-paused]` / `"ws-page-visibility"` and `#bgal[data-session-hold]` pause via `setActive(false)` and `reset()` re-evaluates) and `testdata/gallery-launch.browser.cjs`.
- Playwright Chromium side-by-side verification (Dark and Light), comparing a result capture of `.gal-plus` (scenery ON) side by side against the approved `ai-docs/assets/mockups/261204/sky-base-meadow-v4/` visual reference and recording evidence:
  - OFF (default): 0 requests for `gallery-scenery-*.mjs`, 0 WebGL contexts.
  - ON: live WebGL2 canvas; launcher cards legible over bright cloud and dark twilight skies; drag wash visible (`data-bdrag`).
  - `🎲 새 하늘` swaps the seed and the archetype changes.
  - Hidden tab, cached hidden session iframe (`:root[data-animation-paused]` + `"ws-page-visibility"`), warm-swap `#bgal[data-session-hold]`/`inert`, and a non-active gallery page: frames stop (0 FPS); returning resumes.
  - Toggling OFF: canvas removed and context lost (context count back to 0).
  - `prefers-reduced-motion: reduce`: one static frame, no continuous `requestAnimationFrame`.
  - `webglcontextlost` and WebGL2-unavailable: fallback, no uncaught errors.
- Final gates: `go test -race ./internal/wsdashboard/... ./internal/wsi18n/...`, `GOOS=windows go vet ./...` (from `agents-plugin-tool/`), `npm run verify`, and the size check on every touched/new covered source file (`.go`, `.ts`, `.js`, `.cjs`, `.css` `< 40,960 B`; `.tmpl` and `.json` excluded by `git_merge_size.go#L69`; confirm `cards-gallery.js` and `dashboard-gallery.css` have no diff).
- Result must restate the T0 proof from decision 6 against the actual diff.
