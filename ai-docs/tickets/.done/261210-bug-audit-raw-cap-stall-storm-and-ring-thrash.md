---
title: wsauditstore 1 GiB RAW 상한 stall 해제 폭주·ReadPage retention 결합·링 재로딩 스래싱 수정
related:
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: parent symptom — daemon idle CPU spikes on Windows under AhnLab V3
  261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs: origin of the 1 GiB RAW retention tier ((2974)=a)
  261128-refactor-ws-auditstore-handle-eviction-and-lazy-index: origin of DefaultMaxLoadedRings=64 and idle ring eviction
  261210-feat-daemon-self-cpu-io-inmemory-ring: sibling observability ticket exposing daemon CPU%, OS I/O, and wsauditstore pass/reload counters
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 635ef4103deb5bdb
sage-review-completeness-reviewed: 635ef4103deb5bdb
completed: 2026-12-11
---

# Fix wsauditstore 1 GiB RAW Cap Stall-Invalidation Storm, ReadPage Retention Coupling, and Ring Reload Thrash

## Background

Live tracing of a sudden idle CPU cliff on Windows (daemon `PID 5752` at 8–10% self CPU, 3,555–6,452 I/O ops/s, driving AhnLab V3 `ASDSvc` to 13.5% CPU) revealed that activating the writer-owned 1 GiB RAW retention tier (`5111d606e` → `b426d4985` → `205ad71eb` → `173843db1`) triggers a storm once `audit/` crosses 1 GiB RAW (~1.18 GiB / 1.26 GB across a 56-agent fleet):

1. **Stall-invalidation storm (`retention_stall.go:44-60`, `archive_inventory.go:150,164`):** Most RAW segments in an active/parked 56-agent fleet are structurally protected (`alive = EndedAt == ""` in `wsdashboard/audit.go:91-97`, plus uncompacted sessions protecting window 0 in `window.go:18-21`). Although `205ad71eb` added a no-progress stall latch, `retentionStalled()` invalidates the latch whenever the **global** `segmentInventory.revision` changes (`retention_stall.go:49`). Every 16 MiB segment rotation in any live session seals an old segment via `os.Chtimes` and appends a new zero-seal tail (`ring_write.go:208-246`, `archive_seal.go:16-28`), bumping global `revision` via `syncRaw -> changed()` (`archive_inventory.go:150,164`). At ~7 MB/s fleet-wide writes, the stall clears every few seconds (51 `audit: RAW cap:` log lines in 200 log lines), repeatedly running O(N) snapshots+sorts of ~10k inventory entries (up to 4× per pass, `retention_policy.go:70,93,112,119`), walking every session, and re-validating RAW headers on disk (`173843db1`, `retention_header_cache.go:37-47`).
2. **UI read barrier pumps retention (`event_page.go:65`, `store_writer.go:164-173`):** Every dashboard `ReadPage` (`wsdashboard/audit_read_routes.go:97,146,245,250,273`) calls `s.Flush(ctx)` (`jobBarrier`), which synchronously invokes `runRetention()` on the single writer goroutine.
3. **Oldest-first unbounded recovery-point scan (`retention_segment.go:62-74`):** `retentionRecoveryPoint` walks snapshot order (seal time, directory, then sequence) and probes RAW segments whose sequence exceeds the best complete header found so far, without early exit (`agents-plugin-tool/internal/wsauditstore/archive_inventory.go#L61-L82`, `agents-plugin-tool/internal/wsauditstore/retention_segment.go#L62-L79`).
4. **Ring reload thrashing (`store.go:35-39,286-294`, `ring_recover.go:165-233`):** `DefaultMaxLoadedRings = 64` is declared in `wsauditstore/store.go:35-39`; the dashboard omits `MaxLoadedRings` and inherits it through `Open` (`agents-plugin-tool/internal/wsdashboard/audit.go#L47-L57`, `agents-plugin-tool/internal/wsauditstore/store.go#L286-L291`). When total loaded rings (pinned plus unpinned) exceed 64, unpinned rings may be evicted even within the idle TTL; subsequent late appends or preload/recover reload them (dashboard reads use a cold read path; `agents-plugin-tool/internal/wsauditstore/store_evict.go`, `agents-plugin-tool/internal/wsauditstore/event_page.go`), and evicted rings reload via `r.recover()`, which `readDir`s and full-`readFile`s every segment of the ring — amplified 10–100× by AhnLab V3.
5. **Misleading log line (`retention_policy.go:138-140`):** Prints total RAW bytes (`raw`) while stating `"%d bytes remain above the %d-byte target"` (actual excess was ~189 MB, not 1.26 GB).

