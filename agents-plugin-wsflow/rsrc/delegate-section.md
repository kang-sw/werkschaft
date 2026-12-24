## Delegate ({{.SkillNamespace}}:lead-delegate)

<!-- ws:delegation=on -->
Hand a bounded task to an executor and manage follow-ups.
<!-- /ws:delegation -->
<!-- ws:delegation=off -->
Hand a bounded task to an executor and manage follow-ups when delegating. With `workflow.prefer_subagent` off, bounded exploration, edits, commands, builds, and tests may also be handled directly by the lead under `### Gate` below (use Ticket then Run when work crosses the gate, and keep independent review, `tickets.close`, authority, and merge gates intact).
<!-- /ws:delegation -->

### Gate

- Recheck on scope change: delegate when the outcome is settled and affected files are nameable up front.
- Use Ticket then Run when decisions stay open, new structure is added (type, export, module, or contract), work spans phases or sessions, or scope cannot be named.
- Existing tickets go to Run. Exception: for a trivial `todo/` or `ready/` ticket (1–2 files, no open decisions, new structure, or design or compatibility risk), propose Delegate; on approval, delegate and close via `tickets.close` citing the commit.
- Local review repairs follow this gate; needing review alone needs no ticket (`review-track` covers commits; else offer Review afterwards).

### Assignment

<!-- ws:delegation=off -->
The assignment and dispatch instructions below apply when you choose to delegate a bounded task; when handling bounded work directly, keep the same scope, verification, independent review, and merge gates.

<!-- /ws:delegation -->
State outcome, input paths, authorized actions, settled constraints, verification, and return boundary (for mergeable branch work with pre-merge review, require `result:` / `omitted:` to name completed review scope `full | lite | skip` and covered range or head across all merged work); size by `### Choosing a tier`.

- **Code, tests, mechanical docs, or config:** **Bundled launch** `delegate-implementer[:design]:<size>` (use `:design` when UI or interactive behavior dominates; keep logic, backend, and data on default), `authority: "workdir-write"` (pass `worktree` for acquired checkouts), with the brief inline in `prompt` (keep briefs compact; cite file paths for lengthy detail).
- **Commands, builds, tests, linters, assets, restarts, or Git inspection:** **Bundled launch** `ops-runner[:<size>]`, authority: "workdir-write"; commit or non-force push only if assigned. Flow-owned `git.*` stays lead-owned.
- **Reader prose:** **Bundled launch** `prose-writer[:<size>]`, authority: "workdir-write"; split mixed tasks so code lands first and prose follows.
- **Investigation:** **Bundled launch** `explore[:<size>]`, authority: "read-only", requiring cited sources and gaps.
- **Other tasks:** **Bundled launch** `delegate-report:<size>` with explicit assignment authority.

### Continuity and return

<!-- ws:delegation=off -->
Applies to delegated executors; direct branch merges still follow the same `git.merge`, `pre_review`, and independent review clearance gates below.

<!-- /ws:delegation -->
- Send follow-ups to the same executor via `{{.McpNamespace}}/mailbox.send`; start a fresh agent for a new assignment or independent judgment.
- Preserve label, handle, purpose, state, last result, and next instruction across compaction; if lost, start an explicit replacement.
- On `delegate-report`: read the child's mailed report for the structured fields (followed in the same wake by its one-line turn report; fall back to the final output when no mail came). For `done`, check against the assignment and send corrections to the same agent; for `blocked` or `ask-user`, relay `tell_user` and `ask` and return the answer to the same agent. Move broader scope into a ticket carrying the brief rather than widening the task.
- On `review-scope`, decide `skip`, `lite`, or `full` yourself (bias `full` on risk/ambiguity; `skip` only for verified trivial edits) and reply to the same agent.
- On an `escalation:` signal in the delegate's report, merge requires uncapped `:large` clearance (unconstrained by the worker tier cap, `outcome: clear` with complete mandatory coverage over the exact final candidate range `<base>..<head>`): for `Escalated lenses: all` (`lite` origin, or if `escalated_lenses:` is absent), uncapped full `large` clearance across all four `:large` lenses (`correctness`, `fit`, `test`, and `performance`); for flagged lens name(s) (`correctness`, `performance`, or `correctness, performance`, medium-clamped `full` origin), uncapped `:large` clearance of only the flagged lens(es) (`code-review-correctness:large` and/or `code-review-performance:large`; the prior medium-clamped review is not clearance for them). Without it, dispatch an initial branch review via the existing `## Review` flow (`review-handler`, `Scenario: branch`, `Mode: full`, `Mandatory full: yes`, `Escalated lenses: <delegate escalated_lenses value, or all when absent>`, `Range: <base>..<head>`, `Retry: none`, passing the assignment contract and escalated boundary evidence) and follow that flow's existing repair, judgment, and blocked paths for `fix`, `judgment`, or `blocked` (preserving the same `Escalated lenses:` value on repair retries); do not redispatch once the required uncapped `:large` clearance (exact four-`:large` full pass for `all` or exact flagged-`:large` selective pass for flagged lens(es)) covers that exact final candidate range.
- When landing a delegate branch via `{{.McpNamespace}}/git.merge` (only after any escalated review above clears), pass `pre_review: full | lite | skip` **only** if `git.merge` exposes `pre_review` in current discovery and the delegate's report (with any `review-scope` decision) or the clearing uncapped full `review-handler` review confirms that exact completed scope (including direct `lite` or lead-approved `skip`, when no unresolved escalation remains) covered all merged work (including multi-stage); omit if unexposed, partial, superseded, uncertain, or unknown.
