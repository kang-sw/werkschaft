---
title: 데몬 핫스왑 중 자식 startBackend 종료 취소 및 미기동 턴 지연 복구
related:
  261127-bug-ws-daemon-swap-child-env-and-detached-misreport: prior daemon-swap child lifecycle fix
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: replaces settleTurn reports with turn-end auto-mail; whichever lands second restates the deferral in that model
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 79553fd179533110
sage-review-completeness-reviewed: 79553fd179533110
completed: 2026-12-15
---

# Cancel In-Flight Child startBackend on Daemon Shutdown and Defer Unstarted Turns Across Swap

## Background

A daemon hot swap (`daemon-start --replace`, dev rerun, plugin upgrade)
runs `Daemon.Close()` on the outgoing daemon while the successor waits on
`dashboard.lock`. A hosted child (typically a fresh `agent.spawn_playbook`
worker) whose backend handshake is in flight at that moment fails its first
turn with `TurnFailed`. The parent receives a failure report for a prompt
the child never ran. The swap is also delayed by the handshake's own timeout.
The race has two halves, both verified against this checkout.

**Half 1: after `d.agents.Close()`.** `Runner.Close()` closes `r.quit`
(`wsagent/runner_conversation.go:42`) and then blocks on `r.wg.Wait()`
(`:51`). The conversation loop observes `r.quit` only in its `select`
(`wsagent/runner_conv.go:947`, `letGo`). A loop parked inside
`c.kick()` → `kickInput()` → `startProcess()` → `startWorker()` /
`startLead()` → `c.startBackend(spec)` cannot reach that `select`, because
`startBackend` calls `start(context.Background(), spec)`
(`wsagent/runner_create.go:808`). The backend handshakes honour only their
own timeouts and `p.exited`:

- AGY / ACP: `openSession` waits on `spec.MCPSession.Connected` against
  `agyMCPConnectWait = 10 * time.Second` (`wsagent/agy.go:148`,
  `wsagent/acp_process.go:185-198`), after `initialize`
  (`agyInitTimeout = 30s`) and `session/new|resume`
  (`agySessionTimeout = 2m`, `agy.go:140-141`).
- Codex: `initialize`, `thread/start|resume` and `model/list` through
  `callContext` with `codexRequestTimeout = 2 * time.Minute`
  (`wsagent/codex.go:86`, `:338-386`).
- Pi-RPC: `get_state` and the model warm-up with
  `pirpcRequestTimeout = 30 * time.Second` (`wsagent/pirpc_process.go:22`,
  `:333-346`).

Every one of these waits already selects on `ctx.Done()`
(`wsagent/stream.go:449-492` `requestBodyIDContext`;
`acp_process.go:192`). They never fire only because the context is
`context.Background()`. The stalled loop holds `r.wg.Wait()`, so
`teardownWG.Wait()` (`wsdashboard/daemon_runtime.go:509`), the index,
audit and SQLite teardown, and `_ = d.lock.Unlock()` (`:583`) all wait
for it. The successor's lock acquisition stalls for up to the handshake
timeout. The start then errors out, and `kickInput` settles
`TurnFailed` (`wsagent/runner_conv_input.go:666-670`), as does
`prepareDrainedInput` (`wsagent/runner_queued_inbox.go:202-206`).

**Half 2: the HTTP drain before `d.agents.Close()`.** `Daemon.Close()` does
`close(d.stop)` (`daemon_runtime.go:404`). It then runs the setup teardown,
including `composerWait`, the poller, the GC and the metrics joins, and
starts `d.server.Shutdown(ctx)` under a 3 s `shutdownDeadline`
(`wsdashboard/daemon.go:48`, `daemon_runtime.go:457`, with
`d.drainProxy()` at `:460`). Only after that does it run
`_ = d.listener.Close()` (`:470`) and finally `d.agents.Close()` from the
teardown goroutine (`:498`). **Nothing notifies `d.agents` before
`d.server.Shutdown`**: the `AgentHost` interface
(`wsdashboard/agent_sessions.go:37-46`) has only `Close()`, and `d.stop`
is not wired into the runner. During this window the listener is already
closed while the runner keeps admitting kicks. An AGY child's
session-scoped HTTP MCP connect then hits `ECONNREFUSED`. AGY treats a
refused route as "no ws tools", so `openSession` waits the full
`agyMCPConnectWait` and fails, or the child exits (`p.exited`) and the
start fails fast. A Codex or Pi-RPC child that dials ws-mcp fails the
same way. Either way the failure lands while `r.quit` is still open, so
the loop settles `TurnFailed` well before Half 1 even begins. The same
window can also launch brand-new children: kicks from in-flight MCP
calls draining under `drainProxy`, `Spawn` → `r.send` → `signalInbox`.

