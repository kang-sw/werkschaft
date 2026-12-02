---
title: "Go 멀티플렉스 Core 홀더 서비스 및 디스커버리 (Child B)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
related:
  261201-bug-ws-terminal-holder-reap-on-exit: "Child A landed; preserve its legacy lifecycle invariants"
  261117-feat-ws-single-session-holder: "superseded Python consolidation; retain coexistence and memory-ring design inputs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 02bd9b42c55bee85
sage-review-design-reviewed: 02bd9b42c55bee85
completed: 2026-12-02
---

# Go multiplexed Core holder service and discovery (Child B)

## Background

Deliver the complete Go Core holder infrastructure accepted by the parent
epic: one independent TCP server owns multiple `lead`, `worker`, and `exec`
pipe children across daemon replacement. Child A is already in `.done/`.
Child C will switch the existing pipe consumers to this service; Child D will
implement the separate PTY holder and migrate `terminal` and `pi-login`.
This child can be exercised through its Go client and real CLI integration
fixtures, without changing which holder production consumers select today.

Source evidence below was read at `b2c01d71d` on 2026-12-02. Go/Python paths
are relative to `agents-plugin-tool/`. Line citations establish existing
behavior; the contracts in Decisions specify the new implementation.

- `cmd/ws-mcp/main.go:20-60` dispatches lifecycle entrypoints before falling
  through to hosted CLI. The holder must be another lifecycle entrypoint,
  independent of dashboard startup and its parent-death watcher.
- `internal/wsholder/holder.go:29-32,55-112` defines the legacy `holders/`
  namespace and descriptor reader; `manager_scan.go:39-59,101-145` enumerates
  only that directory. `manager_launch.go:100-165` stages Python and creates
  a directory/interpreter/listener for each child, polling its descriptor.
- `internal/wsagent/holder.go:23-66,217-260` identifies the future lead/worker
  adapter seam. `internal/execjob/hosted.go:18-23,68-76` and
  `hosted_launch.go:194-208` identify the future exec adapter seam, including
  the existing per-job exit-copy contract. These consumers stay on Python in B.
- Child A Result (`3e8d9fd30`) preserves final-output-before-exit ordering,
  off-reader single-flight reap, running-shell survival, and in-memory exited
  views. Its unchanged legacy manager serializes Stop under `opMu`.
  `internal/wsholder/manager.go:266-281` closes connections without killing
  children; `manager_scan.go:182-215` synthesizes a missing exit at most once
  for previously attached dead holders, never during Close.

## Decisions

### 1. Strict T0 isolation and permanent legacy drain

Use `<cache>/holders-go/`, where `<cache>` is the existing dashboard state
root shared by daemons on this machine, with its own loopback endpoint and
`ws-holder-go` hello identity. Never put Go records under `holders/` or use
the daemon HTTP/MCP listener. Keep the existing Python spawn, descriptor,
attach, stop and scan behavior unchanged in B. Permanent legacy v1 drain
across arbitrary future version jumps is the epic's contract; its eventual
isolated drain module belongs to C/D, not to a legacy removal in B.

Directional T0 proof obligation: old daemons read/write only `holders/`
(`holder.go:29-32,99-112`; `manager_scan.go:44-59`; Python writer
`holder.py:1396-1425`), so neither their scan nor their cleanup reaches
`holders-go/`. New code writes only the new namespace and reads the old
namespace through the unchanged legacy client. Reopening the new daemon
discovers the Go records and reattaches while the legacy scan still drains
Python holders. No old data is rewritten and no overwritten data requires
reconstruction. B changes neither MCP arguments/hello nor the legacy holder
protocol gate (`holder.go:55-64`). The Go protocol starts at its own version
1; that number is unrelated to Python's version 1.

Rejected: shared descriptors or protocol-number-only separation (old scan
could act on them), a compatibility floor, forced replacement, a minor bump,
T3 refusal, or N/N-1-only retention of the Python drain client. The epic's
permanent support requirement supersedes today's limited N/N-1 gate.

### 2. One executable, a Core service now, a reserved PTY service later

Add `ws-mcp holder serve --kind=core|pty --cache-dir=<absolute-path>`.
Both `--kind` and `--cache-dir` are required (`--cache-dir` must be non-empty
and an absolute path; omitting it or passing a relative path is a usage error
rather than implicitly targeting a default live cache). `core` runs the
service; `pty` is recognized but exits with status 2 and a clear
`PTY holder is not implemented` diagnostic before creating files, binding
sockets, or spawning anything. Missing/unknown kind, missing/relative
`--cache-dir`, unknown flags and unexpected positional arguments are usage
errors. Support `--idle-grace=<duration>` (default `10m`, positive),
`--unconsumed-grace=<duration>` (default `24h`, positive; when explicitly set
must be `>= --idle-grace`; when omitted defaults to `max(24h, idle_grace)`),
and `--help`; validate everything before side effects. Child D can add PTY
execution without changing this grammar. Diagnostics go to stderr; startup
readiness uses a private bootstrap channel, not stdout polling or the daemon
endpoint. The holder does not instantiate an MCP server, start a dashboard, or
inherit `serve`'s parent-death behavior, and scrubs daemon-specific variables
(such as `WS_MCP_NAMESPACE`, daemon endpoint tokens, and bootstrap handles)
from its own process environment at startup.

Keep new runtime/client/discovery code in `internal/wsholdergo/` and thin CLI
dispatch in `cmd/ws-mcp/`, with OS-specific files and test helper children.
Use `kind=core` for the holder; `lead|worker|exec` describes each child.
Pipe-only Core rejects PTY modes and terminal kinds before process creation.

Rejected: a separate shipped executable/signing identity, embedding PTY in
Core, or making B a consumer cutover. Rationale: epic decisions (42)-(44),
the lifecycle dispatch seam above, and existing per-child production adapters.

### 3. Immutable generation discovery and authenticated identity

The generation key is `core-v1-<binary_hash>` (full lowercase SHA-256 of the
actual executable bytes, computed once at launcher/service startup, never on
child actions). A process incarnation also has a random 128-bit `id`. Write
`<cache>/holders-go/<generation>.json`, for example:

```json
{
  "schema": 1,
  "id": "4d06cdd59f3a106e799558e428fdf30e",
  "pid": 12345,
  "port": 54321,
  "token": "<64 lowercase hex characters from 32 random bytes>",
  "kind": "core",
  "protocol_version": 1,
  "binary_hash": "<64 lowercase SHA-256 hex characters>",
  "started_at": "2026-12-02T00:00:00.000000000Z",
  "start_ticks": 123456
}
```

`started_at` is RFC3339Nano UTC process creation identity; Linux additionally
requires boot-clock `start_ticks`. Match OS creation identity rather than PID
alone. Other OSes use their process creation time. Restrict the directory and
record to the current user (0700/0600 on Unix, current-user ACL on Windows).
Validate schema, filename/generation agreement, ID/hash/token formats, PID,
port range, kind and protocol before dialing only `127.0.0.1:<port>`.
Unknown optional fields are ignored. The hello echoes ID/kind/version/hash;
authenticated identity must match the record before it enters the index.
Never log or expose tokens in diagnostics or process command lines.

Publish after the listener, ownership lock and in-memory state are ready:
exclusive random temporary file in the same directory, complete JSON write,
close, atomic rename to the final path. A generation record is immutable for
its incarnation: no heartbeat, child list, cursor or per-event rewrite. This
startup-only Type 5 cross-process discovery file and its atomic publication
are explicitly required; they are not a per-child mutable-state file store.

Discovery reads the directory once on client-manager startup and on explicit
recovery of a lost endpoint; retain the index in memory. Never scan from
stdin/stdout/status paths or on a fixed heartbeat. Preserve records with
unknown schemas/protocols, denied reads, failed authentication, or uncertain
process identity. Remove a stale record only under its generation startup
lock and after the owner lock is available and OS identity proves the process
dead or reused; recheck the record's incarnation before removing it. A socket
timeout or wall-clock age alone is not death. Reclaim abandoned temporary
files only off the interactive path under the same lock after ownership is
settled. Never unlink coordination lock files: replacing their inode can
create two lock owners.

