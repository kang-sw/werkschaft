---
title: "테스트 비결정성 Phase 1: 확인된 캐시 무효화·백그라운드 고루틴 종료 join 6곳 즉시 봉합"
parent: 261210-epic-test-nondeterminism-elimination
related:
  261210-refactor-wsagent-race-timeout-and-acp-recovery-stability: sibling test reliability track
---

# Seal Six Confirmed Non-Deterministic Cache and Background Shutdown Join Boundaries

## Background

During v0.55.5 release CI verification and the subsequent 4-axis static audit (`test-nondeterminism-elimination`, 2026-12-10), six concrete sibling defects to the `hudTierCache` leak were identified across `wsconfig`, `execjob`, `mcp`, and `wsagent`:

1. **`internal/wsconfig/compaction_summary_compat_test.go` (`TestCompactionSummaryDowngradeRewriteAndReopen`, lines 78–95):** rewrites config directly via `os.WriteFile` and constructs a fresh resolver without invalidating the global watcher/revision-backed `wsconfig` snapshot (`internal/wsconfig/ram_snapshot.go`), risking stale snapshot reads before watcher notification arrives.
2. **`internal/execjob/hosted.go` (lines 381, 389, 421, 674, 700 vs `Close` lines 1105–1119):** retirement and reconciliation goroutines are not deterministically joined before `Close` tears down quit channels, timers, and stores.
3. **`internal/mcp/whiteboard_retirement.go` (lines 29, 46, 62):** detached filesystem sweep guarded only by a global dedup map with no completion handle to drain/join during test or server shutdown.
4. **`internal/mcp/lead_mail_parked.go` (lines 42, 87):** stop path does not synchronize/join with an already-copied watch scan in flight.
5. **`internal/wsagent/werk_local_window_cache.go` (lines 126–128):** background probe launched with `context.Background()` detaches from runner shutdown (`r.wg`), letting probes run past teardown and emit I/O into subsequent tests.
6. **`internal/mcp/hosted_render.go` (line 122):** async release goroutine lacks a completion/join handle on shutdown.

Leaving these six confirmed leaks open allows stale config reads and post-teardown file I/O to contaminate subsequent tests across packages even when `t.Parallel()` is off.

## Decisions

- **(3259)=a (confirmed 2026-12-10):** Seal the 6 already-confirmed non-determinism boundaries first as Child 1 of `261210-epic-test-nondeterminism-elimination`, ahead of the larger `ConfigStore`, instance I/O observer, and guardrail children.
  - Rejected: deferring these 6 known fixes until after a broader 40+ candidate audit or `ConfigStore` rewrite (leaves live CI failure vectors unaddressed).

## Open Decision Queue

Last ID: (3288)

- (3287) [open] [technical] Single Phase 1 scope for the 6 confirmed boundaries + barrier-driven shutdown join tests (`T0 transparent`), with Children 2–5 kept `Planned:` on the epic until Child 1 lands
  - Single Phase 1 fixing all 6 confirmed sites (`compaction_summary_compat_test.go` + 5 unjoined goroutine paths) with deterministic barrier tests and `T0 transparent` compatibility over splitting into 6 micro-tickets or pre-drafting Children 2–5 before Phase 1 surfaces concrete shutdown patterns.
- (3288) [open] [announced] Ticket placement at `todo/261210-epic-test-nondeterminism-elimination.md` and `todo/261210-bug-test-nondeterminism-immediate-cache-and-shutdown-joins.md` (`parent: 261210-epic-test-nondeterminism-elimination`)
  - Citation: Owner decision `(3259)=a` (2026-12-10).

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — event-driven synchronization (channels/barriers), CI-aware bounded waits (`wstestutil`), no new `time.Sleep` or `< 1s` `time.After`, and `TestTestwaitRatchet` compliance.
  - `ai-docs/manuals/performance.md` — zero extra hot-path file I/O or lock contention on interactive request paths; shutdown joining must not block unrelated live requests.
  - `ai-docs/manuals/release-compatibility.md` — `T0 transparent`; preserve all on-disk formats, MCP wire shapes, and backward-compatible signatures.
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local leakage into shipped surfaces.
- **No goroutine-abandonment shortcuts:** Every fixed background routine must either be cancelled and joined via a WaitGroup/done channel before its owner's `Close`/`Stop` returns, or expose an explicit drain/shutdown hook called in production teardown and test cleanup.
- **Scope boundary:** Fix only the 6 confirmed sites and their unit/shutdown tests. Do not introduce `ConfigStore` (Phase 2), instance I/O observers (Phase 3), or repo-wide `goleak` wiring (Phase 4) here.

## Phases

### Phase 1: Seal Confirmed Config Invalidation and Five Background Shutdown Joins

1. **`wsconfig` compat test boundary:**
   - Fix `TestCompactionSummaryDowngradeRewriteAndReopen` (`agents-plugin-tool/internal/wsconfig/compaction_summary_compat_test.go`) to invalidate the written path deterministically (matching the `wsconfig.InvalidatePath` contract) before reopening with a fresh resolver, and verify zero stale reads under repeated `-race` runs.
2. **Deterministic shutdown joins for the 5 audited goroutine paths:**
   - `agents-plugin-tool/internal/execjob/hosted.go`: track and join retirement/reconciliation goroutines (and cancel their contexts/timers) during `Close` before closing/tearing down backing stores.
   - `agents-plugin-tool/internal/mcp/whiteboard_retirement.go`: attach explicit completion tracking / wait hook to the background retirement sweep so server/test teardown deterministically drains in-flight sweeps (and cleans dedup state safely).
   - `agents-plugin-tool/internal/mcp/lead_mail_parked.go`: ensure stop/close synchronizes with any in-flight watch scan copy before returning.
   - `agents-plugin-tool/internal/wsagent/werk_local_window_cache.go`: bind the local window probe context and lifecycle to the runner's shutdown context and WaitGroup (`r.wg`) instead of a detached `context.Background()`.
   - `agents-plugin-tool/internal/mcp/hosted_render.go`: track/join the async release goroutine on owner/server shutdown (or drain deterministically via lifecycle hook).
3. **Barrier-driven regression tests:**
   - For each of the 5 shutdown paths, add or extend deterministic tests (using channel barriers/hooks, not sleeps) proving an in-flight background operation is guaranteed finished before `Close`/`Stop` returns and performs zero post-close work/file I/O.
4. **Verification (`w5090`):**
   - `go vet ./internal/wsconfig ./internal/execjob ./internal/mcp ./internal/wsagent ./internal/wstestutil` (Linux and `GOOS=windows`) — exit 0.
   - `go test -race -count=5 -run 'TestCompactionSummaryDowngradeRewriteAndReopen' ./internal/wsconfig` — PASS.
   - Targeted `-race -count=5` runs on the new/updated shutdown-join tests in `./internal/execjob`, `./internal/mcp`, and `./internal/wsagent` — PASS.
   - `go test -race -count=1 ./internal/wsconfig ./internal/execjob` and `go test -count=1 ./internal/wstestutil` (`TestTestwaitRatchet`) — PASS.
