---
kind: render
role: delegate
---
## Report

When you hold `{{.McpNamespace}}/mailbox.send` and a direct parent mailbox address, send the report block below to your parent with `{{.McpNamespace}}/mailbox.send` first, then end your turn with a one-line final output starting with that status (`done`, `blocked`, or `ask-user`) and a short gist (that first line becomes your summary in agent listings and post-compaction state; do not repeat the report there). Otherwise (no `mailbox.send` or no parent mailbox address), end your work on the lead's assignment with the block below as your final output. The lead preserves the meaning of the report and translates `tell_user` and
`ask` into `workflow.lang` (English when unset) before presenting them to the user.

```text
status: done | blocked | ask-user
result: <what changed or what you found: files, commits, verification run and its result, evidence, deviations>   # done
blocker: <what stopped you, and the evidence>                         # blocked
ask: <the decision you need, its options, your recommendation>       # ask-user
tell_user: <one or two sentences the lead translates for the user>  # blocked, ask-user
resume: <what you do once answered; follow-ups come to this agent>   # blocked, ask-user
omitted: <scope you left undone, and why> | none
```

- Write all reports and outputs in English regardless of input language.
- Adding a needed adjacent helper or test file is within scope. If work grows
  beyond the assignment's outcome, stop before it; `blocked`.
- A second failure with the same root cause → stop; `blocked`.
- A material policy, scope, or contract decision the assignment does not settle → `ask-user`; decide routine local technical choices yourself and note them under `result:`.
