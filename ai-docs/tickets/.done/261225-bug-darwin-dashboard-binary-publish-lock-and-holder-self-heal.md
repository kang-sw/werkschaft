---
title: "macOS 대시보드 바이너리 퍼블리셔 락 분리 및 호더 자가 복구"
related:
  261224-bug-macos-launchd-qos-cutover-ancestry: same-darwin-daemon-launch-surface
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 590c67f3f2a7330c
completed: 2026-12-25
---

# Fix macOS Dashboard Binary Overwrite Race via Publisher Lock Split and Holder Self-Heal

## Background

During the Home Mac `0.56.2-dev -> 0.57.0-dev` cutover (2026-12-25, dogfood `#400` / `#401`), every Claude-backed hosted session, every `ws/exec.shell` / `ws/exec.run` / `ws/exec.locked` call, and every dashboard user command card failed permanently with:

```text
start a session holder: holder binary replaced: expected core-v1-<new>, observed core-v1-<old>
```

Root-cause investigation proved this is a macOS-only (`darwin`) production bug already present in shipped `v0.56.2` (`main` has zero diff vs `develop` in the affected files):

1. On darwin, `LaunchCandidate` (`agents-plugin-tool/internal/wsdashboard/launch_candidate_other.go`, `//go:build !windows`) aliases `LaunchExecutable` (`agents-plugin-tool/internal/wsdashboard/spawn_stable_darwin.go`). Calling `LaunchCandidate` unconditionally copies and renames onto the mutable canonical path `<dashboardDir>/bin/ws-mcp-dashboard` **before** `Ensure` arbitration or any publisher lock check.
2. Electron Desktop (`agents-plugin-tool/desktop/electron/daemon-launch.cjs` setting `WS_MCP_DAEMON_START_SERVE=1`) and `ws-mcp-launcher.py` both trigger `cmd/ws-mcp/proxy.go`'s `serveRequested && GOOS == "darwin"` branch, which invokes `LaunchCandidate`. Whenever an older bundled app (e.g., `0.56.0-dev` `Werkschaft.app`) or plugin runs `daemon-start` during a restart or transient `/health` gap, it overwrites `<dashboardDir>/bin/ws-mcp-dashboard` with older bytes before losing `Ensure` arbitration — directly violating `cmd/ws-mcp/daemon_start_serve.go`'s documented invariant that candidate selection must be read-only prior to `Ensure` arbitration.
3. `cmd/ws-mcp/dashboard.go` binds `holderExecutable.Path` to the daemon's own `os.Executable()` path (`dashboard.go#L147`, `wsholdergo.ExecutableIdentity{Path: exe, Hash: contentHash}`), which on darwin is the mutable canonical `bin/ws-mcp-dashboard` whenever the daemon was launched from the stable path (`daemon_start_serve.go` `daemonServeImageAllowed`), while `cmd/ws-mcp/dashboard_holder_launch_other.go` (`//go:build !windows`) passes `o.PrepareLaunch` through unchanged (unset in production, so `dashboard.go#L1138-1142` leaves `PrepareLaunch` nil) and `dashboardShardLaunch` returns `nil`. Consequently, the live `0.57.0-dev` daemon never detects or repairs the overwritten canonical binary before spawning holders, leaving the daemon permanently unable to start new holders until manual external recovery.
4. Windows is already protected (`AcquirePublisher`, twin-only `LaunchCandidate`, locked canonical publish + identity verification on detached launch, and `PrepareHolderLaunch` self-restore), and Linux is unaffected (`spawn_stable_other.go` keeps `LaunchExecutable` as a no-op and spawns immutable hashed copies).

## Decisions

