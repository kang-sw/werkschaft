---
title: "워크트리 목록 취소·병렬화 및 종료 세션 gitWatcher 제외"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: af2c34d5b8774beb
sage-review-completeness-reviewed: af2c34d5b8774beb
completed: 2026-12-08
---

# Worktree List Cancellation/Parallelization and Ended-Session gitWatcher Exclusion

## Background

Live performance diagnosis on 2026-12-08 (Windows with AhnLab V3) identified two independent read/polling bottlenecks in `ws/worktree.list` and dashboard session streams (Bug A, scoped to immediate no-risk fixes):

1. **`ws/worktree.list` orphan goroutine and 177x serial `git.exe` storm:**
   - `handleWorktreeList` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L353-L370`, dispatched from `agents-plugin-tool/internal/mcp/server_dispatch.go#L487-L488`) ignores the incoming request `ctx` and passes `context.Background()` (`#L365`) with no timeout to `listPoolWorktrees` (`agents-plugin-tool/internal/mcp/worktree_list.go#L131-L150`).
   - `listPoolWorktrees` iterates serially (`#L142-L147`) and calls `describePoolWorktree` (`#L152-L210`), which spawns 4 serial `git.exe` processes per linked worktree:
     1. `worktreeAdminDir` -> `git rev-parse --absolute-git-dir` inside `readWorktreeMarker` (`agents-plugin-tool/internal/mcp/worktree_marker.go#L44`, `worktree_lease.go#L39-L45`),
     2. `wsgit.PorcelainPaths` -> `git --no-optional-locks status --porcelain -z` (`agents-plugin-tool/internal/wsgit/worktree.go#L21-L22`),
     3. `wtRun(..., "log", "-1", "--format=%ct", "HEAD")` (`worktree_list.go#L178`),
     4. `worktreeAdminDir` -> `git rev-parse --absolute-git-dir` a **second** time inside `readWorktreeLease` (`worktree_lease.go#L97`).
   - On 44 pooled worktrees under Windows V3 (where every process spawn and file open pays scanner overhead), `worktree.list` triggers `1 + 44 * 4 = 177` serial `git.exe` spawns, exceeding the 180s MCP timeout and leaving an orphaned goroutine running unattended for minutes after the caller timed out.
   - Meanwhile, `wsgit.worktreeAdminDirNoSpawn` (`agents-plugin-tool/internal/wsgit/worktree_released.go#L34-L56`) already resolves `.git` directories and `gitdir:` pointers in Go without spawning `git`, handling forward-slash and relative paths, and is already used by `WorktreeReleaseLock` (`agents-plugin-tool/internal/wsgit/worktree_lock.go#L30`) and `CheckoutRegistrationGone` (`worktree_released.go#L154-L172`).

2. **`gitWatcher` polling on ended historical sessions:**
   - `handleSessionEvents` (`agents-plugin-tool/internal/wsdashboard/sse.go#L313,L324-L339`) sets `gitWatch := d.git != nil && s.Project != "" && only.has(regionGit)` without checking `s.EndedAt == ""`.
   - Opening a closed historical session tab rooted at an old worktree registers a `gitWatcher` viewer (`agents-plugin-tool/internal/wsdashboard/gitbadge.go#L357-L382`) and polls `git status --porcelain=v2` every 3–5 minutes (`gitReadInterval = 3 * time.Minute` at `gitbadge.go#L54`, `gitSafetyInterval = 5 * time.Minute` at `git_metadata.go#L16`) for as long as the tab remains open.

## Decisions

1. **Owner Scoping Decision (`(2898)=a`, `(2904)=a`, 2026-12-08):**
   - Scope this ticket strictly to the immediate, low-risk fixes:
     1. Propagate request cancellation/timeout (`30s`), eliminate redundant `rev-parse` spawns via `wsgit.WorktreeAdminDirNoSpawn` + shared `adminDir`, and bound `listPoolWorktrees` worker concurrency to 4.
     2. Exclude ended sessions (`s.EndedAt != ""`) from `gitWatcher` polling in `wsdashboard/sse.go`.
   - **Out of Scope (Explicitly Deferred per `(2904)=a`):** Idle pooled worktree caps and automatic LRU eviction/retirement (including any `pre_remove` hook policy) are intentionally deferred to a separate backlog item so this ticket ships fast with zero eviction or retirement risk.

