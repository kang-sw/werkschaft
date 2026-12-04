---
title: "대화창 고정 갤러리 스크롤 도입 및 드래그 가능 카드 UI 대시보드 통합"
related:
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: 3-section rail and global panel extensions
  261204-feat-convo-left-edge-subagent-activity-badges: left-edge subagent activity badges on conversation panel
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0143073a79624b6d
sage-review-completeness-reviewed: 0143073a79624b6d
completed: 2026-12-05
---

# Unified Draggable Card Dashboard and Gallery-Scroll Conversation View

## Background

In the current dashboard layout (`dashboard.tmpl`, `dashboard-layout.css`, `dashboard-board-mount.js`), the live session workspace is split into fixed CSS grid regions:
- `#convo` occupies a static grid area (`grid-area: convo`) with `#chead` / `#ctabs` toggling visibility between `#convo`, `#files`, and `#d-tpanes` — offering no drag-and-drop, docking, or split capability.
- `#bcol` (main whiteboard) and `#bgal` (Pinned Gallery) already run on `WsCards` + `WsGallery` (`cards.js`, `cards-unit.js`, `cards-drag.js`, `cards-gallery.js`, `cards-gallery-nav.js`, `cards-mount.js`, `gallery.js`), supporting draggable/splittable cards (`explorer`, `terminal`, `preview`, `web`, `panel`, and whiteboard `section.topic`) with `localStorage` persistence (`ws.dashboard.cards.<cardIdentity>`) and wheel-tension page-flip navigation (`gateWheelInput`, `SNAP = 320`, `LOCK_MS = 420`).

This ticket brings the gallery/card model to the conversation pane and unifies the session dashboard into a two-zone cross-draggable card workspace while keeping **one main conversation card permanently pinned at Page 0**, adopting the owner-approved v2 interactive mockup (`ai-docs/assets/mockups/261204/unified-card-dashboard/index.html`, commit `7bfa6fe7e5` on `impl/develop/mockup-unified-card-dashboard`).

## Decisions

- **(2091) Top horizontal circular-icon conversation strip (`#conv-strip`) replacing/evolving `#ctabs` (confirmed `a` + v2 visual refinement `(2274)=ok`):**
  - Replace/evolve the `#chead` / `#ctabs` bar with a top horizontal navigation strip (`#conv-strip`) that adapts the right-hand Pinned Gallery's circular icon rail language (`.gal-dot` / `.gal-rail` aesthetic) horizontally — compact circular icon dots (`28px`), horizontal multi-pane capsules (`[data-multi="1"]`), dashed `+` launcher dot (`.gal-dot.empty`), subtle hover close badge on user tabs, and floating `.gal-pop` tooltip/preview — instead of wide text-tab pills.
  - Keeping navigation at the top preserves full horizontal reading width for `#convo` and avoids colliding with the left session `#rail` or future left-edge subagent activity badges (`261204-feat-convo-left-edge-subagent-activity-badges`).
  - *Rejected:* Left vertical icon rail beside `#convo` (collides with `#rail` and left-edge badges); user-toggleable rail position preference (unnecessary layout branching); wide text-tab pills (replaced by v2 `.gal-dot` circular-icon aesthetic per owner visual review `(2274)=ok`).
- **(2092) Two-zone wide layout with cross-region drag and docking (confirmed `a`):**
  - Wide screens keep two primary regions — Left: Conversation Gallery (`#convo` + conversation tabs/pages) and Right: Board/Pinned Gallery (`#bcol` + `#bgal`, preserving Band 4 four-column docking when viewport width fits) — with cross-region drag-and-drop, splitting, and docking between both zones via `.dcv-edge`-resizable panes.
  - Main conversation and whiteboard stay visible side-by-side by default.
  - *Rejected:* Collapsing `#convo`, `#bcol`, and `#bgal` into one single gallery on wide screens; arbitrary free-grid layout presets.
- **(2093) Main conversation card permanent Page 0 pin contract (confirmed `a` + owner note):**
  - The main conversation card (`#convo`) is permanently pinned at Page 0 of the Conversation Gallery: non-closable, non-demotable, and rendered outside `.gal-pane` (rejects split/swap drops onto Page 0, matching the approved v2 mockup `7bfa6fe7e5`, `app.js#L699-L705,L990-L994`; splits apply to user tabs only).
  - Visually anchored on the **LEFT** of the system divider in `#conv-strip`, mirroring the Pinned Gallery's system-tab mental model: `[대화 창] | [user tabs...] [ + ]`.
  - `#composer` and `#agisland` (plus `#convo-bottom-btn`, `#convo-steer-all-btn`) stay anchored inside the main conversation card shell so composer submit, `/slash` commands, and agent HUD controls remain intact across tab switches and card drags/splits on other tabs.
  - *Rejected:* Detaching `#composer` outside the main conversation card shell; allowing Page 0 to be closed, unpinned, demoted, or split.
