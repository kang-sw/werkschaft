# Browser test reds, shard 0/4: diagnosis (2026-12-27)

Evidence for the tickets that cite this file. Two read-only diagnoses of the
first browser lane run (failures from the logs at a05b23ceec, code read at
671947c39e). Nothing was rerun by the diagnoses, so every repair below is
untested until its ticket verifies it.

Corrections by the authors: Part A has 5 fixture gaps and 5 unclear tests. Part B
has 8 stale tests, 6 fixture gaps, 1 product fault and 3 unclear tests.

## Part A: board, chat and files (20 tests)

done: browser red triage (20 tests), read-only; no builds, tests or edits

### Answer
- No fault found that loses user text or data.
- 2 PRODUCT FAULTS: BoardClosedPageChip (navigation; regressing commit not found) and ExtChatDocking (small contrast fault).
- 2 UNCLEAR that may be product faults: ExecHUDReview and ExecHUDChangesBadges (exec chips never appear).
- 2 other UNCLEAR: BoardScrollP1Fixes, SelectionNote. OverlayBrokerPaired and PreviewRegion each have an unclear second half.
- 7 STALE TEST, 6 FIXTURE GAP, 1 already fixed on develop (FilesSortGroup).
- Everything comes from code, git history and the existing logs. No repair was run. "Inferred" marks a cause that no log line proves.

### Evidence
Paths: W = agents-plugin-tool/internal/wsdashboard, T = W/testdata, A = W/assets.

#### Product faults
**TestBoardClosedPageChipBrowser: PRODUCT FAULT, cause not located**
- User sees: click a reply chip that points into a closed topic beyond the first closed page. The target flashes, then the board is on the old topic again and the target is not shown.
- Test: T/board-closed-chip.browser.cjs:63 (flash seen), :74 (panel never visible). The logged state has WsBoardAnchor.key() = t:source, #e1 absent, destination virtualized off-window.
- Product: A/dashboard-frames-nav.js:40,97,119 (one viewport batch; reveal does not select when loadTarget already navigated), A/dashboard-conv-closed.js:23-28 (settle after a page commit).
- History: 1031293793 (2026-12-09) fixed this same eviction and added the test. d344e3965f (2026-12-10) records it passing. 684dc15936 records it already failing at 4b9a6e11d5.
- Repair: bisect d344e3965f..4b9a6e11d5 with this one test, then keep the destination selected until the closed-page commit settles; probably dashboard-frames-nav.js or dashboard-conv-closed.js.
- Open ticket: none.

**TestExtChatDockingBrowser: PRODUCT FAULT, small**
- User sees: in the light theme, the sender name of a read, selected mail row is slightly too faint (4.41, limit 4.5).
- Test: T/ext-chat-docking.browser.cjs:773. Product: A/ext-chat-drawer-mail.css:184 (17 % primary tint), :193 (muted sender ink).
- History: 4f427c8ab6 made chat selections readable; mail was styled in 5d0ec456e5. e4eb367340 probably made this row count as read (inferred).
- Repair: use the readable ink for the sender name in selected rows; ext-chat-drawer-mail.css.
- Open ticket: none found.

#### Unclear
**TestExecHUDReviewBrowser, TestExecHUDChangesBadgesBrowser: UNCLEAR, possible PRODUCT FAULT**
- If real, the user sees no exec chips, or no "more" chip, in the badge strip.
- Tests: T/exec-hud-review.browser.cjs:199, T/exec-hud-changes.browser.cjs:650. Product: A/dashboard-exec-hud-render.js:6-10,66,113 (each new layout cancels the earlier pass), :85-101 (group hidden when space is short); A/dashboard-exec-hud.css:156 (hidden until the first write pass).
- Suspects: 1ef77e4405, 9477ae02d3, 526378120f. Hypothesis: repeated layouts starve the first write.
- Settling run: ExecHUDReview alone; at the timeout dump .xgroup class and visibility, .cbadges clientWidth, .xchip count and the /exec/jobs answers.
- Repair: depends on that run. Open ticket: none.

