# Browser test reds, shard 3/4 and the small packages: diagnosis (2026-12-27)

Evidence for the tickets that cite this file. Fourth and last batch of the browser lane: 204
tests of wsdashboard, 155 pass, 4 skip, 45 red at a05b23ceec. 44 were red twice when run alone on
the Mac; TestCompanionRigStudioCoauthorBrowser was red once. With the packages wswhiteboard, mcp,
wsagent and cmd/ws-mcp the whole lane has 861 tests, 169 of them red (wsdashboard 167,
wswhiteboard 1, mcp 1). Three read-only diagnoses read the code at dfc3d3edc3 and the logs from
a05b23ceec. Nothing was rerun, so every cause and every repair below is untested until its ticket
verifies it. The earlier batches are in `261227-browser-red-diagnosis-shard0.md`,
`261227-browser-red-diagnosis-shard1.md` and `261227-browser-red-diagnosis-shard2.md`.

Note by the lead: TestConvOlderScrollTurnsBrowser and TestBoardScrollUpdateBoundaryBrowser share
their files with the third repair batch and were offered to it. The two probable product faults of
Part A are not confirmed by a run yet.

## Part A: board, conversation, files, capture and git (22 tests)

done: batch 4, wsdashboard shard 3/4, 22 tests. Source read at dfc3d3edc3, logs from a05b23ceec. Read-only, nothing rerun. No case found where user text or data is deleted.

Paths: A = agents-plugin-tool/internal/wsdashboard/assets, T = its testdata, G = agents-plugin-tool/internal/wsdashboard.

#### 1. Probable product faults (causes traced in code, not measured)

