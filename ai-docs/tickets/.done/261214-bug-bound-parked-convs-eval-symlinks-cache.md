---
title: "대기(parked) 세션 점유 조회 시 반복 eval_symlinks 제거(보유 정규 경로 재사용)"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: companion Windows V3 file-I/O reduction
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e5d964903dd74d16
sage-review-completeness-reviewed: e5d964903dd74d16
completed: 2026-12-14
---

# Reuse Retained Canonical Bindings in boundParkedConvs to Eliminate Repeated EvalSymlinks

## Background

Office PC Canary Run #34 (`PID 11284`, Windows + AhnLab V3) flagged `agents-plugin-tool/internal/wsagent/agent_spawn.go:579:eval_symlinks` at **+18,054 calls in a ~50s window** (>55% of total daemon `file_io_delta`), driving elevated `ASDSvc` (+99.69s CPU) and `PFDlpMon` (+47.17s CPU) overhead during concurrent worker spawns and worktree pool acquisitions.

Root-cause investigation traced the hotspot to `boundParkedConvs` (`agents-plugin-tool/internal/wsagent/runner_park.go:518-530`):

- Resident conversations in `boundConvs` (`wsagent/worktree_release.go:469-487`) already use pre-resolved `canonRoot`/`canonCwd` with zero file I/O (`:478-480`).
- However, `boundConvs` line 486 appends `boundParkedConvs(target)`, which iterates over **every parked session record** (`parkedRecords()`, `runner_park.go:304-315`) and calls `canonicalBinding(rec)` (`worktree_release.go:44-46`) = up to **2× `canonicalWorktreePath` (`wsstate.EvalSymlinks` at `agent_spawn.go:579`, skipped only when `rec.Root` or `rec.workDir()` is empty at `:575-577`) per parked record on every single occupancy query**.
- Occupancy queries fire per pool candidate during `worktree.acquire` (`mcp/server_dispatch_git_worktree.go:344` -> `mcp/worktree_release.go:693-703` `inspectWorktreeAcquireOccupancy`, called via `mcp/worktree_provisioning.go:322-336` `inspectReusableWorktree` inside the `provisionWorktreeAttempt` candidate loop at `:464-535,509`; plus the `worktreeBusy` fallback at `mcp/worktree_release.go:354-360`, `mcp/worktree_tools.go:467`, `mcp/worktree_provisioning.go:334`), during `worktree.release` (`mcp/worktree_release.go:328-346` `checkWorktreeBoundChildren`, `:386-408` `checkWorktreeReleaseNotice`, `:710-735` `closeOwnedIdleWorktreeChildren` -> `wsagent/worktree_release_idle.go:18` `CloseIdleWorktreeChildren`, and `wsagent/worktree_release.go:414-428` `CheckoutReleased`), during `worktree.remove` (`mcp/worktree_remove.go:262-279`, `wsagent/worktree_delete.go:51` `DeleteIdleWorktree`), and on forwarded `worktree.children` (`wsagent/children.go:307-330`). With ~270 sessions on the Office PC daemon, concurrent pool scans multiply into tens of thousands of Windows `EvalSymlinks` calls (each querying per-component reparse/junction attributes under AhnLab V3 at 10–100× syscall cost).
- Parked records already populate retained canonical bindings in `closedIndex` (`runner_closed_cache.go:20-26`) at startup (`runner_startup.go:266,290` -> `loadParked` in `runner_park.go:91-116`), on runtime archive adoption (`runner_archive.go:186` -> `loadParked`), and on runtime parking (`conv.maybePark` in `runner_park.go:449` -> `noteParkedWorktreeBindingLocked` in `worktree_snapshot.go:136-141`, copying `c.canonRoot`/`c.canonCwd` resolved once in `startConvWithCursor` at `runner_conversation.go:238-240`), while closed-cache updates preserve `worktreeRoot`/`worktreeCwd` (`indexClosedLocked` in `runner_closed_cache.go:125`, pinned by `closedPinnedLocked` at `:151`). `WorktreeChildrenSnapshot` (`worktree_snapshot.go:16-61,128-134`) already reads those retained canonical bindings with zero file I/O (retaining load/park-time symlink resolution across post-load symlink retargeting, as pinned in `worktree_snapshot_test.go:62-101`, matching resident `boundConvs` `canonRoot`/`canonCwd`), while `startup_binding.go:27-55` memoizes per path (`startup_residency_test.go:106-108`). Only `boundParkedConvs` discards that retained canonical state and re-runs `EvalSymlinks` on every query.

