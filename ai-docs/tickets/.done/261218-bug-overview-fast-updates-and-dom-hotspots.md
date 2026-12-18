---
title: "'한 눈에 보기' 고속 부분 갱신 유지·목록 가상화 및 대형 DOM 전역 스캔 제거"
related: [261218-bug-companion-sky-bake-stall-and-overlay-yield]
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 3e69c4263dbecd26
sage-review-design-reviewed: 3e69c4263dbecd26
completed: 2026-12-19
---

# Keep Overview Fast Delta Updates, Virtualize the List, and Remove Large-DOM Global Scans

## Background

This is the follow-up ticket split from the 2026-12-18 12:54 KST Overview slowdown fix per (6017)=a. It covers the trace's #2 hotspots (~1.0–1.3s across a 9.15s Chrome Performance trace: 675ms UpdateLayoutTree, 304ms Layout, 631ms forced reflows, 411ms querySelectorAll, 256ms getBoundingClientRect, 358ms overview.js:showPreview, 169ms inOverlayDraft, 154ms shell-bridge dim/post, connected DOM 98k->142k).

Verified code sites in this checkout (post-b755c1d61758):

1. **Overview open disables keyed JSON delta updates and falls back to whole-board replacement.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js:466` defines `boardJsonPrepare`; at `:470` it reads `WsOverview.holding()`, and at `:477` it increments `boardJsonStats.slowReasons.overview` and returns `null`.
   - `dashboard-board-json.js:421-428` defines `boardJsonSection`, which resolves pinned/docked topics, `anchorNode("t:" + name)`, and `virtualFindTopic(name)`, but does not resolve the live moved preview node.
   - `dashboard-board-json.js:625-632` runs the whole-board fallback `swap("board", hash, input, true)` and legacy `morphBoard` when keyed shell, topic, or order reconciliation marks the update as fallback (`dashboard-board-json.js:619-632`).
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js:503` defines `morphBoard`; `:511-513` and `:547-553` track the Overview live node and inert placeholder identity, and `:224-231` runs `morphBoard` then `patchOverviewPreview`.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js:544-625` defines `patchOverviewPreview`; `:545-547` resolves `WsOverview.previewNode()` and only the active previewed topic is admitted while Overview holds the board (`:541-543`).
   - `agents-plugin-tool/internal/wsdashboard/assets/overview.js:517-576` defines `refresh()`; it rebuilds badges and context items for every board item through `syncCardEl()` on every refresh, while caching cards and rows and creating a row only when first seen. `overview.js:362-393` (`populateChips`) clears the badge box and creates new SVG/span badges, and `overview.js:394-429` (`syncCardEl`) clears `_contextList.textContent` and recreates up to 16 context divs (`:153` caps context to 16) plus badges on every apply.

2. **Whole-document / large-subtree scanners drive forced layout and query costs.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js:465-476` defines `dim()`, `:477-500` defines `toastOverlap()`, and `:501-547` defines `post()`; these use document-wide `q()` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js:51` is `(el || doc).querySelectorAll(sel)`), plus `getComputedStyle` and `getClientRects` per candidate.
   - `dashboard-shell-bridge.js:563-567` registers a `MutationObserver` on `doc.body` with `{ subtree: true, attributes: true, attributeFilter: ["open", "hidden"] }` at `:567`, so board `<details>`/hidden churn repeatedly queues `post()`/`dim()`. Existing feature-owned listeners (`ws-overview`, `ws-audit`, `ws-stage-fill`) are at `:557-559`.
   - `agents-plugin-tool/frontend/src/ws-overlay-broker.ts:63-77` defines the selector (`:63`), `scan()` with document `querySelectorAll(selector)` (`:64-67`), and a document-element mutation subscription (`:68-77`); the callback at `:73-75` checks `el.matches(selector) || el.querySelector(selector)` without a tag prefilter.
   - `agents-plugin-tool/frontend/src/lib/overlay-maximize.ts:11-12,14,20,30-49` defines `selector`/`owners`, queries document-wide, subscribes on `doc.body` with `attributeFilter: ["data-max", "data-float", "hidden"]` (`:30-32`), and uses a tag prefilter at `:45`. Both modules share `getDocumentMutationHub` (`agents-plugin-tool/frontend/src/lib/document-mutation-hub.ts:286`; hub factory at `:180`).
   - `agents-plugin-tool/frontend/src/lib/overlay-mutations.ts:2-10` implements `inOverlayDraft` as an ancestor walk that tests `el.matches(...)`, every class, and every attribute per node; `:12-14` defines `changedElements`.
   - `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js:273-288` defines `viewport()`; `:281` runs document-wide `querySelectorAll('.tophead, .bc-hd')`, filters `rendered`, and reads `getComputedStyle` plus rects per head on every capture. `keep()` is at `:506-560` and calls `viewport(scroller)` via `inspect` at `:509`. Existing layout-generation cache patterns are `overflowStyles` / `layoutGen` at `:170-172` and `overflowYOf` at `:209-216`.

3. **Overview refresh/positioning interleaves reads and writes and forces layout.**
   - `agents-plugin-tool/internal/wsdashboard/assets/overview.js:461-494` defines `positionOverlay()`: it calls `getBoundingClientRect` at `:464`, `:466`, and `:475`, and `getComputedStyle` at `:476`, then writes CSS custom properties and attributes at `:484-492`.
   - `overview.js:159-168` defines `lockedHeight()`: `:160` calls `node.getBoundingClientRect()` before checking the BoardViewport height cache at `:162-166`. `showPreview()` at `:315-333` calls `lockedHeight(node)` at `:322` and `WsBoardAnchor.settle()` at `:330`. `anchorSettle` is defined in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js:288` and exported through `settle` at `:364`.
   - `overview.js:517-576` (`refresh`) reads scroll/focus/positions and writes DOM in one loop (`:519-566`) and calls `positionOverlay()` at `:575`. `overview.js:610-611` wires `ResizeObserver` directly to `positionOverlay` without consuming `borderBoxSize`.
   - `overview.js:13` defines `PREVIEW_DELAY = 120`; `overlayPointerMove` at `:577-593` schedules `showPreview` after that delay. Stub hydration runs through `overview.js:334-341` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js:44,354,365`.

4. **Full-viewport and panel backdrop blur.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css:7` has `.d-ov-scrim` with `backdrop-filter: blur(4px)`; `:8` has `.d-ov-panel` with `backdrop-filter: blur(12px)`.

