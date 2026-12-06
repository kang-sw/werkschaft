---
title: "화이트보드 유닛 우선 SSR · tail-bound 프로젝션 · ▲ 더 불러오기 range 증분 로드"
---

# Whiteboard Units-First Live SSR, Tail-Bound Projection, and Incremental Range History Loading

## Background

Long-running lead sessions accumulate thousands of whiteboard log entries, closed topics, and historical panel versions. Even with lazy history enabled, live dashboard reads and older-history expansion still scale O(total retained history) across three layers:

1. **Aggregate full-board HTML construction on live reads:** `ReadPageLangTiming` calls `RenderRegionsWithTopics` (`agents-plugin-tool/internal/mcp/dashboard_page.go:366`), which executes the complete `board` template into an aggregate HTML buffer (`internal/wswhiteboard/render.go:437,456`), then walks the already-assembled HTML to extract per-topic units (`internal/wswhiteboard/render_topics.go:79`), themes and hashes the aggregate board (`internal/wsdashboard/board_units.go:32,47`), and finally locates unit substrings inside the aggregate buffer to window it (`internal/wsdashboard/frame_window.go:52,143`). `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:546,565,569`) likewise renders and discards a complete board solely to extract links.
2. **Unbounded full-history cloning and projection:** Warm reads invoke `SnapshotWithHolds` (`whiteboard_store.go:77`, `internal/wswhiteboard/board_db_holds.go:34`, `entry_json.go:118,140`), structurally cloning every topic entry in the board under lock. Cold session switches load and unmarshal every topic, every entry, and every joined panel body (`internal/wswhiteboard/board_db_import.go:138,155,186,292`). `BuildView` (`internal/wswhiteboard/view.go:597,612,709,725,798`), `streamView` (`stream_view.go:218,259,325`), and `timelineView` (`timeline_view.go:114,262`) traverse the entire retained history and allocate every older page, while anchoring every entry sharing the latest batch `Entry.Seq` so a large single-turn batch defeats any tail cap.
3. **Full-topic re-render on `▲ 위쪽 더 불러오기`:** `GET /s/:id/topic` accepts only topic names or a single target with no range cursor (`internal/wsdashboard/topic_history_route.go:35`). The first click on a history gap builds a complete board view (`internal/mcp/dashboard_topic_history.go:99`), disables lazy history (`internal/wswhiteboard/render_topics.go:154,160`), and transfers the entire topic's rendered history to `stream.js` (`internal/wswhiteboard/assets/stream.js:277,386,435`).

This ticket retires aggregate full-board HTML from canonical live paths, replaces full-history cloning/scanning with a bounded tail display projection backed by indexed SQLite seek queries, and adds an opt-in cursor-based range endpoint for incremental `▲ 위쪽 더 불러오기` expansion. It is logically independent of Stage 1 warm-path `p.mu`/mailbox/Server-Timing fixes and carries no `blocked-by:`.

## Decisions

- **Compatibility Tier: T0 (transparent)** — per `ai-docs/manuals/release-compatibility.md`:
  - Canonical SQLite schema version and authoritative tables/values remain strictly unchanged (`internal/wswhiteboard/board_db_import.go:145` rejects unknown schema versions). Any derived projection metadata or in-memory summary is disposable and validated against board generation so writes by an older binary cannot leave stale state.
  - Existing no-range `/topic?name=...` and `/topic?target=...` responses, legacy SSE `region` fallback serialization, and `BoardDB.ExportArchive` ZIP backup layout (`internal/mcp/dashboard_page.go:432,444`, `internal/wswhiteboard/board_db_archive.go:18,30,38`) remain unchanged.
  - Range loading uses additive optional query parameters (`before` / `after` / `limit`) that legacy clients never send.
