---
title: "세션 전환 직후 새로고침하면 입력한 글이 없어도 '페이지를 나가시겠습니까' 창이 뜨는 문제"
related:
  261216-bug-electron-reload-will-prevent-unload-and-draft-guard: prerequisite (landed; decided the present veto rule in (8142) and (8150))
---

# Spurious leave-page prompt on a reload right after a warm session swap

## Background

A tab reload right after a warm session swap can raise the browser's leave-page
prompt although the user typed nothing. Seen intermittently in Playwright runs
(swap to a peer, swap back, reload) and traced in the code at develop
`143896a585`. The trace is a reading of the code path; nobody has reproduced it
in an isolated test yet.

Trace (paths under `agents-plugin-tool/internal/wsdashboard/assets/`):

- The swap reset clears `draftInputKey`, `draftWrite` and
  `draftCommittedContent` (`dashboard-session-reset.js:23-25`,
  `dashboard-drafts-store.js:358-360`).
- Boot starts draft recovery without awaiting it (`dashboard-lifecycle.js:61`).
  Its last step calls `saveDraft` (`dashboard-drafts-recovery.js:241`), and
  `commitDraft` sets `draftUnsaved = true` (`dashboard-drafts-commit.js`, about
  line 251).
- With nothing stored, `restoreDraft` returns early, so no committed content is
  seeded. The in-flight exemption of the guard
  (`dashboard-drafts-recovery.js:431-437`) then compares with null and vetoes.
- For an empty composer that boot save writes nothing: it takes the row Web Lock
  and reads IndexedDB. Unloading during it loses nothing.
- A cold load has the same window. If the write fails or the lock hangs, the
  veto stays until a write succeeds.

## Constraints

- (8142)(b) and (8150) stay in force: unsaved new content whose write is in
  flight still vetoes. This ticket only covers "nothing stored and nothing
  typed", which is not new content.
- A composer the user cleared while stored text exists must still veto: without
  the write, the old text comes back.
- Do not exempt an empty editor in general, and do not weaken the held-exit,
  missing-blob, Chat/Mail, preview-edit or settings-proposal guards.
- No new storage field and no change to the stored draft shape (T0).
- Waits in tests are condition-based (`ai-docs/manuals/testing.md`).

## Open Decision Queue

Last ID: (8571)

- (8570) [open] [technical] Seed the committed content once at the end of draft
  recovery, only when recovery loaded nothing (no stored draft, no active or
  queued delivery, no outbox, no capture row or failed capture read, no pending
  cancel restore) and the current draft is empty, over exempting an empty editor
  inside the guard - the guard keeps its single rule, and typing changes the
  content key, so real text still vetoes.
- (8571) [open] [technical] Leave the second spurious case out: `open` and `tab`
  are part of the content key, so a view change since the last commit can veto
  too. Record it as a follow-up over widening this fix - it needs its own look at
  what the stored view state is worth.

## Phases

### Phase 1: No veto when nothing is stored and nothing was typed

Suggested shape: in `startDraftRecovery`, after the local-cancel block of the
loaded handler, take the current draft; when the conditions of (8570) hold, set
`draftCommittedContent` to the content key of that empty draft.

Acceptance:

- Fresh boot or warm swap with nothing stored and an untouched composer: the
  guard does not veto while the boot save is in flight, waiting on a lock, or
  after it failed.
- One typed character in that window vetoes.
- Clearing stored text vetoes until the clear is stored.
- Existing pins stay unchanged: `railscript_test.go` (draft leave guard tests),
  `testdata/draft-swap.test.cjs`, `testdata/draft-merge.test.cjs`,
  `testdata/draft-recovery.browser.cjs`.

Verification:

- Unit cases for the three states above.
- One browser test that fails before the fix every time, without a settle wait:
  swap to a peer, hold the boot save of the returned session at its Web Lock
  request, swap back, dispatch a cancelable `beforeunload` and check that it is
  not prevented, then release. Confirm the lock-request order first; it was not
  verified in the trace.
- A real tab reload variant with a prior click and a dialog listener, to confirm
  that this is the prompt that was seen.
