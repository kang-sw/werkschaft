---
title: "Core Holder 네이티브 Windows 런타임·테스트 패리티 수선 (8건 실패 해소)"
parent: 261217-epic-consolidate-adapter-shards-into-core-holder
related:
  261217-feat-core-holder-multitenant-shard-service: Core tenant service, panic isolation, and discovery
  261217-feat-adapter-shard-routing-core-holder-cutover: Core discovery uncertainty, daemon startup rollback, and cutover history
  261217-feat-three-process-guards-and-standalone-shard-cleanup: Live three-process guard verification
---

# Core Holder Native Windows Runtime and Test Parity Fixes

## Background

Native Windows 11 verification of `track/0.56` HEAD `875ff655a3ddb2fa0d5c1ffd8618264e49e92242` on ThinkPad (`go1.26.2 windows/amd64`, `CGO_ENABLED=0`, zero leftover processes/workspaces) passed 542 top-level Go tests across the Core Holder suite (including `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `internal/wsholder/...`) and caught **8 native Windows failures** across 5 packages.

Root-cause diagnosis separated those 8 failures into **2 genuine production Windows bugs** and **5 Windows test-fixture parity defects** (blocking closure of parent epic `261217-epic-consolidate-adapter-shards-into-core-holder` and future `track/0.56` promotion):

1. **Production startup-failure resource leak (#8):** `internal/wsdashboard/daemon_start.go` opens `d.openCompanionMessengerRing()` before fallible `restoreArchiveLayout` and before `cleanupBeforePublish` is registered. On early startup failure, the `!started` defer closes `metaStore`, `sessionKeys`, and lock, but omits `d.closeCompanionMessengerRing()`, leaking the writer goroutine and open segment file (`companion-messenger/seg-0000000000000001.jsonl`). POSIX hides the leak during unlink; Windows `TempDir RemoveAll` fails with sharing violation in `TestHolderCutoverStartRealStoreAndFaultRecovery/metadata_recovery_failure_keeps_fence`.
2. **Production Windows `ENOTDIR`/`ErrNotExist` misclassification (#2–#4):** In Go on Windows, `syscall.ENOTDIR` aliases `ERROR_PATH_NOT_FOUND`, which matches `errors.Is(err, os.ErrNotExist)`. `internal/wsholdergo/discovery.go` treats `errors.Is(err, os.ErrNotExist)` from `os.ReadDir(dir)` as an absent namespace (`return []Discovered{}, nil`), swallowing non-directory path components (regular file at `badRoot` or `legacyRoot/holders-go`) instead of returning an error. As a result, `internal/holderhub` fails to record Core/PTY discovery uncertainty (`markIncompleteLocked`, `coreUncertainFailure`, `coreUncertain`) in 3 `TestCoreRequired*` tests.
3. **Test/fixture Windows parity defects (#1, #5, #6, #7):**
   - **#1 (`internal/wsholdergo`):** `TestTenantPanicServiceBoundaries/signal` sends `TERM` to a hidden Windows pipe child (Windows pipe endpoints support `KILL` only, returning pre-admission `unsupported_signal` before reaching the injected panic); when the test aborts early, `tenantTestCleanup` misses async child exit on a faulted `Shutdown(GraceMS:0)`, stalling 2×180s on unacked retention + Core pin.
   - **#5 (`cmd/ws-mcp`):** `TestTenantHistoryFrozenFixtures` (all 14 subtests) asserts exact file membership after opening via `wsmeta.Open`, which calls Windows `makePrivate` that intentionally pre-creates an empty 0-byte `metadata.sqlite-journal` on WAL DBs (`internal/wsmeta/private_windows.go`); production read-only preflight (`holder_preflight_sql.go`) already allows empty journals and rejects only non-empty ones.
   - **#6 (`cmd/ws-mcp`):** `TestThreeProcessLiveGuard` sends `"live\n"` to a Windows ConPTY child instead of `"live\r"`, so ConPTY echoes `"live"` without submitting the line to the child's scanner (3m timeout).
   - **#7 (`internal/wsagent`):** `TestPiRPCShardSharedAndDedicatedIsolation` walks all non-SQLite regular files with `os.ReadFile`, hitting Windows mandatory `LockFileEx` (`ERROR_LOCK_VIOLATION`) on live `core-v1-*.owner.lock` files.

## Decisions

All fixes below are T0 bug fixes and test-parity corrections preserving the parent epic's settled architecture and compatibility boundary:

- **Compatibility tier: T0 (transparent within the 0.56.0 T3 track):** Zero changes to holder protocol v1, wire calls, SQLite store schemas, durable `0.56` minor floor format/ordering, or config/rsrc manifests. Preserves all parent-epic `(5792)=a` invariants and four-pillar tenant isolation.
- **Fix production companion-messenger ring leak on early daemon startup failure (#8):** Ensure every failed startup return path after `d.openCompanionMessengerRing()` closes the companion messenger ring (via `!started` cleanup defer and/or starting the ring only after fallible pre-publish recovery/archive restoration), idempotently with zero double-close races and without altering the durable `0.56` floor write ordering required by `(5792)=a`.
  - *Rejected:* Ignoring Windows `TempDir RemoveAll` sharing violations in the test (masks a real writer-goroutine and file-handle leak).
- **Fix production Windows `ENOTDIR` misclassification in `wsholdergo.Discover` (#2–#4):** In `internal/wsholdergo/discovery.go`, return `[]Discovered{}, nil` on `os.ReadDir(dir)` error ONLY when `dir` (and its existing parent path components) are genuinely absent, NOT when `dir` itself or any ancestor component exists as a non-directory file. Return the underlying non-directory error so `holderhub` marks Core/PTY uncertainty identically on Windows and POSIX.
  - *Rejected:* Changing only the `holderhub` tests to use a different failure trigger (leaves Windows production discovery unable to report uncertainty for corrupted/non-directory cache path components).
- **Fix all four Windows test/fixture parity defects while preserving assertion strength (#1, #5, #6, #7):**
  - **#1:** Use Windows-supported `KILL` (e.g., platform signal helper matching `reader_dispatch_test.go`'s `routedSignal()`) in `TestTenantPanicServiceBoundaries/signal` on Windows, AND harden `tenantTestCleanup` so a faulted/aborted shutdown cleans up without a 2×180s retention hang.
  - **#5:** In `verifyTenantHistoryFiles` (`cmd/ws-mcp/tenant_history_fixture_test.go`), permit an extra `metadata.sqlite-journal` on Windows ONLY when it is a regular file of size `0` bytes; continue rejecting non-empty journals and all other unexpected files.
  - **#6:** In `TestThreeProcessLiveGuard` (`cmd/ws-mcp/three_process_guard_test.go`), send `"live\r"` to the Windows ConPTY child (`runtime.GOOS == "windows"`) while keeping `"live\n"` for the Core pipe child (matching sibling `holder_pty_wiring_test.go` and `holder_pty_generation_test.go`).
  - **#7:** In `TestPiRPCShardSharedAndDedicatedIsolation` (`internal/wsagent/pirpc_shard_test.go`), fix `checkFiles` so live coordination lock files (`.owner.lock` / `.start.lock`) under Windows mandatory `LockFileEx` do not fail `os.ReadFile`, while keeping credential-leak verification strong (verify zero-byte lock sentinel via `os.Stat` while live and/or verify lock file contents after owners stop, rather than blanket skipping).
- **Mandatory lead-managed native Windows 11 acceptance before closure:** Do not close this ticket to `.done/` solely from macOS tests and cross-compilation. The worker leaves the ticket in `ready/` on the candidate `impl/track/0.56/*` branch after local verification and full 4-lens `:large` review, handing off the candidate SHA to the lead for native ThinkPad Windows 11 re-verification (0 failures across Checks 0–6, zero leaks) before recording Windows evidence in `### Result` and closing/merging onto `track/0.56`.

## Constraints

- **Track isolation:** All commits and merges land on `track/0.56` only (`impl/track/0.56/*` branch in an isolated pooled worktree). Never touch `develop` or `release/0.55.12`, and never check out another branch in the root worktree.
- **Parent epic invariants:** Preserve `(5792)=a` durable `0.56` minor floor ordering (written under `dashboard.lock` after complete preflight and before writable stores/recovery/admission/cleanup), holder protocol v1, four-pillar isolation, and max-3 physical process guards. Never enable `codex.app_server_multiplexer` or `agy.acp_multiplexer`.
- **Implementation conventions (required reading before editing):**
  - `ai-docs/manuals/testing.md` — unified 1m/3m wait criteria (`wstestutil.Wait`/`WaitSignal`/`WaitContext`), zero new `time.Sleep`/raw timers/unbaselined waits, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
  - `ai-docs/manuals/performance.md` — no leaked file handles, goroutines, or child processes.
  - `ai-docs/manuals/release-compatibility.md` — strictly T0 within 0.56.0; no cross-version surface drift.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped plugin/MCP text downstream-first.
- **Out of scope:**
  - Porting POSIX-only `scripts/test-holder-cutover.py` or the 6 explicitly-skipped POSIX-pipe fixture tests (`holder_core_cutover_test.go`, `holder_core_routing_test.go`) to Windows (documented coverage gap, separate from these 8 regressions).
  - Triggering live GitHub Actions runs or accessing the live Home Mac daemon.

## Phases

### Phase 1: Fix Core Holder Windows Production Defects and Test-Parity Failures

Fix both production Windows bugs and all four test-parity failures on `track/0.56`, add regression tests for the production fixes, and verify macOS `-race` + Windows cross-compilation + full 4-lens review ahead of lead-managed ThinkPad Windows 11 native acceptance.

#### 1. Production Windows runtime fixes

- **Companion messenger ring cleanup on startup failure (#8 — `agents-plugin-tool/internal/wsdashboard/daemon_start.go`):**
  - Inspect `startDaemonWithHooks` around `d.openCompanionMessengerRing()`, the `!started` cleanup defer, `restoreArchiveLayout`, and `cleanupBeforePublish`.
  - Ensure `d.closeCompanionMessengerRing()` is guaranteed to execute on every failed/aborted startup path (and verify whether any other resource opened before `cleanupBeforePublish` can similarly leak on early startup error). Keep `closeCompanionMessengerRing()` safe/idempotent if called on both `!started` and `cleanupBeforePublish`, and preserve the exact durable `0.56` minor-floor write ordering.
  - Add a focused regression test in `internal/wsdashboard` asserting that when `restoreArchiveLayout` (or pre-publish startup) fails, the companion messenger ring writer is closed and no ring file handle remains open.
- **Windows `ENOTDIR` vs absent-directory classification in Core/PTY discovery (#2–#4 — `agents-plugin-tool/internal/wsholdergo/discovery.go`):**
  - Update `Discover` so an `os.ReadDir(dir)` error matching `os.ErrNotExist` returns `[]Discovered{}, nil` ONLY after verifying that neither `dir` nor any existing ancestor path component is a non-directory file (e.g., inspect `os.Stat(dir)` and walk existing parent components up to root/volume; if any existing component has `!info.IsDir()`, return a non-nil error rather than empty results).
  - Ensure genuine missing directories (where `dir` and missing suffixes simply do not exist, and the deepest existing ancestor is a directory) still return `[]Discovered{}, nil` with minimal `Stat` calls (`performance.md`).
  - Add targeted unit tests in `internal/wsholdergo` covering: (a) genuinely absent directory -> empty, nil error; (b) `dir` itself is a regular file -> non-nil error; (c) an ancestor of `dir` is a regular file (`<file>/holders-go/pty` and `<file>/holders-go`) -> non-nil error.

#### 2. Windows test-fixture parity fixes

- **#1 (`agents-plugin-tool/internal/wsholdergo/tenant_panic_test.go`, `tenant_fixture_test.go`):**
  - In `TestTenantPanicServiceBoundaries/signal`, send `KILL` on Windows (or reuse/align with `routedSignal()` from `reader_dispatch_test.go`) so the call passes platform signal validation and exercises the injected `"signal"` panic and `tenant_quarantined` (`PreAdmission: false`) boundary.
  - In `tenantTestCleanup` (`tenant_fixture_test.go`), handle faulted/early-aborted shutdown cleanly so an asynchronously exiting child after `Shutdown(GraceMS:0)` cannot leave an unacked retention pin blocking `tenant.Done()` and `Serve` exit for 2×180s. Comply strictly with `ai-docs/manuals/testing.md` (`wstestutil.Wait` / fake clock, zero `time.Sleep`).
- **#5 (`agents-plugin-tool/cmd/ws-mcp/tenant_history_fixture_test.go`):**
  - In `verifyTenantHistoryFiles`, when `runtime.GOOS == "windows"`, allow an extra `metadata.sqlite-journal` entry ONLY if it is a regular file of length `0` (matching Windows `wsmeta.makePrivate` cold-journal pre-creation on WAL DBs). Keep strict rejection for non-empty journals (`size > 0`), non-regular entries, and any other extra files.
- **#6 (`agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go`):**
  - In `TestThreeProcessLiveGuard`, send `[]byte("live\r")` to the PTY child when `runtime.GOOS == "windows"`, while keeping `[]byte("live\n")` for the Core pipe child (matching `holder_pty_wiring_test.go` and `holder_pty_generation_test.go`).
- **#7 (`agents-plugin-tool/internal/wsagent/pirpc_shard_test.go`):**
  - Update `checkFiles` in `TestPiRPCShardSharedAndDedicatedIsolation` so live `.owner.lock` / `.start.lock` files under Windows mandatory `LockFileEx` do not fail `os.ReadFile`: verify live lock sentinels are 0-byte regular files via `os.Stat` while holders are active, and/or inspect them after `StopAllFenced` releases the locks, preserving full credential-leak assertion coverage across all other files.

#### Verification

- Run `-race -count=1` on macOS across all affected packages (using `ws/exec.locked` for multi-package/heavy `-race` runs and `ws/exec.shell` for focused `-run` iterations):
  - `./internal/wsholdergo/...`
  - `./internal/holderhub/...`
  - `./cmd/ws-mcp` (including `TestTenantHistoryFrozenFixtures`, `TestThreeProcessLiveGuard`, and Core Holder tests)
  - `./internal/wsagent` (including `TestPiRPCShardSharedAndDedicatedIsolation` and Core/PiRPC tests)
  - `./internal/wsdashboard` (including `TestHolderCutoverStartRealStoreAndFaultRecovery` and companion-messenger rollback regression test)
- Run `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` — zero new violations, zero new baseline rows.
- Run Windows cross-compilation check: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c ./internal/wsholdergo ./internal/holderhub ./cmd/ws-mcp ./internal/wsagent ./internal/wsdashboard` (removing temporary `.test.exe` outputs).
- Complete full 4-lens `:large` pre-merge review over `track/0.56..<head>`, then hand off candidate SHA with ticket still in `ready/` for lead-managed ThinkPad Windows 11 native acceptance (Checks 0–6: 0 failures, zero leaks) prior to recording Windows evidence in `### Result` and closing to `.done/`.
