---
title: "macOS 데몬 기동 Interactive QoS 복원 및 cutover 시작기 계보·홀더 프로세스 그룹 양립 설계"
related:
  261223-bug-v056-cutover-deadend-trap-elimination: "introduced !dashboard launchdSpawn gate (d365a113c3) to preserve starter ancestry, triggering R-PERF-01"
  261130-bug-dev-py-daemon-rerun-detached-stdout-eof-hang: "related detached daemon stdio/FD inheritance when bypassing launchd"
  261118-feat-ws-daemon-version-arbitration: "notes the launchd plist env carriage (spawn_launchd_darwin.go) that this ticket rewrites"
  261204-bug-go-test-orphan-holders-and-tmpdir-leak: "dashboard fixture containment that the (8888) test direct-launch seam must keep free of real launchd jobs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fa16739ee8c3095f
sage-review-completeness-reviewed: fa16739ee8c3095f
promoted: 2026-12-26
completed: 2026-12-26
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
   added `!dashboard` to `agents-plugin-tool/internal/wsdashboard/spawn.go#L66-L73`
   (`dashboard := len(args) > 0 && args[0] == "dashboard"`), bypassing
   `launchdSpawn` so direct `setsid` (`spawn_unix.go#L19-L37`, `SysProcAttr{Setsid: true}`)
   keeps the starter in the kernel `PPID` chain
   (`spawn_launch_darwin.go#L10-L15` comment). `cmd/ws-mcp/dashboard.go#L1194-L1205`
   (`dashboardStarters` `spawn` closure, the sole production
   `SpawnDetachedContextWithExit` caller pinned by
   `cmd/ws-mcp/self_spawn_guard_test.go:1398-1399,1458`) always passes
   `args[0] == "dashboard"`, so `launchdSpawn` is unreachable in production.
2. **No in-process macOS QoS fallback in `wsdashboard`:**
   `agents-plugin-tool/internal/wsdashboard/priority_other.go#L5-L8` leaves
   `LiftProcessPriority()` as a no-op on `!windows`, assuming macOS relies on
   `launchd` `ProcessType=Interactive` (`spawn_launchd_darwin.go#L92`).

### Production Starter Surface (grounded)

- `dashboardStarters` has two production callers:
  `cmd/ws-mcp/proxy.go:348` (running daemon LAN-mode respawn, `strict=false`)
  and `cmd/ws-mcp/proxy.go:698` (`daemon-start` starter,
  `strict = *independent || *desktop` at `proxy.go:688`). In-process serve
  (`serveRequested`, `proxy.go:721-774`) replaces the spawn hooks and runs the
  daemon inside the starter.
- `PrepareDetachedSuccessor` (`spawn.go#L87-L142`) is reached only via
  `prepareDashboardSuccessor` (`dashboard.go:1176,1219`).
- The darwin canonical launch (`spawn_launch_canonical.go#L22-L104`) publishes a
  content-addressed staged copy under the publisher lock, passes
  `WS_DASHBOARD_EXPECTED_HASH`, awaits the child's `WS_EXECUTABLE_IDENTITY`
  line on the child's stdout pipe (`wsexecidentity.Await`, `:77`), then relays
  one preflight byte for the Replace path (`:83-104`).
- Exit channel consumers: `ensure.go:575-578,616-631` fail fast on any receive
  (nil or non-nil error); a nil channel preserves readiness polling
  (`TestWaitForSuccessorDoneNilPreservesPolling`, `ensure_successor_done_test.go:174`).
- Holders and their services are `Setsid` (`wsholder/spawn_unix.go:21-27`,
  `wsholdergo/bootstrap_unix.go:15-22`), so they are never in the daemon's or a
  launchd job's process group.

### Verified Structural Traps Ruling Out a Naive Revert

