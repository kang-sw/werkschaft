---
title: "컴패니언 좌측 레일 4종 창 모드(하단고정·배경우선·메뉴우선 하단/전체)"
related:
  261202-feat-companion-3d-scene-views-and-scroll: predecessor (2-tier Scene/View config, quick menu selectors, and scroll wiring; da57d35ed fixed scroll parity)
  261127-bug-ws-dashboard-session-reentry-freeze: sibling performance ticket (Phase 4 documents backdrop-filter compositor re-rasterization cost)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c3166e4f7e3a39ad
sage-review-completeness-reviewed: c3166e4f7e3a39ad
completed: 2026-12-02
---

# 4-Mode Companion Left-Rail Window Architecture

## Background

Today the companion scenic window (legacy WebGL shaders and 3D Three.js `colosseum` / `moraine` scenes) supports only a single inline bottom-docked placement:

- **Inline `#rlist` bottom slot (`dashboard-companion-stage-window.js:102-115`, `dashboard-rail.css:63-68`):** `C.stageWindow` always appends `div.rail-companion-window` inside `#rlist` (`margin-top: auto; height: var(--companion-slot, 0px)`). As the user scrolls up, the scenic window scrolls down out of view while the VRM character (`#rail-companion-slot` / `.ws-companion-hit`) stays anchored at the bottom of the rail.
- **Aperture-coupled horizon scroll (`companion-stage/window-geometry.ts:4-12`, `companion-scene/controller.ts:219-221`):** Both legacy WebGL (`companion-stage-window.ts:60-73`, `shader-common.ts:35-49`, `shader-sky.ts:38`) and 3D scenes (`controller.ts:106-107`, fixed to zero-damping parity in `da57d35ed`) compute `scrollLock(scrollHeight, clientHeight, scrollTop, apertureHeight)` where `elevation = min(1, distance / apertureHeight)`. In fixed-bay or full-rail window modes, shifting `uWin.z` by `distance` pushes the horizon off-screen and clamping elevation to `1×` aperture height finishes the scenic transition long before `#rlist` reaches the top.
- **Resize cap & coupled height (`dashboard-companion-stage-layout.js:502-506,680-686`):** `.ws-companion-resize` currently binds `vrmSizing` (`ws.companion.vrmHeight`) to `--companion-slot` with `152–360px` limits (clamped by `maxRailH`), rather than decoupling the `184–480px` fixed-bay scenic window height (`--companion-scene-bay`) from VRM character height (`--companion-slot`).

The approved v3 interactive workbench mockup ([index.html](../../assets/mockups/261202/companion-window-modes/index.html), [styles.css](../../assets/mockups/261202/companion-window-modes/styles.css), [app.js](../../assets/mockups/261202/companion-window-modes/app.js), committed at `314f61951`) establishes a 4-mode left-rail window architecture balancing character presence, scenic visibility, and workspace list legibility/clickability.

## Decisions

### 1. Four Left-Rail Window Modes (`(194)=a`, `(1914)=a`, owner v3 review 2026-12-02)

All four modes apply inside `.rail-session-panel` while a scenic window is active (`stageScene !== "off"` and VRM docked in `rail-slot`). Values for `dashboard.companion_window_mode` are `"bottom"`, `"scene-front"`, `"menu-slot"`, and `"menu-full"`.

Per `(1914)=a`, scenic window bay height (`--companion-scene-bay`, `184–480px`, default `320px`, persisted in `localStorage` key `ws.companion.sceneBayHeight`) is **split** from VRM character height (`--companion-slot`, persisted in `ws.companion.vrmHeight` under existing `vrmSizing` min/max bounds `152–360px` / `maxRailH` at `dashboard-companion-stage-layout.js:502-506,680-686`):

1. **Mode 1 — `bottom` (현행 하단 고정, default per `(195)=a`):**
   - **Layering & DOM:** 100% legacy behavior preserved — `.rail-companion-window` sits inline at the bottom of `#rlist` (`margin-top: auto`) borrowing `--companion-slot`, and scrolls out of view as `#rlist` scrolls up, while `.ws-companion` VRM character remains anchored at the bottom (`z: 30` equivalent over `#rlist` `z: 10`).
   - **Scroll mapping:** Retains current `1×` aperture-height elevation (`min(1, distance / paneHeight)`) and current `uWin.z` / `projection(..., distance)` horizon offset behavior (`companion-stage/window-geometry.ts:4-12`).
   - **Splitter:** Existing `.ws-companion-resize` controls `--companion-slot` (`ws.companion.vrmHeight`) with its existing `152px` minimum (`152–360px` / `vrmSizing` bounds; zero unexpected layout shift for existing users).

