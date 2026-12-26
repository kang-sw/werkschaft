---
title: "입력창: 보내기 키를 조합키로 두면 Enter 한 번에 줄바꿈이 두 번 들어감"
related:
  261226-bug-footer-left-right-overlap-narrow-breakpoints: landed on develop (2f49422528, .done/); unblocked TestSettingsAndEmptyRootBrowser up to the composer assertion at testdata/settings-root.browser.cjs:480 (no blocked-by needed)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cd56f4c3881eb59a
sage-review-completeness-reviewed: cd56f4c3881eb59a
promoted: 2026-12-27
completed: 2026-12-27
---

# One Enter in the composer stores two newlines in modifier-send mode

## Background

When the dashboard is set to send with a modifier key plus Enter (`inputMode === "mod"`), a plain Enter inserts a line break. At the end of the text, one Enter stores two newlines: `abc` becomes `abc\n\n` instead of `abc\n`.

`TestSettingsAndEmptyRootBrowser` (`settings_browser_test.go:17-19`, fixture invoked at `:40-48`) catches this in its strict composer assertion: `assert.equal(await textarea.inputValue(), 'Actual send-key mode\n')`. Previously, the test stopped earlier at the footer overlap matrix and never reached the composer block, so the bug stayed hidden. The footer fix (`261226-bug-footer-left-right-overlap-narrow-breakpoints`) has landed on `develop` (`2f49422528`, `.done/`); on current `develop` (`e2ba257c88`), the composer assertion sits at `testdata/settings-root.browser.cjs:480` (preceded by `box.fill('Actual send-key mode')` at `:478` and `box.press('Enter')` at `:479`) and is the only remaining red assertion in that test. The footer worker reproduced it with real typing on `86d74e5a4d`; its branch changed no composer source or assertion line.

Paths are under `agents-plugin-tool/` (and composer assets are under `internal/wsdashboard/assets/`).

### Proven from code

- **Composer mount and backing field:** `internal/wsdashboard/assets/dashboard.tmpl:79` renders `<textarea id="ctext">`. `dashboard-composer.js:7-8` attaches `window.WsCapsules.attach(ctext)` (`capsules.js:51-70, 408-414`), which creates sibling contenteditable `<div class="wsc-editor">`, hides `#ctext` as `.wsc-backing`, and overrides `field.value` (`capsules.js:169-175`) to return logical state `s.text` (not `editor.innerText`). `dashboard-composer-pickers.js:479-521` attaches `window.WsInput.attach(ctext, { managedKeydown: true, features: { markdown: true, capsules: true, ... } })`, wiring `window.WsMdEditor` (`ws-input.js:163-178`, `md-editor.js`) onto `.wsc-editor` and skipping `WsInput`'s own `keydown`/`beforeinput` listeners (`ws-input.js:534-537`). (`frontend/src/ext-chat/composer.ts` is a separate `<textarea>` composer unrelated to `#ctext`.)
- **Plain Enter insertion in modifier-send mode:**
  - `effectiveInputMode()` returns `"mod"` when `inputMode === "mod"` or `autoMultiline` is active (`dashboard-layout-answers.js:91-101`).
  - On a physical `Enter` in `.wsc-editor`, `capsules.js:226-240` calls `e.stopPropagation()` and dispatches a synthetic cancelable `keydown` to `#ctext`.
  - `dashboard-composer-keyboard.js:80-145` handles `#ctext` `keydown`, returning early for `defaultPrevented`, `isComposing`, or `keyCode === 229` (`:86`). For plain Enter in `"mod"` mode (`isSend === false`), outside `bangMode()`, `:121` calls `e.preventDefault()` — which makes `capsules.js:239` cancel the native Enter and skip `capsules.js:252-254`'s `insertPlain("\n")`. For ordinary non-list text, `:138-143` computes `insertion = "\n" + nindent + nnext` (`"\n"` for `"abc"`) and calls `editText(na, nb, "\n")` -> `editField(ctext, start, end, "\n")` (`dashboard-composer-images.js:158-174`).
  - `editField` focuses `.wsc-editor`, calls `ctext.setSelectionRange(start, end)`, and runs `doc.execCommand("insertText", false, "\n")` (`:164`), falling back to `setRangeText` + synthetic `input` only if `execCommand` returns `false`.
  - In `bangMode()` (`dashboard-composer-keyboard.js:120`) or standalone `WsCapsules` / non-`managedKeydown` `WsInput` (`keymap: "mod-send"`, `ws-input.js:354-366`), Enter falls through to `capsules.js:252-254` (`insertPlain("\n")` at `:138-143`), which also calls `doc.execCommand("insertText", false, "\n")`.
