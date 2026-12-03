---
title: "파이프 소비자(exec·lead·worker)를 Go Core 멀티플렉스 홀더로 전환하고 레거시 Python 홀더는 영구 드레인 전용으로 유지 (Child C)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
related:
  261202-feat-ws-go-multiplexed-core-holder: "prerequisite: Child B Core service, client, discovery and ensure (done)"
  261201-bug-ws-terminal-holder-reap-on-exit: "Child A legacy lifecycle invariants that the drain-only path must keep"
  261122-feat-werkschaft-tray-notifications-full-quit: "full quit /shutdown/all must stop Go Core children too"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d8e63c500098a025
sage-review-completeness-reviewed: d8e63c500098a025
completed: 2026-12-02
---

# Pipe consumers onto the Go Core holder (Child C)

## Background

Child B (`.done/261202-feat-ws-go-multiplexed-core-holder`) shipped the Go
Core multiplexed holder (`ws-mcp holder serve --kind=core`, package
`internal/wsholdergo/`) with no production consumer. Every hosted `lead`,
`agent-worker` and `ws/exec` job still launches its own Python `holder.py`
process. Child C switches those three pipe consumers to the Core holder and
turns the legacy Python manager into a drain-only path for holders that are
already running. PTY consumers (`terminal`, `pi-login`) stay on Python until
Child D.

Paths below are relative to `agents-plugin-tool/` unless they start with
`ai-docs/`. Source evidence was read on 2026-12-02 at `3b8c90c82`.

Current consumer seams:

- Lead and worker: `internal/wsagent/holder.go`. `HolderHost` (`:25-40`)
  is implemented by `ManagerHost{*wsholder.Manager}`.
  `holderChild.start` (`:217-262`) calls `LaunchWith` with
  `RingBytes: leadRingBytes` (32 MiB), `RingCeilingBytes` 1 GiB (`:112-115`),
  `RingSkip` and `RingPulse`, then `Spawn` with `HTTP2Capture`.
  The event switch (`:346-401`) consumes `output`, `gap` and `exit` records and
  the audit channel events.
  Backend inputs: `claude.go:666` (`claudeRingSkip`) and
  `agy.go:168-176,285-289` (`agyRingSkip`, `agyRingPulse`, the `FrameTrace`
  `http2Capture`).
- Exec: `internal/execjob/hosted.go` (one holder per job, `:18-23`) through
  the `HostedHolders` interface (`hosted_types.go:193-205`).
  It uses ring constants `hostedHolderRing` = 1 MiB and
  `hostedHolderRingCeiling` = 66 MiB + 64 (`hosted_types.go:268-289`).
  Those values guarantee that the last 1 MiB of raw output reaches the daemon.
  `endFromExitCopy` (`hosted.go:456-494`) reads the per-job
  `exec-exits/<job>.json` exit copy.
- Daemon wiring: `cmd/ws-mcp/dashboard.go:809-819` builds one
  `wsholder.Manager` (`Dir: holders/`, `AuditChannel: true`) with
  `OnExit: execLink.onExit(persistHolderExit(dir))`.
  `dashboard.go:334` hands that manager to the dashboard.
  `dashboard_runner.go:89` wraps it in `wsagent.ManagerHost`, and
  `exec_hosted.go:58-80` wraps it in `execjob.HolderManager`.
  `holder_exit.go:14-70` writes a lead exit into the hosted registration row.
  It skips the exit when a newer lead holder for the same `reply_id` exists.
