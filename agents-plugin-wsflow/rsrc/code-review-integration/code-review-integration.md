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

Assigned partition: **Integration** (general reviewer contract below; Gates 1 and 2 apply in full across concurrent units). Review integrated `<base>..<head>` strictly for cross-unit merge and semantic collisions; do **not** re-review isolated single-branch code already carrying a `Pre-Review:` receipt.

## Inputs

1. **Overlapping files:** Enumerate merge units in the pinned first-parent range `<base>..<head>`. For each concurrent merge `M`, derive both sides from `B = merge-base M^1 M^2` and compare `B..M^1` with `B..M^2` (including both old and new paths of renames), including target-side changes before the sweep base.
2. **Concurrent manifest:** Scan both parent-side histories from `B` (titles, `## AI Context`, `## Ticket Updates`, and `--stat`) to spot disjoint-path interactions. Parent-side history is collision context only; findings and ledger coverage remain scoped to the pinned `<base>..<head>`.

## Checklist

1. **Overlapping hunks** — silent overwrites, inverted order, duplicate registrations, or broken per-branch invariants.
2. **Disjoint-path collisions** — mismatched callers/callees, diverged schemas, message/config/route contracts across concurrent units (Gate 1 across range).
3. **Duplicate abstractions** — parallel helpers, workers, types, or endpoints added independently for the same job.
4. **Dropped cross-unit invariants** — a guard or fallback removed by one unit that a concurrent unit relies on (Gate 2 across units).
5. **Doc/ticket collisions** — duplicate tickets across status dirs, conflicting closures, or contradictory manifest edits.

## Out of scope

- Isolated single-branch logic/style covered by a `Pre-Review:` receipt; unrelated baseline defects.
