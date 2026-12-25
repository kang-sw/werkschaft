---
title: "오너 승인 기반 최상위 리드 외부 디렉터리 쓰기 권한 부여·위임 및 대시보드 회수"
related:
  261205-feat-agent-dynamic-capability-grant: preserves subset invariant (grant <= granter reach) and canonicalGrantPath denylist
  261210-feat-lead-outside-worktree-write-approval: preserves (2680)=a strictly one-shot single-file outside-worktree fs.write/fs.edit approval
  261210-feat-session-shared-scratchpad-dir: preserves cacheRoot exclusion and session scratchpad isolation
  261224-bug-fs-write-admit-leased-pooled-worktrees: adjacent area in internal/mcp/server_fs_write.go; no semantic overlap
  261224-feat-exec-locked-local-first-cpu-nudge-and-priority-guard: companion dogfooding ticket addressing exec.locked avoidance
  261224-refactor-split-dashboard-rail-leads-wave2: ready/ byte-identical split of dashboard lead assets (incl. dashboard-lead-permissions.js); merge-order collision only
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 243d51420e2193e7
sage-review-completeness-reviewed: 243d51420e2193e7
completed: 2026-12-25
---

# Owner-Approved External-Directory Write Grant for Top-Level Leads and Child Delegation

## Background

During a 2026-12-24 blind-test dogfooding run, a top-level `workdir-write` lead spawned an isolated subagent targeting an external sandbox directory (`D:\Temp\...`). Because `grantWriteReach` enforces the subset invariant (`grant ⊆ granter reach`), `agent.grant` rejected granting write access to that directory. However, a `read` grant still admitted the directory as a local `exec.shell` working directory (`execjob.ResolveWorkingDirRoots`), forcing the subagent to route every file write through bash heredocs and entrenching `exec.shell` as its default tool for heavy compute as well.

Codebase inspection confirmed that once a top-level lead holds a live active `write` grant on an external directory, both `grantWriteReach` (`internal/wsagent/capability_grant.go`) and `server_fs_write.go` (`ExtraWriteRoots`) already permit delegating writes inside that directory to descendants and writing via `ws/fs.write`/`ws/fs.edit`. Three concrete gaps remain:

