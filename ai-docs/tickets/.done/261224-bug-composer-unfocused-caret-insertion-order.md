---
title: 입력창 포커스 없을 때 응답·토픽노트·캡처 삽입 순서 및 커서 추종 버그
related:
  261224-refactor-split-dashboard-composer-core-wave2: "overlapping edit surface (ready, unlanded); if it lands first, dashboard-composer-selections.js L602..845 (incl. capture insertion :700-733) moves to dashboard-composer-selections-frames.js and dashboard-composer-delivery.js L1..468 (incl. send clear :438) moves to dashboard-composer-send.js"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 77e8f7dfbb9f10d3
sage-review-completeness-reviewed: 77e8f7dfbb9f10d3
completed: 2026-12-24
---

# Fix unfocused composer caret tracking and insertion order across external badges and captures

## Background

When the main dashboard composer has ever been focused (or cleared after sending a previous message) and then loses focus, external insertions behave inconsistently and jump out of order:

1. The rich composer initializes `s.selection = [0, 0]` and `seenCaret = false` (`agents-plugin-tool/internal/wsdashboard/assets/capsules.js:28-31`). Focus/selection sets `seenCaret = true` and records `s.selection`; blur does not clear it (`capsules.js:174-176, 255-257`). The proxy `value` setter (`capsules.js:170`) rewrites `s.text`/`s.ranges` only and never touches `s.selection`/`seenCaret`; no code path in `assets/` ever resets `seenCaret` to `false` after init (all writes: `capsules.js:29,174,176,255`, `capsules-render.js:66,104`).
2. Shared capsule insertion (`insertCapsule` / `insertGeneric` at `capsules.js:318-321`, offset resolution at `agents-plugin-tool/internal/wsdashboard/assets/capsules-render.js:279-297`) selects `options.at`, else the live DOM caret when focused, else saved `s.selection` when `seenCaret === true`, and only otherwise falls back to end of text.
3. Whiteboard policy answers (`addChip` at `dashboard-composer.js:279-286`) bypass `s.selection` when blurred by explicitly passing `at: ctext.value.length` together with `preserveCaret: true`. Policy answers therefore append in click order, **but** `preserveCaret: true` keeps `s.selection` frozen at `[0, 0]` (`movedSelection` at `capsules.js:131-137` leaves offsets `<=` the append position unchanged).
4. Subsequent external insertions that omit `at` — topic notes (`dashboard-composer.js:208-224`), inline picks/consoles (`dashboard-composer-references.js:10-24`), panel/ticket/topic mentions (`dashboard-composer-references.js:27-68`), screen/window/frame captures (`dashboard-composer-selections.js:700-733`), and plain text/attachment markers reading `ctext.selectionStart`/`selectionEnd` (`dashboard-composer-images.js:153-192`, `dashboard-composer-textrefs.js:145-152`, `dashboard-composer-binfiles.js:366-373`) — read the frozen `[0, 0]` saved caret and jump **ahead of** all previously appended policy answers.
5. Meanwhile, selection/quote bundles (`putSelectionCapsule` at `dashboard-composer-selections.js:475-484`, `insertCapsule("mention", …, {key, preserveCaret: !!keepFocus, at: ctext.value.length})` at `:483`) force `at: ctext.value.length`, making unfocused insertion semantics diverge across capsule kinds.
6. Composer send clears via `ctext.value = ""; grow(); clearMentions();` (`dashboard-composer-delivery.js:438`); other programmatic clears live at `dashboard-composer-exec.js:214` and `dashboard-composer-pickers.js:199,258,268,277,429`. None of them reset the saved caret, so the pre-send `s.selection` survives into the next draft.

## Decisions

- **(7276) Unify all external composer insertions to follow saved caret, always advance saved caret after insertion, and reset stale caret state on composer clear/send:**
  - Every external insertion path into the main composer — whiteboard policy answers (`addChip`), topic notes, panel/ticket/topic mentions, inline DOM/console picks, screen/window/frame captures, selection/quote bundles (`putSelectionCapsule`), and explorer/textref/binfile attachment markers — follows the same cursor rule: insert at the live caret when focused or the last saved caret when blurred (defaulting to end when no valid caret is active), and **always advance the saved caret (`s.selection`) to immediately after the inserted item** (never freezing `s.selection` behind the insertion via `preserveCaret` on unfocused appends).
  - Reset stale `seenCaret` / saved caret state whenever the composer content is cleared or sent so an empty unfocused composer cleanly accumulates consecutive external insertions at the end strictly in user click order.
  - Because clicking a toolbar capture button or whiteboard button inherently blurs the composer before insertion runs, preserving and advancing a valid mid-sentence caret ensures mid-sentence insertions land sequentially where the user placed the cursor.
  - **Rejected:**
    - `(b)` Unconditionally append to the end whenever blurred regardless of prior mid-sentence caret: breaks mid-sentence capture/mention insertion because clicking toolbar or whiteboard controls blurs the composer.
    - `(c)` Keep policy answers end-appending (while advancing saved caret to end) and leave other insertions on saved-caret tracking: retains split insertion rules between badge types.
