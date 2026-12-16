---
title: "데몬 화이트보드 JSON 검색 API 전환 (보유 DB 연결 재사용 · 스키마 T0 · 선택 대상 온디맨드 로드)"
related:
  261216-bug-board-palette-hydration-and-ime-typing-jank: Track 1 independent IME and board-update fixes, with palette search owned by Track 2
  261121-feat-ws-board-search-ranking: earlier board search ranking idea
  261114-bug-ws-dashboard-search-palette-minors: earlier palette minor issues idea
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7d6d9244256fbaf7
sage-review-completeness-reviewed: 7d6d9244256fbaf7
completed: 2026-12-16
---

# Daemon JSON Whiteboard Search API and On-Demand Command Palette Cutover

## Background

Reported profiling of the owner's ~400-500-topic whiteboard (`Trace-20261216T093407.json.gz`, 2026-12-16) showed that opening the Command Palette (`Ctrl+Space` / `Ctrl+K`) currently triggers `paletteHydrateOnce`, which downloads **36.56 MB of full HTML** across 34 sequential `/board/topics` stub batches (4.06 MB) and 2 giant `/topic` lazy-history fetches (32.50 MB) just to perform client-side DOM-based search. Even after closing the palette, search permanently promotes stub bodies into canonical DOM clones (`boardRendered`, `boardLatest.html`), expands live rolling history, appends closed pages (`boardPaged`), and memoizes JSON topic getters, leaving **>1,000,000 DOM nodes** retained until session switch. These trace sizes/counts and retention measurements are reported evidence only: `rg --files -g "*Trace-20261216*"` returns no trace artifact in this checkout; source confirms the hydration cascade in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-tracker-palette.js#L292-L342`.

Track 1 (`261216-bug-board-palette-hydration-and-ime-typing-jank`) retains scoped IME retries and lazy staging, chip coalescing and single-pass sent marks. Its scope revision at `345a467990eb` removed interim palette work. Track 2 owns search, cancellation and removal of the hydration cascade independently.

This ticket (Track 2) moves whiteboard search to a cancellable daemon JSON REST endpoint (`GET /s/{replyID}/board/search`) backed by the existing registry-held `BoardDB` connection with zero schema changes (T0), removes automatic full-board HTML hydration on Command Palette open, and hydrates only the single selected target on demand when the user jumps to an unmounted topic, entry, panel, or item.

## Decisions

- **(4950) Separate Track 2 structural replacement.** Preserve the split as revised by Track 1 decisions (5025) and (5066). Search moves directly to the daemon without depending on interim palette hydration fixes in Track 1.
  - **Rejected:** Retaining a client-side full-board search path would leave the reported HTML transfer and DOM retention intact.
- **(4953) Reuse held `BoardDB` single connection + unchanged `.board.sqlite` schema v1 (T0) first, benchmark before FTS5:** Implement daemon board search by reusing the already-held single `BoardDB` connection (`locking_mode=EXCLUSIVE` + WAL, `SetMaxOpenConns(1)`), keeping `.board.sqlite` at `boardDBSchemaVersion = 1` with zero schema modifications. Use already-resident metadata/entries where available plus short, cancellable bounded SQLite batches for cold historical rows (releasing `slot.mu` / `b.mu` before Go fuzzy scoring and checking board generation across batches so `wb:update` writes are not starved), paired with a bounded `(board instance, generation/revision, mode, query, limit)` result cache with short idle TTL (~30-60 s). Measure real latency, concurrent `wb:update` contention, daemon RSS, and Windows file operations on a representative large board before deciding in a separate follow-up ticket whether an FTS5 trigram table is warranted.
  - **Rejected:** Shipping a generation-checked SQLite FTS5 trigram derived table in v1 before measuring scan cost (adds write-invalidation/recovery complexity and still requires short-query and non-contiguous subsequence fallbacks for Korean/English fuzzy search).
  - **Rejected:** Building a permanent parallel incremental RAM search projection of the entire whiteboard corpus in v1 (duplicates searchable text in daemon RSS and adds update/eviction/invalidation lifecycle complexity before SQLite + result-cache latency is measured).
