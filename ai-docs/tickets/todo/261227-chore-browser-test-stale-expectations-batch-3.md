---
title: "대시보드 브라우저 테스트: 예전 기준과 부족한 환경 바로잡기 (세 번째 묶음)"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: prerequisite; brings the fixture pattern and the logging of failed request URLs used here
  261227-chore-browser-test-stale-expectations-batch-2: the same work for shard 1; both edit whiteboard_effects_browser_test.go, in different tests
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261227-bug-exec-chips-missing-in-badge-strip: owns TestExecHUDChangesScaleBrowser and TestComposerExecJobsRetryBrowser
  261227-bug-lan-viewer-requests-local-only-routes: owns TestExecCompletionRowBrowser
  261227-bug-board-filter-arrow-key-focus-jumps-back: owns TestBoardStateFilterBrowser
  261227-bug-conversation-text-jumps-when-older-page-lands-at-top: owns the at-top case of TestConvOlderScrollBrowser
  261227-research-browser-red-leftovers: owns the reds of this shard whose cause is still open
---

# Repair stale browser tests and fixture gaps, third batch

## Background

Shard 2 of the browser lane had 46 reds. Two read-only diagnoses found that 33 of them are faults
of the tests and still need a repair: the product changed on purpose, or the test's setup lacks a
service or a function that the page now uses. The evidence, with a line and a commit for each
test, is in `ai-docs/ref/261227-browser-red-diagnosis-shard2.md` (code read at `2d53052bf9`).
Nothing was rerun, so each repair below is a proposal that this ticket verifies.

## Decisions

- (8635), (8636) and (8637) of `261227-chore-browser-test-stale-expectations-and-fixtures` apply
  here too: only tests and fixtures change, and a further failure that looks like a product fault
  is reported and stays red; the daemon configuration comes from `workflowModeTestBackend`; a
  test that fails on an unexpected HTTP status logs the URL.
- (8654) of the second batch applies too: this batch starts after the first one has landed. It
  does not wait for the second batch.
- Compatibility tier: T0 (test files and fixtures only).

## Constraints

- No new raw waits; conditions only (`ai-docs/manuals/testing.md`,
  `ai-docs/manuals/frontend-authoring.md`). Headless browsers only on the Home Mac.
- Run the listed tests by name, never an unfiltered browser shard.
- Many of these tests stopped at their first check. A repair can uncover a second failure.

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`. The details are in Part A and Part B
of the reference file.

| Tests | Repair |
|---|---|
| `TestConvSumiVisualBrowser`, `TestReplySplitBrowser`, `TestRemoteChatE2EBrowser`, `TestRailLifecycleDragBrowser` | Call `seedPostCutoverFloor`; the daemon refuses to start because the holder has no agent record. None of the four reached its real checks yet |
| `TestWhiteboardEffectsViewPreviewBrowser`, `TestConvoCrossZoneBrowser`, `TestUnifiedCardPageZeroBrowser` | Bind config, locks and alerts. CrossZone also needs one tolerance: it waits for a height of at most 22.1 and then wants exactly 22. UnifiedCard: log the URL of the 404 answers first |
| `TestCompactThinkingSpinnerBrowser`, `TestInsightsPageBrowser` | Bind config |
| `TestCompanionClipV2BrowserSpawn`, `TestCompanionPuppeteerCompactMessengerBrowser` | Bind the lock service per test on `fx.d` |
| `TestOnboardingSettingsCompactionBrowser` | Bind locks and alerts; the file is in package `wsdashboard_test`, so the helpers need a test export |

### Phase 2: Stale expectations

| Tests | Repair |
|---|---|
| `TestBoardCenterAnchorBrowser` | Stub `routerFrameHeights` and `routerFrame` in the harness. Rerun this one first: most of its steps have never run |
| `TestBoardFrameBands`, `TestBoardFramesMountLazily` | Add `frameUnband` to the extracted functions |
| `TestBoardSnapDeckP3Browser`, `TestBoardSnapDeck0512Browser` | Stub `desktopShell` as false; name the commit that added the call |
| `TestConversationPresentationMergePreservesIdentityAndDisclosures` | Extract `convoWBIndex` with its helpers |
| `TestCompactComposerBrowser`, `TestWrefHoverBrowser` | Load `layout-phase.js` first |
| `TestBoardHoldHeaderOverviewRailBrowser` | Measure `.d-ov-panel-bg`, not the whole panel |
| `TestEntryRowsBrowser` | The log row itself is the link since `a2fb619322`; click it |
| `TestGalleryBrowser` | Make some log lines replies so that the pane is tall enough to scroll |
| `TestBand3BoardWidthDoesNotLeakBrowser` | Check that the old `bb` value has no effect and that `ws.dashboard.convow` changed |
| `TestConvOlderScrollBrowser`, mid-page case only | Measure the row's text below `.conv-date-sep`, not the box edge. The at-top case belongs to `261227-bug-conversation-text-jumps-when-older-page-lands-at-top`; do not change it here |
| `TestTierRoutingUIBrowser` | Use another role with a packaged default instead of the hidden `implementer` |
| `TestShellVanishBrowser` | Compute the expected color from the current scrim, light and dark |
| `TestRailWorktreeFoldBrowser` | Expect `.rnew` visible at rest; check the gear line after it |
| `TestCompanionSettingsBrowser` | Expect the throttle knob above the gear, without overlap |
| `TestCompanionRigStudioPhoneParityBrowser` | Expect the phone visible for the clip that owns it; keep the strict table for `idle_parity_qa` |
| `TestCompanionStageWindowBrowser` | Move the activity time back through the test's own seam; no longer timeout |
| `TestAuditRowsBoundBrowser` | Count the rows outside the closed banner, and check that the banner holds exactly one row |
| `TestFrontendSettingsNav` | Take the number of settings from the catalog instead of 17 |

`TestIdeShellPhase2Browser` is already repaired on develop (`0d26007f5d`); only rerun it.

Verification for both phases:

- Each listed test passes by name with Playwright enabled, as an explicit pass and not a skip.
- For every changed expectation the Result names the commit that changed the product on purpose.
- If the browser lane's allow-list has landed, remove the entries of the repaired tests and move
  a test that stays red to the ticket that owns it.
