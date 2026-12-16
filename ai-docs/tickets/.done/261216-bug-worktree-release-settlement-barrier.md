---
title: "worktree.release 유휴 검증의 정산 게시(settlement publication) 경합 배리어 보강"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 019c4b0573fd27bb
completed: 2026-12-16
---

# Synchronize `worktree.release` Idle Validation with In-Flight Child Turn Settlement Publication

## Background

The original report (`b60561bea9`) records that during `v0.55.10` GHA CI Run 1 (`49744882171`, job `153243873910` `go test (ubuntu-latest, lite)`), `TestWorktreeReleaseBackgroundTaskSentinels/codex_and_pi-rpc_unknown_count_is_quiet` failed at `agents-plugin-tool/internal/wsagent/worktree_release_idle_test.go:108`:

```text
close with unknown background count: worktree.release: occupant resilientstubbedsliverirritably is active (sends=1)
```

The draft credits the diagnosis to `id:throwingcongenialseventeenrepost` and the lock and cancellation analysis to `id:unmixedscrimmagebalancingprance`. The tracked code shows the following ordering race in both `v0.55.9 @ e7258a4890` and `release/0.55.10 @ 0d7d6e01fb`.

1. `sendAdmitted` increments cumulative `c.sends` after successful inbox admission (`agents-plugin-tool/internal/wsagent/runner_operations.go#L324-L338`); the turn captures its covered mark separately (`agents-plugin-tool/internal/wsagent/runner_conv_input.go#L827-L834`).
2. On `TurnEnd`, the conversation event loop clears `c.turn` before settlement, making status `StatusIdle` (`agents-plugin-tool/internal/wsagent/runner_events.go#L696-L699`, `agents-plugin-tool/internal/wsagent/runner_events.go#L750-L778`); event dispatch is at `agents-plugin-tool/internal/wsagent/runner_conv.go#L938-L943`.
3. `finishTurnSettlement` intentionally admits child completion mail **before** `commitTurnHolding` (`wsagent/spawn.go:398-420`, `wsagent/child_mail.go:56-58,95-125`), waking the parent immediately (required invariant tested at `wsagent/agent_tools_test.go:118-180`).
4. `checkpointChildTurn` writes `TurnOpen=false` and `LastTurn` to disk at `wsagent/durable_settle.go:64`, then acquires `c.mu` at `:67` and publishes `c.settled` via `publishTurn` at `:78` (`wsagent/spawn.go:623-646`).
5. Production `worktree.release` (`mcp/server_dispatch.go:514-515` -> `mcp/server_dispatch_git_worktree.go:448-452` -> `mcp/worktree_release.go:585-589,705-732` -> `wsagent/worktree_release_idle.go:13-55`, plus forwarded token route `wsagent/children.go:305-320`) holds the checkout release flock and exec fence (`mcp/worktree_release_lock.go:29-86`), drops `ctx` at the idle-closer boundary, and checks `c.mu` without waiting for in-flight settlement publication.

A parent lead awakened by ordinary child completion mail can therefore call `worktree.release` inside the mail-admission-to-`publishTurn` window and receive a spurious conservative refusal `occupant <name> is active (sends=1)`. (Background task sentinel handling of `-1` unknown counts in `codex_mapper.go`, `pirpc_mapper.go`, and `runner_events.go` was verified sound.)

## Decisions

- **(5309)=b (confirmed 2026-12-16):** Ship `v0.55.10` under explicit Owner override because the race is pre-existing in `v0.55.9` with conservative refusal and zero data loss, and fix this concurrency defect properly on `develop` for `v0.55.11` via a dedicated ticket and `ticket-worker-elevated` per `(3823)=a`.
- **(5203) (confirmed 2026-12-16):** Synchronize `worktree.release` idle closure with in-flight child turn settlement using a `c.mu`-protected, memory-only settlement-attempt object (`mark`, completion `chan struct{}`, outcome/error) installed before completion-mail admission in `wsagent/spawn.go` and completed in `publishTurn` (with failed attempts completed with an error so retries do not stall release), paired with propagating `ctx` through `mcp/worktree_release.go`, `wsagent/children.go` (`req.Context()`), and `wsagent/worktree_release_idle.go` so the idle closer can `select` on `attempt.done`, `ctx.Done()`, and `c.done`.
  - **Rejected:** `conv.do` loop sync (`wsagent/runner_conv.go:730-739`) — lacks request cancellation and runs broader inbox work ahead of its callback; `Runner.Wait` (`wsagent/children.go:923-968`) — waits for fresh queued sends/new turns rather than only the active settlement checkpoint, performs non-cancellable preliminary work, and returns `TurnRunning, nil` on cancellation; reordering completion-mail admission after `commitTurnHolding` — violates the required mail-before-checkpoint invariant tested in `wsagent/agent_tools_test.go:118-180`.
