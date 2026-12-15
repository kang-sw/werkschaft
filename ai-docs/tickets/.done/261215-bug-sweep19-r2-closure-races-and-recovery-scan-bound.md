---
title: "스윕 19 R2 워크트리 삭제 종료 경합·펜스 롤백 가드 및 타임아웃 트랜스크립트 스캔 동시성 제한"
blocked-by:
  - 261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening
related:
  261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening: Sweep 19 R1 repair branch (impl/develop/thud-lash-cramp @ a4a5299cd586574e754ecba603831b51f60c4bca) targeted by this R2 follow-up
  261215-fix-parked-child-maybepark-worktree-release-race: originating worktree-delete race fix (92f44ec98edf)
  261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity: owns accepted disposition S19-C1 (TestBoardJSONGoldenParity)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7ac595a40acb6fdd
sage-review-completeness-reviewed: 7ac595a40acb6fdd
completed: 2026-12-15
---

# Sweep 19 R2: Worktree-Delete Shutdown/Close Races and Bounded Timeout Native-Discard Concurrency

## Background

Targeted re-review of Immediate Review Sweep 19 (`1c9bb73a624dac202fc4fedf1183ca5a08d0f35c..92f44ec98edf36720aa5acb81852c068ed02f7a6`) R1 repair commits (`e4501e603abf423279fbe04e705293db30edd314..a4a5299cd586574e754ecba603831b51f60c4bca` on cumulative branch `impl/develop/thud-lash-cramp`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md`) passed the declared full suite at `a4a5299cd586` and confirmed `S19-I1` and `S19-I3..I5` resolved (with `S19-C1` remaining assigned to Sweep 18 under the accepted disposition), but returned `Outcome — fix` for three Important findings (`S19-I2`, `S19-I6`, `S19-I7`) plus four same-subsystem minor cleanups.

Per the Immediate Sweep repair rule, these bounded repairs enforce already-settled contracts (`(4500)=a`, retained execution fences after committed worktree removal, and `ai-docs/manuals/performance.md` bounded filesystem concurrency) on cumulative branch `impl/develop/thud-lash-cramp` before re-running targeted `review-handler` (`Stamp: return`) and closing Sweep 19.

## Decisions

Inherited settled contracts from `261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening`, `261215-fix-parked-child-maybepark-worktree-release-race`, and `343e03236d45`:

- **Compatibility Tier — `T0 transparent`:** R1 stores the deletion signal and fence state only in memory (`runner_conv.go:52-64`, `04f91b25-01-findings.md:73`). Keep R2 coordination transient. Both versions write the same `Record` via `runner_durable.go:71-98` and can reopen each other's records via `runner_closed_cache.go:348-371` without migration or recovery. No MCP tool, `/mcp` hello, on-disk schema or manifest changes.
- **Persistence-before-shutdown obligation (`S19-I2`, `(4500)=a`):** Owner-confirmed `(4500)=a` permits temporary holderless residency ONLY after persistent post-removal closure write failure with bounded retries exhausted. A shutdown racing before the first write attempt (including an idle lead busy in a loop callback past the admission deadline, or shutdown intervening between committed removal and notification) never qualifies. Outstanding post-removal close obligations must be tracked from committed removal through handling and consumed before `Runner.Close` detaches, without running another attempt batch after write exhaustion.
- **Committed deletion fence retention against competing explicit close (`S19-I6`, `343e03236d45`):** Exec and web-research fences remain in effect after committed worktree removal. Rollback (`unfenceExec`) in a competing `CloseConversation` must be tied to the specific fenced incarnation and distinguish genuine revival (`handoff.go:473`), never lifting committed deletion fences when the queued worktree deletion has already removed the live owner.
  - **(4526) [announced]** Apply the same guard to descendant, expiry and session Move rollbacks. `343e03236d45` requires fences to survive committed removal regardless of which rollback runs. Only a genuine revival at `handoff.go:473` may lift those deletion fences.
- **Bounded timeout native-discard concurrency (`S19-I7`, `ai-docs/manuals/performance.md`):** The timeout-cleanup path must not launch unbounded simultaneous native transcript directory walks across many sleeping Claude/Codex siblings with distinct unshared native IDs. Bound or batch expensive native discard walks before acquiring per-conversation write locks while preserving the caller deadline and independent progress for responsive siblings.
  - **(4527) [technical]** Measure concurrent entries in a blocking discard fake that allows calls to overlap. Rejected: using `lifecycleDiscardBackend` unchanged because its mutex spans the entire discard (`native_discard_lifecycle_test.go:28-37`) and would hide unbounded concurrency.
- **Cumulative branch scope:** Base R2 on cumulative branch `impl/develop/thud-lash-cramp` (`a4a5299cd586574e754ecba603831b51f60c4bca`, where R1 is already `.done/`) plus this promoted ticket, keeping unrelated `develop` merges out of the R2 repair diff per Immediate Sweep re-review rules.
- **Out of scope:**
  - Pre-existing baseline `agents-plugin-tool/internal/wsagent/runner_events.go:1060` (non-durable explicit close marking a record closed despite a failed write).
  - Prior deferred follow-ups (`playwright_guard_test.go:77`, `lock-pool.ts:75`, `lock_wake_route_test.go:227`, `TestViewedPerformanceBrowser` baseline) and single-flake non-causal shard items (`TestMetaSessionPromoteRoute`, `TestGracefulDrainCompletesDispatchedCompaction`, `TestFlatDirectory1000Acquisitions`).
  - `S19-C1` (`TestBoardJSONGoldenParity`), owned by `261215-bug-sweep18-dashboard-compositing-motion-worker-and-golden-parity`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `rule.unified-test-wait-criteria` for every new or modified Go test: use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, preserve Go 1.23.0 compatibility (no `t.Context()`), and keep `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows.
- Respect `git_merge_size.go` file-size caps: existing files already above 40,960 B stay strictly under 81,920 B; files currently under 40,960 B stay strictly under 40,960 B.
- Every implementation commit must use `ws/git.commit` under `ticket-worker-elevated` so `WS-Agent:` trailers are preserved.
- **Cumulative repair branch target:** Dispatch on `impl/develop/thud-lash-cramp` with R1 (`a4a5299cd586574e754ecba603831b51f60c4bca`) and this promoted ticket present (R1 is `.done/` there; on `develop`, R1 remains in `ready/` until Sweep 19 merges). All code references below target the R1 snapshot (`a4a5299cd586`).

## Prior Decisions

- 261203-feat-harness-native-session-discard-and-slot-cleanup (2026-12-04, commit): "Discard children only after confirmed process/holder exit; retain failed and incomplete holder fences, and keep direct dead-binding streams protected until their event channel closes." — bearing: constrains
- 261212-feat-session-index-hot-archive-buckets-and-lazy-load (2026-12-15, Resolution): "Phase 1 (archive storage) and Phase 2 (rail Load More + gradual retention expiry) landed on impl/develop/step-badly-envy." — bearing: supports
- 261211-feat-session-rail-cross-workspace-move (2026-12-15, Resolution): "Session rail cross-workspace/worktree Move and Clone landed: backend migration engine with durable retirement tombstones, mailbox redirect, ambient identity notice, and the rail DnD/menu/modal UI." — bearing: supports
- 261215-fix-claude-http-mcp-empty-tools-and-recovery (2026-12-15, commit): "Exercise both roles with real Claude mapping and fake holder controls so a connected transport cannot hide tool eviction or grant a second automatic restart." — bearing: supports
- 261205-feat-retention-180d-usage-rollup-and-compaction-native-discard (2026-12-06, commit): "Capture the old binding inside the admitted callback immediately before retirement: the earlier rotation snapshot can miss a late SessionID event while a pooled summary waits." — bearing: constrains
- 261215-fix-parked-child-maybepark-worktree-release-race (2026-12-15, commit): "Keep OwnsLive and isAwake on the combined mirror while exposing closed-only state for deletion without blocking on publication." — bearing: constrains
- 261215-bug-sweep19-claude-mcp-recovery-and-worktree-close-hardening (2026-12-15, Decisions): "Only a holderless session whose disk closure write still fails after bounded retries may remain temporarily resident. A timeout alone never qualifies." — bearing: constrains
- 343e03236d45 (2026-12-09, commit): "Skip already closed incarnations because their loop may still be publishing registration; retain release and exec fences after successful removal, including closure timeout." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{worktree_delete,runner_conv,runner_conversation,runner_events_process,exec_lifecycle,dead_binding,runner_operations,session_migration_execute,handoff,exec_seams,web_research_runner,native_discard_lifecycle,claude_discard,codex_discard,native_discard_fs,runner_recovery}.go and *_test.go |
| scope.surface | internal | Unexported wsagent shutdown, fence rollback, admission, and discard-concurrency state inside internal/wsagent; exported Runner.Close, Runner.CloseConversation, Runner.ExecOwner, and Runner.RunWebResearch keep signatures |
| scope.new_public_symbol | no | None; all changes stay within existing internal/wsagent types, methods, and tests |
| scope.new_type_contract | no | None; preserves existing Runner, Record, DiscardSpec, ExecOwner, and WebResearchRequest signatures |
| scope.test_surface | existing | Existing internal/wsagent coverage in worktree_delete_test.go, mcp_init_tools_test.go, sibling_park_race_test.go, web_research_runner_test.go, and native_discard_lifecycle_test.go |
| complexity.reuse_points | confirmed | Reuses closeDeletedWorktree, letGo, unfenceExec, closeCascade, ExecOwner, CurrentTurnGen, fenceWebResearch, discardChildNativeSession, and nativeDiscardSpec |
| complexity.side_effect_risk | high | Touches shutdown detachment, worktree deletion close obligations, exec and web-research fence rollback, and bounded native transcript discard concurrency across c.wmu, c.mu, r.mu, and webResearch.mu |
| risk.correctness | high | Must close quit-vs-worktreeCloseC and pre-notification shutdown races without re-triggering exhausted writes, prevent non-revival unfenceExec or late ExecOwner/research admission, and preserve caller deadlines |
| risk.fit | moderate | Enforces settled (4500)=a, 343e03236d45 fence retention, and performance.md bounded walk concurrency within T0 and file-size caps (runner_conv.go 44,108 B, runner_operations.go 39,123 B) |
| risk.test | moderate | Requires deterministic -race tests for blocked-lead shutdown, pre-notification shutdown, competing explicit close vs deletion, and bounded peak discard concurrency using wstestutil waits |
| risk.security_or_contract | moderate | Preserves T0 compatibility, permanent deletion exec and web-research fences against delayed ExecOwner admission, and single-batch write exhaustion under (4500)=a |

## Phases

### Phase 1: Fix `S19-I2`, `S19-I6`, `S19-I7`, and Same-Subsystem Minors

Repair all three Important findings and four same-subsystem minor cleanups from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md` on cumulative branch `impl/develop/thud-lash-cramp` (`a4a5299cd586`).

1. **`S19-I2` — Consume pending post-removal close obligation before `Runner.Close` shutdown detaches:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/worktree_delete.go:192-225`, `runner_conv.go:903-904,984-986`, `runner_conversation.go:54`, `runner_events_process.go:438-457`.
   - Track the outstanding post-removal close obligation from committed worktree removal through handling (including leads and the window between committed removal and notification) and ensure shutdown (`Runner.Close` / `letGo`) consumes that obligation before detaching rather than flushing an open record and exiting on `quit`.
   - Do not start another attempt batch if bounded write retries were already exhausted under `(4500)=a`.
   - Add deterministic `-race` tests covering: (a) an idle lead blocked in a loop callback past the admission deadline where `Runner.Close` begins before the loop resumes, verifying durable closure persists on restart; and (b) shutdown intervening in the interval after committed removal and before notification.

2. **`S19-I6` — Tie competing `CloseConversation` rollback (`unfenceExec`) to the fenced incarnation:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/exec_lifecycle.go:667-678`, `worktree_delete.go:216-225`, `dead_binding.go:190-195`, `runner_operations.go:787,872-902,972-994,1205-1221`, `session_migration_execute.go:220-221,327-332`, `handoff.go:473`, `exec_seams.go:34-44`, `web_research_runner.go:100-104,157-180,209-224,428-441`.
   - Replace the check that relies solely on `liveOwners` in `unfenceExec`. Tie rollback to the fenced incarnation for root and descendant closes, expiry and session Move (4526). If queued deletion removes the live owner and the competing close returns an ended error, keep both fences intact. Preserve genuine revival (`handoff.go:473`).
   - Add a deterministic `-race` test where the queued worktree deletion wins against a competing explicit `CloseConversation`, verifying both exec and web-research fences remain active and a delayed `ExecOwner`/research admission for the retired owner is rejected.

3. **`S19-I7` — Bound concurrent native transcript discard walks on timeout cleanup:**
   - Sites (at `a4a5299cd586`): `agents-plugin-tool/internal/wsagent/worktree_delete.go:222-224`, `runner_conv.go:903-904`, `dead_binding.go:91-113`, `native_discard_lifecycle.go:14-69,92-95,127-129`, `claude_discard.go:18-43`, `codex_discard.go:21-38`, `native_discard_fs.go:182-198,233-255`.
   - Bound or batch expensive native transcript discard walks triggered by the timeout-cleanup path before acquiring per-conversation write locks so an admission or completion timeout across many sleeping Claude/Codex children with distinct unshared native IDs does not launch N overlapping directory walks simultaneously.
   - Preserve the caller's bounded admission deadline and independent progress for responsive siblings.
   - Add a deterministic `-race` test using more distinct unshared native IDs than the concurrency bound. Count concurrent entries before blocking in the fake (4527). Release the calls, verify eventual closure of all affected children and check the recorded peak against the bound across the whole run.

4. **Same-subsystem minor cleanups (`04f91b25-01-findings.md:61-64`):**
   - `agents-plugin-tool/internal/wsagent/mcp_init_tools_test.go:552`: copy loop state out of `c.do` and run test assertions on the test goroutine.
   - `agents-plugin-tool/internal/wsagent/runner_recovery.go:115`: qualify `mcpReported`'s comment for missing tools.
   - `agents-plugin-tool/internal/wsagent/runner_operations.go:962`: document the committed deletion exception to `closeCascade` rollback.
   - `agents-plugin-tool/internal/wsagent/sibling_park_race_test.go:91`: use passive `resident` lookups for final child and parent assertions so assertions cannot unpark them.

5. **Verification & pre-closure reviews:**
   - Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` for heavy Go checks):
     - `gofmt -l` clean on changed Go files and `git diff --check` clean
     - `go vet ./...` and `GOOS=windows go vet ./...`
     - `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/wstestutil/...`
     - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Run independent pre-closure review (`code-review-lite` + `code-review-performance:medium`), record `### Result`, and close to `.done/` on `impl/develop/thud-lash-cramp`.
   - Post-repair targeted `review-handler` (`Stamp: return`, `Retry: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/04f91b25-01-findings.md`) runs the declared full suite at the repaired head before closing Sweep 19.

