---
title: 전환 409 원격 잠금 구제·0.55.12 안전 전환·정리 확인 영속화 및 관측성 보강
related:
  261221-bug-desktop-canary-update-feed-and-cutover-409-observability: follow-up extending 409 observability and solving the remote-lock cutover failure it surfaced
  261217-feat-core-holder-multitenant-shard-service: preserves Row 63 clean-Core and 3-process T3 boundary during 0.55->0.56 cutover
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 53f2532fbffc5431
sage-review-completeness-reviewed: 53f2532fbffc5431
---

# Cutover 409 remote-lock rescue, safe 0.55.12 transition, cleanup-ack durability, and observability hardening

## Background

User-supplied live Windows 11 `0.55 -> 0.56.0-canary.3` dogfood evidence
(incident database unavailable to this fact audit) and a source audit against
`exec-jobs.db`, `origin/main@3eaa55f7` (shipped `0.55.12`), and
`origin/develop@f4838d26a2a5` verified the following failure:

1. The cutover failed with HTTP 409 `full quit incomplete`, listing 10 `gc-*`
   holders with `the locked job's containment domain is not proven empty`.
2. All 10 blockers were terminal remote-profile `exec.locked` rows from 5-8
   days earlier (about 1.8% of 565 remote jobs, including `exited/0` pass rows,
   `exited/1|3` fail rows, `stopped`, `lost`, and 4 rows predating the last
   Windows reboot) whose `remote_cleanup_state` column remained empty (`""`).
3. Missing cleanup proof remains fail-closed while its row is retained; TTL
   pruning also obeys lifecycle guards and hard history/byte limits
   (`agents-plugin-tool/internal/execjob/hosted_retention.go#L249-L250,L348-L418`):
   - `remote_cleanup_state` (introduced in `2a20eed353`) accepts `acked` from
     a terminal acknowledgement and `never_started` from rejection proof
     (`agents-plugin-tool/internal/execjob/hosted_lock_cleanup.go#L20-L35`);
     the `acked` path currently depends on a
     controller's best-effort single-slot latest-only wake
     (`cmd/ws-mcp/lock_wake.go:190-197,378` -> `POST /locks/wake` ->
     `internal/execjob/hosted_lock_cleanup.go:20-79`) delivering a terminal
     `ControlExit` ack. A wake overwrite, SSH/network drop, early controller
     error exit, holder hard kill, daemon restart, or OS reboot leaves
     `remote_cleanup_state=""` until late proof arrives or the row is pruned
     (`agents-plugin-tool/internal/execjob/hosted_lock_cleanup.go#L17-L19`;
     `agents-plugin-tool/internal/execjob/hosted_retention.go#L348-L418`).
   - Calling `POST /api/locks/fence` on a remote profile
     (`internal/wsdashboard/lock_routes.go:120-168` ->
     `cmd/ws-mcp/lock_remote_inspect.go:20-27` ->
     `cmd/ws-mcp/lock_remote_worker.go:508-519`) fails with 409 if the remote
     host is offline or the domain already vanished (`os.ErrNotExist` is
     untyped on the wire as a generic remote error). Even on success,
     `CommitLockFence` (`internal/execjob/hosted_lock_outcome.go:128-162`) sets
     only `LockOutcome=fenced` and never writes `remote_cleanup_state="acked"`.
   - `POST /shutdown/all` (`internal/wsdashboard/daemon_http.go:330-410` ->
     `internal/holderhub/operations.go:504-651` ->
     `internal/execjob/hosted_lock_stop.go:35-99` ->
     `internal/wslockview/domain.go:76-94`) scans all retained terminal rows
     and returns 409 on any empty `remote_cleanup_state`. Because
     `Hub.StopAllFenced` returns early at `operations.go:596-598` before
     generation shutdown, prior-minor core/shard generations remain alive and
     cutover aborts.
   - Shipped `0.55.12` (`3eaa55f7`) has no shutdown-all override:
     `3eaa55f7:agents-plugin-tool/internal/wsdashboard/daemon_http.go#L330-L407`
     reads neither body options nor query parameters and returns 409 on survivors.
     Its operator fence commits only the fenced outcome, not cleanup proof
     (`3eaa55f7:agents-plugin-tool/internal/execjob/hosted_lock_outcome.go#L128-L162`).
     The existing controller `POST /locks/wake` does call `RecordRemoteCleanup`
     (`3eaa55f7:agents-plugin-tool/internal/wsdashboard/lock_wake_route.go#L152-L160`);
     therefore "zero HTTP API to mark acked" was too broad. A new daemon's
     fixes do not change the already-running legacy daemon's shutdown handler.
   - Observability gaps compounded diagnosis:
     `desktop/electron/full-stop-diagnostics.cjs:134-141,189-191`
     (`SAFE_PREFIXES`) stripped everything after `the locked job's containment
     domain is not proven empty`, even in `shell.log`, hiding the remote
     profile name and reason. The current tree already logs bounded sanitized
     per-item metadata before the aggregate 409 summary via
     `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L392-L400` and
     `agents-plugin-tool/internal/wsdashboard/full_stop_diagnostics.go#L34-L85`;
     its projection lacks `lock_profile` and `remote_cleanup_state`.

