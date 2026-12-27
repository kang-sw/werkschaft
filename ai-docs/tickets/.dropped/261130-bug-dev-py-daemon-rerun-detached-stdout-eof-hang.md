---
title: "dev.py 데몬 재기동 시 detached 데몬 stdout 파이프 상속으로 EOF 무한 대기"
dropped: 2026-12-26
---

# `scripts/dev.py rerun daemon --local` EOF hang from detached daemon stdout pipe inheritance

## Background

Running `python scripts/dev.py rerun daemon --local` (or restarting the
dashboard daemon via `ws-mcp daemon-start`) can hang waiting for pipe EOF after
spawning a detached successor daemon. When the caller captures stdout/stderr via
OS pipes, any pipe write-end inherited by the long-lived detached daemon (or a
grandchild it leaves open) keeps `communicate()` / pipe readers blocked until
the lifecycle timeout expires instead of returning once `daemon-start` completes.

## Context

- `scripts/dev.py` (`rerun_daemon` -> `restart_daemon` -> `run_daemon_start`)
  rebuilds `ws-mcp`, stages it, and spawns `ws-mcp daemon-start --replace --build-time <now>`
  to swap the running dashboard daemon.
- `agents-plugin/bin/ws-mcp-launcher.py` uses the same `subprocess.run(..., capture_output=True)`
  pattern when invoking `daemon-start`, so an inherited pipe write-end in a
  detached daemon affects both developer reload (`scripts/dev.py`) and
  launcher-driven starts/replacements when detached spawning bypasses `launchd`.
- Note: on macOS `SpawnDetached` tries `launchdSpawn` first
  (`agents-plugin-tool/internal/wsdashboard/spawn_launchd_darwin.go:23-86`,
  which sets `StandardOutPath` and `StandardErrorPath` to `/dev/null` at
  `spawn_launchd_darwin.go:83`), whereas fallback `startDetached`,
  `SpawnDetachedStrict`, and `PrepareDetachedSuccessor` spawn directly via
  `startDetachedWithPipes`.

## Root Cause

1. **Caller blocks on pipe EOF (`scripts/dev.py`):**
   - `run_daemon_start` (`scripts/dev.py:293-337`) invokes
     `[str(staged), "daemon-start", "--replace", "--build-time", str(build_time)]`
     (`scripts/dev.py:305`) through `subprocess.run(argv, env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=timeout, check=False)`
     (`scripts/dev.py:307-317`), with `timeout` set from `start_timeout = max(remaining, MIN_DAEMON_START_TIMEOUT_SECONDS)`
     (`scripts/dev.py:599`, 90.0–180.0s) and called at `scripts/dev.py:626`.
   - `capture_output=True` attaches OS pipes to `stdout` and `stderr`; Python's
     `subprocess.run` (`Popen.communicate()`) cannot return when `daemon-start`
     exits if any detached child/grandchild still holds a write-end of those
     pipes open, stalling until `timeout` expires.
   - `agents-plugin/bin/ws-mcp-launcher.py:1754-1762` has the same
     `subprocess.run(..., capture_output=True, ...)` wait on `daemon-start`.

2. **Detached daemon spawn paths and pipe/stdio handling (`agents-plugin-tool/`):**
   - `daemonStartWithEnsure` (`agents-plugin-tool/cmd/ws-mcp/proxy.go:561-655`)
     configures `spawn, prepare := dashboardStarters(ctx, dir, candidate, strict)`
     (`proxy.go:626`), sets `SpawnBeforeShutdown: true` (`proxy.go:634`),
     `PrepareSuccessor: prepare` (`proxy.go:636`), and `Log: os.Stderr`
     (`proxy.go:644`), and runs `wsdashboard.Ensure(ctx, opts)` (`proxy.go:646`).
   - `dashboardStarters` (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:764-785`)
     routes `spawn` to `wsdashboard.SpawnDetachedStrict` when `strict`
     (`dashboard.go:770-772`) or `wsdashboard.SpawnDetached` (`dashboard.go:773`),
     and `prepare` to `wsdashboard.PrepareDetachedSuccessor` (`dashboard.go:782`).
   - `wsdashboard.SpawnDetachedStrict` (`agents-plugin-tool/internal/wsdashboard/spawn.go:54-61`)
     calls `startDetachedWithPipes(exe, args, dir, nil, nil, true)` (`spawn.go:55`),
     and `startDetached` calls `startDetachedWithPipes(exe, args, dir, nil, nil, false)`
     (`spawn_unix.go:26-28`, `spawn_windows.go:26-28`).
   - `wsdashboard.PrepareDetachedSuccessor` (`agents-plugin-tool/internal/wsdashboard/spawn.go:66-114`)
     opens `input, admit := os.Pipe()` (`spawn.go:67`) and `ready, output := os.Pipe()`
     (`spawn.go:71`), appends `--desktop-preflight` (`spawn.go:79`), calls
     `startDetachedWithPipes(exe, args, dir, input, output, strict)` (`spawn.go:80`),
     and closes parent `input`/`output` (`spawn.go:81-82`); inside the child,
     `dashboardCommand` calls `wsdashboard.AwaitDesktopPreflight(os.Stdin, os.Stdout)`
     (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:224`) and keeps running as
     the daemon without rebinding stdio to null after preflight.
   - `startDetachedWithPipes` in `agents-plugin-tool/internal/wsdashboard/spawn_unix.go:13-24`
     and `agents-plugin-tool/internal/wsdashboard/spawn_windows.go:30-49` only sets
     `cmd.Stdin = stdin` (`spawn_unix.go:16-18`, `spawn_windows.go:34-36`) and
     `cmd.Stdout = stdout` (`spawn_unix.go:19-21`, `spawn_windows.go:37-39`) when
     non-nil, leaving `cmd.Stderr` unset (`nil`) and not explicitly isolating
     stdio/inherited handles to `os.DevNull` across all non-preflight detached
     spawns (`SpawnDetachedStrict`, `startDetached`) or post-preflight daemon
     execution.

