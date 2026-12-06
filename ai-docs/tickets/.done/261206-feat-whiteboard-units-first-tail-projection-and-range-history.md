---
title: "화이트보드 유닛 우선 SSR · tail-bound 프로젝션 · ▲ 더 불러오기 range 증분 로드"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: e28b8853b075398b
completed: 2026-12-07
---

# Whiteboard Units-First Live SSR, Tail-Bound Projection, and Incremental Range History Loading

## Background

Long-running lead sessions accumulate thousands of whiteboard log entries, closed topics, and historical panel versions. Even with lazy history enabled, live dashboard reads and older-history expansion still scale O(total retained history) across three layers:

1. **Aggregate full-board HTML construction on live reads:** `ReadPageLangTiming` calls `RenderRegionsWithTopics` (`agents-plugin-tool/internal/mcp/dashboard_page.go:366`), which executes the complete `board` template into an aggregate HTML buffer (`internal/wswhiteboard/render.go:437,456`), then walks the already-assembled HTML to extract per-topic units (`internal/wswhiteboard/render_topics.go:79`), themes and hashes the aggregate board (`internal/wsdashboard/board_units.go:32,47`), and finally locates unit substrings inside the aggregate buffer to window it (`internal/wsdashboard/frame_window.go:52,143`). `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:546,565,569`) likewise renders and discards a complete board solely to extract links.
2. **Unbounded full-history cloning and projection:** Warm reads invoke `SnapshotWithHolds` (`whiteboard_store.go:77`, `internal/wswhiteboard/board_db_holds.go:34`, `entry_json.go:118,140`), structurally cloning every topic entry in the board under lock. Cold session switches load and unmarshal every topic, every entry, and every joined panel body (`internal/wswhiteboard/board_db_import.go:138,155,186,292`). `BuildView` (`internal/wswhiteboard/view.go:597,612,709,725,798`), `streamView` (`stream_view.go:218,259,325`), and `timelineView` (`timeline_view.go:114,262`) traverse the entire retained history and allocate every older page, while anchoring every entry sharing the latest batch `Entry.Seq` so a large single-turn batch defeats any tail cap.
3. **Full-topic re-render on `▲ 위쪽 더 불러오기`:** `GET /s/:id/topic` accepts only topic names or a single target with no range cursor (`internal/wsdashboard/topic_history_route.go:35`). The first click on a history gap builds a complete board view (`internal/mcp/dashboard_topic_history.go:99`), disables lazy history (`internal/wswhiteboard/render_topics.go:154,160`), and transfers the entire topic's rendered history to `stream.js` (`internal/wswhiteboard/assets/stream.js:277,386,435`).

4. **Automatic full-topic `/topic` waterfall on session switch:** Live testing (`PID 4056 @ 14379319a`, after Stage 1 `65487a9bf`, on an 8.9 MiB `.board.sqlite`+WAL board) showed one session switch firing three singular `/s/{id}/topic?name=...` requests (`1.09s`, `1.11s`, `837ms`) with no `▲` click. The route (`internal/wsdashboard/page_routes.go:350` → `handleTopicHistory`; client `internal/wsdashboard/assets/dashboard-board.js:22-24`) is reached automatically by the 800px visibility fill (`internal/wswhiteboard/assets/stream-navigation.js:256,292,301`, armed by `init` at `:395,433`), restored loaded history (`stream-navigation.js:187,204` → `stream.js:703,714` `rehydrate`/`fetchNames`), deferred closed-topic templates (`stream-navigation.js:347-357,383`), and lazy earlier-panel-version bodies (`stream.js:760` toggle → `hydrateTopic`, `stream.js:573`). Each history-cache miss (`internal/mcp/dashboard_topic_history.go:73-149`) calls `lookupRecord` (`dashboard_sessions.go:1096` → `whiteboard_store.go:77` → `SnapshotWithHolds` full-board deep clone, `internal/wswhiteboard/board_db_holds.go:35-40`), runs full-board `BuildView` (`view.go:614,704,717`), and renders the topic's full un-lazied history (`render_topics.go:160,168,175-176`, `render.go:666-671`), with no coalescing across concurrent misses.

This ticket retires aggregate full-board HTML from canonical live paths, replaces full-history cloning/scanning with a bounded tail display projection backed by indexed SQLite seek queries, adds an opt-in cursor-based range endpoint for incremental `▲ 위쪽 더 불러오기` expansion, and bounds every automatic `/topic` request a session switch can fire behind a topic-scoped, singleflight-coalesced projection. It is logically independent of Stage 1 warm-path `p.mu`/mailbox/Server-Timing fixes and carries no `blocked-by:`.

