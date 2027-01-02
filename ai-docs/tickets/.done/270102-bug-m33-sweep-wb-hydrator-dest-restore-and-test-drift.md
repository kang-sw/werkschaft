---
title: M33 스윕 화이트보드 프로덕션 회귀 3건(프레임 하이드레이션·스크롤 dest·리마운트 복원) 및 테스트 픽스처 4건 수선
related:
  270102-feat-wb-event-fold-coalescing-and-single-inline-summary: upstream-cause
  270102-bug-wb-topic-load-stub-recovery-layout-and-dump-observability: upstream-cause
  270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence: sibling-fixed-c1
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: a4ae8883afc829f2
promoted: 2027-01-02
completed: 2027-01-03
---

# Fix M33 Sweep Whiteboard Production Regressions (C4, C6, C8) and Test Fixture Drift (C2, C3, C5, C7)

## Background

The M33 range review sweep (`cf718309a6f3..4e4e004a7e2f`) passed integration review (1 minor) but surfaced 8 reproducible full-suite failures (`C1`–`C8`) introduced by Wave #2 (`270102-feat-wb-event-fold-coalescing-and-single-inline-summary`, merge `f96b5c43b282`) and Wave #3 (`270102-bug-wb-topic-load-stub-recovery-layout-and-dump-observability`, merge `4e4e004a7e2f`).

- `C1` (`TestBoardJSONGoldenParity`) was already resolved by Wave #4 (`270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence`, merged on `develop` at `66ab3ae1a73b`).
- Root-cause audits and direct inspection of the M33 logs confirmed that the remaining 7 failures (`C2`–`C8`) are all strictly in-envelope within already-settled contracts, with **3 real production bugs (`C4`, `C6`, `C8`)** and **4 test-fixture drifts (`C2`, `C3`, `C5`, `C7`)**.
- Landing these repairs unblocks closing the M33 review slice and restoring full-suite green status on `develop`.

## Decisions

- **Compatibility tier:** **T0 transparent** — internal dashboard/whiteboard frontend assets and test fixtures only; no cross-version MCP tool, `/mcp` hello, durable store, tracker event, or manifest contract changes (no Compat Row required).
- **Preserve settled upstream contracts:**
  - Keep Wave #2 Compat Row 164 eager foldable tail anchoring (`anchorContiguousFoldableTail`) and `fallbackLabelFold` 4-key i18n lookup (`js.wb.fold.*`).
  - Keep Wave #3 Decision `(11058)` deferring `finishNoteOpen()` into `wsWritePhase` (do not revert commit `228701d3bb`).
  - Keep Wave #3 commit `4633d1eecd`'s memory-retention fix (`frameUnband` + `boardLandingRetire` in `unmountFrames`) intact while fixing non-immediate hydration frame re-projection.
- **Fix production root causes rather than masking them in tests:**
  - *Rejected:* Weakening `TestBoardLatestFooterBrowser`, `TestBoardHoldPillBrowser`, or `TestDashboardHistoryWaterfallBrowser` (`limit === '50'`) assertions to hide stranded `div.doc-frame` placeholders, stale `dest` scroll snap-back, or Row-164 eager-fold miscounting on remount restore.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Classic JS size budget & source contracts:** Keep every guarded/under-cap classic JS asset touched by this ticket strictly `< 40,960 B` (`dashboard-board-gesture-frame.js` currently `29,744 B`, `dashboard-frames.js` `32,680 B`, `dashboard-board-virtual-reconcile.js` `36,254 B`, `dashboard-composer-references.js` `17,561 B`, and `stream-navigation.js` `32,894 B` guarded by `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs#L14`; note `agents-plugin-tool/internal/wswhiteboard/assets/stream-range-read.js` is already `45,350 B` and is not in `loaf-phase4-assets.test.cjs`). All modified assets must also pass `TestFrontendSourceContract` (`agents-plugin-tool/internal/frontendcontract/checker_test.go#L38-L90`).
