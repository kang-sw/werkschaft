# Delegate Plan: Clip `.entry-recap` Range Rects & Test Real Truncated Sticky Title

## Branch & Worktree
- Branch: `impl/develop/fix-panel-header-click-toggle-guard` (HEAD `577c8e2dc0d6de4408b843badcc9d380eacc9bbc`)
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/arrogant-entrench-jaybird`
- Findings: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/26db75da-01-rereview-findings.md`

## Surgical Fixes (2 files)
1. **`agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js:152-168`**:
   - Clip each rect returned by `range.getClientRects()` on `.entry-recap` to `box = recap.getBoundingClientRect()`:
     ```js
     const cl = Math.max(r.left, box.left);
     const cr = Math.min(r.right, box.right);
     const ct = Math.max(r.top, box.top);
     const cb = Math.min(r.bottom, box.bottom);
     if (cr <= cl || cb <= ct) continue;
     ```
   - Use the clipped `(cl, cr, ct, cb)` both for checking `onTitle` AND for computing the title's visible text edge (`text.right` in LTR / `text.left` in RTL) so that `overflow: hidden; text-overflow: ellipsis; white-space: nowrap` on `.wb-panel-stuck > .entry-recap` NEVER extends `onTitle` or the title edge past `recap`'s clipped box into the action buttons or their buffer/gaps.
2. **`agents-plugin-tool/internal/wswhiteboard/testdata/panel-header-rows.browser.cjs:325-330`**:
   - Remove the `'Title'` overwrite workaround in `assertStickyPanel`.
   - Probe the sticky action buffer (e.g., `guard.x - 4` in LTR, or between the truncated recap box and `.ppin`/action cluster, plus inter-button gaps between action buttons) while `#p1`'s real long ellipsis-truncated sticky title is active — asserting those clicks DO NOT toggle `<details>`.
   - Also verify that clicking inside `#p1`'s visible clipped truncated title text itself STILL folds `<details>`.

## Verification
- Run `node build.mjs --install` in `agents-plugin-tool/frontend/` (ensure `assets/generated/` stays untracked/excluded).
- Run real Chromium tests with:
  `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright go test -v -run 'TestPanelHeaderRowsBrowser|TestPanelVersionsHistoryBrowser|TestPanelRecapHeadBrowser|TestPanelRowsBrowser' ./internal/wswhiteboard ./internal/wsdashboard`
- Verify 0 page script errors, `git diff --check`, clean `ws/git.status`, and commit via `ws/git.commit` (including this delegate plan file). Do not push or merge.
