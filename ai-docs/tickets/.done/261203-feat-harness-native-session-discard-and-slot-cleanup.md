---
title: "하네스 공통 Discard 인터페이스 도입 및 슬롯 네이티브 트랜스크립트 정리"
related:
  - 261203-feat-session-retention-180d-bottlenecks-and-bin-gc
sage-review-completeness-reviewed: a7941b860f028645
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a7941b860f028645
completed: 2026-12-04
---

# Common Harness `Discard` Interface & Managed Slot Native Transcript Cleanup

## Background

Empirical inspection of `C:\Users\user\.cache\ws@kang-sw-devenv\dashboard\slots\` revealed **5.66 GB** of unmanaged native harness transcripts across just 3.2 days:
- `slots/agy/agy-728e4078`: **4.95 GB (~1.5 GB/day)** across **643 conversations** stored 4–5× redundantly as `conversations/<id>.db` (+ `-wal`, `-shm`: 3.22 GB) and `brain/<id>/` (1.66 GB, 42,488 files).
- `slots/claude/` (2 slots): **713 MB** across 973 files, further inflated because cross-slot migration (`agents-plugin-tool/internal/wsagent/claude_slots.go#L62-L119`, `agents-plugin-tool/internal/wsagent/codex_slots.go#L83-L149`) copies transcripts without removing the source copy.

Code inspection confirmed that **nothing in the worker or lead lifecycle ever deletes native transcripts inside managed account slots** (`pruneAgyGeminiDir` in `agy_state_dir.go` runs only on ephemeral slots via `ephemeral_pool.go#L830` and recursively discovers `.db` files, including those under `conversations/`, without naming that directory explicitly; `agents-plugin-tool/internal/wsagent/agy_state_dir.go#L62-L86`). Normal close retains the worker record in `r.closed`; expiry calls `forget` → `deleteSessionRecord` to erase its ws directory and metadata, leaving managed-slot native files outside that deletion (`agents-plugin-tool/internal/wsagent/runner_operations.go#L925-L951`; `agents-plugin-tool/internal/wsagent/agent_delivery.go#L253-L256,L755-L779`). Meanwhile, closed children can never be reopened (`agents-plugin-tool/internal/wsagent/handoff.go#L296-L302`), and closed leads already have automatic revival from ws ring + compaction summary (`recoverMissingNativeSession` → `queueNativeRecoveryRestore` in `agents-plugin-tool/internal/wsagent/native_session_recovery.go#L45-L93`).

## Decisions

- **(38)=a & (39)=b:** Separate ticket for the common harness `Discard` interface and managed-slot cleanup:
  - **Children (`Lead == false`):** Invoke `Discard` **immediately** after the harness process has exited on every child close path (`closeCascade`/`closeOne`, `closeConversationExpiry`, startup `expireBeforeServing`, startup orphan `closeAtStart`, and dead-binding closures), before any record erasure drops `SessionID`/`AccountSlotID`, and retry any missed or transiently failed child discard (e.g. Windows/AhnLab V3 file lock) with zero grace during the periodic 6h sweep.
  - **Leads (`Lead == true`):** Apply a **24-hour grace window** after `ClosedAt` before invoking `Discard` (accidental close → quick reopen within 24h keeps native context; closed leads >=24h past `ClosedAt` have native transcripts discarded, and later reopen revives directly via ws ring + compaction summary).
  - **Existing bloat backfill:** Include an idempotent sweep for already-closed records past grace (0 grace for children, 24h for leads) AND safely prune unreferenced orphan native conversations in managed slots past a 24-hour safety grace window so existing multi-GB AGY/Claude/Codex bloat is reclaimed.
- **(48):** Perform cross-slot migration source-copy cleanup in `trySlot2aSwitch` (`agents-plugin-tool/internal/wsagent/account_slots.go#L649-L682`) only after target-slot resume + record commit succeeds (or after 2b fallback rotates `SessionID`), and only when no other live/parked/within-grace record in `Runner` references the same `(Backend, srcSlot, SessionID)` (best-effort log on delete error; never fail the switch).
  - Rejected: Deleting the source copy inside `migrateSlotSession` before `start()` succeeds — a failed target resume or shared native session ID would lose the source transcript prematurely.