- Dashboard: `internal/wsdashboard/holders.go` `HolderHost` (`:37-43`: `Run`,
  `Close`, `List`, `Stop`, `StopAllFenced`).
  The `/holders/<id>/stop` route accepts only `wsholder.ValidID` ids
  (`:164`, pattern `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, `wsholder/holder.go:94-97`).
  `daemon_http.go:213-294` (`handleShutdownAll`) uses `StopAllFenced`
  (`daemon_http.go#L246`).
  `assets/dashboard-holders.js:492-493` renders the `js.hd.unsafe` badge from
  `Info.RestartSafe`.

Core v1 gaps relative to these consumers (`internal/wsholdergo/types.go:185-196`):

- `SpawnSpec` has no `ring_skip`, `ring_pulse` or `http2_capture` fields.
- No audit channel and no `capture_note` operation exist.
- `Status` has no child start time, and `ExitStatus` has no stop time.
- There is no ring-ceiling concept: each output record costs its length
  plus 256 bytes against `ring_bytes` (`child.go:325-355`).
- Child ids are `<holder id>:<n>` (`server.go:347`), and the `:` fails
  `wsholder.ValidID`.

## Decisions

### 1. One dual-source holder host; Python becomes drain-only for pipe kinds

Add a daemon-side `holderhub`-style adapter. The name is decided at
implementation. It implements the three existing interfaces:
`wsagent.HolderHost` (plus the optional `AuditAttach`, `HolderCaptureNoter`
and `HolderStopRequester`, `internal/wsagent/holder.go:69-99,264-318`),
`execjob.HostedHolders`, and `wsdashboard.HolderHost`. Without
`HolderStopRequester`, `requestHolderStop` falls back to the waiting `Stop`,
and a daemon shutdown would wait out each child's exit. Consumers keep their
current call shapes. The adapter routes each request by holder id:

- **Legacy ids** (`wsholder.ValidID`, directories under `holders/`) go to the
  unchanged `wsholder.Manager`. That manager keeps `Scan`, `Run`, attach,
  replay, `Stop`, `OnExit`, `CaptureNote` and the audit channel for
  already-running Python holders, permanently.
- **Core ids** (Decision 4) go to a `wsholdergo.Manager` plus one `Client`
  per discovered Core generation.

Every `LaunchWith` that reaches the adapter, from the agent runner or from
Hosted exec, goes to Core and never launches Python. The routing does not use
a list of session kinds. Core accepts only `kind: lead|worker|exec`
(`internal/wsholdergo/child.go:51-53`), so the adapter maps the session's
`kind` explicitly:
- `lead` → `lead`;
- `exec` → `exec`;
- every other runner session kind → `worker`. That covers `agent-worker`,
  the retained `pi-worker` name (`internal/wsagent/holder.go:107-108`), and
  future runner-hosted kinds such as the planned `ws-card` holder of
  `261115-feat-ws-whiteboard-agent-card`.

The original session JSON is kept unchanged in `session`. Terminal and pi-login
launches keep calling the legacy manager directly through the dashboard's own
`TerminalHost.Launch(session)` (Child D; commit `1482a4b86`). The legacy `holders/` scan stays
enabled, so an upgraded daemon still reattaches, replays, stops and reports the
exit of every Python lead, worker or exec holder started by an older daemon.

`LaunchWith` maps to `Manager.Ensure` + `Client.Reserve`. The adapter retains
the `LaunchSpec`. `Spawn` maps to `Client.Spawn` with that spec. Go requires a
complete environment (`types.go:182-191`). Legacy `Env == nil` meant the
holder inherited the daemon's environment (`wsholder/client.go:138-144`), so
the adapter passes the daemon's `os.Environ()` in that case, normalized first:
- On Windows, `os.Environ()` can contain hidden per-drive entries whose key
  starts with `=` (for example `=C:=C:\...`). Core's `normalizeSpec` rejects
  any entry with an empty key (`child.go:76-80`), so the adapter drops those
  entries. Without that, every `Env == nil` spawn on such a daemon would fail.
- On Windows, Core upper-cases keys and rejects duplicates (`child.go:82-88`).
  The adapter therefore de-duplicates case-insensitively there, with the last
  entry winning, which matches `os/exec` environment de-duplication.
- An empty `Cwd` (legacy `omitempty`) becomes the daemon's working directory,
  because Core requires an absolute `cwd` (`child.go:65-67`).
- The adapter also refuses a spawn before admission when its argv and env
  exceed Core's 256 KiB launch cap (`child.go:92-94`), or when its session
  JSON exceeds 16 KiB (`:95-96`). The error names the cap.

Signal names
(`ExitStatus.Signal` string) map to the legacy `*int` for consumers that
format `signal %d`; an unmapped name becomes the exit reason text.

Rejected:
- Rewriting each consumer against `wsholdergo` directly: three call sites
  would duplicate the routing, and every runner path would change at once.
- Keeping Python spawning for any pipe kind: this contradicts the epic's
  Completion Criteria.

### 2. Additive Core v1 parity extension, feature-gated

Extend protocol v1 additively; do not bump the version.

- `spawn` gains these optional fields:
  - `ring_skip` and `ring_pulse`: lead/worker output-line filters with the
    legacy semantics (`holder.py` docstring, ring-skip `:152-154`).
  - `http2_capture {path,max_bytes}`: the legacy stderr filter and capture
    file (`wsholder/client.go:158-170`).
  - `coalesce: true`: exec-kind output record coalescing ((2012)=c,
    Decision 5); refused for `lead` and `worker`.
- A new `capture_note {child_id, text}` operation.
- `status` and `list` gain `started_at`, and `exit` gains `stopped_at`
  (RFC3339Nano UTC, holder clock).
- A per-child audit channel carries the legacy v1 audit fields (`At`,
  `Anchor`, `Index`, `Next`, `Through`, `Sent`, `Dropped`, `Final`,
  `LostBefore`; `wsholder/client.go:100-136`). It is delivered as
  `audit`/`audit_fence` events naming `child_id`, so
  `internal/wsagent` audit capture keeps working. Keep the legacy
  negotiation rule (`798e456fb`): the channel exists only for a child spawned
  with `ring_skip`, so capture never enables fence waits for other children.
- The hello frame gains a `features` array listing exactly the additions
  above.

Old v1 Core generations ignore unknown request fields: `request.UnmarshalJSON`
is non-strict (`protocol.go`). Before admission, the client must therefore
refuse a spawn that sets a feature absent from that endpoint's hello. New spawns
always go to the daemon's own generation (Child B Decision 9), which advertises
every feature, so the refusal only guards a misrouted call. New fields enter
the spawn digest (`child.go:49-128`), so duplicate-ID retry semantics are
unchanged. Consumers ignore unknown event ops. Child B's frozen golden v1
fixtures stay byte-valid; add new fixtures for the extended frames.

Rejected:
- Protocol v2: older Core generations would need a second adapter for no
  incompatible change.
- Dropping `RingSkip`, `RingPulse` or `HTTP2Capture`: lead and worker
  replay and the Antigravity frame trace would regress.
- Daemon-side filtering: skipped lines would still consume the holder ring
  while the daemon is away.

### 3. Exit durability before `ack`

The adapter acks a Core child (`Client.Ack`) only after that exit has been
durably handled. Every Core exit, live or found at reconnect as exited and not
yet acked, runs the existing `OnExit` chain with a synthesized
`wsholder.Descriptor` and `wsholder.Exit`:

- `Descriptor`: mapped id, `Session`, `StartedAt` from `started_at`.
- `Exit`: code, signal, reason and `StoppedAt` from `stopped_at`.

The chain is `execLink.onExit` → `Hosted.HolderGone` for exec, or
`persistHolderExit` for leads. Lead and worker runner exits also reach the
runner sink first. `persistHolderExit`'s "newer lead holder" check also
considers live Core children of the same `reply_id`. It uses the adapter's
in-memory listing, not a directory read.

Core exec jobs get no `exec-exits/<job>.json` copy. The holder retains an
unacked exit for 24 h (`--unconsumed-grace`), which replaces the copy's
crash window. A failed durable write leaves the child unacked, and the next
reconnect or listing retries it.

Rejected:
- Acking on receipt: a daemon crash would lose the result.
- Writing a per-child exit file: this violates `performance.md` and epic
  Non-Scope.

### 4. Dashboard-safe Core child ids

Expose a Core child as `gc-<holder id 32 hex>-<allocation n>`, for example
`gc-4d06cdd59f3a106e799558e428fdf30e-17`. That is at most 64 characters, so it
satisfies `wsholder.ValidID`. It avoids `.`, which the `durable.` prefix
reserves (`holders.go:62`), and cannot collide with legacy ids, which Python
derives differently. The adapter maps this id to `(record, Core child_id)`
both ways. The mapped id is what runner metadata, `HostedJobRow.HolderID` and
`/holders` store and show.

Rejected:
- Widening `ValidID`: that would touch the frozen legacy client and the HTTP
  route contract.
- Exposing the raw `<id>:<n>`.

### 5. Ring sizing on Core

Core has no ceiling concept, so the sizes are chosen per kind:

- Lead and worker: `ring_bytes` = 32 MiB, the existing `leadRingBytes`.
  The 1 GiB legacy ceiling is dropped. Child B Decision 6 rejected copying it
  without an aggregate cap, and the 256 MiB aggregate default applies.
- Exec: (2012)=c (owner, 2026-12-02, relayed by the lead). Every exec spawn
  sets `coalesce: true` and `ring_bytes` = 2 MiB (`hostedHolderRing` + 1 MiB).
  Core then keeps the full 1 MiB raw-output tail without reopening Child B
  Decision 6's caps.

Coalescing contract (Core, exec kind only):
- **When to merge.** A new output chunk is merged into the ring's newest
  record only if all of the following hold:
  - the newest record is an `output` record of the same stream;
  - no attachment has been sent it yet, meaning it is at or beyond the
    current attachment's delivery cursor, or the child has no attachment;
  - the merged data stays within 64 KiB.
- **Otherwise** the chunk becomes a new record as today. A connected,
  keeping-up daemon therefore still receives per-chunk records live. Records
  coalesce only while the daemon is absent or lagging, which is exactly the
  window the legacy transient ceiling covered.
- **Field semantics of a merged record:**
  - It keeps its `seq`, `stream_offset` and `combined_offset`. Offsets stay
    contiguous because only the newest same-stream record merges.
  - `data` is the concatenation of the merged chunks.
  - `partial` is the last chunk's value.
  - The ring cost is recomputed as `len(data) + 256`.
  - Totals, gap and exit semantics are unchanged.
  - A 64 KiB record stays far below the 1 MiB frame limit after base64.
- **Sizing proof.** The newest 1 MiB of raw output then spans at most
  ⌈1 MiB / 64 KiB⌉ + 1 = 17 coalesced records, plus one straddling record of
  at most 64 KiB and the exit record. That costs at most
  1 MiB + 64 KiB + 18 × 256 B ≈ 1.07 MiB, well inside 2 MiB, and holds
  regardless of line length.
- **Residual bound.** The proof assumes output arrives in same-stream runs:
  each stream switch starts a new record. Under strict per-chunk alternation
  between stdout and stderr, the record count is the switch count. The
  retained tail then degrades toward `2 MiB / (chunk + 256)` per record, the
  same per-record bound as without coalescing. Merging across streams would
  break `combined_offset` contiguity, which the exec consumer's `AppendAt`
  relies on. This pattern is accepted as a rare pathological case; real
  output interleaves in runs. Any gap is still reported explicitly.
- **Consumer side.** The exec consumer appends by absolute offset and ignores
  `partial` (`internal/execjob/hosted.go:589-593`), so multi-line records are
  safe for it. `lead` and `worker` never coalesce, because
  `internal/wsagent/holder.go:361-396` treats each non-partial record as one
  line.

Rejected:
- (a) A relaxed 4 MiB exec ring: the full tail survives a daemon absence only
  when lines average at least about 85 B.
- (b) About 257 MiB per job and a matching aggregate cap: this reopens Child B
  Decision 6, with a standing memory cost.

Facts behind the choice:
- The legacy guarantee is that the last `hostedJobBytes` (1 MiB) of raw
  output always reaches the daemon on a healthy attach. It uses a 1 MiB base
  ring plus a transient ceiling of 66 MiB + 64, sized for holder.py's +64 B
  per record. Sent records are reclaimed to the base ring at once
  (`internal/execjob/hosted_types.go:266-289`).
- Core charges +256 B per record (`child.go:343`) and has no ceiling or
  sent-record reclaim. A ring keeps its records for the child's whole life
  plus the unacked window.
- A one-byte-line flood therefore needs about 1 MiB × 257 ≈ 257 MiB of
  `ring_bytes` to keep a 1 MiB raw tail. That exceeds Core's 256 MiB aggregate
  default (`types.go:99`). With `ring_bytes` = 66 MiB, it keeps only about
  263 KiB.
- `ring_bytes` is an on-demand per-child cap, not an admission reservation.
  Both caps count retained bytes (`ring.go:54-76`), so a burst of concurrent
  exec jobs is admitted regardless of the sum of their caps.
- Under aggregate pressure, `trimOutputLocked` evicts across children:
  exited rings first (acked before unacked, least recently attached first),
  then the oldest live output.

A gap that reaches the daemon is still handled by the existing `gap` paths.

### 6. Restart-unsafe Core holders are accepted and shown ((2003)=a)

Restart-unsafe Core holders follow (2003)=a (owner, 2026-12-02, relayed by
the lead in the Child C task; not recorded elsewhere in `ai-docs`). When Windows Job breakaway is
denied (`ERROR_ACCESS_DENIED`), Child B's fallback publishes
`restart_safe: false` (Edition `1632bdc2f`). Child C still uses that holder
and does not fall back to Python. The adapter's `List` sets
`Info.RestartSafe` from `Record.IsRestartSafe()` for each Core child, so
`/holders` and the existing `js.hd.unsafe` badge and its title show the
condition. The title text already describes the cause accurately. No i18n
change is needed.

Lifetime contract, recorded for operators:
- Closing the enclosing host or parent Job ends both a job-lifetime daemon
  and its restart-unsafe holders.
- Daemon-only restarts and reloads preserve those holders for re-attachment.

### 7. Startup census, lazy ensure, reconnect

At daemon start, the adapter runs one `Manager.Discover` census with no
ensure. It attaches every authenticated supported Core generation, lists its
children, and hands the runner and Hosted reconcilers a merged listing. A Core
child whose session no daemon row owns is swept by the existing orphan paths
(`runner_startup.go:527-595`, `hosted.go:389-425`). Those paths stop the
child, persist the exit and ack it.

`Manager.Ensure` runs lazily on the first Core spawn, so a daemon with no pipe
work starts no holder.

`Client.Events()` holds only 32 frames, and overflow closes the connection
(`client.go`). Each client therefore gets one dedicated demux goroutine. It
only routes events to per-child bounded queues, which the existing sinks
drain.

A lost transport triggers a redial, `Manager.Ensure` or `Recover`. The adapter
then re-attaches every tracked child from its last delivered `seq + 1`. Older
Core generations stay attached until their children finish and are acked
(Child B Decision 9). `Close` detaches only.

### 8. Full quit and `/holders` across both sources

- `List` merges the legacy `Listing` with the Core inventories. `Incomplete`
  is set when either census is incomplete, or when a discovered Core record
  could not be authenticated or listed.
- Each Core row: `Info.PID` is the Core child's own PID while it runs and 0
  after it exits, and `Child.PID` is the child PID. The shared Core holder
  PID is never a row's `Info.PID`.
  - Otherwise `/holders/metrics` would sample the whole holder subtree once
    per row (`holders_metrics.go:100-151`).
  - The desktop full-quit count would also count exited Core children as
    running, since it treats `pid > 0` as running.
- `Stop(id)` routes by id.
- `StopAllFenced` must keep the full-quit contract of `261122` that
  `handleShutdownAll` (`daemon_http.go:213-294`) relies on:
  - launches stay fenced until the caller releases the fence;
  - each stopped holder's exit is persisted through `OnExit`;
  - a partial stop (409) releases the fence and the daemon keeps serving;
  - the daemon closes only when no holder process remains.

  Core `Client.Shutdown` alone breaks this contract.
  - It enters `draining` irreversibly (`server.go:464-491`; `reserve`
    refuses at `:337-338`). After a partial stop, `Manager.Ensure` returns
    `ErrHolderDraining` (`ensure.go:296-300`), and every pipe launch fails.
  - It retires the holder once children are reaped, whether or not their
    exits were acked (`server.go:535-552`).

  The adapter's `StopAllFenced` therefore does the following:
  1. Sets its own Core launch fence together with the legacy manager's
     fence, so a Core `LaunchWith` returns the same stopping error.
  2. Runs the legacy `StopAllFenced` unchanged.
  3. Calls `Client.Stop` on every live Core child of every attached
     generation, waits for each exit, persists it through Decision 3, and
     acks it.
  4. Calls `Client.Shutdown` on a generation only when it has no live or
     unacked child left.

  Results:
  - A Core child that did not stop, and every child of a discovered Core
    record the adapter could not authenticate or list, becomes a `remaining`
    entry under its mapped id (or the record id). This matches legacy
    `survivors()` (`wsholder/manager_stop.go:196-228`).
  - A generation with no live child whose holder process still runs is
    also a `remaining` entry under its record id. This covers a failed
    `Shutdown` (`cleanup_failed`, `server.go:550-552`) and exits left
    unacked because their persist failed. Full quit never reports success
    while a Core holder process remains.
  - On a partial result, the adapter leaves every Core holder accepting.
    The returned release function lifts both fences.
- Ordinary `/shutdown` only detaches. Core children survive the daemon, as
  legacy children do today ((2085)/(2089) in `261122`).

### 9. Compatibility tier

`release-compatibility.md` (`:53-66`) sets the tier per direction.

**Upgrade/forward: T0.**
- New code writes only `holders-go/` records. Child B Decision 1: old
  daemons read and write only `holders/` (`wsholder/holder.go:29-32,99-112`,
  `manager_scan.go:44-59`).
- New code reads `holders/` through the unchanged legacy manager. Running
  Python holders are drained with no rewrite.
- `HostedJobRow.HolderID` and the runner's holder id fields keep their types.
  A Core mapped id is just another string value.
- The protocol additions are optional fields and ops, gated by hello
  `features` (Decision 2).
- No MCP tool, argument, hello or config manifest changes.

**Same-root downgrade to a pre-C daemon: disclosed owner exception
(2009)=a** (owner, 2026-12-02, relayed by the lead).
An older daemon cannot see `holders-go/`:
- It treats an unlisted Core-hosted lead or worker as `processGone`
  (`internal/wsagent/runner_reattach.go:174-180`). It relaunches the
  conversation on demand while the original Core child keeps running
  orphaned until its own exit or idle grace.
- It marks a running Core-hosted exec row lost: with no exit copy and a
  complete listing, `endFromExitCopy` reaches `HostedLost`
  (`internal/execjob/hosted.go:456-494`).
- Its `/shutdown/all` cannot stop Core children.

On re-upgrade, the orphan sweep stops and acks unowned Core children, but exec
rows already marked lost stay lost. No new-code change can make a pre-C
binary see the new namespace.

(2009)=a accepts this residual as a disclosed, patch-safe owner exception to
the epic's "strictly T0 transparent" rule, following the precedents
(1855)=a and (2125)=a in `release-compatibility.md`. The landing documents it
in the release notes and adds an owner-exception entry to
`ai-docs/manuals/release-compatibility.md`. The forward direction stays T0.

Rejected:
- (b) T3 minor-version boundary: the epic rejects compatibility floors that
  require T3.
- (c) A bridge release (Core read, attach and stop first, spawning switched
  one release later): it narrows the window only to downgrades past the
  bridge and costs an extra release cycle.

## Implementation addendum (2026-12-02)

Decision 2 extension approved by the lead in mailbox at 03:35:05 UTC:
Core `stop` accepts optional `request_only: true`, gated by the hello feature
`request_stop`. The holder installs ownership of TERM/grace/KILL before its
acceptance reply, so `HolderStopRequester` can return promptly and the daemon
can close the connection safely. Default synchronous `Stop` is unchanged;
endpoints without the feature fall back to synchronous Stop. This is T0.

### Implementation addendum: approval-delayed reservations (2026-12-02)

The lead approved a T0 clarification to Decisions 1 and 4: `LaunchWith` still
ensures and reserves. Only a server-confirmed `result_expired` on the first
spawn of a never-spawned reservation permits a new reservation. The Hub keeps
the original external `gc` ID as a local alias for the replacement raw ID.
Ambiguous transport failures never allocate another child. This adds no wire
fields or periodic refresh I/O. Output continuation pieces are bounded to half
the existing frame cap so base64 encoding remains deliverable; logical lines
and absolute offsets are preserved across those partial pieces.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
  Diagnostics an agent can see (`exec` lost/stop reasons, holder start
  failures) use generic runtime vocabulary, with no ticket or manual
  references.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
  Record directional tier evidence per Decision 9, and add the (2009)=a
  owner-exception entry for the downgrade residual in the same landing.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
  Add no per-child files:
  - no Go exit copies, descriptors, logs, or liveness polling;
  - discovery stays Type 5 records written once per generation;
  - warm spawn, stdin, output, exit and ack paths do zero holder state-file
    operations, matching the Child B measurement table;
  - `persistHolderExit` must not read `holders-go/` per exit.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
  Use event-driven fixtures and `wstestutil` bounded waits. Add no fixed
  sleeps and no AST timer debt.
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
  Applies only if `dashboard-holders.js` needs a change. The plan reuses the
  existing badge unchanged.
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
  Read it for daemon lifecycle and Level 1 verification. No `internal/mcp/`
  schema or handler change is planned.
- Keep the legacy package `internal/wsholder/` behavior unchanged:
  `holder.py`, the client, manager scan and attach, and Child A's reap
  invariants. Its frozen regression tests keep passing.
  - Isolating the legacy package into a dedicated drain-only module is
    allowed only as a pure move.
  - Child D retires the last Python spawn path, for terminal and pi-login.
- `EphemeralPool`, PTY consumers, the config catalog, the plugin manifest
  and signing are out of scope.

## Prior Decisions

- 261201-epic-ws-go-multiplexed-holder-consolidation (2026-12-01, Cross-Child Decisions): "Permanent legacy drain-only compatibility, owner directive: D retires ONLY spawning new `holder.py`. Preserve daemon reattach/drain client logic for already-running legacy processes permanently ... All A–D remain strictly **T0 transparent**." — bearing: constrains
- 261201-epic-ws-go-multiplexed-holder-consolidation (2026-12-01, Cross-Child Decisions): "(44)=a — sequence: A ships immediately as an independent T0 fix; then B (Core ...), C (pipe consumers), D (PTY consumers and end new Python spawning)." — bearing: supports
- 2a88bb77b (2026-12-02, commit): "Native Windows go test remains explicitly unexecuted pending offline w5090 before Windows readiness or Child C cutover" (Child B landing: production consumers stay Python until Child C; the gate was later cleared by the Edition (1632bdc2f) native Windows pass, 86 tests) — bearing: supports
- 6996d269c (2026-12-02, commit): "261202-feat-ws-go-multiplexed-core-holder: added #### Edition (1632bdc2f) - 2026-12-02" (restart_safe breakaway fallback that Decision 6 builds on) — bearing: supports
- 5beb97f2f (2026-11-22, commit): "Compatibility T0: two additive manifest keys and one optional spawn field read only by the embedded holder." (agy HTTP/2 frame trace; `http2_capture` parity in Decision 2) — bearing: constrains
- 798e456fb (2026-11-22, commit): "Holder negotiates audit only with --ring-skip set; the attach reply carries no audit otherwise, so capture never enables fence waits for non-skipping holders" — bearing: constrains
- e2c3c0353 (2026-11-23, commit): "fix(execjob): an incomplete holder census no longer stores a living job lost" (exec rows stay running until a complete scan; Decisions 7 and 8 `Incomplete` merge) — bearing: constrains
- 70678ab2e (2026-11-13, commit): "Keep optional exit fields in the session registration ... persist before directory cleanup, retrying failed writes." (`holder_exit.go`; Decision 3 ack-after-durable) — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsholdergo/ (types.go, child.go, protocol.go, client.go, server.go), internal/wsagent/holder.go, internal/execjob/hosted*.go, internal/wsdashboard/holders.go, cmd/ws-mcp/dashboard.go, dashboard_runner.go, exec_hosted.go, holder_exit.go, new adapter file |
| scope.surface | cross-module | wsholdergo protocol v1 additions plus three consumer interfaces (wsagent.HolderHost, execjob.HostedHolders, wsdashboard.HolderHost) |
| scope.new_public_symbol | yes | dual-source adapter type, SpawnSpec ring_skip/ring_pulse/http2_capture/coalesce, capture_note op, started_at/stopped_at, hello features |
| scope.new_type_contract | yes | extended wsholdergo.SpawnSpec/Status/ExitStatus (types.go#L185-L220), Core child id mapping gc-<holder id>-<n> |
| scope.test_surface | new-files | existing: internal/wsholdergo/protocol_test.go, internal/wsagent/holder_parents_test.go, internal/wsdashboard/holders_test.go; new golden fixtures and adapter tests required by Phase 1 |
| complexity.reuse_points | confirmed | wsholdergo.Manager.Ensure/Discover/Recover and Client.Reserve/Spawn/Ack/Shutdown (ensure.go, client.go), legacy wsholder.Manager and OnExit chain (read) |
| complexity.side_effect_risk | high | replaces the spawn path of every hosted lead, worker and exec job and changes exit and ack durability and full-quit |
| risk.correctness | high | ack-after-durable ordering, seq+1 reconnect without duplicates, two-source merged listing and id routing |
| risk.fit | moderate | Core v1 lacks ring_skip, audit channel and ceiling, so parity must be added additively to a frozen protocol |
| risk.test | high | race-sensitive reconnect and ack fixtures; native Windows go test required for the touched consumer packages and the restart-unsafe path (Child B's own native pass covers only wsholdergo) |
| risk.security_or_contract | high | cross-version surface with a disclosed downgrade owner exception (2009)=a and the daemon environment passed to Core children |

## Phases

### Phase 1: Core v1 parity extension and the dual-source adapter

Implement Decision 2 in `internal/wsholdergo/`:
- spawn fields `ring_skip`, `ring_pulse`, `http2_capture` and `coalesce`
  (the Decision 5 merge rule);
- the `capture_note` op;
- `started_at` and `stopped_at`;
- the per-child audit channel;
- hello `features`;
- client-side pre-admission feature refusal;
- new golden fixtures, with the old fixtures unchanged.

Port the legacy filter semantics from `holder.py` and keep the Python files
untouched.

Implement the Decision 1/3/4/7/8 adapter with unit and fixture coverage:
- id mapping and routing;
- merged `List`, `Stop` and `StopAllFenced`;
- the event translation to `wsholder.Event`;
- the demux goroutine;
- ack-after-durable ordering and retry;
- the reconnect re-attach from `seq + 1`;
- the startup census;
- restart-safety propagation.

Production wiring stays on the legacy manager in this phase.

### Result (3310cd16) - 2026-12-02

Implemented the additive Core v1 extension and `internal/holderhub.Hub`.
The adapter implements the existing runner, Hosted exec and dashboard
interfaces, preserving legacy id routing and terminal launches. Core kinds,
Windows environment normalization, inherited env, empty cwd, launch caps,
chunked initial input, signal mapping and child-PID metrics are covered by
adapter fixtures. Production-independent Hub fixtures exercise the Phase 1
contract; the later production wiring is recorded in Phase 2.

Core now supports feature negotiation/refusal, line filtering and pulses,
audit events/fences, bounded HTTP/2 capture and notes, timestamps and exec
coalescing. Frozen v1 goldens and Python source remain unchanged. The filter
comparison executes the frozen Python algorithms against scripted read
batches. Raw continuations are capped at 512 KiB to fit the 1 MiB framed
base64 transport; larger logical lines retain contiguous offsets and partial
continuations. This bound replaces the unsafe 1 MiB raw-piece boundary.

Durable exit handling precedes Ack; failed persistence is retried on census
or listing. Close detaches. Reconnect resumes from the last delivered seq + 1.
Full quit fences both sources, stops children, persists/Acks exits and checks
all inventory pages before requesting generation shutdown.

Decisions:
- The lead-approved Decision 2 extension is T0: `request_stop` hello feature
  and optional `request_only: true` on `stop`; holder-owned termination is
  installed before acceptance. The existing synchronous operation and old
  endpoint fallback remain supported.
- The lead-approved Decision 1/4 clarification is T0: an authoritative first
  Spawn `result_expired` permits one replacement reservation behind the same
  external id. Ambiguous transport failures never allocate a new child. No
  periodic reservation refresh I/O was introduced.
- Core generations removed by successful retirement are removed from the
  Hub after a complete discovery. Acked/rejected entries and their workers
  are reclaimed; uncertain spawn outcomes remain available for reconciliation.

Verification (all Go tooling on Linux w5090):
- `exec_banana-identify-tackiness`: full output read, exit 0; focused
  `go test -race -count=1 -timeout=5m ./internal/wsholdergo ./internal/holderhub`
  passed (63.104s / 3.907s). The production matrix also passed (19.629s).
- `exec_single-synopsis-viselike`: final Core/Hub race passed (59.874s /
  3.849s), including large-line delivery, queue-overflow replay boundaries,
  retired-generation cleanup, entry reclamation and delayed reservations.
- Legacy Go race passed (23.833s); frozen Python tests passed: 73 tests,
  2 skipped, 21.607s. No legacy implementation was changed.

Independent lite review: full artifact read from
`C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@439570fb/review-paths/e65d0bac-01-findings.md`.
No Critical findings; all five Important findings were fixed once in
`dec11267`, formatted in `3310cd16`, then verified. Fixes cover oversized
frames, retired-generation ghosts, overflow cursor loss, entry/worker leaks,
and approval-delayed reservations. Additional regressions freeze previously
sent coalesced sequences and assert exact concurrent delivery bytes/offsets.
No re-review was performed, as required by lite allocation.

Unresolved: native Windows execution and the Job-denies-breakaway fixture
remain unexecuted; cross-compilation vet is supporting evidence only.
Minor review observations retained: full quit stops Core children serially;
if a later generation shutdown fails after another succeeded, the earlier
shutdown cannot be reversed. The all-generation preflight prevents child or
persistence failures from initiating shutdown, but is not a transactional
multi-process shutdown protocol.

omitted: native Windows execution; a second review pass (lite policy).

### Phase 2: Production cutover of exec, lead and worker

Wire the adapter in `cmd/ws-mcp/dashboard.go`, `dashboard_runner.go` and
`exec_hosted.go`:
- every adapter `LaunchWith` goes to Core with the Decision 1 kind mapping
  (lead, exec, and every other runner kind as `worker`);
- terminal and pi-login stay legacy;
- `persistHolderExit` and `execLink.onExit` receive Core exits through
  Decision 3;
- the exec exit copy is skipped for Core jobs;
- the ring sizes follow Decision 5;
- the runner reattach, orphan sweep, dead-binding, worker-rejoin and
  exec-lifecycle paths go through the merged listing.

Add the (2009)=a downgrade owner-exception entry to
`ai-docs/manuals/release-compatibility.md` and the release-note disclosure
text (Decision 9). The release note also discloses the exec
strict-alternation tail residual of Decision 5.

Measure the production before/after numbers that Child B deferred to C.

### Result (3310cd16) - 2026-12-02

The production dashboard constructor now installs the dual-source Hub for
Hosted exec and the agent runner. All new pipe launches use Core; terminal
and pi-login remain on the legacy manager. Core exec exits use the retained
Core result rather than `exec-exits/` copies. Lead registration and exec-row
writes complete before Ack. The merged in-memory inventory supplies the
newer-lead guard without per-exit directory reads.

Production fixtures passed through the actual constructor and built Core
image, including authenticated token-bound MCP `exec.run` sync/async and
`exec.write` for lead and worker bindings. Existing real runner audit and
worker replacement fixtures passed too. The matrix covers child kinds/PIDs,
one generation and no Python state/copies, live and disconnected exits,
reattach/replay, two binary hashes, orphan Stop/Ack, legacy drain, HTTP child
stop/metrics, mixed-source full quit with durable rows, and partial 409 with
a subsequent accepting launch. Detached 4 MiB one-byte-line floods retain
more than 1 MiB of contiguous raw tail in the 2 MiB exec ring on a single
stream and with alternating runs of at least 1 KiB. Strict per-line stream
alternation remains the disclosed residual bound of Decision 5.

The (2009)=a owner exception in `release-compatibility.md` and CHANGELOG
names the three pre-C downgrade effects: orphaned lead/worker with on-demand
relaunch, running exec marked lost, and old full quit unable to stop Core.
Re-upgrade orphan cleanup is exercised; a previously lost exec row stays lost.
The release note also describes the strict-alternation tail residual.

Final verification uses checkpoint `3310cd165055974fafbced26cb4a314d37033c46`.
Each remote command ran via `bash D:/sys_lock.sh remote w5090 parallel-run`
with `--sync` inside the slot and the source checkout frozen. Full output was
read before recording results. Commands below run from `agents-plugin-tool/`
with the configured Node/Go PATH and `WS_MCP_NAMESPACE` cleared for Go/CI.

`exec_single-synopsis-viselike` built the frontend (12 bundles) and generated
package assets, then ran:

```bash
env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=10m ./internal/wsholdergo ./internal/holderhub ./internal/wsholder ./internal/execjob ./cmd/ws-mcp
env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=5m -run "Test(FullStop|OrdinaryShutdownLeavesTheHolders|HolderStop|HoldersRoute|HolderMetricsRoute|HolderListing|DaemonRestartReattachesToARunningHolder)" ./internal/wsdashboard
env -u WS_MCP_NAMESPACE go test -tags timing -count=1 -timeout=5m -v -run TestTimingProductionHolderConsumers ./cmd/ws-mcp
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
python3 -m unittest discover -s internal/wsholder/tests
```

Results: Core 59.874s, Hub 3.849s, legacy 23.833s, execjob 57.350s,
cmd/ws-mcp 313.646s, targeted dashboard 7.871s: all race passes. Timing
passed in 20.280s; Windows cross-vet passed; Python passed 73 tests with
2 skipped in 21.607s. The combined job exited 126 only when invoking the
non-executable synced smoke shell script directly. No Go/test failure
occurred. Invoking the script through Bash resolved this host file-mode issue.

`exec_garter-lego-blip` then passed (exit 0):

```bash
env -u WS_MCP_NAMESPACE bash scripts/smoke-ws-mcp.sh ..
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh lite all
git diff --check
```

Smoke reported runtime `0.54.3-dev`. CI inventory verified full and lite
partitions of 62 packages (60 default plus 2 long), zero gaps/duplicates.
All default lite packages passed, including dashboard 54.911s, wsagent
173.190s and MCP 148.192s. The earlier unchanged wsagent full race pass
(362.605s) is retained. The lead approved excluding the unrelated pre-existing
full dashboard race failures; holder/full-stop race coverage ran above.

Production performance evidence (Linux w5090, final checkpoint):

The opt-in timing fixture compares identical 64-child synchronous Hosted
bursts through the legacy manager before and production Hub after, then
measures lead/worker actions and restart separately. A stdlib Python ctypes
helper observes Linux `IN_ALL_EVENTS` recursively in `holders/`,
`holders-go/` and `exec-exits/`. No strace was available; no packages were
installed. The lead approved this supporting method at 05:27:20 UTC.

| 64-child burst metric | Legacy before | Production Hub after |
|---|---:|---:|
| Holder processes spawned | 64 | 1 Core |
| Wall-clock total (ms) | 17563.203 | 225.594 |
| Mean per child (ms) | 274.425 | 3.525 |
| Per-child p95 (ms) | 311.258 | 2.928 |
| Observed peak dirs / files | 3 / 4 | 1 / 3 |
| Observed final dirs / files | 2 / 0 | 1 / 3 |
| IN_CREATE | 321 | 4 |
| IN_OPEN | 895 | 9 |
| IN_MODIFY | 447 | 1 |
| IN_CLOSE_WRITE | 447 | 3 |
| IN_CLOSE_NOWRITE | 448 | 5 |
| IN_MOVED_FROM | 191 | 1 |
| IN_MOVED_TO | 191 | 1 |
| IN_DELETE | 320 | 0 |
| Total observed VFS events | 3774 | 37 |

Per-action observed VFS classes (both lead and worker share each row):

| Source / action | Create | Open | Modify | Close write | Close no-write | Move from | Move to | Delete | Total |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Legacy spawn | 3 | 5 | 3 | 3 | 2 | 1 | 1 | 0 | 20 |
| Legacy output | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| Legacy exit + ack | 1 | 8 | 3 | 3 | 5 | 1 | 1 | 4 | 32 |
| Legacy restart | 0 | 7 | 0 | 0 | 7 | 0 | 0 | 0 | 28 |
| Warm Core spawn / output / exit + ack | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |
| Core restart | 0 | 3 | 0 | 0 | 3 | 0 | 0 | 0 | 11 |

Total includes additional IN_ALL_EVENTS classes, including access and
attribute events, so it need not equal the sum of the eight named columns.

| Action latency (ms) | Legacy before | Production Hub after |
|---|---:|---:|
| Lead spawn | 64.350 | 12.766 |
| Lead output | 10.652 | 10.411 |
| Lead exit + ack | 204.684 | 0.915 |
| Worker spawn | 113.655 | 14.476 |
| Worker output | 10.529 | 10.459 |
| Worker exit + ack | 204.632 | 0.821 |
| Daemon restart | 20.193 | 20.810 |

Cold Core launcher observation: directory restriction 1, lock/watch-ready 2,
service start 1, canonicalize 1, mkdir 1, open-lock 2, read-dir 2 and
read-record 2. Warm lead/worker launcher operations were an empty map;
corresponding kernel-observed state-tree events were zero. Restart discovers
retained state and is measured separately from warm child operations.

Scope: these are observed kernel events, not syscall counts. Inotify does
not observe stat or negative-ENOENT lookups, SQLite, executable loading or
application files outside the scoped trees. Events can coalesce and new
subdirectory watches have an installation race; peak/final footprint is the
observed event model. The output timing includes the fixture's synchronization
cost. These Linux results support the process/state-touch reduction and do
not establish a native Windows or heavy-AV speedup.


Unresolved: native Windows tests of touched consumers, the Job that denies
breakaway and heavy-AV measurements require a Windows host. No Windows
readiness or AV speedup is claimed. Minor full-quit sequencing limitations
are recorded in Phase 1. Independent lite review and all five Important
fixes are also recorded there; no unresolved Important/Critical review finding.

Integration check: `git merge-tree --write-tree develop HEAD` against
`develop` at `6e7110d6d` found one content conflict in
`cmd/ws-mcp/dashboard_runner.go`; the other touched integration paths
auto-merged. No merge was performed; integration belongs to the lead.

omitted: native Windows/AV execution; unrelated full dashboard race rerun
(lead-approved scope); review re-run (lite allocation). The temporary raw
failure dump and formatting scratch directories were removed.

## Verification

These commands are implementation acceptance, not results of authoring this
ticket. Run from `agents-plugin-tool/` with `WS_MCP_NAMESPACE` cleared, after
`node frontend/build.mjs --install` and
`python3 scripts/generate-package-assets.py`.

```bash
env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=15m ./internal/wsholdergo ./internal/wsholder ./internal/wsagent ./internal/execjob ./internal/wsdashboard ./cmd/ws-mcp
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh lite all
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
python3 -m unittest discover -s internal/wsholder/tests
scripts/smoke-ws-mcp.sh ..
git diff --check
```

Phase mapping: Phase 1 is done when the Parity row passes, along with the
adapter-level fixture parts of Exit durability, Daemon restart and Dashboard,
run against the adapter with no production wiring. Phase 2 is done when every
row passes on the wired daemon, including Cutover, Legacy drain, Downgrade,
Windows and the performance measurement.

| Scenario | Required evidence |
|---|---|
| Parity | A Core lead or worker fixture with `ring_skip`/`ring_pulse` produces the same delivered lines, pulses and replay as the legacy holder for the same input. An `http2_capture` fixture writes only allowlisted framer lines up to `max_bytes`. `capture_note` lands in the capture. The audit events reach `audit_capture` with legacy field semantics. A spawn using a feature against a fixture endpoint without it fails pre-admission. Old golden v1 fixtures still pass. A `coalesce: true` fixture merges only same-stream chunks not yet delivered, up to 64 KiB, keeping seq and offsets contiguous and `partial` from the last chunk; a stream switch or a delivery starts a new record. |
| Cutover | `ws/exec` sync and async, hosted lead and worker start on Core: one Core PID, zero Python launches, zero `holders/` or `exec-exits/` files created. Output offsets and exit codes match the legacy behavior. A one-byte-line flood runs while the daemon is away, once on a single stream and once as alternating stdout and stderr runs of at least 1 KiB of one-byte lines each (runs must average above about 270 B for the 2 MiB budget to hold the tail). After each, the reattached daemon receives the full last 1 MiB of raw output from a 2 MiB exec ring, with correct offsets and no gap inside that window. A fixture of strict per-line stream alternation documents the residual bound stated in Decision 5. A connected daemon still receives per-chunk records. An `agent-worker` session spawns as Core `worker`. An `Env == nil` spawn on Windows with `=C:`-style entries succeeds. |
| Exit durability | Inject a failed registration or exec row write: the child stays unacked and is persisted and acked on the next reconnect. A daemon killed between the exit and the persist recovers the exit from Core. Ack is never observed before the durable write. |
| Daemon restart | A daemon restart with live Core lead, worker and exec children reattaches, resumes from `seq + 1` without duplicate lines, and completes each exit once. Include exits while disconnected, plus a second Core generation (a different binary hash) draining beside the new one. |
| Legacy drain | Python lead, worker and exec holders started by a pre-C daemon are reattached, replayed, stopped and their exits persisted by the new daemon. The Child A reap tests and frozen legacy tests pass. |
| Dashboard | `/holders` lists legacy and Core children with mapped ids. `/holders/<gc-id>/stop` stops only that child. `/shutdown/all` stops both sources. Each stopped Core child's exit is persisted (lead `HostExit*` row fields, exec row ended) before its ack. A partial failure (an injected unstoppable Core child, or an unauthenticated Core record) returns 409 with Core `remaining`, keeps the Core holder accepting, and a lead, worker or exec launch after fence release succeeds. Launches during the fence are refused. `/holders/metrics` samples one Core child per row. A `restart_safe:false` Core record shows the `js.hd.unsafe` badge. |
| Downgrade | Fixture evidence that a re-upgraded daemon's orphan sweep stops and acks Core children no row owns. The (2009)=a entry exists in `release-compatibility.md` and names exactly the three residual effects of Decision 9. |
| Windows | A native Windows `go test` run of the touched packages is required to claim Windows behavior. Otherwise record it under `unresolved:`. Include the restart-unsafe path under a Job that denies breakaway. |

Performance: measure scoped file operations and latency per action for
exec sync bursts (≥ 64), lead and worker spawn, output, exit and ack, and
daemon restart. Compare Python-per-child (before) with Core (after), and
label each source separately. Use a Windows host with heavy AV for the
primary claim; if that host is unavailable, record the gap and make no AV
speedup claim.

## Verification history (2026-12-02)

The initial broad remote acceptance stopped at checkpoint `6b4f7de8`.
The lead diagnosed and authorized a resumed run at 05:04:18 UTC. The
corrections in `6c84270c` preserve final-fence parity, update the tiny-ring
fixture for line splitting, use a real Core image in dashboard fixtures,
bound unpublished bootstrap failure, and isolate the native descendant
fixture from the remote supervisor's Linux subreaper. Production process-group
cleanup semantics remain unchanged.

The earlier full dashboard failures were confirmed by the lead to predate
this change; final acceptance uses holder/full-stop dashboard tests and
retains the prior unchanged wsagent race pass. The temporary raw failed-run
dump was removed after diagnosis. Exact final commands and results are recorded in the phase Results above.
Both phases completed with the explicit Windows gaps and minor limitations
recorded there.

Native Windows tests, the Job-denies-breakaway scenario, and heavy-AV
performance measurements remain unexecuted. No Windows readiness or AV
speedup is claimed.


## Resolution (2026-12-02)

Both phases completed and independently reviewed with lite allocation. All five Important findings fixed once and verified on w5090; final scoped race, CI lite/inventory, cross-Windows vet, Python holder tests, smoke and production performance checks passed. Native Windows/Job-denies-breakaway/heavy-AV evidence remains explicitly unexecuted, with no Windows/AV readiness claim. Retain impl/develop/utter-hasty-roman for lead integration; merge-tree reports one dashboard_runner.go conflict.