## Decisions

<!-- next-id: 2627 -->

- **Owner decision `(2620)=a` — bounded automatic session-switch hydration:** A session switch MUST NOT trigger any unbounded full-topic history fetch, and every `/s/{id}/topic` cache miss (ranged or legacy) computes from a topic-scoped projection with concurrent misses coalesced. This supersedes the earlier preservation of automatic no-range `hydrateTopic` flows; only explicit user actions keep the legacy full-topic request shape (see the automatic-hydration and scoped-projection decisions below).
- **Compatibility Tier: T0 (transparent)** — per `ai-docs/manuals/release-compatibility.md`:
  - Canonical SQLite schema version and authoritative tables/values remain strictly unchanged (`internal/wswhiteboard/board_db_import.go:145` rejects unknown schema versions). Any derived projection metadata or in-memory summary is disposable and validated against board generation so writes by an older binary cannot leave stale state.
  - Existing no-range `/topic?name=...` and `/topic?target=...` responses, legacy SSE `region` fallback serialization, and `BoardDB.ExportArchive` ZIP backup layout (`internal/mcp/dashboard_page.go:432,444`, `internal/wswhiteboard/board_db_archive.go:18,30,38`) remain unchanged on the wire: legacy `/topic` answers stay byte-identical (same envelope, same full-topic sections), computed through the topic-scoped projection and singleflight of `(2620)=a` instead of a full-board clone and `BuildView`.
  - Range, tail, and panel-body loading use additive optional query parameters (`before` / `after` / `limit` / `tail` / `entry`) that legacy clients never send.
- **Units-first live rendering with explicit legacy SSE fallback:** Canonical live projection, hashing, windowing, and topic-delta reads MUST NOT materialize aggregate full-board HTML.
  - `boardTopicState.event` (`internal/wsdashboard/board_topics.go:118`) retains its existing wire contract: topic deltas when shell is unchanged, and on-demand serialization from structured shell + units ONLY when serving an explicit legacy full-region response.
  - Preserve per-topic `data-th` hashes and compute the aggregate board digest incrementally over ordered unit bytes + shell bytes (preserving `TopicUnit.after` ordering at `agents-plugin-tool/internal/wswhiteboard/render.go#L412-L419`).
  - Replace `ReadOutsideLinks` (`internal/mcp/dashboard_page.go:546,565,569`) with incremental topic traversal / direct link extraction preserving existing link-discovery rules without constructing a discarded full board.
  - *Rejected:* Breaking legacy SSE `region` events (would require a T3/protocol migration) or keeping aggregate rendering and stripping it post-hoc (preserves O(N) allocation).