- **(7521)=a (Owner confirmed 2026-12-25, exact quote `7521=a`):** Deliver this fix on `develop` for `0.57.0` only; do **not** backport a `0.56.3` macOS hotfix. Once `0.57.0` carries twin-only `LaunchCandidate` and `PrepareHolderLaunch` self-restore, `0.56.2 -> 0.57.0` upgrades self-heal automatically without leaving users in a permanent trap.
- **(7750) [auto-confirmed technical] Compatibility tier — T0 (transparent):** Pure internal darwin launch/locking protection. No `/mcp` hello, wire protocol, shared store schema, tracker event, config manifest, `last-running-executable.json`, or `launcher-start.lock` semantic change. Adding the persistent empty `bin/ws-mcp-dashboard.publish.lock` file is additive and ignored by older `0.56.x` binaries (consistent with prior darwin launch commits `43e17141` and `2a926638`, both T0). Add a concise T0 scenario entry in `ai-docs/manuals/release-compatibility.md` as Row 85 (highest existing row is 84 as of 2026-12-25; take the next free number if Row 85 is claimed first) documenting `0.56.2 <-> 0.57.0` macOS binary overwrite and `0.57.0` self-heal behavior.
- **(7751) [auto-confirmed announced] Preserve canonical single-link `bin/ws-mcp-dashboard` path for macOS TCC:** Both the winning daemon and all holders on darwin MUST continue executing from the canonical stable single-link (`Nlink == 1`, `0755`) `<bin>/ws-mcp-dashboard` path (`spawn_stable_darwin.go` TCC invariant, commits `43e17141` and `2a926638`).
- **(7752) [auto-confirmed technical] Go-only `gofrs/flock` publisher lock on darwin (`bin/ws-mcp-dashboard.publish.lock`):** Implement darwin `AcquirePublisher(ctx, binDir) (func(), error)` using `gofrs/flock` on the persistent empty `bin/ws-mcp-dashboard.publish.lock` file (`O_CLOEXEC`-safe via Go file open; never unlinked; closed on release or process exit; polls via `TryLockContext(ctx, 10ms)` until `ctx` cancellation). Do not add Node-side locking in `desktop/electron/` on darwin because neither Electron (`desktop/electron/`) nor `ws-mcp-launcher.py` writes `bin/ws-mcp-dashboard` directly on darwin — Go `internal/wsdashboard` is the sole writer. Leave Linux (`//go:build !darwin && !windows`) completely untouched.
- **(7753) [auto-confirmed technical] Split darwin `LaunchCandidate` (twin-only) from winning canonical publish:**
  - Restrict `launch_candidate_other.go` to `//go:build !windows && !darwin`.
  - Implement darwin `LaunchCandidate(exe, dir)` mirroring Windows (`spawn_stable_windows.go`): stage/reuse only the immutable content-addressed twin `bin/ws-mcp-dashboard-<sum16>` (verified via `copyExecutableVerified`), never writing `bin/ws-mcp-dashboard` and taking no publisher lock.
  - Keep `LaunchExecutable(exe, dir)` as the locked canonical publisher (`AcquirePublisher` -> stage twin if needed -> atomic temp + `os.Rename` with `Nlink == 1` and `0755` -> verified SHA-256).
  - Move winning canonical publication on darwin into the post-arbitration spawn path (mirroring `spawn_launch_windows.go` for detached spawns: `AcquirePublisher` -> publish canonical `bin/ws-mcp-dashboard` -> spawn canonical path with `WS_DASHBOARD_EXPECTED_HASH=<sum>` -> `wsexecidentity.Await` with retry on `errLaunchIdentity` bounded by the `DefaultStartWait` context -> release publisher lock), ensuring the running daemon executes from canonical `bin/ws-mcp-dashboard` without violating lock order. Both production daemon spawn paths reach `startLaunchDetached`: `SpawnDetachedContextWithExit` (`internal/wsdashboard/spawn.go#L78`) and `PrepareDetachedSuccessor` (`spawn.go#L108`, bound as `cmd/ws-mcp/dashboard.go#L1174` `prepareDashboardSuccessor`); see `(7756)` for placement.
- **(7754) [auto-confirmed technical] Wire darwin `PrepareHolderLaunch` covering Core, PTY, and Shard spawns:**
  - Restrict `dashboard_holder_launch_other.go` to `//go:build !windows && !darwin`, and add darwin wiring (`cmd/ws-mcp/dashboard_holder_launch_darwin.go` + `internal/wsdashboard/holder_launch_darwin.go` or shared helper) calling `wsdashboard.PrepareHolderLaunch(ctx, dir, o.Executable.Path, o.Executable.Hash, logw)`.
  - Reuse untagged `holderLaunchDecision(current, own, starterFree)` with the exact Windows lock-ordering invariant: starter `launcher-start.lock` -> publisher `ws-mcp-dashboard.publish.lock`; non-blocking `TryLock` probe while holding publisher lock; on `defer`, drop publisher lock first, wait on `launcher-start.lock` via `TryLockContext(ctx, 10ms)`, unlock, and loop.
  - On `restore`, verify the retained immutable twin `bin/ws-mcp-dashboard-<sum16>` matches `ownHash` (or `copyExecutableVerified(ownPath, twin, ownHash)` failing closed if missing/corrupt), atomically republish `bin/ws-mcp-dashboard` (`Nlink == 1`, `0755`), and hold the publisher lock until `internal/wsholdergo/bootstrap.go` finishes `wsexecidentity.Await(ctx, readyRead, hash)` with `WS_HOLDER_GO_IDENTITY_LINE=1`.
  - Keep `dashboardShardLaunch` returning `nil` on darwin so `internal/wsholdergo/ensure.go` automatically shares `PrepareLaunch` across Core, PTY, and AGY/Codex Shard spawns (POSIX `os.Rename` keeps executing inodes intact, so Windows-style `AcquirePublisherReader` handle pinning is unnecessary).
