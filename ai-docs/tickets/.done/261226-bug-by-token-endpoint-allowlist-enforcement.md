---
title: 워커 능력 HTTP 경로(/agents/by-token) 도구 allowlist 강제 누락 수정
related:
  261226-bug-ws-mcp-pi-token-hardening-and-allowlist: sibling; covers how the capability token is exposed, while this ticket covers what a held token may call
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 981c46f5e39b9c65
sage-review-completeness-reviewed: 981c46f5e39b9c65
promoted: 2026-12-26
completed: 2026-12-26
---

# Enforce the Worker Tool Allowlist on /agents/by-token

## Background

Severity: Medium (delegation-policy bypass, no privilege escalation). Code paths below are under `agents-plugin-tool/`, read at `5cd583c3bf`.

A spawned worker that may use an `agent.*`, `pi.list` or `pi.transcript` tool gets a capability token (`mayHoldToken`, `internal/wsagent/children.go`). The runner stores the worker's launch allowlist beside the token (`workerToken.allowedTools`), and `tokenHolder` returns it to `serveToken`. No route handler checks it:

- `serveToken` (`internal/wsagent/children.go:281`) only passes `allowedTools` on to `serveAgentToken`.
- `serveAgentToken` (`internal/wsagent/agent_delivery.go:1050`) copies it into `AgentCaller.AllowedTools` for `agent.spawn_batch` and `agent.spawn_playbook`, where it only shapes prompt rendering (`renderWorkerPlaybook`, `cmd/ws-mcp/agent_mcp.go:173`).

The allowlist is therefore enforced only inside the worker's own ws-mcp (`WS_MCP_ALLOWED_TOOLS`). A direct loopback POST with the token skips it.

Concrete bypass: a `delegates: false` playbook strips `agent.spawn`, `agent.spawn_batch` and (unless scoped) `agent.spawn_playbook` (`playbookProfile`, `internal/wsagent/agent_playbook.go`). It keeps `agent.list`, `agent.interrupt` and others, so the worker still holds a token. That token can POST `agent.spawn` and start a child.

What already holds and is not at issue: a child's authority and tier stay capped by the holder's own, spawn depth and width caps apply, and `explore` holders are refused separately by `checkExploreDelegation`.

## Op Inventory

Every op the token route serves at HEAD. "Accepted tools" means the call passes when the allowlist names any one of them.

| op | handler | accepted tools |
|---|---|---|
| `agent.spawn` | `serveAgentToken` | `agent.spawn` |
| `agent.spawn_batch` | `serveAgentToken` | `agent.spawn_batch` |
| `agent.spawn_playbook` | `serveAgentToken` | `agent.spawn_playbook` |
| `agent.collection_release` | `serveAgentToken` | `agent.collection_release` |
| `agent.interrupt` | `serveAgentToken` | `agent.interrupt` |
| `agent.list` | `serveAgentToken` | `agent.list` |
| `agent.grant` | `serveAgentToken` | `agent.grant` |
| `agent.revoke` | `serveAgentToken` | `agent.revoke` |
| `agent.tiers` | `serveAgentToken` | `agent.tiers`, `agent.spawn`, `agent.spawn_batch` (see (9327)) |
| `compact` | `serveToken` | `compact` |
| `worktree.children` | `serveToken` | `worktree.release`, `worktree.acquire`, `worktree.remove` (see (9324)) |
| `worktree.released` | `serveToken` | `worktree.release` |
| `list` | `serveToken` | `pi.list` |
| `transcript` | `serveToken` | `pi.transcript` |

Ops whose caller tool has a different name:

- `agent.tiers`: the forwarder calls it for dynamic tier routing inside `agent.spawn_batch` (`internal/mcp/agent_batch.go:115`) and `agent.spawn` (`internal/mcp/agent_tools.go:234`). `agent.spawn_playbook` does not call it (`forwardAgentPlaybook`, `internal/mcp/agent_playbook.go:66`).
- `worktree.children`: `worktreeOccupancy` (`internal/mcp/worktree_release.go:290`) serves `worktree.release`, the `worktree.acquire` reuse check (`inspectWorktreeAcquireOccupancy`) and `worktree.remove`, which passes it as a function value (`internal/mcp/server_dispatch_git_worktree.go:519`). `worktree.list` never forwards it (`internal/mcp/worktree_occupancy_snapshot.go:24`). Neither `worktree.children` nor `worktree.released` is itself a tool name.
- `list` and `transcript`: `forwardPiHistory` (`internal/mcp/pi_tools.go`) strips the `pi.` prefix.