- **(49):** Implement `SweepClosedNativeDiscards` (covering closed children with 0 grace and closed leads with 24h grace) and `SweepOrphanNativeSessions` on `wsagent.Runner` (which owns backends, `nativeSessionDiscarder`, `Record`, and managed-slot resolution) and invoke them from `Daemon.runCacheGC` via an injected optional callback hook on `wsdashboard.Daemon` wired in `cmd/ws-mcp` (sharing `WS_CACHE_GC=off`, 6h cadence, startup delay, and `d.stop`, without inverting `wsagent -> wsdashboard` imports). Scope orphan sweeping strictly to daemon-managed slots under `<cacheRoot>/dashboard/slots/` (never unmanaged user home directories).
  - Rejected: Putting harness file deletion logic directly in `wsdashboard/cache_gc.go`, scanning only `Lead == true` in the 6h sweep (would strand failed or alternate-path child discards for up to 180 days under the retention ticket), or adding a separate ticker loop.
- **(50):** Pin the orphan safety grace window to `24*time.Hour` (matching the 24h lead discard grace in `(39)=b` and `cacheGCGrace`). Fail closed (`ok == false`, delete nothing) whenever `Runner` has not completed `Start`, `wsmeta`/registry enumeration errors, or any session record/registration fails to parse (matching `registeredUncertain` in `cache_gc.go`), and emit a clear daemon warning log naming the cause/path so a corrupt record never silently blocks orphan GC indefinitely; allow an authoritatively empty census (`ok == true`, zero sessions, zero read errors) to sweep >24h orphans.
  - Rejected: Treating an authoritatively empty census identically to an unreadable census (would permanently block orphan cleanup after the last session is pruned), or failing closed silently without logging.
- **(51):** Keep this ticket independently landable from `261203-feat-session-retention-180d-bottlenecks-and-bin-gc` (soft `related:`, no hard `blocked-by:`). Phase 3 invokes child `Discard` after process exit and before retirement/erasure in all close/expiry paths (writing `NativeDiscardedAt` in the same agent-record persistence when retiring, and never rewriting `registration.json` on discard so dashboard-frozen sessions stay frozen), builds the closed-discard sweep and orphan census from `wsmeta`/disk + `Runner` (compatible with both full and bounded `r.closed`), and ensures `Runner.reopen` reloads any evicted closed lead before checking `NativeDiscardedAt`. Recommended execution order: land the retention ticket first to minimize merge overlap in `agent_delivery.go`, `runner_startup.go`, and `handoff.go`.
  - Rejected: Adding a hard `blocked-by:` on the retention ticket — unnecessarily blocks urgent multi-GB AGY managed-slot cleanup if prioritized first.
- **Compatibility tier: T0.** `NativeDiscardedAt` (`json:"native_discarded_at,omitempty"`) is an additive top-level member on `Record` (`agents-plugin-tool/internal/wsagent/record.go#L301-L355` preserves unknown top-level JSON members verbatim across read-modify-write, and `agents-plugin-tool/internal/wsmeta/store.go#L16,L297` preserves unknown members in the stored record object). An older daemon ignores `native_discarded_at`, preserves it across writes, and when reopening a discarded lead whose native transcript is absent already falls back cleanly via `recoverMissingNativeSession` → `queueNativeRecoveryRestore` (`agents-plugin-tool/internal/wsagent/native_session_recovery.go#L45-L93`). Reopening with the new daemon retains `NativeDiscardedAt` and uses the direct recovery fast-path.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Windows AhnLab V3 discipline: record an idempotent `native_discarded_at` timestamp on `Record` so each discarded session is processed **at most once** (zero repeated directory scans or stats on already-discarded sessions); stamping `NativeDiscardedAt` updates only the agent record (`agent.json` / `wsmeta`) and must NOT rewrite `registration.json` (preserving dashboard `endedApplied` freeze).
- Never delete files while the session's harness process is still running, or files belonging to any active, waiting/parked, or within-24h-grace closed lead session. Exact `SessionID` matching only (and safe symlink/path containment checks inside managed slot directories under `<cacheRoot>/dashboard/slots/`).
- Follow w5090 verification policy: targeted `go test` on w5090, final `-race` pass on changed packages.

## Prior Decisions

