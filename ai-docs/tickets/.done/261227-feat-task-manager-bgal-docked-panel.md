---
title: "작업 관리자 V1 고정 패널(#bgal 도킹·플로팅) 및 Canvas 2D UI"
blocked-by:
  - 261227-feat-task-manager-backend-collector-and-api
related:
  261216-epic-global-panel-drawer-docking: adjacent #bgal global docking architecture (Tracker/Chat/Mail scope; not a child)
  261227-feat-task-manager-backend-collector-and-api: backend telemetry collector and snapshot API
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b3bfe673f7cb527e
sage-review-completeness-reviewed: b3bfe673f7cb527e
promoted: 2026-12-27
completed: 2026-12-28
---

# Task Manager V1 `#bgal` Docked/Floating Panel and Canvas 2D UI

## Background

Following owner confirmation of the high-density v2 interactive mockup (`ai-docs/assets/mockups/261227/task-manager-panel/index.html`, `develop` `47e754f462`, `(152)=a`), this ticket integrates the live Task Manager UI into the Werkschaft dashboard as a new `DockKind = "tasks"` panel under the existing `#bgal` Global Docking lifecycle (`261216-feat-bgal-global-docking-contract-and-lifecycle`, already landed).

Direct code inspection surfaced critical differences between the standalone HTML/JS mockup and production dashboard requirements under the owner's zero-regression performance directive (2026-12-27 21:46 KST): the mockup schedules a 520ms slide and a focus fade (`iso-cpu.js#L161-L178`, `#L225-L230`). It reschedules mock samples at 1s intervals while unpaused and document-visible (`mock-api.js#L135`, `app.js#L240-L261`), updates a persistent footer (`app.js#L63`, `index.html#L146`), hardcodes dark colors and Korean copy (`iso-cpu.js#L4-L6`, `#L218`), and reuses keyed rows without enforcing the V1 cap (`app.js#L182-L231`). This ticket ports the confirmed v2 design into strict TypeScript conforming to `frontend-authoring.md`, `dashboard-style.md`, 11-locale `wsi18n` parity, `#bgal` visibility/activity-lease gating, and frozen `composite-budget.json` ceilings.

## Decisions

- **(148)=a, (150)=a:** Integrate Task Manager into the existing `#bgal` Global Docking architecture (`DockKind = "tasks"` with two-way Dock/Float transitions).
- **(149)=a:** Display V1 core metrics (CPU + per-core CPU, RAM/swap, Windows/Linux disk throughput, host network throughput, full process tree with `ws-mcp`/agent/exec grouping) and display explicit V2-unavailable placeholders for GPU/VRAM and macOS host disk throughput driven by backend capability flags.
- **(151)=b, (152)=a:** Confirmed v2 visual and interaction contract at `ai-docs/assets/mockups/261227/task-manager-panel/index.html` (`develop` `47e754f462`, with sibling `styles.css`, `app.js`, `iso-cpu.js`, `mock-api.js`):
  - Full vertical span; compact single-row panel header (title, live/paused indicator, pause/resume toggle, dock/float toggle — no `[그래프 | 프로세스 트리]` switcher tab).
  - Top 5-card metric strip (`CPU | RAM | Disk | Network | GPU(V2)`) with sparklines; **re-clicking the active metric card collapses/expands the entire detail graph + KPI summary + splitter** so the process list takes full vertical height.
  - Detail graph well: Canvas 2D isometric diagonal 3D multi-core CPU time-series and 2D per-core grid (with vertical total-load gauge beneath the toggle in 2D mode), ordinary 2D time-series for RAM/Disk/Network, icon-only `3D|2D` segmented radio overlaid in the top-right HUD corner (0 extra vertical rows), hover/click core pinning tooltip, no duplicate metric title row, no color legend, and no mockup simulator bar in production.
  - Compact 1-row KPI summary strip (wrapping cleanly to 2 rows only in narrow compact widths), draggable/keyboard-accessible splitter with double-click reset, 1-row process header (`count + search + icon-only expand/collapse-all`, no host/agent filter pills), dense ~25px Windows-style sortable/expandable process tree rows with heatmap shading and collapsible bottom detail strip.
  - Pure Canvas 2D (no WebGL/Three.js).