`v0.56.2` has the same `workerCall` op set, so this table also covers a `v0.56.2` worker calling a newer daemon.

## Decisions

- **(9320) [technical, auto-confirmed]** One central check in `serveToken`, immediately after `tokenHolder` succeeds and before any body decode or handler. A single op-to-tools table in `wsagent` drives it.
  - Rejected: a check in each handler, because a new op could omit it silently.
  - Rejected: relying on ws-mcp's own filter, which the direct POST bypasses.
- **(9321) [technical, auto-confirmed]** An empty `allowedTools` is treated as unrestricted, as today. A holder restored from an old record without `MCPEnv` has no recorded allowlist (`restoreToken`), and existing tests bind tokens with `""`. New launches do not reach this case: `mayHoldToken` requires a named tool, so the issued allowlist is non-empty. Name the old-record case in a short code comment.
- **(9322) [technical, auto-confirmed]** The table is authoritative: the central check itself answers an op missing from it with today's 404 `unknown agent route`, whatever the allowlist, and never falls through to the handlers. An op added later without a row therefore fails closed. A denied known op must not return 404 or contain that phrase: `agentRouteCapability` and `unknownAgentRoute` in `internal/mcp` read it as "older daemon" and switch to fallback behavior.
- **(9323) [announced]** Compatibility tier **T0** against `v0.56.2`. The refusal is a permission policy raised before any write, with ops, request bodies, response shapes and stored data unchanged (`ai-docs/manuals/release-compatibility.md`, "Tools and Protocol Mapping"). Calls made through ws-mcp keep working because its own filter already requires the same tools. If a Scenario Sheet row is needed, allocate its number (110 or later) at integration, not here.
- **(9324) [technical, auto-confirmed]** `worktree.children` accepts any of its three caller tools for the plain read. Once the decoded body sets `close_owned_idle`, it additionally requires `worktree.release`, checked before `CloseIdleWorktreeChildren` runs. This is the one check that needs the body, so it sits beside that branch, after the central check. Only `worktree.release` sends that form (`closeOwnedIdleWorktreeChildren`, `internal/mcp/worktree_release_notice.go:352`).
  - Rejected: accepting every caller tool for both forms, because an acquire-only or remove-only worker could close idle children.
  - Rejected: requiring `worktree.release` for the whole op, because a refused read skips the candidate with `occupancy_error` (`internal/mcp/worktree_provisioning.go:325`), so an acquire-only worker would reuse no pooled checkout. `worktree.remove` would likewise fail on every call (`removeOccupancyCheck`, `internal/mcp/worktree_remove.go:262`).
- **(9325) [technical, auto-confirmed]** A refusal is HTTP 403 through `writeAnswer` with a `requestError`, as the existing admission refusals are. The text names the op and the accepted tools, e.g. `agent.spawn: not in this worker's tool allowlist (requires agent.spawn)`.
  - Rejected: 404, per (9322).
- **(9326) [technical, auto-confirmed]** Parse the allowlist by splitting on commas, trimming each name and matching exactly. A value with no names (such as `","`) counts as empty. This mirrors `parseAllowedTools` (`internal/mcp/server_inventory.go:874`) and the `len(allowed) > 0` test in `toolAllowed`.
  - Rejected: reusing `parseAllowedTools`, because `internal/mcp` imports `wsagent`, not the reverse.
- **(9327) [technical, auto-confirmed]** `agent.tiers` does not accept `agent.spawn_playbook`, over listing every spawn tool, because no forwarder calls `agent.tiers` on behalf of `agent.spawn_playbook`.
  - Rejected: accepting it for symmetry, which grants an op no real caller needs.

## Constraints

