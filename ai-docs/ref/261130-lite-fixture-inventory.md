# Phase 1 lite fixture inventory

Snapshot for 261130-feat-test-suite-lite-heavy-split, Phase 1. Evidence scan covers binary builds/archives, subprocess calls, Node/Playwright, executable-backed fixtures, and sleep coordination in the five representative packages. A module-wide Go-process scan also found the historical wslive fixture listed below. Guards sit at heavy shared fixtures and their test entries before setup. Full mode retains the original coverage. Retained entries below use local Git, test environment setup, in-memory fakes, or bounded file-store polling; timings and residuals are recorded separately in the phase checkpoint/evidence.

## cmd/ws-mcp

| File | Fixture or entry | Short classification |
|---|---|---|
| companion_brain_persona_test.go | TestCompanionBrainRepoScopedKoreanActivatesVoiceOverlay | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_runtime_test.go | waitCompanionUntil | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_runtime_test.go | TestCompanionRuntimeIdlePerformsZeroHostedTurns | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_exec_test.go | openComposerFixture | Guarded at entry |
| composer_exec_test.go | openComposerFixtureAnyShell | Guarded at entry |
| composer_exec_test.go | TestComposerExecRunsTheLinesAsTheLeadsOwnExecShell | Guarded at entry |
| composer_exec_test.go | TestComposerExecSelectsItsShellThroughShellArgv | Guarded at entry |
| composer_exec_test.go | TestComposerExecConvertsPastTheWindowAndMakesTheIDVisibleFirst | Guarded at entry |
| composer_exec_test.go | TestComposerExecGenerationInterleavingsFromZero | Guarded at entry |
| composer_exec_test.go | TestComposerExecConversionProbe | Guarded at entry |
| composer_exec_test.go | TestComposerExecRefusedHandOffLeavesTheOrdinaryNotice | Guarded at entry |
| composer_exec_test.go | TestComposerJobUserStopHandsAStoppedReceiptAndWakesNothing | Guarded at entry |
| composer_exec_test.go | TestComposerExecRefusesAUserCommandReadForAnotherWorktree | Guarded at entry |
| credential_tty_unix_test.go | TestCredentialKeyTypedAtATerminalIsNotEchoed | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| cron_hosted_test.go | TestCronHostForgetsASessionOnlyWhenTheRunnerDoes | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_proxy_test.go | startHostedDaemon | Guarded at entry |
| daemon_proxy_test.go | ownerProcess | Guarded at entry |
| daemon_proxy_test.go | waitUntil | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_proxy_test.go | TestHostedSessionReleasesItsDashboardSessionAndPresenceWhenItCloses | Guarded at entry |
| daemon_proxy_test.go | TestHostedMailboxWaitEndsWithItsConnection | Guarded at entry |
| daemon_proxy_test.go | TestHostedConnectionSeeingALANChangeReplacesTheDaemon | Guarded at entry |
| daemon_proxy_test.go | TestHostedMailboxWaitResolvesARelativeRootAgainstTheHelloCwd | Guarded at entry |
| daemon_proxy_test.go | TestHostedMailboxWaitWokenByMailExitsZeroOnTheStream | Guarded at entry |
| daemon_proxy_test.go | TestHostedMailboxWaitWakesOnNamedMail | Guarded at entry |
| daemon_start_test.go | TestDaemonStartStartsUnderLegacyLauncherLock | Guarded at entry |
| daemon_start_test.go | TestDaemonStartBinaryMinorFloorRefusalAndRollback | Guarded at entry |
| dashboard_audit_test.go | TestDashboardHostedAudit | Guarded at entry |
| dashboard_audit_test.go | startDashboardAuditFixture | Guarded at entry |
| dashboard_audit_test.go | waitDashboardAudit | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_test.go | buildDashboardTestBin | Guarded at entry |
| dashboard_test.go | buildDashboardTestBinLD | Guarded at entry |
| dashboard_test.go | dashboardTestEnv | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_test.go | waitForEndpoint | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_test.go | TestDashboardSubcommandHoldsTheLockUntilAnAuthenticatedShutdown | Guarded at entry |
| dashboard_test.go | TestDashboardDaemonRunsTheTrackerPoll | Guarded at entry |
| dashboard_test.go | startServe | Guarded at entry |
| dashboard_test.go | TestServeReplacesAnOlderDaemonThatThenOutlivesServe | Guarded at entry |
| dashboard_test.go | TestServeReplacesOlderSameVersionBuildWithoutPingPong | Guarded at entry |
| dashboard_test.go | TestServeAnswersToolsWithoutADaemon | Guarded at entry |
| dashboard_test.go | TestServeKeepsASameContentDaemonOfAnOlderBuild | Guarded at entry |
| exec_hosted_test.go | TestHostedExecChildEndsUnderAnOldDaemon | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| exec_hosted_test.go | TestHarnessKillSurvivalFixture | Guarded at entry |
| exec_hosted_test.go | waitFor | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| hosted_cli_test.go | cliHello | Retained: local Git fixture/inspection; no binary build or browser |
| hosted_cli_test.go | TestHostedCLIAuthenticatedUpgradeCarriesOptionalStdin | Guarded at entry |
| hosted_cli_test.go | TestHostedCLIStdinCommitAndRelativeRoots | Retained: local Git fixture/inspection; no binary build or browser |
| hosted_http_mcp_test.go | TestHostedWorkerOverHTTPSeesOnlyItsProfile | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| hosted_launcher_lifecycle_test.go | TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild | Guarded at entry |
| launcher_proxy_test.go | launcherTestPlugin | Retained: local Git fixture/inspection; no binary build or browser |
| launcher_proxy_test.go | startLauncherTestDaemon | Guarded at entry |
| launcher_proxy_test.go | sendThroughDaemon | Retained: local Git fixture/inspection; no binary build or browser |
| launcher_proxy_test.go | startLauncher | Guarded at entry |
| launcher_proxy_test.go | TestLauncherServesThroughTheDaemonItStartsFromTheStagedCopy | Guarded at entry |
| launcher_proxy_test.go | TestLauncherRunsMailboxWaitThroughTheDaemonLikeTheDirectCLI | Guarded at entry |
| launcher_proxy_test.go | TestLauncherDaemonStartMinorFloorRefusalAndBelowFloorRollback | Guarded at entry |
| mailbox_codex_hook_test.go | runGitForHookTest | Retained: local Git fixture/inspection; no binary build or browser |
| mailbox_codex_hook_test.go | runMailboxCodexStopHook | Guarded at entry |
| mailbox_codex_hook_test.go | runMailboxCodexStopHookInDir | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookBlocksWhenNamedInboxHasUnreadMail | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookSlugFlagOverridesEnv | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookSilentWhenQueueEmpty | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookGuardsAgainstStopHookActiveLoop | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookBoundsRepeatedFiringAtSameCount | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookNoOpWithoutMailboxIdentity | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookFailsOpenOnMalformedPayload | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookFailsOpenOnUnresolvableSlug | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookAcceptsEmptyStdin | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookUsesPayloadCwdForWorktreeSlug | Guarded at entry |
| mailbox_codex_hook_test.go | TestMailboxCodexStopHookHonorsExplicitReason | Guarded at entry |
| mailbox_stream_launcher_test.go | TestLauncherMailboxStreamEndsWhenPOSIXParentIsKilled | Guarded at entry |
| mailbox_stream_launcher_test.go | TestLauncherMailboxStreamSurvivesArrivalsAndTimeoutThenSignal | Guarded at entry |
| mailbox_test.go | buildWsMCPMailboxTestBin | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRequiresSessionKey | Guarded at entry |
| mailbox_test.go | TestMailboxWaitReturnsImmediatelyOnUnreadReplyMail | Guarded at entry |
| mailbox_test.go | TestMailboxWaitTimesOutCleanlyWithDistinguishableExitCode | Guarded at entry |
| mailbox_test.go | TestMailboxWaitJSONFormat | Guarded at entry |
| mailbox_test.go | TestMailboxWaitListeningMarkerLifecycle | Guarded at entry |
| mailbox_test.go | TestMailboxWaitSlugEndToEndThroughCLI | Guarded at entry |
| mailbox_test.go | TestMailboxWaitWarnsWhenSlugIsNotOwned | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRejectsNegativeTimeout | Guarded at entry |
| mailbox_test.go | TestMailboxWaitFailsWithGenericErrorExitCodeOnInvalidSessionKey | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRearmReminderOnMailExit | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRearmReminderOnTimeoutExit | Guarded at entry |
| mailbox_test.go | TestMailboxWaitRearmCommandName | Guarded at entry |
| mailbox_test.go | TestMailboxWaitJSONCarriesRearmField | Guarded at entry |
| mailbox_test.go | TestMailboxWaitJSONTimeoutCarriesRearmField | Guarded at entry |
| mailbox_test.go | TestMailboxWaitBoardInboxFlagWakesOnAnInboxEntry | Guarded at entry |
| mailbox_test.go | TestMailboxWaitBoardSteerFlagWakesOnlyOnASteeredEntry | Guarded at entry |
| mailbox_test.go | TestMailboxWaitBoardInboxFlagReportsBothKinds | Guarded at entry |
| mailbox_test.go | TestMailboxWaitWithoutBoardInboxFlagIgnoresAnInboxEntry | Guarded at entry |
| mailbox_test.go | TestMailboxWaitBoardInterruptFlagWakesOnAnInterruptEntry | Guarded at entry |
| mailbox_test.go | TestMailboxWaitBoardInboxFlagIgnoresAnInterruptEntry | Guarded at entry |
| main_test.go | runTestMain | Retained: Go cache lookup and isolated environment; no binary build |
| main_test.go | TestRuntimeCapabilitiesCommandReportsLauncherContractSurface | Guarded at entry |
| main_test.go | TestRuntimeCapabilitiesCommandReportsNoAgentSurface | Guarded at entry |
| main_test.go | TestRuntimeCapabilitiesCommandReportsWsflowContractSurface | Guarded at entry |
| main_test.go | TestTopLevelUsageListsTheWholeSubcommandSet | Guarded at entry |
| main_test.go | TestNoAgentCLIConfigTuneSucceeds | Guarded at entry |
| main_test.go | TestSmokeCommandRunsExecutableChecksInOneProcess | Guarded at entry |
| main_test.go | TestGitCLICommandsDefaultToTextAndKeepJSONFormat | Guarded at entry |
| main_test.go | TestGitCommitCLIRejectsRetiredDocTrailerFlags | Guarded at entry |
| main_test.go | TestGitCommitCLIExpectedBranchGuard | Guarded at entry |
| main_test.go | TestDocumentationCLICommandsDefaultToTextAndKeepJSONFormat | Guarded at entry |
| main_test.go | TestConfigCLICommandsReturnConfigView | Guarded at entry |
| main_test.go | runGit | Retained: local Git fixture/inspection; no binary build or browser |
| main_test.go | runGitOutput | Retained: local Git fixture/inspection; no binary build or browser |
| main_test.go | TestToolsCommandBareListMatchesToolsList | Guarded at entry |
| main_test.go | TestToolsCommandShowMatchesInputSchema | Guarded at entry |
| main_test.go | TestToolsCommandShowUnknownToolExitsNonZero | Guarded at entry |
| main_test.go | TestTicketsCloseCLIDeliversPartialMutationNotice | Guarded at entry |
| main_test.go | TestCallCommandMalformedJSONExitsNonZero | Guarded at entry |
| main_test.go | TestCallCommandUnknownToolExitsNonZero | Guarded at entry |
| main_test.go | TestCallCommandCrossProcessSessionKeyRoundTrip | Guarded at entry |
| main_test.go | TestCallCommandRejectsLeadOnlyToolForNonLeadSessionKey | Guarded at entry |
| main_test.go | TestCallCommandColdStartWorkflowManualMintsLeadKey | Guarded at entry |
| meta_cutover_integration_test.go | cutoverTestBins | Guarded at entry |
| meta_cutover_integration_test.go | extractGitArchive | Retained: local Git fixture/inspection; no binary build or browser |
| meta_cutover_integration_test.go | startCutoverDaemon | Guarded at entry |
| meta_cutover_integration_test.go | runWSMCP | Guarded at entry |
| meta_cutover_integration_test.go | initCutoverGitRepo | Retained: local Git fixture/inspection; no binary build or browser |
| meta_cutover_integration_test.go | triggerOldPrune | Guarded at entry |
| meta_cutover_integration_test.go | waitAgentState | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| meta_cutover_integration_test.go | TestMetaCutoverInterruptedWithPinnedOldDaemonIntervening | Guarded at entry |
| meta_cutover_integration_test.go | TestMetaCutoverPinnedOldBinaryAgainstFencedState | Guarded at entry |
| meta_cutover_integration_test.go | waitForFileContains | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| meta_cutover_integration_test.go | TestMetaCutoverZeroLegacyWritesAndReupgradeFromSQLite | Guarded at entry |
| meta_cutover_integration_test.go | TestMetaCutoverDirectCallsStdioBarrierAndRecovery | Guarded at entry |
| meta_cutover_integration_test.go | TestMetaCutoverMixedVersionPruneReproduction | Guarded at entry |
| meta_cutover_integration_test.go | TestMetaCutoverHardKillRejoinHeldLeadAndWorker | Guarded at entry |
| parent_watch_windows_test.go | TestMailboxWaitParentHelperProcess | Guarded at entry |
| parent_watch_windows_test.go | TestMailboxWait_EndsWhenParentExits | Guarded at entry |
| parent_watch_windows_test.go | TestWatchProcessExit_FiresOnRealExit | Guarded at entry |
| parent_watch_windows_test.go | TestWatchProcessExit_DeadPIDNeverFires | Guarded at entry |
| proxy_login_test.go | TestProxyWhiteboardLinkHasNoLoginCode | Retained: local Git fixture/inspection; no binary build or browser |
| tracker_host_test.go | TestDashboardTrackerRedactsAndReportsOffline | Retained: local Git fixture/inspection; no binary build or browser |
| tracker_watch_test.go | TestTrackerWatchBumpsTheDaemonRevision | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| usercmd_prod_test.go | TestUserCommandsLookupReportsACommandsBoundWhileTheBudgetExpires | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| werk_exec_replacement_test.go | TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| werk_exec_replacement_test.go | run0511 | Retained: local Git fixture/inspection; no binary build or browser |
| werk_lead_test.go | waitWerkLead | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |

## internal/wsdashboard

| File | Fixture or entry | Short classification |
|---|---|---|
| access_secret_windows_test.go | TestPersistedSecretWindowsSharingViolationAndAccessDenied | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_pi_native_login_test.go | TestPiNativeHelperProcess | Helper process/argv: launching parent fixture or entry guarded |
| account_pi_native_login_test.go | newNativeFixture | Retained: configure only; subprocess-starting callers and native start method guarded |
| account_pi_native_login_test.go | start | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeStartValidation | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeAPIKeyFlowSecretNonLogging | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeOAuthManualCodeAutoDismiss | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeRespondValidation | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeSecretRejectsEmpty | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeURLSanitization | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeUnsafeAuthURLFailsAndCleansUp | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeExitWithoutDoneIsFailure | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeCancelKillsChildAndCleans | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeDaemonStopTerminatesChild | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeIdleTimeout | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeMaxTimeout | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeEnvironmentScrubbed | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeExistingSlotLoginKeepsSlot | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeLogout | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeLogoutTimeout | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeNativeAndPTYMutualExclusion | Guarded at entry |
| account_pi_native_login_test.go | TestPiNativeLiveStandalonePiAPIKeyLoginAndLogout | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeHelper2Process | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_pi_native_review_test.go | useHelper2 | Retained: configure only; subprocess-starting callers and native start method guarded |
| account_pi_native_review_test.go | waitNativeIdle | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_pi_native_review_test.go | TestPiNativeBlocksPTYStartAndSlotRemoval | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeLogoutStartingBlocksPTYAndSlotRemoval | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeLogoutRefusedWhileRuntimeBusy | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeNeverConnectedCancelsAfterGrace | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeSSEDisconnectGraceCancels | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeSSEReconnectKeepsAttempt | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeKillTreeSkipsExitedChild | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeBridgeErrorMessageNotForwarded | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeOversizedBridgeLineFailsFast | Guarded at entry |
| account_pi_native_review_test.go | TestPiNativeFinishedAttemptReleasedAfterRetention | Guarded at entry |
| account_pi_routes_test.go | TestPiLoginPTYEndToEndCancelErrorsExistingAndClose | Guarded at entry |
| account_pi_routes_test.go | TestPiLoginStartupSweepsOrphanHolders | Guarded at entry |
| account_pi_routes_test.go | TestSettingsPageEmitsXtermAssetAndAccountFlagForPiRuntime | Guarded at entry |
| account_pi_routes_test.go | TestPiLoginImmediateExitAndStartingRace | Guarded at entry |
| account_routes_test.go | TestAccountSignInTrackingAndCancellation | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_settings_browser_test.go | TestAccountSettingsBrowser | Guarded at entry |
| account_slots_agy_review_test.go | TestAgyAuthSnapshotFollowsActiveSlot | Guarded at entry |
| account_slots_agy_review_test.go | TestAgyHarnessAuthStartBlockedWhileNamedSlotActive | Guarded at entry |
| account_slots_agy_review_test.go | TestPlanUsageAgyStaleProbeDroppedWhenGenerationAdvances | Guarded at entry |
| account_slots_agy_signin_test.go | agyLoginScript | Guarded at entry |
| account_slots_agy_signin_test.go | waitFor | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slots_agy_signin_test.go | TestAgySlotSignInDeliversCodeOrCallbackURLToStdin | Guarded at entry |
| account_slots_agy_signin_test.go | TestAgySlotSignInExplicitLabelAndStatusListsAgy | Guarded at entry |
| account_slots_agy_signin_test.go | TestAgySlotSignInFailureCleansSlotDir | Guarded at entry |
| account_slots_agy_signin_test.go | TestAgySlotSignInAuditLogAndOptInActivate | Guarded at entry |
| account_slots_phase3_test.go | TestPhase3ClaudeSlotDualSignInPasteCodeAndDeniedBasePaths | Guarded at entry |
| account_slots_phase3_test.go | TestPhase3AgyAuthFlowClearsHoldWithoutDaemonRestartAndPreservesBilledLatch | Guarded at entry |
| account_slots_phase3_test.go | TestPhase3AgyProbeSerializationNeverFansOutConcurrently | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slots_routes_test.go | TestAccountDualSignInStaysWaitingOnBrowserFailureAndCompletesManually | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| account_slots_routes_test.go | writeFakeSlotLoginScript | Guarded at entry |
| account_slots_routes_test.go | TestAccountSlotSignInBrowserSSRFReplayAndDeviceAuthAndCancel | Guarded at entry |
| agent_popover_browser_test.go | TestAgentBadgePopoverBrowser | Guarded at entry |
| agent_popover_browser_test.go | TestHUDOrgChartBrowser | Guarded at entry |
| agents_island_test.go | TestAgentsIslandBehavior | Guarded at entry |
| audit_rows_bound_browser_test.go | TestAuditRowsBoundBrowser | Guarded at entry |
| audit_rows_client_test.go | TestAuditRowsClient | Guarded at entry |
| audit_rows_client_test.go | TestCompanionBrainSignalsClient | Guarded at entry |
| audit_view_browser_test.go | TestAuditViewBrowser | Guarded at entry |
| audit_view_phase2_browser_test.go | TestAuditViewPhase2Browser | Guarded at entry |
| audit_view_phase3_browser_test.go | TestAuditViewPhase3Browser | Guarded at entry |
| band3_boardw_browser_test.go | TestBand3BoardWidthDoesNotLeakBrowser | Guarded at entry |
| bg_exec_monitor_browser_test.go | TestBgExecMonitorBrowser | Guarded at entry |
| board_chat_small_ux_browser_test.go | TestBoardChatSmallUXBrowser | Guarded at entry |
| board_close_fold_test.go | TestBoardClosingTopicFolds | Guarded at entry |
| board_export_client_test.go | TestBoardExportHandoffContracts | Guarded at entry |
| board_exposure_client_test.go | TestBoardExposureNoHiddenLayoutUnderNode | Guarded at entry |
| board_frame_bands_test.go | TestBoardFrameBands | Guarded at entry |
| board_frame_bands_test.go | TestBoardTopicResizeKeepsTheView | Guarded at entry |
| board_frame_graft_test.go | TestBoardFrameGraftStaysPut | Guarded at entry |
| board_frame_lazy_test.go | TestBoardFramesMountLazily | Guarded at entry |
| board_frame_lazy_test.go | TestBoardFrameHeightsBatch | Guarded at entry |
| board_frame_lazy_test.go | TestTickTimesKeepsItsSetsUntilThePageChanges | Guarded at entry |
| board_frame_lazy_test.go | TestBoardFramesMountPaced | Guarded at entry |
| board_frame_reuse_test.go | TestBoardKeepsUnchangedEntryFrames | Guarded at entry |
| board_hold_header_overview_rail_browser_test.go | TestBoardHoldHeaderOverviewRailBrowser | Guarded at entry |
| board_hold_pill_browser_test.go | TestBoardHoldPillBrowser | Guarded at entry |
| board_hold_scroll_browser_test.go | TestBoardHoldScrollBrowser | Guarded at entry |
| board_incarnation_test.go | TestComposerBoardIncarnation | Guarded at entry |
| board_incarnation_test.go | TestComposerRestoredAnswerIncarnation | Guarded at entry |
| board_keep_test.go | TestBoardKeepUnderNode | Guarded at entry |
| board_panel_frames_browser_test.go | TestBoardPanelFrameReuseBrowser | Guarded at entry |
| board_panel_fullscreen_browser_test.go | TestBoardPanelFullscreenBrowser | Guarded at entry |
| board_reveal_browser_test.go | TestBoardRevealBrowser | Guarded at entry |
| board_snap_deck_0512_test.go | TestBoardSnapDeck0512Contracts | Guarded at entry |
| board_snap_deck_0512_test.go | TestBoardSnapDeck0512Browser | Guarded at entry |
| board_snap_deck_browser_test.go | runSnapDeckBrowserSuite | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardScrollP1FixesBrowser | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardSnapDeckP2Browser | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardSnapDeckFeelBrowser | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardSnapDeckP3Browser | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardSnapDeckP4Browser | Guarded at entry |
| board_snap_deck_browser_test.go | TestBoardScrollStabilityBrowser | Guarded at entry |
| board_snap_deck_test.go | runNodeTestSuite | Guarded at entry |
| board_snap_deck_test.go | TestBoardAnchorContracts | Guarded at entry |
| board_snap_deck_test.go | TestBoardScrollStabilityContracts | Guarded at entry |
| board_snap_deck_test.go | TestBoardDialAndPreviewContracts | Guarded at entry |
| board_snap_deck_test.go | TestBoardFreeCanvasContracts | Guarded at entry |
| board_snap_deck_test.go | TestBoardVirtualizeContracts | Guarded at entry |
| board_snap_deck_test.go | TestTitleClickScrollTopContracts | Guarded at entry |
| board_snap_deck_test.go | TestBoardCvSkipsAsksContracts | Guarded at entry |
| board_state_filter_browser_test.go | TestBoardStateFilterBrowser | Guarded at entry |
| board_state_filter_test.go | TestBoardStateFilter | Guarded at entry |
| board_state_filter_test.go | TestBoardStateFilterAsks | Guarded at entry |
| board_state_filter_test.go | TestBoardStateFilterTickets | Guarded at entry |
| board_toolbar_collapse_browser_test.go | TestBoardToolbarCollapseBrowser | Guarded at entry |
| board_toolbar_test.go | TestBoardToolbarPlacementAndCounts | Guarded at entry |
| board_toolbar_test.go | TestToolbarTerminalAvailability | Guarded at entry |
| board_toolbar_test.go | TestToolbarPopoverFitsViewport | Guarded at entry |
| board_toolbar_test.go | TestToolbarFloatingGeometry | Guarded at entry |
| board_topic_hash_test.go | TestBoardKeepsATopicByItsHash | Guarded at entry |
| board_topic_maximize_browser_test.go | TestBoardTopicMaximizeBrowser | Guarded at entry |
| board_topics_client_test.go | TestBoardTopicsClientSnapshots | Guarded at entry |
| board_topics_client_test.go | TestBoardTopicsClientHiddenAndRecovery | Guarded at entry |
| board_units_browser_test.go | TestBoardTopicUnitsBrowser | Guarded at entry |
| cache_gc_test.go | TestStartDaemonRunsBackgroundCacheGC | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| capsules_browser_test.go | TestInlineCapsulesBrowserWrapping | Guarded at entry |
| capsules_browser_test.go | TestComposerInlineBrowser | Guarded at entry |
| capsules_test.go | TestInlineCapsulesBehavior | Guarded at entry |
| capsules_test.go | TestComposerInlineWireAndHelpers | Guarded at entry |
| cards_test.go | TestBoardCardPlacement | Guarded at entry |
| cards_test.go | TestSharedCardActionSnapshots | Guarded at entry |
| cards_test.go | TestBoardTopicRevealUsesFoldOwner | Guarded at entry |
| cards_test.go | TestBoardTopicPins | Guarded at entry |
| cards_test.go | TestBoardGallery | Guarded at entry |
| cards_test.go | TestGalleryRecordInPreviousBuild | Guarded at entry |
| cards_test.go | TestPinnedColumnWidth | Guarded at entry |
| cards_test.go | TestConversationSplitWidth | Guarded at entry |
| cards_test.go | TestColumnGrabsPush | Guarded at entry |
| cards_test.go | TestBoardModeWidthsSurviveOtherModeSaves | Guarded at entry |
| cards_test.go | TestBoardPinnedClosedPagesCount | Guarded at entry |
| cards_test.go | TestFilesToolbarSheet | Guarded at entry |
| cards_test.go | TestBoardSheet | Guarded at entry |
| cards_test.go | TestFullscreenPanelWidth | Guarded at entry |
| center_navigation_browser_test.go | TestCenterNavigationBrowser | Guarded at entry |
| chat_actions_browser_test.go | TestChatBlockActionsBrowser | Guarded at entry |
| check_answers_test.go | TestBoardSwapCarriesACheckRowsAnswer | Guarded at entry |
| check_client_test.go | TestCheckRowClientPaths | Guarded at entry |
| close_request_test.go | TestCloseRequestComposerLifecycle | Guarded at entry |
| cold_init_staging_browser_test.go | TestColdInitStagingBrowser | Guarded at entry |
| compact_composer_browser_test.go | TestCompactComposerBrowser | Guarded at entry |
| compact_messenger_subagent_toolrow_browser_test.go | TestCompactMessengerSubagentToolRowBrowser | Guarded at entry |
| compact_thinking_spinner_browser_test.go | TestCompanionDogfoodFixesNodeSuite | Guarded at entry |
| compact_thinking_spinner_browser_test.go | TestCompactThinkingSpinnerBrowser | Guarded at entry |
| companion_away_test.go | TestCompanionAlertAwayNodeSuite | Guarded at entry |
| companion_body_click_browser_test.go | TestCompanionBodyClickMessengerKnockBrowser | Guarded at entry |
| companion_brain_mail_test.go | TestCompanionBrainMailAndSubagentSSEWithoutLLM | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_director_test.go | TestCompanionFocusFollowsRailStream | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_director_test.go | TestCompanionDirectorPublishes | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_head_anchor_test.go | TestCompanionHeadAnchorContracts | Guarded at entry |
| companion_lead_nudge_test.go | TestCompanionLeadNudgeStopCancelsWindow | Guarded at entry: repeated real-time stream settling |
| companion_live_context_test.go | startLiveDaemon | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_live_context_test.go | TestCompanionLiveHookFiresOnIndexChange | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_messenger_level_browser_test.go | TestCompanionMessengerLevelBrowser | Guarded at entry |
| companion_messenger_polish_browser_test.go | TestCompanionMessengerPolishBrowser | Guarded at entry |
| companion_narrow_entry_browser_test.go | TestCompanionNarrowEntryBrowser | Guarded at entry |
| companion_pack_clip_routes_windows_test.go | TestCompanionClipJunctionRefused | Guarded at entry |
| companion_phone_sync_test.go | TestCompanionMessengerCloseNotifiesOnceAfterDebounce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_phone_sync_test.go | waitRingDrained | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_phone_typing_ik_test.go | TestCompanionPhoneTypingIKContracts | Guarded at entry |
| companion_puppeteer_browser_test.go | TestCompanionPuppeteerCompactMessengerBrowser | Guarded at entry |
| companion_rail_seamless_browser_test.go | TestCompanionRailSeamlessOverlayBrowser | Guarded at entry |
| companion_rig_studio_browser_test.go | TestCompanionRigStudioBrowser | Guarded at entry |
| companion_settings_browser_test.go | TestCompanionSettingsBrowser | Guarded at entry |
| companion_settings_browser_test.go | TestCompanionSourcesBrowser | Guarded at entry |
| companion_settings_browser_test.go | TestCompanionSettingsVrmAndThemeBrowser | Guarded at entry |
| companion_settings_browser_test.go | TestCompanionEmptyStateBrowser | Guarded at entry |
| companion_settings_browser_test.go | ensurePlaywrightBrowsersPath | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_settings_browser_test.go | runCompanionBrowser | Guarded at entry |
| companion_vrm_badge_browser_test.go | TestCompanionVrmBadgeUnit | Guarded at entry |
| companion_vrm_badge_browser_test.go | TestCompanionVrmBadgeBrowser | Guarded at entry |
| companion_vrm_browser_test.go | TestCompanionVrmBrowser | Guarded at entry |
| companion_vrm_browser_test.go | TestCompanionVrmRailDockBrowser | Guarded at entry |
| companion_vrm_browser_test.go | TestCompanionVrmCoLeadBrowser | Guarded at entry |
| companion_vrm_browser_test.go | TestCompanionVrmSwapDizzyBrowser | Guarded at entry |
| companion_vrm_browser_test.go | TestCompanionVrmStep4Phase1Browser | Guarded at entry |
| companion_vrm_elbow_framing_test.go | TestCompanionVrmElbowFraming | Guarded at entry |
| companion_vrm_phase3_browser_test.go | TestCompanionVrmPhase3MotionBrowser | Guarded at entry |
| companion_vrm_speech_browser_test.go | TestCompanionVrmSpeechBrowser | Guarded at entry |
| companion_vrm_studio_browser_test.go | startCompanionVrmBrowserFixture | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_vrm_studio_browser_test.go | TestCompanionVrmPhase2StudioBrowser | Guarded at entry |
| companion_vrm_variants_browser_test.go | TestCompanionVrmVariantsContracts | Guarded at entry |
| companion_vrm_variants_browser_test.go | TestCompanionVrmPolish1778Contracts | Guarded at entry |
| companion_vrm_variants_browser_test.go | TestCompanionVrmLaptopVariantsBrowser | Guarded at entry |
| composer_chip_fixture_test.go | TestComposerChipHandoffFixture | Guarded at entry |
| composer_chip_navigation_test.go | TestComposerMentionBodyNavigatesAndOnlyRemoveDeletes | Guarded at entry |
| composer_controls_browser_test.go | TestComposerControlsAndMeterBrowser | Guarded at entry |
| composer_exec_browser_test.go | TestComposerExecJobsRetryBrowser | Guarded at entry |
| composer_exec_browser_test.go | TestComposerExecBrowser | Guarded at entry |
| composer_exec_perf_test.go | TestComposerInteractivePathsTouchNoFiles | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_exec_test.go | TestComposerConvertedRunHandsNothingFromTheDashboard | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_outbox_test.go | TestComposerOutboxLeavesOnDelivery | Guarded at entry |
| composer_outbox_test.go | TestComposerOutboxStructuredContent | Guarded at entry |
| composer_outbox_test.go | TestComposerOutboxPersistsImmediateSend | Guarded at entry |
| composer_outbox_test.go | TestComposerOutboxCancel | Guarded at entry |
| composer_placeholder_test.go | TestComposerAutosizeClient | Guarded at entry |
| composer_placeholder_test.go | TestComposerEnterScrollFollowClient | Guarded at entry |
| composer_toast_test.go | TestComposerOutcomesToast | Guarded at entry |
| composer_usercmd_browser_test.go | TestUserCommandBrowser | Guarded at entry |
| composer_usercmd_perf_test.go | TestUserCommandPerfProbe | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_usercmd_test.go | TestUserCommandRevisionEventOnTheStream | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_usercmd_test.go | TestUserCommandWithdrawalRacesTheClaim | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_usercmd_test.go | TestUserCommandRootScopedSSEFanOut | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| composer_usercmd_test.go | TestUserCommandClientSuites | Guarded at entry |
| config_settings_browser_test.go | RunSettingsVisualBrowser | Guarded at entry |
| config_settings_production_browser_test.go | TestSettingsInteractionBrowser | Guarded at entry |
| config_settings_production_browser_test.go | TestSettingsProductionBrowser | Guarded at entry |
| confirmation_test.go | TestDashboardConfirmation | Guarded at entry |
| conv_extra_motion_test.go | TestConvExtraMotionEmbeddedAndUnitHarness | Guarded at entry |
| conv_extra_motion_test.go | TestConvExtraMotionBrowser | Guarded at entry |
| conv_history_ui_test.go | TestConvRevealClientContracts | Guarded at entry |
| conv_history_ui_test.go | TestConvHistoryUIBrowser | Guarded at entry |
| conv_host_mailbox_test.go | TestConvSessionsMailboxHostedAndCompanionFilter | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| conv_host_test.go | TestDaemonConvHostIncrementalBackfillRevealAndPrune | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| conv_live_call_graft_test.go | TestConversationLiveCallGraft | Guarded at entry |
| conv_live_call_graft_test.go | TestConversationLiveCallGraftBrowser | Guarded at entry |
| conv_older_scroll_browser_test.go | TestConvOlderScrollBrowser | Guarded at entry |
| conv_older_scroll_browser_test.go | TestConvOlderScrollTurnsBrowser | Guarded at entry |
| conv_older_scroll_browser_test.go | TestConvOlderScrollWhiteboardOnlyBrowser | Guarded at entry |
| conv_older_scroll_browser_test.go | runConvOlderScroll | Guarded at entry |
| conv_ux_restyle_live_polish_browser_test.go | TestConvUXRestyleLivePolishBrowser | Guarded at entry |
| conversation_entries_follow_browser_test.go | TestConversationEntriesFollowBrowser | Guarded at entry |
| conversation_follow_browser_test.go | TestConversationSendFollowBrowser | Guarded at entry |
| conversation_follow_test.go | TestConversationSendRearmsBottomFollow | Guarded at entry |
| conversation_follow_test.go | TestConversationScrollLockClient | Guarded at entry |
| conversation_navigation_test.go | TestConversationPresentationValidatedBoardNavigation | Guarded at entry |
| conversation_navigation_test.go | TestConversationPresentationMergePreservesIdentityAndDisclosures | Guarded at entry |
| conversation_presentation_test.go | TestConversationBadgeNavigationNode | Guarded at entry |
| conversation_row_grammar_browser_test.go | TestConversationRowGrammarBrowser | Guarded at entry |
| conversation_row_overflow_browser_test.go | TestConversationRowOverflowBrowser | Guarded at entry |
| conversation_scroll_browser_test.go | TestConversationScrollBrowser | Guarded at entry |
| ctx_breakdown_browser_test.go | TestCtxBreakdownBrowser | Guarded at entry |
| daemon_bridge_test.go | waitForDaemonTabs | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_bridge_test.go | TestDaemonBridgeExcludesLANStreamsAndEnforcesWSFrameCap | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_confirm_inline_browser_test.go | TestDaemonConfirmInlineBrowser | Guarded at entry |
| daemon_control_browser_test.go | TestDaemonControlBrowser | Guarded at entry |
| daemon_guide_browser_test.go | TestDaemonGuideBrowser | Guarded at entry |
| daemon_guide_browser_test.go | TestDaemonGuideStepsBrowser | Guarded at entry |
| daemon_guide_browser_test.go | TestDaemonGuideIntroBrowser | Guarded at entry |
| daemon_guide_browser_test.go | runGuideBrowserScript | Guarded at entry |
| daemon_guide_client_test.go | TestDaemonGuideClientContracts | Guarded at entry |
| daemon_guide_intro_test.go | TestDaemonGuideIntroClientContracts | Guarded at entry |
| daemon_guide_steps_test.go | TestDaemonGuideStepsClientContracts | Guarded at entry |
| daemon_notice_browser_test.go | TestDaemonNoticeBrowser | Guarded at entry |
| daemon_replace_startup_test.go | Close | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_replace_startup_test.go | TestDaemonCloseRunsIndependentTeardownInParallelBeforeUnlock | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_replace_startup_test.go | TestWaitForSuccessorHonorsExplicitShortTimeout | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_screenshot_test.go | TestDaemonScreenshotTierANativeCaptureAndPayloadCap | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_screenshot_test.go | TestDaemonScreenshotTierBCredentialScopingIsolationAndRevocation | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_screenshot_test.go | TestDaemonScreenshotTierCFallbackAndDegradationAndErrors | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| daemon_test.go | TestDaemonStartupRereadsAgentGlobalConfig | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| dashboard_answer_revision_test.go | TestAnswerReplayDropsPermanentIdentityError | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| desktop_link_test.go | TestDesktopPathClickOpensMenuAndModifiedClickPreviews | Guarded at entry |
| desktop_link_test.go | TestDocFrameDesktopModifiedClickGoesToHost | Guarded at entry |
| desktop_update_browser_test.go | TestDesktopUpdateBrowser | Guarded at entry |
| dialog_layout_browser_test.go | TestDialogLayoutBrowser | Guarded at entry |
| draft_recovery_browser_test.go | TestDraftRecoveryMerge | Guarded at entry |
| draft_recovery_browser_test.go | TestDashboardDraftRecoveryBrowser | Guarded at entry |
| drawer_height_test.go | TestDrawerRoomResizeFrame | Guarded at entry |
| drawer_height_test.go | TestDrawersUseFixedMaximum | Guarded at entry |
| drawer_height_test.go | TestDrawerFoldButtons | Guarded at entry |
| ensure_electron_test.go | TestEnsureDesktopStartGuardsTheObservedPredecessor | Guarded at entry |
| ensure_electron_test.go | waitForPreflightFile | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| entry_rows_browser_test.go | TestEntryRowsBrowser | Guarded at entry |
| entry_rows_browser_test.go | TestEntryRowsMissingBaselineBrowser | Guarded at entry |
| entry_rows_browser_test.go | testEntryRowsBrowser | Guarded at entry |
| entry_rows_client_test.go | TestEntryRowsClientRecovery | Guarded at entry |
| exec_completion_row_browser_test.go | TestExecCompletionRowBrowser | Guarded at entry |
| exec_hud_browser_test.go | ReadOutput | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| exec_hud_browser_test.go | StopByUser | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| exec_hud_browser_test.go | TestExecHUDBrowser | Guarded at entry |
| exec_hud_browser_test.go | TestExecHUDReviewBrowser | Guarded at entry |
| exec_hud_browser_test.go | runExecHUDBrowser | Guarded at entry |
| explorer_cards_test.go | TestFilesExplorerCards | Guarded at entry |
| file_card_state_test.go | TestFileCardThreeState | Guarded at entry |
| file_card_state_test.go | TestFileCardThreeStateBrowser | Guarded at entry |
| files_dnd_client_test.go | TestFilesDndClient | Guarded at entry |
| files_dnd_client_test.go | TestFrontendFilesWriteContracts | Guarded at entry |
| files_test.go | TestWideExplorerRouting | Guarded at entry |
| files_test.go | TestFilesExplorerDblclickOpen | Guarded at entry |
| files_test.go | TestFilesExplorerInstances | Guarded at entry |
| files_test.go | TestFilesExplorerRows | Guarded at entry |
| files_workspace_picker_browser_test.go | TestFilesWorkspacePickerBrowser | Guarded at entry |
| first_paint_browser_test.go | TestFirstPaintShellFrameBrowser | Guarded at entry |
| foreign_schedule_test.go | TestRefreshTickDefersForeignInputsToTheSafetyLook | Guarded at entry: repeated real-time stream settling |
| frame_inline_client_test.go | TestFrameInlineClient | Guarded at entry |
| frame_search_key_test.go | TestSearchKeyFromDocFrame | Guarded at entry |
| frame_window_test.go | TestBoardStubContracts | Guarded at entry |
| frame_window_test.go | TestEntriesFloorContracts | Guarded at entry |
| frontend_dump_browser_test.go | TestFrontendDumpBrowser | Guarded at entry |
| frontend_dump_client_test.go | TestFrontendDumpClientContracts | Guarded at entry |
| frontend_dump_route_test.go | waitReleased | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| frontend_dump_route_test.go | TestFrontendDumpSlotReleasesWithoutRequests | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| frontend_node_suites_test.go | TestRailForgetHoldContracts | Guarded at entry |
| frontend_node_suites_test.go | TestFrontendBootstrapPromptContracts | Guarded at entry |
| frontend_node_suites_test.go | TestFrontendViewportFirstSwitchContracts | Guarded at entry |
| fs_clipboard_darwin_test.go | TestDarwinClipboardWritesFileURLs | Guarded at entry |
| fs_minor_test.go | TestOutsideListingDoesNotExecuteFSMonitor | Retained: local Git fixture/inspection; no binary build or browser |
| fs_pdf_browser_test.go | TestFSPDFBrowser | Guarded at entry |
| gallery_browser_test.go | TestGalleryBrowser | Guarded at entry |
| gallery_browser_test.go | TestGalleryLaunchBrowser | Guarded at entry |
| gallery_model_test.go | TestGalleryModel | Guarded at entry |
| generated_assets_test.go | TestGeneratedAssetEmbedSmoke | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| git_graph_worktree_row_test.go | TestGitGraphWorktreeRow | Guarded at entry |
| gitbadge_test.go | TestGitWatcherWakesOnlyOnAChangedRead | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| gitbadge_test.go | gitRun | Retained: local Git fixture/inspection; no binary build or browser |
| gitpage_browser_test.go | gitPageHistory | Retained: local Git fixture/inspection; no binary build or browser |
| gitpage_browser_test.go | TestGitPageBrowser | Guarded at entry |
| gitpush_test.go | revParse | Retained: local Git fixture/inspection; no binary build or browser |
| held_command_cancel_browser_test.go | TestHeldCommandCancelRestoresInlineCapsuleBrowser | Guarded at entry |
| held_command_steer_browser_test.go | TestHeldCommandSteerSendsTypedLineBrowser | Guarded at entry |
| history_images_script_test.go | TestClosedHistoryRetriesAcrossImageStampChangesUnderNode | Guarded at entry |
| history_unified_browser_test.go | TestUnifiedHistoryBrowser | Guarded at entry |
| holders_live_test.go | holderPython | Guarded at entry |
| holders_live_test.go | TestDaemonRestartReattachesToARunningHolder | Guarded at entry |
| holders_popup_browser_test.go | TestHoldersPopupBrowser | Guarded at entry |
| hosted_stream_browser_test.go | TestHostedReplyStreamsThenFinishesAsOneBubbleBrowser | Guarded at entry |
| html_preview_zoom_test.go | TestHTMLPreviewZoomContracts | Guarded at entry |
| ide_shell_phase1_browser_test.go | TestIdeShellPhase1Browser | Guarded at entry |
| ide_shell_phase2_browser_test.go | TestIdeShellPhase2Browser | Guarded at entry |
| ide_shell_phase3_browser_test.go | TestIdeShellPhase3Browser | Guarded at entry |
| ide_shell_test.go | TestIdeShellPhase2BottomBarJS | Guarded at entry |
| ide_shell_test.go | TestIdeShellRailSplitterAndSync | Guarded at entry |
| ide_shell_test.go | TestIdeShellPhase3AssetsAndTopbarJS | Guarded at entry |
| index_cold_clock_test.go | ReadSession | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| index_test.go | waitFor | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| inline_capsules_test.go | TestOutboxBubbleInlineHydrationParityNode | Guarded at entry |
| inline_capsules_test.go | TestInlineCapsulesRealDashboardBrowser | Guarded at entry |
| jank_sourcemap_test.go | TestJankRecorderContracts | Guarded at entry |
| keyed_rows_client_test.go | TestKeyedRowsClientHelpers | Guarded at entry |
| label_route_test.go | TestHeadRenameScript | Guarded at entry |
| landing_guide_capture_test.go | TestLandingGuideCapture | Guarded at entry |
| landing_guide_capture_test.go | captureGuide | Guarded at entry |
| landing_test.go | TestLandingGuideBrowser | Guarded at entry |
| launcher_starter_test.go | TestLauncherStarterSingleFlight | Guarded at entry |
| lead_isolation_test.go | TestLeadPopoverLaunchBehavior | Guarded at entry |
| local_browse_card_test.go | TestHoldersLocalBrowseAnchorCard | Guarded at entry |
| local_browse_terminal_test.go | TestTerminalLocalBrowseAnchorExactFolderAndRestart | Guarded at entry |
| localhost_cookie_helper_test.go | registerLocalhostTestDaemon | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| localhost_cookie_helper_test.go | TestLocalhostCookieHelperBrowserModuleSeams | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| login_gate_browser_test.go | TestLoginGateBrowser | Guarded at entry |
| login_gate_browser_test.go | TestLoginGateCopyAutoPaste | Guarded at entry |
| memos_test.go | TestMemoScript | Guarded at entry |
| meta_cutover_daemon_test.go | TestStartDaemonCutoverImportsLegacyAndClosesMetaBeforeUnlock | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| meta_routes_test.go | TestMetaRoutesDrainOnCloseAndReject503 | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| mockup_frames_test.go | TestMockupFrameMountUnmountReuseAndSearch | Guarded at entry |
| model_history_browser_test.go | TestModelHistoryEntriesBrowser | Guarded at entry |
| native_roster_browser_test.go | TestNativeSubagentRosterBrowser | Guarded at entry |
| new_session_modal_browser_test.go | TestNewSessionModalBrowser | Guarded at entry |
| note_images_test.go | TestBoardNoteImages | Guarded at entry |
| note_images_test.go | TestRestoreHeldKeepsTheNewestSendsAnswer | Guarded at entry |
| note_typing_test.go | TestComposerNoteChipsBehavior | Guarded at entry |
| note_typing_test.go | TestBoardNoteTypingBrowser | Guarded at entry |
| notifications_test.go | TestNotificationSelectionAndDelivery | Guarded at entry |
| onboarding_browser_test.go | TestHomeOnboardingWizardBrowser | Guarded at entry |
| onboarding_test.go | TestHomeOnboardingContracts | Guarded at entry |
| onboarding_test.go | TestHomeOnboardingTourContracts | Guarded at entry |
| overview_focus_test.go | TestOverviewKeyboardExposedViewport | Guarded at entry |
| overview_shortcut_browser_test.go | TestBoardOverviewShortcutBrowser | Guarded at entry |
| overview_shortcut_test.go | TestBoardOverviewShortcutTargets | Guarded at entry |
| overview_shortcut_test.go | TestDashboardGlobalShortcuts | Guarded at entry |
| overview_test.go | TestOverviewPureContracts | Guarded at entry |
| overview_test.go | TestOverviewFilterContracts | Guarded at entry |
| overview_test.go | TestOverviewStateFilterLifecycle | Guarded at entry |
| pages_stream_test.go | TestRegionHashIgnoresRenderTime | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| pageview_hover_test.go | TestSessionHoverScriptLifecycle | Guarded at entry |
| panel_recap_head_browser_test.go | TestPanelRecapHeadBrowser | Guarded at entry |
| panel_rows_browser_test.go | TestPanelRowsBrowser | Guarded at entry |
| panel_rows_client_test.go | TestPanelRowsSwapLifecycle | Guarded at entry |
| panel_rows_client_test.go | TestPanelRowsClientRecovery | Guarded at entry |
| panel_shut_test.go | TestPanelShutPersistence | Guarded at entry |
| parent_session_browser_test.go | TestParentSessionBrowser | Guarded at entry |
| permission_ui_browser_test.go | TestPermissionUIBrowser | Guarded at entry |
| pincol_width_test.go | TestGalleryLayoutModes | Guarded at entry |
| pincol_width_test.go | TestBgalWidthContracts | Guarded at entry |
| plan_usage_agy_slots_test.go | TestPlanUsageAgyProbeRunsWithActiveSlotHome | Guarded at entry |
| plan_usage_agy_slots_test.go | TestPlanUsageAgyDefaultSlotPersistsAndStampsEmpty | Guarded at entry |
| plan_usage_agy_slots_test.go | TestPlanUsageAgyBilledLatchIsPerSlot | Guarded at entry |
| plan_usage_agy_test.go | fakeAgyEnv | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyActivityDoesNotWaitForStoreLock | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyActivitySharesPopoverProbePath | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyActivityRespectsDebounceAndHolds | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyBlockingGoHelper | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| plan_usage_agy_test.go | TestPlanUsageAgyDaemonShutdownCancelsGoHelper | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyParseClampMalformedAndDisabled | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyEmptyStoreDoesNotBlockForcedRefresh | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyBilledTurnLatch | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyAuthHoldPersistsAcrossForcedRefreshes | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyDebounceCoversFailedProbes | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyTimeoutAndOversizeKeepPreviousValue | Guarded at entry |
| plan_usage_agy_test.go | TestPlanUsageAgyOverflowLatchesAndAuthHold | Guarded at entry |
| plan_usage_agy_unix_test.go | TestPlanUsageAgyDaemonShutdownKillsInFlightProbe | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| plan_usage_compat_test.go | TestPlanUsageAgyT0CompatibilityLeavesExistingFilesUnchanged | Guarded at entry |
| plan_usage_probe_test.go | TestPlanUsageNoValueBlocksOnProbe | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| plan_usage_werk_test.go | TestPlanUsageWerkDebounceTimerFlushesAutomatically | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| pprof_route_test.go | TestPprofOptInRecordsContention | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| preview_content_test.go | TestFilesPreviewPane | Guarded at entry |
| preview_content_test.go | TestFilesPreviewContentRenderer | Guarded at entry |
| preview_outside_test.go | TestOutsidePreviewCardRemintsOnEveryLoad | Guarded at entry |
| preview_outside_test.go | TestOutsideLinkClickPath | Guarded at entry |
| preview_outside_test.go | TestLinkMenuOpensWithSystem | Guarded at entry |
| preview_outside_test.go | TestOutsideRemintPagePostsOnceAndGoesOnlyToItsOwnRoute | Guarded at entry |
| process_head_test.go | TestConnectedLeavesProcessIndicatorAlone | Guarded at entry |
| proxy_http_test.go | session | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_http_test.go | waitLines | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_http_test.go | TestProxyHTTPReissuedTokenEndsTheOldSession | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_http_test.go | TestProxyHTTPCancelsARequestWhoseClientLeft | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_http_test.go | TestProxyHTTPCountsToolCallsInFlightOnce | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_test.go | Serve | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_test.go | TestProxyHelloIsAnsweredThenTheStreamIsRaw | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_test.go | TestProxyDrainFinishesCallsInFlightAndCancelsLongWaits | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| proxy_test.go | TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| question_cards_browser_test.go | TestChatStreamQuestionCardsBrowser | Guarded at entry |
| question_cards_test.go | TestChatStreamQuestionCardsUnit | Guarded at entry |
| question_cards_test.go | TestChatWbCardStagedEmptyContract | Guarded at entry |
| quota_continuation_browser_test.go | TestQuotaContinuationUIBrowser | Guarded at entry |
| rail_drag_browser_test.go | TestRailDragReorderBrowser | Guarded at entry |
| rail_drag_browser_test.go | TestRailDragLiveBrowser | Guarded at entry |
| rail_drag_browser_test.go | runRailDragScript | Guarded at entry |
| rail_drag_trackpad_test.go | TestRailDragTrackpadRelease | Guarded at entry |
| rail_hotkey_test.go | TestRailKeyFromDocFrame | Guarded at entry |
| rail_hover_browser_test.go | TestRailHoverUpdatesBrowser | Guarded at entry |
| rail_hover_browser_test.go | TestAgyOutputRateHoverAndRowBrowser | Guarded at entry |
| rail_kid_busy_browser_test.go | TestRailKidBusyBrowser | Guarded at entry |
| rail_lifecycle_browser_test.go | seedFourStateRail | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| rail_lifecycle_browser_test.go | TestRailFourStateBrowser | Guarded at entry |
| rail_lifecycle_drag_browser_test.go | initLifecycleGitRepo | Retained: local Git fixture/inspection; no binary build or browser |
| rail_lifecycle_drag_browser_test.go | TestRailLifecycleDragBrowser | Guarded at entry |
| rail_navigation_test.go | TestRailNavigationClick | Guarded at entry |
| rail_navigation_test.go | TestRailNavigationBrowser | Guarded at entry |
| rail_row_meta_browser_test.go | TestRailRowMetaBrowser | Guarded at entry |
| rail_rows_client_test.go | TestRailRowsClientRecovery | Guarded at entry |
| rail_safe_stop_test.go | TestHoldConfirmClient | Guarded at entry |
| rail_session_row_browser_test.go | TestRailSessionRowBrowser | Guarded at entry |
| rail_test.go | TestRailListerReadsOnlyWhilePagesShowTheRail | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| rail_test.go | TestRailListerSweepsOnFullReadsAndRereadsOneRepository | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| rail_test.go | TestSessionPagesShareOneRailRender | Guarded at entry: repeated real-time stream settling |
| rail_workspace_admission_browser_test.go | TestRailWorkspaceAdmissionBrowser | Guarded at entry |
| rail_worktree_admission_browser_test.go | TestRailWorktreeAdmissionBrowser | Guarded at entry |
| rail_worktree_admission_test.go | blockAdmissionWrites | Guarded at entry |
| rail_worktree_admission_test.go | TestRailAdmissionRetriesInvalidationAfterWriteFailure | Guarded at entry |
| rail_wsbar_browser_test.go | TestRailWsbarGearLayoutBrowser | Guarded at entry |
| railgitinit_browser_test.go | TestGitInitBrowser | Guarded at entry |
| railgitinit_test.go | TestGitInitListedFolderAndUnbornRail | Retained: local Git fixture/inspection; no binary build or browser |
| railscript_test.go | TestRailScript | Guarded at entry |
| railscript_test.go | TestRailDraftRestore | Guarded at entry |
| railworktreedelete_test.go | deleted | Retained: local Git fixture/inspection; no binary build or browser |
| railworktreedelete_test.go | branchKept | Retained: local Git fixture/inspection; no binary build or browser |
| railworktreedelete_test.go | TestWorktreeDeleteRefusesARunningTerminal | Guarded at entry |
| raw_img_relay_browser_test.go | TestRawImgTagRelayBrowser | Guarded at entry |
| reentry_profile_browser_test.go | TestReentryProfileBrowser | Guarded at entry |
| relay_test.go | TestTopicBodyImageRelayStaysNarrow | Guarded at entry |
| reviewledger_test.go | ledgerHead | Retained: local Git fixture/inspection; no binary build or browser |
| search_palette_test.go | TestSearchPaletteHandleGeometry | Guarded at entry |
| search_palette_test.go | TestSearchPaletteRenderedEntries | Guarded at entry |
| search_palette_test.go | TestSearchPaletteBehavior | Guarded at entry |
| select_all_browser_test.go | TestScopedSelectAllBrowser | Guarded at entry |
| selection_bundles_test.go | TestSelectionClientCanonicalCodec | Guarded at entry |
| selection_capsule_browser_test.go | TestSelectionCapsuleBrowser | Guarded at entry |
| selection_capture_browser_test.go | TestSelectionCaptureBrowser | Guarded at entry |
| selection_composer_test.go | runSelectionRuntime | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerPopupImagesAndOwnership | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerCompactMemoEditor | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerMemoCaretAndAnchor | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerMemoBlurPreservesImageRemoval | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerSendSnapshotsAndCancel | Guarded at entry |
| selection_composer_test.go | TestSelectionComposerDraftTextOnlyAndLostBytes | Guarded at entry |
| selection_note_browser_test.go | TestSelectionNoteBrowser | Guarded at entry |
| send_latency_measure_test.go | TestSendLatencyEvidenceFixture | Guarded at entry |
| session_load_test.go | TestFreshSessionLoadClient | Guarded at entry |
| session_load_test.go | TestSessionViewBoardAnchorClient | Guarded at entry |
| session_reentry_burst_client_test.go | TestSessionReentryBurstClientContracts | Guarded at entry |
| session_switch_header_browser_test.go | TestSessionSwitchHeaderBrowser | Guarded at entry |
| settings_bundle_client_test.go | TestFrontendSettingsBundle | Guarded at entry |
| settings_bundle_client_test.go | TestTierRoutingModel | Guarded at entry |
| settings_bundle_client_test.go | TestTierRoutingUI | Guarded at entry |
| settings_bundle_client_test.go | TestFrontendSettingsNav | Guarded at entry |
| settings_combobox_browser_test.go | TestSettingsComboboxBrowser | Guarded at entry |
| settings_combobox_browser_test.go | TestSettingsLegacyCleanupBrowser | Guarded at entry |
| settings_gear_scope_browser_test.go | TestSettingsGearScopeBrowser | Guarded at entry |
| settings_gear_scope_browser_test.go | TestSettingsSectionTabBrowser | Guarded at entry |
| settings_gear_scope_browser_test.go | runSettingsBrowserScript | Guarded at entry |
| settings_test.go | TestSettingsAndEmptyRootBrowser | Guarded at entry |
| shell_frame_test.go | TestHiddenFrameHoldsItsUpdatesUntilShown | Guarded at entry |
| shell_frame_test.go | TestFramesOfOneSessionShareOneRender | Guarded at entry: repeated real-time stream settling |
| shell_frame_test.go | TestShellSwitchesFramesThroughItsGlue | Guarded at entry |
| shell_frame_test.go | TestShellHotkeyForwarderLeavesSearchKeysToTerminals | Guarded at entry |
| shell_post_layout_test.go | TestShellPostLayout | Guarded at entry |
| shell_post_layout_test.go | TestTrackerDrawerOverlay | Guarded at entry |
| shell_search_test.go | TestShellSearchButtonClick | Guarded at entry |
| shell_search_test.go | TestSessionOmitsDuplicateSearchButtonAndIndexKeepsIt | Guarded at entry |
| shell_search_test.go | TestSearchTriggerBrowser | Guarded at entry |
| shell_test.go | TestShellScript | Guarded at entry |
| shell_test.go | TestRailMarks | Guarded at entry |
| shell_topbar_browser_test.go | TestShellTopbarBrowser | Guarded at entry |
| shell_vanish_browser_test.go | TestShellVanishBrowser | Guarded at entry |
| slash_command_test.go | TestSlashPickerListsAndPicks | Guarded at entry |
| slash_command_test.go | TestSlashCommandRestoresAsSelection | Guarded at entry |
| spawn_launchd_darwin_test.go | TestLaunchdSpawnRunsAndCleansUp | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| spawn_windows_test.go | TestDaemonChildrenShareItsHiddenConsole | Guarded at entry |
| steer_boardless_test.go | TestComposerBoardlessSteerOmitsIncarnation | Guarded at entry |
| stream_cache_test.go | TestWakeRendersOnlyThePagesThatShowTheSession | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestUntargetedWakesReachEveryPage | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestGitWakeReachesThePagesUnderItsRoot | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestStreamsOfOnePageShareOneRender | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestRefreshTickSkipsUntilAKeyPartChanges | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestRefreshTickRereadsContactLiveness | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestIndexReadsNoSessionPage | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestRefreshTickFollowsAWatchedProcess | Guarded at entry: repeated real-time stream settling |
| stream_page_test.go | TestPageStreamsRideWebSocket | Guarded at entry |
| stream_page_test.go | TestPageReloadsOnOtherAssets | Guarded at entry |
| stream_ws_test.go | TestWebSocketStreamDropsASilentPeer | Guarded at entry: repeated real-time stream settling |
| subagent_close_browser_test.go | TestSubagentChildCloseBrowser | Guarded at entry |
| subagent_close_client_test.go | TestSubagentCloseClient | Guarded at entry |
| swap_layout_phase_test.go | TestSwapLayoutPhaseContracts | Guarded at entry |
| terminal_chat_tabs_test.go | TestTerminalChatTabsBrowser | Guarded at entry |
| terminal_routes_test.go | termHoldersDir | Guarded at entry |
| terminal_routes_test.go | termWait | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| terminal_routes_test.go | TestTerminalRoundTripsInputOutputResizeAndExit | Guarded at entry |
| terminal_routes_test.go | TestTerminalLateJoinerReplaysFromItsOwnSequence | Guarded at entry |
| terminal_routes_test.go | TestTerminalSurvivesADaemonRestartAndReportsAGap | Guarded at entry |
| terminal_routes_test.go | TestTerminalTakesTheSizeOfTheViewerThatLastTypedOrFocused | Guarded at entry |
| terminal_routes_test.go | TestTerminalViewerLearnsOfALostHolder | Guarded at entry |
| textref_test.go | TestComposerTextRefsBehavior | Guarded at entry |
| ticketmap_browser_test.go | run | Retained: local Git fixture/inspection; no binary build or browser |
| ticketmap_model_test.go | TestTicketMapModel | Guarded at entry |
| tier_routing_browser_test.go | TestTierRoutingUIBrowser | Guarded at entry |
| timeline_bridge_test.go | TestBoardTimelineAnswerJumpUsesHistoryOwner | Guarded at entry |
| toast_test.go | nodeScript | Retained: local Git fixture/inspection; no binary build or browser |
| toast_test.go | runNode | Guarded at entry |
| toast_test.go | TestToastStack | Guarded at entry |
| toast_test.go | TestTabLabelCount | Guarded at entry |
| topicnote_chip_test.go | TestComposerShowsTopicNoteChips | Guarded at entry |
| tracker_answers_test.go | TestTrackerAdapterRevalidates | Guarded at entry |
| tracker_assignees_test.go | TestTrackerAssigneeListHidesStackedEndedRecords | Guarded at entry |
| tracker_busy_retry_test.go | runTrackerNode | Guarded at entry |
| tracker_busy_retry_test.go | TestTrackerWikiBusyReadsRetry | Guarded at entry |
| tracker_busy_retry_test.go | TestTrackerStoreImagesReload | Guarded at entry |
| tracker_cc_test.go | runTrackerCases | Guarded at entry |
| tracker_cc_test.go | TestTrackerRelatedScope | Guarded at entry |
| tracker_cc_test.go | TestTrackerCCNotices | Guarded at entry |
| tracker_cc_test.go | TestTrackerItemWindowCC | Guarded at entry |
| tracker_item_route_test.go | TestTrackerItemLinkOpensTheItemOnItsStorePage | Guarded at entry |
| tracker_projection_browser_test.go | TestTrackerProjectionFrontend | Guarded at entry |
| tracker_projection_browser_test.go | TestTrackerProjectionBrowser | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerSelectionModeIsMultiSelect | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerQuickAddRow | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerPropertyCardLabelPicker | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerLabelStepAppliesOnClose | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerItemEditLabelPicks | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerRowTitleEdit | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerEditRowRetainsFallbackCreator | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerEditRowWrappedStatus | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerEditRowClickOpensNothing | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerInsertDepthMarkers | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerInsertParentOutline | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerTakeRules | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerAcceptRule | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerOpenAndRequestRules | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerMoveRules | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerRowPartsOpenTheirPickers | Guarded at entry |
| tracker_quickadd_test.go | TestTrackerAssignCompletionBelowTheViewer | Guarded at entry |
| tracker_range_test.go | TestTrackerRangePickerAppliesOnClose | Guarded at entry |
| tracker_range_test.go | TestTrackerPickerPressKeepsFocus | Guarded at entry |
| tracker_range_test.go | TestTrackerRangePickerClick | Guarded at entry |
| tracker_range_test.go | TestTrackerLabelPickerDiscard | Guarded at entry |
| tracker_range_test.go | TestTrackerRangePickerGrid | Guarded at entry |
| tracker_range_test.go | TestTrackerCalendarIsSundayFirst | Guarded at entry |
| tracker_range_test.go | TestTrackerGanttBarStart | Guarded at entry |
| tracker_range_test.go | TestTrackerStartBadge | Guarded at entry |
| tracker_range_test.go | TestTrackerRowEditStart | Guarded at entry |
| tracker_readall_test.go | TestTrackerTkReadAllRendersEachStoreAsItArrives | Guarded at entry |
| tracker_search_test.go | TestTrackerSearchRequests | Guarded at entry |
| tracker_settings_test.go | TestTrackerPriorityDialogRows | Guarded at entry |
| tracker_store_label_test.go | TestTrackerStoreLabelTitles | Guarded at entry |
| tracker_store_registry_test.go | TestTrackerStoreRegistryUI | Guarded at entry |
| tracker_store_registry_test.go | TestTrackerAdapterHiddenStores | Guarded at entry |
| tracker_store_registry_test.go | TestTrackerAdapterRegistryWrites | Guarded at entry |
| tracker_store_registry_test.go | TestTrackerSupportChatOfAGoneStoreDrops | Guarded at entry |
| tracker_team_drill_test.go | TestTrackerTeamDrillMatchesTheCounts | Guarded at entry |
| tracker_wiki_test.go | TestTrackerWikiReadsFollowStoreAndChanges | Guarded at entry |
| tracker_wiki_test.go | TestTrackerWikiNavigationAsksBeforeDroppingAnEdit | Guarded at entry |
| tracker_wiki_test.go | TestTrackerWikiHTMLPageFrame | Guarded at entry |
| tracker_wiki_test.go | TestTrackerWikiHTMLPageEditor | Guarded at entry |
| tree_rows_browser_test.go | TestTreeRowsBrowser | Guarded at entry |
| tree_rows_client_test.go | TestTreeRowsClientRecovery | Guarded at entry |
| user_command_view_test.go | TestOutboxBubbleHydratesUserCommandCard | Guarded at entry |
| user_command_view_test.go | TestOutboxParsesUserCommandAddBlock | Guarded at entry |
| user_message_test.go | TestUserMessageClockAndMinuteRefresh | Guarded at entry |
| user_message_test.go | TestUserMessageComposerSendsBrowserOffset | Guarded at entry |
| waiting_on_navigation_test.go | TestWaitingOnTopicFilterReveal | Guarded at entry |
| waiting_on_navigation_test.go | TestWaitingOnTopicFragmentBridge | Guarded at entry |
| wake_reads_browser_test.go | TestWakeReadsBrowser | Guarded at entry |
| warm_switch_reads_browser_test.go | TestWarmSwitchReadsBrowser | Guarded at entry |
| warm_switch_reads_browser_test.go | TestSessionSwapBrowser | Guarded at entry |
| warm_switch_reads_browser_test.go | TestSwapForcedLayoutsBrowser | Guarded at entry |
| warm_switch_reads_browser_test.go | runPageBrowser | Guarded at entry |
| wbmention_test.go | TestSelectionNoteStaysInsideItsGroup | Guarded at entry |
| wbmention_test.go | TestBoardMentionFromSelection | Guarded at entry |
| wbupdate_virtualstore_perf_test.go | TestWbUpdateVirtualStorePerf | Guarded at entry |
| webcard_composer_test.go | TestComposerCarriesWebPicks | Guarded at entry |
| webcard_entry_test.go | TestWebCardEntryPoints | Guarded at entry |
| webcard_native_test.go | TestWebCardNativeBrowserContracts | Guarded at entry |
| webcard_scripts_test.go | TestWebCardScripts | Guarded at entry |
| webcard_scripts_test.go | TestWebCardPopoverFitsPositionedSlot | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardEntryFrameBridgeStaysNarrow | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardEntryDocFrameKeyEnvelope | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardEntryFrameHeightsAreIndependent | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardHistorySnapshotIncludesPinnedTopics | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardHistoryClosedPagingSkipsMaterializedTopics | Guarded at entry |
| whiteboard_bridge_test.go | TestBoardHistoryHooksSurroundSSESwap | Guarded at entry |
| whiteboard_effects_browser_test.go | TestWhiteboardEffectsBrowser | Guarded at entry |
| whiteboard_only_client_test.go | TestWhiteboardOnlyClientContracts | Guarded at entry |
| workpanel_browser_test.go | workpanelPublish | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| workpanel_browser_test.go | TestWorkpanelBrowser | Guarded at entry |
| workspace_routes_test.go | ReadRepoWorktrees | Retained: local Git fixture/inspection; no binary build or browser |
| workspace_routes_test.go | headBranch | Retained: local Git fixture/inspection; no binary build or browser |
| workspace_routes_test.go | TestWorktreeAddRoute | Retained: local Git fixture/inspection; no binary build or browser |
| workspace_routes_test.go | TestWorktreeAddDetachedRoute | Retained: local Git fixture/inspection; no binary build or browser |
| worktree_page_test.go | TestWorktreePageFileCardStyleBrowser | Guarded at entry |
| worktree_page_test.go | TestExplorerCardFramelessTabWrapBrowser | Guarded at entry |
| worktree_page_test.go | TestExplorerNarrowTreeHomeAndPanelWidthBrowser | Guarded at entry |
| worktree_page_test.go | TestExplorerTabRowAndFloatWidthBrowser | Guarded at entry |
| worktree_page_test.go | TestWorktreePageBrowser | Guarded at entry |
| worktrees_test.go | settleWalks | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| ws_input_test.go | TestWsInputComponent | Guarded at entry |