## Decisions

- **(3364)=a (owner confirmed 2026-12-10):** Fix the root performance storm structurally while **preserving parked/sleeping session RAW protection semantics** (`wsdashboard/audit.go:91-97`, `archive_inventory.go:233-239`, `window.go:18-21`). Specifically:
  1. Add O(1) freezable/sweepable candidate tracking and make soft-excess stall invalidation candidate-aware (with a bounded time-based safety backoff) so live-session rotation-only bumps do not clear soft-excess stalls or run O(N) passes when zero freezable candidates exist.
  2. Decouple `ReadPage` from triggering retention passes while preserving `Flush()`'s synchronous retention semantics for existing callers and tests.
  3. Switch `retentionRecoveryPoint`'s RAW header scan to newest-first with early exit on the first complete readable header.
  4. Mitigate `DefaultMaxLoadedRings` (64) ring reload thrashing for 56+ agent fleets while keeping idle memory bounded.
  5. Fix the `RAW cap:` log message to report actual excess bytes alongside total and target, rate-limited to once per stall episode.
  - *Rejected:* Relaxing `wsdashboard/audit.go` `alive` semantics to archive-freeze parked/sleeping sessions' sealed RAW segments (`(3364)=b`); temporarily raising `dashboard.audit_raw_cap_mib` without fixing the storm (`(3364)=c`).
- **(3380) ReadPage barrier scope (technical, auto-confirmed):** the read barrier removes ReadPage's synchronous retention wait only; the writer loop's batch/idle `runRetention()` servicing stays unchanged. Narrow barrier over also suppressing writer-loop retention while reads are in flight - those calls service genuine pending pressure (`b426d4985`), and goal 1's candidate-aware stall is what stops no-progress passes.
  - *Rejected:* suppressing batch/idle retention around reads.
- **(3381) Recovery-point probe budget (technical, auto-confirmed):** the newest-first 1-`readHead` budget applies to the header-selection loop only; the `recoverHistoryTail` full tail read stays. Header-loop-only budget over removing the tail read - `65ba3a3ab` requires a full tail read before older recovery points can be deleted.
  - *Rejected:* replacing the tail read with header probes.
- **(3382) Soft-excess safety backoff (technical, auto-confirmed):** a latched soft-excess stall re-evaluates on every genuine rearm trigger (see Constraints) **and** after a fixed 1-minute safety backoff measured on `Store.opts.Now`. Both mechanisms over either alone: candidate rearm keeps reaction prompt, and the backoff bounds the latency of a registry close that is observed only through the `IsAlive` callback without a `Touch` (today such a close is noticed within seconds only as a side effect of rotation bumps). One minute caps steady-state no-progress passes at one per minute instead of one every few seconds.
  - *Rejected:* backoff only (slow reaction to compaction cuts and closes); candidate rearm only (callback-only closes wait for the hourly sweep).
- **(3383) `RAW cap:` log episode (technical, auto-confirmed):** an episode is a continuous span in which RAW stays above `EffectiveRawBytes()`. It begins with the first pass that ends above target after RAW was at or below target, or after `Open`, and ends when RAW drops to or below target. Rearms, sweeps, and backoff passes that leave RAW above target do not log again. Continuous-excess episodes over once-per-stall-latch - a per-latch rule would still log once per backoff or hourly sweep for a fleet that stays protected.
  - *Rejected:* logging on every stall latch.