Historical classification evidence (read-only `git show 3eaa55f7:<path>`):
`GET /api/locks` is local-viewer gated and same-origin/cross-site checked;
its default response includes history
(`3eaa55f7:agents-plugin-tool/internal/wsdashboard/lock_routes.go#L66-L112`).
History items expose `attempt_id`, `profile`, `exec_id`, terminal outcome as
`state`, and result timing, outside `Info.Session`
(`3eaa55f7:agents-plugin-tool/internal/wsdashboard/lock_view.go#L88-L143,L474-L500`).
The schema has no `remote_cleanup_state`. The exec HUD also exposes job
`state` and `lock_profile`, but neither lock-domain identity nor cleanup state
(`3eaa55f7:agents-plugin-tool/internal/wsdashboard/exec_hud.go#L104-L145`).
Thus the earlier assertion that no legacy API exposes terminal-state evidence
outside `Info.Session` was too strong. These views provide correlation evidence;
missing history alone proves neither terminal state nor remote cleanup.
The conservative classifier is specified in (6407); these history fields do
not constitute cleanup proof and must never be used to synthesize an Ack.

This ticket ships together in `v0.56.0-canary.4` as a single bounded phase.

## Decisions

### (6404)=a - Guided `0.56` Desktop cutover rescue for shipped `0.55.x` daemons hitting remote-unacked 409

- When `POST /shutdown/all` against a `0.55.x` daemon returns 409 and 100% of
  `remaining[]` items are un-acked terminal remote-profile lock rows (zero
  live local sessions, zero local containment-domain blockers, zero
  unknown/attached holders), Desktop presents an explicit user confirmation
  modal identifying the unverified remote lock count and safe profile names
  and offering a clear Continue / Cancel choice.
- On user confirmation, Desktop stops any remaining live non-lock holders on
  the live `0.55.x` daemon via `POST /holders/<id>/stop` (loopback + `Origin`
  + localhost cookie per `internal/wsdashboard/holders.go:169-206` and the
  existing `browserCookie()` helper) so `0.55.x` stops/acks them while alive,
  drains the `0.55.x` daemon via `POST /shutdown` + `waitStopped`, then
  launches the staged `0.56` daemon with `--cutover-stop-holders` (already
  wired via `desktop/electron/runtime-manager.cjs:293-301` ->
  `desktop/electron/daemon-launch.cjs:56,77`).
- Defense-in-depth in the `0.56` daemon
  (`internal/holderhub/cutover_stop.go:34-68` /
  `internal/holderhub/preflight.go:339-345`): in explicit
  `--cutover-stop-holders` mode only, when retiring prior-minor (`0.55`)
  generation services whose owning `0.55` daemon is OS-proven dead, do not
  deadlock waiting for the dead daemon's consumer Ack on exited-unacked
  children before calling `Client.Shutdown`, so `preflight` passes on the
  first try and zero `0.55` processes survive cutover. This strictly preserves
  the Row 63 clean-Core / 3-process invariant.
