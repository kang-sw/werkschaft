---
title: "고정 갤러리(+) 하단 프로스트 글래스 4열 테라스 독 UI 개편"
related:
  261204-feat-pinned-gallery-new-page-3d-terrace-window: "3D alpine terrace scenery backdrop on .gal-plus (done; supersedes (2280)=a pill placement and no-blur fallback)"
  261203-feat-companion-weather-season-backdrop: "weather/solar bridge and Appearance hint integration on .gal-plus (done)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: edd57afc3a0f9a16
sage-review-completeness-reviewed: edd57afc3a0f9a16
completed: 2026-12-05
---

# Pinned Gallery (`+`) Launcher Terrace Dock UI Redesign

## Background

With the 3D alpine terrace scenery (`261204-feat-pinned-gallery-new-page-3d-terrace-window`) and live weather/solar backdrop integration (`261203-feat-companion-weather-season-backdrop`) now live on the `.gal-plus` Pinned Gallery new-tab launcher, the legacy dark-background launcher UI (`agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js`, `dashboard-gallery-launch.css`) clashes severely with the open terrace canvas:

1. **Structural 3+1 asymmetry:** `dashboard-gallery-launch.css` sets the wrapper to `width: min(100%, 560px)` and the grid to `repeat(auto-fit, minmax(150px, 1fr))` with `10px` gaps: four available tools form `3+1` when the wrapper reaches 470–560px, but narrower wrappers can form `2×2`; Global currently hides the session-only terminal (agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-launch.css#L6-L15; agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js#L414-L414).
2. **Opaque dark bricks blocking the central vista:** Theme-dependent cards with 86% tonal scrim (90% in Light) and elevated shadows (agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-launch.css#L89-L92) sit directly over the snow-capped mountain peak and lake center, while narrow card widths trigger awkward 1-character Korean wraps (`"여기 / 에 고정"`).
3. **Stacked bottom controls and hints:** Even when the user has zero saved presets, the launcher renders theme-dependent controls and hint surfaces for scenery controls (agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-launch.css#L89-L100) (`풍경 끄기`, `새 하늘`), `저장된 프리셋`, `+ 프리셋 저장`, a wide empty-preset hint bar, and a resting drag-to-pin hint pill across the alpine lake.
4. **Mixed visual hierarchy:** Secondary background controls (`풍경 끄기`, `새 하늘`, Appearance weather hint) sit centrally between primary card actions and presets instead of staying tucked quietly in a corner.

## Approved Visual Reference

- **Interactive HTML Mockup (approved by owner `(2314)=ok`):** `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html` (with `styles.css`, `app.js`, `mock-api.js`, merged to `develop` at `3cf9449fa14586b02ffd6226d4949132a87bacc8`).
- The mockup was verified across 24 states (`2 themes × 3 widths × 4 backdrops`) in headless Chromium with zero console errors, zero truncated/wrapped card labels, zero dock/chip overlaps, and AA glass contrast (`≥ 7.4:1` primary / `≥ 5.2:1` secondary).
- Verification MUST capture live Chromium screenshots across Dark and Light themes (wide, `680px` medium, `460px` narrow `2×2`, `#conv-plus`, scenery ON & OFF, `현재 세션` vs `전역` scope, and active pointer-drag highlight) and compare them side by side against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.

## Decisions

### 1. Bottom Frosted-Glass 4-Column Single-Row Terrace Dock (`(2296)=a`, `(2314)=ok`, `(2317)`, `(2319)`, `(2320)`, `(2322)`, `(2323)`)
- **Decision:** Replace the centered opaque 3+1 brick grid with a bottom-anchored translucent frosted-glass **4-column single-row slim dock** (`max-width: 720px`) that leaves the central 3D snow-mountain and alpine lake panorama unobstructed:
  - **Symmetrical 4-column row, variable-count generalization, and container-query `2×2` step-down (`(2317)`, `(2322)`):** Render `터미널`, `파일`, `웹`, `메모장` as 4 equal columns on desktop and medium panes (`≥ 520px` pane width via CSS container query on `.gal-plus`). Generalize for callers with fewer or more visible tiles (filtered tools via `toolReady`, `WsGalLaunch.register` extensions, or custom `o.tools` callers such as `weather.browser.cjs`): at `≥ 520px` use `repeat(var(--gl-cols, 4), minmax(0, 1fr))` with `--gl-cols = Math.max(1, Math.min(visibleCount, 4))`; below `520px` step down cleanly to `repeat(var(--gl-cols-narrow, 2), minmax(0, 1fr))` with `--gl-cols-narrow = Math.max(1, Math.min(visibleCount, 2))` (`2×2` for 4 cards, 1 column for 1 card, 2 columns for 2–3 cards) — **never `3+1`**. `visibleCount` counts every rendered tile including the dimmed Global `터미널` slot (`(2322)`), so Global keeps 4 equal columns whenever `터미널` is available in Session scope.
  - **Two-layer frosted-glass legibility (supersedes `261204 (2280)=a` no-blur fallback; `(2320)`, `(2323)`):** Use `backdrop-filter: blur(...) saturate(...) brightness(...)` plus an adaptive `--wb-card` tonal wash, subtle top highlight sheen, and crisp label legibility across bright snow/sky, warm dusk, night starlight, and both Dark and Light themes. Use concentric corner nesting (`16px` outer dock container, `10px` inner card tiles, per approved mockup v1 `(2314)=ok`). Carry forward `261204`'s idle-CPU discipline: omit `will-change` layer thrash, keep blur radius modest per mockup v1, ensure zero blur/rAF work when scenery is OFF or hidden, and benchmark active-scenery `backdrop-filter` ON vs blur-off on the same build, recording both numbers in `### Result` (`(2323)`).
  - **Scenery-OFF fallback:** When scenery is disabled (`풍경 끄기`), transition smoothly onto Werkschaft's canonical solid tonal surface (`--wb-bg` / `--wb-card`) and center the dock vertically with solid card styling.
  - **Integrated Scope Segmented Pill (`현재 세션 | 전역`):** Tuck the `현재 세션 | 전역` segmented toggle cleanly into a slim top header lip attached to the dock alongside a short single-line scope note (`이 세션에만 고정` / `모든 세션에서 보임`).
  - **Global-scope `터미널` slot preservation (`(2314)=ok`, `(2319)`, `(2322)`):** In `전역` scope, whenever `터미널` would be ready in Session scope (e.g. `onTerm` / `tool.ready()` available; omitting it when terminal is unavailable in Session scope such as LAN viewers so Session and Global tile counts stay consistent), keep the `터미널` tile visible as a dimmed 4th slot badged `세션 전용` using `aria-disabled="true"` and `data-session-only=""` (NOT the HTML `disabled` attribute, which suppresses click events) so clicking/activating it still fires the handler to display the session-only toast without launching. Count this visible dimmed tile in `visibleCount` for `--gl-cols`/`--gl-cols-narrow`, while excluding `data-session-only` / `aria-disabled="true"` tiles from `[data-launch]` availability and from `focus()` initial focus selection (so `focus()` selects the first enabled tool).
  - **Stable hover affordance & zero awkward wraps:** Hovering an enabled card elevates the tile subtly (`2px`), adds a soft icon glow and corner `+` cue, and swaps the concise single-line sub-label without altering element height or causing layout shift. Eliminate multi-line wrapping on short Korean card titles/sub-labels.
- **Rejected alternatives:**
  - Option B (centered 4-column glass tiles) and Option C (centered 2×2 glass cards) — continue to obscure the central mountain/lake panorama.
  - Hiding `터미널` completely in `전역` scope — breaks 4-column symmetry whenever the user switches scopes.
  - Hard-coding a fixed 4-column track when fewer than 4 tools are visible — leaves dead empty tracks for single-card or filtered callers (`weather.browser.cjs`, LAN viewers without terminal).
  - Setting the HTML `disabled` attribute on the Global `터미널` button — swallows pointer clicks and prevents showing the session-only toast.

### 2. Bottom-Right Subtle Scenery Micro-Chip & Weather Hint Integration (`(2296)=a`, `(2314)=ok`, `(2320)`)
- **Decision:** Move scenery utility controls (`새 하늘`, `풍경 끄기`/`풍경 활성화` toggle, and the `261203` subtle `날씨·외관` Appearance settings trigger) out of the center stack (superseding `261204 (2280)=a` pill placement below `.gl-cards` inside `.gl-wrap`) into a quiet **bottom-right frosted micro-chip** (`~0.72` resting opacity, `1.0` on hover):
  - On wide panes (`≥ 1200px` or when scenery is OFF), anchor the micro-chip in the bottom-right corner; on narrower panes (`< 1200px` with scenery ON), seat it cleanly just above the dock's right edge so it never overlaps the 4 launcher cards.
  - Preserve `gal-launch-weather.js` lazy-load safety (zero external provider requests when `dashboard.weather_enabled` is OFF; the visible active scenery bridge still fetches the local `/api/weather/state?tz=...` endpoint to discover disabled/unset state (agents-plugin-tool/internal/wsdashboard/assets/gal-launch-weather.js#L55-L65; agents-plugin-tool/internal/wsdashboard/weather_routes.go#L56-L79)) and wire the micro-chip's Appearance/Weather icon to the existing Settings → Appearance anchor navigation from `261203` (`.gl-weather-hint` is a link to `/settings?section=appearance#settings-weather-card`, not a popover; agents-plugin-tool/internal/wsdashboard/assets/gal-launch-weather.js#L48-L53).
  - Reuse existing localized scenery toggle strings (`풍경 끄기` / `풍경 활성화` or verified live i18n keys) so 11-locale translations remain consistent.

### 3. Remove Saved Presets & Resting Drag-Hint Pill from Default Launcher (`(2297)=a`, `(2314)=ok`, `(2315)`, `(2318)`)
- **Decision:** Remove the `저장된 프리셋` section (title pill, `+ 프리셋 저장` button, empty-preset hint bar, preset card list) and the resting `"카드를 여기로 드래그해 고정"` dark pill from the default `.gal-plus` launcher DOM:
  - **Active pointer-drag-only drop highlight (`(2315)`):** Keep drag-to-pin fully functional on `.gal-plus` using the existing pointer-driven card-drag CSS signals — `:root[data-bdrag]` (set/cleared in `cards-drag.js#L292`, `#L327`) and `.gal-plus.drop` (toggled by `markDrop` in `cards-gallery.js#L818-L823`) — NOT HTML5 `dragenter`/`dragover`/`dragleave`/`drop` events (which never fire for pointer-driven card drags). At rest, suppress the legacy `2px dashed` border from `dashboard-gallery.css#L161-L164` via `dashboard-gallery-launch.css` overrides on `.gal-plus[data-launch]` / `.gal-plus[data-scenery]` (leaving `dashboard-gallery.css` intact for non-launcher fallback). While `:root[data-bdrag]` is active, dim the dock/chip and show subtle drop readiness; when `.gal-plus.drop` is active (pointer over the drop target), display the full perimeter dashed frosted-glass rim and centered soft drop prompt, clearing automatically when `data-bdrag` and `.drop` clear on release or cancel.
  - **Delete preset UI rendering from `gal-launch.js` with T0 hook & backend preservation (`(2318)`):** Delete the preset UI DOM construction/handlers (`renderPresets`, `setPresetForm`, preset form/list rows) from `gal-launch.js` entirely — freeing headroom well below the `40,960 B` asset cap without splitting into a new script part — while preserving `isGlobalEnabled(o)` acceptance of preset options (`onPresetLaunch`, `onSavePreset`, `onRemovePreset`, `presets`) and keeping `setGlobalState({presets})` a harmless no-op. Do NOT delete any backend preset API routes (`/api/gallery/global-panels` `preset_add`/`preset_remove`), `cards-gallery-global.js` preset readers/writers/callbacks, or persisted user preset data in `wsmeta` / `global-panels.json`, so future opt-in preset UI can be designed cleanly with zero data migration or downgrade breakage.
- **Rejected alternatives:**
  - Wiring HTML5 `dragenter`/`dragover`/`dragleave`/`drop` listeners — card drags in Werkschaft are pointer-driven (`cards-drag.js`) and never dispatch HTML5 DnD events onto `.gal-plus`.
  - Gating preset UI behind `isPlus` inside `gal-launch.js` — `gal-launch.js` is already `40,650 B` (310 B under the `40,960 B` cap), so retaining dead preset UI code alongside the new Terrace Dock would exceed the cap and force a new asset file (`pages.go#L714`).

### 4. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent.** Pure `.gal-plus` dashboard UI/CSS/DOM redesign. No config schema, HTTP API, MCP tool, WebGL scenery contract, or persisted user data format changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft tonal surfaces, `--wb-*` tokens, Dark/Light parity, borderless elevation)
  - `ai-docs/manuals/testing.md` (event-driven waits, CI-aware bounded timeouts)
  - `ai-docs/manuals/performance.md` (zero extra file I/O, keep idle `.gal-plus` frame-free / quiescent when scenery is paused or off, no layout thrashing)
  - `ai-docs/manuals/release-compatibility.md` (confirm zero backend/config/preset storage regressions)
- **File size & hygiene:** Keep every non-exempt source file strictly under `40,960 B` (`40 KiB`), LF-only. Never edit `.gitattributes`. Avoid touching unrelated `cards-gallery.js` or `dashboard-gallery.css` unless strictly needed for `.gal-plus` container sizing (suppress the resting `.gal-plus` dashed border and declare `container-type: inline-size` in `dashboard-gallery-launch.css`).
- **Shared launcher caller preservation (`(2316)`):** `#conv-plus` (Conversation new-tab launcher, `cards-convo-strip.js#L241-L250`) is also a `.gal-plus` host (typically `< 520px`, stepping down to `2×2`); preserve `#conv-plus` and `#conv-plus > .gl-wrap` full-viewport height (`≥ 95%` of conversation viewport, per `5373c9cd` and `TestConvoCrossZoneBrowser`) and preserve custom `o.tools` callers (`weather.browser.cjs`).
- **i18n completeness:** Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for any new dock/scope/session-only/drag-drop strings, and remove the 14 orphaned preset/hint keys (`js.pins.launch.presets`, `js.pins.launch.presets.empty`, `js.pins.launch.preset.{add,cancel,file_abs,file_ph,kind,kind.file,kind.folder,kind.url,label_ph,remove,save}`, `js.pins.launch.hint`) once preset UI rendering is deleted from `gal-launch.js` (keeping `js.pins.drop`, which is shared by `cards-convo-strip.js` and `cards-gallery.js`), ensuring `go test ./internal/wsi18n/...` (`TestEveryEnglishKeyIsUsed` & `TestEveryUsedKeyIsInTheEnglishTable`) passes cleanly.
- **Weather, 3D scenery & idle-CPU preservation:** Preserve `261203` (`gal-launch-weather.js`, `TestWeatherBrowser`, `testdata/weather.browser.cjs`) and `261204` 3D terrace WebGL rendering, updating any CSS selector hooks (e.g. `.gl-scenery-bar` / weather hint slot) cleanly across both production JS and browser tests. Carry forward `261204`'s idle-CPU discipline: zero blur/rAF when scenery is OFF or hidden, no `will-change` layer thrash, and verify compositing/idle-CPU overhead with `backdrop-filter` over the active WebGL canvas.

- **Verified source inventory (2026-12-05):** `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js#L1-L760` is 40,650 B (only 310 B below the cap); `agents-plugin-tool/internal/wsdashboard/assets/gal-launch-weather.js#L1-L91` is 5,080 B; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-launch.css#L1-L105` is 14,017 B.
- **Verified hook/test inventory:** `gal-launch.js#L11-L23` constructs `.gl-scenery-bar`, `.gl-scenery-toggle`, `.gl-scenery-reseed` and passes the bar to `WsGalLaunchWeather.attach`; the bridge appends `.gl-weather-hint`. Paths in this sentence are under `agents-plugin-tool/internal/wsdashboard/assets/`. Existing acceptance entry points are `agents-plugin-tool/internal/wsdashboard/gallery_browser_test.go#L191-L215` (`TestGalleryLaunchBrowser`, running `testdata/gallery-launch.browser.cjs`) and `agents-plugin-tool/internal/wsdashboard/weather_browser_test.go#L31-L31` (`TestWeatherBrowser`, running `testdata/weather.browser.cjs`). The latter script directly depends on `.gl-scenery-bar .gl-weather-hint` and bar drag pointer suppression at lines 100 and 107; `testdata/gallery-launch.browser.cjs#L367-L425` checks toggle, reseed, canvas, scrim and non-gallery gating. Node scenery/weather coverage is in `testdata/gallery-launch.test.cjs#L588-L698`. Keep these selector consumers synchronized.
- **Verified T0 preservation surface:** `agents-plugin-tool/internal/wsdashboard/global_panels.go#L33-L33` declares `/api/gallery/global-panels`; lines 891–895 dispatch GET/POST, lines 958–962 dispatch `preset_add`/`preset_remove`, lines 327–341 load the wsmeta snapshot or `<dir>/global-panels.json`, and lines 468–478 retain preset raw fields. `agents-plugin-tool/internal/wsmeta/store.go#L626-L626` declares `global_launch_presets`; `snapshot.go#L570-L577` reads it and `global_panels.go#L174-L195` writes/deletes rows (last two paths under `internal/wsmeta/`). `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js#L268-L281` reads/writes the endpoint and lines 688–694 supply preset callbacks. Presets are stored data, not a dedicated dashboard config key; scenery preference remains the separate `ws.gallery.scenery.v1` localStorage key (`assets/gal-launch.js#L17-L17`). UI removal must leave these readers, writers, callbacks and formats intact in both version directions.
- **Verified i18n inventory:** All 11 declared locale files exist. Reuse `js.pins.launch.target`, `.target.session`, `.target.global`, `.term`, `.files`, `.web`, `.scratchpad`, their `.desc` keys, `.scenery.on`, `.scenery.off`, `.scenery.reseed` (all prefixes `js.pins.launch`), and `js.weather.hint`. Preserve `js.pins.drop`: other production callers are `assets/cards-convo-strip.js#L241-L241` and `assets/cards-gallery.js#L398-L398`, `#L611-L611` under `agents-plugin-tool/internal/wsdashboard/`. Exact preset-only candidates are `js.pins.launch.presets`, `js.pins.launch.presets.empty`, and `js.pins.launch.preset.{add,cancel,file_abs,file_ph,kind,kind.file,kind.folder,kind.url,label_ph,remove,save}`; `js.pins.launch.hint` is also launcher-only. An exact quoted-key search of production Go/JS/TS/templates under `agents-plugin-tool/` found these candidates only in `assets/gal-launch.js` (lines 125–127, 298–330, 362, 605, 648–649). Remove a candidate from every locale only if its production use actually disappears, including non-`.gal-plus` callers sharing this module. New scope-note, session-only badge/toast and hover wording has no settled key names in this ticket; select keys during implementation and add only keys actually used across all 11 tables. `agents-plugin-tool/internal/wsi18n/keys_test.go#L212-L230` contains the two named usage checks.

## Prior Decisions

- 261204-feat-pinned-gallery-new-page-3d-terrace-window (2026-12-05, Result): "default-OFF ws.gallery.scenery.v1" — bearing: constrains (its `(2280)=a` pill placement below `.gl-cards` and no-blur fallback are explicitly superseded by `(2296)=a` and `(2314)=ok`; idle-CPU discipline retained)
- 261203-feat-companion-weather-season-backdrop (2026-12-05, Result): "optional sunriseHour, sunsetHour, and utcOffsetMin" — bearing: constrains
- 0459e7e7 (2026-12-05, commit): "A transient launcher never persists an empty tab" — bearing: constrains
- 3cf9449f (2026-12-05, commit): "Art Lead interactive mockup v1 for gallery-launch-dock" — bearing: supports
- 5373c9cd (2026-12-05, commit): "Scoped launcher height rules to the conversation #conv-plus panel" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three launcher assets, 11 locale tables and existing tests |
| scope.surface | cross-module | Shared launcher, weather bridge, gallery host, i18n |
| scope.new_public_symbol | no | Existing WsGalLaunch and WsGalLaunchWeather APIs reused |
| scope.new_type_contract | no | DOM/CSS redesign preserves API and storage contracts |
| scope.test_surface | existing | gallery-launch.test.cjs, gallery-launch.browser.cjs, gallery-global-panels.browser.cjs, convo-cross-zone.browser.cjs, weather.browser.cjs |
| complexity.reuse_points | confirmed | Read attachSc, WsGalLaunchWeather.attach, target and preset construction |
| complexity.side_effect_risk | moderate | Launcher also serves Conversation and custom callers |
| risk.correctness | moderate | Drag lifecycle, scope filtering and asynchronous weather teardown |
| risk.fit | moderate | Responsive glass layout must match approved mockup across themes |
| risk.test | moderate | Existing tests assert removed preset DOM and relocated selectors |
| risk.security_or_contract | moderate | Preserve authenticated preset endpoint, storage and global capability checks |

## Phases

### Phase 1: Terrace Dock Layout, Bottom-Right Scenery Micro-Chip, Preset/Resting-Pill Removal & Verification

Implement the approved Terrace Dock UI across `gal-launch.js`, `gal-launch-weather.js`, and `dashboard-gallery-launch.css`, update 11-locale i18n and existing JS/Go/Chromium tests, and verify visual fidelity side by side against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.

- **Scope:**
  - Refactor `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` and `dashboard-gallery-launch.css`:
    - Render the bottom-anchored frosted-glass 4-column single-row dock (`max-width: 720px`) with variable-count generalization (`--gl-cols = Math.max(1, Math.min(visibleCount, 4))` at `≥ 520px`), container-query step-down below `520px` pane width (`--gl-cols-narrow = Math.max(1, Math.min(visibleCount, 2))` — `2×2` for 4 cards, never `3+1`), and centered solid `--wb-card` presentation when scenery is OFF. Preserve `#conv-plus` and `#conv-plus > .gl-wrap` full-viewport height (`≥ 95%`, per `5373c9cd`).
    - Integrate the `현재 세션 | 전역` segmented toggle and concise scope note into the dock's slim top header lip.
    - Keep `터미널` visible as a dimmed `세션 전용` 4th tile in `전역` scope (when `터미널` is ready in Session scope; omit when unavailable in Session scope) using `aria-disabled="true"` and `data-session-only=""` (not HTML `disabled`) so clicking it displays the session-only toast without launching; include it in `visibleCount` for `--gl-cols`/`--gl-cols-narrow` while excluding it from `[data-launch]` availability and `focus()` initial selection.
    - Move `새 하늘`, `풍경 끄기`/`풍경 활성화`, and the `261203` Appearance/Weather hint trigger (`gal-launch-weather.js`) into the bottom-right subtle frosted micro-chip (seated above the dock's right edge below `1200px` with scenery ON so zero overlap occurs).
    - Delete the `저장된 프리셋` UI rendering code and resting drag-hint dark pill from `gal-launch.js` (keeping `gal-launch.js` well under `40,960 B` while keeping `isGlobalEnabled(o)` preset option acceptance, `setGlobalState({presets})` no-op handling, `cards-gallery-global.js` preset callbacks, and backend preset endpoints/storage 100% T0-intact).
    - Keep pointer-driven drag-to-pin functional on `.gal-plus`: suppress the legacy resting `2px dashed` border (`dashboard-gallery.css#L161-L164`) via `dashboard-gallery-launch.css` at rest, dim the dock/chip under `:root[data-bdrag]`, and display the frosted perimeter dashed rim and centered drop prompt under `.gal-plus.drop` (clearing automatically when `data-bdrag` and `.drop` clear on release/cancel).
    - Ensure smooth zero-shift card hover micro-interactions, WCAG AA legibility across Dark & Light themes over sunlit, dusk, night, and solid backdrops, and `261204` idle-CPU quiescence when scenery is OFF/hidden.
  - Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (adding needed dock/scope/session-only/drag strings and removing the 14 orphaned preset/hint keys while keeping `js.pins.drop`).
  - Update unit & browser tests (`testdata/gallery-launch.test.cjs`, `testdata/gallery-launch.browser.cjs`, `testdata/gallery-global-panels.browser.cjs`, `testdata/convo-cross-zone.browser.cjs`, `testdata/weather.browser.cjs`, and their Go test wrappers) to cover:
    - 4-column single row on wide & `680px` panes, symmetrical `2×2` at `460px` (never `3+1`), plus `< 4` / single-card custom `o.tools` callers (`weather.browser.cjs`, filtered tools).
    - Zero truncated/wrapped card labels and zero dock/scenery-chip overlap across widths in `ko`, `en`, and `de` (`(2321)`).
    - Absence of `저장된 프리셋` UI and resting drag-hint pill/border at rest; appearance of glass drop highlight during active pointer drag (`:root[data-bdrag]` / `.gal-plus.drop`) and clean removal on release/cancel.
    - `TestGalleryGlobalPanelsBrowser` (`testdata/gallery-global-panels.browser.cjs`): replace `.gal-plus` preset DOM checks with direct `/api/gallery/global-panels` (`preset_add`, `preset_remove`, SSE multi-tab sync, reload) checks, proving T0 preset persistence & `cards-gallery-global.js` compatibility without rendered launcher preset UI.
    - `TestConvoCrossZoneBrowser` (`testdata/convo-cross-zone.browser.cjs`): verify `#conv-plus` / `#conv-plus > .gl-wrap` span `≥ 95%` of the conversation viewport and render cleanly at narrow `< 520px` `2×2` width (with screenshot capture).
    - `현재 세션 | 전역` scope switching, dimmed `터미널` (`aria-disabled="true"`, `세션 전용` toast on click, skipped by `focus()`), `setGlobalState({presets})` / preset callbacks harmlessly accepted, web URL popover, and `261203` weather/Appearance hint integration with zero external provider requests when weather is OFF (local state reads remain necessary; agents-plugin-tool/internal/wsdashboard/assets/gal-launch-weather.js#L55-L65).
- **Verification:**
  - `node --test agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs`
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsi18n/...`
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'GalleryLaunch|GalleryGlobalPanels|ConvoCrossZone|Weather|Launch|PageAssets|DashboardAssets'`
  - Playwright Chromium browser tests (`TestGalleryLaunchBrowser`, `TestGalleryGlobalPanelsBrowser`, `TestConvoCrossZoneBrowser`, `TestWeatherBrowser` + Terrace Dock acceptance coverage across Dark & Light, wide/`680px`/`460px`, `#conv-plus`, scenery ON/OFF, `ko`/`en`/`de` localized layout no-wrap/no-overlap checks, active pointer-drag `:root[data-bdrag]`/`.gal-plus.drop` highlight, and idle-CPU quiescence + active-scenery `backdrop-filter` ON vs blur-off comparison recorded in `### Result`) with side-by-side screenshot comparison against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.
  - `GOOS=windows go -C agents-plugin-tool vet ./...` and file-size (`< 40,960 B`) / LF-only verification.

### Result (17897d369) - 2026-12-05

- **Landed:**
  - Redesigned the `.gal-plus` Pinned Gallery and `#conv-plus` Conversation launcher into the bottom-anchored frosted-glass 4-column single-row Terrace Dock (`max-width: 720px`) across `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` (`30,754 B`), `gal-launch-weather.js` (`5,145 B`), and `dashboard-gallery-launch.css` (`13,713 B`), using canonical `--wb-*` tokens only (zero hex/`rgb()`/`hsl()` literals, zero `will-change`, zero infinite animations).
  - Implemented variable-count column generalization (`--gl-cols = Math.max(1, Math.min(visibleCount, 4))` at `>= 520px`, stepping down via `@container gl-launch (max-width: 519px)` to `--gl-cols-narrow = Math.max(1, Math.min(visibleCount, 2))` — `2×2` for 4 cards, never `3+1`) and solid centered `--wb-card` presentation when scenery is OFF. Preserved `#conv-plus` and `#conv-plus > .gl-wrap` full-viewport height (`>= 95%`).
  - Integrated the `현재 세션 | 전역` segmented toggle and single-line scope note into the dock's top lip; preserved `터미널` in `전역` scope (when ready in Session) as a dimmed 4th slot (`aria-disabled="true"`, `data-session-only=""`, no HTML `disabled`) showing the session-only toast on click while excluded from `[data-launch]` and `focus()` initial focus.
  - Relocated scenery controls (`풍경 끄기`/`풍경 활성화`, `새 하늘`, and the `261203` Appearance/Weather link) into the bottom-right subtle frosted micro-chip (`0.72` resting opacity, `1.0` on hover) with hairline dividers; added a scenery-scoped `ResizeObserver` (`data-chip-above`) in `gal-launch.js` so widths `< 1200px` and verbose locales whose micro-chip exceeds the right gutter (e.g. `de` at `1240px`) lift cleanly above the dock's right edge with zero overlap.
  - Deleted saved-preset UI rendering and the resting drag-hint pill/border from `gal-launch.js` while keeping T0 preset options, `setGlobalState({presets})` no-op, `cards-gallery-global.js` callbacks, and backend `/api/gallery/global-panels` + `wsmeta` storage untouched. Kept pointer-driven drag-to-pin active via `:root[data-bdrag]` (dimming dock/chip) and `.gal-plus.drop` (frosted dashed perimeter rim + centered drop prompt).
  - Updated all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (added scope-note, session-only badge/toast, and hover keys; removed the 14 orphaned preset/hint keys while retaining `js.pins.drop`).
  - Updated unit and Chromium acceptance tests (`gallery-launch.test.cjs`, `gallery-launch.browser.cjs`, `gallery-dock.browser.cjs`, `gallery-global-panels.browser.cjs`, `convo-cross-zone.browser.cjs`, `weather.browser.cjs`).
- **Active-scenery `backdrop-filter` ON vs OFF benchmark & idle quiescence (`TestGalleryLaunchBrowser`):**
  - Matched-build 1s active WebGL2 window (`en`, Dark, `680px`, Day, `reducedMotion: no-preference`, software Chromium):
    - `backdrop-filter` ON: `wallSeconds: 1.126s`, `taskSeconds: 1.115s`, `frames: 2`
    - `backdrop-filter` OFF (`none`): `wallSeconds: 1.103s`, `taskSeconds: 1.101s`, `frames: 2` (`+0.014s` / `+1.3%` task delta)
  - Settled scenery-OFF state: `canvas` count `0`, `sceneryRafCalls: 0`, `offCallbacks: 0`, computed `backdrop-filter: none`.
- **Visual comparison vs `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`:**
  - Side-by-side Chromium screenshot inspection across Dark & Light themes, `1240px` / `680px` / `460px` (`2×2`), Day / Dusk / Night / OFF, `현재 세션` vs `전역` scope, active pointer-drag highlight, `en`/`de` `1240px`, and `#conv-plus` (`460px`): **match** (concentric 16px/10px glass geometry, open central panorama, crisp Dark/Light frosted contrast, zero wrapped/truncated labels, zero dock/chip overlap).
- **Verification:**
  - `node --test agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs` — PASS (32/32)
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsi18n/...` — PASS
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'GalleryLaunch|GalleryGlobalPanels|ConvoCrossZone|Weather|Launch|PageAssets|DashboardAssets'` — PASS
  - `go -C agents-plugin-tool test -v -count=1 ./internal/wsdashboard -run '^(TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestCSSClassesDoNotCollideAcrossModules|TestGallerySceneryAsset|TestConvoGalleryAssets)$'` — PASS
  - `WS_PLAYWRIGHT_MODULE=... go -C agents-plugin-tool test -v -count=1 ./internal/wsdashboard -run '^TestGalleryLaunchBrowser$'` — PASS (`178.99s`; 72 `lang × theme × width × bg` states, scopes, filtered tools, hover, idle/blur benchmark, wide/narrow/mobile/drag flows)
  - `WS_PLAYWRIGHT_MODULE=... go -C agents-plugin-tool test -v -count=1 ./internal/wsdashboard -run '^TestConvoCrossZoneBrowser$'` — PASS (`6.99s`; `#conv-plus` full height + `2×2` at `460px`)
  - `WS_PLAYWRIGHT_MODULE=... go -C agents-plugin-tool test -v -count=1 ./internal/wsdashboard -run '^(TestGalleryGlobalPanelsBrowser|TestWeatherBrowser)$'` — PASS (`26.66s` / `26.74s`)
  - `GOOS=windows go -C agents-plugin-tool vet ./...` — PASS
  - Size & hygiene check: all non-exempt touched files `< 40,960 B`, LF-only, zero `time.Sleep`, zero 0B `ai-docs/.plans/`.
  - Independent `code-review-lite:medium`: clean (0 Critical, 0 Important, 0 Minor).
- **Decisions & forward notes:**
  - Scenery-scoped `ResizeObserver` (`data-chip-above`) was added in `gal-launch.js` after live `de` `1240px` testing caught the localized micro-chip (`305px`) overflowing the `244px` right gutter.
  - Pre-existing out-of-scope observation: `agents-plugin-tool/internal/wswhiteboard/assets/rail.js#L128` calls `observeLayoutTargets()` (`ro.disconnect(); ro.observe(...)`) inside `readPanels()`, creating an every-frame `ResizeObserver -> reflow -> kick` loop on `#bcol`; the isolated probe harness calls `window.wbRail?.off?.()` when hiding `#bcol`, and the pre-existing whiteboard loop is reported to the lead for separate follow-up.