**TestBoardScrollP1FixesBrowser: UNCLEAR (stale test or tiny performance regression; no visible effect)**
- Test: T/board-scroll-p1-fixes.browser.cjs:436,442 calls select(current, {still:true}) and wants 0 reads.
- Product: A/dashboard-board-gesture-frame.js:201-202 still says this needs no frame. But anchorSelect wraps every select in a batch (A/dashboard-board-anchor.js:273,281), and commitUpdate always runs a measuring frame (gesture-frame.js:367). The batch came with 83ef4d0017 (2026-12-05), after the test's e333fc2733. That commit does not say the zero-read rule was dropped. The exact read is inferred.
- Settling run: log a stack trace on the one bcol read.
- Repair: return before beginUpdate when `still` targets the already selected card; dashboard-board-anchor.js.
- Open ticket: none. Known base failure in .done/261224-refactor-split-wswhiteboard-pill-js-slot4.md:156.

**TestSelectionNoteBrowser: UNCLEAR, probably the test's press point; one Mac run**
- Test: T/selection-note.browser.cjs:88 presses 1 px inside a narrow "i", near the caret midpoint (b6af7113e3). No product line is implicated.
- Settling run: log the left and right edges of that character.
- Repair: press at left + 10 % of the width; same file. Open ticket: none.

#### Stale tests
| Test | Test expectation | Product and deliberate change | Smallest repair |
|---|---|---|---|
| TestBoardKeepsUnchangedEntryFrames | W/board_frame_reuse_test.go:22, function list lacks frameUnband | A/dashboard-frames.js:134,248; 684dc15936 | Add frameUnband to the list |
| TestBoardSnapDeckFeelBrowser (3 of 6 subtests) | T/board-snap-deck-feel.browser.cjs:118 stubs only convoFrameHeights | A/dashboard-frames-nav.js:268; 9a7131ae84. 5abe173d71 fixed 8 sibling harnesses, missed this one | Stub routerFrameHeights; check routerFrame and frameUnband |
| TestBoardNoteTypingBrowser | T/note-typing.browser.cjs:40 extracts only topicNotes (:58 fails) | topicNoteEntries, A/dashboard-composer-references.js:155; e9478df162 | Also extract topicNoteEntries |
| TestMemoScript | W/memos_browser_test.go:15-19 pipes the script to stdin | Test-side change: require at T/memo_test.cjs:6; 0364dc107b | Run the file by path; memos_browser_test.go |
| TestEntryRowsMissingBaselineBrowser | T/entry-rows-first-full.browser.cjs:50-55 wants the swap in the same task | A/dashboard-stream-connect.js:422 to A/dashboard-stream-patches.js:327-351 (next frame); c5562529c5, "only DOM applies coalesce" | Wait for the applied region after each send |
| TestPanelRowsBrowser | T/panel-rows.browser.cjs:138,140,149,159 read #p-tickets and #drsheet | #drsheet removed by 9eb3f37f56 (W/pages_render_test.go:228); #p-tickets retired by 0368c0efa6 | Drop #drsheet; drop #p-tickets if the fixture lacks it (not checked) |
| TestParentSessionBrowser | T/parent-session.browser.cjs:158,174 want kind session-swap | A/dashboard-session-swap.js:203-209,316 now report kind swap; 00c17e6d09 | Expect swap for postSwap |

PanelRows and ParentSession have one Mac run each; the code change alone explains both. Open ticket for these seven: none. ready/261213-chore-wire-pure-node-dashboard-tests-into-verify matches only *.test.js and *.test.cjs, so it misses memo_test.cjs too.