- Rejected: shipping a prerequisite `0.55.13` patch alone (`(6404)=b`, still
  fails direct `0.55.12 -> 0.56.0` upgraders); manual local DB cleanup only
  (`(6404)=c`, leaves downstream `0.55.12` users blocked for 14 days).

### (6405)=a - `0.56.0` daemon remote cleanup proof durability + fail-closed default with explicit operator override

- Fix `POST /api/locks/fence` remote proof: propagate a typed not-found error
  sentinel when remote `Lock.Fence` returns `os.ErrNotExist`
  (`cmd/ws-mcp/lock_remote_worker.go:514-517` ->
  `cmd/ws-mcp/lock_remote_inspect.go:129-137` ->
  `internal/wsdashboard/lock_routes.go:120-168`), treat remote not-found as
  proven empty, and persist `remote_cleanup_state="acked"` + sync projector
  proof via `CommitLockFence` / `RecordRemoteCleanup` on both successful
  remote fence and confirmed remote not-found.
- Fix remote completion ack durability (about 1.8% wake-drop gap): make
  terminal cleanup-ack wake delivery synchronous with bounded retry, never
  overwritten in a single-slot latest-only buffer by non-terminal wakes or
  lost without awaiting daemon 204 before controller exit in
  `cmd/ws-mcp/lock_wake.go`, `cmd/ws-mcp/lock_remote_controller.go`, and
  `internal/execjob/hosted_lock_cleanup.go`.
- Explicit opt-in override on `0.56` `POST /shutdown/all`: keep the fail-closed
  default; add the optional additive query parameter
  `?ignore_unverified_remote=1` (`internal/wsdashboard/daemon_http.go` ->
  `internal/holderhub/operations.go` ->
  `internal/execjob/hosted_lock_stop.go`) that skips only rows matching
  `LockProfile != "" && KnownTerminalState && RemoteCleanupState == ""` (never live
  holders, running remote jobs, or local containment domains). In `0.56`
  Desktop (`runtime-manager.cjs`, `close.cjs`, `daemon-endpoint.cjs`), gate
  this parameter on daemon `/health` version `>= 0.56` and send it only after
  the explicit user confirmation modal when 100% of 409 `remaining[]` items
  are un-acked terminal remote-profile locks.
- Rejected: making terminal remote rows warn-only unconditionally
  (`(6405)=b`, relaxes the safety barrier for freshly crashed remote builds);
  keeping an un-escapable 409 with ack fixes only (`(6405)=c`, still traps
  users off-VPN / after unexpected loss for 14 days).

### (6406)=a - Scope boundary and observability

- Fix both observability gaps in this ticket: (1) in
  `desktop/electron/full-stop-diagnostics.cjs`, allowlist and preserve
  structured remote-profile classification (`isSafeToken`-validated profile
  token + remote-cleanup-unrecorded / not-acknowledged reason) in `shell.log`
  and dialog while strictly forbidding reading/leaking `Info.Session`
  tokens/capabilities; (2) in `internal/wsdashboard/daemon_http.go`, log
  per-item sanitized `id`, `lock_domain`, `lock_profile`, and
  `remote_cleanup_state` on 409 `full stop incomplete` to `dashboard.log`
  with zero tokens/secrets.
- Out of scope (deferred to a separate follow-up ticket per `(6406)=a`):
  Windows local `wslock.Lock.peers` Job Object handle-cache Catch-22
  (`internal/wslock/lock.go:392-398`); NSIS `CloseRunningApp` hardening
  (handled in parallel sibling ticket
  `261221-bug-win-nsis-close-running-app-hardening-and-logging`).

### Compatibility Tier Verdict (T0 / T1 - no new T3 boundary)

- `remote_cleanup_state="acked"` written by `POST /api/locks/fence` and the
  hardened terminal wake: **T0 transparent** (`remote_cleanup_state` column
  already exists in `0.55.12` since `2a20eed353`,
  `internal/execjob/hosted_store.go:83`, and `0.55.12` reads `"acked"`
  normally).
