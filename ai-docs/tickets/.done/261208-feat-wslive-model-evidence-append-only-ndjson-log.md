---
title: "wslive model-evidence append-only NDJSON 로그 전환"
related:
  261208-feat-daemon-shared-session-store-and-hot-stat-elimination: "sibling Axis 1 ticket (T0); independent landing and implementation order"
  261128-refactor-ws-live-observed-batch-writes: "predecessor: lean per-record create in createObserved (45a615cb9); this ticket retires that per-record layout for new writes"
  261116-refactor-ws-model-evidence-bounded-retention: "origin of pruneObserved and the first/change-point/recent-eight keep-set that compaction reuses"
  261119-epic-ws-daemon-sqlite-storage: "plans wslive model-evidence -> SQLite; (2936)=a takes model-evidence to a file-based Type 1 log instead, for standalone serve --stdio writers"
  261117-research-ws-daemon-file-touch-map: "file-touch map covering the wslive observed evidence store"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 76c8eabe7dc7a96c
sage-review-completeness-reviewed: 76c8eabe7dc7a96c
completed: 2026-12-08
---

# Move wslive model evidence to a held-handle append-only NDJSON log

## Background

Live `file_io_site` telemetry on Windows with AhnLab V3 (daemon PID 71960;
`ai-docs/manuals/performance.md` baseline) recorded **17,135 file opens** at
`wslive/observed.go` sites (`model-evidence/*.json`) within 3.8 minutes of
daemon start.

Go source references below are relative to `agents-plugin-tool/internal/`
(`develop` @ `2e0fd3301`).

The cause is the per-record layout of the model-evidence store:

- **One file per record.** `AppendObserved` (`wslive/observed.go:296-328`)
  names each record by the SHA-256 of its identity
  (`wslive/observed.go:315-316`) and creates it with `createObserved`
  (`wslive/observed.go:330-382`) under `<sessionDir>/model-evidence/`
  (`ObservedDirName`, `wslive/observed.go:64`).
- **Every read lists and opens every record.** `ReadObservedFold`
  (`wslive/observed.go:396-424`) lists the directory and opens each `.json`
  file (`readObservedRecord`, `wslive/observed.go:410`, defined at
  `:426-436`). `ReadObserved` (`wslive/observed.go:386-389`) wraps it. Callers:
  - `liveHub.session` (`mcp/live_snapshot.go:225`)
  - `newLiveWriter` (`wsagent/record.go:720`)
  - `Runner.closedStateWithCommands` (`wsagent/runner_state.go:212`, via
    `ReadObserved`)
  - the nil-cache path of `ObservedCache.Load` (`wslive/observed_cache.go:151`)
- **Cold cache slots open every record; warm validation reuses unchanged records.** `ObservedCache.Load`
  (`wslive/observed_cache.go:149-220`, `loadObserved` at `:222-354`; called
  from `SnapshotCache.snapshotResult`, `wsdashboard/snapshot_cache.go:293`)
  opens every record on a cold slot or eviction; resweeps and racy-window
  listings reuse unchanged file metadata or names rather than reopening every
  record (`agents-plugin-tool/internal/wslive/observed_cache.go#L259-L300`):
  - a cold slot
  - an LRU eviction past `observedSessionCap = 256`
    (`wslive/observed_cache.go:35`, eviction at `:162-163`)
  - the 1 h `observedResweep` (`wslive/observed_cache.go:25`)
  - a directory mtime inside `observedRacyWindow = 2s`
    (`wslive/observed_cache.go:31`, checked at `:105`)
- **Prune sweeps re-list the directory.** `pruneObserved`
  (`wslive/observed_prune.go:48-70`) runs after any append that created a
  file (`wslive/observed.go:309-313`). It is rate-limited to once per
  directory per process every `observedPruneEvery = 10 * time.Minute`
  (`wslive/observed_prune.go:33`). Each pass calls `os.ReadDir` and opens
  every `.json` record (`observedRepeats`, `wslive/observed_prune.go:77-143`,
  open at `:104`).
- **The change fingerprint lists the directory.** The dashboard live-store
  fingerprint (`SnapshotCache.readLiveStoresClock`,
  `wsdashboard/agent_sessions.go:679-739`) lists
  `model-evidence/` with `wsstate.ReadDir` (`wsdashboard/agent_sessions.go:695`)
  and hashes the record names to detect a `LiveObserved` change.

Writers are exactly three, all calling `wslive.AppendObserved`:

- `liveWriter.writeObserved` (`wsagent/snapshot_throttle.go:255-259`, call at
  `:256`). It is reached from `writeWithStream`
  (`wsagent/snapshot_throttle.go:205`), `wsagent/record.go:874` and
  `wsagent/record_batch.go:19`.