- **(7755) [auto-confirmed technical] Bounded self-heal retry in holder bootstrap for unfixed `0.56.x` unlocked rename race:**
  - Because an unfixed `0.56.2` binary ignores `bin/ws-mcp-dashboard.publish.lock` and performs an unlocked `os.Rename`, it can still overwrite `bin/ws-mcp-dashboard` in the microsecond window between `PrepareHolderLaunch` restoring canonical and `execve` opening it.
  - In `internal/wsholdergo/bootstrap.go` (only when `o.PrepareLaunch != nil`), if the launched child fails `wsexecidentity.Await` (`bootstrap.go#L128-136`, which runs before the Record JSON is read; `0.56.x` children honor `WS_HOLDER_GO_IDENTITY_LINE` via `VerifyBootstrapIdentity` before command parsing, present since `9b674ac36b` / `v0.55.7`) or the fresh launch yields `ErrBinaryReplaced` (raised in `internal/wsholdergo/ensure.go#L271-276` after `launchCore` returns a Ready record whose `BinaryHash` differs, not inside `bootstrap.go`), kill/reap the mismatched child, release the publisher lock, and retry up to 3 total attempts within `ctx` so the next `PrepareHolderLaunch` restores `bin/ws-mcp-dashboard` and succeeds cleanly. Preserve fail-closed behavior (no retry) when `o.PrepareLaunch == nil`.

