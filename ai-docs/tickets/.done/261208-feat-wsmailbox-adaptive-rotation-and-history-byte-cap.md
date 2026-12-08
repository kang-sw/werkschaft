---
title: "wsmailbox 적응형 링 회전 임계치 및 글로벌 히스토리 바이트 상한"
related:
  261119-epic-ws-daemon-sqlite-storage: notes wsmailbox excluded from SQLite migration at lines 76-79 (Non-Scope) because it uses a memory-first JSONL ring; this ticket eliminates the ring's fixed-threshold write amplification and unbounded global history growth
  261208-feat-daemon-startup-insights-watermark-and-audit-async-scan: sibling daemon I/O hotspot ticket targeting startup insights watermark and async audit scan
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: da62774d3d5537f7
sage-review-completeness-reviewed: da62774d3d5537f7
completed: 2026-12-08
---

# wsmailbox Adaptive Ring Rotation Threshold and Global History Byte Cap

## Background

Live profiling on corporate Windows + AhnLab V3 (`develop @ a577b62fa`, daemon PID `59952`) measured steady-state daemon I/O at `3,749 ops/s` (`Read 632/s`, `Write 141/s`, `Other 2,976/s`), `CPU 180%`, `RAM 2.53 GB`, and `ASDSvc.exe` `CPU 104%` (`1,027 ops/s`). Inspection of the live `wsmailbox` restore ring (`<cache-root>/mailbox-ring/*.jsonl`) revealed why:

1. **Unbounded global history dominates the live snapshot (`26.43 MB` of `29.5 MB` = `89.6%`):**
   - `agents-plugin-tool/internal/wsmailbox/history.go:25,29` bounds each session window only by count (`HistoryCap = 100`) and time (`HistoryRetention = 30 * 24 * time.Hour`).
   - In `memstore.go:988-1002`, `state.reap(now)` evicts a session's history only after 30 days of inactivity (`historyIdle` at `history.go:155-161`), with no closed-session distinction and no global byte cap.
   - Across `2,590` session windows (`18,505` entries), full message bodies accumulated to `23.75 MB` (`26.43 MB` serialized history), while `Baseline` held `1.89 MB` (`1.01 MB` `Reply` + `868 KB` `History` names), `Reply` held `1.15 MB`, and actual pending unread mail in `Named` stores was only **2 messages (`12.8 KB`)**.
   - Additionally, `state.reap` (`memstore.go:988-1015`) removes expired entries from `st.History` after `HistoryRetention` without ever deleting expired keys from `st.Baseline.History` (`legacy.go:45`), allowing `Baseline.History` to grow monotonically across months.
2. **Fixed `1 MiB` ring rotation threshold causes `29.2x` write amplification (`ring.go:50,324-369,390-398`):**
   - `ring.go:50` defines a fixed `segmentBytes int64 = 1 << 20` (`1 MiB`).
   - `maybeRotate()` (`ring.go:390-398`) triggers `ring.rotate(&in.st)` as soon as `in.ring.sinceSnapshot >= segmentBytes`.
   - Every `1 MiB` of delta appends rewrites the entire `29.5 MB` snapshot via temp-file create, write, close, `os.Rename`, and oldest-segment unlink (`ring.go:331-368`), emitting `ringWarn` (`ring.go:328-330`) and producing `295.5 MB` across 10 segments (`29.2x` write amplification, 7 slow-write warnings in 2 minutes on Windows + AhnLab V3).

## Decisions

