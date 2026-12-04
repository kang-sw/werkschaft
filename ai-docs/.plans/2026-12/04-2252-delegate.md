# Delegate Plan: Fix 5 Important Code-Review Findings on panel-header-click-toggle-guard

## Branch & Worktree
- Branch: `impl/develop/fix-panel-header-click-toggle-guard` (HEAD `2fa15c5b2ed5a00529a50e9bcf1293e88957210d`)
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/arrogant-entrench-jaybird`
- Findings source: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/9c451614-01-findings.md`

## Objective
Resolve all 5 Important findings from independent `code-review-lite` cleanly while preserving:
- Clicking panel title text (`.entry-recap`) or open empty header space folds/expands `<details.entry-panel>` (both normal and `.wb-panel-stuck` sticky headers).
- Clicking right-side action buttons or their generous geometric dead-zone (20px on the title-facing side, capped before the title text; 12px on the other three edges) NEVER toggles the panel.
- Dedicated fold/toggle button continues working without regression.

## Exact Fixes Required (All 5 Findings)

1. **Preserve native `<a href>` / interactive element clicks in capture phase (`stream-panels.js:129-132`)**
   - Currently `e.preventDefault()` is called unconditionally in capture phase for `e.target.closest('a,button,input,textarea,select,[role="button"],.pmeta-actions,.d-zoom-grp,.ppin,.d-max,.d-min,.pfmention,.pflink')`, which cancels `.pfnewer`, `.mref`, `.pfexact`, and inline links inside `.entry-recap` because `boardLinkClick` (`dashboard-frames.js:445`) and `inPageLinks` (`form.js:253`) bail on `e.defaultPrevented`, and native `<a href>` navigation is suppressed.
   - Fix: Native interactive elements (`a, button, input, textarea, select`) inside `<summary>` already suppress native `<details>` toggling without `e.preventDefault()` (verify in real Chromium!). Return early WITHOUT calling `e.preventDefault()` when `e.target.closest('a,button,input,textarea,select')` matches — EXCEPT when the target is an explicit non-interactive container / custom role / menu padding (`.pmeta-actions`, `.d-zoom-grp`, `[role="button"]`, `.pfmenu`) and NOT a native `a/button/input/textarea/select` inside it (wait: check if `.ppin`, `.d-max`, `.d-min`, `.pfmention`, `.pflink` are `<button>` or `<a>` or `<span>` — for `<button>`/`<a>`, do NOT call `e.preventDefault()` in capture phase so their normal click/navigation handlers run untouched; only call `e.preventDefault()` when clicking non-interactive wrapper/padding inside `.pmeta-actions`, `.d-zoom-grp`, `.pfmenu`, or `[role="button"]` that is not a native interactive element, OR inside the geometric dead-zone!). Double-check whether native `<button>`/`<a>` inside `<summary>` in Chromium actually suppresses `<details>` toggle in ALL cases (e.g., `<a href>`, `<button type="button">` with/without its own `e.preventDefault()`): in HTML spec & Chromium, `<a>` with `href` and `<button>` are interactive content; verify in real Chromium that clicking `.pfnewer`/`.mref`/`.pfexact`/inline `<a>` navigates (`!e.defaultPrevented`) AND does NOT toggle `<details>`, and clicking `.ppin`/`.d-max`/`.d-min`/`.pfmention`/`.pflink` triggers its action AND does NOT toggle `<details>`.

2. **Exclude `.pfmenu` inside `<summary>` (`stream-panels.js:129-135, 252`)**
   - `linkMenu()` appends `.pfmenu` inside `<summary>`, containing non-button `.pfmh` header and padding.
   - Clicking `.pfmh` or padding inside `.pfmenu` must call `e.preventDefault()` so `<details.entry-panel>` does not toggle, while clicking a `<button>`/`<a>` item inside `.pfmenu` runs normally without being cancelled.

3. **Scope geometric dead-zone union strictly to right-side action controls (`stream-panels.js:138-155`)**
   - Do NOT query all `button, a` inside `<summary>` — that captures left-side `.pmeta-info` controls (`<a class="mref">`, `<a class="pfnewer">`, `<button class="pdg-chip">`) and inline `<a>` inside `.entry-recap`, stretching the single union rect across the entire empty middle of `<summary>`.
   - Scope the dead-zone control selector strictly to the right-side action controls (e.g., `.pmeta-actions, .ppin, .d-zoom-grp, .d-max, .d-min, .pfmention, .pflink` — inspect `stream-panels.js` and templates to make sure every right-side action button/group is included and zero left-side `.pmeta-info` or `.entry-recap` controls are included). Skip hidden / zero-size (`width === 0 && height === 0`) elements.

4. **Support RTL (`dir="rtl"`) geometry symmetrically (`stream-panels.js:149-155`)**
   - Detect direction via `getComputedStyle(summary).direction === 'rtl'`.
   - In **LTR**: title/recap is to the left of the right-side action cluster -> title-facing padding is 20px on the LEFT (`Math.max(unionLeft - 20, Math.min(textRight, unionLeft))` or cap at title text right edge so title text itself stays clickable), outer padding is 12px on the RIGHT (`unionRight + 12`), top/bottom 12px.
   - In **RTL**: title/recap is to the right of the action cluster -> title-facing padding is 20px on the RIGHT, capped so it does NOT overlap title text (`Math.min(unionRight + 20, Math.max(textLeft, unionRight))`), outer padding is 12px on the LEFT (`unionLeft - 12`), top/bottom 12px.
   - Also handle wrapped multi-line titles safely (use Range client rects or bounding box carefully so clicking any part of title text still toggles).

5. **Expand real Chromium browser tests (`panel-header-rows.browser.cjs`, `panel-versions.browser.cjs`)**
   - Run `node build.mjs --install` in `agents-plugin-tool/frontend/` first (do NOT stage generated assets).
   - Fix `assertStickyPanel` in `panel-header-rows.browser.cjs` to use real pointer clicks (`page.mouse.click(...)` so `e.detail > 0`) on `.wb-panel-stuck` headers, verifying BOTH title/empty-space folding AND dead-zone guard in sticky mode.
   - Fix `panel-versions.browser.cjs` (or add explicit assertions) to verify `.pfnewer`, `.mref`, `.pfexact`, and inline `<a>` inside `.entry-recap` do NOT have `e.defaultPrevented === true` from `panelHeader` AND do NOT toggle `<details>`.
   - Add real pointer-click coverage for:
     - Empty middle header space with a short title + left-side `.mref` / `.pdg-chip` (MUST toggle!).
     - Clicking `.pfmenu` `.pfmh` header and padding (MUST NOT toggle!).
     - `.d-zoom-grp`, `.d-min`, and hidden zero-rect controls in the action union.
     - Wrapped multi-line titles (clicking wrapped title text MUST toggle!).
     - RTL (`dir="rtl"`) layout: title-facing right 20px buffer blocks toggle, outer left 12px buffer blocks toggle, title & empty middle space still toggle.

## Verification
- `node build.mjs --install` in `agents-plugin-tool/frontend/` (ensure `assets/generated/` remains untracked/unstaged).
- Real Chromium Go tests: `panel-header-rows`, `panel-versions`, `panel-identity` / related whiteboard panel tests in `agents-plugin-tool/internal/wsdashboard` and `internal/wswhiteboard` (with Playwright enabled).
- `git diff --check` and clean `git status`.
- Commit cleanly on `impl/develop/fix-panel-header-click-toggle-guard` via `ws/git.commit` (include this delegate plan file). Do NOT push or merge.
