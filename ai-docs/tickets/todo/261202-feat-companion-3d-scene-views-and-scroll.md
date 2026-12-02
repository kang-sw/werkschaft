---
title: "3D 컴패니언 2단 장면/뷰 전환, 우클릭 메뉴 제어 및 스크롤 연동"
---

# 3D Companion 2-Tier Scene/View Architecture, Right-Click Menu Controls, and `#rlist` Scroll Wiring

## Background

The 3D companion scenic window (`colosseum` and `moraine`) currently exposes only a flat `dashboard.companion_stage_scene` selector with a single hardcoded camera/elevator loop:

- **No per-scene viewpoint selection.** Colosseum uses a fixed shaft at `(0, 46)` with an autonomous 3-stop dwell loop (`agents-plugin-tool/frontend/src/companion-scene/colosseum/elevator.ts`), ignoring `#rlist` scroll position.
- **No quick switching from the companion stage.** Users must open Settings to switch scenes, while the companion right-click menu (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-menu.js`) exposes only dock/reset/hide/settings/reload actions.
- **Scene visual & motion gaps.** In `agents-plugin-tool/frontend/src/companion-scene/controller.ts:117`, `fx?.update(camera, engine.size.H)` omits `uExclude`, allowing petals to pass inside the Colosseum glass cabin; the live Colosseum elevator still places front shaft columns at `z = -1.55`, uses 4-mullion spacing, lacks retro-glare suppression in `GLASS_FRAG`, and Moraine has no `#rlist` scroll-elevation curve.

This ticket ports the approved 5-viewpoint Colosseum scroll-ascent design from [index.html](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/index.html), introduces a 2-tier **Scene -> View** configuration and UI (Settings + companion right-click menu), wires `#rlist` scroll progress into both 3D scenes, and fixes the cabin petal intrusion and Colosseum/Moraine visual framing.

## Decisions

### 1. 2-Tier Scene / View Configuration & Compatibility Tier (`(142)=b`, T0 Transparent)

- **Two global-only, portable keys:**
  - Keep `dashboard.companion_stage_scene` (`type: "enum"`, `default: "off"`, `default_scope: "global"`, `companion/portable`) unchanged as the **Scene** key.
  - Add `dashboard.companion_stage_scene_view` (`type: "string"`, `default: ""`, `default_scope: "global"`, `companion/portable`) as the **View** key.
- **Why `type: "string"` instead of `type: "enum"`:**
  - `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go:76-82` enforces `control: "choice"` for every `enum` entry. View options depend dynamically on the active Scene (`colosseum` has 5 views, `moraine` has 1, legacy 2D scenes and `off` have 0), so a single static manifest `enum` would show cross-scene choices or fail when future scenes/views are added.
  - Using `type: "string"` allows `dashboard-settings-catalog.json` to declare a custom/filtered view row (rendered dynamically by `dashboard-settings-companion.js` against the active scene's view catalog) while keeping manifest validation permissive for future view IDs.
- **Compatibility Tier — T0 (transparent):**
  - **Old binary reading new config (`dashboard.companion_stage_scene_view` present):** Verified at `agents-plugin-tool/internal/mcp/dashboard_companion_test.go:424-450` — old binaries preserve unknown keys in global `overrides` untouched across reads and unrelated scalar writes, and ignore unknown keys when building `CompanionConfig`.
  - **New binary reading old config (`dashboard.companion_stage_scene_view` absent):** Resolves to `""` (empty string), which runtime view resolution maps to the active scene's default view (`views[0]`).
  - **Future scene/view IDs:** Keeping `dashboard.companion_stage_scene_view` as `type: "string"` ensures future views remain T0 without manifest enum rejections or schema bumps.

### 2. Declarative Per-Scene View Registry & Non-Destructive Fallback

- Each 3D scene module declares an ordered `views` catalog (`id`, `labelKey`, plus scene-specific camera/shaft/shadow parameters), with `views[0]` as the default view:
  - **`colosseum` (5 views ported verbatim from [viewpoints.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs)):**
    1. `grand-rim` (default; mockup `id: "A"`, `key: "rim"` — Grand Rim Panorama)
    2. `sunbeam` (mockup `id: "B"`, `key: "sunbeam"` — Inner Bowl Sunbeam Diagonal)
    3. `arch-portal` (mockup `id: "C"`, `key: "portal"` — Monumental Arch Portal Reveal; `cascade` override `{ center: [-125, 8, 100], radius: 110 }`)
    4. `facade` (mockup `id: "D"`, `key: "facade"` — Exterior Facade Cantilever; `cascade` override `{ center: [-130, 10, -20], radius: 125 }`)
    5. `sky-crown` (mockup `id: "E"`, `key: "crown"` — Sky-Crown High Belvedere; `cascade` override `{ center: [-180, 8, -90], radius: 130 }`)
    *(Note: port all `shaft`, `psiRef`, `keys.{y,psi,tilt,fov}`, and `cascade` values verbatim from `viewpoints.mjs`.)*
  - **`moraine` (1 view):**
    1. `outlook` (default — Rockpile Outlook)
- **Non-destructive runtime fallback (`views.find(v => v.id === requested) ?? views[0]`):**
  - Switching `dashboard.companion_stage_scene` does **not** issue a second HTTP write to clear or overwrite `dashboard.companion_stage_scene_view`.
  - Unknown or foreign view IDs (e.g., `"arch-portal"` while `moraine` is active) resolve cleanly to `views[0]` in `controller.ts` and the active scene, and switching back to `colosseum` restores the user's saved Colosseum view automatically.
- **Single source of truth for metadata:** Expose shared scene-view metadata (ordered view IDs and `labelKey`s per scene) so `dashboard-settings-companion.js`, `dashboard-companion-menu.js`, and the TypeScript scene modules stay in 100% parity, enforced by an automated parity test.
- **Rejected alternative:** Storing per-scene map keys (`companion_stage_scene_view.<scene>`) or mutating `stage_scene_view` on every Scene change — rejected because it adds selector family complexity/extra HTTP writes and loses the user's chosen Colosseum view when briefly toggling to Moraine or Off.

### 3. Dashboard UI: Settings & Companion Right-Click Quick Menu (`(142)=b`)

- **Settings UI (`dashboard-settings-companion.js`):**
  - Place `dashboard.companion_stage_scene_view` immediately after `dashboard.companion_stage_scene` in `BODY_KEYS` (`renderBodyGroup`), dynamically populated from the active scene's view catalog.
  - Dim the view row (`dim(row, true)` + `cs-coupled`) when the active scene is non-3D (`off` or 2D legacy) or declares `<= 1` view (e.g., `moraine`).
  - Reflect live SSE `ws-companion-config` updates (when changed from the right-click menu or another tab).
- **Companion Right-Click Quick Menu (`dashboard-companion-menu.js`, `dashboard-companion-stage.js`):**
  - Pass live config getter (`getConfig: () => S.currentConfig`) and config write helper into `C.quickMenu(...)`.
  - Gate selectors on `canWrite()` (`data-sysopen` attribute on `<html>`, matching `TrustedWrite(r)` in `agents-plugin-tool/internal/wsdashboard/config_routes.go:393`).
  - Render compact **Scene** and (when the active scene has declared views) **View** `<label>` + `<select>` controls inside `.ws-companion-menu`, reusing existing `.ws-companion-menu label` and `.ws-companion-menu select` rules (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion.css:242-254`).
  - Mutations issue `POST /api/config/set` with `{ scope: "global", key, value }`, which triggers `d.refreshCompanion()` (`config_routes.go:535-538`) -> SSE `ws-companion-config` (`dashboard-stream.js:632-636`) -> live stage & Settings sync. On HTTP/network error, display toast `js.companion.settings_failed` (`agents-plugin-tool/internal/wsi18n/tables/en.json:785`).
  - **Shell i18n constraint:** `frame_assets.go:138` and `page_format.go:104` strip `js.settings.*` from the shell i18n bundle via `wsi18n.ScriptExcept(lang.Code, "js.settings.")` / `ScriptExceptKeeping`, verified by `TestCompanionShellDropsSettingsStrings` (`companion_config_test.go:78-97`). Update `ScriptExceptKeeping` (and `frame_assets.go` + `TestCompanionShellDropsSettingsStrings`) to retain only the specific `js.settings.key.dashboard.companion_stage_scene*` choice/label keys needed by the quick menu (or expose dedicated `js.companion.*` keys while keeping general `js.settings.*` dropped in `TestCompanionShellDropsSettingsStrings`).
  - Preserve existing menu dismissal (outside `pointerdown`, `Escape`), keyboard accessibility (`ContextMenu`, `Shift+F10`, focus management), and existing `frontend-companion.test.js` / browser test contracts.

### 4. `#rlist` Scroll-Height Wiring (`(141)=a`) & Scene Visual Fixes (`(143)=a`)

- **`#rlist` scroll spring in `controller.ts`:**
  - Compute normalized scroll target `maxScroll > 0 ? clamp(list.scrollTop / maxScroll, 0, 1) : 0` where `maxScroll = list.scrollHeight - list.clientHeight`.
  - Smooth with critically damped spring (`OMEGA = 7`, 4 substeps per frame, matching [app.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/app.mjs#L205-L224)).
  - Pass scroll progress into `SceneInstance.update(frame)` and apply camera pose overrides (`yaw`, `pitch`, `fov`).
  - When `#rlist` does not overflow (`scrollHeight <= clientHeight`), settle cleanly at `s = 0` (Frame 0 grand opening composition) rather than running an autonomous elevator ride loop.
- **Colosseum elevator & shader fixes (ported from [elevator.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/elevator.mjs) and [viewpoints.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs)):**
  - Rear-mast shaft columns (`MAST_Z0 = 1.45, MAST_Z1 = 3.05`), side-only diagonal bracing, and open front mullions (`MULLIONS_OPEN = [Math.PI / 2, Math.PI, (3 * Math.PI) / 2]`) so no steel bars cross the docked 240x256 lens.
  - `GLASS_FRAG` retro-glare suppression (`retro = smoothstep(0.05, 0.6, dot(uSunDir, v))`) and HDR sun-reflection sky luminance cap (`0.35 / max(eL, 1e-3)`).
  - Per-viewpoint shaft `{ x, z, heading, levels, cascade }`, updating `engine.setShadows` and `engine.invalidateShadows` on view switches.
  - Fritsch-Carlson monotone-cubic curves (`y`, `psi`, `tilt`, `fov`).
- **Cabin petal exclusion (`controller.ts:117` & `particles.ts`):**
  - Pass the Colosseum glass cabin exclusion sphere (`uExclude = (wx, wy, wz, 1.45)` centered at cabin-local `(0, 1.2, 0.1)`, matching `app.mjs:432-434` and `particles.ts:74,105,151-155`) into `fx?.update(camera, engine.size.H, exclude)` so petals never clip inside the cabin.
- **Moraine `#rlist` scroll curve (`moraine/index.ts`):**
  - Map `s in [0, 1]` to a gentle alpine elevation/pitch/FOV lift toward the Ten Peaks while keeping the camera strictly inside the cleared foreground corridor (`|x - 8| < 2.6`, `25 < z < 36` per `moraine/scenery.ts:131`, above `H(x, z)`, `camera.position.y >= 0.05`).

## Constraints

- **Implementation Conventions manuals** (read before editing matching paths):
  - `ai-docs/manuals/config-settings-ui.md` — catalog, manifest, `CompanionConfig`, digest fixture, 11-locale parity, and `generate-package-assets.py`.
  - `ai-docs/manuals/frontend-typescript.md` — TypeScript authoring under `agents-plugin-tool/frontend/src/`, `npm run verify`, and `node build.mjs` into `agents-plugin-tool/internal/wsdashboard/assets/generated/`.
  - `ai-docs/manuals/release-compatibility.md` — T0 compatibility verification.
  - `ai-docs/manuals/performance.md` — no per-frame disk I/O or extra allocations inside render loops; pre-allocate scratch `Vector3`/`Vector4`.
  - `ai-docs/manuals/testing.md` — event-driven synchronization and bounded waits in tests.
  - `ai-docs/manuals/dashboard-style.md` — tonal surface styling and existing `.ws-companion-menu` CSS tokens.
- **Go test execution on Windows:** Run all Go tests on `w5090` via `D:/sys_lock.sh remote w5090 run ...` — never run local Windows `go test` (AhnLab V3 interference).
- **Package asset generation:** Run `agents-plugin-tool/scripts/generate-package-assets.py` after editing `agents-plugin-wsflow/dashboard-config-manifest.json` and verify with `--check`.
- **Shell bundle i18n constraint:** Respect `TestCompanionShellDropsSettingsStrings` (`companion_config_test.go:78-97`) while ensuring the companion quick menu has translated Scene/View labels across all 11 locales.

## Prior Art

- Approved interactive visual reference: [index.html](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/index.html) ([viewpoints.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs), [elevator.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/elevator.mjs), [app.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/app.mjs)).
- Existing 3D companion scene configuration pattern: `CompanionStageSceneKey`, `CompanionStageSceneTodKey`, `CompanionStageSceneQualityKey` in `companion_config.go`, `dashboard_config.go`, `dashboard_settings_config.go`, and `dashboard-settings-companion.js`.

## Phases

### Phase 1: 2-Tier Scene/View Config, Settings UI, and Companion Right-Click Menu

#### Scope
1. **Manifest, Go Config & 11-Locale i18n Parity (`config-settings-ui.md`):**
   - `agents-plugin-wsflow/dashboard-config-manifest.json`: add `dashboard.companion_stage_scene_view` (`type: "string"`, `default: ""`, `default_scope: "global"`).
   - `agents-plugin-tool/internal/wsdashboard/companion_config.go`: add `CompanionStageSceneViewKey = "dashboard.companion_stage_scene_view"`, add to `IsCompanionConfigKey`, add `StageSceneView string \`json:"stageSceneView"\`` to `CompanionConfig`.
   - `agents-plugin-tool/internal/mcp/dashboard_config.go`: register `wsdashboard.CompanionStageSceneViewKey` in `manifestGlobalOnlyKeys`.
   - `agents-plugin-tool/internal/mcp/dashboard_settings_config.go`: populate `StageSceneView: text(wsdashboard.CompanionStageSceneViewKey)` in `dashboardCompanionConfig`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`: insert `dashboard.companion_stage_scene_view` immediately after `dashboard.companion_stage_scene` (`section: "companion"`, `control: "text"` — rendered dynamically as a per-scene view selector by `dashboard-settings-companion.js`).
   - `agents-plugin-tool/internal/mcp/config_transfer_audit_test.go`: add `"dashboard.companion_stage_scene_view": "companion/portable"`.
   - `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go`: include `dashboard.companion_stage_scene_view` in companion catalog checks.
   - `agents-plugin-tool/internal/mcp/dashboard_companion_test.go`: verify T0 unknown-key preservation/fallback and global-only validation for `CompanionStageSceneViewKey`.
   - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales: `de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`): add label/description for `dashboard.companion_stage_scene_view`, view option labels (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`, `outlook`), and any quick-menu Scene/View field labels (`js.companion.scene`, `js.companion.scene_view` or kept keys).
   - `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`: update via `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1`.
   - `agents-plugin-tool/scripts/generate-package-assets.py`: regenerate embedded package assets and verify `--check`.
2. **Settings UI (`dashboard-settings-companion.js`, `dashboard-settings.js`):**
   - Place `dashboard.companion_stage_scene_view` immediately after `dashboard.companion_stage_scene` in `BODY_KEYS` (`renderBodyGroup`).
   - Replace/render its control as a dynamic `<select>` populated from the shared scene-view registry for the active `effectiveValue(ctx, "dashboard.companion_stage_scene")`, resolving unknown/foreign stored values cleanly to the active scene's default view (`views[0]`).
   - Dim the row when the active scene is not 3D or has `<= 1` view (`scene !== "colosseum" || ...` / `views.length <= 1`), and update live on SSE `ws-companion-config`.
   - Expose shared scene-view metadata (scene -> ordered `[{ id, labelKey }]`) from a shared companion asset or `WsSettingsCompanion` / `WsCompanion` registry with a parity test against the TypeScript scene view tables.
3. **Companion Right-Click Quick Menu (`dashboard-companion-menu.js`, `dashboard-companion-stage.js`, `frame_assets.go`, `page_format.go`):**
   - Update `C.quickMenu(...)` signature/options in `dashboard-companion-stage.js` and `dashboard-companion-menu.js` to accept `getConfig: () => S.currentConfig` and a config-write helper.
   - When `canWrite()` (`data-sysopen`), render compact **Scene** and (when the active scene has declared views) **View** `<label>` + `<select>` controls in `.ws-companion-menu`, reusing `.ws-companion-menu label` / `.ws-companion-menu select` (`dashboard-companion.css:242-254`).
   - Ensure shell i18n access cleanly serves Scene/View labels without breaking `TestCompanionShellDropsSettingsStrings` (`frame_assets.go:138`, `page_format.go:104`, `companion_config_test.go:78-97`).
   - On select change, `POST /api/config/set` with `{ scope: "global", key, value }`; on error show `window.WsToast?.show(wsT("js.companion.settings_failed"), { kind: "error" })` (or `notice("settings_failed")`).
   - Preserve existing menu open/close, keyboard shortcuts, focus restoration, and `frontend-companion.test.js` hooks.

#### Verification
- Remote Go tests on `w5090`:
  - `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && python3 scripts/generate-package-assets.py --check && go test ./internal/mcp ./internal/wsdashboard ./internal/wsi18n"`
- Frontend Node tests:
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion.test.js agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js`
  - Assert scene/view metadata parity across `dashboard-settings-companion.js`, `dashboard-companion-menu.js`, and TS scene definitions.

### Phase 2: 3D Scene View Registry, `#rlist` Scroll Wiring, Visual Fixes, and Verification

#### Scope
1. **Stage Window & Scene Controller View Wiring (`dashboard-companion-stage-window.js`, `dashboard-companion-stage.js`, `types.ts`, `controller.ts`):**
   - Pass `view: () => S.currentConfig.stageSceneView || ""` into `stageWindow` (`dashboard-companion-stage.js:312-319`) and forward `view` in `Initial` and `setOptions({ tod, quality, view })` (`dashboard-companion-stage-window.js`, `types.ts`, `controller.ts`).
   - In `controller.ts`, maintain `#rlist` scroll target `scrollTop / maxScroll` (or `0` when `scrollHeight <= clientHeight`) smoothed by the critically damped spring (`OMEGA = 7`, 4 substeps per frame; reset/snap cleanly on `reducedMotion`).
   - Pass `{ scroll, view, ... }` (or extended `Frame`) to `scene.update(frame)`, apply camera pose overrides (`yaw`, `pitch`, `fov`) returned/updated by the scene, and pass `scene.exclude?.()` (cabin exclusion sphere) as the 3rd argument to `fx?.update(camera, engine.size.H, exclude)` (`controller.ts:117`).
   - Support switching views within the active scene (`scene.setView?.(viewId)` or `setOptions({ view })` + `engine.setShadows(...)` + `engine.invalidateShadows()`), falling back cleanly via `views.find(v => v.id === requested) ?? views[0]` without reloading the WebGL scene.
2. **Colosseum 5-Viewpoint Port & Visual Fixes (`frontend/src/companion-scene/colosseum/{elevator,elevator-shaders,index}.ts`):**
   - Port `MAST_Z0 = 1.45, MAST_Z1 = 3.05`, side-only diagonal bracing, `MULLIONS_OPEN = [Math.PI / 2, Math.PI, (3 * Math.PI) / 2]`, and parameterized `{ x, z, heading, baseY, levels, mullions }` from [elevator.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/elevator.mjs).
   - Port `GLASS_FRAG` retro-glare suppression (`retro = smoothstep(0.05, 0.6, dot(uSunDir, v))`) and HDR reflection luminance cap (`0.35 / max(eL, 1e-3)`) from `elevator.mjs` into `elevator-shaders.ts`.
   - Port the 5 views (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`), Fritsch-Carlson monotone-cubic `curve(keys, s)`, and per-view `shaft` / `cascade` / `levels` from [viewpoints.mjs](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs) into `colosseum/index.ts`.
   - Expose cabin exclusion sphere (`uExclude` centered at cabin-local `(0, 1.2, 0.1)`, radius `1.45`) so petals never enter the glass cabin.
   - Update `colosseum/scene.test.ts` to cover view switching, fallback to `grand-rim`, scroll-height `s = 0..1` curves, shadow cascade overrides, and zero-overflow `s = 0` rest.
3. **Moraine View Declaration & `#rlist` Scroll Curve (`frontend/src/companion-scene/moraine/index.ts`):**
   - Declare the `outlook` view (`views: [{ id: "outlook", labelKey: ... }]`) and implement `update(frame)` mapping `s in [0, 1]` to a gentle alpine elevation/pitch/FOV lift toward the Ten Peaks strictly inside the cleared foreground corridor (`|x - 8| < 2.6`, `25 < z < 36` per `moraine/scenery.ts:131`, above `H(x, z)`, `camera.position.y >= 0.05`).
   - Add unit tests in `moraine/scene.test.ts` verifying `outlook` default/fallback and corridor bounds across `s in [0, 1]`.
4. **Generated TS Bundle Build:**
   - Run `npm run verify` and `node build.mjs` in `agents-plugin-tool/frontend` to refresh `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`.

#### Verification
- Frontend TypeScript & unit tests (`agents-plugin-tool/frontend`):
  - `npm run verify` (`tsc` typecheck + `node --test "src/**/*.test.ts"`)
  - `node build.mjs && node build.mjs --check`
- Remote Go + Playwright/headless Chromium visual verification on `w5090` (or headless Chromium with SwiftShader):
  - Settings 2-tier Scene/View selector behavior (dimming on `off`/2D/`moraine`, dynamic 5 views on `colosseum`, live SSE sync).
  - Companion right-click menu Scene+View switching (`canWrite()` gated, `POST /api/config/set`, live update, error toast on failure).
  - `#rlist` scroll-driven ascent in Colosseum (all 5 views) and Moraine, zero-overflow `#rlist` resting at `s = 0`, and zero petal intrusion inside the Colosseum glass cabin.
  - **Visual reference comparison:** Capture docked/wide screenshots across all 5 Colosseum viewpoints (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`) at `s = 0` and `s = 1` and perform a side-by-side comparison against [index.html](file:///D:/Workspace/Repos/devenv/ai-docs/assets/mockups/261202/colosseum-viewpoints/index.html) (`ai-docs/assets/mockups/261202/colosseum-viewpoints/`) to confirm framing, mast/mullion clearance, and glare suppression match the approved mockup.
