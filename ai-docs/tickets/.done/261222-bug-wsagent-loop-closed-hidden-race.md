---
title: "wsagent 루프 경로의 비잠금 closed/hidden 읽기 데이터 레이스 수정"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: d7173d10a21d0fa8
completed: 2026-12-22
---

# Fix unlocked `closed`/`hidden` reads in `wsagent` loop paths (`TestStopTreeGuardPerNodeRecheck` race)

## Background

Pre-existing `-race` failure on `origin/develop` (`b539bb41f2d1`) surfaced during Slot 1 verification (Sub Dogfood `#262`, blocking future full-suite `-race` review sweeps and release gates).

`TestStopTreeGuardPerNodeRecheck` (`agents-plugin-tool/internal/wsagent/stop_tree_guard_test.go:187`, with the closed-reset write at `:236`) reports a Go data race against `(*conv).mailChanged` (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:31`):

- **Root cause (production concurrency bug exposed by the test):** `c.closed` and `c.hidden` (`agents-plugin-tool/internal/wsagent/runner_conv.go:171,180`) are plain `bool` fields documented as guarded by `c.mu` (`runner_conv.go:134-137`), with atomic mirrors (`runner_conv.go:72-86`, `agent_admission.go:201-214`) intended for lock-free readers. Production writers mutate `c.closed` and `c.hidden` under `c.mu` — including external `SetHidden` via `setStatus` (`visibility.go:62,79`), `durable_close.go:131-133`, `runner_events.go:1293-1311`, and `runner_conv_state.go:296-302,627-628`. However:
  1. `runner_conv_input.go` reads plain `c.closed` and `c.hidden` **without holding `c.mu`** on the loop goroutine at `:31` (`mailChanged`), `:250` (`steersMail`), and `:397` (`canKick`).
  2. `conv` has `closedMirror atomic.Bool` synced by `syncStateLocked()` (`agent_admission.go:201-214`), but **no `hiddenMirror atomic.Bool`**.
  3. One production writer — `abortClone` (`agents-plugin-tool/internal/wsagent/session_migration_clone.go:44-48`) — sets `c.closed` under `c.mu` without calling `syncStateLocked()`, leaving `closedMirror` stale.
  4. Other non-test unlocked loop readers in `internal/wsagent/` (e.g., `runner_conv.go:992`, `pending_restart_admission.go:40`) show the same pattern and must be audited in the same pass. `router_board.go#L60-L66` already holds `c.mu` and is not an unlocked-reader example.
  5. `TestStopTreeGuardPerNodeRecheck`'s closed subtest (`stop_tree_guard_test.go:231-237`) writes `root.closed` under `root.mu.Lock()` directly instead of through `root.setStatus(...)`, leaving `closedMirror` out of sync with `root.closed` during the subtest.

Source facts checked read-only at /Users/kang-sw/devenv, HEAD b539bb41f2d1fbdda6608d6d07d276f5be9e11dc on 2026-12-22. Source paths in this ticket are relative to that checkout. The historical Slot 1 / Dogfood #262 failure report has not been independently reproduced during fact population.

## Decisions

All decisions below are low-risk internal concurrency-bug fixes auto-confirmed under `pref.low-risk-autonomy-ci-soak-and-sweeps` and `pref.drain-first-and-dogfood-batch-triage` (no user-visible behavior, API, wire, or compatibility change):

- **(6472) Complete the atomic mirror invariant for both `closed` and `hidden`.**
  - Add `hiddenMirror atomic.Bool` beside `closedMirror` on `conv` (`agents-plugin-tool/internal/wsagent/runner_conv.go:72-86`).
  - Store `c.hiddenMirror.Store(c.hidden)` inside `syncStateLocked()` (`agents-plugin-tool/internal/wsagent/agent_admission.go:201-214`) and at pre-publication initialization (`agents-plugin-tool/internal/wsagent/runner_conversation.go:445`).
  - Add the missing `c.syncStateLocked()` call inside `abortClone`'s existing `c.mu` critical section (`agents-plugin-tool/internal/wsagent/session_migration_clone.go:44-48`) and verify every other production writer of `c.closed` / `c.hidden` in `internal/wsagent/` syncs the mirrors under `c.mu`.
  - Rejected: omitting `hiddenMirror` or patching only `c.closed` (leaves the production `SetHidden` vs loop `mailChanged`/`steersMail`/`canKick` data race live).
- **(6473) Migrate lock-free readers in `runner_conv_input.go` and sibling unlocked loop paths to `closedMirror.Load()` / `hiddenMirror.Load()`.**
  - Replace unlocked reads of `c.closed` and `c.hidden` at `runner_conv_input.go:31` (`mailChanged`), `:250` (`steersMail`), and `:397` (`canKick`) with `c.closedMirror.Load()` and `c.hiddenMirror.Load()`.
  - Audit all non-test reads of `c.closed` and `c.hidden` across `agents-plugin-tool/internal/wsagent/` (including `runner_conv.go:992`, `pending_restart_admission.go:40`; `router_board.go:60-66` is already locked) and convert any unlocked reader (not holding `c.mu` and not pre-publication) to `closedMirror.Load()` / `hiddenMirror.Load()`.
  - Rejected: taking `c.mu` inside `mailChanged`, `steersMail`, or `canKick` (contradicts the documented lock-free reader contract in `agent_admission.go:201-203` and risks lock-ordering/reentrancy issues across `canKick`'s varied callers).
- **(6474) Align `stop_tree_guard_test.go` with `setStatus` and add a targeted `-race` regression test.**
  - Update `TestStopTreeGuardPerNodeRecheck`'s closed subtest (`agents-plugin-tool/internal/wsagent/stop_tree_guard_test.go:231-237`) to toggle `root.closed` via `root.setStatus(func() { root.closed = true })` / `false` so flag and mirror stay consistent (as belt-and-braces hygiene, NOT as the sole fix).
  - Add a targeted `-race` regression test in `agents-plugin-tool/internal/wsagent/` exercising concurrent `SetHidden` / `closed` mutations against `mailChanged` / `steersMail` / `canKick` using causal barriers / unified wait helpers (no `time.Sleep`, no raw timers, no fixed timeouts, compliant with `ai-docs/manuals/testing.md`).
  - Rejected: test-only workarounds (quiescing the loop or mutating via `root.do`) without fixing production readers (would mask the real production `SetHidden` data race).
- **Compatibility tier: T0 transparent.**
  - Pure internal Go struct synchronization in `internal/wsagent`. No MCP tool/argument, wire payload, store schema, or config surface changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/testing.md` (strictly obey unified wait criteria: `wstestutil.Wait` / `WaitSignal` / causal barriers only; no new `time.Sleep`, `time.After`, raw timers, or `context.WithTimeout`; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must stay green).
- Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Preserve `treeNodeGuard`'s existing mirror fast-path plus `c.mu`-guarded ground-truth check (`stop_tree.go:717-724`); do not weaken StopTree admission guarantees.
- Introduce no new `c.mu` lock acquisitions on lock-free reader paths.

## Prior Decisions

- 99ffa0f3a2a6 (2026-12-20, commit): "treeNodeGuard rechecked per node before retirement plus an in-loop board/migration recheck, reporting guarded nodes as process failures while independent nodes continue." — bearing: constrains
- cd128802f2b2 (2026-12-20, commit): "Wake boundary: per-conv atomic latch set before and inside each retirement" — bearing: constrains
- 261215-fix-parked-child-maybepark-worktree-release-race (2026-12-15, commit): "Keep OwnsLive and isAwake on the combined mirror while exposing closed-only state for deletion without blocking on publication." — bearing: constrains
- f8a0e46b4df7 (2026-12-15, commit): "Keep the actor fenced in memory, including incidental writes" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/runner_conv.go; agent_admission.go; runner_conv_input.go; runner_conversation.go; session_migration_clone.go; stop_tree_guard_test.go |
| scope.surface | internal | Existing private conv fields and methods within internal/wsagent |
| scope.new_public_symbol | no | Phase 1 adds only private hiddenMirror state |
| scope.new_type_contract | no | No signature or shared data contract change in Phase 1 |
| scope.test_surface | unknown | Existing stop_tree_guard_test.go changes; location of new regression test is unspecified |
| complexity.reuse_points | confirmed | syncStateLocked and setStatus in agent_admission.go#L201-L214 and runner_conv_state.go#L362-L370 |
| complexity.side_effect_risk | moderate | Mirror values gate mail delivery and process starts |
| risk.correctness | high | All post-publication writers must synchronize mirrors while unlocked readers change across lifecycle paths |
| risk.fit | moderate | Must retain existing lock boundaries and StopTree admission checks |
| risk.test | high | Race coverage must exercise concurrent visibility and close mutations without masking production reads |
| risk.security_or_contract | moderate | Lifecycle admission must preserve StopTree and migration fences under T0 scope |

## Phases

### Phase 1: Add `hiddenMirror`, fix missing mirror sync, migrate unlocked readers, and add `-race` coverage

1. Add `hiddenMirror atomic.Bool` to `conv` (`runner_conv.go`), keep it synced in `syncStateLocked()` (`agent_admission.go`) and pre-publication initialization (`runner_conversation.go:445`), and add the missing `syncStateLocked()` in `abortClone` (`session_migration_clone.go:44-48`).
2. Audit all production writes to `c.closed` and `c.hidden` in `agents-plugin-tool/internal/wsagent/` to confirm every post-publication write holds `c.mu` and syncs mirrors.
3. Replace lock-free reads of `c.closed` / `c.hidden` in `runner_conv_input.go` (`:31`, `:250`, `:397`) and any other audited non-test unlocked readers in `agents-plugin-tool/internal/wsagent/` (`runner_conv.go:992`, `pending_restart_admission.go:40`, etc.; retain the already locked `router_board.go:60-66` reads) with `c.closedMirror.Load()` / `c.hiddenMirror.Load()`.
4. Update `stop_tree_guard_test.go:231-237` to mutate `root.closed` via `root.setStatus(...)` and add a targeted `-race` regression test covering concurrent `SetHidden` / `closed` mutations vs `mailChanged` / `steersMail` / `canKick` compliant with `ai-docs/manuals/testing.md`.

#### Verification

From `agents-plugin-tool/`:
- `go test -race ./internal/wsagent/ -run 'TestStopTreeGuardPerNodeRecheck' -count=5` — must PASS with zero race warnings.
- `go test -race ./internal/wsagent/ -run 'TestStopTreeGuard|<new-race-regression-test>' -count=3` — must PASS cleanly.
- `go test ./internal/wstestutil/ -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (definitions: `agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`, `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`) — must PASS cleanly.
- `go vet ./internal/wsagent/` — must PASS cleanly.
- Heavy package verification via `exec.locked`: `go test -race ./internal/wsagent/` (split/targeted as appropriate per `policy.exec-locked-discipline`).

### Result (58ac74c082) - 2026-12-22

- Added `hiddenMirror` to `syncStateLocked` and synchronized `abortClone` before releasing `c.mu`. Startup seeds visibility immediately after restore. The early summary owner records identity, and reattachment can call `wantAwake` before the final sync that precedes publication in `r.convs` and `liveOwners`.
- Converted 90 closed and 23 hidden reads across 94 guard lines, including `mailChanged`, `steersMail`, `canKick` and `wantAwake`. The remaining plain conversation accesses require the mutex or occur during initialization. StopTree retains the mirror fast path and locked recheck. Migration fences and lock ordering are unchanged. T0 internal synchronization only.
- Updated fixtures and the StopTree guard test to publish both flag transitions. The regression drives the four loop readers against bounded concurrent `setStatus` mutations on an isolated conversation. Real `SetHidden` serializes through the loop, so a second subtest checks hide and restore against concurrent mirror loads. Clone rollback checks both closed mirrors.
- `GOMAXPROCS=2 go test -race -count=25` passed all 75 runs of the per-node recheck, permission recovery and lifecycle regression. The broader StopTree guard, lifecycle and clone-failure selection passed 84 runs at `-count=3`. Go overlays restoring the old readers reproduced six race warnings in the three input guards and one in `wantAwake`.
- `GOMAXPROCS=4 go test -race -count=1 -parallel 4 -timeout 30m -skip '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent/...` passed 3,568 top-level tests with six helper/live skips, zero race warnings and two expected capped-checkpoint log warnings. The excluded scanner failed on unchanged `e086f3ef4e` with four dashboard `plan_usage*` matches tracked by #261. An earlier run exceeded the outer timeout. Four failures at higher parallelism (two Git subprocess crashes, FIFO ordering and collection record timing) passed ten focused repeats each and the integrated rerun.
- Both unified wait and Windows static guards, `go vet ./internal/wsagent/...`, the Windows amd64 `./cmd/ws-mcp/...` build, changed-file formatting and `git diff --check` passed.
- Full review of `e086f3ef4effe4ee473754f76d80a27922671a8e..58ac74c082de4f510b1e62bfd537a1e4bf2f6321` returned four clean large-tier receipts with no escalations. Startup and reattachment have separate coverage. The early visibility store during reattachment has no isolated test.
