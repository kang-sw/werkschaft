---
title: "Core Holder 네이티브 Windows 런타임·테스트 패리티 수선 (8건 실패 해소)"
parent: 261217-epic-consolidate-adapter-shards-into-core-holder
related:
  261217-feat-core-holder-multitenant-shard-service: Core tenant service, panic isolation, and discovery
  261217-feat-adapter-shard-routing-core-holder-cutover: Core discovery uncertainty, daemon startup rollback, and cutover history
  261217-feat-three-process-guards-and-standalone-shard-cleanup: Live three-process guard verification
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6354604982473a25
sage-review-completeness-reviewed: 6354604982473a25
completed: 2026-12-19
---

# Core Holder Native Windows Runtime and Test Parity Fixes

## Background

Go paths abbreviated below are relative to `agents-plugin-tool/`; verification commands run from that module root. Native baseline totals and timings below were verified against the supplied raw JSON logs during fact population; the fixes have not yet been executed on a candidate.

Verified baseline native Windows 11 evidence for `track/0.56` HEAD `875ff655a3ddb2fa0d5c1ffd8618264e49e92242` on ThinkPad (`go1.26.2 windows/amd64`, `CGO_ENABLED=0`, zero leftover processes/workspaces) passed 542 top-level Go tests across the Core Holder suite (including `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `internal/wsholder/...`) and caught **8 native Windows failures** across 5 packages.

Source-backed root-cause diagnosis separated those 8 failures into **2 genuine production Windows bugs** and **4 Windows test-fixture parity defects** (groups #1, #5, #6, #7 below) (blocking closure of parent epic `261217-epic-consolidate-adapter-shards-into-core-holder` and future `track/0.56` promotion):

1. **Production startup-failure resource leak (#8):** `internal/wsdashboard/daemon_start.go` opens `d.openCompanionMessengerRing()` before fallible `restoreArchiveLayout` and before `cleanupBeforePublish` is registered. On early startup failure, the `!started` defer closes `metaStore`, `sessionKeys`, and lock, but omits `d.closeCompanionMessengerRing()`, leaking the writer goroutine and open segment file (`companion-messenger/seg-0000000000000001.jsonl`). POSIX hides the leak during unlink; Windows `TempDir RemoveAll` fails with sharing violation in `TestHolderCutoverStartRealStoreAndFaultRecovery/metadata_recovery_failure_keeps_fence`. Source: `agents-plugin-tool/internal/wsdashboard/daemon_start.go#L83-L97`, `agents-plugin-tool/internal/wsdashboard/daemon_start.go#L355-L355`, `agents-plugin-tool/internal/wsdashboard/daemon_start.go#L454-L459`, `agents-plugin-tool/internal/wsdashboard/daemon_start.go#L584-L625`.
2. **Production Windows `ENOTDIR`/`ErrNotExist` misclassification (#2–#4):** In Go on Windows, `syscall.ENOTDIR` aliases `ERROR_PATH_NOT_FOUND`, which matches `errors.Is(err, os.ErrNotExist)`. `internal/wsholdergo/discovery.go` treats `errors.Is(err, os.ErrNotExist)` from `os.ReadDir(dir)` as an absent namespace (`return []Discovered{}, nil`), swallowing non-directory path components (regular file at `badRoot` or `legacyRoot/holders-go`) instead of returning an error. As a result, `internal/holderhub` fails to record Core/PTY discovery uncertainty (`markIncompleteLocked`, `coreUncertainFailure`, `coreUncertain`) in 3 `TestCoreRequired*` tests. Source: `agents-plugin-tool/internal/wsholdergo/discovery.go#L249-L261`; Go Windows syscall defines ENOTDIR as ERROR_PATH_NOT_FOUND (`src/syscall/zerrors_windows.go`) and includes it in Errno.Is(fs.ErrNotExist) (`src/syscall/syscall_windows.go`).
3. **Test/fixture Windows parity defects (#1, #5, #6, #7):**
   - **#1 (`internal/wsholdergo`):** `TestTenantPanicServiceBoundaries/signal` sends `TERM` to a hidden Windows pipe child (Windows pipe endpoints support `KILL` only, returning pre-admission `unsupported_signal` before reaching the injected panic); when the test aborts early, `tenantTestCleanup` misses async child exit on a faulted `Shutdown(GraceMS:0)`, stalling 2×180s on unacked retention + Core pin. Source: `agents-plugin-tool/internal/wsholdergo/tenant_panic_test.go#L318-L319`, `agents-plugin-tool/internal/wsholdergo/reader_dispatch_test.go#L21-L32`, `agents-plugin-tool/internal/wsholdergo/tenant_fixture_test.go#L76-L115`.
   - **#5 (`cmd/ws-mcp`):** `TestTenantHistoryFrozenFixtures` (all 14 subtests) asserts exact file membership after opening via `wsmeta.Open`, which calls Windows `makePrivate` that intentionally pre-creates an empty 0-byte `metadata.sqlite-journal` on WAL DBs (`internal/wsmeta/private_windows.go`); production read-only preflight (`holder_preflight_sql.go`) already allows empty journals and rejects only non-empty ones. Source: `agents-plugin-tool/internal/wsmeta/private_windows.go#L12-L40`, `agents-plugin-tool/internal/wsmeta/holder_preflight_sql.go#L93-L108`, `agents-plugin-tool/cmd/ws-mcp/tenant_history_fixture_test.go#L354-L390`.
   - **#6 (`cmd/ws-mcp`):** `TestThreeProcessLiveGuard` sends `"live\n"` to a Windows ConPTY child instead of `"live\r"`, so ConPTY echoes `"live"` without submitting the line to the child's scanner (3m timeout). Source: `agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go#L1394-L1400`; platform-specific PTY examples: `agents-plugin-tool/cmd/ws-mcp/holder_pty_wiring_test.go#L208-L214`, `agents-plugin-tool/cmd/ws-mcp/holder_pty_generation_test.go#L112-L118`. The successor PTY probe also sends `"reopen\n"` and waits for `REPLY[reopen]`; it requires the same Windows PTY terminator correction (`agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go#L1548-L1554`).
   - **#7 (`internal/wsagent`):** `TestPiRPCShardSharedAndDedicatedIsolation` walks regular files outside the runtimes subtree and metadata SQLite DB/WAL/SHM exclusions with `os.ReadFile`, hitting Windows mandatory `LockFileEx` (`ERROR_LOCK_VIOLATION`) on live `core-v1-*.owner.lock` files. Source: `agents-plugin-tool/internal/wsagent/pirpc_shard_test.go#L156-L183`, `agents-plugin-tool/internal/wsholdergo/lock_windows.go#L19-L48`.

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
  - **#6:** In `TestThreeProcessLiveGuard` (`cmd/ws-mcp/three_process_guard_test.go`), send `"live\r"` and `"reopen\r"` only to the Windows ConPTY child (`runtime.GOOS == "windows"` and the target is the PTY child), while keeping `"live\n"` and `"reopen\n"` for Core pipe children and POSIX targets (matching sibling `holder_pty_wiring_test.go` and `holder_pty_generation_test.go`). Preserve both initial and successor output/process assertions.
  - **#7:** In `TestPiRPCShardSharedAndDedicatedIsolation` (`internal/wsagent/pirpc_shard_test.go`), fix `checkFiles` so live coordination lock files (`.owner.lock` / `.start.lock`) under Windows mandatory `LockFileEx` do not fail `os.ReadFile`, while keeping credential-leak verification strong (verify zero-byte lock sentinel via `os.Stat` while live and/or verify lock file contents after owners stop, rather than blanket skipping).
- **Auto-confirmed (6106) [technical]:** Apply the Windows PTY terminator repair to both initial and successor probes over repairing only `live` — the same ConPTY line-submission constraint applies to `reopen`, otherwise native Check 4 still times out. This implements the design review autonomous issue and preserves Core pipe input plus every output/process assertion.
  - *Rejected:* A live-only PTY repair, which leaves the successor probe failing.
- **Mandatory lead-managed native Windows 11 acceptance before closure:** Do not close this ticket to `.done/` solely from macOS tests and cross-compilation. The worker leaves the ticket in `ready/` on the candidate `impl/track/0.56/*` branch after local verification and full 4-lens `:large` review, handing off the candidate SHA to the lead for native ThinkPad Windows 11 re-verification (0 failures across Checks 0–6, zero leaks) before recording Windows evidence in `### Result` and closing/merging onto `track/0.56`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)

- **Track isolation:** All commits and merges land on `track/0.56` only (`impl/track/0.56/*` branch in an isolated pooled worktree). Never touch `develop` or `release/0.55.12`, and never check out another branch in the root worktree.
- **Parent epic invariants:** Preserve `(5792)=a` durable `0.56` minor floor ordering (written under `dashboard.lock` after complete preflight and before writable stores/recovery/admission/cleanup), holder protocol v1, four-pillar isolation, and max-3 physical process guards. Never enable `codex.app_server_multiplexer` or `agy.acp_multiplexer`.
- **Implementation conventions (required reading before editing):**
  - `ai-docs/manuals/testing.md` — unified 1m/3m wait criteria (`wstestutil.Wait`/`WaitSignal`/`WaitContext`), zero new `time.Sleep`/raw timers/unbaselined waits, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
  - `ai-docs/manuals/performance.md` — no leaked file handles, goroutines, or child processes.
  - `ai-docs/manuals/release-compatibility.md` — strictly T0 within 0.56.0; no cross-version surface drift.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped plugin/MCP text downstream-first.
- **Out of scope:**
  - Porting POSIX-only `scripts/test-holder-cutover.py` or the POSIX-pipe fixture tests using cutoverIdentity (`holder_core_cutover_test.go`, `holder_core_routing_test.go`) to Windows (the helper explicitly skips Windows at `agents-plugin-tool/cmd/ws-mcp/holder_core_cutover_test.go#L58-L67`; shared by seven top-level tests in that file and routing rigs in `holder_core_routing_test.go`; separate from these 8 regressions).
  - Triggering live GitHub Actions runs or accessing the live Home Mac daemon.

## Prior Decisions

- 261217-feat-three-process-guards-and-standalone-shard-cleanup (2026-12-19, commit): "Implemented all 3 phases of 261217-feat-three-process-guards-and-standalone-shard-cleanup on impl/track/0.56/fax-tried-outer" — bearing: supports
- 261217-feat-adapter-shard-routing-core-holder-cutover (2026-12-19, commit): "Under dashboard.lock, durable floor write and verification (daemon_start.go:117-124) precede BindSessions, wsmeta.Open, startAgents, and writeEndpoint" — bearing: constrains
- 412dfe13a3 (2026-12-19, commit): "Rejected relying on Hub.LaunchShard fallback or loosening output assertions" — bearing: constrains
- 261214-feat-sessions-sqlite-store-and-retire-non-daemon-mcp (2026-12-15, commit): "startImport checks closing/started/d.stop under a short mutex so early Close or Serve failure before Accept neither deadlocks joinImport nor leaks an importer goroutine" — bearing: constrains
- afa0512092 (2026-11-27, commit): "Enforce the (2122) lock and drain boundary in Daemon.Close: await pollDone and flushWG" — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, commit): "Keep startup ownership through private readiness and authenticated connect; release startup before owner wait so retirement can acquire it." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names daemon_start.go, discovery.go and five existing test files across five packages |
| scope.surface | cross-module | wsdashboard startup and exported wsholdergo.Discover behavior consumed by holderhub |
| scope.new_public_symbol | no | Phase 1 changes existing Discover and private startup/fixture helpers |
| scope.new_type_contract | no | existing Discover signature, holder v1 and store schemas retained |
| scope.test_surface | existing | existing wsholdergo, holderhub, cmd/ws-mcp, wsagent and wsdashboard suites; production regression test placement remains within these packages |
| complexity.reuse_points | confirmed | routedSignal, wstestutil waits, existing ring close and Windows PTY input examples |
| complexity.side_effect_risk | high | startup cleanup must release writer resources while preserving durable floor and store close ordering |
| risk.correctness | high | missing-path classification must distinguish absent suffixes from file ancestors; cleanup must join async child exit |
| risk.fit | moderate | all eight reported failures must be repaired within settled Core-only and three-process invariants |
| risk.test | high | Windows mandatory locks and ConPTY require native acceptance beyond macOS race tests and cross-compilation |
| risk.security_or_contract | high | credential-leak assertions, discovery fail-closed uncertainty and durable 0.56 floor must remain intact |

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
  - In `TestThreeProcessLiveGuard`, apply the platform-and-holder-specific terminator to both initial `live` and successor `reopen` probes: use `[]byte("live\r")` and `[]byte("reopen\r")` only for the Windows PTY child; keep `[]byte("live\n")` and `[]byte("reopen\n")` for Core pipe children and POSIX targets. Preserve both `REPLY[live]` and `REPLY[reopen]` waits and all process assertions (matching `holder_pty_wiring_test.go` and `holder_pty_generation_test.go`; successor site: `agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go#L1548-L1554`).
- **#7 (`agents-plugin-tool/internal/wsagent/pirpc_shard_test.go`):**
  - Update `checkFiles` in `TestPiRPCShardSharedAndDedicatedIsolation` so live `.owner.lock` / `.start.lock` files under Windows mandatory `LockFileEx` do not fail `os.ReadFile`: verify live lock sentinels are 0-byte regular files via `os.Stat` while holders are active, and/or inspect them after `StopAllFenced` releases the locks, preserving full credential-leak assertion coverage across all other files.

#### Verification

- Run `-race -count=1` on macOS across all affected packages (using `ws/exec.locked` for multi-package/heavy `-race` runs and `ws/exec.shell` for focused `-run` iterations):
  - `./internal/wsholdergo/...`
  - `./internal/holderhub/...`
  - `./cmd/ws-mcp` (including `TestTenantHistoryFrozenFixtures`, both initial and successor probes of `TestThreeProcessLiveGuard`, and Core Holder tests)
  - `./internal/wsagent` (including `TestPiRPCShardSharedAndDedicatedIsolation` and Core/PiRPC tests)
  - `./internal/wsdashboard` (including `TestHolderCutoverStartRealStoreAndFaultRecovery` and companion-messenger rollback regression test)
- Run `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` — zero new violations, zero new baseline rows.
- Run Windows cross-compilation check: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c ./internal/wsholdergo ./internal/holderhub ./cmd/ws-mcp ./internal/wsagent ./internal/wsdashboard` (removing temporary `.test.exe` outputs).
- Complete full 4-lens `:large` pre-merge review over `track/0.56..<head>`, then hand off candidate SHA with ticket still in `ready/` for lead-managed ThinkPad Windows 11 native acceptance (Checks 0–6: 0 failures, zero leaks) prior to recording Windows evidence in `### Result` and closing to `.done/`.


##### Lead-managed native Windows acceptance: Checks 0–6

**Baseline evidence, not candidate success.** The independently supplied Windows run at `875ff655a3ddb2fa0d5c1ffd8618264e49e92242` used ThinkPad Windows 11 Pro `10.0.26300` (build 26300), Go `go1.26.2 windows/amd64`, Python `3.12.10`, Node `v24.15.0`, and `CGO_ENABLED=0`. Re-parsing the seven raw JSON logs agrees with `summary.json`:

| Check | Suite | Exit | Seconds | Top-level pass / fail / skip |
|---|---|---:|---:|---|
| 0 | wstestutil guards | 0 | 14.712 | 2 / 0 / 0 |
| 1 | wsholder | 0 | 30.205 | 69 / 0 / 1 |
| 2 | wsholdergo | 1 | 489.873 | 240 / 1 / 0 |
| 3 | holderhub | 1 | 69.537 | 168 / 3 / 0 |
| 4 | cmd/ws-mcp Core Holder selection | 1 | 215.681 | 14 / 2 / 6 |
| 5 | wsagent Core/PiRPC selection | 1 | 138.564 | 22 / 1 / 0 |
| 6 | wsdashboard holder/cutover selection | 1 | 59.225 | 27 / 1 / 0 |

Totals: **542 top-level passed, 8 failed, 7 skipped**; test events including subtests: **1148 passed, 26 failed, 9 skipped**. The eight failing top-level tests were `TestTenantPanicServiceBoundaries`, `TestCoreRequiredPTYUncertaintyDoesNotBlockShardInventory`, `TestCoreRequiredNewerFailedDiscoveryRefusesSupersededSelection`, `TestCoreRequiredLegacyCoreErrorNotClearedByActiveRediscovery`, `TestTenantHistoryFrozenFixtures`, `TestThreeProcessLiveGuard`, `TestPiRPCShardSharedAndDedicatedIsolation`, and `TestHolderCutoverStartRealStoreAndFaultRecovery`. History failures covered all 14 leaf cases; the panic signal subtest consumed about 360 seconds, and the PTY probe about 182 seconds.

The observed skip allowance is explicit: Check 1 skips `TestGuardedKillHoldsAfterAWallClockStep` because Windows stores creation time rather than boot-clock start. Check 4 skips `TestProductionCoreCutover`, `TestProductionCoreRestartGenerationsAndOrphanSweep`, `TestCoreRoutingProductionShardFirstEmptyRoot`, `TestCoreRoutingSameMinorHotReloadTenantRecovery`, `TestCoreRoutingStartupCoreDiscoveryBarrier`, and `TestCoreRoutingDrainActiveTenant`; it also skips the `authentication-uncertainty` and `missing-capability` subtests of `TestCoreRoutingFailClosedWithoutStandaloneFallback`. These use the explicit POSIX-pipe fixture guard. Do not treat these baseline skips as passes or add skips to hide any of the eight failures.

Evidence reviewed on 2026-12-19: lead-supplied `EVIDENCE.md`, `runner.py`, `runner.log`, `remote-logs/summary.json`, raw `remote-logs/check-0.log` through `check-6.log`, `remote-logs/owner.json`, `pre-procs.log`, `cleanup.log`, and `blobs.json`. Their temporary archive was `/private/tmp/ws-win-875ff655a3-coreholder`; this subsection preserves the commands and acceptance definitions without requiring that archive. Baseline manifest comparison against `git ls-tree -rz 875ff655a3ddb2fa0d5c1ffd8618264e49e92242` confirms all **15,569** tracked blobs; the remote runner recorded `BLOB_PROOF 15569 AppleDouble=0`, `VERSION_RUNTIME_ASSERTIONS PASS`, and `GENERATED_PACKAGE_ASSETS PASS`. Owner evidence records PID 5456, parent PID 5648 and its creation time/runner command under the unique remote workspace. Baseline markers were `PRE_GO_WSMCP_PROCESSES=0`, `PRE_CLEANUP_OWNED_PROCESSES=0`, `REMOTE_WORKSPACE_REMOVED`, `POST_CLEANUP_OWNED_PROCESSES=0`, `WORKSPACE_ABSENT=True`, `POST_GO_WSMCP_PROCESSES=0`, and `LOCAL_TARBALL_ABSENT=True`. The runner wrapper exited 0 despite Go check failures; its exit alone is never acceptance.

**Future candidate reproduction.** The lead exports the reviewed candidate SHA without checking out another branch, transfers it to a fresh short-path-capable Windows temp workspace, and runs the same seven checks below. Record that new SHA, tool versions, OS, blob count, every command/exit/result/skip, owner identity and cleanup markers with the candidate Result. Keep all local macOS race/cross-compilation and review requirements above. Run serialized heavy work through `ws/exec.locked` without `lane`; do not connect to the live daemon, use persistent application state, or enable either multiplexer.

From a repository with the candidate commit available, set `CANDIDATE_SHA` to the exact reviewed commit and `EXPORT_DIR` to a fresh local artifact directory. Save the following as a temporary export script and invoke it as `python3 export_source.py "$CANDIDATE_SHA" "$EXPORT_DIR"`. It takes both as arguments, resolves the commit, and writes `source.tar`, `source-sha.txt`, and `blobs.json`:

```python
import json, os, pathlib, subprocess, sys
sha = subprocess.check_output(
    ["git", "rev-parse", sys.argv[1] + "^{commit}"], text=True).strip()
out = pathlib.Path(sys.argv[2])
out.mkdir(parents=True, exist_ok=True)
(out / "source-sha.txt").write_text(sha + "\n")
records = subprocess.check_output(["git", "ls-tree", "-rz", sha])
proof = {}
for record in records.split(bytes([0])):
    if record:
        meta, path = record.split(bytes([9]), 1)
        mode, kind, oid = meta.decode().split()
        if kind == "blob":
            proof[path.decode()] = oid
(out / "blobs.json").write_text(json.dumps(proof))
subprocess.run(["git", "archive", "--format=tar",
                "--output=" + str(out / "source.tar"), sha],
               env=dict(os.environ, COPYFILE_DISABLE="1"), check=True)
```

On Windows create a unique run root under the user's temp directory, place the transferred archive there, and extract it with `python -m tarfile -e source.tar repo` from that run root, and place `blobs.json` and `source-sha.txt` alongside `repo/`. Save the following harness as `acceptance.py` in that run root. Invoke `python -u acceptance.py <run-root> <existing-go-build-cache-seed> <complete-module-cache-seed>`. Seed paths are read-only inputs copied into this run root; the baseline used a prior private build cache and the complete user `go/pkg/mod` cache because the earlier seed lacked goldmark and other modules. Do not point test writes at a shared cache. This harness provides the isolation and runs the exact original command mapping; regexes are unchanged.

```python
import ctypes
import hashlib
import json
import os
import pathlib
import platform
import shutil
import subprocess
import sys
import time

root = pathlib.Path(sys.argv[1]).resolve()
repo = root / 'repo'
logs = root / 'logs'
logs.mkdir(exist_ok=True)


def ps(cmd):
    return subprocess.check_output(['powershell', '-NoProfile', '-Command', cmd], text=True).strip()


owner = {
    'pid': os.getpid(),
    'epoch': time.time(),
    'command': sys.argv,
    'process': ps(
        f'Get-CimInstance Win32_Process -Filter "ProcessId={os.getpid()}" '
        '| Select-Object ProcessId,ParentProcessId,CreationDate,CommandLine | ConvertTo-Json -Compress'
    ),
}
(logs / 'owner.json').write_text(json.dumps(owner), encoding='utf-8')
print('OWNER', json.dumps(owner), flush=True)

apple_double = [str(p) for p in repo.rglob('._*')]
assert not apple_double, f'AppleDouble paths found: {apple_double[:5]}'

proof = json.loads((root / 'blobs.json').read_text(encoding='utf-8'))
for rel, sha in proof.items():
    data = (repo / rel).read_bytes()
    actual = hashlib.sha1(b'blob ' + str(len(data)).encode() + b'\0' + data).hexdigest()
    assert actual == sha, f'blob mismatch for {rel}: {actual} != {sha}'
print('BLOB_PROOF', len(proof), 'AppleDouble=0', flush=True)
print('SOURCE_SHA', (root / 'source-sha.txt').read_text().strip(), flush=True)

rt = root / 'private'
for d in ['home', 'config', 'cache', 'data', 'tmp']:
    (rt / d).mkdir(parents=True, exist_ok=True)

env = {
    k: v for k, v in os.environ.items()
    if not k.upper().startswith((
        'WS_', 'OPENAI', 'ANTHROPIC', 'CLAUDE', 'CODEX', 'AGY_',
        'AWS_', 'AZURE_', 'GOOGLE_', 'GEMINI_', 'GITHUB_', 'GH_', 'HF_'
    ))
}
env.update(
    CI='1',
    WS_TEST_EMBEDDED_PACKAGES='1',
    CGO_ENABLED='0',
    GOPROXY='off',
    GOSUMDB='off',
    GOENV='off',
    GOTOOLCHAIN='local',
    HOME=str(rt / 'home'),
    USERPROFILE=str(rt / 'home'),
    XDG_CONFIG_HOME=str(rt / 'config'),
    XDG_CACHE_HOME=str(rt / 'cache'),
    XDG_DATA_HOME=str(rt / 'data'),
    APPDATA=str(rt / 'config'),
    LOCALAPPDATA=str(rt / 'data'),
    GOCACHE=str(root / 'gocache'),
    GOMODCACHE=str(root / 'gomodcache'),
    GOPATH=str(rt / 'gopath'),
    GIT_CONFIG_NOSYSTEM='1',
    GIT_CONFIG_GLOBAL=str(rt / 'empty-gitconfig'),
    PYTHONDONTWRITEBYTECODE='1',
)
for k in ['NODE_PATH', 'NPM_CONFIG_USERCONFIG', 'NPM_CONFIG_CACHE', 'SSH_AUTH_SOCK']:
    env.pop(k, None)

buf = ctypes.create_unicode_buffer(32768)
assert ctypes.windll.kernel32.GetShortPathNameW(str(rt / 'tmp'), buf, len(buf))
assert os.path.samefile(rt / 'tmp', buf.value)
env.update(TEMP=buf.value, TMP=buf.value, TMPDIR=buf.value)

print('ENV', json.dumps({
    k: v for k, v in env.items()
    if k.startswith('WS_') or k in ['HOME', 'USERPROFILE', 'CI', 'TEMP', 'GOCACHE', 'GOMODCACHE', 'CGO_ENABLED']
}), flush=True)
print('OS', platform.platform(), platform.version(), flush=True)
for cmd in [['go', 'version'], ['go', 'env', 'CGO_ENABLED'], ['python', '--version'], ['node', '--version']]:
    print('TOOL', ' '.join(cmd), '=>', subprocess.check_output(cmd, env=env, text=True).strip(), flush=True)

seed = pathlib.Path(sys.argv[2])
print('COPY_PRIVATE_SEED gocache', flush=True)
shutil.copytree(seed, root / 'gocache')
print('COPY_PRIVATE_SEED gomodcache', flush=True)
shutil.copytree(pathlib.Path(sys.argv[3]), root / 'gomodcache')
print('GOMODCACHE_READY', flush=True)

r = json.loads((repo / 'agents-plugin-wsflow/runtime.json').read_text(encoding='utf-8'))
assert r['plugin_version'] == '0.56.0' and r['release_tag'] == 'v0.56.0' and r['required_mcp'] == '>=0.56.0-dev <0.57.0', r
pj = json.loads((repo / 'agents-plugin-wsflow/.claude-plugin/plugin.json').read_text(encoding='utf-8'))
assert pj['version'] == '0.56.0', pj
print('VERSION_RUNTIME_ASSERTIONS PASS', flush=True)

tool_dir = repo / 'agents-plugin-tool'
for gcmd in [
    ['python', 'scripts/generate-package-assets.py'],
    ['python', 'scripts/generate-package-assets.py', '--check'],
]:
    p = subprocess.run(gcmd, cwd=tool_dir, env=env, capture_output=True, text=True)
    assert p.returncode == 0, f'{gcmd} failed: {p.stdout}\n{p.stderr}'
print('GENERATED_PACKAGE_ASSETS PASS', flush=True)

go_checks = [
    {'id': 0, 'name': 'wstestutil_guards', 'cmd': ['go', 'test', '-count=1', '-json', '-run', '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$', './internal/wstestutil']},
    {'id': 1, 'name': 'wsholder', 'cmd': ['go', 'test', '-count=1', '-json', './internal/wsholder/...']},
    {'id': 2, 'name': 'wsholdergo', 'cmd': ['go', 'test', '-count=1', '-json', './internal/wsholdergo/...']},
    {'id': 3, 'name': 'holderhub', 'cmd': ['go', 'test', '-count=1', '-json', './internal/holderhub/...']},
    {'id': 4, 'name': 'cmd_ws_mcp_coreholder', 'cmd': ['go', 'test', '-count=1', '-json', '-run', 'TestSelfSpawn|TestThreeProcess|TestDaemonCutover|TestTenantHistoryFrozenFixtures|TestCoreRouting|TestProductionCoreCutover|TestProductionCoreRestartGenerationsAndOrphanSweep|TestHolderPiShardDispatchReplayAndDisposal|TestHolderShardAdapterParsing|TestHolderCutover|TestPreflightHolderCutover|TestEnsureHandoffCutover|TestMinorFloor|TestProxyCutover|TestOtherHashRepeatedReloadCensus|TestSharedProcessPIDs|TestHolderMetricsRoute|TestShard|TestCoreRequired|TestCoreShard', './cmd/ws-mcp']},
    {'id': 5, 'name': 'wsagent_coreholder', 'cmd': ['go', 'test', '-count=1', '-json', '-run', 'TestPiRPCShard|TestPiRPCHeldMidTurnRejoin|TestPiRPCRejoinRejectsCrossedHolders|TestCoreRequired|TestCoreShard|TestShard|TestHolder', './internal/wsagent']},
    {'id': 6, 'name': 'wsdashboard_coreholder', 'cmd': ['go', 'test', '-count=1', '-json', '-run', 'TestDaemonCutover|TestHolder|TestMinorFloor|TestPreflightHolderCutover|TestProductionCore', './internal/wsdashboard']},
]

results = []
for item in go_checks:
    log_path = logs / f"check-{item['id']}.log"
    print("START", item["id"], json.dumps(item["cmd"]), flush=True)
    with log_path.open("wb") as stream:
        proc = subprocess.run(item["cmd"], cwd=tool_dir, env=env,
                              stdout=stream, stderr=subprocess.STDOUT)
    counts = {"pass": 0, "fail": 0, "skip": 0}
    top = {"pass": [], "fail": [], "skip": []}
    packages = {}
    for line in log_path.read_text(encoding="utf-8", errors="replace").splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        action, test = event.get("Action"), event.get("Test")
        if action in counts:
            if test:
                counts[action] += 1
                if "/" not in test:
                    top[action].append(test)
            elif event.get("Package"):
                packages[event["Package"]] = action
    result = dict(id=item["id"], command=item["cmd"], exit=proc.returncode,
                  events=counts, top=top, packages=packages)
    results.append(result)
    print("RESULT", json.dumps(result), flush=True)
(logs / "summary.json").write_text(json.dumps(results, indent=2), encoding="utf-8")
# A wrapper exit of zero must never hide failed checks or empty selections.
assert all(r["exit"] == 0 and r["events"]["fail"] == 0
           and r["events"]["pass"] > 0 and r["packages"]
           and all(v == "pass" for v in r["packages"].values())
           for r in results), "native acceptance failed; preserve logs and perform cleanup"

```

**Zero-leak closure.** After the harness exits, copy its logs, source SHA, owner record and blob proof outside the run root before cleanup. The owner record must include PID, parent PID, creation time and command line. Use this PowerShell census before execution and before/after cleanup (save the JSON as evidence):

```powershell
@(Get-CimInstance Win32_Process |
  Select-Object ProcessId,ParentProcessId,CreationDate,Name,ExecutablePath,CommandLine) |
  ConvertTo-Json -Compress
```

The pre-run Go/ws-mcp census counts names `go`, `go.exe`, `ws-mcp`, `ws-mcp.exe`, or names containing `.test.exe`; require `PRE_GO_WSMCP_PROCESSES=0`. The owned census includes the unique workspace name in executable/command paths and the recorded runner PID/direct children; correlate any surviving descendants with recorded process identities before acting. Require `PRE_CLEANUP_OWNED_PROCESSES=0` for a clean run. If survivors exist, preserve evidence and clean only proven test-owned processes; never kill by global process name. A forced cleanup does not erase the leak finding.

After the owned census reaches zero, remove only this unique run root (the following Python cleanup accepts it as its sole path argument, handles read-only copied module files, and verifies absence):

```python
import os, pathlib, shutil, stat, sys
root = pathlib.Path(sys.argv[1]).resolve()
assert root.is_dir()
def writable_retry(fn, path, exc):
    os.chmod(path, stat.S_IWRITE)
    fn(path)
shutil.rmtree(root, onexc=writable_retry)
print("REMOTE_WORKSPACE_REMOVED")
print("WORKSPACE_ABSENT=" + str(not root.exists()))
```

Repeat the census and require `POST_CLEANUP_OWNED_PROCESSES=0`, `WORKSPACE_ABSENT=True`, and `POST_GO_WSMCP_PROCESSES=0`. Delete the local exported `source.tar` and record `LOCAL_TARBALL_ABSENT=True`. Preserve result logs outside deleted workspaces. All seven check exits must be 0, every package must finish successfully with no failing test events, all eight baseline failures must execute and pass, and skips must remain explicitly accounted for above. Require the relevant production regression tests to pass too; if a new test name falls outside Checks 4–6 regexes, run it additionally without changing or narrowing the seven checks.

The separately attempted baseline `python scripts/test-holder-cutover.py` exited 1 at `git rev-parse HEAD` because the Windows export had no `.git`. This is outside Checks 0–6: the script also pins Go 1.23.12 and uses POSIX launcher fixtures. Keep the existing macOS cutover evidence and the ticket's porting exclusion; this known baseline limitation neither counts as a fixed Windows check nor waives native acceptance.

### Result (39013da575aa) - 2026-12-19

Implemented and verified the eight native Windows failure fixes. The exact
verified and reviewed code head is
`39013da575aa8d77e18873f42ab4d80297f5d19b`, based on
`e70b086c91e48a60f96e65918ecd4dcd5f1e99de`. This Result and closure add
ticket documentation only.

- Discovery distinguishes a missing namespace from non-directory path components
  without suppressing discovery uncertainty.
- Startup rollback closes the companion messenger ring and foreign schedule and
  cancels/joins pricing work before closing metadata.
- Tenant panic fixtures use supported platform signals, and cleanup joins
  terminal child state before acknowledgement.
- Windows history fixtures allow only the known zero-byte regular SQLite
  journal; Pi coordination fixtures verify live lock sentinels without reading
  Windows-locked handles.
- Both initial and successor PTY probes use the Windows input terminator.
  Both dashboard-managed holder audits independently expect the exact Windows
  staged image; the standalone negative audit and strict identity/census
  checks remain intact.

These are T0 changes within the existing 0.56 T3 track. Durable 0.56 minor-floor
ordering, holder protocol v1, four-pillar isolation, and the maximum of three
physical resident processes are preserved.

#### Native Windows acceptance

Lead-managed Run 2 on the exact code head above **passed with zero failures and
zero leaks**. Host: ThinkPad `ki608@192.168.33.6`, Windows 11 Pro
`10.0.26300` Build `26300`, 64-bit, AMD Ryzen 7 PRO 5850U,
`go1.26.2 windows/amd64`. Serialized execution
`exec_radio-sagging-rare` exited 0 after `12m49.4s`.

- Checks 0–6: **556 top-level passed / 0 failed / 7 expected skips**;
  1190 pass / 0 fail / 9 skip events.
- Checks 0–6 plus Extra-A/B: **558 top-level passed / 0 failed / 7 expected
  skips**; **1192 pass / 0 fail / 9 skip events**.
- **8 of 8** baseline `875ff655a3dd` failures resolved, including
  `TestThreeProcessLiveGuard` initial and successor audits.
- **8 of 8** new regression tests passed, including
  `TestThreeProcessExpectedHolderPath`.
- **0** leaked processes or temporary/workspace files. The owned process
  census stayed zero, the isolated workspace was removed, and pre/post
  temporary-file counts matched.
- The seven top-level skips are the baseline-approved Windows creation-time
  guard skip and six POSIX pipe-fixture skips; two additional skipped subtests
  account for nine skip events.
- Evidence: `/private/tmp/ws-win-39013da575-coreholder/EVIDENCE.md`.

Run 1 at `4bb8d7be356a`
(`/private/tmp/ws-win-4bb8d7be35-coreholder/EVIDENCE.md`) resolved 7 of 8
baseline failures with zero leaks. It identified the remaining Check 4
`TestThreeProcessLiveGuard` mismatch at then-line 1438: Windows spawn-stable
launches `ws-mcp-dashboard.exe`, while the audit expected source
`ws-mcp.exe`. Commit `39013da575aa` changes only
`cmd/ws-mcp/three_process_guard_test.go` to fix both managed-holder audits
and add regression coverage.

#### Review and local verification

Completed **full**, four-lens **:large** review over
`e70b086c91e48a60f96e65918ecd4dcd5f1e99de..39013da575aa8d77e18873f42ab4d80297f5d19b`.
Round 1 covered the original implementation; fresh Round 2 reviewers checked
closure and repair regressions. Verdict: **CLEAR, 0 Critical / 0 Important**,
with one carried optional Test Minor: foreign-schedule subscription coverage
at `daemon_start_cleanup_test.go:62`. All four final authenticated,
same-daemon, read-only clean receipts cover the exact final code range.
All findings artifacts were inspected; no escalation signal was emitted.

Final findings artifacts under
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/`:

- Correctness: `670ed017-01-findings.md`.
- Fit: `817dcd03-01-findings.md`.
- Test: `1aa9328d-01-findings.md`.
- Performance: `eb7c02fe-01-findings.md`.

Final unchanged-input local verification passed: command-package test
compilation; focused command-package race selection
`^(TestThreeProcess.*|TestTenantHistory.*)$` (six top-level tests and
14 history fixture leaf cases); `TestTestwaitRatchet` and
`TestWindowsTestStaticGuards`; Windows amd64 CGO-disabled command-package
test cross-compilation; and `git diff --check`. These checks emitted zero
warnings. The temporary Windows executable was removed. Evidence:
`/tmp/ws-three-process-test.log` and
`/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/chemoupstairsicypreachy/three-process-verify-39013da575.txt`.

Earlier integrated macOS `-race -count=1` runs covered all five affected
packages in split locked executions: wsholdergo/holderhub had 414 top-level
passes and no failures; cmd/ws-mcp had 761 passes, 2 failures, 9 skips;
wsagent had 3188 passes, 4 failures, 8 skips; wsdashboard had 3759 passes,
18 failures, 25 skips. Windows amd64 CGO-disabled test cross-compilation
passed for all five packages, with outputs removed. The macOS runs were
**not full-suite green**. Compiler warning count was zero; wsagent emitted
33 existing compaction-test warning diagnostics.

#### Verification limits and remaining base debt

The ThinkPad lacks `gcc`, so native Windows acceptance used
`CGO_ENABLED=0` and did not run Windows `-race`. macOS race checks cover
the local focused/package runs; they do not substitute for a native Windows
race run.

The following track/0.56 full-suite debt remains outside this eight-failure
ticket:

- wsdashboard's 18 failures reproduce at exact base `e70b086c91`: 17 stale
  seeded holder-association preflight cases and one `running_executable`
  empty `Version` versus the `0.50` floor.
- wsagent's deterministic `TestLeadRowTakenWhileNoDaemonRan` and
  `TestCommonCodeHasNoHarnessNameBranch` failures reproduce at that base.
  The broad-run close-slot Git SIGSEGV and ephemeral reset-timeout did not
  recur in isolated race repeats; their broad-run causes remain unproved.
- cmd/ws-mcp's broad-run process guards observed 14 `<defunct>` direct
  children. Their creator remains unproved: a narrow base subset passes,
  and the candidate diff makes no process start/kill/reap change. Final
  focused guards pass; this is not a claim that the broad failure was
  reproduced on base.

Base comparison and integrated logs are retained in
`/tmp/ws-windows-parity-{cmd,agent,dashboard}-base.jsonl` and
`/tmp/ws-windows-parity-{core,cmd,agent,dashboard}-race.jsonl`.
Native zero-failure/zero-leak acceptance satisfies this ticket's closure
gate without relabelling unrelated full-suite debt as passing.

#### Workflow observations

Large JSON log reads exceeded the ws/do inner payload ceiling; cursor chunks
were used. Full event arrays exceeded session-state storage limits; compact
summaries were retained. Read-only shell restrictions required filesystem reads
and JavaScript aggregation. Sibling/parent execution IDs were unavailable to a
reviewer's `exec.tail`; retained filesystem artifacts supplied verification
evidence. Faulted shutdown can return nil error with nonempty `Remaining`;
the cleanup regression checks `Remaining` explicitly. These observations were
reported to the lead.