2. **Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`:
   - **MCP tool signatures & JSON shapes:** `worktree.list` keeps identical tool name, arguments, schema, and JSON/text output fields (`worktree_list.go#L19-L61`).
   - **Admin files & git contracts:** `ws-worktree-lease.json` (`worktree_lease.go#L21-L35`) and `ws-worktree-profile.json` (`worktree_marker.go#L19-L39`) schemas and read paths are unchanged; `wsgit.WorktreeAdminDirNoSpawn` preserves raw path resolution without `os.Stat` so `CheckoutRegistrationGone` (`worktree_released.go#L154-L172`) keeps identical missing-admin-dir semantics (`worktree_released_test.go#L176`).
   - **Dashboard SSE/HTML:** Skipping `d.git.watch` when `s.EndedAt != ""` changes no HTTP/WebSocket/SSE schema, snapshot field, config manifest, or registration format.

3. **No-Spawn Admin Directory Split (`wsgit` vs `mcp`):**
   - Keep `wsgit.WorktreeAdminDirNoSpawn` (`worktree_released.go#L34-L56`) pure path-resolution (plus `filepath.Clean(dir)` when non-empty) with **no `os.Stat` existence check** inside `wsgit`, preserving `CheckoutRegistrationGone` when a `.git` file points to a deleted admin directory.
   - Perform the `os.Stat(dir)` directory-existence check exclusively in `mcp`'s `worktreeAdminDir` (`worktree_lease.go#L39-L45`), falling back to `wtRun(ctx, runner, wtPath, "rev-parse", "--absolute-git-dir")` only when `GIT_DIR != ""`, `WorktreeAdminDirNoSpawn` returns `""`, or `os.Stat` fails.
   - Resolve `adminDir` once in `describePoolWorktree` (`worktree_list.go#L152-L210`) via shared `readWorktreeMarkerFromDir` / `readWorktreeLeaseFromDir`, reducing normal per-worktree `git` spawns from 4 to 2 (`status --porcelain -z` + `log -1 --format=%ct HEAD`), and also cutting `readDashboardPool` (`dashboard_worktrees.go#L118-L135`) from 3 spawns per worktree to 1.

4. **Bounded Concurrency & Cancellation Semantics in `worktree.list`:**
   - Bound `handleWorktreeList` (`server_dispatch_git_worktree.go#L353`) with `context.WithTimeout(ctx, 30*time.Second)` (well below the 180s MCP request timeout) and propagate `ctx` into `listPoolWorktrees`.
   - Use a fixed 4-worker pool (`worktreeListConcurrency = 4`) writing to pre-allocated slice slots before sorting by `Path`, giving ~4x speedup on multi-worktree pools without saturating Windows V3 or disk I/O.
   - Check `ctx.Err()` rather than swallowing subprocess cancellation into per-entry `Warnings`, so client disconnect or timeout terminates in-flight `git` processes cleanly and returns `ctx.Err()`.

5. **Ended-Session `gitWatcher` Exclusion (`wsdashboard/sse.go#L313`):**
   - Gate `gitWatch` on `s.EndedAt == ""`: ended historical sessions do not call `d.git.watch` or `d.git.watchFresh`, so they start no `gitWatcher` goroutine and trigger no 3–5 minute `git status` polling.
   - `gitWatch` is evaluated once when the SSE/WebSocket stream opens (`sse.go#L298-L313`): if an ended session is later resumed (`EndedAt` clears) while an already-open tab stays connected, periodic `gitWatcher` polling resumes on stream reconnect.
   - When `s.EndedAt != ""` and no live session watches `s.Project`, `d.git.badge(view.Project)` (`gitbadge.go#L440-L451`) returns `&GitBadge{State: gitPending, Root: root}` (0 `git` spawns). `dashboard-gitpage.js#L70-L95` already handles `data-state="pending"` cleanly without marking `data-norepo`, opening the Git page explicitly still serves on-demand `GET /s/<reply-id>/git/status` (`gitdrawer.go#L161-L175`) without starting background polling (`POST /s/<reply-id>/git` at `gitbadge.go#L554-L575` is a 204 no-op when unwatched; `d.git.follow` at `gitbadge.go#L404-L426` is already a no-op when `r == nil || r.viewers == 0`).

