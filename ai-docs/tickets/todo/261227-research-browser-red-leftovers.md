---
title: "브라우저 테스트 실패 중 원인이 아직 불분명한 항목 조사"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem while they are open
  261227-chore-browser-test-stale-expectations-and-fixtures: removes the fixture noise first
  261227-chore-browser-test-stale-expectations-batch-2: the same for shard 1
  261227-chore-browser-test-stale-expectations-batch-3: the same for shard 2; also takes TestAuditRowsBoundBrowser, which is diagnosed now
  261227-bug-escape-in-article-does-not-restore-maximized-panel: probably settles the second half of TestOverlayBrokerPairedBrowser
---

# Browser reds with an open cause

## Question

For each red below: is the product wrong, and what does a user see? The evidence so far is in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`,
`ai-docs/ref/261227-browser-red-diagnosis-shard1.md` and
`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`. Each item names the one run that settles
it. A real product fault gets its own ticket.

## Open items

| Test | What is seen | Run that settles it |
|---|---|---|
| TestRailRowMetaBrowser | On the approval row at 200 px the harness badge passes the right edge of its link | Log the link edge, badge edge, chip width and tail width, and take a picture |
| TestSessionSwapBrowser | One more observed node after the first swap, then flat | List the observed targets before and after the first swap |
| TestOverlayBrokerPairedBrowser, second half | Escape does not shrink the maximized panel | Log the focused element and the panel state just before Escape |
| TestPreviewRegionBrowser/frame_embed_clip | The capture note never becomes visible after the frame's parent is clipped | Run it alone after the Config repair and dump the note's display and position |
| TestBoardScrollP1FixesBrowser | One layout read where the test wants none | Log a stack trace on that read |
| TestEphemeralAuditBrowser | The trigger is more than 260 px from the right end of the bottom bar; also red on `c091fb0982`. Leans stale: the locks readout came between them later | Log the distance and the widths of `#locks-trigger`, `.lk-tele` and `#holders-trigger` |
| TestUnifiedTitlebarBrowser | Red on `86d74e5a4d`; details not collected | Not diagnosed yet |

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

Shard 3 of the lane may add items.

## Outcome Ledger

### Verified Findings

None yet.

### Confirmed Decisions

None yet.
