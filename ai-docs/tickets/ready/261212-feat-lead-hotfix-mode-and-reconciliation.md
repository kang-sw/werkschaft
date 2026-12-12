---
title: "긴급 핫픽스 모드(/lead-hotfix) 워크플로우 · 분대장 주도 브랜치 격리 · 종료 정산 및 리뷰 스윕"
blocked-by:
  - 261212-feat-worktree-squad-leader-and-star-deprecation
related:
  261212-feat-worktree-squad-leader-and-star-deprecation: hard implementation prerequisite; Squad Leader role and <ws:squad> live context foundation
  261212-feat-review-watermark-non-blocking-immediate-sweep: coordinate review scheduling without weakening mandatory hotfix exit coverage
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f9b4cc7dc1752bc3
sage-review-completeness-reviewed: f9b4cc7dc1752bc3
---

# Lead hotfix mode and reconciliation

## Background

Track A feature: support rapid live-incident and performance-regression fix cycles in one explicitly approved lead session. Normal maximum delegation is useful for ordinary work but adds avoidable handoffs during repeated inspection, edit, build, test, and local reload cycles. Hotfix mode temporarily permits that direct work while isolating accumulated commits, keeping peer leads informed, and paying the review and regression debt at exit.

Build directly on `261212-feat-worktree-squad-leader-and-star-deprecation`. That prerequisite is absent from this checkout at source baseline `0bb960cc972e7f872b9b9cc7c9f742a940b33cff`; no Squad Leader implementation is assumed present. The prerequisite ticket is `todo` on parallel branch `impl/develop/ticket-worktree-squad-leader`, readable via `git show impl/develop/ticket-worktree-squad-leader:ai-docs/tickets/todo/261212-feat-worktree-squad-leader-and-star-deprecation.md`; its implementation has not landed (pending 261212-feat-worktree-squad-leader-and-star-deprecation). Lead-relayed confirmed prerequisite contract (2026-12-12): every worktree has a Squad Leader regardless of Parallel Worktree Mode (prerequisite (3738)=a), and Squad Leader context reaches top-level leads as a self-contained `<ws:squad>...</ws:squad>` block carrying behavioral guidance with `role="leader"` or `role="member"`, re-emitted per compaction epoch and on change; there is no static conditional section in the lead workflow manual. Inspect its landed form before implementation.

The current global delegation preference is not a session escape hatch, and the existing parallel-worktree boolean is not a Squad Leader record. Hotfix mode is derived from the Squad Leader role plus the worktree checkout's branch, not from a new override or a persisted hotfix record.

## Decisions

All owner choices below are settled; implementation mechanism details must preserve them.

1. **(3724)=a — /lead-hotfix plus explicit entry approval.** Provide the `/lead-hotfix` command/playbook. Either the user invokes it explicitly or the lead proactively proposes it when rapid live-incident/performance-regression cycles justify temporarily relaxing maximum delegation. Both paths require explicit user approval before the lead creates or switches to the hotfix branch. Invocation alone is not approval. The playbook is lightweight: approval, branch entry by the Squad Leader, direct work, then the mandatory ordered exit; the daemon performs broadcast and posture changes. Shipped guidance is downstream-first and host-neutral.
   - Rejected: automatic or silent entry without approval; generic `/lead-sprint` naming.
2. **(3725)=a and (3735)=a, with the lead-relayed owner simplification (2026-12-12) — stateless, branch-driven hotfix mode led by the Squad Leader.**
   - **Single source of truth:** a worktree is in hotfix mode exactly while its checkout HEAD is on `hotfix/<orig>`. There is no persisted hotfix state record, no pending/active/cleared state machine, and no pinned hotfix owner session.
   - **Entry:** after explicit approval, the worktree's Squad Leader creates or resumes `hotfix/<orig>` from `<orig>` and switches the checkout to it. A non-leader (`role="member"`) proposes handing off to the Squad Leader or runs an isolated hotfix in a pooled worktree without mutating the shared checkout.
   - **Daemon broadcast on entry:** when the daemon observes the checkout HEAD entering `hotfix/<orig>`, it immediately re-triggers the `<ws:squad>` delivery for every active top-level lead of that worktree, using the prerequisite cadence: live non-replacing steer for running leads, next-turn delta for idle ones, no idle wake. The block carries a hotfix addendum:
     - `role="leader"` with `hotfix="hotfix/<orig>"`: delegation posture is relaxed for this leader, permitting direct inspection, editing, builds, tests and local reload on the checkout; reminds it to merge `hotfix/<orig>` into `<orig>` before deleting it and to run the mandatory exit.
     - `role="member"` with `hotfix="hotfix/<orig>"`: hotfix mode is active; hold every merge from the worktree's shared checkout and continue your own work until it ends (exact text: Decision 7, (3749)=a).
   - **Leader change mid-hotfix:** stays stateless. The new leader receives the leader addendum and relaxed posture; the demoted lead returns to the member addendum and normal posture.
   - **Daemon broadcast on exit:** when the checkout HEAD leaves `hotfix/<orig>` (back to `<orig>`), the daemon re-triggers `<ws:squad>` with `hotfix-event="ended"`. The leader's normal delegation posture is restored, with a reminder of the mandatory exit obligations; members are told merges targeting `<orig>` may resume.
   - Keep `<orig>` itself free of direct hotfix commits; it receives them only through exit integration.
   - Rejected: (3735)=b, allowing non-leaders to switch the checkout; project/global delegation overrides that leak into other sessions; a persisted hotfix state record, two-step pending/active publication and owner-session pinning (superseded by the owner simplification); a mailbox-only serial-mode fallback (superseded by prerequisite (3738)=a).
