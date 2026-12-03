---
title: "180일 세션 보존 런타임 병목 해소 및 bin/ GC 버그 수정"
related:
  - 261203-feat-harness-native-session-discard-and-slot-cleanup
---

# 180-Day Session Retention Runtime Bottlenecks & `bin/` GC Fix

## Context

Empirical inspection of `C:\Users\user\.cache\ws@kang-sw-devenv\dashboard\` (~11 GB total) showed that `dashboard/sessions/` is only 623 MB (<6% of cache; compressing it yields ~260–290 MB at high Windows/AhnLab V3 syscall cost), whereas scaling `dashboard.session_retention_days` toward 180 days hits three real runtime and disk bottlenecks:

1. **5-minute polling V3 amplification:** `Index.Refresh` / `ReadSessionSweep` (`wsdashboard/index.go:15-21,68-73`) invokes `readLiveStoresClock` (`wsdashboard/agent_sessions.go:633-672`) and unpinned ring `stat` loops (`ring_store.go:1114-1138`) across registered sessions. Under 180-day retention, tens of thousands of retired/ended sessions would trigger continuous V3 file scans unless frozen.
2. **Expired children deleted instead of retired + unbounded `r.closed` RAM:** `closeConversationExpiry` calls `forget` → `deleteSessionRecord` (`wsagent/agent_delivery.go:253-256,757-777`), which immediately runs `os.RemoveAll(sessionDir)` and deletes the durable record & SQLite meta instead of retaining closed child history up to `dashboard.session_retention_days`. Meanwhile, closed records kept in `r.closed` (`wsagent/runner_park.go`, `runner_startup.go:124`) stay resident in RAM without eviction.
3. **`dashboard/bin/` GC bug (2.63 GB / 65 staged `.exe` builds):** In `wsdashboard/cache_gc.go:320`, `keepIt := age < grace || age <= maxAge || (fresh && rank < keep) || pinned` preserves *every* build younger than `BinMaxAge` (7d), defeating `BinKeep=5` during active dev/release weeks. Additionally, a corrupt `running-executable.json` causes `stagedPins` (`cache_gc.go:267-269,408-410`) to fail closed and silently return 0 with no daemon log warning.

## Decisions

- **(37)=b:** Do NOT compress `dashboard/sessions/`; prioritize resolving 180-day retention runtime bottlenecks (5-min polling V3 cost, child retirement + RAM bounds) over low-ROI compression.
- **(38)=a:** Bundle 180-day retention runtime bottlenecks + `bin/` GC bug fix into this ticket, separate from the harness `Discard` ticket (`261203-feat-harness-native-session-discard-and-slot-cleanup`, per **(39)=b**).
- **Compatibility tier: T0.** No wire protocol, MCP schema, or breaking on-disk format change; older binaries continue reading existing session directories and staged binaries cleanly.

## Constraints

- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before editing under `agents-plugin-tool/internal/`.
- Windows AhnLab V3 discipline (`performance.md`): interactive paths and periodic polls must avoid O(N) file stats on inactive/ended sessions; measure file-op reduction with `wsstate.CountFileIO` in unit tests.
- Keep `wsagent` child expiration compatible with `261203-feat-harness-native-session-discard-and-slot-cleanup` (which hooks native transcript `Discard` at close/expiry).
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

## Phases

### Phase 1: Freeze Retired & Ended Sessions Out of Periodic `readLiveStoresClock` Polls

**Goal:** Eliminate recurring 5-minute disk stats (`readLiveStoresClock`, `RingFingerprint`, `inbox/` reads) for ended / closed / pending-deletion sessions.

**Changes:**
- Trace `Index.Refresh` / `ReadSessionSweep` (`wsdashboard/index.go`) and `agent_sessions.go:633-672` to ensure that once a session has `EndedAt` set (closed or `pending_deletion`) and its final state has been applied once, subsequent 5-minute backstop polls return the frozen cached `SessionData` with zero file-system calls (unless explicitly invalidated by a reopen/state-change event).
- Add a `wsstate.CountFileIO` regression test proving steady-state poll file ops for N ended sessions is O(1) (0 per-session stats after initial freeze).

**Verification:**
- Targeted `go test ./internal/wsdashboard/...` on w5090 with file-I/O assertions.

### Phase 2: Retire Expired Children for Retention & Bound `r.closed` Memory

**Goal:** Preserve expired child history up to `dashboard.session_retention_days` (supporting 180-day retention) without leaking `r.closed` RAM over months.

**Changes:**
- Update `closeConversationExpiry` (`wsagent/agent_delivery.go:253-256`, `runner_operations.go:660-688`) to retire expired children (stamp `ClosedAt`, close process/ring handle, leave session dir + SQLite meta intact for `dashboard.session_retention_days` pruning) rather than immediately invoking `forget` → `deleteSessionRecord` (`os.RemoveAll`).
- Audit `r.closed` and `hydrateClosedRows` (`wsagent/runner_startup.go:124`) to bound in-memory retention of retired records (evict cold closed records from `r.closed` after expiry/grace and reload lazily from SQLite/disk only if queried or reopened for leads), ensuring memory scales with active/recent sessions rather than 180-day total closed count.
- Verify hourly registry pruning (`wsdashboard/registry.go:470-514`, `meta_routes.go:326-380`) cleanly reaps retired children once past `dashboard.session_retention_days`.

**Verification:**
- Targeted `go test ./internal/wsagent/... ./internal/wsdashboard/...` on w5090 covering child expiry retention, `r.closed` eviction/bound, and retention-based pruning.

### Phase 3: Fix `dashboard/bin/` GC Retention Rule & Fail-Closed Logging

**Goal:** Stop `dashboard/bin/` from accumulating dozens of ~80 MB staged binaries within 7 days and make fail-closed pin errors visible.

**Changes:**
- Fix `pruneStagedExecutables` (`wsdashboard/cache_gc.go:320`): enforce `BinKeep` inside the `BinMaxAge` window (`keepIt := age < cfg.grace() || (fresh && rank < keep) || pins.has(b.path, b.sum)`) while always honoring pinned executables and the 24h grace window; optionally enforce a `BinMaxBytes` ceiling across unpinned non-grace builds if helpful.
- Surface fail-closed pin failures (`stagedPins` returning `!ok` at `cache_gc.go:267-269,408-410`) with a clear daemon log line from `runCacheGC` (`cache_gc.go:460`) so a corrupt `running-executable.json` never silently disables bin GC.
- Update and expand `wsdashboard/cache_gc_test.go` to cover >`BinKeep` builds younger than `BinMaxAge`, grace/pin protection, and fail-closed warning logging.

**Verification:**
- Targeted `go test -race ./internal/wsdashboard/... ./internal/wsagent/...` on w5090.
