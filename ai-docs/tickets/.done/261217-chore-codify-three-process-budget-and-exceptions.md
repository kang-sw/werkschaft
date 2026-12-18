---
title: "ws-mcp 상주 프로세스 3개 예산 및 조건부 예외 문서화 ((5513)=a)"
related:
  261217-epic-consolidate-adapter-shards-into-core-holder: follow-up retires current standalone shard holders and adds static/runtime guard tests
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c960f0e1cf80455f
sage-review-completeness-reviewed: c960f0e1cf80455f
completed: 2026-12-17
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

- (5559) Documentation-only convention applicability: use the actual three edit paths rather than source-evidence paths to select path-scoped manuals; none of the AGENTS.md Implementation Conventions rows matches these targets. Rejected: duplicated code-path convention lists, which impose unrelated implementation/test obligations. Auto-confirmed technical correction from completeness review.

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
  - Remote host lock workers: subcommand dispatch at `agents-plugin-tool/cmd/ws-mcp/main.go:32-39`; remote spawn sites such as `lock_remote_tunnel.go:411-418`, `lock_remote_telemetry_stream.go:91-92`, `lock_remote_prune_worker.go:61`, `lock_remote_worker.go:251`. These run on remote hosts, not as local steady-state residents.
  - Native lock fallback: `cmd/ws-mcp/holder_lock.go:109-119` uses `wsholdergo.NativeStarter()` only when the lock child spec is non-pipe, not a `lock` argv, or the executable hash mismatches the Core holder.
  - Legacy Python holders are drain-only (`internal/wsholder/manager_launch.go:37-49`) and never newly launched; `lock-supervisor` is dispatch-only (`cmd/ws-mcp/main.go:44-49`) with no non-test production spawn caller.
- No path-scoped Implementation Conventions row matches the three documentation targets. The code-path manuals listed in AGENTS.md govern future code changes, not this documentation-only phase; performance.md and ws-mcp.md are edit targets. Root AGENTS.md rules still apply.

## Prior Decisions

- b5ee62fd142f (2026-12-13, commit): "Implements 3-process steady-state consolidation (1 daemon + 1 Core holder + 1 PTY holder, zero ws-mcp-dashboard*.exe lock/supervisor self-spawns via R2 tar_push + passive anchor..." — bearing: supports
- 261217-epic-consolidate-adapter-shards-into-core-holder (2026-12-17, Cross-Child Decisions): "Current transitional state and follow-up: current code still spawns standalone kind=shard holders (holderhub/shards.go:17,420-431; cmd/ws-mcp/holder.go:148-155) under <dashboard dir>/live/holders-go/shards" — bearing: supports
- 01cd2287044d (2026-12-13, commit): "docs(release-compat): cite owner-confirmed (3794)=b for the live holder namespace exception" — bearing: constrains

## Route Facts

| fact | allowed values (write one in value column) | evidence |
|---|---|---|
| scope.span | multi-file | ai-docs/manuals/performance.md, ai-docs/manuals/ws-mcp.md, AGENTS.md |
| scope.surface | public-interface | operator manuals and AGENTS.md pointer |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | none | documentation-only; no test file named in phases |
| complexity.reuse_points | confirmed | existing ws-mcp Session holders and Holder generations contract |
| complexity.side_effect_risk | low | documentation-only edits; code and holder wiring untouched |
| risk.correctness | moderate | closed exception list and many source anchors must match source facts |
| risk.fit | low | grounds owner decision (5513)=a and existing documented inventory |
| risk.test | moderate | no automated guard yet; verification is manual diff, anchor check, tickets.verify |
| risk.security_or_contract | moderate | changes a shipped process-budget contract and closed spawn exception list |

## Phases

### Phase 1: Codify the three-process budget and closed exception list