- **(7321) (auto-confirmed, announced — confirmed consequence of (7276)) Rewrite the old end-append browser assertion:** `testdata/composer-inline.browser.cjs:75-83` asserts that blurred answer chips append at end "despite a stale caret" the user explicitly set to `0` (contract from `678e0dc673`). Under (7276) that caret is a valid saved caret, so the case is rewritten to assert sequential insertion at the saved caret, plus a cleared/sent-composer end-append case.

## Constraints

- **Compatibility tier:** `T0` transparent (client-side classic dashboard composer JS assets only; no MCP schema, HTTP API, or on-disk persistence format changes).
- **Conventions:**
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md` (no new fixed sleeps or per-test timeout literals in JS/Playwright tests)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Out of scope:**
  - External-chat TypeScript composer (`agents-plugin-tool/frontend/src/ext-chat/composer.ts`) has no `insertCapsule` path and is untouched.
  - Standalone whiteboard popup / topic-reply-bar note textareas (`agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer-lifecycle.js`, `agents-plugin-tool/internal/wswhiteboard/assets/topic-reply-bar.js`) are untouched.
  - Session restore rehydration (`dashboard-composer-restore.js:50-58, 259-267`) and compact-host studio end-concatenation (`dashboard-composer-images.js:510-518`) must preserve existing restore/studio behavior without regression.
- **Scheduling:** Post-`v0.56.2` backlog per settled release cut decision `(7200)`.

## Prior Decisions

- 678e0dc673 (2026-12-17, commit): "Fix: when the composer/editor is not focused, putChip() passes an explicit at offset at the current field text end so new answer chips append in click order after existing text." — bearing: contradiction-candidate (reversed by (7276); rejected option (b) covers the unconditional blurred end-append; asserted by `testdata/composer-inline.browser.cjs:75-83`)
- 678e0dc673 (2026-12-17, commit): "Rejected: editing capsules.js or adding a public API to distinguish intentional remembered carets (out of scope / would exceed the 2-file gate)" — bearing: constrains
- 5b9057b13c (2026-12-24, commit): "capsules.js (61,087 B) -> capsules-helpers.js (19,716 B, window.__WsCapsulesHelpers), capsules-render.js (19,230 B, window.__WsCapsulesRender factory with explicit per-instance context" — bearing: supports
- 261224-refactor-split-dashboard-composer-core-wave2 (2026-12-24, Decisions): "Split the 4 files verbatim into 9 adjacent LF-only fragments (2 + 2 + 3 + 2, each strictly <= 30,720 B)" — bearing: constrains
- c4a488d6b7 (2026-11-21, commit): "Board answer and topic-note controls synchronize with atomic editor deletion, while local drafts and held returns retain capsule metadata." — bearing: constrains
- 56a38cad32 (2026-11-15, commit): "owner 885=c locks composer around caret-anchored capsule" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/capsules.js, assets/capsules-render.js, assets/dashboard-composer.js, assets/dashboard-composer-selections.js, assets/dashboard-composer-delivery.js send clear :438, plus call-site audits in -references/-images/-textrefs/-binfiles/-restore and testdata suites |
| scope.surface | internal | ctext.wsc insertCapsule/upsert options {key, at, preserveCaret} are dashboard-internal JS; no MCP, HTTP, or Go symbol |
| scope.new_public_symbol | no | ticket requires behavior change only; none named |
| scope.new_type_contract | no | none; existing wsc options contract reused (fakes at testdata/composer-inline.test.cjs:15, testdata/chat-wb-card-staged-empty.test.cjs:588, topicnote_chip_test.go:182, frontend-voice-input-badge.test.js:307) |
| scope.test_surface | existing | testdata/capsules.test.cjs via TestInlineCapsulesBehavior capsules_heavy_test.go:10; testdata/composer-inline.test.cjs via TestComposerInlineWireAndHelpers capsules_heavy_test.go:26; testdata/composer-inline.browser.cjs via TestComposerInlineBrowser capsules_browser_test.go:34 |
| complexity.reuse_points | confirmed | insertGeneric capsules-render.js:279-297 offset resolution and movedSelection capsules.js:131-137 are the single shared insertion path for all capsule kinds |
| complexity.side_effect_risk | moderate | insertGeneric selection change also drives upsert-miss capsules.js:321, restore rehydration dashboard-composer-restore.js:50-58, voice PTT commitFinal capsules.test.cjs:496-501, and holdSync draft paths selections.js:717-718 binfiles.js:369 |
| risk.correctness | moderate | caret ordering across 10+ insertion call sites; existing browser assertion composer-inline.browser.cjs:82 encodes the old end-append contract |
| risk.fit | low | single shared insertion helper already resolves at/focused/seenCaret/end in one place capsules-render.js:286 |
| risk.test | moderate | composer-inline.test.cjs fake wsc at :15 only records options and does not exercise real caret; real-caret coverage lives in capsules.test.cjs and the browser suite |
| risk.security_or_contract | low | T0 client-side JS only; no wire, schema, or persistence change |

## Phases

### Phase 1: Unify unfocused composer caret tracking, advancement, and clear/send reset

- **Goal:** Ensure all external composer insertions follow one consistent caret-tracking and caret-advancement contract so sequential unfocused insertions never jump back to index 0, while intentional mid-sentence blurred insertions stay at the user's cursor in order.
- **Required changes:**
  1. **Shared rich-editor caret lifecycle (`capsules.js`, `capsules-render.js`):**
     - Ensure programmatic insertion advances `s.selection` (and proxy `selectionStart`/`selectionEnd`) to immediately after the inserted capsule/text rather than freezing `s.selection` behind an unfocused insertion.
     - Reset stale `seenCaret` (or re-anchor saved selection cleanly) when the composer is cleared/emptied or sent so a freshly emptied unfocused composer does not retain a stale `[0, 0]` anchor against subsequent insertions.
     - Audit `preserveCaret` callers so unfocused external insertions no longer pin `s.selection` at `[0, 0]`.
  2. **Unify external insertion call sites:**
     - Whiteboard policy answers (`dashboard-composer.js:279-286`) and selection/quote bundles (`dashboard-composer-selections.js:475-484`): remove divergent `at: ctext.value.length` / frozen-caret special casing so they share the unified saved-caret follow + post-insert caret advance behavior.
     - Verify topic notes (`dashboard-composer.js:208-224`), inline picks/consoles (`dashboard-composer-references.js:10-24`), panel/ticket/topic mentions (`dashboard-composer-references.js:27-68`), screen/window/frame captures (`dashboard-composer-selections.js:700-733`), and plain text/attachment markers (`dashboard-composer-images.js:153-192`, `dashboard-composer-textrefs.js:145-152`, `dashboard-composer-binfiles.js:366-373`) all advance the saved caret past the newly inserted token/text and never jump to index 0 after earlier unfocused inserts.
     - Confirm `dashboard-composer-restore.js` rehydration and voice blurred insertion (`testdata/capsules.test.cjs:96-117, 474-501`) remain consistent with the unified contract.
     - Reset the saved caret on the send clear path (`dashboard-composer-delivery.js:438`) and the other programmatic clears (`dashboard-composer-exec.js:214`, `dashboard-composer-pickers.js:199,258,268,277,429`), or centrally where the rich editor observes `s.text` becoming empty.
- **Verification:**
  - Add automated Node unit tests (`agents-plugin-tool/internal/wsdashboard/testdata/capsules.test.cjs` / `testdata/composer-inline.test.cjs`; note `composer-inline.test.cjs:15` uses a fake `wsc` that only records options, so real caret assertions belong in `capsules.test.cjs`) covering:
    1. Focus -> blur -> composer empty/cleared -> insert policy answer 1 -> policy answer 2 -> topic note -> mention -> pick/console -> capture -> attachment marker: assert strictly monotonic end-to-end order with no item jumping to index 0 and final caret positioned at end.
    2. Focus -> type "prefix suffix" -> place caret between words -> blur -> insert capture -> insert mention (and policy answer / topic note): assert each lands sequentially at the mid-sentence caret and advances the caret in order ("prefix [item1] [item2] suffix").
    3. Send/clear composer -> blur -> sequential external insertions start cleanly in order without stale pre-send caret offset.
    4. Existing `capsules.test.cjs`, `composer-inline.test.cjs`, `composer-md-ime-undo.test.cjs`, and `chat-wb-card-staged-empty.test.cjs` (all under `testdata/`) pass without regression.
    5. **(7321) Update the existing browser assertion** `testdata/composer-inline.browser.cjs:75-83` ("unfocused answer clicks append in click order despite a stale caret", introduced by `678e0dc673`): under (7276) a caret the user explicitly placed at `0` before blurring is a valid saved caret, so `(52)`/`(53)` land sequentially at that caret. Rewrite the case to assert the unified contract and add the cleared/sent-composer end-append case; run `go test -tags browser -run TestComposerInlineBrowser ./internal/wsdashboard/` (`capsules_browser_test.go:34`).
  - Run fast frontend verification gate from `agents-plugin-tool/` (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`, relevant `go test ./internal/frontendcontract/... ./internal/wsdashboard/...`).

