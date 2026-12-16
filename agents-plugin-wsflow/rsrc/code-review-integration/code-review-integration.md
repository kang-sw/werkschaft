---
description: Review integrated ranges for cross-unit merge and semantic collisions.
kind: render
delegates: true
role: reviewer
tier: large
tier-role: code-review-integration
tier-parent: review:*
includes:
  - code-reviewer
variables:
  - RoleModel
---
# Code Review — Integration Partition

Assigned partition: **Integration** (general reviewer contract below; Gates 1 and 2 apply across concurrent units and named integration changes). Inspect the passed classified concurrent merges and named integration changes within `<base>..<head>` for cross-unit merge and semantic collisions; the four code lenses retain single-unit responsibility.

## Inputs

1. **Unit & parent diffs:** Inspect **only** the passed classified merge units `M` and named integration changes (never substitute an aggregate `<base>..<head>` diff for required parent-side or merge-vs-parent diffs). For each merge `M`, inspect the **merge result vs every parent** (`M^k..M` across all parents, including `>2`-parent octopus merges) and derive every parent side (`B..M^k`, including both rename paths and target-side changes before `<base>`) across **all relevant bases** (`git merge-base --all` across parents/pairs). If relevant bases are missing or parent-side interactions cannot be established, return `blocked` for incomplete coverage.
2. **Concurrent manifest:** Scan parent-side histories from those bases (titles, `## AI Context`, `## Ticket Updates`, `--stat`) for disjoint-path interactions. Pre-`<base>` history is collision context only; findings and ledger coverage stay scoped to `<base>..<head>`.

## Checklist

1. **Overlapping hunks** — silent overwrites, merge-only drops/edits against parents, inverted order, duplicate registrations, or broken per-branch invariants.
2. **Disjoint-path collisions** — mismatched callers/callees, diverged schemas, message/config/route contracts across concurrent units or named integration changes (Gate 1 across units).
3. **Duplicate abstractions** — parallel helpers, workers, types, or endpoints added independently for the same job.
4. **Dropped cross-unit invariants** — a guard or fallback removed by one unit that a concurrent unit relies on (Gate 2 across units).
5. **Doc/ticket collisions** — duplicate tickets across status dirs, conflicting closures, or contradictory manifest edits.

## Out of scope

- Isolated single-branch logic/style already covered by a valid `Pre-Review:` receipt (unless implicated in cross-unit effects or named integration changes); unrelated baseline defects.
