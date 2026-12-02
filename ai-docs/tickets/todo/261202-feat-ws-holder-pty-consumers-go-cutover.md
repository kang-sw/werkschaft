---
title: "PTY 소비자(terminal·pi-login)를 Go PTY 멀티플렉스 홀더로 전환하고 holder.py 신규 스폰을 종료 (Child D)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
related:
  261201-bug-ws-terminal-holder-reap-on-exit: "Child A terminal exit/reap invariants and frozen legacy regression coverage"
  261202-feat-ws-go-multiplexed-core-holder: "Child B service, protocol, discovery and ensure foundation"
  261202-feat-ws-holder-pipe-consumers-go-core-cutover: "Child C production Core routing and permanent pipe drain foundation"
sage-review-design: pending
sage-review-completeness: pending
---

# PTY consumers onto the Go multiplexed holder (Child D)

## Background

Complete the last consumer cutover under
261201-epic-ws-go-multiplexed-holder-consolidation. Child B supplies the
multiplexed Go Core runtime; Child C has landed the pipe consumers. New
terminal and pi-login sessions still start one Python holder each. D adds
the separate Go PTY holder, moves those remaining consumers, and ends new
holder.py spawning while keeping already-running Python holders drainable
permanently.

Source baseline: 895f0e8fd, read 2026-12-02. Paths below are relative to
agents-plugin-tool/ unless prefixed with ai-docs/. These are current seams,
not newly approved API names:

- cmd/ws-mcp/holder.go: parseHolder reserves --kind=core|pty but rejects
  pty with "PTY holder is not implemented"; holderMain calls ServeCoreHolder.
  Existing single-binary early dispatch must remain usable without dashboard
  startup.
- internal/wsholdergo/: EnsureCoreHolder and Manager.Ensure in ensure.go,
  ServeCoreHolder in service.go, ExecutableIdentity.Generation and Record
  validation in discovery.go are Core-specific. Record validation currently
  admits only kind core. child.go normalizes pipe spawns; process_windows.go
  and process_unix.go provide existing child ownership precedents. Reusing
  these abstractions requires actual PTY support, not changing a CLI flag alone.
- internal/holderhub/: Hub.LaunchWith/Spawn route pipe consumers to Core;
  operations.go Hub.Launch and Hub.Client still delegate to Legacy. Hub.Scan,
  demux and persistExit in events.go reconcile Core generations and legacy
  events. Hub.StopAllFenced combines sources. Its gc- child-id mapping,
  Core routing, replay and durable-exit-before-ack behavior are existing
  contracts to preserve.
- internal/wsdashboard/terminals.go: TerminalHost embeds HolderHost and
  exposes Launch, Client returning *wsholder.Client, and AddSink. terminals
  starts via host.Launch then conn.Spawn with Mode:"pty", Rows and Cols.
  terminal_reap.go implements Child A exit/viewer drain and reaping.
  terminal_routes.go and terminal_recovery_test.go cover browser operations
  and recovery. There is no internal/wsterminal/ directory at this baseline;
  terminal implementation belongs to internal/wsdashboard/.
- internal/wsdashboard/account_pi_login.go: piLoginController and
  piLoginAttempt use TerminalHost, Launch, conn.Spawn and holder events for
  temporary PTY login; cleanup calls Stop. Preserve its timeout, idle,
  cancellation, account-state and sensitive-output behavior.
- internal/wsholder/manager_launch.go: Manager.Launch/LaunchWith currently
  resolve Python, StageScript, create a per-holder directory, start the
  interpreter and poll for descriptor publication. client.go carries PTY
  spawn, input and resize; manager_scan.go carries legacy discovery/attach.
  holder.py owns the Unix PTY / Windows ConPTY spawning and resize paths.
  Its implementation and tests are behavioral evidence for parity and
  frozen legacy fixtures, not a replacement runtime to spawn in production.

Child B and C Results explicitly leave native Windows execution,
Job-denies-breakaway and heavy-AV measurements unexecuted. Cross-vet and
portable mocks do not close those gaps. This ticket owns PTY acceptance
and must state those inherited limitations when reporting verification.

## Decisions

Only the following owner-confirmed epic decisions authorize this child.
Implementation API names, PTY backend details and protocol extension shapes
are to be grounded and reviewed during promotion, not treated as additional
confirmed product decisions.

1. **(42)=a — fault isolation.** Two multiplexed Go holders: Core for lead,
   worker and exec; PTY for terminal and pi-login. Older generations may
   coexist while draining. PTY faults must not take down Core children.
   Rejected: one process for all kinds (PTY crash blast radius), and
   per-child holders (spawn and AV costs).
2. **(43)=a — packaging.** Use the existing ws-mcp executable with
   holder serve --kind=core|pty and the existing updater and SignPath signing
   pipeline/trust identity. Rejected: a separately shipped executable or
   a new signing identity.
