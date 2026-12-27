---
title: "TestCompanionVrmPhase3MotionBrowser fails on a 503 from /api/locks, with an intermittent laptop-hit mismatch"
related:
  261227-bug-small-visual-faults-from-browser-lane: found while repairing the hidden-tab roam abort; its Decision (8638) asks for this follow-up
---

# TestCompanionVrmPhase3MotionBrowser stays red after the hidden-tab fix

## Background

Observed on 2026-12-27 at `3d0069179d` (macOS, headless Chromium, `-tags browser`).

1. **503 console error (every run that reached it).** `GET /api/locks?history=0`
   answers 503 and the harness fails its `consoleErrors` assertion
   (`testdata/companion-vrm-phase3-motion.browser.cjs`, last assertion block).
   The same request answers 503 with the dashboard assets of `84d443a31c`, so it
   predates the fix. Likely cause, not verified: the page fixture does not bind a
   lock service.
2. **Laptop-hit rect mismatch (1 of 6 runs with the fix).** The natural
   roam->docked check read `before={x:50,y:873,w:177,h:59}` and
   `after={x:72,y:878,w:136,h:56}`. The other five runs passed it. Cause
   unknown; the `before` sample is the suspect. With the old assets `before` was
   0x0 because the roam had not been aborted, which the fix addresses.

## Phases

### Phase 1: Make the test pass reliably

Bind the fixture's lock service (or confirm another source of the 503), then
repeat the test enough times to decide whether the laptop-hit mismatch is a
test-timing fault or a product fault.