1. **Adaptive Ring Rotation Threshold (`<= 2x` write amplification, bounded crash-recovery replay; owner `(2892)=a`):**
   - Scale the segment rotation threshold in `agents-plugin-tool/internal/wsmailbox/ring.go` proportionally to the last written/loaded snapshot byte size, clamped between a base floor (`segmentBytes = 1 << 20`, `1 MiB`) and a recovery-replay ceiling (`maxSegmentBytes = 16 << 20`, `16 MiB`):
     - `effectiveThreshold = clamp(max(segmentBytes, r.lastSnapshotBytes), segmentBytes, maxSegmentBytes)` (computed safely even when tests override `segmentBytes` below or above `maxSegmentBytes`: `floor := segmentBytes`, `ceil := max(segmentBytes, maxSegmentBytes)`, `min(max(floor, r.lastSnapshotBytes), ceil)`).
   - Seed `r.lastSnapshotBytes` in `ring.open` (`ring.go:103-174`) directly from `loadSegment`'s returned `size - sinceSnapshot` (`ring.go:149,263`, which equals `int64(len(first) + 1)` — the opening snapshot JSONL line length including its trailing newline) and update `r.lastSnapshotBytes = int64(r.buf.Len())` on every `ring.rotate` (`ring.go:363`). Never leave `lastSnapshotBytes` at `0` until a second rotation.
   - **Write amplification & recovery math:** While `lastSnapshotBytes <= maxSegmentBytes` (normal steady state with Phase 2's `8 MiB` history cap keeps snapshots around `~10–11 MiB`), each segment absorbs at least `lastSnapshotBytes` of delta appends before rewriting `~lastSnapshotBytes` once -> at most `1.0x` snapshot rewrite per `1.0x` delta bytes (`<= 2.0x` total disk bytes written per cycle, down from `29.2x`). When an unusually large unread queue temporarily pushes snapshot size above `16 MiB`, clamping at `maxSegmentBytes = 16 MiB` bounds crash-recovery `loadSegment` delta replay tail size and preserves `SegmentCount = 10` disk usage bounds.
   - **Warning hygiene (`ring.go:328-330`):** Emit `ringWarn("the live mailbox state (%d bytes) outgrows a ring segment (%d bytes); segments grow past it", r.buf.Len(), maxSegmentBytes)` **ONLY when `int64(r.buf.Len()) > maxSegmentBytes`**. Normal adaptive growth within `[segmentBytes, maxSegmentBytes]` never emits warnings, eliminating steady-state warning spam. Existing fixed-threshold unit tests that assert the warning or 1-delta rotation (`memstore_test.go:231-297` and `snapshot_test.go:167-169`) pin `maxSegmentBytes = segmentBytes` alongside `segmentBytes`.

2. **Global History Byte Cap with Lock-Free Liveness Snapshot & Tiered Eviction (`8 MiB` default; owner `(2893)=a`):**
   - Enforce a global in-memory history byte budget `historyByteCap int64 = 8 << 20` (`8 MiB` default, package variable test seam alongside `segmentBytes`) in `agents-plugin-tool/internal/wsmailbox/history.go` and `memstore.go`.
   - **Zero O(N) serialization on append (`ai-docs/manuals/performance.md`):** Track per-session byte weight (`historyBytes map[string]int64`) and `totalHistoryBytes int64` in unexported fields on `state` (`memstore.go:526-537`) using deterministic `historyEntryBytes(e HistoryEntry) int64` (`len(Name) + len(Direction) + len(Counterparty) + len(Body) + 64` bytes structural overhead). Seed once on `loadSegment` (`fill()`) and `reconcileHistory()`; update only the touched `sessionKey` slice in `state.apply(rec)` (`memstore.go:950-962`, `O(len(window)) <= 100` entries); adjust in `O(1)` per evicted/trimmed entry in `reap`.
   - **Lock-free active-session snapshot push (no callbacks under `in.mu`):**
     - Calling `wsdashboard.Index.Session` inside `reap` while holding `wsmailbox` `in.mu` would establish an unsafe lock order (`in.mu` -> `Runner r.mu` -> conv state, because `Index.Session` calls `x.effective` outside `x.mu` at `wsdashboard/index.go:966-981`, calling `ClosedAt` -> `Runner.AgentRecord` -> `memoryRecordOf` at `wsagent/runner_closed_cache.go:65-76`).
     - Instead, expose lock-free push functions in `wsmailbox`: `UpdateActiveSessions(replyIDs map[string]struct{})` (cloning `replyIDs` into an immutable unexported `activeSessionSet{ready: true, replyIDs: ...}` stored behind `atomic.Pointer[activeSessionSet]`) and `ResetActiveSessions()` (restoring the unset `!ready` state for shutdown/test cleanup). Inside `reap`, reading liveness is a single lock-free `atomic.Pointer.Load()` — zero foreign locks acquired under `in.mu`.
     - Remember `wsdashboard.Index` tracks `ReplyID`s (`wsdashboard/index.go:117-120`), while `st.History` is keyed by `sessionKey`; inside `wsmailbox`, `ReplyID(sessionKey)` (`replyid.go:28-30`) maps each `sessionKey` deterministically to `snap.replyIDs[ReplyID(key)]`.
   - **Deferred byte-cap eviction & persistent-only startup relief (`InitialRefreshDone` gate):**
     - `wsmailbox.EnablePersistent()` runs at `cmd/ws-mcp/dashboard.go:123` and `OpenPersistent` at `:492` **before** `Index` completes `InitialRefreshDone` (`wsdashboard/daemon_runtime.go:265-270`). Running byte-cap `reap` inside `openInstance` before liveness is populated would misclassify idle hosted leads (woken via `Mail.Watch`) as closed and wipe recent mail needed by `restoreRecentMailMax = 5` (`internal/mcp/hosted_render.go:182,202-218`, `internal/mcp/workflow_manual.go:189,263-264`).
     - **Contract:** While the active-session snapshot is unset (`snap == nil || !snap.ready`), `reap` runs ONLY time-based `HistoryRetention` (`30d`) expiry (plus eligible `>30d` `Baseline.History` cleanup and `ReapReplyEntries`) and **skips** the byte-cap passes (Pass 1–3).
     - `wsdashboard/daemon_runtime.go` performs a full `d.index.Sessions()` build of `liveReplyIDs` and pushes `wsmailbox.UpdateActiveSessions(liveReplyIDs)` in `poll()` right after `d.index.Refresh()` and before `close(d.initialRefreshDone)` (`daemon_runtime.go:266-270`) and on periodic `ticker.C` refreshes (`daemon_runtime.go:292-294`), whereas `d.sessionChanged(replyID)` (`index.go:740,756`, `daemon_runtime.go:20-25`) updates ONLY the changed `replyID`'s membership via `d.index.Session(replyID)` in a copy-on-write set and pushes it via `UpdateActiveSessions` to avoid O(N²) rebuilds. Because `RefreshClock` expiry (`daemon_runtime.go:295-296`) does not fire `OnChange`, any staleness is strictly in the protective direction (never wrongly evicting a live session) and is bounded by the periodic `ticker.C` rebuild; never push removals from inside a clock-tick lock.
     - In `cmd/ws-mcp/dashboard.go` after `OpenPersistent` (`:492-495`), wait on `<-daemon.InitialRefreshDone()` (mirroring `startRemoteMailAfterRefresh` at `:499`) and call `wsmailbox.TriggerStartupRelief()` — a persistent-only helper that acquires each registered persistent instance's `in.mu`, runs `reap`, and triggers `ring.rotate(&in.st)` **ONLY if `reap` removed `> 0` bytes** (preventing transient CLI `openInstance` calls or cap-exceeded protected sets from rotating needlessly).
   - **Local active-session signals & fallback:** Regardless of snapshot presence, a session is also classified active if `st.Listening[key]` has an armed wait marker, OR `st.Reply.Entries[ReplyID(key)].LastSeen` or the session's newest `HistoryTime` falls within `historyActiveWindow = 15 * time.Minute` of `now` (protecting active transient CLI/subagent sessions and unit tests when explicit snapshot entries are absent once `ready` is set or during direct tests calling `UpdateActiveSessions`).
   - **Deterministic tiered eviction order & retention-floor precedence (`state.reap`):**
     - **Pass 1 (Closed/idle sessions):** Evict oldest closed/idle sessions completely (sorted ascending by newest `HistoryTime`, malformed/unparsable timestamps first, tie-broken by lexicographic `sessionKey`) until `totalHistoryBytes <= historyByteCap` or no closed/idle sessions remain.
     - **Pass 2 (Active sessions `> 10` entries):** Trim active sessions down to their newest `historyActiveProtectedCount = 10` entries (protecting `restoreRecentMailMax = 5` with margin) until `totalHistoryBytes <= historyByteCap` or all active sessions have `<= 10` entries.
     - **Pass 3 (Active sessions `2..10` entries down to `1` newest entry):** Trim active sessions down to **at most `1` newest entry per active session** until `totalHistoryBytes <= historyByteCap` or every active session has `<= 1` entry.
     - **Deterministic global reselection rule (Passes 2 & 3):** After each single entry removal, reselect the globally oldest eligible entry across all active sessions with total tie-break order: (1) malformed/unparsable timestamps first, (2) oldest timestamp, (3) lexicographic `sessionKey`, (4) lexicographic `entry.Name`.
     - **Precedence invariant:** **The 1-newest-entry-per-active-session floor takes precedence over the `8 MiB` target cap.** If `totalHistoryBytes > historyByteCap` even after every active session has at most `1` entry (whether from a single `> 8 MiB` message or many active sessions), Pass 3 stops cleanly with no error and no forced rotation when `0` bytes were removed. Formally: post-reap `totalHistoryBytes <= max(historyByteCap, sum_active(size_of_newest_entry))`.
   - **Revision & memo invalidation (`snapshot.go:131-145`):** Pass all evicted and trimmed `sessionKey`s to `st.revs.bumpHistoryReap(reapedHistory)` so `HistoryIfChanged`, `SessionMailSnapshotIfChanged`, and `mcp/mailbox_history_memo.go` (`sharedMailboxHistoryMemo`) invalidate accurately.

3. **Legacy Baseline (`legacy.go:42`) & Reply Store (`replyid.go:61,226`) Safety Boundaries:**
   - **Safe to prune at rotation/reap:** Delete `st.Baseline.History[key]` (`legacy.go:45`) ONLY when `len(st.History[key]) == 0`, every recorded entry name in `st.Baseline.History[key]` parses via `HistoryTime(name)` as older than `HistoryRetention` (`30d`), **AND** `<cacheRoot>/mailbox-history/<key>` either does not exist (`os.IsNotExist`) or has `info.ModTime()` older than `HistoryRetention` (`now.Sub(info.ModTime()) > HistoryRetention`, matching `reconcileHistory` at `legacy.go:283-286`). Rationale: checking both entry timestamps and directory `mtime` prevents a directory with old entry names but recent `mtime` (e.g., rewritten by a downgraded binary) from churning into repeated re-import/reap cycles, and retaining `Baseline.History[key]` for sessions `< 30d` old evicted early by `historyByteCap` prevents `reconcileHistory` (`legacy.go:291-315`) from re-importing evicted files on next start.
   - **Explicitly OUT OF SCOPE (unsafe to drop):**
     - Do **NOT** drop `st.Baseline.History[key]` for sessions `< 30d` old evicted by `historyByteCap`, or when directory `mtime <= HistoryRetention` (resurrection/churn risk at `legacy.go:283-315`).
     - Do **NOT** drop `st.Baseline.Reply` or `st.Baseline.Named` (`legacy.go:43-44`), because they are the 3-way reconciliation diff base in `reconcileReplyStore` (`legacy.go:349-367`) and `reconcileStore` (`legacy.go:334-343`).
     - Do **NOT** shorten `ReplyRetention` (`30d`, `replyid.go:228`) or drop live/recent `ReplyEntry` records (`replyid.go:43-49,233-242`) or `MaxContacts = 20` (`replyid.go:64`).

4. **Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`:
   - **Zero wire/schema changes:** `record` (`ring.go:67-77`), `state` (`memstore.go:526-537`), `HistoryEntry` (`history.go:43-48`), `ReplyStore`/`ReplyEntry` (`replyid.go:43-49,111-117`), and `baseline` (`legacy.go:42-46`) keep identical JSON fields and types. All new tracking fields (`ring.lastSnapshotBytes`, `state.historyBytes`, `state.totalHistoryBytes`, `state.revs`) and `activeSessionSet` are unexported/in-memory and omitted from JSON.
   - **Forward (new binary writes -> older binary reads):** Older binaries decode segments via `loadSegment` (`ring.go:228-264`) and `loadView` (`ring.go:179-202`). `loadSegment` reads the whole segment (`os.ReadFile`, `ring.go:229`) without enforcing `segmentBytes`, so `1 MiB..16 MiB` adaptive segments and `8 MiB`-capped `History` snapshots parse and replay identically on older binaries.
   - **Backward (older binary writes -> new binary reads):** New `ring.open` (`ring.go:103-174`) reads older `1 MiB`-rotated segments (and oversized `29.5 MB` upgrade segments) via `loadSegment`, seeds `lastSnapshotBytes = size - sinceSnapshot` and `totalHistoryBytes`, and defers byte-cap relief until `InitialRefreshDone` + `TriggerStartupRelief()`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **No circular imports & strict lock ordering:** `internal/wsmailbox` must NOT import `internal/wsdashboard`, `internal/wsagent`, or `internal/mcp`; `wsdashboard`/`cmd/ws-mcp` push active `ReplyID`s via lock-free `UpdateActiveSessions`, never called back under `in.mu`.
- **I/O-free interactive reads & zero O(N) append cost (`performance.md`):** `Store.History`, `Store.NamedQueue`, `Store.ReplyQueue`, and `Tx.AppendHistory` perform zero full-history JSON re-serialization and zero extra file reads; rotation remains inline on `maybeRotate` once per adaptive segment.
- **Unread mail & active return-address safety:** Never drop or trim `Named.Queues`, `Reply.Queues`, `Listening`, or unexpired (`<= 30d`) `ReplyEntry` records, and never resurrect evicted history from `mailbox-history/` on reopen.
- **Test-discipline (`testing.md`):** No raw `time.Sleep` or sub-second `time.After`; use injected `storeNow` clock, `wsstate.FileIOCounters()` before/after deltas in non-parallel tests, and actual segment byte sizes for write-amplification measurement.
- **Remote verification (`w5090`):** Run `go test` and `GOOS=windows go vet` on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run`, including `-race` as final gate.

## Prior Decisions

- `e973b72b4` / `2fa607f39` (2026-11-18, `261117-feat-ws-mailbox-memory-first-store`): "Memory-first store with a segmented JSONL restore ring (`1 MiB` segment threshold, `SegmentCount = 10`); steady-state sends perform 1 append `write()` with zero reads and zero `fsync`, and rotation carries forward live state after reaping expired entries." — bearing: constrains (preserve single-append steady-state path, T0 restore ring wire format, and legacy downgrade export/reconcile)
- `a36448626` (2026-12-03) & `6dcc892c7` (2026-12-06): "`restoreRecentMailMax = 5` caps recent restored mail on hosted session restore (`hosted_render.go`, `workflow_manual.go`), and `stateRevs` memoizes mailbox history/snapshot reads without JSON changes." — bearing: constrains (protect active recent history across `InitialRefreshDone` startup and invalidate `stateRevs` on eviction/trim)
- `ai-docs/manuals/performance.md` & owner decisions `(2892)=a`, `(2893)=a` (2026-12-08): "Type 1 stores remain memory-first with whole-segment retention and per-action file-operation measurement; adaptive ring rotation threshold (`1..16 MiB`) and `8 MiB` global history byte cap (evicting closed/idle sessions oldest-first while protecting active recent history) ship at T0." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmailbox/ring.go, history.go, memstore.go, legacy.go, snapshot.go, rotation_cap_test.go, memstore_test.go, snapshot_test.go; agents-plugin-tool/internal/wsdashboard/daemon_runtime.go; agents-plugin-tool/cmd/ws-mcp/dashboard.go |
| scope.surface | cross-module | internal/wsmailbox adaptive rotation, history eviction, and lock-free active-session snapshot API wired from wsdashboard/daemon_runtime.go and cmd/ws-mcp/dashboard.go |
| scope.new_public_symbol | yes | exports `wsmailbox.UpdateActiveSessions`, `wsmailbox.ResetActiveSessions`, and `wsmailbox.TriggerStartupRelief` |
| scope.new_type_contract | no | uses unexported `activeSessionSet` behind `atomic.Pointer` with plain `map[string]struct{}` / `func()` signatures and zero JSON/wire changes (T0) |
| scope.test_surface | new-files | adds `agents-plugin-tool/internal/wsmailbox/rotation_cap_test.go` (adaptive rotation, byte-measured write amplification, `wsstate.FileIOCounters()`, active-vs-closed eviction, `-race` concurrent push+rotate) and pins `maxSegmentBytes` in existing fixed-threshold tests (`memstore_test.go`, `snapshot_test.go`) |
| complexity.reuse_points | confirmed | inspected ring.go, history.go, memstore.go, legacy.go, replyid.go, snapshot.go, memstore_test.go, snapshot_test.go, cmd/ws-mcp/dashboard.go, wsdashboard/daemon_runtime.go, wsdashboard/index.go, wsagent/runner_closed_cache.go, mcp/hosted_render.go, mcp/workflow_manual.go, wsstate/file_io_counts.go |
| complexity.side_effect_risk | moderate | rotation-time history eviction interacts with `stateRevs` memo invalidation, `legacy.go` `reconcileHistory` mtime/resurrection guard, and `InitialRefreshDone`-gated `TriggerStartupRelief()` ordering |
| risk.correctness | high | must seed `lastSnapshotBytes = size - sinceSnapshot` on open, preserve 1-newest-entry active floor over 8 MiB cap, defer byte-cap reap until `InitialRefreshDone`, avoid foreign locks under `in.mu`, and prevent `Baseline.History` resurrection |
| risk.fit | low | lock-free `atomic.Pointer` snapshot push mirrors `wsdashboard.syncCatalogLiveRoots()` and extends existing `ring.go`/`memstore.go` rotation and reap paths directly |
| risk.test | moderate | deterministic non-parallel tests verify `file_io_atomic_replace` deltas, actual segment byte write amplification (`<= 2.2x`), `storeNow` tiered eviction tie-breaks, and `-race` safety |
| risk.security_or_contract | low | T0 transparent on-disk JSONL and legacy formats; `ReplyRetention` (`30d`) and active `id:` return addresses remain intact |

## Phases

### Phase 1: Adaptive Ring Rotation Threshold & Write-Amplification Cap (`internal/wsmailbox/ring.go`)

- **Track `lastSnapshotBytes` on `ring` (`ring.go:83-93,142-164,228-264,324-370`):**
  - Add `lastSnapshotBytes int64` to `ring` (`ring.go:83-93`).
  - In `ring.open` (`ring.go:149`), seed `r.lastSnapshotBytes = size - sinceSnapshot` when loading an existing newest segment (per `loadSegment` at `ring.go:263`, `size - sinceSnapshot == int64(len(first) + 1)`, the exact opening snapshot line length including `\n`). When `open` falls through to `r.rotate(st)` (`ring.go:159`), `rotate` sets `r.lastSnapshotBytes = int64(r.buf.Len())` (`ring.go:363`).
- **Adaptive rotation threshold (`ring.go:48-50,328-330,387-398`):**
  - Keep `var segmentBytes int64 = 1 << 20` (`1 MiB` base floor, existing test seam) and add `var maxSegmentBytes int64 = 16 << 20` (`16 MiB` recovery-replay upper bound).
  - Add `(r *ring) rotationThreshold() int64` computing `floor := segmentBytes`, `ceil := max(segmentBytes, maxSegmentBytes)`, `return min(max(floor, r.lastSnapshotBytes), ceil)`.
  - Update `maybeRotate()` (`ring.go:390-398`) to compare `in.ring.sinceSnapshot < in.ring.rotationThreshold()`.
  - Update the size warning in `ring.rotate` (`ring.go:328-330`): emit `ringWarn("the live mailbox state (%d bytes) outgrows a ring segment (%d bytes); segments grow past it", r.buf.Len(), maxSegmentBytes)` **ONLY when `int64(r.buf.Len()) > maxSegmentBytes`** (never on normal adaptive growth within `[segmentBytes, maxSegmentBytes]`).
- **Pin existing fixed-threshold tests (`memstore_test.go:234-236`, `snapshot_test.go:167-169`):**
  - In `TestMemStoreRotationCarriesLiveStateAndReapsIdleState` (`memstore_test.go:234-236`) and `TestStoreRevisionsUpdateOnLegacyReconcileAndRotationReap` (`snapshot_test.go:167-169`), also pin `maxSegmentBytes = segmentBytes` (and restore via `t.Cleanup`) so their fixed-threshold rotation and warning assertions stay intact without interfering with adaptive-threshold tests.
- **File I/O instrumentation (`ring.go:331,346`):**
  - Route `ring.rotate` temp file creation through `wsstate.CreateTemp(r.dir, ".segment-*")` and record `wsstate.CountFileIO("atomic_replace")` at `os.Rename(tmp.Name(), path)` (`ring.go:346`) so `wsstate.FileIOCounters()` reports `"file_io_create_temp"` and `"file_io_atomic_replace"` (`file_io_counts.go:50-51`) cleanly without changing rename semantics.
- **Phase 1 verification checkpoint (must pass before Phase 2 starts):**
  - Verify in `rotation_cap_test.go` + existing `wsmailbox` tests: (a) `ring.open` seeds `lastSnapshotBytes == size - sinceSnapshot` immediately on reopen without waiting for a second rotation; (b) adaptive threshold scales across `[segmentBytes, maxSegmentBytes]` and clamps at `maxSegmentBytes`; (c) `ringWarn` fires ONLY when `r.buf.Len() > maxSegmentBytes` (0 warnings within `[segmentBytes, maxSegmentBytes]`); (d) pinned fixed-threshold tests (`memstore_test.go`, `snapshot_test.go`) pass; (e) in a non-parallel test using before/after `wsstate.FileIOCounters()["file_io_atomic_replace"]` deltas plus actual segment file byte sizes (`os.Stat` / `ring.size` deltas, NOT `FileIOCounters()`), appending `256 KiB` of churn deltas on a `~256 KiB` snapshot (`segmentBytes = 4096`, `maxSegmentBytes = 1 << 20`) produces `<= 2` rotations and `<= 2.2x` total bytes written / delta bytes.

### Result (9ac025f7d) - 2026-12-08

- Implemented adaptive rotation with an exact loaded/written snapshot byte seed, a 1 MiB floor and 16 MiB replay ceiling; warnings now occur only beyond the ceiling. Rotation temp creation and atomic replacement are instrumented.
- Remote checkpoint before Phase 2: `env -u WS_MCP_NAMESPACE go test -v -count=1 ./internal/wsmailbox/...` on w5090 passed with 0 FAIL and 0 SKIP (`exec_retold-procedure-recliner`).
- Measured actual segment growth: 262,446 delta bytes, 523,886 written bytes, one rotation, 1.996x amplification. Fixed-threshold tests pin both threshold seams. Loaded snapshot and warning boundaries are covered.
- Compatibility remains T0: no JSON field/type changes or segment read-size restrictions.

### Phase 2: Global History Byte Cap, Lock-Free Liveness Push, & Deferred Startup Relief (`internal/wsmailbox/history.go`, `memstore.go`, `legacy.go`, `wsdashboard/daemon_runtime.go`, `cmd/ws-mcp/dashboard.go`)

- **Incremental history byte accounting (`history.go`, `memstore.go:526-537,950-962`):**
  - Add `var historyByteCap int64 = 8 << 20` (`8 MiB`), `const historyActiveProtectedCount = 10`, and `const historyActiveWindow = 15 * time.Minute` in `history.go`.
  - Add `historyEntryBytes(e HistoryEntry) int64` (`int64(len(e.Name)+len(e.Direction)+len(e.Counterparty)+len(e.Body)) + 64`) and `historyWindowBytes(window []HistoryEntry) int64`.
  - Add unexported `historyBytes map[string]int64` and `totalHistoryBytes int64` to `state` (`memstore.go:526-537`, omitted from JSON for T0).
  - Seed `recomputeHistoryBytes()` inside `state.fill()` (`ring.go:267-287`) and `emptyState()` (`memstore.go:539-547`); in `state.apply(rec)` (`memstore.go:950-962`), update `historyBytes[key]` and `totalHistoryBytes` incrementally for each touched `key` in `rec.History` (zero full-map re-scan or JSON marshal per append).
- **Lock-free active-session snapshot push (`memstore.go`, `wsdashboard/daemon_runtime.go`, `cmd/ws-mcp/dashboard.go`):**
  - In `wsmailbox`, define unexported `type activeSessionSet struct { ready bool; replyIDs map[string]struct{} }` stored in `var activeSessions atomic.Pointer[activeSessionSet]`.
  - Export `UpdateActiveSessions(replyIDs map[string]struct{})` (clones `replyIDs` into an immutable `activeSessionSet{ready: true, replyIDs: ...}` and stores atomically) and `ResetActiveSessions()` (stores `nil` for shutdown/test cleanup).
  - In `wsdashboard/daemon_runtime.go`: add `(d *Daemon) syncMailboxActiveSessions()` performing the full `d.index.Sessions()` rebuild (`s.Live` -> `s.ReplyID`) in `poll()` right after `d.index.Refresh()` / before `close(d.initialRefreshDone)` (`daemon_runtime.go:266-270`) and on periodic `ticker.C` refreshes (`daemon_runtime.go:292-294`), plus a copy-on-write single-`replyID` update helper in `d.sessionChanged(replyID)` (`index.go:740,756`, `daemon_runtime.go:20-25`, reading `s, ok := d.index.Session(replyID); ok && s.Live`) to avoid O(N²) rebuilds. Because `RefreshClock` expiry (`daemon_runtime.go:295-296`) does not fire `OnChange`, any staleness is strictly protective (never wrongly evicting a live session) and bounded by `ticker.C` (never push removals from inside a clock-tick lock).
  - Export `TriggerStartupRelief()` (persistent-only: iterates registered persistent instances in `registry`, acquires `in.mu`, runs `removed := in.reapState(storeNow())`, and when `removed > 0`, calls `in.ring.rotate(&in.st)` logging errors via `ringWarn("rotate mailbox ring: %v", err)` matching `maybeRotate()` at `ring.go:395-397`).
  - In `cmd/ws-mcp/dashboard.go`: after `OpenPersistent` succeeds (`:492-495`), spawn a lifecycle-bound goroutine waiting on `<-daemon.InitialRefreshDone()` (stopped on `BeforeUnlock`) to invoke `wsmailbox.TriggerStartupRelief()`, and call `wsmailbox.ResetActiveSessions()` during shutdown (`BeforeUnlock` / `exportMailbox`).
  - Inside `wsmailbox`, `(st *state) sessionHistoryActive(key string, window []HistoryEntry, now time.Time, snap *activeSessionSet) bool` reads `snap` lock-free and returns `true` if `_, armed := st.Listening[key]; armed`, OR `(snap != nil && has(snap.replyIDs, ReplyID(key)))`, OR `st.Reply.Entries[ReplyID(key)].LastSeen` is within `historyActiveWindow` of `now`, OR the newest `HistoryTime` in `window` is within `historyActiveWindow` of `now`.
- **Tiered eviction, floor precedence, & safe `Baseline.History` pruning (`memstore.go:984-1015`, `history.go`):**
  - Define `(in *instance) reapState(now time.Time) (removedBytes int64)` as `return in.st.reapAt(now, filepath.Join(in.cacheRoot, HistoryDirName))`, called by both `in.maybeRotate()` (`ring.go:394`) and `TriggerStartupRelief()`. Also keep `(st *state) reap(now time.Time)` calling `st.reapAt(now, "")` for direct unit tests, implementing `(st *state) reapAt(now time.Time, legacyHistoryRoot string) (removedBytes int64)`:
    1. **30-day retention expiry:** Always reap `st.History[key]` where `historyIdle(window, now)` is true (`> HistoryRetention`), updating `historyBytes` and `totalHistoryBytes` and accumulating `removedBytes`.
    2. **Expired `Baseline.History` cleanup:** Delete `st.Baseline.History[key]` ONLY when `len(st.History[key]) == 0`, every entry name in `st.Baseline.History[key]` parses via `HistoryTime(name)` as older than `HistoryRetention` (`30d`), **AND** `legacyHistoryRoot == ""` or `os.Stat(filepath.Join(legacyHistoryRoot, key))` returns `os.ErrNotExist` or `now.Sub(info.ModTime()) > HistoryRetention` (`legacy.go:283-286`). Leave `Baseline.History[key]` for `< 30d` evicted sessions, `Baseline.Reply`, `Baseline.Named`, and `ReplyRetention` (`30d`, `replyid.go:228`) untouched.
    3. **Gated global byte-cap passes (run ONLY when `snap := activeSessions.Load(); snap != nil && snap.ready && st.totalHistoryBytes > historyByteCap`):**
       - **Pass 1 (Closed/idle sessions):** Collect non-active sessions, sort ascending by `(timeOK, newestTime, sessionKey)` (malformed/unparsable timestamps first, then oldest timestamp, then lexicographic `sessionKey`), and evict whole windows until `st.totalHistoryBytes <= historyByteCap` or none remain.
       - **Pass 2 (Active sessions `> 10` entries):** While `st.totalHistoryBytes > historyByteCap`, repeatedly select the globally oldest eligible front entry across active sessions with `len(window) > historyActiveProtectedCount` (`10`) using total tie-break order `(parsedOK, entryTime, sessionKey, entry.Name)` (malformed timestamps first) and remove that single oldest entry.
       - **Pass 3 (Active sessions `2..10` entries down to `1` newest entry):** While `st.totalHistoryBytes > historyByteCap`, repeatedly select the globally oldest eligible front entry across active sessions with `len(window) > 1` using the same 4-key total tie-break order and remove that single oldest entry. **Stop cleanly when all active sessions have `<= 1` entry** — the 1-newest-entry-per-active-session floor takes strict precedence over `historyByteCap` (`totalHistoryBytes <= max(historyByteCap, sum_active(size_of_newest_entry))`).
    4. **Revision invalidation:** Pass all evicted and trimmed `sessionKey`s in `reapedHistory` to `st.revs.bumpHistoryReap(reapedHistory)` (`snapshot.go:131-145`).
- **Deterministic & `-race` Tests (`agents-plugin-tool/internal/wsmailbox/rotation_cap_test.go`):**
  - Test `InitialRefreshDone` deferral: verify `!ready` (`ResetActiveSessions()`) skips Pass 1–3 on `reap`/`openInstance`, then `UpdateActiveSessions` + `TriggerStartupRelief()` evicts closed sessions, rotates ONCE when bytes were removed, and does ZERO rotations when `removedBytes == 0`.
  - Test tiered eviction & precedence: closed/idle sessions evict oldest-first; active sessions keep `10` entries when sufficient, trim `10 -> 1` deterministically by 4-key tie-break when active total exceeds `historyByteCap`, and preserve the `1` newest entry per active session even when `sum_active(newest) > historyByteCap` with zero error and zero loop/rotation churn.
  - Test `Baseline.History` mtime guard (recent directory `mtime` retains `Baseline.History[key]`; `>30d` expired `mtime` + entries prunes `Baseline.History[key]`) and `<30d` evicted session non-resurrection across reopen.
  - Test unread `Named.Queues` and `Reply.Queues` preservation, `HistoryIfChanged` / `Revisions()` invalidation, and a `-race` concurrent test calling `UpdateActiveSessions` while rotating the ring across goroutines.

### Result (cd86fc232) - 2026-12-08

- Added incremental per-window byte accounting and the 8 MiB history budget. Reaping defers byte-cap eviction until a complete liveness snapshot is ready, evicts closed windows first, then globally trims oldest active entries while preserving each active session's newest entry.
- The dashboard publishes immutable full/per-ID rosters outside mailbox locks. Startup relief waits for the initial refresh, rotates only after removed bytes, and is canceled/joined before shutdown resets liveness.
- Retained legacy baselines for early evictions to prevent resurrection; expired baseline pruning checks both entry timestamps and directory mtime. Unread queues, listening markers and recent reply entries remain intact. History and session-mail revisions invalidate memoized readers.
- Implementation placement: accounting/reaping, immutable liveness, dashboard roster handling and startup lifecycle helpers live in focused sibling files. A heap implements global reselection without rescanning every session per removed entry. Baseline-only cleanup contributes removed bytes so startup persists that cleanup.
- Verification ran exclusively on w5090 with the prescribed `parallel-run wsmailbox-io 25 --sync` wrapper. Local work used formatting and git checks only.
  - New mailbox tests: `go test -v -count=1 -run "TestHistory(Byte|Cap|Baseline|Startup|Eviction|ActiveSnapshot|Persistent)" ./internal/wsmailbox/...` passed, 0 FAIL / 0 SKIP (`exec_stifle-stinky-gecko`).
  - New dashboard roster, MCP eviction-memo and command startup tests passed without race first, 0 FAIL / 0 SKIP (`exec_stream-galvanize-bacterium`).
  - Final gate (`exec_amperage-scooter-decipher`): `go test -v -count=1 -run "^TestTestwaitRatchet$" ./internal/wstestutil/...`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -race -count=1 -v ./internal/wsmailbox/...`, and `go test -race -count=1 -v -run "Test(MailboxHistory|DashboardMailboxMemo|MailboxActiveRoster|MailboxStartupRelief)" ./internal/mcp ./internal/wsdashboard ./cmd/ws-mcp` all passed. Full output was read: 0 FAIL / 0 SKIP. The timer ratchet parsed 2,880 test files with 448 unchanged exceptions.
  - Persistent interactive History/NamedQueue/ReplyQueue/AppendHistory tests assert zero extra instrumented file operations while the append increases the ring size. Concurrent liveness/rotation, retention tiers, protected-floor no-op relief, reopen durability, legacy non-resurrection, and memo invalidation passed under race.
- Broader command-suite limitation: the attempted exact full `go test -count=1 ./internal/wsmailbox/... ./cmd/ws-mcp/...` passed wsmailbox but failed unrelated command fixtures: missing rsync `libpopt.so.0`, holder `cleanup_pending`, and lock inspection READY timeout. Parent direction at 2026-12-08 03:10Z explicitly narrowed the final gate to affected tests and prohibited debugging these unrelated failures. No unrelated fixture changes were made.
- Fresh independent `code-review-lite` computed `develop...HEAD` (base `f44aa9a8c86140bf23b723abd1a2367ae48ea624`, head `cd86fc2329dd19b2edf4eab95f87982b75ad978c`): clean, no Critical or Important findings. Full artifact read: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@439570fb/review-paths/e154c94b-01-findings.md`.
- Omitted: unrelated broad command fixture repairs per parent scope direction; no affected verification omitted. No push or merge performed; the assigned worktree remains checked out.

## Verification

Run from `agents-plugin-tool/` on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` (all four checks must pass after final edits; do not use raw `time.Sleep` in tests):

```bash
# 1. Targeted unit & integration tests (wsmailbox + cmd/ws-mcp)
D:/sys_lock.sh remote w5090 parallel-run wsmailbox-cap 10 --sync '<worktree>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsmailbox/... ./cmd/ws-mcp/...'

# 2. Race detector gate on wsmailbox (including concurrent UpdateActiveSessions + rotate)
D:/sys_lock.sh remote w5090 parallel-run wsmailbox-race 10 --sync '<worktree>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsmailbox/...'

# 3. AST timer debt ratchet (ai-docs/manuals/testing.md)
D:/sys_lock.sh remote w5090 parallel-run wsmailbox-ratchet 5 --sync '<worktree>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -run "^TestTestwaitRatchet$" ./internal/wstestutil/...'

# 4. Windows cross-compilation vet across touched packages
D:/sys_lock.sh remote w5090 parallel-run wsmailbox-vet 5 --sync '<worktree>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsmailbox/... ./cmd/ws-mcp/... ./internal/wsdashboard/...'
```
