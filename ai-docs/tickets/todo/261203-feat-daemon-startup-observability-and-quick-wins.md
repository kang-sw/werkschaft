---
title: "데몬 시작 지연 계측(타임스탬프·페이즈 로깅) 및 중복 스캔·WAL 체크포인트 즉시 해소"
related:
  - 261203-feat-wsmeta-sqlite-session-index-cold-start
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
---

# Daemon Startup Observability & Immediate Redundant-Scan / WAL Checkpoint Fixes

## Context

Empirical inspection of a live daemon restart (`pid 19568` on Windows with AhnLab V3) and Go startup critical-path analysis revealed two severe latency barriers:

1. **Pre-endpoint barrier (+47s before `endpoint.json` / `/health`):**
   - `restoreRetiredPiHistory` + `archiveRetiredPiHistory` (`runner_startup.go:143,214`, `pi_history_archive.go:31,76`) runs 8–12 serial `Lstat`/byte-compare/ring-list ops per retired Pi session (~609 sessions = ~6,000+ fs ops) on every restart, even for already-archived Pi sessions.
   - `Holders.Scan` blocks `<-r.rejoined` (`runner_startup.go:117,325-332`, serial core holder discovery + dial/handshake up to 30s), AND `Hub.Run` + `Legacy.Run` immediately re-scan holders a 2nd and 3rd time right after `Serve`.
   - `StageExecutable` + `dashboard.go` hashes the ~80 MB binary 3 times and copies/renames under AV interception.
   - `metadata.sqlite-wal` (**169.8 MB**) and `conv-index.sqlite-wal` (**665.4 MB**) sit uncheckpointed (**835 MB total**), forcing heavy WAL index/replay I/O on every daemon open.
2. **Post-listen session-load storm (~77s estimated, blocking `execReady`/`userCmdsReady`):**
   - `dashboard.go:437` executes a synchronous `daemon.Index().Refresh()` concurrently with `d.poll`'s immediate `Index.Refresh()` (`daemon_runtime.go:193`), listing the 2,925-entry `dashboard/sessions/` registry twice.
3. **Zero observability:** `dashboard.log` (`dashboard_log.go:25`) emits no per-line timestamps and no per-phase startup duration or file-I/O counts.

## Decisions

- **(43)=b:** Split daemon startup optimization into 2 tickets:
  - **This ticket (Ticket 1, promoted to `ready/` first):** Add startup observability (`dashboard.log` timestamps + per-phase ms and `wsstate.CountFileIO` metrics) AND eliminate immediate redundant scans, serial Pi re-verification, duplicate holder scans, duplicate binary hashing, and 835 MB uncheckpointed SQLite WAL bloat.
  - **Follow-up ticket (`261203-feat-wsmeta-sqlite-session-index-cold-start`, stays in `todo/`):** Once Ticket 1's phase timings provide exact per-phase Windows/V3 measurements, introduce a lightweight `wsmeta` SQLite `session_index` table aligned with `261203-feat-session-retention-180d-bottlenecks-and-bin-gc` so cold start skips scanning 2,925+ session directories entirely.
- **Compatibility tier: T0.** Log format additions, redundant-scan removal, and standard SQLite WAL checkpointing (`PASSIVE`/`TRUNCATE`) preserve all existing on-disk formats and protocols.

## Constraints

- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before editing under `agents-plugin-tool/internal/`.
- Never break live holder reattachment (`holders: attached`, worker MCP rejoin) or Pi archive safety; only skip genuinely redundant re-verification/re-scans.
- Ensure SQLite WAL checkpointing uses non-blocking `PASSIVE` periodically and `TRUNCATE` only during clean shutdown (`BeforeUnlock` / close path) so interactive paths never stall on checkpoint locks (`performance.md`).
- Follow w5090 verification policy: targeted `go test -race` on changed packages on w5090.

## Phases

### Phase 1: Startup Timestamps, Phase-Timing & File-IO Observability in `dashboard.log`

