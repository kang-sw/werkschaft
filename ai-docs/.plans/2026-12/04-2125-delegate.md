# Delegate Plan: Fix Voice PTT Spacebar Hold Scrolling Main Panel

## Outcome
Prevent Chromium/Electron from scrolling the main conversation or board panel when holding Spacebar for push-to-talk (PTT) voice input, specifically after the 500ms hold delay activates recording and locks/disables the focused composer.

## Root Cause (Verified in Source)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js:549-557` suppresses Space/IME repeat `keydown` events while `armed || active`, but `:685` attaches `keydown` listeners only on `ctext` and `ctext.wsc.editor` (bubble phase).
- When the 500ms hold timer fires and recording begins (`dashboard-voice.js:851-857`), `dashboard-voice-ptt.js:742-745` sets `ctext.disabled = true` and `ctext.wsc.editor.setAttribute("contenteditable", "false")`, causing focus loss (`:639-644`).
- While `doc` has a `keyup` listener (`:688`), it has no global capture-phase `keydown` listener. Subsequent Spacebar key repeats after focus leaves the disabled editor target `document.body` or another ancestor outside the two bound elements, bypassing PTT repeat cancellation and invoking Chromium's default Spacebar scroll on `.convo` (`dashboard-layout.css:95`) or `.bcol`.

## Input & Target Paths
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js` (inspect only if needed)
- `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js`
- `ai-docs/manuals/testing.md` (read before editing any Go tests if touched)

## Constraints & Requirements
- Add a document/window **capture-phase** `keydown` suppression handler while PTT is `armed || active` so any Space (`isSpaceKey(e)`) or IME-Space (`isImeKey(e)`) repeat or post-lock keydown (regardless of `event.target` after composer disable/blur) calls `e.preventDefault()` before Chromium can scroll any scrollable panel.
- Preserve exact existing behavior for:
  - Normal short Space typing (initial Space keydown is still NOT prevented before hold activates).
  - Non-PTT Space usage outside the composer (handler only suppresses when PTT is `armed || active`, never when idle).
  - Escape cancellation, Space/IME `keyup` stop/commit, window blur release, and multi-session teardown (remove capture listener cleanly on destroy/teardown).
- Compatibility: T0 transparent (pure frontend JS fix, no protocol/API/schema changes).
- Stay on branch `impl/develop/fix-voice-ptt-spacebar-scroll` in worktree `/Users/kang-sw/.ws-worktrees/devenv/antivirus-parasitic-delirious`. Commit via `ws/git.commit` with `expected_branch: "impl/develop/fix-voice-ptt-spacebar-scroll"`.

## Verification
1. Add regression tests in `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` covering:
   - Initial Space -> hold activates -> composer disabled/blurred -> Space repeat `keydown` dispatched on `document.body` (outside `ctext`/`editor`) is `defaultPrevented === true`.
   - Non-repeat Space `keydown` dispatched on `document.body` while `active` (post-lock) is also `defaultPrevented === true`.
   - Space `keyup` releases recording and restores normal unprevented Space `keydown` on `document.body`.
   - Listener cleanup on teardown prevents leaks.
2. Run `node --test agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` (and any other voice/frontend node tests if fast) and verify 100% PASS.
3. Run `go test ./internal/wsdashboard -run TestVoice` (or verify whether Go embeds/tests voice JS) if applicable, and verify clean `ws/git.status` after committing.

## Return Boundary
Return a concise `delegate-report` block with commit hash, changed files, and exact test commands/results. Do NOT merge to `develop` or release the worktree.