- 8ed7f188 (2026-12-03, commit): "Owner confirmed (37)=b, (38)=a, and (39)=b: skip sessions/ compression, split into two ready/ tickets" — bearing: supports
- 261203-feat-session-retention-180d-bottlenecks-and-bin-gc (2026-12-03, Decisions): "Bundle 180-day retention runtime bottlenecks + bin/ GC bug fix into this ticket, separate from the harness Discard ticket" — bearing: constrains
- 83b6741c (2026-11-28, commit): "261127-feat-ws-harness-account-switcher-and-slot-continuity: Phases 1-3 complete and closed to .done/" — bearing: supports
- dcb83b49 (2026-11-28, commit): "agy remains single-slot read-only in the topbar switcher (no multi-slot or keychain/token extraction)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/backend_policy.go, record.go, handoff.go, agy.go, agy_state_dir.go, claude_slots.go, codex_slots.go, account_slots.go, runner_operations.go, agent_delivery.go, runner_startup.go, dead_binding.go; wsdashboard/cache_gc.go; cmd/ws-mcp wiring |
| scope.surface | cross-module | wsagent Record, wsmeta persistence, wsdashboard cache GC hook, and cmd/ws-mcp daemon wiring |
| scope.new_public_symbol | yes | NativeDiscardedAt on exported Record; optional Daemon cache-GC hook field; internal DiscardNativeSession/DiscardSpec on wsagent |
| scope.new_type_contract | yes | nativeSessionDiscarder with DiscardNativeSession(ctx context.Context, spec DiscardSpec) error |
| scope.test_surface | existing | Existing wsagent/record_test.go, native_session_recovery_test.go, account_slot_*_test.go, plus new wsagent native-discard fixture test file |
| complexity.reuse_points | confirmed | backend_policy.go optional interfaces, copyClaudeTranscript, copyCodexRollout, queueNativeRecoveryRestore, runCacheGC read |
| complexity.side_effect_risk | high | Irreversible deletion across managed account slots and migration source copies |
| risk.correctness | high | Live-session census, process-exit ordering, retry on locked files, expiry races, and recovery must preserve context while deleting native files |
| risk.fit | moderate | Fits optional backend capability pattern and Daemon.runCacheGC hook cleanly |
| risk.test | high | Filesystem containment, SQLite marker persistence, fail-closed census + logging, locked-file retry, and concurrent lifecycle need coverage beyond happy-path fixtures |
| risk.security_or_contract | high | Path containment protects other sessions and unmanaged homes; durable marker T0 compatibility and irreversible context removal require verification |

## Phases

### Phase 1: Optional `nativeSessionDiscarder` Interface & Idempotent `Record` Marker

**Goal:** Expose a clean optional harness capability interface following `wsagent/backend_policy.go` conventions and track discard state idempotently on `Record`.

**Changes:**
- Define optional interface `nativeSessionDiscarder` (`DiscardNativeSession(ctx context.Context, spec DiscardSpec) error`) in `agents-plugin-tool/internal/wsagent/backend_policy.go` (alongside `ephemeralStatePruner` and `accountSlotContinuity`).
- Add additive `NativeDiscardedAt` (`json:"native_discarded_at,omitempty"`) to `Record` (`agents-plugin-tool/internal/wsagent/record.go`) and persist through durable agent-record / `wsmeta` SQLite updates (without rewriting `registration.json`, so frozen dashboard entries are not invalidated) so discarded sessions are skipped in O(1) on subsequent sweeps.
- On `Runner.reopen` (`agents-plugin-tool/internal/wsagent/handoff.go`), load the full record (reloading from `wsmeta`/disk if evicted from `r.closed`), and when `rec.NativeDiscardedAt != ""`, clear `SessionID` and route directly to `queueNativeRecoveryRestore` (`agents-plugin-tool/internal/wsagent/native_session_recovery.go`) without paying for a failed native resume round-trip.

**Verification:**
- Unit tests for `Record` JSON/SQLite round-trip (including unknown-member preservation), no `registration.json` rewrite on discard stamp, and direct ring-recovery fast-path on reopen after discard.

### Result (0a0dcaa) - 2026-12-04

