---
title: "브라우저 테스트 실패 중 원인이 아직 불분명한 항목 조사"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem while they are open
  261227-chore-browser-test-stale-expectations-and-fixtures: removes the fixture noise first
  261227-chore-browser-test-stale-expectations-batch-2: the same for shard 1
  261227-chore-browser-test-stale-expectations-batch-3: the same for shard 2; also takes TestAuditRowsBoundBrowser, which is diagnosed now
  261227-chore-browser-test-stale-expectations-batch-4: the same for shard 3
  261227-bug-conversation-text-jumps-when-older-page-lands-at-top: holds (8684); the scroll item of shard 3 waits for it
  261227-bug-escape-in-article-does-not-restore-maximized-panel: probably settles the second half of TestOverlayBrokerPairedBrowser
  261227-bug-composer-text-lost-on-quick-reload: product fault split from settling run item 1 (SelectionNote); now ready/
  261227-bug-held-capture-draft-cannot-be-kept-from-another-window: product fault split from settling run item 2 (CaptureHeld); now ready/
  261227-bug-gallery-pinned-topic-loses-reading-position-on-session-switch: product fault split from settling run item 3 (TestGalleryViewStateBrowser)
  261227-bug-docked-preview-card-stays-scroll-hidden-after-boot: product fault split from settling run item 10 (TestFileCardScrollBrowser)
  261227-bug-document-scroll-board-stubs-never-refill: suspected product fault split from Batch 2 (TestBoardTopicUnitsBrowser)
---

# Browser reds with an open cause

## Question

For each red below: is the product wrong, and what does a user see? The evidence so far is in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`,
`ai-docs/ref/261227-browser-red-diagnosis-shard1.md`,
`ai-docs/ref/261227-browser-red-diagnosis-shard2.md` and
`ai-docs/ref/261227-browser-red-diagnosis-shard3.md`. Each item names the one run that settles
it. A real product fault gets its own ticket.

## Open items

| Test | What is seen | Run that settles it |
|---|---|---|
| TestRailRowMetaBrowser | On the approval row at 200 px the harness badge passes the right edge of its link | Log the link edge, badge edge, chip width and tail width, and take a picture |
| TestSessionSwapBrowser | One more observed node after the first swap, then flat | List the observed targets before and after the first swap |
| TestOverlayBrokerPairedBrowser, second half | Escape does not shrink the maximized panel: in the shell pass, `[data-ws-overlay-expanded]` is still there 20 s after the key (`overlay-broker-paired.browser.cjs:96`). Now steady: red 6 of 6 alone on `0af157f866`, from load 4 up | Log the focused element and the panel state just before Escape |
| TestPreviewRegionBrowser/frame_embed_clip | The capture note never becomes visible after the frame's parent is clipped | Run it alone after the Config repair and dump the note's display and position |
| TestBoardScrollP1FixesBrowser | One layout read where the test wants none | Log a stack trace on that read |
| TestEphemeralAuditBrowser | The trigger is more than 260 px from the right end of the bottom bar; also red on `c091fb0982`. Leans stale: the locks readout came between them later | Log the distance and the widths of `#locks-trigger`, `.lk-tele` and `#holders-trigger` |
| TestUnifiedTitlebarBrowser | On Home at 800 px with win32 window controls, the drag area `.tb-drag` (393 to 540 or 662 px) covers the button `#tkh-team` in the page frame (533 to 621 px), in dark and in light. Red 6 of 6 alone on `0af157f866`; it passed at `b6490014ee` | Log the reserved rectangles the page frame reports and the time of each report. The right edge of the drag area differs between runs, so check whether the test reads it before the last report arrives |

Added from shard 1. The first two may be product faults a user can meet; settle them first.

| Test | What is seen | Run that settles it |
|---|---|---|
| TestCommandShortcutAndMiniFrameBrowser, step `:574` | In the mini chat, Escape does not close the command popup after an image was opened and closed | Alone, logging at `:573` the focused element, what `miniFrameHasLocalOverlay` matches, and `defaultPrevented` |
| TestFileCardScrollBrowser | After Refresh on a preview card the old reading position does not come back; intermittent | Five runs on develop, printing `scrollTop`, `scrollHeight`, `_previewScroll`, `_viewInput` and `_scrollFillReset` on timeout |
| TestBoardOverviewShortcutBrowser | The second language pass fails at its first Ctrl+Q; Overview does not open | Swap the order of the languages; log the focused element and `WsOverview.active()` |
| TestBoardJSONMetricsBrowser | Two different failures in two runs | Alone on an idle host, logging which topic lost `data-wb-virtual` and who called `virtualHydrate` |
| TestReentryProfileBrowser | 600 audit rows, 596 wanted; rows are extra, not missing | List the four extra `data-au-row-key` values and check the owner rule in `c510df7482` |
| TestTopicRangeGapBrowser, F9 | A point just inside the gap's edge hits the button, not the border | Log the rectangles of the gap and the button |
| TestCompanionSourcesBrowser | Two POST requests where one is wanted; leans stale | Print the paths of the recorded requests |
| TestQuotaContinuationUIBrowser | The page never becomes network-idle; leans stale | Log requests that are open or repeat after 5 s |

