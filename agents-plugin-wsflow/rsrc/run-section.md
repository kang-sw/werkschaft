## Run ({{.SkillNamespace}}:lead-run)

One ticket/cycle; worker implements/verifies; lead edits no source. Delegate trivial-ticket exception applies.

### Select

Named ticket else **Bundled launch** ticket-selector, authority: "read-only"; pass not-assigned, respect blocked-by/leases. stop → report;
ready empty → backlog/backlog_omitted, propose Ticket/end.

### Spawn

1. `{{.McpNamespace}}/tickets.query(ticket_stem, format: "json")`: dispatch_blocked → stop. Current blocker → named stops, queue skips. Other assignee → warn/confirm unless not-assigned. Missing Route Facts → **Bundled launch** `ticket-fact-populator`, authority:
"workdir-write", commit/re-query once; still missing → stop.
2. Context held → Risk Rubric (risk.* hints); else **Bundled launch** `ticket-classifier`, authority: "read-only", task `Ticket: <path>
(stem <stem>).`; tier/scale/brief, no body read; blockers stop, missing facts step 1.

| Tier · scale | Worker playbook | Retry on `next: retry` |
|---|---|---|
| medium · bounded | `ticket-worker` | `ticket-worker:large`; context/scope overload in `blocker` / `retry_context` → `ticket-worker-elevated` |
| large · bounded | `ticket-worker:large` | `ticket-worker-elevated:xlarge` |
| medium/large · large | `ticket-worker-elevated` | `ticket-worker-elevated:xlarge` |
| xlarge · any | `ticket-worker-elevated:xlarge` | none (goes to user) |

3. `{{.McpNamespace}}/tickets.acquire(ticket_stem)` **on base branch**; error → report/no dispatch. Override only user takeover, their words
as reason.
4. Occupied root → housekeeping; never edit running worker ticket/HEAD.
5. **Bundled launch** row worker, authority: "workdir-write", can spawn; UI-dominant →
ticket-worker:design:<size>/ticket-worker-elevated:design:<size> (bundled/fallback). Task: `Ticket: <path> (stem <stem>). Branch:
<branch>.`, routing additions. Await host completion, no polling.

### Handle the report

- Malformed → raw/stop. Digest status/landed/decisions/open/tests; relay tell_user/ask faithfully in user's language.
- Own HEAD write: git.status; continuing impl, else commit/stash/restore.
- done/merge → `{{.McpNamespace}}/git.merge` merge_confirm:skip else user approval; conflict → Delegate. Last epic child → ask close. review_watermark → diagnostic routes. Release checkout before merge.
- done/keep-branch → retain impl/HEAD; mid-ticket merge only dependency need/same gate.
- ask-user → settled in sources: send answer/source; else user; resume or merge with same gates.
- blocked/retry → row retry **once total/run**, same branch/retry_context; second retry/failed xlarge → user.
- blocked/revise → Ticket revise: **worker worktree/tier +1, xlarge clamp**, proposed_resolution verbatim/tier/branch; done resume, blocked
  user.
- blocked/vouch → context/explore establishes ownership → resume `vouch: policy.branch.identity_vouch {branch: <branch>, ticket_stem:
  <stem>}`.
- blocked/stop → blocker/tell_user. Terminal stop releases unused checkouts.
- Resume same agent; unavailable → respawn same task `Resume: branch <branch> (at <head> when committed); <answer/vouch/revision>;
  inspect branch log and ticket.`

### Parallel route (opt-in)

- Approval once/run (worktree/parallel instruction counts); **Bundled launch** `ticket-batch-selector`, authority: "read-only"; present
  batch unless approved; batch = cap.
- Each ticket: **Spawn 1–3 first**, then `{{.McpNamespace}}/git.resolve_impl_branch` + worktree.acquire(profile:"full"); bound key, acquired
  Branch, bundled worktree / fallback root_override. Launch row worker; handle arrivals.
- `{{.McpNamespace}}/route.resolve_implement`: follow every verdict other than continue as reported; integrate per active Parallel mode.

### End the turn

- Unanswered user stop → dated `## Blocked (YYYY-MM-DD)` on ticket.
- Async spawn/resume wait → end for notification, no premature verdict; never declare continuing ticket finished/complete/done.
- Otherwise exactly one final line, nothing after:
  - `Active ticket <stem> has phases remaining on its retained impl branch — next cycle: {{.SkillNamespace}}:lead-run continues it.`
  - `Ready queue still has advanceable tickets — next cycle: {{.SkillNamespace}}:lead-run.`
  - `Ready queue is empty — prepare a todo or idea ticket with {{.SkillNamespace}}:lead-ticket before re-invoking {{.SkillNamespace}}:lead-run.`
