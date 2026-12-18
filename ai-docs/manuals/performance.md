---
summary: Required before changing how native tooling or the daemon stores data, touches files, or spawns processes - the five storage types (ring, SQLite, files), bounded hot/active working-set caches, lazy cold-data access, delta appends, whole-file retention, active-store handles, hot interactive paths free of redundant file I/O, and per-action file-operation measurement
---

# Performance

Target machines are corporate Windows PCs with heavy security software
(antivirus such as AhnLab V3). The scanner runs on every file touch, so each
file syscall costs 10-100x what it costs on a clean machine. Minimize file
touches on hot interactive paths while bounding resident memory and startup work.

## Rules

New or changed persisted data first names its type from `## Storage Types`
and uses that type's store; the rules below apply according to its hot/active
working-set or cold/historical role, rather than requiring eager preload of history.

1. **Prefer keeping frequently accessed (hot / active) working-set data in RAM.**
   Keep cold, inactive, closed, and historical records on SQLite/disk; load their
   bodies lazily on explicit user access or revive, never eagerly at startup.
   Bound caches by bytes and entries, and evict idle data without deleting durable
   records. Why: repeated hot-path reads amplify file I/O, while eager history
   hydration makes RAM and startup work grow with retention.

   Startup restores only the minimum metadata and active state needed to serve
   current work. Listing historical sessions must not hydrate their full records,
   transcripts, or histories.
2. **Changes are delta appends.** One change is one appended line; an
   unchanged state writes nothing. Why: a rewrite-and-rename touches the file, a
   temp file, and the directory on every change, and a heartbeat rewrite
   repeats that with no new data. Pattern: a JSONL log with one `write()` per
   change.
3. **Retention deletes whole files.** Make each file self-sufficient for
   recovery, with a snapshot of that bounded store's recovery state as its
   first line, so recovery reads one file. Snapshots do not require unrelated
   historical stores to become resident. Why: per-record files cost a directory
   listing and deletes on every add; in-place pruning rewrites the live file. Pattern: a ring of fixed-size
   segments; rotation writes the snapshot line into the new segment and
   deletes the oldest segment.
4. **Reuse database connections and handles for active stores.** Open cold
   stores lazily and release idle handles under a bounded policy. Avoid per-call
   open, lock, or `stat` on hot paths: each is a scanned file touch.
5. **Serve repeated hot interactions from the active working set without
   redundant file reads.** Explicit historical access or revive may perform
   bounded asynchronous reads and show loading progress; it must not hydrate
   unrelated history. Active-store recovery trims a torn last line instead of
   relying on `fsync`. Why: a scanned write on the interactive path is
   user-visible latency. Active-store pattern: update memory, append, return.
