---
title: "패널 전체화면 라이브 업데이트 시 깜빡임 제거 (제자리 DOM 보존 및 더블버퍼 스왑)"
related:
  261206-feat-whiteboard-units-first-tail-projection-and-range-history: shares dashboard-board / board-staging surface; independent, no blocked-by
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: d0e70c7a3d0c48e2
---

# 패널 전체화면 라이브 업데이트 시 깜빡임 제거 (제자리 DOM 보존 및 더블버퍼 스왑)

## Background

Commit `19af0d7c5` (`4f90ad8fa` and follow-up `5ddef8c95`) prevented maximized whiteboard panels (`[data-max]`) from dropping out of fullscreen when live whiteboard updates arrive by tracking logical panel identity (`topic` + `data-panel`) in `cards-sheet.js` and reapplying `[data-max]` to the newly rendered node.

However, in live dogfooding the entire maximized screen still visibly flashes ("깜-빡") whenever a live update lands on the topic. Source inspection identified three concrete frontend causes (`D/` = `agents-plugin-tool/internal/wsdashboard/assets/`, `W/` = `agents-plugin-tool/internal/wswhiteboard/assets/`):

1. **Same-topic update while maximized panel is unchanged (DOM & hidden-holder churn):** When a new `wb:log`, `wb:add`, or sibling panel changes the topic's hash, `morphBoard()` (`D/dashboard-board.js:499-503, 572-581`) replaces the topic's panel subtree (`D/dashboard-board-staging.js:159-171`). Even when an unchanged entry iframe is reused via `Element.moveBefore`, it is temporarily moved into a **hidden connected holder** without disconnecting from the document (agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js#L43-L60) and reinserted (`D/dashboard-board-staging.js:15-60`), while the enclosing `details.entry-panel` node is replaced and `cards-sheet.js:232-268, 313-317` reapplies `[data-max]`. This causes compositor flicker and loses outer panel DOM continuity.
2. **Maximized panel content updated (no double-buffer on entry frames):** When the maximized panel itself receives a new version (different `data-key` / `data-srcdoc` / mockup SHA), `D/dashboard-frames.js:85-108` immediately replaces the placeholder with a fresh unrendered `<iframe>`. Existing double-buffering (`frameGraftable()` in `D/dashboard-board-staging.js:83-95, 178-211`) explicitly excludes entry frames (it protects topic-body frames only), exposing a blank frame while the new iframe loads and paints.
3. **Diagram fullscreen modal direct overwrite:** `W/viewer.js:101-124` rebinds a live diagram fullscreen modal by directly overwriting `srcdoc` on the visible modal iframe without double-buffering.

## Decisions

- **Compatibility Tier — T0 (transparent):** Pure frontend DOM reconciliation and iframe double-buffering in `internal/wsdashboard/assets/` and `internal/wswhiteboard/assets/`. No MCP tool, HTTP API, on-disk store, or wire schema changes. Any optional readiness hint from `doc-frame.js` must fall back cleanly to `load` + paint settle + bounded timeout so older or arbitrary mockup iframes work identically.
- **Combined 1+2 scope (Owner `(2611)=a`):** Deliver both unchanged-panel in-place retention (Stage 1) and changed-panel + diagram-modal double-buffered swap (Stage 2) in one ticket, because both share the same board staging and sheet lifecycle seam (`dashboard-board-staging.js`, `dashboard-board.js`, `cards-sheet.js`).
- **Unified double-buffered iframe swap over Markdown in-place DOM diff:** Rendered Markdown panels also live inside `srcdoc` iframes. A single offscreen double-buffered iframe swap path covers Markdown, `<ws:view>`, mockups, and diagram modals uniformly without introducing a fragile cross-frame Markdown DOM diff protocol.
- **(2612) Retention identity is the key-plus-document pair:** An unchanged maximized panel is retained in place only when its frame keeps equal `data-doc-key` AND equal document (`data-srcdoc` / `data-mockup-sha`), inheriting `261114-bug-ws-dashboard-panel-frames-reload-on-topic-update` (F1). Rejected: key-or-document matching - image inlining and relay lists change an entry's document under the same key, so either alone would retain a stale document.
- **Scrim & fullscreen chrome stability:** Keep the existing single scrim (`D/cards-sheet.js:137-144`) and maximized `details.entry-panel[data-max]` shell intact across live updates rather than recreating them.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`) — no repo-only assumptions.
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
  - Panel deletion / topic closure while maximized (clean fullscreen exit without orphaned staged iframes).
  - Browsers/environments without `Element.moveBefore` (graceful fallback without errors).
  - Preserving `scrollTop`, text selection/focus, Mermaid zoom/pan camera, and `<ws:view>` interactive state when the maximized panel itself did not change.
  - Zero CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).

## Prior Art

- Existing topic-body double-buffer staging in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js:83-95, 178-211`.
- Fullscreen sheet tracking & restoration in `agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js:137-317`.
- Panel iframe mount & `doc-frame.js` postMessage lifecycle in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js:85-111` and `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js`.
- Diagram fullscreen modal rebinding in `agents-plugin-tool/internal/wswhiteboard/assets/viewer.js:101-124`.

## Prior Decisions

- 19af0d7c5 (2026-12-06, commit): "Sub Lead handoff (wb-panel-fullscreen-live-close, T0 frontend-only fix): prevents whiteboard fullscreen overlay/diagram modal from closing on live wb:panel updates." — bearing: supports
- 4f90ad8fa (2026-12-06, commit): "Current panels follow new versions; explicit historical panels remain bound to their entry key. Inert history gaps are materialized through existing history navigation." — bearing: constrains
- 5ddef8c95 (2026-12-06, commit): "Resolve both Important R1 findings from 81c8f8c5-01-findings.md: release the acknowledged request in the retained history source and test popup preservation across actual append/key/history transitions." — bearing: constrains
- b6e45037c (2026-12-05, commit): "The confirmed (2475)=a T0 behavior exempts details.entry-panel[data-max] only; topic cards and non-fullscreen panels remain deferred." — bearing: constrains
- df20ce0d3 (2026-11-29, commit): "Kept dashboard-board.js as the leading fragment (swap, pageHidden, wbHistoryFetch/Cache, boardSeen bootstrap, holdEcho, morphBoard, boardInput*)" — bearing: constrains
- 261114-bug-ws-dashboard-panel-frames-reload-on-topic-update (2026-11-15, Result 353df3cab): "The key-plus-document identity, fresh panel overwrite, sandbox-before-connect ordering, body double buffer, no-moveBefore fallback, and viewport eviction rules are unchanged." — bearing: constrains (contradiction resolved by Decision (2612))

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/{dashboard-board.js,dashboard-board-staging.js,cards-sheet.js,dashboard-frames.js}, agents-plugin-tool/internal/wswhiteboard/assets/{viewer.js,doc-frame.js} |
| scope.surface | cross-module | Dashboard board reconciliation and shared whiteboard iframe/modal lifecycle |
| scope.new_public_symbol | no | No new exported symbol proposed |
| scope.new_type_contract | no | No new type or signature required; optional readiness hint must preserve existing iframe compatibility |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-panel-fullscreen-mermaid.browser.cjs and css_collision_test.go; new browser scenarios planned, file placement unspecified |
| complexity.reuse_points | confirmed | Read frameKeep/frameKept, frameGraftable/frameNext/frameShow/frameReveal, cards-sheet grow/follow, and viewer sourceObserver from HEAD |
| complexity.side_effect_risk | high | Reconciliation can reload live interactive documents or retain stale frames across superseding updates |
| risk.correctness | high | Preserve shell identity, exact payload freshness, historical targets and latest-generation swaps |
| risk.fit | moderate | Two frontend owners share lifecycle seams with the independent units-first projection ticket |
| risk.test | high | Native Chromium paint continuity, focus, selection and camera state exceed DOM identity assertions |
| risk.security_or_contract | moderate | Keep sandbox-before-connect and existing postMessage/request ownership while staging arbitrary mockups |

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
