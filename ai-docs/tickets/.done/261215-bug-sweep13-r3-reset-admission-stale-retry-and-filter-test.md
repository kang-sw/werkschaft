---
title: "스윕 13 R3 rationale-cache 리셋 비차단 진입·stale 재시도 보존 및 랭킹 필터 테스트 보강"
blocked-by:
  - 261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening
related:
  261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening: Sweep 13 R2 repair branch (impl/develop/salsa-viral-maker @ 535ec022147f62399c43267c89b9668736aef5d2) targeted by this R3 follow-up
  261215-bug-sweep13-rationale-cache-deadline-and-repo-cap: prior Sweep 13 R1 repair ticket (.done/ on impl/develop/salsa-viral-maker)
  261214-feat-rationale-query-bound-and-sqlite-cache: original Sweep 13 feature ticket defining CommitSource nonblocking and deadline contracts
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: a46b54926220fa1e
sage-review-design-reviewed: a46b54926220fa1e
completed: 2026-12-15
---

# Sweep 13 R3: Nonblocking Foreground Admission During Reset, Pending Stale-Trim Retry Preservation, and Ranked-Filter Deadline Test Hardening

## Background

Targeted re-review of Immediate Review Sweep 13 (`8b823baa0b82136d82e525f73543685d31379f65..b85cf4821642031f6a183ac4f1d93757c15c8fda`) R2 repair commits (`d40793330a105149c44d3f05ceb8527f2e9e69ec..535ec022147f62399c43267c89b9668736aef5d2` on cumulative branch `impl/develop/salsa-viral-maker`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/add81e86-01-findings.md`) passed the declared full suite at `535ec022147f` and confirmed `S13R-F1`, `S13R-C1..C3`, `S13R-P1`, `S13R-T1`, and `S13R-T2` resolved, but returned `Outcome — fix` for three independently reproduced Important findings (`S13R2-P1`, `S13R-P2`, `S13R-T3`) alongside two same-subsystem minor follow-ups (`S13R2-M1`, `S13R2-M2`).

Per the Immediate Sweep repair rule, these bounded repairs enforce already-settled contracts (`wsrationale/source.go:59-64`, `S13R-C2`, `(4861)=ok`, `(4502)`, `(4859)`, and `S13R-T3`) on cumulative branch `impl/develop/salsa-viral-maker` before re-running targeted `review-handler` (`Stamp: return`) and closing Sweep 13.

## Decisions

Inherited settled contracts from `261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening`, `261215-bug-sweep13-rationale-cache-deadline-and-repo-cap`, and `261214-feat-rationale-query-bound-and-sqlite-cache`:

- **Compatibility Tier — `T0 transparent` (`(4299)=a`):** Preserves `rationale-cache-v2.db` (`SchemaVersion = 1`) and legacy `rationale-cache.db` isolation. R1 (`720fb62e750d`, `manager.go:42-44`, `store.go:102`) reads and writes only the legacy file. R2 (`535ec022147f`, `manager.go:43-45`, `store.go:101`) and R3 use only v2. Each can reopen its own cache or refill it from Git (R1 `sync.go:165`, `backfill.go:298`, R2 `sync.go:179`, `backfill.go:336`). Edits stay strictly inside unexported `wsrationalecache` write-gate / maintenance-memo coordination and `wsrationalecache`/`wsrationale` unit tests; zero MCP tool, `/mcp` hello, schema, or manifest changes.
- **Nonblocking foreground `CommitSource` contract (`wsrationale/source.go:59-64`, `(3846)`, `(3934)`, `S13R-C2`):** Foreground inline inserts must not wait behind background `Warm` terminal reset (machine/clone lease renewal, deletion, incremental vacuum, or oversized memo publication) and risk exhausting the caller deadline before Git fallback (`wsrationale/rationale.go:250-258`). Foreground batches use nonblocking write-gate admission and return an empty unserved response (`ok=false, err=nil`) on contention while still honoring genuine caller cancellation. Terminal reset and oversized memo publication remain atomic, and maintenance continues to wait for already-admitted foreground writers.
- **Stale-trim retry eligibility across decoded refusals (`(4861)=ok`, `(4502)`, `(4859)`):** Decoded-payload refusal suppression applies only after a successful no-progress maintenance check of the same target. Busy slots and lease misses do not count as successful checks, and pending stale-trim work must remain separate from the decoded refusal memo until a successful maintenance check completes so subsequent idle queries retry without manual `Warm` or a new insert.
- **Mid-loop ranked-filtering deadline test contract (`S13R-T3`):** Periodic cancellation tests in `wsrationale/deadline_test.go` must independently reject first-item-only (`i == 0`) regressions in both `buildRecords` and ranked filtering (`assemble`), not only full loop-check removal.
- **Cumulative branch scope:** Base R3 on cumulative branch `impl/develop/salsa-viral-maker` (`535ec022147f62399c43267c89b9668736aef5d2`, where R1 and R2 are already `.done/`) plus this promoted ticket, keeping unrelated `develop` merges out of the R3 repair diff per Immediate Sweep re-review rules.
- **Out of scope:** `S13R2-M3` (`agents-plugin-tool/internal/mcp/dashboard_sessions_sweep_test.go:216` single flaky test unrelated to rationale cache) and previously deferred Sweep 13 items (`S13R-M1..M7`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
- Respect `git_merge_size.go` file-size caps: files already above 40,960 B stay strictly under 81,920 B; files currently under 40,960 B stay strictly under 40,960 B.
- Every implementation commit must use `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Cumulative repair branch target:** Dispatch on `impl/develop/salsa-viral-maker` with R2 (`535ec022147f62399c43267c89b9668736aef5d2`) and this promoted ticket present (R1 and R2 are `.done/` there; on `develop`, R2 remains in `ready/` until Sweep 13 merges). All code references below target the R2 snapshot (`535ec022147f`).

## Prior Decisions

- 261215-bug-sweep13-rationale-cache-v2-isolation-and-r2-hardening (2026-12-15, Decisions): "Suppress only the lazy trigger for decoded refusals. Publish after a successful no-progress check of that same target... Never suppress cache reads, gap repair, stale trim or real page pressure." — bearing: constrains
- 261215-bug-sweep13-rationale-cache-deadline-and-repo-cap (2026-12-15, Decisions): "The probe and any trim are skipped while the boundary OID's row is absent... Rows only become stale when inserts slide the window, so queries that insert nothing never probe." — bearing: constrains
- 261214-feat-rationale-query-bound-and-sqlite-cache (2026-12-15, Decisions): "The triggering query always answers through the Phase 1 bounded scan and never waits on the backfill. Each query still performs the cheap incremental delta sync within its own deadline." — bearing: constrains
- 261214-feat-rationale-query-compact-high-signal-output (2026-12-14, Decisions): "All changes operate cleanly above the Git streaming scan and SQLite commit-cache layer (record path attribution, thread grouping, pagination filtering, formatting, and MCP dispatch/schema)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsrationalecache/manager.go (Manager state), pool.go, store.go, backfill.go, limits.go, sync.go, limits_test.go; agents-plugin-tool/internal/wsrationale/deadline_test.go |
| scope.surface | internal | Unexported Manager/store write-gate, refusal-memo, and stale-retry logic inside internal/wsrationalecache plus unit tests; zero MCP or public API changes |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrationalecache/limits_test.go, agents-plugin-tool/internal/wsrationale/deadline_test.go |
| complexity.reuse_points | confirmed | Verified Manager.withWriteGate, store.insert, store.resetCache, Manager.startLazy, Manager.onIncomplete, Manager.checkedRefusals, and fakeCommitSource at 535ec022147f |
| complexity.side_effect_risk | moderate | Alters foreground writeGate contention behavior against terminal reset/vacuum and tracks pending stale-trim retries on Manager across lazy triggers |
| risk.correctness | high | Races between nonblocking foreground writeGate admission, atomic reset/markOversized publication, and pending stale-trim or missing-tip retry clearing across busy slots and lease losses |
| risk.fit | moderate | Must preserve wsrationale/source.go nonblocking CommitSource contract, atomic terminal reset, and separation of decoded refusal memo from stale trim and missing-tip repair |
| risk.test | moderate | Requires barrier-synchronized flush contention tests, busy-slot and lease-loss stale-trim retry tests, post-memo tip-loss test, and 4*ctxCheckStride+1 ranked-filtering mutation tests |
| risk.security_or_contract | moderate | Preserves T0 rationale-cache-v2.db isolation and ok=false/nil-err CommitSource fallback while preventing foreground deadline starvation behind 2s machine flock or vacuum |

## Phases

### Phase 1: Fix `S13R2-P1`, `S13R-P2`, `S13R-T3`, and Same-Subsystem Minors (`S13R2-M1`, `S13R2-M2`)

Repair all three Important findings and two same-subsystem minor follow-ups from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/add81e86-01-findings.md` on cumulative branch `impl/develop/salsa-viral-maker` (`535ec022147f`).

1. **`S13R2-P1` — Nonblocking foreground write admission during terminal reset:**
   - Sites (at `535ec022147f`): `agents-plugin-tool/internal/wsrationalecache/pool.go:39-52`, `store.go:467-489`, `backfill.go:297-311`, `limits.go:52-55`, `limits_test.go:74-101`.
   - Give foreground inline insert batches (both streamed chunks and final partial flushes) nonblocking write-gate admission so contention with an active terminal reset immediately returns an empty unserved response (`ok=false, err=nil`) instead of blocking behind machine/clone lease renewal, deletion, incremental vacuum, and memo publication and starving Git fallback (`wsrationale/rationale.go:250-258`).
   - Continue to honor genuine caller context cancellation, keep reset and `markOversized` memo publication atomic, and let background maintenance wait for already-admitted foreground writers.
   - Extend `agents-plugin-tool/internal/wsrationalecache/limits_test.go:74-101` to release foreground Git streaming while reset still holds the write gate and require an unserved foreground reply before releasing reset, covering both streamed and partial flushes.

2. **`S13R-P2` — Preserve pending stale-trim retry across prior decoded refusal memo:**
   - Sites (at `535ec022147f`): `agents-plugin-tool/internal/wsrationalecache/sync.go:73-78,178-203`, `backfill.go:114-128`, `limits_test.go:622-668`.
   - Keep pending stale-trim work tracked separately from the decoded-payload refusal memo until a successful maintenance check completes, so when an unkeyed stale-trim trigger is dropped due to a busy Manager slot or lease miss, a subsequent idle identical query (with zero missing OIDs and no fresh stale probe per `(4859)`) still schedules and completes the stale trim without requiring manual `Warm` or a new insert.
   - Extend `agents-plugin-tool/internal/wsrationalecache/limits_test.go:622-668` to cover both busy slot admission and lease loss on a capped window with a prior refusal memo, followed by an idle identical query asserting stale rows are trimmed back to the capped window.

3. **`S13R-T3` — Reject first-item-only regression in ranked filtering:**
   - Sites (at `535ec022147f`): `agents-plugin-tool/internal/wsrationale/deadline_test.go:303,318,362` (covering `rationale.go:430,455-456,483,500`).
   - Strengthen the mid-loop deadline test using a `4*ctxCheckStride+1` record fixture with expiry and assertion at five direct checks so mutating `rationale.go:455` to `i == 0` fails the ranked-filtering (`assemble`) subtest while `buildRecords` passes (and mutating `buildRecords` to `i == 0` fails `buildRecords` while `assemble` passes). Update the explanatory comment in `deadline_test.go`.

4. **Same-subsystem minor follow-ups (`S13R2-M1`, `S13R2-M2`):**
   - **`S13R2-M1` (`agents-plugin-tool/internal/wsrationalecache/sync.go:73-78`):** Allow one missing-tip repair after refusal memo publication when a sibling trim drops all tips while retaining an uncapped HEAD's rows, and add a unit test covering tip loss after memo publication.
   - **`S13R2-M2` (`agents-plugin-tool/internal/wsrationale/deadline_test.go:328-330,359`):** Reuse `fakeCommitSource` from `agents-plugin-tool/internal/wsrationale/source_test.go:206-214` and count its queries directly instead of only counting cancel acquisitions.

5. **Verification & pre-closure reviews:**
   - Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` for heavy Go checks):
     - `gofmt -l` clean on changed Go files and `git diff --check` clean
     - `go vet ./...` natively, with `GOOS=windows`, and with `GOOS=linux`
     - `go test -race -count=1 ./internal/wsrationalecache/... ./internal/wsrationale/...`
     - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`), record `### Result`, and close to `.done/` on `impl/develop/salsa-viral-maker`.
   - Post-repair targeted `review-handler` (`Stamp: return`, `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/add81e86-01-findings.md`) runs the declared full suite at the repaired head before closing Sweep 13.

