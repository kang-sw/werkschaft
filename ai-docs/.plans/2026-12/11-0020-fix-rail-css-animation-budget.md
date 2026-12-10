# Plan: Fix `TestCSSInfiniteAnimationBudget` regression from rail CSS 3-fragment split

## Background & Root Cause
Commit `e18128f523` (merged in `990266047f`, "split rail CSS into readable fragments") split `dashboard-rail.css` into `dashboard-rail.css`, `dashboard-rail-overlays.css`, and `dashboard-rail-popovers.css`.
It moved `.rhc-dot, .rhc-live i` into `dashboard-rail-overlays.css` without updating `TestCSSInfiniteAnimationBudget`'s allowlist or preserving `@media (prefers-reduced-motion: reduce)` guards.

`TestCSSInfiniteAnimationBudget` on `develop` (`7dffb356eb`) currently fails with:
1. `.rhc-dot, .rhc-live i` in `dashboard-rail-overlays.css` is not on the allowlist and has no `prefers-reduced-motion: reduce` guard.
2. The allowlist in `TestCSSInfiniteAnimationBudget` still references the old `dashboard-rail-popovers.css` (or `dashboard-rail.css`) location for `.rhc-dot, .rhc-live i`.
3. `.rail .hb.perm::after` in `dashboard-rail.css` has no `prefers-reduced-motion: reduce` guard (it likely moved or lost its guard when the `@media (prefers-reduced-motion: reduce)` block was split across fragments).

## Task
1. Inspect `TestCSSInfiniteAnimationBudget` and its allowlist in `agents-plugin-tool/internal/wsdashboard/` (search for `TestCSSInfiniteAnimationBudget` / `rhc-dot` / `hb.perm`).
2. Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`, `dashboard-rail-overlays.css`, and `dashboard-rail-popovers.css` (and `git show 990266047f^1:agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css` to see how reduced-motion guards were originally structured before the split).
3. Restore the `prefers-reduced-motion: reduce` guards in the appropriate rail CSS fragment(s) so each CSS fragment containing an infinite animation rule has its matching reduced-motion guard, and update the allowlist path(s) in `TestCSSInfiniteAnimationBudget` to match the split filenames.
4. Keep every rail CSS fragment strictly under the 40,960 B (40 KiB) size cap enforced by `rail-horizontal-scroll.test.cjs` / asset tests.
5. Check whether any generated package assets or frontend bundles need regeneration (`python3 scripts/generate-package-assets.py --check`).

## Verification (strip `WS_*` and `WERKSCHAFT_*` for Go tests; use `ws/exec.shell` for fast narrow checks)
1. `env -u WS_SESSION_KEY -u WS_MCP_SESSION_KEY go test -count=1 -run 'TestCSSInfiniteAnimationBudget|TestAsset|TestCSS|TestMotion' ./internal/wsdashboard` (from `agents-plugin-tool/`) — must pass with 0 failures.
2. `node --test agents-plugin-tool/internal/wsdashboard/assets/__tests__/rail-horizontal-scroll.test.cjs` — must pass.
3. `python3 scripts/generate-package-assets.py --check` — must exit 0.
4. Commit cleanly on `impl/develop/fix-rail-css-animation-budget` with `## AI Context`. Do NOT push or merge.
