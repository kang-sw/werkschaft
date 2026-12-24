---
title: "오너 승인 기반 최상위 리드 외부 디렉터리 쓰기 권한 부여·위임 및 대시보드 회수"
related:
  261205-feat-agent-dynamic-capability-grant: preserves subset invariant (grant <= granter reach) and canonicalGrantPath denylist
  261210-feat-lead-outside-worktree-write-approval: preserves (2680)=a strictly one-shot single-file outside-worktree fs.write/fs.edit approval
  261210-feat-session-shared-scratchpad-dir: preserves cacheRoot exclusion and session scratchpad isolation
  261224-bug-fs-write-admit-leased-pooled-worktrees: adjacent area in internal/mcp/server_fs_write.go; no semantic overlap
  261224-feat-exec-locked-local-first-cpu-nudge-and-priority-guard: companion dogfooding ticket addressing exec.locked avoidance
---

# Owner-Approved External-Directory Write Grant for Top-Level Leads and Child Delegation

## Background

During a 2026-12-24 blind-test dogfooding run, a top-level `workdir-write` lead spawned an isolated subagent targeting an external sandbox directory (`D:\Temp\...`). Because `grantWriteReach` enforces the subset invariant (`grant ⊆ granter reach`), `agent.grant` rejected granting write access to that directory. However, a `read` grant still admitted the directory as a local `exec.shell` working directory (`execjob.ResolveWorkingDirRoots`), forcing the subagent to route every file write through bash heredocs and entrenching `exec.shell` as its default tool for heavy compute as well.

Codebase inspection confirmed that once a top-level lead holds a live active `write` grant on an external directory, both `grantWriteReach` (`internal/wsagent/capability_grant.go`) and `server_fs_write.go` (`ExtraWriteRoots`) already permit delegating writes inside that directory to descendants and writing via `ws/fs.write`/`ws/fs.edit`. Three concrete gaps remain:

1. **Owner approval path without weakening `(2680)=a`**: Existing outside-worktree approval (`261210-feat-lead-outside-worktree-write-approval`) is strictly one-shot per single file and memory-only.
2. **Daemon restart recovery gap**: `grantReasonWith` (`internal/wsagent/capability_grant_lifecycle.go`) purges non-hosted grants whose `By` does not match a `ParentLead` ancestor in `rec.Parent`. Because a top-level lead has `rec.Parent == nil`, an Owner-issued grant would be dropped on daemon restart by `recoverCapabilityGrantsWith`.
3. **Revocation gap**: `AgentRevoke` (`internal/wsagent/capability_grant.go`) only targets strict descendants (`grantDescendant`), leaving no route or dashboard control for the Owner to inspect and revoke a top-level lead's external write grant (with cascading descendant revocation).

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

## Constraints

- **Identity gate**: Only top-level interactive leads (`rec.Lead && rec.Parent == nil && rec.CompanionRole == ""`) resolving to `AuthorityWorkdirWrite` may trigger the Owner approval card on out-of-reach `agent.grant` write paths. Children, companions, read-only sessions, and unhosted callers continue receiving immediate HTTP 403.
- **Approval lifecycle & timeout coordination**: Register pending `agent.grant` Owner approvals under `conv.daemonOwnedApproval(id)` so `clearApprovals`, mode rechecks, and cutover sweeps never auto-settle or drop them, withdraw cleanly on context cancellation, and coordinate `workerForwardTimeout` (`internal/mcp/agent_grant.go`) / MCP timeouts so waiting for human approval does not spuriously fail the call.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`)**: T0 transparent — no breaking MCP schema changes; uses additive `capability_grants` records, existing `State.CapabilityGrants` / `apCard` transport, and a dashboard-only revoke route.
- **Frontend / live-UI & i18n (`ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/dashboard-style.md`)**: Add all new approval-card copy and dashboard grant-list/revoke labels across all 11 locale tables under `internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`); follow borderless tonal styling and fast-verification-first FE gates.
- **Adjacent edit coordination**: Coordinate cleanly with `261224-bug-fs-write-admit-leased-pooled-worktrees` if touching `internal/mcp/server_fs_write.go` (expected read-only verification only; no semantic overlap).
- **Native harness boundary**: Owner-approved external write grants govern `ws/fs.write`/`ws/fs.edit`, `agent.grant` descendant propagation, `ws/exec.*` `cwd`, and Codex worker `writableRoots`; a top-level lead's native Codex sandbox remains worktree-confined unless separately extended.

## Phases

### Phase 1: Owner-approved external directory grants on agent.grant, restart persistence, and dashboard list/revoke UI

1. **Owner-issued lead grant model & restart recovery (`agents-plugin-tool/internal/wsagent/`)**:
   - Define an explicit Owner-issued grant origin/sentinel for top-level lead `capability_grants` entries.
   - Update `granterLive` (`capability_grant.go`) and `grantReasonWith` (`capability_grant_lifecycle.go`) so Owner-issued grants on an open top-level lead survive `recoverCapabilityGrantsWith` across daemon restarts and remain valid parents for descendant grants in `grantWriteReach`, while still cascading revocation to descendants when revoked or when the lead closes.
   - Add a lead-grant revocation helper calling `cascadeGrantsLater(leadID)` without relaxing `grantDescendant` for agent-initiated `agent.revoke`.
2. **Daemon-owned Owner approval broker on out-of-reach `agent.grant` (`agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/mcp/agent_grant.go`)**:
   - When a `topLevelInteractiveLead()` at `AuthorityWorkdirWrite` calls `agent.grant` with one or more `write` paths outside `grantWriteReach`, validate every path through `canonicalGrantPath` (hard denylist + existing directory check) first; fail closed immediately on any denied or missing path without prompting.
   - For valid out-of-reach directory paths, emit a daemon-owned approval card (`grant-<hex>`, protected by `conv.daemonOwnedApproval`) presenting the canonical target path(s), target child, and clear session-scoped write delegation copy; suspend safely without spurious timeout.
   - On Allow, persist the Owner-issued `write` grant on the lead and complete the child's `agent.grant` atomically under the subset invariant; on Deny or cancellation, return denial with zero grant mutation.
   - Leave `outside_write_approval.go` (`(2680)=a` single-file one-shot approval) unchanged.
3. **Dashboard revoke route & UI (`agents-plugin-tool/internal/wsagent/http.go`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsi18n/tables/`)**:
   - Add a trusted-gate (`leadControl`) route to revoke an active Owner-issued grant on a top-level lead and cascade revocation to descendants.
   - Render active external write grants from `State.CapabilityGrants` on the lead's dashboard panel/menu with a Revoke action and clear approval-card copy for directory write delegation across all 11 locales.
4. **Verification**:
   - Go unit & integration tests (unified wait criteria, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`): out-of-reach `agent.grant` approval Allow -> lead + child write works via `ws/fs.write`/`ws/fs.edit` and `exec` `cwd`; Deny/cancel leaves zero grants; daemon restart recovery preserves Owner-issued lead grant and child grants; dashboard revoke removes lead grant and cascades to descendants; hard denylist (`.git`, credentials, daemon state dir, `cacheRoot`, parent of `cacheRoot`), missing directory, and non-top-level caller all fail closed without prompting; `(2680)=a` single-file `fs.write` approval remains strictly one-shot.
   - Frontend & i18n checks: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, locale parity tests across all 11 tables, and live-source visual check of approval card and revoke control.