- **Units-first live rendering with explicit legacy SSE fallback:** Canonical live projection, hashing, windowing, and topic-delta reads MUST NOT materialize aggregate full-board HTML.
  - `boardTopicState.event` (`internal/wsdashboard/board_topics.go:118`) retains its existing wire contract: topic deltas when shell is unchanged, and on-demand serialization from structured shell + units ONLY when serving an explicit legacy full-region response.
  - Preserve per-topic `data-th` hashes and compute the aggregate board digest incrementally over ordered unit bytes + shell bytes (preserving `TopicUnit.after` ordering at `internal/wswhiteboard/render.go:412`).
  - Replace `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:546,565,569`) with incremental topic traversal / direct link extraction preserving existing link-discovery rules without constructing a discarded full board.
  - *Rejected:* Breaking legacy SSE `region` events (would require a T3/protocol migration) or keeping aggregate rendering and stripping it post-hoc (preserves O(N) allocation).
- **Dedicated tail-bound `BoardDisplayProjection` (never a truncated `State`):** Introduce a dedicated display projection struct rather than feeding a truncated `State` into `BuildView` (which would break open-item counts, `<ws:wref>` resolution, and gap accounting):
  - Includes: topic metadata/ordering/state/dependencies/badges, **all** open items and holds, **all current active named panels** per topic (with predecessor/version metadata needed for current-panel diffs and version counts), at most `N` recent history entries per topic, exact renderable history counts, remaining counts, and `entry_seq` gap boundaries.
  - **Split oversized latest batches:** Cap initial visible tail entries strictly at `N` even when a single turn's `Entry.Seq` batch exceeds `N` (`timeline_view.go:262`), placing earlier entries of that batch behind the history gap while keeping all open items and current active panels visible.
  - **Independent `<ws:wref>` lookup metadata:** Maintain reference lookup metadata (`internal/wswhiteboard/wref.go:32,54,90`) incrementally/cached alongside the board generation so references to older entries outside the tail window remain resolved without scanning all entries on every read.
  - **Eliminate eager cold-load full history unmarshal:** On cold session switch, avoid loading and unmarshaling all historical entries via `BoardDB.load()` (`board_db_import.go:138,155,186,292`); query topic metadata + bounded tail rows using the existing composite index `entries_topic_seq(topic_dir, entry_seq)` (`internal/wswhiteboard/board_db.go:130`) with `WHERE topic_dir = ? AND entry_seq < ? ORDER BY entry_seq DESC LIMIT ?` (reversing in memory for chronological display). Use globally unique `entry_seq` — NOT `Entry.Seq` — as the cursor key.
  - *Rejected:* Truncating `State` before `BuildView` (corrupts counts/diffs/`<ws:wref>`); adding tail slicing only after eager `BoardDB.load()` (leaves cold session switches O(total entries)).
- **Additive incremental `/topic` range loading:**
  - Add `/topic?name=<topic>&before=<entry_seq>&limit=<k>` and `/topic?name=<topic>&after=<entry_seq>&limit=<k>`: single topic, single exclusive direction (`before` XOR `after`), clamped `limit` (default 50, hard max e.g. 200), rejecting ambiguous parameter combinations (`400`).
  - Response returns only chronological rendered row fragments for the requested slice plus `first_seq`, `last_seq`, `remaining` gap count, and board incarnation/revision metadata.
  - Cache range responses by `(board incarnation/revision, topic, direction, cursor, limit, lang, theme, relevant dependency versions)` instead of topic-only keys (`internal/mcp/dashboard_topic_history.go:143,222`, `stream.js:290`).
  - Client `stream.js` (`▲ 위쪽 더 불러오기`) requests the next `before` slice adjacent to the clicked gap, deduplicates by stable entry/row key, inserts only the returned rows adjacent to the gap, updates or removes the gap based on `remaining`, preserves scroll position anchored to the first already-visible row, and ignores/rejects responses whose board incarnation was superseded.
  - Keep separate existing no-range flows (`target` jump navigation, lazy panel-body hydration, image refresh, detached virtualized roots at `stream.js:457,587,607,622`) working without regression.