- **(153)=a:** Drop the mockup's 520ms chart slide rAF animation — perform 1 immediate step redraw per received sample so `requestAnimationFrame` returns to 0 immediately between samples (full compliance with `frontend-authoring.md` and `composite-budget.json` `idleRaf: 1`).
- **(154)=a:** On-demand pull-only polling strictly while the panel is visible + drop the mockup's shell-footer permanent CPU/RAM summary (0 requests, 0 timers, 0 rAF while closed/hidden; aggregate CPU/RAM/disk history backfilled from the backend's 24h ring on open, while per-core/network accumulate from open time).
- **(155)=a:** Float mode uses an anchored resizable drawer host matching the existing `#ecdrawer` pattern + standard `#bgal` gallery/right-rail entry point (no custom draggable free-floating window host in V1).
- **(156)=a:** Strict read-only V1 process UI (no Terminate/Kill/Signal actions) and omit `cmdline` from the collapsible bottom process detail strip (show process name, PID, PPID, state, role badge, and CPU/memory/I/O/handles metrics only).
- **(157)=a:** Render unavailable/nullable per-process metric fields (e.g., macOS cross-user `EPERM` `null` values) as `—`.
- **(158)=ok:** Standalone 2-ticket split (`blocked-by: 261227-feat-task-manager-backend-collector-and-api`, `related: 261216-epic-global-panel-drawer-docking`, no new epic) so frontend builds against the locked V1 snapshot API contract.
- **(159)=ok:** Pull-only HTTP polling (`GET /api/tasks/snapshot`) scheduled exclusively via `activity-lease.ts` between `resume()` and lease release with `AbortController` cancellation on suspend/hide (2s host cadence, 4s process-tree cadence).
- **(160)=ok:** Keyed DOM row reuse (no full-table `innerHTML` rewrites) + rendered row cap `<= 200` rows, displaying backend `total_processes` and `truncated` indicator.
- **(161)=ok:** Display total-host-normalized CPU% (`0–100%`), explicitly labeled RSS memory, and Disk I/O throughput (`MB/s` R/W); adapt responsively to `#bgal`/drawer width without changing default shared `#bgal` column width (`540px`); local daemon host only; no settings toggle (opening the panel is the opt-in).
- **(162)=ok:** Compatibility tier **T1 (display-degraded)** for new persisted `DockKind = "tasks"` via `wsdashboard/global_panels.go` (baseline `v0.56.2`, `ai-docs/manuals/release-compatibility.md`): `global_panels.go` kind regex already permits `"tasks"`, unknown kinds survive persistence and render a placeholder on older frontends; local-viewer only (`cards-gallery-global.js`).
- **(163)=ok, Owner Directive (2026-12-27 21:46 KST):** Zero regression on dashboard/browser performance metrics (idle rAF, timers, DOM node ceiling, layout time, JS heap, and Canary baselines) is a first-class requirement and mandatory verification gate (all 6 frontend verification gates below).
- **(164)=ok:** Strict TypeScript under `frontend/src/` built via `frontend/build.mjs` and wired into `wsdashboard/script_bundles.go`; dynamic theme-reactive CSS/Canvas tokens (dark + light themes, zero hardcoded dark-only hex, redraw on theme change); all user-visible strings added to all 11 `internal/wsi18n` locale tables with `keys_test.go` passing; side-by-side visual capture comparison of the live panel against `ai-docs/assets/mockups/261227/task-manager-panel/index.html`.
- **(166)=a, (167)=a, (168)=a (settled with `261227-feat-task-manager-backend-collector-and-api`):** Preserve the strict `<= 200` row cap including backend-emitted counted summary rows for tagged (`ws-mcp`/agent/exec) subtree overflow (render summary rows with child counts and rolled-up totals alongside `truncated=true` and `total_processes`); execute the live-UI closed-vs-open Canary comparison during this panel's acceptance (extending the backend's isolated authenticated-polling Canary); keep default CPU-descending process sort while client-side sorting operates locally over the returned `<= 200` rows without altering backend selection (preserving 1s single-flight cache sharing across tabs).
- **Backend consumer contract alignment (`261227-feat-task-manager-backend-collector-and-api`, `(169)`, `(174)`, `(176)`, `(179)`):** Render selected rows whose parent is absent as display roots while preserving their real `PPID` in the detail strip and sorting `null` metric values last (so measured zeros remain distinct from `—`); honor per-metric availability (`unsupported`/`warming`/`failed`), degraded attribution indicators, and legacy disk-history validity caveats; render nullable per-process FD/handle counts (`—` when `null`); request `GET /api/tasks/snapshot?history=1` on initial open and the first eligible tick of each resumed polling interval, including unpause under (187), to hydrate bounded history, and omit `history=1` on ordinary 2s/4s polling ticks (appending each returned point into a bounded client series buffer).
- **(180) [technical]** Use `data.host_id = "local"` for the single tasks target. Validate that exact value and use it for identity in `global-docking-helpers.ts#L61-L84` so repeated launches share a slot.
- **(181) [announced]** Under (150), (152) and (155), the standard rail leads to the gallery `+` picker. It opens a docked card or focuses the existing owner. The header toggle transfers that owner between hosts (`cards-gallery-away.js#L115-L144`, `global-docking.ts#L478-L505` and `#L529-L532`).
- **(182) [technical]** Derive the built-in picker and card labels from the active locale. Keep the localized default out of persisted `title`, which takes precedence on reload (`global-docking-helpers.ts#L403-L405`, `cards-gallery-global.js#L86-L96`).
- **(183) [technical]** Register once per document after the cards API is available (`cards-mount.js#L736` and `#L799-L807`). Use the existing local, non-history and picker availability checks. Resolve snapshot support only on visible use under (154), keeping the registered target available to show the unsupported state on 404.
- **(184) [announced]** Follow the anchored drawer pattern in (155) for width persistence, outside click, Escape and drawer exclusivity (`ext-chat/hub.ts#L23-L54`, `#L115-L130`, `#L303`). On close, suspend immediately and release the drawer owner via the core with its close guards (`hub.ts#L317-L328`, `global-docking.ts#L427-L455`).
- **(185) [announced]** Under (152), (153), (163) and (164), count sample-driven draws separately from coalesced input, resize and theme updates. Both paths must return to zero idle frames. Omit both self-scheduling effects in `iso-cpu.js#L166-L178` and `#L225-L230`.
- **(186) [announced]** Compare layout to the same approved reference in both themes under (152) and (164). The mockup is dark-only (`styles.css#L2-L4`), so check light colors against dashboard tokens (`ai-docs/manuals/dashboard-style.md#L64-L79`).
- **(187) [technical]** Keep pause, detail visibility, splitter position, projection, pin, sort and expansion on the live handle through Dock/Float and hide/show. Reset transient state on unmount or reload to keep persisted panel data limited to identity. Request history on the first eligible tick of each resumed polling interval, including unpause. A client cannot infer when the shared collector last ran or expired under (159) and (179). Keep the 2s request limit across transitions.
- **(188) [announced]** Use the frozen harness measurement settings for settle and cycle checks (`testdata/composite-budget.json#L157-L175`, `composite-budget.browser.cjs#L545-L583` and `#L1793-L1799`). Compare the isolated Canary builds on the same host and reject reproducible steady-state regressions under (163) and the backend's gate 9.
- **(189) [technical]** Keep the reference's trailing 60s (`app.js#L104`) and at most 60 timestamped points per series (`mock-api.js#L125-L135`). Use sample times for placement and tooltip ages across 5s or downsampled history and 2s updates. The ring can skip buckets (`internal/wsostelemetry/ring.go#L74-L90`).
- **(190) [announced]** Under (149), (157), (158) and (174), use only measured or directly derivable values for the approved strip. Omit uncontracted cells in `app.js#L119-L146`, keep nullable measurements as `—`, and retain the explicit unsupported cards.
- **(191) [technical]** Generalize the initial daemon expansion (`app.js#L38`, `mock-api.js#L29-L35`) by role. Initially expand PID 1 when present and the daemon groups with their ancestor paths so the default process list and tagged children stay visible. Keep other groups collapsed until expanded or revealed by search.
- **(192) [technical]** Clear the live indicator on failure. Stop on 401/403 for the lifetime of that handle to avoid repeated denied requests. For transient faults, retry at normal cadence while active so outages cannot accelerate polling.
- **Rejected:**
  - Inferring collector expiry from a local pause (187), spacing samples by array index (189), hardcoding the fixture's PID or one-level depth (191), and continuing to show stale values as live or retrying denied requests (192).
  - Persisting view controls in panel data or resetting the live view during transfer (187).
  - Reusing a service drawer ID for local host identity (180), persisting a translated default across locales (182), or probing telemetry at registration time (183).
  - WebGL or external charting libraries for the 3D multi-core CPU graph.
  - Shipping the mockup's outer simulator toolbar (`8/16/32코어`, workload presets, OS selector) or v1 chrome removed in `(151)=b` (header view tabs, duplicate metric label, color legend, host/agent filter pills, text label on expand/collapse button).
  - Retaining the 520ms rAF slide animation or conditional 150–200ms interpolation (`(153)` options `b`/`c`) — creates sustained rAF draw load and conflicts with `idleRaf: 1`.
  - Retaining the shell-footer permanent CPU/RAM summary or background polling while closed (`(154)` options `b`/`c`).
  - Building a custom draggable free-floating window host or deferring Float mode to V2 (`(155)` options `b`/`c`).
  - Exposing `cmdline` in the detail strip or adding V1 Terminate/Kill controls (`(156)` options `b`/`c`).
  - Combining backend and frontend into one ticket or nesting under epic `261216` (`(158)`).
  - SSE/WebSocket push transport (`(159)`).
  - `innerHTML` table rewrites or uncapped tree expansion (`(160)`).
  - Modifying the default shared `#bgal` column width (`540px`) or adding a separate settings toggle (`(161)`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Visual reference:** Tracked v2 mockup `ai-docs/assets/mockups/261227/task-manager-panel/index.html` (`develop` `47e754f462`). Verification requires a side-by-side capture comparison of the rendered live panel against this reference.
- **Closed `DockKind` surfaces & compatibility (`T1` vs `v0.56.2`):** Adding `"tasks"` requires coordinated updates across `frontend/src/lib/global-docking-contract.ts`, `global-docking-helpers.ts`, `internal/wsdashboard/assets/cards-gallery-global.js`, and adapter registration via `registerGlobalKind` / `registerGlobalTarget` (`global-docking-contract.ts#L3-L8`, `global-docking-helpers.ts#L61-L84`, `cards-gallery-global.js#L86-L97` and `#L322-L325`, `frontend/src/global-docking.ts#L478-L509` and `#L522-L528`). The baseline already accepts the kind and custom data (`v0.56.2` `global_panels.go#L48-L58`, `#L753-L761`) and shows an unavailable placeholder for an unregistered kind (`v0.56.2` `cards-gallery-global.js#L484-L486` and `#L540-L552`).
- **Scheduler & residency compliance (`frontend-authoring.md`):** No geometry/layout reads inside paint/draw or `pointermove` handlers; no private unallowlisted `requestAnimationFrame` loops; strict visibility/dock-state gating via `global-docking-lifecycle.ts` (`shown`, `resume`, returned release callback, `hidden` at `#L376-L436`) and `activity-lease.ts#L45-L85`. The adapter receives no lease handle. Manage polling with a panel lease during each resumed interval. Detach panel activity listeners and observers, abort in-flight fetches via `AbortController`, and release canvas backing stores (`width = height = 0`) when suspended/hidden. The mockup reads layout during draw and hit testing (`iso-cpu.js#L163-L164`, `#L219-L223`, `#L232-L234`, `#L247-L250`). Move those reads to the scheduler read pass.
- **Frozen composite budgets:** `internal/wsdashboard/testdata/composite-budget.json` ceilings (`connectedPeak: 22000`, `hiddenTimers: 0`, `idleRaf: 1`, `idleTimers: 14`, `wakeFrames: 5`, `maxLayoutMs: 5`; claim evidence `:173-202`) must remain unchanged and pass `TestCompositeAccumulationBudgetBrowser`. The existing fixture docks a session panel (`testdata/composite-budget.browser.cjs#L1622-L1640`). Its pure scroll layout check is at `#L1937`, and the one opted-out idle frame is reserved for bottom-bar refit (`#L2079-L2085`).
- **Theme & i18n parity:** Canvas and CSS must resolve live theme tokens (light and dark themes, redrawing on theme change with zero hardcoded dark-only hex); all new user-visible strings must be added to **all 11** `internal/wsi18n` locale tables with zero unused keys (`TestOtherTablesHoldEveryEnglishKey`, `keys_test.go:247,384,425`).
- **Local-viewer & old-daemon fallback:** The host conceals live managed content and can show a notice on remote and history mounts (`cards-gallery-global.js#L43-L45`, `#L325`, `#L466-L482`, `frontend/src/global-docking.ts#L116-L134`). Keep both modes free of telemetry requests. If `GET /api/tasks/snapshot` returns `404` (older daemon), render a graceful unsupported state without retry loops.
- **Browser test execution policy:** Headless Playwright/Chromium only on Home Mac; GPU drawing captures on `wsl-build` per machine notes; no fixed sleeps (condition-based waits per `testing.md`).

## Prior Art

- `ai-docs/assets/mockups/261227/task-manager-panel/` — confirmed v2 interactive mockup (`index.html`, `styles.css`, `app.js`, `iso-cpu.js`, `mock-api.js`).
- `agents-plugin-tool/frontend/src/lib/global-docking-contract.ts`, `lib/global-docking-helpers.ts`, `frontend/src/global-docking.ts`, `lib/global-docking-lifecycle.ts`, `lib/activity-lease.ts` — `#bgal` Global Docking contract, IntersectionObserver visibility gating, and activity-lease scheduler.
- `agents-plugin-tool/frontend/src/ext-chat/docking.ts` & `ext-chat/hub.ts` — reference Global Docking adapter and `#ecdrawer` anchored drawer host.
- `agents-plugin-tool/frontend/src/lib/tracker-docking.ts` — Tracker Stage 1 docking adapter.
- `agents-plugin-tool/internal/wsdashboard/global_panels.go`, `script_bundles.go`, `assets/cards-gallery-global.js`, `assets/dashboard-gallery-dock.css` — panel persistence, bundle load order, and `#bgal` host styles.
- `agents-plugin-tool/frontend/src/global-docking.test.ts` & `internal/wsdashboard/global_docking_browser_test.go` — unit and `//go:build browser` docking test patterns.

## Prior Decisions

- 47e754f462 (2026-12-27, commit): "Only 4 text mockup files changed (app.js, index.html, iso-cpu.js, styles.css)" — bearing: supports
- 261224-refactor-split-dashboard-locks-git-hud-wave2 (2026-12-25, Result): "Split 4 JS files verbatim into 8 LF-only fragments (<= 29,444 B)" — bearing: constrains
- a1cf05ecce (2026-12-24, commit): "Kept explicit named re-exports only (zero export *) on chat-view.ts (Attempt, RowPlace, Composer, SubmittedValues) and global-docking.ts (GlobalDockingBridge)" — bearing: constrains
- 530918d604 (2026-12-16, commit): "Warm session switches must preserve connected views while history and remote mounts conceal them." — bearing: constrains
- 1ce55d8935 (2026-12-16, commit): "Synchronous live handoff lets the document commit or restore the same view. Producer cleanup belongs to each visibility interval independently of shared ingestion." — bearing: constrains
- ab4077bf73 (2026-12-27, commit): "Promote 261227-feat-task-manager-backend-collector-and-api first so the frontend can consume a locked snapshot contract." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/lib/global-docking-contract.ts, frontend/build.mjs, internal/wsdashboard/script_bundles.go, internal/wsdashboard/assets/cards-gallery-global.js and internal/wsi18n/tables/ |
| scope.surface | cross-module | The dashboard adapter, classic gallery, Go bundle and locale tables consume the snapshot contract of 261227-feat-task-manager-backend-collector-and-api |
| scope.new_public_symbol | no | Phase 1 extends existing DockKind and DockSpec via registerGlobalKind and registerGlobalTarget. The GET route belongs to the blocker |
| scope.new_type_contract | yes | New tasks variant and local target data in the exported union at global-docking-contract.ts#L3-L8 under (150) and (162) |
| scope.test_surface | new-files | Phase 1 adds Task Manager renderer and lease tests alongside frontend/src/global-docking.test.ts and uses the global_docking_browser_test.go harness pattern |
| complexity.reuse_points | confirmed | global-docking-lifecycle.ts#L381-L431, activity-lease.ts#L61-L85, ext-chat/docking.ts#L82-L89 and lib/tracker-docking.ts#L79-L93 |
| complexity.side_effect_risk | high | Transfers and visibility changes govern requests, timers, listeners, DOM residency and canvas memory under (153), (154), (159) and gates 1–5 |
| risk.correctness | high | Two sampling cadences, history hydration, tagged overflow, missing parents, nullable rates and keyed rows under (159), (166), (169), (174), (176) and (179) |
| risk.fit | moderate | Shared gallery registration, anchored drawer and 540px column under (155) and (161) must retain existing docking and bundle order |
| risk.test | high | Phase 1 requires six browser gates, frozen composite ceilings, isolated Canary comparisons and side-by-side captures across modes and themes |
| risk.security_or_contract | high | Local-only host process data under (156) and (162), remote and history suppression, persisted T1 kind and older-daemon fallback |

## Phases

### Phase 1: `DockKind = "tasks"` Adapter, Strict TS Canvas 2D Panel, i18n, and Browser Performance Gates

Port the confirmed high-density v2 Task Manager mockup (`ai-docs/assets/mockups/261227/task-manager-panel/index.html`) into the live dashboard as a `DockKind = "tasks"` `#bgal` Global Docking panel consuming `GET /api/tasks/snapshot` (pending 261227-feat-task-manager-backend-collector-and-api). Start implementation only after the blocker lands. Use its Phase 1 JSON and query names for host-only versus host+process mode. The route is absent from `git grep -F /api/tasks/snapshot -- agents-plugin-tool/frontend/src agents-plugin-tool/internal/wsdashboard` at `8256a6e3dd`.

- **Global Docking & `#ecdrawer`-style Float host (`(150)=a`, `(155)=a`, `(162)=ok`):**
  - Extend `DockKind` with `"tasks"` and extend `DockSpec` (singleton local-host identity `data.host_id = "local"` under (180)) across `global-docking-contract.ts`, `global-docking-helpers.ts`, `cards-gallery-global.js`, and adapter registration (`registerGlobalKind` / `registerGlobalTarget`), including the `handles`, `valid`, `identity` and `managedGlobalKind` fallback checks, localized picker and title handling and document registration under (181)–(183). Implement `drawer`, `mount`, `focus`, `detach`, `attach`, `shown`, `hidden`, `resume` returning cleanup, and `unmount`. `closing` is optional (`global-docking-contract.ts#L33-L54`, `global-docking-helpers.ts#L156-L161`).
  - Implement Float mode using an anchored resizable drawer host following the private `FloatingSheet` pattern in `ext-chat/hub.ts#L23-L73` and (184). Wire the standard `#bgal` gallery/right-rail entry point under (181), keep default shared `#bgal` column width (`540px`) unchanged and omit any settings toggle.
- **Strict TypeScript panel, scheduler-safe polling & Canvas 2D renderer (`(151)=b`, `(152)=a`, `(153)=a`, `(154)=a`, `(156)=a`, `(157)=a`, `(159)=ok`, `(160)=ok`, `(161)=ok`, `(164)=ok`):**
  - Port the confirmed v2 layout into strict TypeScript modules under `frontend/src/` built via `frontend/build.mjs` and registered in `wsdashboard/script_bundles.go`: compact 1-row header, 5-card metric strip with sparklines (re-click active card collapses/expands detail graph + KPI + splitter), Canvas 2D isometric 3D multi-core CPU chart & 2D per-core grid + vertical total-load gauge, 2D RAM/Disk/Network time-series, top-right HUD icon-only `3D|2D` radio, hover/click core pinning tooltip, compact 1-row KPI summary strip, draggable/keyboard-accessible splitter with double-click reset, 1-row process header (`count + search + icon-only expand/collapse-all`), dense ~25px sortable/expandable process tree rows with heatmap shading, and read-only bottom detail strip (name, PID, PPID, state, role badge, CPU/mem/I/O/handles — no `cmdline`, no Kill button).
  - Omit the mockup's outer simulator bar and shell-footer permanent CPU/RAM summary completely.
  - Bind the KPI strip and RAM segments to the landed fields under (190). Use aggregate CPU, core count, uptime and identified daemon CPU, RAM usage and swap with daemon RSS, disk read/write and a peak from valid window samples, and network receive/send rates as available. Omit unsupplied user/system CPU, host thread totals, RAM cache, device/interface names and link speed. Never substitute daemon threads for host totals, sum a truncated tree as a host total, or copy simulated amounts. Record field omissions as expected differences in the side-by-side captures.
  - Perform 1 immediate step redraw per received sample (no slide or focus-fade loop under (185)); release canvas backing store (`width = height = 0`) when hidden/suspended.
  - Schedule `GET /api/tasks/snapshot` exclusively via `activity-lease.ts` between `resume()` and lease release (2s host ticks, alternating host+process and host-only for 4s process cadence) with `AbortController` cancellation on suspend/hide/unmount and pause-button gating; pass `history=1` on initial open and on the first eligible tick after polling resumes under (187) and omit `history=1` on ordinary ticks (appending current points into a bounded client series buffer); handle `404` gracefully without retry loops.
  - On hydration merge history and current samples by timestamp, prefer the current point on duplicate times and evict outside both bounds in (189). Derive ages from the latest snapshot time. Break paths across missing intervals, including unfilled pauses, and honor availability and gap flags. Leave empty per-core and network history blank until measured. Preserve live handle state under (187).
  - Apply (192) to both hosts. Show authorization failure on 401/403 and stop polling until a fresh mount after closing and reopening or reloading. Unpause, hide/show and Dock/Float on the same handle do not clear that failure. On network failure, timeout or 5xx, mark retained values stale or show failure if empty. Clear the error on recovery. Ignore aborted or late responses from prior visibility intervals.
  - Render process rows with keyed DOM reuse (no `innerHTML` table rewrites) capped at `<= 200` rows (including backend counted summary rows for tagged overflow under `(166)=a`), showing backend `total_processes` + `truncated` notice, rendering absent-parent rows as display roots with preserved `PPID` (`(169)`), sorting `null` metrics last, rendering nullable CPU/mem/I/O/FD-handle metrics (`EPERM`) as `—` (`(157)=a`, `(176)`), displaying total-host-normalized CPU%, explicitly labeled RSS memory, and Disk I/O throughput (`MB/s` R/W), and flagging the legacy disk history validity caveat under (174). Reflect backend per-metric availability (`unsupported`/`warming`/`failed`), degraded attribution, and V2-unavailable placeholders for GPU/VRAM and macOS host disk (`(174)`).
  - Render every selected depth with nested indentation, CPU-descending sibling order by default and initial expansion per (191). Search by name or PID across the returned tree, revealing matches and their ancestor paths without changing saved expansion on clearing search. Keep summaries within the same cap.
  - Resolve all CSS and Canvas 2D colors dynamically from theme CSS custom properties (dark and light theme parity, zero hardcoded dark-only hex, redraw on theme switch); externalize all user-visible strings into all 11 `internal/wsi18n` locale tables.
- **Verification (`(163)=ok`, `(164)=ok`):**
  - From `agents-plugin-tool/`, run `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (`typecheck`, `test`, `test:node`, `contract`) including new `tasks` docking, lifecycle, polling-lease, keyed-DOM-reuse, and renderer unit tests. Run `python3 scripts/generate-package-assets.py`, `go test -count=1 ./internal/wsi18n` (all 11 locales, 0 unused keys) and `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -run '^TestGlobalDocking(OptionalModule|BundlePlacement)$' ./internal/wsdashboard` (`ai-docs/manuals/frontend-authoring.md#L210-L225`, `global_docking_asset_test.go#L55-L60`).
  - Once the blocker lands, check `history=1` against a populated aggregate ring for native 5s samples in the trailing 60s under (154) and (189). A 24h window downsampled to 720 points would have a 120s step (`internal/wsostelemetry/ring.go#L74-L90`). If populated recent buckets are missing, report the backend contract gap to the lead and keep Phase 1 open until the check passes under (154). Never synthesize missing points.
  - Test mixed 5s/2s and downsampled history, timestamp collisions, gaps and tooltip ages, bounded eviction, resume and ordinary tick queries, missing versus null KPI data, deep search and expansion, and 401/403, 404 and transient failure recovery under (187) and (189)–(192).
  - Run six mandatory frontend browser performance gates (`-tags browser`). Add targeted Tasks browser coverage for gates 1–5 using `global_docking_browser_test.go#L14-L34` as a harness reference. Gate 6 covers the existing workload with Tasks closed.
    1. Hidden / other-page / panel collapsed / closed-drawer / unmounted (distinct from collapsing only the detail chart) -> 0 sample requests, 0 rAF, 0 timers, 0 EventSource attributable to Tasks and canvas backing store `0x0`. Check release directly, wait for an empty scheduler, no transitions and five stable mutation polls 100ms apart, then observe the 1500ms quiescence window under (188). Advance a controlled clock across both poll deadlines to detect delayed work.
    2. Visible -> requests `<= 1/2s` with no overlap, `<= 1` sample-driven chart redraw per sample. Exercise interaction, resize and theme redraws separately under (185). Verify zero idle rAF between samples.
    3. Paused -> 0 requests.
    4. 32-core + 300-process fixture -> `<= 200` rendered row/DOM cap enforced and 0 forced layouts during pure scroll.
    5. Run one warm-up and three measured Dock/Float and hide/show cycles with identical input and final state. Check (187) across transfers, hide/show and reload. Compare each later connected DOM peak to the first measured peak (at most 3% higher). After settle and garbage collection, require zero detached Tasks nodes, no added listeners and no reproducible growth in retained JS heap. Record each cycle's counts and bytes.
    6. `TestCompositeAccumulationBudgetBrowser` passes with unchanged frozen ceilings in `composite-budget.json`. Follow `ai-docs/manuals/frontend-authoring.md#L326-L342` for the calibrated run with `WS_REQUIRE_BROWSER_GATE=1`, `WS_PLAYWRIGHT_MODULE`, `-timeout 25m` and `-run '^TestCompositeAccumulationBudgetBrowser$'`.
  - Live-UI Canary acceptance (`(167)=a`): Repeat the isolated comparison from `261227-feat-task-manager-backend-collector-and-api` gate 9. Record the pre-UI build with the backend landed and the UI candidate by commit. Compare closed workloads on both builds and report incremental costs for the live docked candidate (2s/4s) separately, alongside the backend's authenticated polling run. On the same host and workload use equal recorded steady-state windows covering multiple 4s cycles after warm-up and idle release for closed runs. Compare idle rAF, timers, nodes, layout, JS heap, RSS, CPU, FDs/handles, goroutines, file I/O and latency. Repeat noisy measurements and fail any reproducible closed-state regression.
  - Side-by-side visual acceptance: capture the live rendered panel against `ai-docs/assets/mockups/261227/task-manager-panel/index.html` across 540px docked (expanded & detail-collapsed), anchored float drawer, narrow compact width, and dark & light themes under (186) (headless Chromium on Home Mac / GPU captures on `wsl-build`).

### Result (90c03c54b8) - 2026-12-28

The local gallery picker now opens or focuses one Task Manager. The renderer loads on visible use. Dock/Float and hide/show preserve controls on the handle. Unmount clears them. Only the identity `tasks` with `host_id: "local"` persists in panel data. The view includes a bounded process tree, a read-only detail strip, timestamped Canvas charts, and localized controls in all 11 locales. The shared 540px gallery default is unchanged.

- Each active interval requests history on the first eligible pull, spaces starts by at least 2s even over transitions, and alternates full and host-only samples. The lease aborts pending work on release. A 10s timeout follows the transient failure path. A 401, 403 or 404 stops the handle until a fresh mount. Missing values and gaps remain visible.
- The extension hub now narrows adoption to chat and mail before accessing `drawer_id`. The stylesheet assembly test follows the four new entries in the dashboard bundle. The i18n keys use `other_used` to avoid the plural suffix and a compact search hint with the full accessible label.
- The release scenario sheet covers the T1 panel identity against shipped v0.57.0 in row 134. Older galleries preserve the identity and show an unavailable placeholder. Row 133 covers the separate T0 snapshot API.

#### Verification

Local non-exclusive checks on the Home Mac used headless Chromium, isolated fixtures and no live-source swap. No new baselines. Zero warnings.

- `node frontend/build.mjs --install` and `--check` passed for 107 bundles. Package asset generation and its check passed. `npm run --prefix frontend verify` passed typecheck, 5,839 unit tests, 2,717 + 57 + 1 Node tests, the source contract and JS wait ratchet. The three Chromium cases skipped in the default Node runner passed in the separate 21/21 composer suite. Ext-chat, global and tracker docking browser tests all passed with zero skips.
- All 11 locales passed `go test -count=1 ./internal/wsi18n`. The Go wait ratchet, Windows static guards, CSS collision, source assembly, embed and dev-root, script line metadata, global docking placement, lazy Tasks assets and route checks passed. `TestTaskSnapshotHistoryNativeBuckets` verified the populated ring through HTTP, including all 12 native 5s buckets over 60s. Native and Windows vet passed for wsdashboard and wsi18n. Browser-tagged vet passed for wsdashboard.
- `TestTasksPanelBrowser` passed both subtests with zero skips. Gate 1 released all Tasks work and canvas backing stores while inactive. Gate 2 observed five starts at 0/2/4/6/8s with one request at a time, five chart draws and no idle frames. Gate 3 issued no requests while paused. Gate 4 rendered the 32-core fixture with 200 selected entries from a total of 300, with the unit test separately enforcing the cap for 300 returned rows. The browser observed zero forced layouts over 3,000px of scrolling.

#### Gate 5

| Dock/Float and hide/show | Connected peak | Renderer / Tasks listeners | Detached Tasks | Post-GC heap B | Compiled code B | Retained JS data B |
|---|---|---|---|---|---|---|
| Warm-up | 10360 | 2150 / 21 | 0 | 21133916 | 10455744 | 7110604 |
| 1 | 10360 | 2150 / 21 | 0 | 21186692 | 10568908 | 7110276 |
| 2 | 10360 | 2150 / 21 | 0 | 21259508 | 10643276 | 7110216 |
| 3 | 10360 | 2150 / 21 | 0 | 21346348 | 10722112 | 7110624 |

Total heap includes V8 compilation and grew 159656 bytes over the measured cycles. Code grew 153204 bytes. Retained application data showed no monotonic growth. The separate strong-reference walk after clearing the dashboard latency log excludes V8 AllocationSite transition_info and Chromium PerformanceLongAnimationFrameTiming bookkeeping edges. Objects also held by the app still count.

#### Gate 6

The lead accepted Gate 6 as delta-clean on the paired evidence below. The existing .topic-stream failure remains on both builds.

Non-exclusive local exec.locked TestCompositeAccumulationBudgetBrowser -timeout 25m (0 skips, 0 warnings, unmodified ceilings). Base d842abdb2a88 exited 1 after 900.09s with 18 failures. Candidate 28dc18a98e exited 1 after 923.57s with 19. All 16 traversal failures recur by stream count with profiles reversed. All 3 candidate revisit deltas involve only #r-board topics and board entries. Baseline 1 and 3 differ by livesession topic 10 and 2 entries, revisits 1/2/3 in candidate differ in these same sets. No new failing category, one more occurrence of the same residency variation at revisit 2.

| Check | Base opted out | UI opted out | Base opted in | UI opted in |
|---|---|---|---|---|
| .topic-stream roots | 14/16/18 | 13/14/15 | 13/14/15 | 14/16/18 |
| .topic-stream listeners | 24/48/72 | 12/24/36 | 12/24/36 | 24/48/72 |
| Unexplained nodes | 9918/12752/15599 | 8559/9975/11293 | 8500/9917/11347 | 9896/12730/15577 |
| Successive growth | 2834/2847 | 1416/1318 | 1417/1430 | 2834/2847 |
| DOM peaks | 16197/15156/15159 | 14986/16035/16038 | 15238/16287/16290 | Within 3% |
| Topics + board differ on revisits | 1,3 | 1,2,3 | none | none |

The candidate console report truncated before opted-in peaks. Its full failure list gives the opted-in initial unexplained count as 12730−2834. Out profile settled 11276→11279→11253 vs 11332→11335→11309 is a constant +56 with an extra sandboxed topic document (1→2, 32 nodes/document), session frame +24 and shell identical 1345. Out listeners 1885/1909/1933 vs 1937/1949/1961 increase by exactly the .topic-stream counts in both. The paired profiles total the same three detached roots and 36 listeners per cycle. No tasks-panel assets or leases in recorded candidate data, no docked/hosts/frames changes on revisits (composite-budget.browser.cjs:1237–1247,1369–1374,1604–1641). Also reproduced on be1bc26b13 per .done/261227-bug-wb-panel-header-collapse-unify.md:220.

#### Visual comparison

Compared `tasks-comparison-{docked-540,collapsed-540,float,compact-420,drawer-420,drawer-320}.png` vs `ai-docs/assets/mockups/261227/task-manager-panel/index.html` in both dashboard themes. The layout matches the approved reference with the following adaptations.

- The real gallery supplies the rail and header actions. The fixture shows English labels, grouped processes, availability notices, and the current status during transfers. The reference uses Korean sample data and a simulator. No simulator or permanent footer metrics ship.
- At 420px the search hint fits beside both notices. The tightest search field uses the magnifier with the full accessible label. At panel widths up to 400px the FD count remains in the selected row detail. Checked 132 localized header combinations.
- User/system CPU, total host threads, cache, device names, network interface and link speed have no matching fields and are omitted. Unsupported metrics stay explicit. The light palette follows dashboard tokens.

#### Isolated live-panel Canary

Four alternating pairs on the same Home Mac ran CGO-free wsdev daemons from d842abdb2a88 (SHA-256 prefix c8a2526f2c78) and 1eba403d54 (2de50fbe9572). Each used a fresh canonical home, ephemeral loopback port, seeded dashboard session and headless Chromium. Medians below cover 32s steady windows after startup, after six completed pulls, and after closing and waiting 31s for collector release. Base open used authenticated loopback pulls. UI open used the real docked gallery. Separate identical loopback clients measured full and host-only latency outside the window. All eight runs had clean exits and removed their homes, with zero page or console errors.

| Metric | Base closed | UI closed | Base polling | UI docked | Base released | UI released |
|---|---|---|---|---|---|---|
| rAF / timer callbacks / live timers | 0 / 114 / 7 | 0 / 114 / 7 | 0 / 114 / 7 | 16 / 130 / 8 | 0 / 114 / 7 | 0 / 114 / 7 |
| Nodes / connected | 4161 / 3270 | 4186 / 3282 | 4161 / 3270 | 7800 / 6434 | 4161 / 3270 | 4214 / 3295 |
| Listeners | 1465 | 1466 | 1465 | 1498 | 1465 | 1466 |
| Layouts / ms | 16 / 2.92 | 16 / 2.80 | 16 / 2.88 | 40 / 32.57 | 16 / 3.09 | 16 / 2.86 |
| JS heap MiB | 12.97 | 13.00 | 12.98 | 14.22 | 13.00 | 14.08 |
| RSS / peak MiB | 384.8 / 384.9 | 415.3 / 415.5 | 385.3 / 385.3 | 416.0 / 416.0 | 385.4 / 385.4 | 416.1 / 416.1 |
| CPU % of one core | 0.4610 | 0.4506 | 0.6504 | 0.5568 | 0.4240 | 0.3673 |
| FDs / goroutines | 147 / 138 | 147 / 137.8 | 148 / 137.5 | 147 / 136 | 144 / 133.5 | 144 / 133 |
| File operations | 13.5 | 13.5 | 19 | 19 | 13 | 12.5 |
| Physical read / write bytes | 0 / 9535488 | 0 / 9535488 | 0 / 0 | 0 / 16384 | 0 / 0 | 0 / 0 |
| Self probe ms | 0.155 | 0.257 | 0.276 | 0.161 | 0.231 | 0.163 |
| Full / host probe ms | — | — | 5.817 / 0.658 | 3.829 / 0.490 | — | — |

The real panel showed 144–152 process rows. Each UI open window had eight full and eight host-only requests, no overlap, no repeated history, a minimum start gap of 2000.6ms on the UI and exactly 16 sample draws. Paired medians for opening the UI over its own closed state were +0.703 MiB RSS, +0.114 CPU percentage points, +1.220 MiB JS heap, +29.7ms layout, +571.6ms style recalculation and +831ms browser task time over 32s. Base polling added 0.656 MiB and 0.149 CPU points. The backend ticket's separate daemon-only run reported +5.13 MiB and +0.104 points with full / host requests at 3.896 / 0.520ms. Its lighter workload lacked this seeded browser session.

Closed RSS deltas were −17.61, +66.95, −31.31 and +20.02 MiB (paired median +1.20 MiB). CPU and self latency also changed sign. Neither closed window issued Tasks requests or held a Tasks lease, pending frame or panel host.

Before first use, the UI added 25 CDP nodes, one listener and 0.028 MiB of JS heap. A separate DOM census found exactly one picker entry (12 connected nodes), three icon shadow nodes and 10 nodes unexposed by the DOM tools. The generic gallery preview added the same 13 connected nodes on both builds after visiting the picker. The first open loaded the 61,760-byte renderer and added another 10 unexposed nodes in the census. After release, the UI retained 1.078 MiB more JS heap than its own initial state.

A separate 16-cycle full reopen check kept 4,220 nodes and 1,466 listeners after every close, with no Tasks hosts or leases. No detached root contained Tasks elements in the three-cycle census. The last seven reopen cycles added about 10 KiB of heap per cycle with resource timing enabled, compared with about 1 KiB for picker visits alone.

A second 16-cycle comparison cleared resource timings, marks and measures in both frames before each GC. All post-clear counts were zero. From cycles 9 to 16 the open/close heap grew 79.1 KiB. Compiled code rose from 8,310,312 to 8,382,032 bytes (+70.0 KiB) while strong JS data fell from 5,396,384 to 5,395,648 bytes (−0.7 KiB). Picker-only data grew 32 bytes. The same DOM and listener counts held across all 16 closes. These two snapshots show no growth in retained Tasks data. They do not establish a ceiling for compiled code.

#### Review

Four independent read-only large reviewers covered `d842abdb2a881a448d1c217877b5244c6211dca9..90c03c54b84d855a4bac406f48e14a695f2ab701` on the implementation branch. Correctness, fit, test and performance recorded clean receipts. No Critical or Important findings or escalation requests. No repair round.

Minor follow-ups include sharing small DOM helpers, cleaning browser-test imports, citing the docking definitions in scenario row 134, reducing row moves after a sort change, and strengthening tests for heap trends, compact layout, import failures, refused close, width restoration and dismissal. The lead reserved any scenario renumbering for integration.
