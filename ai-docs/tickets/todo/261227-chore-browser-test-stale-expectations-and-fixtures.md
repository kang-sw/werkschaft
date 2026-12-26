---
title: "대시보드 브라우저 테스트: 예전 화면 기준과 부족한 테스트 환경 바로잡기"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are repaired
  261213-chore-wire-pure-node-dashboard-tests-into-verify: owns TestFrontendCompanionSceneryLifecycleContracts; does not match memo_test.cjs
  261227-bug-small-visual-faults-from-browser-lane: removes the slash hints that TestTicketMapDockBrowser meets
---

# Repair stale expectations and fixture gaps in the dashboard browser tests

## Background

The first shard of the new browser lane ran 205 tests of `internal/wsdashboard` and 40 were
red. Two read-only diagnoses found that most of them are faults of the tests: the product
changed on purpose and the test did not follow, or the fixture lacks a service that the page
now asks for. The evidence, with a line and a commit for each test, is in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`. Nothing was rerun by the diagnoses, so
each repair below is a proposal that this ticket verifies.

## Decisions

- (8635) The repair changes tests and fixtures only. When a repair shows a further failure
  that looks like a product fault, the worker reports it with evidence and leaves the test
  red; it does not bend the expectation.
  Rejected: product changes in this ticket, because they would hide in a large test diff.
- (8636) Fixtures that need the daemon configuration take it from `workflowModeTestBackend`,
  as `3106e0130b` did for `TestGalleryLaunchBrowser`.
  Rejected: ignoring status 500 in the tests, because a real 500 would pass too.
- (8637) A test that fails on an unexpected HTTP status logs the URL of that request.

## Constraints

- No new raw waits; conditions only, as the testing manual says.
- `TestSettingsAndEmptyRootBrowser` is not part of this ticket.

## Phases

### Phase 1: Fixture gaps

| Test | Repair |
|---|---|
| TestGalleryGlobalPanelsBrowser, TestGlobalDockingBrowser, TestPreviewRegionBrowser, TestPreviewEditBrowser, TestWhiteboardReplyBrowser | Pass a Config from `workflowModeTestBackend` |
| TestDaemonGuideIntroBrowser | Config, and bind the shell services (`bindGalleryShellServices`) |
| TestHUDExecBadgesBrowser | Config; the cause is inferred, so confirm it by the logged URL |
| TestCompanionVrmBadgeBrowser | Log the URL of the 503, then bind the service or allow that one route |
| TestRailSessionMigrateBrowser, TestSettingsGearScopeBrowser, TestSettingsSectionTabBrowser | Call `seedPostCutoverFloor` in the daemon options |
| TestChatBlockActionsBrowser | Remove `data-wb-init` in the static fixture page |
| TestWheelZoomBrowser, and `testdata/fullscreen-width.browser.cjs` with the same gap | Load `layout-phase.js` |
| TestOverlayBrokerPairedBrowser, first half | Let the route for `/api/locks` accept a query |
| TestSessionSwapSafeGateBrowser | Give the popup stub a `currentTarget` with a topic |

`frame_embed_clip` in TestPreviewRegionBrowser and the second half of
TestOverlayBrokerPairedBrowser have a separate open cause; see
`261227-research-browser-red-leftovers`.

Verification: each test passes alone and in its shard, or the Result names the next failure
with evidence.

### Phase 2: Stale expectations

| Test | Repair |
|---|---|
| TestBoardKeepsUnchangedEntryFrames | Add `frameUnband` to the function list |
| TestBoardSnapDeckFeelBrowser | Stub `routerFrameHeights`, and check `routerFrame` and `frameUnband` |
| TestBoardNoteTypingBrowser | Also extract `topicNoteEntries` |
| TestMemoScript | Run the file by path instead of stdin |
| TestEntryRowsMissingBaselineBrowser | Wait for the applied region after each send |
| TestPanelRowsBrowser | Drop `#drsheet`; drop `#p-tickets` if the page has none |
| TestParentSessionBrowser | Expect kind `swap` |
| TestRailNavigationBrowser | Expect `upbtn` after `#gear`, then `camera` |
| TestTicketMapDockBrowser | Expect the command popup on `/`, and focus the search by a click |
| TestCompanionRigStudio4PaneBrowser | No idle wait while the simulator plays |
| TestCompanionVrmStep4Phase1Browser | Probe beside the figure and clear of the resize knob |
| TestSelectionNoteBrowser | Press at a tenth of the character's width; log its edges first |

Verification: as in Phase 1. For every changed expectation the Result names the commit that
changed the product on purpose.
