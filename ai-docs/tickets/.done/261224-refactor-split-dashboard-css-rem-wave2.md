---
title: Wave 2 대시보드 잔여 CSS 4종 기계적 분할 (layout·gallery·rail-leads·ide-shell)
blocked-by:
  - 261224-refactor-split-companion-vrm-core-js-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-companion-vrm-core-js-wave2: prerequisite
  261224-refactor-split-dashboard-css-wave1: "Wave 1 CSS split & (6950) per-sheet concat precedent"
  261224-refactor-split-dashboard-css-conv-trace-composer-wave2: "prior Wave 2 CSS split pattern"
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: "owns ext-chat-drawer*.css (explicit exclusion boundary)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 5e2331d986d22ea8
sage-review-design-reviewed: 5e2331d986d22ea8
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Remaining Dashboard CSS (`layout`, `gallery`, `rail-leads`, `ide-shell`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four remaining oversized first-party stylesheets in `dashboardStyleFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:313-400`, `asset_source_test.go:45-47`, `pages_script_map.go:15-58` joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`6a3d4c70c880`), have **0 `allowlist.tsv` rows**, **0 `css_animation_invariant_test.go` hits**, are LF-only (0 CR bytes), and have verified brace depth `0`, comment depth `0`, and closed strings at all 4 seams. Landing this ticket completes **100% of all unblocked Dashboard CSS (`dashboardStyleFiles`)** (with `ext-chat-drawer*.css` owned by active Office `ready/` ticket `261224-feat-ext-chat-ui-polish-and-mail-docked-header`):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css` (`40,528 B`, `461` lines, 0 CR bytes, `pages.go:335`) — cascade-preserving seam at `L275/L276` (`L275` blank; braces `214/214`, comments `14/14`; `L276` `/* Explorer cards and both page-owned browsers share the same inner core. */`): `23,608 B` (`L1..275`) + `16,920 B` (`L276..461`) = `40,528 B`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css` (`40,253 B`, `374` lines, 0 CR bytes, `pages.go:355`) — cascade-preserving seam at `L195/L196` (`L195` closes `.bp-edge:hover::after...`; braces `120/120`, comments `10/10`; `L196` `@media (min-width: 1600px) {`): `20,475 B` (`L1..195`) + `19,778 B` (`L196..374`) = `40,253 B`.
   - **Important ceiling & negative guards:** `testdata/css-layers.test.cjs:20,37,63` checks `Buffer.byteLength < 40960` and `willChange === []` on `SMALL` files (already pairing `dashboard-daemon-guide.css` + `dashboard-daemon-guide-steps.css` at `:21,41-42`); `testdata/gallery-unheld-asks.test.cjs:16,403,406` asserts `galleryCSS.length < 40960` and checks `#bgal .gal-dots .gal-dot.page` (`L74`, Part 1); `cards_test.go:99-112` performs a whole-sheet negative `gal-dot-close` check.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css` (`39,871 B`, `549` lines, 0 CR bytes, `pages.go:350`) — cascade-preserving seam at `L284/L285` (`L284` blank after closing `}` at `L283`; braces `248/248`, comments `14/14`; `L285` `/* Session rail compact inner .s1 row layout, hover action swap, .remote-dot, .ract, and compact count badges */`): `27,508 B` (`L1..284`) + `12,363 B` (`L285..549`) = `39,871 B`.
   - **Part 2 selector hazard:** `rail_kid_busy_test.go:144-206` checks `--sbn-accent` (`L288` -> **Part 2**!) and retired badge layouts across the sheet, `testdata/lead-popover.test.cjs:1133-1134` reads via `readAssetSource` and checks `< 40960` (`39,871 B` still passes!), `hover_invalidation_browser_test.go:32-38` passes `assets/dashboard-rail-leads.css` to `testdata/hover-invalidation.browser.cjs`, and `auth_refresh_ui_test.go:95-100` checks `.arcard` (`L173`) and `.chip-auth` (`L120`).
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css` (`35,980 B`, `1,081` lines, 0 CR bytes, `pages.go:371`) — cascade-preserving seam at `L561/L562` (`L561` blank after `}` at `L560`; braces `96/96`, comments `12/12`; `L562` `/* Top-right framed tracker handles sit centered vertically in the 36px topbar. ... */`): `16,196 B` (`L1..561`) + `19,784 B` (`L562..1081`) = `35,980 B`.
   - **Part 2 selector hazard:** `ide_shell_test.go:148-174` (`TestIdeShellDaemonConfirmOverlayCSS`) reads `mustAsset(t, "dashboard-ide-shell.css")` and asserts `:root[data-shell] .daemon-confirm-banner {` (`L649` -> **Part 2**!) plus checks `dashboardStyleFiles` order (`dashboard-ide-shell.css` after `dashboard-daemon-confirm.css`); `ide_shell_test.go:12,79` and `ide_shell_browser_test.go:324` read `mustAsset(t, "dashboard-ide-shell.css")`.

