# Plan: Highlight Current Time Cell in Plan Usage 35-Day Heatmap

## Outcome
Mark the single "currently passing time" cell (local today × current local hour) in the Plan Usage 35-day × 24-hour heatmap (`usage-token-view-c.js` + `usage-token-views.css`) with a crisp, non-layout-shifting green highlight box using canonical semantic green `var(--wb-ok)`, clearly visible in both dark and light themes across all heatmap fill levels.

## Scope & Files
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-c.js`
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-views.css`
- `agents-plugin-tool/internal/wsdashboard/usage-token-matrix.test.js`
- `agents-plugin-tool/internal/wsdashboard/testdata/usage-token-matrix.browser.cjs`
- Read `ai-docs/manuals/dashboard-style.md` before editing CSS.

## Implementation Requirements (T0 UI-only)
1. **Current cell marker (`usage-token-view-c.js`):**
   - Identify the cell matching local today (matching `now`'s local day in the 35-day grid) and current local hour (`now.getHours()`), reusing the same `now` clock helper used by the view/tests so tests are deterministic across hour boundaries and DST.
   - Set `data-current="true"` on that cell and explicitly clear `data-current` from all other cells on every render/update so hour/day rollover leaves no stale markers.
   - Keep `data-state` accurate (`used`/`zero`, never future-hatched for the current hour).
   - Do not add untranslated i18n keys (`wsi18n` tests must stay green).
2. **Green box styling (`usage-token-views.css`):**
   - Style `[data-current="true"]` using canonical `var(--wb-ok)` (`#1d7348` light / `#6cc39a` dark) with a non-layout-shifting inset box (`box-shadow: inset 0 0 0 1.5px var(--wb-ok)` or `2px`, verifying contrast over dark/blue/orange fills in both dark and light themes and verifying zero clipping inside `overflow: hidden` / `contain: layout paint style`).
   - Preserve hover/focus/selected-day interactions so neither hover outline nor current-cell box clobbers the other.
   - Preserve zero CSS class collisions (`TestCSSClassesDoNotCollideAcrossModules`).
3. **Tests & Verification:**
   - Extend `usage-token-matrix.test.js`: assert exactly 1 `[data-current="true"]` cell at `(local today, current hour)`, and assert clean move/clear on hour and day rollover with injected `now`.
   - Extend `testdata/usage-token-matrix.browser.cjs`: assert `[data-current="true"]` exists once at today's column and current hour, renders a visible green box matching `--wb-ok` in both dark and light themes, and introduces zero layout shift or clipping.
   - Run:
     - `cd agents-plugin-tool && node --test internal/wsdashboard/usage-token-matrix.test.js`
     - `cd agents-plugin-tool && go test -v -count=1 ./internal/wsdashboard -run "TestUsageTokenMatrixBrowser|TestCSSClassesDoNotCollideAcrossModules"`
     - `cd agents-plugin-tool && GOOS=windows go vet ./internal/wsdashboard/...`
   - Verify `git diff --check`, LF-only, all touched files `< 40 KiB`.
4. **Commit:**
   - Commit on `impl/develop/feat-plan-usage-heatmap-current-cell` via `ws/git.commit` (including this plan file unchanged per `## Plan`), with `## AI Context`. Do NOT merge or push.