- **(2094) Conversation scroll integrity and horizontal strip wheel navigation (confirmed `a` + owner note):**
  - Disable vertical wheel-tension page-flipping (`gateWheelInput`, `SNAP = 320`, `LOCK_MS = 420`) inside the main conversation scroll container (`#convo`) so scrolling upward through history (including prepend-on-scroll-up) and auto-follow-bottom streaming (`createConvoScroll` in `dashboard-convo-scroll.js`) never misfire a page flip.
  - Support horizontal page stepping via wheel hover over `#conv-strip` (`RailWheel`-style step: `wheel up = left`, `wheel down = right`), direct dot clicks, and keyboard shortcuts.
  - *Rejected:* Idle-pause boundary wheel-tension flipping inside `#convo`; keeping default vertical `WsGallery` wheel tension across conversation pages.
- **(2095) & (2275) Narrow-viewport single-column collapse and in-place `localStorage` migration (confirmed `a`):**
  - On narrow viewports (`< 1100px`), collapse into a single column where Main Conversation is Home/Page 0 and Board + Pinned Gallery pages (plus system pages `workpanel`, `ticketmap`, `git`) join the same top horizontal circular-icon strip (`#conv-strip`) as tabs, matching the approved v2 mockup and retiring the separate narrow `#tabbar` mode-switch friction.
  - Preserve existing `ws.dashboard.cards.<cardIdentity>` records (unversioned outer `{ cards, topics, cw, gallery }` emitted by `cards-unit.js#L258-L269`, whose nested `gallery` carries `v: 1` at `gallery.js#L332-L334`) in-place without losing `#bgal` pages, split trees, ratios, `rev`, `active`, `cards`, `topics`, or `cw` (`convow`).
  - *Rejected:* Retaining separate legacy `#tabbar` mode switcher below `1100px`; resetting existing browser layouts on upgrade.
- **(2274) Approved visual reference (confirmed `ok`):**
  - Interactive v2 mockup approved by owner: `ai-docs/assets/mockups/261204/unified-card-dashboard/index.html` (with `styles.css`, `app.js`, `mock-api.js`, committed at `7bfa6fe7e5` on `impl/develop/mockup-unified-card-dashboard`).
- **(2283) Companion `localStorage` key with isolated `.convo.cards` and live/fetchable topic reconciliation for true T0 compatibility (renumbered from `(2276)`, confirmed, technical):**
  - Persist Conversation Gallery state (`{ v: 2, activeTabId, tabs, cards, rev }`, including split trees for user tabs, pinned Page 0 identity, and full card definitions for cards docked in `#conv-strip`) in a companion per-session `localStorage` key `ws.dashboard.cards.<cardIdentity>.convo`, following the existing companion-key pattern (`o.key + ".state-filter"` at `cards-mount.js#L280`, `ws.dashboard.bgal.w` / `ws.dashboard.bgal.sys` at `cards.js#L75`).
  - Isolate Conversation Gallery card definitions inside `.convo.cards` rather than leaving them in `ws.dashboard.cards.<cardIdentity>` (`cards[]`) with `pinned: 0`. Moving a card between `#bcol`/`#bgal` and `#conv-strip` moves its card record between `ws.dashboard.cards.<cardIdentity>.cards` and `.convo.cards` (never leaving duplicates or `pinned: 0` stubs in legacy `cards[]`).
  - Reconcile `t:<name>` topic leaves in `.convo.tabs` directly against live board `section.topic[data-topic]` elements plus `opt.closed` (`fetchMissing`) rather than legacy `topics[]` (since `cards-unit.js#L260,L279` and `cards-toolbar.js#L672` only persist `topics[]` entries when `r.pinned || r.at || r.folded`).
  - On first load over a legacy browser profile (no `.convo` key yet), initialize `.convo` in-place with Page 0 Main Conversation while leaving `ws.dashboard.cards.<cardIdentity>` (`{ cards, topics, cw, gallery: { v: 1, active, pages, rev } }`) and all existing `#bgal` pages/splits untouched.
  - *Rejected:* Keeping Conversation Gallery cards in legacy `cards[]` with `pinned: 0` (breaks T0: old binaries permanently close `unpinCloses: true` `"panel"` cards via `panelcard.js#L331-L333` & `cards-mount.js#L296,L300`, spill `explorer`/`terminal`/`web` cards into `#bcol` via `cards-toolbar.js#L723-L731`, and drop unfolded/unmoved docked topics from `topics[]` via `cards-unit.js#L260,L279`); embedding new fields inside `ws.dashboard.cards.<cardIdentity>` (old `persist()` at `cards-unit.js#L258-L269` reconstructs `{ cards, topics, cw, gallery }` and drops unknown keys).
