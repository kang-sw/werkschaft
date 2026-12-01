# Phase 2 remaining sites: internal/wsagent

See [review index](phase2-remaining-index.md) for scope, identity and dispositions. Each row is one AST call occurrence, including all build constraints.

## internal/wsagent/account_slot_live_boundary_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestQueueHarnessAccountSlotMidFanoutLiveBoundary | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("A did not reach the mid-fan-out barrier"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestQueueHarnessAccountSlotMidFanoutLiveBoundary | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("A fan-out did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/account_slot_phase2_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitSlotRecord | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s = %+v", desc, rec). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCodexSlotQueuedBoundaryColdRestart | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("mid-turn auto-compaction tore down early: starts=%d", len(starts)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestQueueHarnessAccountSlotFanOut | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("worker1 never started process/session"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/account_slot_phase3_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPhase3Claude2aSuccess2bFallbackAndQueuedColdRestart | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("mid-turn native auto-compaction tore down process early: starts=%d", len(starts)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/acp_recovery_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitDeadACPReplacement | time.After(time.Second) | 1 | B / bounded | Best-effort failure diagnostics only: 1s limits copying loop-owned state after recovery already failed; it makes no ordering or absence assertion. |

## internal/wsagent/agent_collection_quota_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCollectionQuotaAfterManualReleaseKeepsLegacyPark | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("exhaustion report did not reach its routing step"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/agent_collection_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCollectionSealsBeforeStartingItsTimeout | time.After(1100 * time.Millisecond) | 1 | B / split | Enrollment/deadline state and mail release are B. Phase 3: isolate time.Since(sealed)<1s measurement; use a clock seam for seal/deadline arithmetic. Elapsed comparison: if time.Since(sealed) < time.Second &#124;&#124; hold.Held() {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCollectionSealsBeforeStartingItsTimeout | time.After(3 * time.Second) | 1 | B / split | Enrollment/deadline state and mail release are B. Phase 3: isolate time.Since(sealed)<1s measurement; use a clock seam for seal/deadline arithmetic. Elapsed comparison: if time.Since(sealed) < time.Second &#124;&#124; hold.Held() {. Default correctness stays; Phase 3 reviews this comparison. |
| TestCollectionEarlyReportSurvivesSlowEnrollmentAndClose | time.After(5 * time.Second) | 1 | B / split | Blocked last admission and held early report are B. 1100ms quiet interval is not proof of dispatch absence; retain the admission gate and drain routing before checking. |
| TestCollectionEarlyReportSurvivesSlowEnrollmentAndClose | time.After(1100 * time.Millisecond) | 1 | B / split | Blocked last admission and held early report are B. 1100ms quiet interval is not proof of dispatch absence; retain the admission gate and drain routing before checking. |

