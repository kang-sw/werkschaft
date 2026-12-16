---
title: "worktree.release 유휴 검증의 정산 게시(settlement publication) 경합 배리어 보강"
---

# Synchronize `worktree.release` Idle Validation with In-Flight Child Turn Settlement Publication

## Background

During `v0.55.10` GHA CI Run 1 (`49744882171`, job `153243873910` `go test (ubuntu-latest, lite)`), `TestWorktreeReleaseBackgroundTaskSentinels/codex_and_pi-rpc_unknown_count_is_quiet` failed at `agents-plugin-tool/internal/wsagent/worktree_release_idle_test.go:108`:

```text
close with unknown background count: worktree.release: occupant resilientstubbedsliverirritably is active (sends=1)
```

Independent `explore:xlarge` investigation (`id:throwingcongenialseventeenrepost`) and lock/cancellation design analysis (`id:unmixedscrimmagebalancingprance`) confirmed a pre-existing production ordering race (identical blobs in `v0.55.9 @ e7258a4890` and `release/0.55.10 @ 0d7d6e01fb`):

1. `sendAdmitted` increments cumulative `c.sends` (`wsagent/spawn.go:244-249`, `wsagent/runner_operations.go:324-338`, `wsagent/runner_conv_input.go:827-834,1031-1057`).
2. On `TurnEnd`, the conversation event loop clears `c.turn` before settlement, making status `StatusIdle` (`wsagent/runner_conv.go:938-943`, `wsagent/runner_events.go:273-275,696-699,747,771-778`).
3. `finishTurnSettlement` intentionally admits child completion mail **before** `commitTurnHolding` (`wsagent/spawn.go:398-420`, `wsagent/child_mail.go:56-58,95-125`), waking the parent immediately (required invariant tested at `wsagent/agent_tools_test.go:118-180`).
4. `checkpointChildTurn` writes `TurnOpen=false` and `LastTurn` to disk at `wsagent/durable_settle.go:64`, then acquires `c.mu` at `:67` and publishes `c.settled` via `publishTurn` at `:78` (`wsagent/spawn.go:623-646`).
5. Production `worktree.release` (`mcp/server_dispatch.go:514-515` -> `mcp/server_dispatch_git_worktree.go:448-452` -> `mcp/worktree_release.go:585-589,705-732` -> `wsagent/worktree_release_idle.go:13-55`, plus forwarded token route `wsagent/children.go:305-320`) holds the checkout release flock and exec fence (`mcp/worktree_release_lock.go:29-86`), drops `ctx` at the idle-closer boundary, and checks `c.mu` without waiting for in-flight settlement publication.

A parent lead awakened by ordinary child completion mail can therefore call `worktree.release` inside the mail-admission-to-`publishTurn` window and receive a spurious conservative refusal `occupant <name> is active (sends=1)`. (Background task sentinel handling of `-1` unknown counts in `codex_mapper.go`, `pirpc_mapper.go`, and `runner_events.go` was verified sound.)

## Decisions

- **(5309)=b (confirmed 2026-12-16):** Ship `v0.55.10` under explicit Owner override because the race is pre-existing in `v0.55.9` with conservative refusal and zero data loss, and fix this concurrency defect properly on `develop` for `v0.55.11` via a dedicated ticket and `ticket-worker-elevated` per `(3823)=a`.

## Open Decision Queue

Last ID: (5206)

- (5203) [open] [technical] Use a `c.mu`-protected memory-only settlement-attempt notification plus `ctx` propagation into idle closure
  - `c.mu`-protected settlement-attempt object (`mark`, completion `chan struct{}`, outcome/error) installed before mail admission in `wsagent/spawn.go` and completed in `publishTurn` (with failed attempts completed with an error so retries do not stall release), paired with propagating `ctx` through `mcp/worktree_release.go`, `wsagent/children.go` (`req.Context()`), and `wsagent/worktree_release_idle.go` to `select` on `attempt.done`, `ctx.Done()`, and `c.done`, over:
    - `conv.do` loop sync (`wsagent/runner_conv.go:730-739`), which lacks request cancellation and executes broader inbox work ahead of its callback;
    - `Runner.Wait` (`wsagent/children.go:923-968`), which targets fresh queued sends/new turns rather than only the active settlement checkpoint, performs non-cancellable preliminary work, and returns `TurnRunning, nil` on cancellation;
    - reordering completion-mail admission after `commitTurnHolding`, which directly violates the required mail-before-checkpoint invariant tested in `wsagent/agent_tools_test.go:118-180`.
