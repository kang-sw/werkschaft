---
title: "화이트보드 토픽 단위 내비게이션 하단 우선 앵커링"
blocked-by:
  - 261231-feat-wb-topic-always-footer-latest-jump
related:
  261231-feat-wb-topic-always-footer-latest-jump: "prerequisite; preserve its topic-owned 36px sticky footer, dockReserve/clearance geometry, wbBoardJump onMiss/resolveEntry contracts, and Class B 'latest message' button (preserving tall panel top)"
  261230-refactor-wb-realtime-scroll-stability: "preserve Class C centerline reading-position anchor, layout transactions, natural bottom clamp, and non-disruptive SSE updates"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: cd6b81c272b8444f
sage-review-design-reviewed: cd6b81c272b8444f
promoted: 2027-01-01
completed: 2027-01-01
---

# Whiteboard Topic-Level Navigation Bottom-First Anchoring

## Background

- Current bounded outer (`BoardViewport`/`BoardScroll`) and inner (`wbHistory`/`viewKit`) geometry aligns tall topics to the top and centers short cards. Unbounded flow selection instead aligns both tall and short cards to the top (`dashboard-board-scroll.js#L69-L72`, `dashboard-board-gesture-frame.js#L78-L85` and `#L213-L222`, `stream-view-owner.js#L293-L299`). Overview previews retain `scrollTop 0` or prior scroll position; no Class A `alignBottom` branch exists.
- Because active whiteboard topics append latest replies, open decision chips, and the inline reply composer at the bottom of the topic card, navigating to a topic forces the user to scroll down repeatedly to reach the active tail.
- Initial read-only navigation audit: `develop 99716258f32b`, WB panel `p888`. Promotion facts below are checked against the landed files on `develop 193996d7fb63`; sequenced strictly after `261231-feat-wb-topic-always-footer-latest-jump` (which adds the always-visible topic footer and Class B "latest message" button preserving tall panel tops).

## Decisions

- **(10885) Class A topic-level scope (`a`, confirmed `2026-12-31`):** Switch all **Class A** topic-level navigations to topic-bottom-first:
  - Rail & dial picks (dot click, Arrow/Home/End topic steps, wheel step, pointer scrub)
  - Overview summary card clicks, keyboard confirm, agent `jumpToTopic`, and Overview hover/focus live preview
  - Topic-only `<ws:wref topic="..."/>` links across chat, bubbles, composer, whiteboard, and `doc-frame` iframes
  - Topic-only `#topic-<hex>` deep links and relation popover links
  - Topic search results (`board-topic`) in command modal / tracker palette
  - Topic-only auxiliary entries (reveal-only topic focus, notification clicks, `#ws-topic=<name>` hash links, cached shell reopen with explicit topic hash)
  - **Explicitly preserved unchanged:**
    - Explicit top-return exceptions inside Class A: normal topic header title click (`cards-mount.js:207-263`) and global top pill / board Home (`dashboard-board-staging.js:333-358`, `pill-ui.js:438-490`).
    - **Class B** specific-element jumps (17 paths: `<ws:wref q=/p=/e=/topic+panel>`, explicit item/check/`eN`/`pN` hashes, item/panel/entry search results, topic header state/ask badges, sticky ask-footer & "latest message" button, global top/bottom unresolved pills, ask history/quote links, recap chips/text, `re:#pN` reply chips, panel diff prev-version, pinned mirror links, inline panel header open, occluded `focusin`, find-in-card match, inline reply editor open, and missing-exact-target topic fallback).
    - **Class C** reading-position preservation (saved reading restore `boardReadingRestore`, no-target tab/session return, SSE/JSON realtime layout transactions, virtualization re-entry, load-older expansion, gallery page switch, maximize/restore, docked scroll restore, and cold-mount first card without saved position).
  - *Rejected:* (b) extending bottom-biased alignment / bottom fallback into short Class B `q=`/`e=` jumps (risks obscuring cited targets above); (c) changing cold-mount initial dashboard entry without saved reading position to start at the bottom of the first topic.
