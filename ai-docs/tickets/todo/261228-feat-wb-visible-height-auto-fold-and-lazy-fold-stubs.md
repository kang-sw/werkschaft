---
title: 화이트보드 토픽 카드 보이는 높이 기준 자동 접기 및 범위 지연 1건 스텁 로딩
---

# Whiteboard Topic Card Visible-Height Auto-Fold and Lazy 1-Unit Range Fold Stubs

## Background

Topic cards on the whiteboard currently budget initial history loading (`WINDOW_PX = 1000`) by expanding every closed `details.wb-lfold` fold inside a measurement clone and charging its **expanded** `fullHeight` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-payload.js:74-135`, `stream-hydrate.js:134-297`). That accounting was introduced on 2026-12-09 (`1c0f359b31`) when folds were sparse and narrow. After aggressive folding of routine logs, system events, and settled asks landed on 2026-12-26 (`0cbc03abad`), a dense collapsed fold that takes only ~30–40 px on screen can measure 1,700+ px expanded and consume the entire 1,000 px initial budget on a single collapsed row, leaving cards visibly clipped right above the fold.

A secondary bottleneck compounds this on the dashboard (`LazyHistory: true` in `internal/mcp/dashboard_page_board.go:279`): initial lazy range loading fetches at most one `RANGE_PAGE = 50` page (`stream-range-read.js:24,271-289`, `topic_range_route.go:72-81`), which can also collapse into a single ~35 px fold row without filling the viewport.

In addition, dense histories where dozens or hundreds of consecutive routine log/system entries fold together currently ship and render every folded member row over `/range` even though the user only sees one collapsed summary row until they open it.

This two-phase ticket fixes both layers in sequence:
- **Phase 1** switches initial/manual-load height accounting to **visible (collapsed) height** for closed `details.wb-lfold` rows with a bounded fetch/row ceiling so cards fill ~1,000 px of visible content predictably without runaway requests.
- **Phase 2** upgrades server-side `/range` history loading so collapsed fold runs are delivered as **1-unit lazy fold stubs** (capped at 200 members per stub) with on-demand expansion and full support for server search and link jumps, while keeping the `entries` SQLite schema untouched (T0 transparent) and adding an empirical 800-row cold/resident benchmark.

## Decisions

- **(9962) Visible-height 1,000 px budget with bounded ceiling (2026-12-28):** Count closed `details.wb-lfold` rows at their visible (collapsed) height—matching how collapsed panels are already measured—toward the `1000px` initial window (`WINDOW_PX`), guarded by a bounded request/logical-row ceiling so collapsed-heavy histories cannot trigger unbounded history fetches.
  - Rejected: Keeping expanded-height accounting on closed folds (`1c0f359b31` behavior) or switching to a pure fixed row count without viewport height awareness.
- **(9963) Initial and manual load cut only; no live re-cut (2026-12-28):** Keep auto-fold window budgeting strictly on initial load/bind, manual load-more, and restore; do not dynamically re-cut or evict already-open content while the user is browsing live updates.
  - Rejected: Live re-cutting of visible rows during active browsing.
- **(9964) Two-phase integrated delivery with range-only lazy 1-unit fold stubs (2026-12-28):** Combine Phase 1 (visible-height `1000px` accounting + bounded ceiling) and Phase 2 (range-only `/range` lazy 1-unit fold stubs, capped at 200 members per stub, with on-demand expansion) in one two-phase ticket. Keep live folds eager so the live `board-json` contract and latest-log highlight (`.wb-entry.agent.current`) stay unchanged. Accept that browser `Ctrl+F` and in-card find cannot match text inside unopened lazy stubs, while preserving server-side board search and link-jump auto-loading/materialization of the containing stub.
  - Rejected: Deferring lazy fold stubs to an unscheduled separate ticket, or making live folds lazy (which would churn `board-json` live diffing and `.wb-entry.agent.current` highlighting).
- **(9967) Keep `entries` SQLite schema untouched (T0) and benchmark 800-row cold/resident `/range` in Phase 2 (2026-12-28):** Do not add an entry-kind column or derived projection table to SQLite in this ticket. Active boards already hold resident entries in memory and slice `/range` from RAM (`board_db_seek.go:197-210`), a kind column alone cannot skip JSON decoding for fold-stub summaries (which require batch sequence, item ID, owner-answer text detection, preview, and timestamps), and avoiding schema backfills prevents corporate AV (AhnLab V3) migration I/O and keeps `schema_version` untouched (T0). Add an empirical 800-row cold and resident benchmark in Phase 2 so any future derived stub projection store is gated on measured evidence.
  - Rejected: Adding a SQLite `entries` kind column or derived stub projection table up front without bottleneck proof.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` — Compatibility Tier **T0 Transparent** vs `v0.57.0`:
  - Zero SQLite schema or `schema_version` changes (`board_db.go:168-222`).
  - Phase 2's `/range` stub expansion query contract and stub HTML attributes are purely additive. Older daemons preserve the legacy no-range fragment path when range query parameters are absent (`topic_range_route.go:46-55`), so Phase 2 must guard its expansion parameters so they never collide with or accidentally invoke the legacy path.
  - Record a Compatibility Ledger row in `ai-docs/manuals/release-compatibility.md` (reserved Row `140`; adjust to next free row at merge time if another change lands first).
