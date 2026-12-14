---
title: "화이트보드 세대 캐시 상태 이벤트·CoW 스냅샷 복제 및 토픽별 타임라인 캐시"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: parallel backend pprof track
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: parallel backend pprof track
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d1a99bccecc980e7
sage-review-completeness-reviewed: d1a99bccecc980e7
completed: 2026-12-14
---

# wswhiteboard Generation-Cached State Events, CoW TopicDoc Clone, and Per-Topic Timeline Cache

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`) identified heavy redundant scanning, deep slice cloning, and full-board projection rebuilds in `agents-plugin-tool/internal/wswhiteboard` on large boards (~500 topics):

1. **Repeated full-board scans on `stateEvents()` and `PeekNotify`:** Calling `(*State).stateEvents()` (`agents-plugin-tool/internal/wswhiteboard/topic_state.go:80-95`) and `BoardDB.PeekNotify` (`agents-plugin-tool/internal/wswhiteboard/board_notice.go:325-350`) triggers 6× full-board `stateEvents()` scans per nudge (`board_notice.go:119,120,134`; `waiting_on.go:89,205,212`) and calls `ensureFullLocked` (`agents-plugin-tool/internal/wswhiteboard/board_db_display.go:283-315`) unconditionally when `notifyCandidateLocked()` is true, even when the board generation has not changed.
2. **Full deep slice copies on every write (`State.clone()` / `BoardDB.UpdateWithBundles`):** `agents-plugin-tool/internal/wswhiteboard/board_db_write.go:76,90` calls `State.clone()` (`agents-plugin-tool/internal/wswhiteboard/entry_json.go:118-169`) twice per commit, deep-cloning every `TopicDoc.Entries` slice across all ~500 topics even when a write mutates only a single topic, creating multi-megabyte heap churn per whiteboard update.
3. **Full `timelineViewFacts` and `displayProjectionLocked` recomputation:** Commits clear `b.displayProjection` (`agents-plugin-tool/internal/wswhiteboard/board_db_write.go:143-144`), forcing `displayProjectionLocked` (`agents-plugin-tool/internal/wswhiteboard/board_db_display.go:388-424`) to rebuild `boardMetadata` and the full `[]displayTopic` slice across every topic, while `buildViewFacts` (`agents-plugin-tool/internal/wswhiteboard/view.go:767`) recomputes `timelineViewFacts` (`agents-plugin-tool/internal/wswhiteboard/timeline_view.go:125`) across every topic on each `BuildProjectedView` (`agents-plugin-tool/internal/wswhiteboard/projection.go:220-248`) render instead of caching per-topic facts and updating projections incrementally.

## Decisions

- **(3841)=a (parallel backend optimization track 3 of 3):** Implement generation-cached `stateEvents`/`PeekNotify`, copy-on-write (CoW) immutable `TopicDoc.Entries` slices, and per-topic cached `timelineViewFacts` + incremental `displayProjectionLocked` in an isolated worktree independent of `wsdashboard` and `wsauditstore`.
- **Generation-cached `stateEvents` and `PeekNotify`:**
  - Cache derived `stateEvents` and `PeekNotify` results on `BoardDB` keyed by the board's monotonic generation counter (invalidated incrementally on writes).
  - Avoid the repeated full-board rescans on `PeekNotify` when cached notification state already covers the current generation. Under (3863), a cold lazy board's first `PeekNotify` still runs `ensureFullLocked` once.
- **(3862) Commit-path-only Copy-on-Write (CoW) `TopicDoc.Entries`:**
  - `State.clone()` (`agents-plugin-tool/internal/wswhiteboard/entry_json.go#L118-L169`) stays a zero-aliasing copy. `TestStateCloneSharesNothing` (`state_clone_test.go#L234-L331`, `d1447b43`) and the detached-copy contract of `Snapshot()`/`State()` callers are unchanged.
  - A new commit-path-only CoW clone helper serves `updateLockedWithBundles` (`board_db_write.go#L76,L90`).
    - It treats committed `TopicDoc.Entries` slices, and the immutable entry structs within them, as shared immutable backing, with capacity clipped to `entries[:len:len]` so `append` never aliases across snapshots.
    - A copy-on-first-write topic accessor allocates and copies a topic's `Entries` only when the transaction mutates that topic. Every in-place mutation site uses the accessor, including `topic_state.go#L358` and `mcp/whiteboard_inputs.go#L29`.
  - The second clone at `board_db_write.go#L90` exists for the detached-callback contract. It deep-copies only the topics the transaction changed, and only after the implementation shows that no callback retains `work` past `fn`. Otherwise it stays a full `State.clone()`.
    - Design review found the precondition fails today: the MCP mutate path assigns the working pointer to `record.Whiteboard`, and it survives past `fn` (`mcp/whiteboard_store.go#L143-L146`). So the fallback applies, and the second clone stays a full `State.clone()` unless this ticket removes that retention. Benchmark expectations count one CoW clone plus one full clone per commit.
  - `coalesceCreated` (`history_items.go#L78-L106`) rebuilds every topic's `Entries` slice on every Apply. It must skip topics with nothing to coalesce, or unmutated topics cannot reach zero entry-slice allocation.
  - Rejected: making `State.clone()` CoW everywhere and rewriting `TestStateCloneSharesNothing`. That reverses `d1447b43` and removes detached-copy isolation from every `Snapshot()`/`State()` caller.