| companion_lead_nudge_test.go | TestCompanionLeadNudgeAnswersOnlyStampsActivityOnly | Guarded at entry: repeated real-time stream settling |
| companion_lead_nudge_test.go | TestCompanionLeadNudgeSkips | Guarded at entry: repeated real-time stream settling |
| companion_lead_nudge_test.go | TestCompanionLeadNudgeCoalesceBurstGuardCapBusy | Guarded at entry: repeated real-time stream settling |
| companion_lead_nudge_test.go | TestCompanionLeadNudgeDropsWhenStale | Guarded at entry: repeated real-time stream settling |
| companion_lead_nudge_test.go | TestCompanionLeadNudgeMemoryGatesSkipTier | Guarded at entry: repeated real-time stream settling |
| inbox_live_render_test.go | TestHostedInboxDrainWakesLiveRender | Guarded at entry: repeated real-time stream settling |
| live_hosted_inprocess_test.go | TestHostedModeRecoveryHistoryToLiveEmitsModeRegion | Guarded at entry: repeated real-time stream settling |
| live_hosted_test.go | TestHostedSlotRendersLiveOnly | Guarded at entry: repeated real-time stream settling |
| rail_layout_test.go | TestRailLayoutRoute | Guarded at entry: repeated real-time stream settling |
| shell_frame_test.go | TestFramePageAndItsStreamShareOneRead | Guarded at entry: repeated real-time stream settling |
| shell_test.go | TestShellStreamsTheRailAndItsFramesTheirRegions | Guarded at entry: repeated real-time stream settling |
| snapshot_signal_invalidation_test.go | TestSignalInvalidatesSnapshotWithinValidationWindow | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | quiet | Guarded at entry: repeated real-time stream settling |
| stream_cache_test.go | TestWokenPageSkipsTheNextTick | Guarded at entry: repeated real-time stream settling |
| workspace_routes_test.go | TestWorkspaceAdmissionRoute | Guarded at entry: repeated real-time stream settling |