- **Dedicated tail-bound `BoardDisplayProjection` (never a truncated `State`):** Introduce a dedicated display projection struct rather than feeding a truncated `State` into `BuildView` (which would break open-item counts, `<ws:wref>` resolution, and gap accounting):
  - Includes: topic metadata/ordering/state/dependencies/badges, **all** open items and holds, **all current active named panels** per topic (with predecessor/version metadata needed for current-panel diffs and version counts), at most `N` recent history entries per topic, exact renderable history counts, remaining counts, and `entry_seq` gap boundaries.
  - **Tail size `N = 50`** (one named constant shared with the range `limit` default): 50 over a smaller/configurable value - it matches the existing 50-entry lazy-history seam (`timeline_view.go:262-263` comment) and the range page default, so the first `▲` click doubles the visible history without a new tunable.
  - **Cold-load summaries without a full entry scan:** current active panel identity, panel predecessor/version counts, and per-topic renderable counts live in entry JSON, not in indexed columns, and the schema cannot change. Keep them in a disposable derived summary (an extra `CREATE TABLE IF NOT EXISTS` side table that no authoritative read depends on, or an equivalent in-memory cache persisted nowhere authoritative) stamped with `board_meta.generation`; every write (including a `0.55.1` binary's, `board_db_write.go:121,199`) bumps the generation, so a stamp mismatch triggers one rebuild scan, after which cold switches stay bounded. `<ws:wref>` targets outside the tail resolve by indexed `entries.entry_id` primary-key point lookups, cached per generation. The side-table route over a `json_extract` scan or a once-per-process full load - both keep every cold switch O(total entries), contradicting the bounded-cold-load constraint; the side table is non-authoritative and is the derived metadata the T0 decision permits. `ExportArchive` and archive import neither read nor write it. Verification measures steady-state cold switches (valid stamp) as bounded and the mismatch rebuild as a single, separately reported scan.
  - **Split oversized latest batches:** Cap initial visible tail entries strictly at `N` even when a single turn's `Entry.Seq` batch exceeds `N` (`timeline_view.go:262`), placing earlier entries of that batch behind the history gap while keeping all open items and current active panels visible.
  - **Independent `<ws:wref>` lookup metadata:** Maintain reference lookup metadata (`internal/wswhiteboard/wref.go:32,54,90`) incrementally/cached alongside the board generation so references to older entries outside the tail window remain resolved without scanning all entries on every read.
  - **Eliminate eager cold-load full history unmarshal:** On cold session switch, avoid loading and unmarshaling all historical entries via `BoardDB.load()` (`board_db_import.go:138,155,186,292`); query topic metadata + bounded tail rows using the existing composite index `entries_topic_seq(topic_dir, entry_seq)` (`agents-plugin-tool/internal/wswhiteboard/board_db.go#L136-L142`) with `WHERE topic_dir = ? AND entry_seq < ? ORDER BY entry_seq DESC LIMIT ?` (reversing in memory for chronological display). Use globally unique `entry_seq` — NOT `Entry.Seq` — as the cursor key.
  - *Rejected:* Truncating `State` before `BuildView` (corrupts counts/diffs/`<ws:wref>`); adding tail slicing only after eager `BoardDB.load()` (leaves cold session switches O(total entries)).
- **Additive incremental `/topic` range loading:**
  - Add `/topic?name=<topic>&before=<entry_seq>&limit=<k>` and `/topic?name=<topic>&after=<entry_seq>&limit=<k>`: single topic, single exclusive direction (`before` XOR `after`), clamped `limit` (default 50, hard max 200; an integer outside `[1, 200]` clamps into range), rejecting ambiguous parameter combinations, a non-integer cursor or `limit`, `target` combined with a range cursor, `tail` or `entry` combined with a range cursor or `limit`, or more than one `name` (`400`).
  - Response returns only chronological rendered row fragments for the requested slice plus `first_seq`, `last_seq`, `remaining` gap count, and board incarnation/revision metadata.
  - **Range envelope:** JSON `{"topic","rows_html","first_seq","last_seq","remaining","incarnation","revision"}` served through the route's existing `serveRevalidatedJSON` (weak ETag, `private, no-cache`, gzip for large bodies), with row frames themed via `ThemeFrames` like the legacy fragments. A JSON object over an HTML-with-headers response: the route's only answer shape is JSON plus ETag revalidation (`topic_history_route.go` `handleTopicHistory`), so clients and caches reuse one path. An empty slice answers `rows_html: ""`, `remaining: 0`, and null `first_seq`/`last_seq`. `incarnation` is the board instance and `revision` its generation, which the client compares against the live board.
  - Cache range responses by `(board incarnation/revision, topic, direction, cursor, limit, lang, theme, relevant dependency versions)` extending the existing board instance/revision/holds and dependency-validated per-topic cache (agents-plugin-tool/internal/mcp/dashboard_topic_history.go#L91-L95, agents-plugin-tool/internal/mcp/dashboard_topic_history.go#L154-L160, agents-plugin-tool/internal/mcp/dashboard_topic_history.go#L224-L264); client in-flight requests are keyed by query (agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L287-L303).
  - Client `stream.js` (`▲ 위쪽 더 불러오기`) requests the next `before` slice adjacent to the clicked gap, deduplicates by stable entry/row key, inserts only the returned rows adjacent to the gap, updates or removes the gap based on `remaining`, preserves scroll position anchored to the first already-visible row, and ignores/rejects responses whose board incarnation was superseded.
  - Explicit user-action no-range flows keep the legacy request shape and work without regression: `target` jump navigation, remote panel cards (`internal/wsdashboard/assets/panelcard.js:254-265`), Ctrl+K search hydration, image refresh on a live image-stamp change (`stream.js:676-697`; a session switch resets the stamp at `stream-navigation.js:758`, so it never fires on switch), and detached virtualized roots (`stream.js:457,587,607,622`). Automatic flows move to the bounded modes below.
- **Bounded automatic hydration (`(2620)=a`):** Every `/topic` request a page load or session switch issues without a user click is bounded by `limit`/`tail` (hard max 200 rows per topic) or by a single entry; none requests a topic's full history.
  - **Visibility fill** (`fillLater`, `stream-navigation.js:256,292,301`, armed at `:395,433`): the bottom `WINDOW_PX` fills from the server-rendered tail rows first; only when the window reaches a `data-lazy` gap before it is covered does the reveal issue one range page `before=<gap cursor>&limit=N`, at most one per reveal. A gap still lazy afterwards stays a `▲` affordance. `(2624)` One bounded page per reveal over repeated pages until `WINDOW_PX` is covered - `N = 50` rows exceed `WINDOW_PX` in practice, and a single request per reveal keeps the switch's request count proportional to revealed topics.
  - **Restored history** (`restore` → `rehydrate`, `stream-navigation.js:187,204`, `stream.js:703,714`): rows the reader had loaded but the new render left behind the gap come back through one range page `before=<gap cursor>&limit=<missing row count clamped to [N, 200]>`; rows past that cap stay behind the gap with its `remaining` count. A deferred lazy topic template the snapshot names materializes through the tail mode below. `(2624)` One clamped page over restoring every previously loaded row - restoring all rows is unbounded by construction, and the reader keeps `▲` for anything deeper.
  - **Deferred closed topics** (`watchDeferred` → `hydrateDeferredTpls` → `fetchNames`, `stream-navigation.js:347-357,383`) and the restore path above request `/topic?name=<t>[&name=<t2>...]&tail=<k>` (`k` default `N`, clamped to `[1, 200]`, at most 256 names per request as the client already batches at `stream.js:330`). The answer keeps the legacy `{"topics":[{"name","html"}]}` envelope; each `html` is that topic's section rendered lazily from the Phase 1 tail-bound projection (at most `k` history rows, a `data-lazy` gap carrying its `entry_seq` cursor and `remaining`, earlier panel bodies lazy), identical to the section a live SSR render of the same topic emits. `tail` combined with `target` or `entry`, or a non-integer `tail`, answers `400`. The shell history memo (`window.wbHistoryCache`, `internal/wsdashboard/assets/dashboard-board.js:40-52`, keyed by session, theme, language, image stamp, `data-th`, and name) holds full-topic answers, so a `tail` answer is stored under a key that also carries the mode and `k` (or not stored), and never satisfies a later full-topic lookup. `(2623)` An additive `tail` mode reusing the legacy envelope over a new section envelope or client-side suppression of deferred-topic materialization - the client's `enqueueHydrate` already consumes that envelope, and suppression would leave a revealed closed topic empty.
  - **Lazy earlier-panel-version bodies** (`stream.js:760` toggle on `.entry-body[data-lazy]`): request `/topic?name=<topic>&entry=<entry_id>` (the enclosing `article[data-entry]` ID, `assets/page.tmpl:77`) and answer `{"topic","entry","body_html","incarnation","revision"}` through `serveRevalidatedJSON` with frames themed via `ThemeFrames`; the body resolves by `entries.entry_id` point lookup and renders that single panel body. An unknown entry or one outside the named topic answers `404`; `entry` with `target`, a range cursor, `limit`, `tail`, or more than one `name` answers `400`. `(2622)` A dedicated single-entry body mode over range-fetching the entry's row or hydrating the topic - the lazy node is a body inside an already-rendered row, so the row or topic would ship unneeded markup.
  - *Rejected:* Keeping automatic no-range `hydrateTopic` on these paths (the measured `~1s`-per-request waterfall); suppressing visibility fill outright (leaves the bottom window short when the tail is shorter than `WINDOW_PX`).
- **Topic-scoped `/topic` projection with singleflight (`(2620)=a`):**
  - A `/s/{id}/topic` cache miss of any mode (legacy `name`/`target`, range, `tail`, `entry`) resolves the board handle and its key (root, incarnation, revision, held IDs) without `lookupRecord`'s full record load, as `peekHistoryBoard` (`internal/mcp/dashboard_topic_history.go:165-171`) already does, and never calls `SnapshotWithHolds` or a full-board `BuildView`. It projects only the requested topics: their metadata and entries through `entries_topic_seq` (all of a topic's entries for a legacy full-topic answer, a bounded slice otherwise), plus the board-wide render inputs from Phase 1's generation-stamped summary and projection (open items and holds, dependencies and badges, the stored-panel set that `BuildView` now collects by walking every topic at `view.go:704-708`, `<ws:wref>` targets via cached `entry_id` point lookups). `target` resolves its topic by point lookup instead of `State.TargetTopic` over a clone.
  - Concurrent misses coalesce per flight key `(topicHistoryBoard key, lang, normalized request)`, where the normalized request is the mode plus its sorted names, target, cursor, limit, tail, or entry. The pattern follows Stage 1's per-root render flight (`internal/wsdashboard/stream_render.go:27-60`): the first miss runs the projection and render, later identical misses wait and share its result, and the flight releases on every exit, panic included. Dependency validation (ticket statuses, agent stamp, image sources) stays where the per-topic cache already checks it (`dashboard_topic_history.go:224-264`): a waiter whose dependencies differ from the flight's captured ones re-checks the cache after the flight and computes on a mismatch. `(2625)` Board key, language, and normalized request as the flight key over also folding dependency stamps into it - those stamps are only known after a render captures them, and the cache's post-hit validation already covers them.
  - *Rejected:* Keeping the full-board clone plus `BuildView` for legacy callers (O(board) per miss, which is the measured cost); a whole-board view memo shared across topics (still builds O(board) once per generation and holds it resident).
- **Ctrl+K search completeness boundary:** Tracker palette search (`internal/wsdashboard/assets/dashboard-tracker-palette.js:43,81,149`) runs only on explicit search invocation, not on session switch. Preserve full-history search completeness unchanged in this ticket (structured server-side search + target-range hydration is out of scope and deferred to a separate follow-up if needed).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`; applies if any gap/loading markup or styling changes)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`; applies if any frontend module or generated asset is touched)
- Read every convention above before editing.
- **Zero full-board HTML on canonical live reads:** Keep `BoardDB.ExportArchive` (`board_db_archive.go`) complete and untouched; do not break legacy SSE `region` fallback or custom `pageSource` fallbacks.
- **Database schema stability:** Do NOT bump SQLite `board_db` schema version or break backward readability/writability by `0.55.1` binaries (`board_db_import.go:145`).
- **Performance (`performance.md`):** Memory-first warm reads with zero interactive SQLite/file reads on unchanged board generations; bounded row reads on cold load and range seek; zero full-state deep clones on live SSR reads and on `/topic` misses of every mode.
- **Code hygiene:** LF-only line endings; keep newly authored or under-40KiB files under 40 KiB; keep `GOOS=windows go vet ./...` and all 11 `wsi18n` locale tables passing if any UI strings change.

