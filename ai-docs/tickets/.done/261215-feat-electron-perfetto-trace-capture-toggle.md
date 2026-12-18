---
title: Electron 수동 Perfetto 트레이스 토글 및 다운로드 저장 도입
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5c3b1d2972eccd63
sage-review-completeness-reviewed: 5c3b1d2972eccd63
completed: 2026-12-16
---

# Manual Electron Perfetto Trace Capture Toggle and Download Storage

## Background

Post-v0.55.9 diagnostics need one user-controlled artifact that explains work across the whole Electron process rather than only measurements observed inside one page. The current desktop shell already has isolated preload bridges, dashboard IPC channels, native bridge handlers, download-path allocation, capability advertisement, and visible native notifications that the implementation can extend.

The v1 outcome is a manual full-process Electron/Chromium Perfetto trace capture. It must produce one downloadable `.pftrace` artifact covering the main, renderer, compositor/GPU, and VSync threads, provide visible recording status feedback, and copy the saved path to the clipboard. While manually enabled, capture keeps the most recent events in a rolling 64 MiB buffer. AI trace summary remains v2 scope.

## Verified Source Evidence

- `agents-plugin-tool/desktop/package.json:6-16` declares `electron/main.cjs` as the entry point and pins Electron `45.3.2`; `agents-plugin-tool/desktop/package-lock.json:1-12,74-90` repeats the lockfile version and Electron package pin.
- `agents-plugin-tool/desktop/electron/main.cjs#L17-L36` imports the Electron app, window, IPC, menu, clipboard, dialog, and session primitives and loads `main-policy.cjs`, `tray-menu.cjs`, and the preload path.
- `agents-plugin-tool/desktop/electron/main.cjs#L624-L675` dispatches menu actions, while `main.cjs#L813-L831` installs native bridges and Downloads integration; `main.cjs#L876-L883` installs menus and builds shell capabilities.
- `agents-plugin-tool/desktop/electron/main.cjs#L921-L937` finalizes diagnostics, disposes bridges, and destroys menus during shutdown.
- `agents-plugin-tool/desktop/electron/preload.cjs#L29-L71` defines the frozen channel map; `preload.cjs#L108-L123` builds the desktop bridge and currently maps `DUMP_COPY` through `ipcRenderer.invoke`.
- `agents-plugin-tool/desktop/electron/ipc-channels.cjs:1-15` owns the dashboard IPC names, including `DUMP_COPY: 'ws:dump:copy'`.
- `agents-plugin-tool/desktop/electron/native-bridges.cjs#L68-L105` validates and registers native handlers; `native-bridges.cjs#L247-L250` validates a path and copies it with Electron's clipboard bridge; `native-bridges.cjs#L342-L361` removes handlers/listeners in `dispose`.
- `agents-plugin-tool/desktop/electron/main-policy.cjs#L12-L16` defines the additive shell feature list, and `main-policy.cjs#L27-L44` enforces isolated, sandboxed, no-Node renderer preferences with preload as the bridge.
- `agents-plugin-tool/desktop/electron/downloads.cjs:1-10` documents the pinned-origin Downloads boundary; `:159-223` obtains the user's Downloads folder, reserves a sanitized non-overwriting path, announces completion, and disposes the listener.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-desktop-caps.js#L1-L77` provides legacy-compatible desktop capability detection and `dashboard-desktop-caps.js#L80-L180` owns desktop-cap modal placement and titlebar command wiring.

The desktop and dashboard asset trees contain no existing `contentTracing` capture toggle or Perfetto export path (empty search: rg -n "contentTracing|Perfetto|pftrace" agents-plugin-tool/desktop agents-plugin-tool/internal/wsdashboard/assets); the cited bridge and download seams are the current integration points.