#### Fixture gaps
**TestPreviewRegionBrowser (31 of 32 subtests), TestWhiteboardReplyBrowser**
- /api/config/snapshot answers 500 because the fixture sets no DaemonOptions.Config: W/preview_region_browser_test.go:34, W/whiteboard_effects_browser_test.go:541-544; product W/config_routes.go:127.
- Page requests: 2cd3dd5a89, 172c7e9b73. Same repair earlier: 3106e0130b.
- Repair: set o.Config from workflowModeTestBackend(t) (W/config_workflow_mode_test.go:72) in both files. settingsTestBackend does not fit (400).
- PreviewRegion/frame_embed_clip also fails on its own: the capture note never becomes visible after the frame's parent is clipped (wait at W/preview_region_browser_test.go:359, scenario :582-614). UNCLEAR. Settling run: this subtest alone after the Config repair, dumping the note popup's display and rect. ready/261227-bug-window-resize-cancels-armed-capture concerns the window camera; no link shown.

**TestHUDExecBadgesBrowser (inferred)**
- Same gap: W/hud_exec_badges_browser_test.go:42 to W/pages_test.go:164-208, no Config. T/hud-exec-badges.browser.cjs:36-38 logs no URL; one run that logs it confirms.
- Repair: same Config line, plus log the URL.

**TestChatBlockActionsBrowser**
- The static, script-free page (W/chat_actions_browser_test.go:55-57) keeps data-wb-init, which A/dashboard-conversation.css:261 hides until A/dashboard-conversation-residency.js:205 clears it; d9be74b83a. Hover fails at T/chat-actions.browser.cjs:46.
- Repair: strip data-wb-init in the fixture HTML; chat_actions_browser_test.go.

**TestWheelZoomBrowser (inferred; the page error is not in the log)**
- T/wheel-zoom.browser.cjs:40,61 does not load layout-phase.js; A/cards-toolbar.js:212 calls wsReadPhase unguarded since d6ec863d75. Same repair earlier: 4cd25c9617.
- Repair: load layout-phase.js. T/fullscreen-width.browser.cjs:34,60 has the same gap.

**TestOverlayBrokerPairedBrowser, first half**
- Route '**/api/locks' (T/overlay-broker-paired.browser.cjs:29) misses /api/locks?history=0, added by 7dd9fa8723. Repair: let the route accept a query.
- Second half UNCLEAR: Escape at :95 does not shrink the panel. The listener (A/cards-sheet.js:367-372) acts only when the panel is maximized and the key was not already handled. Possible focus race after the diagram closes. Settling run: log document.activeElement and #p1's data-max just before Escape. If real, a user must press Escape again or use the button.

Open ticket for these six: none.

#### Already fixed
**TestFilesSortGroupBrowser**: test race, not a product fault. 94d3cec4d7 on develop waits for the git overlay (T/files-sort-group.browser.cjs:311-315); its commit body says the same. Nothing to do except rerun.

### Proposed tickets, most harmful first
1. BUG: a chip into a later closed page snaps back to the old topic (BoardClosedPageChip). Starts with a bisect.
2. BUG, investigate first: exec chips absent (ExecHUDReview, ExecHUDChangesBadges). One diagnostic run decides between product and fixture. If product, rank it with 1.
3. BUG, small: selected read mail sender contrast (ExtChatDocking).
4. CHORE, test-only: stale expectations and fixture gaps. Covers the 7 stale tests, PreviewRegion, WhiteboardReply, HUDExecBadges, ChatBlockActions, WheelZoom with fullscreen-width, the OverlayBroker route, and the SelectionNote press point.
5. RESEARCH, small: the three leftovers (OverlayBroker Escape, frame_embed_clip, BoardScrollP1 read). Run after ticket 4, which removes the noise. Split out any real fault.

### Assumptions / Gaps
- The logs are from a05b23ceec; the code was read on develop near 671947c39e.
- The one-run Mac tests were not repeated.
- A test may show a further failure after its first cause is repaired.
- ready/261226-feat-browser-playwright-sweep-lane-and-skip-visibility builds the lane that would show these failures, but owns none of the repairs. idea/261115-bug-board-headless-scenario-gaps concerns scripts/board-headless.mjs only.

