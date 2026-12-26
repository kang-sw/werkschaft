# Browser test reds, shard 2/4: diagnosis (2026-12-27)

Evidence for the tickets that cite this file. Third batch of the browser lane: 204 tests,
156 pass, 2 skip, 46 red at a05b23ceec. 45 were red twice when run alone on the Mac;
TestPhase1ProgressiveLookBrowser was red once. Two of the 46 are not diagnosed here:
TestSettingsSectionTabBrowser is repaired by
261227-chore-browser-test-stale-expectations-and-fixtures, and TestSceneryPortalBrowser belongs
to the scenery work, which is paused (both runs: after the swap hold,
`#ws-scenery-portal` never becomes hidden, testdata/scenery-portal.browser.cjs:232, 60 s). Two
read-only diagnoses read the code at 2d53052bf9 and the logs. Two causes were then measured at
f5ade41063 (last section); every other repair below is untested until its ticket verifies it.
The earlier batches are in `261227-browser-red-diagnosis-shard0.md` and
`261227-browser-red-diagnosis-shard1.md`.

Note by the lead: the settling runs replace two readings of Part A. The focus fault of
TestBoardStateFilterBrowser is now confirmed. At the top of the conversation the text really
moves by 50.9 px when an older page of the same day arrives; in the middle of the page it
does not move and only the row's box edge does.

## Part A: board, chat and conversation (23 tests)

done: batch 3, wsdashboard shard 2/4, 23 tests

Read-only. Code read at develop 2d53052bf9 (9d8bfef6bb plus one ticket commit); logs are from a05b23ceec. Nothing was rerun, so every cause below comes from code, history and logs. Paths are under agents-plugin-tool/internal/wsdashboard/; A = assets/, T = testdata/.

#### Answer
- No fault that loses text or data was found.
- One probable product fault: TestBoardStateFilterBrowser (keyboard focus in the board filter list).
- TestConvOlderScrollBrowser is NOT the reproduction (2038)=a waits for. The text did not move; the test measures the wrong edge. However, the subtest that passes (at-top) may hide a real 51 px shift. See the next section.
- TestBoardCenterAnchorBrowser does not show content moving. Its harness lacks a function, so a frame never grew.
- None of the 23 is repaired on develop or on impl/develop/essay-steep-rhyme. One is owned by an open ticket.

#### TestConvOlderScrollBrowser (for the Owner's decision)
**Verdict: STALE TEST, high confidence.** Same numbers in both runs.

- What moved: only the top edge of the oldest row's box, -39 to 12 (51 px). The next row stayed at 88 -> 88.
- Why: the oldest loaded row carries the date line inside its own box. When an older page of the same day loads, the date line moves to the new oldest row. Its height is 22 + 14 px margin (A/dashboard-conversation-projections.css:126) + 11.5 px x 1.3 text = 51 px. The row's text was at -39 + 51 = 12 before and is at 12 after.
- Deliberate: a4f8cf6afe (2026-12-20) put the date line in the row. The code then holds the text, not the box (A/dashboard-conversation-dates.js:125-131, A/dashboard-conversation-residency.js:213-223; 42a85c4aca extended this).
- Reader steps: yes, wheel up until an older page loads. Visible movement of the text: 0 px. Nothing needs to correct itself.
- Test repair: in T/conv-older-scroll.browser.cjs:13-31, measure the row's content below `.conv-date-sep`, not the row box. No product change.

**Side finding: possible real shift in the at-top subtest, which PASSES. Medium confidence, derived, not measured.**
- There the pane stands at scrollTop 0 when the page lands, and the test confirms the row's box stayed within 2 px. If the same 51 px date line leaves that box, the text in it and everything below must move UP by 51 px.
- Likely reason: at scrollTop 0 the row starts 17 px below the pane edge. After the page lands, the first row crossing the edge is a new one above it, so that row becomes the anchor (convoDateAnchor, A/dashboard-conversation-dates.js:132-141).
- Reader steps: scroll to the very top and wait for the older page. About 51 px, on a page that ends the same day. It stays, because the test samples after scrolling has settled. Possible since a4f8cf6afe (2026-12-20).
- Settling run: at-top alone, printing `kept[1]` was/now and the text position of `kept[0]`. If `kept[1]` moves by about -51, this is a real, small reproduction.
- I propose no change to the scroll logic.

