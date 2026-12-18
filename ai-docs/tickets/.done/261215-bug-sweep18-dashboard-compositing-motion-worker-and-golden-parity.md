---
title: "스윕 18: 대시보드 합성·모션 워커 결함 및 보드 JSON 골든 패리티 수선"
related:
  261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker: source Track 1 ticket whose review sweep produced S18-01..S18-11
  261215-bug-sweep16-scenery-worker-fallback-and-quiescence: parallel Sweep 16 Track 3 repair (file-disjoint boundary around shared lib/offscreen-worker.ts)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a6abcabec4a155a3
sage-review-completeness-reviewed: 02aa9d4efa8c073d
completed: 2026-12-15
---

# Repair Dashboard Compositing, Conv-Motion Worker, Mutation Hub, and Board JSON Golden Parity (Sweep 18)

## Background

Review Sweep 18 (`ac86229252ae..1c9bb73a624d`, findings artifact `23e7a8d3-01-findings.md`, with declared-suite run at pinned sweep head `1c9bb73a624dac202fc4fedf1183ca5a08d0f35c` and static ticket-draft inspection on `origin/develop` `a2f8e88395e4`) identified one Critical finding (`S18-01`) and ten Important findings (`S18-02`..`S18-11`) scoped to Frontend Performance Track 1 (`261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker`), all under `agents-plugin-tool/`:

- **Critical (`S18-01`, hotfixed):** `TestBoardJSONGoldenParity` (`internal/wsdashboard/board_json_golden_test.go:370-400`) failed on the initial non-MCP lite shard and its unchanged rerun at `1c9bb73a624d`. The mismatch was still present at draft base `a2f8e88395e4`. Commit `561b4ea0c8` changed `internal/wswhiteboard/assets/page.css` (SHA-256 prefix `b9cd8348b46a` → `8385c6e7a3fe`), changing the embedded frame stylesheet name (`internal/wswhiteboard/render_assets.go:338`). Commit `08df10b786` refreshed all three links in `frontend/src/board-json/testdata/golden-steps.json` from `wb-frame-bec2c2643832.css` to `wb-frame-262d677e9af6.css` and updated the dependent hashes. Verify parity and the full suite at the repair head.
- **Important (`S18-02`..`S18-11`):**
  - `S18-02`: Closing a maximized card can leave the shell `inert` when `data-max` is cleared and the element is detached in the same task batch (`document-mutation-hub.ts:122`, `overlay-maximize.ts:30-43`, `overlay-presentation.ts:165-204`).
  - `S18-03`: Worker startup bypasses main-thread fallback on two transfer/context failures (`worker-main.ts:131-135`, `worker-port.ts:205-207,321-324`, `core.ts:1292-1294`, `dashboard-conv-motion.js:648-652`).
  - `S18-04`: Pre-join queued mutations in `document-mutation-hub.ts:185,257-258` leak to late subscribers (`frontend/src/wref-hover.ts:46,172`).
  - `S18-05`: Cross-renderer offscreen worker helper was duplicated during landing (`lib/offscreen-worker.ts:31-81` vs `lib/offscreen-canvas-worker.ts:1-151`).
  - `S18-06`: `dashboard-conv-motion.js` geometry jobs (`"geometry"`, `"geometry-post"`) survive suspension and teardown (`:209-225,227-261,511-539,925-960`).
  - `S18-07`: Worker-side asynchronous retirement removes the DOM-side burst limit (`12` rows, `6` flocks) in `dashboard-conv-motion.js:380,407-409,493-503,541-565` and introduces quadratic repeated-key scans.
  - `S18-08`: Existing Chromium paint and pulse checks (`conv-extra-motion.browser.cjs:20-32,101,177`, `compact-thinking-spinner.browser.cjs:36-50`) call `getContext('2d')` on transferred canvases and read hardcoded `0` impacts (`worker-port.ts:298`).
  - `S18-09`: `conv-extra-motion.test.cjs:465-507,1174` lacks a real `wsActivityLease` harness check (and contains duplicate `convMotionSync: sandbox.convMotionSync` at `:475` and `:498`).
  - `S18-10`: `indicator-compositing.browser.cjs:173-189` can pass without running animation evidence (`playState === 'running'`, non-empty `r.trace`, and a main-thread restyle control).
  - `S18-11`: `4919cd201b45` (merged in `02d574c871fb`) updated `internal/wsdashboard/testdata/clock-chip-containment.test.cjs` for the rail and inline timer split under `(4458)=a`. The Node checks still need real Chromium measurements of rendered widths and traces of layout during ticks.

## Context

