---
title: 세션 인플레이스 전환 시 분리된 문서 프레임·옵저버·레일 상태 잔류 누수 수정
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 35223c2e14052269
sage-review-completeness-reviewed: 35223c2e14052269
completed: 2026-12-17
---

# Fix Detached Document Frames, Observers, and Rail-State Retention Leaks Across In-Place Session Swaps

## Background

User-provided Office PC Canary Run #58 measurements (original run artifacts are unavailable in this worktree; not independently remeasured here), post-`b10e2281543a`, produced the third consecutive WATCH result above the 2.0x retention threshold. In Step 3b Case B, a rail-click revisit (`A -> B -> A` on the reused `frame1`, with `CACHE_LIMIT=1` at `agents-plugin-tool/internal/wsdashboard/assets/shell.js:107`) showed aggregate document/frame/node retention across the in-place session swap; exact strong retainers remain to be established by the regression:

| Measurement | Fresh A | Session B | Revisit A | Ratio / Note |
| --- | --- | --- | --- | --- |
| CDP nodes | 58,219 | 73,562 | 132,130 | 2.27x vs #57 1.84x |
| Documents | 6 | 6 | 9 | 1.50x |
| Frames | 4 | 4 | 5 | 1.25x |
| JS heap | 26.66 MiB | 25.88 MiB | 37.22 MiB | 1.40x |

