---
title: "근거 검색이 티켓 본문을 모두 메모리에 올려 데몬 메모리가 크게 늘어나는 문제"
related:
  261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc: the wider work on the daemon's resident memory
  261227-bug-audit-compaction-window-memory-unbounded: the same kind of evidence gate for the audit reader
---

# Rationale search loads whole tickets into the daemon's heap

## Background

The automatic heap profiles of the live daemon (PID 48049, `c091fb0982`) recorded three memory
steps on 2026-12-26. Canary #94 compared the profiles with the 17:04Z baseline:

| Step | RSS | Growth in the rationale code |
|---|---|---|
| 17:36:48Z | 2274.61 to 2613.58 MiB | `readTicketFiles` 50.60 MB, `buildRecords` 43.07 MB (94.61 MB with callees) |
| 17:45:13Z | 2745.91 to 2947.91 MiB | `readTicketFiles` 94.45 MB, `buildRecords` 61.22 MB (130.80 MB with callees) |

String clones and `regexp.ReplaceAllString` grew in the same steps (up to 62.56 MB and
57.54 MB); how much of that belongs to the rationale code is not measured. The profiles support
the rationale code as a contributor. They do not prove the whole cause of either RSS step. The
step at 17:00:22Z has no earlier baseline and says nothing about this code.

RSS stayed near 2970 MiB until the last sample at 19:33Z although the live heap fell, so a short
peak leaves a lasting mark on macOS.

Code: `agents-plugin-tool/internal/wsrationale/`, `agents-plugin-tool/internal/wsrationalecache/`.

## Decisions

- (8701) First measure, then change: the ticket sets a memory budget for one search from a
  benchmark on this repository's tickets and history. Settled by the lead as a technical item
  under the standing low-risk autonomy.
  Rejected: lower GOGC for the whole daemon, because that is a separate open question (9482).

## Constraints

- The results of `ws/rationale.query` stay the same: same hits, same order, same text.
- The durable cache keeps its on-disk shape. If a change needs a new shape, stop and ask the lead
  about the compatibility tier.
- Expected compatibility tier: T0.

## Phases

### Phase 1: Measure and bound one search

- Measure the allocated and the live bytes of one cold and one warm search, and of four searches
  at the same time, on this repository.
- Find out why ticket files are read and records are built again while a cache exists, and
  whether searches that run at the same time each build their own copy.
- Then reduce the peak: build once for searches at the same time, keep only the fields the search
  needs, and release the file text after a record is built. Take only the steps the measurement
  supports.
- Verification: a benchmark with the numbers before and after, a test that searches at the same
  time share one build, and a test that compares the results of a fixed set of searches before
  and after.
