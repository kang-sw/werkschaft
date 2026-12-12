---
title: "wslive AppendObserved 건별 임시파일·fsync 쓰기 배치·세그먼트화"
related:
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: "parent CPU investigation; Windows scanner cost per file touch is the motivation"
  261117-research-ws-daemon-file-touch-map: "file-touch map covering the wslive observed evidence store; this ticket changes one write path"
completed: 2026-12-12
---

# Batch or segment `wslive` `AppendObserved` writes to eliminate per-record temp-file and `fsync` churn

## Background

A live daemon capture on macOS (2026-11-28, PID 31852, 60.09 s pprof and
`file_io_site:*` window) showed the `wslive` observed-evidence append creating a
temporary file per record:

- `wslive/observed.go:312:stat`: 46 per 60 s (0.77/s).
- `wslive/observed.go:319:create_temp`: 46 per 60 s (0.77/s).
- The two counts are equal, a 100% miss rate: every record misses the stat and
  creates a new file. Callers are `wsagent/record.go:950`, `mcp/live_snapshot.go:627`
  and `mcp/worker_live.go:117`.

Each record runs `stat -> CreateTemp -> chmod -> write -> fsync -> close ->
link -> prune`: about 8 syscalls plus a per-record `fsync`, and a hard link
plus a prune that touches the directory again.

A companion pattern appeared in the same capture and is noted here for
evaluation only: `wsagent/record.go:470:create_temp` (16 per 60 s) and
`wsstate/replace_file_unix.go:11:atomic_replace` (17 per 60 s) for live-snapshot
atomic writes. Whether they share a fix with `AppendObserved` is part of this
ticket's design, not a presumption.

Windows impact: NTFS per-record `fsync` costs, the antivirus/DLP filter scans
every file creation and every hard-link/rename, and
`replace_file_windows.go` adds sharing-violation retries. Each of these is
multiplied by the 10-100x scanner factor in `ai-docs/manuals/performance.md`.

Goal: write observed evidence with far fewer file operations per record by
batching or segmenting, while keeping the evidence durable enough for its
recovery role.

## Constraints

- Follow `ai-docs/manuals/performance.md`. Name the storage type for the
  observed evidence from `## Storage Types` before choosing a store. The rules
  to meet are delta appends (Rule 2), whole-file retention (Rule 3), held
  handles (Rule 4), no waiting on file I/O on interactive paths with torn-tail
  recovery in place of `fsync` (Rule 5), and measurement by file operations per
  user action on Windows (Rules 7 and `## Measuring`). Any relaxation of
  `fsync` where the store already provides durability must state which rule it
  touches under Rule 8 and wait for owner approval.
- Follow `ai-docs/manuals/release-compatibility.md`. Observed evidence is a
  shared store read by other versions and by other processes (`mcp` callers).
  The change should aim for T0-T2: old-version readers must still read what
  the new version writes (or the new version writes a form the old one ignores),
  and the new reader must read old data. An on-disk layout change that an old
  binary refuses is T3 and needs a minor bump plus explicit owner approval; a
  new reader that cannot read old data is T4 and never ships without a
  migration.
- Follow `ai-docs/manuals/shipped-surface-boundary.md` if any playbook, tool
  description or string emitted to an agent changes; the work is expected to
  be daemon-internal.
- Do not lose the recovery role: after a daemon crash or restart the observed
  evidence the current behavior restores must still be restored. Define what
  a torn or unflushed tail means before relaxing per-record `fsync`.
- Scope boundary: this ticket covers the `AppendObserved` write path and, for
  evaluation, its companion live-snapshot atomic-write sites. It does not
  redesign snapshot or live-record semantics and does not touch the polling
  invalidation work (`stat` revalidation of caches).

## Decisions