- **Dual DOM readers and live Markdown rendering:**
  - When `.wsc-editor` fires `input`, `capsules.js:190-204` calls `read(editor)` (`capsules-render.js:17-61`) to derive `s.text` and `s.ranges` from DOM nodes (`Text`, `<br>`, `[data-wsc-kind]`, `DIV`/`P` boundaries) and dispatches `input` on `#ctext`.
  - `md-editor.js:193-248` (`readEditorDom()`) carries a **second copy** of the canonical DOM reader with the same trailing-`<br>` rule at `:228`. It feeds `readSelectionOffsets()` (`:355-365`), which `reconcile()` uses to save and restore the caret (`:667`, `:689-694`) and `captureSnapshot()` uses for managed undo/redo selection offsets (`:404-407`).
  - `md-editor.js:598-627` renders lines inside `<span class="wsmd-line">` wrappers separated by `\n` text nodes, appending a trailing `<br>` directly under `editorEl` when `text` ends with `\n` (`:620-622`).
  - Both `capsules-render.js:41-45` and `md-editor.js:227-232` omit a trailing `<br>` as caret filler **only** when `!nextMeaningful(n) && (n.parentNode === root || /^(DIV|P)$/.test(n.parentNode.nodeName))`. A trailing `<br>` inside an inline wrapper (such as `<span class="wsmd-line">`) or followed by another meaningful node is not exempted and emits `"\n"`.
- **Text read-back for draft and send:**
  - **Draft:** `readDraft()` (`dashboard-drafts-store.js:474-506`) stores raw `prefix + ctext.value` (no trailing-newline trimming); `restoreDraft()` writes back to `ctext.value` (`dashboard-drafts-recovery.js:299-304, 349-364`).
  - **Send:** `inlineSend()` (`dashboard-composer-send.js:160-200`, trim at `:199`) and `sendMessageNow()` (`dashboard-composer-send.js:358-363`, trim at `:362`) read `ctext.value` / `sendText()` (`dashboard-composer-pickers.js:72-82`) and intentionally apply `.replace(/^(?:[ \t]*\r?\n)+|\s+$/g, "")` (preserving line-1 indentation and internal blank lines while stripping leading blank-line runs and trailing whitespace/newlines per `00d1c5321d`). `!` shell commands (`cexecSend()` in `dashboard-composer-exec.js:225-244`) send raw `ctext.value`.
- **Existing test coverage:**
  - Browser fixtures (`internal/wsdashboard/`): `settings_browser_test.go:17-19` (`testdata/settings-root.browser.cjs:480` on `develop` `e2ba257c88`), `testdata/draft-recovery.browser.cjs` (`TestDashboardDraftRecoveryBrowser`, full dashboard page), `testdata/selection-note.browser.cjs` (`TestSelectionNoteBrowser`), `testdata/composer-pending-nav.browser.cjs`, `composer_placeholder_browser_test.go`, `composer_outbox_browser_test.go`, and `testdata/composer-inline.browser.cjs` (`TestComposerInlineBrowser`, standalone `capsules.js` harness without `WsMdEditor` or `dashboard-composer-keyboard.js`).
  - Node unit/DOM harnesses (`internal/wsdashboard/testdata/`): `capsules.test.cjs` (`:218-281` holds the existing caret-filler and phantom-newline regressions for `read()`), `composer-multiline.test.cjs` (`:262-286` mocks browser newline insertion via `setValueAndInput`, not real Chromium `execCommand("insertText", false, "\n")`), `composer-md-render.test.cjs`, `composer-md-ime-undo.test.cjs`, `composer-indent-highlight.test.cjs`, `ws-input.test.cjs`, `draft-merge.test.cjs`, `draft-swap.test.cjs`.

### Not proven from code (worker must reproduce first)

