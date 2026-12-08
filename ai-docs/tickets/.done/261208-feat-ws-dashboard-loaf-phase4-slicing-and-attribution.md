---
title: "대시보드 LoAF Phase 4: 화이트보드 하이드레이션·닫힌 토픽 분할 및 경량 어트리뷰션"
related:
  261203-feat-ws-dashboard-loaf-phase3-board-swap-slicing: prior Phase 3 board swap and history geometry slicing (done)
  261205-feat-scenery-persistent-cache-and-json-loaf-slicing: prior Scenery cache and Response.json.then burst slicing (done)
  261207-bug-whiteboard-history-gap-load-more-unresponsive: prior range-gap and pending-op release fixes (done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8d92820541e3ee5f
sage-review-completeness-reviewed: 8d92820541e3ee5f
completed: 2026-12-08
---

# Dashboard LoAF Phase 4: Whiteboard History/Closed-Topic Slicing and Lightweight Boot/Input Attribution

## Background

Following Phase 3 (`261203-feat-ws-dashboard-loaf-phase3-board-swap-slicing`) and the Scenery/JSON LoAF slicing (`261205-feat-scenery-persistent-cache-and-json-loaf-slicing`), live `wsdashboard.jank.v1` captures and source inspection identified three remaining client-side LoAF and attribution gaps:

1. **#1 Whiteboard `op.loaded` multi-round drain, synchronous single-topic hydration, and unlabeled `scheduleSlice` frames:**
   - In `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L190-L250`, `progressBatch(items)` runs a synchronous `while (active.length)` loop; whenever `op.loaded` is true (`#L227`, `#L233`), it returns `true` and drains all remaining `WINDOW_PX` rounds in the same frame instead of yielding via `nextSlice` + `scheduleSlice`.
   - In `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L518-L613`, `hydrateOne(root, t, getDetachedRoots)` (`#L528-L548`) parses `parsed.innerHTML = t.html` and inserts every deferred template, section, and detached root synchronously per slice; when `opt.immediate` is set (`#L586-L593`), `enqueueHydrate` chains all topics in synchronous microtasks. `runHydrateSlice` calls `scheduleSlice(runHydrateSlice)` (`#L577`) without passing a work label.
   - In `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L589-L643`, `scheduleSlice(fn, opt)` preserves paused work in `pausedSlices` (`#L603`, `#L610`) and re-enqueues them in `flushPausedSlices()` (`#L638-L643`), but accepts no `opt.label` and emits no internal `WsJank` attribution breadcrumb.
   - File-size headroom: `stream.js` is `40,056` bytes (`904` bytes below the `40,960`-byte soft limit) and `stream-navigation.js` is `38,551` bytes (`2,409` bytes below).

2. **#3 Closed-topic synchronous batch installation and unscoped decoration:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js#L766-L808`, `loadClosed(btn)` installs an entire `/s/<rid>/closed?from=<n>` page in one synchronous pass: parses `frag(res.html || "")` (`#L774`), caches/clones non-present `section.topic[data-topic]` elements into `boardPaged` (`#L782-L790`), replaces `btn` (`#L792`), and synchronously executes `watchBoard(page)`, `bandBoard(page)`, unscoped `WsCards.decorate()` (`#L795`, walking all `[board, galEl, cvPages]` at `agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L96-L105`), `restoreOpen(page)`, `wbBindBoard(page)`, unscoped `bindCapsuleNotes()` (`#L798`), `wbAgo(page)`, `mermaid(page)`, `math(page)`, `kept.h.apply()`, `WsBoardAnchor.settle()`, `boardDialSync()`, and `syncWbUpdateItems()`.
   - Existing helpers already support scoped work: `WsCards.decorate(scope)` (`agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L72-L95`) decorates only `scope` when passed an element node, `bindCapsuleNotes(scope)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-pickers.js#L470-L473`) accepts `scope`, `bandBoard(root)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L210-L215`) operates on `root`, and `boardKeep()` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js#L236-L259`) already excludes `#bcol` (`#L252`) and non-current main-board cards (`#L248`).
   - File-size headroom: `dashboard-conv-navigation.js` is `40,713` bytes (`247` bytes below the `40,960`-byte soft limit).

3. **#2 Initial boot and `DIV.oninput` target lightweight attribution + `dashboard-jank.js` invariants:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js#L5-L14,L78`, `bootSession()` wraps `bootPanes`, `bootBoard`, `bootComposer`, `bootFormat`, and `bootScroll` in `step(...)`, but the initial board mount (`mountBoardFiles()` + `mountBoardCards()` at `#L7-L14`) and the initial `bootSession()` call (`#L78`) have no `WsJank` internal span (unlike `applySwapContent` in `dashboard-session-swap.js#L191`).
   - Contenteditable `DIV.oninput` paths (`capsules.js#L626`, `md-editor.js#L720-L723`, `dashboard-composer-keyboard.js#L63`, `dashboard-composer-exec.js#L186,L1164`, `ws-input.js#L800`, `board-popup-composer.js#L858`) lack structural target attribution (`tag`, `id`, `class`), making `DIV.oninput` minor frames opaque in `wsdashboard.jank.v1` exports.
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank.js`:
     - `begin()`, `span()`, `crumb()`, and `stage()` (`#L361-L412`) allocate token/metadata/closure objects even after `stop()` sets `started = false` (`#L1008-L1015`).
     - `retainMinorDetails(rec)` (`#L765-L770`) returns early on `#L766` when `!rec.crumbs || !rec.crumbs.length`, dropping minor-LoAF target samples from `minorLoaf.recent` (`#L929-L931`) whenever no breadcrumbs overlap the frame.

