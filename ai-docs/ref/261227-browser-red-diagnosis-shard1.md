# Browser test reds, shard 1/4: diagnosis (2026-12-27)

Evidence for the tickets that cite this file. Second batch of the browser lane: 204 tests,
166 pass, 2 skip, 36 red, each red twice when run alone on the Mac at a05b23ceec. Two
read-only diagnoses read the code at c52cfad9ed and the logs; nothing was rerun, so every
repair below is untested until its ticket verifies it. The first batch is in
`261227-browser-red-diagnosis-shard0.md`.

Note by the lead: Part A counts the missing exec chips as a possible product fault. Part B
found the likely cause later: c9b92e07ba (2026-12-13) limits the strip to jobs a user
started, and the tests use agent jobs. Part B is the newer reading.

## Part A: board, chat and files (18 tests)

### done: browser reds, batch 2 (shard 1/4, my 18 tests)

Code read at develop c52cfad9ed, logs from a05b23ceec. Read-only, nothing was run. Every cause below comes from code, history and logs. "Inferred" marks a step no log line shows.
Paths: W = agents-plugin-tool/internal/wsdashboard, T = W/testdata, A = W/assets, B = agents-plugin-tool/internal/wswhiteboard/assets.

#### Answer

- **No loss of user text or data is shown by any of the 18.**
- **Board content (your tests 1 and 2):** the logs show no wrong or missing content. TopicUnits: all 112 topics are on both pages with equal hashes. TopicRangeGap: rows, entries and counts are equal, only the label text differs. Not proved: that an evicted topic body fills when scrolled into view. These logs do not exercise that.
- **One probable product fault:** Escape does not restore a maximised panel while focus is inside its article (ArticleMath). It probably also explains the open second half of OverlayBrokerPaired.
- **Two possible product faults, UNCLEAR:** Escape in the mini chat does not close the command popup (CommandShortcut), and a preview card sometimes loses its reading position on Refresh (FileCardScroll).
- **One known fault:** exec chips missing (ExecHUDChangesOrdering), already in ready/261227-bug-exec-chips-missing-in-badge-strip.
- **Already repaired on develop:** FilesMkdir only. 4e2f3cc4f8 repairs none of these 18.

| # | Test | Class | Confidence |
|---|---|---|---|
| 1 | ArticleMathAndStickyHosts | PRODUCT FAULT, inferred | medium-high |
| 2 | CommandShortcutAndMiniFrame | UNCLEAR, possible fault, plus FIXTURE GAP | medium |
| 3 | FileCardScroll | UNCLEAR, possible fault, intermittent | medium |
| 4 | ExecHUDChangesOrdering | UNCLEAR, known ticket | high that it is the same symptom |
| 5 | BoardOverviewShortcut | UNCLEAR | low |
| 6 | BoardJSONMetrics | UNCLEAR, two different failures | low |
| 7 | ReentryProfile | UNCLEAR, leans stale | medium-high on the cause |
| 8 | BoardTopicUnits | STALE TEST | high |
| 9 | TopicRangeGap: 4 layout subtests | STALE TEST | high |
| 9 | TopicRangeGap: F2 | STALE TEST, inferred | medium-high |
| 9 | TopicRangeGap: F9 | UNCLEAR, no user effect seen | low |
| 10 | BoardPanelFullscreenIdentity | STALE TEST, inferred | medium-high |
| 11 | BoardTopicMaximize | FIXTURE GAP, inferred | medium-high |
| 12 | WhiteboardEffects | FIXTURE GAP | high |
| 13 | BoardSnapDeckP2 | STALE harness, inferred | medium-high |
| 14 | ConversationLiveCallGraft | STALE harness | high |
| 15 | OutboxBubbleHydratesUserCommandCard | STALE harness | high |
| 16 | MockupFrameMountUnmountReuseAndSearch | STALE harness | high |
| 17 | CompactMessengerSubagentToolRow | STALE fixture | high |
| 18 | FilesMkdir | STALE TEST, repaired | high |

