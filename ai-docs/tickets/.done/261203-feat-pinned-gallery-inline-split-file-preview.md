---
title: 고정 갤러리 파일 탐색기 인라인 스플릿 미리보기
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f14dbac632bd5d37
sage-review-completeness-reviewed: f14dbac632bd5d37
completed: 2026-12-03
---

# Inline Split File Preview for Pinned Gallery File Explorer

## Background

When a user clicks a file inside an `explorer` card docked in the Pinned/Paged Docking Gallery (`#bgal`), `files-views.js` calls `preview(path, line, keep, explicit)` (`agents-plugin-tool/internal/wsdashboard/assets/files-views.js#L303-L352`). Because `WsCards.register("explorer", ...)` (`files-dom.js#L448-L468`) does not supply a `hooks.preview` override, `preview()` falls back to `window.WsPreview.open(path, o)`:

1. `WsPreview.open` (`preview.js#L598-L636`) creates or reuses a board `preview` card (`cards.open("preview", data)`) and calls `card.show()`.
2. `Card.prototype.show()` (`cards-unit.js#L406-L420`) calls `opt.reveal()` (`dashboard-board-mount.js#L251-L256`) and `activate(el)` (`cards-gallery.js#L506-L515`).
3. In 3-column (`narrow`) mode, `#bcol` (`board.contains(node)`) resolves to Page 0 (`want = -1`), so `activate(el)` flips `#bgal` away from the docked gallery page back to Page 0 Home (`show(-1, 0)`), interrupting file browsing.
4. Even in 4-column (`Band 4`) mode where both `#bgal` and `#bcol` are visible side-by-side, jumping visual focus to a separate `#bcol` card breaks the self-contained docked workspace workflow.

Meanwhile, `WsPreview.createPane` (`preview.js#L518-L583`) already exists for the left sidebar (`#files` tab in `dashboard-board-mount.js#L207`) and reuses all preview renderers (text, source with line jump, markdown, diff, sandboxed HTML/SVG, PDF, image/audio/video zoom, error states). Extending `WsPreview.createPane` and mounting an inline split pane inside `#bgal`-docked `explorer` cards keeps single-click file inspection inside the docked card across both 3-column and 4-column layouts while leaving `#bcol` explorer cards and `#files` sidebar behavior intact.

## Decisions

### Confirmed Policy & Design Choices

- **(64) [policy -> confirmed (a)] Inline split inside the docked `explorer` card rather than sibling docking into `WsGallery` 2D split tree:**
  When a user single-clicks a previewable file (or search hit) inside an `explorer` card docked in `#bgal`, mount the preview inline inside that `explorer` card's `.bc-body` by reusing `WsPreview.createPane`, instead of calling `WsPreview.open` on `#bcol`.
  - *Rejected:* Option B — docking a real `preview` card as a sibling in `WsGallery`'s 2D split tree. It pollutes the persisted `ws.dashboard.cards.*` gallery layout tree, crowds already-split gallery pages (such as `explorer | terminal`) into 3 panes, and fights automatic responsive `row<->col` orientation switching.

- **(65) [policy -> confirmed (a)] Skip `/lead-mockup` and proceed directly to `ready/` ticket:**
  Reuse existing `WsPreview.createPane` markup/styles and `.gal-div` splitter interaction/tokens without introducing new visual design language.
  - *Rejected:* Option B — running an interactive `/lead-mockup` round before ticketing.

- **(73) [technical -> auto-confirmed] Add `pane.destroy()` on `WsPreview.createPane` (plus `zoom` on `pane.close()` result) and call it from explorer wrapper `c.inlinePreview.destroy()`:**
  `WsPreview.createPane` returns `{ open, close, current, destroy }`: `pane.destroy()` runs `pane.close(true)`, removes `pane` from `preview.js`'s module-level `panes` array (`preview.js#L538`), and tears down pane-attached listeners; `pane.close(silent)` captures `view._previewZoom` onto the returned `previous` record (`previous.zoom`) before clearing `view._previewZoom`. The `explorer` card wrapper's `c.inlinePreview.destroy()` disconnects `ResizeObserver`, cancels pending RAF, ends any active divider drag, removes `c.body`/window listeners, and calls `inlinePane.destroy()`.
  - *Rejected:* Wrapper-only `pane.close(true)` without a `pane.destroy()` API extension — `preview.js#L538` registers every opened pane in `panes` and `pane.close()` never removes it, which would retain a closed `explorer` card's DOM and closures until `WsPreview.unmount()`.

