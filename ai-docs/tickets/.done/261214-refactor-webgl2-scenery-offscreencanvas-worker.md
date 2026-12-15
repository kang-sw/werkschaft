---
title: "WebGL2 배경 씬 OffscreenCanvas 전용 워커 분리"
related:
  261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker: parallel frontend track 1
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: parallel frontend track 2
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ec9ff3a842a14356
sage-review-completeness-reviewed: ec9ff3a842a14356
completed: 2026-12-15
---

# OffscreenCanvas DedicatedWorker Isolation for WebGL2 Procedural Scenery

## Background

In the Werkschaft dashboard shell document (`dashboard.tmpl:118-189`), `#ws-scenery-portal` -> `.gl-scenery-bg` -> `canvas.gl-scenery-canvas` (`dashboard-scenery-manager.js:208-226`) runs a procedural **WebGL2/GLSL** scenery renderer (`frontend/src/scenery/scenery-host.ts:17`, `sky-resources.ts:14-40`, `frontend/src/gallery-scenery.ts:1`). Because same-origin session frames (`?frame=1`) share one Chromium renderer main thread with the shell document, the scenery `requestAnimationFrame` loop and WebGL2 draw calls directly contend with the 500-topic whiteboard layout and conversation stream on the main thread.

A feasibility audit confirmed that the scenery renderer is **100% procedural WebGL2/GLSL** (zero `navigator.gpu`/WGSL, zero DOM/image texture fetches in `frontend/src/scenery/*.ts`), making it a clean, high-impact candidate for moving completely off the main thread onto an `OffscreenCanvas` DedicatedWorker.

## Decisions