## Prior Art

- Existing SQLite composite index `entries_topic_seq(topic_dir, entry_seq)` (`agents-plugin-tool/internal/wswhiteboard/board_db.go#L136-L142`).
- Per-topic structured `BoardUnits` theme cache (`internal/wsdashboard/board_units.go:32`) and `TopicUnit.after` ordering (`agents-plugin-tool/internal/wswhiteboard/render.go#L412-L419`).
- Structured `<ws:wref>` lookup (`internal/wswhiteboard/wref.go:32,54`) and badge computation in `pageDataBase` (`internal/wswhiteboard/render.go:629,644`).
- Existing topic history route & client gap hydration (`internal/wsdashboard/topic_history_route.go:35`, `internal/mcp/dashboard_topic_history.go:99`, `internal/wswhiteboard/assets/stream.js:277,386,435`).
- Stage 1 per-root render flight (`65487a9bf`; `internal/wsdashboard/stream_render.go:27-60` `waitRenderFlight` / `finishFlight`) — the singleflight pattern Phase 3 follows. Clone-free board keying in `peekHistoryBoard` (`internal/mcp/dashboard_topic_history.go:165-171`).

## Prior Decisions

- d697d292 (2026-12-01, commit): "The full-history route constructs a separate view and fragment cache; it needs the same resident AgentResolver as the served board." — bearing: constrains
- e629248e (2026-11-20, commit): "Removed the unsupported disk-page renderer, wrapper, polling script, static-only helpers, and unreachable unframed asset branches while preserving LayoutFull, RenderRegions, topic paging, frames" — bearing: constrains
- 261115-feat-ws-dashboard-board-topic-transport (2026-11-15, commit): "Keep the memo in MCP, where the complete render inputs and external watches are known; folder metadata identity and board sequence alone must not invalidate unrelated topics." — bearing: constrains
- 261107-feat-ws-dashboard-i18n (2026-11-07, commit): "Language is resolved server-side (cookie, then Accept-Language, then English) and carried in views (Lang/LangPref), so render signatures and existing tests stay unchanged; an empty Lang is English." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/, agents-plugin-tool/internal/mcp/dashboard_page.go, agents-plugin-tool/internal/wsdashboard/topic_history_route.go |
| scope.surface | cross-module | Whiteboard renderer, MCP source, dashboard HTTP/SSE and browser history consumer |
| scope.new_public_symbol | yes | Phase 1 introduces BoardDisplayProjection across Go packages |
| scope.new_type_contract | yes | BoardDisplayProjection, Phase 2 range response envelope, Phase 3 `tail`/`entry` modes and topic-history singleflight |
| scope.test_surface | existing | Existing wswhiteboard and wsdashboard test suites; range cases and allocation benchmarks are planned |
| complexity.reuse_points | confirmed | Read entries_topic_seq index, TopicUnit, boardTopicState.event and topic history memo from HEAD via git show (sparse checkout) |
| complexity.side_effect_risk | high | Replaces shared live rendering and cold-load behavior while retaining legacy serialization |
| risk.correctness | high | Exact counts, panel predecessors, references and exclusive cursors must survive bounded projection |
| risk.fit | moderate | Projection crosses store, renderer, transport and browser boundaries |
| risk.test | high | Requires genuine cold-load measurements, allocation bounds and browser scroll/concurrency checks |
| risk.security_or_contract | high | Must preserve schema, legacy SSE, sandboxed rendered fragments and archive contracts |