A fix that only cancels in `Runner.Close()` therefore covers Half 1 but not
Half 2.

## Decisions

### D1: A pre-HTTP `BeginShutdown` signal on the runner, called first in `Daemon.Close()`

Add an optional host interface in `wsdashboard/agent_sessions.go` next to
`AgentStartupHost`:

```go
// AgentShutdownHost is an optional AgentHost told that daemon shutdown has
// begun, before the daemon stops serving HTTP. It must return at once.
type AgentShutdownHost interface {
	BeginShutdown()
}
```

`Daemon.Close()` calls it immediately after `close(d.stop)`
(`daemon_runtime.go:404`). That is strictly before the setup teardown,
`d.server.Shutdown(ctx)`, `d.listener.Close()` and `d.agents.Close()`:

```go
if sh, ok := d.agents.(AgentShutdownHost); ok {
	sh.BeginShutdown()
}
```

`*wsagent.Runner` implements it:

```go
// Runner fields (runner.go, beside quit):
stopping    atomic.Bool        // set by BeginShutdown; never cleared
startCtx    context.Context    // non-durable backend start handshakes
cancelStart context.CancelFunc // cancels startCtx

// BeginShutdown stops new processless starts and cancels in-flight
// non-durable start handshakes. Idempotent, non-blocking: it takes no
// runner or conversation lock.
func (r *Runner) BeginShutdown() {
	r.stopping.Store(true) // before cancel: a canceled start always observes stopping
	r.cancelStart()
}
```

`startCtx, cancelStart` are created in `NewRunner` beside
`quit: make(chan struct{})` (`runner_startup.go:103`). `Runner.Close()`
calls `r.BeginShutdown()` first, before `r.once.Do`, so runners closed
without a daemon get the same Half 1 cancellation.

Many `wsagent` tests build `&Runner{...}` literals without `NewRunner`,
leaving `startCtx` / `cancelStart` nil. `BeginShutdown` skips the cancel
when `cancelStart == nil`, and `startBackend` falls back to
`context.Background()` when `startCtx == nil`. Neither path may panic on a
literal-built runner. That covers tests,
`cmd/ws-mcp/dashboard_runner.go` test callers, and
`wsdashboard/daemon_start.go:522` (`cleanupBeforePublish`);
`cmd/ws-mcp/exec_hosted.go` only holds a reference to the daemon runner
and does not create or close one.

Rejected alternatives:

- **Cancel only inside `Runner.Close()`.** This fixes Half 1 only; Half 2
  failures land before `Close` runs.
- **Wire `d.stop` into the runner.** That would widen the `AgentHost`
  constructor contract and every fake host. An optional type-asserted
  interface matches the existing `AgentStartupHost` /
  `AgentEndpointHost` pattern and needs no change to fake hosts.
- **Move `d.agents.Close()` before `d.server.Shutdown`.** Hosted sessions
  must drain over HTTP while their conversations live (`drainProxy`,
  proxy.go). Closing the runner first would cut in-flight MCP calls and
  reorder the audited teardown (`(2122)` SQLite ordering comment at
  `daemon_runtime.go:560`).

### D2: `startBackend` threads `r.startCtx` to non-durable backends only

In `conv.startBackend` (`runner_create.go:774-810`), use `c.r.startCtx`
for non-durable starts and keep `context.Background()` for the durable
path (`start = durable.startLoop`):

- `WerkBackend.startLoop` keeps its context as the in-process loop's
  lifetime (`werk_loop.go:221`, `ctx, cancel := context.WithCancel(ctx)`
  stored on the loop). Cancelling it at shutdown would kill a live durable
  loop outside its own Full Quit fence (`durable_close.go`,
  `FenceDurableStarts` / `admitDurableTransition`).
- AGY (`agy.go:260`), Codex (`codex.go:138`) and Pi-RPC
  (`pirpc_process.go:134`) use `ctx` only for the start-time `ctx.Err()`
  check and the `open` handshake. Claude ignores it (`claude.go:785`). No
  non-durable backend keeps it past `Start`, so cancelling after a
  successful start is inert. The implementer re-verifies this mapping
  (grep each `Start(ctx` body plus any goroutine it spawns) before landing.
- `startBackend` also returns `errRunnerStopping` without calling `start`
  when `c.r.stopping.Load()` is already set (a non-durable pre-call check).
  This narrows the window for Claude, whose `Start` ignores ctx.