5. **Preserved invariants from b755c1d61758.**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:582-583` wires `pill.apply = boardApplyPending` and `pill.beforeNavigate = boardBeforeNavigate`; `:588-608` defines `boardApplyPending` with lifecycle-only deferral while Overview is holding; `:613-640` defines `boardBeforeNavigate` so edit/selection/composition/drag holds never block navigation.
   - `agents-plugin-tool/internal/wsdashboard/overview_focus_test.go:8-31` asserts the source-string contract (dismiss/teardown order, `wbPill.beforeNavigate` gate, retired helpers absent, `window.wbPill.apply` not used by Overview navigation).
   - Overview leaves BoardViewport active/non-suspended (Quick Look moves only the live card to `#bgal` while an inert height-locked placeholder holds its slot; see `dashboard-overview.css:1-5` and `overview.js:273-333,`:894-956).

## Decisions

- **(6017)=a Split the 2026-12-18 12:54 KST Overview slowdown fix into two tickets:** This follow-up ticket addresses the #2 hotspots (~1.0–1.3s across a 9.15s Chrome Performance trace: 675ms UpdateLayoutTree, 304ms Layout, 631ms forced reflows, 411ms querySelectorAll, 256ms getBoundingClientRect, 358ms overview.js:showPreview, 169ms inOverlayDraft, 154ms shell-bridge dim/post, connected DOM 98k->142k).

- **(6032)=a Keep keyed JSON delta updates enabled while Overview is open:** Use preview-aware section resolution preferring `WsOverview.previewNode()`, keeping Quick Look's moved live topic and inert `#bcol` placeholder invariant intact, with per-topic fallback instead of destructive whole-board replacement. Pair this with coalesced, diffed `WsOverview.refresh()` so Overview stays live and fast without falling back to slow legacy `morphBoard`.
  Rejected: (6032) Option B — defer all background board updates until Overview closes.

