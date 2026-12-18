---
title: "컴패니언 하늘 베이크 메인 스레드 스톨 제거 및 오버레이 일시정지 통합 (P0)"
priority: P0
related:
  261218-bug-overview-fast-updates-and-dom-hotspots: independent sibling split of the 2026-12-18 12:54 KST Overview slowdown fix; not blocked-by
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 74caacdf11f77c7a
sage-review-design-reviewed: 74caacdf11f77c7a
completed: 2026-12-18
---

# Remove Companion Sky Bake Main-Thread Stall and Integrate Overlay Yield (P0)

## Background

The 2026-12-18 12:54 KST Overview slowdown investigation captured a 9.15s Chrome Performance trace showing 54.9% / 4.94s self time in WebGL `getParameter` across 88 ticks. Per `(6017)=a`, the fix is split into two independent tickets; this P0 ticket addresses the #1 root cause (sky-bake GL query churn and unpaused sky rendering behind overlays), while `261218-bug-overview-fast-updates-and-dom-hotspots` covers Overview fast updates and DOM hotspots independently.

Verified source evidence in this checkout:

- `agents-plugin-tool/frontend/src/scenery/sky-base.ts:666-705` implements `stepBake`; it unconditionally calls `withSkyBake(gl, res!, ...)` at line 688 and `bindNoise()` at line 692 on every tick, even when no atmosphere update, preview, or ambient bake work exists.
- `agents-plugin-tool/frontend/src/scenery/sky-bake-setup.ts:90-102` implements `withSkyBake`, which calls `saveGL(gl)` and `restoreGL(gl, saved)` around every draw callback; `setupUnit` is at lines 108-155, `bindNoise` at 157-161, and `bakeStage` at 163-188.
- `agents-plugin-tool/frontend/src/scenery/sky-gl.ts:156-177` implements `saveGL` with 14 `getParameter` calls, 10 `isEnabled` calls, and 3 `activeTexture` calls; `restoreGL` is at lines 179-197. `withInitTexture`/`withInitTargets` at lines 51-75 are the existing staged-save precedent; `dropDeletedTextureBindings` is at lines 204-209.
- `agents-plugin-tool/frontend/src/scenery/sky-base.ts:427-465` implements `advanceClocks`, `differs` is at lines 529-538, `isTransitioning` at 753-757, and the default `morphTickMode: 'slow'` is at line 68.
- `agents-plugin-tool/frontend/src/scenery/sky-fade.ts:101-142` implements `runBakes`; `ambientDebt` is declared at line 45 and accumulated at line 126; `isTransitioning` is at lines 168-172, and `hasChanges` at 93-99.
- `agents-plugin-tool/frontend/src/scenery/sky-profile.ts:99-113` defines `RAIL_COMPACT_SKY_PROFILE` with `ambientTilesPerSec: {slow: 25, normal: 30}` at line 102.
- `agents-plugin-tool/frontend/src/companion-stage/sky-adapter.ts:24-72` creates the stage sky via `createSkyBase`, selects `rail-compact` at line 53, calls `sky.stepBake(dt, time)` at line 64, and reports `needsActiveCadence` at line 70. `agents-plugin-tool/frontend/src/companion-stage/renderer.ts:237-239` drives `sky.update(frame.time)`.
- `agents-plugin-tool/frontend/src/shader-pack/sky-host-stage.ts:15-59` implements the ShaderPack sky host (`createStageSkyHost`), including `select`, `update`, `busy`, and disposal paths.
- `agents-plugin-tool/frontend/src/companion-stage-window.ts:150-195` implements `measureGeometry`, `render` is at 229-264, `tick` at 266-272, `stageLease` registration at 417-430, and `onVisibility` reporting at 22 and 73-77.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-window.js:54-66` implements `syncWeather`, which only checks `doc.hidden`, `stage`, `stageVisible`, backend, and eligibility before subscribing to `WsWeatherFeed`; `onVisibility` wiring is at lines 386-390 and `windowLease` at 75-96.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js:35-45` implements `shVisibleOverlay`, `shSceneryYield` at 46-50, the overlay `MutationObserver` at 51-61, and `setOverlayYield` at line 478. `engaged()` at line 163 gates gallery scenery on `!yielded`.
- `agents-plugin-tool/frontend/src/scenery/scenery-renderer.ts:269-274` implements `initAllowed`/`visible` gates, and `setPresentation` is at lines 588-599. `agents-plugin-tool/frontend/src/scenery/scenery-host.ts:84-90` implements the gallery `domAllowed` gate.
- Overview is represented by `.d-ov-layer` (`agents-plugin-tool/internal/wsdashboard/assets/overview.js:596`, `dashboard-overview.css:6`) and the root `[data-overview]` attribute (for example `agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js:238`).
- Three.js 0.187.0 is VRM-only on a separate canvas/context (`agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs:20`, `agents-plugin-tool/frontend/src/companion-scene/three-types.ts:1`).

