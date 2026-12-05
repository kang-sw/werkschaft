---
title: 통합 보드 메모 팝업(BoardPopupComposer) 및 음성 입력 출처 전파
related:
  261204-feat-voice-silence-chunked-stt-and-input-badge: voice-input provenance pipeline (scoped supersession for BoardPopupComposer)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 93d5ba73f53cbdbe
sage-review-completeness-reviewed: 93d5ba73f53cbdbe
completed: 2026-12-05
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
- **Voice-input provenance propagation:** Dictating into any board note or selection comment via `BoardPopupComposer` (whether by embedded mic click or Spacebar PTT) sets per-target voice provenance in the off-DOM draft store and marks the session draft's `voiceInput` provenance so submitted `<wb:answers>` / selection-comment user messages carry `body.voiceInput = true`, emit leading `<ws:voice-input .../>` via `wsinbox.Entry.Text()`, and display `.vox-badge` in optimistic held and server-rendered user bubbles. Track per-target voice provenance cleanly so discarding/clearing all dictated board targets (with no composer voice dictation) clears the derived voice marker while preserving explicit user removal of `.vox-input-chip`. This intentionally supersedes the secondary-field exclusion in `8de154b45` / `261204-feat-voice-silence-chunked-stt-and-input-badge` **specifically for `BoardPopupComposer`** (whose drafts submit into the same `<ws:user>` turn as `#cchips`) via an opt-in `onVoiceCommitted` callback on `WsVoiceInput.attachField` / `WsInput`, while non-board secondary fields (memo, scratchpad, tracker forms, companion messenger) remain excluded.
- **Utility editor scope boundary (out of scope):** Keep utility editors that do not submit `<wb:answers>` / board-turn user messages out of scope, preserving their distinct persistence semantics:
  - Memo overlay (`wsdashboard/assets/memo.js`) — session-independent file-backed memos (`wsdashboard/memos.go`).
  - Scratchpad cards (`wsdashboard/assets/cards-gallery-global.js:130-241`) — persistent card/global-panel text notes.
  - Extension chat drawer (`wsdashboard/assets/ext-chat-drawer.css`, `wsdashboard/ext_chat_drawer_asset.go`) — extension runtime chat transport.
  - Tracker forms & support drawer (`wsdashboard/assets/tracker-forms.js`, `wsdashboard/assets/dashboard-tracker-support.js`) — ticket markdown / tracker routes.
  - Also keep `.close-request-reason` inside `#cchips` (`dashboard-composer.js:337-385`) as part of Input #1 (main composer chip strip).
