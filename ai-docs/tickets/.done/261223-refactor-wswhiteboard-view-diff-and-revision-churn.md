---
title: "화이트보드 뷰 상태 이벤트·패널 디프·보드 리비전 할당량 절감"
related:
  261214-refactor-wswhiteboard-generation-cache-and-cow-clone: prior wswhiteboard generation-cache and CoW foundation
  261223-refactor-daemon-mailbox-spawn-and-index-idle-churn: parallel daemon heap/churn T0 track 2 of 4
  261223-refactor-wsdashboard-devassets-heap-floor: parallel daemon heap/churn T0 track 3 of 4
  261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn: parallel daemon heap/churn T0 track 4 of 4
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 78a9a0542fc03415
sage-review-design-reviewed: 78a9a0542fc03415
completed: 2026-12-23
---

# wswhiteboard View State-Event Reuse, Panel-Diff Memoization, and Streaming Board Revision

## Background

Profiling figures below are reported incident context; the original Office capture is not attached and was not independently remeasured during ticket population. Implementation must record matched before/after evidence rather than treating these numbers or heap targets as verified acceptance results.

A 5-minute live read-only `pprof` capture on the Office Windows daemon (`PID 22672`, commit `09b32942eb2f`, hottest whiteboard DB `38.3 MB` SQLite with `40,698` entry_seq / `40,145` entries / `618` topics) showed **`~3.55 GB / 5m`** of idle allocation churn in `agents-plugin-tool/internal/wswhiteboard` and its dashboard page caller (`agents-plugin-tool/internal/mcp/dashboard_page.go`), even after `261214-refactor-wswhiteboard-generation-cache-and-cow-clone` landed:

1. **Uncached `stateEvents()` scans outside `PeekNotify` (`+1,447.54 MB / 5m`, `30,993 MB` cum):**
   - `BoardDB.stateEventsCacheLocked` (`agents-plugin-tool/internal/wswhiteboard/board_notice.go:386-398`) is currently consumed only by `PeekNotify` (`board_notice.go:622`).
   - `collectTopicFactsTail` (`topic_facts.go:199-200`) calls `state.TopicStates()` and `state.waitingDeclarations()`, each re-scanning all entries and sorting eligible system entries (`topic_state.go:80-95`) and re-unmarshaling system `TopicState` JSON twice per call.
   - `buildBoardDisplay` (`board_db_display.go:107-113`) calls both `ProjectState(subset)` and `collectTopicFacts(&subset)` on changed subsets, and `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:660,663-664`) calls full `BuildView` twice on link-target visits without reusing `boardDisplay`.
2. **Uncached `streamViewFacts` & `diffPanel` (`+1,379.34 MB / 5m`, `45,317 MB` cum; `diffPanel` alone `30,602.19 MB` cum / 67.5%):**
   - `BoardDisplayProjection`'s per-topic cache (`view.go:892-948`) covers only `timelineViewFacts`; `streamViewFacts` (`view.go:752`, `stream_view.go:282-390`) runs unconditionally across all topics on every view build and invokes `diffPanel(old.Text, e.Text)` only for non-historical panels with a prior version and no mockup (`stream_view.go#L339-L341`) with zero memoization despite immutable SQLite-backed entries.
   - Per `diffPanel` call (`panel_diff.go:25-36`), `(&pageData{}).panelMarkdown().Parser().Parse(...)` builds a fresh goldmark pipeline twice, defeating the per-instance cache (`markdown.go:196-205,251-257`). `unitKey` (`changes.go#L90-L122`) allocates full `strings.Fields` + `strings.Join` copies, `pairBlocks` allocates `(n+1)` slice headers (`changes.go:165-196`), and `pairGap`/`similarity` (`changes.go#L216-L237, changes.go#L277-L305`) runs `strings.Fields` + `map[string]int` allocations O(n·m) times in DP and again during reconstruction.