3. **(3726)=a and (3735)=a — mandatory ordered exit.**
   1. **Merge-before-delete:** integrate accumulated `hotfix/<orig>` commits onto `<orig>`. Fast-forward when `<orig>` has not advanced; otherwise use a clean merge or resolve conflicts before proceeding.
   2. **Cleanup and checkout restoration:** delete the temporary branch only after its commits are safely integrated on `<orig>`, and restore the checkout to `<orig>`. Honor Git's requirement to leave a branch before deleting it; this does not permit deletion before integration.
   3. **Posture restoration and peer notice:** happen automatically through the `hotfix-event="ended"` broadcast when the checkout leaves `hotfix/<orig>` (Decision 2).
   4. **Full range review and regression follow-up:** immediately run a full range review sweep covering the hotfix commits on `<orig>`; record and run follow-up regression tests and measurements for the fixes. Bootstrap or debt-reset skipping is forbidden on hotfix exits.
   - Rejected: optional/ad hoc cleanup, deleting before integration, skipping the sweep through bootstrap/debt-reset.
4. **T0 patch-compatible.** New `<ws:squad>` hotfix attributes and bundled playbook/skill additions are additive. Old binaries ignore unknown additions and continue their existing behavior; no schema bump, wire break, changed old-call meaning, or previous-version lockout. Verify both read and write directions. Do not call unrecoverable whole-object field loss T0.
   - Rejected: widening a global setting to simulate session isolation; a T3 boundary or minor bump for this feature.
5. **(3743) [technical] — Exit sweep range and coordination with immediate sweeps.** Step 4 is an explicit-range review through the existing review-section contract, never a generic watermark handoff. Base: the committed frontier head when one exists and is an ancestor-or-equal of the hotfix fork point, otherwise the fork point; an absent ledger uses the fork point. Head: the integration result on `<orig>`, extended through repairs. If an official immediate sweep (related `261212-feat-review-watermark-non-blocking-immediate-sweep`, A2) is in flight on the track, the exit sweep waits for it to stamp or stop, like that ticket's release gate, then recomputes the base; a stopped sweep awaiting the user is surfaced as explicit hotfix review debt rather than an indefinite block. Exit steps 1–3 never wait on review. When the frontier already reaches or passes the integration head, the hotfix range is still reviewed and its verdict recorded without a clearing stamp the ordering guard would refuse; no bootstrap is issued.
   - Pinned head: `ended` lets members resume merges into `<orig>` before the sweep, so the exit sweep reviews at the integration head in a pooled checkout rather than the moving track checkout. Where the related ticket's A2 snapshot form has landed, use it: `Stamp: return`, lead-landed stamp. While the exit sweep runs, it holds the track's one-in-flight sweep slot by writing the related ticket's in-flight whiteboard record, so other leads' new immediate-sweep handoffs launch nothing until it stamps or stops.
   - Non-track `<orig>`: `review.stamp` accepts only the configured review track. When `<orig>` is not the track, review `<fork point>..<integration head>` as a full range review without a clearing stamp and report the verdict at exit. The commits reach the ledger through the track's normal flow when `<orig>` is later merged there.
   - Diverged frontier (neither ancestor nor descendant of the fork point): treat it like A2's `review_watermark_diverged`. Still review the range, report explicit hotfix review debt and stop; never bootstrap.
   - Rejected: waiting for a generic handoff to cover the hotfix (may never fire, or stops at a snapshot); starting at the fork point when the frontier is older (the stamp guard refuses gapped stamps).
6. **(3742)=ok, owner directive — single stateless `<ws:squad>` renderer.** Extend the prerequisite's single stateless renderer (named, for example, `GetCurrentSquadMsg(changing)` in owner discussion; use whatever name actually lands) as the sole source of `<ws:squad>` content. It reads the live leader and the live checkout `hotfix/<orig>` state at render time. Trigger it only on session start/compaction restore, Squad Leader change, and hotfix branch entry/exit. Prefer simplicity and current accuracy over deduplication machinery: an occasional duplicate injection is acceptable; the latest injection must carry the exact current truth.
   - Rejected: a separate hotfix renderer or cached hotfix snapshot; elaborate delivery-deduplication state machines for hotfix changes.