### Result (5298afd352) - 2026-12-24

- **Landed** (`66d8f6935c` fix and `5298afd352` review repair, range `8547f3e9eb..5298afd352`):
  - Every external composer insertion now follows the saved caret and advances it past the inserted item. The editor uses the live caret when focused, the saved caret when blurred, and the end when no caret has been remembered.
  - `capsules-render.js` `insertGeneric`: `preserveCaret` now means only "do not focus". A remembered caret is kept only for explicit-offset `preserveCaret` inserts (`kept = focused ? offsets() : s.selection`, gated on `seenCaret`). Caret advancement is decoupled from `field.focus()`.
  - `capsules.js`: the selection starts at the end of the initial value. The `value` setter clears `seenCaret` when the value is set to `''` and tracks the end while no caret is remembered. This single reset covers send, exec, pickers, drafts-store and session-reset clears, so no per-site edits were needed.
  - `dashboard-composer.js` `putChip` and `dashboard-composer-selections.js` `putSelectionCapsule` drop the forced blurred end-append (this reverses `678e0dc673`). Each takes an optional trailing `at`, used only by restore.
  - `dashboard-composer-restore.js` `restoreHeld` passes an explicit end offset when the composer is blurred, so blurred restore placement is unchanged. It passes `undefined` when focused, so a focused restore now follows `chipOrder` at the live caret and advances it. This is a deliberate behavior change under (7276). Restored bundles always pass the end offset.
  - Untouched: compact-host studio concatenation (`dashboard-composer-images.js:517`), the ext-chat composer, the whiteboard popup and the topic-reply-bar.
