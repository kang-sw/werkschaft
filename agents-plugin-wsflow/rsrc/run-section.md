## Run ({{.SkillNamespace}}:lead-run)

Execute one ticket per cycle: the worker implements and verifies while the lead edits no source. `## Delegate`'s trivial-ticket exception applies.

### Select

A named ticket wins; else run **Bundled launch** `ticket-selector`, authority: "read-only" (pass `not-assigned` if given; respects `blocked-by:` and leases). On `stop`, report why; on `ready/ empty`, relay `backlog:` and `backlog_omitted:`, propose Ticket, and stop.

### Spawn

1. Run `{{.McpNamespace}}/tickets.query(ticket_stem, format: "json")`: stop on `dispatch_blocked`. When it reports `blocked_headings`, read that `## Blocked` section and treat it as blocking only if still current: report it and stop for a named ticket, or drop a queue-selected ticket and return to Select (reporting every blocker and stopping if none remain). Warn and confirm if assigned elsewhere unless `not-assigned` was passed. If Route Facts are missing or reported incomplete, run **Bundled launch** `ticket-fact-populator`, authority: "workdir-write", commit, and re-query once; stop if still missing or incomplete.
2. Pick tier and scale via `### Risk Rubric` if you hold context (`risk.*` are hints); else run **Bundled launch** `ticket-classifier`, authority: "read-only", with `Ticket: <path> (stem <stem>).`. Trust its `tier:`, `scale:`, and `brief:` without reading the body. If `flags:` reports blockers or contradicts Route Facts, re-check/re-dispatch or raise with the user rather than guessing; populate missing or incomplete facts via step 1.

| Tier · scale | Worker playbook | Retry on `next: retry` |
|---|---|---|
| medium · bounded | `ticket-worker` | `ticket-worker:large`; context/scope overload in `blocker` / `retry_context` → `ticket-worker-elevated` |
| large · bounded | `ticket-worker:large` | `ticket-worker-elevated:xlarge` |
| medium/large · large | `ticket-worker-elevated` | `ticket-worker-elevated:xlarge` |
| xlarge · any | `ticket-worker-elevated:xlarge` | none (goes to user) |

3. Call `{{.McpNamespace}}/tickets.acquire(ticket_stem)` **on the base branch**; report errors and stop. Override only on explicit user takeover, passing their words as `reason`.
4. Never edit the running ticket or move `HEAD`; use a `housekeeping` worktree if root is occupied.
5. Run **Bundled launch** for the row's worker, authority: "workdir-write", with child-spawn capability (use `ticket-worker:design:<size>` or `ticket-worker-elevated:design:<size>` for UI-dominant tickets, bundled and fallback). Pass `Ticket: <path> (stem <stem>). Branch: <branch>.` plus routing additions (requiring the terminal report to name completed review scope `full | lite | skip` and covered range or head across all merged work, including multi-stage), then await completion without polling.

### Handle the report