## Phases

### Phase 1: Units-first live SSR, tail-bound display projection, and bounded cold-load seek

Eliminate aggregate full-board HTML and O(total history) cloning/scanning from live dashboard reads and cold session switches:

1. **Tail-bound `BoardDisplayProjection` & bounded cold load (`internal/wswhiteboard/`, `internal/mcp/whiteboard_store.go`, `dashboard_page.go`):**
   - Introduce `BoardDisplayProjection` carrying topic metadata/ordering/state/dependencies/badges, all open items & holds, all current active named panels (with predecessor/version metadata), at most `N` recent history entries per topic (splitting oversized single-turn `Entry.Seq` batches across the history gap), exact renderable/remaining counts, and `entry_seq` gap bounds.
   - Replace warm-read full `SnapshotWithHolds` deep cloning on the live SSR path with generation-tracked immutable projection reads.
   - Replace eager full-history unmarshaling during cold session-switch reads (`board_db_import.go`) with bounded `entries_topic_seq(topic_dir, entry_seq)` DESC queries (`LIMIT`) plus the rebuildable generation-stamped topic/panel summary and `entry_id` point lookups settled in `## Decisions`.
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
- Generation-stamp mismatch (simulate a write that does not update the derived summary, as a `0.55.1` binary would) triggers exactly one rebuild, after which projected counts, current panels, and versions equal a full `BoardDB.load()` + `BuildView` reference on the same board; a `0.55.1`-shaped DB without the side table opens and projects correctly.
- Incremental board digest & topic `data-th` hashes match expected values; legacy SSE full-region fallback and `BoardDB.ExportArchive` ZIP backup round-trip pass unchanged.
- `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/...` (targeted + full affected suites) and `GOOS=windows go vet ./...` PASS.

