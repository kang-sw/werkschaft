---
title: "데몬 시작 스캔과 겹친 에이전트 시작 실패가 두 번 보고됨"
related:
  261120-refactor-ws-agent-workers-under-holders: "origin of the holder startup scan (holdersScanned)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ab2c7aebb6246a95
sage-review-completeness-reviewed: ab2c7aebb6246a95
promoted: 2026-12-26
completed: 2026-12-26
---

# Agent start failure overlapping the daemon startup scan is reported twice

## Background

Two release reviews of 0.51.0 flagged the same product race. Review C
(`56aad24e7..bc2cf9deb`) flagged it at
`agents-plugin-tool/internal/wsagent/codex_lead_test.go:707`. Review D
(`bc2cf9deb..f800ba30d`) flagged it again at
`agents-plugin-tool/internal/wsagent/worker_holder_lifecycle_test.go:16`. Both
were accepted as `important` follow-ups in the ledger commit `d2318ca27`.
The release shipped with the tests fenced (`7ea6903dd`), not the product fixed.

Evidence at `develop` (re-grounded at `a8df92571a`, 2026-12-26; the
original citations at `56db83e0f` moved in the runner file splits
`e09f5f20e` and `f11a1d87a`):

- `runner_startup_run.go` (startup goroutine, around lines 346–361) calls
  `r.markScanned()` (line 355) and only then `r.holdersScanned(...)`
  (line 358, non-split hosts) or `r.reconcileHolders(..., nonShardStartup)`
  (line 360, split hosts). `markScanned` (`runner_startup.go:513-516`) closes
  `r.scanned`, which lifts the `scanDone()` gate in `canKick`
  (`runner_conv_input.go:408`) and in the lead start path
  (`runner_conv_kick_input.go:126-131`), so normal start kicks run from here.
- `reconcileHolders` (`runner_startup.go:527-586`) then visits every
  conversation and, for each one with `c.proc == nil`, calls `c.kick()`
  whenever publication is ready (`runner_startup.go:568-577`). It does not
  distinguish a start the gate deferred from a start that already ran and
  failed. The same site serves the shard pass (`reconcileHolders(...,
  shardStartup)`) later in `runner_startup_run.go`.
- `runner_conv_kick_input.go` (lines 132–166) handles a failed
  `startProcess()`: it records `lastErr`, notifies, and calls
  `c.settleOrRetry(TurnFailed, ...)` (line 165) while the input stays held
  for retry (by design, `7ea6903dd`).
- `spawn.go` `settleOrRetry` (lines 350–363) is the loop's entry for every
  turn ending, including failed launches with no open turn, and settles a
  result toward the parent (`completeTurn`, `spawn.go:418`).
  `Runner.spawned` (`spawn.go:271-293`) hands the spawn prompt to
  `r.send`.

A spawn whose first start fails between `markScanned` and the scan's kick is
therefore started again. The `7ea6903dd` CI op list
(`launch h1 spawn h1 stop h1 launch h2 spawn h2 stop h2`) shows the second
launch. The parent can receive two failure reports for one spawn. It can
also receive a failure followed by the prompt running when the second start
succeeds. The tests avoid the window by waiting on `r.rejoined` before
spawning (`codex_lead_test.go:721-723`,
`worker_holder_lifecycle_test.go:18-21`), which removes the
startup-overlap coverage.

## Decisions

- (8660) confirmed (announced, lead instruction 2026-12-26 under Owner
  authorization for pure T0 bugfixes, 2026-12-26 13:08 KST): Compatibility
  tier **T0 transparent** vs the previous release. The fix is an internal
  startup-scan guard only (in-memory `wsagent` conversation/runner state).
  No `Record` field, mail or spawn-result shape, MCP wire, hello, on-disk
  store, or manifest change. If implementation finds it needs any of those,
  stop and reopen this decision rather than proceeding.
- (8661) confirmed (announced, lead instruction 2026-12-26): Red-first. Land
  the gated startup-overlap test first and observe it fail on the unfixed
  code (two launches / two failure reports) before applying the product fix.
  Record the red run in the phase Result.
