## internal/wsagent

| File | Fixture or entry | Short classification |
|---|---|---|
| account_slot_phase2_test.go | waitSlotRecord | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slot_phase2_test.go | TestCodexSlotQueuedBoundaryColdRestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slot_phase2_test.go | TestQueueHarnessAccountSlotFanOut | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slot_phase3_test.go | TestPhase3Claude2aSuccess2bFallbackAndQueuedColdRestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slot_restart_failover_test.go | TestReviewFinding5_PiRPCDefaultSlotDoesNotFallBackToActiveNamedSlot | Guarded at entry |
| agent_expiry_test.go | TestChildWaitingPastItsExpiryIsDeletedDeepestFirst | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_expiry_test.go | TestChildWaitingExpiryRestartsOnActivity | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_expiry_test.go | TestChildWaitingWithAnAwakeDescendantIsKept | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_hosted_test.go | TestRefusedWakeUnderAHostedLead | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_hosted_test.go | TestAgentChildMissingPermissionRecordFailsClosed | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_prompt_test.go | TestSpawnedWorkerKeyIsMintedForExplicitWorktree | Retained: local Git fixture/inspection; no binary build or browser |
| agent_prompt_test.go | TestAgentChildOfAGoneParentIsRefusedAtItsNextStart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_tools_test.go | TestRefusedWakeKeepsTheMailAndTellsTheSenderOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agent_worktree_test.go | releaseTestWorktree | Retained: local Git fixture/inspection; no binary build or browser |
| agent_worktree_test.go | TestWorktreeReleaseRefusesSpawnsThatResolveIntoIt | Retained: local Git fixture/inspection; no binary build or browser |
| agent_worktree_test.go | TestWorktreeReleaseCountsAChildRootedInANestedRepo | Retained: local Git fixture/inspection; no binary build or browser |
| agent_worktree_test.go | TestWorktreeActiveChildrenAndSpawnReleaseReservation | Retained: local Git fixture/inspection; no binary build or browser |
| agy_lead_test.go | TestAgyWorkerReattachWaitsForPromptResponse | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_lead_test.go | TestAgyWorkerCompactionPromptSurvivesReattach | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_same_harness_test.go | TestAgyWorkerRejoinRetriesAFailedStopFromTheHeartbeat | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogSilenceOffKeepsInBandRetry | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogPausesForPendingDaemonTool | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogFailureDoesNotRetryPendingToolOrApproval | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogActivityResetsTimer | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogUserActionCancelsBackoff | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyModelWaitWatchdogSendWinsReadyBackoffRace | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_watchdog_test.go | TestAgyHostedThoughtPulseKeepsModelWaitAlive | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| agy_worker_test.go | TestAgyWorkerLaunchApprovalAndResume | Guarded at entry |
| agy_worker_test.go | TestAgyWorkerEffortMechanisms | Guarded at entry |
| audit_capture_test.go | TestAuditRealHolderAttachReachesCapture | Guarded at entry |
| audit_capture_test.go | TestAuditRealHolderLineCutAcrossReads | Guarded at entry |
| audit_capture_test.go | runRealHolderCapture | Guarded at entry |
| audit_capture_test.go | TestAuditStreamEndFlushIsNotCoveredByItsOwnBoundary | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| audit_capture_test.go | TestAuditOverflowedDetachFollowsItsQueuedAttach | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| audit_capture_test.go | waitUntil | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| audit_capture_test.go | TestAuditCapturePinHeldUntilRunDrainsAndFinalizes | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| audit_werk_test.go | runWerkSession | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| child_sleep_test.go | stillOpen | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| child_sleep_test.go | TestFinishedWorkerSleepsAfterItsReportAndSendWakesIt | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| child_sleep_test.go | TestHeldTurnKeepsAWorkerAwakeUntilItsChildReports | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| child_sleep_test.go | TestSendRacingAFinishIsNeverLost | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| children_test.go | noLeadReport | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| children_test.go | TestParentWaitIsTheReportsDelivery | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| children_test.go | TestReportToAClosedParentStays | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| children_test.go | TestWaitTakesATurnThatSettlesRightAfterItsCheck | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| children_test.go | TestRestartSettlesTheCutTurnBeforeTheNextStarts | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| claude_test.go | TestClaudeBackendStart | Guarded at entry |
| claude_test.go | TestClaudeProcessControls | Guarded at entry |
| codex_live_test.go | TestCodexInstalledAcceptance | Guarded at entry |
| codex_live_test.go | codexLiveStdioChildren | Retained: local Git fixture/inspection; no binary build or browser |
| codex_worker_test.go | TestCodexWorkerLaunchAuthorityAndApproval | Guarded at entry |
| compaction_recovery_test.go | TestWorkerResumeCompactionSurvivesDaemonRestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| compaction_test.go | TestCompactionRestoreBundleLeadAndChildFreshExactlyOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_live_test.go | TestCompanionLiveNotifierCoalesces | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_live_test.go | TestCompanionLiveNotifierStopsOnClose | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_persona_rotate_test.go | TestCompanionBrainPersonaRefreshAndRotateMidTurnAndCoalesce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| ephemeral_pool_close_cancel_test.go | waitForMarkerFile | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| ephemeral_pool_close_cancel_test.go | TestEphemeralPoolCloseReturnsPromptlyOnHangingStart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| ephemeral_pool_test.go | TestEphemeralPoolFIFOSerializationSameKey | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| exec_hud_measure_test.go | TestExecHUDStopAndReadsThroughProductionPaths | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| fake_test.go | eventually | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| finished_child_sleep_test.go | TestRestartKeepsReleasedChildClosedAfterAdminDirRemoved | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| finished_child_sleep_test.go | TestStartupClosesSleepingChildWhoseCheckoutIsGone | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| finished_child_sleep_test.go | TestStartupKeepsSleepingChildWhoseCwdSubdirectoryIsMissing | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| finished_child_sleep_test.go | TestFinishedHTTPMCPWorkerSleepsAcrossRestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| keep_awake_test.go | TestKeepAwakeCloseAndShutdown | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| keep_awake_test.go | TestKeepAwakeSettingChangesApplyToLiveTurns | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_command_test.go | TestLeadStopKeepsTheQueueWithoutARestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_handoff_test.go | TestLeadHandedToATerminalIsLetGo | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_lifecycle_test.go | TestLeadRejoinDoesNotStallBehindALongReplay | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_lifecycle_test.go | TestLeadOrphanHolderIsEndedAfterTheFirstScan | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_lifecycle_test.go | TestLeadRejoinWaitsForTheFirstScan | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_lifecycle_test.go | TestLeadIdleStopWaitsForBackgroundTasks | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_recovery_test.go | TestLeadMCPRestartsAtTheFirstIdlePoint | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_recovery_test.go | TestLeadMCPRestartsOnceForAServerThatNeverConnects | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_runner_test.go | TestLeadApprovalIsAnsweredOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_runner_test.go | TestLeadMailClaimedDuringATurnTellsThePage | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_takeover_test.go | TestHandOffGivesTheSessionToTheTerminal | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mail_routing_test.go | TestRefusedMailWakeKeepsTheMailAcrossARestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mail_routing_test.go | TestMailResetsTheChildWaitingClock | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mcp_session_test.go | TestMCPTokenIssueReissueAndVoid | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mcp_session_test.go | TestMCPTokenVoidEndsAWaitingResolution | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mcp_session_test.go | TestMCPHelloIsTheLaunchersHello | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mcp_session_test.go | TestClaudeWorkerMCPOverHTTP | Guarded at entry |
| oneshot_test.go | fakeOneShot | Guarded at entry |
| oneshot_test.go | TestOneShotRoundTripNeutralCwd | Guarded at entry |
| oneshot_test.go | TestOneShotNonZeroExitIsError | Guarded at entry |
| oneshot_test.go | TestOneShotOutputCapIsError | Guarded at entry |
| oneshot_test.go | TestOneShotTimeoutKillsProcessTree | Guarded at entry |
| oneshot_test.go | TestOneShotHelperProcess | Guarded at entry |
| park_race_regression_test.go | TestExpiryAbortsWhenParkedDescendantWakesBeforeCloseCascade | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_race_regression_test.go | TestWatchParkedAfterUnparkDetachedStopDoesNotLeakOrBreakFuturePark | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_race_regression_test.go | TestExpiryCascadeFencesConcurrentChildSpawn | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_race_regression_test.go | TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_race_regression_test.go | TestDirectSpawnSetPermissionLevelAndExpiryNoDeadlock | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_test.go | restartCounting | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_test.go | TestIdleConversationsRewriteNoRegistrationAndNotifyNothing | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| park_test.go | TestIdleChildParksAndRehydratesOnSend | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| passive_input_test.go | TestPassiveHandStartsNoTurnAndRidesTheNextSend | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| permission_http_test.go | TestPermissionPinnedRouter | Guarded at entry |
| permission_store_test.go | TestPermissionStoreRoundTrip | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| permission_store_test.go | permissionLegacyDeclarations | Retained: local Git fixture/inspection; no binary build or browser |
| permission_store_test.go | TestPermissionSidecarOldWriteNewReopen | Guarded at entry |
| pi_history_test.go | TestRetiredPiRealHolderSurvivesStartup | Guarded at entry |
| pirpc_ephemeral_test.go | newPiRPCEphemeralPool | Guarded at entry |
| pirpc_ephemeral_test.go | TestPiRPCEphemeralResetKeepsOneProcessAndNoScratch | Guarded at entry |
| pirpc_ephemeral_test.go | TestPiRPCEphemeralBindsActiveSlotHomeAndInvalidateRebinds | Guarded at entry |
| pirpc_ephemeral_test.go | TestPiRPCEphemeralResetFailureFallsBackToColdRestart | Guarded at entry |
| pirpc_ephemeral_test.go | startPiRPCEphemeralProcess | Guarded at entry |
| pirpc_ephemeral_test.go | TestPiRPCProcessResetOutcomes | Guarded at entry |
| pirpc_oneshot_test.go | pirpcOneShotStandin | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| pirpc_oneshot_test.go | pirpcOneShotRegistration | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCRoundTripThroughMockExecutable | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCBindsDefaultHomeWhenUnset | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCBoundBackendUsesActiveSlotHome | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCUnboundBackendKeepsHostHome | Guarded at entry |
| pirpc_oneshot_test.go | TestRunnerRunOneShotBindsTheSlotsHome | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCFailureCarriesTheCLIsMessage | Guarded at entry |
| pirpc_oneshot_test.go | TestOneShotPiRPCContextEndKillsTheProcess | Guarded at entry |
| pirpc_test.go | pirpcStandin | Helper process/argv: launching parent fixture or entry guarded |
| pirpc_test.go | TestPiRPCProtocolRoundTripAndControls | Guarded at entry |
| pirpc_test.go | TestPiRPCFollowUpAndAbortDuringActiveTurn | Guarded at entry |
| pirpc_test.go | TestPiRPCChoicesCacheAndColdProbe | Guarded at entry |
| pirpc_test.go | TestPiRPCChoicesErrorPropagationFailTTLAndInvalidation | Guarded at entry |
| pirpc_test.go | TestPiRPCChoicesProbeUsesNoBuiltinToolsAndCancelsCleanly | Guarded at entry |
| quota_hop_test.go | TestQuotaHopDirectHealthyParentsAndReportShape | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| quota_hop_test.go | TestQuotaHopStopsAtHealthyNonLeadSubWorker | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| quota_hop_test.go | TestQuotaHopAllExhaustedParksSurvivesNoInputKicksRestartAndFiresWithContinuation | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| quota_hop_test.go | TestQuotaHopSuppressReportDeliveryHook | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| restore_bundle_test.go | TestRestartRestoreIdleLeadAndChildAfterReplay | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| restore_bundle_test.go | TestRestartRestoreSleepingSessionWaitsForWake | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| runner_test.go | TestIdleTimeoutZeroNeverExits | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| runner_test.go | TestFailingSendRestartsOnceAndStops | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| spawn_test.go | TestCloseReportsNothingAndEndsWaits | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| spawn_test.go | TestDaemonExitReportsTheCutTurnAsInterrupted | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| standin_test.go | standin | Guarded at entry |
| standin_test.go | lookPython | Guarded at entry |
| startup_publication_test.go | TestStartForPublicationDefersProcesslessKickUntilServing | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| stream_test.go | TestExitedChildIsNotHeldByAGrandchildsStderr | Guarded at entry |
| stream_test.go | startScript | Guarded at entry |
| stream_test.go | startBlockingStream | Guarded at entry |
| stream_test.go | TestStreamBlockingChild | Guarded at entry |
| stream_test.go | TestNonZeroExitIsFatalWithStderrTail | Guarded at entry |
| stream_test.go | TestFatalKillsTheChild | Guarded at entry |
| stream_test.go | TestScannerErrorIsFatal | Guarded at entry |
| stream_test.go | TestCloseEscalates | Guarded at entry |
| stream_test.go | TestRequestOutcomes | Guarded at entry |
| werk_models_test.go | choicesWithPickers | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| werk_models_test.go | TestSlowModelListDoesNotHoldChoices | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_background_idle_test.go | TestClaudeWorkerBackgroundTaskKeepsItAlive | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_background_idle_test.go | TestClaudeWorkerBackgroundWakeTurnReportsOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_background_idle_test.go | TestClaudeWorkerBackgroundTaskBlocksStaleRouteRestart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_holder_backend_test.go | TestWorkerBackendsAttachToExistingHolder | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_holder_recovery_test.go | TestCodexGrandchildCompletionReachesConversationParentExactlyOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_holder_recovery_test.go | TestAgyHeldTurnStartWritesTheRecordTwice | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worker_mcp_swap_test.go | TestHeldClaudeWorkerMCPAcrossDashboardReplacement | Guarded at entry |
| worker_rejoin_test.go | testDowngradeRetirement | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worktree_release_revival_test.go | holdRelease | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_release_test.go | releaseHarness | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_release_test.go | TestCheckoutReleaseTellsMailClaimedBeforeHolderScan | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worktree_release_test.go | wsgitAdminDir | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_release_test.go | TestCheckoutReleaseTellsSendersOfMailHeldBeforeTheRelease | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worktree_release_test.go | TestCheckoutReleaseReachesALegacyRecordWithoutCwd | Retained: local Git fixture/inspection; no binary build or browser |
| ws_managed_compaction_test.go | waitWSCompact | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |

