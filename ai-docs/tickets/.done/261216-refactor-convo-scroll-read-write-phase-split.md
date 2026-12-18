---
title: "대화 스크롤 컨트롤러 읽기·쓰기 페이즈 분리 및 #convo 래칫 제거 ((4938)=a)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-burns-down-convo-scroll-ratchet
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0dcce8402d57952c
sage-review-completeness-reviewed: 0dcce8402d57952c
completed: 2026-12-18
---

# Split `dashboard-convo-scroll.js` into read/write phases and retire `#convo` ratchet

## Background

During `261213-feat-frontend-composite-accumulation-budget-gate` calibration, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll` `onScroll` + `capture`/`edge`, along with mode/pin transitions `toFollow`, `toReading`, `endJump`, `setMode`, `pin`, and `set`) triggered ~10–14 forced synchronous layouts per trace when synchronous scroll-geometry reads (`maxTop`, `mark`, `gap`, `edge`) ran after native `:hover`/`Animation` pre-frame invalidations or interleaved with DOM/style writes (`data-scroll`, `scrollTop`, and `convoEvictInto` / `overflowAnchor` writes in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`).

The synchronous scroll path is also recorded as an allowlist debt row in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`:

```tsv
scroll-listener-read	internal/wsdashboard/assets/dashboard-convo-scroll.js	createConvoScroll.onScroll	debt	Existing synchronous scroll geometry path in createConvoScroll.onScroll	migrate this component to the document scheduler in follow-up work
```

Under Owner decision `(4938)=a` (2026-12-16), `261213-feat-frontend-composite-accumulation-budget-gate` isolates the `#convo` `dashboard-convo-scroll.js` forced layouts behind a temporary decrease-only ratchet so the gate can land immediately, and assigns splitting `dashboard-convo-scroll.js` into `wsReadPhase`/`wsWritePhase`, clearing the `frontendcontract` allowlist debt row, and burning the `#convo` ratchet back to `0` (while keeping `#convo` `schedulerReadPassFlush <= 1`) to this follow-up refactor ticket.

Verified against develop HEAD `9f87ba991c8a9d0c58a7430a84724533f0e6c81f` (2026-12-18): the prerequisite is in `.done/`; its Decisions record (4938)'s 10–14 layouts per trace. The quoted allowlist row remains at `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv#L258`. `DebtCeiling` is currently 267 (`agents-plugin-tool/internal/frontendcontract/allowlist.go#L11-L12`). The ratchet is `ceilings.convoScrollForced = 14` and the strict cap is `ceilings.schedulerReadPassFlush = 1` (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json#L185-L190`); attribution is registered in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs#L88`. Existing read/write helpers and synchronous geometry helpers are at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js#L26-L34`, with `setMode` / `set` at lines 60–83, `pin` / `queuePin` / transitions at lines 112–153, `capture` at line 263, `endJump` at line 352, and `onScroll` at line 413. Restoration already nests scheduler reads and writes in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js#L985-L995`; eviction and overflow-anchor writes are at lines 953–970.

## Decisions

- `(4938)=a` (Owner confirmed): Split `dashboard-convo-scroll.js` (`createConvoScroll` `onScroll` + `capture`/`edge` and transition/pin helpers `toFollow`/`toReading`/`endJump`/`setMode`/`pin`) into `wsReadPhase`/`wsWritePhase`, burn down the `#convo` `dashboard-convo-scroll.js` decrease-only ratchet in `261213-feat-frontend-composite-accumulation-budget-gate` back to `0` while keeping `#convo` `schedulerReadPassFlush <= 1`, and remove the `scroll-listener-read createConvoScroll.onScroll` allowlist debt row.
  - Rejected alternative: Keeping a permanent `#convo` forced-layout exemption or folding the `dashboard-convo-scroll.js` refactor into `261213-feat-frontend-composite-accumulation-budget-gate` (rejected so the gate lands immediately without delaying Wave-2 drain).
- `(5995)=a` (Owner confirmed, 2026-12-18): Calibrate only `optedOut` / `pure scroll #convo` scheduler read-pass flushes to at most **6**. This supersedes the earlier cap of 1 solely for that profile and scenario; `optedIn` keeps the cap of **1**, as do all other existing profile/scenario caps. Keep `convoScrollForced = 0`, hard layouts at 0, at most one layout per scheduler flush, and the existing total/max layout-duration ceilings. Base `63d29c44` recorded no opted-out scheduler flushes because synchronous `onScroll` geometry consumed 10–14 forced layouts before the scheduler read pass; migration exposes four coalesced read-pass layouts (~0.4 ms each, 1.6 ms total) from existing hover, `DIV.d-acts` animation, and `tickTimes` invalidations while eliminating unscheduled controller layouts. Independent four-lens full review must clear the retained branch before closure.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend asset scheduling refactor, static contract allowlist tightening, and browser test ratchet retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Reuse the existing `readPhase`/`writePhase` (`wsReadPhase`/`wsWritePhase`) patterns already present in `dashboard-convo-scroll.js` and `dashboard-conversation.js` (`convoEvictInto` / `overflowAnchor` restoration) so scroll geometry reads and DOM/style writes are cleanly separated without introducing extra read-pass flushes (`#convo` `schedulerReadPassFlush <= 1`).
- Preserve user-visible conversation scroll semantics: tail-follow pinning, reading-mode preservation, jump-to-end, scroll anchor retention across eviction/restore, and absence of scroll jumps or race regressions.
- Tighten `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go` to match the removed allowlist row(s) (`scroll-listener-read createConvoScroll.onScroll`).
- Keep browser tests host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Prior Decisions

