---
title: "CI 소크 Run 2: wsext·자매 SQLite 스토어 시작 데드라인 드라이버 차폐 및 T0 회귀 테스트"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: sibling CI soak ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1298569130cb91c2
sage-review-completeness-reviewed: 1298569130cb91c2
completed: 2026-12-16
---

# CI Soak Run 2: Shield SQLite Startup and Runtime Driver Calls in `wsext` and Sister Stores

## Background

According to the lead audit in `8762a94e8c`, CI Soak Run 2 (`https://github.com/kang-sw/werkschaft/actions/runs/49694098814` at `988f50ac5a8c86fd51b0934297e0ecf180bcc430`) failed Windows shard `mcp-2` on `TestExtChatReadsRevocationDuringAdapterRPC` (`batch-mcp-2.log:630-660`) with `wsext.OpenCache` failing at `load cursors: context deadline exceeded` (subtest durations 4.82 s and 4.43 s on a stalling Windows runner).

Adversarial root-cause audit established:

1. **Shared elapsed wall-clock deadline:** `agents-plugin-tool/internal/wsext/cache.go:181` creates a single 2-second cancellable context covering startup PRAGMAs (`:192`), schema migration (`:266-300`), and `loadCursorsIntoMemory` (`:302-303`), passing that cancellable context directly to the SQLite driver (`loadCursorsIntoMemory` has no busy-retry wrapper). The error lacked the `(last: ...)` retry-exhaustion suffix (`cache.go:1373`), showing this error did not come from the retry-backoff cancellation branch; it does not identify the source of elapsed time or exclude earlier contention (agents-plugin-tool/internal/wsext/cache.go#L1360-L1381).
2. **Production impact:** An `OpenCache` failure disables `ext-cache` for the lifetime of the daemon until restart (`agents-plugin-tool/internal/wsdashboard/extension_host.go#L108-L131`).
3. **Systemic sister-store exposure & modernc sqlite v1.30.2 cancel leak:** Two sister stores already fixed this exact defect class — `internal/wsconvidx/store.go:36-38,131-142,320` (commit `01b050af80`, which also documented that cancelling a context mid-query in `modernc.org/sqlite` v1.30.2 leaves the statement handle open and prevents Windows file deletion after `Close`) and `internal/wsmeta/store.go:45-46,155-176,1052-1093` (commit `26c0c03a5c`, adding 30 s startup headroom plus `context.WithoutCancel` driver shielding). Three remaining SQLite stores with startup deadlines are still exposed:
   - `agents-plugin-tool/internal/wsext/cache.go:181-303` (2 s unshielded startup context) plus 16 runtime DB call sites passing caller contexts directly (15 in `cache.go:351,541-1112`, one in `projection.go:80`; bounded search for `(BeginTx|ExecContext|QueryContext|QueryRowContext)\(` finds 23 total, of which 7 are startup calls at `cache.go:192,268-303`).
   - `agents-plugin-tool/internal/wsdashboard/companion_episodes.go:21-28,195-245,756-780` (2 s unshielded startup context, identical defect shape).
   - `agents-plugin-tool/internal/wswhiteboard/board_db.go:25-34,590-640` and `board_db_lifecycle.go:95-121` (10 s deadline raised as a workaround in `cc8284c420`, still unshielded against driver cancellation).

## Decisions

- **(5103) Fix all three exposed stores (`wsext`, `companion_episodes`, `board_db`) via a small additive `internal/wssqlite` helper and include in `v0.55.10`** (Owner confirmed option `a`):
  - Add a small shared `context.WithoutCancel` / busy-retry helper in `agents-plugin-tool/internal/wssqlite/` (which currently exports only `FileURI` at `uri.go:12-18`) and adopt it across all three exposed stores:
    1. `agents-plugin-tool/internal/wsext/cache.go` (startup sequence `:181-303` + all 16 runtime DB call sites `:351,541-1112` and `projection.go:80`).
    2. `agents-plugin-tool/internal/wsdashboard/companion_episodes.go` (`:21-28,195-272,324-671,756-780`).
    3. `agents-plugin-tool/internal/wswhiteboard/board_db.go` (`:25-34,590-640`) and `board_db_lifecycle.go` (`:95-121`).
  - Leave already-fixed `internal/wsmeta` and `internal/wsconvidx` untouched to minimize pre-`v0.55.10` blast radius.
  - Rejected: migrating already-fixed `wsmeta` and `wsconvidx` in the same pre-`v0.55.10` change (unnecessary churn right before release); fixing only `wsext/cache.go` (leaves identical latent Windows open/cancel-leak defects in `companion_episodes` and `board_db`).
- **(5104) Compatibility Tier T0 and deferred daemon-lifetime cache retry** (Owner confirmed):
  - Pure T0 change with zero SQLite schema, wire, or on-disk format changes. Both binaries read and write the same version-1 schemas (`wsext/cache.go:29-30,277-295`, `wsdashboard/companion_episodes.go:23,250-268`, `wswhiteboard/board_db.go:23` and `board_db_import.go:114,160`, under `agents-plugin-tool/internal/`). Reopening after an older writer needs no recovery.
  - Changing `extension_host.go:118-126` to lazily retry `ext-cache` open later instead of disabling on startup error is a behavioral change deferred as a separate follow-up.
- **(5105) Startup retry-vs-headroom split, runtime `ctx.Err()` pre-check, and deterministic cross-OS regression tests** (Owner confirmed):
  - Follow `wsmeta` (`store.go:155-176,1052-1093`) and `wsconvidx` (`01b050af80`) over merely raising `wsext`'s 2 s timeout to 10 s: run SQLite driver operations under `context.WithoutCancel` so statements cannot abort mid-query and leak Windows file locks, limit the 2 s bound strictly to `SQLITE_BUSY`/`SQLITE_LOCKED` contention retries while giving startup operations `wsmeta`-aligned headroom (30 s), and keep fast-fail `ctx.Err()` checks before entering driver calls on runtime paths.
  - Verify deterministically across all OSes via a ported `TestStoreCancelledContextNeverReachesDriver` plus a post-PRAGMA expired-deadline test hook (zero `time.Sleep`, per `ai-docs/manuals/testing.md`).

- **(5150) [technical] Expire only the short contention budget in the startup regression.** Insert the hook after PRAGMAs and migration, immediately before `loadCursorsIntoMemory`. The first uncontended cursor read must still run while the 30 s initialization context is live. Rejected: expiring the initialization context here would test a legitimate admission failure and could mask a missing initialization check. Test that failure separately.
- **(5151) [announced] Preserve each store's contention window.** The 2 s in (5105) applies to `wsext` and companion episodes. Keep `BoardDBOpenRetryBound` at 10 s for the existing EXCLUSIVE handoff (`cc8284c420`, `wswhiteboard/board_db.go:31-34`, `board_db_test.go:185-238`, `mcp/whiteboard_registry_test.go:109-146`). A uniform 2 s would shorten that established handoff. All three stores get 30 s initialization headroom.

- **(5152) [technical] Shield callback SQL on the same cache handle.** Gate transaction admission and each retry with the caller context. Once admitted, use a shielded context throughout the transaction, including projector migration, write and delete hooks, `WithTx`, `WithReadTx` and `UpsertIf` predicates. Rejected: shielding only the 16 direct runtime calls leaves nested SQL exposed to mid-query cancellation (`wschat/service.go:172-180,209-210,230-232`, `wschat/mutations.go:205-207`, `wschat/projection.go:201,299,332,363`). Preserve caller cancellation for non-SQL work including adapter RPCs.
- **(5153) [technical] Distinguish board initialization expiry from contention.** Retain the last SQLite busy error for exhausted handoff retries. Report an uncontended 30 s initialization expiry as a startup timeout without owner or rollback advice. Rejected: treating every `context.DeadlineExceeded` as a held board (`wswhiteboard/board_db.go:364-368`) misdiagnoses slow initialization.
- **(5154) [technical] Shield the dashboard blob lookup callback (Owner confirmed).** Use the shielded transaction context for the nested query in `wsdashboard/ext_chat_routes.go:57-58`. Rejected: passing `r.Context()` into that query bypasses (5152). Keep request cancellation for admission and non-SQL work.
- **(5155) [technical] Preserve the startup timeout when opening the staged board copy (Owner confirmed).** Apply (5153) at `wswhiteboard/board_db_migrate.go:108-110`. Rejected: unconditional manual rollback advice because an initialization timeout on a staging copy gives no evidence of damage to the source database.

## Constraints

- **Compatibility Tier:** T0 — zero SQLite schema, wire, or stored-format changes.
- **Prior Art / Reference Design:** `agents-plugin-tool/internal/wsmeta/store.go:45-46,155-176,1052-1093` (`26c0c03a5c`) and `agents-plugin-tool/internal/wsconvidx/store.go:36-38,131-142,320` (`01b050af80`).
- **Go module compatibility:** Go 1.23.0 compatible (do not use Go 1.24+ APIs such as `t.Context()`).
- **Unified test-wait criteria (`ai-docs/manuals/testing.md`):** Regression tests MUST be deterministic with already-expired contexts or test hooks (no `time.Sleep`, no new `TestTestwaitRatchet` baseline rows).
- **Out of scope:** Do not modify `internal/wsmeta`, `internal/wsconvidx`, or lazy post-startup retry of `ext-cache` initialization in `extension_host.go:118-126`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 26c0c03a5c (2026-12-11, commit): "Metadata initialization retains bounded retry attempts and configures busy_timeout before journal_mode can contend." — bearing: supports
- cc8284c420 (2026-12-02, commit): "Use a fixed 10-second bound for slow startup across hosts; existing symbolic-bound busy/handoff tests pass without introducing test timers." — bearing: constrains
- 01b050af80 (2026-11-29, commit): "The caller ctx still gates each attempt (an entry ctx.Err() check) and retry's backoff." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wssqlite, wsext, wschat, wsdashboard and wswhiteboard files. |
| scope.surface | cross-module | Shared internal/wssqlite helper adopted by three store packages. |
| scope.new_public_symbol | yes | Shared helper needs an exported entry point; exact name unspecified. |
| scope.new_type_contract | yes | Shared shielding/retry helper adds a callable signature. |
| scope.test_surface | new-files | New helper unit tests alongside existing wssqlite/uri_test.go and store tests. |
| complexity.reuse_points | confirmed | wsmeta/store.go#L1052-L1093 and wsconvidx/store.go#L310-L320 provide precedent. |
| complexity.side_effect_risk | high | Cancellation and transaction lifetime changes affect three durable stores. |
| risk.correctness | high | Preserve cancellation entry checks, rollback and lock cleanup. |
| risk.fit | moderate | Add shared helper while leaving wsmeta/wsconvidx untouched. |
| risk.test | high | Deterministic expired startup context and cleanup coverage across OSes required. |
| risk.security_or_contract | moderate | T0 requires unchanged schemas and stored formats while cancellation behavior changes. |

## Phases

### Phase 1: Shield SQLite startup and runtime driver calls and add deterministic regression tests

- **Shared additive helper (`internal/wssqlite`):**
  - Add a clean, well-tested helper in `agents-plugin-tool/internal/wssqlite/` providing `context.WithoutCancel` driver-call shielding with caller `ctx.Err()` pre-entry checks and bounded `SQLITE_BUSY`/`SQLITE_LOCKED` retries. Replace the duplicated retry loops (`cacheRetry`, `companionSQLiteRetry`, `boardSQLiteRetry`). Preserve board busy classification and handoff diagnostics. A short retry budget gates only retries after contention. The 30 s startup context gates new startup attempts and backoff, and cannot interrupt a statement already running.
- **Store hardening (`wsext`, `companion_episodes`, `board_db`):**
  - Refactor `agents-plugin-tool/internal/wsext/cache.go` (`OpenCache` PRAGMAs, schema migration, `loadCursorsIntoMemory`, checkpoint) and all 16 runtime DB call sites (`cache.go:351,541-1112`, `projection.go:80`) to check `ctx.Err()` before each standalone operation or transaction attempt per (5152), run driver statements under `context.WithoutCancel`, keep the 2 s bound strictly on `SQLITE_BUSY`/`SQLITE_LOCKED` retries, and use 30 s startup headroom (`wsmeta` parity).
  - Apply the same shielding and 30 s initialization headroom with the retry bounds from (5151) to `agents-plugin-tool/internal/wsdashboard/companion_episodes.go` (2 s, `:21-28,195-272,324-671,756-780`) and `agents-plugin-tool/internal/wswhiteboard/board_db.go` (10 s, `:25-34,590-640`) / `board_db_lifecycle.go` (`:95-121`).
  - Trace `WithTx`, `WithReadTx`, `UpsertIf` and `RegisterProjector` through `internal/wsext` and their `internal/wschat` consumers per (5152). Include the dashboard blob query in `internal/wsdashboard/ext_chat_routes.go` per (5154). Ensure nested SQL uses the shielded transaction context throughout. Preserve rollback, retry replay and post-commit publication only for the committed attempt.
  - Update `boardDBOpenError` and the staged open error path in `board_db_migrate.go` per (5153) and (5155). Preserve the existing owner handoff message for exhausted contention and existing recovery advice for genuine database damage.
- **Deterministic cross-OS regression tests (zero sleeps):**
  - Test the shared helper with an exhausted busy budget (no retry), non-busy errors (no replay), and an expired initialization context (no new attempt).
  - Port `TestStoreCancelledContextNeverReachesDriver` coverage to `wsext` (and cover `companion_episodes` / `board_db` startup shielding).
  - Exercise pre-cancelled admission, cancellation inside read, write, predicate and projector callbacks, and cancellation during backoff. Assert admitted SQL finishes, no cancelled retry starts and only a committed attempt publishes events (`wsext/projection_test.go:155-174`). Include chat consumer coverage. Exercise request cancellation during the dashboard blob lookup and check that the admitted SQL finishes while subsequent adapter calls still observe cancellation.
  - Inject initialization expiry without contention on both ordinary and staged board opens. Assert a startup timeout with no owning-daemon or manual rollback advice. Check real busy exhaustion still retains its SQLite cause and owner diagnostic alongside the existing board handoff tests.
  - Use the deterministic hook in (5150) to model expiration of the old shared 2 s deadline before cursor loading. Verify `load cursors: context deadline exceeded` with the original wiring. With separate budgets require `OpenCache` success, correct cursor restoration, successful checkpoint and `Close`, and clean file and directory removal.
- **Verification boundary:**
  - `go test -race ./internal/wssqlite ./internal/wsext ./internal/wschat ./internal/wsdashboard ./internal/wswhiteboard` passes.
  - `go test -race -run 'TestExtChatReadsRevocationDuringAdapterRPC|TestWhiteboardRegistryDrainHandsOffHeldBoard' ./internal/mcp` passes.
  - `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baseline rows.

### Result (192adb68c6) - 2026-12-16

- The old wiring reproduced `load cursors: context deadline exceeded` at `d068296d41` when the short budget expired before cursor restoration. The same open passed at `7fa302c98e`. Per-open hooks now exercise that case separately from an expired initialization context.
- `wssqlite.RetryPolicy` uses an absolute contention deadline. The first uncontended attempt can proceed during the 30 s initialization window even after the 2 s cache or companion budget or the 10 s board handoff budget expires. Once admitted, SQL uses `context.WithoutCancel` through transaction callbacks. Direct and staged board opens distinguish initialization expiry from exhaustion after an actual SQLite busy error.
- Full review covered `4ec5dd11a0..192adb68c6` and the repair `192adb68c6..dc2bf03c09` across correctness, fit, tests and performance. Under (5152) and (5154), the supervisor now checks cancellation before starting a new blob fetch or claiming a cold adapter. Existing producers continue for other waiters. If cancellation precedes send dispatch, the service skips dispatch and allows two seconds for admission and retries of the echo lookup and conditional failure update. Committed echoes win. Cancellation after dispatch leaves delivery ambiguous. All Critical and Important findings are closed.
- T0 holds in both directions. The stores retain version 1 at `wsext/cache.go:30,296–305`, `wsdashboard/companion_episodes.go:23,267–276` and `wswhiteboard/board_db.go:23` with the existing board import path. Old and new writers preserve the same data and wire formats. Reopening needs no recovery. All 17 production files retain identical raw string literals. No changes to `wsmeta`, `wsconvidx` or the daemon's cache retry policy.
- Go 1.23.0 on macOS arm64 passed the six-package build and the Phase 1 race gates, including both MCP selectors. The final runs counted 10,978 passing tests and subtests, 36 skips and zero warnings. Whiteboard needed `-timeout 30m` after the default 10m package timeout. Its passing result was reused after checking that the repair changed no dependencies. The other package and MCP runs used `-timeout 40m`. Both static guards passed with no baseline changes. All six Windows amd64 test binaries cross-compiled. Native Windows execution remains unverified.
- Minor review notes cover a cursor driver probe, independent duration checks, publication after successful multi-record replay and test callback consistency. For the rare pre-dispatch cleanup, a local modernc v1.30.2 query plan showed both statements can scan a conversation. An explicit nonempty client ID predicate changed only the update to use the client ID index. No latency measurement was taken.
