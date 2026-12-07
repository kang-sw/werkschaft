---
title: "패널 전체화면 라이브 업데이트 시 깜빡임·닫힘 제거 (제자리 DOM 보존, 더블버퍼 스왑, 누락 닫힘 경로 보강)"
related:
  261206-feat-whiteboard-units-first-tail-projection-and-range-history: prerequisite; lands first - it edits timeline_view.go, dashboard-board.js, stream-navigation.js and the lazy history hydration this ticket builds on (Decision (2657))
blocked-by: 261206-feat-whiteboard-units-first-tail-projection-and-range-history
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: c3df15b3f2af2fc2
completed: 2026-12-07
---

# Whiteboard Panel Fullscreen: Zero-Flash Retention, Double-Buffered Swap, and Missed Close Paths

## Background

Commit `19af0d7c5` (`4f90ad8fa` and follow-up `5ddef8c95`) prevented maximized whiteboard panels (`[data-max]`) from dropping out of fullscreen when live whiteboard updates arrive by tracking logical panel identity (`topic` + `data-panel`) in `cards-sheet.js` and reapplying `[data-max]` to the newly rendered node.

However, in live dogfooding the entire maximized screen still visibly flashes ("깜-빡") whenever a live update lands on the topic. Source inspection identified three concrete frontend causes (`D/` = `agents-plugin-tool/internal/wsdashboard/assets/`, `W/` = `agents-plugin-tool/internal/wswhiteboard/assets/`):