- **Per-topic `timelineViewFacts` and incremental `displayProjectionLocked`:**
  - Cache `timelineViewFacts` per topic, keyed per (3864), and update `displayProjectionLocked` incrementally for changed topics rather than scanning all 500 topics on every update.
- **(3863) `stateEvents`/`PeekNotify` cache keys:**
  - `stateEvents` depends only on `State`, so it is cached on `BoardDB` keyed by `(b.generation, b.full)`. `ensureFullLocked` (`board_db_display.go#L283-L315`) replaces `b.state.Topics` in place without bumping `generation`, so `full` is part of the key.
  - The `planNotice` result is cached per `(generation, full, noticeRevisionLocked(), topicDirs revision, reply)` and reused only while `now` is before its cached `next` deadline. `PeekNotify` passes `dirs=b.topicDirs` into `planNotice` (`board_notice.go#L107,L337`), so the key includes it. Because a map mutated in place keeps its pointer identity, the key uses a `topicDirs` revision counter bumped on every `topicDirs` mutation, not pointer identity. The key may drop it only if the implementation proves every `topicDirs` mutation also bumps `generation`. `planNotice` output cannot change before its own next deadline unless the key changes.
  - `planUnblocked` re-runs on every call with the caller's `TicketResolver` (`waiting_on.go#L166`), over the cached `stateEvents`. External ticket state has no revision to key on.
  - Every cache is in-memory only. A cold `OpenBoardDBLazy` board still runs `ensureFullLocked` on its first `PeekNotify`, and nothing is persisted to `display_summary`, which keeps T0. Once a board is full, `ensureFullLocked` is already a no-op (`board_db_display.go#L284-L286`). The measurable win is therefore the avoided rescans, not avoided loads.
  - Rejected: caching `TicketResolver` results (no invalidation signal); persisting notice plans in `display_summary` (schema/T-tier change).
- **(3864) `timelineViewFacts` per-topic cache key:** Key each topic's cached facts by that topic's entry revision, its `State.Items` revision, a new `BoardDB.holdRev`, and `in.Location`.
  - The per-topic entry revision, the `Items` revision, and `holdRev` do not exist yet. This ticket creates them.
  - `holdRev` bumps on every hold change and never bumps `b.generation`. That covers `SetHold`/`SetHolds` (`board_db_holds.go#L52,L232`), commit-time hold clears (`boardHoldClears`, `board_db_holds.go#L191-L215`, applied at `board_db_write.go#L105-L113`), and the `LoadArchive` holds reset (`board_db_archive.go#L162`).
  - Cross-topic invalidation: input batch headers stamped on one topic render on other topics' rows that share the batch `Seq` (`timeline_view.go#L172-L176`, `board_db_display.go#L326-L337`). A complete batch-`Seq` to topics index, which `b.inputTopics` (`board_db.go#L76`) is not, marks every topic sharing a changed topic's input batch `Seq` as dirty.
  - Concurrency: projections are read lock-free through the `displayRead` atomic (`board_db_display.go#L377-L381`). The per-topic facts cache is therefore immutable per published projection: a new projection carries a new map that reuses unchanged entries. It is never mutated in place.
  - Rejected: bumping `generation` on `SetHold`. `97d32fef` deliberately keeps holds from nudging agents through `WhiteboardStores.changed`.