- **[compatibility -> T0 transparent] Client-only dashboard asset changes with additive per-card UI state:**
  Strictly **T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`:
  - All production edits live in served browser assets (`agents-plugin-tool/internal/wsdashboard/assets/preview.js`, `files-views.js`, `files-dom.js`, `dashboard-layout.css`) and i18n message tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`).
  - Zero changes to `/mcp` hello, MCP tool names/arguments, HTTP routes (`/s/{id}/fs/*`), Go runtime structs, SQLite/ring formats, or the `ws.dashboard.cards.*` gallery layout schema (`cards-gallery.js`).
  - Per-card explorer persistence already stores an opaque JSON blob at `ws.dashboard.explorer.<rid>.<cardId>` (`files-dom.js#L451-L461`, `hooks.load`/`hooks.save`), reading only specific keys inside `files.js` while preserving unknown keys on save. Any optional UI-only split preference stored alongside that per-card blob (`splitRow` / `splitCol`) or held in card memory is ignored by older binaries, and older blobs missing the fields default cleanly to auto orientation and default split ratios. No T1-T4 compatibility impact.

### Technical Contracts (Literal Sketches)

1. **Scope & Routing Boundary (`files-dom.js`, `files-views.js`):**
   - Inline split activates **only** when the `explorer` card is docked in `#bgal` (`cards.isDocked && cards.isDocked(c.el)` or `!!c.pinned`), covering **both** 3-column (`narrow`) and 4-column (`Band 4`) layouts, as well as when a docked `explorer` card is transiently floated via `.bc-float` (`[data-float]`/`[data-max]` keeps `c.el` inside `.gal-pane`).
   - Undocked `explorer` cards on `#bcol` (`!cards.isDocked(c.el)`) preserve existing routing: single-click opens a `#bcol` slot preview card and double-click/Enter opens a durable (`keep: true`) `#bcol` preview card via `WsPreview.open`.
   - Left sidebar `#files` tab (`dashboard-board-mount.js#L202-L212`, `previewLeftFile`) stays unchanged.
   - Dock/undock transitions via `WsCards.register("explorer", { ..., pinned(c) })` (`cards-gallery.js#L468` invokes `c.k.pinned(c)` whenever `!!c.pinned` changes):
     - Undocking (`#bgal -> #bcol`): immediately call `c.explorer.cancelPreview()` and close any open inline preview (`closeInline(true)`), restore full `.fpane`, clear inline file-state marks, and tear down any split-drag/preview state so an in-flight `fsGet("preview", ...)` preflight cannot reopen a preview after undock and subsequent `#bcol` clicks use standalone `WsPreview.open`.
     - Docking (`#bcol -> #bgal`): no explorer teardown/recreation (`c.explorer` keeps tabs/dir/selection); the dynamic dock check routes subsequent file clicks into inline split preview.

2. **Extending `WsPreview.createPane` (`preview.js`) without Breaking Existing Callers:**
   Existing 2-argument callers (`dashboard-board-mount.js#L207`) must keep working unchanged. Add an optional 3rd `opts` argument:
   ```js
   // Existing: WsPreview.createPane(el, closed) -> { open, close, current, destroy }
   // Extended: WsPreview.createPane(el, closed, opts) -> { open, close, current, destroy }
   // opts?: {
   //   renderActions?: boolean,        // wire view.actions(...) using existing actions(card) (openExternal, openWeb, reload)
   //   leadingControls?: HTMLElement[], // inserted into .file-preview-head right after .file-preview-path, before .d-exp-acts / Keep / Close
   //   onOpen?: function (current) {},  // invoked after load(view) starts for each pane.open(path, o)
   //   onClose?: function (previous, hadFocus, silent) {} // invoked on pane.close(silent)
   // }
   ```
   - Preserve the verbatim `webcard_entry_test.go#L75` contract inside `actions(card)` (`if (window.WsWeb && /^html?$/.test(ext(card.data.path))) a.push({ icon: "globe", title: wsT("js.web.menu.open"), run: openWeb });`) unchanged; reuse `actions(card)` from `createPane` when `opts.renderActions` is truthy to render `.ibtn` buttons inside a `.d-exp-acts` container in `.file-preview-head`.
   - When `pane.close(silent)` runs inside `createPane`: invalidate stale async responses via `view.turn`, capture `view._previewZoom` onto `previous.zoom` (when `> 0`) before clearing `view._previewZoom`, clear frame/body, hide `el`, invoke `closed(hadFocus)` (when `!silent`) and `opts.onClose(previous, hadFocus, silent)` (when provided), so `Keep` and double-click promotion can pass `{ keep: true, zoom }` cleanly into `window.WsPreview.open`.
   - Add `pane.destroy()` on the returned pane object: runs `pane.close(true)`, removes `pane` from `preview.js`'s module-level `panes` array, and removes pane-owned event listeners so closed `explorer` cards do not leak until `WsPreview.unmount()`.

