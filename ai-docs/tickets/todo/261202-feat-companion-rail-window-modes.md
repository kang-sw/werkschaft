---
title: "컴패니언 좌측 레일 4종 창 모드(하단고정·배경우선·메뉴우선 하단/전체)"
related:
  261202-feat-companion-3d-scene-views-and-scroll: predecessor (2-tier Scene/View config, quick menu selectors, and scroll wiring; da57d35ed fixed scroll parity)
  261127-bug-ws-dashboard-session-reentry-freeze: sibling performance ticket (Phase 4 documents backdrop-filter compositor re-rasterization cost)
---

# 4-Mode Companion Left-Rail Window Architecture

## Background

Today the companion scenic window (legacy WebGL shaders and 3D Three.js `colosseum` / `moraine` scenes) supports only a single inline bottom-docked placement:

- **Inline `#rlist` bottom slot (`dashboard-companion-stage-window.js:102-115`, `dashboard-rail.css:63-68`):** `C.stageWindow` always appends `div.rail-companion-window` inside `#rlist` (`margin-top: auto; height: var(--companion-slot, 0px)`). As the user scrolls up, the scenic window scrolls down out of view while the VRM character (`#rail-companion-slot` / `.ws-companion-hit`) stays anchored at the bottom of the rail.
- **Aperture-coupled horizon scroll (`companion-stage/window-geometry.ts:4-12`, `companion-scene/controller.ts:219-221`):** Both legacy WebGL (`companion-stage-window.ts:60-73`, `shader-common.ts:35-49`, `shader-sky.ts:38`) and 3D scenes (`controller.ts:106-107`, fixed to zero-damping parity in `da57d35ed`) compute `scrollLock(scrollHeight, clientHeight, scrollTop, apertureHeight)` where `elevation = min(1, distance / apertureHeight)`. In fixed-bay or full-rail window modes, shifting `uWin.z` by `distance` pushes the horizon off-screen and clamping elevation to `1×` aperture height finishes the scenic transition long before `#rlist` reaches the top.
- **Resize cap (`dashboard-companion-stage-layout.js:502-505,680-686`):** `.ws-companion-resize` currently clamps `--companion-slot` to `152–360px` (`computeRailVrmHeight` `184–256px`), rather than the `184–480px` range validated for fixed-bay scenic windows.

The approved v3 interactive workbench mockup ([index.html](../../assets/mockups/261202/companion-window-modes/index.html), [styles.css](../../assets/mockups/261202/companion-window-modes/styles.css), [app.js](../../assets/mockups/261202/companion-window-modes/app.js), committed at `314f61951`) establishes a 4-mode left-rail window architecture balancing character presence, scenic visibility, and workspace list legibility/clickability.

## Decisions

### 1. Four Left-Rail Window Modes (`(194)=a`, owner v3 review 2026-12-02)

All four modes apply inside `.rail-session-panel` while a scenic window is active (`stageScene !== "off"` and VRM docked in `rail-slot`). Values for `dashboard.companion_window_mode` are `"bottom"`, `"scene-front"`, `"menu-slot"`, and `"menu-full"`:

1. **Mode 1 — `bottom` (현행 하단 고정, default per `(195)=a`):**
   - **Layering & DOM:** `.rail-companion-window` sits at the bottom of `#rlist` (`margin-top: auto`) and scrolls out of view as `#rlist` scrolls up, while `.ws-companion` VRM character remains anchored at the bottom (`z: 30` equivalent over `#rlist` `z: 10`).
   - **Scroll mapping:** Retains current `1×` aperture-height elevation (`min(1, distance / paneHeight)`) and current `uWin.z` / `projection(..., distance)` horizon offset behavior (`companion-stage/window-geometry.ts:4-12`).
   - **Splitter:** `.ws-companion-resize` adjusts `--companion-slot` (`184–480px`).