- Error normalization: when a non-durable `start` returns an error and
  `c.r.stopping.Load()` is set, `startBackend` returns
  `fmt.Errorf("%w: %w", errRunnerStopping, err)`. Every
  `errors.Is(err, errRunnerStopping)` check (sites 3–6 in D3) then holds
  for a handshake cancelled mid-flight (`ctx.Err()`, `p.exited`, or an
  MCP-connect timeout), not only for the pre-checks. This applies D3's
  stopping rule at the single point where backend errors enter the runner.

A cancelled start takes the existing failure cleanup unchanged:
`clearWorkerRejoin`, `revokeToken`, and clearing
`HolderID/HostPID/HolderSeq/HandedOffAt/ExecCutoverHolder/NativeReadsRemovedHolder/forgetMCP()`
when `recordHolder` already ran (`runner_process.go:530-545`). The lead
path clears `HolderID/HostPID/HolderSeq` (`runner_lead_start.go:442-460`).
The backend's own `_ = p.Close()` on handshake failure ends the half-open
holder child (`agy.go:346`, `codex.go:236`, `pirpc_process.go:245`).

Rejected: **leave the mid-handshake holder alive for the successor to
rejoin.** The handshake (`initialize`, `session/new`, the MCP-connect wait)
is driven by the outgoing daemon over the child's stdio. A successor
reattach finds no opened ACP or Codex session, and in Half 2 the child
already lost its ws-mcp route. Reattach would inherit a half-open session
that never got its ws tools. A clean close plus re-launch in the successor
is the only state the successor already handles.

### D3: Classify by `r.stopping`, not by error identity; defer instead of `TurnFailed`

New sentinel in `wsagent` (beside `errDurableStopping`, `durable_close.go:13`):

```go
var errRunnerStopping = conflict("the daemon is shutting down; this start resumes on the next daemon")
```