3. **Split DOM Layout, Responsive Orientation (`ResizeObserver`), Manual Toggle, & Draggable Divider:**
   Inside `explorer` `open(c)` (`files-dom.js`), mount the split container inside `c.body` while keeping `<section class="fpane fcard">` intact for explorer CSS/container queries:
   ```html
   <div class="d-exp-split" data-split="off" data-orient="row">
     <section class="fpane fcard">...</section>
     <div class="d-exp-div" role="separator" tabindex="0" hidden
          aria-orientation="vertical" aria-valuemin="15" aria-valuemax="85" aria-valuenow="40"></div>
     <section class="file-preview-pane d-exp-preview" hidden>...</section>
   </div>
   ```
   - **Auto orientation heuristic:** Observe the `.d-exp-split` host with `ResizeObserver` (coalesced via `requestAnimationFrame` on size change; no work when preview is closed or card is not docked, guarded against unmounted/detached `destroyed` state):
     ```js
     // Compute auto orientation from container box (w, h):
     var autoOrient = (h > 0 && (w / h) >= 1.15 && w >= 760) ? "row" : "col";
     ```
     Apply `manualOrient || autoOrient` when inline preview is open (`data-split="open"`, `data-orient="row" | "col"`). Reset `manualOrient = null` when inline preview closes (`×`, `Escape`, `Keep`/dblclick detach, or undock) so the next file opens using live responsive geometry.
   - **Manual toggle button:** Pass an `.ibtn` button via `opts.leadingControls` placed in `.file-preview-head` before `Keep` and `×`. Clicking toggles `"row" <-> "col"` override against the effective orientation (`aria-pressed` or directional tooltip updating between `js.preview.split.col` and `js.preview.split.row`, showing Lucide split/column/row icon via `WsCards.icon(...)`).
   - **Default split ratios & clamping:**
     - Defaults: `row` -> `0.40` (40% explorer / 60% preview); `col` -> `0.42` (42% explorer / 58% preview).
     - Minimum pane sizes: `MIN_ROW_PX = 180` in `row` mode, `MIN_COL_PX = 140` in `col` mode (if total axis extent `size < 2 * minPx`, clamp safely to `[minFraction = 0.2, maxFraction = 0.8]` / `0.5` without `NaN` or negative sizes).
     - Apply ratio on `.d-exp-split` via `--d-exp-ratio` (`flex: 0 0 calc(...)` / clamped `px` basis on `.d-exp-split[data-split="open"] > .fpane`, with `.d-exp-preview { flex: 1 1 0; min-width: 0; min-height: 0; }`) and update separator `aria-orientation` (`"vertical"` for `row`, `"horizontal"` for `col`) + `aria-valuenow`.
   - **Draggable divider (`.d-exp-div`):** Match `.gal-div` UX and borderless Material tonal tokens (`dashboard-gallery.css#L128-L134`): `8px` hit track, `2px` pill `::after` highlighting with `var(--wb-primary)` on `:hover`, `:focus-visible`, and `.drag`:
     - `pointerdown`: primary button only, `setPointerCapture` when supported, disable iframe pointer events (`previewEl.classList.add("dragging")` or CSS `.d-exp-split.d-exp-dragging .d-exp-preview iframe { pointer-events: none; }`) so sandboxed HTML/PDF iframes cannot swallow `pointermove`.
     - `pointermove`: compute clamped fraction from pointer coordinate along the active axis (`clientX` for `row`, `clientY` for `col`), apply without leaking layout reads.
     - `pointerup` / `pointercancel`: end drag cleanly, release capture, persist card-local ratio per active orientation (optional `record.splitRow` / `record.splitCol` in `hooks.save`).
     - `dblclick`: reset active orientation's split ratio back to its default (`0.40` for `row`, `0.42` for `col`).
     - `keydown`: `ArrowLeft`/`ArrowRight` (`row`) or `ArrowUp`/`ArrowDown` (`col`) steps ratio by `0.05` (clamped).