- `POST /shutdown/all?ignore_unverified_remote=1`: **T0 transparent**
  (`0.55.12` `handleShutdownAll` ignores unread query params and stays
  fail-closed 409; Desktop explicitly gates on `/health` version `>= 0.56`).
- `full-stop-diagnostics.cjs` remote-profile/reason display and
  `dashboard.log` 409 summary: **T1 display-degraded** (additive diagnostic
  formatting; strict token/capability allowlist preserved).
- `0.56` Desktop `0.55.x` rescue drain + `--cutover-stop-holders`
  prior-minor retirement: **stays inside the existing Owner-approved Row 63
  T3 boundary** (`ai-docs/manuals/release-compatibility.md` Row 63,
  `261217-feat-core-holder-multitenant-shard-service`); introduces no new
  wire/store T3 break and preserves the 3-process clean-Core budget.

### (6407) [technical, auto-confirmed from populator decision gap] - Conservative legacy rescue classification

- Correlate every original 409 remaining item by exact nonempty `lock_domain` to exactly one `GET /api/locks` history `attempt_id`, never by holder-ID syntax or `Info.Session`. Require a nonempty safe profile token matching the Go-quoted profile in the full exact containment-error suffix: `cleanup is not durably recorded` or `cleanup has not been acknowledged`. Accept only history outcomes `pass|fail|timeout|fenced|stopped|cancelled` with nonempty `exec_id` and positive `finished_at`. Exclude `released`, active/queued matches, attached holders and all missing, duplicate, malformed, truncated, unknown or inconsistent evidence; the raw remaining count must equal the completely classified count.
- Use authenticated bounded same-origin reads against the same daemon identity; retain existing response/log bounds. Revalidate after consent and before destructive rescue; a changed daemon, changed blockers, or failed evidence read aborts. Extract only needed allowlisted fields; never read `Info.Session`, log raw lock-history bodies, or infer cleanup proof from terminal history. Neither error suffix proves a persisted empty cleanup column; it identifies unavailable proof only. The rescue bypass remains explicit operator consent, never a fabricated Ack or database rewrite.
- Evidence: shipped `3eaa55f7:agents-plugin-tool/internal/execjob/hosted_lock_stop.go#L63-L84`; `hosted_lock_outcome.go#L100-L107`; `internal/wsdashboard/lock_history.go#L103-L109`; `lock_view.go#L474-L500`; `internal/wslockview/domain.go#L76-L94` (all beneath `agents-plugin-tool/`).
- Rejected: suffix-only classification, holder-ID heuristics, or assuming missing history is terminal, which cannot establish the confirmed all-terminal remote-only safety condition. Correlation is conservative and may refuse valid rows whose history was pruned; this uncertainty stays fail-closed.

### (6408) [technical, auto-confirmed from populator decision gap] - Frozen legacy acceptance

- Require native Windows cutover acceptance from shipped `0.55.12` (`3eaa55f7`) to the staged `v0.56.0-canary.4` payload, plus the incident `0.55.13-dev` baseline when available. Record exact binary hashes and versions. Test both explicit consent and cancellation, mixed/unknown blockers, daemon drain, and zero surviving prior-minor processes. Rejected: `0.55.13-dev`-only acceptance, which cannot establish the explicitly confirmed direct-upgrade promise for shipped `0.55.12`.

### (6409) [technical, auto-confirmed reviewer autonomous] - Known terminal override states

- Implement (6405)'s terminal-only condition with explicit persisted states `exited|stopped|failed|lost|timed_out`, not `HostedJobRow.Terminal()` alone: that helper accepts empty/unknown states. Require a durable known job row; reject orphan-only rows, running rows and unknown states even with a nonempty remote profile. Rejected: the literal helper predicate, which could bypass the confirmed unknown-holder protection (`hosted_types.go#L13-L31,L129-L130`; `hosted_lock_stop.go#L22-L32`, beneath `agents-plugin-tool/internal/execjob/`).

### (6410) [technical, auto-confirmed reviewer autonomous] - Existing terminal wake response

