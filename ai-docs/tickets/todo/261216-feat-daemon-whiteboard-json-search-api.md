---
title: "데몬 화이트보드 JSON 검색 API 전환 (보유 DB 연결 재사용 · 스키마 T0 · 선택 대상 온디맨드 로드)"
related:
  261216-bug-board-palette-hydration-and-ime-typing-jank: Track 1 immediate client-side O(N^2) hotfix; Track 2 structurally eliminates automatic full-board HTML hydration on Command Palette open
  261121-feat-ws-board-search-ranking: earlier board search ranking idea
  261114-bug-ws-dashboard-search-palette-minors: earlier palette minor issues idea
---

# Daemon JSON Whiteboard Search API and On-Demand Command Palette Cutover

## Background

Profiling of the owner's ~400-500-topic whiteboard (`Trace-20261216T093407.json.gz`, 2026-12-16) showed that opening the Command Palette (`Ctrl+Space` / `Ctrl+K`) currently triggers `paletteHydrateOnce`, which downloads **36.56 MB of full HTML** across 34 sequential `/board/topics` stub batches (4.06 MB) and 2 giant `/topic` lazy-history fetches (32.50 MB) just to perform client-side DOM-based search. Even after closing the palette, search permanently promotes stub bodies into canonical DOM clones (`boardRendered`, `boardLatest.html`), expands live rolling history, appends closed pages (`boardPaged`), and memoizes JSON topic getters, leaving **>1,000,000 DOM nodes** retained until session switch.

Track 1 (`261216-bug-board-palette-hydration-and-ime-typing-jank`) fixes the immediate client-side O(N²) loops, unyielded microtasks, dismissal cancellation, and IME retry jank, but cannot eliminate the 36.56 MB full-board HTML transfer while the Command Palette still depends on exhaustive client-side DOM hydration.

This ticket (Track 2) moves whiteboard search to a bounded daemon JSON REST endpoint (`GET /s/{replyID}/board/search`) backed by the existing registry-held `BoardDB` connection with zero schema changes (T0), removes automatic full-board HTML hydration on Command Palette open, and hydrates only the single selected target on demand when the user jumps to an unmounted topic, entry, panel, or item.

## Decisions

- **(4950) Separate Track 2 structural replacement:** Follow Track 1's immediate client O(N²) hotfix with this dedicated ticket to move board corpus search onto a daemon JSON REST API and eliminate automatic full-board HTML hydration on Command Palette open.
  - **Rejected:** Bundling client O(N²) fixes and daemon JSON search into one ticket (delays immediate relief from 12.33 s freezes and typing jank).
  - **Rejected:** Fixing client O(N²) bugs only and parking daemon JSON search in `todo/` backlog (leaves 36.56 MB HTML download and ~1M-node retention intact).
- **(4953) Reuse held `BoardDB` single connection + unchanged `.board.sqlite` schema v1 (T0) first, benchmark before FTS5:** Implement daemon board search by reusing the already-held single `BoardDB` connection (`locking_mode=EXCLUSIVE` + WAL, `SetMaxOpenConns(1)`), keeping `.board.sqlite` at `boardDBSchemaVersion = 1` with zero schema modifications. Use already-resident metadata/entries where available plus short, cancellable bounded SQLite batches for cold historical rows (releasing `slot.mu` / `b.mu` before Go fuzzy scoring and checking board generation across batches so `wb:update` writes are not starved), paired with a bounded `(board instance, generation/revision, mode, query, limit)` result cache with short idle TTL (~30-60 s). Measure real latency, concurrent `wb:update` contention, daemon RSS, and Windows file operations on a representative large board before deciding in a separate follow-up ticket whether an FTS5 trigram table is warranted.
  - **Rejected:** Shipping a generation-checked SQLite FTS5 trigram derived table in v1 before measuring scan cost (adds write-invalidation/recovery complexity and still requires short-query and non-contiguous subsequence fallbacks for Korean/English fuzzy search).
  - **Rejected:** Building a permanent parallel incremental RAM search projection of the entire whiteboard corpus in v1 (duplicates searchable text in daemon RSS and adds update/eviction/invalidation lifecycle complexity before SQLite + result-cache latency is measured).
