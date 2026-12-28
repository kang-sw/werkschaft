---
title: Electron 내장 브라우저 카드 깜빡임·캡처·줌·UX 전면 개선 (WebContentsView 스냅샷 프리즈 + Orca 패턴)
related:
  261228-bug-scenery-overlay-pause-and-layer-separation: prerequisite (shared dashboard-shell-bridge popover/data-fpopover occlusion logic)
  261212-feat-desktop-status-camera: its browser-card capture exclusion is superseded per (10092)
  261213-chore-wire-pure-node-dashboard-tests-into-verify: related (pure Node dashboard/webcard test harness)
blocked-by:
  - 261228-bug-scenery-overlay-pause-and-layer-separation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1c84967703c91e35
sage-review-completeness-reviewed: 1c84967703c91e35
promoted: 2026-12-28
---

# Electron Embedded Browser Card Fidelity, Compositing, Zoom, and UX Overhaul

## Background

Werkschaft's Electron desktop shell hosts external web pages inside embedded `WebContentsView` browser cards (`agents-plugin-tool/desktop/electron/browser-cards.cjs`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-native-browser.js`, `agents-plugin-tool/internal/wsdashboard/assets/webcard-native.js`). Live dogfooding and a Perfetto trace capture (6.4 s trace of an external web page open in an embedded browser card) surfaced severe visual and usability defects:

1. **Black/blank flashing on every hover/popover/modal:** Any popover or modal state (`data-lifted`, `data-fpopover`, `data-fdim`, open rail, modals, scrims) hides *all* native `WebContentsView` cards regardless of geometric overlap, without placing a frozen snapshot in the slot. Only the narrow `FLOATS` list (toasts, menus, listboxes, tooltips, non-modal dialogs) is already checked for overlap. Even a 0.49 ms hover blip triggered full `SetVisible(False) -> EmbedSurface -> SetVisible(True) -> CHECKERBOARD -> 5-tile re-raster` cycles (5 blackout cycles and 16 checkerboard frames observed in 6.4 s).
2. **Blank card holes in `Ctrl+Shift+A` capture:** `window-camera.cjs` captures only the dashboard `webContents` (`capturePage()`) before suppressing child views, omitting every child `WebContentsView` so browser cards appear as empty background rectangles in captures and annotation review.
3. **No page zoom & dashboard-zoom collision:** `browser-cards.cjs` `setZoom` scales placement bounds only; Electron menu accelerators (`CmdOrCtrl+0/=/-/Shift+=`) zoom the dashboard shell even when a card has focus, and `Ctrl+wheel` is unhandled.
4. **Idle CPU/layout churn:** `webcard-native.js` runs an unbounded `requestAnimationFrame` loop calling `getComputedStyle`/`getBoundingClientRect`/`querySelectorAll` every frame while any card is live (violating `ai-docs/manuals/frontend-authoring.md` scheduling and hidden zero-work invariants).
5. **Aggressive eviction & loss of state:** `IDLE_TTL = 60s` (`browser-cards.cjs`) ticks even while a card is merely covered by a modal (`child.visible = false`), destroying live scroll position, form state, and navigation history after 60 s or LRU eviction (`MAX_LIVE = 3`).
6. **Sparse browser chrome & missing error/context/shortcut ergonomics:** The card UI ignores the `loading` flag, shows no stop/retry control or load-failure overlay (`did-fail-load` silently refreshes), lacks narrow-card toolbar folding, has no custom right-click context menu, and lacks `Ctrl+L` / `Alt+Left` / `Alt+Right` forwarding.

An architectural reference study of open-source Orca ADE (MIT license, same Electron 45 generation; reference-only, no code copied) confirmed that migrating Werkschaft browser cards to `<webview>` is a poor fit for our nested `?frame=1` scrollable/dockable card layout and zero-preload untrusted security boundary, whereas Orca's own `WebContentsView` docked-DevTools pattern (overlap-only hiding + monotonic generation counter + JPEG(85) snapshot freeze) plus Orca's toolbar/zoom/in-memory `navigationHistory` restore patterns transfer cleanly onto `WebContentsView`.

## Decisions

- **(10078) Single 2-phase ticket covering compositing/capture/zoom and chrome/UX/lifecycle.** Phase 1 fixes the core compositing, capture, zoom, and idle-polling foundations; Phase 2 builds browser chrome, error UX, custom context menu, keyboard shortcuts, and relaxed eviction with in-memory history restore atop Phase 1.
  - *Rejected:* Splitting into two separate tickets (unnecessary coordination overhead for tightly coupled `browser.v2` IPC and snapshot-backed context-menu/overlay flows).
