---
title: "홀더 리플레이 완료(ReplayDone)가 feed/ReplayGap/exit보다 앞서는 경합 수정 (전 백엔드)"
related:
  261226-bug-claude-worker-missing-approval-answerer: follow-up (3dd5261ec1 narrowed workaround to Claude approval consumer; this fixes shared holder ordering for all backends)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4481d2de53d5ebe3
sage-review-completeness-reviewed: 4481d2de53d5ebe3
promoted: 2026-12-26
completed: 2026-12-26
---

# Guarantee Holder ReplayDone Never Overtakes Replayed Output, Gap, or Exit Across All Backends

## Background

Review of `261226-bug-claude-worker-missing-approval-answerer` (`3dd5261ec1` / `2fc07dd055`) uncovered a cross-goroutine race in the shared holder replay path.

Bare file names below are under `agents-plugin-tool/internal/wsagent/` (line anchors verified at `7b2e6dd19a`).

On the holder reader goroutine, `holderChild.event` (`holder.go:563-620`) advances `h.seen(ev.Seq)` at `:579` BEFORE `h.proc.feed(line, ev.Seq, ev.Seq <= h.skipTo)` (`:592`) acquires `feedMu` (`stream.go:349`). The `"gap"` case calls `h.seen(To-1)` at `:600` before `deliver(ReplayGap)` (`:603`), and `"exit"` calls `h.seen` at `:606` before `finish` (`:616`).

Concurrently, `runner_reattach.go:404-412` runs `Holders.Status` -> `hp.ReplayUntil(st.FirstSeq, st.NextSeq-1)` -> `replayUntil` -> `checkReplayed` (`holder.go:646-670`) on a separate goroutine.

If that goroutine enters `checkReplayed` between `seen(N)` and `feed(N)` acquiring `feedMu`, it observes `replaying && targetSet && last >= target`, clears `replaying`, and calls `proc.deliver(ReplayDone)` (acquiring `feedMu` first, `stream.go:412`) BEFORE `feed(N)` emits record `N`. Every holder-hosted backend (`claude`, `codex`, `acp`/`agy`, `pi`) goes through `holderChild.event` and `streamProcess.feed`/`deliver` (`replayStateMapper` reconciliation at `stream.go:415-421`), so replayed records can arrive after the mapper's replay-end reconciliation and after the runner has left replay mode.

`3dd5261ec1` kept a defensive Claude approval-consumer guard (`runner_events_approvals.go:16-36`) and explicitly deferred the shared holder-level ordering fix to this ticket.

## Decisions

- **Scope and compatibility (T0):** internal in-process ordering bugfix. No change to the holder wire protocol, `Record` store fields (`HolderSeq`, `HolderIdleSeq`), or `Event` shapes; pure synchronization fix in `internal/wsagent`.
- **Lock order:** preserve `feedMu` -> `h.mu` (`acp_mapper.go:30`). Never hold `h.mu` while acquiring `feedMu` or calling `feed`/`deliver`/`finish` (these can block on `emit` channel back-pressure under `feedMu`, `stream.go:402-407`).
- Keep the defensive Claude approval guard in `runner_events_approvals.go` intact (defense in depth; do not weaken `3dd5261ec1`).
- **(9140) [technical] Exit-record replay order: exit stays terminal, ReplayDone is never synthesized or delivered after `finish`.** On `"exit"`, call `finish(...)` first and advance `h.seen(ev.Seq)` afterwards; do not add a `checkReplayed()` before `finish`. Result: when every replay target precedes the exit record, `ReplayDone` (fired earlier by the reader or `replayUntil`) precedes exit; when the exit record itself is the target, the runner sees exit alone and a later `checkReplayed` is a no-op `deliver` (`stream.go:414`, `finished` set under `feedMu` at `:435`). Over `seen`+`checkReplayed` before `finish` (deterministic ReplayDone-then-exit) - today's reader path already returns at `:617` without `checkReplayed`, so exit-alone is already the reader-path behavior (only a `replayUntil` racing between today's `seen` and `finish` could deliver ReplayDone first; dropping that racy case is intended, not a regression); synthesizing ReplayDone for a dead process would newly trigger the runner's ReplayDone handling (`runner_events.go:123`) against an exited child.
  - Rejected: `seen(exit)` + `checkReplayed()` before `finish` (changes runner-visible behavior for exit-target replays).
- Out of scope: regrading `catalog.go` `ItemApproval` `RoleWorker` (`GradeUnsupported`) — a separate product decision for the Owner.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Unified test wait rules (`testing.md`, `rule.unified-test-wait-criteria`): deterministic causal barriers (`chan struct{}` / test hooks) and `wstestutil.Wait*` only; no raw sleeps.
- Verification scope (`policy.worker-race-test-scope`): targeted `go test -race -run '^<touched-replay-tests>' ./internal/wsagent`; never unfiltered full-package `-race` on `internal/wsagent`.