#### Probable product fault
| Test | Confidence | Cause | What a user notices | Smallest repair / settling run |
|---|---|---|---|---|
| TestBoardStateFilterBrowser | medium, inferred; same failure in both runs | T/board-state-filter-browser.cjs:316: after an arrow key in the open filter list, the right option is selected but does not have focus. The toolbar re-fit remembers the focused element at its start (A/cards-toolbar-swap.js:17) and, some frames later, puts focus back on it (:43), although selectFilter has already moved focus (A/cards-toolbar.js, selectFilter). d6ec863d75 (2026-12-13) removed the immediate path and left only this delayed one | On a narrow board, moving through the filter list with arrow keys: focus can jump back to the previous option, so the next key starts from the wrong place | Restore focus only if it was lost (active element is body), not if it moved to another filter option. Settle first: log the key, activeElement and the remembered element at :316. A different element there would refute this |

#### Owned by an open ticket
| Test | Confidence | Cause |
|---|---|---|
| TestExecCompletionRowBrowser | medium-high; URLs not in the log | Exactly two 403s on the read-only LAN page (T/exec-completion-row.browser.cjs:68). Matches the two `403 /api/config/snapshot` in ready/261227-bug-lan-viewer-requests-local-only-routes. Add this test to that ticket |

#### Fixture gaps
| Test | Confidence | Pattern that applies |
|---|---|---|
| TestConvSumiVisualBrowser (conv_sumi_visual_browser_test.go:233) | high | seedPostCutoverFloor. Start is refused: "holder association sumivisual has no authoritative agent record" |
| TestReplySplitBrowser (reply_split_browser_test.go:65) | high | seedPostCutoverFloor, same refusal |
| TestRemoteChatE2EBrowser (remote_chat_e2e_browser_test.go:139) | high | seedPostCutoverFloor, same refusal |
| TestWhiteboardEffectsViewPreviewBrowser (whiteboard_effects_browser_test.go:355) | high, URLs in the log | Config + locks + alerts (`/api/config/snapshot` 500, `/api/locks` 503, `/api/alerts/history` 503). The branch's edit in this file is for TestWhiteboardReplyBrowser, not this test |
| TestConvoCrossZoneBrowser | medium-high | Config + locks + alerts through bindGalleryShellServices (inferred from the same 500/503 pattern). Second defect, run 2 only: T/convo-cross-zone.browser.cjs:182 waits for height <= 22.1, then :196 demands exactly 22 and got 22.03125. Wait for 22 or allow 0.1 |
| TestUnifiedCardPageZeroBrowser (T/unified-card.browser.cjs:425) | medium | Same helper. The 404s have no URL in the log, so log URLs first and check them after the repair |
| TestCompactThinkingSpinnerBrowser (T/compact-thinking-spinner.browser.cjs:79) | medium-high, URL not in the log | Config (one 500). The spinner geometry it printed looks normal |

The three seedPostCutoverFloor tests never reached a browser, so their real checks are still untested.

