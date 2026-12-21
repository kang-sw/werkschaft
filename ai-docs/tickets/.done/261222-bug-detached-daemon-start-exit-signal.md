---
title: "detached daemon-start 조기 종료 감지 및 270초 대기 해소"
related:
  261221-bug-cutover-one-step-reconcile-io-and-floor-safety: landed cutover classification and wait-lifetime contract retained by this follow-on bug fix
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 8f8621c7804268e7
completed: 2026-12-22
---

# Detect Early Exit on Detached `daemon-start` to Avoid 270s Wait Before Cutover Refusal

## Background

Live Windows timings and the acceptance observation below are caller-reported; raw live evidence is unavailable in this sparse worktree. Source facts were checked with read-only `git show HEAD:<path>`; tooling source is unchanged from baseline `d64e71c2d977`.

During ThinkPad Windows 11 native acceptance for `261221-bug-cutover-one-step-reconcile-io-and-floor-safety` (on `2198e7c08ac5`), a dogfood blind spot was discovered on the detached `daemon-start` fallback path (Windows starter inside a Job Object such as SSH/IDE/scheduler with `WS_MCP_DAEMON_JOB_LIFETIME=0`, or non-Desktop CLI `daemon-start` without `WS_MCP_DAEMON_START_SERVE=1`):

When no `0.55` daemon is running while `daemon-minor-floor=0.55` and stale `0.55` session records exist, the detached `ws-mcp.exe dashboard` child fails `preflightHolderCutover` and exits in ~134–157 ms. However, `Ensure` waits the full phased detached budget (Desktop explicitly supplies `--start-wait 90s`: `agents-plugin-tool/desktop/electron/daemon-launch.cjs#L102-L106`; `CutoverPhaseWait 180s + StartWait 90s = 270s`, plus up to `15s` in `NativeLifecycle.settle()` at `agents-plugin-tool/desktop/electron/daemon-lifecycle.cjs#L14-L15` and `#L123-L129`; nominal sum 285s, caller-reported elapsed ≈289s including overhead; the zero-value `StartWait` default is 195s at `agents-plugin-tool/internal/wsdashboard/ensure.go#L38-L41`) before classifying the refusal via bounded census and showing the 1-step confirmation modal.

In contrast, normal Windows Explorer/Start-Menu Desktop launches (`IsProcessInJob == false`) and macOS Desktop launches use the in-process serve path (`WS_MCP_DAEMON_START_SERVE=1`), where `daemonStartServe.recordFailure` (`agents-plugin-tool/cmd/ws-mcp/daemon_start_serve.go:140-153`) cancels `serveCtx` and `waitForSuccessorObserved` returns immediately.

Root cause verified on `develop@d64e71c2d977`:

1. `SpawnDetachedContext` (`agents-plugin-tool/internal/wsdashboard/spawn.go:54-68`) discards the child's exit via `go func() { _ = cmd.Wait() }()` (`:66`) and exposes no exit signal.
2. `EnsureOptions` (`agents-plugin-tool/internal/wsdashboard/ensure.go:67-136`) has `SuccessorFailure func() error` (`:121`, used by in-process serve) but no detached child-exit channel hook.
3. `waitForSuccessorObserved` (`agents-plugin-tool/internal/wsdashboard/ensure.go:552-613`) only polls endpoint token + `/health` until `ctx.Done()` or timer expiry (`:595-611`), burning the full detached cutover budget (`:519-530`) whenever a detached cold child exits early (whether exit code `!= 0` or exit code `0`).

## Decisions