## internal/wsagent/agent_expiry_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestChildWaitingPastItsExpiryIsDeletedDeepestFirst | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a child was deleted before its expiry"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestChildWaitingPastItsExpiryIsDeletedDeepestFirst | time.Sleep(200 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("the card = %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestChildWaitingExpiryRestartsOnActivity | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a child active a day ago expired"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestChildWaitingWithAnAwakeDescendantIsKept | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a waiting child with an awake descendant was deleted"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agent_hosted_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRefusedWakeUnderAHostedLead | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a refused wake launched %d", n-launches). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgentChildMissingPermissionRecordFailsClosed | time.Sleep(80 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("child without permission.json launched %d processes", n-starts). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agent_prompt_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgentChildOfAGoneParentIsRefusedAtItsNextStart | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a refused start launched %d", n-starts). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agent_tools_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestRefusedWakeKeepsTheMailAndTellsTheSenderOnce | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the refused child = %+v", st). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agy_lead_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyWorkerReattachWaitsForPromptResponse | time.Sleep(3 * tc.quiet) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("worker turn ended during %s: reports=%+v open=%v", tc.name, reports, h.record(id).TurnOpen). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyWorkerCompactionPromptSurvivesReattach | time.Sleep(3 * quiet) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("compaction prompt settled during quiet: reports=%d status=%s", count, status). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agy_same_harness_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyWorkerRejoinRetriesAFailedStopFromTheHeartbeat | time.Sleep(200 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for if st := h.state(id); st.Error != wantAgyCrossHarnessRefusal &#124;&#124; st.Process &#124;&#124; st.Status != StatusClosed {. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/agy_stall_cutoff_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyFrameTraceMarkerNeverDelaysTheInterrupt | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no capture_note"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAgyFrameTraceMarkerNeverDelaysTheInterrupt | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the conversation's loop waits on the blocked capture_note"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/agy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyMapperUnsolicitedAndRejoinTurnsAlwaysClose | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("wakeTimer did not fire for unsolicited burst"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAgyMapperUnsolicitedAndRejoinTurnsAlwaysClose | time.After(time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("wakeTimer did not fire after approval completed"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAgyMapperUnsolicitedAndRejoinTurnsAlwaysClose | time.After(time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("replayed burst stayed wedged after ReplayDone"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAgyReattachedTurnStaysOpenDuringHostedThoughts | time.NewTicker(quiet / 10) | 1 | B / legacy-B | Legacy polling for t.Fatalf("turn settled during thought-only activity: %+v", ev). B: signal each completed iteration or use bounded helper polling; Stop ticker and join producer before store cleanup. Tick without stoppable ownership needs replacement. |
| TestAgyReattachedTurnStaysOpenDuringHostedThoughts | time.After(2 * quiet) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestAgyMapperBackgroundTasksAndWakeupTurn | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("wakeup turn with IsDaemon wedged (wakeTimer never fired)"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/agy_watchdog_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyModelWaitWatchdogPausesForPendingDaemonTool | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("pending daemon tool triggered %d interrupts", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyModelWaitWatchdogFailureDoesNotRetryPendingToolOrApproval | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("failure while %s waiting started %d timers", wait, started). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyModelWaitWatchdogActivityResetsTimer | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the replaced interval triggered %d interrupts", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyModelWaitWatchdogUserActionCancelsBackoff | time.Sleep(40 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s allowed a delayed continue: %d queued", action, queued). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyModelWaitWatchdogSendWinsReadyBackoffRace | time.Sleep(40 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("race winner prompt = %q", sent). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAgyHostedThoughtPulseKeepsModelWaitAlive | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("pulse %d allowed %d watchdog interrupts", interval, got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/audit_agy_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestAgyAuditCapture | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("capture did not drain"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/audit_capture_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| *auditRig.end | time.NewTimer(10 * time.Second) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestAuditStreamEndFlushIsNotCoveredByItsOwnBoundary | time.Sleep(time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("capture never finalized the last kept line"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditControlReserveExhaustionNeverBlocks | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the holder reader blocked on a full control reserve"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestAuditOverflowedDetachFollowsItsQueuedAttach | time.Sleep(10 * auditFenceWait) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("overflow = %+v, want only connection %d's detach", over, conn). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| waitUntil | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s", what). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestAuditCapturePinHeldUntilRunDrainsAndFinalizes | time.Sleep(15 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("pins dropped to %d on closeAudit before run finished finalizing", got). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/audit_pirpc_capture_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| piAuditCapture | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("capture did not drain"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/audit_werk_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| runWerkSession | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for helper returns/blocks for caller assertions; inspect callers before changing its contract. Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/child_sleep_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| stillOpen | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: %s closed", why, id). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestFinishedWorkerSleepsAfterItsReportAndSendWakesIt | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a wait made before the finish = %+v", res). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestHeldTurnKeepsAWorkerAwakeUntilItsChildReports | time.Sleep(1500 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a worker whose turn is held for its child slept"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestSendRacingAFinishIsNeverLost | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("round %d: the follow-up's turn = %q", i, text). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/children_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| noLeadReport | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("%s: the lead got %d reports: %+v", why, n, got.lead()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| noSend | time.After(60 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestParentWaitIsTheReportsDelivery | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a waited report is not steered too: %q", steered). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestReportToAClosedParentStays | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the report stays in the child's record: %+v", rec.PendingReports). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestWaitTakesATurnThatSettlesRightAfterItsCheck | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the parent's wait answered after %v: it missed the settle", took). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if took := time.Since(start); took > timeout/2 { / if took := time.Since(start); took > timeout/2 {. Default correctness stays; Phase 3 reviews this comparison. |
| TestRestartSettlesTheCutTurnBeforeTheNextStarts | time.Sleep(60 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("the cut turn's report = %+v", rep.Result). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/claude_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestClaudeBackendStart | time.Sleep(5 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("the stand-in claude never finished writing its records"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/codex_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCodexInstalledAcceptance | time.Sleep(100 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for %s\n%s", what, h.log.String()). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/compaction_recovery_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestGracefulDrainCompletesDispatchedCompaction | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("shutdown did not finish"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWorkerResumeCompactionSurvivesDaemonRestart | time.Sleep(50 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("parent received held pre-compaction message across restart: %+v", reps). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/compaction_slot_integration_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPooledSummarySlotNowWaitsOutsideLoop | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("slot API blocked conv loop"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPooledSummarySlotNowWaitsOutsideLoop | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("slot API did not complete"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPooledSummaryProcesslessPendingSlot | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("restart blocked"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/compaction_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompactionIsNotIdleTimeoutEligible | time.NewTimer(time.Hour) | 1 | B / split | Hour timer is a sentinel inspected/stopped by compactEvent; assertion checks idle pointer and eligibility, not elapsed hour. Retain B timer fixture with explicit Stop cleanup. |
| TestCompactionRestoreBundleLeadAndChildFreshExactlyOnce | time.Sleep(30 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("duplicate child compact end rendered again: %+v", calls). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompactionWorkerAdvisoryPreservesHeldResult | context.WithTimeout(context.Background(), 5*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("parent wait during the advisory = %+v, %v", res, err). Retain explicit operation budget; no SLA assertion. |

## internal/wsagent/compaction_turn_cut_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompactCutDurableWorkerSettlesAfterContinuation | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("durable turn did not start"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompactCutDurableWorkerSettlesAfterContinuation | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("compact tool did not reach the hosted runner"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompactCutDurableWorkerSettlesAfterContinuation | time.After(werkCompactionWait) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("continuation retry was not attempted: %s", h.log.String()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestCompactCutDurableWorkerSettlesAfterContinuation | time.After(werkCompactionWait) | 2 | B / bounded | Positive completion watchdog: t.Fatalf("no durable continuation after %d model requests: %s", model.requestCount(), h.log.String()). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/companion_live_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionLiveNotifierCoalesces | time.Sleep(4 * debounce) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("a burst of 10 notifications ran %d rounds, want 1", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionLiveNotifierCoalesces | time.Sleep(4 * debounce) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("notifications during a round ran %d rounds in total, want 3", n). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestCompanionLiveNotifierStopsOnClose | time.Sleep(4 * debounce) | 1 | B / legacy-B | Legacy scheduling for t.Fatal("a closed runner armed a new round"). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/companion_persona_rotate_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestCompanionBrainPersonaRefreshAndRotateMidTurnAndCoalesce | time.Sleep(40 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("mid-turn persona switch rotated prematurely: procs=%d", len(procsMid)). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |

## internal/wsagent/conv_do_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestConvDoReturnsWhenTheCallbackExitsItsGoroutine | time.After(10 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("do stayed parked after its callback exited the loop goroutine"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/cron_seams_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| nextCronModelRequest | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("no Werk model request"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCronClaimSerializesWithConsentRevocation | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the runner bypassed the credential lock at the cron claim"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCronClaimSerializesWithConsentRevocation | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("revocation did not complete"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestWerkCronClaimSerializesWithConsentRevocation | time.After(5 * time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("the runner did not publish claim evidence"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/deadlock_regression_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestPageInputCallbackCallsOwnsLiveAndDashboardSessionNoDeadlock | time.After(3 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("PageInput deadlocked when write() called Index.Session / OwnsLive"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestPageInputCallbackCallsOwnsLiveAndDashboardSessionNoDeadlock | time.After(3 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("board-tagged HTTP message write deadlocked in PageInput -> inboxMu -> OwnsLive"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestOwnsLiveLockFreeAndTransitionContinuity | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatalf("%s: OwnsLive blocked", label). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestRMuReadersAndReserveSpawnWidthDoNotBlockOnContendedConvMu | time.After(2 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("awakeChildren / reserveSpawnWidth blocked on contended c.mu"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestRMuReadersAndReserveSpawnWidthDoNotBlockOnContendedConvMu | time.After(2 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("r.mu stalled while DurableSessions/descendants waited on contended c.mu"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/durable_close_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestFullQuitDrainsAdmittedWakeBeforeReturningFence | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the wake never reached the backend's session-identity write"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFullQuitDrainsAdmittedWakeBeforeReturningFence | time.After(75 * time.Millisecond) | 1 | B / legacy-B | Legacy observation window. Add an entered boundary and drain/acknowledge competing work before absence checks; preserve collection helper semantics. |
| TestFullQuitDrainsAdmittedWakeBeforeReturningFence | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the fence did not drain the admitted wake"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFullQuitDurableCloseFailureFencesStartsAndWakes | context.WithTimeout(context.Background(), 8*time.Second) | 1 | B / bounded | External/context budget for t.Fatalf("live count = %d, want idle and busy", count). Retain explicit operation budget; no SLA assertion. |
| TestFullQuitDurableCloseFailureFencesStartsAndWakes | time.After(5 * time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("the holder stop was not reached"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
| TestFullQuitDurableCloseFailureFencesStartsAndWakes | time.After(5 * time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("the daemon did not finish Full Quit"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |

## internal/wsagent/ephemeral_log_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff | context.WithTimeout(context.Background(), 40*time.Millisecond) | 1 | B / legacy-B | Legacy context budget for t.Fatalf("err = %v, want DeadlineExceeded", err). Keep correctness in current lane; deadline is a failure/cancellation bound, not an SLA. Short deadline can expire before admission: signal operation entry before cancellation and use a helper maximum; retain explicit deadline-error cases with a clock seam. |
| TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff | context.WithDeadline(context.Background(), time.Now().Add(80*time.Millisecond)) | 1 | B / legacy-B | Legacy context budget for t.Fatalf("schema violation misclassified under expired ctx: %+v", d1). Keep correctness in current lane; deadline is a failure/cancellation bound, not an SLA. Short deadline can expire before admission: signal operation entry before cancellation and use a helper maximum; retain explicit deadline-error cases with a clock seam. |

## internal/wsagent/ephemeral_pool_close_cancel_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| waitForMarkerFile | time.Sleep(10 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("timed out waiting for marker file %s", path). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Fatal("Execute did not unblock after pool.Close"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 2 | B / bounded | Positive completion watchdog: t.Fatal("Execute did not unblock after pool.Close"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 3 | B / bounded | Positive completion watchdog: t.Fatal("Execute did not unblock after pool.Close"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 4 | B / bounded | Positive completion watchdog: t.Fatal("Execute did not unblock after pool.Close"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 5 | B / bounded | Positive completion watchdog: t.Fatal("acp.Reset did not return promptly after ctx cancel"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.Sleep(25 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("AgyBackend.Start error = %v, want context.Canceled", err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |
| TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | time.After(time.Second) | 6 | B / bounded | Positive completion watchdog: t.Fatal("AgyBackend.Start did not return promptly after ctx cancel during MCP connect wait"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. Elapsed comparison: if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second { / if elapsed := time.Since(start); elapsed >= time.Second {. Default correctness stays; Phase 3 reviews this comparison. |

## internal/wsagent/ephemeral_pool_test.go

| Function | Call | Occurrence | Class / disposition | Reason / remaining work |
|---|---|---:|---|---|
| TestEphemeralPoolFIFOSerializationSameKey | time.Sleep(20 * time.Millisecond) | 1 | B / legacy-B | Legacy scheduling for t.Fatalf("call %d err: %v", i, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestEphemeralPoolFIFOSerializationSameKey | time.Sleep(20 * time.Millisecond) | 2 | B / legacy-B | Legacy scheduling for t.Fatalf("call %d err: %v", i, err). Next: fixture progress acknowledgement or bounded polling; establish the competing boundary before absence checks. |
| TestEphemeralPoolAccountSlotResolutionDeadline | time.After(time.Second) | 1 | B / bounded | Positive completion watchdog: t.Error("credential resolution blocked caller cancellation/deadline"). Retain existing watchdog; adopt shared deadline when this independent fixture changes. |
