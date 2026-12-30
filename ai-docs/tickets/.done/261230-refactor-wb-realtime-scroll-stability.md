---
title: 화이트보드 실시간 업데이트 스크롤 안정화 및 보드 업데이트 뱃지 제거
related:
  261229-bug-wb-update-badge-nav-resilience: landed the badge recovery and "read"-hold behavior that (10551) retires
  261216-feat-whiteboard-realtime-inplace-update-and-motion: landed the keyed patcher, draft conflict notice and scroll transaction this ticket builds on
  261227-bug-document-scroll-board-stubs-never-refill: open overlap on board stub hydration and scroll listeners
  261227-bug-board-snap-deck-reconcile-and-evicted-search-regressions: open overlap on dashboard-board-gesture-frame.js and board virtual reconcile
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 96bfcea48d3f9c52
sage-review-completeness-reviewed: 96bfcea48d3f9c52
promoted: 2026-12-30
completed: 2026-12-30
---

# Whiteboard Real-Time Update Scroll Stability & Update Badge Retirement

## Background

Recent incremental real-time whiteboard patches introduced severe scroll-stability regressions: viewed topics jump or reorder mid-read when SSE updates arrive, previously loaded older entries re-fold behind "더보기", scroll anchoring drifts or breaks when an open ask disappears, and the "보드 업데이트" pending-update badge still stalls live reading.

Deep codebase and storage audits (`origin/develop` / `4d7437a75d16`) found four structural root causes plus a storage-immutability boundary:
1. **Dual-pipeline split:** The JSON patch path (`frontend/src/board-json/patch.ts`, `patch-morph.ts`) keys and protects leaves, shells, inserts, reorders, and panel transfers, but loaded or pending history pages, or a prior entry key missing from the new projection, make `dashboard-board-json-apply.js` leave it (search `slowReasons.history`). Virtual, panel-version, shell, and order failures leave it too. The fallback is board-wide: `swap("board", ...)` runs `boardStageInput` and then `morphBoard` (`dashboard-board-swap.js`, `dashboard-board.js`). Whole-topic `replaceChild` runs only while Overview is active (`boardJsonOverviewHolding`). `boardStageSnap` (`dashboard-board-staging.js`) then applies `"read"` visibility holds and raises the "보드 업데이트" badge.
2. **Missing viewport-rect topic order freeze:** `fixedNode` (`cards.js`) protects only individual cards and the toolbar. Server projections sort topics by `UpdatedMs desc`, then item/topic activity, then bump rank, with closed topics that have nothing waiting last inside a `ClosedCap` window (`internal/wswhiteboard/view_build.go`). `cards-toolbar-swap.js` applies the order it is given with no viewport test, so it can move topics that overlap the viewport.
3. **Scroll-anchor ownership & weak fallbacks:** On the dashboard board, `WsBoardScroll` (`dashboard-board-gesture.js`, `dashboard-board-gesture-frame.js`) captures the midpoint of the reading band through `boardReadingCapture` (`dashboard-board-anchor.js`). The band already excludes the toolbar/rail inset and the reply reserve. `stream-view-owner.js` delegates to it there and runs its own transaction anchor only on other scrollers and on standalone pages, which only tests assemble. When an anchored ask disappears, resolution tries one named ancestor and then the topic card. It returns `null` when the topic itself is gone or off-window, and no correction is applied.
4. **Server live-window churn vs monotonic client viewing:** A topic's live rows are the current agent line plus the latest `Entry.Seq` batch, capped to the last `DisplayTail = 50` entries, plus the newest renderable entry (`internal/wswhiteboard/projection.go`). Everything else is a gap, so a new batch can fold the previous batch's rows well before 50 entries accumulate. The wire (`internal/wswhiteboard/board_json.go`, `board_projection.go`, streamed by `internal/wsdashboard/board_json.go`) sends whole-topic `topic_upserts`, `topic_removes`, and `content_evict`. `content_evict` lists unreferenced fragment hashes, not entries.
5. **Immutable vs mutable surface boundary:** Ordinary historical entries (`eN` replies/logs) are strictly **append-only and immutable** in SQLite (`internal/wswhiteboard/board_db_write.go` rejects rewrites/removals; only full archive replacement with a new `LoadedAt` incarnation resets them). Stored content that changes under a stable ID is:
   - Current named panel revisions (`pN` moving to a newer `eN`, including live state boards and legacy `wb:body`/`wb:edit` content panels);
   - Open ask cards (`<wb:item>` disappearing on answer/close OR mutating title, options, rationale, recommendation, or class under the same item ID via `store_commands.go` `applyPatch`, and hold state via `SetHold` in `board_db_holds.go`; `applyPatch` can also edit text fields of closed items);
   - Topic shell header metadata (title, state, ETA, rubber-stamp).
   Rendered `eN` nodes also embed derived data that changes while the stored entry does not: current item state (`historyitem`, `timelineask`, and `answer` templates), the `current` class and tag, panel version/newer-link/diff marks, reply pairing (`.wb-pair-reply`), `wref` targets, and relative time text (`ago.js`). Mockup retention can also turn a stored entry into "Mockup snapshot unavailable".
   Unchanged historical reply DOM is destroyed by the board-wide or Overview per-topic fallback (`morphBoard`, `replaceChild`), history rehydration, and `insertBefore` reorder fallbacks. Furthermore, the popup note composer (`.bpc-input`, `board-popup-composer-ui.js`) already lives on `document.body` outside patched topic subtrees (with its trigger/pill anchored inside), whereas the expanded topic reply editor (`.wb-treply-input`, `topic-reply-bar.js` / `topic-reply-bar-expand.js`) currently lives inside the patched topic subtree.

