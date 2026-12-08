---
title: "파일 카드 · 핀된 목업/패널 카드 스크롤 위치 보존 (세션 이동 · 새로고침 · F5)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5f17a2251195a201
sage-review-completeness-reviewed: 5f17a2251195a201
completed: 2026-12-08
---

# File Cards and Pinned Mockup/Panel Cards Scroll Position Preservation

## Background

Dashboard file preview cards (`preview.js`), explorer inline preview panes (`files-dom.js`), pinned topic-panel/mockup cards (`panelcard.js`), and the card view-state subsystem (`cards-view-state.js`, `dashboard-session-view.js`) currently preserve scroll positions only partially, dropping reader positions in four concrete scenarios:

1. **Explicit file card reload (`load(card, true)`) drops scroll:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L120`, the reload header button calls `load(c, true)`.
   - In `load(card, reload)` (`#L527-L565`), `saved` is set to `null` whenever `reload` is truthy (`#L534`), and `#L556` only snapshots `viewState(card)` when `cached` is truthy (`if (cached && !card._previewScroll) card._previewScroll = viewState(card);`). Thus an explicit reload (`reload === true`) or a cache-miss re-fetch on the same file discards the reader's live scroll offset before `draw(card, v)` -> `fill(card, node)` resets `card.body.scrollTop = card.body.scrollLeft = 0` (`#L141`).
   - Conversely, `preview.js` also reuses card objects when switching to a different file (`open` preview slot reuse at `#L851-L854`, existing card data update at `#L847-L850`, and `updateGlobal` at `#L648-L657`), where resetting to `(0, 0)` is intentional.
2. **Folded, `content-visibility: auto`-skipped, or offscreen cards lose scroll & fire browser reset events:**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css#L89`, `.bcard:not([data-max]):not(:focus-within) > .bc-in > .bc-body` uses `content-visibility: auto`, and folded cards set `display: none` (`#L64`).
   - `viewLive(body)` (`agents-plugin-tool/internal/wsdashboard/assets/cards-view-state.js#L16-L22`) returns `false` when a card is folded, offscreen-skipped, or in a hidden gallery page. `preview.js`'s `viewState(card)` (`#L144-L148`) returns `null` when `!cards.viewLive(card.body)`, and nothing seeds `card._previewScroll` when folding (`foldUnit` in `cards-unit.js#L178-L191`) or skipping (`contentvisibilityautostatechange`).
   - Additionally, `fill(card, node)` (`preview.js#L138` clearing `card.body.textContent = ""`), content shrinkage, and `content-visibility: auto` transitions can trigger browser-driven `scroll` events with clamped/zero offsets, and calling `viewLive`/`checkVisibility` inside a `scroll` handler would force layout reads.
3. **Sandboxed HTML `<iframe>` previews (`kind === "frame"`) and mockups (`/fs/cap/`, `/fs/ocap/`, `/fs/mock/`) lack a scroll bridge and get clobbered by `fill()` / `setFrameZoom()`:**
   - In `preview.js#L418-L476`, `kind === "frame"` renders `<iframe sandbox="allow-scripts" referrerpolicy="no-referrer">` (`#L427-L428`) pointing at `/fs/cap/` or `/fs/ocap/`. Because it omits `allow-same-origin` (`fs_capability.go#L27-L88`), the parent cannot read or write `iframe.contentWindow.scrollY` or nested scrolled containers directly.
   - `fs_capability.go#L376` (`previewZoomBridgeScript`, injected by `serveCapabilityFile` at `#L464-L471` and `handleFSMockup` in `mockup_route.go#L325-L327` when `wantsPreviewZoomBridge(r)` holds) currently bridges only `Ctrl`/`Meta` wheel zoom and `Ctrl+0` reset.
   - Even if iframe scroll state were stored in `card._previewScroll`, `fill(card, box)` (`preview.js#L142`) calls `resumeView(card)` (`#L156-L160`), which nulls `card._previewScroll` immediately, and `setFrameZoom` (`#L443`) also nulls `card._previewScroll` before the iframe ever loads and posts readiness.
4. **Pinned panel & mockup cards (`panelcard.js`), `viewWrite` defaults, and F5 `sessionStorage` survival:**
   - `viewWrite` (`cards-view-state.js#L10-L15`) deletes any entry whose `scrollTop`, `scrollLeft`, `inlinePreview`, and `zoom !== 1` are default — which silently drops frame-only `{ frame: { ... } }` state for HTML file cards and mockup panels!
   - `panelcard.js#L337-L376` registers `"panel"` with `WsCards` without `viewState`, `restoreView`, or `sized`, and `viewResume` (`cards-view-state.js#L87-L91`) only calls `WsPreview.resumeView` and `inlinePreview.resumeView` (not generic `c.k.resumeView` / `c.k.sized`). Thus neither inner `.mockup-frame` scroll nor `.bc-body` scroll (for `.doc-frame` `srcdoc` panels whose height lands asynchronously via `wbDoc: "height"` in `dashboard-frames.js#L647,L694`) survives SPA session switches, `unmountFrame` -> `mountFrame` viewport cycling (`dashboard-frames.js#L10-L18,L355-L376`), `pauseDocFrames(true)` (`#L311-L314`), or `WsPanelCard.sync()` SSE updates (`panelcard.js#L214-L215`).
   - `cards-view-state.js#L3-L15` stores `"ws.gallery.view"` and `"ws.gallery.global-view"` exclusively in `WsShell.memo` (`shell.js#L480-L518`), which is wiped on full browser reload (F5).

## Decisions

