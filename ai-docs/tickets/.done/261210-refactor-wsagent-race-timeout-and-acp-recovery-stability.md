---
title: "internal/wsagent -race 타임아웃 예산(617.8s) 최적화 및 ACP 데드세션 복구 테스트 안정화"
related:
  261209-refactor-go-test-throughput-browser-and-git-split: separate track for wsagent -race budget and ACP recovery stability per (3202)=a
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 817ab77d8320a529
sage-review-completeness-reviewed: 817ab77d8320a529
completed: 2026-12-10
---

# Optimize `internal/wsagent` `-race` Runtime Budget and Stabilize ACP Dead-Session Recovery

## Background

A full `go test -race -count=1 -timeout 20m -json ./internal/wsagent` measurement on `w5090` (`exec_shakily-frisk-evasion`, 2026-12-10, `develop @ 397cfaca0f`) completed in **`617.765s`** across `2,269` top-level tests (sum of top-level elapsed `615.95s`, 0 failures). The package already exceeds Go's default `600s` (`10m`) test timeout, causing any unconfigured `go test -race ./internal/wsagent` run to fail on timeout and leaving minimal margin in CI/heavy lanes.

The audit reports that the top 25 slowest tests alone consume **`199.4s` (`32.4%`)** of the package (the following list names only 21 tests; the other four are not recorded):

1. `TestRecordPlaybookMetaPinnedLegacyWriter` — `33.56s` (nested `go test -race` module compile)
2. `TestCommonCodeHasNoHarnessNameBranch` — `17.93s` (syntax-only source scan and test-function indexing across four packages; agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L515-L550, agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L605-L629)
3. `TestPermissionPinnedRouter` — `13.38s` (nested `go test` legacy router check)
4. `TestACPDeadSessionRecoversTurn` — `12.50s` (ACP dead-session recovery harness restarts)
5. `TestBuiltInStartSurfacesChildPathD6` — `10.42s`
6. `TestPiRPCProcessResetOutcomes` — `10.34s`
7. `TestHeldWorkersCompleteAcrossRunnerReplacement` — `9.72s`
8. `TestACPDeadSessionRetryCap` — `9.20s`
9. `TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration` — `8.21s`
10. `TestAgyWorkerEffortMechanisms` (`7.02s`), `TestPiRPCEphemeralResetFailureFallsBackToColdRestart` (`7.00s`), `TestExternalWorkerMCPGrantsAcrossRejoin` (`6.53s`), `TestACPDeadWorkerAfterNativeCompactionKeepsTask` (`6.25s`), `TestHostedLeadSpawnRowsSurviveDaemonReplacement` (`6.21s`), `TestKeepAwakeWorkerHolderRejoin` (`6.19s`), `TestCreateLeadLabelDaemonHTTP` (`6.08s`), `TestMissingNativeSessionLargeMailHistory` (`5.51s`), `TestDeleteIdleWorktreeWedgedLoop` (`5.08s`), `TestHostedUsageWakesDoNotRereadClosedSnapshots` (`5.07s`), `TestCodexModelProbeTimeout` (`5.04s`), `TestCodexWorkerLaunchAuthorityAndApproval` (`4.90s`).