## Decisions

1. **Main `jank-trace-261208` `(2883)=a` — Scope and priority order (#1 -> #3 -> #2, excluding `command-modal.ts`):**
   - **#1 (Whiteboard history/hydration slicing + `scheduleSlice` labels):** Budget `op.loaded` multi-round fill and topic hydration across frames while preserving paused queue semantics and attaching `opt.label` internal spans.
   - **#3 (Closed-topic batch installation + scoped decoration):** Slice closed-topic installation into bounded batches and scope `WsCards.decorate(scope)`, `bindCapsuleNotes(scope)`, and `bandBoard(root)` while keeping `boardKeep()` `#bcol` exclusion and running post-load topic-count/unheld-ask/anchor/dial sync once after the final batch.
   - **#2 (Initial boot & `DIV.oninput` target attribution):** Wrap initial board mount (`dashboard-lifecycle.js`) in internal `WsJank` spans and attribute non-command-modal `DIV.oninput` targets. **Explicit exclusion:** do NOT touch the command-modal `DIV.oninput` search debounce or span path currently being implemented by Main on `impl/develop/command-modal-debounce-span` (`agents-plugin-tool/frontend/src/command-modal.ts` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js`).

2. **Main `jank-trace-261208` `(2884)=ok` — Strictly T0 client-only slicing first:**
   - Keep this ticket strictly client-only (`T0`). Do NOT change server-side single-topic `parsed.innerHTML = t.html` payloads, `/s/<rid>/closed` JSON envelopes, or whiteboard SQLite/projection schemas; any server-side split-payload work is deferred to a separate follow-up only if post-landing LoAF measurements require it.

3. **Main `jank-trace-261208` `(2885)=ok` — Cohesive helper extraction obeying `frontend-typescript.md` and the 40 KiB cap:**
   - **Verified `ai-docs/manuals/frontend-typescript.md` rule (`#L9-L17`):** New independent modules and new pure frontend logic are authored in TypeScript (`ESM`, `strict: true`) under `agents-plugin-tool/frontend/src/` and compiled to `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs`, whereas **existing `.js` assets ("the classic-script fragments the dashboard and whiteboard concatenate, and their `vm` tests") are explicitly excluded and MUST NOT be converted as a side effect of another change**.
   - **Whiteboard placement (`agents-plugin-tool/internal/wswhiteboard/`):** `stream.js` (`40,056 B`) is part of `pageStreamFiles` (`wswhiteboard/render_assets.go#L43-L51`, verified by `wswhiteboard/asset_source_test.go#L36-L53,L78`), and standalone `go test ./internal/wswhiteboard` runs without linking `wsdashboard` (`render_assets.go#L178`). Extract resumable `op.loaded` and hydration slicing helpers into a new classic fragment `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js`, registered in `pageStreamFiles` (`wswhiteboard/render_assets.go#L43-L51`) and `wswhiteboard/asset_source_test.go#L78`.
   - **Dashboard placement (`agents-plugin-tool/internal/wsdashboard/`):** `dashboard-conv-navigation.js` (`40,713 B`) is part of `dashboardScriptFiles` (`wsdashboard/pages.go#L32-L67`, assembled without separators inside the single dashboard IIFE by `assembleDashboardScripts` at `pages.go#L744` and `pages_script_map.go#L154-L157`, which uses raw `read` rather than `readWithWordNavFor`, and verified by `wsdashboard/asset_source_test.go#L46`). Because closed-topic installation directly invokes closure-private helpers (`frag`, `boardTopicPresent`, `boardPaged`, `watchBoard`, `bandBoard`, `restoreOpen`, `boardKeep`, `mermaid`, `math`, `boardDialSync`, `syncWbUpdateItems`), extract it into a sibling classic fragment `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-closed.js` registered next to `dashboard-conv-navigation.js` in `dashboardScriptFiles` (`wsdashboard/pages.go#L66`) and `wsdashboard/asset_source_test.go#L46` (following the `dashboard-scenery-manager.js` precedent from `261205`), keeping every touched classic fragment under `40,960` bytes and compatible with clean checkouts that have not run the frontend TS build. Export `countTopics` on `window.WsCards` (`cards-mount.js#L471`, already defined in `cards-toolbar.js#L526`) so post-batch closed-topic updates can refresh topic counts once without an unscoped `WsCards.decorate()` walk.

4. **Main `jank-trace-261208` `(2886)=ok` — `dashboard-jank.js` lightweight instrumentation and privacy/perf invariants:**
   - **Inactive fast-path guard:** When the recorder is stopped (`!started` after `stop()`, `dashboard-jank.js#L1008-L1015`), `begin()`, `span()`, `crumb()`, and `stage()` MUST return immediately (`null` / shared frozen no-op handle for `span()`) **before** allocating any token, metadata object, or closure. `end(null)` stays a zero-allocation no-op.
   - **Structural whitelist only for target attribution:** Target descriptors record only `tag`, `id`, and `class` (sanitized via `scrubString` and clamped), **never** capturing `textContent`, `value`, `innerText`, `innerHTML`, `outerHTML`, or user content, and performing zero DOM layout reads (`getBoundingClientRect`, `offsetWidth`, etc.).
   - **Retain `minorLoaf.recent` target samples with zero breadcrumbs:** Update `retainMinorDetails(rec)` (`dashboard-jank.js#L765-L770`) so minor LoAFs with target attribution (or non-empty `topInvoker` when target attribution is attached) are retained in `minorDetails` / `minorLoaf.recent` (`#L929-L931`) even when `rec.crumbs` is empty, keeping the 16-entry cap.
   - **Preserve `wsdashboard.jank.v1` and `jank-recorder.test.cjs` invariants:** Maintain strict 0-layout / 0-timer / 0-I/O guarantees verified by `agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs#L182-L187,L698-L707`.

5. **Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`:
   - Every change is client-side browser JS (`wsdashboard/assets/`, `wswhiteboard/assets/`) or additive optional metadata (`target` / `label` on `wsdashboard.jank.v1` JSON crumbs and `minorLoaf.recent` entries).
   - **Forward/backward evidence:** `formatJSON()` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank.js#L1052-L1062`) continues emitting `schema: "wsdashboard.jank.v1"` and `minorLoaf` from `getMinorStats()` (`#L901-L932`); `ingestMinor` (`#L772-L779`) and `dashboard-frontend-dump-collect.js` (`jank-recorder.test.cjs#L788`) accept entries with or without `target` and with empty or populated `crumbs`. In `agents-plugin-tool/internal/wsdashboard/assets/shell.js#L148,L163-L172`, `KINDS["jank-minor"]` checks only `durMs` (`number`) and `topInvoker` (`string`), ignoring additive `target`/`crumbs` fields transparently. No Go HTTP routes, `/s/<rid>/closed` JSON, `/history` JSON, MCP tools, `/mcp` hello, SQLite schemas, or config manifests change.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **No `/lead-mockup` needed** (`ai-docs/manuals/live-ui-workflow.md#L16-L19`): non-visual performance slicing and telemetry attribution only; UI styling and layout remain unchanged.