- **Auto-confirmed autonomous bug fix (blind spot / deviation from agreed fail-fast preflight behavior; `pref.drain-first-and-dogfood-batch-triage` & `pref.ticket-settlement-autonomy`):**
  - **Add exit-aware sibling spawner in `agents-plugin-tool/internal/wsdashboard/spawn.go`:**
    - Add a sibling function (e.g., `SpawnDetachedContextWithExit(ctx context.Context, exe string, args []string, dir string, strict bool) (<-chan error, error)`) while keeping `SpawnDetachedContext` (`spawn.go:54`) intact for existing wrappers and callers.
    - When `!strict && launchdSpawn(...) == nil` (`spawn.go:55`), return `(nil, nil)` (launchd provides no `Cmd` handle; caller falls back to existing polling).
    - When `startLaunchDetached` returns a live `cmd`, spawn a single reaper goroutine calling `cmd.Wait()` **exactly once** and sending the resulting `error` (which may be `nil` on exit code 0) onto a **cap-1 buffered channel** (`make(chan error, 1)`) without closing it:
      - Cap-1 buffered prevents goroutine leaks when `Ensure` succeeds and returns while the daemon runs indefinitely, and prevents losing a fast exit occurring between `Spawn` returning (`ensure.go:336`) and `waitForSuccessorObserved` entering its `select` (`ensure.go:595`).
      - Never close the channel (or consume once and nil local variable in `select`) so the `select` arm cannot spin.
      - Never tie reaper lifetime or child killing to the wait `ctx`.
    - Update `TestSelfSpawnGuard` (`agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go:1398-1399, 1458`) to whitelist the new sibling spawner with the exact same `--lock-wait` / `dashboardStarters`-only structural constraint.
    - **Rejected:** Mutating `SpawnDetachedContext`'s signature in place (unnecessarily churns wrappers and guard fixtures) or parsing `dashboard.stderr.log` from the starter (fragile across log rotation/Windows locking; existing bounded census in `ensureWaitUnavailable` already owns cutover classification).
  - **Add nil-safe `SuccessorDone func() <-chan error` to `EnsureOptions` (`agents-plugin-tool/internal/wsdashboard/ensure.go:122`):**
    - Wire it in `dashboardStarters` (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:1124-1131`) via a concurrency-safe latest-done holder updated on each cold `Spawn` call, and expose it to `EnsureOptions` at `cmd/ws-mcp/proxy.go` (`:339`, `:612` detached `daemon-start` and LAN-change call sites).
    - Keep `SuccessorDone == nil` for in-process serve (`WS_MCP_DAEMON_START_SERVE=1`, which already cancels `serveCtx` and latches `SuccessorFailure`), `PrepareDetachedSuccessor` (which already uses readiness-pipe EOF detection at `spawn.go:100-115`), launchd-only starts, and tests that do not supply a channel.
  - **Fast-terminate `waitForSuccessorObserved` on early detached child exit (`agents-plugin-tool/internal/wsdashboard/ensure.go:552-613`):**
    - Read `doneCh := opts.SuccessorDone()` (nil when hook is nil or launchd returned nil; nil channel blocks forever in `select`).
    - In the `select` loop (`:595-611`), add `case exitErr := <-doneCh:`:
      - Perform one final immediate endpoint+health readiness check (in case the child raced with readiness or handed off to a live peer right before exiting).
      - If still not ready, record the child-exit observation (whether `exitErr != nil` or `exitErr == nil` — exit code 0 before endpoint/health readiness is still failure-to-start, never success) and return immediately from `waitForSuccessorObserved` instead of waiting out the remaining `CutoverPhaseWait` / `StartWait` budget.
    - Do **not** fabricate cutover error typing from the exit code alone: let `ensureWaitUnavailable` (`ensure.go:348-381`) run its existing `SuccessorFailure` / bounded census classification (`holder_cutover_start.go:236-260`) so cutover refusal returns promptly (seconds instead of ~289s).
    - Preserve the immediate return through `ensureWaitUnavailable` on every failed successor wait, including unclassified non-cutover early exits; `maxSpawns = 2` is not an early-exit retry policy, and no second spawn or full wait is introduced.
- **(6460) Auto-confirmed [announced]: Preserve immediate return after every failed successor wait.** Source: `agents-plugin-tool/internal/wsdashboard/ensure.go#L339-L340` returns `ensureWaitUnavailable` directly; the constraining cutover ticket retains detached bounded-census classification. This resolves the draft's inaccurate retry wording without changing startup policy.
  - **Rejected:** Retrying non-cutover early exits under `maxSpawns = 2`; that would add behavior absent from the existing failure path.
- **(6461) Auto-confirmed [technical]: Record the landed cutover ticket as `related:`.** A soft relation preserves discoverable contract context; no outstanding landing prerequisite exists because that completed work is already in this ticket branch's baseline.
  - **Rejected:** Adding a new `blocked-by:` landing dependency for context already present at baseline.
- **Compatibility tier: `T0` transparent:**
  - Pure internal starter/wait optimization. Zero changes to `daemon-start` JSON output format, CLI flags, HTTP endpoints, MCP tools, or on-disk files.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md` (unified 1m/3m wait criteria, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
- **Platform & security guard preservation:**
  - Preserve Windows detached modes (`detachCold`, `detachReplace`, `detachStrict`, `WS_DAEMON_BREAKAWAY_DENIED=5` at `spawn_windows.go:36-90`, `spawn_launch_windows.go:18-95`), `PrepareDetachedSuccessor` (`spawn.go:73-115`), macOS `launchdSpawn` (`spawn_launchd_darwin.go:25-60`), and `TestSelfSpawnGuard` (`cmd/ws-mcp/self_spawn_guard_test.go:1398-1458`).
  - Preserve `daemon-start` baseline stderr-only fatal handling for non-cutover errors and JSON-before-stderr handling for classified cutover refusal (`agents-plugin-tool/cmd/ws-mcp/proxy.go#L680-L700`) and in-process serve `SuccessorFailure` precedence (`proxy.go:648-652`).
- **No goroutine leak / no double `cmd.Wait()`:** Every spawned `Cmd` must call `cmd.Wait()` once; when `Ensure` succeeds and returns while the daemon stays alive, the reaper goroutine must neither block `Ensure` nor leak on send once the daemon later exits.
- **Unified wait criteria:** New/modified tests must use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / causal barriers (no raw `time.Sleep`, `time.After`, or per-test timeout literals).

## Prior Art

- Buffered cap-1 goroutine readiness pattern in the same file: `PrepareDetachedSuccessor` (`agents-plugin-tool/internal/wsdashboard/spawn.go:73-115`).
- In-process serve fast failure cancellation: `daemonStartServe.recordFailure` (`agents-plugin-tool/cmd/ws-mcp/daemon_start_serve.go:140-153`) and `EnsureOptions.SuccessorFailure` (`ensure.go:121, 350-352`).
- Existing cutover refusal & phased-budget tests: `agents-plugin-tool/internal/wsdashboard/ensure_cutover_test.go:22-255`.
- Self-spawn static AST guard: `agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go:1398-1458`.

## Prior Decisions

- 261221-bug-cutover-one-step-reconcile-io-and-floor-safety (2026-12-22, commit): "Decisions (6443)=a, (6446)=a, (6447)=a, (6448)=b, (6449)=a, (6450)=ok, (6451)=b; T3 within existing 0.56.0 Row 63 minor boundary." — bearing: constrains
- 882ae647c8da (2026-12-21, commit): "Governing assignment: ticket 261221 Phase 1 workstream C (Go wait lifetime + live predecessor) on impl/develop/lemon-romp-giddy, building on 95676a9d4f progress stages.forum" — bearing: constrains
- 261221-feat-056-cutover-modal-and-holder-stop (2026-12-21, commit): "Implements Owner-approved (6299)=a, (6309)=a, and (6323)=a required deliverable 2/2 for v0.56.0-canary.2." — bearing: constrains
- e3643c5b7e (2026-12-21, commit): "Governing constraints: offline isolated leaf on impl/develop/cane-karma-pull; defaults and the strong proof gate unchanged" — bearing: constrains
- c79ec3c13934 (2026-12-15, commit): "Tracking the detached daemon generation before shutdown matches TestDaemonServeProgressSubprocess/detached_fallback" — bearing: constrains
- 261217-feat-adapter-shard-routing-core-holder-cutover (2026-12-18, commit): "1479f1a502 makes in-process daemon-start failures emit {\"outcome\":\"unavailable\",\"error\":...}" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names internal/wsdashboard/spawn.go and ensure.go plus cmd/ws-mcp/dashboard.go, proxy.go and self_spawn_guard_test.go beneath agents-plugin-tool/. |
| scope.surface | cross-module | internal/wsdashboard exports spawner/options consumed by cmd/ws-mcp dashboardStarters and daemon-start. |
| scope.new_public_symbol | yes | Phase 1 adds exported SpawnDetachedContextWithExit in the internal wsdashboard package. |
| scope.new_type_contract | yes | EnsureOptions gains SuccessorDone func() <-chan error; sibling spawner returns an exit channel and launch error. |
| scope.test_surface | existing | Phase 1 names existing internal/wsdashboard/ensure_cutover_test.go and cmd/ws-mcp/self_spawn_guard_test.go; placement of additional tests is unspecified. |
| complexity.reuse_points | confirmed | spawn.go#L54-L68 provides launchd/startLaunchDetached flow; ensure.go#L348-L381 owns unavailable classification; ensure_cutover_test.go#L161-L255 injects observations. |
| complexity.side_effect_risk | moderate | Changes detached process reaping and startup observation; preserve exactly one Wait and admitted daemon lifetime. |
| risk.correctness | high | Exit/readiness races, nil channels, zero exit status and in-process failure precedence affect startup outcomes. |
| risk.fit | moderate | Hook must span two production proxy.go starter sites while preserving prepared and in-process paths and immediate-return semantics. |
| risk.test | high | Windows identity/breakaway, launchd fallback, buffered exit races and static self-spawn guards require coverage. |
| risk.security_or_contract | moderate | T0 target preserves stdout/stderr refusal handshake, process lifetime and cutover classification without new wire/store fields. |

## Phases

### Phase 1: Wire detached child exit channel through `Spawn`, `EnsureOptions`, and `waitForSuccessorObserved` with regression tests

1. **Exit-aware detached spawner (`agents-plugin-tool/internal/wsdashboard/spawn.go`):**
   - Add `SpawnDetachedContextWithExit(ctx context.Context, exe string, args []string, dir string, strict bool) (<-chan error, error)` reusing the exact launchd + `startLaunchDetached` flow of `SpawnDetachedContext`.
   - On launchd non-strict launch, return `(nil, nil)`.
   - On `startLaunchDetached` launch, allocate `done := make(chan error, 1)` and run `go func() { done <- cmd.Wait() }()`, returning `(done, nil)`.
   - Keep `SpawnDetachedContext` delegating cleanly so `cmd.Wait()` is always called once and existing callers stay unchanged.
2. **`EnsureOptions` & `waitForSuccessorObserved` (`agents-plugin-tool/internal/wsdashboard/ensure.go`):**
   - Add `SuccessorDone func() <-chan error` next to `SuccessorFailure` (`ensure.go:121-125`).
   - In `waitForSuccessorObserved` (`:552-613`), obtain `doneCh` (if `opts.SuccessorDone != nil`) and add a `select` arm on `doneCh` alongside `ctx.Done()` and `timer.C`.
   - On `<-doneCh`, run one final readiness check; if still not ready, log the detached exit observation and return `false` immediately so `ensureWaitUnavailable` (`:348-381`) classifies via existing `SuccessorFailure` / bounded census without waiting out the 270s detached budget. Handle both `exitErr != nil` and `exitErr == nil` (code 0 early exit) identically as not-ready failure.
   - Ensure the current cold spawn supplies its own `SuccessorDone` channel; any failed successor wait returns through `ensureWaitUnavailable` immediately, whether its result is a classified cutover refusal or an unclassified unavailable outcome. Preserve `maxSpawns = 2` for the existing loop behavior; do not add early-exit retries.
3. **Wire `dashboardStarters`, `proxy.go`, and `TestSelfSpawnGuard` (`agents-plugin-tool/cmd/ws-mcp/dashboard.go`, `proxy.go`, `self_spawn_guard_test.go`):**
   - In `dashboardStarters` (`dashboard.go:1124-1139`), store the latest detached `<-chan error` in a mutex/atomic holder returned alongside `(spawn, prepare, done)` (or helper accessor) and pass `SuccessorDone` in `EnsureOptions` at detached `daemon-start` and LAN-change sites in `proxy.go` (`:339`, `:612`) while keeping `SuccessorDone: nil` when in-process serve (`WS_MCP_DAEMON_START_SERVE=1`) handles startup.
   - Update `TestSelfSpawnGuard` (`self_spawn_guard_test.go:1398-1399, 1458`) to allow `SpawnDetachedContextWithExit` under the exact same restrictions as `SpawnDetachedContext`.
4. **Tests & verification (from `agents-plugin-tool/`):**
   - Add unit tests alongside `agents-plugin-tool/internal/wsdashboard/ensure_cutover_test.go` covering:
     - Pre-poll buffered exit (`doneCh` already ready before `waitForSuccessorObserved` enters `select`) -> immediate termination + cutover census classification (no 270s wait);
     - Mid-wait early exit with `err != nil` and with `err == nil` (exit code 0) -> immediate termination as failure-to-start, never false success;
     - Early exit racing with an already-healthy endpoint -> final check observes readiness and succeeds;
     - Healthy daemon where `doneCh` never fires -> `Ensure` succeeds immediately without blocking or leaking when `doneCh` is later sent to;
     - `nil` `SuccessorDone` (or returning `nil` channel, as on launchd) -> existing polling/budget behavior preserved.
   - Run:
     - `go test -race -count=1 ./internal/wsdashboard/ -run 'TestEnsureCutover|TestWaitForSuccessor|TestDetached|TestEnsure'`
     - `go test -count=1 ./cmd/ws-mcp/ -run 'TestSelfSpawnGuard|TestDaemonStartServe'`
     - `go test -count=1 ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
     - `GOOS=windows GOARCH=amd64 go test -c ./internal/wsdashboard ./cmd/ws-mcp`

### Result (a61554ad3a1e) - 2026-12-22

Phase 1 landed: detached cold-spawn child exit now terminates the successor wait immediately instead of burning the phased detached budget (~270s).

- SpawnDetachedContextWithExit (spawn.go): sibling of SpawnDetachedContext (which delegates unchanged); one reaper goroutine calls cmd.Wait() exactly once and sends on a cap-1 never-closed channel; launchd non-strict returns (nil, nil).
- EnsureOptions.SuccessorDone: sampled once per wait and never consulted by prepared waits. On receipt the wait runs one final readiness check, then returns unmet immediately for both nonzero and code-0 exits; ensureWaitUnavailable keeps SuccessorFailure/bounded-census classification and maxSpawns semantics (no early-exit retry).
- dashboardStarters returns (spawn, prepare, successorDone) with a mutex-held latest-channel holder replaced per spawn; wired at proxy.go LAN-change and daemon-start sites; the in-process serve branch explicitly clears SuccessorDone = nil. startDashboard (test-retained, no production callers) unchanged.
- TestSelfSpawnGuard: sibling whitelisted under the same dashboardStarters/--lock-wait constraint, plus a rejected direct-call fixture; dashboard_detach_test.go updated for the 3-return arity.

Verification (all via ws/exec.locked omitting profile/lane, plus narrow exec.shell reruns): go test -race -count=1 ./internal/wsdashboard/ -run 'TestEnsureCutover|TestWaitForSuccessor|TestDetached|TestEnsure' pass (incl. new TestWaitForSuccessorDone*, TestEnsureDetachedExitClassifiesViaCensus, real helper-process TestSpawnDetachedContextWithExitBuffersLateExit); go test -count=1 ./cmd/ws-mcp/ -run 'TestSelfSpawnGuard|TestDaemonStartServe' pass; TestDashboardReplacementLifetimeWiring|TestStartDashboard pass; go test -count=1 ./internal/wstestutil/... pass (testwait ratchet + OS guards); GOOS=windows GOARCH=amd64 go test -c for both packages pass. No warnings emitted.

Review: full partitioned scope over d6709d29fa35..a61554ad3a1e — correctness/fit/performance clean in Round 1; test lens Round 1 Minor (synthetic channel) repaired with the real-spawner helper test, Round 2 found and the repair closed a Windows identity-handshake Important in that fixture; Round 2 closure re-review clean with receipt recorded for the exact final range. No escalation signals (all lenses ran native :large).

Decisions: prepared waits ignore SuccessorDone (readiness-pipe admission owns failure detection; also prevents a stale buffered exit from an earlier cold spawn failing a prepared successor); strict spawn in the helper test only on darwin (launchd would return no channel), cold mode elsewhere.