3. **Full-board `boardRevision()` JSON marshal + pointer-churn memo busting (`+720 MB / 5m` flat idle):**
   - `boardRevision()` (`board_revision.go:13-58`) shallow-copies `Items` and full authority `Entry` structs (retaining panel `Text` strings up to `MaxPanelBytes = 2 MiB`; `entries.go#L23-L25`) and calls `json.Marshal(b)` before SHA-256 hashing.
   - `noticeRevisionLocked` (`board_revision.go:61-67`) caches by `*State` pointer identity only, so any commit (including receipt-only appends excluded by the authority filter at `:40-47`, `board_db_write.go:308,317`) publishes a new `State` pointer and busts the memo for the 30-second nudge reconciler (`internal/mcp/whiteboard_nudges.go:20,372,386`).
   - Three callers bypass the memo entirely: `staleNudge` (`nudge.go:65`, invoked on every `Apply` via `store.go:977`) and `planNotice` / `planNoticeFromParsed` default paths (`board_notice.go:413,423,599,681,693`).

## Decisions

- **(6846)=a (Track 1 of 4 parallel daemon heap/churn T0 tickets):** Optimize `wswhiteboard` view state-event reuse, `streamViewFacts` / `diffPanel` memoization and allocation reduction, and `boardRevision` streaming/authority-generation caching in an isolated T0 internal ticket independent of `wsmailbox`/`wsagent`/`wsdashboard` index, `wsdevassets` heap floor, and `mcp/fs`/`wsrationale`.
- **(6856) (announced):** Compatibility tier T0 transparent & placement as 4 standalone `refactor` tickets in `todo/` (promoting to `ready/` after settlement). Citation: Owner `(6846)=a` (4 independent parallel T0 internal tickets) and `ai-docs/manuals/release-compatibility.md` (pure in-process Go caching, read accessors, and parity-preserving serialization with zero wire, MCP schema, `/mcp` hello, or SQLite/JSON format changes).
- **(6858):** Memoize `diffPanel` by `(priorID, curID, textFingerprint)` in a bounded LRU, share only a stateless goldmark `Parser()`, and optimize `unitKey`/`pairGap`/LCS while preserving older-entry `Diff` parity. Bounded `(priorID, curID, textFingerprint)` LRU + stateless package-level goldmark `Parser()` (mirroring `docParser` at `store.go:72-79`) + hashed `unitKey` + precomputed `pairGap` word sets/similarity cache + flat `[]int32` LCS. Rejected: sharing whole `goldmark.Markdown` or blindly leaving older-window `Diff == nil` - renderers capture mutable `*pageData` (`markdown.go:174,191`), standalone states can reuse entry IDs with modified text, `Mockup` guard must stay before cache lookup (`mockup_test.go:148`), and `HasBody` (`stream_view.go:71`), `board_node_keys.go:50-51,242-244`, `board_bodies.go:70-87`, and `projection_test.go:338` inspect `Diff` on older entries.
- **(6860):** Cache `streamViewFacts` per topic on `BoardDisplayProjection` alongside `timelineViewFacts` using immutable per-projection maps and the existing bounded residency budget. Per-topic immutable `streamViewFacts` caching keyed by `(entryRev, itemsRev, holdRev, loc)` mirroring `261214`'s `timelineViewFacts` cache. Rejected: recomputing `streamViewFacts` unconditionally across all topics on every `BuildProjectedView` render (`view.go:752`) - the chosen caching preserves lock-free `displayRead` atomic publication, clone-on-return isolation, and bounded closed-topic residency.

- **(6876) (technical, auto-confirmed from fact-populator decision gap):** Use a page-independent parse-only panel parser with fresh per-parse state. A dedicated parser factory preserving panelMarkdown grammar over sharing a pageData-bound Markdown instance - diffPanel only consumes the AST; renderer-only footnote options do not justify capturing page state (markdown.go:196-205; panel_diff.go:25-36). Keep a fresh reader/parser context per call, publish no renderer, and never mutate parser options after publication. Verify grammar parity and concurrent use under -race; parser statelessness is an implementation obligation, not a proven result. Rejected: Sharing a mutable pageData/Markdown renderer or changing panel grammar.
- **(6877) (announced, auto-confirmed from fact-populator decision gap):** Preserve Historical eligibility separately from the Older pagination window. Citation: confirmed (6858) requires older-window Diff parity; stream_view.go:334-341 excludes Historical/superseded versions and Mockups before diffing, while stream_view.go:380-385 partitions already-projected rows into Older. Latest eligible panels in Older retain Diff/Prior; Historical versions retain nil Diff. Rejected: Using Older pagination to suppress eligible latest-version diffs, or adding diffs to Historical versions.