## internal/wswhiteboard

| File | Fixture or entry | Short classification |
|---|---|---|
| acceptance_folders_test.go | TestCommandAcceptanceDirectionalOldSourceReopen | Guarded at entry |
| answers_script_test.go | TestAnswersScriptMatchesTheServerBlock | Guarded at entry |
| board_db_compat_test.go | TestBoardDBHistoricalCompatibility | Guarded at entry |
| board_db_lifecycle_test.go | TestBoardDBProcessKillRecovery | Guarded at entry |
| bodytime_clock_test.go | TestBodyTimeAgeAcrossMinuteBoundaryUnderNode | Guarded at entry |
| bodytime_ui_test.go | TestBodyTimeUIBehaviorUnderNode | Guarded at entry |
| bodytime_ui_test.go | TestBodyTimeVerificationRunnerEarlyExitCleanup | Guarded at entry |
| bodytime_ui_test.go | TestBodyTimeNextSupervisorReceipts | Guarded at entry |
| card_find_phrase_browser_test.go | TestCardFindPhraseBrowser | Guarded at entry |
| check_form_test.go | TestCheckRowsStageAnswersInTheReplyBar | Guarded at entry |
| check_form_test.go | TestFullPageOmitsCheckHideToggleUnderNode | Guarded at entry |
| check_form_test.go | TestTypingBuildsTheReplyOnceAFrame | Guarded at entry |
| check_form_test.go | TestFormGrowSkipsWscBackingTextarea | Guarded at entry |
| chg_gutter_list_markers_browser_test.go | TestChgGutterListMarkersBrowser | Guarded at entry |
| code_blocks_test.go | TestCodeBlocksGetNumbersAndCopyUnderNode | Guarded at entry |
| deps_script_test.go | TestDependencyPopoverDelegatedInteractions | Guarded at entry |
| doc_frame_jump_test.go | TestDocFrameJumpsToInPageAnchor | Guarded at entry |
| doc_frame_overview_test.go | TestDocFrameHandsOverviewKey | Guarded at entry |
| doc_frame_overview_test.go | TestDocFrameHandsGlobalShortcutKeys | Guarded at entry |
| doc_frame_rail_test.go | TestDocFrameHandsSearchKey | Guarded at entry |
| folders_cache_test.go | TestFolderCacheObservesAnotherProcess | Guarded at entry |
| folders_memo_test.go | TestFolderMemoSeesAnotherProcessCommit | Guarded at entry |
| folders_test.go | buildPanelV050Writer | Guarded at entry |
| folders_test.go | TestFolderPanelNamesThroughV050Writer | Guarded at entry |
| folders_test.go | TestFolderConcurrentProcesses | Guarded at entry |
| history_autofold_browser_test.go | TestHistoryAutoFoldBrowser | Guarded at entry |
| history_clock_browser_test.go | TestHistoryClockRelativeForEveryRowBrowser | Guarded at entry |
| history_fold_rule_browser_test.go | TestHistoryFoldRuleBrowser | Guarded at entry |
| history_initial_window_browser_test.go | TestHistoryInitialWindowBrowser | Guarded at entry |
| history_load_anchor_browser_test.go | TestHistoryLoadAnchorBrowser | Guarded at entry |
| history_width_browser_test.go | TestHistoryItemTextWidthBrowser | Guarded at entry |
| image_dependencies_test.go | TestHistoryImageStampRefreshesRetainedFramesUnderNode | Guarded at entry |
| latest_log_test.go | TestLatestLogViewportArrivalUnderNode | Guarded at entry |
| legacy_content_test.go | TestLegacyContentOldIDAfterNewAlias | Guarded at entry |
| legacy_content_test.go | TestLegacyContentThroughV050Writer | Guarded at entry |
| literal_differential_test.go | buildLiteralV050Parser | Guarded at entry |
| literal_differential_test.go | oldLiteralSnapshots | Guarded at entry |
| literal_differential_test.go | TestLiteralCodeV050Differential | Guarded at entry |
| markdown_diff_browser_test.go | TestDiffFenceBrowser | Guarded at entry |
| mermaid_style_test.go | TestMermaidInitNode | Guarded at entry |
| open_asks_browser_test.go | TestOpenAsksStackAtTheCardBottomBrowser | Guarded at entry |
| panel_diff_browser_test.go | TestPanelDiffBrowser | Guarded at entry |
| panel_header_rows_browser_test.go | TestPanelHeaderRowsBrowser | Guarded at entry |
| panel_identity_test.go | TestPanelIdentityFoldAndUnreadBadgeUnderNode | Guarded at entry |
| panel_mention_browser_test.go | TestPanelMentionTemplateAndBrowser | Guarded at entry |
| panel_versions_browser_test.go | TestPanelVersionsHistoryBrowser | Guarded at entry |
| pill_layout_test.go | TestPillLayout | Guarded at entry |
| pill_layout_test.go | TestPillGrowBrowser | Guarded at entry |
| pill_segments_test.go | TestPillSegments | Guarded at entry |
| pill_segments_test.go | TestPillPendingCountIgnoresObserverDelivery | Guarded at entry |
| pill_segments_test.go | TestPillReadsFarItemsByTheirTopic | Guarded at entry |
| pill_title_test.go | TestPillTitleDefersToTheDashboard | Guarded at entry |
| pill_title_test.go | TestPillCountsAnsweredCheckRows | Guarded at entry |
| rail_layout_test.go | TestRailLayoutReadsBeforeWrites | Guarded at entry |
| rail_motion_test.go | TestRailHasNoMotion | Guarded at entry |
| rail_offsets_test.go | nodeScript | Retained: local Git fixture/inspection; no binary build or browser |
| rail_offsets_test.go | TestRailOffsetsSkipTheHost | Guarded at entry |
| rail_offsets_test.go | TestRailHostInsetAcrossScrollers | Guarded at entry |
| rail_offsets_test.go | TestRailRefreshRepublishesOffsets | Guarded at entry |
| recap_jump_test.go | TestRecapJumpScriptUnderNode | Guarded at entry |
| stream_lazy_target_test.go | runLazyHistoryScript | Guarded at entry |
| stream_lazy_target_test.go | TestHistoryImageRefreshInsideRetainedTemplatesUnderNode | Guarded at entry |
| stream_lazy_target_test.go | TestHistoryLazyTargetAfterConcurrentPrefetchUnderNode | Guarded at entry |
| stream_script_test.go | TestHistoryScriptWholeItemWindowsAndGapNavigationUnderNode | Guarded at entry |
| stream_script_test.go | TestHistoryReadyHeightAcceptsZeroHeightRows | Guarded at entry |
| table_diff_browser_test.go | TestTableDiffRenderBrowser | Guarded at entry |
| tag_title_test.go | TestClassTagTitleOnHover | Guarded at entry |
| topic_header_test.go | TestTopicCountChipsStageEveryAnswer | Guarded at entry |
| topic_state_badge_test.go | badgeNode | Guarded at entry |
| topic_state_badge_test.go | TestTopicStateBadgeResearchingMetadata | Guarded at entry |
| topic_state_badge_test.go | TestTopicStateBadgeClockAndReconciliation | Guarded at entry |
| topic_state_compact_browser_test.go | TestTopicStateCompactBrowser | Guarded at entry |
| topic_state_history_test.go | buildHistoricalWriter | Guarded at entry |
| topic_state_history_test.go | historicalCall | Guarded at entry |
| topic_state_history_test.go | TestTopicStateHistoricalSchema2Writer | Guarded at entry |
| topic_tickets_browser_test.go | TestTopicTicketIconBrowser | Guarded at entry |
| view_kit_test.go | runViewKit | Guarded at entry |
| view_kit_test.go | TestViewKitUnderNode | Guarded at entry |
| view_kit_test.go | TestViewKitVisibilityUnderNode | Guarded at entry |
| view_kit_test.go | TestViewKitJumpFollowUnderNode | Guarded at entry |
| view_kit_test.go | TestViewKitCenterClearanceUnderNode | Guarded at entry |
| view_kit_test.go | TestViewKitHomeReleaseUnderNode | Guarded at entry |
| view_kit_test.go | TestViewKitPlaceUnderNode | Guarded at entry |
| viewed_performance_test.go | TestViewedPerformanceBrowser | Guarded at entry |
| waiting_on_test.go | TestWaitingOnHistoricalWriter | Guarded at entry |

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
