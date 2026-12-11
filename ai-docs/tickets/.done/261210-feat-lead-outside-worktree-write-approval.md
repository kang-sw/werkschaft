---
title: 최상위 대화형 호스티드 리드의 워크트리 외부 ws/fs.write·edit 대시보드 승인 모달 연동
blocked-by:
  - 261210-feat-session-shared-scratchpad-dir
related:
  261115-feat-ws-permission-profile: "uses live per-call authority resolution and permission-slot admission locks"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e6392e07f66effe7
sage-review-completeness-reviewed: e6392e07f66effe7
completed: 2026-12-11
---

# Dashboard Approval Modal for Outside-Worktree `ws/fs.write` and `ws/fs.edit` on Top-Level Interactive Hosted Leads

## Background

When a top-level interactive hosted lead (such as Claude, Codex, AgY, or Werk opened directly by the user in the Werkschaft dashboard) operates under default `workdir-write` authority, `ws/fs.write` and `ws/fs.edit` immediately reject any target path outside the session's worktree (and outside granted `ExtraWriteRoots` or the session scratchpad planned by `261210-feat-session-shared-scratchpad-dir`).

In practice, top-level leads legitimately need occasional user-requested writes outside the current repository worktree (for example, editing a user's external notes/config file or another local path named directly in chat). Forcing the user to escalate the entire session to `full` authority or fall back to raw shell commands widens blast radius unnecessarily. Meanwhile, Werkschaft already has a working dashboard approval broker and modal UI (`State.approvals`, `/agents/<id>/approvals/<request-id>`, `AnswerApprovalWithNonce`) used by durable Werk leads (`werk_loop.go:293-295`, `werk_approval.go:52-79`, `mcp_session.go:371-380`).

Today, two gaps prevent top-level interactive hosted leads from safely obtaining per-call user approval for outside-worktree writes:

1. External hosted leads bound via `bindExternalLeadMCP` (`agents-plugin-tool/internal/wsagent/mcp_session.go:285-327`) receive `PerCallAuthority` but no `binding.Approve` callback.
2. Even when `binding.Approve` succeeds, `wsfs.Files.writable` (`agents-plugin-tool/internal/wsfs/files.go:119-177`) still unconditionally rejects any path outside `Root`, `ExtraWriteRoots`, or the planned `ScratchWriteRoot` under `AuthorityWorkdirWrite` (pending 261210-feat-session-shared-scratchpad-dir; current enforcement: `agents-plugin-tool/internal/wsfs/files.go#L119-L189`).

Because `261210-feat-session-shared-scratchpad-dir` already restructures `server_fs_write.go` and `wsfs/files.go` (adding per-call `ScratchWriteRoot` admission after `admitFileWrite`; pending 261210-feat-session-shared-scratchpad-dir), this ticket is explicitly `blocked-by: 261210-feat-session-shared-scratchpad-dir` and builds directly on its post-landing write-admission boundary.

## Decisions

- **(2674)=a (confirmed):** Wire the existing dashboard approval modal (`binding.Approve` / `ApprovalRequest` / `ApprovalDone` / `/agents/<id>/approvals/<request-id>`) for outside-worktree `ws/fs.write` and `ws/fs.edit` calls on **top-level interactive hosted leads only**, gated explicitly by `rec.Lead && rec.Parent == nil && rec.CompanionRole == ""` (`record.go:78-82,98-102,189-193`). Spawned child workers (`rec.Parent != nil`), daemon-managed companion sessions (`rec.CompanionRole != ""`), and unhosted/standalone callers remain strictly confined to worktree + `ws/agent.grant` (plus the scratchpad rules of `261210-feat-session-shared-scratchpad-dir`) and never receive outside-worktree approval prompts.
  - *Rejected:* `(2674)=b` keeping unconditional rejection for top-level leads (forcing `full` authority or shell workarounds); `(2674)=c` extending outside-worktree approval prompts to spawned child workers.
- **(2680)=a (confirmed):** Approved outside-worktree writes are strictly **one-shot for the single requested canonical target path** of the approved `ws/fs.write` or `ws/fs.edit` call. Never persist the target path or its parent directory into session `ExtraWriteRoots`, and never elevate the session's authority above `AuthorityWorkdirWrite`.
  - *Rejected:* `(2680)=b` adding a modal choice to persistently grant the target's parent directory into session `ExtraWriteRoots`.
- **(3020) Supported callers are top-level leads whose live authority already resolves to `AuthorityWorkdirWrite` (announced):** AgY hosted leads currently resolve no common permission level, so `PerCallAuthority` returns no authority and every daemon file write fails closed (prior decision `261206-feat-code-mode-shared-fs-and-raw-blobs`). Because `(2680)=a` forbids elevating authority, AgY leads stay refused before any approval prompt; changing the AgY authority mapping is out of scope. "Claude, Codex, AgY, Werk" in this ticket denotes the identity gate's population, not a promise that AgY obtains outside-worktree writes.
- **(3021) Outside-target approval is a distinct per-call gate, independent of existing approval caches (announced + technical):**
  - Announced by `(2680)=a`: the outside-worktree prompt never reads or sets the `ws/do` per-script approval cache (`opts.doCall.approved` / `refusal` in `admitFileWrite`) and never honours Werk explicit/session mutation approvals (`active.explicit` in `werk/file_calls.go` `ApproveFileCall`); every outside-target call inside or outside a `ws/do` script prompts afresh, and a prior in-boundary approval in the same script never admits a later outside-target write.
  - Technical: use a separate outside-target approval callback on `FileWriteSession` (installed only for eligible top-level leads) over reusing `FileWriteSession.Approve` - setting `Approve` on external leads would make `admitFileWrite` prompt for every in-boundary `AuthorityWorkdirWrite` write, violating the no-regression constraint, and would change Werk's existing `Approve` semantics. For a durable Werk lead, the single outside-target prompt also satisfies that call's Werk mutation approval (no double prompt for one call). This needs a new `internal/werk` `Agent` entry point that follows `permitMutation`'s barrier order (`werk/approval.go`): write `approval_pending` before the daemon-owned outside prompt is shown (skipped when the call is a post-restart `reask`, per `durable_turn.go`), and after allow mark the active direct or inner (`call.Outer`) mutation call approved (the state `recordMutation` checks via `active.explicit`, `werk/file_calls.go`) and write `approval_dispatch`, so a restart re-asks an undispatched call and never replays an approved-but-undispatched outside-target write; it never consults a pre-existing `active.explicit` to skip the outside prompt.
    - *Rejected:* reusing `binding.Approve` with an in-callback path classification (couples Werk mode approval and outside-target scope in one callback and leaves the `doCall.approved` cache able to skip the outside prompt).
- **(3022) The outside-target prompt is a daemon-owned approval, modelled on the exec-approval broker (technical):** Generalize the daemon-owned prompt machinery behind `Runner.ApproveExec` (`conv.execAnswers`, `addExecApproval`, `answerExecApproval`, `withdrawExecApproval` in `wsagent/exec_seams.go`; first branch of `conv.answerApproval` in `wsagent/runner_events_approvals.go`) so the outside-target request is added to `conv.approvals`, answered through the existing `/agents/<id>/approvals/<request-id>` route by the waiting MCP call, withdrawn when the call's context ends, survives `clearApprovals`, and is refused at once for companion sessions. This is preferred over routing through the backend process answerer (`controlsFor(c.proc).approval` -> `claudeProcess`/`codexProcess`/`acpProcess.AnswerApproval`), because those forward answers into the backend's own permission protocol, which never issued the request, and `werkLoop.requestApproval` is Werk-only with a single pending slot. Unlike exec prompts, `recheckExecApprovals` must never auto-settle an outside-target prompt on a mode change: admission re-verifies live authority after the answer. Every sweep that today decides "daemon-owned" by membership in `c.execAnswers` (`recheckExecApprovals`, `clearApprovals` / `execApprovalsOnly`, the exec-cutover sweep in `exec_cutover.go`, the AgY bypass sweep in `agy_bypass.go`, and `companion_permission.go`) must classify outside-target prompts explicitly - via a separate daemon-owned registry or a kind tag all those sites check - so none of them posture-allows, drops, or forwards an outside-target prompt to the backend process. The prompt's `Input` is a bounded preview: tool name, full resolved canonical target path, and for `fs.write` a content size summary or bounded excerpt (never the raw full `content`), since `showApprovals` carries `Input` into the live permission event and dashboard state. `sendApproval`'s durable `Record.Answered` tracking does not apply (daemon-owned, not persisted, consistent with T0 zero store-format change).
  - *Rejected:* emitting the request through the backend process answerer path; extending `werkLoop.requestApproval` to external leads.
- **Compatibility tier — T0 (transparent / additive):** Zero new MCP tools, zero changed MCP tool arguments or schemas, zero changes to `/mcp` hello or `agents-plugin-wsflow/runtime.json`, zero on-disk store format changes, and zero new dashboard approval HTTP protocol (reuses existing `/agents/<id>/approvals/<request-id>` and `State.approvals` rendering at `http.go:532-542`, `runner_events_approvals.go:252-275`, `dashboard-leads.js:125-159,195-218,244-271`). Older binaries ignore nothing new and continue working identically.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Hard protections are non-overridable (checked before prompting AND enforced during mutation):**
  - `.git` metadata protection (lexical and canonical targets, per commit `1bb5f66c2e`) MUST remain unconditionally refused — never prompt the user to approve writing into `.git`, and never allow approval to bypass `.git` refusal.
  - Daemon state (`<cacheRoot>/dashboard`, `proj/`, session/registry/lock state) and provider credential paths guarded by `NewModelFileWriteProtection` (`agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go:48-106`) MUST remain unconditionally refused before prompting and after approval.
  - Symlink/reparse-point escapes and dangling-symlink redirection (`agents-plugin-tool/internal/wsfs/files.go:78-115`) MUST remain rejected, and actual file mutation MUST continue pinning targets through directory handles (`agents-plugin-tool/internal/wsfs/mutation_target.go:12-49,90-102`) so TOCTOU parent replacement between approval and write cannot redirect the mutation to a different path.
- **Permission-slot lock & authority lowering (`783ca9f720`):** Keep holding/reacquiring the permission-slot admission discipline around approval and through actual mutation (`server_fs_write.go:144-164`); if the session's authority is lowered to `AuthorityReadOnly` while an approval prompt is pending, refuse the mutation cleanly even if the prompt was allowed.
- **No regression on in-boundary writes:** Writes targeting inside `Root`, granted `ExtraWriteRoots`, or `ScratchWriteRoot` under `AuthorityWorkdirWrite` for external hosted leads (Claude, Codex, AgY) MUST keep their existing non-prompting behavior; the outside-worktree approval modal fires only when the target falls outside those already-permitted write roots. Existing durable Werk approval behavior stays preserved.
- **No new UI protocol or MCP tools:** Reuse the existing dashboard approval broker, event stream, and card UI (`dashboard-leads.js`, `http.go:532-542`, `runner_events_approvals.go:252-275`). Ensure the approval preview clearly displays the tool (`ws/fs.write` or `ws/fs.edit`) and full target path so the user can verify the outside-worktree destination before approving.
- **Fail closed when no live approval broker is reachable:** Callers without a daemon file-write binding, headless/non-interactive callers, or cancelled/withdrawn/409 approvals MUST fail closed with a clear refusal error and zero filesystem writes.
- **No `capability_grant.go` weakening:** Do not modify `capability_grant.go:223-238` or grant `<cacheRoot>` paths via `ws/agent.grant`.

## Prior Art

- Durable Werk approval broker & loop callback: `agents-plugin-tool/internal/wsagent/werk_loop.go:293-295,364-368`, `agents-plugin-tool/internal/wsagent/werk_approval.go:52-79,111-121`, `agents-plugin-tool/internal/werk/file_calls.go:76-126`.
- Dashboard approval HTTP/event wiring & UI cards: `agents-plugin-tool/internal/wsagent/http.go:532-542`, `agents-plugin-tool/internal/wsagent/runner_events_approvals.go:252-275`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-leads.js:125-159,195-218,244-271`.
- Hosted MCP session binding & record identity fields: `agents-plugin-tool/internal/wsagent/mcp_session.go:274-327,350-380`, `agents-plugin-tool/internal/wsagent/record.go:78-82,98-102,189-193,414-432`.
- MCP write admission & filesystem boundary enforcement: `agents-plugin-tool/internal/mcp/server_fs_write.go:20-164`, `agents-plugin-tool/internal/wsdashboard/fs_model_write_protection.go:48-106`, `agents-plugin-tool/internal/wsfs/files.go:78-177,200-204`, `agents-plugin-tool/internal/wsfs/mutation_target.go:12-49,90-102`.

## Prior Decisions

- 261206-feat-code-mode-shared-fs-and-raw-blobs (2026-12-06, commit): "AGY hosted lead resolver currently yields no common level, so no daemon writes; AGY workers retain launch-level writes." — bearing: contradiction-candidate
- 748124f0f6 (2026-11-24, commit): "Release it before cleanup and before awaiting any approval so the conversation loop can process posture changes and operator answers." — bearing: constrains
- 77fa0cd1e7 (2026-12-05, commit): "No new persistent state; canonicalization only on grant-aware admission." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names agents-plugin-tool/internal/wsagent/mcp_session.go, internal/mcp/server_fs_write.go, internal/wsfs/files.go and dashboard approval surfaces. |
| scope.surface | cross-module | Existing FileWriteSession.Approve crosses wsagent, mcp, wsfs and dashboard; MCP schemas remain unchanged. |
| scope.new_public_symbol | yes | `(3021)` adds a separate outside-target approval callback field on exported `wsfs.FileWriteSession`; call-scoped approved target crosses into `wsfs.Files`. |
| scope.new_type_contract | yes | One canonical approved target must pass from MCP admission into wsfs.Files per call; exact runtime shape unspecified. |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_fs_write_test.go, internal/wsagent/mcp_session_test.go, internal/wsfs/file_authority_test.go and internal/mcp/testdata/tools_golden.json exist. |
| complexity.reuse_points | confirmed | wsagent/exec_seams.go ApproveExec/execAnswers daemon-owned prompt broker (`(3022)`); wsagent/werk_approval.go requestApproval; wsagent/http.go AnswerApprovalWithNonce; wsdashboard/assets/dashboard-leads.js apCard; wsfs/mutation_target.go pinForWrite. |
| complexity.side_effect_risk | high | Approval permits filesystem mutation outside existing session boundaries. |
| risk.correctness | high | Single-target scope, authority lowering and path replacement must remain enforced across asynchronous approval. |
| risk.fit | moderate | `(3020)`/`(3021)` settle the ws/do approval-cache, Werk explicit-approval, and AgY fail-closed mismatches; a new callback still threads through admission alongside the existing `Approve`. |
| risk.test | high | Requires concurrent cancellation, authority lowering, stale approval and filesystem replacement coverage across four packages. |
| risk.security_or_contract | high | New approval admission crosses the existing write boundary while preserving daemon, credential and Git metadata guards. |

## Phases

### Phase 1: Wire outside-worktree one-shot approval for top-level interactive hosted leads

#### Goals

1. **Identity-gated dashboard approval callback for top-level interactive hosted leads (`agents-plugin-tool/internal/wsagent/mcp_session.go`, `agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/werk/`, `agents-plugin-tool/internal/wsdashboard/`)**
   - Define and enforce the explicit top-level interactive lead gate `rec.Lead && rec.Parent == nil && rec.CompanionRole == ""`.
   - Install the separate outside-target approval callback (per `(3021)`; not `binding.Approve`) in `bindExternalLeadMCP` (`mcp_session.go:285-327`) and in the durable Werk lead path (`mcp_session.go:371-380`, alongside its existing `Approve`) so every eligible top-level interactive hosted lead whose live authority is `AuthorityWorkdirWrite` (Claude, Codex, Werk; AgY stays fail-closed per `(3020)`) can emit a daemon-owned dashboard `ApprovalRequest` (per `(3022)`), wait for user `allow`/`deny` via `/agents/<id>/approvals/<request-id>` (`AnswerApprovalWithNonce`) or context cancellation, and withdraw the prompt on return.
   - Ensure spawned child workers (`rec.Parent != nil`), companion sessions (`rec.CompanionRole != ""`), and unhosted/standalone bindings do NOT receive an outside-worktree approval callback.

2. **Pre-approval classification & one-shot per-call outside-worktree write admission (`agents-plugin-tool/internal/mcp/server_fs_write.go`, `agents-plugin-tool/internal/wsfs/files.go`)**
   - In `callFSWrite` / `admitFileWrite` (`server_fs_write.go`), after validating authority (`AuthorityWorkdirWrite`) and after evaluating the post-scratchpad in-boundary roots (`Root`, `ExtraWriteRoots`, `ScratchWriteRoot`). The blocker sets `ScratchWriteRoot` in `callFSWrite` after `admitFileWrite` returns, so the outside-target check cannot live in the existing `Approve` branch: it runs once all three roots are filled, then releases the permission-slot hold, prompts, and reacquires. Extract one exported `wsfs` classifier with `Files.writable`'s exact guard order (`.git` lexical -> `NewModelFileWriteProtection` -> `realPath` -> `.git` canonical -> root comparison) that returns hard-denied / in-boundary / outside-target, and have `Files.writable` itself reuse it so the pre-prompt check and the mutation-time check cannot drift:
     - If the target is inside an already-permitted root, preserve existing behavior (external hosted leads proceed without prompting; durable Werk leads preserve existing approval behavior).
     - If the target falls outside permitted write roots:
       - First run non-overridable hard-denial checks (`.git` lexical/canonical protection, `NewModelFileWriteProtection` for daemon state/credentials, symlink escape checks). Refuse immediately with zero approval prompt if any hard guard rejects the path.
       - If the caller is not an eligible top-level interactive lead with a live outside-target approval callback, refuse immediately (preserving existing outside-worktree error behavior).
       - Otherwise invoke the outside-target approval callback, ignoring the `ws/do` approval cache and Werk explicit approvals per `(3021)` (pausing inner timer, showing tool name and full resolved target path in the approval preview, and honouring context cancellation / denial / `409` withdrawal).
       - Upon `allow`, re-verify live authority under the admission lock (refusing if lowered to `AuthorityReadOnly`), re-check non-overridable guards, and pass a **call-scoped one-shot approved target** (never appended to `ExtraWriteRoots`) into `wsfs.Files` so `Files.writable` admits **only that single canonical target path** for this call while keeping `.git`, symlink/reparse-point refusal, `NewModelFileWriteProtection`, and directory-handle mutation pinning (`wsfs/mutation_target.go`) fully enforced.
   - Ensure subsequent `ws/fs.write` or `ws/fs.edit` calls to the same outside-worktree path or sibling paths in the same directory require fresh approval (no cached or session-wide outside-worktree grant).

3. **Approval preview clarity & regression safety (`agents-plugin-tool/internal/wsdashboard/`)**
   - Verify the existing dashboard approval card (`dashboard-leads.js:125-159`) clearly surfaces the tool (`ws/fs.write` / `ws/fs.edit`) and full outside-worktree target path for external hosted lead requests, and cleanly clears cards on `allow`, `deny`, `409` conflict, or session cancellation.

#### Verification

- **Unit & integration tests (targeted Go packages `./internal/wsfs`, `./internal/mcp`, `./internal/wsagent`, `./internal/werk`, `./internal/wsdashboard`):**
  - **Top-level interactive hosted lead (`rec.Lead && rec.Parent == nil && rec.CompanionRole == ""`) under `AuthorityWorkdirWrite`:**
    - `ws/fs.write` and `ws/fs.edit` to an outside-worktree path trigger `ApprovalRequest` with tool + target path; on `allow`, the single file mutation succeeds.
    - A second `ws/fs.write`/`ws/fs.edit` to the **same** outside-worktree path or a sibling path in the same parent directory triggers a **new** `ApprovalRequest` (verifying one-shot scope per `(2680)=a` and zero mutation of `ExtraWriteRoots`).
    - On `deny`, `409` withdrawn/stale response, or context cancellation, the call returns an error and writes nothing.
    - If session authority is lowered to `AuthorityReadOnly` while approval is pending, even an `allow` response results in refusal with zero filesystem write (`783ca9f720`).
    - Inside-worktree, `ExtraWriteRoots`, and `ScratchWriteRoot` writes on external hosted leads still proceed without prompting.
    - Inside one `ws/do` script, an outside-target write after an approved (or prior outside-target approved) inner write still triggers its own `ApprovalRequest` (`(3021)`); a durable Werk lead with an explicit/session mutation approval still gets the outside-target prompt, and exactly one prompt per outside-target call.
    - An AgY top-level lead (no resolved common authority) is refused with zero `ApprovalRequest` (`(3020)`).
    - Durable Werk lead: an allowed outside-target write records and mutates with exactly one prompt; a restart while the outside-target prompt is pending re-asks the call (pending marker written before the prompt), and a restart after allow but before dispatch never replays the write (`approval_pending` / `approval_dispatch` barriers).
    - A permission-mode change (including one that makes exec calls immediate), exec cutover, or process-answer clear while an outside-target prompt is pending neither admits nor drops it; the preview carries tool + canonical target path and no raw full `fs.write` content.
  - **Non-eligible callers (strictly refused without prompting):**
    - Spawned child worker (`rec.Parent != nil`, `workdir-write`) attempting an outside-worktree write is refused immediately with zero `ApprovalRequest`.
    - Companion session (`rec.CompanionRole != ""`) attempting an outside-worktree write is refused immediately with zero `ApprovalRequest`.
    - Unhosted/standalone caller without a live approval broker is refused immediately.
  - **Non-overridable hard guards (refused before prompting AND enforced on mutation):**
    - Outside-worktree `.git/config` (and symlink pointing into `.git`) is refused immediately with zero `ApprovalRequest`.
    - Daemon state (`<cacheRoot>/dashboard/...`) and provider credential paths matched by `NewModelFileWriteProtection` are refused immediately with zero `ApprovalRequest`.
    - Symlink/reparse-point target escaping to a protected path or parent swap (TOCTOU) is rejected by `wsfs/files.go` + `wsfs/mutation_target.go`.
  - **Regression:** Existing `wsfs`, `mcp` (including scratchpad tests from `261210-feat-session-shared-scratchpad-dir` and `tools_golden`), `wsagent`, `werk`, and `wsdashboard` approval tests pass cleanly with `-race`.

### Result (6465692666) - 2026-12-11

**Landed** (`b30bfca530..6465692666` on `impl/develop/plot-duh-yarn`):

- `8ec7c3f5e6` wsfs: `Files.ClassifyWrite` returns `WriteTargetDenied` / `WriteTargetInBoundary` / `WriteTargetOutside`. `Files.writable` reuses the same internal `classifyWrite`, so the check before the prompt and the check at mutation time share one guard order and cannot drift. `Files.ApprovedOutsideTarget` admits exactly one canonical target under workdir-write. It never admits a sibling, parent or child, and it never gets past the `.git`, Protection or link guards. Added `FileWriteSession.ApproveOutside`; when it is nil, the write is refused without a prompt.
- `175ad3d4e2` mcp: `admitFileWrite` classifies a workdir-write call when `ApproveOutside` is wired.
  - Denied: refused with zero prompts.
  - Outside: the admission hold is released and the ws/do inner timer paused, then `ApproveOutside` prompts. It never reads or sets `doCall.approved`/`refusal` and never calls `binding.Approve`.
  - On allow: the hold is reacquired and ctx and live authority re-checked. Read-only or revoked refuses; full proceeds with no approved target.
  - The target is then re-classified. Denied refuses, InBoundary proceeds, and a changed canonical target refuses. Otherwise the exact target goes to `Files.ApprovedOutsideTarget` for the mutation, under the held authority.
- `d9a7202ac0` werk: `Agent.ApproveOutsideFileCall` follows `permitMutation`'s barrier order: `approval_pending` (skipped on reask), ask, ctx and read-only re-check, `approval_dispatch`. It then marks the direct call explicit, or only that one inner call (`innerApproved`), so `recordMutation` admits it once. It never consults a prior `active.explicit` to skip the prompt.
- `c4a72aecee` wsagent: added a daemon-owned `outsideWriteAnswers` registry and `conv.approveOutsideWrite`.
  - Request ids are `fswrite-<hex>`. The preview is bounded to `{file_path, tool: ws/fs.*, bytes | edits}` with no raw content.
  - The prompt is withdrawn when the call's ctx ends. Answers arrive through `/agents/<id>/approvals/<id>` via `answerApproval`.
  - `daemonOwnedApproval` classifies the prompt in `clearApprovals` (`daemonApprovalsOnly`), the exec-cutover sweep, the AgY bypass sweep and both companion-permission loops. `recheckExecApprovals` still settles exec prompts only.
  - `Record.topLevelInteractiveLead()` (`Lead && Parent == nil && CompanionRole == ""`) gates installation in `bindExternalLeadMCP` and `bindDurableMCP` (Werk goes through `outsideFileCallApprover`). Children, companions and unhosted bindings get no callback.
  - The dashboard card renders through the existing `approvalText`; a railscript check was added and no JS changed.
- `618de69406` (lite performance review fix): `Files.LexicallyInBoundary` lets the mcp classifier skip its filesystem pass for paths that lie under a write root as written. Ordinary in-worktree writes pay no extra Protection or EvalSymlinks scan. A worktree path that leaves the roots only through a link is still refused at mutation, with zero outside prompt.
- `6465692666` (lite correctness review fix): Werk `invoke` now defers a correlated direct `fs.write`/`fs.edit` at workdir-write to admission. There it gets `ApproveFileCall` for an in-boundary target or the outside prompt otherwise, so an outside-target call gets exactly one prompt, per (3021). Read-only refusal and the full-authority, ws/do script, exec launch and uncorrelated paths are unchanged.

**Verification** (Home Mac, `WS_*`/`WERKSCHAFT_*` stripped):

- `go vet ./internal/{wsfs,mcp,werk,wsagent,wsdashboard}` and `go build ./...`: pass. gofmt is clean on the changed files.
- `go test -race ./internal/wsfs`: ok.
- `go test -race -timeout 30m ./internal/mcp`: ok at `175ad3d4e2` (1712s). Re-run at HEAD with `-timeout 40m`: ok (1418s).
- `go test -race ./internal/werk`: ok at HEAD (28.1s). The new `direct_file_approval_test.go` drives `invoke` → correlated admission and asserts one prompt for outside writes, edits and reask, plus the in-boundary, read-only and full-authority cases.
- `go test -race ./internal/wsagent`: ok at HEAD (367s).
- `go test -race -run 'Rail|Approval' ./internal/wsdashboard`: ok.

**Decisions:**

- Werk direct file calls at workdir-write now ask at admission instead of before dispatch. The ticket's single-prompt rule needs this, and the admission hook `ApproveFileCall` already existed with the same barriers.
- After an outside approval, full authority proceeds without an approved target. A re-classification that becomes InBoundary proceeds, and a changed target refuses.
- A worktree link pointing outside the roots is refused without an outside prompt. This is the lexical prefilter, and it is consistent with the rule that symlink escapes stay rejected.
- The preview reuses the existing `approvalText` (file_path, tool, byte or edit count), so no dashboard JS changed.

**Omitted / residual:**

- No end-to-end test through a live hosted process and the dashboard HTTP. Coverage is per layer: the mcp server with fake bindings, werk through `invoke`, and the wsagent conv broker and binding gate.
- Werk restart behaviour is checked at the store level (OpenStore reload of the pending and dispatch barriers), not through a full recovered turn.
- No dedicated test for provider-credential paths. The daemon-state path (`<cacheRoot>/dashboard`) is covered.
- Earlier full-suite runs under heavy machine load produced unrelated failures that changed from run to run:
  - wsagent: same-second expiry, `git rev-parse` "not a git repository", a `git` forkExec hang that stalled the suite into its 30m timeout, and one DATA RACE in `TestSwitchHarnessDurableRollbackPersistsDeferredRecordUpdate`, which passes 5/5 in isolation.
  - wsdashboard: races at `lock_history.go:141` between companion tests and `loadLockProfiles`, plus a missing generated rig-studio asset.
  - None of these stacks reference this diff. The final full wsagent run at HEAD passed.