### Result (e9349afd7) - 2026-12-06

- Landed `a7a9d6586..e9349afd7`: `BoardDisplayProjection` (`projection.go`; `ProjectState`/`BuildProjectedView` share one fact-consuming builder with `BuildView`); bounded BoardDB cold open (`board_db_display.go`, `board_db_seek.go`: `DisplayProjection`, `DisplayTopics`, `TopicEntryRange`, `CountTopicEntries`, `LookupEntries`) over a disposable `display_summary` side table stamped `{Generation, Format}`; MCP live pages on the projection; units-first `RenderUnits` with a lazy themed region (streaming digest, direct frame windows, deferred legacy SSE serializer, per-topic `VisitLinkTargets` for `ReadOutsideLinks`).
- Decisions: visible rows = current agent line + latest `Entry.Seq` batch ∩ last 50 by `entry_seq` + that batch's cap-displaced newest panel versions; lazy gaps carry exclusive `data-after`/`data-before`. Session-index fingerprint (`index_persistence.go:80,125`), search, `whiteboard.query`, legacy `/topic` (until Phase 3) and background `PeekNotify` stay full-load.
- Verification: 5,580-entry BoardDB 692 cold rows, warm 0 rows/0 allocs; 5,520-entry MCP page 648 cold rows, warm 0, no snapshot; 5,520-entry MCP→daemon frame/fragment/topics/SSE zero aggregate serializations; live 1,195,136 vs 1,866,360 B/op; oracle byte-equality (units, `data-th`, shell, legacy SSE); stale/absent/corrupt stamp → one rebuild; real `v0.55.1` interop; `GOOS=windows go vet ./...` and timer ratchet PASS. Full suites fail only on failures reproduced before this phase (2 MCP profile tests, listed browser/node fixtures); the full dashboard package exceeds 40m.

### Phase 2: Incremental `/topic` range endpoint and `stream.js` gap insertion

Build on Phase 1's `entry_seq` gap cursors and per-entry units-first renderer to make `▲ 위쪽 더 불러오기` strictly incremental over the wire and DOM:

