---
title: "서브에이전트의 풀 worktree 리스 획득·반납 허용"
related:
  261116-feat-ws-worktree-release-guard: existing lease-holder and dirty-unleased release guard
  260915-bug-ticket-worker-serial-route-acquires-extra-worktree: preserve the user-approved serial versus parallel worktree contract
  261123-chore-ws-retire-pi-harness: retired Pi harness profiles removed from Phase 1 scope
sage-review-design-reviewed: 2868ef47b07e9be7
sage-review-completeness-reviewed: 2868ef47b07e9be7
sage-review-design: completed
sage-review-completeness: completed
completed: 2026-11-30
---

# Allow subagents to acquire and release pooled worktree leases

## Background

In the triggering incident, subagents could not acquire worktrees from the
managed pool, so callers fell back to raw `git worktree add` under `D:/Temp` or
Claude Code's native `EnterWorktree`, creating unpooled checkouts outside
pool tracking (`agents-plugin-tool/internal/wsdashboard/rail_worktree_admission.go`,
`agents-plugin-tool/internal/mcp/dashboard_worktrees.go`). A second dogfood
incident (`2026-11-30`) confirmed that letting subagents acquire pooled
worktrees must be paired with turn-done visibility for the parent lead,
ancestor-lead release convenience, and blocking Claude hosted leads' native
`EnterWorktree`/`ExitWorktree` bypass.

Current state on `develop` (`d3063c7a`):

- **Role gates & tool inventory (still lead-only):** `worktree.acquire` and
  `worktree.release` are listed in `isLeadOnlyTool`
  (`agents-plugin-tool/internal/mcp/server_inventory.go#L33-L35`) and checked
  by `sessionToolAccess` (`server_inventory.go#L424-L439`) and
  `requireLeadSessionKey` (`server_sessions.go#L349-L363`, called from
  `handleWorktreeAcquire` and `handleWorktreeRelease` in
  `server_dispatch_git_worktree.go#L174-L179,L226-L230`). Tool descriptions in
  `server_schemas_workspace.go#L309-L334` still start with `Lead-only.`.
- **Spawned child allowlists (Pi retired in `29fa10e60`):** `PiWorkerWSTools`
  and `PiMiniLeadWSTools` are gone. Spawned `agent.spawn` children receive
  `AgentWSTools` (`agents-plugin-tool/internal/wsagent/builtin.go#L136-L155`,
  derived from `workerWorkflowTools` `#L68-L75`), which currently omits
  `worktree.acquire` and `worktree.release`. `ChildSafeWSTools`
  (`builtin.go#L77-L118`) intentionally excludes worktree tools so
  `PermissionReadOnly` Claude `--allowedTools` (`wsagent/claude.go#L373-L387`)
  stays read-only. `readOnlyRefusedTool`
  (`agents-plugin-tool/internal/mcp/permission_gate.go#L22-L30`) does not yet
  list `worktree.acquire` or `worktree.release`, and `roleAllowsTool`
  (`server_inventory.go#L525-L545`) does not yet block `roleLeaf` from them
  once removed from `isLeadOnlyTool` (including unkeyed `call` discovery in
  `callDiscoveryTools`, `server_inventory.go#L396-L419`).
- **Minted key scope & release guard:** `handleWorktreeAcquire` mints a
  `roleLead` key unconditionally regardless of caller scope
  (`server_dispatch_git_worktree.go#L207-L210`, `worktree_tools.go#L428-L447`).
  Decision `(1188)=b` (`force: true` restricted to root leads via
  `lead.isTopLevelLead()`) already landed in `caeba62f1`/`a5cb27805`
  (`server_dispatch_git_worktree.go#L255-L261`, `session_auth.go#L34-L36`).
  `releaseHolderCheck` (`worktree_tools.go#L956-L978`) still accepts a supplied
  `caller.WorkerKey` matching `lease.WorkerKey` for any caller regardless of
  identity (`worktree_tools.go#L962`), and does not yet recognize an ancestor
  lead of `lease.ParentKey`. Existing tests cover supplied-worker-key release
  (`worktree_release_guard_test.go#L168-L179`) and holder's-own-key release
  (`worktree_release_guard_test.go#L227-L239`).