- **Reversed landing-order correction (`S18-05`):** Track 3 (`261214-refactor-webgl2-scenery-offscreencanvas-worker`) landed `agents-plugin-tool/frontend/src/lib/offscreen-worker.ts` first at `83de9aa521fb` (used by `scenery/scenery-worker-proxy.ts:17-18,341-342` and `scenery/scenery-mount.ts:21`). Track 1 (`261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker`) landed later at `1c9bb73a624d` with a duplicate `agents-plugin-tool/frontend/src/lib/offscreen-canvas-worker.ts` (+ `offscreen-canvas-worker.test.ts` + `offscreen-canvas-worker-testing.ts`) consumed by `conv-motion/worker-port.ts:30-33`, with divergent cleanup missing `try/finally` around `URL.revokeObjectURL`. Because `ai-docs/tickets/.done/261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker.md` is immutable in `.done/`, this ticket records the reversed landing order here and requires this ticket's `### Result` to document the consolidation cleanly without modifying `.done/`.
- **Landing-order independence with Sweep 16 Track 3 (`261215-bug-sweep16-scenery-worker-fallback-and-quiescence`):** Both tracks share `frontend/src/lib/offscreen-worker.ts`. To keep the two tickets completely file-disjoint, preserve existing exports `startBlobWorker(win, source, name)`, `supportsOffscreenTransfer(win)`, and `transferCanvas(canvas)` in `frontend/src/lib/offscreen-worker.ts` 100% backward-compatible and **do not** modify `frontend/src/scenery/scenery-worker-proxy.ts`, `frontend/src/scenery/scenery-mount.ts`, or `internal/wsdashboard/assets/generated/gallery-scenery.mjs`. Tests for both consumers (`scenery-worker-proxy.test.ts`, `offscreen-worker.test.ts`, `conv-motion/worker-port.test.ts`) still run during verification.
- **Explicitly out of scope (deferred minors and rerun-only failures):**
  - Moving `streamReconnectDelay` (`internal/wsdashboard/assets/dashboard-stream.js:801`) into TypeScript with no-Node fallback parity (`dashboard-stream.js` is 66.5 KB; structural/packaging scope deferred).
  - `frontend/src/conv-motion/core.test.ts:147` launch-ring finite coordinate / radius clearance minor polish.
  - Editing `frontend/src/scenery/scenery-worker-proxy.ts`, `frontend/src/scenery/scenery-mount.ts`, or `internal/wsdashboard/assets/generated/gallery-scenery.mjs` (owned by parallel Sweep 16 Track 3).
  - Editing `ai-docs/tickets/.done/261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker.md`.
  - Three additional failures that appeared only on the single unchanged non-MCP lite rerun (second non-MCP run) at pinned sweep head `1c9bb73a624dac202fc4fedf1183ca5a08d0f35c` in `23e7a8d3-01-findings.md` (`TestRunCacheGCScratchCleanIndexZeroScanFileOps/ram_indexed_only` — two reads, expected zero; `TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles/claude` — deadline exceeded; `TestLaunchResolvesABareCommandOnTheEnvironPATH`), after which the runner stopped without running either MCP lite half; `23e7a8d3-01-findings.md` made no claim of candidate causation for the suite failures, and these are out of scope for code edits (though the full suite must pass at the repair head).

## Decisions

This repair carries forward the contracts from `261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker` and the repository manuals.

