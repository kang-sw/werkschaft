---
title: ws/execjob 1만 건 보존 상한 폴백의 활성 작업 즉시 축출·endSeq·admit 오버플로 수정
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a4451b6784c38269
sage-review-completeness-reviewed: a4451b6784c38269
completed: 2026-12-17
---

# Fix execjob retention fallback to evict globally oldest terminal rows, order equal-millisecond completions by endSeq, and stop admission overflow from deleting a freshly admitted running job

## Background

The lead's live database profile showed roughly 10,000 terminal rows spread across about 3,900 owners, with at most three jobs per owner and more than 7,700 rows older than 24 hours but within the default 14-day `HistoryTTL`. All shares fell below `HostedMinOwnerRetained = 10`, so each cap prune reached the hard-limit fallback (`protect = false`).

The fallback currently reuses `retentionVictimLocked(false)`, which still ranks owners by `owner.count DESC` first (`retentionHeap.Less`, `hosted_retention.go:135-141`). An active owner running its 4th job therefore becomes the largest share and its seconds-old terminal rows are evicted immediately, while thousands of much older dead-owner rows remain untouched. The same fallback also relies on `compareRetentionAge`, which orders by `EndedAt`, `StartedAt`, and `ID` but omits the in-memory `endSeq` tie-break documented for equal-millisecond live completions (`hosted.go:171-173`, `hosted.go:1176-1179`).

Separately, `admit` inserts a new running job, prunes history, and then—when lifecycle guards alone keep `retention.finished > MaxHistoryJobs`—deletes that freshly admitted running job from `h.jobs` while returning admission backpressure (`hosted_launch.go:626-640`). Admission must reject a launch cleanly before the new running job is registered/removed, without ever deleting a freshly admitted running job.

Verified source anchors (base `develop @ 19f17cbae121`):

- `agents-plugin-tool/internal/execjob/hosted.go:171-173, 1176-1179`: `hostedJob.endSeq` is the per-daemon completion order (`0` for restored rows) and the tie-break of equal `EndedAt`; the job cap drops the longest-ended first.
- `agents-plugin-tool/internal/execjob/hosted_types.go:364-368`: `HostedMaxJobs = 200`, `HostedMaxResidentBytes = 100 << 20`, `HostedMaxHistoryJobs = 10000`, `HostedMinOwnerRetained = 10`.
- `agents-plugin-tool/internal/execjob/hosted_retention.go:82-85, 130-141`: `retentionList.append` documents restored-row global order vs owner-fair order; `retentionHeap.Less` orders by `count DESC`, then owner head age.
- `agents-plugin-tool/internal/execjob/hosted_retention.go:160-165`: the global age list is `retentionIndex.jobs` (per-job link field `retentionGlobal` at `hosted.go:164`); there is no `idx.global` field—this ticket's "global list" refers to `retentionIndex.jobs`.
- `agents-plugin-tool/internal/execjob/hosted_retention.go:210-216`: `retentionRemoveLocked` subtracts metadata bytes and returns early when the job has no global retention link (for example, a running job).
- `agents-plugin-tool/internal/execjob/hosted_retention.go:246-258`: `retentionGuardedLocked` protects non-terminal, script-cleaning, pending-output, holder-pinned, retiring, pending-notice, delivering, and owed-stop-notice rows; `compareRetentionAge` compares `EndedAt`, `StartedAt`, `ID` and omits `endSeq`.
- `agents-plugin-tool/internal/execjob/hosted_retention.go:265-282, 294-327, 336-399`: `retentionFirstLocked` / `retentionVictimLocked` implement the protected owner-floor pass and share-ordered fallback; `pruneHistoryLocked` flips `protect` from `true` to `false` at `373-385`; the TTL pass is at `359-367`; `drop` releases rings at `355`.
- `agents-plugin-tool/internal/execjob/hosted_launch.go:626-640`: `admit` registers `j`, calls `pruneHistoryLocked`, and when `retention.finished > MaxHistoryJobs` removes `j` via `hudRemoveLocked` / `retentionRemoveLocked` / `delete(h.jobs, j.row.ID)` and returns the backpressure error.
- `agents-plugin-tool/internal/execjob/hosted_notice.go:45-50, 63-82`: completion notice failures/deferrals schedule the one-minute retry; `deliverPending` retries completion notices and stop notices only when `stopNotice == StopNoticePending` (`71-73`).
- `agents-plugin-tool/internal/execjob/hosted_hud.go:16-33, 300-309, 327-346, 375-389`: `StopNoticeFailed` is documented as retried by a repeated stop, not by the timer; `retryStopNotice` accepts `StopNoticeFailed` and `StopNoticePending` when called directly; `admitStopNoticeLocked` records `failed`/`pending` outcomes and schedules retry only for `pending`.

