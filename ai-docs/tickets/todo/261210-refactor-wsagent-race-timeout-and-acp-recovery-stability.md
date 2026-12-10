---
title: "internal/wsagent -race 타임아웃 예산(617.8s) 최적화 및 ACP 데드세션 복구 테스트 안정화"
related:
  261209-refactor-go-test-throughput-browser-and-git-split: separate track for wsagent -race budget and ACP recovery stability per (3202)=a
---

# Optimize `internal/wsagent` `-race` Runtime Budget and Stabilize ACP Dead-Session Recovery

## Background

A full `go test -race -count=1 -timeout 20m -json ./internal/wsagent` measurement on `w5090` (`exec_shakily-frisk-evasion`, 2026-12-10, `develop @ 397cfaca0f`) completed in **`617.765s`** across `2,269` top-level tests (sum of top-level elapsed `615.95s`, 0 failures). The package already exceeds Go's default `600s` (`10m`) test timeout, causing any unconfigured `go test -race ./internal/wsagent` run to fail on timeout and leaving minimal margin in CI/heavy lanes.

The top 25 slowest tests alone consume **`199.4s` (`32.4%`)** of the package:

1. `TestRecordPlaybookMetaPinnedLegacyWriter` — `33.56s` (nested `go test -race` module compile)
2. `TestCommonCodeHasNoHarnessNameBranch` — `17.93s` (full package AST/type load)
3. `TestPermissionPinnedRouter` — `13.38s` (nested `go test` legacy router check)
4. `TestACPDeadSessionRecoversTurn` — `12.50s` (ACP dead-session recovery harness restarts)
5. `TestBuiltInStartSurfacesChildPathD6` — `10.42s`
6. `TestPiRPCProcessResetOutcomes` — `10.34s`
7. `TestHeldWorkersCompleteAcrossRunnerReplacement` — `9.72s`
8. `TestACPDeadSessionRetryCap` — `9.20s`
9. `TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration` — `8.21s`
10. `TestAgyWorkerEffortMechanisms` (`7.02s`), `TestPiRPCEphemeralResetFailureFallsBackToColdRestart` (`7.00s`), `TestExternalWorkerMCPGrantsAcrossRejoin` (`6.53s`), `TestACPDeadWorkerAfterNativeCompactionKeepsTask` (`6.25s`), `TestHostedLeadSpawnRowsSurviveDaemonReplacement` (`6.21s`), `TestKeepAwakeWorkerHolderRejoin` (`6.19s`), `TestCreateLeadLabelDaemonHTTP` (`6.08s`), `TestMissingNativeSessionLargeMailHistory` (`5.51s`), `TestDeleteIdleWorktreeWedgedLoop` (`5.08s`), `TestHostedUsageWakesDoNotRereadClosedSnapshots` (`5.07s`), `TestCodexModelProbeTimeout` (`5.04s`), `TestCodexWorkerLaunchAuthorityAndApproval` (`4.90s`).

