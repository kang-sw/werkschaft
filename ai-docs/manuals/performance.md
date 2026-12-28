---
summary: Before changing storage, file I/O, or process spawns - store types, bounded caches, budgets
---

# Performance

Target: corporate Windows PCs with heavy security software (antivirus such as
AhnLab V3). Scanner runs on every file touch: each file syscall costs 10-100x a
clean machine. Minimize file touches on hot interactive paths; bound resident
memory and startup work.

## Rules

New/changed persisted data first names its type from `## Storage Types` and uses
that type's store; rules apply per its hot/active vs cold/historical role and
never require eager preload of history.

1. **Prefer keeping hot/active working-set data in RAM.** Cold, inactive, closed, historical
   records stay on SQLite/disk; load bodies lazily on explicit user access or
   revive. Bound caches by bytes and entries; evict idle
   data without deleting durable records. Why: repeated hot-path reads amplify file
   I/O; eager history hydration makes RAM/startup grow with retention.
   Startup restores only minimum metadata + active state for current work; listing
   historical sessions must not hydrate their full records, transcripts, or
   histories.
2. **Changes are delta appends.** One change = one appended line; unchanged state
   writes nothing. Why: rewrite-and-rename touches file, temp file, and directory
   per change; heartbeat rewrites repeat that with no new data. Pattern: JSONL log,
   one `write()` per change.
3. **Retention deletes whole files.** Each file is self-sufficient for recovery,
   with a snapshot of that bounded store's recovery state as its first line (one
   file read to recover). Snapshots never require unrelated historical stores to
   become resident. Why: per-record files cost a directory listing + deletes per add;
   in-place pruning rewrites the live file. Pattern: ring of fixed-size segments;
   rotation writes the snapshot line into the new segment and deletes the oldest.
4. **Reuse DB connections/handles for active stores.** Open cold stores lazily;
   release idle handles under a bounded policy. Avoid per-call open, lock, or
   `stat` on hot paths (each is a scanned file touch).
5. **Serve repeated hot interactions from the active working set without
   redundant file reads.** Explicit historical access/revive may do bounded async
   reads of the requested scope, with loading progress; it must not hydrate
   unrelated history. Active-store
   recovery trims a torn last line instead of relying on `fsync`. Why: a scanned
   write on the interactive path is user-visible latency. Active-store pattern: update memory,
   append, return.
