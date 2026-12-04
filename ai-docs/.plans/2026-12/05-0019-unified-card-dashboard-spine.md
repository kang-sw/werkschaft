# Spine: Unified Card Dashboard & Conversation Gallery (261204)

Ticket: `ai-docs/tickets/ready/261204-feat-unified-card-dashboard-and-gallery-scroll-conversation.md`
Branch: `impl/develop/chain-plow-geek` (worktree `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious`, base `develop @ cf9d827e8`).
Approved visual reference: `ai-docs/assets/mockups/261204/unified-card-dashboard/{index.html,styles.css,app.js}`
(strip CSS `styles.css:476-715`; strip render `app.js:162-343`; viewport `app.js:674-697`; strip wheel `app.js:888-924`; drop targets `app.js:927-1044`).
All assets: `agents-plugin-tool/internal/wsdashboard/assets/`. Paths below are relative to that dir unless rooted.

Every leaf reads the ticket, this spine, and the manuals in the ticket `## Constraints`
(dashboard-style, testing, performance, release-compatibility, frontend-typescript, shipped-surface-boundary).

## Global rules (every leaf)

- Classic-script assets are edited in place. No TS conversion. Pure conv-gallery model goes INTO `gallery.js`
  (extends existing classic `WsGallery`, consumed synchronously by the cards IIFE; ticket scope says
  "Extend WsCards / WsGallery (gallery.js)"). Recorded decision.
- File-size: a file already >= 40,960 B (`dashboard.js` 47.9K, `terminal.js` 48.8K, `cards-toolbar.js` 42.8K,
  `dashboard-layout.css` 40,775 is just under) MUST NOT grow; put new code in NEW registered fragments.
  Files under 40,960 B must stay under. New CSS goes in new file `dashboard-convo-gallery.css`
  (register in `pages.go` `dashboardStyleFiles` and in `testdata/css-layers.test.cjs` SMALL list).
  New JS cards-IIFE fragments are registered in `pages.go` `cardsScriptFiles` (and expected list in
  `asset_source_test.go` `TestDashboardAssetSourceAssembly`); new dashboard IIFE fragments in `dashboardScriptFiles`.
  `pages_script_map.go` derives spans automatically (verify). `scripts/generate-package-assets.py` is NOT for dashboard assets.