#### Stale tests: harness lacks a function the product now calls
| Test | Confidence | Missing, and since when | Repair |
|---|---|---|---|
| TestBoardCenterAnchorBrowser | high | routerFrameHeights / routerFrame (A/dashboard-frames-nav.js:268 and :370; 9a7131ae84). The frame-height message throws, so topic-9 stays at its 40 px start height instead of 260 (T/board-center-anchor.browser.cjs:142) | Stub both next to convoFrameHeights in T/board-scroll-update-boundary-fixture.cjs |
| TestBoardFrameBands | high | frameUnband (684dc15936) | Add it to the list at board_frame_bands_browser_test.go:30 |
| TestBoardFramesMountLazily | high | frameUnband (684dc15936) | Add it at board_frame_lazy_browser_test.go:157; :416 also extracts mountFrame. :274 extracts applyFrameHeights and will probably need a routerFrameHeights stub |
| TestBoardSnapDeckP3Browser, all 5 cases | high | desktopShell (defined in A/dashboard-actions.js:362, which is not loaded). History points to 7b895d479a / f43f9a7dc2 (2026-12-24); I did not pin which one added the failing call | Stub `desktopShell` returning false in the bootstrap |
| TestBoardSnapDeck0512Browser, 10 errors | high | desktopShell, same | Same stub |
| TestConversationPresentationMergePreservesIdentityAndDisclosures | high | convoWBIndex (A/dashboard-conversation.js:18; d9be74b83a) | Extract it with its helpers (convoWBStore and others) in conversation_navigation_test.go |
| TestCompactComposerBrowser | high | wsWritePhase (A/dashboard-companion-messenger-control.js:34; the fallback without a scheduler went with d6ec863d75) | Load layout-phase.js first in the JS list of T/compact-composer.browser.cjs |
| TestWrefHoverBrowser | high | wsLayoutScheduler inside the document frame (../wswhiteboard/assets/doc-frame.js:119; 1f0a984928) | Put layout-phase.js before doc-frame.js in frameBody, wref_hover_browser_test.go. All hover steps passed; only the final page-error check failed |

CenterAnchor: step 1 (scroll down, drift <= 1 px on every frame) passed. The drift check of step 2 and all of steps 3-6 did not run, so the lane says nothing about them. After the stub, rerun this test first.

#### Stale tests: the product changed
| Test | Confidence | Cause | Repair |
|---|---|---|---|
| TestBoardHoldHeaderOverviewRailBrowser | high | The probe sets `--ov-width` to 360 but measures the whole panel (T/board-hold-header-overview-rail.browser.cjs:335). With room at the side, the panel also spans the related-agents gutter (A/dashboard-overview-agents.css:3-5; d246cb8288): 632 = 360 + 272 | Measure `.d-ov-panel-bg`, which has width `--ov-width` |
| TestEntryRowsBrowser | high | T/entry-rows.browser.cjs:207-208 waits for a jump link, but the fixture's only effect is a log row (entry_rows_browser_test.go:56). a2fb619322 (2026-11-21) removed the redundant link from log rows; the row itself is the link | Click `.wbupdate-log[data-wb-element]` and read the target there |
| TestGalleryBrowser | medium-high, inferred | T/gallery.browser.cjs:393 needs a tall log. The fixture writes 60 log lines (gallery_browser_test.go:49-51); 0cbc03abad (2026-12-26) folds them into a one-line run, so the pane cannot scroll | Make every few lines a reply, as 684dc15936 did for the open-asks harness |
| TestBand3BoardWidthDoesNotLeakBrowser | medium-high, inferred | T/band3-boardw.browser.cjs:129 expects the drag to rewrite the session record without `bb`. cf6f2564ee (2026-12-05) moved the conversation width to the global key `ws.dashboard.convow`, so the drag no longer rewrites that record. The old `bb` stays there unread; the width checks passed | Check that `bb` has no effect and that `ws.dashboard.convow` changed |

#### Unclear
| Test | What is known | Run that settles it |
|---|---|---|
| TestPhase1ProgressiveLookBrowser (30 s timeout once, then passed in 2.1 s) | The board and diagram parts had finished; it stopped in the "shell rail burst" step (T/phase1-progressive-look.browser.cjs:169). Possible, not shown: a real rail update from the server replaced the 8 injected ones, so the marker vanished | 20 runs alone. On timeout print `#r-rail` data-h, whether `#look-rail` exists, and the open rail sockets |

#### Suggested tickets (not written)
1. New bug: filter-list focus jumps back (TestBoardStateFilterBrowser), after its settling run.
2. todo/261227-research-browser-red-leftovers: add the at-top 51 px measurement and TestPhase1ProgressiveLookBrowser.
3. ready/261227-bug-lan-viewer-requests-local-only-routes: add TestExecCompletionRowBrowser.
4. One third batch for the other 20 tests (7 fixture gaps, 13 stale), after the first batch lands.

