---
title: "화이트보드 로그 '위/아래쪽 더 불러오기' 간헐 무응답·영구 락 9건 수정"
related:
  261206-feat-whiteboard-units-first-tail-projection-and-range-history: origin — introduced the lazy-gap range path (`3b2db36549`, phases `e9349afd7`/`0c324a1f1`/`1c7061b17`); its bounded-hydration and T0 decisions constrain this fix
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 574c65dc3d3557cf
sage-review-design-reviewed: 574c65dc3d3557cf
completed: 2026-12-07
---

# Whiteboard History Gap Load-More Intermittently Unresponsive or Permanently Locked

## Background

On the dashboard whiteboard, a lazy history gap (`⋯ N개 로그 항목` with `▲ 위쪽 더 불러오기` / `▼ 아래쪽 더 불러오기`) intermittently ignores clicks: the label does not change, no rows appear, and in several cases every later click on that gap stays dead until a full page reload. The range path landed with `261206-feat-whiteboard-units-first-tail-projection-and-range-history` (merge `3b2db36549`; client gap insertion `0c324a1f1`, bounded automatic hydration `1c7061b17`, review fixes `391653925`).

An audit found nine independent root causes. Owner decision `(2724)=a` bundles all nine into this one ticket: four deterministic bugs (F1-F4), two frequent live-session races (F5-F6), and three defensive guards (F7-F9). Citations below are evidence for each claim at `16ea15910`, not edit coordinates; paths are relative to `agents-plugin-tool/internal/`.

### F1 - A page of hidden raw entries answers empty and the click looks like a no-op (deterministic)

- `BoardDB.TopicRange` (`wswhiteboard/range_rows.go:27-79`) reads at most `limit` raw entries through `topicEntryRangeLocked` (`wswhiteboard/board_db_seek.go:175-212`, SQL `ORDER BY e.entry_seq ... LIMIT ?` or an in-memory slice), with no `renderableEntry` filter (`wswhiteboard/topic_facts.go:80-82`: not `panelEvent`, not `staleReceipt`, not `internalRevisionMarker`).
- `rangeView` → `streamViewFacts` (`range_rows.go:154`) drops non-renderable entries, so a slice of only hidden entries renders `rows_html: ""` while `first_seq`/`last_seq`/`remaining` still describe the raw slice.
- Client `rangeApply` (`wswhiteboard/assets/stream-range.js:375-414`) inserts zero rows, keeps `data-count` (renderable, `count = data-count - 0`), and moves the cursor (`:402`). The label and range text stay identical, so the click reads as dead. Each click only skips 50 hidden entries, so a long hidden run (for example repeated stale-topic nudge receipts) takes many apparently dead clicks.
- The `TopicRangeRows` doc comment (`range_rows.go:10-13`) states the raw bound is deliberate ("keeps every seek bounded even across arbitrarily long hidden runs"). The fix keeps each request bounded; see `(2733)`.

### F2 - An orphaned pending op permanently blocks `load()` after virtual collapse/hydrate or an unready iframe row (deterministic)

