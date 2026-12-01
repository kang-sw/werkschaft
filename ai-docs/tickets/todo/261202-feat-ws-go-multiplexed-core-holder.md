---
title: "Go 멀티플렉스 Core 홀더 서비스 및 디스커버리 (Child B)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
related:
  261201-bug-ws-terminal-holder-reap-on-exit: "Child A landed; preserve its legacy lifecycle invariants"
  261117-feat-ws-single-session-holder: "superseded Python consolidation; retain coexistence and memory-ring design inputs"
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
`--kind` is required. `core` runs the service; `pty` is recognized but exits
with status 2 and a clear `PTY holder is not implemented` diagnostic before
creating files, binding sockets, or spawning anything. Missing/unknown kind,
unknown flags and unexpected positional arguments are usage errors. Support
`--idle-grace=<duration>` (default 60s, positive) and `--help`; validate before
side effects. Child D can add PTY execution without changing this grammar.
Diagnostics go to stderr; startup readiness uses a private bootstrap channel,
not stdout polling or the daemon endpoint. The holder does not instantiate an
MCP server, start a dashboard, or inherit `serve`'s parent-death behavior.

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
cache root, executable identity and idle grace. It returns an authenticated
Core client/endpoint or an error, never an unverified PID. Also expose discovery
and direct attach separately so C can reconnect to every older generation.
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
publication does not stop it. If a starter dies, OS lock release lets a new
starter inspect the record and owner lock. An owner still initializing must
finish or self-abort within the bounded startup deadline (20s default);
contenders wait/retry connection or owner-lock notification, not files.
Release the startup lock before waiting for owner release (idle cleanup also
needs the startup lock); then reacquire it and reread the record once before retrying.
If it published meanwhile, connect instead of spawning. Never kill an
authenticated live service to resolve ensure. Cancellation releases the
caller's locks/channels and reaps its failed startup child; it leaves an
already-published service discoverable. Direct `holder serve` also takes the
owner lock, so it cannot bypass singleton ownership.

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
| `spawn` | Caller supplies its reserved `child_id`, `kind:lead|worker|exec`, opaque `session` JSON, `argv`, absolute `cwd`, complete `env` (omission inherits service environment), optional base64 `input` and `input_eof`, and ring limits. Mode is pipe only. Reply includes status and initial attachment epoch. Validate everything before admission. |
| `attach` | `child_id` plus `from_seq` (0 means earliest retained). Returns status, replay fence (`first_seq`, `next_seq`) and a new epoch; starts ordered replay followed by live delivery. |
| `stdin` | `child_id`, epoch, base64 `data`, `eof`; at most 256 KiB raw bytes per request. Ack reports accepted bytes. EOF is ordered after data and idempotent; later writes fail `input_closed`. |
| `signal`, `stop` | Target only the named child's owned process tree. `signal` names INT/TERM/KILL/HUP/QUIT; unsupported OS signals return a typed refusal. `stop` performs TERM then KILL after a 5s grace and is idempotent. Neither ends the Core service or siblings. |
| `status`, `replay` | Target child; report state, PID, exit code/signal, input_closed, sequence bounds and absolute per-stream/combined byte counts. `replay` resets that attachment's cursor from `from_seq` and replies with its fence before events. |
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
shared pipes, PID routing, and blind request retries. Python's global attach
takeover (`holder.py:73-75`) is appropriate only to its one-child holder.

### 6. Bounded memory and independent backpressure

Keep child state, replay, request deduplication and cursors in memory. Default
output retention is 32 MiB per lead/worker and 4 MiB per exec, allocated on
demand; allow per-child limits up to 1 GiB with a default 256 MiB aggregate
output ceiling and configurable aggregate ceiling. Enforce the lower of child
and global limits; evict oldest output records with explicit gaps. Trim ended
child rings first by least recent attachment, then oldest live output; never
kill a live child or erase its terminal status to meet the byte cap.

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
results per incarnation; evict oldest terminal entries when their map fills,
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
B; C owns translating terminal results into existing daemon stores. Add no
per-child descriptor/log/exit-copy files or SQLite store here. If later work
needs durable history it must use Type 1 segmented append deltas with held
handles and whole-file retention, never per-event snapshot replacement.
Discovery/coordination are Type 5 cross-process files, created only at service
startup. This follows `performance.md` Storage Types and the epic's memory
ring direction; current exec already keeps output in memory
(`internal/execjob/hosted.go:18-23`).

