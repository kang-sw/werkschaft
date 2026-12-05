---
title: "고정 갤러리(+) 하단 프로스트 글래스 4열 테라스 독 UI 개편"
---

# Pinned Gallery (`+`) Launcher Terrace Dock UI Redesign

## Background

With the 3D alpine terrace scenery (`261204-feat-pinned-gallery-new-page-3d-terrace-window`) and live weather/solar backdrop integration (`261203-feat-companion-weather-season-backdrop`) now live on the `.gal-plus` Pinned Gallery new-tab launcher, the legacy dark-background launcher UI (`agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js`, `dashboard-gallery-launch.css`) clashes severely with the open terrace canvas:

1. **Structural 3+1 asymmetry:** `dashboard-gallery-launch.css` constrains the grid to `max-width: 560px` with `minmax(150px, 1fr)` columns and `10px` gaps, forcing the 4th built-in card (`메모장`) onto an orphaned second row (`3+1`) at every desktop width.
2. **Opaque dark bricks blocking the central vista:** Heavy solid dark cards and strong drop shadows sit directly over the snow-capped mountain peak and lake center, while narrow card widths trigger awkward 1-character Korean wraps (`"여기 / 에 고정"`).
3. **Six stacked bottom dark pills:** Even when the user has zero saved presets, the launcher renders stacked opaque dark pills for scenery controls (`풍경 끄기`, `새 하늘`), `저장된 프리셋`, `+ 프리셋 저장`, a wide empty-preset hint bar, and a resting drag-to-pin hint pill across the alpine lake.
4. **Mixed visual hierarchy:** Secondary background controls (`풍경 끄기`, `새 하늘`, Appearance weather hint) sit centrally between primary card actions and presets instead of staying tucked quietly in a corner.

## Approved Visual Reference

- **Interactive HTML Mockup (approved by owner `(2314)=ok`):** `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html` (with `styles.css`, `app.js`, `mock-api.js`, merged to `develop` at `3cf9449fa14586b02ffd6226d4949132a87bacc8`).
- The mockup was verified across 24 states (`2 themes × 3 widths × 4 backdrops`) in headless Chromium with zero console errors, zero truncated/wrapped card labels, zero dock/chip overlaps, and AA glass contrast (`≥ 7.4:1` primary / `≥ 5.2:1` secondary).
- Verification MUST capture live Chromium screenshots across Dark and Light themes (wide, `680px` medium, `460px` narrow `2×2`, scenery ON & OFF, `현재 세션` vs `전역` scope, and active drag-over highlight) and compare them side by side against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.

## Decisions

### 1. Bottom Frosted-Glass 4-Column Single-Row Terrace Dock (`(2296)=a`, `(2314)=ok`)
- **Decision:** Replace the centered opaque 3+1 brick grid with a bottom-anchored translucent frosted-glass **4-column single-row slim dock** (`max-width: 720px`) that leaves the central 3D snow-mountain and alpine lake panorama unobstructed:
  - **Symmetrical 4-column row & container-query `2×2` step-down:** Render `터미널`, `파일`, `웹`, `메모장` as 4 equal columns on desktop and medium panes (`≥ 520px` pane width via CSS container query on `.gal-plus`). Below `520px` pane width, step down cleanly to a symmetrical `2×2` grid — **never `3+1`**.
  - **Two-layer frosted-glass legibility:** Use `backdrop-filter: blur(...) saturate(...) brightness(...)` plus an adaptive `--wb-card` tonal wash, subtle top highlight sheen, and crisp label legibility across bright snow/sky, warm dusk, night starlight, and both Dark and Light themes. Use concentric corner nesting (`16px` outer dock container, `10px` inner card tiles, per approved mockup v1 `(2314)=ok`).
  - **Scenery-OFF fallback:** When scenery is disabled (`풍경 끄기`), transition smoothly onto Werkschaft's canonical solid tonal surface (`--wb-bg` / `--wb-card`) and center the dock vertically with solid card styling.
  - **Integrated Scope Segmented Pill (`현재 세션 | 전역`):** Tuck the `현재 세션 | 전역` segmented toggle cleanly into a slim top header lip attached to the dock alongside a short single-line scope note (`이 세션에만 고정` / `모든 세션에서 보임`).
  - **Global-scope `터미널` slot preservation (approved in mockup v1 `(2314)=ok`):** In `전역` scope, keep the `터미널` tile visible as a dimmed/disabled 4th slot (badged `세션 전용` and showing the session-only toast on click) so the 4-column dock maintains visual balance rather than collapsing to an asymmetric 3-column bar.
  - **Stable hover affordance & zero awkward wraps:** Hovering an enabled card elevates the tile subtly (`2px`), adds a soft icon glow and corner `+` cue, and swaps the concise single-line sub-label without altering element height or causing layout shift. Eliminate multi-line wrapping on short Korean card titles/sub-labels.