Classification rule: once `c.r.stopping.Load()` is true, every start
failure is a shutdown deferral, whatever error the backend returned. In
Half 2 the backend may return `ctx.Err()`, `p.exited` ("exited while it
opened its session") or the MCP-connect timeout. `select` picks randomly
among ready cases, so `errors.Is(err, context.Canceled)` is not a
reliable discriminator. `stopping` is stored before `cancelStart`
(D1), so any failure caused by the cancellation observes it. D2's
normalization in `startBackend` turns that rule into error identity:
every start error returned while stopping satisfies
`errors.Is(err, errRunnerStopping)`, so each site below may test either
`c.r.stopping.Load()` or the sentinel. A genuine,
unrelated failure that coincides with shutdown is re-evaluated by the
successor's fresh start, which is safe.

Sites (exactly these; each keeps its current behavior when not stopping):

1. `canKick()` (`runner_conv_input.go:453`): add
   `if c.proc == nil && c.r.stopping.Load() { return false }` beside the
   `publicationReady` gate (`:454`). No new processless start is admitted
   after `BeginShutdown`. A live process keeps its current turn-taking
   behavior; its holder outlives the daemon via `letGo`
   (`runner_events_process.go:402-421`).
2. `startProcessOnce()` (`runner_process.go:95`): return `errRunnerStopping`
   first when stopping. This covers every other `startProcess` caller
   (compaction, idle nudge, ACP recovery) without launching.
   `restartProcess()` (`runner_recovery.go:378-389`) needs its own guard:
   it calls `c.requestStop("")` before `startProcess`, so the
   `startProcessOnce` pre-check would refuse only after a live process was
   already stopped. Return `errRunnerStopping` at the top of
   `restartProcess` when `c.r.stopping.Load()` and the backend is
   non-durable, beside the existing `durableStopping` check and before
   `execNotBound` / `requestStop`. This keeps live holders for `letGo`
   across every `restartProcess` caller: the MCP-broken restart
   (`runner_recovery.go:366`), `auth_refresh.go:97` / `:186`, and
   `Runner.Restart` (`runner_operations.go:491`).
3. `kickInput()` pre-drain start (`runner_conv_input.go:651-672`): on any
   `startProcess` error while `c.r.stopping.Load()`, run `c.flushRecord()`
   and `return`. Do not set `lastErr` or `wakeRefused`, do not
   `settleTurn`, and do not notify. The input was never drained: it is
   still a held entry in `c.inbox` on disk (`wsinbox.Send`,
   `runner_operations.go:320`), and drain happens only after a successful
   start (`:679-712`).
4. `prepareDrainedInput()` (`runner_queued_inbox.go:170-212`): on any
   `startProcess` error while stopping, persist the drained queue exactly
   as the `rotationPending` branch does (`:175-183`):
   `c.update(func(rec *Record) { rec.Queued = queue; rec.Drained, rec.Voided = c.drained, c.voided })`,
   then set `c.checkedOrphanClaims` when `orphanClaims` is non-empty and
   `return false` with no `settleTurn`. A `setStatus`-only retention (the
   `errExecNotBound` branch, `:186-193`) is **not** enough here: `wsinbox.Drain`
   already moved the entries to `drained/` (`wsinbox/inbox_drain.go:147-192`),
   so only `Record.Queued` carries them across the swap.
5. The send-failure retry (`runner_conv_input.go:1015-1029`): when stopping,
   keep the already persisted queue (`rec.Queued = queue` at `:888`, written
   before the send) and `return` without `settleTurn(TurnFailed, ...)`,
   instead of taking the `sendRetried` / `TurnFailed` branch.
6. Existing "hold, do not fail" sentinel sets: add
   `errors.Is(err, errRunnerStopping)` to the post-compaction resume guard
   (`compaction.go:1312`). Without it, the resume is cleared and the
   pending compaction continuation is lost across the swap. Also add it to
   `isNonFallbackStartError` (`account_slots.go:236`), so shutdown never
   triggers an account-slot fallback (`trySlot2aSwitch` falling through to
   the 2b rotation, `account_slot_failover.go:205-211`). Both rely on D2's
   normalization to catch a handshake cancelled mid-flight.

Rejected: **`errors.Is(err, context.Canceled)` classification.** Half 2
can surface as `p.exited` or the MCP-connect timeout (above).

### D4: Successor recovery uses existing paths; no new store field

- **Unread held prompt (site 3).** The successor loads the record with
  `HolderID == ""` and `TurnOpen == false`, so `c.interrupted()`
  (`runner_conv.go:805`, `spawn.go:525-528`) is a no-op. `refreshHeld()` at
  load (`runner_conversation.go:285`, `runner_conv_state.go:27-57`) counts
  the held entry into `c.held`. Then `holdersScanned` runs for every
  processless conversation: `c.kick()` when published, otherwise
  `hasPendingKick()` (`c.held > 0`) → `deferKickIfUnpublished()` →
  `kickAfterServing()` → `signalInbox()` (`runner_startup.go:604-614`,
  `:439-455`). That path requires `Options.Holders != nil`, which the
  daemon always sets (`cmd/ws-mcp/dashboard.go:428`). The startup barrier's
  own kick deliberately stays lazy for held-only sends
  (`runner_startup.go:333-341`). This ticket does not change that rule.
- **Drained queue (site 4).** `startConv` signals the inbox when
  `len(rec.Queued) > 0` (`runner_conversation.go:483-487`), and
  `hasPendingKick` covers it too.
- **Turn-open state.** `TurnOpen` / `TurnStartedAt` / `TurnStartSeq` are set
  only in the post-send record update (`runner_conv_input.go:1081-1099`,
  `rec.TurnOpen, rec.HeldTurn = true, nil` at `:1098`) or by process
  events (`runner_events.go:601/718/740`). Neither `Spawn` → `spawned` →
  `r.send` (`spawn.go:260-271`) nor `sendAdmitted` sets them, so a child
  deferred before its first send is never treated as a lost mid-turn.
- **Credentials.** The MCP token is revoked on the failed start
  (`runner_process.go:532`); `MCPToken/MCPURL/MCPEnv/MCPHolder` are cleared
  via `forgetMCP()` when `recordHolder` ran. The successor's `startWorker`
  issues a fresh token (`!attach` branch, `runner_process.go:364`).

Rejected: **a persisted "deferred-by-shutdown" marker.** Every recovery
input above is already durable (the held inbox file, `Record.Queued`), so
a marker would add a store field (a cross-version surface) with nothing
to carry.

### D5: Keep `agyMCPConnectWait = 10 * time.Second`; no transient retry in this ticket

- Raising `agyMCPConnectWait` lengthens the Half 1 stall: the loop holds
  `r.wg.Wait()` and therefore `d.lock.Unlock()` for the whole wait. It
  cannot recover Half 2 either, because a refused connect to a closed
  listener never succeeds within any wait.
- No bounded 1-attempt retry for an `mcpConnect` timeout or a startup exit
  outside shutdown. The source shows no non-swap transient here: AGY 1.5.10
  connects its MCP servers before answering `session/new`, so the wait
  covers only route lag (`agy.go:143-148`). Outside shutdown a timeout or
  exit is a genuine refusal, such as a bad token or a harness that cannot
  reach the route, and a retry would double the start latency and mask it.
  During shutdown a retry would only dial the closed listener again. A
  retry needs its own evidence of a non-swap transient and its own ticket.

### D6: Verification is host-neutral (`(3909)=a`)

Verification commands use `ws/exec.locked` without a machine-specific
`profile`, or reference runtime-discovered profiles via
`ws/config.get(key: "exec.lock_profiles")`. No host alias appears in this
ticket, its tests or its commit messages.

## Compatibility

**T0 transparent (patch allowed).** No MCP tool, argument, hello field,
tracker event, config key or manifest field changes. `AgentShutdownHost`
is an in-process Go interface inside one binary.

- **New outgoing daemon, old successor.** The outgoing daemon leaves either
  an undrained held inbox entry (site 3) or `Record.Queued` with
  `Drained/Voided` (site 4). An old successor reads both through
  pre-existing code: `Record.Queued` is a shipped field
  (`wsagent/record.go:183-187`), and its startup signal
  (`runner_conversation.go:483-487`) and held-inbox scan kick
  (`runner_startup.go:604-614`) predate this change. The same write
  already happens today on the `rotationPending` branch
  (`runner_queued_inbox.go:175-183`, landed in `cc8284c420`).
- **Old outgoing daemon, new successor.** The outgoing daemon keeps today's
  behavior (the `TurnFailed` it may settle); the successor reads its
  records unchanged.
- No store shape, schema version or field semantics change, and nothing
  is written that an old reader would misread.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `ai-docs/manuals/shipped-surface-boundary.md` (all of
  `agents-plugin-tool/`): the new `errRunnerStopping` text can reach
  `lastErr` / logs that agents read. Keep it project-neutral and free of
  ticket stems, owner decisions and internal history.
- `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`):
  the tier is recorded in `## Compatibility`. Release re-confirms it
  against the landed diff; any added `Record` field would require a new
  directional grading.