- **(10079) Target release `v0.57.2`.** Ships on `develop` for `v0.57.2` because Phase 1 requires Electron desktop shell changes (`agents-plugin-tool/desktop/electron/`) outside the `v0.57.1` patch cutline.
  - *Rejected:* Cherry-picking into `v0.57.1`.
- **(10080) Keep `WebContentsView` as the browser-card view primitive; adopt overlap-only hiding + monotonic generation guard + JPEG(85) snapshot freeze.** Preserves nested `?frame=1` card scrolling/docking, zero-preload untrusted isolation (`webviewTag: false`, `sandbox: true`, `browser-guard.cjs`), standalone HTTP browser parity, and Electron's supported view API without incurring `<webview>` reparenting-destruction or Chromium fullscreen/focus workaround debt.
  - *Rejected:* Migrating browser cards to Electron `<webview>`.
- **(10081) Adopt Orca-inspired UX and in-memory history-restore patterns directly into the 2-phase `v0.57.2` ticket without a separate UI mockup.** Reuse existing dashboard borderless tonal surface and menu primitives (`ai-docs/manuals/dashboard-style.md`) for narrow-card toolbar folding (`⋯`), combined Reload/Stop/Retry, Chrome 17-step zoom chip/badge/stepper, in-card load-failure overlay, custom DOM context menu over frozen snapshot, keyboard shortcuts, and RAM-only `navigationHistory` restore.
  - *Rejected:* Running a separate `/lead-mockup` round before ticketing; stripping Orca UX and history-restore additions from Phase 2.
- **(10082) Composite visible browser-card pixels into `Ctrl+Shift+A` window-camera capture in main before suppression, and keep snapshot freeze during annotation review.** Main captures each visible card `WebContentsView` before `suppressForCamera(true)` and blits its bitmap onto the dashboard capture within existing `CAPTURE_MS = 2500`, `MAX_PNG = 64 MiB`, and `MAX_PIXELS = 32M` budgets, eliminating blank card holes in both captures and annotation review (open visible browser cards are treated as user-visible dashboard content).
  - *Rejected:* Excluding external browser-card pixels from `Ctrl+Shift+A` with a labeled placeholder.
- **(10083) Set `IDLE_TTL = 15 min` (excluding temporary overlay cover from idle accrual), keep `MAX_LIVE = 3`, and keep per-card in-memory zoom.** Separates temporary `covered` state from true hidden/idle state so modals never kill cards, bounds Chromium renderer memory at 3 live views while relying on Phase 2 RAM-only `navigationHistory` restore for seamless re-entry, and isolates per-card zoom via `setZoomMode('isolated')` (preserved across idle/LRU restore, cleared on explicit close/`closeAll`).
  - *Rejected:* Raising `MAX_LIVE` to 5 with persistent disk-backed per-origin zoom; setting a shorter `10 min` idle TTL.
- **(10084) Display a loading spinner while loading and a crisp fallback globe icon when idle (no remote favicon fetches).** Preserves strict partition isolation by avoiding any external network fetch from the privileged dashboard context and avoiding a main-process icon proxy surface.
  - *Rejected:* Proxying remote favicons through `persist:ws-browser` in main and forwarding `data:` URLs to the dashboard header.
- **(10085) Gate all new ops/fields behind a `browser.v2` capability and emit load failures as a distinct additive `load-failed` event (strict T0 compatibility).** Because `agents-plugin-tool/desktop/electron/browser-msg.cjs:76-83` drops the entire message on any unknown op or field, old `preload.cjs:415-428` strips extra arguments, and old `webcard-native.js:239-248,329-334` treats `event: 'error'` as a refusal hold, feature-gating new ops/fields behind `browser.v2` and separating `load-failed` keeps both new-dashboard + old-shell and old-dashboard + new-shell combinations T0 transparent.
  - *Rejected:* Mutating `browser.v1` messages unconditionally or overloading `event: 'error'` for page load failures.
- **(10086) Replace blanket `data-lifted`/`data-fpopover` hides and permanent idle `rAF` with expanded bounding-box overlap detection, monotonic generation-guarded JPEG(85) snapshot freeze, and event-driven geometry sync.** Expands overlay intersection checks across frame and top-document overlays (including `.rpop`, `.lmenu`, `.bpc-pop`, `.xpeek`, open dialogs, menus, tooltips, toasts, popovers, drag previews, and covering scrims), coordinates async cover hiding (`capturePage().toJPEG(85)` -> slot `<img>` decode -> ack/bounded timeout fallback -> `setVisible(false)` guarded by monotonic generation counter so rapid reveal cancels hide), and replaces idle `rAF` with explicit resize/scroll/rail-transition/`ResizeObserver`/`MutationObserver` triggers coalesced via `frontend-authoring.md` read/write scheduler to satisfy §5 hidden zero-work.
  - *Rejected:* Retaining blanket `data-lifted` hides or permanent idle `rAF` polling.
