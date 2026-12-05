---
title: 좌·우 공용 하늘·구름·날씨 셰이더 모듈 분리 및 좌측 컴패니언 5씬 적용
related:
  261204-feat-pinned-gallery-new-page-3d-terrace-window: source of the Gallery scenery sky/cloud/weather engine (v4.3)
---

# Shared Sky, Cloud, and Weather Shader Module for Companion Backdrop and Pinned Gallery

## Background

Both the Right Pinned Gallery scenery (`agents-plugin-tool/frontend/src/scenery/`) and the Left Companion ordinary backdrops (`agents-plugin-tool/frontend/src/companion-stage/`) run on raw WebGL2, yet they maintain separate sky and cloud pipelines:

- The Right Pinned Gallery has a modular GPU-baked angular cloud layer engine (`sky-base.ts`), 7-weather / 4-season / 4-time-of-day presets (`sky-presets.ts`), instanced precipitation shaders (rain/snow/thunderstorm), HDR-to-display `skyGrade`, and `/api/weather/state` integration.
- The Left Companion ordinary scenes (`cloud`, `ocean`, `meadow`, `city`, `forest`) evaluate procedural cloud noise on every display frame (twice in `ocean`, for sky and water reflection) and rely only on a continuous local-clock palette (`palette.ts`) with no weather or season feed.

Unifying full terrains across both surfaces is undesirable because their camera geometries diverge sharply: Right Gallery's fixed `52°` vertical FOV shrinks to `27°` horizontal FOV at `1:2` and `18.5°` at `1:3`, cropping scenic landmarks and clashing with left-rail VRM avatar/laptop occlusion. Instead, unifying **only the sky, cloud, and weather shader/environment module** while keeping **terrains and foregrounds developed independently per surface** gives both panes consistent weather, lighting, and lightweight baked clouds without sacrificing portrait or landscape composition.

## Decisions

- **Shared Sky/Cloud/Weather Core with Independent Terrains (Owner `(2359)=a`):**
  - Extract and share the raw WebGL2 sky, GPU-baked cloud layers, precipitation/weather shaders, presets, and `/api/weather/state` blending (`frontend/src/scenery/`) across both Right Pinned Gallery and Left Companion terrestrial scenes (`cloud`, `ocean`, `meadow`, `city`, `forest`).
  - Keep terrain/foreground geometry and camera framing developed independently for each surface so Right Gallery keeps its wide landscape terrains (`meadow`, future right terrains) and Left Companion keeps its portrait-framed foregrounds (`ocean`, `meadow`, `city`, `forest`).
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
  - Port Left's idle `6 FPS` downshift cadence (`cadence.ts`) and `ResizeObserver`-cached container sizing to the shared host so both Left and Right avoid unnecessary idle GPU work and per-frame DOM layout reads.
  - *Rejected:* Duplicating `41 MiB` cloud targets into the left rail (~`82 MiB` combined VRAM), or merging Left/Right/Avatar into a single shared WebGL context (high lifecycle and compositor coupling risk).

- **Sky-to-Terrain Environment Lighting Contract:**
  - Expose a typed read-only atmosphere/lighting snapshot from the shared sky/weather core (sun/moon direction & color, horizon tint, sky ambient, fog/haze color & density, overcast/rain/snow intensity, and baked sky-layer sampling hook for reflections).
  - Left foreground/terrain shaders (`ocean`, `meadow`, `city`, `forest`) consume this contract so water reflections, grass, buildings, trees, and mist harmonize with active weather and time-of-day without coupling terrain geometry into the sky module.
  - *Rejected:* Compositing shared clouds above unmodified `palette.ts` local-clock ground colors (produces mismatched lighting and seams under overcast/storm/sunset weather).

- **Compatibility Tier: T0 Transparent:**
  - Preserve all existing scene IDs (`off`, `ocean`, `midwater`, `meadow`, `city`, `cloud`, `forest`, `earth`, `colosseum`, `moraine`), persisted settings keys, `/api/weather/state` wire contract, and classic JS bridge entry points. All new shared module exports and quality-profile options are internal and additive.

## Constraints

- **Implementation Conventions Manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `generated_assets.go`)
  - `ai-docs/manuals/performance.md` (File Access > CPU > Memory; zero per-frame file I/O; eliminate per-frame DOM reads via `ResizeObserver`; preserve `2.1M` pixel cap and idle throttling)
  - `ai-docs/manuals/dashboard-style.md` (dark/light theme contrast and scrim harmony)
  - `ai-docs/manuals/release-compatibility.md` (T0 transparent)
  - `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/testing.md`