- **Tests:**
  - New `testdata/capsules-caret-cases.cjs` (cases 1-6, hooked from `capsules.test.cjs`) drives real `WsCapsules` editors. On base HEAD, case 1 fails with the inserts in reverse order at index 0.
  - `testdata/composer-inline.browser.cjs` is rewritten per (7321). It checks that (52)/(53) land in order at saved caret 0, that the focused click caret is answer end + 1, and that a cleared composer does not split `next draft `.
- **Verification at `5298afd352`:**
  - Node suites `capsules`, `composer-inline`, `composer-md-ime-undo` and `chat-wb-card-staged-empty` all exit 0.
  - Browser tests (durable Playwright env) all PASS: `TestInlineCapsulesBrowserWrapping`, `TestComposerInlineBrowser`, `TestComposerCaptureBrowser`, `TestOutboxBubbleInlineHydrationParityNode`, `TestInlineCapsulesRealDashboardBrowser`, `TestSelectionCapsuleBrowser`.
  - `go test ./internal/wsdashboard -timeout 25m` ok (1002 s; the default 10m timeout is too short for this package). `go test ./internal/frontendcontract` ok.
  - `generate-package-assets.py --check` exits 0. `npm run --prefix frontend verify` exits 0 (fail 0, 0 warnings).
- **Review:** full, four `:large` lenses over two rounds. Round 2 covered `8547f3e9eb..5298afd352`: correctness, fit and performance clean; test clean with 4 open Minors, all test coverage, none blocking.
- **File sizes:** `capsules.js` 27466 B, `capsules-render.js` 19611 B, `dashboard-composer-selections.js` 28269 B, `dashboard-composer-restore.js` 17038 B. `dashboard-composer.js` is 31766 B; it was already over the 30720 B soft limit before this change and shrank from 31905 B.