## Constraints

- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/performance.md`: keep file/process touches minimal (Rule 6:
    avoid extra wrapper processes on daemon startup/reload; keep stdio isolation
    in-process via OS fd/handle redirection).
  - `ai-docs/manuals/ws-mcp.md`: preserve `daemon-start` JSON report contract on
    stdout, starter-lock handoff (`WS_MCP_LAUNCHER_START_LOCK_HELD`), and
    detached daemon ownership/breakaway semantics.
  - `ai-docs/manuals/shipped-surface-boundary.md`: keep shipped `ws-mcp` and
    `ws-mcp-launcher.py` fixes downstream-neutral with no repo-local assumptions
    (`scripts/dev.py` remains repo-local).
  - `ai-docs/manuals/release-compatibility.md`: maintain T0 compatibility — no
    wire, CLI flag, or `daemon-start` JSON report schema breaks for existing
    launchers or desktop callers.
- Preserve `--desktop-preflight` readiness/admission pipe handshake (`PrepareDetachedSuccessor`
  + `AwaitDesktopPreflight`) and Windows Electron breakaway-refusal reporting
  (`SpawnDetachedStrict` -> `startElectronDetachedWith` logging `WS_DAEMON_BREAKAWAY_DENIED=5`
  to `os.Stderr`).

## Acceptance Criteria

1. `python scripts/dev.py rerun daemon --local` (including when invoked under a
   pipe-capturing runner) completes `run_daemon_start` promptly after
   `daemon-start` emits its JSON report and exits, without blocking until the
   90–180s timeout waiting for pipe EOF from the detached daemon.
2. All detached daemon spawn paths (`SpawnDetached`, `SpawnDetachedStrict`,
   `PrepareDetachedSuccessor` post-preflight, `startDetachedWithPipes` on both
   Unix and Windows) guarantee the long-lived daemon process holds no inherited
   caller `stdout`/`stderr`/`stdin` pipes or extra pipe handles open.
3. Regression tests cover both the Go detached-spawn stdio/pipe EOF behavior
   (confirming a parent reading stdout/stderr pipes sees immediate EOF when the
   starter exits while the detached child stays alive) and `scripts/test_dev.py`
   (verifying `run_daemon_start` does not hang if an arbitrary grandchild leaves
   a stdout/stderr fd open).

## Phases

### Phase 1: Isolate detached daemon stdio/FD inheritance and harden `dev.py` `daemon-start` EOF handling

- **Intended behavior:**
  1. Reproduce `scripts/dev.py rerun daemon --local` under captured stdout/stderr
     and inspect open FDs/handles on `daemon-start` and the spawned daemon to
     pinpoint the exact retained pipe FD/handle on both cold start and
     `--replace` preflight paths.
  2. Ensure `startDetachedWithPipes` (`spawn_unix.go`, `spawn_windows.go`)
     explicitly binds nil `stdin`/`stdout`/`stderr` to `os.DevNull` (`NUL`) and
     prevents non-stdio pipe/FD inheritance into the detached daemon; after
     `AwaitDesktopPreflight` completes in `agents-plugin-tool/cmd/ws-mcp/dashboard.go:224`,
     rebind daemon stdio (`stdin`/`stdout`/`stderr`) to null so no preflight or
     starter pipe remains open in the long-lived daemon.
  3. Harden `run_daemon_start` in `scripts/dev.py` (and matching launcher
     handling in `ws-mcp-launcher.py` if applicable) so that once the
     `daemon-start` process exits (after draining available output / reading its
     report), it does not block indefinitely on an orphaned pipe handle.
- **Deferred scope:** Unrelated `dev.py` remote build (`w5090`) or health-window
  monitoring changes.
- **Verification boundary:**
  - Go unit/integration tests in `agents-plugin-tool/internal/wsdashboard` and
    `agents-plugin-tool/cmd/ws-mcp` (plus `GOOS=windows go vet ./...`).
  - `python3 -m unittest scripts/test_dev.py`.
  - Live verification of `scripts/dev.py rerun daemon --local` invoked with
    captured stdout/stderr pipes confirming prompt completion without EOF hang.


## Resolution (2026-12-26)

Owner decision (7681)=a (2026-12-26): refuted by code audit (detached daemon stdout/stderr already redirected in scripts/lib/launch.py:143,165,231).
