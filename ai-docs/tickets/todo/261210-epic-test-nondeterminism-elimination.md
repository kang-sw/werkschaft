---
title: "테스트 비결정성 4축 구조적 제거 에픽 (wsconfig·FileIOCounters·고루틴 종료·가드레일)"
related:
  261210-refactor-wsagent-race-timeout-and-acp-recovery-stability: sibling test reliability track for wsagent -race budget and ACP recovery stability
  261210-refactor-ci-centralized-prep-shard-rebalance-and-verdict-gate: sibling CI redesign track; deterministic tests reduce CI retry waste
---

# Eliminate Test Non-Determinism Structurally (ConfigStore, Scoped I/O, Task Ownership, Guardrails)

## Scope

Eliminate the four root causes of recurring cross-OS / `-race` test non-determinism surfaced during v0.55.5 release CI retries and verified by the 2026-12-10 static audit:

1. **Global watcher/revision-backed `wsconfig` snapshot cache (`internal/wsconfig/ram_snapshot.go`):** direct `os.WriteFile` mutations in tests can race ahead of filesystem watcher delivery and read stale snapshots unless ownership is isolated per test.
2. **Process-global `FileIOCounters` (`internal/wsstate/file_io_counts.go`):** monotonic process-lifetime `sync.Map` counters allow leaked background goroutines from earlier tests to contaminate later zero-I/O assertions across `wsdashboard`, `wsagent`, `mcp`, `wsconfig`, `wsinbox`, and `cmd/ws-mcp`, even without `t.Parallel()`.
3. **Unjoined background goroutines on shutdown (5 sibling defects to `hudTierCache`):** `execjob/hosted.go`, `mcp/whiteboard_retirement.go`, `mcp/lead_mail_parked.go`, `wsagent/werk_local_window_cache.go`, and `mcp/hosted_render.go` allow background probes, retirement sweeps, or release routines to outlive teardown.
4. **Testing manual and static guardrail gaps:** `internal/wstestutil/testwait_scan_test.go` checks only raw `time.Sleep` and constant `< 1s` `time.After`, with no enforcement for `goleak`, config-write contracts, goroutine ownership, or broader timer families (`AfterFunc`/`WithTimeout`).

## Non-Scope

- Widening timeouts or sprinkling ad-hoc sleeps to mask flakes (prohibited by `ai-docs/manuals/testing.md`).
- Replacing production-wide operational I/O telemetry (`FileIOCounters` stays intact for live daemon diagnostics; test assertions migrate to instance-scoped observers).
- Rewriting `internal/wsagent` `-race` runtime budget or ACP dead-session recovery ordering (tracked separately in `261210-refactor-wsagent-race-timeout-and-acp-recovery-stability`).
- Redesigning GitHub Actions CI job topology (tracked separately in `261210-refactor-ci-centralized-prep-shard-rebalance-and-verdict-gate`).

## Child Tickets

- `261210-bug-test-nondeterminism-immediate-cache-and-shutdown-joins` — Phase 1 (`.done/`): immediately seal the 6 verified missing boundaries (`compaction_summary_compat_test.go` invalidation + deterministic barrier-driven shutdown joins for the 5 audited background goroutine leaks).
- Planned (Phase 2): Owned injectable `ConfigStore` isolating snapshots, watchers, clocks, hooks, and notification registrations per test while preserving package-level compatibility adapters (`blocked-by: 261210-bug-test-nondeterminism-immediate-cache-and-shutdown-joins`).
- Planned (Phase 3): Instance-scoped test I/O observer alongside global operational `FileIOCounters`, plus admission-fenced task owners that block new admissions and join active work before releasing dependencies (`blocked-by: Phase 2`).
- Planned (Phase 4): Automated regression guardrails (config-write contract lint, expanded timer-family AST ratchet, permitted background-launch rules, per-package `goleak`/`VerifyTestMain`) and `ai-docs/manuals/testing.md` hardening (`blocked-by: Phase 3`).
- Planned (Phase 5): Seed-recorded `-shuffle=on` / `-count` / `-race` 3-OS stress gate proving structural determinism across Linux, macOS, and Windows (`blocked-by: Phase 4`).

## Cross-Child Decisions

- **(3259)=a (confirmed 2026-12-10):** Execute as an epic plus 5 sequential child slices (Phase 1 immediate 6-site closure -> Phase 2 owned `ConfigStore` -> Phase 3 instance I/O observer & admission-fenced task owners -> Phase 4 `goleak`/AST guardrails & `testing.md` -> Phase 5 3-OS shuffle/repeat stress gate).
  - Rejected: limiting scope to Phase 1 + `goleak` while deferring `ConfigStore`/I/O observer ownership refactoring (leaves structural recurrence vectors open); running a broad second static audit of all 40+ write candidates and singletons before creating the epic and sealing the 6 already-confirmed defects.
- **Hot-path performance & compatibility invariants:** All production changes across children must preserve `ai-docs/manuals/performance.md` (zero extra hot-path file I/O under AhnLab V3; bounded RAM caches) and remain `T0 transparent` per `ai-docs/manuals/release-compatibility.md` unless a later child explicitly approves otherwise.

## Completion Criteria

- Done: All 5 child slices land and pass their verification gates, culminating in a clean 3-OS `-shuffle=on` / `-count` / `-race` verification with zero skipped `goleak` or timer-debt regressions.
- Dropped: Superseded by an alternative architecture explicitly approved by the owner.
- Deferred: Any unrelated package-specific test throughput work (handled in sibling tickets).