- **(3837)=a (Office whiteboard; pre-band-split, distinct from Home whiteboard IDs of the same numbers in .done/261214-feat-latency-log-ui-and-server-ring and .done/261214-feat-wsdo-audit-inspector-and-subagent-butterfly-motion) (Frontend Track 3 of 3 — WebGL2 Scenery Worker Isolation):**
  - Move the WebGL2/GLSL procedural scenery rendering loop (`frontend/src/scenery/scenery-host.ts` and supporting `frontend/src/scenery/*.ts` modules) into a DedicatedWorker driving a transferred `OffscreenCanvas` (`canvas.transferControlToOffscreen()`).
  - Package and launch the worker via the repo's existing `worker-source:` esbuild seam and Blob worker URL so **zero CSP changes** or extra static route exposures are required.
  - Reuse the existing scenery external presentation / manager protocol in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` so the main thread posts only lifecycle/configuration/resize/theme/visibility/pause messages and runs **zero scenery `rAF` callbacks** while active in worker mode.
  - Retain an automatic main-thread WebGL2 fallback when `OffscreenCanvas`, `transferControlToOffscreen`, or worker WebGL2 context creation is unavailable, preserving existing `webgl2-unavailable` graceful degradation (`scenery-host.ts:423`).
- **(3987) technical — Host-side handle proxy and DOM mirrors:** In worker mode the manager receives a main-thread proxy that implements the existing `SceneryHostHandle` unchanged (the handle literal at `scenery-host.ts:383-422`): `setPresentation`, `setPointer`, `reseed`, `applyWeatherState`, `setActive`, `setShaderPack`, `onShaderPackEvent`, `clearQuarantine`, `getStats`, `getInitStats`, `isReady`, `isContextLost`, and dispose. The module-level `applyWeatherState` broadcast (`scenery-host.ts:26`) also forwards to every live worker. `reseed()` stays synchronous (`scenery-host.test.ts:118-119`): the main thread generates the seed, returns it, and posts it. `setPointer` parallax input is coalesced to the latest value and posted at most once per frame through the existing scheduler. The worker's frame loop must stay visible to the active-callback counts that `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` exposes and `261213-feat-frontend-composite-accumulation-budget-gate` consumes. If the main-thread loop already feeds them, the worker reports through the same hook. If it does not (not verified at promotion), Phase 1 adds that registration, so hidden-state ticking stays detectable. The synchronous getters return the last snapshot the worker posted. The worker posts a snapshot on init, on every state transition (ready, context lost/restored, pack committed/error/quarantine), and at the existing stats cadence, never per frame. `setShaderPack` posts the GLSL `ShaderPackSource` and resolves when the worker replies committed or error. `ShaderPackEngineEvent`s and quarantine state come back as messages, and `clearQuarantine` posts a command. Worker-measured `WsJank` stage durations are forwarded to `WsJank` on the main thread. From those snapshots the proxy mirrors `__wsSceneryStats`, `__wsShaderPackFrameCost`, `data-scenery-seed`, and `data-scenery-archetype` onto the same DOM elements as today, so `dashboard-scenery-manager.js:78-165` and existing hooks keep reading the same names. A synchronous proxy over cached snapshots wins over making manager callers async: async callers would ripple through the manager, `gallery-scenery.ts`, and the quarantine banner for no user-visible gain.
- **(3989) technical — Browser-suite adaptation:** Update `scenery-portal.browser.cjs`, `shader-pack.browser.cjs`, `gallery-dock.browser.cjs`, and `gallery-launch.browser.cjs` wherever they call `canvas.getContext('webgl2')` or hook `HTMLCanvasElement.prototype.getContext` / `window.requestAnimationFrame`. In worker mode they assert through the `(3987)` mirrors and assert zero main-thread scenery rAF. Cases that need GL introspection force the main-thread fallback through a test-only override that the fixture sets before mount; it is never a user setting. Run these suites only as targeted `-tags browser -run` checks under `(3807)=a`. This wins over leaving those suites on the main-thread path only, which would leave worker mode untested beyond Node doubles (`risk.test` high).
- **(3990) technical — DPR, Blob URL lifetime, and standalone mounts:** The worker never reads `devicePixelRatio`. The main thread posts `resize {width, height, dpr}` from the existing resize path and from a `matchMedia` resolution-change listener. The Blob URL is revoked when the worker is disposed or terminated, not right after construction, which avoids any start-up fetch race. Standalone non-portal mounts (`gal-launch.js`) go through the same host factory and therefore take the same worker path and fallback. One code path wins over keeping standalone mounts on the main thread, which would keep two renderer lifecycles.
- **(3996) announced — Persistent worker across presets and visibility:** `261205-feat-scenery-persistent-cache-and-json-loaf-slicing` keeps one renderer and canvas, owned by the shell, for the shell's lifetime. In worker mode that renderer is one worker. A preset or archetype swap and a hidden or disabled period post `preset` / `pause` messages to it. `worker.terminate()` runs only on true scenery unmount, shell teardown, or the switch to main-thread fallback. Citation: the 261205 decision quoted in `## Prior Decisions`.
- **(3988) technical — Static-contract handling of worker render loops (recorded in `261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker`):** The worker's rAF loop gets one symbol-level `adapter` row in `internal/frontendcontract/testdata/allowlist.tsv` (symbol, off-main-thread reason, removal condition). The row uses its own worker-entry symbol or file, because rule+file+symbol keys must be unique (`allowlist.go:50`). The existing main-thread rows are `debt` rows: `scenery-host.ts` mount (`allowlist.tsv:21`) and `create.afterPaint` (`:94`). The fallback loop's debt row stays, or moves with the code if the symbol moves. `create.afterPaint` stays as is because this ticket does not restructure it. `DebtCeiling` changes only by the net change in debt rows.
- **Explicitly deferred (out of scope):** Moving the VRM companion avatar (`dashboard-companion-vrm-avatar.js`) into a worker is explicitly deferred per `(3837)=a` until after Tracks 1–3 land and post-landing Chrome traces confirm whether avatar rAF still warrants a separate protocol/DOM-overlay project.
- **Compatibility tier: T0 transparent.** Embedded dashboard frontend assets only; zero wire, MCP schema, `/mcp` hello, or store changes.
- **Rejected:** Migrating to WebGPU/WGSL (not used anywhere in the repo); isolating scenery via a same-origin iframe (shares the same renderer main thread under Chromium site isolation and gives zero thread isolation); combining VRM avatar worker isolation into this ticket; async manager getters (`(3987)`); main-thread-only browser coverage (`(3989)`); worker-side DPR reads and main-thread-only standalone mounts (`(3990)`); terminating the worker on preset swap (`(3996)`); a second copy of the OffscreenCanvas worker scaffolding (`(3998)`, recorded in `261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker`: one shared `frontend/src/lib/` helper, owned by whichever track lands first).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Lifecycle & GPU resource hygiene:** Terminate the worker cleanly on scenery unmount, shell/tab teardown, or fallback switch (preset swaps reuse the worker per `(3996)`); release the previous preset's GPU programs and buffers inside the worker on swap; handle `webglcontextlost` / `webglcontextrestored` inside the worker and release GPU programs/buffers cleanly so no GPU memory/DWM surface leaks occur across reloads or preset switches.
- **Pause/visibility discipline:** Pause worker rendering immediately when the document is hidden, scenery is disabled, or `prefers-reduced-motion` requests static/paused presentation.
- Follow fast-verification-first policy (`(3807)=a`): no unfiltered `go test -tags browser` sweeps.
- Merge-overlap coordination (checked 2026-12-14):
  - No `ready/` ticket edits `frontend/src/scenery/*`, `gallery-scenery.ts`, `dashboard-scenery-manager.js`, or `build.mjs`.
  - `ai-docs/tickets/ready/261213-feat-frontend-composite-accumulation-budget-gate` drives the scenery portal in its composite fixture and asserts zero recurring scenery callbacks when hidden or opted out. Whichever lands second re-checks that fixture against worker mode, including the `(3987)` stats mirrors.
  - Parallel `todo/` sibling `261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker` also adds a `worker-source:` entry to `build.mjs` and an adapter entry to `allowlist.tsv` (`(3988)`). The second to land rebases onto the first's rows and re-counts debt rows (adapter rows never change `DebtCeiling`). The first to land owns the shared `(3998)` worker helper.
  - `dashboard-scenery-manager.js` sits under the 40 KiB merge cap: put protocol and proxy logic in `frontend/src/scenery/` rather than growing the manager.

