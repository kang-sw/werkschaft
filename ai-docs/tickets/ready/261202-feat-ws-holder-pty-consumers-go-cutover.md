---
title: "PTY 소비자(terminal·pi-login)를 Go PTY 멀티플렉스 홀더로 전환하고 holder.py 신규 스폰을 종료 (Child D)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
related:
  261201-bug-ws-terminal-holder-reap-on-exit: "Child A terminal exit/reap invariants and frozen legacy regression coverage"
  261202-feat-ws-go-multiplexed-core-holder: "Child B service, protocol, discovery and ensure foundation"
  261202-feat-ws-holder-pipe-consumers-go-core-cutover: "Child C production Core routing and permanent pipe drain foundation"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 72aaf22dd5a5e3d0
sage-review-completeness-reviewed: 72aaf22dd5a5e3d0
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

Inherited Windows evidence: Child B's later `#### Edition (1632bdc2f)` ran
the wsholdergo suite natively on a Windows host (86 tests, including a
Job-denies-breakaway fixture;
ai-docs/tickets/.done/261202-feat-ws-go-multiplexed-core-holder.md#L783-L862),
but that evidence covers no PTY or ConPTY path. Child C's Result still lists
native consumer tests, the Job-denies-breakaway consumer scenario and heavy-AV
measurements as unexecuted
(ai-docs/tickets/.done/261202-feat-ws-holder-pipe-consumers-go-core-cutover.md#L841).
Cross-vet and portable mocks do not close those gaps. This ticket owns PTY
acceptance and must state those inherited limitations when reporting
verification.

## Decisions

Decisions 1-5 are the owner-confirmed epic decisions that authorize this
child. Decisions 6-11 are technical implementation choices settled during
promotion from grounded evidence; they are not product decisions, and any
need to change 1-5 returns to the owner. Exact Go identifier names remain
the implementer's choice within these shapes.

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
6. **(2046) PTY backend: in-tree code on golang.org/x/sys.** Implement
   Unix PTY allocation (ptmx open/unlock/name via x/sys/unix ioctls, slave
   as controlling tty with Setsid/Setctty, winsize via IoctlSetWinsize) and
   Windows ConPTY (CreatePseudoConsole/ResizePseudoConsole/ClosePseudoConsole
   plus a PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE attribute) in wsholdergo.
   The Windows path extends the existing raw windows.CreateProcess with
   StartupInfoEx in process_windows.go, so ConPTY creation stays inside the
   existing Job/breakaway ownership. The ConPTY branch must not inherit
   the pipe branch's creation flags or handle setup (CREATE_NEW_PROCESS_GROUP,
   CREATE_NO_WINDOW, bInheritHandles with a pipe HANDLE_LIST): follow
   holder.py's ConPTY reference (no new process group, no CREATE_NO_WINDOW,
   no handle inheritance, STARTF_USESTDHANDLES with null std handles) so
   Ctrl+C reaches the console and no stray std handles attach, while keeping
   the per-child Job assignment and breakaway retry. Rejected: a third-party PTY/ConPTY
   module - none integrates with that raw CreateProcess/Job path, and it
   adds a new dependency to the signed binary for code x/sys already
   covers. Uncertainty: per-OS Unix ptmx naming (Linux TIOCGPTN/TIOCSPTLCK,
   macOS TIOCPTYGNAME/grant/unlock) must be covered for every Unix target
   the release builds.
7. **(2047) Protocol: additive v1 capabilities on a kind-pty endpoint.**
   The PTY service speaks the same v1 framing and authentication, reports
   hello Kind "pty" and advertises new feature names for PTY spawn
   (rows/cols on the spawn spec) and a resize operation. The daemon checks
   both hello Kind and Client.Supports before sending any PTY request, and
   never sends one to a Core endpoint; Core keeps refusing Mode pty
   (existing protocol_test.go assertion). Child Kind values for the PTY
   service are "terminal" and "pi-login"; Core keeps lead/worker/exec and
   each service refuses the other's kinds. Rejected: a protocol version
   bump - Record.Validate admits exactly the current ProtocolVersion, so a
   bump would make the new daemon need a second client for its own still
   draining v1 Core generations, with no gain over capability negotiation.