- **(6033)=a Remove both Overview backdrop blurs:** Remove the full-viewport scrim `backdrop-filter: blur(4px)` and panel `backdrop-filter: blur(12px)` in `dashboard-overview.css`, replacing them with a clean tonal scrim and translucent surface tokens matching `dashboard-style.md` (`--hud-glass` precedent, no blur mandate; `ai-docs/manuals/dashboard-style.md:109`).
  Rejected: (6033) Option B — drop scrim blur only and keep panel blur; (6033) Option C — keep both blurs.

- **(6034)=a Keep hover Quick Look with a raised dwell debounce and lower swap churn:** Keep hover Quick Look, raise the hover dwell debounce to 240ms requiring pointer rest (6038; within the confirmed ~220–250ms range), skip redundant full-board `anchorSettle` on preview swaps when no structural board change occurred, and ease/defer immediate full stub hydration churn on rapid pointer sweeps.
  Rejected: (6034) Option B — switch Quick Look to explicit click/keyboard only.

- **(6035)=ok Technical architecture settled:**
  - Phase-split `overview.js` `refresh()` and `positionOverlay()` to strictly uphold Read -> Compute -> Write (`ai-docs/manuals/frontend-authoring.md:109-131`): compute the card-sync plan in the read phase, apply DOM writes in the write phase, run `positionOverlay` in the read phase (reusing `ResizeObserver` `borderBoxSize`), and reorder `lockedHeight()` to check the BoardViewport height cache BEFORE `getBoundingClientRect()`.
  - Diff instead of rebuild in `syncCardEl()`: reuse badge and context-list DOM nodes gated on per-topic `data-th` hash instead of clearing `textContent = ""` and recreating up to 16 context divs + badge spans on every board apply; virtualize/window the Overview tile list so opening Overview on a 100+ topic board keeps connected DOM bounded.
  - Replace the 3 whole-document 140k-node scanners:
    1. `dashboard-shell-bridge.js`: remove the `document.body` subtree `open`/`hidden` `MutationObserver` false-positive loop (which board `<details>`/hidden churn constantly fires into `dim()`/`post()` doc-wide `querySelectorAll` + `getComputedStyle`); switch to feature-owned event dispatches (extending the existing `ws-overview` pattern) and/or narrowly scoped modal/backdrop containers + cached element tracking.
    2. `agents-plugin-tool/frontend/src/ws-overlay-broker.ts`, `agents-plugin-tool/frontend/src/lib/overlay-maximize.ts`, `agents-plugin-tool/frontend/src/lib/overlay-mutations.ts`: use explicit `registerFrame` / `data-max` event hooks with cheap body direct-child fallback, add a tag prefilter to `overlay-broker` (matching `overlay-maximize`), and skip deep `inOverlayDraft` ancestor walks for non-draft board mutations.
    3. `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js`: replace whole-document `querySelectorAll('.tophead, .bc-hd')` per `keep()` capture with a maintained sticky-head index or `layoutGen`-keyed cache (matching the existing `overflowStyles` cache pattern).
  - Preserve ALL b755c1d61758 invariants verbatim: `wbPill.beforeNavigate` / `boardBeforeNavigate` split so edit/selection/composition holds never block navigation; lifecycle-only deferral in `boardApplyPending` while holding; `overview_focus_test.go` source-string contract; BoardViewport non-suspension while Overview is open.
  - Regression and performance gates (unified wait criteria / zero `jstestwait` baseline additions per `testing.md` and `frontend-authoring.md`):
    1. Overview-open keyed JSON delta test proving `slowReasons.overview` stays 0 on normal keyed updates while Quick Look's live node and placeholder remain intact and non-previewed topics patch cleanly without whole-board fallback.
       Include a topic-order permutation while Quick Look is active, membership/shell structural reconciliation, non-previewed tile content freshness after keyed completion, and preservation of preview focus/holds/scroll (6039/6041).
  2. Overview-at-scale DOM residency and incremental refresh test (tile virtualization + card/context reuse without full rebuild).
       Cover same-hash stub hydration and source-presence changes alongside unchanged-card reuse, local badge and preview updates (6040).
  3. Forced-layout attribution / phase-split verification for `overview` `refresh`/`positionOverlay` and shell-bridge `dim`/`post`.
    4. Negative test proving board `<details open>` and `hidden` attribute churn triggers ZERO shell-bridge `dim`/`post` rescans, and `overlay-broker`/`maximize` perform zero `querySelector` sweeps on board-region mutations.
       Preserve scoped discovery for a frame nested in a newly added body wrapper; replace obsolete global-query/body-observer assertions (6042).
  5. Sticky-head index parity test for `stream-view` `keep()` captures.
  - Verification plan per `frontend-authoring.md` and `live-ui-workflow.md` fast-verification policy: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`, targeted untagged Go tests (`./internal/frontendcontract`, `./internal/wsdashboard`, `./internal/wswhiteboard`), targeted `-tags browser` tests for overview/board-json/shell-bridge (never unfiltered `-tags browser`), and live-source visual check for the tonal Overview scrim/panel. Never hardcode remote build-host names in the ticket.

- **Compatibility tier: T0 transparent:** Frontend JS/TS/CSS assets and tests only; no MCP tool, wire protocol, or persistent store schema changes.

- **(6036) Shell overlay tracking:** Use feature-owned lifecycle events plus cached candidate elements with narrowly scoped attribute observers for legacy modal/backdrop owners; retire the body-subtree observer and repeated document-wide candidate queries. Rejected: events alone, because existing legacy owners must retain dim/popover parity; broad subtree fallback, because it reintroduces board churn. Candidate registration/removal must cover every selector family used by dim/post/toastOverlap, including dynamic owners and session teardown.
- **(6037) Sticky-head discovery:** Use a maintained sticky-head membership index, seeded once per document and updated on relevant subtree insertion/removal and selector-membership changes, with disconnected entries removed and scroller containment checked at capture. Keep visibility/style/geometry reads current in the read phase; cache membership only. Rejected: a layoutGen-only query cache, because resize/overlay generations would still trigger repeated large-subtree discovery and current generations do not cover child insertion/removal.
- **(6038) Hover dwell tuning:** Set pointer-rest dwell to 240ms, within the confirmed 220–250ms range. Rejected: retaining 120ms, which admits rapid sweep churn; 240ms is a technical starting value within the approved policy, not a measured optimum. Preserve keyboard navigation and test pointer-motion restart/cancellation.

- **(6039) Preview-aware ordering:** Content patches target the moved live node; keyed ordering uses its inert placeholder as the topic slot, including permutations. Preserve structural reconciliation for membership and shell changes. Rejected: resolving only boardJsonSection, because `frontend/src/board-json/patch.ts:496-534` independently checks ordering slots and otherwise falls back to whole-board replacement.
- **(6040) Card freshness includes source availability:** Combine topic hash with hydration/source-presence invalidation; retain independent local badge and preview updates. Rejected: hash-only freshness, because `dashboard-board-stub.js:361-398` installs hydrated content under an unchanged hash and Overview requests synchronization after hydration (`overview.js:198-200,334-340`).
- **(6041) Keyed completion synchronization:** Wire coalesced Overview refresh and preview placeholder synchronization into keyed completion (`dashboard-board-json.js:634-658`), preserving focus, holds and scroll position. Rejected: relying on the legacy refresh call (`dashboard-board.js:337-345`), which keyed application bypasses.
- **(6042) Behavioral scanner regression coverage:** Replace obsolete body-observer and document-query-count assertions with scoped-discovery and behavioral-parity tests; keep direct-body wrappers containing frames discoverable by inspecting only the added subtree. Extend sticky-head tests for membership and document-order changes and nested-scroller navigation. Rejected: preserving retired implementation solely for test assertions (`shell-post-layout.test.cjs:63-65,108-137`, `overlay-mutations.test.ts:136-158`, `view_kit_test.go:126-129,254-283,434-452`).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Compatibility:** Tier T0 client-side `wsdashboard`/`wswhiteboard` JS/TS/CSS assets and tests only; no MCP tool, protocol, stored shape, or config manifest change.
- **Preserve b755c1d61758 contracts:** Keep the `wbPill.beforeNavigate` / `boardBeforeNavigate` split so edit/selection/composition holds never block navigation, keep lifecycle-only deferral in `boardApplyPending` while holding, keep the `overview_focus_test.go:8-31` source-string contract, and keep BoardViewport active/non-suspended while Overview is open. Keep Quick Look's moved live topic and inert `#bcol` placeholder identity invariant intact.
- **Read/Write ordering:** Follow the Read -> Compute -> Write scheduler contract in `ai-docs/manuals/frontend-authoring.md:109-131`; read callbacks must not write DOM/style/attributes, and write/raw scroll/pointer/mutation listeners must not query layout geometry.
- **Testing rules:** Follow the unified wait criteria in `ai-docs/manuals/testing.md`; every new or modified test must run independently in isolation with no order or shared-state dependence. Do not add new `time.Sleep`, fixed `page.waitForTimeout` sleeps, per-test timeout literals, or `jstestwait` baseline rows; use condition-based waits and inherited harness budgets. Run `-tags browser` tests only with targeted `-run` filters, never unfiltered per-ticket browser sweeps.
- **Performance measurement:** Validate DOM residency against the budget fixture ceilings in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json:172-201` and record measured before/after trace attribution for the named hotspots.
- **Host neutrality:** Never hardcode remote build-host names in this ticket, commits, or test commands.

## Prior Art

- Feature-owned shell event pattern already exists in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js:557-559` (`ws-overview`, `ws-audit`, `ws-stage-fill`).
- Layout-generation-keyed caches exist in `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js:170-172` and `:209-216` (`overflowStyles` keyed by `layoutGen`, class, and style).
- Existing Overview/board test harnesses to extend: `agents-plugin-tool/internal/wsdashboard/testdata/overview-translucent-overlay.browser.cjs`, `board-json-live.browser.cjs`, `board-json-metrics.browser.cjs`, `board-hold-header-overview-rail.browser.cjs`, `shell-post-layout.test.cjs`, `agents-plugin-tool/internal/wsdashboard/overview_focus_test.go`, `agents-plugin-tool/internal/wsdashboard/overview_focus_browser_test.go`, `agents-plugin-tool/internal/wsdashboard/overview_browser_test.go`, `agents-plugin-tool/frontend/src/lib/overlay-mutations.test.ts`, `overlay-presentation.test.ts`, `overlay-protocol.test.ts`, and `agents-plugin-tool/internal/wswhiteboard/stream_script_test.go`, `stream_lazy_target_test.go`, `stream_residency_test.go`.
- Existing virtualized board machinery lives in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (`virtualStashUpdate` at `:900`, `virtualFindTopic` at `:1143`), `dashboard-board-anchor.js` (`windowInfo`/`releaseNode` exposed at `:361-362`), and `dashboard-board-stub.js`.

