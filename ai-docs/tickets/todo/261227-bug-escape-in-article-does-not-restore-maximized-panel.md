---
title: "최대화한 패널 안의 글을 누른 뒤 Esc를 눌러도 패널이 줄어들지 않음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed this red; its allow-list needs this stem until the fix lands
  261227-research-browser-red-leftovers: lists the same symptom for the second half of TestOverlayBrokerPairedBrowser
---

# Escape inside an article does not restore a maximized panel

## Background

Maximize a whiteboard panel, click inside its article and press Escape: the panel stays
maximized and covers the chat. The restore button in the panel head still works.

An article runs in a sandboxed frame, so the host page never sees the key press. The host
restores a maximized card only from its own `keydown` listener (`cards-sheet.js:365-370`).
The frame does report an unhandled Escape (`doc-frame.js`, message `wbDoc: "escape"`), but
the host passes that message only to the mini chat (`dashboard-frames-nav.js`, the
`"escape"` branch), and the mini chat relay does nothing on a normal page.

This comes from reading the code and from the log of `TestArticleMathAndStickyHostsBrowser`,
where the next click in the chat is blocked by the board's own article. No run has confirmed
it. Evidence: `ai-docs/ref/261227-browser-red-diagnosis-shard1.md`, Part A item 1.

## Decisions

Technical item settled by the lead under the Owner's standing low-risk autonomy.

- (8653) When the host receives the frame's Escape message and the frame belongs to the
  card that is maximized now, it restores that card. In every other case the message goes
  to the mini chat as before.
  Rejected: replaying an Escape key press on the host page, because other Escape actions
  would then also start from inside an article.

## Constraints

- The existing checks on the message stay: user activation, page visible, frame visible.
- One Escape does one thing. If the article handles the key itself (its own dialog, a
  fullscreen diagram, a paused animation), no message is sent today; keep that.
- Inside the mini chat, a maximized panel is restored first; the next Escape goes on to the
  mini chat as today.
- The message already exists, so no cross-version surface changes (T0).

## Phases

### Phase 1: Restore the maximized card on the frame's Escape

- First confirm the cause: run `TestArticleMathAndStickyHostsBrowser` alone and log the
  maximized element and the focused element right after Escape. If the panel is not
  maximized at that point, stop and report; the cause is then another one.
- Apply (8653) with a small call that `cards-sheet.js` offers, not by reaching into its
  state.
- Check whether the second half of `TestOverlayBrokerPairedBrowser` has the same cause. If
  so, it must pass too, and its row in `261227-research-browser-red-leftovers` is settled.

Verification:

- `TestArticleMathAndStickyHostsBrowser` passes unchanged.
- A browser test covers: Escape in the article of the maximized panel restores it; Escape in
  another article does not; an article that uses the key itself keeps the panel maximized;
  in the mini chat the first Escape restores the panel and the next one reaches the chat.
- `TestBoardJSONGoldenParity` and `TestCSSClassesDoNotCollideAcrossModules` pass.
- If the browser lane's allow-list names a repaired test, remove its entry.
