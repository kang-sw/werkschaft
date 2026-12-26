---
title: "좁은 화면(600px 이하)에서 푸터 알림이 사용량 버튼과 잠금 표시를 가리는 문제"
related:
  261226-bug-footer-left-right-overlap-narrow-breakpoints: prerequisite (running; fixes the left and right groups and pins the alert grid unchanged)
---

# The footer alert covers the usage button at 600 px and below

## Background

At a window width of 600 px and below, a visible footer alert (`#talert`) covers
the plan-usage button and the start of the locks capsule. While the alert shows,
the button can be neither read nor clicked.

Measured with headless Chromium at `86d74e5a4d`, identical in `en` and `pt-BR`,
in CSS pixels from the left:

| Width | Left group ends | Alert | Right cell | Usage button | Locks capsule |
|---|---|---|---|---|---|
| 600 | 145.5 | 185.28-449.28 | 489.08-592 | 344.52-368.52 | 374.52-592 |
| 560 | 145.5 | 194.09-440.48 | 489.08-552 | 304.52-328.52 | 334.52-552 |

Cause: the symmetric alert grid in `dashboard-ide-shell.css`
(`@media (max-width: 600px)`) keeps the alert centered and gives the right cell
less than the width of its content.

Two small defects of the same button, found in the quota footer review:

- Its `aria-label` in `dashboard.tmpl` (about line 244) is a fixed text and hides
  the usage levels from a screen reader.
- The 9 px "5h" and "wk" tags have a contrast of 4.46:1 in the light theme and
  3.96:1 on hover, below 4.5:1.

## Constraints

- Lands after the related ticket; its label stages and overflow rules stay as
  they are.
- Above 600 px nothing changes.
- (8506)=a stays: the percentage colors and the forecast marks are untouched.
- Dashboard styling follows `ai-docs/manuals/dashboard-style.md`: tokens only, no
  new raw colors.
- All locale tables get the new accessible text.

## Open Decision Queue

Last ID: (8576)

- (8574) [open] [technical] At 600 px and below the right cell keeps the width of
  its content, and the alert takes the space that is left and shortens its text
  with an ellipsis, over keeping the alert exactly centered - a button the user
  cannot reach is worse than an alert that sits a little to the left.
- (8575) [open] [technical] The accessible name of the usage button states the
  provider and the levels that the button shows, over a second hidden live region
  - the levels change often and must not be announced on their own.
- (8576) [open] [technical] Raise the tag contrast with an existing text token,
  over enlarging the 9 px tag - the button width is part of the footer fit.

## Phases

### Phase 1: Keep the usage button reachable and readable

Acceptance:

- At 600, 560, 390 and 360 px, with a short and a long alert text, in `en`,
  `pt-BR`, `de` and `ko`: the alert overlaps neither the left group nor the usage
  button nor the locks capsule, and a click at the center of the button reaches
  the button.
- The full alert text stays available where it is today (tooltip or the alert's
  own target); check which one applies.
- The accessible name of the button contains the shown levels and follows them.
- The tags reach at least 4.5:1 in both themes, at rest and on hover.

Verification: extend the footer browser tests of the related ticket with the
alert visible, a contrast check, and unit tests for the accessible name.