##### TestCaptureHeldBrowser: PRODUCT FAULT, medium-high
- Seen: T/capture-held.browser.cjs:310, 0 images where 1 is wanted, in both runs. foreign=false passes. The failure is in the foreign=true pass (the attachments are not in the version's own `mine`/`textMine` lists).
- Cause: before Edit or Keep, A/dashboard-drafts-store.js:288 calls draftFilesIncomplete with `textMine`. A text file counts only if this draft owns it (draftHasFile, same file, about :443). The test's file is not owned, so the code throws "Recovery attachment bytes unavailable" although the bytes are there. Images are checked without ownership (:287), and restoreDraftFiles (A/dashboard-composer-binfiles.js) still has code that gives such a file a fresh number.
- Commit: df30047e81 (2026-12-17). The check before it (6c706f203e) ignored ownership. The commit message does not mention the change.
- User: on a held recovery card, Edit and Keep show a save-failed notice and do nothing. The version stays on the card, so text and files are kept, but the only action that still works is Discard. It needs a draft that names a text file number whose only matching file belongs to another window; I expect that to be rare.
- Repair: at :288 pass no owner set, as before. Settling run: log the caught error's message in the foreign=true case.
- Suggest a ticket of its own.

##### TestBoardPanelFullscreenBrowser: PRODUCT FAULT, medium, small
- Seen: T/board-panel-fullscreen.browser.cjs, release 'removal': after a jump to #p2 the panel is removed, then a frame above it in the same topic grows by 110 px. scrollTop stays 3942 and the content moves from 162 to 272. The wheel, timeout and native-scroll cases pass; 'replacement' and everything after it did not run.
- Cause: the jump destination is kept until user input. When its node is gone, resolveTarget returns null and measureFrame keeps the last position measured inside the card (A/dashboard-board-gesture-frame.js, comment "unresolved placeholders retain the last measured relative position"). While a destination exists, the centre-line hold is off (`hold = held && !jump && !dest`), so nothing corrects the growth.
- Commit: a32cb09ea2 (2026-12-11). The expectation is older (b1136efb58, 2026-11-24). 261213 already lists this test as red at its base.
- User: after a jump to a panel that is then removed, late content above pushes the text down until the first scroll.
- Repair: if the card is loaded and the target cannot be resolved, drop the destination and pick a new centre hold. This is scroll code: report only while (8684) is open. Settling run: log `dest`, the resolveTarget result and `held` in the frame after the removal.

#### 2. Stale tests

| Test | Confidence | Cause and commit | Smallest repair |
|---|---|---|---|
| TestConvOlderScrollTurnsBrowser, near-top | high | Same as TestConvOlderScrollBrowser in batch 3: the 51 px are the date separator inside the oldest loaded row (a4f8cf6afe, 42a85c4aca). The next row stays at 39. The at-top case passes; the possible real shift there belongs to 261227-bug-conversation-text-jumps-when-older-page-lands-at-top | Same measurement change as in batch 3, in the shared T/conv-older-scroll.browser.cjs. No scroll change |
| TestBoardScrollUpdateBoundaryBrowser (4 of 28) | high | T/board-scroll-update-boundary-fixture.cjs has no routerFrameHeights/routerFrame. applyFrameHeights calls it before it writes heights (A/dashboard-frames-nav.js:295), so frames stay at 40 px and :102 times out. 9a7131ae84. Same fixture as TestBoardCenterAnchorBrowser. 261213 lists it red at base, earlier cause unknown | Add both stubs once, for both tests |
| TestBoardFramesMountPaced | high | frameUnband missing from the extract; 684dc15936 | Add it to the list in G/board_frame_lazy_browser_test.go |
| TestFrontendViewportFirstSwitchContracts (2 of 21) | high | frameOwnNear missing from the extract (A/dashboard-frames.js:243); 684dc15936 | Add it in G/frontend-viewport-first-switch.test.js |
| TestBoardSnapDeckP4Browser (3 of 3) | high | desktopShell not defined at mountBoardCards; known gap from batch 3 | Stub as false |
| TestBoardOverviewTranslucentOverlayBrowser | high | desktopShell, at bootstrap (T/overview-translucent-overlay.browser.cjs:314), so no real check ran | Same stub |
| TestPanelRecapHeadBrowser | high | Wants a 4-line clamp (:59). dbec4b403f (2026-12-26) moved the recap into the topic head with 2 lines (../wswhiteboard/assets/page-stream.css:23) | Expect 2 and a matching height |
| TestTicketMapBrowser | high | '/' now opens the global command popup; 5fe702084a. Batch 1 repaired the Dock variant | Same repair at T/ticketmap.browser.cjs:291-292; the search steps after it need another way to focus #tmq |
| TestWrefProductionBrowser | medium, inferred | The link in log entry #e200 exists but is not visible (T/wref-browser.cjs:117). Log entries fold into one-line runs since 0cbc03abad | Open the run before the click |

#### 3. Fixture gaps

| Test | Confidence | Cause | Smallest repair |
|---|---|---|---|
| TestConvUXRestyleLivePolishBrowser | high | Daemon refuses to start: holder without an agent record | seedPostCutoverFloor pattern. No check has run yet |
| TestGitPageBrowser | high | 500 on /api/config/snapshot; locks are bound (:214), Config is not (:138, :188) | Config pattern (workflowModeTestBackend) |

#### 4. Already repaired on develop (rerun only)

- TestPreviewEditBrowser: 261227-chore-browser-test-stale-expectations-and-fixtures (.done), 25/25.
- TestPreviewTrackBrowser: 28c9975ed4 added Config; the lock service is bound too (G/preview_track_browser_test.go:32, :44). I found no recorded pass.

#### 5. Unclear (for 261227-research-browser-red-leftovers; first two first)

| Test | What is seen | Run that settles it |
|---|---|---|
| TestGalleryViewStateBrowser | Leans product fault: after a session swap and back, a pinned topic opens at the top instead of 222. The range is there (1838 / 830), but the printed state has no `memo`, so no saved position existed at that moment. viewSnapshot skips a topic body that is not live (A/cards-view-state.js, viewLive), and the test leaves the topic page before the swap. Preview and explorer positions do come back | Alone; print the `p:t:deep` entry right after the page change, before the swap and after it, plus viewLive for that body |
| TestFileCardThreeStateBrowser | Page error "Cannot read properties of undefined (reading 'flush')". All steps before the final error check pass. It comes from the served page, so it may be real | Print the error's stack |
| TestSessionSwitchHeaderBrowser | On the return to livesession some animation frames have no #grid although the document is not 'loading' (T/session-switch-header.browser.cjs:89). Either a short blank or a gap in the test's loading rule | Print readyState, URL and body length for those samples, and take a picture |
| TestPinnedCardsIgnoreBoardFilterBrowser | With the filter 'discussing', the pin button of discussing1 is never visible (:124). The first pin and all eight filters passed | Print data-wb-offwindow, data-wb-virtual and the computed display/visibility up to the card; retry after scrolling it into view |
| TestChatViewProductionBrowser | In the compact session a click on a flowchart tile opens no visible .wsv-glass-popover within 15 s (:194). The normal session passes | Print the popover's hidden state and rectangle, and which element took the click |
| TestBoardChatSmallUXBrowser | The panel frame never gets above 20 px (:38). Leans fixture gap: the test server answers unknown module scripts with JSON (its "/" handler). Red at base in 261213. The 10 s limit is passed as the wrong argument, so it waits 30 s | Log the URLs of the refused modules and the 404, and whether the iframe exists |
| TestSwapForcedLayoutsBrowser | 7, 8, 7 forced layouts per swap, at most 5 allowed. Not new: 261213 recorded [4,7,6] and [3,6,6] at its base. Possible effect: a slightly slower swap | Compare the logged stacks with a run at the 261213 base. Do not raise the limit |

#### Suggested grouping
1. New bug: held capture version cannot be taken when its text file belongs to another window.
2. New bug: board drifts after the jumped-to panel is removed (wait for (8684)).
3. One batch-4 test ticket for sections 2 and 3. OlderScrollTurns and Boundary share their files with batch 3, so they fit there.
4. Section 5 into the leftovers ticket.

#### Not read or not verified
- Of the run2 logs I opened only CaptureHeld and SessionSwitchHeader; for the others I used the table's run2 column.
- For section 5 I read the logs and test code. Product code only in part for GalleryViewState, and not to a cause for the rest.
- desktopShell, 5fe702084a and the date separator are taken from earlier batches, not traced again. For Wref I did not read the folding code.
- Most section 2 and 3 tests stop at their first failure, so a repair can uncover another one.

Totals: PRODUCT FAULT 2, STALE TEST 9, FIXTURE GAP 2, ALREADY REPAIRED 2, UNCLEAR 7 = 22.

## Part A, second mail: the two reds outside wsdashboard

Two extra shard-3 verdicts. Source read at develop dfc3d3edc3, logs from a05b23ceec. Nothing was run; the re-wb and re-mcp logs did not exist yet. Paths are under agents-plugin-tool/.

**Result: no product fault in either. Both are STALE TEST; for test 2, the cause of one of its two failures is inferred.** No ticket in todo, ready or idea names either test.

#### 1. TestDashboardHistoryWaterfallBrowser: STALE TEST
- The palette did not go back to reading whole topics. The message is easy to misread: the test **requires** at least one whole-topic read (`palette.length >= 1 && every shape === 'full'`, internal/mcp/testdata/history-waterfall.browser.cjs:426). The list after the colon is empty in both runs, so the palette made **zero** /topic reads. The last logged request is `target=p2`, from the earlier panel-card step.
- Not a regression against 37699a7c20. That commit bounded only the automatic reads and kept Ctrl+K on whole topics on purpose; the test records that older rule.
- Commit that changed the read path: **7b0772df61** (2026-12-16). It removed the palette's `ensureHydrated` / `bridge.hydrate` and searches through `GET /s/<rid>/board/search` (frontend/src/lib/command-modal-adapters.ts:267). Ticket: .done/261216-feat-daemon-whiteboard-json-search-api.md:192 asks for zero bulk /topic reads on open; :45 records decision (5008), which replaces the old rule.
- The test's request filter records only fragment, topic and board/topics, so its log cannot show the search call.
- Smallest repair, in history-waterfall.browser.cjs: expect zero /topic and /board/topics reads for the palette step, and check that a complete /board/search answer contains the long-b row. Line 427 (complete topic in the palette answers) and the comment at line 9 are stale for the same reason.
- Not proven by these logs: that the row shown is the right one. The test only waits for any `.cq-row`, and that wait passed.

#### 2. TestViewedPerformanceBrowser: STALE TEST, with one limit that is now also host-dependent
The test counts work, not milliseconds. Two limits fail, on both hosts:

| Check | Limit | Mac | Linux |
|---|---|---|---|
| initial load, captures | 2 | 3 | 5 |
| panel resize, frames | 0 | 1 | 1 |

**Panel resize (shown in code).**
- 21a71e62cc (2026-12-13, history rows roll through the residency cache) added `queueRolling(h)` to the ResizeObserver callback, before the early return for settled history. Now at internal/wswhiteboard/assets/stream-navigation-init.js, in the observer near :100.
- It queues one read through the layout scheduler, which takes one frame. The log shows 0 captures, 1 rect read and 1 style read.
- The test still demands 0 frames (`settled.raf === 0` in internal/wswhiteboard/testdata/viewed-performance.cjs).

**Initial load (cause inferred).**
- d113374763 (2026-12-12) capped automatic measuring at 64 rows per frame across all histories; the rest continues in later frames, and each such round can take its own capture. The limit of 2 dates from before that.
- a1a40fd7a7 (2026-12-16) added a 4 ms wall-clock cutoff (`MEASURE_MS`, stream-payload.js:86-90). That fits 5 on Linux against 3 on the Mac.
- The test passed on 2026-12-03. The same 3 captures and 1 frame were recorded around 2026-12-15, before the 4 ms cutoff, so tonight's load does not explain the Mac result (.done/261215-refactor-browser-playwright-helper-and-fail-loud.md:181).

**Why I do not call it a slowdown.** On the Mac the largest single capture is 701 rect and 175 style reads (limit 2000 each), and nothing more runs in the three quiet frames. The work is split over more frames. The test measures no time, so it cannot rule out a slowdown in milliseconds.

- That ticket kept both limits enforced and approved a separate performance investigation. I found no open ticket for it, so changing the limits needs your decision.
- Smallest repair, in viewed-performance.cjs: for panel resize allow at most 1 frame, still 0 captures; for initial load hold the measuring clock still, then set the limit to the resulting count (3 expected).
- Settling run for the inferred part: this test once on each host with `MEASURE_MS` effectively unlimited, logging the caller of each `reading()`. 3 on both hosts confirms it. If Linux stays at 5, the 4 ms cutoff is not the reason.

#### Grouping
Put test 1 in the next stale-expectations batch. Put test 2 there too if you accept the new limits; otherwise it belongs in 261227-research-browser-red-leftovers with the settling run above.

## Part B: shell, rail, companion, exec and themes (23 tests)

### Batch 4: browser reds of wsdashboard shard 3 of 4 (23 tests)

#### Answer
- No product fault is proven, and nothing I read shows loss of user text or data.
- 8 tests stay UNCLEAR. Markup, CenterNavigation, RailSeamlessOverlay and Weather could still hide a fault a user meets.
- 2 are already repaired, 10 are fixture gaps, 3 are stale tests.
- Nothing was rerun. Every repair below is a proposal from reading code; none was tried.
- Paths are under agents-plugin-tool/internal/wsdashboard unless they start with frontend/ (agents-plugin-tool/frontend/) or wswhiteboard/. T = testdata/, A = assets/. Source read in the develop checkout (HEAD 60b9a016fd; only docs commits after dfc3d3edc3).

#### Your first three

##### TestCompanionRigStudioMarkupBrowser: UNCLEAR (that the log hides the real error: high)
- Known: `failedUpload = page.waitForResponse(...)` is created at T companion-rig-studio-markup.browser.cjs:496 and awaited only at :535. Something threw in between, `finally` closed the browser, and the unhandled rejection of `failedUpload` ended node before the real error was printed.
- Inference: the failing step is between :497 and :534 (the busy-attach guard). Run 2 took 28.59 s in total, so a 30 s Playwright timeout is excluded there; one of the assertions at :504-532 is likely.
- The product code guards every path I read while busy: frontend/src/lib/companion-rig-studio-author/markup-controller.ts:143 (zoom, reset, draw), :178 (buttons), :242 (keys), :260 (exit on pack change). The controller is unchanged since 2026-12-06 (3078434370).
- User effect if real: a drawing could change or close while its upload runs. Not shown.
- Smallest repair: add `failedUpload.catch(() => {})` right after :496, so the real assertion prints.
- Settles it: one run with that line. The test also writes failure-markup.png to /tmp/rig-studio-markup-shots; I was refused read access there, so I do not know whether it exists.

##### TestCompanionStateMachineStudioBrowser: STALE TEST (medium-high)
- Test: T companion-state-machine-studio.browser.cjs:136 expects no `data-state-machine` on a pack without a script. Last changed 2026-12-06 (9dc627fa02).
- Product: A dashboard-companion-state-machine-host.js:232-244 activates any pack that has an id, also a non-eligible one. A dashboard-companion-state-machine-lifecycle.js:391 then reports `active`. Only a missing pack id reports `none` (host.js:238).
- Changed on purpose by e65bd7dd03 (2026-12-07, default conductor across host fallback paths). ai-docs/manuals/companion-pet-rigging.md:247 describes the default conductor.
- One conflict: the Result in .done/261207-refactor-companion-v3-full-authority-and-colead-retirement.md (from :1036) says status "missing `none`", while the same Result says a non-`eligible` pack runs the default conductor. The code follows the second.
- User effect: none; the character moves with the built-in behaviour.
- Repair: expect `active` at :136 and correct the comment at :134. Later steps of this test are unseen.

##### TestShaderPackBrowser: STALE TEST (medium-high; art paused, report only)
- Test: T shader-pack.browser.cjs:281 waits for the Dev pack to draw while the Settings dialog is still open.
- Product: the stage yields behind overlays. frontend/src/companion-stage-window.ts:259 returns from render while `overlayYielded`; `setOverlayYield` at :615-634 resumes on close. The log shows `overlayYielded:true, pending:true, frames:0`.
- Changed on purpose by e1079b6f8c (2026-12-18, yield sky work behind overlays).
- User effect: a newly added Dev shader folder shows only after Settings closes. That follows from the design.
- Repair: close Settings before `waitPack`, for the add and the remove step (:281, :285).

#### Other UNCLEAR tests

| Test | What is known | Candidate, not proven | What settles it |
|---|---|---|---|
| TestCenterNavigationBrowser | T center-navigation.browser.cjs:91 never finds `.trecap a[href="#item-15"]`; Playwright reports no match at all, so the link is absent, not hidden. The fixture writes `Reference {{15}}` as a log (center_navigation_browser_test.go:39). | The recap changed twice on 2026-12-26 (ec84e0e22c stored recap wins; dbec4b403f recap moved into the topic head). RecapHTML still renders the log inline (wswhiteboard/render.go:605-613), so neither commit explains a missing link. If real: a reference in a topic summary cannot be clicked. | Print the `.trecap` outerHTML of topic `stream` before :91 |
| TestCompanionRailSeamlessOverlayBrowser | T companion-rail-seamless.browser.cjs:364 gets `fallback`. A dashboard-companion-stage-geometry.js:198-212 uses it when the laptop has no projected bounds, for example a hidden laptop (A dashboard-companion-vrm-props-math.js:238). The test reads once, 140 ms after a layout change. | New default state machine 50828df9c8 (2026-12-21), or a timing race. If real: the click zone that opens the Messenger is a generic box low in the slot, not the laptop itself; it still works. | Log laptop visibility and `source` for 2 s at that point |
| TestWeatherBrowser | T weather.browser.cjs:143-152 reads the sun direction in the same call that applies the weather, and sees no difference. Settings, provider count and the 04:15/21:15 payload passed. | 1ea5a980dd (2026-12-23) eases displayed light: frontend/src/scenery/sky-base.ts:535-547. Outside reduced motion `wake(true)` only schedules a frame (scenery-renderer.ts:613-625). Both point to a stale synchronous read. If real: the gallery sun ignores the city's sunrise. | Log `sunDir` at once and again after the ease ends |
| TestCompanionVrmBrowser | T companion-vrm.browser.cjs:447-455: `getExtension` returned null on `__lastWebglCtx`, which is simply the last context created on the page (:103-109). | A context already lost returns null, and the test also enables the rail scene (:171), whose dispose loses its context (companion-stage-window.ts:652). Probably the wrong context, so a test fault. | Log `isContextLost()` and the canvas class of that context |
| TestComposerExecBrowser | T composer-exec.browser.cjs:82 wants every POST to end in /composer-exec. An extra POST went to /api/frontend-errors. No /message POST was made, so the command was not sent as a message. | Error reporting is deliberate since deebbbadc0 (2026-12-15). Which page error was reported is not in the log; a ResizeObserver warning has done this in another test. | Log the body of that POST. Then assert only that no POST ends in /message |
| TestAppearanceMessengerThemesBrowser | T appearance-messenger-themes.browser.cjs:314 gets `flow-start`, wants `flex-start`. The rule says `flex-start` (A dashboard-compact-themes.css:596-598), and no stylesheet contains `flow-start`. | The browser reports the keyword under another name. The left-aligned rule is in force, so I see no user effect. | Read the computed value of a plain `justify-content:flex-start` element in the same Chromium. If equal, accept both words |
| TestCompanionRigStudioCoauthorBrowser | Red, then pass. Line :71 waits for `phone_check` after the Unpack click; the state still showed `std:motion/phone_check`, with no error and no banner. | Load: 76 s at load 41 against 30 s in the passing run. `unpack()` (frontend/src/lib/companion-rig-studio-author/workspace-pack.ts:314-321) waits on flush, request and reconcile. | Log the /clips-v2/unpack request and response times in a red run |

#### FIXTURE GAP (10)
Patterns are those named in the Result of 261227-chore-browser-test-stale-expectations-and-fixtures.

| Test | Missing | Repair | Confidence |
|---|---|---|---|
| TestCompanionVrmSpeechBrowser | locks (503 /api/locks) | locks pattern in the test, as in companion_vrm_badge_browser_test.go:72. The shared startCompanionVrmBrowserFixture was deliberately left unchanged | high |
| TestCompanionVrmPhase2StudioBrowser | locks; the log has a 503 without its URL | same, and log URLs | medium-high |
| TestCompanionEmptyStateBrowser | locks (503) | locks pattern after companion_settings_browser_test.go:163 | high |
| TestCompanionSettingsVrmAndThemeBrowser | locks (503) and 404 on /api/companion/brain (four times) | locks pattern after :93, plus a Companion Brain callback (`SetCompanionBrain`, companion_brain_route.go:299) | high for locks, medium for Brain |
| TestOverlayBrokerBrowser | locks and alerts (503 each); its interaction checks before that passed | locks and alerts patterns at overlay_broker_browser_test.go:38 | high |
| TestWorkpanelBrowser | Config (500), locks, alerts (503), exec changes and jobs (404) | all four patterns at workpanel_browser_test.go:112 | high |
| TestLocksDeclaredLanesBrowser | Config; three 500s without URL | `workflowModeTestBackend` at locks_timeline_browser_test.go:400, as da52f754b9 did for the sibling test at :107 | medium-high |
| TestBgExecMonitorBrowser | Config; three 500s without URL. Theme checks passed. Not the user-only strip change | Config pattern at bg_exec_monitor_browser_test.go:231, and log URLs | medium-high |
| TestRailHorizontalScrollBrowser | agent record for `archivedlong`; daemon refuses to start at rail_horizontal_scroll_browser_test.go:129 | `seedPostCutoverFloor` (index_test.go:476), as for TestRailSessionMigrateBrowser | high |
| TestCompanionChoiceContracts | `leadModelEntries` moved to dashboard-lead-permissions-ui.js:220 in the script split 0d3fbfedaa (2026-12-24); T harness-switch-env.cjs:11 reads only the first file | load it with `readAssetSource`, which already joins both files (T asset-source.cjs:99). The page ships both (pages.go:206), so users are not affected | high |

#### STALE TEST, third one
- TestComposerExecSharedModelHistoryBrowser (medium-high). T composer-bang.test.cjs waits for 3 cached jobs, but the `seed` row has no `origin`, so frontend/src/exec-hud-model.ts:303 drops it. Changed on purpose by c9b92e07ba (owner history keeps only the user's own jobs). Repair: add `origin: "user"` to the `seed` row.

#### ALREADY REPAIRED (2)
- TestExecHUDBrowser: e3fe5edf93, ticket 261227-bug-exec-chips-missing-in-badge-strip. The commit records a pass.
- TestWidthGlobalSOTBrowser: 30e07c55a1. The `460 !== undefined` step was stale because of d27c539b87. The commit does not state a full pass, so confirm it in the next lane.

#### Suggested grouping
1. One ticket for the 10 fixture gaps and 3 stale tests. TestShaderPackBrowser waits until art work resumes.
2. The other 8 go to 261227-research-browser-red-leftovers as one logging step. Order: Markup, CenterNavigation, RailSeamlessOverlay, Weather, then the rest.

I searched ready/ and todo/ for these test names (part of each name): no browser-repair ticket lists them. TestCompanionChoiceContracts appears only in ready/261213-chore-wire-pure-node-dashboard-tests-into-verify.md:236.

#### Not read
- The second-run logs; I used their results and times from the table and file sizes only.
- The start of the TestCompanionChoiceContracts log (last 6 KB read; every failure there is the same ReferenceError).
- The code that turns `{{15}}` into a link, and the zero-time-step path of the sky easing.
- Any step after the first failure in each test; a repaired test may show a further one.

Totals (23): PRODUCT FAULT 0, STALE TEST 3, FIXTURE GAP 10, ALREADY REPAIRED or OWNED 2, UNCLEAR 8.