2. **Mode 2 — `scene-front` (배경 우선):**
   - **Layer order:** `character (z: 30)` > `fixed bottom scenic bay (--companion-slot, z: 20)` > `workspace rail #rlist (z: 10)`.
   - **Fixed scenic bay:** Positioned `left: 0; right: 0; bottom: 0; height: var(--companion-slot)` inside `.rail-session-panel` with `pointer-events: none` (mouse wheel and clicks pass through to `#rlist` behind it) and a top soft alpha mask fade (default `--fade-h: 72px`):
     ```css
     mask-image: linear-gradient(
       to bottom,
       transparent 0%,
       rgb(0 0 0 / .45) calc(var(--fade-h, 72px) * 0.45),
       #000 var(--fade-h, 72px),
       #000 100%
     );
     ```
     Scenic bay **never** spans the full rail height in Mode 2.
   - **Bottom spacer for clickability:** `#rlist` sets `padding-bottom: calc(var(--companion-slot) - 16px)` and `scroll-padding-bottom: calc(var(--companion-slot) - 16px)` so scrolling to the bottom lifts the last workspace item (including `.rws-unreg` unregistered workspaces) cleanly above the feathered horizon for full clickability.
   - **Splitter:** `.ws-companion-resize` top splitter (`184–480px`) stays interactive above the mask (`z: 35`, `pointer-events: auto`).

3. **Mode 3 — `menu-slot` (메뉴 우선 — 하단 창):**
   - **Layer order:** `character (z: 30)` > `floating rounded frosted workspace card rail #rlist (z: 20)` > `fixed bottom scenic bay (--companion-slot, z: 0)`.
   - **Fixed scenic bay:** Same bottom-anchored bay as Mode 2 (`height: var(--companion-slot)`), with top soft alpha mask fade (default `--fade-h: 64px`) and a subtle background scrim overlay (`--scrim-alpha: 0.18`, `rgb(14 16 20 / 0.18)` in dark theme / tonal equivalent in light theme) for card contrast.
   - **Floating rounded frosted card rail (`#rlist`):**
     ```css
     /* Symmetric 8px left/right gutter matching transparent 8px scrollbar */
     padding-top: 8px;
     padding-left: var(--gutter, 8px);
     padding-right: max(0px, calc(var(--gutter, 8px) - 8px));
     padding-bottom: calc(var(--companion-slot) + 14px);
     scroll-padding-bottom: calc(var(--companion-slot) + 14px);
     gap: 8px;
     ```
     Each workspace card (`.rws`, `.rws-unreg`) renders as a floating frosted rounded card:
     - `border-radius: 10px; overflow: hidden;`
     - `72%` card surface opacity (`--menu-alpha: 0.72`, `.wsbar` slightly higher at `min(0.95, alpha + 0.12)`), `8px` backdrop blur (`backdrop-filter: blur(8px)`), subtle border/shadow (`1px solid rgba(255, 255, 255, 0.08)` / tonal `--wb-line` + `0 2px 10px rgba(0, 0, 0, 0.22)`).
     - `8px` gap between workspace cards; transparent `8px` `#rlist::-webkit-scrollbar` track so left and right gutters align symmetrically.
   - **Splitter:** `.ws-companion-resize` (`184–480px`) stays interactive (`z: 35`, `pointer-events: auto`).

4. **Mode 4 — `menu-full` (메뉴 우선 — 전체 배경):**
   - **Layer order & card styling:** Identical layer order (`z: 30 > z: 20 > z: 0`) and identical floating frosted rounded card rail styling (`8px` symmetric gutter, `10px` radius, `72%` opacity, `8px` blur, `18%` background scrim, `8px` card gap) as Mode 3, with `padding-bottom: 224px; scroll-padding-bottom: 224px` (enough clearance for the anchored VRM character at bottom).
   - **Full-rail scenic canvas:** The scenic bay spans the entire `.rail-session-panel` height (`inset: 0; top: 0; bottom: 0; height: auto; mask-image: none`).
   - **Splitter:** `.ws-companion-resize` top splitter is **hidden** in Mode 4 (`display: none` / `hidden`), since the scenic bay fills the panel height.