2. **Mode 2 — `scene-front` (배경 우선):**
   - **Layer order:** `character (z: 30)` > `fixed bottom scenic bay (--companion-scene-bay, z: 20)` > `workspace rail #rlist (z: 10)`.
   - **Fixed scenic bay:** Positioned `left: 0; right: 0; bottom: 0; height: var(--companion-scene-bay)` inside `.rail-session-panel` with `pointer-events: none` (mouse wheel and clicks pass through to `#rlist` behind it) and a top soft alpha mask fade (default `--fade-h: 72px`):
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
   - **Bottom spacer for clickability:** `#rlist` sets `padding-bottom: max(calc(var(--companion-scene-bay) - 16px), var(--companion-slot))` and `scroll-padding-bottom: max(calc(var(--companion-scene-bay) - 16px), var(--companion-slot))` (referencing `--companion-scene-bay` and accounting for `--companion-slot` if the character exceeds the bay) so scrolling to the bottom lifts the last workspace item (including `.rws-unreg` unregistered workspaces) cleanly above the feathered horizon and character for full clickability.
   - **Splitters (Bay vs. Crown):**
     - `.ws-companion-resize` top-edge splitter (`z: 35`, `pointer-events: auto`) controls **ONLY** `--companion-scene-bay` across `184–480px` (`ws.companion.sceneBayHeight`, default `320px`) and **never** stretches VRM character height.
     - A dedicated compact **character crown resize grab handle** positioned near the VRM character's head/crown (`z: 35`, interactive on hover/pointer drag while keeping non-handle overlay space `pointer-events: none`) resizes VRM character height (`--companion-slot` / `ws.companion.vrmHeight`) within existing `vrmSizing` bounds (`152–360px` / `maxRailH`) independently of the scenic bay.

3. **Mode 3 — `menu-slot` (메뉴 우선 — 하단 창):**
   - **Layer order:** `character (z: 30)` > `floating rounded frosted workspace card rail #rlist (z: 20)` > `fixed bottom scenic bay (--companion-scene-bay, z: 0)`.
   - **Fixed scenic bay:** Same bottom-anchored bay as Mode 2 (`height: var(--companion-scene-bay)`), with top soft alpha mask fade (default `--fade-h: 64px`) and a subtle background scrim overlay (`--scrim-alpha: 0.18`, `rgb(14 16 20 / 0.18)` in dark theme / tonal equivalent in light theme) for card contrast.
   - **Floating rounded frosted card rail (`#rlist`):**
     ```css
     /* Symmetric 8px left/right gutter matching transparent 8px scrollbar */
     padding-top: 8px;
     padding-left: var(--gutter, 8px);
     padding-right: max(0px, calc(var(--gutter, 8px) - 8px));
     padding-bottom: max(calc(var(--companion-scene-bay) + 14px), calc(var(--companion-slot) + 16px));
     scroll-padding-bottom: max(calc(var(--companion-scene-bay) + 14px), calc(var(--companion-slot) + 16px));
     gap: 8px;
     ```
     Each workspace card (`.rws`, `.rws-unreg`) renders as a floating frosted rounded card:
     - `border-radius: 10px; overflow: hidden;`
     - `72%` card surface opacity (`--menu-alpha: 0.72`, `.wsbar` slightly higher at `min(0.95, alpha + 0.12)`), `8px` backdrop blur (`backdrop-filter: blur(8px)`), subtle border/shadow. Light-theme frosted cards derive their translucent surface and tonal hairline border from `dashboard-style.md` CSS tokens (e.g., `color-mix(in srgb, var(--wb-card) 72%, transparent)` and `--wb-line` tonal equivalent) rather than hardcoded dark `rgb(28 30 35 / 0.72)`.
     - `8px` gap between workspace cards; transparent `8px` `#rlist::-webkit-scrollbar` track so left and right gutters align symmetrically.
   - **Splitters (Bay vs. Crown):** Same as Mode 2 — `.ws-companion-resize` (`z: 35`, `pointer-events: auto`) controls `--companion-scene-bay` (`184–480px`, `ws.companion.sceneBayHeight`), and the compact **character crown resize grab handle** (`z: 35`) independently controls `--companion-slot` (`ws.companion.vrmHeight`).