#### Evidence: faults and unclear

##### 1. ArticleMathAndStickyHosts: PRODUCT FAULT, inferred
- **User sees:** maximise a panel, click inside its article, press Escape: the panel stays maximised and covers the chat. The panel's restore button (.d-min) is a separate code path.
- **Test:** T/article-math-hosts.browser.cjs clicks in the maximised article, presses Escape, then clicks a disclosure in the chat reply. The log says that click is blocked by the board's own iframe e1 and by its "Orbital article" heading. That fits a panel that is still maximised.
- **Code:** Escape restores only through a keydown on the host document (A/cards-sheet.js:365-370). A key pressed in the sandboxed article never reaches it. The frame does post wbDoc "escape" (B/doc-frame.js:669-673), but the host passes it only to the mini chat (A/dashboard-frames-nav.js:434-437), and that relay does nothing outside mini frames (A/dashboard-mini-frame-emitter.js, miniFrameRelayEscape).
- **History:** the relay came with ad61c3ecfa (2026-12-07) for the mini chat only. f8886c20fb says this test was blocked before its article assertions, so I found no record of this step passing after that. No regressing commit identified.
- **Repair:** in the "escape" branch, restore the maximised card first and otherwise relay to the mini chat. File: A/dashboard-frames-nav.js, plus a small call exposed by A/cards-sheet.js.
- **Settling run:** this test alone, logging `document.querySelector('[data-max]')` and the active element right after Escape.
- **Ticket:** todo/261227-research-browser-red-leftovers lists "Escape does not shrink the maximized panel" for OverlayBrokerPaired. Probably the same cause.

##### 2. CommandShortcutAndMiniFrame: UNCLEAR, possible PRODUCT FAULT
- **If real, user sees:** Escape inside the mini chat does not close the command popup after an image viewer was opened and closed.
- **Test:** the run stops at T/command-shortcut-mini.browser.cjs:574, after the first Escape closed the image and the second did not close the popup. Nine PASS lines come before it.
- **Code:** the relay stays silent if any dialog, aria-modal or .wbv in the mini frame counts as open (A/dashboard-mini-frame-emitter.js, miniFrameHasLocalOverlay), or if another handler already took the key (miniFrameOnEscape). The log does not show which.
- **Not the same line as #1:** here the focus is in the mini page itself, not in a sandboxed article.
- **Behind it, FIXTURE GAP:** 503 /api/locks, 503 /s/<id>/cron and 404 /s/<id>/exec/changes. The final no-errors assertion (T/command-shortcut.browser.cjs:653) would probably fail on them next. 4e2f3cc4f8 does not touch this test.
- **Settling run:** this test alone, logging at :573 the active element, the elements miniFrameHasLocalOverlay matches, and defaultPrevented.

##### 3. FileCardScroll: UNCLEAR, possible PRODUCT FAULT, intermittent
- **If real, user sees:** pressing Refresh on a preview card jumps away from the reading position and does not come back.
- **Test:** T/file-card-scroll.browser.cjs:111 waits 30 s for the old position after a Refresh click. Run 1 failed on p2 (diff) after p0 and p1 passed. Run 2 failed on p1 (markdown) after p0 passed. So it is a race, not one file type.
- **Code:** Refresh saves the position (A/preview.js:421-422), the fill resets it (:209-220), and A/cards-scroll.js scrollPlan/scrollApply puts it back. A restore is dropped if the view counts new input or if the content is not tall enough yet. Which one happens is not in the log.
- **Caveat:** the script clicks right after it scrolls, faster than a person would.
- **Since a05b23ceec:** 635a773289 and eccf918419 changed preview refresh. Neither says it fixes this.
- **Settling run:** this test 5 times on develop, printing scrollTop, scrollHeight, _previewScroll, _viewInput and _scrollFillReset on timeout.