1. **Additive range mode on `GET /s/:id/topic` (`internal/wsdashboard/topic_history_route.go`, `internal/mcp/dashboard_topic_history.go`, `internal/wswhiteboard/render_topics.go`):**
   - Support `/topic?name=<topic>&before=<entry_seq>&limit=<k>` and `/topic?name=<topic>&after=<entry_seq>&limit=<k>` alongside unchanged legacy `name`/`target` calls.
   - Validate single topic + exclusive direction + clamped `limit`; return `400` on invalid/ambiguous combinations.
   - Query only the requested bounded `entry_seq` slice via Phase 1's indexed seek, render only those chronological row fragments, and return the range envelope settled in `## Decisions` (`{topic, rows_html, first_seq, last_seq, remaining, incarnation, revision}` via `serveRevalidatedJSON`).
   - Key server-side range cache by board incarnation/revision, topic, direction, cursor, limit, lang, theme, and relevant dependency versions.
2. **Client incremental insertion & scroll anchoring (`internal/wswhiteboard/assets/stream.js`, any frontend bundle/tests):**
   - Wire `▲ 위쪽 더 불러오기` gap clicks to request `before=<gap_top_seq>&limit=<page_size>`.
   - Deduplicate incoming rows by stable entry/row key, insert ONLY the returned slice adjacent to the clicked gap, update remaining count / gap cursor bounds (removing the gap when `remaining == 0`), preserve scroll anchor on the first already-visible row, and drop responses whose board incarnation/revision no longer matches the live board.
   - Preserve the explicit user-action no-range flows (`target` jump, remote panel cards, image refresh, detached virtualized roots, and Ctrl+K palette search completeness). Automatic flows (visibility fill, restored history, deferred closed topics, lazy panel bodies) move to bounded modes in Phase 3.

**Verification (Phase 2):**
- Go HTTP/handler tests (`-race`): `before` / `after` / `limit` pagination walks a multi-page topic without duplicates or gaps, returns `400` on ambiguous params, clamps `limit`, invalidates cache cleanly on board update/incarnation change, and keeps legacy no-range `/topic` responses identical.
- Browser E2E test (Playwright/Chromium via existing `wsdashboard` browser harness): clicking `▲ 위쪽 더 불러오기` on a multi-page topic fetches only the bounded `before` slice (assert wire payload contains only slice rows, not full topic), prepends cleanly without duplicate rows, maintains scroll anchor on the first previously visible row, handles concurrent live board updates without corrupting the gap, and removes the button when exhausted.
- Full verification: `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/...`, frontend build+verify (if frontend touched), `wsi18n`, and `GOOS=windows go vet ./...` PASS.

### Result (0c324a1f1) - 2026-12-07
- Landed `645feb5bd..0c324a1f1`: optional `TopicRangeSource`; `BoardDB.TopicRange` and `RenderRangeRows`; a dependency-validated range memo; `summaryFormat` 2 stores per-entry facts in `$range:eN` rows. Client `stream-range.js` drives explicit ▲/▼.
- Decisions: `remaining` counts raw stored rows, so labels keep `data-count`. `revision` is `State.Seq` and is never gated on. Pages are strictly bounded; system runs fold per page, and the client merges seam folds.
- Verification: a limit-17 miss reads 17 rows, 17 facts and 1 point (5,580 entries; zero full loads; warm 0 SQLite). Page walks equal eager gap rows (en/ko). Chromium `TestTopicRangeGapBrowser` (light/dark, two layouts) PASS. Build, vet, Windows vet and timer ratchet PASS. MCP full suite fails only its 2 known tests. Other full-suite failures reproduce pre-change.

### Phase 3: Bounded automatic hydration, topic-scoped `/topic` projection, and singleflight

Apply owner decision `(2620)=a`: no session switch triggers an unbounded `/topic` fetch, and no `/topic` miss clones or views the whole board. `(2626)` A separate phase after Phase 2 over folding this into it - it reuses Phase 2's range mode and cursors, and touches the legacy miss path and four automatic client flows that Phase 2's `▲` work leaves alone, so each phase stays independently reviewable.

1. **Topic-scoped miss path and singleflight (`internal/mcp/dashboard_topic_history.go`, `internal/mcp/whiteboard_store.go`, `internal/wswhiteboard/`):**
   - Replace `lookupRecord` + `SnapshotWithHolds` + `BuildView` in `ReadTopicHistory` (`dashboard_topic_history.go:73-149`) with board-handle resolution as in `peekHistoryBoard` and the topic-scoped projection settled in `## Decisions`, feeding `RenderTopicFragmentsReuse` (or its scoped successor) only the requested topics plus the board-wide render inputs from Phase 1's summary.
   - Resolve `target` by point lookup instead of `State.TargetTopic`.
   - Add the per-flight-key singleflight settled in `## Decisions`, released on every exit including panic.
