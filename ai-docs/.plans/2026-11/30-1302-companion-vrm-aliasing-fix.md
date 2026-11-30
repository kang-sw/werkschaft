# Plan: Companion VRM Aliasing & Sub-Pixel Outline Fix (`12=b`)

## Context & Verified Root Cause

Live screenshot inspection (`dpr = 1`, ~180–200 px rail slot, ~85 px head width) identified the exact causes of the bottom-left Companion VRM aliasing / broken-outline artifacts:

1. **MToon back-face outline (`isOutline`) sub-pixel collapse (Primary):**
   - `parseVrmBuffer` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js`) leaves `@pixiv/three-vrm@3.6.0` `BackSide` outline sub-materials (`mat.isOutline`) untouched.
   - In the ~200–240 px rail slot (`TYPING_FOV = 15°`), `1 px ≈ 3.0–3.5 mm`, so VRoid `worldCoordinates` (1.5–3 mm) and `screenCoordinates` (`~0.33 px`) outlines extrude `< 1 px` and break into intermittent 1 px dark dots along the jawline, stippled speckles across hair strands/crown, and a faint dark/warm 1 px rim on the hoodie shoulders.
   - Additionally, `camera.near = 0.08, far = 25` at ~3 m telephoto distance makes the `1E-6 * gl_Position.w` outline depth push tight (~56 µm).
2. **`dpr = 1` physical pixel density + `alphaTest` cutout aliasing (Secondary):**
   - At `dpr = 1`, ~85 physical pixels for the head leave stair-stepping on bangs tips, eyelashes, and outer silhouette.
   - `MToonMaterial` defaults `alphaToCoverage = false`, so hardware MSAA does not smooth `alphaTest` (`MASK`) edges.
3. **CSS double `drop-shadow` & fractional-DPI CSS rounding (Cleanup / GPU savings):**
   - `--companion-drop` in `dashboard-companion.css` runs two chained `drop-shadow` compositor passes per frame on `.ws-companion-vrm-canvas-wrap`, adding dark outer-fringe emphasis and Windows compositor overhead.
   - `.ws-companion-vrm-canvas` uses `width: 100vw; height: 100vh` while `setSize(Math.round(vw), Math.round(vh), false)` rounds viewport dims, which can cause ≤1 px compositor resampling on fractional Windows DPI.

## Required Implementation Scope

Read `ai-docs/manuals/performance.md` (especially `## Frontend Minimal Updates`), `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/shipped-surface-boundary.md` before editing.

1. **Disable MToon `isOutline` in the docked companion stage + enable `alphaToCoverage` + defensive texture filtering**
   - File: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js` (`parseVrmBuffer` and any shared helper).
   - First verify whether `parseVrmBuffer` is shared with Control-Rig Studio (`dashboard-companion-rig-studio-*`). Keep Control-Rig Studio unaffected unless explicitly desired; disable MToon `isOutline` for the docked rail companion stage.
   - Verify in `agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs` (Three.js `0.187.0` + `@pixiv/three-vrm@3.6.0`) how `mat.isOutline` and `mat.visible = false` behave on multi-material meshes (`Array.isArray(obj.material)` and `geometry.groups`). Ensure outline draw calls are genuinely skipped (not just black/transparent), and disposal remains clean.
   - For non-outline materials with `!mat.transparent && mat.alphaTest > 0`: enable `mat.alphaToCoverage = true`.
   - One-time defensive texture normalization on VRM load: cap `anisotropy = Math.min(4, maxAniso)` on color/shade/rim texture maps (`map`, `shadeMultiplyTexture`, etc.) and ensure mipmapped minification (`THREE.LinearMipmapLinearFilter`, `generateMipmaps = true`) when safe under WebGL2.

2. **Tighten camera `near`/`far` precision without clipping**
   - Files: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-viewport.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-studio.js`.
   - Audit all camera-to-avatar / prop / roam distances across docked, bleed, and roam states before choosing tighter `near`/`far` (e.g. `near = 0.35` or `0.4`, `far = 10` or `12`) so nothing clips in any mode.

