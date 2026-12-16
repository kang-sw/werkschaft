---
title: "프론트엔드 장시간 누적·복합 시나리오 브라우저 예산 게이트"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
blocked-by:
  - 261213-feat-frontend-single-scheduler-and-static-contract-gate
  - 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction
  - 261213-feat-frontend-visibility-lifecycle-and-companion-decoupling
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
  261213-feat-frontend-dom-residency-ledger-and-rolling-eviction: prerequisite
  261213-feat-frontend-visibility-lifecycle-and-companion-decoupling: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d2d1aa2e1fd126a7
sage-review-completeness-reviewed: d2d1aa2e1fd126a7
completed: 2026-12-17
---

# Frontend Composite Long-Lived Accumulation and Budget Browser Gate

## Background

Prior frontend performance work failed to prevent relapses partly because automated browser verification checked narrow isolated scenarios:
- `agents-plugin-tool/internal/wsdashboard/testdata/swap-layouts.browser.cjs:1-17` only tests session-switch forced layouts in the session document (limit 5), explicitly excludes other documents, skips when `WS_PLAYWRIGHT_MODULE` is absent (`warm_switch_reads_browser_test.go:117-120,139-145`), and never exercises steady scrolling, long-lived history traversal, companion + scenery composition, or DOM node growth.
- Fresh-load measurements saw only ~18.8k connected nodes (~22k with detached cache), masking the ~9–10x long-lived accumulation (188.7k nodes) observed in the owner's active tab (`Trace-20261213T105627.json.gz`).
- Historical wall-clock timing in `agents-plugin-tool/internal/wsdashboard/testdata/reentry-profile.browser.cjs#L122-L134` is report-only; that script does enforce count-based budgets.

## Decisions