6. **Spawn a process only when no in-process route exists.** A new process is
   scanned at launch and pays every file touch of its own startup. Steady-state
   resident `ws-mcp` processes are capped at **max 3 per owner/cache root** in
   same-version steady state — 1 daemon, 1 Core holder, and 1 PTY holder. Under
   the `0.56.0` **T3** clean Core cutover (Owner `(5792)=a`), all eligible
   adapter shards run inside the Core holder with zero standalone `kind=shard`
   processes or fallback selection. Only three closed conditional exceptions
   apply — remote host lock workers (`lock-remote-*` non-local one-shot or
   worker processes), build-hash-mismatch or non-pipe native lock fallback, and
   the direct CLI `serve --stdio` bridge. Same-supported-minor holder generation
   drain is documented transience rather than a new exception, one-shot
   `wssplash` is non-resident, legacy Python holders are drain-only, and
   `lock-supervisor` is dispatch-only. Both immediate default/CI guards enforce
   this budget — static AST classification in
   [`TestSelfSpawnGuard`](../../agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go)
   (with `TestSelfSpawnDetectionFixtures` and `TestSelfSpawnRoleFixtures`) and
   runtime process census in
   [`TestThreeProcessLiveGuard`](../../agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go)
   (with `TestThreeProcessStandaloneSelectionRejected`). See
   [MCP operational runbook](ws-mcp.md#session-holders) Session holders for
   operational details and
   [`release-compatibility.md`](release-compatibility.md#scenario-sheet) Row 63
   for source-backed `0.56.0` T3 floor, caller, and history evidence. Any
   exception change needs owner approval under Rule 8.
7. **Decide by measurement.** Follow `## Measuring`.
8. **Exceptions need the owner's approval.** A change that breaks a rule above
   states which rule, why, and its measured cost, and waits for that approval.
   Lazy cold-data reads and bounded cache eviction are normal compliance with
   these rules.
9. **Forbid O(N) full-collection threshold sweeps.** Never implement a cap,
   working-set ceiling, or eviction/expiry trigger (`len > cap`) by re-scanning,
   re-classifying, sorting, or serializing (`json.Marshal`) all N items on
   every mutation, tick, or eviction pass. Check thresholds via an O(1) counter
   or dirty queue, coalesce wakeups, maintain tier/expiry metadata incrementally
   on mutation, and select only a bounded batch of candidates via an indexed
   store query (`LIMIT batch`) or bounded priority/dirty set. When a bounded
   pass makes zero progress (for example, remaining items are pinned), back off
   instead of rescanning.

## Frontend Runtime

See [Frontend Authoring & Runtime Contract](frontend-authoring.md) for frontend
scheduling, rendering, residency, lifecycle, and regression requirements.

## Storage Types

Classify data by how it grows and how it is read, not by which feature owns
it.

| Type | Shape | Store | Examples |
|---|---|---|---|
| 1. Append-only log | Grows by appending; read back by recent range or replay; never queried by field | Segment ring: append to the newest segment, bounded working-set index, with historical ranges loaded lazily, drop the oldest segment whole | Session transcripts, mailbox, audit events |
| 2. Small mutable state | Few records changed in place | SQLite | Agent records, permission and support records, dashboard UI state, tracker cursors, session key store, live snapshots |
| 3. Queue | Enqueued, claimed, removed | SQLite | Dashboard inbox |
| 4. Queried structured history | Kept and queried by field, filter, or aggregate | SQLite | Whiteboard boards, usage numbers |
| 5. Blob or Git-tracked file | Opaque content, or a file people or Git read directly | Plain file | Attachments, tickets, notes, config files |

- **Type 1 capacity.** Every ring has a per-session byte cap (drop the oldest
  segment), a per-store total cap that evicts whole sessions in
  least-recently-used order, and a time retention after a session's last
  activity. All three are knobs; segment size is an implementation choice.
  Disk retention limits and RAM cache limits are distinct: evicting RAM entries
  preserves durable on-disk history.
- **Types 2-4 share one SQLite discipline.** Reuse active connections and open
  cold stores lazily (Rule 4); cache frequently accessed active rows within an
  explicit memory budget (Rule 1); query cold/history rows lazily from SQLite;
  one change is one WAL commit, which stands in for Rule 2's appended line; an unchanged state commits nothing.
- **Type 5 stays a file** because something outside the daemon reads it. Do
  not move a file another process reads raw into SQLite without changing
  that reader first.
- **Unsure between 1 and 4** → type 1 unless a caller filters or aggregates
  by field over the whole history; search uses the bounded resident index
  and loads requested historical ranges lazily.

Measured on the whiteboard board store (ticket
`261119-refactor-ws-whiteboard-sqlite-board-store`, macOS): moving one board
from a per-record folder to SQLite took a steady update from 103 to 19
wrapper file operations, and p50 latency from 63.7 ms to 1.25 ms.

## Worked Example: Mailbox Store

Ticket `261117-feat-ws-mailbox-memory-first-store`; commits `e973b72b4`
(memory-first store with a segmented JSONL restore ring), `10f95a154`, and
`898f0a872` (follow-up fixes) on `track/agent-v2`. "Before" is `develop`
prior to that work.

This example describes a bounded live mailbox store. Its memory-only reads
and lifetime handles are not a requirement to preload historical session stores.

| Concern | Before | After |
|---|---|---|
| Reads | Every call locked the file and reread all of it | Memory only; zero disk access |
| Writes | Each send, recv, and heartbeat rewrote the whole JSON and renamed it | One change is one JSONL line append (a single `write()`) |
| Expiry | One file per record; a directory listing and deletes on each add | In memory; on disk, the oldest 1 MiB segment of a ring of 10 is deleted whole |
| Handles and locks | Open/lock/close per call | Held for the daemon's lifetime |
| File operations per send | 99.8-106 | 1 append, plus about 12 at segment rotation |

Each segment's first line is a full snapshot, so recovery replays only the
newest segment. A graceful close writes the legacy files once, so an older
version can still read the store after a downgrade. This one-time whole-file write at shutdown is an owner-approved
exception to Rule 2 under Rule 8, made for downgrade compatibility and off the
interactive path.

## Measuring

- **Unit:** file operations per user action (one send, one page load), counted
  before and after the change with a syscall or file-activity tracer.
- **Baseline:** a Windows PC running heavy security software. A clean machine,
  Linux, or fixture CPU time hides the scanner cost and is supporting
  evidence only.
- **Latency:** time from the action to its visible effect (send -> delivery ->
  processing start; request -> rendered page) on that same baseline.
- **Startup and memory:** Report startup duration and read volume, peak and
  steady-state resident memory, and cache bytes/entries/evictions with
  representative large cold history. Verify that startup does not load
  closed-session bodies and that explicit historical access loads only the
  requested scope.
- **Report:** the before/after counts and latency in the commit or ticket
  result, next to the action they were measured on.
