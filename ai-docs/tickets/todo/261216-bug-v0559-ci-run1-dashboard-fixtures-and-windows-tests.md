---
title: v0.55.9 CI Run 1 대시보드 JS 픽스처 4건 및 Windows 테스트 3건 정합성 수정
---

# Fix v0.55.9 CI Run 1 Dashboard JS Fixtures and Windows Test Assumptions

## Background

During v0.55.9 GHA CI Run 1 (`ws-mcp-ci.yml` run `#49575781759` at `release/0.55.9` `1d3974496e516f03f48d056bcd1f1dfa09c79494`), seven deterministic test-only failures occurred across Ubuntu and Windows shards. Forensic inspection confirmed all seven are test-fixture or Windows test-assumption bugs with zero production defects, and all seven affected files are identical between `release/0.55.9` (`1d3974496e51`) and `develop` (`26406dda6125`) so the landed fix cherry-picks cleanly onto `release/0.55.9`.

### Dashboard JS / sandbox fixture drift (4 files, Ubuntu + Windows)

1. `TestRailDragTrackpadRelease` (`agents-plugin-tool/internal/wsdashboard/rail_drag_trackpad_test.go:16-23`): extracts `rdMove` and `rdEnd` from `assets/dashboard-rail-interactions.js`, where `rdEnd` now calls `rdMigMark(null)` (`:602`, `:838`), causing `ReferenceError: rdMigMark is not defined` because the test stub list at `:23` omits `rdMigMark`.
2. `TestBoardFrameBands` (`agents-plugin-tool/internal/wsdashboard/board_frame_bands_browser_test.go:30-32`): extracts `topicBand` from `assets/dashboard-frames.js`, where `topicBand` now calls `topicProject(t)` (`:321`, `:327`), causing `ReferenceError: topicProject is not defined` (sibling tests `frontend-viewport-first-switch.test.js:124` and `testdata/panel-freeze.test.cjs:594` already extract `topicProject`).
3. `TestChatStreamQuestionCardsUnit` (`agents-plugin-tool/internal/wsdashboard/question_cards_test.go:19-36`): extracts hydration and live resync functions from `assets/dashboard-wbupdate-cards.js` without extracting `wbUpdateGroupHeld` (`:102`, called at `:111`) or `wbUpdateHeld` (`:105`, called at `:224`), causing `ReferenceError: wbUpdateGroupHeld is not defined` (sibling tests already extract both helpers).
4. `TestCompanionChoiceContracts` (`agents-plugin-tool/internal/wsdashboard/testdata/harness-switch-env.cjs:159-164,221-224`, shared by `frontend-companion-choice.test.js:11` and `frontend-harness-switch.test.js:13`): evaluates `assets/dashboard-leads.js:435` which calls `doc.addEventListener("click", ...)`, causing `TypeError: doc.addEventListener is not a function` because `ctx.doc` omits `addEventListener` while `document` and `window` define it.

### Windows Go test-assumption defects (3 files, Windows shards)

5. `TestFrontendErrorWarmAppendAndClose` (`agents-plugin-tool/internal/wsdashboard/frontend_error_route_test.go:354-359`): asserts `errors.Is(handle.Stat() err, os.ErrClosed)` after closing the logger (`frontend_error_log.go:114-123`). On Windows, `handle.Stat()` returns a native `GetFileType ... The handle is invalid.` error rather than `os.ErrClosed`, causing the test to misreport the closed handle as still open.
6. `TestPackedRefsLockPersistentLinkedWorktree` & `TestPackedRefsLockRealGitDeleteClassification` (`agents-plugin-tool/internal/wsindex/packed_refs_lock_test.go:214,241-246,275,278,315-317,462`):
   - Compares Git's forward-slash `commonDir` output (`client.go:82-86`) byte-for-byte against `filepath.EvalSymlinks` native Windows backslashes at `:245`.
   - Searches for raw unescaped `lockPath` at `:214`, `:275`, `:315`, and `:462` inside diagnostics formatted with `%q` (`packed_refs_lock.go:84`), and performs an unquoted negative per-worktree path check at `:278`.
7. `TestSessionMigrationLeasedWorktreesUncertain/ram=false/admin` (`agents-plugin-tool/internal/mcp/session_migration_stores_test.go:1167-1174`): calls `os.WriteFile(marker, ...)` (`O_CREATE`) to corrupt Git's existing hidden `.git` association file, which fails on Windows with `Access is denied.` during fixture setup before reaching production `LeasedWorktrees`. The repository already documents and solves this exact Windows hidden-`.git` overwrite pattern at `agents-plugin-tool/internal/wsdashboard/rail_worktree_admission_test.go:76-85` using `os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)`.

## Decisions

- **Test-only repair preserving all production semantics (auto-proceed bug/test fix):** Change zero production files; repair only the seven affected test/fixture files while keeping every production contract (`rdMigMark`, `topicProject`, `wbUpdateGroupHeld`/`wbUpdateHeld`, `doc.addEventListener`, `frontend_error_log.go` close behavior, `packed_refs_lock.go` `%q` quoting, `worktree_lease.go` / `session_migration_stores.go` admin resolution) intact.
- **Closed-handle check (`frontend_error_route_test.go:355`):** Replace `handle.Stat()` with `if _, err := handle.Write(nil); !errors.Is(err, os.ErrClosed)` while preserving the late-request `503` and unchanged-log-content assertions (`:358-359`).
  - *Rejected:* Skipping the test on Windows or substring-matching locale-dependent Win32 `GetFileType` text (weakens coverage or breaks on non-English Windows locales).