## Decisions

- `(6017)=a` (Owner confirmed): Split the 2026-12-18 12:54 KST Overview slowdown fix into two tickets; this P0 ticket addresses the #1 root cause (54.9% / 4.94s self in WebGL `getParameter` across 88 ticks in a 9.15s Chrome Performance trace). Rejected: a single combined ticket covering both root causes.
- `(6029)=a` (Owner confirmed): Completely pause BOTH companion stage AND gallery scenery sky rendering and cloud baking while Overview (`.d-ov-layer` / `[data-overview]`) or any modal/drawer overlay is open; resume immediately upon close. Rejected: `(6029)` Option B — keep running at reduced cadence behind a translucent scrim.
- `(6030)=a` (Owner confirmed): Lower rail-compact ambient cloud morph from the continuous 25 tiles/s treadmill to a wind/phase-driven slower cadence (~6–8 tiles/s cap, coalesced into infrequent strip batches) and pause ambient morph during active user scroll/input/overlays. Rejected: `(6030)` Option B — disable continuous ambient morph completely; Option C — keep the current 25 tiles/s rate.
- `(6031)=ok` (Owner confirmed): Technical architecture settled:
  - Gate `withSkyBake()` in `sky-base.ts` on a cheap CPU-only `hasWork` predicate (`matchesAtmosphere`, `cold`/`presetChanged`/`compositionDirty`, `pendingPreviews`, runnable burst work, `hasAmbientWork(dt)` — a new predicate to add to `sky-fade.ts`, not currently exported (empty search: no `hasAmbientWork` match under `agents-plugin-tool/frontend/src`; nearest existing state is the `ambientDebt`/batch accounting in `runBakes`, `sky-fade.ts:101-142`)) so zero-work and zero-tile ticks issue ZERO `saveGL`/`restoreGL` calls; relocate unconditional `bindNoise()` into the active bake setup path (`setupUnit`/`bakeStage`) so host texture unit clobbering still self-heals on real bakes. Rejected: pushing `withSkyBake` inside `bakeStage` (would double saves on burst+ambient ticks); leaving `bindNoise()` unconditional outside the active bake path.
  - Trim provably-dead GL queries in `sky-gl.ts` (`DEPTH_WRITEMASK`, `DEPTH_FUNC`; make `READ_FRAMEBUFFER_BINDING` conditional on warm-preview blit) and narrow/split the per-bake save set following the existing `withInitTexture`/`withInitTargets` precedent (`sky-gl.ts:51-75`). Respect the shared 3-host contract of `sky-base.ts` (legacy stage renderer, ShaderPack `sky-host-stage`, and gallery `scenery-renderer`) — no Three.js dependency (Three.js 0.187.0 is VRM-only on a separate canvas/context). Rejected: adding a Three.js dependency to sky rendering.
  - Lift the existing overlay-yield observer (`dashboard-scenery-manager.js:35-62` `shVisibleOverlay`/`shSceneryYield`) into a shared overlay-yield signal, add Overview (`.d-ov-layer` / `[data-overview]`) to the yield selector set, and wire it into BOTH `companion-stage-window.ts` (via `stageLease`/`setOverlayYield` so `fpsMode` drops to 0, rAF/timers cancel, and host `WsWeatherFeed` unsubscribes per `frontend-authoring.md:169-174`) AND gallery scenery (`scenery-renderer.ts`).
  - Phase 1 diagnostic gate: before finalizing GL-query vs cadence tuning, measure/profile GPU bake-draw wait vs `saveGL` `getParameter` read-back cost (the 56ms/tick trace wait may reflect GPU queue saturation flushed by sync `getParameter` IPC) so both IPC frequency and GPU work are verified eliminated.
  - Deterministic regression tests (pure virtual-clock `node:test` + host VM tests; zero per-test timeout literals / fixed sleeps per jstestwait ratchet and `testing.md`):
    1. Zero `getParameter`/`isEnabled`/`drawArrays` on idle ticks (`morphTickMode='off'`, `cloudsEnabled=false`) in `sky-base.test.ts`.
    2. Zero `getParameter`/`isEnabled` on zero-tile active ticks (`debt < batch`) in `sky-base.test.ts`; cover zero-dt runnable bursts and fade-only ticks so GL gating cannot stall CPU fade progression or burst refinement.
    3. Zero stage rAF/timers/GL calls and `fpsMode===0` while overlay-occluded, with a single resume frame on close, in `companion-stage-window.test.ts`.
    4. Ambient morph cadence cap (tiles/s and `drawArrays` over a 10s virtual window) and scroll/input pause in `sky-base.test.ts` / `sky-tier-fade.test.ts`; update the old compact 25/30 assertion in `sky-profile.test.ts:68` while preserving full-profile, rotation and fade-budget expectations.
    5. Host overlay-yield wiring unsubscribing `WsWeatherFeed` and pausing gallery scenery in `frontend-companion-stage-window.test.js` / scenery lifecycle tests; cover root `data-overview` changes, initial state before mount, overlapping overlays through final release, and preserved shell dim/popover/toast-overlap/hidden-ancestor behavior.
    6. Dedicated coverage for `dropDeletedTextureBindings` (`sky-gl.ts:204-209`) in `agents-plugin-tool/frontend/src/scenery/sky-base.test.ts`, reusing its existing `fakeGL` harness.
  - Verification plan per `frontend-authoring.md` and frontend-fast-verify-policy: `cd agents-plugin-tool && node frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, `python3 scripts/generate-package-assets.py`, targeted untagged Go tests (`./internal/frontendcontract`, `./internal/wsdashboard`), and a live-source visual check plus targeted browser test if needed (never unfiltered `-tags browser`). Never hardcode remote build-host names in the ticket.
- (6046) [technical] Place the dedicated `dropDeletedTextureBindings` regression coverage in the existing `sky-base.test.ts` over a new standalone test file: it already imports the shared `fakeGL` fixture and exercises sky GL state, so it can directly test the helper without introducing another test surface. Rejected: adding a separate test file solely for this helper.
- (6047) [technical] Gate GL work only, with CPU fade progression and change scheduling outside the gate and ambient debt advanced exactly once per tick; include runnable burst stages even at zero dt or with ambient morph off. This preserves preview refinement (`sky-base.ts:495-502`) and parameter-change bursts (`sky-fade.ts:84-91`). Rejected: using the enumerated atmosphere/preview/ambient checks alone, which can strand bursts or fades.
- (6048) [technical] Use `DRAW_FRAMEBUFFER` for draw-only paths before making `READ_FRAMEBUFFER_BINDING` snapshots conditional; retain complete restoration for blits, resource construction, and tier replacement. Existing `FRAMEBUFFER` binds in `sky-bake-setup.ts:168`, `sky-atmosphere.ts:46`, and `sky-tier.ts:123` change both bindings. Rejected: dropping read-binding snapshots while retaining those dual-binding mutations, which breaks caller state pinned by `sky-preview.test.ts:26-40`.
- (6049) [technical] Update the existing compact cadence assertion in `sky-profile.test.ts:68` under (6030), while retaining full-profile expectations and checking existing rotation and fade budgets. Rejected: leaving the old 25/30 assertion, which contradicts the confirmed lower compact cadence.
- (6050) [technical] The shared yield observer must observe root `data-overview` changes, seed state before mounting, and retain shell dim, popover, toast-overlap and hidden-ancestor behavior, with overlapping overlays held through final release. `overview.js:743` changes the attribute while the existing root observer watches class only. Rejected: selector-only expansion, which misses root attribute changes and can resume too early.
- Compatibility tier: T0 transparent (frontend TS/JS assets only; no MCP tool, wire protocol, or persistent store schema changes). If implementation requires any cross-version surface change, stop and re-grade compatibility before proceeding.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- `agents-plugin-tool/` is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`; decide by measurement, avoid redundant hot-path work, and report before/after GL-query, bake-draw, and cadence evidence.
- `agents-plugin-tool/` tests and support code follow `ai-docs/manuals/testing.md`; use unified wait criteria, zero per-test timeout literals or fixed sleeps in JS/TS, and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green.
- `agents-plugin-tool/internal/` changes follow `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- `agents-plugin-tool/internal/wsdashboard/assets/` changes follow `ai-docs/manuals/dashboard-style.md`; preserve canonical UI tokens and classic-script boundaries.
- `agents-plugin-tool/frontend/` and `agents-plugin-tool/internal/wsdashboard/assets/` changes follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/live-ui-workflow.md`; preserve the hidden/closed/off-screen zero-work invariant (`frontend-authoring.md:169-174`), live-source workflow, and generated-asset parity if generated assets are touched.
- Follow fast-verification-first FE policy: run the frontend build and verify, generated-asset parity when applicable, the static frontend contract gate, targeted untagged Go tests, and a live visual check. Do not run unfiltered `-tags browser` suites.
- Before heavy verification, inspect local `exec.lock_profiles` through `ws/config.get` or local machine context. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.

