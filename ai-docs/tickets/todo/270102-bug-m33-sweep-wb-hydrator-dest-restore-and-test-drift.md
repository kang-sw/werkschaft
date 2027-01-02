---
title: M33 스윕 화이트보드 프로덕션 회귀 3건(프레임 하이드레이션·스크롤 dest·리마운트 복원) 및 테스트 픽스처 4건 수선
related:
  270102-feat-wb-event-fold-coalescing-and-single-inline-summary: upstream-cause
  270102-bug-wb-topic-load-stub-recovery-layout-and-dump-observability: upstream-cause
  270102-bug-wb-panel-auto-collapse-and-session-disclosure-persistence: sibling-fixed-c1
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

- **Conventions / Manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Classic JS size budget:** Every modified classic JS file under `agents-plugin-tool/internal/wsdashboard/assets/` and `agents-plugin-tool/internal/wswhiteboard/assets/` must remain strictly `< 40,960 B` (`TestFrontendSourceContract`).
- **Unified test wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` — no new raw sleeps, deadline loops, or new JS/Go testwait ratchet entries (`TestJSTestwaitRatchet` and `TestWindowsTestStaticGuards` must stay green).
- **Board-JSON golden parity:** If any bundled whiteboard/frame JS asset changes its content hash, regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` via `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test ./internal/wsdashboard -run '^TestBoardJSONGoldenParity$'` and verify the diff is strictly the expected content hash update.
- **Out of scope:** M32-A1 (`cards-toolbar-swap.js`), M32/Wave minor follow-ups, `patch.test.ts` / `ci_contract_test.go` file splits, and unrelated flaky tests.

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
  - *Production:* Wave #3 commit `4633d1eecd` added `frameUnband` + `boardLandingRetire` in `unmountFrames` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js`) for `div.doc-frame[data-srcdoc]` placeholders while leaving `t.wbBand` attached on `section.topic`. When `virtualReconcileNear` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js`) hydrates a near card with `immediate: false`, `virtualHydratePost` calls `bandBoard(s)` (which exits early because `t.wbBand` already exists) and skips `mountFrames(s)` without invoking `topicProject(s)` / `mountFramesPaced(s)`, stranding `div.doc-frame[data-srcdoc]` unmounted.
  - *Fixture:* `agents-plugin-tool/internal/wsdashboard/board_hold_pill_browser_test.go` (`scenario == "latest"`) populates `T03..T20` with `<wb:body>Reading context</wb:body>`, which creates an `EntryPanel` -> `LatestMessageEntry` -> sticky 36px `.wb-pg-bar` despite the test comment asserting no other sticky footer exists while `T01` is docked.
- **Required fix:**
  - Ensure non-immediate hydration of an already-near hydrated topic re-projects/re-bands unmounted `div.doc-frame[data-srcdoc]` frames (e.g., invoking `topicProject(s)` from `virtualHydratePost` / `bandBoard` when `t.wbNear && !t.hasAttribute("data-wb-virtual")`), while keeping `unmountFrames`'s `frameUnband` leak fix intact. Verify on live `TestBoardLatestFooterBrowser` that the production fix itself clears the stranded placeholder height before hardening the fixture, and add a focused JS unit regression test covering `unmountFrames` -> `immediate: false` hydration with `t.wbNear === true`.
  - Harden `board_hold_pill_browser_test.go` (`scenario == "latest"`) so `T03..T20` genuinely have no sticky footer matching the test's stated invariant.

#### 3. C8 — `TestDashboardHistoryWaterfallBrowser` (Production Bug: Row-164 eager foldable tail miscounted on remount restore)
- **Observed failure:** `agents-plugin-tool/internal/mcp/testdata/history-waterfall.browser.cjs` failed at `checkFill(neighborPages, 'long-a', 'restore neighbor')` asserting `limit === '50'`, getting `'55' !== '50'`. The M33 `browser-mcp` log records `long-a` requests `before=3251&limit=50`, `before=2451&limit=50`, remount hydration via `board/topics`, again `before=3251&limit=50`, `before=2451&limit=50`, and then **`name=long-a&before=3300&limit=55&stubs=1`**.
- **Root cause:** `long-a` contains 1,200 foldable entries (`e2101..e3300`). Under Wave #2 Compat Row 164 (`anchorContiguousFoldableTail`), the served tail holds 50 eager entries (`e3251..e3300`) and the lazy gap starts at `before=3251` with 6 stubs. During remount capture/restore across `capture` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`) and `missingRange` / `rangeRestore` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range-read.js`), the 50-entry eager foldable tail `e3251..e3300` is miscounted as missing before `e3300`, producing `work.units.length + extra === 55` (`50 + 5`) and issuing a bogus `before=3300&limit=55&stubs=1` request after `before=3251` and `before=2451` already ran.
- **Required fix:**
  - Trace and fix the capture / `missingRange` / `rangeRestore` accounting in `stream-navigation.js` and `stream-range-read.js` so an already-served Row-164 eager foldable tail is never counted as missing entries or re-fetched via `before=3300&limit=55` on remount.
  - Add a focused unit regression test covering remount capture/restore of a topic whose served tail ends in a Row-164 eager foldable tail.
  - Only adjust `history-waterfall.browser.cjs` (`neighborPages` / `automatic()`) if, after fixing the production accounting defect, a legitimate clamped remount restore page (`[50, 200]`) is genuinely required for a previously-filled topic under `automatic()`'s existing contract.