Rejected: unbounded per-child queues, blocking all readers behind one socket,
output spooling to per-job files, or copying the existing 1 GiB per-worker
ceiling without an aggregate cap (`internal/wsagent/holder.go:110-115`).

### 7. Atomic idle-to-draining handoff

Start an idle timer when `active_children == 0 && pending_spawns == 0`,
including initial startup. Default grace is 60s, configurable at service
startup. Any admitted spawn cancels/resets the timer; active includes process
tree cleanup, output drain and Wait completion, not just root-process exit.
Daemon connections and retained exited metadata do not keep an empty holder
alive forever. No grace may terminate a live child.

The timer and spawn admission serialize through one lifecycle state machine:
`accepting -> draining -> closed`. At timer expiry recheck the counts under
the same lock as reservation. If spawn wins, it is counted and must complete
or report its launch failure; if drain wins, refuse `draining` before any
child/process allocation. Stop accepting, remove only this incarnation's
record under the startup lock, close connections, then release the owner lock
on exit. Ensure can wait for owner release and create the next incarnation.
Do not wait for a child or blocking network/file operation while holding the
lifecycle mutex. Never answer spawn success and then discard it on idle exit.
Final metadata/output retention ends at holder exit; callers must consume
terminal results within the grace or store them in their own daemon layer in C.

Rejected: Python's no-attachment idle precondition, a timer that kills the
process without fencing admission, and connection-count-based lifetime.
Evidence: legacy `holder.py:157-159` and Child A's connected-exited leak.

### 8. OS ownership, bounded cleanup and zero zombies

Detach the service from its starter on Unix (`setsid`) and Windows
(`CREATE_NEW_PROCESS_GROUP`, hidden console and breakaway from the starter's
kill-on-close Job). A failure to establish restart-safe Windows ownership
is a startup failure before publication; do not advertise unsafe success.
Default stdio handles must not tie service lifetime to the daemon; close the
private readiness channel after startup. Parent exit and socket EOF are not
termination signals. Prior art: `internal/wsholder/spawn_unix.go` and
`spawn_windows.go`; the legacy restart-unsafe fallback is not copied.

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
service termination (OS TERM/INT) fences spawns, stops all owned trees with
bounded grace, waits/reaps, then removes its record. An uncatchable Unix
SIGKILL is outside graceful cleanup; do not claim it runs a finalizer. Test
PID-reuse guards before any administrative kill. A holder failure must never
be mistaken for a normal child exit or cause a sibling holder to be killed.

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
inequality never authorizes replacing it. Newer generation discovery is not a
command to migrate a running child. Older services continue until their own
children finish and idle exit runs. Old binaries ignore unknown records and
must not prune other generations. Upgrade tests must show old and new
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

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (all code under
  `agents-plugin-tool/`). Agent-visible diagnostics use generic runtime
  vocabulary, without repository ticket/manual dependencies.
- Convention: `ai-docs/manuals/performance.md` (all tooling changes).
  Classify storage as above; keep hot paths off files and process probes.
- Convention: `ai-docs/manuals/testing.md` (all tooling tests/support).
  Use fixture events and injected clocks for admission, cleanup, reattach and
  timeout ordering; use `wstestutil` bounded CI-aware waits. Actual elapsed
  performance measurements require the `timing` build tag. Do not increase
  AST timer debt or hide correctness behind opt-in timing.
- Convention: `ai-docs/manuals/release-compatibility.md` (all internal code).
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
  Existing SignPath packaging keeps shipping the same executable identity.
- No new files per child. Whole-record atomic discovery publication happens
  once per incarnation; recovery record cleanup stays off interactive paths.
  Existing Python spawn costs remain until C/D; B must not claim an end-user
  exec performance gain from an unused service.

## Phases

### Phase 1: Independent Core service with multiplexed pipe clients