## Prior Decisions

- 261218-bug-whiteboard-edit-hold-nav-freeze-and-pressed-option-conflict (2026-12-18, commit): "Decouples whiteboard navigation from edit-hold byte acknowledgment" — bearing: supports
- 7861fd573a (2026-12-18, commit): "one-argument Quick Look must not apply boardLatest over real edit or selection holds" — bearing: supports
- f90c8426f1 (2026-12-17, commit): "Phase 3 requires one scroll owner across keyed changes and mixed legacy fallback." — bearing: supports
- 0bd50da78b (2026-12-17, commit): "Keep the wire contract, existing frame promotion, range lifecycle and scroll scheduler intact." — bearing: supports
- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-18, commit): "Single overlapping file (jstestwait-baseline.tsv) has disjoint row removals only; TestJSTestwaitRatchet PASS." — bearing: supports
- 261207-feat-wb-overview-closed-topic-divider (2026-12-07, commit): "closed topics sat below active ones with identical row spacing in the whiteboard Overview, making the active/closed boundary hard to scan." — bearing: supports
- d246cb8288 (2026-12-05, commit): "backend JSON is authoritative and locale tables belong to the following leaf." — bearing: supports
- 892bc5d9e0 (2026-11-29, commit): "Split dashboard-lifecycle.js (105,763 B) into 5 contiguous files" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js, agents-plugin-tool/internal/wsdashboard/assets/overview.js, agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js, agents-plugin-tool/frontend/src/ws-overlay-broker.ts, agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js |
| scope.surface | cross-module | dashboard, frontend overlay, and whiteboard asset modules named in Phase 1 |
| scope.new_public_symbol | no | Phase 1 changes internal refresh, patch resolution, observer scoping, and list rendering without a new exported symbol |
| scope.new_type_contract | no | Phase 1 changes implementation behavior without a new type or signature |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/overview-translucent-overlay.browser.cjs, agents-plugin-tool/internal/wsdashboard/overview_focus_test.go, agents-plugin-tool/frontend/src/lib/overlay-mutations.test.ts, agents-plugin-tool/internal/wswhiteboard/stream_script_test.go |
| complexity.reuse_points | confirmed | boardJsonSection, WsOverview.previewNode, boardJson keyed patch path, getDocumentMutationHub, and layoutGen caches named in Phase 1 |
| complexity.side_effect_risk | moderate | Quick Look moves the live board node while an inert placeholder retains its slot |
| risk.correctness | high | Phase 1 must preserve keyed delta identity, navigation gates, and the retained b755c1d61758 contracts |
| risk.fit | high | Phase 1 spans dashboard rendering, frontend overlays, and whiteboard scroll capture under existing scheduler and residency contracts |
| risk.test | high | Phase 1 requires browser, residency, forced-layout attribution, and targeted wait-criteria gates |
| risk.security_or_contract | moderate | T0 client-only scope, but shell layout payloads and source-string contracts constrain the change |