- The exact DOM tree Chromium creates when `doc.execCommand("insertText", false, "\n")` executes at the end of `abc` inside `.wsc-editor` (for example, whether Chromium inserts `<br><br>` inside `<span class="wsmd-line">` bypassing the `root`/`DIV`/`P` check in `capsules-render.js:43` and `md-editor.js:228`, inserts `\n` plus `<br>`, splits a wrapper, or fires a second insertion/input cycle).
- Whether the same double-newline reproduces for `Shift+Enter` in plain-Enter-sends mode, in `bangMode()` (`capsules.js:252-254` `insertPlain("\n")`), and in non-`managedKeydown` `WsInput` surfaces (`keymap: "mod-send"` such as memo or board-popup editors that share `WsCapsules` and `WsMdEditor`).
- How `WsMdEditor.reconcile()` (`md-editor.js:629+`), `readSelectionOffsets()`, and managed undo/redo snapshots behave across one Enter, two consecutive Enters, mid-text Enter, and empty-composer Enter in headless Chromium.

## Decisions

- `(8605)` [technical, confirmed] Fix the place where the newline is added or read twice over trimming trailing newlines when the message is sent or stored — trimming would delete blank lines the user typed in drafts/composer state and would leave `ctext.value` and the draft wrong.
  - Rejected: trimming trailing newlines when the message is sent or stored.
- `(8606)` [announced, confirmed] No compatibility change: drafts and messages keep their format, and old drafts with an extra newline stay as they are.
- Compatibility tier: **T0** against `v0.56.2`. Changes are confined to embedded frontend composer JS and tests; no MCP, HTTP route, store schema, or manifest changes.
- `(8608)` [announced, auto-confirmed] Keep existing send-time whitespace normalization (`00d1c5321d`, `dashboard-composer-send.js:199,362`): `inlineSend()` and `sendMessageNow()` continue stripping leading blank-line runs and trailing whitespace (`replace(/^(?:[ \t]*\r?\n)+|\s+$/g, "")`) while preserving line-1 indentation and internal blank lines; user-typed trailing blank lines survive verbatim in `ctext.value`, restored drafts (`readDraft()`), and `!` shell sends (`cexecSend()`).
  - Rejected: removing `00d1c5321d`'s send-time trailing-whitespace trim.

## Constraints