Added from shard 2. The first two may be product faults a user can meet; settle them first.

| Test | What is seen | Run that settles it |
|---|---|---|
| TestDashboardLatencyBrowser | After a hidden tab is shown again, the board never reports that it is complete (60 s) | Alone; on timeout print `latency.applied`, `WsSessionState().held`, and the first history's `_wbHistoryBound`, `_wbHistoryFilling`, `_wbHistoryPending.length` and `data-wb-virtual` |
| TestSessionSwapLoafBrowser | After a session swap, topics that are not marked evicted stay without a body (60 s) | Alone; on timeout print the stub keys, the `virtualEvictedMeta` keys, `wsResidencyLedger.canAutoExpand("board")` and `stubState` |
| TestCompanionBodyClickMessengerKnockBrowser | The companion does not fall asleep after 210 s without activity; leans stale (`50828df9c8`) | On timeout print the inputs of `canRest`, `idleMs` and the current clip |
| TestAgyOutputRateHoverAndRowBrowser | The hover card shows no speed; leans fixture order | Write the rate file before the registration |
| TestPhase1ProgressiveLookBrowser | Red once in two runs, in the step "shell rail burst" | 20 runs alone; on timeout print `#r-rail` data-h, whether `#look-rail` exists, and the open rail sockets |

Added from the first repair batch (`261227-chore-browser-test-stale-expectations-and-fixtures`, `dfc3d3edc3`). The first one may lose text a user wrote; settle it first of all items in this ticket.

| Test | What is seen | Run that settles it |
|---|---|---|
| TestSelectionNoteBrowser | One full pass in three runs alone. The others stop at different steps: `:235` four restored note chips are missing 30 s after memo, board session, live session; `:133` `#quote-updated` does not show after `fetch(updates)`; `:199` ordinary edits did not survive a reload (seen once) | 10 runs alone; on failure print the stored draft, the draft key, the last save time and the reload time, to see whether the text was never saved, saved under another key, or saved and not shown |
| TestBoardSnapDeckFeelBrowser, wheel reversal | 8552 where 8549 is wanted (8409 + 140) while frames still load, although the canvas height was settled first | Log each scroll write with its caller between the wheel event and the reading. The scroll code itself stays unchanged while (8684) is open |
| TestBoardSnapDeckFeelBrowser, Part 3 | Four idle animation frames with the deck open, none wanted: one direct `queueFrameHeight` call and three from `layout-phase.js` `schedule()`. The same before and after `9a7131ae84` | Count for 10 s: do the frames stop or repeat? Repeating costs power for a user, a single settling pass does not |
| testdata/fullscreen-width.browser.cjs (no Go test and no CI job calls it) | `capture-normal` at 1280 px gives 677.34 where 717.34 is wanted, exactly 40 px less | Find the commit that changed the side padding; then repair it and call it from a Go test, or delete it |

Changed by the same batch:

- TestOverlayBrokerPairedBrowser: the second half passed alone (2.71 s) and timed out once in a batch of seven tests. That no longer holds: on `0af157f866`, which includes the Escape fix `f3890a6b45`, it fails alone every time (see the item above).
- TestPreviewRegionBrowser: 31 of 32 cases pass after the Config repair; `frame_embed_clip` still fails, so the item above stays.

Added from shard 3 (`ai-docs/ref/261227-browser-red-diagnosis-shard3.md`). The first four may be product faults a user can meet; settle them first.