#### Not read / limits
- Second-run logs were read for 11 tests: ConvOlderScroll and StateFilter, CrossZone, UnifiedCard, Band3, EntryRows, Gallery, ViewPreview, WrefHover, CompactThinking, CompactComposer. For the others I used only the first log and the table.
- I did not read the 101-line branch diff in full: its file list, its commit messages, and four of its files.
- I did not check whether later steps of a test hide a second failure behind the first one.

Totals: PRODUCT FAULT 1 (inferred), STALE TEST 13, FIXTURE GAP 7, OWNED 1, ALREADY REPAIRED 0, UNCLEAR 1 = 23.

## Part B: shell, settings and companion (21 tests)

done: batch 3, wsdashboard shard 2 of 4

### Browser reds, wsdashboard shard 2 of 4 (batch 3)

Read-only: logs, source at develop (9d8bfef6bb plus one docs commit), git history. Nothing was run, so no repair below is tested. A = internal/wsdashboard/assets, T = internal/wsdashboard/testdata.

**Result: no confirmed product fault and no sign of lost text or data.** Four tests stay UNCLEAR. All 21 failed at the same place in both runs, except TestOnboardingSettingsCompactionBrowser, which got further in run 2.

**AuditRowsBound (224 of 225): no lost row.** The first init event is built twice on purpose: once as the session banner and once as its own row inside that banner, which is a closed `<details>`. The count includes both; the inner row is not visible until the banner is opened.

#### 1. UNCLEAR, most likely to hide a product fault first

| Test | What fails | What I know | Run or log that settles it |
|---|---|---|---|
| TestDashboardLatencyBrowser | T/dashboard-latency.browser.cjs:105, called from :185 (`reveal`), 60 s timeout | Not a timing failure: no duration is asserted. The page loaded, and `cold` and `refresh` completed. After the hidden tab is shown again, the test's end condition is never met: both regions applied, and the first `.wb-history` bound, not filling, nothing pending (:58-62). If real, a user would see a stale or still-loading board after returning to the tab. Lead, not proven: 818e0c7991 (2026-12-16) paces hidden region reveals through the stream queue; the test is from the same day (c78b9148ef) | Alone; on timeout print `latency.applied`, `WsSessionState().held`, and the first history's `_wbHistoryBound`, `_wbHistoryFilling`, `_wbHistoryPending.length` and its topic's `data-wb-virtual` |
| TestSessionSwapLoafBrowser | T/session-swap-loaf.browser.cjs:155, 60 s timeout | Not a timing failure: the page loaded and the first swaps passed (:148-153). After the swap to `livepeer`, topics that are not marked evicted stay stubs. If real, a user would see topic headers whose bodies do not load by themselves. Lead, not proven: automatic fill is skipped while the residency ledger refuses (`canAutoExpand("board")`, A/dashboard-board-stub.js, `boardStubLoadAll`), which may be intended | Alone; on timeout print the stub keys, `virtualEvictedMeta` keys, `wsResidencyLedger.canAutoExpand("board")`, and `stubState` want, queue, load and unavailable |
| TestCompanionBodyClickMessengerKnockBrowser | T/companion-body-click.browser.cjs:661, 10 s | Everything before the last (Korean) doze step passed. The companion does not reach `idle_doze` after a reported idle of 210 s. 50828df9c8 (2026-12-21, new default pack) added `canRest` (default-pack/state-machine.js:1113-1117): no sleep while the lead is not idle, the Brain works, the user types, or an ask is open. The test's step is older (4aca21d14b). Leans STALE TEST or FIXTURE GAP; cosmetic at most | On timeout print the `canRest` inputs (leadPhase, brainPhase, typing, openAsks, urgentActive), `idleMs` and the current clip |
| TestAgyOutputRateHoverAndRowBrowser | T/agy-output-rate.browser.cjs:42 | The agent list shows 70 t/s, the rail hover card shows no rate. The fixture stores the rate only in the recovery file, and writes it after the registration (rail_hover_browser_test.go:139-153). `OutputRateCache.Warm` (wslive/output_rate.go:276) reads once and also keeps an empty answer, so indexing before the file exists would hide the rate for good. Leans FIXTURE GAP: `snapshotResult` (snapshot_cache.go:450) remembers a rate that is in the snapshot. If real: no speed on the hover card of such a session | Write the rate file before the registration. Green = fixture order; red = look at the overlay (snapshot_cache.go:451-453) |