8. **(2048) Identity: one generalized ensure/serve path parameterized by
   holder kind.** ExecutableIdentity generation, startup/owner lock names,
   Record/Endpoint validation, the service's stamped kind and the bootstrap
   `--kind=` argument all take the holder kind, producing `<kind>-v1-<hash>`
   names. Core names, records and lock files stay byte-identical to the
   current `core-v1-<hash>` forms. Core and PTY each get their own Manager
   instance and process; no state, lock or shutdown ownership is shared.
   Rejected: duplicated PTY-specific ensure/serve entrypoints - they would
   fork the race-free ensure and stale-reclamation logic Child B verified.
   PTY records, locks and temps live in the `holders-go/pty/`
   subdirectory (Decision 11); Core stays in `holders-go/`.
9. **(2049) PTY child ids use a new `gp-` prefix.** The hub maps PTY raw
   child ids to `gp-<raw>` the way Core uses `gc-`, and routes by prefix
   to the PTY or Core manager. Legacy ids stay `h<hex>`
   (wsholder/manager_launch.go) and durable ids `durable.`, so all three
   namespaces are disjoint. IsCoreID keeps meaning Core only, so exec's
   durable-exit routing (cmd/ws-mcp/exec_hosted.go) is unaffected.
   Rejected: reusing `gc-` - IsCoreID gates exec's durable-exit and
   hosted-job routing (cmd/ws-mcp/exec_hosted.go, internal/execjob/hosted.go),
   so PTY exits would be misclassified, and the hub would need a per-id
   lookup to pick the Core or PTY manager. Raw ids themselves cannot
   collide (`<random endpoint id>:<n>`), so the prefix is for routing,
   not uniqueness.
