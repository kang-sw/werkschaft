---
title: "대시보드 브라우저 테스트: 예전 기준과 부족한 환경 바로잡기 (네 번째 묶음)"
blocked-by: 261227-chore-browser-test-stale-expectations-batch-3
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: the first batch; brings the fixture pattern and the logging of failed request URLs used here
  261227-chore-browser-test-stale-expectations-batch-3: prerequisite; adds the frameUnband and desktopShell stubs that three tests here need too
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261227-research-browser-red-leftovers: owns the reds of this shard whose cause is still open
  261213-chore-wire-pure-node-dashboard-tests-into-verify: also names TestCompanionChoiceContracts
---

# Repair stale browser tests and fixture gaps, fourth batch

## Background

Shard 3 of the browser lane had 45 reds, and one more test in `internal/mcp` and one in
`internal/wswhiteboard` were red. Read-only diagnoses found that 23 of these 47 are faults of the
tests, still need a repair and belong here: the product changed on purpose, or the test's setup
lacks a service or a function that the page now uses. The evidence, with a line and a commit for
each test, is in `ai-docs/ref/261227-browser-red-diagnosis-shard3.md` (code read at `dfc3d3edc3`,
logs from `a05b23ceec`). One test of shard 2 is added, because no ticket took it:
`TestComposerExecJobsRetryBrowser` (`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, Part B);
the third batch names another owner, but that ticket landed without it. Nothing was rerun, so each repair below is a proposal that this ticket
verifies.

## Decisions

- (8635), (8636) and (8637) of `261227-chore-browser-test-stale-expectations-and-fixtures` apply
  here too: only tests and fixtures change, and a further failure that looks like a product fault
  is reported and stays red; the daemon configuration comes from `workflowModeTestBackend`; a
  test that fails on an unexpected HTTP status logs the URL.
- (8703) This batch starts after the third one has landed. Rejected: run both at the same time,
  because three tests here need the same stubs that the third batch adds.
- (8704) `TestViewedPerformanceBrowser` counts work, not time, and two of its limits are older than
  the rolling history. A panel resize may take at most one frame and still no capture. For the
  initial load the test holds the measuring clock still, and the limit is then the resulting
  count, at most 3. If the count is higher with a still clock, the limit does not change and the
  test goes to `261227-research-browser-red-leftovers`. Rejected: raise the limits to the numbers
  seen on each host, because the test would then no longer notice extra work.
- Compatibility tier: T0 (test files and fixtures only).

## Constraints

- No new raw waits; conditions only (`ai-docs/manuals/testing.md`,
  `ai-docs/manuals/frontend-authoring.md`). Headless browsers only on the Home Mac.
- Run the listed tests by name, never an unfiltered browser shard.
- Most of these tests stopped at their first check. A repair can uncover a second failure.
- The conversation and board scroll code does not change here.

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`. The details are in Part A and Part B
of the reference file.

| Tests | Repair |
|---|---|
| `TestConvUXRestyleLivePolishBrowser`, `TestRailHorizontalScrollBrowser` | Call `seedPostCutoverFloor`; the daemon refuses to start because a holder has no agent record. Neither reached its real checks yet |
| `TestGitPageBrowser`, `TestLocksDeclaredLanesBrowser`, `TestBgExecMonitorBrowser` | Bind config. For the last two, log the URLs of the 500 answers first |
| `TestCompanionVrmSpeechBrowser`, `TestCompanionVrmPhase2StudioBrowser`, `TestCompanionEmptyStateBrowser` | Bind the lock service per test; leave the shared `startCompanionVrmBrowserFixture` as it is. For the Studio test, log the URL of the 503 first |
| `TestCompanionSettingsVrmAndThemeBrowser` | Bind the lock service and a Companion Brain callback (`SetCompanionBrain`) |
| `TestOverlayBrokerBrowser` | Bind locks and alerts |
| `TestWorkpanelBrowser` | Bind config, locks, alerts, exec changes and exec jobs |
| `TestCompanionChoiceContracts` | Load the harness code with `readAssetSource`, which joins both files; `leadModelEntries` moved to `dashboard-lead-permissions-ui.js` in `0d3fbfedaa` |

### Phase 2: Stale expectations

| Tests | Repair |
|---|---|
| `TestBoardFramesMountPaced` | Add `frameUnband` to the extracted functions (`board_frame_lazy_browser_test.go`) |
| `TestFrontendViewportFirstSwitchContracts` | Add `frameOwnNear` to the extracted functions (`frontend-viewport-first-switch.test.js`) |
| `TestBoardSnapDeckP4Browser`, `TestBoardOverviewTranslucentOverlayBrowser` | Stub `desktopShell` as false. No real check of the second one has run yet |
| `TestPanelRecapHeadBrowser` | Expect two lines and the matching height; the recap moved into the topic head in `dbec4b403f` |
| `TestTicketMapBrowser` | `/` opens the global command popup since `5fe702084a`; repair it like the Dock variant in the first batch and focus `#tmq` in another way for the steps after it |
| `TestWrefProductionBrowser` | Open the folded run of log lines before the click (inferred cause, `0cbc03abad`) |
| `TestCompanionStateMachineStudioBrowser` | Expect `active` for a pack without a script (`e65bd7dd03`) and correct the comment above it |
| `TestComposerExecSharedModelHistoryBrowser`, `TestComposerExecJobsRetryBrowser` | Add `origin: "user"` to the seeded job rows: the owner history keeps only the user's own jobs since `c9b92e07ba` |
| `TestDashboardHistoryWaterfallBrowser` (`internal/mcp`) | The palette searches through `/board/search` since `7b0772df61`: expect no whole-topic and no `board/topics` read, and check that the search answer contains the wanted row. Correct line 427 and the comment at line 9 too |
| `TestViewedPerformanceBrowser` (`internal/wswhiteboard`) | See (8704) |

Verification for both phases:

- Each listed test passes by name with Playwright enabled, as an explicit pass and not a skip.
- For every changed expectation the Result names the commit that changed the product on purpose.
- If the browser lane's allow-list has landed, remove the entries of the repaired tests and move
  a test that stays red to the ticket that owns it.
