---
title: 화이트보드 실시간 업데이트 스크롤 안정화 및 보드 업데이트 뱃지 제거
---

# Whiteboard Real-Time Update Scroll Stability & Update Badge Retirement

## Background

Recent incremental real-time whiteboard patches introduced severe scroll-stability regressions: viewed topics jump or reorder mid-read when SSE updates arrive, previously loaded older entries re-fold behind "더보기", scroll anchoring drifts or breaks when an open ask disappears, and the "보드 업데이트" pending-update badge still stalls live reading.

Deep codebase and storage audits (`origin/develop` / `4d7437a75d16`) proved four structural root causes plus a critical storage-immutability boundary:
1. **Dual-pipeline split:** The fast JSON patch path (`frontend/src/board-json/patch.ts`, `patch-morph.ts`) protects only leaf nodes, whereas loaded history or server `tail=50` live-window slides fall back to whole-topic replacement (`dashboard-board-json-apply.js` `replaceChild` / `dashboard-board.js` `morphBoard`) and legacy `boardStageSnap` visibility read holds (`dashboard-board-staging.js`), recreating unchanged entry DOM and raising the "보드 업데이트" badge.
2. **Missing viewport-rect topic order freeze:** `fixedNode` protects only individual cards/toolbars while server projections sort topics by `UpdatedMs desc` (`internal/wswhiteboard/view_build.go`) and `cards-toolbar-swap.js` reorders topics currently overlapping the scroll viewport.
3. **Divergent scroll-anchor ownership & weak fallbacks:** Reading-band midpoint heuristics (`dashboard-board-anchor.js`) diverge from `stream-view-owner.js`; fallback selects generic ancestors rather than anchoring directly to the viewed topic, and ask/topic removal can return `null`.
4. **Server `tail=50` window churn vs monotonic client viewing:** Wire projections (`internal/wswhiteboard/board_projection.go`, `internal/wsdashboard/board_json.go`) carry a sliding rendered window (`TopicUpserts`, `TopicRemoves`, `ContentEvict`) that evicts or re-folds entries the user already scrolled to read.
5. **Immutable vs mutable surface boundary:** Ordinary historical entries (`eN` replies/logs) are strictly **append-only and immutable** in SQLite (`internal/wswhiteboard/board_db_write.go` rejects rewrites/removals; only full archive replacement with a new `LoadedAt` incarnation resets them). The ONLY real semantic in-place mutations on rendered surfaces are:
   - Current named panel revisions (`pN` moving to a newer `eN`, including live state boards and legacy `wb:body`/`wb:edit` content panels);
   - Open ask cards (`<wb:item>` disappearing on answer/close OR mutating title, options, rationale, recommendation, class, or `held` state under the same item ID via `store_commands.go` `applyPatch` / `board_db_holds.go`);
   - Topic shell header metadata (title, state, ETA, rubber-stamp).
   Unchanged historical reply DOM was only destroyed by whole-topic fallback `replaceChild`, history rehydration, and `insertBefore` reorder fallbacks. Furthermore, the popup note composer (`.bpc-input`, `board-popup-composer-ui.js`) already lives on `document.body` outside patched topic subtrees (with its trigger/pill anchored inside), whereas the expanded topic reply editor (`.wb-treply-input`, `topic-reply-bar.js` / `topic-reply-bar-expand.js`) currently lives inside the patched topic subtree.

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

## Constraints

- Follow `ai-docs/manuals/frontend-authoring.md` (TypeScript authoring, bounded residency, lifecycle, condition-based Playwright waits), `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md` (T0 transparent), `ai-docs/manuals/performance.md` (no whole-topic DOM thrashing or unbounded memory growth), and `ai-docs/manuals/testing.md` (`TestWindowsTestStaticGuards`, no raw sleep waits, fast-verification-first FE policy).
- Full board archive replacement (`LoadedAt` incarnation change in `board_db_archive.go`) remains a deliberate full reset distinct from live SSE updates.
- When moving offscreen/non-visible topic DOM nodes during silent reorder, prefer `Element.moveBefore` when supported (falling back cleanly to `insertBefore` only for offscreen nodes), and NEVER move any topic intersecting the visible viewport rect.
- Preserve existing visual styling and i18n keys for connection-error indicators while removing only the "보드 업데이트" pending-update badge surface and its dead i18n/staging hooks.

## Prior Art

