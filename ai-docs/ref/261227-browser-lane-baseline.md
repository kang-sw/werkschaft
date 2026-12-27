# Browser lane: first baseline (2026-12-27)

Record for `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`. All tests ran on the Home
Mac at `b6490014ee`, each alone in headless Chromium, with one repeat after a failure. In shard 0,
105 tests that had passed on the Linux build host were not repeated on the Mac.

This file is a snapshot and is not updated. The current known reds and their tickets are in
`agents-plugin-tool/scripts/browser-allow-list.txt`; the causes found so far are in
`261227-browser-red-diagnosis-shard0.md` to `-shard3.md`.

"Listed" means red again on the branch at `aa4d78bc61` and excused by the allow-list. "Green" means
the test passed there in the lane.

## wsdashboard 0 4: 205 tests, 40 red

- Listed (11): `TestBoardScrollP1FixesBrowser`, `TestBoardSnapDeckFeelBrowser`,
  `TestCompanionVrmPhase3MotionBrowser`, `TestExtChatDockingBrowser`,
  `TestFrontendCompanionSceneryLifecycleContracts`, `TestOverlayBrokerPairedBrowser`,
  `TestPreviewRegionBrowser`, `TestRailNavigationBrowser`, `TestRailRowMetaBrowser`,
  `TestSelectionNoteBrowser`, `TestSessionSwapBrowser`.
- Green (29): `TestBoardClosedPageChipBrowser`, `TestBoardKeepsUnchangedEntryFrames`,
  `TestBoardNoteTypingBrowser`, `TestChatBlockActionsBrowser`, `TestCompanionRigStudio4PaneBrowser`,
  `TestCompanionVrmBadgeBrowser`, `TestCompanionVrmStep4Phase1Browser`,
  `TestDaemonGuideIntroBrowser`, `TestEntryRowsMissingBaselineBrowser`,
  `TestExecHUDChangesBadgesBrowser`, `TestExecHUDReviewBrowser`, `TestFilesSortGroupBrowser`,
  `TestGalleryGlobalPanelsBrowser`, `TestGlobalDockingBrowser`, `TestHUDExecBadgesBrowser`,
  `TestIdeShellPhase3Browser`, `TestMemoScript`, `TestPanelRowsBrowser`, `TestParentSessionBrowser`,
  `TestRailSessionMigrateBrowser`, `TestSessionSwapSafeGateBrowser`,
  `TestSettingsAndEmptyRootBrowser`, `TestSettingsGearScopeBrowser`,
  `TestSettingsOutsidePointerBrowser`, `TestShellTopbarBrowser`, `TestTicketMapDockBrowser`,
  `TestWheelZoomBrowser`, `TestWhiteboardReplyBrowser`, `TestWindowCameraBrowser`.

## wsdashboard 1 4: 204 tests, 36 red

- Listed (12): `TestBoardJSONMetricsBrowser`, `TestBoardOverviewShortcutBrowser`,
  `TestBoardSnapDeckP2Browser`, `TestBoardTopicUnitsBrowser`,
  `TestCommandShortcutAndMiniFrameBrowser`, `TestCompanionSourcesBrowser`,
  `TestEphemeralAuditBrowser`, `TestFileCardScrollBrowser`, `TestQuotaContinuationUIBrowser`,
  `TestReentryProfileBrowser`, `TestTopicRangeGapBrowser`, `TestWhiteboardEffectsBrowser`.
- Green (24): `TestAppearanceFontsBrowser`, `TestArticleMathAndStickyHostsBrowser`,
  `TestBoardPanelFullscreenIdentityBrowser`, `TestBoardTopicMaximizeBrowser`,
  `TestBundleBadgeSurfacesBrowser`, `TestCompactMessengerSubagentToolRowBrowser`,
  `TestCompanionClipV2Browser`, `TestCompanionDirectorLayersPopBrowser`,
  `TestCompanionVrmLaptopVariantsBrowser`, `TestConversationLiveCallGraftBrowser`,
  `TestDaemonControlBrowser`, `TestDashboardConfirmation`, `TestExecHUDChangesOrderingBrowser`,
  `TestFilesMkdirBrowser`, `TestFrontendLoafPhase1Contracts`, `TestHUDOrgChartBrowser`,
  `TestLocksTimelineBrowser`, `TestLoginGateBrowser`, `TestMockupFrameMountUnmountReuseAndSearch`,
  `TestOutboxBubbleHydratesUserCommandCard`, `TestSettingsIAReorgBrowser`,
  `TestSettingsProductionBrowser`, `TestTicketMapGraphBrowser`, `TestWactBrowser`.

## wsdashboard 2 4: 204 tests, 46 red

