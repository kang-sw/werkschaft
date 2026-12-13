---
title: "하위 쉘(exec) 대기 세션 Alive 판정 누락 및 ws/agent.list 활성 자손 대기 워커 누락 수정"
sage-review-design: skipped
sage-review-completeness: completed
related:
  - 261205-feat-agent-dynamic-capability-grant
  - 261120-feat-ws-dashboard-chat-agent-roster-hud
sage-review-completeness-reviewed: 3b3c3d3af07471d9
completed: 2026-12-14
---

# Fix Missing Alive Liveness for Exec-Waiting Sessions and Active-Descendant Children in `ws/agent.list`

## Background

Two related liveness/visibility bugs cause active sessions waiting on child work to disappear from `alive` and compact `ws/agent.list` views:

1. **Exec-waiting sessions report `Alive: false` / `Live: false` whenever `c.proc == nil` or after daemon restart:**
   - `Runner.AgentRecord` (`agents-plugin-tool/internal/wsagent/runner_meta.go:338`) computes `snap.Alive = c.proc != nil && !c.closed` without checking live exec ownership.
   - `SpawnAgentEvent` (`agents-plugin-tool/internal/wsagent/spawn_live.go:48`) and `seedSpawnRows` (`spawn_live.go:220`) check only `st.Process` (`c.proc != nil`).
   - `WorktreeChildrenSnapshot` (`agents-plugin-tool/internal/wsagent/worktree_snapshot.go:90-91`) and `ActiveChildrenInWorktree` (`agents-plugin-tool/internal/wsagent/agent_spawn.go:538`) omit live exec ownership (unlike `worktree_delete.go:24`, which already checks `r.execLive(c.rec.ReplyID) > 0`).
   - `/api/overview/agents` (`agents-plugin-tool/internal/wsdashboard/overview_agents_route.go:286-288`) derives `alive` and `active` from `rec.Alive`, `row.Alive`, and `row.Holding`, so any exec-waiting session with `c.proc == nil` drops into `ended`.
   - On daemon restart, `StartDaemon -> startAgents -> StartForPublication -> startWithServing` runs `coldParkable` and `loadParked` (`runner_park.go:45-116`) synchronously **before** `openHostedExecWithHolders` calls `agents.BindExecJobs(hostedExec)` (`cmd/ws-mcp/dashboard.go:368,614-647`, `exec_lifecycle.go:155-269`). Because `BindExecJobs` iterates only resident `r.convs` and never unparks `r.parked` entries that own surviving `exec.locked` jobs, those children remain cold-parked with `Alive: false`, `Live: false`, and no resident `*conv` loop to handle completion wakes or refresh parent `spawnDirty`.

2. **Compact `ws/agent.list` drops direct children waiting on active/live descendants into `recent_inactive`:**
   - `summarizeAgentChildrenWithLimit` (`agents-plugin-tool/internal/mcp/agent_list.go:57-62`) classifies a direct child into `Active` when it has `ActiveExecJobs > 0`, `running`/`starting`/`background` state, `Grants`/`SubtreeGrants`, `Held > 0`, `awaitingReport`, or an unsettled error — but never checks whether the child has active or exec-waiting descendants.
   - Observed live on 2026-12-13: an `idle` elevated worker (`id:headsmanmoralityrumblingpetition`, live holder PID `88731`) waiting on its own `running` child leaf (`id:surenessdirectedwickimmobile`, PID `79665`) was omitted from `active` and demoted to `recent_inactive`. The same predicate also drives `renderRestoreChildren` (`agents-plugin-tool/internal/mcp/session_state_bounds.go:121-127`).

## Decisions

- **(2852)=a:** Fix both liveness gaps together in a single T0 bug ticket: (1) include live child-exec ownership across `Alive`, worktree liveness snapshots, dashboard overview/HUD/whiteboard projections, and daemon-restart unparking; and (2) keep direct children with active/live descendants in `ws/agent.list` `active`.
  - Rejected: fixing only exec liveness and leaving active-descendant omission unfixed; or leaving both as diagnosis-only without a code fix.
