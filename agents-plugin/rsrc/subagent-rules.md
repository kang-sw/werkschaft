# Subagent Dispatch Rules

Rules injected by the caller when spawning general-purpose delegated workers.
Callers paste the relevant sections into the prompt; delegates do not read this
file directly.

## Exploration Helper

Use direct search for a known target. When the external harness owns
delegation, use its native exploration worker for broader evidence gathering.
Give the worker a scoped English question, checkout or search boundaries,
and a read-only task. Collect the answer, cited evidence, gaps, and follow-ups.

For hosted exploration through the workflow `agent.spawn` tool, use the
packaged `explore` prompt and read-only authority. Select `explore` inline
when the spawn schema supports it. Otherwise call the workflow
`playbook.render` tool for `explore` in the worker's checkout and pass the
returned path to spawn. If the exploration route calls for an external
harness, explicitly select its fixed tier in either form. Otherwise pass the
returned tier or leave the inline tier unset to adopt the configured small
recommendation. For broader work, request a medium render override or
explicitly select `explore:medium`. Use the same arguments per item when
batch collection is available, or spawn each worker individually.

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
