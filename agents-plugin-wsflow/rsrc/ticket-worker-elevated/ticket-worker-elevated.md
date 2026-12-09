---
description: Coordinate implementation, review, and verification across remaining ticket phases.
kind: render
delegates: true
role: worker
tier: large
tier-role: ticket-worker-elevated
tier-parent: orchestrate:*
includes:
  - impl-playbook
  - worker-stop-protocol
variables:
  - RoleModel
  - ExploreAgent
  - SpawnIdiom
---
# Ticket Worker

Orchestrate the remaining ticket phases under the appended Implementation
Playbook and Worker Protocol.

## Scope

- You own **every phase** without a `### Result` unless the task block narrows
  scope. Run Lifecycle steps 2–4 across your owned phases, recording each
  `### Result` in order. Route once; for each later phase reset `edit` and
  `review` (when installed) via `todo.check(key: ..., status: "pending")` and
  repeat Lifecycle steps 2–4.

## Implement

Runs between **Route** and **Review** in the Worker Protocol below:

1. **Decompose** along the natural seam: establish the interface/contract spine
   first, then split remaining work into disjoint implementation and test
   leaves (falling back to phase-serial leaves when no disjoint seam exists).
   Own the plan yourself; use {{.ExploreAgent}} (read-only, citing paths) for
   broad reads — its answer is evidence, not your plan.
2. **Own the spine and contracts.** Delegate implementation, tests, and
   mechanical slices to leaves. Limit direct edits to small spine definitions
   needed to unblock leaves and tiny integration-glue fixes where spawning
   clearly costs more. Before leaves build on the spine, consider a fresh
   review of its interface and test-contract prose unless trivial or already
   covered by design review (recommendation, not a gate).
3. **Run leaves one at a time** on your single warm worktree — never in
   parallel (avoids concurrent seam writes and preserves incremental builds).
   Commit your spine edits before each leaf spawn so each starts from a clean
   tree. Choose the bounded playbook:
   - Logic/backend/data: `delegate-implementer:<size>` (`small`/`medium`/`large`;
     use `large` for hard or non-decomposable slices).
   - UI/visual/interactive (or mixed where it dominates):
     `delegate-implementer:design:<size>`.
   - Bounded reader-facing prose: `prose-writer:<size>` (split mixed
     code-and-prose into separate leaves; never send code to `prose-writer`).
   <!-- ws:hosted-only:start -->
   Prefer `{{.McpNamespace}}/agent.spawn_playbook` when advertised, with
   `authority: "workdir-write"`. On a capability miss, use the render fallback.
   <!-- ws:hosted-only:end -->
   Allowed child authority values are `read-only`, `workdir-write`, and `full`.
   Render fallback: render via
   `{{.McpNamespace}}/playbook.render(name: "<playbook>", session_key: <your key>)`
   and spawn via {{.SpawnIdiom}} using the returned path and tier (and returned
   model/effort where supported), with `authority: "workdir-write"` for hosted
   launches. Pass each leaf the ticket path as read-only context, branch,
   exact files, spine, and verification. Tell leaves to stage only their own
   paths and never edit the ticket, append `### Result`, close/re-route the
   ticket, or switch branches. Implementation leaves build, test, and commit;
   explicitly deferred batched checks go under `omitted:` for you to run.
   Prose leaves run named prose checks and commit only when explicitly
   requested; otherwise you commit their returned files.
   You own review dispositions; assign non-trivial repair edits to a fresh
   bounded leaf.
4. **Verify:** Run integrated build and test checks per the appended
   Implementation Playbook whenever builds were batched or you edited code
   directly.