- **(10087) Enforce zoom, shortcut, error-overlay, context-menu, and RAM-only `navigationHistory` restore safety contracts.** Use Chrome's 17-step ladder [25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500]% (`Math.log(p/100)/Math.log(1.2)`) with `setZoomMode('isolated')`, `before-input-event` intercepting `CmdOrCtrl+0/=/-/Shift+=` ahead of shell menu accelerators, and `before-mouse-event` `Ctrl/Cmd+wheel` with 250 ms dedupe against `zoom-changed`; add `Ctrl+L` (focusing dashboard before main->top->frame relay) and Back/Forward shortcuts (`Alt+Left/Right` on Windows and Linux, `Cmd+[` and `Cmd+]` on macOS) while preserving `Ctrl+Shift+R`; priority-order narrow-card toolbar folding into `⋯` across both `.wc-bar` and `card.actions` with hysteresis; show `load-failed` overlay for main-frame failures only (ignoring `ERR_ABORTED/-3`, preserving HTTP error pages); portal custom DOM context menu (`role="menu"` on `document.body`) over Phase 1 frozen snapshot without self-retriggering hide/capture loops and validate link actions through `browser-guard.cjs`; key bounded RAM-only `navigationHistory` snapshots (`{ entries, index }` with `pageState`) by a stable opaque view/card key (decoupled from ephemeral `c<seq>` child IDs), never write to disk, drop on explicit close/`closeAll`, and **re-run `browser-guard.cjs` on every restored URL** (because `navigationHistory.restore` bypasses `_open`'s guard).
  - *Rejected:* Persisting `navigationHistory` `pageState` to disk; restoring history URLs without `browser-guard.cjs` re-validation; `Alt+Left/Right` on macOS, where Option+Left/Right moves the caret by word in page text fields.
- **(10088) Standalone 2-phase `feat` ticket `261228-feat-electron-browser-card-compositing-zoom-and-ux` targeting `v0.57.2`, sequenced after `261228-bug-scenery-overlay-pause-and-layer-separation`.** Declares the scenery overlay ticket as prerequisite/related (shared shell-bridge popover/occlusion code) and binds all applicable manuals.
- **(10089) Promote immediately to `ready/` via local Sage review and hand off to Home Mac Main's `v0.57.2` execution queue.**
  - *Rejected:* Parking in `todo/` backlog.
- **(10091)** [announced, auto-confirmed] Declare `261228-bug-scenery-overlay-pause-and-layer-separation` in `blocked-by:`, because (10088) sequences this ticket after it and calls it a prerequisite.
- **(10092)** [announced, auto-confirmed] `supersedes 261212-feat-desktop-status-camera`: its exclusion of native browser cards from the window capture (`(02)`, with blank card areas in the PNG) ends, because (10082) composites visible cards into the capture. Focused-card shortcut forwarding and card suppression during review stay.
- **(10093)** [technical, auto-confirmed] Main turns on page-visible `browser.v2` behavior for a card only when that card's `open` carried `cardKey`, over turning it on for every card in a new shell. This covers snapshot covers, hiding a failed page, and moving focus on `Ctrl+L`. An old dashboard never draws the snapshot, error overlay or menu, so a new shell that hid the view for it would leave a blank card, which (10085) rules out.
- **(10094)** [technical, auto-confirmed] Both phases ship in the same release, so `browser.v2` means the full op set of both phases, over a separate capability per phase. `browser-msg.cjs` drops unknown ops whole, so a released Phase 1 shell that already advertised `browser.v2` would silently drop Phase 2 ops. If a release has to go out between the phases, Phase 2 ops need their own capability. Phase 1 adds the compatibility ledger row and Phase 2 extends it.
- **(10095) Each phase closes on automated tests plus macOS native acceptance.** The native Windows check runs once, on the canary build, covers both phases, and blocks the `v0.57.2` release. The flash is a compositor defect seen on Windows, so macOS acceptance alone does not prove it fixed.
  - *Rejected:* Making the Windows check block closing each phase; treating the Windows check as optional follow-up.