- `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): `BeginShutdown`
  is an atomic store plus a context cancel, with no lock, file I/O or
  goroutine. The `canKick` / `startProcessOnce` checks are atomic loads on
  the hot kick path. The deferral writes at most one record update, and
  only on the shutdown path. Site 3 adds no write beyond `flushRecord`'s
  dirty-only persist.
- `ai-docs/manuals/testing.md` (`agents-plugin-tool/`):
  - Unified wait criteria: positive waits use `wstestutil.Wait` /
    `WaitSignal` / `WaitContext` / `WaitDeadline`. Do not add
    `time.Sleep`, `time.After`, raw timers, `time.Now().Add` deadline loops,
    non-browser `context.WithTimeout`, or positive-budget `WaitFor` /
    `Deadline`.
  - "Promptly, not after 10 s" is proven causally. The fake backend's
    `Start` blocks only on `<-ctx.Done()` and has no timeout of its own, so
    a return means cancellation. The ticket asserts no elapsed time, and no
    `//go:build timing` test is needed.
  - Negative checks ("no `TurnFailed` settled") use a causal barrier,
    such as `Close` returned and the record re-read from disk, or an inline
    `// testwait:allow-negative <reason>`.
  - `TestTestwaitRatchet` must pass with no new baseline rows.
  - `TestWindowsTestStaticGuards` must pass: no POSIX `Mode().Perm()`
    assertions without a Windows guard, no `runtime.GOROOT()` without the
    `exec.LookPath("go")` fallback, and no node requirement outside
    `//go:build browser`.
  - Every new test runs alone under `-run`.
- Durable (Werk) start contexts are not touched (D2). Durable admission
  stays governed by `durableStopping` / `admitDurableTransition`.
- Out of scope, untouched: ACP dead-session recovery settling an
  already-open turn during shutdown (`runner_acp_recovery.go:105-160`). That
  turn is `TurnOpen` with a dead process, which is not an unstarted turn.
  Also out of scope: the holder-detach path for live processes (`letGo`),
  and the lazy startup-barrier rule for held-only sends.
- Cross-ticket: `261214-refactor-retire-turn-done-report-contract-and-unify-mail`
  (ready) replaces `settleTurn` / `TurnDone` reports with child turn-end
  auto-mail. The two do not conflict in behavior: a deferral must post
  nothing to the parent in either model. Whichever lands second restates
  sites 3–5 as "no settle and no turn-end auto-mail" and asserts the
  parent-visible outcome of Verification 1 and 6 in the landed model.

## Prior Art

- `StartForPublication` / `deferKickIfUnpublished` / `kickAfterServing`
  (`runner_startup.go:128-144`, `:417-455`; `runner_conv_input.go:490-503`).
  This is the same "processless start waits for a daemon lifecycle edge"
  gate that `canKick` already applies via `publicationReady()`. Its
  store-then-recheck race fix is `93d89db38e`, with test
  `TestKickStoreThenRecheckPreventsMissedWakeupOnServingClose` in
  `startup_publication_test.go`.
- `rotationPending` retention in `prepareDrainedInput` (`cc8284c420`) is
  the exact persistence shape site 4 copies.
- `TestExecUnboundAfterDrainPreservesInput`
  (`wsagent/queued_exec_drain_test.go:13-56`) drives `prepareDrainedInput`
  directly after a real `drainUnconfirmedInbox`. It is the harness for the
  site 4 test.
