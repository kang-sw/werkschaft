# Delegate Plan: Preserve Last Completed Lead Reply Before Every User Turn in Whiteboard-Only Mode

## Goal
Update whiteboard-only chat folding (`wbFoldSync()` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-whiteboard-only.js` and any related helpers/CSS/tests) so the **last completed lead reply before every user message (`.msg.user`)** stays visible instead of being folded away, per confirmed owner decisions `(1994)=a` and `(1995)=a`.

## Applicable Manuals (read before editing)
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/frontend-typescript.md` (if any TS/generated asset is touched)

## Confirmed Requirements (`(1994)=a`, `(1995)=a`)
1. **Trigger scope (`(1994)=a`)**:
   - Every `.msg.user` message (including answer-only `<wb:answers>` chip turns, not just prose user messages) anchors a visibility window.
   - Walk backward from each `.msg.user` across any intervening non-lead messages (whiteboard update cards, system notices, tool/exec notices, collapsed progress/status turns) and preserve the **last completed lead reply** immediately preceding that user turn.
   - **Exclude standalone `.exec-notice`** (background exec completion notices) from counting as a "completed lead reply" — keep scanning backward past `.exec-notice` / system items to find the real lead reply.
2. **Tail behavior (`(1995)=a`)**:
   - Preserve existing tail behavior for the latest/active lead turn after the final `.msg.user` (streaming or completed).
   - Intermediate non-final chatter/tool-only turns between two user turns remain folded as before; only the last completed lead reply before each `.msg.user` (plus `.msg.user` itself and the current tail) stays visible.
3. **Performance & DOM invariants**:
   - Preserve the existing zero-forced-reflow / `getComputedStyle` performance test contract (do NOT add layout-thrashing reads inside `wbFoldSync()` or per-message loops).
   - Keep incremental DOM updates / streaming append / virtualized or chunked chat hydration working cleanly without flicker or stale fold classes.
4. **Tests & Verification (all Go tests/builds remotely on `w5090` via `D:/sys_lock.sh remote w5090 run`)**:
   - Add thorough JS unit tests covering:
     - Multiple user turns where each `.msg.user` preserves the last completed lead reply before it while folding earlier intermediate turns.
     - Answer-only `.msg.user` chips (`<wb:answers>`).
     - Intervening `wbupdate` / system / standalone `.exec-notice` elements skipped when walking back to find the preceding lead reply.
     - Streaming/live append updates and existing `getComputedStyle` performance guard.
   - Run frontend build/tests (`node --test` / frontend verify), `go test -short ./internal/wsdashboard/...`, relevant Chromium browser tests if any exist for whiteboard-only folding, and `go build ./cmd/ws-mcp` remotely on `w5090`.
   - NEVER run `go test`, `go build`, or `go run` locally.
   - Do NOT poll `ws/exec.tail` or `D:/sys_lock.sh remote w5090 status` in a loop — launch async remote jobs and end turn cleanly to wait for `<ws:exec>` completion.
   - Commit via `ws/git.commit` on `impl/develop/chat-preserve-pre-user-last-msg` including this plan file unchanged, with no `Co-Authored-By` trailer.