## Prior Decisions

- 261205-feat-scenery-persistent-cache-and-json-loaf-slicing (2026-12-05, Decisions): "Keep a single mounted Scenery WebGL2 renderer/canvas owned by the persistent dashboard shell for the shell's lifetime, cached and continuously reused even when not visible." — bearing: constrains
- 261204-feat-pinned-gallery-new-page-3d-terrace-window (2026-12-05, Result): "Keep visibility and WebGL ownership in the host so the sky remains independent of ground selection and Phase 2 can mount lazily." — bearing: supports
- 12a7e855b3 (2026-12-12, commit): "No source overlap with the earlier clean-wave landings; retains peer verification and existing approved visual scope." — bearing: supports
- 261205-feat-pinned-gallery-launcher-terrace-dock-ui (2026-12-05, Result): "instrumented scenery-host's bound rAF directly to prove zero scenery rAF callbacks when OFF." — bearing: constrains
- d9a6e9a475 (2026-12-05, commit): "updated scenery-portal.browser.cjs to read canvas.__wsSceneryStats" — bearing: constrains
- 261207-feat-volumetric-sky-auto-hires-tiling-and-horizon-extinction (2026-12-07, commit): "Implement Phase 1 Leaf 1C of 261207-feat-volumetric-sky-auto-hires-tiling-and-horizon-extinction; preserve Phase 2 shaders." — bearing: constrains
- 091ed9449f (2026-12-06, commit): "Quarantine banner shows for EVERY layer, not only Dev as the ticket's Phase 3 item 5 phrases it: an official or user pack quarantined for slow frames or context loss otherwise leaves the user" — bearing: constrains
- 261213-feat-frontend-single-scheduler-and-static-contract-gate (2026-12-13, Decisions): "Reject newly introduced raw scroll-time geometry reads, DOM writes inside wsReadPhase, and unsanctioned requestAnimationFrame loops automatically in standard Go tests (without Node or Playwright)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery/*, agents-plugin-tool/frontend/src/gallery-scenery.ts, agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js, plus unit tests |
| scope.surface | cross-module | Worker message bridge and host lifecycle contract shared between gallery-scenery.ts, scenery-host.ts, and dashboard-scenery-manager.js |
| scope.new_public_symbol | yes | New scenery worker entry module and host-side proxy factory under `frontend/src/scenery/` (`(3987)`, `(3990)`); frontend-internal names chosen at implementation |
| scope.new_type_contract | yes | Frontend-internal worker message union (init/resize/preset/pause/resume/shader-pack/dispose plus stats/event/error replies) and stats snapshot mirrored per `(3987)`; no wire/MCP/store contract |
| scope.test_surface | new-files | Phase 1 adds frontend unit tests for worker protocol, fallback, lifecycle, and zero main-thread rAF alongside existing scenery tests |
| complexity.reuse_points | confirmed | worker-source: plugin in agents-plugin-tool/frontend/build.mjs#L121-L153; mount/setPresentation/setShaderPack in scenery-host.ts and dashboard-scenery-manager.js |
| complexity.side_effect_risk | moderate | transferControlToOffscreen permanently detaches main-thread getContext and breaks direct canvas.__wsSceneryStats/data-scenery-* attachment without explicit mirroring |
| risk.correctness | moderate | Worker context-loss recovery, ShaderPack quarantine/events, asyncInit cancellation, and fresh-canvas fallback state across async messaging |
| risk.fit | moderate | Must satisfy frontendcontract allowlist/rAF rules, 40 KiB merge cap on dashboard-scenery-manager.js, and existing browser test hooks |
| risk.test | high | OffscreenCanvas WebGL2 and zero-main-thread-rAF require worker doubles plus browser-level verification beyond Node unit tests |
| risk.security_or_contract | moderate | T0 target requires classic Blob worker without CSP changes while preserving existing launcher and shell-portal behavior |