## Phases

### Phase 1: Keep Overview fast and live, virtualize its list, and remove global DOM scan hotspots

Implement the settled Decisions (6017)=a, (6032)=a, (6033)=a, (6034)=a, and (6035)=ok within this ticket's follow-up scope.

1. **Preview-aware keyed JSON delta updates while Overview is open (6032).**
   - Keep `boardJsonPrepare` keyed updates active while `WsOverview.holding()` is true instead of returning `null` at `dashboard-board-json.js:477` / incrementing `slowReasons.overview`.
   - Extend `boardJsonSection` (`dashboard-board-json.js:421-428`) to resolve a previewed topic through `WsOverview.previewNode()` (with the inert `#bcol` placeholder preserved), keeping the moved live node and placeholder identity invariants from `dashboard-board-mount.js:544-625` and `dashboard-board.js:224-231,511-513,547-553`.
   - Use per-topic fallback for any topic that cannot patch safely rather than destroying the board through `swap("board", hash, input, true)` at `dashboard-board-json.js:625-632`; keep normal keyed delta updates at `slowReasons.overview === 0`.
   - Separate preview content identity from ordering identity: update `frontend/src/board-json/patch.ts` ordering-slot resolution to use the inert placeholder for Quick Look permutations (6039); preserve structural membership/shell reconciliation.
   - On keyed completion, synchronize the preview placeholder and enqueue Overview refresh, preserving focus, holds and scroll (6041).
   - Make `WsOverview.refresh()` coalesced and diffed so repeated board updates while Overview is open merge and apply without redundant full rebuilds.

