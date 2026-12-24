---
title: 입력창 포커스 없을 때 응답·토픽노트·캡처 삽입 순서 및 커서 추종 버그
---

# Fix unfocused composer caret tracking and insertion order across external badges and captures

## Background

When the main dashboard composer has ever been focused (or cleared after sending a previous message) and then loses focus, external insertions behave inconsistently and jump out of order:

1. The rich composer initializes `s.selection = [0, 0]` and `seenCaret = false` (`agents-plugin-tool/internal/wsdashboard/assets/capsules.js:28-31`). Focus/selection sets `seenCaret = true` and records `s.selection`; blur does not clear it (`capsules.js:174-176, 255-257`).
2. Shared capsule insertion (`insertCapsule` / `insertGeneric` at `capsules.js:318-321`, offset resolution at `agents-plugin-tool/internal/wsdashboard/assets/capsules-render.js:279-297`) selects `options.at`, else the live DOM caret when focused, else saved `s.selection` when `seenCaret === true`, and only otherwise falls back to end of text.
3. Whiteboard policy answers (`addChip` at `dashboard-composer.js:279-286`) bypass `s.selection` when blurred by explicitly passing `at: ctext.value.length` together with `preserveCaret: true`. Policy answers therefore append in click order, **but** `preserveCaret: true` keeps `s.selection` frozen at `[0, 0]` (`movedSelection` at `capsules.js:131-137` leaves offsets `<=` the append position unchanged).
4. Subsequent external insertions that omit `at` — topic notes (`dashboard-composer.js:208-224`), inline picks/consoles (`dashboard-composer-references.js:10-24`), panel/ticket/topic mentions (`dashboard-composer-references.js:27-68`), screen/window/frame captures (`dashboard-composer-selections.js:700-733`), and plain text/attachment markers reading `ctext.selectionStart`/`selectionEnd` (`dashboard-composer-images.js:153-192`, `dashboard-composer-textrefs.js:145-152`, `dashboard-composer-binfiles.js:366-373`) — read the frozen `[0, 0]` saved caret and jump **ahead of** all previously appended policy answers.
5. Meanwhile, selection/quote bundles (`putSelectionCapsule` at `dashboard-composer-selections.js:473-484`) force `at: ctext.value.length`, making unfocused insertion semantics diverge across capsule kinds.

## Decisions

- **(7276) Unify all external composer insertions to follow saved caret, always advance saved caret after insertion, and reset stale caret state on composer clear/send:**
  - Every external insertion path into the main composer — whiteboard policy answers (`addChip`), topic notes, panel/ticket/topic mentions, inline DOM/console picks, screen/window/frame captures, selection/quote bundles (`putSelectionCapsule`), and explorer/textref/binfile attachment markers — follows the same cursor rule: insert at the live caret when focused or the last saved caret when blurred (defaulting to end when no valid caret is active), and **always advance the saved caret (`s.selection`) to immediately after the inserted item** (never freezing `s.selection` behind the insertion via `preserveCaret` on unfocused appends).
  - Reset stale `seenCaret` / saved caret state whenever the composer content is cleared or sent so an empty unfocused composer cleanly accumulates consecutive external insertions at the end strictly in user click order.
  - Because clicking a toolbar capture button or whiteboard button inherently blurs the composer before insertion runs, preserving and advancing a valid mid-sentence caret ensures mid-sentence insertions land sequentially where the user placed the cursor.
  - **Rejected:**
    - `(b)` Unconditionally append to the end whenever blurred regardless of prior mid-sentence caret: breaks mid-sentence capture/mention insertion because clicking toolbar or whiteboard controls blurs the composer.
    - `(c)` Keep policy answers end-appending (while advancing saved caret to end) and leave other insertions on saved-caret tracking: retains split insertion rules between badge types.

## Constraints