4. **Mode 4 — `menu-full` (메뉴 우선 — 전체 배경):**
   - **Layer order & card styling:** Identical layer order (`z: 30 > z: 20 > z: 0`) and identical floating frosted rounded card rail styling (`8px` symmetric gutter, `10px` radius, `72%` opacity via `dashboard-style.md` tokens, `8px` blur, `18%` background scrim, `8px` card gap) as Mode 3, with dynamic character clearance `padding-bottom: calc(var(--companion-slot) + 16px); scroll-padding-bottom: calc(var(--companion-slot) + 16px)` (matching ~224px at typical default height while never letting a larger character cover the last workspace rows).
   - **Full-rail scenic canvas:** The scenic bay spans the entire `.rail-session-panel` height (`inset: 0; top: 0; bottom: 0; height: auto; mask-image: none`).
   - **Splitters (Bay hidden, Crown active):** `.ws-companion-resize` top-edge scenic splitter is **hidden** in Mode 4 (`display: none` / `hidden`), since the scenic bay fills the panel height. The **character crown resize grab handle remains available** near the character's head/crown (`z: 35`) so the user can still adjust VRM character height (`--companion-slot` / `ws.companion.vrmHeight`) in Mode 4.

- **Rejected alternatives (recorded from owner v3 review & `(1914)=a`):**
  - *Linking `--companion-slot` to both the 480px scenic bay and VRM character height:* Rejected because it would stretch the VRM character to 480px, break Mode 1's saved `152px` minimum (`ws.companion.vrmHeight`), and break Mode 4's character clearance.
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
  1. **Companion Right-Click Quick Menu (`dashboard-companion-menu.js:56-98`):** When `canWrite()` is true and `scene !== "off"` (matching the exact Scene/View visibility coupling at `dashboard-companion-menu.js:96-97`, where `dashboard.companion_stage_scene_view` is hidden when `scene === "off"`), render a `dashboard.companion_window_mode` `<label>` + `<select>` control posting `{ scope: "global", key: "dashboard.companion_window_mode", value }` to `/api/config/set`, reusing kept-prefix i18n labels (`companionShellSettingsKeepPrefixes` in `companion_config.go:18-21`, `frame_assets.go:141`, `page_format.go:104`, verified by `TestCompanionShellDropsSettingsStrings` in `companion_config_test.go:78-108`).
  2. **Dashboard UI Settings (`dashboard-settings-catalog.json`, `dashboard-settings-companion.js`):** Add `dashboard.companion_window_mode` (`section: "companion"`, `control: "choice"`) in `BODY_KEYS` (`dashboard-settings-companion.js:8-16`), dimmed (`dim(row, true)` + `cs-coupled`) when `dashboard.companion_stage_scene === "off"`, with full labels/descriptions and choice labels in all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`), updated `settings-description-digests.json`, regenerated package assets (`generate-package-assets.py`), and updated manifest key counts (`38` -> `39` in `dashboard_config_test.go:75-76` and `dashboard_settings_config_test.go:19`).
- **Compatibility Tier — `T0` (transparent):**
  - **Forward (older config -> new daemon):** When `dashboard.companion_window_mode` is missing from `global` config or contains an unrecognized value, `dashboardCompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:271-294`) falls back to `entry.Default` (`"bottom"`), preserving Mode 1 layout.
  - **Backward (new config -> older daemon):** `wsconfig.Config.Overrides` (`agents-plugin-tool/internal/wsconfig/config.go:37-40`) stores overrides as `map[string]string`; older readers ignore unknown keys when building `CompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:263-319`) and preserve unknown entries untouched across unrelated `setOverrideInFileRMW` writes (`agents-plugin-tool/internal/wsconfig/resolver.go:337-356`, matching the verified test pattern in `agents-plugin-tool/internal/mcp/dashboard_companion_test.go:424-460`). Older daemons serve their own embedded manifest and dashboard assets, so the new `windowMode` JSON member and enum never appear in an older UI.
  - **Wire & store boundary:** No MCP tool argument changes, no `/mcp` hello changes, no SQLite/ring schema changes. Patch-safe (`T0`).

### 4. Mode Transition WebGL Context Strategy (`(1)` auto-confirmed technical)

- **Decision:** Preserve the active WebGL / Three.js context when switching among Modes 2, 3, and 4 (where `.rail-companion-window` remains mounted in `.rail-session-panel`), and perform a clean re-bind when transitioning between Mode 1 (`#rlist`) and Modes 2–4 (`.rail-session-panel`). Because `companion-stage-window.ts:188-189` and `companion-scene/controller.ts:222-223` early-return when `next === list`, mode switches crossing Mode 1 <-> Modes 2–4 must force a visibility/scroll observer rebuild (mode-aware `bind` or `bind(null)` + `bind(list)` inside `setOptions({mode})`).
  - *Rejected:* Tearing down and recreating the WebGL context on every mode switch (unnecessary GPU/shader re-init cost when cycling Modes 2–4); reparenting a live canvas across `#rlist` and `.rail-session-panel` without re-bind (risks `IntersectionObserver`/resize observer staleness).

