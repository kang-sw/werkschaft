# Delegate Plan: Restore Panel Header Click-to-Toggle with Right-Side Action Dead-Zone Guard

## Goal
Partially roll back `406cd5acd`'s chevron-only fold-toggle restriction on whiteboard panel headers (`<details class="entry-panel"><summary>...</summary></details>`):
- Clicking the panel title (`.entry-recap`), mark/icon (`.pmark`), metadata text (`.pmeta-info`), left/middle empty header space, or chevron (`.pchev`) MUST toggle collapse/expand again.
- Keep a **generous geometric dead-zone (avoidance buffer)** around the right-side action button arrays (Pin `.ppin`, Zoom `.d-zoom-grp`, Fullscreen `.d-max`, Minimize `.d-min`, Mention `.pfmention`, Link `.pflink`, `.pmeta-actions`, and any other non-chevron interactive buttons/links in `<summary>`) so misclicks near or between right-side buttons NEVER accidentally collapse or expand the panel.

## Scope & Implementation Details
1. **Read required manuals & inspect `406cd5acd`:**
   - Read `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/testing.md`.
   - Run `git show 406cd5acd -- agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js` and inspect:
     - `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js` (lines 124–165 and surrounding helpers)
     - `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css` (lines 156–220, 365–382)
     - `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (line 77+)
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css` (lines 109–111)
     - `agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js` (lines 307–329)
2. **Header Click Policy (`stream-panels.js` + CSS):**
   - **Order of checks on `<summary>` click:**
     1. **Chevron / mark direct hit:** If `e.target.closest('.pchev, .pmark')` (or pointer lands directly inside `.pchev`'s bounding box), ALWAYS allow/perform collapse/expand toggle.
     2. **Interactive control hit:** If `e.target.closest('button, a, input, select, textarea, [role="button"], .pmeta-actions, .d-zoom-grp, .ppin, .d-max, .d-min, .pfmention, .pflink')` (excluding `.pchev` / `.pmark`), block `<details>` toggle (`e.preventDefault()`).
     3. **Text selection guard:** If a non-empty text selection exists inside the `<summary>` (user dragged to copy title / panel ID), block `<details>` toggle (`e.preventDefault()`).
     4. **Generous right-side action array dead-zone (for pointer clicks, i.e., `e.detail > 0`):**
        - Collect all visible non-chevron action elements inside that `<summary>`: `.ppin`, `.d-zoom-grp`, `.d-max`, `.d-min`, `.pmeta-actions`, and any visible `button`/`a` inside `<summary>` that is not `.pchev`/`.pmark`.
        - Compute generous avoidance rect(s) covering the right-side action cluster(s):
          - Expand each visible right-side action element (and the bounding union of the top-right action cluster and bottom-right `.pmeta-actions` cluster so gaps *between* `pin`, `zoom`, `fullscreen`, `@`, `link` are completely protected) by a generous buffer — e.g. `20px` to the left, `12px` top/bottom/right — **without** blocking direct hits on `.pchev` (which already returned in step 1).
          - Specifically, check that clicking in the vertical/horizontal gaps between top-right controls (`.ppin` / `.d-zoom-grp` / `.d-max`) and bottom-right controls (`.pmeta-actions` `@` / link), or up to `20px` left of the leftmost right-side action button, is absorbed as dead-zone (calls `e.preventDefault()`, does NOT toggle `<details>`).
        - Make sure narrow viewports don't let the dead-zone swallow `.entry-recap` text unnecessarily: cap the left buffer so it never extends past the right edge of `.entry-recap` text if tight, OR apply a clean `20px` left buffer from the action controls' bounding box while keeping title text clickable when there is no overlap (test both normal and narrow widths!).
     5. **Keyboard activation:** When `e.detail === 0` (Enter/Space on `<summary>`), allow normal `<details>` toggle.
     6. **Otherwise (title `.entry-recap`, `.pmeta-info`, empty left/middle `<summary>` area):** allow/perform collapse/expand toggle!
   - **Cursor & affordance (`page-stream.css`):**
     - Ensure `<summary>` / `.entry-recap` shows `cursor: pointer` so users know clicking the title toggles again.
     - Ensure any CSS rules from `406cd5acd` that removed hover/pointer affordance on `<summary>` are cleanly updated to match.
   - **Keep instant scroll-anchor / sticky stability:**
     - Ensure toggling open/closed on a tall or sticky panel preserves smooth scroll behavior without jank.
3. **Tests & Verification:**
   - Inspect and update existing tests (`panel_identity_test.go`, `panel-header-rows.browser.cjs`, `panel-versions.browser.cjs`, `cards_test.go`, etc.) that encoded the old chevron-only restriction from `406cd5acd`.
   - Add Chromium browser test assertions verifying:
     1. Clicking `.entry-recap` (title) toggles `<details.entry-panel>` closed and open again.
     2. Clicking `.pchev` toggles `<details.entry-panel>` closed and open again.
     3. Clicking inside the right-side action dead-zone (e.g., ~12–16px to the left of `.ppin` / `.d-max`, in the gap between action buttons, and just left/above `.pmeta-actions` `@`/link) does NOT toggle `<details.entry-panel>`.
     4. Clicking `.ppin`, `.d-max`, `.pfmention`, `.pflink` works without toggling `<details.entry-panel>`.
   - Note: pooled worktrees lack git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`. Run `node build.mjs --install` inside `agents-plugin-tool/frontend/` before running Chromium browser tests, and NEVER stage generated files.
   - Run targeted Go tests in `internal/wswhiteboard` and `internal/wsdashboard` plus `git diff --check`.
   - Note pre-existing unrelated `wswhiteboard` failures (`TestRecapDisplayPanelTitleIsNotClipped`, `TestTopicRailHasNoCapsules`, `TestTopicStatusButtonsNavigateWithoutAnswers`) are out of scope if untouched.
4. **Commit:**
   - Commit explicitly changed files on `impl/develop/fix-panel-header-click-toggle-guard` via `ws/git.commit` with clear `## AI Context`.
   - Leave working tree clean (no generated assets staged). Do NOT push or merge.
