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
completed: 2026-12-27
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

### Result (0c030d78e6) - 2026-12-27

- **Landed (commits `09d0dd3c4b`, `00ac7df978`, `937ef5851a`, `fad8abacfa`, `40886c394b`, `8394506eaf`, `bcef788fd4`, `0439706485`, `0c030d78e6`; tests/fixtures only per `(8635)`, T0):**
  - Seeded post-cutover floor (`seedPostCutoverFloor`) in `TestConvSumiVisualBrowser`, `TestReplySplitBrowser`, `TestRemoteChatE2EBrowser`, and `TestRailLifecycleDragBrowser` (also resolved Playwright cache path before overriding `HOME` in `rail_lifecycle_drag_browser_test.go`).
  - Bound config (`workflowModeTestBackend`) and gallery shell services (locks/alerts) in `TestWhiteboardEffectsViewPreviewBrowser` (`whiteboard_effects_browser_test.go` +2 lines, `whiteboard-view-preview-browser.cjs` +1 line to keep Batch 2 overlap minimal), `TestConvoCrossZoneBrowser` (with 0.1px geometry tolerance matching its existing `<= 22.1` wait), `TestUnifiedCardPageZeroBrowser` (added HTTP `>= 400` URL logging per `(8637)`), `TestCompactThinkingSpinnerBrowser`, `TestInsightsPageBrowser`, and `TestOnboardingSettingsCompactionBrowser` (via browser-tag-only test export `onboarding_export_test.go` in `wsdashboard` with `t.Cleanup` ordering before `d.Close`).
  - Bound lock service per test on `fx.d` in `TestCompanionClipV2BrowserSpawn` and `TestCompanionPuppeteerCompactMessengerBrowser` without mutating shared `startCompanionVrmBrowserFixture`.
  - Follow-up test-only repairs uncovered after `TestRemoteChatE2EBrowser` reached its assertions: on-demand `site/remote/app.mjs` build + config/shell service binding (`937ef5851a`); localized `ko-KR` push copy (`768bd19c3f`/`223a421972`) and condition-based SW activation wait replacing unawaited stale v3 cache wait (`8394506eaf`); Chromium 1255 headless SW crash stubs (`getNotifications`, `setAppBadge`, `clearAppBadge` added in `54a2ca748b`/`2494403337`, restored in `finally`, `bcef788fd4`, `0439706485`, `0c030d78e6`); Serve-tab selectors updated for the account-shared relay card prepended by `d74bde6017` (`.rc-serve-advanced:not(.rc-acct-join)` in `remote-chat-redesign.browser.cjs:169` and scanning `.rc-serve-progress` in `remote-chat-e2e.browser.cjs:543,545`); and non-digit boundary regex `/(?<![0-9])1:1(?![0-9])/` in `remote-chat-redesign.browser.cjs:40` to avoid clock-dependent false positives on ISO timestamps in device `last_seen_at` (e.g. `00:41:14Z`).