## Part B: shell, rail, companion and settings (18 tests)


Read-only; nothing was run. Failures come from the a05b23ceec logs, code was read at develop 671947c39e. Paths are under `agents-plugin-tool/internal/wsdashboard/` unless they start with another folder; `td/` = `testdata/`, `as/` = `assets/`.

### Answer

- **No fault that loses user text or data.**
- 9 STALE TEST, 5 FIXTURE GAP, 1 PRODUCT FAULT (cosmetic), 3 UNCLEAR.
- Four Updates-button tests failed. Three are already repaired on develop by 74f4ab66cf, not by roman-clay-radio. TestRailNavigationBrowser is repaired on neither.
- The config 500 in these tests is a fixture gap. A real daemon can also answer 500, but for a broken config file, not a missing one.

### /api/config/snapshot 500

**In the tests:** `config_routes.go:409` calls `resolveConfig`, which answers 500 `config_error` when the daemon has no Config or Catalog. `startPageFixture` (`pages_test.go:160`) and `startGalleryFixture` (`gallery_browser_test.go:74`) set none. TestGalleryLaunchBrowser in the same file passes one from `workflowModeTestBackend(t)`; that is the model repair.

**In a real daemon:**

| Situation | Answer |
|---|---|
| Config file missing | 200 (`internal/wsconfig/ram_snapshot.go:224` treats not-exist as empty) |
| Global, project or repo config malformed or unreadable | 500 |
| No Config at all | Only if the build-owned package or catalog fails to open. `cmd/ws-mcp/dashboard.go:436-457` logs "settings catalog unavailable" and keeps serving. A broken config file does not cause this: `internal/wsagent/hosted_plugins.go:20` falls back to wsflow |

**What the user sees on a real 500:**
- Settings shows "The daemon could not load or save settings." (`as/dashboard-settings-render.js:367,470`; `internal/wsi18n/tables/en.json:4591`). I saw no file name or parse position in that text.
- The shell skips the disabled-harness badges silently (`as/dashboard-stream-patches.js:299`).
- Onboarding treats the snapshot as absent and asks again on the next call (`as/dashboard-onboarding.js:325`).
- Saving over a malformed file is refused, not overwritten (`internal/wsconfig/config.go:522`).

### Evidence: one row per test

