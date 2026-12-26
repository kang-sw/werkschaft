---
title: "대화 맨 위에서 이전 대화를 불러오면 글이 한 번 튀는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: repairs the mid-page case of the same test, which reports a move that the text does not make
  261227-research-browser-red-leftovers: the shard where the question came up
---

# At the top of the conversation, the text jumps when the older page lands

## Background

The conversation scroll code is frozen by the Owner decision (2038)=a until a real reproduction
exists. This ticket records one. It was measured on 2026-12-26 at `f5ade41063` in a headless
browser, three runs with identical numbers
(`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, section "Settling runs", run 1).

What a reader sees: scroll to the very top and wait. The older messages load above, and the text
on the screen moves up by 50.9 px (about two lines) one frame later. It does not move back.

| Case | Text before | Text after | Moves |
|---|---|---|---|
| At the top, older page ends on the same day | 69.9 px | 19 px | yes, 50.9 px |
| At the top, older page ends on another day | 69.9 px | 70 px | no |
| 56 px below the top, same day | 13.9 px | 13.8 px | no |

Cause, read from the code and consistent with the numbers: the oldest loaded message carries the
date line inside its own box (`a4f8cf6afe`, 2026-12-20). When an older page of the same day
lands, the date line moves to the new oldest message, so the box loses 51 px at its top. In the
middle of the page the code holds the text (`dashboard-conversation-dates.js:125-131`,
`dashboard-conversation-residency.js:213-223`). At `scrollTop` 0 the first message starts 17 px
below the edge of the pane, so after the landing a new message above it is taken as the fixed
point (`convoDateAnchor`, `dashboard-conversation-dates.js:132-141`). Not traced: which code
writes the last +51 px to `scrollTop`.

Not known: whether this is the jump that led to (2038). It is one real jump, not a proof that it
is the only one.

`TestConvOlderScrollBrowser` misses it: its at-top case passes, because it compares the box edge
and not the text.

## Open Decision Queue

Last ID: (8685)

- (8684) [open] [policy] May this one case be repaired although the scroll code is frozen by
  (2038)=a?
  - a: Repair only this case. The scroll code changes only where the fixed point is chosen at
    the top of the pane.
  - b: Keep the code frozen and record the case.
  - Recommendation: a. (2038)=a waits for a reproduction, this is one with exact numbers, and a
    test can hold the result.
- (8685) [open] [technical] When the pane stands at the top, take the first message that was
  visible before the landing as the fixed point and hold its text, over giving the date line a
  row of its own - the second changes the row structure that the folding, the search and the
  page cuts read.

## Constraints

- No change to the scroll code before (8684) is answered with a.
- The middle of the page keeps its behavior; it is correct today.

## Phases

### Phase 1: Hold the text at the top of the pane

- First make the at-top case of `TestConvOlderScrollBrowser` measure the text below
  `.conv-date-sep` and see it fail by about 51 px. Name the code that writes the last +51 px.
- Repair as in (8685).
- Verification: the text moves by at most 1 px in these cases: same day, other day, two pages in
  a row, a page that lands while the reader is still moving the wheel, and a phone-size pane.
  The mid-page case stays as it is.
