---
title: 세션 레일 워크스페이스 헤더 버튼 통합·호버 오버레이 및 접힘 시 배지 표시 개편
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a27360cfa779b86d
sage-review-completeness-reviewed: a27360cfa779b86d
promoted: 2026-12-29
completed: 2026-12-29
---

# Clean Up Session Rail Workspace Headers with Consolidated Overflow Menu, Hover Fade Overlay, and Collapsed-Only Count Badges

## Background

In the dashboard session rail, top-level registered workspace headers (`.wsbar`), especially plain-folder workspaces, lay out up to six inline control slots (archive, deleted, `git init` / add-worktree, `+`, `×`, project settings gear) plus the right-end active session count pill (`.ct`) on a single narrow row. Even at rest without hover, `×` (`.rforget`) and the project settings gear (`r-config-gear`) use `opacity: 0` while remaining `flex: none` items, and `.rficons` (archive/deleted) always reserve space even when `data-empty="1"`. As a result, plain-folder names and paths truncate aggressively (e.g. `D:\Worksp...`) with a visible blank gap before the count pill.

Git branch/worktree sub-rows (`.wthd`) already show their session-count rollup (`.wt-rollup`) only when collapsed and hide it on hover/focus. Applying the same collapsed-only count rule to top-level workspace headers and consolidating secondary actions into a single `'...'` overflow menu inside a zero-resting-footprint hover/focus overlay maximizes workspace name/path legibility while keeping primary actions fast and accessible.

## Decisions

- **Apply button consolidation uniformly to top-level plain-folder AND Git-repo `.wsbar` headers (`(10394)=a`):** Consolidate secondary workspace actions (`보관함`, `삭제된 세션`, plain-folder `git init` / Git-repo `워크트리 추가`, `프로젝트 설정`, plus existing right-click header actions `폴더 열기` and `절대 경로 복사`) into a single `'...'` overflow popover menu (`.rpop.rmenu.lmenu-pop` pattern) on both plain-folder and Git-repo `.wsbar` headers (`보관함` / `삭제된 세션` on plain folders only per `(10427)=a`). Keep Git branch/worktree sub-rows (`.wthd`) unchanged in this ticket.
  - *Rejected:* Also consolidating `.wthd` branch/worktree sub-row controls (`(10394)=b`, hides frequent parallel-worktree toggle one click deeper and expands scope); applying button consolidation to plain folders only while leaving Git-repo `.wsbar` headers unchanged (`(10394)=c`).
- **Hover/focus/menu-open right-edge overlay for all remaining header controls (`(10395)=a`):** At rest on an expanded `.wsbar`, display zero inline buttons and zero count pill so `[icon] Name + Path` uses the full row width. Reveal the compact action tray (`+`, `...`, `×` on plain folders; `...`, `×` on Git repos) ONLY on `:hover`, `:root:not([data-rail-ptr]) … :focus-within` (per `(10432)`), or while the `'...'` menu is open, positioned as a right-edge overlay with a smooth tonal gradient fade matching the hovered `.wsbar` surface so the workspace name/path never shifts horizontally. Retain accessible touch/coarse-pointer visibility without overlapping the collapsed count badge. Keep urgent non-zero pending approval chips (`.chip.perm`) always visible outside the fade overlay.
  - *Rejected:* Keeping `'...'` faintly visible at rest (~26px permanently reserved) while only hiding `+`/`×` (`(10395)=b`); normal-flow `opacity: 0` placeholders that still shrink the workspace name/path.
- **Approved interactive visual reference (`(10396)=a`):** Track the Owner-approved Before/After mockup at `ai-docs/assets/mockups/261229/session-rail-header/index.html` (with sibling `styles.css` and `app.js`), matching Werkschaft dark/light tonal surface tokens and borderless styling.
  - *Rejected:* Skipping interactive mockup review before ticketing (`(10396)=b`).
- **Plain-folder hover button order (`(10397)=a`):** Order plain-folder hover controls left-to-right as `[ + ] [ ... ] [ × ]` (placing `'...'` between frequent `+` and destructive `×` to prevent misclicks); Git-repo headers have no top-level `+` and order `[ ... ] [ × ]`.
  - *Rejected:* `[ ... ] [ + ] [ × ]` placing `+` and `×` directly adjacent (`(10397)=b`).