## Prior Art

- Staged save precedent: `withInitTexture`/`withInitTargets` in `agents-plugin-tool/frontend/src/scenery/sky-gl.ts:51-75`.
- Existing overlay-yield observer: `shVisibleOverlay`/`shSceneryYield` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js:35-62`; a second `shVisibleOverlay` copy exists in `dashboard-shell-bridge.js:14`.
- Existing activity leases: `stageLease` in `agents-plugin-tool/frontend/src/companion-stage-window.ts:417-430` and `windowLease` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-window.js:75-96`.
- Existing gallery gates: `domAllowed` in `agents-plugin-tool/frontend/src/scenery/scenery-host.ts:84-90` and `initAllowed`/`visible` in `agents-plugin-tool/frontend/src/scenery/scenery-renderer.ts:269-274`.
- Existing test surfaces: `agents-plugin-tool/frontend/src/scenery/sky-base.test.ts`, `sky-tier-fade.test.ts`, `scenery-renderer.test.ts`, `agents-plugin-tool/frontend/src/companion-stage-window.test.ts`, `agents-plugin-tool/internal/wsdashboard/frontend-companion-stage-window.test.js`, `frontend-companion-scenery-lifecycle.test.js`, and `agents-plugin-tool/internal/wsdashboard/testdata/scenery-manager.test.cjs`.