#### 2. ALREADY REPAIRED or OWNED

| Test | Confidence | Evidence |
|---|---|---|
| TestExecHUDChangesScaleBrowser | high | Agent-origin jobs left the owner strip in c9b92e07ba. Owned by 261227-bug-exec-chips-missing-in-badge-strip: 42d38e41e7 on impl/develop/amber-thumb-salon splits the jobs by origin, and its message says Scale passed |
| TestIdeShellPhase2Browser | high for the failing check | The failing 560 px filler check (:365 on the lane) was removed from develop by 0d26007f5d (2026-12-26), after the footer became a single-bar meter (c855f101ad). Rerun only; the rewritten test was not run here |

#### 3. FIXTURE GAP

Pattern names refer to impl/develop/essay-steep-rhyme.

| Test | Confidence | Cause | Pattern to apply |
|---|---|---|---|
| TestCompanionClipV2BrowserSpawn | high | 503 on `/api/locks?history=0`; its feature checks passed | Locks, bound per test on `fx.d` (companion_clip_mark_spawn_browser_test.go:65) |
| TestCompanionPuppeteerCompactMessengerBrowser | high | 503 on `/api/locks`; alerts are bound already (companion_puppeteer_browser_test.go:108) | Locks |
| TestOnboardingSettingsCompactionBrowser | high | 503 on locks and `/api/alerts/history`; Config is set already. Run 1 also timed out at T/settings-compaction.browser.cjs:119; run 2 passed that point, so that part looks like load | Locks and alerts. The file is in package `wsdashboard_test`, so the unexported helpers need a test export |
| TestInsightsPageBrowser | high | 500 on `/api/config/snapshot`; locks and alerts are bound already (insights_browser_test.go:54-63) | Config |
| TestDaemonGuideStepsBrowser | high | 500 and 503, the family of TestDaemonGuideIntroBrowser. **The branch does not repair it:** it adds `shellServices` but passes `false` for Steps | Pass `true` in the Steps call (one word), on that branch if it is still open |
| TestRailLifecycleDragBrowser | high | Daemon refuses to start: association `bgrow` has no agent record (rail_lifecycle_drag_browser_test.go:294) | `seedPostCutoverFloor` |

#### 4. STALE TEST

