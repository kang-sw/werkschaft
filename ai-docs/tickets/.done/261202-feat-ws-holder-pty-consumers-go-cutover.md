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
completed: 2026-12-03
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

### Result (88ca0bcc1) - 2026-12-02

Completed the independent PTY runtime in `f0210745c`, native lifecycle and
fixture corrections in `dabbde7ee`, and the fresh lite review correction in
`88ca0bcc1`. This supersedes the incomplete checkpoint below for Phase 1.
Phase 2 remains unimplemented and explicitly on HOLD while the lead lands
`impl/develop/fix-holderhub-wsagent-hotswap-survival`; no production
terminal/pi-login routing or Python launch retirement is claimed.

#### What landed and review

- Kind-parameterized ensure/serve/discovery/bootstrap keep Core wrapper APIs,
  `core-v1-<hash>` identities and the Core directory unchanged. Independent
  PTY records, owner/start locks and temporary records stay in
  `holders-go/pty/`. CLI early dispatch supports `holder serve --kind=pty`
  without starting a dashboard.
- Linux/Darwin controlling PTYs and Windows ConPTY implement dimensions,
  input/EOF, resize, output, retained exits and targeted tree cleanup. V1
  hello Kind plus `pty_spawn`/`resize` capabilities gate client requests;
  Core continues to reject PTY modes and consumer kinds.
- Windows INT enters the bounded serialized child input queue. Blocking pipe
  writes cannot hold the process lifecycle mutex. HPCON is detached under
  that mutex and closed after unlocking; final output readers remain active.
  Production service preparation clears inherited ignore-Ctrl+C after
  detaching. The fixture workaround was removed, and an untouched
  `PING.EXE` exits with `STATUS_CONTROL_C_EXIT` through the real service.
- PTY output reads respect the per-child ring budget. Unacknowledged exits
  apply admission backpressure instead of eviction, with the existing 24h
  default UnconsumedGrace bound. Internal typed kind policy and platform
  EOF/signal helpers centralize differences. The exported Generation
  compatibility wrapper retains its no-argument Core call shape.
- Real-service tests cover interactive concurrent terminal/pi-login children,
  repeated resize, reconnect, ordered final output, EOF/launch failure,
  malformed/auth/capability refusal, slow viewers, idle admission, retained
  exits, descendant death and PTY-service failure while Core
  lead/worker/exec children survive. Two distinct compiled executable
  generations coexist and the older live child remains interactive.
- Independent lite artifact:
  `df2d39e3-01-findings.md`, reviewed
  `5d59d31b4293..dabbde7ee`: zero Critical, one Important, zero Minor.
  The Important Unix Dup/CloseOnExec race is fixed by atomic
  `F_DUPFD_CLOEXEC` in `88ca0bcc1`. Four parallel workers run four
  real PTY/exec cycles each, checking descriptor flags and identity-based
  noninheritance, final output and cleanup. No re-review: allocated lite is
  one pass. No review finding remains open.

#### Verification

The lead authorized native macOS, OrbStack Linux and ThinkPad execution in
place of unavailable w5090 on 2026-12-02T11:39:51Z, superseding that host and
no-local-heavy restriction for this run. Commands below run from
`agents-plugin-tool/`, with `CI=1` and `WS_MCP_NAMESPACE` unset.
The implementer read every full output; the orchestrator read the complete
review artifact, final native Windows output, focused race/build/vet outputs
and both handoffs, and inspected the correction diff and regression.