## internal/mcp

| File | Fixture or entry | Short classification |
|---|---|---|
| dashboard_companion_test.go | TestCompanionStdioHandoff | Guarded at entry |
| dashboard_fingerprint_test.go | TestDashboardTopicTicketMoveInvalidatesTheBoard | Guarded at entry |
| dashboard_folder_cache_test.go | TestDashboardFolderIdleCPUFixture | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_gitinit_test.go | TestDashboardGitInitUnbornRailAndSpawnEligibility | Retained: local Git fixture/inspection; no binary build or browser |
| dashboard_history_images_test.go | TestDashboardHydratedHistoryRetainsImageInvalidation | Guarded at entry |
| dashboard_inbox_test.go | TestDashboardInboxDrainNudgesOnlyAfterClaiming | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_page_test.go | TestDashboardReadPageContacts | Guarded at entry |
| dashboard_page_test.go | TestDashboardBoardMemoKeysEveryBoardInput | Guarded at entry |
| dashboard_read_cache_test.go | TestDashboardReplyRegistryKeysTheBoardByWhatItShows | Guarded at entry |
| dashboard_sessions_test.go | waitForNudge | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_sessions_test.go | TestDashboardKeyOffAndKeyOnServersOnOneRoot | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_sessions_test.go | TestDashboardSessionScopeTuneOffUnregisters | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_sessions_test.go | TestDashboardFirstRegistrationPrunesExpiredEntries | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_topic_cache_test.go | TestDashboardBoardTopicCacheRetainsImageWatch | Guarded at entry |
| dashboard_topic_cache_test.go | TestDashboardBoardTopicCache | Guarded at entry |
| dashboard_topic_history_cache_test.go | TestDashboardTopicHistoryMemo | Guarded at entry |
| dashboard_validation_test.go | waitForDashboardValidation | Guarded at entry |
| dashboard_validation_test.go | waitForFileCacheValidation | Guarded at entry |
| drain_test.go | TestDrainEndsAnExecResultWaitAtOnce | Guarded at entry |
| dynamic_tier_router_test.go | Send | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dynamic_tier_router_test.go | TestDynamicTierRouterFallbackParityWithStaticResolution | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| git_commit_merge_test.go | newMCPCommitMergeFixture | Retained: local Git fixture/inspection; no binary build or browser |
| git_merge_test.go | runGitAllow | Retained: local Git fixture/inspection; no binary build or browser |
| git_merge_test.go | TestImplMergeTolerantWorktree | Retained: local Git fixture/inspection; no binary build or browser |
| hosted_env_paths_test.go | TestHostedGitLookupKeepsCallerExecutables | Guarded at entry |
| hosted_session_test.go | TestHostedFlagWaitsForTheRegistrationToNameAHarness | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| keep_awake_config_test.go | TestKeepAwakeConfigNotifiesTheDaemon | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_mail_test.go | TestLeadMailboxDeliversClaimedMailOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| lead_mail_test.go | TestWatchParkedExitsLoopWhenEmptyOnStopAndAfterFire | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_hosted_test.go | TestHostedLiveHandsSnapshotsOverInMemory | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | retryFS | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | waitFor | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestDashboardIntakeDebounceCoalescesABurst | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestDashboardIntakeCoalescesSubagentOnlyChangesLonger | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestDashboardOffWritesNothing | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestLiveWritesNudgeTheDaemon | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestDashboardSessionSourceTracksLiveStores | Guarded at entry |
| live_snapshot_test.go | TestDashboardTurnedOffStopsTheHeartbeat | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | TestDashboardRepoReadOncePerHeartbeat | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| live_snapshot_test.go | gitCmd | Retained: local Git fixture/inspection; no binary build or browser |
| live_snapshot_test.go | TestIntakeWarmCacheReadsNoKeyRecord | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mailbox_correspondents_test.go | TestMailboxLookupPeersRecencyOrderCapAndAutoExclusion | Guarded at entry |
| mailbox_runtime_test.go | exitedChildPID | Guarded at entry |
| mailbox_runtime_test.go | TestMailboxPresenceTickerRefreshesReclaimedDeadPIDRecord | Guarded at entry |
| mailbox_tools_test.go | TestRebindMailboxOwnerReclaimsDeadPIDRecord | Guarded at entry |
| mailbox_tools_test.go | TestRebindMailboxOwnerRebuildsReclaimedRecord | Guarded at entry |
| mailbox_wake_test.go | TestHostedMailboxSendPostsNoNudge | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| permission_exec_test.go | newWorkerFixture | Guarded at entry |
| permission_exec_test.go | gitIn | Retained: local Git fixture/inspection; no binary build or browser |
| permission_exec_test.go | TestReadOnlyWorkerExecAllowlist | Guarded at entry |
| permission_exec_test.go | TestReadOnlyWorkerChildArgvAndEnvironment | Guarded at entry |
| permission_exec_test.go | TestReadOnlyWorkerGitReadsDoNotRewriteTheIndex | Guarded at entry |
| permission_exec_test.go | TestNonReadOnlyExecLaunchesAreUnrestricted | Guarded at entry |
| permission_exec_test.go | TestReadOnlyWorkerMergeDiffWritesNoObjects | Guarded at entry |
| permission_exec_test.go | werkHelloEnvWorker | Guarded at entry |
| permission_exec_test.go | TestWerkReadOnlyWorkerResolvesGitFromHelloEnv | Guarded at entry |
| permission_exec_test.go | TestWerkReadOnlyLeadFailClosedAndWorkerAllowlistParity | Guarded at entry |
| pi_forward_test.go | waitStart | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| playbook_tools_test.go | initGitRepo | Retained: local Git fixture/inspection; no binary build or browser |
| server_exec_hosted_test.go | newHostedExecFixture | Guarded at entry |
| server_exec_hosted_test.go | waitExec | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| server_exec_hosted_test.go | TestExecHostedAgentlessOverride | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecNeedsTheTrustedBinding | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecModelLaunchRequiresCorrelationAndAuthority | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecRunAndShellForms | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecStdinModes | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecAsyncWriteTailListStopAndNotice | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecConversionInTheSameTurn | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecLegacyLaunchesReadToEOF | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecLegacyTimedReplyMatchesTheFileBackedShape | Guarded at entry |
| server_exec_hosted_test.go | TestHostedExecOldFileBackedRecordsStayReadable | Guarded at entry |
| server_exec_hosted_unix_test.go | TestHostedExecStopEndsTheJobsProcessGroup | Guarded at entry |
| server_exec_hosted_unix_test.go | TestHostedExecDetachedProcessIsOutsideTheGuarantee | Guarded at entry |
| server_stdio_exec_test.go | TestServeStdioDoesNotBlockToolsListBehindLongCall | Guarded at entry |
| server_stdio_exec_test.go | TestExecToolsListNoAgentAndMCPFlow | Guarded at entry |
| server_stdio_exec_test.go | TestExecMCPRunningLargeAndAbort | Guarded at entry |
| server_stdio_exec_test.go | reapExecKeys | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| server_stdio_exec_test.go | TestExecMCPResultReadableJSONStdoutAndTimeout | Guarded at entry |
| server_test.go | initGit | Retained: local Git fixture/inspection; no binary build or browser |
| server_test.go | runGitOutput | Retained: local Git fixture/inspection; no binary build or browser |
| session_lifecycle_test.go | lifecycleEventually | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| session_lifecycle_test.go | TestSessionLifecycleRealMailboxArchiveDeliveryContract | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| session_lifecycle_test.go | TestSessionLifecycleOwnPageRouteContract | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| ticket_index_test.go | hasRef | Retained: local Git fixture/inspection; no binary build or browser |
| ticket_index_test.go | remoteTip | Retained: local Git fixture/inspection; no binary build or browser |
| ticket_index_test.go | TestIndexAbsentVerbsAnswerPlainOK | Retained: local Git fixture/inspection; no binary build or browser |
| ticket_index_test.go | mcpExitCodeError | Guarded at entry |
| ticket_index_test.go | TestResolveIndexCallerAndAcquireTrackError | Guarded at entry |
| tracker_host_test.go | newTrackerSessionFixture | Retained: local Git fixture/inspection; no binary build or browser |
| tracker_tools_test.go | initTrackerRemote | Retained: local Git fixture/inspection; no binary build or browser |
| werk_web_search_config_test.go | TestWerkWebSearchConfigCatalogTuneAndCaveats | Retained: local Git fixture/inspection; no binary build or browser |
| whiteboard_browser_fixture_test.go | TestWhiteboardBrowserFixture | Guarded at entry |
| whiteboard_load_test.go | TestWhiteboardLoadDetachesAnswersToTheReplacedBoard | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| whiteboard_panels_test.go | TestWhiteboardAgendaPanelTree | Guarded at entry |
| whiteboard_retirement_test.go | TestWhiteboardArtifactSweepRunsOnceInBackground | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worktree_acquire_concurrent_test.go | startAcquireProcess | Guarded at entry |
| worktree_acquire_concurrent_test.go | TestWorktreeAcquireConcurrentProcesses | Guarded at entry |
| worktree_acquire_concurrent_test.go | TestWorktreeAcquireRollbackRetainsLock | Guarded at entry |
| worktree_acquire_exec_fence_test.go | TestWorktreeAcquireSkipsCheckoutWithLegacyExecJob | Guarded at entry |
| worktree_acquire_exec_fence_test.go | TestWorktreeAcquireSkipsCheckoutWithHostedJobRootedThere | Guarded at entry |
| worktree_acquire_exec_fence_test.go | TestWorktreeAcquireFencesExecLaunchesUntilLeasePublished | Guarded at entry |
| worktree_acquire_exec_fence_test.go | TestWorktreeAcquireFallbackAfterFencedCandidateIsProvisioned | Guarded at entry |
| worktree_acquire_exec_fence_test.go | TestWorktreeAcquireFenceMatchesJobsThroughSymlinkAlias | Guarded at entry |
| worktree_acquire_safety_test.go | TestWorktreeAcquireSlowHookRetainsLock | Guarded at entry |
| worktree_exec_fence_test.go | TestWorktreeExecFenceOverHostedJobs | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookHelperProcess | Guarded at entry |
| worktree_hooks_test.go | hookArgv | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHooksEnvCwdAndProvenance | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookSparseWideningSurvivesReuse | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookPostProvisionPreserveWarning | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookPostAcquireFailureQuarantines | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookPostProvisionFailureQuarantines | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookPreReleaseFailureLeavesWorktree | Guarded at entry |
| worktree_hooks_test.go | TestWorktreeHookTimeoutFails | Guarded at entry |
| worktree_profile_acquire_test.go | TestProvisionWorktreeHookNarrowedTicketBoardFails | Guarded at entry |
| worktree_profile_test.go | gitStatusPorcelain | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_release_guard_test.go | TestWorktreeReleaseSlowHookAllowsOtherWorktrees | Guarded at entry |
| worktree_release_guard_test.go | TestWorktreeReleaseRacesAgentSpawnOnSameWorktree | Guarded at entry |
| worktree_release_guard_test.go | TestWorktreeReleaseRefusesRunningHostedExecJobInTree | Guarded at entry |
| worktree_release_guard_test.go | TestWorktreeAcquireSkipsCheckoutWithRunningHostedExecJob | Guarded at entry |
| worktree_release_guard_test.go | pollUntil | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| worktree_remove_test.go | TestRemoveWorktreeRefusals | Guarded at entry |
| worktree_remove_test.go | TestRemoveWorktreeFailingPreRemoveKeepsWorktree | Guarded at entry |
| worktree_remove_test.go | TestRemoveWorktreeQuarantinedAndVanishedProfile | Guarded at entry |
| worktree_remove_test.go | TestWorktreeNudgeKnobsAndAcquireWiring | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_remove_test.go | TestRemoveWorktreeOccupancyPreflight | Guarded at entry |
| worktree_reuse_guard_test.go | TestWorktreeAcquireClaimExcludesSpawnAndRelease | Guarded at entry |
| worktree_trash_test.go | TestRemoveWorktreeRefusesLockedWorktree | Guarded at entry |


## internal/wslive (module-wide Go-process scan)

| File | Fixture or entry | Short classification |
|---|---|---|
| summary_compat_test.go | TestSummaryHistoricalReaderWriterPreservesOriginalBytes | Guarded before archive or nested Go tests |
| summary_compat_test.go | summaryHistoricalModule | Guarded before historical source archive |