7. **(3742)=ok — locked exposure sites and prose.** Use this text verbatim; any change reopens (3742).
   - Skill shim `agents-plugin-wsflow/skills/lead-hotfix/SKILL.md` is the single source for both the standalone skill catalog and the dashboard `/` slash-command list:
     - `name: lead-hotfix`
     - `description: Use when the user invokes /lead-hotfix or asks to enter an urgent live-system debugging or hotfix sprint where delegating every read and command adds unacceptable latency, or to exit and reconcile an active hotfix branch. Requires explicit user approval before switching the root checkout to hotfix/<orig>, and enforces merge-before-delete plus full range review reconciliation on exit.`
   - Lead workflow manual trigger line, directly under the `lead-tune` line in canonical `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (line 121 at `9cb7672fda`), rendered through the namespace variables so hosted leads can discover and load it:
     - ``- Urgent live-system debugging or hotfix sprint on the root worktree (propose only when delegation latency is genuinely blocking; never enter without explicit user approval) → `{{.SkillNamespace}}:lead-hotfix` (`{{.McpNamespace}}/playbook.read(name: "lead-hotfix")`).``
   - Workflow guide `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` ((3748), amending (3742) for this line only): insert `lead-hotfix` inside the existing multi-line "Other lead skills" item (lines 35–39 at `9cb7672fda`). Every existing skill and description stays; the item's tail becomes:
     - ``... `lead-audit-doc` (fresh-reader document audit), `lead-hotfix` (urgent live-system hotfix sprint), and `lead-coauthor-paged-document` (paged document co-authoring).``
     - Rejected: the originally locked single-line replacement, which would drop four skills or break the markdown.
   - Playbook `agents-plugin-wsflow/rsrc/lead-hotfix/lead-hotfix.md` body (exit step 2 already follows Decision 8):

     ````markdown
     # Lead Hotfix Mode (/lead-hotfix)

     Use only for urgent live-system debugging or hotfix sprints where delegating every read and command through subagents adds unacceptable latency.

     ## Entry
     1. Require explicit user approval before switching the root worktree to a hotfix branch (whether user-invoked or lead-proposed).
     2. Only the worktree's Squad Leader (`role="leader"` in `<ws:squad>`) switches the root checkout. If you are a peer lead (`role="member"`), either ask the Squad Leader via `{{.McpNamespace}}/mailbox.send` or run the fix in your own pooled worktree.
     3. On approval, check out a new branch `hotfix/<orig>` from the current root branch `<orig>`. Entering `hotfix/<orig>` automatically notifies all active leads in this worktree via `<ws:squad>`, relaxes your delegation posture for the hotfix, and asks peer leads to hold merges targeting `<orig>`.

     ## Exit & Mandatory Reconciliation
     1. Verify all hotfix changes are cleanly committed on `hotfix/<orig>`.
     2. While still on `hotfix/<orig>`, capture the fork point and integrate with `<orig>` first (fast-forward `<orig>`, or merge `<orig>` into `hotfix/<orig>` then fast-forward `<orig>`), then check out `<orig>` and delete `hotfix/<orig>` without force. Leaving `hotfix/<orig>` automatically restores normal delegation posture and notifies peer leads via `<ws:squad>` that merges may resume.
     3. Immediately run a full range review sweep (`/lead-review`) covering the hotfix changes on `<orig>` — **never** use a debt-reset bootstrap stamp to bypass it.
     4. Capture any skipped regression tests, perf measurements, or cleanup as explicit follow-up work before considering the hotfix finished.

     ## Entry and Exit Details
     - Enter only from an attached local branch `<orig>` that is not itself under `hotfix/`; otherwise stop and report.
     - If `hotfix/<orig>` already exists (an interrupted earlier hotfix), resume it with `git switch hotfix/<orig>` instead of creating it.
     - After switching, confirm the `<ws:squad>` hotfix addendum arrived. If it did not, treat relaxed posture as unavailable: report it and keep normal delegation.
     - Integrate with direct Git (`git fetch . hotfix/<orig>:<orig>` after the fast-forward check), not `{{.McpNamespace}}/git.merge` into `<orig>`, which switches the checkout first.
     - Before deleting `hotfix/<orig>`, record `<fork point>..<integration head>` in your agenda or whiteboard.
     - Sweep base: the review frontier head if it is an ancestor of the fork point, otherwise the fork point. If an immediate review sweep is in flight, wait for it to stamp or stop, then recompute. Review pinned at the integration head.
     - If `<orig>` is not the review track, or the frontier has diverged, still review the range but land no clearing stamp; report the verdict or the remaining debt to the user.
     - Run, not just list, the regression tests and measurements for the fixes.
     ````

     The `## Entry and Exit Details` subsection ((3750)) is appended after the locked steps, which stay word for word; it governs the details those steps leave open (Decisions 2, 5, 8 and 9).

   - `<ws:squad>` hotfix addendum lines, produced only by the Decision 6 renderer:

     ````text
     [active hotfix="hotfix/<orig>", role="leader"]
     Hotfix mode is active on `hotfix/<orig>` (base: `<orig>`): delegation posture is relaxed so you may inspect files, edit, build, and run commands directly on the root worktree. When finished, integrate `hotfix/<orig>` into `<orig>` before switching back and deleting it, then run mandatory exit reconciliation.

     [active hotfix="hotfix/<orig>", role="member"]
     Hotfix mode is active on the root worktree (`hotfix/<orig>`, managed by the Squad Leader): hold every merge from this worktree's shared checkout (merges switch that checkout) and continue your own work until hotfix mode ends; use a pooled worktree if a merge cannot wait.

     [ended hotfix-event="ended", role="leader"]
     Hotfix mode ended (`<orig>` restored): normal delegation posture is back in effect. Complete mandatory exit reconciliation (full range review sweep and regression follow-up) if not yet done.

     [ended hotfix-event="ended", role="member"]
     Hotfix mode ended on root (`<orig>` restored): normal merge handoffs targeting `<orig>` may resume.
     ````

     The member active line follows (3749)=a: `git.merge` switches the shared checkout to its target and does not switch back (`agents-plugin-tool/internal/mcp/git_merge.go:398,462–475`), so any member merge there would end hotfix mode falsely. This is guidance only (Decision 11). Rejected: (3749)=b, a server-side `git.merge` refusal; (3749)=c, accepting the hazard.

     "Root checkout" and "root worktree" in this locked prose mean the worktree's shared checkout, as opposed to a pooled worktree, not the repository's main worktree (Decisions 2 and 9). The bracketed selector lines are labels in this ticket, not rendered text. `<orig>` is substituted with the actual branch name, and playbook `{{.McpNamespace}}` renders per host.
8. **(3744) [technical] — Exit Git sequence.** While the checkout is still on `hotfix/<orig>`, capture the fork point `merge-base(<orig>, hotfix/<orig>)` and the hotfix head. If `<orig>` is an ancestor of the hotfix head, fast-forward the `<orig>` ref without checkout. Otherwise merge `<orig>` into `hotfix/<orig>`, resolving conflicts under the leader's relaxed posture, then fast-forward `<orig>` to that merge. Before deleting, record `<fork point>..<integration head>` on an existing durable lead surface (agenda or whiteboard, not a new hotfix record), so compaction or a crash between deletion and dispatch cannot lose the range. Then check out `<orig>` (the `ended` broadcast fires only after integration has landed), delete the branch without force, and dispatch the Decision 5 sweep. For an advanced `<orig>`, the merge commit's first parent is the hotfix line. If another worktree has `<orig>` checked out, Git's refusal to update it stays a visible stop.
   - Integration uses direct Git under the relaxed posture, never `git.merge` targeting `<orig>`, which switches the checkout to the target first (`agents-plugin-tool/internal/mcp/git_merge.go:398`) — exactly the rejected order below. Fast-forward `<orig>` with an update that refuses a branch checked out elsewhere: `git fetch . hotfix/<orig>:<orig>`, or `git branch -f` after the ancestor check. Never use `git update-ref`, which moves such a branch silently. Raw integration skips `git.merge`'s `require` watermark gate by design: Decision 5's sweep, based at the frontier, pays that debt, and exit steps 1–3 never wait on review.
   - Rejected: checking out `<orig>` first and merging there. That ends hotfix mode before integration lands, so members resume merges into `<orig>` mid-integration and conflict resolution loses the relaxed posture.
