---
title: 화이트보드 토픽 카드 보이는 높이 기준 자동 접기 및 범위 지연 1건 스텁 로딩
related:
  261208-feat-whiteboard-log-auto-fold-and-reply-entry: Phase 1 reverses its Phase 2 Result (expanded-height window accounting, commit 1c0f359b31)
  261206-feat-whiteboard-units-first-tail-projection-and-range-history: both phases extend its /range paging, cursor and seam-merge contract; Phase 1 reverses its one-page-per-reveal decision (2624), and (2620) still stands
  261226-feat-wb-look-thread-rework: introduced the every-log/system fold runs (commit 0cbc03abad)
  261213-chore-wire-pure-node-dashboard-tests-into-verify: soft landing order; it rewires runners for the pure-Node suites this ticket edits
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e3ff2936a086945a
sage-review-design-reviewed: e3ff2936a086945a
promoted: 2026-12-28
completed: 2026-12-28
---

# Whiteboard Topic Card Visible-Height Auto-Fold and Lazy 1-Unit Range Fold Stubs

## Background

Topic cards on the whiteboard currently budget initial history loading (`WINDOW_PX = 1000`) by expanding every closed `details.wb-lfold` fold and charging its **expanded** `fullHeight` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-payload.js:74-135`, `stream-hydrate.js:131-295`). The normal path opens and re-shuts the live folds (`foldOpen`/`fullHeight`/`foldShut`); only the deferred rolling path measures a clone (`stageFillProbe`). That accounting was introduced on 2026-12-09 (`1c0f359b31`) when folds were sparse and narrow. After aggressive folding of routine logs, system events, and settled asks landed on 2026-12-26 (`0cbc03abad`), a dense collapsed fold that takes only ~30–40 px on screen can measure 1,700+ px expanded (1710.7 px versus 298.7 px collapsed in the `1c0f359b31` fixture) and consume the entire 1,000 px initial budget on a single collapsed row, leaving cards visibly clipped right above the fold.

A secondary bottleneck compounds this on the dashboard (`LazyHistory: true` in `internal/mcp/dashboard_page_board.go:279`): initial lazy range loading fetches at most one `RANGE_PAGE = 50` page (`stream-range-read.js:24,271-289`, `topic_range_route.go:72-81`), which can also collapse into a single ~35 px fold row without filling the viewport.

In addition, dense histories where dozens or hundreds of consecutive routine log/system entries fold together currently ship and render every folded member row over `/range` even though the user only sees one collapsed summary row until they open it.

This two-phase ticket fixes both layers in sequence:
- **Phase 1** switches initial/manual-load height accounting to **visible (collapsed) height** for closed `details.wb-lfold` rows with a bounded fetch/row ceiling so cards fill ~1,000 px of visible content predictably without runaway requests.
- **Phase 2** upgrades server-side `/range` history loading so collapsed fold runs are delivered as **1-unit lazy fold stubs** (capped at 200 members per stub) with on-demand expansion and full support for server search and link jumps, while keeping the `entries` SQLite schema untouched (T0 transparent) and adding an empirical 800-row cold/resident benchmark.

## Decisions

- **(9962) Visible-height 1,000 px budget with bounded ceiling (2026-12-28):** Count closed `details.wb-lfold` rows at their visible (collapsed) height—matching how collapsed panels are already measured—toward the `1000px` initial window (`WINDOW_PX`), guarded by a bounded request/logical-row ceiling so collapsed-heavy histories cannot trigger unbounded history fetches.
  - Supersedes: `1c0f359b31` and the "History window (2971), lead decision Option A" Result of `261208-feat-whiteboard-log-auto-fold-and-reply-entry`.
  - Rejected: Keeping expanded-height accounting on closed folds (`1c0f359b31` behavior) or switching to a pure fixed row count without viewport height awareness.
- **(9963) Initial and manual load cut only; no live re-cut (2026-12-28):** Keep auto-fold window budgeting strictly on initial load/bind, manual load-more, and restore; do not dynamically re-cut or evict already-open content while the user is browsing live updates.
  - Rejected: Live re-cutting of visible rows during active browsing.
- **(9964) Two-phase integrated delivery with range-only lazy 1-unit fold stubs (2026-12-28):** Combine Phase 1 (visible-height `1000px` accounting + bounded ceiling) and Phase 2 (range-only `/range` lazy 1-unit fold stubs, capped at 200 members per stub, with on-demand expansion) in one two-phase ticket. Keep live folds eager so the live `board-json` contract and latest-log highlight (`.wb-entry.agent.current`) stay unchanged. Accept that browser `Ctrl+F` and in-card find cannot match text inside unopened lazy stubs, while preserving server-side board search and link-jump auto-loading/materialization of the containing stub.
  - Rejected: Deferring lazy fold stubs to an unscheduled separate ticket, or making live folds lazy (which would churn `board-json` live diffing and `.wb-entry.agent.current` highlighting).
- **(9967) Keep `entries` SQLite schema untouched (T0) and benchmark 800-row cold/resident `/range` in Phase 2 (2026-12-28):** Do not add an entry-kind column or derived projection table to SQLite in this ticket. Active boards already hold resident entries in memory and slice `/range` from RAM (`board_db_seek.go:197-210`), a kind column alone cannot skip JSON decoding for fold-stub summaries (which require batch sequence, item ID, owner-answer text detection, preview, and timestamps), and avoiding schema backfills prevents corporate AV (AhnLab V3) migration I/O and keeps `schema_version` untouched (T0). Add an empirical 800-row cold and resident benchmark in Phase 2 so any future derived stub projection store is gated on measured evidence.
  - Rejected: Adding a SQLite `entries` kind column or derived stub projection table up front without bottleneck proof.
- **(9975) Standalone two-phase feature ticket placement and T0 compatibility (2026-12-28, confirmed `ok`):** Place this as a standalone two-phase feature ticket (`todo/` -> `ready/`), stem `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs`, Compatibility Tier **T0 Transparent** vs `v0.57.0`. Keep the `entries` SQLite schema untouched (`(9967)`) and record Compatibility Ledger Row `140` (or next free row at merge time) in `ai-docs/manuals/release-compatibility.md` for Phase 2 additive `/range` stub expansion params and stub HTML attributes. Local `develop` stays ff-only on Office PC; draft/promote on an `impl/` branch.
- **(9976) Phase 1 bounded ceiling and initial dashboard lazy-history fetch (2026-12-28, confirmed `ok`):** Allow initial/manual `fillBatch` / `rangeAuto` to fetch up to **4 consecutive `/range` pages** (default `RANGE_PAGE = 50` raw entries per page, max 200 raw entries total, honoring the existing restore clamp `50..200` and `80`-row residency ledger cap) while charging closed `details.wb-lfold` at collapsed visible height toward `WINDOW_PX = 1000`. A hard 4-page / 200-entry ceiling guarantees bounded network/DOM cost even on 100% collapsed histories while letting typical dense-fold topics reach ~1,000 px of visible content in Phase 1 before Phase 2 stubs land.
  - Supersedes (confirmed `(9991)=a`, 2026-12-28): `(2624)` of `261206-feat-whiteboard-units-first-tail-projection-and-range-history` and commit `37699a7c20`, which chose one page per reveal and rejected looping pages until the window is covered. Dense folds break their premise that 50 rows exceed `WINDOW_PX`, and the 4-page ceiling replaces the unbounded loop they rejected.
  - Still stands: `(2620)` - no automatic full-topic fetch, and `limit` is at most 200 per request.
  - Rejected: Keeping the dashboard initial lazy load capped at a single `50`-entry page (which can collapse into one ~35 px row and still leave cards visually empty).
- **(9977) Phase 2 `/range` stub expansion contract and client state (2026-12-28, confirmed `ok`):** Add additive `/range` query parameters `?fold=<first_entry_id>&through=<last_entry_id>` (validated as a dedicated branch before the legacy no-range fallback in `topic_range_route.go:46-58` and paired with explicit range mode so older binaries cannot silently misroute), emit stable stub metadata attributes (`data-key="system:<first_id>"`, `data-first`, `data-last`, `data-count`, `data-log-count`, `data-from`, `data-to`, `data-preview`, `data-items`) for client-side seam merging and `materialize()`/`seekPalette` jump lookup, rekey system-fold open/close state from member-ID sets to `data-key`, cap concurrent expand-all stub fetches at `3` in flight, and retain expanded stub DOM/HTML in a bounded per-topic cache across snapshot restore to prevent scroll jump.
  - Rejected: Fetching stub members one-by-one via the existing `entry=` endpoint (which would fire up to 200 serial/parallel HTTP requests for a single 200-entry stub).
- **(9978) Promote immediately to `ready/` and hand off for execution (2026-12-28, confirmed `a`):** Promote `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs` immediately to `ready/` locally on Office PC (Sage design + completeness gate), then hand off to Home Mac for `v0.57.2+` execution.
  - Rejected: Keeping the ticket in `todo/` backlog (`b`).
- **(9987) Units of the `(9976)` ceiling (2026-12-28, technical, auto-confirmed at grounding):** `/range` `limit` caps renderable entries, not raw entries (`topic_range_route.go:12-20`), so the ceiling is 4 pages and 200 **renderable** entries per automatic fill or explicit click. Each request stays bounded by the 800-raw-row scan budget. In Phase 2 the same 4-page / 200 ceiling counts logical units (a stub is one unit). The 80-row residency cap is a post-insert eviction cap per topic, not a fetch stop.
  - Rejected: Counting raw rows toward the 200 - hidden records would consume the ceiling without showing anything.
- **(9988) Positive fold-response marker (2026-12-28, technical, auto-confirmed at grounding):** `v0.57.0` ignores unknown query parameters and answers `200`, so parameters alone cannot detect an older binary. An expansion request also carries `before=<last seq + 1>&limit=200`, which makes an older binary return at most one bounded page instead of the full legacy topic. The new handler echoes the expanded bounds in an additive JSON field, and the client mounts members only when that field matches the requested `fold`/`through` pair; otherwise that segment shows its error/retry state.
  - Rejected: Relying on HTTP status or parameter pairing alone - an older binary returns a successful ordinary page.
- **(9989) Range-overlap match for system-fold state (2026-12-28, technical, auto-confirmed at grounding; match rule corrected in design review):** `system:<first_id>` changes when an older page merges into a fold (`rangeMerge`) or a fold is cut (`rangeCut`). The `(9977)` rekey therefore stores the `data-key` plus the first and last entry seq, and restore falls back from an exact key to every fold whose range overlaps the saved range. When several saved folds overlap one fold, the oldest wins, as today. Eager live folds carry no `data-first`/`data-last`, so their range comes from the mounted members.
  - Rejected: Matching only the saved first seq - it loses state when the older end is cut off or one fold returns as several stubs, where any surviving member restores it today.
  - Rejected: Exact `data-key` equality only - state would be lost after every seam merge, which the current member-ID match survives.
- **(9990) Client opt-in for stubs (2026-12-28, technical, auto-confirmed at grounding):** The server emits stubs only when a `/range` request carries an additive opt-in parameter; without it the response stays eager and byte-identical. A board page loaded before a daemon update otherwise receives stubs it cannot expand, and its seam merge writes a zero count.
  - Rejected: Unconditional stub emission - it breaks already-open pages and the T0 claim.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` — Compatibility Tier **T0 Transparent** vs `v0.57.0`:
  - Zero SQLite schema or `schema_version` changes (`board_db.go:168-222`).
  - Phase 2's `/range` stub expansion query contract and stub HTML attributes are purely additive. Older daemons take the legacy full-topic path when `before`, `after` and `limit` are all absent (`topic_range_route.go:46-55`) and ignore unknown parameters, so expansion requests follow `(9988)` and stub emission follows `(9990)`.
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

