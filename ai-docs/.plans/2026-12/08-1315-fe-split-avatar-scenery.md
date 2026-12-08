# Delegate Implementation Plan: FE-First Avatar & Scenery Split + Runtime Decoupling

- **Branch:** `impl/develop/fe-split-avatar-scenery`
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\chowder-pectin-wince`
- **Owner Decisions:** `(2908)=a` (runtime decoupling so Scenery works when `companion_level` is `off` or `messenger`), `(2909)=a` (new top-level `Scenery` Settings section consolidating 3D stage scene/window + Weather backdrop + ShaderPack dev folders, keeping existing `dashboard.companion_stage_scene*` / `dashboard.companion_window_mode` keys for T0), `(2911)=b` + `(2912)=a` (FE-first live-source worktree preview mounted on live daemon PID `68052` before backend/i18n Contract-Lock).

## Required Manuals
Read before editing:
1. `ai-docs/manuals/dashboard-style.md`
2. `ai-docs/manuals/live-ui-workflow.md`
3. `ai-docs/manuals/config-settings-ui.md`
4. `ai-docs/manuals/frontend-typescript.md`

## CRITICAL Live-Source Hot-Serving Constraint
This branch will be mounted live on the currently running daemon (PID `68052`) via `POST /api/dev/live-source/swap` **without rebuilding Go**.
- **Hot-served from this worktree:** `agents-plugin-tool/internal/wsdashboard/assets/` (`dashboard.tmpl`, `dashboard-settings-catalog.json`, existing `.js`/`.css`, and `assets/generated/*.mjs`).
- **Compiled in running Go daemon (NOT hot-served):** `pages.go` script arrays, `internal/wsi18n/tables/*.json`, `daemon_dom_ui.go`, `config_registry.go`, `*config-manifest.json`.
- **Mandatory rules for this FE-first preview commit:**
  1. Do **NOT** require adding a new classic `.js` filename to `pages.go` to load your UI! Either host the Scenery Settings renderer inside an already-loaded settings JS file (or build a TypeScript ESM module in `agents-plugin-tool/frontend/src/` -> `assets/generated/*.mjs` loaded explicitly via `dashboard.tmpl`, which IS hot-served). Inspect `dashboard.tmpl` and `pages.go` carefully so ZERO `404` asset loads occur against the running daemon.
  2. For any new `wsi18n` keys (such as `js.settings.section.scenery`, `js.settings.nav.scenery`, card titles/subtitles/hints), ALWAYS call `wsT(key)` first and fall back cleanly in JS (`ko` when `document.documentElement.lang` starts with `ko`, else `en`) when `wsT(key) === key`. This guarantees clean Korean/English UI in live-source preview and seamless takeover once 11-locale `wsi18n/tables/*.json` land at Contract-Lock.
  3. Keep this FE-first preview strictly in frontend/assets files (`internal/wsdashboard/assets/` and `frontend/src/` if needed). Do **NOT** edit Go files or `wsi18n/tables/*.json` yet; instead, list the exact Contract-Lock items (new `wsi18n` keys, `daemon_dom_ui.go` `allowedUISettingsSection`, catalog/bundle test updates) in your report.

## Scope & Requirements

### 1. Settings UI Split & New Top-Level `Scenery` (`scenery`) Section
- **Keep existing config keys unchanged (T0):** `dashboard.companion_stage_scene`, `dashboard.companion_window_mode`, `dashboard.companion_stage_scene_view`, `dashboard.companion_stage_scene_tod`, `dashboard.companion_stage_scene_quality`, `dashboard.weather_*`.
- **Nav & Section Routing (`dashboard-settings-nav.js`, `dashboard-settings.js`, `dashboard-settings-catalog.json`, `dashboard-settings-search.js`):**
  - Add a new top-level `scenery` group/section (`풍경` / `Scenery`) in `WsSettingsNav.groups` and `dashboard-settings.js` (positioned logically alongside `appearance` and `companion`).
  - Force `scope: "global"` and hide scope/filter chrome on `scenery` (matching `appearance` and `companion`).
  - Update `dashboard-settings-catalog.json` `"section"` metadata if appropriate (note: check how `dashboard-settings.js` counts and searches entries when `scenery` is a custom panel vs catalog panel so `renderCounts` and search results stay accurate!).
  - Update `dashboard-settings-search.js` so searching `scenery`, `풍경`, `stage`, `scene`, `window mode`, `weather`, `날씨`, `shader`, `ShaderPack`, or any of the moved keys routes directly to `scenery`.
- **`Scenery` Section Layout (borderless Material tonal cards per `dashboard-style.md`):**
  - **Group 1 — 3D Stage Scenery & Window Mode:** renders `dashboard.companion_stage_scene`, `dashboard.companion_window_mode`, `dashboard.companion_stage_scene_view`, `dashboard.companion_stage_scene_tod`, `dashboard.companion_stage_scene_quality` (plus a stage bay size reset control if relevant). **NEVER dimmed or disabled when `dashboard.companion_level` is `"off"` or `"messenger"`!**
  - **Group 2 — Weather Backdrop:** mounts `WsSettingsAppearanceWeather` (`dashboard-settings-weather.js`, `/api/weather/*`, `dashboard.weather_*`) moved out of `Appearance`.
  - **Group 3 — ShaderPack Dev Folders:** mounts `WsSettingsAppearanceShaderDev` (`dashboard-settings-appearance-shader-dev.js`, `/api/scenery/packs/dev`, reload button) moved out of `Appearance`.
- **Companion General (`dashboard-settings-companion.js`) Cleanup:**
  - Remove the 5 scenery/window keys (`companion_stage_scene*`, `companion_window_mode`) from `BODY_KEYS`.
  - Keep `Companion -> General` focused strictly on Companion Level (`off` | `messenger` | `avatar`), Brain (`companion-work`), and Avatar / Puppeteer (Body) (`dashboard.companion_body_tier`, `dashboard.companion_director`, `dashboard.companion_agent_cooldown_seconds`, `dashboard.companion_agent_hourly_cap`, avatar reset), dimming Body controls when `level !== "avatar"`.
  - Include a subtle, helpful navigation hint/button linking to the new `Scenery` (`풍경`) section.
- **Appearance (`dashboard-settings-appearance.js`) Cleanup:**
  - Remove Weather Backdrop and ShaderPack Dev Folders from `Appearance`, preserving themes, fonts, and messenger theme controls untouched.

### 2. Runtime Decoupling (`companion_level` `"off"` / `"messenger"` vs Scenery)
Inspect and update `dashboard-shell-host.js`, `dashboard-companion-stage.js`, `dashboard-companion-stage-layout.js`, `dashboard-companion-stage-bay.js`, `dashboard-companion-stage-window.js`, and `dashboard-companion-menu.js`:
- **Decouple mount lifecycle (`dashboard-shell-host.js:69-99`):**
  - Today `shCompanionConfigure` only mounts `WsCompanion.mount(...)` when `level === "avatar"`.
  - Mount the stage in **scenery-only mode** whenever `stageScene` is configured & not `"off"` even if `level === "off"` or `level === "messenger"`!
  - When `level === "messenger"` AND `stageScene !== "off"`, BOTH `WsCompanion.mountMessengerHost` AND scenery-only stage must coexist cleanly!
  - When `level === "off"` AND `stageScene === "off"`, mount NOTHING (zero Three.js / WebGL overhead).
  - When `level === "avatar"`, mount VRM + scenery (or VRM alone if `stageScene === "off"`) identically to today.
- **Scenery-only Stage Behavior (`stage.js`, `stage-layout.js`, `stage-bay.js`, `stage-window.js`):**
  - Remove the `isVrm() && S.model` gate on `stageWindow` (`dashboard-companion-stage.js:363-372`) so `stageWindow` activates whenever `stageScene !== "off"`.
  - In scenery-only mode (no VRM):
    - Do NOT fetch or load VRM packs/models, do NOT show VRM hit targets or the VRM crown resize handle, do NOT run avatar puppeteer/director/audio/clip loops.
    - Ensure `#rail` gets `data-companion-dock="rail-slot"` and valid `--companion-slot` / `--companion-scene-bay` heights so all 4 window modes (`bottom`, `scene-front`, `menu-slot`, `menu-full`) render and resize cleanly (via rail bay grip in `bottom` / `scene-front` / `menu-slot`)!
    - Verify `dashboard-companion-menu.js` (character quick menu) remains clean when VRM is active (no crashes if scenery-only).
  - Live config changes from Settings (`companion_level`, `companion_stage_scene`, `companion_window_mode`, `stage_scene_view`, `stage_scene_tod`, `stage_scene_quality`) must take effect immediately on the live rail without requiring a page reload and without leaking WebGL contexts.

## Build, Verification & Boundaries
1. Run `node build.mjs --install` inside `agents-plugin-tool/frontend/` so all `assets/generated/*.mjs` exist on disk for live-source serving! (Note: `assets/generated/*.mjs` is git-ignored, so leave the built `.mjs` files on disk.)
2. Run fast local `node --test` checks on affected JS/TS unit tests (1-3s). Do **NOT** run `go test` locally on Windows (AhnLab V3 rule).
3. Commit your FE-first preview cleanly on `impl/develop/fe-split-avatar-scenery` using `ws/git.commit` (including `## AI Context`). Do **NOT** push or merge to `develop`.
4. Return a concise `delegate-report` containing:
   - Commit SHA & changed files
   - Local build (`node build.mjs --install`) & `node --test` results
   - Exact Contract-Lock list of Go/i18n/test items deferred until after owner confirms the live preview.