## Decisions

- **Owner Core Invariants (2026-12-30):**
  1. Every viewed item MUST receive live real-time updates without exception.
  2. Strict scroll stability: viewed entries NEVER re-fold into "더보기"; scroll anchoring ALWAYS uses the vertical centerline; when an open ask disappears, anchor directly to the viewed topic.
  3. Topics overlapping the visible scroll viewport rect NEVER reorder while visible (their contents may update in place).
  4. Ultimate goal: NEVER display the "보드 업데이트" pending-update badge in any normal reading/editing state (target exposure = `0`).

- **(10549) [confirmed 2026-12-30] Viewport-frozen topic reorder timing (`a`):** Never reorder topics overlapping the visible scroll viewport while the user is viewing them; automatically and silently reconcile frozen topics back to canonical latest-first order with anchor compensation ONLY once a topic has scrolled completely outside the visible viewport, or when the user returns to top / jumps via topic list (zero visible shift).
  - Rejected: Keeping frozen order indefinitely until manual refresh or exposing a manual reorder button.

- **(10550) [confirmed 2026-12-30] Centerline viewport definition & bottom clamp (`a`):** Compute the vertical centerline strictly over the visible scroll viewport excluding fixed top/bottom bars, and clamp naturally to the document bottom when content shrinks near the bottom (no artificial bottom spacer/padding).
  - Rejected: Using an offset reading-band above true centerline or inserting artificial bottom padding.

- **(10551) [confirmed 2026-12-30] Zero '보드 업데이트' badge + typing/IME isolation + targeted selection flush (`a`):** Completely retire the "보드 업데이트" pending-update badge (keeping real network/SSE disconnect alerts strictly on a separate connection-error indicator); isolate active typing/IME editors in dedicated DOM islands so live updates never blur or disrupt IME composition; when text is actively drag-selected inside a mutating surface, defer only that specific surface's swap and flush immediately on selection release without any badge.
  - Rejected: Retaining a "보드 업데이트" badge for deferred updates or staging whole-board holds during normal reading.

- **(10585) [confirmed 2026-12-30] [technical] Single canonical projection store, immutable `eN` vs bounded mutable `pN`/`item` DOM contract, and editor DOM islands:** Replace the dual JSON-patch + legacy whole-topic `replaceChild` fallback pipeline with one canonical client projection store keyed by durable logical IDs (`topic`, `eN`, `pN`, `itemID`). Guarantee that rendered historical `eN` entry DOM nodes are immutable (never torn down or recreated by live SSE patches); restrict in-place DOM mutations strictly to the three actually mutable surfaces: (1) current `pN` panel version swaps (including iframe `frameReveal` handoff), (2) `<wb:item>` removal or in-place title/options/rationale/held edits, and (3) topic shell header/state/ETA updates. Isolate `.wb-treply-input` as a persistent keyed DOM island inside the topic shell untouched by entry/panel/ask patches, and preserve `.bpc-input` on `document.body` with stable logical-key re-anchoring across updates.
  - Rejected: Retaining `dashboard-board-json-apply.js` whole-topic fallback swaps (`replaceChild`) or treating historical entries as mutable paragraphs.
  - Reason: Eliminates non-semantic DOM destruction of unchanged replies (which broke selection/IME and caused scroll jumps) and aligns the frontend strictly with the append-only SQLite `eN` contract.

