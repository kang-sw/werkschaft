## Delegate ({{.SkillNamespace}}:lead-delegate)

Hand a bounded task to an executor and manage follow-ups.

### Gate

- Recheck on scope change: delegate when the outcome is settled and affected files are nameable up front.
- Use Ticket then Run when decisions stay open, new structure is added (type, export, module, or contract), work spans phases or sessions, or scope cannot be named.
- Existing tickets go to Run. Exception: for a trivial `todo/` or `ready/` ticket (1–2 files, no open decisions, new structure, or design or compatibility risk), propose Delegate; on approval, delegate and close via `tickets.close` citing the commit.
- Local review repairs follow this gate; needing review alone needs no ticket (`review-track` covers commits; else offer Review afterwards).

### Assignment

State outcome, input paths, authorized actions, settled constraints, verification, and return boundary; size by `### Choosing a tier`.

- **Code, tests, mechanical docs, or config:** render `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:<size>", context: {plan_stem: <short kebab-case>})` with your lead `session_key` (use `delegate-implementer:design:<size>` when UI or interactive behavior dominates; keep logic, backend, and data on default). Pass `root_override` and the same hosted `worktree` for another checkout; launch with the returned prompt and tier (plus model and effort if needed) and **authority: "workdir-write"**.
- Write the brief to the returned **plan-path before spawn** and leave it immutable; send later instructions via messages, and delete it if uncommitted.
- **Commands, builds, tests, linters, assets, restarts, or Git inspection:** **Bundled launch** `ops-runner[:<size>]`, authority: "workdir-write"; commit or non-force push only if assigned. Flow-owned `git.*` stays lead-owned.
- **Reader prose:** **Bundled launch** `prose-writer[:<size>]`, authority: "workdir-write"; split mixed tasks so code lands first and prose follows.
- **Investigation:** **Bundled launch** `explore[:<size>]`, authority: "read-only", requiring cited sources and gaps.
- **Other tasks:** **Bundled launch** `delegate-report:<size>` with explicit assignment authority.

### Continuity and return

- Send follow-ups to the same executor via `{{.McpNamespace}}/mailbox.send`; start a fresh agent for a new assignment or independent judgment.
- Preserve label, handle, purpose, state, last result, and next instruction across compaction; if lost, start an explicit replacement.
- On `delegate-report`: for `done`, check against the assignment and send corrections to the same agent; for `blocked` or `ask-user`, relay `tell_user` and `ask` and return the answer to the same agent. Move broader scope into a ticket carrying the brief rather than widening the task.