##### 4. ExecHUDChangesOrdering: same symptom as ExecHUDReview / ExecHUDChangesBadges
- T/exec-hud-changes.browser.cjs:118 via :360 finds no chip exec_a. Just before, the popup listed all 4 jobs in the right order, so the data arrives and only the chip strip is missing.
- Add this test to ready/261227-bug-exec-chips-missing-in-badge-strip. The popup detail helps there: it points at the strip's drawing, not the routes.

##### 5. BoardOverviewShortcut: UNCLEAR
- The whole ko pass succeeds. The en pass fails at its first Ctrl+Q (T/overview-shortcut.browser.cjs:59-60): Overview does not open. Same in both runs.
- Possible causes: the key arrives before the warm-loaded page is ready, or A/overview.js:183 enter() refuses because a card is maximised. Neither is shown.
- **Settling run:** swap the order to ['en','ko']. If ko then fails, it is the second page load, not the language. Also log the active element and WsOverview.active() after the key.

##### 6. BoardJSONMetrics: UNCLEAR
- Run 1: legacy transport times out at T/board-json-metrics.browser.cjs:178 after 386 s. Run 2: JSON transport fails :190, "unchanged virtual topics stay collapsed".
- :190 wants every topic that was collapsed at the start to stay collapsed. Background filling can expand one by design, so timing is a likely cause of run 2. Not shown.
- **Settling run:** alone on an idle host, logging which topic lost data-wb-virtual and the caller of virtualHydrate.