## Phases

### Phase 1: WebGL2 Scenery OffscreenCanvas DedicatedWorker and Fallback

1. **Worker entry & protocol (`frontend/src/scenery/`):**
   - Separate DOM-free WebGL2 renderer host logic from DOM-bound canvas setup so the identical procedural GLSL renderer runs either on an `OffscreenCanvas` inside a DedicatedWorker or on an `HTMLCanvasElement` on the main-thread fallback.
   - Add the worker entry bundled via the `worker-source:` esbuild seam (Blob URL instantiation, zero CSP change) supporting `init`, `resize` (`width`, `height`, `dpr`), `config`/`theme`/`preset`, `visibility`/`pause`/`resume`, `shader-pack` / `clearQuarantine`, and `dispose` messages. Replies back to the manager carry stats snapshots, `ShaderPackEngineEvent` / quarantine state, `WsJank` stage durations, and error/context-lost reports (`(3987)`).
   - Add the worker rAF adapter entry to `internal/frontendcontract/testdata/allowlist.tsv`, retire or move the replaced `scenery-host.ts` debt rows, and re-count debt rows for `DebtCeiling` per `(3988)` (the adapter row never moves it).
2. **Manager integration (`dashboard-scenery-manager.js`, `frontend/src/gallery-scenery.ts`):**
   - Transfer `canvas.gl-scenery-canvas` via `transferControlToOffscreen()` when supported; fall back cleanly to main-thread `scenery-host.ts` if unsupported or if worker initialization reports `webgl2-unavailable` (recreating a fresh `<canvas>` before fallback since a transferred canvas cannot acquire a main-thread context).
   - Verify clean teardown (`worker.terminate()` plus Blob URL revoke per `(3990)`), worker reuse across preset swaps (`(3996)`), resize/DPR forwarding with throttling, and reduced-motion / hidden-tab pause behavior.
   - Install the host-side handle proxy and DOM mirrors of `(3987)`, and adapt the scenery browser suites per `(3989)`.
   - Keep the worker render loop visible to the visibility-lifecycle active-callback counts per `(3987)`. If the current main-thread scenery loop already feeds them, the worker reports through the same hook. Otherwise add that registration for the worker loop, so `261213-feat-frontend-composite-accumulation-budget-gate` still detects hidden-state ticking. Record which case applied in `### Result`.