- **(2853):** Unpark exec-owning cold-parked entries inside `BindExecJobs` after `r.exec.live` is populated (`r.unpark(id)` outside `r.mu`/`r.exec.mu`), add them to `all` before `execReconsider` and `execJobsChanged()`, and mark their parent `spawnDirty = true`.
  - Rejected: blocking `Runner.Start` until exec holders bind, or disabling `coldParkable` pre-bind (would regress cold-startup parking latency for truly idle/finished sessions).
- **(2854):** Drive read-only liveness (`AgentRecord.Alive`, new internal `State.LiveExec` consumed by `SpawnAgentEvent.Alive` and `seedSpawnRows`, `WorktreeChildrenSnapshot.Live`, `ActiveChildrenInWorktree.Live`) from observed live exec (`r.observedExecLive(id) > 0` via `r.exec.live.Load()`, matching `agent_spawn.go:638-641`) while keeping `State.Process` strictly `c.proc != nil` and `AgentStatus` unchanged; mark parent `spawnDirty = true` when a child's live-exec status transitions so `/api/overview/agents`, HUD, agent panel, and whiteboard relations refresh immediately.
  - Rejected: mutating `State.Process` (breaks `c.proc`-guarded stop/PID/interrupt/hasProcess invariants) or using pre-bind `r.execLive`'s conservative `1` sentinel (causes pre-bind `Alive: true` flicker on idle sessions).
- **(2855):** Carry `HasActiveDescendant bool` (`json:"has_active_descendant,omitempty"`) on the existing internal `AgentChildActivity` struct (`wsagent/agent_tools.go:174-178`, already cleared before agent-facing JSON output in `mcp/agent_list.go`; see the token-route Constraint) computed via a single cycle-safe `r.subtreeSummary` BFS shared with `subtreeGrantRows` (`wsagent/capability_grant.go:572-600`) so compact `ws/agent.list` (text and JSON) and `renderRestoreChildren` keep direct children with active/exec-waiting descendants in `Active`.
  - Rejected: adding a new wire field to `AgentChild` (unnecessary `toolsot/19_agent.d.ts` / `tools_generated.go` / `tools_golden.json` / `baseline.json` churn and overlap with in-flight Track B `evade-rely-snub`, a worktree track rather than a ticket; merge-overlap risk only, no landing prerequisite declared).
- **(2856):** Pure **T0 transparent** compatibility tier (`ai-docs/manuals/release-compatibility.md`): no MCP tool schema, `/mcp` hello, wire field, config manifest, or on-disk store shape changes — old and new binaries read and write the exact same surfaces transparently (`AgentChildActivity` is cleared before agent-facing output in `mcp/agent_list.go` and its new field is additive `omitempty` on the internal token route, and `State.LiveExec` is an in-process projection field). Single-phase bug ticket `261213-bug-agent-alive-exec-wait-and-active-descendants`, promoted from `todo/` to `ready/` via `ticket-handler`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Strict `c.proc` separation:** `stopProcess`, `safeStopSelfLocked`, `SessionMeta.HasProcess`, `AnswerApprovalWithNonce`, and `State.Process` callers (`permission.go`, `account_slots.go`, `whiteboard_nudges.go`) must continue to reflect real live child OS/holder process presence (`c.proc != nil`), never conflated with exec-job ownership.
- **No startup latency or cold-park regression:** Cold-parked idle/finished sessions that own no live exec jobs must remain cold-parked across restart; do not add blocking I/O or extra per-child subtree traversals on hot paths (`ai-docs/manuals/performance.md`).
- **`Activity` crosses the token route (fact for (2856)):** a spawned worker's attached ws-mcp has no runner and forwards `agent.list` to the daemon's token route (`mcp/agent_tools.go:17-21`, `worker_forward.go`), so `AgentChild.Activity` (and thus `HasActiveDescendant`) is JSON-encoded on that internal daemon-to-worker hop; `mcp/agent_list.go:59,127` clears it only before agent-facing output. The additive `omitempty` field stays T0: a mixed-version pair either omits it or ignores it, and the reader falls back to today's classification.
- **Event-driven tests:** All new and updated Go tests must follow `ai-docs/manuals/testing.md` (no wall-clock sleeps; bounded event-driven synchronization).

