---
title: 세션 레일 워크스페이스 헤더 버튼 통합·호버 오버레이 및 접힘 시 배지 표시 개편
---

# Clean Up Session Rail Workspace Headers with Consolidated Overflow Menu, Hover Fade Overlay, and Collapsed-Only Count Badges

## Background

In the dashboard session rail, top-level registered workspace headers (`.wsbar`), especially plain-folder workspaces, lay out up to six inline control slots (archive, deleted, `git init` / add-worktree, `+`, `×`, project settings gear) plus the right-end active session count pill (`.ct`) on a single narrow row. Even at rest without hover, `×` (`.rforget`) and the project settings gear (`r-config-gear`) use `opacity: 0` while remaining `flex: none` items, and `.rficons` (archive/deleted) always reserve space even when `data-empty="1"`. As a result, plain-folder names and paths truncate aggressively (e.g. `D:\Worksp...`) with a visible blank gap before the count pill.

Git branch/worktree sub-rows (`.wthd`) already show their session-count rollup (`.wt-rollup`) only when collapsed and hide it on hover/focus. Applying the same collapsed-only count rule to top-level workspace headers and consolidating secondary actions into a single `'...'` overflow menu inside a zero-resting-footprint hover/focus overlay maximizes workspace name/path legibility while keeping primary actions fast and accessible.

## Decisions

- **Apply button consolidation uniformly to top-level plain-folder AND Git-repo `.wsbar` headers (`(10394)=a`):** Consolidate secondary workspace actions (`보관함`, `삭제된 세션`, plain-folder `git init` / Git-repo `워크트리 추가`, `프로젝트 설정`, plus existing right-click header actions `폴더 열기` and `절대 경로 복사`) into a single `'...'` overflow popover menu (`.rpop.rmenu.lmenu-pop` pattern) on both plain-folder and Git-repo `.wsbar` headers. Keep Git branch/worktree sub-rows (`.wthd`) unchanged in this ticket.
  - *Rejected:* Also consolidating `.wthd` branch/worktree sub-row controls (`(10394)=b`, hides frequent parallel-worktree toggle one click deeper and expands scope); applying button consolidation to plain folders only while leaving Git-repo `.wsbar` headers unchanged (`(10394)=c`).
- **Hover/focus/menu-open right-edge overlay for all remaining header controls (`(10395)=a`):** At rest on an expanded `.wsbar`, display zero inline buttons and zero count pill so `[icon] Name + Path` uses the full row width. Reveal the compact action tray (`+`, `...`, `×` on plain folders; `...`, `×` on Git repos) ONLY on `:hover`, `:focus-within`, or while the `'...'` menu is open, positioned as a right-edge overlay with a smooth tonal gradient fade matching the hovered `.wsbar` surface so the workspace name/path never shifts horizontally. Retain accessible touch/coarse-pointer visibility without overlapping the collapsed count badge. Keep urgent non-zero pending approval chips (`.chip.perm`) always visible outside the fade overlay.
  - *Rejected:* Keeping `'...'` faintly visible at rest (~26px permanently reserved) while only hiding `+`/`×` (`(10395)=b`); normal-flow `opacity: 0` placeholders that still shrink the workspace name/path.
- **Approved interactive visual reference (`(10396)=a`):** Track the Owner-approved Before/After mockup at `ai-docs/assets/mockups/261229/session-rail-header/index.html` (with sibling `styles.css` and `app.js`), matching Werkschaft dark/light tonal surface tokens and borderless styling.
  - *Rejected:* Skipping interactive mockup review before ticketing (`(10396)=b`).
- **Plain-folder hover button order (`(10397)=a`):** Order plain-folder hover controls left-to-right as `[ + ] [ ... ] [ × ]` (placing `'...'` between frequent `+` and destructive `×` to prevent misclicks); Git-repo headers have no top-level `+` and order `[ ... ] [ × ]`.
  - *Rejected:* `[ ... ] [ + ] [ × ]` placing `+` and `×` directly adjacent (`(10397)=b`).