- **`(3981)` (Compositor conversion and running evidence):** Every converted infinite stepped indicator must run as a compositor `transform`/`opacity` animation on a compositable HTML element or pseudo-element with `steps()`/`step-end` timing intact, and browser verification must prove live running animations and layout/restyle quiescence alongside a positive main-thread control.
- **`(3982)` (Shared document `MutationObserver` hub):** One version-tagged shared hub (`window.__wsDocMutationHub`) serves all whole-document subscribers, routing each mutation record only to subscribers active when it occurred whose root and filter match.
- **`(3983)` (Single-source conv-motion core, fallback recovery, and activity lease):** Worker creation/transfer/context failures recover cleanly onto a fresh replacement canvas and local main-thread port, `wsActivityLease` tracks owner `conv-motion` `raf: 0|1` accurately across start, idle, suspend, resume, and teardown, and DOM adapter geometry/burst bounds remain capped without per-frame steady-state DOM reads.
- **`(3984)` as amended by `(4458)=a` (Clock containment):** Preserve `4919cd201b45` / `02d574c871fb`. The rail `time.t[data-f="since"]` (`dashboard.css:17`) keeps `display: inline-block`, `font-variant-numeric: tabular-nums`, `inline-size: 8ch` subject to (4340), `block-size: 1.4em`, `overflow: clip`, `contain: size layout style`, and the full duration in `title`. The inline conversation timer `.activity .act-t` (`dashboard-conversation.css:214`) flows at its natural width with `font-variant-numeric: tabular-nums` and `white-space: nowrap`. Keep it free of fixed width, `inline-size`, `block-size`, `overflow: clip`, and size containment. Its `.activity` container retains `contain: layout paint` (`:211`).
- **(4509)=a (S18-11, owner confirmed 2026-12-15).** Keep the inline CSS from (4458)=a intact. Require rail layout locality and no bounded clipping. For inline ticks require stable single-line geometry and report actual layout work. In the worker’s 650px Chromium probe, `.activity` stayed 606×22 despite `#document` invalidation and nonpartial Layout (13/27 dirty objects). Forced wrapping grew `.conv` from 56 to 286px. Rejected: Option B, changing CSS to force inline layout locality at the expense of natural sizing and narrow-card wrapping.
- **`(3998)` (Single shared `OffscreenCanvas` worker helper):** Adopt `frontend/src/lib/offscreen-worker.ts` as the sole shared primitive (preserving `try { worker.terminate(); } finally { revokeObjectURL(...); }`), extend it additively for `conv-motion` (`replaceWithFreshCanvas`, with generation and replay inside `conv-motion/worker-port.ts` and the shared double in a test-only sibling), and delete `offscreen-canvas-worker.ts`, `offscreen-canvas-worker.test.ts`, and `offscreen-canvas-worker-testing.ts`.
- **(4340) announced — Rail width.** Under (3984) as amended by (4458)=a, widen only `time.t[data-f="since"]` in `dashboard.css` if Chromium shows clipping for a bounded sample. Keep `.act-t` at natural width to avoid a trailing gap after short durations.
- **(4341) technical — Owner removal.** Reconcile removed owners in the maximize adapter while a handle is live. Rejected: relaxing the hub's containment filter, since a detached node cannot identify its former root at delivery.
- **(4342) technical — Shared worker double.** Put the reusable double in a test-only sibling of the shared helper. Rejected: exporting test scaffolding from the runtime module imported by both renderers.
- **(4343) technical — Impact reporting.** Report active impact counts on change, including retirement to zero. Rejected: per-frame messages, which would restore steady main-thread work under (3983).
- **(4344) technical — Scenery verification.** Check both the worktree and the branch diff from the merge base with `develop`. Rejected: a HEAD-only check, which misses committed changes.
- **(4345) announced — Recurring suite failures.** The Sweep 18 report (`23e7a8d3-01-findings.md`, S18-01) requires the complete suite to pass. Report recurring out-of-scope failures to the lead and leave the gate unresolved.
- **(4346) technical — Nested owners.** Check both the removed element and its descendants for owners. Rejected: testing only the removed element, since `removedNodes` can contain a wrapper whose child is the maximized card.
- **Compatibility tier: `T0 transparent`.** Zero MCP tool or argument changes, zero `/mcp` hello changes, zero shared store schema or tracker event changes, and zero config/resource manifest changes; changes are confined to embedded frontend runtime, golden testdata, and test suites.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Unified test wait criteria & Playwright harness (`testing.md`, `frontend-authoring.md` §7, `d6af11105d4a`):** Zero new fixed sleeps (`setTimeout` / `page.waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` or `testwait` baseline rows; replace any edited fixed sleeps with condition-based waits. Use `wstestutil.RequirePlaywright(t)` and `ensurePlaywrightBrowsersPath(t)` for new or updated Chromium tests. `TestConvExtraMotionBrowser` currently calls only the former. Add the latter before fixture setup, following `indicator_compositing_browser_test.go:18-19`.
- **Frontend runtime lifecycle & scheduler invariants (`frontend-authoring.md` §§3–7):** Cancel scheduled phase jobs (`wsReadPhase` / `wsWritePhase`) on suspension and teardown, avoid quadratic per-key DOM scans, bound retained entries/flocks synchronously, and preserve `allowlist.tsv` / `DebtCeiling` invariants in `internal/frontendcontract`.
- **File-size caps (`git_merge_size.go`: `40,960 B` soft / `81,920 B` hard):**
  - Already `> 40,960 B` — must remain strictly `< 81,920 B`:
    - `internal/wsdashboard/assets/dashboard-conv-motion.js` (`67,044 B`)
    - `internal/wsdashboard/testdata/conv-extra-motion.test.cjs` (`63,248 B` — keep well below `81,920 B`, or place new `S18-06`/`S18-07`/`S18-09` regression tests in a dedicated sibling `.test.cjs` registered in `frontend_node_suites_test.go`)
    - `frontend/src/conv-motion/core.ts` (`61,038 B`)
    - `internal/wsdashboard/assets/dashboard.css` (`59,588 B`)
  - Under `40,960 B` — must remain strictly `< 40,960 B`:
    - `internal/wsdashboard/assets/dashboard-conversation.css` (`37,145 B`)
    - `internal/wsdashboard/testdata/indicator-compositing.browser.cjs` (`20,379 B`)
    - `frontend/src/lib/document-mutation-hub.test.ts` (`15,599 B`)
    - `frontend/src/conv-motion/worker-port.test.ts` (`15,241 B`)
    - `frontend/src/conv-motion/worker-port.ts` (`14,171 B`)
    - `internal/wsdashboard/testdata/conv-extra-motion.browser.cjs` (`11,406 B`)
    - `frontend/src/lib/document-mutation-hub.ts` (`10,197 B`)
    - `frontend/src/conv-motion/worker-main.ts` (`8,466 B`)
    - `frontend/src/conv-motion/worker-main.test.ts` (`7,064 B`)
    - `internal/wsdashboard/testdata/clock-chip-containment.test.cjs` (`6,802 B`)
    - `frontend/src/lib/offscreen-worker.test.ts` (`5,480 B`)
    - `frontend/src/lib/overlay-mutations.test.ts` (`5,129 B`)
    - `internal/wsdashboard/testdata/compact-thinking-spinner.browser.cjs` (`4,133 B`)
    - `frontend/src/lib/offscreen-worker.ts` (`3,447 B`)
    - `frontend/src/lib/overlay-maximize.ts` (`2,337 B`)
- **`.done/` immutability:** Never edit `ai-docs/tickets/.done/261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker.md`.
- **Host-neutral execution (`(3909)=a`):** Never hardcode machine-specific hostnames in tickets, tests, or scripts; run Go tests on a configured remote `exec.lock_profiles` host or local build/test host via `ws/exec.locked`.
- **Fast-verification-first (`(3807)=a`):** Run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, targeted Node suites, targeted Go tests, and targeted `-tags browser -run` Chromium tests rather than unfiltered `go test -tags browser` sweeps.

## Prior Decisions

- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions): (3981): Retarget every infinite stepped indicator in scope onto a compositable HTML element or pseudo-element animating transform/opacity with steps()/step-end timing preserved. — bearing: constrains
- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions): (3982): Consolidate whole-document MutationObserver consumers behind one version-tagged shared hub (window.__wsDocMutationHub) where late subscribers scan once instead of receiving pre-join history. — bearing: constrains
- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions): (3983): Single-source DOM-free conv-motion core + Blob worker + main-thread fallback on fresh canvas, steady-state loop free of per-frame DOM reads, and worker loop registered with wsActivityLease. — bearing: constrains
- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions) — (3984) still governs the fixed, fully contained rail timer and its full-value `title`. — bearing: constrains
- `4919cd201b45` merged in `02d574c871fb` (2026-12-15) — (4458)=a supersedes the inline sizing part of (3984). Preserve natural-width `.activity .act-t` and layout/paint containment on `.activity`. — bearing: constrains
- 261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker (2026-12-15, Decisions): (3998): One shared OffscreenCanvas worker helper in frontend/src/lib/ owns Blob URL creation, transferControlToOffscreen(), fresh-canvas fallback, terminate() + Blob URL revoke, and Node test double. — bearing: constrains
- d6af11105d4a (2026-12-15, commit): "unify browser Playwright resolution helper and fail-loud guard" — bearing: constrains
- (3807)=a (2026-12-13, clone note): Fast-verification-first for frontend changes; targeted -tags browser -run <specific> only instead of unfiltered broad -tags browser sweeps. — bearing: constrains
- (3909)=a (2026-12-14, repo policy): Keep all tracked docs, tickets, and verification recipes host-neutral without naming specific machines. — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/lib/{offscreen-worker.ts,document-mutation-hub.ts,overlay-maximize.ts}, frontend/src/conv-motion/{worker-main.ts,worker-port.ts}, internal/wsdashboard/assets/dashboard-conv-motion.js, test suites, and conditional changes to dashboard.css (bounded rail clipping) or frontend/src/board-json/testdata/golden-steps.json (changed frame CSS digest) |
| scope.surface | cross-module | Coordinates shared lib/offscreen-worker.ts and lib/document-mutation-hub.ts across conv-motion, overlay-maximize, dashboard-conv-motion.js, and board-json golden parity while keeping scenery-worker-proxy.ts and scenery-mount.ts untouched |
| scope.new_public_symbol | yes | Adds replaceWithFreshCanvas to frontend/src/lib/offscreen-worker.ts and reusable test exports to lib/offscreen-worker-testing.ts while preserving startBlobWorker, supportsOffscreenTransfer, transferCanvas, and deletes offscreen-canvas-worker*.ts |
| scope.new_type_contract | yes | Phase 3 adds change-only impact count reporting to the internal worker-to-port contract (frontend/src/conv-motion/protocol.ts, ConvMotionOutbound) for inspect() |
| scope.test_surface | new-files | Updates existing TS/Node/Chromium tests (offscreen-worker.test.ts, worker-port.test.ts, worker-main.test.ts, document-mutation-hub.test.ts, overlay-mutations.test.ts, conv-extra-motion.*, compact-thinking-spinner.browser.cjs, indicator-compositing.browser.cjs) and adds S18-11 browser test plus optional sibling .test.cjs |
| complexity.reuse_points | confirmed | Reuses lib/offscreen-worker.ts (startBlobWorker, supportsOffscreenTransfer, transferCanvas), lib/document-mutation-hub.ts, win.wsReadPhase/wsWritePhase, wsActivityLease, and wstestutil.RequirePlaywright(t) |
| complexity.side_effect_risk | moderate | Modifies canvas fallback replacement, MutationObserver hub dispatch, wsReadPhase/wsWritePhase job cancellation, synchronous DOM burst eviction, and deletes offscreen-canvas-worker*.ts |
| risk.correctness | high | Multi-state races across same-task card detach + data-max clear, worker transfer DataCloneError / null 2D context fallback, phase-job cancellation across suspend/teardown, and late worker reply handling |
| risk.fit | moderate | Must keep offscreen-worker.ts exports backward-compatible for Sweep 16 Track 3, leave scenery-worker-proxy.ts/scenery-mount.ts/gallery-scenery.mjs untouched, stay within git_merge_size.go caps, and preserve DebtCeiling/testwait invariants |
| risk.test | high | Replaces invalid transferred-canvas getContext('2d') probes with worker-safe pixel/telemetry checks, verifies rail layout locality and inline geometry in Chromium for S18-11, and verifies board JSON golden parity after the hotfix |
| risk.security_or_contract | moderate | T0 frontend/testdata-only scope preserving CSP Blob-worker model, SceneryHostHandle/offscreen-worker signatures, and all MCP/store/manifest contracts while changing cross-module internal worker-port and hub lifecycle behavior |

