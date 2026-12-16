---
title: "CI 소크 Run 2: wsext·자매 SQLite 스토어 시작 데드라인 드라이버 차폐 및 T0 회귀 테스트"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: sibling CI soak ticket
---

# CI Soak Run 2: Shield SQLite Startup and Runtime Driver Calls in `wsext` and Sister Stores

## Background

CI Soak Run 2 (`https://github.com/kang-sw/werkschaft/actions/runs/49694098814` at `988f50ac5a8c86fd51b0934297e0ecf180bcc430`) failed Windows shard `mcp-2` on `TestExtChatReadsRevocationDuringAdapterRPC` (`batch-mcp-2.log:630-660`) with `wsext.OpenCache` failing at `load cursors: context deadline exceeded` (subtest durations 4.82 s and 4.43 s on a stalling Windows runner).

Adversarial root-cause audit established:

1. **Elapsed wall-clock deadline, not lock contention:** `agents-plugin-tool/internal/wsext/cache.go:181` creates a single 2-second cancellable context covering startup PRAGMAs (`:192`), schema migration (`:266-300`), and `loadCursors` (`:302-303`), passing that cancellable context directly to the SQLite driver (`loadCursors` has no busy-retry wrapper). The error lacked the `(last: ...)` retry-exhaustion suffix (`cache.go:1373`), proving the 2-second wall clock expired during slow disk/schema-commit I/O rather than lock contention.
2. **Production impact:** An `OpenCache` failure disables `ext-cache` for the lifetime of the daemon until restart (`extension_host.go:118-126,132-134`).
3. **Systemic sister-store exposure & modernc sqlite v1.30.2 cancel leak:** Two sister stores already fixed this exact defect class — `internal/wsconvidx/store.go:36-38,131-142,320` (commit `01b050af80`, which also documented that cancelling a context mid-query in `modernc.org/sqlite` v1.30.2 leaves the statement handle open and prevents Windows file deletion after `Close`) and `internal/wsmeta/store.go:45-46,155-176,1052-1093` (commit `26c0c03a5c`, adding 30 s startup headroom plus `context.WithoutCancel` driver shielding). Three remaining SQLite stores with startup deadlines are still exposed:
   - `agents-plugin-tool/internal/wsext/cache.go:181-303` (2 s unshielded startup context) plus 23 runtime DB call sites passing caller contexts directly (`cache.go:541-1112`, `projection.go:80`).
   - `agents-plugin-tool/internal/wsdashboard/companion_episodes.go:21-28,195-245,756-780` (2 s unshielded startup context, identical defect shape).
   - `agents-plugin-tool/internal/wswhiteboard/board_db.go:25-34,590-640` and `board_db_lifecycle.go:95-121` (10 s deadline raised as a workaround in `cc8284c420`, still unshielded against driver cancellation).

## Decisions

- **(5103) Fix all three exposed stores (`wsext`, `companion_episodes`, `board_db`) via a small additive `internal/wssqlite` helper and include in `v0.55.10`** (Owner confirmed option `a`):
  - Add a small shared `context.WithoutCancel` / busy-retry helper in `agents-plugin-tool/internal/wssqlite/` (which currently exports only `FileURI` at `uri.go:9-17`) and adopt it across all three exposed stores:
    1. `agents-plugin-tool/internal/wsext/cache.go` (startup sequence `:181-303` + all 23 runtime DB call sites `:541-1112` and `projection.go:80`).
    2. `agents-plugin-tool/internal/wsdashboard/companion_episodes.go` (`:21-28,195-245,756-780`).
    3. `agents-plugin-tool/internal/wswhiteboard/board_db.go` (`:25-34,590-640`) and `board_db_lifecycle.go` (`:95-121`).
  - Leave already-fixed `internal/wsmeta` and `internal/wsconvidx` untouched to minimize pre-`v0.55.10` blast radius.
  - Rejected: migrating already-fixed `wsmeta` and `wsconvidx` in the same pre-`v0.55.10` change (unnecessary churn right before release); fixing only `wsext/cache.go` (leaves identical latent Windows open/cancel-leak defects in `companion_episodes` and `board_db`).
- **(5104) Compatibility Tier T0 and deferred daemon-lifetime cache retry** (Owner confirmed):
  - Pure T0 change with zero SQLite schema, wire, or on-disk format changes.
  - Changing `extension_host.go:118-126` to lazily retry `ext-cache` open later instead of disabling on startup error is a behavioral change deferred as a separate follow-up.
