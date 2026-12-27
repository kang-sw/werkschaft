---
title: "저장된 대화의 파일 버튼 유지((8707)=a)에 맞춰 보드 필터 테스트 기준 바로잡기"
related:
  261227-bug-board-filter-arrow-key-focus-jumps-back: landed the focus repair and left this test red on the Files assertion, (8706)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestBoardStateFilterBrowser points here until this lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a8e7625793178a14
sage-review-completeness-reviewed: a8e7625793178a14
promoted: 2026-12-27
completed: 2026-12-27
---

# Update board filter test expectations after keeping the Files action on saved conversations

## Background

Paths are under `agents-plugin-tool/internal/wsdashboard/` unless noted otherwise.

`TestBoardStateFilterBrowser` (`board_state_filter_browser_test.go:44`) stops in its `filtersaved`
part at `testdata/board-state-filter-browser.cjs:185-187`: inside `geometry()` (`:155-207`), the
test checks `data-mode === 'live'` and expects 4 toolbar actions and no `.board-files` on a saved
conversation (`data-mode="history"`), while the page shows 5 including Files.

- `83b9825c11` (2026-12-05) removed `&& fpane` from the mount condition
  (`assets/dashboard-board-mount.js:145`, now `(live || worktree) && window.WsFiles`). Its message
  says "Worktree and SavedConversation pages are unchanged", but `cvLive()`
  (`assets/dashboard-convo-glue.js:14`) is also true on saved pages because they keep `#tabbar`,
  so the button has been visible there since then.
- The button works. In an isolated fixture it opened `#toolbar-files` (`assets/dashboard-board-mount.js:182`,
  `assets/cards-toolbar.js:81-90`, `assets/cards-sheet.js:152-163`), and `GET /s/filtersaved/fs/list`
  answered 200 with the session's project directory as root. The handlers (`fs_routes.go:206-236`
  `browseRootWith`, `:590-659` `handleFSList`, `:764-809` `handleFSPreview`, `file_route.go:234-311`
  `handleFile`) serve the project directory without a live-session check. The preview of a real file
  was read in code, not tried.
- With that one assertion skipped in a throwaway copy, the rest of `filtersaved` and all of
  `filterhundred` pass. `filterlive` then fails at `:233` (`assert.equal(layout.labels.length, 5)`,
  checked for both `ko` and `en` in `:221-238`) on a label count (7 instead of 5) because the
  `stage_fill` (`1fe76263f2`, 2026-11-26) and `hold_all` (`1d31fee208`, 2026-12-04) labels were
  added after the test was written (`01a121f707` / `4780ebbc5b`, 2026-11-15). What follows
  `filterlive` (light theme, trailing asks and tickets checks, wide pins at `:458-502`) has not
  been reached yet.

## Decisions

- (8707)=a [confirmed] (Owner WB `(9587)=a`, 2026-12-27 09:33 KST): Keep the Files button on saved
  conversations. It works, has been visible since `83b9825c11`, and provides a quick way into the
  project folder as it exists now; only the test expectation changes (no change to
  `assets/dashboard-board-mount.js:145` or file routes).
  - supersedes `01a121f707`: saved conversations keep the Files button, visible since `83b9825c11`;
    board-mode pages stay at 4 actions without Files.
  - Rejected: `b` (remove the Files button on saved conversations; leaves saved conversations with
    no toolbar entry into project files).

## Constraints

- No other change to the toolbar or to the file routes.
- Do not modify conversation or board scroll code (frozen by `(2038)=a`).
- New or modified test waits are condition-based, with no per-call timeouts and no new baseline
  rows (`ai-docs/manuals/testing.md`; `testdata/board-state-filter-browser.cjs` already has 2
  pre-existing legacy rows in `internal/frontendcontract/testdata/jstestwait-baseline.tsv:226-227`).