## Phases

### Phase 1: Shared Offscreen Worker Unification & Observer/Fallback Fixes (S18-02, S18-03, S18-04, S18-05)

1. **`S18-05` — Unify shared `OffscreenCanvas` worker helper on `frontend/src/lib/offscreen-worker.ts`:**
   - Adopt `frontend/src/lib/offscreen-worker.ts` as the sole shared primitive under `(3998)`, keeping `try { worker.terminate(); } finally { revokeObjectURL(...); }` cleanup.
   - Add `replaceWithFreshCanvas` to `offscreen-worker.ts`. Move the reusable worker double into `frontend/src/lib/offscreen-worker-testing.ts` for tests only. Keep generation tagging and state replay inside `frontend/src/conv-motion/worker-port.ts`.
   - Preserve 100% backward compatibility for existing exports `startBlobWorker(win, source, name)`, `supportsOffscreenTransfer(win)`, and `transferCanvas(canvas)`, leaving `frontend/src/scenery/scenery-worker-proxy.ts`, `frontend/src/scenery/scenery-mount.ts`, and `internal/wsdashboard/assets/generated/gallery-scenery.mjs` untouched so this ticket remains file-disjoint with Sweep 16 Track 3.
   - Migrate `frontend/src/conv-motion/worker-port.ts` and its tests to `lib/offscreen-worker.ts`, and delete `frontend/src/lib/offscreen-canvas-worker.ts`, `frontend/src/lib/offscreen-canvas-worker.test.ts`, and `frontend/src/lib/offscreen-canvas-worker-testing.ts`.
   - Verify tests for both consumers (`scenery-worker-proxy.test.ts`, `offscreen-worker.test.ts`, `conv-motion/worker-port.test.ts`).