Rejected: per-child discovery files, rewriting records on attach, periodic
descriptor repair/polling copied from Python, and killing a PID on token or
version mismatch. Existing evidence for safe identity checks and conservative
cleanup is `internal/wsholder/manager_scan.go:101-145` and
`manager_stop.go` (`sameProcess`); Python atomic publication is
`holder.py:1413-1425`.

### 4. Ensure converges across processes, including interrupted startup

Expose `EnsureCoreHolder(ctx, options)` in the new package; options include
cache root (defaulting to the standard dashboard state root when empty in the
Go API, while the CLI `holder serve` always requires an explicit absolute
`--cache-dir`), executable identity, idle grace and unconsumed grace. It
returns an authenticated Core client/endpoint or an error, never an unverified
PID. Also expose discovery, direct attach, and `Client.Shutdown(ctx, opts)` so
C can reconnect to every older generation and wire full quit (`261122`).
Constructors are side-effect-free; connected reuse is memory/socket-only.

Use two OS advisory locks per generation: `<generation>.start.lock` for
launcher coordination and `<generation>.owner.lock` held by the service for
its lifetime. Unix uses kernel advisory locking; Windows uses `LockFileEx`.
Lock-file existence is not ownership. Hold handles while used, use OS waits
with context cancellation, and do not implement a stat/read/reopen sleep loop.

Cold ensure acquires the startup lock, rereads the generation record once,
and authenticates if a service already owns it. Otherwise launch this same
binary detached with a private bootstrap/readiness pipe. The service must
acquire the owner lock before binding/publishing; a losing service exits
without serving or overwriting a record. Keep the startup lock until readiness
and authenticated connect succeed. Concurrent healthy ensures therefore spawn
exactly one service, and every caller receives its same incarnation/PID.
Serialize in-process cold ensures too; unrelated generations do not block.

Readiness supplies the record over IPC, eliminating descriptor polling.
The service publishes before signaling readiness; bootstrap EOF after
publication does not stop it. If the executable on disk is replaced in-place
between the launcher's startup hash and spawning the child (e.g., an in-place
runtime/AppImage swap), the launched service computes the replacement binary's
hash, acquires that new generation's owner lock, and publishes its new
generation record. When readiness or hello reports a `binary_hash` different
from the caller's expected hash, `EnsureCoreHolder` returns a typed
`ErrBinaryReplaced` (carrying expected and observed hashes/generations),
releases its own startup lock, and leaves the newer service running and
discoverable intact without killing it or removing its record. If a starter
dies, OS lock release lets a new starter inspect the record and owner lock. An
owner still initializing must finish or self-abort within the bounded startup
deadline (20s default); contenders wait/retry connection or owner-lock
notification, not files. Release the startup lock before waiting for owner
release (idle cleanup also needs the startup lock); then reacquire it and
reread the record once before retrying. If it published meanwhile, connect
instead of spawning. If `EnsureCoreHolder` connects to an existing
same-generation service that is in `draining` with remaining children (for
example after a partially failed `shutdown`), it returns a typed
`ErrHolderDraining` naming those remaining `child_id`s rather than waiting
until the caller's deadline. Never kill an authenticated live service to
resolve ensure. Cancellation releases the caller's locks/channels and reaps its failed
startup child; it leaves an already-published service discoverable. Direct
`holder serve` also takes the owner lock, so it cannot bypass singleton
ownership.

Rejected: an in-process mutex alone, O_EXCL lockfiles with stale-age deletion,
unchecked discover-then-spawn, and Python's 50ms descriptor loop
(`internal/wsholder/manager_launch.go:146-165`). Singleton means one serving
Core per cache/kind/protocol/binary generation, not one per session/worktree.
Multiple binary generations are intentional, per Decision 9.

### 5. Multiplexed wire and child-level ownership

Use versioned newline-delimited UTF-8 JSON over loopback TCP with bounded
decoders (1 MiB maximum encoded frame). The holder sends
`{"hello":"ws-holder-go","protocol_version":1,"kind":"core","id":"...","binary_hash":"..."}`.
The first client frame is
`{"op":"auth","request_id":1,"authorization":"Bearer <token>","protocol_version":1}`.
Use constant-time token comparison, a 5s authentication deadline and no state
mutation before authentication. Authenticated peers are trusted local daemon
clients, not end users; tool/session approval remains the daemon's job.

All requests have a connection-local positive `request_id`; replies carry
`request_id`, `ok`, and either `result` or `error:{code,message}`. Child
requests/events carry stable `child_id`; mutating operations additionally
carry the current `attachment_epoch`. Freeze v1 golden wire fixtures.