## Prior Decisions

- 261226-bug-claude-worker-missing-approval-answerer (2026-12-26, Result (2fc07dd055)): "Follow-up: `holderChild.event` could advance `h.last` only after `feed`, so `ReplayDone` never overtakes a replayed record for any backend. Fixed here at the approval consumer only." — bearing: supports
- 2fc07dd055 (2026-12-26, commit): "(9007) revised: ReplayDone can overtake the last replayed record. holderChild.event calls h.seen(ev.Seq) (holder.go:579) before h.proc.feed takes feedMu (holder.go:592)" — bearing: supports
- e682e2edcd (2026-12-23, commit): "Owner limited this urgent fix to idle replay and wrapHold interrupt recovery. Preserve the conservative while-attached loss rule without a matching settled send count." — bearing: constrains
- 0f480f8839 (2026-12-22, commit): "Only a live notification after ReplayDone invalidates that recovery." — bearing: constrains
- 94a00415ba (2026-11-22, commit): "Capture never blocks: feed/holderChild.event only enqueue a copy (select default); one goroutine per process maps and appends." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/holder.go holderChild.event plus wsagent replay tests (wrap_hold_test.go or a new holder test file) |
| scope.surface | internal | unexported holderChild.event/seen/checkReplayed in holder.go; no Event, Record, or holder wire change |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | wrap_hold_test.go TestHolderIdleReplay and TestHolderIdleGap drive h.event/h.replayUntil directly; new deterministic ordering tests extend this package suite |
| complexity.reuse_points | confirmed | claudeReplayInitFixture in claude_init_replay_test.go:11 returns streamProcess plus holderChild used by wrap_hold_test.go |
| complexity.side_effect_risk | moderate | holderChild.event is shared by every holder-hosted backend claude codex acp agy pi; reorders seen versus feed deliver finish |
| risk.correctness | moderate | cross-goroutine ordering between reader goroutine and runner_reattach.go:404-412 ReplayUntil goroutine; exit path returns before checkReplayed |
| risk.fit | low | localized reorder inside holderChild.event preserving feedMu then h.mu lock order acp_mapper.go:30 |
| risk.test | moderate | regression barrier must hold feed mid-emit under feedMu so a concurrent replayUntil observes last below target; old seen-before-feed order then clears replaying while feed is in flight |
| risk.security_or_contract | low | T0 in-process synchronization only; no wire, store, or Event shape change per Decisions |

## Phases

### Phase 1: Enforce Post-Apply Sequence Advancement and ReplayDone Ordering in holderChild