- **Explicit exclusion of `command-modal.ts`:** Do NOT edit `agents-plugin-tool/frontend/src/command-modal.ts` or command-modal `DIV.oninput` debounce/span logic (under active implementation on `impl/develop/command-modal-debounce-span`).
- **40,960-byte soft guard (`git.merge_size_soft_bytes`):**
  - `stream.js` (`40,056 B`), `stream-navigation.js` (`38,551 B`), `dashboard-conv-navigation.js` (`40,713 B`), `dashboard-lifecycle.js` (`17,653 B`), `cards-unit.js` (`29,960 B`), `cards-mount.js` (`24,479 B`), `dashboard-composer-pickers.js` (`25,065 B`), `dashboard-board.js` (`36,707 B`), `dashboard-board-staging.js` (`35,482 B`), `md-editor.js` (`29,727 B`), `ws-input.js` (`36,410 B`), `dashboard-composer-keyboard.js` (`8,447 B`), and the new fragments `stream-hydrate.js` and `dashboard-conv-closed.js` MUST each remain strictly under `40,960` bytes with LF line endings.
  - `dashboard-frames.js` (`44,515 B`), `dashboard-jank.js` (`62,228 B`), `capsules.js` (`53,345 B`), `dashboard-composer-exec.js` (`48,931 B`), and `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js` (`60,348 B`) are grandfathered above `40,960` bytes; keep edits minimal and avoid unnecessary growth.
- **Preserved invariants:** Keep `BoardViewport` single-scroll-writer ordering, `boardKeep` `#bcol` exclusion (`dashboard-board-staging.js#L252`), `historyEpoch` cancellation, `pagePaused()` / `flushPausedSlices` semantics, and `jank-recorder.test.cjs` 0-layout / 0-timer / 0-I/O guarantees.

## Prior Decisions

