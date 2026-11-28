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

#### Edition (bf50eb0d5) - 2026-11-29

Fixes for the `agy.large` review of `171ae4c8d`. The `### Result` above and the
phase plan stay as written; where this section differs, this section governs.

- **Registry safety (Critical).** `liveReplyIDs` no longer calls `s.dirs()`, so
  a sweep never creates `sessions/`. It stats `sessions/` and `keys/` and returns
  `(nil, false)` when both are absent or hold zero live keys. `SweepArtifacts`
  also requires `LiveKnown && len(Live) > 0 && !Live[name]` before it removes a
  retired board, so an empty registry can never authorize removal. Tests cover
  a missing and an empty `sessions/`, and `LiveKnown:true` with an empty `Live`.
- **Admission, DB-first, links (Critical).** `WhiteboardStores.trySweepDir`
  reserves a slot (`users:1`, `slot.mu` held), so `useDirectory` waits during the
  removal and then opens whatever is left. A folder already in `s.slots` is
  skipped. `removeRetiredBoard` deletes `.board.sqlite`, `-wal` and `-shm` first
  and aborts on failure, so `pending.json` is never stripped from a board whose
  DB remains. Backup entries, board entries and legacy children are `Lstat`
  checked (`ModeSymlink|ModeIrregular`) and trees are pre-scanned with
  `plainTree`: symlinks and junctions are skipped, never followed.
- **Render memo (Important).** `boardMemoBase` folds a fingerprint of the sorted
  mockup ids and hashes (`boardMockupFingerprint`), following the `boardHeld`
  pattern. A background prune therefore re-renders `data-mockup-src` as
  `mockup-missing` on the next refresh without a board write. The per-topic memo
  already folded each panel's `MockupSrc`. Test:
  `TestWhiteboardMockupPrunedBundleRerendersFallbackOnRefresh`; removing the
  fold makes it fail.
- **Budget semantics (Important).** This supersedes the sentence "newest 2 per
  open panel are never budget-evicted" in `## Decisions`. "Newest 2" applies to
  age-based pruning only. For the 256 MiB budget, a bundle of rank >= 1 within an
  open panel is eligible for eviction, and only rank 0 (the newest) of an open
  panel is never budget-evicted. The code already behaved this way.
- **Idle yield (Important).** `pruneMockups(checkIdle)`: `backgroundCheckpoint`
  passes `true`, the public `PruneMockups()` passes `false`. At each batch
  boundary, and before the trailing PASSIVE checkpoint, a check-idle pass stops
  when `time.Now()` is before `b.checkpointDue` (read under `b.mu`). It still
  fires `OnMockupPrune`. There is no explicit timer re-arm: the interactive
  update that moved `checkpointDue` already armed the idle timer through
  `armCheckpointLocked`, so the remaining victims go in the next idle pass.
  Test: `TestMockupGCBackgroundPassYieldsToInteractiveUpdate` (20 expired
  bundles: 8 removed, yield, then the next idle pass removes the other 12).
- **Legacy files (Minor).** Age comes from the `pending.json` mtime, and a
  regular `.board.sqlite` is still required. Legacy files of an open migrated
  board may now be swept, since `BoardDB` never reads them after the sentinel.
  `.board.sqlite*` and `pending.json` are never touched by that sweep.
- **Logging and backups (Minor).** `SweepArtifacts` logs through
  `boards.options.Logf`. `backupBoardID` requires the `retiredBoardID` shape and
  a non-empty stamp. `boardNewestTouch` receives the injected `now`.
- **Compatibility test correction.** The Result's "(incl. `board_db_compat_test.go`)"
  was overstated: `TestBoardDBHistoricalCompatibility` skips unless
  `WS_COMPAT_OLD_8CD` or `WS_COMPAT_ZIP_SOURCE` is set, and neither was set in
  the earlier run or this one. Historical-writer compatibility is therefore not
  re-verified by these runs.
- **Verified in this fix** (`-race` unless noted): `go build ./...`,
  `go vet ./...`, `GOOS=windows go vet ./...`; `go test ./internal/wswhiteboard/...`
  (full package, ok); `go test ./internal/mcp -run 'TestWhiteboard|TestDashboard|TestSession|TestBoard'
  -skip 'TestDashboardCatalogTierRoutingMutation|TestDashboardSettingsCatalog|TestDashboardSettingsUICatalog|TestDashboardTierRoutingView|TestSessionKeyResolvesRoot'`
  (ok); `go test ./internal/wsdashboard -run 'TestMockup|TestBoard'` (ok). The
  skipped names fail for reasons outside this change: ten catalog and tier-routing
  tests need `generated/inventory.json` (embedded workflow packages not
  generated here), and `TestSessionKeyResolvesRoot` races on `Server.intake` in
  `ServeStdio` (`server.go`, not touched by this diff).