- **(10886) Topic card bottom-aligned landing (`alignBottom`, `a`, confirmed `2026-12-31`):**
  - Tall topics (`H > B - T` in usable reading band `[T, B]`) land with the topic bottom aligned directly above the sticky bottom bar so the latest reply, open ask chips, and reply composer are immediately visible (upper topic content intentionally above the fold).
  - Short topics (`H <= B - T`) display the full topic card without clipping (`top >= T` where scroll extent permits).
  - The prerequisite footer ticket's "latest message" button contract (landing on latest renderable entry/panel **top** so tall latest panels are not clipped) remains completely unchanged and separate from Class A topic navigation.
  - *Rejected:* (b) unifying Class A topic navigation onto the footer button's "latest message/panel start" anchor (hides open ask chips/composer below tall latest panels); (c) scheduling a post-merge rework of the footer button to raw bottom alignment.
- **(10887) Sequencing via `blocked-by` (`a`, confirmed `2026-12-31`):**
  - Draft and review this ticket now with `blocked-by: 261231-feat-wb-topic-always-footer-latest-jump`, starting implementation immediately after the footer ticket lands on `develop` to eliminate board-scroll/footer merge conflicts.
  - *Rejected:* (b) deferring ticket drafting until after footer merge/reload; (c) parallel unblocked dispatch with manual conflict resolution.
- **(10899) Explicit opt-in `alignBottom: true` navigation option (`ok` via `(10890)`, confirmed `2027-01-01`; renumbered from `(10895)`):** Add an opt-in `alignBottom` option to `BoardViewport`/`BoardScroll.select` and surface-aware topic landing, passed strictly by Class A callers (`boardJump` only under `isTopic`, `effectJump` only when `id === topicID` and never on Class B missing-target topic fallbacks, `palettePick` only when `row.kind === "board-topic"`, `focusTopicNote` only on `revealOnly`, dial/rail only on topic cards, Overview card commit & live preview, cached shell only with explicit topic hash). Keeps Class B fallbacks, Class C restores, and explicit top-return exceptions isolated by construction.
  - *Rejected:* changing global `select`/`navigate` defaults to bottom-first (leaks into Class B missing-target topic fallbacks, Class C reading-position restores, and explicit top-return flows).
- **(10900) Reading-band `[T, B]` bottom geometry, explicit self-scroller landing, and one-shot late-height settling (`ok` via `(10890)`, confirmed `2027-01-01`; renumbered from `(10896)`):** Compute outer bottom candidate `Y + H - B` against the actual usable reading band `[T, B]` (`boardReadingBand`/`anchorBotReserve`, preserving reply+dock clearance without double-counting an in-flow 36px footer bar or feeding stuck-state oscillations); handle self-scrolling `overview-live` preview, maximized topic sheet (including `<=640px` mobile insets `top:46 / lr:8 / bottom:8`), and docked `.gal-pbody` explicitly because `scrollerOf(topic)` walks parents; perform one-shot late-height settling after unfold/stub/lazy hydration before handing off to ordinary Class C reading-position preservation (never continuous SSE bottom-follow).
  - *Rejected:* raw `scrollHeight` clamping or reusing `scrollerOf(topic)` for self-scrolling surfaces, and continuous SSE bottom-follow.
- **(10901) Standalone (non-dashboard) whiteboard `#topic` hash entry in Class A coverage (`ok` via `(10890)`, confirmed `2027-01-01`; renumbered from `(10897)`):** Ensure topic-only `#topic-...` hash navigation in the standalone full whiteboard (no `BoardViewport`, document scroller) also honors bottom-first landing while keeping Class B `item`/`check`/`p` clicks in `form.js` unchanged, verified by browser test.
  - *Rejected:* dashboard-only scope leaving standalone whiteboard `#topic` hash entry top-aligned.
- **(10898) Placement, strict T0 compatibility, and non-visual posture (`ok` via `(10890)` and `(10891)=a`, confirmed `2027-01-01`):** Standalone `feat` ticket (`270101-feat-wb-topic-nav-bottom-anchor`) with `blocked-by: 261231-feat-wb-topic-always-footer-latest-jump` (prerequisite landed on `develop` at `d5f2640c6c25`, `.done/261231-feat-wb-topic-always-footer-latest-jump.md`), promoted to `ready/` for immediate start. Compatibility tier: strict **T0 transparent** against baseline `v0.57.1` (`60208b08d968`) — pure frontend scroll/navigation behavior with optional in-process options; zero wire, `postMessage`, hash, API, store, or persisted reading-position schema changes, and no new durable metadata. Non-visual behavioral change (no layout/CSS token/markup redesign; no `/lead-mockup` required).