**Goal:** Make every daemon startup phase measurable in milliseconds and file-I/O count on real machines.

**Changes:**
- Prefix `dashboard.log` lines (`wsdashboard/dashboard_log.go:25`) with compact RFC3339/millisecond timestamps (preserving the 8 MiB rotation behavior).
- Emit structured per-phase startup timing + `wsstate.CountFileIO` summary lines across `StartDaemon` (`daemon_start.go`) and `dashboardCommand` (`cmd/ws-mcp/dashboard.go`), covering: `wsmeta.Open/Cutover/Load`, `openAudit`, `openConvIndex`, `openExtensions`, `restoreRetiredPiHistory`, `startWithServing` per-record loop, `Holders.Scan`/`rejoined`, `writeEndpoint`, `OpenPersistent`, and initial `Index.Refresh`.

**Verification:**
- Unit tests verifying timestamp formatting, rotation preservation, and phase-timing summary emission.

### Phase 2: Eliminate Redundant Startup Scans & Pi Archive Serial Re-Verification

**Goal:** Cut thousands of redundant startup file operations and duplicate scans without changing external behavior.

**Changes:**
- **Eliminate duplicate initial `Index.Refresh`:** Remove the redundant synchronous `daemon.Index().Refresh()` at `cmd/ws-mcp/dashboard.go:437` (or coordinate with `d.poll` at `daemon_runtime.go:193` via a single deduplicated pass) so `dashboard/sessions/` is not listed twice concurrently on startup and `execReady`/`userCmdsReady` are not blocked unnecessarily.
- **Skip already-archived immutable Pi sessions:** In `runner_startup.go:143,214` / `pi_history_archive.go:31-76`, track archived state/fingerprint in `wsmeta` (or skip full `Lstat` + byte-compare + dual ring listing when a retired Pi record is already marked archived and unchanged), avoiding ~6,000+ serial fs ops across 609 Pi records on every restart.
- **Deduplicate holder scans:** Consolidate the 2–3× holder scans across `Holders.Scan` (`runner_startup.go:325`), `Hub.Run` (`hub.go:135`), and `Legacy.Run` so startup scans holders once and reuses the discovery result; evaluate parallelizing core holder attach dials within `scanCore` (or bounding dead-holder timeout) so the `<-r.rejoined` barrier does not stall serially.
- **Deduplicate binary SHA-256 hashing:** Avoid computing full SHA-256 of the ~80 MB executable three separate times across `serveDashboard`, `StageExecutable`, and `dashboardCommand` (pass/reuse the computed hash or stat-keyed cache).

**Verification:**
- Unit tests with `wsstate.CountFileIO` verifying single `Index.Refresh`, skipped re-archive for already-archived Pi records, single startup holder scan, and deduplicated binary hashing.

### Phase 3: Bounded SQLite WAL Checkpointing (`metadata.sqlite` & `conv-index.sqlite`)

**Goal:** Prevent `metadata.sqlite-wal` (170 MB) and `conv-index.sqlite-wal` (665 MB) from growing unbounded across restarts.

**Changes:**
- Audit `wsmeta` (`metadata.sqlite`) and `wsconvidx` (`conv-index.sqlite`) connection PRAGMAs (`journal_mode=WAL`, `wal_autocheckpoint`, `journal_size_limit`) and reader lifecycle (long-lived open read transactions can pin WAL checkpoints indefinitely).
- Add bounded periodic `PRAGMA wal_checkpoint(PASSIVE)` (off interactive paths) and a clean-shutdown `PRAGMA wal_checkpoint(TRUNCATE)` during daemon shutdown (`BeforeUnlock` / `Close`), with `journal_size_limit` configured so WAL files stay compact on disk.
- Add unit tests verifying WAL truncation on clean close and bounded WAL growth under repeated writes.

**Verification:**
- Targeted `go test -race ./internal/wsdashboard/... ./internal/wsagent/... ./internal/wsmeta/... ./internal/wsconvidx/... ./cmd/ws-mcp/...` on w5090.
