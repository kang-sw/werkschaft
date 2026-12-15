---
title: Electron 수동 Perfetto 트레이스 토글 및 다운로드 저장 도입
---

# Manual Electron Perfetto Trace Capture Toggle and Download Storage

## Background

Post-v0.55.9 diagnostics need one user-controlled artifact that explains work across the whole Electron process rather than only measurements observed inside one page. The current desktop shell already has isolated preload bridges, dashboard IPC channels, native bridge handlers, download-path allocation, capability advertisement, and visible native notifications that the implementation can extend.

The v1 outcome is a manual full-process Electron/Chromium Perfetto trace capture. It must produce one downloadable `.pftrace` artifact covering the main, renderer, compositor/GPU, and VSync threads, provide visible recording status feedback, and copy the saved path to the clipboard. Continuous ring-buffer tracing and an AI trace-summary helper are explicitly v2 scope.

## Verified Source Evidence

- `agents-plugin-tool/desktop/package.json:6-16` declares `electron/main.cjs` as the entry point and pins Electron `45.3.2`; `agents-plugin-tool/desktop/package-lock.json:1-12,74-90` repeats the lockfile version and Electron package pin.
- `agents-plugin-tool/desktop/electron/main.cjs:17-35` imports the Electron app, window, IPC, menu, clipboard, dialog, and session primitives and loads `main-policy.cjs`, `tray-menu.cjs`, and the preload path.
- `agents-plugin-tool/desktop/electron/main.cjs:600-640` dispatches menu actions, while `:791-808` installs native bridges and Downloads integration; `:854-861` installs menus and publishes shell capabilities.
- `agents-plugin-tool/desktop/electron/main.cjs:900-913` finalizes diagnostics, disposes bridges, and destroys menus during shutdown.
- `agents-plugin-tool/desktop/electron/preload.cjs:27-71` defines the frozen channel map; `:73-123` exposes the desktop bridge and currently maps `DUMP_COPY` through `ipcRenderer.invoke`.
- `agents-plugin-tool/desktop/electron/ipc-channels.cjs:1-15` owns the dashboard IPC names, including `DUMP_COPY: 'ws:dump:copy'`.
- `agents-plugin-tool/desktop/electron/native-bridges.cjs:70-100` validates and registers native handlers; `:247-250` validates a path and copies it with Electron's clipboard bridge; `:342-359` removes handlers/listeners in `dispose`.
- `agents-plugin-tool/desktop/electron/main-policy.cjs:12-16` defines the additive shell feature list, and `:24-35` enforces isolated, sandboxed, no-Node renderer preferences with preload as the bridge.
- `agents-plugin-tool/desktop/electron/downloads.cjs:1-10` documents the pinned-origin Downloads boundary; `:159-223` obtains the user's Downloads folder, reserves a sanitized non-overwriting path, announces completion, and disposes the listener.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-desktop-caps.js:1-45` provides legacy-compatible desktop capability detection and `:82-172` owns desktop-cap modal placement and titlebar command wiring.

The source inventory contains no existing `contentTracing` capture toggle or Perfetto export path; the cited bridge and download seams are the current integration points.

## Decisions

- `(4702)=b` (Owner confirmed): Prefer full-process Electron/Chromium `contentTracing` Perfetto `.pftrace` capture (covering main, renderer, compositor/GPU, and VSync threads in one artifact) over in-page JS PerformanceObserver only.
- `(4734)=a` (Owner confirmed): Ship v1 as a manual `Ctrl+F9` toggle plus a desktop Diagnostics menu item that saves the `.pftrace` file to the user's Downloads folder, copies the saved path to the clipboard, and gives visible recording-status feedback. Continuous ring-buffer tracing and an AI trace-summary helper are deferred to v2.
- `(4756)=ok` (Owner confirmed): Use a bounded Perfetto trace category preset, an auto-stop safety timeout/cap, a single-active-session mutex, and clean-shutdown discard. Rejected: unfiltered all-categories `disabled-by-default-*` tracing and unbounded recording.
- `(4757)=ok` (Owner confirmed): Use the existing desktop preload/policy/downloads/dump-copy infrastructure for the desktop IPC contract, Downloads filename convention, clipboard path copy, and visible recording indicator/menu wiring. Rejected: bespoke file pickers and separate background services.
- `(4758)=ok` (Owner confirmed): Place this ticket at `todo/261215-feat-electron-perfetto-trace-capture-toggle.md`, retain the pure-T0 compatibility and stop-and-re-grade rule, keep post-v0.55.9 backlog ordering and host-neutral verification, and defer continuous ring-buffer tracing and AI trace summary to v2.
- Compatibility verdict: pure T0. The intended change is additive and desktop-local: older shells continue to ignore an unknown optional capability/bridge and retain existing behavior, while no daemon/MCP/store/config schema is changed. If implementation requires any cross-version wire, store, or config-schema break, stop implementation and re-grade compatibility before proceeding.

## Constraints

- The `agents-plugin-tool/` path is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- The `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`: name the file/blob storage behavior, keep capture bounded, avoid redundant hot-path file touches, and measure file/latency cost where the implementation changes it.
- Desktop and any new Go/support tests under `agents-plugin-tool/` follow `ai-docs/manuals/testing.md`; Go correctness waits use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`, with the ratchet and Windows static guards.
- The dashboard asset path is governed by `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`; preserve classic-script boundaries, canonical UI tokens, live-source workflow, and generated-asset parity when applicable.
- The internal dashboard asset also falls under `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- Unified wait criteria are mandatory: no fixed `page.waitForTimeout` sleeps, no per-test timeout literals, and condition-based waits only in JS/TS/Playwright; Go tests use the shared `wstestutil.Wait*` primitives, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
- Follow the fast-verification-first FE policy `(3807)=a`: use the frontend build/verify, generated-asset parity, static frontend contract gate, focused desktop tests, and a live visual check when UI-visible.
- Before heavy verification, inspect the local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md`. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.

## Phases

### Phase 1: Bounded manual trace capture and diagnostics wiring

Implement the bounded `contentTracing` capture module and its main-process lifecycle, preload/IPC contract, `Ctrl+F9` shortcut, Diagnostics menu action, Downloads save, clipboard path copy, and visible recording status. Wire the dashboard desktop capability/menu/indicator surface through the existing desktop capability and bridge conventions. Keep continuous ring-buffer tracing and AI trace summarization out of this phase.

Add focused Electron main-process contract tests for category/session lifecycle, save and clipboard behavior, policy/IPC validation, status transitions, and clean shutdown. Add a browser-mode no-op/unsupported-capability guard so a plain browser or older shell keeps the existing behavior. Use condition-based waits only and keep all new tests independently runnable.

Verification must include the focused desktop test file/filter, frontend build and `npm run --prefix agents-plugin-tool/frontend verify`, generated-asset parity when generated assets are touched, the `internal/frontendcontract` static gate, applicable focused Go tests, and a live visual check of the Diagnostics menu/status feedback. Record any pre-existing failures separately from regressions.