- `a4c97c724` / `85e7a92f1` / `87e87c11f` (2026-12-04, `261203-feat-ws-dashboard-loaf-phase3-board-swap-slicing`): "History geometry handoff: hydration promise tasks perform zero geometry reads, scheduled frames batch reads per scroller, and WsJank.stage emits breadcrumb-only stage attribution." — bearing: constrains
- `fce40b3b9` / `9c5c20b6d` / `381bdc5ed` (2026-12-05, `261205-feat-scenery-persistent-cache-and-json-loaf-slicing`): "Slice Response.json.then bursts across yielded tasks with generation checks and extract classic shell helpers below the 40,960-byte asset cap." — bearing: constrains
- `6665f7541` / `69836b4f3` / `347bd584a` (2026-12-07, `261207-bug-whiteboard-history-gap-load-more-unresponsive`): "Keep range reads bounded, preserve paused-resume semantics for automatic flows, release detached pending ops, keep first-click null-height waits via repeated-click-only `op.explicit` (`stream.js:165,205,276`), and split new stream fragments in render_assets.go and asset_source_test.go below 40,960 bytes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/stream*.js, render_assets.go, asset_source_test.go; agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-*.js, dashboard-lifecycle.js, dashboard-jank.js, pages.go, asset_source_test.go |
| scope.surface | cross-module | wswhiteboard stream assembly and wsdashboard closed-topic navigation, card decoration, lifecycle, and WsJank telemetry |
| scope.new_public_symbol | yes | exports `WsCards.countTopics` in `cards-mount.js` (alongside existing `syncUnheldAsks`) so closed-topic batching refreshes counts without unscoped `decorate()` |
| scope.new_type_contract | yes | adds optional opt.label on scheduleSlice and additive T0 structural target attribution on wsdashboard.jank.v1 minorLoaf.recent and crumbs |
| scope.test_surface | new-files | extends jank-recorder.test.cjs and existing LoAF/history suites plus new Node unit tests for stream-hydrate.js and dashboard-conv-closed.js |
| complexity.reuse_points | confirmed | read stream.js, stream-navigation.js, dashboard-conv-navigation.js, cards-unit.js, dashboard-composer-pickers.js, dashboard-frames.js, dashboard-board-staging.js, dashboard-lifecycle.js, dashboard-jank.js |
| complexity.side_effect_risk | high | yielding during op.loaded fills, topic hydration, and closed-topic installation crosses historyEpoch, board incarnation, scroll anchoring, and paused-tab boundaries |
| risk.correctness | high | partial fills/hydrations or batched closed-topic installs must not drop topics, corrupt boardPaged/anchors, or leak stale epoch/session callbacks |
| risk.fit | moderate | classic-script fragment extraction matches render_assets.go and pages.go assemblies without forcing TS migration |
| risk.test | moderate | deterministic Node VM unit tests and Go asset/browser checks verify slicing budgets, zero-alloc stop(), and structural privacy |
| risk.security_or_contract | moderate | T0 wsdashboard.jank.v1 compatibility and structural-only target whitelist must never leak user text or add layout/timer/I/O side effects |

## Phases

### Phase 1: Whiteboard History/Hydration Slicing & `scheduleSlice` Label Attribution (#1)

- **Extract classic fragment `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js`:**
  - Register `"stream-hydrate.js"` immediately after `"stream.js"` (or `"stream-navigation.js"`, preserving initialization order within the shared `stream` scope) in `pageStreamFiles` (`agents-plugin-tool/internal/wswhiteboard/render_assets.go#L43-L51`) and `TestPageSourceAssembly` (`agents-plugin-tool/internal/wswhiteboard/asset_source_test.go#L78`); `TestPageSourceIncludesAllEmbeddedStreamScripts` (`#L36-L53`) automatically enforces inclusion of `assets/stream-*.js`.
  - Move `fillRoots`, `fillTopic`, `deferredTemplates`, `topicNeedsHydrate`, `hydrateOne`, `hydrateWith`, `runHydrateSlice`, `enqueueHydrate`, and `hydrateTopic` (`stream.js#L464-L614`) plus the new resumable `op.loaded` fill-budget helpers into `stream-hydrate.js`, reducing `stream.js` comfortably below `40,960` bytes (`40,056 B` today).
- **Budget `op.loaded` multi-round fill in `progressBatch` (`stream.js#L190-L250,L282`, `stream-navigation.js#L32,L471,L594-L610`, `stream-range.js#L64`):**
  - Preserve `op.explicit` (`stream.js#L165,L205,L276`, `347bd584a`) untouched — do NOT set `op.explicit` on fresh `load()` ops (`#L282`), so first-click null-height wait and `ResizeObserver` admission semantics remain completely unchanged. Instead, introduce a distinct flag `op.drainWhilePaused = true` on `load()` ops (`#L282`), used ONLY to select the forced/microtask drain path when `pagePaused()` is true or frame delivery is parked/starved (never altering `#L165` or `#L205` `op.explicit` checks).
  - Replace the unbounded synchronous `if (op.loaded) return true;` continuation (`#L227`, `#L233`) so each `progressBatch` frame caps `op.loaded` admission by a bounded per-frame budget (e.g., max rounds and/or elapsed time budget per `progressBatch` pass, completing at least 1 round per frame so progress never stalls).
  - When `op.height < WINDOW_PX` and more rows or `op.fallback` remain after the per-frame budget is spent, yield `{ h: item.h, op: op }` via `nextSlice`, keeping `kept.apply()`, `op.pin.apply()`, `admitted(item.h)`, and `op.busy = false` clean on every yield boundary.
  - **Visible vs paused/starved `op.drainWhilePaused` continuation (`387248d09`, `b8e8cbefe`, `450d6336e`):**
    - While the page is visible and frames are delivered (`!pagePaused()`), yield `nextSlice` through `scheduleSlice(..., { label: "wb-history:fill-loaded" })`.
    - When `op.drainWhilePaused` is true and `pagePaused()` is true or frame delivery is parked/starved (e.g., `scheduleSlice` hits `pagePaused()` or `sliceFrameBusy` / withheld `rAF`), drain through the existing forced/microtask continuation path (`Promise.resolve().then(...)` when `pagePaused()`, or `setTimeout(..., 0)` fallback mirroring `forceResume` in `stream-range.js#L43-L57`, bypassing `pausedSlices`) so an owner/navigation `load()` never stalls after the first `<= 32`-row round.
  - **Auto-fold (`collapse()` / `refold()`) concurrency guard (`stream-navigation.js#L516-L534`):**
    - Before calling `take()` or admitting rows in any `progressBatch` / `nextSlice` continuation, re-check BOTH that `op` is still present in `h._wbHistoryPending` AND that `op.gap && op.gap.isConnected && op.gap.parentElement != null` (and not `op.done`); if `collapse()`/`refold()` removed or merged the gap mid-slice, mark `op.done = true`, drop it from `h._wbHistoryPending`, release `op.pin`, and abort cleanly without mutating DOM.