1. **Owner approval path without weakening `(2680)=a`**: Existing outside-worktree approval (`261210-feat-lead-outside-worktree-write-approval`) is strictly one-shot per single file and memory-only.
2. **Daemon restart recovery gap**: `grantReasonWith` (`internal/wsagent/capability_grant_lifecycle.go#L64`) purges a grant whose granter `By` is not a hosted record (lookup miss) unless some `rec.Parent` ancestor is a `ParentLead` with `ReplyID == By`. Because a top-level lead has `rec.Parent == nil`, an Owner-issued grant with a non-hosted `By` would be dropped on daemon restart by `recoverCapabilityGrantsWith` (`capability_grant_recovery.go#L17`). (A hosted `By` skips that branch but is then checked against the granter's open state, ceiling, and path-subset rule in the same function.)
3. **Revocation gap**: `AgentRevoke` (`internal/wsagent/capability_grant.go#L412`) only targets strict descendants (`grantDescendant`), leaving no route or dashboard control for the Owner to inspect and revoke a top-level lead's external write grant (with cascading descendant revocation via `cascadeGrantsLater`, `capability_grant_lifecycle.go#L233`).

Grounded at promotion: no code path stores a grant on a lead today — `grantDescendant` (`capability_grant.go#L113`) refuses lead targets (`!rec.Lead`) and `AgentGrant` dereferences `*rec.Parent`; the `capabilityGrant` record (`capability_grant_types.go`, fields `ID, By, At, Paths, Commands, Authority, Applied, Note`) has no origin field; `granterLive` (`capability_grant.go#L243`) treats a missing granter record as live; and the dashboard renders no `capability_grants` / `AgentGrantView` data anywhere today.

## Decisions

- **(7002)=a — Separate follow-up track preserving subset invariant**: Resolve external-sandbox write friction by letting the Owner grant an explicit external directory write scope to a top-level lead, keeping `grant ⊆ granter reach` and `canonicalGrantPath` protections fully intact.
- **(7004)=a — Preserve `(2680)=a` one-shot file approval + `agent.grant` Owner approval card + dashboard list/revoke UI**:
  - Keep outside-worktree `ws/fs.write`/`ws/fs.edit` approval strictly one-shot per single canonical file (`(2680)=a` unchanged).
  - When a top-level interactive `workdir-write` lead (`rec.topLevelInteractiveLead()`) calls `agent.grant` requesting a `write` path outside its current `grantWriteReach` (after passing `canonicalGrantPath` hard denylist and directory existence checks), emit a daemon-owned approval card (`conv.daemonOwnedApproval`) asking the Owner to approve the canonical directory write grant for the lead and child delegation. On Allow, record an Owner-issued `write` grant on the lead and apply the requested child grant cleanly under the subset invariant; on Deny or cancellation, fail closed with zero grant mutation.
  - Add an active external grants section with a Revoke button on the lead's dashboard panel/menu (reading `State.CapabilityGrants` and calling a trusted-gate revoke endpoint that removes the lead grant and triggers `cascadeGrantsLater(leadID)` to revoke descendant grants).
  - Rejected: Weakening `(2680)=a` by adding a persistent directory-scope button onto single-file `fs.write` approval cards (risks accidental over-granting on quick edits); dashboard-only manual folder entry without an in-flow `agent.grant` approval prompt (forces manual Owner setup before every sandbox experiment).
- **(7005)=a — Session-persisted lifetime surviving daemon restart and compaction**:
  - Persist Owner-approved external directory grants in the lead's existing `capability_grants` storage (`permissions.body_json` / legacy `permission.json`), surviving daemon restarts and conversation compaction until the Owner revokes them from the dashboard or the lead session closes (cascading revocation to descendants).
  - Recognize Owner-issued top-level lead grants explicitly in `grantReasonWith` (`capability_grant_lifecycle.go`) and `granterLive` (`capability_grant.go`) so startup recovery preserves them while the lead remains open.
  - Rejected: Daemon-memory-only grants expiring on every daemon reload (disrupts long-running sandbox sessions in reload-heavy workflows).
- **(7003)=ok — Baseline security and placement constraints**:
  - Preserve `canonicalGrantPath` hard denylist unchanged (non-absolute paths, `~`, NUL, provider credentials, daemon state dir `r.opts.Dir`, `wsstate.CacheRoot` and any ancestor containing them) as well as `.git` and model-write protections inside `wsfs.Files.classifyWrite`.
  - Keep fail-closed refusal for non-existent target directories (`filepath.EvalSymlinks` in `canonicalGrantPath`).
  - Keep existing `liveCapabilityGrants` behavior placing active `write` grant paths into `ReadRoots` (so the approved external directory is also admitted as a local `exec` `cwd`).
  - Land initially in `todo/` as a separate follow-up ticket.
- **(7336) (technical, auto-confirmed from design review) — Owner origin is a reserved sentinel `By` checked first**:
  - Encode Owner-issued lead grants with a reserved `By` sentinel that can never be a reply ID; `grantReasonWith` and `granterLive` recognize it and return before the unhosted-granter branch and the `grantCeilingWith(ParentLead{By})` check, keeping the grant while the lead is open.
  - Rejected: a new origin field with `By=<leadID>` — the path-fit loop would find the grant in the lead's own list, so the grant would validate itself.
- **(7337) (technical, auto-confirmed from design review) — Allow is ordered and fail-closed**:
  - After Allow returns, re-validate the child (still open, still a descendant, grant limits 16/32/32 not exceeded), write the Owner lead grant, then the child grant; if the child grant fails, roll back the lead grant and return the error, so no partial state remains.
  - Also re-check the lead's own reach after Allow: if an Owner lead grant written meanwhile (e.g. a concurrent approval for the same directory) already covers the path, write no duplicate lead grant; a rollback removes only the grant ID this call wrote.
  - One approval card covers every out-of-reach `write` path of the call; Allow or Deny applies to all of them together.
- **(7338) (technical, auto-confirmed from design review) — Compatibility row and visible removal signal**:
  - Phase 1 adds an `ai-docs/manuals/release-compatibility.md` scenario-sheet row for the persisted Owner sentinel in `capability_grants` and the new `leadControl` route, recording the downgrade case (an older binary purges the Owner lead grant at recovery: fail-closed).
  - When recovery or revalidation drops an Owner-issued lead grant, emit a diagnostic/removal notice so the grant does not silently vanish from the panel.

- **(8040) Explicit selection required.** Only an open, hosted top-level interactive lead with an explicit `workdir-write` selection can request a directory grant. A legacy-derived caller gets instructions to choose Workdir write under Permission level in the dashboard session menu on a supported backend. The two permission stores require a selected level in every persisted row. Silently pinning a derived default would change the session's permission semantics.
- **(8041) Ordered rollback.** A child persistence error rolls back the exact new lead grant. A crash between single-row writes or simultaneous failure of child write and rollback can leave the approved lead grant on disk. Durable two-row coordination is deferred. A rollback failure removes the grant from memory and reports its restart risk and revoke endpoint.
- **T0 against `v0.56.2`.** Store the reserved `@owner` origin and the lead's open generation in existing permission JSON. The MCP description, approval card and trusted dashboard revoke route are additive. Older recovery drops the unmatched grant and uncovered descendant grants. Returning to the new binary requires fresh approval.

## Constraints

- **Identity gate**: Only top-level interactive leads (`rec.Lead && rec.Parent == nil && rec.CompanionRole == ""`) resolving to `AuthorityWorkdirWrite` may trigger the Owner approval card on out-of-reach `agent.grant` write paths. Children, companions, read-only sessions, and unhosted callers continue receiving immediate HTTP 403.
- **Approval lifecycle & timeout coordination**: Register pending `agent.grant` Owner approvals under `conv.daemonOwnedApproval(id)` so `clearApprovals`, mode rechecks, and cutover sweeps never auto-settle or drop them, withdraw cleanly on context cancellation, and coordinate `workerForwardTimeout` / MCP timeouts so waiting for human approval does not spuriously fail the call. Grounded anchors: `daemonOwnedApproval` (`internal/wsagent/outside_write_approval.go#L43`) currently recognizes only `execAnswers` and `outsideWriteAnswers`, so a new grant answer map must be added there; sweep sites honoring it are `clearApprovals` (`runner_events_approvals.go`), `rejectCutoverPending` (`exec_cutover.go`), `companion_permission.go`, and `agy_bypass.go`, while `recheckExecApprovals` (`exec_seams.go`) iterates only `execAnswers`; answers route through `conv.answerApproval` (`runner_events_approvals.go`). Existing id prefixes are `fswrite-<hex8>` and `exec-<hex>`; `grant-<hex>` is new. `workerForwardTimeout` is defined in `internal/mcp/worker_forward.go#L19` (60s) and applied only to forwarded callers (`caller == nil`, i.e. spawned agents via `handleAgentForward`), which the identity gate refuses immediately; hosted leads reach `Runner.AgentGrant` directly with no 60s cap, so the forward timeout needs no change. `Runner.AgentGrant(caller, req)` (`capability_grant.go#L276`, called from `internal/mcp/agent_grant.go`) takes no `context.Context`; withdrawing the approval on cancellation requires threading the request context through the agents interface.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`)**: T0 transparent — no breaking MCP schema changes; uses additive `capability_grants` records, existing `State.CapabilityGrants` / `apCard` transport, and a dashboard-only revoke route.
- **Frontend / live-UI & i18n (`ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/dashboard-style.md`)**: Add all new approval-card copy and dashboard grant-list/revoke labels across all 11 locale tables under `internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`); follow borderless tonal styling and fast-verification-first FE gates.
- **Adjacent edit coordination**: Coordinate cleanly with `261224-bug-fs-write-admit-leased-pooled-worktrees` if touching `internal/mcp/server_fs_write.go` (expected read-only verification only; no semantic overlap).
- **Native harness boundary**: Owner-approved external write grants govern `ws/fs.write`/`ws/fs.edit`, `agent.grant` descendant propagation, `ws/exec.*` `cwd`, and Codex worker `writableRoots`; a top-level lead's native Codex sandbox remains worktree-confined unless separately extended. (Grounded: Codex `writableRoots` is set only for workers in `codexProcess.Send`, `internal/wsagent/codex.go`, from `BackendOptions.CapabilityGrants` wired to `liveCapabilityGrants` in `runner_process.go`.)
- **Dashboard route gate**: `leadControl` (`internal/wsagent/http.go#L782`) is an explicit action allowlist; the new revoke action must be added to it (and the route docs at the top of `http.go`) to sit behind the local trusted lead gate. The generic approval card `apCard` (`internal/wsdashboard/assets/dashboard-leads.js`) renders any `ApprovalRequest`. The revoke action name and request shape are an implementation choice.
- **Lead grant projection**: `State.CapabilityGrants` is filled only for workers today (`runner_conv_state.go#L260-L263`, `if !c.rec.Lead`); the lead panel needs the lead's own grant views projected through the lead permission-state path.
- **Landing order**: the lead-panel UI likely touches `dashboard-lead-permissions.js`, which `261224-refactor-split-dashboard-rail-leads-wave2` (`ready/`) splits byte-identically; land after that split or rebase onto it.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- 261205-feat-agent-dynamic-capability-grant (2026-12-05, Decisions): "### D3. Subset rule: a grant ⊆ the granter's current effective reach" — bearing: supports
- 261205-feat-agent-dynamic-capability-grant (2026-12-05, Decisions): "Revoke: the original granter or any strict ancestor of the granter that is also an ancestor of the target may revoke. A sibling branch cannot revoke another branch's grant." — bearing: constrains
- 261210-feat-lead-outside-worktree-write-approval (2026-12-10, Decisions): "Approved outside-worktree writes are strictly one-shot for the single requested canonical target path ... Never persist the target path or its parent directory into session ExtraWriteRoots" — bearing: constrains
- 261210-feat-lead-outside-worktree-write-approval (2026-12-10, Decisions): "top-level interactive hosted leads only, gated explicitly by rec.Lead && rec.Parent == nil && rec.CompanionRole == """ — bearing: supports
- 261222-bug-worktree-release-granter-wake-and-codex-turn-probe (2026-12-22, Decisions): "Non-waking capability-grant removal notices (Bug 1A): This confirmed removal-only choice supersedes D8's 'Revoke and cascade notify the same way' idle-wake rule" — bearing: constrains
- 69c16b63ff (2026-12-06, commit): "Recovery uses a complete canonical startup snapshot before conversation publication; prune in dependency order and persist through existing type-2 permission storage, preserving valid detached lead gr" — bearing: supports
- 2f37c1805d (2026-12-05, commit): "Recover stale stored grants in RAM with the stored level winning, and persist that reconciliation with the next permission mutation rather than adding a recovery write." — bearing: constrains
- 261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics (2026-12-21, Decisions): "Keep existing writable-exec external cwd admission behavior and document the boundary explicitly (Owner (5583)=a)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent/capability_grant.go, capability_grant_lifecycle.go, capability_grant_recovery.go, capability_grant_types.go, outside_write_approval.go, runner_events_approvals.go, runner_conv_state.go, http.go, internal/mcp/agent_grant.go, internal/wsdashboard/assets/dashboard-leads.js, internal/wsi18n/tables/*.json, ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | wsagent grant model and approval broker, mcp agent.grant handler, new dashboard lead revoke route, dashboard lead panel UI |
| scope.new_public_symbol | yes | new leadControl revoke action route under /agents/<id>/ and new grant approval card id prefix grant-<hex> |
| scope.new_type_contract | yes | Owner-issued origin marker on persisted capabilityGrant entries in permissions.body_json capability_grants; capabilityGrant has no origin field today |
| scope.test_surface | existing | wsagent/capability_grant_test.go, capability_grant_lifecycle_test.go, capability_grant_recovery_test.go, outside_write_approval_test.go, mcp/agent_grant_test.go, mcp/server_fs_write_outside_test.go, wsagent/lead_http_test.go |
| complexity.reuse_points | confirmed | approveOutsideWrite pattern and daemonOwnedApproval, cascadeGrantsLater, canonicalGrantPath, liveCapabilityGrants ReadRoots/WriteRoots, leadControl gate, generic apCard, State.CapabilityGrants grantViews |
| complexity.side_effect_risk | moderate | changes grant recovery classification in grantReasonWith/granterLive used at every startup and grant revalidation; adds a lead-target grant path that grantDescendant refuses today |
| risk.correctness | high | approval suspend/withdraw ordering with grant persistence, atomic lead plus child grant on Allow, restart recovery of lead-held grants, cascade revoke |
| risk.fit | moderate | lead-targeted grant storage and Owner origin are new to a model built for descendant grants; dashboard grant list is net-new UI |
| risk.test | moderate | needs restart-recovery, approval-cancel, sweep-survival, denylist, and dashboard revoke coverage under unified wait criteria |
| risk.security_or_contract | high | widens write reach of a top-level lead outside its worktree; must keep canonicalGrantPath denylist, subset invariant, and (2680)=a one-shot approval intact |

## Phases

### Phase 1: Owner-approved external directory grants on agent.grant, restart persistence, and dashboard list/revoke UI

1. **Owner-issued lead grant model & restart recovery (`agents-plugin-tool/internal/wsagent/`)**:
   - Define an explicit Owner-issued grant sentinel `By` for top-level lead `capability_grants` entries per (7336), plus a lead-target grant path (today `grantDescendant` refuses lead targets) used only by the Owner approval broker.
   - Update `granterLive` (`capability_grant.go`) and `grantReasonWith` (`capability_grant_lifecycle.go`) so Owner-issued grants on an open top-level lead survive `recoverCapabilityGrantsWith` across daemon restarts and remain valid parents for descendant grants in `grantWriteReach`, while still cascading revocation to descendants when revoked or when the lead closes.
   - Add a lead-grant revocation helper calling `cascadeGrantsLater(leadID)` without relaxing `grantDescendant` for agent-initiated `agent.revoke`.
2. **Daemon-owned Owner approval broker on out-of-reach `agent.grant` (`agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/mcp/agent_grant.go`)**:
   - When a `topLevelInteractiveLead()` at `AuthorityWorkdirWrite` calls `agent.grant` with one or more `write` paths outside `grantWriteReach`, validate every path through `canonicalGrantPath` (hard denylist + existing directory check) first; fail closed immediately on any denied or missing path without prompting.
   - For valid out-of-reach directory paths, emit a daemon-owned approval card (`grant-<hex>`, protected by `conv.daemonOwnedApproval`) presenting the canonical target path(s), target child, and clear session-scoped write delegation copy; suspend safely without spurious timeout.
   - On Allow, persist the Owner-issued `write` grant on the lead and complete the child's `agent.grant` under the subset invariant with the ordering and rollback of (7337); on Deny or cancellation (request context threaded into `AgentGrant`), return denial with zero grant mutation.
   - Leave `outside_write_approval.go` (`(2680)=a` single-file one-shot approval) unchanged.
3. **Dashboard revoke route & UI (`agents-plugin-tool/internal/wsagent/http.go`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsi18n/tables/`)**:
   - Add a trusted-gate (`leadControl`) route to revoke an active Owner-issued grant on a top-level lead and cascade revocation to descendants.
   - Project the lead's own grant views into `State.CapabilityGrants` and render active external write grants on the lead's dashboard panel/menu with a Revoke action and clear approval-card copy for directory write delegation across all 11 locales.
   - Add the `release-compatibility.md` scenario-sheet row and the removal diagnostic per (7338).
4. **Verification**:
   - Go unit & integration tests (unified wait criteria, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`): out-of-reach `agent.grant` approval Allow -> lead + child write works via `ws/fs.write`/`ws/fs.edit` and `exec` `cwd`; Deny/cancel leaves zero grants; daemon restart recovery preserves Owner-issued lead grant and child grants; dashboard revoke removes lead grant and cascades to descendants; a lead-held grant without the Owner sentinel is purged at recovery; child failure after Allow rolls back the lead grant; approval survives `clearApprovals` / cutover sweeps and withdraws on cancellation; hard denylist (`.git`, credentials, daemon state dir, `cacheRoot`, parent of `cacheRoot`), missing directory, and non-top-level caller all fail closed without prompting; `(2680)=a` single-file `fs.write` approval remains strictly one-shot.
   - Frontend & i18n checks (run from `agents-plugin-tool/`): `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, locale parity tests across all 11 tables, and live-source visual check of approval card and revoke control.
   - *Done when:* every listed Go test passes (including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`), the frontend gates are green, and the scenario-sheet row is written.

