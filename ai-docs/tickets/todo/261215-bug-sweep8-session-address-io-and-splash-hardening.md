---
title: "스윕 8 F1~F3 수선(SessionAddressContext 파일 I/O 경량화·Windows 스플래시 테스트 가드·런북 문서화)"
related:
  - 261214-feat-windows-daemon-startup-splash-and-desktop-progress
---

# Sweep 8 Repair: SessionAddressContext File I/O Budget, Windows Splash Test Guard, and Launcher Runbook Docs

## Background

Immediate Review Sweep 8 (`9c82f0d3416717c3e334d74cc834a08cafec24d7..ebdcb4bbdeada9a47372021c59e7c5c8dec08640`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/378a859d-01-findings.md`) returned `outcome: fix` with 1 pre-existing Critical (`S1`: `TestPooledSummaryActionIODelta`, already fixed on `develop` at `564e8e595906` by `261215-bug-sweep4-expiry-race-and-test-hardening`) and 3 in-range Important findings (`F1`–`F3`), alongside tightly coupled Minor cleanups (`M2`, `M3`, `M4`, `M6`, `M7`, `M9`, `M14`) in the same files:

1. **F1 (`ai-docs/manuals/ws-mcp.md`):** `## Launcher Environment` (`ws-mcp.md:2757-2780`) lists sibling internal opt-ins (`WS_MCP_DAEMON_START_SERVE`, `WS_MCP_LAUNCHER_START_LOCK_HELD`, `WS_MCP_DAEMON_JOB_LIFETIME`) but omits `WS_MCP_DAEMON_START_PROGRESS` and `WS_MCP_DAEMON_NO_SPLASH`. The daemon-start protocol section (`ws-mcp.md:2488-2504`) still says callers read only the identity and outcome lines without documenting the optional `{"startup_progress":{"stage":...,"seq":...,"total":...}}` stdout lines emitted before the outcome line or the internal `startup-splash` helper subcommand (and `proxy.go:531-536` `os.Setenv(NO_SPLASH)` inheritance into daemon descendants, `M7`).
2. **F2 (`agents-plugin-tool/internal/wsdashboard/session_address.go`, `workspace_drop.go`, `session_address_test.go`, `agents-plugin-tool/internal/wsagent/runner.go`):** `liveWorktreeBranch` (`session_address.go:44,53-69`) invokes full `resolveGitDirs(worktree)` (`git_metadata.go:71-171`) on every `SessionAddressContext` call — running on every hosted turn admission, steer, companion live steer, and squad-live fan-out — and discards `dirs.localStamp` after ~18 filesystem touches (`os.Stat`, parent-walk `Lstat(.git)`, `ReadFile(.git)`, `ReadFile(commondir)`, `filepath.WalkDir` over `refs`/`worktrees`/`reftable`, `Lstat` of `HEAD`/`index`/6 common metadata files, and SHA-256 hashing) solely to read `<admin>/HEAD`. This violates `ai-docs/manuals/performance.md` rules 4, 5, 7, and 8. Co-located minors sit on the same paths:
   - `M2` (`session_address.go:65`): in a reftable repository, `HEAD` contains `ref: refs/heads/.invalid`, so `strings.CutPrefix(..., "ref: refs/heads/")` returns `".invalid", true` and overrides the rail/registry branch.
   - `M6` (`wsagent/runner.go:160-162`): `Options.SessionAddressContext` doc comment still states it reads `"from RAM"` and `"must not ... perform filesystem work"`.
   - `M9` (`session_address.go:53-69` vs `workspace_drop.go:73-98`): `liveWorktreeBranch` and `workspaceDropBranch` duplicate `.git` / `<admin>/HEAD` branch parsing (and `workspaceDropBranch` only handles linked worktrees where `.git` is a regular file).
   - `M14` (`session_address_test.go:130-192`): subtests mutate `headPath` sequentially (order-dependent) and omit coverage for the `reg.Project == ""` fallback (`session_address.go:40-43`).
3. **F3 (`agents-plugin-tool/internal/wsdashboard/canonical_launch_windows_test.go:49,62`):** `TestCanonicalDaemonAndBothHolderImages` launches `ws-mcp dashboard --port 0` via `startLaunchDetached` inheriting `os.Environ()` without setting `WS_MCP_DAEMON_NO_SPLASH=1`, which can spawn a real topmost `startup-splash` GUI window on interactive Windows desktops whenever cold start exceeds 250ms, violating `261214-feat-windows-daemon-startup-splash-and-desktop-progress` Decision `(3858)` guard 5 ("zero real GUI windows spawned during `go test`"). Codebase grep across `*_windows_test.go` confirms this is the only Windows test launching `"dashboard"` directly.
4. **Adjacent `M3` & `M4` (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:41-52,407-409`):** `OnStartupProgress: reportStage,` has extra `gofmt` alignment padding (`M3`), and `type dashboardServeHooks struct` was inserted between `// dashboardCommand runs...` and `func dashboardCommand` (`M4`).

## Decisions

- **Update `ai-docs/manuals/ws-mcp.md` for startup-progress and splash env vars and stdout lines (`F1`, `M7`):**
  - Add rows to `## Launcher Environment` (`ws-mcp.md:2757-2780`) for:
    - `WS_MCP_DAEMON_NO_SPLASH`: `"1"` or `"true"` disables the standalone `startup-splash` helper (`wssplash.EnvNoSplash`); set by `proxy.go` for `--desktop-start` / `--require-independent-lifetime` (inherited by serving daemon descendants, `M7`) and by `scripts/dev.py`.
    - `WS_MCP_DAEMON_START_PROGRESS`: `"1"` opt-in consumed and unset by `consumeDaemonStartProgressEnvironment()` (`cmd/ws-mcp/daemon_start_serve.go`), emitting non-blocking `{"startup_progress":{"stage":...,"seq":...,"total":...}}` JSON stdout lines ahead of the terminal outcome line; set by `desktop/electron/daemon-launch.cjs` alongside `--desktop-start`.
  - Update the daemon-start protocol section (`ws-mcp.md:2488-2504`) to document the optional `{"startup_progress":{...}}` stdout lines emitted between the identity line and the terminal outcome line when `WS_MCP_DAEMON_START_PROGRESS=1`, and briefly reference the internal `startup-splash` helper subcommand.
  - Rejected: modifying `ai-docs/manuals/release-compatibility.md` Scenario 52 (graded optional by fit reviewer; keep this repair focused on the invalidated runbook sections).
- **Replace `resolveGitDirs` in `liveWorktreeBranch` with a bounded cached `<admin>/HEAD` reader shared with `workspaceDropBranch` (`F2`, `M2`, `M6`, `M9`):**
  - Add a shared internal helper in `agents-plugin-tool/internal/wsdashboard/` that resolves `<worktree>/.git` (handling both `.git` directories for main worktrees and `.git` regular files with `gitdir:` pointers for linked worktrees, resolving relative `gitdir:` paths against `<worktree>`, without reading `commondir`, walking `refs`/`worktrees`/`reftable`, or computing SHA-256 fingerprints) and parses `<admin>/HEAD`:
    - `ref: refs/heads/<branch>` returns `<branch>, true`, except reftable sentinel `".invalid"` (`ref: refs/heads/.invalid`) which returns `"", false` (`M2`).
    - Detached HEAD, non-branch refs, empty/whitespace content, or unreadable files return `"", false`.
  - Reuse this helper from both `liveWorktreeBranch` (`session_address.go`) and `workspaceDropBranch` (`workspace_drop.go`, preserving its existing empty-string return on errors/non-branch HEAD while gaining `.git`-directory main-worktree support and `.invalid` filtering, `M9`).
  - Cache `worktree -> headPath` in a bounded in-memory cache on `Daemon` (or package-local helper owned by `Daemon` / cleared cleanly on close, capped at a bounded entry limit to satisfy `ai-docs/manuals/performance.md` bounded-cache rules) so warm `SessionAddressContext` calls perform **at most 1 file operation** (`wsstate.ReadFile(headPath)`). On `os.ErrNotExist` (or read error) for a cached `headPath`, invalidate that entry and re-resolve once so recreated or moved worktrees never stick stale.
  - Route the helper's `Stat`/`ReadFile` calls through `wsstate` file-I/O wrappers (`wsstate.Stat` / `wsstate.ReadFile`, counted by `wsstate.FileIOCounters()`) so hot-path file-op counts are directly measurable and asserted in tests (`ai-docs/manuals/performance.md` rules 4, 5, 7, and 8).
  - Update the `Options.SessionAddressContext` comment in `agents-plugin-tool/internal/wsagent/runner.go:160-162` (`M6`) to state that implementations must not spawn subprocesses and must keep any filesystem lookup strictly bounded (at most a direct `<admin>/HEAD` read via cached admin path, never full git metadata walks or fingerprinting).
  - Rejected: keeping `resolveGitDirs` (18 file touches + `WalkDir` + SHA-256 per turn); removing live `HEAD` reading entirely (reintroduces stale branch addresses after `git checkout` / branch switches fixed in `0363b946`).
- **Harden `session_address_test.go` independence, edge cases, and `file_io` budget (`F2`, `M2`, `M14`):**
  - Refactor the `HEAD` subtests in `agents-plugin-tool/internal/wsdashboard/session_address_test.go:130-192` so each subtest creates its own independent temp worktree (eliminating sequential `headPath` mutation order dependence).
  - Add test cases for: (1) main worktree (`.git` directory) and linked worktree (`.git` `gitdir:` file), (2) reftable `ref: refs/heads/.invalid` falling back to rail/registry branch (`M2`), (3) `reg.Project == ""` fallback (`session_address.go:40-43`, `M14`), (4) cached `headPath` invalidation when a worktree's `.git` pointer changes or disappears, and (5) `wsstate.FileIOCounters()` delta assertions verifying warm `SessionAddressContext` performs `<= 1` file op (`file_io_read_file: 1`, `file_io_total: 1`) and cold miss performs `<= 3` file ops with zero `WalkDir`/`commondir`/common-file touches.
- **Set `WS_MCP_DAEMON_NO_SPLASH=1` in `canonical_launch_windows_test.go` (`F3`):**
  - Add `t.Setenv("WS_MCP_DAEMON_NO_SPLASH", "1")` next to `t.Setenv("WS_MCP_NAMESPACE", "")` in `agents-plugin-tool/internal/wsdashboard/canonical_launch_windows_test.go:49`, using the string literal so `wsdashboard` never imports `internal/wssplash`.
- **Clean up `cmd/ws-mcp/dashboard.go` formatting and doc-comment attachment (`M3`, `M4`):**
  - Run `gofmt` alignment on `OnStartupProgress: reportStage,` (`dashboard.go:407-409`) and move `type dashboardServeHooks struct` above `// dashboardCommand runs...` (`dashboard.go:41-52`) so the doc comment attaches directly to `func dashboardCommand`.
- **Compatibility tier: T0 (transparent).** Internal file-I/O optimization, test guard/hardening, formatting, and runbook documentation only; zero changes to MCP tool schemas, HTTP routes, wire formats, store shapes, or release manifests.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/` and edited directly for `F1`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Out of scope: unrelated Sweep 8 Minor follow-ups (`M1`, `M5`, `M8`, `M10`, `M11`, `M13`, `M15`, `M16`, `M17`) remain ledger follow-ups; keep this ticket tightly bounded to `F1`–`F3` and directly co-located `M2`/`M3`/`M4`/`M6`/`M7`/`M9`/`M14`.
- `agents-plugin-tool/internal/wsdashboard` must not import `agents-plugin-tool/internal/wssplash`; use the `"WS_MCP_DAEMON_NO_SPLASH"` string literal in `canonical_launch_windows_test.go`.
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): zero new unbaselined legacy waits; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).
- Verify Windows build/test compilation via `GOOS=windows go vet ./...` and `GOOS=windows go test -c ./internal/wsdashboard` (discarding the compiled test binary).

## Phases

### Phase 1: Fix Sweep 8 Important Findings (F1–F3) and Co-located Cleanups (M2, M3, M4, M6, M7, M9, M14)

1. **Launcher runbook documentation (`F1`, `M7`):**
   - Update `ai-docs/manuals/ws-mcp.md` `## Launcher Environment` table (`ws-mcp.md:2757-2780`) to document `WS_MCP_DAEMON_NO_SPLASH` (including descendant inheritance via `proxy.go`) and `WS_MCP_DAEMON_START_PROGRESS`, and update the daemon-start protocol section (`ws-mcp.md:2488-2504`) to document `{"startup_progress":{"stage":...,"seq":...,"total":...}}` stdout lines ahead of the outcome line and the internal `startup-splash` helper subcommand.
2. **Bounded cached `<admin>/HEAD` lookup & shared branch parser (`F2`, `M2`, `M6`, `M9`):**
   - Implement a shared `wsdashboard` helper resolving `<worktree>/.git` (directory or `gitdir:` file) to `<admin>/HEAD` using `wsstate` file-I/O wrappers and parsing `ref: refs/heads/<branch>` while rejecting reftable `".invalid"` (`M2`).
   - Wire `Daemon` (`session_address.go`) with a bounded `worktree -> headPath` cache (invalidating and re-resolving once on read error / missing `HEAD`) so `liveWorktreeBranch` no longer calls `resolveGitDirs`, keeping warm `SessionAddressContext` calls to `<= 1` file op and cold calls to `<= 3` file ops with zero `WalkDir`/`commondir`/SHA-256 work.
   - Refactor `workspaceDropBranch` (`workspace_drop.go`) to share the same helper (`M9`).
   - Update `Options.SessionAddressContext` doc comment in `agents-plugin-tool/internal/wsagent/runner.go` (`M6`).
3. **Tests & `file_io` budget assertions (`F2`, `M2`, `M14`):**
   - Make `agents-plugin-tool/internal/wsdashboard/session_address_test.go` subtests independent (no sequential `headPath` mutation), add coverage for main `.git` dir + linked `gitdir:` file, reftable `.invalid` fallback, `reg.Project == ""` fallback, stale cache invalidation, and `wsstate.FileIOCounters()` delta budget assertions (warm `<= 1`, cold `<= 3`).
   - Run targeted `workspace_drop` tests to verify shared helper behavior.
4. **Windows splash test guard & `dashboard.go` cleanups (`F3`, `M3`, `M4`):**
   - Add `t.Setenv("WS_MCP_DAEMON_NO_SPLASH", "1")` to `TestCanonicalDaemonAndBothHolderImages` in `agents-plugin-tool/internal/wsdashboard/canonical_launch_windows_test.go`.
   - Fix `gofmt` alignment on `OnStartupProgress: reportStage,` and move `type dashboardServeHooks struct` above `// dashboardCommand runs...` in `agents-plugin-tool/cmd/ws-mcp/dashboard.go`.
5. **Verification:**
   - Run `gofmt -l` on all touched Go files, `go vet ./...`, `GOOS=windows go vet ./...`, `GOOS=windows go test -c -o /dev/null ./internal/wsdashboard`, `go test -race -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (incl. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`), and targeted `go test -race -count=5 ./internal/wsdashboard -run 'TestSessionAddress|TestWorkspaceDrop|TestRailGitIdentity'` plus `go test -race -count=1 ./cmd/ws-mcp/...`.
