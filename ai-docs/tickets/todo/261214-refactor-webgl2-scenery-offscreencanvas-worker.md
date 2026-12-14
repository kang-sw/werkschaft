---
title: "WebGL2 배경 씬 OffscreenCanvas 전용 워커 분리"
related:
  261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker: parallel frontend track 1
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: parallel frontend track 2
---

# OffscreenCanvas DedicatedWorker Isolation for WebGL2 Procedural Scenery

## Background

In the Werkschaft dashboard shell document (`dashboard.tmpl:118-189`), `#ws-scenery-portal` -> `.gl-scenery-bg` -> `canvas.gl-scenery-canvas` (`dashboard-scenery-manager.js:208-226`) runs a procedural **WebGL2/GLSL** scenery renderer (`frontend/src/scenery/scenery-host.ts:17`, `sky-resources.ts:14-40`, `frontend/src/gallery-scenery.ts:1`). Because same-origin session frames (`?frame=1`) share one Chromium renderer main thread with the shell document, the scenery `requestAnimationFrame` loop and WebGL2 draw calls directly contend with the 500-topic whiteboard layout and conversation stream on the main thread.

A feasibility audit confirmed that the scenery renderer is **100% procedural WebGL2/GLSL** (zero `navigator.gpu`/WGSL, zero DOM/image texture fetches in `frontend/src/scenery/*.ts`), making it a clean, high-impact candidate for moving completely off the main thread onto an `OffscreenCanvas` DedicatedWorker.

## Decisions

- **(3837)=a (Frontend Track 3 of 3 — WebGL2 Scenery Worker Isolation):**
  - Move the WebGL2/GLSL procedural scenery rendering loop (`frontend/src/scenery/scenery-host.ts` and supporting `frontend/src/scenery/*.ts` modules) into a DedicatedWorker driving a transferred `OffscreenCanvas` (`canvas.transferControlToOffscreen()`).
  - Package and launch the worker via the repo's existing `worker-source:` esbuild seam and Blob worker URL so **zero CSP changes** or extra static route exposures are required.
  - Reuse the existing scenery external presentation / manager protocol in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` so the main thread posts only lifecycle/configuration/resize/theme/visibility/pause messages and runs **zero scenery `rAF` callbacks** while active in worker mode.
  - Retain an automatic main-thread WebGL2 fallback when `OffscreenCanvas`, `transferControlToOffscreen`, or worker WebGL2 context creation is unavailable, preserving existing `webgl2-unavailable` graceful degradation (`scenery-host.ts:423`).
- **Explicitly deferred (out of scope):** Moving the VRM companion avatar (`dashboard-companion-vrm-avatar.js`) into a worker is explicitly deferred per `(3837)=a` until after Tracks 1–3 land and post-landing Chrome traces confirm whether avatar rAF still warrants a separate protocol/DOM-overlay project.
- **Compatibility tier: T0 transparent.** Embedded dashboard frontend assets only; zero wire, MCP schema, `/mcp` hello, or store changes.
- **Rejected:** Migrating to WebGPU/WGSL (not used anywhere in the repo); isolating scenery via a same-origin iframe (shares the same renderer main thread under Chromium site isolation and gives zero thread isolation); combining VRM avatar worker isolation into this ticket.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/dashboard-style.md`
- Convention: `ai-docs/manuals/frontend-authoring.md`
- Convention: `ai-docs/manuals/live-ui-workflow.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Lifecycle & GPU resource hygiene:** Terminate the worker cleanly on scenery unmount, preset swap, or tab teardown; handle `webglcontextlost` / `webglcontextrestored` inside the worker and release GPU programs/buffers cleanly so no GPU memory/DWM surface leaks occur across reloads or preset switches.
- **Pause/visibility discipline:** Pause worker rendering immediately when the document is hidden, scenery is disabled, or `prefers-reduced-motion` requests static/paused presentation.
- Follow fast-verification-first policy (`(3807)=a`): no unfiltered `go test -tags browser` sweeps.

## Phases

### Phase 1: WebGL2 Scenery OffscreenCanvas DedicatedWorker and Fallback

1. **Worker entry & protocol (`frontend/src/scenery/`):**
   - Separate DOM-free WebGL2 renderer host logic from DOM-bound canvas setup so the identical procedural GLSL renderer runs either on an `OffscreenCanvas` inside a DedicatedWorker or on an `HTMLCanvasElement` on the main-thread fallback.
   - Add the worker entry bundled via the `worker-source:` esbuild seam (Blob URL instantiation, zero CSP change) supporting `init`, `resize` (`width`, `height`, `dpr`), `config`/`theme`/`preset`, `visibility`/`pause`/`resume`, and `dispose` messages plus error/context-lost reporting back to the manager.
2. **Manager integration (`dashboard-scenery-manager.js`, `frontend/src/gallery-scenery.ts`):**
   - Transfer `canvas.gl-scenery-canvas` via `transferControlToOffscreen()` when supported; fall back cleanly to main-thread `scenery-host.ts` if unsupported or if worker initialization reports `webgl2-unavailable` (recreating a fresh `<canvas>` before fallback since a transferred canvas cannot acquire a main-thread context).
   - Verify clean teardown (`worker.terminate()`), resize throttling, and reduced-motion / hidden-tab pause behavior.
3. **Fast verification (`(3807)=a`):**
   - Add frontend unit tests for the worker message protocol, canvas-transfer -> fallback recovery path (fresh canvas on worker failure), resize/pause/dispose lifecycle, and zero main-thread rAF scheduling while worker mode is active.
   - Local: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`.
   - `w5090`: `go test ./internal/frontendcontract` and targeted `go test ./internal/wsdashboard` unit tests.