- Blank lines that the user typed on purpose must survive in the composer (`ctext.value`) and restored drafts — including trailing blank lines at the end of the text — and internal blank lines must survive in sent messages (normal send-time trimming of leading blank-line runs and trailing whitespace per `00d1c5321d` stays unchanged).
- **Dual-reader parity:** any change to DOM read / trailing-`<br>` rules must land in **both** `capsules-render.js:17-61` (`read()`) and `md-editor.js:193-248` (`readEditorDom()`), with a deterministic parity test exercising the same DOM and selection endpoints across both readers so caret restoration (`reconcile()`) and undo snapshots (`captureSnapshot()`) never diverge from `ctext.value`.
- Behavior in plain-Enter-sends mode, pasted text, Korean/CJK IME composition, undo/redo, and lists or code blocks in the composer must not regress; any Enter path that shares `editField()` or `insertPlain()` (`Shift+Enter`, `bangMode()`, non-`managedKeydown` `WsInput` `mod-send` editors) and reproduces the bug must also store one newline per Enter.
- The assertion in `testdata/settings-root.browser.cjs:480` (`assert.equal(await textarea.inputValue(), 'Actual send-key mode\n')`) stays strict. Base implementation on current `develop` (post-`2f49422528`, where the footer overlap fix is already landed).
- Keep edited fragments already under 30 KiB (`capsules.js`, `capsules-render.js`, `dashboard-composer-keyboard.js`, etc.) within the `<=30 KiB` split discipline (`5b9057b13c`) and classic-JS IIFE/fragment conventions; files already over 30 KiB (`md-editor.js`, 34,361 B) need no split here and should avoid needless growth.
- JS and Playwright waits are condition-based only; use headless Playwright only on macOS.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 5b9057b13c (2026-12-24, commit): "capsules-render.js (19,230 B, window.__WsCapsulesRender factory with explicit per-instance context for noncontiguous render/overlay closure)" — bearing: constrains
- c10a1e22af (2026-12-03, commit): "Compose the structural edit and reindexing in memory, map both selection endpoints over digit changes, and trim one minimal replacement bounded by the list block." — bearing: constrains
- 8345b07a32 (2026-11-26, commit): "Used strictly inline/line-level <span> wrappers plus real newline text nodes (with trailing <br> on trailing newline) and preserved existing [data-wsc-kind] .wsc-capsule DOM nodes, avoiding DIV/P/HR/TABLE" — bearing: constrains
- b5e02c7362 (2026-11-26, commit): "Native Enter is prevented in both normal mode (dashboard-composer-keyboard.js -> editField) and ! bang / standalone WsCapsules mode (capsules.js -> insertPlain)" — bearing: constrains
- 00d1c5321d (2026-11-25, commit): "replacing .trim() in inlineSend()/sendMessage() fallback with .replace(/^(?:[ \t]*\r?\n)+|\s+$/g, \"\") while keeping whitespace-only sends blocked" — bearing: constrains
- b35bb43d0d (2026-11-15, commit): "Preserve one boundary for every adjacent native block, including interior/leading/repeated empty blocks; a trailing BR remains a native caret filler rather than a phantom extra line." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsdashboard/assets/ composer JS (capsules-render.js, md-editor.js, capsules.js, dashboard-composer-keyboard.js, dashboard-composer-images.js) plus testdata/ composer unit and browser tests |
| scope.surface | internal | dashboard composer contenteditable DOM/event handling inside embedded wsdashboard JS assets; no MCP, HTTP route, store, or wire surface |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | T0; no wire, store, or manifest contract change |
| scope.test_surface | existing | settings_browser_test.go:17, testdata/settings-root.browser.cjs:480, testdata/capsules.test.cjs:218-281, testdata/composer-multiline.test.cjs, testdata/composer-md-render.test.cjs, testdata/composer-md-ime-undo.test.cjs, testdata/composer-indent-highlight.test.cjs, testdata/ws-input.test.cjs, testdata/draft-recovery.browser.cjs |
| complexity.reuse_points | confirmed | editField dashboard-composer-images.js:158-174, insertPlain capsules.js:138-143, read capsules-render.js:17-61, readEditorDom md-editor.js:193-248, render md-editor.js:598-627, readDraft dashboard-drafts-store.js:474-506 |
| complexity.side_effect_risk | moderate | capsules.js, capsules-render.js, and md-editor.js are shared across #ctext and other WsInput surfaces and interact with IME composition, paste, undo/redo, lists, and caret offsets |
| risk.correctness | moderate | exact Chromium DOM mutation under execCommand insertText with WsMdEditor spans is not proven statically and must be reproduced first; any read-rule fix must keep capsules-render.js and md-editor.js in parity without regressing blank lines, IME, paste, undo, or list continuation |
| risk.fit | low | localized to dashboard composer Enter/read/render layer; 261226-bug-footer-left-right-overlap-narrow-breakpoints already landed on develop (2f49422528) |
| risk.test | moderate | existing Node harness tests mock browser newline insertion, so real headless Chromium repro is required alongside deterministic reader-parity unit tests |
| risk.security_or_contract | low | T0 client-only composer input/read bug fix; no auth, MCP, storage schema, or wire protocol change |

## Phases

### Phase 1: Store one newline per Enter

Reproduce first in headless Chromium on current `develop` (inspecting the live `.wsc-editor` DOM, `ctext.value`, and selection offsets on `Enter` in modifier-send mode, plus checking `Shift+Enter`, `bangMode()`, and non-`managedKeydown` `WsInput` `mod-send` editors), identify the exact root cause, fix it at the insertion or dual DOM read-back site (`capsules-render.js` and `md-editor.js`) per `(8605)`, and add regression coverage.

Acceptance:

- In modifier-send mode, one plain Enter at the end of `abc` stores `abc\n`; two consecutive Enters store `abc\n\n`; Enter in the middle of the text (e.g., between `ab` and `c`) and in an empty composer each store one newline, with matching caret and undo/redo selection offsets.
- Each sibling Enter path that reproduces the double-newline bug (`Shift+Enter` in plain-Enter-sends mode, `bangMode()` via `insertPlain()`, and non-`managedKeydown` `WsInput` `mod-send` editors) likewise stores one newline per Enter.
- If the fix changes DOM read / trailing-`<br>` rules, `capsules-render.js` (`read()`) and `md-editor.js` (`readEditorDom()`) stay in exact parity for text and selection endpoints, verified by a shared deterministic DOM parity test.
- The restored draft (`readDraft()` / `restoreDraft()`) matches the exact typed text including trailing newlines/blank lines; the sent message preserves internal blank lines and matches typed text under existing send-time normalization (`00d1c5321d`, `(8608)`).
- Plain-Enter-sends mode, paste, Korean/CJK IME composition, undo/redo, and list/code-block editing keep working without regressions.
- `TestSettingsAndEmptyRootBrowser` passes unconditionally on current `develop`, including the strict assertion at `testdata/settings-root.browser.cjs:480` (`Actual send-key mode\n`) and all steps after it.

Verification (run from `agents-plugin-tool/`):

- Focused headless Chromium regression test (failing before the fix, passing after) on a real dashboard page fixture (extending `testdata/draft-recovery.browser.cjs` or a new real-page composer browser fixture — not `composer-inline.browser.cjs`, which omits `WsMdEditor` and `dashboard-composer-keyboard.js`) covering modifier-send Enter at end-of-text (1× and 2×), mid-text, empty composer, draft save/restore, send, and any reproduced sibling Enter paths (`Shift+Enter`, `bangMode()`, `WsInput` `mod-send`).
- Pure-Node composer unit/DOM harnesses: `node --test internal/wsdashboard/testdata/capsules.test.cjs internal/wsdashboard/testdata/composer-multiline.test.cjs internal/wsdashboard/testdata/composer-md-render.test.cjs internal/wsdashboard/testdata/composer-md-ime-undo.test.cjs internal/wsdashboard/testdata/composer-indent-highlight.test.cjs internal/wsdashboard/testdata/ws-input.test.cjs` (including deterministic DOM/endpoint regressions in `capsules.test.cjs` and `md-editor` parity coverage for the reproduced root cause).
- Targeted Go browser tests: `go test -tags browser -run '^(TestSettingsAndEmptyRootBrowser|TestDashboardDraftRecoveryBrowser|TestComposerInlineBrowser)$' ./internal/wsdashboard` (plus any new Go browser test added), and `go test -tags browser -run '^TestSelectionNoteBrowser$' ./internal/wsdashboard` (pre-existing red on `develop` per `5cc18185d4` / `261227-chore-browser-test-stale-expectations-and-fixtures` Phase 2 — only needs no new failure vs the `develop` baseline until that ticket lands).

### Result (4b8575ab) - 2026-12-27

- **Root cause & intermittency condition (reproduced in headless Chromium on base `b7c65926c4`):**
  - Intermittency depends deterministically on whether `WsMdEditor`'s rAF `reconcile()` has already rewritten `.wsc-editor` into `<span class="wsmd-line">` wrappers when `document.execCommand("insertText", false, "\n")` runs.
  - Before rAF (`waitRaf=false`): 5/5 `'abc\n'` (`#text("abc"), DIV > BR`).
  - After rAF (`waitRaf=true`): 5/5 `'abc\n\n'` (`SPAN.wsmd-line > #text("abc"), DIV > SPAN.wsmd-line > BR`; styled lines clone deeper wrappers, e.g., `DIV > SPAN.wsmd-line > SPAN.wsmd-marker > BR`).
  - Both canonical DOM readers (`capsules-render.js` `read()` and `md-editor.js` `readEditorDom()`) previously exempted a trailing `<br>` as native caret filler only when its direct parent was `root`, `DIV`, or `P`, so the cloned `SPAN` inside the new `DIV` caused a second `"\n"`.
  - Capsule-end caveat: pressing Enter directly after a `contenteditable="false"` capsule at line end inserts a single `<br>` directly inside a root-level `SPAN.wsmd-line` with no `DIV`, so inline-ancestor unwrapping must stop at an enclosing `DIV`/`P` block and never cross a root-level `SPAN`.