2. **Additive `tail` and `entry` modes (`internal/wsdashboard/topic_history_route.go`, `internal/mcp/dashboard_topic_history.go`, `internal/wswhiteboard/render_topics.go`):**
   - `tail=<k>`: legacy envelope, lazily rendered tail-bound sections, clamped `k`, at most 256 names.
   - `entry=<entry_id>` with exactly one `name`: single panel-body envelope, `404`/`400` rules as settled.
   - Both go through the same cache and flight as the other modes.
3. **Client automatic flows (`internal/wswhiteboard/assets/stream-navigation.js`, `stream.js`):**
   - `fillLater` / `fill`: fill from server tail rows first, then at most one `before` page per reveal.
   - `restore` / `rehydrate`: one clamped `before` page for missing loaded rows; deferred lazy templates via `tail`.
   - `hydrateDeferredTpls`: `tail` mode in place of `fetchNames` full-topic queries.
   - The panel-body toggle (`stream.js:760`): `entry` mode for each lazy body, not `hydrateTopic`.
   - Keep the in-flight dedup by query key (`stream.js:287-303`) and epoch checks; the explicit user-action flows keep the legacy shape.
   - Mode-qualify the shell history memo key (`dashboard-board.js:40-52`, consumed at `stream.js:328-348`) so a `tail` answer never serves a full-topic lookup.

**Verification (Phase 3):**
- Go handler tests (`-race`): legacy no-range `name` and `target` answers are byte-identical to a pre-change full-clone + `BuildView` reference on the same board, while an instrumented store reports zero `SnapshotWithHolds` / full-board `BuildView` calls and entry reads limited to the requested topics plus point lookups. `tail` answers match the live SSR section for the same topic. `entry` returns only the requested body and enforces `404`/`400`. `limit`/`tail` clamp correctly.
- Singleflight (`-race`): N concurrent identical misses on one board generation run exactly one projection and render (counted via a test hook) and all receive the same answer. A revision change during a flight does not serve the old answer to a request keyed on the new revision. A panicking render releases the flight and later requests recompute.
- **Session-switch waterfall acceptance (browser harness, Playwright/Chromium via the existing `wsdashboard` harness):** on a board with 5,000+ entries spread across topics with long histories, deferred closed topics, earlier panel versions, and a saved restore snapshot holding loaded rows, switch sessions both cold (first open) and warm (switch away and back) WITHOUT clicking `▲`. Record the full request sequence: `/fragment` → plural `/board/topics` → any automatic singular `/topic`. Assert that:
  - every automatic `/topic` carries `before`+`limit`, `tail`, or `entry` (no legacy full-topic request);
  - each answer stays within `limit` / `tail` (≤ 200) rows per topic, or one body;
  - server instrumentation records zero `SnapshotWithHolds` / full-board `BuildView` / full-entry scans across the whole sequence;
  - concurrent identical misses coalesce to one projection;
  - the restored loaded rows within the cap and the bottom `WINDOW_PX` render as before.
  Report per-request server time and response bytes against the `PID 4056 @ 14379319a` baseline (`1.09s`, `1.11s`, `837ms`).
- Browser E2E: opening an earlier panel version fetches only `entry=`; revealing a deferred closed topic fetches only `tail=`; explicit `target` jump, remote panel card, and Ctrl+K search still return complete results.
- Full verification: `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/...`, frontend build+verify (if frontend touched), `wsi18n`, and `GOOS=windows go vet ./...` PASS.

### Result (1c7061b17) - 2026-12-07
- Landed `a6ee5869b..1c7061b17`: every `/topic` mode reads scoped topics with no full board load (dependency memo; panic-safe singleflight); `tail`/`entry` modes; automatic client flows use `tail`, one `before` page, or `entry`; the history memo stores only full answers. Review fixes: overlapping folds split by entry; full rebuilds clear derived keys (`summaryFormat` 4).
- Verification: switch waterfall (7,200 entries, real MCP source, Chromium, cold/warm, no ▲): every automatic `/topic` bounded; 0 snapshots/full loads/full views; 8 concurrent misses → 1 build; median 30 ms, max 130 ms (baseline 0.84–1.11 s). Legacy answers byte-identical. Full suites: only baselines fail; dashboard exceeds 40m in companion tests.
- Open: post-write index refresh takes a full board snapshot.


## Resolution (2026-12-07)

All 3 phases landed on impl/develop/trout-tulip-arson. Changes: units-first live SSR with a tail-bound projection; bounded /topic range paging; scoped /topic for every mode with singleflight; bounded automatic hydration. code-review-lite raised 2 Important findings, both fixed.
