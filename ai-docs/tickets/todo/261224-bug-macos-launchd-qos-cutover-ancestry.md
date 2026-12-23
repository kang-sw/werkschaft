---
title: "macOS 데몬 기동 Interactive QoS 복원 및 cutover 시작기 계보·홀더 프로세스 그룹 양립 설계"
related:
  261223-bug-v056-cutover-deadend-trap-elimination: "introduced !dashboard launchdSpawn gate (d365a113c3) to preserve starter ancestry, triggering R-PERF-01"
  261130-bug-dev-py-daemon-rerun-detached-stdout-eof-hang: "related detached daemon stdio/FD inheritance when bypassing launchd"
---

# Restore macOS Daemon Interactive QoS While Preserving Cutover Starter Ancestry and Detached Holder Lifecycles

## Background

Immediate review sweep `e26ef2ab..14eada07` (closed as `concern` at
`75958efafa7d0a54b223f553a8ad927a31a23015` per Owner `(6923)=a`, Important
followup `list-smirk-reseal`; findings
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@7d8e784d/review-paths/e4f256a4-01-findings.md`)
upheld Important finding **`R-PERF-01`**: macOS cold starts of the dashboard
daemon lost their established Utility-QoS escape (`PRI 31` / `Interactive`).

### Source-Verified Root Cause

1. **`!dashboard` gate makes `launchdSpawn` unreachable in production:**
   Commit `d365a113c3342ab4a32a69d423dc270c68a5799c` (`261223-bug-v056-cutover-deadend-trap-elimination`)
   added `!dashboard` to `agents-plugin-tool/internal/wsdashboard/spawn.go:69-73`
   (`dashboard := len(args) > 0 && args[0] == "dashboard"`), bypassing
   `launchdSpawn` so direct `setsid` (`spawn_unix.go:16-31`) keeps the starter in
   the kernel `PPID` chain. Because `cmd/ws-mcp/dashboard.go:1188-1200`
   (`dashboardStarters`, the sole production caller enforced by
   `cmd/ws-mcp/self_spawn_guard_test.go:1398-1399,1458`) always passes
   `args[0] == "dashboard"`, `launchdSpawn` is unreachable in production.
2. **No in-process macOS QoS fallback in `wsdashboard`:**
   `agents-plugin-tool/internal/wsdashboard/priority_other.go:5-8` leaves
   `LiftProcessPriority()` as a no-op on `!windows`, explicitly assuming macOS
   relies on `launchd` `<key>ProcessType</key><string>Interactive</string>`
   (`spawn_launchd_darwin.go:92`). Cold starts launched from a Utility-clamped
   parent (such as Claude Bash or a holder process tree) therefore leave the
   daemon and all subsequently spawned holders/agents under background scheduling
   clamping until restarted from an unclamped origin.

### Verified Structural Traps Ruling Out a Naive Revert

1. **`PrepareDetachedSuccessor` pipe contract (`spawn.go:87-140`):**
   `PrepareDetachedSuccessor` already bypasses `launchdSpawn` unconditionally
   because `--desktop-preflight` requires `os.Pipe()` admission/readiness pipes,
   while `launchdSpawn` returns `(nil, nil)` with no exit handle
   (`spawn.go:62-64,71-73`).
2. **`AbandonProcessGroup=<false/>` holder-reaping risk (`spawn_launchd_darwin.go:93`):**
   Commit `b71be2551f2a9723f18f5a34206d85651780997e` switched
   `AbandonProcessGroup` to `<false/>` (asserted by
   `TestLaunchdPlistEscapesAndWraps` at `spawn_launchd_darwin_test.go:21`) so
   `launchctl bootout` stops surviving children in the job's process group.
   Re-enabling `launchd` without explicit holder process-group containment risks
   reaping detached session holders when a daemon stops or rotates.
3. **Fail-closed kernel `PPID` ancestry and `daemon-start` stdio handshake:**
   `wsproctree/cutover_darwin.go:33-53,87-102`, `cutover.go:197,218,229,776-780`,
   and `cutover_starter.go:70-85,135-138,148,248-251` walk kernel `kp.Eproc.Ppid`
   strictly upward from `selfPID` and fail closed (`ErrStalledStarterUnverified`)
   if the chain is incomplete. Even unflagged cold starts can contend under
   `dashboard.lock` and enter census/cutover. Wrapping `daemon-start` or
   `dashboard` inside a `launchd` trampoline reparents the child under
   `launchd` (`PID 1`) / `/bin/sh` (`spawn_launchd_darwin.go:76`) and breaks
   inherited `stdin`/`stdout`/exit-code handshakes (`cmd/ws-mcp/proxy.go:610-650`).

### Prior Art Note

`agents-plugin-tool/internal/wsholder/holder.py:2183` invokes
`pthread_set_qos_class_self_np(0x15, 0)` (`QOS_CLASS_DEFAULT`) on `darwin` as a
best-effort opt-out; no `PRIO_DARWIN_BG` / `PRIO_DARWIN_PROCESS` call exists yet
in `agents-plugin-tool/`. Whether Darwin XNU allows in-process QoS elevation to
escape an inherited Utility/background clamp across Go runtime OS threads and
child holders requires empirical verification on macOS before selecting an
architecture.

## Decisions

- `(6923) [settled] [policy]` (Home `논의` WB `sweep-rperf01-macos-launchd-qos`, `2026-12-24T03:37+09:00`, exact reply `"6922,6923=a"`): Close immediate review sweep `e26ef2ab..14eada07` as `concern` with `R-PERF-01` and `M01..M08` follow-ups (`75958efafa7d`), and track the macOS `launchd` QoS vs cutover starter ancestry and detached holder lifecycle conflict in this dedicated structural design ticket rather than applying a hurried in-sweep patch.
  - Rejected: `b` (bounded in-sweep patch + re-review -> `pass`), `c` (accept `concern` and park without a tracking ticket).

## Open Decision Queue

Last ID: (6926)

- `(6925) [open] [announced]` Place as standalone `bug` ticket `261224-bug-macos-launchd-qos-cutover-ancestry` in `todo/` tracking `(6923)=a` from sweep `e26ef2ab..14eada07`, targeting compatibility tier T0 transparent pending mechanism settlement.
  - Citation: Home WB `(6923)=a` (`2026-12-24T03:37+09:00`) and `ai-docs/manuals/release-compatibility.md` (macOS-local starter/QoS plumbing; cross-version `daemon-start` flag/stdin and `/mcp` contracts must remain T0 unless an explicit boundary is approved).
- `(6926) [open] [policy]` Choose scheduling and structural investigation path before `ready/` promotion.
  - Context: The three verified structural traps (`PrepareDetachedSuccessor` admission pipes, `AbandonProcessGroup=<false/>` reaping risk, and fail-closed kernel `PPID` in `wsproctree.cutoverAncestry`) rule out blindly reverting `!dashboard`. Empirical macOS XNU verification is needed to confirm whether in-process Darwin QoS elevation escapes an inherited Utility clamp across Go runtime threads and spawned holders, or whether a `launchd` + cutover-ancestry/process-group separation is required.
  - Options:
    - `a` (Recommended): Keep this ticket parked in `todo/` backlog until prioritized; when scheduled, run the empirical macOS XNU QoS probe first and settle the structural mechanism before `ready/` promotion.
    - `b`: Run the empirical macOS XNU QoS probe now and continue straight into mechanism design and `ready/` promotion.
    - `c`: Narrow scope to retiring dead production `launchdSpawn` code and documenting the macOS Utility-QoS trade-off instead of restoring `PRI 31`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Steady-state 3-process budget:** Preserve max 3 resident `ws-mcp` processes (`performance.md` Rule 6, `ws-mcp.md#session-holders`, `release-compatibility.md` Row 63; enforced by `TestSelfSpawnGuard` and `TestThreeProcessLiveGuard`).
- **Single-point spawn guard:** Keep production detached daemon spawns centralized in `cmd/ws-mcp/dashboard.go` (`dashboardStarters`), satisfying `cmd/ws-mcp/self_spawn_guard_test.go:1398-1399,1458`.
- **Fail-closed starter ancestry:** Preserve `wsproctree` starter-ancestry safety across `Census`, `ForceStop`, `ForceStopWithKnown`, `CaptureStalledStarters`, and `TerminateStalledStarters` (`TestCutoverDetachedDashboardRetainsStarterParent` at `spawn_cutover_darwin_test.go:13-43`) without introducing spoofable PID hints.
- **Detached holder survival:** Never re-introduce a path where `launchctl bootout` or daemon exit reaps detached session holders (`spawn_launchd_darwin.go:93`, `b71be2551f`).
- **Cross-version compatibility:** Settle and source-cite the exact T-tier in `## Decisions` before `ready/` promotion (target T0 transparent; preserve existing `daemon-start` stdin/flag contracts across versions).
- **Test hygiene:** Follow `ai-docs/manuals/testing.md` unified wait criteria and OS/CI-parity guards (`!darwin` build isolation).

## Phases

### Phase 1: Restore macOS Interactive QoS Without Breaking Cutover Ancestry or Detached Holder Lifecycles

Design and implement the settled macOS QoS / starter-ancestry mechanism once
`(6925)`, `(6926)`, and any mechanism decision derived from the empirical macOS
QoS probe are confirmed and promoted to `ready/`:

1. **Behavior goal:** Ensure dashboard daemons cold-started on macOS from a
   Utility-clamped parent (and holders/agents they spawn) execute at Interactive
   (`PRI 31`) priority rather than inheriting background throttling.
2. **Invariants preserved:** Maintain fail-closed starter ancestry for cutover
   census and stalled-starter recovery, keep `PrepareDetachedSuccessor`
   admission/readiness pipes and `daemon-start` stdin/stdout/exit handshakes
   intact, prevent `launchctl bootout` from reaping detached holders, and keep
   steady-state resident `ws-mcp` processes within the 3-process budget.
3. **Obsolete code cleanup:** Retire or tighten any dead or unreachable
   `launchdSpawn` / `priority_other.go` code or stale comments invalidated by
   the chosen mechanism.
4. **Verification boundary:**
   - Darwin tests proving (a) QoS/priority escape from an artificially
     Utility-clamped parent, (b) starter-ancestry preservation under cutover
     census/recovery (`spawn_cutover_darwin_test.go` + `wsproctree` tests),
     (c) detached holder survival across daemon stop/rotation, and
     (d) `TestSelfSpawnGuard` and `TestThreeProcessLiveGuard`.
   - Cross-platform `go test` / `go vet` verifying `!darwin` builds stay green.