6. **Mandatory owner scope override (2026-12-08 12:06 KST):**
   - owner dropped ended-session gitWatcher edit. Omit the `wsdashboard/sse.go` guard and every related gitWatcher/SSE test. Phase 1 implements only the worktree-list admin-dir optimization, request cancellation/30s timeout, and bounded four-worker listing. This overrides the earlier ended-session scope and verification entries.
   - Preserve hosted callers' Git environment semantics as well as the daemon `GIT_DIR` guard: `Server.gitRunner` uses the caller environment (`internal/mcp/process_env.go:411-416,460-462`), and `ExecRunner` applies its `Env` overlay (`internal/wsgit/git.go:33-52`). Admin discovery must fall back to Git for a caller/runner `GIT_DIR` override too.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- **Windows V3 verification policy:** Do NOT run `go test` or heavy Go builds locally on Windows V3. Run all Go build/test verification on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- **Testing synchronization (`ai-docs/manuals/testing.md`):** Use event-driven synchronization and `wstestutil.Wait` / `waitFor` helpers — never raw `time.Sleep` or hardcoded sub-second failure windows (must pass `TestTestwaitRatchet`).

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `internal/wsgit/worktree_released.go`, `worktree_lock.go`, `internal/mcp/server_dispatch.go`, `server_dispatch_git_worktree.go`, `worktree_lease.go`, `worktree_list.go`, `worktree_marker.go`, `internal/wsdashboard/sse.go` |
| scope.surface | cross-module | Touches `wsgit`, `mcp`, and `wsdashboard` packages |
| scope.new_public_symbol | yes | Exports `wsgit.WorktreeAdminDirNoSpawn` from `internal/wsgit/worktree_released.go` for reuse by `internal/mcp` |
| scope.new_type_contract | no | No new MCP tool, JSON schema field, config key, or wire contract |
| scope.test_surface | existing | Extends `worktree_released_test.go`, `worktree_list_test.go`, and `gitbadge_test.go`, and updates `return_shape_git_worktree_test.go` signature |
| complexity.reuse_points | confirmed | Verified `wsgit.worktreeAdminDirNoSpawn`, `CheckoutRegistrationGone`, `handleWorktreeList`, `listPoolWorktrees`, `describePoolWorktree`, `sessionStore.recordMtime`, and `gitWatcher` in source |
| complexity.side_effect_risk | low | Read-only listing cancellation/parallelism, no-spawn path resolution, and skipping background polling on ended sessions |
| risk.correctness | moderate | Cancellation must return `ctx.Err()` without false per-entry warnings; `WorktreeAdminDirNoSpawn` must stay no-stat so `CheckoutRegistrationGone` preserves missing-admin behavior |
| risk.fit | low | Direct reuse of existing `wsgit` resolver, sibling handler `ctx` signature, and `sse.go` stream-open `gitWatch` gating |
| risk.test | low | Deterministic counting runner, canceled-`ctx`, worker-pool order, and ended-session `gitWatcher` tests run on `w5090` with `-race` |
| risk.security_or_contract | low | T0 transparent across versions; zero wire, config, or persisted format changes |

## Phases

### Phase 1: Cancelable, No-Spawn, Bounded-Parallel `ws/worktree.list` & Ended-Session `gitWatcher` Skip

1. **Export no-spawn admin-dir resolution (`wsgit`) with `os.Stat` guard in `mcp` only:**
   - In `agents-plugin-tool/internal/wsgit/worktree_released.go#L31-L56`, export `WorktreeAdminDirNoSpawn(target string) string` (updating call sites in `worktree_lock.go#L30` and `worktree_released.go#L65,L99,L166`) and return `filepath.Clean(dir)` for resolved non-empty paths. **Do NOT add an `os.Stat(dir)` existence check inside `WorktreeAdminDirNoSpawn`:** `CheckoutRegistrationGone` (`worktree_released.go#L154-L172`, tested by `worktree_released_test.go#L176`) relies on receiving the raw resolved path even when the admin directory does not exist on disk.
   - In `agents-plugin-tool/internal/mcp/worktree_lease.go#L39-L45`, update `worktreeAdminDir(ctx, runner, wtPath)` to try `wsgit.WorktreeAdminDirNoSpawn(wtPath)` first (unless `os.Getenv("GIT_DIR") != ""`), verify `info, err := os.Stat(dir); err == nil && info.IsDir()` here in `mcp`, and fall back to `wtRun(ctx, runner, wtPath, "rev-parse", "--absolute-git-dir")` when no-spawn returns `""` or the `os.Stat` check fails.
   - Extract `readWorktreeMarkerFromDir(wtPath, adminDir string)` (`agents-plugin-tool/internal/mcp/worktree_marker.go#L43-L60`) and `readWorktreeLeaseFromDir(adminDir string)` (`agents-plugin-tool/internal/mcp/worktree_lease.go#L96-L113`), and call `worktreeAdminDir` once in `describePoolWorktree` (`worktree_list.go#L152-L210`), sharing `adminDir` across both reads. In normal pools, per-worktree `git` spawns drop from 4 to 2 (`status --porcelain -z` + `log -1 --format=%ct HEAD`), and `readDashboardPool` (`dashboard_worktrees.go#L118-L135`) also drops from 3 spawns per worktree to 1.