## Decisions

- **Compatibility tier T0 transparent (patch allowed).** Victim choice and admission checks change in memory only (`hosted_retention.go:73-75,160-175`, `hosted.go:171-173`). Old and new binaries use identical `HostedJobRow` and SQLite load, put and delete paths (`hosted_types.go:46`, `hosted_store.go:232,345,413`). Each can reopen rows retained by the other. Evictions remain final via `forget` (`hosted.go:1400-1440`). No migration, protocol, default or MCP surface change.
- **Scope.** The lead classified this T0 bug as [A] under `pref.drain-first-and-dogfood-batch-triage` and confirmed the fallback change and test boundary below.
- **Global-oldest fallback supersedes G9 in `b6b84bdaf8` (lead confirmed).** G9 kept share-first fallback to match the quadratic oracle in `TestHostedRetentionOwnerHeapOrder`. The lead's production profile found about 3,900 terminal owners, each holding at most three jobs under the default floor of ten. Each cap prune fell through to fallback. A fourth completion made the active owner the largest share and cost it seconds-old output while more than 7,700 rows older than 24 hours survived. Apply the longest-ended-first rule (`hosted.go:171-173,1176-1179`) once no owner can yield a protected-pass victim. Preserve G9's indexed protected pass and its performance guarantees.
- **Keep protected owner-share eviction.** Require more than `MinOwnerRetained` eligible rows. Rank by total terminal share including guarded rows, then oldest eligible row. The heap uses oldest retained head as a lower bound for guarded shares (`hosted_retention.go:130-141,260-327`). Preserve guard and owner-floor rules.
- **Hard-limit fallback.** For count or resident-byte pressure after the protected pass yields no victim, evict the globally oldest eligible terminal row from `retentionIndex.jobs`. Ignore owner share and skip guarded rows. With three eligible active jobs initially, completions 4–10 use fallback at the default floor. The 11th eligible job reactivates protected eviction on the next prune. Use a test-only floor of 20 to cover 4–20 continuously in fallback.
- **Age ordering.** Compare `(EndedAt, endSeq, StartedAt, ID)` in both passes. For equal milliseconds, restored rows (zero sequence) precede live completions (positive sequence) and retain their deterministic start/ID ties.
- **(auto-confirmed) Maintain chronological order on insertion.** A late holder exit can carry an earlier `StoppedAt` (`hosted.go:1129-1144,1175-1179`). Keep the common ordered tail append and place out-of-order live rows by the same comparator under `h.mu`, before selection. Rejected: unconditional live append (`hosted_retention.go:200`) hides older rows behind newer ones. A prune-time sort or minimum search would violate the bounded hot path.
- **Guarantee `admit` overflow never deletes a freshly admitted running job.** When lifecycle guards keep `retention.finished > MaxHistoryJobs` after pruning, reject the launch with the existing backpressure error before the new job is registered/published as a running job; no `delete(h.jobs, j.row.ID)` of the freshly admitted `j`, no HUD/retention registration left behind, and no mutation of existing guarded rows. Admission succeeds normally once guards clear and pruning can satisfy the ceiling.
- **Out of scope follow-up (verified, intentionally not included):** `StopNoticeFailed` pickup in `deliverPending`. `deliverPending` currently retries only `StopNoticePending` (`hosted_notice.go:71-73`), while `StopNoticeFailed` is explicitly documented as retried by a repeated stop (`hosted_hud.go:26-27`, with the repeated-stop path at `300-309` and `retryStopNotice` accepting both outcomes at `335-346`). Changing timer pickup would alter stop-notice retry semantics (and is orthogonal to the retention contract), so leave it untouched and record as a separate follow-up if desired. Likewise, keep the persistent `NoticePending` / owed-stop-notice lifecycle guards (`hosted_retention.go:246-248`) as-is; guarded rows remain non-evictable.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- `ai-docs/manuals/testing.md`: every new or modified Go test must use the unified wait criteria (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`); no new `time.Sleep`, `time.After`, raw timers, `context.WithTimeout`, or positive-budget `WaitFor`/`Deadline` calls. Tests must pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` and remain independently runnable (single-test/file filters, no shared-state or order dependence). Use injected/frozen clocks and direct retention fixtures rather than scheduler waits.
- `ai-docs/manuals/release-compatibility.md`: keep the T0 verdict above; do not add persisted fields, schema migrations, or MCP surface changes.
- `ai-docs/manuals/performance.md` rule 9 applies to victim selection. Use the incremental indexes, with O(1) head selection for unguarded fallback. Count every candidate visit, advance past guarded prefixes only once per fallback pass under `h.mu`, and stop when exhausted. Re-evaluate eligibility on a later prune as guards can change between calls. Avoid new whole-history sweeps, sorting, reclassification, serialization and extra hot-path I/O. Preserve the existing heap maintenance costs and admission safety checks.
- Keep existing protected-pass behavior, TTL expiry behavior, guarded-row protections, and `HostedMinOwnerRetained` defaults unchanged.

## Prior Decisions

- 261213-feat-exec-job-lru-and-chunked-gzip-cold-spill (2026-12-14, commit b6b84bdaf8): "the hard-limit fallback keeps the same share/age ordering." — bearing: superseded for fallback only by the lead's decision above. Retain the indexed protected pass.
- f6243d813f (2026-12-13, commit): "Restored rows are sorted EndedAt/StartedAt/ID once. Live global order follows endSeq; owner selection preserves existing age ties and eligible owner floors." — bearing: constrains restored order and eligible floors. The age tuple above supersedes unconditional live append and the old owner tie-break.
- 4bd888e9cf (2026-12-13, commit): "Keep eviction cause and observed/limit values in the existing bounded memory-only FIFO, preserving owner isolation and errors.Is sentinels." — bearing: constrains
- 5877bfb421 (2026-12-10, commit): "Keep HostedMaxJobs, output ring byte budgets, cleanup protections, and bounded eviction diagnostics unchanged rather than introducing separate or unbounded owner retention." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/hosted_retention.go; hosted_launch.go; existing retention tests |
| scope.surface | internal | Hosted.admit and compareRetentionAge are internal implementation; Hosted.Get/Tail signatures unchanged |
| scope.new_public_symbol | no | Phase 1 changes existing selectors and admission only |
| scope.new_type_contract | no | Phase 1 adds no type/signature or persisted fields |
| scope.test_surface | existing | agents-plugin-tool/internal/execjob/hosted_retention_budget_test.go, hosted_retention_order_test.go, hosted_retention_test.go, hosted_hud_changes_test.go |
| complexity.reuse_points | confirmed | retentionIndex.jobs, retentionGlobal, retentionGuardedLocked, retentionRemoveLocked |
| complexity.side_effect_risk | high | pruning deletes durable history and releases output; admission changes HUD/accounting |
| risk.correctness | high | guards, strict-overflow admission, age ordering and owner floors interact |
| risk.fit | high | G9 fallback superseded, protected-pass priority must still resume above the default floor |
| risk.test | high | current owner-order oracle encodes share-first fallback; guarded and equal-timestamp fixtures must be deterministic |
| risk.security_or_contract | moderate | retention and ErrExecEvicted behavior changes; owner isolation and lifecycle guards must remain intact |

## Phases

### Phase 1: Global-oldest fallback, endSeq age ordering, and safe admission overflow

Implement the retention and admission corrections in `agents-plugin-tool/internal/execjob`:

1. Extend `compareRetentionAge` and enforce the age tuple in both global and owner lists, including live out-of-order exits. Update stale list-order comments.
2. Keep the protected owner heap, ranked by terminal share then oldest eligible age among owners above the eligible floor. Retire the share-ranked `retentionVictimLocked(false)` path and its obsolete branches and comments. For either hard limit, walk the ordered global list from the head once fallback begins. Save the successor before unlinking a victim, keep visit instrumentation and restore parked owners. Preserve the TTL pass and the existing drop, tombstone and ring cleanup paths.
3. Under `h.mu`, decide strict history overflow after pruning and before clearing eviction diagnostics, inserting the running job, charging it or publishing it to the HUD. Retire the post-registration rollback at `hosted_launch.go:635-639`. Preserve admission checks, successful admission's byte-budget enforcement including the new charge, and the caller's refusal cleanup (`hosted_launch.go:207-214`). On either outcome, publish actual pruned rows and finish their delete claims via `forget` after unlocking (`hosted.go:1400-1440`).
4. Update the independent `TestHostedRetentionOwnerHeapOrder` oracle for count and byte pressure, visit expectations, and `TestHostedHUDChangesRejectedAdmissionPrunesAndUnwinds` (`hosted_hud_changes_test.go:438-486`). Its protected-overflow case currently requires a phantom removal of the rejected ID. Preserve actual prune deletions in its active-cap case.

Verification expectations:

- **Production-shaped regression (count pressure).** Seed 10,000 rows across about 3,900 owners, at most three per owner including three recent rows for the active owner. Place more than 7,700 dead-owner rows between 24 hours and 14 days before a frozen clock. Keep byte usage within budget, complete one job and trigger pruning per step. At the default floor of ten, jobs 4–10 must each evict the globally oldest eligible dead-owner row. At 11 eligible rows the protected pass must evict the active owner's oldest eligible row and leave its newest ten. Repeat with a test-only `MinOwnerRetained = 20` to exercise fallback continuously for jobs 4–20. On each fallback check the exact victim, `ErrExecEvicted` for that owner's lookup and readable output via `Get` and `Tail` for the retained active jobs.
- **Same-millisecond `endSeq` tie-break:** complete multiple live jobs at one frozen millisecond with adversarial `StartedAt`/`ID` ordering; assert lower `endSeq` is evicted first, `compareRetentionAge` orders `(EndedAt, endSeq, StartedAt, ID)`, and restored rows (`endSeq == 0`) still fall back to `StartedAt`/`ID`. Cover both protected owner-share and global-oldest fallback paths.
- **Late holder exit.** Submit the older `StoppedAt` last, within TTL. Assert the global head, owner order and fallback victim follow `EndedAt` even when the newer row has a smaller sequence. Retain TTL and lifecycle guard coverage.
- **Guarded-overflow admission safety.** Use `MaxHistoryJobs + 1` guarded terminal jobs below other caps. A running job adds no finished row (`hosted_retention.go:185-204`), so exactly at the ceiling admission must succeed. Above it require the existing backpressure error, unchanged guarded rows, indexes, charges and running counts, and no rejected ID in jobs or HUD upserts/removals. Verify unchanged HUD journal sequence with no actual drops. Release guards and retry successfully, evicting the oldest eligible history. Also cover partial pruning that still leaves guarded overflow, with only real removals recorded and their delete claims settled.
- **Bounded cost.** In `TestHostedRetentionVictimCostIndependentOfOwners` expect one heap-top visit plus one global candidate at or below the floor, unchanged protected lookahead above it, and no growth with owner count. Add a guarded-prefix multi-victim case counting each skipped row once in fallback. Check index integrity after removals and guard release.
- From `agents-plugin-tool/`, run `go test -count=1 ./internal/execjob -run 'TestHosted(Retention|HUD|RefusedLaunch|.*Evicted)'` and `go test -count=1 ./internal/wstestutil -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$'`. Include all new cases and require no new warnings.

### Result (3addfe167a) - 2026-12-17

- Both retention lists now use `(EndedAt, endSeq, StartedAt, ID)`. The protected owner heap retains its eligible floor. Under count or byte pressure, fallback walks the global list once and skips guarded rows. A late holder exit is inserted in timestamp order.
- Admission includes the prospective metadata bytes in a single prune before registration. Guarded overflow preserves the old eviction diagnostic and produces no rejected-ID HUD events. Actual drops publish and settle even on refusal. The T0 verdict stands. SQLite load, put and delete paths remain unchanged (`hosted_store.go:232,345,413`), as do notice retry semantics.
- The old runtime evicted `active-1` on completion 4. With 10,000 rows and 3,900 owners, the fixed runtime preserved readable active output through completion 10, evicted `active-1` at 11, and kept all 20 at the test floor of 20. Unguarded fallback used two visits at both 1,000 and 10,000 owners. Three guards and three victims took seven visits including the heap check, down from sixteen.
- The HUD identity reuse fixture now pins its companion row. Later lifetimes at a frozen clock follow completion sequence, so alphabetical ID order no longer forces the intended repeated removal.
- Both Phase 1 test commands passed, along with `go vet ./internal/execjob`, `go test -race -count=1 ./internal/execjob` (155.008s), formatting and `git diff --check`. Zero warnings.
- Full correctness, fit, test and performance review covered `b10e2281543a0f34da5e6c51423812124757b366..3addfe167a65a7a9cc028a0497950df2277b05de`. No Critical or Important findings. One minor naming note remains for `TestHostedHUDChangesRejectedAdmissionByteBudgetSuccess`, which exercises successful admission.
