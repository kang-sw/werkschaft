---
title: "저장된 대화의 파일 버튼을 정하고, 보드 필터 테스트의 남은 옛 기준 바로잡기"
related:
  261227-bug-board-filter-arrow-key-focus-jumps-back: landed the focus repair and left this test red on the Files assertion, (8706)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestBoardStateFilterBrowser points here until this lands
---

# Decide the Files action on saved conversations and finish the board filter test

## Background

`TestBoardStateFilterBrowser` stops in its `filtersaved` part at
`testdata/board-state-filter-browser.cjs:185-187`: the test expects 4 toolbar actions and no
`.board-files` on a saved conversation, the page shows 5 including Files.

- `83b9825c11` (2026-12-05) removed `&& fpane` from the mount condition
  (`assets/dashboard-board-mount.js:145`). Its message says "Worktree and SavedConversation pages
  are unchanged", but `cvLive()` is also true on saved pages because they keep `#tabbar`, so the
  button has been visible there since then.
- The button works. In an isolated fixture it opened `#toolbar-files`, and
  `GET /s/filtersaved/fs/list` answered 200 with the session's project directory as root. The
  handlers (`fs_routes.go:206-225`, `:588`, `:764`, `file_route.go:234`) serve the project directory
  without a live-session check. The preview of a real file was read in code, not tried.
- With that one assertion skipped in a throwaway copy, the rest of `filtersaved` and all of
  `filterhundred` pass. `filterlive` then fails at `:233` / `:261` on a label count (7 instead of 5)
  because the stage-fill and hold-all labels were added after the test was written. What follows
  `filterlive` (light theme, trailing asks and tickets checks) has not been reached yet.

## Open Decision Queue

Last ID: (8707)

- (8707) [open] [policy] Should the Files button stay on saved conversations?
  - a (recommended): keep it. It works, it has been visible for three weeks, and it is a quick way
    into the project of an old conversation. Only the test expectation changes. It shows the
    project folder as it is now, not as it was at the time of the conversation.
  - b: remove it, as the commit message and the test describe. Saved conversations then have no way
    to open the project files from the toolbar.

## Constraints

- No other change to the toolbar or to the file routes.
- Do not modify conversation or board scroll code (frozen by `(2038)=a`).
- New or modified test waits are condition-based, with no per-call timeouts and no new baseline
  rows (`ai-docs/manuals/testing.md`).

## Phases

### Phase 1: Settle the Files action and finish the test

- Apply the answer to (8707). For a: expect the Files action at `:185-187` and check that the sheet
  opens and lists the project directory. For b: gate the mount in `dashboard-board-mount.js:145`.
- Bring the label counts at `:233` / `:261` up to date with the current label set; compare the names,
  not only the number.
- Run the test to its end. Repair stale expectations found after `filterlive`; report a product
  fault with evidence instead of changing the expectation.
- Verification: `TestBoardStateFilterBrowser` headless passes and does not skip;
  `TestJSTestwaitRatchet` passes on the final head. If the lane's allow-list has landed, remove the
  entry.