- **Compatibility tier: T0 (transparent).**
  - Storage: `.board.sqlite` remains at `boardDBSchemaVersion = 1` (`agents-plugin-tool/internal/wswhiteboard/board_db.go` schema version constant and `board_db_import.go` strict v1 version gate) with no schema changes, no new tables, and no altered pragmas (`board_db_open_pragmas_test.go`, `board_db_lifecycle_test.go`). Older binaries read and write `.board.sqlite` identically, and reopening with the new binary loses no data.
  - HTTP surface: `GET /s/{replyID}/board/search` is strictly additive beside existing `/board/topics` and `/topic` routes (`agents-plugin-tool/internal/wsdashboard/page_routes.go`). Existing routes remain intact and backward-compatible.

## Constraints

- **Implementation manuals (read before editing):**
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Exclusive-locking `BoardDB` contract (critical):**
  - `BoardDB` deliberately runs `locking_mode=EXCLUSIVE` with WAL and `SetMaxOpenConns(1)` (`agents-plugin-tool/internal/wswhiteboard/board_db.go`, enforced by `board_db_open_pragmas_test.go` and `board_db_lifecycle_test.go`).
  - **Never** open a second read-only SQLite connection against `.board.sqlite` (it contends with exclusive locking) and **never** weaken `locking_mode=EXCLUSIVE`.
  - Reuse the existing daemon registry slot (`agents-plugin-tool/internal/mcp/whiteboard_registry.go`, `peekHeldByReplyID` / registry slot ownership boundary) so warm searches perform zero additional application-level DB opens.
  - **Never** call `ensureFullLocked()` / full-board materialization during search, and **never** use `agents-plugin-tool/internal/mcp/dashboard_search_answer.go` (which reads full records and marshals the entire board).
  - Keep lock holds short: extract bounded immutable candidate chunks under the existing ownership boundary, release locks before running Go fuzzy scoring, and validate board generation between batches so concurrent `wb:update` (`BoardDB.Apply`) is not starved; abort cleanly on request context cancellation.
  - Handle non-held / expired / missing boards gracefully (when a valid session has a board not yet held in registry, allow at most one logical lazy board open through the normal registry admission path without forcing full residency; when no board exists for the session, return an empty `complete: true` result without error).