#### 4. C2 — `TestBoardJSONPatcherBrowser` (Test Fixture Drift)
- **Root cause:** Wave #2 added `fallbackLabelFold` (`agents-plugin-tool/frontend/src/board-json/patch-history.ts`), calling `wsT` with `js.wb.fold.count`, `js.wb.fold.empty`, `js.wb.fold.system`, and `js.wb.fold.system.hide` when `labelFold` is omitted. `agents-plugin-tool/internal/wsdashboard/testdata/board-json.browser.cjs` defines a strict `TRANSLATIONS` / `wsT` mock without those 4 keys or `{0}`/`{1}` placeholder interpolation.
- **Required fix:** Add the 4 `js.wb.fold.*` keys and `{0}`/`{1}` interpolation to the `TRANSLATIONS` / `wsT` mock in `board-json.browser.cjs`.

#### 5. C3 — `TestTopicRangeFoldBrowser` (Test Fixture Drift)
- **Root cause:** Under Wave #2 Compat Row 164 (`anchorContiguousFoldableTail`), `e307..e311` in `agents-plugin-tool/internal/wsdashboard/topic_range_browser_test.go` is eagerly anchored as 1 live fold instead of sitting behind the lazy gap as a 3rd stub (`data-count="55"`), leaving 2 stubs (`data-count="54"`). All 4 subtests (`retry`, `jump`, `restore`, `budget`) in `agents-plugin-tool/internal/wsdashboard/testdata/topic-range-fold.browser.cjs` time out at 60s waiting for 3 stubs.
- **Required fix:** Align `topic_range_browser_test.go` and/or `topic-range-fold.browser.cjs` with Compat Row 164 (preserving full behavioral coverage across all 4 subtests: `retry`, `jump`, `restore`, and `budget`, e.g., appending a trailing non-foldable reply so `e307..e311` remains a 3rd lazy stub, or updating stub counts and `jump`'s target cleanly).

#### 6. C5 & C7 — `TestComposerHashPSuffixTopicStaysSeparateFromPanel` & `TestComposerShowsTopicNoteChips` (Shared Test Fixture Drift)
- **Root cause:** Wave #3 commits `221935ec8b` and `228701d3bb` (Decision `(11058)`) deferred `finishNoteOpen()` in `focusTopicNote` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-references.js`) into `wsWritePhase`. Commit `cda4850bf8` updated other harnesses to flush the fake-clock scheduler/rAF queue, but missed `agents-plugin-tool/internal/wsdashboard/topicnote_chip_test.go` (`//go:build browser`), which asserts synchronously after `focusTopicNote(...)` and gets `[]`.
- **Required fix:** Flush the scheduler / fake-clock rAF queue (`wsLayoutScheduler.flush()` / `advance(...)`) after `focusTopicNote(...)` calls in `topicnote_chip_test.go` before asserting `focused` / `clicks`.

#### Verification Boundary
All of the following must pass before closing:
1. All 7 repaired browser tests plus `C1` golden parity (with `WS_REQUIRE_FRONTEND_BUILD=1`, `WS_ALLOW_PLAYWRIGHT_SKIP=0`, canonicalized isolated `HOME`/`TMPDIR`, and NO XDG isolation for `internal/wsdashboard`):
   - `go test -tags=browser -count=1 ./internal/wsdashboard -run '^(TestBoardJSONGoldenParity|TestBoardJSONPatcherBrowser|TestTopicRangeFoldBrowser|TestBoardLatestFooterBrowser|TestComposerHashPSuffixTopicStaysSeparateFromPanel|TestBoardHoldPillBrowser|TestComposerShowsTopicNoteChips)$'`
   - `go test -tags=browser -count=1 ./internal/mcp -run '^TestDashboardHistoryWaterfallBrowser$'`
2. Targeted Node unit tests including the new `C4`, `C6`, and `C8` regression tests.
3. `npm run --prefix agents-plugin-tool/frontend verify` (including `board-json.test.ts`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
4. `go test -count=1 ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`.
5. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
6. `gofmt -l` clean on all modified `.go` files.
