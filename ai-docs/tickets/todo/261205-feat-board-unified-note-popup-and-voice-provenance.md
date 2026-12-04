---
title: 통합 보드 메모 팝업(BoardPopupComposer) 및 음성 입력 출처 전파
---

# Unified Board Note Popup (`BoardPopupComposer`) and Voice-Input Provenance Propagation

## Background

Board interactions in the live dashboard and whiteboard currently split note-taking and text-selection commenting across two incompatible UI mechanisms and multiple inline DOM textareas:

1. **Inline board note textareas (`<textarea class="note">` / `<textarea class="tnote">`)** rendered directly inside topic headers and item rows (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:40,91-93,103,116,125,132`):
   - Topic note (`.tnote[data-topic]`, `page.tmpl:40`)
   - Open policy item note (`page.tmpl:91-93`)
   - Open announced/technical ack note (`page.tmpl:103`)
   - Open check item note & rejection reason (`page.tmpl:116`, auto-opened by `.no-toggle` in `form.js:55-66`)
   - Assumed check & settled/history assumed item correction notes (`page.tmpl:116,125,132`)
   - Inline notes bloat card heights when expanded, require `boardNotes()` / `readAnswers()` / `writeAnswers()` DOM preservation across SSE board swaps (`dashboard.js:767-839`, `dashboard-board-mount.js:410-466`), and lack a dedicated embedded mic affordance (only hidden Spacebar PTT via `WsInput.attach(..., { voice: true })` in `dashboard-composer-pickers.js:395-428`).
2. **Selection comment popup (`.wbmention[data-wbmention-pop]`)** (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:181-298`, `dashboard-composer-input.css:140-149`):
   - Builds a separate floating `textarea.wbmention-note` wrapped in `WsInput`, with different chrome, no embedded circular mic button, and aggressive blur/outside-mousedown dismissal (`focusout` at `:271-277`, `leaveMention` at `:386-390`) that can unexpectedly close active edits.
3. **Missing voice-input provenance for board notes and selection comments**:
   - The main conversation composer sets `voiceInput = true` on `WsVoiceInput` `onFinal` (`dashboard-voice.js:645-651`, `dashboard-composer.js:50-58`), persists `voiceInput` in drafts (`dashboard-drafts.js:184,583`), sends `body.voiceInput = true` (`dashboard-composer-delivery.js:209-210`), emits leading `<ws:voice-input .../>` inside `<ws:user>` (`wsinbox/user_message.go:11-28,75-78`, `wsdashboard/inbox_routes.go:124,771,889-890`), and renders `.vox-badge` in both optimistic held bubbles (`dashboard-composer-outbox-bubble.js:485`) and server-rendered bubbles (`pageview_inbox.go:1107-1108,1168`, `dashboard.tmpl:488`).
   - By contrast, `WsVoiceInput.attachField` (`dashboard-voice-field.js:52`) commits dictated text through `span.commitFinal(text)` without propagating any voice provenance flag to `WsComposer` or board note drafts. Dictating a board note or selection comment therefore drops `<ws:voice-input .../>` and `.vox-badge` on submission (especially when sent without main-composer dictation).