- (8662) confirmed (announced, Owner `(7569)=a` via
  `policy.worker-race-test-scope`): Race verification is targeted
  `go test -race -run '^(<new and touched tests>)$' ./internal/wsagent` only.
  No unfiltered full-package `go test -race` on `internal/wsagent`
  (mega-package) without lead sign-off. The non-race
  `go test ./internal/wsagent` run goes through `exec.locked` (or the
  `wsl-build` profile with `sync_dirs: ["agents-plugin-tool"]`).
- (8663) confirmed (technical, auto-confirmed grounding gap): Open the
  `markScanned` → scan-kick window deterministically with a nil-by-default
  `Runner` test hook in the startup goroutine (same shape as `onDeferKick`,
  `runner.go:511-514`, used by `startup_publication_test.go:339`), over
  timing sleeps or `-count` stress. Rejected: sleep-based windows (forbidden
  by `rule.unified-test-wait-criteria`) and the `7ea6903dd` stress repro
  (non-deterministic, 2/3000).
- (8664) confirmed (technical, auto-confirmed reviewer `autonomous`): Scope
  covers leads as well as workers. Review C's case is a Codex lead whose
  `Send`-driven start fails after `markScanned` and is started again by the
  scan (`codex_lead_test.go:716-723`,
  `TestCodexLeadSyntheticRequiredMCPFailure`); a lead has no parent and
  settles with `rec.Parent == nil` (`runner_conv_kick_input.go:165` →
  `spawn.go:386`). The guard is therefore not keyed on parent reporting or
  on spawns, and the gated tests include a lead case.
- (8665) confirmed (technical, auto-confirmed reviewer `autonomous`): Guard
  shape. An in-memory `conv` marker is set on the generic `startProcess`
  failure branch that settles `TurnFailed`
  (`runner_conv_kick_input.go:161-165`), for lead and worker alike, and
  cleared by new input (send, mail, report) or a successful start. Both
  `reconcileHolders` passes (`nonShardStartup`/`allStartup` and
  `shardStartup`) check it before the processless kick at
  `runner_startup.go:568-577` and skip that kick while it is set. Rejected:
  (a) keying on "reported failure to the parent", which also matches the
  failed-rejoin settle (`checkReattach` → `TurnFailed`,
  `runner_reattach.go:238-244`) that runs in the same `c.do` right before
  the kick and must keep it; (b) an allow-list of gate-deferred starts,
  which `7ea6903dd` judged non-minimal because every deferral path
  (`canKick` `runner_conv_input.go:408`, the lead wait
  `runner_conv_kick_input.go:126-131`, the failed rejoin) would need
  tagging or held input strands. The admission-refusal branch
  (`refuseStart`, `runner_conv_input.go:507-530`) already sets
  `wakeRefused` and is out of scope. The failed-rejoin settle
  (`checkReattach`) never sets the marker, so its scan kick still runs
  (`TestHeldWorkerRejoinStartFailureAllowsRestart`). The marker is set on
  the conv loop but cleared from `Send`/mail paths that stamp outside the
  loop under `c.mu`; access it under `c.mu`, as an atomic, or as a
  send-count snapshot compared at the scan, so the (8662) `-race` runs stay
  clean.
- (8666) confirmed (technical, auto-confirmed reviewer `autonomous`): The
  guard fails closed and visible. A wrong or stale marker leaves held input
  waiting for the next input, with `Holding` and `lastErr` already set
  (`runner_conv_kick_input.go:161-163`), never silently dropped; new input
  clears the marker. Log one line when the scan skips a kick for it.

## Constraints

- Keep the steady-state tests that wait on `rejoined`. Add controlled
  startup-overlap coverage alongside them, not instead of them.
- Holder and record persistence follow `ai-docs/manuals/performance.md`:
  no new file touches on the start path.
- Any change to what a parent receives in a spawn result is a cross-version
  surface only if a record or mail shape changes. State the compatibility
  tier (`ai-docs/manuals/release-compatibility.md`) if one does. (8660)
  fixes T0: no such shape change is in scope.
- The scan kick must keep serving the paths it exists for: a failed worker
  rejoin (`rejoinErr` / `checkReattach`, `runner_reattach.go:185,233-243`,
  covered by `TestHeldWorkerRejoinStartFailureAllowsRestart`,
  `worker_rejoin_test.go:688`), a lead start held back by the scan gate
  (`runner_conv_kick_input.go:126-131`), and publication-deferred kicks
  (`deferKickIfUnpublished` / `kickAfterServing`,
  `runner_conv_input.go:423-440`, `runner_startup.go:260-279`, covered by
  `startup_publication_test.go`).