- `startFailBackend` (`wsagent/worker_rejoin_test.go:617-627`) is the
  wrapper pattern for a backend whose `Start` is controlled by the test.
- `TestAgyLeadRefusesAStartWithoutWSTools` (`agy_lead_test.go:534`) is the
  existing `agyMCPConnectWait` override pattern. Do not copy its shortened
  wait: the new tests prove cancellation, not a shorter timeout.
- `errDurableStopping` / `FenceDurableStarts` (`durable_close.go`) are the
  precedent for a lifecycle sentinel that callers treat as "hold, do not
  fail".
- `261127-bug-ws-daemon-swap-child-env-and-detached-misreport`: the
  earlier swap-time child lifecycle fix.

## Prior Decisions

- 04593eed (2026-12-14, commit): "T0 in-memory runtime hold/delivery ordering fix with zero on-disk/MCP/wire schema changes." — bearing: supports
- 261214-feat-harness-reauth-process-refresh (2026-12-14, commit): "Sample slotCredGen(rec.Backend, spec.AccountSlotID) right before c.startBackend(spec) on direct starts (!attach) and install startCredGen atomically with c.proc under c.setStatus" — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "clearing compactHardIssued alone on CompactFailed and before-start exits caused compactIdle() to immediately restage on a still-fresh above-hard usage sample" — bearing: constrains
- 1ded75f8 (2026-12-13, commit): "6c02da2f1c made Hub.Close wait for in-flight admissions before close(done)/cancel and client close, so a stalled Reserve/Spawn RPC delayed daemon shutdown by its 30s call timeout." — bearing: supports
- 294ca28e (2026-12-13, commit): "Shutdown timings are captured at the existing branch boundaries and read only after the existing WaitGroup join, preserving execution order, lock lifetimes, drain timeouts, and join semantics." — bearing: constrains
- 261211-feat-claude-native-session-import (2026-12-12, commit): "Lock the cancellation/create-session boundary, clean staging before terminal publication, cancel/join workers on daemon shutdown." — bearing: supports
- cc8284c4 (2026-12-02, commit): "T0: no wire or persisted schema changes. runner_queued_inbox.go:182 retains existing QueuedInput data under the conversation mutex... Keep zero added runtime file-operation paths" — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Preserved all lock hierarchies (wmu -> mu, inputMu -> mu, regMu leaf-only), atomic mirrors, and lock/trap comments verbatim alongside moved symbols." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/{agent_sessions.go,daemon_runtime.go} and internal/wsagent/{runner.go,runner_startup.go,runner_conversation.go,runner_create.go,runner_process.go,runner_conv_input.go,runner_queued_inbox.go,compaction.go,account_slots.go,durable_close.go}, plus tests |
| scope.surface | cross-module | wsdashboard.AgentShutdownHost optional interface implemented by wsagent.(*Runner).BeginShutdown |
| scope.new_public_symbol | yes | wsdashboard.AgentShutdownHost, wsagent.(*Runner).BeginShutdown |
| scope.new_type_contract | yes | AgentShutdownHost optional AgentHost interface in wsdashboard/agent_sessions.go |
| scope.test_surface | existing | new deterministic tests in internal/wsagent/ and internal/wsdashboard/, extending queued_exec_drain_test.go and daemon_test.go patterns |
| complexity.reuse_points | confirmed | AgentStartupHost/AgentEndpointHost pattern in agent_sessions.go:50-67; errDurableStopping in durable_close.go:13; rotationPending write in runner_queued_inbox.go:175-183; TestExecUnboundAfterDrainPreservesInput in queued_exec_drain_test.go:13-56 |
| complexity.side_effect_risk | moderate | touches daemon shutdown ordering, Runner start cancellation context, and inbox/queued-input deferral across 12 files |
| risk.correctness | moderate | concurrency ordering between BeginShutdown, startBackend, canKick, prepareDrainedInput, and successor recovery; Claude Start ignores ctx |
| risk.fit | moderate | must preserve durable WerkBackend lifetime and existing rotationPending, errExecNotBound, and errDurableStopping branches across startProcess callers |
| risk.test | moderate | needs deterministic blocking fake backend, causal HTTP shutdown ordering check, disk re-read verification, and -race across wsagent and wsdashboard under unified wait rules |
| risk.security_or_contract | moderate | must preserve clearWorkerRejoin, revokeToken, forgetMCP, and HolderID/HostPID cleanup on cancelled start, plus T0 compatibility with old successors |

## Phases

### Phase 1: BeginShutdown cancellation and swap deferral

