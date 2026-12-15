---
title: "스윕 13 R2 rationale-cache-v2 분리·잠금/스냅샷 정합성·윈도우 조회 및 테스트 이식성 보강"
blocked-by:
  - 261215-bug-sweep13-rationale-cache-deadline-and-repo-cap
related:
  261215-bug-sweep13-rationale-cache-deadline-and-repo-cap: prior Sweep 13 R1 repair ticket (.done/ on impl/develop/salsa-viral-maker @ 720fb62e750d, ready/ on develop)
  261214-feat-rationale-query-bound-and-sqlite-cache: original Sweep 13 feature ticket defining rationale cache and deadline contracts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5f6db0ae8b794a18
sage-review-completeness-reviewed: 5f6db0ae8b794a18
---

# Sweep 13 R2: `rationale-cache-v2.db` Isolation, Terminal Cleanup Coordination, Snapshot Budget, Indexed Window Queries, and Test Portability

## Background

Immediate Review Sweep 13 (`8b823baa0b82136d82e525f73543685d31379f65..b85cf4821642031f6a183ac4f1d93757c15c8fda`) R1 targeted re-review (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/18a362c3-01-findings.md` over `a3adf2a1146d5c79f6947a764259ec1658e4aa25..720fb62e750dbf024af2e5cb14bddbb3084742b7` on `impl/develop/salsa-viral-maker`) returned `outcome: fix` with two Critical and seven Important findings:

1. **`S13R-F1` (Critical — shard failure):** The declared `lite wsdashboard+ws-mcp+wsagent+rest` shard (`scripts/ci-test-shard.sh`) failed on both attempts at `720fb62e750d` (`TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles/claude` in `internal/wsagent/ephemeral_pool_test.go:1180` and `TestLaunchResolvesABareCommandOnTheEnvironPATH` in `internal/execjob/execjob_test.go:477` on the first run; `TestOwnerCertificationCannotBeRestampedByDeviceCapabilities` in `internal/wsremote/room_binding_race_test.go:81` on the rerun; none failing twice; candidate was branched at `a3adf2a1146d` before subsequent `develop` fixes including `4ae456f0f462`). The repaired head must integrate current `develop` and pass verification cleanly.
2. **`S13R-C1` (Critical — legacy writer tip-poisoning across trim/reset):** `wsrationalecache/trim.go:77-95`, `limits.go:33-45`, `store.go:573-593,822-837`. Pre-fix dev writers on shared `rationale-cache.db` do not take maintenance leases and recheck only the unchanged shallow fingerprint before publishing `complete_tips`, allowing them to restore a false completeness hint after trim or reset.
3. **`S13R-C2` (Important — in-flight inserts undoing terminal cleanup):** `wsrationalecache/backfill.go:265-274`, `sync.go:109-187`, `store.go:423-467`. A foreground `fetchAndInsert` paused during `git log` after passing `m.oversized(dir)` can commit rows after `checkLimits` completes terminal `resetCache` + `markOversized(dir)`, leaving the clone oversized while subsequent maintenance skips it.
4. **`S13R-C3` (Important — over-limit snapshot served across worktrees & uncharged discarded payloads):** `wsrationalecache/sync.go:131-177`, `store.go:531-542,556-595,642,676`. `store.load` opens a separate `s.read` transaction without rechecking `(page_count - freelist_count) * page_size <= MaxDBBytes`, and `loadAll`/`loadSince` scan unrelated worktree rows without SQL OID filtering or charging discarded rows against `loadBudget`.
5. **`S13R-P1` (Important — complete capped reads scanning unrelated OIDs twice):** `wsrationalecache/sync.go:148-156`, `store.go:350-408,583-590,822-837`. Capped mode bypasses `complete_tips` and calls `missing` (`scanOIDs`: `SELECT oid FROM commits`) followed by `countPresent` (`scanOIDs` again) on every filtered call, scanning all rows in the table twice per query.
6. **`S13R-P2` (Important — decoded payload refusal causes repeated tip deletion and futile maintenance):** `wsrationalecache/store.go:514,525-542,596-598`, `sync.go:69-77`, `backfill.go:226-316`. `errLoadBound` collapses into `ok == false, err == nil`, causing `commits` to delete a valid `complete_tips` entry and repeatedly schedule maintenance on an unchanged complete HEAD whose on-disk pages are below `MaxDBBytes`.
7. **`S13R-T1` (Important — Git fixture CLI arg limits on Linux/Windows):** `wsrationalecache/limits_test.go:45,138,143`, `helpers_test.go:44-55,76-83`. Passing 176 KiB / 48 KiB strings via `git commit -m <msg>` exceeds the Windows command-line limit in both cases and the Linux single-argument limit on 4 KiB pages for the larger fixture.
8. **`S13R-T2` (Important — tests bypassing query-to-maintenance transitions):** `wsrationalecache/trim_test.go:59-78`, `limits_test.go:212-240`. Existing tests invoke `Warm` manually or call `store.load` directly instead of driving lazy-enabled `Source.Commits` with a runner barrier.
9. **`S13R-T3` (Important — deadline tests passing without mid-loop periodic checks):** `wsrationale/deadline_test.go:39-130`, `rationale.go:235,253,359-404,430-483`. Existing cancellation triggers inside `Commits` or can be caught solely by entry/first-item/final checks without exercising multi-stride mid-loop checks with a ranking query.

This ticket resolves all findings via `ticket-worker-elevated` continuing on `impl/develop/salsa-viral-maker` atop `720fb62e750dbf024af2e5cb14bddbb3084742b7` + current `develop`.

## Decisions

- **Compatibility Tier — T0 transparent (`(4299)=a`, Owner-confirmed via Office `(4453)=a`):**
  - Change `wsrationalecache.DBName` (`agents-plugin-tool/internal/wsrationalecache/manager.go:42`, joined in `store.go:102`) from `"rationale-cache.db"` to `"rationale-cache-v2.db"` while keeping `SchemaVersion = 1`.
  - `git ls-tree -r v0.55.8 -- agents-plugin-tool/internal/wsrationalecache/` is empty. Pre-fix dev builds at `a3adf2a1146d` open only `rationale-cache.db` (`manager.go:39-41`, `store.go:102,515-535,710-719`). R1 at `720fb62e750d` still opens that name. R2 opens only the v2 file for reads, writes, trim and reset. Leave the legacy file and sidecars untouched. Each version reopens its own cache or rebuilds from Git. The default 256 MiB live-page cap governs v2 alone.
  - Keep candidate-side in-transaction `countPresent` recheck inside `recordTip` (`store.go:822-840`) as defense-in-depth for concurrent new writers.
  - Rejected: keeping shared `rationale-cache.db` with a `meta.schema_version = 2` bump (risked breaking concurrent pre-fix dev builds instead of pure T0 file isolation).
- **`(4861)=ok` (Owner-confirmed via Office `(4454)=ok`, `S13R-P2`):**
  - Return a distinct refusal outcome from `store.load` when `loadBudget` exceeds the decoded-payload limit (instead of collapsing `errLoadBound` into missing-row `ok == false, err == nil`).
  - Preserve valid `complete_tips` entries on decoded-payload refusal (do not call `dropTip`).
  - After one maintenance check, suppress repeated no-progress background work for the same clone, HEAD, limits and query scope. Keep narrower queries eligible. Only terminal reset exhaustion under (4860) step 3 may populate clone-wide `oversizedMemos`.
  - **(4502) [technical]** Use a separate bounded Manager FIFO (existing `maxNegativeEntries`) keyed by `(cloneDir, resolved HEAD OID, MaxHistoryCommits, MaxDBBytes, CommitQuery.Since)`. Empty `Since` denotes the whole window. A later date or the first nonempty date narrows the filter. Every distinct date is independently eligible. Keep using the current `SinceUnix` for row selection. Rejected: keying on `SinceUnix`, because `wsrationale/source.go:151-180` recomputes the time of day on each call for the same date.
  - Suppress only the lazy trigger for decoded refusals. Publish after a successful no-progress check of that same target, including the complete-tip page check in `backfill.go:128-138,172-185`. Disabled lazy work, busy slots, lease misses, cancellation, errors and a different resolved HEAD do not count. Never suppress cache reads, gap repair, stale trim or real page pressure.
- **(4503) [announced] `S13R-F1` verification.** Require the declared review suite to pass on the repaired head, including the failed non-MCP shard. Package race runs alone omit all three failing tests. Authority: `18a362c3-01-findings.md` S13R-F1 and Suite evidence, `AGENTS.md` Review Policy and `ai-docs/manuals/testing.md` Commands and lanes.
- **(4504) [technical]** Start the isolated dashboard race run with the manual's 40-minute timeout. If it expires, document the timeout and investigate before extending that run alone. R1's successful isolated run took 2,571.973 seconds with `-timeout 90m` (R1 Phase 1 Result). Rejected: treating timeout as a pass or reducing package coverage.
- **Settled Repair Contracts (`18a362c3-01-findings.md`):**
  - **`S13R-C2` per-clone terminal cleanup coordination:** Coordinate terminal `resetCache`, `markOversized(dir)` publication, and every inline write's admission under the same per-clone lock/gate without holding the lock across `git log` subprocess execution. When a clone is already marked oversized (or terminal reset is in progress/completed), inline `insert` rejects/aborts admission before writing so tables remain empty and live bytes stay under limit.
  - **(4501) [technical] `S13R-C3` snapshot and load bounds.** Check live pages and read commits on the same connection in one read transaction. Select only window OIDs in indexed SQL batches, retaining the inclusive timestamp predicate when filtered. This scans zero unwanted commit payloads, satisfying the (4861) scanned-row ceiling regardless of the number stored. Retire the load-only older-row counter and its boundary lookup. Keep (4859) protected counts and stale probes for maintenance. Rejected: scanning and charging unrelated bodies, which can exhaust a small window's budget due to another worktree.
  - **`S13R-P1` indexed window OID batches:** Replace full-table `scanOIDs` (`SELECT oid FROM commits`) in `missing`, `countPresent`, and `recordTip` recheck with indexed batched `SELECT oid FROM commits WHERE oid IN (?...)` (chunked at `pathBatch = 500`) scoped strictly to the window OIDs, preserving in-snapshot coverage guarantees and capped tip-bypass behavior.
  - **`S13R-T1` portable stdin Git fixtures:** Update test commit helpers in `wsrationalecache/helpers_test.go` and `limits_test.go` to feed commit messages via stdin (`git commit --cleanup=verbatim -F -`, preserving author/committer dates and `--allow-empty`) so fixtures work on Linux and Windows.
  - **`S13R-T2` real lazy query-to-maintenance barrier tests:** Drive lazy-enabled `Source.Commits` with a synchronized runner barrier for both `(4859)` threshold-crossing inline inserts and `(4861)` decoded-payload refusals, asserting the served window or Git fallback returns before releasing background work and observing scheduled maintenance effects without manual `Warm`.
  - **`S13R-T3` mid-loop periodic deadline tests:** Exercise successful commit acquisition followed by cancellation strictly mid-loop across multiple `ctxCheckStride` (`256`) strides of matching data with a non-empty ranking query (so neither entry, first-item, nor final checks alone can trigger), asserting the classified deadline error and nil/empty result.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Read the matching manuals before editing.
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
- Every implementation commit must use `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Out of scope (optional minor follow-ups `S13R-M1..M7` from `18a362c3-01-findings.md:69-75` and prior excluded Sweep 13 items `S13-C1..C4, T1, T3..T5, P3..P4, FIT2..FIT3, S13-F1`).**

## Prior Decisions

- 261215-bug-sweep13-rationale-cache-deadline-and-repo-cap (2026-12-15, Decisions and Phase 1 Result) — (4855)/(4860) reserve `ErrRepoTooLarge` and the clone-wide memo for terminal background reset. (4857)/(4859) retain the N+1 walk, capped tip bypass, truncation and background trim. (4861) bounds scanned rows and decoded bytes. (4299)=a supersedes the shared-file T0 rationale. (4501) enforces the scan bound through SQL selection.
- 261214-feat-rationale-query-bound-and-sqlite-cache (Phase 1 and 2 Decisions) — (3843) requires classified cancellation, (3928) keeps SQLite out of `wsrationale`, (3931)/(3932) preserve Git selection and rev-list order, and (3846)/(3934) govern delayed warm-up, lazy triggers and leases.
- `50f3145b97` (2026-12-15, AI Context) — keep cached/uncached parity, snapshot coverage and proportional path resolution. `ff4e9fb4` uses runner barriers for deterministic ordering.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsrationalecache/{manager.go,pool.go,store.go,sync.go,backfill.go,limits.go,trim.go,helpers_test.go,limits_test.go,trim_test.go,window_test.go}, internal/wsrationale/deadline_test.go, internal/mcp/rationale_cache_test.go |
| scope.surface | internal | Unexported store/sync/backfill logic, package constant DBName (referenced in wsrationalecache and outside it only by internal/mcp/rationale_cache_test.go:47), and unit tests; zero MCP wire or user-facing API changes |
| scope.new_public_symbol | no | Modifies existing DBName value and unexported Manager/store internals only |
| scope.new_type_contract | no | Preserves Manager, Options, Source, and Query signatures |
| scope.test_surface | existing | Extends existing tests in internal/wsrationalecache, internal/wsrationale, and internal/mcp |
| complexity.reuse_points | confirmed | Reuses pathBatch (500), pageBytes, resetCache, checkShallow, loadBudget, and wstestutil.Wait helpers |
| complexity.side_effect_risk | moderate | Coordinates per-clone write/reset locking, in-snapshot page-limit checks, SQL OID batching, and cache filename switch |
| risk.correctness | high | Concurrency interleavings between inline fetchAndInsert, terminal reset, and cross-worktree writes; SQLite snapshot isolation |
| risk.fit | moderate | Pure T0 isolation via rationale-cache-v2.db and non-overlapping futile-maintenance memo distinct from oversizedMemos |
| risk.test | moderate | Requires barrier-driven concurrency/lazy tests, cross-OS stdin Git fixtures, and multi-stride mid-loop deadline tests |
| risk.security_or_contract | moderate | Preserves 256 MiB disk cap, decoded-payload memory ceiling, and T0 patch compatibility with pre-fix binaries |

## Phases

### Phase 1: Isolate `rationale-cache-v2.db` and fix `S13R-C1..C3`, `S13R-P1..P2`, and `S13R-T1..T3`

1. **Branch continuity and `develop` merge (`S13R-F1`):**
   - The bare `blocked-by` edge permits promotion while R1 is in `ready/` here. Dispatch requires R1 in `.done/` on the implementation checkout. Verify this on the R1 branch before dispatch and retain that result across the merge.
   - Continue on `impl/develop/salsa-viral-maker` atop `720fb62e750dbf024af2e5cb14bddbb3084742b7` and merge current `develop` cleanly after this ticket is promoted (bringing in `4ae456f0f462` golden-parity fix and this ticket; verify `261215-bug-sweep13-rationale-cache-deadline-and-repo-cap.md` is in `ai-docs/tickets/.done/` on the branch).
2. **`S13R-C1` & `(4299)=a` — Isolate cache file to `rationale-cache-v2.db`:**
   - Sites: `agents-plugin-tool/internal/wsrationalecache/manager.go:3,42`, `store.go:74,92,102,822-840`, `internal/mcp/rationale_cache_test.go:47`, `internal/wsrationalecache/trim_test.go`.
   - Change `DBName` to `"rationale-cache-v2.db"` (`SchemaVersion` remains `1`). Confirm `MaxDBBytes` (`256 MiB` default) governs `rationale-cache-v2.db` and pre-existing `rationale-cache.db` files are untouched.
   - Exercise both trim and reset. Seed the legacy file, check that v2 maintenance leaves it unchanged, then replay the legacy writer's late tip publication on the old handle. Check the real tip in each file and require all expected matches or fallback on an inclusive v2 read. Separately race two v2 handles and prove `recordTip` refuses to publish over a gap. Update the filename comments and verify the MCP path helper resolves the v2 basename.
3. **`S13R-C2` — Coordinate terminal cleanup, oversized memo, and inline write admission:**
   - Sites: `agents-plugin-tool/internal/wsrationalecache/manager.go:108-142`, `pool.go:310-359`, `backfill.go:265-274`, `sync.go:109-187`, `store.go:423-467`.
   - Within one Manager, add per-clone write/reset coordination so terminal `resetCache`, `markOversized(dir)` publication, and every inline `insert` admission execute atomically with respect to each other, while keeping `git log` subprocess streaming outside the lock. If a clone has become oversized before an inline batch is admitted, abort the insert without writing rows and return an empty set, `ok=false` and nil error to the foreground caller. Gate both streamed chunks and the final partial batch (`store.go:444,452`).
   - Add a deterministic barrier test pausing foreground `fetchAndInsert` at `git log` after admission, driving `Warm` with another runner on the same `Manager` through terminal reset + `ErrRepoTooLarge`, releasing `git log`, and asserting `commits`/`complete_tips` remain empty and live page bytes remain under limit after both finish.
4. **`S13R-C3` — Enforce in-snapshot live-page limit and avoid uncharged discarded payloads:**
   - Sites: `agents-plugin-tool/internal/wsrationalecache/sync.go:131-177`, `store.go:531-542,556-595,642,676`.
   - Inside `store.load`'s read transaction (`s.read`), check `(page_count - freelist_count) * page_size <= maxDBBytes` on the exact read snapshot before returning commits (returning an over-limit refusal if exceeded). Extract the pragma reads from `limits.go:10-28` to run on the load connection. Calling `pageBytes` unchanged would start a separate transaction. Page pressure must still schedule maintenance independently of decoded refusals.
   - Restrict `loadAll` and `loadSince` to wanted window OIDs in SQL via batched `WHERE oid IN (?...)` (reusing `pathBatch = 500`, combined with `committer_ts >= ?` for inclusive `since`), so unrelated worktree rows are never fetched/discarded uncharged. If any row is still inspected and discarded after fetch, charge its bytes against `loadBudget`.
   - Remove `headState.olderLimit`, the corresponding `loadBudget` boundary and older-row fields, and the discarded-row branch in `loadBudget.row`. Keep in-snapshot shallow, tip and coverage checks, all payload charges and periodic cancellation. Rewrite `TestLoadLimitsBoundaryScan` (`limits_test.go:174-210`) to prove exact bounded reads with both older and newer unrelated rows, filtered and unfiltered. Retain missing-window fallback coverage.
   - Add cross-worktree barrier tests (both inclusive `since` and unfiltered queries) pausing worktree A after its initial live-page check while worktree B writes an oversized payload into the clone cache, asserting worktree A refuses serving the over-limit snapshot and falls back safely.
5. **`S13R-P1` — Replace full-table `scanOIDs` with indexed window OID batches:**
   - Sites: `agents-plugin-tool/internal/wsrationalecache/store.go:54,350-408,583-590,822-837`, `sync.go:148-156`, `backfill.go:278,306`.
   - Replace full-table `"SELECT oid FROM commits"` in `missing` and `countPresent` (including `recordTip`'s recheck) with chunked `SELECT oid FROM commits WHERE oid IN (?...)` batches (`pathBatch = 500`) over only the requested window OIDs, preserving in-snapshot coverage verification and capped tip-bypass behavior.
   - Add a test on a large populated store with many unrelated commits outside the window and a selective `since` filter, verifying bounded OID lookup work (e.g. via SQLite `EXPLAIN QUERY PLAN` / row-visit instrumentation) without scanning unrelated rows twice.
6. **`S13R-P2` & `(4861)=ok` — Distinct decoded-payload refusal preserving tips and suppressing futile maintenance:**
   - Sites: `agents-plugin-tool/internal/wsrationalecache/store.go:514,525-542,596-598`, `sync.go:69-77`, `backfill.go:226-316`, `manager.go`/`pool.go`.
   - Distinguish decoded-payload refusal (`errLoadBound`) from missing-row/incomplete load failure in `store.load`'s return value/sentinel.
   - On decoded-payload refusal in `sync.go`: preserve valid `complete_tips` (do not call `dropTip`), run at most one maintenance check for a given `(dir, head, maxDBBytes/cap, query/filter scope)` when not already suppressed, and suppress subsequent no-progress background maintenance retries while that scope and HEAD remain unchanged. Ensure narrower queries remain eligible and clone-wide `oversizedMemos` is untouched unless `(4860)` step 3 triggers.
   - Adapt `TestLoadLimitsPayloadBytes` so measured live pages fit while decoded paths exceed the limit (for example, many references to the same paths). Verify the decoded refusal separately from page pressure. For a complete uncapped HEAD, observe exactly one successful lazy check, wait for completion, then repeat with the same `Since` and a different computed `SinceUnix`. Check that no second job starts, the tip stays present and a narrower filter can serve. Prove a dropped trigger can retry and page pressure bypasses suppression.
   - At `Manager.Source(runner).Commits` expect an empty set, `ok=false` and nil error on refusal. Verify exact bounded Git fallback through `wsrationale.Query` (`rationale.go:247-265`) against the same query without a cache.
7. **`S13R-T1`, `S13R-T2`, `S13R-T3` — Harden portability, lazy barriers, and mid-loop deadline tests:**
   - **`S13R-T1`:** In `wsrationalecache/helpers_test.go` and `limits_test.go`, feed commit messages over stdin with `git commit --cleanup=verbatim -F -` (preserving dates and `--allow-empty`) instead of large `-m` CLI arguments.
   - **`S13R-T2`:** In `wsrationalecache/trim_test.go` and `limits_test.go`, add lazy-enabled `Source.Commits` barrier tests for both `(4859)` threshold-crossing inline inserts and `(4861)` decoded-payload refusals proving the served window or not-served response returns before releasing background work and scheduled maintenance runs without manual `Warm` (each test must fail if its corresponding lazy trigger is removed).
   - **`S13R-T3`:** In `wsrationale/deadline_test.go`, add tests with `> 2 * ctxCheckStride` matching records and a non-empty ranking query where commit acquisition succeeds and cancellation fires strictly mid-loop (after first item and before final checks at `rationale.go:404,483`), asserting the classified cancellation error and nil/empty result. Isolate record building and ranked filtering so removing either periodic check fails its test even with BM25 and final checks intact. Use deterministic checkpoints and verify the zero `Result` and `errors.Is` classification after acquisition succeeds.
8. **Verification & pre-closure reviews:**
   - Run from `agents-plugin-tool/` using separate `ws/exec.locked` calls for heavy checks. Require clean `gofmt -l` on changed Go files and `git diff --check`. Run `go vet ./...` natively and with each of `GOOS=windows` and `GOOS=linux`.
   - Run `go test -race -count=1 ./internal/wsrationalecache/... ./internal/wsrationale/...`. Run `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 40m ./internal/mcp/...` and `go test -race -count=1 -timeout 40m ./internal/wsdashboard/...` separately. Verify `TestBoardJSONGoldenParity` and run `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`.
   - If the dashboard run times out while progressing, retain the evidence and rerun that full package in its own lock with `-timeout 90m` per (4504). Record both outcomes. Investigate any failures or stalls and require a passing full run.
   - For (4503), investigate the three named failures and record the repaired SHA and passing suite evidence before closure. Follow `ai-docs/manuals/testing.md` Commands and lanes in order, including build, frontend verification, asset generation/check, shard verification, `lite wsdashboard+ws-mcp+wsagent+rest` and both MCP halves. Use isolated shard logs. Report any remaining unrelated failure to the lead with its evidence and leave F1 open. Keep unrelated code changes outside this repair.
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`) before writing `### Result` and closing to `.done/`.
