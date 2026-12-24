## Run ({{.SkillNamespace}}:lead-run)

<!-- ws:delegation=on -->
Execute one ticket per cycle: the worker implements and verifies while the lead edits no source. `## Delegate`'s trivial-ticket exception applies.
<!-- /ws:delegation -->
<!-- ws:delegation=off -->
Execute one ticket per cycle: with `workflow.prefer_subagent` off, you may implement and verify the ticket directly on its `impl` branch or delegate to a worker below. Direct implementation keeps every Run, ticket, review, authority, and merge gate in force: run `tickets.query` and blocker/Route Facts checks, acquire the ticket lease on the base branch, implement and verify on the ticket's `impl` branch, obtain an independent read-only review before `tickets.close` (`done`) on code-bearing changes (never self-review or bypass a refused close with raw `git mv`), record `### Result`, and land via `{{.McpNamespace}}/git.merge` under the same approval and review gates. `## Delegate`'s trivial-ticket exception still applies.
<!-- /ws:delegation -->

### Select

Named ticket wins; else **Bundled launch** `ticket-selector`, authority: "read-only" (pass `not-assigned` if given; respects `blocked-by:` and leases). On `stop`, report why; on `ready/ empty`, relay `backlog:`/`backlog_omitted:`, propose Ticket, and stop.

<!-- ws:delegation=off -->
When working directly, you may inspect the `ready/` queue with `{{.McpNamespace}}/tickets.query` yourself instead of launching `ticket-selector`, keeping the same `blocked-by:`, lease, and empty-queue stop rules.

<!-- /ws:delegation -->
### Spawn

1. `{{.McpNamespace}}/tickets.query(ticket_stem, format: "json")`: stop on `dispatch_blocked`. On `blocked_headings`, read `## Blocked` and treat as blocking only if still current: report/stop for a named ticket, or drop a queue-selected ticket and return to Select (report all blockers and stop if none remain). Warn/confirm if assigned elsewhere unless `not-assigned` was passed. Missing/incomplete Route Facts → capture the current Git branch before dispatch and pass it as the explicit commit branch to **Bundled launch** `ticket-handler`, authority: "workdir-write", operation `populate-facts` (handler owns the grounding commit on that named branch — do not infer a worker `impl` branch; handle `decisions`/`blocked` via `## Ticket`), then re-query once; stop if still missing or incomplete.
2. Pick tier/scale via `### Risk Rubric` if in context (`risk.*` = hints); else **Bundled launch** `ticket-classifier`, authority: "read-only", with `Ticket: <path> (stem <stem>).`. Trust `tier:`, `scale:`, `brief:` without reading the body. If `flags:` reports blockers or contradicts Route Facts, re-check/re-dispatch or ask user instead of guessing; populate missing/incomplete facts via step 1.

| Tier · scale | Worker playbook | Retry on `next: retry` |
|---|---|---|
| medium · bounded | `ticket-worker` | `ticket-worker:large`; context/scope overload in `blocker` / `retry_context` → `ticket-worker-elevated` |
| large · bounded | `ticket-worker:large` | `ticket-worker-elevated:xlarge` |
| medium/large · large | `ticket-worker-elevated` | `ticket-worker-elevated:xlarge` |
| xlarge · any | `ticket-worker-elevated:xlarge` | none (goes to user) |

3. `{{.McpNamespace}}/tickets.acquire(ticket_stem)` **on the base branch**; report errors and stop. Override only on explicit user takeover, passing their words as `reason`.
4. Never edit the running ticket or move `HEAD`; occupied root → `housekeeping` worktree.
5. **Bundled launch** row's worker, authority: "workdir-write", with child-spawn capability (UI-dominant → `ticket-worker:design:<size>` or `ticket-worker-elevated:design:<size>`, bundled and fallback). Pass `Ticket: <path> (stem <stem>). Branch: <branch>.` + routing additions (terminal report names completed review scope `full | lite | skip` and covered range/head across all merged work, incl. multi-stage); await completion without polling.

<!-- ws:delegation=off -->
*If implementing directly instead of spawning a worker:* steps 1 and 3 still run first; step 2 (worker selection), step 4 (while a worker runs), step 5 (worker launch), and worker report handling below apply only when delegating to a worker. Implement and verify on the ticket's `impl` branch (`{{.McpNamespace}}/git.resolve_impl_branch`, in the repo or an acquired `full` worktree), run independent read-only review (never self-review; `tickets.close` (`done`) on code-bearing diffs still requires an independent read-only reviewer receipt or authorized override), record `### Result`, and land via `{{.McpNamespace}}/git.merge` under the same review, `pre_review`, authority, and approval gates.

<!-- /ws:delegation -->
### Handle the report

<!-- ws:delegation=off -->
Applies when you delegated the ticket to a worker; direct lead runs still follow the same merge, `pre_review`, escalation, review-watermark, and approval gates below.