- Compatibility tier: T0 against `v0.56.2` (test harness and fixture assertions only; no
  production code, MCP, HTTP, or persistent store changes).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261227-bug-board-filter-arrow-key-focus-jumps-back (2026-12-27, commit): "Decision (8706): Aligned stale Overview assertions in board-state-filter-browser.cjs:422-455 to .d-ov-card[data-ov-topic] and its last-entry fallback (6b161698de, 6d6d7a932b)." — bearing: supports
- 83b9825c11 (2026-12-05, commit): "Live pages no longer render the column header, column tabs, tab bar or standalone Files pane. Worktree and SavedConversation pages are unchanged." — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Split dashboard-board.js (93.1 KiB, 1,857 lines) into four cohesive single-IIFE fragments under 40 KiB each" — bearing: supports
- fa89241e40 (2026-11-22, commit): "Browser test updates align viewport collapse thresholds for the extra filter button and adjust wide-gallery unpinning order in board-state-filter-browser.cjs" — bearing: supports
- 01a121f707 (2026-11-15, commit): "Follow-up disposition from lead corrected the five-actions-on-all-modes assumption: preserve inherited ordinary/history availability; baseline 1b815bf67 dashboard.js:716/767 gates Files to live/fpane" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | testdata/board-state-filter-browser.cjs (primary) and potentially board_state_filter_browser_test.go (if seeding a sample file in f.project or repairing post-filterlive fixture gaps) or future 261226 allow-list |
| scope.surface | internal | test harness and fixture assertions under agents-plugin-tool/internal/wsdashboard/ only; (8707)=a keeps dashboard-board-mount.js:145 and file routes unchanged |
| scope.new_public_symbol | no | test-only edits in board-state-filter-browser.cjs (and optional fixture tweak in board_state_filter_browser_test.go); no exported production symbols |
| scope.new_type_contract | no | T0 test-only chore; no MCP, HTTP, or persistent store schema changes |
| scope.test_surface | existing | board_state_filter_browser_test.go:44 TestBoardStateFilterBrowser, testdata/board-state-filter-browser.cjs:185-187,233, internal/frontendcontract/jstestwait_test.go:60 TestJSTestwaitRatchet |
| complexity.reuse_points | confirmed | geometry() at board-state-filter-browser.cjs:155-207, load()/width()/until() helpers, existing #toolbar-files sheet and GET /s/filtersaved/fs/list route (fs_routes.go:590) |
| complexity.side_effect_risk | low | test-only changes isolated to board-state-filter-browser.cjs (and optional test fixture); production toolbar, file routes, and frozen (2038)=a scroll code are untouched |
| risk.correctness | moderate | steps after filterlive:233 (light theme, trailing asks/tickets checks, wide pins) have not been reached since 6bf8eeea5f, so running to completion may uncover additional stale expectations or a product fault |
| risk.fit | low | localized to TestBoardStateFilterBrowser; disjoint from batch-3/batch-4 test chores and independent of 261226 allow-list until that lands |
| risk.test | low | verified directly by targeted headless TestBoardStateFilterBrowser (-tags browser, no skip) and TestJSTestwaitRatchet (existing baseline rows at jstestwait-baseline.tsv:226-227 must not grow) |
| risk.security_or_contract | low | T0 test-only repair; no production auth, file-route boundary, MCP, or persistent store changes |

## Phases

### Phase 1: Update the Files-action and label assertions and finish the test

- Apply `(8707)=a` at `testdata/board-state-filter-browser.cjs:185-187`: expect 5 toolbar actions
  including `.board-files` for both `filtersaved` (`data-mode="history"`) and `filterlive`
  (`data-mode="live"`), while keeping `filterordinary` and `filterhundred` (`data-mode="board"`) at
  4 toolbar actions and 0 `.board-files` (note: `geometry()` at `:160` queries the 5 inherited
  actions `.board-overview,.tnew,.wnew,.board-download,.board-files`, distinct from the 7
  `.board-action .board-label` elements checked at `:233`). Update the assertion messages at
  `:186-187` so they no longer claim Files is live-only. On `filtersaved`, verify that clicking
  `.board-files` opens `#toolbar-files` and lists the project directory (`GET /s/filtersaved/fs/list`
  returns 200 for `f.project`, then close `#toolbar-files` so later toolbar checks run in a clean
  state). Leave `assets/dashboard-board-mount.js:145` and file routes unchanged.
