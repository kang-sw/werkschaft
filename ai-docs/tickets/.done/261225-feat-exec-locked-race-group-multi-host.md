---
title: exec.locked 다중 호스트 경합 실행(race_group) 도입
related:
  261225-feat-dev-build-local-gocache-trimpath-gotmpdir: wave sibling touching local vs remote launcher boundary; landed (.done, 2d2c3db072), wave settled at develop 1c30d13ba4
  261224-feat-computer-use-remote-ssh-and-toggle-split: keeps exec.lock_profiles schema untouched (T0); race_group requires no exec.lock_profiles schema change
  261221-bug-win-wslock-peers-handle-cache-deadlock: independent internal/wslock gate-path ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b7fdbe36d3a1d118
sage-review-completeness-reviewed: b7fdbe36d3a1d118
completed: 2026-12-26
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
- `(8080)=ok` / WB `(7577)=ok` (**Ticket placement & hold posture**): Standalone `feat` ticket at `ai-docs/tickets/todo/261225-feat-exec-locked-race-group-multi-host.md`, held in `todo/` until the active parallel wave (including `261225-feat-dev-build-local-gocache-trimpath-gotmpdir`) settles per `(7574)=a`.
  - Hold condition satisfied (2026-12-25): the wave settled at develop `1c30d13ba4` — `261225-feat-dev-build-local-gocache-trimpath-gotmpdir` (`2d2c3db072`), Ticket A (`5069b38c33`), Ticket B (`beca8f6f44`), and the erouter sidecar (`effeaff5ee`, release-compatibility Row 96) landed with an empty develop integration queue — so `populate-facts`, Sage review, and `ready/` promotion proceed per `(7574)=a`.
- `(8081)=ok` / WB `(7578)=ok` (**One-shot `race_group` lifecycle and reuse guard**): Scope `race_group` strictly to `(session_key, race_group)` and reject late submissions reusing an already-resolved group token with a clear error to prevent accidental double execution.
  - *Rejected:* Silently starting a second independent race when a resolved token is reused.
- `(8082)=a` / WB `(7579)=a` (**Suppress losing-sibling async mail by default**): Suppress separate async completion mail for `race_lost` siblings by default — record `race_lost: winner=<exec_id>` in `exec.list`, `exec.tail`, and Lock Monitor, and include a concise `race_cancelled:` summary line in the winner's notice so LLM callers never react to spurious cancellation wakeups.
  - *Rejected:* Delivering normal async completion mail for every cancelled sibling (`(8082)`/`(7579)` b); suppressing loser mail only until all-fail (`(8082)`/`(7579)` c).
- `(8083)=a` / WB `(7580)=a` (**Enforce configurable fan-out cap, default 2**): Enforce a configurable fan-out cap (default 2 active hedged siblings per `race_group`) in the daemon and reject the 3rd+ sibling immediately with a clear error naming the cap.
  - *Rejected:* Raising the daemon ceiling (e.g. 4) while recommending 2 in guidance (`(8083)`/`(7580)` b); admitting all siblings with no hard cap (`(8083)`/`(7580)` c).
- `(8084)=ok` / WB `(7581)=ok` (**Require `async: true` and forbid `mode: "hold"` with `race_group`**): Reject synchronous calls or `mode: "hold"` calls carrying `race_group` at envelope validation.
  - *Rejected:* Silently forcing `async: true` when omitted.
- `(8085)=ok` / WB `(7582)=ok` (**Strict T0 Lock Monitor and output shape**): Reuse the existing closed `OutcomeCancelled` enum (`internal/wslock/outcome.go`) with additive `lock_notice` (`race_lost: winner=<exec_id>`) for losing siblings, and emit additive `race_group:` and `race_outcome: winner|race_lost` lines in `formatHostedLock` (`internal/mcp/server_exec_locked.go`).
  - *Rejected:* Introducing a new breaking Lock Monitor outcome enum value.
