# Phase 1 lite fixture inventory

Snapshot for 261130-feat-test-suite-lite-heavy-split, Phase 1. Evidence scan covers binary builds/archives, subprocess calls, Node/Playwright, executable-backed fixtures, and sleep coordination in the five representative packages. A module-wide Go-process scan also found the historical wslive fixture listed below. Guards sit at heavy shared fixtures and their test entries before setup. Full mode retains the original coverage. Retained entries below use local Git, test environment setup, in-memory fakes, or bounded file-store polling; timings and residuals are recorded separately in the phase checkpoint/evidence.

## cmd/ws-mcp

| File | Fixture or entry | Short classification |
|---|---|---|
| companion_brain_persona_test.go | TestCompanionBrainRepoScopedKoreanActivatesVoiceOverlay | Guarded by the disk-backed companion and hosted daemon fixture |
| companion_runtime_test.go | waitCompanionUntil | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| companion_runtime_test.go | TestCompanionRuntimeIdlePerformsZeroHostedTurns | Guarded by the disk-backed companion and hosted daemon fixture |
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
| tracker_host_test.go | TestDashboardTrackerRedactsAndReportsOffline | Guarded by the real Git-backed tracker fixture |
| tracker_watch_test.go | TestTrackerWatchBumpsTheDaemonRevision | Guarded by the real Git-backed tracker fixture |
| usercmd_prod_test.go | TestUserCommandsLookupReportsACommandsBoundWhileTheBudgetExpires | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |
| werk_exec_replacement_test.go | TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement | Guarded by the real Git and hosted daemon replacement fixture |
| werk_exec_replacement_test.go | run0511 | Retained: local Git fixture/inspection; no binary build or browser |
| werk_lead_test.go | waitWerkLead | Retained: in-memory/file-store/TTY polling or fixture replay; residuals measured |

## Dashboard asset rebuilds

| File | Fixture or entry | Short classification |
|---|---|---|
| assets_id_test.go | TestAssetIDFollowsAssetContent | Guarded at entry before rebuilding embedded assets for each edit |
| assets_id_test.go | TestDevAssetsIDFollowsEverySourceFragment, TestWhiteboardFragmentChangesFrameAsset, TestDevAssetsIDFollowsTheServedFiles | Guarded by devSource before copying asset trees |
| devassets_test.go | devSource | Guarded before copying the dashboard and whiteboard asset trees |
| devassets_test.go | TestDevAssetsOffServesTheEmbeddedPages | Guarded before starting the page fixture for the embedded versus dev comparison |
| devassets_test.go | TestDevAssetsShowEditsWithoutARestart, TestDevAssetsReportABrokenTemplateAndRecover, TestDevAssetsRequireSourceFragments, TestDevAssetsRefuseASymlinkOutTheRoot | Guarded by devSource before copying asset trees |
| jank_sourcemap_test.go | TestDevAssetsRecomputesSourceMap | Guarded at entry before loading its first asset set |

## macOS profile classifications

| Fixture or entry | Short classification |
|---|---|
| cmd/ws-mcp `newTestTracker` | Guards real Git-backed tracker registration and storage |
| cmd/ws-mcp `newWerkDaemonFixture`, `newCompanionFixtureWithConfig` | Guards Git, real hosted daemon and companion lifecycle integration |
| wsagent `deadACPFixture` | Guards fake ACP holder restart, recovery, and delivery coordination. The RPC classification unit test stays active |
| wsdashboard `startPageFixture` | Guards the disk-backed daemon, real listener, two registrations, live ring, and refresh wait. Direct HTTP recorder fixtures stay active |
| wsdashboard `startIndexedDaemon`, `startTestDaemon`, `startBuiltDaemon` | Guards real listener, disk-backed dashboard store, and shutdown lifecycle fixtures |
| wsdashboard `TestEndpointFileRoundTripIgnoresUnknownFields` | The real daemon round trip skips in its subtest. Unknown-field decoding stays active |
| wsdashboard `gitRun` and callers | Guards real Git subprocess fixtures, including graph and push repositories. Pure Git parsing and policy tests stay active |
| `TestAuditSpanScanWork`, `TestAuditCaptureKeepsUpDuringALongSearch`, `TestAuditLiveRingCutAndStaleCursors` | Guards timing loops or multi-megabyte audit ring I/O |
| `TestBoardTopicsStreams`, `TestBoardTopicUnitsStreams`, `TestEntryRowsStreams`, `TestExecJobsEventBurstWakeCost` | Guards repeated real stream settling and performance measurements |
| `TestCompanionBrainMailViaNotifyAndMultiEntryFirstAppend`, `TestCompanionBrainMailAndSubagentSSEWithoutLLM`, `TestCompanionCommandReachesOnlyRailStreams`, `TestCompanionDirectorBrainPuppeteerBusAndTriggers`, `TestBoardHoldRouteContractAndRailDot` | Guards real stream coordination |
| `TestUserCommandRootScopedSSEFanOut`, `TestUserCommandRevisionEventOnTheStream` | Guards repeated real stream settling |
| `TestBootstrapPromptVisibilityGate`, `TestBootstrapPromptShowsInPlainFolder`, `TestIdleTouchesGitReadFanoutAndExternalEdits` | Guards repeated Git refresh or I/O measurements |
| `TestCloseReleasesThePort`, `TestEnsureHashMismatchAloneNeverSwaps`, `TestEnsureExplicitReplacementIsOneShot`, `TestDaemonShutdownFencesTheCredentialWriter` | Guards repeated daemon lifecycle and shutdown coordination |
| `TestComposerSubmissionsRaceCloseWithoutWaitGroupMisuse`, `TestComposerCloseRacesBinding` | Guards repeated concurrent daemon lifecycle tests in `composer_shutdown_race_test.go` |
| `TestFSLocalDeniedRelocatedCredentials`, `TestFSLocalDeniedProviderCredentials` | Guards repeated disk-backed daemon fixtures for real filesystem aliases |
| `TestFSWriteHelpers/exhausted_names` | Guards the 1,000-file collision exhaustion fixture. The small file and rename cases stay active |

The shared daemon and Git fixture guards apply transitively, including to a
listed helper or entry whenever it reaches one of those fixtures.

## Package inventories

- [Dashboard, part 1](261130-lite-fixture-inventory-dashboard-1.md)
- [Dashboard, part 2](261130-lite-fixture-inventory-dashboard-2.md)
- [Whiteboard](261130-lite-fixture-inventory-whiteboard.md)
- [Agent, MCP, and live](261130-lite-fixture-inventory-agent-mcp-live.md)