Active `shell=2,276 (1.0x)` and `frame1=10,344 (0.933x)` stayed flat, while roughly 119,510 non-active nodes remained (~44,859 child doc-frame nodes from fresh session A: `shell=2,276`, `frame1=11,084`; plus ~65,780 from session B with `frame1=5,506`). Step 3a 16-hop measured `dom_nodes_max` 217,606 (+51.6% vs #57), `js_heap_max_mb` 139.67 MB (+35.5%), and `tbt_ms` 30,492 ms.

The in-place swap keeps `frame1` and `#bcol` alive (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js:154-180, 208-233`; `dashboard-session-reset.js:85-110, 141-164`). `resetSessionState()` calls only `window.wbPill.off()`, omitting the whiteboard rail, panel-diff, and complete doc-frame/view-owner teardown.

Source-verified lifecycle gaps and candidate retainers in nine hand-authored classic-JS assets (including stream-navigation.js); none is TypeScript-compiled output. Source gaps do not by themselves prove the Canary aggregate cause:

1. **Panel-diff states and observers** — `agents-plugin-tool/internal/wswhiteboard/assets/panel-diff.js:12, 55-74, 171-176, 371-386, 441-495, 515-555`. Module-level `states = new Set()`, the active popover overlay (`hit`/`block`/`pop`), and the `ResizeObserver` / scheduler owners added/reworked in `b10e2281543a` have no `onSessionReset`/`ws-session-reset` hook. `suspend()` binds only `pagehide`/visibility and never fires on an in-place swap. Fix: add reset() to the existing window.wbPanelDiff object, forcing `close(false)`, unconditional `stop` + `states.clear()`, scheduler owner/timer/observer cancellation, and invoke it from `resetSessionDoc()`.
2. **Whiteboard rail state and probing stages** — `agents-plugin-tool/internal/wswhiteboard/assets/rail.js:20-32, 65-76, 134-156, 209-229, 438-459`. `b10e2281543a` added persistent `probing = new Map()` stages appended to the surviving `#bcol` alongside strong references `panelRows`/`stuck`/`panelStuck`; neither `resetSessionDoc()` nor `resetSessionState()` calls `window.wbRail.off()`. Fix: call `window.wbRail.off()` on session reset; `off()` must clear `panelRows.length = 0`, `panelStuck = null`, `stuck = null`, `probing` stages, and `observedLayoutTargets`, and must force `off()` + recreate when `sessionID` changes.
3. **Dashboard rail watchers (defensive ownership cleanup)** — `agents-plugin-tool/internal/wsdashboard/assets/rail.js:1366-1541`, `dashboard-rail-interactions.js:25,61,94`, and `dashboard.tmpl:49,136,158,207`: the shell owns topWatch/botWatch; framed session pages have placeholders. Store observer handles and disconnect on owning-element replacement/rebind or shell disposal, then rebind active shell controls. Do not tear down persistent shell watchers from frame-side session reset. Preserve synchronous botFit and the existing duplicate `.bot-usage-room` guard at rail.js:1483. This is defensive cleanup, not an established per-swap retainer.
4. **Detached doc-frame teardown** — `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:86-141, 354-382` and `dashboard-session-reset.js:85-95`. `resetSessionDoc()` calls `pauseDocFrames(true)` then bare `f.remove()` instead of explicit `unmountFrames`/`unmountFrame` teardown clearing `frameSizes` and mounted-frame references. Fix: use a disposal-specific unmount mode/shared teardown helper without new placeholders, anchor restoration, or mockup tracking during `resetSessionDoc()` before clearing board regions so detached sandboxed `iframe.doc-frame` references are severed synchronously.
5. **Stream-view owner/session maps** — `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js:29, 123-132, 338-409`. `viewKit` `owners`/`sessions` Maps keyed by scroller DOM nodes survive the swap because `#bcol` remains `isConnected` (`sweep()` drops only `!isConnected`). Fix: explicitly dispose/clear the view owner and session state for `#bcol` through stream-navigation.js resetHistory during session reset, preserving delegated WsBoardScroll ownership.
6. **Stale stage fill probes** — `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js:124-160, 186-189` and `stream.js:428-450, 473-476`. The queued write callback at `stream-hydrate.js:184-188` already checks `rollingHosts.get(h) === rec` (no `stopped` symbol exists in `stream*.js`), and `resetRolling()` calls `dropHost` -> `dropFillProbe` (`stream.js:431`, `stream-hydrate.js:124-127`) via `resetHistory()` (`stream-navigation.js:895-896`) from `resetSessionDoc()` (`dashboard-session-reset.js:94`). Fix: retain the existing map-identity stale/reset guard without adding a stopped flag and mark/track component-owned probe boxes before sweeping their orphaned instances appended to `document.body` during `resetRolling()`/`resetSessionDoc()`.

## Decisions

- Session reset/swap must synchronously tear down retained state that survives the reused `frame1`/`#bcol` containers rather than relying on `pagehide`, visibility, `isConnected`, or garbage collection. Specifically:
  - `resetSessionDoc()` invokes `window.wbPanelDiff.reset()` (`close(false)`, unconditional `stop`, `states.clear()`, scheduler owner/timer/observer cancellation), `window.wbRail.off()`, and forced disposal for every old `iframe.doc-frame` via a disposal mode/shared teardown helper (clearing old ownership without placeholders or other new work) before clearing board regions.
  - `wbRail.off()` clears `panelRows.length = 0`, `panelStuck = null`, `stuck = null`, `probing` stages, and `observedLayoutTargets`; a changed `sessionID` forces `off()` + recreate.
  - `botWatch`/`topWatch` cleanup follows shell/element ownership, not frame reset; disconnect on rebind/disposal and rebind persistent controls without changing synchronous botFit or the existing room-node guard.
  - `stream-view` exposes internal viewKit disposal, invoked by stream-navigation.js resetHistory for `#bcol`; preserve delegated WsBoardScroll ownership.
  - `stageFillProbe` write callbacks retain the existing `rollingHosts.get(h) === rec` identity guard (reset deletes the map entry; no new stopped flag), and reset sweeps only marked/tracked component-owned orphan probe boxes from `document.body`.
- Scope is a pure bug fix restoring the existing bounded-residency/session-reset contract in `ai-docs/manuals/frontend-authoring.md`; no policy or compatibility changes.

- (5706) Use `window.wbPanelDiff.reset()` from `resetSessionDoc()` over an event-only reset listener: the existing object supports explicit, testable synchronous teardown before region clearing; no new global symbol.
- (5707) Use forced disposal mode/shared frame teardown over ordinary unmountFrame: reset must bypass eviction exemptions and release every old frame without creating replacement placeholders, restoring anchors, or registering mockup work. Preserve ordinary eviction/hide behavior and saved draft restoration.
- (5708) Retain the existing rolling-host map-identity guard over a new stopped flag: reset already deletes host records and drops probes, making stale callbacks ineligible. Sweep only component-owned orphan probes.
- Rejected: event-only panel-diff teardown, normal-eviction frame exemptions during reset, and a redundant stopped flag, for the reasons in (5706)-(5708). Ordinary placeholder-producing unmount is also rejected for reset disposal.

- (5709) Scope dashboard watcher cleanup to shell element rebind/disposal over frame-side reset: dashboard.tmpl and dashboard-rail-interactions.js establish shell ownership; persistent controls must remain responsive.
- (5710) Extend the production composite accumulation fixture over the synthetic retention collector fixture: only the former performs real A-to-B-to-A swaps. Preserve frozen ceilings and add comparable repeated-revisit assertions specified in Phase 2.
- (5711) Use wbRail.off() followed by recreation on the surviving host over adding a second reset API: off() is terminal for its closure, so verify revival and sticky observers explicitly.
- (5712) Include stream-navigation.js resetHistory in the nine-asset scope and use component-owned disposal/probe markers over document-wide cleanup: resetHistory owns the stream reset boundary; live history containers and delegated scroll ownership must survive.
- (5713) Use exact package/regex verification commands and the existing frontend fast-gate ordering over duplicate whole-package contract runs; frontend-authoring.md section 7 requires an interactive visual check and only filtered remaining parser/post-write tests after npm verify.
- Rejected: frame-side shell watcher disposal, a synthetic-only swap regression, a second wbRail reset API, unmarked history sweeps, and redundant whole frontendcontract reruns, for (5709)-(5713).

- (5714) Add dedicated session-reset-retention.test.cjs VM lifecycle suites in dashboard and whiteboard testdata over scattering the reset-owner assertions across unrelated fixtures: focused ownership checks get direct node --test commands in Phase 1.
- Rejected: scattering the new lifecycle assertions across unrelated fixtures, for (5714).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Required manuals: `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- Follow the bounded-residency contract and session-reset lifecycle in `ai-docs/manuals/frontend-authoring.md`.
- Compatibility: `T0 / no cross-version wire or store change` — internal browser asset lifecycle only.
- Use fast-verify-first frontend verification policy.
- Tests must follow unified wait criteria in `testing.md`/`frontend-authoring.md`: no per-test timeout literals or fixed `waitForTimeout` sleeps; no unfiltered `go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard`.

## Prior Decisions

- 025ee64dab (2026-12-17, commit): "Sampling live height while the board publishes restored segments forces layout after each insertion." — bearing: constrains
- 261116-bug-ws-dashboard-hidden-cached-page-cost (2026-11-16, Result (257e52c8d)): "Updated Settings browser expectations from hidden-frame retention to stored draft restoration, fresh-session settings delivery and detached old frames." — bearing: supports
- f1fdc794b9 (2026-12-10, commit): "Reuse the existing frame bridge with placeholder-owned ordinary mockup state so srcdoc sizing remains unchanged and removed DOM can be collected." — bearing: supports
- 1f0a984928 (2026-12-17, commit): "Each sandboxed document already ships the layout scheduler. Waiting for browser layout before reading anchors avoids flushing newly inserted comparison markup." — bearing: constrains
- 3c8fdf4552 (2026-12-17, commit): "T0 frontend-only change with no scheduler, protocol or persisted data changes." — bearing: supports
- c77af92cbb (2026-12-17, commit): "Keep the synchronous WsRail.botFit contract and idle attribution. T0 asset-only behavior with no wire or store changes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names nine classic-JS assets under agents-plugin-tool/internal/wsdashboard/assets and wswhiteboard/assets plus tests |
| scope.surface | internal | browser asset lifecycle under agents-plugin-tool/internal/wsdashboard/assets and wswhiteboard/assets |
| scope.new_public_symbol | no | existing window.wbPanelDiff object at panel-diff.js:528 receives reset(); no new global or public API |
| scope.new_type_contract | no | classic-JS assets; no TypeScript type or signature named |
| scope.test_surface | new-files | two new testdata/session-reset-retention.test.cjs suites within existing dashboard/whiteboard Node harnesses, plus extension of existing composite-budget.browser.cjs |
| complexity.reuse_points | confirmed | dashboard-frames.js unmountFrames/unmountFrame, wbRail.off, wbHistory.reset, stageFillProbe/dropFillProbe |
| complexity.side_effect_risk | moderate | session-reset teardown spans nine classic-JS assets and shared frame/board lifecycles |
| risk.correctness | moderate | teardown ordering and observer/scheduler cancellation across reused frame1 and #bcol |
| risk.fit | low | restores existing bounded-residency session-reset contract; T0 asset-only |
| risk.test | moderate | six retainers require unit/Node coverage plus targeted CDP A-to-B-to-A retention assertion |
| risk.security_or_contract | low | internal browser asset lifecycle only; T0 no wire or store change; sandbox unchanged |

## Phases

### Phase 1: Session-reset teardown wiring

Wire synchronous teardown for the outgoing session before BoardViewport/region clearing, preserving ordinary eviction, hide behavior, saved drafts, and incoming-session startup:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-reset.js`: call guarded window.wbPanelDiff.reset(), wbRail.off(), disposal-specific old-frame teardown, and wbHistory.reset() before board regions are cleared. Do not use frame reset to disconnect shell-owned topWatch/botWatch.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js`: introduce a forced disposal mode/shared teardown helper for every old iframe.doc-frame; retire bare frame removal in resetSessionDoc. Release frame indexes, sizes, scheduled mounts and references without creating placeholders, anchor restoration or mockup registration. Preserve ordinary unmountFrame/unmountFrames eviction and pauseDocFrames hide behavior.
- `agents-plugin-tool/internal/wswhiteboard/assets/panel-diff.js`: add reset() to existing window.wbPanelDiff, called from resetSessionDoc; close(false), stop all states unconditionally, clear states, and cancel scheduler owners/timers/observers.
- `agents-plugin-tool/internal/wswhiteboard/assets/rail.js`: wbRail.off() clears panelRows, panelStuck, stuck, probing stages and observedLayoutTargets. A changed sessionID disposes the old closure and recreates the rail on surviving #bcol; verify incoming initialization, because off() is terminal and clears refresh.
- `agents-plugin-tool/internal/wsdashboard/assets/rail.js`: retain per-element watcher handles, disconnect prior handles on rebind/owner disposal, and rebind persistent shell controls. Preserve synchronous botFit and existing duplicate .bot-usage-room guard. Classify this as defensive rebind cleanup unless a strong retaining path is demonstrated.
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js` and `stream-navigation.js`: expose internal viewKit disposal for owners/sessions keyed by #bcol and invoke it through resetHistory, preserving delegated WsBoardScroll ownership.
- `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js` and `stream.js`: preserve rollingHosts.get(h) === rec stale-callback rejection; reset deletes records and drops known probes. Mark or track owned probe boxes and sweep only their orphaned instances from document.body. Never remove live .history-live containers by class alone.

Verification boundary: add focused suites at `internal/wsdashboard/testdata/session-reset-retention.test.cjs` and `internal/wswhiteboard/testdata/session-reset-retention.test.cjs`. From agents-plugin-tool run `node --test internal/wsdashboard/testdata/session-reset-retention.test.cjs internal/wswhiteboard/testdata/session-reset-retention.test.cjs` for each changed owner; use inherited wait-helper defaults. Assert repeat-reset idempotence, zero outgoing observer/scheduler/probe/frame references, no new placeholder work during frame disposal, persistent shell fitting after reset/rebind, and incoming wbRail recreation with working sticky offsets/observers after A-to-B-to-A. Phase 1 is complete when these deterministic checks pass; Phase 2 adds the production CDP outcome.

### Result (9202e7c2bb) - 2026-12-17

- Wired synchronous teardown before viewport clearing and verified reinitialization on the same board column. Forced frame disposal includes frames captured before cards detach. Shell strip observers follow element replacement and page lifecycle independently of the framed session.
- With lead approval, extended cancellation into two adjacent assets. `dashboard-board-staging.js` owns the fallback timer and nested paint callbacks that captured pending graft frames. `dashboard-frame-cap.js` drops paused placeholders before ledger release can schedule another mount and cancels outstanding writes. T0 browser-only change. No wire, persisted data or sandbox change.
- Confirmed reference paths include the pending graft callbacks, panel state set and body alias, sticky rail closure, and view owner and subscription maps. These are code and VM observations. The unavailable Office Canary run cannot establish which path accounted for its measured growth.
- From `agents-plugin-tool`, `node --test internal/wsdashboard/testdata/session-reset-retention.test.cjs internal/wswhiteboard/testdata/session-reset-retention.test.cjs` passed 13/13 with zero warnings or skips, also passing separately (6 and 7). Five in-memory omissions each failed the expected assertion. The assembled stream and other changed scripts passed syntax checks. Existing focused checks passed 160 dashboard and 107 whiteboard cases. Both new suites are standalone VM tests with no Go wrapper.
- Broader exploratory globs exposed four unrelated failures in unchanged inputs. The terminal VM in `session-cache-frames.test.cjs` lacks `missingSeq`, and three CSS assertions in `rail-worktree-{header,toggle}.test.cjs` expect different flex or margin values. The affected frame case passes in isolation. No warnings. Build, generation, visual and production browser measurements belong to Phase 2.
- Full correctness, fit, test and performance review covered `9812df18256335915620e464ff60812dd0a30d19..9202e7c2bb88149ea1e22c3a4463a11e36dfab79`. No Critical or Important findings. Minor fit notes concern deferring initial top-strip fitting on replacement and sharing the mount cancellation lines between hide and disposal.

### Phase 2: Regression tests and verification

Depends on Phase 1. Extend `internal/wsdashboard/composite_budget_browser_test.go` / `testdata/composite-budget.browser.cjs`, via TestCompositeAccumulationBudgetBrowser, for actual rail-click A-to-B-to-A swaps reusing frame1/#bcol with CACHE_LIMIT=1. TestCompositeRetentionBrowser / composite-retention.browser.cjs is a synthetic collector microfixture and is not acceptance evidence for this bug.

- Use fixed fixture data and equal active-A residency for baseline and return samples. After the existing warm-up/settle and full renderer GC, record baseline and at least three A-to-B-to-A revisits; collect Memory.getDOMCounters across renderer targets using the existing process de-duplication and sandbox defaults. Record Nodes, Documents, Frames and unexplained nodes per sample plus deployed source identity.
- Each comparable return must have Documents and Frames no higher than baseline, total Nodes strictly below the already-reported 2.0x WATCH boundary, detached body DOM = 0 after settle, and unexplained nodes/growth within existing frozen composite-budget.json caps (currently 12200 nodes / 650 adjacent-cycle growth). Preserve all existing connected plateau, doc-frame, forced-layout, transition-zero, draft/selection/anchor and quiescence assertions; do not raise or recalibrate ceilings to pass. An injected retained old frame/observer must fail the regression. These are measured acceptance requirements, not claims the current fixture already satisfies them.
- Record evidence of the actual strong reference paths before attributing the Canary aggregate to any candidate. Restore/verify sticky offsets and observers on the incoming rail after every revisit.
- Execute from `agents-plugin-tool/` using the configured build/test lock profile and incremental sync. Run fast gates first: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, then mandatory `python3 scripts/generate-package-assets.py`. npm verify already runs source/wait contracts; run only remaining parser/post-write checks when applicable: `go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract`.
- Fast untagged regression targets: `go test -count=1 -run '^Test(FrameCapClient|RailForgetHoldContracts|FrontendViewportFirstSwitchContracts|FrontendHistoryBoundedContracts|FrontendRailLayoutContracts|SwitchHotfixClient)$' ./internal/wsdashboard` and `go test -count=1 -run '^Test(RailLayoutReadsBeforeWrites|HistoryResidencyRollingUnderNode)$' ./internal/wswhiteboard`. Include any newly added lifecycle suite in the Node manifest if Go-wrapped.
- Before heavy browser verification, perform the interactive live-source visual check required by live-ui-workflow.md; compare A and returned A for preserved board/rail layout and interaction. No approved visual mockup is supplied or required for this behavior-preserving bug fix.
- Production acceptance command, with Playwright configured: `WS_REQUIRE_BROWSER_GATE=1 go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard`, under an exclusive lock per frontend-authoring.md. Missing browser prerequisites must fail, not skip.
- Additional targeted coverage: `go test -tags browser -count=1 -timeout 20m -run '^Test(BoardFrameBands|BoardFrameGraftStaysPut|BoardFramesMountLazily|BoardFrameHeightsBatch|BoardFramesMountPaced)$' ./internal/wsdashboard` and `go test -tags browser -count=1 -timeout 20m -run '^TestPanelDiffBrowser$' ./internal/wswhiteboard`. Never run unfiltered per-ticket browser sweeps.
- Record commands, measured values, deployed identity, visual evidence and any omitted suites in Result. No production implementation, runtime verification, or Canary rerun occurs during ticket promotion.

### Result (e58f75caf8) - 2026-12-17

The production rail-click fixture follows outgoing frame hosts and bodies through weak references on the reused session document and board column. It sums post-GC nodes, documents and Performance Frames across renderer isolates. The original transition, draft, selection, anchor, quiescence and forced-layout checks and all frozen limits remain in force.

On `91ddab080a` the first A after traversal had 10 mounted topics and 21 entries. Every later A in both profiles added topic 10 and entries e771 and e774. One fixed extra A → B → A round trip now warms the baseline with release checks active. All four compared samples in each profile had identical active residency (11 topics, 23 entries). Sticky offsets followed mutation, resize and restoration at 56, 59, 62 and 56 px.

| Profile, warm A then returns 1–3 | Nodes | Documents | Frames | Connected | Unexplained | Adjacent growth |
| --- | --- | --- | --- | --- | --- | --- |
| Opted out | 12129, 12136, 12136, 12138 | 6 each | 4 each | 5491 each | 6638, 6645, 6645, 6647 | +7, 0, +2 |
| Opted in | 12492, 12491, 12490, 12493 | 8 each | 6 each | 5685 each | 6807, 6806, 6805, 6808 | -1, -1, +3 |

All 423 checks passed. Maximum node ratio was below 1.00075×. Each profile tracked eight outgoing frames and 258 body nodes by the final sample with zero survivors, zero detached ledger nodes and zero transitions. An injected observer held in the fixture leak array closed over an outgoing A frame. All six returns detected that one frame while aggregate limits still passed. This establishes detection of a known retainer. No Office Canary attribution or rerun.

Both runs used clean `e58f75caf8deac0e0653c318cc2a596cdb7ad264`, embedded assets, Darwin 25.6.0 arm64 M3 Max and Chromium 159.0.8154.6. SHA-256 of the passing report's 19-entry asset identity map using Python `json.dumps(assets, sort_keys=True)` was `ddf7e44d91f257ec2b06a89f3d3401b0d8c7f13d041bc0f703cc5f617fc83e3e`.

Verification from `agents-plugin-tool` used local locks with no remote profile configured. Only the composite invocations used exclusive locks.

- `node frontend/build.mjs --install` succeeded with one existing size advisory for remote-chat.mjs. `npm run --prefix frontend verify` passed typechecks, 6,822 tests, source and wait contracts with six optional skips and zero test warnings. Earlier source violations were fixed by reusing existing frame requests for two cancellable paints and giving paused-placeholder writes a scheduler owner. No allowlist changes. Both lifecycle suites passed again (13/13).
- `python3 scripts/generate-package-assets.py` and `--check` passed. The Phase 2 parser/post-write and whiteboard commands above passed (six and two tests). The untagged dashboard command matched no tests. Repeating it with the required `-tags browser` passed all six. The final fixture-only warmup edit passed `node --check internal/wsdashboard/testdata/composite-budget.browser.cjs`, `node --test internal/wsdashboard/testdata/composite-classify.test.cjs` (31/31), asset parity and `TestJSTestwaitRatchet`.
- Before heavy verification, an isolated Go overlay served worktree assets via wsdevassets and Playwright clicked A to B to A, resized and scrolled without page errors. Compared A2.png vs A.png in `/private/tmp/session-swap-check.1FmwVB/` — matching rail layout, 798 × 914 board and 56 px sticky offset. The return scrolled 9 px and the open badge showed 2 instead of 1. Production checks separately verified the reading anchor and open asks.
- The exact filtered board-frame and panel-diff browser commands above passed (five and one). `TestIdeShellPhase2BottomBarJS` and `TestBoardSnapDeckP3Browser` passed. Exploratory snap-deck 0512 and P4 failed at eight locations, all reproduced with original assets from `9812df1825` via a temporary Node read override.
- `WS_REQUIRE_BROWSER_GATE=1 go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` passed with Playwright configured. Repeating with `WS_COMPOSITE_INJECT=swap-retained-frame` exited 1 with exactly the six expected failures. Local reports are warm.json and negative.json alongside the temporary captures. No unfiltered browser sweeps.

Full correctness, fit, test and performance review covered `9812df18256335915620e464ff60812dd0a30d19..e58f75caf8deac0e0653c318cc2a596cdb7ad264`. No Critical or Important findings. Fit repeated the two optional Phase 1 notes on deferring the replacement strip fit and factoring shared mount cancellation.