- **Composite long-lived acceptance gate (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Add one end-to-end Playwright budget gate exercising rich history traversal, bidirectional scrolling, live updates, companion (both opted-out/hidden and opted-in/visible modes per `(3741)=b` & `(3742)=b`), scenery, docked panel, active edits/selection/asks (`(3744)=a`), and A -> B -> A session switching, enforcing hard ceilings rather than report-only logging.
- **Baseline-calibrated shared constants:** Calibrate exact numeric DOM, byte, and duration thresholds once against the representative composite fixture and freeze them in shared test constants (never dynamically derived per run). Calibration runs host-neutrally through local `ws/exec.locked` per `(3909)=a` (`ai-docs/manuals/testing.md` "Host-neutral `exec.lock_profiles`"); see (3989) for the duration-ceiling host policy.
- **Measurement protocol (3754, technical):** Record fixture sizes, settle interval, traversal-cycle count, numeric caps, and observed values in the shared frozen constants and failure report (`frontend-authoring.md` section 7). Plateau rule: at least 3 full bidirectional history/chat traversal cycles. Each cycle's peak aggregate connected DOM (all composite documents) must stay at or below the first cycle's peak × (1 + frozen tolerance), and every cycle must stay under the frozen ceiling. Chosen over a regression-slope test, which is noisier and harder to explain on failure. Uncertainty: the tolerance value comes from calibration.
- **Fail-closed invocation (3755, technical):** The composite gate test sits behind `//go:build browser`, like the existing browser tests, so untagged `go test ./...` never compiles it. The designated command sets `WS_REQUIRE_BROWSER_GATE=1`, which turns a missing `WS_PLAYWRIGHT_MODULE` (or missing browser) into a test failure instead of a skip. This mirrors the existing `WS_REQUIRE_FRONTEND_BUILD=1` precedent. The exact command goes in `ai-docs/manuals/testing.md` and `frontend-authoring.md` section 7. Rejected: making every `browser`-tagged test fail closed (changes unrelated suites).
- **Diagnostic inputs and deployed identity (3756, technical):** Consume the landed read-only per-document diagnostic snapshots through Playwright frame evaluation in each composite document that installs them (doc-frames install the scheduler and activity registry but no residency ledger; see the composite document set): `window.wsResidencyLedger.snapshot()` (`agents-plugin-tool/internal/wswhiteboard/assets/residency-ledger.js`, landed `4dc63abc4e`: connected/detached-template/cached-bytes/protected counters, reasoned protection leases, ceilings), `window.wsActivityLease.snapshot()` / `diagnostics()` (`agents-plugin-tool/internal/wswhiteboard/assets/activity-lease.js`, landed `7fec3104d6`: rAF/timer/observer/listener counts per lease owner), and `window.wsLayoutScheduler.residency()` (`agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js`: retained owner and owner/key counts, which include idle generation fences and therefore cannot show idleness). Add one read-only `window.wsLayoutScheduler.pending()` diagnostic: queued `reads` / `writes` / `postReads` / `trailingWrites` lengths, the scheduled `frame` flag, `holds`, and `flushing`, with no behavior change (T0). The settle predicate needs it because anonymous work can stay queued after a flush (`layout-phase.test.cjs:72-80,350-355`). The live transition count is `snapshot().detachedNodes.transitions`; `limits.transitionNodes` is only its ceiling. Runtime ceilings stay owned by the residency ticket (3748, named constants in `residency-ledger.js`: connectedNodes=24000, detachedNodes=0, transitionNodes=2000, cacheBytes=8 MiB, frames=12, whiteboardRows=80, convoEntries=150); this ticket owns test-side frozen budgets and any retune. Compute identity metadata test-side: checkout `HEAD`, the live-source revision when used, and sha256 of each served asset/bundle as fetched by the test. No new HTTP endpoint is added (T0).
- **Ledger-independent detached-DOM check (3761, technical):** The ledger only counts owners that register with it, so it cannot be the sole source for "settled detached DOM = 0". Also measure DOM node counts via CDP `Memory.getDOMCounters` after `HeapProfiler.collectGarbage`, once per renderer target. Sandboxed doc-frames may run out of process (`IsolateSandboxedIframes`), so attach to each target and sum. Compare the totals against aggregate connected counts across all composite documents. Count `<template>.content` / `DocumentFragment` nodes once: `residency-ledger.js` `countDomNodes` (`:106-124`) already traverses template content, so test-side connected counts must not add it again. Unexplained excess beyond the ledger-reported transition/template residency fails the gate. Test-only and T0.
- **Leftover offenders fixed here (3762, technical):** If calibration finds a pure-scroll forced-layout or residency offender not covered by the sibling tickets, fix it in this ticket under `frontend-authoring.md` (T0, no visible UX change) and record it in the Result before freezing constants. This follows the owner framing to close every bypass. Rejected: relaxing the hard 0, or freezing constants around a known offender. Narrow exception: (3986) for the owner-deferred `(3804)=a` board/rail files only.
- **No visible UX change (owner framing, epic):** Apart from leftover-offender fixes under 3762, which must not change visible behavior, the gate adds test harness and read-only diagnostics only. Its interaction-preservation checks also assert that normal-view traversal never surfaces the `(3744)=a` manual-load affordance. They also assert that eviction stays invisible (3776): after scrolling settles, no un-restored eviction placeholder overlaps the viewport, and no loading state appears during bidirectional traversal.
- **Interaction-preservation boundary across session switches (`(4274)=a`, owner):**
  - **A -> B -> A:** The gate verifies the existing single-frame plus saved-draft restoration contract (`agents-plugin-tool/internal/wsdashboard/assets/shell.js:109-115`, `dashboard-session-swap.js:128-143,204-213`, `dashboard-session-reset.js:114-131`, `dashboard-drafts.js:989-1029,2088-2102`, `testdata/session-swap.browser.cjs:429-461`). Saved draft text must come back lossless, and the textarea selection (`selectionStart`/`selectionEnd`) must be restorable.
  - **Live composition and selection:** Active IME composition survival and live composer selection are tested during same-session eviction and hide/reveal, where the composer DOM stays mounted.
  - **Scope:** This keeps the ticket test/diagnostic-only, with no visible UX change.
  - Rejected: (b) changing session-switch navigation behavior to preserve live IME composition and arbitrary DOM selection across A -> B -> A. It exceeds the test-only scope and contradicts `session-swap.browser.cjs:429-461`.
- **Composite document set (design review, technical):** The gate measures three document classes:
  - The shell document.
  - The `?frame=1` session frame. It is same-origin and carries the residency ledger, scheduler, and activity registry.
  - Every mounted topic doc-frame. These are sandboxed `srcdoc` iframes with `allow-scripts` and no `allow-same-origin`, so they run in an opaque origin (`agents-plugin-tool/internal/wswhiteboard/render.go:436-445,495-503`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:99-113`). They install `layout-phase.js` and `activity-lease.js` but not the residency ledger (`wswhiteboard/render_assets.go:239`).
  - **Enumeration:** The test enumerates doc-frames explicitly through Playwright `page.frames()` and CDP targets, never `contentDocument`. It collects DOM counts, activity-lease and scheduler diagnostics, and forced-layout trace events from each frame independently.
  - **Sandbox:** The sandbox is never weakened. The test adds no `allow-same-origin` and no test-only sandbox flag.
  - Rejected: same-origin-only filtering, which would silently drop the doc-frames the gate must cover.
- **Compatibility tier: T0 (transparent).** Test harness, fixture, and diagnostic-hook additions only; zero breaking changes to production HTTP/MCP/storage contracts.
- **Board/rail deferred-offender ratchet (3986, policy, owner (4259)=c):** The gate lands now.
  - **Deferred files:** Every script-forced layout in steady pure-scroll frames must be 0 unless its script stack attributes it to one of the exact files `(3804)=a` deferred: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-scroll.js`, or `agents-plugin-tool/internal/wswhiteboard/assets/rail.js`.
  - **Ratchet ceiling:** Forced layouts attributed to those files get a separate frozen ceiling at the calibrated count. The ceiling only ever decreases and never rises.
  - **Retirement:** The ceiling retires to 0 when follow-up `261215-refactor-board-rail-scroll-scheduler-migration` lands; that ticket tightens it.
  - **Attribution:** By stack frame URL/source-map file of the forced-layout trace event, in every document that loads those files.
    - `dashboard-board-gesture.js` / `dashboard-board-scroll.js` load into the shell and the `?frame=1` session frame (`agents-plugin-tool/internal/wsdashboard/pages.go:67-69`, `assets/dashboard.tmpl:107,185`).
    - `wswhiteboard/assets/rail.js` loads into the `?frame=1` session frame only, through `wbForm` (`frame_assets.go:132-142`, `dashboard.tmpl:71`).
    - None of the three loads into doc-frames (`wswhiteboard/render_assets.go:239`).
    - The shell's separate `wsdashboard/assets/rail.js` (`dashboard.tmpl:126`) is not deferred and stays under the hard 0.
  - **Reporting:** An unattributable forced layout counts toward the hard 0. The failure report lists attributed counts per file next to the ratchet ceiling.
  - **Scope:** This narrowly reverses 3762 for these owner-deferred offenders only. Their remaining debt rows stay in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (`:45,139,163-164,187-190,246`). The four base-failing board fixtures (`TestBoardSnapDeck0512Browser`, `TestBoardScrollP1FixesBrowser`, `TestBoardSnapDeckP3Browser`, `TestBoardSnapDeckP4Browser`) stay with that follow-up.
  - Rejected:
    - (a) Blocking this ticket on the board+rail migration: delays the regression gate for every other surface.
    - (b) Absorbing the board+rail migration here: large scope growth that overrides `(3804)=a`'s separation; the C4 attempt was reverted (`eeb45ef9e0` -> `1a691e2dbe`).
- **Condition-based settle and annotated quiescence window (3987, technical, (4260)):**
  - **Settle:** Uses testwait `waitUntil(...)` until all of the following hold in every composite document:
    - `wsLayoutScheduler.pending()` reports empty queues, no scheduled frame, no holds, and no flush in progress after `wsLayoutFlush()`.
    - Where a ledger exists, `wsResidencyLedger.snapshot().detachedNodes.transitions` drains to 0.
    - Wake checks come from `wsActivityLease.snapshot()` per relevant lease owner and visibility state, because the registry has no pending-wake field (`activity-lease.js:416-466`).
      - Hidden or opted-out states: every scheduler, relay, scenery, tracker, and companion owner (`companion-relay`, `gal-launch`, `tracker`, companion stage/VRM owners) reports 0 active rAF and 0 timers.
      - Opted-in visible VRM: the companion owners are exempt from the zero rule ((3741)=b, (3742)=b) and are bounded by the visible frame budget instead.
  - **Quiescence check:** The "0 recurring callbacks" check samples `wsActivityLease.snapshot()` counters plus CDP trace callbacks across one observation window. That window is a single `// testwait:allow-negative <reason>` site using a shared named constant from the frozen-constants module, never a numeric literal.
  - **Budgets:** The multi-cycle scenario budget uses `suiteBudgetMs()`, and per-step waits inherit `applyDefaultTimeouts`.
  - Uncertainty: the window length comes from calibration.
  - Rejected: fixed settle sleeps (`page.waitForTimeout`). `TestJSTestwaitRatchet` rejects them, and they make settle timing host-dependent.
- **Pre-existing swap failures recorded against baseline (3988, technical, (4261)):**
  - **Known base failures:** The scheduler Result records two failures at base:
    - `TestSwapForcedLayoutsBrowser`: forced layouts [4,7,6] vs cap 5.
    - `TestSessionSwapBrowser`: A -> B -> A ResizeObserver count 84 -> 85.
  - **Handling:** The worker runs both targeted. A failure identical to that baseline goes under `omitted:` with the observed arrays, and the cap and `swap-layouts.browser.cjs` stay unchanged. A new or worse failure is a regression to fix.
  - **Why not 3762:** Swap is a navigation transition, so it falls under this gate's separate transition budgets, not the pure-scroll 3762 clause.
  - Rejected: requiring a clean pass, which would pull an unscoped swap fix into this ticket.
- **Host-neutral duration ceiling (3989, technical, (4262)):**
  - **Enforcement:** One frozen absolute ceiling applies on every host that runs the designated `WS_REQUIRE_BROWSER_GATE=1` command.
  - **Host metadata:** The frozen constants record the calibration host descriptor (OS, CPU model, logical cores, Chromium version). The failure report prints the current host descriptor next to it.
  - **CI:** CI sets no `WS_PLAYWRIGHT_MODULE` (`.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`), so CI skips the gate.
  - **Hardware independence:** Count-based gates carry the hardware-independent contract.
  - Uncertainty: a markedly slower host may need recalibration headroom; calibration picks the headroom.
  - Rejected:
    - Host-gated duration enforcement that is report-only elsewhere: it reintroduces the report-only timing the Background criticizes.
    - Naming a pinned host: violates `(3909)=a`.
- **Calibration-surfaced offenders, owner-settled 2026-12-16 (`(4936)`-`(4940)=a`):** Calibration on the composite fixture found offenders outside the (3986) deferred files. The owner routed each one:
  - **(4936) Board gesture loop and `#bcol` scheduler flushes:** A forced layout whose script stack passes through the deferred `dashboard-board-gesture.js` rAF loop (`flush` / `frame`) counts toward the decrease-only `boardRailForced` ratchet, even when its top frame is another file. Top-frame attribution alone under-counts that loop. `schedulerReadPassFlush` splits by surface: `#convo` stays strict at 1 distinct flush per pure-scroll trace, and `#bcol` gets a decrease-only ratchet (`bcolSchedulerFlush`, about 32 observed). Both ratchets are owned by `261215-refactor-board-rail-scroll-scheduler-migration`.
  - **(4937) Non-gesture `#bcol` offenders:** `virtualHasSelection` in `dashboard-board-virtual.js` is fixed here (3762, no visible UX change). The remaining sites go to the decrease-only `bcolNonDeferredForced` ratchet owned by `261215-refactor-board-rail-scroll-scheduler-migration`: the `stream-navigation.js` history height (4), the `wswhiteboard` `stream.js` `readyHeight` via `fillBatch` (4), and the `about:srcdoc` card-content init layout (4).
  - **(4938) Conversation scroll:** Forced layouts from `dashboard-convo-scroll.js` `onScroll` and `capture` / `edge` (about 10-14 per trace) go to the decrease-only `convoScrollForced` ratchet owned by `261216-refactor-convo-scroll-read-write-phase-split`. Every other non-deferred `#convo` path stays at hard 0.
  - **(4939) Opted-out visible idle:** The `idleRaf` ceiling is 1. The single allowed callback is the 0.2 ms `wsdashboard/assets/rail.js` `botWatch` refit flush, fired by a periodic relative-time relabel. Hidden windows in both profiles stay at 0 rAF and 0 timers.
  - **(4940) Re-traversal refetch and detached-stream growth:** Two decrease-only ratchets owned by `261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`: loading states per re-traversal cycle (`retraversalLoading`, at most 8) and per-cycle unexplained renderer-node growth (`unexplainedGrowth`, about 600 observed, frozen with calibration margin). The product fix for the range refetch and the retained detached `div.topic-stream` / `div.history-gap` roots is out of scope here.
  - **Ratchet rule:** Every ratchet ceiling above is frozen at calibration, only ever decreases, and retires to 0 (or to its strict value) when its owning follow-up lands.
- **Final policy asks, owner-settled 2026-12-16 (`4970,4985,4986=a`):**
  - **(4985) `#convo` ambient bottom-bar refit:** Confirmed. A scheduler flush counts toward the decrease-only `ambientRefitFlush` ceiling (2, retiring to 0 when `261215-refactor-board-rail-scroll-scheduler-migration` lands) only when every forced layout in it has the `wsdashboard/assets/rail.js` `botOver` top frame. Mixed and non-`botOver` flushes stay in the strict `#convo` `schedulerReadPassFlush` count (at most 1 per pure-scroll trace). A classifier unit test pins both sides.
  - **(4986) `optedInFrameMsPerWindow`:** Confirmed at a strict 300 ms. The enforced gate is proven on the calibration host through `ws/exec.locked(exclusive: true)`. Load-aware reporting and handling of this duration check is handed to the follow-up `261216-feat-composite-budget-load-aware-frame-ms`, drafted by `논의`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisites (all landed in `ai-docs/tickets/.done/`, 2026-12-13): `261213-feat-frontend-single-scheduler-and-static-contract-gate` (Result `0731b1f9d3`; board and rail scroll migrations deferred by owner `(3804)=a` to `261215-refactor-board-rail-scroll-scheduler-migration`, handled here by the (3986) ratchet), `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` (Result `1e7e745fa2`), and `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` (Result `c986681fa0`). None of the three ran `-tags browser` sweeps or the composite gate; each deferred the composite gate to this ticket (3747).
- Keep existing `swap-layouts.browser.cjs` / `warm_switch_reads_browser_test.go` intact while adding the composite gate across all composite documents (shell, `?frame=1` session frame, and sandboxed opaque-origin topic doc-frames; see the composite document set).
- The designated browser-gate CI/verification command must fail loudly when Playwright prerequisites are missing (no silent pass-by-skip in release/full-suite browser verification), while preserving non-browser `go test ./...` compatibility without Node.
- **Host-neutral execution (`(3909)=a`, `policy.exec-locked-discipline`):** Run Playwright and Go browser tests through local `ws/exec.locked` without a hardcoded `profile` (check `ws/config.get(key: "exec.lock_profiles")`; never name a machine-local profile in tracked files). Resolve Playwright via `WS_PLAYWRIGHT_MODULE` / the `env.playwright-local-path` machine note. Use `exclusive: true` only for the duration-calibration run that needs an isolated baseline. Run targeted `-tags browser -run <specific>` only; never run unfiltered `./internal/wsdashboard` or `./internal/wswhiteboard` browser sweeps (`(3807)=a`, `testing.md` "Routine per-ticket frontend verification").
- **Unified JS/TS/Playwright wait rules (`rule.unified-test-wait-criteria`, landed by `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` at `a373dfae3eb5`; `testing.md` "JS/TS and Playwright test timeouts", `frontend-authoring.md` section 7):** New browser `.cjs` fixtures load `agents-plugin-tool/internal/wstestutil/js/testwait.cjs` (`applyDefaultTimeouts`, `waitUntil`, `waitBudgetMs` / `suiteBudgetMs`) and use condition-based waits only. They add zero per-test timeout literals or local numeric timeout constants, zero `CI ? A : B` ternaries, and zero `page.waitForTimeout(...)` / non-zero `setTimeout` sleeps. The single exception is the (3987) quiescence observation window: one guarded call carrying `// testwait:allow-negative <reason>` with a shared named constant (`frontendcontract/jstestwait.go` requires the marker on that call and rejects unused markers). The new Go wrapper uses `wstestutil.Wait*` waits only (no new `time.Sleep` / raw timers). Both must pass `TestJSTestwaitRatchet` (`agents-plugin-tool/internal/frontendcontract/jstestwait_test.go`, baseline `testdata/jstestwait-baseline.tsv`) and `TestTestwaitRatchet` without adding baseline rows. Settle and quiescence handling follows (3987).

## Prior Decisions

- a373dfae3e (2026-12-15, commit): "Owner standing (3788)=a auto-merge on develop; unified-ci Child 2." — bearing: supports
- 261213-feat-frontend-visibility-lifecycle-and-companion-decoupling (2026-12-13, Result): "snapshot()/diagnostics() report rAF, timer, observer and listener counts per owner, for Playwright evaluation only, with no HTTP surface (3756)." — bearing: supports
- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, Result): "Runtime ceilings (3748, named constants in `residency-ledger.js`): connectedNodes=24000, detachedNodes=0 (settled), transitionNodes=2000, cacheBytes=8 MiB (droppable reserve at least 25%), frames=12" — bearing: constrains
- 261213-feat-frontend-single-scheduler-and-static-contract-gate (2026-12-13, Result): "Owner cut `(3804)=a` (2026-12-13 15:10 KST, supersedes `(3803)=a`): Items 1, 2, and 4 landed. Item 3 landed for three of the five hotspots: `gal-launch.js`, `live-producers.ts`, and tracker." — bearing: constrains
- 4441a58598 (2026-12-13, commit): "Owner decision (3807)=a settled fast-verification-first routine frontend verification targeting develop." — bearing: constrains
- 029a5fa679 (2026-12-13, commit): "Owner (3740)=a directed unifying the frontend authoring manual and binding all frontend paths so future workers and tickets automatically inherit one authoritative contract." — bearing: constrains
- 6ade36e2c8 (2026-12-13, commit): "Documentation only: preserve native performance rules and visual/live-source procedures; specify required regression gates without claiming runtime implementation." — bearing: supports
- c5562529c5 (2026-12-02, commit): "Keep client compatibility T0: canonical event baselines and per-event attention/companion observation remain synchronous; only DOM applies coalesce. No server or payload edits." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | New browser fixture and wrapper under agents-plugin-tool/internal/wsdashboard/ plus manual command updates. |
| scope.surface | internal | Test harness, fail-closed gate env, and manual updates; existing HTTP/MCP/storage contracts preserved. |
| scope.new_public_symbol | no | No new public API specified. |
| scope.new_type_contract | no | Consumes landed snapshots (`wsResidencyLedger.snapshot()`, `wsActivityLease.snapshot()`/`diagnostics()`, `wsLayoutScheduler.residency()`) and `testwait.cjs`; adds test-only frozen constants and failure metadata, plus one read-only `wsLayoutScheduler.pending()` diagnostic (T0, no behavior change). |
| scope.test_surface | new-files | Phase 1 adds composite browser fixture alongside `testdata/swap-layouts.browser.cjs` (`warm_switch_reads_browser_test.go` intact). |
| complexity.reuse_points | confirmed | `warm_switch_reads_browser_test.go#L137-L166` `runPageBrowser` (note: hardcodes `2*time.Minute`); `swap-layouts.browser.cjs#L32-L73` `trace`/`forced` helpers (note: `forced` matches `/s/[^/?#]+` only); `internal/wstestutil/js/testwait.cjs` (`applyDefaultTimeouts`, `waitUntil`, `suiteBudgetMs`). |
| complexity.side_effect_risk | moderate | Fail-closed `WS_REQUIRE_BROWSER_GATE=1` prerequisites and any leftover-offender fixes (3762) affect browser verification environments. |
| risk.correctness | moderate | Distinguish script-forced Layout across shell + `?frame=1` + doc-frames while preserving interaction state. |
| risk.fit | moderate | All three prerequisites landed (`.done/`); `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` landed (`a373dfae3eb5`); `dashboard-board-gesture.js` (`:45`) and `wswhiteboard/assets/rail.js` (`:139,163-164,187-190,246`) remain allowlisted debt under `(3804)=a` (`frontendcontract/testdata/allowlist.tsv`, `DebtCeiling = 287`); board/rail forced layouts held by the decrease-only (3986) ratchet pending `261215-refactor-board-rail-scroll-scheduler-migration`; stack attribution across shell + `?frame=1` adds correctness risk; `frontend-authoring.md` sections 3–7 and `testing.md` govern. |
| risk.test | high | Hardware thresholds, detached retention, hidden callbacks, and IME require calibrated observability under `TestJSTestwaitRatchet` and `TestTestwaitRatchet`. |
| risk.security_or_contract | moderate | T0 gate and any leftover-offender fixes must preserve endpoints, relay payloads, and no-Node delivery. |

## Phases

### Phase 1: Composite Fixture, Multi-Metric Budget Enforcement, and Deployed-Identity Trace Capture

1. **Composite Playwright scenario (`shell + ?frame=1 + embedded doc-frames`):**
   - Build a deterministic composite browser test fixture in `agents-plugin-tool/internal/wsdashboard/` exercising:
     - Rich multi-topic whiteboard history (repeated bidirectional scroll and history expansion) + unpinned conversation scrolling.
     - Live streaming updates, docked panel, open ask, active draft, IME, and selection survival (boundary per `(4274)=a`), closed tracker drawer, and scenery portal.
     - Visibility hide/reveal cycle and A -> B -> A session switching.
     - Two explicit companion profiles: (a) **opted-out / hidden** (asserting 0 idle callbacks) and (b) **opted-in / visible** (asserting visible animation stays active per `(3741)=b`/`(3742)=b` with 0 forced synchronous layouts and bounded frame work).

2. **Enforce independent hard acceptance gates (frozen shared constants):**
   - **Connected DOM plateau:** Aggregate connected DOM nodes across all composite documents remain under the frozen ceiling and plateau across repeated history/chat traversal (no monotonic climb).
   - **Detached & template retention:** Settled detached historical body DOM equals 0; any transition cache and `<template>` / `DocumentFragment` / iframe residency stay within explicit frozen ceilings. Cross-check the ledger against the renderer-wide CDP `Memory.getDOMCounters` count taken after `HeapProfiler.collectGarbage` (3761).
   - **Data cache ceiling (3778):** For caches that may drop items, residency ledger bytes and entry counts stay under the frozen ceiling with observable eviction. Two such caches exist: the board topic data cache and the droppable `conversation-entries` byte cache (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:617-624`, recoverable through `/history?before=`). Report each one's bytes, entry count, and eviction evidence separately. The never-dropped history-row HTML string cache (residency 3764, landed `21a71e62cc`) is instead asserted bounded by the fixture's history size and flat across repeated traversal cycles; the gate must not require it to evict.
   - **Forced synchronous layouts:** **0** script-forced layouts during steady pure-scroll frames across all composite documents (doc-frame trace events included), except stack-attributed board/rail layouts held under the separate decrease-only (3986) ratchet ceiling; at most one scheduled read pass flush on initial trigger; explicit separate budgets for navigation/rehydration transitions.
   - **Layout duration & idle quiescence:** Absolute layout-duration ceiling frozen at calibration (3989); **0** recurring scheduler/relay/scenery/VRM callbacks after bounded settle in hidden or opted-out states; bounded frame budget when opted-in VRM is visible.
   - **Interaction preservation:** Input/speech wakes by the next eligible frame; drafts, active IME composition, live text selection, open asks, and reading anchors survive same-session eviction and hide/reveal. Across A -> B -> A switches, saved draft text comes back lossless, textarea `selectionStart`/`selectionEnd` is restored, and open asks and reading anchors survive (`(4274)=a`).
   - **Invisible eviction (3776):** No un-restored eviction placeholder overlaps the viewport after scroll settle, no loading state appears during traversal in either direction, and the `(3744)=a` manual-load affordance never appears in normal-view traversal.

3. **Deployed-identity metadata & failure diagnostics:**
   - Stamp daemon commit / live-source revision and served bundle/asset hash metadata into browser budget failure reports and diagnostic captures so trace locations always resolve unambiguously to exact source lines.
   - Wire fail-closed prerequisite checking for the browser-gate invocation and document the exact command in `ai-docs/manuals/frontend-authoring.md` section 7 and `ai-docs/manuals/testing.md` (mandatory, 3755).

4. **Verification:**
   - Calibrate and freeze constants through local `ws/exec.locked(exclusive: true, ...)` (no hardcoded `profile`, `(3909)=a`) so duration ceilings are not measured under shared-pool noise. Fix any leftover offender first (3762); freeze the board/rail ratchet ceiling at the calibrated attributed count (3986). Then, through local `ws/exec.locked`, run the designated composite gate command cleanly (confirming it fails when a deliberate forced-layout or DOM-leak mutation is injected and passes on clean code), plus targeted `-tags browser -run 'TestSwapForcedLayoutsBrowser|TestSessionSwapBrowser'` (baseline handling per (3988)).
   - Run `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify` (typecheck, `testwait` unit tests, `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`), `python3 agents-plugin-tool/scripts/generate-package-assets.py`, and (from `agents-plugin-tool/`) untagged `go test ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`) plus affected untagged `wsdashboard` / `wswhiteboard` tests. No new `jstestwait-baseline.tsv` or Go testwait baseline rows.
   - Hand off one final live Chrome trace on the owner's real desktop session (via `/api/dev/live-source` or a reloaded daemon) as an owner step, not a worker precondition. The worker must not touch `AppData\Local\Werkschaft`. The worker records the hand-off, with the exact capture procedure, as deferred in the Result; the owner-captured trace (steady-state pure-scroll forced layouts ~0, long-lived DOM bounded) closes the epic.

### Result (7a1ed96aef) - 2026-12-16

**Landed** (`4bae587790..7a1ed96aef` on `impl/develop/thong-line-bluff`, including two `origin/develop` merges):
- **Gate:** `TestCompositeAccumulationBudgetBrowser` (`internal/wsdashboard/composite_budget_browser_test.go`) drives `testdata/composite-budget.browser.cjs`. It covers one shell, `?frame=1`, and doc frames, in two companion profiles: opted out, and opted in with the VRM visible and scenery on. It runs full bidirectional board and conversation traversal with live streaming, pure-scroll traces, a docked panel, open asks, a draft, IME, and a selection, plus hide/reveal and A -> B -> A.
- **Ceilings:** Every number is checked against frozen ceilings in `testdata/composite-budget.json`, which records `calibration.host`.
- **Failure reports:** A failure report carries the deployed identity: HEAD, live source, and the sha256 of every served asset.
- **Fail-closed run:** `WS_REQUIRE_BROWSER_GATE=1` fails closed, and calibration and profile overrides are refused under it.
- **Pure classifier rules:** These live in `testdata/composite-classify.cjs`, pinned by `TestCompositeClassifierCases` (4985).
- **Product fixes (3762):**
  - Gallery placement, the jump button, and the bottom-bar fit are routed through the layout scheduler (`f9dfff26b8`).
  - Pane scroll offsets are read in the scheduler read pass (`19bebf4c80`).
  - Residency write-pass selection layouts are stopped (`a6b01d8433`).
  - The `virtualSelectionLive` selection-read cache is added in `dashboard-board-virtual.js` (`c152fc9a3d`).
  - `wsLayoutScheduler.pending()` diagnostic (`ff745e11ff`).
- **Frontend-contract debt:** `DebtCeiling` dropped from 286 to 278.
- **Manuals:** `frontend-authoring.md` section 7 and `testing.md` document the designated command host-neutrally.

**Frozen ceilings** (calibrated through two `exclusive: true` runs; durations come from the run without diagnostics):
- connectedPeak 11300, unexplainedNodes 12200, unexplainedGrowth 650, retraversalLoading 8
- boardCacheBytes 20480 / Entries 3, conversationCacheBytes 620000
- schedulerReadPassFlush 1, bcolSchedulerFlush 32, ambientRefitFlush 2
- boardRailForced 26, bcolNonDeferredForced 12, convoScrollForced 14
- maxLayoutMs 5, scrollLayoutMs 60
- idleRaf 1, idleTimers 14, hiddenTimers 0, wakeFrames 5
- optedInMinRaf 60, optedInMaxFrameMs 50, optedInFrameMsPerWindow 300
- switchForced 85

The ratchet owners are listed under `## Decisions`.

**Verification:**
- **Enforced gate, 2x green** on `e7cf3ac6c0` through `ws/exec.locked(exclusive: true)`. Each run passed 137 checks (289.8 s and 282.5 s). Opted-in idle measured 134/135 rAF, 71.1/148.7 ms per window against the 300 limit, and max frame 5.2/18.6 ms. Opted-out idle measured 1 rAF (the botWatch refit) and 11 timers. Host loadavg before each run was 13.38 and 16.94, after was 16.94 and 13.74, so the host was not quiet.
- **Injections:** The forced-layout, dom-leak, and detached-leak injections each FAIL the gate. Without Playwright, `WS_REQUIRE_BROWSER_GATE=1` also fails.
- **Classifier:** `node --test testdata/composite-classify.test.cjs` passes 7/7, and `TestCompositeClassifierCases` is ok.
- **Untagged packages:** `go test ./internal/frontendcontract/... ./internal/wstestutil/... ./internal/wswhiteboard/` ok. `./internal/wsdashboard/` ok, except `TestBoardJSONGoldenParity`. That test went stale from the `layout-phase.js` hash drift (it passes with the merge-base `layout-phase.js`), and the golden is regenerated in `7a1ed96aef`. After the fix the test is ok, and `npm run --prefix frontend test` passes 4267/4267.
- **Other checks:**
  - `npm run --prefix frontend verify` ok.
  - `TestJSTestwaitRatchet`, `TestBrowserTagGuard`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `TestPlaywrightResolutionGuard` ok (repo-wide `-run`).
  - `go vet -tags browser ./internal/wsdashboard` ok, and `GOOS=windows go vet ./...` ok.
  - Frontend build `--install` plus `generate-package-assets.py --check` ok.
- **Merge check:** `git -c merge.directoryRenames=false merge-tree --write-tree origin/develop HEAD` is clean against `c8a0447c6b`. The merged tree has `DebtCeiling` 278 / 297 rows, against 281 / 299 on develop.
- **Swap baselines ((3988), measured A/B in the same session):**
  - `TestSwapForcedLayoutsBrowser`: the merge-base assets give [8,11,10] on all three runs. The branch gives [4,8,7], [4,9,7], [4,9,7], which is improved but still above cap 5.
  - `TestSessionSwapBrowser`: base and branch fail identically (`observed 91 -> 92`).
  - `swap-layouts.browser.cjs` and its cap are unchanged.

**Decisions:**
- The fixture stamps the registration `HeartbeatAt` 30 minutes ahead (`105dacbb52`). The run outlasts `LiveWindow` (5m), which had emptied the rail mid-run, and a re-beat goroutine would need a raw ticker.
- An idle rAF is allowed only for the `phasedFit`-requested refit flush (`31e9ec9d72`).
- Ceilings are never derived per run.

**Deferred / owner steps:**
- **Live Chrome trace (owner):** The owner captures one live Chrome trace on their real desktop. Load this build via `/api/dev/live-source` or a reloaded daemon. In DevTools Performance, enable advanced paint instrumentation and record about 10 s each of pure wheel-scroll on the Main Board `#bcol` and the unpinned conversation `#convo`, then a 30 s idle. Expect about 0 script-forced "Forced reflow" warnings outside the ratcheted sites. Using the Performance monitor's DOM Nodes over a long session, expect a plateau, not a climb. The worker did not touch `AppData\Local\Werkschaft`.
- **Detached-root retainer path:** The path for detached `div.topic-stream` / `div.history-gap` roots is not proven by a heap-snapshot retainer walk. That belongs to `261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`.
- **Load-aware duration handling:** Handed to `261216-feat-composite-budget-load-aware-frame-ms`.

#### Edition (6b1b5c21c9) - 2026-12-17

**Repairs after the lead's full review (CB-01..CB-09):**
- CB-02/CB-03: isolated gallery, panel-freeze, and folder-dock harnesses get their new dependencies (`4cd25c9617`).
- CB-04: forced layouts carry their scheduler phase, and scheduler work is charged to the switch budget (`e7f60fb540`).
- CB-01, CB-05..CB-09: the gate seeds real lazy history and closes its integrity holes (`ea4a7a2767`, `09ea596e41`, `1d04928554`, `fd345b9a9c`, `430b659c1e`).

**Product fixes under (5270)=a / (5339)=a:**
- Lazy range pages apply through the layout scheduler phases: read capture, write insert, post-write settle (`da9900f0ec`).
- Rolling rows classify against a read-phase selection snapshot (`d260b1555f`).
- The board keep batch closes at page settle, so it never spans other writers (`9094c7c041`).
- A board landing owns its place over a page's row hold (`ceea50e486`).
- The row hold's scroll move goes to the trailing write round (`289a7f71b2`), including a board-only page's document hold (`2e0bd49300`, review-lite I1).

**Harness decisions (worker, pending lead judgment against (3754)):**
- `cf59860f16`: one untraced warm pass precedes the traced pure-scroll windows, and `deferredSites` diagnostics are added. Review-lite M1 (minor, not fixed): the warm pass keeps first-hydration forced layouts out of the trace accounting.
- `882485ff2c`: a downward `#bcol` traversal ends at the gallery gate's board edge (product behaviour, mirrored from `cards-gallery-nav.js`), and `report.gateEdges` is recorded.
- `695dae36fb` (review-lite I2): one unmeasured warm-up traversal (`measurement.warmupCycles` 1) precedes 3 measured cycles. Every measured cycle's connected-DOM peak and non-droppable bytes stay within `plateauTolerance` of measured cycle 0. The `warmupGrowth` allowance is removed.

**Ceilings changed** (owner-settled values unchanged: boardRailForced 26, optedInFrameMsPerWindow 300 per (4986)=a, zero hard `#bcol` forced layouts):
- connectedPeak 11300 -> 22000.
- boardCacheBytes 20480 -> 950000, and boardCacheEntries 3 -> 11 (real lazy history).
- New nonDroppableBytes 128000.
- switchForced 85 -> 135.
- unexplainedNodes interim 70000 (target 12200) and unexplainedGrowth interim 10000 (target 650): decrease-only interim ratchets for the detached-stream leak owned by `261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`.

**Develop merge:** origin/develop `855b3b6773` was forward-merged (`124d9c8831`, lead-approved, no rebase):
- `stream-range.js`: `pageInsert` carries develop's sought-gap bookkeeping and returns whether a probe is owed. `rangeCheck` runs only after the page's settle and hold write.
- `history_range_click.test.cjs` / `panel-freeze-harness.cjs`: both sides are kept.
- `golden-steps.json`: regenerated.

**Stale node cases:** `6b1b5c21c9` fixes three node cases that this branch broke before the merge. They pass at `4bae587790` and on develop, and fail at `695dae36fb`.
- The two `virtualSelectionLive` cases deliver the `selectionchange` that a browser always sends.
- The range-narrowing hydration case flushes the scheduler once before asserting the page's count.

**Verification on the merged tree:**
- Enforced gate, `ws/exec.locked(exclusive: true)`:
  - Run d (`124d9c8831`) failed. optedOut boardRailForced was 27 > 26, and optedIn frame-ms was 835 > 300 at loadavg 12-16.
  - Run e (`124d9c8831`) passed 116 + 117 checks. optedOut boardRailForced was 26/26 and optedIn 18/26. Opted-in frame-ms was 66.6/300, max frame 9.2/50. connectedPeak was 18674 / 17137 against 22000. Non-droppable bytes were 124332 against 128000, and board cache bytes 780928 / 769226 against 950000. The reading anchor survived A -> B -> A in both profiles. Traversal took 120.9 s / 214.0 s.
  - Run f (`6b1b5c21c9`, a test-only change over run e) passed 116 + 117 checks, so runs e and f are 2x consecutive green. optedOut boardRailForced was 23/26 and optedIn 19/26. Opted-in frame-ms was 269.3/300, max frame 28.7/50. connectedPeak was 18666 / 17649 against 22000. Non-droppable bytes were 124332 against 128000, and board cache bytes 780928 against 950000. Renderer nodes beyond connected+ledger were 56124 / 62004 against interim 70000, and unexplained growth per cycle 4 / 2. The reading anchor survived A -> B -> A in both profiles. Traversal took 123.9 s / 180.8 s. Loadavg was 15.4 before and 13.8 after.
- Injections: forced-layout, dom-leak, and detached-leak each fail the gate, and no-Playwright `WS_REQUIRE_BROWSER_GATE=1` fails.
- `npm run --prefix frontend verify` ok (4344/4347, 2238/2241, 55/55, contract ok).
- Repo-wide ratchets ok: `TestJSTestwaitRatchet`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestBrowserTagGuard`, `TestPlaywrightResolutionGuard`.
- Tagged trio ok, and `go vet -tags browser ./internal/wsdashboard` ok.
- Untagged `frontendcontract`, `wstestutil`, `wswhiteboard` ok. `wsdashboard` fails only `TestToolbarPageActionHooks` and `TestOverviewPageIntegration`. These are pre-existing on develop: the test files are identical to develop's, and develop's assets lack the asserted strings.
- Frontend build `--install` and `generate-package-assets.py --check` ok.
- `merge-tree --write-tree origin/develop HEAD` is clean against `8f67001da0`.
- Swap baselines (`TestSwapForcedLayoutsBrowser` / `TestSessionSwapBrowser`) are unchanged and remain pre-existing.

**Gate stability note:** optedOut boardRailForced ranged 17-28 across calibration and enforced runs (dominated by `memo/rect` and `virtualHydrate` sites in `dashboard-board-gesture.js`), so the owner cap of 26 is at the distribution's edge. Frame-ms under SwiftShader tracks host load: 835 at loadavg 12-16 in run d, 66.6 in run e. Load-aware handling is in `261216-feat-composite-budget-load-aware-frame-ms`.

#### Edition (3128eda842) - 2026-12-17

Post-review round 3 cleared every remaining finding (CB-01 through CB-11, plus M14). The repair commits were:

- `21342c2653`: CB-10, CB-11, and CB-04. Lazy-page settles are measured in the read pass. Forced or promoted explicit loads settle without waiting for a frame. Nested gesture layouts are charged under the gesture loop.
- `7a9bbe6272`: CB-09, CB-01, and CB-05, plus the `rangeApply.promise` post-write-read allowlist key. Warm-up traversals are held to the (3776) checks. History reads are drained after both visits. Renderer coverage must be positive: an attachment that fails differs from a frame that runs in-process.
- `3128eda842`: CB-10 and CB-01. An unmoved first row is held through the board frame. The middle-gap row hold uses `force: false`, and a redundant set is skipped (M14). Per-document tokens plus `abortVerdict` excuse a history abort only when document teardown is proven. B is drained while it is the active document.

The 4-lens `full` sign-off re-review cleared `3128eda842` with 0 Critical and 0 Important findings (`d9767fc6-01-findings.md`).

**Verification at `3128eda842`**

- Enforced gate run h (`ws/exec.locked`, `exclusive: true`, local, no `profile`) passed 243/243 checks. Loadavg was 7.2 before and 11.2 after.
  - boardRailForced was 18/26 in both profiles, all from `dashboard-board-gesture.js`.
  - Opted-in frame-ms was 94.5/300, and max frame 10.7/50.
  - Opted-out idle bottom-bar refit rAF was 1/1.
  - A -> B -> A forced layouts were 121 and 119 against 135.
  - CB-01 lazy history reads had 0 errors and 0 cancelled, both after traversal and after A -> B -> A.
  - Connected DOM peaked at 18403/22000.
  - Renderer nodes beyond connected+ledger reached 66598 against interim 70000.
  - Traversal took 186.6 s against 240 s.
- All four negative controls fail as intended, each run exclusively:
  - no-Playwright `WS_REQUIRE_BROWSER_GATE=1` stops on the missing prerequisite;
  - forced-layout shows pure-scroll hard forced layouts of 20-22 against 0, and A -> B -> A at 141 against 135;
  - dom-leak shows connected DOM of 40598-94358 against 22000;
  - detached-leak shows renderer nodes beyond connected+ledger of 74734-108877 against 70000, and unexplained growth of about 13.2k-13.6k per cycle against 10000.
- Node tests pass: `history_range_click` with `stream-hydrate` 54/54, and `composite-classify` 18/18.
- Go checks pass: `TestFrontendSourceContract`, `TestPostWriteReadContract`, `TestPostWriteReadSchedulerAllowlistIsSymbolScoped`, the testwait/static-guard ratchets, and `TestBoardJSONGoldenParity`.
- `scripts/generate-package-assets.py --check` exit 0.

**Follow-ups, for `261216-feat-composite-budget-load-aware-frame-ms` or the backlog**

- Minor M19 is a coverage gap. A regression test should cover a listener-level abort plus the B-drain (`composite-classify.test.cjs:145`).
- The opted-out visible idle bottom-bar refit rAF check is load-sensitive. It observed 2/1 at loadavg 11-12, in run g and in the detached-leak control.
- The opted-in renderer-beyond-ledger interim ratchet has about 5% headroom (66598/70000).