- (1664) design (auto-settled technical): keep the per-record immutable
  `model-evidence/<sha>.json` files but replace the 8-step temp/chmod/fsync/
  link/remove sequence with one lean direct write: `O_WRONLY|O_CREATE|O_EXCL`
  (0600) -> `Write` -> `Close`, with no `Stat`, `CreateTemp`, `Link`, `Remove`
  or per-record `fsync` on the happy path. A failed write removes its partial
  file. An existing invalid file (0 bytes or torn JSON, as after an OS crash)
  is removed and re-created once; an existing valid file wins unchanged
  (first-write-wins). The directory is created only when the create finds it
  missing. A segment ring or batch flush is not adopted.
- (1665) policy (auto-settled): compatibility tier T0, format-compatible only:
  old readers can see a brief mid-write window on a newly created file before
  the write completes, and an old writer's `Stat` skips a torn file until a new
  writer repairs it. The on-disk layout is
  unchanged (`observed.go` `readObservedRecord`/`ReadObservedFold`, and the
  `ObservedCache` directory-mtime invariants in `observed_cache.go:32-49`), so
  old binaries read and write it unchanged. No `release-compatibility.md`
  scenario row is added: no cross-version surface changed.
- (1715)=a policy (owner-approved, `performance.md` Rule 8): drop per-record
  `fsync`. Evidence is recoverable metadata, and a crash-torn file is skipped
  by every reader and replaced by the next append of that record. Known
  bounded window: a concurrent reader can observe a created-but-not-yet-written
  file as invalid; `ObservedCache` re-checks an invalid record whose mtime is
  under 5 s old at every validation and keeps the directory untrusted until it
  settles.

Last ID: (1715)

## Phases

### Phase 1: Replace per-record temp-file, fsync and link with a batched or segmented write

Intended behavior: an observed-evidence append costs far fewer than the current
~8 syscalls and does not create a temp file, `fsync` and hard-link per record.
Existing evidence stays readable and the restore result after a restart is
unchanged. The storage shape and `fsync` policy come from (1664), the tier from
(1665).

Deferred scope: the `wsagent/record.go` `create_temp` and `atomic_replace`
live-snapshot sites unless the design shows they share the fix; broader
snapshot semantics.

Verification boundary:
- Repeat the 60 s `file_io_site:*` capture on the same workload; the
  `observed.go` `stat` and `create_temp` counts (46 each in the baseline)
  should fall to near zero, with a before and after count of file operations
  per appended record.
- Tests for restart restore, torn-tail recovery and reading data written by the
  previous layout.
- A Windows after capture on the heavy-security-software baseline.

### Result (45a615cb9) - 2026-11-29

Implemented in `wslive/observed.go` (`createObserved`), decisions (1664),
(1665) and (1715)=a. Layout unchanged (T0).

Per appended record, happy path (counted by `wsstate` and pinned by
`TestAppendObservedHappyPathFileTouches`):

| | before | after |
|---|---|---|
| counted `stat` | 1 | 0 |
| counted `create_temp` | 1 | 0 |
| counted `open_file` | 0 | 1 |
| syscalls (stat, create, chmod, write, fsync, close, link, unlink) | ~8 | 3 (open, write, close) |
| `fsync` / `link` / `unlink` | 1 / 1 / 1 | 0 / 0 / 0 |

The first record of a session also pays one failed create plus `MkdirAll`.
Directory prune behavior is unchanged.

`BenchmarkAppendObserved` (macOS, 3000 records, distinct agents):
before 5,490,430 ns/op, after 102,378 ns/op (1342 B/op, 18 allocs/op).

Tests (`observed_lean_write_test.go`): lean write and fold restore, first-write-
wins on a valid file, recovery from 0-byte and truncated-JSON files, legacy
files read beside new ones, `ObservedCache` sees a new write via the
directory mtime, file-touch counters. `go build`, `go vet`, `GOOS=windows go
vet`, `go test ./internal/wslive/...`, `wsagent -run "Observed|Live"` and
`mcp -run "Observed|Live"` all pass.

Not done: the Windows after capture and the 60 s live `file_io_site:*`
recapture.


## Resolution (2026-12-12)

P1 45a615cb9 followed by 261208-wslive-model-evidence-append-only-ndjson-log (db60a9aa7c), removing AppendObserved in favor of observed_log.go.