| Operation/event | Required contract |
|---|---|
| `list` | Bounded/paginated in-memory inventory of child IDs, kinds, opaque session metadata, state, PID, input state and replay bounds; no environment or token disclosure. Discovery/list does not take over children. |
| `reserve` | Returns a holder-issued `child_id` containing this incarnation ID and a monotonically increasing allocation number; reserves a slot for 20s. No OS child starts. Expired or consumed allocations are never issued again. |
| `spawn` | Caller supplies its reserved `child_id`, `kind:lead|worker|exec`, opaque `session` JSON, `argv`, absolute `cwd`, explicit complete `env` (required; omitting `env` fails validation before admission so a child never inherits another daemon's stale service environment; explicit empty `env` runs with an empty environment), optional base64 `input` and `input_eof`, and ring limits. Mode is pipe only. Reply includes status and initial attachment epoch. Validate everything before admission. |
| `attach` | `child_id` plus `from_seq` (0 means earliest retained). Returns status, replay fence (`first_seq`, `next_seq`) and a new epoch; starts ordered replay followed by live delivery. |
| `stdin` | `child_id`, epoch, base64 `data`, `eof`; at most 256 KiB raw bytes per request. Ack reports accepted bytes. EOF is ordered after data and idempotent; later writes fail `input_closed`. |
| `signal`, `stop` | Target only the named child's owned process tree. `signal` names INT/TERM/KILL/HUP/QUIT; unsupported OS signals return a typed refusal. `stop` performs TERM then KILL after a 5s grace and is idempotent. Neither ends the Core service or siblings. |
| `status`, `replay` | Target child; report state, PID, exit code/signal, input_closed, sequence bounds and absolute per-stream/combined byte counts. `replay` resets that attachment's cursor from `from_seq` and replies with its fence before events. |
| `ack` | Target exited `child_id` (no attachment epoch required; idempotent). Marks the child's terminal result consumed by the daemon after durable handling; fails `not_exited` while live/pending and `not_found`/`result_expired` if unknown/evicted. Drops the service from `--unconsumed-grace` back to `--idle-grace` once all terminal results are consumed, and prioritizes acked terminal rings for memory eviction ahead of unacked ones. |
| `shutdown` | Optional bounded `grace_ms` (default 5s). Authenticated service-wide graceful termination (required by `261122` full quit across Windows and Unix). Atomically enters `draining` (blocking new `reserve`/`spawn` with pre-admission `draining`), stops every active owned process tree with bounded grace and 2s output drain, waits/reaps direct children, and replies `{shutting_down, stopped, remaining}`. If `remaining` is empty, removes only this incarnation's discovery record under the startup lock, replies `shutting_down: true`, flushes, closes connections, and exits. If any child cannot be terminated/reaped, stays in `draining` with its record intact (so full-quit retries/discovery still report the surviving holder) and replies `shutting_down: false` with `remaining: [{child_id, error}]`; once the last remaining child is later reaped, the service automatically completes closing (removes its record under the startup lock, closes connections, releases the owner lock, and exits). Concurrent `shutdown` requests join the in-progress shutdown and return its outcome. |
| `output` | `child_id`, epoch, `seq`, `stream:stdout|stderr`, base64 bytes, stream/combined offsets and `partial` for split pipe lines. Byte totals count all read bytes, including evicted output. |
| `exit` | Sequenced once per child after its output readers finish/bounded drain; code or signal, reason, per-stream/combined totals. Retain terminal status independently of output eviction. |
| `gap`, `replay_done`, `detached` | Explicit evicted range `[from_seq,to_seq)`, replay completion through captured `next_seq-1`, or replaced child attachment. Each identifies child and epoch. |

Sequence numbers start at 1 independently for each child. Preserve raw bytes,
stdout/stderr identity and line/partial semantics needed by
`internal/wsagent/holder.go:361-396`. A new daemon can replay the full ring;
an existing client resumes at last delivered sequence + 1 and deduplicates
already delivered records. Replay-to-live transition has no gap or double
application; exit remains recoverable even when all output was evicted.
Prior art: `internal/wsholder/client.go:61-120,138-185,506-575` and
`holder.py:116-155`, including absolute offsets required by exec readers.

Multiple authenticated connections can operate on different children. An
explicit attach replaces only that child's prior writable attachment, bumps
its epoch and fences old connection operations atomically. Already accepted
stdin remains ordered; queued stale-epoch requests fail `detached`. Closing
a client detaches its subscriptions, leaving stdin, children and rings alive.
Ensure/auth/list never take over any child. Client.Close is detach, not Stop.
No holder phones home to a daemon. Child identity is `(holder id, child_id)`;
never route by PID alone or reuse a child ID within an incarnation.

Spawn admission consumes the reservation and increments pending-spawn count
under the service lifecycle lock before OS work. Reservations count as pending
until consumed or their bounded expiry; failed/abandoned reserves cannot keep
an empty service alive indefinitely. Repeating the same ID/spec in that
incarnation returns the existing pending/running/exited result; conflicting
specs return `id_conflict`. A lost reply therefore does not duplicate a child.
`reserve` admission uses the same lifecycle fence as `spawn`; after draining
begins both return pre-admission `draining` without a reservation or process.
Keep bounded live/reserved and terminal-result maps. The allocation high-water
mark identifies any previously allocated ID no longer retained: return
`result_expired` with unknown outcome, never treat it as a fresh spawn. No ID
is reused, even after terminal-result eviction. Compare normalized spawn
digests rather than retaining duplicate environment/spec payloads. Typed client errors
distinguish pre-admission refusal from unknown outcome. After disconnect,
query that same incarnation before retrying; never automatically replay spawn,
stdin or signal against a fresh holder after an uncertain result. The only
automatic cross-incarnation retry is an explicit pre-admission `draining`.

Rejected: one global daemon attach slot (cross-session eviction), unframed
shared pipes, PID routing, blind request retries, inheriting the shared Core
service's environment on `spawn`, and relying solely on OS signals for full
quit. Python's global attach takeover (`holder.py:73-75`) is appropriate only
to its one-child holder.

### 6. Bounded memory and independent backpressure

Keep child state, replay, request deduplication and cursors in memory. Default
output retention is 32 MiB per lead/worker and 4 MiB per exec, allocated on
demand; allow per-child limits up to 1 GiB with a default 256 MiB aggregate
output ceiling and configurable aggregate ceiling. Enforce the lower of child
and global limits; evict oldest output records with explicit gaps. Trim ended
child rings first (acknowledged terminal results before unacknowledged ones,
ordered by least recent attachment), then oldest live output; never kill a
live child or erase its terminal status to meet the byte cap.

Bound each child's queued stdin to 1 MiB; reject overflow before acknowledging
bytes. Bound each connection's unsent frames to 4 MiB and pending calls to
128; retain ring cursors rather than copying an unbounded replay. Slow socket
writers get a 5s write deadline and detach on expiry. Child readers continue
draining into bounded rings regardless of daemon speed. Fair per-child output
scheduling and a reserved control-reply budget keep one noisy child from
blocking sibling status/stop. Callback delivery must not synchronously wait
for replies on its own reader goroutine. Document the scheduler bounds in
tests; no goroutine per buffered record.

Use configurable caps of 4096 live/reserved entries and 4096 retained terminal
results per incarnation; evict oldest terminal entries when their map fills
(preferring acknowledged terminal entries ahead of unacknowledged ones, and
decrementing `unconsumed_exits` if an unacknowledged entry must be evicted),
with their rings. Never evict live/reserved entries to admit another child.
At live/reserved capacity return `capacity` before reservation/spawn, without
recycling IDs or replacing a busy holder. Bound session metadata to 16 KiB per
child, argv/environment to 256 KiB per launch, aggregate metadata to 64 MiB,
and aggregate queued stdin to 16 MiB; refuse excess before admission. The
high-water counter and evictable terminal map let a busy service run repeated
short execs without a lifetime job limit. Service options/CLI limits are startup inputs in B, not new
dashboard config-manifest settings. Invalid limits fail before side effects.

Output persistence is deliberately absent: replay lasts for the live holder,
not across a holder crash/reboot. Lifecycle metadata also stays in memory in
B; C owns translating terminal results into existing daemon stores and calling
`ack` once persisted. Add no per-child descriptor/log/exit-copy files or
SQLite store here. If later work needs durable history it must use Type 1
segmented append deltas with held handles and whole-file retention, never
per-event snapshot replacement. Discovery/coordination are Type 5 cross-process
files, created only at service startup. This follows `performance.md` Storage
Types and the epic's memory ring direction; current exec already keeps output
in memory (`internal/execjob/hosted.go:18-23`).

Rejected: unbounded per-child queues, blocking all readers behind one socket,
output spooling to per-job files, or copying the existing 1 GiB per-worker
ceiling without an aggregate cap (`internal/wsagent/holder.go:110-115`).

### 7. Atomic idle-to-draining handoff

Start an idle timer when `active_children == 0 && pending_spawns == 0`,
including initial startup, using two strictly bounded graces configurable at
service startup:

- `--idle-grace` (default `10m`, matching `wsagent/profile.go:49`
  `DefaultIdleTimeout = 600s`): applies when `unconsumed_exits == 0`. Keeps a
  single empty Core warm across normal interactive `ws/exec` pauses without
  per-command cold-starts (upholding epic `(1960)=a`); only sparse `ws/exec`
  calls spaced more than `10m` apart with no live children cold-start a fresh
  Core, which is the explicitly accepted sparse-exec relaunch threshold.
- `--unconsumed-grace` (default `24h`, matching legacy `holder.py:222`
  `IDLE_EXIT_SECONDS = 24*60*60`): applies when `unconsumed_exits > 0` (at
  least one retained exited child has not yet received `ack`). Preserves final
  output and exit status across daemon crashes, slow upgrades, and ordinary
  `/shutdown` (`261122` `(2085)`) with zero regression from today's 24h
  recovery window. When the last unconsumed exit is `ack`ed while
  `active_children == 0 && pending_spawns == 0`, reset the timer to
  `--idle-grace` from that `ack` so an immediately following spawn does not
  race an expired deadline.

Any admitted `reserve`/`spawn` cancels/resets the timer; active includes
process tree cleanup, output drain and Wait completion, not just root-process
exit. Daemon connections never extend either grace forever (fixing Child A's
connected-exited leak while keeping offline recovery intact). No grace may
terminate a live child. An authenticated `shutdown` bypasses both graces and
enters `draining` immediately.

The timer, `shutdown`, and spawn admission serialize through one lifecycle
state machine: `accepting -> draining -> closed`. At timer expiry recheck the
counts (and unconsumed-exit state) under the same lock as reservation. If
spawn wins, it is counted and must complete or report its launch failure; if
drain wins, refuse `draining` before any child/process allocation. Stop
accepting, remove only this incarnation's record under the startup lock, close
connections, then release the owner lock on exit. Ensure can wait for owner
release and create the next incarnation. Do not wait for a child or blocking
network/file operation while holding the lifecycle mutex. Never answer spawn
success and then discard it on idle exit. Final metadata/output retention ends
at holder exit (after `--unconsumed-grace` or `shutdown`); callers in C consume
and `ack` terminal results into their own daemon layer before expiry.

Rejected: a flat 60s grace (shrinks today's 24h offline exit recovery to 60s
and triggers per-command Core cold-starts under sparse `ws/exec`), Python's
no-attachment idle precondition, a timer that kills the process without
fencing admission, and connection-count-based infinite lifetime. Evidence:
legacy `holder.py:157-159,222`, `wsagent/profile.go:49`, and Child A's
connected-exited leak.

### 8. OS ownership, bounded cleanup and zero zombies

Detach the service from its starter on Unix (`setsid`) and Windows
(`CREATE_NEW_PROCESS_GROUP`, hidden console and breakaway from the starter's
kill-on-close Job). A failure to establish restart-safe Windows ownership
is a startup failure before publication; do not advertise unsafe success.
Scrub daemon-specific environment variables at service startup so the holder
carries no stale caller tokens or namespace bindings. Default stdio handles
must not tie service lifetime to the daemon; close the private readiness
channel after startup. Parent exit and socket EOF are not termination signals.
Prior art: `internal/wsholder/spawn_unix.go` and `spawn_windows.go`; the
legacy restart-unsafe fallback is not copied.

Each Unix child has its own process group so signals cannot reach siblings or
the holder. Each Windows child tree has its own Job Object with
kill-on-close; create suspended with `CREATE_NEW_PROCESS_GROUP`, assign to
the Job before resume, restrict inherited handles and unwind every failure.
Use process/job handles for tree termination and completion, not recursive
subprocess launches of kill/taskkill. Process-group stop covers descendants
still holding pipes after the leader exits. On Linux reap adopted descendants
with a scoped subreaper/central wait owner where needed; coordinate direct
child Wait so no waiter steals another's exit. Unix group cleanup cannot
promise containment of a deliberately escaping setsid child; document that
OS boundary rather than adding a new sandbox contract.

Exactly one waiter owns each process; every launch/error/cancel path joins
its waiters and reader goroutines and closes pipe/process/job/thread handles.
Allow up to 2s for final pipe drain after tree termination; report any forced
cutoff in exit reason and totals. Idle starts only after cleanup. Explicit
service termination via the authenticated v1 `shutdown` operation (all
platforms, including Windows where hidden-console/new-process-group services
cannot receive POSIX TERM) or OS TERM/INT on Unix shares the same `draining`
fence, stops all owned trees with bounded grace, waits/reaps, and removes its
record once no owned child remains (or stays in `draining` with its record
intact and reports `remaining` children on partial failure, finishing cleanup
and exit automatically once the last remaining child is reaped). An uncatchable
Unix SIGKILL is outside graceful cleanup; do not claim it runs a finalizer.
Test PID-reuse guards before any administrative kill. A holder failure must
never be mistaken for a normal child exit or cause a sibling holder to be
killed.

Rejected: daemon-owned child handles, one Job/group shared by all children,
assign-after-resume (descendant escape race), and fire-and-forget Wait.
Existing ordering/Windows precedents are `holder.py:563-615,1854-1873,2027-2084`.

### 9. Upgrade and reconnect coexistence

Discover every supported Go generation and reconnect existing children using
its advertised protocol adapter, independently of which generation takes new
spawns. B ships the v1 adapter and immutable v1 fixtures; future adapters must
retain v1 drain support. Unknown future versions remain indexed as unsupported
without mutation or kill. Do not use the Python N/N-1 gate for Go endpoints.

When executable hash changes, Ensure for the newer executable may start a new
generation even if protocol stays v1; existing clients can still connect to
the older v1 holder and its children. New work selected by the newer caller
goes to its new generation. Hash equality reuses the existing service; hash
inequality never authorizes replacing it. If an in-place binary replacement
occurs between a caller's startup hash and cold-ensure launch, `EnsureCoreHolder`
returns `ErrBinaryReplaced` without killing or deleting the newer generation's
service. Newer generation discovery is not a command to migrate a running
child. Older services continue until their own children finish, their terminal
results are consumed/`ack`ed (or `--unconsumed-grace` expires), and idle exit
(or explicit `shutdown` on full quit) runs. Old binaries ignore unknown records
and must not prune other generations. Upgrade tests must show old and new
endpoints serving concurrently, not just a successful new launch.

On daemon disconnect, preserve child PIDs, stdin openness, output ring and
exit ordering. A fresh client discovers, lists opaque session ownership,
attaches selected children and replays. Manager shutdown detaches only; a
child stop targets only that child. B integration tests model old/new daemon
clients without modifying production daemon wiring. True consumer/store
reattachment and permanent Python drain-module cutover remain C/D work.

Rejected: version/hash mismatch killing active holders, automatic live-child
migration, and requiring a daemon callback. These contradict the epic's
active discovery/coexistence decisions and existing detach behavior in
`internal/wsholder/manager.go:266-281`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
  Agent-visible diagnostics use generic runtime
  vocabulary, without repository ticket/manual dependencies.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
  Classify storage as above; keep hot paths off files and process probes.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
  Use fixture events and injected clocks for admission, cleanup, reattach and
  timeout ordering; use `wstestutil` bounded CI-aware waits. Actual elapsed
  performance measurements require the `timing` build tag. Do not increase
  AST timer debt or hide correctness behind opt-in timing.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
  Record source-backed directional T0 evidence and old/new/reopen fixtures.
- Read `ai-docs/manuals/ws-mcp.md` for lifecycle entrypoints and Level 1
  verification. Its Implementation Conventions row additionally binds any
  edit under `internal/mcp/`; no MCP schema/handler change is planned here.
- Intended implementation files: new `internal/wsholdergo/` service, client,
  discovery/ensure, OS ownership and tests; `cmd/ws-mcp/main.go` plus thin
  holder command/tests. Existing `wsholder/`, `wsagent/holder.go`, and
  `execjob/hosted*.go` are evidence and regression targets, not B's migration
  targets. Preserve Child A's Python lifecycle and terminal UX.
- No frontend, config catalog, plugin manifest/signing pipeline, storage
  migration, EphemeralPool, terminal/pi-login or production consumer switch.
  SignPath enrollment is still in progress and Windows installers currently
  ship unsigned; B retains the same executable packaging identity
  (README.md#L93-L93; SECURITY.md#L74-L80).
- No new files per child. Whole-record atomic discovery publication happens
  once per incarnation; recovery record cleanup stays off interactive paths.
  Existing Python spawn costs remain until C/D; B must not claim an end-user
  exec performance gain from an unused service.

## Prior Decisions

- 261201-bug-ws-terminal-holder-reap-on-exit (2026-12-02, commit 5c5e11d37): "Landed Child A (261201-bug-ws-terminal-holder-reap-on-exit) under epic 261201-epic-ws-go-multiplexed-holder-consolidation: terminal holder reap on exit" — bearing: constrains
- 261201-epic-ws-go-multiplexed-holder-consolidation (2026-12-01, Cross-Child Decisions): "(44)=a — sequence: A ships immediately as an independent T0 fix; then B (Core, separate namespace, race-free ensure, idle exit), C (pipe consumers), D (PTY consumers and end new Python spawning)." — bearing: supports
- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, Decisions (2085) & (2089)): "ordinary `/shutdown` keeps holders running; full quit (`POST /shutdown/all`) stops all holders before the daemon and reports remaining holders on partial failure" — bearing: constrains
- 097f4b55b (2026-12-01, commit): "Waits keep successful paths immediate, scale a five-second maximum by CI=3, reserve 100ms for cleanup and start no goroutines; fake-clock fixtures test failure budgets without real elapsed thresholds." — bearing: constrains
- 90951fb86 (2026-11-22, commit): "Boundaries: manager.go keeps types, New/Run/Close, Client/List/info; manager_scan.go scan/cleanup/attach/event; manager_launch.go python/LaunchSpec/Launch/launch/PruneScripts" — bearing: constrains
- 1482a4b86 (2026-11-12, commit): "HolderHost.Launch(session) became LaunchWith(wsholder.LaunchSpec) so ManagerHost picks it up by embedding; wsdashboard's TerminalHost keeps Launch(session)." — bearing: constrains
- fb3d6ab57 (2026-11-10, commit): "Child exit is a sequenced ring record, so a client that reattaches from its last sequence learns the exit exactly once, the same way it learns output." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | New agents-plugin-tool/internal/wsholdergo/ service/client/discovery/OS files and tests; agents-plugin-tool/cmd/ws-mcp/main.go and command/tests |
| scope.surface | public-interface | New ws-mcp holder serve CLI and versioned loopback protocol; exported internal package API for later consumers |
| scope.new_public_symbol | yes | Decision 4 introduces EnsureCoreHolder(ctx, options), discovery, direct attach, and Client.Shutdown(ctx, opts) |
| scope.new_type_contract | yes | Decisions 3–6 introduce immutable generation records, authenticated v1 frames (including ack and shutdown), attachment epochs, ErrBinaryReplaced, and typed uncertain-outcome errors |
| scope.test_surface | new-files | New internal/wsholdergo tests and CLI integration fixtures; existing internal/wsholder, internal/wsagent and internal/execjob regression packages |
| complexity.reuse_points | confirmed | Read legacy detach/scan/identity, wire offsets, OS launch precedents and adapter seams in internal/wsholder, internal/wsagent/holder.go and internal/execjob/hosted_launch.go; new service remains isolated |
| complexity.side_effect_risk | high | Detached process creation, tree termination, advisory locks and discovery record cleanup across multiple clients/generations |
| risk.correctness | high | Spawn deduplication, epoch fencing, replay ordering, bounded queues and atomic idle admission must survive disconnect and startup races |
| risk.fit | high | New service/client/discovery package and CLI span Unix/Windows ownership with future C/D adapter contracts |
| risk.test | high | New independent-process, race, binary-generation and native Windows acceptance fixtures; Windows AV evidence requires an external host |
| risk.security_or_contract | high | Bearer-token authentication, current-user permissions, process identity checks and permanent T0 legacy coexistence |

## Phases

### Phase 1: Independent Core service with multiplexed pipe clients

Implement the new package, CLI dispatch/validation (requiring `--kind` and
absolute `--cache-dir`, validating `--idle-grace` and `--unconsumed-grace`),
service environment scrubbing, v1 framing/authentication, child
inventory/ownership, idempotent spawn (requiring explicit `env`), stdin/EOF,
signal/stop/status, terminal-result `ack`, service-wide `shutdown` (with
partial-failure `remaining` reporting), ordered output/exit/replay and bounded
memory/backpressure (evicting acked terminal entries ahead of unacked ones).
Deliver real pipe execution for all three Core child kinds in a single process,
including OS groups/Jobs and joined cleanup. Reserve PTY grammar exactly as
Decision 2. Expose test seams for clock, process starter, transport stalls and
lifecycle barriers; do not add production dependencies on test helpers.

Verify direct real-service integration with independent clients and multiple
simultaneous lead/worker/exec fixtures, auth/size/limit/missing-`env` failures,
replay gaps, partial stdin, duplicate/lost spawn replies, `ack` idempotence/errors,
and `shutdown` (clean and partial-failure with concurrent spawn fenced). Verify
targeted stop, final output order, descendants, waiter/handle cleanup, and
hostile slow output consumers while siblings remain operable. Run affected
package tests with `-race`. This phase does not connect production consumers
or add discovery.

### Result (4dacd2bd3) - 2026-12-02

Implemented the isolated Core runtime/client in `internal/wsholdergo/` and
the early `holder serve` CLI dispatch. Checkpoints `b4d9b4c7c`, `0c27f6bbd`,
`32aa73671` and `4dacd2bd3` deliver all three pipe child kinds, frozen v1
framing/authentication, bounded rings/metadata/stdin/control queues, fair
per-child delivery, reservations and normalized spawn deduplication, attachment
epochs, explicit environment/PATH resolution, replay/gaps/terminal retention,
acknowledgement, targeted tree termination and partial shutdown. Constructors
remain side-effect-free; client Close detaches. Production consumers remain
on the unchanged Python implementation.

Retirement is joined before successful shutdown replies; replies flush before
connections close and the external owner handle is released. Failed tree
cleanup retains active ownership and supports later retry/automatic completion.
Unix groups isolate children; Linux adopted-descendant waits are scoped to the
owned group after the single direct waiter. Windows creation uses restricted
inherited handles and suspended creation, Job assignment before resume, and
complete failure unwind. Job accounting is authoritative; completion-port
messages are bounded hints. CLI grammar, grace defaults, PTY refusal and help
are validated before side effects, independently of dashboard/MCP startup.

verification:

- Runtime delegate: `go test -race -count=1 ./internal/wsholdergo` passed
  (9.038s), plus twenty deterministic lifecycle repetitions (4.576s).
- Integrated final-source race run passed `internal/wsholdergo` (37.505s),
  `internal/wsholder` (22.619s), `internal/execjob` (51.608s) and
  `cmd/ws-mcp` (216.592s). The five-package command itself exited 1 because
  two unchanged `wsagent` Codex startup-readiness fixtures missed their marker
  deadlines; Phase 2 records the comparison and follow-up evidence accurately.
- Native Linux arm64 container execution passed both lock wake/cancel cases,
  local descriptor gating, multiplexed 64-exec fixture, explicit environment
  and PATH, targeted stop and root-exit descendant cleanup. This was a static,
  non-race test binary on the OrbStack Linux kernel, using container-local
  temporary files; it was not the full Linux CLI suite.
- `GOOS=windows go vet ./...` exited 0. Portable tests exercise the
  production-shared suspended launch/Job, dropped Job notification, strict
  service breakaway/ownership and overlapped lock cancellation unwind seams.
- `go test -count=1 ./internal/wstestutil/...` passed (3.380s), with no new
  raw sleep/wall-clock timer debt. Python suite: 73 tests, 2 Windows-only
  skips, passed in 15.021s. Legacy Child A source and regression tests remain
  unchanged.
- Fresh independent `code-review-lite` audited all 47 changed files in
  `b86090a8..eb3a3f89`: zero Critical/Important findings. Complete artifact:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/58188228-01-findings.md`.

unresolved:

- Minor review finding: after the direct Unix child is reaped, an empty PGID
  could theoretically be reused under rapid PID wraparound before the final
  group signal/probe (`child.go`, `process_unix.go`, `process_other_unix.go`).
  Recorded without a further implementation pass under the allocated lite
  review policy.
- Native Windows `go test` is UNEXECUTED: office host `w5090` is offline,
  using the explicitly settled fallback (06). Cross-vet and portable mocks
  do not verify native Windows runtime ownership or readiness. Run the native
  host suite before declaring Windows readiness or Child C production cutover.

omitted: native Windows execution and heavy-AV measurements (offline host);
full Linux CLI/race suite (native ownership subset only); deliberate Unix
`setsid` escape containment and SIGKILL finalization (outside the OS contract).
No verified-Windows, AV speedup or production-consumer performance claim.

### Phase 2: Race-free discovery, ensure, idle exit and generation recovery

Depends on Phase 1's working server/client. Implement atomic discovery,
OS identity/permissions, both coordination locks and private readiness,
Ensure cancellation/startup-failure/on-disk-binary-replacement (`ErrBinaryReplaced`)
recovery, active reconnect, dual-grace lifecycle idle fencing (`--idle-grace=10m`,
`--unconsumed-grace=24h`, `ack`-to-idle reset, `shutdown` bypass) and
multi-generation routing. Finish the complete public client/discovery API for
C (including `Client.Shutdown`), with wire/record golden fixtures and API
comments explaining uncertain mutation outcomes and holder/child identity.

Verify independent-process ensure contention and interrupted starter recovery,
deterministic idle-vs-spawn and unconsumed-vs-ack-vs-shutdown race winners,
daemon-client disconnect/reattach across >10m unconsumed retention, old/new
binary coexistence and concurrent binary replacement, conservative stale-record
cleanup, and all file operation budgets below. Run the full applicable Level 1,
cross-Windows, and (when a Windows host is reachable) native Windows
verification per `## Verification`. Record exact results, platform limitations
or unexecuted native Windows host evidence, source-backed T0 matrix and
performance counters. Production selection stays Python throughout; deliver no
partial consumer adapter to demonstrate the new service.

### Result (eb3a3f896) - 2026-12-02

Completed generation discovery/ensure and acceptance in `32aa73671`,
`4dacd2bd3` and `eb3a3f896`. Immutable v1 records, current-user permissions,
OS creation identities, conservative stale cleanup, generation indexing,
typed `ErrBinaryReplaced`/`ErrHolderDraining`, private bootstrap and detached
service ownership are implemented. Constructors remain lazy; cached endpoints
and child operations use memory/socket state. No production consumer cutover,
legacy protocol change, compatibility floor or minor bump was introduced.

Coordination uses cancellable native notification waits around nonblocking
advisory acquisition: Darwin flock/kqueue unlock notifications, Linux POSIX
locks/inotify/eventfd with a canonical local gate before opening any lock
descriptor, and Windows overlapped LockFileEx/CancelIoEx completion
reconciliation. Linux release closes its exclusively managed descriptor;
additional same-process opens/closes of the owned inode are forbidden. Locks
are never unlinked. Ensure releases startup ownership before waiting for an
initializing/retiring owner, then reacquires and rereads once. Replacement
startup coordinates the actual executable generation and leaves an existing
or newly published newer generation intact after the typed mismatch.

Real race-instrumented CLI fixtures establish convergence of 32 goroutines
and 16 independent launchers at common barriers, with one cold service start
and zero existing-service starts. They cover direct contenders, unpublished
startup cancellation/reaping, owner-stall cancellation, publication versus
starter EOF, retirement failure/retry, draining pagination, two real binary
hashes serving concurrently and replacement with/without an already-running
new generation. A daemon helper exits with two live lead/worker children;
another child emits and exits after helper Wait. Fresh managers preserve
PIDs/stdin, resume sequence cursors and recover complete replay. Injected
clocks/barriers cover both idle/admission winners, pending/failed launches,
10m/24h retention, ack reset, partial shutdown and record-before-owner handoff.
The only acceptance production seam is `ServeOptions.Clock` forwarding.

Directional T0 evidence:

| Reader/writer | Source boundary and exercised behavior |
|---|---|
| Old Python holder/client | Unchanged `wsholder/holder.go` (`DirName`, `ReadDescriptor`), `manager_scan.go` (`Scan`, `scanOne`) and `holder.py` descriptor publication read/write only `holders/<id>/descriptor.json`. Live legacy attach, replay, stdin, stop, scan and script pruning leave Go/future records byte-identical. |
| New Go service/discovery | `wsholdergo/discovery.go` publishes and enumerates only `holders-go/`; live discovery leaves the legacy descriptor byte-identical. Future/malformed/authentication/identity-uncertain records are preserved. |
| Reopen | `TestAcceptanceLiveLegacyT0Coexistence` closes/reopens both unchanged legacy and new managers, recovers the same children, replays old output and continues stdin. Legacy stop leaves the Go child running. No overwritten data needs reconstruction. |

Scoped operation evidence (`TestAcceptanceScopedFileOperations` and
`TestAcceptanceActualLauncherOperationBoundary`):

| Action / observer boundary | Observed wrapper calls |
|---|---|
| Actual CLI cold launcher, identity captured explicitly | mkdir 1, canonicalize 1, coordination opens 2, targeted/census record reads 2, directory census 1; directory ACL 1, lock-watch setup 2, service start 1. Executable capture separately records open/read-hash/close once each. |
| In-process bootstrap service, launcher owns startup | mkdir, canonicalize, owner open, reclaim-record read, temp census, exclusive temp create, write, close and rename: 1 each; directory ACL, record ACL, self identity query and lock-watch setup: 1 each. Actual CLI launcher observation cannot observe another process's service hashing/publication/cleanup. |
| Connected warm ensure, reserve/spawn, stdin/output/status/replay/signal/ack/exit, disconnect and cached redial | 0 across all observed categories. Generation footprint stays at 3 files through 67 requested children; no per-child files or helper listeners. Native starter topology supplies one requested child/tree per spawn; this is source-backed topology plus footprint evidence, not complete OS process tracing. |
| Lost-endpoint explicit recovery | 1 directory census + 3 record reads for 3 entries (dead supported, future unsupported, malformed); all bytes preserved. Cached redial is attempted first and costs 0 wrappers. |
| Shutdown / injected-idle retirement | startup coordination open 1, guarded record read 1, own-record unlink 1, lock-watch setup 1; both coordination files remain. Cost is per incarnation, independent of child/output counts. |

These are wrapper calls, **not complete syscall counts**: record reads wrap
open/read/close; canonicalization wraps path resolution. Kernel lock/watch,
ACL/identity and executable sources are separated. OS image/cwd validation,
library/runtime I/O, handle/listener operations and child-program filesystem
work were not traced. No idle/stat/read/reopen timing loop was added.

Supporting before/after fixture evidence was captured by
`go test -tags timing -count=1 -timeout=5m -v ./internal/wsholdergo -run '^TestHolderFixtureTimingEvidence$'`
(passed, 6.346s; full output read). macOS arm64, no race instrumentation,
one sample/action, same child test image/argv/payload, one echo, one signal
target and 64 emit requests; build and namespace census excluded, image start
and event/status wait-helper overhead included:

| Fixture action | Direct Go client | Python per-child baseline |
|---|---:|---:|
| Cold | 802.026ms (actual hash + Ensure/start) | 52.798ms (script stage + empty holder start) |
| Prepared warm spawn | 2.574ms | 1.769ms |
| stdin/output/status | 12.426ms | 12.200ms |
| 64-exec burst | 113.263ms | 3567.437ms |
| Reconnect | 0.916ms (cached redial) | 7.467ms (scan/attach all 66 holders) |
| Status after reconnect | 4.973ms | 7.491ms |
| Explicit cleanup | 0.548ms (Shutdown + owner release) | 257.410ms (StopAll) |

Go observed one service launch plus 66 requested children and a peak of
3 files/1 directory, ending at 2 retained locks. Legacy observed 66 Python
holder registrations/listeners plus 66 requested children and a peak of
133 files/68 directories, ending at one staged script/2 directories. Legacy
file operations are untraced: source-backed minima include a child directory,
script staging/reuse checks and descriptor temp open/write/close/replace per
holder; observed namespace footprints are not operation counts. Go idle
retirement after a simulated deadline took 268.75us. Legacy real 24h expiry
cannot be shortened through unchanged exported options, so comparable cleanup
uses explicit StopAll/Shutdown. These differing cold/reconnect boundaries and
single samples establish no AV or end-user/production speedup; C/D own consumer
before/after measurement.

verification (from `agents-plugin-tool/`, inherited `WS_MCP_NAMESPACE` cleared;
full retained output read for every command):

| Command / lane | Exact outcome |
|---|---|
| Embedded preparation | `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py` passed before module commands. |
| Required five-package `go test -race -count=1 -timeout=15m ...` | Exit 1: Core 37.505s, legacy holder 22.619s, execjob 51.608s, CLI 216.592s passed; wsagent 467.424s failed two pre-Close Codex marker waits. See diagnosis below; do not interpret this aggregate command as passing. |
| Required named singleton/idle/reconnect `-race -count=20 -timeout=15m` | Passed, 134.948s. Integration binaries are race-instrumented in this lane. |
| `bash scripts/ci-test-shard.sh verify` | Passed: full/lite inventories each 61 packages, zero gaps/duplicates; 59 default packages plus 2 explicit long packages. |
| `bash scripts/ci-test-shard.sh lite all` | Exit 1: only `wsawake/TestCaffeinateStartsAndReapsOneHelper` missed its 5s args-file wait. Every other selected package passed, including MCP 799.380s, wsagent 327.139s, dashboard 70.882s and Core 18.014s. No all-green aggregate claim. |
| Isolated full current `go test -race -count=1 -timeout=15m ./internal/wsagent` | Passed, 356.262s, with no code/assertion change and no concurrent broad suite. |
| Isolated current `go test -short -count=1 ./internal/wsawake` | Passed, 3.500s. |
| Baseline archive comparison at `b86090a8` | Full wsagent race passed 364.715s; its two focused Codex cases passed 2.831s. Full wsawake short passed 2.822s. Current focused Codex cases also passed 3.922s. Baseline prepared with git archive, without switching/resetting/adding a worktree. |
| `GOOS=windows go vet ./...` | Exit 0, no output; portable production-shared launch/Job/lock unwind tests also passed in the race package lane. This is not native Windows execution. |
| `go test -count=1 ./internal/wstestutil/...` | Passed, 3.380s; zero new AST sleep/timing debt. |
| `python3 -m unittest discover -s internal/wsholder/tests` | Passed: 73 tests, 2 Windows-only skips, 15.021s. |
| `scripts/smoke-ws-mcp.sh ..` | Passed, 13.1s, private cache and checkout resources. Initial invocation inherited the worker allowlist excluding ferrule; cleared worker bindings for the fixture. Unchanged MCP/script source confirmed; no implementation fix. |
| Native Linux arm64 ownership subset | All five selected lock/process tests passed using a static cross-built test binary in cached `python:3.12-slim`, container-local `/tmp`, OrbStack kernel 7.0.14. Includes independent-process lock wake/cancel, local gate, 64 children, env/PATH and descendant reap; no race/full CLI claim. |
| Acceptance delegate | New default tests `-race` passed 9.476s; timing lane 6.346s; timer guard 2.144s; Windows timing-tag vet and committed diff check passed. |
| Independent review / diff | Fresh lite review of `b86090a8..eb3a3f89`: zero Critical/Important, one Minor recorded in Phase 1. `git diff --check` passed. Only ticket documentation changed after reviewed/tested source. |

Diagnosis: the original aggregate failures occurred in unchanged packages
with fixed startup-readiness waits, before their intended lifecycle assertions.
Ephemeral Codex execution bypasses holders. Neither original failure was
reproduced on the starting commit, so they are **not** presented as
baseline-reproduced inherited failures. Isolated current full-package runs
passed, and source/dependencies for wsagent, wsawake, legacy holder and execjob
are unchanged. Concurrent-run load is a hypothesis, not a proven root cause.
The exact initiating cause remains unresolved; no test deadline/assertion was
weakened and no out-of-scope EphemeralPool/awake code was changed.

unresolved:

- Test stability: original aggregate race/lite commands exited nonzero on the
  startup waits above; isolated current and baseline packages pass, but the
  original initiating cause is unproven. Preserve these command outcomes for
  subsequent CI comparison rather than claim complete aggregate success.
- Minor: Unix post-Wait PGID reuse window from the independent review, as
  recorded in Phase 1; no Critical/Important review findings remain.
- Native Windows `go test` suite is UNEXECUTED because `w5090` is offline
  under settled fallback (06). Full cross-vet and portable mocks do not verify
  Windows runtime ownership/readiness. A native Windows-host run is pending
  before Windows readiness or Child C production cutover.

omitted: native Windows suite and primary heavy-AV measurements (offline
host); OS syscall/process/listener traces (unavailable); actual legacy 24h
idle-expiry timing (unchanged exported API); full Linux CLI/race suite (native
ownership subset only); configured long/heavy/timing inventories outside the
requested lite lane, except the explicitly executed timing fixture. Production
consumer migration and its performance measurement remain C/D work. No
verified-Windows, AV-speedup or production-performance claim is made.

#### Edition (1632bdc2f) - 2026-12-02

Decision 8's Windows fail-before-publication rule is superseded by the
breakaway-first fallback shipped in `1632bdc2f`. Start with
`CREATE_BREAKAWAY_FROM_JOB | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW`;
only native `ERROR_ACCESS_DENIED` permits one retry, using a fresh `exec.Cmd`
without breakaway. Caller-owned bootstrap handles survive the failed Start.
The service checks actual Job membership and detaches its console before
publication. A service still in a containing Job publishes
`restart_safe: false` and remains usable, but cannot promise survival when
that Job terminates. Query/detach failures still refuse startup.

Compatibility is T0. `Record.RestartSafe *bool` is optional and
`IsRestartSafe()` treats `nil` as true for pre-field records
(`internal/wsholdergo/discovery.go:91-96`). The new service writes explicit
true/false (`service.go:166-167`); the old reader at `1632bdc2f^`
(`discovery.go:172-190`) uses permissive JSON decoding and never rewrites
discovered records (`:193-229`). Records are immutable type-5 blobs, not
mutable snapshots: downgrade reads ignore the addition, and reopening the
new version reads the retained field without reconstruction. The field
changes no wire/schema version. `guardedUnlink` compares safety by value,
preserving a changed incarnation (`discovery.go:285-301`).

Consumer status: restart safety is advisory until Child C. Discovery/Ensure
and Attach currently accept authenticated records with false safety; the
only production `IsRestartSafe()` consumer is the guarded-unlink equality
check. Child C must explicitly decide and implement consumer policy for
restart-unsafe holders before cutover; the field alone supplies no enforcement.
Production consumers remain on Python.

The later sweep fix `168bb44a5` resolves `ba8929717`: install the service
SIGPIPE handler once without propagating SIG_IGN to native children; bound
Linux group cleanup attempts and retain pending ownership; retry transient
busy-owner attach failures including Winsock refusal; and back off failed
idle cleanup through 1/2/4/8/16/30 seconds, with shutdown cancellation.

Native Windows follow-up fixed two Canary `#46722622590` rest-2 failures.
A strict second `File.Close` must return `os.ErrClosed`; Windows
`File.Stat` instead reaches GetFileType and reports ERROR_INVALID_HANDLE
after a correct close. The offline reconnect fixture's explicit empty
environment prevented Winsock provider initialization, proven on the native
host by its retained stderr. Supply only SystemRoot for that socket fixture;
keep separate explicit-empty-environment coverage unchanged. Bound its
accept/dial/read/write and helper process, report replayed child diagnostics,
bound readiness decoders/launcher barriers, and kill/join launcher helpers
on failure. Cleanup waits for OS process death after owner release.
Pipe fixtures use the package cwd rather than per-child temporary directories,
avoiding deletion of a live sibling's Windows cwd before service cleanup.

verification:

- Cross-compiled on macOS with `GOOS=windows GOARCH=amd64 go test -c`,
  copied into an isolated temporary directory, and executed natively on
  `ki608@192.168.33.6` (Windows NT 10.0.26200, Go 1.26.2 windows/amd64)
  with `-test.v -test.timeout=5m`: all 86 top-level tests and 69 subtests
  passed, zero skips/failures, SSH command completed in 8.1s.
  A source snapshot supplied golden/legacy fixtures and native builds of the
  real ws-mcp plus the distinct generation used by replacement tests.
- Both reported failures, native restricted-handle/Job tree cleanup,
  overlapped locks, console preparation, and explicit environments passed.
  `TestWindowsServiceNativeJobOwnership` runs this test binary inside an
  actual Job with neither BREAKAWAY_OK nor SILENT_BREAKAWAY_OK; the real
  breakaway denial and fresh-command fallback passed and published false.
  An exploratory allow-Job check remained restart-unsafe under the SSH
  ancestor Job, so this evidence does not claim a successful native escape
  from that ancestor. Portable retry success/error cases also passed natively.
- Canary `#46722622590` independently passed Windows `ws-mcp-1`
  (including `cmd/ws-mcp/holder_test.go`) and `mcp-1`; 30/31 shards and
  all three desktop OS lanes were green. The two rest-2 failures above are
  superseded by this full native package pass, not by a claim of rerun CI.
- Local wstestutil passed (5.727s), full holder race suite passed (72.978s),
  holder CLI race selection passed (8.506s), Windows/Linux module-wide vet
  and cross-compilation passed; `git diff --check` passed.
- No production code changed in this follow-up: T0 and zero added runtime
  file I/O. Native operation acceptance retained zero holder-state wrappers
  for connected Ensure/spawn/stdin/output/status/replay/ack/signal/redial/
  recovery. These are scoped wrapper counts, not complete OS syscall or
  heavy-AV performance measurements.
- Host inspection found zero surviving processes whose executable was under
  the isolated directory; that directory and its binaries were removed.
  No image-name process termination was used.

## Verification

Implementation acceptance (these commands are future work, not results of
authoring this ticket): run from `agents-plugin-tool/`, clearing the inherited
`WS_MCP_NAMESPACE` for fixture isolation. Prepare embedded inputs as documented
in `testing.md`: `node frontend/build.mjs --install` and
`python3 scripts/generate-package-assets.py` before module-wide commands.

```bash
env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout=15m ./internal/wsholdergo ./internal/wsholder ./internal/wsagent ./internal/execjob ./cmd/ws-mcp
env -u WS_MCP_NAMESPACE go test -race -count=20 -timeout=15m ./internal/wsholdergo -run 'TestEnsureCoreHolderConcurrent|TestIdleExitSpawnRace|TestReconnectSurvivesDaemonExit'
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh lite all
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
python3 -m unittest discover -s internal/wsholder/tests
scripts/smoke-ws-mcp.sh ..
git diff --check
```

Use the three named tests above (subtests may expand them) so the focused
stress command remains executable. Include CLI subprocess integration using a
built `ws-mcp`, not only an in-process test server. Race-instrument the
integration binary in the race lane. Register teardown before waits, release
fixture barriers before joining goroutines and confirm no fixture children or
holders remain. No fixed sleep establishes a concurrency result.

| Scenario | Required evidence |
|---|---|
| Ensure singleton | At least 32 goroutines and 16 independent launcher processes released at a common barrier into an empty cache; one service spawn in the healthy case, one authenticated serving PID/incarnation, all callers converge. Repeat with an existing service, cancelled waiter, starter crash before/after publish, owner initialization stalled/failed, and direct serve contender. Verify OS lock release, no orphan service or overwritten record. |
| Multi-session/exec | Two independent client connections each host lead/worker fixtures and a burst of at least 64 short execs; one Core PID, no Python launches/per-child listeners. Check per-child output/offset/exit attribution and no global attachment eviction. |
| Daemon disconnect/reconnect | A client helper process exits while multiple children are live; their PIDs and stdin remain intact. A different helper discovers the same holder, lists ownership, resumes from sequence and completes each child once. Include output/exit while disconnected, full replay on fresh manager, and takeover fencing of only one child. |
| Ambiguous mutation | Disconnect after spawn admission before ack; retry same ID produces one OS child. Conflicting spec fails. Expired reservations and evicted results never respawn; a burst exceeding terminal retention still accepts new work under unique reserved IDs. Lost stdin/signal ack reports unknown outcome, never automatic resend. Explicit draining refusal permits retry after ensure using a new holder reservation. |
| Idle race | Inject a clock and barriers immediately before idle fence and spawn admission; exercise both winners, pending OS launch, failed launch, root exit while descendants still live, attached-but-empty service, `--idle-grace` (10m default) vs `--unconsumed-grace` (24h default) retention of unacked exits across >10m disconnect and expiry at 24h, `ack` resetting the timer to `--idle-grace`, `shutdown` bypassing both graces (clean record removal, partial-failure `remaining` keeping `draining` + record intact with `EnsureCoreHolder` returning `ErrHolderDraining` instead of hanging, and automatic close/record removal once the last remaining child is reaped), timer reset and owner-lock handoff. Zero successful spawns lost and zero duplicate children/services. |
| Protocol/pressure | Wrong token/protocol/identity, unauthenticated mutation, malformed/oversized frames, missing `env` on spawn, unsupported PTY/signal, `ack` idempotence and `not_exited`/`result_expired` errors, `shutdown` auth/concurrency/partial-failure reporting, full stdin/request/result capacity (preferring acked terminal eviction before unacked), noisy/slow sibling and disconnected writer. Assert bounded bytes/goroutines, control response progress, gap accounting, output-before-exit and exit-only replay totals. |
| OS cleanup | Unix process groups and Linux descendant reaping; Windows suspended assignment, Job tree kill, CREATE_NEW_PROCESS_GROUP, starter Job breakaway refusal, handle leaks and complete failure unwind. Verify targeted stop leaves siblings alive and every started direct child is waited exactly once. Native Windows `go test` execution is required to claim Windows OS ownership verified (`GOOS=windows go vet ./...` and mocked tests are never sufficient for that claim). If no native Windows host is reachable during a macOS/Linux worker run, run `GOOS=windows go vet ./...` plus OS-independent/mocked unit tests covering the Windows launch/Job/lock unwind paths, explicitly record the unexecuted native Windows suite under `unresolved:`/`omitted:` in `### Result`, make no claim of verified Windows runtime behavior, and surface the pending Windows-host run to the lead before declaring Windows readiness or starting Child C's production cutover. |
| Generation upgrade | Two different executable hashes (separate real builds) with protocol v1: keep old children alive, start new work in new generation, reconnect both, `ack` old exits and allow old idle exit. Cover on-disk executable replacement between initial hash and cold-ensure launch returning `ErrBinaryReplaced` while leaving the newer service intact and discoverable. Add v1 frozen adapter fixtures, unknown future record preservation and a stale old client fenced after reattach. No kill/forced replacement or protocol floor. |
| Legacy T0 | Run a legacy Python holder beside Core; existing client can still attach/replay/stop it. Old-scan fixture enumerates only holders/, cannot read/prune Go records. New discovery never mutates legacy bytes. Reopen new client and recover both endpoints. Preserve Child A's existing reap/exit regression tests. |
| CLI | Core works without a dashboard; pty/missing/unknown kind, missing/relative `--cache-dir`, and invalid `--idle-grace`/`--unconsumed-grace` (including `--unconsumed-grace < --idle-grace`) fail before files/processes/listeners. Defaults are `--idle-grace=10m` and `--unconsumed-grace=24h`. Help is clear; starter disappearance does not stop a published service; daemon-specific env vars are scrubbed from the service environment. |

Measure file operations and end-to-end latency per action with scoped wrapper
counters and, where available, OS tracing. Include executable hashing,
discovery/lock startup and library/runtime I/O as separately labeled sources;
do not present wrapper counts as complete syscall counts. Separate child
program filesystem I/O from holder overhead. Startup/cleanup counts must be
constant per generation, not per child or output frame.

| Action | Holder-owned file-operation expectation |
|---|---|
| Cold ensure/service start | One directory initialization, two coordination-handle opens/locks per relevant process, one startup directory census plus at most one record read per entry, one executable hash read per launcher/service lifetime, one temp create/write/close/rename publication. Report additional OS ACL/identity calls explicitly; no 50ms file polling. |
| Warm ensure | 0 file operations with a connected cached endpoint; cold independent callers pay the bounded coordination/record read once. |
| Spawn on connected Core | 0 holder state-file operations; exactly one requested child process and no holder/Python helper spawn. OS image loading, cwd/executable validation and handle operations are counted separately. |
| stdin/output/status/replay/signal/ack/child exit | 0 holder state-file operations. No per-child logs, exit copies, descriptor rewrites or file-based liveness polls. |
| Disconnect | 0 holder state-file operations; live children keep running. |
| Reconnect after lost endpoint | One explicit directory read plus at most one read per record if the cached endpoint fails; cached redial first, no periodic scans. Socket retries do not trigger record rereads. |
| Idle exit / `shutdown` | Startup lock coordination plus one guarded record unlink (only when `remaining` is empty on `shutdown`); close held handles. Never remove lock files or another incarnation's record. |

Capture before/after Python-per-child versus direct Go-client fixture counts
and latency for cold ensure, warm spawn, exec burst, output/status, reconnect
and idle cleanup. Use a Windows PC with heavy AV for primary performance
claims; macOS/Linux are supporting evidence. If that host is unavailable,
record the missing evidence explicitly and make no AV speedup claim. C/D own
the production consumer before/after measurement. Record any inherited test
failures with baseline evidence instead of weakening assertions.