- **(10586) [confirmed 2026-12-30] [technical] Monotonic viewed membership, viewport-rect topic order freeze, and unified vertical-centerline anchor owner:** Separate canonical topic order (`UpdatedMs desc` from server) from presented DOM order in the client store: any topic whose bounding rect intersects the visible scroll viewport remains pinned at its presented index while offscreen topics reorder silently with anchor compensation (reconciling previously pinned topics silently as soon as they leave the viewport completely or on return-to-top / list-click navigation per `(10549)=a`). Maintain monotonic client-side membership for already-viewed/loaded entries so server `tail=50` live-window slides never evict or re-fold viewed entries into "더보기" (reserving full reset strictly for archive incarnation changes where `LoadedAt` advances). Consolidate all scroll anchoring into a single anchor owner targeting the exact visible scroll-area vertical centerline (excluding fixed top/bottom bars) with natural bottom clamp (`(10550)=a`) and direct fallback to the viewed topic element whenever an anchored open ask disappears.
  - Rejected: Keeping split `dashboard-board-anchor.js` / `stream-view-owner.js` heuristics or card-only `fixedNode` protection.
  - Reason: Guarantees deterministic zero-jump anchoring across live appends, panel revisions, ask disappearances, history loads, and silent offscreen reorders.

- **(10587) [confirmed 2026-12-30] [technical] Complete '보드 업데이트' badge retirement, targeted selection-safe flush, T0 compatibility & verification boundary:** Remove the "보드 업데이트" pending-update badge UI, state triggers, and `boardStageSnap` visibility-hold staging paths completely; keep genuine network/SSE disconnect diagnostics isolated in the connection-error indicator. Scope active-selection deferral strictly to the bounded mutable surfaces (`pN` body/iframe replacement and `<wb:item>` in-place text/options updates), flushing automatically upon `selectionchange`/pointer release with zero badge. Keep backend JSON/SSE changes strictly T0 transparent (additive or client-only, no breaking wire/schema bump). Verify via fast quantitative FE gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py`, `go test ./internal/frontendcontract`, targeted Go unit tests, `TestWindowsTestStaticGuards`) plus targeted browser regression tests (`go test -tags browser -run ...`) proving all four Owner invariants (always-live updates on viewed items, strict centerline + direct viewed-topic anchor on ask disappearance + zero re-folding, viewport-rect order freeze + silent offscreen reorder, zero badge + uninterrupted `.wb-treply-input`/`.bpc-input` IME typing + selection preservation across immutable replies and mutable panels/asks).
  - Rejected: Keeping the badge behind a latent fallback path or running unfiltered browser test packages.
  - Reason: Ensures legacy badge-producing staging paths cannot silently re-trigger and adheres to the fast-verification-first frontend policy.

- **(10588) [confirmed 2026-12-30] [announced] Ticket placement and local Office ready/ promotion workflow:** Track as standalone T0 refactor ticket `ai-docs/tickets/todo/261230-refactor-wb-realtime-scroll-stability.md` (no visual mockup needed: behavioral scroll/DOM stability refactor preserving existing visual styling while removing the update badge), promoted locally to `ready/` on Office PC before Home Mac handoff per standing workflow split.
  - Rejected: Treating this as a visual mockup, leaving the ticket in `todo/`, or deferring the local `ready/` promotion until the Home Mac handoff.

- **(10601) [confirmed 2026-12-30] Unsent ask-card answers (`a`):** Keep `(5252)` of `261216-feat-whiteboard-realtime-inplace-update-and-motion` as the sole exception to invariant 1, strictly for an ask card that holds an unsent user answer. When the agent closes or edits that ask, the card stays, shows the copyable on-card conflict notice, and waits for an explicit copy or discard. No board-update badge appears.
  - Rejected: Applying the closure at once and moving the draft to a topic recovery notice.

- **(10602) [confirmed 2026-12-30] No exact-bottom auto-follow (`a`):** Always hold the vertical centerline anchor. Remove the exact-bottom auto-follow (`token.follow` in `dashboard-board-gesture-frame.js`) and keep the unread count at the bottom. This supersedes the live-tail smooth-follow part of `(5027)` in `261216-feat-whiteboard-realtime-inplace-update-and-motion`; the rest of `(5027)` stands.
  - Rejected: Keeping auto-follow only at the exact bottom.

- **(10603) [confirmed 2026-12-30] [technical] Derived parts inside `eN` (refines `(10585)`):** Keep each rendered `eN` node and its body DOM in place, and patch only its derived parts in place: item state, `current` tag, panel version marks, reply pairing, `wref` targets, and relative time.
  - Rejected: Leaving everything inside `eN` untouched, because these parts change without a new entry and would go stale.

- **(10604) [confirmed 2026-12-30] [technical] Logical membership (refines `(10586)`):** "Never re-fold" guarantees which entries stay shown, not which DOM stays mounted. Offscreen virtualization may still release DOM and restore the same unfolded entries.
  - Rejected: Keeping every viewed node mounted, because landed constraints forbid retaining removed card DOM and unbounded growth.

- **(10641) [confirmed 2026-12-30] [announced] Dashboard board only:** The scope is the dashboard board. No production page other than the dashboard loads the live whiteboard scripts (`wsdashboard/pages.go` is the only production caller of `PageAssetsAndFragmentsFor`), and the "standalone" pages are assembled in tests such as `TestStandaloneTopicFoldBrowser`. Add no connection indicator outside `#sse`. Shared whiteboard assets must keep working in those test hosts, where `stream-view-owner.js` keeps its local anchor.

