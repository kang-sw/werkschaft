---
title: "로컬 ws/exec.shell·exec.run 선택적 timeout_sec 지원"
---

# Support optional timeout_sec for local exec.shell and exec.run

## Background

Commit `cd0554f52d` introduced a remote-only `profile` guard for `timeout_sec`. Two consecutive dogfood workers then hit `timeout_sec requires profile` while invoking local commands, so local callers cannot currently bound runaway `exec.shell` or `exec.run` jobs even though the tools expose the optional argument.

Current code evidence bounds the design work:

- `agents-plugin-tool/internal/mcp/server_exec_hosted.go` rejects `lane` and `timeout_sec` whenever `profile` is absent, while preserving the profiled path.
- `agents-plugin-tool/internal/execjob/hosted.go` defines the hosted row/launch state; `HostedLaunch` has no deadline field to carry a local timeout.
- `agents-plugin-tool/internal/execjob/hosted_launch.go` uses `HostedLaunch.Window` for synchronous waiting and converts a still-running job to async at window expiry, but has no full-lifetime timeout path.
- Existing whole-tree cancellation primitives are in `agents-plugin-tool/internal/execjob/tree.go`, `process_unix.go`, and `process_windows.go`.
- The public and generated surfaces that must remain aligned are `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, `agents-plugin-tool/internal/mcp/tools_generated.go`, and `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`.

## Decisions

- `(3732)=a`: Support optional `timeout_sec` on local `ws/exec.shell` and `ws/exec.run` calls, lifting the remote-only `profile` guard introduced in `cd0554f52d` while preserving remote `profile` and `exec.locked` semantics. Rejected: keeping remote-only with clearer wording, because two consecutive dogfood workers hit `timeout_sec requires profile` on local commands.
- `(3733)=a`: Author and settle the design in `todo/` now; defer `ready/` promotion and implementation until `261212-feat-exec-hud-incremental-updates` and `261212-feat-ws-mcp-dashboard-two-process-consolidation` merge into `develop` to avoid hot-area conflicts under `agents-plugin-tool/internal/execjob/`.
- `(3734)=ok`: Enforce local `timeout_sec` for the full job lifetime from spawn through completion, including after `HostedLaunch.Window` converts a still-running response to async and while `stdin_open: true` remains active. Rejected: synchronous-window-only expiry, because callers use the timeout to bound the job regardless of whether the initial response is synchronous or asynchronous.
- `(3735)=ok`: Persist optional `deadline_at` in `HostedJobRow` so local deadlines survive daemon hot-reload while holders remain active; enforce expiry with `KillTree` and a race-safe terminal transition; and expose an explicit timeout status/reason through `exec.tail`, `exec.list`, and async completion notifications. Rejected: in-memory-only daemon timers, which lose deadlines on reload, and generic killed exits, which provide no timeout reason.
- `(3736)=b` + `(3737)=a`: Remove the artificial upper bound on `timeout_sec` for both local and remote `profile` `exec.shell`/`exec.run`. Validate only `timeout_sec >= 0` plus Go `time.Duration` (`int64` nanoseconds) overflow protection; `0` or omission disables the deadline. Remove cap numbers from `toolsot/02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json`; keep `exec.locked`'s separate `0..604800` contract unchanged; update `wslockremote.ValidateProbeTimeoutSec` and remote probe validation; and classify the cross-version impact as T1 patch-allowed under `ai-docs/manuals/release-compatibility.md`. Rejected: retaining `3600` or `86400` upper bounds when `0` already permits unlimited runtime.

## Constraints

- Follow the Implementation Conventions in `AGENTS.md`: `ai-docs/manuals/shipped-surface-boundary.md` applies to `agents-plugin-tool/`; `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` apply to `agents-plugin-tool/internal/`; and `ai-docs/manuals/ws-mcp.md` applies to `agents-plugin-tool/internal/mcp/`.
- Keep this ticket in `todo/` and defer `ready/` promotion and implementation until `261212-feat-exec-hud-incremental-updates` and `261212-feat-ws-mcp-dashboard-two-process-consolidation` merge into `develop`; do not add those unmerged stems to frontmatter prerequisite fields.
- Local `timeout_sec` covers the full job lifetime, including async conversion at `HostedLaunch.Window` expiry and `stdin_open: true`; persist optional `deadline_at` in `HostedJobRow`, expire with `KillTree` through a race-safe terminal transition, and report an explicit timeout status/reason in `exec.tail`, `exec.list`, and async completion notifications.
- For both local and remote `profile` `exec.shell`/`exec.run`, accept only `timeout_sec >= 0` plus Go `time.Duration` (`int64` nanoseconds) overflow protection; `0` or omission means disabled/unlimited. Remove artificial cap numbers from `toolsot/02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json`, and update `wslockremote.ValidateProbeTimeoutSec` plus remote probe validation. Keep `exec.locked`'s independent `0..604800` contract unchanged.
- Treat the cross-version effect as T1 patch-allowed: an old daemon ignores optional `deadline_at` in `HostedJobRow` and rejects local `timeout_sec` with the prior profile error; an un-upgraded remote host may retain its prior `3600`-second cap until upgraded; and the change must not corrupt stored data.
- The implementation and verification must cover Unix and Windows process-tree behavior, race-sensitive expiry/terminal transitions, overflow and unlimited cases, and synchronized schema/generated/golden surfaces.

## Phases

### Phase 1: Support optional timeout_sec for local exec.shell and exec.run

Goal: specify the implementation slice that accepts optional local `timeout_sec` for `exec.shell` and `exec.run`, removes the artificial cap from local and remote `profile` calls with duration-overflow protection, and leaves `exec.locked`'s separate contract unchanged.

Use code-search pointers in `server_exec_hosted.go`, `execjob/hosted.go`, `execjob/hosted_launch.go`, `execjob/tree.go`, `execjob/process_unix.go`, `execjob/process_windows.go`, and the remote probe validation path including `wslockremote.ValidateProbeTimeoutSec`; update and verify `02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json` together without advertising an upper cap for `timeout_sec`. The implementation must carry a full-lifetime local deadline through async Window conversion and `stdin_open: true`, persist optional `deadline_at` in `HostedJobRow`, use race-safe `KillTree` expiry, and surface explicit timeout status/reason in tail, list, and async completion responses. The verification boundary is Unix and Windows process-tree coverage, race-focused expiry and terminal-transition tests, Go duration overflow and zero/omitted-unlimited cases, remote probe validation, and schema/generated/golden checks; compatibility is T1 patch-allowed as settled above.
