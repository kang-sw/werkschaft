---
description: Review runtime performance, idle CPU/GPU cost, memory bounds, I/O storms, and scaling regressions.
kind: render
delegates: true
role: reviewer
tier: large
tier-role: code-review-performance
tier-parent: review:*
includes:
  - code-reviewer
  - code-review-escalation
variables:
  - RoleModel
---
# Code Review — Performance Partition

Assigned partition: **Performance** (general reviewer contract appended below). Review whether the change introduces or worsens runtime performance, resource consumption, idle burn, or scaling regressions. Check the root context's declared conventions for any path-matched performance manuals governing the changed files.

## Checklist

1. **Idle burn & render/compositor cost** — continuous animations on
   non-compositable properties (`stroke-dashoffset`, `background-position`,
   `background-size`, `mask-position`, layout/filter properties), broken paint
   containment (`contain: paint`) or `overflow: visible` spilling repaints into
   shared or `backdrop-filter` layers, unquantized phase offsets defeating
   throttled cadences, animations left running while hidden/offscreen/paused,
   and unthrottled `requestAnimationFrame`/canvas/WebGL loops.
2. **Timers, polling & observers** — periodic timers scanning the full document
   or sweeping `O(N)`, unscoped `MutationObserver` (`subtree`/`childList`/
   `attributes`) on large roots, zero-hysteresis `IntersectionObserver`
   mount/unmount thrash, or missing visibility/idle gating and teardown.
3. **Layout thrashing & DOM/render churn** — DOM writes interleaved with
   synchronous layout reads (`getBoundingClientRect`, `offset*`, `scroll*`,
   `getComputedStyle`), wildcard descendant selectors (`*`, `*::before`,
   `*::after`) under frequently toggled attributes, or repeated full-subtree
   re-parse/`innerHTML`/text sweeps on high-frequency updates.
4. **Algorithmic scaling & memory bounds** — `O(N²)` loops, N+1 RPC/queries,
   unbounded caches, arrays, DOM lists, attribute payload duplication, or
   unreleased listeners, timers, handles, and offscreen buffers, including
   resources not released on error or early-return paths; eager startup
   hydration of cold/inactive/historical data, caches that scale with retained
   history rather than the active working set, and missing idle eviction.
5. **I/O, filesystem & concurrency hot paths** — synchronous disk/network I/O
   on interactive paths, per-event or periodic file touches and full-file
   rewrites where delta appends or bounded hot/active working-set caches belong,
   unbounded directory scans, `fsync`/stat storms, and mutexes held across I/O. Distinguish
   redundant hot-path reads from intentional bounded lazy reads on explicit
   historical access or revive. Report concurrency *cost* (lock hold time,
   contention, throughput); concurrency *correctness* (deadlock, lost update,
   torn read) -> Correctness partition.

## Out of scope

- Conventions, naming, reuse, patterns -> Fit partition.
- Functional/logic bugs, or security without performance impact -> Correctness
  partition; error-path resource retention and concurrency cost stay here.
- Assertion validity, test coverage, mock integrity -> Test partition.
- Speculative micro-optimizations on cold or one-shot paths without measurable
runtime impact -> omit. Measurable startup hydration amplification or unbounded
historical residency is in scope and must be reported.
