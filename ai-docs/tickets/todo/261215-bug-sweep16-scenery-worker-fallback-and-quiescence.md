---
title: WebGL2 배경 워커 폴백·정지 상태·격리 복구 수선 (스윕 16)
related:
  261214-refactor-webgl2-scenery-offscreencanvas-worker: follow-up repair for Sweep 16 graded findings SCN-01..SCN-07
---
# Fix WebGL2 Scenery Worker Fallback, Quiescence, and Quarantine Recovery Regressions (Sweep 16)

## Background

Immediate Sweep 16 (`6be83e95..e5ed88f9`, graded findings artifact `17da6bdc@b9c21fc5/review-paths/5d9855c9-01-findings.md`) identified zero Critical findings and seven Important findings (`SCN-01`..`SCN-07`), all scoped to FE Perf Track 3 (`261214-refactor-webgl2-scenery-offscreencanvas-worker`, merged at `83de9aa521fb`). Six same-subsystem minor follow-ups (`M01`, `M02`, `M03`, `M06`, `M07`, `M08`) sit in the same `frontend/src/scenery/` and `frontend/src/shader-pack/canvas-frame-cost.ts` modules and are bundled cleanly in this repair pass.

Per the Immediate Sweep repair rule, clearly bounded review repairs that enforce already-settled contracts (`(3837)=a`, `(3987)`, `(3989)`, `(3990)`, `(3996)`, `(3988)`, `frontend-authoring.md` §5, `layout-scheduler.ts:76`) are owned autonomously to clear the review-watermark slice.

## Decisions

Inherited settled contracts from `261214-refactor-webgl2-scenery-offscreencanvas-worker` and standing workflow policy:

- **`(3837)=a` (OffscreenCanvas DedicatedWorker isolation with main-thread fallback):** WebGL2 scenery renders in a DedicatedWorker via `worker-source:` Blob URL (zero CSP changes) with automatic main-thread WebGL2 fallback and zero main-thread scenery `rAF` in worker mode.
- **`(3987)` (Synchronous proxy contract, scheduler-only pointer coalescing, lease/quarantine bridging):** Main-thread proxy implements `SceneryHostHandle` synchronously over worker snapshots; `reseed()` is synchronous; `setPointer` coalesces at most once per frame exclusively through `wsLayoutScheduler` (`frontend/src/lib/layout-scheduler.ts:76` — `null` or declined write means "no layout work here", never run immediately; verified that every production document loading `dashboard-scenery-manager.js` or `gallery-scenery.mjs` loads `wb/layout-phase.js` first per `internal/wsdashboard/pages.go:45,54` and `asset_source_test.go:46`); worker loop registers with `wsActivityLease`; `ShaderPackEngineEvent` and quarantine state bridge across worker mode and main-thread fallback; DOM mirrors (`__wsSceneryStats`, `__wsShaderPackFrameCost`, `data-scenery-seed`, `data-scenery-archetype`) stay on the same elements.
- **`(3989)`, `(3990)`, `(3996)`, `(3988)` (Browser verification, main-thread DPR/matchMedia, persistent worker, allowlist invariant):** Browser suites verify worker mode plus `__wsSceneryRenderMode='main'` fallback; main thread owns DPR and `matchMedia` listeners; Blob URL revokes only on terminate/dispose; one persistent worker serves preset/visibility swaps; symbol-level `adapter` allowlist entry keeps `DebtCeiling` unchanged.
- **`(3807)=a` (Fast-verification-first for frontend):** Run `npm run --prefix frontend verify`, targeted Node suites, targeted Go asset tests, and targeted `-tags browser -run` suites rather than unfiltered `-tags browser` sweeps.
- **Compatibility tier:** `T0 transparent`. Only embedded frontend sources, tracked rebuilt `gallery-scenery.mjs`, and tests change; no MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest surface changes.
- **Scope boundary:** Includes all 7 Sweep 16 Important findings (`SCN-01`..`SCN-07`) plus 6 same-subsystem minor follow-ups (`M01`, `M02`, `M03`, `M06`, `M07`, `M08`).
- **Rejected / Deferred:** `M04` (`scenery-portal.browser.cjs:86` + `jstestwait-baseline.tsv:1342` shared quiescence helper across distinct window counter shapes `__sc` vs `__sceneryRaf`) and `M05` (`ai-docs/manuals/frontend-authoring.md:47,103` doc-only wording reconciliation) are deferred as Sweep 16 minor follow-ups to keep the repair diff isolated to scenery runtime/tests and avoid baseline-file/manual merge churn.

