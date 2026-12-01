# Phase 2 remaining sites: internal/wsagent

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsagent/spawn_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCommandTurnDoesNotAnswerAWaitForTheTextBehindIt | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestCommandTurnDoesNotAnswerAWaitForTheTextBehindIt: t.Fatalf("the command's turn answered the wait for the text: %+v", res). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsagent/startup_publication_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestStartForPublicationDefersProcesslessKickUntilServing | time.NewTimer(time.Until(wstestutil.Deadline(t, 0))) | 1 | B / bounded | Positive join helper uses the CI-scaled, test-deadline-clamped wstestutil.Deadline; NewTimer is stopped by helper cleanup. Retain B: receive result and report stop caller failure; timer form is justified by select value semantics. |
| TestKickStoreThenRecheckPreventsMissedWakeupOnServingClose | time.NewTimer(time.Until(wstestutil.Deadline(t, 0))) | 1 | B / bounded | Positive join helper uses the CI-scaled, test-deadline-clamped wstestutil.Deadline; NewTimer is stopped by helper cleanup. Retain B: receive result and report stop caller failure; timer form is justified by select value semantics. |

## internal/wsagent/stream_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExitedChildIsNotHeldByAGrandchildsStderr | time.After(streamWaitDelay + 3*time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| collect | time.After(15 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| awaitLine | time.After(15 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestStreamBlockingChild | time.Sleep(30 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |

## internal/wsagent/supervisor_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *supervisorEnv.tick | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("supervisor checks did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestSupervisorDropsVerdictAfterTurnSettled | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the worker turn did not settle"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/werk_compaction_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWerkCompactionCommitsAtBoundaryAndRestoresAuditCut | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the first turn never reached the model"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCompactionCommitsAtBoundaryAndRestoresAuditCut | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the summary never reached the model"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCompactionResumeUsesSeparateDurableTurn | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("first turn did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCompactionResumeUsesSeparateDurableTurn | time.After(werkCompactionWait) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("compaction never opened its continuation (%d model requests)", model.requestCount()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/werk_lead_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWerkLeadSteersAndInterrupts | time.After(10 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestWerkLeadSteersAndInterrupts: t.Fatalf("turn did not start: %+v", h.state(st.ID)). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestWerkLeadSteersAndInterrupts | time.After(4 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("turn did not start: %+v", h.state(st.ID)). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkLeadSteersAndInterrupts | time.After(4 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatalf("steer did not reach the model: %+v", h.state(st.ID)). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/werk_loop_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| nextWerkLoopEvent | time.NewTimer(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestWerkLoopIsolatesTurnPanicAndInterruptsAnotherSession | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("separate session did not reach the model"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkLoopCloseWaitsForAuditDrain | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestWerkLoopCloseWaitsForAuditDrain | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("Close did not finish after audit drained"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/werk_models_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| choicesWithPickers | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the picker listing never landed: %+v", answer). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSlowModelListDoesNotHoldChoices | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Error("the other harnesses were not listed"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if took := time.Since(start); took > 2*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestSlowModelListDoesNotHoldChoices | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Errorf("model list requests = %d, want 1", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if took := time.Since(start); took > 2*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsagent/werk_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWerkResumesActiveTurnAcrossRunnerReplacement | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no initial request"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkResumesPendingSteerOnTheOriginalTurn | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no initial model request"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkReconcilesSettlementAcrossDaemonReplacement | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the first turn did not reach the model"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkReconcilesSettlementAcrossDaemonReplacement | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the settled turn did not reach report delivery"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/worker_background_idle_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestClaudeWorkerBackgroundTaskKeepsItAlive | time.Sleep(400 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a worker with a running background task was stopped: process %v, tasks %d, ops %v", proc, bg, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestClaudeWorkerBackgroundWakeTurnReportsOnce | time.Sleep(400 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("reports = %+v, want one done report of the wake-up turn", reps). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestClaudeWorkerBackgroundTaskBlocksStaleRouteRestart | time.Sleep(400 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a rejoined worker with a running task was restarted: process %v, tasks %d, ops %v", proc, bg, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/worker_holder_recovery_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCodexGrandchildCompletionReachesConversationParentExactlyOnce | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("grandchild report did not start the parent successor: starts=%d parent=%+v child=%+v reports=%+v", gotStarts, h.record(parent), h.record(child), got.list()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyHeldTurnStartWritesTheRecordTwice | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("turn start wrote the record %d times, want 2", len(writes)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyHeldTurnStartWritesTheRecordTwice | time.Sleep(200 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("turn start wrote the record %d times, want 2", len(writes)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/worker_rejoin_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| testDowngradeRetirement | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a deliberate Stop relaunched the child for input queued during the retry: %+v, ops %v", rec, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWorkerMCPTokenWaitsForStartupRejoin | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. Elapsed comparison: if _, _, ok := h.runner.ResolveMCPToken("another-unknown"); ok &#124;&#124; time.Since(begin) > time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestWorkerMCPTokenWaitsForStartupRejoin | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s token's request never answered after the scan", name). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if _, _, ok := h.runner.ResolveMCPToken("another-unknown"); ok &#124;&#124; time.Since(begin) > time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsagent/worker_test_helpers_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| recoveryTokenCall | context.WithTimeout(context.Background(), 5*time.Second) | 1 | B / bounded | External/context budget for helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain explicit operation budget; no SLA assertion. |

## internal/wsagent/worktree_release_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| noTurnSent | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestCheckoutReleaseTellsMailClaimedBeforeHolderScan | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("released row = %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCheckoutReleaseTellsSendersOfMailHeldBeforeTheRelease | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the deferred refusal must reach the held mail's sender naming the worktree: %+v", tell). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/ws_managed_compaction_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitWSCompact | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", desc). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestTwoStageFallbackHardThresholdAndUsageLimitSuppression | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("quota timer did not fire during Stage 1"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestRotationResetsInFlightMCPCheck | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("old process did not start its MCP check"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestRotationResetsInFlightMCPCheck | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("replacement MCP check waited behind the retired process"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| awaitSummaryRequest | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("pool was not invoked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPooledSummaryRotationFallbackAndHold | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("summary blocked conv loop"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPooledSummaryCancellationAndInvalidation | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("rotation waiter leaked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