9. **(3745) [technical] — Recognition rule.** Hotfix mode holds iff the worktree checkout HEAD is a symbolic ref to local `refs/heads/hotfix/<orig>` and local `refs/heads/<orig>` exists; `<orig>` may contain slashes. A detached HEAD, a missing `<orig>`, or `<orig>` itself under `hotfix/` (nesting) is not hotfix mode; the playbook refuses such entries and reports.
   - Rejected: bare prefix matching. A stray `hotfix/x` without `x` would relax posture with no integration target.
10. **(3746) [technical] — Non-leader pooled path.** A non-leader's pooled-worktree hotfix is ordinary delegated work on a branch outside `hotfix/`, with no relaxation or broadcast, merged back through the normal flow.
    - Rejected: relaxation inside the pool. The stateless rule ties relaxation to a worktree's own Squad Leader, and a `hotfix/<orig>` name there would collide with a later leader entry.
11. **(3747) [announced] — Branch-as-truth consequences.** Any checkout of `hotfix/<orig>` activates the mode, however it happened: a manual or tool switch relaxes the worktree's leader and tells members to hold. The playbook gates only the agent's own switch on approval; the daemon does not authenticate how HEAD moved. Citation: Decision 2's single source of truth leaves no approval record to check. The member merge hold is guidance inside `<ws:squad>`, not a server-side merge refusal, per prerequisite Decision 6 (3734) (informational, no hard server merge refusal) and Decision 4 (no changed old-call meaning).

## Verified Source Surface

All file:line anchors below were re-verified at current HEAD `9cb7672fda` (2026-12-12); they match the original baseline and are not prescribed edit locations. Re-run the searches before implementation; the prerequisite and related review work may change these sites.

| Surface | Current evidence and implication |
|---|---|
| Delegation guard | `agents-plugin-tool/internal/mcp/lead_delegation_gate.go:267` defines the compaction-window nudge; the read/write guard resolves `ItemWorkflowPreferSubagent` with an empty session key at lines 290–292. Disabling only prompt text cannot implement per-session relaxation. Search `leadGateEligible\|leadDelegationNudge\|ItemWorkflowPreferSubagent` across MCP, wsagent and configuration callers. Existing `lead_delegation_gate_test.go` covers inner calls, concurrency, epoch atomicity, default-on errors and zero-I/O paths. |
| Configuration | `internal/wsconfig/scope.go:9` states session > project > repo > global > builtin; `ItemWorkflowPreferSubagent` is explicitly global-only and registered with `RegisterGlobalOnly`. `internal/mcp/config_tuning_catalog.go:59–70` describes that global preference. Do not instruct a session-scoped write to this existing key as though it already worked; hotfix relaxation is a derived overlay, not a config write. |
| Ambient and manual | `internal/wsagent/ambient.go:17` prohibits branch switching in parallel mode; lines 62–78 derive/cache that mode. `internal/wsagent/ambient_epoch.go`, especially `delta`, `compactionAmbientBlock`, steer acceptance and settled-input handling, sends structural changes per context epoch and explicitly revokes known active instructions. `internal/mcp/workflow_manual_render.go:197–198` injects the parallel directive from a fresh state lookup. The confirmed prerequisite contract is a self-contained `<ws:squad>` block with `role="leader"`/`role="member"` (pending 261212-feat-worktree-squad-leader-and-star-deprecation). The existing parallel directive is a separate current surface; the leader's hotfix branch switch must be reconciled with it across live ambient, render and runtime enforcement. |
| Canonical skill/resources | `agents-plugin-wsflow/skills/lead-review/SKILL.md` uses its own `<ws-preload playbook="lead-review">` marker; `rsrc/lead-review/lead-review.md` is a print resource including `review-section`. `agents-plugin-tool/internal/wsrsrc/preload_commands.go:27` discovers own-playbook skill shims, excludes aliases/inline skills and sorts the result. Extend canonical wsflow source and generated/embedded inventories; do not invent a second plugin tree. |
| Review entry | `agents-plugin-wsflow/rsrc/review-section.md:8–9` gives explicit ranges precedence; its Review block makes ranges always full, pins head to the review-track checkout for declared full-suite verification, dispatches `review-handler`, and commits the ledger. Retries retain the original base and extend head through repairs. Reuse this contract for exit. |
| Watermark hazards | `internal/mcp/git_merge.go:346–348` currently diagnoses watermark debt; lines 419–428 record override handling. `internal/wsreview/checkpoint.go:31–40` reads the clearing frontier without bootstrapping; `checkpoint_status.go:185` can propose a debt-reset bootstrap. `ledger.go:135–153` treats pass/concern/bootstrap as clearing, and `BootstrapWith` at line 278 can seed current HEAD. Hotfix exit must never use that reset path to exclude its commits. |
| Peer discovery | `internal/wsdashboard/session_peers.go:15–23` defines the existing JSON peer projection; `WorkspacePeers` at line 50 uses daemon memory and sorts destinations. For ordinary leads it filters child/hidden/unlisted sessions and groups workspace peers; child callers instead see parent/siblings and Rig Studio has an explicit cross-workspace exception (`session_peers.go:113–143`). This is discovery, not the hotfix broadcast channel; `<ws:squad>` is. Retain access control and audience filters. |
| Shared worktree state | `internal/wsstate/parallel_worktree.go`, `SetParallelWorktreeMode`, uses a read-modify-write `map[string]json.RawMessage` to preserve unknown metadata fields; cached readers and Fresh invalidation differ. Hotfix mode adds no field here (Decision 2); this row only bounds what must stay untouched. |
| Ticket references | `internal/wsdoc/tickets_graph.go:250–266` treats an unresolved related stem as a nonblocking CHECK and explicitly allows an unmerged-branch reference. `tickets_verify.go:39–52,95–104` separates advisories from errors. The hard landing dependency is recorded in `blocked-by:`. |

Source paths beginning `internal/` in this table are relative to `agents-plugin-tool/`. Find registration consumers with `rg -n 'PreloadCommands|lead-review|lead-run|playbook' agents-plugin-tool/internal/wsrsrc agents-plugin-tool/internal/wsdashboard agents-plugin-wsflow`; inspect the dashboard slash-command tests and actual catalog builder, embedded package generation and plugin inventory tests. Current source does not provide `lead-hotfix`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_tuning_catalog.go)