## Decisions

- **Reuse retained canonical bindings in `boundParkedConvs` (primary) with safe fallback:**
  - Read retained canonical `worktreeRoot`/`worktreeCwd` from `closedIndex` (mirroring `WorktreeChildrenSnapshot` / `retainedWorktreePath` in `worktree_snapshot.go:11-17,40-49,128-141`) so steady-state occupancy queries perform **zero** `EvalSymlinks` calls per parked record.
  - When a parked record lacks retained canonical paths (fallback edge case), memoize `canonicalWorktreePath` per query call (matching `memoizeStartupPath` in `startup_binding.go:27-55`) so repeated identical pool roots resolve at most once per query instead of 2×N times.
  - **Never cache failed `EvalSymlinks` lookups:** absent paths intentionally fall back to cleaned paths (`agent_spawn.go:309-315,574-582`) because worktree provisioning creates directories later.
- **(01) Retain only successful resolutions; unresolved paths re-resolve per query.** Track, per binding path, whether `canonicalWorktreePath`'s `EvalSymlinks` succeeded (a resolved-bit on the path resolution carried through `resolvedAgentBinding`, the startup binding memo, and the resident `conv` so `maybePark` can pass it). `noteParkedWorktreeBindingLocked` stores `worktreeRoot`/`worktreeCwd` only for resolved paths and stores `""` for an unresolved one; `boundParkedConvs` re-runs the per-call memoized `canonicalWorktreePath` for any `""` slot. Retained-for-resolved over retained-for-all (resident `canonRoot`/`canonCwd` style) - the existing "never cache failed lookups" decision exists because pool paths absent at park/load time are reprovisioned later at the same spelling, and freezing the cleaned spelling could miss occupancy when the canonical target differs (junction/symlink ancestor). Uncertainty: permanently-absent parked bindings keep paying one `EvalSymlinks` per path per query; expected rare, and the regression test pins resolved-path queries at zero.
- **(02) Parked bindings adopt load/park-time symlink retention.** A retained resolved binding is not invalidated when a symlink/junction in its path is retargeted after load or park; it is refreshed only when the record is unparked (`startConvWithCursor` re-resolves). Retention over per-query re-resolution - this is the exact semantics resident `boundConvs` (`worktree_release.go:478-480`) and `WorktreeChildrenSnapshot` (`worktree_snapshot_test.go:62-101`) already apply to admission/observation, and per-query re-resolution is the cost this ticket removes.
- **(03) `""` is the fallback sentinel, with no extra emptiness guard.** `boundParkedConvs` treats an empty retained slot as "resolve now" and calls the memoized `canonicalWorktreePath(rec.Root)` / `canonicalWorktreePath(rec.workDir())`; for a legitimately empty `rec.Root`/`workDir()` that returns `""` with zero I/O (`agent_spawn.go:575-577`). Sentinel over a separate `populated` flag - no added state, identical result, and `WorktreeChildrenSnapshot`'s existing `""` fallback to cleaned `s.state.Root`/`Cwd` (`worktree_snapshot.go:40-49`) keeps its output byte-identical for unresolved paths (`retainedWorktreePath` must trim before `filepath.Clean`, as `canonicalWorktreePath` does at `agent_spawn.go:574-578`, so whitespace-padded spellings render as before). A parked id with no `closedIndex` entry counts as two `""` slots.
- **Standalone bug ticket routed to `ticket-worker-elevated`:** Kept separate from `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (distinct package/files: worktree occupancy vs dashboard rail projection) and ticketed per Delegation Gate because worktree admission correctness on Windows symlinks/junctions is security- and correctness-sensitive.
- **Compatibility tier: T0 transparent.** Purely internal daemon occupancy lookup optimization; zero MCP schema, wire (`worktree.children` response), `/mcp` hello, store, or manifest changes.
- **Rejected:** Folding into the dashboard rail pprof ticket (unrelated package/domain); case-folding cache keys (keep exact-string keys and rely on `worktreePathContains` Windows case-folding at `agent_spawn.go:598-600`); caching `EvalSymlinks` failure results for non-existent paths; retaining the cleaned fallback spelling for unresolved parked paths (01); invalidating retained parked bindings on symlink retargeting (02); a separate `populated` flag beside the `""` sentinel (03).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/ws-mcp.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve exact Windows symlink, junction/reparse-point, long-path, and case-insensitive containment semantics (`agent_spawn.go:573-609`); never compare cached canonical paths directly against raw uncanonicalized record paths.
- Preserve absent-path fallback behavior (`agent_spawn.go:309-315,574-582`) and ensure every path entering `r.parked` (`loadParked` at startup and archive adoption, `maybePark` at runtime) populates retained canonical bindings in `closedIndex` via `noteParkedWorktreeBindingLocked` for every successfully resolved path (unresolved paths retain `""` per (01)).
- Pin `eval_symlinks` file-I/O counts per occupancy query in a regression test mirroring `agents-plugin-tool/internal/wsagent/startup_residency_test.go:106`.
- `boundParkedConvs` must snapshot `(rec, worktreeRoot, worktreeCwd)` from `r.parked`/`r.closed`/`closedIndex` under one `r.mu` hold, then release `r.mu` before any fallback `EvalSymlinks` and before `r.unpark` (which takes `r.mu` itself); never perform filesystem I/O under `r.mu`.
- Out of scope: resident `boundConvs` semantics (`canonRoot`/`canonCwd` retained even when unresolved) stay unchanged; the resolved-bit on `conv` exists only to feed `maybePark`. `WorktreeChildrenSnapshot` output stays unchanged.

## Prior Decisions

- 261214-bug-session-children-full-key-store-scan (2026-12-14, Decisions): "Track and fix this bottleneck in a standalone bug ticket separate from 261214-bug-bound-parked-convs-eval-symlinks-cache..." — bearing: supports
- 261212-bug-daemon-resident-memory-watchers-and-lead-parking (2026-12-12, Decisions; ticket dropped 2026-12-12 unimplemented, so not binding): "read cached closedIndex bindings in boundParkedConvs (0 EvalSymlinks), and split non-unparking occupancy queries from mutating unparks (T0)." — bearing: supports (the unpark split is not adopted here; `boundParkedConvs` keeps unparking matched records)
- 261213-bug-agent-alive-exec-wait-and-active-descendants (2026-12-14, Result): "AgentRecord.Alive, WorktreeChildrenSnapshot.Live and ActiveChildrenInWorktree.Live also OR in observed live exec." — bearing: constrains
- da94905c (2026-12-09, commit): "Acquire/release/remove retain ActiveChildrenInWorktree; list uses only retained resident, parked, dead, and retired process metadata, known release timestamps, and canonical paths captured at park/startup." — bearing: constrains
- 236a6ad2 (2026-12-09, commit): "Canonical resolutions 31/306 -> 2/2; ancestor Lstats 60/610 -> 10/10; marker reads and registration Lstats 6/61 -> 2/2." — bearing: supports
- 48ef4fcb (2026-12-09, commit): "OwnsLive includes parked ownership and must keep its heartbeat/index contract. SessionExecution provides a separate memory-only execution lookup, including leads, without rehydrating parked sessions..." — bearing: supports
- 3cbd752a (2026-11-27, commit): "Parked child = in r.closed with r.parked[id]=true and empty ClosedAt, a closedRows waiting entry, a parkStop mail watch and no goroutine; unpark is single-flight via r.unparking." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/runner_park.go`, `worktree_snapshot.go`, `worktree_release.go` (`resolvedAgentBinding`), `startup_binding.go`, `runner_conv.go`/`runner_conversation.go` (resolved-bit on `conv`), `agent_spawn.go` (resolution helper), and `wsagent` regression test files |
| scope.surface | internal | `boundParkedConvs` (`runner_park.go:518`), `closedIndex` (`runner_closed_cache.go:20`), `noteParkedWorktreeBindingLocked` (`worktree_snapshot.go:136`) are package-internal |
| scope.new_public_symbol | no | No new exported Go symbols or MCP tools/fields |
| scope.new_type_contract | no | No new public types, wire payloads, or on-disk store fields |
| scope.test_surface | existing | `agents-plugin-tool/internal/wsagent/startup_residency_test.go`, `worktree_snapshot_test.go`, `worktree_release_test.go` |
| complexity.reuse_points | confirmed | `closedIndex` `worktreeRoot`/`worktreeCwd` (`runner_closed_cache.go:25`, `worktree_snapshot.go:40-49,136-141`), `memoizeStartupPath` (`startup_binding.go:27-42`), `wsstate.FileIOCounters()` (`file_io_counts.go:55`) |
| complexity.side_effect_risk | moderate | Affects worktree occupancy admission (`ActiveChildrenInWorktree`, `CheckoutReleased`, `DeleteIdleWorktree`) for parked children |
| risk.correctness | high | Worktree reuse/release/removal guards depend on `boundParkedConvs`; stale absent-path fallback or retargeted symlinks risk misclassifying occupancy |
| risk.fit | moderate | Must align with `WorktreeChildrenSnapshot`, resident `boundConvs` (`canonRoot`/`canonCwd`), `closedIndex` retention, and `r.mu` lock order around `unpark` |
| risk.test | moderate | Needs `wsstate.FileIOCounters()` `eval_symlinks` count pinning on `w5090` plus symlink/junction, absent-path, and runtime `maybePark` coverage |
| risk.security_or_contract | moderate | Windows symlink/junction worktree containment and `worktree.release` boundary isolation (`CheckoutReleased`) are security- and isolation-sensitive |