## Prior Decisions

- 28277ebd (2026-12-17, commit): "The async DOM renderer needs task boundaries between atmosphere, target allocation and each warm-up" — bearing: constrains
- 261216-bug-scenery-main-thread-webgl-init-and-tier-stall (2026-12-17, commit): "Lead approved refreshing only the two already-tracked shipping bundles (gallery-scenery.mjs, companion-stage-window.mjs) per established repo precedent" — bearing: constrains
- 0b5ac844 (2026-12-06, commit): "Use querySelectorAll plus closest([hidden]) so hidden ancestors do not count while preserving every visible overlay match" — bearing: constrains
- e12993ee (2026-12-05, commit): "Split GL resource management, bake setup, draw passes, presets, composition, and engine types to keep every new module below 35,000 bytes and preserve the 40,960-byte ceiling" — bearing: constrains
- 261205-feat-shared-sky-weather-shader-module-and-left-backdrop (2026-12-05, Result): "Tracked burst-promoted fades (burstFade[]) separately from ambient slow-morph fades so calm idle skies downshift to 6 FPS" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | sky-base.ts, sky-gl.ts, sky-fade.ts, sky-bake-setup.ts, sky-profile.ts, sky-adapter.ts, sky-host-stage.ts, companion-stage-window.ts, renderer.ts, scenery-renderer.ts, dashboard-scenery-manager.js, dashboard-companion-stage-window.js |
| scope.surface | cross-module | sky-base.ts is shared by companion-stage/sky-adapter.ts, shader-pack/sky-host-stage.ts, and scenery/scenery-renderer.ts; wiring spans frontend TS and wsdashboard assets |
| scope.new_public_symbol | yes | New hasAmbientWork predicate in sky-fade.ts and a shared overlay-yield signal consumed by companion-stage-window and scenery hosts |
| scope.new_type_contract | unknown | Ticket names no new shared type; overlay-yield signal and hasWork predicate shapes are unsettled implementation choices |
| scope.test_surface | existing | sky-base.test.ts, sky-tier-fade.test.ts, sky-profile.test.ts, sky-preview.test.ts, companion-stage-window.test.ts, frontend-companion-stage-window.test.js, frontend-companion-scenery-lifecycle.test.js, testdata/scenery-manager.test.cjs; group 6 uses sky-base.test.ts with the existing fakeGL fixture |
| complexity.reuse_points | confirmed | Existing overlay observer dashboard-scenery-manager.js:35-62, stageLease companion-stage-window.ts:417-430, staged-save precedent sky-gl.ts:51-75 |
| complexity.side_effect_risk | moderate | Pauses rendering, cancels rAF/timers, and unsubscribes WsWeatherFeed across three hosts; resume must restore weather and cadence |
| risk.correctness | moderate | GL save-set narrowing and idle gating must preserve state restore across three hosts; diagnostic gate unsettles GPU-wait vs IPC-cost split |
| risk.fit | moderate | Shared overlay-yield signal must bridge classic-script dashboard assets and TS modules; remaining changes reuse existing leases and observers |
| risk.test | moderate | Six new deterministic test groups across node:test and dashboard JS harnesses under the jstestwait ratchet |
| risk.security_or_contract | low | T0 frontend assets only; no MCP tool, wire protocol, or persistent store schema change named |