- `progressBatch` (`wswhiteboard/assets/stream.js:139-140`) filters out items whose history is disconnected, and `resume` (`stream.js:111`) skips disconnected histories. Neither sets `op.done` or removes the op from `h._wbHistoryPending`.
- `virtualCollapse` (`wsdashboard/assets/dashboard-board-virtual.js:106-127`) detaches a topic's children (after `unmountFrames`). `virtualHydrate`'s `rec.children` branch (`:255-261`) re-appends the same nodes without `wbHistory.init`, so the `.wb-history` keeps its stale `_wbHistoryPending`.
- `load()` (`stream.js:249-250`) returns early whenever any pending op names the gap, so every later click on that gap no-ops.
- The same lock occurs without virtualization when an op waits on a row whose `readyHeight` (`stream.js:74-86`) stays `null`, for example an open `.doc-frame` that never gets an explicit height. A `ResizeObserver` callback re-progresses it; other `resume(h)` callers can also retry pending work, while a still-null `readyHeight` keeps it waiting (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L307-L323`, `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L468-L476`, `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L117-L128`).

### F3 - `<html data-board-incarnation>` goes stale after an SSE board swap, dropping every range answer (deterministic after `whiteboard.load`)

- The attribute is written by SSR (`wsdashboard/assets/dashboard.tmpl:33`, from `meta.LoadedAt` at `mcp/dashboard_page.go:91`) and by a full session swap (`wsdashboard/assets/dashboard-session-swap.js:49,170-174`, `SWAP_ROOT`). Nothing on the live SSE `"board"` region path (`wsdashboard/assets/dashboard-board.js:190-239`, `morphBoard`) updates it, and the board region markup does not carry the incarnation at all (the only shell marker is `template[data-history-images]`, `mcp/dashboard_page.go:418-422`).
- After a mid-session `whiteboard.load` or archive reload (new `LoadedAt`, `wswhiteboard/board_db_archive.go:113,211`), `rangeApply` (`stream-range.js:378`) and `entryLoad` (`:172-174`) compare `res.incarnation` to the stale attribute and silently drop every answer.
- `dashboard.js:58-59` freezes a separate `boardIncarnation` variable for draft chips by design ("live swaps must not re-label old chips"). That variable is not the attribute and stays unchanged.

### F4 - Lazy gaps with invalid `before <= after` cursors (deterministic)

- (a) Trailing gap with `data-before="0"`. `retargetTimeline` (`wswhiteboard/history_spans.go:52-129`) and the uncapped-slice `liveAnchors` path used by `collectTopicFactsTail` (`wswhiteboard/topic_facts.go:217`, `timeline_facts.go:8-37`) anchor the last renderable entry only when its id is at or above the raw tail cutoff, or when it is a named latest panel. When at least `DisplayTail` (50) hidden raw entries trail it and it is not `LatestAgent`, no span after the final gap is anchored, so that gap gets `Before = 0` (`history_spans.go:117-126`, `timeline_facts.go:67-77`). The template emits `data-before="0"` (`wswhiteboard/assets/page-history.tmpl:1`). `TestHistoryTailSpansRandomDifferential` (`wswhiteboard/history_bounds_test.go:13-48`) pins the two paths to identical spans, so both share the defect. The eager `timeline_view.go:105-120` path builds its `doc` from renderable entries only and always anchors the last one.
- (b) Item-only gap with `after = 0, before = 0`. Eventless settled items each append a `""`-keyed row (`timeline_facts.go:55-61`). A topic whose only rows are those items yields one gap with `After = Before = 0`.
- Both are refused by `rangePage` (`stream-range.js:46`, `before <= after` returns `false`). The click then falls back to `hydrateTopic` (`stream-navigation.js:458-463`), whose `fillRoots` (`stream.js:436-458`) uses `rangeFillGap` whenever the complete render's gaps differ from the lazy ones. `rangeFillGap` refuses the same cursors (`stream-range.js:357-360`), so the gap stays lazy and `load()` never runs.

### F5 - `rangeBusy` swallows explicit clicks (frequent race)

`rangePage` returns `true` with nothing queued when the gap is busy (`stream-range.js:47`). An explicit `▲`/`▼` click during an automatic `rangeAuto`/`rangeRestore` page (`:78-115`) on the same gap, or an opposite-direction click on a `data-gap-dir="both"` gap during an in-flight page, is consumed: the click handler stops at `stream-navigation.js:458` and nothing replays it after the page settles.

### F6 - An in-flight page is dropped on SSE morph/graft or an image-stamp change (frequent race)

`rangeApply` drops the answer when the gap left the DOM or its identity changed (`stream-range.js:377`). Identity covers `historyEpoch`, `data-rid`, the board incarnation, `imageStamp`, and the gap's cursors and count (`:21-25`). A live `morphBoard`/frame graft that replaces the gap node, or an image-stamp bump mid-flight, therefore discards the reader's explicit page silently. `fetchTopics` already retries on an image-stamp change (`stream.js:297-299`); the range path does not.

### F7 - A paused resume can wedge `rangeBusy` / `data-loading="1"` (defensive)

`rangePage` releases busy state (`done`) only after the `resume(h, fn)` action promise settles (`stream-range.js:53-60`). `resume` parks actions while `pagePaused()` (`stream.js:102,110`; `stream-navigation.js:556-568`) and `flushPausedSlices` on `visibilitychange`/`ws-page-visibility` releases them; another `resume` call after `pagePaused()` clears can also schedule parked actions (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L631-L640`, `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L98-L122`). `docHidden`/`syncPageVisibility` (`wsdashboard/assets/dashboard.js:88-120`) already corrects a known stale `document.hidden` (WKWebView). A missed visibility event leaves the gap busy and showing its spinner, and every click hits F5's early return.

### F8 - `rangeRows(...) === null` is a silent permanent refusal (defensive)

