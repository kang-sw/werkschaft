---
title: 전환 409 원격 잠금 구제·0.55.12 안전 전환·정리 확인 영속화 및 관측성 보강
related:
  261221-bug-desktop-canary-update-feed-and-cutover-409-observability: follow-up extending 409 observability and solving the remote-lock cutover failure it surfaced
  261217-feat-core-holder-multitenant-shard-service: preserves Row 63 clean-Core and 3-process T3 boundary during 0.55->0.56 cutover
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5de664f3b6f97b70
sage-review-completeness-reviewed: 53f2532fbffc5431
completed: 2026-12-21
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

Office Main's read-only dry run against the live `0.55.13-dev` daemon at
Desktop candidate `1d0b50b88558` exposed two independent failures in (6407).
`GET /api/locks` returned about 2.1 MB (1,257 history entries), exceeding
the 1 MiB `RESCUE_MAX_BYTES` limit before classification. The seven-day
`exec-lock-history.db` window had also pruned three of ten unacknowledged
December 13 rows. Even a larger read limit would leave the 1:1 join incomplete.

Shipped `0.55.12` checks the decoded value of `history` against literal `0`
(`false` still includes history). With `GET /api/locks?history=0` the view
skips the history snapshot and history-based layout, returns `history: []`,
and retains the summary and current `active` and `queued` records. Each
`attempt_id` names a domain and `profile` is empty for local work or names
the remote profile. See `3eaa55f7:agents-plugin-tool/internal/wsdashboard/lock_routes.go:103-111`
and `3eaa55f7:agents-plugin-tool/internal/wsdashboard/lock_view.go:88-124,179-194,235-245,334-340,373-471,474-501`.

This ticket ships together in `v0.56.0-canary.4` as a single bounded phase.

## Decisions

### (6404)=a - Guided `0.56` Desktop cutover rescue for shipped `0.55.x` daemons hitting remote-unacked 409

- When `POST /shutdown/all` against a `0.55.x` daemon returns 409 during
  cutover, require every original `remaining[]` item and the live evidence
  to pass (6427)=a. Desktop presents a second explicit Continue / Cancel
  modal with the unverified lock count, safe profile names and warning
  “Unverified remote work may still run.”