- **Windows path normalization and `%q` diagnostic assertions (`packed_refs_lock_test.go`):** Normalize compared directories with `filepath.Clean` at `:245`, match `fmt.Sprintf("%q", lockPath)` at `:214`, `:275`, `:315`, and `:462`, and ensure the negative per-worktree path check at `:278` checks the quoted representation (as well as raw) so escaped Windows paths cannot slip past it.
  - *Rejected:* Removing `%q` from `packed_refs_lock.go:84` (alters production error formatting unnecessarily).
- **Hidden `.git` marker corruption without `O_CREATE` (`session_migration_stores_test.go:1169`):** Reuse the established `rail_worktree_admission_test.go:76-85` pattern (`os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)` + write `"broken"` + check write and close errors) without Windows skips or ACL mutations.
- **Complete sandbox stub/extraction parity (`wsdashboard` 4 test files):** Add `rdMigMark` no-op stub in `rail_drag_trackpad_test.go:23`; extract `topicProject` in `board_frame_bands_browser_test.go:30`; extract both `wbUpdateGroupHeld` and `wbUpdateHeld` in `question_cards_test.go:19-36`; add `addEventListener() {}` on `ctx.doc` in `testdata/harness-switch-env.cjs:159-162` (fixing both `frontend-companion-choice.test.js` and `frontend-harness-switch.test.js`).
- **Compatibility tier:** T0 transparent — test/fixture-only changes with zero runtime, API, or on-disk impact.

## Constraints

- Required manuals before editing (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- Strict scope: edit only the seven test/fixture files (no production source edits; no unrelated refactors) so the landed commit cherry-picks cleanly onto `release/0.55.9` (`1d3974496e51`).
- Keep Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), zero new waits/sleeps/per-test timeouts (`rule.unified-test-wait-criteria`), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (no `lane`; split heavy runs; use `exec.shell`/`exec.run` for narrow targeted `-run` checks).
- Follow `pref.lead-cut-codex-edgecase-loops`: run one clean independent `code-review-lite` pass without synthetic R2/R3 loops.

## Phases

### Phase 1: Repair 4 wsdashboard JS/sandbox fixtures and 3 Windows Go test assumptions

1. **Dashboard JS/sandbox fixtures (`agents-plugin-tool/internal/wsdashboard/`):**
   - `rail_drag_trackpad_test.go`: add `rdMigMark` no-op stub at the stub declaration list (`:23`).
   - `board_frame_bands_browser_test.go`: include `topicProject` in the extracted function list (`:30`).
   - `question_cards_test.go`: include both `wbUpdateGroupHeld` and `wbUpdateHeld` in the extracted helper list (`:19-36`).
   - `testdata/harness-switch-env.cjs`: add `addEventListener() {}` on `ctx.doc` (`:159-162`), covering both `frontend-companion-choice.test.js` and `frontend-harness-switch.test.js`.
2. **Windows Go test assumptions:**
   - `agents-plugin-tool/internal/wsdashboard/frontend_error_route_test.go`: replace `handle.Stat()` closed-handle check (`:355`) with `handle.Write(nil)` checking `errors.Is(err, os.ErrClosed)` while preserving `:358-359`.
   - `agents-plugin-tool/internal/wsindex/packed_refs_lock_test.go`: compare `filepath.Clean` paths at `:245`, match `fmt.Sprintf("%q", lockPath)` at `:214`, `:275`, `:315`, `:462`, and ensure `:278` checks both quoted and raw per-worktree paths.
   - `agents-plugin-tool/internal/mcp/session_migration_stores_test.go`: replace `os.WriteFile` on the existing `.git` file (`:1169`) with `os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)` + `"broken"` write + write/close error checks matching `rail_worktree_admission_test.go:76-85`.
3. **Verification:**
   - `gofmt -l`, `go vet ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...`, `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...`.
   - Local macOS Go + Node targeted tests:
     - `go test -count=1 -run '^(TestRailDragTrackpadRelease|TestChatStreamQuestionCardsUnit|TestFrontendErrorWarmAppendAndClose)$' ./internal/wsdashboard`
     - `go test -tags browser -count=1 -run '^(TestBoardFrameBands|TestCompanionChoiceContracts)$' ./internal/wsdashboard` (with `env.playwright-local-path` vars if needed) and `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-choice.test.js agents-plugin-tool/internal/wsdashboard/frontend-harness-switch.test.js`
     - `go test -count=1 -run '^TestPackedRefsLock' ./internal/wsindex`
     - `go test -count=1 -run '^TestSessionMigrationLeasedWorktreesUncertain$' ./internal/mcp`
     - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Remote Windows verification via `exec.locked` on configured Windows profile (if reachable) for the three Windows Go tests (`TestFrontendErrorWarmAppendAndClose`, `TestPackedRefsLock.*`, `TestSessionMigrationLeasedWorktreesUncertain`) and `TestRailDragTrackpadRelease`/`TestChatStreamQuestionCardsUnit`.
   - Independent `code-review-lite` before reporting `done` + `next: merge`.