`rangeRows` (`stream-range.js:280-312`) refuses a whole answer when a multi-entry row that is not a system fold partially overlaps held entries, or when a cut lands mid-list. `rangeApply` then returns with no log and no fallback (`:382-383`). The gap and its cursors stay the same, so every later click repeats the same refusal.

### F9 - `data-gap-dir="both"` has a dead click strip (defensive)

The gap has 1px top and bottom borders (`wswhiteboard/assets/page-stream.css:83`), and the two-sided layout stacks two full-width buttons (`:109-123`). A click on the gap box that misses both buttons (its border) reaches the delegated handler with no `[data-load]` target. With two visible buttons the handler returns (`stream-navigation.js:449-455`, `visible.length !== 1`), so the click is lost.

## Decisions

- **`(2724)=a` (owner) - one bundled ticket.** All nine findings ship together in this one `ready/` bug ticket, as one phase. They share the lazy-gap click path, and the browser regressions exercise them together.
- **`(2733)` F1: bounded server-side renderable accumulation plus a client safety net.** `TopicRange` keeps reading raw pages of `limit` entries in the request direction. It stops at the first of: `limit` renderable entries collected, the range exhausted, or a named raw-scan budget constant reached (a small multiple of `RangeLimitMax`, chosen and justified in the Result). `first_seq`/`last_seq`/`remaining` describe the whole scanned raw span, so the cursor still crosses hidden runs. If the budget ends a request with zero renderable rows and `remaining > 0`, the client re-asks from the advanced cursor within the same explicit click, up to a small fixed bound, before going idle. The label must change, or the gap must disappear, within that bound for any hidden run up to the bound × budget. Because extra raw pages are read only when the first page held hidden entries, ordinary pages keep their single bounded read (`performance.md`).
  `(2743)` Exhausted bound: one click covers at most (client re-ask bound) × (raw-scan budget) hidden raw rows, sized so this product is at least 1,000 raw rows. When a hidden run is longer, the click ends with the gap still lazy at the advanced cursor, its `data-count` unchanged, and the next click continues from there. The click must not be silently dropped: its `data-loading` state shows until the last re-ask settles. Acceptance scopes the single-click guarantee to runs within that product. Chosen over unbounded per-click re-asking because `(2620)`-style boundedness applies per request and per interaction, and over a dedicated "skip hidden" endpoint because that would be a wire addition for a rare case.
  Rejected: client-only re-asking, which costs one HTTP request and one seek per 50 hidden rows. Rejected: a stored renderable flag or a `json_extract` filter, because the schema is frozen (origin ticket Constraints) and the filter would scan.
- **`(2734)` F3: carry the incarnation in the board shell marker and apply it on every SSE board swap.** The board shell marker in `mcp/dashboard_page.go` (`template[data-history-images]`) also carries the board incarnation (`meta.LoadedAt`, HTML-escaped). The dashboard writes it to `<html data-board-incarnation>` whenever a `"board"` region applies (`dashboard-board.js`), before `wbHistory` restore runs. A marker without the attribute (an older daemon) leaves the root attribute as it is.
  Knock-on: `topic-close.js:12-17,141` reads and observes the same attribute, so after a reload a close now sends the live incarnation. That is the intended behavior: the old value was rejected by the server's incarnation gate. The frozen chip variable (`dashboard.js:58-59`) is unchanged.
  Rejected: accepting the response's incarnation, because that removes the stale-board guard. Rejected: forcing a full session swap or reload on an incarnation change, which is heavy and drops reader state.
- **`(2735)` F4a: always anchor the last renderable entry.** Both `liveAnchors` and `retargetTimeline` anchor the topic's last renderable entry (in `retargetTimeline`, the last shell `shells[len(shells)-1]`) unconditionally, so every gap has a newer anchored span and a nonzero `Before`. The anchored entry must also load as a row. `historyTailLocked` (`history_topics.go:83-127`, raw tail plus point lookups for Head, LatestAgent, panel latest/prior, and open-item ask/comment) and `ProjectState`'s keep set (`projection.go:141-167`) both add the last renderable entry, the last tail shell's ID, as one more indexed point lookup. Otherwise the anchored span renders empty, and `▲ before=<seq>` excludes the entry permanently. This extends the origin ticket's Phase 1 visible-row rule ("current agent line + latest `Entry.Seq` batch ∩ last 50 …") by at most one row: the newest renderable entry. `TestHistoryTailSpansRandomDifferential` stays green, and its cases gain a ≥50-hidden-tail fixture that also asserts that entry's `.timeline-row` renders. `Timeline.Anchors`/`Spans` are persisted in the disposable `display_summary` payload (`board_db_display.go:26-33`), so `summaryFormat` bumps and the existing stamp check triggers one rebuild (precedent: format 4 in `3b2db36549`).
  Rejected: giving `before=0` a new "unbounded" meaning in the range route, because `TopicRange` deliberately answers `before && cursor == 0` with an empty page (`range_rows.go:39`).