- **Merge-time checked-out source advisory (partially landed in `b62a5fec4`):**
  `mergeImplBranch` (`agents-plugin-tool/internal/mcp/git_merge.go#L240-L254,L401-L410`)
  already detects a leased pooled source worktree and appends a
  `Diagnostics` entry (`Code: "worktree_release"`, `Classification: "advisory"`;
  tested in `git_merge_test.go#L407-L450`), but leaves `implMergeResult.Advisory`
  (`git_merge.go#L46,L54`) empty and ignores unleased pooled, prunable, and
  out-of-pool source checkouts.
- **Turn-done reporting & Claude native worktree bypass:** Child turn reports
  flow through `Runner.deliver` + `ReportText`
  (`agents-plugin-tool/internal/wsagent/children.go#L458-L499,L1093-L1113`) for
  conversation parents and `conv.reportLast` -> `Options.Report` ->
  `mcp.AgentTurnReporter` (`wsagent/spawn.go#L391-L418`,
  `mcp/agent_report.go#L18-L36`, wired at `cmd/ws-mcp/dashboard.go#L753`) for
  lead parents; neither currently checks for unreleased worktrees acquired by
  the child. `claudeRemovedTools` (`wsagent/claude.go#L227-L241`) removes
  `Agent`/`Task`, exec-cutover tools, and worker `Skill`, but does not disallow
  Claude's native `EnterWorktree`/`ExitWorktree`.

## Decisions

- **P1:** Subagents (`agent.spawn` children via `AgentWSTools` and delegate-scoped
  callers) may call `worktree.acquire` and `worktree.release`. *(Historical note:
  `(1189)=a` originally included Pi worker profiles `pi-worker`/`pi-mini-lead`;
  Pi was retired in `29fa10e60` per `261123-chore-ws-retire-pi-harness`, so
  `AgentWSTools` is the sole spawned-worker allowlist.)*
- **(1188)=b:** `force: true` on `worktree.release` is allowed ONLY for the
  root lead (`entry.isTopLevelLead()`, `session_auth.go#L34-L36`), not the whole
  `roleLead` scope (parented `roleLead` workers excluded). Already landed in
  `caeba62f1`/`a5cb27805` (`server_dispatch_git_worktree.go#L255-L261`); retain
  and keep regression coverage. Rationale: `force` deletes uncommitted work.
- **(1190) ok:** The worktree key `worktree.acquire` mints never exceeds the
  caller's scope (a `roleDelegate` caller's acquire yields a `roleDelegate` key,
  never `roleLead`) — blocks privilege escalation.
- **(1191) ok:** A non-root caller may release only by identity (the holder
  itself, its lease parent, or — per Phase 3 below — an ancestor session of
  `lease.ParentKey`); knowing the `key` argument alone is not enough — blocks
  sibling release. Root lead behavior and existing tests
  (`TestWorktreeReleaseByTheLeasesWorkerKey`,
  `TestWorktreeReleaseByTheHoldersOwnSessionKey`) remain unchanged.
- **(1192) ok:** `worktree.remove` and `worktree.list` stay lead-only.
- **(1193) ok (P2):** After a successful `git.merge`, surface a non-blocking
  advisory in the existing `advisory` field (`implMergeResult.Advisory`) naming
  any checked-out source worktree: for a pooled worktree, its path and holder
  (when leased) with conditional release guidance; for an unleased pooled or
  prunable worktree, its path and state cleanly; for an out-of-pool worktree,
  the checkout path as fact without suggesting pool release. No auto-release.
  Reconcile cleanly with the partial `b62a5fec4` `worktree_release` diagnostic.
- **Lead-settled (read-only & `roleLeaf` refusal):** Add `worktree.acquire` and
  `worktree.release` to `AgentWSTools` (`wsagent/builtin.go#L146-L155`) while
  keeping them OUT of `ChildSafeWSTools` (`builtin.go#L83-L118`, so
  `PermissionReadOnly` Claude `--allowedTools` omits them), AND explicitly
  refuse both tools in `readOnlyRefusedTool` (`permission_gate.go#L22-L30`) and
  for `roleLeaf` in `roleAllowsTool` (`server_inventory.go#L537-L541`, which
  also hides them from unkeyed `call` discovery in `callDiscoveryTools` at
  `server_inventory.go#L396-L419`). Rationale: explicit server-side refusals
  close read-only fail-open across all harnesses (`261115-feat-ws-permission-profile`
  Decision 1). Rejected: excluding worktree tools from `AgentWSTools`.