6. **Spawn a process only when no in-process route exists.** A new process is
   scanned at launch and pays every file touch of its startup. The steady-state
   resident `ws-mcp` budget is **3 per owner/cache root** — 1 daemon, 1 Core
   holder, 1 PTY holder. Under the `0.56.0` **T3** clean
   Core cutover (`(5792)=a`), eligible adapter shards run inside the Core holder
   with zero standalone `kind=shard` processes or fallback selection. Only three
   closed conditional exceptions apply; any change to them needs owner approval
   under Rule 8: remote host lock workers (`lock-remote-*`), build-hash-mismatch or
   non-pipe native lock fallback, and the direct CLI `serve --stdio` bridge.
   Same-supported-minor holder generation drain is transient lifecycle work: a
   draining superseded Core process retained across a graceful reload under
   `(7420)=a` waits on its bound live execs/turns without forced termination and
   sits outside the steady-state 3-process count, with no hard numeric ceiling
   for this expected exception. Prolonged superseded-Core residency is surfaced
   via alert-only max-age / retirement-parking logs, not forced stop. One-shot
   `wssplash` is non-resident, legacy Python holders are drain-only,
   `lock-supervisor` is dispatch-only. Default and CI suites enforce this immediately via AST
   classification in
   [`TestSelfSpawnGuard`](../../agents-plugin-tool/cmd/ws-mcp/self_spawn_guard_test.go)
   (with `TestSelfSpawnDetectionFixtures`, `TestSelfSpawnRoleFixtures`) and runtime
   census in
   [`TestThreeProcessLiveGuard`](../../agents-plugin-tool/cmd/ws-mcp/three_process_guard_test.go)
   (with `TestThreeProcessStandaloneSelectionRejected`). See
   [ws-mcp.md](ws-mcp.md#session-holders) Session holders for runtime wiring and
   [`release-compatibility.md`](release-compatibility.md#scenario-sheet) Row 63
   for `0.56.0` T3 floor, caller, and history evidence.
7. **Decide by measurement.** Follow `## Measuring`.
8. **Exceptions need the owner's approval.** A rule-breaking change states which
   rule, why, and measured cost, and waits for approval. Lazy cold-data reads and bounded cache eviction are normal
   compliance with these rules, not exceptions.
9. **Forbid O(N) full-collection threshold sweeps.** Never implement a cap,
   working-set ceiling, or eviction/expiry trigger (`len > cap`) by re-scanning,
   re-classifying, sorting, or serializing (`json.Marshal`) all N items on every
   mutation, tick, or eviction pass. Check thresholds via O(1) counter or dirty
   queue, coalesce wakeups, maintain tier/expiry metadata incrementally on
   mutation, and select only a bounded batch via indexed store query
   (`LIMIT batch`) or bounded priority/dirty set. When a bounded pass makes zero
   progress (e.g. remaining items pinned), back off instead of rescanning.

## Frontend Runtime

See [Frontend Authoring & Runtime Contract](frontend-authoring.md) for frontend
scheduling, rendering, residency, lifecycle, and regression requirements.

### CSS Selector and Compositor Rules

- **Forbidden `:has()` forms.**
  [`findForbiddenHas`](../../agents-plugin-tool/internal/wsdashboard/testdata/css-forbidden-has.cjs)
  strips CSS comments and rejects three patterns on every `:has(...)` expression:
  1. **Sibling combinators:** any top-level branch (comma-separated at
     parenthesis/bracket depth 0) starting with `+` or `~` (for example,
     `.a:has(+ .b)` or `.a:has(~ .b)`).
  2. **`:empty` inside `:has()`:** any `:empty` token inside the `:has(...)`
     body (for example, `.a:has(> .b:empty)` or `.a:has(> .b:not(:empty))`);
     replace with explicit `[hidden]` or `data-*` state.
  3. **High-ancestor subjects:** `:has(` attached to a compound selector (after
     stripping `[...]` and `(...)` segments, and stepping outward through
     enclosing functional pseudo-classes such as `:is(...)` when the current
     branch contains no combinator) matching `:root`, `html`, `body`, `.dash`,
     `.dbody`, `.dwrap`, or `.dgrid` (for example, `:root[data-x]:has(.b)`,
     `body:has(.b)`, or `.dgrid:is(.live, :has(> #c))`).

  **Valid local forms:** component-scoped `:has(...)` attached to a non-high-ancestor
  subject, with no leading `+`/`~` branch and no `:empty` inside `:has(...)`,
  such as `.dgrid.live > .bcol:has(> .r-board > .empty)` or
  `.dgrid.live > .agisland[data-mode="compact"]:is(:hover, :has(> .agcompact:focus-visible))`.

  **Guard scope:** enforced only where `findForbiddenHas` is called:
  top-level `*.css` files (non-recursive) in `internal/wsdashboard/assets/` and
  `internal/wswhiteboard/assets/` via
  [`frontend-idle.test.js`](../../agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js),
  top-level `*.css` files in `internal/wsdashboard/assets/` via
  [`css-layers.test.cjs`](../../agents-plugin-tool/internal/wsdashboard/testdata/css-layers.test.cjs),
  and targeted stylesheet checks in
  [`rail-horizontal-scroll.test.cjs`](../../agents-plugin-tool/internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs)
  (`dashboard-rail.css`, `dashboard-rail-overlays.css`, `dashboard-rail-popovers.css`),
  [`usage.test.js`](../../agents-plugin-tool/internal/wsdashboard/usage.test.js),
  and
  [`usage-slots.test.js`](../../agents-plugin-tool/internal/wsdashboard/usage-slots.test.js).
  No broader enforcement applies outside those scoped guards.

- **`backdrop-filter` allow-list.**
  [`usage-render-perf.test.js`](../../agents-plugin-tool/internal/wsdashboard/usage-render-perf.test.js)
  guards these assets (expanded via `readAssetSource` except
  `dashboard-new-session.css`, which is read directly):
  `dashboard-conversation.css`, `dashboard-composer.css`,
  `dashboard-composer-input.css`, `dashboard-conv-trace.css`,
  `dashboard-conv-turns.css`, `dashboard-ticketmap.css`, `dashboard.css`
  (expanded via `dashboardStyleFiles` in `pages.go`), and
  `dashboard-new-session.css`. `ws-view*.css` under
  `internal/wswhiteboard/assets/` and other stylesheets not listed here are
  outside this guard.

  - **Sanctioned entries in `usage-render-perf.test.js`:**
    - **Agent island (`.agisland`):** in `dashboard-composer.css`, at least one
      `.dgrid .convo-shell > .agisland` rule must exist and its last match must
      declare both `-webkit-backdrop-filter` and `backdrop-filter` as
      `blur(14px) saturate(1.15)`, with no other `backdrop-filter:` declarations
      in that file. In `dashboard.css`, allowed selectors are
      `.dgrid .convo-shell > .agisland`,
      `.dgrid .convo-shell > .agisland[data-mode="full"]`,
      `.agisland[data-mode="full"].agp-has-run > .agcompact, .agisland[data-mode="full"]:not(.agp-has-run) > .agidle`,
      `.agisland[data-mode="full"] > .agcompact, .agisland[data-mode="full"] > .agidle`,
      `.agisland[data-mode="full"] > .agpop:not([hidden])`, `.agp-hd`, and
      `.agfoot`.
    - **Overview glass:** `.d-ov-scrim`, `.d-ov-panel`,
      `.d-ov-panel[data-ov-gutter="side"]`, and `.d-ov-panel-bg` (stripped across
      all files in the `usage-render-perf.test.js` loop).
    - **Scenery glass (`248ac93332`):** the grouped rule
      `.gal-plus[data-scenery] .gl-dock, .gal-plus[data-scenery] .gl-scenery-bar, .gal-plus[data-scenery].drop .gl-drop > span, .ws-scenery-plate`,
      plus the matching pause/inactive/inert disable rule
      (`.gal-plus[data-scenery-paused] .gl-dock, .gal-plus[data-scenery-paused] .gl-scenery-bar, .gal-plus:not([data-active]) .gl-dock, .gal-plus:not([data-active]) .gl-scenery-bar, .gal-plus[inert] .gl-dock, .gal-plus[inert] .gl-scenery-bar, :root[data-animation-paused] .gal-plus .gl-dock, :root[data-animation-paused] .gal-plus .gl-scenery-bar`
      declaring `backdrop-filter: none; -webkit-backdrop-filter: none;`). Both
      are stripped across all files in the loop.
    - **Portal controls (`dashboard.css`):**
      `.gal-plus[data-scenery-portal] > .gl-wrap > :is(.gl-dock, .gl-scenery-bar)`
      is permitted only when setting `backdrop-filter: none;` /
      `-webkit-backdrop-filter: none;` (disabling both filters).
    - **Transient modal and drop scrims (`dashboard.css`):**
      `.rail-drop-overlay` (strips only `blur(3px)` for `backdrop-filter` /
      `-webkit-backdrop-filter`), `.lk-backdrop` (strips only `blur(2px)`), and
      `.cq-back` (strips only `blur(2px)`).
  - **Companion FAB guard (`css-layers.test.cjs`):** checks rules matching
    `/\.ws-companion-narrow-entry\b/` across both
    [`dashboard-companion.css`](../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion.css)
    and
    [`dashboard-companion-messenger-host.css`](../../agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-host.css)
    (where `c2d7974a7e` moved the FAB rules), requiring an exact
    `.ws-companion-narrow-entry` rule and forbidding `backdrop-filter:` on any
    matching rule. Scoping the check to the FAB selector leaves the transient
    `.ws-companion-recovery` pill in `dashboard-companion.css` (`blur(8px)`)
    allowed.

## Storage Types

Classify by how data grows and is read, not by owning feature.

| Type | Shape | Store | Examples |
|---|---|---|---|
| 1. Append-only log | Grows by appending; read by recent range or replay; never queried by field | Segment ring: append to newest segment, bounded working-set index, historical ranges loaded lazily, drop oldest segment whole | Session transcripts, mailbox, audit events |
| 2. Small mutable state | Few records changed in place | SQLite | Agent records, permission and support records, dashboard UI state, tracker cursors, session key store, live snapshots |
| 3. Queue | Enqueued, claimed, removed | SQLite | Dashboard inbox |
| 4. Queried structured history | Kept and queried by field, filter, or aggregate | SQLite | Whiteboard boards, usage numbers |
| 5. Blob or Git-tracked file | Opaque content, or file people/Git read directly | Plain file | Attachments, tickets, notes, config files |

- **Type 1 capacity.** Every ring has a per-session byte cap (drop oldest
  segment), a per-store total cap evicting whole sessions LRU, and a time
  retention after a session's last activity. All three are knobs; segment size is
  an implementation choice. These caps govern disk retention; RAM cache limits are separate (Rule 1).
- **Types 2-4 share one SQLite discipline.** Reuse active connections, open cold
  stores lazily (Rule 4); cache hot active rows within an explicit memory budget
  (Rule 1); query cold/history rows lazily; one change = one WAL commit (stands in
  for Rule 2's appended line); unchanged state commits nothing.
- **Type 5 stays a file** because something outside the daemon reads it. Do not
  move a file another process reads raw into SQLite without changing that reader
  first.
- **Unsure between 1 and 4** → type 1 unless a caller filters/aggregates by field
  over the whole history; search uses the bounded resident index and loads
  requested historical ranges lazily.

Measured (whiteboard board store, ticket
`261119-refactor-ws-whiteboard-sqlite-board-store`, macOS): per-record folder →
SQLite took a steady update from 103 to 19 wrapper file ops, p50 63.7 ms → 1.25 ms.

## Worked Example: Mailbox Store

Ticket `261117-feat-ws-mailbox-memory-first-store`; commits `e973b72b4`
(memory-first store, segmented JSONL restore ring), `10f95a154`, `898f0a872`
(fixes) on `track/agent-v2`. "Before" = `develop` prior to that work.
This example describes a bounded live mailbox store; its memory-only reads and
lifetime handles are not a requirement to preload historical session stores.

| Concern | Before | After |
|---|---|---|
| Reads | Every call locked and reread the whole file | Memory only; zero disk access |
| Writes | Each send/recv/heartbeat rewrote whole JSON and renamed | One change = one JSONL append (single `write()`) |
| Expiry | One file per record; directory listing + deletes per add | In memory; on disk, oldest 1 MiB segment of a ring of 10 deleted whole |
| Handles/locks | Open/lock/close per call | Held for daemon lifetime |
| File ops per send | 99.8-106 | 1 append, plus ~12 at segment rotation |

Each segment's first line is a full snapshot, so recovery replays only the newest
segment. Graceful close writes the legacy files once so an older version can read
the store after downgrade. This one-time shutdown whole-file write is an
owner-approved exception to Rule 2 under Rule 8 (downgrade compatibility, off the
interactive path).

## Measuring

- **Unit:** file operations per user action (one send, one page load), counted
  before/after with a syscall or file-activity tracer.
- **Baseline:** Windows PC with heavy security software. Clean machine, Linux, or
  fixture CPU time hides scanner cost; supporting evidence only.
- **Latency:** action → visible effect (send → delivery → processing start;
  request → rendered page) on that same baseline.
- **Startup and memory:** report startup duration and read volume, peak and
  steady-state resident memory, cache bytes/entries/evictions with representative
  large cold history. Verify startup loads no closed-session bodies and explicit
  historical access loads only the requested scope.
- **Report:** before/after counts and latency in the commit or ticket result, next
  to the action measured.
