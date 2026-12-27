---
title: "입력창에 글을 쓰고 바로 새로고침하면 마지막에 쓴 글이 사라지는 문제"
related:
  261227-bug-held-capture-draft-cannot-be-kept-from-another-window: the other draft fault measured in the same settling run; edits the same draft modules
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b9c974995927cb90
sage-review-completeness-reviewed: b9c974995927cb90
promoted: 2026-12-27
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
defined at `assets/dashboard-drafts.js:109-118`, acquired by `commitDraft` at
`assets/dashboard-drafts-commit.js:272`, writing via `draftCommitMirrorRegular` at `:287` ->
`assets/dashboard-drafts-commit-prep.js:60-63`), so the page is gone before the write happens.
What is at risk is everything typed since the last completed save, that is, since the last 400 ms
pause (`assets/dashboard-drafts-recovery.js:19-26`; inferred from code).
The mirror was moved behind the lock by `049ae24e2a`, and `5579d53eea` kept it there on purpose.

`assets/dashboard-composer-input.js:174` calls `saveDraft()` and then `location.reload()` without
waiting, so it has the same gap.

## Decisions

- (8708) Unload journal (refined by `(8714)` and `(8719)`). When the page may go away (`beforeunload`, `pagehide`, `visibilitychange`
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
- (8709) Capture exclusion (widened by `(8715)`). No entry is written while the editor holds a window capture, while `draftExitHeld` is set,
  or while a protected cancel is pending. Capture data and text that belongs to a capture draft
  never reach the journal.
- (8710) Load and merge rule (refined by `(8716)` and `(8717)`). On the next load, after recovery and before the boot save, the page reads the entries of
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
- (8711) No resurrection of sent, cleared or discarded text (refined by `(8718)`). Text that was sent, cleared or discarded must never come back. Comparing the base is not
  enough: for fresh text the base is empty, and after a send the saved draft is empty too. A page
  therefore removes its own entry synchronously on commit/clear as refined in `(8718)`, in
  `sendMessageNow` after the composer is cleared, and in `wsFinishSessionLeave` on discard. It also
  removes the entry when a save of the same content completes.
- (8712) An open memo popup is covered by the same journal, because `readDraft()` already folds a
  locked popup into the projection. If the measured memo case still fails with the journal in
  place, the folding is repaired in this ticket.
- (8713) Tier T0: a new browser storage key that older pages ignore. No daemon, wire or IndexedDB
  shape changes. Register it in `ai-docs/manuals/release-compatibility.md` (Row 56 lists browser
  storage keys; next free row is 122).
- (8714) [technical, auto-confirmed] **Write gates, unchanged-content skip, outbox guard, and
  in-flight base** (refines `(8708)`): write an unload-journal entry only when
  `draftStore && draftLoaded && !restoring && !draftDetached && !draftRecoveryAction`, no unacked
  outbox delivery awaits its first durable commit (`persistOutbox`, `assets/dashboard-composer-delivery.js:364`),
  and either (a) the current content — normalized ignoring `sel`, `stamp`, `open`, `tab`,
  `cancelReceipts`, and `captureTransfer` — differs from both the last committed content and the
  primary base, or (b) an in-flight write carries different normalized content (so clearing the
  editor while an earlier write is in flight still writes an empty entry and prevents the in-flight
  write from restoring cleared text). A genuine clear (empty content with a non-empty base) still
  writes an entry. Also record any in-flight same-page save projection as an accepted in-flight base
  so an earlier save landing after unload does not trigger a self-merge. On load, evaluate in this
  order (comparing normalized content): (1) saved draft equals entry content -> drop entry; (2)
  saved draft equals a recorded in-flight projection -> entry becomes the draft; (3) entry content
  equals its primary base -> drop entry; (4) saved draft equals its primary base -> entry becomes
  the draft; (5) otherwise -> merge.
  Rejected: writing entries while loading/detached/before outbox commit, writing unchanged content
  when no differing write is in flight, or dropping clause-(b) entries before checking recorded
  in-flight projections.
- (8715) [technical, auto-confirmed] **Full capture-state gate** (widens `(8709)`): write no journal
  entry if any of these holds: `draftInputSnapshot().desktop`, `draftCaptureProtected`,
  `draftCaptureRow`, `draftActiveAmbiguity`, `draftExitHeld`, `draftRecoveryAction`, a pending
  protected cancel, or `draftCaptureReadFailed && draftCaptureObserved`. Whenever gated, also remove
  this page's own older journal entry. When `draftCaptureReadFailed && draftCaptureObserved` on
  load, leave existing entries unapplied so Decision (35) case (c) is never violated.
  Rejected: gating only on `hasWindowCapture(readDraft())`, `draftExitHeld`, and pending protected
  cancel (misses retiring capture transfers, restored protected rows without an editor capture,
  post-Keep/Edit `draftCaptureRow`, and capture-bearing outbox deliveries).
- (8716) [technical, auto-confirmed] **Projection-to-`back` merge mapping and non-text fields**
  (refines `(8710)`): `restoreHeld` (`assets/dashboard-composer-restore.js:114-325`) accepts a
  send/cancel `back` payload, not a raw `readDraft()` projection. In the `(8710)` merge branch,
  convert the projection into the `back` shape built by `sendMessageNow`
  (`assets/dashboard-composer-send.js:469-478`): `text = serializeTextRefs(text, textRefs)`,
  `inline = { text, capsules, selections }`, `chips`/`closeRequests`/`voiceInput` unchanged,
  `noteEntries` from topic notes (`answers["t:<topic>"]`), `mentions` from `bmentions`, `picks`
  from `wpicks`, `consoles` from `wconsoles`, `images`/`nums` from `refs`, `command` from `cmd`,
  and `sentAt` set to the entry write time. For non-topic `answers` keys (keys other than
  `t:<topic>`, which have no slot in `restoreHeld`), apply keys absent from the current draft via
  `writeAnswers` (`assets/dashboard-layout-answers.js:350-405`) and append differing answer notes
  as text in the composer; leave `t:<topic>` exclusively to `noteEntries` so topic notes are never
  duplicated. Ignore `open`, `tab`, `sel`, and `@`-ranges; strip markers for un-ref'd images/files
  with the existing notice. If `restoreHeld` returns `false` (attachment limit), keep the entry. In
  the "entry becomes the draft" branch, restore alongside the active row's images and files so saved
  attachments are not dropped.
  Rejected: passing a raw `readDraft()` projection directly to `applyCancelRestores`/`restoreHeld`
  (silently drops capsules, selections, answers, bmentions, wpicks, wconsoles, refs, textRefs, and
  cmd) or routing `t:<topic>` through both `noteEntries` and `answers`.
- (8717) [technical, auto-confirmed] **Live-page skipping and single-consumption replay lock**
  (refines `(8710)`): hold a per-instance Web Lock while the page is active, release it in
  `pagehide` immediately after writing the journal entry (so a reload does not skip its own
  predecessor before the browser drops the old document's lock), and reacquire it on `pageshow`
  when `event.persisted` is true. On load, probe each entry's instance lock with `ifAvailable: true`
  and skip entries whose lock is held; when `navigator.locks` is unavailable, apply the entry and
  rely on `cancelReceipts` rather than skipping. Run claim, apply, commit, and removal under one
  per-row replay lock separate from `captureLock(row)` (so `saveDraft` does not deadlock, matching
  `flushCancelRestores` at `assets/dashboard-cancel-journal.js:180`), record the consumed entry ID
  in the draft's `cancelReceipts`, and remove the unload-journal key before `retireSavedCancels`
  (`assets/dashboard-cancel-journal.js:468-489`) can retire that receipt (or include the new key in
  `retireSavedCancels` cleanup) so a crash or failed removal never allows a second merge.
  Rejected: consuming entries without a liveness probe or replay lock, holding the lock past
  `pagehide` on reload, or retiring a receipt while its unload-journal key still exists.
- (8718) [technical, auto-confirmed] **Content-aware entry removal in `commitDraft` and shell save**
  (refines `(8711)`): at `commitDraft` entry, keep an own journal entry whose normalized content
  equals the content being committed and remove it only when that commit succeeds; remove or rewrite
  it synchronously at `commitDraft` entry only when the content differs. Keep the explicit
  synchronous removals after `sendMessageNow` clears the composer and in `wsFinishSessionLeave` on
  discard. Have the shell's `wsSaveSessionDraft` path (`assets/dashboard-shell-host.js:317,391`)
  preserve/write the journal entry rather than erasing it ahead of frame unload or removal.
  Rejected: unconditional removal at `commitDraft` entry (deletes the only copy during a queued
  follow-up save after `hidden` or via `wsSaveSessionDraft` at `dashboard-shell-host.js:391`).
- (8719) [technical, auto-confirmed] **Orphaned entry bound and write-failure diagnostic**
  (refines `(8708)`): cap orphaned unload-journal entries at 50 per origin (matching the 50-session
  draft LRU in `assets/rail-layout.js`) and prune entries older than 7 days (evicting oldest first
  when over the 50-entry cap) on write/load so sessions never reopened do not accumulate in
  `localStorage`. When a journal write fails (quota full or storage blocked), still fail open
  without breaking unload or normal save, and emit a diagnostic (`console.warn` / frontend log).
  Rejected: unbounded orphaned keys and silent catch blocks.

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
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261212-feat-desktop-status-camera (2026-12-13, Decisions): "Keep every unsent composer state that holds a Desktop-window capture complete in a separate, versioned IndexedDB database... before every regular commit, a new renderer reads the session's protected row." — bearing: constrains
- 049ae24e2a (2026-12-12, commit): "Early legacy mirroring was rejected because text-only canonical Desktop returns could leak before the protected transaction." — bearing: constrains
- 5579d53eea (2026-12-12, commit): "Decision 35 requires protected destination gating before every changed mirror or regular IDB write. Eager mirroring was rejected; compute ordinary richness only after gating and the mirror result" — bearing: constrains
- 261216-bug-electron-reload-will-prevent-unload-and-draft-guard (2026-12-26, Result): "dashboard-drafts-commit.js tracks draftCommittedContent / draftWriteContent and builds a synchronous draftInputSnapshot; exempt only an in-flight re-save of exactly that committed content." — bearing: constrains
- 261227-bug-reload-after-session-swap-spurious-leave-prompt (2026-12-27, Decisions): "Seed draftCommittedContent once at the end of startDraftRecovery (after the local-cancel block, dashboard-drafts-recovery.js:226-236) with the same content key the boot save will serialize." — bearing: constrains
- 5f26ad91f3 (2026-12-24, commit): "Keep five complete classic-JS fragments in loader order inside the existing dashboard.js IIFE; all five fragments are LF-only and below the size ceiling." — bearing: constrains
- eaa0b649d2 (2026-11-30, commit): "Hard-navigation fallback now waits for synchronous legacy draft persistence, while pagehide and beforeunload merge queued restores before the normal draft save." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-drafts-recovery.js, dashboard-drafts-commit.js, dashboard-drafts-commit-prep.js, dashboard-drafts-store.js, dashboard-drafts.js, dashboard-composer-send.js, dashboard-cancel-journal.js, plus checked callers and tests |
| scope.surface | internal | dashboard classic-JS draft modules and one additive localStorage key; no daemon HTTP/MCP API or IndexedDB schema changes |
| scope.new_public_symbol | no | none; draft helpers stay inside the dashboard.js IIFE |
| scope.new_type_contract | yes | new localStorage unload-journal key/payload schema (row, projection, base, page instance), registered in ai-docs/manuals/release-compatibility.md (Row 56 lists browser storage keys; next free row 122) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/draft-merge.test.cjs, draft-recovery.browser.cjs, selection-note.browser.cjs, capture-held.browser.cjs |
| complexity.reuse_points | confirmed | readDraft, commitDraft, saveDraft, draftInputSnapshot, WsRail.drafts, applyCancelRestores and restoreHeld in dashboard-cancel-journal.js and dashboard-composer-restore.js |
| complexity.side_effect_risk | high | writes browser localStorage unload journal and interacts with protected capture store, beforeunload leave guard, multi-window merges, and send/discard cleanup |
| risk.correctness | high | unload event order (beforeunload/pagehide/visibilitychange), bfcache, preventing resurrection of sent/cleared text, and merging against concurrent window or protected capture rows |
| risk.fit | high | must preserve Owner-confirmed Decision (35) capture isolation, five-fragment IIFE structure, and existing leave-guard/boot-save semantics |
| risk.test | moderate | browser unload/reload races (TestSelectionNoteBrowser, TestDashboardDraftRecoveryBrowser, TestCaptureHeldBrowser) plus Node VM tests and TestJSTestwaitRatchet |
| risk.security_or_contract | high | Decision (35) forbids leaking Desktop-window capture text into legacy-visible localStorage; T0 compatibility contract for new storage key |

## Phases

### Phase 1: Keep the text of a page that goes away

- Add the journal as in `(8708)`–`(8719)`: write gates, unchanged-content skip, outbox guard,
  in-flight base, orphan cap/age bound, and write-failure logging (`(8708)`, `(8714)`, `(8719)`);
  full capture-state gate (`(8709)`, `(8715)`); live-page skip, per-row replay lock, `cancelReceipts`
  dedup, and projection-to-`back` merge mapping with `writeAnswers` handling (`(8710)`, `(8716)`,
  `(8717)`); content-aware `commitDraft`/shell removal (`(8711)`, `(8718)`); and open memo popup
  folding check (`(8712)`). The listeners are at `assets/dashboard-drafts-recovery.js:439-443`; the
  boot save is at `:251`. Register the new `localStorage` key in
  `ai-docs/manuals/release-compatibility.md` (Row 56 lists browser storage keys; next free row is
  122, `(8713)`).
- Check these paths and name each in the Result: exec submit (`assets/dashboard-composer-exec.js:223`),
  pickers (`assets/dashboard-composer-pickers.js:260,270,279`), outbox persist and discard
  (`assets/dashboard-composer-delivery.js:320,364`), session swap
  (`assets/dashboard-session-swap.js:86,144`), the shell's `wsSaveSessionDraft`
  (`assets/dashboard-shell-host.js:317,391`: it must not erase an entry the frame has just written),
  and `assets/dashboard-composer-input.js:174`.
- State in the Result whether the composers that were not checked have the same gap: ext-chat mail
  composer, memo pad, tracker drafts, capture-note popup, item and panel notes, topic reply bar.
  Repair those that go through `readDraft()`; report the others.
- Tests, each red before the change where the fault exists today:
  - type, reload at once: the text is back (browser test);
  - edit an existing memo in the open popup, reload at once: the new comment is back;
  - type, cancel the leave prompt, send, reload: the composer is empty;
  - type, hide the page, show it, clear the composer, reload: the composer is empty;
  - empty draft, type, clear while the save is in flight, reload after that save lands: the composer
    is empty;
  - autosave, send, reload before delivery commit (`persistOutbox`): text survives as a draft or a
    delivery (not wiped by an empty entry);
  - two windows show the same saved draft, window B sends it, window A closes, reload: the composer
    is empty (unchanged entry does not bring back sent text);
  - another window saves a different draft in between: both texts and non-text fields (capsules,
    selections, board answers, refs/textRefs) are preserved through the `(8716)` mapping;
  - window A hides while staying alive with an entry, window B loads the same session: B skips A's
    live entry; two tabs reopening a dead page's entry apply it at most once;
  - a draft with a window capture — and removing the last window capture then reloading at once
    while the retiring transfer is in flight — writes no journal entry and preserves Decision (35)
    case (c);
  - a full `localStorage` does not break the unload or the normal save and logs a diagnostic.
- Verification: `TestSelectionNoteBrowser` ten times alone with no failure on the lost text
  (`:199` reload text, `:235` post-switch restore, `:264-266` open-memo reload edit);
  `TestDashboardDraftRecoveryBrowser` and `TestCaptureHeldBrowser` show no new
  failure against the base; the draft Node tests pass (`node testdata/draft-merge.test.cjs`,
  `node testdata/draft-swap.test.cjs`, `node testdata/session-swap-gate.test.cjs`,
  `node testdata/session-swap-cancel-fallback.test.cjs` from `agents-plugin-tool/internal/wsdashboard`,
  or their Go wrappers); `TestJSTestwaitRatchet`,
  `TestCSSClassesDoNotCollideAcrossModules` and `TestScriptLineStartMetadata` pass on the final
  head.
- If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`,
  Phase 2; path not yet landed on `develop`) has landed before close, remove the
  `TestSelectionNoteBrowser` entry only when `:133` no longer fails either; otherwise point it to
  the ticket that owns `:133`.