1. **Same-topic update while maximized panel is unchanged (DOM & hidden-holder churn):** When a new `wb:log`, `wb:add`, or sibling panel changes the topic's hash, `morphBoard()` (`D/dashboard-board.js:499-503, 572-581`) replaces the topic's panel subtree (`D/dashboard-board-staging.js:159-171`). Even when an unchanged entry iframe is reused via `Element.moveBefore`, it is temporarily moved into a **hidden connected holder** without disconnecting from the document (agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js#L43-L60) and reinserted (`D/dashboard-board-staging.js:15-60`), while the enclosing `details.entry-panel` node is replaced and `cards-sheet.js:232-268, 313-317` reapplies `[data-max]`. This causes compositor flicker and loses outer panel DOM continuity.
2. **Maximized panel content updated (no double-buffer on entry frames):** When the maximized panel itself receives a new version (different `data-key` / `data-srcdoc` / mockup SHA), `D/dashboard-frames.js:85-108` immediately replaces the placeholder with a fresh unrendered `<iframe>`. Existing double-buffering (`frameGraftable()` in `D/dashboard-board-staging.js:83-95, 178-211`) explicitly excludes entry frames (it protects topic-body frames only), exposing a blank frame while the new iframe loads and paints.
3. **Diagram fullscreen modal direct overwrite:** `W/viewer.js:101-124` rebinds a live diagram fullscreen modal by directly overwriting `srcdoc` on the visible modal iframe without double-buffering.

Separately, the owner still saw fullscreen panels **close** during live board updates on a daemon that already contains `19af0d7c5` (`14379319a`). Source inspection at `0b5a08680` found three close paths `19af0d7c5` missed (not a regression of this ticket's Phase 1 scope); evidence lines are at that commit and will shift once the prerequisite lands, so locate them by the named functions:

4. **Empty lazy history gap, followed before history restore:** Served boards always render lazy history (`agents-plugin-tool/internal/mcp/dashboard_page.go:663`, `LazyHistory: true`), so a gap's `<template data-history-gap>` is empty (`W/page.tmpl:52`). Besides the one entry marked `Current` (the latest agent entry, `agents-plugin-tool/internal/wswhiteboard/stream_view.go:287-290`), only the latest write batch joins the live anchors (`agents-plugin-tool/internal/wswhiteboard/timeline_view.go#L254-L274`), so a same-topic `wb:log` / `wb:panel` write pushes an older distinct panel (still its `pN`'s latest version, e.g. `p239` beside a new `p240`) into an empty lazy gap. `morphBoard` settles (`D/dashboard-board.js:580` `WsCards.settle` → `cards-sheet.js` `follow`) before the inserted topic's history is restored (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js#L198-L201` `wbHistory.restore`), and the history fill is asynchronous anyway (`W/stream-navigation.js` `loadTarget` → `hydrateTarget`, `:47-67`). `sheetNode` (`D/cards-sheet.js:194-222`) searches the live DOM and template contents, finds nothing in the empty template, and `follow` calls `maximize(null)` (`agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js#L313-L315`). An explicit historical version (`t.panel === false`) never even reaches the template fallback (`D/cards-sheet.js:198,207`).
5. **Viewport-exit history fold ignores panel fullscreen and diagram modals:** The history observer's `onOut` calls `collapse` (`W/stream-navigation.js:492`), whose guard checks only `topic.hasAttribute('data-max')` (`:499`), i.e. topic fullscreen. Panel fullscreen marks `details.entry-panel[data-max]` and `[data-has-panel-max]` on its hosts instead (`agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js#L255-L267`), and a diagram modal's source iframe sits in a row inside the topic; neither is guarded, so `refold` moves the active row into its gap's template (`W/stream-navigation.js:548`) and the sheet or modal tears down.
6. **Pinned panel card diagram modal has no identity:** A diagram modal opened from a pinned panel card (`.bcard[data-kind="panel"]` → `.doc-body.panel-card-doc`, `agents-plugin-tool/internal/wsdashboard/assets/panelcard.js#L203-L215`) has no `details.entry-panel` / `section.topic` ancestry, so `openDiagram` records a `null` identity (`agents-plugin-tool/internal/wswhiteboard/assets/viewer.js#L61-L62`). A panel update replaces the card body (`D/panelcard.js:214-215`), and `sourceObserver` (`W/viewer.js:105-114`) searches only `section.topic` and closes the modal.

## Decisions

- **Compatibility Tier — T0 (transparent):** Pure frontend DOM reconciliation and iframe double-buffering in `internal/wsdashboard/assets/` and `internal/wswhiteboard/assets/`. No MCP tool, HTTP API, on-disk store, or wire schema changes. Any optional readiness hint from `doc-frame.js` must fall back cleanly to `load` + paint settle + bounded timeout so older or arbitrary mockup iframes work identically.
- **Combined 1+2 scope (Owner `(2611)=a`):** Deliver both unchanged-panel in-place retention (Stage 1) and changed-panel + diagram-modal double-buffered swap (Stage 2) in one ticket, because both share the same board staging and sheet lifecycle seam (`dashboard-board-staging.js`, `dashboard-board.js`, `cards-sheet.js`).
- **Unified double-buffered iframe swap over Markdown in-place DOM diff:** Rendered Markdown panels also live inside `srcdoc` iframes. A single offscreen double-buffered iframe swap path covers Markdown, `<ws:view>`, mockups, and diagram modals uniformly without introducing a fragile cross-frame Markdown DOM diff protocol.
- **(2612) Retention identity is the key-plus-document pair:** An unchanged maximized panel is retained in place only when its frame keeps equal `data-doc-key` AND equal document (`data-srcdoc` / `data-mockup-sha`), inheriting `261114-bug-ws-dashboard-panel-frames-reload-on-topic-update` (F1). Rejected: key-or-document matching - image inlining and relay lists change an entry's document under the same key, so either alone would retain a stale document.
- **Scrim & fullscreen chrome stability:** Keep the existing single scrim (`D/cards-sheet.js:137-144`) and maximized `details.entry-panel[data-max]` shell intact across live updates rather than recreating them.
- **(2652) A maximized panel whose row a live update moves into a lazy history gap is held live in place:** Board reconciliation keeps the existing row holding the maximized `details.entry-panel[data-max]` (shell and live iframe untouched) connected inside the reconciled topic's `.history-live`, beside the gap that now covers it, as a held row; `follow` then finds it live and the sheet never closes. One mechanism covers a current-version logical target (`topic` + `data-panel`) and an explicit historical version (exact `data-key`). When the gap is later hydrated or materialized, the arriving copy of the held row is deduplicated against it: equal key-plus-document identity (Decision (2612)) keeps the held node; a differing identity swaps into the held shell through the Phase 1 double-buffered swap. After fullscreen ends the held row becomes an ordinary loaded row, so the existing viewport-exit fold returns it to its gap. Rejected: moving `follow` after the synchronous `wbHistory.restore` - lazy hydration is asynchronous, so the target is still absent; deferring `follow` until hydration then rebinding - the old node is detached meanwhile, so fullscreen disappears and the iframe reloads, which defeats this ticket's zero-flash goal.
- **(2653) Fullscreen closes on confirmed absence only:** A held target (Decision (2652)) or a missed sheet target closes when its topic section is absent from the reconciled board, or when a target lookup of the held entry (`wbHistory.loadTarget` with the entry id captured from the held node before detachment, as the existing template fallback passes `candidate.id`) resolves without the target after the topic's lazy hydration has settled. A failed fetch or a history epoch change leaves the hold in place (session swaps already tear the sheet down). Rejected: closing on the first live-DOM miss - that is the reported bug; a timeout-based close - nondeterministic and closes a slow-loading panel that still exists.
- **(2654) History fold guard covers panel fullscreen and diagram modals, with no retry timer:** `collapse` returns without folding when its topic holds `details.entry-panel[data-max]` / `[data-has-panel-max]`, or the active diagram modal's source iframe; `refold` independently treats a row holding either as not foldable. A fold skipped this way waits for the topic's next viewport exit. Rejected: a polling retry while fullscreen stays open - the fold only trims DOM size, so periodic wakeups during a long fullscreen session cost more than they recover (ai-docs/manuals/performance.md, ai-docs/manuals/testing.md).
- **(2655) Pinned panel card diagram modals take their identity from the card:** When the source iframe lies in `.bcard[data-kind="panel"] .doc-body.panel-card-doc`, `openDiagram` records `{ card: <the bcard's data-card>, index }` (the frame's position among the card body's `iframe.doc-frame`); `sourceObserver` resolves the replacement from the card with the same `data-card` and rebinds through the Phase 1 double-buffered modal swap. The modal closes only when that card is gone or shows its unavailable state. Rejected: `data-topic` + `data-entry` on the card container - `data-entry` changes with every panel version (`D/panelcard.js:181`), while `data-card` is stable for the pinned card's lifetime.
- **(2656) The close-path fixes form Phase 2:** They are an independently reviewable close-correctness slice that builds on Phase 1's in-place retention and double-buffered swaps. Rejected: folding them into Phase 1 - it mixes flash removal with close correctness in one review boundary.
- **(2657) Lands after `261206-feat-whiteboard-units-first-tail-projection-and-range-history`:** The lead sequenced this ticket after that ticket, which is editing `timeline_view.go`, `dashboard-board.js`, and `stream-navigation.js` and reshapes automatic lazy hydration; recorded as `blocked-by:`. That ticket keeps the explicit `target` lookup in its legacy no-range shape, which Decision (2653) relies on. (pending 261206-feat-whiteboard-units-first-tail-projection-and-range-history) Supersedes the earlier "independent, no blocked-by" relation.
- **(2658) The confirming lookup awaits the pending target's existing promise:** `wbHistory` gains a read-only, promise-returning lookup over the pending target record `loadTarget` already keeps (`t.promise`, which settles truthy once the target materialized and `null` otherwise; `W/stream-navigation.js:43-67`), and Decision (2653) acts on that settled value; `loadTarget`'s synchronous `null` return and its callers stay unchanged. Rejected: a DOM event fired on hydration - it adds a second notification channel beside the existing promise; re-calling `loadTarget` on every board sync - it cannot tell "still pending" from "absent".
- **(2659) The hold applies wherever the landed counterpart is missing from live rows:** The prerequisite keeps all current active named panels visible in its projection, which may remove the current-version case from server renders; explicit historical versions, rows split behind the gap from an oversized batch, and any future gap placement still reach it. The mechanism stays keyed on "counterpart absent from live rows while the topic is present", not on a server-side cause, and the browser fixtures place rows in empty lazy gaps directly so both target kinds stay covered whatever the projection renders.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — no repo-only assumptions.
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`) — maintain T0 transparency.
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`) — no unnecessary DOM/iframe churn; clean teardown of superseded iframes so renderer native memory does not grow.
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`) — event-driven synchronization, CI-aware bounded waits, no fixed sleeps.
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`) — CSS tokens, borderless tonal surfaces, no jarring animations/layout shifts.
- Preserve all invariants established by `19af0d7c5` (`4f90ad8fa`, `5ddef8c95`):
  - Logical panel identity (`topic` + `data-panel`) for current panels vs exact `data-key` for explicit historical versions.
  - History-gap materialization when following a logical panel (`D/cards-sheet.js:193-222`).
  - Fullscreen panel update-blocker exemptions (`D/dashboard-board-staging.js:302-311`).
  - Diagram modal release of superseded history-frame diagram requests (`W/viewer.js:101-124`).