- Zero new `:has(` (css-layers `HAS_MAX = 58`), zero `will-change`, LF only, no `time.Sleep` in Go tests,
  `TestCSSClassesDoNotCollideAcrossModules` must pass (check `conv-*` names don't collide).
- Every new user-facing string (labels, titles, aria-labels, toasts) in ALL 11 `agents-plugin-tool/internal/wsi18n/tables/*.json`;
  `go test -count=1 ./internal/wsi18n` must pass.
- Commit each logical checkpoint via ws `git.commit` with `## AI Context`. Never amend/reset/rebase.
- Verification commands (run from `agents-plugin-tool/`):
  - `go test -count=1 ./internal/wsdashboard/... ./internal/wsi18n/...` (vm/node suites run when Node is present)
  - `node --test internal/wsdashboard/testdata/<file>.test.cjs` for focused node suites
  - `GOOS=windows go vet ./...`, `git diff --check`
  - Browser: `PLAYWRIGHT_BROWSERS_PATH="$HOME/Library/Caches/ms-playwright" WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test -count=1 -run 'TestGallery.*Browser' ./internal/wsdashboard/`

## Key facts about existing code (from survey)

- `WsCards` is ONE singleton controller (closure state `board, opt, gal, galEl, cards[], topics{}` in `cards.js:80-96`);
  cards IIFE = concatenation of `cardsScriptFiles` (`pages.go:343`) with shared closure. A second `WsCards.mount` overwrites state.
  The conv gallery is a SECOND ZONE inside the same controller, not a second mount.
- bgal renderer `buildGallery/divider/sweepGallery` (`cards-gallery.js:14-137`) is closure-coupled to `gal/pageEls/paneEls/splitEls/divEls/viewEl/plusEl`.
  Conv pages need their own maps; preferred: parameterize these three functions with a view-context object (bgal passes its own).
- Legacy record `ws.dashboard.cards.<cardIdentity>` = `{cards:[{id,kind,pinned,at,rank,fold,h,data}], topics:[{n,p,a,b,f,rank}], cw, gallery:{v:1,active,pages,rev}}`
  (`cards-unit.js:258-282`); unknown outer keys dropped by old persist.
- `ws.dashboard.cterm.<tabIdentity>` = bare array `[{id:"<daemon tid>",num:1}]` (`terminal.js:831`); live tabIdentity = rid = cardIdentity.
  Terminal card kind `"terminal"` data = `{tid, cwd}`; opening a card attaches to existing PTY (no new PTY).
- Explorer card kind `"explorer"` (`files-dom.js:580`) uses same `WsFiles.create` as standalone `#files`.
- Live grid today: base single column `"tabbar" "chead" "convo" "composer"`; two columns when `(>=760px && data-layout="split") || (>=1100px && data-layout!="tabs")`
  (`dashboard-layout.css:90-160`). `#agisland`, `#convo-bottom-btn`, `#convo-steer-all-btn` are grid siblings overlaid on area `convo` (`dashboard-composer.css:38-62`).
  Direct-child `.dgrid.live > X` selectors live in dashboard-layout.css, dashboard-composer.css, dashboard-agpanel.css, dashboard-conv-motion.css,
  dashboard-gallery.css, dashboard-compact.css, dashboard-compact-composer.css, dashboard-compact-themes.css.
- WsGallery `layout()` "narrow" = overlay-on-board whenever not Band 4 (`<1600` or no fourCol) — NOT the same as the new `<1100` unified strip.
- `live = !!$("tabbar")` (`dashboard.js:511`) is also true on SavedConversation. `setTab/setCtab/ctabDot/syncChead(.csum)/sizeFilesSheet` are private
  in the dashboard IIFE (`dashboard.js:528-720`, `dashboard-board-mount.js:25-38`); `dcSelectPanelInFrame` at `dashboard-daemon-bridge.js:357`.
- Drag resolver `over(x,y)` (`cards-drag.js:125`), commit `dragEnd()->galDrop()` (`cards-drag.js:37,218`); `pageAt/paneZone/drawZone` singleton-bound.
- Reveal seams: `originTopic` (`cards-unit.js:194`), `activate` (`cards-gallery.js:524`), `boardBoxes` (`dashboard.js:319`, `panelcard.js:22`), `boardJump` (`dashboard-frames.js:375`).
- WsGalPreview: `computePosition(dotRect,popRect,vw,vh)` right/left only (`gal-rail-preview.js:13`), `createController()` exists.
- WsGalLaunch: `attach(o)` at `gal-launch.js:194`; hard-coded ids `gal-launch-form`, `gal-launch-files-form` (`gal-launch.js:232,237`); `pin(c)` host callback.
- Narrow bgal rail order: Home(-1) → user pages → `+` → Global Pinned Panels → sys (`workpanel,ticketmap,git`) (`cards-gallery.js:319-383`, `gallery.js:114-136`).
- Tests: node model suites `testdata/gallery-{state,tree,wheel,frame-wheel,launch}.test.cjs` listed explicitly in `gallery_model_test.go` `TestGalleryModel`;
  Go cards harness `cardsDOM/galleryPrelude/boot` (`cards_test.go:334-470`); browser `gallery_browser_test.go` (`startGalleryFixture`, Node scripts `testdata/gallery*.browser.cjs`).

## DOM contract (live Adapter branch of `dashboard.tmpl`; Worktree branch and SavedConversation `#tabbar` unchanged)

Remove from live branch: `#tabbar`, `<section id="files">`, `#chead`/`#ctabs` (incl. `.d-ctab-add`). Keep everything else.

```html
<section id="conv-gal" class="conv-gal" aria-label="…">
  <header id="conv-strip" class="conv-strip" aria-label="…">
    <div id="conv-sys-group" class="conv-sys-group">
      <button type="button" class="gal-dot main" role="tab" data-tab-id="main" aria-selected="true" aria-label="…">{{icon "chat"}}<span class="tdot"></span></button>
    </div>
    <span class="conv-strip-sep" aria-hidden="true"></span>
    <div id="conv-tabs-scroll" class="conv-tabs-scroll" role="tablist"></div>   <!-- user tab dots (L3); unified-mode right group (L2 board dot, L4 rest) -->
    <button type="button" id="conv-tab-add" class="gal-dot empty conv-dot-add" aria-haspopup="true" aria-expanded="false" aria-label="…">+</button>
    <span class="csum"></span>
    <span id="conv-wheel-hint" class="conv-wheel-hint" aria-hidden="true">…</span>
  </header>
  <div id="conv-viewport" class="conv-viewport">
    <div id="convo-shell" class="convo-shell">          <!-- Page 0: never removed, never a .gal-pane -->
      #convo, #convo-bottom-btn, #convo-steer-all-btn, #agisland, #hud-tooltip, #composer (same inner markup as today)
      (.d-conv-motion-overlay, if JS appends one to #grid today, now goes into #convo-shell)
    </div>
    <div id="conv-pages" class="conv-pages"></div>     <!-- user-tab pages: .conv-page-panel[data-cv-tab=<id>] > .gal-split/.gal-pane trees -->
  </div>
</section>
<div class="dcv-edge">… (existing column handle, unchanged role)
<div id="bcol" class="bcol">…
```

- Page visibility: inactive Page 0 / inactive user pages stay mounted and laid out; JS sets attribute `data-cv-off` on them;
  CSS `[data-cv-off]{visibility:hidden;pointer-events:none}` (stacked absolutely in `#conv-viewport`). Never `display:none` on `#convo-shell`
  (keeps #convo scrollTop, streaming DOM, composer draft). On returning to Page 0 call the existing reveal path (`ConvoScroll.revealed()`).
- `#conv-gal[data-cv-active]` = `"main"` or the active user tab id.
- Unified (single-column) mode = NOT two-column condition above. JS helper sets `#grid[data-cv-unified]`; `galMode()` gains `unified: bool`.
  Unified grid rows: `auto minmax(0,1fr)`; `data-tab="convo"` → `#conv-gal` spans both rows, `#bcol` hidden (as today);
  `data-tab="board"` → `#conv-gal` shows only the strip (row 1, `#conv-viewport` hidden), `#bcol` row 2. `data-tab` is reused as the
  unified-mode left/right selector; `data-ctab` is retired for live.
- Brain compact (`:root[data-compact="1"]`): hide `#conv-strip`; `#convo-shell` fills; same visual as today.
- Strip styling scoped under `.conv-strip` (vertical `.gal-rail` untouched); classes per mockup: `.conv-sys-group .conv-strip-sep .conv-tabs-scroll
  .conv-dot-wrap .conv-dot-close .conv-dot-add .conv-wheel-hint .conv-tab-drop-line .conv-add-pop .conv-page-panel`; dots 28px, multi capsules `[data-multi="1"]`.

## Model contract (L1, pure, appended to `gallery.js`, exported on WsGallery; immutable like existing helpers)

Persisted companion key `ws.dashboard.cards.<cardIdentity>.convo`:
```js
{ v: 2, activeTabId: "main" | "<tabId>",
  tabs: [ { id: "main", main: true }, { id: "<tabId>", root: <split tree of {card}|{topic} leaves> }, ... ],
  cards: [ { id, kind, at, rank, fold, h, data } ],   // full records of cards docked in the conv gallery (no `pinned`)
  rev: <int> }
```
Runtime model `cv` = `{ active, tabs, rev }` (tabs[0] always the main tab); conv cards live as Card objects with `c.convo = true`.

API (names fixed; prefix `cv`):
- `CV_MAIN = "main"`; `cvEmpty()`; `cvRecord(m, cardRecs)` → persisted object above.
- `cvLoad(raw, o)` → `{ m, cards }`; `o = { cardOk(rec), legacyRefs: {ref:true} }`. Normalizes: v!==2/garbage → empty; main forced first & unique;
  user tab ids unique non-empty strings != "main"; roots via `normalize`; a ref appears once across tabs; refs present in `legacyRefs`
  (legacy bgal/board-owned cards or bgal-docked topics) are DROPPED from conv (legacy wins); `c:` leaves without a card record dropped;
  card records not referenced by any leaf get their own trailing tab (no loss); invalid active → "main".
- `cvRefs(m)`, `cvTabOf(m, ref)` (tab id or null), `cvTabIndex(m, id)`.
- `cvAddTab(m, ref, idx)` → new user tab holding leaf at user-index `idx` (clamped; main stays 0), removes ref from any other tab, becomes active.
- `cvPlace(m, ref, tabId, targetRef, zone)` → split (left/right/top/bottom) or swap (center) inside a USER tab via `splitAt`/swap; refuses `tabId === "main"` (returns m unchanged).
- `cvRemove(m, ref)` → drop leaf; emptied tab removed; active falls to the left neighbor, else main.
- `cvCloseTab(m, id)` → refuses main; returns `{ m, refs }` (refs that left).
- `cvMoveTab(m, fromId, toIdx)` → reorder user tabs; main fixed.
- `cvActivate(m, id)`, `cvStep(m, dir)` (clamp, no wrap; dir -1 left/+1 right), `cvSetRatio(m, tabId, path, r)`.
- `cvReconcileTopics(m, live, pending)` → drop `t:` leaves whose name is in neither `live` nor `pending` sets (live = board `section.topic[data-topic]` names; pending = being fetched via `opt.closed`).
- `cvMigrateCterm(list, mkId)` → `{ tabs, cards }`: each valid `{id,num}` (sorted by num) → terminal card record `{id: mkId(), kind:"terminal", data:{tid:id,cwd:""}}` in its own tab. Never mutates/deletes the source.
- `stripOrder(o)` → unified-mode slot list: `[main, ...user tabs, board-home, ...bgal pages, ...globals, ...sys]` from `{ cv, gal, globalCount, sys }` with bgal positions (`-1`, page idx, `n+1+gi`, sys pos).
Tests: new `testdata/gallery-convo.test.cjs` (node:test, `require('../assets/gallery.js')`), added to `gallery_model_test.go` suite list.

## Runtime contract (cards IIFE, L3a/L3b)

- New fragments `cards-convo.js` (zone, persistence, page render, guards, API) and `cards-convo-strip.js` (strip dots, `+` popover, preview, wheel, keyboard),
  inserted in `cardsScriptFiles` before `cards-mount.js`.
- `WsCards.mount(board, o)` option `o.convo = { root: #conv-gal, key: o.key + ".convo", ctermKey: "ws.dashboard.cterm." + cardIdentity }` passed only on live Adapter pages.
  Remount (session swap) reloads conv state for the new identity symmetrically with bgal.
- Unit flag: `u.convo === true` ⇒ docked in conv gallery, `u.pinned === 0`. Helper `docked(u) = u.pinned > 0 || u.convo`. Audit every `.pinned`
  reader in cards*.js / files-dom.js / panelcard.js (≈41 sites) — esp. board weave/settle (must not pull a conv-docked topic back to the flow),
  `unpinCloses` close-on-mount (`cards-mount.js` ~L296-300, `panelcard.js:331`) must NOT close conv-docked cards.
- Legacy `persist()` excludes `c.convo` cards from `cards[]`; conv-docked topics written with `p: 0` (only if at/folded as today).
  `cvPersist()` writes the companion key. Cross-zone move writes destination key first, then source (crash ⇒ duplicate ⇒ load rule "legacy wins").
- First load with no `.convo` key: init `cvEmpty()`, then `cvMigrateCterm(read ctermKey)`; never write/delete `ws.dashboard.cterm.*` or touch the legacy record shape.
- Page 0 guards: main dot not closable/draggable; no drop target over `#convo-shell`; `cvPlace/cvCloseTab` refuse main; toast (i18n) on refused attempt.
- Public API `WsCards.convo`: `active()`, `activate(id)`, `step(dir)`, `focusKind(kind, open)` (activate first conv tab holding a card of kind; if none and open → create card of kind docked in a new conv tab), `tabs()`, `onChange(fn)`, `pages()` (= `#conv-pages`, for boardBoxes), `holds(node)`.
- Strip wheel: `new G.RailWheel()` on `#conv-strip` (passive:false, preventDefault): dir<0 → step left, dir>0 → step right. Keyboard: Arrow Left/Right, Home/End on focused strip dots (roving tabindex); never when target is editable.
- `gateWheelInput` (`cards-gallery-nav.js:92`) gains explicit early return for events whose target is inside `#convo-shell`/`#convo` (defensive; test it).
- `+` popover hosts launcher (generalize `WsGalLaunch.attach` with per-instance ids, no duplicate `#gal-launch-form`; host `pin(c)` docks into new conv tab). Kinds: terminal, explorer(files), web.
- Preview: `WsGalPreview.createController()` instance with new `"below"` placement in `computePosition` (5th arg) for strip dots.

## Dashboard glue (L2/L3b)

- `live` = `!!($("tabbar") || $("conv-strip"))` — new logic in a NEW dashboard fragment if dashboard.js would grow (it is 47.9K; must not grow).
- `setCtab("convo")` → `WsCards.convo.activate("main")`; `"files"|"term"` → `focusKind("explorer"|"terminal", true)`; `ctabDot()` → main dot `.tdot`
  (lit when Page 0 hidden: user tab active or unified `data-tab="board"`); `.csum` slot lives in `#conv-strip`; `sizeFilesSheet` measures `#conv-gal` instead of `#chead`;
  `dcSelectPanelInFrame("files"|"term")` → focusKind; `"convo"` → setTab("convo") + activate("main").
- Live standalone `#files` mount (`dashboard-board-mount.js:109-170`) and terminal `#cterm-panes` (`terminal.js:829-1060`, mounts only with `#ctabs`) retired for live;
  Worktree `#files` untouched.

## Leaves (serial)

1. L1 model (`gallery.js` + `gallery-convo.test.cjs`).
2. L2 shell: template + CSS (new `dashboard-convo-gallery.css`, selector rewrite, unified/compact) + live detection + retire live #tabbar/#chead/#ctabs/#files markup + glue stubs (feature-detect `WsCards.convo`) + unified-mode board dot so board stays reachable + update tests referencing retired ids.
3. L3a runtime: cards-convo.js (zone flag + pinned audit, persistence, cterm migration, page/pane render via parameterized buildGallery, Page 0 guards, API, wheel/keyboard).
4. L3b strip UX: cards-convo-strip.js dots/capsules/close/+ launcher popover/preview below/wheel hint; glue setCtab/ctabDot/dcSelectPanelInFrame/focusKind; retire d-tpanes + live #files JS; i18n.
5. L4 cross-zone drag + reveal + unified strip mirror (board/pages/globals/sys dots; hide bgal `.gal-rail` in unified; placeGallery).
6. L5 tests & visual: vm T0 round-trip suite, Playwright browser coverage (wide >=1600, 1100-1599, narrow <1100, compact, worktree, saved), dark/light captures vs mockup, fixes.