## Prior Decisions

- 0cbc03abad (2026-12-26, commit): "(8405) folds the Current latest log and ask-time lines, so keptLogs/streamFacts.LatestLogs (latest-three logs) are removed." — bearing: supports
- 261216-feat-daemon-whiteboard-json-search-api (2026-12-16, Decisions): "(5004) Prefer lightweight range/chunk reads. Allow one full owning-topic fallback only after an explicit click on an off-screen historical search hit" — bearing: constrains
- 261212-bug-whiteboard-scroll-and-switch-layout-batching (2026-12-12, Decisions): "Bound history backfill measurement incrementally from the tail up to `WINDOW_PX` in `stream-navigation.js` `fill()`" — bearing: constrains
- 37699a7c20 (2026-12-07, commit): "Rejected: looping pages until the window is covered (unbounded per reveal)." — bearing: contradiction-candidate
- 261206-feat-whiteboard-units-first-tail-projection-and-range-history (2026-12-07, Decisions): "`(2624)` One bounded page per reveal over repeated pages until `WINDOW_PX` is covered" — bearing: contradiction-candidate
- 1c0f359b31 (2026-12-09, commit): "Rejected: counting collapsed height (window would pull in far more rows, change gap/lazy-fetch behavior and break the 1000px contract)." — bearing: contradiction-candidate
- 261208-feat-whiteboard-log-auto-fold-and-reply-entry (2026-12-09, Result): "a closed fold counts at its expanded height, measured synchronously inside the existing single read phase" — bearing: contradiction-candidate
- 645feb5bdd (2026-12-07, commit): "strict bounded raw pages take priority over atomic system runs." — bearing: constrains
- 0c324a1f11 (2026-12-07, commit): "SSR rows and other gaps' rows never merge because the server never folds across a gap edge." — bearing: constrains
- 0321a4922c (2026-12-07, commit): "Retain the complete trimmed raw span, including hidden records, in projection entries and derive cursors, Remaining, and atStart from that span." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/assets/stream-*.js, wswhiteboard/range_rows.go, wswhiteboard/assets/page-fold.tmpl, wsdashboard/topic_range_route.go, mcp/dashboard_topic_scoped.go, release-compatibility.md |
| scope.surface | cross-module | GET /range query and JSON contract spans wswhiteboard, wsdashboard and mcp (TopicRangeSource.ReadTopicRange) |
| scope.new_public_symbol | yes | additive fold, through and stub opt-in query parameters plus the exported fields that carry them (TopicRangeQuery) |
| scope.new_type_contract | yes | fold marker field on TopicRange JSON and the stub data-* attribute set (Phase 2) |
| scope.test_surface | new-files | new stub browser tests and 800-row Benchmark; existing fold and range suites also change |
| complexity.reuse_points | confirmed | readyHeight, rangeAuto after callback, rangeRead and entryRead single-flight, createByteCache, BoardDB.TopicEntryRange, node-fold template |
| complexity.side_effect_risk | high | every reader of fold member nodes (dedupe, restore, spacer, hold, jump, palette) sees zero members under a stub |
| risk.correctness | high | cursor continuity, seam merge metadata and per-binding ceiling must hold across paging, eviction and restore |
| risk.fit | moderate | reverses the 1c0f359b31 height contract and changes the TopicRange page cut from renderable entries to logical units |
| risk.test | high | several browser and Node suites pin expanded height and a single 50-entry page; new browser flows needed |
| risk.security_or_contract | moderate | additive query on an authenticated GET route with span validation; must stay T0 against v0.57.0 and already-open pages |