3. **Slot-scoped supersampling / MSAA for `dpr < 1.5` (`dpr = 1` displays)**
   - Files: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-viewport.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-fx.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js`.
   - **NEVER** supersample the full `100vw × 100vh` backing canvas on `dpr = 1`! Keep the extra sample budget strictly scoped to the docked slot rectangle (`~280×240` CSS px).
   - When `effectiveDpr < 1.5` AND WebGL2 is available AND rendering in docked slot mode: render the slot into a slot-sized `WebGLRenderTarget` at `2×` slot dimensions (capped cleanly, e.g. `Math.round(slotW * ssScale) × Math.round(slotH * ssScale)` with `ssScale = 2 / dpr` clamped to `<= 2`, and `samples: 4` MSAA where supported by WebGL2 `MAX_SAMPLES`), then resolve and downsample cleanly into the exact scissored slot rect on the default framebuffer with linear filtering (`gl.LINEAR` / textured fullscreen-quad or `blitFramebuffer` — verify exact `premultipliedAlpha` / `SRGBColorSpace` handling so there is ZERO color shift and ZERO dark premultiplied fringe around transparent hair edges!).
   - Note on WebGL2 `blitFramebuffer`: remember WebGL2 forbids `blitFramebuffer` with `gl.LINEAR` directly from a multisampled FBO when src/dst sizes differ — you must resolve MSAA 1:1 (or resolve via `WebGLRenderTarget.samples` / Three.js automatic MSAA resolve when reading the RT texture!) and then downsample linearly onto the slot! Three.js `0.187.0` automatically resolves a `WebGLRenderTarget({ samples: 4 })` when its `.texture` is sampled by a simple orthographic quad pass (or via `blitFramebuffer` 1:1 to a non-MSAA FBO then linear blit). Verify exact Three.js `0.187.0` behavior in `companion-vrm-runtime.mjs` so there are zero WebGL errors (`INVALID_OPERATION`)!
   - Ensure `calibrateHeadroom` (`gl.readPixels` on default framebuffer), `probeTypingCrown`, `bleed`/`roam` transitions, slot resize, context loss, and teardown/dispose all work cleanly with zero render-target leaks.
   - Graceful fallback to direct rendering when `dpr >= 1.5`, when WebGL2 is unavailable, or when `bleed`/`roam` draws outside the docked slot.

4. **Remove tight CSS `drop-shadow` & align canvas CSS size `1:1` to backing pixels**
   - Files: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion.css`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-viewport.js`.
   - Keep `dashboard-companion.css` changes minimal and surgical (another active branch also touches companion CSS).
   - Remove the tight inner `drop-shadow` pass (or remove `filter: var(--companion-drop)` entirely on `.ws-companion[data-dock="rail-slot"] .ws-companion-vrm-canvas-wrap` if dark/light separation stays clean and existing CSS tests pass) to eliminate outer dark-halo amplification and save 2 Skia compositor filter passes per frame.
   - Align `.ws-companion-vrm-canvas` CSS width/height and slot coordinates `1:1` to the `setSize(w, h, false)` backing pixel grid (`k / dpr`) so Windows `125%`/`150%` fractional DPI never triggers compositor resampling, while keeping `docked`, `bleed`, and `roam` intact.

## Verification & Constraints

- **No local routine `go test`** on Windows (trips AhnLab V3). Run Go verification on remote `w5090`:
  ```bash
  bash D:/sys_lock.sh remote w5090 run vrm-aa 10 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/atlantic-refurbish-envoy' -- 'export PATH=$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsdashboard -run "TestAssetSource|TestCompanion|TestDashboard" && go vet ./internal/wsdashboard'
  ```
- **Local Node frontend tests** (fast & safe locally):
  - Run all companion & CSS frontend tests under `agents-plugin-tool/internal/wsdashboard/` (e.g., `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-*.test.js`, plus `testdata/css-layers.test.cjs` if applicable).
  - Add focused unit tests covering MToon `isOutline` hiding, `alphaToCoverage` + texture normalization, camera `near`/`far`, slot-scoped supersample/MSAA target creation/resize/dispose & fallback, and `1:1` canvas CSS alignment.
- Keep `ai-docs/manuals/performance.md` rules: zero extra file I/O, zero per-frame allocations in the hot render loop, zero leaks on resize/dispose.
- Commit all changes cleanly on branch `impl/develop/companion-vrm-aliasing-fix` (do NOT merge into `develop`; keep working tree clean).
- Return the standard `delegate-report` block when done.