An interactive prototype implementing the unified 2-input architecture (Input #1: main conversation composer; Input #2: single active `BoardPopupComposer` floating dialog) is approved at `ai-docs/assets/mockups/261205/board-unified-note-popup/index.html` (with `styles.css`, `board-popup-composer.js`, and `app.js`).

## Decisions

- **Two-input session architecture:** Consolidate all board inline note editors (topic note `.tnote`, policy item note, ack note, open check note/rejection reason, assumed check/settled correction note) and the selection-comment `.wbmention` popup onto a single `BoardPopupComposer` class (one active popup instance per document, wrapping `WsInput` and the existing shared STT engine in `dashboard-voice.js` / `dashboard-voice-field.js` — never duplicating voice capture).
- **Embedded circular mic in popup well (`.bpc-scroll > .bpc-flow`):** Render a dimmed circular mic button inside the borderless recessed input well (`styles.css:1278-1387`, `board-popup-composer.js:51-60`), using `text-indent` (`27px` in mockup) on line 1 so text aligns optically with the circle center while wrapped lines flow beneath, Backspace cannot delete the mic button, and long notes scroll line 1 + mic together inside `.bpc-scroll`. Preserve `WsInput` capabilities (markdown highlighting, `@` file / `#` topic / `/` command popups, capsules, image paste, list continuation, Spacebar PTT, click-mic toggle).
- **Close vs. Delete button behavior (`(2350)=c` — Option C):** When the popup input is empty (`data-has-text="0"`), show only `×` (close, preserving pending draft). As soon as typed text, pasted images, or dictated speech is present (`data-has-text="1"`), smoothly fade in the trash/discard button next to `×`; clicking `×` closes while keeping the pending draft (surfaced as a compact `.bpc-pending-pill` under the trigger and synced to composer chips), whereas clicking trash clears the draft (and attachments/voice flag for that target) and closes.
- **Outside-click protection & keyboard lifecycle (`(2351)=a` / mockup behavior):** Clicking outside an open `BoardPopupComposer` (and outside trigger buttons/pending pills) does **not** dismiss or blur-commit the popup; instead it plays a subtle non-intrusive close-button highlight/nudge (`.is-nudge`, `board-popup-composer.js:161-173,271-279`). Clicking another board note trigger, mention trigger, or pending-note pill saves the current draft via `_finalizeBeforeSwitch()` and switches cleanly to the new target. Pressing `Escape` cancels/stops active voice recording first, and on second press (or when idle) closes while preserving the draft.
- **Voice-input provenance propagation:** Dictating into any board note or selection comment via `BoardPopupComposer` (whether by embedded mic click or Spacebar PTT) sets per-target voice provenance in the off-DOM draft store and marks the session draft's `voiceInput` provenance so submitted `<wb:answers>` / selection-comment user messages carry `body.voiceInput = true`, emit leading `<ws:voice-input .../>` via `wsinbox.Entry.Text()`, and display `.vox-badge` in optimistic held and server-rendered user bubbles. Track per-target voice provenance cleanly so discarding/clearing all dictated board targets (with no composer voice dictation) clears the derived voice marker while preserving explicit user removal of `.vox-input-chip`.
- **Utility editor scope boundary (out of scope):** Keep utility editors that do not submit `<wb:answers>` / board-turn user messages out of scope, preserving their distinct persistence semantics:
  - Memo overlay (`wsdashboard/assets/memo.js`) — session-independent file-backed memos (`wsdashboard/memos.go`).
  - Scratchpad cards (`wsdashboard/assets/cards-gallery-global.js:130-241`) — persistent card/global-panel text notes.
  - Extension chat drawer (`wsdashboard/assets/ext-chat-drawer.css`, `wsdashboard/ext_chat_drawer_asset.go`) — extension runtime chat transport.
  - Tracker forms & support drawer (`wsdashboard/assets/tracker-forms.js`, `wsdashboard/assets/dashboard-tracker-support.js`) — ticket markdown / tracker routes.
  - Also keep `.close-request-reason` inside `#cchips` (`dashboard-composer.js:337-385`) as part of Input #1 (main composer chip strip).
- **Compatibility tier: T0.** Purely additive/frontend UI refactor + optional `voiceInput` provenance propagation reusing the existing `body.voiceInput` / `wsinbox.Entry.VoiceInput` / `<ws:voice-input .../>` contract (`inbox_routes.go:124,771`, `wsinbox/user_message.go:75-78`) and unchanged `<wb:answers>` wire format (`wswhiteboard/assets/answers.js`). Standalone whiteboard pages (exported or non-dashboard-hosted) preserve full note-editing and reply-bar serialization without requiring dashboard STT or composer scripts.

## Constraints

Read the matching Implementation Conventions manuals before editing each covered path:

- `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`: `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface ladder `--wb-bg` / `--wb-card` / `--wb-muted` / recessed input well, `color-mix()` washes, `--z-popovers`, `prefers-reduced-motion` support)
- `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md` (T0 transparency for any draft/wire shape; existing `ws-rail` / IndexedDB drafts without per-note voice metadata must restore cleanly)
- `agents-plugin-tool/`: `ai-docs/manuals/performance.md` (batched read/write DOM updates, no forced synchronous layout storms during board swaps or typing, minimal DOM mutations on idle/scroll)
- `agents-plugin-tool/`: `ai-docs/manuals/testing.md` (event-driven synchronization, no raw sub-second `time.Sleep` or hardcoded timing windows in Go tests)
- `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md` (apply if any Go/embedded strings emitted to agents are touched)
- Reference mockup: `ai-docs/assets/mockups/261205/board-unified-note-popup/index.html` (`styles.css`, `board-popup-composer.js`, `app.js`)

## Phases

### Phase 1: `BoardPopupComposer` core, off-DOM draft store, selection adapter, and voice-input provenance

Deliver the shared `BoardPopupComposer` component and off-DOM draft/state layer, wire selection-comment `.wbmention` to it, and propagate voice-input provenance end-to-end:

1. **Off-DOM Board Note & Draft Store:**
   - Replace direct reliance on live DOM `<textarea class="note">` / `<textarea class="tnote">` presence for draft state with a keyed off-DOM note draft store (topic notes `topic:<topic>`, item notes `item:<id>`, check reject `check:<id>:reject`, check note `check:<id>:note`, assumed/settled notes, and mention bundles `mention:<key>`) synchronized with `dashboard-drafts.js` (`readDraft`, `restoreDraft`, `boardDraft` board-incarnation pruning) and `dashboard.js` (`readAnswers` / `writeAnswers`).
   - Preserve image-paste attachment ownership (`dashboard-composer-images.js`: `[Image #N]` markers, per-draft image thumbnails inside the popup, `allNums()`, `deleteMarkers()`) and `WsCapsules` / `WsInput` mention ranges across popup open/switch/close and SSE board swaps.
2. **`BoardPopupComposer` Core Class & Visual Contract:**
   - Implement `BoardPopupComposer` (single active floating dialog per document, `z-index: var(--z-popovers)`) matching `ai-docs/assets/mockups/261205/board-unified-note-popup/`:
     - Borderless Material tonal card (`--wb-card`, `--wb-shadow-hi`, `inset 0 0 0 1px var(--wb-line)`), header badge + title + optional quoted selection snippet (`.bpc-quote`), footer shortcuts + live voice status indicator + stage/apply action (`Cmd/Ctrl+Enter` or button).
     - Embedded circular `.bpc-mic` inside `.bpc-scroll > .bpc-flow` over a `WsInput`-attached editor/textarea (`text-indent` optical line-1 alignment, wrapped lines flowing beneath, Backspace-immune, scrolling together inside `.bpc-scroll`). Wire `.bpc-mic` directly to the shared `WsVoiceInput.attachField` / `WsVoicePTT` engine (`dashboard-voice.js`, `dashboard-voice-field.js`) — no duplicate audio capture or STT stack.
     - Option C header controls (`(2350)=c`): show `×` alone when empty; smoothly fade in the trash/discard button once text, dictation, or pasted images exist; `×` closes keeping draft, trash clears target draft + attachments + voice flag and closes.
     - Outside-click protection: document capture `pointerdown` outside `.bpc-pop` (excluding board triggers and pending pills) keeps the popup open and triggers `.bpc-close.is-nudge`; clicking another trigger/pill saves via switch callback and opens the new target; `Escape` cancels/stops active voice first, then closes preserving draft.
     - Viewport repositioning and scroll/resize tracking anchored to trigger element or selection `Range` rect, flipping top/bottom cleanly.
3. **Selection Comment Adapter (retire `.wbmention`):**
   - Replace the `.wbmention[data-wbmention-pop]` DOM builder, `focusout` auto-commit, and `leaveMention` outside-click dismissal in `dashboard-composer-selections.js` with a `BoardPopupComposer` adapter (host selections, sandboxed `doc-frame.js` selections, and editing existing `bselections` capsules from `#cchips` / inline capsules).
   - Remove obsolete `.wbmention` / `.wbmention-note` CSS rules in `dashboard-composer-input.css` once migrated.
4. **Voice-Input Provenance Propagation:**
   - Extend `WsVoiceInput.attachField` (`dashboard-voice-field.js`) / `WsInput` voice callbacks to signal `onVoiceCommitted` (analogous to `attachComposer` at `dashboard-voice.js:645-651`) when a dictation produces non-empty text.
   - Track per-target `voiceInput` provenance on board note drafts and selection bundles in `BoardPopupComposer` + `dashboard-composer.js` / `dashboard-drafts.js` so that:
     - Any non-empty board note or selection comment dictated via `BoardPopupComposer` marks `voiceInput` provenance for the outgoing turn (`body.voiceInput = true`, `back.voiceInput = true`) and renders `.vox-input-chip` in `#cchips` (unless explicitly dismissed by `[data-unvoice-input]`, and clearing/deleting the sole dictated board draft clears its provenance).
     - Submitted `<wb:answers>` / selection-comment user messages emit leading `<ws:voice-input .../>` via `wsinbox.Entry.Text()` (`wsinbox/user_message.go:75-78`) and display `.vox-badge` in both optimistic held bubbles (`dashboard-composer-outbox-bubble.js:485`) and server-rendered user bubbles (`dashboard.tmpl:488`).
5. **Unit & Contract Tests:**
   - Add JS/Node unit tests and Go integration tests covering `BoardPopupComposer` Option C close/trash states, outside-click protection & switch draft preservation, `Escape` voice-then-close ordering, selection-comment adapter round-trip, and voice-input provenance propagation through `POST /s/<id>/message` -> `<ws:voice-input .../>` -> `.vox-badge`.

### Phase 2: Migrate all inline board notes, retire `.note`/`.tnote` editors, preserve standalone mode, and add Chromium browser suite

Migrate all remaining board inline note surfaces onto `BoardPopupComposer`, retire inline `.note`/`.tnote` editors, verify standalone whiteboard compatibility, and run full end-to-end Chromium verification:

1. **Migrate All Board Note Triggers & Pending-Note Preview Pills:**
   - Update `wswhiteboard/assets/page.tmpl` (`topic`, `policy`, `ack`, `check`, `srow`, `historyitem`) and `wswhiteboard/assets/page*.css` to remove inline `<textarea class="note">` / `<textarea class="tnote">` DOM elements and replace them with `.bpc-pill-slot` pending-note preview pills (`.bpc-pending-pill`) shown while a non-empty draft exists and the popup is closed (clicking the pill reopens `BoardPopupComposer` on that target).
   - Wire all 5 note kinds to `BoardPopupComposer` adapters:
     - Topic note (`.tnote-toggle`)
     - Open policy item note (`.card.policy .note-toggle`)
     - Open ack item note (`.arow .note-toggle`)
     - Open check item note (`.ckrow .note-toggle`) and rejection reason (`.ckrow .no-toggle`: toggling `×` on stages `no` and opens `check-reject` popup; clearing/un-pressing cleans up)
     - Assumed check & assumed settled/history correction note (`.ckrow[data-assumed] .note-toggle`, `.srow[data-id] .note-toggle`)
2. **Retire Inline `.note` / `.tnote` Queries & Update Consumers:**
   - Update every consumer that previously queried `textarea.note` / `.tnote[data-topic]` to read from the unified off-DOM draft store / adapter API instead:
     - `wswhiteboard/assets/form.js` (`buildReply`, `jumpToAsks`, note/reject toggles)
     - `wswhiteboard/assets/pill.js` (`noted`, `responded`)
     - `wsdashboard/assets/dashboard.js` (`readAnswers`, `writeAnswers`, `editing`)
     - `wsdashboard/assets/dashboard-board-mount.js` (`capturePreviewFocus`, `restorePreviewFocus`)
     - `wsdashboard/assets/dashboard-composer.js` (`syncInlineTopics`, `readItem`, `setItem`, `syncChips`, `updateNoteChips`, `renderChips`)
     - `wsdashboard/assets/dashboard-composer-pickers.js` (retire `bindBoardNote` / `bindCapsuleNotes` per-textarea `WsInput` sweeps; single `BoardPopupComposer` owns one `WsInput` instance)
     - `wsdashboard/assets/dashboard-composer-references.js` (`topicNote`, `clearTopicNote`, `closeTopicNotes`, `focusTopicNote`, `boardAnswers`)
     - `wsdashboard/assets/dashboard-composer-delivery.js` (`topicNotes`, `inlineSend`, `composerHasDraft`, `sendMessageNow`)
     - `wsdashboard/assets/dashboard-composer-images.js` (`boardNotes`, `allNums`, `deleteMarkers`, `imgHomes`, `renderImgs`, `followImgs`, document `paste`)
     - `wsdashboard/assets/dashboard-composer-keyboard.js` (`chordScope`, `boardField`, `sessionChord`)
     - `wsdashboard/assets/dashboard-wbupdate-state.js` (`wbUpdateReadOpenPickMemo`, `readBoardQuestionState`)
     - `wsdashboard/assets/dashboard-stream.js` (`tlDrafted`)
     - `wsdashboard/assets/dashboard-session-swap.js` (`holdsDraft`)
   - Update `wswhiteboard/render.go`, `wsdashboard/pages.go`, and `wsdashboard/asset_source_test.go` (plus `scripts/generate-package-assets.py` if generated assets are affected) with the new asset bundle list and retire dead `.note`/`.tnote` CSS rules.
3. **Standalone Whiteboard Mode Compatibility:**
   - Ensure standalone / exported whiteboard HTML (`wswhiteboard/render.go`) bundles the minimal `BoardPopupComposer` (without requiring dashboard composer/STT scripts): clicking any pen or check-`×` opens the unified popup with plain textarea + Option C close/trash + outside-click nudge + pending-note pill, and `form.js` / `answers.js` / `pill.js` serialize `<wb:answers>` into `#reply-text` identically to before.
4. **Full Verification & Chromium Browser Tests:**
   - Update existing Go/Node unit tests that fixture `textarea.note` / `.tnote` / `.wbmention` (`wswhiteboard/check_form_test.go`, `wswhiteboard/markdown_test.go`, `wsdashboard/note_images_test.go`, `wsdashboard/topicnote_chip_test.go`, `wsdashboard/railscript_test.go`, etc.).
   - Add Chromium headless browser tests (under `agents-plugin-tool/internal/wsdashboard/testdata/*.browser.cjs` + Go test runner) verifying:
     - All 5 board note triggers + text selection mention open the single `BoardPopupComposer` instance and preserve drafts when switching or clicking outside (with close-button nudge).
     - Embedded circular mic alignment, Backspace non-deletion, long-note scroll behavior, Option C close vs. trash transitions, and `Escape` voice-then-close ordering.
     - Voice dictation in a board note and selection comment propagating `voiceInput` -> `<ws:voice-input .../>` -> `.vox-badge` on the rendered user bubble, including when submitted with `<wb:answers>` and empty main composer text.
     - Standalone whiteboard export/page flow (`wswhiteboard`) passing `go test ./internal/wswhiteboard ./internal/wsdashboard ./internal/wsinbox`.
