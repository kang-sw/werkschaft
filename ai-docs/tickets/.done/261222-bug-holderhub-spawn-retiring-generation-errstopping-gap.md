---
title: "holderhub Launch→Spawn 예약 인계 구간 retiring 세대 ErrStopping 갭 수정"
related:
  261222-bug-holderhub-retiring-generation-errstopping-race: predecessor (Part 1 closed pre-RPC LaunchShard/launchManaged TOCTOU; this ticket closes the Launch-to-Spawn reservation handoff gap reproduced live in Home Canary #52 as Dogfood #260)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: cb0f54ae9230ffa2
completed: 2026-12-22
---

# Fix holderhub Launch-to-Spawn Retiring-Generation ErrStopping Gap

## Background

During Home Mac Canary #52 live verification of `261222-bug-holderhub-retiring-generation-errstopping-race` (Part 1, landed at `86f72650d967`, daemon PID `97679`, both AGY and Codex multiplexers active), an immediate post-reload `codex.small` launch still failed with:

```text
start codex: every session holder is being stopped; no new one starts
```

(Observed at `2026-12-21T19:35:25.822Z` on PID `97679`; logged as Dogfood `#260`.)

Root-cause investigation on `86f72650d967` identified the unclosed Part-2 race window between `Launch*` returning a reserved holder ID and the caller entering `Hub.Spawn`:

1. **Unpinned reservation handoff (`CoreShardHost.LaunchShard` and `Hub.launchManaged`):** Part 1 closed the pre-RPC TOCTOU window while `LaunchShard` (`internal/holderhub/core_shards.go`) or `Hub.LaunchWith`/`Hub.Launch` -> `launchManaged` (`internal/holderhub/hub.go`) holds `g.inflight++`. On success, both paths publish a reserved `entry` and return `e.id`, immediately executing `defer h.endAdmission(g)` which drops `g.inflight` back to `0`. No admission pin survives on the reservation while the caller performs pre-`Spawn` work (`wsagent` audit/env setup in `internal/wsagent/holder.go`, `dashboard` terminal setup in `terminals.go`, `execjob` holder persistence to disk in `hosted_launch.go`, or `wsdashboard/account_pi_login.go`).
2. **Post-reload retirement sweep enters the gap:** Because every retirement gate checks `g.inflight == 0` (`retireNamespace` in `internal/holderhub/operations.go`, `coreShardReadyForShutdown` in `core_shard_retirement.go`, `shardReadyForShutdown` in `shard_retirement.go`), the retirement sweep observes `g.inflight == 0` on the old-hash generation, sets `g.retiring = true`, and (on Core-capable shards) can locally delete the reserved entry via `retireEntryLocked` before shutting down the retiring generation.
3. **Conflated `ErrStopping` in `Hub.Spawn` and missing non-shard retry:** When the caller subsequently enters `Hub.Spawn` (`internal/holderhub/hub.go`):
   - If the entry is still present while `g.retiring == true` (or the generation was replaced), `Hub.Spawn` conflates `h.stopping || h.closed || h.entries[id] != e || h.generations[g.record.ID] != g || g.retiring` into `wsholder.ErrStopping` even when `!h.stopping && !h.closed`.
   - `wsagent`'s `holderChild.spawn` wraps it as `"start %s: %w"` (`"start codex: ..."`), and `shardAdmissionRetryable` explicitly treats `wsholder.ErrStopping` as non-retryable.
   - If the sweep already deleted the reserved entry, `Hub.Spawn` returns `wsholder.ErrUnknownHolder`, which is also non-retryable.
   - On the non-shard `wsagent` path (`LaunchWith` -> `spawn`), there is no pre-admission retry loop at all.
   - Direct `Hub.Spawn` callers (`wsdashboard/terminals.go`, `execjob/hosted_launch.go`, `wsdashboard/account_pi_login.go`) have no retry loop and (in `execjob`) persist the reserved holder ID before calling `Spawn` when `BindJob != nil` (agents-plugin-tool/internal/execjob/hosted_launch.go#L315-L330).

## Verified Source Facts

Source inspected read-only at /Users/kang-sw/devenv; HEAD verified as 86f72650d967ccbad66f5e390f12dc86c8bbb76f on 2026-12-22. Paths below are relative to that checkout.

- Both launch paths release admission on return: agents-plugin-tool/internal/holderhub/core_shards.go#L230-L267 and agents-plugin-tool/internal/holderhub/hub.go#L645-L670. No pendingSpawn field exists at this revision (bounded rg search in internal/holderhub).
- Hub.Spawn checks the initial missing-entry case separately, then conflates shutdown, entry replacement and generation retirement after taking transportMu: agents-plugin-tool/internal/holderhub/hub.go#L696-L750. Submitted ambiguous failures remain retained for census.
- retireEntryLocked is the sole production delete(h.entries, ...) site (rg in internal/holderhub); agents-plugin-tool/internal/holderhub/hub.go#L542-L552. Close sets closed before closing clients and waits for admissions later: hub.go#L376-L430.
- Retirement gates inspect inflight: agents-plugin-tool/internal/holderhub/operations.go#L1050-L1069, core_shard_retirement.go#L15-L38, and shard_retirement.go (shardReadyForShutdown).
- Non-shard start has one LaunchWith/spawn attempt; startShard has maxAttempts = 3 and audit cleanup: agents-plugin-tool/internal/wsagent/holder.go#L251-L355. The predicate signature is shardAdmissionRetryable(err error, reserved bool), and it also accepts authoritative result_expired after reservation; holder.go#L287-L307. The Stop error join additionally requires admissionEvents != nil: holder.go#L358-L386.
- Direct caller paths are agents-plugin-tool/internal/wsdashboard/terminals.go#L296-L306, agents-plugin-tool/internal/wsdashboard/account_pi_login.go#L521-L557 and agents-plugin-tool/internal/execjob/hosted_launch.go#L287-L437. The execjob save before Spawn is conditional on BindJob: hosted_launch.go#L315-L330.
- Existing deterministic seams: agents-plugin-tool/internal/holderhub/launch_retirement_test.go#L25-L99 (lrGate), admission_fence_test.go#L19-L35 (retirementReplyGate), agents-plugin-tool/internal/wsagent/agy_shard_admission_test.go#L19-L29 (onSpawn). Shutdown test: TestAgyShardAdmissionShutdownBeforeRetry at #L168; post-RPC regression: launch_retirement_test.go#L720.
- Publication caveat for (6464): launchManaged does not recheck stopping/closed after Reserve before publishing (hub.go#L649-L670), unlike LaunchShard (core_shards.go#L243-L247). The settled no-publication-after-close premise needs explicit implementation coverage; no decision is changed here.
- Lock caveat: cancelCoreShardReservation currently calls the nonblocking requestRetirement while h.mu is held (core_shard_retirement.go#L103-L114; operations.go#L962-L971). The requested outside-lock invariant therefore requires auditing existing calls too.

## Decisions

Autonomous T0 dogfood bugfix (deviation from originally agreed Part-1 behavior reproduced live in Canary #52, endorsed by Home Main & Home Sub under standing dogfood autonomy directives):

- **(6464) Transfer generation `inflight` admission pin to newly published reserved entries across `LaunchShard` and `launchManaged` -> `Hub.Spawn`:**
  - When `CoreShardHost.LaunchShard` or `Hub.launchManaged` succeeds and publishes a reserved `entry`, transfer the generation's `inflight` admission pin onto that `entry` (tracked via a `pendingSpawn` flag on `entry` in `internal/holderhub/hub.go`) instead of unconditionally decrementing it in `defer h.endAdmission(g)` on return. On any error before publication, still call `endAdmission(g)` as before. Transferring the pin must not double-decrement `g.inflight` or double-fire `requestRetirement`.
  - Release the reservation's `pendingSpawn` pin **exactly once** under `h.mu` at whichever of these happens first:
    1. **`Hub.Spawn` admission:** When `Hub.Spawn` accepts the reservation under `h.mu`, consume `e.pendingSpawn` directly into `Hub.Spawn`'s own admission guard (`defer h.endAdmission(g)`) with net `g.inflight` unchanged and zero gap where `g.inflight` drops to `0`.
    2. **`retireEntryLocked` (`internal/holderhub/hub.go`):** As the sole `delete(h.entries, ...)` site (covering `Hub.Stop`, `cancelCoreShardReservation`, `Hub.Spawn` pre-admission failure cleanup, census/expiry, and generation retirement), if `e.pendingSpawn` is still true, clear it, decrement `g.inflight`, broadcast `h.drained`, and trigger deferred `requestRetirement` when `g.inflight` reaches `0` (without calling `requestRetirement` while holding `h.mu`).
    3. **`Hub.Close` pre-wait cleanup:** After setting `h.closed = true` under `h.mu` and **before** `waitAdmissionsLocked`, retire all remaining `pendingSpawn` reserved entries under `h.mu` (releasing their pins via the same single-release path) so an abandoned reservation (`Launch*` succeeded, caller never called `Spawn` or `Stop`) can never deadlock `Hub.Close`. Both launch paths must check `h.stopping || h.closed` under `h.mu` immediately before publishing an entry; add the missing post-`Reserve` recheck in `launchManaged` under (6468), so no new `pendingSpawn` entry can be published after `h.closed = true`.
  - *Rejected:* Caller-only retry without reservation pin transfer — leaves `wsdashboard/terminals.go`, `execjob/hosted_launch.go` (disk persistence between `LaunchWith` and `Spawn`), `wsdashboard/account_pi_login.go`, and direct `Hub.Spawn` callers exposed to mid-handoff retirement deletion/rejection and wastes extra RPCs per retry.

- **(6465) Split `Hub.Spawn`'s conflated `ErrStopping` check and reuse `core.ErrHolderDraining` for live-hub retiring/replaced unstarted reservations:**
  - In `Hub.Spawn` (`internal/holderhub/hub.go`), return `wsholder.ErrStopping` **only** when the hub itself is stopping or closed (`h.stopping || h.closed`).
  - When `!h.stopping && !h.closed` and an unstarted reserved entry (`!e.spawnAttempted`) cannot proceed because its generation is retiring or replaced (`g.retiring || h.generations[g.record.ID] != g`), retire the unstarted reservation cleanly (releasing any held `pendingSpawn` pin) and return `&core.ErrHolderDraining{HolderID: e.raw}`.
  - When `!h.stopping && !h.closed` and `h.entries[id] != e`, preserve `wsholder.ErrUnknownHolder` (or `ErrDetached` for PTY where already specified) rather than conflating it with `wsholder.ErrStopping`.
  - Preserve post-submission (`submitted = true`) and post-RPC non-retry safety: never retry after a spawn RPC has been submitted; ambiguous outcomes stay census-retained.
  - *Rejected:* Minting a new exported error type across packages (unnecessary API surface when `core.ErrHolderDraining` already models pre-admission draining refusal and is already recognized by `wsagent`'s `shardAdmissionRetryable`) or retrying after `submitted = true` (risks duplicate process launches).

- **(6466) Add bounded pre-admission retry on `wsagent`'s non-shard `start` path and keep `holder.go`'s `Stop`-join guard untouched:**
  - Mirror `startShard`'s bounded 3-attempt (`maxAttempts = 3`) pre-admission retry and cleanup/reset semantics on `wsagent`'s non-shard `start` path (`LaunchWith` -> `spawn`), retrying **only** definite pre-admission draining/retiring errors (`shardAdmissionRetryable`), and never retrying `wsholder.ErrStopping`, `errRunnerStopping`, `ctx.Err()`, `wsholder.ErrUnknownHolder`, or post-admission/ambiguous failures.
  - Keep `holderChild.spawn`'s `Stop`-`ErrStopping` join guard (`internal/wsagent/holder.go`, joining `stopErr` when `errors.Is(stopErr, wsholder.ErrStopping)`) and the existing shutdown-predicate unit test in `agy_shard_admission_test.go` untouched: `Hub.Stop` (`operations.go` + `cancelCoreShardReservation`) returns `nil` (or `ErrUnknownHolder` if already retired) for a retiring-only live-hub reservation and never returns `wsholder.ErrStopping` unless genuinely stopping, so keeping the join preserves immediate attempt-1 termination on genuine hub shutdown.
  - *Rejected:* Removing the `Stop` `ErrStopping` join guard in `holderChild.spawn` — unnecessary for retiring-only generations and weakens attempt-1 shutdown termination.

- **(6467) Preserve all Part-1 invariants and process budget:**
  - Keep Part-1 decisions `(6457)` (compatible-hash fallback preserved), `(6458)` (context-bounded retry), `(6459)` (pinned standalone `LaunchWith` keeps immediate error), the `g.retiring = true` fence before `finalGenerationInventory`, `events.go` `persistExit` internal retry, and the max-3 resident `ws-mcp` process budget (`ai-docs/manuals/performance.md` Rule 6).
  - **Compatibility Tier: T0 transparent.** Purely internal Go changes in `internal/holderhub` and `internal/wsagent`; no MCP tool, `/mcp` hello, wire/RPC schema, config manifest, or on-disk store shape changes, and no new exported error symbols (`core.ErrHolderDraining` reused).

- **(6468) Add the missing post-Reserve shutdown recheck (technical; auto-confirmed from fact population):** Check `h.stopping || h.closed` under `h.mu` immediately before `launchManaged` publishes/transfers a reservation pin. Reject late publication with `wsholder.ErrStopping`, release the launch admission exactly once, and preserve safe reservation cleanup without resubmitting `Reserve`. **Rejected:** Publishing after `Close` has already swept pending reservations; a late transferred pin can deadlock `waitAdmissionsLocked`. This implements the shutdown premise in (6464), rather than changing it.
- **(6469) Restrict the added non-shard loop to draining-only refusals (announced; auto-confirmed from fact population):** Settled (6466) permits only definite draining/retiring retries on the new path. `shardAdmissionRetryable(err, reserved)` also accepts `result_expired` for `reserved=true` (`internal/wsagent/holder.go#L287-L307`); exclude that expiry branch on the added non-shard path. Preserve the existing shard expiry behavior and shutdown Stop join. **Rejected:** Passing the full reserved=true predicate through the new loop without restricting its additional expiry case.

## Constraints
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)


- Follow applicable repository manuals before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — maintain T0 compatibility
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — Rule 6 max-3 resident `ws-mcp` process budget; no leaked holders or blocked retirement
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — unified test wait criteria (`wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`; no new raw `time.Sleep`, `time.After`, `time.NewTimer`, `context.WithTimeout` for positive waits; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`)
- **Lock-ordering invariant:** Always acquire `e.transportMu` before `h.mu` (never acquire `e.transportMu` while holding `h.mu`), matching the transport lock order in `Hub.Spawn` and `cancelCoreShardReservation`. Never invoke `requestRetirement` while holding `h.mu`.
- **Single-release / no-negative-count invariant:** `g.inflight` must never go negative or leak across any interleaving of `Launch*`, `Spawn`, `Stop`, `Close`, census/expiry, and `retireEntryLocked`.
- **No retirement-sweep logic regression:** Do not weaken `g.retiring = true` fencing before `finalGenerationInventory` or alter `events.go` `persistExit`.
- **Multiplexer activation guardrail:** Do not flip `codex.app_server_multiplexer` or `agy.acp_multiplexer` defaults or live machine settings.

## Prior Decisions

- 261222-bug-holderhub-retiring-generation-errstopping-race (2026-12-22, commit): "Implements Dogfood #257 fix for 261222-bug-holderhub-retiring-generation-errstopping-race (T0 internal only; decisions (6457), (6458), (6459))." — bearing: constrains
- 11caa5e91349 (2026-12-22, commit): "no public API, manager, ticket, pin/post-RPC, or multiplexer changes" — bearing: constrains
- 261217-feat-core-holder-multitenant-shard-service (2026-12-18, commit): "Keep physical Core retirement behind setup/admission/persistence pins, correlated final inventory and local delivery/durability checks." — bearing: supports
- 261213-feat-holder-daemon-lock-scope-and-socket-split (2026-12-13, commit): "Retirement claims only an idle generation under mu, refuses same-generation Spawn locally while retiring, and restores acceptance if inventory/shutdown fails." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/holderhub/core_shards.go; hub.go; internal/wsagent/holder.go; tests |
| scope.surface | internal | Existing Hub.Spawn, CoreShardHost.LaunchShard and holderChild.start in internal packages |
| scope.new_public_symbol | no | Reuses core.ErrHolderDraining; no exported addition planned |
| scope.new_type_contract | no | Existing signatures and wire/store shapes preserved; pendingSpawn is private state |
| scope.test_surface | existing | internal/holderhub/launch_retirement_test.go; internal/wsagent/agy_shard_admission_test.go |
| complexity.reuse_points | confirmed | endAdmission, retireEntryLocked, startShard cleanup and admission test gates |
| complexity.side_effect_risk | high | Pin lifetime controls holder retirement and Close completion |
| risk.correctness | high | Concurrent admission transfer and cleanup must release exactly once |
| risk.fit | moderate | Existing retirement signaling and publication checks need reconciliation with settled invariants |
| risk.test | high | Deterministic Launch-to-Spawn, Close and Stop interleavings require race coverage |
| risk.security_or_contract | moderate | Retry must preserve definite refusal versus ambiguous mutation boundary and T0 scope |

## Phases

### Phase 1: Pin reservations across Launch-to-Spawn, split Hub.Spawn retiring error, and add non-shard wsagent retry

#### Goals & Scope

1. **Reservation admission-pin transfer (`agents-plugin-tool/internal/holderhub/core_shards.go`, `agents-plugin-tool/internal/holderhub/hub.go`):**
   - Add `pendingSpawn bool` (or equivalent reservation-pin state) to `entry` in `internal/holderhub/hub.go`.
   - In `CoreShardHost.LaunchShard` and `Hub.launchManaged`, on successful publication of a reserved `entry`, transfer the held `g.inflight` pin onto the `entry` (skipping the launch function's deferred `endAdmission(g)` on that success path so `g.inflight` stays incremented with no drop to `0` and no spurious `requestRetirement`).
   - In `Hub.Spawn`, under `e.transportMu -> h.mu`, when admitting a reservation: consume `e.pendingSpawn` directly into `Hub.Spawn`'s own `defer h.endAdmission(g)` guard (if `e.pendingSpawn` was true, clear it without incrementing `g.inflight` a second time; if false, increment `g.inflight` as before) so `g.inflight` never drops to `0` during the handoff and releases cleanly when `Spawn` completes.
   - In `retireEntryLocked` (`internal/holderhub/hub.go`), centralize release of `e.pendingSpawn`: if `e.pendingSpawn` is true, clear it, decrement `g.inflight`, mark shard dirty when applicable, and broadcast `h.drained` under `h.mu`, ensuring callers schedule `requestRetirement` after releasing `h.mu` when `g.inflight` drains to `0`. Audit every caller of `retireEntryLocked` to confirm lock-safe retirement signaling and zero double-decrements.
   - Add the missing `launchManaged` post-`Reserve` shutdown recheck under `h.mu` immediately before entry publication/pin transfer, as required by (6468). No new reservation pin may appear after the Close cleanup sweep; release the original launch admission on rejection and preserve safe reservation cleanup without replaying `Reserve`.
   - In `Hub.Close`, after setting `h.closed = true` under `h.mu` and before `waitAdmissionsLocked`, retire all remaining `pendingSpawn` reserved entries under `h.mu` so abandoned reservations cannot deadlock `Hub.Close`.

2. **Split `Hub.Spawn` retiring-generation check (`agents-plugin-tool/internal/holderhub/hub.go`):**
   - Separate hub-wide shutdown (`h.stopping || h.closed` -> `wsholder.ErrStopping`) from live-hub per-generation retirement/replacement (`!h.stopping && !h.closed` with `g.retiring || h.generations[g.record.ID] != g` on an unstarted `!e.spawnAttempted` reservation -> retire reservation cleanly and return `&core.ErrHolderDraining{HolderID: e.raw}`).
   - Keep `h.entries[id] != e` on a live hub returning `wsholder.ErrUnknownHolder` (or PTY `ErrDetached` as before), and preserve `submitted = true` / post-RPC non-retry invariants.
   - Verify direct `Hub.Spawn` callers (`wsdashboard/terminals.go`, `execjob/hosted_launch.go`, `wsdashboard/account_pi_login.go`) work cleanly with the pin transfer and already-retired `Stop` behavior without requiring caller-side hacks.

3. **Bounded pre-admission retry on `wsagent` non-shard `start` (`agents-plugin-tool/internal/wsagent/holder.go`):**
   - Add a bounded `maxAttempts = 3` retry loop around the non-shard `LaunchWith` -> `spawn` path in `holderChild.start`, mirroring `startShard`'s cleanup/reset semantics and retrying only for definite draining/retiring refusals allowed by `shardAdmissionRetryable`, excluding its `reserved=true` / `result_expired` branch under (6469) (never on `wsholder.ErrStopping`, `errRunnerStopping`, `ctx.Err()`, `wsholder.ErrUnknownHolder`, or post-admission/ambiguous errors).
   - Keep `holderChild.spawn`'s `Stop`-`ErrStopping` join guard and existing `agy_shard_admission_test.go` shutdown-predicate test intact.

#### Verification

All new/modified Go tests must comply with `ai-docs/manuals/testing.md` (`wstestutil` waits, deterministic synchronization gates like `lrGate` / `retirementReplyGate` / `admissionShardHost.onSpawn`, zero raw `time.Sleep`/`time.After`):

1. **Launch-to-Spawn retirement pin regression (`internal/holderhub`):**
   - `LaunchShard` -> park before `Spawn` -> trigger `retireOtherHashes` / retirement sweep on old generation -> assert old generation is NOT retired, entry remains present, `g.retiring == false` -> resume `Spawn` -> assert `Spawn` succeeds on the old generation and retirement completes cleanly after the child exits.
   - Mirror the exact same test for `Hub.LaunchWith` and PTY `Hub.Launch`.
2. **`Hub.Spawn` error-split regression (`internal/holderhub`):**
   - Forced live-hub retiring/replaced generation on an unstarted reservation (`!h.stopping && !h.closed`) returns `core.ErrHolderDraining` (NOT `wsholder.ErrStopping`) and releases/retires the reservation so `g.inflight == 0`.
   - Genuine `h.stopping || h.closed` returns `wsholder.ErrStopping` promptly.
   - Missing entry on live hub returns `wsholder.ErrUnknownHolder` (NOT `wsholder.ErrStopping`).
3. **Abandoned pin & `Hub.Close` / `Hub.Stop` lifecycle (`internal/holderhub`):**
   - `LaunchShard` / `LaunchWith` succeeds, caller abandons the reservation (neither `Spawn` nor `Stop` called), then `Hub.Close` runs -> assert `Hub.Close` completes cleanly without deadlocking (via `wstestutil.WaitSignal`), `g.inflight == 0`, no negative counts, under `-race`.
   - Park `launchManaged` after successful `Reserve` but before publication, let `Close` set `closed` and sweep pending reservations, then resume publication: launch returns `ErrStopping`, publishes no pending entry, releases its original admission exactly once, and `Close` completes. Cover PTY `Launch` as well.
   - `LaunchShard` / `LaunchWith` succeeds, caller calls `Hub.Stop(id)` (and double-`Stop` / `Stop`-after-failed-`Spawn`) -> assert pin is released exactly once (`g.inflight == 0`), old generation retires cleanly, no double-decrement.
4. **`wsagent` shard & non-shard retry regressions (`internal/wsagent`):**
   - Shard path: first `Spawn` returns `core.ErrHolderDraining` -> fresh `LaunchShard` + `Spawn` succeeds (`attempts == 2`, `bindings == 1`); existing shutdown join test in `agy_shard_admission_test.go` continues to pass unchanged (`attempts == 1`).
   - Non-shard path: first `spawn` returns `core.ErrHolderDraining` -> bounded retry succeeds (`attempts == 2`); `wsholder.ErrStopping` or `ctx.Canceled` terminates in `1` attempt; `result_expired` remains single-attempt on this new path, while existing shard expiry tests continue unchanged.
5. **Part-1 & post-RPC safety preserved:**
   - Existing Part-1 tests (including `TestLaunchRetirementPostRPCRejectionDoesNotRetryShardLaunch`) and submitted-ambiguous single-attempt tests pass unchanged.
6. **Full verification commands (from agents-plugin-tool/):**
   - `go test -race -count=5 ./internal/holderhub/... ./internal/wsagent/...` (including `GOMAXPROCS=2`)
   - `go test ./internal/holderhub/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/execjob/...`
   - `go test ./cmd/ws-mcp -run 'TestSelfSpawnGuard|TestThreeProcessLiveGuard'`
   - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (definitions: internal/wstestutil/testwait_guard_test.go#L98 and wstestutil_test.go#L206)
   - `GOOS=windows GOARCH=amd64 go test -c -o <existing-temp-directory>/ ./internal/holderhub ./internal/wsagent` (Windows cross-compile check)

### Result (dc49d3a79096) - 2026-12-22

- Shard, native Core and PTY reservations hold their launch admission until Spawn consumes it or the hub retires the entry. Both stopping checks in Spawn release the pin even without a later Stop. Fenced stop also waits for admissions, so it shares Close's pre-wait sweep. Managed launches recheck shutdown after Reserve.
- Stop serializes cancellation of unattempted reservations with Spawn and refreshes client and epoch after a wait. Attempted reservations stay available for census or authenticated Stop. Retirement signals run after unlocking the hub, retaining the transport-before-hub order and the existing persistExit retry.
- Fresh starts share one three-attempt loop. Non-shard starts retry only confirmed draining refusals. The runner supplies cancellation between attempts. The shutdown join, shard-only expiry handling and direct terminal, login and execjob callers remain intact. This is T0 with no wire, store or configuration change.
- Full review of `b539bb41f2d1..dc49d3a79096` produced four clean uncapped large-tier receipts and zero escalations. One minor test gap remains. The cancellation test injects the hook directly, so it does not independently cover its assignment in `runner_create.go`.

Verification from `agents-plugin-tool/`

- `GOMAXPROCS=2 go test -race -count=5` passed for holderhub including Part 1, the new handoff tests and post-RPC rejection. The same settings passed the focused wsagent holder admission, Core routing, AGY shard and permission recovery tests.
- Non-race holderhub and execjob passed. Dashboard passed in 881s with a 30m timeout (4,046 passed, 8 opt-in or fixture skips). The wsagent rerun passed with only #261 excluded (3,571 passed, 6 opt-in or helper skips and 7 compaction fixture warnings). Permission recovery passed after one initial incomplete-census failure.
- Builds for cmd/ws-mcp and wsdashboard, Windows amd64 test compilation, go vet for holderhub and wsagent, gofmt, diff checks, TestTestwaitRatchet, TestWindowsTestStaticGuards, TestSelfSpawnGuard and TestThreeProcessLiveGuard passed with zero warnings. The process audit found no leaked direct children. No live multiplexer was activated.
- Initial broad runs hit Go's 10m limit in dashboard and wsagent race testing. The initial non-race run logged 7 fixture warnings and the race run logged those 7 plus #262. Base `b539bb41f2d1` reproduced both exclusions, #261 TestCommonCodeHasNoHarnessNameBranch in unchanged dashboard plan usage files and #262 TestStopTreeGuardPerNodeRecheck at `stop_tree_guard_test.go:232,236` against `keep_awake.go:80` and `runner_conv_input.go:31` (3 race warnings).
- At the lead's direction the extended five-pass wsagent run was stopped with TestCapabilityGrantCascadeRecursiveWriteReach unfinished, 7 fixture warnings and a false positive at `restore_bundle_test.go:530` from a random reply ID ending in "bundle". Both tests passed in the replacement run.
- The replacement wsagent race run (`-count=1 -parallel 8 -timeout 25m`, excluding #261 and #262) passed 3,568 tests with 6 standard skips, 7 fixture warnings and no race report. TestStopTreeWakeOldPreBarrierMailStaysResidual failed at `stop_tree_wake_test.go:269` and TestWorkerResumeCompactionSurvivesDaemonRestart timed out in Git identity lookup (`wsstate/paths.go:466`) during fixture setup. Both passed in the prior race log and again in the final 15-test race confirmation (exit 0, no warnings or skips), including permission recovery, capability cascade, restore bundle and the changed admission paths.
- No single full wsagent race run exited cleanly. The lead accepted combined coverage on unchanged `dc49d3a79096`. Matching top-level names across replacement and confirmation logs yielded 3,576 total, 3,570 passed, 6 standard skips, 0 missing and 0 race warnings.

Local verification logs

- Extended run at `/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/ws-handoff-raceextended.XXXXXX.YSRHtfQGjJ`
- Replacement at `/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/ws-handoff-raceclean.yaUjTHAVmn`
- Confirmation at `/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/ws-handoff-confirm.6L5DGP8If3`
