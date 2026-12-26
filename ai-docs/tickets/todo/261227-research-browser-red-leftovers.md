---
title: "브라우저 테스트 실패 중 원인이 아직 불분명한 항목 조사"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem while they are open
  261227-chore-browser-test-stale-expectations-and-fixtures: removes the fixture noise first
---

# Browser reds with an open cause

## Question

For each red below: is the product wrong, and what does a user see? The evidence so far is in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`. Each item names the one run that settles
it. A real product fault gets its own ticket.

## Open items

| Test | What is seen | Run that settles it |
|---|---|---|
| TestRailRowMetaBrowser | On the approval row at 200 px the harness badge passes the right edge of its link | Log the link edge, badge edge, chip width and tail width, and take a picture |
| TestSessionSwapBrowser | One more observed node after the first swap, then flat | List the observed targets before and after the first swap |
| TestOverlayBrokerPairedBrowser, second half | Escape does not shrink the maximized panel | Log the focused element and the panel state just before Escape |
| TestPreviewRegionBrowser/frame_embed_clip | The capture note never becomes visible after the frame's parent is clipped | Run it alone after the Config repair and dump the note's display and position |
| TestBoardScrollP1FixesBrowser | One layout read where the test wants none | Log a stack trace on that read |
| TestAuditRowsBoundBrowser | 224 of 225 rows visible; also red on develop `c091fb0982` | Not diagnosed yet |
| TestEphemeralAuditBrowser | The trigger is not at the right end of the bottom bar; also red on `c091fb0982` | Not diagnosed yet |
| TestLocksTimelineBrowser, TestUnifiedTitlebarBrowser | Red on `86d74e5a4d`; details not collected | Not diagnosed yet |

Shards 1 to 3 of the lane may add items.

## Outcome Ledger

### Verified Findings

None yet.

### Confirmed Decisions

None yet.
