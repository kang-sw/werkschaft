---
title: 파일 익스플로러 비-git 폴더 '—' 표시 제거 및 .gmk 그리드 2행 줄바꿈 버그 수정
related:
  261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks: earlier git-marks work on the same explorer surface
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4711db78caf0a499
sage-review-design-reviewed: 4711db78caf0a499
promoted: 2026-12-26
completed: 2026-12-26
---

# File explorer: drop the non-git '—' mark and keep .gmk on one row

## Background

The file explorer appends a `.gmk` span to rows for git state. In folders where
git marks are unavailable it renders a `'—'` placeholder, and in the Miller
(column) and details views the extra grid child wraps onto an implicit second
row, shifting the content of the fixed 22px rows.

All paths below are under `agents-plugin-tool/internal/wsdashboard/`. Line
numbers are claim evidence at `dc04a4a52f`; locate by symbol.

### Verified causes (static source reading, not yet reproduced in a browser)

- `paintMarksState` (`assets/files-arranged.js:251`) sets `data-marks` and
  appends `<span class="gmk">` with `'…'` for `pending` and `'—'` for
  `unavailable`.
- Directory-pane rows: `directoryEntry` (`assets/files-views.js:180`) appends
  icon, `.fn`, the details cells (`.fdate`, `.ftype`, `.fsize`) or the column
  chevron (`.fcolumn-chevron`, directories only), then calls `paintMarksState`
  (line 204).
  - Column tracks are `18px minmax(0, 1fr) 14px`
    (`assets/dashboard-layout-explorer.css:68`, `.fn` pinned to column 2 at
    line 69). A directory row's `.gmk` is a fourth child and wraps to row 2. A
    file row's `.gmk` lands in the 14px third track.
  - Details `--dcols` has five tracks, four at `max-width: 480px`, three at
    `max-width: 360px` (lines 103, 138, 142, 147), all used by the other cells,
    so `.gmk` wraps to row 2 on file and directory rows.
- Side tree rows: `.fpane .fr` is flex (`assets/dashboard-layout.css:211`).
  `rowEl` (`assets/files-views.js:7`) calls `paintMarksState` (line 25) before
  appending chevron, icon and name, so the placeholder is the first child and
  its `margin-left: auto` (`.gmk`, `dashboard-layout.css:228`) pushes the row
  content right.
- Real marks in the directory pane are added only by `patchMarks`
  (`files-arranged.js:174`). `directoryEntry` draws no `e.st` mark, while
  `rowEl` does (`files-views.js:43`). Once a listing's marks are `ready`, a
  later `render()` rebuilds the directory pane without `.gmk`; this includes
  the `reconcileMarks()` path taken after deleted entries or a changed entry
  set.
- The `overlayUnsupported` branch of `hydrateMarks` (`files-arranged.js:202`)
  sets `marksState = "unavailable"` and returns without repainting, so an
  already drawn `'…'` stays until the next render.

### When the state is `unavailable`

`unavailable` is not the same as "not a git repository":

- `readFSGitMarks` (`fs_git_marks.go:63`) answers 200 with `gitAllowed: false`,
  empty `marks` and `deleted` when `listingGitAllowed(full)` (`fs_routes.go:561`)
  is false, which is the case outside every registered session root.
- The client also sets it on a fetch error and on `overlayUnsupported`
  (404/405).
- A non-git folder inside a session root answers `gitAllowed: true`,
  `repo: false`, so it becomes `ready` with no marks and shows no dash today.

A regression fixture that only uses a non-git folder inside a session root
therefore does not reproduce the `'—'`.

## Decisions

- **(7762) Owner decision `(7762)=a`, 2026-12-26 22:15 KST:** do not render the
  `'—'` placeholder (`<span class="gmk">—</span>`) in non-git or
  git-unavailable folders, and fix the Miller-view and details-view grid
  overflow so real git `.gmk` marks render on row 1 without wrapping or shifting
  rows. Rejected `(7762)=b`: keep `'—'` visible in a fixed grid slot.
- **(9530) Unavailable or empty marks render nothing:**
  - `paintMarksState` keeps setting `data-marks` but never creates a `.gmk` for
    `unavailable` (or `ready`). The pending `'…'` is outside the Owner decision
    and stays, in the same single-row slot as real marks.
  - `rowEl` calls `paintMarksState` after icon and name are appended, so a mark
    is never the first child of a tree row.
  - `directoryEntry` draws `e.st` (same classes, title and `aria-description` as
    `rowEl`, `gm` class as `patchMarks`), so real marks survive re-renders in
    Miller and details views.
  - `patchMarks` keeps removing existing `.gmk`, `gm` and `aria-description`
    before repainting; the `overlayUnsupported` branch also clears
    `marksPending`, as the fetch-error path does, and repaints once through
    `patchMarks`, so no stale `'…'` remains.
  - After git to non-git navigation, no row whose own listing is non-git or
    unavailable holds a `.gmk`. A repo folder still expanded in the side tree
    keeps its valid marks. Returning to a git folder shows its marks again.
  - The `'—'` fallbacks of `.fdate` / `.fsize` in `directoryEntry` are unrelated
    and stay.
