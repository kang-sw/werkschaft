# Delegate Plan: Fix Stale-Hold Recovery Regression in Voice PTT Document Capture

## Finding to Fix (`b2c5d88d-01-findings.md`, Important)
- **Location:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js:636`
- **Bug:** The document capture-phase `keydown` suppression added in `ed072fbfc` breaks the existing stale-hold recovery contract (`frontend-voice-phase3.test.js:1298`: "PTT drops a stale active hold ... so the next press can arm").
- **Trigger:**
  1. Start a Space hold (`active = true`, composer locked).
  2. Backend reports an async recording error (controller is no longer live/recording, composer unlocks, but `active` stays `true` because keyup was lost).
  3. User presses a fresh non-repeat Space in the restored composer.
  4. Document capture fires BEFORE `onKeyDown` on the editor/ctext, sees `active === true`, and calls `e.preventDefault()`.
  5. `onKeyDown` then hits its `if (e.defaultPrevented) return;` early return before the stale-active reset (`:587-589`) (and with capsules, forwarding skips prevented events), preventing the next 500ms hold from restarting recording.

## Required Fix
1. Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js` around the document capture handler and the stale-active reset logic (`:540-695`), plus `frontend-voice-phase3.test.js:1298`.
2. Preserve fresh composer-press stale-hold recovery when the controller is no longer live BEFORE applying active document-capture suppression:
   - Specifically, when `!e.repeat` and `active` is true, check whether the voice controller is still live/recording (matching the exact liveness check used at `:587-589`). If the controller is NO LONGER live (stale active hold), drop/reset the stale active hold (or skip `preventDefault()` so the fresh Space press reaches `onKeyDown` unprevented and re-arms cleanly!).
   - Keep full document-capture suppression for `e.repeat` while `armed || active` AND for Space/IME keydowns while the hold is genuinely live/locked so Chromium/Electron STILL cannot scroll `.convo` or `.bcol` after composer lock/blur!
   - Also check whether `e.repeat` on a stale (dead-controller) hold should drop the stale hold rather than permanently swallowing Space repeats if the user kept holding after an error! Verify both non-repeat fresh press AND repeat behavior cleanly.
3. Add a deterministic regression test in `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` that models **true document capture-phase dispatch before target/editor dispatch** (document capture -> editor/ctext -> bubble) covering:
   - Live active hold after composer lock/blur -> Space repeats AND post-lock Space keydowns on `document.body` are `defaultPrevented === true` (no main panel scroll).
   - Async recording error (controller becomes idle/non-live, keyup lost, composer restored) -> next fresh non-repeat Space press dispatched through document capture into the restored composer is NOT prevented, drops the stale active hold, and cleanly arms/starts a new 500ms hold!

## Constraints & Verification
- Stay on branch `impl/develop/fix-voice-ptt-spacebar-scroll` in worktree `/Users/kang-sw/.ws-worktrees/devenv/blatantly-ceramics-stimulate`.
- Do NOT remove or break any existing tests. Compatibility remains T0.
- Run:
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js`
  - `node --test agents-plugin-tool/internal/wsdashboard/frontend-voice*.test.js`
  - `(cd agents-plugin-tool && go test ./internal/wsdashboard -run TestVoice)`
  - `git diff --check`
- Commit via `ws/git.commit` with `expected_branch: "impl/develop/fix-voice-ptt-spacebar-scroll"` and return a concise `delegate-report` with the new commit SHA and verification output. Do NOT merge or release the worktree.