- **(10642) [confirmed 2026-12-30] [technical] HTML delivery stays as a degraded path (refines `(10585)`, `(10587)`):** When the JSON module is off, incompatible, or fails to load in time (`boardJsonStart` in `dashboard-board-json.js`), the board still receives HTML topics (`onBoardTopics` in `dashboard-stream-connect.js`), which have no keyed patcher. Keep that path. Remove its `"read"` holds and the badge, but keep the edit and selection guards in `boardGuards`, without a badge, and apply the held topic as soon as the edit or selection ends. The JSON path never falls back to it for a loaded board.
  - Rejected: Removing `boardStageSnap` entirely (a whole-topic morph would overwrite a draft, IME composition, or selection), or removing HTML delivery (landed 261216 keeps module-unavailable delivery).

- **(10643) [confirmed 2026-12-30] [technical] Failed-apply recovery without the badge:** Keep the rollback, single resync, and `WsFrontendLog` error from `(10411)` of `261229-bug-wb-update-badge-nav-resilience`. Replace its last step, the badge click, with an automatic retry: record the failed topics, retry them on the next board event, and request one fresh snapshot if no event has arrived by the next scheduler idle slot. Never loop on a failing input: retry each failed topic revision at most once, and try again only when a newer revision arrives. The pending keys stay readable in `window.WsBoardState`.
  - Rejected: Removing the recovery with the badge, because a thrown patch would leave a viewed topic stale with no signal.

- **(10644) [confirmed 2026-12-30] [technical] Visible topic that closes or leaves the projection:** When the agent closes a visible topic, update its closed state in place and keep its open details and panels open; the landed fold on close (`forgetOpen`) runs only once the topic is fully offscreen. When a visible topic leaves the projection (for example past `ClosedCap`), keep it mounted until it is fully offscreen, then remove it with anchor compensation. If the anchored topic is gone anyway, anchor to the nearest surviving topic. A close the user makes on the board still folds at once.
  - Rejected: Folding or removing it while it is being read, which breaks invariants 2 and 3.

- **(10645) [confirmed 2026-12-30] [technical] Meaning of the order freeze (refines `(10586)`):** The freeze fixes the relative order and screen position of visible topics, not a literal list index. Offscreen topics may be inserted or moved above or below the visible block, with anchor compensation for anything above it.
  - Rejected: Freezing the literal index, which would place a new latest topic below the visible ones.