1. **`PrepareDetachedSuccessor` pipe contract:** `--desktop-preflight`
   requires `os.Pipe()` admission/readiness pipes, while the legacy
   `launchdSpawn` sets `StandardOutPath=/dev/null` and returns `(nil, nil)` with
   no identity line, preflight byte, or exit handle (`spawn.go#L58-L73`,
   `spawn_launchd_darwin.go#L94`).
2. **`AbandonProcessGroup=<false/>` (`spawn_launchd_darwin.go#L93`, `b71be2551f`):**
   `launchctl bootout` stops every process left in the job's process group. The
   legacy plist runs the daemon itself as the job (via a `/bin/sh` wrapper,
   `spawn_launchd_darwin.go#L76`), coupling daemon lifetime to the label.
3. **Fail-closed kernel `PPID` ancestry:** `cutoverAncestry`
   (`wsproctree/cutover_scope.go#L313-L349`) is `selfPID` plus its kernel
   parent chain (`kp.Eproc.Ppid`, `cutover_darwin.go#L88-L99`); it is the only
   exclusion input (`cutover_scope.go#L62,L110`; the `known` carry only adds
   kill scope, `cutover_scope.go#L104-L131`). A same-user canonical `ws-mcp`
   `daemon-start` process outside that chain is a `rootImage` kill root
   (`cutover_scope.go#L98-L100`, `osRootKind` `#L283-L299` ignores argv),
   asserted by `TestCutoverDetachedStarterAndLaunchdSibling`
   (`cutover_fake_test.go#L1664-L1697`). Census/ForceStop run in the daemon
   under `dashboard.lock` (`wsdashboard/daemon_start.go#L61-L71,L127`,
   `holder_cutover_start.go#L83-L97`, `holder_cutover_ladder.go#L320-L333`).
   A launchd-originated daemon therefore needs an explicit, non-spoofable
   starter-ancestry handoff or it may kill its own waiting starter and break
   the `daemon-start` JSON/exit handshake (`proxy.go:775-795`).

### Empirical XNU QoS Probe (2026-12-26)

Darwin 25.6.0 / xnu-12377.161.14 / macOS 26.6.2 (25G83) arm64, go1.26.2:

- In-process `setpriority(PRIO_DARWIN_PROCESS, 0, 0)` and
  `pthread_set_qos_class_self_np(0x15/0x19/0x21)` do **not** escape an inherited
  Utility (pri 20 / max 20) or Background (pri 4 / max 4) task clamp.
  `setpriority` only clears legacy `PRIO_DARWIN_BG` set by `taskpolicy -b`
  (4 -> 31).
- New Go OS threads start at DEFAULT (0x15) but stay capped at pri/max 20 or 4
  under a clamp; fork/exec children inherit the clamp (and drop thread-level
  QoS lifts). `holder.py`'s `pthread_set_qos_class_self_np(0x15, 0)`
  (`wsholder/holder.py:2183`) is harmless but does not escape a clamp.
- launchd `ProcessType=Background` -> pri 4 / max 4; `ProcessType=Standard`
  -> pri 20 / max 20 (still Utility-clamped); **only** `ProcessType=Interactive`
  restores pri 31 / thread max 63 (UI lift -> 37). Direct fork/exec children of
  that job process (with `Setsid` + `ExtraFiles` readiness pipe) report
  `ppid ==` the launchd job process, deliver the readiness pipe, and survive
  detached.

## Decisions

- `(6923) [settled] [policy]` (Home `논의` WB `sweep-rperf01-macos-launchd-qos`, `2026-12-24T03:37+09:00`, exact reply `"6922,6923=a"`): Close immediate review sweep `e26ef2ab..14eada07` as `concern` with `R-PERF-01` and `M01..M08` follow-ups (`75958efafa7d`), and track the macOS `launchd` QoS vs cutover starter ancestry and detached holder lifecycle conflict in this dedicated structural design ticket rather than applying a hurried in-sweep patch.
  - Rejected: `b` (bounded in-sweep patch + re-review -> `pass`), `c` (accept `concern` and park without a tracking ticket).