- Landed optional `nativeSessionDiscarder` (`DiscardSpec` / `DiscardNativeSession`) in `backend_policy.go`, additive T0 `Record.NativeDiscardedAt` (`json:"native_discarded_at,omitempty"`) with close-freshness helper and unknown-member preservation in `record.go`, `closedSummary.nativeDiscardedAt` O(1) RAM tracking in `runner_closed_cache.go`, agent-record-only discard stamping in `native_discard.go` (never touching `registration.json`), and direct ring/checkpoint recovery fast-path on `Runner.reopen` in `handoff.go` (clearing `SessionID`/`SessionFile`, retaining marker until new `ev.SessionID` or `TakeOver`). Follow-up commit `60319fe` added post-`LockRegistration` reload in `Runner.reopen` so a concurrent discard sweep cannot be overwritten by a stale pre-lock record.
- Deviations: updated `closed_retention_test.go` unknown-field fixture from `native_discarded_at` to `future_native_discard_detail` now that `native_discarded_at` is a known T0 field.
- Verification (`w5090`): `go test -race -count=1 -run "TestRecord|TestNativeDiscard|TestReopen|TestMissingNativeSession|TestClosed" ./internal/wsagent` (PASS 6.141s), `go test -short -count=1 ./internal/wstestutil` (PASS 4.253s); also covered by final integrated `-race` gate below.

### Phase 2: Per-Harness `DiscardNativeSession` Implementations & Cross-Slot Copy Cleanup

**Goal:** Safely delete exact per-session native files for AGY, Claude, and Codex (and clean up source duplicates after committed cross-slot migration).

**Changes:**
- **AGY (`agents-plugin-tool/internal/wsagent/agy.go`, `agy_state_dir.go`):**
  - Teach AGY state path resolution explicitly about `<geminiDir>/antigravity-cli/conversations/<SessionID>.db` (plus `-wal` and `-shm` siblings) in addition to `<geminiDir>/antigravity-cli/brain/<SessionID>/` and `<geminiDir>/brain/<SessionID>/` (`agy_state_dir.go#L29-L86`).
  - Implement `DiscardNativeSession` to validate `SessionID` (non-empty, safe single path segment, no traversal/symlinks escaping the managed AGY slot root) and remove exact matching `conversations/<id>.db*` (`-wal`/`-shm`) and `brain/<id>/` under the managed/record AGY slot.
- **Claude (`agents-plugin-tool/internal/wsagent/claude.go`, `claude_slots.go`):**
  - Implement `DiscardNativeSession` to locate and delete exact per-session artifacts across the record's slot (and all managed Claude slots if previously migrated): `projects/**/<SessionID>.jsonl`, `projects/**/<SessionID>/` (subagent transcripts and `tool-results`), and `file-history/<SessionID>/`, skipping symlinks and enforcing slot-root containment.
  - Keep `copyClaudeTranscript` (`claude_slots.go#L62-L119`) copy-only; clean up the source slot's stale copy from `trySlot2aSwitch` (`account_slots.go#L649-L682`) after target-slot resume + record commit succeeds (or after 2b fallback rotates `SessionID`), only when no other live/parked/within-grace record shares `(Backend, srcSlot, SessionID)` per `(48)`.
- **Codex (`agents-plugin-tool/internal/wsagent/codex.go`, `codex_slots.go`):**
  - Implement `DiscardNativeSession` to locate and delete exact `*-<SessionID>.jsonl` or `<SessionID>.jsonl` (both recognized by `codex_slots.go#L98-L114`) under `sessions/**/` across managed Codex slots, skipping symlinks and enforcing slot-root containment.
  - Keep `copyCodexRollout` (`codex_slots.go#L83-L149`) copy-only; apply the same post-commit source-copy cleanup in `trySlot2aSwitch` per `(48)`.
- **Pi & Werk:** Pi keeps existing ws-dir / `retired-pi-history` handling (no-op for managed-slot `Discard`); Werk is the builtin Go harness recovering from the ws session log (`agents-plugin-tool/internal/wsagent/werk.go#L16-L18`, no managed-slot native store — no-op).

**Verification:**
- Unit tests with temp managed-slot fixtures for AGY (`conversations/*.db` + `-wal`/`-shm` + `brain/<id>/`), Claude (`projects/**/<id>.jsonl`, `projects/**/<id>/`, `file-history/<id>/`), and Codex verifying exact deletion, sibling preservation, symlink/traversal rejection, and post-commit cross-slot source cleanup (including shared-session preservation and failed-resume retention).

