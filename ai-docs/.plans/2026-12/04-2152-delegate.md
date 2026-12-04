# Delegate Plan: Fix `code-review-lite` Findings on `impl/develop/feat-wb-topic-hold-toggle-button`

## Target
- Worktree: `/Users/kang-sw/.ws-worktrees/devenv/appraisal-scallion-print`
- Branch: `impl/develop/feat-wb-topic-hold-toggle-button` (HEAD `a3e00fcb22a3d27e9bc222ec844b474978660e44`)
- Review report: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/2957c790-01-findings.md`
- Compatibility tier: Pure T0 (UI/CSS/tests only, zero backend/API changes)

## Required Fixes

### 1. [Important] Fix CSS cascade crushing `.wb-topic-hold` to `24px × 22px` (`page.tmpl:40`, `page.css:436`, `page-items.css:257`)
- **Root cause:** `page.tmpl:40` sets `class="btn mini wb-topic-hold"`. Because `render.go:37-44` concatenates `page.css` *before* `page-items.css`, `.btn.mini` in `page-items.css:257` (`padding: 0; width: 24px; height: 22px;`, specificity `0,2,0`) overrides `.tbar .wb-topic-hold` (`page.css:436`, specificity `0,2,0`, missing `width: auto`). Localized text (`Hold`, `Resume`, `Fortsetzen`, `Возобновить`, `보류`, `재개`) with `white-space: nowrap` overflows horizontally and collides with `.tnote-toggle` / `.wb-topic-close`.
- **Fix:** Remove `mini` from the `.wb-topic-hold` button class list in `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (e.g., `class="btn wb-topic-hold"`) and style `.tbar .wb-topic-hold` in `agents-plugin-tool/internal/wswhiteboard/assets/page.css` with explicit, non-crushed pill/button sizing (`width: auto; min-width: 0; height: 24px; padding: 0 7px; font-size: ...; line-height: 1; white-space: nowrap; flex-shrink: 0; cursor: pointer;`), verifying it never gets overridden by later concatenated stylesheets (`page-items.css`, `page-sticky.css`, etc.) and keeps borderless Material tonal surface tokens per `ai-docs/manuals/dashboard-style.md`.

### 2. [Minor, easy in same pass] Define/fallback `--wb-warn` / `--wb-warn-ink` in standalone `page.css`
- Ensure `agents-plugin-tool/internal/wswhiteboard/assets/page.css` defines sensible light/dark fallback tokens (or `var(--wb-warn, ...)` / `var(--wb-warn-ink, ...)` consistent with dashboard Material tonal tokens) so standalone `wswhiteboard.Render` without dashboard CSS still renders the held state cleanly in both light and dark modes.

### 3. [Important] Expand Unit & Browser Regression Coverage (`pill-hold.test.cjs`, `board-bulk-hold.browser.cjs`, `topic_user_close_render_test.go`)
- **`agents-plugin-tool/internal/wswhiteboard/testdata/pill-hold.test.cjs`:**
  - Add rollback test for `holdVisibleOpenAsks(..., { held: false })` failure rolling back cleanly to `held: true`.
  - Test `syncTopicBars` transitions on `.wb-topic-hold` (mixed held+unheld -> Hold, all-held -> Resume, all-answered -> hidden).
  - Test double-click `disabled` pending gating while request is in flight.
  - Test `WsToast.show` failure notification and button re-enable path.
- **`agents-plugin-tool/internal/wsdashboard/testdata/board-bulk-hold.browser.cjs`:**
  - Add mixed held+unheld topic scoping test (clicking topic Hold holds only that topic's remaining unheld items and flips label to Resume without affecting sibling topic).
  - Add real DOM geometry / non-clipping box-sizing assertions on `.wb-topic-hold` in both dark and light modes: assert `el.scrollWidth <= el.clientWidth + 1`, `rect.width > 28` (not crushed to 24px), and no bounding-box overlap with adjacent `.wb-topic-close` (or `.tnote-toggle` when present).
- **`agents-plugin-tool/internal/wswhiteboard/topic_user_close_render_test.go` (Minor, easy in same pass):**
  - Add mixed held+unheld and `Closed: true` cases in `TestTopicHoldHeaderStates`.

## Verification (run in this worktree before committing)
1. Build git-ignored frontend bundles first so Chromium dashboard initializes cleanly (never commit anything under `assets/generated/` except `PLACEHOLDER`):
   - `node build.mjs --install` inside `agents-plugin-tool/frontend/`
2. Run:
   - `node --test internal/wswhiteboard/testdata/pill-hold.test.cjs` (inside `agents-plugin-tool/`)
   - `go test ./internal/wswhiteboard -run 'TestTopic(HoldHeaderStates|UserClose)|Test.*Pill|Test.*Hold' -count=1` (inside `agents-plugin-tool/`)
   - `go test ./internal/wsi18n/... -count=1` (inside `agents-plugin-tool/`)
   - `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test ./internal/wsdashboard -run BulkHold -v -count=1` (inside `agents-plugin-tool/`)
   - `git diff --check`
3. Keep strictly scoped to the review findings (do NOT touch the 3 pre-existing unrelated `wswhiteboard` failures). Commit cleanly on `impl/develop/feat-wb-topic-hold-toggle-button` via `ws/git.commit` (including this plan file if unchanged) and report the new commit SHA and verification summary.