- **Lead-settled (root-lead gate for `(1191)`):** Gate Decision `(1191)`'s
  `key`-argument release bypass on `entry.isTopLevelLead()`
  (`session_auth.go#L34-L36`), so non-root callers — including parented
  `roleLead` workers (native lead-run workers, sub-leads, and workers holding a
  lead-minted worktree key) as well as `roleDelegate` callers — cannot release
  a sibling's worktree merely by supplying its `worker_key`. Rejected: gating on
  `entry.scope == roleLead`.
- **(14)=b (Owner 2026-11-30):** Subagents may acquire and release pooled
  worktrees (P1), while worktree cleanup remains a lead responsibility; when a
  subagent finishes a turn with unreleased pooled worktrees it acquired, surface
  a concise structured nudge in the turn-done report to the parent lead so the
  lead can decide whether to reuse the subagent or release the worktree. No
  auto-release on turn end.
- **(15)=a (Owner 2026-11-30):** Refresh `261116` against current `develop`
  drift, add Phase 3 (turn-done unreleased worktree nudge, ancestor-lead release
  convenience, Claude hosted lead `EnterWorktree`/`ExitWorktree` block, and
  mirrored worker/lead playbook guidance against raw `git worktree add`), and
  implement immediately.
- **Compatibility Tier Verdict: `T0 transparent`** (patch-release eligible across
  all 3 phases):
  - *Phase 1 (permission & scope widening):* Changes in-process dispatch/role
    gates (`server_inventory.go:33-35,424-439,525-545`,
    `permission_gate.go:22-30`, `server_dispatch_git_worktree.go:174-274`,
    `wsagent/builtin.go:136-155`) and tool descriptions
    (`server_schemas_workspace.go:309-334`). Zero changes to
    `worktreeLease` (`worktree_lease.go:30-35`, `ws-worktree-lease.json`
    `schema_version: 1`) or `sessionKeyRecord` (`session_auth.go:57-104`,
    `schema_version: 2`) on-disk shapes. Older binaries continue reading/writing
    the exact same lease and session records and simply refuse non-lead calls.
  - *Phase 2 (merge advisory):* Uses existing `implMergeResult.Advisory`
    (`git_merge.go:46,54`, `json:"advisory,omitempty"`) and existing
    `implMergeDiagnostic` (`git_merge.go:23-30,401-410`). Zero new wire fields
    or store changes; old and new callers already read both fields.
  - *Phase 3 (turn-done nudge, ancestor release, `EnterWorktree` block, prompt
    guidance):* Appends plain-text lines to existing turn-done report strings
    (`wsagent/children.go:489-496,1093-1113`, `mcp/agent_report.go:18-36`),
    checks existing `sessionKeyRecord.Parent` lineage via `walkLineage`
    (`session_auth.go:651-674`), adds built-in tool names to Claude CLI
    `--disallowedTools` (`wsagent/claude.go:227-241`), and updates mirrored
    rsrc markdown. Zero on-disk schema, MCP wire argument, or config manifest
    changes. Verified against `ai-docs/manuals/release-compatibility.md`.

## Constraints

- Go tests run on remote `w5090` only (`D:/sys_lock.sh remote w5090 run ...`);
  never run local `go test` or ws test executables on the office Windows PC.
- Write temporary files under `D:/Temp/<purpose>/` only.
- File-touch discipline (`performance.md`): turn-done unreleased-worktree
  detection MUST NOT scan disk or spawn `git worktree list` on ordinary
  subagent turns where the child holds no acquired worktree leases (keep active
  child-acquired lease tracking in memory and short-circuit with zero file I/O
  when empty; confirm on disk only for active tracked entries so externally
  released worktrees never emit stale nudges).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261116-feat-ws-worktree-release-guard (2026-11-16, Decisions): "write ws-worktree-lease.json under .git/worktrees/<id>/ and refuse releasing another holder's lease or a dirty unleased tree without force" — bearing: supports