`pages.go:29` `//go:embed` already covers `assets/dashboard-*.css`, so all four new `dashboard-*-*.css` fragments embed automatically without touching `pages.go:29` or `pages_script_map.go` (which maps `"dashboard.css"` to `dashboardStyleFiles` at `:20-21` and writes raw parts with `""` join at `:49-56`). `css_animation_invariant_test.go:91-108` walks every `.css` file automatically and has 0 filename pins for these 4 sheets.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal CSS fragment decomposition in `dashboardStyleFiles`; assembled `dashboard.css` bytes, cascade order, selectors, and visual rendering remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 stylesheets verbatim into 2 adjacent cascade-preserving LF-only fragments (`8` output `.css` files total, each strictly `<= 30,720 B`), inserted immediately after its parent in `dashboardStyleFiles` (`pages.go:335,350,355,371`) and `asset_source_test.go:47`, and registered in `testdata/asset-source.cjs:39` `fragments`.
- **`(7132)` (auto-confirmed technical) Concrete verbatim CSS seams, ceiling-guard preservation, and exhaustive Go/Node/browser reader updates:**
  - Concrete fragment names (0 harness tokens `werk`/`codex`/`claude`/`agy`/`pi`) and verified byte splits:
    - `dashboard-layout.css` (`L1..275`, `23,608 B`) + `dashboard-layout-explorer.css` (`L276..461`, `16,920 B`)
    - `dashboard-gallery.css` (`L1..195`, `20,475 B`) + `dashboard-gallery-dock.css` (`L196..374`, `19,778 B`)
    - `dashboard-rail-leads.css` (`L1..284`, `27,508 B`) + `dashboard-rail-leads-compact.css` (`L285..549`, `12,363 B`)
    - `dashboard-ide-shell.css` (`L1..561`, `16,196 B`) + `dashboard-ide-shell-handles.css` (`L562..1081`, `19,784 B`)
  - **`testdata/css-layers.test.cjs:20,37`:** Add `'dashboard-gallery-dock.css'` alongside `'dashboard-gallery.css'` in `SMALL` (`< 40,960 B`) and `willChange(...) === []` (mirroring existing `dashboard-daemon-guide.css` + `dashboard-daemon-guide-steps.css` at `:21,41-42`), keeping per-file `< 40,960 B` and whole-sheet `will-change` guards strictly enforced across both halves.
  - **`testdata/gallery-unheld-asks.test.cjs:16,403`:** Switch `galleryCSS` from raw `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-gallery.css')` (already imported at `:7`), preserving both the `< 40,960 B` ceiling on the `40,253 B` combined sheet and whole-sheet selector checks.
  - **Go direct single-file readers (`mustAsset` / `dashboardTestAsset` / `os.ReadFile` / `dashboardFS.ReadFile`):** Concatenate both fragments in `rail_kid_busy_test.go:144` (`--sbn-accent` `L288` moves to Part 2), `ide_shell_test.go:12,79,163` (`.daemon-confirm-banner` `L649` moves to Part 2), `ide_shell_browser_test.go:324`, `cards_test.go:99` (whole-sheet negative `gal-dot-close`), `ticketmap_assets_test.go:199-206` (whole-sheet retired-selector scan), `rail_actions_browser_test.go:20-25`, `auth_refresh_ui_test.go:95` (parity), and `hover_invalidation_browser_test.go:32-38` + `testdata/hover-invalidation.browser.cjs:11-16` (pass/load both `dashboard-rail-leads.css` and `dashboard-rail-leads-compact.css`).
  - *Rejected:* Replacing per-sheet reads with full `dashboard.css` in negative assertions (violates Wave 1 `(6950)`); leaving Part 2 selectors unconcatenated in `rail_kid_busy_test.go` or `ide_shell_test.go`; dropping `will-change` or `< 40,960 B` guards on `dashboard-gallery-dock.css`.
