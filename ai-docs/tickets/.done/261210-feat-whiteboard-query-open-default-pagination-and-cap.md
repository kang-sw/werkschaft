---
title: "whiteboard.query 단일 토픽 open 기본 필터 · 항목 페이지네이션 · 16 KiB 출력 상한"
related:
  261110-feat-ws-whiteboard-query-depth-and-fields: supersedes topic-query default status from (624)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e62b652b468ffaff
sage-review-design-reviewed: e62b652b468ffaff
completed: 2026-12-10
---

# whiteboard.query open-only topic default, item pagination, and 16 KiB output cap

## Background

Live post-compaction token profiling of a hosted Claude lead session showed a single `ws/whiteboard.query({ topic: "<active-topic>", depth: "summary" })` call returning ~9,000 tokens (~36 KB) in one tool result. Today, explicit item/content queries default to `status: ["open"]` only when no target is supplied (bare calls use metadata discovery; agents-plugin-tool/internal/wswhiteboard/query_entries.go#L82-L117, agents-plugin-tool/internal/wswhiteboard/query.go#L171-L175); topic-scoped item queries return every historical settled item (`answered`, `assumed`, `withdrawn`, `superseded`) without pagination or an output byte ceiling.

This ticket bounds routine `whiteboard.query` payload size while keeping settled-item counts visible at zero extra I/O and preserving deterministic access to historical items and verbatim panel/entry payloads.

## Decisions

- **(3300)=a — Topic-scoped item queries default to `status: ["open"]`:**
  - When `whiteboard.query` resolves target `"topic"` (single or multi-topic item query with an item selector) and no explicit `status` filter is supplied, default to `status: ["open"]` (matching the existing no-target default).
  - Explicit `status` filters always override the default.
  - Bare `{"topic": ...}` with no item selector remains metadata discovery mode (prints no item list) and is unchanged.
  - `id` and `ids` queries remain unfiltered across all statuses so callers can always inspect settled or archived items by ID.
  - Supersedes the `topic`-unfiltered half of `(624)` in `261110-feat-ws-whiteboard-query-depth-and-fields`.
  - Rejected: leaving `topic` unfiltered and relying only on a byte cap — rejected because settled items still crowd out open asks in long-lived topics.

- **(3302)=a — Standalone `text` queries remain unfiltered across all statuses:**
  - When `whiteboard.query` resolves target `"text"` (keyword search without `topic`), continue returning all statuses (`open`, `answered`, `assumed`, `withdrawn`, `superseded`, etc.) to preserve recall when searching prior settled decisions; output size is bounded by the new pagination and `max_bytes` cap.
  - When both `topic` and `text` are supplied, existing target precedence keeps target `"topic"`, so the `open` default applies unless `status` is explicitly provided.
  - Rejected: switching standalone `text` queries to `open`-only — rejected to avoid hiding past settled decisions during keyword lookup.

- **(3300) follow-up & (3301)=ok — Item pagination (`offset` + `limit`) and slice/settled visibility:**
  - Add optional `offset` (0-based integer, default `0`) and `limit` (integer, default `20`, max `100`) to `whiteboard.query` (both flat parameters and nested `payload`), following sibling tools' optional flat `offset`/`limit` paging shape (the default 20 / max 100 bounds are whiteboard-specific; only `offset` default `0` matches).
  - Apply `offset` and `limit` across matching items in deterministic ascending item-ID order.
  - Include `offset` and `limit` in the item-selector group so mixing them with stream/direct selectors (`entries`, `since`, `last`, `panel`, `entry`) fails validation consistently with existing selector exclusivity.
  - Reuse existing unfiltered per-topic status counts (`items: open A, answered B, ...`) and result-level `Hidden` / `omittedLine` tallies (populated for listed topics at non-topics depth when `defaultStatus` is true; today a query naming items (`ids` or `text`) skips a topic with no status-passing match before tallying it: agents-plugin-tool/internal/wswhiteboard/query.go#L248-L275) so open-only callers always see settled item counts without extra I/O. Update the `omittedLine` wording (removing `topic` from the list of selectors that reveal hidden items; direct callers to explicit `status` or `ids`).
  - Emit a clear pagination indicator whenever items are paginated or truncated (e.g., `showing X-Y of N` and `next: offset=<next>` when more matching items remain).
  - Rejected: opaque cursor pagination — rejected for inconsistency with sibling `offset`+`limit` contracts and lower predictability for agents.

- **(3301)=ok — Output byte cap (`max_bytes`) with verbatim direct-payload exemption:**
  - Add optional `max_bytes` (integer, default `16384` = 16 KiB, max `65536` = 64 KiB, matching `conv.read` precedent) to `whiteboard.query` (flat and nested `payload`).
  - Enforce `max_bytes` in `FormatQuery` on all non-direct outputs (`r.Direct == nil`: item queries, discovery, and stream modes; `conv.board` peek inherits this automatically through `FormatQuery`).
  - Truncate cleanly on item or entry boundaries rather than mid-line or mid-UTF-8-rune, appending an explicit truncation notice with actionable continuation hints (`next: offset=<next>` for item queries, or narrower selectors such as `ids`, `limit`, `last`, or `depth: "topics"`).
  - Anti-stall guarantee: if a single item at the start of the requested slice exceeds `max_bytes` by itself, still make forward progress (emit that item with safe UTF-8 boundary body truncation plus an `ids` re-query hint and advance `next: offset` past it) so callers can never loop on an unchanged `offset`.
  - Direct `panel: "pN" | "eN"` and `entry: "eN"` fetches (`r.Direct != nil`) stay strictly verbatim and uncapped.
  - Rejected: capping direct `panel`/`entry` payloads — rejected because verbatim reads are required for exact `wb:change` edits and panel inspection.

- **(3301)=ok — Compatibility tier: T0:**
  - `offset`, `limit`, and `max_bytes` are optional additive arguments on a read-only tool; legacy calls continue to succeed with no wire refusal and no on-disk board store schema change.
  - Old binaries calling a new daemon on `topic` item queries receive open-only items plus the settled-count/omitted hint and can pass explicit `status` when settled items are needed. No `T3` boundary is required.

- **(3313) — Page slicing versus rendering order:**
  - `offset`/`limit` slice the globally ID-ascending list of matching items across all listed topics (the confirmed (3300) follow-up order); the slice then renders under the existing grouping, topics in first-item order and items in ID order within each topic (cca49a60a). `showing X-Y of N` and `next: offset=<next>` count global positions in that ID-ordered list; `N` is every matching item across the listed topics after status filtering and closed-topic folding.
  - A topic renders on a page when at least one of its matching items falls in the slice. A listed topic with zero matching items (the non-`ids`/non-`text` case that still lists every reached topic with its `items:` counts) renders only on the `offset: 0` page, so its settled counts stay visible without repeating on every page.
  - At `depth: "topics"` no items are listed, so an explicit `offset` or `limit` there fails validation instead of being silently ignored (5b8d58710: invalid combinations fail explicitly rather than dropping selectors).
  - Byte-cap cut inside a page: because grouped rendering need not follow ID order, a `max_bytes` cut shrinks the page to the longest prefix of the global-ID slice whose grouped rendering (plus the reserved footer) fits; `showing X-Y of N` reports that prefix and `next: offset` = `offset` + prefix length. The (3314) anti-stall rule guarantees a prefix of at least one item, so `next: offset` always advances and no item is skipped.
  - `offset`/`limit` apply to every item query, explicit `id`/`ids` lists included (the confirmed (3300) follow-up paginates across all matching items); shipped text that tells callers to query a list of IDs says to follow `next: offset`.
  - A zero-match topic that the byte cap cuts from the `offset: 0` page is named by the truncation notice's `depth: "topics"` hint, since later pages do not repeat it. Under a tight budget, zero-match topic headers are dropped first (pointed to by that hint) before the item prefix shrinks, so a zero-match header never becomes the (3314) anti-stall unit and the at-least-one-item guarantee always holds.
  - Rejected: paginating in rendered topic-then-ID order — the confirmed (3300) follow-up fixes ascending item-ID order, and global ID order keeps an offset stable when topic grouping changes.

- **(3314) — `max_bytes` floor and footer reservation:**
  - `max_bytes` accepts `1024..65536`; values below `1024` fail validation. The budget covers the whole non-direct output, including the pagination line, the `omitted:` line, and the truncation notice: those footer lines are reserved inside the budget, so `max_bytes` stays a hard ceiling.
  - The anti-stall rule applies to the first rendered unit of the page (a topic header with its state/summary/body lines, an item, or a stream entry): when it alone exceeds the budget minus the reserved footer, it is emitted truncated at a UTF-8 rune boundary with a truncation marker, and the output still makes forward progress (`next: offset` past the item for item queries).
  - Rejected: keeping a `1`-byte minimum with footer lines exempt from the budget — that makes `max_bytes` a soft limit whose real ceiling depends on footer length, and a 1-byte budget cannot carry the required notice.

- **(3315) — Recovery hint for an oversized item:**
  - The truncation notice for an item cut by the anti-stall rule names its ID and directs the caller to `ids: [<id>]` with `fields` narrowed to the needed detail field and a larger `max_bytes` (up to `65536`). `id`/`ids` outputs stay capped, as (3301) caps every non-direct output.
  - A single detail field longer than the 64 KiB maximum cannot be returned whole by `whiteboard.query`; its truncation notice states the field's full byte length so the cut is never read as the whole value. Long content belongs in panels, which stay verbatim through direct `panel` fetches.
  - Rejected: exempting `id`/`ids` queries from the cap — (3301) confirmed the cap for all non-direct outputs and exempted only direct `panel`/`entry` fetches.

- **(3316) — Byte-cap interactions with tallies, the seen-tracker, and direct reads:**
  - Under the open default, a `topic`+`text` (or `ids`) query tallies status-hidden matches into `QueryResult.Hidden` before the existing skip of a topic with no status-passing match, so a keyword lookup that matches only settled items still prints the `omitted:` count and hint instead of a bare `no matching items`.
  - The whiteboard seen-tracker records only item IDs whose title line was actually printed: the capped formatter reports the printed item IDs, and `handleWhiteboardQuery` passes those (not every item in `result.Topics`) to `whiteboardSeen.observe`, so an item cut by the byte cap is never reminded as a bare, title-less seen ID.
  - `max_bytes` is a neutral field accepted by item, discovery, and stream modes (it is not an item selector); combined with a direct `panel`/`entry` fetch it fails validation like every other non-`topic` field (5b8d58710), since direct reads are uncapped.
  - Rejected: applying the byte budget only in `FormatQuery` with `observe` still reading `result.Topics` — it marks unprinted open asks as seen.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Applicable manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — all `FormatQuery` strings, tool descriptions, and playbook docs ship downstream and must stay project-neutral.
  - `ai-docs/manuals/skill-authoring.md` & `ai-docs/manuals/wsflow-mirroring.md` — single canonical playbook source at `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`.
  - `ai-docs/manuals/ws-mcp.md` — edit `internal/mcp/toolsot/*.d.ts`, regenerate `tools_generated.go` via `go generate`, and regenerate pinned goldens cleanly.
  - `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility recorded above.
  - `ai-docs/manuals/performance.md` — zero additional disk I/O for settled counts or pagination; compute strictly from already-loaded board query state.
  - `ai-docs/manuals/testing.md` — deterministic tests only; no wall-clock sleeps or timing assertions.
- **Parameter validation:** Reject negative `offset`, non-positive or >100 `limit`, `max_bytes` outside `1024..65536` (3314), and explicit `offset`/`limit` at `depth: "topics"` (3313) with clear validation errors consistent with existing `whiteboard.query` parameter checks.
- **Direct verbatim invariant:** `TestQueryDirectPayloadsAreVerbatim` and all existing `panel`/`entry` verbatim guarantees must remain intact.
- **No unconfirmed scope expansion:** Do not change `whiteboard.update` syntax, board persistence schema, or `conv.board` tool arguments.

## Prior Decisions

- c638c2dab (2026-12-01, commit): "Query formatting uses an immutable render-only lookup, preserving stored text and raw direct entry/panel payload retrieval." — bearing: constrains
- 5b8d58710 (2026-11-13, commit): "Entry locators resolve exact versions after restart; panel pN alone resolves the latest version, and invalid combinations fail explicitly rather than dropping selectors." — bearing: constrains
- cca49a60a (2026-11-10, commit): "Topic order is first-item-added (body-only topics after, in body order); items stay in ID order." — bearing: constrains
- 260915-bug-tickets-query-unbounded-discovery-pagination (2026-09-15, Result): "Added validated discovery-only `offset`/`limit` inputs, with defaults of 0/50 and a limit range of 1 through 200." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/query.go, query_entries.go, query_test.go; agents-plugin-tool/internal/mcp/whiteboard_tools.go, whiteboard_text.go, toolsot/08_board_tracker.d.ts, toolsot/18_conversations.d.ts; agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md |
| scope.surface | public-interface | whiteboard.query arguments, filtering and output; conv.board peek shares FormatQuery |
| scope.new_public_symbol | yes | optional MCP argument names offset, limit, max_bytes |
| scope.new_type_contract | yes | additive query arguments and pagination/truncation response contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/query_test.go, query_entries_test.go, check_test.go; agents-plugin-tool/internal/mcp/whiteboard_tools_test.go |
| complexity.reuse_points | confirmed | parseQuery, makeQueryTopic Counts, QueryResult.Hidden, omittedLine, FormatQuery, dashboard_board_peek.go read, and handleWhiteboardQuery's whiteboardSeen.observe |
| complexity.side_effect_risk | moderate | read-only query changes historical visibility and shared peek output |
| risk.correctness | high | global pagination, topic grouping, UTF-8 byte limits and continuation must agree |
| risk.fit | moderate | selector validation, generated MCP schema and shipped playbook must agree |
| risk.test | high | multiple modes, direct exemptions and tiny/oversized budgets need boundary coverage |
| risk.security_or_contract | high | existing visibility and exact content retrieval change; recovery under the cap is unsettled |

## Phases

### Phase 1: Default topic item queries to open, add item pagination and 16 KiB output cap

1. **Query filtering, pagination, and formatting (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Extend default open-only status selection in `parseQuery` (`query.go`) from `target == ""` to `target == "" || target == "topic"`, leaving `target == "text"` and `target == "ids"` unfiltered and honoring any explicit `status`.
   - Parse and validate optional `offset` (default `0`, `>= 0`), `limit` (default `20`, `1..100`), and `max_bytes` (default `16384`, `1024..65536`) in `query.go` / `query_entries.go`, registering `offset` and `limit` as item selectors (mutually exclusive with stream/direct selectors).
   - Paginate matching items deterministically by ascending item ID across the query result while computing per-topic `Counts` and `QueryResult.Hidden` from the full unfiltered item set (prior to `offset`/`limit` slicing); render the slice under the existing topic grouping and topic visibility rule of (3313). Tally status-hidden `text`/`ids` matches into `Hidden` before the no-status-passing-match topic skip (3316).
   - Emit `showing X-Y of N` (and `next: offset=<next>` when more matching items remain) in item-query formatting, and update `omittedLine` wording so it directs callers to explicit `status` or `ids` rather than `topic`.
   - Enforce `max_bytes` in `FormatQuery` across non-direct modes (`r.Direct == nil`: item queries, discovery, and stream), truncating cleanly on item/entry boundaries with the footer reserved inside the budget (3314), continuation hints, the first-unit anti-stall guarantee, the longest-fitting-ID-prefix rule for `showing`/`next: offset` on a byte cut (3313), the `depth: "topics"` hint when topic headers were cut (3313), and the oversized-item recovery hint of (3315), while leaving `r.Direct != nil` (`panel`/`entry`) strictly verbatim and uncapped.

2. **MCP surface, schema generation, goldens, and playbook (`agents-plugin-tool/internal/mcp/`, `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`):**
   - Make the capped formatter report the printed item IDs and have `handleWhiteboardQuery` (`whiteboard_tools.go`) pass only those to `whiteboardSeen.observe` (3316); register `max_bytes` as a neutral query field rejected alongside `panel`/`entry` (3316).
   - Update the shipped `lineTicketQueueBoard` text (`internal/mcp/whiteboard_text.go`) so a ticket-queue ID query follows `next: offset`, and the `conv.board` `payload` field description in `internal/mcp/toolsot/18_conversations.d.ts` to list `offset`/`limit`/`max_bytes` (description text only; `conv.board` arguments stay unchanged).
   - Add `offset`, `limit`, and `max_bytes` to the flat-field allowlist in `whiteboard_tools.go` and the TypeScript schema in `internal/mcp/toolsot/08_board_tracker.d.ts` (documenting the `open` default for `topic` item queries, `text`/`ids` unfiltered behavior, `offset`/`limit` defaults/bounds, and `max_bytes` default/max + verbatim direct exemption).
   - Run `go generate` for `internal/mcp` to regenerate `tools_generated.go` and regenerate affected goldens (`testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `conv-board.txt` if `18_conversations.d.ts` changes).
   - Update the `## Query` section (agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md#L61-L63) of `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` concisely to document the `topic` open-only default, `offset`/`limit`, settled-count summary, and `max_bytes` cap (verbatim `panel`/`entry`).

3. **Tests & Verification:**
   - Update the 6 existing topic-query tests that previously expected settled items without explicit `status` (`internal/wswhiteboard/query_test.go`: `TestQueryTopic`, `TestQueryText`, `TestQuerySummary`, `TestQueryFullOutputShape`; `internal/wswhiteboard/check_test.go`: `TestQueryListsACheckLikeAnyItem`; `internal/mcp/whiteboard_tools_test.go`: `TestWhiteboardQueryAndTopicBodyThroughTools`) so they verify explicit `status` filtering and/or the new `open` default + settled-count hint.
   - Add targeted unit and MCP tests covering:
     - `topic` item query defaulting to `open` with accurate per-topic `items:` status counts and updated `omitted:` hint; `topic`+`text` matching only settled items printing the `omitted:` count (3316); an MCP test that an item cut by the byte cap is not recorded by the seen-tracker (3316); `max_bytes` with `panel`/`entry` failing validation; bare `{"topic": ...}` staying discovery; `id`/`ids` and standalone `text` staying unfiltered; `topic`+`text` applying `open` default; explicit `status` overriding.
     - `offset` + `limit` pagination across single and multiple topics (interleaved item IDs across topics rendering grouped per (3313), zero-match topics only on `offset: 0`, an `ids` list longer than the default limit paging), a byte cut between topic groups of an interleaved slice reporting the longest fitting ID prefix and an advancing `next: offset` with no skipped item, a tight `offset: 0` budget with a large zero-match topic header ahead of the first item dropping that header (with the `depth: "topics"` hint) while still printing at least one item, `showing X-Y of N` + `next: offset=...`, out-of-range `offset`, parameter bounds validation (including `max_bytes` below `1024` and explicit `offset`/`limit` at `depth: "topics"`), and mixed-selector rejection.
     - `max_bytes` enforcement on item, discovery, stream, and `conv.board` peek outputs (boundary truncation, output never exceeding `max_bytes` including footer lines, continuation hint, first-unit anti-stall forward progress for an oversized item and an oversized topic header, and the (3315) `ids`/`fields`/`max_bytes` hint with full field byte length), plus strict preservation of `TestQueryDirectPayloadsAreVerbatim` for large direct `panel`/`entry` fetches exceeding `max_bytes`.
   - Verification gates (on `w5090` via `ws/exec.locked`): `go generate ./internal/mcp`, `gofmt`, Linux & Windows `go vet`, and `go test -race ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/...` (with goldens and doc return-shape tests passing cleanly).

### Result (c72dac41d) - 2026-12-10

Landed on `impl/develop/jiffy-vibes-rack` (`3ead9f959..c72dac41d`):

- **Query core** (`055a76084`, `99fb5e728`, `b6c73ff23`, `385f79e1c`): `parseQuery` applies the `open` default for targets `""` and `"topic"` (topic+text included); `ids` and standalone `text` stay unfiltered; explicit `status` wins; routing is unchanged (item mode still needs an item selector, so bare `topic`/`text` stay discovery). `offset`/`limit` (0/20, max 100) page the global ID-ascending match list rendered under (3313) grouping, with zero-match topics only on `offset: 0`; `Hidden` is tallied before the no-match topic skip (3316). `QueryResult` gained `Offset/Limit/Total/MaxBytes`; `FormatQuery(QueryResult) string` keeps its signature as `FormatQueryOutput(r).Text`, and the new `FormatQueryOutput` returns `QueryOutput{Text, PrintedIDs}`. The byte cap (`query_page.go`, `query_cap.go`) covers item, discovery, and stream output with the footer inside the budget: zero-match headers are fitted greedily first (built once, fitted linearly), then the longest fitting ID prefix (binary search), then a rune-safe anti-stall cut marked ` [cut]` with the (3315) `ids`/`fields`/`max_bytes` hint naming the stored field byte length. Direct `panel`/`entry` stays verbatim and uncapped, and `max_bytes` combined with them is refused.
- **MCP surface** (`153f2cf4a`, `c72dac41d`): flat `offset`/`limit`/`max_bytes` fields; `handleWhiteboardQuery` renders once and marks only `PrintedIDs` seen (3316); `lineTicketQueueBoard` says to follow `next: offset`; `conv.board` payload description lists the new fields (it inherits the cap through `QueryBoard`); whiteboard playbook `## Query` documents the open default, paging, and cap; goldens, return-shape baseline, `conv-board.txt`, and `rsrc/manifest.json` regenerated.
- **Tests** (`1bc894aae`, `c2b739830`, plus the commits above): contract tests in `query_page_test.go` (defaults, paging and continuation with no skipped item, byte-cut prefix, zero-header dropping, anti-stall progress, stored-length hints for ASCII, multiline UTF-8, and escaped `answer_quote`, validation, mixed selectors), a greedy-renderer equivalence oracle over 3,977 budgets, `BenchmarkFormatQueryOutputZeroMatchHeaders`, and MCP tests for seen-tracking under the cap and page, `conv.board` capping, `max_bytes` with `panel`/`entry` refusal, and the advertised schema; six existing topic-query tests were migrated to explicit `status` or the open default.

Verification (w5090): `go generate ./internal/mcp` clean; gofmt clean on changed files; Linux and Windows `go vet ./internal/wswhiteboard/... ./internal/mcp/... ./cmd/ws-mcp/... ./internal/wsrsrc/...` pass (0 warnings); `go test -race` pass for `./internal/wswhiteboard/...`, `./internal/wsrsrc/...`, `./internal/mcp/toolgen`, and `./cmd/ws-mcp/...`, 0 data races; `./internal/mcp/...` passes except `TestDashboardHistoryWaterfallBrowser`, which fails because its fixed-date fixture now renders `30 events · 1 mo ago` instead of a clock range. That code is not touched by this ticket. `TestListedToolSchemasFitByteCap` pass (whiteboard.query is under the 1450 B per-tool cap); `TestToolCatalogTiersAndBudget` full lead 29929/30000 B. Zero-match header benchmark (before/after, 500 topics): 104.2 ms to 0.97 ms/op, 80.1 MB to 0.60 MB/op.

Decisions: anti-stall footers abbreviate a quoted topic label with a rune-safe ellipsis when it exceeds 120 bytes (the hard `max_bytes` ceiling wins); the (3315) hint reports the stored field byte length, not the rendered length (review fix); `whiteboard.query` field docs in `08_board_tracker.d.ts` are terse because of the 1450 B listed-schema cap, and the whiteboard playbook carries the full `text`/`ids` unfiltered, paging, and cap contract.