- `(6925) [settled] [announced]` (Home `논의` WB `sweep-rperf01-macos-launchd-qos`, `2026-12-24T04:04+09:00`, exact reply `"6925=ok"`): Place as standalone `bug` ticket `261224-bug-macos-launchd-qos-cutover-ancestry` in `todo/` tracking `(6923)=a` from sweep `e26ef2ab..14eada07`, targeting compatibility tier T0 transparent pending mechanism settlement.
  - Citation: Home WB `(6923)=a` (`2026-12-24T03:37+09:00`) and `ai-docs/manuals/release-compatibility.md` (macOS-local starter/QoS plumbing; cross-version `daemon-start` flag/stdin and `/mcp` contracts must remain T0 unless an explicit boundary is approved).
- `(6926) [settled] [policy]` (Home `논의` WB `sweep-rperf01-macos-launchd-qos`, `2026-12-24T04:04+09:00`, exact reply `"6926=a"`): Keep this ticket parked in `todo/` backlog until prioritized; when scheduled, run an empirical macOS XNU QoS probe first and settle the structural mechanism before `ready/` promotion. The probe ran 2026-12-26 (see Background) and refuted the in-process lift; the mechanism is settled by `(7690)`.
  - Rejected: `b` (probe immediately and promote straight to `ready/`), `c` (narrow scope to retiring dead `launchdSpawn` code and documenting the Utility-QoS trade-off without restoring `PRI 31`).
- `(7690) [settled] [policy]` (Owner `(7679)=a` + empirical probe + Owner `(7690)=a`, 2026-12-26): Redesign around a clamp-free launchd `ProcessType=Interactive` launch origin plus explicit cutover-ancestry / readiness-pipe handoff, and promote to `ready/`. Do **not** add a darwin in-process `LiftProcessPriority` fallback (proven ineffective). This knowingly supersedes the `d365a113c3` rationale ("Direct setsid on Darwin gives kernel parentage without spoofable PID hints ... accepting the loss of launchd QoS isolation"); `(8881)` keeps its non-spoofability requirement.
  - Rejected: in-process `setpriority(PRIO_DARWIN_PROCESS)` / `pthread_set_qos_class_self_np` lift (probe: cannot escape a task clamp); launchd `ProcessType=Standard` (probe: stays Utility-clamped).
- `(8880) [settled] [technical]` (auto-confirmed, lead band 8880-8899): **Launch origin = per-launch launchd relay job.** On darwin, the canonical launch submits a uniquely labeled `gui/<uid>` launchd job (`ProcessType=Interactive`, `RunAtLoad`, no `KeepAlive`) whose program is the already-published canonical staged binary running a new hidden subcommand (working name `dashboard-relay`). The starter listens on a private Unix socket (fresh `0700` dir created under a short root so the path stays below the macOS 104-byte `sun_path` limit even under an isolated `TMPDIR`; overflow = fallback per `(8882)`; one-shot nonce in the relay argv); the relay connects, receives the child's stdin/stdout/stderr and exit-notify descriptors via `SCM_RIGHTS`, fork/execs the daemon (`Setsid`, the received descriptors, `WS_DASHBOARD_EXPECTED_HASH`), reports the child PID back, waits for the daemon's attestation ack (bounded by a deadline the starter sends over the socket, clamped by a relay-side named maximum constant so the relay always reaches its self-bootout), and exits. The existing identity (`wsexecidentity.Await`) and preflight relay logic then run unchanged over the passed stdout pipe.
  - Over: launching the daemon itself as the job with `StandardInPath`/`StandardOutPath` FIFOs (daemon lifetime stays coupled to the label/bootout, no kernel peer credential for ancestry); a long-lived per-user broker (adds a resident `ws-mcp`, violating the 3-process budget).
