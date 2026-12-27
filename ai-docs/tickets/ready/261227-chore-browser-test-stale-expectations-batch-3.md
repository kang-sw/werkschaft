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
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 453d4387367fdd3c
sage-review-completeness-reviewed: 453d4387367fdd3c
promoted: 2026-12-27
---

# Repair stale browser tests and fixture gaps, third batch

## Background

Shard 2 of the browser lane had 46 reds. Two read-only diagnoses assigned 34 shard-2 tests here,
and shard 3 diagnosis added 2 more tests sharing the same fixtures/harnesses (36 listed tests
total: 35 need a test-side repair — 12 fixture gaps in Phase 1 and 23 stale expectations in
Phase 2, where the product changed on purpose or the test setup lacks a service or helper the
page now uses — and 1, `TestIdeShellPhase2Browser`, was already repaired on develop by
`0d26007f5d` and is listed only for rerun verification). Shard-2 evidence, with a line and a
commit for each test, is in `ai-docs/ref/261227-browser-red-diagnosis-shard2.md` (code read at
`2d53052bf9`); the two shard-3 shared-file additions (`TestConvOlderScrollTurnsBrowser` near-top
case and `TestBoardScrollUpdateBoundaryBrowser` 4 of 28 cases) are grounded directly in source
and commits (`a4f8cf6afe`, `42a85c4aca`, `9a7131ae84`, `assets/dashboard-frames-nav.js:295`,
diagnosis in shard 3 Part A section 2).
Static grounding against HEAD `fcbe5ecaed` verified all 36 Go test declarations under
`agents-plugin-tool/internal/wsdashboard/`, confirmed `onboarding_browser_test.go:3` is in
`package wsdashboard_test`, confirmed `frontend-settings-nav.test.js:131` still pins `17`
against `18` panel rows in `assets/dashboard-settings-catalog.json`, confirmed `desktopShell`
was introduced in `7b895d479a`/`f43f9a7dc2`, and confirmed zero test-function overlap with
batch 1 (`261227-chore-browser-test-stale-expectations-and-fixtures`) or batch 2
(`261227-chore-browser-test-stale-expectations-batch-2`). Nothing was rerun, so each repair below
is a proposal that this ticket verifies.

## Decisions

- (8635), (8636) and (8637) of `261227-chore-browser-test-stale-expectations-and-fixtures` apply
  here too: only tests and fixtures change, and a further failure that looks like a product fault
  is reported and stays red; the daemon configuration comes from `workflowModeTestBackend`
  (`config_workflow_mode_test.go:72`); a test that fails on an unexpected HTTP status logs the
  URL.
- (8654) of the second batch applies too: this batch starts after the first one has landed. It
  does not wait for the second batch.
- Compatibility tier: **T0** against `v0.56.2` (test files and browser test fixtures only; no
  production code, MCP, HTTP, or store changes).

## Constraints

- No new raw waits; conditions only (`ai-docs/manuals/testing.md`,
  `ai-docs/manuals/frontend-authoring.md`). Headless browsers only on the Home Mac.
- Run the listed tests by name (`-tags browser -run '^(...)$'` with `WS_PLAYWRIGHT_MODULE` and
  `PLAYWRIGHT_BROWSERS_PATH` set), never an unfiltered browser shard.
- Conversation scroll product code is frozen by `(2038)=a`: for `TestConvOlderScrollBrowser`
  and `TestConvOlderScrollTurnsBrowser`, edit ONLY the mid-page / near-top measurement in
  shared `testdata/conv-older-scroll.browser.cjs` scoped to `before.st > 0` (leaving
  `scrollTop == 0` — including `near` cycle 1 and the `edge` at-top scenario — on its existing
  box-edge probe until `261227-bug-conversation-text-jumps-when-older-page-lands-at-top` lands),
  and never modify production conversation scroll code.
- Do not mutate shared `startCompanionVrmBrowserFixture` (`companion_vrm_studio_browser_test.go`)
  when binding locks for `TestCompanionClipV2BrowserSpawn` and
  `TestCompanionPuppeteerCompactMessengerBrowser`; bind the lock service per test on `fx.d`.
- Many of these tests stopped at their first check. A repair can uncover a second failure; per
  `(8635)`, report product faults with evidence and leave them red.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 2d53052bf9 (2026-12-27, commit): "Three tickets from the shard 1 browser reds are ready: LAN pages asking local-only routes (8652), Escape in a maximised article (8653)/(8655), and the second batch of stale browser tests (8654)." — bearing: supports