- **Absolute Non-Touch Boundary:** Do not edit `frontend/src/companion-scene-colosseum.ts`, `frontend/src/companion-scene-moraine.ts`, `frontend/src/companion-scene/**`, or `frontend/src/companion-stage/window-geometry.ts`.
- **Avatar Renderer Isolation:** Keep the Three.js VRM avatar renderer (`dashboard-companion-vrm.js`, sRGB, `NoToneMapping`) separate; never apply Gallery HDR `skyGrade` to already-graded avatar output.
- **File Hygiene:** Non-exempt source files `< 40,960` bytes, LF-only line endings, never modify `.gitattributes`.
- **Out of Scope (deferred):** Migrating `midwater`/`earth`, authoring new Right Gallery terrains (e.g., ocean terrace), unifying Left/Right terrain geometry, or consolidating separate WebGL contexts into one context.

## Phases

### Phase 1: Shared Sky, Cloud, and Weather Core with Quality Profiles & Lighting Contract

Refactor `agents-plugin-tool/frontend/src/scenery/` so its sky, GPU-baked cloud layers, precipitation/weather shaders, presets, and `/api/weather/state` runtime blending operate as a reusable atmosphere core decoupled from `ground-meadow` / `ground-neutral` terrains:

1. **Quality Profiles (`full` vs `rail-compact`):**
   - Parameterize cloud layer dimensions, shadow map resolution, bake tile budgets, and precipitation particle counts by profile (`full` preserves current Gallery defaults; `rail-compact` halves cloud/shadow resolutions to ~`10 MiB` VRAM and scales particles for narrow rail slots).
2. **Typed Environment Lighting Contract (`SkyEnvironmentFrame`):**
   - Emit a read-only lighting/atmosphere frame each update containing sun/moon direction & color, horizon tint, ambient/sky color, fog/haze color & density, overcast/rain/snow intensity, and access to the active baked sky textures for terrain reflections.
3. **Shared Host Efficiency & Weather Feed:**
   - Centralize `/api/weather/state` consumption (dirty-driven updates, graceful local-clock fallback when unavailable).
   - Cache viewport dimensions via `ResizeObserver` instead of per-frame DOM layout measurements, remove per-frame production debug attribute writes, and support idle `6 FPS` cadence downshift on both hosts while preserving the `2.1M` backing-pixel cap and reduced-motion static rendering.
4. **Verification (Phase 1):**
   - Frontend build & bundle (`npm run build` / generated assets sync).
   - Unit tests verifying `full` vs `rail-compact` texture dimensions (~`10 MiB` budget assertion), lighting-contract invariants across all 7 weather states × 4 seasons × 4 times of day, and zero regression on Right Pinned Gallery (`meadow` and `neutral`) in Chromium.

### Phase 2: Integrate Shared Sky/Weather Core into Left Companion Terrestrial Scenes

Wire the 5 terrestrial Left Companion scenes (`cloud`, `ocean`, `meadow`, `city`, `forest`) in `agents-plugin-tool/frontend/src/companion-stage/` to consume the shared `rail-compact` sky/cloud/weather core while keeping every scene's independent portrait foreground/terrain and preserving `midwater`, `earth`, `colosseum`, `moraine`, and `window-geometry.ts` untouched:

1. **Shared Sky + Weather Backdrop & Precipitation:**
   - Route `cloud`, `ocean`, `meadow`, `city`, and `forest` through the shared `rail-compact` sky/cloud/weather layer (including rain/snow/thunderstorm precipitation and `/api/weather/state` sync, with clock-based fallback).
   - Keep `off`, `midwater`, `earth`, `colosseum`, and `moraine` on their existing untouched paths.
2. **Independent Left Terrain Lighting & Reflection Harmony:**
   - Feed `SkyEnvironmentFrame` (sun/moon, horizon, ambient, fog, overcast/wetness) into Left foreground shaders (`shader-sky.ts` ocean water, `shader-meadow.ts`, `shader-city.ts`, `shader-forest.ts`).
   - Replace `ocean`'s display-time procedural cloud reflection with baked sky-layer sampling to remove duplicated per-pixel cloud noise evaluation.
3. **Verification (Phase 2):**
   - Confirm via `git diff` that `companion-scene*` (Colosseum, Moraine) and `companion-stage/window-geometry.ts` have zero edits.
   - Unit tests for scene dispatch routing, weather-state fallback, and resource disposal on scene switches (`ocean` ↔ `colosseum` ↔ `moraine` ↔ `off`).
   - Chromium visual & performance verification with BOTH Left Companion backdrop (`240×280` / `1:2` / `1:3`) and Right Pinned Gallery active simultaneously: verify zero WebGL/console errors, weather transition harmony across `cloud`/`ocean`/`meadow`/`city`/`forest`, active vs idle frame throttling, and unchanged Colosseum/Moraine captures.