Implement D1–D4 in `wsdashboard/agent_sessions.go`,
`wsdashboard/daemon_runtime.go`, `wsagent/runner.go`,
`wsagent/runner_startup.go` (`NewRunner` context),
`wsagent/runner_conversation.go` (`BeginShutdown`, `Close` prelude),
`wsagent/runner_create.go`, `wsagent/runner_process.go`,
`wsagent/runner_recovery.go` (`restartProcess` guard),
`wsagent/runner_conv_input.go`, `wsagent/runner_queued_inbox.go`,
`wsagent/compaction.go`, `wsagent/account_slots.go`,
`wsagent/durable_close.go` (sentinel placement), and new tests. Before
editing, map every `AgentHost` fake, every implementer of the new
interface, and every reader of the changed sentinel sets.

#### Verification

Deterministic tests: a fake backend whose `Start` signals entry and then
blocks on `<-ctx.Done()`, returning `ctx.Err()`. All waits follow the
`## Constraints` testing rules.

1. **`BeginShutdown` cancels an in-flight start (Half 2).** Spawn a child
   on the blocking backend and `WaitSignal` for `Start` entry. Call
   `runner.BeginShutdown()` and `WaitSignal` for `Start` returning
   `context.Canceled`; no timeout fires, since the fake has none. Then, from
   the conversation, assert:
   - no `TurnFailed` was settled (the parent got no report, and
     `rec.LastTurn` is unchanged);
   - `lastErr` is empty;
   - `rec.TurnOpen == false`;
   - `rec.HolderID == ""`, `rec.HostPID == 0` and `rec.MCPToken == ""`;
   - the token was revoked;
   - the prompt is still one held entry (`wsinbox.Held(c.inbox)`).
   A second kick after `BeginShutdown` never reaches `Start` (`canKick`
   gate, counted by the fake).
2. **`Close` alone cancels (Half 1).** Same setup without `BeginShutdown`:
   `runner.Close()` returns (`WaitSignal` on a done channel) after the
   fake observes cancellation. This proves `r.wg.Wait()` is not held for a
   handshake timeout. Same record assertions as test 1.
3. **Daemon ordering.** A `wsdashboard` test with a fake `AgentHost`
   implementing `AgentShutdownHost` records the call order. `BeginShutdown`
   must precede the HTTP shutdown, observed causally: for example, a
   request held open in a handler still sees `BeginShutdown` already
   called, or the order is recorded from the `Shutdown` hook. `Close` must
   come after both. A fake host without the interface keeps working
   unchanged.
4. **`prepareDrainedInput` persists across swap.** Using the
   `TestExecUnboundAfterDrainPreservesInput` harness shape: drain one entry,
   mark the runner stopping, and make `startProcess` fail. Assert
   `prepareDrainedInput` returns `false`, settles nothing, and the record
   **persisted on disk** (re-read through the runner store, not memory)
   holds `Queued` with the text plus matching `Drained` / `Voided`.
5. **Send-failure branch while stopping** keeps `rec.Queued` and settles no
   `TurnFailed`.
6. **Successor recovery end to end.** After test 1's shutdown, open a new
   runner on the same directory with `Options.Holders` set and start it via
   `StartForPublication` with a `serving` channel. Assert no start before
   `close(serving)`. Then close `serving` and assert the child launches on
   a normal (non-blocking) backend, drains the held prompt, and completes
   its turn. The parent receives exactly one `TurnDone` report and no
   `TurnFailed`. Repeat for the site 4 `Record.Queued` variant.
7. **Durable start is not cancelled.** A durable (Werk-fake) start in
   flight across `BeginShutdown` is not handed `startCtx`: its loop context
   is not cancelled by `BeginShutdown`.
8. **Site 6 guards see a mid-handshake cancellation.** With the runner
   stopping and a backend `Start` that returned `context.Canceled` (not the
   pre-check sentinel), assert `errors.Is(err, errRunnerStopping)` on the
   `startBackend` result. Then assert: the post-compaction resume path
   (`compaction.go` `postCompact`) keeps `compactResume` and
   `rec.PendingCompaction` intact, and `isNonFallbackStartError` returns
   true so no account-slot fallback is taken.
9. **Restart after `BeginShutdown` keeps a live process.** With a live
   non-durable process, call `runner.BeginShutdown()` and then trigger
   `restartProcess` (via `Runner.Restart` on a lead, or the MCP-broken
   restart path). Assert it returns `errRunnerStopping`, the fake process
   received no stop request, `c.proc` is unchanged, and `lastErr` is empty.

Commands (host-neutral, D6):

- Narrow loop: `go test ./internal/wsagent/ -run '<NewTestNames>' -count=1`
  and the `wsdashboard` ordering test.