- **Rejected alternatives:**
  - Option B (centered 4-column glass tiles) and Option C (centered 2×2 glass cards) — continue to obscure the central mountain/lake panorama.
  - Hiding `터미널` completely in `전역` scope — breaks 4-column symmetry whenever the user switches scopes.

### 2. Bottom-Right Subtle Scenery Micro-Chip & Weather Hint Integration (`(2296)=a`, `(2314)=ok`)
- **Decision:** Move scenery utility controls (`새 하늘`, `풍경 끄기`/`풍경 활성화` toggle, and the `261203` subtle `날씨·외관` Appearance settings trigger) out of the center stack into a quiet **bottom-right frosted micro-chip** (`~0.72` resting opacity, `1.0` on hover):
  - On wide panes (`≥ 1200px` or when scenery is OFF), anchor the micro-chip in the bottom-right corner; on narrower panes (`< 1200px` with scenery ON), seat it cleanly just above the dock's right edge so it never overlaps the 4 launcher cards.
  - Preserve `gal-launch-weather.js` lazy-load safety (zero weather API fetches when `dashboard.weather_enabled` is OFF) and wire the micro-chip's Appearance/Weather icon to the existing Settings → Appearance navigation / weather hint popover behavior from `261203`.
  - Reuse existing localized scenery toggle strings (`풍경 끄기` / `풍경 활성화` or verified live i18n keys) so 11-locale translations remain consistent.

### 3. Remove Saved Presets & Resting Drag-Hint Pill from Default Launcher (`(2297)=a`, `(2314)=ok`)
- **Decision:** Remove the `저장된 프리셋` section (title pill, `+ 프리셋 저장` button, empty-preset hint bar, preset card list) and the resting `"카드를 여기로 드래그해 고정"` dark pill from the default `.gal-plus` launcher DOM:
  - **Active drag-only drop highlight:** Keep drag-to-pin fully functional on `.gal-plus`, displaying a clean perimeter dashed frosted-glass drop highlight and centered soft drop prompt **only** while an active card drag-over is in progress (`dragenter`/`dragover` -> `dragleave`/`drop`).
  - **Backend & stored-data preservation (T0):** Do NOT delete any backend preset API routes, config keys, or persisted user preset data on disk; only stop rendering the preset UI block on the default `.gal-plus` launcher so future opt-in preset UI can be designed cleanly with zero data migration or downgrade breakage.

### 4. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent.** Pure `.gal-plus` dashboard UI/CSS/DOM redesign. No config schema, HTTP API, MCP tool, WebGL scenery contract, or persisted user data format changes.

## Constraints

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft tonal surfaces, `--wb-*` tokens, Dark/Light parity, borderless elevation)
  - `ai-docs/manuals/testing.md` (event-driven waits, CI-aware bounded timeouts)
  - `ai-docs/manuals/performance.md` (zero extra file I/O, keep idle `.gal-plus` frame-free / quiescent when scenery is paused or off, no layout thrashing)
  - `ai-docs/manuals/release-compatibility.md` (confirm zero backend/config/preset storage regressions)