- `dashboard.intake` (`mcp/live_snapshot.go:628`).
- `liveSession.applyAgentRows` (`mcp/worker_live.go:119`).

No holder or tracker-hook process writes model evidence. A standalone
`ws-mcp serve --stdio` process also writes through `mcp/live_snapshot.go:628`.
That cross-process writer is why this ticket uses a file-based append-only
NDJSON log rather than a `wsmeta` SQLite store with
`PRAGMA locking_mode=EXCLUSIVE`.

## Decisions

- **`(2934)=a` (owner).** Do the Axis 1 structural file-I/O cleanup now.
- **`(2936)=a` (owner).** Replace per-record `model-evidence/*.json` writes
  with one append-only NDJSON log per session: `model-evidence.jsonl` plus
  `model-evidence.previous.jsonl`. It ships as this standalone ticket (T1),
  beside `261208-feat-daemon-shared-session-store-and-hot-stat-elimination`
  (T0).
  - Rejected: `wsmeta` SQLite with exclusive locking. It refuses the
    standalone `ws-mcp serve --stdio` writer.
  - Rejected: keeping per-record files with a lean create. That was
    `261128-refactor-ws-live-observed-batch-writes`. It removed temp/fsync
    churn but kept one file and one scanned open per record on every read.
- **Storage type (`performance.md` `## Storage Types`): Type 1 append-only
  log.** Evidence grows by appending, is read back whole by replay into the
  fold (`summarizeObserved`, `wslive/observed.go:240-259`), and is never
  queried by field.
  - Rules 1-4 apply: memory first, delta appends, whole-file retention, and
    held handles.
  - The store keeps exactly two segments, not a ring. Compaction makes each
    rotated-in active segment self-sufficient, which satisfies Rule 3 without
    a per-store total cap. The session directory's existing lifetime bounds
    the store.
- **Design mirrors `OutputRateLog`** (`wslive/output_rate.go:102-260`). It
  takes these parts from that log:
  - a lazy, held `O_CREATE|O_APPEND|O_WRONLY` handle
    (`wslive/output_rate.go:153-177`);
  - one leading-newline-framed line per record
    (`wslive/output_rate.go:117-151`);
  - rotation of active to previous (`wslive/output_rate.go:179-194`);
  - a reader of previous and then active that skips blank and torn lines
    (`wslive/output_rate.go:231-260`);
  - `Close` on session stop (`wslive/output_rate.go:196-212`).

  It differs from that log in two ways:
  - **Compaction.** Output-rate lines are full latest-value snapshots, so
    either segment alone is enough to recover. Model-evidence lines are deltas
    of a fold, so rotation must write a compacted fold snapshot (see Phase 1).
  - **Rotation I/O never retries or sleeps.** `OutputRateLog` rotates with
    `wsstate.AtomicReplaceFile`. On Windows that calls `retryTransient`
    (`wsstate/replace_file_windows.go:34-37`), which sleeps with backoff for
    about 2 s on a sharing violation (`:121-136`). `readReplacedFile` sleeps the
    same way (`wslive/readfile_windows.go:18-31`). `dashboard.intake` appends
    while it holds `ringMu` (`mcp/live_snapshot.go:623-634`), so `ObservedLog`
    uses neither function. It uses the single-attempt helpers in Phase 1.
- **Append only fold-changing records.** Writers keep persisting exactly the
  `persist` set from `State.addObserved` (`wslive/observed.go:191-225`). The
  rule there (`:216-223`) keeps the record that is the first, the latest or a
  model change, plus the successor that a late record turns back into a change
  point. A replayed or repeated observation writes nothing.
- **Compaction keep-set equals the existing prune keep-set** (technical,
  drafted). Per agent it keeps the first record, every model-change point and
  the most recent `observedPruneRecent = 8` records
  (`wslive/observed_prune.go:27`, rule at `:125-140`).
  - That set is a superset of "first, change points and latest", so every
    reader's `Current` and `History` stay identical.
  - It keeps the bounded late-arrival window that
    `261116-refactor-ws-model-evidence-bounded-retention` already accepted
    (`wslive/observed_prune.go:21-26`).
  - Rejected: keeping only the first, change and latest records. It widens the
    re-dating window for a late different-model record for no file-I/O gain.
- **Legacy directory is read, never written or pruned, by new binaries.**
  - Readers merge the legacy `model-evidence/*.json` records with both
    segments, so existing sessions lose no history.
  - New binaries never write, prune or delete legacy files, on read or on
    upgrade. This keeps T1 downgrade behavior.
- **No Rule-8 graceful-shutdown export to legacy `.json` files.** Model
  evidence is display-only telemetry, and `(2936)=a` settled T1 compatibility.
  Rejected: the mailbox-style shutdown export (`performance.md`
  `## Worked Example: Mailbox Store`). It would bring back the per-record
  creates this ticket removes, and would need an owner exception under Rule 8.