- **(5204) (confirmed 2026-12-16):** Compatibility tier **T0 transparent** (`ai-docs/manuals/release-compatibility.md`). Scope is strictly internal method plumbing (`ctx` parameter on the local idle-closer interface / `wsagent` close-idle entry point) and volatile in-memory synchronization across 5 internal files (`mcp/worktree_release.go`, `wsagent/children.go`, `wsagent/worktree_release_idle.go`, `wsagent/runner_conv.go`, `wsagent/spawn.go`); `wsagent/durable_settle.go`, on-disk record schemas, `/mcp` hello, and forwarded token wire payloads remain unchanged.
- **(5205) (confirmed 2026-12-16):** Preserve strict lock ordering, active refusal semantics, zero extra hot-path I/O, and unified test-wait criteria (`ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `rule.unified-test-wait-criteria`):
  - Wait on the settlement barrier **only** when `!turn && bgTasks <= 0`, uncovered sends remain (`sends > max(settled.mark, voided)`), and an active settlement attempt covers that uncovered target (`attempt.mark >= sends`).
  - Fresh sends beyond `attempt.mark` (or uncovered sends with no active attempt) MUST refuse immediately as active without waiting.
  - Release `c.mu` before `select` (holding neither `c.mu` nor `wmu` while waiting), and retain the final atomic close predicate (`worktree_release_idle.go:108-119`) after re-acquiring `c.mu`.
  - Add zero hot-path file I/O; use causal channel barriers and `wstestutil.WaitSignal`/`WaitContext` in all tests with zero new raw sleeps or timers.
- **(5206) (confirmed 2026-12-16):** Extend the blocked-checkpoint test harness with deterministic channel-barrier concurrency tests covering: (1) mail arrival before checkpoint publication, (2) `worktree.release` reaching the settlement wait under its real checkout reservation/exec fence, (3) unblock leading to clean release success, (4) post-write/pre-publication gap, (5) `ctx` cancellation, (6) checkpoint error completion, (7) conversation loop exit (`c.done`), (8) fresh queued mail without an active attempt, (9) sends beyond `attempt.mark` coverage, and (10) mail racing the final atomic close predicate; also tighten sibling disk-only waits (`wsagent/worktree_release_idle_test.go:33-55,99,131,184`).
  - **Rejected:** Updating only `TestWorktreeReleaseBackgroundTaskSentinels` — would leave failure, cancellation, race-on-final-close, and sibling disk-wait exposure unverified.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Delegation Gate (`(3823)=a`):** Concurrency change across 5 internal Go files; requires `ready/` promotion (Sage design + completeness review) and `ticket-worker-elevated` execution.
- The T0 boundary in (5204) preserves both directions of `worktree.children`. Old and new callers send `worktree` and `close_owned_idle` and require `closed_idle` (`mcp/worktree_release.go:723-732`). Both handlers read those fields and acknowledge success in the same format (`wsagent/children.go:305-320`). The attempt is never serialized, so reopening needs no recovery (`wsagent/durable_settle.go:52-78`).
- Existing test callers also require the context signature update at `agents-plugin-tool/internal/mcp/worktree_release_idle_test.go#L26-L26` and `#L172-L172`, `agents-plugin-tool/internal/wsagent/worktree_park_race_test.go#L115-L115`, and `agents-plugin-tool/internal/wsagent/worktree_release_idle_test.go#L55-L55`, `#L105-L105`, `#L190-L190` (tracked HEAD search for `CloseIdleWorktreeChildren`). The five-file decision describes production scope.
- The shared disk-only fixture wait is at `agents-plugin-tool/internal/wsagent/worktree_release_idle_test.go#L81-L85`; lines 99, 131, and 184 call that fixture. The separate disk-only wait is at `#L33-L38`.
- **Required invariant:** Preserve completion-mail admission before `commitTurnHolding` (`wsagent/agent_tools_test.go:118-180`) and keep `wsagent/durable_settle.go` persistence-before-publication semantics intact.

## Prior Decisions

- 261216-bug-v0559-ci-run3-typed-nil-crash-test-budgets-and-ubuntu-shard (2026-12-16, commit): "Keep settledPair callers on one barrier path and exercise it with a bounded hold on the terminal write. Release the hold before joining the loop so publication precedes the final reply." — bearing: supports
- 261215-fix-parked-child-maybepark-worktree-release-race (2026-12-15, commit): "preserve quiet predicate, atomic close, compaction authorization and request body. T0 in-memory fix only." — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "publish durable in-memory coverage only after a successful commit." — bearing: constrains
- 865744857b (2026-12-15, commit): "Mail receipt precedes settlement, so synchronize the existing nudge and continuation status checks on the child loop." — bearing: constrains
- 261214-feat-subagent-mail-debounce-and-batch-deprecation (2026-12-14, commit): "Gate only through MailPeeker (type assertion on Options.Mail); plain LeadMail/fakeMail keeps immediate delivery." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Five production files in Decisions (5204), plus existing test callers listed in Constraints. |
| scope.surface | cross-module | wsagent.Runner.CloseIdleWorktreeChildren implements the MCP-local worktreeIdleCloser interface; forwarded HTTP handler also calls it. |
| scope.new_public_symbol | no | Existing exported CloseIdleWorktreeChildren gains context; attempt object is internal. |
| scope.new_type_contract | yes | CloseIdleWorktreeChildren context parameter and in-memory attempt completion contract, Decisions (5203). |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/worktree_release_idle_test.go; agents-plugin-tool/internal/mcp/worktree_release_idle_test.go; agents-plugin-tool/internal/wsagent/worktree_park_race_test.go. |
| complexity.reuse_points | confirmed | checkpointChildTurn, publishTurn, closeOneWhen, and TestSettledPairWaitsForChildCheckpoint blocked-writer harness. |
| complexity.side_effect_risk | high | Waiting runs beneath checkout release reservation and exec fence; cancellation and lock ordering govern progress. |
| risk.correctness | high | Attempt mark coverage must distinguish settlement from fresh input and checkpoint failure. |
| risk.fit | moderate | Preserve parking retries and mail-before-checkpoint ordering while threading context across modules. |
| risk.test | high | Ten deterministic concurrency cases include post-write publication gap and atomic-close race under real release locks. |
| risk.security_or_contract | moderate | Ownership and active refusal predicates must survive cancellation and queued-mail races; memory-only T0 scope is confirmed. |

## Phases

### Phase 1: Settlement-Publication Barrier in `worktree.release` Idle Closure and Deterministic Concurrency Tests

Eliminate the spurious `occupant ... is active (sends=1)` refusal when `worktree.release` runs after child completion mail wakes the parent but before `publishTurn` updates `c.settled` under `c.mu`, while maintaining strict refusal semantics for genuinely active or newly-messaged occupants, deadlock safety under checkout release locks, and end-to-end context cancellation.

**Intended behavior:**
- Install a `c.mu`-protected in-memory settlement-attempt record (`mark`, `done chan struct{}`, outcome/error) before completion-mail admission in `wsagent/spawn.go` and complete it on `publishTurn` (or with an error on checkpoint failure so retries do not stall `worktree.release`).
- Propagate request `ctx` through `mcp/worktree_release.go`, `wsagent/children.go` (`req.Context()`), and `wsagent/worktree_release_idle.go`.
- In idle closure, when `!turn && bgTasks <= 0` and `sends > max(settled.mark, voided)`, wait without holding `c.mu` or `wmu` (`select` on `attempt.done`, `ctx.Done()`, `c.done`) if and only if an active attempt satisfies `attempt.mark >= sends`; otherwise refuse immediately. Re-evaluate the final atomic close predicate (`worktree_release_idle.go:108-119`) under `c.mu` after wake.
- Add the deterministic 10-case gap/cancellation/failure/race test suite and tighten sibling disk-only waits per `(5206)`.

**Verification boundary:**
- Deterministic Go unit/concurrency tests covering the exact mail-before-publication and post-write/pre-publication gaps, cancellation, checkpoint failure, loop shutdown, fresh queued input (with and without active attempt), sends beyond attempt coverage, and mail racing the final atomic close predicate.
- `go test -race -count=10 -run TestWorktreeRelease ./internal/wsagent ./internal/mcp` and full `go test -race -timeout 40m ./internal/wsagent/... ./internal/mcp/...` (run from `agents-plugin-tool/` via `ws/exec.locked`) pass cleanly, including `TestSettledPairWaitsForChildCheckpoint` mail-before-checkpoint invariants (`agents-plugin-tool/internal/wsagent/agent_tools_test.go#L153-L180`).
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baselined wait sites or Windows parity violations.

### Result (a60e7ee914) - 2026-12-16

- Local and forwarded idle closure now carry the request context. A child registers one in-memory attempt before admitting completion mail. A successful checkpoint publishes coverage before waking waiters. Failure ends that attempt even if a retry starts immediately.
- Release waits outside both child locks only for an attempt covering all outstanding sends. Cancellation and loop exit interrupt the wait. The checkout reservation and exec fence stay in place while release waits. The final close rechecks activity and queued mail under the child mutex. Mail still precedes the checkpoint and persistence still precedes publication. No wire, disk or hot-path I/O changes (T0).
- Added causal tests across the mail, write and publication boundaries, including the real MCP release handler, failure, cancellation, loop exit, fresh sends and the final close race. The idle fixtures now wait for published coverage. Follow-up `093565af1b` isolates cancellation after token rejoin and mailbox-only refusal at both checks, and holds publication with an unknown background count.
- `go test -race -parallel 2 -count=10 -run TestWorktreeRelease` passed separately for `./internal/wsagent` (350 pass events, Go 1.23.12, GOMAXPROCS=2) and `./internal/mcp` (580, Go 1.26.2, GOMAXPROCS=4, `-timeout 25m`). No skips or warnings.
- `go test -race -timeout 40m` passed separately on Go 1.23.12 for `./internal/wsagent/...` (GOMAXPROCS=2, `-parallel 1`, 6,566 pass events, six skips, two expected capped-checkpoint warnings) and `./internal/mcp/...` (GOMAXPROCS=4, 6,442 pass events, 13 skips, zero warnings). This includes `TestSettledPairWaitsForChildCheckpoint`. Earlier macOS Go 1.26.2 runs hit ThreadSanitizer subprocess crashes and timing failures. No tests were excluded on retry. The final follow-up changed only wsagent tests, so the MCP results from `a60e7ee914` still apply.
- An earlier wsagent rerun failed two unrelated record observations. `TestAgyHeldFinalAndSuccessorPersistTogether/report=false` captured Turn 1 (`Sends=1`, `Voided=0`) at `worker_holder_recovery_test.go:690`. The same failure occurred once in five diagnostic race runs with base `4b48e51c9b` overlaid on wsagent (vet disabled only for the overlay). `TestCollectionConversationReportsDeliveredTogether` read beta with `TurnOpen=true` at `agent_collection_test.go:217` after steering but before the checkpoint. It passed five focused repeats. The lead is tracking these tests separately.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed with no warnings. Removed two legacy exceptions and added none. Formatting and `git diff --check` passed.
- Full correctness, fit, test and performance review covered `4b48e51c9b..a60e7ee914` and the test repair `a60e7ee914..093565af1b`. No Critical or Important findings. Three minor test variants remain outside direct coverage — positive background count during blocked publication, a second attempt during one release, and mail still awaiting watcher claim.
