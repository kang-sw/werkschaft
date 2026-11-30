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

The retry compared the exact test on the implementation merge base
`d8419234e` in the same embedded-package environment. It failed earlier
at hosted startup because its pinned archive also lacked the generated
inventory. A second base run added only the pinned asset build and cursor
diagnostics in the disposable source archive. It passed, and its SQLite
inspection found zero hook cursor rows after the first upgraded daemon
stopped and one after re-upgrade. That control shows the older fixture
could reach the second daemon without a cursor. The hook runner treats
events found on a first scan with no cursor as baseline events. The
fixture previously wrote the legacy hook configuration after stopping
the pinned daemon, so there was no legacy hook cursor to import.

The revised fixture configures hooks before the pinned daemon starts and
waits for its atomic legacy cursor file before stopping it. The assertions
for disabled old-daemon hooks, post-reupgrade delivery, and reload without
replaying the earlier event remain in place.

The concurrent macOS module runs started before the review fixes. The lite
run finished in 1,196.04 seconds with exit 1 and three failing packages.
Caffeinate subprocess tests failed in `internal/wsawake`, bare command
resolution failed in `internal/execjob`, and `internal/wsagent` reported
failures in child compaction restore ordering, same-second expiry, and
dashboard publication after worker rejoin. The full run took 1,350.45 seconds and exited 1 with five failing packages.
It reproduced the caffeinate, bare command, and compaction failures.
`internal/wsdashboard` failed native Pi response validation and the
parallel teardown timing assertion. `cmd/ws-mcp` failed because the pinned
daemon lacked embedded packages before the fix described above.

| Package | Lite seconds | Pass / Skip / Fail | Full seconds | Pass / Skip / Fail |
|---|---:|---:|---:|---:|
| `cmd/ws-mcp` | 8.181 | 131 / 85 / 0 | 612.290 | 251 / 5 / 1 |
| `internal/wsdashboard` | 179.449 | 1177 / 1144 / 0 | 947.698 | 2156 / 172 / 2 |
| `internal/wswhiteboard` | 570 | 621 / 78 / 0 | 603.315 | 676 / 23 / 0 |
| `internal/wsagent` | 674.682 | 1459 / 51 / 3 | 722.192 | 1508 / 4 / 1 |
| `internal/mcp` | 1192.037 | 1662 / 78 / 0 | 1346.232 | 1731 / 9 / 0 |

Package times reflect concurrent execution. The Phase 1 profile records
the warm-cache baseline and expensive lite cases.

- `/private/tmp/ws-lite-66d3c860/phase2-lite.{json,time,summary}`
- `/private/tmp/ws-lite-66d3c860/phase2-full.{json,time,summary}`
- `/private/tmp/ws-lite-66d3c860/phase2-cutover-final.log`
- `/private/tmp/ws-lite-66d3c860/phase2-pinned-isolated.log`
- `/private/tmp/ws-lite-66d3c860/phase2-pinned-base-exact.log`
- `/private/tmp/ws-lite-66d3c860/phase2-pinned-base-asset-control.log`
- [Phase 1 macOS lite profile](261130-lite-module-profile-macos.md)

## Sequential macOS verification after the fixture fix

| Check | Result |
|---|---|
| `internal/wsawake` lite | Passed in 2.402 s |
| `internal/execjob` lite | Passed in 26.912 s |
| `internal/wsagent` full | Passed in 212.443 s |
| `internal/wsdashboard` full | 536.073 s, with only the baseline Pi failure below |
| `cmd/ws-mcp` full | Passed in 293.796 s, including the pinned cutover fixture |
| `TestCITestShardSelection` and `TestCIReleaseLongSkipGate` | Passed |
| `ci-test-shard.sh verify` | Both inventories covered 57 packages with zero gaps or duplicates |
| Full dashboard with a 20-byte batching threshold | Both selected tests executed and passed in separate compiled batches |
| Tagged historical summary compatibility | Passed in 4.684 s |
| Windows amd64 module-wide `go vet` | Passed with and without the heavy tag |

`TestPiNativeRespondValidation` failed on both `d8419234e` and
`0d7ef4a45` with `stream closed before "done"; got [progress error]`.
Its existing fake Pi helper writes an API-key credential entry without a
key. The credential readiness check requires a populated key. The parallel
teardown test passed on both trees in that same isolated comparison.

The lead accepted the sequential macOS checks and Windows cross-target
vet and compilation as local acceptance evidence. Native Windows
execution remains part of the GitHub Actions matrix after integration.