Implement the new package, CLI dispatch/validation, v1 framing/authentication,
child inventory/ownership, idempotent spawn, stdin/EOF, signal/stop/status,
ordered output/exit/replay and bounded memory/backpressure. Deliver real
pipe execution for all three Core child kinds in a single process, including
OS groups/Jobs and joined cleanup. Reserve PTY grammar exactly as Decision 2.
Expose test seams for clock, process starter, transport stalls and lifecycle
barriers; do not add production dependencies on test helpers.

Verify direct real-service integration with independent clients and multiple
simultaneous lead/worker/exec fixtures, auth/size/limit failures, replay gaps,
partial stdin and duplicate/lost spawn replies. Verify targeted stop, final
output order, descendants, waiter/handle cleanup, and hostile slow output
consumers while siblings remain operable. Run affected package tests with
`-race`. This phase does not connect production consumers or add discovery.

### Phase 2: Race-free discovery, ensure, idle exit and generation recovery

Depends on Phase 1's working server/client. Implement atomic discovery,
OS identity/permissions, both coordination locks and private readiness,
Ensure cancellation/startup-failure recovery, active reconnect, lifecycle
idle fencing and multi-generation routing. Finish the complete public
client/discovery API for C, with wire/record golden fixtures and API comments
explaining uncertain mutation outcomes and holder/child identity.

Verify independent-process ensure contention and interrupted starter recovery,
deterministic idle-vs-spawn race winners, daemon-client disconnect/reattach,
old/new binary coexistence, conservative stale-record cleanup, and all file
operation budgets below. Run the full applicable Level 1 and cross-Windows
verification. Record exact results, platform limitations, source-backed T0
matrix and performance counters. Production selection stays Python throughout;
deliver no partial consumer adapter to demonstrate the new service.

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
| Idle race | Inject a clock and barriers immediately before idle fence and spawn admission; exercise both winners, pending OS launch, failed launch, root exit while descendants still live, attached-but-empty service, timer reset and owner-lock handoff. Zero successful spawns lost and zero duplicate children/services. |
| Protocol/pressure | Wrong token/protocol/identity, unauthenticated mutation, malformed/oversized frames, unsupported PTY/signal, full stdin/request/result capacity, noisy/slow sibling and disconnected writer. Assert bounded bytes/goroutines, control response progress, gap accounting, output-before-exit and exit-only replay totals. |
| OS cleanup | Unix process groups and Linux descendant reaping; Windows suspended assignment, Job tree kill, CREATE_NEW_PROCESS_GROUP, starter Job breakaway refusal, handle leaks and complete failure unwind. Verify targeted stop leaves siblings alive and every started direct child is waited exactly once. Native Windows tests are required evidence; cross-vet alone is insufficient. |
| Generation upgrade | Two different executable hashes (separate real builds) with protocol v1: keep old children alive, start new work in new generation, reconnect both and allow old idle exit. Add v1 frozen adapter fixtures, unknown future record preservation and a stale old client fenced after reattach. No kill/forced replacement or protocol floor. |
| Legacy T0 | Run a legacy Python holder beside Core; existing client can still attach/replay/stop it. Old-scan fixture enumerates only holders/, cannot read/prune Go records. New discovery never mutates legacy bytes. Reopen new client and recover both endpoints. Preserve Child A's existing reap/exit regression tests. |
| CLI | Core works without a dashboard; pty/missing/unknown kind/invalid durations fail before files/processes/listeners. Help is clear; starter disappearance does not stop a published service. |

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
| stdin/output/status/replay/signal/child exit | 0 holder state-file operations. No per-child logs, exit copies, descriptor rewrites or file-based liveness polls. |
| Disconnect | 0 holder state-file operations; live children keep running. |
| Reconnect after lost endpoint | One explicit directory read plus at most one read per record if the cached endpoint fails; cached redial first, no periodic scans. Socket retries do not trigger record rereads. |
| Idle exit | Startup lock coordination plus one guarded record unlink; close held handles. Never remove lock files or another incarnation's record. |

Capture before/after Python-per-child versus direct Go-client fixture counts
and latency for cold ensure, warm spawn, exec burst, output/status, reconnect
and idle cleanup. Use a Windows PC with heavy AV for primary performance
claims; macOS/Linux are supporting evidence. If that host is unavailable,
record the missing evidence explicitly and make no AV speedup claim. C/D own
the production consumer before/after measurement. Record any inherited test
failures with baseline evidence instead of weakening assertions.
