---
title: "칩으로 닫힌 토픽의 글로 이동하면 곧바로 이전 토픽으로 되돌아감"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed this red; its allow-list needs this stem until the fix lands
---

# A chip into a later closed page snaps back to the old topic

## Background

A click on a reply chip that points into a closed topic beyond the first page of
closed topics flashes the target, and then the board is on the old topic again.
The target is not shown.

`TestBoardClosedPageChipBrowser` fails on both hosts because of this
(`testdata/board-closed-chip.browser.cjs:63` sees the flash, `:74` never sees the
panel). In the logged state the anchor key is the source topic, `#e1` is absent and
the destination is virtualized outside the window.

History, from a read-only diagnosis (`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`,
Part A): `1031293793` fixed this same eviction and added the test, `d344e3965f`
records it passing, and `684dc15936` records it failing already at `4b9a6e11d5`. The
commit that broke it is not known.

## Decisions

- (8628) Find the breaking commit first, by a bisect of `d344e3965f..4b9a6e11d5` with
  this one test, and repair the cause it shows.
  Rejected: a direct change in the frame navigation from the symptom alone, because the
  same eviction was fixed once before and came back.

## Constraints

- The test keeps its expectation: after the click the target topic is selected and the
  target entry is visible.
- Selecting an open topic, and a chip into the first closed page, behave as before.

## Phases

### Phase 1: Keep the destination selected until the closed page has settled

Likely places: `assets/dashboard-frames-nav.js` (reveal does not select when
`loadTarget` already navigated) and `assets/dashboard-conv-closed.js` (settle after a
page commit), both under `agents-plugin-tool/internal/wsdashboard/`.

Verification:

- `TestBoardClosedPageChipBrowser` passes five times in a row on the fix and fails on
  the base.
- The other closed-topic and chip navigation browser tests pass.
- The Result names the breaking commit.