##### 7. ReentryProfile: UNCLEAR, leans stale
- T/reentry-profile.browser.cjs:275: 600 rows, want 596. Rows are extra, not missing. The duplicate check (:276) was not reached.
- The numbers fit exactly. In the "gapped" scenario, entries 246-249 come after the last finished turn. They hold 6 events with a call id. expectedAuditRows (:291-303) counts only the 2 under the tools row 248. Counting the other 4 gives 600. So events with a call id on non-tool rows now show at once instead of waiting for a turn.
- The fixture gives call ids to rows that have no tool call (:44), which may never happen in real data.
- I could not name the commit, so I do not call it stale. Best candidates: c510df7482, 0fa00a7287, b8d0578d08 (all 2026-12-13, after the test's last change 2eb7ac80ae).
- **Settling run:** list the 4 extra data-au-row-key values, and check the owner rule in c510df7482.
- **Repair if intended:** drop the `i % 6 !== 2` condition at :299.

#### Evidence: stale tests and fixture gaps

##### 8. BoardTopicUnits: STALE TEST
- T/board-units.browser.cjs:68 compares text of all topics on both pages. Only the set of topics with a loaded body differs, and it changes from run to run.
- Bodies out of view are now reduced to a header and fetched on demand: cc368d61da (2026-12-10), A/dashboard-board-stub.js:105, A/dashboard-board-virtual.js:305,343-348. Test last changed 2026-12-05 (ad40a96b27).
- **Repair:** compare key and hash for all topics, and text only after scrolling each one into view. That would also prove the fill.

##### 9. TopicRangeGap
- **4 layout subtests, STALE TEST:** T/topic-range.browser.cjs:245 compares labels: "25 events · 3 w ago" against "09:01–09:25". The client writes relative times on purpose (B/stream-range-read.js:448-466; 883c06f409, b1a2c59093). The exact time is in the hover title. Repair: compare the data-from-at / data-to-at values instead of the label.
- **F2, STALE TEST, inferred:** T/topic-range-regressions.browser.cjs:88 expects collapse to detach the history block. The test has just clicked a button inside it, so focus is there, and collapse keeps a block that holds focus (A/dashboard-board-virtual.js:309, :59-66). Repair: blur before the collapse. Then sameGap will probably fail next: bodies are now stored as HTML and rebuilt (`segments`, c35767713a), so node identity is gone. Check the row key instead.
- **F9, UNCLEAR:** at :156 the point 0.25 px inside the gap's edge hits a button, not the 1 px border (B/page-stream.css:85,113-127). I found no commit that explains it; d6cbbb6ed5 is a candidate. No user effect seen: the button loads the same rows. Settling run: log the gap and button rectangles.
- 684dc15936 already recorded the label and F2 failures as older than itself.

##### 10. BoardPanelFullscreenIdentity: STALE TEST, inferred
- T/board-panel-fullscreen-identity.browser.cjs:99 looks for the same row object inside a gap template after the topic left the view.
- Collapse now turns the topic body into HTML and drops the old nodes (A/dashboard-board-virtual.js:305-352, `segments`, c35767713a, 2026-12-13). The row's HTML is kept, so the row is not lost.
- **Repair:** scroll back, then assert that the row with the same data-row is there.

##### 11. BoardTopicMaximize: FIXTURE GAP, inferred. Not an overlap fault as far as I can see
- T/board-topic-maximize.browser.cjs:123: layout height 732, real height 2268.
- 2268 is the test's 2200 px spacer plus a 68 px header: the topic had no body. The board keeps the last real height for such a header-only topic on purpose (A/dashboard-board-gesture.js:39-40; min-height set in virtualHoldHeight).
- The fixture cannot refill a body: every unknown path, so also /s/wbmax/board/topics, answers `{}` (W/board_topic_maximize_browser_test.go, serveFrameAsset).
- **Repair:** serve /board/topics in the fixture and wait for the body before adding the spacer.
- **Check in that run:** if 732 against 2268 stays with a loaded body, it is a real overlap fault.

##### 12. WhiteboardEffects: FIXTURE GAP
- Same cause as WhiteboardReply and OverlayBroker (Config 500, locks 503). Nothing else is visible in the log behind them.
- **Not covered by 4e2f3cc4f8:** its one line in whiteboard_effects_browser_test.go is at :541, inside TestWhiteboardReplyBrowser. TestWhiteboardEffectsBrowser starts at :81.
- **Repair:** the same Config line plus a lock service in that fixture.

##### 13-17. Harness and fixture repairs
- **13 BoardSnapDeckP2:** T/board-snap-deck-p2.browser.cjs:149 loads gallery.js without the scheduler; A/dashboard-board-gesture.js uses window.wsLayoutScheduler unguarded. 0731b1f9d3 added the prefix to p1-fixes, 0512, p3 and p4, not p2. Repair: same one-line prefix. The script error itself is not in the log.
- **14 ConversationLiveCallGraft:** ReferenceError entriesBox. T/conv-live-call-graft.browser.cjs:29-33 extracts from `function entryKeys(box)`; entriesBox is just above it (A/dashboard-conversation.js:7). Repair: start the extract at entriesBox or inject it. I did not pin the commit that made the extract need it.
- **15 OutboxBubble:** outboxText missing from the extract list, W/user_command_view_browser_test.go:16-23; defined at A/dashboard-composer-delivery.js:167, last changed by a49802ea4f. Repair: add it.
- **16 MockupFrame:** same cause as BoardKeepsUnchangedEntryFrames (frameUnband, 684dc15936). Repair: add frameUnband to the list at W/mockup_frames_test.go:22.
- **17 CompactMessengerSubagentToolRow:** fixture puts .agisland directly in .dgrid (T/compact-messenger-subagent-toolrow.browser.cjs:44); the rule needs .convo-shell between them (A/dashboard-compact.css:402, 83b9825c11). Repair: wrap #agisland and #convo in .convo-shell.

##### 18. FilesMkdir: repaired on develop
- a3c83926e1 rewrote exactly the failing wait (T/files-mkdir.browser.cjs:110). The product shows the daemon's error text first on purpose (c8921698b7). Its commit reports 2/2 passes on wsl-build.

#### Proposed grouping, most harmful first

1. **New bug:** Escape inside a maximised article does not restore it. Tests: ArticleMath, probably OverlayBrokerPaired second half.
2. **Existing exec-chips bug:** add ExecHUDChangesOrdering.
3. **todo/261227-research-browser-red-leftovers:** add CommandShortcut :574, FileCardScroll, BoardOverviewShortcut, BoardJSONMetrics, ReentryProfile, TopicRangeGap F9. Settle the first two first; each becomes a bug of its own if confirmed.
4. **ready/261227-chore-browser-test-stale-expectations-and-fixtures:** add 8, 9 (labels, F2), 10-17, and the locks/cron/exec-changes fixture for CommandShortcut. I read this ticket's title only, so check its scope.

#### Gaps

- No open ticket was found for the Escape fault beyond the leftovers entry. I searched ticket text by keyword, not every ticket.
- A repaired harness may show further failures behind the first one (13-17).

## Part B: shell, settings and companion (18 tests)

### Batch 2 (shard 1/4): 18 browser reds, read-only diagnosis

#### Answer
- No PRODUCT FAULT is shown, and I found no case where a user loses or cannot see text or data.
- Totals: 8 STALE TEST, 7 FIXTURE GAP, 3 UNCLEAR.
- Nothing landed in a05b23ceec..c52cfad9ed repairs any of them: no commit in that range touches the 18 tests' own files, and I found no product change there that would turn them green. 4e2f3cc4f8 (essay-steep-rhyme) touches none of them either.
- LoginGate: your lane worker's reading is confirmed.
- Ready ticket 261227-bug-exec-chips-missing-in-badge-strip very likely describes a stale test (see row 1 and my earlier mail).
- Nothing was run. Every repair is a proposal, and later steps of each script may hide more failures.

Paths are under agents-plugin-tool/internal/wsdashboard; td/ = testdata/.

#### UNCLEAR (the only places a fault could still hide)

**TestEphemeralAuditBrowser** - leans stale, medium-low
- Test: td/ephemeral-audit.browser.cjs:282 wants the trigger's right edge within 260 px of the window edge. The order check just above it (usage < ephemeral < holders) passes.
- Product: assets/dashboard.tmpl:178 puts #locks-trigger between ephemeral and holders (a7ccb666c1, 2026-12-07). It later got CPU/memory readouts (bd4b9c7df7) and local/remote chips (f0d03b8c54), both 2026-12-09. The 260 px limit is from 8c6facc67a, 2026-12-01.
- Not shown: the real distance. By my estimate it passes 260 px only if the readout is visible.
- Settling run: log vw - tb.right and the widths of #locks-trigger, .lk-tele and #holders-trigger.
- Repair if confirmed: check the trigger against its neighbours, not a pixel limit.
- Ticket: listed in todo/261227-research-browser-red-leftovers.

**TestCompanionSourcesBrowser** - leans stale, medium
- Test: td/companion-sources.browser.cjs:50-52 records every POST under /api/companion/packs/; :105 wants exactly 1 and gets 2.
- Product: the zip input posts validate once per change (assets/dashboard-settings-companion-sources.js:442-457). The companion state machine now also POSTs /api/companion/packs/{id}/state-machine/memory (frontend/src/lib/companion-state-machine/live-memory.ts:10,122,248; aea0a3988f, 2026-12-21), which the same filter would catch.
- Not shown: the URL of the second POST. If it is a second validate, that is a small product fault (double upload, nothing lost).
- Settling run: print importCalls.map(c => c.path) at :105.
- Repair if confirmed: record only /packs/validate and /packs/import.

**TestQuotaContinuationUIBrowser** - leans stale, medium
- Test: quota_continuation_browser_test.go, page.goto with waitUntil 'networkidle' times out after 30 s. No quota UI step is reached, so this red says nothing about the quota UI.
- Product: the chat hub holds an EventSource on /api/ext/chat/events (frontend/src/ext-chat/hub.ts:160; 0602ff70bc, 2026-12-22). An open event stream could keep the page from ever being network-idle.
- Not shown: that this is the open request. A fast retry loop would look the same and would be a real fault.
- Settling run: log requests that are unfinished, or repeat, after 5 s.
- Repair if confirmed: goto with 'load' plus the existing .clive wait; the page.reload in step 7 needs the same.

#### STALE TEST

**1. TestLocksTimelineBrowser** - high
- Test: td/locks-timeline.browser.cjs:815-826 waits for .xgroup .xchip .xq. The fixture job is execjob.OriginAgent (locks_timeline_browser_test.go, SetExecJobs). Both runs show group:null, chips:[].
- Product: frontend/src/exec-hud-model.ts:301-303 keeps only origin=user in the owner strip. Commit c9b92e07ba (2026-12-13) calls it a settled owner design; agent jobs live in the background popover.
- Repair: Origin: execjob.OriginUser in that fixture job.
- Same cause, by reading: TestExecHUDReviewBrowser (job default 'agent', td/exec-hud-review.browser.cjs:17) and TestExecHUDChangesBadgesBrowser (td/exec-hud-changes.browser.cjs:15-19).
- Ticket: listed in the leftovers research ticket as not diagnosed.

**2. TestLoginGateBrowser** - high, confirmed
- Test: td/login-gate.browser.cjs:334-338 deletes the secret file and wants 401 on the very next POST; it gets 400, so the request passed the guard and failed on its empty body.
- Product: access_secret_state.go:11 and :28-34 serve the secret from memory for 2 s (301517e9f0, 2026-12-08). access_secret_cache_test.go:111-156 pins that a deletion is seen only after the window. The commit body names the bounded delay as intended.
- For a user: after deleting the secret, old logins work for up to 2 s more.
- Repair: drive the daemon's secretNow from the fixture clock and advance it past 2 s after the deletion. The WebSocket-drop step just below deletes the secret too and needs the same.

**3. TestHUDOrgChartBrowser** - high
- Test: td/hud.browser.cjs:273 lists six states; the fixture itself sets Compacting on h5 (agent_popover_browser_test.go:289-290).
- Product: pageview_hud.go:440-441 returns 'compacting' (0672047ad4, 2026-12-13, "show active compression"). This is not 3c856dafb7, which changed the rail and header.
- Repair: add 'compacting' to the list.

**4. TestSettingsIAReorgBrowser** (both subtests) - high
- Test: td/settings-ia-reorg.browser.cjs:81 wants '17' in the Dashboard adapter tab; it is '18'. The 17 was set on 2026-12-23 (31d3a4e6f3).
- Product: 5eb093ba57 (2026-12-26) added the global setting harness_update_check_enabled and is in a05b23ceec. The HTTP Auth panel is not the cause: 7ae4daeccd landed later.
- Repair: 18, or better a count taken from the catalog.

**5. TestSettingsProductionBrowser** - high
- Test: td/settings-production.browser.cjs:25-26 wants 6 agy.* keys and gets 7.
- Product: 5650a081f5 (2026-12-15) declared agy.acp_multiplexer (wsconfig/scope.go:321).
- Repair: agy:7. The same loop then checks dashboard:31, which item 4 suggests is probably out of date too.

**6. TestAppearanceFontsBrowser** - high
- Test: td/appearance-fonts.browser.cjs:67 opens /settings and waits for the first .krow.
- Product: assets/dashboard-settings.js:78 now opens 'account' by default, not 'workflow' (5ebc88711c, 2026-12-10). The account section renders its own panel and has no .krow (assets/dashboard-settings-render.js:44-53).
- Repair: go to a section with rows (for example workflow) before the wait. No font check has run yet, so font behaviour is untested here.

**7. TestDashboardConfirmation** - high
- Test: confirmation_test.go parses each assets/*.js alone and accepts an unparseable fragment only if a parsed file contains it; it stops at dashboard-companion-stage-init.js.
- Product: c6d48ecd00 (2026-12-24) split the companion stage; the pieces parse only when joined (pages.go:347-349). Same class as TestFrontendCompanionSceneryLifecycleContracts.
- Side effect: it stops before the Node confirmation cases, so those do not run now.
- Repair: add the joined dashboard-companion.js to the parsed sources. asset_source_test.go:54 already resolves that name.
- Ticket: ready/261213 lists this test as a kept mixed test; I saw no repair for it there.

**8. TestFrontendLoafPhase1Contracts** - medium-high
- Test: frontend-loaf-phase1.test.js:452 wants 0 queued writes after wbPill.off(); it gets 2. The check that removed wrappers stay removed (:451) passes.
- Product: the pill.js source now includes pill-pager.js, which queues its own keyed scan and commit writes (../wswhiteboard/assets/pill-pager.js:291,405,422). It used to exit early without ResizeObserver/IntersectionObserver; 6e104fe143 (2026-12-26) removed that. 6afcc3a8ee fixed a different test for the same reason.
- Not a growing leak by reading: the pager is one per page, with fixed job keys.
- Repair: count only the pill's own writes, or load the pill files without the pager. To confirm, print the key of the two leftover writes.

#### FIXTURE GAP

**9. TestDaemonControlBrowser** - medium
- Failure: td/daemon-control.browser.cjs:492, no nodes with scope 'settings'. The console 500/503/404/400 lines are only logged.
- Cause: daemon_control_browser_test.go starts the daemon without Config, so /api/config/snapshot answers 500 and Settings cannot draw its rows. Same cause as TestGalleryGlobalPanelsBrowser.
- Not shown: the URLs, and why the DOM snapshot has no settings node at all. The test waits only for [data-settings-view], so it may also read too early.
- Repair: Config from workflowModeTestBackend, and wait for a rendered row before /ctrl/dom. If it still fails after that, treat it as a possible fault in the dashboard DOM tool.

**10. TestBundleBadgeSurfacesBrowser** - high
- bundle_badge_surfaces_browser_test.go:142: "holder association badgelead has no authoritative agent record". Same cause as TestSettingsGearScopeBrowser (beebb3add2).
- Repair: seedPostCutoverFloor (index_test.go:476).

**11-13. TestCompanionClipV2Browser, TestCompanionDirectorLayersPopBrowser, TestCompanionVrmLaptopVariantsBrowser** - high
- The only error is 503 on /api/locks?history=0. Same cause as TestCompanionVrmBadgeBrowser.
- Each fails in its final error check (td/companion-clip-v2.browser.cjs:289, td/companion-director.browser.cjs:68, td/companion-vrm-laptop-variants.browser.cjs:142), and all functional checks before it passed. Nothing else is behind it.
- Repair: bind the lock service in the shared fixture (bindGalleryShellServices, gallery_browser_test.go:190). LaptopVariants already binds alert history, so it needs only the lock part.

**14. TestTicketMapGraphBrowser** - high for this failure
- td/ticketmap-graph.browser.cjs:658: only /api/config/snapshot 500 (global twice, project once). startTicketMapBrowser (ticketmap_browser_test.go:49) sets no Config.
- Repair: Config from workflowModeTestBackend. This is the first of four theme/size runs; touch and performance runs follow and have not been reached.

**15. TestWactBrowser** - medium
- td/wact.browser.cjs:137 is the last check; every action step passed and pageErrors is empty. The remaining console errors are 500s and 503s without a URL. wact_browser_test.go sets no Config and binds no lock or alert service.
- Repair: Config plus the shell services, and log the URL of each failed response (decision 8637).

#### Proposed grouping
1. Correct ready/261227-bug-exec-chips-missing-in-badge-strip: try origin 'user' first; add TestLocksTimelineBrowser.
2. Extend ready/261227-chore-browser-test-stale-expectations-and-fixtures with items 2-15. If that is too much for one ticket, split the fixture items (9-15) from the stale ones.
3. Extend todo/261227-research-browser-red-leftovers with CompanionSources and QuotaContinuationUI, plus the settling runs above for all three UNCLEAR tests. One instrumented run each is enough.
No product-fault ticket is needed from this batch now.

#### Gaps
- I matched the second run's failure to the first for 14 tests. For EphemeralAudit, Wact, DashboardConfirmation and FrontendLoafPhase1 I read only the first log.
- Ticket coverage was checked by test name only.