- A failed start outside the startup window keeps its input held for retry
  (by design, `7ea6903dd`). Only the scan's extra kick of an
  already-failed start is removed.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 7ea6903dd (2026-11-22, commit): "A product fix (holdersScanned kicking only conversations whose kick the scan gate deferred) also touches the failed-rejoin path that kick serves, so it is not minimal." — bearing: constrains
- 7ea6903dd (2026-11-22, commit): "A spawn whose kick lands between the two fails its launch, and the failed start keeps its prompt for retry by design" — bearing: constrains
- 30b967e96 (2026-11-22, commit): "Fix: reattach saves the worker start error in a new in-memory conv.rejoinErr; leads are unchanged, since startLead sets replaying only on success. Once the scan is done, checkReattach calls the existi" — bearing: constrains
- ea855c9cf (2026-11-22, commit): "Clearing the turn also lifts the turn/replaying guard on holdersScanned's kick, which the brief names as part of the defect; the kick only starts a process when input waits." — bearing: constrains
- 8c347f2bd (2026-11-12, commit): "Gated the start in kick, not inside retireHolder: release() also calls retireHolder for a session a terminal took" — bearing: supports
- 93d89db38 (2026-11-24, commit): "Fixed via conv.deferKickIfUnpublished() using store-then-recheck ... shared by both conv.kick and holdersScanned. Added deterministic onDeferKick hook test covering the exact interleaving." — bearing: supports
- ee11eaac5 (2026-11-24, commit): "Gated only processless launches (c.proc == nil) on StartForPublication's serving channel while keeping plain Runner.Start (serving == nil) immediately ready" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/runner_startup.go reconcileHolders kick; runner_startup_run.go startup goroutine hook; runner_conv_kick_input.go or runner_conv_input.go start-failure marking; tests in worker_holder_lifecycle_test.go and codex_lead_test.go |
| scope.surface | internal | unexported Runner and conv methods only: markScanned, reconcileHolders, kick, settleOrRetry |
| scope.new_public_symbol | no | fix and test hook are package-internal per (8660) and (8663) |
| scope.new_type_contract | no | no Record, mail or spawn-result shape change per (8660) |
| scope.test_surface | existing | new worker and Codex lead window cases beside worker_holder_lifecycle_test.go TestHeldWorkerLaunchFailureHasNoDirectFallback and codex_lead_test.go TestCodexLeadSyntheticRequiredMCPFailure, startup_publication_test.go, worker_rejoin_test.go:688 |
| complexity.reuse_points | confirmed | kickDeferred and deferKickIfUnpublished store-then-recheck runner_conv_input.go:423-440; onDeferKick test hook runner.go:511-514; workerRecoveryHarness worker_holder_recovery_test.go:22 |
| complexity.side_effect_risk | moderate | the same reconcileHolders kick serves failed worker rejoin, scan-gated lead starts and publication-deferred kicks; narrowing it can strand held input |
| risk.correctness | high | startup concurrency between markScanned, conv loop starts and the scan kick across split and non-split hosts; a missed kick leaves work held with no process |
| risk.fit | moderate | 7ea6903dd judged the scan-gate-only fix non-minimal because it touches the failed-rejoin path |
| risk.test | moderate | needs a deterministic window hook per (8663); per-backend cases for claude, codex and agy; targeted -race only per (8662) |
| risk.security_or_contract | low | T0 per (8660); no wire, record, mail or on-disk change; no auth or capability path touched |

## Phases

### Phase 1: One terminal outcome per start attempt across the startup scan

The scan's processless kick must not restart a conversation whose start
already failed and settled `TurnFailed` on the `startProcess` failure
branch, for leads and workers alike (8664, 8665). Each start attempt
yields exactly one settled outcome: success, or one failure whose held
input is not run afterwards by the scan's kick (absent new input; held
input stays for retry by new input, per `## Constraints`). The scan kick
keeps serving the failed-rejoin, scan-gated lead start, and
publication-deferral paths named in `## Constraints`. The guard fails
closed and visible (8666).