- **(9531) Explicit row-1 mark track** (in
  `assets/dashboard-layout-explorer.css`):
  - Column view: `.fcolumn .fentry` becomes
    `18px minmax(0, 1fr) 14px 14px`; `.gmk` is `grid-column: 3; grid-row: 1`,
    the chevron `grid-column: 4; grid-row: 1`. File and directory marks share
    one x position.
  - Details view: append a trailing `14px` track to all four `--dcols` values;
    `.fdirectory[data-view="details"] .fentry > .gmk` is
    `grid-column: -2; grid-row: 1`, which follows the last track at every
    breakpoint. The header shares `--dcols` and leaves that track empty.
  - In both grid views the mark drops the flex spacing of the base `.gmk` rule
    (`padding-left: 0; justify-self: end`).
  - The track is reserved whether or not a mark exists, so rows do not move
    when marks arrive. It is trailing, so nothing is indented. Cost: the name
    column is about 20px (column) narrower than for an unmarked row today.
  - Rejected: a content-sized (`auto`) track, which lets alignment differ
    between rows and shift on hydration; placing the mark inside `.fn`, which
    ellipsis clipping would hide on long names; sharing the chevron track,
    which overlaps on directory rows.
- **(9532) Compatibility T0:** frontend JS/CSS only. No backend, route or wire
  change (the unavailable answer above is already clean), so no
  `ai-docs/manuals/release-compatibility.md` row.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Read and follow `ai-docs/manuals/frontend-authoring.md`,
  `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`
  and `ai-docs/manuals/testing.md`.
- New or changed tests use condition-based waits only (Go:
  `wstestutil.Wait*`; Playwright: condition waits, no raw sleeps).
- Keep rows at 22px. `TestExplorerCompactLayout` (`explorer_cards_test.go`)
  pins `height: 22px` and `padding: 0 6px` on `.fentry, .fdetail-head`;
  `TestExplorerSidebarTone` (`files_test.go:108`) pins the `.fentry` and
  `.fdetail-head` rules.
- `TestFilesExplorerColumnLayout` (`files_test.go:158`) pins the
  `.fworkspace` / `.fdirectory` / `.fcolumn` rules but not the
  `.fcolumn .fentry` track list or `--dcols`, so no existing pin has to change.
- Byte-size guards: no per-file guard was found for `assets/files-arranged.js`
  or `assets/files-views.js`; the 40,960 B guards in this package name other
  assets. Re-check the guards for any other `assets/` file the change touches.
- `testdata/css-layers.test.cjs` caps the `:has(` count across `assets/*.css`;
  add no `:has(` selector.
- Icon, list and gallery views are flex layouts and are not regridded; they
  only must lose the `'—'`.

## Prior Decisions

- e305cf7772 (2026-12-12, commit): "Legacy listings remain authoritative; remember unsupported overlay endpoints per explorer to avoid repeated failures." — bearing: constrains
- 86e19f338d (2026-12-12, commit): "Contract 1 is T0 additive: marks=0 skips both Git admission and all Git commands; omitted/nonzero marks retain byte-identical listing JSON." — bearing: constrains
- 7b2faffa14 (2026-12-24, commit): "Preserved single-IIFE open/close (files.js:1..untouched files-dom.js) and '' joins in previewScriptFiles/filesScriptFiles" — bearing: constrains
- c1a7feba80 (2026-12-24, commit): "T0 transparent mechanical split with zero behavioral or visual change." — bearing: supports
- 261209-feat-file-explorer-details-sort-and-date-grouping (2026-12-09, commit): "collapsed group rows are not rendered at all" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/files-arranged.js, assets/files-views.js, assets/dashboard-layout-explorer.css, files_test.go, testdata/files-explorer.fixture.cjs, new browser test and script |
| scope.surface | internal | rowEl, directoryEntry, paintMarksState, patchMarks and hydrateMarks are closure-local to the files.js IIFE |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | fsGitMarksAnswer in fs_git_marks.go is unchanged |
| scope.test_surface | new-files | new Playwright test and script; existing files_test.go and testdata/files-explorer.fixture.cjs extended |
| complexity.reuse_points | confirmed | stTitle, mk, patchMarks, startPageFixture, gitRun, register, wstestutil.RequirePlaywright, harness of testdata/files-sort-group.browser.cjs |
| complexity.side_effect_risk | moderate | directoryEntry serves all five directory views and the workspace picker; hydrateMarks runs at the start of every render |
| risk.correctness | moderate | mark state must agree across initial paint, in-place patch, reconcile render and unsupported route |
| risk.fit | low | keeps the existing grid tracks and mark classes |
| risk.test | moderate | needs browser geometry at several container widths and fixtures inside and outside session roots |
| risk.security_or_contract | low | no route, wire or store change; listingGitAllowed is untouched |