If dashboard frontend/assets change, apply the matching dashboard-style, frontend-typescript and live-ui-workflow conventions before editing. Catalog integration alone does not authorize a UI redesign.

- Hard prerequisite: `261212-feat-worktree-squad-leader-and-star-deprecation` must land before hotfix runtime implementation depends on its interfaces; frontmatter `blocked-by:` records this landing gate. Do not fabricate its role or delivery API before it lands.
- Coordinate with `261212-feat-review-watermark-non-blocking-immediate-sweep`. Inspect whichever behavior has landed; generic watermark scheduling must neither block reconciliation indefinitely nor satisfy the hotfix obligation without an actual full sweep.
- Entry approval authorizes the stated mode and branch operation only. It does not waive unrelated destructive-operation, external-message, deployment or release approvals. The `<ws:squad>` broadcast is part of mode operation.
- Relaxation is a derived overlay (`role="leader"` and checkout on `hotfix/<orig>`) on the session's own effective posture. It never writes configuration; losing either condition restores the normal posture at once. Members, other worktrees' leads and child contexts keep their own policy. After compaction or restart the overlay is re-derived from live role and branch facts; nothing persisted can reauthorize it.
- Preserve recoverability: a failed switch leaves the checkout on `<orig>` and hotfix mode inactive. Conflict or cleanup failure retains commit reachability; a surviving `hotfix/<orig>` branch is itself the resume marker. An incomplete review remains explicit debt even after hotfix mode ends. Do not report exit reconciliation/review as complete until its checks actually pass.
- Preserve the fork point and integration head needed to prove the review includes all hotfix commits. A frontier at or beyond those commits cannot shrink coverage; missing ledger cannot justify bootstrapping at the integrated head. Include integration/conflict-resolution changes and extend the review head for repairs.
- No devenv-specific branch names, ticket stems, manual paths or reload scripts in shipped instructions. `<orig>` is the actual user's branch, not a synonym for develop/main. Keep host adapters and standalone capability limits explicit; lack of a `<ws:squad role="leader">` block must not silently authorize a checkout switch.
- Before altering shared/exported contracts, map all callers, aliases and existence readers. Keep hot paths memory-backed and bounded; branch observation and peer awareness use live events, not repeated filesystem/Git polling.

## Prior Decisions

- 11d1135f55 (2026-12-11, commit): "a range review still needs no branch checkout" — bearing: constrains
- 10b98f166c (2026-12-10, commit): "Reuse accepted-send and durable-steer epoch tracking so leads and workers retry rejected delivery, suppress unchanged identity, and re-emit after compaction or metadata changes." — bearing: constrains
- b7e28f0735 (2026-12-01, commit): "Use loop-owned RAM maps for structural ambient delivery rather than repeating the parallel-worktree rule or polling config on each turn." — bearing: supports
- 88c3aebb45 (2026-12-05, commit): "enable ws/mailbox tools and bidirectional peer discovery/wake between Rig Studio AI and active workspace leads while keeping non-mailbox tools blocked and Rig Studio hidden from the lead rail." — bearing: constrains
- 078c8b375b (2026-12-12, commit): "Owner explicitly approved (3704)=a fresh-start debt-reset bootstrap stamp on 2026-12-12" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 1–3: agents-plugin-tool/internal/ and agents-plugin-wsflow/ |
| scope.surface | cross-module | Branch observation, `<ws:squad>` delivery, delegation guard, review ledger and packaged playbooks |
| scope.new_public_symbol | yes | Phase 3 adds lead-hotfix playbook and user-invocable skill |
| scope.new_type_contract | yes | Phase 1 additive `<ws:squad>` hotfix attributes; exact shape pending foundation |
| scope.test_surface | existing | lead_delegation_gate_test.go, ambient/peer/review and preload fixtures; new-file layout unspecified |
| complexity.reuse_points | confirmed | PreloadCommands, ambient epoch accepted delivery, review-section full-range flow, prerequisite `<ws:squad>` cadence |
| complexity.side_effect_risk | high | Checkout switching and branch deletion must preserve reachability |
| risk.correctness | high | Interrupted integration, leader changes and frontier movement can lose coverage or misreport restoration |
| risk.fit | high | Unlanded Squad Leader and immediate-sweep contracts intersect entry/exit ordering |
| risk.test | high | Multi-session isolation, rejected steering and interrupted Git/review paths require deterministic fixtures |
| risk.security_or_contract | high | Explicit approval, derived relaxation and T0 ambient additions must agree |

## Phases

### Phase 1: Branch-derived hotfix mode in `<ws:squad>` and leader posture

Depends on the landed Squad Leader foundation. Implement event-driven observation of each worktree checkout's HEAD, the hotfix recognition rule, the `<ws:squad>` hotfix addendum for leader and members, the `hotfix-event="ended"` broadcast, and the derived delegation relaxation for the leader across direct file access, tool inner calls, execution/build/test/local reload and rendered guidance. Reconcile the existing parallel-worktree branch-switch prohibition with the leader's hotfix switch; preserve it everywhere else.

Acceptance:
- Entering `hotfix/<orig>` re-triggers `<ws:squad>` for every active top-level lead of that worktree: running leads by non-replacing steer, idle leads at their next turn, zero wake calls. Content comes only from the single stateless renderer (Decision 6) reading live leader and branch state; triggers are exactly session start/compaction restore, leader change and hotfix entry/exit. The latest injection always matches current truth, including after a rejected steer or a change racing compaction; an occasional duplicate is acceptable.
- The leader's guard relaxes only while it holds `role="leader"` and the checkout is on `hotfix/<orig>`. A leader change mid-hotfix moves the addendum and relaxation immediately; the demoted lead is back under normal posture on its next guarded call.
- Leaving `hotfix/<orig>` delivers `hotfix-event="ended"`; relaxation ends; members see that merges may resume.
- Two worktrees in one repository and an unrelated workspace prove isolation. Members, child sessions and companion/support sessions are never relaxed. Global/project/repo configuration bytes remain unchanged.
- Edge cases: detached HEAD, `<orig>` missing, nested or slash-containing branch names, HEAD flips during compaction, restart while on a hotfix branch (re-derived and re-emitted), and a daemon or host without the prerequisite capability. None may relax posture or report hotfix mode falsely.
- Hot path: zero file reads, Git spawns or SQLite reads per turn or guard check; observation is event-driven. Record operation counts per entry, exit and unchanged turn.
- Record the actual additive `<ws:squad>` attribute contract and old/new reader evidence. Mechanism and API names are implementation choices.