## Constraints

- **Required Implementation Convention manuals:** Read and obey before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md` (especially §5 zero-work invariant and `allowlist.tsv` `DebtCeiling` invariance)
  - `ai-docs/manuals/live-ui-workflow.md`
- **Tracked generated bundle parity:** After editing `agents-plugin-tool/frontend/src/scenery/*` or `shader-pack/*`, rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/gallery-scenery.mjs` via `node frontend/build.mjs --install` (stage/commit it explicitly since `.gitignore:30-31` ignores `assets/generated/*` while `gallery-scenery.mjs` is tracked) and verify `python3 scripts/generate-package-assets.py --check`.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** Zero new fixed sleeps (`setTimeout` / `waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` rows.
- **Asset size cap:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` (currently 29,610 bytes) must stay well below 40 KiB.
- **Static contract & debt guard:** Keep `internal/frontendcontract` `DebtCeiling` unchanged; do not add new allowlist debt rows.
- **Disjoint scope:** Do not modify Sweep 17 T2 whiteboard virtualization / panel-freeze files (`dashboard-board-*.js`, `dashboard-panel-freeze.js`, `cards-*.js`).
- **Host-neutral test execution:** Run Go tests via configured `ws/exec.locked` profiles (never hardcode machine hostnames in tracked files or tests).

## Phases

### Phase 1: Repair Sweep 16 findings SCN-01..SCN-07 and same-subsystem minors M01..M03, M06..M08

Fix all seven Important findings (`SCN-01`..`SCN-07`) and six same-subsystem minor follow-ups (`M01`, `M02`, `M03`, `M06`, `M07`, `M08`) against the Sweep 16 graded findings artifact `17da6bdc@b9c21fc5/review-paths/5d9855c9-01-findings.md`.

#### 1. `SCN-01` — Fallback recovery from worker error while context-lost
- **Defect:** After worker `context-lost`, `dashboard-scenery-manager.js:153,284,331-339` sets `lost = true; ready = false; sync()`, which calls `handle.setActive(false)` and `handle.setPresentation({ visible: false, ..., paused: true })`. If a worker error triggers `fallback()` (`agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:155-184`) before `context-restoring`, the proxy swaps in a fresh cloned canvas, mounts `deps.mountMain(options)` (`asyncInit: true`), and immediately replays the stale `{ visible: false, paused: true }` and `setActive(false)`. The async main-thread renderer (`agents-plugin-tool/frontend/src/scenery/scenery-renderer.ts:217-222,267-269`) blocks in `tasks.waitUntilResumed()` awaiting `initAllowed()`, so `onReady` never fires and manager `lost` never clears (deadlock).
- **Required behavior:** Hand the replacement canvas through the existing capture-phase restoration notification on `bg` (`dashboard-scenery-manager.js:212-217`, `webglcontextrestored`) and recompute manager engagement before replaying presentation/active state onto the fallback host, while preserving independently hidden, yielded, or disabled state.
- **Regression test:** In `scenery-worker-proxy.test.ts` (and `scenery-manager*.test.cjs` if covering the manager loop), test worker `context-lost` followed by worker error before `context-restoring` under **both** visible/enabled (recovers and reaches ready without deadlock) and independently disabled/hidden (remains paused/inactive) conditions.

#### 2. `SCN-02` — Preserve live `prefers-reduced-motion` across fallback
- **Defect:** `dashboard-scenery-manager.js:275` passes an explicit mount-time boolean `reduced` in `SceneryMountOptions`. Later `reducedQuery` changes update proxy state (`scenery-worker-proxy.ts:65-66,224-226`), but `mountInner()` (`:167`) calls `deps.mountMain(options)` with the stale mount-time `options.reduced`, overriding `mql?.matches` at `scenery-host.ts:39-40` so the fallback animates despite reduced motion.
- **Required behavior:** Pass the live `reduced` preference when mounting the main-thread fallback host (e.g., `{ ...options, reduced }`), preserving all other `HostOptions`/`SceneryMountOptions` fields.
- **Regression test:** Update `scenery-worker-proxy.test.ts` (including adjusting the strict reference equality check around `:261` if options are cloned) and add a test that flips `prefers-reduced-motion` while in worker mode, fails the worker, and asserts the fallback renders a static visible replacement (`reduced === true`, non-looping).

#### 3. `SCN-03` — Preserve shader-pack quarantine and retained revision across fallback
- **Defect:** `scenery-worker-proxy.ts:73,128,167-180` forwards `pack-event` without tracking quarantine state and unconditionally replays `handle.setShaderPack(lastPack.source)` onto a fresh unquarantined `ShaderPackEngine` (`frontend/src/shader-pack/engine.ts:68,469-474`). On worker failure, the offending shader compiles and commits on the main thread, clearing `stillQuarantined()` (`dashboard-scenery-manager.js:80`) and dismissing the recovery banner (`internal/wsdashboard/assets/dashboard-shader-pack-overlay.js:174-181`) without a user Reload. Conversely, skipping `setShaderPack` without retaining the quarantined source leaves `active = null` so clicking Reload (`clearQuarantine()` at `engine.ts:430-446`) does nothing.
- **Required behavior:** Track quarantine state and retained pack source/revision in the proxy (including initial `options.shaderPack` if provided) and preserve quarantine across main-thread fallback so the fallback keeps rendering the safe ground, keeps the recovery banner intact (`stats.pack === null`), and only compiles/commits the retained revision when the user invokes `clearQuarantine()` (Reload).
- **Regression test:** In `scenery-worker-proxy.test.ts` (and `shader-pack` / `scenery-host` tests if engine options are extended), test a quarantined worker failing before user Reload: verify the offending pack is NOT compiled/committed on fallback, safe ground stays active, quarantine/banner state remains intact, and invoking `clearQuarantine()` on the fallback rebuilds and commits the retained revision.

#### 4. `SCN-04` — Zero visual dispatch and state deduplication while portals are suspended or OFF
- **Defect:** Violating `ai-docs/manuals/frontend-authoring.md` §5:
  - `dashboard-scenery-manager.js:381-387,405` keeps `pointermove` forwarding whenever `selected && selected.rect`, even when suspended/yielded/hidden/OFF.
  - `dashboard-scenery-manager.js:46-56,408,331-352` (`sceneryOverlayObserver` -> `shSceneryYield` -> `setOverlayYield` -> `sync`) re-invokes `handle.setActive(false)` and `handle.setPresentation(...)` on every unrelated shell DOM mutation outside `#ws-scenery-portal` even when `yielded` and inactive state did not change.
  - `scenery-worker-proxy.ts:186-198,262-275,295-299` schedules main-thread `layoutScheduler` write jobs and posts `{ type: 'pointer' }` / `{ type: 'presentation' }` / `{ type: 'active' }` / `{ type: 'resize' }` even while suspended, and does not cancel an already-queued `pointerTicket` on suspension (`setActive(false)`, `setPresentation({ visible: false | paused: true })`, `onVisibility` hidden).
- **Required behavior:** Gate pointer forwarding, scheduler job queuing, and worker delivery when suspended/yielded/hidden/OFF/reduced/dragging; cancel any pending queued pointer ticket/sample on suspension; deduplicate unchanged `setOverlayYield` and repeated inactive `setActive` / `setPresentation` / `resize` posts across both `dashboard-scenery-manager.js` and `scenery-worker-proxy.ts`.
- **Regression test:** Exercise pointer moves and unrelated shell DOM mutations while the portal is yielded (e.g., open shell dialog) and while OFF, asserting zero scheduled layout jobs and zero worker messages (`pointer`, `presentation`, `active`, `resize`), and confirming queued pointer work is cancelled upon suspension.

#### 5. `SCN-05` — Remove pointer microtask bypass of `wsLayoutScheduler`
- **Defect:** `scenery-worker-proxy.ts:194-197` falls back to `queueMicrotask(() => { ... flushPointer(); })` when `layoutSchedulerFor(win)` returns `null` or `writePhase` returns `{ queued: false }`. This violates decision `(3987)` and `frontend/src/lib/layout-scheduler.ts:23-26,74-78` ("Callers treat null as 'no layout work here', never as 'run immediately'"), allowing multiple posts per frame or delivery of rejected work while active.
- **Required behavior:** Deliver pointer samples strictly through accepted `layoutSchedulerFor(win).writePhase(...)` jobs. When no scheduler exists or `writePhase` declines (`!ticket?.queued`), do not schedule a microtask; clear pending queued state cleanly and allow subsequent active pointer input to retry on the next accepted write job.
- **Regression test:** Update `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.test.ts:177-184,388-405` to assert zero pointer messages when the scheduler is absent or declines a write, and verify delivery succeeds once a later write job is accepted.

#### 6. `SCN-06` — Assert visible reduced-motion startup quiescence and resume in browser test
- **Defect:** `agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.browser.cjs:418,436-446` checks `frames >= 1` for `['reduced', 'worker']`, skips lines 436–442, and clicks `.gl-scenery-toggle` OFF before calling `sceneryQuiet`, leaving initial reduced-motion quiescence (`scenery-worker-runtime.ts:94`) untested while visible.
- **Required behavior:** In `gallery-launch.browser.cjs`, while the reduced-motion worker portal is still **visible**, assert a non-empty worker activity lease reaches `raf === 0` after settling and mirrored frame counts stay static (`sceneryQuiet`); then clear the reduced-motion preference (e.g., `page.emulateMedia({ reducedMotion: 'no-preference' })`) and assert the same visible canvas resumes animating (frame count advances). Keep condition-based waits only.

#### 7. `SCN-07` — Prove real worker quarantine and recovery transaction
- **Defect:** `agents-plugin-tool/frontend/src/scenery/scenery-worker-runtime.test.ts:134,157-166` sends `frame-cost` before disposal without assertions and only tests `shader-pack` with `source: null` followed by `clear-quarantine`, never exercising quarantine forwarding or retained revision recovery.
- **Required behavior:** Add a worker runtime transaction test in `scenery-worker-runtime.test.ts` that loads a real gallery shader pack through the runtime, injects slow frame cost via `{ type: 'frame-cost', ms: ... }` to trigger quarantine, asserts forwarded `pack-event` `'quarantine'` with `snapshot.stats.pack === null`, resets frame cost to `0` and sends `{ type: 'clear-quarantine' }`, and verifies the retained revision recommits (`pack-event` `'committed'`) and draws cleanly (without crashing the worker).

#### 8. Same-subsystem minor follow-ups (`M01`, `M02`, `M03`, `M06`, `M07`, `M08`)
- **`M01` (`scenery-worker-proxy.ts:62,173,303-305`):** Preserve `userSeed` across fallback when `override` is null or has no explicit `seed` without polluting `override.seed` (so a subsequent `applyWeatherState(null)` still behaves per `scenery-host.test.ts:130`).
- **`M02` (`scenery-worker-runtime.ts:106-107`):** Publish the final static snapshot after rapid reduced-motion resizes (so 250 ms throttling does not leave final `width`/`height`/`frames` stale indefinitely when `looping` stays `false`).
- **`M03` (`scenery-worker-proxy.ts:358-361`, `scenery-worker-runtime.ts:155`, `frontend/src/shader-pack/canvas-frame-cost.ts:1-9`):** Share `__wsShaderPackFrameCost` normalization and property installation via `canvas-frame-cost.ts`.
- **`M06` (`scenery-worker-selector.test.ts:47-52,74-85`):** Assert each required main-thread fallback hook against an explicit independent hook list (not solely importing the SUT's `SCENERY_MAIN_THREAD_HOOKS` array) and independent cases so removing a hook from the selector cannot silently drop its test.
- **`M07` (`scenery-worker-runtime.test.ts:38-42,129-135`):** Implement `renderFrame` on the fake ground adapter and render a frame after `pointer` (before sending `reduced-motion: true`) to assert normalized `pointerX`/`pointerY`/`pointerActive` delivery and subsequent clearing once reduced motion recenters the camera.
- **`M08` (`scenery-worker-proxy.ts:200-205,262-269`, `scenery-worker-runtime.ts:143-147`):** Avoid triggering two forced WebGL draws for a single settled reduced-motion resize (`setSize` + `setPresentation`), while preserving DPR-only updates from `armResolution` (`:235`) and updating affected unit assertions (`scenery-worker-proxy.test.ts:129-134` if message shape changes).

#### Verification
Run from `agents-plugin-tool/` (using configured `ws/exec.locked` profiles for Go tests):
1. `node frontend/build.mjs --install` (verify `internal/wsdashboard/assets/generated/gallery-scenery.mjs` updated and staged)
2. `npm run --prefix frontend verify` (TypeScript typecheck + Node tests + `TestFrontendSourceContract|TestJSTestwaitRatchet`)
3. `python3 scripts/generate-package-assets.py --check`
4. `node --test internal/wsdashboard/testdata/scenery-manager*.test.cjs`
5. `go test -count=1 -run 'TestGeneratedAsset|TestGallerySceneryAsset|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
6. Targeted opt-in browser check (`-tags browser`, with `WS_PLAYWRIGHT_MODULE` + `node`, per `(3807)=a`):
   `go test -tags browser -count=1 -run '^(TestGalleryLaunchSceneryManager|TestSceneryPortalBrowser|TestShaderPackBrowser|TestGalleryLaunchBrowser)$' ./internal/wsdashboard`