- **(10902) [policy, confirmed 2027-01-01] Scoped supersession:** supersedes 261124-feat-ws-dashboard-board-designated-y-virtual-scroll: (10885)/(10886) replace only the Class A topic landing clause of Decision 3 ((1526)=a), including short-card centering and long-card top alignment. Preserve runway, clamping, hydration, and Class B/C alignment unchanged. Evidence: ai-docs/tickets/.done/261124-feat-ws-dashboard-board-designated-y-virtual-scroll.md#L30-L32.
- **(10903) [technical, confirmed by lead 2027-01-01] Browser regression coverage:** Include the existing dial/Overview old-landing suites `TestBoardSnapDeckP2Browser` and `TestBoardSnapDeckFeelBrowser`, plus the Class B `TestBoardLatestFooterBrowser` and `TestPanelNavTopAlignBrowser`, over relying on the initial run list, because those assertions cover affected Class A routes and preserved exact-element landing.
- **(10904) [technical, confirmed by lead 2027-01-01] Destination footer reserve:** Derive the landing band from the destination footer state over using a stale source-topic dock reserve, because the source may still report a stuck 36px footer while the destination footer is already in its flow height. Verify the transition from a topic with a stuck bar without a gap or second pager-driven move; preserve the existing reserve hooks.
- **(10905) [technical, confirmed by lead 2027-01-01] Short-topic landing:** Apply the same `Y + H - B` bottom candidate to short topics, clamped to scroll extent, over allowing top/center alternatives; this makes the formula already confirmed in (10900) explicit while retaining full visibility from (10886).
- **(10906) [technical, confirmed by lead 2027-01-01] Standalone hash lifecycle:** Cover explicit initial topic hash, topic `hashchange`, and an already-current topic hash link click over handling only one trigger; these are the topic-only entry routes of (10901). Script re-execution must not replay an already handled landing. Preserve browser reading restoration on reload without an explicit topic target and verify explicit-hash reload performs one Class A landing without a competing restoration jump.

## Constraints

- **Compatibility Tier:** T0 transparent against `v0.57.1` (`60208b08d968`). Preserve all existing hash formats (`#topic-<hex>`, `#ws-topic=<name>`), `doc-frame` `{wbDoc:"jump",id,topic}` `postMessage` payloads, and persisted reading-position storage shape.
- **Prerequisite Contract (re-read landed `261231-feat-wb-topic-always-footer-latest-jump` before coding):**
  - Do NOT alter the 36px border-box sticky footer (`page-sticky.css`), board reply clearance (`reply.offsetHeight + 16px`), pane/sheet/preview 0 clearance, `recordViewportSizes({dock:max})` / `dockReserve()` accounting, floating bottom capsule 8px lift (`pill-ui.js`), count-only `WsCards.syncTopicCounts`, `wbBoardJump(id, {onMiss, resolveEntry})` (including post-admission eN resolution, frozen asynchronous target, and cancellation), or the Class B "latest message" button (which must preserve tall panel top).
  - Do NOT confuse the three distinct layout constants: model extent `bottomPadding = 48 + replyH` (`dashboard-board-gesture-frame.js`), pager clearance `reply.offsetHeight + 16` (`pill-pager.js`), and reading reserve `anchorBotReserve() = 6 + (reply ? reply + 14 : 0) + dock` (`dashboard-board-anchor.js`).
- **Canonical Source Boundary (`ai-docs/manuals/frontend-authoring.md`):**
  - Classic scripts under `agents-plugin-tool/internal/wsdashboard/assets/*.js` and `agents-plugin-tool/internal/wswhiteboard/assets/*.js` (outside `assets/generated/`) are canonical sources — do NOT migrate them to TypeScript or hand-edit generated bundles.
  - Edit canonical TS sources `agents-plugin-tool/frontend/src/lib/command-modal-search-flow.ts`, `agents-plugin-tool/frontend/src/user-alert.ts`, and `agents-plugin-tool/frontend/src/lib/user-alert-controller.ts` only if needed, and rebuild from `agents-plugin-tool/` via `node frontend/build.mjs`.