| Command / environment | Outcome |
|---|---|
| macOS: `go test -race -count=1 -timeout 10m -v ./internal/wsholdergo` after review fix | PASS 87.822s, full non-short suite |
| macOS: `go test -short -race -count=1 -timeout 8m -v ./cmd/ws-mcp -run '^TestHolder'` | PASS 8.401s |
| OrbStack Linux amd64: same full runtime and focused CMD race commands | PASS 152.256s / 9.820s |
| ThinkPad native Go 1.26.2 Windows amd64: `go test -count=1 -timeout 10m -v ./internal/wsholdergo` | PASS 14.808s |
| ThinkPad native: `go vet ./internal/wsholdergo` after final native suite | PASS exit 0, no diagnostics |
| ThinkPad native: `go test -short -count=1 -timeout 8m -v ./cmd/ws-mcp -run '^TestHolder'` | PASS 3.028s |
| `GOOS=windows GOARCH=amd64 go vet ./...` | PASS exit 0, entire module |
| `GOOS=<os> GOARCH=<arch> go build -o /tmp/ws-child-d-pty-cloexec-evidence/ws-mcp-<os>-<arch> ./cmd/ws-mcp` | PASS all six: darwin/linux/windows, arm64/amd64 |
| `go test -short -count=1 ./internal/wstestutil -run '^TestTestwaitRatchet$'` | PASS 0.928s |
| `git diff --check` | PASS, empty output |

Linux runs used `docker run --rm --platform linux/amd64`,
`devenv-pre-ci-linux:ubuntu2404-amd64`, read-only checkout at `/src`,
read-only module cache at `/go/pkg/mod`, `GOMODCACHE=/go/pkg/mod`,
`GOCACHE=/tmp/go-build`, `CI=1`, cwd `/src/agents-plugin-tool`.
Both commands explicitly unset the namespace. Full logs, exact launcher
argv/environment and executable verification scripts are retained under
`/tmp/ws-child-d-pty-completion-evidence/` and
`/tmp/ws-child-d-pty-cloexec-evidence/` (`handoff.md`, `commands.md`).
The Unix-only review fix did not rerun unchanged native Windows code.
Earlier failures and their diagnoses are preserved in the first evidence
directory, rather than being presented as passes.

Goroutines returned from 2 to 2 after twelve full PTY lifecycles on all three
OSes. Thirteen native Windows lifecycle checks verified each captured owned
process/Job/completion-port/pipe handle was invalid after cleanup, ownership
fields cleared and the inheritable sentinel absent from children. Raw total
handles were 663 to 663 in the final run; earlier type censuses distinguished
Go runtime Thread/Event/timer growth from holder resources, so aggregate
counts are diagnostic only. Descendant tests use separate readiness and
root-release sockets; Windows fixture explicitly supplies SYSTEMROOT for
Winsock initialization under its otherwise minimal requested environment.
Actual descendant death and root-final output are asserted on each OS.

#### Windows nested-Job evidence and accepted gap

Native allow proves `IsProcessInJob(service, ownJob)=false`,
global membership true and `restart_safe=false`. Native deny proves
ownJob true, global true and `restart_safe=false`; real ConPTY launch/stop
passes in both. The lead approved this exact boundary at
2026-12-02T12:39:21Z. Only the nested
`allow/globally-uncontained` assertion for `restart_safe=true` skips
under the observed ancestor Job. An uncontained runner executes it normally;
an outright failed breakaway launch handles ERROR_ACCESS_DENIED separately.
No successful partial breakaway is mislabeled access denied.

