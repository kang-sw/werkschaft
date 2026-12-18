## Delegate ({{.SkillNamespace}}:lead-delegate)

Hand a bounded task to an executor and manage follow-ups.

### Gate

- Recheck on scope change: delegate when the outcome is settled and affected files are nameable up front.
- Use Ticket then Run when decisions stay open, new structure is added (type, export, module, or contract), work spans phases or sessions, or scope cannot be named.
- Existing tickets go to Run. Exception: for a trivial `todo/` or `ready/` ticket (1–2 files, no open decisions, new structure, or design or compatibility risk), propose Delegate; on approval, delegate and close via `tickets.close` citing the commit.
- Local review repairs follow this gate; needing review alone needs no ticket (`review-track` covers commits; else offer Review afterwards).

### Assignment

State outcome, input paths, authorized actions, settled constraints, verification, and return boundary (for mergeable branch work with pre-merge review, require `result:` / `omitted:` to name completed review scope `full | lite | skip` and covered range or head across all merged work); size by `### Choosing a tier`.

- **Code, tests, mechanical docs, or config:** **Bundled launch** `delegate-implementer[:design]:<size>` (use `:design` when UI or interactive behavior dominates; keep logic, backend, and data on default), `authority: "workdir-write"` (pass `worktree` for acquired checkouts), with the brief inline in `prompt` (keep briefs compact; cite file paths for lengthy detail).
- **Commands, builds, tests, linters, assets, restarts, or Git inspection:** **Bundled launch** `ops-runner[:<size>]`, authority: "workdir-write"; commit or non-force push only if assigned. Flow-owned `git.*` stays lead-owned.
- **Reader prose:** **Bundled launch** `prose-writer[:<size>]`, authority: "workdir-write"; split mixed tasks so code lands first and prose follows.
- **Investigation:** **Bundled launch** `explore[:<size>]`, authority: "read-only", requiring cited sources and gaps.
- **Other tasks:** **Bundled launch** `delegate-report:<size>` with explicit assignment authority.

### Continuity and return

- Send follow-ups to the same executor via `{{.McpNamespace}}/mailbox.send`; start a fresh agent for a new assignment or independent judgment.
- Preserve label, handle, purpose, state, last result, and next instruction across compaction; if lost, start an explicit replacement.
- On `delegate-report`: read the child's mailed report for the structured fields (followed in the same wake by its one-line turn report; fall back to the final output when no mail came). For `done`, check against the assignment and send corrections to the same agent; for `blocked` or `ask-user`, relay `tell_user` and `ask` and return the answer to the same agent. Move broader scope into a ticket carrying the brief rather than widening the task.
- On `review-scope`, decide `skip`, `lite`, or `full` yourself (bias `full` on risk/ambiguity; `skip` only for verified trivial edits) and reply to the same agent.
- On an `escalation:` signal in the delegate's report: if no existing uncapped full `large` clearance (all four `:large` reviewers unconstrained by the worker tier cap, with complete mandatory coverage) already covers the exact final candidate range `<base>..<head>`, dispatch an initial full branch review via `{{.SkillNamespace}}:lead-review` (`review-handler`, `Scenario: branch`, `Mode: full`, `Mandatory full: yes`, `Range: <base>..<head>`, `Retry: none`, passing the assignment contract and escalated boundary evidence) before merging — never treat dispatch alone, a `lite` review, a tier-clamped review, or clearance over an earlier head as clearance, and do not redispatch once uncapped full `large` clearance covers that exact final candidate. Require `outcome: clear` with complete mandatory coverage before merge; follow `{{.SkillNamespace}}:lead-review`'s existing repair, judgment, and blocked paths otherwise.
- When landing a delegate branch via `{{.McpNamespace}}/git.merge` (only after any escalated review above clears), pass `pre_review: full | lite | skip` **only** if `git.merge` exposes `pre_review` in current discovery and the delegate's report (with any `review-scope` decision) or the clearing uncapped full `review-handler` review confirms that exact completed scope (including direct `lite` or lead-approved `skip`, when no unresolved escalation remains) covered all merged work (including multi-stage); omit if unexposed, partial, superseded, uncertain, or unknown.