### Result (bcc13b68e3) - 2026-12-25

Implemented Owner approval for existing external directories on `agent.grant`. One daemon-owned card names the child and all uncovered canonical directories. The grant wait pauses the `ws/do` timer. Allow revalidates under descendant-first admission and persists the lead and child grants in order. Deny and cancellation while waiting leave both unchanged. Ordinary outside file approval remains one-shot.

The lead's existing permission-state projection already includes grant views. Added the localized dashboard list and `POST /agents/<id>/grants/revoke`, with cascade on revoke or close. A lead's native sandbox and separate per-command approval policy are unchanged. Recovery preserves valid open-generation grants across restart and logs removals.

Decisions (8040) and (8041) require explicit workdir-write without implicitly pinning legacy defaults and cover ordinary rollback. A crash between the writes or a child write failure followed by a failed rollback can leave an already approved grant on disk. The single-row stores lack a shared commit boundary. Deferred durable two-row coordination. Follow-up work should reconcile orphaned owner-approved lead grants at permission-store load (e.g. pending-child marker).

- Compatibility row 93 documents T0 and downgrade reapproval against `v0.56.2`. MCP schemas are unchanged.
- Local verification passed for `go vet` on wsagent, mcp and cmd/ws-mcp during implementation, the test-wait and Windows guards, and targeted `-race` for the grant lifecycle (34 top-level tests) and HTTP MCP grant flow. The historical lead revoke regression timed out on the previous lock implementation and passed after the fix.
- On `wsl-build`, six-package focused Go verification passed 97 tests (326 including subtests) with no skips. This includes outside-file one-shot approval, trusted HTTP revoke, both permission stores, MCP metadata and 11 locales. Three SSH transport warnings across three remote jobs, zero test warnings.
- Local `node frontend/build.mjs --install`, `npm run --prefix frontend verify` (six unrelated skips), generated asset parity, CSS and dashboard assembly checks passed. An isolated live-source Chromium fixture exercised Allow and Revoke with English dark and Korean light at 420 and 1440 pixels. All eight captures were inspected and showed the full paths and visible controls.
- Full four-lens review covered `cdb516b296..5bbbac2e4e` and repair `5bbbac2e4e..bcc13b68e3`. The repair removed a second acquisition of the historical lead admission lock, corrected the visible Permission label, and strengthened stale generation and credential tests. No unresolved Critical or Important findings.
- Deferred minor items include factoring daemon approval logic, simplifying `commitGrant` parameters, moving classic renderer helpers to TypeScript, flattening answered-trace styling, a separate MCP dispatch timer test, the 409 versus 404 stale-menu fixture, and synthetic double-failure coverage per (8041).
