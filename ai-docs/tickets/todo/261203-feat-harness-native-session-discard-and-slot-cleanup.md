---
title: "하네스 공통 Discard 인터페이스 도입 및 슬롯 네이티브 트랜스크립트 정리"
related:
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
---

# Common Harness `Discard` Interface & Managed Slot Native Transcript Cleanup

## Context

Empirical inspection of `C:\Users\user\.cache\ws@kang-sw-devenv\dashboard\slots\` revealed **5.66 GB** of unmanaged native harness transcripts across just 3.2 days:
- `slots/agy/agy-728e4078`: **4.95 GB (~1.5 GB/day)** across **643 conversations** stored 4–5× redundantly as `conversations/<id>.db` (+ `-wal`, `-shm`: 3.22 GB) and `brain/<id>/` (1.66 GB, 42,488 files).
- `slots/claude/` (2 slots): **713 MB** across 973 files, further inflated because cross-slot migration (`claude_slots.go:62-115`, `codex_slots.go:75-133`) copies transcripts without removing the source copy.

Code inspection confirmed that **nothing in the worker or lead lifecycle ever deletes native transcripts inside managed account slots** (`pruneAgyGeminiDir` in `agy_state_dir.go` runs only on ephemeral slots via `ephemeral_pool.go:830` and does not even recognize AGY's `conversations/` directory). When a worker closes or expires, its ws record disappears and its native files remain orphaned on disk permanently. Meanwhile, closed children can never be reopened (`handoff.go:296-302`), and closed leads already have automatic revival from ws ring + compaction summary (`recoverMissingNativeSession` → `queueNativeRecoveryRestore` in `native_session_recovery.go:45-93`).

## Decisions

- **(38)=a & (39)=b:** Separate ticket for the common harness `Discard` interface and managed-slot cleanup:
  - **Children (`Lead == false`):** Invoke `Discard` **immediately** on close (`closeCascade`/`closeOne`) and expiry (`closeConversationExpiry`), before any record erasure drops `SessionID`/`AccountSlotID`.
  - **Leads (`Lead == true`):** Apply a **24-hour grace window** after `ClosedAt` before invoking `Discard` (accidental close → quick reopen within 24h keeps native context; closed leads >24h in `pending_deletion` have native transcripts discarded, and later reopen revives via ws ring + compaction summary).
  - **Existing bloat backfill:** Include an idempotent sweep for already-closed records past grace AND safely prune unreferenced orphan native conversations in managed slots past a safety grace window so existing multi-GB AGY/Claude/Codex bloat is reclaimed.
- **Compatibility tier: T0.** `NativeDiscardedAt` / `native_discarded` is an additive optional JSON/SQLite field ignored by older binaries; older binaries encountering a discarded native session already fall back via `recoverMissingNativeSession`.

## Constraints

- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before editing under `agents-plugin-tool/internal/`.
- Windows AhnLab V3 discipline: record an idempotent `native_discarded` timestamp/flag so each discarded session is processed **at most once** (zero repeated directory scans or stats on already-discarded sessions).
- Never delete files belonging to any active, waiting/parked, or within-24h-grace closed session. Exact `SessionID` matching only (and safe symlink/path containment checks inside managed slot directories).
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

## Phases

### Phase 1: Optional `nativeSessionDiscarder` Interface & Idempotent `Record` Marker

**Goal:** Expose a clean optional harness capability interface following `wsagent/backend_policy.go` conventions and track discard state idempotently on `Record`.

**Changes:**
- Define optional interface `nativeSessionDiscarder` (e.g. `DiscardNativeSession(ctx context.Context, spec DiscardSpec) error`) in `agents-plugin-tool/internal/wsagent/backend_policy.go` (alongside `ephemeralStatePruner` and `accountSlotContinuity`).
- Add additive `NativeDiscardedAt` (`json:"native_discarded_at,omitempty"`) to `Record` (`wsagent/record.go`) and persist through durable record / `wsmeta` SQLite updates so discarded sessions are skipped in O(1) on subsequent sweeps.
- On `Runner.reopen` (`wsagent/handoff.go`), when `rec.NativeDiscardedAt != nil`, clear `SessionID` and route directly to `queueNativeRecoveryRestore` (`native_session_recovery.go`) without paying for a failed native resume round-trip.

**Verification:**
- Unit tests for `Record` JSON/SQLite round-trip and direct ring-recovery fast-path on reopen after discard.

### Phase 2: Per-Harness `DiscardNativeSession` Implementations & Cross-Slot Copy Cleanup

**Goal:** Safely delete exact per-session native files for AGY, Claude, and Codex (and clean up source duplicates on cross-slot migration).

**Changes:**
- **AGY (`wsagent/agy.go`, `agy_state_dir.go`):**
  - Teach AGY state path resolution about `<geminiDir>/antigravity-cli/conversations/<SessionID>.db` (plus `-wal` and `-shm` siblings) in addition to `<geminiDir>/antigravity-cli/brain/<SessionID>/` and `<geminiDir>/brain/<SessionID>/`.
  - Implement `DiscardNativeSession` to validate `SessionID` (non-empty, safe path segment) and remove exact matching `conversations/<id>.db*` and `brain/<id>/` under the managed/record AGY slot.
- **Claude (`wsagent/claude.go`, `claude_slots.go`):**
  - Implement `DiscardNativeSession` to locate and delete exact `<SessionID>.jsonl` under `projects/**/` across the record's slot (and all managed Claude slots if previously migrated).
  - After successful `migrateSlotSession` copy (`claude_slots.go:62-115`), remove the source slot's stale copy so slot switches stop duplicating transcripts.
- **Codex (`wsagent/codex.go`, `codex_slots.go`):**
  - Implement `DiscardNativeSession` to locate and delete exact `*-<SessionID>.jsonl` under `sessions/**/` across managed Codex slots.
  - Remove the source copy after successful `migrateSlotSession` (`codex_slots.go:75-133`).
- **Pi & Werk:** Pi keeps existing ws-dir / `retired-pi-history` handling (no-op for managed-slot `Discard`); Werk no-op (no native store).

**Verification:**
- Unit tests with temp managed-slot fixtures for AGY (`conversations/*.db` + `-wal`/`-shm` + `brain/<id>/`), Claude, and Codex verifying exact deletion, sibling preservation, and cross-slot source cleanup.

### Phase 3: Lifecycle Wiring (Immediate Child / 24h Lead Grace) & Orphan Backfill Sweep

**Goal:** Wire automatic discard into child close/expiry, 24h-grace lead sweep, and safe orphan cleanup for existing accumulated slot files.

**Changes:**
- **Immediate child discard:** Invoke `Discard` for `Lead == false` in `closeCascade`/`closeOne` (`wsagent/runner_operations.go`) and `closeConversationExpiry` (`wsagent/agent_delivery.go`, before `deleteSessionRecord` if called), marking `NativeDiscardedAt` on success or not-found.
- **24-hour lead grace sweep:** In the periodic/hourly runner or cache GC sweep, find closed leads (`Lead == true`, `ClosedAt != nil`, `NativeDiscardedAt == nil`, `time.Since(*ClosedAt) >= 24*time.Hour`), invoke `Discard`, and stamp `NativeDiscardedAt`.
- **Safe orphan backfill sweep:** During periodic cache GC (with live/waiting/grace `SessionID` allowlist built from `Runner` + `wsmeta` — fail-closed if the live set is unavailable), remove unreferenced AGY `conversations/<id>.db*` + `brain/<id>/` and Claude/Codex transcripts in managed slots whose mtime is older than a safety grace window (e.g., 24h), reclaiming pre-existing multi-GB orphaned files safely.

**Verification:**
- Unit tests verifying:
  - Child close/expiry discards immediately.
  - Lead closed <24h is preserved (native resume intact); lead closed >=24h is discarded once and never re-scanned; reopening it recovers via `queueNativeRecoveryRestore`.
  - Orphan sweep fails closed when live session set is empty/unknown, protects active/waiting/grace sessions, and removes >24h unreferenced AGY/Claude/Codex leftovers.
- Targeted `go test -race ./internal/wsagent/... ./internal/wsdashboard/...` on w5090.