- **No Class B / Class C Leakage:** Never infer Class A from `node` being a topic element — restore paths (`boardReadingRestore`, `anchorSettle`) and Class B missing-target fallbacks also select topic cards. Focus changes after landing must preserve `{ preventScroll: true }`, and command modal must close before landing.
- **Test Discipline (`ai-docs/manuals/testing.md`):** Condition-based waits only (no raw sleeps/timeouts, no new ratchet baselines); run local non-exclusive `ws/exec.locked` for Go/browser suites while remote hosts remain offline; keep Node tests on `node:test`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

## Prior Art

- Outer viewport & scroll model: `createBoardViewportModel`, `targetTopForIndex`, `vpComputeFrame` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-scroll.js`), `BoardViewport`/`BoardScroll` (`dashboard-board-gesture-frame.js`), `boardReadingBand`/`anchorBotReserve`/`anchorSelect`/`anchorStep` (`dashboard-board-anchor.js`), free canvas adapter (`dashboard-board-free-canvas.js`).
- Inner/history navigation & view owners: `wbHistory.loadTarget`/`navigate` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`), `scrollerOf`/`viewport` (`stream-view.js`), `centeredTop`/`jump` (`stream-view-owner.js`), docked `.gal-pbody` wrapper (`agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js`), Overview live preview (`agents-plugin-tool/internal/wsdashboard/assets/overview.js`, `agents-plugin-tool/internal/wsdashboard/assets/overview-cards.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css`).
- Existing explicit top-return patterns: `titleClick` (`cards-mount.js`), `boardHome` (`dashboard-board-staging.js`), global pill arrow (`pill-ui.js`).

