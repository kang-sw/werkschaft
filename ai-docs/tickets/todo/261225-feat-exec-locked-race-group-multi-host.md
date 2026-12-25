---
title: exec.locked 다중 호스트 경합 실행(race_group) 도입
related:
  261225-feat-dev-build-local-gocache-trimpath-gotmpdir: active wave sibling touching local vs remote launcher boundary; promote to ready/ after it settles
  261224-feat-computer-use-remote-ssh-and-toggle-split: keeps exec.lock_profiles schema untouched (T0); race_group requires no exec.lock_profiles schema change
  261221-bug-win-wslock-peers-handle-cache-deadlock: independent internal/wslock gate-path ticket
---

# Multi-Host Hedged Dispatch via exec.locked race_group

## Background

When a workspace has both a local elastic `exec.locked` pool and one or more remote `exec.lock_profiles` hosts (e.g. Linux `wsl-build` or additional build servers), manual per-worker host routing leads to pool skew (all workers herding onto one host while another sits idle) and head-of-line stalls behind long-running jobs.

In practice, local and remote commands frequently differ across OSes, cache paths, shell wrappers, and `sync_dirs` / `fetch_paths` options. Callers need a lightweight way to submit parallel host-tailored `exec.locked` calls across candidate hosts so the first host that acquires a lock slot runs the job while losing siblings cancel cleanly at the lock gate with zero wasted file transfer and zero duplicate execution.

Code inspection confirmed that remote `exec.locked` already separates remote `wslock` lease acquisition from `BeforeRun` / `syncing` (`pushSync` -> `ControlRun` -> payload exec -> `fetch_paths`), allowing a daemon-coordinated winner gate to cancel losing siblings before `sync_dirs` or payload execution ever begins.

## Decisions

- `(7575)=b` (**Caller-side `race_group` parameter on `exec.locked`**, superseding prior `(7570)=a`): Add one optional session-scoped string field `race_group` to `exec.locked` (T0 additive MCP parameter; zero changes to `exec.lock_profiles`). Callers submit parallel `exec.locked` calls targeting different hosts (local and/or remote profiles) with host-appropriate `cmd`/`exe`/`env`/`sync_*`/`fetch_*` and the same `race_group` token. The daemon coordinates all siblings under `(session_key, race_group)` through an atomic pre-sync / pre-exec winner gate so at most one sibling proceeds to `sync_dirs` and payload execution while losing siblings cancel cleanly at the gate (0 bytes transferred, 0 double execution).
  - *Rejected:* Single-call `exec.lock_pools` config routing alone (prior `(7570)=a`, superseded by `(7575)=b`) — cannot express genuinely heterogeneous per-host commands across OSes; naming the parameter `strand` (rejected because `strand` means serialized execution in C++/Asio and misleads callers); phased hybrid (`(7575)=c`) deferred unless pool-group routing is separately requested later.
- `(7571)=a` (**Tie-break keeps the less-congested host**): When two or more siblings in the same `race_group` acquire or become eligible simultaneously within the daemon's tie-break window, keep the candidate on the less-congested host (greater free capacity / lower queue pressure via `wslockview.Projector`) and cancel the more crowded side so busy queues drain faster.
  - *Rejected:* Fixed preference-order tie-break (`(7571)=b`); dropping the less-queued host (`(7571)=c`).
- `(7572)=a` (**Bounded concurrent hedging posture, default 2**): Keep concurrent hedged fan-out bounded (default 2 active hedged siblings per `race_group`) to prevent N-way SSH tunnel and lock-queue amplification during large parallel waves.
  - *Rejected:* Unbounded all-candidate hedging (`(7572)=b`); non-hedged single-shot snapshot placement only (`(7572)=c`).
- `(7573)=a` (**Cold-start unknown remote telemetry included with automatic pre-acquired failover**): Treat remote hosts whose passive telemetry is not yet populated (`CapacityKnown=false` / `QueueVerifiedLive=false` / `Connected=false`) as normal race candidates without a blocking pre-probe; if a sibling fails before `acquired` (e.g. SSH connect/bootstrap error, exit 2/3), fail out only that sibling so surviving siblings in the same `race_group` continue unaffected.
  - *Rejected:* Local-first deferral with a background probe before admitting unknown remotes (`(7573)=b`).
