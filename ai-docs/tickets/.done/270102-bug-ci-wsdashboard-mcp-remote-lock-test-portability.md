---
title: "CI Windows·크로스OS 테스트 픽스처 이식성 수정 (wsdashboard·mcp·remote-lock)"
related:
  270102-bug-v0573-windows-runtime-card-open-prepare-and-8dot3-confinement: sibling
  270102-bug-ci-rest-test-portability-shard-split-and-checksum-script: sibling
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 33eeea53dd22980e
sage-review-completeness-reviewed: 33eeea53dd22980e
promoted: 2027-01-02
completed: 2027-01-02
---

# Fix Cross-OS and Windows Test Fixture Portability in wsdashboard, mcp, and cmd/ws-mcp

## Background

Pre-Final-Gate `v0.57.3` GHA CI Run 1 (`53253400036`, `release/0.57.3 @ f28828fdc397`, cut `cf718309a6f3`) finished RED (22 pass / 23 failing jobs + verdict / 2 skip). Mandatory `explore:xlarge` audit (`id:ruckusdeservingcreativereferee`) proved 20 of 23 failing jobs are non-production defects (`TEST_FIXTURE_ONLY`, `CI_HARNESS_OR_SHARD_BUDGET`, or `RELEASE_SCRIPT_DEFECT`) with zero security bypasses, deadlocks, or confirmed data loss.

This C1 ticket fixes strictly `*_test.go` fixture portability defects across `internal/wsdashboard`, `internal/mcp`, and `cmd/ws-mcp` (clusters `1a/1b/1c`, `5a/5b/5g`, `6a/6b`, `7a/7c`) with **zero production source changes** and **zero file overlap** with sibling P1 (`270102-bug-v0573-windows-runtime-card-open-prepare-and-8dot3-confinement`, concurrent branch, which owns production fixes plus `fs_read_git_metadata_test.go`) or sibling C2 (`270102-bug-ci-rest-test-portability-shard-split-and-checksum-script`).

## Decisions

- **(11095) (RS ON, `release-ship-scope-audit-270102`) — Split `v0.57.3` CI Run 1 remediation into three disjoint standalone T0 `bug` tickets on `develop` (`P1`, `C1`, `C2`).** Zero `blocked-by:` so all three implement in parallel. Whether C1+C2 cherry-pick onto `release/0.57.3` alongside P1 remains reserved for Owner policy ask `(11084)`. Compatibility tier: **T0 transparent** against `v0.57.1` (strictly test-only changes; zero wire, store, MCP, or production runtime changes; preserves Compat Row 162 at `ai-docs/manuals/release-compatibility.md:314`).
  - *Rejected:* Editing production routing, confinement, or remote-lock code to mask test-fixture portability bugs; coupling test-only fixes into P1.
