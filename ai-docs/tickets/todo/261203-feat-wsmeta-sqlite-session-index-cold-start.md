---
title: "wsmeta SQLite 경량 session_index 도입으로 데몬 콜드 스타트 파일 스캔 제거"
blocked-by:
  - 261203-feat-daemon-startup-observability-and-quick-wins
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
related:
  - 261203-feat-daemon-startup-observability-and-quick-wins
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
---

# Lightweight `wsmeta` SQLite `session_index` to Eliminate Cold-Start Session Directory Enumeration

## Context

On the owner's Windows/AhnLab V3 machine, `dashboard/sessions/` contains **2,925 directories** (and `<cache>/sessions/` 5,358). Because `wsmeta` SQLite currently stores agent records/labels/memos but does **not** store per-session registrations, hidden/visibility flags, or live-store fingerprints, every daemon restart runs a cold `Index.Refresh` (`wsdashboard/index.go:291,683`, `agent_sessions.go:628-693`) performing ~8 file operations per session (~23,000+ fs ops total), taking an estimated **~77 seconds** (~37 sessions/sec) before finishing initial load.

As retention scales to 180 days (`261203-feat-session-retention-180d-bottlenecks-and-bin-gc`), cold-start directory scanning scales linearly O(N) into multi-minute stalls unless session index metadata is stored in SQLite.

## Decisions

- **(43)=b:** Keep this ticket in `todo/` until `261203-feat-daemon-startup-observability-and-quick-wins` lands phase-timing measurements and `261203-feat-session-retention-180d-bottlenecks-and-bin-gc` settles the retired-session freeze model, then promote to `ready/`.
- **Compatibility tier: T0.** Additive SQLite table in `wsmeta` (`session_index`), lazily reconciled against disk on version/schema boot without breaking existing per-session files.

## Constraints

- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before promotion and implementation.
- Cold start for N ended/retired sessions MUST require **O(1) file-system operations** (single SQLite `SELECT` from `wsmeta`, zero `ReadDir(sessions)` / per-session `Stat` on ended rows).
- Reconcile live/active sessions incrementally via in-memory events or lazy verification, and prune expired rows in lockstep with daily/hourly retention GC (`dashboard.session_retention_days`).

## Phases

### Phase 1: Add `session_index` Table in `wsmeta` & Write-Through Updates

**Goal:** Persist per-session index fields (`session_id`, `registration_json`, `hidden`, `ended_at`, `live_clock_fingerprint`, `updated_at`) in `wsmeta` SQLite whenever sessions register, update, hide, end, or prune.

**Changes:**
- Add `session_index` schema migration and batch load into `wsmeta.Snapshot` (`internal/wsmeta/`).
- Update session registration, visibility, close/retire, and prune paths in `internal/wsdashboard/` to write through to `session_index` in memory + SQLite.
- Provide a one-time backfill/import for existing `dashboard/sessions/` directories when `session_index` is empty (preserving T0 compatibility).

**Verification:**
- Unit tests verifying write-through parity, crash/restart recovery, and one-time backfill.

### Phase 2: Cold-Start Load from SQLite & Daily/Hourly Retention GC Alignment

**Goal:** Eliminate per-session disk scanning on daemon startup so loading 2,925+ (or 180-day) sessions completes in <1s.

**Changes:**
- Hydrate `wsdashboard.Index` on startup directly from `wsmeta`'s `session_index` snapshot: ended/retired rows are loaded frozen with zero disk `Stat`/`ReadDir`; only active/non-ended sessions are verified asynchronously against live stores.
- Wire daily/hourly retention GC to delete expired rows from `session_index` atomically alongside `removeSessionDir`.
- Add `wsstate.CountFileIO` startup benchmark/regression test proving O(1) disk ops across thousands of retired sessions on cold daemon start.

**Verification:**
- Targeted `go test -race ./internal/wsmeta/... ./internal/wsdashboard/...` on w5090 + real startup phase-timing comparison against Ticket 1 baseline.