- `(7574)=a` (**Draft in `todo/` now; promote to `ready/` after current wave settles**): Capture the settled design in `todo/` immediately and defer `populate-facts`, Sage review, and `ready/` promotion until the active parallel wave (including `261225-feat-dev-build-local-gocache-trimpath-gotmpdir`) lands.
  - *Rejected:* Immediate one-shot `ready/` promotion (`(7574)=b`); keeping the design only on the whiteboard (`(7574)=c`).

## Constraints

- **Compatibility Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`):
  - `race_group` is an optional additive string field on `exec.locked`; old callers omit it and see identical behavior.
  - `exec.lock_profiles` schema remains 100% untouched (`DisallowUnknownFields` preserved; aligned with `261224-feat-computer-use-remote-ssh-and-toggle-split`).
  - Losing candidates reuse the closed `OutcomeCancelled` enum (`internal/wslock/outcome.go`) with additive notice metadata rather than adding a new outcome enum value.
  - Append the next sequential T0 row in `ai-docs/manuals/release-compatibility.md` during implementation.
- **Binding Implementation Manuals (`AGENTS.md`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (tool descriptions, schema, shipped guidance)
  - `ai-docs/manuals/release-compatibility.md` (T0 MCP schema & Lock Monitor compatibility)
  - `ai-docs/manuals/performance.md` (bounded fan-out, zero wasted transfer/exec on loser cancel)
  - `ai-docs/manuals/testing.md` (unified test waits, targeted `-race -run` verification per `(7569)=a`)
- **Explicitly out of scope / deferred:**
  - `exec.lock_pools` config-defined pool groups and `remote_env` profile migrations.
  - Live `sys_lock_profile.json` `mtime` reload inside `wslock` wait loops (tracked separately as Dogfood `#527`).
  - Racing `mode: "hold"` locks.

## Open Decision Queue

Last ID: (8085)

- (8080) [open] [announced] Placement: standalone `feat` ticket at `ai-docs/tickets/todo/261225-feat-exec-locked-race-group-multi-host.md`, held in `todo/` until the active parallel wave (including `261225-feat-dev-build-local-gocache-trimpath-gotmpdir`) settles per `(7574)=a`.
- (8081) [open] [technical] One-shot `race_group` lifecycle and reuse guard: scope `race_group` strictly to `(session_key, race_group)` and reject late submissions reusing an already-resolved group token with a clear error over silently starting a second independent race, preventing accidental double execution.
- (8082) [open] [policy] Losing-sibling async completion notification behavior: when a sibling loses the race at the gate (0 bytes transferred, 0 execution), how should the daemon notify the calling session?
  - (a) (Recommended) Suppress separate async completion mail for `race_lost` siblings by default — record `race_lost: winner=<exec_id>` in `exec.list`, `exec.tail`, and Lock Monitor, and include a concise `race_cancelled:` summary line in the winner's notice so LLM callers never react to spurious cancellation wakeups.
  - (b) Deliver normal async completion mail for every cancelled sibling clearly tagged `race_outcome: race_lost (winner: <exec_id>)`.
  - (c) Suppress loser mail unless every sibling in the group fails (in which case emit combined failure detail).
- (8083) [open] [policy] Enforcement of the default-2 fan-out bound (`(7572)=a`) on caller-side `race_group`: when a caller submits more than 2 parallel `exec.locked` calls sharing the same `race_group` token, what should the daemon do?
  - (a) (Recommended) Enforce a configurable cap (default 2) and reject the 3rd+ sibling immediately with a clear error naming the cap, guaranteeing bounded SSH/queue fan-out.
  - (b) Enforce a higher ceiling (e.g. 4) while recommending 2 in tool guidance.
  - (c) Admit all submitted siblings with no hard cap and rely on tool guidance only.