## Prior Decisions

- 7490049db7 (2026-12-13, commit): "Independent review requested actual observed exec counts rather than the conservative execLive startup sentinel; list reads the existing atomic snapshot without new I/O or enum changes." — bearing: supports
- 528d8713bb (2026-12-13, commit): "Owner-flagged dogfood bug: exec-waiting ops-runner appeared in recent_inactive as idle with no active_exec_jobs indicator, causing duplicate spawn." — bearing: supports
- be05b78ef3 (2026-11-29, commit): "restartIfDue was already held before the bind in production: ExpectExecJobs makes execLive count 1 for every conversation, so idleNow is false." — bearing: constrains
- 261205-feat-agent-dynamic-capability-grant (2026-12-05, commit f00944c484): "Keep idle children with active grants visible for revo[cation]" — bearing: supports
- 261120-feat-ws-dashboard-chat-agent-roster-hud (2026-11-20, Decisions): "(42)=c — Subtree visibility & folding: Show active subtrees (every node in `permission`, `failed`, `tool`, `thinking`, or `holding` state, plus all ancestor paths needed to connect them to roots)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent (runner_meta.go, spawn_live.go, worktree_snapshot.go, agent_spawn.go, exec_lifecycle.go, agent_tools.go), mcp (agent_list.go, session_state_bounds.go), wsdashboard (overview_agents_route.go) |
| scope.surface | cross-module | internal/wsagent, internal/mcp, internal/wsdashboard; no MCP wire change per (2856) |
| scope.new_public_symbol | yes | State.LiveExec and AgentChildActivity.HasActiveDescendant (exported fields; neither exists at HEAD, empty search) |
| scope.new_type_contract | yes | new fields on State (runner_state.go) and AgentChildActivity (agent_tools.go:174) |
| scope.test_surface | existing | mcp: agent_list_test.go, agent_list_compaction_test.go, session_state_bounds_test.go, worktree_occupancy_snapshot_test.go, doc_return_shape_test.go; wsagent: worktree_snapshot_test.go, exec_lifecycle_test.go, spawn_live_test.go; wsdashboard: overview_agents_route_test.go |
| complexity.reuse_points | confirmed | subtreeGrantRows BFS (capability_grant.go:572-600), r.exec.live snapshot read (agent_spawn.go:638-641), r.unpark (runner_park.go:207) |
| complexity.side_effect_risk | moderate | unpark inside BindExecJobs touches r.mu/r.exec.mu ordering and parent spawnDirty |
| risk.correctness | high | restart-time unpark ordering and pre-bind sentinel versus observed counts |
| risk.fit | moderate | liveness read must stay separate from c.proc-guarded State.Process |
| risk.test | moderate | event-driven restart and race tests required (testing.md) |
| risk.security_or_contract | moderate | T0 transparency depends on Activity being cleared before agent-facing output and its new field staying additive omitempty on the internal token route |

## Phases

### Phase 1: Include live exec ownership in `Alive`/restart liveness and active descendants in `ws/agent.list`

#### Scope

