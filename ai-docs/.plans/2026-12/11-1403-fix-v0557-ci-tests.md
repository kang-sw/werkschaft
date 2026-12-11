# Brief: Fix 14 CI Test Failures from v0.55.7 Run 48714430932

## Context & Goal
`ws-mcp-ci.yml` Run `48714430932` on `release/0.55.7` (cut from `e6ce4e24a3`) failed on exactly 14 distinct Go/Node tests across 3 groups — all diagnosed as test-code/fixture issues with zero production bugs:
1. `TestWindowsTestStaticGuards` (`internal/wstestutil`) — 2 violations in `internal/werk/direct_file_approval_test.go`.
2. `TestAlarmBoardSnapshotNoActivityIO` (`internal/mcp`, Windows `mcp-2` shard) — process-global `wsstate.FileIOCounters()` interference / uninformative combined assertion.
3. 12 `internal/wsdashboard` Node VM / browser contract tests — stale fixtures/harnesses missing symbols or using obsolete header child indices introduced by `e69f5ea7c1` and `4a9d6a39c4` (`261210-feat-preview-card-region-capture-and-dom-lineage`).

Land clean, **test-only** fixes in ONE logical commit on `impl/develop/fix-v0557-ci-tests` so the commit can be merged to `develop` and cleanly cherry-picked onto `release/0.55.7`.

## Required Manuals & Constraints
- Read `ai-docs/manuals/testing.md` before modifying any Go tests.
- **Test-only scope:** Do NOT modify production code (`*.go` non-test, `assets/*.js`, `frontend/src/*` non-test). If you discover an actual production bug, stop and report instead of changing production files.
- **Do not run `git push`, `git merge`, or `git checkout`** of other branches. Work exclusively in `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious` on `impl/develop/fix-v0557-ci-tests`.
- **Exec lock discipline:** `ws/exec.locked` has NO `lane` parameter — never pass `lane`. Use `ws/exec.shell` for targeted `go test -run ...` commands; use `ws/exec.locked` only for heavy full-package `-race` runs.
- Do not stage `ai-docs/.plans/`.

## Exact Fixes Required

### Group 1: `TestWindowsTestStaticGuards` (1 test)
- File: `agents-plugin-tool/internal/werk/direct_file_approval_test.go` (lines 30 and 34).
- Replace both raw `filepath.EvalSymlinks(t.TempDir())` calls with `wstestutil.CanonicalTempDir(t)` (importing `agents-plugin-tool/internal/wstestutil`, matching `internal/wstestutil/wstestutil_test.go:218-227`).

### Group 2: `TestAlarmBoardSnapshotNoActivityIO` (1 test)
- File: `agents-plugin-tool/internal/mcp/whiteboard_audit_version_test.go` (around lines 90–170).
- Inspect `whiteboard_audit_version_test.go` and other `internal/mcp` tests that use `wsstate.FileIOCounters()` to see how `internal/mcp` isolates process-global file I/O counters (e.g., whether a serialization mutex/helper exists, whether sibling `t.Parallel()` tests or background goroutines bump `wsstate.FileIOCounters()`, or whether the test should assert test-local store/board counters plus an isolated or serialized file-I/O check).
- Ensure `TestAlarmBoardSnapshotNoActivityIO` remains a strong regression guard verifying that the no-alarm `OnLeadIdle` path performs zero alarm store operations, zero board reads/snapshots, and zero file I/O attributable to the idle path — without flaking under Windows parallel shard execution (`mcp-2`).
- Split the combined assertion at lines 148–153 so each counter reports exact before/after values individually if it ever fails.

### Group 3: 12 `internal/wsdashboard` Node VM / Browser Contract Tests
Inspect each file carefully and update the stale test fixtures/harnesses to match production contracts from `e69f5ea7c1` (`assets/dashboard-composer.js:132` `inlineRows`, `assets/dashboard-composer.js:7` `ctext`, `assets/dashboard-composer-delivery.js:229-236` `allNums`) and `4a9d6a39c4` (`assets/preview-edit.js:681-685` header action bar, `assets/preview.js:617` / `assets/preview-region.js:798` `regionTeardown`):

1. `agents-plugin-tool/internal/wsdashboard/note_images_test.go` (`TestBoardNoteImages`, `TestRestoreHeldKeepsTheNewestSendsAnswer`):
   - Supply production-compatible `inlineRows` helper in `noteImagesDOM` (returns `[]` when no inline editor, or queries rows from `inlineEditor()` matching `dashboard-composer.js:132`).
2. `agents-plugin-tool/internal/wsdashboard/board_incarnation_browser_test.go` (`TestComposerRestoredAnswerIncarnation`):
   - Supply `inlineRows` helper in its fixture.