2. **Overview refresh/positioning Read -> Compute -> Write split, card reuse, virtualization, and hover behavior (6032/6034/6035).**
   - Phase-split `overview.js` `refresh()` (`:517-576`) and `positionOverlay()` (`:461-494`) per `frontend-authoring.md:109-131`: compute the card-sync plan in the read phase, apply DOM writes in the write phase, run `positionOverlay` in the read phase, and let its `ResizeObserver` (`:610-611`) reuse `borderBoxSize`.
   - Reorder `lockedHeight()` (`overview.js:159-168`) to check the BoardViewport/windowInfo height cache BEFORE calling `getBoundingClientRect()`.
   - Diff instead of rebuild in `syncCardEl()` (`:394-429`) and `populateChips()` (`:362-393`): gate updates on per-topic `data-th` plus hydration/source-presence invalidation (6040), retain independent local badge/preview updates, and reuse badge and context-list DOM nodes instead of clearing `textContent = ""` and recreating up to 16 context divs and badge spans on every apply.
   - Virtualize/window the Overview tile list so opening Overview on a 100+ topic board keeps connected DOM bounded while preserving focus/roving, closed-topic separator, and scroll restoration behavior.
   - Keep hover Quick Look; raise `PREVIEW_DELAY` (`:13`) / `overlayPointerMove` dwell debounce to ~220–250ms requiring pointer rest; skip redundant full-board `anchorSettle` in `showPreview()` (`:330`) when no structural board change occurred; ease/defer immediate full stub hydration churn on rapid pointer sweeps.