- **Changes landed (`b7c65926c4..4b8575abad`):**
  - `c105c94e`: Added identical `isTrailingFillerBr(node, root)` helpers and updated the `BR` branch (including filler-`<br>` endpoint offset handling) in both `agents-plugin-tool/internal/wsdashboard/assets/capsules-render.js` (`22,158 B <= 30 KiB`) and `agents-plugin-tool/internal/wsdashboard/assets/md-editor.js`, keeping dual-reader parity, plus deterministic unit regressions in `testdata/capsules.test.cjs` and dual-reader text/caret parity tests in `testdata/composer-md-render.test.cjs`.
  - `4b8575ab`: Added real-page headless Chromium regression test `TestComposerEnterNewlineBrowser` (`agents-plugin-tool/internal/wsdashboard/composer_enter_browser_test.go` and `testdata/composer-enter.browser.cjs`) forcing `span.wsmd-line` before Enter with condition-based waits across modifier-send 1×/2× Enter, rapid 2× Enter, styled lines, mid-text, empty composer, undo/redo, draft save/restore (trailing blank lines preserved), send normalization (`00d1c5321d`, `(8608)`), `!` shell mode raw send, `Shift+Enter` + plain Enter in enter-send mode, and standalone `WsInput` `mod-send`. `testdata/settings-root.browser.cjs:480` is untouched.
- **Verification (Mac, headless Chromium, `env -u GOTMPDIR`):**
  - `go test -v -count=1 -tags browser -run '^(TestSettingsAndEmptyRootBrowser|TestDashboardDraftRecoveryBrowser|TestComposerInlineBrowser|TestComposerEnterNewlineBrowser)$' ./internal/wsdashboard`: PASS (all 4 green, including `settings-root.browser.cjs:480` in both `Storage denied` and `Storage writes`).
  - `node --test internal/wsdashboard/testdata/capsules.test.cjs internal/wsdashboard/testdata/composer-md-render.test.cjs internal/wsdashboard/testdata/composer-md-ime-undo.test.cjs internal/wsdashboard/testdata/ws-input.test.cjs`: PASS (38/38).
  - `node --test internal/wsdashboard/testdata/composer-multiline.test.cjs internal/wsdashboard/testdata/composer-indent-highlight.test.cjs`: 31/33 pass; 2 pre-existing failures reproduced identically on base `b7c65926c4` before any edits (input for `261213-chore-wire-pure-node-dashboard-tests-into-verify`):
    - `composer-multiline.test.cjs:552` (`template and CSS follow Variant B with footer attachment and sibling send buttons`): `dashboard.tmpl` markup regex mismatch.
    - `composer-indent-highlight.test.cjs:276` (`inlineSend and sendMessage fallback preserve line-1 leading indent while stripping blank lines and blocking whitespace-only`): `ReferenceError: composerWindowSendError is not defined` at `sendMessageNow` (`:281`).
  - `npm run --prefix frontend verify`: PASS (including `TestFrontendSourceContract|TestJSTestwaitRatchet`).
  - `go test -count=1 ./internal/frontendcontract/...`: PASS.
  - `go test -count=1 -run '^TestWindowsTestStaticGuards$' ./internal/wstestutil`: PASS.
  - `TestSelectionNoteBrowser` omitted (pre-existing red on `develop` per `5cc18185d4`); `TestScriptLineStartMetadata` omitted (known red on `develop`, separate ticket).
- **Review (`lite`, `b7c65926c4..4b8575abad`):**
  - `code-review-lite` (tier `medium`): clean with 3 minor notes (no Critical/Important, no escalation signal, receipt recorded).
  - `code-review-performance:medium` (tier `medium`): clean (no Critical/Important, no escalation signal, receipt recorded).
- **Decisions / Compatibility:**
  - T0 against `v0.56.2` (client-only embedded JS assets and tests; `(8605)`, `(8606)`, `(8608)` honored).
  - Forward note for `261213-chore-wire-pure-node-dashboard-tests-into-verify`: `composer-multiline.test.cjs:552` (`dashboard.tmpl` Variant B regex) and `composer-indent-highlight.test.cjs:281` (`composerWindowSendError` missing from VM sandbox) are currently red on `develop` `b7c65926c4` and will need updating when wiring those Node suites into verify.