4. **Click, Double-Click, Close (`×` / `Escape`), Detach (`Keep`), & File State Sync:**
   - **Single-click** (`keep === false`) on previewable file row or search hit (`files-views.js#L348`, `files-search.js#L304`) in docked explorer: opens/replaces `.d-exp-preview` in place via `pane.open(path, o)`. Clicking unpreviewable/binary files keeps existing `files-views.js#L338-L346` selection-only behavior without opening an empty inline pane.
   - **Double-click / Enter** (`keep === true`) on previewable file row or search hit in docked explorer: closes any open inline preview silently (carrying `_previewZoom` if closing the same file) and calls `window.WsPreview.open(path, Object.assign({}, o, { keep: true }))` to open/promote a standalone durable card on `#bcol`. (Native `act(path, "open")` on local binary/unpreviewable double-click remains unchanged at `files-views.js#L340-L343`.)
   - **`Keep` button** inside `.file-preview-head`: runs `createPane`'s Keep handler (`pane.close()` + `window.WsPreview.open(..., { keep: true, zoom })`), which closes the inline preview, collapses the splitter, restores full `.fpane`, and detaches into `#bcol`.
   - **Close (`×` button & `Escape`):**
     - `preview.js`'s existing `el.addEventListener("keydown", ...)` closes on `Escape` with `stopPropagation()` when focus is inside `.d-exp-preview`.
     - Add a scoped `keydown` handler on `c.body` (in bubble phase, running before `doc`-level `files-dom.js#L331` `clearSelection()` and `cards-sheet.js#L310` `maximize(null)`): when inline preview is open, `!e.defaultPrevented`, modifier-free `e.key === "Escape"`, `!editable(e.target)`, and explorer has no open `.fmenu` / `.fpop` / active `.fpath` / non-empty `.fq` swallowing Escape (inner menus/popovers/path-input already call `e.stopPropagation()` before bubbling), `e.preventDefault(); e.stopPropagation(); closeInline(false);`.
     - On every inline close (`×`, `Escape`, `Keep`, or undock), invoke `c.explorer.cancelPreview()` (`files-dom.js#L402`, matching `#files` sidebar `dashboard-board-mount.js#L209-L210`) so an in-flight `fsGet("preview", ...)` preflight cannot reopen the inline preview after dismissal.
     - Capture `divHadFocus = div.contains(doc.activeElement)` before hiding `.d-exp-div` on close; when `hadFocus || divHadFocus` (focus was inside `.d-exp-preview` or on the `.d-exp-div` separator), return focus to the active/selected row in `.fpane` if connected, else `.fq` or explorer pane, instead of dropping focus to `document.body`.
   - **File state indicator (`paintFileState` in `files-views.js#L196-L206`):**
     Add an optional `hooks.previewState(path, rootAbs)` check in `paintFileState`:
     `var state = !directoriesOnly && ((window.WsPreview && window.WsPreview.state(path, { root: rootAbs })) || (h.previewState ? h.previewState(path, rootAbs) : ""));`
     Expose `syncStates: paintFileStates` on the explorer API returned by `files-dom.js#L368` and invoke `c.explorer.syncStates()` from `onOpen` / `onClose` so the inline-previewed file row immediately displays the `Preview` badge (`wsT("js.preview.state.preview")`) in its owning docked explorer and clears it on close.

5. **Lifecycle, Warm Session Swap, CSS Collision, & i18n:**
   - **Disposal (`dispose(c)` and `close(c)` in `files-dom.js#L466-L467`):** Invoke the card wrapper's `c.inlinePreview.destroy()` in both `dispose(c)` and `close(c)` — disconnecting `ResizeObserver`, canceling any pending RAF, ending any active divider drag, removing `c.body` / window / pointer listeners (via `AbortController` or tracked cleanup list), and calling `inlinePane.destroy()` (which calls `pane.close(true)` and deregisters from `preview.js`'s `panes` array). Per Prior Decision `6d6a0fc1`, `dispose(c)` preserves persisted explorer state (only `close(c)` calls `c.clearExplorerState()`), while `WsPreview.unmount()` continues to close all active `panes` on warm session swap (`dashboard-board-mount.js`).
   - **CSS module collision rule (`css_collision_test.go`):** Prefix every new CSS class with `d-` (`d-exp-split`, `d-exp-div`, `d-exp-preview`, `d-exp-acts`, `d-exp-dragging`) inside `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css` so `TestCSSClassesDoNotCollideAcrossModules` passes without adding cross-module allowlist exceptions. Style borders/buttons using borderless Material tonal tokens (`var(--wb-line)`, `var(--wb-primary)`, `var(--l2-side)`, `.ibtn`).
   - **i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):** Add translations across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) for the orientation toggle button (`js.preview.split.row`: `"Split side by side"`, `js.preview.split.col`: `"Split top and bottom"`), keeping `TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`, and `TestOtherTablesHoldEveryEnglishKey` green.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

