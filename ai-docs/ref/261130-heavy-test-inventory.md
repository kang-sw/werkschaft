# Go suites selected by the heavy tag

Phase 2 of `261130-feat-test-suite-lite-heavy-split` selects standalone CLI
integration suites that launch daemons or test compiled binaries, historical
compatibility fixtures that build pinned sources, and dashboard Node suites
and repeated asset rebuilds that the Phase 1 profiles measured above three
seconds. Shared helpers and fast cases from mixed files remain available to
lite, with Phase 1 guards covering the rest of the expensive fixtures.

On macOS the full test inventory for all three affected packages matches
the untagged inventory at `d8419234e`. Lite omits the 51 entries below.
`ci-test-shard.sh verify` validates both lane partitions, including the
existing separately selected long packages.

| Full CI selector | Package | Tagged entries |
|---|---|---:|
| `rest 0 3` | `cmd/ws-mcp` | 41 |
| `rest 1 3` | `internal/wslive` | 1 |
| `wsdashboard 0 2` | `internal/wsdashboard` | 3 |
| `wsdashboard 1 2` | `internal/wsdashboard` | 6 |

## `rest 0 3`

- `TestDaemonStartBinaryMinorFloorRefusalAndRollback`
- `TestDaemonStartStartsUnderLegacyLauncherLock`
- `TestDashboardDaemonRunsTheTrackerPoll`
- `TestDashboardSubcommandHoldsTheLockUntilAnAuthenticatedShutdown`
- `TestHostedConnectionSeeingALANChangeReplacesTheDaemon`
- `TestHostedMailboxWaitEndsWithItsConnection`
- `TestHostedMailboxWaitResolvesARelativeRootAgainstTheHelloCwd`
- `TestHostedMailboxWaitWakesOnNamedMail`
- `TestHostedMailboxWaitWokenByMailExitsZeroOnTheStream`
- `TestHostedSessionReleasesItsDashboardSessionAndPresenceWhenItCloses`
- `TestMailboxWaitBoardInboxFlagIgnoresAnInterruptEntry`
- `TestMailboxWaitBoardInboxFlagReportsBothKinds`
- `TestMailboxWaitBoardInboxFlagWakesOnAnInboxEntry`
- `TestMailboxWaitBoardInterruptFlagWakesOnAnInterruptEntry`
- `TestMailboxWaitBoardSteerFlagWakesOnlyOnASteeredEntry`
- `TestMailboxWaitFailsWithGenericErrorExitCodeOnInvalidSessionKey`
- `TestMailboxWaitJSONCarriesRearmField`
- `TestMailboxWaitJSONFormat`
- `TestMailboxWaitJSONTimeoutCarriesRearmField`
- `TestMailboxWaitListeningMarkerLifecycle`
- `TestMailboxWaitRealSubprocessBlocksThenReturnsOnArrival`
- `TestMailboxWaitRearmCommandName`
- `TestMailboxWaitRearmReminderOnMailExit`
- `TestMailboxWaitRearmReminderOnTimeoutExit`
- `TestMailboxWaitRejectsNegativeTimeout`
- `TestMailboxWaitRequiresSessionKey`
- `TestMailboxWaitReturnsImmediatelyOnUnreadReplyMail`
- `TestMailboxWaitSlugEndToEndThroughCLI`
- `TestMailboxWaitTimesOutCleanlyWithDistinguishableExitCode`
- `TestMailboxWaitWarnsWhenSlugIsNotOwned`
- `TestMailboxWaitWithoutBoardInboxFlagIgnoresAnInboxEntry`
- `TestMetaCutoverDirectCallsStdioBarrierAndRecovery`
- `TestMetaCutoverHardKillRejoinHeldLeadAndWorker`
- `TestMetaCutoverInterruptedWithPinnedOldDaemonIntervening`
- `TestMetaCutoverMixedVersionPruneReproduction`
- `TestMetaCutoverPinnedOldBinaryAgainstFencedState`
- `TestMetaCutoverZeroLegacyWritesAndReupgradeFromSQLite`
- `TestServeAnswersToolsWithoutADaemon`
- `TestServeKeepsASameContentDaemonOfAnOlderBuild`
- `TestServeReplacesAnOlderDaemonThatThenOutlivesServe`
- `TestServeReplacesOlderSameVersionBuildWithoutPingPong`

## `rest 1 3`

- `TestSummaryHistoricalReaderWriterPreservesOriginalBytes`

## `wsdashboard 0 2`

- `TestComposerInlineWireAndHelpers`
- `TestDevAssetsIDFollowsEverySourceFragment`
- `TestWhiteboardFragmentChangesFrameAsset`

## `wsdashboard 1 2`

- `TestAgentsIslandBehavior`
- `TestAssetIDFollowsAssetContent`
- `TestDevAssetsIDFollowsTheServedFiles`
- `TestDevAssetsRecomputesSourceMap`
- `TestDevAssetsShowEditsWithoutARestart`
- `TestInlineCapsulesBehavior`

## Verification checkpoint

Mac arm64 verification at `27c1c9c8f` used Go 1.26.2 and generated embedded
workflow packages. The shard and release gate contract tests passed, and
both lane inventories verified 57 packages, including the 2 long packages,
with zero gaps or duplicates. A 20-byte regex cap forced compiled batches
for `wsdashboard 35 2265`. The tagged Node test and the untagged workspace
round trip both executed and passed. Both lanes rejected caller tag flags
with exit 2. The four targeted lite race tests passed at the implementation
checkpoint. Windows amd64 cross-compilation passed, including the review
fixes in the heavy CLI and contract packages.

Representative tagged dashboard Node cases and the development asset
rebuild ran and passed. The historical summary test built and ran both the
pinned writer and mapper. The six CLI cutover cases ran with
`WS_TEST_EMBEDDED_PACKAGES=1` after the review fix. Five passed, including
the interrupted cutover with the real historical daemon. The pinned
fenced-state test passed the historical hosted launcher step and failed
later while waiting for `post-reupgrade-hook-fire`. The same assertion
failed when running only that test. Both logs show the first new daemon's
tracker read canceled before it stopped. Check whether its hook scan
persisted the baseline cursor before shutdown, and whether the second
daemon observed the comment before its own first successful scan.

The concurrent macOS module runs started before the review fixes. Both
reported failures in the caffeinate subprocess, bare command resolution,
and the child compaction restore assertion. The full run also reported
dashboard failures and the historical fixture's missing packaged assets
before the fix. The two module runs still produce their final timings and
counts in the local logs below. The Phase 1 profile records the earlier
warm-cache baseline and expensive lite cases.

- `/private/tmp/ws-lite-66d3c860/phase2-lite.{json,time,summary}`
- `/private/tmp/ws-lite-66d3c860/phase2-full.{json,time,summary}`
- `/private/tmp/ws-lite-66d3c860/phase2-cutover-final.log`
- `/private/tmp/ws-lite-66d3c860/phase2-pinned-isolated.log`
- [Phase 1 macOS lite profile](261130-lite-module-profile-macos.md)

Native Windows CI on the implementation commit remains pending. This
checkpoint leaves the ticket ready for the repeated fixture failure and
the platform acceptance evidence.