- **(11097) (RS ON) — Strictly `*_test.go` fixture repairs across clusters `1a/1b/1c`, `5a/5b/5g`, `6a/6b`, and `7a/7c`:**
  1. **`1a/1b/1c` (`internal/wsdashboard/fs_outside_parity_test.go`, intro `c87da571fe`):**
     - `1a`/`1b` (`TestOutsideParityHTMLFileTabAndSVG`, `TestOutsideParityMarkdownScopedTargets`, `:159-171,358-359,426-427`): Real `ServeMux` (`daemon_http.go:43,80`) canonicalizes literal parent segments (`fs_outside_test.go:125`) with `301` before dispatch, and the cleaned URL is still refused `404` (`fs_routes.go:547-550`, `fs_outside.go:453-458`, `fs_outside_targets.go:94-113`), whereas the test helper `refusedPath` only followed `307`. Update the test helper to follow `301` or `307` once while retaining the same-anchor relative `Location` check and final `404` refusal assertion. Zero routing change.
     - `1c` (`TestOutsideParityRemintAfterExpiryAndRestart`, `:135-157,566-576`): `fs_outside.go:541-545` emits native `filepath.Join` into `body[data-abs]`, which `outsideParityURL` treated as a URL requiring `/page.html`. Extract `data-abs` verbatim and compare using native or `filepath.ToSlash` forms while keeping stale-refusal and remint assertions.
  2. **`5a/5b/5g` (`internal/mcp/`):**
     - `5a` (`TestFSReadConfinementUnitConfigErrors` in `fs_read_confinement_unit_test.go:314-338`, intro `329dafb825`): Primes absent config then writes malformed config externally while `wsconfig/ram_snapshot.go:18-23,205-229` reuses the missing snapshot until invalidation. Use `mustWrite` (`server_test.go:589-600`) or `wsconfig.InvalidatePath(path)` (`ram_snapshot.go:369-374`) after external write so malformed config read errors are exercised deterministically.
     - `5b` (`TestPrepareClone/claim_preserves_confirmation` in `prepare_grace_test.go:91-98`, intro `2c2d35d26a`; fixture context `do_tool_test.go:43-53`): `agent_keys.go:188-207` and `server_sessions.go:327-343` intentionally canonicalize root (`runneradmin`) while preserving launch `cwd` (`RUNNER~1`). Assert canonical root and original launch `cwd` separately after ledger checks.
     - `5g` (`TestFSReadConfinementOpenedHandles/moved` & `TestFSReadConfinementWalkOpenedDirectorySkip` in `fs_read_confinement_walk_test.go:156-179,238-257`, intro `e2377e0e7f`): Calling `t.Skip` (`:166,244`) or `t.Skipf` (`:173,249`) inside the opened-handle callback triggers `runtime.Goexit`, bypassing normal `Close` in `server_fs_walk.go:101-109,193` and causing Windows `TempDir` `RemoveAll` failure on the still-open handle. Return cleanly from the hook so normal unwind closes handles before skipping (or inject a moved-handle result on Windows).
  3. **`6a/6b` (`cmd/ws-mcp/`):**
     - `6a` (`TestPostFetchCleanupRemovalFailureReportsQuarantine` in `lock_remote_post_fetch_test.go:251-252`, `TestSharedCacheUnsafeRootIsolation` & `TestSharedCachePartialSweepNoticeAndIndependentPasses` in `lock_remote_shared_cache_test.go:467-468,545-546`, intro `be3f153d35`/`4418505ae7`): Production code formats paths with `%q` (`lock_remote_post_fetch.go:356`, `lock_remote_shared_cache.go:45-47`), escaping Windows backslashes. Match `strconv.Quote(path)` while retaining all quarantine/refusal reason assertions. Zero Row 162 wire/storage change.
     - `6b` (`TestPostFetchCleanupPreservesUnsafeOrBusyWorkspace/ancestor_swap` in `lock_remote_post_fetch_test.go:70-75,200-216,234`, intro `be3f153d35`): Windows blocks renaming a live claimed project ancestor with open lock files. Simulate a mismatched captured ancestor identity (`remotePostFetchWorkspace.ancestry` at `lock_remote_post_fetch.go:145-149,172-178,310-317`) without moving live lock files while retaining the preservation assertion.
  4. **`7a/7c` (`internal/wsdashboard/`):**
     - `7a` (`TestDeliveredSystemProjection` in `delivered_system_test.go:203,414` and `TestDeliveredStampProjection/opaque_chips` in `delivered_stamp_test.go:158`, intro `3138daaf76`/`45ebda3948`/`49ac125e4c`): `/fixture/notes.txt` lacks a Windows drive volume (`wsinbox/textfile.go:366-368` requires `filepath.IsAbs`). Use `filepath.Join(t.TempDir(), "notes.txt")`.
     - `7c` (`TestEnsurePassesStartIntentAndAgreesWithStartDaemon/.../upgrade_prepared` in `minor_floor_test.go:370-421`, `daemon_test.go:310-319,364-370`): Teardown closes only already-registered successors and waits only for the old daemon, racing with async successor spawn holding `companion-messenger/seg-0000000000000002.jsonl` open during Windows `TempDir` `RemoveAll`. Join in-flight async spawns before collecting/closing and wait for successor `Done` (`daemon_runtime.go:650-661`, `companion_messenger_ring.go:374-388,444-451`), releasing `s.mu` before waiting/closing so spawned goroutines cannot deadlock.
  - *Rejected:* Weakening any security, confinement, quarantine, or refusal assertions; skipping affected tests unconditionally on Windows; touching production source files in C1.