- 0d26007f5d (2026-12-26, commit): "test(wsdashboard): measure the 1100px quota footer budget from the live bar." — bearing: supports
- 735159b959 (2026-12-19, commit): "The assignment permits only the production Settings fixture, the new pre-router browser test, and its fixture; no unrelated stale production expectations were repaired." — bearing: supports
- 0d778f3225 (2026-12-22, commit): "Implements Owner decisions (6501)/(6502)/(6506)/(6507)/(6527) (T0 UI/markup change), superseding the prior conversation collapse contract." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 35 test repairs across Go browser/node test files and paired testdata/*.browser.cjs / frontend-settings-nav.test.js under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | test files and browser test fixtures only per (8635); zero production code or external surface changes |
| scope.new_public_symbol | no | test-only repairs (test-only export in wsdashboard test file for onboarding_browser_test.go in package wsdashboard_test is test-build-only) |
| scope.new_type_contract | no | T0 test-only repairs |
| scope.test_surface | existing | 36 existing Go tests under agents-plugin-tool/internal/wsdashboard/ (12 Phase 1 + 23 Phase 2 + TestIdeShellPhase2Browser rerun) and paired testdata/*.browser.cjs |
| complexity.reuse_points | confirmed | workflowModeTestBackend config_workflow_mode_test.go:72; bindGalleryShellServices gallery_browser_test.go; seedPostCutoverFloor index_test.go; per-test fx.d lock binding pattern from batch 1 |
| complexity.side_effect_risk | low | test and fixture edits isolated to internal/wsdashboard; (8635) forbids product edits and (2038)=a keeps conversation scroll code untouched |
| risk.correctness | moderate | 35 test repairs are unverified until run; fixing a fixture gap or stale expectation can uncover a second failure or real product fault |
| risk.fit | low | blocked-by batch 1 per (8654); shared files (whiteboard_effects_browser_test.go, gallery_browser_test.go, board_snap_deck_browser_test.go) touch disjoint test functions from batches 1 and 2 |
| risk.test | low | every listed test is verified by targeted -tags browser -run '^(...)$' with explicit non-skip pass and condition-based waits only |
| risk.security_or_contract | low | T0; no production, auth, MCP, or persistent store changes |

## Phases

### Phase 1: Fixture gaps

Paths are under `agents-plugin-tool/internal/wsdashboard/`. The details are in Part A and Part B
of `ai-docs/ref/261227-browser-red-diagnosis-shard2.md`.

| Tests | Repair |
|---|---|
| `TestConvSumiVisualBrowser` (`conv_sumi_visual_browser_test.go:49`), `TestReplySplitBrowser` (`reply_split_browser_test.go:23`), `TestRemoteChatE2EBrowser` (`remote_chat_e2e_browser_test.go:85`), `TestRailLifecycleDragBrowser` (`rail_lifecycle_drag_browser_test.go:251`) | Call `seedPostCutoverFloor`; the daemon refuses to start because the holder has no agent record. None of the four reached its real checks yet |
| `TestWhiteboardEffectsViewPreviewBrowser` (`whiteboard_effects_browser_test.go:293`), `TestConvoCrossZoneBrowser` (`convo_cross_zone_browser_test.go:24`), `TestUnifiedCardPageZeroBrowser` (`unified_card_browser_test.go:41`) | Bind config, locks and alerts. CrossZone also needs one tolerance: it waits for a height of at most 22.1 and then wants exactly 22. UnifiedCard: log the URL of the 404 answers first |
| `TestCompactThinkingSpinnerBrowser` (`compact_thinking_spinner_browser_test.go:28`), `TestInsightsPageBrowser` (`insights_browser_test.go:22`) | Bind config (`workflowModeTestBackend`) |
| `TestCompanionClipV2BrowserSpawn` (`companion_clip_mark_spawn_browser_test.go:57`), `TestCompanionPuppeteerCompactMessengerBrowser` (`companion_puppeteer_browser_test.go:30`) | Bind the lock service per test on `fx.d` (without mutating shared `startCompanionVrmBrowserFixture`) |
| `TestOnboardingSettingsCompactionBrowser` (`onboarding_browser_test.go:165`) | Bind locks and alerts; the file is in `package wsdashboard_test` (`:3`), so the helpers need a test export |

### Phase 2: Stale expectations

| Tests | Repair |
|---|---|
| `TestBoardCenterAnchorBrowser` (`board_center_anchor_browser_test.go:14`), `TestBoardScrollUpdateBoundaryBrowser` (`board_scroll_update_boundary_browser_test.go:10`, 4 of 28 cases) | Stub `routerFrameHeights` and `routerFrame` once in shared `testdata/board-scroll-update-boundary-fixture.cjs` (`applyFrameHeights` calls `routerFrameHeights` first at `assets/dashboard-frames-nav.js:295`, introduced in `9a7131ae84`, leaving frames at 40 px and timing out `:102`). Record the failing cases on the unchanged base before repairing; rerun `TestBoardCenterAnchorBrowser` first since most of its steps have never run |
| `TestBoardFrameBands` (`board_frame_bands_browser_test.go:25`), `TestBoardFramesMountLazily` (`board_frame_lazy_browser_test.go:152`) | Add `frameUnband` to the extracted functions |
| `TestBoardSnapDeckP3Browser` (`board_snap_deck_browser_test.go:59`), `TestBoardSnapDeck0512Browser` (`board_snap_deck_0512_test.go:18`) | Stub `desktopShell` as false; confirm the introducing commit (`7b895d479a`/`f43f9a7dc2`) |
| `TestConversationPresentationMergePreservesIdentityAndDisclosures` (`conversation_navigation_test.go:135`) | Extract `convoWBIndex` with its helpers |
| `TestCompactComposerBrowser` (`compact_composer_browser_test.go:22`), `TestWrefHoverBrowser` (`wref_hover_browser_test.go:23`) | Load `layout-phase.js` first |
| `TestBoardHoldHeaderOverviewRailBrowser` (`board_hold_header_overview_rail_browser_test.go:23`) | Measure `.d-ov-panel-bg`, not the whole panel |
| `TestEntryRowsBrowser` (`entry_rows_browser_test.go:23`) | The log row itself is the link since `a2fb619322`; click it |
| `TestGalleryBrowser` (`gallery_browser_test.go:161`) | Make some log lines replies so that the pane is tall enough to scroll |
| `TestBand3BoardWidthDoesNotLeakBrowser` (`band3_boardw_browser_test.go:24`) | Check that the old `bb` value has no effect and that `ws.dashboard.convow` changed |
| `TestConvOlderScrollBrowser` (`conv_older_scroll_browser_test.go:24`) and `TestConvOlderScrollTurnsBrowser` (`conv_older_scroll_browser_test.go:55`), mid-page / near-top loads only | In shared `testdata/conv-older-scroll.browser.cjs`, record the failing values on the unchanged base first, then measure the row's text below `.conv-date-sep` ONLY when `before.st > 0` (mid-page / near-top loads where the 51 px shift is the date separator inside the oldest loaded row from `a4f8cf6afe`/`42a85c4aca`, while the next row stays at 39); keep the existing box-edge measure when `before.st === 0` (so `near` cycle 1 and `edge` stay on their existing box-edge probe while cycle 2 uses the `.conv-date-sep` text probe, never editing frozen `(2038)=a` scroll product code). Verify in the test output that `near` passes (if `TestConvOlderScrollTurnsBrowser` fails at `scrollTop 0`, report it per `(8635)` rather than changing `before.st === 0`); leave any at-top `edge` failure already observed on the unchanged base to `261227-bug-conversation-text-jumps-when-older-page-lands-at-top` with base-run evidence in the Result |
| `TestTierRoutingUIBrowser` (`tier_routing_browser_test.go:162`) | Use another role with a packaged default instead of the hidden `implementer` |
| `TestShellVanishBrowser` (`shell_vanish_browser_test.go:22`) | Compute the expected color from the current scrim, light and dark |
| `TestRailWorktreeFoldBrowser` (`rail_worktree_fold_browser_test.go:34`) | Expect `.rnew` visible at rest; check the gear line after it |
| `TestCompanionSettingsBrowser` (`companion_settings_browser_test.go:27`) | Expect the throttle knob above the gear, without overlap |
| `TestCompanionRigStudioPhoneParityBrowser` (`companion_rig_studio_phone_parity_browser_test.go:18`) | Expect the phone visible for the clip that owns it; keep the strict table for `idle_parity_qa` |
| `TestCompanionStageWindowBrowser` (`companion_stage_window_browser_test.go:17`) | Move the activity time back through the test's own seam; do not lengthen the timeout |
| `TestAuditRowsBoundBrowser` (`audit_rows_bound_browser_test.go:26`) | Count the rows outside the closed banner, and check that the banner holds exactly one row |
| `TestFrontendSettingsNav` (`settings_bundle_client_browser_test.go:49`, `frontend-settings-nav.test.js:131`) | Take the number of settings from the catalog (`18` on HEAD) instead of hardcoding `17` |

`TestIdeShellPhase2Browser` (`ide_shell_phase2_browser_test.go:28`) is already repaired on develop
(`0d26007f5d`); only rerun it.

Verification for both phases (run from `agents-plugin-tool/`):

- Each listed test either passes by name
  (`go test -tags browser -run '^(...)$' ./internal/wsdashboard`, with `WS_PLAYWRIGHT_MODULE`
  and `PLAYWRIGHT_BROWSERS_PATH` set, producing an explicit `--- PASS` and not a skip), or
  stays red only on (a) a newly uncovered product fault with evidence recorded in the Result
  per `(8635)`, or (b) an already-known at-top `edge` failure already observed on the unchanged
  base (recorded with base-run evidence in the Result and owned by
  `261227-bug-conversation-text-jumps-when-older-page-lands-at-top`) once this ticket's own
  repaired `near` case passes in the log (a new regression on a previously passing `edge` case
  is NOT excused).
- For every changed expectation the Result names the commit that changed the product on purpose.
- If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`)
  has landed, remove the entries of the repaired tests and move any test that stays red to its
  owning ticket (filing a follow-up ticket and noting it in the Result if no existing ticket owns
  the exposed product fault; otherwise note in the Result that the allow-list has not landed yet).