- **`(2736)` F4b: the client fills the whole-history item gap.** `rangeFillGap` accepts `after === 0 && before === 0` as "unbounded on both sides", and `rangeRows` already admits non-entry rows only when `after === 0` (`stream-range.js:294`). `rangePage` keeps refusing those cursors, so the click falls back to the explicit-click `hydrateTopic` path.
  Rejected: a server-side sentinel cursor, which needs a wire change for a client-only defect.
- **`(2737)` F5: one queued explicit intent per gap.** When an explicit click finds the gap busy, it records its direction on the gap in a single slot (last click wins) and returns `true`. When the in-flight page settles, by apply or drop, a recorded intent runs once against the gap's updated cursors if the gap is still connected and lazy. If the gap is gone or complete, the intent is discarded (F6 covers a replaced gap). Automatic pages never record intents.
  Rejected: per-direction busy guards. Two concurrent pages on one gap would race on `rangeApply`'s cursor and count writes (`stream-range.js:396-408`).
- **`(2738)` F6: retry on image-stamp change and hand off across a gap replacement.** When the answer arrives and only `imageStamp` differs from the request's identity, the same query is re-issued once with the current stamp, mirroring `fetchTopics` (`stream.js:297-299`). When the gap was detached, an explicit page is replayed against the live gap; automatic pages are dropped, and the next reveal re-arms them. A replay re-issues the query from the replacement gap's current cursors and identity; it never re-applies the old answer. It applies only within the same `historyEpoch` and board incarnation as the request: a replacement on a new board after `whiteboard.load` is never a handoff target. The replay targets the live gap in the same `.wb-history[data-history]` whose `data-after`/`data-before` equal the detached gap's. A replacement with different cursors gets the replay only when its range contains the detached range. Otherwise the replay is dropped, and the replacement's own click works.
- **`(2739)` F7: busy state is always released.** A paused apply never leaves the gap wedged once the reader is interacting. Every resume action an explicit click starts bypasses `pagePaused()` from the start, since a trusted pointer event proves visibility. That covers the click's own range page, its F5 queued-intent replay, its F6 handoff, and its F4b/F8 `hydrateTopic` fallback. A click on a busy gap whose apply is already parked runs the parked resume immediately. `rangeBusy` and `data-loading` are released on every settle path, including epoch change and reset. The `resume`/`flushPausedSlices` scheduling contract for automatic work stays as it is.
- **`(2740)` F8: a refusal warns and gets one fallback.** Every `rangeRows` refusal in `rangeApply` and `rangeFillGap` logs one `console.warn`, naming the topic, cursors, and the reason (non-fold multi-entry overlap or a misplaced cut). For an explicit click, `rangeApply`'s refusal marks the gap so that the click, and any later click on it, goes straight to the existing `hydrateTopic` fallback (`stream-navigation.js:459-463`). There the complete answer can fill the gap through `fillRoots`'s index match without `rangeRows`. Automatic pages only warn, because `(2620)=a` forbids whole-topic reads on automatic flows. If the complete answer is refused too, the warning is the residual signal. Uncertainty: a gap whose complete render is also refused stays lazy; this ticket logs that case and does not add a further fallback.
- **`(2741)` F9: map a missed click by pointer position.** A click inside a two-sided `.history-gap` that hits no `[data-load]` picks the visible button whose vertical band contains the pointer's `clientY`, or the nearest band. `page-stream.css` is unchanged.
  Rejected: CSS negative margins or pseudo-elements to cover the border, which are fragile against the tonal border tokens in `dashboard-style.md`.
- **`(2742)` F2: pending ops never outlive their history's attachment.** `progressBatch`/`resume` stop silently skipping detached items. An op whose history is disconnected is finished: `done`, removed from `_wbHistoryPending`, pin dropped. `virtualCollapse` releases the pending ops of the histories it detaches by calling a new `window.wbHistory.release(root)` hook, next to the existing `init`/`restore`/`capture`/`sweep`, before storing the children; `virtualCollapse` guards the call for hosts that lack it. The hook is called per detached child, never on the whole section: children holding ask items stay connected (`dashboard-board-virtual.js:113-118`, `virtualHasAskItem`), and their in-flight loads continue. `load()` treats an existing op for the gap that is not `busy` as stale: it re-progresses it on an explicit click rather than returning. If that op still waits on an unready row (`readyHeight === null`), the explicit click admits the row with its current measured height instead of waiting again.
  Rejected: re-running `wbHistory.init` on `virtualHydrate`'s `rec.children` path, which would rebind listeners and observers on retained nodes and still leave the `readyHeight` lock.