- **Ctrl+K search completeness boundary:** Tracker palette search (`internal/wsdashboard/assets/dashboard-tracker-palette.js:43,81,149`) runs only on explicit search invocation, not on session switch. Preserve full-history search completeness unchanged in this ticket (structured server-side search + target-range hydration is out of scope and deferred to a separate follow-up if needed).

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md` (if any gap/loading markup or styling changes)
  - `ai-docs/manuals/frontend-typescript.md` (if any `agents-plugin-tool/frontend/` module or generated asset is touched)
- **Zero full-board HTML on canonical live reads:** Keep `BoardDB.ExportArchive` (`board_db_archive.go`) complete and untouched; do not break legacy SSE `region` fallback or custom `pageSource` fallbacks.
- **Database schema stability:** Do NOT bump SQLite `board_db` schema version or break backward readability/writability by `0.55.1` binaries (`board_db_import.go:145`).
- **Performance (`performance.md`):** Memory-first warm reads with zero interactive SQLite/file reads on unchanged board generations; bounded row reads on cold load and range seek; zero full-state deep clones on live SSR reads.
- **Code hygiene:** LF-only line endings; keep newly authored or under-40KiB files under 40 KiB; keep `GOOS=windows go vet ./...` and all 11 `wsi18n` locale tables passing if any UI strings change.

## Prior Art

- Existing SQLite composite index `entries_topic_seq(topic_dir, entry_seq)` (`internal/wswhiteboard/board_db.go:130`).
- Per-topic structured `BoardUnits` theme cache (`internal/wsdashboard/board_units.go:32`) and `TopicUnit.after` ordering (`internal/wswhiteboard/render.go:412`).
- Structured `<ws:wref>` lookup (`internal/wswhiteboard/wref.go:32,54`) and badge computation in `pageDataBase` (`internal/wswhiteboard/render.go:629,644`).
- Existing topic history route & client gap hydration (`internal/wsdashboard/topic_history_route.go:35`, `internal/mcp/dashboard_topic_history.go:99`, `internal/wswhiteboard/assets/stream.js:277,386,435`).

## Phases

### Phase 1: Units-first live SSR, tail-bound display projection, and bounded cold-load seek

Eliminate aggregate full-board HTML and O(total history) cloning/scanning from live dashboard reads and cold session switches:

1. **Tail-bound `BoardDisplayProjection` & bounded cold load (`internal/wswhiteboard/`, `internal/mcp/whiteboard_store.go`, `dashboard_page.go`):**
   - Introduce `BoardDisplayProjection` carrying topic metadata/ordering/state/dependencies/badges, all open items & holds, all current active named panels (with predecessor/version metadata), at most `N` recent history entries per topic (splitting oversized single-turn `Entry.Seq` batches across the history gap), exact renderable/remaining counts, and `entry_seq` gap bounds.
   - Replace warm-read full `SnapshotWithHolds` deep cloning on the live SSR path with generation-tracked immutable projection reads.
   - Replace eager full-history unmarshaling during cold session-switch reads (`board_db_import.go`) with bounded `entries_topic_seq(topic_dir, entry_seq)` DESC queries (`LIMIT`) plus rebuildable generation-validated topic/panel/reference summaries.
   - Maintain independent `<ws:wref>` reference lookup metadata so references to entries outside the tail window stay resolved without full-history rescans.
2. **Units-first renderer, incremental digest, and windowing (`internal/wswhiteboard/render.go`, `render_topics.go`, `internal/wsdashboard/board_units.go`, `page_regions.go`, `frame_window.go`, `pageview_session.go`, `sse.go`, `board_topics.go`):**
   - Render structured topic units and board shell directly without executing the aggregate `board` template or calling `collectTopicRegions` reverse decomposition on live reads.
   - Compute per-topic `data-th` hashes and incremental aggregate board digest directly from ordered unit bytes + shell bytes (preserving `TopicUnit.after` ordering).
   - Assemble framed topic windows and stubs directly from units + shell in `frame_window.go` instead of slicing an aggregate board string.
   - Retain explicit on-demand aggregate serialization ONLY for legacy SSE full-region fallback responses (`board_topics.go:118`) and preserve `BoardDB.ExportArchive` untouched.
   - Update `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:546,565,569`) to extract links via incremental topic/panel traversal without rendering a discarded full board.

**Verification (Phase 1):**
- Unit & benchmark/allocation tests proving a board with 5,000+ historical entries performs bounded O(topics × N) row reads and projection work on both warm reads and genuine cold session switches (without cloning all 5,000 entries or materializing aggregate board HTML).
- Oversized single-turn `Entry.Seq` batch (> `N` entries in one batch) splits cleanly across the history gap while preserving all open items, holds, badges, and current active panels.
- `<ws:wref>` targeting an entry outside the tail window still resolves accurately.
- Incremental board digest & topic `data-th` hashes match expected values; legacy SSE full-region fallback and `BoardDB.ExportArchive` ZIP backup round-trip pass unchanged.
- `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/...` (targeted + full affected suites) and `GOOS=windows go vet ./...` PASS.

### Phase 2: Incremental `/topic` range endpoint and `stream.js` gap insertion

Build on Phase 1's `entry_seq` gap cursors and per-entry units-first renderer to make `▲ 위쪽 더 불러오기` strictly incremental over the wire and DOM:

1. **Additive range mode on `GET /s/:id/topic` (`internal/wsdashboard/topic_history_route.go`, `internal/mcp/dashboard_topic_history.go`, `internal/wswhiteboard/render_topics.go`):**
   - Support `/topic?name=<topic>&before=<entry_seq>&limit=<k>` and `/topic?name=<topic>&after=<entry_seq>&limit=<k>` alongside unchanged legacy `name`/`target` calls.
   - Validate single topic + exclusive direction + clamped `limit`; return `400` on invalid/ambiguous combinations.
   - Query only the requested bounded `entry_seq` slice via Phase 1's indexed seek, render only those chronological row fragments, and return `{rows_html, first_seq, last_seq, remaining, incarnation, revision}` (or matching JSON/envelope contract consistent with `topic_history_route.go`).
   - Key server-side range cache by board incarnation/revision, topic, direction, cursor, limit, lang, theme, and relevant dependency versions.
2. **Client incremental insertion & scroll anchoring (`internal/wswhiteboard/assets/stream.js`, any frontend bundle/tests):**
   - Wire `▲ 위쪽 더 불러오기` gap clicks to request `before=<gap_top_seq>&limit=<page_size>`.
   - Deduplicate incoming rows by stable entry/row key, insert ONLY the returned slice adjacent to the clicked gap, update remaining count / gap cursor bounds (removing the gap when `remaining == 0`), preserve scroll anchor on the first already-visible row, and drop responses whose board incarnation/revision no longer matches the live board.
   - Preserve non-range flows (`target` jump, lazy panel-body hydration, image refresh, detached virtualized roots, and Ctrl+K palette search completeness).

**Verification (Phase 2):**
- Go HTTP/handler tests (`-race`): `before` / `after` / `limit` pagination walks a multi-page topic without duplicates or gaps, returns `400` on ambiguous params, clamps `limit`, invalidates cache cleanly on board update/incarnation change, and keeps legacy no-range `/topic` responses identical.
- Browser E2E test (Playwright/Chromium via existing `wsdashboard` browser harness): clicking `▲ 위쪽 더 불러오기` on a multi-page topic fetches only the bounded `before` slice (assert wire payload contains only slice rows, not full topic), prepends cleanly without duplicate rows, maintains scroll anchor on the first previously visible row, handles concurrent live board updates without corrupting the gap, and removes the button when exhausted.
- Full verification: `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/...`, frontend build+verify (if frontend touched), `wsi18n`, and `GOOS=windows go vet ./...` PASS.