- **Supersedes `205ad71eb` (rearm set narrowed):** `205ad71eb` rearmed on any "inventory/sealed-generation change". This ticket narrows that rule to changes that affect candidate eligibility: a live-session rotation that seals a still-protected segment no longer rearms. All other `205ad71eb` triggers stay (see Constraints).
- **Compatibility Tier — T0 (transparent, `ai-docs/manuals/release-compatibility.md`):** Purely internal `wsauditstore` retention scheduling, read-barrier separation, header-scan order, in-memory LRU ceiling, and log wording. Zero on-disk segment/archive format changes, zero MCP tool/schema changes, zero config manifest breaking changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation manuals (read before editing):**
  - `ai-docs/manuals/performance.md` — RAM working-set candidate tracking, zero redundant file I/O on hot interactive paths (`ReadPage` and steady-state writes/rotations while stalled), verified by `wsstate.FileIOCounters` deltas.
  - `ai-docs/manuals/testing.md` — event-driven and fake-clock tests (zero real-time sleeps); verify exact `wsstate.FileIOCounters` bounds.
  - `ai-docs/manuals/release-compatibility.md` — T0 transparent internal behavior.
  - `ai-docs/manuals/shipped-surface-boundary.md` — downstream-neutral code and log strings.
- **Preserve parked/live protection contract:** Do not change `protectedSegment` (`archive_inventory.go:233-239`) or `wsdashboard/audit.go:91-97` `alive` semantics; protected data remains exempt from RAW freeze and age eviction and is only evicted by the total-cap fallback (`retention_policy.go:114-137`).
- **Preserve all genuine rearm triggers (`205ad71eb`):** Soft-excess stall **must** still rearm on: compaction cuts (`recordWindow`), observed session close/alive flips (`observeRetentionLifecycle` / `Touch`), late bytes in an already-closed session (`store_writer.go:346-347`), `DeleteSession` (`removeSession`), total-cap crossing (`overTotal()`), earliest eligible `ageDue` deadline, limit changes, and scheduled/explicit sweeps.
- **Preserve per-session metadata-cache invalidation (`retention_metadata_test.go:15-81, 171-209`):** Other sessions' mutations must not invalidate an unrelated session's metadata cache, and freezing a session's segment must still invalidate that session's `key.revision` and `key.bytes`.
- **Preserve `evictFailed` backoff & archive-only `keepZip` fallback (`retention_safety_test.go:96-177`):** Unreadable cold tails must still back off until sweep, and archive-only sessions must still retain their newest readable archive recovery point.
- **Preserve `"RAW cap:"` log prefix:** Existing tests assert the `"RAW cap:"` prefix (`retention_policy_test.go:194-196`, `retention_stall_test.go:59-61, 254, 265-267`).
- **Out of scope ((3365)=c, deferred):** Electron/companion frame-rate and idle work is deferred and out of scope for this ticket.

## Prior Art

- `205ad71eb` ("perf(audit): suppress no-progress retention passes") — introduced `retention_stall.go` and `retention_stall_test.go`.
- `173843db1` & `retention_header_cache_test.go:63-106` — pass-scoped header validation & `wsstate.FileIOCounters` probe-budget tests.
- `65ba3a3ab` — checkpoint segment retention policy and closed-tail snapshots.
- `idle_unload_test.go:146-176` — `TestIdleLRUCeilingEvictsOldestUnpinnedWithinTTL` already uses `DefaultMaxLoadedRings` for the fixture count and assertions, while its comment and failure text still contain literal `64` (`agents-plugin-tool/internal/wsauditstore/idle_unload_test.go#L149-L167`).

## Prior Decisions

