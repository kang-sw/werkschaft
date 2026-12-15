---
title: "WebGL2 배경 워커 스윕 16 R2 — SCN-03 Reload 중단 복구 및 폴백 피드 리스 정합성 수선"
blocked-by:
  - 261215-bug-sweep16-scenery-worker-fallback-and-quiescence
related:
  261215-bug-sweep16-scenery-worker-fallback-and-quiescence: Sweep 16 R1 repair branch (impl/develop/mulch-wad-remix @ c207af7ac24a) targeted by this R2 follow-up
  261214-refactor-webgl2-scenery-offscreencanvas-worker: originating FE Perf Track 3 refactor
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ec1ce14a8b23d712
sage-review-completeness-reviewed: ec1ce14a8b23d712
completed: 2026-12-15
---
# Fix Sweep 16 R2 SCN-03 Interrupted Reload Recovery and Fallback Feed Lease Reconciliation

## Background

Targeted re-review of Immediate Sweep 16 (`6be83e95..e5ed88f9`) R1 repair commits (`e4501e603abf..c207af7ac24a` on unmerged cumulative branch `impl/develop/mulch-wad-remix`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/29235d6a-01-findings.md`) confirmed all other prior Important findings (`SCN-01`, `SCN-02`, `SCN-04`..`SCN-07`) and all six assigned minors (`M01`..`M03`, `M06`..`M08`) resolved, but returned `Outcome — fix` for one Critical suite failure (`SUITE-01`, `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/29235d6a-01-findings.md#L3,L14-L20`) and two independently reproduced caller-visible `SCN-03` defects (`SCN-03a`, `SCN-03b`), alongside two new same-subsystem minor items (`M10`, `M11`).

Per the Immediate Sweep repair rule, bounded repairs enforcing already-settled contracts (`(4118)`, applied-pack-only feed lease, and replacement-during-Reload from `261215-bug-sweep16-scenery-worker-fallback-and-quiescence`) are owned autonomously on the cumulative repair branch `impl/develop/mulch-wad-remix` before re-running targeted `review-handler` (`Stamp: return`) and closing Sweep 16.

## Decisions

Inherited settled contracts from `261215-bug-sweep16-scenery-worker-fallback-and-quiescence` and `261214-refactor-webgl2-scenery-offscreencanvas-worker`:

- **`(4118)` (Quarantine hold outlives pack re-delivery and preserves Reload retryability):** Once the worker forwards a `quarantine` event, the hold covers every later pack load on the fallback. It ends only when a commit reports a non-null `stats.pack`, or when the user invokes Reload while the retained source is `null`. While the source is held, the user must remain able to click Reload to retry without an unsolicited compile on fallback.
- **Applied-pack-only feed lease and replacement-during-Reload contract (`261215-bug-sweep16-scenery-worker-fallback-and-quiescence` Phase 1 §3, `dashboard-scenery-manager.js:108-112,119-130`):** The manager holds a feed lease only for an actually applied pack. When a `null` selection replaces the retained source while a fallback Reload is compiling, the older revision's commit still lifts the quarantine hold, and the proxy/manager must reconcile the manager's `appliedPack` identity and feed lease to `null` so zero feed leases remain and re-adding the exact revision loads fresh.
- **`(3837)=a`, `(3987)`, `(3807)=a`, `(3909)=a`:** Preserve DedicatedWorker + main-thread fallback isolation, synchronous `SceneryHostHandle` contract, fast-verification-first frontend checks, and host-neutral verification commands.
- **Compatibility tier:** `T0 transparent`. Only embedded frontend sources (`agents-plugin-tool/frontend/src/scenery/*`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` and/or `dashboard-shader-pack-overlay.js`), tracked rebuilt `gallery-scenery.mjs` (and any affected tracked generated scenery bundles), and unit tests change; no MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest surface changes.
- **Scope boundary:** Covers `SCN-03a`, `SCN-03b`, `M10`, and `M11` on cumulative branch `impl/develop/mulch-wad-remix`.
- (4506) announced — Require `261215-bug-sweep16-scenery-worker-fallback-and-quiescence` in `blocked-by`. The R1 Phase 1 Result supplies the quarantine hold and replacement handling being repaired. A soft link alone cannot enforce that prerequisite at dispatch (`ticket-conventions`, Epic Tickets).
- (4507) announced — Base the R2 repair on the pinned R1 code plus this promoted ticket. The assignment and draft commit `bbdc4f9dda` target the cumulative branch. Keep unrelated `develop` merges out of the repair diff per `agents-plugin-wsflow/rsrc/review-section.md` (Immediate sweep and Re-review).
- (4508) announced — Keep `SUITE-01` open as a Critical Sweep 16 blocker. The targeted post-repair review must run the declared full suite on the repaired head. Phase 1 checks cannot clear the sweep (`29235d6a-01-findings.md` lines 3 and 14–20, `agents-plugin-wsflow/rsrc/review-handler/review-handler.md` lines 81–89 and 99).
- **Deferred / Out of Scope:**
  - `M04` (`scenery-portal.browser.cjs:86` shared quiescence helper) and `M05` (`ai-docs/manuals/frontend-authoring.md:47,103` doc reconciliation) remain explicitly deferred as Sweep 16 minor follow-ups.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Tracked generated bundle parity:** After editing `agents-plugin-tool/frontend/src/scenery/*`, rebuild tracked generated bundles via `node frontend/build.mjs --install` (stage/commit updated tracked `internal/wsdashboard/assets/generated/gallery-scenery.mjs` and any other tracked generated bundle if changed) and verify `python3 scripts/generate-package-assets.py --check`.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** Zero new fixed sleeps (`setTimeout` / `waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` rows.
- **Asset size cap:** `dashboard-scenery-manager.js` and `dashboard-shader-pack-overlay.js` stay strictly below 40 KiB.
- **Static contract & debt guard:** Keep `internal/frontendcontract` `DebtCeiling` unchanged; add zero allowlist debt rows.
- **Disjoint scope:** Do not modify Sweep 17 T2 whiteboard virtualization / panel-freeze files (`dashboard-board-*.js`, `dashboard-panel-freeze.js`, `cards-*.js`) or Sweep 18 files.
- **Cumulative repair branch target** — Dispatch on `impl/develop/mulch-wad-remix` with R1 (`c207af7ac24a1e5d9f75073d9d0bc47462e82a1d`) and this promoted ticket present. R1 is complete there. At promotion, `develop` (`bbdc4f9dda47a2`) still lists R1 in `ready/`. Its 11 commits since the merge base `e4501e603abf423279fbe04e705293db30edd314` change only tickets. Its proxy unconditionally replays the last pack (`scenery-worker-proxy.ts:166-180`) and lacks R1's `scenery-worker-fallback.test.ts`. All code references below use the R1 snapshot.

## Prior Decisions

- 261215-bug-sweep16-scenery-worker-fallback-and-quiescence (2026-12-15, Decisions): "(4118) announced — Quarantine hold outlives pack re-delivery (SCN-03): Once the worker forwards a quarantine event, the hold covers every later pack load on the fallback, not only the mountInner() replay." — bearing: constrains
- 261214-refactor-webgl2-scenery-offscreencanvas-worker (2026-12-15, Result): "Visibility lifecycle (3987): ... adds a lease registration for the worker loop: owner scenery-worker, surface scenery:worker, with raf = snapshot.looping ? 1 : 0." — bearing: constrains
- 97b29d124a (2026-12-15, commit): "Eligibility (scenery-mount.ts header): worker only when externalPresentation===true, host is not a canvas, none of registry/glFactory/now/raf/cancelRaf/setTimeout/clearTimeout/yieldTask/isIdle supplied" — bearing: constrains
- ead05b3e3a (2026-12-13, commit): "gal-launch lease: owner 'gal-launch', surface 'scenery:<slotId>'. It is active only when !dead && on && visible() && connected." — bearing: supports
- 091ed9449f (2026-12-06, commit): "an official or user pack quarantined for slow frames or context loss otherwise leaves the user with a silent fallback and no way back except a reload. The GLSL error card stays Dev-only." — bearing: constrains
- 261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3 (2026-12-06, Decisions): "quarantine is in memory per host and clears on the reload banner or page reload. Rejected: persisted quarantine (a driver hiccup must not disable a pack across sessions)." — bearing: constrains
- fa0516daee (2026-12-05, commit): "Cache module and mounted handle promises at document scope; OFF, hide, swap and overlay yield suspend rather than repeat WebGL acquisition and shader initialization." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts, worker-protocol.ts, scenery-worker-proxy.test.ts, scenery-worker-fallback.test.ts, scenery-worker-runtime.test.ts, internal/wsdashboard/assets/dashboard-scenery-manager.js and/or dashboard-shader-pack-overlay.js, generated/gallery-scenery.mjs |
| scope.surface | cross-module | Coordinates scenery-worker-proxy.ts, dashboard-scenery-manager.js, dashboard-shader-pack-overlay.js, and dashboard-shader-pack-feed.js while preserving SceneryHostHandle |
| scope.new_public_symbol | no | Repairs existing proxy, manager, overlay, protocol doc comment, and unit test modules without new exported symbols |
| scope.new_type_contract | unknown | The public SceneryHostHandle stays unchanged. The internal signal for interrupted Reload or deferred removal is unspecified. |
| scope.test_surface | existing | Updates existing scenery-worker-proxy.test.ts, scenery-worker-fallback.test.ts, scenery-worker-runtime.test.ts, and optionally scenery-manager*.test.cjs |
| complexity.reuse_points | confirmed | Reuses SceneryWorkerProxy quarantineHeld/reloadSerial at scenery-worker-proxy.ts#L75,L182-L197,L322-L354, syncPacks/releaseApplied at dashboard-scenery-manager.js#L97-L146, and overlay track/event at dashboard-shader-pack-overlay.js#L148-L184 |
| complexity.side_effect_risk | moderate | Changes worker-error fallback recovery, overlay busy/reload state, and feed lease acquisition/release across asynchronous parallel compilation and replacement |
| risk.correctness | high | Multi-actor async races across worker failure during Reload, fallback compilation during deferred null selection, overlay busy state, and feed lease reconciliation |
| risk.fit | moderate | Must preserve Decision 4118, applied-pack-only feed lease invariant, 40 KiB asset caps, DebtCeiling 286, and tracked gallery-scenery.mjs parity |
| risk.test | moderate | Node integration tests rely on fake workers, recording GL, and counted feeds rather than live Chromium WebGL2; must eliminate pre-failure commit masking in scenery-worker-proxy.test.ts#L395-L416 |
| risk.security_or_contract | low | T0 transparent frontend-only repair preserving SceneryHostHandle, CSP Blob-worker model, and all MCP/store/manifest contracts |

## Phases

### Phase 1: Fix SCN-03a Interrupted Reload Recovery, SCN-03b Deferred Null Lease Reconciliation, and M10/M11

Repair the two Important `SCN-03` defects and two Minor items from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/29235d6a-01-findings.md` on `impl/develop/mulch-wad-remix`.

#### 1. `SCN-03a` — Interrupted worker Reload leaves the recovery button disabled
- **Defect (at `impl/develop/mulch-wad-remix` `c207af7ac24a`):** At `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:337-340`, a worker Reload with a retained source posts `clear-quarantine` and keeps the hold. If the worker fails before responding, the mount and replay guards (`:199-218`) suppress automatic pack loading and redelivery (`:322-327`) returns `null`, with no interruption event emitted to settle the overlay. The real overlay (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shader-pack-overlay.js:64-68,118-122`) sets `busy = true` and disables Reload on click; the manager (`dashboard-scenery-manager.js:103-124,289`) tracks the same entry again on `ready`, which returns early (`overlay:148-183`), leaving `busy === true` and Reload permanently disabled even after yield/resume and pack re-delivery. Existing tests at `scenery-worker-proxy.test.ts:395-415` inject a commit before failure, masking the bug.
- **Required behavior:** Preserve the quarantine hold and retained revision across the worker failure (no unsolicited compile on fallback), and settle the interrupted Reload request on fallback so the overlay clears `busy` and re-enables Reload for user retry, complying with `(4118)`.
- **Regression test:** Exercise the real manager, real overlay button, proxy, and main fallback renderer (with fake worker and recording GL) through quarantine -> click Reload -> worker error before reply -> verify fallback ready with `stats.pack === null`, hold intact, overlay not busy, Reload enabled -> yield/resume and pack re-delivery leave no unsolicited compile -> second Reload click compiles and commits the retained pack. Also remove the artificial pre-failure commit masking in `scenery-worker-proxy.test.ts:395-415` (or add a dedicated unmasked interrupted-Reload case).

#### 2. `SCN-03b` — Removing the pack during fallback Reload restores a stale feed lease and suppresses re-add
- **Defect (at `impl/develop/mulch-wad-remix` `c207af7ac24a`):** At `agents-plugin-tool/frontend/src/scenery/scenery-worker-proxy.ts:189-196,322-327`, the hold defers a `null` selection during parallel fallback compilation. When the older revision commits, the proxy emits `committed` before applying `null`. The manager (`dashboard-scenery-manager.js:108-112`) records `appliedPack` and reacquires its feed lease, while the subsequent deferred `null` unload (`pack-host.ts:49-55,61`, `shader-pack/engine.ts:262-270`) emits no correction event. Held leases remain `1` with `stats.pack === null`, repeated null catalog updates short-circuit, and re-introducing the exact revision skips `feed.load` (`dashboard-scenery-manager.js:119-130`), leaving the rendered pack `null`.
- **Required behavior:** Preserve the commit required to lift quarantine on the inner engine, while reconciling the manager's `appliedPack` identity and feed lease with the explicit deferred `null` selection so zero feed leases remain after completion and repeated null catalog updates, and re-adding the exact revision triggers a fresh `feed.load` and commits a visible pack.
- **Regression test:** Extend `agents-plugin-tool/frontend/src/scenery/scenery-worker-fallback.test.ts:202-221` (and/or `scenery-manager*.test.cjs`) through the real manager, proxy, main renderer, and a counted feed: quarantine -> fallback -> click Reload -> remove selection (`null`) during parallel compilation -> complete compilation -> assert `stats.pack === null` and held feed leases `=== 0` -> send repeated null catalog update -> assert leases remain `0` -> reintroduce the exact same revision -> assert fresh `feed.load` and non-null visible pack commit.

#### 3. Same-subsystem minor follow-ups (`M10`, `M11`)
- **`M10` (`agents-plugin-tool/frontend/src/scenery/worker-protocol.ts:8-10`):** Clarify in the protocol doc comment that stats throttling applies to looping stats and static draws publish immediately (matching `scenery-worker-runtime.ts:108-110`).
- **`M11` (`agents-plugin-tool/frontend/src/scenery/scenery-worker-runtime.test.ts:239`):** After resetting frame cost to `0` and sending `clear-quarantine`, assert three actual pack draws complete cleanly without triggering a second quarantine (covering the watchdog's three-slow-frame threshold).

#### Verification
Run from `agents-plugin-tool/` (using configured `ws/exec.locked` profiles for Go tests):
1. `node frontend/build.mjs --install` (verify tracked `internal/wsdashboard/assets/generated/gallery-scenery.mjs` and any other tracked generated bundle are updated and staged cleanly)
2. `npm run --prefix frontend verify` (TypeScript typecheck + Node tests + `TestFrontendSourceContract|TestJSTestwaitRatchet`)
3. `python3 scripts/generate-package-assets.py --check`
4. `node --test internal/wsdashboard/testdata/scenery-manager*.test.cjs`
5. `go test -count=1 -run 'TestGeneratedAsset|TestGallerySceneryAsset|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
6. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`

#### Sweep handoff

The lead must investigate `SUITE-01` separately from the scenery edits. Both attempts exceeded deadlines in `TestFlatDirectory1000Acquisitions` (218 then 841). The first also reported `wsconfig` lock deadlines and a lost write. The second reported a `TestSSESinkDropsAStalledClient` timeout and a `TestHarnessBinaryVersionStatusDoesNotProbeAndRescanReusesIdentity` failure. Neither MCP shard ran. The findings establish no causal link to scenery.

For (4508), supply the cited findings artifact as `Retry` to the targeted repair-diff `review-handler` with `Stamp: return` and the repaired head pinned. Require passing full-suite evidence at that head before clearance. If the suite still fails, keep the sweep uncleared and report the failure to the lead.

### Result (d32875b23b) - 2026-12-15

- SCN-03a (`d04d31eeb7`). If the worker drops a pending Reload, the proxy repeats the original quarantine reason on the fallback for the retained source. This restores the overlay's retry button without compiling until the user retries. Terminal replies settle pending state. The host interface and event shapes are unchanged.
- SCN-03b (`d04d31eeb7`, `20ea15b9a6`). The older commit still lifts quarantine and clears the overlay before the deferred unload. The manager remembers explicit removal across suspension and pending downloads. A regression at `0aa27739b1` showed that clearing removal when the catalog entry returned produced one lease with null stats. Only delivery of a current source now clears removal.
- Four integration cases (`0aa27739b1`) exercised the real manager, overlay click, proxy and fallback renderer with a fake worker, counted feed and recording GL. They cover failure before a reply, redelivery, repeated removal, suspension, an unresolved download, fresh loading and visible draws of the re-added revision. Kept existing worker reply tests for both snapshot states.
- M10 and M11 (`8778008159`). The protocol comment distinguishes throttled looping snapshots from immediate static draws. After cost reset, each of three frames drew with the retained shader program, with one quarantine total and two commits.
- T0 remains applicable. The new proxy state and manager selection state are local to the mounted page (`scenery-worker-proxy.ts:75–76,225–232`, `dashboard-scenery-manager.js:74,108–141`). Neither version writes new shared data. Reopening starts with fresh state.

Verification at `d32875b23b` from `agents-plugin-tool/`

- `node frontend/build.mjs --install` built 80 bundles. Only tracked `gallery-scenery.mjs` changed. One existing size warning for `remote-chat.mjs`. All other commands had zero warnings.
- `npm run --prefix frontend verify` passed both typechecks, 4,178 Node tests and the frontend source and JS wait contracts. Zero failures. Three unrelated skips covered alert DOM, delayed SSE and Remote Chat palette. The four SCN-03 cases also passed as a focused group.
- `python3 scripts/generate-package-assets.py --check` passed. Manager and overlay measured 31,258 and 8,989 bytes. DebtCeiling stayed at 286 with no allowlist or wait baseline changes.
- `node --test internal/wsdashboard/testdata/scenery-manager*.test.cjs` passed 30/30.
- `go test -count=1 -run 'TestGeneratedAsset|TestGallerySceneryAsset|TestDashboardAssetSourceAssembly' ./internal/wsdashboard` passed all six top-level tests with the frontend build required.
- `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` passed both guards. Go checks used the locked pool.
- Independent read-only correctness and performance reviews of `ff9959d4cc..d32875b23b` were clean (`08d887d4-01-findings.md` and `42bc8a32-01-findings.md`). No unresolved R2 findings.

No live-source swap or browser suite ran. The deterministic Node cases cover the lifecycle defects with recording GL. M04 and M05 remain deferred, including the stale tracked-bundle guidance in frontend-authoring.md. Under (4508), SUITE-01 remains a Critical sweep blocker for the lead's full-suite run and targeted review at the pinned repaired head using `29235d6a-01-findings.md` as Retry. No merge, push or ledger stamp.