- Await the existing HTTP `204 No Content` wake success contract after durable proof publication; retain synchronous bounded retries for delivery or persistence failure. Rejected: requiring HTTP 200, which rejects the existing successful route (`agents-plugin-tool/internal/wsdashboard/lock_wake.go#L79-L82`). This corrects a status-code fact without changing the confirmed delivery guarantee.

### (6411) [announced, Owner-confirmed 2026-12-21: `6411=ok`] - Scoped dead-owner retirement supersession

- Supersedes `261221-feat-056-cutover-modal-and-holder-stop` / `e3643c5b7ee4`: solely the prohibition on destructive retirement before consumer Ack for exited-unacked children belonging to an OS-proven-dead `0.55` daemon in explicit `--cutover-stop-holders` mode, to complete the approved (6404)=a legacy rescue. Never fabricate Ack; live or indeterminate owners and all other result-preservation cases remain protected.
- Authority: Owner-confirmed (6404)=a and explicit acknowledgement `6411=ok` through the lead. Rejected: retaining the previous blanket prohibition in this narrow case, which contradicts the approved legacy rescue.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Reference manuals: `ai-docs/manuals/release-compatibility.md`,
  `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`,
  `ai-docs/manuals/shipped-surface-boundary.md`, and
  `ai-docs/manuals/ws-mcp.md`. Refer only to generic remote SSH lock profiles;
  never hardcode machine-local SSH profile names.
- Strict redaction invariant: never read or log `Info.Session`
  capability/cancel tokens in `full-stop-diagnostics.cjs`, UI modals,
  `shell.log`, or `dashboard.log`.
- Never bypass fail-closed protection when any `remaining[]` item is a live
  local holder, attached session, local containment domain, or non-remote-unacked
  error.
- All new/modified Go tests must obey `ai-docs/manuals/testing.md` (unified
  `wstestutil.Wait*`, no raw `time.Sleep`/deadline loops, OS/CI parity guards).
- Keep existing fail-closed unit tests
  (`TestHostedLockSurvivorProbeIncludesTerminalRows`,
  `hosted_lock_cleanup_durable_gate_test.go`) passing under default
  `POST /shutdown/all` (no override flag), and add targeted tests for
  `?ignore_unverified_remote=1`, remote fence `ErrNotExist` -> `acked`,
  synchronous/retried terminal wake with HTTP 204 success and persistence-failure
  retry / exhaustion coverage, `StopPriorMinorHolders` dead-owner
  retirement, Desktop `0.55.x` guided rescue, and
  `full-stop-diagnostics.cjs` safe remote-profile rendering + redaction.

## Prior Decisions

