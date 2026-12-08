# Delegate Implementation Plan: Default Card-Style Session Rail

- **Branch:** `impl/develop/feat-rail-default-card-style`
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment`
- **Owner Decision:** `(2907)=a`, `(2910)=b` (2026-12-08)

## Required Manuals
Read `ai-docs/manuals/dashboard-style.md` before editing any CSS under `agents-plugin-tool/internal/wsdashboard/assets/`.

## Goal
Make the rounded repo-group card layout (`#rlist` 8px gutter/gap, `.rws` and `details.rws-unreg` rounded cards) the **default** rendering style of the session rail (`#rail` / `#rlist`) even when Companion/Scenery is off or in `bottom`/`scene-front` modes, following Werkschaft's **borderless Material tonal surface** rule (`ai-docs/manuals/dashboard-style.md`), while preserving translucent glass + `1px` rim card styling when Companion is in `menu-slot` / `menu-full` modes.

## Specific Requirements

1. **Default Card Layout & Borderless Tonal Contrast (`dashboard-rail.css`, `dashboard-ide-shell.css`, `dashboard-home-rail.css`, `dashboard-rail-popovers.css`)**
   - Promote `#rlist` card layout defaults into `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`:
     - `padding-top: 8px`, `padding-bottom: 8px`, `padding-left: var(--gutter, 8px)`, `padding-right: max(0px, calc(var(--gutter, 8px) - var(--rail-list-scrollbar, var(--companion-list-scrollbar, 0px))))`, `gap: 8px`.
     - Make `.rws` and `details.rws-unreg` default rounded cards: `flex: none; margin-top: 0; border-radius: 10px; overflow: hidden; background: var(--wb-card); contain: layout style paint;`.
     - Remove legacy `.rws + .rws { margin-top: 8px; }` and `details.rws-unreg { margin-top: 8px; background: transparent; }` rules that conflict with uniform `gap: 8px` card stacking.
   - **Borderless Tonal Backdrop when Scenery is off:**
     - Currently `.rail` uses `background: var(--wb-card)` (`dashboard-rail.css:15`, `dashboard-ide-shell.css:610`, `dashboard-home-rail.css:28`), which produces zero tonal contrast behind `--wb-card` `.rws` cards in dark mode.
     - Step `.rail` background down to a deeper tonal backdrop (`var(--wb-bg)` or `var(--d-stage-bg)` — verify light and dark token values in `agents-plugin-tool/internal/wswhiteboard/assets/page.css` and `dashboard-ide-shell.css` so both themes have crisp borderless contrast between `.rail` and `--wb-card` `.rws` cards without `1px` hairlines!).
     - Check `.rhd` (rail header) and `.rfoot` (rail footer) surfaces, `.wsbar` (`var(--wb-topic)`), and `.rs` / `.rs:hover` / `.rs.cur` (`--rs-ground`) inside `--wb-card` cards across light/dark modes, IDE shell (`[data-shell]`), Home docked rail (`[data-home-rail]`), and narrow (`<1600px`) slide-over drawer.

2. **Preserve `menu-slot` / `menu-full` Translucent Glass Overrides (`dashboard-companion-window-modes.css`)**
   - Keep `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-window-modes.css` rules strictly scoped to `scene-front` / `menu-slot` / `menu-full` (verify `agents-plugin-tool/internal/wsdashboard/frontend-companion-window-modes.test.js:433-466` passes untouched or with accurate expectations).
   - Retain `82%` `--wb-card` translucent card background, `inset 0 0 0 1px var(--wb-line), var(--wb-shadow)`, `88%` `--wb-topic` `.wsbar`, `10%` `--wb-primary` `.rs:hover`, `border-radius: 10px`, `contain: layout style paint`, and `8px` symmetric gutters in `menu-slot`/`menu-full` so `testdata/companion-window-modes.browser.cjs:414-459` passes cleanly.

3. **Symmetric Scrollbar Gutter Everywhere (`dashboard-rail.js` / `dashboard-companion-stage-bay.js`)**
   - Currently `dashboard-companion-stage-bay.js:77-89` only writes `--companion-list-scrollbar` (`list.offsetWidth - list.clientWidth`) when `companionWindowMode` is `menu-slot` or `menu-full`, and clears it otherwise.
   - Measure `#rlist`'s scrollbar width (`Math.max(0, list.offsetWidth - list.clientWidth)`) unconditionally in `dashboard-rail.js` (e.g., setting `--rail-list-scrollbar` on `#rail` on init, resize, and rail DOM re-render) while ensuring `dashboard-companion-stage-bay.js` remains compatible and does not break `menu-slot`/`menu-full` gutter assertions.

4. **Verification & Tests**
   - Do **NOT** run `go test` locally on Windows (AhnLab V3 rule). Fast local `node --test` (1-3s) is fine.
   - Run Go and Playwright browser tests on `w5090` via:
     `bash D:/sys_lock.sh remote w5090 parallel-run rail-card-style 20 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; export WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && ...'`
   - Inspect exact test names in `agents-plugin-tool/internal/wsdashboard/*_test.go` and verify:
     - `TestCSSClassesDoNotCollideAcrossModules` (or equivalent CSS collision test)
     - `frontend-companion-window-modes.test.js`
     - `rail-wsbar.browser.cjs` (`.wsbar` right-edge alignment & no horizontal overflow)
     - `companion-window-modes.browser.cjs` (`menu-slot`/`menu-full` glass card & symmetric gutter assertions)
     - Rail hover & Home rail / IDE shell browser tests covering `#rail` / `.rws`
   - Add a focused test assertion verifying default (Scenery-off) `.rws` card rendering (`border-radius: 10px`, borderless tonal backdrop separation between `.rail` and `.rws`, no `1px` border hairline in default mode, and no horizontal overflow).

## Boundaries
- Commit cleanly on `impl/develop/feat-rail-default-card-style` with `ws/git.commit` (including `## AI Context`).
- Do **NOT** push or merge to `develop`.
- Do **NOT** touch unrelated files or stage untracked artifacts.
- Return a concise `delegate-report` block with commit SHA, changed files, test commands & exact outputs, and any visual/CSS caveats observed.