## Phases

### Phase 1: Eliminate Repeated EvalSymlinks in boundParkedConvs

1. **Carry resolution success with each binding path ((01); `agent_spawn.go`, `worktree_release.go`, `startup_binding.go`, `runner_conv.go`, `runner_conversation.go`, `runner_park.go`):**
   - Add a package-internal resolution form of `canonicalWorktreePath` that also reports whether `EvalSymlinks` succeeded; keep `canonicalWorktreePath` / `CanonicalWorktreePath` behavior unchanged for existing callers.
   - Carry the per-path resolved bits through `resolvedAgentBinding` (`resolveAgentBinding`, `canonicalBinding` callers), the startup binding scan's canonical memo (`newStartupBindingScan`), and the resident `conv` (set beside `canonRoot`/`canonCwd` in `startConvWithCursor`).
   - `loadParked` and `maybePark` pass the bits to `noteParkedWorktreeBindingLocked`, which retains a path only when resolved and `""` otherwise.
2. **Reuse retained canonical bindings in `boundParkedConvs` (`runner_park.go:518-530`):**
   - Under one `r.mu` hold, snapshot each parked record with its `closedIndex` `worktreeRoot`/`worktreeCwd` (same source as `WorktreeChildrenSnapshot`); after unlocking, use each non-empty retained path directly and resolve each `""` slot through a per-call memoized `canonicalWorktreePath` that never stores a failed resolution ((01), (03)); then `unpark` matches as today.
   - A parked id with no `closedIndex` entry (tests set `r.parked[id]=true` directly in `native_discard_*_test.go`, or call `registerParkedLocked` without `noteParkedWorktreeBindingLocked` at `harness_switch_test.go:1291`, `remote_mail_test.go:237`) takes the fallback for both slots, keeping today's re-resolving behavior.
   - Audit every site that enters, updates, or leaves `r.parked` (`loadParked`, `maybePark`, `unparkWithGen`, `indexClosedLocked`, archive adoption) to confirm retained bindings stay accurate across park/reload/unpark transitions; per (02), a retained resolved binding refreshes only on unpark.
   - Audit every occupancy caller for an absent target: a parked binding retained through a junction/symlink ancestor no longer matches a target whose path has vanished (target falls back to its cleaned spelling), as resident `boundConvs` already behaves. Confirm no caller (e.g. acquire inspecting a vanished pool slot) reuses or removes a slot on such a query while a parked child remains bound; if one does, guard it or record the case in the Result.