1. **Output path (`"output"`, `holder.go:578-594`):** advance `h.seen(ev.Seq)` only AFTER `h.proc.feed(...)` returns, including when `feed` returns early because the stream is already `finished` (`stream.go:351`). Keep `h.seen(ev.Seq)` on EVERY non-feed sub-branch (partial/non-final stdout chunks that only buffer bytes, stderr lines written to `h.proc.stderr`, and the oversize-line branch, which runs `h.kill()` then `deliver(Fatal)` and only then `seen`) so `h.last` never stalls when the target sequence is a partial chunk, stderr, oversize, or dropped line.
2. **Gap and exit paths (`holder.go:595-618`):** advance `h.seen(...)` only AFTER `deliver(ReplayGap)` (`"gap"`; note `deliver` is skipped when `idleSeq` covers the gap, `:602`, but `seen` must still advance) and `finish(...)` (`"exit"`) complete, so `ReplayDone` cannot overtake `ReplayGap`. Exit follows decision (9140): `finish` then `seen`, still returning before the trailing `checkReplayed()` (`:617`); an exit-target replay delivers no `ReplayDone`, and none is ever emitted after `finish`.
3. **Audit `buffered(seq)` and `replayUntil` interaction (`holder.go:632-670`, `stream.go:184,374`):** confirm that while `feed(N)` executes (before `seen(N)`), `buffered(N)` still classifies `N` correctly (`seq <= target` when `targetSet`, else `replaying`), and that a concurrent `replayUntil(first, target)` sees `last < target` until `feed(N)` finishes and `seen(N)` runs. `ReplayDone` can then fire only after `feed(N)` released `feedMu`, either from the reader's `checkReplayed()` at the end of `event` or from `replayUntil` arriving after `seen(N)`. Also check `startAudit`'s read of `holder.replaying` (`stream.go:184`) is unaffected.
4. **Deterministic concurrency tests (`internal/wsagent`):** name every new test with the `TestHolderReplayOrder` prefix so the `-run` regex below selects it.
   - A holder-level regression test (reuse `claudeReplayInitFixture`, `claude_init_replay_test.go:11`) with a causal barrier holding `feed(N)` mid-`emit` under `feedMu` (e.g. a full or test-owned `p.events` channel; receiving the first mapped event of `N` proves `feed` is in flight) while `replayUntil(1, N)` runs on another goroutine: assert `h.replaying` stays true until `feed` returns, then drain and assert record `N`'s events and `LineEnd` precede `ReplayDone`. This fails under the old seen-before-feed order. Prefer this over a production test hook; any hook added must follow the unified wait rules.
   - Gap: `ReplayGap` precedes `ReplayDone` when `replayUntil` races the gap event. Exit: exit-target replay emits no `ReplayDone` after `finish` and does not hang (9140); a target below the exit seq still gets `ReplayDone` before exit.
   - Cover a partial-chunk target record and a stderr/oversize-line target record (`ReplayDone` still completes; no stall or deadlock).
   - Re-verify existing replay suites: `claude_child_native_auto_rejoin_test.go`, `runner_approval_fold_test.go`, `claude_init_replay_test.go`, `acp_recovery_test.go`, `codex_turn_probe_test.go`, `pirpc_test.go`, `wrap_hold_test.go`, `worker_rejoin_open_turn_test.go`.
   - Run targeted race tests from `agents-plugin-tool/`: `go test -race -run '^(TestHolderIdle|TestClaudeInitHolderReplay|TestClaudeInitLiveAutoAfterReplayedAuto|TestClaudeChildNativeAuto|TestRootEscalationRunnerReplayDone|TestACPDead|TestCodexReplayLiveBoundariesAndProcLessWrapHold|TestPiRPCReattachLeadStateReplayDedupAndWorkerRecovery|TestHeldChildOpenTurn|TestHolderReplayOrder)' ./internal/wsagent`, plus a non-race `go test ./internal/wsagent` run (mega-package suite: offload to the `wsl-build` lane per `env.remote-build-wsl-profile`, else local `exec.locked`).

**Done when:** all three `holderChild.event` branches advance `seen` only after their feed/deliver/finish work (per steps 1-2 and (9140)), the new ordering tests fail against the pre-fix order and pass after it, and both test commands above pass with the Claude approval guard (`runner_events_approvals.go:16-36`) unchanged.

### Result (900cc759d3) - 2026-12-26

- `holder.go` `holderChild.event`: `h.seen` now runs only after the record's work returns — after every `"output"` sub-branch (feed, including the early return on a finished stream; partial chunk; stderr; oversize kill+Fatal), after `deliver(ReplayGap)` for `"gap"` (and still when `idleSeq` covers the gap and no deliver happens), and after `finish` for `"exit"`. Exit still returns without `checkReplayed` (9140). Lock order (`feedMu` -> `h.mu`) is unchanged. The Claude approval guard in `runner_events_approvals.go` is untouched.
- Audit (step 3): `buffered(seq)` reads only `targetSet`/`target`/`replaying` and never `last`, so it classifies `N` the same way while `feed(N)` runs. `replayUntil` now sees `last < N` until `seen(N)` runs after `feed` returns, so `ReplayDone` fires only from the reader's trailing `checkReplayed` or from a `replayUntil` that arrives later. `startAudit`'s read of `replaying` is unaffected.
- New tests in `holder_replay_order_test.go` (`TestHolderReplayOrder*`). They replace `p.events` with an unbuffered channel as the barrier: when the test receives an event, the sender still holds `feedMu`. The gap test adds a `replayStateMapper` marker for the same purpose. Coverage: output/gap/exit-target races, target-before-exit ordering, and targets that feed nothing (partial, stderr, oversize, finished).
- Verification: before the fix (red-first), Output, Gap and ExitTarget failed with "replayUntil(..) ended the replay before record N was applied". After the fix: the targeted `go test -race -run '^(TestHolderIdle|…|TestHolderReplayOrder)' ./internal/wsagent` passed (0 skips); `-count=5 -run '^TestHolderReplayOrder'` passed; `go vet` was clean; and non-race `go test ./internal/wsagent` passed on the wsl-build lane (283s). 0 warnings.
- Review: full scope (correctness, fit, test and performance at `:large`) over f59115c2ef..900cc759d3. All four lenses were clean. The fit lens raised one optional Minor: the gap-mapper wrapper hides `*claudeMapper` from feed dispatch, which the gap test never reaches. It was left as is.
