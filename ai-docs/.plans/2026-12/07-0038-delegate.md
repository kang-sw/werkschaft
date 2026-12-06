# Delegate Plan: Panel Header — Remove Copy-Link Icon & Move Pencil Left of Chevron (T0)

- **Branch:** `impl/develop/wb-panel-header-remove-copylink-move-pencil` (base `develop @ 92cf5423a`)
- **Compatibility:** T0 (pure UI template/CSS/JS/i18n cleanup; no protocol or persisted store changes)
- **Owner directive (`(2701)`):** Remove the panel header copy-link icon (`.pflink`) because it looks confusingly similar to the pencil/note icon, and move the pencil note button (`.pfmention`) immediately to the left of the collapse chevron (`.pchev`).

## Scope & Required Changes

1. **Remove panel copy-link icon & menu (`.pflink` / `.pfmenu`)**:
   - `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (around line 77; also check `page-board.tmpl` / `page-history.tmpl` if present): remove `button.ibtn.pflink`.
   - `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css`: remove `.pflink` rules (`:217-219`, `:381-383`) and any `.pfmenu` CSS rules that have no other consumer in `wswhiteboard`/`wsdashboard`.
   - `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js`: remove `.pflink` selector exclusions and `.pfmenu` menu-building/copy handlers (`:131`, `:140`, `:232-306`), while preserving panel folding (`.pmark`, `.pchev`), `.pfmention` click-exclusion, and panel version/hash navigation (`#pN`, `#eN`).
   - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales): remove the 6 now-unused keys (`js.wb.link.copy`, `js.wb.link.latest`, `js.wb.link.latest.now`, `js.wb.link.latest.old`, `js.wb.link.this`, `js.wb.link.this.desc`). **Keep** `js.wb.copy.done` (used by `code.js`) and `wb.panel.latestlink` (panel anchor).

2. **Move pencil note button (`.pfmention`) immediately to the left of `.pchev`**:
   - In `page.tmpl:77`, place `button.ibtn.pfmention` immediately before `<span class="pchev" ...>` so it renders directly to the left of the chevron.
   - Check where dashboard-docked mode injects `.d-max` / `.d-min` / `.ppin` (e.g. `wsdashboard/assets/dashboard-board.js` or `panelcard` insertion logic): ensure `.pfmention` sits **immediately to the left of `.pchev`** (i.e., if dashboard controls insert before `.pchev`, insert them before `.pfmention` instead, so visual right-edge order is `... [d-max/d-min/ppin] [pfmention (pencil)] [pchev (chevron)]`!).
   - In `page-stream.css` sticky header rules (`.wb-panel-stuck`, `:369-383`): adjust flex `order` so `.pfmention` is immediately to the left of `.pchev` in sticky headers too (zero gap/intervening button between `.pfmention` and `.pchev`), and check visual spacing/padding/hover/focus-visible parity in both light and dark modes (read `ai-docs/manuals/dashboard-style.md` first).

3. **Overlap Guard (Main Lead CLEAR boundary)**:
   - **DO NOT TOUCH**: `wswhiteboard/assets/page-sticky.css`, `viewer.css`, `viewer.js`, `wsdashboard/assets/cards-sheet.js`, `dashboard-shell-bridge.js`, `dashboard-shell-host.js`.

4. **Tests & Verification**:
   - Update `wswhiteboard/testdata/panel-header-rows.browser.cjs` + `panel_header_rows_browser_test.go`: remove `.pflink`/`.pfmenu` assertions; add explicit DOM & bounding-box geometry assertions verifying `.pflink` is absent and `.pfmention` sits immediately to the left of `.pchev` in BOTH normal and sticky headers across standalone and dashboard-docked views (light/dark, narrow/wide).
   - Update `wswhiteboard/testdata/panel-versions.browser.cjs` + `panel_versions_browser_test.go`: remove copy-link menu assertions while preserving version switching and `#pN`/`#eN` arrival URL checks.
   - Run:
     - `cd agents-plugin-tool && go test -race ./internal/wsi18n/...`
     - `cd agents-plugin-tool && WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright go test -race ./internal/wswhiteboard/...`
     - Targeted dashboard tests (`TestPanelCard*`, `TestTopicNote*`, `TestComposerPendingNav*`, `TestCSSClassesDoNotCollideAcrossModules`) — build frontend assets only if needed for dashboard browser tests without staging untracked generated files.
     - `cd agents-plugin-tool && GOOS=windows go vet ./internal/wswhiteboard/... ./internal/wsi18n/... ./internal/wsdashboard/...`
     - `git diff --check`
   - Commit cleanly via `ws/git.commit` on `impl/develop/wb-panel-header-remove-copylink-move-pencil` (clean `ws/git.status`, no merge/push).
