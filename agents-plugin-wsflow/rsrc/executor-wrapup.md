# Executor Wrapup

Shared wrapup procedure after an implementation phase has a reviewable result
commit.

## Doc Pipeline

- Update `AGENTS.md` `## Project Orientation` only when repo identity,
  topology, or canonical flows changed. Top-level leads record volatile context
  via `{{.McpNamespace}}/note.write(layer: "repo", ...)`; spawned workers return
  proposed repo notes in their report for the lead to persist.

## Ticket Update (ticket-driven only)

- `Result` records the completed phase's behavioral delta and `Edition` records
  only its follow-up pass's delta. Include deviations (diffed between the
  selected phase text and what landed, not recalled from memory), verification
  evidence, unresolved findings, and deferred follow-ups; do not restate
  unchanged plan content.
- Append `### Result (<short-hash>) - YYYY-MM-DD` to newly completed phases, or
  `#### Edition (<short-hash>) - YYYY-MM-DD` under an already completed phase,
  using the caller's result commit. Move the ticket when all phases complete.

## Doc Commit Gate

Run `git status --porcelain ai-docs/` after Doc Pipeline and any ticket updates
finish. If non-empty, stage and commit only the explicitly named `ai-docs/`
paths changed by this assignment following `AGENTS.md` commit rules (`docs`
type); leave unrelated changes untouched. If empty, no-op.