- `agents-plugin-tool/frontend/src/board-json.ts`, `board-json/patch.ts`, `board-json/patch-morph.ts`, `board-json/protect.ts` (current JSON patch, panel version transfer, and protection primitives).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`, `dashboard-board-json-apply.js`, `dashboard-board-staging.js`, `dashboard-board-anchor.js`, `dashboard-board.js`, `cards-toolbar-swap.js` (current fallback, staging, anchor, and swap pipelines to unify/retire).
- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js`, `stream-view-owner.js`, `stream-navigation.js`, `topic-reply-bar.js`, `topic-reply-bar-expand.js`, `board-popup-composer-ui.js` (stream eviction, view ownership, history restore, and inline/popup editors).
- `agents-plugin-tool/internal/wswhiteboard/board_db_write.go`, `entries.go`, `store_commands.go`, `board_db_holds.go`, `board_projection.go`, `view_build.go` (authoritative immutable `eN` vs mutable `pN`/`item` storage and projection semantics).

## Phases

### Phase 1: Canonical Projection Store, Scroll/Order Invariants & Update Badge Retirement

Unify whiteboard real-time updates onto a single canonical client projection store that guarantees all four Owner invariants and permanently retires the "보드 업데이트" badge and legacy whole-topic fallback staging.

**Intended behavior:**
- **Always-live updates with immutable `eN` DOM:** Every viewed topic and entry receives live SSE updates without visibility-read holds or whole-topic `replaceChild` rebuilds. Already-rendered historical `eN` entries never have their DOM nodes torn down or recreated on live patches; live updates append new `eN` entries and patch only bounded mutable surfaces (`pN` current panel version body/iframe, `<wb:item>` removal or in-place title/options/rationale/held edits, topic header/state/ETA).
- **Monotonic viewed membership:** Entries the user has already viewed or loaded via history stay monotonically present in the client view across server `tail=50` live-window advances and never re-fold into "더보기" (full reset only on archive `LoadedAt` incarnation change).
- **Viewport-rect topic order freeze & silent reorder (`(10549)=a`):** Canonical `UpdatedMs` order and presented DOM order are tracked separately. Any topic overlapping the visible scroll viewport rect never changes its presented position while visible. When a frozen topic scrolls completely outside the visible viewport, or on return-to-top / topic-list jump, presented order reconciles silently to latest-first with exact anchor compensation (zero visible shift).
- **Unified vertical-centerline anchoring (`(10550)=a`):** One single anchor owner computes scroll preservation against the exact vertical centerline of the visible scroll area (excluding fixed top/bottom bars), clamps naturally to the document bottom when content shrinks near the bottom (no artificial bottom padding), and falls back directly to the viewed topic container whenever an anchored open ask disappears.
- **Editor DOM islands, targeted selection flush & zero badge (`(10551)=a`):** `.wb-treply-input` lives in a persistent keyed DOM island immune to entry/panel/ask patches; `.bpc-input` stays on `document.body` with stable logical-key re-anchoring. Active text selection defers ONLY the specific mutating surface (`pN` panel body/iframe swap or mutating `<wb:item>`) and flushes automatically upon selection release. The "보드 업데이트" pending-update badge and legacy staging holds are completely removed, leaving network/SSE disconnect alerts on the separate connection-error indicator.

**Deferred scope:**
- Visual redesign of whiteboard cards/panels beyond removing the "보드 업데이트" badge; backend protocol breaking changes (must remain T0 transparent).

**Verification boundary:**
- Fast quantitative FE & Go gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py`, `go test ./internal/frontendcontract`, targeted untagged Go tests (`internal/wswhiteboard`, `internal/wsdashboard`), and `TestWindowsTestStaticGuards`.
- Targeted browser regression tests (`go test -tags browser -run ...` using condition-based waits only, no fixed sleeps) covering:
  1. Always-live update delivery on a viewed topic while scrolled mid-stream with loaded history (no re-folding into "더보기", no whole-topic DOM recreation of unchanged historical `eN` nodes).
  2. Strict vertical-centerline anchor stability across live appends above/below the centerline, open-ask disappearance (direct fallback to viewed topic), and content shrinkage at document bottom (natural bottom clamp, no artificial spacer).
  3. Viewport-rect topic order freeze while overlapping topics receive updates, followed by silent zero-jump reorder once scrolled completely offscreen or on return-to-top / list jump.
  4. Zero "보드 업데이트" badge appearance across all live/history/selection/typing flows, uninterrupted IME/typing in `.wb-treply-input` and `.bpc-input`, and active selection preservation during immutable-reply siblings plus immediate post-release flush on a mutating `pN` panel or `<wb:item>` edit.