- 205ad71eb (2026-12-09, commit): "Rearm triggers are inventory/sealed-generation changes, committed cuts or recovered window changes, observed Touch liveness transitions" — bearing: constrains
- 65ba3a3ab (2026-12-09, commit): "Cold retention must read the full recovery tail, not merely probe its header, before older recovery points can be deleted." — bearing: constrains
- b426d4985 (2026-12-09, commit): "Writer accounting only schedules pressure work. Batch, idle-flush and barrier boundaries service it after session locks are released" — bearing: constrains
- 8088b1399 (2026-11-22, commit): "TestNewerFormatRingIsNeverAgedOutOrEvicted fails on the previous store.go (retention removed the v2 ring) and passes now" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsauditstore/{archive_inventory.go,retention_stall.go,retention_policy.go,store_writer.go,window.go,store_evict.go,event_page.go,retention_segment.go,store.go} |
| scope.surface | internal | Writer scheduling and read visibility within wsauditstore; existing Flush contract preserved |
| scope.new_public_symbol | no | Proposed flushForRead and jobFlushPending are internal |
| scope.new_type_contract | no | No external signature or persistent shape change proposed; internal candidate state added |
| scope.test_surface | existing | retention_stall_test.go, retention_header_cache_test.go, idle_unload_test.go and retention_safety_test.go in agents-plugin-tool/internal/wsauditstore/ |
| complexity.reuse_points | confirmed | Read retentionStalled, segmentInventory, protectedSegment, jobBarrier, retentionRecoveryPoint and Options.Now |
| complexity.side_effect_risk | high | Candidate invalidation drives destructive freeze and age/total eviction on the writer |
| risk.correctness | high | Must retain newest recovery points, all genuine rearm triggers and protected parked data |
| risk.fit | moderate | Candidate bookkeeping must coexist with per-session metadata and batch scheduling |
| risk.test | high | Real rotations, fake-clock deadlines, cold-tail failures and concurrent barrier ordering need coverage |
| risk.security_or_contract | moderate | T0 internal change must preserve retention and recovery contracts and newer-format refusal |

## Phases

### Phase 1: Candidate-Aware Soft-Excess Stall, ReadPage Barrier Split, Newest-First Probe, Ring Ceiling, and Log Hygiene

#### Goals & Contract