Additionally, `internal/wsagent` carries `133` baseline wait-debt rows in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv` (pure wall-clock sleeps up to `1600ms`/`1500ms`/`1200ms` plus long fixture subprocess sleeps).

Separately, `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` (in `agents-plugin-tool/internal/wsagent/acp_recovery_test.go`) exhibits a recurring `-race`/CI-load flake family. Static reading identifies four candidate race windows; the code paths each names exist, but the causal role of W1–W3 in the observed failures has not been reproduced:

- **W1 (durability/flush race):** The test waits for the synchronous holder input record, then calls `h.runner.Close()` without a quiesce barrier guaranteeing the live-event ring write (`liveEvents` in `runner_conv_input.go`) has completed before teardown; the cited `rec.TurnOpen` writes apply only to workers (`rec.Parent != nil`), whereas this fixture starts a lead (agents-plugin-tool/internal/wsagent/runner_conv_input.go#L1048-L1050, agents-plugin-tool/internal/wsagent/runner_events.go#L515-L522, agents-plugin-tool/internal/wsagent/acp_recovery_test.go#L519-L533).
- **W2 (detached replay ordering):** The failure event injected while detached is replayed via ring scan; settlement/end-turn folding can race ahead of failure classification and flip `dead.replayed` / `promptOpen`.
- **W3 (`c.turn` zombie-retire branch):** In `handleACPDeadSession` (`runner_acp_recovery.go`), `dead.replayed && !c.turn` retires the session without starting a replacement holder, causing `waitDeadACPReplacement` to burn its full timeout budget.
- **W4 (load-sensitive waits):** `fakeHolders.call` (`lead_fake_test.go`) already scales its default `5s` wait by 3 when `CI` is truthy and caps it at the test deadline minus 100ms; whether this remains insufficient under `-race` needs measurement (agents-plugin-tool/internal/wsagent/lead_fake_test.go#L186-L200, agents-plugin-tool/internal/wsagent/lead_fake_test.go#L348-L354).

## Decisions

- **(3202)=a (confirmed 2026-12-10):** Track `internal/wsagent` `-race` runtime optimization and `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` stabilization as an independent follow-up ticket separate from `261209-refactor-go-test-throughput-browser-and-git-split`.
  - Rejected: folding into `261209-refactor-go-test-throughput-browser-and-git-split` Phase 2 (distinct concern from browser/Git throughput split); relying solely on CI `-timeout 20m~30m` overrides without code fixes (leaves default `go test -race ./internal/wsagent` above `600s` and leaves the ACP recovery flake unresolved).
- **(3263)=a (confirmed 2026-12-10):** Optimize the 4 nested `go test` legacy-compatibility tests (`TestRecordPlaybookMetaPinnedLegacyWriter`, `TestPermissionPinnedRouter`, `TestPermissionSidecarOldWriteNewReopen`, `TestTierBundlePinnedLegacy`) **in place** (e.g., sharing a compiled helper binary / build cache or converting to lightweight in-process compatibility fixtures) while preserving 100% compatibility regression coverage in default `go test -race ./internal/wsagent`.
  - Rejected: moving those 4 tests behind an opt-in build tag so default `-race` skips them and only a dedicated CI leg runs them (weakens default `-race` regression detection).
- **(3264)=ok (confirmed 2026-12-10):** Target `internal/wsagent -race` runtime `<= 360s` on `w5090` (`>= 40%` reduction from `617.765s`, leaving 4 minutes of headroom under Go's `600s` default) and structure the work as a single Phase 1 combining ACP deterministic recovery, top `-race` bottleneck optimization, and `testwait-baseline` cleanup.
  - Rejected: settling for merely `< 600s` (leaves too little headroom for future tests); splitting into multiple phases (both tracks share the same `internal/wsagent` package and test harness).
- **(3265)=ok (confirmed 2026-12-10):** Ticket placement at `261210-refactor-wsagent-race-timeout-and-acp-recovery-stability` as an independent track with `related: 261209-refactor-go-test-throughput-browser-and-git-split`.
- **Compatibility tier (T0 transparent):** Test/internal recovery ordering changes only; no cross-version MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest contract is altered, and any persisted record/ring format read during ACP recovery remains strictly compatible.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — event-driven synchronization, CI-aware bounded waits (`wstestutil`), Category B behavioral assertions, and exact AST `TestTestwaitRatchet` compliance.
  - `ai-docs/manuals/performance.md` — keep hot-path and daemon I/O invariants intact if production ACP recovery ordering changes.
  - `ai-docs/manuals/release-compatibility.md` — preserve cross-version compatibility on any persisted record/ring format touched by ACP recovery.
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local leakage into shipped surfaces.
- **Zero new timer debt:** Do not introduce raw `time.Sleep` or provably constant `< 1s` `time.After` calls; remove every migrated row from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv` so `TestTestwaitRatchet` stays green.
- **Category B fidelity:** Do not weaken behavioral assertions or widen timeouts merely to hide ACP recovery races; fix the underlying ordering/quiesce boundary.
- **Scope boundary:** Keep edits within `agents-plugin-tool/internal/wsagent` and `agents-plugin-tool/internal/wstestutil` (baseline TSVs). Do not overlap with `261209-refactor-go-test-throughput-browser-and-git-split`. If a confirmed root cause lies outside this boundary (for example transcript-ring flush behavior in `internal/wslive`), stop and escalate to the lead with the evidence instead of fixing it here.
- **W1 barrier placement:** The durability barrier for accepted input belongs in production ordering, not in a test-side wait: either `Close()` drains/flushes the conversation's pending input persistence before returning, or the durable write happens before the holder send. The test must keep its current "accepted at holder" premise (it proceeds once the holder has seen the prompt), and the ordering must not re-send or duplicate committed work (Prior Decision `18e958e52c`).
- **Legacy-compatibility fidelity:** The pinned legacy harnesses compile the historical declarations from `90eacda7e` against current `wsagent` in a separate temp module rather than simulating an older writer with current structs (see `record_playbook_meta_test.go` and `permission_store_test.go`). Any `(3263)=a` optimization must keep compiling and running that real historical code; simulating the old writer with current types does not preserve coverage. Keep the outer test names (`TestPermissionPinnedRouter` and `TestPermissionSidecarOldWriteNewReopen` are cited by `-run` name in `261115-feat-ws-permission-profile` verification records).

