# Delegate Plan: Persist Conversation/Main Splitter Width Globally Across Sessions

## Goal
Keep the dragged splitter width (`--convow` via `.dcv-edge`) between the conversation panel (`#convo`) and the main/board panel (`#bcol`) consistent across all session switches (both warm session swaps and full-page navigations, across sessions and worktrees), instead of switching to each destination session's separate `cw` value or resetting to the CSS default `5fr 7fr`.

## Scope & Implementation Details
1. **Read required manuals first:**
   - `ai-docs/manuals/dashboard-style.md`
   - `ai-docs/manuals/testing.md`
   - `ai-docs/manuals/frontend-typescript.md` (if inspecting/building frontend assets)
2. **Inspect current splitter & persistence code:**
   - `agents-plugin-tool/internal/wsdashboard/assets/cards.js` (note existing global key pattern `ws.dashboard.bgal.w`)
   - `agents-plugin-tool/internal/wsdashboard/assets/cards-drag.js` (`splitHandle()`, `.dcv-edge`, `setConvo()`, `bgal.w` load/save helpers)
   - `agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js` (unmount/remount lifecycle, `setConvo(s.cw)`)
   - `agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js` (`cw` serialization/validation)
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js`, `dashboard-board-mount.js`, `dashboard-session-reset.js`, `dashboard-session-swap.js`, `dashboard-layout.css`
3. **Global persistence contract (`T0`, browser-local `localStorage`):**
   - Introduce a global key `ws.dashboard.convow` (using the same guarded `localStorage` helper pattern as `ws.dashboard.bgal.w` / `ws.dashboard.railWidth`).
   - **Load precedence on mount / warm swap:**
     1. Read `ws.dashboard.convow`.
     2. If the stored value is `"0"`, apply `0` (clear `--convow` / `data-convow`, using CSS default `5fr 7fr`) — do NOT fall back to legacy per-session `s.cw`.
     3. If the stored value is a valid positive number, apply it via `setConvo(...)` (respecting existing bounds/sanitization).
     4. Only when `ws.dashboard.convow` is absent (`null` / unset / invalid), fall back to legacy per-session `s.cw` if present and positive.
   - **Save on drag release & double-click reset:**
     - On `.dcv-edge` drag release: save the persisted pixel width to `ws.dashboard.convow`.
     - On `.dcv-edge` double-click reset: write `"0"` to `ws.dashboard.convow` so the reset stays active across session switches even if other sessions still hold legacy `cw` values in `ws.dashboard.cards.*`.
   - **Warm swap continuity:**
     - Verify `dashboard-session-reset.js` / `cards-mount.js` / `dashboard-board-mount.js` do not clear or jump `--convow` when switching sessions (including across different worktrees or sessions without saved card state).
   - **Cross-tab / storage edge cases:**
     - Keep storage access guarded against `SecurityError` / disabled storage (same pattern as existing `dashboard.js` / `cards-drag.js`).
     - Keep `ws.dashboard.cards.*` JSON shape backward-compatible (T0).
4. **Tests & Verification:**
   - Search for existing tests touching `convow`, `setConvo`, `dcv-edge`, `cw`, `bgal.w`, and warm session swap.
   - Update any existing test that specifically assumed per-session `cw` if needed, and add focused tests covering:
     - Global persistence of `--convow` across session switches (different `rid` / worktree identity, including destination session with no record or a different legacy `cw`).
     - Double-click reset persisting `"0"` so legacy per-session `cw` on another session does not resurface.
     - Legacy fallback when `ws.dashboard.convow` is unset.
   - Note: pooled worktrees do not have git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`. If running Go Chromium browser tests in `internal/wsdashboard`, run `node build.mjs --install` inside `agents-plugin-tool/frontend/` first, and never stage generated files.
   - Run targeted Go tests (`go test ./internal/wsdashboard/...` matching relevant unit/browser tests) and frontend tests if applicable.
5. **Commit:**
   - Commit explicitly changed files on `impl/develop/fix-convo-main-splitter-global-persist` using `ws/git.commit` with clear `## AI Context`.
   - Leave working tree clean (no untracked or generated files staged). Do NOT push or merge.
