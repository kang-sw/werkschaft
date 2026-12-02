---
title: "3D 컴패니언 2단 장면/뷰 전환, 우클릭 메뉴 제어 및 스크롤 연동"
related:
  261201-feat-ws-companion-3d-docked-background-scenes: predecessor (builds on its 3D scenes; Decision 4 supersedes its fixed framing and auto-ride)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e2d6d35c9ecacef9
sage-review-completeness-reviewed: e2d6d35c9ecacef9
completed: 2026-12-02
---

# 3D Companion 2-Tier Scene/View Architecture, Right-Click Menu Controls, and `#rlist` Scroll Wiring

## Background

The 3D companion scenic window (`colosseum` and `moraine`) currently exposes only a flat `dashboard.companion_stage_scene` selector with a single hardcoded camera/elevator loop:

- **No per-scene viewpoint selection.** Colosseum uses a fixed shaft at `(0, 46)` with an autonomous 3-stop dwell loop (`agents-plugin-tool/frontend/src/companion-scene/colosseum/elevator.ts`), ignoring `#rlist` scroll position.
- **No quick switching from the companion stage.** Users must open Settings to switch scenes, while the companion right-click menu (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-menu.js`) exposes only dock/reset/hide/settings/reload actions.
- **Scene visual & motion gaps.** In `agents-plugin-tool/frontend/src/companion-scene/controller.ts:117`, `fx?.update(camera, engine.size.H)` omits `uExclude`, allowing petals to pass inside the Colosseum glass cabin; the live Colosseum elevator still places front shaft columns at `z = -1.55`, uses 4-mullion spacing, lacks retro-glare suppression in `GLASS_FRAG`, and Moraine has no `#rlist` scroll-elevation curve.

This ticket ports the approved 5-viewpoint Colosseum scroll-ascent design from [index.html](../../assets/mockups/261202/colosseum-viewpoints/index.html), introduces a 2-tier **Scene -> View** configuration and UI (Settings + companion right-click menu), wires `#rlist` scroll progress into both 3D scenes, and fixes the cabin petal intrusion and Colosseum/Moraine visual framing.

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
  - **`colosseum` (5 views ported verbatim from [viewpoints.mjs](../../assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs)):**
    1. `grand-rim` (default; mockup `id: "A"`, `key: "rim"` — Grand Rim Panorama; `cascade` override `{ center: [20, 8, -110], radius: 130 }`)
    2. `sunbeam` (mockup `id: "B"`, `key: "sunbeam"` — Inner Bowl Sunbeam Diagonal; `cascade: null` keeps the default ring cascade, centre `(0, 8, 12)`, r `128`)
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
  - **(178) Metadata lands in Phase 1 [technical]:** Phase 1 creates both the single plain-JS registry (one definition shared by Settings and the quick menu) and a TypeScript id/labelKey table `agents-plugin-tool/frontend/src/companion-scene/views.ts` (scene -> ordered `[{ id, labelKey }]`), and the parity test lands in Phase 1. Phase 2 scene modules import their ordered ids from `views.ts` and attach camera/shaft parameters by id. Rejected: deferring the parity assertion to Phase 2 — Phase 1 would ship a registry with nothing to check it against. Between the phases the View selector writes a key the renderer does not yet read; that is an accepted interim state (T0, no visible breakage).
  - `labelKey` for a view is `js.settings.key.dashboard.companion_stage_scene_view.<viewId>` (e.g. `….grand-rim`), alongside the existing `js.settings.key.dashboard.companion_stage_scene.<sceneId>` scene labels.
- **Rejected alternative:** Storing per-scene map keys (`companion_stage_scene_view.<scene>`) or mutating `stage_scene_view` on every Scene change — rejected because it adds selector family complexity/extra HTTP writes and loses the user's chosen Colosseum view when briefly toggling to Moraine or Off.

### 3. Dashboard UI: Settings & Companion Right-Click Quick Menu (`(142)=b`)

- **Settings UI (`dashboard-settings-companion.js`):**
  - Place `dashboard.companion_stage_scene_view` immediately after `dashboard.companion_stage_scene` in `BODY_KEYS` (`renderBodyGroup`), dynamically populated from the active scene's view catalog.
  - Dim the view row (`dim(row, true)` + `cs-coupled`) when the active scene is non-3D (`off` or 2D legacy) or declares `<= 1` view (e.g., `moraine`).
  - Reflect live SSE `ws-companion-config` updates (when changed from the right-click menu or another tab).
- **Companion Right-Click Quick Menu (`dashboard-companion-menu.js`, `dashboard-companion-stage.js`):**
  - Pass live config getter (`getConfig: () => S.currentConfig`) and config write helper into `C.quickMenu(...)`.
  - Gate selectors on `canWrite()` (`data-sysopen` attribute on `<html>`, matching `TrustedWrite(r)` in `agents-plugin-tool/internal/wsdashboard/config_routes.go:393`).
    - **(180) Read-only sessions omit the rows [technical]:** when `canWrite()` is false the Scene/View rows are not rendered at all, so the menu stays exactly as it is today. Rejected: rendering them disabled — an inert control with no explanation, and it changes the read-only menu's layout. A test pins the omission.
  - Render compact **Scene** and (when the active scene has declared views) **View** `<label>` + `<select>` controls inside `.ws-companion-menu`, reusing existing `.ws-companion-menu label` and `.ws-companion-menu select` rules (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion.css:242-254`).
    - **(179) Scene option source [technical]:** the menu's Scene `<select>` lists the same choices, in the same order, as the Settings Scene row (`dashboard-settings-companion.js`, including `off` and the 2D legacy scenes), labelled from the existing `js.settings.key.dashboard.companion_stage_scene.<choice>` strings. Rejected: a 3D-only list — the menu would be unable to show or restore the current value when a 2D scene or `off` is active. The View `<select>` lists the active scene's views from the shared registry; its row is omitted when the active scene declares `<= 1` view.
  - Mutations issue `POST /api/config/set` with `{ scope: "global", key, value }`, which triggers `d.refreshCompanion()` (`config_routes.go:535-538`) -> SSE `ws-companion-config` (`dashboard-stream.js:632-636`) -> live stage & Settings sync. On HTTP/network error, display toast `js.companion.settings_failed` (`agents-plugin-tool/internal/wsi18n/tables/en.json:785`).
  - **Shell i18n constraint:** `frame_assets.go:138` and `page_format.go:104` strip `js.settings.*` from the shell i18n bundle via `wsi18n.ScriptExcept(lang.Code, "js.settings.")` / `ScriptExceptKeeping`, verified by `TestCompanionShellDropsSettingsStrings` (`companion_config_test.go:78-97`). **(179) Kept-prefix route [technical]:** switch `frame_assets.go:138` from `ScriptExcept` to `ScriptExceptKeeping`, and extend `page_format.go:104`'s keep list, with keep prefixes exactly `js.settings.key.dashboard.companion_stage_scene.` and `js.settings.key.dashboard.companion_stage_scene_view.` (trailing dots, so `_tod.` / `_quality.` stay dropped). Field labels reuse each key's `.label`. Update `TestCompanionShellDropsSettingsStrings` to assert those two prefixes survive while every other `js.settings.*` key (including `companion_stage_scene_tod.` / `_quality.`) is still dropped. Rejected: dedicated `js.companion.*` duplicates — they would copy every scene/view label into 11 more locale entries with no single source.
  - Preserve existing menu dismissal (outside `pointerdown`, `Escape`), keyboard accessibility (`ContextMenu`, `Shift+F10`, focus management), and existing `frontend-companion.test.js` / browser test contracts.

### 4. `#rlist` Scroll-Height Wiring (`(141)=a`) & Scene Visual Fixes (`(143)=a`)

- **Supersedes (user-confirmed via `(141)=a`):** this deliberately reverses two earlier settlements — the "fixed dock framing … without the legacy rail scroll frustum" of commit 058ef3fa, and the Colosseum "3-level glass elevator (auto-ride …)" with fixed docked framing `1.7 / 1.38 / 26` recorded in `261201-feat-ws-companion-3d-docked-background-scenes` (Result 4df3d0e7e). Scroll progress now drives the camera; the autonomous ride loop is removed.

- **`#rlist` scroll spring in `controller.ts`:**
  - Compute normalized scroll target `maxScroll > 0 ? clamp(list.scrollTop / maxScroll, 0, 1) : 0` where `maxScroll = list.scrollHeight - list.clientHeight`.
  - Smooth with critically damped spring (`OMEGA = 7`, 4 substeps per frame, matching [app.mjs](../../assets/mockups/261202/colosseum-viewpoints/app.mjs#L205-L224)).
  - Pass scroll progress into `SceneInstance.update(frame)` and apply camera pose overrides (`yaw`, `pitch`, `fov`).
  - When `#rlist` does not overflow (`scrollHeight <= clientHeight`), settle cleanly at `s = 0` (Frame 0 grand opening composition) rather than running an autonomous elevator ride loop.
  - **(177) Spring timing [technical]:** the spring integrates on the controller's raw clamped `dt` (`controller.ts:90`), not on `frame.dt`, which is `0` while idle (`controller.ts:102`) — otherwise a scroll during idle pacing would never settle. Under `prefers-reduced-motion` the spring snaps (`cur = target`, `vel = 0`) and the `#rlist` scroll listener forces a frame (`refresh(true)`) so the single reduced-motion frame shows the new position; the existing non-forced `refresh()` (`controller.ts:214`) would otherwise leave a stale frame. Rejected: integrating on `frame.dt` — stalls when idle.
- **(175) Scene -> controller camera pose contract [technical]:** `Frame` gains `scroll` (smoothed `s`) and `view` (requested id). A scene that drives the camera exposes a pre-allocated `pose: { yaw: number; pitch: number; fov: number }` object on its `SceneInstance` and mutates it inside `update(frame)`; the controller reads it after `update`. A scene without `pose` keeps today's `dock` framing. Rejected: `update(frame)` returning a fresh pose object — a per-frame allocation (`ai-docs/manuals/performance.md`). Mapping, from [viewpoints.mjs](../../assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs#L12-L18) and [app.mjs](../../assets/mockups/261202/colosseum-viewpoints/app.mjs#L240-L259):
  - `pose.yaw = rad(psiRef - psi)`, `pose.pitch = -rad(tilt)`, `pose.fov = fov` (replaces `dock.fov`); camera point/target keep the controller's existing anchor-local orbit formula with `dock.dist` / `dock.height`.
  - Cabin floor `y` comes from the curve and is applied by the scene to its elevator/anchor inside `update`, never by the controller.
- **(176) Parallax and hand-held breathing [announced]:** port the mockup's composition gains — `yaw = pose.yaw + px * 0.02 + hy`, `pitch = pose.pitch + py * 0.01 + hp`, with the breathing terms `hy`/`hp` from [app.mjs](../../assets/mockups/261202/colosseum-viewpoints/app.mjs#L243-L248) — replacing the live `0.036` / `0.018` gains (`controller.ts:106`) for every scene. Citation: the approved mockup states the gains are "kept tiny so the measured composition is what ships", and Phase 2 verification compares captures against it. Breathing is driven by `frame.time`, so it is already `0` under reduced motion.
- **Colosseum elevator & shader fixes (ported from [elevator.mjs](../../assets/mockups/261202/colosseum-viewpoints/elevator.mjs) and [viewpoints.mjs](../../assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs)):**
  - Rear-mast shaft columns (`MAST_Z0 = 1.45, MAST_Z1 = 3.05`), side-only diagonal bracing, and open front mullions (`MULLIONS_OPEN = [Math.PI / 2, Math.PI, (3 * Math.PI) / 2]`) so no steel bars cross the docked 240x256 lens.
  - `GLASS_FRAG` retro-glare suppression (`retro = smoothstep(0.05, 0.6, dot(uSunDir, v))`) and HDR sun-reflection sky luminance cap (`0.35 / max(eL, 1e-3)`).
  - Per-viewpoint shaft `{ x, z, heading, levels, cascade }`, updating `engine.setShadows` and `engine.invalidateShadows` on view switches.
  - Fritsch-Carlson monotone-cubic curves (`y`, `psi`, `tilt`, `fov`).
- **(173) Mockup world landmarks [announced]:** port the world deltas from the approved mockup's [colosseum.mjs](../../assets/mockups/261202/colosseum-viewpoints/colosseum.mjs#L796-L940) that the views frame and the live scene lacks — Arch of Constantine (`ARCH = { x: -125, z: 118, face: -30 }`), Temple of Venus and Roma (`TEMPLE = { x: -168, z: -96, face: 120 }`), Forum colonnade fragments, Arch of Titus, Via di San Gregorio / Via Sacra cypresses, and the extra pine avenues — and expose the terrain `groundHeight(x, z)` (today a private closure in `colosseum/cityscape.ts`) so each shaft's `baseY = groundHeight(x, z)` (`colosseum.mjs:1002`). Citation: `arch-portal`, `facade` and `sky-crown` are composed around these landmarks in `viewpoints.mjs` ("the Arch of Constantine frames the head…", "clear of the Temple of Venus and Roma…", "over the Temple of Venus and Roma and the Forum"), and Phase 2 verification compares all five views side by side with the mockup; without them three views frame empty ground. Keep every source file under the 40960-LF-byte limit (058ef3fa), splitting into a new `colosseum/landmarks.ts` as needed.
- **Cabin petal exclusion (`controller.ts:117` & `particles.ts`):**
  - Pass the Colosseum glass cabin exclusion sphere (`uExclude = (wx, wy, wz, 1.45)` centered at cabin-local `(0, 1.2, 0.1)`, matching `app.mjs:432-434` and `particles.ts:74,105,151-155`) into `fx?.update(camera, engine.size.H, exclude)` so petals never clip inside the cabin.
- **Moraine `#rlist` scroll curve (`moraine/index.ts`):**
  - Map `s in [0, 1]` to a gentle tilt/FOV lift toward the Ten Peaks through the `pose` contract (175).
  - **(181) Moraine "lift" is tilt + FOV [technical]:** with the anchor fixed and the controller's orbit formula (`y = dock.height + sin(pitch) * dock.dist`), the Moraine curve is a tilt-up toward the Ten Peaks plus an FOV change; camera height follows only the small coupled orbit change (dist `1.85`). Rejected: adding an independent camera-height offset to `pose` — raising the camera over the fixed avatar looks down onto its head and breaks the docked composition, and no approved Moraine mockup asks for it.
  - **(174) Camera bound [technical]:** the camera stays within the rock-free 3.4 m clearing around the anchor (`Math.hypot(x - 8, z - 36) < 3.4`, `moraine/scenery.ts:130`) and at least `0.05` m above `H(x, z)` at its position, while the lens sightline (camera -> look target, heading `-z`) stays inside the cleared lens corridor over its first 11 m: every sightline point with `25 < z < 36` has `|x - 8| < 2.6` (`moraine/scenery.ts:131`). The anchor itself does not move (the avatar sits on the slab). Rejected: bounding the camera position by the `:131` corridor — the docked camera already sits at anchor-local `+z` `dist 1.85` (`moraine/index.ts:95`), i.e. `z ≈ 37.85`, outside it at `s = 0`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)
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

- Approved interactive visual reference: [index.html](../../assets/mockups/261202/colosseum-viewpoints/index.html) ([viewpoints.mjs](../../assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs), [elevator.mjs](../../assets/mockups/261202/colosseum-viewpoints/elevator.mjs), [app.mjs](../../assets/mockups/261202/colosseum-viewpoints/app.mjs)).
- Existing 3D companion scene configuration pattern: `CompanionStageSceneKey`, `CompanionStageSceneTodKey`, `CompanionStageSceneQualityKey` in `companion_config.go`, `dashboard_config.go`, `dashboard_settings_config.go`, and `dashboard-settings-companion.js`.

## Prior Decisions

- 058ef3fa (2026-12-02, commit): "Use scene anchor plus fixed dock framing and hover parallax without the legacy rail scroll frustum. Match hidden/drawer/intersection pauses, 30/6 fps pacing, one reduced-motion frame..." — bearing: contradiction-candidate
- 058ef3fa (2026-12-02, commit): "Private quality, resource, scheduler, post-shader and fake-runtime modules keep ... explicit while preserving every file below 40960 LF bytes." — bearing: constrains
- a5e8a0e8 (2026-12-02, commit): "Generation guards suppress stale lighting/fallback callbacks and dispose late mounts before binding. Keep colosseum/moraine switches within the live 3D handle, and push only changed time/quality options." — bearing: constrains
- 261201-feat-ws-companion-3d-docked-background-scenes (2026-12-02, Result 4df3d0e7e): "3-level glass elevator (auto-ride paused idle/hidden/reduced) ... docked framing `1.7 / 1.38 / 26`" — bearing: contradiction-candidate
- 261201-feat-ws-companion-3d-docked-background-scenes (2026-12-02, Result a5e8a0e8c): "new global-only T0 keys `dashboard.companion_stage_scene_tod` ... and `dashboard.companion_stage_scene_quality` ... default `balanced`" — bearing: supports
- a6af3650 (2026-12-02, commit): "Deduplicates sceneResources into companion-scene/resources.ts via EngineApi while keeping colosseum and moraine lazy chunks free of Three.js runtime code" — bearing: constrains
- 261201-feat-ws-companion-3d-docked-background-scenes (2026-12-01, Decisions): "Per-scene lazy ESM chunks sharing `companion-vrm-runtime.mjs` ... strict TypeScript under `agents-plugin-tool/frontend/src/` compiled by `frontend/build.mjs`" — bearing: constrains
- b18c1a01 (2026-12-02, commit): "Recorded settled 2-tier Scene/View architecture (... `dashboard.companion_stage_scene_view` as type: string, T0 transparent)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | manifest, wsdashboard Go/JS/CSS/JSON assets, mcp Go, wsi18n tables (11), frontend/src/companion-scene/{controller,types,particles,views}.ts, colosseum/{index,elevator,elevator-shaders,cityscape}.ts (+ amphitheatre.ts or new landmarks.ts), moraine/index.ts |
| scope.surface | cross-module | new config key dashboard.companion_stage_scene_view; CompanionConfig.StageSceneView; C.quickMenu options; Options/Initial/SceneInstance in types.ts |
| scope.new_public_symbol | yes | CompanionStageSceneViewKey, CompanionConfig.StageSceneView (agents-plugin-tool/internal/wsdashboard/companion_config.go), dashboard.companion_stage_scene_view |
| scope.new_type_contract | yes | Initial and setOptions gain view; Frame gains scroll and view; SceneInstance gains views, setView, exclude, pose (agents-plugin-tool/frontend/src/companion-scene/types.ts#L11-L85) |
| scope.test_surface | existing | colosseum/scene.test.ts, moraine/scene.test.ts, controller.test.ts, frontend-companion.test.js, frontend-settings.test.js, companion_config_test.go, dashboard_companion_test.go |
| complexity.reuse_points | confirmed | particles.update already accepts exclude (particles.ts#L151-L154); ScriptExceptKeeping (wsi18n/i18n.go#L365); mockup viewpoints.mjs, elevator.mjs, app.mjs read |
| complexity.side_effect_risk | moderate | shared controller render loop, shader and elevator rebuild, shell i18n bundle trimming, and generated bundles all change at once |
| risk.correctness | high | camera curves, shadow cascade swaps, scroll spring, and shader/mast ports must match the mockup; only a real WebGL pass confirms |
| risk.fit | moderate | scroll-driven camera overrides fixed dock framing and auto-ride from 058ef3fa and 4df3d0e7e |
| risk.test | moderate | unit tests cover pure curves; visual parity and SSE sync need Chromium on w5090 |
| risk.security_or_contract | moderate | T0 config key, canWrite-gated POST /api/config/set from the menu, shell i18n must still drop js.settings.* |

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
   - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales: `de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`): add `js.settings.key.dashboard.companion_stage_scene_view.{label,description}` and the view option labels `js.settings.key.dashboard.companion_stage_scene_view.{grand-rim,sunbeam,arch-portal,facade,sky-crown,outlook}`; the quick menu reuses these and the existing `companion_stage_scene.*` strings (no new `js.companion.*` label keys, (179)).
   - `agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`: update via `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1`.
   - `agents-plugin-tool/scripts/generate-package-assets.py`: regenerate embedded package assets and verify `--check`.
2. **Settings UI (`dashboard-settings-companion.js`, `dashboard-settings.js`):**
   - Place `dashboard.companion_stage_scene_view` immediately after `dashboard.companion_stage_scene` in `BODY_KEYS` (`renderBodyGroup`).
   - Replace/render its control as a dynamic `<select>` populated from the shared scene-view registry for the active `effectiveValue(ctx, "dashboard.companion_stage_scene")`, resolving unknown/foreign stored values cleanly to the active scene's default view (`views[0]`).
   - Dim the row when the active scene is not 3D or has `<= 1` view (`scene !== "colosseum" || ...` / `views.length <= 1`), and update live on SSE `ws-companion-config`.
   - Expose shared scene-view metadata (scene -> ordered `[{ id, labelKey }]`) as one plain-JS registry consumed by both `dashboard-settings-companion.js` and `dashboard-companion-menu.js` (location — a shared companion asset or `WsSettingsCompanion` / `WsCompanion` — is the implementer's choice, provided both pages load it), and add the TypeScript id/labelKey table `agents-plugin-tool/frontend/src/companion-scene/views.ts` (Decision 2, (178)).
3. **Companion Right-Click Quick Menu (`dashboard-companion-menu.js`, `dashboard-companion-stage.js`, `frame_assets.go`, `page_format.go`):**
   - Update `C.quickMenu(...)` signature/options in `dashboard-companion-stage.js` and `dashboard-companion-menu.js` to accept `getConfig: () => S.currentConfig` and a config-write helper.
   - When `canWrite()` (`data-sysopen`), render compact **Scene** and (when the active scene declares `> 1` view) **View** `<label>` + `<select>` controls in `.ws-companion-menu`, reusing `.ws-companion-menu label` / `.ws-companion-menu select` (`dashboard-companion.css:242-254`). Scene choices mirror the Settings Scene row (179). When `canWrite()` is false, omit both rows (180).
   - Shell i18n via the kept-prefix route (Decision 3, (179)): `frame_assets.go:138` -> `ScriptExceptKeeping`, `page_format.go:104` keep list, keep prefixes `js.settings.key.dashboard.companion_stage_scene.` and `js.settings.key.dashboard.companion_stage_scene_view.`; update `TestCompanionShellDropsSettingsStrings` (`companion_config_test.go:78-97`) to assert those survive and all other `js.settings.*` keys are dropped.
   - On select change, `POST /api/config/set` with `{ scope: "global", key, value }`; on error show `window.WsToast?.show(wsT("js.companion.settings_failed"), { kind: "error" })` (or `notice("settings_failed")`).
   - Preserve existing menu open/close, keyboard shortcuts, focus restoration, and `frontend-companion.test.js` hooks.

#### Verification
- Remote Go tests on `w5090`:
  - `D:/sys_lock.sh remote w5090 run "cd agents-plugin-tool && python3 scripts/generate-package-assets.py --check && go test ./internal/mcp ./internal/wsdashboard ./internal/wsi18n"`
- Frontend Node tests:
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion.test.js agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js`
  - Assert scene/view metadata parity between the shared JS registry (as consumed by `dashboard-settings-companion.js` and `dashboard-companion-menu.js`) and `frontend/src/companion-scene/views.ts` (178), and that every `labelKey` exists in all 11 locale tables.
  - Assert the quick menu omits the Scene/View rows when `data-sysopen` is absent (180), lists the Settings Scene choices (179), omits the View row for `moraine`, and posts `{ scope: "global", key, value }`.
- Frontend TS (`agents-plugin-tool/frontend`): `npm run verify` (covers the new `views.ts`).

### Result (5e45e83b) - 2026-12-02

- **Landed (`5e5d9e57`, `183f10d8`, plus review/test follow-ups `00077280`, `390c4301`, `5e45e83b`):**
  - Added global-only T0 string key `dashboard.companion_stage_scene_view` (`default: ""`, `default_scope: "global"`, `companion/portable`) across `agents-plugin-wsflow/dashboard-config-manifest.json`, `companion_config.go`, `dashboard_config.go`, `dashboard_settings_config.go`, `transfer_portability.go`, `dashboard-settings-catalog.json`, `settings-description-digests.json`, and all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), plus kept-prefix shell i18n routing in `frame_assets.go` and `page_format.go` (`js.settings.key.dashboard.companion_stage_scene.` and `js.settings.key.dashboard.companion_stage_scene_view.`).
  - Added shared scene/view metadata (`assets/dashboard-companion-scenes.js` and `frontend/src/companion-scene/views.ts`), wired Settings dynamic View `<select>` (dimmed for `<= 1` view, non-destructive foreign-view fallback, draft-safe & section-scoped live SSE `ws-companion-config` sync in `dashboard-settings.js` while keeping `settings-transfer-hooks.test.cjs` slice intact), and wired `canWrite()`-gated Scene/View `<select>` controls with focus preservation, global `POST /api/config/set`, and `WsToast`/`notice` error handling in `dashboard-companion-menu.js` and `dashboard-companion-stage.js`.
  - Updated `wsi18n/keys_test.go` `jsKey` scanner to allow hyphens in view IDs (`grand-rim`, `arch-portal`, `sky-crown`) and updated dashboard manifest key counts (`36` -> `37`) in `dashboard_config_test.go` and `dashboard_settings_config_test.go`.
- **Verification:**
  - Remote `w5090`: `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check` exit 0; `go vet ./internal/wsi18n ./internal/wspackage ./internal/wsconfigservice ./internal/wsdashboard ./internal/mcp` exit 0; `go test -count=1 ./internal/wsi18n ./internal/wspackage ./internal/wsconfigservice` PASS (`7.3s`, `0.02s`, `0.10s`); `go test -count=1 ./internal/wsdashboard -run "TestCompanion|TestDashboardAsset|TestSettings|TestGeneratedAsset|TestConfig|TestEphemeralTrigger"` PASS (`34.3s`); `go test -v -count=1 ./internal/mcp -run "TestShippedDashboardManifests|TestDashboard|TestConfigTransfer|TestSettingsDescription"` PASS (`51.6s`, after full `internal/mcp` run passed every other test).
  - Local Node: `node --test agents-plugin-tool/internal/wsdashboard/testdata/settings-transfer-hooks.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion.test.js` 83/83 PASS; all 5 touched dashboard Node suites 126/126 PASS (including JS/TS/manifest/11-locale parity, read-only omission, focus preservation, and draft-safe SSE sync).
  - Live headless Chromium quick-menu verification confirmed 10 scenes, 5 Colosseum views, Moraine single-select omission, read-only zero-select omission, global `POST /api/config/set`, and HTTP 500 error toast.
- **Decisions:**
  - Grandfathered pre-existing oversized files (`dashboard-settings.js`, `pages.go`, existing test files) with surgical edits while keeping all newly added files strictly below 40,960 LF bytes.
  - Guarded `syncCompanion` live re-renders in `dashboard-settings.js` to companion sections with no unsaved drafts, and placed the `change` listener and `hasUnsavedDrafts()` below `openTransfer` so `settings-transfer-hooks.test.cjs` keeps its exact `transferDraftSelector` slice.

### Phase 2: 3D Scene View Registry, `#rlist` Scroll Wiring, Visual Fixes, and Verification

#### Scope
1. **Stage Window & Scene Controller View Wiring (`dashboard-companion-stage-window.js`, `dashboard-companion-stage.js`, `types.ts`, `controller.ts`):**
   - Pass `view: () => S.currentConfig.stageSceneView || ""` into `stageWindow` (`dashboard-companion-stage.js:312-319`) and forward `view` in `Initial` and `setOptions({ tod, quality, view })` (`dashboard-companion-stage-window.js`, `types.ts`, `controller.ts`).
   - In `controller.ts`, maintain `#rlist` scroll target `scrollTop / maxScroll` (or `0` when `scrollHeight <= clientHeight`) smoothed by the critically damped spring (`OMEGA = 7`, 4 substeps per frame), integrated on the raw clamped `dt`; under reduced motion snap to target and force a frame from the scroll listener (177).
   - Extend `Frame` with `scroll` and `view`; after `scene.update(frame)` read the scene's pre-allocated `pose` (`yaw`, `pitch`, `fov`) when present, else keep `dock` framing (175); compose `yaw = pose.yaw + px * 0.02 + hy`, `pitch = pose.pitch + py * 0.01 + hp` with the mockup breathing terms, replacing the `0.036` / `0.018` gains (176); and pass `scene.exclude?.()` (cabin exclusion sphere) as the 3rd argument to `fx?.update(camera, engine.size.H, exclude)` (`controller.ts:117`).
   - Support switching views within the active scene (`scene.setView?.(viewId)` or `setOptions({ view })` + `engine.setShadows(...)` + `engine.invalidateShadows()`), falling back cleanly via `views.find(v => v.id === requested) ?? views[0]` without reloading the WebGL scene.
2. **Colosseum 5-Viewpoint Port & Visual Fixes (`frontend/src/companion-scene/colosseum/{elevator,elevator-shaders,index}.ts`):**
   - Port `MAST_Z0 = 1.45, MAST_Z1 = 3.05`, side-only diagonal bracing, `MULLIONS_OPEN = [Math.PI / 2, Math.PI, (3 * Math.PI) / 2]`, and parameterized `{ x, z, heading, baseY, levels, mullions }` from [elevator.mjs](../../assets/mockups/261202/colosseum-viewpoints/elevator.mjs).
   - Port `GLASS_FRAG` retro-glare suppression (`retro = smoothstep(0.05, 0.6, dot(uSunDir, v))`) and HDR reflection luminance cap (`0.35 / max(eL, 1e-3)`) from `elevator.mjs` into `elevator-shaders.ts`.
   - Port the 5 views (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`), Fritsch-Carlson monotone-cubic `curve(keys, s)`, and per-view `shaft` / `cascade` / `levels` from [viewpoints.mjs](../../assets/mockups/261202/colosseum-viewpoints/viewpoints.mjs) into `colosseum/index.ts`.
   - Expose cabin exclusion sphere (`uExclude` centered at cabin-local `(0, 1.2, 0.1)`, radius `1.45`) so petals never enter the glass cabin.
   - Port the mockup world landmarks from [colosseum.mjs](../../assets/mockups/261202/colosseum-viewpoints/colosseum.mjs#L796-L940) — Arch of Constantine, Temple of Venus and Roma, Forum colonnade fragments, Arch of Titus, Via di San Gregorio / Via Sacra cypresses, extra pine avenues — into `colosseum/cityscape.ts` / `amphitheatre.ts` or a new `colosseum/landmarks.ts`, and expose `groundHeight(x, z)` from `cityscape.ts` so each shaft uses `baseY = groundHeight(x, z)` (173). Every file stays below 40960 LF bytes.
   - Update `colosseum/scene.test.ts` to cover view switching, fallback to `grand-rim`, scroll-height `s = 0..1` curves, shadow cascade overrides, and zero-overflow `s = 0` rest.
3. **Moraine View Declaration & `#rlist` Scroll Curve (`frontend/src/companion-scene/moraine/index.ts`):**
   - Declare the `outlook` view (ids/labelKey from `views.ts`) and implement `update(frame)` mapping `s in [0, 1]` through `pose` to a gentle tilt-up and FOV change toward the Ten Peaks (no independent camera-height offset, (181)), within the (174) bound: camera inside the 3.4 m anchor clearing (`scenery.ts:130`) and `>= H(x, z) + 0.05`, lens sightline inside the `|x - 8| < 2.6` corridor for `25 < z < 36` (`scenery.ts:131`).
   - Add unit tests in `moraine/scene.test.ts` verifying `outlook` default/fallback and the (174) bound across `s in [0, 1]`, including `s = 0` (today's docked position).
4. **Generated TS Bundle Build:**
   - Run `npm run verify` and `node build.mjs` in `agents-plugin-tool/frontend` to refresh `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`.

#### Verification
- Frontend TypeScript & unit tests (`agents-plugin-tool/frontend`):
  - `npm run verify` (`tsc` typecheck + `node --test "src/**/*.test.ts"`), with `controller.test.ts` covering: spring settles on raw `dt` while idle, reduced-motion snap plus forced frame on scroll, `pose` read after `update` (dock framing when absent), and the third `exclude` argument to `fx.update`.
  - `node build.mjs && node build.mjs --check`
- Remote Go + Playwright/headless Chromium visual verification on `w5090` (or headless Chromium with SwiftShader):
  - Settings 2-tier Scene/View selector behavior (dimming on `off`/2D/`moraine`, dynamic 5 views on `colosseum`, live SSE sync).
  - Companion right-click menu Scene+View switching (`canWrite()` gated, `POST /api/config/set`, live update, error toast on failure).
  - `#rlist` scroll-driven ascent in Colosseum (all 5 views) and Moraine, zero-overflow `#rlist` resting at `s = 0`, and zero petal intrusion inside the Colosseum glass cabin.
  - **Visual reference comparison:** Capture docked/wide screenshots across all 5 Colosseum viewpoints (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`) at `s = 0` and `s = 1` and perform a side-by-side comparison against [index.html](../../assets/mockups/261202/colosseum-viewpoints/index.html) (`ai-docs/assets/mockups/261202/colosseum-viewpoints/`) to confirm framing, mast/mullion clearance, glare suppression, and the ported landmarks (Arch of Constantine in `arch-portal`, Temple of Venus and Roma in `facade` / `sky-crown`) match the approved mockup.

### Result (00077280) - 2026-12-02

- **Landed (`dbccf6be`, `11ee06c3`, `bb0c9cad`, `00077280`):**
  - Wired `view` through `dashboard-companion-stage.js`, `dashboard-companion-stage-window.js`, `types.ts`, and `controller.ts`; implemented the `#rlist` critically damped scroll spring (`OMEGA = 7`, 4 substeps on raw clamped `dt`, reduced-motion snap + forced frame), mockup parallax (`0.02`/`0.01`) and breathing, post-`update` `pose` read with `dock` fallback, 3rd `exclude` arg to `fx.update`, and live `setView` switching with `engine.setShadows` + `engine.invalidateShadows`.
  - Ported Colosseum 5 viewpoints (`grand-rim`, `sunbeam`, `arch-portal`, `facade`, `sky-crown`), Fritsch-Carlson monotone-cubic curves, rear-mast shaft (`MAST_Z0 = 1.45, MAST_Z1 = 3.05`), side-only bracing, `MULLIONS_OPEN`, `GLASS_FRAG` retro-glare suppression & HDR cap, isolated transactional elevator resource scope (preserving the active elevator if a view rebuild throws), preallocated cabin exclusion sphere (`(0, 1.2, 0.1)`, `r = 1.45`), `groundHeight(x, z)` export, landmarks (`colosseum/landmarks.ts`: Arch of Constantine, Temple of Venus and Roma, Forum colonnades, Arch of Titus, cypress rows, extra pine avenues), and the 3 Forum valley / Via di San Gregorio city-clearing circles (`colosseum.mjs:753`) in `colosseum/cityscape.ts`.
  - Wired Moraine `outlook` view and `#rlist` scroll tilt/FOV curve (`pitch 0 -> -8 deg`, `fov 26 -> 32`) bounded inside the 3.4 m clearing and 11 m lens corridor across `s in [0, 1]` and parallax/breathing extremes.
- **Verification:**
  - Frontend TS & bundles: `npm --prefix agents-plugin-tool/frontend run verify` PASS (`tsc` browser + test projects clean; 275/275 tests PASS); `node agents-plugin-tool/frontend/build.mjs && node agents-plugin-tool/frontend/build.mjs --check` PASS (12/12 bundles clean, also verified on `w5090` with `--install`).
  - Visual & interactive headless Chromium (SwiftShader WebGL2, live compiled `.mjs` bundles):
    - `compared live Chromium captures (5 Colosseum viewpoints docked 240x256 at s=0 and s=1, plus wide 480x270 arch-portal/facade/sky-crown at s=0, golden hour) vs ai-docs/assets/mockups/261202/colosseum-viewpoints/index.html: match` (initial side-by-side caught 3 missing city-clearing circles intruding into the Forum valley and Via di San Gregorio; fixed in `bb0c9cad` with regression test, yielding post-fix MAE 2.41–9.99/255 across all 13 captures, including `sky-crown` wide MAE 2.41, `sky-crown` docked `s=0` 3.68 / `s=1` 4.69, `arch-portal` `s=1` 4.22).
    - Verified zero-overflow `#rlist` (`scrollHeight == clientHeight == 600`) rests stationary at `s = 0`, `uExclude` tracks cabin-local `(0, 1.2, 0.1)` with `r = 1.45` across all 5 shafts and `s = 0 -> 1` (Moraine `w = 0`), and Moraine `outlook` tilts cleanly toward the Ten Peaks (`s = 0 -> 1`, MAE 28.5).
- **Decisions:**
  - Split landmark geometry into `colosseum/landmarks.ts` to keep every Phase 2 TypeScript file well below the 40,960 LF-byte limit.
  - Made Colosseum `setView` build the replacement elevator in a fresh scope before disposing the previous one so a failed rebuild leaves the active view intact and retryable.
