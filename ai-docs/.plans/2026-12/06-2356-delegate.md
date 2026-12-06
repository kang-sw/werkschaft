# Plan: T0 Surgical Fix — Companion 3-Item LoAF Optimization & Diagnostic Breadcrumbs (`(2690)=a`)

## Context & Goal
Live 83KB `wsdashboard.jank.v1` LoAF trace analysis proved two distinct Companion bottlenecks (unchanged on `develop`):
1. **10 major 401–459ms freezes (0ms forced layout, `companion-vrm-runtime.mjs` UTF-16 offset `327217` = Three.js `ImageBitmapLoader.createImageBitmap`, each ending with a 96.6–124.2ms `companion/render.draw` WITHOUT `animate.character`)**:
   - Inside ONE `Promise.resolve` continuation after `parseAsync` completes (`dashboard-companion-vrm-avatar.js:312-343`), the code synchronously runs:
     - `reduceVrmTextures` (`dashboard-companion-vrm-textures.js:71-134`: `drawImage` + `getImageData` + alpha RGB repair loop over ALL textures in a single synchronous pass),
     - geometry/skeleton preparation,
     - old VRM disposal, attachment, normalization, framing, badge fitting, AND
     - immediate synchronous `renderTick()` (causing 96–124ms first GPU upload + shader compilation in the exact same macrotask!).
   - Furthermore, the trace lacks lightweight diagnostic breadcrumbs for *why* avatar parses occurred (`mount` vs `webglcontextrestored` vs `pack.activate` `id/rev` change vs stage teardown/remount).
2. **3× 125–141ms synchronous `ws.onmessage` spikes (`ws-companion-config`, 448–450B payloads)**:
   - `dashboard-stream.js:964-967` (`onCompanion`) unconditionally dispatches `ws-companion-config` on every received snapshot (including reconnects) without checking whether the payload is structurally identical to the last dispatched config.

## Implementation Steps (Strict T0 — Local Frontend Only)
Read `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` before editing.

### 1. Suppress Duplicate `ws-companion-config` Dispatch (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js`)
- In `onCompanion` (`dashboard-stream.js:964-967`), keep the latest config snapshot (`lastCompanionConfig` / canonical JSON signature) and **skip dispatching** `ws-companion-config` when an incoming payload is structurally identical to the last already-dispatched config.
- Verify that:
  - First arrival ALWAYS dispatches.
  - Real changes ALWAYS dispatch.
  - Reconnect still delivers the independent focus token or any non-config reconnect side effects (do NOT break reconnect focus handling!).
- Add/update tests in `agents-plugin-tool/internal/wsdashboard/stream_page_test.go` (or JS unit test) proving duplicate identical companion config payloads do not re-dispatch while changed payloads do.

### 2. Break Up the 450ms Synchronous Avatar Parse-Completion Chain (`dashboard-companion-vrm-textures.js`, `dashboard-companion-vrm-avatar.js`, `dashboard-companion-vrm.js`)
- **Chunk / yield texture reduction (`dashboard-companion-vrm-textures.js`):**
  - Make `reduceVrmTextures` (or an async companion helper called by `dashboard-companion-vrm-avatar.js`) yield to the browser main thread between individual textures (or after a short ~8–12ms budget per chunk using a clean `requestAnimationFrame` / macrotask yield helper, respecting cancellation/generation tokens so stale loads abort cleanly without leaking textures!).
  - Preserve exact visual output (same 1024px cap, same alpha RGB repair, same bitmap closing & reuse map).
- **Decouple first GPU upload / shader compilation from the parse microtask (`dashboard-companion-vrm-avatar.js`):**
  - After attaching/normalizing the VRM, yield once before running first-frame GPU upload / `renderTick()`, and if Three.js `renderer.compileAsync` is available on the active WebGLRenderer, run `await renderer.compileAsync(scene, camera)` (guarded with generation/disposal check and safe fallback if unavailable or throwing) before the first visible `renderTick()` so first-draw shader compilation does not stall a single 450ms task!
  - Verify `mace-stock-colt`'s newly landed AnimGraph/montage initialization stays 100% intact and cancellation-safe across async yields (check `isStale()` / load sequence token after EVERY `await`!).

### 3. Add Bounded T0 Diagnostic Breadcrumbs (`dashboard-companion-vrm.js`, `dashboard-companion-vrm-avatar.js`, `dashboard-companion-packs.js`, `dashboard-shell-host.js`)
- Record lightweight, bounded jank breadcrumbs (using existing `dashboard-jank.js` breadcrumb API, 0 allocations when jank recorder is inactive) at the exact causal boundaries:
  - `dashboard-companion-vrm.js`: `vrm.mount`, `vrm.contextLost`, `vrm.contextRestored`, `vrm.loadStart` (with `reason`, `seq`).
  - `dashboard-companion-vrm-avatar.js`: `vrm.parseDone`, `vrm.reduceTextures` (duration + texture count), `vrm.compileAsync`, `vrm.firstDraw` (duration).
  - `dashboard-companion-packs.js`: `pack.activate` (with `prevId`, `nextId`, `rev`, `reason`).
  - `dashboard-shell-host.js`: `stage.mount` / `stage.dispose` (with `reason`).

## Verification
- Run `node --check` on every edited JS file.
- Run targeted Go + `_npx` Playwright browser tests (`WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright`):
  - `go test -v ./internal/wsdashboard -run 'TestStream|TestCompanion'` (including VRM/stage/settings/stream tests).
  - Run `GOOS=windows go vet ./internal/wsdashboard`.
- Commit cleanly on `impl/develop/companion-loaf-3item-t0-fix` (do NOT merge or push). Report commit SHA and exact verification outputs.