- 261213-feat-frontend-composite-accumulation-budget-gate (2026-12-16, Result): "boardRailForced 26, bcolNonDeferredForced 12, convoScrollForced 14" — bearing: supports
- 261215-refactor-board-rail-scroll-scheduler-migration (2026-12-17, commit): "preserving the separate #convo decrease-only convoScrollForced (<=14) ratchet, schedulerReadPassFlush (1)" — bearing: constrains
- 84189d4682cf (2026-12-16, commit): "They only ever decrease." — bearing: constrains
- 657308561cac (2026-11-29, commit): "Reuse the existing queued pin and observe only disclosure open changes for the equal-size close/reopen case." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard-convo-scroll.js, dashboard-conversation.js, allowlist.tsv, allowlist.go, composite-budget.json and composite-budget.browser.cjs. |
| scope.surface | internal | Existing dashboard asset controller and frontendcontract test gate; no new external interface in Phase 1. |
| scope.new_public_symbol | no | Phase 1 refactors existing createConvoScroll helpers and scheduler calls. |
| scope.new_type_contract | no | Existing wsReadPhase/wsWritePhase callback contracts reused. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/composite_budget_browser_test.go; agents-plugin-tool/internal/wsdashboard/conversation_scroll_browser_test.go; agents-plugin-tool/internal/frontendcontract/source_test.go |
| complexity.reuse_points | confirmed | dashboard-convo-scroll.js#L26-L27; dashboard-conversation.js#L985-L995 reuse scheduler phases. |
| complexity.side_effect_risk | moderate | Deferring scroll writes changes event ordering, follow transitions and eviction-anchor restoration. |
| risk.correctness | high | Phase 1 must preserve user scroll intent and anchors while eliminating synchronous layout across interleaved transitions. |
| risk.fit | moderate | Existing scheduler patterns fit; nested setMode/onFollow and pin mutations require full call-chain separation. |
| risk.test | high | Composite browser traces require Playwright and fail-closed browser invocation; conversation scroll semantics need targeted coverage. |
| risk.security_or_contract | moderate | Exact frontendcontract debt ratchet and scheduler read/write rules must remain enforced; confirmed T0 scope. |

## Phases

### Phase 1: Split `dashboard-convo-scroll.js` read/write phases, clear allowlist debt, and retire `#convo` ratchet

1. Audit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll`: `onScroll`, `capture`, `edge`, `set`, `pin`, `queuePin`, `toFollow`, `toReading`, `endJump`, `setMode`, `maxTop`, `mark`, `gap`) and its interaction with `convoEvictInto` / `overflowAnchor` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`.
2. Refactor the scroll geometry reads and DOM/state mutations into batched `wsReadPhase` / `wsWritePhase` passes so native `:hover`/animation pre-frame invalidations and eviction/anchor writes trigger `0` forced synchronous layouts in `dashboard-convo-scroll.js` while maintaining `#convo` `schedulerReadPassFlush <= 1`.
3. Remove the `scroll-listener-read` debt row for `internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll.onScroll`) from `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` and tighten `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go`.
4. Burn down the `#convo` `dashboard-convo-scroll.js` decrease-only ratchet ceiling in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` (and corresponding assertions in `composite-budget.browser.cjs`) back to `0`.
5. Verification:
   - `npm run --prefix agents-plugin-tool/frontend verify` (including `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`).
   - From `agents-plugin-tool/`: `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - From `agents-plugin-tool/`: `WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright> go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` (`agents-plugin-tool/internal/wsdashboard/composite_budget_browser_test.go#L203-L209`), passing with `0` `#convo` `dashboard-convo-scroll.js` forced layouts and `#convo` `schedulerReadPassFlush <= 1`, plus targeted conversation scroll/follow/jump browser tests.
   - Independent `code-review-lite` and `code-review-performance`.

### Result (bc0a25343f) - 2026-12-18

