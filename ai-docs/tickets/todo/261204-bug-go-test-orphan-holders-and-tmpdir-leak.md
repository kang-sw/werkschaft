---
title: Go 테스트 고아 프로세스(holder·dashboard) 및 $TMPDIR 잔여 디렉토리 누수 수정
---

# Fix Go Test Orphaned Holder/Dashboard Processes and $TMPDIR Leaks

## Background

During live macOS diagnostics on 2026-12-04 (`fseventsd` 53 GB footprint investigation), two systemic Go test hygiene leaks were discovered on the developer host:

1. **34 orphaned Go test processes** (`ws-mcp-new holder serve`, `ws-mcp-dashboard`, and fake `claude` stubs) running continuously for **15 hours to 10 days 11 hours** out of `/var/folders/.../T/Test*` and `ws-mcp-cmd-test-home-*`.
2. **62,607 leftover top-level entries in `$TMPDIR`**:
   - `ws-mcp-test-config-*` (17,478 dirs)
   - `ws-mcp-test-cache-*` (11,781 dirs)
   - `wsagent-test-homes-*` (3,630 dirs)
   - `TestCompanionStdioHandoff*` (3,611 dirs)
   - `ws-notes-locks` (1,141 lock files)
   - `ws-mcp-cmd-test-home-*`

Codebase tracing identified three distinct root causes:

1. **Wrong holder directory in meta-cutover test cleanup (primary bug):**
   - `stopAllHoldersInDir` (`agents-plugin-tool/cmd/ws-mcp/meta_cutover_integration_test.go:146-170`) scans `filepath.Join(dir, "holders")`, whereas core Go holders actually persist their discovery state under `holders-go` (`agents-plugin-tool/internal/wsholdergo/discovery.go:167-185`).
   - Because holders are launched detached via `Setsid` on Unix (`internal/wsholdergo/bootstrap_unix.go:15-21`), the test cleanup at `meta_cutover_integration_test.go:345-353` misses every core holder and its fake `claude` child (`meta_cutover_integration_test.go:271-326`, which can sleep up to 180s under `WAIT_UNTIL_FILE`), leaving them orphaned after every run.
   - `startCutoverDaemon` (`:86-100`) only cleans the daemon process, and hard-kill cutover tests (`:1262-1267`) intentionally leave holders alive across daemon death.
2. **Detached dashboard successors lack process/process-group fallback teardown:**
   - Heavy dashboard tests (`agents-plugin-tool/cmd/ws-mcp/dashboard_heavy_test.go:31-35, 90-94, 159-162, 206-210, 332-335`) spawn detached `Setsid` `ws-mcp-dashboard` successors (`internal/wsdashboard/spawn.go:31-52`, `spawn_unix.go:11-23`) designed to outlive stdio `serve`.
   - `startServe` (`dashboard_test.go:253-267`) only kills the stdio process, and shared cleanup (`dashboard_test.go:130-155`) only requests shutdown via HTTP without a PID/process-group kill fallback when the endpoint is unreachable or the test fails/aborts.
3. **Suite-level `TestMain` temp homes accumulate whenever tests time out or are terminated:**
   - `internal/mcp/server_test.go:63-75` (`ws-mcp-test-cache-*`, `ws-mcp-test-config-*`), `internal/wsagent/standin_test.go:65-72` (`wsagent-test-homes-*`), and `cmd/ws-mcp/main_test.go:70-75` (`ws-mcp-cmd-test-home-*`) rely solely on deferred `os.RemoveAll` on normal exit, so killed/timed-out suites accumulate tens of thousands of directories permanently in `$TMPDIR`.
4. **Persistent lock files in `$TMPDIR/ws-notes-locks`:**
   - `internal/wsnote/repo_store.go:96-118` and `internal/wsnote/store.go:55-64` create one flock file per distinct note path under `$TMPDIR/ws-notes-locks` and never prune stale lock files from ephemeral test temp paths.

## Constraints

- **Compatibility tier:** `T0` (test harnesses and local lock-file hygiene only; zero cross-version wire/store format changes).
- **Applicable manuals:**
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep`)
  - `ai-docs/manuals/performance.md` (I/O-free interactive paths, bounded file ops)
  - `ai-docs/manuals/release-compatibility.md`
- **Unix `flock` safety:** Never naively `os.Remove` a live flock file immediately after `Unlock` (which creates the classic open-unlink-recreate inode split race across concurrent holders). Any `ws-notes-locks` cleanup must either isolate test lock roots inside `t.TempDir()` / `TestMain` temp dir OR use race-free stale-age pruning only when no live lock can race.
- **Cross-platform:** Process teardown fallbacks must build and pass `go vet` on both Unix (macOS/Linux) and Windows (`GOOS=windows go vet ./...`).
- **Live user process safety:** Test cleanup must ONLY terminate PIDs/process groups explicitly recorded or scoped to that test's own isolated temp directory — never match by global process name (`pkill`/`taskkill /IM`).

## Phases

### Phase 1: Fix detached test holder/dashboard teardown and isolate/prune leaked test temp directories

**Goals:**
1. **Fix `meta_cutover_integration_test.go` holder cleanup:**
   - Update `stopAllHoldersInDir` (and any sibling cutover helpers) to discover and terminate holders under BOTH `holders-go` (using the canonical discovery helper from `internal/wsholdergo` rather than hardcoding a stale directory name) and legacy `holders` if present, ensuring every spawned `ws-mcp-new holder serve` and its fake `claude` child process group is reaped on `t.Cleanup` (including after hard-kill test paths and failure paths).
2. **Add bounded PID/process-group fallback teardown for detached test dashboards:**
   - Track spawned detached `ws-mcp-dashboard` PIDs (via lock/pid discovery inside the test's isolated state dir) in `dashboard_test.go` / `dashboard_heavy_test.go` so `t.Cleanup` first attempts graceful HTTP shutdown and then falls back to terminating and reaping the recorded test-owned PID / process group if it outlives the deadline.
3. **Prevent unbounded `$TMPDIR` accumulation from `TestMain` homes and `ws-notes-locks`:**
   - Ensure `ws-notes-locks` under Go tests stays inside the test's own temp root (via env/config override or test-scoped temp dir) instead of polluting the shared host `$TMPDIR/ws-notes-locks` namespace with one permanent file per ephemeral test path.
   - Add a safe, bounded stale-dir sweep or signal-trapped cleanup for `TestMain` temp homes (`ws-mcp-test-config-*`, `ws-mcp-test-cache-*`, `wsagent-test-homes-*`, `ws-mcp-cmd-test-home-*`) that only removes directories whose owner PID is dead (or age exceeds a conservative threshold, e.g., 24h) without interfering with concurrent live test runs.
4. **Regression tests:**
   - Add focused regression tests verifying that `stopAllHoldersInDir` actually locates and shuts down a `holders-go` holder + child process (failing if pointed back at non-existent `holders/`), and that detached test dashboard cleanup reaps its test-owned process when HTTP shutdown is unavailable.

**Verification:**
- `go test -count=1 ./cmd/ws-mcp -run "TestMetaCutover|TestDashboard"` (confirming zero surviving `ws-mcp-new holder serve`, fake `claude`, or test `ws-mcp-dashboard` processes tied to the test temp dir after exit).
- `go test -count=1 ./internal/wsnote/... ./internal/wsagent/...` (confirming zero new entries leaked into host `$TMPDIR/ws-notes-locks`).
- `go vet ./...` and `GOOS=windows go vet ./...`.
- `go test ./internal/testwait -run TestTestwaitRatchet` (zero new `time.Sleep`).