- **(10096)** [technical, auto-confirmed] Restore a retired card's history only when the requested URL is the snapshot's active entry, over always restoring on the same `cardKey`; otherwise load the requested URL and drop the snapshot. A new address typed into an evicted card reaches `open` too, and must not bring back the old page. Closing a card whose view is already retired sends a `browser.v2` `discard` op by `cardKey` that clears its history and zoom, because `close` sends nothing for such a card today. `cardKey` is unique per session frame and web card, and `browser-msg.cjs` validates it like an `id`. The store holds at most 16 cards and drops the least recently used first.
- **(10097)** [technical, auto-confirmed] If native acceptance shows that `before-mouse-event` does not deliver or cannot cancel `Ctrl/Cmd+wheel`, step the 17-step ladder from `zoom-changed` (`in` or `out`) alone, over dropping wheel zoom.
- **(10098)** [technical, auto-confirmed] When a card capture fails and the card has no snapshot, main writes a log line and draws a neutral labeled placeholder in the card's rectangle, over leaving it blank with no signal. This is a failure fallback only; (10082) still composites every card it can capture.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/`)
- **Compatibility (T0, `(10085)`):** Daemon-served dashboard assets and the Electron desktop shell update independently. Any new `ws:browser` op or parameter must be gated on a new capability (`browser.v2`); older `browser.v1` shells must continue receiving strictly valid `browser.v1` messages (and fallback behavior). Never overload `ws:browser-state` `event: 'error'` for page load failures. Record the additive `browser.v2` surface in `ai-docs/manuals/release-compatibility.md` using the next free sequential ledger row at merge.
- **Security & isolation:** Keep `WEB_PREFERENCES` zero-preload, `sandbox: true`, `contextIsolation: true`, `nodeIntegration: false`, `devTools: false`, `webviewTag: false`, `partition: 'persist:ws-browser'`, deny-all permissions/downloads, and `browser-guard.cjs` SSRF/loopback/dashboard-port enforcement intact across navigation, context-menu link actions, and history restoration. Never persist `navigationHistory` `pageState` (which can contain typed form secrets) to disk.
- **Standalone browser parity:** Outside Electron (no native browser bridge), `webcard.js` / `webcard-native.js` must keep the existing plain-browser fallback (`js.web.native.plain` note + open in system browser) and loopback proxy iframe intact with zero console errors.
- **Asset build & i18n:** `dashboard-native-browser.js`, `webcard-native.js`, `webcard.js`, `dashboard-webcard-native.css`, and `dashboard-board-controls.css` are raw `go:embed` assets (not bundled by `frontend/build.mjs`), while `window-camera*.ts` lives in `agents-plugin-tool/frontend/src/lib/` and builds via `node frontend/build.mjs` + `generate-package-assets.py`. Add/update user-facing dashboard strings across `agents-plugin-tool/internal/wsi18n/tables/` (`js.web.*`) and desktop strings in `desktop/electron/i18n-{en,ko}.cjs`.
- **Sequencing with scenery overlay ticket:** `261228-bug-scenery-overlay-pause-and-layer-separation` modifies `dashboard-shell-bridge.js` / `dashboard-shell-host.js` popover/occlusion flags (`data-lifted`, `data-fpopover`); implement this ticket atop that landed change and preserve its scenery occlusion guarantees.
- **Performance & testing discipline:** Follow `ai-docs/manuals/frontend-authoring.md` (read/write scheduler, §5 hidden zero-work invariant — no standalone idle `rAF` or raw capture scroll loops), `ai-docs/manuals/dashboard-style.md` (borderless tonal surfaces, existing CSS tokens), `ai-docs/manuals/testing.md` (no raw sleeps/fixed deadlines in tests; condition-based waits only), and `ai-docs/manuals/desktop-canary.md` (native Electron acceptance).
- **Confidentiality (`rule.abstract-benchmark-as-legacy-cpp-20261228`):** Use only synthetic/public test URLs and never reference any proprietary/company URLs or hostnames in code, tests, comments, or commits.
- **Pinned contracts this work changes:** the `raf` and `scroll-listener` debt rows for `webcard-native.js` in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (`#L118`, `#L221`) go away with the idle loop; the exact feature list in `desktop/test/main.test.cjs#L152`; the exact state shapes in `desktop/test/browser-cards.test.cjs#L512` (keep them for cards opened without `cardKey`); the blanket popover and dim hides in `webcard-native.test.cjs#L44` and `#L234` (keep them on the `browser.v1` path). `WsDesktopCaps` treats a feature without a declaration as on only through its `LEGACY` table (`dashboard-desktop-caps.js#L22`), so leave `browser.v2` out of that table.
- **Electron 45.3.2 API facts:** `setZoomMode('isolated')` persists across navigations; `navigationHistory.restore({ entries, index })` returns a promise that rejects when the load fails; `before-mouse-event` lists `mouseWheel` among its types, and `zoom-changed` reports only `in` or `out`. Whether `before-mouse-event` really delivers wheel input to a card is unverified, so confirm it in native acceptance.

