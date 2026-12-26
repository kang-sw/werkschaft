---
title: "입력창: 보내기 키를 조합키로 두면 Enter 한 번에 줄바꿈이 두 번 들어감"
---

# One Enter in the composer stores two newlines in modifier-send mode

## Background

When the dashboard is set to send with a modifier key plus Enter, a plain Enter inserts a line break. At the end of the text, one Enter stores two newlines: `abc` becomes `abc\n\n` instead of `abc\n`.

`TestSettingsAndEmptyRootBrowser` catches this in its composer assertion, `testdata/settings-root.browser.cjs:474` on branch `impl/develop/roman-clay-radio`. On develop the test stopped at an earlier footer case and never reached that line, so the bug stayed hidden. The footer worker reproduced it with real typing on `86d74e5a4d`; its branch changes no composer file.

The cause is not known yet. A likely one is that the composer reads the browser's own trailing line break as a second newline.

Paths are under `agents-plugin-tool/`.

## Constraints

- Blank lines that the user typed on purpose must survive, also at the end of the text.
- Behavior in plain-Enter-sends mode, pasted text, Korean input composition, and lists or code blocks in the composer must not change.
- The assertion in `settings-root.browser.cjs` stays strict.
- `261226-bug-footer-left-right-overlap-narrow-breakpoints` changes the same test file and lands first.

## Open Decision Queue

Last ID: (8606)

- (8605) [open] [technical] Fix the place where the newline is added or read twice over trimming trailing newlines when the message is sent or stored - trimming would delete blank lines the user typed and would leave the draft wrong.
- (8606) [open] [announced] No compatibility change: drafts and messages keep their format, and old drafts with an extra newline stay as they are.

## Phases

### Phase 1: Store one newline per Enter

Reproduce first with a headless browser test, find the cause, then fix it.

Acceptance:

- In modifier-send mode, one Enter at the end of `abc` stores `abc\n`; two Enters store `abc\n\n`; Enter in the middle of the text and in an empty composer each store one newline.
- The sent message and the restored draft match what was typed.
- `TestSettingsAndEmptyRootBrowser` passes, including the steps after the composer assertion.
