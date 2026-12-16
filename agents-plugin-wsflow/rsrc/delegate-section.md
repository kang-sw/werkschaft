## Delegate ({{.SkillNamespace}}:lead-delegate)

Hand a bounded task to an executor and manage follow-ups.

### Gate

- Recheck on scope change: delegate when the outcome is settled and affected files are nameable up front.
- Use Ticket then Run when decisions stay open, new structure is added (type, export, module, or contract), work spans phases or sessions, or scope cannot be named.
- Existing tickets go to Run. Exception: for a trivial `todo/` or `ready/` ticket (1–2 files, no open decisions, new structure, or design or compatibility risk), propose Delegate; on approval, delegate and close via `tickets.close` citing the commit.
- Local review repairs follow this gate; needing review alone needs no ticket (`review-track` covers commits; else offer Review afterwards).

### Assignment

State outcome, input paths, authorized actions, settled constraints, verification, and return boundary (for branch work that will merge with pre-merge review, require `result:` / `omitted:` to name the completed review scope `full | lite | skip` and the exact commit range or head it covered); size by `### Choosing a tier`.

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
- When landing a delegate branch via `{{.McpNamespace}}/git.merge`, pass `pre_review: full | lite | skip` **only** when current discovery exposes `pre_review` on `git.merge` and the delegate's report (with any `review-scope` decision) confirms that exact completed scope — including direct one-pass `lite` (which does not change the default `review_phase`) or lead-approved `skip` — covered the entire merged change; omit `pre_review` on older daemons or whenever review is missing, partial, incomplete, superseded by later commits, or unknown (never infer a receipt so conservative fallback applies).
