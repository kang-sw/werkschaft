# Phase 2 remaining sites: internal/execjob

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/execjob/cancel_tree_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runSpawnChild | time.Sleep(60 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| runSpawnParent | time.Sleep(60 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |

## internal/execjob/execjob_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLongLargeAndAbort | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("abort did not become cancelled: %#v", aborted). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestHelperProcess | time.Sleep(6 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestHelperProcess | time.Sleep(30 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestResultWithContextEndsAWaitWhenTheContextEnds | time.AfterFunc(300*time.Millisecond, func() { at := time.Now() cancel() cancelledAt <- at }) | 1 | C / phase3 | AfterFunc cancels after 300ms; assertion measures cancellation-to-return against min(3s+baseline,5s). Phase 3: extract latency comparison, retain running-result and context cancellation correctness using an entered/cancel/join sequence. |

## internal/execjob/hosted_composer_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedConvertCommitsOneOutcome | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | OnConvert must publish ID before exit notice and exactly one notice afterward. B debt: drain notice admission after gated HolderGone; three sleeps do not prove notice suppression. |
| TestHostedConvertCommitsOneOutcome | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | OnConvert must publish ID before exit notice and exactly one notice afterward. B debt: drain notice admission after gated HolderGone; three sleeps do not prove notice suppression. |
| TestHostedConvertCommitsOneOutcome | time.Sleep(50 * time.Millisecond) | 2 | B / legacy-B | OnConvert must publish ID before exit notice and exactly one notice afterward. B debt: drain notice admission after gated HolderGone; three sleeps do not prove notice suppression. |

## internal/execjob/hosted_fence_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedStopOwnerWaitsForAnInFlightSpawn | time.After(200 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestHostedStopOwnerWaitsForAnInFlightSpawn: t.Fatalf("StopOwner returned while the spawn ran: %v", err). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestHostedJobStoppedBeforeItsHolderLaunchIsNotPrunedMeanwhile | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("job %s stopped before its holder launch: kept %v, row deleted %v", id, kept, dropped). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/execjob/hosted_hud_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPruneKeepsAUserStoppedJobThroughItsFirstNoticeAdmission | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for the first stop notice admission to start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/execjob/hosted_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedLateRunningRowNeverOverwritesTheEnd | time.Sleep(2 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("launch = %+v, %v", r.v, r.err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestHostedWindowExcludesApprovalAndRechecksTheLiveMode | time.Sleep(250 * time.Millisecond) | 1 | B / legacy-B | OutcomeDone after approval exceeds launch window, plus approval count/posture/denial assertions: B. Gate approval and holder exit with a timer seam; 250ms/30ms ordering is unjustified scheduler dependence. |
| TestHostedWindowExcludesApprovalAndRechecksTheLiveMode | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | OutcomeDone after approval exceeds launch window, plus approval count/posture/denial assertions: B. Gate approval and holder exit with a timer seam; 250ms/30ms ordering is unjustified scheduler dependence. |
| TestHostedRepeatedHolderEndsKeepTheCopyUntilADeleteSucceeds | time.Sleep(3 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: the exit copy went while the running row stays: %v", when, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestHostedEarlyHolderEndReadsTheJobUnderTheLock | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | HolderGone goroutine is joined, but 50ms sleep only hopes it reached job lock. B debt: expose entered/read boundary before releasing launch. |

## internal/execjob/waits_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitExecResult | time.NewTimer(time.Until(wstestutil.Deadline(t, 0))) | 1 | B / bounded | Positive join helper uses the CI-scaled, test-deadline-clamped wstestutil.Deadline; NewTimer is stopped by helper cleanup. Retain B: receive result and report stop caller failure; timer form is justified by select value semantics. |