1. **Full-package scroll preservation scope (`(2894)=a`):**
   - **Inline file cards & explorer preview panes:** Preserve `(scrollTop, scrollLeft)` for Markdown, code/text, Diff, and image cards in `.bc-body` and `.file-preview-body` across SPA session switches, explicit same-file reloads (`load(card, true)`), fold/unfold, `content-visibility: auto` offscreen transitions, and full browser reloads (F5). Explicit `d.line` jump requests (`preview.js#L175-L181,L496`) and switching a card to a **different** file/path (`preview.js#L648-L657,L847-L854`) continue to reset/jump cleanly.
   - **Sandboxed HTML `<iframe>` file cards (`kind === "frame"` under `/fs/cap/` and `/fs/ocap/`):** Preserve root `(x, y)` AND up to `8` scrolled nested containers (deterministic CSS path + `(x, y)`, LRU-evicted by most-recent non-zero scroll interaction when `> 8`) across SPA session switches, explicit same-file reloads (new capability URL), and F5 reloads, while strictly preserving `sandbox="allow-scripts"` (opaque `null` origin) and CSP `connect-src 'none'` (`fs_capability.go#L27-L88,L313-L321`).
   - **Pinned topic-panel & mockup cards (`panelcard.js`, `/fs/mock/` and `.doc-frame`):** Register `viewState`, `restoreView`, and `resumeView`/`sized` on `"panel"` (`panelcard.js#L338`):
     - Mockup panels (`.mockup-wrap > iframe.doc-frame.mockup-frame` served via `/fs/mock/`) use the shared `wsPreviewReady` / `wsPreviewScroll` / `wsPreviewRestoreScroll` / `wsPreviewRestoreCancel` bridge (preserving root + nested scroll across SPA switches, `unmountFrame` <-> `mountFrame` viewport cycling, `WsPanelCard.sync()` SSE updates, and F5 reloads, keyed with `docPath` so multi-member `/fs/mock/` sub-pages never misapply offsets to the entry page).
     - Non-mockup `.doc-frame` panels (`data-srcdoc` auto-sized via `wbDoc: "height"` in `dashboard-frames.js#L647`) preserve `.bc-body` `(scrollTop, scrollLeft)` and replay pending scroll after `applyFrameHeights` finishes `kept.h.apply()` / `BoardScroll.commitUpdate(update)` (single-scroll-writer ordering, matching `261208-feat-ws-dashboard-loaf-phase4-slicing-and-attribution` and `placeSessionScroll` at `dashboard-session-view.js#L74-L85`).
   - **Explicit out-of-scope boundary:** Native browser PDF plugin (`kind === "pdf"`, extension frame with no cross-frame DOM scroll API) and non-HTML / broken-script documents degrade gracefully to no-op.