- `(8088)` [technical — auto-confirmed, Sage review autonomous] (**Bounded tie-break window**): The coordinator collects overlapping winner-grant requests within a short tie-break window `W` (implementation constant, at most 250ms) after the first request, then applies `(7571)=a` among the collected candidates. When no other live sibling remains in the group, the request is granted immediately without waiting.
  - *Rejected:* No window at all. `(7571)=a` would then never trigger. An unbounded or multi-second window was also rejected, because it adds latency to every race.
- `(8089)` [technical — auto-confirmed, Sage review autonomous] (**Fail-closed winner grant**): The grant wait is bounded by an implementation constant that stays well below the remote `syncIdleTimeout` (5m). A sibling fails closed when the grant wait times out, when the coordinator is unreachable, or when the coordinator loses its group state (for example, a daemon restart). In each case the sibling cancels (`OutcomeCancelled` with a visible `lock_notice` diagnostic) and never runs ungated. A caller `exec.stop` on a pending sibling removes only that sibling from the group, and the surviving siblings keep racing.
  - *Rejected:* Fail-open (running ungated on grant failure), because it risks double execution.
- `(8090)` [technical — auto-confirmed, Sage review autonomous] (**Token bound and rejection wording**): A `race_group` token is 1–64 characters from `[A-Za-z0-9._-]`. Each rejection error names the `race_group` field and the rule it violated: the cap value, `async: true` required, `mode: "hold"` forbidden, an invalid token, or a reused resolved token.
  - *Rejected:* An unbounded free-form token.
- `(8091)` [technical — auto-confirmed, Sage review autonomous] (**Pre-acquire failover notices**): A sibling that fails before `acquired` while other siblings survive sends no separate completion mail, consistent with the `(8082)=a` rationale. Its failure reason is recorded in `exec.list` / `exec.tail` and summarized in the eventual winner notice. If every sibling fails, a single all-fail notice is delivered.
  - *Rejected:* Normal completion mail for each failed-over sibling, which causes spurious wakeups.
- `(8092)` [technical — auto-confirmed, Sage review autonomous] (**Grant transport ownership and generated-file landing**): `execjob.Hosted` owns the group coordinator state inside the daemon. Implementation planning locates the concrete controller-to-coordinator grant path (an existing `hostedExecLink` hook path or an equivalent in-process call) and keeps `(8089)` fail-closed semantics on it. Regenerate `tools_generated.go` and `testdata/tools_golden.json` against the latest develop at merge time, because `261224-feat-computer-use-remote-ssh-and-toggle-split` also regenerates them.
  - *Rejected:* Adding a new cross-process transport before checking the existing hook paths.