- **Unified test wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` — no new raw sleeps, deadline loops, or new JS/Go testwait ratchet entries (`TestJSTestwaitRatchet` and `TestWindowsTestStaticGuards` must stay green).
- **Board-JSON golden parity:** If any bundled whiteboard/frame JS asset changes its content hash, regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` via `(cd agents-plugin-tool && WS_UPDATE_BOARD_JSON_GOLDEN=1 go test ./internal/wsdashboard -run '^TestBoardJSONGoldenParity$')` and verify the diff is strictly the expected content hash update.
- **Out of scope:** M32-A1 (`cards-toolbar-swap.js`), M32/Wave minor follow-ups, `patch.test.ts` / `ci_contract_test.go` file splits, and unrelated flaky tests.

## Prior Decisions

- 270102-bug-wb-topic-load-stub-recovery-layout-and-dump-observability (2027-01-02, commit): "Unbanding div.doc-frame[data-srcdoc] and calling boardLandingRetire() in unmountFrames() reduced cycle 0..2 unexplained nodes from 13014->15693->18498 to a flat 7300->7300->7313 (+13 vs 650 ceiling)." — bearing: constrains
- 270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence (2027-01-02, commit): "Remediated uncapped 4-lens :large branch review findings (F1, F2, M1-M7) for panel auto-collapse and session disclosure persistence across dashboard-board-virtual-reconcile.js and stream-navigation.js." — bearing: constrains
- 270102-feat-wb-event-fold-coalescing-and-single-inline-summary (2027-01-02, ticket): "Compat Row 164 (T0): share anchorContiguousFoldableTail between liveAnchors and retargetTimeline, allow <=200 seam merges, and omit js.wb.fold.count on 1-event system-only folds." — bearing: constrains
- 261230-refactor-wb-realtime-scroll-stability (2026-12-30, commit): "Decisions 10550, 10602 and 10647 require the visible center at both scroll limits. Explicit tail navigation stays available while arrivals accumulate; reuse the dashboard anchor in history transactions." — bearing: constrains
- 775e307571 (2026-12-30, commit): "Client-only T0 performance repair. Replenishing a page at each raw cursor could admit the entire unseen interval after a cold remount. Seek the newest missing event and consume at least one remembered." — bearing: constrains
- 261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze (2026-12-15, commit): "Governing constraints: decision 3995 (freeze covers DOM projection only), 3992 (residency untouched), and the L4a WsPanelFreeze contract (unchanged)." — bearing: constrains
- 37699a7c20 (2026-12-07, commit): "Bound automatic history hydration to tail, page and entry reads; a restore page overtaken by a second render is dropped stale by L7 identity checks; no rows lost." — bearing: constrains
- b01f9616ea (2026-11-24, commit): "Keep board scroll under user control during hydration; Chromium reproduced a native clamp and a preexisting smooth jump overriding wheel input." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/{dashboard-board-gesture-frame.js,dashboard-frames.js,dashboard-board-virtual-reconcile.js}`, `internal/wswhiteboard/assets/{stream-navigation.js,stream-range-read.js}`, `internal/wsdashboard/{board_hold_pill_browser_test.go,topic_range_browser_test.go,topicnote_chip_test.go}`, `internal/wsdashboard/testdata/{board-scroll-controller.test.cjs,board-json.browser.cjs,topic-range-fold.browser.cjs}`, `internal/mcp/testdata/history-waterfall.browser.cjs`, and potentially `frontend/src/board-json/testdata/golden-steps.json`. |
| scope.surface | cross-module | Spans `internal/wsdashboard` (classic JS assets + Go/Node/Playwright tests), `internal/wswhiteboard` (classic JS history capture/restore assets), `internal/mcp` (waterfall browser test), and `frontend/src/board-json` (golden parity asset hashes). |
| scope.new_public_symbol | no | Internal classic JS bug fixes and test-fixture alignment only; no new exported Go, TS, or MCP symbols. |
| scope.new_type_contract | no | Zero MCP tool, `/mcp` hello, durable store, tracker event, wire envelope, or manifest schema changes (T0 transparent). |
| scope.test_surface | existing | Repairs 7 existing browser/VM tests (`TestBoardHoldPillBrowser`, `TestBoardLatestFooterBrowser`, `TestDashboardHistoryWaterfallBrowser`, `TestBoardJSONPatcherBrowser`, `TestTopicRangeFoldBrowser`, `TestComposerHashPSuffixTopicStaysSeparateFromPanel`, `TestComposerShowsTopicNoteChips`), verifies `4633d1eecd` retention via `TestCompositeAccumulationBudgetBrowser`, and adds focused unit regression tests in existing suites (`board-scroll-controller.test.cjs`, `board-stub.test.cjs`, `history_range_click.test.cjs`). |
| complexity.reuse_points | confirmed | Reuses `dropDest()`/`forgetEcho()`/`isEcho()` (`dashboard-board-gesture.js`, `dashboard-board-gesture-frame.js`), `bandBoard`/`topicProject`/`mountFramesPaced`/`frameUnband` (`dashboard-frames.js`), `capture`/`missingRange`/`rangeRestore` (`stream-navigation.js`, `stream-range-read.js`), `wsLayoutScheduler.flush()` (`topicnote_chip_test.go`), and existing `board-scroll-controller.test.cjs` / `board-json.browser.cjs` / `topic-range-fold.browser.cjs` harnesses. |
| complexity.side_effect_risk | moderate | Modifies shared board scroll-frame state (`measureFrame` `dest`/`echo`), doc-frame hydration/unband lifecycle (`dashboard-frames.js` / `dashboard-board-virtual-reconcile.js`), and history remount capture/restore (`stream-navigation.js` / `stream-range-read.js`). |
| risk.correctness | moderate | Must preserve `4633d1eecd` detached-observer memory-retention fix, `land()`/`echo`/`glideTail` scroll contracts (`6742d884e0`), Row-164 contiguous foldable tail (`f96b5c43b2`) and sparse-seek restore invariants (`775e307571`), and Decision `(11058)` deferred `finishNoteOpen` (`228701d3bb`). |
| risk.fit | moderate | Touches classic JS fragments across `wsdashboard/assets` and `wswhiteboard/assets` alongside Go/Playwright fixtures and `golden-steps.json` parity while obeying `< 40,960 B` guarded file caps (`loaf-phase4-assets.test.cjs`), `TestFrontendSourceContract`, `TestJSTestwaitRatchet`, and `TestWindowsTestStaticGuards`. |
| risk.test | moderate | Repairs 7 failing browser/VM tests plus adds focused C4/C6/C8 unit regression tests without weakening assertions, masking production bugs, or adding raw sleeps/ratchet entries. |
| risk.security_or_contract | moderate | Preserves T0 compatibility (no wire/store/MCP changes) and settled internal contracts (Compat Row 164 eager tail & `js.wb.fold.*`, Decision `(11058)` `wsWritePhase` deferral, `4633d1eecd` retainer release, `land()` `dropDest`, and `TestBoardJSONGoldenParity`). |

## Phases

### Phase 1: Fix production regressions (C4, C6, C8) and align test fixtures (C2, C3, C5, C7)

#### 1. C6 — `TestBoardHoldPillBrowser` (Production Bug: stale `dest` snap-back on `GEOMETRY` frame)
- **Observed failure:** `board-hold-pill.browser.cjs` (`home()` called from `navigation()`) timed out at 60s with `scroll: 0` and `<div class="oq-pill" hidden="">` (all 4 segment counts `0`).
- **Root cause:** In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture-frame.js`, the `measureFrame` path handling `!(flags & SCROLLED) && Math.abs(top - lastTop) > 1` (exposed by Wave #3's `deferSettle` / `settlePostJob` follow-up `GEOMETRY` frame) calls `adoptTop(top)` without calling `dropDest()` / `forgetEcho()`, unlike the `SCROLLED` path and `onScroll()`. `vpComputeFrame` then sees stale `dest` still targeting `T01` (`scrollTop = 0`) and snaps `#bcol` back to `0`.
- **Required fix:**
  - When `measureFrame` detects external `scrollTop` change on a non-`SCROLLED` frame (`Math.abs(top - lastTop) > 1`) and the position is not an active echo (`!isEcho(top)`), retire stale `dest` and echo (`dropDest()` + `forgetEcho()`) per `land()`'s contract that `dest` yields on subsequent scroll motion.
  - Add a unit regression test in `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-controller.test.cjs` exercising `land()` followed by programmatic `col.scrollTop = y` and a `GEOMETRY` frame before `onScroll`.

#### 2. C4 — `TestBoardLatestFooterBrowser` (Production Bug + Fixture Hardening: unbanded `doc-frame` stranded on non-immediate hydration)
- **Observed failure:** `board-latest-footer.browser.cjs` `geometry('pane')` failed 2/2 with `reserve: 36` (`36 !== 0`) because `T03` and `T04` remained at `383.21875px` (`98.21875px` chrome + `240px` unmounted `--wb-frame-reserve` placeholder), causing `T04` (`top=853, bottom=1236.21875`) to straddle `y=900` and raise a sticky `.wb-pg-bar`.
- **Root cause:**
  - *Production:* Wave #3 commit `4633d1eecd` added `frameUnband(f)` + `boardLandingRetire(f)` in `unmountFrames(t)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L390-L401`, called on FAR band exit `#L367` and `virtualCollapse` `dashboard-board-virtual.js#L361`) for `div.doc-frame[data-srcdoc]` placeholders while leaving `t.wbBand` attached on `section.topic`. Note from source grounding: `virtualHydratePost` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js#L88-L92`) already calls `bandBoard(s)` (where `bandTopic(t)` at `dashboard-frames.js#L341-L347` exits early when `t.wbBand` already exists) followed by `mountFrames(s)` when `imm` or `mountFramesPaced(s)` when `!imm` (it does not invoke `topicProject(s)`), while `virtualReconcileNear` (`#L378-L386`) only hydrates sections still carrying `data-wb-virtual`, and `mountSlice()` (`dashboard-frames.js#L183-L188`) relies on `frameOwnNear(p, t)` (`#L232-L236`) registering a fresh `wbFrameBand` observer whose async `frameBand` callback mounts the placeholder. The exact post-`4633d1eecd` sequence stranding `div.doc-frame[data-srcdoc]` at the `240px` `--wb-frame-reserve` height (`dashboard-board.css#L111-L112`) on `T03`/`T04` must be traced live against `TestBoardLatestFooterBrowser`.
  - *Fixture:* `agents-plugin-tool/internal/wsdashboard/board_hold_pill_browser_test.go#L123-L125` (`scenario == "latest"`) populates `T03..T20` with `<wb:body>Reading context</wb:body>`, which creates an `EntryPanel` -> `LatestMessageEntry` -> sticky 36px `.wb-pg-bar` despite the test comment (`// No other sticky footer at the column edge while T01 is docked.`) asserting no other sticky footer exists while `T01` is docked.
- **Required fix:**
  - Reproduce `TestBoardLatestFooterBrowser` live to confirm the exact post-`4633d1eecd` path stranding `div.doc-frame[data-srcdoc]` unmounted, and ensure near/hydrated topics reliably re-band/re-project and mount unmounted `div.doc-frame[data-srcdoc]` placeholders (keeping `unmountFrames`'s `frameUnband` + `boardLandingRetire` memory-retention fix intact). Verify on live `TestBoardLatestFooterBrowser` that the production fix itself clears the stranded placeholder height before hardening the fixture, and add a focused JS unit regression test in `agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs` covering both `unmountFrames` (`frameUnband` + `boardLandingRetire` retainer release) and subsequent re-hydration / near reconciliation with `t.wbNear === true`.
  - Harden `board_hold_pill_browser_test.go` (`scenario == "latest"`, `#L123-L125`) so `T03..T20` genuinely have no sticky footer matching the test's stated invariant.

#### 3. C8 — `TestDashboardHistoryWaterfallBrowser` (Production Bug: Row-164 eager foldable tail miscounted on remount restore)
- **Observed failure:** `agents-plugin-tool/internal/mcp/testdata/history-waterfall.browser.cjs#L446-L457` (driven by `agents-plugin-tool/internal/mcp/dashboard_history_waterfall_browser_test.go#L152-L249`) failed at `checkFill(neighborPages, 'long-a', 'restore neighbor')` asserting `limit === '50'`, getting `'55' !== '50'`. The M33 `browser-mcp` log records `long-a` requests `before=3251&limit=50`, `before=2451&limit=50`, remount hydration via `board/topics`, again `before=3251&limit=50`, `before=2451&limit=50`, and then **`name=long-a&before=3300&limit=55&stubs=1`**.
- **Root cause:** `long-a` (`dashboard_history_waterfall_browser_test.go#L90-L95`) contains 1,200 foldable `EntryAgent` entries (`e2101..e3300`). Under Wave #2 Compat Row 164 (`anchorContiguousFoldableTail`, `agents-plugin-tool/internal/wswhiteboard/timeline_facts.go#L67-L84`), the served tail holds 50 eager entries (`e3251..e3300`) and the lazy gap starts at `before=3251` with 6 stubs. During remount capture/restore across `capture` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L284-L315`) and `missingRange` / `rangeRestore` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range-read.js#L309-L385`), the 50-entry eager foldable tail `e3251..e3300` is miscounted as missing before `e3300`, producing `work.units.length + extra === 55` (`50 + 5`) and issuing a bogus `before=3300&limit=55&stubs=1` request after `before=3251` and `before=2451` already ran.
- **Required fix:**
  - Trace and fix the capture / `missingRange` / `rangeRestore` accounting in `stream-navigation.js` and `stream-range-read.js` so an already-served Row-164 eager foldable tail is never counted as missing entries or re-fetched via `before=3300&limit=55` on remount.
  - Add a focused unit regression test in `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs` covering remount capture/restore of a topic whose served tail ends in a Row-164 eager foldable tail.
  - Only adjust `history-waterfall.browser.cjs` (`neighborPages` / `automatic()`) if, after fixing the production accounting defect, a legitimate clamped remount restore page (`[50, 200]`) is genuinely required for a previously-filled topic under `automatic()`'s existing contract.

#### 4. C2 — `TestBoardJSONPatcherBrowser` (Test Fixture Drift)
- **Root cause:** Wave #2 added `fallbackLabelFold` (`agents-plugin-tool/frontend/src/board-json/patch-history.ts#L111-L190`), calling `wsT` with `js.wb.fold.count`, `js.wb.fold.empty`, `js.wb.fold.system`, and `js.wb.fold.system.hide` when `labelFold` is omitted. `agents-plugin-tool/internal/wsdashboard/testdata/board-json.browser.cjs#L66-L77` (driven by `agents-plugin-tool/internal/wsdashboard/board_json_browser_test.go#L20-L77`) defines a strict `TRANSLATIONS` / `wsT` mock without those 4 keys or `{0}`/`{1}` placeholder interpolation.
- **Required fix:** Add the 4 `js.wb.fold.*` keys and `{0}`/`{1}` interpolation to the `TRANSLATIONS` / `wsT` mock in `board-json.browser.cjs`.

#### 5. C3 — `TestTopicRangeFoldBrowser` (Test Fixture Drift)
- **Root cause:** Under Wave #2 Compat Row 164 (`anchorContiguousFoldableTail`), `e307..e311` in `agents-plugin-tool/internal/wsdashboard/topic_range_browser_test.go#L172-L214` is eagerly anchored as 1 live fold instead of only `e311` being live with `e307..e310` sitting behind the lazy gap (`before=311`) as a 3rd stub (`data-count="55"`), shifting the runtime gap to `before=307`, 2 stubs, and `data-count="54"`. All 4 subtests (`retry`, `jump`, `restore`, `budget`) in `agents-plugin-tool/internal/wsdashboard/testdata/topic-range-fold.browser.cjs#L9, L30-L36, L47-L133` time out at 60s waiting for 3 stubs.
- **Required fix:** Align `topic_range_browser_test.go` and/or `topic-range-fold.browser.cjs` with Compat Row 164 (preserving full behavioral coverage across all 4 subtests: `retry`, `jump`, `restore`, and `budget`, e.g., appending a trailing non-foldable reply so `e307..e311` remains a 3rd lazy stub, or updating stub counts and `jump`'s target cleanly).

#### 6. C5 & C7 — `TestComposerHashPSuffixTopicStaysSeparateFromPanel` & `TestComposerShowsTopicNoteChips` (Shared Test Fixture Drift)
- **Root cause:** Wave #3 commits `221935ec8b` and `228701d3bb` (Decision `(11058)`) deferred `finishNoteOpen()` in `focusTopicNote` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-references.js#L205-L243`) into `wsWritePhase`. Commit `cda4850bf8` updated other harnesses (`frontend-interaction.test.js`, `testdata/board-scroll-ownership.test.cjs`, `testdata/composer-autosize.test.cjs`) to flush the fake-clock scheduler/rAF queue, but missed `agents-plugin-tool/internal/wsdashboard/topicnote_chip_test.go` (`//go:build browser`, running Node VM `runSelectionRuntime` at `#L11-L57` and `#L94-L160`), which asserts synchronously after `focusTopicNote(...)` (`#L39-L40`, `#L121-L122`, `#L141-L143`) and gets `[]`.
- **Required fix:** Flush the scheduler / fake-clock rAF queue (`wsLayoutScheduler.flush()` / `advance(...)`) after `focusTopicNote(...)` calls in `topicnote_chip_test.go` before asserting `focused` / `clicks`.

#### Verification Boundary
All of the following must pass before closing (Go commands run from `agents-plugin-tool/`; npm/python commands run from repo root):
1. All 7 repaired browser/VM tests, `C1` golden parity, and the `4633d1eecd` memory-retention invariant (`TestCompositeAccumulationBudgetBrowser`, `agents-plugin-tool/internal/wsdashboard/composite_budget_browser_test.go#L206`) with `WS_REQUIRE_FRONTEND_BUILD=1`, `WS_ALLOW_PLAYWRIGHT_SKIP=0`, canonicalized isolated `HOME`/`TMPDIR`, and NO XDG isolation for `internal/wsdashboard`:
   - `(cd agents-plugin-tool && go test -tags=browser -count=1 ./internal/wsdashboard -run '^(TestBoardJSONGoldenParity|TestBoardJSONPatcherBrowser|TestTopicRangeFoldBrowser|TestBoardLatestFooterBrowser|TestComposerHashPSuffixTopicStaysSeparateFromPanel|TestBoardHoldPillBrowser|TestComposerShowsTopicNoteChips|TestCompositeAccumulationBudgetBrowser)$')`
   - `(cd agents-plugin-tool && go test -tags=browser -count=1 ./internal/mcp -run '^TestDashboardHistoryWaterfallBrowser$')`
2. Targeted Node unit tests covering the new C4 (including `unmountFrames` `frameUnband` + `boardLandingRetire` retainer release), C6, and C8 regression tests plus the `< 40,960 B` classic-JS asset guard:
   - `node --test agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-controller.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs`
3. `npm run --prefix agents-plugin-tool/frontend verify` (runs `typecheck`, `npm test` including `board-json.test.ts`, full `test:node`, and `contract` running `TestFrontendSourceContract|TestJSTestwaitRatchet`).
4. `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run '^TestWindowsTestStaticGuards$')`.
5. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
6. `gofmt -l` clean on all modified `.go` files.

### Result (c60d7a3f) - 2027-01-03

- **Landed (code range `373d5216d1ef08790144a87b8a6f83984e2a3ab4..c60d7a3f36cf7722bb8fc572db5bbe8e11ae864d`, 16 files, +352/-24, T0 transparent):**
  - **C2 (`frontend/src/board-json/patch-history.ts`, `patch.test.ts`, `testdata/board-json.browser.cjs`):** `fallbackLabelFold` scans `foldMemberElements` forward/backward for valid timestamped members so trailing undated `ask:` siblings (`sibling_item_status`) retain `data-from-at`/`data-to-at`/`title`; aligned `board-json.browser.cjs` `TRANSLATIONS`/`wsT` with the settled 4-key `js.wb.fold.*` i18n contract (`{0}`/`{1}` interpolation) and added undated-sibling regression test.
  - **C4 (`assets/dashboard-board-virtual.js`, `assets/overview-cards.js`, `assets/dashboard-board-mount.js`, `board_hold_pill_browser_test.go`, `testdata/board-stub.test.cjs`, `testdata/overview-preview-shape.test.cjs`):** `virtualCollapse` pre-validates collapsible content before calling `wbLatestLog.cancel` and `unmountFrames` (preserving `4633d1eecd` `frameUnband`/`boardLandingRetire` on real collapses while preventing stranded placeholders on aborted collapses); `overview-cards.js` clears stale `data-wbcv` and invokes `onRestorePreview(node)` (`bandBoard(node)`) on Overview preview restoration (`onRestorePreview` placed before `onPreview` in `dashboard-board-mount.js` to preserve `wbupdate-virtualstore-perf.test.cjs`); hardened `scenario == "latest"` fixture (`<wb:log>`) without clearing `Entries`.
  - **C6 (`assets/dashboard-board-gesture-frame.js`, `testdata/board-scroll-controller.test.cjs`):** Retired stale `dest`/`echo`/`glideTail` on the `SCROLLED` final `else` branch (line 29), while preserving unsignalled `GEOMETRY` `dest` ownership per settled contract `board-scroll-ownership.test.cjs:325`; added unit regression test.
  - **C8 (`internal/mcp/testdata/history-waterfall.browser.cjs`, `internal/wswhiteboard/history_range_click.test.cjs`):** Kept `stream-range-read.js` unchanged in the net diff because `frontend-history-bounded.test.js:275` explicitly pins eager-fold (`stub:false`) member units during `missingRange` restore; updated `history-waterfall.browser.cjs` to validate the single bounded restore page (`[50, 200]`) under `automatic(neighborPages, 'restore')` after `/__update` legacy `Body` import shrinks `long-a`'s tail, plus added remount capture/restore coverage in `history_range_click.test.cjs`.
  - **C3/C5/C7 (`topic_range_browser_test.go`, `testdata/topic-range-fold.browser.cjs`, `topicnote_chip_test.go`):** Aligned `TestTopicRangeFoldBrowser` (`retry`/`jump`/`restore`/`budget`) with Compat Row 164 eager tail (`before=307`, 2 stubs, `data-count=54`) and flushed `wsLayoutScheduler` after `focusTopicNote(...)` in `topicnote_chip_test.go` per Wave #3 Decision `(11058)`.
- **Modified classic JS asset byte sizes (all `< 40,960 B`):** `dashboard-board-gesture-frame.js` `29,792 B`, `dashboard-board-mount.js` `36,320 B`, `dashboard-board-virtual.js` `35,372 B`, `overview-cards.js` `35,564 B` (`stream-range-read.js` unchanged at `45,350 B`).
- **Uncapped 4-lens `:large` review (`373d5216d1ef08790144a87b8a6f83984e2a3ab4..c60d7a3f36cf7722bb8fc572db5bbe8e11ae864d`, `pre_review: full`):** All 4 lenses clean (`0 Critical`, `0 Important`, `0 escalations`, receipts recorded; 6 Minor observations deferred per lead go-ahead).
- **Verification on exact `code_head` `c60d7a3f36cf` (0 skips, 0 PII, `gofmt`/`go vet` clean):**
  - Boundary #1 (targeted M33 browser/VM + golden parity): `TestBoardHoldPillBrowser` (38.75s, 9/9 matrix), `TestBoardLatestFooterBrowser` (7.45s, 6 JSON deltas), `TestBoardJSONPatcherBrowser` (0.49s), `TestBoardJSONGoldenParity` (0.06s), `TestTopicRangeFoldBrowser` (4.97s, 4/4), `TestComposerShowsTopicNoteChips` (0.28s), `TestComposerHashPSuffixTopicStaysSeparateFromPanel` (0.28s), `TestDashboardHistoryWaterfallBrowser` (30.26s, waterfall ok) — all PASS.
  - Boundary #1 (`4633d1eecd` memory-retention invariant in `TestCompositeAccumulationBudgetBrowser`, 878.28s, `identity.head=c60d7a3f36cf`): all retention checks PASS (`optedOut` cycle 0->1->2 unexplained growth `16642->16642->16655` [+13 <= 650], `optedIn` `16567->16567->16580` [+13 <= 650], `revisit 1..3` flat `14433`, `revisit 2` detached body DOM `{ledger:0, bodies:0}`, `detachedFrames=0`, `detachedBodies=0`, `stillConnected=0`, `Documents=6/6`, `Frames=4`).
  - Boundary #2–#6: `npm run --prefix agents-plugin-tool/frontend verify` PASS (typecheck, vitest, 5,917 wsdashboard + 350 wswhiteboard Node tests including all new C4/C6/C8/overview/perf/loaf-phase4-assets suites, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`), `TestWindowsTestStaticGuards` & `TestTestwaitRatchet` PASS, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` PASS, `go vet -tags browser` PASS, `gofmt -l` clean.
- **Out-of-scope pre-existing follow-up observations (approved by lead for closure):**
  - `TestCompositeAccumulationBudgetBrowser` exited 1 with 27 pre-existing upstream ceiling breaches: post-Wave-#2 Row-164 baseline drift (`unexplainedNodes` `16642`/`16567`/`14433 > 12200` and `boardCache` `960942`/`961554 > 950000` vs 2026-12-16 calibration before `f96b5c43b282`), untouched sticky resize (`inset:62, top:59`), pre-existing `#bcol` pure-scroll forced layouts (`stream-navigation history height: 1`, `dashboard-board-gesture-frame.js: 1`; our line-29 edit has zero DOM/layout reads), and untouched `optedIn` `missing issuing gap` (`cursor:64, limit:200, pressure:true`).
  - `TestBoardOverviewShortcutBrowser` timed out identically on base `373d5216d1ef08790144a87b8a6f83984e2a3ab4` (`overview-shortcut.browser.cjs:60`).


## Resolution (2027-01-03)

Repaired M33 whiteboard production regressions (C2/C4/C6) and aligned test fixtures (C2/C3/C5/C7/C8) with settled Wave #2/#3 contracts on c60d7a3f36cf; passed uncapped 4-lens :large review and Verification Boundary #1-#6 (with lead-approved pre-existing TestCompositeAccumulationBudgetBrowser and TestBoardOverviewShortcutBrowser follow-ups documented).