2. **Propagate `ctx`, bounded timeout, and bounded parallelism in `worktree.list`:**
   - Update `handleWorktreeList` signature in `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L353` to `handleWorktreeList(ctx context.Context, id json.RawMessage, args map[string]any) response`, pass `ctx` at `server_dispatch.go#L488`, and update the test call site at `return_shape_git_worktree_test.go#L87`.
   - Wrap `ctx` in `handleWorktreeList` with `const worktreeListTimeout = 30 * time.Second` (`ctx, cancel := context.WithTimeout(ctx, worktreeListTimeout); defer cancel()`), and pass `ctx` into `listPoolWorktrees` instead of `context.Background()` (`#L365`).
   - In `listPoolWorktrees` (`agents-plugin-tool/internal/mcp/worktree_list.go#L131-L150`):
     - Collect eligible `worktreeEntry` items into a slice, pre-allocate `results := make([]worktreeListEntry, len(eligible))`, and process them via a worker pool capped at `const worktreeListConcurrency = 4` (or `min(4, len(eligible))`), writing each result to `results[idx]` before `sort.Slice` by `Path`. (`s.sessions.recordMtime` at `session_auth.go#L490-L503` performs read-only `readRecord` + `os.Stat` and is safe under concurrent reads.)
     - Stop scheduling new entries and return `ctx.Err()` if `ctx.Err() != nil` (both before starting work and after workers join) so caller disconnect or timeout terminates cleanly instead of returning partial entries filled with `context canceled` warnings.

3. **Skip `gitWatcher` polling on ended historical sessions (`wsdashboard/sse.go`):**
   - In `handleSessionEvents` (`agents-plugin-tool/internal/wsdashboard/sse.go#L298-L313`), change line 313 to:
     `gitWatch := d.git != nil && s.Project != "" && s.EndedAt == "" && only.has(regionGit)`
   - Note: `gitWatch` is evaluated once when the SSE/WebSocket stream opens (`#L313`); if an ended session is later resumed (`EndedAt` clears) while an already-open tab stays connected, periodic `gitWatcher` polling resumes on stream reconnect.
   - Leave live-session `gitWatch`, `d.git.badge(view.Project)` (`gitPending` when unwatched), `d.git.follow` (no-op when unwatched), and on-demand `GET /s/<reply-id>/git/status` (`gitdrawer.go#L161-L175`) unchanged.

4. **Tests, Acceptance Criteria & `w5090` verification:**
   - Extend `agents-plugin-tool/internal/wsgit/worktree_released_test.go`: unit tests for `WorktreeAdminDirNoSpawn` (`.git` dir, linked relative `gitdir: ../...`, linked forward-slash/Windows `gitdir:`, missing/invalid `.git`) and confirm `TestCheckoutRegistrationGone` still passes unchanged.
   - Extend `agents-plugin-tool/internal/mcp/worktree_list_test.go`:
     - Counting `wsgit.Runner` test verifying `describePoolWorktree` spawns at most 2 `git` commands per worktree (0 `rev-parse` calls), and fallback test when `.git` is missing/invalid.
     - Cancellation/timeout test verifying a pre-canceled or short-deadline `ctx` passed to `handleWorktreeList` / `listPoolWorktrees` aborts promptly and returns `ctx.Err()` rather than swallowing cancellation into warnings.
     - Parallel order & correctness test over multiple worktrees verifying deterministic `Path`-sorted output and identical facts to serial execution.
   - Extend `agents-plugin-tool/internal/wsdashboard/gitbadge_test.go`: verify an ended session (`Registration{EndedAt: "..."}`) opening `/s/<reply-id>/events` creates 0 `gitWatcher` roots (`watched(f.d.git) == 0`) and triggers 0 `gitRead` calls while still serving the stream cleanly, while a live session continues watching normally.
   - Run full `w5090` verification across touched packages + `wstestutil` ratchet:
     `D:/sys_lock.sh remote w5090 parallel-run ticket-a 15 --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsgit ./internal/mcp ./internal/wsdashboard ./internal/wstestutil'`