## Phases

### Phase 1: Suppress the placeholder and give .gmk a row-1 slot

Deliverables:

1. `assets/files-arranged.js`: `paintMarksState` and the `overlayUnsupported`
   repaint per (9530).
2. `assets/files-views.js`: `rowEl` ordering and real-mark drawing in
   `directoryEntry` per (9530).
3. `assets/dashboard-layout-explorer.css`: mark tracks and placement per
   (9531).
4. `files_test.go`: add pins for the new column tracks, the four `--dcols`
   values and the `.gmk` placement rules. In
   `testdata/files-explorer.fixture.cjs` (`gitMarksChecks`, run by
   `TestFilesExplorerInstances`), assert that an unavailable listing holds no
   `.gmk`, that the `overlayUnsupported` branch leaves no `'…'`, and that a
   mark survives a re-render.
5. A headless Playwright acceptance, `TestFilesExplorerGitMarksBrowser` (keep
   the `TestFilesExplorer` prefix, which the verification pattern selects), in
   a `//go:build browser` file (`files_sort_group_browser_test.go` and
   `testdata/files-sort-group.browser.cjs` show the fixture and
   `wstestutil.RequirePlaywright` pattern). Seed the git repo as a subfolder of
   the session root next to a plain folder, because a plain folder below a git
   root belongs to that repo. For `gitAllowed: false`, open a second temp
   directory outside the session root as the explorer `root` (for example
   through the tab record's `root`; `fs_git_marks_test.go` requests
   `root=<outside>` the same way). Mount that explorer with `local: true`: the
   sort/group harness passes `local: false`, and `assets/files.js` then drops
   the tab record's `root` and lists the session root. Assert
   `data-marks="unavailable"` on the outside rows before checking that no mark
   exists, or the check passes on unfixed code. Check the side tree in a
   non-column view with the pane at least 640px wide, since it is hidden
   otherwise. Before an absence check, wait for `data-marks` to leave
   `pending`. Cover:
   - (a) a folder outside every session root (`gitAllowed: false`) has zero
     `.gmk` nodes and no `'—'` mark in Miller, details and side tree, and a
     non-git folder inside a root has none either;
   - (b) in a git repo with modified, untracked and changed-directory entries,
     each `.gmk` box lies within its 22px row's vertical bounds on the same
     line as the name, marked and unmarked file and directory rows have equal
     height and name x position, and marks do not overlap name or chevron;
     include a details width at or below 360px;
   - (c) marks remain after a re-render (selection, sort or view switch), and
     git to non-git navigation leaves no stale `.gmk` on rows of the non-git
     listing.

Verification, from `agents-plugin-tool/`:

```bash
node frontend/build.mjs --install
python3 scripts/generate-package-assets.py
WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser ./internal/wsdashboard -count=1 -v \
  -run '^(TestFilesExplorer.*|TestExplorerCompactLayout|TestExplorerSidebarTone|TestFilesSortGroupBrowser)$'
go test ./internal/frontendcontract -count=1
(cd frontend && npm run verify)
```

The `browser` tag is required: `TestFilesExplorerInstances`,
`TestFilesSortGroupBrowser` and the new acceptance are not compiled without it.
The browser tests must run, not skip. No windowed or headful browser, and no
unfiltered `-tags browser` sweep.

### Result (94d3cec4d7) - 2026-12-26

Landed in `ee060b91e8` (fix and tests) and `94d3cec4d7` (test-only wait fix).

- Unavailable marks draw nothing; only the pending `'…'` is still a placeholder.
- Miller and Details have a trailing 14px mark track per (9531), so marks stay on
  the 22px row at every breakpoint.
- Tree rows start with the chevron, and directory rows draw their marks on every
  render. `rowEl`, `directoryEntry` and `patchMarks` share one closure-local
  helper, `appendMark`.
- The `overlayUnsupported` branch clears `marksPending` and repaints once per
  listing.

Reproduction: every cause held on base `e406e9e11d`. The browser acceptance
reported 303 failed checks there. The stale `'…'` on an unsupported route was
reproduced in the VM fixture, not in a browser.

Verification on the final content: the ticket's browser pattern passes (13 tests,
none skipped); `npm run verify`, the `internal/frontendcontract` package, the
asset parity check, `TestBoardJSONGoldenParity` and
`TestCSSClassesDoNotCollideAcrossModules` pass. Before and after captures were
compared by eye.

`TestFilesSortGroupBrowser` failed 5/5 on the base files as well. It read the
date groups before the git overlay had added the deleted file. Holding the
overlay route confirmed the cause; with a condition wait it passes 5/5.

Review: correctness, fit, test and performance at large over
`e406e9e11d..94d3cec4d7`, all clean. Optional Minors left as they are: a redundant
`patchMarks` pass when the unsupported branch runs inside `render()`, a test
helper that duplicates `writeFile`, and no mark geometry check at 481-600px.