- 260915-bug-ticket-worker-serial-route-acquires-extra-worktree (2026-09-15, Decisions): "serial ticket workers do not acquire an extra pooled worktree unless parallel/worktree mode is requested" — bearing: constrains
- 261123-chore-ws-retire-pi-harness (commit 29fa10e60): "retired Pi harness and removed PiWorkerWSTools/PiMiniLeadWSTools; spawned workers share AgentWSTools" — bearing: constrains
- caeba62f1 / a5cb27805 (commit): "gated worktree.release force: true on lead.isTopLevelLead() in server_dispatch_git_worktree.go" — bearing: supports
- b62a5fec4 (commit): "added worktree_release advisory diagnostic in git_merge.go for leased pooled source worktrees" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/server_inventory.go, server_dispatch_git_worktree.go, server_schemas_workspace.go, permission_gate.go, session_auth.go, worktree_tools.go, worktree_lease.go, git_merge.go, agent_report.go; agents-plugin-tool/internal/wsagent/builtin.go, children.go, spawn.go, claude.go; agents-plugin-tool/cmd/ws-mcp/dashboard.go; mirrored agents-plugin/rsrc/ and agents-plugin-wsflow/rsrc/ docs |
| scope.surface | public-interface | MCP tools worktree.acquire, worktree.release, and git.merge advisory/diagnostics, AgentWSTools, Claude --disallowedTools, subagent turn-done report text, and shipped workflow guidance |
| scope.new_public_symbol | no | internal callbacks/helpers only (existing exported AgentWSTools, AgentTurnReporter, Options extended without breaking callers) |
| scope.new_type_contract | no | existing worktreeLease, sessionKeyRecord, implMergeResult, and TurnReport shapes preserved (T0) |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/worktree_tools_test.go, worktree_release_guard_test.go, worktree_lease_test.go, git_merge_test.go; agents-plugin-tool/internal/wsagent/builtin_test.go, claude_test.go, agent_hosted_test.go |
| complexity.reuse_points | confirmed | releaseHolderCheck, acquireWorktreeWith, listWorktrees, ownedPoolRoots, readWorktreeLease, writeWorktreeLease, removeWorktreeLease, isLeadOnlyTool, roleAllowsTool, readOnlyRefusedTool, isTopLevelLead, walkLineage, AgentWSTools, ChildSafeWSTools, claudeRemovedTools, Runner.deliver, ReportText, AgentTurnReporter, and implMergeResult.Advisory read at d3063c7a |
| complexity.side_effect_risk | high | widens destructive worktree reset/clean and pooled worktree provisioning to subagents, updates live role/ancestor release gates, hooks turn-done reporting, and modifies Claude launch flags and merge advisories |
| risk.correctness | high | minted key scope ceiling, root-lead-gated key-argument bypass, ancestor-lead lineage check without touching mtimes, zero-I/O fast path on turn-done nudge, and pooled/unleased/prunable/out-of-pool merge source detection |
| risk.fit | high | must reconcile split MCP files (server_dispatch_git_worktree.go, server_schemas_workspace.go), wsagent->mcp package boundary via Options callback, partial b62a5fec4 git_merge diagnostic tests, and ws/wsflow rsrc mirroring |
| risk.test | high | existing tests pin non-lead acquire refusal, cross-lead worker-key release, worktree_release diagnostic, empty Advisory on cleanup_failed, Claude launch flags, and rsrc mirroring parity |
| risk.security_or_contract | high | must prevent privilege escalation to roleLead, read-only/roleLeaf worktree access, sibling key-argument release across non-root callers, non-root force deletion, raw git worktree / EnterWorktree bypasses, and unrequested serial-worker worktrees |

## Phases

### Phase 1: Enable scoped subagent leases

Allow `worktree.acquire` and `worktree.release` for non-read-only subagents
(`roleDelegate` and `AgentWSTools`) across the current split MCP and `wsagent`
surfaces:

