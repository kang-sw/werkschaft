---
title: 데몬 상주 메모리·Darwin 라이브소스 워처·컴패니언 팩 RAM 및 GOGC 후속 개선
related:
  261223-refactor-wsdashboard-devassets-heap-floor: prior devassets heap floor work (6869 retention, 6870 native-event authority)
  261226-refactor-live-snapshot-publish-single-parse-sharing: prerequisite measurement — evaluate GOGC only after Tickets A and B land and are measured
  261226-feat-unified-updates-popover-daemon-and-companion-packs: touches companion_pack_store.go
  261206-epic-werkschaft-extensibility-and-unified-marketplace: also lists companion_pack_store.go
---

# Follow-Up Daemon Steady-State Memory, Darwin Live-Source Watcher, and GOGC Backlog

## Background

During the 2026-12-26 Home Mac canary #89/#90 memory and I/O review, three secondary steady-state footprint / CPU items were identified and intentionally parked in `todo/` backlog behind higher-leverage changes (Ticket A: rationale corpus idle expiry + single-flight; Ticket B: live snapshot single-parse sharing; Ticket D: memory step attribution):

1. **Darwin live-source asset polling (~815-820 stat/s, 5-11% CPU):** `agents-plugin-tool/internal/wsdevassets/watch_other.go:1-6` (`!linux && !windows`) returns `nil, nil`, forcing `fullScan` (`watch.go:128`) on a 1 s ticker (`:148`) walking all asset roots (`:216-223`, `assetPaths` at `watch_state.go:12-17`). Measured at ~815-820 stat/s (95-98% of daemon file I/O, 5-11% CPU) in `ai-docs/perf/home-sub-dogfood-handoff-261224.local.json:984,1115`. `wsdirwatch.Start` (`watch.go:41`, `watch_darwin.go:20,126-147`) watches immediate directory entries only with per-file kqueue FDs, skips subdirectories, and caps at 128 files/dir (`ErrUnsupported`), while `WatchSubtree` is Windows-only (`watch.go:1-6`). Thus `wsdirwatch` is NOT drop-in for ~810-entry asset trees without recursive directory handling + FD budget or Darwin FSEvents.
2. **Companion pack resident RAM (~47 MiB live):** `agents-plugin-tool/internal/wsdashboard/companion_pack_store.go:31,83-97,116-145,272` eagerly reads every pack's bytes (`io.ReadAll`) into `CompanionPackStore.active` on first `snapshot()` and swaps on `reload()` with no idle eviction (caps: 128 MiB total `:25`, 40 MiB/pack, 32 MiB VRM, 4 MiB VRMA at `companion_pack_vrm.go:18-20`, 2 MiB other `:24`; sidecar uncounted `:229-231`). Serving (`companion_pack_routes.go:120-160`) returns the cached slice with `ETag=rev` and `409` on `?rev=` mismatch (`:135-140`); other consumers include `editPack`, `export`, `install`, and studio routes (`companion_studio_events.go:143-145`).
3. **`GOGC` / `GOMEMLIMIT` tuning trial:** Neither `GOGC`, `GOMEMLIMIT`, `SetGCPercent`, nor `SetMemoryLimit` is configured in `agents-plugin-tool/` Go code or `scripts/`. Any trial lowering `GOGC` trades higher GC CPU against lower RSS and MUST NOT be decided or proposed to the Owner until Tickets A and B land and are measured via `python3 scripts/dev.py pprof heap` and `/api/self/metrics`.

## Open Decision Queue

Last ID: (9483)

(9480) [open] [technical] Darwin recursive watcher backend — FSEvents vs bounded recursive kqueue over directory nodes (wsdirwatch currently uses per-file kqueue capped at 128 files/dir and skips subdirs, so ~810-entry live-source trees hit ErrUnsupported; FSEvents avoids FD exhaustion while keeping native-event authority per 261223 (6870)).

(9481) [open] [technical] Companion pack byte residency policy — lazy on-demand disk read behind a rev-checked bounded byte LRU vs keeping only the active pack resident and evicting inactive packs after an idle TTL (must preserve immutable rev-consistent HTTP 409 mismatch checks and edit/export/install/studio snapshot invariants).

(9482) [open] [policy] Trial lowering GOGC (e.g. GOGC=50) or setting GOMEMLIMIT — HELD pending before/after RSS and CPU measurements from Tickets A and B. Context: lowering GOGC shrinks steady heap headroom at the cost of more frequent GC CPU cycles. Options: (a) keep Go default GOGC=100 if Tickets A+B bring RSS within budget; (b) trial lower GOGC (e.g. 50) on Home Mac canary; (c) set a soft GOMEMLIMIT cap. Recommendation: defer this Owner policy question until Tickets A and B are measured.

(9483) [open] [technical] Backlog decomposition before ready/ promotion — split independent workstreams (Darwin watcher vs companion pack RAM vs GOGC) into separate tickets if scheduled on different timelines, rather than blocking all three on GOGC measurement.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Backlog hold (`todo/` ONLY):** Do NOT promote to `ready/` or start implementation until open items (9480)-(9483) are settled (or split) and Tickets A and B have landed with before/after measurements.
- Preserve native-event authority on Darwin live-source watching — do not content-hash full asset trees (`261223-refactor-wsdashboard-devassets-heap-floor` `(6870)`). Gitdir markers remain polled (`watch.go:224-233`).
- Companion pack byte eviction must preserve rev-consistent serving (`409` on `?rev=` mismatch, `companion_pack_routes.go:135-140`) and atomic snapshot invariants.
- Expected compatibility tier: T0 (internal watcher/cache/runtime tuning; verify before promotion).

## Phases

### Phase 1: Native Darwin Live-Source Watcher and Companion Pack Byte Residency

- Darwin watcher: `wsdevassets/watch_test.go`, `watch_cleanup_test.go`, `retirement_test.go`, `wsdirwatch/watch_darwin_test.go`, `watch_file_darwin_test.go`. Target: eliminate the 1 s ~815 stat/s `fullScan` on macOS while keeping event debounce (40 ms, `watch.go:150-159`) and gitdir marker polling intact.
- Companion pack RAM: `wsdashboard/companion_pack_{store,routes,vrm,clips,install,export,unpack}_test.go`. Target: bound resident pack bytes without breaking `ETag=rev`, `409` rev mismatch, or studio/edit/export/install routes, and account for sidecar bytes (`:229-231`).

### Phase 2: Post-A/B Measurement Gate and Optional GOGC/GOMEMLIMIT Trial

Strictly gated on Owner policy answer (9482) AFTER Tickets A and B before/after `python3 scripts/dev.py pprof heap` and `/api/self/metrics` numbers are recorded. Do not execute without explicit Owner approval.