- **(3865) Incremental `displayProjectionLocked`:** On commit, rebuild `[]displayTopic` entries only for `boardRowsDelta`'s `changedTopics` (`board_db_write.go#L91`) and for topics whose `holdRev`-dependent facts changed, and reuse the prior projection's entries for every other topic. `boardMetadata` is recomputed on each rebuild. A topic create, rename, or delete, a `LoadArchive`/reload, or a schema reset forces a full rebuild. `DisplayTopics(names)` filters the same projection instead of building a separate one.
  - Rejected: a separate per-call filtered projection (duplicates the cache and its invalidation).
- **Compatibility tier: T0 transparent.** Purely in-memory Go caching and CoW slice sharing inside `agents-plugin-tool/internal/wswhiteboard`; SQLite schema, JSON/XML wire output, MCP `whiteboard.query`/`whiteboard.update` contracts, and rendered HTML/JSON stay byte-identical.
- **Rejected:** Mutable in-place updates without `entries[:len:len]` capacity clipping (risks silent cross-snapshot slice aliasing on rollback/failed batch); changing whiteboard SQLite schema or external wire format.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **CoW rollback safety:** Failed or partial `UpdateWithBundles` transactions MUST leave the committed `State` and all shared `TopicDoc.Entries` slices completely untouched (enforce 3-index slice capacity clipping `s[:n:n]` and verify with mutation/rollback `-race` tests).
- Preserve exact deterministic ordering and byte-for-byte output parity of `stateEvents`, `PeekNotify`, `queryEntriesLocked`, `timelineViewFacts`, and `displayProjectionLocked` across all existing whiteboard golden/contract tests.

## Prior Decisions

- 6a36b5df (2026-12-12, commit): "Part of owner-authorized live Fix Sprint on develop targeting the remaining 718 MB live heap (1.76 GB RSS) and ~48% CPU / 92 GB alloc churn measured on PID 46800 (HF5)." — bearing: supports
- 261206-feat-whiteboard-units-first-tail-projection-and-range-history (2026-12-06, commit): "Retain the held SQLite handle and lazy-load complete history only for legacy accessors/writers, audit, explicit mockup GC and background PeekNotify." — bearing: constrains
- dd522f5e (2026-12-06, commit): "Move the existing ownership clone before summary/index construction and reuse that same owned State at commit; adding another full clone would violate the requested allocation discipline." — bearing: constrains
- 4b1e3728 (2026-12-06, commit): "Metadata is cloned separately and immutable entry payloads are shared, avoiding a deep ledger clone." — bearing: supports
- 04b6eed6 (2026-12-06, commit): "Kept State lifecycle/relation/query helpers authoritative and introduced internal fact-consuming adapters instead of changing their shared semantics" — bearing: constrains
- d1447b43 (2026-11-28, commit): "TestStateCloneSharesNothing walks State by reflection and also fails if fullCloneState leaves any pointer/slice/map field unpopulated" — bearing: constrains (kept by (3862))
- 97d32fef (2026-11-26, commit): "SetHold writes only item_holds in one WAL tx without bumping generation/Revision() so WhiteboardStores.changed never nudges agents" — bearing: constrains
- c53ced63 (2026-11-14, commit): "numeric board-global eN order across closed histories, raw clone retention and actual historical-writer tests are explicit." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/topic_state.go, board_notice.go, board_db_write.go, entry_json.go, board_db_display.go, timeline_view.go, view.go, board_db_archive.go, board_db_holds.go, history_items.go; agents-plugin-tool/internal/mcp/whiteboard_inputs.go (in-place `Entries[ei]` mutation inside an update callback, which must route through the CoW accessor) |
| scope.surface | internal | T0 internal caching and CoW slice sharing in agents-plugin-tool/internal/wswhiteboard; SQLite schema, wire JSON/XML, and MCP contracts unchanged |
| scope.new_public_symbol | no | none; optimizes existing BoardDB, State, PeekNotify, UpdateWithBundles, displayProjectionLocked, and timelineViewFacts |
| scope.new_type_contract | no | none; internal cache fields and CoW clone helpers only |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/board_notice_test.go, state_clone_test.go, state_clone_bench_test.go, board_db_display_test.go, timeline_view_test.go, view_test.go |
| complexity.reuse_points | confirmed | BoardDB.noticeRevisionLocked, BoardDB.displayProjection, buildBoardDisplay, State.clone, boardRowsDelta, and timelineViewFacts |
| complexity.side_effect_risk | high | CoW slice aliasing on rollback or in-place Entry mutation, and cache coherence across SetHold, now, TicketResolver, and LoadArchive |
| risk.correctness | high | CoW rollback/aliasing hazards and cache invalidation across SetHold without generation bump, now advances, TicketResolver, and LoadArchive |
| risk.fit | moderate | (3862) scopes CoW to a commit-path helper, so State.clone and TestStateCloneSharesNothing stay intact; every in-place mutation site inside update callbacks (including mcp/whiteboard_inputs.go) must adopt the copy-on-first-write accessor |
| risk.test | moderate | requires -race CoW rollback tests, 500-topic golden parity tests, and w5090 benchmarks skipping unfiltered -tags browser suites |
| risk.security_or_contract | low | T0 internal-only Go caching and CoW slice sharing; no SQLite schema, wire format, auth, or MCP contract changes |

