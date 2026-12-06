# Delegate Plan: Topic X-Button User Close Immediate Board Admission (T0)

## Goal
When a user closes an open whiteboard topic via the topic header X button (`button.wb-topic-close`) and confirms, the authoritative `.closed` update arriving over the dashboard stream (`board-topics` delta or full `board` region) must apply immediately to the live DOM without being held behind reading-protection staging (`dashboard-board-staging.js`).

## Root Cause (Verified)
- `wswhiteboard/assets/topic-close.js:67-76` posts `POST /s/<reply-id>/board/close`, hides confirmation, disables X, and waits for streamed replacement.
- The backend (`board_close_route.go` -> `useDirectoryQuiet` -> `Index.Reread` -> broker) publishes the authoritative `.closed` snapshot cleanly.
- `wsdashboard/assets/dashboard-board-staging.js:374-430` places visible and pinned/docked topics in the reading-protection guard set; closing folds/removes exposed panels (`:302-330`), so staging replaces incoming `.closed` bytes with the old open bytes and holds the update pending (`:402-430`), leaving the topic visibly open with a disabled X button and a pending "board update" prompt.
- Existing immediate-admission exception (`:350-367`, `:395-400`) only handles `.wb-entry.owner` arrivals, not user-initiated topic closure.

## Strict Scope & Constraints
- **Production files ONLY:**
  - `agents-plugin-tool/internal/wswhiteboard/assets/topic-close.js`
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js`
- **Do NOT edit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js`** (active Stage 2 worktree will touch `dashboard-board.js`; read it read-only to verify staging callbacks and lifecycle hooks).
- **Compatibility:** T0 (pure client JS, zero wire/store/schema changes).
- **Standalone safety:** `topic-close.js` is shared with standalone whiteboard pages where `dashboard-board-staging.js` is absent. Use a decoupled `CustomEvent` (or optional guarded hook) so `topic-close.js` works cleanly with or without dashboard staging loaded.
- **Preserve reading protection for agent-initiated closes:** Do NOT globally bypass staging for all `open -> closed` transitions. Only admit a topic whose `(replyId, incarnation, topic)` matches an active user-close admission marker.
- Read before editing: `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/shipped-surface-boundary.md`.

## Design
1. **`wswhiteboard/assets/topic-close.js`:**
   - Capture `(replyId, incarnation, topic)` before issuing `fetch('/s/.../board/close')`.
   - Before `fetch`: emit/record user-close admission start for `{ rid: replyId, incarnation, topic }` (so a stream frame arriving before the HTTP response is admitted immediately).
   - On HTTP 200 success: emit a confirmed/flush signal for `{ rid: replyId, incarnation, topic }` so staging immediately retries/applies if the closed canonical snapshot was already buffered before/concurrently.
   - On HTTP non-200 or network error: emit a cancel/clear signal for `{ rid: replyId, incarnation, topic }` so the marker is removed immediately and never leaks.
2. **`wsdashboard/assets/dashboard-board-staging.js`:**
   - Maintain a small in-memory map/set of active user-close admission markers scoped by `(rid, incarnation, topic)` (with session-reset / incarnation-mismatch cleanup and safe expiry so orphaned entries cannot linger).
   - In `boardStageInput`, before substituting `topics[k] = old` in BOTH the visible-card guard pass (`:402-420`) AND the pinned/docked guard pass (`:424-430`):
     - If the topic has an active matching user-close marker for the current board `(rid, incarnation)` AND the incoming topic markup is actually closed (has `.closed` / closed state), admit the incoming closed topic immediately (do not substitute `old`, do not mark pending) and clear its marker once admitted.
     - Keep all other topics (and non-closed intermediate updates to the same topic, if any) under normal staging rules.
   - On receiving the HTTP 200 confirmed/flush signal from `topic-close.js`, if staging holds pending canonical input containing that topic, immediately invoke the existing staged-update retry/apply mechanism inside `dashboard-board-staging.js` (without touching `dashboard-board.js`).
   - Clear markers on cancel/error, on session swap/reset, or when `rid`/`incarnation` no longer matches the active board.

## Verification
1. Unit/JS tests covering staging admission logic:
   - Matching `(rid, incarnation, topic)` + incoming `.closed` bypasses both visible-card and pinned/docked guards and clears the marker.
   - Early stream arrival (before HTTP 200) and already-buffered flush (on HTTP 200) both apply cleanly.
   - Failed POST clears marker; wrong `rid`/`incarnation` is ignored; agent-initiated close (no marker) remains guarded/staged.
2. Real Chromium browser regression test in `internal/wsdashboard` using `topics=1` delta streaming:
   - Visible open topic with exposed panel content -> click X -> confirm -> immediately transitions to `.closed`, X removed, open list/counts updated, no pending board-update action required.
   - Pinned/docked topic -> click X -> confirm -> immediately closes without staying held pending.
   - Sole open topic -> closes cleanly.
   - Error response on `POST /board/close` -> marker cleared, topic stays open, X restored, inline error shown.
   - Agent-initiated close on a visible topic with exposed content -> still held by reading-protection staging.
3. Run targeted Go tests (`go test -race`), Chromium test, `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wswhiteboard/...`, `git diff --check`, LF / `<40 KiB` checks.
4. Commit cleanly on `impl/develop/fix-topic-x-close-auto-apply` via `ws/git.commit` (include this plan file unchanged; do not stage stray build artifacts). Do NOT merge or push.
