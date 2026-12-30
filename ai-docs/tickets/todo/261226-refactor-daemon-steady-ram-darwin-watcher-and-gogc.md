---
title: 데몬 상주 메모리·Darwin 라이브소스 워처 및 GOGC 후속 개선
related:
  261223-refactor-wsdashboard-devassets-heap-floor: prior devassets heap floor work (6869 retention, 6870 native-event authority)
  261226-refactor-live-snapshot-publish-single-parse-sharing: prerequisite measurement — evaluate GOGC only after memory diet tickets land and are measured
  261229-refactor-daemon-whiteboard-slots-and-cache-residency: absorbed CompanionPackStore byte residency (9481) per (10494)=a/(10495)=a; evaluate GOGC/GOMEMLIMIT (9482) only after this diet lands and is measured
  261229-refactor-daemon-darwin-watcher-mux-and-audit-read-fds: sibling Darwin wsdirwatch mux ticket (separate from wsdevassets live-source recursive watcher (9480))
---

# Follow-Up Daemon Steady-State Memory, Darwin Live-Source Watcher, and GOGC Backlog

## Background

During the 2026-12-26 Home Mac canary #89/#90 memory and I/O review, three secondary steady-state footprint / CPU items were parked in `todo/` backlog behind higher-leverage changes (Ticket A: rationale corpus idle expiry + single-flight; Ticket B: live snapshot single-parse sharing; Ticket D: memory step attribution). On 2026-12-29 (Home WB `(10494)=a`, `(10495)=a`), the `CompanionPackStore` byte residency item (`(9481)`) was migrated into `261229-refactor-daemon-whiteboard-slots-and-cache-residency`, narrowing this backlog ticket to the two remaining independent items:

1. **Darwin live-source asset polling (~815-820 stat/s, 5-11% CPU):** `agents-plugin-tool/internal/wsdevassets/watch_other.go:1-6` (`!linux && !windows`) returns `nil, nil`, forcing `fullScan` (`watch.go:128`) on a 1 s ticker (`:148`) walking all asset roots (`:216-223`, `assetPaths` at `watch_state.go:12-17`). Measured at ~815-820 stat/s (95-98% of daemon file I/O, 5-11% CPU) in `ai-docs/perf/home-sub-dogfood-handoff-261224.local.json:984,1115`. `wsdirwatch.Start` (`watch.go:41`, `watch_darwin.go:20,126-147`) watches immediate directory entries only with per-file kqueue FDs, skips subdirectories, and caps at 128 files/dir (`ErrUnsupported`), while `WatchSubtree` is Windows-only (`watch.go:1-6`). Thus `wsdirwatch` is NOT drop-in for ~810-entry asset trees without recursive directory handling + FD budget or Darwin FSEvents.
2. **`GOGC` / `GOMEMLIMIT` tuning trial:** Neither `GOGC`, `GOMEMLIMIT`, `SetGCPercent`, nor `SetMemoryLimit` is configured in `agents-plugin-tool/` Go code or `scripts/`. At Canary `#116`, runtime memory (`HeapSys - HeapReleased`) was `~2112 MiB` (cold-start `gc_heap_live` is `554.62 MiB`), so any trial lowering `GOGC` or setting `GOMEMLIMIT` trades higher GC CPU against lower RSS and MUST NOT be decided or proposed to the Owner until `261229-refactor-daemon-whiteboard-slots-and-cache-residency` lands and is measured via `python3 scripts/dev.py pprof heap` and `/api/self/metrics` (zero-code `GOMEMLIMIT` env trial remains optional).

## Decisions

- **Narrowing & CompanionPackStore migration (Home WB `(10494)=a`, `(10495)=a`, 2026-12-29):** Migrated `CompanionPackStore` byte residency (`(9481)`) into `261229-refactor-daemon-whiteboard-slots-and-cache-residency`, and kept `GOGC`/`GOMEMLIMIT` (`(9482)`) held here pending post-diet Canary RSS/CPU measurements alongside the Darwin `wsdevassets` live-source watcher (`(9480)`).

## Open Decision Queue

Last ID: (9483)

(9480) [open] [technical] Darwin recursive watcher backend — FSEvents vs bounded recursive kqueue over directory nodes (wsdirwatch currently uses per-file kqueue capped at 128 files/dir and skips subdirs, so ~810-entry live-source trees hit ErrUnsupported; FSEvents avoids FD exhaustion while keeping native-event authority per 261223 (6870)).

(9482) [open] [policy] Trial lowering GOGC (e.g. GOGC=50) or setting GOMEMLIMIT — HELD pending before/after RSS and CPU measurements after `261229-refactor-daemon-whiteboard-slots-and-cache-residency` lands. Context: lowering GOGC or setting a tight GOMEMLIMIT shrinks steady heap headroom at the cost of more frequent GC CPU cycles (`modernc.org/sqlite` off-heap allocations remain outside `GOMEMLIMIT`). Options: (a) keep Go default GOGC=100 if the memory diet brings RSS within budget; (b) trial lower GOGC (e.g. 50) on Home Mac canary; (c) set a soft GOMEMLIMIT cap. Recommendation: defer this Owner policy question until post-diet Canary RSS/CPU numbers are measured.

(9483) [open] [technical] Backlog decomposition before ready/ promotion — split the remaining two independent workstreams (Darwin `wsdevassets` watcher `(9480)` vs `GOGC`/`GOMEMLIMIT` `(9482)`) into separate tickets if scheduled on different timelines, rather than blocking the Darwin watcher on GOGC measurement.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Backlog hold (`todo/` ONLY):** Do NOT promote to `ready/` or start implementation until open items (9480), (9482), and (9483) are settled (or split) and post-diet Canary measurements are recorded.
- Preserve native-event authority on Darwin live-source watching — do not content-hash full asset trees (`261223-refactor-wsdashboard-devassets-heap-floor` `(6870)`). Gitdir markers remain polled (`watch.go:224-233`).
- Expected compatibility tier: T0 (internal watcher/runtime tuning; verify before promotion).

## Phases

### Phase 1: Native Darwin Live-Source Watcher

- Darwin watcher: `wsdevassets/watch_test.go`, `watch_cleanup_test.go`, `retirement_test.go`, `wsdirwatch/watch_darwin_test.go`, `watch_file_darwin_test.go`. Target: eliminate the 1 s ~815 stat/s `fullScan` on macOS while keeping event debounce (40 ms, `watch.go:150-159`) and gitdir marker polling intact.

### Phase 2: Post-Diet Measurement Gate and Optional GOGC/GOMEMLIMIT Trial

Strictly gated on Owner policy answer (9482) AFTER `261229-refactor-daemon-whiteboard-slots-and-cache-residency` before/after `python3 scripts/dev.py pprof heap` and `/api/self/metrics` numbers are recorded. Do not execute without explicit Owner approval.