3. **(44)=a — sequence.** A independent hotfix, B Core foundation, C pipe
   consumers, then D PTY consumers and the end of new Python spawning.
   Rejected: delaying A, implementing the superseded Python single-holder
   ticket first, or undoing C's pipe cutover.
4. **Permanent legacy drain-only compatibility.** Retire ONLY spawning
   new holder.py. Permanently preserve isolated daemon legacy discovery,
   reattach, replay, stop and exit handling with frozen regression tests
   across arbitrary version jumps. An empty legacy holder directory has
   zero runtime overhead. Rejected: timed removal, N/N-1-only retention,
   killing live old holders, and removing Python for unrelated features.
5. **Compatibility Tier T0 transparent.** Preserve the epic's holder-server,
   daemon-client direction, separated endpoint namespace, active discovery,
   detached lifetime and old-generation drain. New work uses the current Go
   generation; daemon replacement must preserve active children. Rejected:
   forced live-holder replacement, callback dependence, compatibility floors
   or a T3 boundary. Older binaries must ignore new records without pruning
   them; reopening the new daemon must recover retained PTY children.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (agents-plugin-tool/).
  Shipped diagnostics and comments must use downstream-neutral vocabulary.
- Convention: ai-docs/manuals/release-compatibility.md (agents-plugin-tool/internal/).
  Provide directional old/new/reopen evidence with source lines for every
  touched cross-version surface. Preserve frozen legacy and Go v1 fixtures.
- Convention: ai-docs/manuals/performance.md (agents-plugin-tool/).
  Select storage types before changing persisted state: bounded in-memory
  output rings and child state; per-generation discovery files only.
  No per-child descriptor/log/exit files for new PTY children, filesystem
  liveness polling or helper process per operation. Count file operations
  and process starts for cold ensure, warm spawn, input, resize, output,
  exit, replay, reconnect, stop and idle retirement.
- Convention: ai-docs/manuals/testing.md (agents-plugin-tool/).
  Use event barriers, injected clocks and CI-aware bounded waits. Keep
  correctness in ordinary tests and elapsed performance probes under timing;
  do not add raw timer debt or weaken legacy regression assertions.
- Read ai-docs/manuals/ws-mcp.md for command entrypoints and project checks;
  it also binds any internal/mcp/ edits. No MCP schema change is required.
  If frontend edits prove necessary, read frontend-typescript.md and
  dashboard-style.md before editing those paths; no UI redesign is requested.
- Keep Core child routing, authentication, resource bounds, epoch fencing,
  uncertain-outcome reconciliation, generation coexistence, shutdown fencing
  and exit durability working. Reuse the existing discovery/ensure/lifecycle
  architecture without merging Core and PTY process ownership.
- Maintain terminal shell/env/cwd selection, dimensions and resize, binary
  output/input fidelity, replay/gap/exit ordering, reconnect, multiple viewers,
  and Child A's bounded final-viewer drain/reap semantics. PTY child exit
  must not shut down sibling children or a shared holder still owning them.
- Maintain pi-login's ephemeral lifetime, timeout/idle/cancel cleanup and
  event handling. Do not turn temporary authentication sessions into
  persistent login services or expose sensitive output in diagnostics.
- Legacy draining stays isolated from new Go spawn admission. Preserve old
  descriptor bytes and live staged scripts needed by legacy holders.
  Frozen fixtures may launch historical Python holders for regression setup;
  production entrypoints may not launch new holder.py, including fallbacks.
- Non-scope: EphemeralPool, daemon supervision, storage-format migration,
  unrelated Python dependencies, signing pipeline changes, Core redesign,
  new product settings and compatibility floors. Do not edit completed
  Child A/B/C ticket plans or Results.

## Phases

### Phase 1: Independent multiplexed Go PTY runtime

Build on B's runtime, discovery and OS ownership foundations to implement
holder serve --kind=pty as an independent detached service. Extend the
Core-specific ensure/generation/record paths to distinguish both kinds
without colliding locks, records, endpoints, clients or shutdown ownership.
Implement Unix PTY and Windows ConPTY child creation, initial size, resize,
stdin, output, exit and targeted tree stop. Multiple terminal and pi-login
children share one PTY service per current generation. Retain bounded
buffers, fair delivery, authentication, restart-safe ownership, one waiter,
joined cleanup, idempotent admission and generation-specific uncertain
outcomes. Define concrete PTY protocol/API additions and capability checks
during fact population/design review using current v1 behavior as evidence;
do not silently send PTY requests to older Core-only endpoints.

Deliver real-service fixtures with multiple concurrent PTYs, interactive
input/output and resize, malformed/auth/unsupported requests, slow viewers,
child launch failure, descendants retaining PTY handles, targeted stop,
final-output-before-exit, handle/goroutine cleanup, idle-vs-spawn admission
and unconsumed exit retention. Verify a PTY failure leaves a simultaneously
running Core lead/worker/exec alive. Test independent-process ensure races,
daemon-client disconnect/reconnect, two executable generations draining
concurrently and conservative unknown-record preservation. Phase 1 does
not switch production terminal/pi-login consumers.