- **Collapsed-only count badge & collapsed-hover swap (`(10398)=a`):** Hide `.ct` on registered `.wsbar` headers (both plain folders and Git repos) when expanded and show it ONLY when collapsed (`.rws.col`); likewise hide `.unreg-count` on `details.rws-unreg[open] > summary.unreg-sum` and show it only when collapsed. When hovering, focusing, or opening `'...'` on a collapsed `.wsbar`, temporarily hide `.ct` and reveal the action tray overlay in its place (matching `.wthd` `.wt-rollup` hover behavior).
  - *Rejected:* Keeping `.ct` visible at the right edge while overlaying the action tray to its left on collapsed hover (`(10398)=b`).
- **Preserve existing `1.5s` forget-hold safeguard:** Keep `.rforget` (`×`) at its existing production `1500ms` (`--d-hold-dur`) radial hold duration (the mockup uses `1000ms` solely for quick interactive preview).

## Open Decision Queue

Last ID: (10402)

- (10400) [open] [technical] Project settings carrier & active indicator, overflow menu permission/read-only gates, Copy Path in read-only mode, 1.5s hold preservation, 11-locale i18n, and test updates —
  - **Settings carrier & active indicator:** Keep `data-scope-entry="project"`, `data-settings-target="{{.SettingsID}}"`, optional `data-settings-worktree`, and `aria-current="page"` (maintained by `railSettingsMark` in `dashboard-rail.js:145-155`) on the `.wsbar` `'...'` overflow trigger button AND propagate them to the generated `'프로젝트 설정'` menu item (updating `dashboard-rail.js:396` focus return list from `.r-config-gear` to the overflow trigger), so `frontend/src/lib/workflow-mode-ui-core.ts:295-302`, `shell.js:431-462`, `dashboard-new-session.js:387-388`, `dashboard-rail-render.js:243-247` (`railGearOpen`), and `dashboard-shell-host.js:166-172` keep working intact without breaking active-project resolution or settings deep links, over removing `[data-scope-entry="project"]` from `.wsbar` and rewriting every consumer.
  - **Overflow menu gates & read-only Copy Path:** Mirror all existing server/client gates inside the `'...'` popover (`보관함 (N)` and `삭제된 세션 (N)` preserving `data-k`/`data-count`/`data-empty` with no native `disabled` attribute per `rail_lifecycle_test.go:210-218` and hiding under `html:not([data-sysopen])` per `dashboard-rail-leads.css:1-30`; `워크트리 추가` when Repo && `CanAdd`; `git init` when `!Repo && CanAdd && data-sysopen`; `프로젝트 설정` when root `data-can-control`; divider; `폴더 열기` when `data-sysopen`; `절대 경로 복사` always for registered `.wsbar`). Because `절대 경로 복사` is always valid on registered `.wsbar` (matching existing right-click `railHeaderMenu` in `dashboard-rail-row-menu.js:380-431`), keep `'...'` available in read-only/non-sysopen mode showing only permitted items (hide `'...'` only if zero items remain), over omitting Copy Path to hide `'...'` in read-only mode.
  - **Forget hold inside overlay tray:** Keep `.rforget` (`×`) directly inside `.wsbar`'s overlay tray with `position:relative; overflow:hidden; isolation:isolate` so delegated `WsHoldConfirm` on `railEl` (`dashboard-rail-forget.js:1-12`) and `1500ms` radial fill (`dashboard-rail-overlays.css:52-62`) work unmodified, over moving `×` into a body-appended popover.
  - **i18n & test matrix:** Add a new `'...'` workspace-actions trigger label/title key (`rail.ws.more`) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (English + Korean + remaining 9 locales, zero duplicate keys) over `en.json`-only fallback; update `rail_test.go`, `railgitinit_test.go`, `rail_lifecycle_test.go`, `testdata/rail-wsbar.browser.cjs`, `rail_wsbar_browser_test.go`, `frontend-settings-gear-scope.test.js`, and `frontend-settings.test.js` for the `.ws-tray` / `'...'` menu / collapsed-only `.ct` layout while keeping all gate, scope, and no-horizontal-shift assertions intact.
- (10401) [open] [announced] Ticket placement, stem, approved mockup tracking, and compatibility tier — Standalone `feat` ticket `261229-feat-session-rail-workspace-header-cleanup` drafted in `todo/` on branch `impl/develop/ticket-session-rail-header`, tracking approved mockup files `ai-docs/assets/mockups/261229/session-rail-header/{index.html,styles.css,app.js}` alongside the ticket; T0 compatibility tier (`ai-docs/manuals/release-compatibility.md`, pure client template/CSS/JS/i18n overhaul with zero wire/store/manifest changes).

