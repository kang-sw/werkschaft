---
title: Electron 내장 브라우저 카드 깜빡임·캡처·줌·UX 전면 개선 (WebContentsView 스냅샷 프리즈 + Orca 패턴)
related:
  261228-bug-scenery-overlay-pause-and-layer-separation: prerequisite (shared dashboard-shell-bridge popover/data-fpopover occlusion logic)
  261213-chore-wire-pure-node-dashboard-tests-into-verify: related (pure Node dashboard/webcard test harness)
---

# Electron Embedded Browser Card Fidelity, Compositing, Zoom, and UX Overhaul

## Background

Werkschaft's Electron desktop shell hosts external web pages inside embedded \`WebContentsView\` browser cards (\`agents-plugin-tool/desktop/electron/browser-cards.cjs\`, \`agents-plugin-tool/internal/wsdashboard/assets/dashboard-native-browser.js\`, \`agents-plugin-tool/internal/wsdashboard/assets/webcard-native.js\`). Live dogfooding and a Perfetto trace capture (6.4 s trace of an external web page open in an embedded browser card) surfaced severe visual and usability defects:

1. **Black/blank flashing on every hover/popover/modal:** Any floating UI (\`data-lifted\`, \`data-fpopover\`, modals, scrims) hides *all* native \`WebContentsView\` cards regardless of geometric overlap, without placing a frozen snapshot in the slot. Even a 0.49 ms hover blip triggered full \`SetVisible(False) -> EmbedSurface -> SetVisible(True) -> CHECKERBOARD -> 5-tile re-raster\` cycles (5 blackout cycles and 16 checkerboard frames observed in 6.4 s).
2. **Blank card holes in \`Ctrl+Shift+A\` capture:** \`window-camera.cjs\` captures only the dashboard \`webContents\` (\`capturePage()\`) before suppressing child views, omitting every child \`WebContentsView\` so browser cards appear as empty background rectangles in captures and annotation review.
3. **No page zoom & dashboard-zoom collision:** \`browser-cards.cjs\` \`setZoom\` scales placement bounds only; Electron menu accelerators (\`CmdOrCtrl+0/=/-/Shift+=\`) zoom the dashboard shell even when a card has focus, and \`Ctrl+wheel\` is unhandled.
4. **Idle CPU/layout churn:** \`webcard-native.js\` runs an unbounded \`requestAnimationFrame\` loop calling \`getComputedStyle\`/\`getBoundingClientRect\`/\`querySelectorAll\` every frame while any card is live (violating \`ai-docs/manuals/frontend-authoring.md\` scheduling and hidden zero-work invariants).
5. **Aggressive eviction & loss of state:** \`IDLE_TTL = 60s\` (\`browser-cards.cjs\`) ticks even while a card is merely covered by a modal (\`child.visible = false\`), destroying live scroll position, form state, and navigation history after 60 s or LRU eviction (\`MAX_LIVE = 3\`).
6. **Sparse browser chrome & missing error/context/shortcut ergonomics:** The card UI ignores the \`loading\` flag, shows no stop/retry control or load-failure overlay (\`did-fail-load\` silently refreshes), lacks narrow-card toolbar folding, has no custom right-click context menu, and lacks \`Ctrl+L\` / \`Alt+Left\` / \`Alt+Right\` forwarding.

An architectural reference study of open-source Orca ADE (MIT license, same Electron 45 generation; reference-only, no code copied) confirmed that migrating Werkschaft browser cards to \`<webview>\` is a poor fit for our nested \`?frame=1\` scrollable/dockable card layout and zero-preload untrusted security boundary, whereas Orca's own \`WebContentsView\` docked-DevTools pattern (overlap-only hiding + monotonic generation counter + JPEG(85) snapshot freeze) plus Orca's toolbar/zoom/in-memory \`navigationHistory\` restore patterns transfer cleanly onto \`WebContentsView\`.

## Decisions

- **(10078) Single 2-phase ticket covering compositing/capture/zoom and chrome/UX/lifecycle.** Phase 1 fixes the core compositing, capture, zoom, and idle-polling foundations; Phase 2 builds browser chrome, error UX, custom context menu, keyboard shortcuts, and relaxed eviction with in-memory history restore atop Phase 1.
  - *Rejected:* Splitting into two separate tickets (unnecessary coordination overhead for tightly coupled \`browser.v2\` IPC and snapshot-backed context-menu/overlay flows).
- **(10079) Target release \`v0.57.2\`.** Ships on \`develop\` for \`v0.57.2\` because Phase 1 requires Electron desktop shell changes (\`agents-plugin-tool/desktop/electron/\`) outside the \`v0.57.1\` patch cutline.
  - *Rejected:* Cherry-picking into \`v0.57.1\`.
- **(10080) Keep \`WebContentsView\` as the browser-card view primitive; adopt overlap-only hiding + monotonic generation guard + JPEG(85) snapshot freeze.** Preserves nested \`?frame=1\` card scrolling/docking, zero-preload untrusted isolation (\`webviewTag: false\`, \`sandbox: true\`, \`browser-guard.cjs\`), standalone HTTP browser parity, and Electron's supported view API without incurring \`<webview>\` reparenting-destruction or Chromium fullscreen/focus workaround debt.
  - *Rejected:* Migrating browser cards to Electron \`<webview>\`.
- **(10081) Adopt Orca-inspired UX and in-memory history-restore patterns directly into the 2-phase \`v0.57.2\` ticket without a separate UI mockup.** Reuse existing dashboard borderless tonal surface and menu primitives (\`ai-docs/manuals/dashboard-style.md\`) for narrow-card toolbar folding (\`⋯\`), combined Reload/Stop/Retry, Chrome 17-step zoom chip/badge/stepper, in-card load-failure overlay, custom DOM context menu over frozen snapshot, keyboard shortcuts, and RAM-only \`navigationHistory\` restore.
  - *Rejected:* Running a separate \`/lead-mockup\` round before ticketing; stripping Orca UX and history-restore additions from Phase 2.

## Open Decision Queue

Last ID: (10089)

- (10082) [policy] Should \`Ctrl+Shift+A\` window-camera capture composite visible browser-card pixels into the captured PNG (and freeze them cleanly during annotation review)?
  - Context: Today \`window-camera.cjs\` captures only the dashboard \`webContents\`, turning every live browser card into a blank rectangle. Compositing each visible card in main before \`suppressForCamera(true)\` fixes both capture and review-mode blackout without an extra renderer round-trip, which means pixels of external web pages open inside visible browser cards will enter camera captures / agent attachments (just like any other visible dashboard pane).
  - Options:
    - (a) [Recommended] Composite visible browser cards into \`Ctrl+Shift+A\` via main-process bitmap blit before camera suppression (within existing \`CAPTURE_MS = 2500\`, \`MAX_PNG = 64 MiB\`, \`MAX_PIXELS = 32M\` budgets) and keep snapshot freeze active during annotation review.
    - (b) Keep external browser-card pixels out of \`Ctrl+Shift+A\` (render a clean labeled placeholder instead) and restrict this ticket to live popup flicker, zoom, and card UX.

- (10083) [policy] What idle eviction TTL, \`MAX_LIVE\` cap, and page-zoom retention scope should apply?
  - Context: Currently \`IDLE_TTL = 60s\` (and overlay-covered cards wrongly tick the idle timer!), \`MAX_LIVE = 3\` (each live card is a Chromium renderer process), and page zoom is absent. Separating temporary overlay cover from true hidden/idle state prevents modals from killing cards, and Phase 2 adds RAM-only \`navigationHistory\` restore on idle/LRU eviction.
  - Options:
    - (a) [Recommended] Raise \`IDLE_TTL\` to \`15 min\` (stopping idle accrual while covered by an overlay), keep \`MAX_LIVE = 3\` to cap renderer memory, and keep per-card in-memory zoom (isolated via \`setZoomMode('isolated')\`, preserved across idle/LRU restore, cleared on explicit close/\`closeAll\`).
    - (b) Raise \`IDLE_TTL\` to \`15 min\` and \`MAX_LIVE\` to \`5\`, and persist per-origin zoom to desktop config across restarts.
    - (c) Raise \`IDLE_TTL\` to \`10 min\`, keep \`MAX_LIVE = 3\`, and keep per-card in-memory zoom.

- (10084) [policy] How should the card header display loading / site-icon state while preserving partition isolation?
  - Context: Rendering an external favicon URL directly in the dashboard DOM would cause the privileged dashboard renderer to fetch untrusted remote URLs outside \`persist:ws-browser\`.
  - Options:
    - (a) [Recommended] Loading spinner while loading + crisp fallback globe icon when idle (zero dashboard-context remote fetches and zero extra main-process icon proxy surface).
    - (b) Fetch favicons in main through the card's \`persist:ws-browser\` session with strict byte-size and image-type validation, forwarding a \`data:\` URL to the dashboard header alongside the loading spinner.

- (10085) [technical] T0 forward/backward compatibility gate (\`browser.v2\` capability + distinct \`load-failed\` event) over mutating \`browser.v1\` messages directly — \`agents-plugin-tool/desktop/electron/browser-msg.cjs:76-83\` drops the entire message on any unknown op or field, old \`preload.cjs:415-428\` strips extra arguments, and old \`webcard-native.js:239-248,329-334\` treats \`event: 'error'\` as a refusal hold. Gating all new ops/fields behind a \`browser.v2\` preload/policy feature flag and emitting load failures as an additive \`load-failed\` event keeps new-dashboard + old-shell and old-dashboard + new-shell combinations strictly T0 transparent (new ledger row in \`ai-docs/manuals/release-compatibility.md\` at merge).

- (10086) [technical] Overlap-only cover hiding with monotonic generation guard, JPEG(85) snapshot freeze, expanded overlay selector, and event-driven geometry sync (removing permanent idle \`rAF\`) over retaining blanket \`data-lifted\` hides or permanent \`rAF\` — \`FLOATS\` currently omits \`.rpop\`, \`.lmenu\`, \`.bpc-pop\`, \`.xpeek\`, etc., and top-frame \`dashboard-native-browser.js\` has no resize/scroll listeners so the frame \`rAF\` loop was the only mover. Expanding intersection checks across both frame and top-doc overlays, coordinating async hide (\`capturePage().toJPEG(85)\` -> \`<img>\` slot decode -> ack/timeout fallback -> \`setVisible(false)\` guarded by monotonic generation counter so rapid reveal cancels hide), and replacing idle \`rAF\` with \`ResizeObserver\`/scroll/resize/rail-transition/DOM triggers scheduled via \`frontend-authoring.md\` read/write batching satisfies §5 hidden zero-work and eliminates flicker without blank flashes.

- (10087) [technical] Zoom, shortcut, error-overlay, context-menu, and RAM-only \`navigationHistory\` restore safety contract over disk persistence or unguarded restore — adopt Chrome's 17 zoom steps [\`25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500\`]% (\`Math.log(p/100)/Math.log(1.2)\`) with \`setZoomMode('isolated')\`, \`before-input-event\` intercepting \`CmdOrCtrl+0/=/-/Shift+=\` before shell menu accelerators, and \`before-mouse-event\` \`Ctrl/Cmd+wheel\` with 250 ms dedupe against \`zoom-changed\`; add \`Ctrl+L\` (focusing dashboard before main->top->frame relay), \`Alt+Left/Right\`, and keep \`Ctrl+Shift+R\`; priority-order narrow-card toolbar folding into \`⋯\` across both \`.wc-bar\` and \`card.actions\` with hysteresis; show \`load-failed\` overlay for main-frame load failures only (ignoring \`ERR_ABORTED/-3\`, leaving HTTP error pages intact); portal custom DOM context menu (\`role="menu"\` on \`document.body\`) over Phase 1 frozen snapshot without self-retriggering hide/capture loops and validate link actions via \`browser-guard.cjs\`; key RAM-only \`navigationHistory\` snapshots (\`{ entries, index }\` with \`pageState\`) by a stable card key (not ephemeral \`c<seq>\`), cap retained entries/bytes, never write to disk, drop on explicit close/\`closeAll\`, and **re-run \`browser-guard.cjs\` on every restored URL** (because \`navigationHistory.restore\` bypasses \`_open\`'s guard).

- (10088) [announced] Place this work as standalone 2-phase \`feat\` ticket \`261228-feat-electron-browser-card-compositing-zoom-and-ux\` targeting \`v0.57.2\`, declaring \`261228-bug-scenery-overlay-pause-and-layer-separation\` as prerequisite/related (shared shell-bridge popover/occlusion code) and binding manuals \`frontend-authoring.md\`, \`dashboard-style.md\`, \`live-ui-workflow.md\`, \`release-compatibility.md\`, \`performance.md\`, \`testing.md\`, \`shipped-surface-boundary.md\`, and \`desktop-canary.md\`.

- (10089) [policy] After settling \`(10082)\`–\`(10088)\`, should we promote this ticket to \`ready/\` immediately (via local Sage design + completeness review) and hand it off to Home Mac Main's \`v0.57.2\` execution queue?
  - Options:
    - (a) [Recommended] Promote to \`ready/\` immediately after ODQ settlement and hand off to Home Mac Main for \`v0.57.2\` execution.
    - (b) Keep in \`todo/\` backlog for now and promote later on request.

## Constraints

- **Compatibility (T0, pending \`(10085)\`):** Daemon-served dashboard assets and the Electron desktop shell update independently. Any new \`ws:browser\` op or parameter must be gated on a new capability (\`browser.v2\`); older \`browser.v1\` shells must continue receiving strictly valid \`browser.v1\` messages (and fallback behavior). Never overload \`ws:browser-state\` \`event: 'error'\` for page load failures. Record the additive \`browser.v2\` surface in \`ai-docs/manuals/release-compatibility.md\` using the next free sequential ledger row at merge.
- **Security & isolation:** Keep \`WEB_PREFERENCES\` zero-preload, \`sandbox: true\`, \`contextIsolation: true\`, \`nodeIntegration: false\`, \`devTools: false\`, \`webviewTag: false\`, \`partition: 'persist:ws-browser'\`, deny-all permissions/downloads, and \`browser-guard.cjs\` SSRF/loopback/dashboard-port enforcement intact across navigation, context-menu link actions, and history restoration. Never persist \`navigationHistory\` \`pageState\` (which can contain typed form secrets) to disk.
- **Standalone browser parity:** Outside Electron (no native browser bridge), \`webcard.js\` / \`webcard-native.js\` must keep the existing plain-browser fallback (\`js.web.native.plain\` note + open in system browser) and loopback proxy iframe intact with zero console errors.
- **Asset build & i18n:** \`dashboard-native-browser.js\`, \`webcard-native.js\`, \`webcard.js\`, \`dashboard-webcard-native.css\`, and \`dashboard-board-controls.css\` are raw \`go:embed\` assets (not bundled by \`frontend/build.mjs\`), while \`window-camera*.ts\` lives in \`agents-plugin-tool/frontend/src/lib/\` and builds via \`node frontend/build.mjs\` + \`generate-package-assets.py\`. Add/update user-facing dashboard strings across \`agents-plugin-tool/internal/wsi18n/tables/\` (\`js.web.*\`) and desktop strings in \`desktop/electron/i18n-{en,ko}.cjs\`.
- **Sequencing with scenery overlay ticket:** \`261228-bug-scenery-overlay-pause-and-layer-separation\` modifies \`dashboard-shell-bridge.js\` / \`dashboard-shell-host.js\` popover/occlusion flags (\`data-lifted\`, \`data-fpopover\`); implement this ticket atop that landed change and preserve its scenery occlusion guarantees.
- **Performance & testing discipline:** Follow \`ai-docs/manuals/frontend-authoring.md\` (read/write scheduler, §5 hidden zero-work invariant — no standalone idle \`rAF\` or raw capture scroll loops), \`ai-docs/manuals/dashboard-style.md\` (borderless tonal surfaces, existing CSS tokens), \`ai-docs/manuals/testing.md\` (no raw sleeps/fixed deadlines in tests; condition-based waits only), and \`ai-docs/manuals/desktop-canary.md\` (native Electron acceptance).
- **Confidentiality (\`rule.abstract-benchmark-as-legacy-cpp-20261228\`):** Use only synthetic/public test URLs and never reference any proprietary/company URLs or hostnames in code, tests, comments, or commits.

## Prior Art

- \`agents-plugin-tool/desktop/electron/browser-cards.cjs\`, \`browser-batch.cjs\`, \`browser-msg.cjs\`, \`browser-guard.cjs\`, \`card-reload-shortcut.cjs\`, \`window-camera.cjs\`, \`zoom.cjs\`, \`tray-menu.cjs\`, \`preload.cjs\`, \`main-policy.cjs\`, \`main.cjs\`
- \`agents-plugin-tool/internal/wsdashboard/assets/dashboard-native-browser.js\`, \`webcard-native.js\`, \`webcard.js\`, \`dashboard-webcard-native.css\`, \`dashboard-board-controls.css\`, \`dashboard-shell-bridge.js\`, \`dashboard-shell-host.js\`
- \`agents-plugin-tool/frontend/src/lib/window-camera.ts\`, \`window-camera-overlay.ts\`
- \`agents-plugin-tool/desktop/test/browser-cards.test.cjs\`, \`browser-msg.test.cjs\`, \`window-camera.test.cjs\`, \`acceptance/window-camera.electron.cjs\`
- \`agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs\`
- External architectural reference (no code copied): Orca ADE (\`stablyai/orca\`, MIT, Electron 45) — \`WebContentsView\` docked-DevTools overlap-only JPEG(85) snapshot freeze with monotonic \`boundsGeneration\`, Chrome 17-step page zoom with 250 ms \`Ctrl+wheel\` dedupe, progressive toolbar folding, and RAM-only \`navigationHistory\` restore.

## Phases

### Phase 1: Overlap-Only Compositing, JPEG Snapshot Freeze, Capture Composite, Page Zoom, and Event-Driven Sync

**Goal:** Eliminate popup/modal/capture black flashes and blank holes, deliver isolated per-card page zoom, and remove the continuous idle \`rAF\` loop while preserving T0 compatibility with \`browser.v1\` shells.

**Scope & Contracts (finalized per ODQ \`(10082)\`, \`(10083)\`, \`(10085)\`, \`(10086)\`, \`(10087)\`):**
1. **Capability & protocol (\`browser.v2\`, pending \`(10085)\`):**
   - Advertise \`browser.v2\` in \`main-policy.cjs\` / \`preload.cjs\` alongside \`browser.v1\`.
   - Extend \`browser-msg.cjs\` / \`browser-batch.cjs\` / \`browser-cards.cjs\` strictly for \`browser.v2\` ops (e.g., \`setCover\` / \`freeze\` with monotonic generation ID, \`setPageZoom\` / \`resetPageZoom\`, \`stop\`, plus stable \`cardKey\` on \`open\`) and additive \`ws:browser-state\` fields/events (\`zoomPercent\`, \`snapshot\` data URL + \`gen\`, \`load-failed\`).
   - Keep \`webcard-native.js\` / \`dashboard-native-browser.js\` gating every new op/field behind \`browser.v2\` so \`browser.v1\` shells remain unaffected.
2. **Overlap-only cover hiding + JPEG(85) snapshot freeze (pending \`(10086)\`):**
   - Replace blanket \`data-lifted\` / \`data-fpopover\` / non-overlapping modal hides with true bounding-box intersection checks across both frame overlays and top-document overlays (widening \`FLOATS\` to include \`.rpop\`, \`.lmenu\`, \`.bpc-pop\`, \`.xpeek\`, open dialogs, menus, tooltips, toasts, popovers, drag previews, and scrims covering the slot).
   - Separate temporary \`covered\` state from true \`hidden\` state so covered cards do **not** accrue \`IDLE_TTL\` (pending \`(10083)\`).
   - On cover transition, capture \`child.wc.capturePage()\`, encode via \`toJPEG(85)\`, deliver \`{ id, gen, dataUrl }\` to the card's \`div.wc-native-slot\` \`<img>\` placeholder, and hide the \`WebContentsView\` only if \`gen\` still matches (with a bounded timeout fallback so slow captures never stall UI interaction; rapid reveal cancels pending hide and clears the snapshot immediately on \`setVisible(true)\`).
3. **\`Ctrl+Shift+A\` window-camera integration (pending \`(10082)\`):**
   - Per \`(10082)\` settlement: either composite visible \`WebContentsView\` card captures in main before \`suppressForCamera(true)\` within \`window-camera.cjs\` budgets (\`CAPTURE_MS = 2500\`, \`MAX_PNG = 64 MiB\`, \`MAX_PIXELS = 32M\`) and keep frozen snapshots visible during annotation review, or render an explicit non-blank labeled placeholder.
4. **Isolated per-card page zoom (\`(10083)\`, \`(10087)\`):**
   - Apply \`setZoomMode('isolated')\` on card \`webContents\` so page zoom never couples across cards or with host \`BrowserWindow\` zoom (\`zoom.cjs\`).
   - Implement Chrome's 17-step zoom ladder [\`25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500\`]% (\`Math.log(p/100)/Math.log(1.2)\`).
   - Intercept \`CmdOrCtrl+0/=/-/Shift+=\` in card \`before-input-event\` (preventing dashboard menu accelerators from firing while a card is focused) and \`Ctrl/Cmd+wheel\` in \`before-mouse-event\` with 250 ms dedupe against \`zoom-changed\`.
   - Surface per-card zoom in the UI: clickable non-default zoom chip inside the address bar (click resets to 100%), transient corner zoom feedback badge on change, and inline \`- / % / + / Reset\` stepper in the card overflow menu (Phase 2 wires the full \`⋯\` menu; Phase 1 exposes minimal accessible zoom controls + chip/badge so Phase 1 is independently usable and testable).
5. **Event-driven geometry sync (pending \`(10086)\`):**
   - Retire the permanent idle \`requestAnimationFrame\` loop in \`webcard-native.js\`.
   - Wire explicit geometry triggers on both top frame and \`?frame=1\` session frames (top window resize/scroll, rail open/close and transitions, iframe \`ResizeObserver\`, card/slot \`ResizeObserver\`, container scroll/reflow, overlay \`MutationObserver\`, visibility/pagehide) coalesced through the \`frontend-authoring.md\` read/write scheduler so static or hidden cards perform zero per-frame work (§5 invariant).

**Verification (Phase 1):**
- \`desktop/\`: \`node --test\` covering \`browser-msg.test.cjs\`, \`browser-batch\` / \`browser-cards.test.cjs\` (generation race, cover vs idle TTL separation, JPEG freeze fallback, isolated 17-step zoom, \`Ctrl+wheel\` dedupe, \`browser.v1\` backward compatibility), \`window-camera.test.cjs\`, \`preload.test.cjs\`, and \`acceptance/window-camera.electron.cjs\` (real \`WebContentsView\` composite proof per \`(10082)\`).
- Dashboard / Frontend: \`webcard-native.test.cjs\`, \`frontend/test-node-suites.mjs\`, \`npm run --prefix frontend verify\` (including \`window-camera*.test.ts\`), \`go test -count=1 ./internal/frontendcontract/...\`, targeted \`go test\` on \`internal/wsdashboard\`.
- Native Windows dogfood visual check (\`ai-docs/manuals/desktop-canary.md\`): hover/popover/modal over live card has zero black flash or blank hole; \`Ctrl+Shift+A\` matches \`(10082)\`; per-card zoom isolates from dashboard zoom; idle rAF activity is zero when static.

---

### Phase 2: Card Chrome Ergonomics, Load-Failure Overlay, Context Menu, Shortcuts, and RAM-Only History Restore

**Goal:** Deliver responsive card chrome, clear loading/error UX, custom right-click context menu, clean keyboard shortcut routing, and lossless RAM-only \`navigationHistory\` restore across relaxed idle/LRU evictions.

**Scope & Contracts (finalized per ODQ \`(10083)\`, \`(10084)\`, \`(10087)\`):**
1. **Responsive card chrome & progressive toolbar folding (pending \`(10084)\`, \`(10087)\`):**
   - Combine Reload / Stop (while \`loading === true\`) / Retry (when \`load-failed\`) into a single control, with Hard Reload in the overflow menu (and right-click on Reload).
   - Consume the \`loading\` state in \`webcard-native.js\` to display a subtle loading indicator + icon per \`(10084)\` settlement.
   - Implement priority-ordered progressive folding into a compact \`⋯\` overflow menu across both \`.wc-bar\` and \`card.actions\` (preserving a usable address-bar minimum width with hysteresis so resize never oscillates), housing folded actions, inline zoom stepper (\`- / % / + / Reset\`), Hard Reload, and Open in System Browser.
   - Keep \`dashboard-style.md\` borderless tonal styling, existing CSS tokens, and full \`wsi18n\` (\`js.web.*\`) + desktop \`i18n-{en,ko}.cjs\` coverage.
2. **In-card load-failure overlay (pending \`(10085)\`, \`(10087)\`):**
   - Emit additive \`load-failed\` from \`did-fail-load\` for main-frame failures only (ignoring \`ERR_ABORTED / -3\`), leaving valid HTTP error pages intact.
   - Hide the failed \`WebContentsView\` and render a clear in-card tonal overlay with human-readable error explanation, \`Retry\`, and \`Open Externally\` (without colliding with \`event: 'error'\` refusal holds).
3. **Custom DOM context menu over frozen snapshot (pending \`(10087)\`):**
   - Handle \`context-menu\` on \`child.wc\`, emitting structured metadata (\`linkUrl\`, \`pageUrl\`, \`selectionText\`, \`isEditable\`, \`canGoBack\`, \`canGoForward\`, cursor coordinates converted cleanly across DPI/host zoom) to render a dashboard-origin \`role="menu"\` portaled to \`document.body\` (Back/Forward/Reload, Copy/Cut/Paste with focus handback, Copy Link, Open Link in Card / System Browser validated through \`browser-guard.cjs\`, Copy Page URL).
   - Ensure opening the context menu cleanly freezes the card snapshot (Phase 1) without triggering a hide/re-capture feedback loop, and dismisses cleanly on outside click, \`Escape\`, or guest mouse input.
4. **Keyboard shortcut forwarding (pending \`(10087)\`):**
   - Route \`CmdOrCtrl+L\` from focused card -> main -> top frame -> owning session frame (calling \`dashboard.focus()\` before IPC so focus cleanly leaves the \`WebContentsView\` into \`.wc-url\`), \`Alt+Left\` / \`Alt+Right\` for Back/Forward, and preserve existing \`CmdOrCtrl+R\` (\`card-reload-shortcut.cjs\`), \`CmdOrCtrl+Shift+R\`, and companion shortcuts.
5. **Relaxed idle eviction + RAM-only \`navigationHistory\` restore (pending \`(10083)\`, \`(10087)\`):**
   - Apply the \`(10083)\` \`IDLE_TTL\` and \`MAX_LIVE\` policy (with overlay-covered cards excluded from idle eviction).
   - Introduce a stable card key (decoupled from ephemeral \`c<seq>\` child IDs) and capture \`wc.navigationHistory.getAllEntries()\` + \`index\` (including \`pageState\` for scroll/form state) in a bounded **main-process RAM-only** store before \`idle\` or \`evicted\` retirement.
   - On reopen of the same stable card key, **re-validate every entry URL through \`browser-guard.cjs\`** before calling \`wc.navigationHistory.restore({ entries, index })\` (dropping disallowed entries or falling back safely to guarded \`loadURL\`), and discard the snapshot on explicit user close, \`closeAll\`, or app exit (never written to disk).
   - Update \`ai-docs/manuals/release-compatibility.md\` with the next free sequential T0 compat ledger row for \`browser.v2\`.

**Verification (Phase 2):**
- \`desktop/\`: \`node --test\` covering \`stop\` op, \`load-failed\` event filtering (main-frame vs subframe, \`-3\` ignored), context-menu payload & \`browser-guard\` link validation, shortcut forwarding (\`Ctrl+L\`, \`Alt+Left/Right\`), relaxed \`IDLE_TTL\` (cover non-accrual), and RAM-only \`navigationHistory\` snapshot/restore + guard re-validation + explicit-close cleanup + bounds caps.
- Dashboard / Frontend: \`webcard-native.test.cjs\` (narrow-card folding hysteresis, Reload/Stop/Retry toggle, \`load-failed\` overlay vs \`error\` refusal isolation, context-menu portal without snapshot loop, standalone plain-browser fallback intact), \`frontend/test-node-suites.mjs\`, \`npm run --prefix frontend verify\`, \`go test -count=1 ./internal/frontendcontract/...\`, targeted \`internal/wsdashboard\` tests, \`wsi18n\` parity tests.
- Native Windows dogfood acceptance (\`ai-docs/manuals/desktop-canary.md\`): end-to-end visual and interaction check of narrow-card folding, error overlay, right-click menu, \`Ctrl+L\` focus transfer, and idle/LRU scroll+form+history restore.