### Result (9c130d3c6) - 2026-12-08

Implemented Phase 1's worktree-list scope in `9c130d3c6ad3239b69f608f2de58bea076e384cf`.

- **Owner override:** owner dropped ended-session gitWatcher edit. No `internal/wsdashboard/sse.go` changes or SSE/gitWatcher tests were made; the earlier ended-session plan and acceptance entries are superseded by Decision 6.
- Exported `wsgit.WorktreeAdminDirNoSpawn`, preserving resolution when the referenced admin directory is missing. MCP alone checks that the resolved target is a directory before using the fast path. Marker and lease reads share one admin-dir resolution.
- Preserved caller Git environment semantics by falling back for effective `ExecRunner.Environ`/`Env` `GIT_DIR` overrides, in addition to the daemon environment guard.
- Propagated request context with a 30-second handler timeout. Listing uses at most four workers, joins them before returning cancellation, returns no partial entries on cancellation, and sorts completed entries by `Path`. Existing background trash-sweep lifecycle is unchanged.
- New event-gated tests verify cancellation during discovery/status/log, expired handler context, bounded concurrency, identical serial facts and deterministic ordering, fallback behavior, and real marker/lease reads. Counting-runner evidence: normal description **4 -> 2 Git commands per worktree** (zero rev-parse); fallback uses three commands with one shared rev-parse; dashboard fixture uses **4 total commands for three entries vs baseline 10**. Four concurrent workers produced nine sorted entries matching serial facts. Tests are in a new sibling `worktree_list_parallel_test.go` rather than enlarging the existing list test file.

**Verification:** All Go checks ran on `w5090` through `D:/sys_lock.sh remote w5090 parallel-run`, with `--sync` inside the slot and the local checkout clean and frozen at the source commit. No local Go tests or heavy builds ran. Full fetched outputs were read; logs are retained locally under ignored `.tests/worktree-list/`.

| Remote command (from agents-plugin-tool; WS_MCP_NAMESPACE unset) | Evidence |
|---|---|
| `go test -v -count=1 -run "Worktree\|Pool\|PorcelainPaths\|ReturnShape" ./internal/wsgit/... ./internal/mcp/...` | `targeted.log`: 397 PASS records including subtests, **0 FAIL / 0 SKIP**, three package summaries OK |
| Same command with `-race` | `race.log`: 397 PASS records including subtests, **0 FAIL / 0 SKIP**, three package summaries OK; no race reports |
| `go test -v -race -count=1 -run "^TestTestwaitRatchet$" ./internal/wstestutil/...` | `ratchet.log`: 1 PASS, **0 FAIL / 0 SKIP**; parsed 2884 test files |
| `go test -v -race -count=1 -run "CheckoutRegistrationGone\|ContainingCheckouts\|BoundBeforeRelease" ./internal/wsgit/...` | `registration-regression.log`: 4 PASS, **0 FAIL / 0 SKIP**; existing missing-admin regression unchanged |
| `go vet ./...` | `vet-linux.log`: exit 0, no diagnostics |
| `GOOS=windows go vet ./...` | `vet-windows.log`: exit 0, no diagnostics |

The primary remote job `e9534e0601a7432a82767fc23c3b58b8` and supplemental job `9188b5827a7e4223af1a82b6684b9a77` both exited 0. Remote frontend/package asset preparation also exited 0; generated assets were not committed. Local gofmt and `git diff --check` passed.

**Independent review:** `code-review-lite` independently inspected `develop...HEAD` at the source commit. Verdict **clean**, no Critical/Important findings; full artifact read: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@439570fb/review-paths/d43b6c49-01-findings.md`.

**Compatibility:** T0; tool schemas, JSON shapes, marker/lease formats, and registration-removal semantics remain unchanged. The final ticket-only closure does not change verified source inputs.

**Unresolved:** none.

**Omitted:** ended-session gitWatcher edit and all related tests per owner override; live-daemon worktree.list and Windows latency measurements per owner prohibition; merge/push reserved for the lead.