Verification boundary: focused guard, ambient epoch, Squad Leader, branch-observation and render fixtures, including standalone capability handling. No exit procedure.

### Result (164bdcc0cc) - 2026-12-13

Commits `4eed51bb74`, `3078af0528`, `260a5c9cfc`, `164bdcc0cc` on `impl/develop/slam-oak-skirt` (base `c3ae2de429`).

**Landed:**
- **Spine (`4eed51bb74`):** `SquadView.HotfixOrig` (`wsdashboard/squad.go`), the locked Decision 7 addendum lines as constants plus `squadHotfixLine(role, orig, ended)` (`wsagent/squad_hotfix.go`), and the optional `mcp.HotfixPostureReader{HotfixRelaxed(replyID) bool}` (`mcp/lead_delegation_gate.go`).
- **Event-driven HEAD observer (`3078af0528`, `164bdcc0cc`):** `wsdashboard/squad_hotfix.go` keeps one watch per squad worktree, reconciled after each projection rebuild (`reconcileSquadHotfix`). `wsdirwatch.StartFile` watches the checkout's `HEAD`, with a 25 ms debounce. `parseSquadHotfixHEAD` implements Decision 9: a symbolic ref to `refs/heads/hotfix/<orig>`, with `<orig>` allowed to contain slashes. It rejects nested `hotfix/`, detached HEAD, invalid ref-name syntax, multi-line content and reftable placeholders. Only a candidate spawns one local-only `git rev-parse --verify --quiet refs/heads/<orig>^{commit}` (`GIT_NO_LAZY_FETCH=1`, `GIT_OPTIONAL_LOCKS=0`, 5 s bound). While HEAD names a candidate, `wsdirwatch.Start` also watches the common dir's `packed-refs` and the deepest existing loose-ref directory of `<orig>`. Deleting or recreating `<orig>` therefore re-evaluates without a HEAD change. A watch-identity generation token drops late results from removed watches. A probe overtaken by a queued event is re-evaluated, never published. `Daemon.Close` (`daemon_runtime.go`) joins every worker.
- **Single stateless renderer and delivery (`260a5c9cfc`, `164bdcc0cc`):** `RenderSquadBlockWith(v, recipient, ns, SquadEvents{Leader, HotfixEndedOrig})` (`wsagent/squad.go`) is the only source of `<ws:squad>` content; `RenderSquadBlock` remains a wrapper. The squad digest includes `HotfixOrig`. Entry and exit reuse the prerequisite epoch cadence (live non-replacing steer for running leads, next-turn delta for idle ones, no wake). `hotfix-event="ended"` is derived from the last accepted delivery (`squadDelivery.hotfixOrig`), so a rejected steer retries it. Across a compaction epoch, only that accepted hotfix identity is carried (`compactionAmbientState.hotfixCarry`, `ambient_epoch.go`). The carry yields the ended notice with the current role and never authorization; the active line comes only from live `v.HotfixOrig`.
- **Leader posture overlay (`260a5c9cfc`):** `(*wsagent.Runner).HotfixRelaxed(replyID)` returns true only when the live RAM squad projection is eligible for that session, names it as `LeaderID`, and has a non-empty `HotfixOrig`. `leadDelegationRefusal` checks `gate.hotfixRelaxed` before `gate.armed`, so relaxation never arms or consumes a compaction window. A demoted lead is back under the guard on its next call. `cmd/ws-mcp/dashboard.go` asserts at compile time that the daemon gate's reader implements the extension.
- **Parallel directive (`260a5c9cfc`):** `wsagent.ParallelWorktreeDirective` (`ambient.go:17`) appends "The only exception is the Squad Leader's user-approved hotfix switch to `hotfix/<branch>` and back (/lead-hotfix)." The prohibition is unchanged everywhere else.
- **Tests:** wsdashboard `TestSquadHotfixRecognition`, `TestSquadHotfixRealWorktrees` (two worktrees of one repo plus an unrelated repo; leader change mid-hotfix; exit), `TestSquadHotfixRestartAndOperationCounts`, `TestSquadHotfixRemovalGeneration`, `TestSquadHotfixSupersededProbe`, `TestSquadHotfixOriginalRefEvents` (main and linked worktrees, loose and packed refs, pruned slash-name directories). wsagent `TestSquadHotfixGolden` (wsflow, ws and custom namespaces; escaping), `TestSquadHotfixEpoch` (rejected steer, queued delivery, compaction race, ended carry), `TestSquadHotfixEndedCarryCurrentRole`, `TestSquadHotfixLeadership`, `TestSquadHotfixRelaxed`, `TestSquadHotfixNotifier`. mcp `TestLeadDelegationHotfixDispatch` (direct and inner calls; no window armed; global config bytes unchanged), `TestLeadDelegationHotfixFallback` (member, old reader without the method, nil reader, nil gate), `TestLeadDelegationHotfixIneligible` (child, companion). The synthetic `squadFixture` disables the observer by default so existing file-I/O counters stay exact.

**Additive `<ws:squad>` contract:** `<ws:squad worktree=… role="leader|member" … [hotfix="hotfix/<orig>"] [hotfix-event="ended"]>`. The two attributes are mutually exclusive. Each adds exactly one locked Decision 7 line after the role guidance (writer `wsagent/squad.go:63-66` attributes, `:88-92` lines).

**Operation counts (measured, `wsstate` counters):** entry costs 2 file reads (HEAD, `commondir`) and 1 Git spawn (14 instrumented file operations including ref-watch stat and setup); exit costs 1 read and 0 spawns (2 operations); unchanged projection reads and guard checks cost 0 file operations and 0 spawns. Per turn there are no SQLite reads.