- **Slice single-topic hydration DOM work (`stream-hydrate.js`):**
  - Break synchronous `hydrateOne` (`stream.js#L518-L549`) when a hydrated topic has multiple deferred templates, multiple target sections, or large lazy gap payloads (`fillRoots`) so heavy gap/entry-body insertion can yield across `scheduleSlice(..., { label: "wb-history:hydrate" })` slices with `historyEpoch` and `isConnected` guards at every step (keeping the initial `parsed.innerHTML = t.html` parse bounded to one topic per slice and preserving `opt.immediate` fast resolution for explicit user clicks/jumps without blocking behind automatic queues).
- **Add `opt.label` internal span attribution to `scheduleSlice` & preserve through `pausedSlices` (`stream-navigation.js#L589-L643`):**
  - Extend `scheduleSlice(fn, opt)` to accept optional `opt.label` (string, scrubbed/static label).
  - Store `label` alongside `{ epoch: epoch, fn: fn, label: label }` in `pausedSlices` (`#L603`, `#L610`), and pass `{ label: item.label }` when `flushPausedSlices()` (`#L638-L643`) re-schedules paused items.
  - When `label` is set and `window.WsJank` is present, wrap `fn()` execution in an internal breadcrumb-only span (`WsJank.begin("slice", { op: label, site: "scheduleSlice" }, true)` / `WsJank.end(...)` in `try/finally`), adding zero layout reads or timers.

### Result (4e31390) - 2026-12-08

- Extracted and registered `stream-hydrate.js`. Loaded history fills yield after at most two 32-row rounds, preserve the existing `op.explicit` checks, and use the separate owner continuation when frames are paused or withheld. Detached/merged operations release their pins before abandoning work.
- Hydration stages payload off-board in bounded transfers, validates epoch/root/range identity between chunks, and commits atomically. Automatic and owner jobs remain independent. Slice labels survive pause/resume and close their internal spans in `finally`.
- Independent lite review found one Important issue in mismatched-gap reconciliation. Fixed in `c768a3e`: this fallback now shares the transfer budget and preserves cursor filtering, ownership, seam merges and anchoring. Added large mismatched-range and reset/detach/cursor-change cancellation coverage. No open review findings remain; lite policy requires no second review.
- Verification: focused Node suites passed 12/12 with 0 failures/skips. Final `w5090` gate `exec_putt-almanac-earring` passed the whiteboard `-count=1 -v` target (105.315s), including browser, range, chronology and opt-in capture/width cases; asset assembly also passed with `-race` (1.104s). Every target in the combined final gate had 0 FAIL / 0 SKIP.
- Decisions: retained classic shared-IIFE assembly and one initial topic parse; no server payload/schema change. The legacy Node fixture now explicitly drives its rAF fallback because native Node MessageChannel delivery is outside its deterministic frame queue.

### Phase 2: Closed-Topic Batched Installation & Scoped Decoration (#3)

- **Extract classic fragment `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-closed.js` & export `WsCards.countTopics`:**
  - Register `"dashboard-conv-closed.js"` immediately after `"dashboard-conv-navigation.js"` in `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go#L66`) and `TestDashboardAssetSourceAssembly` (`agents-plugin-tool/internal/wsdashboard/asset_source_test.go#L46`).
  - Move `boardTopicPresent`, `boardImageStamp`, and `loadClosed` (`dashboard-conv-navigation.js#L758-L808`) into `dashboard-conv-closed.js`, bringing `dashboard-conv-navigation.js` well below `40,960` bytes (`40,713 B` today).
  - Export `countTopics` on `window.WsCards` in `agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js#L471` (beside `syncUnheldAsks`, referencing `countTopics` from `cards-toolbar.js#L526`) so closed-topic batching can refresh topic counts once without an unscoped `WsCards.decorate()` full-board walk.