- `(8086)=a` [policy — lead-settled 2026-12-25 under the Owner's 2026-12-25 23:22 KST overnight low-risk decision directive, realizing Owner-confirmed `(8081)`/`(8083)`; not a direct Owner reply] (**`race_group` lifecycle and cap accounting**):
  - A `race_group` token resolves when the winner's job ends, or when every sibling has failed before `acquired`.
  - A late sibling that arrives after the winner grant but before resolution is recorded immediately as `race_lost`, with no execution and no separate mail. It is not an error.
  - Reuse of a resolved token is rejected per `(8081)`.
  - Pre-acquire-failed siblings free their cap slot, so a same-token failover replacement is permitted while the group is unresolved.
  - Lost siblings keep counting toward the cap.
  - *Rejected:* (b) resolving at winner grant, because it breaks the benign back-to-back local+remote submission. Also rejected: (c) failed siblings keeping their cap slot, because it blocks failover replacement.
- `(8087)=a` [policy — lead-settled 2026-12-25 under the Owner's 2026-12-25 23:22 KST overnight low-risk decision directive, realizing Owner-confirmed `(8083)=a`; not a direct Owner reply] (**Cap configuration surface**): Add the global-only additive T0 config key `exec.race_group_max_siblings` (integer, default 2, range 2–4). Wire it through the settings catalog, adapters, and i18n per `ai-docs/manuals/config-settings-ui.md`, and document it in this ticket's T0 `release-compatibility.md` scenario row (`>= 97`).
  - *Rejected:* (b) a hidden env-var override, because it diverges from the settings UI pattern. Also rejected: (c) a fixed constant, because it would narrow Owner-confirmed `(8083)=a`.
- `(8093)` [technical — auto-confirmed, Sage review autonomous] (**Late-arrival precedence over the cap**): Once a winner has been granted in an unresolved group, a newly submitted sibling short-circuits to `race_lost` before the cap check. It never receives the cap error, because `(8086)=a` says late arrivals are "not an error". The cap check applies only while no winner has been granted.
  - *Rejected:* Cap-first ordering. A third back-to-back call would then get the cap error instead of the quiet `race_lost` that `(8086)=a` promises.

## Constraints

- **Compatibility Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`):
  - `race_group` is an optional additive string field on `exec.locked`; old callers omit it and see identical behavior.
  - `exec.race_group_max_siblings` is an additive global-only config key per `(8087)=a`. Old binaries ignore it, and no existing key changes shape.
  - `exec.lock_profiles` schema remains 100% untouched (`DisallowUnknownFields` preserved; aligned with `261224-feat-computer-use-remote-ssh-and-toggle-split`).
  - Losing candidates reuse the closed `OutcomeCancelled` enum (`internal/wslock/outcome.go`) with additive notice metadata rather than adding a new outcome enum value.
  - Append the next sequential T0 row in `ai-docs/manuals/release-compatibility.md` during implementation (Row 96 is the last row as of develop `1c30d13ba4`, so the next available row is `>= 97`; take the next free number at merge time).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/) — tool descriptions, schema, shipped guidance
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — T0 MCP schema & Lock Monitor compatibility
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — bounded fan-out, zero wasted transfer/exec on loser cancel
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified test waits, targeted `-race -run` verification per `(7569)=a`
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, config_registry_tail.go, config_registry_lookup.go, config_tuning_catalog.go, agents-plugin-wsflow/config-manifest.json, dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, assets/dashboard-settings*) — `exec.race_group_max_siblings` per `(8087)=a`
- **Explicitly out of scope / deferred:**
  - `exec.lock_pools` config-defined pool groups and `remote_env` profile migrations.
  - Live `sys_lock_profile.json` `mtime` reload inside `wslock` wait loops (tracked separately as Dogfood `#527`).
  - Racing `mode: "hold"` locks.

## Prior Decisions

- 261224-feat-computer-use-remote-ssh-and-toggle-split (2026-12-24, Decisions (7572)): "Keep `exec.lock_profiles` JSON schema 100% untouched (`T0`, avoiding breakage of strict unknown-field rejection, `dec.DisallowUnknownFields()` under the `strict` read mode ...)" — bearing: supports
- 261216-feat-exec-locked-exclusive-yield-and-wait-nudge (2026-12-17, Result 1d43604cc6ca): "Normal exclusive waiters yield to eligible non-exclusive work only when every live waiter advertises support. A missing or false v1 capability restores baseline ordering for that scan." — bearing: constrains
- 1e783d70a2 (2026-12-17, commit): "Review M2 requires the production controller to keep payload time out of direct sync." — bearing: constrains
- 261212-bug-wslock-domain-proc-churn-and-payload-result-isolation (2026-12-12, commit e08dbe48fd): "Strict acceptance requires the token, run mode, fetching phase, ended payload, settled controller fetch, valid matching native/portable code, and valid matching outcome." — bearing: constrains
- 261221-bug-cutover-remote-lock-409-rescue-and-ack-durability (2026-12-21, Decisions): "(6404)=a - Guided `0.56` Desktop cutover rescue for shipped `0.55.x` daemons hitting remote-unacked 409" — bearing: constrains
- 8beb5c2beb (2026-12-13, commit): "Kept all shipped text in exec_lock_profiles.json and exec-locked-setup.md host-neutral per shipped-surface-boundary.md without repo-local hosts, profiles, projects, or ticket IDs." — bearing: constrains
- 261215-fix-lead-compaction-restart-deadlock-and-budget (2026-12-15, Decisions (3909)=a): "All verification commands use host-neutral `ws/exec.shell` and `ws/exec.locked` without hardcoding machine-local `exec.lock_profiles` names." — bearing: constrains
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit eecd323669): "feat(exec): host locked payloads through holder-owned controllers" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/ internal/mcp/toolsot/02_execution.d.ts, tools_generated.go, testdata/tools_golden.json, server_exec_locked.go, server_exec_hosted.go, config registry and settings files per (8087); internal/execjob/hosted.go, hosted_lock*.go, hosted_notice.go; cmd/ws-mcp/lock.go, lock_remote_controller.go, exec_hosted.go; internal/wsi18n tables; agents-plugin-wsflow/config-manifest.json; ai-docs/manuals/release-compatibility.md |
| scope.surface | public-interface | new optional exec.locked argument race_group (02_execution.d.ts#L122-L233) and additive formatHostedLock output lines (server_exec_locked.go#L216-L264) |
| scope.new_public_symbol | yes | exec.locked race_group parameter and config key exec.race_group_max_siblings per (8087); empty search for race_group/RaceGroup outside this ticket |
| scope.new_type_contract | yes | additive race_group: and race_outcome: output lines, race_lost: winner=<exec_id> lock_notice, race_cancelled: winner notice line, reuse/cap/async/hold rejection errors |
| scope.test_surface | existing | mcp tool_golden_test.go TestToolsGoldenParity, server_exec_locked_test.go, server_exec_locked_remote_test.go; execjob hosted_lock_test.go, hosted_lock_cancel_test.go, hosted_lock_remote*_test.go; cmd/ws-mcp lock_remote_controller_test.go, lock_sync_test.go, lock_queue_cancel_test.go, lock_notice_test.go |
| complexity.reuse_points | confirmed | lockControllerHooks.BeforeRun lock.go#L368 invoked at #L693-L694; runLockSyncStage; ControlCancel lock_remote_controller.go#L455; wslock.Options.QueuedCancel; Hosted.CancelQueuedLock; LockNotice and mergeLockNotice hosted_lock.go#L355; wslock.OutcomeCancelled outcome.go#L21; Projector.State projector.go#L318 built by newHostedLockProjection exec_hosted.go#L88 |
| complexity.side_effect_risk | high | gate sits on every race_group exec.locked path between acquisition and sync or admit in both local lock.go and remote controller syncing handler, and loser mail suppression edits shared hosted_notice.go completion delivery |
| risk.correctness | high | at-most-one-winner must hold across concurrent controllers with tie-break window, zero-byte loser cancel, and per-candidate failover before acquired (remote acquired set on syncing at lock_remote_controller.go#L699-L701) |
| risk.fit | moderate | existing BeforeRun and cancel hooks are reusable but the daemon-to-controller winner-grant channel path is not yet located (see unverified) |
| risk.test | moderate | fake-clock controller sync fixtures exist (1e783d70a2, TestLockRemoteControllerSyncRunFetch) but multi-sibling race and tie-break scenarios need new deterministic coordination tests under unified-wait rules |
| risk.security_or_contract | moderate | T0 additive MCP argument, output lines and global config key; closed OutcomeCancelled enum reused; new rejection error contracts; release-compatibility row >= 97 required |

## Phases

### Phase 1: Daemon-coordinated exec.locked race_group gate race

Implement session-scoped `race_group` multi-host hedged execution for `exec.locked` so callers can race host-tailored local and remote commands while guaranteeing at most one winner proceeds past lock acquisition into `sync_dirs` and payload execution.

All code paths in this phase are relative to `agents-plugin-tool/` (the repository root has no `internal/`, `cmd/`, or `frontend/` for this module).

**Scope:**
1. **MCP schema and envelope validation:** Add optional string `race_group` to `exec.locked` in `internal/mcp/toolsot/02_execution.d.ts` (`function locked` at #L122-L233), regenerate `tools_generated.go` (`//go:generate go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go` at `internal/mcp/server_schemas.go#L8`; `-check` verifies freshness) and `testdata/tools_golden.json` (`WS_REGEN_TOOLS_GOLDEN=1` with `TestToolsGoldenParity`, `internal/mcp/tool_golden_test.go#L17-L21`), and validate `race_group` envelope rules in `server_exec_locked.go` / `execjob/hosted_lock.go` (token rules per `(8090)`, `async: true`, non-`hold`). Enforce the cap from `exec.race_group_max_siblings` (`(8087)=a`, default 2, range 2–4), counting siblings per `(8086)=a`: lost siblings count and pre-acquire-failed siblings free their slot. Reject siblings beyond the cap per `(8083)=a`. Record late arrivals after the winner grant as `race_lost`, and reject reuse after resolution.
   - Evidence: `lockedLaunchSpec` (`server_exec_locked.go#L22`) validates `mode`/hold restrictions at #L23-L39 but has no `async` check today; `async` is parsed at `server_exec_hosted.go#L333` (`req.Async = boolArgument(args["async"])`); execjob-side `exec.locked` spec validation errors live at `internal/execjob/hosted_lock.go#L69-L144`.
2. **Daemon `(session_key, race_group)` atomic winner coordinator:** Track sibling controllers per `(session_key, race_group)` in the hosted exec coordinator (`execjob.Hosted`, `hosted.go#L28`, jobs map at #L50; no existing `(session, group)` keyed structure). Expose an in-process read accessor to `wslockview.Projector.State()` (`internal/wslockview/projector.go#L318`; the daemon builds the projector via `newHostedLockProjection` at `cmd/ws-mcp/exec_hosted.go#L88`, and `Hosted.Locks()` returns the `LockProjector` interface at `hosted_lock.go#L56,#L372`; telemetry fields `CapacityKnown`/`QueueVerifiedLive`/`Connected` live on `RemoteProfile` at `wslockview/remote.go#L75-L81`) so simultaneous acquisitions within the bounded tie-break window resolve by keeping the less-congested host (`(7571)=a`), treating unpopulated remote telemetry as normal candidates (`(7573)=a`).
3. **Pre-sync / pre-exec winner-grant channel:**
   - *Remote:* Pause in `cmd/ws-mcp/lock_remote_controller.go` immediately after receiving worker `syncing` (while the remote worker is already paused in `BeforeRun` awaiting `ControlRun`) and request winner grant from the daemon before starting `pushSync` or `ControlRun`.
     - Evidence: the `case "syncing":` handler (`lock_remote_controller.go#L723-L740`) launches `runLockSyncStage(... pushSync(...))` and then sends `ControlRun`; the controller marks `acquired = true` on `syncing` (#L699-L701). The remote worker's `BeforeRun` (`lock_remote_worker_run.go#L339-L372`) blocks in `r.window(ctx, "syncing", nil, "", r.run)` (#L354; `window` at #L253-L286 has no timer of its own) and accepts `ControlRun` only in phase `syncing` (#L124-L149).
   - *Local:* Gate the winner grant after `wslock` acquisition and before payload `admit` in `cmd/ws-mcp/lock.go`.
     - Evidence: a local `lockControllerHooks.BeforeRun` hook already exists (`lock.go#L368`) and runs via `runLockSyncStage` at #L693-L694, between `hooks.Acquired` (#L661-L662) and `opts.admit` (#L701; `lockAdmitTimeout = 5s` at #L25).
   - *Cancellation:* Losing siblings still queued cancel cleanly via `QueuedCancel`; losing siblings holding a gate release/cancel via `ControlCancel` / local lease release with zero `sync_dirs` transfer, zero payload start, and zero `fetch_paths`.
     - Evidence: `QueuedCancel` is the `wslock.Options` field (`internal/wslock/lock.go#L82-L83`, enabled at `cmd/ws-mcp/lock.go#L606`) with the hosted entry `(*hostedExecLink).CancelQueuedLock` (`cmd/ws-mcp/lock_cancel.go#L6`); the controller sends `ControlCancel` on stop at `lock_remote_controller.go#L455`.
4. **Pre-acquired failure isolation:** Treat candidate exits before `acquired` (SSH dial/bootstrap failure exits 3 via `lockError(opts.Stderr, 3, err)` at `lock_remote_controller.go#L195`; exit 2 is reserved for CLI usage/flag-parse errors at `lock.go#L165-L170` and `lock_bridge.go#L19`) as per-candidate failover so surviving siblings in the same `race_group` continue; report failure only if all siblings fail. Once a sibling wins and enters sync/payload execution, normal job failure semantics apply.
5. **Observability and compatibility:** Emit additive `race_group:` / `race_outcome:` fields in `formatHostedLock` (`internal/mcp/server_exec_locked.go#L216-L264`, which already emits `lock_notice:` at #L258-L260; callers `server_exec_hosted.go#L729,#L826`), record `race_lost: winner=<exec_id>` notice on cancelled losing attempts while reusing `OutcomeCancelled`, suppress loser async mail by default (completion delivery: `execjob/hosted_notice.go` `deliverCompletion` #L30, `noticeText` #L107 with `lock_notice:` at #L120-L121) and append a concise `race_cancelled:` summary line to the winner notice per `(8082)=a`, and record the T0 row in `ai-docs/manuals/release-compatibility.md`.

**Pre-promotion verification findings (populate-facts, 2026-12-25 at develop `1c30d13ba4`):**
- Remote syncing window: `r.window("syncing", ...)` (`lock_remote_worker_run.go#L354`) has no timer; the remote `BeforeRun` binds the sync guard (`r.c.BindSyncGuard(ctx)` at #L340), whose budget is `syncIdleTimeout = 5m` (or `syncOpaqueTimeout = 30m` for external/rsync transports) per `internal/wslockremote/sync_guard.go#L11-L13,#L50-L54`, so the daemon grant wait elapses inside that guard window. Lease heartbeat starts at acquisition (`internal/wslock/lock.go#L826`, ticker `options.Heartbeat`, default 5s) and its stop sites (#L1081, #L1149, #L1175) were not traced through `BeforeRun` (see unverified below).
- `dialLockRemoteWorker` (`cmd/ws-mcp/lock_remote_tunnel.go#L386`): handshake bounded by `context.WithTimeout(ctx, ttl)` (#L444, narrowed at #L479-L480) with `defaultTunnelAcceptTTL = 30s` / `maxTunnelAcceptTTL = 5m` (#L25-L26); forward retries capped by `maxTunnelForwardAttempts = 8` (#L31, loop #L495-L542) and only on forward bind failure; SSH options include `BatchMode=yes`, `ExitOnForwardFailure=yes`, `ServerAliveCountMax=3` (#L135); no explicit SSH `ConnectTimeout` found. Dial failure returns exit 3 before `acquired` (`lock_remote_controller.go#L195`).
- Lock Monitor rendering: the timeline renders history-row notes from `it.notice || it.reason` (`internal/wsdashboard/assets/dashboard-locks-timeline.js#L447-L450` tooltip, #L584-L585 detail strip; `is-info` class unless outcome is `fail`), and treats `outcome === 'cancelled'` specially at `dashboard-locks-timeline.js#L24` and `frontend/src/lock-pool.ts#L20` (tests `frontend/src/lock-pool.test.ts#L289-L375`). The Exec HUD renders `lock_notice` (`frontend/src/exec-hud-model.ts#L37`, `internal/wsdashboard/exec_hud.go#L111,#L143`, `dashboard-exec-hud-render.js#L284`). No frontend edit is named by this phase.
- Unverified: whether the remote `wslock` lease heartbeat keeps running through the `syncing` window (stop sites not traced); whether `ssh` itself can block beyond the accept TTL without `ConnectTimeout`; the concrete daemon-to-controller transport for the winner grant (hosted coordinator `execjob.Hosted` vs `cmd/ws-mcp` controller hooks via `hostedExecLink`) is not yet located.

**Verification (Phase 1 is done when all of these pass):**
- Run targeted tests named `Test...RaceGroup...` from `agents-plugin-tool/` for each touched package (`./internal/execjob`, `./cmd/ws-mcp`, `./internal/mcp`) with `go test -race -run '^Test.*RaceGroup' -v <pkg>`. Only these filtered `-race` runs are allowed per `(7569)=a`; never run an unfiltered mega-package `-race`. Each package must report at least one matching test, and a zero-match run fails verification. The tests cover:
  - Local-vs-remote first-slot-wins where the loser transfers zero `sync_dirs` bytes, never starts its payload, and runs zero `fetch_paths`.
  - A simultaneous-acquire tie-break inside the `(8088)` window that keeps the less-congested host (`(7571)=a`).
  - Cold-start unknown remote telemetry with SSH pre-acquired failover (exit 3), where the surviving sibling wins. When every sibling fails, a single all-fail notice is delivered (`(7573)=a`, `(8091)`).
  - Late token reuse rejection (`(8081)`), with the lifecycle per `(8086)=a`.
  - Rejection of siblings beyond the cap with an error naming the cap (`(8083)=a`), using the default of 2 and a configured value within 2–4. Out-of-range config values are rejected per `(8087)=a`. A pre-acquire-failed sibling frees its slot for a same-token replacement, while a lost sibling keeps its slot (`(8086)=a`).
  - A late sibling arriving after the winner grant but before resolution is recorded as `race_lost` with no execution and no mail, even when the group is already at the cap (`(8086)=a`, `(8093)`).
  - Envelope rejection of `race_group` with `async` omitted or false, with `mode: "hold"`, or with an invalid token (`(8084)`, `(8090)`).
  - Loser mail suppression and the winner's `race_cancelled:` line (`(8082)=a`).
  - Additive `race_group:` / `race_outcome:` lines and the `lock_notice` `race_lost: winner=<exec_id>` with `lock_outcome: cancelled` in `exec.list` / `exec.tail` (`(8085)`).
  - Fail-closed behavior on grant timeout or coordinator state loss (`(8089)`).
- Schema: `go test ./internal/mcp -run '^TestToolsGoldenParity$'` from `agents-plugin-tool/`, plus a freshness check with `go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out internal/mcp/tools_generated.go -check`.
- Config: with `exec.race_group_max_siblings` present, run the drift and asset parity checks from `ai-docs/manuals/config-settings-ui.md#L76-L80` at the repository root. Both must pass: `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `go -C agents-plugin-tool test ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest'`.
- Docs: the new T0 scenario row (`>= 97`) is present in `ai-docs/manuals/release-compatibility.md`, covers the `race_group` argument and the `exec.race_group_max_siblings` key, and cites the `race_group` tests.

### Result (a46bfa48aa) - 2026-12-26

**Landed** (`b72e35853e..a46bfa48aa`, all under `agents-plugin-tool/` except docs):
- `internal/wsracegroup` (new; `12a7ffccf2`, `3749787292`, `6537060651`): `(session, token)` coordinator with cap admission (`(8083)`/`(8086)`), late-sibling `race_lost` short-circuit before the cap (`(8093)`), resolved-token rejection (`(8081)`), and a tie-break window of `TieBreakWindow = 200ms` (clamped to 250ms) that keeps the lower `RaceScore` (`(7571)`/`(8088)`); a sole live sibling wins at once. It also runs a daemon loopback grant server (127.0.0.1, per-job 128-bit secret token, `GrantTimeout = 30s`) that fails closed on timeout, dial failure, unknown token, or a cancelled requester (`(8089)`).
- `internal/execjob` (`321bc40334`, `f34b8d2879`, `c92194775f`): `Hosted` owns the coordinator and grant server (`(8092)`). It adds `LockSpec.RaceGroup`/`RaceGroupMax` and hidden argv `--race-address/--race-token`, which fail closed if missing on a race row. Lost siblings stop via `stopByAgent` without user-stop mail. A late sibling gets a `HostedStopped` row with `lock_outcome: cancelled` and `lock_notice: race_lost: winner=<id>`, and no mail (`(8082)`/`(8085)`). Pre-gate failures free their slot and produce a single all-fail notice (`(7573)`/`(8091)`); the winner notice gets a `race_cancelled:` line. Two additive store columns `race_group`/`race_outcome` were added with no schema-version bump. After a restart, a token held by a restored row with the same owner is rejected. Retention accounting now charges the new fields.
- `cmd/ws-mcp` + `internal/wslockview` (`ab07ba2d84`, `6537060651`): the local gate runs in `BeforeRun` before payload admit. The remote gate runs inside `syncing` before `pushSync`/`ControlRun`, so a loser sends zero sync bytes, starts no payload, and does no fetch. A loss ends `OutcomeCancelled` with exit 1 (not exit 3). Both flags are required together, and `--hold`/probe reject them. `wslockview.CongestionScore` is fed through the projector's `CachedState()` (no file I/O under the coordinator lock).
- `internal/mcp` + config + docs (`3734443609`, `10513b5909`, `294974d1f0`): the `exec.locked` `race_group` arg requires `async: true` and rejects `hold`; token 1–64 `[A-Za-z0-9._-]` (`(8084)`/`(8090)`). `formatHostedLock` gains `race_group:`/`race_outcome:` lines. The global-only key `exec.race_group_max_siblings` (integer, default 2, range 2–4) is wired through the core registry, tuning catalog, settings catalog, 11 locales, and transfer portability (`(8087)`). The `exec.locked` wire description was reworded to fit the schema byte cap without raising the ratchet. The return-shape baseline was regenerated, release-compatibility T0 row 97 added, and the next row number set to 98.
- Merged `origin/develop` `07f9e038f6` (`a46bfa48aa`; no conflicts, no rows past 96 on develop).

**Verification** (at `a46bfa48aa` unless noted):
- `go test -race -count=1 -run '^Test.*RaceGroup'` over `internal/mcp`, `internal/execjob`, `internal/wsracegroup`, `cmd/ws-mcp`, `internal/wslockview`: ok in all five (each matches ≥1 test; 48 tests before the repair leaf; the repair run reported 69 PASS lines over three of the packages); no DATA RACE.
- Full non-race `cmd/ws-mcp` (incl. `TestRuntimeCapabilitiesCommandReportsWsflowContractSurface`, fixed by develop's hotfix), `internal/execjob`, `internal/wsracegroup`, `internal/wslockview`: ok. Full non-race `./internal/mcp/...` on wsl-build at `3734443609`: one intentional return-shape baseline failure, regenerated in `10513b5909`. Post-merge focused `internal/mcp` (golden parity, both byte-cap tests, return-shape, `TestRaceGroup*`, playbook goldens, `TestExecLocked*`, exec/lock tests): ok. Before the merge: `wsconfig`, `wsconfigservice`, `wsi18n`, `wspackage`: ok.
- `ws-toolgen -check`: fresh. `generate-package-assets.py --check`: ok after regenerating the gitignored embed post-merge. `Settings|Manifest` over mcp/wsi18n/wspackage: ok.
- Windows: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...` ok; Windows vet of `cmd/ws-mcp`, `execjob`, `wsracegroup`, `wslockview` ok; test binaries compile. No native Windows test run.
- Review: full (lead `(8057)`). R1: correctness, fit, test and performance at large over `b72e35853e..10513b5909`; one Important (stale next-row counter) fixed, no Critical. R2: closure over `10513b5909..a46bfa48aa`, clean. No escalation signals.

**Open unknowns** (settled by reasoned bound, not by test):
- U1: the remote lease heartbeat runs through the grant wait (stops only at `wslock/lock.go` release/abandon/failed-acquire), and the grant exchange is capped at 30s against a sync-guard budget of 5m (30m for opaque transports).
- U2: the tunnel dial is bounded by the accept TTL, and stdio by the hello/keepalive timer (exit 3 → failover). A stuck sibling never blocks a winner. Bootstrap ssh has no `ConnectTimeout` and is bounded only by stop; this predates the ticket and only delays the all-fail notice. Follow-up: add ssh `ConnectTimeout`.

**Accepted Minor residue:**
- No test covers `RaceScore` wiring.
- Untested: a sibling that loses during the approval wait, and the `errClosedBeforeStart` → async conversion.
- The restart guard also refuses tokens of groups that never resolved; the message still says "already resolved".
- 100ms grant-timeout tests include the connect.
- Hold-rejection wording differs between the MCP and execjob layers.
- The `race_cancelled:` line grows with each late sibling resubmission.


## Resolution (2026-12-26)

Landed 33335152c0 (merge of impl/develop/going-movie-rush 1a82628687; code a46bfa48aa); FULL review clean.