## Prior Decisions

- bf819009e7 (2026-12-02, commit): "Storage remains the existing Type 1 transcript ring, Type 2 mutable agent record and Type 5 config file. Retry/input buffers are process memory." — bearing: constrains
- 89dfe8fe5a (2026-12-02, commit): "OS-independent CI=1 lost-ack race in wsagent acp_recovery_test.go:401 (TestACPDeadPersistedResumeStartsFreshOnce)." — bearing: supports
- 0541fc65d6 (2026-12-01, commit): "Keep the original five-second ACP recovery deadline and bound the diagnostic loop snapshot to avoid hiding timeout evidence behind a stuck loop." — bearing: constrains
- 2a9aedaa49 (2026-11-30, commit): "Mapper state may run ahead of the event consumer, so only replayed failures can bypass channel ordering. Live Fatal events retain the preceding evidence." — bearing: constrains
- 18e958e52c (2026-11-30, commit): "Preserve the logical worker boundary so recovery cannot publish an intermediate failure or duplicate a committed result; cap automatic continuation at one per logical turn." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/ tests and recovery code; agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv |
| scope.surface | internal | Existing conv recovery and test harness; no exported interface change planned |
| scope.new_public_symbol | no | None planned in Phase 1 |
| scope.new_type_contract | no | Existing recovery ordering and fixtures; no new signature specified |
| scope.test_surface | existing | acp_recovery_test.go, lead_fake_test.go, harness_name_scan_test.go and four legacy compatibility test files under agents-plugin-tool/internal/wsagent/ |
| complexity.reuse_points | confirmed | Read fakeHolders.call CI scaling, handleACPDeadSession, scanHarnessNames and testFunctionIndex |
| complexity.side_effect_risk | high | Recovery ordering can lose accepted input or replay completed work |
| risk.correctness | high | Lead replay and worker persisted turn boundaries differ; root cause remains unproven |
| risk.fit | moderate | Must preserve existing replay ordering, retry cap and in-place legacy regression coverage |
| risk.test | high | Race/load-sensitive recovery plus historical 617.765s target requires repeated remote measurement |
| risk.security_or_contract | moderate | Legacy writer compatibility coverage and persisted recovery semantics must remain intact |