### Result (09774e3215) - 2026-12-15

Implemented on `impl/develop/thud-lash-cramp` from `71ac469d91` with no intervening merges.

- `bd056e1b76` and `bac873ddc4` cover S19-I2. Shutdown reads the committed release under the same conversation lock held across removal. The loop consumes the closure once across ordinary, queued and shutdown handling. Tests cover an idle lead blocked past admission, shutdown before notification, durable restart with the checkout still present, and no second batch after three failed writes.
- `c9a3b89191` and `bac873ddc4` cover S19-I6. Each operation records the fenced incarnation and prior ownership. Rollback preserves prior fences across root, descendant, expiry, Move and failed removal. A separate lock serializes paired fence writes with genuine reopen outside `resumeMu`. Tests hold a queued deletion inside persistence until competing close reaches job shutdown, then check delayed hosted and research admission, ordinary rollback and revival.
- `44d24e9f1f`, `f024fb6efd` and `09774e3215` cover S19-I7. Each runner admits up to two deletion scans before the conversation write lock and releases capacity before persistence. An older discard stamp can become stale when closure changes the timestamp. The blocking fake counted five distinct native IDs once each, with peak overlap two and independent closure of a sixth child without a native ID.
- All four minor cleanups landed in `c9a3b89191` and `09774e3215`. The recovery test copies state before asserting, the final compaction checks use passive resident lookups, and comments clarify missing-tool recovery and the rollback exception. Coordination remains in memory under the T0 decision.

