---
title: "스윕 13 R4 rationale-cache 취소 가능 플러시·직접 stale 진입 및 경계 테스트 보강"
blocked-by:
  - 261215-bug-sweep13-r3-reset-admission-stale-retry-and-filter-test
related:
  261215-bug-sweep13-r3-reset-admission-stale-retry-and-filter-test: Sweep 13 R3 repair branch (impl/develop/salsa-viral-maker @ 5885019b758ed93b9fd12b1d001fb9aad5c76128) targeted by this R4 follow-up
  261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening: prior Sweep 13 R2 repair ticket (.done/ on impl/develop/salsa-viral-maker)
  261215-bug-sweep13-rationale-cache-deadline-and-repo-cap: prior Sweep 13 R1 repair ticket (.done/ on impl/develop/salsa-viral-maker)
  261214-feat-rationale-query-bound-and-sqlite-cache: original Sweep 13 feature ticket defining CommitSource nonblocking and deadline contracts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 209644bf5d065d8f
sage-review-completeness-reviewed: 209644bf5d065d8f
completed: 2026-12-15
---

# Sweep 13 R4: Cancellable Foreground Flush Serialization, Direct Stale-Probe Admission, and Overflow/Drain Hardening

## Background

Targeted re-review of Immediate Review Sweep 13 (`8b823baa0b82136d82e525f73543685d31379f65..b85cf4821642031f6a183ac4f1d93757c15c8fda`) R3 repair commits (`535ec022147f62399c43267c89b9668736aef5d2..5885019b758ed93b9fd12b1d001fb9aad5c76128` on cumulative branch `impl/develop/salsa-viral-maker`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/2102c062-01-findings.md`) confirmed all five targeted prior findings (`S13R2-P1` for terminal reset, `S13R-P2` for checked refusals, `S13R2-M1`, `S13R-T3`, `S13R2-M2`) resolved, but returned `Outcome — fix` for:

- Two independently reproduced Important regressions in `internal/wsrationalecache`: `S13R3-C1` (canceled foreground flush queued behind a background `Warm` SQLite `INSERT` blocks uninterruptibly at `store.writeMu.Lock`) and `S13R3-C2` (FIFO eviction from the 64-entry `pendingStale` map discards the detecting query's own positive `st.stale=true` probe before `startLazy` runs).
- Three same-subsystem minor follow-ups: `S13R3-T1` (`limits_test.go:199`), `S13R3-T2` (`limits_test.go:868`), and `S13R3-M1` (`pool.go:340`).
- The critical suite finding `S13R3-F1` concerns `internal/execjob`. `TestLaunchResolvesABareCommandOnTheEnvironPATH` failed twice at R3 when `Launch` returned a running job and the test expected a finished result. The separate one-file test fix belongs on `develop`. Sweep clearance still requires the declared full suite to pass at the R4 candidate head.

Per the Immediate Sweep repair rule, these bounded repairs restore already-settled contracts (`wsrationale/source.go:59-64`, `(4859)`, `(4502)`, `(4299)=a`, and `ai-docs/manuals/performance.md`) on cumulative branch `impl/develop/salsa-viral-maker` before re-running targeted `review-handler` (`Stamp: return`) with the full suite and closing Sweep 13.

## Decisions

Inherited settled contracts from `261215-bug-sweep13-r3-reset-admission-stale-retry-and-filter-test`, `261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening`, `261215-bug-sweep13-rationale-cache-deadline-and-repo-cap`, and `261214-feat-rationale-query-bound-and-sqlite-cache`:

- **Compatibility Tier — `T0 transparent` (`(4299)=a`):** Preserves `rationale-cache-v2.db` (`SchemaVersion = 1`, `manager.go:45-47`, `store.go:101,149-150,515`) and legacy `rationale-cache.db` isolation. R2 (`535ec022147f`), R3 (`5885019b758e`), and R4 read and write the exact same SQLite v2 schema and refill cleanly from Git (`sync.go:187`, `backfill.go:359`). All modified writer-coordination, stale-admission, and overflow-invalidation state is strictly process-local in memory; zero MCP tool, `/mcp` hello, SQLite schema, or manifest changes.
- **Nonblocking & cancellable foreground flush contract (`wsrationale/source.go:59-64`, `(3846)`, `(3934)`, `S13R-C2`, `S13R3-C1`):** Foreground inline insert batches (both streamed chunks and final partial flushes) must never block uninterruptibly behind a background maintenance writer (`Warm` / `lazyBackfill` SQLite `INSERT` or terminal reset) and must honor caller `ctx.Done()` during foreground-vs-foreground writer contention so expired or canceled callers return their context error immediately. Only a caller with a live context proceeds to Git fallback (`wsrationale/rationale.go:250-258`). On contention with a maintenance writer, foreground flushes yield immediately as an unserved empty miss (`ok=false, err=nil` when caller context is still active; caller `ctx.Err()` when canceled/expired). Reset exclusion (`withResetGate`/`withInsertGate`) stays preserved through oversized memo publication (`backfill.go:328`), and background maintenance continues to drain admitted writers before reset.
- **(4862) [technical] Shared writer cancellation.** Make acquisition cancellable in `store.write`. `syncShallow`, `recordTip` and `dropTip` also take that writer outside `withInsertGate` (`store.go:296,847,868`). Preserve their existing error handling. Rejected: handling cancellation only inside the insert gate, which would leave these callers blocked on the raw mutex.
- **Direct positive stale-probe admission (`(4859)`, `(4502)`, `S13R3-C2`):** A query whose own inline repair produced a positive `st.stale=true` probe must carry that observation directly into `startLazy` so lazy trim admission succeeds on an idle slot even if 64 other windows evicted its key from `pendingStale` between `syncHead` and `commits` completion. Keep the bounded 64-entry `pendingStale` FIFO map and generation tracking (`staleGeneration` / `clearStale`) intact for busy-slot and `ErrLeaseHeld` idle retries.
- **Bounded targeted refusal invalidation on `pendingStale` overflow (`S13R3-M1`, `ai-docs/manuals/performance.md`):** On `pendingStale` FIFO overflow (`pool.go:340-346`), invalidate only `checkedRefusals` entries matching the evicted window's `(dir, head)` across all `since` dates within `O(maxNegativeEntries)` (`O(64)`) bounded work, rather than wiping the entire `checkedRefusals` map and clearing up to 64 unrelated clones/HEADs.
- **Cumulative branch scope:** Base R4 on cumulative branch `impl/develop/salsa-viral-maker` (`5885019b758ed93b9fd12b1d001fb9aad5c76128`, where R1, R2, and R3 are already `.done/`) plus this promoted ticket, keeping unrelated `develop` merges out of the R4 repair diff per Immediate Sweep re-review rules.
- **Out of scope:** `internal/execjob` `TestLaunchResolvesABareCommandOnTheEnvironPATH` (`S13R3-F1`, separate work on `develop` with clearance pending the post-repair suite), `S13R2-M3`, and previously deferred `S13R-M1..M7`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline` (or `ShortTimeoutContext` <= 2s strictly for intentional timeout-error tests), preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
- Respect `git_merge_size.go` file-size caps: all five touched files at `5885019b758e` are currently below `40,960` B (`pool.go` 12,192 B, `store.go` 28,266 B, `sync.go` 9,786 B, `backfill.go` 12,326 B, `limits_test.go` 37,190 B) and must stay strictly under `40,960` B. Because `limits_test.go` has only 3,770 B (~3.68 KiB) to the threshold, place new R4 regression tests in a new sibling `*_test.go` file inside `agents-plugin-tool/internal/wsrationalecache/` (e.g., `r4_regression_test.go`).
- Every implementation commit must use `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Cumulative repair branch target:** Dispatch on `impl/develop/salsa-viral-maker` with R3 (`5885019b758ed93b9fd12b1d001fb9aad5c76128`) and this promoted ticket present (R1, R2, and R3 are `.done/` there; on `develop`, R1, R2, and R3 remain in `ready/` until Sweep 13 merges). All source line references below target the R3 snapshot (`5885019b758e`).

## Prior Decisions

- 261215-bug-sweep13-r3-reset-admission-stale-retry-and-filter-test (2026-12-15, Decisions): "Foreground batches use nonblocking write-gate admission and return an empty unserved response (ok=false, err=nil) on contention while still honoring genuine caller cancellation." — bearing: constrains
- 261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening (2026-12-15, commit `495f953263`): "Owner confirmed (4299)=a (separate rationale-cache-v2.db, pure T0) and (4861)=ok (preserve valid tips on decoded-payload refusal & suppress futile repeated maintenance) via Office Main." — bearing: constrains
- 261215-bug-sweep13-rationale-cache-deadline-and-repo-cap (2026-12-15, commit `4f1c8e579f`): "owner settled (4852)=b capped recent-N SQLite cache with hysteresis batch deletion and (4853)=b 50k commits / 256 MiB." — bearing: constrains
- 261214-feat-rationale-query-bound-and-sqlite-cache (2026-12-15, Decisions (3934)): "The triggering query always answers through the Phase 1 bounded scan and never waits on the backfill. Each query still performs the cheap incremental delta sync within its own deadline." — bearing: constrains
- ff4e9fb4 (2026-12-15, commit): "Governing constraints: ticket decisions (3932) (per-HEAD completeness, stdin backfill), (3934) (lazy standalone backfill, two leases taken by daemon and standalone alike, the triggering query never waits)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsrationalecache/pool.go, store.go, sync.go, backfill.go, limits_test.go, and new sibling *_test.go (e.g., r4_regression_test.go) |
| scope.surface | internal | Unexported Manager/store/handle writer serialization, startLazy/staleKey admission, and checkedRefusals overflow invalidation inside internal/wsrationalecache plus unit tests; zero exported symbol or MCP changes |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | new-files | New sibling *_test.go in agents-plugin-tool/internal/wsrationalecache/ (keeps limits_test.go under 40,960 B) plus targeted S13R3-T1/S13R3-T2 coverage |
| complexity.reuse_points | confirmed | Verified Manager.withInsertGate, Manager.withResetGate, store.write, fetchAndInsert, syncHead, commits, startLazy, markStale, staleGeneration, clearStale, checkedRefusals, errResetBusy, and TestTerminalResetDrainsAdmittedInsert at 5885019b758e |
| complexity.side_effect_risk | moderate | Replaces unconditional store.writeMu.Lock with cancellable writer acquisition and maintenance-writer yield while preserving withResetGate drain and updating startLazy and pendingStale overflow invalidation |
| risk.correctness | high | Concurrency races between foreground flush yield/cancellation, background Warm/lazyBackfill SQLite INSERT and terminal reset drain, plus st.stale direct admission vs staleGeneration/clearStale across FIFO eviction |
| risk.fit | moderate | Must uphold wsrationale.CommitSource nonblocking/ctx-honoring contract at wsrationale/source.go:59-64, (4859)/(4502) stale-trim admission, and bounded O(64) refusal invalidation per ai-docs/manuals/performance.md |
| risk.test | moderate | Requires SQLite BEFORE INSERT trigger or store.write barrier tests for partial and streamed flushes, 64-key FIFO eviction barrier before store.load completes, dual-batch drain test, exact staleGeneration assertion, and TestTestwaitRatchet compliance |
| risk.security_or_contract | moderate | Preserves T0 rationale-cache-v2.db isolation and ok=false/err=nil Git fallback while preventing canceled/expired foreground callers from blocking behind maintenance writers at wsrationale/rationale.go:250-258 |

## Phases

### Phase 1: Fix `S13R3-C1`, `S13R3-C2`, and Same-Subsystem Minors (`S13R3-T1`, `S13R3-T2`, `S13R3-M1`)

Verify R3 is in `.done/` on the implementation checkout before starting. Its `ready/` status on the promotion checkout satisfies promotion only.

Repair both Important regressions and all three minor follow-ups from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/2102c062-01-findings.md` on cumulative branch `impl/develop/salsa-viral-maker` (`5885019b758e`).

1. **`S13R3-C1` — Cancellable writer serialization and nonblocking foreground yield behind maintenance `INSERT`:**
   - Sites (at `5885019b758e`): `agents-plugin-tool/internal/wsrationalecache/pool.go:44-100`, `store.go:80,217-226,452-548`, `sync.go:187-190`, `backfill.go:320-364`.
   - Preserve `withResetGate` / `withInsertGate` reset exclusion through `m.markOversized(t.dir)` publication (`backfill.go:328`).
   - Replace unconditional `s.writeMu.Lock()` in the shared `store.write` path (`store.go:218`) with cancellable acquisition per (4862), including auxiliary foreground writes. Distinguish inline repair (`sync.go:187`) from maintenance (`backfill.go:359`) through their shared `fetchAndInsert` path. Enforce both rules below.
     - Foreground inline flushes (both streamed chunks at `store.go:481` and final partial flushes at `store.go:489`) yield immediately (`errResetBusy` / busy error mapped cleanly to an empty miss at `sync.go:188-190` when `ctx.Err() == nil`, or `ctx.Err()` when canceled/expired) when a maintenance writer (`Warm` / `lazyBackfill`) holds or owns the writer.
     - Foreground-vs-foreground writer contention honors `<-ctx.Done()` while waiting for writer serialization instead of parking uninterruptibly on a raw `sync.Mutex`.
   - Regression tests (in a sibling `*_test.go` file to keep `limits_test.go` under 40,960 B):
     - Hold a real `Warm` SQLite `INSERT` transaction open (e.g., via a SQLite `BEFORE INSERT` trigger or barrier inside `store.write`), then exercise BOTH partial flush (chunk size 2) and streamed flush (chunk size 1) on the same handle with caller cancellation and with a `<=2s` `ShortTimeoutContext` expiry (and with an active non-canceled caller asserting immediate empty-miss yield); require the foreground call to return *before* releasing `Warm`, and verify `Warm` completes normally once released.
     - Also cover foreground-vs-foreground writer contention with caller cancellation returning before the holding foreground writer exits.

2. **`S13R3-C2` — Carry positive stale probe directly into lazy admission across FIFO eviction:**
   - Sites (at `5885019b758e`): `agents-plugin-tool/internal/wsrationalecache/sync.go:45-48,67-108,182-215`, `backfill.go:114-149,232-244`, `pool.go:335-368`. The unkeyed `onIncomplete` caller at `backfill.go:109` has no fresh probe.
   - Pass the detecting query's own `st.stale` boolean directly into `startLazy` (`sync.go:81,98`) so `startLazy` admits lazy maintenance when `staleNow || pending` (clearing refusal suppression and bypassing the `!pending` early return even if `*st.trimKey` was evicted from `m.pendingStale` between `syncHead` and `commits` completion).
   - Keep `m.pendingStale` FIFO residency and `staleGeneration`/`clearStale` intact for busy-slot and `ErrLeaseHeld` idle retries; verify that when an evicted key trims via `staleNow`, `staleGeneration(key) == 0` skips the deferred `clearStale` call (`backfill.go:238-242`) while `fill`'s `checkLimits` completes the trim.
   - Regression test (in the sibling `*_test.go` file): with `MaxHistoryCommits=2` and `TrimBatch=1`, occupy the maintenance slot while repo A performs an inline repair that marks `st.stale=true`; before A finishes `store.load`, evict A from `pendingStale` with 64 distinct stale keys (including repo B) and release the maintenance slot; verify A's served read still triggers background maintenance and trims A down to 2 rows without any further insert.

3. **Same-subsystem minor follow-ups (`S13R3-T1`, `S13R3-T2`, `S13R3-M1`):**
   - **`S13R3-T1` (`limits_test.go:189-238` / sibling test):** Hold two admitted batches before `withResetGate`; release the first batch and assert the reset drain stays blocked/open until the second batch exits.
   - **`S13R3-T2` (`limits_test.go:856-882` / sibling test):** Capture `m.staleGeneration(trim)` after the busy-slot and lease-miss attempts, and assert the exact same generation inside the `requireLazyQuery` hook before releasing lazy `prepare` (proving the idle retry did not rely on another SQLite probe).
   - **`S13R3-M1` (`pool.go:340-346,375-425`):** `fifoMap.set` tracks entries in both a lookup map and an eviction ring. Deleting only from `entries` leaves stale ring slots and allows the ring to grow on reinsertion. On `m.pendingStale` overflow, delete only `m.checkedRefusals` entries whose `k.dir == oldest.dir && k.head == oldest.head` across all `since` dates (`O(maxNegativeEntries)` = `O(64)` bounded scan), preserving unrelated checked clones/HEADs. Add a unit test verifying an unrelated checked clone/HEAD remains suppressed after overflow while the evicted clone/HEAD's refusal entries across dates are cleared.

4. **Verification & pre-closure reviews:**
   - Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` for heavy Go checks):
     - `gofmt -l` clean on changed Go files and `git diff --check` clean
     - `wc -c` verifying every touched Go file stays strictly under `40,960` B
     - `go vet ./...` natively, with `GOOS=windows`, and with `GOOS=linux`
     - `go test -race -count=1 ./internal/wsrationalecache/... ./internal/wsrationale/...`
     - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`), record `### Result`, and close to `.done/` on `impl/develop/salsa-viral-maker`.
   - Post-repair targeted `review-handler` (`Stamp: return`, `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/2102c062-01-findings.md`) runs the declared full suite at the R4 repaired head before closing Sweep 13.