### Result (1688a69) - 2026-12-04

- Landed strict managed-slot containment, `SessionID` validation, and symlink/junction-skipping removal helpers (`native_discard_fs.go`), exact per-session `DiscardNativeSession` implementations for AGY (`agy_state_dir.go`, `agy_discard.go`), Claude (`claude_discard.go`), and Codex (`codex_slots.go`, `codex_discard.go`), and post-commit 2a/2b migration source-copy cleanup in `account_slots.go` with shared-slot reference protection (`hasOtherSlotSessionRef`, never nesting `c.mu` under `r.mu`). Pi/PiRPC/Werk intentionally do not implement `nativeSessionDiscarder`.
- Follow-up commits `62e40e1` (moved per-harness implementations out of common `native_discard_backends.go` into adapter-owned `agy_discard.go`/`claude_discard.go`/`codex_discard.go` to satisfy `TestCommonCodeHasNoHarnessNameBranch`) and `60319fe` (added failed-stop holder and draining dead-binding protection to `hasOtherSlotSessionRef`, with resident/cold/unreadable and migration shared-source tests).
- Verification (`w5090`): `go test -race -count=1 -run "TestNativeDiscard|TestAgy|TestClaude|TestCodex|TestAccountSlot|TestSlot2a|TestCopy" ./internal/wsagent` (PASS 52.529s), `go test -short -count=1 ./internal/wstestutil` (PASS 5.089s); also covered by final integrated `-race` gate below.

### Phase 3: Lifecycle Wiring (Immediate Child / 24h Lead Grace / Retry Backstop) & Orphan Backfill Sweep

**Goal:** Wire automatic discard into every child close/expiry path, periodic closed-session sweep (0-grace child retry + 24h-grace lead discard), and safe orphan cleanup for existing accumulated managed-slot files.

**Changes:**
- **Immediate child discard via shared post-close path:** Invoke `Discard` for `Lead == false` only **after** the harness process has exited, across all child close/expiry paths — `closeCascade`/`closeOne` (`agents-plugin-tool/internal/wsagent/runner_operations.go#L925-L951`), runtime `closeConversationExpiry` (`runner_operations.go#L660-L688`, called from `agent_delivery.go#L235-L256`), startup `expireBeforeServing` (`runner_startup.go#L396-L427`), startup orphan `closeAtStart` (`runner_startup.go#L486-L489`), and dead-binding closures (`dead_binding.go#L28-L41,L53,L415`) — before any `deleteSessionRecord`, persisting `NativeDiscardedAt` alongside `ClosedAt` (or updating only the agent record / `wsmeta`, never `registration.json`) on success or not-found (compatible in either landing order with `261203-feat-session-retention-180d-bottlenecks-and-bin-gc` per `(51)`). On transient delete failure (e.g., Windows/V3 file lock), leave `NativeDiscardedAt` empty so the periodic sweep retries.
- **Periodic closed-session discard sweep (`Runner.SweepClosedNativeDiscards`):** Invoked from `Daemon.runCacheGC` via an optional `wsdashboard.Daemon` callback hook wired in `cmd/ws-mcp` per `(49)`. Scans closed records across `wsmeta`/disk + `Runner` where `ClosedAt != ""` and `NativeDiscardedAt == ""` (`record.go#L61`), immediately skipping backends that do not implement `nativeSessionDiscarder` (e.g., Pi and Werk) in O(1) by backend capability before touching disk (or stamping `NativeDiscardedAt` as not-applicable), and stamping `NativeDiscardedAt` on not-found so pre-existing closed records with no remaining native files are not re-scanned across 6h passes:
  - **Closed children (`Lead == false`):** Discard immediately (0 grace) as the retry/backstop for any close path or transient Windows/V3 lock failure, stamping `NativeDiscardedAt` on success/not-found.
  - **Closed leads (`Lead == true`):** Discard once elapsed time since parsed `ClosedAt` >= `24*time.Hour`, stamping `NativeDiscardedAt` (agent record / `wsmeta` only, never `registration.json`) so already-discarded leads are skipped in O(1) on future passes.