**Directional grade: T0.**
- Nothing is persisted. `HotfixOrig`, the watches, the delivery state and the carry are RAM only. No wsstate, config, meta or ledger field is added, and the dispatch test pins unchanged config bytes. After a restart the observer re-derives from the live HEAD (`TestSquadHotfixRestartAndOperationCounts`), and the epoch re-emits.
- `<ws:squad>` is model-facing ambient text. No Go reader parses it (`rg 'ws:squad'` finds only the renderer). An older daemon never emits the attributes, and their absence means normal posture. The new attributes and lines are additive for hosts and playbooks that predate them.
- The guard's reader extension is optional, discovered by type assertion (`lead_delegation_gate.go:97`). Readers without it, including standalone servers and the nil fallback gate, never relax. No MCP tool, argument or `/mcp` hello field changes.

**Verification (w5090):**
- Pre-repair integrated run at `260a5c9cfc`: FE build, package-asset generation, `go build ./...`, `go vet` (wsagent, mcp, wsdashboard, cmd/ws-mcp) and `go test -run '^$' ./...` all PASS. `go test -race -count=1 -timeout=60m` PASS: wsconfig 24.6s, mcp 809.0s, wsagent 282.6s, wsstate 3.2s, wsdashboard 1960.3s.
- Repair leaf at `164bdcc0cc`: build; vet (wsdashboard, wsagent); dashboard `-run Squad`; agent `-run 'Squad|Ambient'`; each new test in isolation; `GOMAXPROCS=2 go test -race -count=3 -run SquadHotfix` on wsdashboard and wsagent. All PASS.
- Post-repair integrated run at `164bdcc0cc`: FE, generation, build, vet (wsagent, wsdashboard, mcp, cmd/ws-mcp) and the all-package compile PASS. `go test -race -count=1 -timeout=60m` PASS: wsagent 277.6s, wsdashboard 1967.0s. `GOMAXPROCS=2 go test -race -count=5 -run 'Squad|Ambient|Hotfix'` PASS: wsagent 2.8s, wsdashboard 45.4s; wsstate matched no tests. `go test -count=1 -run 'Squad|LeadDelegation|ParallelWorktree' ./cmd/ws-mcp` PASS.
- Known base failures outside this diff: none observed in the selected packages.
- Warnings: 0.

**Review (lite):** `code-review-performance:medium` was clean. `code-review-lite` raised 3 Important findings: a superseded probe could publish; `<orig>` ref transitions were unobserved; the ended notice was lost across compaction. All three were fixed in `164bdcc0cc` by a fresh repair leaf. Lite review has no re-review round.