### Result (e72477ccb5) - 2026-12-15

- `aeaa60b7bf` makes writer acquisition cancellable on each store, including auxiliary transactions. Inline flushes yield to a maintenance insert and preserve caller errors. A short mutex protects the owner check and claim together, with a release channel allocated only for contention. Reset still drains admitted batches and excludes new inserts through oversized memo publication.
- `63243dc91b` carries the query's own positive probe to lazy admission for served and refused loads. The bounded FIFO still holds retry generations. Overflow compacts the refusal ring in order and invalidates only dates for the evicted clone and HEAD.
- `757822be3d` holds a real SQLite insert before commit to cover both flush sizes with live, canceled and expired callers, plus queued foreground and auxiliary cancellation. `e72477ccb5` verifies that an evicted probe still trims three rows to two with generation zero and no insert, alongside wrapped FIFO order, two-batch reset drain and exact retry generation checks.
- T0 remains unchanged. R3 and R4 use `manager.go:45-47` for the v2 filename and schema 1. R4 opens and writes the same rows at `store.go:164,212,590` and can refill from Git at `sync.go:187` and `backfill.go:359`. All coordination changes are in memory.
- `go vet ./...` passed natively on Darwin/arm64 and with `GOOS=windows` and `GOOS=linux`. `go test -race -count=1 ./internal/wsrationalecache/... ./internal/wsrationale/...` passed with 108 and 154 test and subtest passes respectively. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed without baseline changes. No warnings or skips. `gofmt -l` and `git diff --check` were clean. All eight Go files are below 40,960 bytes, with `limits_test.go` largest at 37,456.
- Independent `code-review-lite` and `code-review-performance:medium` reviews of `b9701b7b16..e72477ccb5` returned clean with no remaining findings. The full suite and Sweep 13 clearance belong to the subsequent targeted review of the cumulative branch. The unrelated execjob test remains outside R4.
