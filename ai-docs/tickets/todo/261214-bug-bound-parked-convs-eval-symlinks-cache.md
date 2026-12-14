---
title: "대기(parked) 세션 점유 조회 시 반복 eval_symlinks 제거(보유 정규 경로 재사용)"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: companion Windows V3 file-I/O reduction
---

# Reuse Retained Canonical Bindings in boundParkedConvs to Eliminate Repeated EvalSymlinks

## Background

Office PC Canary Run #34 (`PID 11284`, Windows + AhnLab V3) flagged `agents-plugin-tool/internal/wsagent/agent_spawn.go:579:eval_symlinks` at **+18,054 calls in a ~50s window** (>55% of total daemon `file_io_delta`), driving elevated `ASDSvc` (+99.69s CPU) and `PFDlpMon` (+47.17s CPU) overhead during concurrent worker spawns and worktree pool acquisitions.

Root-cause investigation traced the hotspot to `boundParkedConvs` (`agents-plugin-tool/internal/wsagent/runner_park.go:518-530`):

- Resident conversations in `boundConvs` (`wsagent/worktree_release.go:469-487`) already use pre-resolved `canonRoot`/`canonCwd` with zero file I/O (`:478-480`).
- However, `boundConvs` line 486 appends `boundParkedConvs(target)`, which iterates over **every parked session record** (`parkedRecords()`, `runner_park.go:304-315`) and calls `canonicalBinding(rec)` (`worktree_release.go:44-46`) = **2× `canonicalWorktreePath` (`wsstate.EvalSymlinks` at `agent_spawn.go:579`) per parked record on every single occupancy query**.
- Occupancy queries fire per pool candidate during `worktree.acquire` (`mcp/worktree_provisioning.go:322-333,347-350`), during `worktree.release` guards (`mcp/worktree_release.go:328-360`, `wsagent/worktree_release.go:414-428`), and on forwarded `worktree.children` (`wsagent/children.go:307-329`). With ~270 sessions on the Office PC daemon, concurrent pool scans multiply into tens of thousands of Windows `EvalSymlinks` calls (each querying per-component reparse/junction attributes under AhnLab V3 at 10–100× syscall cost).
- Parked records already resolve canonical paths at load (`runner_park.go:91-115` -> `noteParkedWorktreeBindingLocked` in `worktree_snapshot.go:136-141`), and `WorktreeChildrenSnapshot` (`worktree_snapshot.go:11-17,40-49,128-134`) already reads those retained canonical bindings with zero file I/O, while `startup_binding.go:27-55` memoizes per path (`startup_residency_test.go:106`). Only `boundParkedConvs` discards that retained canonical state and re-runs `EvalSymlinks` on every query.

## Decisions

- **Reuse retained canonical bindings in `boundParkedConvs` (primary) with safe fallback:**
  - Read retained canonical `worktreeRoot`/`worktreeCwd` from `closedIndex` (mirroring `WorktreeChildrenSnapshot` / `retainedWorktreePath` in `worktree_snapshot.go:11-17,40-49,128-141`) so steady-state occupancy queries perform **zero** `EvalSymlinks` calls per parked record.
  - When a parked record lacks retained canonical paths (fallback edge case), memoize `canonicalWorktreePath` per query call (matching `memoizeStartupPath` in `startup_binding.go:27-55`) so repeated identical pool roots resolve at most once per query instead of 2×N times.
  - **Never cache failed `EvalSymlinks` lookups:** absent paths intentionally fall back to cleaned paths (`agent_spawn.go:309-315,574-582`) because worktree provisioning creates directories later.
- **Standalone bug ticket routed to `ticket-worker-elevated`:** Kept separate from `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (distinct package/files: worktree occupancy vs dashboard rail projection) and ticketed per Delegation Gate because worktree admission correctness on Windows symlinks/junctions is security- and correctness-sensitive.
- **Compatibility tier: T0 transparent.** Purely internal daemon occupancy lookup optimization; zero MCP schema, wire (`worktree.children` response), `/mcp` hello, store, or manifest changes.
- **Rejected:** Folding into the dashboard rail pprof ticket (unrelated package/domain); case-folding cache keys (keep exact-string keys and rely on `worktreePathContains` Windows case-folding at `agent_spawn.go:598-600`); caching `EvalSymlinks` failure results for non-existent paths.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/ws-mcp.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve exact Windows symlink, junction/reparse-point, long-path, and case-insensitive containment semantics (`agent_spawn.go:573-605`); never compare cached canonical paths directly against raw uncanonicalized record paths.
- Preserve absent-path fallback behavior (`agent_spawn.go:309-315,574-582`) and ensure parked records created/updated at runtime always populate retained canonical bindings in `closedIndex` (`noteParkedWorktreeBindingLocked`).
- Pin `eval_symlinks` file-I/O counts per occupancy query in a regression test mirroring `agents-plugin-tool/internal/wsagent/startup_residency_test.go:106`.

## Phases

### Phase 1: Eliminate Repeated EvalSymlinks in boundParkedConvs

1. **Reuse retained canonical bindings (`agents-plugin-tool/internal/wsagent/runner_park.go`, `worktree_snapshot.go`):**
   - Update `boundParkedConvs` (`runner_park.go:518-530`) to read retained canonical `worktreeRoot`/`worktreeCwd` from `closedIndex` (same source as `WorktreeChildrenSnapshot`), falling back to per-call memoized `canonicalWorktreePath` only when a parked record has no retained canonical binding (never caching failed resolutions).
   - Audit all sites creating or updating parked records (`runner_park.go`, `worktree_snapshot.go`) to confirm `noteParkedWorktreeBindingLocked` keeps retained canonical bindings accurate across park/reload/unpark transitions.
2. **Regression tests and verification (`w5090`):**
   - Add a regression test (mirroring `startup_residency_test.go:106`) with many parked records across shared worktree roots verifying:
     - `ActiveChildrenInWorktree` / `CheckoutReleased` match exact occupancy semantics (including symlink/junction targets and absent paths).
     - `wsstate.FileIOCounts()` `eval_symlinks` delta across repeated occupancy queries is O(1) (only target canonicalization, zero per-parked-record `EvalSymlinks`).
   - Run `go vet ./...` and `go test -race ./internal/wsagent ./internal/mcp` on `w5090`.