| Test | What is seen | Run that settles it |
|---|---|---|
| TestGalleryViewStateBrowser | After a session swap and back, a pinned topic opens at the top instead of at 222; no saved position existed at that moment | Alone; print the `p:t:deep` entry right after the page change, before the swap and after it, plus `viewLive` for that body |
| TestFileCardThreeStateBrowser | Page error "Cannot read properties of undefined (reading 'flush')" from the served page; every step before the final error check passes | Print the stack of that error |
| TestCompanionRigStudioMarkupBrowser | The log hides the real error. The failing step is in the guard that keeps a drawing unchanged while its upload runs | Add `failedUpload.catch(() => {})` after `:496`, then read the real assertion |
| TestCenterNavigationBrowser | The reference link in a topic recap is absent, not hidden | Print the `.trecap` outerHTML of topic `stream` before `:91` |
| TestSessionSwitchHeaderBrowser | On the return to a session some frames have no `#grid` although the document is not loading: a short blank, or a gap in the test's loading rule | Print `readyState`, URL and body length for those samples, and take a picture |
| TestPinnedCardsIgnoreBoardFilterBrowser | With the filter 'discussing' the pin button of `discussing1` is never visible (`:124`) | Print `data-wb-offwindow`, `data-wb-virtual` and the computed display up to the card; retry after scrolling it into view |
| TestChatViewProductionBrowser | In the compact session a click on a flowchart tile opens no visible popover within 15 s (`:194`) | Print the popover's hidden state and rectangle, and which element took the click |
| TestBoardChatSmallUXBrowser | The panel frame never gets above 20 px (`:38`); leans fixture gap, and the 10 s limit is passed as the wrong argument | Log the URLs of the refused modules and of the 404, and whether the iframe exists |
| TestSwapForcedLayoutsBrowser | 7, 8 and 7 forced layouts per swap, at most 5 allowed; not new | Compare the logged stacks with a run at the base of `261213-chore-wire-pure-node-dashboard-tests-into-verify`. Do not raise the limit |
| TestCompanionRailSeamlessOverlayBrowser | The click zone falls back to a generic box because the laptop has no projected bounds 140 ms after a layout change | Log the laptop's visibility and `source` for 2 s at that point |
| TestCompanionVrmBrowser | `getExtension` returns null on the last context created on the page; probably the wrong context | Log `isContextLost()` and the canvas class of that context |
| TestComposerExecBrowser | An extra POST to `/api/frontend-errors`; the command was not sent as a message | Log the body of that POST. Then assert only that no POST ends in `/message` |
| TestAppearanceMessengerThemesBrowser | Computed `flow-start` where `flex-start` is wanted; no stylesheet contains `flow-start` | Read the value of a plain `justify-content: flex-start` element in the same Chromium. If equal, accept both words |
| TestCompanionRigStudioCoauthorBrowser | Red, then pass: waits for `phone_check` after the Unpack click under load 41 | Log the request and response times of `/clips-v2/unpack` in a red run |

Added from the first blocking lane run (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, `0af157f866`):

| Test | What is seen | Run that settles it |
|---|---|---|
| TestSettingsSideChatBrowser | Settings opens, but its search field `[data-settings-search]` is in the page and stays hidden for 15 s (`settings-side-chat.browser.cjs:84`), in all three modes (messenger, avatar, off). Red 6 of 6 alone; it passed in 26 s at `b6490014ee`, and the test has not changed since. The field is static markup and no commit in between touches its markup or CSS directly, so the size or timing of the Settings frame is the first suspect | Alone; on timeout print the rectangle and computed display of the field and each of its parents, the size of the Settings frame, and take a picture. If that does not show the cause, bisect from `b6490014ee` |

Waiting for another decision:

| Test | Cause | Waits for |
|---|---|---|
| TestBoardPanelFullscreenBrowser | Probable product fault, traced in code only (`a32cb09ea2`): after a jump to a panel that is then removed, late growth above it moves the text until the first scroll | This is scroll code: (8684) in `261227-bug-conversation-text-jumps-when-older-page-lands-at-top`. Then log `dest`, the `resolveTarget` result and `held` in the frame after the removal, and give it its own ticket |
| TestShaderPackBrowser | Stale: the stage stops drawing while a dialog is open (`e1079b6f8c`); close Settings before `waitPack` at `:281` and `:285` | Art work is paused |
| TestWeatherBrowser | Probably a stale read: the displayed light eases since `1ea5a980dd`, and the test reads the sun direction at once | Art work is paused. Then log `sunDir` at once and again after the ease ends |

Added from Batch 2 (`261227-chore-browser-test-stale-expectations-batch-2`, merged `83f64b9304`) remaining reds under `(8635)`:

| Test | What is seen | Run that settles it |
|---|---|---|
| TestWhiteboardEffectsBrowser | Config 500s and lock 503s are fixed, but `:455` (`no browser console errors`) still fails on two `HTTP 409 /s/createdsession/fragment?frame=1[&anchor=navigation]&kind=...` replies when switching from `effectsession` (`live` kind) to `createdsession` (`board` kind) | Confirm whether the 409 kind-mismatch console errors on cross-kind fragment fetch are intentional behavior (requiring test adjustment) or an avoidable client request before settling a dedicated ticket |
| TestBoardSnapDeckP2Browser | Layout scheduler and dial steps pass after Batch 2; hits a later failure at `testdata/board-snap-deck-p2.browser.cjs:474` (`show() page switch hides .gal-pop` — popover stays `hidden=false`, `data-mode=page`, pointer on `gal-dot page active`) | Run alone logging `.gal-pop` state transitions during `show()` page switch to separate stale expectation from product regression |