- 261221-bug-desktop-canary-update-feed-and-cutover-409-observability (2026-12-21, commit): "Pre-authorized Win11 v0.56.0-canary.3 bundle Slot 2/2 ((6374)=a, plus auto-confirmed (6385)-(6393); T0 compatibility verified)." — bearing: supports
- 08a7857c2127 (2026-12-21, commit): "accept only exact existing closed-set bare code classification outputs as fixed points" — bearing: constrains
- 261221-feat-056-cutover-modal-and-holder-stop (2026-12-21, commit): "never issue Ack (server Ack checks only exited state, so starter Ack would fabricate proof)" — bearing: constrains
- 261221-feat-056 (2026-12-21, commit): "a holder with a pre-existing exited-unacked result now refuses intact with no orphan stop of siblings" — bearing: constrains
- 66ddb6761f90 (2026-12-21, commit): "Alternatives rejected: classifying/exempting the cutover call site in the guard (weakens the spawn-authority invariant)" — bearing: constrains
- 261212-feat-exec-hud-incremental-updates (2026-12-12, commit): "preserve full startup seeding, incremental sink publication" — bearing: constrains
- a19b6b2714b3 (2026-12-08, commit): "all cleanup proof paths must remain fail-closed until their terminal Put succeeds, including proof received before exit and never_started rejection." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/runtime-manager.cjs; cmd/ws-mcp/lock_wake.go; internal/execjob/hosted_lock_cleanup.go; internal/holderhub/cutover_stop.go, all beneath agents-plugin-tool/ |
| scope.surface | cross-module | Desktop, daemon shutdown HTTP, remote worker/controller protocol, hosted persistence and holderhub retirement |
| scope.new_public_symbol | unknown | Typed remote not-found sentinel is planned; exported name and package are not specified |
| scope.new_type_contract | yes | Typed remote not-found propagation and additive shutdown/all ignore_unverified_remote query contract |
| scope.test_surface | existing | agents-plugin-tool/internal/execjob/hosted_lock_stop_test.go; hosted_lock_cleanup_durable_gate_test.go; desktop/test/full-stop-diagnostics.test.cjs; internal/wstestutil/testwait_guard_test.go |
| complexity.reuse_points | confirmed | CommitLockFence, RecordRemoteCleanup, StopPriorMinorHolders, existing Desktop cutover flow and diagnostic projections |
| complexity.side_effect_risk | high | Explicit consent can drain a daemon and retire prior-minor holder generations while remote proof remains unavailable |
| risk.correctness | high | Override classification must exclude running remote jobs and preserve durable proof publication ordering |
| risk.fit | high | Retirement changes touch existing exited-unacked preservation and clean-Core invariants across modules |
| risk.test | high | Requires loss/retry persistence cases, legacy 0.55.12 wire coverage and native Windows cutover verification |
| risk.security_or_contract | high | Authenticated stop endpoints, capability redaction, remote proof sentinel and explicit safety override |

## Phases

### Phase 1: Rescue, durability, override, and observability (ship in `v0.56.0-canary.4`)

- Desktop guided `0.55.x` rescue: apply (6407) complete-match classification
  and post-consent revalidation; confirmation modal on 100% remote-unacked
  409, live non-lock holder stop on the `0.55.x` daemon, daemon drain,
  then staged `0.56` launch with `--cutover-stop-holders`.
- `0.56` daemon defense-in-depth: `StopPriorMinorHolders` dead-owner
  retirement must not deadlock on the dead daemon's consumer Ack before
  `Client.Shutdown`.
- Remote fence proof: typed not-found sentinel, remote not-found treated as
  proven empty, and `remote_cleanup_state="acked"` persisted on fence success
  and confirmed not-found.
- Terminal wake durability: synchronous bounded-retry delivery of terminal
  cleanup-ack wakes, awaited to daemon 204 No Content before controller exit.
- Fail-closed `POST /shutdown/all` default plus gated
  `?ignore_unverified_remote=1` override for un-acked terminal remote-profile
  rows only using (6409) known durable terminal states (exclude orphan/unknown
  rows), gated on `/health` version `>= 0.56` and the confirmation modal.
- Observability: structured safe remote-profile/reason preservation in
  `full-stop-diagnostics.cjs` (`shell.log` + dialog) and per-item sanitized
  409 logging in `daemon_http.go` (`dashboard.log`), with zero tokens/secrets.

#### Verification

- Targeted Go tests across `./internal/execjob`, `./internal/wslockview`,
  `./internal/wsdashboard`, `./internal/holderhub`, and `./cmd/ws-mcp`
  plus `./internal/wstestutil` for `TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards` (defined in
  `agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98` and
  `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`).
- Desktop unit tests: `npm test` in `agents-plugin-tool/desktop` covering
  `full-stop-diagnostics`, `daemon-endpoint`, `runtime-manager`, and `close`
  cutover/full-quit rescue, version gating, and strict redaction. Include
  frozen legacy 409/history fixtures for (6407): all accepted terminal outcomes,
  released/active/queued exclusion, missing/duplicate/mismatched history,
  malformed or truncated reads, mixed local/attached blockers, consent-time
  changes and daemon replacement. Prove no Session access or synthetic Ack.
- Real Windows 11 end-to-end `0.55.12 -> v0.56.0-canary.4` cutover
  acceptance is required per (6408), including exact binary hashes, consent /
  cancel, mixed / unknown blockers, drain, and zero surviving prior-minor
  processes. Repeat with incident `0.55.13-dev` when available.