## Prior Art

- `agents-plugin-tool/desktop/electron/browser-cards.cjs`, `browser-batch.cjs`, `browser-msg.cjs`, `browser-guard.cjs`, `card-reload-shortcut.cjs`, `window-camera.cjs`, `zoom.cjs`, `tray-menu.cjs`, `preload.cjs`, `main-policy.cjs`, `main.cjs`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-native-browser.js`, `webcard-native.js`, `webcard.js`, `dashboard-webcard-native.css`, `dashboard-board-controls.css`, `dashboard-shell-bridge.js`, `dashboard-shell-host.js`
- `agents-plugin-tool/frontend/src/lib/window-camera.ts`, `window-camera-overlay.ts`
- `agents-plugin-tool/desktop/test/browser-cards.test.cjs`, `browser-msg.test.cjs`, `window-camera.test.cjs`, `acceptance/window-camera.electron.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs`
- External architectural reference (no code copied): Orca ADE (`stablyai/orca`, MIT, Electron 45) — `WebContentsView` docked-DevTools overlap-only JPEG(85) snapshot freeze with monotonic `boundsGeneration`, Chrome 17-step page zoom with 250 ms `Ctrl+wheel` dedupe, progressive toolbar folding, and RAM-only `navigationHistory` restore.

## Prior Decisions

- 261212-feat-desktop-status-camera (2026-12-13, Result): "A card-focused freeze captures only the dashboard `webContents`, so native card areas appear blank in the PNG; no surface fails silently." — bearing: contradiction-candidate
- 7f784fce81 (2026-12-12, commit): "a delayed frame must not move pixel acquisition up to 750 ms past the staged hover" — bearing: constrains
- 12e031e297 (2026-12-15, commit): "Retired manual-only crashed controllers (crashed=true, hold=true, open=false) previously stayed in live with an active ResizeObserver and rAF loop" — bearing: constrains
- 187fa9680c (2026-12-26, commit): "Electron only honors event.preventDefault() called inside the will-prevent-unload handler" — bearing: constrains
- 261224-bug-pinned-scenery-blank-on-nonoverlapping-popover (2026-12-24, Constraints): "Do NOT regress `.ws-companion` or `WebContentsView` occlusion in order to fix `#ws-scenery-portal`." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | desktop/electron browser-cards, browser-msg, browser-batch, preload, main-policy, window-camera; assets webcard-native.js, dashboard-native-browser.js, webcard.js |
| scope.surface | cross-module | Electron main and preload, dashboard top frame and session frame share the ws:browser contract |
| scope.new_public_symbol | yes | browser.v2 capability and new preload bridge methods |
| scope.new_type_contract | yes | new ws:browser ops and ws:browser-state fields and events, per (10085) |
| scope.test_surface | existing | browser-cards.test.cjs, browser-msg.test.cjs, window-camera.test.cjs, preload.test.cjs, webcard-native.test.cjs, acceptance/window-camera.electron.cjs |
| complexity.reuse_points | confirmed | Pool and setSuppressed in desktop/electron, floated and clip in webcard-native.js, wsReadPhase and wsWritePhase |
| complexity.side_effect_risk | high | occlusion, focus, capture and eviction change for every native card |
| risk.correctness | high | async capture races with reveal, navigation, eviction and camera suppression |
| risk.fit | moderate | replaces blanket hides and the idle loop; reverses the 261212 card exclusion per (10082) |
| risk.test | high | compositing, wheel input and focus transfer need real Electron acceptance |
| risk.security_or_contract | high | untrusted page input, guard re-validation on restore, and old and new shell mixes |

## Phases

### Phase 1: Overlap-Only Compositing, JPEG Snapshot Freeze, Capture Composite, Page Zoom, and Event-Driven Sync

**Goal:** Eliminate popup/modal/capture black flashes and blank holes, deliver isolated per-card page zoom, and remove the continuous idle `rAF` loop while preserving T0 compatibility with `browser.v1` shells.