1. **O(1) freezable/sweepable candidate tracking & candidate-aware stall invalidation (`archive_inventory.go`, `retention_stall.go`, `retention_policy.go`, `store_writer.go`, `window.go`, `store_evict.go`):**
   - Track candidate eligibility with a **new** writer-owned counter (e.g., `candidateRevision` and/or an O(1) freezable-candidate count covering unprotected, sealed, non-failed RAW segments outside each session's kept recovery point). `changed()` keeps bumping both the global `revision` and `sessionRevisions[dir]` exactly as now: `ReadPage`'s page-cache fence uses the global `revision` (`event_page.go:82-83`, `fence.inventory = rev`), so a rotation that stops bumping it would leave stale cached pages, and `retention_metadata_test.go` depends on the per-session revisions. Only the stall check (`retentionStalled`) stops comparing against the global `revision`.
   - When a live session rotates its active tail segment (`syncRaw` replacing an unsealed tail with a sealed segment still inside `protectedSegment` + a new unsealed tail), **do not** invalidate a soft-excess stall (`raw > EffectiveRawBytes() && total <= TotalBytes`).
   - Add the 1-minute time-based safety backoff on the fake-injectable `Store.opts.Now` clock **and** candidate-driven rearm (decision (3382)) so soft-excess stalls never spin on rotation churn while still re-evaluating promptly whenever any genuine candidate trigger fires (compaction cut, alive→dead flip, late closed-session write, `DeleteSession`, `overTotal()`, `ageDue`, limits change, or scheduled/explicit sweep).
   - Fast-path skip in `retentionPass` / `scheduleRetention`: when `total <= TotalBytes`, no segment is age-due, and the incremental O(1) sweepable candidate count is zero while `raw > EffectiveRawBytes()`, latch the stall immediately without snapshotting/sorting the full `segmentInventory`, walking all sessions, or re-reading RAW headers from disk.
   - The fast-path latch carries the previous stall's earliest `ageDue` forward. `stallRetention` (`retention_stall.go:109-123`) also derives `ageDue` from frozen, archive-only segments of closed sessions, which the RAW candidate count does not cover; dropping it would leave expired archives waiting for the backoff or the hourly sweep.
   - The backoff re-evaluation **bypasses** the fast path and runs the full session walk. The candidate count changes only on events the store observes, and a close seen only through the `IsAlive` callback is not one of them, so a fast-path latch would never notice it. The full walk re-reads liveness through `s.alive(info)` in `retentionKey`, and sessions whose key is unchanged reuse their cached metadata with no disk I/O, so one full pass per minute stays cheap.

2. **Decouple `ReadPage` from triggering retention (`event_page.go:65`, `store.go:113,590-595`, `store_writer.go:164-173`):**
   - Keep `s.Flush(ctx)` (`jobBarrier`) running `runRetention()` so all seven synchronous post-Flush assertions in `retention_stall_test.go` (`:69, :104, :125-127, :145, :170, :198-201, :221`) continue to hold deterministically.
   - Add an internal read-visibility flush barrier (e.g., `flushForRead(ctx)` / `jobFlushPending`) that flushes pending append and control lines on the writer goroutine **without** calling `runRetention()`, and call it from `ReadPage` (`event_page.go:65`).
   - Scope (decision (3380)): this removes only ReadPage's synchronous retention wait. The writer loop's batch-boundary and idle `runRetention()` calls (`store_writer.go`, `b426d4985`) stay unchanged and may still service retention pressure that was already pending; suppressing no-progress passes is goal 1's job, not this barrier's.

3. **Newest-first recovery-point header scan with early exit (`retention_segment.go:28-80`):**
   - In `retentionRecoveryPoint`, iterate RAW segments in **descending `seq` (newest-first)** order when probing `readHead(path, HeaderBound+1)`, and break immediately on the first segment with a complete readable header (yielding the exact same `keepRAW` with O(1) disk opens in the normal healthy-tail case).
   - Preserve cold unreadable-tail error & `evictFailed` backoff (`retention_safety_test.go:96-141`) and archive-only `keepZip` fallback (`retention_safety_test.go:143-177`).

4. **Mitigate `DefaultMaxLoadedRings` ring reload thrashing (`store.go:35-39`, `wsdashboard/audit.go:47-56`):**
   - Raise `DefaultMaxLoadedRings` from `64` to a fleet-safe bounded ceiling (e.g., `128`; keeping `DefaultIdleTTL = 15 * time.Minute` so inactive rings still evict promptly and resident memory stays bounded per `performance.md` Rule 1).
   - The live trace did not measure the loaded-ring count, so this is a mitigation, not a proven fix. When the sibling `261210-feat-daemon-self-cpu-io-inmemory-ring` counters are available, record the observed loaded-ring count and ring-reload count in the Result so a later reader can tell whether the ceiling mattered; otherwise say in the Result that they were not available.
   - Note: `wsagent/audit_capture.go:270-273,491` already pins actively captured sessions; raising `DefaultMaxLoadedRings` protects active multi-session fleets (56–100 sessions) from LRU thrashing across late appends and dashboard reads.

5. **Fix misleading `RAW cap:` log line and rate-limit per stall episode (`retention_policy.go:138-140`):**
   - Format the log using excess bytes alongside total and target while preserving the `"RAW cap:"` prefix:
     `RAW cap: %d excess bytes (%d total vs %d target); protected or unavailable segments are kept`
     where `excess = raw - s.limits.EffectiveRawBytes()`.
   - Emit at most once per stall episode as defined in decision (3383): once per continuous span above target, not repeated across live-session rotations, rearms, sweeps, or backoff passes that leave RAW above target.

#### Verification

- **Rotation-heavy soft-excess regression test (new, deterministic fake clock + `wsstate.FileIOCounters`):**
  - Construct a multi-session fixture above `EffectiveRawBytes()` with all live sessions protected (uncompacted / window 0) and drive multiple **actual 16 MiB / `SegmentBytes` segment rotations** across live sessions (explicitly verifying that segment count increases and rotations occur, addressing the gap where `TestRetentionStallAppendBatchesHaveOnlyAppendIO` did not actually rotate).
  - Assert: after the initial soft-excess stall latches, subsequent live-session rotations produce **0 retention passes**, **0 extra `readHead`/`retentionRecoveryPoint` disk I/O**, and **0 additional `"RAW cap:"` log lines**; then trigger a genuine rearm (compaction cut or session close) and assert the stall clears and freezes unprotected segments in 1 pass.
  - Include a closed session's frozen archive whose retention deadline arrives while the stall is latched: after the fake clock passes that deadline, the next writer boundary clears the stall and evicts the archive without waiting for the safety backoff or a sweep.
  - Advance the fake clock past the 1-minute safety backoff with no trigger and assert exactly 1 re-evaluation pass and no new `"RAW cap:"` line (decisions (3382), (3383)).
  - Callback-only close: while the stall is latched, flip a session to not-alive through the `IsAlive` callback only (no `Touch`), advance the fake clock past the 1-minute backoff, and assert that this single pass freezes the session's now-unprotected sealed segments. A fast-path re-latch must fail this test.
- **ReadPage decoupling test:**
  - With a latched soft-excess stall (or no retention pressure), call `ReadPage` repeatedly and verify pending writes are visible while `retentionPasses` does not increment and zero retention file I/O occurs.
  - With `retentionPending` set and no stall, N repeated `ReadPage` calls add at most the one coalesced pass that the writer's batch boundary would run anyway (not one pass per call), and the read barrier's reply does not run `runRetention()` itself (decision (3380)).
- **Newest-first recovery-point probe test:**
  - On a cold multi-segment RAW session (e.g., 10 sealed segments), verify `retentionRecoveryPoint`'s header-selection loop performs **1** `readHead` call (on the newest segment) instead of scanning all 10 oldest→newest, and falls back to the second-newest segment if the newest header is incomplete.
  - With the newest header complete and an **older** sealed segment unreadable, the early exit skips that segment's header. Assert that a later freeze or eviction of it fails the per-victim revalidation (`freezeSegment` -> `validateRawHeader`, `readableArchiveSource` before deleting), records a `retentionFailure`, and leaves the segment on disk, so it is never removed silently.
  - The budget covers the header-selection loop only (decision (3381)): the preceding `recoverHistoryTail` full tail read stays unchanged (`65ba3a3ab`: header probes alone cannot prove the tail readable), and the test counts its I/O separately as unchanged from the base.
- **Log wording test:**
  - Verify `"RAW cap:"` log reports `excess = raw - target` (not `raw` as excess) and emits once per stall episode.
- **Existing suite compatibility & gate:**
  - Update any existing test comments/expectations in `retention_stall_test.go` (`TestRetentionStallConfigAndDeleteRearm`), `retention_header_cache_test.go`, and `idle_unload_test.go` only where directly impacted while keeping all rearm-trigger and metadata-cache invariants green.
  - `TestRetentionStallAgeDeadlineFromFakeClock` (`retention_stall_test.go:176-205`) jumps the fake clock from the latch to `ageDue - 1ns`, past the 1-minute backoff, and then asserts zero passes. Adjust only how the test accounts for the backoff: reset the pass baseline after the backoff pass, or advance the clock in sub-minute steps. Keep its actual assertion that age equality never evicts (the strict `Before(cutoff)` check) unchanged. The `touch` subtest's `clock.Advance(time.Minute)` (`:100`) coalesces with the backoff into its single expected pass.
  - Run `go test -race -count=1 ./internal/wsauditstore ./internal/wsdashboard` + Linux `go vet` + `GOOS=windows go vet` on `w5090`.

### Result (e49d6621b7) - 2026-12-11

Commits `f19d03a4d8`, `1d35b1d513`, `0e2b016acd`, `e49d6621b7` on `impl/develop/tibia-tidy-lend` (base `110cb9a147`). All changes are in `agents-plugin-tool/internal/wsauditstore` and stay T0 (no on-disk, MCP or config shape change).

- **Goal 1 (candidate-aware stall):** `segmentInventory.candidateRevision` advances only on inventory events that can create a candidate. `syncRawFloor` takes the session's protected floor from `Store.candidateFloor`, so a live rotation sealing a segment inside its window no longer clears the stall. `changed()` still bumps the global and per-session revisions for page fences and the metadata cache.
  - A writer-owned incremental count tracks freezable candidates per session: sealed RAW segments with `seq < min(floor, max RAW seq)`. This is a superset of what a pass can freeze, because `keepRAW` never exceeds the max RAW seq. An overcount only costs one full pass; an undercount from a callback-only close waits at most for the backoff.
  - `retentionStalled()` keeps an unchanged latch. When a candidate event arrives and the count is zero, it re-latches in O(1) and keeps both `ageDue` and the original `recheck` deadline.
  - The 1-minute `retentionStallBackoff` (on `Options.Now`) together with limit changes, `overTotal`, the `ageDue` deadline, observed Touch alive flips, late closed-session writes, and sweeps always force a full pass.
  - Compaction cuts (`recordWindow`) and recovered-window changes refresh the floor and use `candidateRearm`. Deletions and inventory events invalidate the latch through `candidateRevision`.
  - Floors are refreshed at the end of each pass, in `recordWindow`, on `info()` reload, and when lifecycle is observed.
- **Goal 2 (ReadPage barrier):** the new `jobFlushRead`/`flushForRead` flushes pending lines without `runRetention()`. Only `ReadPage` uses it. `Flush` and the writer's batch and idle retention servicing are unchanged (decision (3380)).
- **Goal 3 (newest-first probe):** `retentionRecoveryPoint` probes RAW headers in descending `seq` and stops at the first complete header. The `recoverHistoryTail` full read stays (decision (3381)). Per-victim revalidation still protects older unreadable segments.
- **Goal 4 (ring ceiling):** `DefaultMaxLoadedRings` is now 128, and `DefaultIdleTTL` is unchanged. The sibling `261210-feat-daemon-self-cpu-io-inmemory-ring` counters (`Counters()`, `ring_reloads`) do not exist on this base, so the loaded-ring and ring-reload counts were **not available**. This is a mitigation, not a measured fix.
- **Goal 5 (log):** the log now reads `RAW cap: %d excess bytes (%d total vs %d target); ...` with `excess = raw - target`. It is emitted once per continuous above-target episode (decision (3383)). The episode flag is sampled in `scheduleRetention`, at the end of each pass, and right after a DeleteSession job.
- **Tests:**
  - New: `retention_stall_candidate_test.go` covers real rotations with exact I/O (0 passes, 0 probes, 0 repeated logs, 78 file ops over 6 rotations), the closed-archive age deadline, backoff, callback-only close, the ReadPage barrier and its coalescing, log episodes, fast re-latch on deletion and on new live sessions, the carried `ageDue`, and a candidate-producing cut. `retention_recovery_probe_test.go` and `archive_inventory_candidate_test.go` are also new.
  - Updated: `TestRetentionStallAgeDeadlineFromFakeClock` now accounts for the backoff. The delete case of `TestRetentionStallConfigAndDeleteRearm` now expects 0 passes, because a zero-candidate deletion fast re-latches. Two closed-session fixtures call `retentionRun` first, because a session that only has an unsealed tail no longer forces a pass.
- **Verification (at `e49d6621b7`, with `WS_*`/`WERKSCHAFT_*` stripped):**
  - `go vet`, `GOOS=windows go vet`, and `GOOS=linux go vet` on `./internal/wsauditstore ./internal/wsdashboard`: pass with 0 warnings. These ran locally; `w5090` was not used.
  - `go test -count=1 ./internal/wsauditstore`: ok (138.6s).
  - `go test -race -count=1 -timeout 90m ./internal/wsauditstore`: ok (2858.7s). An earlier run at `0e2b016acd` hit the 40-minute timeout under concurrent load with the writer still active.
  - `go test -race -count=1 ./internal/wsdashboard`: FAIL, with no data race and 4 failures unrelated to this change:
    - `TestFSPreviewEditGuardedPathsAndLinks` and `TestFSPreviewMarkdownDraftAndSaveRendering` fail the same way without `-race`, in file-preview code this branch does not touch.
    - `TestDevLiveRigStudioErrors` and `TestCommandModalFileOpBudget` fail because generated assets are missing from this worktree.
- **Reviews:** the lite and performance reviews each raised one Important finding: the zero-candidate fast re-latch was missing. Lite also raised a Minor: the episode was not sampled after DeleteSession. Both were fixed in `e49d6621b7`, and a fresh review of that commit was clean.
- **Follow-up candidates (out of scope):** `currentWindow` (`window_read.go`) and `compactionBaseline` (`compaction_baseline.go`) still use `Flush` and so still wait for retention. A new session's first rotation can still cost one full pass until its liveness is cached.


## Resolution (2026-12-11)

Phase 1 landed: candidate-aware soft-excess stall with O(1) zero-candidate re-latch and 1-minute backoff, read-only ReadPage barrier, newest-first recovery header probe, 128-ring ceiling, once-per-episode RAW cap log.