- **Batch closed-topic installation across frames & reconcile with `morphBoard` (`dashboard-board.js#L522-L561`):**
  - Maintain an explicit board-swap generation counter (`boardSwapGen`, incremented on every `morphBoard` pass in `dashboard-board.js` and on `resetSession`), plus a per-batch install mechanism in `loadClosed(btn)`:
    - On response in `loadClosed(btn)`, stage the parsed closed topics from `frag(res.html || "")`, partition them into bounded batches (small fixed topic count / ms budget per frame, at least 1 topic or `.closed-slot` per batch), replace `btn` with the `.closed-page` wrapper (`page`) on batch 1, and **keep the in-page tail control `tailBtn` (`button.closed-more[data-closed-next][data-closed-more]`, either the new tail control inside `.closed-page` or `btn` moved into `.closed-page` as its tail) inside `page` throughout every batch** with `tailBtn.disabled = true` while batches run and consistent `data-closed-next`/`data-closed-more` attributes matching the committed topics so `morphBoard` (`dashboard-board.js#L533-L561`, `q("button.closed-more[data-closed-next]", pages[pages.length - 1]).pop()`) always preserves a valid cursor.
    - **Chosen `morphBoard` race invariant (`dashboard-board.js#L522-L561`):** Increment `boardSwapGen` at the start of `morphBoard`. When an in-progress `loadClosed` batch sees `boardSwapGen` changed or the `.closed-page` wrapper detached (`!page.isConnected`, never checking a replaced original `btn`), abort remaining pending batches immediately without touching the new board DOM and **set `tailBtn.disabled = false`** so the carried/recomputed show-more control can re-fetch any uncommitted topics (while `morphBoard` preserves the already-committed `.closed-page` nodes and deduplicates via `shown[key]` at `#L539-L559`). Because every committed batch deduplicates against `boardTopicPresent(name)` (`boardPaged` / `.closed-slot`) immediately before insertion and keeps `tailBtn` disabled only until settle or abort, zero topics are duplicated or miscounted.
    - Run `boardKeep()` / `kept.h.apply()` (`dashboard-board-staging.js#L240-L259`, preserving `#bcol` exclusion at `#L252`) **per batch** rather than once at the end so each frame's inserted topics keep inner scroller positions anchored.
  - Resolve the `loadClosed(btn)` Promise only after the final batch completes (or aborts cleanly), keeping `effectJump` (`dashboard-conv-navigation.js#L43-L45`) sequential waiting intact.
- **Scope decoration per batch & finalize counts once:**
  - For each installed batch container/range `batchScope`, call:
    - `watchBoard(batchScope)`
    - `bandBoard(batchScope)` (`dashboard-frames.js#L210-L215`)
    - `WsCards.decorate(batchScope)` (`cards-unit.js#L72-L95`, avoiding the full `[board, galEl, cvPages]` re-walk at `#L96-L105`)
    - `restoreOpen(batchScope)`, `wbBindBoard(batchScope)`
    - `bindCapsuleNotes(batchScope)` (`dashboard-composer-pickers.js#L470-L473`, instead of unscoped `bindCapsuleNotes()`)
    - `wbAgo(batchScope)`, `mermaid(batchScope)`, `math(batchScope)`
  - Once after the final batch settles, run `WsCards.countTopics()`, `WsCards.syncUnheldAsks()`, `WsBoardAnchor.settle()`, `boardDialSync()`, and `syncWbUpdateItems()`.
  - Wrap each closed-topic install slice in an internal `WsJank` breadcrumb-only span (`WsJank.begin("board", { op: "closed-topics:batch", count: ... }, true)` / `end`).

### Result (4e31390) - 2026-12-08

- Extracted and registered `dashboard-conv-closed.js`; exported `WsCards.countTopics`. Closed pages install two topics per frame with per-topic scoped decoration and per-batch scroll anchoring. Count/unheld-ask/anchor/dial/update synchronization runs once at completion.
- Each committed prefix retains a disabled tail with consistent cursors. Morph/reset generation changes or detached pages abort remaining work and re-enable the carried tail. Immediate deduplication preserves materialized topics and closed slots; the Promise settles after completion or clean cancellation.
- Verification: five deterministic closed-page cases passed, including real `morphBoard` between batches, clickable carried-tail recovery, late deduplication, image-stamp retry, reset and detachment. The final dashboard `-count=1 -v` gate passed (124.372s), including closed paging, frame mount, board swap profile and topic-range browser tests; 0 FAIL / 0 SKIP.
- Decisions: updated source-extraction fixtures with the new generation/decorator bindings and retargeted the closed-frame invariant to the scoped helper plus its per-batch invocation. The fake DOM race fixture now implements native scoped ancestor matching.

### Phase 3: Initial Boot / `DIV.oninput` Target Attribution & `dashboard-jank.js` Invariants (#2)