- **Compatibility tier:** `T0` transparent (client-side classic dashboard composer JS assets only; no MCP schema, HTTP API, or on-disk persistence format changes).
- **Conventions:**
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md` (no new fixed sleeps or per-test timeout literals in JS/Playwright tests)
- **Out of scope:**
  - External-chat TypeScript composer (`agents-plugin-tool/frontend/src/ext-chat/composer.ts`) has no `insertCapsule` path and is untouched.
  - Standalone whiteboard popup / topic-reply-bar note textareas (`board-popup-composer-lifecycle.js`, `topic-reply-bar.js`) are untouched.
  - Session restore rehydration (`dashboard-composer-restore.js:50-58, 259-267`) and compact-host studio end-concatenation (`dashboard-composer-images.js:510-518`) must preserve existing restore/studio behavior without regression.
- **Scheduling:** Post-`v0.56.2` backlog per settled release cut decision `(7200)`.

## Phases

### Phase 1: Unify unfocused composer caret tracking, advancement, and clear/send reset

- **Goal:** Ensure all external composer insertions follow one consistent caret-tracking and caret-advancement contract so sequential unfocused insertions never jump back to index 0, while intentional mid-sentence blurred insertions stay at the user's cursor in order.
- **Required changes:**
  1. **Shared rich-editor caret lifecycle (`capsules.js`, `capsules-render.js`):**
     - Ensure programmatic insertion advances `s.selection` (and proxy `selectionStart`/`selectionEnd`) to immediately after the inserted capsule/text rather than freezing `s.selection` behind an unfocused insertion.
     - Reset stale `seenCaret` (or re-anchor saved selection cleanly) when the composer is cleared/emptied or sent so a freshly emptied unfocused composer does not retain a stale `[0, 0]` anchor against subsequent insertions.
     - Audit `preserveCaret` callers so unfocused external insertions no longer pin `s.selection` at `[0, 0]`.
  2. **Unify external insertion call sites:**
     - Whiteboard policy answers (`dashboard-composer.js:279-286`) and selection/quote bundles (`dashboard-composer-selections.js:473-484`): remove divergent `at: ctext.value.length` / frozen-caret special casing so they share the unified saved-caret follow + post-insert caret advance behavior.
     - Verify topic notes (`dashboard-composer.js:208-224`), inline picks/consoles (`dashboard-composer-references.js:10-24`), panel/ticket/topic mentions (`dashboard-composer-references.js:27-68`), screen/window/frame captures (`dashboard-composer-selections.js:700-733`), and plain text/attachment markers (`dashboard-composer-images.js:153-192`, `dashboard-composer-textrefs.js:145-152`, `dashboard-composer-binfiles.js:366-373`) all advance the saved caret past the newly inserted token/text and never jump to index 0 after earlier unfocused inserts.
     - Confirm `dashboard-composer-restore.js` rehydration and voice blurred insertion (`capsules.test.cjs:96-117, 474-501`) remain consistent with the unified contract.
- **Verification:**
  - Add automated Node unit tests (`capsules.test.cjs` / `composer-inline.test.cjs`) covering:
    1. Focus -> blur -> composer empty/cleared -> insert policy answer 1 -> policy answer 2 -> topic note -> mention -> pick/console -> capture -> attachment marker: assert strictly monotonic end-to-end order with no item jumping to index 0 and final caret positioned at end.
    2. Focus -> type "prefix suffix" -> place caret between words -> blur -> insert capture -> insert mention (and policy answer / topic note): assert each lands sequentially at the mid-sentence caret and advances the caret in order ("prefix [item1] [item2] suffix").
    3. Send/clear composer -> blur -> sequential external insertions start cleanly in order without stale pre-send caret offset.
    4. Existing `capsules.test.cjs`, `composer-inline.test.cjs`, `composer-md-ime-undo.test.cjs`, and `chat-wb-card-staged-empty.test.cjs` pass without regression.
  - Run fast frontend verification gate (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`, relevant `go test ./internal/frontendcontract/... ./internal/wsdashboard/...`).