- **Compatibility tier: T1, display-degraded, patch-safe**
  (`ai-docs/manuals/release-compatibility.md` `## Tiers`):
  - **Old data, new binary.** The new reader folds the legacy
    `model-evidence/*.json` records (today's layout,
    `wslive/observed.go:64,396-424`) together with both NDJSON segments into
    the same `ObservedFold`. No data is lost: T0 for this direction.
  - **New data, old binary (downgrade).** An old binary lists only
    `model-evidence/` (`wslive/observed.go:397`), and its cache only lists
    that directory too (`wslive/observed_cache.go:227-237`). It ignores
    `model-evidence.jsonl` and `.previous.jsonl`.
    - It shows only the `.json` evidence from before the upgrade, or nothing
      for a session the new binary created.
    - Its writer appends `.json` records into the legacy directory, which the
      new reader merges on reopen.
    - It never opens, rewrites or deletes the `.jsonl` files. Reopening with
      the new binary restores every `.jsonl` record: T1.
  - **Standalone `ws-mcp serve --stdio` beside the daemon.** Both new writers
    append whole lines with `O_APPEND`. Each record is its own line, framed by
    a leading and a trailing `"\n"`, and is well under 4 KiB. The reader caps
    each line, not each write, at 4096 bytes, like today's per-record cap
    (`wslive/observed.go:431-434`). An ordinary append writes one batch from
    one event in a single `write()`. Readers skip a torn or interleaved line,
    exactly as `readOutputRate` does (`wslive/output_rate.go:244-256`).
- **Multi-writer rotation safety** (technical, drafted).
  - Rotation builds its compacted snapshot from a fresh read of both segments
    and the legacy directory, not only from the rotating writer's memory, so
    another writer's records survive.
  - **Share-delete handles are mandatory on Windows.** A plain
    `wsstate.OpenFile` (`os.OpenFile`, `wsstate/file_io_counts.go:78-81`) does
    not share delete (`wsstate/replace_file_windows.go:17-24`). Two writers
    holding the active segment that way (daemon and `serve --stdio`) would
    block every rotation, and the segment would grow without bound (Rule 3).
    `ObservedLog` therefore holds its append handle through a `wsstate` helper
    that opens with `FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE` on
    Windows. The helper is a plain `OpenFile` elsewhere.
  - **A failed rotation is not an error on the append path.** The fresh read
    uses `wsstate.ReadFileOnce`, and the rename uses a single-attempt replace
    helper (Phase 1). A transient sharing error from either aborts the
    rotation at once, with no sleep and no retry. The writer keeps appending
    to the active segment and retries rotation after another segment's worth
    of its own bytes.
  - **Stale-handle lifetime is bounded.** A writer checks whether its held
    handle still names the active path in two cases: on the first append at
    least `observedLogStaleCheck = 60 * time.Second` after its last check, and
    on the next append after a failed rotation. When another writer has
    rotated the file, the writer reopens the active segment and does not
    rotate.
    - The check costs one counted identity probe (see Phase 1), not one stat
      per append (Rule 4).
    - So a stale handle can append into `.previous.jsonl` for at most one
      check interval, or until its own next append after a failed rotation.
  - **Concurrent-loss contract (explicitly permitted).**
    - Records a stale handle appends land in `.previous.jsonl`. Readers merge
      them, and `ObservedCache` tails `.previous.jsonl` growth, so they show at
      once.
    - The next rotation's fresh read folds them into its compacted snapshot.
      A record a stale handle writes between that fresh read and the rename,
      or into a `.previous.jsonl` that a second rotation then replaces, is
      **permanently lost**. This loss window lasts at most one stale-check
      interval per stale writer.
    - The loss is accepted because model evidence is display-only telemetry.
    - The lost record is not re-emitted. `State` keeps every seen identity in
      memory (`wslive/observed.go:195-197`), so a repeat of the same
      observation is dropped. Later observations with new IDs re-date the
      agent's `Current`. A lost change point stays missing from `History`
      unless a later record of a different model creates a new one.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

- Follow `ai-docs/manuals/performance.md`, Rules 1-5 and 7:
  - No per-observation file creation.
  - No `ReadDir` or per-record open on a session with no legacy directory.
  - No added per-append `stat`. The stale-handle identity probe runs at most
    once per `observedLogStaleCheck`, and after a failed rotation.
  - Interactive paths (`dashboard.intake`, the liveWriter event path) never
    sleep or retry on file I/O. Rotation uses only the single-attempt replace
    helper and `wsstate.ReadFileOnce`, never `AtomicReplaceFile`,
    `wsstate.ReadFile` or `readReplacedFile`.
  - Report before and after file-operation counts per action under
    `## Measuring`.
- Follow `ai-docs/manuals/release-compatibility.md`. The tier is T1 as
  recorded above. Phase 2 adds a scenario-sheet row with source citations for
  the new layout.
