---
title: "셸 소유 갤러리 Scenery 영구 캐시·재사용 및 세션 전환 JSON LoAF 버스트 분할"
related:
  261203-feat-ws-dashboard-loaf-phase3-board-swap-slicing: "prior LoAF Phase 3 work (board swap / history geometry); did not cover Scenery WebGL mount or remaining Response.json.then bursts"
  261123-bug-ws-dashboard-renderer-native-memory-growth: "sibling tracking native renderer growth from opaque-origin srcdoc frame reloads and residual scroll-driven RSS, not an established WebGL cause (ai-docs/tickets/ready/261123-bug-ws-dashboard-renderer-native-memory-growth.md#L148-L162, ai-docs/tickets/ready/261123-bug-ws-dashboard-renderer-native-memory-growth.md#L231-L235)"
  261205-feat-shared-sky-weather-shader-module-and-left-backdrop: "todo sibling that also refactors frontend/src/scenery/ sky initialization and host efficiency; no ordering dependency, but coordinate shared scenery-host.ts edits (whichever lands second rebases its split-init/manager wiring onto the other)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7c460a608f8ff24e
sage-review-completeness-reviewed: 7c460a608f8ff24e
completed: 2026-12-05
---

# Shell-Owned Persistent Gallery Scenery Cache/Reuse and Session-Switch JSON LoAF Burst Slicing

## Background

A macOS `wsdashboard.jank.v1` LoAF trace captured during session switching (2026-12-05, 849 lines) showed:

- **Major stalls (`>=400ms`, 3 frames, 1,345.3 ms combined):**
  - `855.5 ms` (63.6%) came from two `gal-launch.js:9` (`import.then` -> `mod.mount()` at `gal-launch.js:56`) executions (`424.3 ms` + `431.2 ms`, forced layout `0.1 ms`) acquiring WebGL2 and compiling/linking sky and ground shaders (`agents-plugin-tool/frontend/src/scenery/scenery-host.ts:70,109,181`, `sky-gl.ts:12,18,19`).
  - `414.3 ms` (30.8%) came from `companion-vrm-*.mjs` (out of scope for this ticket; separate follow-up if needed).
  - Forced layout across major stalls was only `26.4 ms` (2.0%).
- **Minor LoAFs (`100–399ms`, 5 frames, 1,688.3 ms combined):**
  - 4 frames (`1,477.9 ms`, avg `369.5 ms`, max `391.4 ms`, max dominant-script forced layout `108.4 ms`) fired in `Response.json.then` continuations.