**Decisions:**
- The overlay lives only in the live `<ws:squad>` block and the delegation guard. No playbook or manual render depends on it, so nothing rendered or persisted can outlive the branch fact.
- Exec, build, test and reload calls have no existing lead guard, so their relaxation is guidance carried by the leader addendum.
- Reftable, unknown HEAD formats, verification failure and ref-watch arm failure all count conservatively as not hotfix.
- Ended history is carried across compaction from accepted delivery state only. It never re-authorizes relaxation.
- The member merge hold remains guidance only (Decision 11); `git.merge` is unchanged.
- Hosts without a daemon squad projection get no `<ws:squad>` hotfix lines and no relaxation.
 ./...` all PASS. `go test -race -count=1 -timeout=60m` PASS: wsconfig 24.6s, mcp 809.0s, wsagent 282.6s, wsstate 3.2s, wsdashboard 1960.3s.
- Repair leaf at `164bdcc0cc`: build; vet (wsdashboard, wsagent); dashboard `-run Squad`; agent `-run 'Squad|Ambient'`; each new test in isolation; `GOMAXPROCS=2 go test -race -count=3 -run SquadHotfix` on wsdashboard and wsagent. All PASS.
- Post-repair integrated run at `164bdcc0cc`: FE, generation, build, vet (wsagent, wsdashboard, mcp, cmd/ws-mcp) and the all-package compile PASS. `go test -race -count=1 -timeout=60m` PASS: wsagent 277.6s, wsdashboard 1967.0s. `GOMAXPROCS=2 go test -race -count=5 -run 'Squad|Ambient|Hotfix'` PASS: wsagent 2.8s, wsdashboard 45.4s; wsstate matched no tests. `go test -count=1 -run 'Squad|LeadDelegation|ParallelWorktree' ./cmd/ws-mcp` PASS.
- Known base failures outside this diff: none observed in the selected packages.
- Warnings: 0.

**Review (lite):** `code-review-performance:medium` was clean. `code-review-lite` raised 3 Important findings: a superseded probe could publish; `<orig>` ref transitions were unobserved; the ended notice was lost across compaction. All three were fixed in `164bdcc0cc` by a fresh repair leaf. Lite review has no re-review round.

**Decisions:**
- The overlay lives only in the live `<ws:squad>` block and the delegation guard. No playbook or manual render depends on it, so nothing rendered or persisted can outlive the branch fact.
- Exec, build, test and reload calls have no existing lead guard, so their relaxation is guidance carried by the leader addendum.
- Reftable, unknown HEAD formats, verification failure and ref-watch arm failure all count conservatively as not hotfix.
- Ended history is carried across compaction from accepted delivery state only. It never re-authorizes relaxation.
- The member merge hold remains guidance only (Decision 11); `git.merge` is unchanged.
- Hosts without a daemon squad projection get no `<ws:squad>` hotfix lines and no relaxation.

### Phase 2: Ordered exit reconciliation and full exit review

Implement the four mandatory exit stages in Decisions through the playbook procedure and any tool support it needs. A surviving `hotfix/<orig>` branch plus Git reachability is the only recovery evidence; resume without reintegrating or deleting unrelated work. Integrate the shared full range review/ledger contract without a hotfix bootstrap escape hatch.

Acceptance:
- Git fixtures cover unchanged original (fast-forward), independently advanced original (clean merge), conflict then resolution, already integrated commits and interrupted exit/retry. Prove hotfix commits are reachable from `<orig>` before branch deletion; deletion is never forced.
- Failed merge/conflict retains the temporary branch; failed cleanup never masquerades as completed restoration. An operation trace shows integration landed, checkout restored with the `ended` broadcast, branch deleted, then the full range sweep dispatched immediately. Tests assert this order, not merely that every operation eventually occurs.
- Existing clear frontier, absent ledger, stale frontier, frontier beyond the fork point, in-flight immediate sweep, and watermark override/advisory each still review every hotfix commit and integration change (Decision 5). Assert no bootstrap/debt-reset operation is issued by hotfix exit.
- A blocked reviewer, failed required suite or unresolved finding remains visible and resumable; no fabricated clear stamp. Re-review retains base and extends head through repairs.
- Run/record regression tests and relevant before/after performance measurements for the actual incident fixes. The workflow carries those obligations through exit rather than treating a successful merge as their evidence. Tests assert they actually run; locked exit step 4's "capture any skipped" wording does not reduce this to listing follow-ups.

Verification boundary: isolated repository integration fixtures plus review dispatch/ledger contracts. No force deletion, release or deployment behavior is added.

### Phase 3: /lead-hotfix packaging, downstream guidance and compatibility

Expose the lightweight workflow via canonical playbook, thin skill shim and dashboard command/catalog path; proactive lead guidance proposes it under the settled incident conditions. Update manifests/generated assets and inventory expectations only where current package contracts require them. Keep both entry approval routes, the leader/member split and strict exit ordering legible in standalone and hosted renders.

Acceptance:
- `lead-hotfix` resolves through skill, preload, resource and dashboard slash-command/catalog contracts; the skill loads its own playbook. Render with `wsflow`, hosted `ws` and a custom namespace without broken literals. The locked prose's literal slash commands (`/lead-hotfix`, `/lead-review`) are allowed, following the `leadDelegationNudge` precedent.
- The Decision 7 shim name/description, manual trigger line and guide line appear verbatim at the stated sites; tests pin them, comparing modulo namespace rendering and whitespace/line-wrap normalisation.
- Downstream-neutrality tests reject repository-specific stems/paths/scripts/branch assumptions; a synthetic downstream repository can follow the workflow using only installed capabilities and declared hooks.
- Existing skills and previous resource names continue to resolve. Read-only old calls and normal delegation behavior are unchanged.
- A directional T0 scenario sheet cites exact implemented lines for new/old reader behavior for every added `<ws:squad>` attribute and packaged resource, absent defaults, and restart/reopen behavior. Assert no new persisted hotfix record exists.
- Run a fresh-reader audit of the shipped procedure and record findings/dispositions.

## Verification and Completion Criteria

Implementers must run tight tests during iteration, then touched-package suites/builds once before handoff, plus a fast all-package compile. Every new test runs independently with isolated HOME/cache/config/temp state and event-driven synchronization.

Routine Go verification uses `ws/exec.locked(profile: "w5090", sync_dirs: [...], sync_mode: "incremental")` with no legacy lane. Never run routine local Go tests. Include `agents-plugin-tool`, `agents-plugin-wsflow`, `.agents`, `.claude-plugin`, `AGENTS.md`, `CLAUDE.md`, `ai-docs`, `scripts` and `.github` in sync scope; include `site` if frontend npm tests are selected. Export remote Go/Node/local-bin PATH and LD_LIBRARY_PATH per machine notes; dash has no pipefail.

Concrete handoff checks (from tooling module unless stated otherwise; narrow package set only when genuinely untouched):
- Focused new hotfix tests and existing guard/ambient/peer/review fixtures, independently filtered with `-count=1`; demonstrate all acceptance matrix rows above.
- `go build ./...` and `go test -run '^$' ./...` for build/compile, then `go test -race -count=1 -timeout=60m ./internal/wsconfig ./internal/mcp ./internal/wsagent ./internal/wsstate ./internal/wsrsrc ./internal/wsreview ./internal/wsdashboard`.
- Bounded concurrency stress for affected ambient/branch-observation/peer code: `GOMAXPROCS=2 go test -race -count=5 -timeout=60m ./internal/wsagent ./internal/wsstate ./internal/wsdashboard`. Add focused cmd/ws-mcp integration coverage if touched; filtered cmd/ws-mcp race runs use `-timeout=30m`, unfiltered `-timeout=60m`.
- Full MCP/dashboard asset prerequisites in the same remote job: `ulimit -n 65536 2>/dev/null || true`, then from tooling root `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py`. Browser catalog changes require `-tags browser` and configured remote Playwright module/browser paths, with no unexplained skips.
- From repo root: `python3 -m unittest discover agents-plugin-wsflow/tests`, then `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`. Regenerate shipped resource manifests using the documented wsrsrc generator when inputs change, then rerun drift checks.
- Retain measured operation counts and regression/performance evidence for incident fixes. Inspect exit status, summaries, warnings and skips; report remaining warning count and platform limitations. Full-repo regression belongs to integration/review CI unless specifically required.

Completion requires the source-cited T0 scenario sheet, entry/exit operation traces, downstream/packaging checks, passing touched-scope verification, actual full-range review evidence and regression follow-up evidence. This ticket does not authorize release or silently accept review debt.

## Technical Gaps for Dual Sage

- Squad Leader prerequisite is unmerged/absent here: verify its final role, `<ws:squad>` delivery cadence and extension hook against Decision 2 before implementation.
- Current delegation preference is global-only and the guard resolves without session context. The derived leader overlay needs memory-backed role and branch facts at guard time; its exact plumbing is an implementation choice recorded in the Phase 1 Result with T0 evidence.
- No daemon-side observation of worktree checkout HEAD is verified in this checkout. Implementation must locate or add an event-driven source (no polling) and reuse whatever the prerequisite lands.
- Current require-mode watermark guidance explicitly offers debt-reset (`checkpoint_status.go:183–185`). The related ready ticket retains explicit `require`, debt-reset recovery, and adds a one-in-flight serial/parallel sweep contract and stamp ordering guard (its Decisions A1–A3); these are planned, not landed here. Decision 5 (3743) settles the exit-sweep range and in-flight coordination; verify it against whichever form of that ticket has landed (pending 261212-feat-review-watermark-non-blocking-immediate-sweep).