- **No file overlap with `261226-bug-superseded-core-recycle-holder-scope-and-max-age`** (checked against its `ready/` body). That ticket edits `wsagent/superseded_core.go`, `spawn.go`, `exec_lifecycle.go`, `runner_events_turn.go`, the post-compaction `armIdle` sites (`compaction_idle.go`, `pooled_compaction.go`, `compaction_cap_fence.go`, `runner_events.go`), `holderhub/*`, and their tests. This ticket edits `wsagent/children.go` and its tests, plus one live-test probe in `cmd/ws-mcp`. Keep out of the files listed for the other ticket.
- Token issue, rotation, storage and exposure are out of scope; they belong to `261226-bug-ws-mcp-pi-token-hardening-and-allowlist`. That ticket is drafted on an unmerged branch (`538ca636fa`) and lands after this one. Its Phase 2 edits `restoreToken` in the same file, not `serveToken`; a token it mints on rejoin must keep the recorded allowlist.
- The check reads only the in-memory allowlist: no file I/O, store access or process spawn per call.
- Authority, tier, depth, width and `explore` admission checks stay as they are.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261130-feat-ws-agent-spawn-inline-playbook / 677c3d6b2c (2026-12-01, commit): "Carry the allowlist in the existing in-memory token binding and recover it from the holder’s recorded MCP environment." — bearing: supports
- 00601d3292 (2026-12-13, commit): "Non-forced release validates the holder and exec admission before any child mutation; force remains root-only." — bearing: constrains
- 92601e68e3 (2026-11-13, commit): "the token route's own messages are read raw by other callers too." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent/children.go, internal/wsagent/children_test.go, cmd/ws-mcp/agy_worker_recycle_live_test.go |
| scope.surface | cross-module | loopback token route in wsagent serveToken, consumed by internal/mcp workerCall |
| scope.new_public_symbol | no | the table and check are unexported in wsagent |
| scope.new_type_contract | no | ops, request bodies and response shapes unchanged, per (9323) |
| scope.test_surface | existing | internal/wsagent/children_test.go childHarness and tokenCall |
| complexity.reuse_points | confirmed | tokenHolder returns the allowlist; requestError and writeAnswer (internal/wsagent/http.go:1001) carry 403 |
| complexity.side_effect_risk | moderate | a missing accepted tool would refuse a legitimate forwarded call |
| risk.correctness | moderate | op-to-tool mapping must match every tool that reaches a workerCall site, including worktreeOccupancy passed as a function value |
| risk.fit | low | follows the existing 403 admission refusals in wsagent |
| risk.test | moderate | two existing tests and one timing-tagged live probe rely on the missing check |
| risk.security_or_contract | moderate | tightens a delegation-policy boundary; denial must stay distinct from 404 unknown agent route |

## Phases

### Phase 1: Central allowlist check and handler tests

Add the table and check per (9320)-(9322), and apply (9324)-(9327).

Tests go through the HTTP handler using the existing `childHarness` and `tokenCall` helpers (`internal/wsagent/children_test.go`):

1. A no-delegate worker (allowlist without the spawn tools) is refused raw `agent.spawn`, `agent.spawn_batch` and `agent.spawn_playbook`; no child is created. Its `agent.list` and `agent.interrupt` still reach their handlers.
2. `agent.tiers` passes for a worker holding only `agent.spawn` or only `agent.spawn_batch`, and is refused for one holding none of its accepted tools.
3. Table-driven allowed and denied cases for every op in the inventory, including `worktree.children` from an acquire-only and a remove-only worker (the read passes; `close_owned_idle: true` is refused and closes no child), `worktree.released`, `list` and `transcript`.
4. An empty allowlist passes every table op's check.
5. An unknown op still returns 404 `unknown agent route`, under both an empty and a non-empty allowlist; a denied known op returns neither that status nor that phrase.

Existing tests that rely on the missing check must change. Their holders' allowlists name neither `pi.list` nor `pi.transcript`: `AgentWSTools` lacks both, and the `custom-worker` test profile allows only `agent.spawn`.

- `TestCapabilityTokenGoesToSpawnedWorkersOnly` and `TestRemovedLegacyTokenOpsReturnNotFound` (`internal/wsagent/children_test.go`) call `list` or `transcript` with such a holder and expect them to reach the handler. Use an allowed op such as `agent.list` for token liveness, and a holder whose allowlist also names the `pi.*` tools for the history handlers. The first test's allowlist already names `agent.list`.
- `recycleCapProbe` (`cmd/ws-mcp/agy_worker_recycle_live_test.go`) expects 200 from `list` for a live worker. Point it at `agent.list`.