- **(5105) Startup retry-vs-headroom split, runtime `ctx.Err()` pre-check, and deterministic cross-OS regression tests** (Owner confirmed):
  - Follow `wsmeta` (`store.go:155-176,1052-1093`) and `wsconvidx` (`01b050af80`) over merely raising `wsext`'s 2 s timeout to 10 s: run SQLite driver operations under `context.WithoutCancel` so statements cannot abort mid-query and leak Windows file locks, limit the 2 s bound strictly to `SQLITE_BUSY`/`SQLITE_LOCKED` contention retries while giving startup operations `wsmeta`-aligned headroom (30 s), and keep fast-fail `ctx.Err()` checks before entering driver calls on runtime paths.
  - Verify deterministically across all OSes via a ported `TestStoreCancelledContextNeverReachesDriver` plus a post-PRAGMA expired-deadline test hook (zero `time.Sleep`, per `ai-docs/manuals/testing.md`).

## Constraints

- **Compatibility Tier:** T0 — zero SQLite schema, wire, or stored-format changes.
- **Prior Art / Reference Design:** `agents-plugin-tool/internal/wsmeta/store.go:45-46,155-176,1052-1093` (`26c0c03a5c`) and `agents-plugin-tool/internal/wsconvidx/store.go:36-38,131-142,320` (`01b050af80`).
- **Go module compatibility:** Go 1.23.0 compatible (do not use Go 1.24+ APIs such as `t.Context()`).
- **Unified test-wait criteria (`ai-docs/manuals/testing.md`):** Regression tests MUST be deterministic with already-expired contexts or test hooks (no `time.Sleep`, no new `TestTestwaitRatchet` baseline rows).
- **Out of scope:** Do not modify `internal/wsmeta`, `internal/wsconvidx`, or lazy post-startup retry of `ext-cache` initialization in `extension_host.go:118-126`.
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`

## Phases

### Phase 1: Shield SQLite startup and runtime driver calls and add deterministic regression tests

- **Shared additive helper (`internal/wssqlite`):**
  - Add a clean, well-tested helper in `agents-plugin-tool/internal/wssqlite/` providing `context.WithoutCancel` driver-call shielding with caller `ctx.Err()` pre-entry checks and bounded `SQLITE_BUSY`/`SQLITE_LOCKED` retry semantics matching `wsmeta`/`wsconvidx`.
- **Store hardening (`wsext`, `companion_episodes`, `board_db`):**
  - Refactor `agents-plugin-tool/internal/wsext/cache.go` (`OpenCache` PRAGMAs, schema migration, `loadCursors`, checkpoint) and all 23 runtime DB call sites (`cache.go:541-1112`, `projection.go:80`) to check `ctx.Err()` before driver entry, run driver statements under `context.WithoutCancel`, keep the 2 s bound strictly on `SQLITE_BUSY`/`SQLITE_LOCKED` retries, and use 30 s startup headroom (`wsmeta` parity).
  - Apply the same `context.WithoutCancel` driver shielding, retry-only busy bound, and startup headroom to `agents-plugin-tool/internal/wsdashboard/companion_episodes.go` (`:21-28,195-245,756-780`) and `agents-plugin-tool/internal/wswhiteboard/board_db.go` (`:25-34,590-640`) / `board_db_lifecycle.go` (`:95-121`).
- **Deterministic cross-OS regression tests (zero sleeps):**
  - Add unit tests for the new `internal/wssqlite` helper.
  - Port `TestStoreCancelledContextNeverReachesDriver` coverage to `wsext` (and cover `companion_episodes` / `board_db` startup shielding).
  - Add a post-PRAGMA expired-deadline startup hook test in `wsext` proving `OpenCache` survives startup deadline expiration after PRAGMAs and completes checkpoint, `Close`, and file/directory removal cleanly (this test reproduces `load cursors: context deadline exceeded` on unpatched code across all OSes).
- **Verification boundary:**
  - `go test -race ./internal/wssqlite ./internal/wsext ./internal/wsdashboard ./internal/wswhiteboard` passes.
  - `go test -race -run TestExtChatReadsRevocationDuringAdapterRPC ./internal/mcp` passes.
  - `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baseline rows.