- Follow `ai-docs/manuals/testing.md`. Use event-driven synchronization and
  bounded waits, add no timer debt, and run `-race` on the concurrent append
  and rotation tests.
- Follow `ai-docs/manuals/ws-mcp.md` for the `mcp/live_snapshot.go` and
  `mcp/worker_live.go` edits.
- Follow `ai-docs/manuals/shipped-surface-boundary.md` if any string emitted
  to an agent changes. None is expected: the existing debug event names
  `dashboard.model_evidence_write_error` (`mcp/live_snapshot.go:629`,
  `mcp/worker_live.go:120`) stay as they are.
- Keep the hosted-fold invariant. A writer calls `FoldsObserved` only when its
  seed read reported the whole fold
  (`wsdashboard/live_hosted.go:55-65`; callers `mcp/live_snapshot.go:248-249`,
  `wsagent/runner_conversation.go:357`). The new `ReadObservedFold` returns
  `complete = false` when a segment or a listed legacy record fails to read for
  any reason other than not-exist. A torn or invalid line does not count, just
  as an invalid legacy record does not count today
  (`wslive/observed.go:391-395`).
- Keep first-write-wins identity. Across sources, the first occurrence of an
  `observationKey` wins, in this order: legacy records in lexical name order
  (today's precedence), then `.previous.jsonl`, then `model-evidence.jsonl`,
  each in line order.
- Out of scope:
  - the `snapshot.json`, ring and inbox stores;
  - the `OutputRateLog` itself;
  - the SQLite migration of the other `wslive` stores planned by
    `261119-epic-ws-daemon-sqlite-storage`.

## Prior Art

- `wslive.OutputRateLog` and `readOutputRate`
  (`wslive/output_rate.go:102-260`): held handle, leading-newline framing,
  two-segment rotation, torn-line tolerant reader, and `wsstate.CountFileIO`
  instrumentation.
- `wslive.observedRepeats` (`wslive/observed_prune.go:77-143`): the per-agent
  keep-set rule that compaction reuses on records rather than files.
- Mailbox memory-first store (`performance.md`
  `## Worked Example: Mailbox Store`): a snapshot line opens each segment.

## Prior Decisions

- 261128-refactor-ws-live-observed-batch-writes (2026-11-29, commit 45a615cb9): "(1715)=a owner-approved Rule 8: per-record fsync dropped; torn files are skipped by readers and replaced by the next append." — bearing: constrains
- 7bee94167 (2026-11-16, commit): "MAIN decision under (1170)=a settles N=8 per agent, no config, no threshold or age fallback, and the accepted R1 late-insertion residual; these are not new owner answers." — bearing: supports
- 98db7ba47 (2026-11-16, commit): "T0: process-local read-path state only. AppendObserved, pruning, sidecar bytes, snapshot fields, hello and wire contracts are untouched." — bearing: constrains
- 5266d117b (2026-11-17, commit): "Predicate at wslive/observed.go:190-224: first record, new latest, model change point, plus the successor of a late different-model record." — bearing: supports
- aa9da6ac2 (2026-11-17, commit): "Left alone: readLiveStoresClock's model-evidence name listing (the change detector that notices foreign evidence; skipping it would lose that wake)" — bearing: constrains
- 4dc1e7c3 (2026-11-15, commit): "Immutable metadata sidecars survive old typed snapshots, with original producer/time deduplication." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1: agents-plugin-tool/internal/wslive/observed_log.go, observed.go, observed_cache.go, observed_prune.go; Phase 2: internal/wsagent, internal/mcp, internal/wsdashboard and ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | wslive storage exported to wsagent, mcp and wsdashboard; shared session evidence layout changes |
| scope.new_public_symbol | yes | Phase 1 adds wslive.ObservedLog, NewObservedLog and ObservedLogName, exported across internal packages |
| scope.new_type_contract | yes | ObservedLog.Append(records []ObservedRecord), Close(), and constructor NewObservedLog(dir); two-segment recovery contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wslive/observed_lean_write_test.go, observed_prune_test.go, observed_cache_test.go; internal/mcp/live_observed_test.go; new test file placement is unspecified |
| complexity.reuse_points | confirmed | Read OutputRateLog (internal/wslive/output_rate.go#L102-L260), observedRepeats (observed_prune.go#L77-L143), addObserved and cache extend |
| complexity.side_effect_risk | high | Concurrent processes hold append handles across replacement; rotation and compaction can discard evidence |
| risk.correctness | high | Fresh-read/rename races, stale handles, late records and duplicate precedence must preserve the fold |
| risk.fit | high | AtomicReplaceFile retries Windows sharing violations for about two seconds, conflicting with the required append-path no-backoff behavior (internal/wsstate/replace_file_windows.go#L25-L38 and #L121-L135) |
| risk.test | high | Concurrent append/rotation, torn lines, cache offsets, downgrade and Windows scanner measurements require distinct verification |
| risk.security_or_contract | high | T1 shared on-disk format transition and first-write-wins identity affect old/new writers and hosted complete-fold declarations |

## Phases

### Phase 1: `wslive.ObservedLog` append-only NDJSON storage, compacted rotation, and unified reader/cache

**Goal.** `internal/wslive` gains a held-handle evidence log, plus readers
that fold the two NDJSON segments together with the legacy directory. Callers
are migrated in Phase 2.

**`ObservedLog`** (new file, for example `wslive/observed_log.go`):

- Constants: `ObservedLogName = "model-evidence.jsonl"` and
  `observedLogPreviousName = "model-evidence.previous.jsonl"`, both in the
  session directory, beside the legacy `model-evidence/`.
- Segment limit `observedLogSegmentBytes = 64 * 1024`, with a `maxBytes` test
  seam as in `OutputRateLog`.
- **New `wsstate` helpers.** All three are counted, so V3 `file_io_site`
  telemetry stays exact.
  - **Share-delete append open** (required). On Windows it opens with
    `FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE` and `O_APPEND`
    semantics. Elsewhere it is `wsstate.OpenFile`. It counts as `open_file`.
  - **Single-attempt replace** (for example `wsstate.ReplaceFileOnce(src,
    dst)`).
    - On Windows it opens `src` with `DELETE` access, sharing all three
      modes, and renames it over `dst` with
      `FILE_RENAME_REPLACE_IF_EXISTS|FILE_RENAME_POSIX_SEMANTICS` through
      `FileRenameInformationEx`. This is the mechanism of `renameFileAt`
      (`wsstate/replace_file_windows.go:52-94`). POSIX semantics let other
      handles that share delete stay open on both names.
    - Where POSIX rename is unsupported, `renameFileAt` reports
      `errors.ErrUnsupported` (`:82-84`). The helper then makes one
      `MoveFileEx(REPLACE_EXISTING)` attempt.
    - Elsewhere it is a single `os.Rename`.
    - It never calls `retryTransient`. A sharing or access-denied error is
      returned at once, and every attempt is counted.
  - **Identity probe** (for example `wsstate.SameFileAsPath(f, path)`). It
    compares the held handle's identity from `f.Stat()` (handle-based, with
    the file ID already loaded) with the identity at `path`, and counts the
    path side as one operation.
    - It does not call `os.SameFile` on a path-based `os.Stat` result. On
      Windows that `FileInfo` loads its file ID lazily through an uncounted
      `CreateFile`.
    - On Windows the path side opens the path once, sharing all modes, and
      reads its file ID with `GetFileInformationByHandle`.
- `NewObservedLog(dir)` does no I/O. The first `Append` runs `MkdirAll` once,
  opens the active segment through the share-delete helper at 0600, and stats
  the held handle once.
- **Rotation byte count.** On opening an existing active segment, the
  starting count is the file's current size, as
  `OutputRateLog.ensureOpen` does (`wslive/output_rate.go:169-174`).
  - Each writer then adds only its own bytes.
  - With `N` concurrent writers, the active segment can therefore reach about
    `N * 64 KiB` (plus the opening snapshot) before one of them rotates.
  - A writer that just rotated starts counting after its own opening
    snapshot. The snapshot's size never counts toward that writer's trigger,
    so a large compacted fold cannot make every append rotate.
  - A writer that opens a segment whose snapshot is already large may rotate
    once early. That costs at most one rotation per open.
- **`Append(records []ObservedRecord)` framing.** It marshals every record and
  writes the whole batch in one `write()` under the log's mutex, writing
  nothing for an empty slice.
  - Every record in the batch is its own line with its own leading and
    trailing `"\n"`, so a torn write damages at most the line it cuts.
  - The compacted snapshot at rotation is the only other write that carries
    more than one line, and each of its records is also its own framed line.
  - No single line exceeds the reader's 4096-byte per-line cap.
- **Rotation steps:**
  1. Read `.previous.jsonl` and `model-evidence.jsonl` with
     `wsstate.ReadFileOnce`, and the legacy directory only if it exists. A
     transient error aborts the rotation as a non-fatal failure; the handle
     is still open and the append proceeds.
  2. Compute the keep-set over that union.
  3. Close the handle and rename the active segment to `.previous.jsonl` with
     the single-attempt replace helper. If the rename fails, reopen the active
     segment and append as usual.
  4. Reopen the active segment through the share-delete helper and write the
     kept non-legacy records as its opening lines, in one `write()`.

  The active segment alone is then sufficient beside the legacy directory
  (Rule 3). The previous segment is a redundant superset that the next
  rotation discards whole. A crash between steps 3 and 4 leaves the whole fold
  in `.previous.jsonl`.
- **Rotation failure and stale handles.** These follow the multi-writer
  decisions above:
  - after a failure, retry rotation after another segment's worth of this
    writer's bytes;
  - run the stale-handle check on the next append after a failed rotation,
    and otherwise at most once per `observedLogStaleCheck`;
  - reopen without rotating when the handle is stale.
- `Close()` releases the handle and is safe to call more than once.
- Every syscall is counted through `wsstate` wrappers or
  `wsstate.CountFileIO`.

**Readers:**

- `ReadObservedFold(dir)` and `ReadObserved(dir)` read `.previous.jsonl`, then
  `model-evidence.jsonl`, through a torn-line tolerant parser:
  - Segment opens on Windows share delete, so a concurrent read never fails
    another process's rotation.
  - Lines are split on `\n`, and a line longer than 4096 bytes is skipped.
    The cap applies per line, not per write.
  - Each record is cleaned with `cleanObservation` and the agent-ID pattern,
    as legacy records are.
- They list `model-evidence/` only when it exists. A not-exist stat or listing
  costs no further I/O.
- The result is the same deduplicated, `observationKey`-sorted slice as today
  (`wslive/observed.go:417-423`), and `complete` follows the constraint above.

**`ObservedCache`:**

- **Segment tail state.** Each slot keeps, for each segment, its file
  identity, its size, and the consumed offset (the end of the last complete
  line). Identity comes from the counted identity probe or from the opened
  handle, never from an uncounted `os.SameFile` load.
- **Validation (at most once per `observedValidationInterval`).** Stat **both**
  `model-evidence.jsonl` and `model-evidence.previous.jsonl`, then for each
  segment:
  1. Same identity and size → no read.
  2. Same identity and larger → open, seek to the offset, read the new bytes
     up to the last `\n`, and feed the records to the existing `extend` fast
     path (`wslive/observed_cache.go:375-437`). A late or duplicate record
     falls back to a rebuild from retained records.
     - For `.previous.jsonl`, this is how a stale-handle writer's appends
       become visible at once.
  3. Active segment with changed identity or smaller size (a rotation) →
     re-read both segments and rebuild.
  4. An incomplete trailing line stays unconsumed until a later read
     completes it or a following leading newline isolates it.
- **No racy window for segments.** Append-only files always grow, so size and
  identity detect every legitimate change and the segments need no
  `observedRacyWindow` distrust.
- **Legacy directory.** It keeps today's directory validation unchanged
  (`wslive/observed_cache.go:222-354`), but only while it exists. When a load
  finds it absent, the slot records that and re-checks only at the
  `observedResweep` bound or after `Invalidate`, so a jsonl-only session pays
  two segment stats per validation.
- `Opens()` keeps counting record and segment opens and never directory
  listings.

**Tests (this phase), with `-race` where concurrent:**

- **Round trip.** Append, close, and read back through `ReadObservedFold` and
  `ObservedCache.Load`, giving the same fold as `State.SeedObserved` over the
  same records.
- **Torn tails.** A truncated last line, a 0-byte segment, garbage lines, and
  an over-long line are all skipped. A torn line followed by a new append
  still yields the new record.
- **Rotation at a small `maxBytes`:**
  - the compacted keep-set preserves each agent's first, change points and
    the latest eight;
  - `Current` and `History` are identical before and after rotation,
    including a late different-model record (the `addObserved` successor
    rule);
  - the opening snapshot is excluded from the rotation trigger.
- **Merged fold.** Legacy `model-evidence/*.json` records (written by a
  test-only fixture that keeps the old layout) plus both segments give one
  deduplicated fold that follows the first-write-wins order above.
- **Batch framing.** A multi-record batch is one counted `write` in which every
  record is its own framed line. A batch torn mid-line loses only the cut line.
- **Concurrent writers (the loss contract above).** Two `ObservedLog`
  instances on one directory append concurrently and rotate.
  - Every record written outside the documented loss window is in the
    merged fold.
  - A stale-handle writer detects the rotation on its next append after a
    failed rotation, or on its first append after `observedLogStaleCheck`
    (driven by an injected clock), and reopens without a second rotation.
  - A record deliberately placed in the loss window may be missing. The test
    asserts no more than that and makes no re-recording claim.
- **Held handles and rotation.** Two held share-delete handles are open on the
  active segment at once, and one writer's rotation succeeds. The other's next
  append after the stale check lands in the new active segment.
  - This must compile under `GOOS=windows`, and it runs on Windows when
    available.
  - A forced sharing error from the replace helper or `ReadFileOnce`
    (injected through a seam) aborts the rotation with no sleep. The append
    still succeeds.
- **Identity-probe accounting.** The stale check and cache validation add only
  counted operations. No uncounted path open comes from `os.SameFile`.
- **Cache tailing.**
  - Growth of either segment reads only the new bytes (asserted with
    counters).
  - A stale writer's growth of `.previous.jsonl` shows on the next validation
    without a rotation.
  - A rotation triggers a rebuild.
  - An absent legacy directory causes no `read_dir`.

### Result (a98954d95) - 2026-12-08

- `2fc0f5e4e` and `426700ef3` add the `wsstate/shared_file*.go` helpers: share-delete opens, a single-attempt POSIX-semantics replace with one `MoveFileEx` fallback, and the counted `StatPath`/`StatHandle`/`SameFileAsPath`. `37222cf5e` and `24557703a` add `ObservedLog` (`wslive/observed_log.go`), the unified reader (`observed_sources.go`) and the record-slice `observedKeep`. `a98954d95` adds segment tailing (`observed_cache_segments.go`). A stale reopen resets the counter to 0; a failed rotation sets `staleDue` and backs off one segment with no sleep.
- macOS, `WS_*` stripped: `go test -race -count=1 ./internal/wsstate/ ./internal/wslive/...` ok (8.3 s, 33.8 s). `GOOS=windows go vet` and `go test -c` pass. Injected replace and read sharing errors abort rotation while the append succeeds. FileIOCounters:
  - first append: 1 `mkdir_all`, 1 `open_file`, 1 `stat`, 1 `write`; 100 warm appends: 100 writes, 0 opens/stats; stale check: 1 `stat`;
  - unchanged cache validation: 2 stats, 0 opens; growth: 1 shared open and 3 stats, reading tail bytes only; absent legacy directory: 0 `read_dir`.
- Decisions: source errors give `complete=false` with a nil error (partial seed; `FoldsObserved` stays gated). Rotation aborts when its fresh read is incomplete. A same-key record with different contents in both segments may flip its winner once across a rotation (accepted residual, `release-compatibility.md` row 44). Two cache tests now expect legacy recreation through `Invalidate`/resweep.

### Phase 2: Wire all `wsagent`/`mcp`/`wsdashboard` writers, presence checks, and `pruneObserved` retirement

**Goal.** Every production writer uses `ObservedLog`. The legacy per-record
writer and prune are retired from production. Dashboard change detection
reads segment metadata instead of listing a directory.

**Writers:**

- `wsagent`:
  - `liveWriter` gains an `observedLog *wslive.ObservedLog`, created in
    `newLiveWriter` (`wsagent/record.go:769-779`, beside `outputRates` at
    `:774`).
  - `writeObserved` (`wsagent/snapshot_throttle.go:255-259`) appends through
    it.
  - `closeSlot` (`wsagent/snapshot_throttle.go:341-343`) closes it beside
    `outputRates`.
  - The writer's `wslive.State` already applied each record in memory
    (write-through), so it does not need to read the store back.
- `mcp`:
  - `liveSession` gains an `observedLog`, created in `liveHub.session`
    (`mcp/live_snapshot.go:240-244`).
  - `dashboard.intake` (`mcp/live_snapshot.go:628`) and `applyAgentRows`
    (`mcp/worker_live.go:119`) append through it. The append stays under
    `ringMu` and after `mu` is released, as today.
  - `stop` (`mcp/live_snapshot.go:284-286`) and `finish`
    (`mcp/live_snapshot.go:329-330`) close it beside `outputRates`.
- Seed reads (`mcp/live_snapshot.go:225`, `wsagent/record.go:720`,
  `wsagent/runner_state.go:212`) keep calling `ReadObservedFold` and
  `ReadObserved`, now backed by the Phase 1 reader. No caller change is needed
  beyond the `complete`-flag invariant.

**Dashboard change fingerprint.** In `wsdashboard/agent_sessions.go:694-703`,
the `model-evidence` print stops listing the legacy directory on every
signaled read. It is built from:

- the stat (presence, size, modification time) of `model-evidence.jsonl` and
  `model-evidence.previous.jsonl`;
- the legacy directory's own stat when it exists.

New binaries never write into the legacy directory, so the directory changes
only under a concurrent old writer. Residual: a coarse-mtime miss on that
directory is corrected by the next change of any store and by the
`ObservedCache` validation.

**Retire the per-record write path** (structural fix):

- Remove from production:
  - `AppendObserved` (`wslive/observed.go:296-328`);
  - `createObserved` (`wslive/observed.go:330-382`);
  - `pruneObserved` with its globals `observedPruneEvery`, `removeObserved`,
    `pruneMu` and `prunedAt` (`wslive/observed_prune.go:29-70`).
- `observedRepeats` (`wslive/observed_prune.go:77-143`) becomes a
  record-slice keep-set helper that compaction uses. It no longer deletes
  files.
- Tests that pinned the old writer move to the legacy-read fixture or are
  replaced. These include `observed_lean_write_test.go`, the prune tests, and
  the `TestAppendObservedHappyPathFileTouches` counters.
- Update the comments that describe write-once record files and the
  directory-mtime invariants: `wslive/observed.go:60-63`,
  `wslive/observed_cache.go:38-55`, `wslive/observed_prune.go:12-26`, and
  `wsdashboard/snapshot_cache.go:304-309`.

**Compatibility doc.** Add a scenario row to
`ai-docs/manuals/release-compatibility.md` `## Scenario Sheet` for the T1
layout change. Cite the old reader (`wslive/observed.go:396-424`,
`wslive/observed_cache.go:227-237`), the new reader and writer, and the tests
below.

**Tests (this phase):**

- **Cold read counts** (`wsstate.FileIOCounters` deltas):
  - a jsonl-only session with 100+ records costs at most 2 segment opens and
    0 `read_dir`;
  - a mixed session adds exactly the legacy listing and its record opens.
- **100-observation write burst** through `liveWriter` and through
  `dashboard.intake`, all fold-changing: one `mkdir_all`, one `open_file` and
  one `stat` for the first append, then one `write` per batch. That means 0
  `open_file`, `create_temp`, `read_dir` or `stat` per observation, apart from
  rotation operations if the burst crosses the limit.
- **T1 downgrade and reopen.** Write with the new log, then write legacy
  records with the old-layout fixture (the downgraded binary). The old-layout
  reader sees only its `.json` records and leaves the `.jsonl` bytes unchanged
  (assert the bytes). Reopening with the new reader restores the union.
- **Hosted fold.** `FoldsObserved` is declared only on a complete seed.
  `SnapshotCache.snapshotResult` serves a folded copy with no evidence read.
- Existing `wsagent -run "Observed|Live"`, `mcp -run "Observed|Live"` and
  `wsdashboard` live-store fingerprint tests pass.

**Verification boundary:**

- `go build`, `go vet`, `GOOS=windows go vet`, and
  `go test ./internal/wslive/...` with `-race`, plus the targeted `wsagent`,
  `mcp` and `wsdashboard` packages.
- Repeat the Windows V3 `file_io_site:*` capture over the same 3.8-minute
  window after daemon start. Report the `wslive/observed*.go` and
  `wslive/observed_log.go` open, `read_dir` and `stat` counts before and after
  (baseline: 17,135 opens) in the Result, as `performance.md` `## Measuring`
  requires.

### Result (202b67b8c) - 2026-12-08

- `65dc8bc30`: the `wsagent` `liveWriter` and the `mcp` `liveSession` each hold an `ObservedLog`. `newLiveWriter` moved to `wsagent/live_writer.go`, because `record.go` was already 41,680 B. The `mcp` appends stay under `ringMu` after `mu` is released, and `closeSlot`/`stop`/`finish` close the log. The dashboard fingerprint stats the active segment, the previous segment and the legacy directory, with no listing.
- `db60a9aa7` removes `AppendObserved`, `createObserved`, `pruneObserved` with its globals, and the file-deleting `observedRepeats`, migrating tests to `WriteObserved` or the legacy fixture. `0e6b87f4b` adds the cold-read and T1 downgrade tests. `202b67b8c` adds Scenario Sheet row 44.
- macOS FileIOCounters:
  - 100-observation bursts through `liveWriter` and `dashboard.intake`: 1 `mkdir_all`/`open_file`/`stat` in total, then 100 writes;
  - cold read of 128 jsonl records: 2 segment reads, 0 `read_dir` (old layout: 128 opens and 1 listing); a mixed session adds 1 `read_dir` and N legacy opens;
  - unchanged fingerprint: 3 stats, 0 `read_dir`; hosted folded snapshot: 0 evidence I/O;
  - T1 downgrade leaves the `.jsonl` bytes unchanged; reopening restores the union.
- Build, vet, Windows vet and `GOOS=windows go test -c` pass for wsstate/wslive/wsagent/mcp/wsdashboard; `wstestutil -short` ok. Full `-race -timeout 30m` runs of wsagent/mcp/wsdashboard at HEAD and at a read-only `-overlay` of `9dcfe90b3` give 155 vs 154 failures, all config/tier-routing/compaction/companion/dev-asset. Of the 4 HEAD-only failures, `TestRemoteSessionLeadIdleTimeoutDirectory` also fails at the baseline (2/5); `TestCompanionRemoteIdleTimeoutDirectory`, `TestGitDrawerRoutes` (git segfault) and `TestBoardItemStatesEventsTouchNoFiles` (process-global counter) pass 5/5 alone. Lite and performance reviews: clean.
- Deferred, by lead direction: the Windows V3 3.8-minute `file_io_site:*` capture (baseline 17,135 opens) runs on the Office Windows PC after landing.
