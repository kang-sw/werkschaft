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

## Open Decision Queue

Last ID: (5105)

- (5103) [open] [policy] Scope of sister-store hardening and `internal/wssqlite` shared helper before `v0.55.10`
  Context: `agents-plugin-tool/internal/wssqlite/` currently exports only `FileURI` (`uri.go:9-17`), while five SQLite stores maintain separate busy-retry/driver-shielding loops (`wsmeta` and `wsconvidx` already fixed; `wsext`, `companion_episodes`, and `board_db` still unshielded).
  - a: (Recommended) Fix all three exposed stores (`wsext/cache.go` + 23 runtime sites & `projection.go:80`; `wsdashboard/companion_episodes.go`; `wswhiteboard/board_db.go`) using a small additive `context.WithoutCancel` / busy-retry helper in `internal/wssqlite`, leaving already-fixed `wsmeta` and `wsconvidx` untouched to minimize pre-`v0.55.10` blast radius, and include this fix in `v0.55.10`.
  - b: Extract the shared helper in `internal/wssqlite` and also migrate `wsmeta` and `wsconvidx` onto it in the same ticket before `v0.55.10`.
  - c: Fix only `wsext/cache.go` (observed CI failure) before `v0.55.10`, deferring `companion_episodes.go` and `board_db.go` to post-`v0.55.10`.
  Recommended: a - closes the entire observed and latent defect class (including Windows `Close`/remove lock leaks) with zero churn to already-fixed stores.
- (5104) [open] [announced] Compatibility Tier T0 and deferred daemon-lifetime cache retry
  Cited: `AGENTS.md` `### Compatibility Tiers`, `ai-docs/manuals/release-compatibility.md`, `extension_host.go:118-126`. Pure T0 change with zero SQLite schema, wire, or on-disk format changes; changing `extension_host.go:118-126` to lazily retry `ext-cache` open later instead of disabling on startup error is a behavioral change deferred as a separate follow-up.
- (5105) [open] [technical] Startup retry-vs-headroom split, runtime `ctx.Err()` pre-check, and deterministic cross-OS regression tests
  Follow `wsmeta` (`store.go:155-176,1052-1093`) and `wsconvidx` (`01b050af80`) over simply increasing `wsext`'s 2 s timeout to 10 s (as `cc8284c420` did in `board_db.go`): run SQLite driver operations under `context.WithoutCancel` so statements cannot abort mid-query and leak Windows file locks, limit the 2 s bound strictly to `SQLITE_BUSY`/`SQLITE_LOCKED` contention retries while giving startup operations `wsmeta`-aligned headroom (30 s), keep fast-fail `ctx.Err()` checks before entering driver calls on runtime paths, and verify deterministically across all OSes via a ported `TestStoreCancelledContextNeverReachesDriver` plus a post-PRAGMA expired-deadline test hook (zero `time.Sleep`, per `ai-docs/manuals/testing.md`).

## Constraints

- **Compatibility Tier:** T0 — zero SQLite schema, wire, or stored-format changes.
- **Prior Art / Reference Design:** `agents-plugin-tool/internal/wsmeta/store.go:45-46,155-176,1052-1093` (`26c0c03a5c`) and `agents-plugin-tool/internal/wsconvidx/store.go:36-38,131-142,320` (`01b050af80`).
- **Go module compatibility:** Go 1.23.0 compatible (do not use Go 1.24+ APIs such as `t.Context()`).
- **Unified test-wait criteria (`ai-docs/manuals/testing.md`):** Regression tests MUST be deterministic with already-expired contexts or test hooks (no `time.Sleep`, no new `TestTestwaitRatchet` baseline rows).
- **Out of scope:** Lazy post-startup retry of `ext-cache` initialization in `extension_host.go:118-126`.
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`

## Phases

### Phase 1: Shield SQLite startup and runtime driver calls and add deterministic regression tests

Implement the settled options from `(5103)`, `(5104)`, and `(5105)` once confirmed:

- Apply `context.WithoutCancel` driver shielding, retry-only lock deadline bounding, startup headroom, and runtime `ctx.Err()` entry checks across the settled target store set (`(5103)`).
- Add deterministic cross-OS regression tests (`TestStoreCancelledContextNeverReachesDriver` equivalent and post-PRAGMA expired-deadline startup survival + clean checkpoint/close/remove) proving failure on unpatched code (`load cursors: context deadline exceeded`) and clean pass after the fix.
- Verification boundary: `go test -race` across `./internal/wssqlite ./internal/wsext ./internal/wsdashboard ./internal/wswhiteboard` plus targeted `./internal/mcp -run TestExtChatReadsRevocationDuringAdapterRPC` and `TestTestwaitRatchet` / `TestWindowsTestStaticGuards` pass cleanly (with Windows CI soak re-run verifying full shard pass).