- **(2284) Retire live-session `#files` and `#d-tpanes` in favor of unified `WsCards` tabs in `#conv-strip` (renumbered from `(2277)`, confirmed `a`, announced consequence of `(2091)=a`, `(2092)=a`, `(2274)=ok` v2 mockup `7bfa6fe7e5`):**
  - Retire live-session standalone `#files` (`dashboard.tmpl#L56`, `dashboard-board-mount.js#L109-L170`) and `#cterm-panes.d-tpanes` (`terminal.js#L829-L1060`) in favor of unified draggable/splittable `WsCards` `"explorer"` and `"terminal"` cards inside `#conv-strip` (matching the approved v2 mockup `7bfa6fe7e5`).
  - On first load over a legacy browser profile, auto-migrate active `ws.dashboard.cterm.<tabIdentity>` terminal sessions non-destructively into `.convo` `"terminal"` tabs while keeping the legacy `ws.dashboard.cterm.*` key untouched for T0 downgrade safety.
  - Map `dcSelectPanelInFrame("files"|"term")` (`dashboard-daemon-bridge.js#L357-L377`), unread indicators (`ctabDot`), and layout/summary hooks (`setCtab`, `.csum`, `.fsum`, `sizeFilesSheet`) to focus/open the matching `WsCards` tab in `#conv-strip`.
  - Retain standalone `#files` only for `data-worktree` pages (`dashboard.tmpl#L53-L54`).
  - *Rejected:* Bridging legacy `#files` and `#d-tpanes` as special non-draggable/non-splittable tabs inside `#conv-strip` alongside `WsCards` `explorer`/`terminal` tabs (creates two inconsistent Files/Terminal tab kinds and diverges from the approved v2 mockup).
- **Compatibility tier: T0 (transparent, client-only):**
  - Changes touch browser dashboard UI/layout assets and client `localStorage` only — no MCP tool/argument, `/mcp` hello, Go daemon HTTP/SSE contract, or daemon shared on-disk store changes.
  - Old binaries read and write only `ws.dashboard.cards.<cardIdentity>` (`cards-unit.js#L258-L282`, `gallery.js#L288-L334`) and `ws.dashboard.cterm.<tabIdentity>` (`terminal.js#L829-L1060`), ignoring `ws.dashboard.cards.<cardIdentity>.convo`. Because Conversation Gallery card definitions live inside `.convo.cards` (no `pinned: 0` spillover into `#bcol` at `cards-toolbar.js#L723-L731`, no `unpinCloses: true` deletion of `"panel"` cards at `panelcard.js#L331-L333` & `cards-mount.js#L296,L300`), `t:<name>` leaves reconcile against live/fetchable board topics, and `ws.dashboard.cards.<cardIdentity>` + `ws.dashboard.cterm.*` remain untouched in their legacy shapes, old binaries operate without error or loss and reopening the new binary restores both `#bgal` and `#conv-strip` layouts cleanly (T0).

