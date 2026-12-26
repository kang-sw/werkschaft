---
title: "대시보드 브라우저 테스트: 예전 기준과 부족한 환경 바로잡기 (두 번째 묶음)"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: prerequisite; the first batch, brings the fixture pattern and the logging of failed request URLs used here
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261227-bug-exec-chips-missing-in-badge-strip: owns TestLocksTimelineBrowser, TestExecHUDReviewBrowser, TestExecHUDChangesBadgesBrowser and TestExecHUDChangesOrderingBrowser
  261227-research-browser-red-leftovers: owns the reds of this shard whose cause is still open
  261213-chore-wire-pure-node-dashboard-tests-into-verify: lists TestDashboardConfirmation as a kept test, without a repair
---

# Repair stale browser tests and fixture gaps, second batch

## Background

Shard 1 of the browser lane had 36 reds. Two read-only diagnoses found that 24 of them are
faults of the tests: the product changed on purpose, or the fixture lacks a service that the
page asks for. The evidence, with a line and a commit for each test, is in
`ai-docs/ref/261227-browser-red-diagnosis-shard1.md` (code read at `c52cfad9ed`). Nothing was
rerun, so each repair below is a proposal that this ticket verifies.

## Decisions

- (8635), (8636) and (8637) of the first batch apply here too: only tests and fixtures
  change, and a further failure that looks like a product fault is reported and stays red;
  the daemon configuration comes from `workflowModeTestBackend`; a test that fails on an
  unexpected HTTP status logs the URL.
- (8654) This batch starts after the first one has landed, because it uses that batch's
  fixture pattern for the lock service and its URL logging. Settled by the lead as a
  technical item under the Owner's standing low-risk autonomy.
  Rejected: adding these tests to the first ticket, which is already being implemented.

## Constraints

- No new raw waits; conditions only. Headless browsers only on the Home Mac.
- Compatibility tier T0: test files and fixtures only.

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`.

| Test | Repair |
|---|---|
| `TestDaemonControlBrowser` | Pass `Config`; wait for a rendered settings row before asking for the DOM. If it still fails, report it as a possible fault of the dashboard DOM tool |
| `TestBundleBadgeSurfacesBrowser` | Call `seedPostCutoverFloor` |
| `TestCompanionClipV2Browser`, `TestCompanionDirectorLayersPopBrowser`, `TestCompanionVrmLaptopVariantsBrowser` | Bind the lock service, as the first batch does for `TestCompanionVrmBadgeBrowser` |
| `TestTicketMapGraphBrowser` | Pass `Config`; the touch and performance runs after it have not been reached yet |
| `TestWactBrowser` | Pass `Config`, bind the shell services, log the URL of failed requests |
| `TestWhiteboardEffectsBrowser` | Pass `Config` and bind the lock service |
| `TestCommandShortcutAndMiniFrameBrowser`, HTTP part only | Serve locks, cron and exec changes. The Escape failure at `command-shortcut-mini.browser.cjs:574` has an open cause and stays with the research ticket |
| `TestBoardTopicMaximizeBrowser` | Serve `/board/topics` and wait for the topic body before adding the spacer. If heights 732 and 2268 still differ with a loaded body, it is a real overlap fault: report it |

### Phase 2: Stale expectations

| Test | Repair |
|---|---|
| `TestBoardTopicUnitsBrowser` | Compare key and hash for all topics; compare the text after scrolling each topic into view, which also proves that a body fills |
| `TestTopicRangeGapBrowser`, four layout subtests | Compare the `data-from-at` and `data-to-at` values, not the label |
| `TestTopicRangeGapBrowser`, F2 | Move the focus out before the collapse; then check the row key instead of the node |
| `TestBoardPanelFullscreenIdentityBrowser` | Scroll back, then check that the row with the same `data-row` is there |
| `TestBoardSnapDeckP2Browser` | Load the layout scheduler first, as the p1, p3 and p4 tests do |
| `TestConversationLiveCallGraftBrowser` | Include `entriesBox` in the extract |
| `TestOutboxBubbleHydratesUserCommandCard` | Include `outboxText` in the extract |
| `TestMockupFrameMountUnmountReuseAndSearch` | Include `frameUnband` in the extract |
| `TestCompactMessengerSubagentToolRowBrowser` | Wrap `#agisland` and `#convo` in `.convo-shell` |
| `TestLoginGateBrowser` | Drive the daemon's `secretNow` from the fixture and pass the 2-second window after each deletion of the secret (also before the WebSocket step). The window itself is intended (`301517e9f0`) and stays |
| `TestHUDOrgChartBrowser` | Add the state `compacting` |
| `TestSettingsIAReorgBrowser` | Take the count from the settings catalog instead of 17 |
| `TestSettingsProductionBrowser` | Expect the declared `agy.*` keys, and check the dashboard count in the same loop |
| `TestAppearanceFontsBrowser` | Open a section with rows before the wait; no font check has run so far |
| `TestDashboardConfirmation` | Add the joined `dashboard-companion.js` to the parsed sources; the Node cases behind it do not run today |
| `TestFrontendLoafPhase1Contracts` | Count only the pill's own queued writes, or load the pill without the pager; print the keys of the two leftover writes first |

`TestFilesMkdirBrowser` is repaired on develop (`a3c83926e1`); only rerun it.

Verification for both phases:

- Each listed test runs by name with `-tags browser` and shows an explicit pass, no skip.
- A repaired test may show a further failure behind the first one. If that looks like a
  product fault, leave it red and report it with evidence.
- For every changed expectation the Result names the commit that changed the product on
  purpose.
- If the browser lane's allow-list names a repaired test, remove its entry; move the entry
  of a test that stays red to the ticket that owns it.
