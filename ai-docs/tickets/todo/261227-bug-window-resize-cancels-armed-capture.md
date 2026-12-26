---
title: "창 크기를 바꾸면 준비 중이던 창 캡처가 '세션이 바뀌었다'며 취소되는 문제"
related:
  261226-bug-footer-left-right-overlap-narrow-breakpoints: found during its browser tests; its fit test holds back the repeated ready messages
---

# A window resize cancels an armed window capture

## Background

Every resize of the window cancels an armed window capture with the toast
"Window capture cancelled: the session changed", although the session did not
change. Confirmed by the call stack at `camera.cancel` in the browser tests of
the related ticket.

Cause (paths under `agents-plugin-tool/internal/wsdashboard/assets/`):

- On resize the shell sends `sync` to the session frame
  (`dashboard-scenery-shell.js:176`).
- The frame answers with `ready` again (`dashboard-shell-bridge.js:477`).
- The shell treats every `ready` as a new document and calls `shCamBump`
  (`dashboard-shell-shortcuts.js:326`), which cancels the capture.

From reading only: an open capture review probably closes the same way.

## Constraints

- A real document change (reload of the frame, session swap, crash recovery)
  must still cancel an armed capture and close an open review, with today's
  message.
- Shell and frame come from the same build in one page load, but a frame that was
  loaded before a daemon swap can answer a newer shell. A `ready` without the new
  marker must behave as today (T0).
- Other consumers of `ready` in the shell keep their behavior.

## Open Decision Queue

Last ID: (8573)

- (8572) [open] [technical] Tell a repeated `ready` of the same document from the
  first `ready` of a new one by a per-document identity in the message, over
  answering `sync` with a different message type - every other consumer of
  `ready` keeps working, and only the capture check has to compare.
- (8573) [open] [technical] Fix it in the shell-frame handshake, over delaying or
  filtering resize events - the same false cancel would come back with any other
  sender of `sync`.

## Phases

### Phase 1: Cancel a capture only when the document really changed

Acceptance:

- Arming a window capture and then resizing the window, once and repeatedly,
  keeps the capture armed; the capture taken afterwards is of the right window
  and size.
- An open capture review survives a resize. Check first whether it closes today;
  if it does not, record that and keep the test.
- A frame reload, a session swap and a frame that never sends the identity cancel
  as today.

Verification: unit tests of the handshake for same document, new document and
missing identity; one headless browser test with a resize while armed and while a
review is open. When the related ticket has landed, remove its hold-back of the
repeated `ready` messages from the fit test and check that the test still passes.