2. **`S18-03` — Recover worker startup fallback on `getContext("2d") === null` and transfer `post` throw:**
   - In `frontend/src/conv-motion/worker-main.ts:131-135` (`contextFor`), fail and report startup failure when `canvas.getContext("2d")` returns `null` rather than silently succeeding with `loop.active = true` (which leaves `data-motion-active="1"` set and `.spin` hidden in `dashboard-conv-motion.js:648-652`).
   - In `frontend/src/conv-motion/worker-port.ts:205-207,321-324`, guard `session.handle.post(..., [offscreen])` after `transferCanvas(canvas)` / `transferredCanvases.add(canvas)` so any transfer/post exception (such as `DataCloneError`) routes through worker disposal, Blob URL revocation, fresh-canvas replacement, and local-port fallback recovery.
   - Add independent unit tests in `frontend/src/conv-motion/worker-main.test.ts` and `frontend/src/conv-motion/worker-port.test.ts` covering both failure paths and confirming a working replacement 2D context renders via fallback.
3. **`S18-02` — Reconcile detached maximized card close in `document-mutation-hub` / `overlay-maximize`:**
   - Keep `matchesSubscription` root filtering intact in `frontend/src/lib/document-mutation-hub.ts:122`. While a handle is live, check removed elements for `el.matches(owners)` or `el.querySelector(owners)` in the `childList` callback in `frontend/src/lib/overlay-maximize.ts:30-43` (`overlay-presentation.ts:165-204`; callers `terminal.js:296-298,321-323`, `cards-unit.js:647-658`, `cards-sheet.js:115,127,294`) so when a maximized card has `data-max` removed and is detached in the same task batch, the tracked owner removal triggers `sync()` and `handle.close()` to restore sibling interaction.
   - Add regression unit coverage in `frontend/src/lib/document-mutation-hub.test.ts` and `frontend/src/lib/overlay-mutations.test.ts` asserting `handle.close()` runs and sibling `inert` clears after same-task `removeAttribute("data-max")` + detach. Cover removal of the card itself and removal of its containing wrapper.
4. **`S18-04` — Prevent pre-join queued mutations from reaching late hub subscribers:**
   - In `frontend/src/lib/document-mutation-hub.ts:185,257-258`, preserve the pre-join audience for pending mutation records when `subscribe()` adds a listener and re-observes (for example, draining `observer.takeRecords()` for the prior active set before inserting the new subscriber, matching `reobserveAll` semantics under `(3982)`), so operations such as `frontend/src/wref-hover.ts:46` (`doc.body.append(pop)`) before `:172` subscribe do not leak pre-join mutations to the newly joined subscriber.
   - Add unit coverage in `frontend/src/lib/document-mutation-hub.test.ts` verifying pre-join queued mutations never reach a late subscriber while post-join mutations reach both existing and new subscribers exactly once.
5. **Phase 1 boundary:** `npm run --prefix frontend verify` (including `scenery-worker-proxy.test.ts`, `offscreen-worker.test.ts`, `conv-motion/worker-port.test.ts`, `worker-main.test.ts`, `document-mutation-hub.test.ts`, and `overlay-mutations.test.ts`) passes before Phase 2 starts.

### Result (040f9e3ef1) - 2026-12-15

- S18-03/05 — Scenery landed first at `83de9aa521fb`, then motion introduced a second helper at `1c9bb73a624d`. Commits `3b83b5d0e1` and `6488845906` consolidate on `lib/offscreen-worker.ts` with one test-only double. The existing scenery exports are unchanged. Motion keeps generation and replay in its port, rejects a missing 2D context before publishing a mount, and recovers a failed transfer post through termination, URL revocation and local drawing. Only transferred canvases are replaced.
- S18-02/04 — `c5a2d012ee` snapshots the pre-join audience once and observes the new subscriber before dispatch so callback-generated mutations reach it. Root filtering stays intact. Direct and nested removed owners now release a live maximize handle even after losing `data-max`.
- `040f9e3ef1` added seven regressions. All passed individually. The five focused test files passed 39/39. `node frontend/build.mjs --install` built 80 bundles with one existing size warning for remote chat. Both protected scenery diffs were clean. A Chromium fault-injection check on the built bridge verified visible local pixels, one replacement, one termination and one revocation for both startup failures.
- `npm run --prefix frontend verify` passed both TypeScript projects, 4,145 tests and the Go contracts, including both renderer consumers and board JSON replay. The three optional Playwright skips passed in a separate run with Chromium enabled (17/17 tests, zero skips). Zero test warnings.
- Independent performance and lite reviews found no Critical or Important issues. Minor gaps remain for direct detached-canvas helper coverage and delivery of a drained batch if a caller supplies an invalid observer root that throws during registration.

### Phase 2: Motion Adapter Teardown, Synchronous Burst Caps & Lease Tests (S18-06, S18-07, S18-09)

Builds on Phase 1's unified `offscreen-worker.ts` bridge and fallback fixes.