- Handle edge cases cleanly:
  - Rapid superseding updates (cancel/discard stale staged frames; latest version always wins; never reveal an older staged frame over a newer one).
  - Panel deletion / topic closure while maximized (clean fullscreen exit without orphaned staged iframes or held rows); absence is judged per Decision (2653).
  - Unrelated-topic updates never rebind, hydrate, or restyle a maximized panel or open diagram modal in another topic.
  - Browsers/environments without `Element.moveBefore` (graceful fallback without errors).
  - Preserving `scrollTop`, text selection/focus, Mermaid zoom/pan camera, and `<ws:view>` interactive state when the maximized panel itself did not change.
  - Zero CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).

## Prior Art

- Existing topic-body double-buffer staging in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:83-95, 178-211`.
- Fullscreen sheet tracking & restoration in `agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js:137-317`.
- Panel iframe mount & `doc-frame.js` postMessage lifecycle in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:85-111` and `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js`.
- Diagram fullscreen modal rebinding in `agents-plugin-tool/internal/wswhiteboard/assets/viewer.js:101-124`.
- Lazy history target hydration (`loadTarget` / `hydrateTarget`) and the viewport-exit fold (`arm` / `collapse` / `refold`) in `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`.
- Pinned panel card body mounting in `agents-plugin-tool/internal/wsdashboard/assets/panelcard.js` (`applyArticle`).

