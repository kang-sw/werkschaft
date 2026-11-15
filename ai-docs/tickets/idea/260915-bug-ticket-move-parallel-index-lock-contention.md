---
title: "Concurrent ticket moves in one worktree contend on the Git index lock"
---

# Concurrent ticket moves in one worktree contend on the Git index lock

## Background

Dogfood observation on 2026-09-15: three `tickets.move(..., to: "ready")` calls were dispatched concurrently against the same worktree. Two failed at `git add` with `index.lock: File exists`, while the third completed and moved its ticket. The caller then had to move the successful ticket back to its original status before retrying the batch serially.

This makes a seemingly independent multi-ticket promotion non-atomic at the caller level and exposes a raw Git lock failure. The ticket records the concurrency surprise only; serialization, lock-aware retry, and explicit same-worktree concurrency rejection remain implementation choices for later settlement.

## Additional evidence (2026-11-15)

During owner-(1051) docs-only deduplication on branch
`docs/exec3-dedupe-1051`, the caller incorrectly parallelized eight
`tickets.close(status: "dropped")` calls in one housekeeping checkout after
one earlier serialized close. Across the nine closes, two succeeded and seven
failed at `git add` or `git mv` with:

```text
fatal: Unable to create '/Users/kang-sw/devenv/.git/worktrees/agent-lip-alto/index.lock': File exists.
```

The caller's parallel dispatch error is separate from the tool-contract
surprise: each failed close reported partial mutation, leaving a `dropped`
date and one correct duplicate Resolution in its original `idea/` file while
the move failed. The two successful drops were staged. The child stopped
without removing a lock, native-moving a file or retrying the failed batch.
The lead subsequently verified quiescence and that the exact lock no longer
existed (`ls` exit 1); it cleared naturally, not through forced cleanup.

The lead authorized serialized completion: read each partial file, then call
`tickets.close` without a resolution argument so the existing Resolution is
not appended twice. All seven calls completed sequentially, preserving the
two earlier successful drops unchanged. Evidence is the deduplication child
session `banter-jellied-racoon` tool responses and the lead's recovery directive;
the write-once brief is `ai-docs/.plans/2026-11/15-1700-ticket-dedupe-1051.md`.

This records observed partial state and supported recovery, not proof of a
global transaction/locking diagnosis. No code/API fix, concurrency policy or
new mechanism decision is selected. Existing investigation remains open.

## Phases

### Phase 1: Make same-worktree ticket mutations fail coherently under overlap

Reproduce concurrent ticket status mutations against one worktree, choose a bounded concurrency contract, and ensure a batch caller cannot be left with one successful status move plus sibling raw `index.lock` failures without actionable recovery guidance. Preserve independent operations across separate worktrees.