- After confirmation and revalidation, Desktop stops only verified running
  PTY residuals via `POST /holders/<id>/stop` on
  the live `0.55.x` daemon (loopback + `Origin`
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

### (6407) - Legacy history correlation superseded by (6427)=a

- Retire the exact 1:1 terminal history join. Keep complete classification of
  the original 409, bounded authenticated same-origin reads, explicit consent,
  owner revalidation and strict redaction. Missing history proves neither
  termination nor cleanup. Never infer eligibility from holder-ID syntax,
  synthesize Ack, rewrite the database or log raw responses.

### (6427)=a - Legacy cutover using the current lock view

Owner confirmed on `office-056-upgrade` on 2026-12-21. Only the Desktop
`0.55.x` cutover path changes. The following checks must all pass.

- Require a nonempty 409 `remaining[]` with every original row classified.
  Keep `hasFrozenLockShape` with `attached === false`, no PID, child or
  cause, no live protocol or start time, and `restart_safe` false or absent.
  Frozen `protocol` and `started_at` can be zero or absent
  (`3eaa55f7:agents-plugin-tool/internal/wsholder/manager.go:104-120`).
  Require a unique exact UUID `lock_domain` (reject case collisions), a
  bounded unique `id`, no modern remote proof fields and the exact containment
  error with a safe quoted non-`local` remote profile ending in
  `cleanup is not durably recorded` or `cleanup has not been acknowledged`.
- Require HTTP 200 and a valid JSON object within `RESCUE_MAX_BYTES` from
  `GET /api/locks?history=0`. Require absent or empty-string `error`, a
  `summary` object with strictly numeric `remote_active === 0`, and both
  `active` and `queued` arrays. Every entry must be a record with a valid
  UUID `attempt_id` and `profile === ""`. Reject any domain matching a 409
  blocker, including case variants, and any remote entry even on an
  unrelated domain. Never consult history for eligibility.
- Keep the complete `/holders` census (`incomplete` false or absent, lock IDs
  absent or frozen, only verified running PTY residuals) and verified owner
  proof from `/health` (normalized `0.55.<patch>`, 64 lowercase hex digits
  for `content_hash`, valid `pid`). After consent revalidate identity, proof,
  census and the current lock view before any destructive request. After
  any verified PTY stops and census check, repeat unflagged
  `POST /shutdown/all`. A repeated 409 requires a fresh passing lock view
  and `sameEvidence` for every blocker before the `POST /shutdown` upgrade
  drain. Fail closed on changed or unavailable evidence. Keep the OS death
  check and (6411) retirement boundary. No legacy override flag.
- The current view excludes visible conflicts. Remote work can still run
  without verified cleanup, which is why (6404) requires separate consent.
  The `0.56+` path retains its existing `?history=0` checks and (6409)
  durable terminal gate. No wire or store change.

### (6408) [technical, auto-confirmed from populator decision gap] - Frozen legacy acceptance

- Require native Windows 11 cutover from shipped `0.55.12` (`3eaa55f7`) to
  staged `v0.56.0-canary.4`. Record exact versions and binary hashes. Repeat
  with the incident `0.55.13-dev` when available. That build alone cannot
  establish the shipped direct upgrade.
- Verify successful consent, drain and zero surviving prior-minor processes
  with unacknowledged remote rows aged out of history (>7 days) and default
  history larger than 1 MiB. Confirm all legacy lock reads use
  `?history=0` and return `history: []` within the original limit.
- Verify refusal on cancellation, mixed or unknown blockers, any matching
  active or queued domain (including case variants), missing, malformed or
  nonzero `summary.remote_active`, any nonempty profile in either array,
  malformed entries, invalid or oversized responses, changed evidence or
  invalid owner proof. No rescue drain or flagged launch on refusal.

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

- R2 after `1d0b50b885584eeae4d03588085ad5315557f149` is limited to this
  ready ticket and the Desktop files named in Phase 1 and Verification.
  Zero `.go` changes. Retain the macOS Go `-race` verification at that head
  and the ThinkPad Windows 11 Go/binary build baseline.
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

- Desktop R2 under `agents-plugin-tool/desktop/electron/` implements
  (6427)=a for (6404). In `daemon-endpoint.cjs`, use the literal
  `GET /api/locks?history=0` for inspection, resume and the 409 recheck.
  Replace the legacy history join in `historyMatchesPlan`. In
  `remote-lock-rescue.cjs`, remove `correlateHistory` and
  `ACCEPTED_HISTORY_OUTCOMES`. Use the same live checks on every legacy
  read. Remove history-only requirements for `execId`, `outcome` and
  `finishedAt` from evidence, plan validation and comparison. Preserve exact
  blocker identity, profile, reason and count through `sameEvidence`.
  Keep the second modal, verified PTY stops, drain, death check and staged
  `0.56` launch with `--cutover-stop-holders`.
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
- In `agents-plugin-tool/desktop/test/` update
  `remote-lock-rescue.test.cjs`, `remote-lock-cutover.test.cjs`,
  `daemon-endpoint.test.cjs`, `runtime-manager.test.cjs` and
  `fixtures/legacy-05512-locks.json`. Replace the old join assertions with
  (6408)'s positive and negative cases. Assert the exact request on every
  legacy read, including post-consent revalidation. Exercise both arrays,
  malformed or missing fields, string `"0"`, nonempty `error`, truncated
  JSON and responses over 1 MiB. Keep mixed/local/attached, census, changed
  blocker, owner replacement, cancellation, modern cutover/full-quit and
  redaction coverage. Prove no `Info.Session` access or synthetic Ack.
- Run Desktop `npm test` with zero warnings, the Chromium toast check if
  touched, `git diff --check` and `ws/tickets.verify`. Verify
  `git diff --name-only 1d0b50b885584eeae4d03588085ad5315557f149..HEAD`
  lists only this ticket and `agents-plugin-tool/desktop/` files with zero
  `.go` files. Record fresh 4/4 `:large` read-only review receipts for
  `55d290e0a5ae4fb414f75cd9119b157cc32fd1d7..<new_head>`.
- Complete the native Windows 11 acceptance in (6408).

### Result (043de038294d) - 2026-12-21

The reviewed implementation spans `55d290e0a5ae..043de038294d`.

- R1 at `1d0b50b885584eeae4d03588085ad5315557f149` delivered the Go and
  Desktop changes. Remote fences persist proof on success or confirmed
  absence. Terminal wakes retry until HTTP 204 or bounded exhaustion.
  Default shutdown still refuses unverified cleanup. The modern override
  requires consent and a durable known-terminal row. Diagnostics exclude
  `Info.Session`. Prior-minor retirement under (6411) requires OS proof of
  owner death and never fabricates an Ack.
- The Owner confirmed (6427)=a in ticket revision
  `943a51a0c553d6f40fdd8e89209dc9ae621c22d1` after the live dry run exposed
  oversized responses and pruned history. Desktop-only R2 at
  `043de038294d25531a035ae3bed948f745287362` checks the current lock view
  with `?history=0` at inspection, after consent and on the repeated 409.
  The 1 MiB bound, second warning, exact blocker comparison and owner checks
  remain in force. The eight changed paths since `1d0b50b88558` comprise
  the revised ticket and seven Desktop files, with zero `.go` changes.

#### macOS verification

The R1 Go `-race` baseline at `1d0b50b88558` remains valid for R2.
All commands exited 0 with zero failures and zero warnings.

| Package or selector | Passed | Skipped |
|---|---:|---:|
| `cmd/ws-mcp` | 1,857 | 11 |
| `wsdashboard` | 8,862 | 8 |
| `execjob` | 1,161 | 5 |
| `wslockremote` | 1,881 | 0 |
| `wsholdergo` | 591 | 0 |
| `holderhub` | 340 | 0 |
| `wslockview` | 131 | 0 |
| `wsholder` | 121 | 1 |
| `wslock` fence tests | 16 | 0 |
| `wstestutil` wait and Windows static guards | 4 | 0 |

The guard selector `TestTestwaitRatchet|TestWindowsTestStaticGuards`
passed 4/4. At `043de038294d`, Desktop `npm test` passed 1,012 of 1,018
with 0 failures, 6 skips and 0 warnings in 7.41s. The separate Chromium
toast check passed 1/1 in 0.51s with 0 warnings.

#### Independent review

All four fresh same-daemon `read-only` `:large` receipts were clean for
`55d290e0a5ae4fb414f75cd9119b157cc32fd1d7..043de038294d25531a035ae3bed948f745287362`.
No review findings remain.

| Review | Reviewer | Receipt time (UTC) |
|---|---|---|
| Correctness | `id:fanfarelassosubmarineroundish` | `2026-12-21T07:55:14Z` |
| Fit | `id:prowesslimitdeceasedcorrosive` | `2026-12-21T07:52:50Z` |
| Test | `id:fogdonorbalancingmountain` | `2026-12-21T07:53:51Z` |
| Performance | `id:unloadersketchbroadsideappointee` | `2026-12-21T07:56:33Z` |

#### Native Windows 11 acceptance

The lead reported that ThinkPad acceptance passed for both legacy versions.

   - Verbatim Native Windows 11 `(6408)` + `(6427)=a` R2 Acceptance Evidence (ThinkPad `ki608@192.168.33.6`, preserving R1 Win11 Go suites baseline at `1d0b50b88558`):
     - Commit: `043de038294d25531a035ae3bed948f745287362` (exact 8-file zero-Go delta over `1d0b50b885584eeae4d03588085ad5315557f149`).
     - Win11 Desktop `npm test`: exit 0, `31.22s`, `1018` tests -> `999 pass / 0 fail / 19 skipped / 0 todo`, 0 warnings (incl. `daemon-endpoint.test.cjs` 37/0, `remote-lock-rescue.test.cjs` 13/0, `remote-lock-cutover.test.cjs` 9/0, `runtime-manager.test.cjs` 73/0, plus native Win suites: `bridge-nsh` 29/0, `package-win` 17/0, `update-install` 16/0, `update-portable` 10/0, `windows-version-info` 2/0, `shell-install-recovery` 6/0, `startup-sweep` 23/0, `close` 23/0, `full-stop-diagnostics` 29/0, `main` 55/0).
     - Validated Win11 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64` `ws-mcp.exe` binaries:
       - `0.55.12` (`3eaa55f757e96c5be03099d0af269affbd5f560b`): `109,259,264` B, SHA-256 `77d118002945c01977f0f1c029ee24b7e2c964e33fb3a1fee5291f1f8895caf6`
       - `0.55.13-dev` (`ff79ace4ab55b52b8d7a8bcd2e1ecddba1ed6b33`): `109,884,416` B, SHA-256 `69ed6a36629addb23ad52834d78103385f4012f870125df50a220f0975dd8bbb`
       - `0.56.0-canary.4` (`043de038294d25531a035ae3bed948f745287362`): `113,668,096` B, SHA-256 `3e7d248046f8a4fb63ab98a05c5404c35c3d369435fa7cf9626ac7824fb27f68`
     - Positive E2E (`0.55.12 -> 0.56.0-canary.4`): seeded >7d aged-out unacked remote blocker absent from `exec-lock-history.db` + 2,500 history rows + live PTY holder; live `GET /api/locks` = `3,769,563` B (> 1 MiB) vs live `GET /api/locks?history=0` = `394` B (`history: []`, `summary.remote_active === 0`). Cancel refused cleanly (0 drains, 0 flagged launches, floor `[0, 55]`, `0.55.12` alive). Continue hit literal `GET /api/locks?history=0` x3 (HTTP 200), 1 `POST /shutdown` drain (HTTP 202), 1 `--cutover-stop-holders` launch FIRST-TRY PASS, floor -> `[0, 56]`, 0 surviving `0.55` processes, Row 63 = `1`, 0 secret leaks.
     - Positive E2E (`0.55.13-dev -> 0.56.0-canary.4`): seeded >7d aged-out unacked remote blocker + 2,500 history rows + live PTY holder; live `GET /api/locks` = `3,777,063` B (> 1 MiB) vs live `GET /api/locks?history=0` = `394` B. Cancel + Continue FIRST-TRY PASS (3x `?history=0`, 1 drain, 1 flagged launch, floor -> `[0, 56]`, 0 surviving `0.55` processes, Row 63 = `1`, 0 secret leaks).
     - Negative Fail-Closed E2E (`0.55.12`): live active remote lock via `POST /locks/wake` (`summary.remote_active === 1` on `GET /api/locks?history=0`) + aged-out blocker + live PTY holder -> Desktop refused rescue (`refusalCode: "cutover-holders-active"`, `rescue_prompt_shown: false`, 0 drains, 0 flagged launches, `0.55.12` stayed alive).
     - Cleanup: ThinkPad temp dir deleted, zero leftover `ws-mcp*` processes, checkout clean, `dogfood_surprises: none`.
