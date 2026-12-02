# Plan: Rebalance Homepage Scroll Storyboard Dwell for "VRM 리드 컴패니언" Card

## Objective

Fix the owner-reported scroll storyboard imbalance on the official homepage (`web/`): the **"VRM 리드 컴패니언"** (VRM Lead Companion) storyboard card receives too narrow a scroll allocation / dwell range compared to sibling storyboard cards, causing it to scroll away / push off-screen much too quickly while scrolling.

## Investigation & Design Requirements

1. Inspect the homepage storyboard source under `web/` (components, scroll-progress calculations, sticky container height, per-card weight/thresholds/ranges, CSS, and existing Playwright/unit tests).
2. Diagnose why the "VRM 리드 컴패니언" card's effective scroll dwell / sticky duration is noticeably shorter than the other storyboard cards (e.g., last-card unstick / sticky container ending early, uneven segment boundary math, scroll-height allocation, or trigger offset).
3. Rebalance the storyboard scroll allocation so that:
   - The "VRM 리드 컴패니언" card has a balanced, comfortable dwell/sticky reading window comparable to the other storyboard cards before scrolling off-screen.
   - Smooth transitions between all storyboard cards remain intact on desktop and mobile/narrow viewports and in both KO/EN (or all supported locales).
   - Respect reduced-motion accessibility (`prefers-reduced-motion`) and keep animation/scroll handling lightweight with zero layout thrash.
4. Add or update automated tests (unit and/or Playwright tests in `web/`) asserting that the "VRM 리드 컴패니언" card receives an active scroll dwell span comparable to sibling storyboard cards (and does not prematurely unstick/exit relative to the others).

## Verification & Execution Rules

- This worktree uses the `web` profile with `web/node_modules` preserved.
- Run `web/` build, typecheck, and unit/Playwright tests cleanly. For any heavy batch or Playwright run locally, wrap with `bash D:/sys_lock.sh run <who> <min> -- <cmd>` (or run remotely on `w5090` if Go tooling is ever touched — never run local `go test`/`go build`/`go run`).
- Never poll `exec.tail` or `sys_lock status` in a loop: launch long commands asynchronously and end your turn to wait for `<ws:exec>` completion.
- Commit cleanly on `impl/develop/homepage-vrm-storyboard-scroll` via `ws/git.commit` with clear `## AI Context`, keeping this plan file (`ai-docs/.plans/2026-12/02-1118-delegate.md`) unchanged, and **NO `Co-Authored-By` trailer**.
- Leave worktree clean with no untracked temporary files; do NOT release the worktree or merge into `develop`.