## Phases

### Phase 1: Generation-Cached Events/PeekNotify, CoW Cloning, and Incremental Topic Projections

1. **Generation-cached `stateEvents` and `PeekNotify` (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Add the (3863) caches on `BoardDB`: `stateEvents` keyed by `(generation, full)`, and `planNotice` keyed by `(generation, full, noticeRevision, topicDirs revision, reply)` and valid until its `next` deadline. `planUnblocked` re-evaluates per call. These remove the 6× full-board rescans per nudge. Cold lazy boards still run `ensureFullLocked` once.
   - Maintain cache validity across write commits, batch updates, and `whiteboard.load` / reload paths.
2. **CoW `TopicDoc.Entries` sharing (`agents-plugin-tool/internal/wswhiteboard/board_db_write.go:76,90`, `agents-plugin-tool/internal/wswhiteboard/entry_json.go:118-169`):**
   - Per (3862), add a commit-path-only CoW clone helper for `updateLockedWithBundles`. It shares unmutated topics' `Entries` with 3-index full-slice expressions (`[:len:len]`), so those topics incur zero entry-slice allocation. A copy-on-first-write topic accessor copies a mutated topic's slice before mutating it. `State.clone()` and `TestStateCloneSharesNothing` stay unchanged.
   - Audit every in-place mutation of `TopicDoc` fields and entry elements to guarantee copy-before-mutate safety on both commit and rollback paths.
3. **Per-topic `timelineViewFacts` cache and incremental `displayProjectionLocked`:**
   - Cache `timelineViewFacts` per topic with the (3864) key, including the new `holdRev`, which every hold change bumps without touching `generation`: `SetHold`/`SetHolds`, commit-time hold clears, and the `LoadArchive` holds reset. Update `displayProjectionLocked` incrementally per (3865), with a full rebuild on topic create/rename/delete, load/reload, and schema reset.
4. **Tests, benchmarks, and verification (`w5090`):**
   - Unit + `-race` tests verifying: `PeekNotify` and `stateEvents` hit cache without `ensureFullLocked` on unchanged generation and immediately reflect mutations; `holdRev` advances on every hold change (`SetHold`, `SetHolds`, commit-time clears, `LoadArchive`) and refreshes affected timeline facts; cross-topic input batch changes refresh dependent topics; `coalesceCreated` leaves unmutated topics' `Entries` backing untouched; CoW clone rollback leaves prior snapshot immutable under concurrent reads (`-race`); incremental `displayProjectionLocked` / `timelineViewFacts` match full-recompute output identically across a 500-topic fixture; benchmark confirming major alloc/op and ns/op reduction on 500-topic single-topic update and `PeekNotify`.
   - Run `go vet ./...` and `go test -race ./internal/wswhiteboard`, plus targeted `go test -race ./internal/mcp -run Whiteboard` because `mcp/whiteboard_inputs.go` adopts the CoW accessor, from `agents-plugin-tool` on `w5090` (skipping unfiltered `-tags browser` per fast-verification policy).

### Result (f12b19cc) - 2026-12-14

What landed:
- `76fba057` (Workstream 1 — generation-cached `stateEvents` & `PeekNotify` per `(3863)`):
  - Added `boardStateEventsCache` on `BoardDB` keyed by `(generation, full)` caching parsed `stateEvent` slices, topic states, waiting declarations, hourly epoch, unblocked receipts, and open owner asks; cleared on write commits, `LoadArchive`, and `ensureFullLocked` (which also clears `noticeRevisionState`).
  - Added `topicDirsRev` bumped on every `b.topicDirs` assignment/mutation (`CreateBoardDBWithBundles`, `openBoardDBHandle`, `LoadArchive`, `importState`, `loadMode`, `updateLockedWithBundles`).
  - Cached non-due `planNotice` results per `(generation, full, noticeRevisionLocked(), topicDirsRev, reply)` with valid `[notBefore, next)` window reuse while keeping `planUnblocked` live per call over cached `stateEvents` with the caller's `TicketResolver`.
  - Refactored `State.planNotice` and `State.planUnblocked` to scan `stateEvents` once instead of 6× and guarded `json.Unmarshal` on empty `BoardNotice`/`UnblockedReceipt`.
  - Added cache-hit, cold-lazy load, invalidation, clock-skew, live `TicketResolver`, and uncached parity tests in `board_notice_test.go`.
- `66867f11` (Workstream 2 — commit-path CoW `TopicDoc.Entries` clone per `(3862)`):
  - Preserved `State.clone()` and `TopicDoc.clone()` as zero-aliasing deep copies (`TestStateCloneSharesNothing` and `Snapshot()`/`State()` contracts untouched).
  - Added commit-path-only `TopicDoc.cloneCoW()` and `State.cloneCoW()` clipping non-empty `Entries` via `[:len:len]` and copy-on-first-write `TopicDoc.MutableEntries()` / `State.MutableTopicEntries(topic)`.
  - Adopted `cloneCoW()` in `updateLockedWithBundles` (`board_db_write.go:76`, keeping `work.clone()` at line 91 per `(3862)`), `applyCommands` when `!state.shared` (`store.go:725`), and `update_summaries.go:187`.
  - Routed in-place `Entry` mutations through `MutableEntries()`/`MutableTopicEntries()` in `topic_state.go`, `reply_pairing.go`, and `mcp/whiteboard_inputs.go`; optimized `coalesceCreated` (`history_items.go`) to skip unmutated topics with zero entry-slice allocations.
  - Added CoW sharing/clipping, mutation isolation, `coalesceCreated` skip, rollback `-race` tests (`state_clone_test.go`), and `TestStampBoardInputsCoWIsolation` (`mcp/whiteboard_inputs_test.go`).
- `43c633b1` (Workstream 3 — `holdRev`, incremental `displayProjectionLocked`, and immutable per-topic `timelineViewFacts` cache per `(3864)`/`(3865)`):
  - Added `holdRev` bumped on every hold mutation without bumping `generation` (`SetHold`, `SetHolds`, commit-time hold clears, `LoadArchive`, `loadHoldsLocked`), plus monotonic per-topic `topicEntryRev` and `topicItemsRev`.
  - Added complete `batchSeqTopics` / `topicBatchSeqs` index updated only after `tx.Commit` so cross-topic input batch `Seq` updates dirty only dependent topics without 500-topic DeepEqual sweeps.
  - Made `displayProjectionLocked` incremental for non-structural updates and hold changes (rebuilding only dirty `displayTopic` rows and recomputing `boardMetadata` with map-indexed doc lookups), forcing full rebuild on create/rename/delete/reorder/`LoadArchive`/reset, and filtering warm projections in `DisplayTopics(names)` while keeping cold lazy `DisplayTopics` scoped to requested rows.
  - Added immutable per-topic `timelineViewFacts` caching on `BoardDisplayProjection` keyed by `(entryRev, itemsRev, holdRev, loc)` (bounded to 4 distinct `*time.Location`s, lock-free warm snapshot publication via `atomic.Pointer`, clipped cached slices).
  - Added 500-topic full-vs-incremental HTML/View golden parity, `holdRev`, cross-topic batch `Seq` invalidation + rollback, warm/cold `DisplayTopics`, and concurrent `-race` tests (`board_db_display_test.go`).
- `2239b120` & `baa8b58f` (500-topic benchmarks):
  - Added `board_500_bench_test.go` (`BenchmarkBoardDB500Clone`, `BenchmarkBoardDB500PeekNotify`, `BenchmarkBoardDB500SingleTopicUpdate`, `BenchmarkBoardDB500BuildView`) with pre-migrated legacy content panels and per-topic batch sequences.
- `f12b19cc` (CoW callback contract & test alignment):
  - Documented the `BoardDB.Update`/`UpdateWithBundles` CoW `TopicDoc.Entries` callback contract in `board_db_write.go` and updated `TestBoardDBRejectsEntryRewriteOrRemoval/rewrite` (`board_db_write_test.go`) to detach via `MutableEntries()` before testing append-only rewrite rejection.

Decisions & deviations:
- Local `exec.lock_profiles` is empty on this host (`""`), so all verification and benchmark commands ran locally via `ws/exec.locked` without a machine-local `profile` (standing host-neutral guidance `(3909)=a`).
- `TestBoardDBRejectsEntryRewriteOrRemoval/rewrite` previously wrote directly to `state.Topics[0].Entries[0].Text` inside `board.Update`, which bypassed the `(3862)` CoW callback contract and mutated committed `b.state` in place; updated to call `state.Topics[0].MutableEntries()[0].Text = "changed"` and documented the contract on `BoardDB.Update`/`UpdateWithBundles`.

Verification (from `agents-plugin-tool/`, `env -u WS_MCP_NAMESPACE`, on `f12b19cc`):
- `go vet ./...` && `GOOS=windows go vet ./...`: PASS
- `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`: PASS (`3.976s`)
- `go test -race -count=1 -timeout 25m ./internal/wswhiteboard`: PASS (`633.781s`)
- `go test -race -count=1 -timeout 20m ./internal/mcp -run Whiteboard`: PASS (`126.926s`)
- `go test -race -count=1 -timeout 15m ./internal/wsdashboard -run Whiteboard`: PASS (`11.630s`)
- `GOMAXPROCS=2 go test -race -count=5 -timeout 20m -run 'TestBoardDBDisplay(500Topic|CrossTopic|TopicsFilters|TimelineCache|OwnsSelected|ScopeAndLookup)|TestBoardDBHoldRev|TestBoardDBPeekNotify|TestCoW|TestCoalesceCreated|TestBoardDBRejects|TestBoardDBUpdateDelta|TestBoardDBHolds' ./internal/wswhiteboard`: PASS (`196.246s`)
- `go test -bench=BenchmarkBoardDB500 -benchmem -benchtime=200ms -run=^$ ./internal/wswhiteboard` (Apple M3 Max):
  - `BenchmarkBoardDB500Clone/full_clone-16`: `1440903 ns/op`, `4472441 B/op`, `4822 allocs/op`
  - `BenchmarkBoardDB500Clone/cow_clone-16`: `119666 ns/op`, `283928 B/op`, `1820 allocs/op` (~12.0× faster, ~15.8× less alloc bytes)
  - `BenchmarkBoardDB500PeekNotify/uncached_state-16`: `23490796 ns/op`, `34944714 B/op`, `103144 allocs/op`
  - `BenchmarkBoardDB500PeekNotify/cached_board_db-16`: `8619 ns/op`, `936 B/op`, `7 allocs/op` (~2725× faster, ~37334× less alloc bytes)
  - `BenchmarkBoardDB500BuildView/full_build_view-16`: `64444354 ns/op`, `199477174 B/op`, `410618 allocs/op`
  - `BenchmarkBoardDB500BuildView/projected_cached-16`: `12774632 ns/op`, `65802262 B/op`, `57671 allocs/op` (~5.0× faster, ~7.1× fewer allocs)
  - `BenchmarkBoardDB500SingleTopicUpdate/update_only-16`: `104704469 ns/op`, `70417436 B/op`, `244965 allocs/op`
  - `BenchmarkBoardDB500SingleTopicUpdate/update_and_projected_view-16`: `75902528 ns/op`, `140309816 B/op`, `305202 allocs/op`
- Reviews: parallel `code-review-lite` (`clean`, Remaining: none) and `code-review-performance:medium` (`clean`, Remaining: none) over `5d479160e246..f12b19cc37e3`.