- **(6857)=a (Owner reconfirmed 2026-12-23; office-pc-canary p1049, lead digest):** Reuse parsed events only for full committed b.state; derive facts from the actual work/subset otherwise, deep-copy nested TopicState/TopicRun/StateDiagnostic/Targets, and share a facts-in/out ProjectState fold. ReadOutsideLinks builds one full view and synthesizes its closed pass from DeferredTopics while retaining both ordered VisitLinkTargets calls, duplicate links, and equivalent Anchor/Waiters. This supersedes the earlier (6857) scalar-only/cross-state prescription because display rebuilds run on uncommitted work and struct copies alias nested references (board_db_display.go:103-113; board_db_write.go:255; board_db_archive.go:150-165; dashboard_page.go:660-665). Rejected: unsafe scalar-only/cross-state reuse (Option B), and deferring the optimization (Option C).
- **(6859)=a (Owner reconfirmed 2026-12-23; office-pc-canary p1049, lead digest):** Preserve byte-identical boardRevision with exact streaming serialization and an authorityGeneration memo for committed planNotice/PeekNotify consumers only. staleNudge scans stale candidates first and computes streaming boardRevision on the actual post-batch working State only when open >= staleNudgeTopics and stale candidates exist; it then compares/persists that working-state revision. This supersedes the earlier (6859) instruction to plumb the BoardDB memo into staleNudge: applyWork has not published its batch and FolderStore has no BoardDB generation (nudge.go:64-139; store.go:977). Rejected: pre-batch memo reuse with a new whole-batch authority-neutrality proof (Option B), unconditional working-state hashing (Option C), changing revision bytes, or json.Encoder newline changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Persisted revision parity (T0):** `boardRevision()` output MUST remain byte-identical to the legacy `sha256(json.Marshal(b))` hex string across empty/nil slices, sorted map keys, `MetadataRevision`, `RevisionMarkers`, and `dashboardAnswerRevisionPrefix` system entries; prove with golden-vector parity tests.
- **No `*State` pointer-memo leakage:** Never memoize mutable caches directly on detached `*State` values or share mutable `topicFacts` maps (`Inputs`) across concurrent `BuildView` calls.
- **Revision source validity ((6859)=a):** A BoardDB authority memo represents committed state only; staleNudge and other uncommitted/FolderStore work compute from their actual State.
- **Event source validity ((6857)=a):** Reuse parsed events only for full committed b.state; work/subset facts derive from that actual argument and deep-copy nested references.
- **Goldmark concurrency isolation:** Never share a `goldmark.Markdown` renderer bound to `*pageData` across goroutines; only stateless parsers may be shared, verified under `-race`.
- **Bounded RAM residency (`ai-docs/manuals/performance.md` Rules 1 & 9):** Every new cache (`diffPanel` LRU, per-topic `streamViewFacts`) MUST enforce explicit entry and byte caps with O(1) eviction and zero O(N) full-collection threshold sweeps.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Follow unified wait helpers and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

## Prior Decisions

- 261214-refactor-wswhiteboard-generation-cache-and-cow-clone (2026-12-14, Decisions/Result): "(3862) State.clone() stays zero-aliasing; (3863) stateEvents/PeekNotify cached on BoardDB keyed by (generation, full); (3864)/(3865) per-topic immutable timelineViewFacts cache keyed by (entryRev, itemsRev, holdRev, loc) with 4-loc/128-entry/30-closed/4 MiB cap and clone isolation." — bearing: constrains
- 97d32fef (2026-11-26, commit): "SetHold writes only item_holds in one WAL tx without bumping generation/Revision() so WhiteboardStores.changed never nudges agents." — bearing: constrains
- d1447b43 (2026-11-28, commit): "TestStateCloneSharesNothing walks State by reflection and enforces full detached-copy isolation." — bearing: constrains
- 261214-refactor-wswhiteboard-generation-cache-and-cow-clone (2026-12-15, commit): "P1: full display_summary reset (prior=nil, DELETE) now happens only when b.display==nil or LoadedAt changed." — bearing: constrains
- 2a274758 (2026-12-08, commit): "Only initial admission, a board revision change, or the first keyed-owner binding rebuilds related-agent routing." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/board_notice.go, topic_facts.go, board_db_display.go, stream_view.go, panel_diff.go, changes.go, board_revision.go; agents-plugin-tool/internal/mcp/dashboard_page.go |
| scope.surface | cross-module | Existing wswhiteboard view/revision helpers and mcp DashboardSessionSource.ReadOutsideLinks; T0 output parity required |
| scope.new_public_symbol | no | Phase 1 specifies internal cache helpers and existing entry points |
| scope.new_type_contract | no | Phase 1 preserves external formats; internal cache fields and helper plumbing only |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/board_revision_test.go, board_revision_cache_test.go, mockup_test.go, projection_test.go, board_500_bench_test.go |
| complexity.reuse_points | confirmed | stateEventsCacheLocked at board_notice.go#L386-L398; buildTimelines at view.go#L892-L948; noticeRevisionLocked at board_revision.go#L61-L67 |
| complexity.side_effect_risk | high | Cache invalidation and shared parser ownership affect concurrent rendering and persisted revision receipts |
| risk.correctness | high | Exact JSON hash parity and authority invalidation must survive receipts, archive swaps, and detached states |
| risk.fit | moderate | Reuses BoardDisplayProjection caching; sibling mailbox ticket also edits dashboard_page.go in separate methods |
| risk.test | high | Requires independent serialization vectors, race checks, older-window parity, and comparable 500-topic benchmarks |
| risk.security_or_contract | moderate | Revision values persist in entries.entry_json and revision_receipts; byte drift could repeat nudges across versions |

