---
title: 화이트보드 아티팩트 보관·정리(GC) 정책 도입
sage-review-design: required
sage-review-completeness: required
completed: 2026-11-29
---

# 화이트보드 아티팩트 보관·정리(GC) 정책 도입

## Background

The memory-first whiteboard board store keeps every mockup snapshot forever and
leaves every migration by-product on disk:

- `mockup_bundles` rows in each board's `.board.sqlite` (zip BLOBs) only ever
  grow, so `ExportArchive` eventually trips `archiveMaxBytes` (128 MiB,
  `wswhiteboard/folders_archive.go`) and a board file grows without bound.
- A migrated legacy folder keeps `t*/`, `_mockups/`, `meta.json` and
  `committed.json` next to the DB indefinitely.
- `LoadArchive` backups (`<id>.bak-*`, `<id>.backup-*`) accumulate.
- Retired session board folders (`ai-docs/whiteboards/<reply-id>/`) are never
  removed after their session ended.

Entries and panels stay strictly append-only and immutable; only the derived
mockup bundle BLOBs and by-product files are collected.

## Decisions

- `(1694)=b`: open topics keep the latest 2 bundles per (topic dir, panel id);
  older superseded bundles are pruned after 7 days. Closed topics prune every
  bundle 14 days after the topic closed. Age basis is the entry `At`; the close
  time is the last "Topic closed." system entry (fallback newest entry).
- `(1695)=a` plus a per-board budget of **256 MiB** (`WS_WHITEBOARD_BOARD_BUDGET_BYTES`
  overrides it): when live DB bytes exceed the budget, evict the oldest
  closed-topic bundles first, then the oldest superseded (rank >= 1)
  open-topic bundles. The newest 2 per open panel are never budget-evicted.
- Migrated legacy files are removed only when `.board.sqlite` and
  `pending.json` (`schema_version` 3) both exist and the DB (and WAL) is
  older than 14 days. `pending.json` is **never** deleted: it is what keeps a
  pre-DB binary refused with "newer schema_version 3"
  (`wswhiteboard/folders.go:231-246`).
- Backups keep the newest 2 per board id, remove those older than 14 days, and
  never touch one younger than 24 hours.
- A retired session board folder is removed only when its session is absent
  from the registry (liveness known), the process does not hold it open, it
  carries board authority files, its id has reply-id shape, and nothing in it
  was touched for 30 days. Non-board folders such as `shots/` never match.
- Triggers: zero GC I/O on interactive Apply/Read/page render. Directory
  sweeps run once per project/cache pair in the existing background goroutine
  (`mcp/whiteboard_retirement.go` `afterOpen`); mockup pruning runs from the
  existing idle checkpoint timer (`BoardDBCheckpointIdle`, `backgroundCheckpoint`
  in `wswhiteboard/board_db_lifecycle.go`) in batches of at most 8 rows per
  short transaction, releasing `b.mu` between batches, followed by a PASSIVE
  checkpoint. No VACUUM/auto_vacuum: freed pages are reused, the file does not
  shrink.
- **Compatibility Tier T0 (patch-safe).** No new tool, argument, stored field
  or schema: the `mockup_bundles` schema is untouched and only rows are
  deleted. Sources: rows are read by id with a missing-bundle fallback
  (`wswhiteboard/mockup.go` `matchMockupBundles`; `mockup-missing` render),
  `ExportArchive` copes with absent bundles (`wswhiteboard/board_db_archive.go:18-39,256-294`),
  bundles are inserted with `entry_id` references only
  (`wswhiteboard/board_db_write.go:161-194`), and legacy cleanup keeps the
  schema-3 sentinel (`wswhiteboard/folders.go:231-246`;
  release-compatibility scenario 11 stays a read boundary for old readers).
  An old binary that opens a pruned board sees the same `mockup-missing`
  fallback a never-snapshotted panel gets. Documented trade-off: the manual
  rollback "delete `pending.json` and `.board.sqlite` to restore the legacy
  board as at import" no longer restores legacy files older than 14 days.

## Constraints

- Pruning does not bump the board generation, so an already rendered page keeps
  its stale frame (or gets 404 on the mockup routes) until its next refresh.
- The board file size does not shrink after pruning; space is reused.
- `ExportArchive` of a pruned board must succeed and round-trip; pruning is
  what brings an oversized board back under `archiveMaxBytes`.

## Phases

### Phase 1: Retention and sweep policy

Implement the mockup bundle pruner (`wswhiteboard/board_db_mockup_gc.go`),
directory artifact sweep (`wswhiteboard/artifact_gc.go`), idle-timer and
background-sweep wiring, the daemon mockup-cache eviction hook, and tests:
open-topic retention, closed-topic pruning with `mockup-missing` fallback,
404 routes, `ExportArchive` round-trip, budget eviction order, legacy cleanup
preserving `pending.json`, backup cap, retired-board cleanup preserving live
sessions and `shots/`, and zero GC I/O on interactive calls.

### Result (b5f286bbf) - 2026-11-29

Implemented as planned, no deviations from the decisions above.

- `wswhiteboard/board_db_mockup_gc.go`: `PruneMockups` plans victims from memory
  (closed-expired, superseded-expired, then budget order) and deletes
  `mockup_bundles` rows only, <= 8 per transaction, releasing `b.mu` between
  batches; keeps `b.mockups`/`b.mockupRoots`/new `b.mockupSizes` in sync and
  fires `OnMockupPrune(dir)` outside the lock, which the daemon wires to the
  mockup LRU evictor. Runs from `backgroundCheckpoint` (idle timer) with a
  PASSIVE checkpoint afterwards.
- `wswhiteboard/artifact_gc.go`: `SweepArtifacts` for legacy files, backups and
  retired boards, called from `mcp/whiteboard_retirement.go` in the existing
  one-shot background sweep with registry liveness and held-board checks.
- Tests: `TestMockupGC*`, `TestArtifactGC*` (wswhiteboard),
  `TestWhiteboardArtifactSweepRunsOnceInBackground` (mcp),
  `TestMockupRoutesAnswer404AfterBundlePruned` (wsdashboard). Verified:
  `go build ./...`, `go vet ./...`, `GOOS=windows go vet ./...`, and `-race`
  runs of `./internal/wswhiteboard/...` (incl. `board_db_compat_test.go`),
  `./internal/mcp -run TestWhiteboard`, `./internal/wsdashboard -run 'TestMockup|TestBoard'`
  all pass.
- Known limits (as in Constraints): stale frame/404 until refresh, no file
  shrink, rollback note. `ExportArchive` of a pruned board round-trips, and an
  oversized board exports only after pruning.