## Phases

### Phase 1: Eliminate idle sky-bake GL churn and pause sky rendering behind overlays

Implement the settled `(6029)=a`, `(6030)=a`, and `(6031)=ok` architecture across the shared sky base and its three hosts:

1. Run the Phase 1 diagnostic gate first: profile GPU bake-draw wait versus `saveGL` `getParameter` read-back cost on the Overview trace scenario, and record which component dominates before finalizing GL-query trimming versus cadence tuning.
2. Add the cheap CPU-only `hasWork` gate in `sky-base.ts` so zero-work and zero-tile ticks skip `withSkyBake` entirely (zero `saveGL`/`restoreGL`, zero `getParameter`/`isEnabled`/`drawArrays`). Relocate `bindNoise()` into the active bake setup path (`setupUnit`/`bakeStage`) so real bakes still self-heal host texture-unit clobbering. Do not push `withSkyBake` inside `bakeStage`. Keep CPU `updateFades` and `scheduleChanges` outside the GL gate, advance ambient debt exactly once, and include runnable burst work even at zero dt or with ambient morph off (6047).
3. Trim provably-dead GL queries in `sky-gl.ts` and narrow/split the per-bake save set following the `withInitTexture`/`withInitTargets` precedent, preserving the shared contract of the legacy stage renderer, ShaderPack `sky-host-stage`, and gallery `scenery-renderer` with no Three.js dependency. Convert draw-only paths to `DRAW_FRAMEBUFFER` before conditionally saving read bindings; retain full restoration for blits, resource construction and tier replacement, preserving `sky-preview.test.ts:26-40` (6048).
4. Lower rail-compact ambient cloud morph to the wind/phase-driven ~6–8 tiles/s cap with infrequent coalesced strip batches, and pause ambient morph during active user scroll/input/overlays. Update `sky-profile.test.ts:68` to match the confirmed compact cadence, retaining full-profile expectations and checking rotation/fade budgets (6049).
5. Lift the overlay-yield observer into a shared signal that includes Overview (`.d-ov-layer` / `[data-overview]`) and existing modal/drawer selectors, and wire it into both `companion-stage-window.ts` (via `stageLease`/`setOverlayYield`, dropping `fpsMode` to 0, cancelling rAF/timers, and unsubscribing host `WsWeatherFeed`) and gallery scenery (`scenery-renderer.ts`). Resume immediately on close with a single resume frame. Observe root `data-overview` attribute changes, seed the shared signal before mounting, and preserve shell dim/popover/toast-overlap/hidden-ancestor behavior and overlapping-overlay holds until final release (6050).
6. Add the six deterministic regression test groups listed under `(6031)=ok`, including dedicated coverage for `dropDeletedTextureBindings`.

Out of scope: Overview DOM fast-update and DOM-hotspot fixes (sibling ticket `261218-bug-overview-fast-updates-and-dom-hotspots`), VRM/Three.js rendering changes, and any MCP tool, wire protocol, config, or persistent store schema change.