<!-- /ws:delegation -->
- Read mailed report first (same-wake one-line report follows; fall back to final output without mail). Malformed → show raw output and stop. Digest status, landed work, decisions, open items, tests; relay `tell_user`/`ask` in user's language faithfully.
- Before any HEAD-relative write, check `git.status`: stay on `impl` if continuing, else commit/stash and restore starting branch.
- **`done` + `next: merge`:** satisfy **`escalation:`** below first if present. Release any checkout, then `{{.McpNamespace}}/git.merge` (auto on `merge_confirm: skip`, else on approval); pass `pre_review: full | lite | skip` **only** if `git.merge` exposes `pre_review` in current discovery and the worker's report (with any `review-scope` decision) or clearing uncapped full `review-handler` review confirms that exact completed scope (incl. direct `lite` or lead-approved `skip`, no unresolved escalation) covered all merged work (incl. multi-stage); omit if unexposed, partial, superseded, uncertain, or unknown. Serial mode: merge after active immediate sweeps. Non-`merged` status or watermark diagnostics → `### Git` (conflicts → Delegate); ask to close parent epic if its last open child landed.
- **`done` + `next: keep-branch`:** keep `impl`/`HEAD`; mid-ticket merge only for a dependency via same gate.
- **`ask-user`:** answer from source if settled; else ask user and resume/merge under same gates.
- **`review-scope`:** decide `skip`|`lite`|`full` from context + `diff --stat` (no user round), resume worker (bias `full` on risk/contract/ambiguity; `skip` only for verified trivial/doc edits).
- **`escalation:`:** when a worker report carries a reviewer `escalation:` signal, merge requires uncapped `:large` clearance (unconstrained by the worker tier cap, `outcome: clear` with complete mandatory coverage over the exact final candidate range `<base>..<head>`): for `Escalated lenses: all` (`lite` origin, or if `escalated_lenses:` is absent), uncapped full `large` clearance across all four `:large` lenses (`correctness`, `fit`, `test`, and `performance`); for flagged lens name(s) (`correctness`, `performance`, or `correctness, performance`, medium-clamped `full` origin), uncapped `:large` clearance of only the flagged lens(es) (`code-review-correctness:large` and/or `code-review-performance:large`; the prior medium-clamped review is not clearance for them). Without it, dispatch an initial branch review via the existing `## Review` flow (`review-handler`, `Scenario: branch`, `Mode: full`, `Mandatory full: yes`, `Escalated lenses: <worker escalated_lenses value, or all when absent>`, `Range: <base>..<head>`, `Retry: none`, passing the ticket authority and escalated boundary evidence) and follow that flow's existing repair, judgment, and blocked paths for `fix`, `judgment`, or `blocked` (preserving the same `Escalated lenses:` value on repair retries); do not redispatch once the required uncapped `:large` clearance (exact four-`:large` full pass for `all` or exact flagged-`:large` selective pass for flagged lens(es)) covers that exact final candidate range.
- **`blocked` + `next: retry`:** retry **once total per run** with retry playbook, same branch, `retry_context:`; 2nd retry or failed `xlarge` → user.
- **`blocked` + `next: revise`:** run Ticket `revise` in **worker's worktree at tier +1 (clamped `xlarge`)** with `proposed_resolution:` verbatim, worker tier, branch; `done` → resume, else escalate.
- **`blocked` + `next: vouch`:** judge from context or bounded explore whether branch belongs to this ticket; if so, resume with `vouch: policy.branch.identity_vouch {branch: <branch>, ticket_stem: <stem>}` matching both, else stop.
- **`blocked` + `next: stop`:** report `blocker`/`tell_user`; release unused checkouts. Empty branch behind base → release and re-acquire on current base, never vouch.
- Resume same agent; if unavailable, respawn with same task + `Resume: branch <branch> (at <head> when committed); <answer, vouch, or revision>; inspect branch log and ticket.`

### Parallel route (opt-in)

- Approve once/run (worktree/parallel instructions count); **Bundled launch** `ticket-batch-selector` (pass `not-assigned` if given), authority: "read-only"; show batch unless approved (its size = cap).
- Per ticket: finish **Spawn 1–3**, call `{{.McpNamespace}}/git.resolve_impl_branch` + `worktree.acquire(profile: "full")`, launch with `worktree: <path>` (`root_override` + `worktree` fallback) and `Branch: <branch>`; handle arrivals as they land.
- Non-`continue` route verdict → follow as reported per active parallel mode. Without one: plan 2+ same-target branches via `{{.McpNamespace}}/git.merge_plan(format: "json")` (32-branch batches, clean waves serially, replan per wave, conflict clusters parallel only when mutually in `parallel_safe_with`), or land singly and check moved target via `git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch>` before `git.merge` (conflicts → Delegate).
- On `review_watermark_sweep`, claim and commit the reported range on the review track, launch parallel snapshot sweep per `{{.SkillNamespace}}:lead-review` (`### Immediate sweep`) — including while earlier claimed sweeps run — and keep landing clean merges; merge refusal/watermark diagnostics → `### Git`.

### End the turn

- Unanswered user stop → add dated `## Blocked (YYYY-MM-DD)` note to ticket.
- Awaiting async notifications → end without verdict; never call a continuing ticket finished, complete, or done.
- Else end on exactly one final line, nothing after:
  - `Active ticket <stem> has phases remaining on its retained impl branch — next cycle: {{.SkillNamespace}}:lead-run continues it.`
  - `Ready queue still has advanceable tickets — next cycle: {{.SkillNamespace}}:lead-run.`
  - `Ready queue is empty — prepare a todo or idea ticket with {{.SkillNamespace}}:lead-ticket before re-invoking {{.SkillNamespace}}:lead-run.`
