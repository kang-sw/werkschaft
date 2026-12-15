---
title: "WebGL2 배경 워커 스윕 16 R2 — SCN-03 Reload 중단 복구 및 폴백 피드 리스 정합성 수선"
related:
  261215-bug-sweep16-scenery-worker-fallback-and-quiescence: Sweep 16 R1 repair branch (impl/develop/mulch-wad-remix @ c207af7ac24a) targeted by this R2 follow-up
  261214-refactor-webgl2-scenery-offscreencanvas-worker: originating FE Perf Track 3 refactor
---
# Fix Sweep 16 R2 SCN-03 Interrupted Reload Recovery and Fallback Feed Lease Reconciliation

## Background

Targeted re-review of Immediate Sweep 16 (`6be83e95..e5ed88f9`) R1 repair commits (`e4501e603abf..c207af7ac24a` on unmerged cumulative branch `impl/develop/mulch-wad-remix`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/29235d6a-01-findings.md`) confirmed all prior findings (`SCN-01`, `SCN-02`, `SCN-04`..`SCN-07`, `M01`..`M03`, `M06`..`M08`) resolved, but returned `outcome: fix` for two independently reproduced caller-visible `SCN-03` defects (`SCN-03a`, `SCN-03b`) and two same-subsystem minor items (`M10`, `M11`).

Per the Immediate Sweep repair rule, bounded repairs enforcing already-settled contracts (`(4118)`, applied-pack-only feed lease, and replacement-during-Reload from `261215-bug-sweep16-scenery-worker-fallback-and-quiescence`) are owned autonomously on the cumulative repair branch `impl/develop/mulch-wad-remix` before re-running targeted `review-handler` (`Stamp: return`) and closing Sweep 16.

## Decisions

Inherited settled contracts from `261215-bug-sweep16-scenery-worker-fallback-and-quiescence` and `261214-refactor-webgl2-scenery-offscreencanvas-worker`:

- **`(4118)` (Quarantine hold outlives pack re-delivery and preserves Reload retryability):** Once the worker forwards a `quarantine` event, the hold covers every later pack load on the fallback. It ends only when a commit reports a non-null `stats.pack`, or when the user invokes Reload while the retained source is `null`. While the source is held, the user must remain able to click Reload to retry without an unsolicited compile on fallback.
- **Applied-pack-only feed lease and replacement-during-Reload contract (`261215-bug-sweep16-scenery-worker-fallback-and-quiescence` Phase 1 §3, `dashboard-scenery-manager.js:108-112,119-130`):** The manager holds a feed lease only for an actually applied pack. When a `null` selection replaces the retained source while a fallback Reload is compiling, the older revision's commit still lifts the quarantine hold, and the proxy/manager must reconcile the manager's `appliedPack` identity and feed lease to `null` so zero feed leases remain and re-adding the exact revision loads fresh.
- **`(3837)=a`, `(3987)`, `(3807)=a`, `(3909)=a`:** Preserve DedicatedWorker + main-thread fallback isolation, synchronous `SceneryHostHandle` contract, fast-verification-first frontend checks, and host-neutral verification commands.
- **Compatibility tier:** `T0 transparent`. Only embedded frontend sources (`agents-plugin-tool/frontend/src/scenery/*`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` and/or `dashboard-shader-pack-overlay.js`), tracked rebuilt `gallery-scenery.mjs` (and any affected tracked generated scenery bundles), and unit tests change; no MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest surface changes.
- **Scope boundary:** Covers `SCN-03a`, `SCN-03b`, `M10`, and `M11` on cumulative branch `impl/develop/mulch-wad-remix`.
- **Deferred / Out of Scope:**
  - `M04` (`scenery-portal.browser.cjs:86` shared quiescence helper) and `M05` (`ai-docs/manuals/frontend-authoring.md:47,103` doc reconciliation) remain explicitly deferred as Sweep 16 minor follow-ups.
  - `SUITE-01` (`TestFlatDirectory1000Acquisitions` / `wsconfig` / `TestSSESinkDropsAStalledClient` contention failures during 8-way parallel Home Mac load) has no causal link to scenery changes and is re-verified independently by the post-repair targeted `review-handler` full suite.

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
- **Cumulative repair branch target:** Applies on top of `impl/develop/mulch-wad-remix` (currently at `c207af7ac24a1e5d9f75073d9d0bc47462e82a1d`, synced with `develop`) so all Sweep 16 R1 + R2 repairs land together.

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
- **`M10` (`agents-plugin-tool/frontend/src/scenery/worker-protocol.ts:7`):** Clarify in the protocol doc comment that stats throttling applies to looping stats and static draws publish immediately (matching `scenery-worker-runtime.ts:108-110`).
- **`M11` (`agents-plugin-tool/frontend/src/scenery/scenery-worker-runtime.test.ts:239`):** After resetting frame cost to `0` and sending `clear-quarantine`, assert three actual pack draws complete cleanly without triggering a second quarantine (covering the watchdog's three-slow-frame threshold).

#### Verification
Run from `agents-plugin-tool/` (using configured `ws/exec.locked` profiles for Go tests):
1. `node frontend/build.mjs --install` (verify tracked `internal/wsdashboard/assets/generated/gallery-scenery.mjs` and any other tracked generated bundle are updated and staged cleanly)
2. `npm run --prefix frontend verify` (TypeScript typecheck + Node tests + `TestFrontendSourceContract|TestJSTestwaitRatchet`)
3. `python3 scripts/generate-package-assets.py --check`
4. `node --test internal/wsdashboard/testdata/scenery-manager*.test.cjs`
5. `go test -count=1 -run 'TestGeneratedAsset|TestGallerySceneryAsset|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
6. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