- Before handoff, run under `ws/exec.locked`:
  - `go test -race -count=1 ./internal/wsagent/ ./internal/wsdashboard/ -timeout 40m`
    (shutdown ordering is a concurrency change, so `-race` over both
    packages is required);
  - `go test ./internal/... -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' -count=1`;
  - `GOOS=windows go vet ./...` from `agents-plugin-tool/`.
- Record warning counts. Any new warning is resolved, not baselined.

### Result (c42fa7622f) - 2026-12-15

Landed in 80f23ab35b..c42fa7622f on `impl/develop/slimy-duly-patio`.

- `49f833a0bc` adds the spine (D1/D2). It adds the `wsdashboard.AgentShutdownHost` interface; `Daemon.Close` calls it right after `close(d.stop)`, before any teardown and before the HTTP drain. It adds `Runner.BeginShutdown`, which sets `stopping` before calling `cancelStart`, and `Close` calls `BeginShutdown` first. `NewRunner` creates `startCtx`/`cancelStart`, and both are nil-guarded for test runners built as struct literals. It adds the `errRunnerStopping` sentinel in `durable_close.go`. In `startBackend`:
  - Non-durable starts check `stopping` before they begin and use `startCtx`.
  - Durable starts keep `context.Background()`. So does any backend that implements `durableStarter`: `WerkBackend.Start` calls `startLoop`, which stores the context as the loop's lifetime.
  - A non-durable start error while stopping is normalized to `errRunnerStopping: <err>`. It is not categorized as `ErrLaunchFailed`, because a shutdown deferral is not a launch failure.
- `814e33b2d3` implements D3 sites 1–6. Deviations:
  - Site 2: the `startProcessOnce` guard applies to non-durable backends only. Durable start callers (`resumeDurableTurn`, durable compaction start) tolerate only `errDurableStopping`, and durable admission stays under `durableStopping`.
  - Site 5: the send-failure branch writes `Queued` plus `Drained`/`Voided` itself while stopping. The pre-send write covers only `len(recs) > 0` and leaves out `Drained`/`Voided`, so a queue that existed only in memory would have been lost. `lastErr` keeps the real send error.
- `b189af04e1` follows the intent of site 6: the slot2a→2b fallback on send failure is skipped while stopping, so the slot rotation cannot commit while its restart is refused.
- `3ba2ba1764`, `51ea3e44a1` and `c42fa7622f` add the tests:
  - Items 1, 2, 6 and 7 are in `wsagent/shutdown_start_cancel_test.go`.
  - Items 4, 5, 8 and 9 are in `wsagent/shutdown_defer_sites_test.go`.
  - Item 3 is in `wsdashboard/daemon_shutdown_order_test.go`.
- D2 mapping re-verified: AGY, Codex and Pi-RPC use the start context only for the pre-start `ctx.Err()` check and the `open` handshake. Claude ignores it. No `Start` keeps the context or passes it to a goroutine.

Verification:
- The new tests pass individually, and pass 15/15 and 21/21 under `-race -count=3` with no data race.
- `TestTestwaitRatchet|TestWindowsTestStaticGuards` over `./internal/...` passes.
- `GOOS=windows go vet ./...` is clean, with 0 warnings.
- `go test -race -count=1 ./internal/wsagent/ ./internal/wsdashboard/ -timeout 40m` failed only in tests this change does not touch:
  - wsdashboard: `TestCompanionDirectorPublishes` and `TestCompanionBrainActivityStaleUpdatesNeverResurrectAfterClearHandoffOrABA` hit the `loadLockProfiles` data race already tracked by `261215-fix-wsdashboard-test-post-start-config-race`.
  - wsdashboard: `TestProxyHTTPBodyLimitsAndShapes` hit a client timeout under load and passes with `-race -count=2` when run alone.
  - wsagent: `TestKeepAwakeSettingChangesApplyToLiveTurns`, `TestDeleteIdleWorktreeParkedChild` and `TestAgyStallCutoffLateDeliveredToolCompletionNeverCuts` failed under full-suite load and pass with `-race -count=3` when run alone.
  - wsagent: `TestPooledSummaryActionIODelta` fails deterministically on develop as well. It hardcodes the I/O site `wsagent/record.go:530`, which `f4eb5f859b` moved to `:532`, and this branch does not touch `record.go`.

Out of scope, left as follow-ups:
- A rotation that was already pending before `BeginShutdown` and completes with an error while stopping still settles `TurnFailed`: the `afterRotation` callback in `holdPendingProcessStart` and the `deferCompactRotation` callback. New rotations cannot start once stopping is set.
- Recovery of an open turn after its native session goes missing (`native_session_recovery.go`). It is the same class as the ACP dead-session recovery that the ticket already excludes.