- **Rejected alternatives (recorded from owner v3 review):**
  - *Opaque architectural SVG aperture cutout (Mode 2A/2B split/inset with hard SVG arch/window clipping):* Rejected in favor of soft alpha-feathered foreground fade (Mode 2) and split translucent floating cards (Modes 3 & 4).
  - *Idle-dim / hover-boost single translucent overlay preset:* Replaced by the explicit choice between scene-priority foreground fade (Mode 2) and menu-priority floating frosted cards (Modes 3 & 4).

### 2. Scroll Camera Elevation Mapping (`(191)=a`)

- **Modes 2, 3, and 4 — Full-scroll elevation, zero damping, fixed horizon:**
  ```ts
  const maxScroll = Math.max(0, list.scrollHeight - list.clientHeight);
  const distance = Math.max(0, maxScroll - clamp(list.scrollTop, 0, maxScroll));
  const elevation = maxScroll > 0 ? clamp(distance / maxScroll, 0, 1) : 0;
  ```
  - **Zero damping, immediate render on scroll:** Matches the zero-damping parity landed in `da57d35ed` (`companion-scene/controller.ts:106-107,232-233`).
  - **Legacy WebGL shaders (`companion-stage-window.ts:68-72`, `shader-common.ts:35-49`, `window-geometry.ts:4-7`):** Keep `uWin.z = 0` (and pass `distance = 0` to `projection(...)` so projected sky/cloud/hill horizons stay framed inside the fixed bay instead of scrolling off the viewport) while driving `uWin.w = elevation` (`0` at scroll bottom, `1` at scroll top).
  - **3D `companion-scene` (`colosseum` / `moraine`):** `controller.ts` feeds the same `elevation` (`0..1`) into `frame.scroll`.
- **Mode 1 (`bottom`):** Retains existing `1×` aperture-height scroll mapping (`apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0`) and `uWin.z = distance` / `projection(..., distance)` horizon offset.

### 3. Settings & UI Exposure (`(195)=a`) and Compatibility Tier (`T0`)

- **New global-only config key:**
  - Key: `dashboard.companion_window_mode`
  - Type: `"enum"` with values `["bottom", "scene-front", "menu-slot", "menu-full"]`
  - Default: `"bottom"` (Mode 1 — zero unexpected layout shift for existing users)
  - Scope: `default_scope: "global"`, registered in `manifestGlobalOnlyKeys` (`agents-plugin-tool/internal/mcp/dashboard_config.go:82-96`), `IsCompanionConfigKey` (`agents-plugin-tool/internal/wsdashboard/companion_config.go:79-88`), and `config_transfer_audit_test.go` (`"companion/portable"`, matching `dashboard.companion_stage_scene*`).
  - `CompanionConfig` (`agents-plugin-tool/internal/wsdashboard/companion_config.go:121-152`) adds `WindowMode string \`json:"windowMode"\`` populated via `text(wsdashboard.CompanionWindowModeKey)` in `dashboardCompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:304-319`).