- (5204) [open] [announced] Classify as T0 transparent compatibility
  - Citation: `ai-docs/manuals/release-compatibility.md` — changes internal method plumbing (`ctx` parameter on local idle-closer interface / `wsagent` close-idle entry point) and volatile in-memory synchronization across 5 internal files (`mcp/worktree_release.go`, `wsagent/children.go`, `wsagent/worktree_release_idle.go`, `wsagent/runner_conv.go`, `wsagent/spawn.go`); `durable_settle.go`, on-disk record schemas, `/mcp` hello, and forwarded token wire payloads remain unchanged.
- (5205) [open] [announced] Preserve lock ordering, strict active refusals, zero extra hot-path I/O, and unified test-wait criteria
  - Citation: `AGENTS.md` `### Implementation Conventions` (`ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `rule.unified-test-wait-criteria`) — wait only when `!turn && bgTasks <= 0`, uncovered sends remain (`sends > max(settled.mark, voided)`), and an active settlement attempt covers that uncovered target (`attempt.mark >= sends`); fresh sends beyond `attempt.mark` refuse immediately; release `c.mu` before `select` (holding neither `c.mu` nor `wmu` during wait); retain the final atomic close predicate (`worktree_release_idle.go:108-119`); add zero hot-path file I/O; use causal channel barriers and `wstestutil.WaitSignal`/`WaitContext` in all tests with zero new raw sleeps/timers.
- (5206) [open] [technical] Add deterministic gap/cancellation/failure regression tests and tighten sibling disk-only waits in `worktree_release_idle_test.go`
  - Extend the blocked-checkpoint test harness with deterministic channel barriers covering: mail arrival before checkpoint publication, release reaching settlement wait under its real checkout reservation/exec fence, unblock -> release succeeds, post-write/pre-publication gap, context cancellation, checkpoint error, loop exit (`c.done`), fresh queued mail without an attempt, sends beyond attempt coverage, and mail racing final atomic close, plus tighten sibling disk-only waits (`wsagent/worktree_release_idle_test.go:33-55,99,131,184`), over updating only `TestWorktreeReleaseBackgroundTaskSentinels` (which would leave failure/cancellation/sibling exposure unverified).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Delegation Gate (`(3823)=a`):** Concurrency change across 5 internal Go files; requires `ready/` promotion (Sage design + completeness review) and `ticket-worker-elevated` execution.
- **Required invariant:** Preserve completion-mail admission before `commitTurnHolding` (`wsagent/agent_tools_test.go:118-180`) and keep `wsagent/durable_settle.go` persistence-before-publication semantics intact.

## Phases

### Phase 1: Settlement-Publication Barrier in `worktree.release` Idle Closure and Deterministic Concurrency Tests

Eliminate the spurious `occupant ... is active (sends=1)` refusal when `worktree.release` runs after child completion mail wakes the parent but before `publishTurn` updates `c.settled` under `c.mu`, while maintaining strict refusal semantics for genuinely active or newly-messaged occupants, deadlock safety under checkout release locks, and end-to-end context cancellation.

*(Queued design details `(5203)`–`(5206)` await Owner acknowledgement before `ready/` promotion and `## Decisions` persistence.)*

**Verification boundary:**
- Deterministic Go unit/concurrency tests covering the exact mail-before-publication and post-write/pre-publication gaps, cancellation, checkpoint failure, loop shutdown, fresh queued input (with and without active attempt), sends beyond attempt coverage, and mail racing the final atomic close predicate.
- `go test -race -count=10 -run TestWorktreeRelease ./internal/wsagent ./internal/mcp` and full `go test -race ./internal/wsagent/... ./internal/mcp/...` pass cleanly, including `TestAgentTools` mail-before-checkpoint invariants.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baselined wait sites or Windows parity violations.