- **(11111) [technical] (auto-confirmed) — Keep `internal/mcp/do_tool_test.go` read-only and fix Cluster 5b solely in `internal/mcp/prepare_grace_test.go`.** `doTestServerWithEnv` (`do_tool_test.go:43-53`) is shared across `internal/mcp` and intentionally supplies `t.TempDir()` (`RUNNER~1` on Windows); canonicalizing `root` there would mask launch-`cwd` preservation instead of asserting canonical root and original launch `cwd` separately in `prepare_grace_test.go:97` per `(11097)`.
  - *Rejected:* Canonicalizing `root` inside `do_tool_test.go:43-53`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Strictly `*_test.go` only (T0 transparent):** Zero edits to production `.go` files, wire formats, or Compat Row 162 (`release-compatibility.md:314`).
- **Disjoint scope:** Do NOT edit `fs_read_git_metadata_test.go`, `card_open*`, `prepare_spill_read*`, `fs_pipe*`, `wsagent/*` (owned by P1, `270102-bug-v0573-windows-runtime-card-open-prepare-and-8dot3-confinement`) or `wslive/*`, `wsmailbox/*`, `wsharnessupdate/*`, `execjob/*`, `wsrsrc/*`, `.github/workflows/*`, `scripts/*` (owned by C2).
- **Testing guardrails (`testing.md`):** Preserve `TestWindowsTestStaticGuards` and `TestTestwaitRatchet` with zero raw sleeps or new ratchet rows.

## Prior Art

Claim evidence from `explore:xlarge` audit (`id:ruckusdeservingcreativereferee`) verified against current worktree; locate exact edit sites by test/symbol search:

- **Cluster `1a/1b/1c` (`internal/wsdashboard`):** `fs_outside_parity_test.go:135-157,159-171,358-359,426-427,566-576` (intro `c87da571fe`); `daemon_http.go:43,80`; `fs_outside_test.go:125`; `fs_routes.go:547-550`; `fs_outside.go:453-458,541-545`; `fs_outside_targets.go:94-113`.
- **Cluster `5a/5b/5g` (`internal/mcp`):** `fs_read_confinement_unit_test.go:314-338` (intro `329dafb825`); `wsconfig/ram_snapshot.go:18-23,205-229,369-374`; `server_test.go:589-600` (`mustWrite`, already reused at `fs_read_confinement_test.go:358`; note `0644`/`0755` vs `0600`/`0700` if preferring direct `wsconfig.InvalidatePath`); `prepare_grace_test.go:91-98` (intro `2c2d35d26a`); `do_tool_test.go:43-53` (read-only shared helper); `agent_keys.go:188-207`; `server_sessions.go:327-343`; `fs_read_confinement_walk_test.go:156-179,238-257` (intro `e2377e0e7f`; both `t.Skip` at `:166,244` and `t.Skipf` at `:173,249`); `server_fs_walk.go:101-109,193`; `fs_handle_path_{darwin,linux,other,windows}.go`.
- **Cluster `6a/6b` (`cmd/ws-mcp`):** `lock_remote_post_fetch_test.go:70-75,200-216,234,251-252` (intro `be3f153d35`); `lock_remote_shared_cache_test.go:467-468,545-546` (intro `4418505ae7`); `lock_remote_post_fetch.go:145-149,172-178,310-317,356` (`remotePostFetchWorkspace.ancestry` map + `%q` format); `lock_remote_shared_cache.go:45-47`; Compat Row 162 (`ai-docs/manuals/release-compatibility.md:314`).
- **Cluster `7a/7c` (`internal/wsdashboard`):** `delivered_system_test.go:203,414` and `delivered_stamp_test.go:158` (intro `3138daaf76`/`45ebda3948`/`49ac125e4c`); `wsinbox/textfile.go:366-368` (note `CaptureBlock` `/fixture/image.png` at `wsinbox/captures.go:74,201` already accepts leading `/` cross-OS); `minor_floor_test.go:370-421`; `daemon_test.go:43,283-370` (`waitDone` and `inProcessSpawner`, reused across 19 sites in `daemon_test.go`, `minor_floor_test.go`, and `ensure_electron_test.go:61,171-178,232`); `daemon_runtime.go:650-661`; `companion_messenger_ring.go:374-388,444-451`.

## Prior Decisions

