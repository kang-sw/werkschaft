# Plan: Chat settled whiteboard item dimming SSOT and race fixes

## Scope & Settled Decisions (`(1992)=a`)
1. **Server-authoritative in-memory item-state map (SSOT)**:
   - Expose per-session whiteboard item state map (`id -> {state, class, title, answer}`) strictly from daemon in-memory state (0 file I/O per `ai-docs/manuals/performance.md`), delivered via initial page hydration + SSE delta updates.
   - Ensure embedded whiteboard items in chat reflect exact settled/dimmed state reliably regardless of DOM virtualization, gallery docking, closed topics, or collapsed `<template data-history-gap>`.
2. **Fix all 5 frontend DOM-scraping bugs & races** (in `dashboard-wbupdate-cards` / `dashboard-wbupdate-state` and related chat/board modules):
   - Validate `opts.openEl` with `isConnected` AND `#r-board` containment before trusting it.
   - Remove the `skipVirtual: true` early return that skipped `settledHist` / `settledCk` updates.
   - Remove stale `openEl` / `skipVirtual` hints inside the `watchWbUpdateBoard` microtask.
   - Include `WsCards.docked()` and normalize item ID zero-padding consistently across `settledHist` / `settledCk`.
   - Reset `wbUpdatePendingIds` / `_batch` cleanly inside `onSessionReset`.
3. **Regression tests**:
   - Add Go/browser regression tests (including `question_cards_test.go`) and JS unit tests covering initial hydration, SSE delta settlement, virtualized/docked/closed-topic dimming, and session reset.

## Constraints & Manuals
- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/frontend-typescript.md` (if TS modules apply) before editing matching paths.
- Keep live state strictly in memory (no per-event disk reads/writes).
- NEVER run `go test` locally on Windows; run Go tests on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Passing Go tests (including `question_cards_test.go` and SSE/hydration tests) on `w5090`.
- Passing JS tests / frontend build if touched.
- Commit cleanly on `impl/develop/chat-settled-item-dimming` using `ws/git.commit`.
