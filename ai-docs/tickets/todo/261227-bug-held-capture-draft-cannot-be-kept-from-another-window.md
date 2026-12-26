---
title: "다른 창에서 만든 글 첨부가 있으면 보류된 초안을 편집하거나 보관할 수 없는 문제"
related:
  261227-bug-composer-text-lost-on-quick-reload: the other draft fault measured in the same settling run; edits the same draft modules
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
---

# A held draft cannot be edited or kept when its text attachment belongs to another window

## Background

The held-draft card (camera/window capture recovery) offers Edit, Keep and Discard. When the held
version carries a text attachment that another window created, Edit and Keep fail and only Discard
works. The text and the bytes stay in the store, so nothing is lost, but the user cannot get the
draft back into the composer.

Cause, measured (settling run of 2026-12-27 at `92873159`, headless Chromium):
`assets/dashboard-drafts-store.js:288` checks the attachment bytes with
`draftFilesIncomplete(next.active.draft, next.active.textFiles, next.active.textMine && new Set(next.active.textMine))`.
`draftHasFile` (`:443-447`) then ignores every file whose id is not in the owner set. For a version
that belongs to another window `textMine` is `[]`, so a file whose bytes are present counts as
missing and the action ends with `Recovery attachment bytes unavailable`.

- At the failure: `lostTextFiles=[1]`, one text file with 27 bytes, `textMine=[]`, one image with
  94 bytes.
- Experiment: with the owner set left out of this one call, the whole `foreign=true` case of
  `TestCaptureHeldBrowser` passes, including the reload, both Keep actions and the removal.
- The image check one line above (`:287`) has no owner filter. The other two callers
  (`dashboard-drafts-commit.js:246`, `dashboard-drafts-commit-prep.js:167`) pass none either.
- No commit, ticket or test found so far gives a reason for the owner set. It arrived with
  `df30047e81` (2026-12-17), whose message does not mention it.

`testdata/capture-held.browser.cjs:284-330` already covers the case and is red because of it.

## Decisions

- (8705) The held-version check counts a text or binary attachment as present when its bytes are
  present, whoever owns it: `dashboard-drafts-store.js:288` passes no owner set. Installing the
  version gives foreign files fresh numbers through the existing `restoreDraft` path, the same way
  foreign images already behave. `draftFilesIncomplete` is a pure predicate, so nothing else is
  counted, moved or deleted.
  Rejected: adding the foreign ids to `textMine` before the check, because that claims ownership of
  a file another live window may still use.

## Constraints

- Storage rules of Decision (35) in `261212-feat-desktop-status-camera` stay as they are: no capture
  data in legacy-visible storage, no version silently overwritten.
- A version whose bytes are really missing must still be refused with the same error.
- Do not change the assertions of `testdata/capture-held.browser.cjs`.
- Tier T0: page script only, no stored shape changes.
- Read `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`,
  `ai-docs/manuals/live-ui-workflow.md` and `ai-docs/manuals/testing.md` before editing.

## Phases

### Phase 1: Count attachments by their bytes, not by their owner

- Before the edit, read `261215-feat-composer-binary-file-drop-and-local-path-attach` in full and
  confirm that it gives no reason for the owner set. If it does, stop and report.
- Drop the owner set at `dashboard-drafts-store.js:288` as in `(8705)`. If no caller passes `mine`
  to `draftFilesIncomplete` afterwards, remove the parameter there; `draftHasFile` keeps it while
  other callers need it.
- Add a Node test next to the existing held-version tests for: foreign text file with bytes is
  accepted; foreign binary file with bytes is accepted; a file without bytes is refused.
- Verification: `TestCaptureHeldBrowser` headless passes for both `foreign` values and does not
  skip; the draft Node tests pass; `TestJSTestwaitRatchet`, `TestCSSClassesDoNotCollideAcrossModules`
  and `TestScriptLineStartMetadata` pass on the final head.
- If the browser lane's allow-list has landed before close, remove the `TestCaptureHeldBrowser`
  entry.