- **Compatibility tier: T0 (transparent).**
  - Storage: `.board.sqlite` remains at `boardDBSchemaVersion = 1` (`agents-plugin-tool/internal/wswhiteboard/board_db.go` lines 23, 161-188, 592, 632-642 and `board_db_import.go:114,157-162` v1 write and strict read gate) with no schema changes, no new tables, and no altered pragmas (`board_db_open_pragmas_test.go`, `board_db_lifecycle_test.go`). Older binaries read and write `.board.sqlite` identically, and reopening with the new binary loses no data.
  - HTTP surface: `GET /s/{replyID}/board/search` is strictly additive beside existing `/board/topics` and `/topic` routes (`agents-plugin-tool/internal/wsdashboard/page_routes.go`). Existing routes remain intact and backward-compatible.

- (5003) Return typed board identities and final scores for client merge. Rejected: rescoring server hits on the client, which duplicates work and risks ranking drift. Use the existing three rankers in `command-modal-state.ts:141-198` and `command-modal-adapters.ts:298-350,477-574` as the oracle.

- (5005) Use keyset batches of up to 64 records or 256 KiB of source data, whichever comes first, except that a single oversized record occupies its own batch. Avoid repeated SQLite substring reads that may reread the same value. Use a registry-wide LRU of up to 128 encoded results or 8 MiB with 45 s idle expiry. Rejected: count-only budgets, since panel bodies and search hits vary widely in size. Validate these initial engineering limits with the large-board benchmark.

- (5001) On instance or generation change discard mixed results and retry once from scratch while the request remains live. A second change returns HTTP 200 with `complete:false`, latest observed revision and empty daemon results. Keep currently displayed results for the same open query and show a non-error “Board updated, please search again” notice. Never cache incomplete or cancelled work. Rejected: partial rankings and indefinite retries.
- (5002) Search all history until caller cancellation, subject to (5001). No application-level query length, hit count, display text, payload or time caps. Rejected: 1 KiB query limit, 4/50/40 result caps, 512/128 character clipping, 512 KiB responses and a five-second deadline. Batch and cache limits govern resource reuse only. The limit dimension of (4953) is constant `all` in v1.
- (5004) Prefer lightweight range/chunk reads. Allow one full owning-topic fallback only after an explicit click on an off-screen historical search hit when bounded loading cannot locate or mount it. Rejected: automatic or unconditional full-topic loads.

- (5006) Return the transition entry as a seek anchor for settled items and answers. Rejected: deriving a cursor from item ID or time. Only `Facts.Stream.Transitions` identifies the projected row (`topic_facts.go:243`, `history_items.go:40-76`).
- (5007) Split a lazy gap around a directly sought range. Rejected: applying a middle page at a gap edge, which hides the intervening history (`stream-range.js:563-613`).
- (5008) Supersede the old per-open hydration obligation under (4950) and Track 1 (5025), preserving full-history coverage through daemon search.
- (5009) Preserve the ordinary stale-summary rebuild at cold admission. The search reader itself cannot request full residency (`board_db_display.go:226-239`).
- (5010) Protect only the selected target for the duration of async navigation. Rejected: suspending eviction for the whole modal, which protects unrelated topics and ends before an async pick settles.