3. **Remove the three whole-document 140k-node scanners (6035).**
   - `dashboard-shell-bridge.js`: remove the `doc.body` subtree `open`/`hidden` `MutationObserver` at `:567` that fires `dim()`/`post()` for board `<details>`/hidden churn. Replace with feature-owned event dispatches extending the existing `ws-overview`/`ws-audit`/`ws-stage-fill` pattern (`:557-559`) plus cached candidate tracking and narrowly scoped legacy-owner observers per (6036); keep `dim()` (`:465-476`), `post()` (`:501-547`), and `toastOverlap()` (`:477-500`) results intact.
   - `agents-plugin-tool/frontend/src/ws-overlay-broker.ts` (`:63-77`), `agents-plugin-tool/frontend/src/lib/overlay-maximize.ts` (`:11-49`), and `agents-plugin-tool/frontend/src/lib/overlay-mutations.ts` (`:2-10`): use explicit `registerFrame` / `data-max` event hooks with a cheap body direct-child fallback; add a tag prefilter to `overlay-broker` matching `overlay-maximize` (`:45`); skip deep `inOverlayDraft` ancestor walks for non-draft board mutations.
   - Replace retired observer/query-count assertions in `shell-post-layout.test.cjs` and `overlay-mutations.test.ts` with behavioral parity and scoped wrapper-discovery coverage (6042).
   - `agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js`: replace whole-document `querySelectorAll('.tophead, .bc-hd')` in `viewport()` (`:281`) per `keep()` capture (`:506-560`) with the maintained sticky-head membership index specified in (6037), keeping per-capture visibility and geometry fresh.

4. **Tonal Overview surfaces without backdrop blur (6033).**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css`, remove `.d-ov-scrim` `backdrop-filter: blur(4px)` (`:7`) and `.d-ov-panel` `backdrop-filter: blur(12px)` (`:8`), replacing them with a clean tonal scrim and translucent surface tokens matching `dashboard-style.md` (`--hud-glass` precedent at `dashboard-style.md:109`, no blur mandate).
   - Run a live-source visual check of the resulting tonal Overview scrim/panel; no new blur fallback.

5. **Preserve b755c1d61758 invariants (6035).**
   - Keep `wbPill.beforeNavigate` / `boardBeforeNavigate` split semantics (`dashboard-board-staging.js:582-583,613-640`): edit/selection/composition holds never block navigation.
   - Keep lifecycle-only deferral in `boardApplyPending` while Overview holds (`dashboard-board-staging.js:588-608`).
   - Keep the `overview_focus_test.go:8-31` source-string contract and BoardViewport non-suspension while Overview is open; keep the moved live topic and inert `#bcol` placeholder invariant intact through all patch/refresh paths.

Verification boundary:

- **Regression and performance gates (6035):**
  1. Overview-open keyed JSON delta test proving `slowReasons.overview` stays 0 on normal keyed updates while Quick Look's live node and `#bcol` placeholder remain intact and non-previewed topics patch cleanly without whole-board fallback.
  2. Overview-at-scale DOM residency and incremental refresh test (tile virtualization + card/context reuse without full rebuild; use a 100+ topic board and check connected DOM stays bounded, plus parity with `composite-budget.json` ceilings at `:172-201`).
  3. Forced-layout attribution / phase-split verification for `overview.js` `refresh`/`positionOverlay` and `dashboard-shell-bridge.js` `dim`/`post`.
  4. Negative test proving board `<details open>` and `hidden` attribute churn triggers ZERO shell-bridge `dim`/`post` rescans, and `overlay-broker`/`overlay-maximize` perform zero `querySelector` sweeps on board-region mutations.
  5. Sticky-head index parity test for `stream-view.js` `keep()` captures against the existing whole-document scan behavior, extending `view_kit_test.go` for membership changes, document-order changes and nested-scroller navigation (6042).
- **Required commands (run from `agents-plugin-tool` as applicable):**
  - `node frontend/build.mjs --install`
  - `npm run --prefix frontend verify`
  - `python3 scripts/generate-package-assets.py`
  - Targeted untagged Go tests: `go test ./internal/frontendcontract ./internal/wsdashboard ./internal/wswhiteboard`
  - Targeted `-tags browser` tests for overview/board-json/shell-bridge using specific `-run <TestName>` filters (never unfiltered `-tags browser` sweeps)
  - Live-source visual check for the tonal Overview scrim/panel