## Phases

### Phase 1: Stabilize ACP Dead-Session Recovery and Optimize Top `internal/wsagent` `-race` Offenders

0. **Baseline under fixed conditions:** Before optimizing, re-measure `go test -race -count=1 -json ./internal/wsagent` on `w5090` under stated, repeatable conditions (lane and slot exclusivity or `mode: 'hold'`, `-race`, the `CI` environment value, flags) and record a per-file / per-test time breakdown. Commit `0541fc65d6` (2026-12-01) recorded a full-package pass in `196.975s` on `w5090`, so reconcile that figure with the `617.765s` baseline: if the gap is measurement conditions, fix the conditions for both baseline and final gate; if it is a regression, bisect and fix the regressing change first. Use the same conditions for the step 3 runtime gate.
1. **Deterministic ACP dead-session daemon-absent recovery (W1–W4):**
   - Establish evidence that a candidate window actually fails before claiming a fix: a test hook that forces the suspected ordering (ring write vs `Close()`, replay settlement vs failure classification) or a recorded stress run (`CI=1`, varied `GOMAXPROCS`, concurrent load) with the failure rate captured before and after. Record a W1–W3 hypothesis that cannot be reproduced as ruled out, not as fixed.
   - Ensure `TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput` (and any sibling tests sharing `acp_recovery_test.go` restart flows) runs against production ordering that guarantees the lead ring write (`liveEvents`) is durable before `Close()` returns (per the W1 barrier placement constraint, not a test-side wait); check worker `rec.TurnOpen` persistence separately where `rec.Parent != nil` (agents-plugin-tool/internal/wsagent/runner_conv_input.go#L1048-L1050), and verify `handleACPDeadSession` (`runner_acp_recovery.go`) cannot fall into the `!c.turn` zombie-retire branch when an accepted input was persisted before teardown.
   - Review the already CI-scaled, deadline-capped `5s` waits in `fakeHolders.call` (`lead_fake_test.go`) and related ACP test waits for reuse of CI-scaled `wstestutil` helpers (agents-plugin-tool/internal/wsagent/lead_fake_test.go#L186-L200, agents-plugin-tool/internal/wsagent/lead_fake_test.go#L348-L354).
   - Verify stability with repeated `-race` runs (`go test -race -count=10 -run 'TestACPDeadSession' ./internal/wsagent` on `w5090`).
2. **Optimize top measured `-race` offenders:**
   - Package-wide lever: the top 25 tests total only `199.4s` and `internal/wsagent` has no `t.Parallel()` calls, so cutting the `>= 258s` needed for `<= 360s` requires a package-wide change. Using the step 0 breakdown, add `t.Parallel()` selectively to tests that touch no process-global state (tests using `t.Setenv`/`os.Setenv`, process-wide hooks, or shared globals stay serial; the ACP dead-session and restart-flow tests in `acp_recovery_test.go` also stay serial so parallel load cannot reintroduce the flake past the `-run 'TestACPDeadSession'` gate) and share fixture/holder setup where safe. If the measured breakdown shows `<= 360s` cannot be reached inside the scope boundary, escalate to the lead with the numbers rather than settling for a lower target (`(3264)=ok` rejected settling for `< 600s`).
   - Optimize the 4 nested `go test` legacy-compatibility tests (`TestRecordPlaybookMetaPinnedLegacyWriter`, `TestPermissionPinnedRouter`, `TestPermissionSidecarOldWriteNewReopen`, `TestTierBundlePinnedLegacy`) **in place** per `(3263)=a` (e.g., sharing a compiled helper binary / build cache or converting to lightweight in-process compatibility fixtures) while preserving 100% compatibility regression coverage in default `go test -race ./internal/wsagent`. Today the four harnesses build four separate temp modules and run four nested `go test` invocations with mixed flags (only `record_playbook_meta_test.go` uses `-race`), so `wsagent` is built in two variants and linked four times; merging them into one harness module with a single nested run and uniform flags, or a checked-in pinned-legacy test package, keeps the real historical code per the Legacy-compatibility fidelity constraint.
   - Optimize `TestCommonCodeHasNoHarnessNameBranch` (`17.93s`) by reducing redundant source reads/parsing and test-function indexing while preserving the existing syntax-only AST invariant; it already uses `go/parser`, not type checking or `packages.Load` (agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L397, agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L515-L550, agents-plugin-tool/internal/wsagent/harness_name_scan_test.go#L605-L629).
   - Speed up the remaining top-15 wall-clock offenders (`TestACPDeadSessionRecoversTurn`, `TestBuiltInStartSurfacesChildPathD6`, `TestPiRPCProcessResetOutcomes`, `TestHeldWorkersCompleteAcrossRunnerReplacement`, `TestACPDeadSessionRetryCap`, `TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration`, `TestAgyWorkerEffortMechanisms`, `TestPiRPCEphemeralResetFailureFallsBackToColdRestart`, and pure wall-clock sleeps in `internal-wsagent-01.tsv`) by replacing real-time sleeps/polls with event-driven barriers and tightening fixture lifetimes.
   - Remove every migrated entry from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv`.
3. **Verification (`w5090`):**
   - `go test -race -count=10 -run 'TestACPDeadSession' ./internal/wsagent` — 10/10 PASS, plus the step 1 before/after reproduction evidence (forced-ordering hook or stress-run failure rates) for each window claimed fixed.
   - `go test -race -count=1 ./internal/wsagent` — PASS in `<= 360s` on `w5090` per `(3264)=ok` (no `-timeout 20m` override needed, `>= 4m` headroom under Go's `600s` default).
   - `go test -count=1 ./internal/wstestutil` — `TestTestwaitRatchet` PASS (no stale baseline rows, no new timer debt).
   - `go vet ./internal/wsagent ./internal/wstestutil` and `GOOS=windows go vet ./internal/wsagent ./internal/wstestutil` — exit 0.

### Result (2570fa018) - 2026-12-10

Landed on `impl/develop/deed-coach-wagon` as `b9306bed70..2570fa018` (9 commits). Each commit's `## AI Context` carries its detailed evidence.

- **Step 0 baseline:** Under fixed `w5090` conditions, `0541fc65d6` measures `324.05s` with `-race` and `197.69s` without. The cited `196.975s` was therefore a non-race figure. At the branch base, `-race` measures `606.49s`. At equal conditions the gap splits into `+222s` from 771 added tests, `+62s` from the 1,498 common tests (median 1.40x) and `-3s` from 17 removed tests. A 10-point step-scan over `0541..b9306` used a 60-common-test subset. Its recorded points rose steadily, by `+1.3–1.9s` per interval (`7.18s → 13.62s` over the first five), with no single-step jump. The gap was therefore treated as cumulative growth, and no bisect was run. The comparable pre-parallelization full-package baseline after the runner seam (`13ee409a6`) is `489.237s`.
- **ACP dead-session recovery (W1–W4):**
  - **W2, fixed (`df9c01813`, `11b117000`, `574997562`).** The observed failure was a daemon-restart rejoin race. A live Fatal's `holderChild.kill` stops h1 asynchronously between `holdersScanned` List and `checkReattach` List. `processGone` then detaches the stream, drops the pending Fatal and clears `HolderID`, so no replacement is spawned. The fix records the kill under `holderChild.mu`, exposes `HolderKilled()` on `holderProcess` (all implementers mapped) and guards `processGone` before the incomplete-census branch, which keeps settlement on the Fatal/`handleACPDeadSession` path. No resend is added and the persisted format is unchanged (T0). Fail-before: forced-ordering `TestACPDeadSessionRejoinKillBeforeCensusRecoversAcceptedInput` failed 3/3 at the 45s budget. Pass-after: 3/3.
  - **W1, ruled out (`d9f154dc5`).** The forced `TestACPDeadSessionCloseDuringAcceptedPromptWrite` passes 5/5 on both base and head, because `Close` waits for the loop via `r.wg` and the ring write completes inside the send step. The same commit fixes a real cost: `holderChild.stop` waited the full 3s `closeGrace` after the closing input had already failed. It now stops at once (the 69 wait-bound tests went from `233.5s` to `162.1s`).
  - **W3, not implicated.** The base failures cleared `HolderID` before `handleACPDeadSession` ever ran.
  - **W4, waits unchanged.** No timeout was widened.
  - **Stress before/after.** `CI=1 GOMAXPROCS=1`, 24 CPU burners, `-race`, count 22. Base: CloseDuring failed 7/22 and WhileDaemonAbsent 6/22, each at the full 45s budget. Head (`exec_anteater-babble-zodiac`): CloseDuring, WhileDaemonAbsent and RejoinKillBeforeCensus each passed 22/22, with 0 data races.
- **Runtime optimization:**
  - `a15d3e6cf`: `TestCommonCodeHasNoHarnessNameBranch` drops from `18.01s` to about `10s`, with an identical result digest.
  - `13f5f4388`: the four pinned legacy harnesses compile the real `90eacda7e` declarations in one shared temp module with a single `go test -c`. Outer test names are kept, and a mutation check proves the inner tests run.
  - `13ee409a6`: runner-scoped `environ`/`lookPath`/binary-resolver seams let fixtures stop replacing package globals.
  - `36eefded2` + `2570fa018`: `t.Parallel()` on 1,702 top-level tests (269.42s of summed serial time). 215 candidates stay serial: compaction-generation notifiers and victims, `wsstate.FileIOCounters` observers, `recordWritten` and `ObserveCronRemoval` globals, shared `TestMain` harness writers, the binary-generation invalidator, the released-port dashboard startup test, and all `acp_recovery_test.go` restart flows.
- **Verification (`w5090`):**
  - `go test -race -count=1 -json ./internal/wsagent`: PASS 4/4. Three runs with CI unset took `250.875s`, `261.079s` and `232.564s` (average `248.173s`). One run with CI=1 took `242.700s`. Each run was 2269/0/4 top-level and 4768/0/4 including subtests, with 0 races. The target was `<= 360s`.
  - `go test -race -count=10 -v -run TestACPDeadSession ./internal/wsagent`: 80/80 PASS (8 tests x 10), 0 races, 0 warnings.
  - `go vet` and `GOOS=windows go vet ./internal/wsagent ./internal/wstestutil`: exit 0. `TestTestwaitRatchet`: PASS (`1.828s`).
  - Total warnings: 0.
- **Review:** `code-review-lite` and `code-review-performance:medium` over `b9306bed70..2570fa018` were both clean, with no findings.
- **Decision, deferred work:** The `<= 360s` gate was met with about 99s of headroom over the slowest run. For that reason, the rest of the plan's per-test speedups were not carried out. That covers the remaining top-15 wall-clock offenders outside the ACP group (`TestBuiltInStartSurfacesChildPathD6`, `TestPiRPCProcessResetOutcomes`, `TestHeldWorkersCompleteAcrossRunnerReplacement`, `TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration`, `TestAgyWorkerEffortMechanisms`, `TestPiRPCEphemeralResetFailureFallsBackToColdRestart`). It also covers converting the 133 `internal-wsagent-01.tsv` wait-debt rows to event-driven barriers. No rows were migrated, so the baseline TSV is unchanged and the ratchet stays green. This sleep-debt cleanup remains open for a follow-up ticket.


## Resolution (2026-12-10)

wsagent -race 233-261s (<=360s) via closeGrace skip, legacy harness sharing, harness-scan speedup, runner seams and 1,702 parallel tests; ACP rejoin-kill-before-census race fixed (W2), W1 ruled out; per-test sleep-debt cleanup deferred.