Additionally, `internal/wsagent` carries `133` baseline wait-debt rows in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv` (pure wall-clock sleeps up to `1600ms`/`1500ms`/`1200ms` plus long fixture subprocess sleeps).

Separately, `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` (in `agents-plugin-tool/internal/wsagent/acp_recovery_test.go`) exhibits a recurring `-race`/CI-load flake family across four static race windows:

- **W1 (durability/flush race):** The test waits for the synchronous holder input record, then calls `h.runner.Close()` without a quiesce barrier guaranteeing the live-event ring write (`liveEvents` in `runner_conv_input.go`) and `rec.TurnOpen` persistence (`runner_events.go`) have flushed before teardown.
- **W2 (detached replay ordering):** The failure event injected while detached is replayed via ring scan; settlement/end-turn folding can race ahead of failure classification and flip `dead.replayed` / `promptOpen`.
- **W3 (`c.turn` zombie-retire branch):** In `handleACPDeadSession` (`runner_acp_recovery.go`), `dead.replayed && !c.turn` retires the session without starting a replacement holder, causing `waitDeadACPReplacement` to burn its full timeout budget.
- **W4 (unscaled load-sensitive waits):** `fakeHolders.call` (`lead_fake_test.go`) uses an unscaled `5s` wait that can expire during slow `-race` rejoin/replacement startup.

## Decisions

- **(3202)=a (confirmed 2026-12-10):** Track `internal/wsagent` `-race` runtime optimization and `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` stabilization as an independent follow-up ticket separate from `261209-refactor-go-test-throughput-browser-and-git-split`.
  - Rejected: folding into `261209-refactor-go-test-throughput-browser-and-git-split` Phase 2 (distinct concern from browser/Git throughput split); relying solely on CI `-timeout 20m~30m` overrides without code fixes (leaves default `go test -race ./internal/wsagent` above `600s` and leaves the ACP recovery flake unresolved).

## Open Decision Queue

Last ID: (3265)

- (3263) [open] [policy] Handling of the 4 nested `go test` legacy-compatibility tests (`TestRecordPlaybookMetaPinnedLegacyWriter` `33.56s`, `TestPermissionPinnedRouter` `13.38s`, `TestPermissionSidecarOldWriteNewReopen`, `TestTierBundlePinnedLegacy`)
  - Context: #1 (`33.56s`) and #3 (`13.38s`) slowest tests invoke nested `go test` sub-compiles inside `internal/wsagent` when not `-short`.
  - Options:
    - a) Optimize in place (share compiled helper binary / build cache or convert to lightweight in-process compatibility fixture) while preserving 100% coverage in default `go test -race ./internal/wsagent`.
    - b) Move behind an opt-in build tag so default `-race` skips them and a dedicated CI leg runs them.
  - Recommendation: a — saves 40s+ without reducing default `-race` compatibility coverage.
- (3264) [open] [technical] Target `internal/wsagent -race` runtime `<= 360s` and single Phase 1 structure
  - `<= 360s` on `w5090` (`>= 40%` reduction from `617.765s`, 4 minutes headroom under Go's `600s` default) over merely `< 600s` — leaves real room for future tests; single Phase 1 combining ACP deterministic recovery + top `-race` optimizations + baseline cleanup over multi-phase split because both touch the same package and test harness.
- (3265) [open] [announced] Ticket placement at `ai-docs/tickets/todo/261210-refactor-wsagent-race-timeout-and-acp-recovery-stability.md` with `related: 261209-refactor-go-test-throughput-browser-and-git-split`
  - Citation: Owner decision `(3202)=a` (2026-12-10).

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — event-driven synchronization, CI-aware bounded waits (`wstestutil`), Category B behavioral assertions, and exact AST `TestTestwaitRatchet` compliance.
  - `ai-docs/manuals/performance.md` — keep hot-path and daemon I/O invariants intact if production ACP recovery ordering changes.
  - `ai-docs/manuals/release-compatibility.md` — preserve cross-version compatibility on any persisted record/ring format touched by ACP recovery.
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local leakage into shipped surfaces.
- **Zero new timer debt:** Do not introduce raw `time.Sleep` or provably constant `< 1s` `time.After` calls; remove every migrated row from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv` so `TestTestwaitRatchet` stays green.
- **Category B fidelity:** Do not weaken behavioral assertions or widen timeouts merely to hide ACP recovery races; fix the underlying ordering/quiesce boundary.
- **Scope boundary:** Keep edits within `agents-plugin-tool/internal/wsagent` and `agents-plugin-tool/internal/wstestutil` (baseline TSVs). Do not overlap with `261209-refactor-go-test-throughput-browser-and-git-split`.

## Phases

### Phase 1: Stabilize ACP Dead-Session Recovery and Optimize Top `internal/wsagent` `-race` Offenders

1. **Deterministic ACP dead-session daemon-absent recovery (W1–W4):**
   - Ensure `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` (and any sibling tests sharing `acp_recovery_test.go` restart flows) establishes a deterministic durability/quiesce barrier for ring write (`liveEvents`) and `rec.TurnOpen` persistence before `Close()`, and verify `handleACPDeadSession` (`runner_acp_recovery.go`) cannot fall into the `!c.turn` zombie-retire branch when an accepted input was persisted before teardown.
   - Replace unscaled `5s` waits in `fakeHolders.call` (`lead_fake_test.go`) and related ACP test waits with CI-scaled `wstestutil` helpers.
   - Verify stability with repeated `-race` runs (`go test -race -count=10 -run 'TestACPDeadSession' ./internal/wsagent` on `w5090`).
2. **Optimize top measured `-race` offenders:**
   - Apply the settled `(3263)` decision to the 4 nested `go test` legacy-compatibility tests (`TestRecordPlaybookMetaPinnedLegacyWriter`, `TestPermissionPinnedRouter`, `TestPermissionSidecarOldWriteNewReopen`, `TestTierBundlePinnedLegacy`).
   - Optimize `TestCommonCodeHasNoHarnessNameBranch` (`17.93s`) by avoiding redundant type-checking/package loading if syntax-only AST scanning (`go/parser`) suffices for the invariant being checked.
   - Speed up the remaining top-15 wall-clock offenders (`TestACPDeadSessionRecoversTurn`, `TestBuiltInStartSurfacesChildPathD6`, `TestPiRPCProcessResetOutcomes`, `TestHeldWorkersCompleteAcrossRunnerReplacement`, `TestACPDeadSessionRetryCap`, `TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration`, `TestAgyWorkerEffortMechanisms`, `TestPiRPCEphemeralResetFailureFallsBackToColdRestart`, and pure wall-clock sleeps in `internal-wsagent-01.tsv`) by replacing real-time sleeps/polls with event-driven barriers and tightening fixture lifetimes.
   - Remove every migrated entry from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv`.
3. **Verification (`w5090`):**
   - `go test -race -count=10 -run 'TestACPDeadSession' ./internal/wsagent` — 10/10 PASS.
   - `go test -race -count=1 ./internal/wsagent` — PASS under the settled runtime budget (no `-timeout 20m` override needed if `< 600s`, targeting `(3264)`).
   - `go test -count=1 ./internal/wstestutil` — `TestTestwaitRatchet` PASS (no stale baseline rows, no new timer debt).
   - `go vet ./internal/wsagent ./internal/wstestutil` and `GOOS=windows go vet ./internal/wsagent ./internal/wstestutil` — exit 0.