| Test | Class | Evidence (test / product / change) | Smallest repair | Open ticket |
|---|---|---|---|---|
| TestCompanionVrmPhase3MotionBrowser | **PRODUCT FAULT**, cosmetic. The avatar can still be roaming outside its dock when the user returns to a hidden tab, until the timed roam ends | `td/companion-vrm-phase3-motion.browser.cjs:377-388` / `as/dashboard-companion-stage.js:17-27` and `as/dashboard-companion-stage-layout.js:341` no longer abort. `abortVrmBreakout("hidden")` was removed in b7c059d6f6 ("save office WIP") with no reason given. The contract is in `.done/261128-feat-ws-companion-visual-polish-and-metafiction-overlay.md:184,195`. 66cc86c1d7 explains keeping speech while hidden, but not this | Abort the breakout again when the document becomes hidden, without clearing dialogue: `as/dashboard-companion-stage-layout.js`. The later 0x0 laptop-hit failure is probably a follow-on | none |
| TestCompanionRigStudio4PaneBrowser | STALE TEST | `td/companion-rig-studio-4pane.browser.cjs:366` waits for `!rafActive`, reached from `:427` after `:399` started the simulator / `as/dashboard-companion-rig-studio-stage.js:427,530` and `frontend/src/lib/companion-rig-studio-author/sm-stage-driver.ts:156-168`. 9dc627fa02 runs the simulator in the stage frame loop; `td/companion-rig-studio-mixer.browser.cjs:101,164` asserts active while running, detached on stop | Skip the idle wait in `action()` while the simulator plays, or stop it first: same .cjs | none |
| TestCompanionVrmStep4Phase1Browser | STALE TEST | `td/companion-vrm-step4-phase1.browser.cjs:188-200` probes x=19, y=811.5 / that point is inside the resize knob, `as/dashboard-companion-window-modes.css:133-163`, `as/dashboard-companion-stage-bay.js:119-133`. Knobs came with b2eea148fe. Caveat: the test was edited after that (7cd8135054), so later framing may have moved the probe | Probe beside the silhouette but clear of the knob: same .cjs | none |
| TestCompanionVrmBadgeBrowser | UNCLEAR, probably FIXTURE GAP | `td/companion-vrm-badge.browser.cjs:113` ignores only 404, while its studio page (`:197`) also allows 503 for `/api/remote/sessions` and `/api/companion/studio/session`. The fixture (`companion_vrm_studio_browser_test.go:36`) binds no shell services. **Settles it:** one run logging `m.location().url` | Log the URL, then bind the service or allow that one route: .cjs and fixture | none |
| TestDaemonGuideIntroBrowser | FIXTURE GAP for the 500s; the two 503s are unproven | `td/daemon-guide-intro.browser.cjs:289`; `daemon_guide_browser_test.go:49` uses `startPageFixture` without Config. For the 503s, `gallery_browser_test.go:189` says the shell reads alert history and the lock projection on first wake; neither is bound here. No URL in the log for either code | Pass Config and call `bindGalleryShellServices`; log the URL: `daemon_guide_browser_test.go`, .cjs | none |
| TestGalleryGlobalPanelsBrowser | FIXTURE GAP | `td/gallery-global-panels.browser.cjs:156`; `gallery_browser_test.go:260` / shell read at `as/dashboard-stream-patches.js:299`, added by 2cd3dd5a89 | Pass the `workflowModeTestBackend` Config: `gallery_browser_test.go` | none |
| TestGlobalDockingBrowser | FIXTURE GAP | `td/global-docking.browser.cjs:366`; `global_docking_browser_test.go:14` / same read, 2cd3dd5a89 | Same: `global_docking_browser_test.go` | none |
| TestFrontendCompanionSceneryLifecycleContracts | STALE TEST | `frontend-companion-scenery-lifecycle.test.js:89` runs each fragment as its own script / `pages.go:290-293` serves them joined. 35ba0ded44 split one function across files | Join the bundle files before evaluating: same .js | **Yes:** `ready/261213-chore-wire-pure-node-dashboard-tests-into-verify.md:139` names it |
| TestIdeShellPhase3Browser | STALE TEST, repaired on develop | `td/ide-shell-phase3.browser.cjs:197` / `as/dashboard.tmpl:178`, de36754531 | None; rerun. Repaired by 74f4ab66cf | not needed |
| TestShellTopbarBrowser | STALE TEST, repaired on develop | `td/shell-topbar.browser.cjs:650` / same | None; rerun. Repaired by 74f4ab66cf | not needed |
| TestSettingsOutsidePointerBrowser | STALE TEST, repaired on develop | `td/settings-root.browser.cjs:63-66` now expects 5 / same | None; rerun. Repaired by 74f4ab66cf; roman-clay-radio changes this file again | not needed |
| TestRailNavigationBrowser | STALE TEST, **not repaired** | `td/rail-navigation.browser.cjs:70` expects `camera` right after `#gear`; same line on roman-clay-radio / `as/dashboard.tmpl:178`, de36754531 | Expect `upbtn` after `#gear`, then `camera`: same .cjs | none |
| TestTicketMapDockBrowser | STALE TEST, with a small leftover in the product | `td/ticketmap-dock.browser.cjs:190` / 5fe702084a removed the map's own `/` key and routes it to the global command popup (`as/dashboard-ticketmap-lifecycle.js:408-412`; `.done/261206-feat-command-search-and-mini-assistant-chat.md:30,154`). Leftover: the map still shows a `/` hint in its search field and key badge (`as/dashboard-ticketmap-ui.js:61,141`) | Expect the command popup, focus the search by click, and drop the two hints: .cjs and `as/dashboard-ticketmap-ui.js` | none |
| TestRailSessionMigrateBrowser | FIXTURE GAP | `rail_session_migrate_browser_test.go:321`; `seedRailMigrateSession` writes hosted registrations without agent records / `holder_cutover_records_plan.go:186`, from ad2084b596 and c4a696b66b | Call `seedPostCutoverFloor` (`index_test.go:476`, added by beebb3add2 for this case) in the daemon options: same Go file | none |
| TestSettingsGearScopeBrowser | FIXTURE GAP | `settings_gear_scope_browser_test.go:21`, `startSettingsGearScopeDaemon` / same | Same call in that helper. TestSettingsSectionTabBrowser shares it, so it should fail the same way | none |
| TestSessionSwapSafeGateBrowser | FIXTURE GAP (impossible stub) | `td/session-swap-gate.browser.cjs:60` forces the popup's `isOpen` to true with no target / `as/dashboard-board-staging.js:262` reads `currentTarget().topic`, added by 7e8b2eae37 after the stub (2ef65fbf98). Inferred from the code: the log has no stack. The unsaved-note stub is not the cause; its path does not dereference null | Give the stub a `currentTarget` with a topic: same .cjs | none |
| TestSessionSwapBrowser | UNCLEAR | `td/session-swap.browser.cjs:334`. Observed count: A1 107, B1 108, A2 108, B2 108, A3 108. One node appears on the first swap, then the count stays flat, so it is not a growing leak. **Settles it:** one run listing the observed targets at A1 and A2 | If it is a once-only observer, warm it up before A1; otherwise release it | none |
| TestRailRowMetaBrowser | UNCLEAR | `td/rail-row-meta.browser.cjs:387`: on the approval row at 200 px the 24 px harness badge passes the right edge of its link. The approval chip never shrinks (`as/dashboard-rail-leads-compact.css:41`, `as/dashboard-rail.css:52`), so it may squeeze the link. I found no commit that explains a change. **Settles it:** one run logging `rlRect`, `hbRight`, `chip.w` and `tailW` for `approw`, plus a screenshot | If the picture shows overlap, it is a cosmetic product fault: let the chip shrink at 200 px | none |