- **Dual UI exposure:**
  1. **Companion Right-Click Quick Menu (`dashboard-companion-menu.js:56-98`):** When `canWrite()` is true (and a scenic window is configured or within the companion stage quick controls), render a `dashboard.companion_window_mode` `<label>` + `<select>` control posting `{ scope: "global", key: "dashboard.companion_window_mode", value }` to `/api/config/set`, reusing kept-prefix i18n labels (`companionShellSettingsKeepPrefixes` in `companion_config.go:18-21`, `frame_assets.go:141`, `page_format.go:104`, verified by `TestCompanionShellDropsSettingsStrings` in `companion_config_test.go:78-108`).
  2. **Dashboard UI Settings (`dashboard-settings-catalog.json`, `dashboard-settings-companion.js`):** Add `dashboard.companion_window_mode` (`section: "companion"`, `control: "choice"`) in `BODY_KEYS` (`dashboard-settings-companion.js:8-16`), dimmed (`dim(row, true)` + `cs-coupled`) when `dashboard.companion_stage_scene === "off"`, with full labels/descriptions and choice labels in all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`), updated `settings-description-digests.json`, regenerated package assets (`generate-package-assets.py`), and updated manifest key counts (`38` -> `39` in `dashboard_config_test.go:75-76` and `dashboard_settings_config_test.go:19`).
- **Compatibility Tier — `T0` (transparent):**
  - **Forward (older config -> new daemon):** When `dashboard.companion_window_mode` is missing from `global` config or contains an unrecognized value, `dashboardCompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:271-294`) falls back to `entry.Default` (`"bottom"`), preserving Mode 1 layout.
  - **Backward (new config -> older daemon):** `wsconfig.Config.Overrides` (`agents-plugin-tool/internal/wsconfig/config.go:37-40`) stores overrides as `map[string]string`; older readers ignore unknown keys when building `CompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:263-319`) and preserve unknown entries untouched across unrelated `setOverrideInFileRMW` writes (`agents-plugin-tool/internal/wsconfig/resolver.go:337-356`, matching the verified test pattern in `agents-plugin-tool/internal/mcp/dashboard_companion_test.go:424-460`). Older daemons serve their own embedded manifest and dashboard assets, so the new `windowMode` JSON member and enum never appear in an older UI.
  - **Wire & store boundary:** No MCP tool argument changes, no `/mcp` hello changes, no SQLite/ring schema changes. Patch-safe (`T0`).

## Constraints

- **Implementation Conventions manuals (`AGENTS.md`, read before editing matching paths):**
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`) — keep `dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, `dashboard_config.go`, `dashboard_settings_config.go`, `settings-description-digests.json`, all 11 `wsi18n/tables/*.json`, and `generate-package-assets.py` output in sync.
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`) — use borderless Material tonal surface tokens (`--wb-card`, `--wb-topic`, `--wb-fg`, `--wb-muted-fg`, `--wb-primary`, `--wb-line`, `--wb-shadow`), preserve light/dark theme readability, and avoid boxy outlines or pure `#fff` body ink.
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`) — strict ESM TypeScript (`erasableSyntaxOnly`, `.ts` relative imports), run `npm run verify` and `node build.mjs` into `assets/generated/` without committing generated `.mjs` files.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — zero forced synchronous reflows on scroll/resize/mode-switch, no per-frame disk I/O, pause offscreen/hidden animations, and mitigate `backdrop-filter: blur(8px)` compositor cost over the live WebGL/3D canvas (cf. `261127-bug-ws-dashboard-session-reentry-freeze` Phase 4).
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — preserve `T0` transparent config fallback and unknown-key preservation.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — event-driven synchronization and bounded waits in Go tests; no raw `time.Sleep`.
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`) — shipped text/assets must remain downstream-neutral with zero devenv-only references.
- **Shell i18n bundle contract:** `TestCompanionShellDropsSettingsStrings` (`agents-plugin-tool/internal/wsdashboard/companion_config_test.go:78-108`) enforces that only explicitly allowlisted `js.settings.*` prefixes (`companionShellSettingsKeepPrefixes`) enter the shell bundle. Add `"js.settings.key.dashboard.companion_window_mode."` cleanly without leaking other `js.settings.*` strings.
- **CSS & layout collision guards:** Respect pinned selectors in `css_collision_test.go` and Variant D shell rail layout (`dashboard-ide-shell.css:630-670`, `.rcap` bottom offset, `.rail-splitter` 4px right trim via `VRM_SPLITTER_TRIM_PX`, and `@media (max-width: 1599.98px)` mobile drawer hiding).
- **Remote Go verification:** Run Go builds and tests on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run ...`, iterating on targeted packages first before final `-race` / broader runs.

## Prior Art

- Approved interactive v3 visual reference: [index.html](../../assets/mockups/261202/companion-window-modes/index.html) ([styles.css](../../assets/mockups/261202/companion-window-modes/styles.css), [app.js](../../assets/mockups/261202/companion-window-modes/app.js), commit `314f61951`).
- Predecessor 2-tier Scene/View & scroll parity: `261202-feat-companion-3d-scene-views-and-scroll`, `da57d35ed` (`controller.ts` zero-damping parity).
- Existing companion stage layout & resize control: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js`, `dashboard-companion-stage-window.js`, `dashboard-rail.css`.

## Phases

### Phase 1: `dashboard.companion_window_mode` Config, Settings UI, and Quick Menu Controls

#### Scope
1. **Manifest, Go Config & 11-Locale Parity (`config-settings-ui.md`):**
   - `agents-plugin-wsflow/dashboard-config-manifest.json`: add `dashboard.companion_window_mode` (`type: "enum"`, `enum: ["bottom", "scene-front", "menu-slot", "menu-full"]`, `default: "bottom"`, `default_scope: "global"`).
   - `agents-plugin-tool/internal/wsdashboard/companion_config.go`:
     - Add `CompanionWindowModeKey = "dashboard.companion_window_mode"`, register in `IsCompanionConfigKey`, add `WindowMode string \`json:"windowMode"\`` to `CompanionConfig`, and initialize default `"bottom"` in `companionState.current()` (`:207`).
     - Add `"js.settings.key.dashboard.companion_window_mode."` to `companionShellSettingsKeepPrefixes` (`:18-21`, also used by `frame_assets.go:141` and `page_format.go:104`).
   - `agents-plugin-tool/internal/mcp/dashboard_config.go`: register `wsdashboard.CompanionWindowModeKey` in `manifestGlobalOnlyKeys` (`:82-96`).
   - `agents-plugin-tool/internal/mcp/dashboard_settings_config.go`: populate `WindowMode: text(wsdashboard.CompanionWindowModeKey)` in `dashboardCompanionConfig` (`:304-319`).
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`: add `dashboard.companion_window_mode` (`section: "companion"`, `control: "choice"`, `selectors: []`) immediately after `dashboard.companion_stage_scene` (or alongside `BODY_KEYS`).
   - `agents-plugin-tool/internal/wsi18n/tables/*.json`: add `js.settings.key.dashboard.companion_window_mode.{label,description}` and enum option keys `js.settings.key.dashboard.companion_window_mode.{bottom,scene-front,menu-slot,menu-full}` in alphabetical order across all 11 locales (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
   - Update `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json` (`WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1`), `config_transfer_audit_test.go` (`"dashboard.companion_window_mode": "companion/portable"`), `dashboard_config_test.go:75-76` (`38 -> 39`), `dashboard_settings_config_test.go:19` (`"dashboard": 39`), `dashboard_companion_test.go` (T0 fallback/preservation tests), and `companion_config_test.go` (`TestCompanionShellDropsSettingsStrings`).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py` and verify `--check`.
2. **Settings UI (`dashboard-settings-companion.js`, `dashboard-settings.js`):**
   - Add `"dashboard.companion_window_mode"` to `BODY_KEYS` (`dashboard-settings-companion.js:8-16`), map its choice labels in `WsSettingsCompanion.windowModeLabels` / `dashboard-settings.js:489-492`, and dim the row (`dim(row, true)` + `cs-coupled`) when `dashboard.companion_stage_scene === "off"`.
   - Ensure live SSE `ws-companion-config` updates reflect changes made from the quick menu.
3. **Companion Right-Click Quick Menu (`dashboard-companion-menu.js`, `dashboard-companion-stage.js`):**
   - When `canWrite()` is true, render a `dashboard.companion_window_mode` `<label>` + `<select>` control in `.ws-companion-menu` alongside the existing Scene / View selectors (`dashboard-companion-menu.js:56-98`), posting `{ scope: "global", key: "dashboard.companion_window_mode", value }` via `setConfig`, preserving focus across SSE rebuilds and showing error toast `js.companion.settings_failed` on failure.
   - Apply `data-companion-window-mode="<mode>"` on `#rail` (or clear when scenic stage is `off`) from `dashboard-companion-stage.js` / `stageWindow` on initial mount and `apply(next)` so CSS and TypeScript controllers observe the active mode synchronously.

#### Verification
- Remote Go tests on `w5090`:
  - `python3 scripts/generate-package-assets.py --check`
  - `go test -count=1 ./internal/mcp ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage` (covers `39` dashboard key count, catalog/manifest parity, T0 fallback & unknown-key preservation, and `TestCompanionShellDropsSettingsStrings`).
- Local Node tests:
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion.test.js agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js` (covers Settings row rendering/dimming, quick menu `canWrite()` gating, mode selection, and `POST /api/config/set`).

### Phase 2: 4-Mode Left-Rail Layout, Frosted Card Styling, and Full-Scroll Elevation Engine

Depends on Phase 1 landing `windowMode` in `CompanionConfig` and `#rail[data-companion-window-mode]`.

#### Scope
1. **Window Geometry, Legacy Shaders & 3D Controller Scroll Mode (`frontend/src/companion-stage/`, `frontend/src/companion-scene/`):**
   - `frontend/src/companion-stage/window-geometry.ts`: extend `scrollLock` (or add a mode-aware helper `scrollElevation(scrollHeight, clientHeight, scrollTop, apertureHeight, fullScroll)`) supporting both:
     - `bottom` (Mode 1): `elevation = apertureHeight > 0 ? Math.min(1, distance / apertureHeight) : 0`, `offset = distance`.
     - `scene-front` / `menu-slot` / `menu-full` (Modes 2–4): `elevation = maxScroll > 0 ? clamp(distance / maxScroll, 0, 1) : 0`, `offset = 0` (keeping `uWin.z = 0` and `projection(..., 0)` so the scenic horizon stays framed inside the fixed bay / full panel).
   - `frontend/src/companion-stage-window.ts`:
     - Accept/observe `mode` (`"bottom" | "scene-front" | "menu-slot" | "menu-full"`).
     - Update `measure()` (`:45-74`) so in Modes 2–4 visibility checks clip against `.rail-session-panel` (the bay's fixed host) rather than requiring `bay` to sit inside `#rlist`, and pass `fullScroll = (mode !== "bottom")`.
     - Update `bind()` (`:188-207`) so `IntersectionObserver` observes `bay` against `#rlist` only in Mode 1 (`bottom`) and against `bay.parentElement` (`.rail-session-panel`) or layout bounds in Modes 2–4.
   - `frontend/src/companion-scene/controller.ts`:
     - Accept/update `mode` via `Initial` and `setOptions({ ..., mode })` (with `types.ts` update).
     - Update `readScrollTarget()` (`:219-221`) to compute full-scroll elevation (`distance / maxScroll`) in Modes 2–4 and `1×` aperture elevation in Mode 1, preserving zero damping (`scrollCur = scrollTarget`) from `da57d35ed`.
     - Update `measure()` (`:66-82`) and `IntersectionObserver` (`:237-243`) for fixed/full-panel bay placement in Modes 2–4 so `colosseum` and `moraine` keep rendering when scrolled and handle portrait aspect ratios cleanly in Mode 4 (`menu-full`).
   - Add TypeScript unit tests (`window-geometry.test.ts`, `companion-stage-window.test.ts` / `controller.test.ts`) verifying Mode 1 vs. Modes 2–4 elevation curves, `uWin.z === 0` in Modes 2–4, zero-overflow `#rlist` (`maxScroll === 0` -> `elevation === 0`), and `measure()` visibility in fixed-bay and full-rail modes.
   - Run `npm --prefix agents-plugin-tool/frontend run verify` and `node agents-plugin-tool/frontend/build.mjs`.
2. **Stage Window Bay Placement & Resize Range (`dashboard-companion-stage-window.js`, `dashboard-companion-stage-layout.js`):**
   - `dashboard-companion-stage-window.js`:
     - In Mode 1 (`bottom`), keep `.rail-companion-window` inside `#rlist` (`list.append(bay)`, `list.dataset.companionWindow = ""`).
     - In Modes 2–4 (`scene-front`, `menu-slot`, `menu-full`), mount the fixed scenic bay (`div.rail-companion-window` / fixed frame containing `<canvas>` and `.ws-companion-window-scrim` for Modes 3–4 contrast) directly inside `.rail-session-panel` (sibling of `#rlist`), remove `list.dataset.companionWindow`, and pass `mode` into `engine.mount` / `module.mount` and `setOptions` without tearing down the WebGL context when switching between Modes 2, 3, and 4 (or handle clean re-bind between Mode 1 and Modes 2–4).
   - `dashboard-companion-stage-layout.js` & `dashboard-companion-stage.js`:
     - Expand `--companion-slot` / `.ws-companion-resize` limits to `184–480px` (respecting panel height caps) when a scenic window is active, keeping `computeRailVrmHeight` / VRM character anchoring seated flush on the rail bottom (`z: 30`) while `.ws-companion-resize` (`z: 35`, `pointer-events: auto`) controls `--companion-slot` in Modes 1–3 and is hidden (`S.grip.hidden = true` / CSS `display: none`) in Mode 4 (`menu-full`).
     - Verify `.ws-companion-hit`, `.ws-companion-laptop-hit`, `.ws-companion-unread-pop`, `.ws-companion-dock` gear, and `.rcap` (`dashboard-ide-shell.css:633-637`) sit cleanly in z-order above `.ws-companion` / `#rlist` without blocking row clicks or wheel pass-through.
3. **4-Mode CSS Layering, Soft Mask Fade & Floating Frosted Cards (`dashboard-rail.css`, `dashboard-companion.css`, `dashboard-ide-shell.css`):**
   - Implement exact z-layering, alpha mask fades, bottom scroll spacers, symmetric `8px` gutters & transparent `8px` scrollbar, `10px` card border-radius (`overflow: hidden` / `overflow: clip` where sticky), `72%` card opacity, `8px` `backdrop-filter`, `18%` scrim, `8px` card gap, and light/dark token fidelity matching `ai-docs/manuals/dashboard-style.md` and the approved v3 mockup (`styles.css:209-412`).
   - Preserve `prefers-reduced-motion: reduce`, `:root[data-animation-paused]`, and `@media (max-width: 1599.98px)` drawer behavior; guard against forced synchronous layout/reflows on scroll and resize (`performance.md` `## Frontend Minimal Updates`).

#### Verification
- Frontend TypeScript & Node suites:
  - `npm --prefix agents-plugin-tool/frontend run verify` and `node agents-plugin-tool/frontend/build.mjs --check`
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion*.test.js`
- Remote Go + headless Chromium browser verification on `w5090`:
  - Run `go test -count=1 ./internal/wsdashboard ./internal/mcp` (including `css_collision_test.go`, `companion_stage_window_browser_test.go`, `companion_scene_browser_test.go`).
  - **Side-by-side visual & interactive verification against [index.html](../../assets/mockups/261202/companion-window-modes/index.html) (`314f61951`):**
    1. Capture live Chromium screenshots of all 4 modes (`bottom`, `scene-front`, `menu-slot`, `menu-full`) at scroll top (`elevation = 1`), mid (`0.5`), and bottom (`0`) and compare side by side against the approved v3 mockup.
    2. **Mode 4 portrait full-rail aspect ratio check:** Verify both legacy WebGL shaders (e.g., `meadow`, `cloud`) and 3D `companion-scene` (`colosseum`, `moraine`) render cleanly without horizon distortion, clipping, or camera framing failure across the tall narrow portrait aspect ratio of `.rail-session-panel`.
    3. **Mode 2 interaction check:** Verify wheel-scroll passes through the `pointer-events: none` scenic bay (`z: 20`), scrolling to bottom lifts the last workspace item / `.rws-unreg` above the `72px` fade mask (`calc(var(--companion-slot) - 16px)`) for full clickability, and `.ws-companion-resize` (`z: 35`) drags smoothly across `184–480px`.
    4. **Modes 3–4 legibility & click-through check:** Verify floating frosted cards (`72%` opacity, `8px` blur, `18%` scrim, `10px` radius, `8px` symmetric gutters) maintain text contrast over busy daytime/golden scenic backgrounds and clicks on workspace rows behind the transparent VRM overlay (`z: 30`) route cleanly.
    5. **Performance & forced-reflow check:** Measure scroll and resize pass DOM/layout counts (zero forced synchronous reflows per scroll event and acceptable compositor frame cost with `backdrop-filter: blur(8px)` over the animated canvas).