- **(10646) [confirmed 2026-12-30] [technical] Selection deferral scope and recheck (refines `(10587)`):** The same per-surface deferral also covers the exact topic-header node or `eN` derived part being replaced. Test the live selection again on every later board event, so a missed release (for example from a panel iframe) cannot leave a surface stale, and expose the hold reason in `window.WsBoardState`. No badge.
  - Rejected: Relying only on the release event.

- **(10647) [auto-confirmed 2026-12-30] [technical] Same anchor rules in every dashboard topic scroller (refines `(10586)`, `(10641)`):** The centerline, vanished-ask, and nearest-surviving-topic rules apply wherever the dashboard shows a scrolling topic: `#bcol`, docked panes (`.gal-pbody`), and a document-scroll board (`.dgrid.board`). `WsBoardScroll` holds an anchor only while `freeBoard()` is true, and docked panes use the top-line transaction in `stream-view-owner.js`, so extending `WsBoardScroll` alone is not enough. One anchor rule serves all of them; each scroller still has a single writer. A docked pane shows one topic, so its fallback is that topic. While the free canvas is inactive, judge visibility for the freeze from real topic rects, because `visibleNodes()` then returns only the current card.
  - Rejected: Limiting the rules to `#bcol`, because a docked topic would still jump when its ask disappears.

- **(10648) [auto-confirmed 2026-12-30] [technical] Overview tiles keep their landed order updates:** The order freeze covers full topics, not Overview's summary tiles (`computeRefreshPlan` in `overview-refresh.js`). While Overview covers the board, topics behind it do not count as visible; re-evaluate the freeze when Overview closes, before the board is shown.
  - Rejected: Freezing tiles here, because this ticket changes topic reading, not the Overview summary.

- **(10649) [auto-confirmed 2026-12-30] [technical] Protected input delays removal and folding (refines `(10644)`):** The delayed removal or fold of an offscreen topic also waits while that topic holds an unsent answer, an open editor, IME composition, or an active selection.
  - Rejected: Removing it as soon as it is offscreen, which would lose the draft that `(10601)` protects.