- (5011) Keep the latest version's `entry=eN` on synthesized panels for bounded navigation while retaining `pN` identity, matching `normalizeBoardRows` in `command-modal-adapters.ts:184-212`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Visual reference:** [Approved command modal v2](../../assets/mockups/261206/ctrl-k-command-chat/index.html) from `261206-feat-command-search-and-mini-assistant-chat`. Preserve the landed eight prefixes and keyboard behavior.
- **Exclusive-locking `BoardDB` contract (critical):**
  - `BoardDB` deliberately runs `locking_mode=EXCLUSIVE` with WAL and `SetMaxOpenConns(1)` (`agents-plugin-tool/internal/wswhiteboard/board_db.go`, enforced by `board_db_open_pragmas_test.go` and `board_db_lifecycle_test.go`).
  - **Never** open a second read-only SQLite connection against `.board.sqlite` (it contends with exclusive locking) and **never** weaken `locking_mode=EXCLUSIVE`.
  - Reuse the existing daemon registry slot (`agents-plugin-tool/internal/mcp/whiteboard_registry.go`, `peekHeldByReplyID` / registry slot ownership boundary) so warm searches perform zero additional application-level DB opens.
  - **Never** call `ensureFullLocked()` or request full-board materialization from the search reader, and **never** use `agents-plugin-tool/internal/mcp/dashboard_search_answer.go` (which reads full records and marshals the entire board).
  - Keep lock holds short: extract bounded immutable candidate chunks under the existing ownership boundary, release locks before running Go fuzzy scoring, and validate board generation between batches so concurrent `wb:update` (`BoardDB.Apply`) is not starved; abort cleanly on request context cancellation.
  - Handle non-held / expired / missing boards gracefully (when a valid session has a board not yet held in registry, allow at most one logical lazy board open through the normal registry admission path with only the existing rebuild exception in (5009); when no board exists for the session, return an empty `complete: true` result without error).
- **HTTP API contract (literal sketch):**
  ```http
  GET /s/{replyID}/board/search?mode=quick|board|jump&q=<query>
  ```
  ```json
  {
    "revision": 123,
    "complete": true,
    "results": [
      {
        "kind": "board-entry",
        "topic": "topic-key",
        "entry": "e7657",
        "panel": "p12",
        "entryKind": "panel",
        "title": "Matching text",
        "hint": "Topic label",
        "at": 1797370000000,
        "score": 420
      }
    ]
  }
  ```
  - Follow existing session validation and source-interface patterns in `agents-plugin-tool/internal/wsdashboard/topic_hydration_route.go` and `page_routes.go`.
  - (5003) Require `kind`, `topic`, plain-text `title`, `hint`, numeric `score` and millisecond `at` (0 if unavailable). Item and answer rows carry decimal string `id` and, when mapped, `entry=eN` as a navigation anchor only (identity remains `id`). No synthetic entry for undated legacy items. Historical entries carry exact `entry=eN` plus applicable `entryKind` and `panel=pN`, synthesized panels carry `panel=pN` and the latest version's `entry=eN` seek anchor per (5011). Deduplicate by kind, topic and the kind-specific target, keeping different historical versions. Quick results include title highlight `indices` in UTF-16 offsets within displayed text. Merge using quick tier first, then final score and recency, preserving stable order on ties. Board and jump use score then recency. Rank local rows by the same mode rules, keep the higher-ranked hit per identity, prefer local on ties, and keep every match accessible. Draft text stays local.
  - Reject invalid modes with HTTP 400. Return all matches on a stable scan with `complete:true` and `revision` equal to the scanned DB generation. No `limit` parameter. A valid session without a board returns revision 0 and `results:[]`.
- **Search semantics & UX parity:**
  - Preserve all three Command Palette board modes (`agents-plugin-tool/frontend/src/lib/command-modal-state.ts`, `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`):
    - Plain text (`mode=quick`): quick matches merged client-side with commands, settings, rail sessions, and local unsent drafts.
    - `@` (`mode=board`): board-only fuzzy search, empty query excludes answers and bodies, category weights 400/300/220/180/140/100 for topic/panel/item/entry/answer/body.
    - `:` (`mode=jump`): numeric item IDs and `eN`/`pN` entry/panel IDs with exact/prefix/substring scoring.
  - Preserve Korean and English fuzzy matching fidelity in Go: exact substring, word-boundary bonuses, ordered non-contiguous subsequence matches (e.g., `검능` -> `검색 기능`, `cmd` -> `command`), and 1-2 character Korean syllable queries.
  - Normalize visible text only: strip/exclude raw JSON syntax, hidden machine metadata, raw `<script>` / HTML markup noise, and unrelated mockup resources.
  - Preserve synthesized/deduplicated `board-panel` rows (keyed by topic/panel identity), exact `eN` version preservation for historical panel versions, and client-side local candidates (unsent answers/notes, rail sessions, and non-board prefixes `>`, `?`, `#`, `/`, `"`, `!`).