- **Safe orphan backfill sweep (`Runner.SweepOrphanNativeSessions`):** Invoked from the same `Daemon.runCacheGC` hook per `(49)` and `(50)`. Builds an authoritative `SessionID` allowlist across `Runner` (live + parked + resident closed) unioned with `wsmeta` / `sessions/` registrations — failing closed (`ok == false`) with a clear daemon warning log naming the cause/path if `Runner` has not finished `Start` or any session/registry read or parse fails, while permitting an authoritatively empty census (`ok == true`, 0 errors). Strictly inside managed slots under `<cacheRoot>/dashboard/slots/`, removes unreferenced AGY `conversations/<id>.db*` + `brain/<id>/`, Claude `projects/**/<id>.jsonl` + `projects/**/<id>/` + `file-history/<id>/`, and Codex `sessions/**/[*-]<id>.jsonl` whose mtime is older than `24*time.Hour`.

**Verification:**
- Unit tests verifying:
  - Child close, runtime expiry, startup expiry, `closeAtStart`, and dead-binding closure discard immediately after process exit; a simulated transient delete error leaves `NativeDiscardedAt` unset and is retried and stamped on the next `SweepClosedNativeDiscards` pass.
  - Lead closed <24h is preserved (native resume intact); lead closed >=24h is discarded once (without rewriting `registration.json`) and never re-scanned; reopening it recovers directly via `queueNativeRecoveryRestore`.
  - Orphan sweep fails closed with a warning log on unreadable/unloaded census, cleans >24h unreferenced files under an authoritatively empty census, protects active/waiting/parked/within-grace sessions, never escapes managed slot roots, and removes >24h unreferenced AGY/Claude (JSONL + `<id>/` + `file-history/<id>/`)/Codex leftovers.
- Targeted `go test -race ./internal/wsagent/... ./internal/wsdashboard/...` on w5090.

### Result (03e2cd5) - 2026-12-04

- Landed immediate post-exit child discard across runtime close/expiry (`runner_finish_close.go`, `agent_delivery.go`), startup expiry/orphan holders (`runner_startup.go`, `runner_closed_cache.go`), and dead-binding closures (`dead_binding.go`) with process-exit fencing (`native_discard_lifecycle.go`), `Runner.SweepClosedNativeDiscards` (0-grace child retry + 24h lead grace, RAM-only O(1) skip for stamped/unsupported backends, `LockRegistration` serialization, agent-record-only persistence), `Runner.SweepOrphanNativeSessions` (fail-closed census across live/parked/closed/dead-binding/`wsmeta`/durable/`sessions/` with warning logs + authoritatively empty census support + 24h max-mtime tree pruning strictly under `<dir>/slots/`), read-only T0 `wsmeta.Store.Records`, and `wsdashboard.DaemonOptions.OnCacheGC` wired in `cache_gc.go`, `daemon.go`, `daemon_start.go`, and `cmd/ws-mcp/dashboard.go`.
- Follow-up commits `62e40e1` (introduced optional `nativeOrphanSweeper` seam in `backend_policy.go` and adapter-owned `agy_discard.go`/`claude_discard.go`/`codex_discard.go` to eliminate harness-name references in common files for `TestCommonCodeHasNoHarnessNameBranch`) and `60319fe` (fixed both Important findings from `code-review-lite`: post-`LockRegistration` reload in `Runner.reopen` + event-gated `TestSweepClosedNativeDiscardsReopenRace`, and failed-stop/draining dead-binding protection in `hasOtherSlotSessionRef` + `hasOtherBackendSessionRef`).
- Verification (`w5090` final integrated gate after `60319fe`, exit 0):
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsagent/...` — PASS (411.111s)
  - `env -u WS_MCP_NAMESPACE go test -race -short -count=1 ./internal/wsdashboard/...` — PASS (262.556s)
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsmeta/...` — PASS (39.962s)
  - `env -u WS_MCP_NAMESPACE go test -short -count=1 ./internal/wstestutil` — PASS (4.973s)
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./cmd/ws-mcp ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wsmeta/...` — PASS
  - `env -u WS_MCP_NAMESPACE GOOS=windows go build -o /dev/null ./cmd/ws-mcp` — PASS
- Review (`code-review-lite`, `58a126a5-01-findings.md`): 0 Critical, 2 Important (both fixed in `60319fe` with regression tests), 0 Minor. Unresolved: none.
