---
title: "입력창에 글을 쓰고 바로 새로고침하면 마지막에 쓴 글이 사라지는 문제"
related:
  261227-bug-held-capture-draft-cannot-be-kept-from-another-window: the other draft fault measured in the same settling run; edits the same draft modules
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
---

# Composer text typed just before a reload, close or navigation is lost

## Background

A user types in the dashboard composer and reloads, closes or leaves the page at once. The browser
asks whether to leave, the user confirms, and the newest text is gone after the page opens again.

Measured on 2026-12-27 at `92873159` (headless Chromium, `TestSelectionNoteBrowser`):

- Unchanged test, 10 runs: the typed text was missing after the reload in 6. With logging added, 9
  of 10. Saving and waiting for the save before each reload: 6 of 6 pass.
- At the failure the only stored draft is `localStorage` `ws.dashboard.draft.livesession` with the
  older content. The text is stored nowhere else.
- An existing selection memo edited in the open memo popup was lost in 3 of 3 runs, even when the
  leave prompt stayed open for 1.5 s. The old comment came back.
- Not measured: a headed browser, the desktop app, the in-app session switch.

Cause: `beforeunload` and `pagehide` call `saveDraft` -> `commitDraft`. That function writes even
the plain-text `localStorage` mirror inside `captureLock` (`navigator.locks`, asynchronous,
`assets/dashboard-drafts-commit.js:~270-290`, `dashboard-drafts-commit-prep.js:60`), so the page is
gone before the write happens. What is at risk is everything typed since the last completed save,
that is, since the last 400 ms pause (`dashboard-drafts-recovery.js:19-25`; inferred from code).
The mirror was moved behind the lock by `049ae24e2a`, and `5579d53eea` kept it there on purpose.

`assets/dashboard-composer-input.js:174` calls `saveDraft()` and then `location.reload()` without
waiting, so it has the same gap.

## Decisions

- (8708) Unload journal. When the page may go away (`beforeunload`, `pagehide`, `visibilitychange`
  to hidden), the page writes the current `readDraft()` projection synchronously to a new
  `localStorage` key, after the existing `saveDraft()` call. The entry holds the session row, the
  projection and its base (the saved draft this page last saw). One key per session row and page
  instance, so two windows on the same session do not overwrite each other. The normal save path
  stays as it is.
  Rejected: writing the legacy mirror synchronously, because a protected row created by another
  window cannot be ruled out synchronously, and Decision (35) requires that check before every
  regular commit.
  Rejected: waiting for the save in `beforeunload`, because a page cannot delay its unload for an
  asynchronous write.
- (8709) No entry is written while the editor holds a window capture, while `draftExitHeld` is set,
  or while a protected cancel is pending. Capture data and text that belongs to a capture draft
  never reach the journal.
- (8710) On the next load, after recovery and before the boot save, the page reads the entries of
  its session row and applies them only through the normal gated commit:
  - entry equals the saved draft: drop it;
  - saved draft still equals the entry's base: the entry becomes the draft;
  - anything else (another window saved in between, or a protected row exists): both texts end up
    in the composer through the existing cancel-restore merge (`dashboard-cancel-journal.js`,
    `applyCancelRestores` / `restoreHeld`), and the user deletes what is not needed.
  The entry is removed only after that commit has succeeded.
  Rejected: the held card with Keep and Discard, because it lives on a capture row and would move
  capture-free text into the protected store.
  Rejected: letting the newer text win silently.
- (8711) Text that was sent, cleared or discarded must never come back. Comparing the base is not
  enough: for fresh text the base is empty, and after a send the saved draft is empty too. A page
  therefore removes its own entry synchronously at the entry of `commitDraft`, again in
  `sendMessageNow` after the composer is cleared, and in `wsFinishSessionLeave` on discard. It also
  removes the entry when a save of the same content completes.
- (8712) An open memo popup is covered by the same journal, because `readDraft()` already folds a
  locked popup into the projection. If the measured memo case still fails with the journal in
  place, the folding is repaired in this ticket.
- (8713) Tier T0: a new browser storage key that older pages ignore. No daemon, wire or IndexedDB
  shape changes. Register it in `ai-docs/manuals/release-compatibility.md` if that manual lists
  browser storage keys.

## Constraints

- Decision (35) of `261212-feat-desktop-status-camera` (Owner-confirmed) stays unchanged: capture
  drafts live only in the separate database, the protected row is checked before every regular
  commit, and no version is silently overwritten.
- Images and files stay asynchronous and are not protected by this ticket. The leave prompt stays as
  it is.
- A failed journal write (storage full or blocked) must not break the unload or the normal save.
- The journal is written only at the three events above, never per keystroke.
- Do not change the assertions of `testdata/selection-note.browser.cjs`. Its failure at `:133`
  (`#quote-updated` never visible, 2 of about 30 runs) is a separate open question and not part of
  this ticket.
- Do not modify conversation or board scroll code (frozen by `(2038)=a`).
- Read `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`,
  `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md` and
  `ai-docs/manuals/release-compatibility.md` before editing.

## Phases

### Phase 1: Keep the text of a page that goes away

- Add the journal as in `(8708)` and `(8709)`, the load rule of `(8710)` and the removal rule of
  `(8711)`. The listeners are at `dashboard-drafts-recovery.js:439-443`; the boot save is at `:251`.
- Check these paths and name each in the Result: exec submit (`composer-exec.js:223`), pickers
  (`composer-pickers.js:260,270,279`), outbox persist and discard (`composer-delivery.js:320,364`),
  session swap (`dashboard-session-swap.js:86,144`), the shell's `wsSaveSessionDraft`
  (`shell-host.js:317,391`: it must not erase an entry the frame has just written), and
  `dashboard-composer-input.js:174`.
- State in the Result whether the composers that were not checked have the same gap: ext-chat mail
  composer, memo pad, tracker drafts, capture-note popup, item and panel notes, topic reply bar.
  Repair those that go through `readDraft()`; report the others.
- Tests, each red before the change where the fault exists today:
  - type, reload at once: the text is back (browser test);
  - edit an existing memo in the open popup, reload at once: the new comment is back;
  - type, cancel the leave prompt, send, reload: the composer is empty;
  - type, hide the page, show it, clear the composer, reload: the composer is empty;
  - another window saves a different draft in between: both texts are present;
  - a draft with a window capture writes no journal entry;
  - a full `localStorage` does not break the unload or the normal save.
- Verification: `TestSelectionNoteBrowser` ten times alone with no failure on the lost text
  (`:199`, `:235`); `TestDashboardDraftRecoveryBrowser` and `TestCaptureHeldBrowser` show no new
  failure against the base; the draft Node tests pass; `TestJSTestwaitRatchet`,
  `TestCSSClassesDoNotCollideAcrossModules` and `TestScriptLineStartMetadata` pass on the final
  head.
- If the browser lane's allow-list has landed before close, remove the `TestSelectionNoteBrowser`
  entry only when `:133` no longer fails either; otherwise point it to the ticket that owns `:133`.