### Result (ba73a028a55c) - 2026-12-15

- **S13R2-P1.** `37c366112f` admits concurrent insert batches on the pinned handle. Reset closes admission, waits cancellably for admitted batches and holds exclusive access through oversized publication. Either foreground flush can return an empty miss while reset is still running. Cancellation wins over a miss. `6967832f09` tests both flush sizes during actual renewal and after publication, rejects duplicate writes and covers drain cancellation. `ba73a028a5` corrects the package summary to match the existing `INSERT OR IGNORE` in `store.go:515`.
- **S13R-P2 and S13R2-M1.** `eced3cee92` tracks pending trims across query dates by clone, normalized worktree, HEAD, shallow fingerprint and boundary. Only a successful matching capped fill with successful lease releases retires its observed generation. A busy slot, lease miss, earlier fill or sibling fast path cannot consume newer work. An uncapped missing tip bypasses suppression until repaired. Tests at `6967832f09` show 49 rows after each blocked attempt and 47 after an identical idle retry with no Git log fetch. A filtered refusal repairs a lost tip once with no refetch.
- **Capacity.** Completed targets free slots immediately. A 65th distinct pending window evicts the oldest and drops refusal suppression so a decoded refusal can retry. An evicted served-read target needs rediscovery. This bounds memory and avoids a foreground scan or a new stale probe on reads without inserts.
- **S13R-T3 and S13R2-M2.** `68a4bd2cda` counts two fake source queries and expires on the fifth direct phase check among 1,025 matching records. Separate Go overlays changing each loop to `i == 0` failed only its own subtest. Ranked filtering reached four checks and record building reached three.
- **T0.** R2 and R3 open the same schema 1 v2 file and can refill from Git (R2 references in Decisions, R3 `manager.go:43–47`, `store.go:101,149`, `sync.go:187`, `backfill.go:359`). Admission and retry state live only in memory.
- **Integrated verification at `ba73a028a55c`.** Changed-file gofmt, file sizes and diff checks passed. Go 1.23.0 vet passed natively on macOS and for Windows and Linux. Both static guards passed across 4,004 test files with zero new baseline rows. Race tests passed for wsrationalecache (175.745s) and wsrationale (83.138s), 119 top-level passes and zero skips. Verification emitted zero warnings.
- **Review.** Independent `code-review-lite` and `code-review-performance:medium` found no outstanding issues in `6a0c8dd8cd64..ba73a028a55c`. Home Main owns the targeted post-repair review and full suite before merge. The unrelated dashboard flake and previous exclusions remain outside R3.