Microsoft's [nested Jobs documentation](https://learn.microsoft.com/en-us/windows/win32/procthread/nested-jobs)
and [AssignProcessToJobObject](https://learn.microsoft.com/en-us/windows/win32/api/jobapi2/nf-jobapi2-assignprocesstojobobject)
explain escape stopping at a nonpermitting ancestor. Production Ctrl+C
inheritance follows [SetConsoleCtrlHandler](https://learn.microsoft.com/en-us/windows/console/setconsolectrlhandler)
and [process creation flags](https://learn.microsoft.com/en-us/windows/desktop/ProcThread/process-creation-flags).
No globally-uncontained native execution is claimed. The abandoned isolated
Scheduled Task attempt produced no completion artifact or observed
LastTaskResult and was unregistered; no further attempts were made.

#### T0 runtime namespace and operation evidence

Source coordinates are relative to `agents-plugin-tool/internal/`.
The full production-consumer compatibility matrix remains Phase 2 work.

| Direction | Runtime evidence |
|---|---|
| Legacy-only reader/writer | `wsholder/holder.go:30` and `manager_scan.go:33` use `holders/` and descriptor.json. They do not enumerate or rewrite `holders-go/`; live legacy coexistence and reopen tests pass. |
| B/C Go reader/writer | Baseline `5d59d31b4293:wsholdergo/discovery.go:201` scans the Core root and line 219 skips directories. It cannot parse, mark unsupported or erase PTY records in the new subdirectory. Core names/lock paths and frozen v1 bytes are unchanged. |
| New runtime / reopen | `wsholdergo/discovery.go:166` selects the isolated kind directory, `:223` performs nonrecursive discovery and preserves unknown records, `:267` publishes only that generation. Ensure/attach reconnect the retained live generation without conversion; actual dual-binary/reopen and Core coexistence tests pass. |
| Old endpoint / new PTY request | `wsholdergo/client.go:285` and `:357` require hello Kind plus capabilities before spawn/resize; `child.go:65` enforces service-specific child kinds. Core v1 golden frames, discovery and ensure regressions pass. |

State remains bounded in memory; external per-generation discovery is
storage type 5. No per-child files or helper processes were introduced.
The scoped observer reports zero holder-state file wrappers and helper
starts for warm spawn, input/output, resize, replay, reconnect, targeted
stop/exit and ack. Cold service: 13 wrappers (including ACL, coordination
and identity categories); cold manager: 8; retirement: 4. These exclude
PTY device/library calls, executable loading, child I/O and AV observations.
No Windows AV timing or speedup claim follows from these counts.

omitted: actual globally-uncontained Windows restart_safe=true execution
(accepted ancestor-Job gap), native Windows race and actual AV measurement.
Phase 2 production routing, integrated consumer/controller/Core regressions,
frozen Python full suite, final project lite/smoke checks and complete
production compatibility/performance evidence remain on HOLD. Own Windows
scratch `C:/Users/ki608/AppData/Local/Temp/ws-child-d-pty-completion` and
local evidence are retained; final inventory found zero own processes,
the exact own scheduled task absent, and own --rm containers absent.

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

### Result (0878d3c8c) - 2026-12-03

Phase 2 implementation and feasible verification are complete on the required
logical commits: `1b6bf1570` (independent PTY hub), `fa7ccef33` (dashboard and
pi-login consumers), `02400b79f` (permanent legacy refusal and historical
harness), `6ba221f0c` (final generation, regression, and measurement evidence),
and `0878d3c8c` (review-fix commit). Core and Track 1 behavior stayed
unchanged. This Result records evidence, not an unconditional Windows or
release-readiness claim.

#### Implemented boundary

- Holderhub now owns independent Core and PTY managers, `gc-` and `gp-` ID
  namespaces, id-addressed spawn/input/resize/replay operations, a delivery
  fence for replay, and PTY exit retention until consumer `Stop`/reap ack.
  Queued live records cannot advance a replay cursor past the requested range;
  PTY replay is ordered and bounded, and siblings survive PTY faults.
- Terminal and pi-login use the host's id-addressed operations. Pi-login keeps
  its ephemeral staging, timeout, idle, cancellation, sensitive-output, and
  cleanup semantics. Terminal/Pi PIDs survive hub transport reconnect; startup
  orphan sweep leaves a live terminal while removing the stale login holder.
  Replacement, full-quit fencing, targeted stop, exit/reap, and incomplete
  census behavior are covered without changing Core routing.
- Production `Manager.Launch`/`LaunchWith` and `StageScript` unconditionally
  refuse new Python holders. Legacy discovery, attach, replay, stop, exit
  persistence, and arbitrary-version v1 drain remain permanently available.
  Historical Python launch/staging is isolated in the test-only
  `internal/wsholdertest` harness. Empty `Run` parks without timers, scans, or
  helper/file work; incomplete census prevents pruning until it is safe.
- Warm PTY actions add no holder-state file wrappers or helper starts. The
  generation acceptance builds and exercises two distinct compiled,
  version-stamped production images, with old/current PTY and Core children,
  PID-preserving reopen, targeted stop, sibling survival, and full quit.

#### T0 compatibility evidence

The following is a source analysis, followed by actual test evidence; it is
not an inferred protocol-version claim.

| Direction | Source-backed coordinates and result |
|---|---|
| Legacy-only reader/writer | `internal/wsholder/holder.go:30,54-60` and `manager_scan.go:33` retain `holders/`, descriptor-based v1 discovery, and `v == 1`; `manager_launch.go:37-49,127-131` refuses only new production launch/staging. It neither enumerates nor rewrites `holders-go/`. |
| Pre-PTY Go reader | Baseline `5d59d31b4293:internal/wsholdergo/discovery.go:201-219` scans the Core root and skips directories, so `holders-go/pty/` is invisible rather than an unsupported record. |
| New Go writer/reader | Current `internal/wsholdergo/discovery.go:165-185` selects the kind-owned directory, and `:220-242` skips subdirectories while `:198-200,220-234` preserves unknown/failed records in memory. Core remains in `holders-go/`; PTY is in `holders-go/pty/`. |
| New runtime reopening old state | The v1 client and descriptor path remain unchanged; source coordinates above show no conversion or rewrite. Actual coexistence/reopen tests retained legacy descriptor bytes, Go records, and unknown future records while reopening both Go kinds and draining legacy holders. |
| Wire/storage versions | No new wire or persisted storage version was introduced. The legacy v1 admission remains fixed at `holder.go:54-60`; 628 frozen/testdata paths are byte-identical to the retained `fa7ccef33` manifest. |

Actual tests passed for old-reader/new-writer coexistence, unknown schema 999
retention, old/new reopen, legacy v1 input/replay/stop, and both Go kinds. The
compatibility rows above are source analysis; the reopen and byte checks are
actual tests recorded in `/tmp/ws-child-d-phase2-legacy-evidence/` and
`/tmp/ws-child-d-phase2-final-evidence/`.

#### Feasible platform matrix

All saved outputs and exact command headers were read. Commands ran from
`agents-plugin-tool/`, with `CI=1` and `WS_MCP_NAMESPACE` unset unless shown.

- macOS arm64: `go test -race -count=1 -timeout 10m -v ./internal/wsholdergo ./internal/wsholder ./internal/wsholdertest ./internal/holderhub` passed with package timings `89.152/23.325/2.014/24.164s`. Dashboard selector `^TestTerminal|^TestTerminals|^TestPiLogin|^TestHolder|^TestDaemonRestartReattachesToARunningHolder$|^TestDaemon.*(Shutdown|Close|Replace)|^TestWorktreeDeleteRefusesARunningTerminal$` passed in 66.751s; CMD selector `^TestProduction(Core|Legacy|Holder)|^TestHolderPTY|^TestHostedExec|^TestHarnessKillSurvivalFixture$` passed in 43.131s. Preserved wsagent/execjob/MCP selectors passed in `12.523/4.342/21.753s`.
- Linux amd64: the same full runtime/legacy/harness commands passed in
  `156.896/36.851/2.232s`. Holderhub used the exact approved selector
  `-skip '^(TestStalledChildOverflowSurvivesScanWithoutClosingConnection|TestStalledChildOverflowDoesNotDisconnectSibling|TestPTYReplayOverflowBeforeFreshDeliveryPreservesRequestedRange)$'`
  and passed in 24.193s. Scoped dashboard/CMD/wsagent/execjob/MCP selectors
  passed in `79.281/91.557/7.183/4.557/24.374s`.
- Native Windows ThinkPad, Go 1.26.2, `CGO_ENABLED=0`: full runtime/legacy/
  harness/hub commands passed in `19.924/21.787/1.226/6.542s`; dashboard and
  CMD selectors passed in `11.613/9.265s`, with wsagent/execjob in
  `2.208/2.934s`. Native ConPTY exercised input, resize, reconnect,
  replacement, descendant cleanup, Job ownership, handles, and generation
  acceptance. There is no native Windows race result because no C compiler was
  available; this is not a blanket Windows skip.

The review-fix inputs were also run and read: macOS full holderhub race
29.577s; Linux holderhub race 24.420s with the exact three-test exclusion;
dashboard stop/reap/Pi/reconnect/orphan/durability selectors 7.686s macOS and
11.621s Linux; focused Windows holderhub 0.661s and dashboard 4.505s;
`GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...` passed; timing compile,
consumer compile, and AST ratchet passed (2042 parsed test files, 454 exact
unchanged legacy exceptions). There was no re-review after the one allocated
lite fix pass.

The completed auxiliary set passed: six darwin/linux/windows amd64/arm64
builds, frozen Python 73 tests with 2 documented skips, launcher/proxy 153
tests with 1 documented skip, shard membership verification, and isolated
clean-environment smoke. The first smoke inherited `WS_MCP_ALLOWED_TOOLS` and
PI-forwarding variables and retained its -32601 failure; the clean environment
rerun passed. Browser/Playwright, old timing, and POSIX fixture skips are
disclosed in `skips.json`; no full frontend suite is claimed.

#### Measurements and operation boundaries

The selected immutable original-complete paired dataset is
`/tmp/ws-child-d-phase2-final-evidence/selected-comparison`, pinned by its
17-file SHA manifest. Native child SHA, argv, cwd, and sample count match;
per-attempt PI staging and the ephemeral `WS_DASHBOARD_TEST_COOKIES` fixture
secret are the only unavoidable control difference, with values omitted.
Warm distributions are sequential `n=12`; p95 is nearest-rank for 12 samples.

| Windows warm action | Before median / p95 | After median / p95 |
|---|---:|---:|
| terminal request-to-ready | 141.392 / 143.663 ms | 21.288 / 34.114 ms |
| pi-login request-to-ready | 142.139 / 146.257 ms | 22.644 / 35.946 ms |

The following are separate `n=1` cold/first/reconnect observations, not warm
statistics: Core ensure `136.054 -> 130.405 ms`, first terminal
`212.924 -> 43.464 ms`, after-PTY ensure `114.662 ms`, and reconnect
`13.657 -> 16.111 ms`. Supporting macOS/Linux values remain in the handoff;
failed attempts and later observations were never pooled into the selected
comparison.

Warm holder-state wrapper counts were zero for spawn/input/resize/output,
replay, reconnect, targeted stop/exit, and ack; cold publication/ACL/locks and
explicit scan/reconnect are separate. Linux supporting `n=1` inotify after
warmup observed zero holder-scope events for terminal and Pi actions, with
explicit census/reconnect 22 each and cold Core/PTy 38/35; it excludes stat,
failed lookups, image loading, SQLite, child I/O, and coalesced events, so it
is not a syscall or scanner count.

Windows active Defender observation is bounded process attribution, not a V3
measurement: 198 process starts before versus 75 after, plus one separate
observer probe; before had 1 controller, 1 Core, 35 children, 32 Python, 32
historical exact-PID taskkill, and 97 conhost; after had 1 controller, 2 Go
services, 35 children, 0 Python, 0 taskkill, and 37 conhost. Steady state was
2 current services with 8 terminals, 1 Pi, and 3 Core children; older
generations were labeled separately while draining. Global Defender CPU/IO
samples are not scan counts, caches were uncontrolled, and the actual office
V3 canary remains owner-deferred.

#### Review findings, failures, and cleanup

The allocated reviewer found 0 Critical, 1 Important, and 1 Minor. Both were
fixed in `0878d3c8c`: absent/incomplete PTY stop now distinguishes unknown from
incomplete and safely retires only conclusively absent entries; warmup/replay
viewers close outside measurement. No public signature, wire, storage, Core
ack, or replay fence changed. No re-review was requested by the lite boundary.

All failed attempts and diagnoses remain linked in the evidence directories.
The extra Windows D-before repeat failed its strict one-shot `SIZE[42,110]`
probe; the exact legacy resize HRESULT/visibility cause is unresolved, the
after leg is `NOT RUN`, and the stale after log is marked stale. The original
complete paired green run is selected and not pooled with it. Linux's
RawMessage alias was fixed and its authorized `n=1` validation passed; runner
attempt status prevents mixing old outputs with current results. No assertion
was weakened.

The Windows nested-Job result is exact: own-ancestor Job containment makes
`restart_safe=false`; the globally-uncontained assertion was skipped only
after own escape and global-safe checks, while deny-breakaway passed. This is
not a blanket Windows readiness result. Own Windows root and review root were
removed; observer PIDs 1208, 21568, and 16788 are gone; macOS processes and
containers are empty. Cleanup used exact owned roots/PIDs, never taskkill/IM,
Scheduled Tasks, auth minting, or shared-name kills.

#### Remaining acceptance and disposition

Parent owns these three immediate Linux Core follow-ups before
`v0.55.0-canary.1` (the first baseline proof is
`/tmp/ws-child-d-phase2-hub-evidence/linux-baseline-isolated.log`; the new
diagnostic is `/tmp/ws-child-d-phase2-final-evidence/linux-replay-diagnostic.log`):

```text
TestStalledChildOverflowSurvivesScanWithoutClosingConnection
TestStalledChildOverflowDoesNotDisconnectSibling
TestPTYReplayOverflowBeforeFreshDeliveryPreservesRequestedRange
```

The parent also owns the actual office V3/native Windows race environment gap
and the unresolved extra Windows resize baseline. The ticket stays `ready` by
explicit parent direction; no close, merge, release, or new Sage/review is
implied. Implementation and feasible verification are complete, while owner
acceptance and the release gate remain outstanding; Windows AV readiness and
speedup are deliberately not claimed.

#### Edition (4d03b8a21) - 2026-12-03

This clarification supersedes ambiguous wording in the frozen Result; no prior
Result, plan, Decision, or Constraint bytes were edited.

- The zero warm holder-state-wrapper count covers only connected spawn, input,
  resize, status/list, replay, stop, and ack actions. It excludes reconnect,
  explicit census, and scan; those are not zero-file-operation claims. The
  supporting Linux observation recorded 22 holder-scope events for each
  census/reconnect observation, with cold costs separate. These are
  source-wrapper observations, not full syscall measurements.
- The precise current launch coordinates are
  `internal/wsholder/manager_launch.go:42,47` for `Launch`/`LaunchWith` and
  `internal/wsholder/holder.go:129` for `StageScript`; this supersedes the
  broader earlier source-coordinate shorthand.
- The old-reader T0 row is source analysis, not execution of a historical
  pre-PTY Go binary against mixed new PTY records. Actual generation acceptance
  built two distinct version-stamped images of the current implementation;
  actual tests exercised legacy-v1 server coexistence/reopen and unknown-record
  byte preservation. The historical `5d59d31b4293` baseline ran in a separate
  root before its workload, not as mixed-record old-reader proof. The earlier
  phrase “old-reader/new-writer coexistence” is superseded by this scope.
- Windows immediately escaped its own permissive Job, while a higher ancestor
  Job still contained the service, so `restart_safe=false`. Only the nested
  `globally-uncontained=true` assertion was skipped; deny-breakaway and the
  remaining native Job/ConPTY checks ran as recorded.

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


## Resolution (2026-12-03)

Phase 1 (independent Go PTY holder service under holders-go/pty/, Unix PTY and Windows ConPTY) and Phase 2 (production terminal and pi-login cutover onto id-addressed holderhub operations and unconditional refusal of new production holder.py spawns while permanently retaining isolated legacy v1 drain) landed across a4a364cfd, 97283ca72, 847150a7d, and Sweep 7 cleanup. Verified across macOS arm64, Linux amd64, and native Windows amd64 (with accepted nested-Job globally-uncontained gap and owner-deferred office V3 canary recorded). Closed to .done/ on owner acceptance (60)=ok.