- **Wait and isolation rules:** Use the unified wait criteria from `testing.md` and `frontend-authoring.md`; do not add `jstestwait` baseline rows; keep every new/edited test independently runnable in isolation. Report exact commands and pass/fail output in the phase Result; leave broader unfiltered suites to integration/review sweeps.

### Result (db4d26d1c4) - 2026-12-18

Implemented client-only T0 changes from `d5dfdc1c18` through `1ccdb03373`. Keyed JSON updates patch the live Quick Look topic and order its inert slot (`0f234a32be`, `10622aeb7a`). Overview now coalesces layout work, reuses windowed rows, waits for pointer rest and renders without blur (`6d6d7a932b`, `ed2db6f9a9`). Cached shell owners, scoped frame discovery and a sticky-head index replace global scans (`609477c85a`, `a1fb444f34`, `b56e2624c0`). Navigation holds and BoardViewport remain live.

Independent large correctness, fit, test and performance reviews covered the initial candidate through `db4d26d1c4` (R1) and the repair range through `1ccdb03373` (R2). R2 cleared inline focus and scheduled agent fitting (`2dc359d7b9`), lazy nested shell owners (`7339d63132`) and keyboard navigation across unmounted rows (`1ccdb03373`). The lead deferred Minor FIT-001, a possible shared single-topic restoration helper at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js:635`.

Verification from `agents-plugin-tool/` at the repaired head

- `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check` passed, 92 bundles. One existing size flag on `remote-chat.mjs`, zero new warnings.
- `npm run --prefix frontend verify` passed both typechecks and frontend contracts, 7,067 tests passed, three opt-in Chromium skips. Three retired allowances lowered the debt ceiling from 246 to 243.
- `node --test internal/wsdashboard/testdata/shell-post-layout.test.cjs internal/wsdashboard/testdata/overview-preview-shape.test.cjs` passed 8/8.
- `go test -count=1 -v -timeout 30m -run '^Test(TicketMapPageIntegration|JSTestwaitRatchet|TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wsdashboard ./internal/frontendcontract ./internal/wstestutil` passed 4/4 with no new wait baseline rows.
- `go test -count=1 -v -timeout 30m -tags browser -run '^Test(ShellPostLayout|OverviewFilterContracts|OverviewRelatedAgentsBrowser|OverviewAgentsSpinnerBrowser|BoardOverviewTranslucentOverlayBrowser|BoardJSONLiveBrowser)$' ./internal/wsdashboard` passed 6/6, including WebSocket and SSE, 14 related-agent and 18 overlay cases.

Earlier verification and integration limits

- Live-source Chromium in dark and light showed a filled, blur-free panel. The 128-topic trace reduced mounted cards from 128 to 18, connected elements from 5,139 to 3,277 and card synchronizations from 3,072 to 144. Board churn caused zero shell or overlay scans. Eight captures shared one sticky-head seed. No forced layouts were attributed to Overview refresh, positioning, preview or shell dim/post.
- `go test -count=1 -v ./internal/frontendcontract ./internal/wsdashboard ./internal/wswhiteboard` passed frontendcontract and whiteboard. Dashboard hit the default timeout and base golden drift, since fixed upstream in `e50b08554c`. `go test -count=1 -v -timeout 30m -skip '^TestBoardJSONGoldenParity$' ./internal/wsdashboard` had 3,762 passes, eight skips and one stale Ticket Map assertion, repaired and verified above. Six wider browser failures reproduced on `d5dfdc1c18` (hold header, JSON metrics and rich content, both overlay broker cases, Overview shortcut).
- `go test -tags browser -count=1 -v -timeout 30m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` passed all DOM and forced-layout ceilings but failed the pre-existing opted-in idle callback budget on the branch based on `d5dfdc1c18` (481.1 ms vs 300 ms, 422/423 checks passed). Companion animation accounted for 110 of 112 callbacks. The lead checks this on an integrated `origin/develop` preview before push. Ceilings are unchanged.


## Resolution (2026-12-19)

Merged to develop at 5ca68f17d1ff8b1cbbb607c10883923ffaffe86a (v0.56.0 train); R2 4x :large clear (d96c1b8b-01-findings.md); FIT-001 deferred minor.