## Prior Decisions

- 19af0d7c5 (2026-12-06, commit): "Sub Lead handoff (wb-panel-fullscreen-live-close, T0 frontend-only fix): prevents whiteboard fullscreen overlay/diagram modal from closing on live wb:panel updates." — bearing: supports
- 4f90ad8fa (2026-12-06, commit): "Current panels follow new versions; explicit historical panels remain bound to their entry key. Inert history gaps are materialized through existing history navigation." — bearing: constrains
- 5ddef8c95 (2026-12-06, commit): "Resolve both Important R1 findings from 81c8f8c5-01-findings.md: release the acknowledged request in the retained history source and test popup preservation across actual append/key/history transitions." — bearing: constrains
- b6e45037c (2026-12-05, commit): "The confirmed (2475)=a T0 behavior exempts details.entry-panel[data-max] only; topic cards and non-fullscreen panels remain deferred." — bearing: constrains
- df20ce0d3 (2026-11-29, commit): "Kept dashboard-board.js as the leading fragment (swap, pageHidden, wbHistoryFetch/Cache, boardSeen bootstrap, holdEcho, morphBoard, boardInput*)" — bearing: constrains
- 261114-bug-ws-dashboard-panel-frames-reload-on-topic-update (2026-11-15, Result 353df3cab): "The key-plus-document identity, fresh panel overwrite, sandbox-before-connect ordering, body double buffer, no-moveBefore fallback, and viewport eviction rules are unchanged." — bearing: constrains
- 7028c6aae (2026-12-03, commit): "Both source and theme observers disconnect on every close." — bearing: constrains
- e56956d79 (2026-11-21, commit): "Only the required one-line fragment comments differ from the original script; concatenating fragments after stripping those first lines is byte-identical to HEAD:stream.js." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/{dashboard-board.js,dashboard-board-staging.js,cards-sheet.js,cards-toolbar.js,cards-unit.js,dashboard-frames.js,panelcard.js}; agents-plugin-tool/internal/wswhiteboard/assets/{viewer.js,doc-frame.js,stream-navigation.js,stream.js}; baseline evidence also names timeline_view.go, page.tmpl and internal/mcp/dashboard_page.go |
| scope.surface | cross-module | Dashboard reconciliation and shared whiteboard history, iframe and modal lifecycle; Phase 2 adds a viewer query consumed by history folding |
| scope.new_public_symbol | yes | Phase 2 requires a read-only viewer source query across modules; its name is unspecified |
| scope.new_type_contract | yes | Decision (2655) adds card/index modal identity; Phase 2 needs settled target-lookup outcomes, while loadTarget currently returns null during asynchronous hydration (stream-navigation.js#L43-L67) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-panel-fullscreen-mermaid.browser.cjs and css_collision_test.go; new browser scenarios specified without new filenames |
| complexity.reuse_points | confirmed | Read frameKeep/frameKept, frameGraftable/frameNext/frameShow/frameReveal, sheetNode/follow, viewer sourceObserver, panelcard applyArticle and history loadTarget/collapse/refold at 0b5a08680 |
| complexity.side_effect_risk | high | Holds, asynchronous hydration and superseding swaps can retain stale documents, duplicate rows or close live targets |
| risk.correctness | high | Preserve shell and iframe identity, exact payload freshness, historical targets, confirmed absence and latest-generation swaps |
| risk.fit | high | Depends on unlanded units-first history changes and spans board, history and viewer ownership; source evidence must be rebased after the prerequisite |
| risk.test | high | Requires Chromium paint/state continuity plus lazy hydration, deduplication, fold guards, pinned-card rebind and fetch-failure/epoch coverage |
| risk.security_or_contract | moderate | Preserve sandbox-before-connect, postMessage/request ownership and legacy target lookup while adding cross-module viewer access |

## Phases

### Phase 1: Fullscreen panel in-place retention and double-buffered swap

Eliminate visible fullscreen flashes during live whiteboard updates across both unchanged-panel topic updates and changed-panel / diagram-modal updates.

1. **In-place retention for unchanged maximized panels (0-flash on same-topic updates):**
   - Extend board/topic reconciliation (`dashboard-board.js`, `dashboard-board-staging.js`, `cards-sheet.js`, `cards-toolbar.js` / `cards-unit.js` as needed) with keyed panel reconciliation inside retained topic containers when a panel is currently maximized (`[data-max]`).
   - When the live update does NOT change the maximized panel's rendered payload — judged by the landed frame identity pair, equal `data-doc-key` AND equal document (`data-srcdoc`, or `data-mockup-sha` for mockup frames, as the existing frame identity in `dashboard-board-staging.js` computes it; key or document alone never suffices, per `261114-bug-ws-dashboard-panel-frames-reload-on-topic-update` (F1)) — keep the existing live `details.entry-panel[data-max]` node and its live `<iframe>` completely untouched in place — skip removing it, skip moving its iframe through the hidden connected holder, and skip stripping/reapplying `[data-max]`.
   - Ensure sibling logs, items, and other panels in the same topic still update normally around the preserved panel node, and that history rows remain consistent.
   - Verify `scrollTop`, selection/focus, Mermaid zoom/pan, and `<ws:view>` state survive unchanged.

2. **Double-buffered swap for updated maximized panels and diagram fullscreen modal (0-flash on content change):**
   - When the maximized panel receives a new version (changed `data-key` / `data-srcdoc` / mockup SHA), retain the maximized outer `details.entry-panel[data-max]` shell, header/chrome, and scrim in place, and update metadata (`data-key`, header recap/version info) in place without tearing down the fullscreen container.
   - Stage the replacement `<iframe>` at the exact final fullscreen content dimensions behind/overlaying the currently visible old iframe (`visibility: hidden` / `opacity: 0` / layered container — no layout shift, keeping the old iframe visibly painted).
   - Swap atomically once the staged iframe signals render readiness (using `doc-frame.js` load-time `diagram-ready` where applicable (agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js#L322-L322; no general paint-ready signal exists), or `load` + paint settle frames, guarded by a bounded fallback timeout for slow/arbitrary mockups), then immediately remove and clean up the old iframe so no hidden frames accumulate.
   - Enforce monotonic generation/sequence cancellation so rapid consecutive updates discard any in-flight superseded staged iframe and never regress to an older version.
   - Apply the same double-buffered iframe swap pattern to the diagram fullscreen modal (`W/viewer.js:101-124`) while preserving release of superseded diagram requests (`5ddef8c95`).
   - Ensure clean teardown of any pending staged iframe if the user closes fullscreen or the panel/topic is removed mid-swap.

3. **Browser & Go Verification:**
   - Add headless Chromium browser tests covering:
     - **Unchanged maximized panel during same-topic live update** (new `wb:log` / `wb:add` / sibling panel): verify identical DOM node references (`details` and `iframe` `===`), zero hidden-holder reparenting/disconnect events, and preserved `scrollTop` / `<ws:view>` interactive state.
     - **Updated maximized panel (`wb:panel` new version / `wb:change`)**: verify outer `details[data-max]` identity is preserved, the old visible iframe remains painted while the replacement stages, atomic swap replaces it cleanly with zero blank intermediate state, and rapid back-to-back updates settle on the latest version with only 1 live iframe remaining.
     - **Diagram fullscreen modal update**: verify double-buffered swap without blank flash and clean disposal of superseded iframe.
     - **Existing fullscreen & CSS suites**: pass `board-panel-fullscreen-mermaid.browser.cjs` and `TestCSSClassesDoNotCollideAcrossModules`.
   - Run targeted `go test -race ./internal/wsdashboard ./internal/wswhiteboard` and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wswhiteboard/...`.

### Result (a1260da9c) - 2026-12-07

Commits: 842e774bf, 53bffc85b, eb9ff8cf3, ac512ac56, a1260da9c.

**What landed**
- New dashboard fragment `D/dashboard-board-sheetkeep.js` (9,451 B), listed after `dashboard-board-staging.js` and wired into `morphBoard`. It grafts the maximized panel's path into the retained topic section:
  - (U) Same identity pair: the `details[data-max]` and its iframe are untouched. No removal, reparent, attribute write or load event.
  - (C) Changed identity: the shell (data-max, open, `--sheet-*` style, width button) is kept and its metadata updated in place. The replacement frame is mounted sandbox-first and staged with `frameNext`/`frameReveal` (load + 2 rAF, 1500 ms bound). Cancellation is monotonic: a newer update discards the pending frame.
  - `Element.moveBefore` relocates the shell. Without it, the graft applies only when child order already matches.
- `frameKeep` and the board-render blockers exclude the maximized subtree. Open-idempotence guards in `dashboard.js`, `stream-panels.js` and `stream-navigation.js` stop redundant `open` writes.
- The diagram modal has a double buffer on both owners:
  - Broker path (`frontend/src/lib/overlay-presentation.ts` `present().replace`): staged iframe, full bootstrap/srcdoc handshake, `diagram-focused` + 2 rAF promotion, 1500 ms fallback, monotonic cancel, staged teardown on close.
  - `W/viewer.js` non-broker fallback: same semantics. Superseded source requests are still released (`5ddef8c95`).
- Review fix (a1260da9c): leaving fullscreen while a (C) frame is staged unpins the staged geometry and lets it promote in the normal layout, instead of cancelling it. The panel and a reopened sheet show the latest admitted document. Cancellation happens only on disconnect or supersession.

**Verification**
- `go test -race -run 'BoardPanelFullscreen|TestCSSClassesDoNotCollideAcrossModules' ./internal/wsdashboard` (Chromium; WS_PLAYWRIGHT_MODULE set): PASS at a1260da9c, all 5 browser tests + CSS.
  - Live driver: U zero-mutation, C per-rAF single visible iframe with scrim continuity, 3-version settle to 1 iframe, minimize/Escape mid-stage.
  - Mermaid driver: broker promotion with version-distinguishing srcdoc, old frame disconnected, in-flight supersession, close mid-stage.
  - General driver.
- `npm run --prefix frontend verify`: PASS (2290 pass, 3 skip, 0 fail).
- `go test -race ./internal/wswhiteboard`: PASS.
- `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wswhiteboard/...`: PASS.
- Broad `go test -race -run 'CSS|Asset|Board|Fullscreen|Script|Pinned' ./internal/wsdashboard` at 2808a89bc: 16 browser failures. The same 16 fail identically at base 3b2db3654 in a pooled baseline worktree, so all are pre-existing: BulkHold, ChatSmallUX, HoldHeaderOverviewRail, HoldPill, HoldScroll, ScrollUpdateBoundary, SnapDeck0512, ScrollP1Fixes, SnapDeckFeel (Part 3 idle rAF and 8488≠8508 only; the sheet Part 4 passes), SnapDeckP3, SnapDeckP4, StateFilter, PinnedCardsIgnoreBoardFilter, TopicMaximize, NoteTyping, OverviewTranslucentOverlay.

**Decisions**
- The modal double buffer lands in the overlay broker as well as `W/viewer.js`. Reason: `viewer.js:102` delegates to `WsOverlayBroker`, so the ticket's cited `viewer.js:101-124` is the fallback only. No protocol, descriptor or wire change (T0).
- Item 2's "clean teardown if the user closes fullscreen" means no orphan frame: the staged frame finishes promoting into the panel rather than being discarded (review finding).
- Existing fullscreen drivers were migrated to the C semantics: key-specific settled waits, old iframe disconnected on reveal. The general driver's mention check now follows the unified `.wbsel-chip` → `[data-wbsel-memo]` → `.bpc-pop` flow.
- Already-oversized harnesses (board-snap-deck-0512/-p3/-p4, overview-translucent-overlay) received only the fragment enumeration entry, or a net-shrinking edit.

### Phase 2: Missed fullscreen close paths

Depends on Phase 1 (in-place retention and the double-buffered panel and modal swaps). Close the three paths in Background items 4-6 so a maximized panel or diagram modal stays open through live updates and closes only when its target is confirmed gone. Rebase line evidence onto the prerequisite's landed code before editing.

1. **Held row across lazy history gaps (Decisions (2652), (2653), (2658), (2659)):**
   - In board reconciliation (`dashboard-board.js` / `dashboard-board-staging.js`), before `WsCards.settle` runs `follow`, detect a maximized panel whose landed counterpart is absent from the reconciled topic's live rows while the topic is present, and keep its existing row connected in the reconciled `.history-live` beside the covering gap, as a held row.
   - Extend `cards-sheet.js` `sheetNode` / `follow` so a sheet target never reaches `maximize(null)` while its hold is pending, for both logical targets and explicit historical versions (`t.panel === false`, today excluded from the template fallback); keep the existing non-lazy template materialization (`19af0d7c5`) for pages that render gap payloads, and extend it to exact-key historical targets.
   - Make `wbHistory.restore`, `rehydrate`, gap materialization, and target hydration treat the held row as present: no duplicate row, no fold of the held row, and the arriving copy deduplicated per Decision (2652).
   - Issue the confirming target lookup per Decisions (2653) and (2658); close the sheet and drop the held row only on confirmed absence. On fullscreen exit, release the hold into an ordinary loaded row.
2. **Fold guard (Decision (2654)):** in `stream-navigation.js` `collapse` and `refold`, protect topics and rows holding an active maximized panel or the active diagram modal's source. Expose the modal's source to the guard by a read-only query on the viewer module, not by mirroring modal state into a second owner.
3. **Pinned card modal identity (Decision (2655)):** in `viewer.js` `openDiagram` / `sourceObserver`, record and resolve the pinned card identity, rebinding across `panelcard.js` body replacement through the Phase 1 modal swap, and closing when the card is closed or unavailable.
4. **Browser & Go verification:** add deterministic headless Chromium scenarios (event-driven waits, no fixed sleeps) for:
   - A maximized older distinct inline panel (still its `pN`'s latest version) surviving a same-topic `wb:log` and a same-topic `wb:panel` update that moves its row into an empty lazy `<template data-history-gap>`: `details[data-max]` and its iframe stay the same nodes (`===`) and stay maximized through asynchronous hydration, the hydrated copy is deduplicated (exactly one row and one live iframe for that entry), and the scrim never leaves.
   - The same for a maximized explicit historical panel version (exact `data-key`).
   - Viewport exit of a topic (`collapse` / `refold`) holding an active maximized panel, and one holding an active diagram modal source: nothing folds, the sheet or modal stays open, and the topic folds normally on a later exit after the sheet or modal closes.
   - A diagram modal opened from a pinned `pN` panel card surviving a live content update of that panel: the modal stays open and rebinds to the card's new frame.
   - An unrelated-topic update leaving a maximized panel and an open modal untouched (same nodes, no rebind, no hydration request for the maximized topic).
   - Genuine removal after hydration settles: a held target whose lookup resolves absent, a deleted topic, and a closed pinned card each close fullscreen or the modal cleanly, with no held row, staged iframe, scrim, or `[data-has-panel-max]` left behind.
   - A held target whose confirming fetch fails stays maximized (no close on uncertainty), per Decision (2653).
   - Per Decision (2659), the gap scenarios feed board HTML that places the target row in an empty lazy gap directly, independent of the server projection.
   - Rerun `board-panel-fullscreen-mermaid.browser.cjs`, the Phase 1 scenarios, `TestCSSClassesDoNotCollideAcrossModules`, `go test -race ./internal/wsdashboard ./internal/wswhiteboard`, and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wswhiteboard/...`.

### Result (2808a89bc) - 2026-12-07

Commits: 9ebbc6d07, 41df63e62, 882d4706e, 2808a89bc.

**What landed**
- New whiteboard fragment `W/stream-hold.js` (2,855 B). It adds `wbHistory.hold(row, {arrive})`, `release(row)` and `target(id)`, and the fold-guard helper:
  - `target(id)` is read-only over loadTarget's pending record and resolves `found`, `absent` or `unknown`. Unknown means a fetch failure or an epoch change.
  - Hooks: `stream.js` `find` skips held rows, `take` dedupes against them, and `hydrateTarget` failure marking. `stream-range.js` `rangeRows` dedupes a held copy before its live-ID filter. `stream-navigation.js` has small collapse/refold hooks.
- `boardSheetMissing` (H) keeps the old row in the retained `.history-live`, before the first incoming row that followed it, then holds it. This happens only when the incoming section has an empty lazy gap, or a non-lazy copy:
  - A non-lazy copy dedupes immediately and keeps the same node.
  - A complete render without the target is confirmed absence, and follow closes.
  - `arrive` swaps a differing identity through the Phase 1 (C) path.
- `D/cards-sheet.js` records the confirm id at grow time: pN, the `.wb-entry` eN, or the details id for standalone panels.
  - follow never calls `maximize(null)` while a hold or lookup is pending, and issues one `loadTarget` + `target` per hold. Absent closes the sheet and removes the held row. Unknown and found keep it.
  - Exit releases the hold into an ordinary loaded row.
  - Explicit historical targets get exact-key template materialization.
- `D/cards-unit.js` scoped decoration follows when the scope contains the maximized details.
- Fold guard: collapse/refold skip `[data-max]`, `[data-has-panel-max]`, held rows and the live diagram source. The protected exit is consumed, with no retry timer.
- `WsWhiteboardViewer.diagramSource()` reads the broker result's live `source()` accessor (`overlay-source.ts`) or the fallback `modal.source`. It returns null after close.
- Pinned-card modal identity `{card: data-card, index}` lives in `overlay-source.ts` and the `viewer.js` fallback. It rebinds through the modal double buffer and closes when the card is gone or shows `.panel-card-empty`.

**Verification**
- `board-panel-fullscreen-hold.browser.cjs` (20 cases), all with real lazy-gap board HTML (Decision 2659):
  - current and exact-key historical targets surviving `wb:log`/`wb:panel` with `===` shell/frame, per-rAF scrim continuity, one deduped row and iframe;
  - found, absent and fetch-failure outcomes; deleted topic; unrelated topic (zero hydration);
  - release, epoch reset, non-lazy dedupe, changed hydration.
- `board-panel-fullscreen-identity.browser.cjs` (8 cases): broker and fallback × sheet fold, diagram-source fold, pinned close, pinned unavailable. It uses real board scrolling for viewport exits.
  - Pinned live update promotes the new document and disconnects the old.
  - Unrelated update leaves both the sheet and the modal untouched.
- All 5 `TestBoardPanelFullscreen*` browser tests + `TestCSSClassesDoNotCollideAcrossModules` with -race: PASS at a1260da9c. `TestBoardCenterAnchorBrowser` -race: PASS.
- `go test -race ./internal/wswhiteboard`: PASS (335 s).
- `npm run --prefix frontend verify`: PASS.
- `GOOS=windows go vet` for both packages: PASS.
- Broad dashboard suite: only the 16 base-identical pre-existing failures listed in the Phase 1 Result.

**Decisions**
- `stream-hold.js` is assembled before `stream-panels.js`, not after, because `stream-panels.js` closes the shared history closure. Every assembler, including partial harnesses, uses the canonical order.
- A hold is created only when there is something to confirm: an empty lazy gap, or a non-lazy copy. A complete server render is authoritative, and the board, `target=` and range responses are all themed server-side (`pageview.go` ThemedBoard, `topic_history_route.go`), so the identity comparison needs no theme normalization.
- The confirming lookup is triggered by scoped decoration (`cards-unit.js`), not `WsCards.settle`. This corrects the plan's assumption.
- The unavailable-card scenario reproduces `showUnavailable`'s exact output. The `panelcard.js` card-retention policy (mounted cards keep content on a source miss) is unchanged.
- The `board-snap-deck-0512` harness now uses the canonical asset-source reader plus an `onSessionReset` no-op stub. Those call sites pre-exist at base, and the file shrank (66,205 → 66,171 B).


## Resolution (2026-12-07)

Both phases landed: zero-flash fullscreen retention/double buffer (board + broker/fallback diagram modal) and held-row confirmed-absence close, fold guard, pinned-card modal identity.