1. **`S18-06` — Cancel geometry phase jobs on suspension and teardown:**
   - In `internal/wsdashboard/assets/dashboard-conv-motion.js:209-225,227-261,511-539,925-960`, retain phase job tickets returned by `win.wsReadPhase` / `win.wsWritePhase` (`owner: LEASE_OWNER`, keys `"geometry"`, `"geometry-post"`) and cancel both pending jobs on suspension (`onSuspend` / `applyLoop(false)` when inactive/hidden) and teardown (`destroy()`).
   - Discard any queued snapshot, reset `geomRead`/`geomQueued`/`geomDirty` cleanly, and remeasure cleanly upon reactivation.
   - Add regression tests exercising delayed phase execution across both suspension and teardown boundaries.
2. **`S18-07` — Restore synchronous DOM-side burst eviction and remove quadratic key scan:**
   - In `internal/wsdashboard/assets/dashboard-conv-motion.js:380,407-409,493-503,541-565` (with `dashboard-conversation.js:1131,1158` and `core.ts:992-995,1090-1094` context), restore synchronous oldest-first eviction at `12` rows (`entries`) and `6` flocks (`spawns`), including flash and WAAPI `reveal` cleanup.
   - Eliminate quadratic `entries.forEach` scans per repeated key, and make late worker `entryRetired` / `spawnFxDone` replies for already-evicted IDs harmless no-ops.
   - Add a regression test holding worker replies across a `>12`-row / `>6`-flock batch and asserting bounded DOM reads and bounded geometry payloads.
3. **`S18-09` — Test real `wsActivityLease` accounting and remove duplicate fixture property:**
   - In `internal/wsdashboard/testdata/conv-extra-motion.test.cjs:465-507,1174` (or a dedicated sibling `.test.cjs` registered in `frontend_node_suites_test.go` so `conv-extra-motion.test.cjs` stays well under the `81,920 B` hard cap), load the actual `wsActivityLease` implementation in the test harness and assert owner `conv-motion` reaches `raf: 1`, sends `visibility: false` on suspension, returns to `0` on idle, resumes, and unregisters on teardown.
   - Remove the duplicate `convMotionSync: sandbox.convMotionSync` property at `internal/wsdashboard/testdata/conv-extra-motion.test.cjs:475` (already present at `:498`).
4. **Rebuild generated frontend bundles & Phase 2 verification:**
   - Run `node frontend/build.mjs --install` so embedded/generated assets match Phase 1–2 edits.
   - Run `npm run --prefix frontend verify`, `node --test internal/wsdashboard/testdata/conv-extra-motion.test.cjs` (and any new sibling `.test.cjs`), and `go test -tags browser -count=1 -run '^TestConvExtraMotionEmbeddedAndUnitHarness$' ./internal/wsdashboard`.

### Result (1be28a09dd) - 2026-12-15

- `821bc2ec12` cancels pending geometry reads, writes and snapshots on suspension, idle and teardown. Only the current job may post geometry, and resume measures again. The adapter evicts the oldest entries above 12 rows or 6 flocks immediately, clears their effects, and ignores late replies. Active keys use a map and pruning checks at most four seen identities per arrival to avoid rescanning the list.
- `1be28a09dd` loads the real activity lease, supplies the browser canvas capability in the fixture and removes the duplicate property. Eight isolated regressions passed and all eight failed as expected against the prior adapter. They cover lease transitions, cancellation, stale writes, key handoff and delayed replies across 640 rows and 10 flocks.
- `node frontend/build.mjs --install` built 80 bundles with one existing remote-chat size warning. Both protected scenery diffs were clean. `npm run --prefix frontend verify` passed both TypeScript projects, 4,148/4,148 tests and both Go contracts. The motion Node suite passed 43/43, the combined motion and sumi suites passed 58/58, and `TestConvExtraMotionEmbeddedAndUnitHarness` passed with the browser tag. Zero test skips or warnings.
- Independent lite and performance reviews returned no findings. The adapter and test file remain below 81,920 bytes.

### Phase 3: Real-Chromium Browser Acceptance & Board JSON Golden Parity (S18-08, S18-10, S18-11, S18-01)

Builds on Phase 1–2 worker/adapter fixes and rebuilt bundles.

1. **`S18-08` — Worker-safe Chromium paint, alignment, and pulse/retirement checks:**
   - Expose genuine active impact count / pulse retirement telemetry from `frontend/src/conv-motion/worker-main.ts` -> `frontend/src/conv-motion/worker-port.ts` `inspect()` in place of the hardcoded `0` (`worker-port.ts:298`). Use the generation-tagged outbound contract in `protocol.ts` and post only count changes, including the transition to zero.
   - Update `internal/wsdashboard/testdata/conv-extra-motion.browser.cjs:20-32,101,177` (`conv_extra_motion_browser_test.go:45`) and `internal/wsdashboard/testdata/compact-thinking-spinner.browser.cjs:36-50` (`compact_thinking_spinner_browser_test.go:33`) to assert active worker mode, sample rendered canvas pixels via a worker-safe independent surface (such as `drawImage(canvas, ...)` onto a fresh scratch 2D canvas or Playwright element screenshot PNG inspection — never calling `getContext('2d')` on a transferred canvas), and verify dark/light paint, compact alignment, and an observed pulse followed by retirement in real Chromium.
   - Comply with `frontend-authoring.md` §7 and `testing.md`: zero new `waitForTimeout` calls, and replace any edited fixed sleeps with condition-based waits.
2. **`S18-10` — Require running animation and main-thread restyle control in compositor probe:**
   - Update `internal/wsdashboard/testdata/indicator-compositing.browser.cjs:173-189` (`indicator_compositing_browser_test.go:14-21`) to require `playState === 'running'` matched to non-empty trace evidence (`r.trace.length > 0`) for every converted target under `(3981)`, plus a positive main-thread animated control confirming the trace detects layout/restyle activity.
