---
description: Coordinate implementation, review, and verification across remaining ticket phases.
kind: render
delegates: true
role: worker
tier: large
tier-role: ticket-worker-elevated
tier-parent: orchestrate:*
includes:
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Coordinate the remaining ticket phases under the appended Worker Protocol.

## Scope

- You own **every phase** without a `### Result` — not one phase (later phases
  leave your scope only when the task block says so). Lifecycle steps 2–4 run
  across your owned phases, recording a `### Result` for each completed phase
  in order.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. **Decompose** into a contract spine and disjoint leaves, falling back to
   serial phases when needed. Own the plan; use {{.ExploreAgent}} for bounded
   read-only evidence when useful.
2. **Own the spine and contracts.** Delegate implementation, tests, and
   mechanical slices to leaves. Direct edits are limited to small
   interface/type definitions that unblock leaves and tiny integration fixes
   where direct editing costs less. Consider fresh interface/test-contract
   review before leaves build on the spine; this is a recommendation, not a gate.
3. **Run leaves one at a time** on your single warm worktree, never in
   parallel (prevents concurrent seam-write races and keeps warm-incremental
   builds). Render `delegate-implementer` via
   `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:<size>",
   session_key: <your key>)`, choosing `small`, `medium`, or `large` by leaf
   difficulty. A leaf whose primary deliverable is UI, visual, or interactive
   behavior (including a mixed leaf where that behavior dominates) renders
   `delegate-implementer:design:<size>`; logic, backend, and data leaves keep
   the default group. Bounded reader-facing prose leaves render
   `prose-writer:<size>` (split mixed code-and-prose work into separate code
   and prose leaves; never assign a code phase to `prose-writer`). Spawn by
   {{.SpawnIdiom}} with the returned path, tier, and bindings.
   Give each leaf the ticket path, branch, exact files, spine, and verification.
   Leaves build, test, and commit on the shared branch; batch a heavy build
   across coherent leaves when useful. Use a `large` leaf for hard or
   non-decomposable work.
4. **Verify** integrated build and test commands (from project docs, cited
   manuals, or build configuration) and resolve introduced warnings whenever
   builds were batched or you edited code directly.