3. **Fast verification (`(3807)=a`):**
   - Add frontend unit tests for the worker message protocol, canvas-transfer -> fallback recovery path (fresh canvas on worker failure), resize/pause/dispose lifecycle, and zero main-thread rAF scheduling while worker mode is active.
   - Local (from `agents-plugin-tool/`): `node frontend/build.mjs --install`, `npm run --prefix frontend typecheck`, `npm test --prefix frontend`, `python3 scripts/generate-package-assets.py --check`.
   - Remote offload profile from `exec.lock_profiles` if one is configured, else local `ws/exec.locked` (from `agents-plugin-tool/`): `npm run --prefix frontend verify`, `go test ./internal/frontendcontract/...`, and targeted `go test ./internal/wsdashboard` unit tests.
   - Targeted browser checks for the suites adapted under `(3989)`: `go test -tags browser -run '^(TestSceneryPortalBrowser|TestShaderPackBrowser|TestGalleryLaunchBrowser)$' ./internal/wsdashboard`. `TestSceneryPortalBrowser` runs `scenery-portal.browser.cjs` and `TestShaderPackBrowser` runs `shader-pack.browser.cjs`. `TestGalleryLaunchBrowser` runs `gallery-launch.browser.cjs`, and `gallery-dock.browser.cjs` runs inside it. The suites need `WS_PLAYWRIGHT_MODULE`. Cover worker mode and the test-only fallback override, on the same remote-or-local `ws/exec.locked` route. Never run an unfiltered `-tags browser` sweep (`(3807)=a`).

### Result (cb22182033) - 2026-12-15

**What landed (5ead63cac3..cb22182033):**
- `52a7acaa3d`: added the protocol spine in `frontend/src/scenery/worker-protocol.ts`. It holds the command and reply unions and the `SceneryWorkerSnapshot`. Snapshots are posted on init, on state transitions and throttled at `SCENERY_WORKER_STATS_INTERVAL_MS` (250 ms), never once per frame.
- `35f9e5195b`: extracted a DOM-free renderer core, `scenery-renderer.ts` (`mountSceneryRenderer(surface, options)`). It also holds `SCENERY_GL_FLAGS` and the pure helpers `sceneryState`, `sceneryAttributes` and `nextReseedSeed`. `scenery-host.ts` `mount()` is now the main-thread DOM wrapper, with the same signature, `HostOptions` and behavior. Every existing scenery test passes unchanged. The wrapper keeps the `win.requestAnimationFrame` reference inside `mount`, so the `scenery-host.ts mount` debt row stays valid, and it adds `retainedWeatherState()`.
- `7fc9ebac80`: added the shared, self-contained `(3998)` helper `frontend/src/lib/offscreen-worker.ts` (`startBlobWorker`, `supportsOffscreenTransfer`, `transferCanvas`). `terminate()` is idempotent and is the only place the Blob URL is revoked. Also added the worker runtime `scenery-worker-runtime.ts` behind an injected scope, the entry `scenery-worker-main.ts`, and `scenery-worker-source.ts`, which imports `worker-source:` text so the worker ships as a classic Blob worker with zero CSP or route change.
- `97b29d124a`:
  - Added `scenery-mount.ts`, the selector plus the `applyWeatherState` broadcast; `gallery-scenery.ts` re-exports from it.
  - Added `scenery-worker-proxy.ts`. It implements the unchanged `SceneryHostHandle` over snapshots `(3987)` and mirrors `__wsSceneryStats`, `__wsShaderPackFrameCost` and `data-scenery-seed`/`-archetype` (writes only on change). `reseed()` and `applyWeatherState()` set attributes synchronously. Pointer updates are coalesced through `layoutSchedulerFor(win).writePhase`. It posts `resize {width,height,dpr}` with a `matchMedia` resolution listener `(3990)`, forwards visibility and reduced motion, and applies a pack snapshot before notifying pack listeners. On `context-restoring` it dispatches a synthetic `webglcontextrestored`. Dispose terminates the worker on the `disposed` ack or after a 1000 ms grace timer.
  - `dashboard-scenery-manager.js`: the only change moves the `webglcontextrestored` listener from the canvas to `bg` with `capture: true`, so it survives a fresh-canvas fallback.
  - `allowlist.tsv`: one `adapter` raf row (`frontend/src/scenery/scenery-worker-main.ts` / `sceneryWorkerFrames.request`). The `scenery-host.ts mount` and `create.afterPaint` debt rows are unchanged, and so is `DebtCeiling` `(3988)`.