| Source | Constraint applied here |
|---|---|
| `AGENTS.md` Implementation Conventions, `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md` | **T0**: client-only dashboard JS/CSS + UI tooltip i18n keys; zero wire/MCP/store/gallery-tree schema changes; unknown optional keys in per-card explorer `localStorage` ignored cleanly by older builds. |
| `AGENTS.md` Implementation Conventions, `agents-plugin-tool/internal/wsdashboard/assets/` -> `ai-docs/manuals/dashboard-style.md` | Reuse existing borderless Material tonal surface tokens (`--wb-card`, `--wb-line`, `--wb-primary`, `.ibtn`, `.gal-div` styling); no `1px solid` row/button outlines; minimum `180px`/`140px` pane clamps. |
| `AGENTS.md` Implementation Conventions, `agents-plugin-tool/` -> `ai-docs/manuals/performance.md` | Coalesce `ResizeObserver` callbacks through a single `requestAnimationFrame` slot; avoid forced sync layout loops; disconnect observers and listeners on card close/dispose and session swap. |
| `AGENTS.md` Implementation Conventions, `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md` | Shipped dashboard assets and i18n strings remain project-neutral and host-neutral. |
| `AGENTS.md` Implementation Conventions, `agents-plugin-tool/` -> `ai-docs/manuals/testing.md` | Event-driven synchronization in Go/Browser tests (`TestTestwaitRatchet` compliant; no raw `time.Sleep` waits); preserve `TestCSSClassesDoNotCollideAcrossModules` and `webcard_entry_test.go#L75` assertions. |

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L518-L583`: `WsPreview.createPane(el, closed)` memory-only preview host with full renderer reuse (`diff`, `markdown`, `html`/`svg` sandbox, `pdf`, `image`/`audio`/`video`, zoom, source line jump).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css#L125-L134` & `cards-gallery.js`: `.gal-split` / `.gal-div` responsive splitter visuals, pointer drag, `dblclick` reset, and arrow-key stepping.
- `agents-plugin-tool/internal/wsdashboard/assets/files-dom.js#L448-L468`: `WsCards.register("explorer", ...)` card wrapper, per-card persistence (`ws.dashboard.explorer.<rid>.<id>`), and `dispose`/`close` lifecycle.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js#L202-L212`: existing left-sidebar `#files` `WsPreview.createPane` caller.

## Prior Decisions