- (8084) [open] [technical] Require `async: true` and forbid `mode: "hold"` when `race_group` is set: synchronous calls cannot be submitted in parallel within one turn and `mode: "hold"` has no execution payload; reject synchronous or `hold` calls carrying `race_group` at envelope validation over silently forcing `async: true`.
- (8085) [open] [technical] Lock Monitor and `exec.locked` output shape: reuse existing closed `OutcomeCancelled` (`internal/wslock/outcome.go`) with additive `lock_notice` (`race_lost: winner=<exec_id>`) for losing siblings, and emit additive `race_group:` and `race_outcome: winner|race_lost` lines in `formatHostedLock` (`internal/mcp/server_exec_locked.go`) over introducing a breaking Lock Monitor outcome enum (strict T0).

## Phases

### Phase 1: Daemon-coordinated exec.locked race_group gate race

Implement session-scoped `race_group` multi-host hedged execution for `exec.locked` so callers can race host-tailored local and remote commands while guaranteeing at most one winner proceeds past lock acquisition into `sync_dirs` and payload execution.

**Scope:**
1. **MCP schema and envelope validation:** Add optional string `race_group` to `exec.locked` in `internal/mcp/toolsot/02_execution.d.ts`, regenerate `tools_generated.go` and `testdata/tools_golden.json`, and validate `race_group` envelope rules in `server_exec_locked.go` / `execjob/hosted_lock.go` (non-empty bounded token, `async: true`, non-`hold`, fan-out bound per settled `(8083)`).
2. **Daemon `(session_key, race_group)` atomic winner coordinator:** Track sibling controllers per `(session_key, race_group)` in the hosted exec coordinator. Expose an in-process read accessor to `wslockview.Projector.State()` so simultaneous acquisitions within the bounded tie-break window resolve by keeping the less-congested host (`(7571)=a`), treating unpopulated remote telemetry as normal candidates (`(7573)=a`).
3. **Pre-sync / pre-exec winner-grant channel:**
   - *Remote:* Pause in `cmd/ws-mcp/lock_remote_controller.go` immediately after receiving worker `syncing` (while the remote worker is already paused in `BeforeRun` awaiting `ControlRun`) and request winner grant from the daemon before starting `pushSync` or `ControlRun`.
   - *Local:* Add a matching pre-payload `BeforeRun` winner-grant hook in `cmd/ws-mcp/lock.go` after `wslock` acquisition and before payload `admit`.
   - *Cancellation:* Losing siblings still queued cancel cleanly via `QueuedCancel`; losing siblings holding a gate release/cancel via `ControlCancel` / local lease release with zero `sync_dirs` transfer, zero payload start, and zero `fetch_paths`.
4. **Pre-acquired failure isolation:** Treat candidate exits before `acquired` (e.g. exit 2/3 SSH dial/bootstrap failure) as per-candidate failover so surviving siblings in the same `race_group` continue; report failure only if all siblings fail. Once a sibling wins and enters sync/payload execution, normal job failure semantics apply.
5. **Observability and compatibility:** Emit additive `race_group:` / `race_outcome:` fields in `formatHostedLock`, record `race_lost: winner=<exec_id>` notice on cancelled losing attempts while reusing `OutcomeCancelled`, honor settled `(8082)` wakeup behavior, and record the T0 row in `ai-docs/manuals/release-compatibility.md`.

**Pre-promotion verification notes (to confirm during `populate-facts` before `ready/`):**
- Confirm remote `BeforeRun` `r.window("syncing", ...)` duration and remote lease heartbeat behavior during the brief daemon grant wait.
- Confirm `dialLockRemoteWorker` retry/connect timeout bounds so an offline host fails out without blocking the coordinator.
- Confirm frontend Lock Monitor rendering of `OutcomeCancelled` + `lock_notice` for `race_lost` history rows.

**Verification:**
- Unit tests and targeted `-race -run '^Test.*RaceGroup'` tests (per `(7569)=a`, no unfiltered mega-package `-race`) covering: local-vs-remote first-slot-wins with 0-byte loser cancel; simultaneous acquire tie-break keeping the less-congested host; cold-start unknown remote telemetry + SSH pre-acquired failover; late token reuse rejection; schema golden test (`go test ./internal/mcp -run 'Golden|Tools'`).