### Phase 2: Production PTY cutover and permanent legacy drain boundary

Depends on Phase 1. Extend the existing holderhub/daemon wiring and adapt
TerminalHost's concrete *wsholder.Client seam as needed so both PTY consumers
route new launches to Go and existing legacy ids keep their drain client.
Preserve Core ids and behavior; select collision-free PTY identities that
remain valid for existing dashboard stop/list routes and recover consistently.
Do not duplicate legacy protocol logic in each consumer.

Migrate terminals.go and account_pi_login.go launch/input/resize/event/stop
paths with their recovery and cleanup behavior intact. Integrate PTY children
and all draining generations into holder listing, metrics, targeted stop and
/shutdown/all. Ordinary daemon shutdown/replacement detaches; full quit
fences admission, stops both Go kinds plus legacy holders and reports actual
remaining children on partial failure. Release fences safely after failure.
Ensure terminal result consumption/reap and PTY ack ordering do not lose final
viewer output or create permanently retained exited children.

Remove/disable every production route to new Python holder creation,
including error fallback and script staging for new launches. Keep the
legacy scan/attach/replay/stop/exit code in an isolated permanent drain-only
module and freeze regression fixtures for historical holders. Audit
Manager.Launch/LaunchWith, StageScript, Python resolution, startup/pruning
and all callers; regression setup must be clearly separated from production
spawning. Preserve live historical holders and scripts. Verify empty legacy
state adds no runtime work on interactive operations.

Acceptance and verification for the final combined implementation:

| Boundary | Required evidence |
|---|---|
| Terminal | Real Go PTY shell with input, initial rows/cols, repeated resize, reconnect/replay gaps and exit. Multi-viewer final drain and late-viewer recovery preserve Child A UX; exited children are reaped without stopping siblings. |
| Pi login | Real PTY transport fixture plus controller success, cancellation, timeout, idle and failure cleanup; events reach only the matching attempt and no credentials appear in logs. |
| Replacement | Restart daemon with live terminal and pi-login children; same child PIDs survive, input/resize resume, output replay is ordered and exits handled once. Include exit while disconnected and older Go generation coexistence. |
| Legacy | Historical Python terminal/pi-login and pipe holders remain attachable, replayable and stoppable after upgrade. Frozen Child A and Python drain regressions pass. Arbitrary version-jump fixtures preserve v1 drain without N/N-1 rejection. No production Python launch after cutover, even on failed Go ensure. |
| Full quit | Mixed Core, PTY and Python inventory; targeted stop affects one child. Full stop fences both kinds, drains exits, reports partial failure and allows subsequent launch after fence release. Ordinary shutdown keeps children alive. |
| T0 | Source-backed old/new/reopen matrix: old scanner ignores holders-go records, old writers never erase new PTY records, new daemon reads legacy v1 unchanged, and reopening recovers all supported generations. Keep unknown future records untouched. |
| Windows | Native ConPTY shell/input/resize/reconnect/stop and descendant/handle cleanup; restart-safe ownership under a Job allowing and denying breakaway. Do not count cross-vet as native execution. |
| Performance | Windows local process census and before/after spawn latency, holder starts and V3 scan measurements for terminal/pi-login plus mixed Core load. Show two current Go services in steady state with older holders separately labeled while draining. The 30–60 baseline is an owner observation until measured. |

Run targeted changed-package checks while iterating, then the final applicable
project build/test commands from ws-mcp.md on w5090, including -race for
internal/wsholdergo, internal/wsholder, internal/holderhub,
internal/wsdashboard and cmd/ws-mcp (use appropriate focused selectors for
PTY/holder/controller integration, and preserve Core consumer regression
coverage in internal/wsagent and internal/execjob). Run
GOOS=windows go vet ./... from agents-plugin-tool/ and the frozen Python
holder suite. Record exact commands, full outcomes and baseline evidence for
unrelated failures. Keep --sync inside the w5090 parallel-run slot and use
the established remote toolchain; no local heavy Go build/test runs.

Use existing terminal lifecycle and holder VFS measurement scripts where
applicable, extending counters for PTY actions. Separate holder-owned file
operations, OS/library calls, executable image loading, child I/O and AV scan
observations. Warm child actions must use memory/socket state with no
holder-state file operations and no Python helper starts. Report cold
ensure and reconnect census costs separately. Run the Windows local census
and before/after V3 measurements on an actual Windows AV host. If native
Windows/AV access is unavailable, record it as unresolved/omitted and bring
that evidence gap to the lead; do not claim Windows readiness or an AV
speedup from Linux race tests or cross-vet.

Completion requires the Go PTY production path, no new production holder.py
spawns, permanent isolated legacy draining with frozen tests, preserved Core
behavior and recorded acceptance evidence. Leave all policy decisions above
unchanged; any discovered need to change them returns to the owner.