- Convention: `ai-docs/manuals/performance.md` — Bound per-request scan (`rangeScanBudget = 800` raw rows in `range_rows.go:15,105-113`), bound initial multi-page range fetches, bound stub expansion concurrency, and keep resident DOM/memory bounded under corporate AV (AhnLab V3) constraints.
- Convention: `ai-docs/manuals/frontend-authoring.md` — Maintain bounded residency (`residency-ledger.js`), avoid layout thrashing, and follow condition-based waits in all JS/Playwright tests.
- Convention: `ai-docs/manuals/testing.md` — Follow `rule.unified-test-wait-criteria` (no raw sleeps/timers/deadlines in tests; condition-based browser waits only; Windows parity guards; `//go:build timing` for timing benchmarks; targeted `-tags browser -run` verification per fast-verify policy).
- Convention: `ai-docs/manuals/dashboard-style.md` — Preserve borderless tonal surface tokens and existing `details.wb-lfold` visual styling (`page-fold.css:8-32`).
- Convention: `ai-docs/manuals/live-ui-workflow.md` — Rebuild Go bundle / generated assets when embedded templates or assets change (`node frontend/build.mjs --install`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` — Keep any user-facing labels/i18n/error copy downstream-clean.
- **Open asks always remain visible:** Open asks stay rendered as full answerable cards outside folds at topic bottom (`page.tmpl:71-73`, `timeline_view.go:439-441`); only ask-time summary lines and settled asks (`id="item-N"`) appear inside folds.
- **Off-screen eviction invariance:** Existing off-screen eviction protection rules (focus/IME, drafts, text selection, open ask, terminal, navigation, maximized, held in `stream-hold.js:3-9`, `stream-navigation-init.js:116-170`) remain intact.
- **Out of scope:** SQLite derived stub projection store (revisit only if Phase 2 800-row cold benchmark proves decode latency is a real bottleneck); live re-cutting during active browsing; lazy folding of live (non-range) folds.

## Open Decision Queue

Last ID: (9978)

- (9975) [open] [announced] Standalone two-phase feature ticket placement (`todo/` -> `ready/`), stem `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs`, Compatibility Tier **T0 Transparent** vs `v0.57.0` (records Compatibility Ledger Row `140` — or next free row at merge time — for Phase 2 additive `/range` stub expansion params and stub HTML attributes, zero SQLite schema change).
  - Citation: `ai-docs/manuals/release-compatibility.md` (T0 additive HTTP query/HTML surface; `entries` schema untouched per `(9967)=a`), and Office PC standing boundary (local `develop` stays ff-only; ticket drafted/promoted on an `impl/` branch).
- (9976) [open] [technical] Phase 1 bounded ceiling & initial dashboard lazy-history fetch — allow initial/manual `fillBatch` / `rangeAuto` to fetch up to **4 consecutive `/range` pages** (default `RANGE_PAGE = 50` raw entries per page, max 200 raw entries total, honoring the existing restore clamp `50..200` and `80`-row residency ledger cap) while charging closed `details.wb-lfold` at collapsed visible height toward `WINDOW_PX = 1000` — over keeping the dashboard initial lazy load capped at a single `50`-entry page (which can collapse into one ~35 px row and still leave cards visually empty).
  - Reason: A hard 4-page / 200-entry ceiling guarantees bounded network/DOM cost even on 100% collapsed histories while letting typical dense-fold topics reach ~1,000 px of visible content in Phase 1 before Phase 2 stubs land.
- (9977) [open] [technical] Phase 2 `/range` stub expansion contract & client state — add additive `/range` query parameters `?fold=<first_entry_id>&through=<last_entry_id>` (validated as a dedicated branch before the legacy no-range fallback in `topic_range_route.go:46-58` and paired with explicit range mode so older binaries cannot silently misroute), emit stable stub metadata attributes (`data-key="system:<first_id>"`, `data-first`, `data-last`, `data-count`, `data-log-count`, `data-from`, `data-to`, `data-preview`, `data-items`) for client-side seam merging and `materialize()`/`seekPalette` jump lookup, rekey system-fold open/close state from member-ID sets to `data-key`, cap concurrent expand-all stub fetches at `3` in flight, and retain expanded stub DOM/HTML in a bounded per-topic cache across snapshot restore to prevent scroll jump — over fetching stub members one-by-one via the existing `entry=` endpoint.
  - Reason: Reusing `entry=` would fire up to 200 serial/parallel HTTP requests for a single 200-entry stub, whereas a bounded single-range stub expansion fetches all members in one call while staying T0 additive.
- (9978) [open] [policy] Promote `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs` to `ready/` immediately after settling `(9975)`–`(9977)`?
  - Options:
    - `a` (recommended): Run local `ticket-handler` promotion to `ready/` immediately on Office PC (Sage design + completeness gate) and hand off to Home Main for `v0.57.2+` execution.
    - `b`: Keep in `todo/` backlog for now.

## Phases

### Phase 1: Visible-height 1,000 px auto-fold budget and bounded initial range ceiling

**Goal:** Measure closed `details.wb-lfold` rows by their visible (collapsed) height during initial/manual fill and lift the dashboard's single-page 50-entry initial stall with a bounded multi-page ceiling, updating pinned expanded-height tests to the new visible-height contract.

**Scope & Contract:**
1. **Visible-height measurement (`agents-plugin-tool/internal/wswhiteboard/assets/stream-payload.js`, `stream-hydrate.js`):**
   - Stop opening closed `details.wb-lfold` elements inside the off-screen measurement clone when computing `fillBatch` window heights (`stream-payload.js:74-135`, `stream-hydrate.js:134-297`).
   - Measure closed `details.wb-lfold` rows using their collapsed height (consistent with collapsed panels), while still measuring explicitly opened folds at their open height.
   - Preserve initial/manual/restore-only evaluation (`(9963)`) — already-bound hosts do not re-cut live rows (`stream-navigation-init.js:5-9`); `ResizeObserver` continues invalidating cached heights only.
2. **Bounded ceiling for initial/manual range fill (`stream-range-read.js`, `stream-hydrate.js`, `dashboard_page_board.go`):**
   - Lift the single-page (`1 x 50`) initial lazy-history cap (`stream-range-read.js:24,271-289`) to a bounded multi-page fill up to the settled Phase 1 ceiling (see ODQ `(9976)`: max 4 pages / 200 raw entries, stopping early as soon as visible accumulated height reaches `WINDOW_PX = 1000`, history exhausts, or residency budget hits).
   - Keep `board-json` patching (`dashboard-board-json-apply.js:268-290`), off-screen eviction (`stream.js:205-399`, `stream-hold.js:3-9`), and `residency-ledger.js` (80-row cap) behavior intact.
3. **Update pinned expanded-height tests & add regression coverage:**
   - Update existing tests that explicitly pinned the 2026-12-09 expanded-height accounting:
     - `TestHistoryFoldBarBrowser` (`history-fold-bar.cjs:141,281-291`)
     - `TestHistoryInitialWindowBrowser` (`history-initial-window.cjs:7-19,32,54`)
     - `TestHistoryFoldRuleBrowser` (`history-fold-rule.cjs:15-34`)
     - `TestHistoryLoadAnchorBrowser`, `TestHistoryAutoFoldBrowser`
     - Node unit tests in `stream_script_test.go` (`:9,104-132,208`)
     - Dashboard range tests: `TestTopicRangeGapBrowser` (`topic-range-regressions.browser.cjs:170-178` where a closed fold with `full >= 1000` previously suppressed `/range` fetches), `TestFrontendHistoryBoundedContracts` (`frontend-history-bounded.test.js:62,78`).
   - Add targeted regression tests proving: (a) a topic whose latest 50+ routine logs collapse into a ~35 px closed fold continues fetching up to `1000px` visible height or the bounded ceiling; (b) a 100% collapsed 500-entry topic stops cleanly at the ceiling without runaway requests; (c) live updates never re-cut an already-bound topic card.

**Verification:**
- `node frontend/build.mjs --install` and `npm run --prefix frontend verify`
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Go unit & Node script tests: `go test ./internal/wswhiteboard/... ./internal/frontendcontract/...`
- Targeted browser tests (`-tags browser -run` per fast-verify policy): `TestHistoryFoldBarBrowser|TestHistoryInitialWindowBrowser|TestHistoryFoldRuleBrowser|TestHistoryLoadAnchorBrowser|TestHistoryAutoFoldBrowser` in `./internal/wswhiteboard` and `TestTopicRangeGapBrowser` in `./internal/wsdashboard` (record omitted unfiltered browser suites in Result).

### Phase 2: Range-only lazy 1-unit fold stubs, on-demand expansion, and 800-row benchmark

**Goal:** Deliver collapsed fold runs inside `/range` responses as 1-unit lazy stubs (up to 200 members per stub) with on-demand expansion, full jump/search auto-loading, T0 compatibility, and an empirical 800-row cold/resident benchmark.

**Scope & Contract:**
1. **Server-side 1-unit fold stub emission in `/range` (`agents-plugin-tool/internal/wswhiteboard/range_rows.go`, `range_summary.go`, `stream_render.go`, `assets/page-fold.tmpl`):**
   - Keep live initial topic HTML and `board-json` folds eager (`board_nodes.go:188-191`, `frontend/.../board-json/state.ts:36-41`) so live updates and `.wb-entry.agent.current` highlighting (`stream-events.js:84`) are unaffected.
   - Inside `/range` paging (`range_rows.go`), collapse eligible consecutive fold runs (`foldEligible` in `stream_view.go:124-133`, `timeline_view.go:487-500`) into **1 logical renderable unit** per stub, capped at **200 member entries per stub** (within existing `rangeScanBudget = 800` raw rows, yielding up to ~4 stubs per scan).
   - Emit lightweight stub `details.wb-lfold` markup carrying summary label/count/preview (preserving 120-rune preview cap in `stream_render.go:47-84`) and structured attributes (`data-stub="1"`, `data-key="system:<first_id>"`, `data-first`, `data-last`, `data-count`, `data-log-count`, `data-from`, `data-to`, `data-preview`, `data-items` listing settled `item-N` IDs inside the stub) without rendering member entry bodies into the `/range` HTML payload.
   - Preserve exact raw `eN` cursor continuity (`FirstSeq`/`LastSeq` in `range_rows.go:117-133`) across stubbed pages.
2. **Additive stub expansion endpoint (`agents-plugin-tool/internal/wsdashboard/topic_range_route.go`, `internal/wswhiteboard/entry_body.go` or sibling helper):**
   - Add an additive `/range` expansion path (`?fold=<first_entry_id>&through=<last_entry_id>`, guarded cleanly before the legacy no-range fragment path at `topic_range_route.go:46-58`, rejecting invalid/unbounded spans > 200 entries) returning the rendered member entry rows for that stub range.
   - Keep `entries` SQLite schema untouched (`schema_version` unchanged, zero new tables/columns per `(9967)=a`).
   - Record the T0 Compatibility Ledger entry in `ai-docs/manuals/release-compatibility.md` (reserved Row `140` or next free row at merge time).
3. **Client-side seam merging, on-demand expansion, jumps, search, and restore (`stream-range-read.js`, `stream-events.js`, `stream-navigation.js`, `stream-hydrate.js`):**
   - Update page-seam fold merging (`stream-range-read.js:442-515`) so adjacent stubs (or a stub adjacent to a rendered fold) merge using stub `data-*` metadata when member `.wb-entry` nodes are not mounted, preserving merged counts, time spans, preview text, `data-items`, and split/range fetch descriptors (or keeping distinct expandable segments cleanly when combined count > 200).
   - Wire `details.wb-lfold[data-stub="1"]` toggle (`stream-events.js:206-212`) to fetch and mount member entries on first open (with loading indicator, error retry, and single-flight dedup); cap expand-all (`stream-events.js:199-202`) concurrency at `3` in flight.
   - Rekey system-fold toggle persistence (`stream-navigation.js:163,302-307`) by stable `data-key="system:<first_id>"` instead of member-ID lists, and cache expanded stub HTML in a bounded per-topic cache across snapshot restore (`stream-navigation.js:170,295-300`) so scroll position stays stable.
   - Update link/item jump materialization (`materialize()` in `stream-navigation.js:4-45,60-70`) and server-search palette landing (`seekPalette` in `stream-hydrate.js:563-581+`) to detect stubs matching a target entry seq (`data-first..data-last`) or settled item ID (`data-items`), fetch/expand that stub on demand, and scroll/highlight the target row.
   - Respect DOM bounds when expanding large stubs (200 entries inside one expanded fold remains bounded; document/test memory behavior under `residency-ledger.js`).
4. **Empirical 800-row cold & resident benchmark (`//go:build timing` or Go `Benchmark*`):**
   - Add a reproducible benchmark measuring `/range` 800-row scan & stub construction latency and allocations in BOTH:
     - **Resident mode** (entries already loaded in memory via `ensureFullLocked` / RAM slice path), and
     - **Cold SQLite mode** (fresh DB open reading `entries` rows from disk before full load).
   - Record measured numbers in `### Result` so any future decision on a derived stub projection store is grounded in real measurements.

**Verification:**
- `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Go unit & compat tests: `go test ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/frontendcontract/...` (covering 200-member stub cap, raw `eN` cursor continuity, `/range?fold=&through=` validation & error bounds, legacy no-range path preservation, seam merge, jump/search auto-expand, toggle rekeying, expand-all concurrency cap).
- Run the new 800-row cold & resident benchmark (`go test -bench=... -benchmem`) and record exact numbers in `### Result`.
- Targeted browser tests (`-tags browser -run`): `TestTopicRangeGapBrowser` + new stub expansion, link-jump into stub, server-search landing into stub, and snapshot-restore no-shift browser tests (record omitted unfiltered browser suites in Result).