**Real stores and the cutover refusal:** an old store with a hosted registration and no agent record is also refused on its first minor-version crossing. That is deliberate: the message says data is unchanged and offers `--cutover-stop-holders` (`holder_cutover_start.go:238-246`).

### Proposed tickets, most harmful first

1. **PRODUCT FAULT:** the companion keeps roaming after its tab was hidden (VrmPhase3Motion).
2. **Diagnose, then fix:** RailRowMeta and SessionSwap. One instrumented run each. RailRowMeta is the likelier one to be visible to users; split it out if confirmed.
3. **Fixture services:** GalleryGlobalPanels, GlobalDocking, DaemonGuideIntro, VrmBadge. Add Config and shell services, and log the URL of failed requests. It also suits any config 500s in the other group.
4. **Fixture cutover floor:** RailSessionMigrate, SettingsGearScope (and SettingsSectionTab).
5. **Outdated expectations:** RailNavigation, TicketMapDock (with the two `/` hints), RigStudio4Pane, VrmStep4Phase1, SessionSwapSafeGate.

No new ticket: SceneryLifecycle (covered by 261213) and the three tests repaired by 74f4ab66cf.

### Assumptions / Gaps

- Nothing was rerun, so the 74f4ab66cf repairs are confirmed by reading only.
- The nine Mac-only results still rest on one run each.
- Ticket coverage was checked by searching test names and topics in todo, ready and idea.