**Scope & Contracts (per `(10082)`, `(10083)`, `(10085)`, `(10086)`, `(10087)`):**
1. **Capability & protocol (`browser.v2`, `(10085)`):**
   - Advertise `browser.v2` in `main-policy.cjs` / `preload.cjs` alongside `browser.v1`.
   - Extend `browser-msg.cjs` / `browser-batch.cjs` / `browser-cards.cjs` strictly for `browser.v2` ops (e.g., `setCover` / `freeze` with monotonic generation ID, `setPageZoom` / `resetPageZoom`, `stop`, plus stable `cardKey` on `open`) and additive `ws:browser-state` fields/events (`zoomPercent`, `snapshot` data URL + `gen`, `shown` + `gen`, `snapshot-cleared`, `load-failed`).
   - Keep `webcard-native.js` / `dashboard-native-browser.js` gating every new op/field behind `browser.v2` so `browser.v1` shells remain unaffected.
   - Add the new bridge methods in `preload.cjs`; its fixed argument lists strip anything else. Gate main-side behavior per card on `cardKey` (`(10093)`).
   - Add the `browser.v2` T0 row to `ai-docs/manuals/release-compatibility.md` at the next free sequential number at merge (`(10094)`).
2. **Overlap-only cover hiding + JPEG(85) snapshot freeze (`(10086)`):**
   - Replace blanket `data-lifted` / `data-fpopover` hides with true bounding-box intersection checks across both frame overlays and top-document overlays (widening `FLOATS` to include `.rpop`, `.lmenu`, `.bpc-pop`, `.xpeek`, non-modal dialogs, menus, tooltips, toasts, popovers, drag previews, and scrims covering the slot).
   - A modal dialog (`showModal()`, `aria-modal="true"`, `alertdialog`) covers the whole viewport, so every card under it gets a snapshot cover. Its `::backdrop` has no element rectangle, so do not test only the dialog panel's rectangle. Rectangle intersection applies to non-modal overlays only.
   - The session frame decides cover for its own dims and sheets: every card under a dim it reports (`dim()` in `dashboard-shell-bridge.js`: the `SH_DIM_OVERLAY_SEL` scrims and the overview) gets a snapshot cover. The exception is a maximized card (`data-max`). It stands above its own `.bc-scrim`, stays live, and is covered only by overlays above the sheet. On the `browser.v2` path the top page does not cover cards from `data-fdim` alone, because that flag cannot tell a maximized card from the cards under its scrim.
   - Separate temporary `covered` state from true `hidden` state so covered cards do **not** accrue `IDLE_TTL` (`(10083)`). The value itself stays `60s` in this phase; Phase 2 raises it to 15 min.
   - On cover transition, capture `child.wc.capturePage()`, encode via `toJPEG(85)`, deliver `{ id, gen, dataUrl }` to the card's `div.wc-native-slot` `<img>` placeholder, and hide the `WebContentsView` only if `gen` still matches (with a bounded timeout fallback so slow captures never stall UI interaction; rapid reveal cancels pending hide).
   - On reveal, keep the snapshot in the slot until main sends the `shown` event for that `gen`, with a bounded fallback that clears it if the event never arrives. Main applies `setVisible(true)` on a later timer turn, so clearing the image earlier would bring the flash back.
   - Main drops a card's stored snapshot when its main frame navigates and when the card closes, so an old page is never shown or composited. If the card is covered at that moment, main also sends `snapshot-cleared`, and the slot shows its plain background until a new snapshot or the live view replaces it.
3. **`Ctrl+Shift+A` window-camera integration (`(10082)`):**
   - When the capture target is the main window, main captures each visible `WebContentsView` card before `suppressForCamera(true)`, clips it to the card's placed rectangle, and composites it onto the dashboard image within the `window-camera.cjs` budgets (`CAPTURE_MS = 2500`, `MAX_PNG = 64 MiB`, `MAX_PIXELS = 32M`). Start the card captures together with the dashboard readback so pixels are not taken later than today. Secondary windows host no cards. The output must still satisfy `validPng` geometry.
   - Keep frozen snapshots visible in the card slots during annotation review. The review layer (`.wcam-layer`) opens with `showModal()` after main has hidden the views, so the slot images come from the card captures already taken for the composite, with no new capture of a hidden view.
   - If one card capture fails or times out, use its last snapshot if there is one, else log it and draw the labeled placeholder (`(10098)`). Never fail the whole capture for it.
4. **Isolated per-card page zoom (`(10083)`, `(10087)`):**
   - Apply `setZoomMode('isolated')` on card `webContents` so page zoom never couples across cards or with host `BrowserWindow` zoom (`zoom.cjs`).
   - Implement Chrome's 17-step zoom ladder [`25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500`]% (`Math.log(p/100)/Math.log(1.2)`).
   - Intercept `CmdOrCtrl+0/=/-/Shift+=` in card `before-input-event` (preventing dashboard menu accelerators from firing while a card is focused) and `Ctrl/Cmd+wheel` in `before-mouse-event` with 250 ms dedupe against `zoom-changed`. If wheel input does not arrive there, use the `(10097)` fallback.
   - Surface per-card zoom in the UI: clickable non-default zoom chip inside the address bar (click resets to 100%), transient corner zoom feedback badge on change, and inline `- / % / + / Reset` stepper in the card overflow menu (Phase 2 wires the full `⋯` menu; Phase 1 exposes minimal accessible zoom controls + chip/badge so Phase 1 is independently usable and testable).
