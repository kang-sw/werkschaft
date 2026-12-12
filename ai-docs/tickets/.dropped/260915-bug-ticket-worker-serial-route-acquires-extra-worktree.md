---
title: "직렬 lead-run 워커가 요청되지 않은 두 번째 worktree를 획득할 수 있는 문제"
related:
  260910-feat-lead-run-worktree-parallel-route: defines worktree provisioning as an explicitly user-gated parallel-route behavior
dropped: 2026-12-12
---

# Serial lead-run worker can acquire an unrequested second worktree

## Background

Dogfood observation on 2026-09-15: the lead acquired one isolated worktree and explicitly selected the serial `lead-run` route with no additional worktree. The spawned ticket worker nevertheless called `worktree.acquire`, created a second pooled worktree, and implemented on that checkout. The lead's acquired checkout remained on the parent goal branch while the worker reported an impl branch in the second worktree.

The serial lead-run contract says the worker checkout is shared and outlives the turn; worktree provisioning belongs to the separately approved parallel route. The ticket records the deviation and the resulting branch-location surprise. The enforcement location is not yet settled.

## Phases

### Phase 1: Keep serial ticket workers on the assigned checkout

Reproduce a serial ticket-worker run with `worktree.acquire` visible in its lead-capability tool profile, establish a mechanical or procedural guard that prevents unapproved provisioning, and verify the parallel route can still acquire one worktree per approved ticket. The lead and worker must report the same checkout and branch location in serial mode.


### Result (this-commit) - 2026-12-12

Dropped without further implementation under owner-approved housekeeping
((2762)–(2766)=a). The resolution below records the superseding work or
age-based disposition. This explicitly accepts abandonment of this phase;
no completion or test pass is claimed.


## Resolution (2026-12-12)

Dropped in 2026-12-12 >1-month backlog housekeeping batch ((2766)=a); non-core/low-priority/stale item older than 1 month.