- Landed prerequisite evidence: `d5f2640c6c25`, RTM #66 `cee5de6496d8`, and RTM #67 `ff4c6e39562a` are ancestors of this ticket branch; `v0.57.1` resolves to `60208b08d968863574000ebf7119045f79cc5710`. The footer and realtime-scroll relation tickets both resolve to `.done/` with Phase 1 Results.
- Landed footer jump hooks: `wbBoardJump(id, { onMiss, resolveEntry })` admits through the existing gate, validates and resolves an `eN` destination once after admission, then freezes that destination through asynchronous continuations; cancellation makes terminal misses silent. The footer supplies a weak-record/topic-identity-based resolver (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js#L23-L58`, `agents-plugin-tool/internal/wswhiteboard/assets/pill-pager.js#L79-L123`). Class A topic-only opt-in does not replace these Class B hooks.
- Landed footer geometry: `pill-pager.js#L47-L61` selects board/document/pane/sheet/preview roots; `#L367-L444` applies board-only reply clearance and reports only the maximum stuck board bar height through `recordViewportSizes({ dock: max })`. The in-flow bar and pane/sheet/preview bars reserve zero board dock height. `pill-ui.js#L269-L283` lifts the floating bottom capsule by 8px above an intersecting stuck bar; `cards-toolbar-swap.js#L122-L138` keeps `syncTopicCounts` count-only.
- Existing navigation seams: `dashboard-board-scroll.js#L69-L100` uses top/center model landing; `dashboard-board-gesture-frame.js#L196-L226` has a separate flow-mode top calculation; `dashboard-board-anchor.js#L27-L48` returns the usable band in client coordinates. `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js#L233-L255` starts scroller discovery at the target's parent, and `stream-view-owner.js#L293-L315` implements current top/center landing.
- Standalone route evidence: `agents-plugin-tool/internal/wswhiteboard/assets/form.js#L357-L381` handles item/check/p clicks and defers to `wbBoardJump` when present; it does not currently install a topic hash handler. Decision (10901) therefore needs topic-only standalone hash handling and browser coverage while preserving that Class B handler.

## Prior Decisions

- e93d1e0534 (2027-01-01, commit): "Keep the existing navigation gate as the sole admission owner." — bearing: constrains
- 261231-feat-wb-topic-always-footer-latest-jump (2027-01-01, Result): "The dashboard miss callback and entry resolver are optional. No durable schema change." — bearing: constrains
- b0d688c6a6 (2026-12-31, commit): "The optional T0 onMiss callback shares the existing navigation attempt so a superseded or cancelled jump stays silent." — bearing: constrains
- 261230-refactor-wb-realtime-scroll-stability (2026-12-30, commit): "Each scroller retains its own input and navigation lifecycle." — bearing: constrains
- 83ef4d0017 (2026-12-05, commit): "Preserved develop Overview translucent overlay exclusions, sticky-header 0-dH fixes, flowJump + bootFrameGen/resetCol/wsReadPhase, LoAF stubSettle batching, and navNow MOUNTING guard." — bearing: constrains

- 261124-feat-ws-dashboard-board-designated-y-virtual-scroll (2026-11-24, Decision 3): "short/medium target cards land centered in the viewport and tall cards (`h >= viewportH`) land top-aligned below sticky headers." — bearing: constrains (Class A landing clause superseded by confirmed (10902); remaining contract preserved)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard viewport, anchor, dial, Overview, reference, notification and shell routes plus shared whiteboard navigation and fixtures. |
| scope.surface | cross-module | agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js#L23-L78; agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L139-L177; frontend/src/lib/command-modal-search-flow.ts |
| scope.new_public_symbol | yes | Decision (10899) adds the optional alignBottom property to existing in-process BoardViewport/BoardScroll and surface-aware navigation interfaces; no new wire symbol. |
| scope.new_type_contract | yes | Decision (10899) requires explicit Class A opt-in; existing select copies alignTop/jumpOffset only at agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture-frame.js#L196-L226. |
| scope.test_surface | existing | Phase 1 names eight existing dashboard Node fixtures and fifteen existing browser-tagged Go tests plus TestCommonCodeHasNoHarnessNameBranch. |
| complexity.reuse_points | confirmed | targetTopForIndex and vpComputeFrame in agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-scroll.js#L69-L100; boardReadingBand in dashboard-board-anchor.js#L32-L48; wbHistory.navigate in internal/wswhiteboard/assets/stream-navigation.js#L139-L177. |
| complexity.side_effect_risk | high | Class A shares select/navigate with Class B element jumps and Class C restores; dashboard-frames-nav.js#L143-L156 and internal/wswhiteboard/assets/stream-navigation.js#L150-L177 pass through the same owners. |
| risk.correctness | high | Decision (10900) spans bounded/flow geometry, self-scrolling topic surfaces, hydration and input cancellation; dashboard-board-scroll.js#L69-L100, dashboard-board-gesture-frame.js#L196-L226, internal/wswhiteboard/assets/stream-view.js#L233-L255. |
| risk.fit | moderate | Existing footer scroller selection and reserve distinguish board, document, pane, sheet and preview; agents-plugin-tool/internal/wswhiteboard/assets/pill-pager.js#L47-L61 and #L367-L444. |
| risk.test | high | Phase 1 verification covers the Class A matrix, Class B/C exclusions, standalone hash, sticky CSS geometry, mobile sheet, hydration and focus behavior across separate Node and browser fixtures. |
| risk.security_or_contract | moderate | Strict T0 forbids wire/hash/store changes; optional shared navigation options must preserve the prerequisite onMiss/resolveEntry cancellation and frozen-target contracts at dashboard-frames-nav.js#L23-L58 and internal/wswhiteboard/assets/pill-pager.js#L79-L123. |

## Phases

### Phase 1: Explicit alignBottom Geometry, Class A Route Wiring, and Regression Matrix

1. **Re-read landed prerequisite:** Inspect the landed implementation of `261231-feat-wb-topic-always-footer-latest-jump` on `develop` first to recheck the grounded helper and reserve anchors above, including `wbBoardJump(id, {onMiss, resolveEntry})` and its post-admission frozen-target behavior.
2. **Geometry seam (`BoardViewport`/`BoardScroll` + surface-aware topic landing):** Apply the Class A-only supersession in (10902); preserve the earlier runway, clamping, hydration and Class B/C alignment contracts.
   - Add explicit opt-in `alignBottom` handling in outer viewport model/frame (`targetTopForIndex`, `select`, `vpComputeFrame`, flow-mode key jump) computing bottom alignment `Y + H - B` against usable reading band `[T, B]` (clamped safely to scroll extent; short cards `H <= B - T` remain unclipped with `top >= T` where extent permits; tall cards align bottom directly above sticky bottom bar without double-counting an in-flow 36px footer or oscillating with pager IO).
   - Add surface-aware bottom landing for self-scrolling surfaces where `scrollerOf(topic)` walks parents: Overview live preview (`data-overview-live` topic element after mount/stub hydration, preserving node/placeholder lease), maximized topic sheet (`section.topic[data-max]`, including mobile `<=640px` insets), and docked `.gal-pbody` (`cards-unit.js`).
   - Use the destination footer state when determining `B`; a source-topic stuck bar may still report a 36px dock reserve while the destination footer is in flow and counted in `H`. Test a jump from such a source with no 36px gap or pager-driven second move. Short topics use the same `Y + H - B` candidate, clamped to scroll extent, and remain fully visible where extent permits.
   - Support one-shot late-height settling when a Class A target unfolds, hydrates from a virtual stub, or loads lazy history/media, cancelling cleanly on user scroll/generation change and handing off to normal Class C reading-position preservation (never continuous SSE bottom-follow).
3. **Class A call-site wiring (strictly excluding exceptions, Class B, and Class C):**
   - Rail & dial (`dashboard-board-dial.js`, `dashboard-board-anchor.js`): pass `alignBottom: true` on topic-card picks/steps/scrubs only (not non-topic `bcards` or cold settle).
   - Overview (`overview.js`, `overview-cards.js`): pass `alignBottom: true` on `commitLand` card exit/confirm/agent jump and initialize live preview at bottom after mount/stub fill.
   - Topic-only native links & `wbBoardJump` (`dashboard-frames-nav.js`): pass `alignBottom: true` only under the `isTopic` branch while preserving `onMiss`, `resolveEntry`, and the existing gate/cancellation lifecycle.
   - `wref` / `effectJump` / `doc-frame` (`dashboard-conv-navigation-history.js`, `doc-frame.js`): pass `alignBottom: true` strictly when `id === topicID` (never when a missing exact `q=`/`e=`/`p=` target falls back to its topic).
   - Topic search (`dashboard-tracker-palette.js`, `command-modal-search-flow.ts` if needed): pass `alignBottom: true` only when `row.kind === "board-topic"` (keep `board-body`/panel/entry/item on Class B and `seekPalette`).
   - Notifications / `#ws-topic=` / cached shell topic-hash reopen (`dashboard-notifications.js`, `dashboard-composer-references.js`, `dashboard-shell-host.js`): pass `alignBottom: true` on reveal-only topic navigation and explicit topic-hash cached reopen (never on note-edit flows or no-target session/tab return).
   - Standalone (non-dashboard) whiteboard `#topic` hash entry (`wswhiteboard/assets/form.js` / standalone navigation): align topic-only `#topic` document jumps with Class A bottom-first landing on initial explicit topic hash, `hashchange`, and already-current topic hash link click. Do not replay landing on script re-execution; test explicit-hash reload without competing scroll restoration and preserve no-target reload reading restoration. Keep Class B `item`/`check`/`p` clicks unchanged.
   - Keep `titleClick` (`alignTop: true`), `boardHome` / global top pill arrow, all 17 Class B paths, and all Class C restore/update paths strictly untouched.
4. **Verification:** Run the commands below from `agents-plugin-tool/`.
   - Unit (`node:test`) updates and new tests in `agents-plugin-tool/internal/wsdashboard/testdata/`:
     - `board-viewport-model.test.cjs`: tall vs short `alignBottom` math, extent clamping, reading-band reserve, late-height settling, generation cancellation.
     - `board-anchor.test.cjs`, `board-navigation.test.cjs`, `board-dial-and-preview.test.cjs`, `board-reading-store.test.cjs`, `title-click-scroll-top.test.cjs`, `board-scroll-stability.test.cjs`, `board-scroll-update-boundary.test.cjs`: full Class A matrix + Class B negative-leak tests (including missing-target fallback & footer latest-message button) + Class C restore/SSE stability + explicit top-return tests. Update pre-existing top/center assertions ONLY where they strictly tested Class A routes.
     - Run the eight named fixtures explicitly: `node --test internal/wsdashboard/testdata/{board-viewport-model,board-anchor,board-navigation,board-dial-and-preview,board-reading-store,title-click-scroll-top,board-scroll-stability,board-scroll-update-boundary}.test.cjs`. The package-wide fixture runner is `npm --prefix frontend run test:node`; `npm --prefix frontend test` runs the separate TS/testwait suite (`frontend/package.json#L8-L9`, `frontend/test-node-suites.mjs#L1-L12`).
   - Build & typecheck (if TS touched): `node frontend/build.mjs`, `npm --prefix frontend run typecheck`, `npm --prefix frontend test`.
   - Browser (`//go:build browser`, Playwright headless, `WS_REQUIRE_FRONTEND_BUILD=1`, local non-exclusive `ws/exec.locked`):
     - `go test -tags browser ./internal/wsdashboard -run '^(TestCenterNavigationBrowser|TestWrefProductionBrowser|TestBoardCenterAnchorBrowser|TestBoardReadingRestoreBrowser|TestBoardScrollStabilityBrowser|TestBoardScrollUpdateBoundaryBrowser|TestBoardOverviewTranslucentOverlayBrowser|TestBoardTopicMaximizeBrowser|TestBoardSnapDeckP2Browser|TestBoardSnapDeckFeelBrowser|TestBoardLatestFooterBrowser)$'`
     - `go test -tags browser ./internal/wswhiteboard -run '^(TestAskJumpBarBrowser|TestPillGrowBrowser|TestReplyPairBrowser|TestPanelNavTopAlignBrowser)$'`
     - Explicit browser assertions covering the 5 runtime items from audit panel `p888`: standalone `#topic` hash jump, CSS `scroll-padding-top`/`scroll-margin-bottom`/`overflow-anchor` interaction, sticky reply/footer reserve accuracy (no double-counting/oscillation), mobile `<=640px` maximized sheet geometry, and zero focus auto-scroll side effects.
   - Harness guard: `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`.

### Result (9634e09dca) - 2027-01-01

Explicit topic navigation now places the destination bottom at the usable reading edge, clamped to the available scroll range. Rail, dial, Overview, topic references, search, notifications, cached shell and standalone topic hashes opt in. Live previews, maximized sheets and docked panes scroll locally. The landing calculation excludes a stale source dock and counts an in-flow destination footer once. Exact targets, including fallback and the latest-message resolver, explicit top returns and reading restores retain their existing behavior. T0 against `v0.57.1` (`60208b08d968`), with no wire, hash format or persisted state change.

The first correctness review caught a short closed topic drifting below the viewport as preceding virtual cards mounted. `9977283040` measures the new window once and uses existing geometry passes to account for changes above the destination before returning control to the reading anchor. `9634e09dca` covers all 45 production topic activations across open, paginated closed and lazy boards. The pre-repair control failed on the first closed click at 931px against a 914px edge with 45px of available scroll.

- Built 111 frontend bundles. Package asset checks, 19 Go guards including the harness-name check, 245 tests across the eight named Node fixtures and both focused dial and Overview browser cases passed. Frontend verification passed 12,044 tests with three optional composer Chromium skips and zero warnings.
- Headless whiteboard passed 5/5. Dashboard passed 14/18 including 45/45 topic activations, the 640px sheet and six footer deltas covering the post-admission target change and single scroll. The same four failures reproduced on `3461cbec89` and the final code. P2 kept the gallery popup visible, Feel reported 8333 vs 8349 and four idle frames vs zero, Center lacked the recap link to `#item-15`, and the existing Wref closed `item-42` click missed focus. No thresholds, allow-list entries or baselines changed.
- Four independent large reviewers cleared the cumulative range through `9634e09dca` after checking the repair. Five minor follow-ups remain in the fit review, including simultaneous target and neighboring frame loads and keyboard fold changes during a delayed frame.