- Listed (13): `TestAgyOutputRateHoverAndRowBrowser`, `TestBoardSnapDeck0512Browser`,
  `TestBoardStateFilterBrowser`, `TestCompanionBodyClickMessengerKnockBrowser`,
  `TestCompanionStageWindowBrowser`, `TestComposerExecJobsRetryBrowser`,
  `TestDashboardLatencyBrowser`, `TestExecCompletionRowBrowser`, `TestGalleryBrowser`,
  `TestRailWorktreeFoldBrowser`, `TestSceneryPortalBrowser`, `TestSessionSwapLoafBrowser`,
  `TestUnifiedCardPageZeroBrowser`.
- Green (33): `TestAuditRowsBoundBrowser`, `TestBand3BoardWidthDoesNotLeakBrowser`,
  `TestBoardCenterAnchorBrowser`, `TestBoardFrameBands`, `TestBoardFramesMountLazily`,
  `TestBoardHoldHeaderOverviewRailBrowser`, `TestBoardSnapDeckP3Browser`,
  `TestCompactComposerBrowser`, `TestCompactThinkingSpinnerBrowser`,
  `TestCompanionClipV2BrowserSpawn`, `TestCompanionPuppeteerCompactMessengerBrowser`,
  `TestCompanionRigStudioPhoneParityBrowser`, `TestCompanionSettingsBrowser`,
  `TestConvOlderScrollBrowser`, `TestConvSumiVisualBrowser`,
  `TestConversationPresentationMergePreservesIdentityAndDisclosures`, `TestConvoCrossZoneBrowser`,
  `TestDaemonGuideStepsBrowser`, `TestEntryRowsBrowser`, `TestExecHUDChangesScaleBrowser`,
  `TestFrontendSettingsNav`, `TestIdeShellPhase2Browser`, `TestInsightsPageBrowser`,
  `TestOnboardingSettingsCompactionBrowser`, `TestPhase1ProgressiveLookBrowser` (passed on the
  repeat), `TestRailLifecycleDragBrowser`, `TestRemoteChatE2EBrowser`, `TestReplySplitBrowser`,
  `TestSettingsSectionTabBrowser`, `TestShellVanishBrowser`, `TestTierRoutingUIBrowser`,
  `TestWhiteboardEffectsViewPreviewBrowser`, `TestWrefHoverBrowser`.

## wsdashboard 3 4: 204 tests, 45 red

- Listed (37): `TestAppearanceMessengerThemesBrowser`, `TestBgExecMonitorBrowser`,
  `TestBoardChatSmallUXBrowser`, `TestBoardFramesMountPaced`,
  `TestBoardOverviewTranslucentOverlayBrowser`, `TestBoardPanelFullscreenBrowser`,
  `TestBoardSnapDeckP4Browser`, `TestCaptureHeldBrowser`, `TestCenterNavigationBrowser`,
  `TestChatViewProductionBrowser`, `TestCompanionEmptyStateBrowser`,
  `TestCompanionRailSeamlessOverlayBrowser`, `TestCompanionRigStudioMarkupBrowser`,
  `TestCompanionSettingsVrmAndThemeBrowser`, `TestCompanionStateMachineStudioBrowser`,
  `TestCompanionVrmBrowser`, `TestCompanionVrmPhase2StudioBrowser`, `TestCompanionVrmSpeechBrowser`,
  `TestComposerExecBrowser`, `TestComposerExecSharedModelHistoryBrowser`,
  `TestConvUXRestyleLivePolishBrowser`, `TestFileCardThreeStateBrowser`,
  `TestFrontendViewportFirstSwitchContracts`, `TestGalleryViewStateBrowser`, `TestGitPageBrowser`,
  `TestLocksDeclaredLanesBrowser`, `TestOverlayBrokerBrowser`, `TestPanelRecapHeadBrowser`,
  `TestPinnedCardsIgnoreBoardFilterBrowser`, `TestRailHorizontalScrollBrowser`,
  `TestSessionSwitchHeaderBrowser`, `TestShaderPackBrowser`, `TestSwapForcedLayoutsBrowser`,
  `TestTicketMapBrowser`, `TestWeatherBrowser`, `TestWorkpanelBrowser`, `TestWrefProductionBrowser`.
- Green (8): `TestBoardScrollUpdateBoundaryBrowser`, `TestCompanionChoiceContracts`,
  `TestCompanionRigStudioCoauthorBrowser` (passed on the repeat), `TestConvOlderScrollTurnsBrowser`,
  `TestExecHUDBrowser`, `TestPreviewEditBrowser`, `TestPreviewTrackBrowser`,
  `TestWidthGlobalSOTBrowser`.

## Other packages

- `wswhiteboard`: 38 tests, one red, listed: `TestViewedPerformanceBrowser`.
- `mcp`: one test, red, listed: `TestDashboardHistoryWaterfallBrowser`.
- `ws-mcp` (2 tests) and `wsagent` (3 tests, one skipped): no red.

## Red later, green in this baseline

`TestSettingsSideChatBrowser` and `TestUnifiedTitlebarBrowser` passed here and are red at
`0af157f866`. Both are listed under `261227-research-browser-red-leftovers`.
