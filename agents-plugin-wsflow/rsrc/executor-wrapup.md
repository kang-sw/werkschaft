# Executor Wrapup

Shared wrapup procedure for executor-series skills. Load and follow after a
completed implementation phase has a reviewable result commit.

## Invariants

- Wait for the Doc Pipeline step and any ticket updates to complete before running the doc-commit gate.
- Doc-commit gate always runs; prior steps may have dirtied `ai-docs/`.
- Follow AGENTS.md commit rules for doc updates.

## Doc Pipeline

If `ai-docs/_index.md` exists, refresh its inventory, descriptions, and focus.
Otherwise update `AGENTS.md` `## Project Orientation` only for identity,
topology, or canonical-flow changes; record session updates through
`{{.McpNamespace}}/note.write(layer: "repo", ...)`.

## Doc Commit Gate

After Doc Pipeline and ticket updates, commit any `ai-docs/` changes using
AGENTS.md commit rules; a clean directory needs no commit.

## Ticket Update

Ticket-driven only:

`Result` records the completed phase's behavioral delta; `Edition` records only
its follow-up pass's delta. For either, include deviations — diffed between the
ticket's selected phase text and what landed, not recalled from the implementer —
verification evidence, unresolved findings, and deferred follow-ups; do not
restate unchanged plan content.

1. Append `### Result (<short-hash>) - YYYY-MM-DD` to each newly completed phase.
   Use the result commit supplied by the caller.
2. For follow-up implementation on an already completed phase, append
   `#### Edition (<short-hash>) - YYYY-MM-DD` under that phase's Result area.
   Use the result commit supplied by the caller.
3. Move completed tickets to the next status directory when all phases complete.