## Constraints

- **Compatibility tier:** T0 (`ai-docs/manuals/release-compatibility.md`) — client-only dashboard rail template, CSS, JS, and i18n update; no MCP tool, wire API, on-disk store, or manifest change.
- **Binding manuals (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Visual & layout invariants:**
  - Zero horizontal shift of `.wstog` / `.nm` / `.pp` when hovering, focusing, or opening `'...'` (overlay tray must not alter normal flex width of `.wstog`).
  - Match dark/light tonal surface tokens in `dashboard-rail.css` and `ai-docs/manuals/dashboard-style.md` (no hard borders, smooth right-edge gradient matching hovered `.wsbar` background).
  - Keyboard accessibility: `'...'` popover uses `role="menu"` / `role="menuitem"`, `ArrowUp`/`ArrowDown`/`Home`/`End`/`Escape`, outside-click close, body-appended positioning via `WsRail.popPlace` (never clipped by rail overflow), and focus return to the `'...'` trigger.
  - Touch (`@media (hover: none), (pointer: coarse)`): keep action controls discoverable without obscuring collapsed `.ct`.
  - Do not modify `.wthd` Git branch/worktree sub-rows or `.chip.perm` urgency visibility.
- **Confidentiality (`rule.abstract-benchmark-as-legacy-cpp-20261228`):** Keep all tests, fixtures, and mockups strictly generic/synthetic.

## Phases

### Phase 1: Overhaul Top-Level Workspace Headers, Consolidated `'...'` Menu, and Collapsed-Only Count Badges

**Target files (grounded):**
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (lines 642, 657, 674-675, 800)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-overlays.css` (verify `.rforget` `1500ms` radial hold inside `.ws-tray`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js` (`railSettingsMark`, focus return list)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions-drag.js` (wire `'...'` trigger click & preserve `.wstog`/`.rnew`/`.rforget` handlers)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-row-menu.js` (build unified registered-workspace `'...'` popover menu via `.rpop.rmenu.lmenu-pop` + `WsRail.popPlace`, reusing `railHeaderMenu` open-folder/copy-path + archive/deleted fold-dialog + add-worktree + git-init + project-settings handlers)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-render.js` (`railGearOpen` compatibility)
- `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locale files for `rail.ws.more`)
- Tests: `agents-plugin-tool/internal/wsdashboard/rail_test.go`, `railgitinit_test.go`, `rail_lifecycle_test.go`, `rail_wsbar_browser_test.go`, `testdata/rail-wsbar.browser.cjs`, `frontend-settings-gear-scope.test.js`, `frontend-settings.test.js`

**Implementation scope:**
1. **Template & DOM structure (`dashboard.tmpl`):**
   - On registered `.wsbar` headers (both plain folder and Git repo), remove inline `.rficons`, `.radd[data-add="wt"]`, `.rgit`, and inline `r-config-gear` buttons from the flex row, carrying any server-rendered metadata (archive/deleted counts & empty markers, `CanAdd` / repo flag, settings target/worktree) cleanly as data attributes on `.wsbar` and/or the `'...'` overflow trigger button.
   - Render `.ws-tray` containing ONLY `[+][...][×]` on plain folders (gated by `CanSpawn` / `Stored`) and `[...][×]` on Git repos (gated by `Stored`), keeping `.chip.perm` (when non-zero) and `.ct` outside `.ws-tray`.
   - Keep `data-scope-entry="project"`, `data-settings-target`, optional `data-settings-worktree`, and active `aria-current="page"` wiring intact so `workflow-mode-ui-core.ts`, `shell.js`, `dashboard-new-session.js`, and `railSettingsMark` work without regression.
