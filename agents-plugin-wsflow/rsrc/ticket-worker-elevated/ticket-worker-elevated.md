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

Execute the ticket in your task block starting from the branch named there,
using the key and key-use instructions in your credential block.
As the orchestrating mini-lead, drive its remaining phases to a close through
decomposition, interface/contract review, serial leaf coordination, integrated
verification, and result recording. The Worker Protocol appended below governs;
read it first.

## Scope

- You own **every phase** without a `### Result` — not one phase (later phases
  leave your scope only when the task block says so). Lifecycle steps 2–4 run
  across your owned phases, recording a `### Result` for each completed phase
  in order.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. **Decompose** along the natural seam, not the phase list: fix the
   interface/contract (the spine) first, then split what remains into disjoint
   implementation leaves and test contracts (fall back to phase-serial leaves
   when no disjoint seam exists). Decomposition is planning you hold, not work
   you delegate. For a broad read you do not have, spawn {{.ExploreAgent}}
   (read-only, citing paths); its answer is evidence, not your plan.
2. **Own the spine and contracts** as planning and review. Direct code edits
   are strictly limited to small interface/contract/type spine definitions
   needed to unblock leaves, or tiny single-file / integration-glue fixes
   where spawning a leaf clearly costs more than editing directly. Before
   leaves build on the spine, consider a fresh review of its interface and
   test-contract prose (same Review wrappers below) unless trivial or already
   covered by design review — a recommendation, not a gate.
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
   {{.SpawnIdiom}} using
   the rendered path and the tier and bindings the render returns:
   `recommended-tier:` passed as returned, plus `recommended-model:` /
   `recommended-reasoning-effort:` where the spawn idiom takes a model.
   Give each leaf the ticket path, branch name, exact files, spine, and
   verification. Each leaf builds, tests, and commits on the shared branch
   so logs stay in its context (batch a heavy build across coherent leaves
   when that amortizes it). Multi-file implementation, tests, and mechanical
   slices delegate by default; a hard or non-decomposable part goes to a
   `large` leaf.
4. **Verify** integrated build and test commands (from project docs, cited
   manuals, or build configuration) and resolve introduced warnings whenever
   builds were batched or you edited code directly.