- **HTTP API contract (literal sketch):**
  ```http
  GET /s/{replyID}/board/search?mode=quick|board|jump&q=<query>&limit=<n>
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
  - Clamp `limit` safely (default per mode: `board` 50, `jump` 40, `quick` bounded small set) and reject invalid `mode` values cleanly (`400 Bad Request`).
- **Search semantics & UX parity:**
  - Preserve all three Command Palette board modes (`frontend/src/lib/command-modal-state.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`):
    - Plain text (`mode=quick`): quick matches merged client-side with commands, settings, rail sessions, and local unsent drafts.
    - `@` (`mode=board`): board-only fuzzy search, limit 50, empty query excludes answers and bodies, category weights 400/300/220/180/140/100 for topic/panel/item/entry/answer/body.
    - `:` (`mode=jump`): numeric item IDs and `eN`/`pN` entry/panel IDs with exact/prefix/substring scoring, limit 40.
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

## Phases

### Phase 1: Implement daemon `GET /s/{replyID}/board/search` backend, bounded batch scanner, Go fuzzy scorer, and revision-keyed result cache

Build the T0 daemon search backend across `agents-plugin-tool/internal/wswhiteboard/`, `agents-plugin-tool/internal/mcp/`, and `agents-plugin-tool/internal/wsdashboard/`:

1. **Bounded candidate extraction over held `BoardDB` (`internal/wswhiteboard/`):**
   - Add a context-aware search reader on `BoardDB` that inspects already-resident topic/item/entry metadata first and streams cold historical `entries`/`panels` rows from SQLite in short bounded batches without calling `ensureFullLocked()`.
   - Release `b.mu` / registry slot lock between batches and before Go fuzzy scoring; verify `BoardDB` generation between batches and abort cleanly on `ctx.Done()` so concurrent `wb:update` writes are never starved.
   - Normalize visible text cleanly (topic labels/recaps, items/titles/answers/quotes, stream logs/replies, panel recaps/bodies, synthesized latest `board-panel` entries) while excluding raw JSON syntax, `<script>`/markup noise, and hidden metadata.
2. **Go fuzzy & ID-jump scorer (`internal/wswhiteboard/`):**
   - Implement Go scoring mirroring `frontend/src/lib/command-modal-state.ts` and `command-modal-adapters.ts` across `mode=quick`, `mode=board` (category weights 400/300/220/180/140/100; empty query omits answers & bodies; limit 50), and `mode=jump` (numeric item IDs + `eN`/`pN` exact/prefix/substring; limit 40), preserving Korean 1-2 character queries, word-boundary bonuses, non-contiguous subsequences, deduplication, and recency tie-breaks.
3. **Bounded revision/generation-keyed result cache & registry wiring (`internal/mcp/`):**
   - Wire a source method through the whiteboard registry (`whiteboard_registry.go`) that prefers `peekHeldByReplyID()` for warm searches (zero extra SQLite opens) and falls back to bounded lazy admission only when an active session's board is unheld/expired.
   - Add a bounded in-memory search result cache keyed by `(board instance, revision/generation, mode, normalized query, limit)` with short idle expiry (~30-60 s) and cap eviction so repeated keystrokes/re-opens are memory-only and stale results auto-invalidate on any board write.
4. **HTTP route (`internal/wsdashboard/`):**
   - Register `GET /s/{replyID}/board/search` beside `page_routes.go`, following session validation and source-interface conventions from `topic_hydration_route.go`, returning the scalar JSON payload `{ revision, complete, results }`.
5. **Tests & benchmarks:**
   - Unit & `-race` tests covering: all three modes (`quick`, `board`, `jump`), Korean 1-2 char & non-contiguous subsequence equivalence against the JS scorer semantics, visible-text normalization (no JSON/HTML tag leakage), warm-path zero extra DB opens, `ensureFullLocked()` not called, cache hit/invalidation on revision bump & TTL eviction, cancellation (`ctx.Done()`), and concurrent `wb:update` write latency under active search.
   - Benchmark (under `//go:build timing` or standard `go test -bench`) on a synthetic ~500-topic board fixture recording cold search latency, cached warm search latency, concurrent `wb:update` wait latency, and heap/RSS delta in `### Result` so a data-backed decision on future FTS5 indexing can be made.
   - Run `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `board_db_open_pragmas_test.go`, `board_db_lifecycle_test.go`, and `go vet` (host-neutral via `ws/exec.locked`).

### Phase 2: Cut over Command Palette to `/board/search`, remove automatic full-board HTML hydration, and add async on-demand single-target jump

Build on Phase 1's landed `GET /s/{replyID}/board/search` route across `agents-plugin-tool/frontend/src/` and `agents-plugin-tool/internal/wsdashboard/assets/`:

1. **Remove automatic full-board hydration on palette open (`frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`):**
   - Remove the automatic `paletteHydrateOnce` full-board stub/history/closed-page cascade triggered when opening the Command Palette so opening `Ctrl+Space` / `Ctrl+K` triggers zero `/board/topics` bulk batches and zero `/topic` bulk history fetches.
   - Retire now-unused palette-only full-hydration plumbing cleanly (keeping any shared topic/history helpers still used by scrolling or single-target jump intact).
2. **Debounced, cancellable `/board/search` integration & local candidate merge (`frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`):**
   - Query `GET /s/{replyID}/board/search?mode=...&q=...&limit=...` for plain-text quick search, `@` board search, and `:` ID jump with short debounce, `AbortController` + query-generation cancellation on superseded keystrokes, palette close, or session switch.
   - Merge ranked daemon board hits with client-local unsent drafts/answers/notes, rail sessions, commands/settings (`>`), help (`?`), conversation (`#`), files (`/` / `"`), and tracker/audit (`!`), preserving existing keyboard navigation, hints, and ranking order.
3. **Async on-demand single-target jump (`dashboard-tracker-palette.js`):**
   - Replace the current synchronous missing-topic early return in palette selection jump with an async ensure-target step: when the selected hit's topic, entry, panel, or item is not yet mounted in the live DOM, fetch only that single topic/target via existing `/board/topics?name=...` and/or `/topic?target=eN|pN|item-N`, install it, and then reuse the existing disclosure/focus/scroll navigation path.
   - Preserve exact historical version navigation (`eN`), synthesized `board-panel` rows (`pN`), and closed-topic jump behavior without expanding unrelated topics.
4. **Verification:**
   - Rebuild and verify frontend bundles/embedded assets (`npm run --prefix frontend verify`, asset parity checks per `ai-docs/manuals/frontend-authoring.md`).
   - Add Node unit tests covering debounced/cancellable `/board/search` requests, merging daemon hits with local unsent drafts & non-board candidates, and async on-demand jump for unmounted/closed/historical-version targets.
   - Add/run targeted Playwright/browser regression test verifying that opening Command Palette and searching on a multi-topic board issues `/board/search` with **zero** bulk `/board/topics` or `/topic` cascade, and selecting an unmounted cold hit fetches only that single target and scrolls/focuses it cleanly, plus live visual check of the palette UI.
   - Run targeted Go & frontend verification (host-neutral via `ws/exec.locked` per local `exec.lock_profiles`).