- 6d6a0fc1 (2026-11-30, commit): "Disposal must preserve the outgoing session's exact saved cards and terminal tabs." — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Updated direct-read Go and Node/Playwright test loaders to read assembled cards.js/files.js via dashboardTestAsset and readAssetSource" — bearing: constrains
- 52cafa05 (2026-11-29, commit): "Cascade audit across all reordered chunks confirmed zero selector-property order regressions: all 1,024 parsed rules are preserved identically" — bearing: constrains
- 261128-feat-ws-dashboard-always-open-gallery-and-ticketmap (2026-11-28, commit): "Kept WsGallery v1 persistence {v, active, pages, rev} unchanged by storing the active system page id under a separate localStorage key" — bearing: constrains
- 0e6d96db (2026-11-27, commit): "Matched postMessage senders against target iframe.contentWindow" — bearing: constrains
- 261123-feat-ws-dashboard-main-panel-snap-deck (2026-11-23, Decisions): "Keep the 2-layer architecture intact" — bearing: constrains
- 6a9226e7 (2026-11-17, commit): "surface transfers copy options without the one-shot answer" — bearing: constrains
- 2c02115f (2026-11-17, commit): "Reuse preview.js load/draw with a card-shaped view rather than register a hidden board card or build duplicate renderers." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/preview.js`, `files-dom.js`, `files-views.js`, `dashboard-layout.css`, `agents-plugin-tool/internal/wsi18n/tables/*.json`, plus Go/Node/Chromium tests |
| scope.surface | cross-module | Client-side dashboard UI + localization strings only; no MCP, backend HTTP route, or store schema change |
| scope.new_public_symbol | no | Backward-compatible optional 3rd parameter on `WsPreview.createPane` and `syncStates` / `hooks.previewState` internal wiring; no new Go/MCP public symbol |
| scope.new_type_contract | yes | Technical Contract 2 extends WsPreview.createPane with an opts callback contract; Contract 4 adds hooks.previewState and syncStates |
| scope.test_surface | existing | `agents-plugin-tool/internal/wsdashboard/files_test.go`, `gallery_browser_test.go`, `css_collision_test.go`, `webcard_entry_test.go`, `testdata/files-explorer.fixture.cjs`, `testdata/gallery.browser.cjs`, `agents-plugin-tool/internal/wsi18n/keys_test.go` |
| complexity.reuse_points | confirmed | Read `WsPreview.createPane` (`preview.js#L518-L583`), `WsCards.register("explorer", ...)` (`files-dom.js#L448-L468`), `paintFileState` (`files-views.js#L196-L206`), `.gal-div` (`dashboard-gallery.css#L125-L134`), `c.k.pinned(c)` (`cards-gallery.js#L468`) |
| complexity.side_effect_risk | moderate | Must preserve `#bcol` explorer card behavior, `#files` sidebar `createPane` caller, `webcard_entry_test.go` substring assertion, `Escape` key precedence, CSS class uniqueness, and warm session-swap cleanup |
| risk.correctness | moderate | Lifecycle across dock/undock (`c.k.pinned`), float (`[data-float]`), zoom transfer on `Keep`/dblclick, and `Escape` layering with popovers/menus |
| risk.fit | moderate | New nested split and Escape handling must coexist with existing gallery and explorer interactions (files-dom.js#L310-L345) |
| risk.test | moderate | Requires both fast Node fixture unit coverage and headless Chromium viewport/drag/resize/Page-0-lock verification |
| risk.security_or_contract | moderate | Sandboxed HTML/SVG/PDF capability minting still goes through `WsPreview` `load(view)` and revalidates on `Keep` surface transfer (`preview.js#L554-L557`) |

## Phases

### Phase 1: Docked Explorer Inline Split Preview, Responsive Splitter, & Verification

**Goal:** Implement inline split file preview inside `#bgal`-docked `explorer` cards with responsive `row<->col` layout, draggable divider, manual orientation toggle, full preview action parity (`openExternal`, `openWeb`, `reload`, `Keep`, `×`, `Escape`), dock/undock lifecycle handling, warm session-swap cleanup, and automated Go/Node/Chromium tests.

**Changes:**
1. **`agents-plugin-tool/internal/wsdashboard/assets/preview.js`:**
   - Extend `WsPreview.createPane(el, closed, opts)` while keeping `WsPreview.createPane(previewPane, closed)` 100% backward-compatible:
     - Support `opts.leadingControls` (inserted cleanly into `.file-preview-head` before `Keep` and `×`).
     - Support `opts.renderActions`: wire `view.actions` to render `.ibtn` buttons inside a `.d-exp-acts` wrapper in `.file-preview-head` using the existing `actions(card)` list (`openExternal`, `openWeb`, `reload`), keeping line `if (window.WsWeb && /^html?$/.test(ext(card.data.path))) a.push({ icon: "globe", title: wsT("js.web.menu.open"), run: openWeb });` verbatim for `webcard_entry_test.go#L75`.
     - Invoke `opts.onOpen(current)` after opening and `opts.onClose(previous, hadFocus, silent)` when closing (capturing `previous.zoom` before clearing `view._previewZoom`).
     - Add `pane.destroy()` to run `pane.close(true)`, remove `pane` from `panes`, and detach pane-owned listeners.
2. **`agents-plugin-tool/internal/wsdashboard/assets/files-views.js` & `files-dom.js`:**
   - In `files-views.js#L196-L206`, extend `paintFileState(row)` so if `WsPreview.state(...)` is empty, it consults `h.previewState ? h.previewState(path, rootAbs) : ""` (allowing docked inline preview to mark the active row with `.fstate[data-state="preview"]`).
   - Expose `syncStates: paintFileStates` on `WsFiles.create(...)`'s returned API (`files-dom.js#L368`).
   - In `WsCards.register("explorer", ...)` (`files-dom.js#L448-L468`):
     - Wrap `<section class="fpane fcard">`, `.d-exp-div`, and `<section class="file-preview-pane d-exp-preview">` inside `.d-exp-split` inside `c.body`.
     - Track `isCardDocked()` via `(cards.isDocked ? cards.isDocked(c.el) : !!c.pinned)` dynamically.
     - Supply `preview` and `previewState` hooks to `create(pane, ...)`:
       - When `!isCardDocked()` or `o.keep`: if inline preview is active on `c`, close it silently (preserving `_previewZoom` only if `Keep`/dblclick promotes that same file path/root) and delegate to `window.WsPreview.open(path, o.keep ? Object.assign({}, o, { keep: true }) : o)` (no Page 0 protection needed because undocked `#bcol` or explicit detach intentionally activates the standalone preview card).
       - When `isCardDocked()` and `!o.keep`: open/update `inlinePane.open(path, o)` without invoking `WsPreview.open` or flipping `#bgal` to Page 0.
     - Build the orientation toggle `.ibtn` (`opts.leadingControls`) and wire `ResizeObserver` on `.d-exp-split` (coalesced with `requestAnimationFrame`), computing `autoOrient = (h > 0 && (w / h) >= 1.15 && w >= 760) ? "row" : "col"`, applying `manualOrient || autoOrient`, clamped ratios (`0.40` / `0.42` defaults, `180px` `row` / `140px` `col` mins), and persisting per-orientation user-dragged ratios optionally in the card's `record` (`splitRow` / `splitCol`).
     - Wire `.d-exp-div` pointer drag (`setPointerCapture`, `.d-exp-dragging` iframe pointer shield, clamp), `dblclick` reset to mode default ratio, and separator keyboard arrows (`ArrowLeft`/`ArrowRight` in `row`, `ArrowUp`/`ArrowDown` in `col`, step `0.05`).
     - Wire scoped `Escape` listener on `c.body` (bubble phase, after `.d-exp-preview` / menus / popovers / `.fpath` / editable inputs, before `doc`-level `clearSelection` and `cards-sheet.js` `maximize(null)`), call `c.explorer.cancelPreview()` on inline close so in-flight preflights cannot reopen the pane, and restore explorer focus when closing while focus is inside `.d-exp-preview` (`hadFocus`) or on `.d-exp-div`.
     - Register `pinned: function (c)` in `"explorer"` kind: when `!isCardDocked()`, call `c.explorer.cancelPreview()` and, if inline preview is open, close inline preview cleanly and collapse split layout.
     - Clean up `ResizeObserver`, pending RAF, active drag state/capture, listeners (`AbortController`/explicit removal), and `inlinePane.destroy()` via `c.inlinePreview.destroy()` in both `dispose(c)` (preserving saved state) and `close(c)` (followed by `c.clearExplorerState()`).
3. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css`:**
   - Add scoped `.d-exp-split`, `.d-exp-div`, `.d-exp-preview`, `.d-exp-acts`, and `.d-exp-dragging` rules using borderless Material tokens (`--wb-line`, `--wb-primary`, `.ibtn`), flex/clamp sizing (`min-width: 0; min-height: 0`), compact `.d-exp-preview` header spacing (`.d-exp-acts` icon buttons aligned cleanly alongside `Keep` and `×`), and `.d-exp-div` `8px` hit target with `2px` `::after` highlight bar matching `.gal-div`. Keep `.fpane.fcard` `container-type: inline-size` intact so `.fworkspace` responds automatically to the resized explorer half (`< 640px` drops `.ftree`, etc.).
4. **`agents-plugin-tool/internal/wsi18n/tables/*.json`:**
   - Add `js.preview.split.row` and `js.preview.split.col` across all 11 locale tables (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`).
5. **Tests & Verification:**
   - **Go unit & contract suites (`go test ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wstestutil/...` from `agents-plugin-tool/`; `TestTestwaitRatchet` is in `internal/wstestutil/testwait_guard_test.go#L86`):**
     - Pass existing `TestCSSClassesDoNotCollideAcrossModules`, `TestWebCardEntryPoints` (`agents-plugin-tool/internal/wsdashboard/webcard_entry_test.go#L15-L80`), `TestFilesTabOnTheSessionPage`, `TestFilesExplorerDblclickOpen`, `TestFilesExplorerInstances`, `TestEveryUsedKeyIsInTheEnglishTable`, `TestEveryEnglishKeyIsUsed`, `TestOtherTablesHoldEveryEnglishKey`, and `TestTestwaitRatchet`.
   - **Node fixture tests (`agents-plugin-tool/internal/wsdashboard/files_test.go` + `testdata/files-explorer.fixture.cjs` or dedicated fixture):**
     - Assert `WsPreview.createPane` 2-arg caller backward compatibility vs 3-arg `renderActions` + `leadingControls` + `onOpen`/`onClose`.
     - Assert single-click on docked explorer routes inline without calling `WsPreview.open`, sets inline `Preview` state badge via `paintFileState`, and double-click / `Keep` calls `WsPreview.open(..., { keep: true })` and closes inline preview.
     - Assert undocked `#bcol` explorer still routes single-click and double-click through `WsPreview.open`.
     - Assert `ResizeObserver` `row<->col` heuristic (`w/h >= 1.15 && w >= 760`), manual toggle override + reset on close, `pinned(c)` undock teardown, and `dispose`/`unmount` observer + listener cleanup.
   - **Browser acceptance tests (`agents-plugin-tool/internal/wsdashboard/gallery_browser_test.go` + `testdata/gallery.browser.cjs`):**
     - **3-column (`narrow`) viewport:** pin `explorer` into `#bgal`, click file -> assert `.d-exp-preview` opens inside the docked explorer card with rendered preview content AND `#bgal` remains on the docked page (no Page 0 Home jump: `data-pos` unchanged, no `#bcol` preview card opened).
     - **4-column (`Band 4`) viewport:** pin `explorer` into `#bgal`, click file -> assert inline split renders inside `#bgal` without creating a `#bcol` preview card.
     - **Responsive orientation, manual toggle, & divider drag:** verify wide docked pane starts in `row`, narrower/taller container flips to `col`, toggle button flips orientation, dragging `.d-exp-div` updates split ratio within clamped minimums, and double-clicking `.d-exp-div` restores default ratio.
     - **Close & detach:** verify `Escape` (from both file row and preview pane) and `×` close `.d-exp-preview` cleanly without collapsing floated/max sheet; verify `Keep` and double-click open a standalone `#bcol` `preview` card and close the inline pane.
     - **Non-regression & session swap:** verify undocked `#bcol` explorer card still opens standalone `preview` card, `#files` sidebar still opens `filePreview` overlay, and switching sessions swaps cleanly with no orphaned observers or inline panes.

### Result (457053a23) - 2026-12-03

Implemented Phase 1 on `impl/track/v0.55.1/trash-zebra-stray`. Docked explorers now render single-click file previews inside their own responsive split, preserving the gallery page. Undocked explorer cards and the Files sidebar retain their existing routes. The inline header reuses preview actions and supports orientation toggle, Keep, Close, and scoped Escape with focus restoration. Divider pointer/keyboard controls clamp pane sizes, reset on double-click, and shield preview iframes during drag.

`WsPreview.createPane` accepts optional controls/actions/callbacks, returns zoom on close, and exposes destroy. Observer, RAF, pointer capture, pending preflights, and listeners retire on close/undock/disposal/session swap; disposal retains saved explorer state. The HTML web-action source assertion remains verbatim. Added both split tooltip keys to all 11 locale tables.

Decisions and adaptations:
- Split ratios remain in live card memory; no gallery/card/explorer storage shape changes. This stays T0 with no wire, HTTP route, manifest, or shared-store changes.
- Dedicated `testdata/gallery-inline-preview.browser.cjs` uses the existing gallery daemon fixture, isolating this contract from unrelated wheel/touch scenarios. The actual Band 4 `data-gal` value is `col`.
- Aligned the existing explorer-card fixture's preview/ResizeObserver siblings and the legacy pane fixture's exact close-result assertion with the additive contract (`20148a066`, `6a1dfff86`). No production guards were added for incomplete test harnesses.

Verification (commands run from `agents-plugin-tool/`):
- `node frontend/build.mjs --install`: PASS, 19 bundles. The unrelated tracked ext-chat generated output was restored after preparation.
- `python3 scripts/generate-package-assets.py`: PASS.
- `go build ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wstestutil/...`: PASS.
- Final focused Go/Node lane: PASS, all 13 named Go tests, including full production explorer and preview fixtures, binary/double-click cases, HTML zoom/Keep, all-locale key/placeholder consistency, and `TestTestwaitRatchet` (2,178 files parsed, 454 legacy exceptions). This corrects the preceding fixture commit's count of 14. Reproduce with:
  ```sh
  go test -count=1 -timeout 2m -v ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wstestutil/... -run '^(TestFilesTabOnTheSessionPage|TestFilesExplorerDblclickOpen|TestFilesExplorerInstances|TestFilesExplorerCards|TestFilesPreviewPane|TestFilesPreviewContentRenderer|TestWideExplorerRouting|TestWebCardEntryPoints|TestHTMLPreviewZoomContracts|TestOtherTablesHoldEveryEnglishKey|TestOtherTablesHoldOnlyEnglishKeysAndNames|TestPlaceholdersMatchEnglish|TestTestwaitRatchet)$'
  ```
- `WS_PLAYWRIGHT_MODULE=/private/tmp/ice-pw/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright go test -count=1 -v ./internal/wsdashboard -run '^TestGalleryInlinePreviewBrowser$'`: PASS at 1400px (narrow) and 2560px (Band 4). Verified non-empty inline content and unchanged gallery position, no standalone card for inline click, actions/reload, responsive/manual orientation, drag/clamps/reset/arrows, Escape/focus/Close while floated, Keep/double-click detach, undock routing, warm A/B/A swaps with observer retirement and exact persisted explorer-state retention, and sidebar overlay rendering.
- `git diff --check`: PASS. No linked approved visual reference; comparison is not applicable.

Independent review: fresh `code-review-lite` delegate returned CLEAN for independently derived `579c52ca5..457053a23`. Complete artifact read: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/38eb62b2-01-findings.md`. Review was static; the read-only delegate could not rerun Node. The two later test-only fixture alignments were verified locally; lite policy permits one review pass.

Unresolved baseline verification findings (outside Phase 1):
- `TestCSSClassesDoNotCollideAcrossModules`: unchanged `.li` collision between dashboard and whiteboard. It was excluded from the broader attempt after the initial failure. No new class exceptions were added.
- `go test -count=1 -timeout 10m ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/wstestutil/... -skip '^TestCSSClassesDoNotCollideAcrossModules$'`: FAILED. Unchanged asset-order expectations (`TestDashboardAssetSourceAssembly`, dashboard JS/CSS), drawer fixtures (`TestDrawersUseFixedMaximum`, `TestDrawerFoldButtons`), and frontend-dump size check (`dashboard-shell-host.js` 43,824 bytes) failed; package execution then timed out while `TestFrontendLoafPhase2Contracts` was running. Its whiteboard/history/board inputs are outside this change. The initially missing explorer-card sibling was fixed and its test now passes.
- The same broad run completed `wsi18n` with existing missing `gear.theme.auto`/`.sub` references in the pre-effects fixture and unused `chip.bulk.ack`, `chip.bulk.policy`, `chip.open` keys. None are introduced by the two new split keys. `wstestutil` passed. No full-suite pass is claimed.

omitted: unrelated baseline repairs; further lite review rounds per allocated one-pass policy; visual comparison because no approved reference is linked.