- **File size & hygiene:** Keep every non-exempt source file strictly under `40,960 B` (`40 KiB`), LF-only. Never edit `.gitattributes`. Avoid touching unrelated `cards-gallery.js` or `dashboard-gallery.css` unless strictly needed for `.gal-plus` container sizing.
- **i18n completeness:** Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for any new dock/scope/drag-drop strings, and cleanly remove any orphaned preset-launcher keys ONLY if they have zero remaining production references, ensuring `go test ./internal/wsi18n/...` (`TestEveryEnglishKeyIsUsed` & `TestEveryUsedKeyIsInTheEnglishTable`) passes cleanly.
- **Weather & 3D scenery preservation:** Preserve `261203` (`gal-launch-weather.js`, `TestWeatherBrowser`, `testdata/weather.browser.cjs`) and `261204` 3D terrace WebGL rendering, updating any CSS selector hooks (e.g. `.gl-scenery-bar` / weather hint slot) cleanly across both production JS and browser tests.

## Phases

### Phase 1: Terrace Dock Layout, Bottom-Right Scenery Micro-Chip, Preset/Resting-Pill Removal & Verification

Implement the approved Terrace Dock UI across `gal-launch.js`, `gal-launch-weather.js`, and `dashboard-gallery-launch.css`, update 11-locale i18n and existing JS/Go/Chromium tests, and verify visual fidelity side by side against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.

- **Scope:**
  - Refactor `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` and `dashboard-gallery-launch.css`:
    - Render the bottom-anchored frosted-glass 4-column single-row dock (`max-width: 720px`) with container-query `2×2` step-down below `520px` pane width (never `3+1`) and centered solid `--wb-card` presentation when scenery is OFF.
    - Integrate the `현재 세션 | 전역` segmented toggle and concise scope note into the dock's slim top header lip.
    - Keep `터미널` visible as a dimmed/disabled `세션 전용` 4th tile in `전역` scope (showing the session-only toast on click) so 4-column symmetry holds across scopes.
    - Move `새 하늘`, `풍경 끄기`/`풍경 활성화`, and the `261203` Appearance/Weather hint trigger (`gal-launch-weather.js`) into the bottom-right subtle frosted micro-chip (seated above the dock's right edge below `1200px` with scenery ON so zero overlap occurs).
    - Remove the `저장된 프리셋` block and resting drag-hint dark pill from the default `.gal-plus` DOM while keeping drag-to-pin functional with an active-drag-only frosted perimeter drop highlight and centered drop prompt (preserving backend preset endpoints/storage untouched).
    - Ensure smooth zero-shift card hover micro-interactions and WCAG AA legibility across Dark & Light themes over sunlit, dusk, night, and solid backdrops.
  - Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (adding any needed dock/drag strings and cleaning up orphaned keys with zero remaining production uses).
  - Update unit & browser tests (`testdata/gallery-launch.test.cjs`, `testdata/weather.browser.cjs`, `weather_browser_test.go`, and any gallery launcher Go/Playwright tests) to cover:
    - 4-column single row on wide & `680px` panes, symmetrical `2×2` at `460px` (never `3+1`).
    - Zero truncated/wrapped card labels and zero dock/scenery-chip overlap across widths.
    - Absence of `저장된 프리셋` UI and resting drag-hint pill; appearance of glass drop highlight during active drag-over and clean removal on dragleave/drop.
    - `현재 세션 | 전역` scope switching, dimmed `터미널` (`세션 전용`) toast in `전역`, web URL popover, and `261203` weather/Appearance hint integration with zero fetches when weather is OFF.
- **Verification:**
  - `node --test agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs`
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsi18n/...`
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run 'GalleryLaunch|Weather|Launch|PageAssets|DashboardAssets'`
  - Playwright Chromium browser tests (`TestWeatherBrowser` + new/updated Terrace Dock acceptance test across Dark & Light, wide/`680px`/`460px`, scenery ON/OFF, drag-over highlight) with side-by-side screenshot comparison against `ai-docs/assets/mockups/261205/gallery-launch-dock-v1/index.html`.
  - `GOOS=windows go -C agents-plugin-tool vet ./...` and file-size (`< 40,960 B`) / LF-only verification.