Source investigation established why repeated Scenery mounts happen:
- `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js:4,9,53,56` caches only the JS module promise, not the mounted WebGL2 renderer.
- Toggling Scenery OFF explicitly calls `dispose()` and `loseContext()` (`gal-launch.js:43-49`, `scenery-host.ts:176-177`), forcing a full ~430 ms re-init on ON.
- Non-warm iframe navigation fallbacks (such as `root <-> child` `409 frameKind` fallback or shell swap timeout at `dashboard-session-swap.js:100`, `dashboard-shell-host.js:344,361,378`) create a fresh document where `gal-launch.js:62` starts loading only when the saved Scenery preference is ON; the module continuation then calls mount synchronously without waiting for visibility or destination first paint (agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js#L17-L17, agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js#L53-L62).

On `Response.json.then`, the top synchronous DOM/reconciliation bursts during session switches are:
1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-session-swap.js:123-211` (`applySessionFragment` -> `applySwap`: board/region DOM replacement + synchronous session boot & all boot hooks at `:184-185`).
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js:73-198` (`boardStubInstall` already time-budgets fills and queues a drain; each filled batch still synchronously hydrates and performs full virtual reconciliation via `stubSettle`, with docked frame mounting in `boardStubDocked`; agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L117-L123, agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L159-L205).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js:296-308` (history merge + synchronous Mermaid/math processing).
4. `agents-plugin-tool/internal/wsdashboard/assets/terminal.js:604-624` (synchronous batch open of all missing terminal cards).

## Decisions

1. **Shell-owned persistent Scenery cache and continuous reuse (Owner `(2443)=a`, `(2446)=a`):**
   - Keep a single mounted Scenery WebGL2 renderer/canvas owned by the persistent dashboard shell for the shell's lifetime, cached and continuously reused even when not visible.
   - OFF, gallery-away, session switch, document hidden, and iframe navigation suspend rendering via `setActive(false)` (0 rAF / 0 GPU submissions) while retaining the WebGL2 context, compiled shader programs, and backing store dimensions; do NOT call `dispose()` / `loseContext()` until shell teardown or unrecoverable init failure (still handle genuine `webglcontextlost`/`webglcontextrestored` at `scenery-host.ts:187`).
   - Rejected: disposing on OFF/hide or per-iframe Scenery instances (repeats ~430 ms WebGL2 context/shader compile costs on OFF->ON and iframe navigation fallbacks).
2. **Fixed single-document shell portal for framed sessions with standalone local fallback:**
   - Host the terrace launcher presentation in a fixed shell portal clipped and positioned to the live launcher's viewport (Decision 12) so the canvas remains permanently in the shell document (avoiding Chromium/WKWebView cross-document WebGL canvas adoption and preserving backdrop-filter/glass compositing in one document). Hide the portal immediately on swap start and reveal only after the destination session publishes settled viewport geometry.
   - Standalone/unframed dashboards use the same persistent manager locally; framed sessions feature-detect shell support and fall back to the local manager when absent.
   - Rejected: moving a WebGL canvas across iframe documents (captured `document`/`window`/rAF/observers break across documents) or keeping multiple full session iframes alive (multiplies GPU memory).
3. **Protect first session-switch paint on cold Scenery mount:**
   - Never invoke cold `mount()` synchronously inside fragment application or its promise microtasks. Paint destination shell/launcher content first, then run the one-time cold mount in a later task, splitting sky/ground initialization across tasks so even the initial cold mount avoids a ~430 ms LoAF while displaying a clean static fallback background until ready.
4. **Slice `Response.json.then` synchronous DOM bursts in Phase 2 (Owner `(2446)=a`):**
   - Break up heavy synchronous work in `applySessionFragment` (`dashboard-session-swap.js:123-211`) and `boardStubInstall` (`dashboard-board-stub.js:73-198`)—plus defer non-critical secondary restoration (`terminal.js:604-624`, Mermaid/math in `dashboard-conv-navigation.js:296-308`)—while preserving generation/staleness guards and scroll anchors across yields, and add named jank/LoAF instrumentation (`dashboard-jank.js`) for mount reason, context creation count, and JSON callback durations.
5. **Compatibility tier: `T0` (transparent):**
   - Purely dashboard frontend/shell runtime optimization. No MCP tool, `/mcp` hello, persisted store schema, tracker event, HTTP API contract, or saved Scenery preference key changes (`gal-launch.js` continues reading/writing the existing preference key, and old/new binaries remain fully transparent).
6. **Portal yields to session overlays:**
   - The shell portal sits above the session iframe over the launcher rectangle, and cross-document stacking cannot interleave, so any session popover, menu, dialog, scrim or toast overlapping that rectangle would render under it. While the session bridge reports a dim backdrop or an open popover (the existing `layout.dim` / `layout.popover` signal in `dashboard-shell-bridge.js`, search `function dim()` and `var popover =`), the manager hides the portal, suspends rendering, and the session shows the static fallback background; it restores the portal when the signal clears. That signal does not cover toasts today (it checks `dialog[open]`, a fixed scrim list, and the popover selectors), so Phase 1 adds a visible toast overlapping the launcher rectangle (including the launcher's own `o.toast` failure toast) to the bridge's portal-yield signal.
   - Rejected: per-overlay z-index coordination across documents - stacking contexts cannot interleave across an iframe boundary.
7. **Portal input routing is narrow:**
   - Only the portal's interactive launcher controls (dock, Scenery bar/toggle) take pointer events in the shell; every other point of the portal is `pointer-events: none` so drag-drop onto the session's `.gl-drop` target, gallery-card drags onto the Conversation launcher, and other gestures land in the session document unchanged. Existing browser assertions that the launcher/drop element lives in the session document (`convo-cross-zone.browser.cjs`, search `conv-plus`) are rewritten deliberately for the portal split, not deleted.
   - During a drag the session mirrors its launcher `.drop` / drag state to the manager; the portal then renders the drop hint itself (the session's `.gl-drop` highlight is drawn under the portal and would be invisible) and turns the dock's pointer events off too, so drops anywhere over the launcher rectangle reach the session's `.gl-drop`.
   - Rejected: forwarding all pointer events through the bridge - re-synthesizing drag/drop across documents loses `DataTransfer` and native drag semantics.
8. **Presentation is driven by the manager, not the canvas host's document:**
   - In the shell portal, `scenery-host.ts` visibility and parallax inputs that today resolve against the host document (`.gal-plus` / `#bgal` attributes, the page `IntersectionObserver`, page `pointermove`) are replaced by explicit `setPresentation` (rect, visible, theme) and `setActive` calls from the manager; pointer parallax listens on the portal (and forwarded launcher-rect pointer positions) while keeping Prior Decision 6989cee3c: pointer events never wake rendering.
9. **Genuine WebGL context loss keeps the user's setting:**
   - On `webglcontextlost` the manager suspends, shows the static fallback, and waits for `webglcontextrestored` to re-initialize; it does not route through `onFallback` -> `fail()` / `clear(1)` / dispose, so a GPU reset never flips the saved Scenery preference OFF. Only an unrecoverable (re)initialization failure disposes and falls back.
   - Rejected: today's lost -> OFF path - a transient GPU reset would silently change the user's saved preference.
10. **Cold-mount slicing uses parallel compile and a per-task budget:**
    - Request `KHR_parallel_shader_compile` where available and poll `COMPLETION_STATUS_KHR` across tasks before linking-dependent work; split sky and ground (and per-program compile/link) into separate tasks with a target of no single Scenery init task over `50 ms` on the Chromium test runner, recorded via jank spans. Where the extension is absent, the per-program split still applies and the measured per-task maximum is reported rather than asserted.
    - Rejected: a bare two-way sky/ground split - one long program link in WKWebView can still leave ~200 ms frames.
11. **Phase 2 extends existing swap jank spans:**
    - `dashboard-session-swap.js` already emits `WsJank` spans (`session-swap fetch`, `applySwapContent`, and the `swap` spans for fragment writes, boot session, boot hooks, post-swap). Phase 2 adds sub-spans and the board-stub / conv-navigation / terminal markers under the same `WsJank.begin` / `end` API rather than a second instrumentation set. When boot hooks are spread across yields, `connect()` and hook order are preserved and each continuation re-checks `swapGen` / `live()` before running.

12. **Two launchers share one live surface (Owner `(2448)=a`):**
    - Each session has two Scenery-capable launchers: the board gallery `#bgal .gal-plus` and the Conversation tab `#conv-plus` (`cards-convo-strip.js`, search `cvPlus.id = "conv-plus"`; `gal-launch.js` `attach()` runs `attachSc` for any `.gal-plus` host). Both keep reading the existing `ws.gallery.scenery.v1` preference. The single shell-owned context and portal follow the most recently activated visible launcher; when both are visible, the other launcher displays the static fallback background (glass dock unchanged) until it is activated, at which point the portal hands over without creating a new context.
    - Rejected: one context rendering both launcher rectangles live (about double per-frame GPU work when both are visible, more manager complexity); dropping live Scenery from the Conversation launcher (removes an existing surface); one persistent context per launcher (breaks the single-context goal of `(2443)=a`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Idle GPU discipline:** Suspended Scenery MUST run zero `requestAnimationFrame` callbacks and zero WebGL draw submissions while hidden, OFF, or away from the gallery launch page.
- **No cross-document WebGL adoption:** Keep the Scenery canvas permanently inside its owning document (shell document when framed, local document when standalone).
- **Retire obsolete lifecycle paths:** Remove the old OFF-triggers-`dispose()`/`loseContext()` destruction path in `gal-launch.js` rather than layering a second cache beside it.
- **Verification discipline:** Rebuild TypeScript bundles (`frontend/`) and verify generated assets, Go unit tests, and Chromium browser E2E tests (context count, hidden rAF=0, clipping/glass/input routing, swap generation safety).

## Prior Decisions

- 6989cee3c (2026-12-05, commit): "Use positive yaw/pitch matching camera forward construction, ±3°/±1.8°, k=5 exponential damping and epsilon snap inside existing gated frames; pointer events never wake rendering." — bearing: constrains
- 261204-feat-pinned-gallery-new-page-3d-terrace-window (2026-12-05, commit): "Keep visibility and WebGL ownership in the host so the sky remains independent of ground selection and Phase 2 can mount lazily." — bearing: supports
- 3168fcecf (2026-12-05, commit): "Retain pending normalized weather until a lazy scenery mount is ready; invalidate stale responses on hide/off/dispose rather than allowing old requests to repaint." — bearing: constrains
- 17897d369 (2026-12-05, commit): "instrumented scenery-host's bound rAF directly to prove zero scenery rAF callbacks when OFF." — bearing: constrains
- 0459e7e7a (2026-12-05, commit): "Conversation history remains excluded from boundary wheel paging." — bearing: constrains

- 7fd4c492e (2026-12-04, commit): "Fragment compatibility remains authoritative: frameKind includes IsChild and Hosted." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/scenery/scenery-host.ts plus dashboard shell, bridge, launcher, swap, stub, history, terminal and jank assets under agents-plugin-tool/ |
| scope.surface | cross-module | Phase 1 adds a shell lifecycle manager and framed-session bridge shared with the TypeScript renderer |
| scope.new_public_symbol | yes | Phase 1 introduces shell-accessible ensureMounted and setPresentation manager methods |
| scope.new_type_contract | yes | Phase 1 introduces presentation/activation and shell-to-session manager contracts |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/scenery/scenery-host.test.ts; agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.browser.cjs, board-stub.test.cjs, session-swap.browser.cjs |
| complexity.reuse_points | confirmed | gal-launch.js loadSc/visibility, scenery-host.ts setActive/dispose, dashboard-session-swap.js swapGen, dashboard-board-stub.js slice/drain and dashboard-jank.js stage/begin were read |
| complexity.side_effect_risk | high | Shell-owned GPU lifetime and yielded DOM commits cross session reset and visibility boundaries |
| risk.correctness | high | Preserve generation cancellation, weather isolation, scroll anchors and complete hydration across yields |
| risk.fit | moderate | Fixed portal must preserve glass, clipping and launcher input; existing stub slicing narrows the remaining work |
| risk.test | high | Context reuse, first paint, compositor appearance and LoAF require real browser evidence beyond fixtures |
| risk.security_or_contract | moderate | New shell bridge must keep actions and weather bound to the active session while retaining preference and HTTP contracts |

## Phases

### Phase 1: Shell-Owned Persistent Scenery Cache, Portal Presentation, and Deferred Cold Mount

- Introduce a persistent Scenery lifecycle manager owned by the top-level dashboard shell (`dashboard-shell-host.js` / `dashboard-shell-bridge.js`) with `ensureMounted`, `setPresentation`, `setActive`, `setWeatherState`, `reseed`, and shell-teardown `dispose`, caching both the initialization promise and mounted handle.
- Route framed session `gal-launch.js` controllers through the shell bridge (with feature-detected local persistent manager fallback for standalone unframed dashboards).
- Retire the old OFF/hide `dispose()` + `loseContext()` path in `gal-launch.js:43-49`; suspend via `setActive(false)` instead (`scenery-host.ts:75,156,162`) while preserving WebGL2 context, compiled shader programs, and backing dimensions.
- Keep the terrace launcher presentation in a fixed shell portal clipped and synchronized to the live launcher's viewport, handing the portal between `#bgal .gal-plus` and `#conv-plus` by most recent activation (Decision 12); hide immediately on swap start and reveal once destination geometry settles; forward launcher actions cleanly to the active session.
- Defer one-time cold `mount()` until after destination first paint and split heavy sky/ground WebGL initialization across tasks (`scenery-host.ts:70-181`) so the single cold mount avoids blocking session switch paint, showing the plain background until ready.
- Add lightweight mount/context-count/suspend diagnostics and Chromium tests proving:
  1. Exactly **one** WebGL2 Scenery context is created across repeated session switches (including iframe navigation fallback) and OFF/ON toggle cycles.
  2. Zero Scenery rAF ticks / GPU draws occur while hidden, OFF, or navigated away from the gallery.
  3. Cold initialization does not run synchronously before destination first paint.
  4. Clipping, backdrop/glass appearance, pointer/click input routing, and standalone unframed fallback all work cleanly.
  5. A session popover/dialog/scrim/toast over the launcher rectangle hides the portal and suspends rendering, and the portal returns when it closes (Decision 6).
  6. Drag-drop onto the launcher drop target and gallery-card drags onto the Conversation launcher still land in the session document, including drops over the dock area, and the portal shows a visible drop highlight during the drag; the rewritten `convo-cross-zone.browser.cjs` assertions pass (Decision 7).
  7. A dispatched `webglcontextlost` leaves the saved Scenery preference ON and re-renders after `webglcontextrestored` (Decision 9); this replaces the current `gallery-launch.browser.cjs` expectation that context loss removes the canvas and turns Scenery OFF.
  8. Cold-mount jank spans report the per-task maximum, meeting the `50 ms` target where `KHR_parallel_shader_compile` is available (Decision 10).
  9. With both `#bgal .gal-plus` and `#conv-plus` visible, only the most recently activated launcher renders live Scenery and the other shows the static background; activating the other launcher hands the portal over without creating a second context. The existing `gallery-launch.browser.cjs` Conversation-lifecycle block (its own canvas per `#conv-plus`) is rewritten to assert the shared portal (Decision 12).

### Result (512e2dfb) - 2026-12-05

- Implemented the shell-owned persistent Scenery cache, fixed single-document clipped portal, and sliced/recoverable async WebGL2 initialization across `4ce5a713d`, `fa0516dae`, `e31181287`, `381bdc5ed`, and `512e2dfbb`:
  - **TypeScript renderer (`agents-plugin-tool/frontend/src/scenery/`):** Added `externalPresentation` mode (`setPresentation`, `setActive`, `setPointer` never waking rendering per `6989cee3c`), `KHR_parallel_shader_compile` polling across tasks, per-program/3D-noise/meadow task-sliced `asyncInit` with `getInitStats()` / `onInitStage`, non-fallback `webglcontextlost` -> `webglcontextrestored` recovery keeping the saved preference ON, and event-driven pause/resume (`waitUntilResumed` + `initAllowed`) so suspended/hidden/inactive sessions perform zero GPU draws even midway through cold or restoration initialization.
  - **Shell persistent manager, portal, bridge & launcher (`dashboard-scenery-manager.js`, `shell.js`, `dashboard-shell-host.js`, `dashboard-shell-bridge.js`, `gal-launch.js`, `gal-launch-weather.js`, `dashboard-gallery-launch.css`, `dashboard.tmpl`, `pages.go`):** Added `WsSceneryManager` (`ensureMounted`, `setPresentation`, `setActive`, `setWeatherState`, `setPointer`, `setDrag`, `reseed`, `beginSwap`, `unregister`, `setOverlayYield`, `dispose`, `getDiagnostics`) with standalone local fallback, `#ws-scenery-portal` after `#frames` clipped to the active launcher, `#bgal .gal-plus` <-> `#conv-plus` most-recently-activated handover, overlay/popover/dialog/scrim/overlapping-toast yield (`toastOverlap`), narrow `pointer-events` routing + drag drop-hint mirroring, retired OFF->`dispose()`/`loseContext()`, and extracted shell Scenery coordination to `dashboard-scenery-manager.js` to keep `dashboard-shell-host.js` under the 40,960 B cap (`40,575 B`).
- **Verification:** `npm --prefix agents-plugin-tool/frontend run verify` PASS (both `tsc` configs + full TS tests); `npm run build` PASS (29 bundles); Node `scenery-manager.test.cjs` + `gallery-launch.test.cjs` 45/45 PASS; Go `TestSceneryManager|TestGalleryLaunch|TestFrontendDumpClientContracts|TestCSSClassesDoNotCollideAcrossModules|TestCSSInfiniteAnimationBudget` PASS; `go test -count=1 ./internal/wsi18n` PASS; `GOOS=windows go vet ./...` PASS; real Chromium `TestSceneryPortalBrowser|TestGalleryLaunchBrowser|TestConvoCrossZoneBrowser|TestWeatherBrowser` PASS (all 9 Phase 1 acceptance assertions verified; SwiftShader runner has `parallelCompile=false` yet cold-mount slicing measured `121` tasks, `maxTaskMs=41.1 ms` <= `50 ms`, and `0` ticks / `0` draws across OFF/away/hidden/swap/overlay/context-loss gates).
- **Decisions & review remediation:** Extracted Scenery shell-host coordination into `dashboard-scenery-manager.js` (`381bdc5ed`) to keep `dashboard-shell-host.js` below `TestFrontendDumpClientContracts`'s 40,960 B asset cap. Addressed the single Important finding from `code-review-lite` (`512e2dfbb`) by pausing async/sync initialization GPU submissions while suspended, separating manager engagement from ready visibility, registering an early canvas `webglcontextrestored` listener before mount, and deferring portal/background creation until post-paint engagement is confirmed.

### Phase 2: Session-Switch Response.json.then Burst Slicing and LoAF Attribution

- Extend the existing `WsJank` swap spans (Decision 11) with named timing/attribution markers in `dashboard-jank.js` / swap paths for `applySessionFragment`, `boardStubInstall`, `dashboard-conv-navigation`, and `terminal.js` reconciliation so minor LoAFs (`100–399ms`) report exact call sites and mount reasons.
- Slice synchronous DOM commit and boot-hook work inside `dashboard-session-swap.js:123-211` (`applySessionFragment` / `applySwap`) and `dashboard-board-stub.js:73-198` (`boardStubInstall`) across yielded frames/tasks, separating parse, bounded DOM commit, layout reads (`wsLayoutFlush`), and secondary enhancements.
- Defer non-critical secondary restoration (missing terminal card opens in `terminal.js:604-624`, Mermaid/math post-processing in `dashboard-conv-navigation.js:296-308`) out of the initial JSON continuation while strictly preserving swap generation checks (discarding stale yields if the user switched sessions again) and scroll anchors.
- Add unit and Chromium tests covering rapid back-to-back session switching (stale yield cancellation), scroll-anchor stability, board hydration completeness, and reduced single-frame script/forced-layout duration during session switches.

### Result (9c5c20b6) - 2026-12-05

- Implemented Phase 2 `WsJank` attribution and `Response.json.then` hydration slicing across `00c17e6d0` and `9c5c20b6d`:
  - **Named `WsJank` attribution (`dashboard-jank.js`):** Added bounded minor-frame breadcrumbs and structural metadata (`op`, `reason`, `contextCount`) under `WsJank.begin` / `end` / `stage` without adding I/O, timers, or layout reads, covering `applySessionFragment`, `fragmentWrites`, `bootSession`, `boot-hooks`, `boot-hook`, `post-swap`, `postSwap`, `wsLayoutFlush`, `boardStubInstall`/`Fill`/`Settle`/`Docked`, `conv-history:merge`/`mermaid`/`math`, `terminal:reconcile`/`open-missing`, and Scenery cold mount/init stages.
  - **Yielded JSON hydration & deferred secondary work (`dashboard-session-swap.js`, `dashboard-board-stub.js`, `dashboard-conv-navigation.js`, `terminal.js`):** Sliced `applySwap` boot hooks across ~6 ms yielded registration-order tasks (keeping `fragmentWrites` + `bootSession` atomic, `connect()` after all hooks, `swapped` awaiting completion, and re-checking `swapGen`/`live()` on each slice); split `boardStubInstall` into bounded fills -> yielded anchored `stubSettle` -> budgeted `boardStubDocked` with `BoardViewport.generation()` guards and preserved scroll anchors; deferred Mermaid/math post-processing in `dashboard-conv-navigation.js` with `histEpoch`/session/connected guards and anchor restoration; and sliced missing terminal opens in `terminal.js` to one card per task with `sessionEpoch` + `listSeq`/tombstone checks.
  - **Unit & Chromium coverage (`session_swap_slicing_test.go`, `testdata/session-swap-slicing.test.cjs`, `session_swap_loaf_browser_test.go`, `testdata/session-swap-loaf.browser.cjs`, plus updated `jank-recorder`, `board-stub`, `terminal-lifecycle`, `session-swap-layout`, `frontend-loaf-phase1`, `loaf-hotfix`, `session-load`, `conv-reveal` fixtures):** Proved native A->B->C->A boot/board/history/terminal stale cancellation, 36/36 topics & 72 frame sources with zero remaining stubs, docked board anchor drift `0 px` (`68 px` unchanged), conversation history drift `0.15625 px`, 4 unique final-session terminal cards, and all 15 named attribution spans across yielded turns/frames.
- **Verification:** Node suites PASS (`jank-recorder` 27, `board-stub` 30, `terminal-lifecycle` 6, `session-swap-slicing`/`layout`/`draft` 93, `phase1`/`hotfix`/`session-load` 33, `conv-reveal` 10); Go `TestSessionSwapSlicing|TestSceneryManager|TestFrontendDumpClientContracts|TestCSSClassesDoNotCollideAcrossModules|TestCSSInfiniteAnimationBudget` PASS; `go test -count=1 ./internal/wsi18n` PASS; `GOOS=windows go vet ./...` PASS; real Chromium full suite PASS (`289.381 s`: `BoardSwapStageProfileBrowser`, `ConvOlderScrollBrowser*`, `SceneryPortalBrowser`, `SessionSwapLoafBrowser`, `TerminalChatTabsBrowser`, `SessionSwapBrowser` including 1/280/1000-board restores). Focused `TestSessionSwapLoafBrowser` measured 521 spans across 106 scheduler turns / 178 frame timestamps (`maxNamedSpan=55.4 ms`, `maxIndividualForcedLayout=4.04 ms`, `maxLoAF=196.9 ms`).
- **Decisions & notes:** Preserved `connect()` strictly after all yielded boot hooks complete (Decision 11) so live SSE updates never race uninitialized hooks. Eight unrelated pre-existing full-package Go failures (`TestLucideIconsAreVendoredWithTheirLicense`, `TestConversationSendRearmsBottomFollow`, `TestRailHarnessIcon`, `TestSessionPagesCarryScriptHooks`, `TestComposerTextRefsBehavior`, `TestOutboxBubbleHydratesUserCommandCard`, `TestTopicUserCloseUnderNode`, `TestWhiteboardOnlyClientContracts`) were reproduced on the unchanged fork base `8e50db6ab` and left untouched.