- **(7756) [auto-confirmed technical] Darwin canonical publish lives in a new darwin `startLaunchDetached`, not in `launchdSpawn`:** Restrict `internal/wsdashboard/spawn_launch_other.go` (currently `//go:build !windows`) to `//go:build !windows && !darwin` and add `spawn_launch_darwin.go` mirroring `spawn_launch_windows.go` (`prepareLaunchCandidate` -> per-attempt `AcquirePublisher` + canonical publish + `WS_DASHBOARD_EXPECTED_HASH` + `wsexecidentity.Await` + `errLaunchIdentity` retry) while keeping darwin's direct-`setsid` detached spawn (`startDetachedWithPipes`) for kernel starter ancestry. This single variant covers both `SpawnDetachedContextWithExit` (`spawn.go#L78`) and `PrepareDetachedSuccessor` (`spawn.go#L108`, `prepareDashboardSuccessor`). Over adding publish to `launchdSpawn` - `launchdSpawn` is gated off for `dashboard` args (`spawn.go#L69-71`, commit `d365a113c3`) and never receives a daemon candidate, so it stays untouched.
- **(7757) [auto-confirmed technical] Retry classification for the `(7755)` bounded self-heal:** Treat any `wsexecidentity.Await` error as retryable while `ctx.Err() == nil` (missing line/EOF from a child that died or failed `VerifyBootstrapIdentity`, `unexpected executable identity line`, or `executable identity line too long` at `internal/wsexecidentity/identity.go#L78-93` all mean the exec'd image did not prove the expected hash), plus `*ErrBinaryReplaced` for the fresh launch; context cancellation/deadline, `PrepareLaunch` errors (including fail-closed twin verification), and process-start errors fail closed without retry. Over adding typed sentinel errors to `wsexecidentity` - `wsexecidentity` exposes only `fmt.Errorf` strings, and the Windows precedent already retries every `errLaunchIdentity` wrap of an `Await` failure while `ctx.Err() == nil` (`internal/wsdashboard/spawn_launch_windows.go#L27`, `#L81-84`).

### Rejected Alternatives

- **Spawning darwin daemons or holders directly from `ws-mcp-dashboard-<sum16>`:** Rejected because changing the executed binary path per build regresses macOS TCC / privacy prompts (`spawn_stable_darwin.go` invariant, commits `43e17141` and `2a926638`).
- **Adding Node-side `UV_FS_O_EXLOCK` publisher locking in `desktop/electron/` on darwin:** Rejected because Node's `0x10000000` fallback in `daemon-publish.cjs` is a Windows libuv flag and Electron never writes `bin/ws-mcp-dashboard` directly on darwin.
- **Backporting to `release/0.56.3`:** Rejected per Owner `(7521)=a`.
- **Altering Linux (`!darwin && !windows`) or `ws-mcp-launcher.py` staging behavior:** Rejected as unnecessary and out of scope.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Implementation manuals:** Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` (unified `wstestutil` wait criteria and OS/CI-parity static guards).
- **TCC & single-link inode invariant:** Every published `<bin>/ws-mcp-dashboard` on darwin MUST remain a regular executable (`0755`) with `Nlink == 1` (never a hardlink or symlink).
- **Deadlock-free lock order:** Strictly enforce `launcher-start.lock` before `ws-mcp-dashboard.publish.lock`; never block on `launcher-start.lock` while holding `ws-mcp-dashboard.publish.lock`.
- **Cross-OS build parity:** Linux (`GOOS=linux`) and Windows (`GOOS=windows`) builds and existing behavior MUST remain clean and unaffected.
- **Steady-state process budget (Row 63):** No extra resident helper processes; publisher lock is purely file-based (`gofrs/flock`, already a direct dependency at `agents-plugin-tool/go.mod` `github.com/gofrs/flock v0.12.1`).
- **Cutover starter ancestry:** The darwin `startLaunchDetached` variant must keep the direct-`setsid` detached spawn so the starter stays in the kernel `PPID` chain (`spawn.go#L65-71`, commit `d365a113c3`); if `261224-bug-macos-launchd-qos-cutover-ancestry` later re-routes dashboard spawns through `launchdSpawn`, that path must publish canonical under the same publisher lock.

## Prior Decisions

- 9b674ac36b (2026-12-13, commit): "Lock order is launcher-start.lock then publisher. Candidate callbacks run only after existing Ensure keepRunning arbitration; losing builds attach without publishing. Holder restore probes the starter" — bearing: supports
- adf3ea3f33 (2026-12-14, commit): "on Windows product launches execute the published canonical image under a never-unlinked publisher lock" — bearing: supports
- 8cb1f7c95a (2026-12-15, commit): "Used windows.CreateFile with FILE_SHARE_READ only ... so cachedShardLaunch holds an immutable image pin across concurrent launches" — bearing: supports
- 11e36b49dd (2026-12-16, commit): "Keep core and hub protocol neutral and register AGY/Codex factories only in cmd." — bearing: supports
- d365a113c3 (2026-12-23, commit): "All dashboard starts can reach the locked census. Direct setsid on Darwin gives kernel parentage without spoofable PID hints or exemptions for unrelated launchd jobs." — bearing: constrains
- 261224-bug-macos-launchd-qos-cutover-ancestry (2026-12-24, Decisions (6926)): "run an empirical macOS XNU QoS probe first ... and settle the structural mechanism before ready/ promotion" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsdashboard spawn_stable_darwin.go, launch_candidate_other.go, spawn_launch_other.go plus new darwin publisher, launch and holder_launch files; internal/wsholdergo/bootstrap.go; cmd/ws-mcp/dashboard_holder_launch_other.go plus new darwin file; ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | wsdashboard launch and publish path consumed by cmd/ws-mcp proxy.go L342 and L691 candidate closures and dashboard.go L1138-1142 holder wiring, plus wsholdergo bootstrap retry; no MCP, wire or store surface |
| scope.new_public_symbol | yes | darwin builds gain exported wsdashboard.AcquirePublisher and wsdashboard.PrepareHolderLaunch, existing today only in spawn_stable_windows.go L23 and holder_launch_windows.go L16 |
| scope.new_type_contract | no | reuses wsholdergo.ExecutableIdentity and the EnsureOptions.PrepareLaunch signature at ensure.go L45 |
| scope.test_surface | new-files | new darwin test files; existing spawn_stable_darwin_test.go, canonical_test.go TestCanonicalHolderRestoreDeferDecision, bootstrap_identity_test.go, ensure_test.go TestEnsureHelloReportsBinaryReplacement |
| complexity.reuse_points | confirmed | holderLaunchDecision in holder_launch_decision.go L6 untagged; copyExecutableVerified spawn.go L245; copyExecutable and 0755 chmod spawn.go L238-290; stageExecutable spawn.go L179; wsexecidentity.Await identity.go L98; gofrs/flock v0.12.1 |
| complexity.side_effect_risk | high | rewires live darwin daemon and holder launch; a regression reproduces the incident where every holder start fails |
| risk.correctness | high | cross-process lock order launcher-start.lock then publish.lock, unlocked 0.56.x rename race, and bounded retry must not leak children or stale discovery records |
| risk.fit | moderate | mirrors the Windows design but the darwin launch variant must coexist with direct setsid starter ancestry from d365a113c3 and the TCC single-link canonical path |
| risk.test | moderate | darwin-only cross-process flock and race-simulation tests must follow unified wait criteria and TestWindowsTestStaticGuards; no existing coverage of the non-windows holder launch file |
| risk.security_or_contract | moderate | macOS TCC canonical path invariant and T0 coexistence with unfixed 0.56.2 writers; T0 claimed in (7750) |

## Phases

### Phase 1: Port publisher lock, twin-only `LaunchCandidate`, and `PrepareHolderLaunch` self-heal to darwin

Implement the complete macOS canonical-binary protection and self-healing path across `internal/wsdashboard`, `internal/wsholdergo`, and `cmd/ws-mcp`, plus the T0 compatibility scenario entry and comprehensive tests:

1. **Darwin publisher lock & twin/canonical split (`agents-plugin-tool/internal/wsdashboard/`):**
   - Implement `AcquirePublisher(ctx, binDir)` on darwin using `gofrs/flock` on `bin/ws-mcp-dashboard.publish.lock` (`O_CLOEXEC`, never unlinked).
   - Restrict `launch_candidate_other.go` to `//go:build !windows && !darwin`.
   - Implement darwin `LaunchCandidate(exe, dir)` to stage/verify only the immutable twin `bin/ws-mcp-dashboard-<sum16>` without touching `bin/ws-mcp-dashboard` or taking the publisher lock.
   - Guard canonical publishing in `LaunchExecutable` and in the winning post-arbitration daemon launch path (new darwin `startLaunchDetached` in `spawn_launch_darwin.go` per `(7756)`, with `WS_DASHBOARD_EXPECTED_HASH` + `wsexecidentity.Await` + `errLaunchIdentity` retry; it serves both `SpawnDetachedContextWithExit` and `PrepareDetachedSuccessor` / `prepareDashboardSuccessor`; restrict `spawn_launch_other.go` to `//go:build !windows && !darwin`; leave `launchdSpawn` untouched) while preserving `Nlink == 1` and `0755`.
2. **Darwin `PrepareHolderLaunch` & wiring (`agents-plugin-tool/internal/wsdashboard/`, `agents-plugin-tool/cmd/ws-mcp/`):**
   - Implement darwin `PrepareHolderLaunch(ctx, dir, ownPath, ownHash, logw)` reusing untagged `holderLaunchDecision`, restoring `bin/ws-mcp-dashboard` from the verified immutable twin (`ws-mcp-dashboard-<sum16>`, falling back to `copyExecutableVerified(ownPath, twin, ownHash)` and failing closed if corrupt/missing), deferring when `launcher-start.lock` is held, and holding the publisher lock across holder exec + `wsexecidentity.Await`.
   - Restrict `dashboard_holder_launch_other.go` to `//go:build !windows && !darwin`, wire `dashboardHolderLaunch` on darwin in `dashboard_holder_launch_darwin.go`, and keep `dashboardShardLaunch` returning `nil` so Core, PTY, and Shard launches all reuse `PrepareLaunch`.
3. **Bounded self-heal retry against unfixed `0.56.x` rename race (`agents-plugin-tool/internal/wsholdergo/`):**
   - In `bootstrap.go` (only when `o.PrepareLaunch != nil`), retry up to 3 total attempts within `ctx` if `wsexecidentity.Await` fails due to a foreign binary hash, or if the fresh launch yields `ErrBinaryReplaced` (raised in `ensure.go#L271-276` after the Ready record), reaping the mismatched child and releasing the publisher lock before re-entering `PrepareLaunch`; retryable vs fail-closed errors follow `(7757)`.
4. **Compatibility doc & tests:**
   - Append a concise T0 scenario row as Row 85 (next free number if claimed first) to `ai-docs/manuals/release-compatibility.md` documenting `0.56.2 <-> 0.57.0` macOS `bin/ws-mcp-dashboard` clobber and `0.57.0` self-heal.
   - Add untagged tests for `holderLaunchDecision` (skip, restore, defer, probe error).
   - Add darwin tests (`_darwin_test.go`) covering:
     - `AcquirePublisher` cross-process/goroutine exclusion, context cancellation, and release on close/process exit.
     - `LaunchCandidate` leaves an existing `bin/ws-mcp-dashboard` untouched while staging twin; winning launch/publish atomically replaces canonical with `Nlink == 1` and `0755`.
     - `PrepareHolderLaunch` skip (hash match), restore (clobbered by foreign binary while starter lock free), defer (waits safely while `launcher-start.lock` held without deadlock), and fail-closed on missing/corrupt twin & ownPath.
     - `wsholdergo` bootstrap self-heal test verifying `PrepareLaunch` + `WS_HOLDER_GO_IDENTITY_LINE=1` recovers from a simulated foreign overwrite and bounded retry recovers from a simulated mid-window rename race without leaving stale discovery records.
   - Verification commands:
     - `go test -race ./internal/wsdashboard ./internal/wsholdergo ./cmd/ws-mcp` (including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
     - `GOOS=linux go build ./...` and `GOOS=windows go build ./...` compile parity checks.

Done when items 1-4 are implemented, the Row 85 entry is present, and every verification command above passes on darwin with the Linux and Windows cross-builds clean.

### Result (e2e82e9881) - 2026-12-25

- Darwin candidates stage a verified twin without publishing. The winner publishes a separate, single-link `0755` canonical executable under a persistent publisher lock, uses direct `setsid` to retain starter ancestry, and waits for executable identity before unlocking. The launch sequence is shared with Windows, which retains its environment and handle setup.
- Core, PTY and Shard launches restore the canonical path from verified bytes. A busy starter causes the holder to drop the publisher lock before waiting. With `PrepareLaunch`, bootstrap makes at most three attempts. Each retry releases the publisher and reaps its own child. A forwarded mismatched record can also trigger the bounded retry, but the existing service and record are preserved. Fresh mismatch cleanup checks death and record identity under nonblocking locks.
- Per (7521), this targets 0.57.0 only. The lead allocated T0 Row 89 in place of Row 85 because other work reserved Rows 85–88. The runbook distinguishes Python starter staging from daemon and holder execution.
- Isolated Darwin race runs covered `internal/wsholdergo` and the affected holder tests again after the cancellation fixture repair. The first `internal/wsdashboard` run reached the 40-minute package timeout after 3,987 passes and seven skips. A second run of every unfinished selector plus the affected launch tests passed, including `TestFirstPaintStyleInServedPageHeads`. Comparing both logs with `go test -race -list` accounted for all 4,329 selected tests, with 4,321 passes and eight fixture or opt-in skips.
- The lead excluded `TestLaunchdSpawnRunsAndCleansUp` and restricted `cmd/ws-mcp` to safe fixtures to avoid live launchctl and process cutover. The command race run passed with `-run '^Test(Darwin.*|ThreeProcess.*|SelfSpawn.*|HolderPTYDashboard.*|HolderPTYDistinctExecutableGenerations|ProductionCoreCutover|CoreRoutingProductionShardFirstEmptyRoot|DashboardReplacementLifetimeWiring|DaemonServeImagePredicate)$'` and no leaked direct children.
- `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `go vet` of the three affected packages on Darwin, Linux and Windows, Linux and Windows amd64 `CGO_ENABLED=0 go build ./...`, and `git diff --check` passed. Zero build or vet warnings. Cross-platform checks were compile-only.
- Full review of `ee4876c262..e2e82e9881` recorded four clean large-tier receipts for correctness, fit, tests and performance. No Critical or Important findings. Minor follow-ups include avoiding stdout writes after the identity pipe closes and considering backoff for persistent daemon identity failures within the existing Windows-compatible startup deadline.