- `(8881) [settled] [technical]` (auto-confirmed): **Explicit, kernel-proven starter-ancestry attestation.** The relay proves the starter from the socket's kernel peer credential (`LOCAL_PEERPID` + `getpeereid`), then reads its birth/UID/image via `kern.proc.pid`, and writes `{starter PID, birth}` to the daemon over an inherited `ExtraFiles` descriptor (never env or argv). The daemon accepts the attestation only if, at startup, its kernel parent is a live same-UID canonical-family process with exact `argv[1]` = the relay subcommand; it acks so the relay can exit. `wsproctree` gains an attested-ancestry input: on every Census/ForceStop the attested incarnation is re-proven (PID + birth + same UID + canonical-family image) against the fresh snapshot, and the exclusion set becomes self-chain ∪ (attested starter + its kernel ancestor chain). An attested incarnation that no longer matches contributes nothing (starter gone = nothing to protect); an attested chain that is present but incomplete fails closed like `cutoverAncestry` today. A daemon whose kernel parent is not a relay keeps today's pure kernel-chain behavior. A daemon whose kernel parent passes the relay check but has no accepted attestation (relay crashed before writing, parent argv unreadable, birth/UID/image proof failed, malformed record) treats its ancestry as **incomplete**: Census/ForceStop block every kill exactly as `!ancestryComplete` does today, and the rejection reason plus "cutover kills disabled" is written to `dashboard.stderr.log` (never a silent close). The block is not lifetime-long: it lifts once no same-UID canonical-family process with exact `argv[1]` in {`daemon-start`, `dashboard`} born before the daemon remains alive (re-checked per census; `dashboard` covers the running-daemon starter of the LAN-mode respawn, `proxy.go:348-360`), so the holder cutover ladder recovers once any possible waiting starter has exited.
  - Over: PID hints in env/argv or records (spoofable, record-derived authority rejected by `80daf58015`); exempting every `daemon-start` process by argv (`TestCutoverDetachedStarterAndLaunchdSibling` requires unrelated starters stay kill roots).
- `(8882) [settled] [announced]` (auto-confirmed): **Fallback to direct `setsid` on any relay failure before handoff.** Missing `launchctl`, refused `bootstrap` (e.g. no `gui/<uid>` domain), socket path overflow, or a relay that does not connect within a short dedicated relay-connect budget (a named constant of a few seconds measured from successful `bootstrap`, separate from and much shorter than `DefaultStartWait` (195s, `ensure.go:41`), so the fallback still runs with the remaining start context and the publisher lock is not held for the full start wait): the starter closes and unlinks the socket (so a late relay can never spawn), boots out the label, writes a diagnostic to `dashboard.stderr.log`, and runs today's direct `setsid` launch. Exactly one daemon child is ever started per attempt.
  - Citation: legacy `launchdSpawn` contract "An error means nothing was started and the caller falls back to a plain spawn" (`spawn_launchd_darwin.go#L22-L24`) and `d365a113c3` "Preserve PATH fallback".
- `(8883) [settled] [announced]` (auto-confirmed): **Mode coverage.** Cold (`SpawnDetachedContextWithExit`) and Replace (`PrepareDetachedSuccessor`) darwin launches use the relay; `detachStrict` (Electron desktop / `--require-independent-lifetime`) keeps the direct launch; in-process serve (`proxy.go:721-774`) is unchanged and inherits the starter's QoS.
  - Citation: existing `!strict` gate (`spawn.go#L71`) excluded strict starts from launchd; in-process serve has no spawn.
- `(8884) [settled] [technical]` (auto-confirmed): **Exit signal over a notify pipe.** The starter keeps the read end of an exit-notify pipe whose write end is passed to the daemon (not inherited by daemon children); EOF delivers a non-nil generic "daemon exited" error on the done channel, preserving `ensure.go:616-631` fail-fast semantics. Exit codes are not carried. A notify-pipe watcher goroutine replaces the `cmd.Wait()` reapers (`spawn.go:83,115`); the relay-launched daemon is reaped by launchd after the relay exits. Where the canonical path kills on identity/preflight failure (`spawn_launch_canonical.go:78-79,89-90`), the starter signals the relay-reported daemon PID only while the exit-notify pipe has not reached EOF (so the PID cannot have been reused), then waits for EOF bounded by the start context; `startLaunchDetached` returns a small launch handle (kill + done) instead of `*exec.Cmd`.
  - Over: returning a nil done channel (loses fast-exit detection, degrades to polling).