- **Initial boot attribution (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js`):**
  - Inside `bootSession()` (`#L5-L14`), wrap `mountBoardFiles()` + `mountBoardCards()` (`#L7-L14`) in `step("mountBoard", ...)` so initial board mounting is attributed separately from `bootPanes` and `bootBoard`.
  - Wrap the top-level initial `bootSession()` invocation (`#L78`) in `swapStep("bootSession", bootSession)` matching `applySwapContent` (`dashboard-session-swap.js#L191`).
- **Lightweight `DIV.oninput` structural target attribution (excluding `command-modal.ts`):**
  - Instrument non-command-modal `DIV.oninput` / contenteditable `input` handlers (`capsules.js#L626`, `md-editor.js#L720-L723`, `dashboard-composer-keyboard.js#L63`, `dashboard-composer-exec.js#L186,L1164`, `ws-input.js#L800`, `board-popup-composer.js#L858`) with lightweight breadcrumb-only `WsJank` spans (`WsJank.begin("input", { op: "div:oninput", target: ... }, true)` / `end`) passing only the element reference or `{ tag, id, class }` structural descriptor.
  - Explicitly do **NOT** modify `agents-plugin-tool/frontend/src/command-modal.ts` or `dashboard-shell-host.js` command-modal `DIV.oninput` paths (`impl/develop/command-modal-debounce-span`).
- **Harden `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank.js`:**
  - **Inactive fast-path guard (`#L361-L412`, `#L1008-L1015`):** Check `if (!started)` at the very top of `begin()`, `span()`, `crumb()`, and `stage()` before allocating any token object, metadata clone, or closure (`begin()` returns `null`; `span()` returns a frozen shared no-op `{ end: noop }`; `end(tok)` checks `if (!tok) return;`). Note: `WsJank.start()` runs automatically at load when `PerformanceObserver` exists (`#L1466`), so active instrumentation works as before while stopped recorders incur zero allocations; any test harness loading `dashboard-jank.js` without `PerformanceObserver` must call `WsJank.start()` explicitly before asserting breadcrumbs.
  - **Structural whitelist only for `target` (`#L326-L360`, `#L434-L450`, `#L1031-L1043`):** Add `sanitizeTarget(raw)` accepting only `{ tag, id, class }` (or reading `tagName`/`id`/`className` on a supplied DOM node without any layout/geometry/text property reads), scrubbing and clamping each string, and dropping `textContent`, `value`, `innerHTML`, `outerHTML`, and any unknown key. Surface `target` in `sanitizeCrumb`, `copyWhitelistedCrumb`, `formatCrumbSummary`, and `minorDetails` / `minorLoaf.recent` entries.
  - **Retain `minorLoaf.recent` target samples when breadcrumbs are empty (`#L752-L779`, `#L929-L931`):** Inside `recordMinorLoaf(entry)`, when `rec.crumbs` is empty, extract `rec.target` strictly by parsing the LoAF script `invoker` (e.g., `DIV#ctext.oninput` or `DIV.wsc-editor.oninput`) into the structural `{ tag, id, class }` whitelist **only** when `invoker` matches a structured DOM element event target (never retaining arbitrary non-element `topInvoker` strings such as `Response.json.then` or `ResizeObserver.callback`, preventing the 16-entry `recent` ring from filling with noise). Update `retainMinorDetails(rec)` (`#L765-L770`) to retain the entry whenever `(rec.crumbs && rec.crumbs.length) || rec.target`, preserving the `16`-entry cap and `wsdashboard.jank.v1` T0 compatibility.
  - Keep `dashboard-jank.js` strictly compliant with `jank-recorder.test.cjs#L182-L187` (0-layout, 0-timer, 0-I/O, no `new Error(`).

### Result (4e31390) - 2026-12-08

- Added nested initial `bootSession`/`mountBoard` attribution and breadcrumb-only spans around all seven selected input paths. Structural targets retain only scrubbed/clamped tag, id and class; no element text/value/HTML or layout is read.
- Stopped recorder entry points return before metadata/clocks; `span` shares a frozen no-op handle. Structured DOM invokers retain crumb-free minor-frame targets within the existing 16-entry cap and `wsdashboard.jank.v1` envelope.
- Verification: all 31 jank-recorder cases passed, including strict zero-layout/timer/I/O, stopped-path traps, target privacy, retention and T0 relay. Boot nesting and input `finally` coverage passed. Remote frontend build generated 45 bundles and `npm --prefix agents-plugin-tool/frontend run verify` passed 2,748 tests with 0 failures/skips (`exec_comply-fiddle-deranged`).
- Final verification: `exec_putt-almanac-earring` on `w5090`, source HEAD `4e31390416c5cf4465722ec83f8a341a15a893f0`, exited 0. Linux and Windows `go vet ./...` passed; both targeted packages ran with `-count=1 -v`; direct session suites passed 26/26; race asset/source-map checks passed. Complete log: `ai-docs/.cache/loaf-phase4-final/gate.log` (SHA256 `79e9c29643a9148e7a962f2d77955579bac1808f64f4501538060ce7e2e05696`). Summary: 394 Go pass records including subtests, 0 FAIL, 0 SKIP, no Node failures/skips. Actual source-map test names were selected explicitly for the race gate.
- Syntax/assembly/LF/size contracts passed for all touched assets: every non-grandfathered asset remains strictly below 40,960 bytes; the ticket's named oversized exceptions received only the required instrumentation. No generated assets, empty plan stubs, command-modal or dashboard-shell-host changes were committed.
- Review: one fresh `code-review-lite` pass over `d7dd898d..ff6427fc`; its sole Important finding was resolved by `c768a3e` and regression coverage. Full artifact: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@bea3fc17/review-paths/1c9d8674-01-findings.md`. No open findings; no re-review under lite policy.
- Decisions: strictly T0 client-only changes. Verification also repaired two pre-existing fixture contracts: capture assertions now check attributed ask-row identity instead of impossible raw creation text, and companion timing injects cost into the subsystem actually called by the spring stepper. No linked visual reference required comparison. Branch retained for lead integration; nothing pushed or merged.

## Verification

- **Syntax, line endings & 40,960-byte asset cap (local):**
  - Run `node --check` on every standalone-valid edited `.js` file AND on the **assembled** `stream.js` (`pageStreamFiles`) and `dashboard.js` (`dashboardScriptFiles`) bundles (since `stream.js` opens the shared IIFE per `387248d09` and dashboard fragments share one IIFE, standalone `node --check stream.js` is invalid; verify via `wswhiteboard.readPageSource(..., "stream.js")` / `wsdashboard.assembleDashboardScripts` or Node assembly harness).
  - Assert LF-only line endings and byte size `< 40,960` on every non-grandfathered edited/added asset (`stream.js`, `stream-hydrate.js`, `stream-navigation.js`, `dashboard-conv-navigation.js`, `dashboard-conv-closed.js`, `dashboard-lifecycle.js`, `cards-unit.js`, `cards-mount.js`, `dashboard-composer-pickers.js`, `dashboard-board.js`, `dashboard-board-staging.js`, `md-editor.js`, `ws-input.js`, `dashboard-composer-keyboard.js`), and verify grandfathered files (`dashboard-frames.js`, `dashboard-jank.js`, `capsules.js`, `dashboard-composer-exec.js`, `board-popup-composer.js`) remain minimal.
- **Node unit tests (local, 1–3s):**
  - `agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs`: verify 0-layout / 0-timer / 0-I/O contract, `stop()` zero-allocation fast-path (no token/closure/object created after `stop()`), explicit `WsJank.start()` contract for `noObserver` harnesses before asserting breadcrumbs, structural target whitelist (`tag`/`id`/`class` only; `textContent`/`value`/`innerHTML` dropped), `minorLoaf.recent` retention when `crumbs` is empty ONLY for structured element-target invokers (and non-retention for arbitrary non-element `topInvoker`s), and `wsdashboard.jank.v1` + `WsShell` `jank-minor` T0 compatibility.
  - Update `agents-plugin-tool/internal/wswhiteboard/testdata/loaf-hotfix.test.cjs#L8` (which currently reads raw `stream.js` and splits on `function enqueueHydrate(`) to read `stream-hydrate.js` (or assembled bundle) alongside the extraction.
  - New Node VM test file(s) (e.g., `agents-plugin-tool/internal/wswhiteboard/testdata/stream-hydrate.test.cjs` and `agents-plugin-tool/internal/wsdashboard/testdata/conv-closed-batch.test.cjs`, registered in `frontend_node_suites_test.go` / `wswhiteboard` test runner):
    - `op.loaded` fills yield across `scheduleSlice` frames while visible (`!pagePaused()`), **drain via the `op.drainWhilePaused` forced/microtask path and complete when `pagePaused()` is true** while preserving `op.explicit` first-click null-height wait (`347bd584a`), preserve `kept.apply()` / `pin.apply()` and `historyEpoch` cancellation across yields, and **abort cleanly if `collapse()` / `refold()` removes or merges `op.gap` mid-slice**.
    - Single-topic hydration slices large payloads across `scheduleSlice(..., { label })` while preserving `opt.immediate` explicit resolution and `pausedSlices` label retention through `flushPausedSlices()`.
    - Closed-topic installation batches topics across frames with per-batch `boardKeep()` / `kept.h.apply()` (`#bcol` excluded), invokes `WsCards.decorate(scope)` / `bindCapsuleNotes(scope)` / `bandBoard(scope)` only on the inserted batch (asserting 0 walks over existing board cards), calls `WsCards.countTopics()` once at settle, and when `morphBoard` lands between batches, aborts cleanly without duplicate topics or wrong `data-closed-more` counts and **asserts the carried/recomputed `button.closed-more` remains present and clickable (`disabled === false`)** after the interrupted swap.
  - Existing suites: `frontend-loaf-phase1.test.js`, `frontend-loaf-phase2.test.js`, `frontend-history-bounded.test.js`, `frontend-history-gap-click.test.js`, `wswhiteboard/testdata/loaf-hotfix.test.cjs`.
- **Frontend TS verification (local):**
  - `npm --prefix agents-plugin-tool/frontend run verify` (confirm clean pass and zero accidental drift in `frontend/src/`).
- **Go & Browser verification (`w5090` via `D:/sys_lock.sh remote w5090 parallel-run`):**
  - `go vet ./...` and `GOOS=windows go vet ./...`
  - `go test -count=1 ./internal/wswhiteboard/ -run 'TestPageSource|AssetSource|Stream|History|Range'`
  - `go test -count=1 ./internal/wsdashboard/ -run 'TestDashboardAssetSourceAssembly|TestJankSourceMap|TestFrontend|TestClosed|TestTopicRangeGapBrowser|TestBoardSwapStageProfileBrowser'` (and `-race` on targeted non-timeout suites).