2. **Separate iframe pending slot (`_previewFramePending`) & explicit `gen`/`docPath`/cancellation lifecycle:**
   - **Separate slot from `_previewScroll`:** Store pending iframe scroll restoration in `card._previewFramePending` (for both `preview.js` `kind === "frame"` and `panelcard.js` `.mockup-frame`), NOT `card._previewScroll`, so `fill()` -> `resumeView()` (`preview.js#L142,L156-L160`) and `setFrameZoom()` (`preview.js#L443`) NEVER clear pending iframe scroll before `wsPreviewReady` arrives.
   - **Same-file-only carry-forward rule:** In `preview.js` `load(card, reload)`, carry live scroll forward into `card._previewScroll` / `card._previewFramePending` ONLY when `(reload === true || sameShownFileKey(card, d)) && !d.line` (where `sameShownFileKey` matches the card's currently displayed `previewKey(d)` / `(out, root, path)` without `line`). Switching a preview slot or global/existing card to a different file/path MUST reset scroll to `(0, 0)`.
   - **`docPath` scoping:** Inside the iframe, normalize `docPath = location.pathname + location.search` (for `/fs/cap/<cap>/<rel>`, `/fs/ocap/<cap>/<rel>`, and `/fs/mock/<cap>/<rel>`, strip the rotating `/s/<rid>/fs/{cap,ocap,mock}/<cap>/` capability prefix when reporting/comparing or normalize to the bundle/file relative path so capability rotation across reloads/F5 matches the same document while multi-member `/fs/mock/` sub-pages like `sub.html` vs `index.html` remain distinct!). Every `wsPreviewReady`, `wsPreviewScroll`, and `wsPreviewRestoreScroll` message carries `docPath`; host only restores when `msg.docPath === pending.docPath` (or when `pending.docPath` is absent for legacy/initial load of the entry document, binding on first load).
   - **`gen` lifecycle, multi-stage replay, and clamp protection:**
     - Assign a monotonic `gen` per restore intent on `card._previewFramePending` (incremented on reload, file change, or `unmountFrame` -> `mountFrame` remount).
     - Host keeps `card._previewFramePending` active across BOTH `DOMContentLoaded` and `load` `wsPreviewReady` signals (so late images/fonts still reach the full target offset) until EITHER:
       1. Child reports `{ wsPreviewRestoreDone: true, gen, docPath }` (or `settled: true` on `wsPreviewScroll` after `load` + layout settle when target offsets are reached within `<= 2px` or clamped at max scroll after `load`),
       2. Child reports `{ wsPreviewRestoreCancel: true, gen, docPath }` triggered by user input (`wheel`, `touchstart`, `pointerdown`, or scroll/nav keys inside the iframe), which marks that `gen` cancelled on the host so subsequent `load` signals in the same `gen` do NOT re-apply old scroll, OR
       3. `gen` advances on a new reload, remount, or file switch.
     - While a restore is actively replaying inside the iframe (between receiving `wsPreviewRestoreScroll` and settling or user-cancelling), the child tags intermediate scroll updates with `clamped: true` (or suppresses overwriting reports) so intermediate pre-image offsets (e.g., `y = 800` before images expand `scrollHeight` to `5000`) NEVER overwrite `card._previewFramePending` or `card._previewFrameScroll`.
     - Host resolves the owning card by walking active `card.body` / registered frames (handling `pauseDocFrames(true)` unmounts at `dashboard-frames.js#L311-L314` cleanly).
   - **`viewState(card)` MUST export pending targets (never return `null` merely because restore is pending):**
     - `preview.js#L145` (`if (card._previewScroll || ...) return null`) and `panelcard.js` MUST NOT return `null` when a restore is pending, because hiding/folding seeds pending body scroll (`card._previewScroll` / `card._panelBodyPending`) and a quick session switch or second F5 before iframe `load` completes leaves `card._previewFramePending` in flight.
     - For body scroll: export the pending target (`card._previewScroll` / `card._panelBodyPending`) when set; otherwise live DOM scroll when `viewLive(body)`; otherwise `card._lastScroll` (returning `null` only when the card has never been filled/mounted and has no pending/last state).
     - For frame scroll: export the pending target (`card._previewFramePending`'s `{ docPath, x, y, targets }`) when set; otherwise `card._previewFrameScroll`.
     - Align `testdata/gallery-view-state.test.cjs#L54,L58,L112` (where `pane.viewState()` previously expected `null` while pending) so exporting the pending reading position `{ scrollTop: 123, ... }` preserves it even when no prior `viewTable` entry exists.

3. **Fold/unfold & `content-visibility: auto` resilience with zero-layout clamp filtering:**
   - **State flags instead of layout reads in `scroll`:** Maintain lightweight boolean flags on the card/body (`card._scrollFillReset`, `card._scrollHidden`, `card._scrollRestoring`) toggled ONLY at DOM lifecycle edges (`fill()` clear/append, `foldUnit()`, `contentvisibilityautostatechange`, and `resumeView()`), NEVER calling `viewLive()` / `checkVisibility()` / `getBoundingClientRect()` inside `scroll` handlers.
   - **Ignore browser-reset `scroll` events:** When `_scrollFillReset` or `_scrollHidden` is true (or `body.clientHeight === 0` only if already hidden-flagged), `scroll` events do NOT overwrite `card._lastScroll`.
   - **Seed on hide & reveal:** When folding (`foldUnit(u, true)` in `cards-unit.js#L178-L191`) or skipping (`contentvisibilityautostatechange` with `e.skipped === true`), seed `card._previewScroll` (for inline cards) / panel pending scroll from `card._lastScroll` if non-default; on `sized()` (`foldUnit(u, false)` -> `#L187`) or `e.skipped === false`, replay via `resumeView` / `viewResume` (`cards-view-state.js#L87-L91`, updated generically to call `c.k.resumeView` or `c.k.sized`).
   - **Keep `preview.js` standalone Node VM safe (`html-preview-zoom.test.cjs`):** Guard all `WsCards` helper calls inside `preview.js` with `typeof cards !== "undefined" && cards && cards.<helper>` (and `typeof window.WsCards !== "undefined"`), and keep `preview.js` strictly `< 40,960` bytes with LF-only line endings (`html-preview-zoom.test.cjs#L648-L651`) by placing shared helpers in `cards-view-state.js` (`6,013` bytes) / a new `cards-scroll.js` in `cardsScriptFiles` (`pages.go#L372-L383`, `asset_source_test.go#L50`).
   - **Preserve `gallery-view-state.browser.cjs#L100-L115` (`__readingCost: {scroll:0, storage:0, timers:0}`):** Attach passive `scroll` listeners only once on card/pane/mount initialization (NEVER inside `viewState`, `restoreView`, `resumeView`, or `snapshotView`), perform ZERO `setTimeout`/`setInterval` calls in scroll/viewState paths, and perform ZERO `sessionStorage.setItem` calls inside `WsCards.snapshotView()`.

4. **Dedicated `sessionStorage` mirror key (`"ws.dashboard.card-scroll.v1"`), exact schema, caps, and global gallery mirror:**
   - **Separate key:** Persist card/panel scroll state under a dedicated key `"ws.dashboard.card-scroll.v1"` — NEVER inside `"ws.dashboard.session-views"` (`dashboard-session-view.js#L2,L72`) so `QuotaExceededError` cannot evict pane/conversation F5 anchors.
   - **Exact serialized JSON schema & identity keys:**
     ```json
     {
       "v": 1,
       "global": {
         "ts": 1733620000000,
         "cards": {
           "c:<globalCardId>": { "x": 0, "y": 187, "frame": { "docPath": "global.html", "x": 0, "y": 420, "targets": [{ "sel": "div:nth-of-type(2)", "x": 0, "y": 90 }] } }
         }
       },
       "sessions": {
         "<sessionKey>": {
           "ts": 1733620000000,
           "cards": {
             "c:<cardId>": { "x": 12, "y": 321, "frame": { "docPath": "page.html", "x": 0, "y": 500, "targets": [{ "sel": ".inner-scroll", "x": 10, "y": 240 }] } }
           }
         }
       }
     }
     ```
     (`sessionKey` matches `viewTable(false)`'s `opt.key.slice("ws.dashboard.cards.".length)`; `cardKey` matches `"c:" + c.id`.)
   - **Bounds, LRU eviction, empty-row clearing, and corruption tolerance:**
     - **Session cap:** max `50` sessions (evict oldest `ts` first).
     - **Per-session card cap:** max `32` most-recently-updated cards per session.
     - **Per-frame nested target cap:** max `8` targets; if `> 8` scrollable elements are scrolled inside an iframe, retain the `8` most recently non-zero-scrolled containers (LRU), cap each selector `sel` at `<= 256` chars, and skip unmatched selectors on restore without throwing.
     - **Total serialized byte budget:** `<= 256 KiB` (`262,144` UTF-8 bytes, measured explicitly via `new TextEncoder().encode(json).length <= 262144` so non-ASCII file paths and selectors are accounted accurately); if serialized UTF-8 byte length exceeds budget, evict oldest sessions (and if still over budget, oldest/largest entries or catch `QuotaExceededError` safely).
     - **Empty-row clearing & `viewWrite` frame retention:** Update `viewWrite` (`cards-view-state.js#L10-L15`) so entries with non-default `frame` (`frame.x > 0 || frame.y > 0 || (frame.targets && frame.targets.length > 0)`) are retained alongside `scrollTop`, `scrollLeft`, `inlinePreview`, and `zoom`; delete entries when ALL fields return to default, and **delete empty `sessions[sessionKey]` (or `global.cards` entries) from `"ws.dashboard.card-scroll.v1"`** when a session's cards all return to defaults so stale offsets never reappear on F5.
     - **Malformed data:** If `sessionStorage.getItem("ws.dashboard.card-scroll.v1")` holds invalid JSON, wrong `v !== 1`, or unexpected types, ignore cleanly and remove/overwrite the corrupt entry without throwing.
   - **Global gallery mirror:** Mirror `viewTable(true)` (`"ws.gallery.global-view"`, `cards-view-state.js#L3-L6,L101-L108`) in the `"global"` slot and hydrate `viewTable(true)` on `viewMount()` so global file cards survive F5 too.

5. **Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`:
   - Every protocol addition (`wsPreviewReady`, `wsPreviewScroll`, `wsPreviewRestoreScroll`, `wsPreviewRestoreCancel`, `wsPreviewRestoreDone` over `postMessage`) and storage addition (`"ws.dashboard.card-scroll.v1"` in `sessionStorage`) is additive and optional:
     - **Forward/backward evidence:** Old iframe documents without the updated `previewZoomBridgeScript` emit no scroll/ready messages and ignore unknown `wsPreviewRestoreScroll` messages. Old parent hosts ignore new messages because `onPreviewZoomMessage` (`preview.js#L348-L349`) and `onMockupZoomMessage` (`cards-zoom.js#L229-L230`) check `var dir = e.data.wsPreviewZoom; if (dir !== 1 && dir !== -1 && dir !== 0) return;`. Existing `"ws.dashboard.session-views"` (`dashboard-session-view.js#L2-L8,L72`) is untouched. No MCP tools, `/mcp` hello, SQLite schemas, config manifests, or HTTP route contracts change.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **No `/lead-mockup` needed** (`ai-docs/manuals/live-ui-workflow.md#L16-L19`): non-visual scroll preservation and bridge behavior only; no layout or CSS styling changes.
- **Classic-script authoring boundary (`ai-docs/manuals/frontend-typescript.md#L9-L17`):** Extend existing classic-script fragments (`cards-view-state.js`, `preview.js`, `panelcard.js`, `dashboard-session-view.js`, `dashboard-frames.js`) rather than migrating classic fragments to TypeScript as a side effect.
- **40,960-byte soft guard & LF line endings:** `preview.js` (`40,467 B` today; pinned by `html-preview-zoom.test.cjs#L648-L651`), `cards-view-state.js` (`6,013 B`), `panelcard.js` (`14,269 B`), `dashboard-session-view.js` (`10,399 B`), `cards-unit.js` (`29,960 B`), `cards-mount.js` (`24,479 B`), and any new `cards-*.js` fragment MUST remain strictly under `40,960` bytes with LF-only line endings. `dashboard-frames.js` (`44,515 B`) is grandfathered above `40,960` bytes; keep any edit there minimal (`<= ~15` lines).
- **Performance & test-cost invariants:**
  - Zero file/disk I/O on scroll or session view save/restore; `sessionStorage` writes run ONLY in `saveSessionView()` (`pagehide` / session swap / shell drop), never per scroll event and never inside `WsCards.snapshotView()` (`gallery-view-state.browser.cjs#L100-L115`).
  - Zero forced synchronous layout reads (`checkVisibility`, `getBoundingClientRect`, `offsetWidth`) inside `scroll` handlers; iframe bridge throttles scroll reports via `requestAnimationFrame` and caps nested targets at `8`.
  - Browser & Go tests MUST follow `ai-docs/manuals/testing.md` (event-driven waits / DOM state predicates, NO `time.Sleep` or fixed `setTimeout` test delays).
- **Security invariants:** Keep `sandbox="allow-scripts"` (no `allow-same-origin`), strict CSP (`fsCapabilityCSP`, `fsMockCSP`), `/fs/view/` and `/fs/oview/` exclusion from `wantsPreviewZoomBridge`, and `e.source` identity checks on both sides of `postMessage`.

## Prior Decisions

- `2026-12-08`, owner `(2894)=a`: "Full package scope: inline file cards, sandboxed HTML `<iframe>` file cards (`/fs/cap/`, `/fs/ocap/`), pinned panel & mockup cards (`panelcard.js`, `/fs/mock/`, `.doc-frame`), bounded `sessionStorage` mirroring for F5, and graceful no-op for `kind === \"pdf\"` and non-HTML/broken-script documents." — bearing: constrains
- `dashboard-session-view.js#L1-L6,L72`: "Retain only tab-local reading metadata in `sessionStorage` with a 50-session cap and fail-safe `try/catch` storage writes." — bearing: constrains
- `dashboard-frames.js#L300-L315`: "`pauseDocFrames(true)` unmounts mockup iframes during swap hand-off while placeholders retain geometry." — bearing: constrains
- `preview.js#L108-L110`: "Reload asks `/fs/preview` afresh and mints a new capability URL for sandboxed frames whose window is opaque to the page." — bearing: constrains
- `testdata/gallery-view-state.browser.cjs#L100-L115`: "`WsCards.snapshotView`, `WsPreview.{viewState,restoreView,resumeView}`, and `scroll` event dispatch must incur `{scroll:0, storage:0, timers:0}` (zero listener registrations, storage writes, or timers during view-state calls)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/{preview.js,cards-view-state.js,panelcard.js,dashboard-session-view.js,cards-mount.js,cards-unit.js,dashboard-frames.js}`, `fs_capability.go`, `mockup_route.go`, `pages.go`, `asset_source_test.go` |
| scope.surface | cross-module | wsdashboard card framework/preview/panel/session-view JS and capability/mockup HTML injection (`fs_capability.go`, `mockup_route.go`), tested via Node + Go + Chromium |
| scope.new_public_symbol | yes | exports `exportViewState` / `importViewState` (and shared scroll-bridge/tracking helpers) on `window.WsCards` (`cards-mount.js`) for `dashboard-session-view.js`, `preview.js`, and `panelcard.js` |
| scope.new_type_contract | yes | additive T0 `postMessage` contract (`wsPreviewReady`, `wsPreviewScroll`, `wsPreviewRestoreScroll`, `wsPreviewRestoreCancel`, `wsPreviewRestoreDone`) and dedicated `ws.dashboard.card-scroll.v1` `sessionStorage` schema |
| scope.test_surface | new-files | extends `gallery-view-state.test.cjs`, `html-preview-zoom.test.cjs`, `panelcard.test.cjs`, `fs_capability_test.go`, `mockup_route_test.go`, plus new `file_card_scroll_browser_test.go` and `testdata/file-card-scroll.browser.cjs` |
| complexity.reuse_points | confirmed | read `preview.js`, `cards-view-state.js`, `cards-mount.js`, `cards-unit.js`, `cards-zoom.js`, `panelcard.js`, `dashboard-frames.js`, `dashboard-session-view.js`, `dashboard-session-swap.js`, `files-dom.js`, `fs_capability.go`, `fs_outside.go`, `mockup_route.go`, `doc-frame.js` |
| complexity.side_effect_risk | moderate | touches `preview.js` reload path, `cards-view-state.js` / `dashboard-session-view.js` lifecycle, `content-visibility: auto` reveal, `panelcard.js` SSE sync, and opaque-origin iframe messaging |
| risk.correctness | moderate | async iframe readiness, delayed `.doc-frame` height landing, `unmountFrame`/`mountFrame` cycling, clamp-event filtering, and user-scroll cancellation races require clean `gen`/`docPath` and single-writer guards |
| risk.fit | low | extends existing `WsCards` `viewState`/`restoreView`/`resumeView`, `previewZoomBridgeScript`, and `dashboard-session-view.js` `sessionStorage` lifecycle |
| risk.test | moderate | real Chromium E2E tests required for `sandbox="allow-scripts"` opaque origins, nested container scroll, `content-visibility: auto`, and F5 reloads |
| risk.security_or_contract | moderate | must preserve `sandbox="allow-scripts"` opaque origin, CSP `connect-src 'none'`, `e.source` verification on `postMessage`, and T0 backward/forward compatibility |

## Phases

### Phase 1: Inline File Cards, Visibility/Fold Resilience & Dedicated `sessionStorage` Mirror

- **Fix explicit same-file reload & preserve different-file reset in `agents-plugin-tool/internal/wsdashboard/assets/preview.js`:**
  - In `load(card, reload)` (`#L527-L565`), track the currently displayed file key (`card._previewShownKey = previewKeyNoLine(d)` when `fill()` renders a file). Before calling `draw(card, v)` on response, carry live scroll forward into `card._previewScroll` (and `card._previewFramePending` in Phase 2) **ONLY** when `(reload === true || card._previewShownKey === previewKeyNoLine(d)) && !d.line` and `!card._previewScroll`.
  - When a card or explorer preview slot switches to a different file/path (`open` at `#L847-L854`, `updateGlobal` at `#L648-L657`), clear `_previewScroll` / `_previewFramePending` / `_lastScroll` so different files always open at `(0, 0)` (`#L141`). Explicit `d.line > 0` jumps (`#L175-L181,L496`) continue to override and clear `_previewScroll`.
  - Keep `preview.js` standalone Node VM safe (`html-preview-zoom.test.cjs` loads `preview.js` without full `WsCards`): guard every `WsCards` helper call inside `preview.js` with `typeof cards !== "undefined" && cards && cards.<helper>`, and keep `preview.js` strictly `< 40,960` bytes with LF-only line endings.
- **Zero-layout passive scroll tracking & fold/visibility seeding (`preview.js`, `cards-view-state.js`, `cards-unit.js`):**
  - Attach a single passive `{ capture: true, passive: true }` scroll tracker once at card/pane/mount initialization (NEVER inside `viewState`, `restoreView`, `resumeView`, or `snapshotView`, preserving `gallery-view-state.browser.cjs#L100-L115` `{scroll:0, storage:0, timers:0}`).
  - Guard `card._lastScroll` with zero-layout boolean state flags (`card._scrollFillReset`, `card._scrollHidden`, `card._scrollRestoring`) toggled at `fill()` (`#L138-L142`), `foldUnit()` (`cards-unit.js#L178-L191`), and `contentvisibilityautostatechange`: browser-initiated clamp/zero `scroll` events during `fill()` clear, fold hide, or `content-visibility: auto` skip MUST NOT overwrite `card._lastScroll` (and the `scroll` handler performs ZERO `viewLive`/`checkVisibility`/`getBoundingClientRect` calls).
  - Update `preview.js` `viewState(card)` (`#L144-L148`) so it NEVER returns `null` merely because `card._previewScroll` or `card._previewFramePending` is pending:
    - Body scroll source priority: pending `card._previewScroll` when set -> live DOM `card.body` when `cards.viewLive(card.body)` -> `card._lastScroll` when `card._previewFilled` is true (returning `null` only when unfilled and no pending state exists).
    - Frame scroll source priority (Phase 2): pending `card._previewFramePending` (`{ docPath, x, y, targets }`) when set -> `card._previewFrameScroll`.
    - Update `testdata/gallery-view-state.test.cjs#L54,L58,L112` where `pane.viewState()` previously expected `null` while pending so exporting pending `{ scrollTop: 123, ... }` preserves the position without requiring a prior `viewTable` entry.
  - Seed `card._previewScroll` from `card._lastScroll` when hiding (`foldUnit(u, true)` and `contentvisibilityautostatechange` `e.skipped === true`) and replay on `Card.prototype.sized()` (`cards-unit.js#L519`), `contentvisibilityautostatechange` (`!e.skipped`), `viewFlush()`, and a shared `ResizeObserver` when an async image decode or layout resize expands `scrollHeight`/`scrollWidth` to fit the saved offset. Cancel pending restore immediately on user `wheel`/`touchstart`/`pointerdown`/`keydown`.
- **Retain frame-only entries in `viewWrite` & generic `viewResume` (`cards-view-state.js`):**
  - Update `viewWrite` (`#L10-L15`) so entries with non-default `frame` (`state.frame && (state.frame.x > 0 || state.frame.y > 0 || (state.frame.targets && state.frame.targets.length > 0))`) are retained rather than deleted when `scrollTop === 0 && scrollLeft === 0 && zoom === 1`.
  - Update `viewResume(c)` (`#L87-L91`) to call `c.k.resumeView(c)` (or `c.k.sized(c)`) generically when defined, so `"panel"` and any other card kind participate in `viewFlush()`.
- **Dedicated `sessionStorage` mirror (`"ws.dashboard.card-scroll.v1"`, `cards-view-state.js`, `cards-mount.js`, `dashboard-session-view.js`):**
  - Export `exportViewState()` / `importViewState(doc)` on `window.WsCards` (`cards-mount.js`).
  - In `dashboard-session-view.js` `saveSessionView()` (`#L59-L73`), AFTER `WsCards.snapshotView()` (`#L61`) returns (keeping `snapshotView()` free of `sessionStorage` writes for `__readingCost`), serialize both the active session table (`viewTable(false)`) and global gallery table (`viewTable(true)`) into `"ws.dashboard.card-scroll.v1"` using schema `{ v: 1, global: { ts, cards }, sessions: { [sessionKey]: { ts, cards } } }`.
  - Enforce caps: max `50` sessions (oldest `ts` evicted), max `32` most-recently-updated cards per session, max `8` nested targets per frame, and total serialized UTF-8 byte budget `new TextEncoder().encode(json).length <= 262144` (`256 KiB`), wrapped in `try/catch` for `QuotaExceededError`. When a session's cards all return to defaults, **delete `sessions[sessionKey]`** (and clear empty `global.cards` entries) so stale offsets never reappear on F5. Ignore and clean up malformed JSON or `v !== 1` records silently.
  - On `viewMount()` (`cards-view-state.js#L48-L59`), hydrate empty `viewTable(false)` and `viewTable(true)` tables from `"ws.dashboard.card-scroll.v1"`.

### Result (6c0544b38) - 2026-12-08

Implemented same-file reload carry-forward, different-file/explicit-line reset, passive body tracking, fold/visibility seeding, media-load/resize replay, and input cancellation. Shared helpers keep pending targets exportable during hidden or incomplete restores. The dedicated tab-local mirror preserves session and global entries, enforces the session/card/target/UTF-8 bounds, tolerates corrupt or unavailable storage, and deletes default entries without adding storage writes to `snapshotView()`.

Verification: focused Node suites passed; the final `TestCardScrollHelpers` suite passed 7/7 and `TestGalleryViewStateHelpers` passed 11/11. Frontend build produced 45 bundles and `npm --prefix frontend run verify` passed both TypeScript configurations and 2,752 tests (0 failed, 0 skipped) on `w5090`. Real Chromium checks cover both axes for text, Markdown, diff, image, and explorer previews, including native content-visibility skip/reveal, skipped session swaps, same-file reloads, and F5.

The final local syntax checks passed for standalone scripts and assembled `cards.js`/`dashboard.js`. Eighteen covered assets pass the <40,960-byte and LF guards. The blanket guard also encounters unchanged `cards-toolbar.js` at 43,079 bytes; byte comparison with `develop` confirms this pre-existing size exception. No tracked empty `ai-docs/.plans/` stub or generated `assets/generated/*.mjs` was introduced by the branch.

### Phase 2: Sandboxed HTML `<iframe>` Scroll Bridge (`fs_capability.go`, `mockup_route.go`, `preview.js`, `cards-view-state.js`)

- **Extend `previewZoomBridgeScript` (`agents-plugin-tool/internal/wsdashboard/fs_capability.go#L376-L429`):**
  - Retain existing `Ctrl`/`Meta` wheel zoom and `Ctrl+0` reset behavior (`fs_capability_test.go#L495`).
  - Compute normalized `docPath` inside the iframe from `location.pathname + location.search` (stripping the rotating `/s/<rid>/fs/(cap|ocap|mock)/<cap>/` prefix when present so new capability URLs across reloads/F5 match the same document while multi-member `/fs/mock/` sub-pages remain distinct).
  - **Scroll capture:** Passive `window` `scroll` and capture-phase `document` `scroll` listeners, throttled via `requestAnimationFrame` (zero idle timers), posting `{ wsPreviewScroll: { docPath, x, y, targets, clamped, settled } }` to `window.parent`. Collect root `(window.scrollX, window.scrollY)` plus up to `8` scrolled nested containers (`scrollTop > 0 || scrollLeft > 0`), retaining the `8` most-recently-scrolled non-zero containers (LRU) when `> 8` exist, with bounded deterministic selectors (`<= 256` chars, depth `<= 16`).
  - **Readiness & restoration:** Post `{ wsPreviewReady: 1, docPath }` on `DOMContentLoaded` and `load` (or immediately if `readyState !== "loading"`). Handle `{ wsPreviewRestoreScroll: { gen, docPath, x, y, targets } }` strictly when `e.source === window.parent` and `msg.docPath === docPath`: apply `window.scrollTo(x, y)` and matching `targets` (`querySelector`, skipping missing selectors cleanly without throwing) across `DOMContentLoaded`, `load`, and up to two `requestAnimationFrame` layout-settle passes. Mark intermediate scroll events during active replay as `clamped: true`, post `{ wsPreviewRestoreDone: true, gen, docPath }` when settled after `load`, and on user input (`wheel`, `touchstart`, `pointerdown`, `keydown` passive capture) abort replay immediately and post `{ wsPreviewRestoreCancel: true, gen, docPath }`.
  - Keep `injectPreviewZoomBridge` strictly gated by `wantsPreviewZoomBridge(r)` on `/fs/cap/`, `/fs/ocap/`, and `/fs/mock/`, never modifying `/fs/view/`, `/fs/oview/`, SVG, or non-HTML assets, and leaving `fsCapabilityCSP` and `fsMockCSP` untouched.
- **Host-side `kind === "frame"` scroll bridge (`preview.js` + `cards-view-state.js`):**
  - Register active preview/mockup iframes in the shared host scroll-bridge registry; validate `e.source === item.frame.contentWindow` (`preview.js#L353`) on every message.
  - Store pending iframe restore in `card._previewFramePending = { gen, docPath, x, y, targets, cancelled }` (isolated from `card._previewScroll` so `fill()` -> `resumeView()` and `setFrameZoom()` never clear it), and ensure `viewState(card)` exports `card._previewFramePending`'s `{ docPath, x, y, targets }` whenever in flight (falling back to `card._previewFrameScroll` once settled/idle) so quick session switches or a second F5 before iframe `load` completes never drop the target to `(0, 0)`.
  - Ignore `wsPreviewScroll` messages marked `clamped: true` so intermediate pre-image offsets never overwrite `_previewFramePending` or `_previewFrameScroll`; cache non-clamped positions matching `docPath` in `card._previewFrameScroll`.
  - Keep `card._previewFramePending` alive across both `DOMContentLoaded` and `load` `wsPreviewReady` signals until `wsPreviewRestoreDone` (`settled`), `wsPreviewRestoreCancel` (marking `cancelled: true` for that `gen` so a later `load` does not re-scroll), or `gen` advance.
  - Degrade `kind === "pdf"` (`preview.js#L197-L218`) and non-HTML/broken-script frames silently to no-op.

### Result (6c0544b38) - 2026-12-08

Implemented the additive opaque-frame scroll bridge with normalized document paths, root offsets, eight bounded LRU nested targets, source validation, generation fencing, readiness replay, clamp protection, and user cancellation. Pending frame state remains separate from body restoration and survives in-flight session changes. Existing sandbox/CSP restrictions and non-HTML/PDF behavior remain intact (T0).

Independent lite review found that a new document could leave an unreachable old-document restore blocking capture. After the repo-wide caller/alias/non-call-reader audit, `427400a72` retires both the stored and local pending intent on mismatched readiness and invalidates only cached state belonging to another document. The added regression covers preview and panel frames, late old-generation completion, and remount behavior.

Verification: race-enabled capability route/injection/edge-case, mockup serving/byte-safety, asset assembly, and HTML zoom contract tests passed on `w5090`. The final helper suite passed 7/7. Chromium acceptance verifies opaque origin, root/nested restoration and LRU bounds, capability rotation, delayed-image clamp retention, in-flight session switching, input cancellation, and document-path isolation.

### Phase 3: Pinned Panel & Mockup Cards (`panelcard.js`, `dashboard-frames.js`) & Verification

- **Register `viewState`, `restoreView`, and `resumeView`/`sized` on `"panel"` (`agents-plugin-tool/internal/wsdashboard/assets/panelcard.js#L337-L376`):**
  - `panelcard.js` `viewState(card)` exports pending targets (`card._panelFramePending` / `card._panelBodyPending`) whenever in flight rather than returning `null`, falling back to live `.bc-body` scroll when live or `card._lastScroll` / `card._panelFrameScroll`.
  - **Mockup panels (`card._panelIsMockup === true`, `.mockup-wrap > iframe.doc-frame.mockup-frame`):** Bind the mounted `<iframe>` to the shared host frame-scroll bridge, seeding `card._panelFramePending` on `restoreView(card, state)`, `applyArticle` rebuilds (`#L214`), and `dashboard-frames.js` `unmountFrame` (`#L355`) -> `mountFrame` (`#L71`) viewport eviction/remounts (and across `pauseDocFrames(true)` hand-offs at `#L311-L314`).
  - **Non-mockup `.doc-frame` panels (`data-srcdoc` inside `.panel-card-doc`):** Track passive `.bc-body` scroll (`card._lastScroll`, respecting zero-layout reset guards) and queue `card._panelBodyPending` on `restoreView(card, state)`, fold/visibility transitions, and `applyArticle` rebuilds (`#L214`) BEFORE `card.body.textContent = ""`.
  - **Single-scroll-writer ordering in `applyFrameHeights` (`dashboard-frames.js#L623-L682`):** After `kept.h.apply()` (`#L674`) and `BoardScroll.commitUpdate(update)` (`#L679`) complete, notify affected `.bcard[data-kind="panel"]` cards (`resumeView` / `sized`) so pending `.bc-body` scroll replays once `.doc-frame`'s `wbDoc: "height"` establishes scroll range (using `wbHistory.place` if scroll-owned, matching `dashboard-session-view.js#L74-L85`), cancelling immediately on user input.
- **Comprehensive verification & deterministic Chromium E2E (`file_card_scroll_browser_test.go` + `testdata/file-card-scroll.browser.cjs`):**
  - Add event-driven Playwright Chromium test (`waitForFunction` / `page.frames()`, zero `time.Sleep`) and extend offline Node VM / Go unit tests covering ALL settled scenarios:
    1. **Inline file cards & explorer panes:** Markdown, code/text, Diff, **image card**, and **explorer inline preview pane**, testing **both `scrollTop` and `scrollLeft` (horizontal scroll)** across explicit same-file reload (`load(card, true)`), **different-file switch (resets to 0, 0)**, **fold/unfold**, **`fold` (or `content-visibility: auto` offscreen skip) -> `switch session` -> `return`** (verifying seeded pending state is exported by `viewState` and restored, never dropped as `null`), `content-visibility: auto` offscreen scroll-away & return, SPA session switch `A -> B -> A`, and full browser reload (F5).
    2. **Sandboxed HTML `<iframe>` file card (`kind === "frame"` via `/fs/cap/`):** root `(scrollX, scrollY)` AND nested scrollable container (`> 8` scrollable elements LRU cap check) preserved across explicit reload (new capability URL), SPA session switch `A -> B -> A`, **`quick session switch away` (or second F5) before iframe `load` finishes -> `return`** (verifying in-flight `_previewFramePending` survives without reverting to `(0, 0)`), and F5 reload; verify user `wheel` input cancels late restoration and intermediate pre-image `clamped` scroll does not overwrite target.
    3. **Pinned panel & mockup cards (`panelcard.js`) & global gallery:**
       - Pinned `/fs/mock/` mockup panel preserves root + nested scroll across SPA switch, `WsPanelCard.sync()` SSE update, **`unmountFrame` <-> `mountFrame` viewport eviction/remount**, **multi-member `/fs/mock/` `docPath` mismatch guard** (navigating to sub-page does not misapply entry-page offset), and F5 reload.
       - Pinned `.doc-frame` (`srcdoc`) panel preserves `.bc-body` scroll after async `wbDoc: "height"` sizing across SPA switch, `WsPanelCard.sync()` SSE update, and F5 reload.
       - **Global gallery file card (`viewTable(true)`)** preserves scroll across F5 reload; clearing/resetting scroll removes empty `"ws.dashboard.card-scroll.v1"` session entries.
    4. **Security & out-of-scope invariants:** `sandbox="allow-scripts"` opaque `origin === "null"`, non-parent `wsPreviewRestoreScroll` and non-frame `wsPreviewScroll` spoofing ignored, `kind === "pdf"` and non-HTML/broken-script degrade to no-op, and `gallery-view-state.browser.cjs` `__readingCost` stays `{scroll:0, storage:0, timers:0}`.

### Result (6c0544b38) - 2026-12-08

Registered panel body/frame view-state lifecycle hooks and replay after committed asynchronous frame heights. Panel restoration survives SSE rebuilds, viewport eviction/remount, session switches, and F5. Chromium coverage also exercises global-gallery F5 and actual reset/close/save/F5 transitions. The second Important lite-review finding was fixed in `427400a72`: reset acceptance now drives production lifecycle and persistence rather than clearing memo tables directly.

The escalation isolated a fixture defect: after the text-card F5, the Markdown body had `scrollWidth === clientWidth === 500`, vertical content height 11,273, and cleared reset/hidden flags; its injected overflow stylesheet was absent. Markdown wraps naturally, so the unchanged two-axis `pos()` predicate could never succeed. `142d4f3aa` installs fixture CSS idempotently in the settled session document after every bind. The same lifecycle correction was applied to the older gallery fixture, including real history/live frame navigation (`cf798f9b6`). No arbitrary sleep or weakened range predicate was added. The exact browser event that lost the original one-shot DOMContentLoaded injection is not established. Earlier transient diagnostic `.catch` patches were not retained; available git history shows no predicate change, and a failure-only diagnostic reproduced the missing-CSS state before removal.

Final verification on `w5090`, always through `D:/sys_lock.sh remote w5090 parallel-run ... --sync '.'` with the configured Playwright module/browser paths:

- `go test -race -v -count=2 ./internal/wsdashboard -run "^TestFileCardScrollBrowser$"`: **PASS in both iterations, 41 checks each, 0 FAIL / 0 SKIP** (46.71s and 47.59s; `exec_stuffy-unwitting-entity`). A preceding sanity iteration also passed all 41 checks.
- Targeted race regressions passed for asset assembly, body/frame helpers, capability routes/injection, mockup serving/byte safety, HTML zoom, gallery helpers, wheel zoom, and panel frame reuse. Final gallery/helper rerun on `cf798f9b6` passed (`exec_riverbed-unsold-unusual`, package 22.335s): `TestGalleryViewStateBrowser` passed every scenario with 0 skips, including `__readingCost = {scroll:0, storage:0, timers:0}`.
- `GOOS=windows go vet ./internal/wsdashboard/...`: PASS.
- `go test -short -race -v -count=1 ./internal/wstestutil/... -run "^TestTestwaitRatchet$"`: PASS, 2,889 files parsed and 448 exact legacy exceptions (`exec_valuables-chief-vindicate`).
- Frontend build/typecheck/tests: PASS, 45 bundles and 2,752/2,752 tests, 0 skips (`exec_cardstock-cussed-dwindle`). Frontend and production source were unchanged by the final browser-fixture corrections.
- Broader `go test -short -race -count=1 ./internal/wsdashboard/... ./internal/wstestutil/...`: only `TestBoardKeepWiring` failed on its stale source-string assertion at `board_keep_test.go:55`; `wstestutil` passed. Both that test and the relevant production source are unchanged from `develop`: the test expects `btn.parentNode.replaceChild(page, btn)` / `watchBoard(page)`, while baseline code uses `liveNode.parentNode.replaceChild(next, liveNode)` / `watchBoard(target)`. This unrelated baseline failure remains unresolved.
- Local syntax/assembly and `git diff --check`: PASS; blanket size-guard baseline exception is recorded in Phase 1.

Independent `code-review-lite` examined the triple-dot `develop...142d4f3aa` range (merge base `a0be41315cd174681c5db5dd3dbbf302430b7bd0`). Report: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@6c551ccf/review-paths/74075b23-01-findings.md`; 0 Critical, 2 Important, both resolved in `427400a72` with regressions. The allocated lite workflow permits one pass and no re-review. No approved visual reference was linked. No merge, push, local Go test, worktree release, or installed Werkschaft change occurred.

## Execution Checkpoint - 2026-12-08

Code checkpoints: initial implementation `6c0544b3862156ea80adce478485ce35703a1507`; retry hardening `6fe44dbfe76cf2b3e734406e1f8e1cc3c890aab1`, branch `impl/develop/unlit-rule-squad`. All three phases remain incomplete and have no Results or independent review. No merge, push, local Go test, or installed Werkschaft modification occurred.

The retry corrected three concrete browser-fixture contracts: explorer `preview(path, options)` now receives its required options object; explorer scroll queries target the card's own pane instead of the hidden shared `.file-preview-body`; and non-mockup panel srcdoc emits the `wbDoc: "height"`/`docKey` messages that production documents emit. The panel fixture also creates horizontal host overflow, and iframe reload checks wait for a fresh preview render before checking restore completion. These fix harness defects without weakening scroll assertions.

Shared body tracking now retries on captured media load (an overflowing image can grow scroll range without resizing the observed wrapper/body) and removes all passive listeners during disposal/rebinding. A delegated repo-wide contract audit cited every caller/reader before these edits. The new Node regression checks delayed overflow restoration, user cancellation, and listener cleanup/rebinding; the focused suite passed 6/6. Syntax and `git diff --check` passed.

Remote evidence, in order:

- `exec_festival-affluent-hydrated`: 12 inline checks passed; explorer failed because its required options were missing.
- `exec_ferocious-overboard-imprint` / diagnostic `exec_eats-rubble-mauve`: explorer range wait was selecting the hidden shared pane; diagnostic locator exposed two matching elements.
- `exec_reprise-playoff-spruce`: admission timeout, no test result.
- `exec_jockstrap-paycheck-upload`: inline, explorer, opaque HTML root/nested LRU, reload/SPA/F5 and quick-switch checks passed; bare panel srcdoc never reported height, so the panel had no outer scroll range.
- `exec_retrain-broadly-catwalk`: complete Chromium acceptance passed **30 checks, FAIL 0, SKIP 0** after fixture corrections. This version still contained failure-only diagnostic `.catch` handlers; no diagnostic DOM reads executed on the successful path.
- Final `exec_scolding-configure-precise`: frontend build and typecheck completed; the frontend test summary reported **2,752 passed, 0 failed, 0 skipped**. After removing the temporary diagnostic catches and adding an active/non-inert/viewLive gallery wait, `go test -race -v -count=2 ./internal/wsdashboard -run "^TestFileCardScrollBrowser$"` reproduced the ORIGINAL first Markdown `pos()` range timeout after the first text-card F5 in **both iterations** (48.06s and 45.91s). The state-driven visibility wait did not resolve it. The shell's `&&` chain therefore did not reach targeted regression race tests, Windows vet, the timer ratchet, or broad short/race suites.

The diagnostic correlation is narrower than originally assumed: adding a failure-only `.catch` (whose layout/outerHTML reads do not run on success) also correlated with passing all 30 checks. Thus forced synchronous layout itself is not established as the cause. No restore-clamp production bug has been demonstrated; pending range guards and observer/media-load retries exist, but the original Markdown range/visibility/hydration race remains unresolved. Do not claim acceptance from the earlier one-off run, weaken `pos()`'s two-axis range/reset predicate, or add arbitrary sleeps.

This worker reached the required non-convergence boundary when the same original failure repeated twice in the final command. Continue at a higher tier from `6fe44dbfe` by isolating the Markdown range failure without diagnostic code changing the successful path's schedule, then run every remaining gate, independent `code-review-lite` over `develop...HEAD`, Phase 1-3 Results, and closure. The ticket remains in `ready/`; omitted: final verification, independent review, Phase Results, closure (blocked by repeated acceptance failure).

## Verification

- **Phase 1 & 2 local fast syntax, size-cap, and Node/TS checks (run locally on Windows):**
  - Syntax check on touched standalone JS + assembled `cards.js` / `dashboard.js` (`node --check`):
    ```bash
    node --check agents-plugin-tool/internal/wsdashboard/assets/preview.js
    node --check agents-plugin-tool/internal/wsdashboard/assets/panelcard.js
    node -e "const {readAssetSource}=require('./agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs'); const vm=require('node:vm'); new vm.Script(readAssetSource('wsdashboard','cards.js')); new vm.Script(readAssetSource('wsdashboard','dashboard.js'));"
    ```
  - Asset `< 40,960`-byte & LF-only guard (covers `preview.js`, `panelcard.js`, `dashboard-session-view.js`, and all `cards*.js` fragments including any new `cards-scroll.js`):
    ```bash
    node -e "const fs=require('node:fs'),path=require('node:path'),dir='agents-plugin-tool/internal/wsdashboard/assets'; const files=['preview.js','panelcard.js','dashboard-session-view.js',...fs.readdirSync(dir).filter(f=>/^cards(-.*)?\.js$/.test(f))]; for (const f of files) { const b=fs.readFileSync(path.join(dir,f)); if (b.length>=40960||b.includes(13)) throw new Error(f+': len='+b.length); }"
    ```
  - Node unit suites + frontend TypeScript verification:
    ```bash
    node --test agents-plugin-tool/internal/wsdashboard/testdata/gallery-view-state.test.cjs
    node --test agents-plugin-tool/internal/wsdashboard/testdata/html-preview-zoom.test.cjs
    node --test agents-plugin-tool/internal/wsdashboard/testdata/panelcard.test.cjs
    node --test agents-plugin-tool/internal/wsdashboard/testdata/link-folder-preview.test.cjs
    npm --prefix agents-plugin-tool/frontend run verify
    ```
- **Phase 2 & 3 Go unit, `vet`, AST ratchet, and Playwright Chromium E2E checks (run remotely on `w5090` — NEVER run `go test` locally):**
  - Go unit & asset assembly verification (closes Phase 2 bridge injection + Phase 1/3 assembly contracts):
    ```bash
    D:/sys_lock.sh remote w5090 parallel-run ticket-scroll 15 --sync '.' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsdashboard/... && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard/... -run "^(TestDashboardAssetSourceAssembly|TestFSCapabilityRoute|TestFSCapabilityPreviewZoomBridgeInjection|TestInjectPreviewZoomBridgeEdgeCases|TestBoardMockupRedirectAndFSMockServing|TestFSMockPreviewZoomBridgeInjectionAndByteSafety|TestHTMLPreviewZoomContracts|TestGalleryViewStateHelpers)$" && env -u WS_MCP_NAMESPACE go test -short -count=1 ./internal/wstestutil/... -run "^TestTestwaitRatchet$"'
    ```
  - Full Playwright Chromium E2E & `-race` final gate (closes Phase 3 E2E acceptance + zero regression):
    ```bash
    D:/sys_lock.sh remote w5090 parallel-run ticket-scroll-e2e 15 --sync '.' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard/... -run "^(TestGalleryViewStateBrowser|TestWheelZoomBrowser|TestBoardPanelFrameReuseBrowser|TestFileCardScrollBrowser)$" && env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wsdashboard/... ./internal/wstestutil/...'
    ```