## Phases

### Phase 1: Visible-height 1,000 px auto-fold budget and bounded initial range ceiling

**Goal:** Measure closed `details.wb-lfold` rows by their visible (collapsed) height during initial/manual fill and lift the dashboard's single-page 50-entry initial stall with a bounded multi-page ceiling, updating pinned expanded-height tests to the new visible-height contract.

**Scope & Contract:**
1. **Visible-height measurement (`agents-plugin-tool/internal/wswhiteboard/assets/stream-payload.js`, `stream-hydrate.js`):**
   - Stop opening closed `details.wb-lfold` elements when computing window heights, in all three measuring paths: `fillBatch` and `progressBatch` (`stream-hydrate.js:239-246`, `stream-payload.js:279-289`, which open live folds) and the rolling clone path `stageFillProbe`/`readRollingFill` (`stream-hydrate.js:131-203`). Retire `foldOpen`/`foldShut` and the expanded-height cache if nothing else uses them.
   - Measure closed `details.wb-lfold` rows using their collapsed height (consistent with collapsed panels), while still measuring explicitly opened folds at their open height.
   - Preserve initial/manual/restore-only evaluation (`(9963)`) — already-bound hosts do not re-cut live rows (`stream-navigation-init.js:5-9`); `ResizeObserver` continues invalidating cached heights only.
