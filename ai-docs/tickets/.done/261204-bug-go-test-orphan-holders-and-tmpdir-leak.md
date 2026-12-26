---
title: Go 테스트 고아 프로세스(holder·dashboard) 및 $TMPDIR 잔여 디렉토리 누수 수정
related:
  261226-bug-ws-exec-gotmpdir-inside-protected-cache: adjacent $TMPDIR hygiene (.done); its relocated wsdev per-job GOTMPDIR root (ws-gotmp-*) must never match this ticket's sweep prefixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 99b8c5cd0aa1f78a
sage-review-completeness-reviewed: 99b8c5cd0aa1f78a
promoted: 2026-12-26
completed: 2026-12-26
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

The original trace identified four root causes. Two already landed elsewhere (re-verified against develop 2026-12-26):

1. **Meta-cutover holder cleanup — LANDED.** The stale `stopAllHoldersInDir` (scanning `holders/` instead of `holders-go/`) no longer exists (empty search for `stopAllHoldersInDir` under `agents-plugin-tool/cmd/ws-mcp`). `cleanupMetaHolders` (`agents-plugin-tool/cmd/ws-mcp/meta_cleanup_test.go#L23-L65`, commit 5b4e37fa2a "test(meta): drain native and legacy cutover holders", 2026-12-08) drains core holders through the canonical `wsholdergo.Discover` and legacy holders through `wsholder.New(...).StopAll()`, failing the test via `t.Errorf` on any unauthenticated survivor; it is registered by `envWithManifest` (`meta_cutover_integration_test.go#L420`).
2. **Detached dashboard teardown fallback — LANDED.** `dashboardTestEnv` (`agents-plugin-tool/cmd/ws-mcp/dashboard_test.go#L158-L179`, used by every `dashboard_heavy_test.go` fixture) registers `cleanupDashboardTestDaemons` (`dashboard_cleanup_test.go#L49-L96`), which tracks each daemon generation's kernel identity, drains fixture holders, requests graceful HTTP shutdown, then escalates SIGTERM → SIGKILL on the identity-verified, fixture-owned PID (`stopDashboardTestDaemon`, `dashboard_cleanup_test.go#L98` onward; commits b71be2551f "contain dashboard daemon generations and launchd groups" and 549eba7390 "verify every fixture process before termination", 2026-12-08).
3. **Suite-level `TestMain` temp homes — STILL LIVE.** `internal/mcp/server_test.go#L72-L92` (`ws-mcp-test-cache-*`, `ws-mcp-test-config-*`, `ws-mcp-test-gitconfig-*`), `internal/wsagent/standin_test.go#L78-L95` (`wsagent-test-homes-*`), and `cmd/ws-mcp/main_test.go#L98-L103` (`ws-mcp-cmd-test-home-*`) create homes with `os.MkdirTemp("", <prefix>)` and rely solely on deferred/trailing `os.RemoveAll`, so killed/timed-out suites (`go test -timeout` panics, SIGKILL) leave them permanently in `$TMPDIR`.
4. **Persistent lock files in `$TMPDIR/ws-notes-locks` — STILL LIVE.** `repoLockPath` (`internal/wsnote/repo_store.go#L102-L109`) places one never-deleted flock file per distinct absolute repo-note path under `os.TempDir()/ws-notes-locks`; repo-layer test writes against `t.TempDir()` targets (`internal/wsnote` tests, `internal/mcp/dashboard_notes_test.go`, in-process `note.write` via `internal/mcp/note_tools.go#L56`) add a permanent host entry per ephemeral path.

## Decisions

- **(8680) Stale TestMain home sweep criteria [technical, auto-confirmed].** New suite homes embed the creating PID in their name (`os.MkdirTemp("", <prefix>+strconv.Itoa(os.Getpid())+"-")`). Before creating its home, each `TestMain` sweeps top-level `$TMPDIR` entries matching only its own known prefixes and removes a directory when (a) its name has the exact `<prefix><pid>-<rand>` shape (decimal PID followed by `-`) and that PID is no longer alive, or (b) its mtime is at least 24h old. Any other name under the prefix (including legacy `os.MkdirTemp` names `<prefix><random digits>` with no `-` after the digits) is legacy and goes by the 24h age rule only, never by PID. Liveness is conservative: a PID is dead only when the OS positively reports no such process (on Unix `kill(pid, 0)` returning `EPERM` counts as alive; on Windows an open-process failure other than invalid-parameter counts as alive). A live PID with mtime under 24h is always kept. Concurrent sweepers may race, so an already-gone entry (`ENOENT`) counts as successfully removed. The helper takes one prefix per home, so a `TestMain` creating several homes (`internal/mcp` creates three) calls it once per prefix. Each sweep removes at most 256 entries per prefix (best-effort, errors reported to stderr, never failing the suite) so suite startup stays bounded while the legacy backlog drains across runs. 24h exceeds the longest sanctioned suite timeout (40m for `./internal/mcp`) by a wide margin, so no live run can be swept.
  - Rejected: signal-trapped cleanup only — `go test -timeout` panics and SIGKILL bypass deferred cleanup and signal handlers, which is how the leak arises.
  - Rejected: owner-PID marker file inside the home — adds an entry under `WS_CACHE_HOME`/`WS_CONFIG_HOME` roots that tests may enumerate.
  - Rejected: age-only sweep — needlessly delays reclaiming homes of crashed runs; the PID check reclaims them on the next run.