- `(8885) [settled] [technical]` (auto-confirmed): **Job lifecycle.** Keep `AbandonProcessGroup=<false/>`; the relay is the job's only process-group member (daemon and holders are `Setsid`). The relay boots out its own label as its final act after the daemon's ack (as the retired wrapper did), and the starter boots it out best-effort on fallback or relay failure (idempotent). A bounded stale-label sweep boots out only `dev.ws.dashboard.*` labels whose job has no running process (keyed on launchd's job state, not the embedded PID, so a live relay whose starter already exited is never booted out and PID reuse cannot hide a stale label); it runs at most once per starter process and only after a successful relay launch, keeping the extra `launchctl` spawn off the common path (`performance.md` process-spawn budget). Retire the `/bin/sh` bootout wrapper. Daemon and holder survival across relay exit + bootout is an empirical Phase 2 gate.
  - Over: `AbandonProcessGroup=<true/>` (re-opens the `b71be2551f` reaping-containment gap for the job's own group).
- `(8886) [settled] [announced]` (auto-confirmed): **Compatibility tier T0 transparent.** The relay subcommand, socket handoff and attestation descriptor are exchanged only between processes running the same content-addressed canonical binary published by the starter; `daemon-start` flags/stdin/stdout JSON, `/mcp`, stores and records are unchanged.
  - Citation: `ai-docs/manuals/release-compatibility.md` and `(6925)`.
- `(8887) [settled] [announced]` (auto-confirmed): **Obsolete code.** Retire the `!dashboard` gate and the `(nil, nil)` launchd return in `SpawnDetachedContextWithExit`, the legacy `launchdSpawn` / `/bin/sh`-wrapped `launchdPlist` shape, and stale comments in `spawn.go#L40-L41`, `spawn_launch_darwin.go#L10-L12`, and `priority_other.go#L5-L7`; `LiftProcessPriority` stays a no-op on `!windows`.
  - Citation: `(7690)` (no darwin in-process fallback) and `(6923)` (track R-PERF-01 cleanup in this ticket).
- `(8888) [settled] [technical]` (auto-confirmed; design review): **Test direct-launch seam.** Provide a non-shipped seam that forces the direct `setsid` launch for test fixtures (e.g. honored only alongside the existing test-isolation markers, chosen per `shipped-surface-boundary.md`), so darwin `cmd/ws-mcp` dashboard fixtures (`dashboardTestEnv`, ready ticket `261204-bug-go-test-orphan-holders-and-tmpdir-leak`) never submit real `gui/<uid>` jobs; only dedicated darwin relay tests submit real launchd jobs and boot out every label they create.
  - Over: letting every fixture submit real Interactive jobs carrying the isolated HOME environment (leaks labels, conflicts with fixture containment).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Steady-state 3-process budget:** Preserve max 3 resident `ws-mcp` processes (`performance.md` Rule 6, `ws-mcp.md#session-holders`, `release-compatibility.md` Row 63; enforced by `TestSelfSpawnGuard` `self_spawn_guard_test.go:1794` and `TestThreeProcessLiveGuard` `three_process_guard_test.go:1295`). The relay is transient and must exit after handoff.
- **Single-point spawn guard:** Keep production detached daemon spawns centralized behind `cmd/ws-mcp/dashboard.go` (`dashboardStarters`); register the relay subcommand in `cmd/ws-mcp/main.go` and the guard's subcommand map (`self_spawn_guard_test.go:1538`).
- **Fail-closed starter ancestry:** Preserve `wsproctree` safety across `Census`, `ForceStop`, `ForceStopWithKnown`, `CaptureStalledStarters`, and `TerminateStalledStarters`; no env/argv/record PID hints (`(8881)`).
- **Detached holder survival:** Never re-introduce a path where `launchctl bootout` or daemon exit reaps detached session holders (`b71be2551f`).
- **No darwin in-process priority lift** (`(7690)`).
- **Cross-version compatibility:** T0 transparent (`(8886)`).
- **Test hygiene:** Follow `ai-docs/manuals/testing.md` unified wait criteria and OS/CI-parity guards (`!darwin` build isolation); real launchd submissions only in darwin-tagged tests that boot out every label they create.
- **Out of scope:** In-process serve QoS, `detachStrict` launches, Windows/Linux spawn paths.

## Prior Decisions

- d365a113c3 (2026-12-23, commit): "All dashboard starts can reach the locked census. Direct setsid on Darwin gives kernel parentage without spoofable PID hints or exemptions for unrelated launchd jobs. Preserve PATH fallback, accepting the loss of launchd QoS isolation." — bearing: contradiction-candidate (superseded by `(7690)`; non-spoofability kept by `(8881)`)
- 75958efafa (2026-12-24, commit): "R-PERF-01 (`agents-plugin-tool/internal/wsdashboard/spawn.go:70`): bypassing launchd for `!dashboard` drops the macOS Interactive-QoS escape on cold starts, while blindly restoring a launchd trampolin…" — bearing: supports
- 80daf58015 (2026-12-23, commit): "Alternatives rejected: keeping seed reading as a fallback root source (any record-derived authority reintroduces the planted-record kill)" — bearing: constrains
- b71be2551f (2026-12-08, commit): "launchdPlist now writes AbandonProcessGroup=false rather than true, applying OS cleanup to the existing job only." — bearing: constrains
- f3e34b9b7c (2026-11-24, commit): "Windows two-layer priority + EcoQoS opt-out matching macOS launchd Interactive + holder.py lift_qos_default()." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/spawn.go, spawn_launchd_darwin.go, spawn_launch_canonical.go, spawn_launch_darwin.go, spawn_unix.go, priority_other.go, daemon_start.go; agents-plugin-tool/internal/wsproctree/cutover.go, cutover_scope.go, cutover_starter.go, cutover_darwin.go; agents-plugin-tool/cmd/ws-mcp/main.go |
| scope.surface | cross-module | wsdashboard launch path, wsproctree exclusion set, cmd/ws-mcp subcommand table and self-spawn guard |
| scope.new_public_symbol | yes | hidden ws-mcp relay subcommand and a wsproctree attested-ancestry entry point |
| scope.new_type_contract | yes | starter-relay socket handoff and daemon attestation descriptor record |
| scope.test_surface | new-files | existing spawn_cutover_darwin_test.go, spawn_launchd_darwin_test.go, cutover_fake_test.go, self_spawn_guard_test.go plus new relay/attestation darwin tests |
| complexity.reuse_points | confirmed | launchdPlist label/env rendering, startDetachedWithPipes, wsexecidentity.Await, relayPreflight, cutoverAncestryMode, darwinCutoverBackend.Inspect |
| complexity.side_effect_risk | high | changes which processes cutover ForceStop may terminate and how detached daemons are parented |
| risk.correctness | high | ancestry exemption errors either kill the starter or spare stale roots; double-spawn on fallback race |
| risk.fit | moderate | new launchd relay hop and fd-passing protocol inside an established canonical launch pipeline |
| risk.test | high | real launchd jobs, QoS measurement under taskpolicy clamps, and process survival need darwin-only live tests |
| risk.security_or_contract | high | kill-scope exclusion input and descriptor handoff must stay non-spoofable; daemon-start handshake contract |

## Phases

### Phase 1: Attested Starter Ancestry in wsproctree

Add a kernel-proven attested-ancestry input to the cutover exclusion set
(`(8881)`), independent of how the daemon was launched:

1. **Behavior:** `Census` / `ForceStop` / `ForceStopWithKnown` running in a
   daemon that holds an accepted attestation exclude the attested starter
   incarnation and its kernel ancestor chain, after re-proving PID + birth +
   same UID + canonical-family image against each fresh snapshot. A stale
   (non-matching) attestation contributes nothing; a matching attested chain
   that is incomplete fails closed. Not relay-parented = unchanged behavior;
   relay-parented without an accepted attestation = incomplete ancestry (no
   kills) plus a "cutover kills disabled" `dashboard.stderr.log` diagnostic,
   lifting once no same-UID canonical `daemon-start` / `dashboard` process
   born before the daemon remains (`(8881)`).
   `CaptureStalledStarters` / `TerminateStalledStarters` (daemon-recover) are
   unchanged.
2. **Daemon intake:** the dashboard daemon reads the attestation descriptor
   once at startup, before taking `dashboard.lock`, only when its kernel parent
   passes the relay check in `(8881)`, then acks; a non-relay parent ignores
   and closes the descriptor. The relay subcommand name is defined as a shared
   constant here; the relay itself lands in Phase 2, so Phase 1 tests drive
   intake through the fake cutover backend and a synthetic descriptor.
3. **Verification:** `cutover_fake_test.go` cases for attested starter
   excluded, attested starter's ancestors excluded, stale/reused attestation
   (birth mismatch) ignored, foreign-UID / non-canonical attestation ignored,
   incomplete attested chain blocks kills, relay-parented with rejected or
   missing attestation blocks kills until no older `daemon-start` remains,
   an older running `dashboard` predecessor (LAN-mode respawn starter) also
   keeps the block, and
   `TestCutoverDetachedStarterAndLaunchdSibling` still kills unattested
   siblings; existing `TestCensus*Ancestry*` / `TestCutoverAncestry*` stay
   green. `go vet` + `go test ./internal/wsproctree` on darwin and a `!darwin`
   build check.

### Result (59d871629b) - 2026-12-26

- `74a76bbe38` installs a single process-lifetime ancestry decision before the dashboard identity line and lock. The Darwin child receives a fixed 80-byte PID and birth record on fd 3, acknowledges a verified commit and marks the exit writer on fd 4 close-on-exec. The private marker carries no identity. Each census revalidates the starter and walks its parents. Rejection logs the reason and blocks kills until possible older starters disappear.
- The recovery functions still use only self ancestry. Darwin's shared process listing now checks full executable paths for truncated staged starter names. This lets existing canonical-image rules classify a verified staged sibling in recovery as well as in the dashboard census. Unknown proof stays blocked.
- `59d871629b` adds separate fake-backend cases alongside the existing cutover tests and checks inherited descriptors in an isolated helper. The full Darwin `go test -count=1 ./internal/wsproctree`, focused intake tests, Darwin vet, Linux build, Windows vet, OS static guard and five targeted race repetitions with GOMAXPROCS=2 passed on Go 1.23.12. Zero warnings. The wait ratchet flagged only the two positive deadlines present at `bd8fd2dc3e` in `board_frame_residency_browser_test.go:62` and `board_panel_fold_browser_test.go:116`. The lead routed them separately.
- Full independent correctness, fit, test and performance review at large covered `bd8fd2dc3e..59d871629b`. All four were clean. Minor notes concerned helper naming and placement, the broader Darwin lookup above, and testing acknowledgment order at process startup. Phase 2 supplies the relay and live checks. Compatibility remains T0.

### Phase 2: launchd Interactive Relay Launch, Fallback, and Cleanup

Depends on Phase 1. Route darwin Cold and Replace launches through the relay
(`(8880)`, `(8883)`, `(8884)`, `(8885)`), with direct-`setsid` fallback
(`(8882)`):

1. **Behavior:** a dashboard daemon cold-started or prepared as a successor on
   macOS from a Utility-clamped starter runs at Interactive priority (pri 31)
   and so do holders/agents it spawns; `WS_EXECUTABLE_IDENTITY`, the Replace
   preflight byte and admission pipe, and the done channel keep their current
   contracts; the relay exits after handoff and its label is booted out.
2. **Fallback:** any pre-handoff relay failure produces exactly one direct
   `setsid` launch (today's behavior) with a stderr-log diagnostic.
3. **Obsolete code:** apply `(8887)`; update `TestLaunchdPlistEscapesAndWraps`
   / `TestLaunchdSpawnRunsAndCleansUp` to the relay plist shape and rewrite
   `TestCutoverDetachedDashboardRetainsStarterParent` to assert the relay
   parentage + accepted attestation (and keep a fallback-path variant asserting
   starter parentage when `launchctl` fails).
4. **Verification (darwin-tagged, live launchd):** (a) starter run under
   `taskpolicy -c utility` yields a daemon-role child at pri 31 while the
   fallback path stays clamped; (b) the attested starter survives an in-daemon
   `ForceStop` while an unattested sibling `daemon-start` is terminated;
   (c) a detached `Setsid` grandchild survives relay exit + label bootout and
   no `dev.ws.dashboard.*` label remains; (d) relay-connect budget expiry falls
   back promptly to a working direct launch within the remaining start
   context, and a relay connecting after fallback never spawns; (e) the
   identity-failure kill path signals only a live relay-reported PID; (f)
   fixtures using the `(8888)` seam create no launchd labels; (g) `TestSelfSpawnGuard` and
   `TestThreeProcessLiveGuard`. Cross-platform `go vet` / `go build` for
   `!darwin`. Targeted `-race -run '^(...)$'` only on touched concurrent code
   (Owner `(7569)=a`).

### Result (918c83506d) - 2026-12-26

- `7b03fbe354` and `44618ce3b7` route non-strict macOS cold and Replace starts through a per-launch Interactive job. The starter strips the leading dashboard role once, proves the reported child while its relay parent is alive, and confirms that PID before the relay attests. The relay stops an unconfirmed child. Only a pre-grant failure or an explicit failed start with a closed notify writer permits direct fallback. Strict starts and test fixtures stay direct. T0 row 107 was added in `d459eb88e7`.
- `8cd8310d3f` covers refused bootstrap, expired connect budget, late relay exclusion, malformed grants, failed reports, identity abort and direct launch isolation. The scoped live test in `044bb3fd97` measured starter priority 20, cold and Replace daemon priority 31, detached grandchild priority 31 and fallback priority 20. The daemon survived label removal and the grandchild also survived daemon exit. The real cutover algorithm ran against a test-only process table with a controlled sibling exit. It selected only the sibling and preserved the attested starter. Preflight, admission and EOF delivery passed. No scoped jobs remained.
- Darwin focused dashboard tests, `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, Windows static guards, Darwin/Linux/Windows vet and Linux/Windows builds passed. A repeated race run exposed a test setup error. `918c83506d` sets the net.Pipe read deadline before the peer can close. The intake cases then passed 30 targeted race repetitions and the combined concurrent launch checks passed five at GOMAXPROCS=2 on Go 1.23.12. Zero Go warnings. The wait ratchet still flagged only the two base deadlines documented in Phase 1.
- Native Windows Go 1.26.2 on verified archive `d459eb88e7` passed 16 focused tests including canonical image, publisher, breakaway and hidden console checks. `TestDetachedWindowsJobLifetime` skipped under SSH and CIM because both runners already belonged to a Job. The isolated interactive retry returned no completion signal. The lead deferred that check to Windows CI. The temporary task and directories were removed. SSH emitted 10 key exchange warnings.
- Full independent correctness, fit, test and performance reviews at large covered `bd8fd2dc3e..918c83506d` across both phases. All four recorded clean receipts. Sixteen minor notes remain, including possible early argv visibility, plist loss of XML-invalid environment bytes, fallback log rotation, stale launchd comments, live-test timing and test coverage gaps. No Critical or Important findings. The private marker is `--relay-fds` (plural).