- 4418505ae7 (2027-01-02, commit): "Pin the confirmed declared-root contract, including no ambient env/PATH/remote_links discovery with marker decoys, and 64 accepted versus 65 rejected across config, native consumers, payload and trim" — bearing: constrains
- 330264e3d1 (2027-01-02, commit): "Compat Row 162 settles the global-only, non-portable behavior; transfer_portability.go already hard-excludes the key." — bearing: constrains
- be3f153d35 (2027-01-01, commit): "Use a causal transfer barrier and the injected cleanup Snapshot/Check/Remove seams to establish ordering, admission/claim ownership, live holds and queued/active siblings, fallback workspace identities" — bearing: constrains
- 261231-feat-wb-rubber-stamp-inline-and-sysmsg-render (2027-01-01, Result): "Delivered requests use localized state labels and preserve adjacent prose, truncated lines, stream keys and copy indices. The labels describe a request without asserting that the board committed it." — bearing: constrains
- c87da571fe (2026-12-30, commit): "Follow URLs parsed from real mint, Markdown, HTML redirect and remint responses to exercise owner/LAN/PWA/agent policy and retained grant scope." — bearing: constrains
- 22bc12a63f (2026-11-24, commit): "Enforced identical minor-floor rules across Go Ensure (before drain or spawn), Go StartDaemon (under dashboard.lock before side effects, with Ensure propagating --start-intent)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Edits 10 *_test.go files across agents-plugin-tool/internal/wsdashboard (fs_outside_parity_test.go, delivered_system_test.go, delivered_stamp_test.go, minor_floor_test.go, daemon_test.go), internal/mcp (fs_read_confinement_unit_test.go, prepare_grace_test.go, fs_read_confinement_walk_test.go), and cmd/ws-mcp (lock_remote_post_fetch_test.go, lock_remote_shared_cache_test.go). |
| scope.surface | internal | Strictly *_test.go files only across internal/wsdashboard, internal/mcp, and cmd/ws-mcp; zero production source, wire, store, or exported API changes. |
| scope.new_public_symbol | no | Zero exported symbols added or modified; only test assertions and unexported test helpers (outsideParityURL, refusedPath, inProcessSpawner) are updated. |
| scope.new_type_contract | no | Zero new types or interface contracts; existing test helpers and production contracts remain unchanged. |
| scope.test_surface | existing | Modifies existing *_test.go suites across internal/wsdashboard, internal/mcp, and cmd/ws-mcp; verified via targeted go test runs (covering all inProcessSpawner callers) plus internal/wstestutil TestWindowsTestStaticGuards and TestTestwaitRatchet. |
| complexity.reuse_points | confirmed | Existing mustWrite (server_test.go#L589-L600) or wsconfig.InvalidatePath (ram_snapshot.go#L369-L374), remotePostFetchWorkspace.ancestry (lock_remote_post_fetch.go#L145-L149), waitDone and inProcessSpawner (daemon_test.go#L43,#L283-L370), and fsHandlePath helpers. |
| complexity.side_effect_risk | moderate | Shared test helper inProcessSpawner (daemon_test.go#L283-L370) is reused across 19 sites in daemon_test.go, minor_floor_test.go, and ensure_electron_test.go, so closeAll must release s.mu before waiting/closing and avoid stalling on early failure when an older daemon closes in t.Cleanup; keeping do_tool_test.go read-only avoids shared-setup side effects. |
| risk.correctness | moderate | Touches security-relevant confinement, redirect-refusal, quarantine, and daemon-teardown tests across 3 packages; careless edits could weaken 404/refusal/confinement/quarantine checks or deadlock/stall inProcessSpawner.closeAll. |
| risk.fit | low | Strictly test-only T0 changes following established helpers (wsconfig.InvalidatePath, strconv.Quote, filepath.Join(t.TempDir(), ...), waitDone) with zero production edits and verified disjoint scope from P1 and C2. |
| risk.test | moderate | Several failures (RUNNER~1 short paths, backslash quoting, open-handle TempDir RemoveAll sharing violations) only reproduce on native Windows and require native Windows or Windows GHA CI confirmation alongside local targeted tests and wstestutil static guards. |
| risk.security_or_contract | low | Zero production code, wire protocol, store format, or Compat Row 162 changes; all security, confinement, quarantine, and refusal assertions remain strictly enforced. |

## Phases

### Phase 1: Fix Cross-OS and Windows Test Fixture Portability (`1a-1c`, `5a/5b/5g`, `6a/6b`, `7a/7c`)

#### Behavioral Contract

- Only the 10 `*_test.go` files listed under clusters `1a/1b/1c`, `5a/5b/5g`, `6a/6b`, and `7a/7c` are modified (`do_tool_test.go` stays read-only per `(11111)`); zero production `.go` files change.
- `fs_outside_parity_test.go` follows `301` or `307` once in `refusedPath` while keeping same-anchor relative `Location` and final `404` refusal assertions, and extracts `body[data-abs]` verbatim and compares using native or `filepath.ToSlash` forms while keeping stale-refusal and remint assertions.
- `fs_read_confinement_unit_test.go` invalidates the RAM snapshot (`mustWrite` or `wsconfig.InvalidatePath(path)`) after external malformed-config write so config read errors are exercised deterministically.
- `prepare_grace_test.go` (leaving shared `do_tool_test.go` untouched per `(11111)`) asserts canonical root (`runneradmin`) and original launch `cwd` (`RUNNER~1`) separately after ledger checks.
- `fs_read_confinement_walk_test.go` returns cleanly from the opened-handle callback instead of calling `t.Skip` or `t.Skipf` inside it so handles unwind and close before skipping (or injects a moved-handle result on Windows).
- `lock_remote_post_fetch_test.go` and `lock_remote_shared_cache_test.go` match `strconv.Quote(path)` while retaining all quarantine/refusal reason assertions, and `TestPostFetchCleanupPreservesUnsafeOrBusyWorkspace/ancestor_swap` switches uniformly cross-OS (matching `(11097)` unconditionally, without OS branching) to mutating captured `remotePostFetchWorkspace.ancestry` instead of renaming live claimed lock-file ancestors.
- `delivered_system_test.go` and `delivered_stamp_test.go` replace `/fixture/notes.txt` with `filepath.Join(t.TempDir(), "notes.txt")`.
- `minor_floor_test.go` and `daemon_test.go` join in-flight async successor spawns (`inProcessSpawner`) before collecting/closing and wait for successor `Done` (without holding `s.mu` across wait/close) so `companion-messenger/seg-0000000000000002.jsonl` is closed before `TempDir` `RemoveAll`. Teardown must also account for callers such as `ensure_electron_test.go:171-178` where an older daemon closes via `t.Cleanup` (after `defer sp.closeAll()`) with a long `lockWait`, so an early test failure does not stall waiting out `lockWait` (e.g., via cleanup-ordered registration or context/predecessor cancellation on teardown).
- All security, confinement, quarantine, refusal, stale-handle, and ledger assertions remain enforced; zero unconditional Windows skips or raw sleeps are introduced.

#### Verification

Run all local `go test` commands from `agents-plugin-tool/` (module root); these local checks gate Phase 1 worker completion:

- `go test -count=1 ./internal/wsdashboard -run '^Test(OutsideParity.*|Delivered(System|Stamp)Projection|Ensure.*|HungDaemonIsLeftAlone|MinorFloor.*)$'` (covers all 19 `inProcessSpawner` call sites across `daemon_test.go`, `minor_floor_test.go`, and `ensure_electron_test.go` in addition to `1a-1c` and `7a`)
- `go test -count=1 ./internal/mcp -run '^Test(FSReadConfinement(UnitConfigErrors|OpenedHandles|WalkOpenedDirectorySkip|LiveConfig)|PrepareClone)$'`
- `go test -count=1 ./cmd/ws-mcp -run '^Test(PostFetchCleanup.*|SharedCache.*)$'`
- `go test -count=1 ./internal/wstestutil -run '^Test(WindowsTestStaticGuards|TestwaitRatchet)$'`
- **Lead / CI Windows gate (post-implementation, before release/cherry-pick):** Native Windows verification (Office PC `C0000146` or Windows GHA CI) confirms all 10 test groups pass cleanly without teardown sharing violations or `RUNNER~1`/backslash mismatches.

### Result (16215a8b9d) - 2027-01-02

- **Landed (4 strictly test-only, cherry-pickable commits across the 10 scoped `*_test.go` files; zero production `.go`, `do_tool_test.go`, `ensure_electron_test.go`, or `release-compatibility.md` edits):**
  - `efa35806fe` (`internal/wsdashboard/fs_outside_parity_test.go`, `delivered_system_test.go`, `delivered_stamp_test.go`): `refusedPath` follows `301` or `307` once while preserving same-anchor relative `Location` and final `404` refusal checks; `outsideParityAttr` extracts `body[data-abs]` verbatim and compares native/`filepath.ToSlash` paths; `/fixture/notes.txt` replaced with `filepath.Join(t.TempDir(), "notes.txt")`.
  - `8b9566e62b` (`internal/wsdashboard/daemon_test.go`, `minor_floor_test.go`): `inProcessSpawner` tracks in-flight async spawns (`wg` + `closed` under `s.mu`), unblocks registered predecessor daemons via `registerTestDaemon`/`closeRegisteredTestDaemons` before `s.wg.Wait()`, releases `s.mu` before waiting/closing, and waits for successor `Done` cleanly without stalling long-`lockWait` callers (`ensure_electron_test.go`); `minor_floor_test.go` retires its duplicate `closeSpawned` closure.
  - `81958e6f97` (`internal/mcp/fs_read_confinement_unit_test.go`, `prepare_grace_test.go`, `fs_read_confinement_walk_test.go`): invalidates the RAM config snapshot via `wsconfig.InvalidatePath(path)` after external malformed-config write; asserts canonical root and original launch `cwd` separately in `TestPrepareClone/claim_preserves_confirmation`; returns cleanly from `fsReadHandlePath` callbacks before skipping/failing so opened handles unwind and close (with Windows moved-handle injection preserving `outside_reach` diagnostics and payload parity).
  - `16215a8b9d` (`cmd/ws-mcp/lock_remote_post_fetch_test.go`, `lock_remote_shared_cache_test.go`): matches `strconv.Quote(path)` for `%q`-formatted diagnostic paths while preserving all quarantine/refusal reason assertions; switches `ancestor_swap` uniformly cross-OS to mutate captured `remotePostFetchWorkspace.ancestry` instead of renaming live lock-file ancestors.
- **Verification:**
  - `gofmt -l` across all 10 changed `*_test.go` files: clean (empty output).
  - `go vet` for `./internal/wsdashboard`, `./internal/mcp`, `./cmd/ws-mcp` across `GOOS=darwin`, `GOOS=linux`, and `GOOS=windows` (`GOARCH=amd64`): PASS (0 warnings).
  - `GOOS=windows GOARCH=amd64 go test -c` on `./internal/wsdashboard`, `./internal/mcp`, `./cmd/ws-mcp`: PASS (temporary `.test.exe` binaries removed).
  - `go test -count=1 ./internal/wstestutil -run '^Test(WindowsTestStaticGuards|TestwaitRatchet)$'` (local and `CI=1`): PASS (0 new ratchet baselines).
  - Home Mac (`darwin/arm64`) targeted `go test -count=1`: `./internal/wsdashboard` (13.88s), `./internal/mcp` (18.01s), `./cmd/ws-mcp` (8.02s) PASS; `-race`: `./internal/wsdashboard` (46.95s), `./cmd/ws-mcp` (19.86s) PASS.
  - Remote Linux (`wsl-build`, Go 1.23.12, `linux/amd64`) targeted `go test -count=1`: `./internal/wsdashboard` (8.98s, exercising Go 1.23 `ServeMux` `301` redirect), `./internal/mcp` (4.67s), `./cmd/ws-mcp` (4.92s with `umask 0022`), `./internal/wstestutil` (5.49s) PASS; `-race`: `./internal/wsdashboard` (21.19s), `./internal/mcp` (14.70s) PASS.
  - Lead-approved full 4-lens `:large` review (`correctness`, `fit`, `test`, `performance`) over `b1c96a31ff6f..16215a8b9d62`: all 4 lenses `clean` (0 Critical, 0 Important; 1 Minor noted in Fit: `prepare_grace_test.go:98` calling `canonicalSetupRoot` directly instead of `keys.LeadRoot(s.root)`).
- **Decisions:**
  - Handled `inProcessSpawner` predecessor unblocking and teardown ordering strictly inside `daemon_test.go` via `registerTestDaemon`/`closeRegisteredTestDaemons` (bounded by `t.Cleanup`) so `ensure_electron_test.go` stays untouched and early failures do not stall waiting out `lockWait`.
  - Kept `TestPostFetchCleanupPreservesUnsafeOrBusyWorkspace/ancestor_swap` uniformly cross-OS via captured `remotePostFetchWorkspace.ancestry` mutation per `(11097)` without OS branching.
  - Post-implementation native Windows execution (`Office PC` / `release/0.57.3` GHA CI Run 2) remains the declared external gate before release.