- **(8681) Test-scoped `ws-notes-locks` root [technical, auto-confirmed].** Add an exported test hook `wsnote.SetRepoLockRootForTest(dir string) (restore func())` (precedent: `wsconfig.SetWatchProbeForTest` at `internal/wsconfig/notify.go#L165`, `wsracegroup.SetGrantTimeoutForTest` at `internal/wsracegroup/server.go#L210`); `repoLockPath` resolves `<root>/ws-notes-locks/<sha256>.lock` with `root` defaulting to `os.TempDir()`. `TestMain` in `internal/wsnote` (new `main_test.go`, suite home prefix `wsnote-test-home-` created through the (8680) helper), `internal/mcp`, and `cmd/ws-mcp` installs it pointing at its suite temp home. Production lock path and per-key identity are unchanged (T0).
  - Rejected: a `WS_*` environment override — adds a new shipped env surface and changes production lock-root resolution.
  - Rejected: redirecting `TMPDIR` in `TestMain` — lengthens every `t.TempDir()`/socket path (Darwin unix-socket length limit) and trips the `/var` → `/private/var` canonicalization gotcha for watcher tests.
  - Rejected: pruning lock files in production — violates the flock unlink/recreate inode-split constraint below.
- **(8682) Trim landed Goals 1–2 [technical, auto-confirmed].** The holder (`cleanupMetaHolders`) and dashboard (`cleanupDashboardTestDaemons`/`stopDashboardTestDaemon`) teardown goals and their dedicated regression tests are dropped from this ticket: both helpers already self-assert by failing the owning test on unauthenticated survivors (see Background items 1–2).
- **(8683) Scope boundary [technical, auto-confirmed].** Only the named `TestMain` prefixes and the repo-layer `ws-notes-locks` root are covered. Generic `t.TempDir()` residue left by killed test binaries (e.g. `TestCompanionStdioHandoff*` from `internal/mcp/dashboard_companion_test.go`) is Go `testing`-owned and out of scope. No `cmd/ws-mcp` test was found writing the repo note layer from a spawned ws-mcp subprocess (`worker_notes_wiring_test.go` and `agent_lead_start_test.go` call `note.write` in-process), so the in-process hook covers all known test writers.

## Constraints

