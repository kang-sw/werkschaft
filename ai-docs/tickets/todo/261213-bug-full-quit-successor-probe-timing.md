---
title: 완전종료 후속 데몬 보고서 (2145) 프로브 창·런처 재연결 타이밍 불일치 수정
related:
  261122-feat-werkschaft-tray-notifications-full-quit: follow-up from Phase 4 macOS packaged verification (Decision (2145))
---

# Fix Full-Quit Successor Daemon Report Timing vs Launcher Recovery

## Background

During packaged macOS Phase 4 verification of `261122-feat-werkschaft-tray-notifications-full-quit`, an observed launcher-recovered successor daemon started **22.6 s** after `POST /shutdown/all`, so the Electron shell's single post-shutdown successor probe never detected or reported it.

Source evidence (verified on `develop @ c2e266ef0d`):

- **Electron shell single delayed probe:**
  - `agents-plugin-tool/desktop/electron/close.cjs` defines `SUCCESSOR_DELAY_MS = 1500`; `createExitController.fullQuit()` waits once and calls `runtime.successor()` once before showing `successorMessage()` via `inform('info', 'Full quit', ...)`.
  - `agents-plugin-tool/desktop/electron/runtime-manager.cjs` (`RuntimeManager.fullStop()`) independently waits up to 20 s for shutdown, then applies the same 1.5 s grace and probes once (`main.cjs` wires it into `close.cjs`).
- **Launcher recovery cadence:**
  - `agents-plugin-wsflow/bin/ws-mcp-launcher.py` uses `3 s` reconnect polling, `20 s` successor swap grace, `75 s` request retry budget, and `180 s` successor lock wait (`wait_daemon_connection()` and `McpProxy.recover()`).
  - Tool-side replacement (`agents-plugin-tool/internal/wsdashboard/ensure.go`, `daemon.go`) uses 50 ms polling with a 180 s successor lock wait; holder shutdown (`agents-plugin-tool/internal/wsholder/manager.go`) has a 20 s stop budget.
- **Test coverage gap:**
  - `agents-plugin-tool/desktop/test/close.test.cjs` only checks an immediately returned successor and the single 1.5 s delay; `daemon-endpoint.test.cjs` and `runtime-manager.test.cjs` only verify `successor: null`. No Electron test exercises a successor appearing after +1.5 s.

Because launcher recovery sleeps at least 3 s and may stay in a 20 s swap grace window, a single +1.5 s probe structurally misses launcher-recovered successors.

## Constraints

- Preserve Decision `(2145)` from `261122-feat-werkschaft-tray-notifications-full-quit`: **"No launcher change."** Launcher recovery cadence must not be altered unless the owner explicitly reopens `(2145)`.
- Keep routine no-holder / no-external-client Full Quit responsive; do not introduce an unconditional long hang on ordinary quits unless explicitly chosen in `## Open Decision Queue`.
- Compatibility tier: **T0** (desktop Electron shell exit/reporting behavior only; no MCP wire, store, or `/shutdown/all` contract change).

## Open Decision Queue

Last ID: (3731)

- (3731) [open] [policy] Post-full-quit successor observation window and exit-latency UX
  - Context: Launcher recovery reconnects after >=3 s and up to ~20–25 s (observed +22.6 s), whereas making every ordinary no-client Full Quit block for ~25 s would feel sluggish.
  - Options:
    - a: Poll repeatedly within a bounded window (~25 s) only when external MCP/launcher clients were detected at shutdown; keep the short probe when no external clients were present.
    - b: Poll repeatedly up to a fixed bounded window (~25 s) on every Full Quit (exiting early as soon as a successor is observed, showing brief exit progress if delayed).
    - c: Close/hide the window immediately and keep a lightweight background watcher up to ~25 s that fires an OS notification or dialog only if a successor daemon appears, then exits.
  - Recommendation: a — catches launcher-recovered successors reliably while keeping ordinary no-external-client Full Quits fast.

## Phases

### Phase 1: Align Electron Full-Quit Successor Probe With Launcher Recovery Timing

Replace the single +1.5 s successor probe in the Electron full-quit path (`close.cjs` / `runtime-manager.cjs`) with the owner-settled bounded observation strategy from `(3731)` so launcher-recovered successors appearing after >=3 s (including across the 20 s swap grace) are detected and reported per Decision `(2145)` without changing `ws-mcp-launcher.py`.

Verification boundary:
- Unit tests in `agents-plugin-tool/desktop/test/close.test.cjs` and `runtime-manager.test.cjs` covering a successor appearing after +1.5 s (e.g., delayed beyond 3 s and within the settled window) as well as no-successor clean exit.
- Packaged or real Electron verification confirming the successor report fires when an isolated launcher client recovers a daemon after Full Quit.