- **Collapsed-only count badge & collapsed-hover swap (`(10398)=a`):** Hide `.ct` on registered `.wsbar` headers (both plain folders and Git repos) when expanded and show it ONLY when collapsed (`.rws.col`); likewise hide `.unreg-count` on `details.rws-unreg[open] > summary.unreg-sum` and show it only when collapsed. When hovering, focusing, or opening `'...'` on a collapsed `.wsbar`, temporarily hide `.ct` and reveal the action tray overlay in its place (matching `.wthd` `.wt-rollup` hover behavior).
  - *Rejected:* Keeping `.ct` visible at the right edge while overlaying the action tray to its left on collapsed hover (`(10398)=b`).
- **Preserve existing `1.5s` forget-hold safeguard:** Keep `.rforget` (`×`) at its existing production `1500ms` (`--d-hold-dur`) radial hold duration (the mockup uses `1000ms` solely for quick interactive preview).

- **Project settings carrier, permission gates, hold duration, i18n, and tests (`(10400)=a`):** Confirmed under Owner's verified active per-topic rubber-stamp delegation. Preserve `data-scope-entry="project"`, `data-settings-target`, and `aria-current` on the '...' trigger and propagate them to the generated '프로젝트 설정' menu item. Apply the existing permission/read-only gates consistently across every menu action, with `절대 경로 복사` always available for registered workspaces. Keep the `1500ms` ('×') hold duration inside the header overlay. Add the '...' accessibility label/title key (`rail.ws.more`) to all 11 locale tables and update the unit, browser, and settings tests.
  - *Rejected:* Removing or rewriting existing settings callers/carriers, or adding an English-only i18n key.
- **Standalone ticket and approved mockup tracking (`(10401)=a`):** Confirmed under Owner's verified active per-topic rubber-stamp delegation. Keep this as the standalone `feat` ticket `261229-feat-session-rail-workspace-header-cleanup` in `todo/` on branch `impl/develop/ticket-session-rail-header`, tracking the three approved mockup files (`index.html`, `styles.css`, `app.js`) with Compatibility Tier T0.
- **Immediate Sage review and Home Mac handoff (`(10402)=a`):** Confirmed under Owner's verified active per-topic rubber-stamp delegation. Proceed immediately with Sage design and completeness review, promote the ticket to `ready/`, and hand off execution to Home Mac.
  - *Rejected:* Option b — park the ticket in the `todo/` backlog.
- **`'...'` trigger takes precedence over the generic settings-entry handling (`(10429)`):** Because the trigger keeps `data-scope-entry="project"` per `(10400)=a`, its activation opens the menu before the generic `[data-scope-entry]` rail click delegate can call `railGearOpen`, and its display is exempt from the `.rail [data-scope-entry] { display: none }` rule, so it also renders without `data-can-control` (where the menu still offers `절대 경로 복사`). Only the generated `프로젝트 설정` item calls `railGearOpen`.
  - *Rejected:* Letting the generic delegate and hide rule apply to the trigger (a click opens settings instead of the menu, and viewers without `data-can-control` lose the menu).
- **Keep the existing archive/deleted visibility gate (`(10430)`):** `보관함` / `삭제된 세션` menu items carry no `data-sysopen` gate, because `(10400)=a` keeps existing gates and today's `.rfh` buttons have none.
  - *Rejected:* Hiding both items when `!data-sysopen` (new restriction that removes list access from read-only viewers).
- **Drag-only archive/delete drop targets on plain folders (`(10426)=a`):** Show archive and delete drop targets in the plain-folder header's right-edge overlay only while an eligible session is being dragged. This preserves the existing drag-to-archive / drag-to-delete gesture without changing the approved resting or hover layout.
  - *Rejected:* Dropping the gesture for plain folders and relying on row archive/delete actions.
- **No archive/deleted items in the Git-repo `'...'` menu (`(10427)=a`):** Omit `보관함` / `삭제된 세션` on Git repos and keep the per-worktree `.wthd` buttons as the entry, because repo sessions live under worktrees and repo-level counts are always empty. This deliberately deviates from the approved mockup's Git-repo menu.
  - *Rejected:* Aggregating all worktrees into a new repo-level count and dialog.
