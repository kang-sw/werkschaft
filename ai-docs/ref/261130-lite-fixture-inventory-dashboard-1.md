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