3. **Regression tests and verification (`w5090`):**
   - Add a regression test (mirroring `startup_residency_test.go:106`) with many parked records across shared worktree roots verifying:
     - `ActiveChildrenInWorktree` / `CheckoutReleased` match exact occupancy semantics (including symlink/junction targets and absent paths), for records parked both by `loadParked` (startup) and by runtime `maybePark`.
     - A parked binding absent at load/park and later created under a symlinked/junction ancestor is still found by the next occupancy query (unresolved slot re-resolves, (01)).
     - A parked binding whose symlink is retargeted after park keeps its retained target until unpark (02), matching `WorktreeChildrenSnapshot`.
     - `WorktreeChildrenSnapshot` output is unchanged for resolved and unresolved parked bindings.
     - `wsstate.FileIOCounters()` (`wsstate/file_io_counts.go:55`) `eval_symlinks` delta across repeated occupancy queries is O(1) (only target canonicalization, zero per-parked-record `EvalSymlinks`): the counter is process-global, so the test must not run in parallel, must pin the exact delta of the entry point it calls, and must assert the delta is independent of the number of parked records (the `startup_residency_test.go:106` pattern).
     - Parked ids without a `closedIndex` entry still match occupancy via the fallback.
   - Run `go vet ./...` and `go test -race ./internal/wsagent ./internal/mcp` on `w5090`.