10. **(2050) Dashboard seam: id-addressed host operations.** Replace
    TerminalHost's `Client(id) *wsholder.Client` use with id-addressed host
    methods (spawn, input, replay-from-offset, resize) that holderhub
    implements once, routing
    `gp-` ids to the Go PTY service and legacy ids to their drain client.
    terminals.go and account_pi_login.go call only those methods. Today
    a failed `conn.Input` checks `conn.Done()` to tell a lost holder
    connection (errTerminalLost) from other errors (terminals.go `input`,
    account_pi_login.go input path); the id-addressed operations instead
    return an error matching wsholder.ErrDetached when the child's
    transport is gone or the id is unknown, and consumers map that to their
    existing lost-terminal/lost-attempt handling.
    Replay-from-offset must reset the hub's per-child dedup cursor in order
    with the per-child delivery queue: live records already queued when
    the replay is issued must not advance the cursor past the replayed
    range (today deliver drops `ev.Seq <= e.seq` and Hub.Replay only
    resets the cursor to 0, so queued live records could suppress the
    replay and loop the terminal's replay request). Replayed records at or
    above the requested offset are delivered once, in sequence order, before
    later live records.
    PTY exit acknowledgement: the hub acks Core exits on durable delivery
    (persistExit then retire) and keeps doing so. PTY-kind exits are
    delivered to sinks but stay listed as exited and unacknowledged until
    the consumer's reap or Stop acknowledges them, so terminals.sync does
    not end the terminal before Child A's final-viewer drain and the reap's
    Stop finds the child. The PTY service retains unacknowledged exited
    children until that ack or Stop, including across daemon replacement,
    within the existing bounded retirement: an unacknowledged exit only
    switches the service's idle timer from IdleGrace to UnconsumedGrace
    (24h default), and the service still retires once no child is active.
    Do not disable that bound for PTY kinds.
    Rejected: an adapter that presents the legacy per-holder Client shape
    over a multiplexed Go child - it would emulate per-holder transport
    semantics (Done, replay offsets) per consumer, against the constraint
    that legacy protocol logic is not duplicated in consumers; Child C
    already established id-addressed Hub operations for pipe consumers.
11. **(2051) PTY discovery records live in a `holders-go/pty/`
    subdirectory.** Record files, startup/owner locks and temps for the PTY
    kind use that subdirectory; Core keeps `holders-go/` unchanged. The new
    daemon discovers both directories. B/C-era Go readers skip
    subdirectories (Discover's `f.IsDir()` skip), so they never see PTY
    records. Rejected: PTY records in the shared `holders-go/` root - a
    B/C-era Discover reports a kind-pty record as unsupported, Hub.Scan
    turns it into a failed generation, inventory is marked incomplete and
    full quit reports the Core inventory unavailable. Conservative, but not
    the "ignore" T0 requires, and it holds whether or not a B/C build
    ships in a release before D.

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
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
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

## Prior Decisions

- 261201-epic-ws-go-multiplexed-holder-consolidation (2026-12-01, Cross-Child Decisions): "(42)=a, owner 2026-12-01 - fault isolation: two Go multiplexed holders: Core (lead + worker + exec) and PTY (terminal + pi-login). ... Isolate ConPTY/PTY crashes from leads" — bearing: supports
- 261201-bug-ws-terminal-holder-reap-on-exit (2026-12-02, 5c5e11d3): "terminal holder reap on exit, disposed xterm callback guards preserving open/holdSelection order, T0 compatibility and Manager.opMu preserved." — bearing: constrains
- 261202-feat-ws-holder-pipe-consumers-go-core-cutover (2026-12-02, 895f0e8f): "Merged Child C cutting pipe consumers over to the Go Core holder architecture." — bearing: supports
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, 1632bdc2): "T0: Record.RestartSafe *bool is optional JSON restart_safe with nil defaulting to true via IsRestartSafe. The old 437b9cc78 discovery.go readRecord uses json.Unmarshal/Validate and ignores unknown fields." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, 1632bdc2): "Retain CREATE_NEW_PROCESS_GROUP|CREATE_NO_WINDOW|CREATE_BREAKAWAY_FROM_JOB first; only errors.Is(err, windows.ERROR_ACCESS_DENIED) permits one retry without breakaway." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, 168bb44a): "T0: protocol.go, types.go and discovery record encoding are unchanged; no protocol/record schema or cross-version read/write changes." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, 0c27f6bb): "Use bounded exit-path kernel waits and handle accounting rather than taskkill helpers or state-file polling. Unix groups exclude deliberate setsid escape" — bearing: constrains
- 261129-feat-ws-pi-rpc-account-ui-and-pty-login (2026-11-29, 8ad9cdcc): "ephemeral PTY login modal backed by a kind:\"pi-login\" session holder with 409 slot-removal guard" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | cmd/ws-mcp/holder.go, internal/wsholdergo/ (ensure.go, service.go, discovery.go, types.go, protocol.go, child.go, server_transport.go, bootstrap.go, process_unix.go, process_windows.go), internal/holderhub/ (hub.go, operations.go, events.go), internal/wsdashboard/ (terminals.go, account_pi_login.go), internal/wsholder/manager_launch.go |
| scope.surface | cross-module | exported wsholdergo ServeCoreHolder, EnsureCoreHolder, Record.Validate, ExecutableIdentity.Generation, SpawnSpec; holderhub Hub.Launch and Hub.Client; wsdashboard TerminalHost; ws-mcp holder serve --kind=pty |
| scope.new_public_symbol | yes | PTY serve and ensure entrypoints plus resize and PTY spawn client surface do not exist (no Rows, Resize or pty symbol in internal/wsholdergo non-test code); ticket says names are not yet approved |
| scope.new_type_contract | yes | wsholdergo SpawnSpec has no rows or cols fields (types.go#L185-L200); TerminalHost.Client returns *wsholder.Client (terminals.go#L68-L74); Record and Endpoint accept kind core only (discovery.go#L105, types.go#L45) |
| scope.test_surface | new-files | existing: cmd/ws-mcp/holder_test.go#L58 asserts the pty refusal, internal/wsholdergo/protocol_test.go#L71 asserts Mode pty rejection, discovery_test.go#L51 asserts kind pty record rejection, wsdashboard/terminal_recovery_test.go; Phase 1 requires new real-service PTY fixtures |
| complexity.reuse_points | unconfirmed | discovery, locks, ensure, ring.go, server_transport.go and process ownership files exist, but the Core-specific generation string and the pipe-only child.go#L59-L65 must be generalized and the reuse feasibility of service.go child lifecycle was not read in full |
| complexity.side_effect_risk | high | PTY child lifecycle on Unix setsid and Windows ConPTY handles plus production terminal and pi-login cutover and shutdown fencing across Core, PTY and legacy holders |
| risk.correctness | high | ConPTY and PTY ownership, exit-before-ack ordering, generation coexistence and uncertain-outcome reconciliation across three holder sources |
| risk.fit | high | Core identity is hardcoded at ensure.go#L88, service.go#L117 and #L167-L168, bootstrap.go#L53 and server_transport.go#L312; legacy Client is a per-holder transport while v1 addresses children by child_id and epoch (hub.go#L219, operations.go#L316-L317) |
| risk.test | high | native Windows ConPTY, Job-denies-breakaway and heavy-AV evidence cannot run on Linux or cross-vet; real-service concurrent PTY fixtures needed |
| risk.security_or_contract | high | new authenticated wire operations and capability checks on a cross-version protocol and discovery record shared with older binaries (T0) |

## Phases

### Phase 1: Independent multiplexed Go PTY runtime

Build on B's runtime, discovery and OS ownership foundations to implement
holder serve --kind=pty as an independent detached service. Generalize the
Core-specific ensure/generation/record paths by holder kind (Decision 8)
without colliding locks, records, endpoints, clients or shutdown ownership.
Implement Unix PTY and Windows ConPTY (Decision 6) child creation, initial
size, resize,
stdin, output, exit and targeted tree stop. Multiple terminal and pi-login
children share one PTY service per current generation. Retain bounded
buffers, fair delivery, authentication, restart-safe ownership, one waiter,
joined cleanup, idempotent admission and generation-specific uncertain
outcomes. Add the PTY protocol surface as additive v1 capabilities on the
kind-pty endpoint (Decision 7); the client checks hello Kind and
capabilities first and never sends PTY requests to Core-only endpoints.
Add a holderhub-facing PTY client surface usable by Phase 2, but no
production routing yet.

Deliver real-service fixtures with multiple concurrent PTYs, interactive
input/output and resize, malformed/auth/unsupported requests, slow viewers,
child launch failure, descendants retaining PTY handles, targeted stop,
final-output-before-exit, handle/goroutine cleanup, idle-vs-spawn admission
and unconsumed exit retention until ack/stop. On Windows, cover ConPTY
creation flags (Ctrl+C delivery, no inherited std handles). Verify a PTY failure leaves a simultaneously
running Core lead/worker/exec alive. Test independent-process ensure races,
daemon-client disconnect/reconnect, two executable generations draining
concurrently and conservative unknown-record preservation. Phase 1 does
not switch production terminal/pi-login consumers.

Phase 1 is complete when:
- every fixture above passes on w5090 (with -race for internal/wsholdergo
  and cmd/ws-mcp holder tests, run inside the w5090 parallel-run slot with
  --sync and the established remote toolchain, as in Phase 2's verification
  paragraph) and GOOS=windows go vet ./... is clean;
- a PTY service failure leaves a concurrently running Core
  lead/worker/exec child alive;
- existing Core protocol, discovery and ensure regression tests pass
  unchanged, and Core record/lock names stay byte-identical (Decision 8);
- native Windows ConPTY results are either recorded or listed as an
  unresolved gap carried into Phase 2's Windows row.

### Phase 2: Production PTY cutover and permanent legacy drain boundary

Depends on Phase 1. Extend the existing holderhub/daemon wiring with a PTY
manager alongside Core, and replace TerminalHost's concrete
*wsholder.Client seam with id-addressed host operations (Decision 10) so
both PTY consumers route new launches to Go and existing legacy ids keep
their drain client. Preserve Core ids and behavior; PTY children use `gp-`
ids (Decision 9) that remain valid for existing dashboard stop/list routes
and recover consistently. Do not duplicate legacy protocol logic in each
consumer.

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
| Terminal | Real Go PTY shell with input, initial rows/cols, repeated resize, reconnect/replay gaps and exit. Multi-viewer final drain and late-viewer recovery preserve Child A UX; exited children stay listed until reap/Stop acks them (Decision 10) and are then reaped without stopping siblings. Replay-from-offset issued while live records are queued delivers the replayed range once, in order. |
| Pi login | Real PTY transport fixture plus controller success, cancellation, timeout, idle and failure cleanup; events reach only the matching attempt and no credentials appear in logs. |
| Replacement | Restart daemon with live terminal and pi-login children; same child PIDs survive, input/resize resume, output replay is ordered and exits handled once. Include exit while disconnected and older Go generation coexistence. |
| Legacy | Historical Python terminal/pi-login and pipe holders remain attachable, replayable and stoppable after upgrade. Frozen Child A and Python drain regressions pass. Arbitrary version-jump fixtures preserve v1 drain without N/N-1 rejection. No production Python launch after cutover, even on failed Go ensure. |
| Full quit | Mixed Core, PTY and Python inventory; targeted stop affects one child. Full stop fences both kinds, drains exits, reports partial failure and allows subsequent launch after fence release. Ordinary shutdown keeps children alive. |
| T0 | Source-backed old/new/reopen matrix: legacy-only binaries ignore holders-go/, B/C-era Go readers never see holders-go/pty/ records (inventory stays complete, full quit unaffected), old writers never erase new PTY records, new daemon reads legacy v1 unchanged, and reopening recovers all supported generations. Keep unknown future records untouched. |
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
behavior and recorded acceptance evidence. A missing native Windows/AV run
never counts as passing evidence: it blocks any Windows-readiness or AV
speedup claim, and whether the ticket may close with that gap recorded is
the owner's call when the implementer reports it, not the implementer's.
Leave all policy decisions above unchanged; any discovered need to change
them returns to the owner.

## Implementation Checkpoint (086c36d42) - 2026-12-02

This is an incomplete Phase 1 checkpoint, not a phase Result. Neither phase is
complete. The branch is retained for a higher-tier retry; no production PTY
consumer routing or Python launch retirement has landed.

- `f0210745cd28`: generalized kind-aware ensure, serve, discovery, bootstrap
  and generation identity; retained Core wrapper entrypoints and byte-identical
  Core namespace; PTY records/locks/temps confined to `holders-go/pty/`.
  Added Linux/Darwin controlling PTYs, Windows ConPTY inside suspended Job
  ownership, kind/capability-gated spawn and resize, immediate PTY output,
  control-byte EOF, output-finisher cleanup, retained unacknowledged exits
  and admission backpressure. Existing frozen v1 fixture bytes are unchanged.
- `086c36d42f4`: fixture corrections for Windows CR Enter, inherited Ctrl+C
  handling, descendant-readiness ordering, and explicit allow-Job launcher
  breakaway. Native acceptance remains failing; do not merge this checkpoint
  as accepted implementation.

### Lead clarifications carried into continuation

The parent explicitly authorized replacing unavailable office-only w5090
verification with native macOS race tests, OrbStack Linux
`devenv-pre-ci-linux:ubuntu2404-amd64` tests, and native Windows ThinkPad
`DESKTOP-3SUVUA9` tests (2026-12-02T11:39:51Z). This supersedes the ticket's
w5090-only/no-local-heavy restriction for this run. Linux heavy and final
integrated suites remain outstanding; a short race run is not heavy evidence.

The parent reconciled pi-login replacement on 2026-12-02T11:45:06Z:
preserve `piLogin.stop()`, ephemeral credential-staging cleanup, startup orphan
sweep, and existing dashboard teardown assertions unchanged. This follows
`## Constraints`' pi-login ephemeral-lifetime requirement and `6548955aa`.
Full dashboard replacement must preserve terminal child PIDs. Both terminal
and pi-login child PIDs must survive holder/hub transport disconnect/reconnect.
After an abrupt daemon crash, startup must sweep orphaned Go and legacy
pi-login children without stopping sibling terminals. Do not implement a
persistent or reattachable dashboard login controller.

The parent also confirmed permanent v1 legacy admission without N/N-1
expiry, separated historical-launch fixtures with production Python refusal,
and rejecting PTY admission under unacknowledged-exit pressure rather than
evicting those exits. All three still require integrated acceptance.

### Verification read before handoff

Commands below run from `agents-plugin-tool/` unless stated otherwise.
Full retained/recovered logs were read by both the runtime leaf and its
orchestrator. Logs: `/tmp/ws-child-d-pty-polyester-evidence/`.

- At `f0210745c`, macOS
  `env -u WS_MCP_NAMESPACE CI=1 go test -short -race -count=1 -timeout 8m ./internal/wsholdergo ./cmd/ws-mcp -run '^TestPTY|^TestHolder|^TestFrozenDiscoveryRecordV1$|^TestV1GoldenFrames$'`:
  passed, 14.970s / 13.423s.
- At `f0210745c`, OrbStack Linux amd64, image above, read-only source/module
  mounts, `GOCACHE=/tmp/go-build CI=1`:
  `env -u WS_MCP_NAMESPACE go test -short -race -count=1 -timeout 10m ./internal/wsholdergo ./cmd/ws-mcp -run '^TestPTY|^TestHolder|^TestFrozenDiscoveryRecordV1$|^TestV1GoldenFrames$'`:
  passed, 52.100s / 9.997s.
- At `086c36d42`, same OrbStack environment:
  `env -u WS_MCP_NAMESPACE go test -short -race -count=1 -timeout 10m ./internal/wsholdergo`:
  passed, 135.252s.
- At `086c36d42`, macOS
  `env -u WS_MCP_NAMESPACE CI=1 go test -short -race -count=1 -timeout 8m ./internal/wsholdergo`:
  failed, 93.982s. `TestPTYNativeDescendantCleanup` timed out at line 40
  awaiting ordered exit after the descendant PID and echoed exit input.
- Native Windows Go 1.26.2, `CI=1`, namespace unset:
  `go test -short -count=1 -timeout 6m -v ./internal/wsholdergo -run '^TestPTY'`.
  First attempt at `f0210745c`: failed, 104.603s.
  Second at `086c36d42`: failed, 20.423s; descendant PID readiness and
  `TestPTYWindowsServiceBreakawaySafety/allow` repeated failures.
  The second run passed interactive input/resize/reconnect, EOF/launch failure,
  authentication/capability validation, retained-exit backpressure, slow-viewer
  isolation, ensure/Core survival, idle admission, generation ownership,
  Ctrl+C, 12-cycle handle cleanup, and deny-breakaway fallback. These passing
  rows do not establish Windows readiness.
- At `086c36d42`,
  `GOOS=<os> GOARCH=<arch> go build -o /tmp/ws-child-d-pty-<os>-<arch> ./cmd/ws-mcp`:
  passed for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64,
  windows/amd64, windows/arm64. Compilation is not native execution.
- `git diff --check 5d59d31b4293..HEAD`: passed before this documentation update.
  Full project Windows cross-vet, final integrated race/heavy/controller/Core
  consumer regressions, frozen Python suite, smoke/shard checks, allocated
  independent lite review, compatibility matrix and actual AV measurements
  are not complete.

### Retry boundary and retained environment

The second native Windows attempt (`exec_filing-untrained-symphonic`) repeated
descendant readiness/no PID and allow-breakaway `restart_safe=false`.
The Worker Protocol's non-convergence rule stopped further edits and retries;
no third attempt was run. The already-started macOS/Linux/build jobs were
allowed to finish and their outputs were read.

The newer descendant fixture's root `bufio.ReadString` barrier may compete
with the descendant's `io.Copy` for the same terminal stdin, explaining the
macOS ordered-exit failure. A dedicated readiness/release socket is a candidate
for the higher-tier diagnosis, not a verified fix. Windows never observed the
descendant PID. The allow helper requested `CREATE_BREAKAWAY_FROM_JOB`
without a preflight access-denied error, yet the service reported
`restart_safe=false`; actual Job/service ownership remains unresolved.
Do not weaken either assertion to obtain a pass.

The isolated Windows directory
`C:\Users\ki608\AppData\Local\Temp\ws-child-d-pty-polyester`
is retained with the repository, bundles, and `windows-pty-second.log`.
Process inventory after the runs found no test executable, directory-owned
process, or holder ws-mcp process remaining. The `--rm` Docker container was
absent. No image-name kill or other worker's directory was used. The shared
worktree stays reserved and the implementation branch is not merged or pushed.

### Final leaf handoff supplement

The complete leaf report was read at
`/tmp/ws-child-d-pty-polyester-evidence/handoff.md`. The macOS commands above
used the tool environment overlay `CI=1, WS_MCP_NAMESPACE=""`, rather than
literally invoking `env -u`; Linux explicitly unset the namespace.
Package-only `GOOS=windows GOARCH=amd64 go vet ./internal/wsholdergo`
and `GOOS=linux GOARCH=arm64 go test -c -o /tmp/ws-child-d-pty.linux-arm64.test ./internal/wsholdergo`
passed; module-wide Windows vet remains outstanding.

Further evidence gaps: no native Windows race run, explicit goroutine census,
or two truly distinct PTY executable binaries were verified. The generation
fixture uses supplied executable identities with synthetic hashes.
The Windows descendant fixture also lacks a direct descendant-PID death
assertion beyond lifecycle cleanup. These need acceptance work in continuation.

The fixture-only commit's initial descendant/outer-SSH-Job explanations were
hypotheses, not established root causes; the second run disproved their
sufficiency. Preserve the failures for diagnosis. Some early `exec.tail`
entries expired with "job not found"; the leaf recovered their exact,
previously read output from its Codex transcript into the evidence directory.
This tool-retention surprise was reported to the lead, not fixed in this scope.