- **Windows/V3 file I/O discipline (`ai-docs/manuals/performance.md`):**
  - Warm-path interactive search must incur zero extra SQLite file opens and zero disk writes.
  - Bound result cache entries and memory footprint with automatic idle expiry (~30-60 s) and invalidation on board instance or generation/revision change.
- **Unified test wait criteria & host-neutral verification (`(3909)`):**
  - Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (use `wstestutil.Wait*`, pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`, zero fixed JS/Playwright sleeps or per-test timeout literals).
  - Never hardcode a machine-specific remote offload profile name; inspect local `exec.lock_profiles` via `ws/config.get` and run local `ws/exec.locked` omitting `profile` when no remote offload profile is configured.
  - Rebuild and verify frontend bundle/embedded asset parity per `ai-docs/manuals/frontend-authoring.md`.
- **Explicitly out of scope (deferred):**
  - Adding an SQLite FTS5 trigram table or bumping `.board.sqlite` schema version (evaluate only in a follow-up ticket if Phase 1 benchmarks demonstrate unacceptable scan latency).
  - Permanent full-corpus incremental RAM search index.
  - Non-board Command Palette prefixes (`>`, `?`, `#`, `/`, `"`, `!`) and Ticket Map graph search.

## Prior Decisions

- (5008) supersedes 261206-feat-command-search-and-mini-assistant-chat: stale-defect item 3 and `9eb3f37f56` mandated per-open hydration and memory-only keystrokes. Track 1 (5025) assigns replacement to this ticket. Complete quick and `@` results remain required.

- be1a4528c9 (2026-12-11, commit): "Reference navigation waits for asynchronous body installation and retries under its existing epoch, preserving superseding navigation and honest missing-target fallback." — bearing: constrains
- 261206-feat-command-search-and-mini-assistant-chat (2026-12-07, commit): "Implements all 8 authoritative prefixes (? > @ : # / \" !) per Decision (2543)=a" — bearing: constrains
- 1d0cc9e16d (2026-12-07, commit): "include previously dropped entry/answer/body quick candidates" — bearing: constrains
- 5f8769818d (2026-12-05, commit): "Read board slots directly by reply-id without key resolution or lease renewal." — bearing: supports
- cc8284c420 (2026-12-02, commit): "SQLite startup executes the same seven PRAGMAs." — bearing: constrains
- 261119-refactor-ws-whiteboard-sqlite-board-store (2026-11-21, commit): "Use one daemon registry so MCP, dashboard, and nudges share the same exclusive SQLite handle and the committed memory snapshot." — bearing: supports
- 261115-feat-ws-whiteboard-topic-interleaved-timeline (2026-11-15, commit): "Regression fixtures retain legacy page coverage and verify inert gap indexing and history-owner navigation." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 1–2 name wswhiteboard, mcp, wsdashboard and frontend source. |
| scope.surface | public-interface | Additive GET /s/{replyID}/board/search and frontend/source boundary. |
| scope.new_public_symbol | yes | New HTTP route; Go reader/source symbol names remain unspecified. |
| scope.new_type_contract | yes | Search response revision, complete and results plus source search method. |
| scope.test_surface | existing | frontend/src/lib/command-modal-adapters.test.ts and internal/wsdashboard/search_palette_test.go under agents-plugin-tool; backend search coverage planned. |
| complexity.reuse_points | confirmed | BoardDB held registry connection, fuzzyScore, queryBoardPrefix, queryJumpPrefix and topic routes exist. |
| complexity.side_effect_risk | high | Registry slot lock spans peekHeldByReplyID callback; batches must release ownership safely during concurrent writes. |
| risk.correctness | high | Cross-batch generation consistency, ranking parity and exact historical jumps must agree. |
| risk.fit | high | New scanner/cache must preserve exclusive SQLite ownership and bounded residency. |
| risk.test | high | Trace artifacts absent; latency, contention and cold-target navigation require new measurements. |
| risk.security_or_contract | moderate | New session-scoped endpoint must preserve access rules and reject invalid inputs. |

## Phases

### Phase 1: Implement daemon `GET /s/{replyID}/board/search` backend, bounded batch scanner, Go fuzzy scorer, and revision-keyed result cache

Build the T0 daemon search backend across `agents-plugin-tool/internal/wswhiteboard/`, `agents-plugin-tool/internal/mcp/`, and `agents-plugin-tool/internal/wsdashboard/`:

1. **Bounded candidate extraction over held `BoardDB` (`internal/wswhiteboard/`):**
   - Add a context-aware search reader on `BoardDB` that inspects already-resident topic/item/entry metadata first and streams cold historical `entries`/`panels` rows from SQLite in short bounded batches without calling `ensureFullLocked()`.
   - Apply (5005) to resident and cold reads. Detach one oversized row by itself. Decode, normalize and score outside locks with cancellation checks. Benchmark lock holds before adopting any byte slicing. Include (5006) transition anchors in the extracted hits. Close SQL rows before leaving each callback. `peekHeldByReplyID` holds the slot lock through its callback (`whiteboard_registry.go:150-170`), so reacquire per batch, checking the same live instance and generation before each read and final cache publication. Never retain a borrowed board pointer in a cached result.
   - Release `b.mu` / registry slot lock between batches and before Go fuzzy scoring; verify `BoardDB` generation between batches and abort cleanly on `ctx.Done()` so concurrent `wb:update` writes are never starved.
   - Normalize visible text cleanly (topic labels/recaps, items/titles/answers/quotes, stream logs/replies, panel recaps/bodies, synthesized latest `board-panel` entries) while excluding raw JSON syntax, `<script>`/markup noise, and hidden metadata.
2. **Go fuzzy & ID-jump scorer (`internal/wswhiteboard/`):**
   - Implement Go scoring mirroring `agents-plugin-tool/frontend/src/lib/command-modal-state.ts` and `command-modal-adapters.ts` across `mode=quick`, `mode=board` (category weights 400/300/220/180/140/100; empty query omits answers & bodies), and `mode=jump` (numeric item IDs + `eN`/`pN` exact/prefix/substring), preserving Korean 1-2 character queries, word-boundary bonuses, non-contiguous subsequences, deduplication, and recency tie-breaks.
3. **Bounded revision/generation-keyed result cache & registry wiring (`internal/mcp/`):**
   - Wire a source method through the whiteboard registry (`whiteboard_registry.go`) that prefers `peekHeldByReplyID()` for warm searches (zero extra SQLite opens) and falls back to bounded lazy admission only when an active session's board is unheld/expired.
   - Add a bounded in-memory search result cache keyed by `(board instance, revision/generation, mode, normalized query, all)` with short idle expiry (~30-60 s) and cap eviction so cache hits are memory-only and stale results auto-invalidate on any board write. Skip cache admission for oversized answers without truncating delivery.
4. **HTTP route (`internal/wsdashboard/`):**
   - Register `GET /s/{replyID}/board/search` beside `page_routes.go`, following session validation and source-interface conventions from `topic_hydration_route.go`, returning the JSON object payload `{ revision, complete, results }`. Propagate request cancellation through scanning, scoring, sorting and delivery. Revalidate before publication and implement (5001).
5. **Tests & benchmarks:**
   - Unit & `-race` tests covering: all three modes (`quick`, `board`, `jump`), Korean 1-2 char & non-contiguous subsequence equivalence against the JS scorer semantics, visible-text normalization (no JSON/HTML tag leakage), warm-path zero extra DB opens, zero search-reader `ensureFullLocked()` calls, ordinary stale-summary rebuild isolated to cold admission, cache hit/invalidation on revision bump & TTL, byte and entry eviction, oversized single-row matches, transition anchors and undated omissions, cancellation (`ctx.Done()`), and concurrent `wb:update` write latency under active search. Test one mutation then success, repeated mutation without publication, and cancellation during retry. Verify complete responses over the rejected query, result, text and payload limits, including cache bypass.
   - Benchmark (under `//go:build timing` or standard `go test -bench`) on a synthetic ~500-topic board fixture recording cold search latency, cached warm search latency, concurrent `wb:update` wait latency, and heap/RSS delta and Windows file operations per cold, warm and cached action in `### Result` so a data-backed decision on future FTS5 indexing can be made.
   - Run `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `board_db_open_pragmas_test.go`, `board_db_lifecycle_test.go`, and `go vet` (host-neutral via `ws/exec.locked`).

### Result (b3772e1e90) - 2026-12-16

Added the T0 session GET, held-slot batch reader, visible-text ranking, one retry on change and registry-wide encoded LRU. The v1 schema, pragmas and connection count are unchanged. Each anchored hit includes `visibleAfter`, the number of later renderable entries in the topic. The range API's raw remaining count includes hidden events and cannot split a visible gap. SQL cancellation stays cooperative between bounded operations to protect the shared connection.

Remote focused ordinary and race tests passed for BoardSearch in wswhiteboard, wsdashboard and mcp, including sparse-resident/cold parity, mutation barriers, cancellation, TTL and >8 MiB delivery. Race coverage also passed BoardDB open pragmas, close/checkpoint, process recovery and idle thresholds. TestTestwaitRatchet, TestWindowsTestStaticGuards, go vet on all three packages, timing-tag mcp vet and Windows amd64 timing test cross-compile passed with zero warnings.

`go test -tags timing ./internal/mcp -run '^$' -bench '^BenchmarkBoardSearch500' -benchtime=1x -count=1` passed on Linux amd64. One sample per action from source to encoded JSON on 500 topics (450 closed), 2,000 items, 35,000 entries, 1,000 panels with three versions, 63,101,320 serialized bytes. Cold means registry admission with potentially warm OS cache. The selective Korean query yielded 50 hits and jump p42 yielded 1,204.

| Mode | Cold / warm miss / cache hit | Heap delta bytes in same order | RSS delta bytes | Wrapper file ops |
|---|---|---|---|---|
| Quick | 3.117 s / 2.979 s / 3.50 µs | -2107200 / 2441400 / 208 | 10166272 / 757760 / 0 | 1 / 0 / 0 |
| Board | 2.711 s / 2.497 s / 3.60 µs | -3931592 / 12332616 / 208 | -1015808 / 987136 / 0 | 2 / 0 / 0 |
| Jump | 0.912 s / 0.691 s / 4.03 µs | -10553848 / 6760304 / 208 | 7217152 / -1343488 / 0 | 2 / 0 / 0 |

Warm misses made 2,034 visits, hits zero. Both had zero admissions and wrapper writes. One registry update while search paused outside ownership waited 9.78 µs for admission and took 2.698 s total. Maximum measured extraction callback was 326 µs over 2,013 visits after the update. These samples do not measure worst-case wait or peak memory. GC can produce negative deltas. Wrapper counts exclude direct OS and SQLite VFS calls. The remote host has no native Windows counters. The lead accepted a separate Windows process-I/O canary after the Office pause.

Search-specific decoding, prepared fuzzy queries and jump filtering reduced warm misses from 6.75 / 5.19 / 3.58 s respectively. The remaining multi-second text latency warrants a separate indexing evaluation under (4953), including subsequence fallback. No FTS table or permanent corpus was added.

Full correctness, fit, test and performance review covered `0bf10f5ad7..b3772e1e90` and repair `b3772e1e90..3a7a3f8bdf`. The second round confirmed board Markdown dialect parity, compact-span boundary coverage and incremental LRU eviction. No Critical or Important findings remain. Four optional fit suggestions concern helper duplication and test-only code.

### Phase 2: Cut over Command Palette to `/board/search`, remove automatic full-board HTML hydration, and add async on-demand single-target jump

Build on Phase 1's landed `GET /s/{replyID}/board/search` route across `agents-plugin-tool/frontend/src/` and `agents-plugin-tool/internal/wsdashboard/assets/`:

1. **Remove automatic full-board hydration on palette open (`agents-plugin-tool/frontend/src/command-modal.ts`, `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`):**
   - Remove the automatic `paletteHydrateOnce` full-board stub/history/closed-page cascade triggered when opening the Command Palette so opening `Ctrl+Space` / `Ctrl+K` triggers zero `/board/topics` bulk batches and zero `/topic` bulk history fetches.
   - Update `command-modal.ts` Active Obligation #1 per (5008). Remove the palette's `beginSearch` / `endSearch` eviction suspension, including `executeBoardPick` cleanup. Retire the palette's `createBoardIndexCache` / `ensureHydrated`, `BoardPaletteBridge.hydrate`, `paletteHistory` and `paletteClosed` cascade and replace `paletteRows` corpus walks with local-only candidate collection (keeping any shared topic/history helpers still used by scrolling or single-target jump intact).
2. **Debounced, cancellable `/board/search` integration & local candidate merge (`agents-plugin-tool/frontend/src/command-modal.ts`, `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts`):**
   - Query `GET /s/{replyID}/board/search?mode=...&q=...` for plain-text quick search, `@` board search, and `:` ID jump with short debounce, `AbortController` + query-generation cancellation on superseded keystrokes, palette close, or session switch. Handle (5001) only for the active query, retaining its visible rows and local state on repeated mutation. Ignore late responses after close or session change.
   - Merge as in (5003), including unsent answers/notes for board text and commands, settings and rail sessions for quick matches. Leave all non-board prefixes independent. Preserve keyboard selection by identity as results arrive. Test matching Go/TS fixtures including deep body hits, Unicode offsets, draft duplicates, latest-version anchors on synthesized panels and exact historical versions. Replace fixed result slices in the active board path with incremental windowed rendering and keyboard access to every ranked match. Preserve the compact quick strip and plain Enter chat behavior.
3. **Async on-demand single-target jump (`dashboard-tracker-palette.js`):**
   - Replace the missing-topic early return in `palettePick` with async installation of only the chosen topic via `/board/topics?name=...` as needed, then a bounded range around the target entry and `/topic?name=...&entry=eN` for a body. Preserve disclosure, focus and scroll. Carry selection origin and an independent navigation epoch across modal close. Reject stale installs after session switch or a newer jump. Protect just the chosen target until success, failure, cancellation or supersession. Gate all palette-triggered full loads including `wbHistory.loadTarget` (`stream.js:916`) and `gapFallback` (`stream-range.js:61-67,576`) per (5004). `/topic?target=eN|pN|item-N` returns the entire owning history (`topic_history_route.go:20-29`). If ineligible or missing, report an unavailable target without unrelated loads.
   - Use (5006) for settled item/answer jumps, then focus `item-N`. For an unmounted undated historical item without a cursor, only (5004) permits fallback. Otherwise show unavailable. Implement (5007) in `wswhiteboard/assets/stream-range.js` with distinct before/after lazy gaps, correct exclusive cursors and counts, and no empty gap placeholders. Preserve both sides under subsequent paging.
   - Preserve exact historical version navigation (`eN`), synthesized `board-panel` rows (`pN`), and closed-topic jump behavior without expanding unrelated topics.
4. **Verification:**
   - Rebuild and verify frontend bundles/embedded assets (`npm run --prefix frontend verify`, asset parity checks per `ai-docs/manuals/frontend-authoring.md`).
   - Add Node unit tests covering debounced/cancellable `/board/search` requests, merging daemon hits with local unsent drafts & non-board candidates, and async on-demand jump for unmounted/closed/historical-version targets. Test Enter on a settled item beyond the tail, legacy undated click versus keyboard, both sides of a mid-gap seek loading without omissions or duplicates, and target protection cleanup with unrelated eviction active. Cover mutation notice and row retention, results beyond old slices, selection surviving close, superseding navigation, chunk success, eligible fallback and zero full-history calls for keyboard, visible or nonhistorical picks.
   - Add/run targeted Playwright/browser regression test verifying that opening Command Palette and searching on a multi-topic board issues `/board/search` with **zero** bulk `/board/topics` or `/topic` cascade, and selecting an unmounted cold hit fetches only that single target and scrolls/focuses it cleanly, plus a live visual check comparing result captures of quick and prefix search side by side with the linked approved reference.
   - Run targeted Go & frontend verification (host-neutral via `ws/exec.locked` per local `exec.lock_profiles`).

### Result (02d9f94dbb) - 2026-12-16

Replaced per-open hydration with cancellable daemon quick, board and ID search. Local drafts and rail rows merge by identity. The quick strip draws four rows at once and the prefix list draws 60, with keyboard access beyond both windows. The session switch cancels stale work. Closing after a pick leaves the independent navigation active. A pick pins only its own topic and history row. Search carries a T0 optional `settled` flag to distinguish undated settled items from open ones. The schema remains v1. Separate identity keys preserve private notes on different panels. When a selected private target is absent from the mounted history, an exact ID-only jump lookup supplies navigation metadata. A board morph invalidates a pending closed-topic install and allows one retry.

The history loader uses the landed split files. `seekPalette` lives in `stream-hydrate.js` to respect the existing navigation asset size limit. `stream-range.js` splits a gap around the selected entry and probes zero estimates when cursor room remains. A later board change can make a visible count approximate until paging rechecks it. An explicit click alone can fall back to the owning history for a historical target that bounded navigation cannot mount.

Remote verification passed the 82-bundle build, package asset generation and byte parity, `npm run --prefix frontend verify`, the 53 focused history cases, frontendcontract, wsi18n, both Go wait and Windows static guards, SearchPalette, SearchDrawerSplitOwnership and CommandModalFileOpBudget. The frontend runner recorded 6,535 passes. Three optional unrelated composer Chromium cases were skipped by the Node runner. One existing remote-chat bundle-size indicator, no new warnings. The three targeted browser tests passed. The browser fixture uses the existing test clock for a warm authentication window. All five typing probes recorded zero wrapper operations. Real HTTP authentication independently revalidates its secret after two seconds and can incur a stat.

Chromium observed zero hydration from completed preload through opening and searching. Enter on unmounted e7657 fetched only `/board/topics?name=ClosedArchive` through focus. The selected topic's bounded before=7657 and tail reads used 50 rows. Click on 2541 landed there. Enter on settled 2542 beyond the OlderArchive tail used only before=100 with limit=50. A separate clicked-first 2541 trial used the owning fallback when e7658 was outside the available earlier gap. With 30 displayed closed topics, normal scrolling after landing also refilled nearby evicted stubs and deferred tails. The lead approved preserving bounded viewport behavior. The multi-topic regression isolates navigation without filtering requests.

Compared light and dark quick and @ captures side by side with the approved command modal v2. The compact quick layout, eight prefixes, badge and selection treatment match. The live header, footer and flat prefix list retain the existing differences from the mockup's grouped list and preview. The new quick window counter fits beside the keyboard hint.

Focused BoardSearch and BoardDB lifecycle/pragmas race tests and vet passed. The repeated Linux 500-topic timing sample gave quick, board and jump warm misses of 3.103, 2.321 and 0.842 s and hits of 3.38, 11.76 and 5.09 µs. Admission for a concurrent update took 14.06 µs with search paused outside ownership. The largest measured extraction callback was 368 µs. Native Windows counters remain a separate canary. Broad browser suites were outside the targeted verification plan.

Full independent correctness, fit, test and performance review covered `f11999836a..9f17682610` and the repairs `9f17682610..02d9f94dbb`. Round 2 confirmed all three Important findings closed, with no Critical or Important issues remaining. Tests now drive the scroll observer in both directions and the VM fixture uses a function boundary. One Minor remains. The JS bridge preserves the private draft marker through the original row object but the shared TypeScript row type omits this optional field.
