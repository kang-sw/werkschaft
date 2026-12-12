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

## Open Decision Queue

Last ID: `(3736)`

- `(3734) [open] [technical] Full-lifetime local job deadline across async Window conversion and stdin_open: true` — Enforce `timeout_sec` across the entire local job lifetime from spawn through completion, even after `HostedLaunch.Window` converts the response to async and when `stdin_open: true`, over synchronous-window-only expiry, because callers specify `timeout_sec` to bound runaway jobs regardless of sync/async return.
- `(3735) [open] [technical] Persisted optional deadline_at in HostedJobRow + KillTree race-safe expiry + explicit timeout reason` — Persist an optional `deadline_at` field on `HostedJobRow` so local deadlines survive daemon hot-reload under holders, trigger `KillTree` with a race-safe terminal transition on expiry, and surface an explicit timeout status/reason in `exec.tail`, `exec.list`, and async completion notices, over in-memory-only daemon timers that lose deadlines on reload or generic killed exits with no timeout reason.
- `(3736) [open] [announced] Range 0..3600 (0/omitted disables), exec.locked untouched, and T1 compatibility classification` — Cite the existing `timeout_sec` schema (`0..3600`, `0` disables) in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, keep `exec.locked` (`0..604800`) and remote `profile` timeout semantics unchanged, and classify cross-version impact as T1 patch-allowed per `ai-docs/manuals/release-compatibility.md` (new daemon enforces local `timeout_sec`; old daemon ignores optional `deadline_at` in `HostedJobRow` and rejects local `timeout_sec` with the prior profile refusal; no store corruption).

## Constraints

- Follow the Implementation Conventions in `AGENTS.md`: `ai-docs/manuals/shipped-surface-boundary.md` applies to `agents-plugin-tool/`; `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` apply to `agents-plugin-tool/internal/`; and `ai-docs/manuals/ws-mcp.md` applies to `agents-plugin-tool/internal/mcp/`.
- Keep this ticket in `todo/` and defer `ready/` promotion and implementation until `261212-feat-exec-hud-incremental-updates` and `261212-feat-ws-mcp-dashboard-two-process-consolidation` merge into `develop`; do not add those unmerged stems to frontmatter prerequisite fields.
- The open queue governs the pending timeout mechanics and compatibility classification. Preserve T1 guardrails while they remain open: do not alter `exec.locked` or remote `profile` semantics, and do not introduce store corruption or an unrecoverable cross-version write.
- The implementation and verification must cover Unix and Windows process-tree behavior, race-sensitive expiry/terminal transitions, and synchronized schema, generated, and golden surfaces.

## Phases

### Phase 1: Support optional timeout_sec for local exec.shell and exec.run

Goal: specify the smallest implementation slice that accepts optional local `timeout_sec` for `exec.shell` and `exec.run` while retaining current remote `profile` behavior and leaving `exec.locked` unchanged.

Use code-search pointers in `server_exec_hosted.go`, `execjob/hosted.go`, `execjob/hosted_launch.go`, `execjob/tree.go`, `execjob/process_unix.go`, and `execjob/process_windows.go`; update and verify `02_execution.d.ts`, `tools_generated.go`, and `testdata/tools_golden.json` together. The verification boundary is Unix and Windows coverage, race-focused tests for expiry and terminal transition, and schema/generated/golden checks. Queue items `(3734)`–`(3736)` govern the final lifetime, persistence, timeout-reporting, range, and compatibility mechanics once confirmed; this phase does not settle them.