Verification: targeted `go test -run '^(<touched tests>)'` in `internal/wsagent`, adding the untouched tests that also pass through the check: `TestWorktreeReleaseServeTokenIdleClose`, `TestCheckoutReleaseTokenRouteCancelsOnlyForRootLead`, `TestCheckoutReleaseTokenRouteRefusesForgedNotice`, `TestWorktreeActiveChildrenAndSpawnReleaseReservation`, `TestCapabilityGrantTokenRoutesRefuseReadOnlyCaller`, `TestCollectionConversationReportsDeliveredTogether`, `TestAgentSpawnDepthCapThroughTheTokenRoute`, `TestCompactTokenRouteCarriesHint` and `TestCompactTokenRouteOversizeBodyRefusedWhole`; the existing forwarder tests in `internal/mcp` (`agent_tools_test.go`, `agent_playbook_test.go`, `agent_grant_test.go`, `worktree_release_guard_test.go`, `worktree_reuse_guard_test.go`, `compaction_test.go`) stay green; the tests that drive a real runner's token route from `cmd/ws-mcp` and `internal/mcp` stay green (`TestHostedCLIWorkerTokenRouting`, and those in `agent_batch_test.go`, `agent_cwd_test.go`, `strict_spawn_tier_test.go`); `go vet -tags timing ./cmd/ws-mcp` covers the edited live test, which carries the `timing` build tag. The check adds no shared mutable state, so `-race` is not required.

### Result (071ac0764c) - 2026-12-26

`serveToken` checks the holder's launch allowlist once, right after `tokenHolder` and before any body decode or handler (`7a29d21745`). `tokenOpTools` maps all 14 ops to the tools that send them, and `checkTokenTools` refuses with a 403. An op without a row gets the existing 404. `worktree.children` with `close_owned_idle` also requires `worktree.release`.

- **Tests** (`6faf768a3f`, `8098ed3065`): every op has allowed and refused cases through the HTTP handler. Refusals of ops that change state are checked against that state. `TestTokenAllowlistSurvivesDaemonRestart` restarts the runner, rejoins held Claude, Codex and Agy workers, and gets the same answer for every op as before.
- **Upgrade from `v0.56.2`:** its launch path saves the allowlist in `mcp_env` with the holder, so its restored workers keep the list their own ws-mcp filters by. This was checked by reading that tag, not by running a `v0.56.2` worker.
- **Compatibility:** row 110 in `ai-docs/manuals/release-compatibility.md`, T0 (`2dcb621aad`).
- **Extra file:** `internal/wsagent/harness_name_scan_test.go` pins literal counts per file, so the new table raised two of them (`071ac0764c`). The lead approved the edit.

Verification:

- `internal/wsagent`, whole package without `-race`, at `071ac0764c`: 4025 passed, 0 failed, 6 skipped (live probes and helper processes).
- Forwarder and token-route test files, at `8098ed3065`: `internal/mcp` 97 passed, `cmd/ws-mcp` 15 passed, 0 failed, 0 skipped.
- `go vet` on `internal/wsagent` and `internal/mcp`, and `go vet -tags timing ./cmd/ws-mcp`: clean.
- With `checkTokenTools` disabled, every refusal test failed (run before the restart test was added).
- Not run: `-race` (no concurrency change) and the timing-tagged live Agy probe (vet only).

Review: full, four lenses at large over `a8b3d7ec9a..8098ed3065`. Correctness, test and performance were clean; fit had one Important finding, the pinned counts. Round 2 fit over `8098ed3065..071ac0764c` was clean.

Known limits:

- A holder whose record saved no allowlist stays unrestricted after a restore, per (9321), and nothing is logged. `v0.50.0` saved the token without an allowlist; `v0.51.0` and later tags checked save both.
- Pi's restore path was checked by reading, not by a test.
- No test links the `internal/mcp` forwarders to `tokenOpTools`. A new tool that forwards through an existing op needs its name added to that op's row, or its workers get a 403.