## Outcome Ledger

### Verified Findings

Batch 2 (`261227-chore-browser-test-stale-expectations-batch-2`, merged `83f64b9304`):
- **21/26 target tests + sibling `TestTicketMapDockBrowser` repaired and PASS** with zero skips and zero production edits (`5a105ad8df` / `5def75a59d`).
- **`TestCommandShortcutAndMiniFrameBrowser`:** HTTP fixture gaps fixed (zero `>=400` responses); still stops at `command-shortcut.browser.cjs:487-488` (`settings search input slash`, hidden first search input).
- **`TestTopicRangeGapBrowser`:** 4 layout subtests and `F1`/`F2`/`F3`/`F5`/`FOLD` now PASS; only `regression-F9` fails at `topic-range-regressions.browser.cjs:159`.
- **`TestBoardTopicUnitsBrowser`:** Suspected product fault (visible stubs stay `data-wb-virtual` + `data-wb-stub` on document-scroll board even after real wheel scroll); split to `261227-bug-document-scroll-board-stubs-never-refill`.
- **`TestWhiteboardEffectsBrowser` & `TestBoardSnapDeckP2Browser`:** Fixture/scheduler gaps repaired; remaining failures (`:455` HTTP 409 fragment kind mismatch; `:474` `.gal-pop` hide on `show()` page switch) tracked above.

Settling run (`id:overfilluncleuntreatedcider`, 2026-12-26T23:44:02Z, logs under `scratch/chemoupstairsicypreachy/settling-2`, zero product/test edits):
- **Item 1 (`SelectionNote`) & Item 2 (`CaptureHeld`):** Confirmed product faults; split and promoted to `ready/` (`261227-bug-composer-text-lost-on-quick-reload`, `261227-bug-held-capture-draft-cannot-be-kept-from-another-window`).
- **Item 3 (`TestGalleryViewStateBrowser`):** Confirmed product fault (`cards-view-state.js` `viewSnapshot` skips non-`viewLive` off-page bodies after `bb14b71586` removed `viewLeavePage`). Split to `261227-bug-gallery-pinned-topic-loses-reading-position-on-session-switch`.
- **Item 4 (`TestFileCardThreeStateBrowser`):** Red is a stale test (opens `/w/...?frame=1` top-level; passes without `?frame=1`); behind it sits a harmless console error from `dashboard.js:16` calling hoisted `wsLayoutFlush` before `wsLayoutInstance` is assigned on top-level `?frame=1` redirect (`99400971f82` removed the `lpReads` guard).
- **Item 5 (`TestCompanionRigStudioMarkupBrowser`):** Stale test artifact (`failedUpload.catch(() => {})` reveals canvas readback hash shift between 1st and 2nd `getImageData` reads with 0 pixel diff; 2nd read as baseline passes).
- **Item 6 (`TestCenterNavigationBrowser`):** Stale test fixture (`center_navigation_browser_test.go:39` writes retired `{{15}}` instead of `<ws:wref q="15"/>`, retired in `5c86032ee5`).
- **Item 7 (`TestDashboardLatencyBrowser`):** Stale test (`d113374763` defers off-screen topic fill in `stream-hydrate.js`; waiting only for on-screen histories passes in 3.4 s).
- **Item 8 (`TestSessionSwapLoafBrowser`):** Still open, leaning stale (31 stubs all off-screen with `evicted: []`, `canAutoExpand: true`, `stubState: idle`; scroll-into-view fill not yet measured).
- **Item 9 (`TestCommandShortcutAndMiniFrameBrowser`):** Step `:488` is stale (`data-settings-search` is hidden under `[hidden]`); skipping `:488` let `:574` pass once with a 500 ms probe wait (timing fault not excluded), then `:653` failed on 503 `/api/locks` & `/cron` and 404 `/exec/changes` (fixture gaps).
- **Item 10 (`TestFileCardScrollBrowser`):** Confirmed product fault (`cards-scroll.js` `_scrollHidden` stays `true` on a docked preview card after `contentvisibilityautostatechange` `skipped=true` at boot, `6c0544b386`; Refresh restore failed 7/7). Split to `261227-bug-docked-preview-card-stays-scroll-hidden-after-boot`.

### Confirmed Decisions

None yet.