## Constraints

- **Implementation Conventions manuals (`AGENTS.md`, read before editing matching paths):**
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`) — keep `dashboard-config-manifest.json`, `dashboard-settings-catalog.json`, `dashboard_config.go`, `dashboard_settings_config.go`, `settings-description-digests.json`, all 11 `wsi18n/tables/*.json`, and `generate-package-assets.py` output in sync.
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`) — use borderless Material tonal surface tokens (`--wb-card`, `--wb-topic`, `--wb-fg`, `--wb-muted-fg`, `--wb-primary`, `--wb-line`, `--wb-shadow`), preserve light/dark theme readability, and avoid boxy outlines or pure `#fff` body ink.
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`) — strict ESM TypeScript (`erasableSyntaxOnly`, `.ts` relative imports), run `npm run verify` and `node build.mjs` into `assets/generated/` without committing generated `.mjs` files.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — zero forced synchronous reflows on scroll/resize/mode-switch, no per-frame disk I/O, pause offscreen/hidden animations, and mitigate `backdrop-filter: blur(8px)` compositor cost over the live WebGL/3D canvas (`contain: layout style paint` on frosted cards, GPU-friendly layer isolation, and throttling/preserving idle scenic cadence per `performance.md` & `261127-bug-ws-dashboard-session-reentry-freeze` Phase 4).
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — preserve `T0` transparent config fallback and unknown-key preservation.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — event-driven synchronization and bounded waits in Go tests; no raw `time.Sleep`.
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`) — shipped text/assets must remain downstream-neutral with zero devenv-only references.
- **Shell i18n bundle contract:** `TestCompanionShellDropsSettingsStrings` (`agents-plugin-tool/internal/wsdashboard/companion_config_test.go:78-108`) enforces that only explicitly allowlisted `js.settings.*` prefixes (`companionShellSettingsKeepPrefixes`) enter the shell bundle. Add `"js.settings.key.dashboard.companion_window_mode."` cleanly without leaking other `js.settings.*` strings.
- **CSS & layout collision guards:** Respect pinned selectors in `css_collision_test.go` and Variant D shell rail layout (`dashboard-ide-shell.css:630-670`, `.rcap` bottom offset, `.rail-splitter` 4px right trim via `VRM_SPLITTER_TRIM_PX`, and `@media (max-width: 1599.98px)` mobile drawer hiding).
- **Go & cross-platform verification:** Run Go builds and tests locally (`go test`, `GOOS=windows go vet ./...`), iterating on targeted packages first before final `-race` / broader runs, with optional remote Windows smoke when configured.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)

## Prior Art

- Approved interactive v3 visual reference: [index.html](../../assets/mockups/261202/companion-window-modes/index.html) ([styles.css](../../assets/mockups/261202/companion-window-modes/styles.css), [app.js](../../assets/mockups/261202/companion-window-modes/app.js), commit `314f61951`).
- Predecessor 2-tier Scene/View & scroll parity: `261202-feat-companion-3d-scene-views-and-scroll`, `da57d35ed` (`controller.ts` zero-damping parity).
- Existing companion stage layout & resize control: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js`, `dashboard-companion-stage-window.js`, `dashboard-rail.css`.

## Prior Decisions

- 261202-feat-companion-3d-scene-views-and-scroll (2026-12-02, Decisions): "2-Tier Scene / View Configuration & Compatibility Tier (T0 Transparent)" — bearing: supports
- 058ef3fa (2026-12-02, commit): "Use scene anchor plus fixed dock framing and hover parallax without the legacy rail scroll frustum" — bearing: constrains
- 601f11c7 (2026-12-02, commit): "Use aperture-coupled scroll elevation rather than full list scroll range" — bearing: superseded for Modes 2–4 by `(191)=a` (short lists swinging through the full scenic range over a few pixels of scroll is the accepted behavior for fixed-bay/full-rail modes)
- da57d35ed (2026-12-02, commit): "match legacy scroll elevation parity without damping" — bearing: constrains
- 314f61951 (2026-12-02, commit): "upgrade companion-window-modes to 4-mode v3 workbench" — bearing: supports
- 261127-bug-ws-dashboard-session-reentry-freeze (2026-11-27, Decisions): "Compatibility tier — T0 transparent" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/, agents-plugin-tool/frontend/, ai-docs/assets/mockups/261202/companion-window-modes/ |
| scope.surface | cross-module | config manifest, MCP/dashboard configuration, dashboard assets, frontend TypeScript, and browser/unit tests |
| scope.new_public_symbol | yes | planned exported `CompanionWindowModeKey` in agents-plugin-tool/internal/wsdashboard/companion_config.go |
| scope.new_type_contract | yes | planned `CompanionConfig.WindowMode` and mode-aware `Initial`/`Handle.setOptions` in agents-plugin-tool/frontend/src/companion-scene/types.ts |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/companion-stage/window-geometry.test.ts, agents-plugin-tool/frontend/src/companion-stage-window.test.ts, agents-plugin-tool/frontend/src/companion-scene/controller.test.ts, agents-plugin-tool/internal/wsdashboard/companion_stage_window_browser_test.go |
| complexity.reuse_points | confirmed | reuses existing `scrollLock`, stage-window `bind`/mount flow, companion settings catalog, and config transfer mechanisms |
| complexity.side_effect_risk | high | mode switching changes DOM placement, pointer-event routing, WebGL/3D binding, resize limits, and scroll behavior |
| risk.correctness | high | four elevation curves, fixed/full-panel visibility, z-order, and portrait rendering must remain consistent |
| risk.fit | moderate | extends established companion scene/config/settings patterns across several modules |
| risk.test | high | requires TypeScript, Node, Go, and headless Chromium visual/interaction/performance verification |
| risk.security_or_contract | moderate | adds a global config enum and explicitly targets T0 unknown-key compatibility and shipped dashboard assets |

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
   - When `canWrite()` is true and `scene !== "off"` (matching the exact Scene/View coupling pattern at `dashboard-companion-menu.js:56-98`, where `dashboard.companion_stage_scene_view` is hidden when `scene === "off"`), render a `dashboard.companion_window_mode` `<label>` + `<select>` control in `.ws-companion-menu` alongside the existing Scene / View selectors, posting `{ scope: "global", key: "dashboard.companion_window_mode", value }` via `setConfig`, preserving focus across SSE rebuilds and showing error toast `js.companion.settings_failed` on failure.
   - Apply `data-companion-window-mode="<mode>"` on `#rail` **only** while `stageScene !== "off"` AND VRM is docked in `rail-slot` (and clear otherwise) from `dashboard-companion-stage.js` / `stageWindow` on initial mount and `apply(next)` so CSS and TypeScript controllers observe the active mode synchronously.

#### Verification
- Local Go & asset verification (with optional remote Windows smoke when configured):
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (`scripts/generate-package-assets.py` not found; repository script: `agents-plugin-tool/scripts/generate-package-assets.py`)
  - `go test -count=1 ./internal/mcp ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage` (covers `39` dashboard key count, catalog/manifest parity, T0 fallback & unknown-key preservation, and `TestCompanionShellDropsSettingsStrings`).
  - `GOOS=windows go vet ./...`
- Local Node tests:
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion.test.js agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js` (covers Settings row rendering/dimming, quick menu `canWrite()` gating, mode selection, and `POST /api/config/set`).

### Result (7d230cb17) - 2026-12-02

- Landed `dashboard.companion_window_mode` (enum `bottom|scene-front|menu-slot|menu-full`, default `bottom`, global) across manifest, `CompanionWindowModeKey`/`CompanionConfig.WindowMode`, `manifestGlobalOnlyKeys`, `dashboardCompanionConfig`, settings catalog, 11 locale tables, description digests, and package assets; shell keep-prefix added for the quick-menu labels.
- Settings row in `BODY_KEYS`, dimmed + `cs-coupled` while scene is `off`; quick-menu select shown only for `canWrite() && scene !== "off"`, posting `{scope:"global"}` via `setConfig`.
- `#rail[data-companion-window-mode]` is set by `stageWindow.sync()` only while the bay is active (scene on, `rail-slot` dock, slot > 0) and cleared otherwise; unknown values normalize to `bottom`.
- T0: absent/invalid value falls back to `entry.Default`; unknown keys survive unrelated override writes (new tests in `dashboard_companion_test.go`).
- Deviation (cosmetic): `wsconfigservice/transfer_portability.go` also needed the key registration (mirrors the predecessor) for the `companion/portable` audit.
- Verification: `generate-package-assets.py --check` ok; targeted `go test ./internal/mcp` (Companion|DashboardConfig|DashboardSettings|TransferPortability|SettingsDescriptions) ok; `./internal/wsi18n`, `./internal/wspackage`, `./internal/wsconfigservice` ok; `GOOS=windows go vet ./...` ok; Node companion+settings suites 364/364 after the develop merge (`cfc8ca1ef`).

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
     - Update `bind()` (`:188-207`) so `IntersectionObserver` observes `bay` against `#rlist` only in Mode 1 (`bottom`) and against `bay.parentElement` (`.rail-session-panel`) or layout bounds in Modes 2–4. Because `bind()` at `:188-189` early-returns when `next === list`, mode switches crossing Mode 1 <-> Modes 2–4 must force an observer rebuild (mode-aware `bind` or `bind(null)` + `bind(list)` inside `setOptions({mode})`).
   - `frontend/src/companion-scene/controller.ts`:
     - Accept/update `mode` via `Initial` and `setOptions({ ..., mode })` (with `types.ts` update).
     - Update `readScrollTarget()` (`:219-221`) to compute full-scroll elevation (`distance / maxScroll`) in Modes 2–4 and `1×` aperture elevation in Mode 1, preserving zero damping (`scrollCur = scrollTarget`) from `da57d35ed`.
     - Update `measure()` (`:66-82`) and `IntersectionObserver` (`:237-243`) for fixed/full-panel bay placement in Modes 2–4 so `colosseum` and `moraine` keep rendering when scrolled and handle portrait aspect ratios cleanly in Mode 4 (`menu-full`). Force visibility/scroll observer rebuild on Mode 1 <-> Modes 2–4 transitions despite the `next === list` early-return at `:222-223` (mode-aware `bind` or `bind(null)` + `bind(list)` inside `setOptions({mode})`).
   - Add TypeScript unit tests (`window-geometry.test.ts`, `companion-stage-window.test.ts` / `controller.test.ts`) verifying Mode 1 vs. Modes 2–4 elevation curves, `uWin.z === 0` in Modes 2–4, zero-overflow `#rlist` (`maxScroll === 0` -> `elevation === 0`), and `measure()` visibility in fixed-bay and full-rail modes.
   - Run `npm --prefix agents-plugin-tool/frontend run verify` and `node agents-plugin-tool/frontend/build.mjs`.
2. **Stage Window Bay Placement & Resize Range (`dashboard-companion-stage-window.js`, `dashboard-companion-stage-layout.js`):**
   - `dashboard-companion-stage-window.js`:
     - In Mode 1 (`bottom`), keep `.rail-companion-window` inside `#rlist` (`list.append(bay)`, `list.dataset.companionWindow = ""`).
     - In Modes 2–4 (`scene-front`, `menu-slot`, `menu-full`), mount the fixed scenic bay (`div.rail-companion-window` / fixed frame containing `<canvas>` and `.ws-companion-window-scrim` for Modes 3–4 contrast) directly inside `.rail-session-panel` (sibling of `#rlist`), remove `list.dataset.companionWindow`, and pass `mode` into `engine.mount` / `module.mount` and `setOptions`, preserving the WebGL context when switching between Modes 2, 3, and 4 and performing a clean re-bind when transitioning between Mode 1 and Modes 2–4.
   - `dashboard-companion-stage-layout.js` & `dashboard-companion-stage.js`:
     - Split scenic bay height (`--companion-scene-bay`, `ws.companion.sceneBayHeight`, `184–480px`, default `320px`) from VRM character height (`--companion-slot`, `ws.companion.vrmHeight`, existing `vrmSizing` `152–360px` / `maxRailH` bounds at `dashboard-companion-stage-layout.js:502-506,680-686`).
     - In Mode 1 (`bottom`), `.ws-companion-resize` remains bound to `vrmSizing` (`--companion-slot`, `152px` min) with 100% legacy behavior preserved.
     - In Modes 2–3 (`scene-front`, `menu-slot`), `.ws-companion-resize` (`z: 35`, `pointer-events: auto`) controls **only** `--companion-scene-bay` (`184–480px`, `ws.companion.sceneBayHeight`) without stretching VRM character height.
     - In Modes 2–4 (`scene-front`, `menu-slot`, `menu-full`), provide a dedicated compact **character crown resize grab handle** near the VRM character's head/crown (`z: 35`, interactive on hover/pointer drag while keeping non-handle overlay space `pointer-events: none`) bound to `vrmSizing` (`--companion-slot` / `ws.companion.vrmHeight`), remaining available in Mode 4 even when `.ws-companion-resize` is hidden (`S.grip.hidden = true` / CSS `display: none`).
     - Verify `.ws-companion-hit`, `.ws-companion-laptop-hit`, `.ws-companion-unread-pop`, `.ws-companion-dock` gear, and `.rcap` (`dashboard-ide-shell.css:633-637`) sit cleanly in z-order above `.ws-companion` / `#rlist` without blocking row clicks or wheel pass-through.
3. **4-Mode CSS Layering, Soft Mask Fade & Floating Frosted Cards (`dashboard-rail.css`, `dashboard-companion.css`, `dashboard-ide-shell.css`):**
   - Implement exact z-layering, alpha mask fades, bottom scroll spacers (`max(calc(var(--companion-scene-bay) - 16px), var(--companion-slot))` in Mode 2, `max(calc(var(--companion-scene-bay) + 14px), calc(var(--companion-slot) + 16px))` in Mode 3, `calc(var(--companion-slot) + 16px)` in Mode 4), symmetric `8px` gutters & transparent `8px` scrollbar, `10px` card border-radius (`overflow: hidden` / `overflow: clip` where sticky), `72%` card opacity, `8px` `backdrop-filter`, `18%` scrim, `8px` card gap, and light/dark token fidelity deriving light-theme frosted card surface and tonal hairline borders from `ai-docs/manuals/dashboard-style.md` CSS tokens (e.g., `color-mix(in srgb, var(--wb-card) 72%, transparent)` and `--wb-line` tonal equivalent) rather than hardcoded dark `rgb(28 30 35 / 0.72)`.
   - Apply `contain: layout style paint` on frosted cards, GPU-friendly layer isolation, and idle scenic cadence throttling/preservation per `performance.md` & `261127-bug-ws-dashboard-session-reentry-freeze`; preserve `prefers-reduced-motion: reduce`, `:root[data-animation-paused]`, and `@media (max-width: 1599.98px)` drawer behavior; guard against forced synchronous layout/reflows on scroll and resize (`performance.md` `## Frontend Minimal Updates`).

#### Verification
- Frontend TypeScript & Node suites:
  - `npm --prefix agents-plugin-tool/frontend run verify` and `node agents-plugin-tool/frontend/build.mjs --check`
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion*.test.js`
- Local Go + headless Chromium browser verification (with optional remote Windows smoke when configured):
  - Run `go test -count=1 ./internal/wsdashboard ./internal/mcp` (including `css_collision_test.go`, `companion_stage_window_browser_test.go`, `companion_scene_browser_test.go`) and `GOOS=windows go vet ./...`.
  - **Side-by-side visual & interactive verification against [index.html](../../assets/mockups/261202/companion-window-modes/index.html) (`314f61951`):**
    1. Capture live Chromium screenshots of all 4 modes (`bottom`, `scene-front`, `menu-slot`, `menu-full`) at scroll top (`elevation = 1`), mid (`0.5`), and bottom (`0`) and compare side by side against the approved v3 mockup.
    2. **Mode 4 portrait full-rail aspect ratio check:** Verify both legacy WebGL shaders (e.g., `meadow`, `cloud`) and 3D `companion-scene` (`colosseum`, `moraine`) render cleanly without horizon distortion, clipping, or camera framing failure across the tall narrow portrait aspect ratio of `.rail-session-panel`.
    3. **Mode 2 & Mode 3 interaction & independent resize check:** Verify wheel-scroll passes through the `pointer-events: none` scenic bay (`z: 20`) in Mode 2, scrolling to bottom lifts the last workspace item / `.rws-unreg` above the fade mask and character for full clickability, `.ws-companion-resize` (`z: 35`) drags `--companion-scene-bay` smoothly across `184–480px` (`ws.companion.sceneBayHeight`) without stretching the VRM character, the crown resize grab handle (`z: 35`) independently resizes `--companion-slot` (`ws.companion.vrmHeight`) within `vrmSizing` bounds, both keys persist across reload, and Mode 1 preserves its `152px` legacy minimum unchanged.
    4. **Modes 3–4 legibility, Mode 4 clearance & click-through check:** Verify floating frosted cards (`72%` opacity via `dashboard-style.md` tokens in both dark and light themes, `8px` blur, `18%` scrim, `10px` radius, `8px` symmetric gutters) maintain text contrast over busy daytime/golden scenic backgrounds, clicks on workspace rows behind the transparent VRM overlay (`z: 30`) route cleanly, and Mode 4 hides `.ws-companion-resize` while keeping the crown resize grab handle active and using dynamic `calc(var(--companion-slot) + 16px)` bottom clearance.
    5. **Performance & forced-reflow check:** Measure scroll, resize, and mode-switch passes in Chromium to verify zero forced synchronous reflows during scroll/mode switch and smooth 60fps scroll without `>50ms` LoAF spikes under `backdrop-filter: blur(8px)` + `contain: layout style paint` over the animated canvas.

### Result (d879f60a6) - 2026-12-02

- **Engine (`d32b8902b`):** `window-geometry.ts` adds `WindowMode`, `isFixedWindowMode`, `toWindowMode`, and `scrollElevation(..., fullScroll, out?)`. Mode 1 output is bit-identical to `scrollLock`, including overscroll. Modes 2–4 use `distance / maxScroll` with offset 0, so `uWin.z = 0` and `projection(..., 0)`. The legacy stage and the 3D controller take `mode` at mount and through `setOptions({mode})`. Fixed modes clip and observe against `bay.parentElement`. A bottom<->fixed switch rebinds the observers; fixed<->fixed switches only refresh. The GL context is never recreated. Scrolling stays undamped. Decision: `portraitFov()` widens the vertical fov below aspect 0.6, because at a 300x900 panel the 26° dock fov left only about 8.8° horizontally. Mode 1 never reaches that threshold.
- **Placement and resize (`b3692ca70`):** In Modes 2–4 the bay node (with its canvas) moves into `.rail-session-panel`, gains `.ws-companion-window-scrim`, and gets `setOptions({mode})` after the move. A mode change during an async mount is reconciled before bind. The new `dashboard-companion-stage-bay.js` (`C.stageBay`) owns `ws.companion.sceneBayHeight` (184–480px, default 320, capped to the panel height). It writes `--companion-scene-bay` on `#rail` and `.ws-companion` and mirrors `data-window-mode` onto `.ws-companion`. `resizeControl` now takes multiple grips with a per-grip `active(el)`:
  - `.ws-companion-resize` drives `vrmHeight` in Mode 1 and the scene bay in Modes 2–3, and is hidden in Mode 4.
  - The new `.ws-companion-crown-resize` drives `vrmHeight` in Modes 2–4.
- **CSS:** The new `dashboard-companion-window-modes.css` scopes every rule to a fixed mode. It implements the §1 z-orders, 72/64px mask fades, `max(...)` bottom paddings, 8px gutter and gap, and token-based frosted cards: `color-mix(--wb-card 72%)`, `--wb-line` hairline, `blur(8px)`, `contain: layout style paint`. Mode 1 CSS is untouched.
- **Verification fixes (`d879f60a6`):**
  - The scene-front grip hit band moved below the bay top so it no longer covers the last row.
  - A measured `--companion-list-scrollbar` keeps the card gutters symmetric under overlay scrollbars.
  - Mode 4 `.rhd` gets an opaque `--wb-card` background.
  - The grip is visible at rest (.28).
  - `bay.layout` moved to the end of the layout pass, removing a forced reflow on every bay-drag frame.
- **Verification:**
  - `TestCompanionWindowModesBrowser` (new; meadow plus colosseum; every Phase 2 Verification item 1–4 assertion, including click/wheel pass-through, last-row/`.rws-unreg` clickability, split drag persistence across reload, the Mode 1 152px minimum, and translucent light/dark cards): PASS.
  - Node `frontend-companion*` 257/257 at `d879f60a6`; companion plus settings 364/364 after the merge.
  - `npm run verify` 304/304; `build.mjs --check` ok; `generate-package-assets.py --check` ok; `GOOS=windows go vet ./...` ok.
- **Visual comparison** (captures outside the repo; differences are only mockup SVG art, fonts and fixture content):
  - compared `/tmp/wm-captures/live-dark-{meadow,colosseum}-<mode>-{top,mid,bottom}.png` vs `/tmp/wm-captures/mock-<mode>-{top,mid,bottom}.png` (the mockup is `ai-docs/assets/mockups/261202/companion-window-modes/index.html`): bottom match, scene-front match, menu-slot match, menu-full match.
  - Light theme and the Mode 4 portrait check (meadow, cloud, colosseum, moraine) read cleanly.
- **Performance** (Chromium tracing plus LoAF):
  - Companion forced style/layout inside LoAF is 0ms in every pass.
  - Grip/crown drags and pinned-mode scrolling produce 0 LoAF.
  - The 3D scene's own render produces one 77–86ms LoAF on Mode 1 re-entry and on 3D mode switches. It is not caused by forced layout, and the same render path predates this ticket.
- **Pre-existing failures, not caused by this ticket:**
  - `TestCSSClassesDoNotCollideAcrossModules`, `TestRailNavigationClick`, `TestRailRowsClientRecovery` and `TestRailMarkupHostedSessions` also fail at the pre-ticket base `5b7843ad3`.
  - The 10 `TestCompanion{BodyClickMessengerKnock,ClipV2,Settings,SettingsVrmAndTheme,StageWindow,VrmBadge,Vrm,VrmRailDock,VrmStep4Phase1,VrmPhase3Motion}Browser` tests also fail at `5b7843ad3` with the pre-ticket frontend build.
- **Review (lite):** No Critical or Important findings. One Minor: the 3D hover-parallax `pointerHost` is captured at mount, so after a Mode 1 to fixed-mode switch it listens on `#rlist` rather than the panel.