### Result (8f9fa7a2) - 2026-12-14

- **Landed (ace8c363, production):** `resolveWorktreePath` (`agent_spawn.go`) reports EvalSymlinks success (`canonicalWorktreePath`/`CanonicalWorktreePath` unchanged). `resolveBindingPaths(rec, resolve)` replaces `canonicalBinding` and fills `resolvedAgentBinding.rootResolved/cwdResolved`. The startup scan memoizes `(path, resolved)` behind the existing `canonical` memo. `conv.canonRootResolved/canonCwdResolved` are set in `startConvWithCursor` and feed only `maybePark`. `noteParkedWorktreeBindingLocked(id, root, cwd, rootResolved, cwdResolved)` stores `""` for unresolved slots. `boundParkedConvs` snapshots `(rec, closedIndex worktreeRoot/worktreeCwd)` under one `r.mu` hold. It then resolves only `""` slots, through `memoizeResolvedWorktreePath`, a per-call memo that never stores a failure; it resolves cwd lazily, only when root did not match. Unparking happens outside `r.mu`. `retainedWorktreePath` now trims before `Clean`, so `WorktreeChildrenSnapshot` output for unresolved bindings stays byte-identical.
- **Landed (8f9fa7a2, tests):** `parked_occupancy_test.go` adds `TestParkedOccupancy*`:
  - O(1) `eval_symlinks`: N=5 and N=40 give 0 for `boundParkedConvs` and 1 per query for `ActiveChildrenInWorktree` on non-matching targets. A matching query costs 3: 1 for the target plus 2 for the unparked record's re-resolution, independent of N.
  - `loadParked` and runtime `maybePark` occupancy through symlink aliases, including `CheckoutReleased`.
  - An absent path created later re-resolves (01).
  - A retargeted symlink keeps its park-time target until unpark (02).
  - Snapshot parity for whitespace-padded and `..` unresolved spellings, with zero I/O.
  - Fallback for a parked id with no `closedIndex` entry.
- **Entry-point audit:** every path into `r.parked` goes through `registerParkedLocked` (`loadParked` at startup and archive adoption, and `maybePark`), and both callers now note resolved bits. Test-only direct `r.parked` writers take the fallback. `unparkWithGen` re-resolves in `startConvWithCursor`. `indexClosedLocked` preserves retained paths. Re-parking overwrites them.
- **Absent-target audit:** `worktree.acquire` never reuses a vanished pool slot, because `inspectReusableWorktree` skips it at `resolveWorktreeProvisionAdmin` or `git status` before any reuse. Release and remove on a vanished target now behave as resident `boundConvs` already did: a parked binding retained through a symlinked ancestor no longer matches the target's cleaned spelling. A child woken later is refused by `goneBinding`/`releasedOnDisk` when it re-resolves. No guard was added.
- **Verification:**
  - `go vet ./...`: pass.
  - `GOOS=windows go vet ./internal/wsagent ./internal/mcp`: pass.
  - `go test -race -count=1 -timeout 40m ./internal/mcp`: ok.
  - `go test -race ./internal/wsagent` (full): failed in two runs on unrelated tests. Run 1: `TestCompactionHostedClaudeIgnoresLegacyAdvisory`, `TestCompactCutDurableWorkerSettlesAfterContinuation`, `TestPhase3ClaudeSlotPreflightTranscriptMigrationAnd2aRejection`. Run 2: `TestDurableWorkerStartsWithAuthenticatedMCPAndNoChild`, `TestChildWaitingExpiryRetriesAfterFailedClose`, and the Phase3 slot test again. Both runs show host trouble under full-suite load: a `git rev-parse` subprocess segfault, plus a ThreadSanitizer `CHECK failed` in run 1. All five tests pass under `-race -count=3/5` in isolation, and none touches the changed code.
  - `TestParkedOccupancy*`: pass with `-race -count=3` and individually in isolation.
- **Review (lite):** `code-review-lite` and `code-review-performance:medium` found no Critical or Important issues. Both raised the same Minor: the exact deltas on the process-global `FileIOCounters` could flake if background I/O from an earlier test lands in the measured window. This matches the existing `startup_residency_test.go`/`worktree_snapshot_test.go` pattern, so it was accepted.