- `12c401be01`, `cb22182033`: adapted the browser suites `(3989)`, covered in the browser-suite list under Verification.

**Fallback rule (incl. `TestWeatherBrowser` finding):** The worker path runs only when all of these hold:
- `externalPresentation === true`, and the host is not a `<canvas>`.
- None of the non-cloneable hooks `registry`, `glFactory`, `now`, `raf`, `cancelRaf`, `setTimeout`, `clearTimeout`, `yieldTask` or `isIdle` is passed.
- The test-only override `window.__wsSceneryRenderMode` is not `'main'`. It is never a user setting.
- `Worker`, `Blob`, `URL.createObjectURL`, `OffscreenCanvas` and `transferControlToOffscreen` exist, and the bundled worker source is loaded.

`t`, `onReady`, `onContextLost`, `onContextRestored`, `onInitStage` and `onFallback` stay on the main thread inside the proxy and do not force a fallback, because the production manager passes them. `onInitStage` therefore carries the worker-measured `WsJank` stages. Under this rule `weather.browser.cjs` (`registry` + `now`) and the gallery-dock mounts (raf/now hooks) stay on the main thread, while production `dashboard-scenery-manager.js` and `gal-launch.js` mounts take the worker path.

After the canvas is transferred, a worker reply of `unsupported` (`webgl2-unavailable` / `worker-raf-unavailable`), a worker `error`, or a `DataCloneError` triggers the main-thread fallback. The proxy terminates the worker (which revokes the URL) and swaps in `canvas.cloneNode(false)`. It mounts `scenery-host.ts` with the original options. It then replays presentation, active, weather and the last shader pack. It resubscribes pack listeners, and the outer handle stays the same object. A failure before the transfer mounts on the main thread on the untouched canvas. A `webgl2-init-failed` reply goes to `onFallback`.

**Visibility lifecycle `(3987)`:** Case "not wired". Neither `scenery-host.ts` nor `dashboard-scenery-manager.js` registered with `wsActivityLease`; only `gal-launch.js` holds its own listener/observer lease. This phase adds a lease registration for the worker loop: owner `scenery-worker`, surface `scenery:worker`, with `raf = snapshot.looping ? 1 : 0`. The worker reports `looping` only on loop start and stop transitions, so hidden-state ticking stays detectable. The main-thread fallback loop is not registered; it keeps its existing behavior.

**Persistence `(3996)`:** Preset, archetype, visibility and pause changes are posted to the single worker. `terminate()` runs only on dispose (true unmount or shell teardown) and on the switch to main-thread fallback. GPU programs and buffers are released inside the worker on context loss and dispose through the core's existing `clearResources`/`packs.dispose` paths.

**Verification:**
- Local, from `agents-plugin-tool/` at `12c401be01`:
  - `node frontend/build.mjs --install`: 78 bundles, 0 warnings, tree clean afterwards.
  - `npm run --prefix frontend typecheck`: pass.
  - `npm test --prefix frontend`: 4031 tests, 4028 pass, 0 fail, 3 skipped.
  - `python3 scripts/generate-package-assets.py --check`: pass.
  - `cb22182033` changed only browser `.cjs` fixtures and `jstestwait-baseline.tsv`, so this local evidence still covers the frontend.