- **Superseded landed behavior:**
  - supersedes 261229-bug-wb-update-badge-nav-resilience: `(10551)` retires the `"read"` holds and pending badge that its `(10404)` kept, and `(10643)` replaces only the badge-click retry of its `(10411)`.
  - supersedes 261216-feat-whiteboard-realtime-inplace-update-and-motion: `(10602)` retires only the live-tail smooth-follow part of its `(5027)`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Follow `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, bounded residency, lifecycle, condition-based Playwright waits), `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md` (T0 transparent), `ai-docs/manuals/performance.md` (no whole-topic DOM thrashing or unbounded memory growth), and `ai-docs/manuals/testing.md` (`TestWindowsTestStaticGuards`, no raw sleep waits, fast-verification-first FE policy).
- Full board archive replacement (`LoadedAt` incarnation change in `board_db_archive.go`) remains a deliberate full reset distinct from live SSE updates.
- When moving offscreen/non-visible topic DOM nodes during silent reorder, prefer `Element.moveBefore` when supported (falling back cleanly to `insertBefore` only for offscreen nodes), and NEVER move any topic intersecting the visible viewport rect.
- Preserve existing visual styling and i18n keys for connection-error indicators while removing only the "보드 업데이트" pending-update badge surface and its dead i18n/staging hooks.

## Prior Art

- `agents-plugin-tool/frontend/src/board-json.ts`, `board-json/patch.ts`, `board-json/patch-morph.ts`, `board-json/protect.ts` (current JSON patch, panel version transfer, and protection primitives).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`, `dashboard-board-json-apply.js`, `dashboard-board-staging.js`, `dashboard-board-anchor.js`, `dashboard-board.js`, `cards-toolbar-swap.js` (current fallback, staging, anchor, and swap pipelines to unify/retire).
- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js`, `stream-view-owner.js`, `stream-navigation.js`, `topic-reply-bar.js`, `topic-reply-bar-expand.js`, `board-popup-composer-ui.js` (stream eviction, view ownership, history restore, and inline/popup editors).
- `agents-plugin-tool/internal/wswhiteboard/board_db_write.go`, `entries.go`, `store_commands.go`, `board_db_holds.go`, `board_projection.go`, `view_build.go` (authoritative immutable `eN` vs mutable `pN`/`item` storage and projection semantics).
- Badge and hold surfaces to retire: `.oq-updates`/`.oq-pull` in `internal/wswhiteboard/assets/pill-ui.js`; the `"read"` hold branch (`boardRenderBlockers`), `boardPendingBadge`, and `boardHoldIndicators` in `dashboard-board-staging.js`; the held mark in `dashboard-board-dial.js`; `js.board.hold.*` and `js.board.dial.held` in all 11 `internal/wsi18n/tables`; `.board-hold-tag` and `.board-updated` rules in `page-sticky.css` and `dashboard-board.css`. The bottom unread count and the ask-count segments in `pill-ui.js` are separate surfaces. The connection indicator is `#sse` (`connected()` in `dashboard-stream.js`), which exists only on the dashboard.
- Surfaces to keep there: the edit and selection guards for HTML delivery (`(10642)`) and pending records for retry and diagnostics (`(10643)`).
- Tests that mix retired and kept behavior; rewrite only the badge and `"read"`-hold assertions and keep the recovery and draft-protection ones: `board_keep_test.go` (`TestBoardKeepWiring`), `board_hold_pill_browser_test.go`, and in `internal/wsdashboard/testdata/`: `board-hold-pill.browser.cjs`, `board-home-ack.test.cjs`, `board-apply-resilience.test.cjs`, `board-click-recovery.test.cjs`, `board-anchor.test.cjs`, `board-navigation.test.cjs`, `wbupdate-virtualstore-perf.test.cjs`.
- Older entries come back through the existing `/s/<rid>/topic` range requests (`dashboard-board-swap.js`) and the rolling history cache (`stream-navigation-init.js`), so restoring released entries needs no wire change.
- File lists to update when assets or symbols are added or removed: `internal/wsdashboard/pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `internal/wswhiteboard/render_assets.go`, `internal/frontendcontract/testdata/allowlist.tsv`.

## Prior Decisions

- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-17, Decisions (5252)): "require explicit user copy/discard action before applying the remote closure to that item; never silently overwrite or auto-submit" — bearing: contradiction-candidate
- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-17, Decisions (5027)): "Smooth-follow new arrivals only when already at the live tail." — bearing: contradiction-candidate
- 261229-bug-wb-update-badge-nav-resilience (2026-12-29, Decisions (10404)): "The stream-path resync is not an explicit pull, so it keeps `"read"` holds and their badge" — bearing: contradiction-candidate
- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-17, Constraints): "do not retain removed view/card DOM to save state. Respect cache ceilings and protection leases." — bearing: constrains
- 7e8b2eae37 (2026-12-17, commit): "Preserve displayed descriptors while a live interaction owns the topic, including explicit apply" — bearing: constrains
- f185db3a0d (2026-12-08, commit): "Refresh the outer transaction anchor after native scrolling while preserving pre-layout holds for pending frame growth and nested morphs." — bearing: constrains
- c2c4646a9f (2026-12-03, commit): "single-owner prefix-sum variable-height virtual list (BoardViewport)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | board-json TS, dashboard-board*.js, cards-toolbar-swap.js, wswhiteboard stream and reply assets |
| scope.surface | cross-module | agents-plugin-tool/frontend/src/board-json, internal/wsdashboard/assets, internal/wswhiteboard/assets |
| scope.new_public_symbol | unknown | ticket names no exported symbol; createBoardJsonState in frontend/src/board-json/state.ts may be extended instead |
| scope.new_type_contract | unknown | store, presented-order and anchor-owner types are not specified; existing TopicProjection and EntryProjection in frontend/src/board-json/types.ts |
| scope.test_surface | existing | patch.test.ts, protect.test.ts, board-anchor.test.cjs, board_center_anchor_browser_test.go, board_hold_pill_browser_test.go |
| complexity.reuse_points | confirmed | createBoardJsonState canonicalTopics and appliedTopics, boardOrderSlots, transferPanel, boardReadingCapture, WsBoardScroll beginUpdate and commitUpdate |
| complexity.side_effect_risk | high | shared by live stream, history, virtualization, Overview, navigation and both editors |
| risk.correctness | high | replaces fallback, hold and order paths while selection, IME and anchoring must survive |
| risk.fit | moderate | keyed patcher and single scroll transaction exist, but monotonic membership meets bounded residency |
| risk.test | high | needs browser scenarios, and existing tests pin the retired hold and badge behavior |
| risk.security_or_contract | low | T0 client-only per (10587); no wire, store or MCP change planned |

## Phases

### Phase 1: Canonical Projection Store, Scroll/Order Invariants & Update Badge Retirement

Unify whiteboard real-time updates onto a single canonical client projection store that guarantees all four Owner invariants and permanently retires the "보드 업데이트" badge and legacy whole-topic fallback staging.

**Intended behavior:**
- **Always-live updates with immutable `eN` DOM:** Every viewed topic and entry receives live SSE updates without visibility-read holds or whole-topic `replaceChild` rebuilds. Live patches never tear down or recreate an already-rendered historical `eN` node or its body; they append new `eN` entries, patch the derived parts listed in `(10603)` in place, and otherwise patch only bounded mutable surfaces (`pN` current panel version body/iframe, `<wb:item>` removal or in-place title/options/rationale/held edits, topic header/state/ETA). Ask edits include recommendation and class, and an entry whose mockup expired updates its placeholder as a derived part. The one exception is an ask card with an unsent answer, which follows `(10601)`. While Overview is active, its live topic uses the same keyed patch instead of `replaceChild`. HTML delivery and failed applies follow `(10642)` and `(10643)`.
- **Monotonic viewed membership:** Entries the user has already viewed or loaded via history stay monotonically present in the client view across server `tail=50` live-window advances and never re-fold into "더보기" (full reset only on archive `LoadedAt` incarnation change). Offscreen virtualization may release their DOM and must restore the same unfolded entries (`(10604)`).
- **Viewport-rect topic order freeze & silent reorder (`(10549)=a`):** Canonical `UpdatedMs` order and presented DOM order are tracked separately. Topics overlapping the visible scroll viewport rect keep their relative order and screen position while visible (`(10645)`); a visible topic that closes or leaves the projection follows `(10644)` and `(10649)`. Overview tiles are outside the freeze (`(10648)`). When a frozen topic scrolls completely outside the visible viewport, or on return-to-top / topic-list jump, presented order reconciles silently to latest-first with exact anchor compensation (zero visible shift).
- **Unified vertical-centerline anchoring (`(10550)=a`):** One single anchor owner computes scroll preservation against the exact vertical centerline of the visible scroll area (excluding fixed top/bottom bars), clamps naturally to the document bottom when content shrinks near the bottom (no artificial bottom padding), and falls back directly to the viewed topic container whenever an anchored open ask disappears. These rules apply in every dashboard topic scroller (`(10647)`). Exact-bottom auto-follow is removed, both `token.follow` and the `tailTop` re-jump on size changes in `dashboard-board-gesture-frame.js`; new arrivals there only raise the bottom unread count (`(10602)`). A tail jump the user asks for, such as clicking the unread count, still completes.
- **Editor DOM islands, targeted selection flush & zero badge (`(10551)=a`):** `.wb-treply-input` lives in a persistent keyed DOM island immune to entry/panel/ask patches; `.bpc-input` stays on `document.body` with stable logical-key re-anchoring. Active text selection defers ONLY the specific mutating surface (`pN` panel body/iframe swap, mutating `<wb:item>`, or the exact header or derived node per `(10646)`) and flushes automatically upon selection release. The "보드 업데이트" pending-update badge and legacy staging holds are completely removed, leaving network/SSE disconnect alerts on the separate connection-error indicator.

**Deferred scope:**
- Visual redesign of whiteboard cards/panels beyond removing the "보드 업데이트" badge; backend protocol breaking changes (must remain T0 transparent).

**Verification boundary:**
- Fast quantitative FE & Go gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py`, `go test ./internal/frontendcontract`, targeted untagged Go tests (`internal/wswhiteboard`, `internal/wsdashboard`), and `TestWindowsTestStaticGuards` (`go test ./internal/wstestutil`). `verify` also runs every `*.test.js` and `*.test.cjs` suite in `internal/wsdashboard` and `internal/wswhiteboard` through `test:node`; `*.browser.cjs` probes run only through the browser-tagged Go tests. All commands run from `agents-plugin-tool/`.
- Targeted browser regression tests (`go test -tags browser -run ...` using condition-based waits only, no fixed sleeps) covering:
  1. Always-live update delivery on a viewed topic while scrolled mid-stream with loaded history (no re-folding into "더보기", no whole-topic DOM recreation of unchanged historical `eN` nodes).
  2. Strict vertical-centerline anchor stability across live appends above/below the centerline, open-ask disappearance (direct fallback to viewed topic), and content shrinkage at document bottom (natural bottom clamp, no artificial spacer), and arrivals while the user is exactly at the bottom (no auto-follow, unread count rises). Repeat the vanished-ask case in a docked pane and on a document-scroll board. Keep the document-scroll fixture small enough that no topic is evicted, because `261227-bug-document-scroll-board-stubs-never-refill` owns the open stub-refill bug there.
  3. Viewport-rect topic order freeze while overlapping topics receive updates, followed by silent zero-jump reorder once scrolled completely offscreen or on return-to-top / list jump.
  4. Zero "보드 업데이트" badge appearance across all live/history/selection/typing flows, uninterrupted IME/typing in `.wb-treply-input` and `.bpc-input`, and active selection preservation during immutable-reply siblings plus immediate post-release flush on a mutating `pN` panel or `<wb:item>` edit.
  5. An ask card with an unsent answer that the agent closes or edits: the card and draft stay, the copyable conflict notice appears without a badge, and copy or discard then applies the update.
  6. In-place updates of derived parts inside a retained `eN` node (same node identity, current values), and offscreen release then restore of a viewed topic with the same unfolded entries.
  7. A visible topic that the agent closes, and one that leaves the projection: nothing being read folds or disappears until it is fully offscreen, the view does not jump, and an offscreen topic with an unsent answer is not removed.