Verification: write the gated test first and record its failure on the
unfixed code (8661). The test opens the window between `markScanned` and the
scan's kick with the (8663) hook. It makes the first start fail inside that
window, then lets the scan run. It asserts a single failure report to the
parent and that no second launch happens (holder op list holds one
`launch`/`spawn`). A second case defers a start to the scan without a
reported failure and asserts the scan launches it once. Run the case for
every backend the existing holder lifecycle tests cover (`BackendClaude`,
`BackendCodex`, `BackendAgy`, `worker_holder_lifecycle_test.go:15`). A
lead case (Codex synthetic required-MCP failure, as in
`TestCodexLeadSyntheticRequiredMCPFailure`) fails its start inside the
same window and asserts one start (one MCP token issued) (8664). A third
worker case clears the fixture's `spawnErr`, sends new input after the
guarded failure, and asserts it launches once (marker cleared,
retry-by-input intact). Keep
`TestHeldWorkerRejoinStartFailureAllowsRestart` and
`startup_publication_test.go` green. Then run `go test ./internal/wsagent`
and the race detector on the new and touched tests only (8662).

### Result (3ed7515534) - 2026-12-26

Landed on `impl/develop/peso-train-scion`, range `6f52372caf..3ed7515534`:

- `42b2d2a0fa` (red-first, 8661): a nil-by-default `Runner.onScanned` test
  hook between `markScanned` and the reconcile pass (8663), harness
  `gateScanned` / `newWorkerRecoveryHarness`, and four tests:
  `TestHeldWorkerStartFailureInScanWindowStartsOnce` and
  `TestHeldWorkerInputAfterScanWindowFailureStartsOnce` (claude, codex,
  agy), `TestHeldWorkerStartDeferredToScanLaunchesOnce` (claude, codex,
  agy), and `TestCodexLeadRequiredMCPFailureInScanWindowStartsOnce`.
- `71765f46a7`: the fix. `conv.failedStart` is an in-memory input stamp
  (`sends`, plus the record's mail, report and queued counts), kept under
  `c.mu`. `kickInput`'s generic `startProcess` failure branch sets it after
  `settleOrRetry(TurnFailed)`. Both `reconcileHolders` passes skip the
  processless kick while the stamp still matches, and log one line when
  they do. Process install clears the stamp.
- `3ed7515534`: review repair. The lead process install
  (`runner_lead_start.go`) clears the stamp too. The stamp doc now states
  which input sources it counts.

The fix is T0 transparent (8660): no change to `Record`, mail, wire or
store.

Verification:

- Red on the unfixed code: every worker backend produced ops
  `[launch h1 spawn h1 stop h1 launch h2 spawn h2 stop h2]`, and the lead
  issued 2 MCP tokens. The deferred-start case already passed.
- After the fix, the 4 new tests passed with their neighbors
  (`TestHeldWorkerRejoinStartFailureAllowsRestart`, the
  `startup_publication_test.go` deferral tests,
  `TestHeldWorkerLaunchFailureHasNoDirectFallback`,
  `TestCodexLeadSyntheticRequiredMCPFailure`, and `TestConvRecStaticGuard`).
  They passed both with and without `-race` (targeted `-run`, 8662), with
  no `DATA RACE`. This set was re-run under `-race` at `3ed7515534`.
- `go test -count=1 ./internal/wsagent` on `wsl-build` at `71765f46`:
  `ok` in 283.9s.
- `go vet ./internal/wsagent`: clean.

The review ran at full scope with all four lenses at large over
`6f52372caf..71765f46a7`. Correctness, fit, test and performance all came
back clean, with only Minor findings and no escalation. Two correctness
Minors were fixed in `3ed7515534`. The remaining Minors are follow-ups:

- The sibling `TurnFailed` start-failure branches
  (`runner_queued_inbox.go:253`, `runner_conv_input.go:595`) are outside
  the scope set by (8665).
- No test covers the stamp-mismatch fallback.
- No test covers the shard-pass window.
- The input-retry test does not observe the stamp directly.

The ticket says the held input shows as `Holding`. It actually shows as
`State.Held`; `State.Holding` is a different flag.