1. `ai-docs/manuals/performance.md` Rule 6 (lines 49-50): add the steady-state resident `ws-mcp` process budget (max 3 per owner/cache root: daemon, Core holder, PTY holder; no additional shard holder processes), the same-version scope, and the three conditional exceptions; point to `ai-docs/manuals/ws-mcp.md` Session holders for the detailed contract and to Rule 8 for owner approval of any exception change.
2. `ai-docs/manuals/ws-mcp.md` Session holders (lines 2348-2374): state the 3-process budget contract and its closed conditional exception list:
   - Remote host lock workers (`lock-remote-*` and non-local remote host one-shot/worker helpers; dispatch `cmd/ws-mcp/main.go:32-39`, remote spawns `lock_remote_tunnel.go:411-418`, `lock_remote_telemetry_stream.go:91-92`, `lock_remote_prune_worker.go:61`, `lock_remote_worker.go:251`).
   - Hash-mismatch / non-pipe lock fallback in `cmd/ws-mcp/holder_lock.go:109-119`.
   - Direct CLI `serve --stdio` bridge (`cmd/ws-mcp/main.go:54-55`; launcher flow at `ws-mcp.md:68-86`).
   Also state that the cap is same-version steady state; the other-hash holder generation drain at lines 2366-2374 is documented transience and not a steady-state spawn exception; one-shot non-resident `wssplash` (`startup-splash`, `cmd/ws-mcp/main.go:52-53`, `dashboard.go:380-383`, `internal/wssplash/launcher.go:55-63`) does not count; legacy Python holders are drain-only and never newly launched (`internal/wsholder/manager_launch.go:37-49`); `lock-supervisor` has dispatch-only compatibility (`cmd/ws-mcp/main.go:44-49`) with no production spawn caller; and current standalone `kind=shard` holders (`holder.go:148-155`, `holderhub/shards.go:420-431`, `wsholdergo/discovery.go:193-211`) are transitional pending `261217-epic-consolidate-adapter-shards-into-core-holder`, which will retire them and add the static/runtime guard tests.
3. `AGENTS.md`: add a concise manual pointer under `## Documentation System` near the MCP operational runbook pointer (lines 269-270) so agents find the three-process budget in `ai-docs/manuals/performance.md` Rule 6 and the exception/Session holders contract in `ai-docs/manuals/ws-mcp.md`; do not add a duplicate `Implementation Conventions` row because the existing `agents-plugin-tool/` and `agents-plugin-tool/internal/mcp/` rows already bind both manuals for future code edits; these rows do not govern the three documentation targets in this phase.
4. Verification: diff limited to the three in-scope documentation files (two manuals and AGENTS.md); check all referenced paths/anchors exist; no hardcoded remote profile names; `ws/tickets.verify` passes on this ticket. This is a documentation-only change, so no Go/browser suite is required beyond any existing docs/static guard the implementer finds.

### Result (e0d5676837) - 2026-12-17

- Codified owner decision `(5513)=a` across `ai-docs/manuals/performance.md` Rule 6, `ai-docs/manuals/ws-mcp.md` Session holders, and the `AGENTS.md` Documentation System pointer (no new Implementation Conventions row per `(5559)`): max 3 steady-state resident `ws-mcp` processes per owner/cache root in same-version steady state, with only the three closed conditional exceptions (remote host lock workers, hash-mismatch/non-pipe native lock fallback, direct CLI `serve --stdio` bridge), plus same-version scope, non-resident `wssplash`, drain-only legacy Python holders, dispatch-only `lock-supervisor`, and transitional standalone `kind=shard` holders pending `261217-epic-consolidate-adapter-shards-into-core-holder`.
- Verified all cited source paths/line anchors in this checkout (`lock_remote_worker.go:257` for the remote payload spawn; classifier noted line 251 is cwd init), no hardcoded remote profile names, diff limited to the three in-scope docs, and `ws/tickets.verify` OK with no findings/warnings.
- Lead independent full 4-lens review: `clear` over `1f30e0588b9736ae0f698010f82a932e35ab0db9..e0d5676837688df625ea7320260e373860e2f164` (`2da9e5ed-01-findings.md`; 0 Critical, 0 Important). One Minor M1 (`ai-docs/manuals/ws-mcp.md:2383`, "above" wording pointer) deferred as follow-up so the reviewed doc commit stays exact.