## Grounded Codebase Surface

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`: live session `<main id="grid" class="dgrid {{.Mode}}">` markup (`#tabbar`, `#chead`, `#ctabs`, `#convo`, `#convo-bottom-btn`, `#convo-steer-all-btn`, `#agisland`, `#composer`, `#files`, `#bcol`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css`: responsive grid layout rules for `.dgrid.live`, `#chead`, `#ctabs`, `#convo`, `#files`, `.d-tpanes`, `.dcv-edge`, and `@media (min-width: 760px)` / `@media (min-width: 1100px)` split rules.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css`: `.bgal`, `.gal-rail`, `.gal-dot` (`.main`, `.page`, `.empty`, `.sys`), `.gal-viewport`, `.gal-page`, `.gal-split`, `.gal-pane`, `.gal-overlay`, and narrow-mode `:root[data-gal="narrow"]` overlay rules.
- `agents-plugin-tool/internal/wsdashboard/assets/cards.js`, `cards-unit.js`, `cards-drag.js`, `cards-gallery.js`, `cards-gallery-nav.js`, `cards-mount.js`, `gallery.js`, `gal-launch.js`, `gal-rail-preview.js`: `WsCards` + `WsGallery` card registry, `persist()` / `stored()` / `raw()`, drag/drop hit-testing and cross-pane docking, `RailWheel` rail stepping, and `gateWheelInput` bounce-snap wheel tension (`SNAP = 320`, `LOCK_MS = 420`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js`, `dashboard-board-mount.js`, `dashboard-convo-scroll.js`, `dashboard-daemon-bridge.js`, `dashboard-frames.js`, `panelcard.js`, `terminal.js`: `#ctabs` tab state (`setCtab`, `ctabDot`), live detection (`var live = !!$("tabbar")`), `boardBoxes()` / `boardJump` topic reveal seams, `WsCards.mount(...)` host/mode/layout wiring (`galMode`, `placeGallery`), `#convo` `FOLLOW`/`READING`/`JUMPING` scroll controller (`createConvoScroll`), `panelcard.js` (`unpinCloses: true`), and `#cterm-panes.d-tpanes` (`ws.dashboard.cterm.*`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css`, `dashboard-agpanel.css`, `dashboard-compact.css`: direct-child `.dgrid.live > ...` layout selectors and `:root[data-compact="1"]` Brain compact-frame chrome rules.

## Constraints

- **Approved visual reference & verification:** Follow the owner-approved v2 interactive mockup at `ai-docs/assets/mockups/261204/unified-card-dashboard/index.html` (`styles.css`, `app.js`, `mock-api.js`, committed at `7bfa6fe7e5` on `impl/develop/mockup-unified-card-dashboard`; pending merge to `develop`, inspectable in Git via `7bfa6fe7e5:ai-docs/assets/mockups/261204/unified-card-dashboard/` until merged). Verification MUST compare live rendered captures (wide and `< 1100px` narrow modes, dark/light themes) side by side against this approved mockup.
- **Main conversation availability:** The main conversation card (`#convo` + `#composer` + `#agisland` + `#convo-bottom-btn` + `#convo-steer-all-btn`) must remain permanently pinned at Page 0 on the left of the `#conv-strip` divider, never closable or demotable, and never unmounted or stripped of live composer/scroll state when flipping tabs or dragging cards.
- **Conversation scroll integrity:** Vertical wheel-tension page-flipping (`gateWheelInput`, `SNAP = 320`, `LOCK_MS = 420`) must never trigger inside `#convo`; `createConvoScroll` prepend-on-scroll-up anchoring and auto-follow-bottom streaming must remain unaffected.
- **Compatibility & migration (T0):** Pure client-side dashboard change (T0). Existing `ws.dashboard.cards.<cardIdentity>` blobs (`{ cards, topics, cw, gallery: { v: 1, ... } }`, `cards-unit.js#L258-L269`, `gallery.js#L332-L334`) and `ws.dashboard.cterm.<tabIdentity>` keys stay intact for T0 downgrade safety; Conversation Gallery card definitions and layout live in isolated companion key `ws.dashboard.cards.<cardIdentity>.convo` per `(2283)`, with first-load non-destructive migration of active `ws.dashboard.cterm.*` terminals per `(2284)`.
- **11-locale parity:** Any new user-facing labels, tooltips, or aria-labels (e.g., conversation strip wheel hint, add-tab menu items, pinned-invariant feedback) must be localized across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
- **Soft coordination with sibling tickets:**
  - `261204-feat-pinned-gallery-new-panel-and-3-section-rail` (`todo/`): shares `.gal-rail`, `.gal-dot` styling, and `WsGalLaunch` (`gal-launch.js`). Keep `.gal-dot` horizontal overrides scoped under `.conv-strip` so the vertical right-hand `.gal-rail` remains clean for a future 3-section split and launcher extensions.
  - `261204-feat-convo-left-edge-subagent-activity-badges` (`todo/`): plans half-straddling rounded-square badges along `#convo`'s left edge. Keep `#conv-strip` at the top and avoid adding left-edge chrome or clipping traps on the outer `#convo` card shell that would block left-edge overhang.
- **Classic-script asset rule:** Modify existing classic-script `.js` assets in place without gratuitous TypeScript rewrites; author any brand-new independent pure logic module in TypeScript under `agents-plugin-tool/frontend/src/` per `ai-docs/manuals/frontend-typescript.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Decisions

- c29135fd (2026-11-29, commit): "Preserved single-IIFE closure semantics by joining filesScriptFiles and cardsScriptFiles" — bearing: constrains
- 261119-feat-ws-dashboard-paged-docking-gallery (2026-11-19, Decisions): "Anything that reveals or navigates to a topic or card checks first whether the target lives on an inactive docked page" — bearing: constrains
- 261123-feat-ws-dashboard-board-topic-anchor-scroll (2026-11-23, Decisions): "Docked panes retain the gallery's independent scroll and wheel behavior." — bearing: constrains
- 457053a2 (2026-12-03, commit): "gallery/card storage schemas and sidebar two-argument callers stay unchanged." — bearing: constrains
- 4649b153 (2026-11-27, commit): "Implemented single-click title-bar scroll-to-top in cards.js" — bearing: constrains
- acf669e3 (2026-11-24, commit): "Fix pinned-card gallery (#bgal) and narrow-mode Page 0 (#bcol) tension scroll inside iframe.doc-frame panel bodies" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard.tmpl, dashboard-layout.css, cards-unit.js, cards-gallery.js, gallery.js and 11 locale tables under agents-plugin-tool/internal/ |
| scope.surface | cross-module | WsCards and WsGallery integrate conversation, terminal, files and board modules |
| scope.new_public_symbol | no | no new externally published API planned; browser globals WsCards and WsGallery already exist |
| scope.new_type_contract | yes | companion localStorage key ws.dashboard.cards.<cardIdentity>.convo ({ v: 2, activeTabId, tabs, cards, rev }) isolates conversation-gallery cards and layout |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/gallery-state.test.cjs, gallery-tree.test.cjs, gallery-wheel.test.cjs; gallery_browser_test.go |
| complexity.reuse_points | confirmed | read cards-unit.js persist/stored, gallery.js load/reconcile/RailWheel and dashboard-board-mount.js gallery placement |
| complexity.side_effect_risk | high | cross-zone reparenting affects live composer, streaming scroll and persisted split layouts |
| risk.correctness | high | permanent Page 0 and cross-zone splits must preserve live state and old layouts |
| risk.fit | high | two-zone model changes existing gallery ownership, grid placement and navigation |
| risk.test | high | requires browser drag, viewport, theme, streaming and migration coverage beyond model tests |
| risk.security_or_contract | low | T0: legacy ws.dashboard.cards.<cardIdentity> and ws.dashboard.cterm.* stay intact; conversation-gallery cards/layout isolate in companion .convo key matching .state-filter (cards-mount.js#L280), with t:<name> reconciled against live/fetchable board topics |

## Phases

### Phase 1: Unified Two-Zone Card Dashboard & Top Circular-Icon Conversation Gallery

**Goal:** Evolve the left conversation column into a permanently pinned Page 0 Conversation Gallery with the top horizontal circular-icon strip (`#conv-strip`), enable cross-zone card dragging/docking/splitting between the Conversation Gallery and the Board/Pinned Gallery, collapse cleanly into a unified single-column strip on `< 1100px`, and preserve existing `ws.dashboard.cards.<cardIdentity>` (`#bgal` `gallery` `v: 1`) `localStorage` layouts in-place without data loss.

**Scope:**
1. **Main conversation Page 0 shell, `#conv-strip` UI, and retirement of live `#files`/`#d-tpanes` (`(2091)`, `(2093)`, `(2274)`, `(2284)`):**
   - Wrap the live conversation pane as a permanently pinned, non-closable, non-demotable Page 0 container housing `#convo`, `#composer`, `#agisland`, `#convo-bottom-btn`, and `#convo-steer-all-btn`. Update `var live = !!$("tabbar")` (`dashboard.js#L511`), direct-child `.dgrid.live > ...` selectors in `dashboard-layout.css`, `dashboard-composer.css`, and `dashboard-agpanel.css`, and `:root[data-compact="1"]` (`dashboard-compact.css#L61-L77,L109-L119`, hiding `#conv-strip` in the Brain compact frame) while preserving `SavedConversation`'s `#tabbar` (`dashboard.tmpl#L63-L65`).
   - Retire live-session `#chead`, `#ctabs`, standalone `<section id="files" class="fpane">` (`dashboard.tmpl#L56`, `dashboard-board-mount.js#L109-L170`), and `#cterm-panes.d-tpanes` (`terminal.js#L829-L1060`) in favor of `#conv-strip` hosting unified draggable/splittable `WsCards` `"explorer"`, `"terminal"`, and `"web"` cards (retaining standalone `#files` only on `data-worktree` pages at `dashboard.tmpl#L53-L54`). Map `dcSelectPanelInFrame("files"|"term")` (`dashboard-daemon-bridge.js#L357-L377`), unread indicator (`ctabDot`), and layout/summary hooks (`setCtab`, `.csum`, `.fsum`, `sizeFilesSheet`) to focus/open the corresponding `WsCards` tab in `#conv-strip`.
   - Style `#conv-strip` using the horizontal `.gal-dot` circular-icon aesthetic: `[대화 창 (main dot)] | [scrollable user page dots / split capsules] [ + ]`, hover `.gal-pop` tooltip/preview (extending `WsGalPreview` in `gal-rail-preview.js` for multi-host `"below"` placement alongside `"left"`/`"right"`), hover close button on closable user tabs only, and `+` launcher popover/trigger (generalizing `WsGalLaunch` in `gal-launch.js#L69` without duplicate `#gal-launch-form` IDs or `#bgal`-only pinning) for opening existing registered launchable card kinds (`terminal`, `explorer` / files, `web`), leaving the launcher extensible for future panel kinds.
   - Keep `#convo` mounted (never destroyed) on tab switch so scroll position, streaming DOM, and `#composer` draft state survive intact.
2. **Two-zone cross-region drag, dock, split, and topic reveal (`(2092)`):**
   - Extend `WsCards` / `WsGallery` (`cards-drag.js`, `cards-gallery.js`, `cards-unit.js`, `gallery.js`) to manage both the Left Conversation Gallery and Right Board/Pinned Gallery with shared split-tree helpers (`{axis, ratio, a, b}`) and `.dcv-edge` pane resizing.
   - Support dragging any draggable card/topic header or tab dot across zones: onto `#conv-strip` (dock as new tab or reorder), onto an active Conversation Gallery **user-tab** card pane (split left/right/top/bottom or swap), or back to `#bcol` / `#bgal` (`.gal-rail` dots, `+`, or split panes). Enforce that Page 0 Main Conversation renders outside `.gal-pane` and cannot be dragged out, closed, replaced, or split-dropped onto (matching `7bfa6fe7e5`, `app.js#L699-L705,L990-L994`).
   - Update cross-zone reveal seams (`originTopic` in `cards-unit.js#L194-L198`, `boardBoxes()` in `dashboard.js#L319-L322` / `panelcard.js#L22-L30`, `boardJump` in `dashboard-frames.js#L375-L428`, and `activate()` in `cards-gallery.js#L506-L515`) so navigating to a topic or card docked in `#conv-strip` activates its Conversation Gallery tab.
   - Preserve Band 4 (`>= 1600px` when `canFitFourCol` holds) and `1100–1599px` right-pane gallery behavior.
3. **Wheel ergonomics (`(2094)`):**
   - Ensure `gateWheelInput` (`SNAP = 320`, `LOCK_MS = 420`) never activates on wheel events originating inside `#convo` (or its Page 0 conversation shell), preserving `createConvoScroll` `FOLLOW`/`READING`/`JUMPING` behavior and history prepend-on-scroll-up.
   - Bind horizontal `RailWheel`-style wheel stepping on `#conv-strip` (`wheel up = left / previous tab`, `wheel down = right / next tab`), plus dot click and keyboard navigation (arrow keys / shortcuts) that do not hijack `#composer` typing.
4. **Narrow-viewport (`< 1100px`) single-column unification & T0 isolated companion persistence (`(2095)`, `(2275)`, `(2283)`, `(2284)`):**
   - Below `1100px` (and in explicit `"tabs"` layout mode), collapse into a single column where Main Conversation is Home/Page 0 and Board (`#bcol`), Pinned Gallery user pages, and system pages (`workpanel`, `ticketmap`, `git`) appear in `#conv-strip` as circular-icon dots matching the v2 mockup. Hide `#bgal`'s vertical `.gal-rail` in narrow mode and adapt `placeGallery()` (`dashboard-board-mount.js#L186-L197`) so selecting a right-pane page from `#conv-strip` renders cleanly in the single-column viewport without leaving `#bgal` offscreen (`data-away`) or showing duplicate rails.
   - Persist Conversation Gallery state (`{ v: 2, activeTabId, tabs, cards, rev }`) in companion key `ws.dashboard.cards.<cardIdentity>.convo`: move card definitions cleanly between `ws.dashboard.cards.<cardIdentity>.cards` and `.convo.cards` on cross-zone drag (never leaving `pinned: 0` stubs in legacy `cards[]`), reconcile `t:<name>` leaves directly against live `section.topic[data-topic]` + `opt.closed` (`fetchMissing`), and auto-migrate active `ws.dashboard.cterm.<tabIdentity>` terminals into `.convo` `"terminal"` tabs on first load while keeping both `ws.dashboard.cards.<cardIdentity>` (`#bgal` `gallery` `v: 1`) and `ws.dashboard.cterm.*` untouched in their legacy shapes for true T0 safety.
   - Add localized strings for any new strip/launcher labels across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.

**Deferred / Out of Scope:**
- 3-section `.gal-rail` Global Pinned Panels, new panel types (e.g., memo/scratchpad, repo whiteboard), and daemon-backed global panel persistence (`261204-feat-pinned-gallery-new-panel-and-3-section-rail`).
- Half-straddling left-edge subagent spawn/mail activity badges on `#convo` (`261204-feat-convo-left-edge-subagent-activity-badges`).
- Worktree-only (`data-worktree`) and saved-history (`dash.history`) non-live layouts beyond ensuring they do not regress (retaining `#files` on `data-worktree` and `#tabbar` on `SavedConversation`).

**Verification:**
- Unit / `vm` tests (`gallery` / `cards` / layout migration) covering: (a) `.convo.cards` isolation and T0 round-trip safety — legacy `ws.dashboard.cards.<cardIdentity>` (`#bgal` `gallery` `v: 1`) preserved in-place, `"panel"` (`unpinCloses: true`) and other Conversation Gallery cards surviving simulated legacy-binary load/persist with zero deletion or `#bcol` spillover, and unfolded/unmoved `t:<name>` topics surviving reload via live/fetchable board reconciliation, (b) first-load non-destructive migration of `ws.dashboard.cterm.<tabIdentity>` into `.convo` `"terminal"` tabs leaving `ws.dashboard.cterm.*` untouched and routing `dcSelectPanelInFrame("files"|"term")` to `#conv-strip` `WsCards` tabs, (c) Page 0 permanent pin invariant (close/demote/drag-out/split-drop all rejected), (d) cross-zone dock/split/undock and cross-zone topic reveal (`originTopic`/`boardJump`/`activate`), (e) `#convo` exclusion from `gateWheelInput` tension vs `#conv-strip` horizontal wheel stepping (`up = left`, `down = right`), and (f) narrow `< 1100px` unified tab list ordering (Page 0 Convo, user tabs, Board, Pinned pages, system pages) with hidden right `.gal-rail`.
- Browser / Playwright verification covering wide (`>= 1600px`, `1100–1599px`) and narrow (`< 1100px`) viewports plus Brain compact (`data-compact="1"`), `data-worktree` (`#files`), and `SavedConversation` (`#tabbar`) non-regression: `#composer` submit, `/slash` command selection, `#agisland` visibility and interaction after tab switches and cross-zone card moves/splits, and non-regressing `createConvoScroll` streaming/history scroll.
- Side-by-side visual capture comparison of live wide and narrow dashboard renders (dark and light themes) against the approved v2 mockup `ai-docs/assets/mockups/261204/unified-card-dashboard/index.html` (`7bfa6fe7e5`), verifying `.conv-strip` circular `.gal-dot` proportions, `[대화 창] | [user tabs...] [ + ]` divider hierarchy, `.gal-pop` previews, and borderless Material tonal surface compliance (`ai-docs/manuals/dashboard-style.md`).
- Go test suite (`go test ./internal/wsdashboard/... ./internal/wsi18n/...`) confirming embedded assets, template rendering, and 11-locale parity.

### Result (0ffd5826e) - 2026-12-05

- **Implementation:** Delivered the unified two-zone card dashboard across five slices (`L1`–`L5`) and reconciled with `develop` (`7139ab1cd` via merge `88d3d241f`):
  - Pure conversation gallery model (`WsGallery` `cv*` + `stripOrder` in `gallery.js`) backed by 16 node unit tests (`gallery-convo-model.test.cjs`).
  - Permanently pinned Page 0 conversation shell (`#conv-gal`, `#conv-strip`, `#convo-shell`, `#conv-pages`) in `dashboard.tmpl` and `dashboard-convo-gallery.css`, retiring live-session `#chead`, `#ctabs`, standalone `#files`, `#cterm-panes.d-tpanes`, and dead `data-ctab` rules while preserving `data-worktree` `#files`, `SavedConversation` `#tabbar`, and Brain compact (`data-compact="1"`).
  - Conversation gallery runtime (`cards-convo.js`, `cards-convo-strip.js`, `dashboard-convo-glue.js`) with isolated T0 companion storage (`ws.dashboard.cards.<cardIdentity>.convo`), non-destructive first-load `ws.dashboard.cterm.*` migration, Page 0 guard invariants, `#convo` exclusion from `gateWheelInput` tension, `#conv-strip` horizontal wheel/keyboard navigation, generalized `+` launcher popover, and below-strip `WsGalPreview` clamping to the strip's left edge.
  - Cross-zone drag/dock/split/swap between Conversation Gallery and Board/Pinned Gallery, cross-zone topic/card reveal (`originTopic`, `boardBoxes`, `boardJump`, `activate`), `<1100px` / `data-layout="tabs"` unified single-column strip mirror (including Global Pinned Panels and system pages with `#bgal`'s vertical `.gal-rail` hidden), and `.convo` cleanup in `removePersistedSessionCard` for warm-swap Global Pinned Panel promotion.
  - 11-locale i18n parity across all `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
- **Verification:**
  - Node model & preview tests (`gallery-*.test.cjs`, `board-dial-and-preview.test.cjs`): 119/119 PASS.
  - Go unit/vm/T0 tests (`TestCardsConversationRuntime`, `TestCardsConversationCrossZone`, `TestCardsConversationT0RoundTrip` against SHA-256-pinned frozen `testdata/pre_convo/`, `TestConvoGalleryShell`, `TestBoardGallery`, `TestCloseRequest*`, `TestGlobalPanels*`), `go test -count=1 ./internal/wsi18n ./internal/wstestutil`, `GOOS=windows go vet ./...`, and `git diff --check`: ALL PASS (zero added `time.Sleep` in Go tests; non-browser `./internal/wsdashboard -skip Browser` had 0 new failures over baseline).
  - Targeted Chromium suites (`TestUnifiedCardPageZeroBrowser`, `TestConvoCrossZoneBrowser`, `TestGalleryBrowser`, `TestGalleryLaunchBrowser`, `TestGalleryInlinePreviewBrowser`, `TestGalleryGlobalPanelsBrowser` incl. S1–S6 safety scenarios, `TestTerminalChatTabsBrowser`, `TestWorktreePageBrowser`, `TestBoardTopicUnitsBrowser`, `TestBoardRevealBrowser`, `TestBand3BoardWidthDoesNotLeakBrowser`, `TestConvOlderScrollBrowser`): 12/12 PASS (and 6/6 post-review-fix re-run PASS).
  - Visual comparison (`WS_L5_SHOTS` 1600x900 & 900x900, dark & light) verified side-by-side against approved v2 mockup `ai-docs/assets/mockups/261204/unified-card-dashboard/index.html` (`7bfa6fe7e5`) and `ai-docs/manuals/dashboard-style.md`.
- **Independent Review:** `code-review-lite` (`agy.medium`) initially reported 2 Important + 1 Minor findings (`86728608-01-code-review-lite-261204.md`); all 3 were resolved with tests in `0ffd5826e` (unified-mode `data-tab="board"` -> `"convo"` reveal on `cvDock`/`cvFocusKind`, sequential `cvCloseDot` confirms for split tabs with multiple running terminals, and removal of leftover `"data-ctab"` from `dcCollectDataWS`), and re-verification returned **CLEAN** (`1b92dabd-01-code-review-lite-261204-recheck.md`). Unresolved findings: none.


## Resolution (2026-12-05)

Implemented the unified two-zone card dashboard with permanently pinned Page 0 Conversation Gallery (`#conv-strip`), cross-zone drag/dock/split and topic reveal, `<1100px` unified single-column strip mirror, isolated T0 `.convo` persistence with non-destructive `cterm` migration, and 11-locale parity. Reconciled with `develop` (`7139ab1cd`), verified via unit/vm/T0 tests, 12/12 targeted Chromium browser suites, side-by-side dark/light visual mockup comparison, `wsi18n`, `wstestutil`, and `GOOS=windows go vet ./...`, and cleared independent `code-review-lite` (`agy.medium`, CLEAN after `0ffd5826e`).