- Targeted non-browser tests covering: HTML delivery with a draft, IME composition, or selection present (guarded, no badge, applied on release); a thrown apply followed by a failed resync (automatic retry, no loop, no badge); and a missed selection release recovered on the next board event.

### Result (e8d9817e1b) - 2026-12-30

The dashboard now patches live JSON topics by key and tracks loaded history independently of mounted nodes and the server tail. The reading hold and update badge are gone. The separate connection alert, back-to-top title and hold-all translations remain. The client keeps unsent answers and shows their conflict notice, protects editors and selected text even during HTML fallback, and retries a failed revision once. Compatibility remains T0 against v0.57.1.

Visible topics keep their relative order until they leave the viewport or the user explicitly navigates. Overview tiles still reorder live. The board column, docked pane and document anchor at the center of the visible reading area, fall back to the topic on ask removal and clamp at the bottom. New entries at the bottom increase the unread count. For (10728), the range test checks the exact derived target at request dispatch and again at settlement if its history host remains mounted. The trace showed that a virtualized panel can release the entire host in flight.

- The frontend build produced 109 bundles. Frontend verification passed type checking and 11,904 tests. Three conditional Chromium cases passed separately. Package assets, 11 locale tables, 72 targeted Go tests, 24 frontend contract tests, static guards, both wait ratchets and vet on Darwin, Linux and Windows passed. No new wait baselines or `:has()` selectors.
- 43 selected headless browser tests passed across the seven scenarios, including ask removal in all three scrollers and 1,344 transport updates. One extra package had no matching tests in the 34-test run. Its waterfall test passed separately.
- After integrating `ca915cbeb0` into the implementation branch, all 42 locale tests passed, including the previously failing English usage check. All 18 Overview cases, the frontend source contract, the JS wait ratchet and diff checks passed. The Overview fixture samples retry state when the shared request settles.
- Base `2c69a409dc` reproduces four unrelated browser failures (pinned cards, topic units, paired overlay and session swap) and four supplemental composer-bang failures.
- Review led to an explicit scroll adapter and targeted history requests. A single remembered reply now takes one request at tails of 1,000 and 1,000,000, and a 251-entry run takes two. The first repair treated a gap in board-wide IDs as a break in one topic. Checking the rendered topic order preserved the leading fold in the unchanged waterfall case.
- At `e8d9817e1b`, 306 Node tests, 24 frontend contract tests and six headless browser tests passed with zero warnings or skips. Coverage includes all ten gap cases, retained history, the waterfall and center anchoring.
- Four independent reviewers covered `ca915cbeb0..9cfcb07966`. Four fresh reviewers checked the repairs in `9cfcb07966..e8d9817e1b` and recorded clean receipts for the full candidate. Both Important findings are resolved. The lead deferred two Minor cleanups, consolidating repeated node moves and removing unused test stubs.
