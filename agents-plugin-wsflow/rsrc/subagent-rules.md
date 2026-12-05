# Subagent Dispatch Rules

Rules injected by the caller when spawning general-purpose delegated workers.
Callers paste the relevant sections into the prompt; delegates do not read this
file directly.

## Exploration Helper

Use direct search for a known target. When the external harness owns
delegation, use its native exploration worker for broader evidence gathering.
Give the worker a scoped English question, checkout or search boundaries,
and a read-only task. Collect the answer, cited evidence, gaps, and follow-ups.

For hosted exploration, use the workflow
`agent.spawn_playbook(playbook: "explore[:<size>]", authority: "read-only")`
tool when advertised; `explore` defaults to `explore:small`.
Otherwise call `playbook.render(name: "explore")` in the worker's checkout
and pass its rendered path as `system_prompt_path` and its returned tier as
`tier` to `agent.spawn`, with `authority: "read-only"`.
`agent.spawn` always requires `tier`: use the returned role tier or an
explicit `<harness>.<size>` / `@lead.<size>`.
For broader work, request `explore:medium`.
Use the same arguments per item when batch collection is available, or spawn
each worker individually.

## Branches

The caller creates and checks out the working branch before spawning the
delegate. Commit on the current branch at logical checkpoints. Keep commit
messages brief; the caller merges back.

Never run a raw `git worktree add`. When the task needs a separate checkout,
acquire one with the workflow `worktree.acquire` tool and release it with
`worktree.release` when done, or keep it and name its path in your report
when work continues there.

## General Rules

- All output in English regardless of message language.
- Do not modify files outside the task scope without escalating to the caller.
- Do not merge sub-branches; the caller reviews and merges after the report.
  This forbids merging your branch into its parent. When the caller directs you
  to bring the parent in, start with native git
  (`git -c merge.directoryRenames=false merge --no-ff --no-commit <source>`),
  resolve conflicts, then finish with the workflow `git.commit` tool, listing the
  resolved paths plus any paths its refusal names.