| Test | Confidence | Deliberate change | Smallest repair |
|---|---|---|---|
| TestTierRoutingUIBrowser | high | 08cf841411 (2026-12-26) hides the deprecated `implementer` role, so its card is gone (T/tier-routing-browser-helpers.cjs:1006) | Use another role that has a packaged default. `implementer` is used from :1006 to :1122 and in the surface list at :443 |
| TestShellVanishBrowser | high | 6d6d7a932b (2026-12-18) removed the blur and changed the Overview scrim colour (A/dashboard-overview.css:7). That commit updated the overlay test, not this one | Compute the expected colour from the new scrim (T/shell-vanish.browser.cjs:118-119), light and dark |
| TestRailWorktreeFoldBrowser | high | b3d1078137 (2026-12-06) keeps rail actions visible: `.rnew` has opacity .7 at rest (A/dashboard-rail-overlays.css:92-93). Its message names existing fold failures | Expect `.rnew` visible at rest (T/rail-worktree-fold.browser.cjs:95). Check the gear line :96 too; it may be next |
| TestCompanionSettingsBrowser | high | b2eea148fe (2026-12-02) replaced the resize bar with a throttle knob above the gear, bottom left (A/dashboard-companion-window-modes.css:129-138). The test wants the grip bottom right | Replace `sameRow` and `gripClearOfDock` (T/companion-settings.browser.cjs:130,133) with: knob above the gear, no overlap |
| TestCompanionRigStudioPhoneParityBrowser | high | e182c97aa5 (2026-12-21): props owned by a clip keep the clip's visibility in every selector mode (A/dashboard-companion-rig-studio-stage-playback.js:89-92) | At T/companion-rig-studio-phone-parity.browser.cjs:103 expect the phone visible for the phone-owning clip; keep the strict table for `idle_parity_qa` (:105-111) |
| TestCompanionStageWindowBrowser | high | b57800ec23 (2026-12-09, Owner approved) waits 90 s before idle; the test waits 30 s for 6 fps (T/companion-stage-window.browser.cjs:166) | Move the activity time back through the test's existing seam. A longer timeout would add minutes, because `idle()` runs twice |
| TestComposerExecJobsRetryBrowser | high | c9b92e07ba: the owner model keeps only rows with `origin: "user"` (frontend/src/exec-hud-model.ts:301-303). The fixture row has no origin (T/composer-bang.test.cjs:511-514) | Add `origin: "user"`. Not in the amber-thumb-salon diff I read (42d38e41e7); its newer tip e3fe5edf93 was not opened |
| TestAuditRowsBoundBrowser | high from code, not seen in a DOM | Banner plus inner row since 89cb558686 (2026-11-23; now A/dashboard-audit-rows.js:292-296). c510df7482 (2026-12-13) then wrote an equality that forgets the inner row (T/audit-rows-bound.browser.cjs:72) | Count only rows outside `.au-sysrow > .conv-audit-items`, and check that the banner holds exactly one row |
| TestFrontendSettingsNav | high | 5eb093ba57 (2026-12-26) added `dashboard.harness_update_check_enabled`; the catalog on develop has 18 (frontend-settings-nav.test.js:131 wants 17) | Same count as TestSettingsIAReorgBrowser in batch 2. Prefer a check that does not pin the number |

#### Suggested grouping

1. **One word on essay-steep-rhyme:** DaemonGuideSteps.
2. **One ticket, batch 3 stale and fixture repairs:** the other 5 fixture gaps and the 9 stale tests. FrontendSettingsNav could join batch 2, which already repairs the same count.
3. **Add the 4 UNCLEAR tests to 261227-research-browser-red-leftovers,** DashboardLatency and SessionSwapLoaf first. AuditRowsBound can leave that list.

#### Not read or not proven

- Checks behind the first failure of each test: a repair may uncover another one.
- The tier graph helpers past :1015 (grep only), the fixture body of BodyClick, and `boardStubLoadAll` in full.
- The new scrim colour was not calculated against the measured 15,17,20.
- I did not search every open branch, only the two you named that carry code.

Totals (21): PRODUCT FAULT 0, STALE TEST 9, FIXTURE GAP 6, ALREADY REPAIRED or OWNED 2, UNCLEAR 4.

## Settling runs (2026-12-26T19:19Z to 19:32Z, f5ade41063)

status: done
result: Two measuring runs at f5ade41063 on the Mac (headless, exec.locked, one job at a time). Nothing repaired or committed; worktree is clean (git status empty) and not released.

### RUN 1 (older page at the top): CONFIRMED
The text moves UP by 50.9 px and does not come back. Row box stays; only the date line leaves it.
Format per row: boxTop/textTop/dateLine, px from the pane's content top. Rows = the 3 oldest resident rows before release. "Settled" and "settled+120 frames (~2 s)" were identical in every run.

at-top, 3 runs, all identical (test PASSES):
 cycle1 before: scrollTop 0, scrollHeight 2275; 17/69.9/yes | 144.3/145.3/no | 264/266/no
 cycle1 after : scrollTop 9206, scrollHeight 11430; 17/19/no | 93.4/94.4/no | 213.1/215.1/no
 cycle2 before: 0, 11430; 17/69.9/yes | 144.3/145.3/no | 520.4/522.4/no
 cycle2 after : 9193, 20572; 16.8/18.8/no | 93.2/94.2/no | 469.3/471.3/no
 After 30 further wheel steps (600 px): rows at box 617 / 616.8, text 619 / 618.8, still no date line: moved exactly by the wheel, nothing returns.
 Two steps per frame trace: first scrollTop 0 -> 9155 (cycle2: 9142) with text still in place (70 / 69.8); 1 frame (~6 ms) later scrollTop +51 (9206 / 9193), date line gone, text at 19 / 18.8. I did not trace which code writes that +51.