- [Electron 45.3.2 tracing source](https://github.com/electron/electron/blob/v45.3.2/shell/browser/api/electron_api_content_tracing.cc#L237-L256) selects Perfetto protobuf and can resolve a start request while tracing is already active. [TraceConfig](https://www.electronjs.org/docs/latest/api/structures/trace-config) defines a recording buffer limit distinct from the final file size.

## Decisions

- `(4702)=b` (Owner confirmed): Prefer full-process Electron/Chromium `contentTracing` Perfetto `.pftrace` capture (covering main, renderer, compositor/GPU, and VSync threads in one artifact) over in-page JS PerformanceObserver only.
- `(4734)=a` (Owner confirmed): Ship v1 as a manual `Ctrl+F9` toggle plus a desktop Diagnostics menu item that saves the `.pftrace` file to the user's Downloads folder, copies the saved path to the clipboard, and gives visible recording-status feedback.
- `(4756)=ok` (Owner confirmed): Use a bounded Perfetto trace category preset, a single-active-session mutex, and clean-shutdown discard. Rejected: unfiltered all-categories `disabled-by-default-*` tracing and unbounded memory use.
- `(4757)=ok` (Owner confirmed): Use the existing desktop preload/policy/downloads/dump-copy infrastructure for the desktop IPC contract, Downloads filename convention, clipboard path copy, and visible recording indicator/menu wiring. Rejected: bespoke file pickers and separate background services.
- `(4758)=ok` (Owner confirmed): Retain the pure-T0 compatibility and stop-and-re-grade rule, keep post-v0.55.9 backlog ordering and host-neutral verification, and defer AI trace summary to v2.
- Compatibility verdict: pure T0. The intended change is additive and desktop-local: older shells continue to ignore an unknown optional capability/bridge and retain existing behavior, while no daemon/MCP/store/config schema is changed. If implementation requires any cross-version wire, store, or config-schema break, stop implementation and re-grade compatibility before proceeding.

- Owner confirmed ready promotion on 2026-12-16. The lead manages release queue priority separately. This feature has no compaction dependency.
- (4970) Owner correction supersedes the ring-buffer deferral in (4734)/(4758) and auto-stop in (4756). Use `record-continuously` with a 64 MiB rolling trace buffer only from manual start until the next toggle. Save at most 96 MiB on explicit stop. Discard an active recording on normal exit. Rejected: auto-stop after 30 seconds or on buffer saturation, and the larger 128/192 MiB limits.
- (4971) Use an explicit all-process category allowlist starting with `toplevel`, `blink`, `renderer.scheduler`, `cc`, `gpu`, `viz` and `benchmark`. Validate and refine against available categories and a real capture to cover scheduling and frame delivery within the bounded preset. Rejected: filtering to a renderer PID, which loses the other required processes.

- (4972) Verify export after a real buffer wrap. Rejected: a short recording alone, which cannot demonstrate retained thread metadata or size after rotation.
- (4973) Invalidate pending publication and clipboard callbacks on exit and clean up private capture leftovers at exit or next startup. Rejected: relying on asynchronous cleanup after synchronous `quitNow()` exits.
- (4974) Route the shortcut once per keypress and ignore auto-repeat. Rejected: parallel menu accelerator and input handling, which can toggle twice (see 597f56668).
- (4975) Keep native status visible independently of dashboard health and meeting recording. Rejected: a dashboard-only indicator that disappears on recovery pages.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- The `agents-plugin-tool/` path is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- The `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`: name the file/blob storage behavior, keep capture bounded, avoid redundant hot-path file touches, and measure file/latency cost where the implementation changes it.
- Desktop and any new Go/support tests under `agents-plugin-tool/` follow `ai-docs/manuals/testing.md`; Go correctness waits use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`, with the ratchet and Windows static guards.
- The dashboard asset path is governed by `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`; preserve classic-script boundaries, canonical UI tokens, live-source workflow, and generated-asset parity when applicable.
- The internal dashboard asset also falls under `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- Unified wait criteria are mandatory: no fixed `page.waitForTimeout` sleeps, no per-test timeout literals, and condition-based waits only in JS/TS/Playwright; Go tests use the shared `wstestutil.Wait*` primitives, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
- Follow the fast-verification-first FE policy `(3807)=a`: use the frontend build/verify, generated-asset parity, static frontend contract gate, focused desktop tests, and a live visual check when UI-visible.
- Before heavy verification, inspect the local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md`. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.

## Prior Decisions

- 261215-feat-frontend-whitescreen-crash-detection-and-recovery (2026-12-15, commit): "Phase 1 of 261215-feat-frontend-whitescreen-crash-detection-and-recovery keeps a healthy daemon pinned." — bearing: constrains
- c0d309988e (2026-12-04, commit): "The owner requested a Frontend Dump UX hotfix with reliable clipboard access from unfocused Electron frames." — bearing: supports
- dceacb0edf (2026-11-29, commit): "Node 25.9 rejects `node --test test/`; npm test uses globs: 399 pass / 0 fail / 1 skip (Playwright half of daemon-notice)." — bearing: constrains
- e17c28b484 (2026-11-29, commit): "Only speech and runtime-update are routed through caps; browser/capture/drag/notify/update callers keep their global checks to avoid growing dashboard-stream.js (>40 KiB, no net growth allowed)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 spans desktop/electron/main.cjs, preload.cjs, ipc-channels.cjs, main-policy.cjs, downloads.cjs and internal/wsdashboard/assets/dashboard-desktop-caps.js under agents-plugin-tool/ |
| scope.surface | cross-module | Main-process capture lifecycle crosses the isolated preload IPC bridge and dashboard capability/status UI |
| scope.new_public_symbol | yes | Phase 1 requires a new optional desktop capture bridge/capability; exact identifier remains unspecified |
| scope.new_type_contract | yes | Phase 1 requires a capture-toggle and recording-status IPC contract; payload signatures remain unspecified |
| scope.test_surface | unknown | Focused desktop test file/filter is required but unnamed; desktop/test/main.test.cjs, preload.test.cjs and downloads.test.cjs exist; new-file versus extension is unspecified |
| complexity.reuse_points | confirmed | installNativeBridges sender gate and DUMP_COPY; downloads.cjs sanitize, uniquePath and Reservations; main-policy.cjs buildCaps; WsDesktopCaps.has |
| complexity.side_effect_risk | high | Process-wide tracing consumes memory and disk and must stop or discard safely during shutdown |
| risk.correctness | high | Concurrent toggles, buffer rotation, save failure and shutdown must settle one bounded capture exactly once |
| risk.fit | moderate | Capture lifecycle must integrate with existing menu, notification, Downloads reservation and preload ownership |
| risk.test | high | Node mocks cannot establish actual Chromium trace encoding or main, renderer, GPU and VSync coverage |
| risk.security_or_contract | high | New isolated IPC can initiate process-wide diagnostic capture and filesystem writes and must retain sender validation and optional-capability compatibility |

## Phases

### Phase 1: Bounded manual trace capture and diagnostics wiring

Implement the bounded `contentTracing` capture module and its main-process lifecycle, preload/IPC contract, `Ctrl+F9` shortcut, Diagnostics menu action, Downloads save, clipboard path copy, and visible recording status. Wire the dashboard desktop capability/menu/indicator surface through the existing desktop capability and bridge conventions. Keep automatic startup and AI trace summarization out of this phase.

Configure a 65,536 KiB rolling buffer. Neither elapsed time nor filling the buffer stops recording. On explicit stop, finalize to a private temporary file, check the actual byte count before publishing to a non-overwriting Downloads path, and copy only the successfully saved path. Reject output above 96 MiB without truncating it, clean up temporary files and reservations, and surface the failure. Exit during active recording must leave no saved artifact or clipboard change.

Verify the recording remains active across simulated timeout and buffer saturation, that a second toggle saves once, and that normal exit discards. Test the exact 96 MiB boundary and one byte over it.

Add focused Electron main-process contract tests for category/session lifecycle, save and clipboard behavior, policy/IPC validation, status transitions, and clean shutdown. Test a plain browser, an older shell without the feature or method, and an older dashboard with the new shell. Verify unchanged behavior and no unsupported calls. Use condition-based waits only and keep all new tests independently runnable.

Test exit during pending stop and publication, including suppression of late publication and clipboard work and cleanup of abandoned private files. Verify one toggle per physical press across the dashboard, title strip and native browser cards. Verify native status with a legacy dashboard and on recovery pages while preserving the meeting indicator.

Capture a real trace during dashboard interaction through at least one 64 MiB buffer wrap and open it locally in Perfetto or Trace Processor. Record evidence of rotation, the artifact size (at most 96 MiB) and evidence of main, renderer, compositor/GPU and VSync activity in that same capture. A filename or mocked API success alone cannot establish coverage. Record the final preset and cite the capability producer and consumer guards in the T0 verification.

Verification must include the focused desktop test file/filter, frontend build and `npm run --prefix agents-plugin-tool/frontend verify`, generated-asset parity when generated assets are touched, the `internal/frontendcontract` static gate, applicable focused Go tests, and a live visual check of the Diagnostics menu/status feedback. Record any pre-existing failures separately from regressions.

### Result (46419a557b) - 2026-12-16

- Added a manual, process-wide Perfetto recording via Ctrl+F9, Diagnostics and the dashboard gear menu. Native status remains visible on recovery pages and independent of meeting status. No startup recording or AI summary. The controller serializes toggles, discards on shutdown and checks a private file before publishing a non-overwriting Downloads link and copying its path. Empty files and files over 96 MiB fail without truncation. Filesystems without hard links fail closed.
- T0 verified under `agents-plugin-tool/`. The new shell advertises `trace-capture.v1` only with a controller and bridge (`desktop/electron/main.cjs:882-888,942`, `main-policy.cjs:68-76`). Preload exposes the optional API at `preload.cjs:178-187`. The dashboard requires both the explicit capability and all three methods (`internal/wsdashboard/assets/dashboard-desktop-caps.js:62-67`, `dashboard-frontend-dump.js:98-106`). Browsers and earlier shells make no unsupported calls. Earlier dashboards ignore the addition and native controls remain available. No daemon, schema or stored-data changes.
- Windows Electron 45.3.2, isolated dashboard interaction with branch assets, native menu and pinned preload, clipboard sink substituted. Confirmed Diagnostics start/stop, native recording title, rendered gear label and shortcut, red REC and return to idle. Chromium's `record_mode: 'record-continuously'` retained activity past saturation. Trace Processor 59.1 opened the 79,024,268-byte file. Buffer 0 held 67,108,864 bytes with 72,294,400 written and 5,185,536 overwritten in 1,266 chunks. All seven preset categories appeared in this trace (`toplevel`, `blink`, `renderer.scheduler`, `cc`, `gpu`, `viz`, `benchmark`). Slice counts included CrBrowserMain 5,719, CrRendererMain 1,004,979, Compositor 69,334, VizCompositorThread 41,644, CrGpuMain 39,770 and GpuVSyncThread 1,866, with 933 WinVSyncProvider events.
- Type 5 file blob, direct Chromium write with no JS body read. Observed Node filesystem operations and wall time were 3 at start (6 ms), zero while recording, 10 at stop (8,455 ms including native finalization).
- Focused `node --test` desktop trace*, main, crash recovery, downloads, native bridges, preload, tray, chrome, strip, cards, meeting and sibling shortcuts plus dashboard frontend-dump, desktop-caps and frontend-companion-brain-phase passed 269/269. Covered exact 96 MiB and +1 byte, races, discard, compatibility and status. Corrected a pre-existing missing streamInputReconnect test fixture dependency reproduced at the base.
- `node agents-plugin-tool/frontend/build.mjs --install` built 82 bundles. `npm run --prefix agents-plugin-tool/frontend verify` passed typecheck, 4,267 tests and static contracts, with 3 optional Playwright skips (alerts, agent overview, remote chat). Final runs had zero warnings. An earlier Windows verification stopped after the typecheck banner without a summary. The complete remote run superseded it. Earlier dependency install emitted four npm warning lines about esbuild scripts. Asset generation and parity check, i18n checks, `go test ./internal/frontendcontract/...`, focused wsdashboard titlebar and asset assembly tests and `git diff --check` passed. Broad browser suites omitted per fast-verification policy.
- Independent full review of `2f58321399..46419a557b` covered all 36 files. Correctness and performance were clean. Fit noted six optional style and organization refinements. Test noted two minor limits. Repeated status reads alone do not simulate saturation, so the wrap evidence comes from the Chromium capture above. The browser-card integration test calls the input hook directly, leaving real card creation wiring to source review. No Critical or Important findings or repairs.