5. **Event-driven geometry sync (`(10086)`):**
   - Retire the permanent idle `requestAnimationFrame` loop in `webcard-native.js`.
   - Wire explicit geometry triggers on both top frame and `?frame=1` session frames (top window resize/scroll, rail open/close and transitions, iframe `ResizeObserver`, card/slot `ResizeObserver`, container scroll/reflow, overlay `MutationObserver`, visibility/pagehide) coalesced through the `frontend-authoring.md` read/write scheduler so static or hidden cards perform zero per-frame work (§5 invariant).
   - The idle loop also catches changes that today's observers miss. The top page's subtree observer watches only `open`, `aria-modal` and `hidden` (`dashboard-native-browser.js#L152-L153`), and `ResizeObserver` does not report position-only moves. So the triggers must also cover overlays inserted into or removed from the DOM, class and style changes that show or hide an overlay, and ancestor transforms and transitions (such as a gallery slide). Per-frame work may run only while such a transition is running, and it goes through the `frontend-authoring.md` scheduler, not a standalone `requestAnimationFrame`, so the `raf` allowlist row can still go away.

**Verification (Phase 1):**
- `desktop/`: `node --test` covering `browser-msg.test.cjs`, `browser-batch` / `browser-cards.test.cjs` (generation race, cover vs idle TTL separation, JPEG freeze fallback, isolated 17-step zoom, `Ctrl+wheel` dedupe, snapshot kept until the card is shown and dropped on navigation, `browser.v1` backward compatibility), `window-camera.test.cjs` (including the failed-card placeholder), `preload.test.cjs`, and `acceptance/window-camera.electron.cjs` (real `WebContentsView` composite proof per `(10082)`).
- Dashboard / Frontend: `webcard-native.test.cjs` (a modal dialog covers every card, including cards outside its panel; a maximized card stays live while another card under its scrim is covered; the snapshot clears on `shown` or on the bounded fallback; one test per geometry trigger: overlay inserted or removed, class or style toggle, ancestor transition), `webcard-native-visibility.test.cjs` (not in the `test-node-suites.mjs` list, so run it with `node --test`), `frontend/test-node-suites.mjs`, `npm run --prefix frontend verify` (including `window-camera*.test.ts`), `go test -count=1 ./internal/frontendcontract/...`, targeted `go test` on `internal/wsdashboard`.
- Native acceptance, on macOS to close this phase and on the Windows canary build before the `v0.57.2` release (`(10095)`, `ai-docs/manuals/desktop-canary.md`): hover/popover/modal over live card has zero black flash or blank hole; `Ctrl+Shift+A` matches `(10082)`; per-card zoom isolates from dashboard zoom; idle rAF activity is zero when static.

---

### Phase 2: Card Chrome Ergonomics, Load-Failure Overlay, Context Menu, Shortcuts, and RAM-Only History Restore

**Goal:** Deliver responsive card chrome, clear loading/error UX, custom right-click context menu, clean keyboard shortcut routing, and lossless RAM-only `navigationHistory` restore across relaxed idle/LRU evictions.

**Scope & Contracts (per `(10083)`, `(10084)`, `(10087)`):**
1. **Responsive card chrome & progressive toolbar folding (`(10084)`, `(10087)`):**
   - Combine Reload / Stop (while `loading === true`) / Retry (when `load-failed`) into a single control, with Hard Reload in the overflow menu (and right-click on Reload).
   - Consume the `loading` state in `webcard-native.js` to display a spinner while loading and the fallback globe icon when idle, with no remote favicon fetch (`(10084)`).
   - Implement priority-ordered progressive folding into a compact `⋯` overflow menu across both `.wc-bar` and `card.actions` (preserving a usable address-bar minimum width with hysteresis so resize never oscillates), housing folded actions, inline zoom stepper (`- / % / + / Reset`), Hard Reload, and Open in System Browser.
   - Keep `dashboard-style.md` borderless tonal styling, existing CSS tokens, and full `wsi18n` (`js.web.*`) + desktop `i18n-{en,ko}.cjs` coverage.
