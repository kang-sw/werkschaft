# Subagent Dispatch Rules

Caller-injected rules for general-purpose delegated workers. Paste only the
relevant sections into the prompt; delegates do not read this file directly.

## Exploration Helper

- Search directly for a known target. When an external harness owns delegation,
  use its native read-only exploration worker with a scoped English question and
  search boundaries; collect the answer, cited evidence, gaps, and follow-ups.
- Over large Git-tracked repositories, prefer `git.search` when listed, or
  narrow `fs.grep` / `code.symbols` by `path`/`glob`.
- Use `code.symbols` for file/directory symbol outlines (omit `pattern`,
  definition kinds only), definitions (`def`/narrow kinds, optional `match_in`),
  usages (`ref`/`possible_call`/`import`/`type_ref`, pattern required,
  syntactic not LSP-resolved), or lexical zones (`code`/`comment`/`string`,
  pattern required); use `fs.grep` for raw text search.
- For hosted exploration, use
  `agent.spawn_playbook(playbook: "explore[:<size>]", authority: "read-only")`
  when advertised (`explore` defaults to `explore:small`; use `explore:medium`
  for broader work). Otherwise render `explore` in the worker's checkout with
  `playbook.render` and pass `system_prompt_path`, `tier`, and
  `authority: "read-only"` to `agent.spawn`. `agent.spawn` always requires
  `tier` (the returned role tier or an explicit `<harness>.<size>` /
  `@lead.<size>`). Use the same arguments per item for batch or single spawns.

## Branches & Worktrees

- The caller creates and checks out the working branch before spawning. Commit
  at logical checkpoints with brief messages; the caller reviews and merges.
- Never run raw `git worktree add`. Acquire separate checkouts with
  `worktree.acquire` and release with `worktree.release` when done (or report
  the path if work continues there).

## General Rules

- Write all output in English regardless of message language.
- Do not modify files outside the task scope without escalating to the caller.
- Never merge sub-branches or merge your branch into its parent; when the caller
  directs a parent merge for conflict resolution, follow the command it gives.