3. **`S18-11` — Verify rail layout locality and inline timer geometry in Chromium under (4509)=a:**
   - Preserve the fast Node checks in `internal/wsdashboard/testdata/clock-chip-containment.test.cjs` (`TestFrontendClockChipContainmentContracts`), including natural inline sizing, `.activity` containment, bounded rail samples, and the full `title` for unbounded `since` durations.
   - Add a `//go:build browser` Go test in `internal/wsdashboard/` using `wstestutil.RequirePlaywright(t)` and `ensurePlaywrightBrowsersPath(t)`, with a matching `.browser.cjs` fixture. Render both timers with shipped CSS and representative markup. Tick through the Node test's bounded samples including `999h 59m` across all shipped locales. Isolate the two timers. Measure rendered text and capture Chromium layout traces for each case with real text changes.
   - **Rail** — Require zero clipping of every bounded sample inside `time.t[data-f="since"]`. Require trace evidence of layout confined to the chip (root `TIME.t`), with zero ancestor layout on every tick. If any sample clips, increase only this selector's `inline-size` in `ch` in `dashboard.css` and repeat the full sample and trace checks.
   - **Conversation** — Use `.act-copy` with `.act-t`, one space and `.act-turn` as in `dashboard.tmpl` (`r-convlive`). Assert natural timer width against rendered text, only the authored space before the label, and `contain: layout paint` on auto-height `.activity`. Verify the row stays on one line and compare bounding rectangles before and after each tick. Require unchanged position and size for `.activity` and its ancestors including `.conv`. Allow movement within the row.
   - **Wrapping control** — Force the copy to wrap in a narrow card and require the same measurements to detect increased `.activity` and `.conv` heights.
   - **Inline traces** — Report invalidations, layout roots, `partialLayout` and dirty counts for both cases, including document-wide work. Do not require `partialLayout: true` or infer layout locality from stable geometry.
4. **`S18-01` — Verify board JSON golden parity and run full verification:**
   - Rebuild bundles with `node frontend/build.mjs --install`. Keep the fixture from `08df10b786` unless Phase 1–3 edits change the embedded frame CSS digest. Follow Verification item 3 for Go parity and TypeScript replay, then complete all remaining verification including full-suite parity at the repair head.
   - Document all Phase 1–3 changes and the `S18-05` reversed landing-order correction (`83de9aa521fb` before `1c9bb73a624d`) cleanly in `### Result`.

### Result (46643abea1) - 2026-12-15

- **S18-05 landing order.** Scenery introduced the shared helper at `83de9aa521fb` before motion added its duplicate at `1c9bb73a624d`. Phase 1 consolidated both consumers, repaired startup fallback and fixed mutation delivery and owner removal. Phase 2 bounded DOM effects and tied geometry cancellation to the activity lease. Both protected scenery diffs stayed empty at the repair head.
- **S18-08 worker and browser.** The worker reports impact count changes including retirement to zero. Inspection accepts only the current generation. Four new isolated tests passed, with 23/23 across the worker files. Chromium measured 255 painted pixels in dark mode and 146 in light mode. All 964 compact pixels were near the spinner. Dark success, dark failure and light success each went 0 → 1 → 0. The harness preserves the exact `WS_MOTION_SHOT_DIR` key and removed 16 obsolete wait exceptions. After a timeout on the mockup canvas width check, `46643abea1` switched readiness to visible settings, loaded fonts and actual paint. Two isolated runs and the integrated run passed.
- **Visual check.** Compared `dark-settings-and-sway.png` vs `mockup-reference.png` from `261125/whiteboard-chat-view/mockup.html` side by side. The dark Extra Motion controls and selected On state match. The current English shell popover overlaps the live row, while the Korean mockup places them side by side. The separate hover capture showed the ring and mute control unobstructed. A live-source run on an isolated test daemon serving this worktree verified paint, hover, hold-to-mute, settings sync, re-enable and the reduced-motion static dot. The shared daemon was untouched.
- **S18-10 compositor.** All 50 converted indicators had running animations, matching compositor traces and zero steady restyles or layouts. The idle control stayed quiet. The main-thread width animation triggered 43 restyles and 12 layouts. Ten known main-thread cases retained their exemptions.
- **S18-11 rail.** All seven samples across 11 locales fit in 8ch. The widest, `999h 59m`, used 52.078125 of 52.90625px. All 77 invalidations and layout roots matched the rail `TIME.t`, with `partialLayout: true`, 2/2 dirty objects and no ancestor layout.
- **Inline geometry.** All 77 ticks fit a single line in a 650px host. Timer widths tracked the rendered text from 13.84375 to 58.671875px. The gap was exactly the authored 3.375px space. Auto-height `.activity` retained `contain: layout paint` and a 606×22px box. Its position and size and those of all ancestors stayed unchanged. Both clock styles are unchanged under (4458)=a and (4509)=a.
- **Wrapping control.** At 180px the same measurements detected `.activity` growing from 22 to 54px and `.conv` from 56 to 88px.
- **Inline traces.** Text removal and addition caused 77 document invalidations and layouts rooted at `#document`, with `partialLayout: false` and 13/30 dirty objects. The wrapping control also invalidated and laid out `#document`, with `partialLayout: false` and 4/30 dirty objects.
- **S18-01 parity and contracts.** With regeneration disabled, `TestBoardJSONGoldenParity` and TypeScript replay passed against the unchanged `08df10b786` fixture. The frame CSS is unchanged. The motion and clock Node suites passed 46/46. The wait, Windows and Playwright guards and full frontend contract package passed. All six targeted browser-tagged tests passed with Playwright enabled and zero skips.
- **Ordered suite at `46643abea1`.** Built 80 bundles with one existing remote-chat size warning. Frontend verify passed both typechecks, 4,152/4,152 tests and Go contracts. Package asset generation and parity passed. Shard verification found zero gaps or duplicates across 105 packages in both inventories. `lite mcp 0 2` and `lite mcp 1 2` passed 16/16 batches each. The final unchanged `lite wsdashboard+ws-mcp+wsagent+rest` passed with 96 packages reporting OK and six without tests. Zero shard warnings.
- **Earlier non-MCP failures.** The first run hit the one-minute deadline at acquisition 811 in `TestFlatDirectory1000Acquisitions`. That passed on retry, when `TestRunCacheGCScratchCleanIndexZeroScanFileOps/ram_indexed_only` at `cache_gc_test.go:1115` recorded one file stat instead of zero. Reported the recurrence under (4345). Cold hydration could still update the shared counters after refresh. The separate fix landed on `develop` at `761fec4ebad0`. This branch left the cache tests untouched. After both MCP halves passed, the lead authorized one final unchanged non-MCP run, which cleared the gate.
- Independent Phase 3 lite and performance reviews found no outstanding issues.