2. **In-card load-failure overlay (`(10085)`, `(10087)`):**
   - Emit additive `load-failed` from `did-fail-load` for main-frame failures only (ignoring `ERR_ABORTED / -3`), leaving valid HTTP error pages intact.
   - For a card opened with `cardKey` (`(10093)`), hide the failed `WebContentsView` and render a clear in-card tonal overlay with human-readable error explanation, `Retry`, and `Open Externally` (without colliding with `event: 'error'` refusal holds).
3. **Custom DOM context menu over frozen snapshot (`(10087)`):**
   - Handle `context-menu` on `child.wc`, emitting structured metadata (`linkUrl`, `pageUrl`, `selectionText`, `isEditable`, `canGoBack`, `canGoForward`, cursor coordinates converted cleanly across DPI/host zoom) to render a dashboard-origin `role="menu"` portaled to `document.body` (Back/Forward/Reload, Copy/Cut/Paste with focus handback, Copy Link, Open Link in Card / System Browser validated through `browser-guard.cjs`, Copy Page URL).
   - Ensure opening the context menu cleanly freezes the card snapshot (Phase 1) without triggering a hide/re-capture feedback loop, and dismisses cleanly on `Escape` or an outside click. The view is hidden while the menu is open, so a click on the frozen card lands on the dashboard page and counts as an outside click. Other visible cards stay live and their clicks never reach the dashboard page, so also dismiss the menu when focus moves into any card (a main-side focus event or the dashboard window's `blur`).
4. **Keyboard shortcut forwarding (`(10087)`):**
   - Route `CmdOrCtrl+L` from focused card -> main -> top frame -> owning session frame (calling `dashboard.focus()` before IPC so focus cleanly leaves the `WebContentsView` into `.wc-url`), `Alt+Left` / `Alt+Right` (Windows and Linux) or `Cmd+[` / `Cmd+]` (macOS) for Back/Forward, and preserve existing `CmdOrCtrl+R` (`card-reload-shortcut.cjs`), `CmdOrCtrl+Shift+R`, and companion shortcuts.
5. **Relaxed idle eviction + RAM-only `navigationHistory` restore (`(10083)`, `(10087)`):**
   - Raise `IDLE_TTL` from `60s` to 15 min and keep `MAX_LIVE = 3` (`(10083)`). Phase 1 already excludes overlay-covered cards from idle accrual.
   - Use the `cardKey` that Phase 1 added to `open` (decoupled from ephemeral `c<seq>` child IDs) as the store key, and capture `wc.navigationHistory.getAllEntries()` + `index` (including `pageState` for scroll/form state) in a bounded **main-process RAM-only** store (16 cards, least recently used dropped first) before `idle` or `evicted` retirement.
   - On reopen of the same stable card key with the snapshot's active URL (`(10096)`; any other URL loads normally and drops the snapshot), **re-validate every entry URL through `browser-guard.cjs`** before calling `wc.navigationHistory.restore({ entries, index })` (dropping disallowed entries or falling back safely to guarded `loadURL`), and discard the snapshot and the card's zoom on explicit user close, `closeAll`, or app exit (never written to disk). For a card whose view is already retired, explicit close sends the `discard` op (`(10096)`).
6. **Compatibility ledger:** extend the `browser.v2` row that Phase 1 added to `ai-docs/manuals/release-compatibility.md` with the Phase 2 ops and events (`(10094)`).

**Verification (Phase 2):**
- `desktop/`: `node --test` covering `stop` op, `load-failed` event filtering (main-frame vs subframe, `-3` ignored), context-menu payload & `browser-guard` link validation, shortcut forwarding (`Ctrl+L`, and Back/Forward per platform, with Option+Left/Right left to the page on macOS), relaxed `IDLE_TTL` (cover non-accrual), and RAM-only `navigationHistory` snapshot/restore + a different requested URL loading that URL + guard re-validation + explicit-close cleanup for live and retired cards + bounds caps.
- Dashboard / Frontend: `webcard-native.test.cjs` (narrow-card folding hysteresis, Reload/Stop/Retry toggle, `load-failed` overlay vs `error` refusal isolation, context-menu portal without snapshot loop, menu dismissed when another live card takes focus, standalone plain-browser fallback intact), `frontend/test-node-suites.mjs`, `npm run --prefix frontend verify`, `go test -count=1 ./internal/frontendcontract/...`, targeted `internal/wsdashboard` tests, `wsi18n` parity tests.
- Native acceptance, on macOS to close this phase and on the Windows canary build before the `v0.57.2` release (`(10095)`, `ai-docs/manuals/desktop-canary.md`): end-to-end visual and interaction check of narrow-card folding, error overlay, right-click menu, `Ctrl+L` focus transfer, and idle/LRU scroll+form+history restore.
