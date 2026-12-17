---
title: "ws-mcp 상주 프로세스 3개 예산 및 조건부 예외 문서화 ((5513)=a)"
related:
  261217-epic-consolidate-adapter-shards-into-core-holder: follow-up retires current standalone shard holders and adds static/runtime guard tests
---

# Codify the three-process ws-mcp steady-state budget and conditional exceptions

## Background

Owner decision `(5513)=a` (2026-12-17, whiteboard topic `ws-mcp-process-census`) fixes the steady-state resident `ws-mcp` process budget at **max 3 per owner/cache root**: daemon (1) + Core holder (1) + PTY holder (1); no additional shard holder processes. Existing docs describe the three-process inventory (`ai-docs/manuals/ws-mcp.md:2348-2352`) but do not state it as an enforced budget with an explicit closed exception list, and `ai-docs/manuals/performance.md` Rule 6 only says to spawn a process when no in-process route exists (`ai-docs/manuals/performance.md:49-50`).

Current source facts (against HEAD `ea36b3b04a`):

- Standalone adapter shard holders are transitional: `kind=shard`/`gs-` holders start adapter shard factories (`agents-plugin-tool/cmd/ws-mcp/holder.go:26-34,148-155`) launched through `ShardManagerFor` (`agents-plugin-tool/internal/holderhub/shards.go:420-431`; `agents-plugin-tool/internal/wsholdergo/ensure.go:395-411`) into `<dashboard dir>/live/holders-go/shards` (`agents-plugin-tool/internal/wsholdergo/discovery.go:193-211`; `agents-plugin-tool/cmd/ws-mcp/dashboard.go:1029-1034`). They are retired by `261217-epic-consolidate-adapter-shards-into-core-holder`.
- `lock-supervisor` has a dispatch entry (`agents-plugin-tool/cmd/ws-mcp/main.go:44-49` -> `agents-plugin-tool/internal/wslock/supervisor.go:126-176`) but no non-test production spawn caller; hosted/CLI locks use in-process anchors (`agents-plugin-tool/cmd/ws-mcp/lock.go:491`; `agents-plugin-tool/cmd/ws-mcp/holder_lock.go:109-119,174-253`).
- Legacy Python holders (`agents-plugin-tool/internal/wsholder`) are drain-only: `agents-plugin-tool/internal/wsholder/manager_launch.go:37-49` permanently refuses new Python launches (`02400b79fe`), while production wiring (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:1046-1051`) only scans/adopts/stops pre-existing `<dashboard dir>/holders/` records (`ai-docs/manuals/ws-mcp.md:2395-2399`).
- `wssplash` (`startup-splash`) is a one-shot non-resident daemon-startup helper spawned asynchronously from `agents-plugin-tool/cmd/ws-mcp/dashboard.go:380-383` through `agents-plugin-tool/internal/wssplash/launcher.go:55-63` and dispatched at `agents-plugin-tool/cmd/ws-mcp/main.go:52-53`; its other call sites (`daemon_start_serve.go`, `dashboard_startup.go`, `proxy.go`) consume event/guard/env in-process only.

## Decisions

- `(5513)=a` (Owner confirmed, 2026-12-17, whiteboard topic `ws-mcp-process-census`): codify in `ai-docs/manuals/performance.md` (Rule 6 process budget), `ai-docs/manuals/ws-mcp.md` (Session holders contract), and `AGENTS.md` (manual pointer) that steady-state resident `ws-mcp` processes are capped at **max 3 per owner/cache root** (daemon 1 + Core holder 1 + PTY holder 1; no additional shard holder processes).
- Document **only** these conditional exceptions:
  1. Remote host lock workers (`lock-remote-*`, non-local remote host one-shot/worker processes).
  2. Build-hash mismatch / non-pipe native lock fallback (`agents-plugin-tool/cmd/ws-mcp/holder_lock.go:109-119`).
  3. Direct CLI `serve --stdio` bridge.
- Scope the cap to **same-version steady state**. Keep existing documented hot-reload/mixed-version generation-drain transience (`ai-docs/manuals/ws-mcp.md:2366-2374`) as scope context, not an additional spawn exception. Note that one-shot non-resident utilities such as `wssplash` do not count, and that current standalone `kind=shard` holders are transitional until retired by `261217-epic-consolidate-adapter-shards-into-core-holder`, after which static self-spawn allowlist and runtime steady-state <=3 `ws-mcp` guard tests will be added.

## Constraints

- Documentation-only ticket: modify only `ai-docs/manuals/performance.md`, `ai-docs/manuals/ws-mcp.md`, and `AGENTS.md`; do not change code, tests, or current holder wiring.
- Keep the budget closed: do not add other spawn categories, profile names, or future-scope exceptions in the manuals. Host-specific profile names are never hardcoded.
- Preserve existing documented holder namespaces, generation names, protocol/wire behavior, the `(3794)=b` downgrade exception, and drain-only legacy behavior; reference or link the existing sections rather than duplicating unrelated details.
- Source classifications to keep consistent while editing:
  - Remote host lock workers: subcommand dispatch at `agents-plugin-tool/cmd/ws-mcp/main.go:32-41`; remote spawn sites such as `lock_remote_tunnel.go:411-418`, `lock_remote_telemetry_stream.go:91-92`, `lock_remote_prune_worker.go:61`, `lock_remote_worker.go:251`, and the remote rsync shell `lock-bridge` in `internal/wslockremote/sync_rsync.go:96`. These run on remote hosts, not as local steady-state residents.
  - Native lock fallback: `cmd/ws-mcp/holder_lock.go:109-119` uses `wsholdergo.NativeStarter()` only when the lock child spec is non-pipe, not a `lock` argv, or the executable hash mismatches the Core holder.
  - Legacy Python holders are drain-only (`internal/wsholder/manager_launch.go:37-49`) and never newly launched; `lock-supervisor` is dispatch-only (`cmd/ws-mcp/main.go:44-49`) with no non-test production spawn caller.
- Implementation conventions read before editing: `ai-docs/manuals/performance.md` (`agents-plugin-tool/`), `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`), `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`), `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`), `ai-docs/manuals/testing.md` (`agents-plugin-tool/`).

## Phases

### Phase 1: Codify the three-process budget and closed exception list

1. `ai-docs/manuals/performance.md` Rule 6 (lines 49-50): add the steady-state resident `ws-mcp` process budget (max 3 per owner/cache root: daemon, Core holder, PTY holder; no additional shard holder processes), the same-version scope, and the three conditional exceptions; point to `ai-docs/manuals/ws-mcp.md` Session holders for the detailed contract and to Rule 8 for owner approval of any exception change.
2. `ai-docs/manuals/ws-mcp.md` Session holders (lines 2348-2374): state the 3-process budget contract and its closed conditional exception list:
   - Remote host lock workers (`lock-remote-*` and non-local remote host one-shot/worker helpers; dispatch `cmd/ws-mcp/main.go:32-41`, remote spawns `lock_remote_tunnel.go:411-418`, `lock_remote_telemetry_stream.go:91-92`, `lock_remote_prune_worker.go:61`, `lock_remote_worker.go:251`, `internal/wslockremote/sync_rsync.go:96`).
   - Hash-mismatch / non-pipe lock fallback in `cmd/ws-mcp/holder_lock.go:109-119`.
   - Direct CLI `serve --stdio` bridge (`cmd/ws-mcp/main.go:54-55`; launcher flow at `ws-mcp.md:68-86`).
   Also state that the cap is same-version steady state; the other-hash holder generation drain at lines 2366-2374 is documented transience and not a steady-state spawn exception; one-shot non-resident `wssplash` (`startup-splash`, `cmd/ws-mcp/main.go:52-53`, `dashboard.go:380-383`, `internal/wssplash/launcher.go:55-63`) does not count; legacy Python holders are drain-only and never newly launched (`internal/wsholder/manager_launch.go:37-49`); `lock-supervisor` has dispatch-only compatibility (`cmd/ws-mcp/main.go:44-49`) with no production spawn caller; and current standalone `kind=shard` holders (`holder.go:148-155`, `holderhub/shards.go:420-431`, `wsholdergo/discovery.go:193-211`) are transitional pending `261217-epic-consolidate-adapter-shards-into-core-holder`, which will retire them and add the static/runtime guard tests.
3. `AGENTS.md`: add a concise manual pointer under `## Documentation System` near the MCP operational runbook pointer (lines 269-270) so agents find the three-process budget in `ai-docs/manuals/performance.md` Rule 6 and the exception/Session holders contract in `ai-docs/manuals/ws-mcp.md`; do not add a duplicate `Implementation Conventions` row because the existing `agents-plugin-tool/` and `agents-plugin-tool/internal/mcp/` rows already bind both manuals.
4. Verification: diff limited to the three manuals; check all referenced paths/anchors exist; no hardcoded remote profile names; `ws/tickets.verify` passes on this ticket. This is a documentation-only change, so no Go/browser suite is required beyond any existing docs/static guard the implementer finds.