- **Compatibility Tier: T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`:
  - The range envelope (`wsdashboard/topic_range_route.go:25-34`) keeps every field and meaning. `limit` still caps rendered work, and `first_seq`/`last_seq`/`remaining` still describe raw stored rows, now over the scanned span. Old clients that ask for range pages still work.
  - The new marker attribute is an additive DOM attribute on the daemon-served board shell. Old client assets ignore it, and new assets talking to an old daemon keep today's behavior.
  - The `summaryFormat` bump touches only the disposable `display_summary` table. Each binary rebuilds on a stamp mismatch (`board_db_display.go:194,236`) and nothing authoritative changes. The SQLite schema version and `ExportArchive` bytes are unchanged.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Bounded hydration `(2620)=a` (origin ticket) stays intact: no automatic flow may issue a whole-topic read. The F4/F8 `hydrateTopic` fallbacks run only from an explicit click.
- Range pages stay bounded per request. No new SQLite column, index, or schema bump.
- Classic-script assets stay classic `.js`; this is not a TypeScript conversion (`frontend-typescript.md`).
- File-size guard (`git.merge_size_soft_bytes` 40960). Current sizes at `16ea15910`:

  | File | Bytes | Headroom |
  |---|---|---|
  | `wswhiteboard/assets/stream.js` | 38,366 | 2,594 |
  | `wswhiteboard/assets/stream-navigation.js` | 38,075 | 2,885 |
  | `wswhiteboard/assets/stream-range.js` | 24,912 | 16,048 |
  | `wswhiteboard/assets/page-stream.css` | 36,936 | 4,024 (no change planned) |
  | `wsdashboard/assets/dashboard-board.js` | 36,194 | 4,766 |
  | `wsdashboard/assets/dashboard-board-virtual.js` | 25,688 | 15,272 |
  | `wsdashboard/assets/dashboard.js` | 47,619 | already over the guard: do not edit |
  | Go: `range_rows.go` 7,399; `board_db_seek.go` 8,101; `history_spans.go` 3,592; `timeline_facts.go` 3,356 | | ample |

  Put new client logic in `stream-range.js` where it fits; the stream fragments share one scope (`wswhiteboard/render_assets.go:45`). If a file would cross 40,960 bytes, split a new classic fragment registered in `render_assets.go` and `asset_source_test.go:78` rather than adding a `ws-size-guard` override.
- Shared edit surface: the ready ticket `261206-feat-wb-panel-fullscreen-zero-flash-retention-and-double-buffer` also adds code to `stream-navigation.js` and `dashboard-board.js`. Its behavior does not conflict with this ticket: its held row is deduped by `rangeRows`' `present` set, and its `loadTarget` settles through resume actions, not `_wbHistoryPending`. Whichever ticket lands second re-measures the file sizes and applies the fragment-split rule above.
- Keep LF line endings. Keep `GOOS=windows go vet ./...` passing. No UI string changes are planned; if any are added, all `wsi18n` locale tables get them.

## Prior Decisions

- 261206-feat-whiteboard-units-first-tail-projection-and-range-history (2026-12-07, Result): "remaining counts raw stored rows, so labels keep data-count." — bearing: constrains
- 37699a7c2 (2026-12-07, commit): "Visibility fill: one before=&limit=50 page per history binding once the bottom window reaches an uncovered lazy gap" — bearing: constrains
- 391653925 (2026-12-07, commit): "rangeApply drops a page that rangeRows refuses instead of advancing the cursor past entries it never placed." — bearing: constrains
- 1a3daa63e (2026-12-07, commit): "Summary format 3 is disposable Type 4 data with T0 rebuild-on-stamp compatibility; no authoritative SQLite schema change." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/range_rows.go, history_spans.go, timeline_facts.go, board_db_display.go; mcp/dashboard_page.go; wswhiteboard/assets/stream*.js; wsdashboard/assets/dashboard-board*.js |
| scope.surface | cross-module | wbHistory hook between whiteboard stream assembly and dashboard virtualCollapse; range envelope shared by wswhiteboard, mcp and wsdashboard |
| scope.new_public_symbol | yes | Decision 2742 adds the browser-global `window.wbHistory.release(root)` hook; no new exported Go symbol |
| scope.new_type_contract | yes | Decision 2742 adds a pending-op cleanup hook consumed across the dashboard/whiteboard boundary; Decision 2734 adds a board shell incarnation attribute |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/history_bounds_test.go; agents-plugin-tool/internal/wsdashboard/frontend-history-bounded.test.js and topic_range_browser_test.go; optional sibling Node file |
| complexity.reuse_points | confirmed | Read TopicRange, rangePage, rangeRows, fillRoots, resume, virtualCollapse and summary stamp validation in their cited source files |
| complexity.side_effect_risk | high | Shared pending-op scheduling and scroll state cross asynchronous SSE swaps, virtualization and explicit/automatic reads |
| risk.correctness | high | Cursor accumulation, retry ownership and cleanup must preserve entries exactly once across detach and reload |
| risk.fit | moderate | Builds on landed range machinery and bounded-hydration decisions while adding cross-module cleanup and replay behavior |
| risk.test | high | Nine failure modes include visibility scheduling, live SSE swaps, iframe geometry and concurrent requests requiring real browser checks |
| risk.security_or_contract | moderate | T0 claim spans additive HTML marker, range envelope semantics and disposable summary rebuild; stale incarnation guards must survive retries |

## Phases

### Phase 1: Fix all nine gap load-more failure modes

Implement `(2733)`-`(2743)` as one bounded change across:
- the range read: `wswhiteboard/range_rows.go`, `board_db_seek.go` (the `b.full` in-memory branch included);
- anchoring: `history_spans.go`, `timeline_facts.go`, `history_topics.go` and `projection.go` (load the anchored entry), `board_db_display.go` (`summaryFormat`);
- the board shell marker: `mcp/dashboard_page.go`;
- the client: `stream-range.js`, `stream.js`, `stream-navigation.js`, `dashboard-board.js`, `dashboard-board-virtual.js`.

The order is free; each finding below must hold when the phase lands.

Acceptance, one observable outcome per finding:
- F1: on a topic whose next 50+ raw entries in either direction are hidden, and the run fits within the `(2743)` per-click product, a single `▲`/`▼` click inserts the next renderable rows, or removes the gap when none remain. A longer run advances the cursor by that product per click, as `(2743)` defines. The raw-scan budget caps one request's raw reads.
- F2: after `virtualCollapse` → `virtualHydrate` of a topic with an in-flight or waiting op, and with an unready frame row, the next click on that gap loads rows.
- F3: after a mid-session `whiteboard.load`, the SSE board swap updates `<html data-board-incarnation>`, and range and `entry=` answers apply.
- F4: a trailing gap and an item-only gap both have valid cursors or fill on click; no gap renders `data-before="0"` with `data-after > 0`.
- F5: an explicit click during an automatic page, or an opposite-direction click during an in-flight page, runs after settle against the updated cursors.
- F6: an explicit page that straddles an image-stamp change or a morph replacing an equivalent gap still applies (retry or handoff).
- F7: no settle path leaves `rangeBusy`/`data-loading` set. With `pagePaused()` stuck true, a single explicit click on an idle gap applies, and so does its F5 queued replay. A click on a parked busy gap applies immediately.
- F8: a `rangeRows` refusal logs a warning, and the next explicit click on that gap uses the full-topic fallback.
- F9: a click anywhere inside a two-sided gap's box, borders included, triggers the direction of the band under the pointer.

Verification (per `testing.md`: event-driven waits, no new timer debt):
- Go `wswhiteboard`:
  - `TopicRange` table tests in both SQLite and `full` modes: all-hidden first page; hidden run longer than the budget; mixed page reaching `limit` renderable; exact `first_seq`/`last_seq`/`remaining` over the scanned span; an observer row-count assertion that an all-renderable page performs one bounded read.
  - The `RenderRangeRows` output is non-empty when renderable rows exist past a hidden run.
  - `TestHistoryTailSpansRandomDifferential` extended with a ≥50-hidden tail.
  - A span test asserting every gap's `Before > After` except the item-only `0/0` gap.
  - A summary-format rebuild test (the `TestHistorySummaryOldFormatsRebuildOnceAndKeepArchive` pattern).
- Go `mcp`: the board shell marker carries the HTML-escaped incarnation.
- Node (`wsdashboard/frontend-history-bounded.test.js` harness, or a sibling file if that one nears the size guard): F1 empty-page re-ask bound; F2 disconnected-op cleanup and stale-op re-progress; F4b `0/0` fill; F5 queued intent replay and discard; F6 image-stamp retry and same-cursor handoff; F7 release on every settle path, plus a first click and its queued replay applying while `pagePaused()` is stuck true; F8 warn plus fallback marking; F9 Y-band mapping.
- Chromium (`wsdashboard/topic_range_browser_test.go` / `testdata/topic-range.browser.cjs`, extended): F1 hidden-run click, F2 collapse/hydrate then click, F3 SSE `whiteboard.load` then click, F5 click during an automatic page, F9 border click.
- `node --check` on every edited asset. `go build`/`go vet` (including `GOOS=windows`), `TestTestwaitRatchet`, and targeted `-race` runs of `wswhiteboard`, `wsdashboard` (`TestTopicRangeGapBrowser`), and `mcp` (`TestDashboardHistoryWaterfallBrowser`, so that the bounded-hydration request counts stay unchanged).
- Every edited file stays at or below 40,960 bytes, as recorded in the Result.

### Result (69836b4f3) - 2026-12-07

What landed (`62dbfd960..69836b4f3`):
- `0321a4922` F1 server: `TopicRange` keeps its first read at `limit` raw rows; only when that page holds hidden entries does it read further raw chunks (up to `RangeLimitMax` each) until `limit` renderable entries, range exhaustion, or `rangeScanBudget = 4 * RangeLimitMax` (800 raw rows per request). The span is trimmed right after the limit-th renderable entry; `first_seq`/`last_seq`/`remaining`/`atStart` describe the whole scanned raw span, which is kept so the rendered HTML matches eager history. A shared seek `Observe("entry-range-read")` hook shows an all-renderable page does exactly one raw read in both SQLite and `full` modes.
- `3c9e58aff` F4a + F3 server: `liveAnchors` and `retargetTimeline` always anchor the last renderable entry; `historyTailLocked` and `ProjectState` load it (one extra indexed point lookup); `summaryFormat` 4 -> 5 (disposable rebuild). The board shell marker `template[data-history-images]` carries the HTML-escaped `data-board-incarnation` (`LoadedAt`), omitted when unknown. The `TopicRangeQuery` doc now says `limit` caps rendered entries. Two existing board tests moved to `mcp/dashboard_page_board_test.go` so `dashboard_page_test.go` (48,968 B) drops under the guard.
- `387248d09`, `b8e8cbefe`, `69836b4f3` client F1/F4b/F5/F6/F7/F8 (`stream-range.js`):
  - F1: an explicit click makes at most `RANGE_ASKS = 2` requests, i.e. 2 x 800 = 1,600 hidden raw rows per click, which meets the (2743) floor of at least 1,000.
  - F4b: `rangeFillGap` accepts the 0/0 item-only gap.
  - F5: one last-click-wins intent per gap, replayed on settle.
  - F6: an image-stamp-only change re-issues the query once. An explicit page whose gap was detached re-queries an exact or containing live gap on the same board. Since `69836b4f3`, a click queued on an automatic flight also hands off, as a `RANGE_PAGE` page in the click's direction.
  - F7: `resume(h, action, force)` / `forceResume()`. Forced work keeps its rAF frame when the page is visible and uses a microtask only while `pagePaused()`. Busy state and `data-loading` are released on every settle path, including `rangeReset`.
  - F8: one `console.warn` per refusal. An explicit refusal marks the gap and routes it to the shared `gapFallback` (`hydrateTopic`). Automatic refusals only warn.
- `347bd584a` F2/F3 client/F9:
  - F2: `progressBatch`/`resume` finish ops of detached histories (done, removed, pin ended). New hook `window.wbHistory.releasePending(root)` tolerates non-element roots. `virtualCollapse` calls it only for children it removes, and guards hosts that lack it. A second explicit click re-progresses an idle stale op and admits an unready row at its measured height (or 0). A first click still waits on unknown height.
  - F3: `dashboard-board.js` copies the marker incarnation to `<html data-board-incarnation>` after the morph and before sweep/init/restore. A marker without the attribute leaves the root unchanged. `dashboard.js` is untouched.
  - F9: a click on a two-sided gap that misses both buttons picks the button band containing, or nearest to, the pointer's `clientY`.
- `47f76d45f` Chromium: new `TestTopicRangeGapBrowser` regression subtests F1/F2/F3/F5/F9 (`testdata/topic-range-regressions.browser.cjs`). F2 uses real `WsBoardVirtual` collapse/hydrate. F3 publishes a real SSE replacement board with a new marker, then checks range and `entry=` answers. The test's existing fixed 1,500 ms sleep became a readiness predicate.

Decisions:
- The F2 hook is named `releasePending(root)`, not `release(root)`: `wbHistory.release` already exists as `releaseRow` (used by `cards-sheet.js`) since the fullscreen-retention ticket. This is a cosmetic adaptation; `releaseRow` is unchanged.
- Raw-scan budget 800 = 4 x `RangeLimitMax`. Continuation chunks are 200 rows, so a request does at most 1 + 4 seeks over at most 800 decoded rows. Paired with 2 client asks this gives a 1,600-row per-click product.
- F7 scheduling: forced actions run as a microtask only while paused. A first all-microtask version broke two LoAF owner-promise geometry contracts and was replaced in `b8e8cbefe`.
- T0 confirmed: the range envelope is unchanged, the marker attribute is additive, and `summaryFormat` is disposable display data (schema and archive unchanged).

Sizes (bytes, all < 40,960): `stream.js` 39,403; `stream-navigation.js` 38,071; `stream-range.js` 31,638; `stream-panels.js` 14,283; `dashboard-board.js` 36,537; `dashboard-board-virtual.js` 25,830; `range_rows.go` 8,767; `board_db_seek.go` 8,239; `history_spans.go` 3,618; `timeline_facts.go` 3,490; `history_topics.go` 5,531; `projection.go` 9,159; `board_db_display.go` 15,312; `mcp/dashboard_page.go` 33,398; `mcp/dashboard_page_test.go` 38,977; `frontend-loaf-phase1.test.js` 37,226; `frontend-history-gap-click.test.js` 24,120.

Verification (w5090 unless noted; full outputs read):
- On `47f76d45f`: `go vet ./...` and `GOOS=windows go vet ./...` passed. `go test ./internal/wswhiteboard/ -skip TestPanelHeaderRowsBrowser` passed (388.7 s). `-race -run 'Range|History|Summary' ./internal/wswhiteboard/` passed. `-race -run 'TestDashboardHistoryWaterfallBrowser|DashboardPage|DashboardReadPage' ./internal/mcp/` passed (bounded-hydration request counts unchanged). `TestTestwaitRatchet` passed.
- `-race -run TestTopicRangeGapBrowser` passed, all 9 cases ran. Revert-bite: F1, F3 and F9 each fail with only their fix removed.
- Local Node: history, LoAF, and virtualize suites 101/101. The `69836b4f3` regression fails against the prior asset and passes with the fix.
- Full `go test ./internal/wsdashboard/` hits its 25 min timeout with many browser failures. A controlled baseline run (`62dbfd960` tree, same slot, `-run '^(TestBoard|TestPinnedCards|TestCenterNavigation|TestChatBlockActions|TestChatViewProduction|TestArticleMath|TestHUDOrgChart|TestBgExecMonitor)'`) fails every one of those same tests, so they are pre-existing w5090 environment failures. The companion, audit and compact browser failures are in code this ticket does not touch.

Residual: `TestPanelHeaderRowsBrowser` (300 s), `TestBoardToolbarCollapseBrowser` (120 s internal) and the Board/SnapDeck browser set fail identically at baseline on w5090. The `frontend-perf-switch-scroll` Node harness has two pre-existing `ReferenceError`s. Tool surprise: `sys_lock remote` truncates commands longer than ~8 KB.

#### Edition (3a11906e5) - 2026-12-07

- The HEAD gate on `69836b4f3` ran on w5090:
  - `-race -run 'TopicRangeGapBrowser|TopicHydration|Frontend|AssetSource' ./internal/wsdashboard/` passed (97.9 s).
  - `-run 'AssetSource|Stream|History|Range' -skip TestPanelHeaderRowsBrowser ./internal/wswhiteboard/` passed (102.9 s).
  - The baseline browser set failed the same tests as at baseline, plus `TestBoardHistoryHooksSurroundSSESwap`. That one was a harness gap: its fake board box had no `querySelector`, which the F3 marker copy calls. `3a11906e5` stubs it in `whiteboard_bridge_test.go`; production code is unchanged.
- After that fix, `go test -skip Browser ./internal/wsdashboard/` passes except `TestCompanionMotionPoseFeedbackContracts`. That test is in companion code this branch does not touch.