## Verification

Run from `agents-plugin-tool/` via `ws/exec.locked` for heavy work, including `npm run --prefix frontend verify` (its contract step runs Go). Use `exec.lock_profiles` when configured or a local build/test host. If regenerating the golden remotely, copy the resulting file back to this worktree and check the diff before the clean replay.

1. **Build & package asset parity:**
   - `node frontend/build.mjs --install`
   - `python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
   - Confirm `git diff --exit-code HEAD -- frontend/src/scenery/scenery-worker-proxy.ts frontend/src/scenery/scenery-mount.ts internal/wsdashboard/assets/generated/gallery-scenery.mjs` stays clean after rebuilding in the worktree. Also run `git diff --exit-code develop...HEAD -- frontend/src/scenery/scenery-worker-proxy.ts frontend/src/scenery/scenery-mount.ts internal/wsdashboard/assets/generated/gallery-scenery.mjs` at the repair head.
2. **Frontend typecheck, unit suites & static contracts:**
   - `npm run --prefix frontend verify` (must cover `scenery-worker-proxy.test.ts`, `offscreen-worker.test.ts`, `conv-motion/worker-port.test.ts`, `worker-main.test.ts`, `document-mutation-hub.test.ts`, `overlay-mutations.test.ts`, and `board-json/board-json.test.ts`)
   - `node --test internal/wsdashboard/testdata/conv-extra-motion.test.cjs internal/wsdashboard/testdata/clock-chip-containment.test.cjs` (plus any added sibling `.test.cjs` suites)
3. **Board JSON golden parity (`S18-01`):**
   - With `WS_UPDATE_BOARD_JSON_GOLDEN` unset, run `go test -count=1 -run '^TestBoardJSONGoldenParity$' ./internal/wsdashboard`. Leave `frontend/src/board-json/testdata/golden-steps.json` unchanged on a pass. Investigate any mismatch before writing the fixture.
   - Only if Phase 1–3 edits changed the embedded frame CSS digest and made the fixture stale, run `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test -count=1 -run '^TestBoardJSONGoldenParity$' ./internal/wsdashboard` once. Check that the diff contains only the expected frame CSS links and dependent hashes, then repeat the Go parity check with the variable unset.
   - Require `npm run --prefix frontend verify` to pass against the final fixture, including `frontend/src/board-json/board-json.test.ts`. Repeat item 2’s frontend verification if the fixture changed. Item 6 remains mandatory in either case.
4. **Static wait/OS/Playwright guards (`testing.md`):**
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards|TestPlaywrightResolutionGuard)$' ./internal/wstestutil`
   - `go test -count=1 ./internal/frontendcontract`
5. **Targeted real-Chromium browser acceptance (`-tags browser`, `(3807)=a`):**
   - `go test -tags browser -count=1 -run '^(TestConvExtraMotionEmbeddedAndUnitHarness|TestConvExtraMotionBrowser|TestCompactThinkingSpinnerBrowser|TestIndicatorCompositingBrowser|TestFrontendClockChipContainmentContracts)$' ./internal/wsdashboard` plus the new `S18-11` Chromium clock-chip `-tags browser` test. Record rail fit and trace evidence, inline width, gap and single-line geometry checks, wrapping control deltas and inline trace observations separately in the Phase 3 Result.
   - Run targeted Chromium acceptance with Playwright available and `WS_ALLOW_PLAYWRIGHT_SKIP` unset. Verify each named test ran without skips. For `TestConvExtraMotionBrowser`, set `WS_MOTION_SHOT_DIR` to a scratch directory and compare `dark-settings-and-sway.png` side by side with `mockup-reference.png` from `ai-docs/assets/mockups/261125/whiteboard-chat-view/mockup.html` (repository root). Record the comparison and the live-source peek/look for affected interactions per `live-ui-workflow.md` in the phase Result.
6. **Full-suite parity at the repair head (`S18-01`):**
   - Run the complete review-sweep sequence in `ai-docs/manuals/testing.md` under “Commands and lanes” in its documented order and environment. Require a clean build, frontend verify, package asset generation and parity check, shard verification, and all three `lite` shards (`wsdashboard+ws-mcp+wsagent+rest`, `mcp 0 2`, `mcp 1 2`). Preserve the shard selectors and record each outcome in the Result. If any of the three rerun-only failures in Context recur, record the test and failure details, report them to the lead and leave the suite gate open without changing the unrelated code.