Verification boundary: run `cd agents-plugin-tool && node frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, `python3 scripts/generate-package-assets.py`, targeted untagged Go tests (`./internal/frontendcontract`, `./internal/wsdashboard`), and a live-source visual check plus targeted browser test if needed (never unfiltered `-tags browser`). Report measured before/after GL-query counts, bake-draw wait, cadence, and any pre-existing baseline failures separately.

### Result (60b9aa65) - 2026-12-18

Implemented the shared CPU-only bake-work gate, draw-only GL snapshots, wind/evolution-scaled compact ambient cadence, ambient input pause, and seeded shared overlay yield across stage and gallery. Runnable bursts and CPU fades continue independently of ambient work; paused ambient debt does not accumulate. Draw-only paths preserve caller read-framebuffer state, while initialization, blits and tier replacement retain full snapshots. Only the two already-tracked shipping bundles were refreshed.

Overlay yield cancels stage callbacks, reports `fpsMode===0`, unsubscribes weather, and pauses gallery work. Ordinary pointer, keyboard, wheel, touch and scroll input pauses ambient baking while visible scene drawing continues. Review repair `4075449b` adds real input listeners and absorbs synchronous weather restoration into one immediate resume frame with the latest payload and one scheduler chain. Source checkpoints: `eac3df71`, `96135e9e`, `e1079b6f`, `afde2b75`, `8ae5feb0`, `4075449b`, `60b9aa65`.

Verification:

- Final `node agents-plugin-tool/frontend/build.mjs`: 92 bundles, exit 0, zero warnings. Existing installed dependencies were reused. Package asset generation and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` passed; the repair changed only the tracked stage bundle.
- Final `npm run --prefix agents-plugin-tool/frontend verify`: 7,051 passed / 7,057 total, zero failures, six unrelated opt-in skips, zero warnings. Includes typecheck, TypeScript/VM tests, frontend source contracts and `TestJSTestwaitRatchet`. Logs: `/tmp/sky-repair-build.log`, `/tmp/sky-repair-verify.log`.
- Repair focused suites: stage TypeScript 30 passed; host Node/VM 40 passed; zero failures or warnings. Tests distinguish real legacy/ShaderPack sky bake draws from visible scene draws, cover sustained non-scroll input and fresh-debt resume, and exercise synchronous null/cached weather restoration.
- Targeted untagged Go checks passed across `internal/wstestutil`, `internal/wsdashboard` and `internal/frontendcontract`, including `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, asset source/delivery and parse/read-write contracts. Affected dashboard asset/delivery and `TestPostWriteRead` checks passed again after repair; zero warnings.
- Isolated `TestSceneryPortalBrowser` passed main and worker paths in 77.82s, zero skips or warnings. Its launcher screenshot assertion confirmed painted output. Gallery/browser inputs were unchanged by the later stage-only repair; that passing evidence was retained.
- Settled 10-second / 600-tick compact diagnostic: `getParameter` 8,400 -> 300, `isEnabled` 6,000 -> 300, bake draws 250 -> 30; off and ambient-paused modes made zero queries/capability checks/draws. Supporting step CPU time: 154.8ms -> 6.1ms.
- Cold/burst 88-tick diagnostic: queries 1,232 -> 770, capability checks 880 -> 770, draws 90 -> 77, step CPU 27.3ms -> 12.5ms. Batch GPU timer 114.60ms -> approximately 79-81ms supports material bake cost on this fixture. Synchronous readPixels drain was 5.9ms -> 9.1ms; no drain-time improvement is claimed.

Decisions and limits:

- T0 remains unchanged: frontend assets/tests only; no Go source, MCP, wire, config or persisted-store changes.
- The lead explicitly authorized isolated headless evidence instead of a live-source swap. No daemon/live-source mutation was performed. Diagnostics used Apple M3 Max ANGLE Metal Chromium; they do not reproduce the Owner's Office trace, establish hardware parity, or isolate its original GPU-wait versus IPC-readback attribution. No approved visual reference was linked for side-by-side comparison.
- Full review covers runtime `53a4780855e9ca8b9d82308b93d0d2ff0450b6eb..60b9aa6511eb925225795c9b172b208d84d3d39b`: Round 1 four-lens review through `8ae5feb0`, followed by fresh Round 2 correctness/test/performance finding closure over `8ae5feb0..60b9aa65`. All Critical/Important findings closed. Two unchanged Minor suggestions remain: assert root observer subscription options and add a direct ordinary draw-only caller-state restoration assertion; no runtime defect was established for either.
- All seven reviewer artifacts were read, including clean reports. Required lifecycle escalation lines were forwarded verbatim to the lead; uncapped large review-handler clearance remains a pre-merge lead obligation. The worker retains `impl/develop/crowd-manor-canon` and does not merge or push.
- Read-only reviewers hit `ws.local` state-size and `ws/do` memory-growth caps while processing the escaped gallery worker diff. Bounded call-local decoding and paged/filter reads preserved full semantic coverage; the out-of-scope tool friction was reported to the lead.

Review artifacts (under `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@5efbde3a/review-paths/`): Round 1 `92c4508f-01-findings.md` (correctness), `3b41cc98-01-findings.md` (fit), `4b1756c4-01-findings.md` (test), `0af579b5-01-findings.md` (performance); Round 2 `4caeff30-01-findings.md` (correctness), `62d80182-01-findings.md` (test), `33764b7b-01-findings.md` (performance).