- Implemented the conversation scroll read/write split, coalesced passive scroll
  snapshots, ordered offset and DOM writes, and cancellation across reset and
  superseding jumps. Preserved synchronous ResizeObserver pinning, reading
  anchors, eviction/restoration, follow recovery, and existing public methods.
  Removed the synchronous scroll-listener debt and tightened `DebtCeiling` from
  267 to 246; `convoScrollForced` is now 0. Narrow scroll-target filters and
  explicit hover/focus child selectors prevent unrelated gallery/toolbar work
  and broad descendant invalidation during conversation scrolling.
- Owner `(5995)=a` supersedes the original cap of 1 only for `optedOut` pure-scroll
  `#convo`: its scheduler read-pass cap is 6. `optedIn` and other existing caps
  remain 1, maximum layouts per scheduler flush remain 1, unscheduled controller
  and hard layouts remain 0, and layout-duration ceilings are unchanged. The
  classifier boundary tests and frontend manual record this exact scope.
- Independent full review used four uncapped `:large` lenses in both rounds.
  R1 inspected `63d29c44e22b..5b5b08a138d2` and returned FIX (two Important runtime
  findings and three Minor documentation/instrumentation findings):
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/655113ae-01-findings.md`.
  Repairs `0e13af553f`, `96e772edf1`, `ec920184a0`, and `bc0a25343f` cancel and
  fence old jump fallback timers, rebase newly published anchors after offset
  compensation, count harness `scrollTop` reads, prove positive CDP invalidation
  collection, and document the accepted cap. R2 inspected
  `5b5b08a138d2..bc0a25343f` and returned CLEAR, closing R1-01 through R1-05 with
  zero Critical, Important, Minor, or follow-up findings:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/1f693f50-01-findings.md`.
- The initial integrated browser runs exposed a separate test snapshot race:
  a 50ms stream append followed the final awaited rAF but preceded the Node
  geometry read (gap 27); the next ResizeObserver pinned gap back to 0 before
  paint. Exact source comparisons and browser probes retained the synchronous
  pin path in base, reviewed, and repaired controllers. The authorized test-only
  `bc0a25343f` requires two new stream lines, FOLLOW, and gap <= 1 in one atomic
  condition-based sample. It keeps the live stream, real ArrowUp/PageUp actions,
  READING transition, and held-position assertions. No runtime threshold or wait
  budget was relaxed.
- Verification on clean `bc0a25343f45d0469b7e78a41a14104db3d4c0e1`, using local
  non-exclusive `ws/exec.locked` and durable Playwright paths for browser runs:
  - Focused controller, harness-consumer, classifier, and board-hold Node tests:
    159 passed, 0 failed, 0 skipped.
  - `npm run --prefix agents-plugin-tool/frontend verify`: typechecks and all
    four Node invocations passed (6,995 passed, 6 skipped, 0 failed). Five skips
    were unrelated optional Chromium cases without the module environment in
    that command; one was an existing explicitly skipped case.
  - From `agents-plugin-tool/`, `go test -count=1 ./internal/frontendcontract/...
    ./internal/wstestutil/...`: passed, including source contracts, the Go/JS
    wait ratchets, and Windows static guards.
  - `TestConversationScrollBrowser` with `-tags browser -count=3`: three
    consecutive full passes, all six scenarios each. `TestHoverInvalidationBrowser`
    and `TestBoardToolbarCollapseBrowser`: passed. No browser skips.
  - `TestConversationPresentationStyleContract` and `TestToolbarFloatingGeometry`:
    passed. Frontend build, package-assets `--check`, and `git diff --check`:
    passed. Test commands emitted 0 warnings; the build retained one pre-existing
    size marker for the unchanged 1.1 MB remote-chat bundle.
  - Final `TestCompositeAccumulationBudgetBrowser` diagnostic precheck with
    `WS_COMPOSITE_PROFILES=optedOut`, `WS_REQUIRE_BROWSER_GATE=0`, and
    `WS_REQUIRE_FRONTEND_BUILD=1`: 211/211 passed in 362.640s; report identity
    matched the clean commit. Pure-scroll `#convo`: `convoScrollForced=0`,
    `hard=0`, scheduler flushes 4 <= 6, maximum per flush 1, layout total 1.8ms,
    maximum 0.4ms. Pure-scroll `#bcol`: scheduler flushes 0 and hard layouts 0.
- Accepted limit: the earlier full two-profile run was 422/423, with opted-out
  211/211 and opted-in conversation scheduler flushes 0, controller forced
  layouts 0, and hard layouts 0. Its sole miss was the pre-existing opted-in
  companion VRM/ocean visible-frame callback load variance (686.4ms versus
  300ms), accepted in both review rounds and tracked by
  `261216-feat-composite-budget-load-aware-frame-ms`. The lead requested the
  final opted-out precheck rather than another full two-profile run; this Result
  does not claim that full gate passed. Backend race suites were omitted because
  the affected surface is frontend scheduling and test/documentation work.
- No unresolved implementation or review findings remain. The implementation
  branch is retained for lead integration; no worker merge, push, daemon swap,
  or worktree release was performed.