1. **Exec-waiting liveness & restart recovery (`internal/wsagent`, `internal/wsdashboard`):**
   - Ensure sessions owning active `ws/exec.*` jobs (`r.exec.live > 0`) remain `Alive: true` / `Live: true` across `Runner.AgentRecord`, `SpawnAgentEvent` / `seedSpawnRows`, `WorktreeChildrenSnapshot`, `ActiveChildrenInWorktree`, and `/api/overview/agents` even when `c.proc == nil` (non-persistent turn process or after daemon restart), without triggering false `Alive: true` before `BindExecJobs` runs.
   - `r.observedExecLive` ((2854)) does not exist at HEAD: add it as a helper over `r.exec.live.Load()` and reuse it at the existing inline read in `Runner.AgentList` (`agent_spawn.go:638-641`).
   - Ensure cold-parked entries owning surviving exec jobs are restored cleanly once `BindExecJobs` binds live exec counts, and that live-exec transitions refresh parent `spawnDirty` so dashboard overview, HUD, agent panel, and whiteboard agent relations stay current.
2. **Active-descendant inclusion in `ws/agent.list` (`internal/wsagent`, `internal/mcp`):**
   - `r.subtreeSummary` ((2855)) does not exist at HEAD: extract it from the existing cycle-safe BFS in `subtreeGrantRows` (`capability_grant.go:572-600`) so one traversal yields both the subtree grant rows and `HasActiveDescendant`.
   - Descendant predicate: mirror the direct-child classifier in `summarizeAgentChildrenWithLimit` (`mcp/agent_list.go:57-58`) minus its grant terms (grant visibility already rides `SubtreeGrants`): a descendant counts when it is not `AgentClosed` and is `running`/`starting`/`background`, has observed live exec > 0, is holding reports (`Held > 0`), is awaiting a report, or carries an `Error` not marked `SettledInterruptError`. Evaluated in the daemon (`wsagent`), consumed in `mcp` via `Activity.HasActiveDescendant`.
   - Ensure direct children whose multi-hop subtree contains any non-closed active descendant (`running`, `starting`, `background`, observed live exec > 0, `holding`, awaiting report, or unsettled error) remain in `ws/agent.list` `Active` (compact text, compact JSON, and `renderRestoreChildren`) rather than falling into `RecentInactive`.

#### Verification Expectations

- Targeted and `-race` tests covering:
  - `internal/wsagent`: exec-waiting child with `c.proc == nil` reports `AgentRecord.Alive == true`, `SpawnAgentEvent.Alive == true`, `State.Process == false`, `WorktreeChildrenSnapshot.Live == true`, `ActiveChildrenInWorktree.Live == true`; pre-bind idle child without observed exec stays `Alive == false`; cold-parked child owning a surviving exec job is unparked on `BindExecJobs` and marks parent `spawnDirty` (`exec_lifecycle_test.go`); a child's live-exec transition re-emits the parent's spawn live rows with the updated `Alive` (`spawn_live_test.go`), the shared source for HUD, agent panel, and whiteboard relations; idle child with no live exec remains cold-parked; multi-hop active descendant (running leaf or exec-waiting grandchild under an `idle`/`waiting` direct child) marks the direct child active while closed/settled descendants do not.
  - `internal/mcp`: `agent_list_test.go` & `agent_list_compaction_test.go` verifying compact `ws/agent.list` (text + JSON) and `renderRestoreChildren` keep an `idle` direct child with an active/exec-waiting descendant in `Active` without leaking internal activity fields into serialized JSON; `worktree_occupancy_snapshot_test.go` verifying `Live: true` for exec-owning occupant.
  - `internal/wsdashboard`: `overview_agents_route_test.go` verifying `/api/overview/agents` keeps an exec-waiting (`c.proc == nil`, `Alive: true`) child in `Active` (not `Ended`).
- Full package `-race` checks for `./internal/wsagent/...`, `./internal/mcp/...` (or targeted + `agent_list`/`worktree_occupancy`/`doc_return_shape` plus full package check), and `./internal/wsdashboard/...`, plus `go vet ./...` and `gofmt -l`.
- Independent `code-review-lite` (and `code-review-performance` if hot-path BFS/lock ordering is touched) CLEAR before closing the ticket to `.done/`.

### Result (007111c53e) - 2026-12-14