## Phases

### Phase 1: Eliminate Redundant `stateEvents`, `streamViewFacts`/`diffPanel`, and `boardRevision` Allocations

1. **Reuse cached `parsedStateEvents` and remove duplicate view builds (`agents-plugin-tool/internal/wswhiteboard/`, `agents-plugin-tool/internal/mcp/`):**
   - Per (6857)=a, reuse BoardDB parsed events only for full committed b.state; derive events from the actual work/subset during uncommitted rebuilds. Deep-copy nested state/run/diagnostic/target references into detached facts, preserving standalone State.BuildView without State memos.
   - Share one facts-in/out ProjectState fold in buildBoardDisplay. In ReadOutsideLinks build one full view, synthesize the closed pass from DeferredTopics, and retain both ordered VisitLinkTargets calls including duplicate links and Anchor/Waiters equivalence per (6857)=a.
2. **Optimize and cache `streamViewFacts` and `diffPanel` (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Implement bounded `diffPanel` memoization, stateless shared goldmark `Parser()`, hashed `unitKey`, precomputed `pairGap` word sets + similarity cache, and flattened `[]int32` LCS tables per `(6858)`.
   - Add immutable, bounded per-topic `streamViewFacts` caching on `BoardDisplayProjection` alongside `timelineViewFacts` per `(6860)`.
   - Apply (6876)-(6877): publish only a page-independent panel parser with fresh per-call state; preserve the pre-lookup Historical/Mockup predicates and latest-version Diff/Prior in Older. Add a regression fixture moving a latest panel beyond HistoryWindow while its superseded predecessor remains Historical with nil Diff.
3. **Stream-hash `boardRevision` and stop receipt-only cache busts (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Replace full-board `json.Marshal` buffer allocation with exact-byte streaming into `sha256.New()`, introduce an `authorityGeneration` counter unaffected by receipt-only appends, and use the memo only for committed planNotice/PeekNotify consumers per (6859)=a. staleNudge scans candidates first, hashes the actual post-batch working State only when its threshold and stale-candidate conditions hold, then compares/persists that revision; never supply the pre-batch BoardDB memo.
4. **Tests, benchmarks, and verification:**
   - Add golden-vector tests verifying byte-identical `boardRevision()` output against legacy `json.Marshal`, plus unit + `-race` tests covering receipt-only append cache hits, authority/metadata/archive invalidation, concurrent shared-parser `diffPanel` / `BuildView` safety, `Mockup` guard parity, older-entry `Diff` parity, and `streamViewFacts` cache isolation.
   - Verify nested fact mutation isolation, uncommitted update/archive facts, and exact ordered outside-link/Anchor/Waiters equivalence. Compare authority-mutating and receipt-only Apply on BoardDB and FolderStore against legacy stale-nudge/revision results, including no-candidate no-hash cases.
   - Extend 500-topic benchmarks (`board_500_bench_test.go`) and record before/after `B/op`, `allocs/op`, and `ns/op` for `BuildProjectedView`, `diffPanel`, `boardRevision`, and `Apply`+`PeekNotify`.
   - Run `go vet ./...`, `GOOS=windows go vet ./...`, `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`, `go test -race ./internal/wswhiteboard`, and targeted `go test -race ./internal/mcp -run 'TestWhiteboard|TestNudge|TestDashboard'` from `agents-plugin-tool/`.

5. **Sage review implementation safeguards:**
   - Preserve normalized unitKey information needed by similarity/pairGap (kind, word sets, and prefix/suffix overlap); hashes accelerate equality only with exact normalized-string verification. The diffPanel key fingerprints both old and current text with at least 128 bits, and retained old text plus result storage counts toward the existing byte cap.
   - Gate per-topic stream caches on topicRevs != nil, normalize nil location to time.Local, and deep-clone cached EntryView.Item and PairedReply graphs. Streaming revision serialization must preserve per-Item/Entry json.Marshal and Entry.MarshalJSON unknown-member merging, nil/empty behavior, MetadataRevision omitempty, HTML/U+2028 escaping, and invalid-UTF-8 handling; stream punctuation and individual marshaled values rather than hand-encoding fields.

### Result (d9be620ea4) - 2026-12-23

The full committed board reuses parsed state events. Work, subset and archive builds fold their own events once and copy nested facts before publication. `ReadOutsideLinks` builds one view and visits links twice in the original order, including duplicate links and waiter anchors. The parallel reply-loading paths are untouched.

The panel parser shares only page-independent grammar. Normalized block keys retain exact equality checks, and gap alignment reuses word sets and cached decisions. A 1,024-entry, 4 MiB LRU checks both texts. Stream and timeline views share the per-board 128-entry, 4 MiB, 30-closed, four-location limits. FIFO queues evict closed entries first. Publication assigns sequence numbers under the warm-cache lock. Returned views own their nested data.

T0 is preserved. `board_revision.go:25` streams the same bytes hashed at `48bccb4f2d:board_revision.go:13–56`. Frozen vectors and both stores' reopen tests cover digest and receipt parity (`board_revision_stream_test.go:102,332`). Only committed notice planning carries the memo across proven neutral commits. Stale nudges hash the working state after the candidate checks. No schema or stored format changed.

Matched local 500-topic benchmark on Apple M3 Max, darwin/arm64. Each cell shows the median of three runs before (d3a3109f9d, benchmark harness on 48bccb4f2d) and after (d9be620ea4). The Office daemon was not profiled. DiffPanel measures the uncached computation.

| Operation | ns/op before → after | B/op before → after | allocs/op before → after |
|---|---:|---:|---:|
| BuildProjectedView | 91,976,092 → 25,620,283 | 275,206,473 → 121,391,900 | 760,896 → 121,984 |
| DiffPanel | 240,667 → 83,050 | 297,992 → 29,809 | 1,274 → 280 |
| BoardRevision | 16,132,225 → 15,347,725 | 21,235,344 → 5,755,662 | 22,612 → 20,039 |
| ApplyPeekNotify | 83,989,308 → 64,267,817 | 99,196,768 → 61,678,179 | 391,315 → 291,496 |

Reproduce from `agents-plugin-tool` with `go test ./internal/wswhiteboard -run '^TestBenchBoard500FixtureValid$' -bench '^BenchmarkBoard500Churn$' -benchmem -benchtime=5x -count=3`.

Checks from `agents-plugin-tool` passed with zero warnings.

- `go vet ./...` and `GOOS=windows go vet ./...`.
- `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` passed four tests.
- `go test -race -count=1 -parallel 8 -timeout 30m ./internal/wswhiteboard` passed 1,097 top-level tests with six opt-in compatibility and fixture skips.
- `go test -race ./internal/mcp -run 'TestWhiteboard|TestNudge|TestDashboard' -parallel 8 -timeout 30m -count=1` passed 534 top-level tests with seven opt-in measurement, fixture and compatibility skips.
- Both initial race runs hit Go's ten-minute package deadline. Two asset checks had their remaining wait budgets clamped to 100 ms. Both passed on the unchanged rerun. No individual wait or baseline changed.

Full review covered `48bccb4f2d1ee21a699ad67e0865c12a28fc3eab..d9be620ea4c7bdf5fedf3e5e351ece63a926c9b0`. Independent large correctness, fit, test and performance reviewers found no issues. The subsequent ticket closure changes documentation only.