- **Compatibility tier:** `T0` (test harnesses and an exported test-only hook; production lock path, wire, and store formats unchanged).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Unix `flock` safety:** Never naively `os.Remove` a live flock file immediately after `Unlock` (open-unlink-recreate inode split race across concurrent holders). `ws-notes-locks` handling stays test-root isolation only (8681).
- **Cross-platform:** PID liveness and the sweep must build and pass `go vet` on Unix (macOS/Linux) and Windows (`GOOS=windows go vet ./...`). Keep `internal/wstestutil` free of non-stdlib internal imports (it is currently stdlib-only and imported by many packages' tests), using build-tagged liveness files if needed.
- **Live user process / run safety:** The sweep only touches top-level `$TMPDIR` directories matching the suite's own prefixes (`ws-mcp-test-cache-`, `ws-mcp-test-config-`, `ws-mcp-test-gitconfig-`, `wsagent-test-homes-`, `ws-mcp-cmd-test-home-`, `wsnote-test-home-`); never `ws-gotmp-*` (261226-bug-ws-exec-gotmpdir-inside-protected-cache), never `ws-notes-locks`, never by global process name.
- **Test waits:** Age classification is tested by backdating with `os.Chtimes`, never by sleeping (`rule.unified-test-wait-criteria`).
- **Out of scope:** generic `t.TempDir()` residue from killed binaries (8683); one-time manual cleanup of the existing host backlog.

## Prior Decisions

- d0cf6b8078 (2026-08-12, commit): "The lock file itself is still never deleted after use (same as store.go's rmw and the machine/worktree layers) — only its location changed. That is intentional: os.TempDir() is not git-tracked" — bearing: constrains
- d0cf6b8078 (2026-08-12, commit): "Lock keyed by sha256(abs(targetPath)), not the raw hex key filename, so distinct target files across different repo roots ... can never share a lock path" — bearing: constrains
- 261226-bug-ws-exec-gotmpdir-inside-protected-cache (2026-12-26, commit c36390f902): "Name check: ws-gotmp- does not match the 261204 $TMPDIR sweep prefixes (ws-mcp-test-config-*, ws-mcp-test-cache-*, wsagent-test-homes-*, ws-mcp-cmd-test-home-*, ws-notes-locks)." — bearing: constrains
- 261226-bug-ws-exec-gotmpdir-inside-protected-cache (2026-12-26, commit c36390f902): "Test seams: package var devTempDir (default os.TempDir) and Unix devRootOwner; a wsdev-only TestMain points devTempDir at a lazily created MkdirTemp dir removed at exit" — bearing: supports
- 261226-bug-ws-exec-gotmpdir-inside-protected-cache (2026-12-26, commit c36390f902): "Go 1.26 testing roots t.TempDir() at $GOTMPDIR when set ... while os.TempDir()=$TMPDIR" — bearing: constrains
- beebb3add2 (2026-12-23, commit): "Shared and stamped fixture processes lack the Go test guard. Inject the existing empty backend at link time to avoid host process enumeration without enabling consent." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wstestutil new sweep helper; internal/wsnote/repo_store.go; new internal/wsnote/main_test.go; internal/mcp/server_test.go; internal/wsagent/standin_test.go; cmd/ws-mcp/main_test.go |
| scope.surface | cross-module | shared wstestutil helper consumed by three packages' TestMain; exported wsnote test hook consumed by internal/mcp and cmd/ws-mcp |
| scope.new_public_symbol | yes | wsnote.SetRepoLockRootForTest and an exported wstestutil suite-home helper |
| scope.new_type_contract | no | no new types; hook is func(dir string) (restore func()) |
| scope.test_surface | new-files | new internal/wsnote/main_test.go and a wstestutil sweep unit test; existing TestMains edited |
| complexity.reuse_points | confirmed | wsconfig.SetWatchProbeForTest at internal/wsconfig/notify.go#L165; execjob devTempDir TestMain seam c36390f902; liveness pattern internal/wsstate/process_alive_unix.go and process_alive_windows.go |
| complexity.side_effect_risk | moderate | sweep deletes directories in the shared host TMPDIR that concurrent test runs may own; guarded by prefix, PID liveness, and 24h age |
| risk.correctness | moderate | PID parsing and liveness classification across Unix and Windows plus concurrent sweepers racing RemoveAll; PID-in-name lengthens home paths under Darwin socket-length limits |
| risk.fit | low | follows existing exported ForTest hook and TestMain temp-seam precedents in wsconfig, wsracegroup, execjob |
| risk.test | moderate | tests manipulate real TMPDIR entries; must backdate with os.Chtimes and isolate the sweep root to avoid touching host dirs |
| risk.security_or_contract | low | production repoLockPath default unchanged at internal/wsnote/repo_store.go#L102-L109; hook is test-only; deletions restricted to test-owned prefixes |

## Phases

### Phase 1: Sweep stale TestMain homes and isolate test ws-notes-locks

**Goals:**
1. **Stale-home sweep helper (8680):** Add an `internal/wstestutil` helper that, given a prefix, sweeps stale sibling homes per (8680) and then creates a fresh PID-tagged home. The sweep root must be injectable so unit tests run against a `t.TempDir()` root, never the host `$TMPDIR`.
2. **Adopt in suite `TestMain`s:** Replace the `os.MkdirTemp("", <prefix>)` home creation in `internal/mcp/server_test.go` (`ws-mcp-test-cache-`, `ws-mcp-test-config-`, `ws-mcp-test-gitconfig-`), `internal/wsagent/standin_test.go` (`wsagent-test-homes-`), and `cmd/ws-mcp/main_test.go` (`ws-mcp-cmd-test-home-`) with the helper, keeping the existing exit-time `os.RemoveAll`.
3. **Test-scoped `ws-notes-locks` (8681):** Add `wsnote.SetRepoLockRootForTest`; install it from a new `internal/wsnote` `TestMain` (its own `wsnote-test-home-` suite home via the Goal 1 helper) and from the `internal/mcp` and `cmd/ws-mcp` `TestMain`s, pointing into the suite home.
4. **Regression tests:**
   - Sweep: dead-PID home removed; live-PID home (`os.Getpid()`) kept; legacy PID-less home backdated ≥24h removed and fresh one kept; fresh legacy `<prefix><digits>` name (no trailing `-`) kept even when the digits are not a live PID; entry removed concurrently before `RemoveAll` reports no error; non-matching names (`ws-gotmp-*`, `ws-notes-locks`) kept; per-prefix cap honored.
   - Lock root: with the hook installed, `repoLockPath` resolves under the hook root; after `restore()` it resolves under `os.TempDir()/ws-notes-locks` again.

**Verification:**
- `go test -count=1 ./internal/wstestutil/... ./internal/wsnote/...` (record host `$TMPDIR/ws-notes-locks` entry count before/after: unchanged).
- `go test -count=1 ./internal/mcp -run '^TestDashboardNotes'` and `go test -count=1 ./cmd/ws-mcp -run '^TestDaemonWorkerNotesWiringWarmCacheAndLiveUpdates$'` (host `ws-notes-locks` count unchanged; no new PID-less home left behind).
- `go test -count=1 ./internal/wsagent -run '^TestInheritedWSEnvIsScrubbed$'` (exercises the edited `TestMain`).
- `go vet ./...` and `GOOS=windows go vet ./...`.
- `go test ./internal/wstestutil -run '^TestTestwaitRatchet$'` (no new sleeps or deadline loops).

### Result (69d4efee67) - 2026-12-26

**What landed** (commits 2e211ccb0a, 182f997e04, 69d4efee67):
- **Sweep helper.** `wstestutil.NewSuiteHome(prefix)` is new. It is stdlib-only and lives in `internal/wstestutil/suitehome.go`, with liveness checks in `process_alive_{unix,windows,other}.go`. It applies the (8680) sweep, then creates `<prefix><pid>-<rand>`.
  - **What gets swept:** a home is removed when its exact `<pid>-` shape names a PID the OS positively reports dead, or when it is at least 24h old. Legacy names are swept by age only.
  - **Liveness rules:** on Unix, only ESRCH means dead. On Windows, only `ERROR_INVALID_PARAMETER` or a signaled handle means dead. Other platforms always report alive.
  - **Limits:** each sweep stops after 256 removals or 256 failures. ENOENT counts as removed. Unsafe prefixes (empty, path separator, glob) are rejected before any sweep.
- **Startup cost (review repair).** The listing uses unsorted `Readdirnames` batches.
  - Test-binary helper re-execs skip the sweep through the inherited PID marker `WSTESTUTIL_SUITE_HOME_SWEPT_BY`.
  - Host `$TMPDIR` has 146,745 entries. One listing takes about 77 ms, versus about 112 ms for the earlier sorted `ReadDir`.
- **Adoption.** These `TestMain`s now use the helper:
  - `internal/mcp`: cache, config and gitconfig homes
  - `internal/wsagent`: `wsagent-test-homes-`
  - `cmd/ws-mcp`: `ws-mcp-cmd-test-home-`
  - `internal/wsnote`: new `main_test.go`, `wsnote-test-home-`
- **Lock root.** `wsnote.SetRepoLockRootForTest(dir) (restore func())` is an atomic override of the `repoLockPath` root. The production default `os.TempDir()` and the lock identity are unchanged (T0).
  - `internal/wsnote` and `cmd/ws-mcp` point it at the suite home.
  - `internal/mcp` points it at its gitconfig suite dir, because tests enumerate the cache and config homes.
- **Guard update.** The wsagent stand-in-gate AST guard (`TestPreLaunchProbeStandinIsEnvironmentGated`) now recognizes `NewSuiteHome` as the home allocation.

**Verification:**
- `go vet` passes on darwin and with `GOOS=windows` for wstestutil, wsnote, wsagent, mcp and cmd/ws-mcp. `GOOS=linux` vet and a js/wasm build of wstestutil also pass.
- `go test -count=1 ./internal/wstestutil/... ./internal/wsnote/...`: ok. This includes `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- `./internal/mcp -run '^TestDashboardNotes'`: ok.
- `./cmd/ws-mcp -run '^TestDaemonWorkerNotesWiringWarmCacheAndLiveUpdates$'`: PASS, 0 leaked children.
- `./internal/wsagent -run '^TestInheritedWSEnvIsScrubbed$'`: ok.
- Full non-race `go test -count=1 ./internal/wsagent`: ok (409s).
- Host `ws-notes-locks` count was 23856 before and after both verification runs. No new suite homes were left behind.
- The first live sweep reclaimed 1280 legacy homes (5 prefixes × 256 cap).

**Review:** full (correctness, fit, test, performance at large) over 6f52372caf..2e211ccb0a.
- Round 1: performance raised one Important (startup listing cost multiplied by re-execs), fixed in 182f997e04. Round 2 performance came back clean.
- Minor fixes: `suiteHomeStaleAge` unexported, separate failure cap, PID-namespace doc caveat, deterministic classification test, EPERM/PID 1 liveness test, test for entries that vanish before stat, test that unsafe prefixes are rejected before sweeping.
- Remaining Minor: `internal/mcp` lists `$TMPDIR` three times, once per prefix, as decision (8680) requires. That costs about 0.23 s once per package run.

**Decisions:** `internal/mcp` puts its lock root in the gitconfig suite dir rather than the cache or config homes, because tests enumerate those. The sweep marker is not `WS_`-prefixed, so the `TestMain` `WS_*` scrubbers keep it.