- **Serialized on `pages.go` axis:** Blocked by `261224-refactor-split-companion-vrm-core-js-wave2` so `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` edits serialize cleanly without conflicts.
- **Rejected:** Reordering CSS rules across cascade boundaries; modifying `allowlist.tsv`, `css_animation_invariant_test.go`, `pages_script_map.go`, `ext-chat-drawer*.css`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral and visual equivalence (`T0`): exact cascade order preserved; zero-separator (`""`) concatenated CSS byte parity verified via `cmp` against pre-split originals for all 4 stylesheets.
- Every resulting `.css` file (all 8 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- New fragment filenames (`dashboard-layout-explorer.css`, `dashboard-gallery-dock.css`, `dashboard-rail-leads-compact.css`, `dashboard-ide-shell-handles.css`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Preserve whole-sheet negative & byte-cap assertions in `testdata/css-layers.test.cjs`, `testdata/gallery-unheld-asks.test.cjs`, `testdata/lead-popover.test.cjs`, `frontend-idle.test.js`, `cards_test.go`, `ticketmap_assets_test.go`, and `rail_kid_busy_test.go` (using per-sheet `readAssetSource` 2-fragment concat, NOT the full `dashboard.css` bundle per Wave 1 `(6950)`).
- Do not modify `allowlist.tsv`, `css_animation_invariant_test.go`, `pages_script_map.go`, `ext-chat-drawer*.css`, or `.gitattributes`.
- Cited line numbers reflect baseline `6a3d4c70c880`; rebase onto `develop` after `261224-refactor-split-companion-vrm-core-js-wave2` lands and locate insertion points by filename/symbol rather than fixed line numbers.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css` (modify) + `dashboard-layout-explorer.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css` (modify) + `dashboard-gallery-dock.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css` (modify) + `dashboard-rail-leads-compact.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css` (modify) + `dashboard-ide-shell-handles.css` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardStyleFiles` at `:335,350,355,371`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly` `"dashboard.css"` at `:47`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` map at `:39`)
- Direct Go & browser-Go test readers (8 files):
  - `agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go` (`:144` — required: `--sbn-accent` `L288` moves to Part 2)
  - `agents-plugin-tool/internal/wsdashboard/ide_shell_test.go` (`:12,79,163` — required: `.daemon-confirm-banner` `L649` moves to Part 2)
  - `agents-plugin-tool/internal/wsdashboard/ide_shell_browser_test.go` (`:324`; `:132` already uses `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/cards_test.go` (`:99-112` — whole-sheet negative `gal-dot-close`)
  - `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go` (`:199-206` — add all 3 sibling CSS parts to `dashboardFS.ReadFile` scan)
  - `agents-plugin-tool/internal/wsdashboard/rail_actions_browser_test.go` (`:20-25` — add `dashboard-rail-leads-compact.css`)
  - `agents-plugin-tool/internal/wsdashboard/auth_refresh_ui_test.go` (`:95` — parity concat)
  - `agents-plugin-tool/internal/wsdashboard/hover_invalidation_browser_test.go` (`:32-38` — passes both `dashboard-rail-leads.css` and `dashboard-rail-leads-compact.css`)
- Direct raw Node & Playwright `.browser.cjs` readers (8 files to migrate/update):
  - `agents-plugin-tool/internal/wsdashboard/testdata/css-layers.test.cjs` (`:20,37` — add `dashboard-gallery-dock.css` to `SMALL` and `willChange === []`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/gallery-unheld-asks.test.cjs` (`:16` — switch to `readAssetSource('wsdashboard', 'dashboard-gallery.css')`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js` (`:17-19,87`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-scroll-lock.test.cjs` (`:11`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-audit.browser.cjs` (`:8-12`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs` (`:28`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/note-typing.browser.cjs` (`:24` — baseline replacement array)
  - `agents-plugin-tool/internal/wsdashboard/testdata/hover-invalidation.browser.cjs` (`:11-16` — load both `dashboard-rail-leads.css` and `dashboard-rail-leads-compact.css`)
  - (Verified already using `readAssetSource` / `readAsset` — served transparently once `asset-source.cjs:39` is updated: `testdata/board-dial-and-preview.test.cjs:734`, `testdata/lead-popover.test.cjs:1133-1134`, `testdata/board-scroll-p1-fixes.browser.cjs:34`, `testdata/board-scroll-update-boundary-fixture.cjs:79`, `testdata/board-snap-deck-0512.browser.cjs:155,161-162`, `testdata/board-viewport-live-blank.browser.cjs:53`, `testdata/codex-resets.browser.cjs:19`, `testdata/usage-footer.browser.cjs:18`, `testdata/usage-popover.browser.cjs:26`, `ide_shell_browser_test.go:132`.)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-css-wave1` (2026-12-24, Decisions): "Verbatim CSS fragment split in `dashboardStyleFiles` with `""` join, `testdata/asset-source.cjs` explicit fragment lists, and `(6950)` per-sheet isolated concat for negative readers." — bearing: supports
- `261224-refactor-split-dashboard-css-conv-trace-composer-wave2` (2026-12-24, Decisions): "Wave 2 CSS verbatim 2-way fragment split pattern in `dashboardStyleFiles`, `asset_source_test.go`, `testdata/asset-source.cjs`, and Go/Node/browser readers." — bearing: supports
- `dbb22591ca00` (2026-12-22, commit): "SSE specificity rules beat `dashboard-ide-shell.css:457` `(1,5,0)` without setting `display`, preserving `.r-head:empty + #sse { display: none }` cascade." — bearing: constrains
- `261204-feat-rail-worktree-collapse-toggle` (2026-12-04, Result): "Worktree-collapse CSS was hosted in `dashboard-rail-leads.css` to keep `dashboard-rail.css` under the 40,960 B budget." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 CSS assets split into 8 verbatim fragments plus pages.go, asset_source_test.go, testdata/asset-source.cjs, 8 Go/browser-Go test files, and 8 Node/browser JS test files |
| scope.surface | internal | Internal stylesheet fragment splits inside internal/wsdashboard only; served dashboard.css bytes and selectors are byte-for-byte identical |
| scope.new_public_symbol | no | CSS selectors, custom properties, and cascade order remain byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, Go CSS contract tests, testdata/asset-source.cjs, css-layers.test.cjs, gallery-unheld-asks.test.cjs, and direct Node/browser readers |
| complexity.reuse_points | confirmed | Reuses Wave 1 (261224-refactor-split-dashboard-css-wave1) and Wave 2 CSS Group B (261224-refactor-split-dashboard-css-conv-trace-composer-wave2) dashboardStyleFiles + asset-source.cjs#L39 pattern and css-layers.test.cjs#L21,L41-42 paired-file guard |
| complexity.side_effect_risk | moderate | Modifies shared pages.go, asset_source_test.go, testdata/asset-source.cjs, 8 Go tests, and 8 JS/browser test readers |
| risk.correctness | moderate | Exact verbatim "" concatenation across brace/comment-balanced seams plus Part 2 selector coverage in rail_kid_busy_test.go (--sbn-accent L288) and ide_shell_test.go (.daemon-confirm-banner L649) |
| risk.fit | low | Completes 100% of unblocked dashboardStyleFiles CSS using existing //go:embed assets/dashboard-*.css (pages.go:29) |
| risk.test | moderate | Whole-sheet negative and byte-cap checks in css-layers.test.cjs, gallery-unheld-asks.test.cjs, cards_test.go, ticketmap_assets_test.go, plus Part 2 assertions in rail_kid_busy_test.go and ide_shell_test.go |
| risk.security_or_contract | moderate | Preserves byte-identical served dashboard.css cascade, < 40,960 B and will-change invariants, zero allowlist.tsv or css_animation_invariant_test.go churn, and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split dashboard-layout.css, dashboard-gallery.css, dashboard-rail-leads.css, and dashboard-ide-shell.css into <= 30 KiB fragments

Before editing any file (after rebasing onto `261224-refactor-split-companion-vrm-core-js-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for verbatim byte-parity and untouched-path checks in `## Verification`.

1. **Split the 4 CSS files verbatim (LF-only, `<= 30,720 B` each, exact cascade order) per `(7132)`:**
   - `dashboard-layout.css` (`40,528 B`, `461` L): retain `L1..275` (`23,608 B`) in `dashboard-layout.css`; move `L276..461` (`16,920 B`, starting at `/* Explorer cards and both page-owned browsers... */`) into `dashboard-layout-explorer.css`.
   - `dashboard-gallery.css` (`40,253 B`, `374` L): retain `L1..195` (`20,475 B`) in `dashboard-gallery.css`; move `L196..374` (`19,778 B`, starting at `@media (min-width: 1600px) {`) into `dashboard-gallery-dock.css`.
   - `dashboard-rail-leads.css` (`39,871 B`, `549` L): retain `L1..284` (`27,508 B`) in `dashboard-rail-leads.css`; move `L285..549` (`12,363 B`, starting at `/* Session rail compact inner .s1 row layout... */`) into `dashboard-rail-leads-compact.css`.
   - `dashboard-ide-shell.css` (`35,980 B`, `1,081` L): retain `L1..561` (`16,196 B`) in `dashboard-ide-shell.css`; move `L562..1081` (`19,784 B`, starting at `/* Top-right framed tracker handles... */`) into `dashboard-ide-shell-handles.css`.
2. **Update loader & Go tests (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardStyleFiles`): insert `"dashboard-layout-explorer.css"` after `"dashboard-layout.css"` (`:335`), `"dashboard-rail-leads-compact.css"` after `"dashboard-rail-leads.css"` (`:350`), `"dashboard-gallery-dock.css"` after `"dashboard-gallery.css"` (`:355`), and `"dashboard-ide-shell-handles.css"` after `"dashboard-ide-shell.css"` (`:371`). (`//go:embed assets/dashboard-*.css` at `:29` covers all 4 automatically.)
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact 4 insertions in `TestDashboardAssetSourceAssembly` (`"dashboard.css"` at `:47`).
   - Update all 8 Go/browser-Go test readers:
     - `rail_kid_busy_test.go:144`: concatenate `dashboardTestAsset("dashboard-rail-leads.css")` + `dashboardTestAsset("dashboard-rail-leads-compact.css")` (matching that site's bare-name convention) so `--sbn-accent` (`L288`) and retired-badge negative checks cover both parts.
     - `ide_shell_test.go:12,79,163` and `ide_shell_browser_test.go:324`: concatenate `mustAsset(t, "dashboard-ide-shell.css")` + `mustAsset(t, "dashboard-ide-shell-handles.css")` so `.daemon-confirm-banner` (`L649`) and Phase 1–3 assertions cover both parts (keeping `:158` `dashboardStyleFiles` order check intact).
     - `cards_test.go:99`: concatenate `dashboardTestAsset("assets/dashboard-gallery.css")` + `dashboardTestAsset("assets/dashboard-gallery-dock.css")` (matching that site's `"assets/"`-prefixed convention) so the negative `gal-dot-close` check covers both parts.
     - `ticketmap_assets_test.go:199-206`: add `"assets/dashboard-ide-shell-handles.css"`, `"assets/dashboard-rail-leads-compact.css"`, and `"assets/dashboard-gallery-dock.css"` to the retired-selector scan list.
     - `rail_actions_browser_test.go:20-25`: add `"dashboard-rail-leads-compact.css"` immediately after `"dashboard-rail-leads.css"`.
     - `auth_refresh_ui_test.go:95`: concatenate `mustAsset(t, "dashboard-rail-leads.css")` + `mustAsset(t, "dashboard-rail-leads-compact.css")` for parity.
     - `hover_invalidation_browser_test.go:32-38` + `testdata/hover-invalidation.browser.cjs:11-16`: pass/load both `dashboard-rail-leads.css` and `dashboard-rail-leads-compact.css` (or load via `readAssetSource` in the browser script) so hover-invalidation covers the full sheet.
3. **Register in `testdata/asset-source.cjs:39` & update direct Node/browser readers:**
   - Add 4 ordered fragment entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-layout.css": ["dashboard-layout.css", "dashboard-layout-explorer.css"]`
     - `"dashboard-gallery.css": ["dashboard-gallery.css", "dashboard-gallery-dock.css"]`
     - `"dashboard-rail-leads.css": ["dashboard-rail-leads.css", "dashboard-rail-leads-compact.css"]`
     - `"dashboard-ide-shell.css": ["dashboard-ide-shell.css", "dashboard-ide-shell-handles.css"]`
   - Update `testdata/css-layers.test.cjs:20,37`: add `'dashboard-gallery-dock.css'` to `SMALL` and `assert.deepEqual(willChange('dashboard-gallery-dock.css'), [])`.
   - Update `testdata/gallery-unheld-asks.test.cjs:16`: switch `galleryCSS` to `readAssetSource('wsdashboard', 'dashboard-gallery.css')`.
   - Migrate raw readers to per-sheet `readAssetSource('wsdashboard', ...)` (NOT full `dashboard.css`): `frontend-idle.test.js:17-19,87`, `testdata/convo-scroll-lock.test.cjs:11`, `testdata/board-audit.browser.cjs:8-12`, `testdata/board-scroll-stability.browser.cjs:28`, and `testdata/note-typing.browser.cjs:24`.

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, and untouched-file guards** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 8 `.css` files.
   - Verify `cmp` exits 0 for all 4 originals:
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-explorer.css)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-gallery-dock.css)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads-compact.css)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell-handles.css)`
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go 'agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer*.css'`.
2. **Go suites** (`ws/exec.locked` for full/multi-package suites per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSClassesDoNotCollide|TestTicketmapAssets|TestCards|TestIdeShell|TestRailSubagentIconCSSContract|TestAuthRefresh' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node & opt-in browser tests:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/css-layers.test.cjs testdata/gallery-unheld-asks.test.cjs testdata/lead-popover.test.cjs testdata/convo-scroll-lock.test.cjs testdata/board-dial-and-preview.test.cjs)` and `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-idle.test.js)` (confirming zero new regressions vs pre-split HEAD).
   - Opt-in Playwright browser tests (`hover_invalidation_browser_test.go`, `rail_actions_browser_test.go`, `ide_shell_browser_test.go`, `testdata/board-audit.browser.cjs`, `testdata/board-scroll-stability.browser.cjs`, `testdata/note-typing.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.

### Result (c1a7feba80) - 2026-12-24

- Mechanically split all 4 oversized dashboard stylesheets verbatim (LF-only, 0 CR, `<= 30,720 B` each, exact zero-separator `cmp` byte parity vs `06f0f7a68740be42100e3be25a8461ed8f72228a`):
  - `dashboard-layout.css` (`23,608 B`) + `dashboard-layout-explorer.css` (`16,920 B`) = `40,528 B`
  - `dashboard-gallery.css` (`20,475 B`) + `dashboard-gallery-dock.css` (`19,778 B`) = `40,253 B`
  - `dashboard-rail-leads.css` (`27,508 B`) + `dashboard-rail-leads-compact.css` (`12,363 B`) = `39,871 B`
  - `dashboard-ide-shell.css` (`16,196 B`) + `dashboard-ide-shell-handles.css` (`19,784 B`) = `35,980 B`
- Updated `pages.go` (`dashboardStyleFiles`), `asset_source_test.go` (`TestDashboardAssetSourceAssembly`), `testdata/asset-source.cjs` (`fragments`), all 8 Go/browser-Go test readers, and 12 Node/browser JS readers (including 4 extra raw readers discovered by `git grep`: `testdata/board-scroll-p1-fixes.browser.cjs`, `testdata/board-scroll-update-boundary-fixture.cjs`, `testdata/board-snap-deck-0512.browser.cjs`, `testdata/board-viewport-live-blank.browser.cjs`).
- Preserved per-sheet negative/byte-cap assertions per `(6950)`, added `dashboard-gallery-dock.css` to `SMALL` and `willChange === []` in `testdata/css-layers.test.cjs`, switched `testdata/gallery-unheld-asks.test.cjs` to `readAssetSource`, and left all guarded files (`.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, `css_animation_invariant_test.go`, `pages_script_map.go`, `ext-chat-drawer*.css`) untouched.
- Verification:
  - Byte caps (`<= 30,720 B`), 0 CR, `cmp` concat parity, and untouched-file `git diff --exit-code`: PASS.
  - `go vet ./internal/wsdashboard`, focused `internal/wsdashboard` tests (`7.835s`), `internal/frontendcontract` (`8.574s`), `TestCommonCodeHasNoHarnessNameBranch` (`3.303s`), `TestTestwaitRatchet|TestWindowsTestStaticGuards` (`6.549s`), `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: PASS.
  - Targeted Playwright Go browser tests (`TestHoverInvalidationBrowser`, `TestIdeShellPhase3AssetsAndTopbarJS`, `TestRailActionsBrowser`): PASS (`16.151s`).
  - Pure-Node suites (`gallery-unheld-asks`, `lead-popover`, `convo-scroll-lock`, `board-dial-and-preview`): `76/76` PASS.
  - Pre-existing baseline failures verified at `06f0f7a68740be42100e3be25a8461ed8f72228a`: `testdata/css-layers.test.cjs` (`3/6` fail: `dashboard-companion.css` `backdrop-filter=2`, `dashboard-voice.css` `will-change=0`, total `:has(=117 > 58` unchanged; `file size ceilings` and `dashboard-gallery-dock.css` `will-change` PASS), `frontend-idle.test.js` (`3/10` fail: `dashboard-rail-leads.css` `drop-shadow(=5`, `dashboard-voice.css` missing stepped voice LED, 8 `:has()` in untouched files). Full non-short `internal/wsdashboard` timed out at `600s`; short `internal/wsdashboard` (4,204 tests) hit `5m` timeout during `TestHubClockReadsOnlyDueEvidenceAndRechecksLegacyHeartbeats` (passes in `4.487s` in isolation).
- Review (`full`, clamped from `:large` to `:medium` matching worker tier; covered `06f0f7a68740be42100e3be25a8461ed8f72228a..c1a7feba806eb6bf315f81da62d3babf7ba0d995`): all 4 lenses (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) returned `clean` with `ws/review.receipt` recorded and zero `escalation:` signals. Baseline-only notes surfaced: `testdata/note-typing.browser.cjs:24` omits intervening `dashboardStyleFiles` entries in its `WS_NOTE_BASELINE` `css.replace(...)` list (pre-existing); `asset_source_test.go:47` omits `dashboard-webcard-native.css` (handled by `dashboardExpectedAssetFiles` at `:25`).