- **Supersession of `b3d1078137` for `.wsbar` only (`(10428)=a`):** `(10395)=a` supersedes the 2026-12-06 "keep rail actions visible" change for top-level `.wsbar` headers. `.wthd` and session rows keep it.
  - *Rejected:* Reopening `(10395)`.
- **One menu for every `.wsbar` entry point (`(10431)`):** Right-click, `Shift+F10`, and touch hold on a registered `.wsbar` open the same menu as `'...'`, built by one builder. Right-click keeps pointer placement; `.wthd` keeps its current two-item menu.
  - *Rejected:* Keeping a separate two-item header context menu (two menus to maintain for the same header).
- **Focus reveal means keyboard focus (`(10432)`):** The `:focus-within` reveal in `(10395)=a` and the collapsed `.ct` swap in `(10398)=a` use the rail's existing `:root:not([data-rail-ptr])` gate. A mouse click leaves focus on `.wstog`, so an ungated rule would keep the tray open and the collapsed count hidden after the pointer leaves.
  - *Rejected:* Ungated `:focus-within`.
- **Drop targets replace the tray during a drag (`(10433)`):** While the drag-only targets of `(10426)=a` are shown, they take the place of `[+][...][×]` and of a collapsed header's `.ct`.
  - *Rejected:* Showing them beside the tray buttons (crowds a narrow rail and puts `×` next to drop targets).

## Constraints

- **Compatibility tier:** T0 (`ai-docs/manuals/release-compatibility.md`) — client-only dashboard rail template, CSS, JS, and i18n update; no MCP tool, wire API, on-disk store, or manifest change.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Visual & layout invariants:**
  - Zero horizontal shift of `.wstog` / `.nm` / `.pp` when hovering, focusing, or opening `'...'` (overlay tray must not alter normal flex width of `.wstog`).
  - Match dark/light tonal surface tokens in `dashboard-rail.css` and `ai-docs/manuals/dashboard-style.md` (no hard borders, smooth right-edge gradient matching hovered `.wsbar` background).
  - Keyboard accessibility: `'...'` popover uses `role="menu"` / `role="menuitem"`, `ArrowUp`/`ArrowDown`/`Home`/`End`/`Escape`, outside-click close, body-appended positioning via `WsRail.popPlace` (never clipped by rail overflow), and focus return to the `'...'` trigger as Phase 1 scope item 3 defines (not on outside click; after follow-on UI closes for items that open one).
  - Touch (`@media (hover: none), (pointer: coarse)`): keep action controls discoverable without obscuring collapsed `.ct`.
  - Do not modify `.wthd` Git branch/worktree sub-rows or `.chip.perm` urgency visibility.
- **Confidentiality (`rule.abstract-benchmark-as-legacy-cpp-20261228`):** Keep all tests, fixtures, and mockups strictly generic/synthetic.

## Prior Decisions

- b3d1078137 (2026-12-06, commit): "feat(wsdashboard): keep rail actions visible and show lifecycle counts" — bearing: contradiction-candidate
- 57fe9a5078 (2026-12-04, commit): "Eligible header touch holds now belong to the menu; mouse and pen header reordering and session grip dragging retain existing behavior." — bearing: constrains
- 4fb96176c1 (2026-12-04, commit): "Reuse rail popover placement, dismissal, keyboard navigation and touch cancellation so headers match session row menus without changing left-click actions." — bearing: supports
- 1463e11e2b (2026-12-02, commit): "Kept the ended-session fold button on #i-trash so its separate meaning remains unchanged." — bearing: constrains
- d45500a58a (2026-12-08, commit): "fix(wsdashboard): preserve keyboard traversal with rail input modality" — bearing: constrains
- c3303ab046 (2026-12-08, commit): "fix(wsdashboard): checkpoint rail pointer focus isolation" — bearing: constrains
- 5f0c72453d (2026-12-27, commit): "the session rail header no longer carries the non-git fallback badge" — bearing: constrains
- 261110-feat-ws-dashboard-workspaces (2026-11-10, Result): "a stored bar has forget" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard.tmpl, five rail CSS files, eight rail JS files, 11 locale tables, Go/JS/browser tests |
| scope.surface | cross-module | internal/wsdashboard assets and internal/wsi18n tables |
| scope.new_public_symbol | no | no exported Go symbol, route, or tool named in Phase 1 |
| scope.new_type_contract | no | reuses RailWorkspace fields at pageview_rail.go#L84-L105 |
| scope.test_surface | existing | rail_test.go#L1005-L1154, railgitinit_test.go#L296-L320, testdata/rail-wsbar.browser.cjs#L41-L152 |
| complexity.reuse_points | confirmed | railHeaderMenu dashboard-rail-row-menu.js#L388-L432, railPopOpen dashboard-rail-popover-actions.js#L174-L206, railGitInit dashboard-rail-worktree-actions.js#L74-L81, railGearOpen dashboard-rail-render.js#L243-L247 |
| complexity.side_effect_risk | high | removed inline selectors also serve lifecycle drag, popover re-find after swaps, onboarding, settings marks |
| risk.correctness | moderate | menu must re-find its trigger after rail swaps and bypass the generic settings delegate |
| risk.fit | moderate | reverses b3d1078137 resting visibility on .wsbar |
| risk.test | moderate | many existing unit and browser assertions pin the inline controls |
| risk.security_or_contract | low | T0, no route, store, or wire change; existing server refusals unchanged |