mid-page (near-top), 3 runs, identical:
 cycle1 is itself at scrollTop 0 and shows the same 50.9 px shift as above (same numbers).
 cycle2 before: 56, 11430; -39/13.9/yes | 88.3/89.3/no | 464.4/466.4/no
 cycle2 after : 9198, 20572; 11.8/13.8/no | 88.2/89.2/no | 464.3/466.3/no
 => text stays (13.9 -> 13.8), only the box edge moves -39 -> 12, as you predicted.
 NOTE: near-top FAILS in all 3 runs at this assertion ("cycle 2: the reader's row moved in the viewport", was -39 now 12). It also fails on the clean tree with no print lines (1 run, conv-near-top-clean.log). So the test compares only the box edge, and here reports a move that the text does not make.

Older page ends on another day (ring files 0..387 renamed two days back, so the boundary of the first older page is a day change), 3 runs, identical:
 cycle1 (other day): before 17/69.9/yes -> after 17/70/yes, scrollTop 0 -> 9206, scrollHeight 2275 -> 11481; rows 2 and 3 unchanged (144.3/145.3, 264/266). NO movement: the row keeps its date line.
 cycle2 (same day again, control): 17/69.9/yes -> 16.8/18.8/no: the 50.9 px shift again.
 (A first attempt at this variant used a WS_-prefixed env var that never reached the test; those 3 runs were plain same-day repeats and their logs were overwritten.)

### RUN 2 (board filter arrow keys): CONFIRMED
The re-fit moves focus back. It remembers the old option before selectFilter's focus() runs, and restores it one frame later (restore stack = cards-toolbar-swap.js:43, remember = :17; mapped from bundle lines 57686 / 57660). No other focus mover or blur appeared in the log.
Fails on the very first key (ArrowDown, discussing -> waiting). Times in ms (performance.now), f = rAF counter.

 run1 ArrowDown: keydown 5055.7 f1 | re-fit remembers [discussing] 5059.7, again 5060.9 (second, pending re-fit supersedes) | selectFilter focus()->[waiting] 5062.4 f1 | re-fit focus()->[discussing] 5077.8 f2. At :316 activeElement=[discussing], checked=waiting. Still so after 60 frames.
 run2 ArrowDown: keydown 5032.2 f1 | remembers [discussing] 5036.1, 5037.4 | focus()->[waiting] 5038.9 f1 | restore->[discussing] 5053.5 f2.
 run1 ArrowUp: keydown 6129.2 f65 | remembers [waiting] 6133.3, 6134.2 | focus()->[discussing] 6135.6 f65 | restore->[waiting] 6149.3 f66.
 run2 ArrowUp: keydown 6108.2 f65 | remembers [waiting] 6112.2, 6113 | focus()->[discussing] 6114.3 f65 | restore->[waiting] 6130.5 f66.

Next arrow starts from the STALE option that holds the focus, not the checked one (real key via page keyboard, no refocus), both runs:
 after first ArrowDown (focus discussing, checked waiting): ArrowDown -> waiting again, i.e. the press seems to do nothing (focus lands on waiting; no filter change, so no re-fit).
 after ArrowUp (focus waiting, checked discussing): ArrowDown -> implementing (from the checked option it would be waiting): one option skipped.
The test's own locator.press() refocuses the checked option before each key, so only its focus assertion sees this.
Harness caveat: my extra real ArrowDown moved focus and so let the first failing assertion pass; the run then failed on the same focus assertion at the next key (ArrowUp). Both failures are in the data above.

Instrumentation: run 2 wraps HTMLElement.focus/blur and the document.activeElement getter in the test page; no product file changed.

Logs in the lead's scratch directory, measure-261227/ : conv-at-top-{1,2,3}.log, conv-near-top-{1,2,3}.log, conv-near-top-clean.log, conv-otherday-{1,2,3}.log, board-{1,2}.log, print-otherday.diff (the prints that were used).
omitted: none