- Bring the toolbar label check at `testdata/board-state-filter-browser.cjs:233` (for both `ko` and
  `en` in `:221-238`, querying all `.board-action .board-label` elements including `stage_fill` and
  `hold_all`) up to date with the current 7-label DOM order, comparing the exact names, not only
  the count:
  - `ko`: `한 눈에 보기`, `새 터미널`, `웹 페이지`, `다운로드`, `파일`, `전체 너비`, `모두 보류`
  - `en`: `Overview`, `New terminal`, `Web page`, `Download`, `Files`, `Fill width`, `Hold all`
- Run the test to its end. Repair stale expectations found after `filterlive` (including light
  theme, trailing asks/tickets checks, and wide pins at `:458-502`). If a product fault is found
  instead of a stale expectation, do not weaken the test expectation to make it pass: record the
  evidence, file or assign a separate bug ticket for the product fault, leave Phase 1 open or
  blocked on that bug ticket, and keep `TestBoardStateFilterBrowser`'s entry if the `261226`
  allow-list has landed.
- Verification (run from `agents-plugin-tool/`, with `WS_PLAYWRIGHT_MODULE` and
  `PLAYWRIGHT_BROWSERS_PATH` set):
  - `go test -tags browser -count=1 -v -run '^TestBoardStateFilterBrowser$' ./internal/wsdashboard`
    passes headless (`--- PASS`) and does not skip (unless blocked by a newly discovered product
    fault filed as a separate bug ticket per the rule above);
  - `go test -count=1 -run '^TestJSTestwaitRatchet$' ./internal/frontendcontract` passes on the
    final head without adding new baseline rows.
  - If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`,
    currently in `ready/` with no allow-list file on `develop` yet) has landed before close, remove
    `TestBoardStateFilterBrowser`'s entry once the test passes (otherwise note that in the Result).

### Result (a351ffd9d2) - 2026-12-27

Test-only repair (b2436ab31b, a351ffd9d2); no production toolbar, file-route or scroll change.

- Files is expected on `data-mode` `live` and `history`, absent on `board`. On `filtersaved` the test now opens `#toolbar-files`, checks the `fs/list` status 200 and root against the fixture project (passed as a new argv), finds a sentinel file, and closes the sheet.
- The 7 toolbar labels are compared by exact name in `ko` and `en`.
- Further stale or flaky test behavior found while running to the end:
  - Header action trays are collapsed until hover or focus (`9d1b76a415`). The wide-pin steps focus the pin, require it to be visible, then press Enter. A hover-then-click version failed 1 of 3 runs after the first pin reflowed the board. Pointer hit-testing of the pin is no longer exercised by this test.
  - The final `filterlive` reload after the split-width label loop now happens at 900px. In one-column layout only the `data-tab` pane shows and boot selects the conversation, so shrinking the wide split could hide the board (3 consecutive failures).
- Verification on a351ffd9d2: `TestBoardStateFilterBrowser` (`-tags browser`, headless) PASS, not skipped, 3/3 consecutive; `internal/frontendcontract` ok with no new baseline rows; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` ok; `go vet -tags browser ./internal/wsdashboard/...` exit 0.
- Review: full (correctness, fit, test, performance, clamped to medium), all clean; no escalation.
- The `261226` browser-lane allow-list had not landed at base 62d4a8c8e6 (the test name appears only in its Go file and script), so no entry was removed.
- Open for follow-up: `TestPinnedCardsIgnoreBoardFilterBrowser` fails at `testdata/pinned-cards-ignore-filter-browser.cjs:124` (pin button not visible), likely the same collapsed tray. Its script was not changed here.