- **Verification (11/12 PASS, 1/12 RED on confirmed product fault):**
  - PASS: `TestConvSumiVisualBrowser`, `TestReplySplitBrowser`, `TestRemoteChatE2EBrowser` (27.03s on `0c030d78e6`), `TestRailLifecycleDragBrowser`, `TestWhiteboardEffectsViewPreviewBrowser`, `TestConvoCrossZoneBrowser` (9.01s on `40886c394b`), `TestCompactThinkingSpinnerBrowser`, `TestInsightsPageBrowser`, `TestCompanionClipV2BrowserSpawn`, `TestCompanionPuppeteerCompactMessengerBrowser`, `TestOnboardingSettingsCompactionBrowser`.
  - RED (product fault #1, stays red per `(8635)`): `TestUnifiedCardPageZeroBrowser` — fails with 7 HTTP 404 responses on `/s/livesession/exec/bg/changes` and `/s/livesession/exec/bg/jobs`. `startPageFixture` sets `Hosted: false` (`pages_test.go:172`); `exec_hud.go:218` and `exec_hud_changes.go:96,141` reject `!Hosted` with 404; `bgExecFetchList` (`assets/dashboard-bg-exec-monitor-state.js:482`) fetches exec HUD routes without checking `data-hosted`. (The `937ef5851a` exec-jobs binding did not affect the 404 and was reverted in `fad8abacfa`.)
- **Allow-list:** `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` is still in `ready/` with no completed phases; its browser allow-list has not landed yet.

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

### Result (0c030d78e6) - 2026-12-27

- **Landed (commits `937ef5851a`, `1126896337`, `720d823ee2`, `fad8abacfa`, `40886c394b`, `8394506eaf`, `bcef788fd4`, `0439706485`; tests, fixtures, and `-1` stale `jstestwait-baseline.tsv` row only per `(8635)`, scroll product code untouched per `(2038)=a`, T0):**
  - `TestBoardCenterAnchorBrowser` & `TestBoardScrollUpdateBoundaryBrowser`: stubbed `routerFrameHeights`/`routerFrame` (`9a7131ae84`) in shared `testdata/board-scroll-update-boundary-fixture.cjs` (`937ef5851a`).
  - `TestBoardFrameBands` & `TestBoardFramesMountLazily`: added `frameUnband`/`frameOwnNear`/`frameBand` (`684dc15936`) (`937ef5851a`).
  - `TestBoardSnapDeckP3Browser` & `TestBoardSnapDeck0512Browser`: stubbed `desktopShell` (`7b895d479a`/`f43f9a7dc2`), router-frame/board-JSON globals, `boardJsonEditorTarget` (`40886c394b`, `bcef788fd4`); updated Overview async card mount waits (`6d6d7a932b`, `8394506eaf`, `0439706485`), popup edit-hold & Exemption (c) hold-then-release (`7e8b2eae37`, `8394506eaf`, `bcef788fd4`), `WsBoardPaletteBridge.pick` migration after `paletteHistory` removal (`e5fd4b2c80`, `8394506eaf`), rAF `wbhistoryload` settle (`0e0ad7d3ad`/`f7e2ed0061`, `8394506eaf`), Important #5 live section + history-gap template lookup (`bcef788fd4`), and removed 1 stale `setTimeout(60)` row from `testdata/jstestwait-baseline.tsv` (`bcef788fd4`).
  - `TestConversationPresentationMergePreservesIdentityAndDisclosures`: extracted `convoWBIndex` and helpers (`d9be74b83a`, `937ef5851a`).
  - `TestCompactComposerBrowser` & `TestWrefHoverBrowser`: loaded `layout-phase.js` first (`7fd4c492ed`/`d6ec863d75`, `1f0a984928`, `937ef5851a`).
  - `TestBoardHoldHeaderOverviewRailBrowser`: measured `.d-ov-panel-bg` (`d246cb8288`, `1126896337`) and updated group-header expectations (`17b3b3abf1`, `fad8abacfa`).
  - `TestEntryRowsBrowser`: clicked log row directly and read `data-wb-element` (`a2fb619322`, `1126896337`, `fad8abacfa`).
  - `TestGalleryBrowser`: replaced folded log lines (`0cbc03abad`) with 7 multi-paragraph replies + epsilon reply in `galleryBoardState` (`1126896337`, `40886c394b`); temporary deep-link scroll-trace diagnostic added in `bcef788fd4` and removed in `0439706485`.
  - `TestBand3BoardWidthDoesNotLeakBrowser`: asserted legacy `bb` has no effect and `ws.dashboard.convow` updates (`cf6f2564ee`, `1126896337`, `fad8abacfa`).
  - `TestConvOlderScrollBrowser` & `TestConvOlderScrollTurnsBrowser`: measured row text below `.conv-date-sep` strictly when `before.st > 0` (`a4f8cf6afe`/`42a85c4aca`, `1126896337`), leaving `before.st === 0` (`near` cycle 1 and `edge`) on the existing box-edge probe and keeping conversation scroll product code untouched per `(2038)=a`.
  - `TestTierRoutingUIBrowser`: switched from hidden `implementer` role (`08cf841411`) to `delegate-implementer` (`720d823ee2`, `fad8abacfa`).
  - `TestShellVanishBrowser`: computed expected light/dark scrim color from current `--wb-bg` `color-mix` (`6d6d7a932b`, `720d823ee2`).
  - `TestRailWorktreeFoldBrowser`: updated idle `.rnew` visibility and gear-line checks for `b3d1078137` while preserving the `.gs` heading-overflow assertion (`720d823ee2`, `fad8abacfa`).
  - `TestCompanionSettingsBrowser`: updated throttle-knob geometry (`b2eea148fe`), moved scene row expectations (`99b9201e72`), and bound lock projection (`720d823ee2`, `fad8abacfa`, `40886c394b`).
  - `TestCompanionRigStudioPhoneParityBrowser`: allowed clip-owned phone prop visibility while keeping `idle_parity_qa` strict (`e182c97aa5`, `720d823ee2`).
  - `TestCompanionStageWindowBrowser`: added route-injected `markVrmActivity` clock-aging seam (`b57800ec23`), updated inertia probe for `springBoneManager.update` and damped kick settle (`89da5a7b86`/`ee844fdf99`, `720d823ee2`, `fad8abacfa`, `40886c394b`, `8394506eaf`).
  - `TestAuditRowsBoundBrowser`: counted rows outside closed session banner and verified banner holds 1 row (`89cb558686`/`c510df7482`, `720d823ee2`).
  - `TestFrontendSettingsNav`: compared surface-less rows against catalog panel keys (`5eb093ba57`) and updated `http_auth` section expectations (`7ae4daeccd`, `720d823ee2`).
  - `TestIdeShellPhase2Browser`: rerun-verified (already repaired on `develop` in `0d26007f5d`).
- **Verification (20/24 PASS — 19/23 Phase 2 + 1/1 rerun; 4/24 RED on confirmed product faults):**
  - PASS (Node/unit 4/4): `TestBoardFrameBands`, `TestBoardFramesMountLazily`, `TestConversationPresentationMergePreservesIdentityAndDisclosures`, `TestFrontendSettingsNav`.
  - PASS (Chromium 16/20): `TestBoardCenterAnchorBrowser`, `TestBoardScrollUpdateBoundaryBrowser` (28/28), `TestCompactComposerBrowser`, `TestConvOlderScrollBrowser` (both `near` and `edge` passed), `TestConvOlderScrollTurnsBrowser`, `TestIdeShellPhase2Browser`, `TestWrefHoverBrowser`, `TestAuditRowsBoundBrowser`, `TestCompanionRigStudioPhoneParityBrowser`, `TestShellVanishBrowser`, `TestBand3BoardWidthDoesNotLeakBrowser` (3.53s on `fad8abacfa`), `TestBoardHoldHeaderOverviewRailBrowser` (8.72s on `fad8abacfa`), `TestEntryRowsBrowser` (8.11s on `fad8abacfa`), `TestTierRoutingUIBrowser` (55.30s on `fad8abacfa`), `TestCompanionSettingsBrowser` (31.16s on `40886c394b`), `TestBoardSnapDeckP3Browser` (5/5 PASS, 4.21s on `0439706485`).
  - Note on unchanged-base pre-runs: pre-repair base failures for `TestBoardScrollUpdateBoundaryBrowser` (4/28 cases at `:102`) and `TestConvOlderScrollBrowser`/`TestConvOlderScrollTurnsBrowser` were taken from the static Shard-2/Shard-3 diagnoses (`ai-docs/ref/261227-browser-red-diagnosis-shard2.md` at `2d53052bf9` and Shard-3 Part A §2) rather than an extra unchanged-base Chromium run; after repair all 28/28 boundary cases and both older-scroll tests (`near` and `edge`) passed.
  - RED (4 confirmed product faults, stay red per `(8635)`):
    1. `TestRailWorktreeFoldBrowser` (product fault #2): `.gs` (`275.11..289.72`) overflows `.wthd` (`8..272`) by `17.7px` at collapsed idle — `b3d1078137` removed `display:none` on `.rnew` and `.r-config-gear` at `assets/dashboard-rail-leads-compact.css:215-219`.
    2. `TestCompanionStageWindowBrowser` (product fault #3): restoring scroll after `#rlist` swap perturbs spring gravity (`kick 0.00488 !== 0` at `companion-stage-window.browser.cjs:229`) — `66cc86c1d7` changed `bindScrollMotion` at `assets/dashboard-companion-stage.js:6-12` from synchronous `scrollTop = next?.scrollTop ?? 0` to `scrollTop = 0` + deferred `wsReadPhase`, while attaching `onRailScroll` synchronously so restored `scrollTop` computes delta `savedTop - 0`.
    3. `TestBoardSnapDeck0512Browser` (product fault #4): 7/11 subtests PASS on `bcef788fd4` (Finding #8, #9, #10, #11, 0.51.3 Important #1, Important #5, Important #7&#8); 3 genuine product regressions stay red:
       - Finding #12: `fullReconciles 6 !== 0` — `e333fc2733` added `dirty |= ORDER | NAV` at `assets/dashboard-board-gesture-frame.js:219`, triggering full reconcile on every `anchor.step(1)`.
       - Important #4: `decorateScoped 8 !== 1` — sliding-window hydration decorates 8 cards instead of 1 on stashed-topic entry.
       - Evicted-history reply: `entry: false` — `e5fd4b2c80` removed `virtualSearchParsed` write-back in `virtualSearchRoots` at `assets/dashboard-board-virtual-reconcile.js:228-236`, returning a throwaway `<template>` so `wbHistory.hydrateAll` mutations are discarded.
    4. `TestGalleryBrowser` (product fault #5): narrow deep-link check (`gallery.browser.cjs:403`) fails with `item-1` above pane (`top: -16.78, head: 117.22, bTop: 117.22, scrolled: 279`). Diagnostic run (`exec_ambiance-galleria-rehydrate` on `bcef788fd4`, removed in `0439706485`) captured `itemClass: "srow wb-hitem original-question policy flash"`, `inHistory: true`, `scrolls: [0, 279]`, `beforeBottom: 279`: Chromium clamps off-page `.gal-pbody.scrollTop` to `0` while `deep` is at `dot(-1)`, `kit.jump` sets `position = 0`, then Chromium restores `scrollTop = 279` on repaint and `stream-view-owner.js:322-331` `align()` compares content-space `measure()` against `position (0)` and skips re-scroll. Scroll product code is frozen per `(2038)=a`.
- **Final-head contract checks (`0c030d78e6`) & review:**
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -v -count=1 ./internal/wsdashboard -run '^(TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)$'`: PASS (`0.16s`, `0.04s`, `0.45s`; `TestScriptLineStartMetadata` ran, compact source map `353836 bytes`, not skipped).
  - `go vet -tags browser ./internal/wsdashboard`: PASS.
  - `TestJSTestwaitRatchet` (`./internal/frontendcontract`): 0 violations and 0 stale rows in all 48 touched files (1432 frozen baseline rows, down from 1433; remaining failures are exclusively pre-existing untouched `exec-hud.browser.cjs` and `exec-hud-review.browser.cjs`).
  - Pre-review: lead-approved `lite` (`code-review-lite`, tier `medium`) over `042c236194..0c030d78e6` — clean verdict (0 Critical, 0 Important, 4 Minor, no `escalation:` signal), receipt recorded on `0c030d78e627648cfa23dcbc6ebfd3d081203b52`.
- **Allow-list:** `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` is still in `ready/` with no completed phases; its browser allow-list has not landed yet.