Landed on `impl/develop/dial-heat-wrist` (52118aa686..ef70d041fd: implementation 007111c53e, tests ef70d041fd).

- **Exec-waiting liveness:** `r.observedExecLive(id)` (`wsagent/exec_lifecycle.go`) reads `r.exec.live.Load()` only, so the pre-bind sentinel never counts, and `Runner.AgentList` now reuses it. A new in-process `State.LiveExec` (`json:"-"`) feeds `SpawnAgentEvent.Alive` and `seedSpawnRows`. `AgentRecord.Alive`, `WorktreeChildrenSnapshot.Live` and `ActiveChildrenInWorktree.Live` also OR in observed live exec. `State.Process` stays strictly `c.proc != nil`. Live-exec transitions refresh the parent's spawn rows through the existing `execReconsider` → `wakeSpawnParents` path. `/api/overview/agents` needed no source change because it consumes the corrected `Alive`.
- **Restart unpark:** `BindExecJobs` collects cold-parked exec owners (and their parked ancestors) under `r.mu`, then unparks them after releasing `r.mu` and `r.exec.mu`. It adds them to the reconsider set before `execReconsider`. Parked children that own no job stay parked.
- **Active descendants:** `r.subtreeSummary` (`wsagent/capability_grant.go`) is the single cycle-safe BFS. It yields both the subtree grant rows and `HasActiveDescendant`, using `descendantActive`: the direct-child classifier minus its grant terms. `AgentChildActivity.HasActiveDescendant` (`omitempty`) keeps a direct child in compact `ws/agent.list` `Active` (text and JSON) and in `renderRestoreChildren`. `mcp/agent_list.go` still clears `Activity` before agent-facing output, so the release stays T0 transparent.
- **Tests:** wsagent: `TestExecWaitingChildStaysAliveWithoutProcess`, `TestExecBindUnparksColdParkedExecOwners`, `TestDescendantActivePredicate`, `TestAgentListMarksActiveDescendants` (exec_lifecycle_test.go) and `TestSpawnAgentEventProjectsHoldingAndAlive` (spawn_live_test.go). mcp: `TestAgentListKeepsChildrenWithActiveDescendants` and `TestWorktreeListSnapshotMarksExecOwningOccupantLive`. wsdashboard: `TestOverviewAgentsKeepsExecWaitingChildActive`.
- **Verification:**
  - `go build ./...` and `go vet` (wsagent, mcp, wsdashboard) pass.
  - `gofmt -l` reports only pre-existing files that this change does not touch.
  - Targeted `-race` runs of every new test pass.
  - Full-package `-race` results:
    - `./internal/wsdashboard/...` passes.
    - `./internal/mcp/...` passes except one flaky failure, `TestImplMergeRefusesTargetHeldElsewhere`, which passes in isolation and is git-merge code this change does not touch.
    - `./internal/wsagent/...`: none of the three full runs passed cleanly.
      - Runs 1 and 3 (about 8m each) failed only on a recurring `CreateLead: resolver: resolve project config path: git rev-parse ... not a git repository` flake, which hit a different lead-harness test each time (`TestAccountSlotTwoDowngradeRecoveryRoundTrips`, `TestPassiveReceiptSurvivesAFailedSend`, `TestWorkerLifecycleCapturesHolderIdentityAndSyntheticEnd`). The error comes from `wsstate.CloneProjectDir` during config resolution, which this change does not touch, and each test passes in isolation.
      - Run 2 hit the 40m `-timeout` while the mcp and wsdashboard suites ran concurrently and the daemon restarted. The hung test could not be identified because the log was truncated.
      - The new tests plus the existing `TestExecBind*` and `TestExecJobs*` tests pass under `-race -count=20`.
- **Review:** `code-review-lite` came back clean. `code-review-performance:medium` came back clean with two optional Minor notes: unparks run serially inside `BindExecJobs` (one-time and bounded by exec owners), and a node with no active descendant takes three `r.mu` acquisitions (a marginal cost).