#### Verification

Go checks ran from `agents-plugin-tool/` with `WS_MCP_NAMESPACE` unset. Passing commands reported zero warnings.

- `gofmt -l` on all 16 changed Go files and `git diff --check 71ac469d91..09774e3215` were clean. All files met their caps, including `runner_operations.go` at 38,896 bytes and `runner_conv.go` at 44,233 bytes. No baseline rows changed.
- `go vet ./internal/wsagent`, `go vet ./...`, `GOOS=windows go vet ./...` and `go test -count=1 -v -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` passed.
- Focused `go test -count=1 -run '<selector>' ./internal/wsagent` passed for `^(TestDeleteIdleWorktree.*|TestWaitForWorktreeCloseCompletionTimeout)$`, `^Test(ExecClose|ExecStop|ExpiryCascade|DeleteIdleWorktree|ParkRace.*Delete|WebResearch|SessionMigration|Revive)` and `^Test(DeleteIdleWorktree|NativeDiscardLifecycle)`.
- `go test -race -count=3 -run '<selector>' ./internal/wsagent` passed for `^TestDeleteIdleWorktree(Shutdown|Competing|Fence)` and `^Test(DeleteIdleWorktree.*Discard|ClaudeMCPInitTwoTurnsWithBackgroundTasks|ParkRaceSiblingCompactOwnedChild)$`. The lead fixture uses a real temporary Git repository because the resolver rejected an empty Git directory during setup.
- `GOMAXPROCS=2 go test -race -count=5 -run '^Test(DeleteIdleWorktree(Shutdown.*|CompetingClose|FenceRollbackAndRevival|BoundedDiscard)|ClaudeMCPInitTwoTurnsWithBackgroundTasks|ParkRaceSiblingCompactOwnedChild)$' ./internal/wsagent` passed.

