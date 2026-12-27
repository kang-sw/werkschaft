---
title: "최대화한 패널 안의 글을 누른 뒤 Esc를 눌러도 패널이 줄어들지 않음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed this red; its allow-list needs this stem until the fix lands
  261227-research-browser-red-leftovers: lists the same symptom for the second half of TestOverlayBrokerPairedBrowser
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f48a7bc46550afe5
sage-review-completeness-reviewed: f48a7bc46550afe5
promoted: 2026-12-27
completed: 2026-12-27
---

# Escape inside an article does not restore a maximized panel

## Background

Maximize a whiteboard panel, click inside its article and press Escape: the panel stays
maximized and covers the chat. The restore button in the panel head (`.d-min`) still works.

An article runs in a sandboxed `iframe.doc-frame`, so the host page never sees the key press.
Verified against HEAD `4db59d3f06` (paths under `agents-plugin-tool/internal/wsdashboard/`
unless noted; initial diagnosis in `ai-docs/ref/261227-browser-red-diagnosis-shard1.md`,
Part A item 1):

- **Host maximize/restore (`assets/cards-sheet.js`):** Escape restores a maximized card
  only from a host-document `keydown` listener (`cards-sheet.js:365-370`, calling
  `maximize(null)`). `maxed` (`cards-sheet.js:94-184`) holds a `Card`, a files explorer
  (`c.files`), or a topic/panel descriptor (`{topic, key, el, ...}`); in every case
  `maxed.el` stays in place in the DOM carrying `data-max` (`grow` `:276`, `maximize`
  `:160,180`). "Article fullscreen" is this same `[data-max]` maximize sheet
  (`sizeSheetFrames` `:281-288` posts `{ wbDoc: "size", maximized }` so `doc-frame.js:360,366`
  toggles `data-wb-max` on the frame's `<html>`; there is no native `requestFullscreen`).
  `window.WsCards` (`assets/cards-mount.js:506+`) currently exposes no helper to restore
  `maxed` for a given frame.
- **Sole sender of `wbDoc: "escape"` (`wswhiteboard/assets/doc-frame.js:669-673`):**
  `doc-frame.js` is the only sender of `wbDoc: "escape"` in the repository. It runs in
  every sandboxed srcdoc `iframe.doc-frame`: topic bodies, entry panels (including articles),
  chat replies (`#r-entries`), router cards (`#erouter-dock`), and panel cards
  (`assets/panelcard.js:105,177-180`). Mockup frames (`/board/mockup`) do not inject
  `doc-frame.js`; preview/webcard/media frames use other protocols; diagram fullscreen
  clones (`.wsv-fullscreen-frame`, `wswhiteboard/assets/viewer.js:30-45,139-145`) are
  deliberately not `.doc-frame` and handle Escape via `diagram-close`
  (`doc-frame.js:379-384`, `viewer.js:553,559,583-590`).
- **In-frame Escape suppression (`doc-frame.js:669-673`):** `doc-frame.js` suppresses the
  relay on `e.defaultPrevented`, `e.isComposing`/`keyCode === 229`, `focusedDiagram`,
  `html[data-animation-paused]`, and `WsCommandShortcut.hasTerminalFocus(e, d)`.
  In-article interactive overlays (`frontend/src/ws-view/terms.ts:310-312`,
  `compiler.ts:290-295`, `canvas-layout.ts:441-446` on deselect) call `preventDefault()`;
  there is no `<dialog>` / `showModal` in `ws-view`. Grounding note: the fallback static
  zoom overlay (`frontend/src/ws-view/zoom.ts:64`) currently closes `.wsv-zoom-overlay` on
  Escape without `ev.preventDefault()`, so check whether it needs `ev.preventDefault()` to
  uphold "One Escape does one thing".
- **Host message dispatch (`assets/dashboard-frames-nav.js:13-20,364-370,434-437`):**
  `docFrame(e.source)` resolves `e.source` to the exact `iframe.doc-frame` element `f` via
  `frameWins` when `inBoard(f) || convoFrame(f) || routerFrame(f)` (where `inBoard` covers
  `#r-board`, `#bgal`, and `#conv-pages` at `assets/dashboard.js:327-331`, covering topic,
  entry-panel, and gallery/docked `.bcard` panel-card frames; convo/router frames pass
  `convoFrameAllowed` with user activation). The `"escape"` branch (`:434-437`) currently
  passes the message only to `window.WsMiniFrameEmitter?.escape?.()`, which does nothing on
  a normal page and does not check `[data-max]` (`assets/dashboard-mini-frame-emitter.js:260-277`,
  `miniFrameHasLocalOverlay` checks `dialog[open], [aria-modal=true]:not([hidden]), .wbv, .wsv-fullscreen`
  only). Because `dashboard-frames-nav.js` also runs inside a mini-chat session frame
  (`dashboard-lifecycle.js:304-305`), restoring `maxed` when `maxed.el.contains(f)` before
  falling through to `WsMiniFrameEmitter?.escape?.()` handles both normal pages and mini
  chat (restoring focuses `sheetBtn(n, "d-max")` on the host document so the next Escape
  reaches the mini chat).
- **Test anchors:** `TestArticleMathAndStickyHostsBrowser`
  (`chat_view_browser_test.go:106,181`, `testdata/article-math-hosts.browser.cjs:165-179`)
  clicks `#p1 > summary > .d-max`, clicks `.wsv-deep-trigger` inside the article, presses
  Escape (`:171`), and clicks a chat disclosure (`:176-179`), which fails blocked by the
  board's own iframe `e1`. No run has confirmed the maximized state yet.
- **Note on `TestOverlayBrokerPairedBrowser` second half:**
  `overlay_broker_browser_test.go:23,78-81` (`testdata/overlay-broker-paired.browser.cjs:92-95`)
  calls `session.locator('#p1 .d-min').focus()` (a host-document button, not inside a
  `doc-frame`) before `tab.keyboard.press('Escape')`. By code reading that step does not
  take `wbDoc: "escape"` unless `focus()` failed to leave the nested frame at runtime (or
  there is a host listener ordering issue with `viewer.js:584`); verify with the runtime
  check in Phase 1.

## Decisions

Technical item settled by the lead under the Owner's standing low-risk autonomy.

- (8653) When the host receives the frame's Escape message and the frame belongs to the
  card that is maximized now, it restores that card. In every other case the message goes
  to the mini chat as before.
  Rejected: replaying an Escape key press on the host page, because other Escape actions
  would then also start from inside an article.
- (8655) On the `wbDoc: "escape"` maximize-restore branch only
  (`assets/dashboard-frames-nav.js:434-437`), require
  `navigator.userActivation.hasBeenActive` (using `(!ea || ea.hasBeenActive)`) instead of
  `isActive`, keeping page-visible (`!shHidden`), frame-visible
  (`!f.wbNext && !f.hidden && f.getClientRects().length`), `docKey`, and
  `maxed.el.contains(f)` so a frame can only restore the panel that holds it; the mini-chat
  relay keeps `navigator.userActivation.isActive`. Residual risk: a script in a maximized
  article can restore its own panel to normal size, and nothing more. Settled by the lead
  as a technical item under the Owner's standing low-risk autonomy.
  Rejected: keeping `isActive` (it expires after about 5 s, so Escape would fail in normal
  reading), and dropping the activation check altogether (a page nobody has touched should
  not react to a frame message).
- Compatibility tier: **T0** against `v0.56.2` (the `wbDoc: "escape"` postMessage already
  exists; internal browser host dispatch and `WsCards` helper only).

## Constraints

- Keep the message guards per `(8655)`: on the maximize-restore branch, require
  `navigator.userActivation.hasBeenActive`, page visible (`!shHidden`), frame visible
  (`!f.wbNext && !f.hidden && f.getClientRects().length`), `docKey` matching, and
  `maxed.el.contains(f)` (`dashboard-frames-nav.js:367-368,434-437`); the mini-chat relay
  keeps `navigator.userActivation.isActive`.
- One Escape does one thing. If the article handles the key itself (an in-article
  overlay/popover that calls `preventDefault()`, a fullscreen diagram, a paused animation,
  terminal focus), no message is sent today; keep that, and add `ev.preventDefault()` to
  `frontend/src/ws-view/zoom.ts:64` when closing `.wsv-zoom-overlay` so Escape never both
  closes the zoom overlay and restores the maximized panel.
- Inside the mini chat, a maximized panel is restored first; the next Escape goes on to the
  mini chat as today.
- The message already exists, so no cross-version surface changes (T0).
- Keep modified classic fragments within the Wave 2 ceiling (`<= 30,720 B`, LF-only):
  `cards-sheet.js` is `17,984 B` and `dashboard-frames-nav.js` is `28,245 B` (`2,475 B`
  headroom). `wswhiteboard/assets/doc-frame.js` (`33,847 B`) is not edited by this fix.
- New/modified waits in tests must be condition-based (`ai-docs/manuals/testing.md`);
  use headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 186d725cdf (2026-12-24, commit): "dashboard-frames.js is now a 3-way split (L1..551 frames / L552..1031 frames-nav / L1032..1115 frames-remount); each parent's fragment concatenation matches its pre-split SHA." — bearing: constrains
- 8cf6324804 (2026-12-05, commit): "Non-frame panel expansion (such as maximized/fullscreen conversation panels) must bypass skipsMeasure once offsetHeight exceeds minHeight+2 so card coordinates and maxScroll remain accurate." — bearing: constrains
- dfc3dcf9aa (2026-12-02, commit): "Uses transform-based sticky offsetting on .wsv-depth-sticky driven by rAF-throttled, deduplicated host->frame {wbDoc: 'viewport', top} messages for height-sized iframes." — bearing: supports
- c29135fd5c (2026-11-29, commit): "Split cards.js (171,909 B) into 9 single-IIFE fragments preserving single-IIFE closure semantics by joining cardsScriptFiles with empty string." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/cards-sheet.js, assets/cards-mount.js, assets/dashboard-frames-nav.js, frontend/src/ws-view/zoom.ts, plus browser/node tests in internal/wsdashboard/ |
| scope.surface | internal | internal browser message dispatch and cards maximize helper; existing wbDoc escape protocol unchanged |
| scope.new_public_symbol | no | internal window.WsCards method only; no exported Go or MCP API |
| scope.new_type_contract | no | T0; existing wbDoc escape message shape unchanged |
| scope.test_surface | existing | chat_view_browser_test.go:106, testdata/article-math-hosts.browser.cjs:165-179, overlay_broker_browser_test.go:23, board_json_golden_test.go:370, css_collision_test.go:297 |
| complexity.reuse_points | confirmed | cards-sheet.js:94-184,365-370 maximize(null); dashboard-frames-nav.js:13-20,434-437 docFrame(e.source); dashboard-mini-frame-emitter.js:269-277 WsMiniFrameEmitter.escape |
| complexity.side_effect_risk | low | scoped strictly to wbDoc escape when maxed.el.contains(f); all other Escape paths and non-matching frames keep existing behavior |
| risk.correctness | moderate | unconfirmed by runtime run yet; must verify activeElement and [data-max] after Escape first, and confirm mini-chat two-Escape sequence and zoom.ts preventDefault |
| risk.fit | low | uses a small helper exposed by cards-sheet.js on window.WsCards without leaking internal sheet state or altering doc-frame.js |
| risk.test | low | existing Playwright browser suites cover article math hosts, mini frame Escape, and overlay broker; new cases verify matching (including after host isActive becomes false), non-contained frame Escape rejection, in-article handled, and mini-chat sequence |
| risk.security_or_contract | low | T0; maximize-restore uses userActivation.hasBeenActive plus visibility, docKey, and maxed.el.contains(f) checks; mini-chat relay keeps userActivation.isActive |

## Phases

### Phase 1: Restore the maximized card on the frame's Escape

- First confirm the cause: run `TestArticleMathAndStickyHostsBrowser` alone and log
  `document.querySelector('[data-max]')` and `document.activeElement` right after Escape
  (`testdata/article-math-hosts.browser.cjs:171`). If the panel is not maximized at that
  point, stop and report; the cause is then another one.
- Apply `(8653)` and `(8655)` with a small call that `cards-sheet.js` exposes on
  `window.WsCards` (checking `maxed && maxed.el && maxed.el.contains(f)` and calling
  `maximize(null)`, returning whether it restored), not by reaching into its state from
  `dashboard-frames-nav.js`. In the `wbDoc === "escape"` branch
  (`assets/dashboard-frames-nav.js:434-437`), under `!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length`:
  first check `(!ea || ea.hasBeenActive)` and call the `window.WsCards` restore helper for
  `f`; only when no maximized card was restored and `(!ea || ea.isActive)` holds, relay to
  `window.WsMiniFrameEmitter?.escape?.()`.
- Verify that every frame kind carrying `doc-frame.js` (topic bodies, entry panels /
  article fullscreen `[data-max]`, chat replies, router cards, and gallery/docked panel
  cards via `panelcard.js`) is matched or passed through as specified, and add
  `ev.preventDefault()` when closing `.wsv-zoom-overlay` in `frontend/src/ws-view/zoom.ts:64`
  (rebuilding frontend bundles).
- Check whether the second half of `TestOverlayBrokerPairedBrowser`
  (`testdata/overlay-broker-paired.browser.cjs:92-95`, which focuses host button
  `#p1 .d-min` before Escape) has the same cause at runtime — note this check runs only
  once `261227-chore-browser-test-stale-expectations-and-fixtures` Phase 1's first-half
  `/api/locks` query repair (`overlay-broker-paired.browser.cjs:29`, not in `4e2f3cc4f8`)
  has landed; if that prerequisite is not yet in the base, record the check as not run.
  If run and it passes, note its row in `261227-research-browser-red-leftovers` as
  settled in the Result (otherwise leave it to `261227-research-browser-red-leftovers`
  and record the finding).

Verification:

- Run `go test -tags browser -run '^(TestArticleMathAndStickyHostsBrowser|TestArticleEscapeRestoreBrowser)$' ./internal/wsdashboard`
  with Playwright enabled (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set so
  tests produce explicit `--- PASS` and cannot silently skip):
  - `TestArticleMathAndStickyHostsBrowser` (`chat_view_browser_test.go:106`,
    `testdata/article-math-hosts.browser.cjs`) passes unchanged.
  - Add `TestArticleEscapeRestoreBrowser` in `chat_view_browser_test.go` (with paired
    `testdata/article-escape-restore.browser.cjs`) covering:
    1. Escape inside the article of a maximized panel restores it, including a case that
       waits with a single in-page `waitForFunction` until
       `!navigator.userActivation.isActive` on the host (condition-based wait, no fixed
       sleep), presses Escape directly afterward with no intervening `page.evaluate`
       (which can re-activate `isActive` via Playwright user gesture), and asserts both
       that `navigator.userActivation.isActive` was `false` when the host received the
       `wbDoc: "escape"` message and that the panel restores.
    2. Negative case: an Escape message from a `doc-frame` that is NOT inside the
       maximized panel does not restore it.
    3. An article that handles the key itself (`preventDefault()` / `.wsv-zoom-overlay` /
       paused animation / diagram fullscreen) keeps the panel maximized.
    4. Mini-chat sequence: inside the mini chat, the first Escape inside a maximized
       panel's article restores the panel and the next Escape reaches the mini chat.
       (Do not require `TestCommandShortcutAndMiniFrameBrowser` to pass here: it stops
       at `testdata/command-shortcut-mini.browser.cjs:573-574` for an open cause owned
       by `261227-research-browser-red-leftovers`, and its HTTP fixture gaps belong to
       `261227-chore-browser-test-stale-expectations-batch-2`.)
- `go test -count=1 -run '^(TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules)$' ./internal/wsdashboard`
  passes (`board_json_golden_test.go:370`, `css_collision_test.go:297`).
- Rebuild bundles (`node agents-plugin-tool/frontend/build.mjs`) and run
  `npm run --prefix agents-plugin-tool/frontend verify` (covering `frontend/src/ws-view/zoom.ts`).
- Allow-list handoff (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`): if
  the browser lane's allow-list names a repaired test when closing, remove its entry
  (otherwise note in the Result that the allow-list has not landed yet).

### Result (d25b95170e) - 2026-12-27

- **Cause confirmed at runtime:** Running `TestArticleMathAndStickyHostsBrowser` before edits showed that right after pressing Escape inside the maximized panel's article (`testdata/article-math-hosts.browser.cjs:171`), `#p1` still carried `data-max` (`data-board-max="true"`) and `document.activeElement` remained `iframe.doc-frame[data-doc-key="entry:e1"]`, covering the chat disclosure click.
- **What landed (`38320ec136`, `fe241cfdf3`, merged with `develop` `fcbe5ecaed28` at `d25b95170e`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js` + `cards-mount.js`: added and exposed `window.WsCards.restoreMaxedFrame(f)`, which checks `maxed && maxed.el && maxed.el.contains(f)` and calls `maximize(null)` without exposing `maxed` state.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js` (29,700 B LF-only on merged head, below the 30,720 B ceiling): in `wbDoc === "escape"`, under `!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length`, restores the containing maximized sheet under `(!ea || ea.hasBeenActive)` via `window.WsCards?.restoreMaxedFrame?.(f)` and returns early; otherwise relays to `window.WsMiniFrameEmitter?.escape?.()` under `(!ea || ea.isActive)`.
  - `agents-plugin-tool/frontend/src/ws-view/zoom.ts`: added `ev.preventDefault()` when closing `.wsv-zoom-overlay` on Escape so `doc-frame.js` (`e.defaultPrevented`) suppresses the relay and one Escape does one thing.
  - Tests: updated `frontend/src/ws-view/terms.test.ts` and `internal/wsdashboard/testdata/companion-shortcut.test.cjs`, and added `TestArticleEscapeRestoreBrowser` (`chat_view_browser_test.go`, `testdata/article-escape-restore.browser.cjs`) covering immediate + expired `isActive: false` receipt, non-contained frame rejection, in-article handled Escape (`preventDefault()`, `.wsv-zoom-overlay`, paused animation, fullscreen), and mini-chat two-Escape sequence.
- **Verification on `d25b95170e` (Mac local, `env -u GOTMPDIR`, headless Playwright):**
  - `node agents-plugin-tool/frontend/build.mjs && npm run --prefix agents-plugin-tool/frontend verify`: PASS (`typecheck`, `test` 5578/0, `test:node` 2639+57+1/0, `contract` ok; 0 warnings).
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -v -count=1 -run '^(TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)$' ./internal/wsdashboard`: PASS.
  - `WS_PLAYWRIGHT_MODULE=... PLAYWRIGHT_BROWSERS_PATH=... WS_REQUIRE_FRONTEND_BUILD=1 go test -v -count=1 -tags browser -run '^(TestArticleMathAndStickyHostsBrowser|TestArticleEscapeRestoreBrowser|TestBoardClosedPageChipBrowser)$' ./internal/wsdashboard`: PASS (`TestBoardClosedPageChipBrowser` 2.38s, `TestArticleMathAndStickyHostsBrowser` 3.21s unchanged, `TestArticleEscapeRestoreBrowser` 8.63s all 5 subcases including `isActive: false` receipt).
- **Review (`lite` over `fcbe5ecaed28..d25b95170e`):**
  - `code-review-lite` (`65ac2f99-01-findings.md`): clean, receipt recorded. Confirmed Q1 (zoom overlay Escape calls `ev.preventDefault()`, `doc-frame.js` skips relay, maximized panel stays maximized) and Q2 (mini-chat relay retains `ea.isActive` check).
  - `code-review-performance:medium` (`cc22a6b1-01-findings.md`): clean, receipt recorded. No escalation signal emitted.
- **Not run / follow-ups:**
  - `TestOverlayBrokerPairedBrowser` second-half runtime check not run (prerequisite `/api/locks` query repair from `261227-chore-browser-test-stale-expectations-and-fixtures` Phase 1 not yet landed; settled separately after chore 1 lands).
  - Browser lane allow-list cleanup not run (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility` allow-list has not landed yet).