- **Compatibility tier: T0.** Purely additive/frontend UI refactor + optional `voiceInput` provenance propagation reusing the existing `body.voiceInput` / `wsinbox.Entry.VoiceInput` / `<ws:voice-input .../>` contract (`inbox_routes.go:124,771`, `wsinbox/user_message.go:75-78`) and unchanged `<wb:answers>` wire format (`wswhiteboard/assets/answers.js`). Standalone whiteboard pages (exported or non-dashboard-hosted) preserve full note-editing and reply-bar serialization without requiring dashboard STT or composer scripts.
- **Outside-click exemptions for floating child overlays (`(2355)` — technical):** Document capture `pointerdown` outside `.bpc-pop` must also exempt `.wsm-pop` (`WsInput` `@`/`#`/`/` suggestion menus, `dashboard-composer-input.css:33`) and `.cvox-cap[data-floating="1"]` (`WsVoiceInput.attachField`'s floating voice error/saturation recovery capsule, `dashboard-voice-field.js:139-143`) so mouse selection in autocomplete menus and `Resend`/`Keep settled`/`Dismiss` recovery controls continue working.
- **Voice cancellation, session-swap reset, and body-mounted editing detection (`(2356)` — technical):** Extend `WsVoiceInput.attachField`'s returned handle (`dashboard-voice-field.js:185-215`) with `cancel()`, `getState()`, and `isEligible()` so target switches, close/trash, and framed session swaps cleanly cancel in-flight STT takes (`recording`/`transcribing`/`refining`) and clear error capsules without cross-target transcript/provenance leakage; reset `BoardPopupComposer` and the off-DOM draft store inside `dashboard-session-reset.js` (`resetSession`); and update `dashboard.js:843-846` (`editing()`) so an open `document.body`-mounted `BoardPopupComposer` counts as active board editing (deferring SSE board swaps until close, and re-anchoring after board morphs).
- **Single-module `.bpc-*` CSS ownership, standalone `#i-trash` sprite, and animation pause rules (`(2357)` — announced):** Keep all `.bpc-*` CSS definitions in `wswhiteboard/assets/` alone so `TestCSSClassesDoNotCollideAcrossModules` (`agents-plugin-tool/internal/wsdashboard/css_collision_test.go:23-30,271-344`) stays green; add `#i-trash` to `wswhiteboard/assets/sprite.svg` (or render an inline SVG glyph inside `BoardPopupComposer`) for standalone/exported pages; and include `:root[data-animation-paused]` and `@media (prefers-reduced-motion: reduce)` pause/disable rules for all `.bpc-*` recording and nudge animations matching `dashboard-voice.css:87-95`.
- **Check-item single note slot, trash discard, and `.no-toggle` coupling (`(2358)=a`):** Use one unified draft slot per check item (`item:<id>` — matching the unchanged single-note `<wb:answers>` wire format `id=no^note`, `id=ok^note`, `id=^note` at `wswhiteboard/assets/answers.js:35-43` and `form.js:198-204`), dynamically titled "Rejection reason" when `data-no` is active and "Check note" otherwise (rendering at most one `.bpc-pending-pill` per check item rather than two). Clicking trash in the popup clears only the note text, pasted attachments, and voice flag while keeping `data-no` staged (preserving bare `id=no` validity per `form.js:55-66`); un-pressing `.no-toggle` clears `data-no` while preserving any typed note as a plain check note (`id=^note`) until discarded. *Rejected:* coupling trash to un-stage `data-no` and discarding typed rejection notes on `.no-toggle` un-press (breaks bare-`no` flow and silently drops typed notes); keeping two separate check keys (`check:<id>:reject` / `check:<id>:note`, incompatible with unchanged `<wb:answers>`).
- **Two-step drag-to-copy text selection trigger & quote-only bundles (`(2359)=a`):** Dragging to select text on the board or inside sandboxed `doc-frame.js` renders a lightweight, auto-dismissing floating selection action chip (`인용` / `메모`) that dismisses on outside click or selection collapse so plain drag-to-copy (`Cmd+C`) stays completely unobstructed. Clicking `인용` immediately attaches a quote-only selection bundle (`comment: ""`); clicking `메모` opens `BoardPopupComposer` with full outside-click protection (`(2351)=a`). Inside `BoardPopupComposer` for a selection bundle, clicking Stage/Apply with an empty comment also attaches a quote-only bundle, whereas clicking `×` on an untouched new selection closes without attaching (and on an already-saved bundle closes keeping it as-is). *Rejected:* opening `BoardPopupComposer` directly on every text drag (either traps an undismissable popup during plain `Cmd+C` or introduces split unlocked/locked outside-click states inside `BoardPopupComposer`).
- **`Cmd/Ctrl+Enter` popup shortcut vs. session send-and-steer chord (`(2360)=a`):** Inside `BoardPopupComposer`, `Cmd/Ctrl+Enter` stages/applies the draft and closes the popup (matching the approved mockup `board-popup-composer.js:244-247` and retiring legacy board-field `Mod+Enter` immediate turn submit in `dashboard-composer-keyboard.js:39,51`), while `Cmd/Ctrl+Shift+Enter` commits the open popup and immediately sends and steers the session turn (`sendAndSteerAll()`). *Rejected:* preserving legacy `Mod+Enter` immediate session send inside `BoardPopupComposer` (conflicts with the mockup footer shortcut and risks premature mid-review turn submission).

## Constraints

Read the matching Implementation Conventions manuals before editing each covered path:

- `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`: `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface ladder `--wb-bg` / `--wb-card` / `--wb-muted` / recessed input well, `color-mix()` washes, `--z-popovers`, `prefers-reduced-motion` support)
- `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md` (T0 transparency for any draft/wire shape; existing `ws-rail` / IndexedDB drafts without per-note voice metadata must restore cleanly)
- `agents-plugin-tool/`: `ai-docs/manuals/performance.md` (batched read/write DOM updates, no forced synchronous layout storms during board swaps or typing, minimal DOM mutations on idle/scroll)
- `agents-plugin-tool/`: `ai-docs/manuals/testing.md` (event-driven synchronization, no raw sub-second `time.Sleep` or hardcoded timing windows in Go tests)
- `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md` (apply if any Go/embedded strings emitted to agents are touched)
- Reference mockup: `ai-docs/assets/mockups/261205/board-unified-note-popup/index.html` (`styles.css`, `board-popup-composer.js`, `app.js`)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 0af28ef46 (2026-12-05, commit): "Used interactive-mock mode with separate MockBoardApi adapter layer (mock-api.js) decoupled from BoardPopupComposer (board-popup-composer.js) and session UI wiring (app.js)." — bearing: supports
- 09414a48b (2026-12-05, commit): "Pass each controller's unique owner token into external backend start/hasLastAudio/hasSettledText/getSettledText/keepSettled/discardLast/retry" — bearing: constrains
- 8de154b45 (2026-12-04, commit): "Secondary fields never get the #cchips badge (decision 2289)." — bearing: contradiction-candidate
- 3218229f2 (2026-11-29, commit): "Hub Escape listener lives on window capture (like confirm.js) so document capture listeners (drawer) and same-target listeners (overview) never see a voice Escape; idle Escape is untouched." — bearing: constrains
- 8ef6ade99 (2026-11-26, commit): "introduces reusable per-instance window.WsInput (mention/topic/slash pickers, capsules, list continuation, auto-grow, dialog-aware popovers)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js, agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl, render.go, pages.go and draft consumers named in both phases |
| scope.surface | cross-module | shared popup spans wsdashboard and standalone wswhiteboard, reusing wsinbox voice and answer contracts |
| scope.new_public_symbol | yes | BoardPopupComposer shared browser class; no new HTTP route is planned |
| scope.new_type_contract | yes | keyed off-DOM draft store and per-target voice provenance plus onVoiceCommitted callback |
| scope.test_surface | new-files | Phase 2 adds internal/wsdashboard/testdata/*.browser.cjs and Go runner; existing note_images_test.go and check_form_test.go also change |
| complexity.reuse_points | confirmed | WsVoiceInput.attachField in agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-field.js; WsInput attachment in dashboard-composer-pickers.js#L395-L428; wsinbox/user_message.go#L56-L78 |
| complexity.side_effect_risk | high | replaces live textarea state across SSE swaps, image ownership, session restoration and standalone serialization |
| risk.correctness | high | shared mutable popup must preserve target identity, image markers and voice provenance during switching and board replacement |
| risk.fit | high | two-phase migration crosses standalone and dashboard bundle boundaries and many existing DOM consumers |
| risk.test | high | browser focus, selection, voice cancellation, scrolling and standalone behavior require the proposed browser suite |
| risk.security_or_contract | moderate | reuses existing optional voiceInput and wb:answers contracts but changes draft persistence and attachment ownership |

## Phases

### Phase 1: `BoardPopupComposer` core, off-DOM draft store, selection adapter, and voice-input provenance

Deliver the shared `BoardPopupComposer` component and off-DOM draft/state layer, wire selection-comment `.wbmention` to it, and propagate voice-input provenance end-to-end:

1. **Off-DOM Board Note & Draft Store:**
   - Replace direct reliance on live DOM `<textarea class="note">` / `<textarea class="tnote">` presence for draft state with a keyed off-DOM note draft store (topic notes `topic:<topic>`, single per-item note slot `item:<id>` covering policy, ack, open check note/rejection reason per `(2358)=a`, and assumed/settled correction notes, plus mention bundles `mention:<key>`) synchronized with `dashboard-drafts.js` (`readDraft`, `restoreDraft`, `boardDraft` board-incarnation pruning) and `dashboard.js` (`readAnswers` / `writeAnswers`).
   - Preserve image-paste attachment ownership (`dashboard-composer-images.js`: `[Image #N]` markers, per-draft image thumbnails inside the popup, `allNums()`, `deleteMarkers()`) and `WsCapsules` / `WsInput` mention ranges across popup open/switch/close and SSE board swaps.
2. **`BoardPopupComposer` Core Class & Visual Contract:**
   - Implement `BoardPopupComposer` (single active floating dialog per document, `z-index: var(--z-popovers)`) matching `ai-docs/assets/mockups/261205/board-unified-note-popup/`:
     - Borderless Material tonal card (`--wb-card`, `--wb-shadow-hi`, `inset 0 0 0 1px var(--wb-line)`), header badge + title + optional quoted selection snippet (`.bpc-quote`), footer shortcuts + live voice status indicator + stage/apply action (`Cmd/Ctrl+Enter` stages & closes per `(2360)=a`, while `Cmd/Ctrl+Shift+Enter` commits and sends/steers).
     - Embedded circular `.bpc-mic` inside `.bpc-scroll > .bpc-flow` over a `WsInput`-attached editor/textarea (`text-indent` optical line-1 alignment, wrapped lines flowing beneath, Backspace-immune, scrolling together inside `.bpc-scroll`). Wire `.bpc-mic` directly to the shared `WsVoiceInput.attachField` / `WsVoicePTT` engine (`dashboard-voice.js`, `dashboard-voice-field.js`) — no duplicate audio capture or STT stack.
     - Option C header controls (`(2350)=c`): show `×` alone when empty; smoothly fade in the trash/discard button once text, dictation, or pasted images exist; `×` closes keeping draft, trash clears target draft + attachments + voice flag and closes.
     - Outside-click protection: document capture `pointerdown` outside `.bpc-pop` (excluding board triggers, pending pills, `.wsm-pop` `WsInput` suggestion popovers, and `.cvox-cap[data-floating="1"]` floating voice recovery capsules) keeps the popup open and triggers `.bpc-close.is-nudge`; clicking another trigger/pill saves via switch callback (cancelling any in-flight STT take first) and opens the new target; `Escape` cancels/stops active voice first, then closes preserving draft.
     - Animations & single-module CSS ownership: keep all `.bpc-*` styles in `wswhiteboard/assets/` alone (avoiding cross-module class collisions in `TestCSSClassesDoNotCollideAcrossModules`) and gate all `.bpc-*` recording/nudge animations with `:root[data-animation-paused]` and `@media (prefers-reduced-motion: reduce)` matching `dashboard-voice.css:87-95`.
     - Viewport repositioning and scroll/resize tracking anchored to trigger element or selection `Range` rect, flipping top/bottom cleanly.
3. **Selection Comment Adapter (retire `.wbmention`):**
   - Replace the `.wbmention[data-wbmention-pop]` DOM builder, `focusout` auto-commit, and `leaveMention` outside-click dismissal in `dashboard-composer-selections.js` with the two-step selection flow (`(2359)=a`) + `BoardPopupComposer` adapter (host selections, sandboxed `doc-frame.js` selections, and editing existing `bselections` capsules from `#cchips` / inline capsules):
     - Text drag renders a lightweight auto-dismissing floating selection action chip (`인용` / `메모`) that dismisses on outside click or selection collapse so plain `Cmd+C` stays unobstructed.
     - Clicking `인용` immediately attaches a quote-only bundle (`comment: ""`); clicking `메모` opens `BoardPopupComposer` with full outside-click protection (`(2351)=a`); inside `BoardPopupComposer`, clicking Stage/Apply with an empty comment also attaches a quote-only bundle, while clicking `×` on an untouched new selection closes without attaching (and on an already-saved bundle closes keeping it as-is).
   - Remove obsolete `.wbmention` / `.wbmention-note` CSS rules in `dashboard-composer-input.css` once migrated.
4. **Voice-Input Provenance Propagation:**
   - Extend `WsVoiceInput.attachField` (`dashboard-voice-field.js:185-215`) / `WsInput` voice callbacks to expose `cancel()`, `getState()`, and `isEligible()` (so target switches, close/trash, and session swaps cleanly abort in-flight `recording`/`transcribing`/`refining` takes and reset floating error capsules without cross-target leakage) and signal `onVoiceCommitted` (analogous to `attachComposer` at `dashboard-voice.js:645-651`) when a dictation produces non-empty text.
   - Track per-target `voiceInput` provenance on board note drafts and selection bundles in `BoardPopupComposer` + `dashboard-composer.js` / `dashboard-drafts.js` so that:
     - Any non-empty board note or selection comment dictated via `BoardPopupComposer` marks `voiceInput` provenance for the outgoing turn (`body.voiceInput = true`, `back.voiceInput = true`) and renders `.vox-input-chip` in `#cchips` (unless explicitly dismissed by `[data-unvoice-input]`, and clearing/deleting the sole dictated board draft clears its provenance).
     - Submitted `<wb:answers>` / selection-comment user messages emit leading `<ws:voice-input .../>` via `wsinbox.Entry.Text()` (`wsinbox/user_message.go:75-78`) and display `.vox-badge` in both optimistic held bubbles (`dashboard-composer-outbox-bubble.js:485`) and server-rendered user bubbles (`dashboard.tmpl:488`).
5. **Unit & Contract Tests:**
   - Add JS/Node unit tests and Go integration tests covering `BoardPopupComposer` Option C close/trash states, outside-click protection (including `.wsm-pop` / `.cvox-cap[data-floating="1"]` exemptions per `(2355)`) & switch draft preservation + async voice cancellation (`(2356)`), `Escape` voice-then-close ordering, `Cmd/Ctrl+Enter` stage-and-close vs `Cmd/Ctrl+Shift+Enter` send-and-steer (`(2360)=a`), single-slot check reject/note trash & `.no-toggle` coupling (`(2358)=a`), two-step selection chip drag-to-copy + quote-only / comment adapter round-trip (`(2359)=a`), and voice-input provenance propagation through `POST /s/<id>/message` -> `<ws:voice-input .../>` -> `.vox-badge`.

### Result (bee0cb4cb) - 2026-12-05

- **Landed (`862ac8f71..bee0cb4cb`, plus review fix `6e4dba442`):**
  - Shared `BoardPopupComposer` core, keyed off-DOM `WsBoardNotes` store, `page-bpc.css` (single-module CSS ownership in `wswhiteboard/assets/`, `:root[data-animation-paused]` & `prefers-reduced-motion` rules), standalone `#i-mic`/`#i-trash` sprite symbols, `wswhiteboard/render.go` bundle wiring, and 11 `wsi18n` locale tables (`862ac8f71`).
  - `WsVoiceInput.attachField` (`cancel`, `getState`, `isEligible`, `button`, `onVoiceCommitted`) and `WsInput` voice passthrough; voice-input provenance union (`composerVoiceInput`, `voiceInputDismissed`, `hasDerivedVoiceInput()`, `recomputeVoiceInput()`, `noteVoiceInputCommitted()`) harmonized with `1a7bdbc04` inline `.wsc-voice-pin` and T0 draft compatibility; two-step `.wbsel-chip` (`Quote`/`Memo`) + `BoardPopupComposer` selection adapter retiring `.wbmention` (`c2c234a68..bee0cb4cb`).
  - `code-review-lite` Important fix (`6e4dba442`): cleared popup `_voiceInput` provenance immediately when a dictated draft is edited empty without attachments or its final attachment is removed, keeping `onVoiceCommitted` pre-insert timing intact via `_pendingVoiceCommit`.
- **Verification:** `go test -count=1 ./internal/wsi18n ./internal/wstestutil ./internal/wsinbox` PASS; `go test -count=1 -run 'TestBoardPopupComposer' ./internal/wswhiteboard` PASS; `node --test internal/wsdashboard/frontend-voice-input-badge.test.js internal/wsdashboard/frontend-voice-shared-inputs.test.js` PASS; `TestSelection.*` & `TestVoiceInput.*` (incl. `TestVoiceInputInlineBadgeBrowser`, `TestVoiceInputBoardOnlyRendersBadges`, `TestSelectionNoteBrowser`, `TestSelectionQuickSendBrowser`) PASS; `GOOS=windows go vet ./...` PASS.
- **Decisions:** Preserved `1a7bdbc04`'s inline offset-0 `.wsc-voice-pin` composer pin (with `#cchips` fallback) by layering derived board/selection provenance under `effective voiceInput = !voiceInputDismissed && (composerVoiceInput || hasDerivedVoiceInput())` and storing optional `composerVoiceInput`/`voiceInputDismissed` fields in T0-compatible drafts.

### Phase 2: Migrate all inline board notes, retire `.note`/`.tnote` editors, preserve standalone mode, and add Chromium browser suite

Migrate all remaining board inline note surfaces onto `BoardPopupComposer`, retire inline `.note`/`.tnote` editors, verify standalone whiteboard compatibility, and run full end-to-end Chromium verification:

1. **Migrate All Board Note Triggers & Pending-Note Preview Pills:**
   - Update `wswhiteboard/assets/page.tmpl` (`topic`, `policy`, `ack`, `check`, `srow`, `historyitem`) and `wswhiteboard/assets/page*.css` to remove inline `<textarea class="note">` / `<textarea class="tnote">` DOM elements and replace them with `.bpc-pill-slot` pending-note preview pills (`.bpc-pending-pill`) shown while a non-empty draft exists and the popup is closed (clicking the pill reopens `BoardPopupComposer` on that target).
   - Wire all 5 note kinds to `BoardPopupComposer` adapters:
     - Topic note (`.tnote-toggle`)
     - Open policy item note (`.card.policy .note-toggle`)
     - Open ack item note (`.arow .note-toggle`)
     - Open check item note (`.ckrow .note-toggle`) and rejection reason (`.ckrow .no-toggle`: both edit the single `item:<id>` draft slot per `(2358)=a`; toggling `×` on stages `data-no` and opens the popup titled "Rejection reason", trash clears only the note/attachments/voice flag keeping `data-no` staged, and un-pressing `.no-toggle` clears `data-no` while preserving any typed note as a plain check note `id=^note`)
     - Assumed check & assumed settled/history correction note (`.ckrow[data-assumed] .note-toggle`, `.srow[data-id] .note-toggle`)
2. **Retire Inline `.note` / `.tnote` Queries & Update Consumers:**
   - Update every consumer that previously queried `textarea.note` / `.tnote[data-topic]` to read from the unified off-DOM draft store / adapter API instead:
     - `wswhiteboard/assets/form.js` (`buildReply`, `jumpToAsks`, note/reject toggles)
     - `wswhiteboard/assets/pill.js` (`noted`, `responded`)
     - `wsdashboard/assets/dashboard.js` (`readAnswers`, `writeAnswers`, `editing` — update `editing()` at `:843-846` so an open `document.body`-mounted `BoardPopupComposer` counts as active board editing, deferring SSE board swaps until close and re-anchoring after board morphs)
     - `wsdashboard/assets/dashboard-board-mount.js` (`capturePreviewFocus`, `restorePreviewFocus`)
     - `wsdashboard/assets/dashboard-composer.js` (`syncInlineTopics`, `readItem`, `setItem`, `syncChips`, `updateNoteChips`, `renderChips`)
     - `wsdashboard/assets/dashboard-composer-pickers.js` (retire `bindBoardNote` / `bindCapsuleNotes` per-textarea `WsInput` sweeps; single `BoardPopupComposer` owns one `WsInput` instance)
     - `wsdashboard/assets/dashboard-composer-references.js` (`topicNote`, `clearTopicNote`, `closeTopicNotes`, `focusTopicNote`, `boardAnswers`)
     - `wsdashboard/assets/dashboard-composer-delivery.js` (`topicNotes`, `inlineSend`, `composerHasDraft`, `sendMessageNow`)
     - `wsdashboard/assets/dashboard-composer-images.js` (`boardNotes`, `allNums`, `deleteMarkers`, `imgHomes`, `renderImgs`, `followImgs`, document `paste`)
     - `wsdashboard/assets/dashboard-composer-keyboard.js` (`chordScope`, `boardField`, `sessionChord` — per `(2360)=a`, retire legacy board-field `Mod+Enter` immediate turn submit so `Cmd/Ctrl+Enter` inside `BoardPopupComposer` stages & closes the popup, while `Cmd/Ctrl+Shift+Enter` commits the open popup and sends/steers via `sendAndSteerAll()`)
     - `wsdashboard/assets/dashboard-wbupdate-state.js` (`wbUpdateReadOpenPickMemo`, `readBoardQuestionState`)
     - `wsdashboard/assets/dashboard-stream.js` (`tlDrafted`)
     - `wsdashboard/assets/dashboard-session-swap.js` (`holdsDraft`) and `wsdashboard/assets/dashboard-session-reset.js` (`resetSession` — close/reset `BoardPopupComposer`, cancel any active voice take, and clear the off-DOM board note draft store so drafts never leak across framed session swaps)
   - Update `wswhiteboard/render.go`, `wswhiteboard/assets/sprite.svg` (add `#i-trash` symbol or inline SVG for standalone discard button), `wsdashboard/pages.go`, and `wsdashboard/asset_source_test.go` (plus `scripts/generate-package-assets.py` if generated assets are affected) with the new asset bundle list and retire dead `.note`/`.tnote` CSS rules.
3. **Standalone Whiteboard Mode Compatibility:**
   - Ensure standalone / exported whiteboard HTML (`wswhiteboard/render.go`) bundles the minimal `BoardPopupComposer` (without requiring dashboard composer/STT scripts): clicking any pen or check-`×` opens the unified popup with plain textarea + Option C close/trash + outside-click nudge + pending-note pill, and `form.js` / `answers.js` / `pill.js` serialize `<wb:answers>` into `#reply-text` identically to before.
4. **Full Verification & Chromium Browser Tests:**
   - Update existing Go/Node unit tests that fixture `textarea.note` / `.tnote` / `.wbmention` (`wswhiteboard/check_form_test.go`, `wswhiteboard/markdown_test.go`, `wsdashboard/note_images_test.go`, `wsdashboard/topicnote_chip_test.go`, `wsdashboard/railscript_test.go`, etc.).
   - Add Chromium headless browser tests (under `agents-plugin-tool/internal/wsdashboard/testdata/*.browser.cjs` + Go test runner) verifying:
     - All 5 board note triggers + two-step text selection chip (`인용` 1-click quote-only, `메모` opening protected `BoardPopupComposer`, plain drag-to-copy `Cmd+C` unobstructed per `(2359)=a`) use the single `BoardPopupComposer` instance and preserve drafts when switching or clicking outside (with close-button nudge, while `.wsm-pop` / `.cvox-cap[data-floating="1"]` remain clickable per `(2355)`).
     - Embedded circular mic alignment, Backspace non-deletion, long-note scroll behavior, Option C close vs. trash transitions (including single-slot check reject/note trash & `.no-toggle` behavior per `(2358)=a`), `Cmd/Ctrl+Enter` stage-close vs `Cmd/Ctrl+Shift+Enter` send-steer (`(2360)=a`), and `Escape` voice-then-close ordering.
     - Voice dictation in a board note and selection comment propagating `voiceInput` -> `<ws:voice-input .../>` -> `.vox-badge` on the rendered user bubble, including when submitted with `<wb:answers>` and empty main composer text.
     - Standalone whiteboard export/page flow (`wswhiteboard`) passing `go test ./internal/wswhiteboard ./internal/wsdashboard ./internal/wsinbox`.
     - Visual reference verification: capture rendered screenshots of `BoardPopupComposer` (empty state with `×` alone, non-empty state with trash + `×` and embedded circular mic, wrapped multi-line scroll state, and pending-note preview pill) and compare them side by side against `ai-docs/assets/mockups/261205/board-unified-note-popup/index.html` to verify visual fidelity.

### Result (6e4dba442) - 2026-12-05

- **Landed (`88ce8fbd1..6e4dba442`):**
  - Migrated all 5 board note triggers (topic, policy, ack, single-slot open check note & rejection reason `item:<id>` per `(2358)=a`, assumed check/settled correction) in `wswhiteboard/assets/page.tmpl`, `page-items.css`, `form.js`, and `pill.js` onto `.bpc-pill-slot` / `.bpc-pending-pill` and shared `BoardPopupComposer` / `WsBoardNotes`, retiring inline `<textarea class="note">`, `.tnote`, and `.nimgs` (`88ce8fbd1..ba612742c`, `d0efedbc1`, `7cc4d170d`).
  - Migrated all dashboard consumers (`dashboard.js`, `dashboard-board*.js`, `dashboard-composer*.js`, `dashboard-drafts.js`, `dashboard-wbupdate-state.js`, `dashboard-stream.js`, `dashboard-session-reset.js`, `dashboard-session-swap.js`, `dashboard-icapsule-pop.js`, `dashboard-actions.js`) while preserving standalone whiteboard `<wb:answers>` serialization without dashboard scripts.
  - Added full Chromium acceptance suite `agents-plugin-tool/internal/wsdashboard/board_popup_composer_browser_test.go` + `testdata/board-popup-composer.browser.cjs` covering live and standalone flows, optical mic alignment/Backspace/scroll, floating child exemptions, shortcuts, Escape ordering, two-step selection, dictated vs. cleared-then-manual voice provenance end-to-end (`POST /s/<id>/message` -> `<ws:voice-input .../>` -> `.vox-badge`), and optional screenshot capture (`b11b34011`, `c215a69cc`, `f3067175d`, `6e4dba442`).
  - Aligned 20 existing isolated dashboard test harnesses with the new `commitOpenMention`/`recomputeVoiceInput`/`composerVoiceInput`/`voiceInputDismissed`/`boardPopup`/`data-bpc-key` contracts without adding defensive runtime checks to production code (`9a5101f56`).
- **Verification:**
  - `go test -count=1 ./internal/wsi18n ./internal/wstestutil ./internal/wsinbox` — PASS.
  - `go test -count=1 -run 'TestBoardPopupComposer|TestCheckForm|TestCheck|TestMarkdown|TestPill|TestRender|TestTagTitle|TestTopicHeader|TestTopicTickets|TestTopicTouch' ./internal/wswhiteboard` — PASS (1.500s).
  - `node --test` across 13 modified/affected dashboard suites (`frontend-voice-input-badge.test.js`, `frontend-voice-shared-inputs.test.js`, `draft-merge`, `draft-swap`, `session-swap-cancel-fallback`, `textfiles`, `textrefs`, `composer-sleep`, `composer-alarm`, `capsules`, `composer-inline`, `composer-indent-highlight`, `convo-steer-all`) — 145/145 PASS (297.6ms).
  - Integrated Chromium & Go dashboard suite (`TestBoardPopupComposerBrowser`, `TestSelection.*`, `TestVoiceInput.*`, `TestBoardSwapCarriesACheckRowsAnswer`, `TestComposerChipHandoffFixture`, `TestComposerOutbox*`, `TestComposerOutcomesToast`, `TestConversationSendRearmsBottomFollow`, `TestDraftRecoveryMerge`, `TestFrontendComposerSleepContracts`, `TestFrontendComposerAlarmContracts`, `TestSessionSwapCancelFallback`, `TestSlash*`, `TestTextFileComposerClientSuite`, `TestComposerTextRefsBehavior`, `TestComposerCarriesWebPicks`, `TestBoardIncarnation.*`, `TestRailScript`, `TestWsInput.*`, `TestTopicNote.*`, `TestNoteImages.*`, `TestCheckClient.*`, `TestQuestionCards.*`) — PASS (20.150s).
  - `GOOS=windows go vet ./...`, `git diff --check`, LF-only (105 files, 0 CRLF), zero added Go `time.Sleep`, and `TestCSSClassesDoNotCollideAcrossModules` confirmed 0 `.bpc-*`/`.wbsel-*` collisions (only 3 pre-existing baseline collisions `.d-max`, `.d-zoom-grp`, `.ppin`).
  - Visual comparison: side-by-side PNG captures for empty, non-empty, 24-line scroll, and pending-pill states matched `ai-docs/assets/mockups/261205/board-unified-note-popup/index.html` (Option C).
- **Decisions:** `TestBoardPopupComposerBrowser` uses a real `wswhiteboard.FolderStore` + `incarnationSource` so server-side message admission validates the rendered board incarnation alongside persisted held entries and server-rendered user bubbles.


## Resolution (2026-12-05)

Implemented BoardPopupComposer, keyed off-DOM WsBoardNotes draft store, two-step text-selection flow (.wbsel-chip retiring .wbmention), and end-to-end voice-input provenance propagation across both Phase 1 and Phase 2, retired inline .note/.tnote editors across all 5 board triggers while preserving standalone whiteboard mode, verified side-by-side visual fidelity against the approved Option C mockup, resolved the one code-review-lite Important finding (clearing popup voice provenance when edited empty or final attachment removed), and verified with unit, Go, Node, and Chromium browser suites.