**The full-package race suite failed on all three runs.** `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/wstestutil/...` exited 1 on three runs at `09774e3215`. Each passed `wstestutil` and failed `wsagent`. No DATA RACE report appeared. Each failure log contained 33 compaction fixture warning lines (99 total).

1. `exec_counting-flounder-sprinkler` had Git child SIGSEGVs in `TestRestartKeepsReleasedChildClosedAfterAdminDirRemoved` and `TestClaudeLeadPromptCarriesTheWorkflowManual`. `TestAgyDefaultLeadPromptsAndBypassToggle` saw a pending replayed approval at `agy_bypass_test.go:178`.
2. The exact rerun `exec_provable-unshaven-void` panicked in `TestUnparkPostPublicationFanOutDirectBindsSessionlessChild`. A second unpark from Send closed the fixture channel again at `account_slot_regression_test.go:1680`.
3. With `GOMAXPROCS=2`, `exec_tribesman-retorted-plug` failed only in `TestAgyNativeRowsWaitForWatchdogContinue` on a Git child SIGSEGV during project resolution.

All five tests passed `go test -race -count=2 -run '<selector>' ./internal/wsagent` in isolation with selectors `^Test(RestartKeepsReleasedChildClosedAfterAdminDirRemoved|ClaudeLeadPromptCarriesTheWorkflowManual|AgyDefaultLeadPromptsAndBypassToggle)$`, `^TestUnparkPostPublicationFanOutDirectBindsSessionlessChild$` and `^TestAgyNativeRowsWaitForWatchdogContinue$`. The Git failures match the macOS Go 1.26.2 race-build symptom in `ai-docs/manuals/testing.md:402-421`. Home Main accepted the isolated and stress evidence, directed no further worker retries and retained the declared full suite for the post-repair targeted review. The unrelated fixtures were left unchanged.

#### Independent review

Both read-only reviewers covered `71ac469d91..09774e3215` and reported zero Critical, Important or Minor findings. The `code-review-lite` report is `d257768a-01-findings.md` and the `code-review-performance:medium` report is `18bf1322-01-findings.md` in the original findings directory. Home Main owns the post-repair `review-handler` run and merge decision.