- **Role & permission gates:**
  - Remove `"worktree.acquire"` and `"worktree.release"` from `isLeadOnlyTool`
    (`agents-plugin-tool/internal/mcp/server_inventory.go#L33-L35`) while keeping
    `"worktree.remove"` and `"worktree.list"` lead-only (`(1192)`).
  - Update `handleWorktreeAcquire` and `handleWorktreeRelease`
    (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L174-L179,L226-L230`)
    to admit valid `roleLead` and `roleDelegate` session keys (refusing missing,
    unknown, and `roleLeaf` keys) instead of calling `requireLeadSessionKey`.
  - Explicitly refuse `"worktree.acquire"` and `"worktree.release"` in
    `readOnlyRefusedTool` (`agents-plugin-tool/internal/mcp/permission_gate.go#L22-L30`)
    and for `roleLeaf` in `roleAllowsTool`
    (`server_inventory.go#L537-L541`, which also hides both from unkeyed `call`
    discovery via `callDiscoveryTools` at `server_inventory.go#L396-L419`).
  - Add `"worktree.acquire"` and `"worktree.release"` to `AgentWSTools`
    (`agents-plugin-tool/internal/wsagent/builtin.go#L146-L155`) while keeping
    them out of `ChildSafeWSTools` (`builtin.go#L83-L118`) so
    `PermissionReadOnly` Claude `--allowedTools` (`wsagent/claude.go#L373-L387`)
    stays clean.
- **Scope ceiling & release guard:**
  - Cap the worktree key minted by `handleWorktreeAcquire`
    (`server_dispatch_git_worktree.go#L207-L210`) to the caller's scope
    (`entry.scope`: `roleDelegate` caller mints a `roleDelegate` key; `roleLead`
    caller keeps minting `roleLead`) — `(1190)`.
  - Preserve `(1188)=b` (`force: true` restricted to `lead.isTopLevelLead()` in
    `server_dispatch_git_worktree.go#L255-L261`, already landed in
    `caeba62f1`/`a5cb27805`) and keep regression test coverage.
  - Gate `(1191)`'s `key`-argument release bypass in `releaseHolderCheck`
    (`worktree_tools.go#L956-L978`, caller populated at
    `server_dispatch_git_worktree.go#L265`) on `caller.IsTopLevelLead`
    (`entry.isTopLevelLead()`, `session_auth.go#L34-L36`), so non-root callers
    (including parented `roleLead` workers, sub-leads, worktree-key holders,
    and delegates) may release only by identity (`lease.ParentKey == caller.LeadKey`
    or `lease.WorkerKey == caller.LeadKey`, plus ancestor-lead release added in
    Phase 3) and never by supplying a sibling's `key` argument. Preserve
    root-lead behavior and existing tests
    (`TestWorktreeReleaseByTheLeasesWorkerKey` at
    `worktree_release_guard_test.go#L168-L179`,
    `TestWorktreeReleaseByTheHoldersOwnSessionKey` at `#L227-L239`).
- **Tool schemas & lead workflow manual:**
  - Update tool descriptions for `worktree.acquire` and `worktree.release` in
    `agents-plugin-tool/internal/mcp/server_schemas_workspace.go#L309-L334`
    (remove the `Lead-only.` prefix; document caller-scoped minted keys,
    root-lead-only `force`, and identity-only non-root release).
  - Update mirrored workflow guidance in
    `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md` and
    `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`
    (regenerating package assets if required by `wsflow-mirroring.md`).

Acceptance: tests cover `roleDelegate` and `AgentWSTools` (`agent.spawn`)
access; `ChildSafeWSTools` exclusion and `PermissionReadOnly` Claude
`--allowedTools` parity; read-only refusal via `readOnlyRefusedTool`;
`roleLeaf` and unkeyed `call` discovery refusal; caller-scoped minted keys
(`(1190)`); holder and lease-parent self-release; sibling `key`-argument
refusal for both `roleDelegate` and parented `roleLead` workers (`(1191)`);
root-lead `force: true` and non-root `force: true` refusal regression
(`(1188)=b`); unchanged root-lead release behavior; updated
`worktree.acquire`/`worktree.release` descriptions in
`server_schemas_workspace.go`; and `ws`/`wsflow` guidance mirroring checks.
Existing release-guard tests pass; serial workers do not acquire an unrequested
extra tree; `worktree.remove` and `worktree.list` remain lead-only.

### Result (f7c4ab9cd) - 2026-11-30

- `worktree.acquire`/`worktree.release` left `isLeadOnlyTool` and joined
  `AgentWSTools` (not `ChildSafeWSTools`). `roleLeaf` (and so unkeyed `call`
  discovery) and `readOnlyRefusedTool` refuse both; `worktree.remove`/`list`
  stay lead-only.
- Acquire mints the worker key at the caller's own scope with parent = caller
  (`(1190)`), via a new `requireWorktreeLeaseSessionKey` (lead or delegate
  keys only).
- Release authority (`(1191)`, `leaseHeldBy`): the caller key is the lease's
  worker or acquirer, or an ancestor of the acquirer. A `key:` naming the
  worker counts as authority only when `isTopLevelLead()`. `force` stays
  root-lead-only (`(1188)=b`).
- Schema descriptions were updated and trimmed to fit the 1450 B listed-tool
  cap.
- `lead-workflow-manual.md` (ws and wsflow) now says spawned agents
  acquire/release themselves and that nobody uses a raw `git worktree add`.
- Tests:
  - `worktree_subagent_lease_test.go` covers the gates matrix, discovery,
    caller-scoped mints, self- and worker-key release, sibling and parented
    lead-worker refusal by key and by path, non-root force refusal, and
    root-lead force.
  - `worker_worktree_tools_test.go` covers the agent allowlist and the leaf
    refusal.
  - `agent_tools_test.go` covers the read-only refusal.
- Verification: `go vet ./...` and
  `go test -race -count=1 ./internal/mcp ./internal/wsagent ./internal/wspackage ./internal/wsrsrc/... ./cmd/ws-mcp`
  ran on remote w5090.
  - wsagent, wspackage, wsrsrc and cmd/ws-mcp passed.
  - internal/mcp passes except three `-race` reports on `s.intake` at
    `server.go:257` (concurrent `ServeStdio`), which predate this change
    (`5d018785c`).
  - `generate-package-assets.py --check` and the wsflow unittest suite pass.
- Deviation: the acceptance tests live in the new
  `worktree_subagent_lease_test.go` rather than
  `worktree_release_guard_test.go` (cosmetic).

### Phase 2: Complete checked-out merge-source advisories

Complete the `(1193)` / P2 contract on top of the partial `b62a5fec4` landing in
`agents-plugin-tool/internal/mcp/git_merge.go#L240-L254,L401-L410`:

- Inspect all `listWorktrees` entries matching `refs/heads/<branch>` (excluding
  `sessionRoot`) and emit the post-merge advisory **before** the non-`impl/*` /
  non-`goal/*` early return (`git_merge.go#L411`), without auto-releasing any
  worktree or altering merge success / `branch -d` cleanup semantics:
  - **Leased pooled worktree:** populate `result.Advisory` naming the worktree
    path and lease holder (`worker_key` and/or `parent_key`) with conditional
    release guidance ("release it with `worktree.release` if done"), while
    preserving the existing `worktree_release` advisory entry in
    `result.Diagnostics` (`git_merge.go#L403-L408`) so existing diagnostic
    callers and `TestImplMergeWorktreeReleaseAdvisory`
    (`git_merge_test.go#L407-L450`) remain reconciled cleanly.
  - **Unleased pooled worktree:** populate `result.Advisory` naming the pooled
    worktree path (noting no lease is recorded) with conditional release
    guidance.
  - **Prunable worktree (`e.Prunable`):** populate `result.Advisory` noting the
    stale prunable worktree record at `<path>` (`git worktree prune`) rather
    than suggesting `worktree.release`.
  - **Out-of-pool worktree:** populate `result.Advisory` stating as fact that
    the merged branch is checked out outside the pool at `<path>`, without
    suggesting pool release.
  - **No checked-out source worktree:** leave `result.Advisory` empty
    (preserving `TestImplMergeCleanupFailureSurfacesDiagnostic` at
    `git_merge_test.go#L486-L515`, where `cleanup_failed` must keep
    `r.Advisory == ""`).

Acceptance: tests in `git_merge_test.go` cover leased pooled sources (verifying
both `Advisory` and `worktree_release` diagnostic), unleased pooled sources,
prunable source entries, out-of-pool source checkouts, non-`impl/*`/`goal/*`
merged sources, no checked-out source (including `cleanup_failed` keeping
`Advisory` empty), and both text (`implMergeResult.text()`) and JSON output,
with zero auto-releases and unchanged merge success. Phase 2 is independent of
Phase 1's implementation.

### Result (f7c4ab9cd) - 2026-11-30

- `git.merge` now collects every other checkout of the merged branch, prunable
  and out-of-pool ones included.
- `sourceCheckoutAdvisory` fills `Advisory` before the generic-promotion early
  return, by case:
  - leased pooled: path, holder and conditional release guidance, plus the
    preserved `worktree_release` diagnostic;
  - unleased pooled: "records no worktree lease";
  - prunable: `git worktree prune`, no release suggestion;
  - out of pool: stated as fact only;
  - unreadable lease: a note pointing at `worktree.list`.
- Nothing is released or pruned. With no other checkout, `Advisory` stays
  empty, so `cleanup_failed` alone leaves it empty.
- Tests: `TestImplMergeWorktreeReleaseAdvisory` now checks Advisory text per
  case and the text and JSON output. The new
  `TestMergeAdvisoryPrunableAndGenericSource` covers the prunable record (left
  unpruned) and an `epic/*` source.
- Verification: the same remote run as Phase 1; the merge tests pass.

### Phase 3: Turn-done unreleased worktree nudge, ancestor-lead release & EnterWorktree guard

Deliver the `2026-11-30` dogfood contract (`(14)=b`, `(15)=a`) across turn
reporting, ancestor release authority, Claude hosted lead launch flags, and
mirrored worker/lead playbooks:

1. **Turn-done unreleased worktree nudge (minimal file I/O per `performance.md`):**
   - Track active pooled worktree leases acquired through `worktree.acquire` in
     an in-memory process registry in `internal/mcp` (keyed by `lease.ParentKey`,
     recording `{path, branch, workerKey}` on `writeWorktreeLease` and removing
     on `removeWorktreeLease` / `worktree.remove`).
   - When an `agent.spawn` child settles a turn — both for `ParentLead` reports
     (`wsagent/spawn.go#L391-L418` -> `Options.Report` ->
     `mcp/agent_report.go#L18-L36`, wired at `cmd/ws-mcp/dashboard.go#L753`) and
     for `ParentConversation` reports (`wsagent/children.go#L458-L499` ->
     `ReportText` `#L1093-L1113`) — invoke an optional `wsagent.Options`
     callback (keeping the `mcp -> wsagent` package boundary acyclic, passing
     the child's `Record.WSKey` and any open descendant `WSKey`s if tracked):
     - **Fast path (0 disk I/O, 0 git spawns):** if the in-memory registry has
       no active leases for that child's `WSKey` (or descendants), return `""`
       immediately.
     - **Active-lease path:** verify each tracked entry's `ws-worktree-lease.json`
       still exists and still carries that `ParentKey` (evicting any entry
       already released out-of-band so stale nudges never fire), resolve its
       current branch if needed, and append a concise structured nudge block to
       the turn-done report listing each unreleased worktree's `path`, checked-out
       `branch`, and `worker_key` so the parent lead can decide whether to reuse
       the subagent or call `worktree.release`. Never auto-release on turn end.
2. **Ancestor-lead release convenience:**
   - Add a read-only `isAncestor(candidateAncestor, descendant string) bool`
     helper on `sessionStore` (`agents-plugin-tool/internal/mcp/session_auth.go`)
     reusing `walkLineage` (`session_auth.go#L651-L674`, which walks `Parent`
     and `policyParentOf` without touching ancestor mtimes and guards cycles).
   - Wire `IsAncestor` on `worktreeReleaseCaller`
     (`worktree_tools.go#L1010-L1028`, populated in
     `server_dispatch_git_worktree.go#L265`) and admit `caller.IsAncestor(caller.LeadKey, lease.ParentKey)`
     in `releaseHolderCheck` (`worktree_tools.go#L956-L966`). This allows a
     parent lead (or any ancestor lead in `lease.ParentKey`'s lineage) to
     release a child-acquired worktree by `path` alone without passing
     `worker_key`, while keeping `(1191)`'s sibling refusal, non-root
     `key`-bypass refusal, bound-child and live-exec-job checks, and
     root-lead-only `force: true` (`(1188)=b`) completely intact.
3. **Claude `EnterWorktree`/`ExitWorktree` guard + mirrored worker/lead guidance:**
   - Add `"EnterWorktree"` and `"ExitWorktree"` to `claudeRemovedTools`
     (`agents-plugin-tool/internal/wsagent/claude.go#L227-L241`) for hosted
     Claude leads (`spec.Lead != nil`, or unconditionally alongside removed
     built-ins) so hosted Claude leads cannot bypass `ws/worktree.acquire` via
     Claude Code's native worktree tools.
   - Add a concise rule to mirrored lead and worker guidance under both
     `agents-plugin/rsrc/` and `agents-plugin-wsflow/rsrc/` (per
     `ai-docs/manuals/wsflow-mirroring.md` and `ai-docs/manuals/skill-authoring.md`):
     - `lead-workflow-manual/lead-workflow-manual.md`: forbid raw
       `git worktree add` (use `{{.McpNamespace}}/worktree.acquire`/`release`),
       note that subagents may acquire/release pooled worktrees, and note that
       leads own cleanup when a child's turn-done report flags unreleased
       worktrees (releasable by `path` from the parent/ancestor lead).
     - Worker/subagent prompts (`worker-stop-protocol.md`, `subagent-rules.md`,
       and `delegate-implementer/delegate-implementer.md`): never run raw
       `git worktree add`; when a separate checkout is needed, use
       `{{.McpNamespace}}/worktree.acquire` and release it with
       `{{.McpNamespace}}/worktree.release` when done (or leave it for the lead
       if continuing work).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     (regenerating if needed) and package mirroring tests so `ws` and `wsflow`
     stay in lockstep.

Acceptance:
- Unit tests cover the in-memory lease registry + turn-done nudge callback for
  both `ParentLead` (`AgentTurnReporter`) and `ParentConversation`
  (`Runner.deliver`) reports: zero disk/git calls when a child holds no leases,
  structured nudge listing `path`, `branch`, and `worker_key` when a child ends
  a turn with an unreleased lease, no nudge after `worktree.release` (including
  out-of-band release eviction), and no auto-release.
- Unit tests in `worktree_release_guard_test.go` cover parent/grandparent
  ancestor-lead release by `path` alone (without `worker_key`), verifying
  sibling release and unrelated non-root callers are still refused and
  bound-child / root-lead-only `force` guards remain intact.
- Unit tests in `wsagent/claude_test.go` verify `EnterWorktree` and
  `ExitWorktree` appear in `--disallowedTools` for hosted Claude leads.
- `generate-package-assets.py --check` and `go test ./internal/mcp ./internal/wsagent ./internal/wspackage`
  (run on remote `w5090`) pass cleanly with `ws`/`wsflow` rsrc mirror parity.

### Result (f7c4ab9cd) - 2026-11-30

- Nudge:
  - A new `worktree_child_leases.go` keeps a process-memory registry, filled
    by a successful acquire and indexed by the acquirer key and by the
    connection's hosted conversation reply-id (which covers spliced-key
    acquires). Release and remove forget the entry.
  - `ChildWorktreeNudge` returns `""` with zero file I/O when the child owns
    nothing. Otherwise it reads only each tracked entry's lease file and
    evicts entries whose lease is gone or held by someone else. The block
    lists `path`, `branch` (from the admin `HEAD`) and `worker_key`, and
    never auto-releases.
  - It is wired through `wsagent.Options.WorktreeNudge` in two places: the
    `ParentLead` `reportLast` call sets `TurnReport.WorktreeNudge`, which
    `ReportText` and `AgentTurnReporter` append, and `ParentConversation`
    `Runner.deliver` appends it to the last delivered report.
- Ancestor release: `sessionStore.isAncestor` walks `walkLineage` (Parent,
  then policy parent, with no mtime touch). Policy-parent ancestry is
  required because `agent.spawn` children hold parentless delegate keys.
  `releaseHolderCheck` admits ancestors of `lease.ParentKey`; sibling
  refusal, the non-root key-argument refusal, the bound-child guard and
  root-only force are unchanged.
- `EnterWorktree`/`ExitWorktree` were added to `claudeRemovedTools` for leads
  only. `claudeInitShape` ignores them in its removed-still-listed demotion,
  so the init recorded from an older lead does not demote.
- Worker guidance against a raw `git worktree add` was added to
  `worker-stop-protocol.md`, `subagent-rules.md` and `delegate-implementer.md`
  (ws and wsflow, byte-identical). The manifests and harness-wording goldens
  were regenerated.
- Tests:
  - `worktree_subagent_lease_test.go` covers parent and grandparent release
    by path, sibling, unrelated-root and parented-ancestor force refusals,
    the nudge's zero-read fast path, the key and conversation index,
    eviction after release (both through the tool and out of band), a lease
    taken over by another holder, no auto-release, and the reporter mail.
  - `wsagent/worktree_nudge_test.go` covers `ReportText`, the ParentLead
    report and the ParentConversation delivery.
  - The lead launch tests (`lead_claude_launch_test.go`,
    `claude_lead_plugins_test.go`, `exec_cutover_test.go`,
    `lead_runner_test.go`) pin `EnterWorktree,ExitWorktree` in lead
    `--disallowedTools`. `claude_test.go` still pins the worker value
    without them.
- Verification: the same remote run as Phase 1.