- Unit tests (Node doubles), new: `scenery-renderer.test.ts`, `scenery-worker-runtime.test.ts`, `scenery-worker-proxy.test.ts`, `scenery-worker-selector.test.ts` and `lib/offscreen-worker.test.ts`. `node --test src/scenery/*.test.ts src/lib/offscreen-worker.test.ts` shows 212/212 pass. `scenery-manager.test.cjs` shows 13/13 pass.
- w5090:
  - `go test ./internal/frontendcontract/...` passes after `cb22182033`, including `TestJSTestwaitRatchet`. Two retired `(top)` baseline rows were removed and none added.
  - `go test -run 'Scenery|Gallery|Frontend' ./internal/wsdashboard`: pass.
- Targeted browser runs (`-tags browser -run`), adapted under `(3989)`:
  - `scenery-portal`: the shell and standalone scenarios each run in worker mode, then main mode. In worker mode the suite asserts one `transferControlToOffscreen`, zero page webgl2 contexts, zero main-thread scenery rAF, and lease raf=1 while live. Quiescence now also counts scheduler-mediated scenery frames and requires a non-empty lease entry. Synthetic context loss is main-only.
  - `shader-pack`: `galleryPack` runs in worker mode; GL introspection and the GL-error sweep run under the main override.
  - `gallery-launch` `sceneryAcceptance`: dark runs in both modes, light and reduced in worker mode, and unavailable-WebGL2 and context loss in main mode. Worker runs assert zero scenery rAF; main runs assert more than zero.
  - `TestSceneryPortalBrowser`: PASS (both modes).
  - `TestGalleryLaunchBrowser`: all scenery iterations, worker and main, pass. The suite still FAILS on two issues. First, fixture 503s on `/api/locks?history=0` and `/api/alerts/history`; these reproduce on base `5ead63cac3`. With them filtered in a diagnostic remote copy only (never committed), every scenery run passed. Second, the later unchanged gallery-dock check "no labels wrap ... at 680". It is unverified on base, because the base run hit an unrelated 30 s locator timeout first.
  - `TestShaderPackBrowser`: the worker `galleryPack` step passes. The error sweep fails on the same 503s plus a companion THREE `KHR_parallel_shader_compile` warning; base `5ead63cac3` also fails this suite, at its slow-frames quarantine step.
  - `TestWeatherBrowser`: FAILS on the same fixture 503s, identically on base `5ead63cac3`. The test file is untouched and runs on the main thread.

**Review (lite):**
- `code-review-lite`: 0 Critical, 2 Important, both fixed in `cb22182033` (jstestwait ratchet keys; rAF quiescence probe tightened to include scheduler-mediated frames).
- `code-review-performance:medium`: clean, 4 Minor findings.

**Open (Minor):**
- The `gallery-scenery.mjs` bundle grows from 465 KB to 989 KB, because `worker-source:` inlines the worker without minification. Enabling `minify` in the shared `build.mjs` plugin would also change the companion worker bundle, so it is left for the sibling-track reconciliation.
- `initStats` is cloned on each throttled snapshot.
- `sceneryAttributes` is computed every frame before the dedupe.
- No-op `presentation`/`pointer` posts are not suppressed.
- `bundledWorkerSource` resolves two microtasks after module evaluation. This is safe for the manager, which waits `afterPaint`, but a direct `await import(); mount()` caller would take the main thread.
- After a worker-crash fallback, a reseed made in worker mode is not replayed.
- Worker-side `unsupported` fallback and OffscreenCanvas context loss are covered only by Node doubles, not Chromium.

**Coordination:** `261213-feat-frontend-composite-accumulation-budget-gate` must re-check its composite fixture against worker mode, using the `scenery-worker` lease and the `__wsSceneryStats` mirror. Sibling T1 should adopt `lib/offscreen-worker.ts` rather than adding a second helper `(3998)`.