## Phases

### Phase 1: Overhaul Top-Level Workspace Headers, Consolidated `'...'` Menu, and Collapsed-Only Count Badges

**Target files (grounded):**
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (lines 642, 657, 674-675, 800)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-overlays.css` (verify `.rforget` `1500ms` radial hold inside `.ws-tray`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js` (`railSettingsMark`, focus return list)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions-drag.js` (wire `'...'` trigger click & preserve `.wstog`/`.rnew`/`.rforget` handlers; keep `rdLifeHit` archive/delete drops working on plain-folder headers)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-interactions.js` (sets `rdragging-life` / `d-rlife-src` at drag start, lines 366-372; edit only if the drop-target reveal needs it)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-row-menu.js` (build unified registered-workspace `'...'` popover menu via `.rpop.rmenu.lmenu-pop` + `WsRail.popPlace`, reusing `railHeaderMenu` open-folder/copy-path + archive/deleted fold-dialog + add-worktree + git-init + project-settings handlers)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-render.js` (`railGearOpen` compatibility)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.js` (`railPopBtn`, `railPopSyncApply`, `railPopClose`: re-find the opener after a rail swap and maintain `aria-expanded`; they currently look up `.rfh` and `.radd[data-add]`, and skip `aria-expanded` for `repoHeader`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popover-actions.js` (`rpFoldMake`, `railPopOpen`: the fold dialog reads `data-k`, `data-label`, and `data-count` from `.rfh`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-worktree-actions.js` (`rgitMake`, `railGitInit`: focus return looks up `.rgit`; `railPopInsideTarget`, lines 474-478: add the `'...'` trigger class to the opener list)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads-compact.css` (`.rficons` / `.rfh` count rules)
- `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locale files for `rail.ws.more`)
- Tests: `agents-plugin-tool/internal/wsdashboard/rail_test.go`, `railgitinit_test.go`, `rail_lifecycle_test.go`, `rail_wsbar_browser_test.go`, `rail_actions_test.go`, `workspace_routes_test.go`, `frontend-settings-gear-scope.test.js`, `frontend-settings.test.js` (all in `agents-plugin-tool/internal/wsdashboard/`), `testdata/rail-wsbar.browser.cjs`
- Other harnesses that select the affected header controls (update where they target `.wsbar`): `testdata/rail-lifecycle-drag.browser.cjs`, `rail-git-init.browser.cjs`, `rail-actions.browser.cjs`, `rail-horizontal-scroll.browser.cjs`, `rail-row-meta.browser.cjs` (lines 65-68 clone the inline `.wsbar` gear this phase removes: take it from `.wthd` or build it in the fixture, and check the tray on `.wsbar`), `rail-header-menu.test.cjs`, `rail-forget-hold.test.cjs`, `workflow-mode-ui.browser.cjs`, `companion-settings.browser.cjs`, `onboarding.test.cjs`, `onboarding-test-helpers.cjs`, `settings-transfer-hooks.test.cjs`, `rail-workspace-admission.browser.cjs`

**Implementation scope:**
1. **Template & DOM structure (`dashboard.tmpl`):**
   - On registered `.wsbar` headers (both plain folder and Git repo), remove inline `.rficons`, `.radd[data-add="wt"]`, `.rgit`, and inline `r-config-gear` buttons from the flex row, carrying any server-rendered metadata (archive/deleted counts & empty markers, `CanAdd` / repo flag, settings target/worktree) cleanly as data attributes on `.wsbar` and/or the `'...'` overflow trigger button.
   - Render `.ws-tray` containing ONLY `[+][...][×]` on plain folders (gated by `CanSpawn` / `Stored`) and `[...][×]` on Git repos (gated by `Stored`), keeping `.chip.perm` (when non-zero) and `.ct` outside `.ws-tray`.
   - Keep `data-scope-entry="project"`, `data-settings-target`, optional `data-settings-worktree`, and active `aria-current="page"` wiring intact so `workflow-mode-ui-core.ts`, `shell.js`, `dashboard-new-session.js`, and `railSettingsMark` work without regression.
2. **CSS layout, fade overlay & collapsed-only count (`dashboard-rail.css`, `dashboard-rail-popovers.css`, `dashboard-rail-leads.css`):**
   - Hide `.ct` on expanded `.rws:not(.col) > .wsbar` and show `.ct` only on `.rws.col > .wsbar`; hide `.unreg-count` on `details.rws-unreg[open] > summary.unreg-sum` and show it only when collapsed.
   - Position `.ws-tray` as a right-edge absolute overlay (`pointer-events: none; opacity: 0` at rest) with a tonal left-edge gradient fade matching the hovered `.wsbar` surface; reveal (`opacity: 1; pointer-events: auto`) on `.wsbar:hover`, `:root:not([data-rail-ptr]) … .wsbar:focus-within` (`(10432)`), or `.wsbar[data-menu-open="1"]`. Under `@media (hover: none), (pointer: coarse)`, keep the full `.ws-tray` visible and tappable at rest with dimmed buttons, offset left of a collapsed `.ct`, as in the approved mockup (`styles.css#L1014-L1026`).
   - On collapsed `.rws.col > .wsbar` hover, keyboard focus (same `:root:not([data-rail-ptr])` gate), or menu-open, hide `.ct` while `.ws-tray` is visible (matching `.wthd` `.wt-rollup`, `dashboard-rail-leads-compact.css#L217-L220`).
   - Style active project-settings indication subtly on `'...'` (`aria-current="page"`) and inside the open popover item.
   - While an eligible session drag is active (`rdragging-life` on the root element, set in `dashboard-rail-interactions.js`), show archive/delete drop targets in plain-folder headers' right-edge overlay, expanded or collapsed, without shifting `.wstog`; hide them when the drag ends. During the drag the drop targets replace `[+][...][×]` and, on a collapsed header, `.ct`; `.chip.perm` stays visible (`(10433)`). They reuse the existing `d-rdrop-arch` / `d-rdrop-del` highlight and cross-workspace refusal behavior.
   - Ensure `.rforget` inside `.ws-tray` retains `position: relative; overflow: hidden; isolation: isolate` and `1500ms` radial hold feedback.
3. **Unified `'...'` popover menu (`dashboard-rail-row-menu.js`, `dashboard-rail-interactions-drag.js`):**
   - Clicking `'...'` (or pressing Enter/Space on it) opens a `.rpop.rmenu.lmenu-pop` menu positioned via `WsRail.popPlace`, sets `data-menu-open="1"` and `aria-expanded="true"` while open, and clears them on close. Clicking the trigger again closes the menu. `Escape` and items that open no further UI return focus to `'...'`; an outside click does not pull focus back. An item that opens a dialog or popover passes focus to it, and focus returns to `'...'` when that UI closes.
   - Use the `'...'` trigger, never the removed menu item or a hidden drop target, as the opener for follow-on UI: `shOpenSettings` falls back to the rail button when its opener is disconnected (`dashboard-shell-host.js#L240-L242`), and `railPopSyncApply` closes a `fold` popover whose button has no client rects (`dashboard-rail-popovers.js#L582`). The fold dialog takes its tab key and counts from data attributes.
   - Populate menu items strictly honoring every gate:
     1. Plain folder only: `보관함 (N)` (`data-k="arch"`, `data-count`, `data-empty`, no native `disabled`, no `data-sysopen` gate per `(10430)`) -> opens fold dialog
     2. Plain folder only: `삭제된 세션 (N)` (`data-k="del"`, `data-count`, `data-empty`, no native `disabled`, no `data-sysopen` gate per `(10430)`) -> opens fold dialog
     3. Git repo + `CanAdd`: `워크트리 추가` -> opens add-worktree popover; Plain folder + `CanAdd` + `data-sysopen`: `git init` -> triggers `railGitInit`
     4. Root `data-can-control`: `프로젝트 설정` (reflecting `aria-current="page"` when active) -> triggers `railGearOpen`
     5. Divider (only when items exist on both sides)
     6. `data-sysopen`: `폴더 열기`
     7. Always (registered `.wsbar`): `절대 경로 복사`
   - Right-click, `Shift+F10`, and touch hold on a registered `.wsbar` open this same menu through the shared builder (`(10431)`), with pointer placement for right-click. `.wthd` keeps its current two-item menu. The same-kind early return in `railHeaderMenu` (`dashboard-rail-row-menu.js#L391-L394`) must still let the trigger close an open menu.
4. **i18n & asset sync:**
   - Add `rail.ws.more` to all 11 tables in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
   - Client scripts receive only `js.`-prefixed keys (`ClientTable`, `internal/wsi18n/i18n.go#L300-L325`); server-only labels such as `rail.fold.archived`, `rail.fold.ended`, `rail.wt.add`, and `rail.gitinit` must reach the menu through rendered data attributes or `js.` keys. `js.settings.rail.project`, `js.rail.menu.openfolder`, and `js.menu.copyabs` already exist.
   - Rebuild/verify frontend assets (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py` if applicable).

### Result (0519b84be1) - 2026-12-29

- Consolidated workspace actions in a keyboard-accessible menu. The toggle retains its width, approvals stay visible, and collapsed counts yield to actions or drag targets. Project settings, Git init, worktree creation and folder history return focus to the same trigger across rail updates.
- Plain folders keep new session, archive and deleted lists, and drag-only lifecycle targets. Repository history stays under worktrees per (10427)=a. Worktree controls and the 1500ms forget hold are unchanged. Added `rail.ws.more` in 11 locales. T0 with no wire or store change.
- `node frontend/build.mjs --install` built 109 bundles. Two size warnings came from unchanged gallery-scenery and remote-chat. `python3 scripts/generate-package-assets.py` and `--check` passed. The largest rail stylesheet measured 29,328 bytes.
- `go test ./internal/wsi18n/...`, `go test ./internal/frontendcontract/...` and `go test ./internal/wsdashboard -run '^(TestRail|TestWorkspaceRoutes|TestGitInit|TestSessionPageOffers)'` passed. `npm run --prefix frontend verify` passed typechecking, 11,601 tests and contracts with three browser-only skips.
- Local headless Chromium passed the requested Wsbar, Navigation, LifecycleDrag, Actions, HorizontalScroll, PointerFocusHover, WorkspaceAdmission, GitInit, SettingsGearScope, WorkflowModeUI and CompanionSettings checks plus RailArchiveTrash, RailFourState and SettingsSectionTab. Navigation and companion passed on isolated rerun. WorkflowModeUI needed a canonical temp path without `@` because the existing worktree handler compares escaped paths literally (`worktree_page.go:56` vs `dashboard-rail-interactions.js:564`). Reported separately.
- `TestRailRowMetaBrowser` passed header modality and failed the 200px approval row assertion `approw: .hb unclipped (w=24)`. Identical failure on archived base `c249e2043e` and candidate (ticket scratch logs `base-rowmeta.log` and `candidate-rowmeta.log`). Session row geometry is outside this phase. Omitted broad browser suites per the fast verification policy, including Gallery (#634).
- Compared ticket scratch `comparison.png` with `ai-docs/assets/mockups/261229/session-rail-header/index.html` side by side. Dark and light 260px rails match for expanded and collapsed rest and hover, and open menu layout. Fixture language, paths and counts differ. Git menu exclusion verified in the browser.

Full review completed in one round with four independent same-daemon read-only large reviewers. All receipts were clean over `c249e2043e5e84b0153e4971ac7bb53b5f56ac32..0519b84be164c4126f987d24ea1a1bcea0ac4524`. The reviewed code head was `0519b84be164c4126f987d24ea1a1bcea0ac4524`. Only the ticket closure follows on `impl/develop/blob-gusto-anvil`. The terminal handoff records the resulting closure OID.

- correctness `id:tastingbullpenoutsellcountable` — `~/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/d3bc37c9-01-findings.md`
- fit `id:conchunopenedenrichpessimist` — `~/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/8f956a6f-01-findings.md`
- test `id:threadfreestylescorelessshortage` — `~/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/b3e06510-01-findings.md`
- performance `id:zeppelinstabilizerisksports` — `~/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/95a2a39f-01-findings.md`

Minor notes cover tabular figures, reduced motion for drag targets, companion dock gradient and stylesheet placement, locale key ordering, and missing coarse-pointer overlap coverage. No Critical or Important findings. The candidate worktree was clean with no `.verification.local/`. Capture and verification files stayed in ticket scratch.

## Verification

1. **Fast unit, i18n, and contract gates** (from `agents-plugin-tool/`):
   - `go test ./internal/wsi18n/...` (keys, duplicate keys, fallback parity)
   - `go test ./internal/wsdashboard -run "TestRail|TestWorkspaceRoutes|TestGitInit|TestSessionPageOffers"` (covering `rail_test.go`, `railgitinit_test.go`, `rail_lifecycle_test.go`, `workspace_routes_test.go`)
   - `node --test internal/wsdashboard/frontend-settings-gear-scope.test.js internal/wsdashboard/frontend-settings.test.js internal/wsdashboard/new-session.test.js` (CI runs Node suites through `npm run --prefix frontend verify`, which also covers `rail-header-menu.test.cjs`, `rail-forget-hold.test.cjs`, `onboarding.test.cjs`, and `settings-transfer-hooks.test.cjs`)
   - `npm run --prefix frontend verify` and `go test ./internal/frontendcontract/...`
2. **Targeted browser & visual verification:**
   - `go test -tags browser ./internal/wsdashboard -run "TestRailWsbar|TestRailNavigation|TestRailLifecycleDragBrowser|TestRailActionsBrowser|TestRailHorizontalScrollBrowser|TestRailRowMetaBrowser|TestRailPointerFocusHoverBrowser|TestRailWorkspaceAdmissionBrowser|TestGitInitBrowser|TestSettingsGearScopeBrowser|TestWorkflowModeUIBrowser|TestCompanionSettingsBrowser"` covering:
     - Expanded `.wsbar` has zero resting button width footprint and hides `.ct` / `.unreg-count`; collapsed `.wsbar` shows `.ct` and hides it on hover/focus/menu-open while showing `.ws-tray`.
     - Zero horizontal layout shift of `.wstog`/`.nm`/`.pp` on hover/focus/menu-open at narrow rail widths (e.g. 220px–260px).
     - Plain-folder `[+][...][×]` order, Git-repo `[...][×]` order, urgent `.chip.perm` always visible, `'...'` popover keyboard nav (`ArrowUp`/`ArrowDown`/`Escape`) & permission/read-only gates, active project settings highlight, and `.rforget` `1500ms` hold.
     - Plain-folder archive/delete drop targets are absent at rest and on hover, appear only during an eligible session drag, and still archive/delete on drop; Git-repo `'...'` menus contain no archive/deleted items.
     - `'...'` opens the menu (not settings), renders without `data-can-control`, and an open menu keeps its trigger state or closes cleanly across a rail swap.
     - After a mouse click collapses a header and the pointer leaves, the count is visible and the tray hidden; keyboard focus still reveals the tray.
     - A second click on `'...'` closes the menu; right-click on `.wsbar` shows the same items, and `.wthd` keeps its two items.
     - Closing the settings, archive/deleted, add-worktree, or `git init` UI opened from the menu returns focus to `'...'`, and the archive/deleted dialog stays open across a rail sync.
     - During an eligible drag the drop targets replace the tray buttons and collapsed `.ct`, which return when the drag ends.
   - Side-by-side visual comparison of live desktop/browser capture (Dark & Light, narrow ~260px rail, expanded resting, expanded hovered, collapsed resting, collapsed hovered, `'...'` menu open) against the approved mockup `ai-docs/assets/mockups/261229/session-rail-header/index.html`, verifying parity except the documented `(10427)=a` deviation: the mockup's Git-repo `'...'` menu shows `보관함` / `삭제된 세션`, production omits them.
   - Record any omitted broad browser suites in `### Result` per `frontend-fast-verify-policy-20261213`.