3. `agents-plugin-tool/internal/wsdashboard/testdata/draft-merge.test.cjs` (`TestDraftRecoveryMerge`):
   - Supply `inlineRows` helper in its VM context.
4. `agents-plugin-tool/internal/wsdashboard/railscript_test.go` (`TestRailDraftRestore`):
   - Supply `inlineRows` helper in its prelude.
5. `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-cancel-fallback.test.cjs` (`TestSessionSwapCancelFallback`):
   - Supply `inlineRows` helper in its VM context (all 18 subtests must pass, zero unhandled rejections).
6. `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-audit-bootstrap-composer.test.cjs` (`TestSessionSwapAuditBootstrapComposer`):
   - Declare `ctext` (null or appropriate mock matching production `dashboard-composer.js:7`) before loading `dashboard-composer-selections.js`, AND supply `inlineRows` in the cancel/restore contexts. Verify all 23 subtests pass (fix any secondary stale fixture gap surfaced after `ctext`/`inlineRows`).
7. `agents-plugin-tool/internal/wsdashboard/testdata/preview-pane.fixture.cjs` (`TestFilesPreviewPane`):
   - Update Keep/Exit control lookup so it selects by stable class/attribute/text rather than obsolete `header.children[2]` / `header.children[3]` indices (matching `assets/preview-edit.js:681-685`).
8. `agents-plugin-tool/internal/wsdashboard/composer_toast_browser_test.go` and `conversation_follow_test.go` (`TestConversationSendRearmsBottomFollow`):
   - Fix the `allNums()` stub (around `composer_toast_browser_test.go:74`) so fixture-owned image numbers (e.g. from `imgs` array or inline rows) are returned instead of always `{}`, preserving the invalid-image validation path tested by `conversation_follow_test.go:98` without breaking any `composer_toast_browser_test.go` tests.
9. `agents-plugin-tool/internal/wsdashboard/testdata/composer-alarm.test.cjs` (`TestFrontendComposerAlarmContracts`):
   - Supply `allNums` helper to its extracted VM context so `/alarmclock` passthrough `sendMessageNow` succeeds (all 8 subtests must pass).
10. `agents-plugin-tool/internal/wsdashboard/testdata/gallery-view-state.test.cjs` (`TestGalleryViewStateHelpers`):
    - Supply `regionTeardown` (no-op or extracted from `preview-region.js`) in the `load()` VM context (all 16 subtests must pass).
11. `agents-plugin-tool/internal/wsdashboard/testdata/wide-explorer.test.cjs` (`TestWideExplorerRouting`):
    - Update Keep-button selection around line 414 to find the Keep button by stable class/attribute rather than stale `header.children[2]` (all 27 subtests must pass).

## Verification (Mandatory Before Commit)
Run inside `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious/agents-plugin-tool` with `CI=1`:
1. `CI=1 go test -count=1 ./internal/wstestutil` (must PASS, including `TestWindowsTestStaticGuards`).
2. `CI=1 go test -count=1 ./internal/werk` (must PASS).
3. `CI=1 go test -race -count=3 -run 'TestAlarmBoardSnapshot|TestWhiteboardAuditVersion' ./internal/mcp` (must PASS).
4. Run ALL 12 previously failing `internal/wsdashboard` tests plus `TestComposerToast` and `TestComposerInline`:
   `CI=1 go test -count=1 -run '^(TestBoardNoteImages|TestComposerRestoredAnswerIncarnation|TestDraftRecoveryMerge|TestRailDraftRestore|TestRestoreHeldKeepsTheNewestSendsAnswer|TestSessionSwapCancelFallback|TestSessionSwapAuditBootstrapComposer|TestFilesPreviewPane|TestConversationSendRearmsBottomFollow|TestFrontendComposerAlarmContracts|TestGalleryViewStateHelpers|TestWideExplorerRouting|TestComposerToast|TestComposerInline)' ./internal/wsdashboard`
5. Also sweep ALL other Node/JS VM tests in `internal/wsdashboard` (check `go test` tests that invoke `node` or `testdata/*.cjs`, plus `TestWindowsTestStaticGuards` again after all edits!) so ZERO stale fixtures remain anywhere in `internal/wsdashboard`!
6. Run `go vet ./...` (and `GOOS=windows go vet ./...` if fast) to verify clean compilation across platforms.
7. Commit all changes in ONE clean commit on `impl/develop/fix-v0557-ci-tests` with `## AI Context`, delete any leftover plan file if uncommitted (or leave `ai-docs/.plans/` unstaged; confirm `git status --short` is clean), and report the commit SHA, changed files, and exact verification commands/outputs.