- Read the worker's mailed report for the structured fields (followed in the same wake by a one-line turn report; fall back to the final output when no mail came). Show raw output and stop on a malformed report. Digest status, landed work, decisions, open items, and tests; relay `tell_user` and `ask` in the user's language without adding or dropping anything.
- Before any HEAD-relative write, check `git.status`: stay on `impl` if continuing, else commit or stash and restore the starting branch.
- **`done` + `next: merge`:** if the report carries an `escalation:` signal, satisfy **`escalation:`** below before merging. Release any checkout, then call `{{.McpNamespace}}/git.merge` (auto on `merge_confirm: skip`, else on approval); pass `pre_review: full | lite | skip` **only** if `git.merge` exposes `pre_review` in current discovery and the worker's report (with any `review-scope` decision) or the clearing uncapped full `review-handler` review confirms that exact completed scope (including direct `lite` or lead-approved `skip`, when no unresolved escalation remains) covered all merged work (including multi-stage); omit if unexposed, partial, superseded, uncertain, or unknown. In serial mode, sequence merges after any active immediate sweep. Follow `### Git` on watermark diagnostics or any non-`merged` status (send conflicts to Delegate), and ask to close the parent epic if its last open child landed.
- **`done` + `next: keep-branch`:** keep `impl` and `HEAD`; merge mid-ticket only for a dependency via the same gate.
- **`ask-user`:** answer with source if settled; else ask the user and resume or merge under the same gates.
- **`review-scope`:** Decide `skip`, `lite`, or `full` yourself from context and `diff --stat` without asking the user, and resume the worker (bias `full` on any risk, contract, or ambiguity; `skip` only for verified trivial/doc edits).
- **`escalation:`:** when a worker report carries a reviewer `escalation:` signal, merge requires uncapped `:large` clearance (unconstrained by the worker tier cap, `outcome: clear` with complete mandatory coverage over the exact final candidate range `<base>..<head>`): for `Escalated lenses: all` (`lite` origin, or if `escalated_lenses:` is absent), uncapped full `large` clearance across all four `:large` lenses (`correctness`, `fit`, `test`, and `performance`); for flagged lens name(s) (`correctness`, `performance`, or `correctness, performance`, medium-clamped `full` origin), uncapped `:large` clearance of only the flagged lens(es) (`code-review-correctness:large` and/or `code-review-performance:large`; the prior medium-clamped review is not clearance for them). Without it, dispatch an initial branch review via the existing `## Review` flow (`review-handler`, `Scenario: branch`, `Mode: full`, `Mandatory full: yes`, `Escalated lenses: <worker escalated_lenses value, or all when absent>`, `Range: <base>..<head>`, `Retry: none`, passing the ticket authority and escalated boundary evidence) and follow that flow's existing repair, judgment, and blocked paths for `fix`, `judgment`, or `blocked` (preserving the same `Escalated lenses:` value on repair retries); do not redispatch once the required uncapped `:large` clearance (exact four-`:large` full pass for `all` or exact flagged-`:large` selective pass for flagged lens(es)) covers that exact final candidate range.
- **`blocked` + `next: retry`:** retry **once total per run** with the retry playbook on the same branch and `retry_context:`; a second retry or failed `xlarge` goes to the user.
- **`blocked` + `next: revise`:** run Ticket `revise` in the **worker's worktree at tier +1 (clamped at `xlarge`)** with `proposed_resolution:` verbatim, worker tier, and branch; resume on `done`, else escalate.
- **`blocked` + `next: vouch`:** judge from context or a bounded explore whether the branch belongs to this ticket; if so, resume with `vouch: policy.branch.identity_vouch {branch: <branch>, ticket_stem: <stem>}` matching both, else leave stopped.
- **`blocked` + `next: stop`:** report `blocker` and `tell_user`; release unused checkouts on stop. A stop whose blocker is an empty branch behind its base is released and re-acquired on the current base, never vouched.
- Resume the same agent; if unavailable, respawn with the same task plus `Resume: branch <branch> (at <head> when committed); <answer, vouch, or revision>; inspect branch log and ticket.`

### Parallel route (opt-in)

- Get approval once per run (worktree or parallel instructions count), run **Bundled launch** `ticket-batch-selector` (pass `not-assigned` if given), authority: "read-only", and show its batch unless approved (its size is the cap).
- Per ticket: finish **Spawn 1–3**, call `{{.McpNamespace}}/git.resolve_impl_branch` and `worktree.acquire(profile: "full")`, then launch with `worktree: <path>` (`root_override` plus `worktree` on fallback) and `Branch: <branch>`, handling arrivals as they land.
- Follow any route verdict other than `continue` as reported, integrating per active parallel mode. When no parallel mode section is injected, plan two or more same-target branches with `{{.McpNamespace}}/git.merge_plan(format: "json")` (32-branch batches, landing clean waves serially, replanning after each wave, and parallelizing conflict clusters only when mutually listed in `parallel_safe_with`), or land one branch at a time and compare any moved target against `git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch>` before `git.merge`, sending any interaction or conflict to Delegate.
- On `review_watermark_sweep`, claim and commit the reported range on the review track, launch the parallel snapshot sweep per `{{.SkillNamespace}}:lead-review` (`### Immediate sweep`) — including while earlier claimed sweeps run — and keep landing clean merges; follow `### Git` on any merge refusal or watermark diagnostic.

### End the turn

- On an unanswered user stop, add a dated `## Blocked (YYYY-MM-DD)` note to the ticket.
- While awaiting async notifications, end without a verdict and never call a continuing ticket finished, complete, or done.
- Otherwise end on exactly one final line, nothing after:
  - `Active ticket <stem> has phases remaining on its retained impl branch — next cycle: {{.SkillNamespace}}:lead-run continues it.`
  - `Ready queue still has advanceable tickets — next cycle: {{.SkillNamespace}}:lead-run.`
  - `Ready queue is empty — prepare a todo or idea ticket with {{.SkillNamespace}}:lead-ticket before re-invoking {{.SkillNamespace}}:lead-run.`