2. **CSS layout, fade overlay & collapsed-only count (`dashboard-rail.css`, `dashboard-rail-popovers.css`, `dashboard-rail-leads.css`):**
   - Hide `.ct` on expanded `.rws:not(.col) > .wsbar` and show `.ct` only on `.rws.col > .wsbar`; hide `.unreg-count` on `details.rws-unreg[open] > summary.unreg-sum` and show it only when collapsed.
   - Position `.ws-tray` as a right-edge absolute overlay (`pointer-events: none; opacity: 0` at rest) with a tonal left-edge gradient fade matching the hovered `.wsbar` surface; reveal (`opacity: 1; pointer-events: auto`) on `.wsbar:hover`, `.wsbar:focus-within`, or `.wsbar[data-menu-open="1"]` (and subtle resting access under `@media (hover: none), (pointer: coarse)` offset left of collapsed `.ct`).
   - On collapsed `.rws.col > .wsbar` hover/focus/menu-open, hide `.ct` while `.ws-tray` is visible (matching `.wthd` `.wt-rollup`).
   - Style active project-settings indication subtly on `'...'` (`aria-current="page"`) and inside the open popover item.
   - Ensure `.rforget` inside `.ws-tray` retains `position: relative; overflow: hidden; isolation: isolate` and `1500ms` radial hold feedback.
3. **Unified `'...'` popover menu (`dashboard-rail-row-menu.js`, `dashboard-rail-interactions-drag.js`):**
   - Clicking `'...'` (or pressing Enter/Space on it) opens a `.rpop.rmenu.lmenu-pop` menu positioned via `WsRail.popPlace`, sets `data-menu-open="1"` and `aria-expanded="true"` while open, and clears them + returns focus to `'...'` on close (`Escape`, outside click, item activation).
   - Populate menu items strictly honoring every gate:
     1. `보관함 (N)` (`data-k="arch"`, `data-count`, `data-empty`, no native `disabled`, hidden when `!data-sysopen`) -> opens fold dialog
     2. `삭제된 세션 (N)` (`data-k="del"`, `data-count`, `data-empty`, no native `disabled`, hidden when `!data-sysopen`) -> opens fold dialog
     3. Git repo + `CanAdd`: `워크트리 추가` -> opens add-worktree popover; Plain folder + `CanAdd` + `data-sysopen`: `git init` -> triggers `railGitInit`
     4. Root `data-can-control`: `프로젝트 설정` (reflecting `aria-current="page"` when active) -> triggers `railGearOpen`
     5. Divider (only when items exist on both sides)
     6. `data-sysopen`: `폴더 열기`
     7. Always (registered `.wsbar`): `절대 경로 복사`
   - Keep right-click / `Shift+F10` header context menu consistent or delegating cleanly without breaking `.wthd` context menus.
4. **i18n & asset sync:**
   - Add `rail.ws.more` to all 11 tables in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
   - Rebuild/verify frontend assets (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py` if applicable).

## Verification

1. **Fast unit, i18n, and contract gates** (from `agents-plugin-tool/`):
   - `go test ./internal/wsi18n/...` (keys, duplicate keys, fallback parity)
   - `go test ./internal/wsdashboard -run "TestRail|TestWorkspaceRoutes"` (covering `rail_test.go`, `railgitinit_test.go`, `rail_lifecycle_test.go`, `workspace_routes_test.go`)
   - `node --test internal/wsdashboard/assets/frontend-settings-gear-scope.test.js internal/wsdashboard/assets/frontend-settings.test.js internal/wsdashboard/assets/new-session.test.js` (or matching Node test invocation used by CI)
   - `npm run --prefix frontend verify` and `go test ./internal/frontendcontract/...`
2. **Targeted browser & visual verification:**
   - `go test -tags browser ./internal/wsdashboard -run "TestRailWsbar|TestRailNavigation"` covering:
     - Expanded `.wsbar` has zero resting button width footprint and hides `.ct` / `.unreg-count`; collapsed `.wsbar` shows `.ct` and hides it on hover/focus/menu-open while showing `.ws-tray`.
     - Zero horizontal layout shift of `.wstog`/`.nm`/`.pp` on hover/focus/menu-open at narrow rail widths (e.g. 220px–260px).
     - Plain-folder `[+][...][×]` order, Git-repo `[...][×]` order, urgent `.chip.perm` always visible, `'...'` popover keyboard nav (`ArrowUp`/`ArrowDown`/`Escape`) & permission/read-only gates, active project settings highlight, and `.rforget` `1500ms` hold.
   - Side-by-side visual comparison of live desktop/browser capture (Dark & Light, narrow ~260px rail, expanded resting, expanded hovered, collapsed resting, collapsed hovered, `'...'` menu open) against the approved mockup `ai-docs/assets/mockups/261229/session-rail-header/index.html`, verifying parity.
   - Record any omitted broad browser suites in `### Result` per `frontend-fast-verify-policy-20261213`.
