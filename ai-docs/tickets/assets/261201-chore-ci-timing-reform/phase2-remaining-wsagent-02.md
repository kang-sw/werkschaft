# Phase 2 remaining sites: internal/wsagent

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsagent/ephemeral_probe_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 45*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("claude call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 45*time.Second) | 2 | B / bounded | External/context budget for t.Fatalf("claude call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 60*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("codex call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 60*time.Second) | 2 | B / bounded | External/context budget for t.Fatalf("codex call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 60*time.Second) | 3 | B / bounded | External/context budget for t.Fatalf("agy call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 45*time.Second) | 3 | B / bounded | External/context budget for t.Fatalf("agy call %d: %v", i+1, err). Retain explicit operation budget; no SLA assertion. |
| TestEphemeralPoolRealCLIProbe | context.WithTimeout(context.Background(), 60*time.Second) | 4 | B / bounded | External/context budget for t.Fatalf("agy permission-confinement turn stalled or failed: %v", permErr). Retain explicit operation budget; no SLA assertion. |

## internal/wsagent/exec_hud_measure_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExecHUDStopAndReadsThroughProductionPaths | time.Sleep(2200 * time.Millisecond) | 1 | C / phase3 | 2200ms idle control requires background file activity before zero-I/O list/read/stop checks. Phase 3: split the real idle control; keep zero-I/O and stopped-state checks in default coverage. |

## internal/wsagent/exec_lifecycle_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExecWorkerReportHeldWhileItsJobRuns | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestExecWorkerReportHeldWhileItsJobRuns: t.Fatalf("the report went out while the job ran: %+v", res). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestExecWorkerReportHeldWhileItsJobRuns | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the report was not released once the job ended"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestExecBindReleasesReportsHeldBeforeBinding | time.After(300 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestExecBindReleasesReportsHeldBeforeBinding | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("binding did not release the held report"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestExecCloseWaitsForTheJobsToBind | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestExecCloseWaitsForTheJobsToBind | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the close did not go ahead once the jobs bound"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/exec_seams_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| takeExecResult | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("ApproveExec did not return"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestExecApprovalShowsWhatRunsAndStaysWithItsSession | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestExecApprovalShowsWhatRunsAndStaysWithItsSession: t.Fatalf("the call settled on another conversation's answer: %+v", r). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestExecApprovalFollowsTheLiveMode | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestExecApprovalFollowsTheLiveMode: t.Fatalf("a change to another prompting mode settled the call: %+v", r). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestAdmitCompletionWaitsForTheNextTurnWithoutASteer | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestAdmitCompletionWaitsForTheNextTurnWithoutASteer: t.Fatalf("the notice reached the running turn: %q", got). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsagent/fake_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *gate.awaitEntered | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no held call began"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| *fakeProc.nextSent | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("no turn was sent"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/finished_child_sleep_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRestartKeepsReleasedChildClosedAfterAdminDirRemoved | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a send woke the released worker"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestStartupClosesSleepingChildWhoseCheckoutIsGone | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a send woke the worker of a gone checkout"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestStartupKeepsSleepingChildWhoseCwdSubdirectoryIsMissing | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a missing subdirectory of a live checkout closed the worker: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFinishedHTTPMCPWorkerSleepsAcrossRestart | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a standalone restore turn for the sleeping worker: %+v", calls). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/harness_switch_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPooledSummaryHarnessSwitchDestinationAndSourceCeiling | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("switch waiter leaked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/heartbeat_summary_lock_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| stillBlocked | time.After(100 * time.Millisecond) | 1 | B / observation | Writer is held and contender signals its call boundary; 100ms samples a forbidden bypass because the lock API has no acquisition callback. Release-and-join cleanup is installed. |

## internal/wsagent/keep_awake_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestKeepAwakeCloseAndShutdown | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a late change after shutdown acquired: held=%v acquires=%d", held, acq). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestKeepAwakeSettingChangesApplyToLiveTurns | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("retried within one activation: held=%v acquires=%d (before %d)", held, acq, before). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_command_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLeadStopKeepsTheQueueWithoutARestart | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a stop starts no process and keeps the queue: state %+v, queue %+v, holder calls %v", st, rec.Queued, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_fake_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *fakeStream.drain | time.After(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| *fakeHolders.call | time.After(wait) | 1 | B / bounded | Positive completion watchdog: return fmt.Errorf("holder: %s was not answered within %s", name, wait). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| wait | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("timed out waiting for %s", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/lead_handoff_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLeadHandedToATerminalIsLetGo | time.Sleep(6 * h.opts.heartbeat) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: state %+v", when, st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_isolation_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *isolationBackend.next | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for lead launch"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/lead_lifecycle_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLeadRejoinDoesNotStallBehindALongReplay | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for the loop to drain the replay while status waits: sequence %d, want %d", seq, target). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLeadOrphanHolderIsEndedAfterTheFirstScan | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("holder calls = %v; %s is not a lead's", ops, other). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLeadRejoinWaitsForTheFirstScan | time.Sleep(6 * h.opts.heartbeat) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a process started before the first scan: record holder %q, holder calls %v", rec.HolderID, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLeadIdleStopWaitsForBackgroundTasks | time.Sleep(1600 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a background task keeps the process past the idle timeout: %+v, holder calls %v", st, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_recovery_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLeadMCPRestartsAtTheFirstIdlePoint | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a background task keeps the process: %+v, holder calls %v", st, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLeadMCPRestartsOnceForAServerThatNeverConnects | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a server that failed again without connecting restarts nothing more: %+v, holder calls %v", st, h.holders.opList()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_runner_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestLeadApprovalIsAnsweredOnce | time.Sleep(4 * actionGrace) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a waiting prompt is no unanswerable wait: %q", st.ActionNeeded). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestLeadMailClaimedDuringATurnTellsThePage | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("steered mail is not held: %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lead_takeover_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHandOffGivesTheSessionToTheTerminal | time.Sleep(4 * h.opts.heartbeat) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: the row was rewritten:\n got %+v\nwant %+v", when, got, row). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/lock_scope_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| returns | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s waited on the blocked path", what). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/mail_routing_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRefusedMailWakeKeepsTheMailAcrossARestart | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a refused wake started %d processes", n-starts). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMailResetsTheChildWaitingClock | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a child mailed a day ago expired"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/mcp_session_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| isClosed | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: helper returns/blocks for caller assertions; inspect callers before changing its contract. Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestMCPTokenIssueReissueAndVoid | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the waiting resolution failed"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMCPTokenIssueReissueAndVoid | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the waiting resolution never returned"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestMCPTokenVoidEndsAWaitingResolution | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a token voided before its start resolved"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestMCPTokenVoidEndsAWaitingResolution | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the void did not end the waiting resolution"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestClaudeWorkerMCPOverHTTP | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the stand-in claude never finished writing its records"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/native_subagent_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestNativeRowRAMReprobesAfterTheSummaryLock | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the publish never probed the process"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestNativeRowRAMReprobesAfterTheSummaryLock | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the publish did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/oneshot_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestOneShotTimeoutKillsProcessTree | context.WithTimeout(context.Background(), 30*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("err = %v, want the cancelled context", err). Retain explicit operation budget; no SLA assertion. Elapsed comparison: if took > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestOneShotTimeoutKillsProcessTree | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("err = %v, want the cancelled context", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if took > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestOneShotTimeoutKillsProcessTree | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("grandchild %d survived the timeout", pid). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if took > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestOneShotHelperProcess | time.Sleep(time.Minute) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestOneShotHelperProcess | time.Sleep(time.Minute) | 2 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |

## internal/wsagent/page_input_stream_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedPageInputDrainUpdatesStream | time.NewTimer(5 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |

## internal/wsagent/page_input_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestHostedPageInputDoesNotWaitForLoop | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("page send waited for the blocked conversation loop"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/park_race_regression_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestExpiryAbortsWhenParkedDescendantWakesBeforeCloseCascade | time.Sleep(150 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("expiry deleted active subtree: gone(%s)=%v gone(%s)=%v", a, gone(h, a), b, gone(h, b)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWatchParkedAfterUnparkDetachedStopDoesNotLeakOrBreakFuturePark | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("stale gen-1 WatchParked callback woke gen-3 parked child"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestExpiryCascadeFencesConcurrentChildSpawn | time.Sleep(25 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("expected expiry to complete"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestExpiryCascadeFencesConcurrentChildSpawn | time.Sleep(25 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Errorf("Send(%s): %v", rootID, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("child re-parked while unparkWithGen still held r.unparking[a]"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDirectSpawnSetPermissionLevelAndExpiryNoDeadlock | time.Sleep(25 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("expected expiry to complete after SetPermissionLevel"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/park_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| restartCounting | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestIdleConversationsRewriteNoRegistrationAndNotifyNothing | time.Sleep(600 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("without parking the waiting children stay resident"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestIdleChildParksAndRehydratesOnSend | time.Sleep(300 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a parked child's registration was rewritten"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/passive_board_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestBoardNoticeConcurrentAcceptedSendKeepsNewClose | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("send did not reach holder"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/passive_input_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPassiveHandStartsNoTurnAndRidesTheNextSend | time.Sleep(150 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a passive hand-off started a turn: %q", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/permission_runner_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPermissionConcurrentParentLoweringWorkerStart | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestPermissionConcurrentParentLoweringWorkerStart: t.Fatalf("parent lowering acknowledged during child start: %v", err). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestPermissionNativeParentLoweringWaitsForAdmission | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestPermissionNativeParentLoweringWaitsForAdmission: t.Fatalf("native parent lowering acknowledged during child admission: %v", err). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsagent/permission_store_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPermissionStoreRoundTrip | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for err = fmt.Errorf("partial or unexpected selection visible: %q", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestPermissionStoreRoundTrip | time.Sleep(time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Errorf("reader made only %d observations, want at least 3", observations). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/pirpc_ephemeral_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPiRPCProcessResetOutcomes | context.WithTimeout(ctx, 200*time.Millisecond) | 1 | B / bounded | External/context budget for t.Fatalf("Reset = %v, want deadline exceeded", err). Retain explicit operation budget; no SLA assertion. |

## internal/wsagent/pirpc_oneshot_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| pirpcOneShotStandin | time.Sleep(time.Minute) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestOneShotPiRPCContextEndKillsTheProcess | context.WithTimeout(context.Background(), 300*time.Millisecond) | 1 | B / bounded | External/context budget for t.Fatalf("err = %v, want the deadline", err). Retain explicit operation budget; no SLA assertion. Elapsed comparison: if took := time.Since(start); took > 10*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsagent/pirpc_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| pirpcStandin | time.Sleep(30 * time.Second) | 1 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| pirpcStandin | time.Sleep(30 * time.Second) | 2 | fixture / fixture | Child remains alive for PID/output observation and parent cancellation/kill-tree coverage; retain this blocker, with kill and join owned by its parent. |
| TestPiRPCProtocolRoundTripAndControls | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for agent_settled"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiRPCProtocolRoundTripAndControls | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for post-settlement get_session_stats"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiRPCFollowUpAndAbortDuringActiveTurn | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for TurnStart"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiRPCFollowUpAndAbortDuringActiveTurn | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for aborted agent_settled"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPiRPCChoicesProbeUsesNoBuiltinToolsAndCancelsCleanly | context.WithTimeout(context.Background(), 150*time.Millisecond) | 1 | B / bounded | External/context budget for t.Fatalf("probePiRPCChoices did not pass -nbt; log:\n%s", string(rawLog)). Retain explicit operation budget; no SLA assertion. Elapsed comparison: if elapsed := time.Since(start); elapsed > 5*time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsagent/quota_continuation_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *quotaProc.nextSend | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("timed out waiting for process Send"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| fireQuotaDuringWork | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("quota timer did not fire"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/quota_hop_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestQuotaHopDirectHealthyParentsAndReportShape | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("want exactly 1 report (no duplicate), got %d: %+v", len(reps), reps). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestQuotaHopDirectHealthyParentsAndReportShape | time.Sleep(50 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("want exactly 1 report to external lead, got %d", len(reps)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestQuotaHopStopsAtHealthyNonLeadSubWorker | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("non-lead sub-worker recipient must not get ws/cron hint:\n%s", msg2). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestQuotaHopAllExhaustedParksSurvivesNoInputKicksRestartAndFiresWithContinuation | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("restarted lead must not start a process before ResumeAt on parked reports alone"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestQuotaHopSuppressReportDeliveryHook | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("suppressReportDelivery must suppress exhaustion report: %+v", env.reportsFor(ext.ReplyID)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/restore_bundle_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRestartRestoreSleepingSessionWaitsForWake | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("sleeping restore rendered without a wake: %+v", calls). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/runner_durable_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| nextDurableInput | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no typed input reached the process"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestDurableRunnerRetriesWithSameIdentity | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestDurableRunnerRetriesWithSameIdentity: t.Fatalf("retry bound allowed another automatic submission: %+v", extra). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |

## internal/wsagent/runner_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestIdleTimeoutZeroNeverExits | time.Sleep(1200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("idle_timeout_seconds 0 should keep the process"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestInterruptTakesBackHeldAndStopsTurn | time.After(50 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestFailingSendRestartsOnceAndStops | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for if n := h.backend.startCount(); n != 2 &#124;&#124; st.Process &#124;&#124; st.Held != 1 &#124;&#124; !strings.Contains(st.Error, "send turn") {. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFailingSendRestartsOnceAndStops | time.Sleep(200 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("a spent retry is not armed again by a failed send: %d starts, state %+v", n, h.state(id)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/safe_stop_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestSafeOnlyStopRefusesOverlappingDescendantTransitions | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("contended safe-only stop: status %d, body %s", rec.Code, rec.Body). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestSafeOnlyStopAllowsUnrelatedLeadContention | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("safe Stop waited on a separate lead"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| testReleasedWorkerDelete | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("release did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/snapshot_io_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFileOnlyTrailingStreamFlushWithinWindow | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("trailing stream update did not flush within throttle window"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFileOnlyContinuousBurstStaysThrottled | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("trailing burst update did not flush within throttle window"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/spawn_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestWaitWaitsForTheTurnAfterTheLastSend | time.After(100 * time.Millisecond) | 1 | B / legacy-B | Positive completion/error bound in TestWaitWaitsForTheTurnAfterTheLastSend: t.Fatalf("the turn before the held send answered the wait: %+v", res). Preserve receive value/closed-channel semantics and release/cancel before joining. Raw short budget remains: use Deadline/WaitSignal; this window is not a product SLA. |
| TestCloseReportsNothingAndEndsWaits | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a close ends a wait as closed: %+v", res). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCloseReportsNothingAndEndsWaits | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a close ends a wait as closed: %+v", res). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestDaemonExitReportsTheCutTurnAsInterrupted | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a turn is reported once: %+v", got.list()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