2. **Bounded ceiling for initial/manual range fill (`stream-range-read.js`, `stream-range.js`, `stream-hydrate.js`, `stream-navigation-init.js`; `LazyHistory: true` in `dashboard_page_board.go` stays unchanged):**
   - Lift the single-page (`1 x 50`) initial lazy-history cap (`stream-range-read.js:24,271-289`) to a bounded multi-page fill up to the settled Phase 1 ceiling (per `(9976)`/`(9987)`: max 4 pages / 200 renderable entries, stopping early as soon as visible accumulated height reaches `WINDOW_PX = 1000`, history exhausts, or `autoHistory()` refuses on its connected-node budget).
   - The one-page latch is `_wbRangeAuto` / `_wbRangeSettled` (`stream-range-read.js:209,271-288`, `stream-navigation-init.js:11-14`; `_wbRangeSettled` is carried across virtualization by `dashboard-board-virtual.js:334` and `dashboard-board-virtual-reconcile.js:153`). The ceiling must stay per binding, so re-init or virtualization never restarts it.
   - Explicit load-more on a lazy gap is a separate path today: `rangeLoad` -> `rangePage(..., RANGE_PAGE, explicit)` (`stream-range-read.js:153-155`) fetches one page per click, is not height-gated, and re-asks once only when a page added no rows (`:233-243`). Bring it under the same height target and ceiling per `(9976)`: each click loads at least one page even when the card already exceeds `WINDOW_PX`, continues until that click has added 1,000 px of visible height, and has its own 4-page / 200-entry budget. A click neither consumes nor resets the automatic-fill latch.
   - Snapshot restore (`rangeRestore`) stays one request clamped to `50..200`.
   - Keep `board-json` patching (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json-apply.js:272-294`), off-screen eviction (`stream.js:205-399`, `stream-hold.js:3-9`), and the `residency-ledger.js` per-topic cap (`whiteboardRows = 80` mounted rows, evicted after insert) intact.
3. **Update pinned expanded-height tests & add regression coverage:**
   - Update existing tests that explicitly pinned the 2026-12-09 expanded-height accounting:
     - `TestHistoryFoldBarBrowser` (`history-fold-bar.cjs:141,268-291`)
     - `TestHistoryInitialWindowBrowser` (`history-initial-window.cjs:7-19,32,54`)
     - `TestHistoryFoldRuleBrowser` (`history-fold-rule.cjs:15-34`)
     - `TestFrontendLoafPhase2Contracts` (`agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase2-contracts-3.cjs:111-130`, sums `_wbFullH` to 1000)
     - `TestTopicRangeGapBrowser` (`topic-range-regressions.browser.cjs:167-190` where a closed fold with `full >= 1000` previously suppressed `/range` fetches)
   - Update tests that pin the single initial 50-entry page: `TestDashboardHistoryWaterfallBrowser` (`agents-plugin-tool/internal/mcp/testdata/history-waterfall.browser.cjs:150` one fill page per reveal, `:234` one page per explicit click; the new bound is at most 4 pages and 200 renderable entries per binding or click, while the one-restore-page assertion at `:293` stays), `TestFrontendHistoryBoundedContracts` (`frontend-history-bounded.test.js:52,78-92,118`), `frontend-history-gap-click.test.js:54`, `topic-range-regressions.browser.cjs:130-145`, `testdata/stream-hydrate.test.cjs:363-419`, `history_range_click.test.cjs:232,700,762,829`. The `50..200` restore clamp pin (`frontend-history-bounded.test.js:62`) stays.
   - Keep green without a contract change: `TestHistoryLoadAnchorBrowser`, `TestHistoryAutoFoldBrowser` and the window tests in `stream_script_test.go` (`:9,104-132,208`); none of them pins expanded fold height.
   - Add targeted regression tests proving: (a) a topic whose latest 50+ routine logs collapse into a ~35 px closed fold continues fetching up to `1000px` visible height or the bounded ceiling; (b) a 100% collapsed 500-entry topic stops cleanly at the ceiling without runaway requests; (c) live updates never re-cut an already-bound topic card.

**Verification** (run `node`, `npm` and `go` commands from `agents-plugin-tool/`; run `python3` from the repository root):
- `node frontend/build.mjs --install` and `npm run --prefix frontend verify`
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Go unit & Node script tests: `go test ./internal/wswhiteboard/... ./internal/frontendcontract/...` and `go test ./internal/wsdashboard -run 'TestFrontendHistoryBoundedContracts|TestFrontendLoafPhase2Contracts'`
- Targeted browser tests (`-tags browser -run` per fast-verify policy): `TestHistoryFoldBarBrowser|TestHistoryInitialWindowBrowser|TestHistoryFoldRuleBrowser|TestHistoryLoadAnchorBrowser|TestHistoryAutoFoldBrowser` in `./internal/wswhiteboard` , `TestTopicRangeGapBrowser` in `./internal/wsdashboard`, and `TestDashboardHistoryWaterfallBrowser` in `./internal/mcp` (record omitted unfiltered browser suites in Result).

### Result (fc066f5eef) - 2026-12-28

- Initial and manual history fills now count the visible height of closed folds. Open folds contribute their current height. Each binding or click stops at 1,000 px, exhaustion, residency pressure or four 50-unit pages. A click always starts with one page and preserves the reading position. Restore still makes at most one request clamped to 50..200. Live updates leave the window intact.
- On `wsl-build`, the frontend build, `npm run --prefix frontend verify`, package asset generation and `--check`, whiteboard and frontend contract suites, bounded history and LoAF contracts, wait ratchets and Windows static guards passed. Chromium passed FoldBar, InitialWindow, FoldRule, LoadAnchor, AutoFold, RangeStickyFocus, TopicRangeGap and DashboardHistoryWaterfall. Removed 11 stale JS wait baseline rows and added none.
- Enlarged the AutoFold fixture to leave two windows of visible content after the height change. Kept the anchor and reload checks. Used targeted browser runs as planned. Both phases share the final review and verification below.

### Phase 2: Range-only lazy 1-unit fold stubs, on-demand expansion, and 800-row benchmark

**Depends on:** Phase 1 (visible-height accounting and the multi-page ceiling).

**Goal:** Deliver collapsed fold runs inside `/range` responses as 1-unit lazy stubs (up to 200 members per stub) with on-demand expansion, full jump/search auto-loading, T0 compatibility, and an empirical 800-row cold/resident benchmark.

**Scope & Contract:**
1. **Server-side 1-unit fold stub emission in `/range` (`agents-plugin-tool/internal/wswhiteboard/range_rows.go`, `range_summary.go`, `stream_render.go`, `assets/page-fold.tmpl`):**
   - Keep live initial topic HTML and `board-json` folds eager (`board_nodes.go:188-191`, `frontend/.../board-json/state.ts:36-41`) so live updates and `.wb-entry.agent.current` highlighting (`stream-events.js:84`) are unaffected.
   - Emit stubs only for opted-in range requests per `(9990)`. Live and range rendering share `node-row`/`node-fold` (`page.tmpl:59-61`, `page-fold.tmpl:6`), so the switch must be range-only.
   - Inside `/range` paging (`range_rows.go`), collapse eligible consecutive fold runs (`foldEligible` in `stream_view.go:124-133`, `timeline_view.go:487-500`) into **1 logical renderable unit** per stub, capped at **200 member entries per stub** (within existing `rangeScanBudget = 800` raw rows, yielding up to ~4 full stubs per scan). `TopicRange` cuts pages at the limit-th renderable entry today (`range_rows.go:76-90,105-113`), so counting a stub as one unit changes the page cut; folds stay page-local and the client still merges page seams.
   - Emit lightweight stub `details.wb-lfold` markup carrying summary label/count/preview (preserving 120-rune preview cap in `stream_render.go:47-86`) and structured attributes (`data-stub="1"`, the already emitted `data-key="system:<first_id>"`, `data-first`, `data-last`, `data-count`, `data-log-count`, `data-from`, `data-to`, `data-preview`, `data-items` listing settled `item-N` IDs inside the stub; one event can settle several items, and eventless converted items stay unfolded rows) without rendering member entry bodies into the `/range` HTML payload.
   - Attribute formats: `data-first`/`data-last` are `eN` entry IDs, `data-count` is all members, `data-log-count` is only `IsLog()` members, `data-from`/`data-to` use the same value format as the row's existing `data-from`/`data-to`, and `data-items` is a space-separated list of `item-N` IDs.
   - Preserve exact raw `eN` cursor continuity (`FirstSeq`/`LastSeq` in `range_rows.go:117-133`) across stubbed pages.
2. **Additive stub expansion endpoint (`agents-plugin-tool/internal/wsdashboard/topic_range_route.go`, `internal/wswhiteboard/entry_body.go` or sibling helper):**
   - Add an additive `/range` expansion path (`?fold=<first_entry_id>&through=<last_entry_id>`, guarded cleanly before the legacy no-range fragment path at `topic_range_route.go:46-58`, rejecting invalid/unbounded spans > 200 entries, counted as rendered fold members of that topic) returning the rendered member entry rows for that stub range, with the `(9988)` request pairing and response marker. The existing `entry=` endpoint returns panel bodies only and cannot serve members; reuse `BoardDB.TopicEntryRange` (`board_db_seek.go:179-186`).
   - Never bound the span by sequence distance: `eN` numbers are allocated board-wide (`entries.go:134-137`), so a small stub can span far more than 200 numbers. `TopicEntryRange` takes a raw-row limit and hidden records can sit between members, so bound the raw read by `rangeScanBudget`, not 200, and fail the request rather than return a partial stub.
   - Carry the opt-in, the expansion bounds and the marker through `ReadTopicRange` and the range memo key in `agents-plugin-tool/internal/mcp/dashboard_topic_scoped.go:16-65`, so eager, stub and expansion answers never share a cache entry.
   - Wire names: the opt-in parameter of `(9990)` is `stubs=1`; the marker of `(9988)` is the JSON field `fold: {"first": "eN", "last": "eN"}`, omitted on every other response.
   - Keep `entries` SQLite schema untouched (`schema_version` unchanged, zero new tables/columns per `(9967)=a`).
   - Record the T0 Compatibility Ledger entry in `ai-docs/manuals/release-compatibility.md` (reserved Row `140` or next free row at merge time).
3. **Client-side seam merging, on-demand expansion, jumps, search, and restore (`stream-range-read.js`, `stream-range.js`, `stream-events.js`, `stream-navigation.js`, `stream-navigation-init.js`, `stream-hydrate.js`, `stream-hold.js`, `stream.js`):**
   - Update page-seam fold merging (`stream-range-read.js:437-517`; callers `rangeCut`, `rangeFillGap`, `pageInsert`, `seekCut`, `seekSplit` in `stream-range.js` and `stream-hydrate.js:345-350`) so adjacent stubs (or a stub adjacent to a rendered fold) merge using stub `data-*` metadata when member `.wb-entry` nodes are not mounted, preserving merged counts, time spans, preview text, `data-items`, and split/range fetch descriptors (or keeping distinct expandable segments cleanly when combined count > 200). A merged stub keeps each original `fold`/`through` pair as its own segment and fetches the segments separately, because one merged span can exceed the 800-raw-row bound and would then fail on every retry.
   - Teach every reader of fold member `.wb-entry` nodes to use stub metadata: dedupe and row ids (`rangeRows`, `rangeCut`), the restore missing count (`rangeRestore`, `stream-range-read.js:296-299`), snapshot `capture`/`restoreRows` (`stream-navigation.js:162-163,198`), target lookup (`find`, `stream.js:22-29`), spacer records (`makeSpacer`, `stream-navigation-init.js:350-351`), holds (`holdRow`/`heldCopy`) and the system count (`wbFold.sys`, `stream-events.js:182`).
   - Wire `details.wb-lfold[data-stub="1"]` toggle (`stream-events.js:206-212`) to fetch and mount member entries on first open (with loading indicator, error retry, and single-flight dedup); cap expand-all (`stream-events.js:199-202`) concurrency at `3` in flight.
   - Fold open/close state is saved twice today: by `data-key` (`folds`) and by member ID (`systems`), where any surviving member restores it. `systems` is also the only carrier of the `wb-show-sys` toggle. Rekey that system-fold toggle persistence (`stream-navigation.js:163,301-308`) by `data-key="system:<first_id>"` with the `(9989)` range-overlap fallback instead of member-ID lists, apply the same fallback to `folds` open/close state, and cache expanded stub HTML in a bounded per-topic cache across snapshot restore (`stream-navigation.js:170,294-299`) so scroll position stays stable.
   - Update link/item jump materialization (`materialize()`/`loadTarget()` in `stream-navigation.js:4-47,60-86`; `materialize()` itself fetches nothing today) and server-search palette landing (`seekPalette` in `stream-hydrate.js:581-640`, which needs a lazy gap around the seq, and `seekCut` in `stream-range.js`, which needs a mounted `[id=eN]`) to detect stubs matching a target entry seq (`data-first..data-last`) or settled item ID (`data-items`), fetch/expand that stub on demand, and scroll/highlight the target row.
   - Respect DOM bounds when expanding large stubs: the per-topic cap counts `.timeline-row` nodes, so an expanded fold is one row, its up to 200 members stay mounted together, and it is evicted only as a whole row. Document/test memory behavior under `residency-ledger.js`, including its connected-node budget.
4. **Empirical 800-row cold & resident benchmark (Go `Benchmark*` in `internal/wswhiteboard`, as in `state_clone_bench_test.go`; `//go:build timing` only if a test asserts elapsed time):**
   - Add a reproducible benchmark measuring `/range` 800-row scan & stub construction latency and allocations in BOTH:
     - **Resident mode** (entries already loaded in memory via `ensureFullLocked` / RAM slice path), and
     - **Cold SQLite mode** (fresh DB open reading `entries` rows from disk before full load).
   - Record measured numbers in `### Result` so any future decision on a derived stub projection store is grounded in real measurements.

**Verification** (same working directories as Phase 1):
- `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Go unit & compat tests: `go test ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/frontendcontract/...` and `go test ./internal/mcp -run 'TestDashboardTopic'` (covering eager/stub/expansion cache separation, fold state restore after the older end is cut and after one fold returns as several stubs, separate segment fetches for a merged stub, 200-member stub cap, raw `eN` cursor continuity, `/range?fold=&through=` validation & error bounds, a full 200-member stub with interleaved topics and hidden records, the `(9988)` marker and its absence, byte-identical eager responses without the `(9990)` opt-in, legacy no-range path preservation, seam merge, jump/search auto-expand, toggle rekeying, expand-all concurrency cap).
- Run the new 800-row cold & resident benchmark (`go test -bench=... -benchmem`) and record exact numbers in `### Result`.
- Targeted browser tests (`-tags browser -run`): `TestTopicRangeGapBrowser`, `TestDashboardHistoryWaterfallBrowser` in `./internal/mcp` + new stub expansion, link-jump into stub, server-search landing into stub, and snapshot-restore no-shift browser tests (record omitted unfiltered browser suites in Result).

### Result (f96d86f5ea) - 2026-12-28

- Opted-in `/range` pages count a run of up to 200 members as one unit within the 800-raw-row scan limit. Live rows and non-opted-in pages stay eager. Expansion verifies the returned bounds, board incarnation and exact membership before insertion. Sparse entry and item metadata allow cuts and jumps across page seams. Merged segments keep their original fetch bounds.
- At most three expansion requests run at once. An open stub whose topic hash or history image stamp changes during a queued or active read now offers Retry and rejects the stale response. Restored disclosures use overlapping ranges and cached members. The cache holds at most 1,600 members and 2 MiB per topic, with 32 topics and 8 MiB overall under the ledger. An expanded fold remains one row and leaves as a unit. Heavy explicit expansion can pause automatic fills at the connected-node ceiling.
- T0 transparent against `v0.57.0`. No SQLite or live board JSON schema changes. Recorded ledger row 141 (next 142) after the lead reassigned 139 and 140. Kept the status styles dashboard-only to preserve the frame hash. Local find cannot match unloaded text. Server search and entry or item links materialize the target.
- `go test -run '^$' -bench '^BenchmarkTopicRangeFold800$' -benchmem -count=3 ./internal/wswhiteboard` on nonexclusive `wsl-build` (Linux/amd64, AMD Ryzen 7 9800X3D, Go 1.23.12) measured reading 800 rows and rendering four 200-member stubs. Column medians for cold SQLite were 9,806,211 ns/op, 21,496,836 B/op and 58,083 allocs/op. Resident medians were 3,317,193 ns/op, 17,858,664 B/op and 13,814 allocs/op. Cold reopens the DB per iteration. Open, snapshot, close and validation are outside the timer. The OS file cache may be warm.
- On `wsl-build`, 29 dashboard topic checks and two targeted race checks for memo and in-flight separation passed. The combined Go run passed whiteboard and frontend contracts but exited 1 after the companion directory update timed out at `wsdashboard/companion_remote_test.go:150`. This was the only failure. That untouched path calls `refreshCompanion` and does not read topic ranges. It passed 3/3 isolated. Of 17 skips, the tracker fixture passed separately after syncing the mockup.
- After repair, `wsl-build` passed the 107-bundle build, package assets `--check`, frontend verify (8,794 passed, five skipped for dwebp or optional Chromium), 125 static and parity checks including all four named guards and the unchanged board JSON golden, whiteboard (3,700 passed including subtests, six optional historical or fixture skips), and 27 targeted browser and contract checks including fold retry, jump, restore, budget, gap, palette and waterfall. Node history passed 63/63. Zero test warnings. The job reported two existing bundle size flags and one SSH transport warning. Unfiltered browser and race suites were outside the targeted plan.
- Full review covered `47efe3cb910b..c105da795f` and a second round checked the two-file retry repair through `f96d86f5ea`. Independent correctness, fit, test and performance reviewers recorded clean receipts. Minor limits include a palette seek that may need repeating after a concurrent topic change, and cache pressure when many folds are expanded together.
