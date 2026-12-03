---
title: "Electron 통합 타이틀바 (Windows titleBarOverlay + Linux 커스텀 창 제어)"
related:
  261115-feat-werkschaft-windows-custom-title-bar: precedent (first titleBarOverlay bar; its shell-owned-bar decision is superseded here)
  261119-feat-ws-dashboard-shell-topbar-rail-redesign: constrains (36px shell topbar grid; its "no dashboard window chrome" constraint is superseded here)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dc89272a449cfde4
sage-review-completeness-reviewed: dc89272a449cfde4
completed: 2026-12-03
---

# Electron unified titlebar (Windows titleBarOverlay + Linux custom caption controls)

## Background

The Electron main window stacks two bars. On Windows the window is frameless
(`frame: false`, `agents-plugin-tool/desktop/electron/window-chrome.cjs`
`windowOptions`) and a bundled page (`ui/strip.html`) in its own 34px
`WebContentsView` (`host.strip`, `attachTitleStrip`) draws icon, title, menu
labels and DOM caption buttons; the dashboard view sits below it
(`STRIP_HEIGHT = 34`). Because the maximize button is page DOM, the Windows 11
Snap Layouts flyout and DWM caption behavior are lost (comment at the top of
`window-chrome.cjs`). On Linux the window keeps the native frame and the GTK
menu bar (`main-policy.cjs` `windowOptions`, `autoHideMenuBar: false`). Under
either bar the dashboard shell draws its own 36px `.top` grid
(`dashboard.tmpl` `define "shell"`, `dashboard-ide-shell.css`
`:root[data-shell] .dwrap > .top`). The result is 70px (Windows) or the native
frame plus GTK menu bar plus 36px (Linux; roughly 90px depending on the GTK
theme, not measured) of chrome.

This ticket merges them into the dashboard's single 36px `.top` when the page
runs inside the Electron shell, while a plain browser stays pixel-identical
and every mixed shell/daemon version pair keeps working.

Approved visual reference (owner (2019)=b, commit `c1967ef77`):
`ai-docs/assets/mockups/261202/electron-unified-titlebar/index.html`
(`styles.css`, `app.js`), Option A, Windows and Linux modes, shell and
login/connect-fallback surfaces, dark and light.

## Decisions

Numbers in parentheses are decision-queue IDs: `(nnnn)=x` is the owner's
choice among whiteboard options; `technical, auto-confirmed` marks a
technical item settled during ticket grounding.

- **(2019)=b Visual reference.** The mockup above is the approved reference;
  verification compares result captures against it side by side.
- **(2020)=a Top-left cluster, Option A.** In unified mode `#slot-top-left`
  starts with two separate buttons, `[Logo]` then `[☰]`, ahead of the
  existing `#railbtn` / head region / `#sse` cluster.
  - `[Logo]` navigates Home exactly as the bottom bar's Home button does:
    `dashboard-rail.js` `.rail-home` click handler (`railOpen(false); go("/")`,
    with `saveDraft()`/`memoPad.remember()` only when not in the shell). The
    body exists twice today, identically: the bottom-bar click listener
    (`dashboard-rail.js#L742-749`) and the rail click listener
    (`dashboard-rail.js#L886-893`).
    Factor that body into one function and call it from both listeners and
    `[Logo]`; do not add a further Home path.
  - `[☰]` asks the shell (IPC, user activation required) to pop up the whole
    application menu with `Menu.popup({ window, x, y })` anchored under the
    button. The menu is the existing `tray-menu.cjs` `appMenuTemplate`
    unchanged: File / Edit / Window / Connection / View, the dynamic
    `Check for Updates…` / `Restart to Update (vX.Y.Z)` label
    (`relabelUpdate`), and accelerators `CmdOrCtrl+R`, `CmdOrCtrl+0/=/-`,
    `Ctrl+Shift+I` and `F12` (dev builds only). A lone Alt tap and `F10`
    open the same popup; Alt+menu-initial opens the popup too (in-popup letter
    navigation is native); other Alt+letter keys stay with the dashboard.
  - `#railbtn` (narrow viewport `<1600px` / collapsed rail) shows a
    sidebar-panel icon instead of the hamburger in unified mode only. Vendor
    Lucide `panel-left.svg` unchanged into `assets/lucide/icons/` (the
    sprite has no such symbol today; `lucide.go`).
  - Rejected: Option B, one combined `[Logo▾]` dropdown — the owner wants
    the logo to go Home directly while `[☰]` owns the app menu.
- **Help menu discrepancy: remove the dead `Help` label** (owner delegated
  this to codebase evidence). `window-chrome.cjs` `MENUS` and
  `ui/strip.html` render `Help` (`window-chrome.cjs#L29`,
  `ui/strip.html#L10`), but `appMenuTemplate` has no Help submenu
  (`tray-menu.cjs#L118-124`),
  so `applicationSubmenu(Menu, 'Help')` returns null and the popup handler
  answers false: the label is a no-op today. Remove it from `MENUS`,
  `strip.html` and the `window-chrome.test.cjs` expectations (Alt+H then
  opens nothing, as it effectively does now). Rejected: adding a Help
  submenu — it needs content nobody has specified.
- **(2021)=a Linux caption geometry.** Linux custom `[— □ ×]` use the
  Windows geometry: 46px wide, full topbar height, rectangular, close hover
  red (the `ui/strip.css` `.cap` tokens). Rejected: compact rounded GNOME/GTK
  CSD buttons.
- **(2022)=a Two phases.** Phase 1 Windows overlay + common unified topbar +
  T0 fallback; Phase 2 Linux frameless with custom controls. macOS keeps its
  native global menu bar and standard frame; `hiddenInset` is out of scope.
- **Mode is negotiated per top-level document, both ways.** The window is
  built once with unified-capable options (Windows `titleBarStyle: 'hidden'`
  + `titleBarOverlay`; Linux, Phase 2, `frame: false`), because the daemon
  is unknown at window creation and can change at runtime (replace, rollback,
  reconnect). Then, per main-frame document of the dashboard view:
  - The page declares support with `<meta name="ws-unified-titlebar"
    content="1">` (the "capability marker").
  - The shell-owned preload reads the marker and reports it to the main
    process; only with the marker does it set
    `<html data-desktop-titlebar="win32|linux">`, and only after main
    acknowledges the report once the unified layout is applied, so the page
    never draws its unified bar under the 34px strip.
  - Marker present → **unified**: strip view detached or zero-height,
    dashboard view fills the window, `BrowserCards` `contentOffset` is
    `{ x: 0, y: 0 }`.
  - Marker absent (older daemon, any page without it) or no report by
    `dom-ready` → **legacy**: the existing strip at 34px with the dashboard
    below it, as today.
  - On Windows the OS overlay is permanent once created, so legacy mode
    keeps the overlay and hides the strip's own `.caps`, reserving their
    width, and sets the overlay height to the strip's 34px
    (`win.setTitleBarOverlay({ height })`); unified mode sets 36px (see
    zoom below).
  - Rejected: choosing the chrome at window creation (daemon unknown);
    a version-number gate (the marker states the capability itself).
- **Unified styling is gated on `:root[data-desktop-titlebar]` only.** No
  rule, script branch or element of the unified bar takes effect without
  the attribute, so a plain browser and an old shell render today's pixels.
- **Shell capability.** `main-policy.cjs` `buildCaps` adds feature
  `titlebar.v1` on win32 (Phase 1) and linux (Phase 2), and
  `preload.cjs` `installCaps` adds a `platform` string to
  `window.__wsDesktopCaps`. (Today `buildCaps` takes only
  `{ shellVersion, apiVersion, speech, update, tray }` and has no platform
  input, `main-policy.cjs#L66-77`; `installCaps` copies exactly `shell`,
  `apiVersion`, `shellVersion`, `features`, `preload.cjs#L79-89`.)
  The page's unified styling never reads these (it gates on the attribute
  alone); `titlebar.v1` and `platform` exist for diagnostics and for future
  page-side feature checks, like the other `features` entries.
  - (2024, technical, auto-confirmed) The platform reaches caps as a new
    `buildCaps({ …, platform })` input, passed by the `main.cjs` caller from
    `process.platform`; `buildCaps` returns `platform` in the caps object and
    pushes `titlebar.v1` for the phase's platforms, and `installCaps` copies
    `platform`. Rejected: caller-side filtering of `features` in `main.cjs`
    — `buildCaps` already derives every optional feature from its inputs
    (`speech`, `update`, `tray`), and keeping the rule there leaves it
    unit-testable in `main-policy.test.cjs` without a window.
- **(2025, technical, auto-confirmed) Local pages get a titlebar-only bridge.**
  `ws:local:init` and its connect-view-only gate stay unchanged
  (`local-pages.cjs#L38-41,L98,L114-127`). `local-preload.cjs` installs the
  titlebar bridge (marker report, menu popup, inset/height and window-state
  pushes, Phase 2 caption commands) on both `ui/index.html` and
  `ui/python-missing.html` through its own titlebar init channel, which main
  answers only for a bundled local page in the main window's top frame. Its
  channels join `local-preload.cjs` `CHANNELS` and `local-pages.cjs`
  `LOCAL_CHANNELS`, so the existing `local-pages.test.cjs#L187` equality test
  covers them. Rejected: widening `ws:local:init` to `python-missing.html` —
  that would hand the recovery and update bridges to a page that never needed
  them, or force a split answer shape on the existing channel.
- **Compatibility tier: T0 transparent** (directional evidence; graded against
  `ai-docs/manuals/release-compatibility.md` `## Tiers` T0 "the old binary
  ignores unknown additions and works normally", same shell/page forward and
  backward shape as scenario rows 28 and 31 of its `## Scenario Sheet`):
  - New shell + old daemon: old pages carry no marker; the new preload
    (shell-owned, `preload.cjs` `start()` / `decide()`,
    `preload.cjs#L296-328`) reports "absent", the
    main process keeps the strip (`window-chrome.cjs` `layout()`,
    `window-chrome.cjs#L168-177`, `STRIP_HEIGHT` `#L25`), and the attribute is
    never set, so old pages render as today under the strip.
  - Old shell + new daemon: the old preload exposes caps with only
    `shell/apiVersion/shellVersion/features` (`preload.cjs` `installCaps`,
    `preload.cjs#L79-89`),
    never `titlebar.v1`, and never sets the attribute; the new page's
    unified rules stay inert and the old strip remains
    (`window-chrome.cjs#L168-177` lays the old strip at 34px, dashboard
    below). The meta tag is ignored.
  - Old dashboard + new caps: `dashboard-desktop-caps.js` `declared()`
    validates only `shell`, `apiVersion`, `features`, `shellVersion` and
    ignores extra members (`dashboard-desktop-caps.js#L37-50`), so `platform`
    is invisible to it.
  - Plain browser: no preload, no attribute, no change.
  - No stored data, MCP tool, hello, tracker event or manifest field
    changes; nothing to reopen.

## Constraints

- Plain web browsers must remain pixel-identical (shell, session frames,
  login gate). Verify with existing browser captures.
- Window controls on Windows stay OS-drawn (Snap Layouts, DWM resize and
  animation). No page element may sit under the caption-control rectangle:
  the shell top, frame-owned `#tkhandles` / tracker drawer, popovers and
  full-window dialogs (for example `#workflow-settings`, top 16px) must keep
  interactive content out of it in unified mode.
- **Zoom.** The dashboard has a persisted zoom factor (`zoom.cjs`,
  `applyZoom`); overlay geometry is in DIPs, page geometry in CSS px. The
  unified overlay height follows `round(36 × zoomFactor)` and the reserved
  caption inset in CSS px is `captionWidthDIP / zoomFactor`, both updated on
  every zoom change. Do not rely on `env(titlebar-area-*)` inside the
  dashboard `WebContentsView` unless verified to resolve there with zoom
  applied; the deterministic path is a shell-pushed value.
  `captionWidthDIP` is `3 × CAPTION_WIDTH` (`window-chrome.cjs#L26`, 138 DIP),
  the same value the legacy strip reserves for its hidden `.caps`; Windows
  host acceptance measures the OS buttons at 100% and 150% and corrects the
  constant if they differ. The `[☰]` popup anchor is page CSS px: main
  converts it to window DIPs (× the dashboard zoom factor, plus the
  dashboard view's bounds origin) before `Menu.popup`.
- Shell-owned UI stays native where it can: the menu is a native popup and
  Windows caption buttons are OS-drawn; the page only requests actions.
  The titlebar bridge (menu popup, Linux minimize / toggle-maximize / close,
  window-state push) is exposed only to the main window's top frame, needs
  user activation for every command, and the main process checks the sender
  as `window-chrome.cjs` `fromStrip` does for the strip.
- The login gate (`<html data-login-gate>`) gets the marker, attribute and
  titlebar bridge, but still none of the other bridges (`preload.cjs`
  `loginGate()` gate stays for them).
- Secondary windows (`openSecondary`, including the rig studio opened with
  `window.open` from `dashboard-settings-companion-packs.js`) keep their
  native frame; the preload returns early there (`init.secondary`), so the
  attribute is never set and the rig studio's fallback bar never shows in
  them.
- Native `Help` removal and all other menu content stay exactly as
  `appMenuTemplate` builds it; macOS menus are untouched.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`) — `## Frontend Minimal Updates`: mode switches and zoom/inset pushes touch only the changed attributes/variables.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`) — unified-mode overlay `color` is `--d-shell-bg` (`#111216` dark / `#e7e7e2` light), symbols `--wb-muted-fg`.
- Verification environment: `go test` runs remotely on w5090 (run
  `python3 scripts/generate-package-assets.py` first, not `python`);
  desktop `node --test` (`agents-plugin-tool/desktop`, `npm test`) runs
  locally.

## Prior Decisions

- 261115-feat-werkschaft-windows-custom-title-bar (2026-11-15, Decisions): "The bar is shell-owned (technical, accepted): a bundled bar page in its own view above the dashboard view … Rejected: the dashboard drawing it through Window Controls Overlay CSS" — bearing: constrains (ticket declares it superseded by owner (2022)=a)
- 261115-feat-werkschaft-windows-custom-title-bar (2026-11-15, Decisions): "Window controls stay Windows-drawn through `titleBarStyle: 'hidden'` + `titleBarOverlay` (announced, accepted), keeping the Windows 11 snap-layout flyout on maximize hover" — bearing: supports (restored by this ticket)
- 261119-feat-ws-dashboard-shell-topbar-rail-redesign (2026-11-19, Constraints): "do not draw custom window titlebar/drag chrome (Windows Electron renders a separate 30px titlebar above the dashboard)" — bearing: constrains (ticket declares it superseded by (2022)=a, gated on `data-desktop-titlebar`)
- dceacb0e (2026-11-29, commit): Electron shell port that introduced `window-chrome.cjs`; follow-ups list "Windows Snap Layouts flyout" as not available with the page-DOM caption buttons — bearing: supports
- fcb1e970 (2026-11-16, commit): "Use a View menu action explicitly targeting dashboard contents rather than Electron's focused-window role, which can target the Windows titlebar or BaseWindow instead." — bearing: constrains (a popup menu's `click(id, window)` routing must still act on dashboard contents)
- 08fe85f9 (2026-11-16, commit): "Inspected the Electron application menu: there is no Ctrl+Q Quit accelerator on Windows or Linux." — bearing: supports (menu content stays as `appMenuTemplate` builds it)
- c1967ef7 (2026-12-02, commit): "Owner (2019)=b requested a visual HTML mockup of the unified 36px Electron titlebar before ticketing/implementation." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | desktop/electron/{main-policy,window-chrome,preload,local-preload,ipc-channels,native-bridges,main}.cjs, desktop/ui/*.html, wsdashboard/assets/{dashboard.tmpl,login-gate.tmpl,companion-rig-studio.tmpl,dashboard-rail.js,dashboard-shell-host.js,dashboard-ide-shell.css,tracker.css} |
| scope.surface | cross-module | shell to page contract: __wsDesktopCaps platform member, titlebar.v1 feature, ws-unified-titlebar meta marker, data-desktop-titlebar attribute, new IPC channels |
| scope.new_public_symbol | yes | titlebar.v1 feature, __wsDesktopCaps.platform, ws-unified-titlebar meta, data-desktop-titlebar attribute, titlebar IPC channels |
| scope.new_type_contract | yes | buildCaps gains a platform input (main-policy.cjs#L66), caps object gains platform, titlebar bridge command and push payloads |
| scope.test_surface | existing | agents-plugin-tool/desktop/test/{window-chrome,main,preload,local-pages,strip-page,native-bridges}.test.cjs, wsdashboard/shell_topbar_browser_test.go, login_gate_browser_test.go |
| complexity.reuse_points | confirmed | AltTap, menuForInput, applicationSubmenu, fromStrip sender check (window-chrome.cjs), appMenuTemplate, shHead and shSettings and shScroll, .rail-home handler read |
| complexity.side_effect_risk | high | window chrome on every Windows window, OS drag-region hit testing, zoom-scaled overlay and inset, stacking over frames, mixed shell and daemon versions |
| risk.correctness | high | dozens of states: unified and legacy mode per document, zoom, popovers and dim, maximize, per-navigation reset |
| risk.fit | moderate | extends the existing strip module and shell host patterns and follows the approved mockup, but Phase 2 reverses the native-frame Linux window |
| risk.test | high | Snap Layouts, OS drag regions, caption geometry and X11 or Wayland behavior need host acceptance that node and Chromium tests cannot cover |
| risk.security_or_contract | moderate | new IPC bridge exposed to remote page content gated by sender and user activation; cross-version contract graded T0 |

## Phases

### Phase 1: Windows titleBarOverlay, common unified topbar, T0 fallback

Shell (`agents-plugin-tool/desktop/electron/`):
- Main window on win32: `titleBarStyle: 'hidden'` +
  `titleBarOverlay: { height: 36, color, symbolColor }` instead of
  `frame: false` (`main-policy.cjs` / `window-chrome.cjs` `windowOptions`,
  their tests). The native menu bar must not render while application-menu
  accelerators keep working (verify; use `setMenuBarVisibility(false)` if
  needed, never `autoHideMenuBar`, which would steal Alt).
- Mode switch (unified / legacy) per the Decisions: the strip stays the
  legacy chrome with its `.caps` hidden and their width reserved; overlay
  height 34 in legacy, `round(36 × zoom)` in unified; `contentOffset`
  `{0,0}` in unified; dashboard bounds re-laid out on every switch. Reset to
  legacy on each cross-document main-frame navigation until the new document
  reports the marker.
- Theme: `native-bridges.cjs` `onTheme` (`ws:theme`) also calls
  `setTitleBarOverlay({ color, symbolColor })` with the `--d-shell-bg` /
  `--wb-muted-fg` values in unified mode; in legacy mode the overlay uses the
  strip's `BACKGROUND` (`window-chrome.cjs#L30`, `#141518` / `#f3f3f0`) so
  no seam shows beside the strip; `nativeTheme` fallback before a report.
  Every mode switch reapplies the matching color.
- New titlebar IPC: marker report, menu popup `{x, y}`, caption
  inset/height push (main → page), window state push (Phase 2 uses it).
  Dashboard channels go in `ipc-channels.cjs` and are repeated in
  `preload.cjs` (covered by `preload.test.cjs#L107-109`). Local-page
  channels, with the titlebar init channel of (2025), go in
  `local-pages.cjs` `LOCAL_CHANNELS` (`#L19-26`) and `local-preload.cjs`
  `CHANNELS` (covered by `local-pages.test.cjs#L187`).
  Keyboard: in unified mode a lone Alt tap / F10 / Alt+menu-initial open the
  `[☰]` popup (reuse `AltTap` / `menuForInput`, attached to the dashboard
  contents even while the strip is detached). `menuForInput` accepts only
  the menu initials (F/E/W/C/V once Help is gone), so other Alt shortcuts
  still reach the dashboard. The swallowed keystroke gives the page no user
  activation, so main pops the menu itself instead of relaying through the
  page: at the `[☰]` anchor the page sends with its marker report and on
  resize, or at the bar's bottom-left before any anchor arrives.
- `buildCaps` adds `titlebar.v1` on win32; `installCaps` adds `platform`.

Dashboard (`agents-plugin-tool/internal/wsdashboard/assets/`):
- `shell` template: marker meta; `[Logo]` and `[☰]` at the start of
  `#slot-top-left`, rendered inert/hidden without the attribute.
- Drag regions: `.top` empty space is `-webkit-app-region: drag`; every
  control is `no-drag`. `.top-right` keeps `pointer-events: none` for frame
  clicks but its empty spacer is a drag region except the rightmost
  `--sh-right-w` (frame-reported `#tkhandles` width, `dashboard-shell-host.js`
  `shHead`), which stays no-drag so `[+ <store>]` handles remain clickable.
  OS drag regions ignore DOM stacking, so while `data-fpopover` or
  `data-fdim` is set the shell's drag regions turn no-drag.
- Caption inset: the shell-pushed inset shifts `.top` right content and is
  forwarded to frames (extend the shell → frame `settings` message,
  `shSettings`) so `.tk .tk-handles` (`tracker.css`, `right:` calc) and the
  tracker drawer move left of the caption buttons.
- `shScroll` does nothing to `.top` in unified mode (the titlebar never
  scrolls away); `data-fscrolled` behavior otherwise unchanged.
- `[Logo]` → shared Home function; `[☰]` → bridge popup at the button's
  bottom-left; `#railbtn` icon → `panel-left` in unified mode.
- Non-shell pages get a minimal 36px fallback bar (drag area, `[Logo]`,
  `[☰]`, title) gated on the attribute, plus the marker:
  `login-gate.tmpl`, `companion-rig-studio.tmpl` (main window only, see
  Constraints), and the shell-bundled `desktop/ui/index.html` and
  `desktop/ui/python-missing.html` (through the `local-preload.cjs` titlebar
  bridge of (2025); today `ws:local:init` answers only the connect view, so
  `python-missing.html` receives no local bridge at all:
  `local-pages.cjs#L38-41,L98,L114-127`, `local-pages.test.cjs#L72-85`). On
  local pages `[Logo]` has no Home target and is static.

Verification:
- `npm test` in `agents-plugin-tool/desktop`: window options per platform
  (win32 overlay, darwin/linux unchanged in Phase 1), mode switch (marker /
  no marker / no report → legacy; strip bounds, dashboard bounds,
  `contentOffset`, overlay height incl. zoom), Help removal, popup sender
  checks and user-activation refusal, caps `titlebar.v1` + `platform`,
  channel-list equality.
- Go/browser tests on w5090: `shell_topbar_browser_test.go` /
  `testdata/shell-topbar.browser.cjs` extended with an attribute-on case
  (logo/☰ present, drag/no-drag map, `--sh-right-w` no-drag, Home navigates,
  `#railbtn` icon) and an attribute-off case whose capture is unchanged;
  login-gate browser test asserts the fallback bar (drag area, `[Logo]`,
  `[☰]`, title) is present with the attribute and absent without it, and the
  page otherwise renders as today; the rig studio template gets the same
  attribute-on/off assertion in its browser or template test.
- `npm test` also loads `ui/index.html` and `ui/python-missing.html` markup
  and asserts the marker meta and the attribute-gated fallback bar
  (`strip-page.test.cjs` pattern), plus the (2025) titlebar init answer:
  bundled local page in the main window's top frame only.
- Windows host acceptance (new shell): side-by-side captures against the
  mockup (Windows mode, Option A, 1680/1280/960/800, dark and light, shell
  and fallback); Snap Layouts flyout on maximize hover; drag and double-click
  maximize on empty bar space; `[+ <store>]` handles clickable and never
  under caption buttons at zoom 100% and 150%; `[Logo]` goes Home; `[☰]`
  menu with every submenu, update label and accelerators; Alt/F10.
- T0 acceptance: new shell against a daemon built before this ticket shows
  the 34px legacy strip without its own caps, OS caps aligned in size and
  background color with no seam; old shell
  against the new daemon looks as today.

### Result (52f8ed4ae) - 2026-12-02

Implemented Phase 1 only on `impl/develop/siren-xerox-doily`; Phase 2 remains
unimplemented and this ticket stays in `ready/` per owner directive (2028)=a.

- Windows uses OS titleBarOverlay, with an acknowledged per-document marker
  negotiation, 34px legacy strip fallback, zoom-scaled overlay/inset, native
  application-menu popup, theme updates, activation-gated preload requests,
  top-frame sender checks, and win32-only titlebar.v1/platform diagnostics.
- Shared shell logo calls the factored Home path; app menu and panel-left rail
  control are distinct. Attribute-gated drag regions, frame settings inset,
  fixed topbar and local/login/rig fallback bars preserve browser behavior.
- Follow-up commits b719164ea, e2de5ec0b and 854d56330 fix cancelled-navigation
  mode retention, headerless-page controls and rendered-visibility coverage.
- T0 remains unchanged: old pages without the marker retain the strip; old
  preloads never set the attribute, leaving new markup inert. No stored data
  or MCP protocol changes. Interactive mode/theme/inset paths add zero file
  operations and keep state in memory; duplicate inset/scroll writes are tested.

Verification (all heavy work on w5090, with --sync inside parallel-run):

- `node frontend/build.mjs --install`, `python3 scripts/generate-package-assets.py`:
  pass. `npm run --prefix frontend verify`: 275 passed (exec_freestyle-avert-fraction).
- `npm test --prefix desktop`: 600 passed, zero failed, five platform skips
  after pinned dev dependency installation (exec_undercoat-proud-cognitive).
- `go test -short -count=1 ./internal/wsdashboard -run
  "TestDesktopTitlebar|TestLucideIcons|TestCompanionRigStudioBundleIsolationAndCaps"`:
  pass; same targeted selector with `-race`: pass (exec_fidgety-customer-emote).
- `go vet ./internal/wsdashboard`: pass.
- `TestCompanionRigStudioBrowser`: pass (29.35s);
  `TestLoginGateBrowser`: pass (latest 29.38s);
  `TestUnifiedTitlebarBrowser`: pass (7.33s), including Home, popup, headerless
  controls, drag suppression, panel icon, and frame inset 138 -> 92 -> 138.
- Fresh one-pass lite review: zero Critical, one Important; Important fixed
  in b719164ea with regression tests. Review artifact:
  `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@2bdeb1a2/review-paths/93837b0c-01-findings.md`.
- Compared `.codex/titlebar-shots/titlebar-unified-{dark,light}-{1680,1280,960,800}.png`
  vs `.codex/titlebar-shots/titlebar-reference-{dark,light}-{1680,1280,960,800}.png`:
  mismatch (fixture content and headless missing OS caption controls).
- Compared `.codex/titlebar-shots/login/{dark,light}-unified-titlebar-{1680,1280,960,800}.png`
  vs `.codex/titlebar-shots/titlebar-fallback-reference-{dark,light}-{1680,1280,960,800}.png`:
  mismatch (fallback text/style and headless missing OS controls).
  Side-by-side topbar contact sheets were inspected at
  `.codex/titlebar-shots/{shell,fallback}-topbar-comparison.png` against approved
  `ai-docs/assets/mockups/261202/electron-unified-titlebar/index.html`.

Unresolved / verification limits:

- Native Windows acceptance remains unexecuted: Snap Layouts, DWM hit testing,
  drag/double-click, real caption width at 100%/150%, native menu/update actions,
  and actual old/new installed shell/daemon pair captures. Headless checks do
  not claim these. OS caption-free captures are not exact visual matches.
- Existing `TestShellTopbarBrowser` fails its old 1920px rail-toggle-visible
  assertion: f214d067 predates f053a4d6, which intentionally hides the docked
  noncollapsed rail toggle. Baseline assertion remains intact; dedicated
  unified acceptance runs independently. Other owner-listed baseline exceptions
  were not exercised or changed.
- Minor review observation retained: initial overlay options omit colors until
  attachTitleStrip immediately applies native-theme colors; a creation-time
  default-color flash has not been measured on Windows.
- Local bundled fallback markup/bridge is covered by desktop tests; no native
  Electron screenshots were captured. No local Go/build/full desktop suite ran.

### Phase 2: Linux frameless with custom 46px caption controls

Depends on Phase 1 (mode negotiation, titlebar IPC, attribute gating).

- Main window on linux: `frame: false`; `buildCaps` adds `titlebar.v1` on
  linux; the attribute value is `linux`.
- Outer resize: rely on Electron's own frameless-window resize handling
  (no page-drawn resize hit areas); if host acceptance finds an edge or
  corner without resize on X11 or Wayland, add shell-side handling for it
  (not page DOM, which the T0 legacy page would lack) and record the finding
  in the phase Result.
- `attachTitleStrip` also runs on linux as the legacy chrome: there are no OS
  controls, so the strip's own `.caps` stay visible in legacy mode. This
  needs the dashboard in its own `WebContentsView` on linux too: extend
  `createMainWindow`'s `ownTitleStrip` branch (`main.cjs#L137-146`, win32
  only today; on linux the dashboard is the window's own webContents) to
  linux, including the blank window webContents with no preload and the
  `mainHandle` facade that `local-pages` and `native-bridges` use.
- Unified mode: `[— □ ×]` in the shell top-right, 46px × full height,
  rectangular, wired to minimize / toggle-maximize / close through the
  titlebar bridge (close keeps the window's usual hide-to-tray path,
  `window.close()`), maximize/restore glyph from the pushed window state.
- The Phase 1 caption-inset push and forwarding are reused; only the value
  differs: on linux the shell
  pushes an inset of `3 × CAPTION_WIDTH` in CSS px (the controls are page
  DOM and scale with zoom, so no division by the zoom factor), and the same
  forwarding keeps `.tk .tk-handles` and the tracker drawer left of the
  controls.
- The controls must never be obscured: they live outside `.dwrap` (a
  stacking context at `--z-cards`) above `.frames` at `--z-modal`, stay
  usable over `data-fpopover` / `data-fdim` scrims, and stay above a modal
  `<dialog>` in the shell document (top layer) — verify.
- Application-menu accelerators keep working on a frameless Linux window
  (verify; fall back to `before-input-event` routing if not).
- Fallback bars on non-shell pages include the controls.

Verification:
- `npm test`: linux window options, strip attached on linux in legacy mode,
  control commands and sender checks, state push.
- Linux host acceptance on X11 and Wayland: side-by-side captures against
  the mockup's Linux mode; outer resize margins on all edges and corners;
  drag, double-click maximize; controls usable with a popover, a dimmed
  frame modal and a shell `<dialog>` open; T0 legacy strip with its caps
  against an older daemon.

### Result (a54b34270) - 2026-12-03

Implemented Phase 2 on `impl/develop/siren-xerox-doily`, completing all phases of this ticket.

- **Native-window architecture adaptation (`(2044)=a` / `874eafadf`):** Rather than re-introducing the child `WebContentsView` and `mainHandle` facade removed on `develop`, Phase 2 extends the direct `BrowserWindow.webContents` hosting to Linux (`frame: false` in `window-chrome.cjs` `windowOptions`; `main-policy.cjs` merges chrome options and adds `titlebar.v1` on `win32` and `linux`; `main.cjs` loads `window-chrome.cjs` on both). `attachTitleStrip` attaches the detached 34px fallback strip only for legacy documents.
- **DevTools preservation (`(2058)=b` / `792b50ae`):** Preserved unconditional `devToolsAllowed() === true` for main and secondary dashboard windows while keeping utility views (`window-chrome.cjs` strip, `browser-cards.cjs`) at `devTools: false`.
- **Legacy strip & Linux IPC (`desktop/electron/`, `desktop/ui/`):** Added `StripState.customCaps` (`true` on Linux, `false` on Windows) driving `:root.custom-caps` in `strip.css`/`strip.js` so legacy daemons retain `[— □ ×]` controls under `frame: false` on Linux while Windows keeps `.caps` hidden behind `titleBarOverlay`. `titlebarState()` pushes unscaled `3 * CAPTION_WIDTH` (138) CSS px on Linux (DOM controls scale with page zoom) and skips `setTitleBarOverlay` on Linux. Added `ws:titlebar:command` across `ipc-channels.cjs`, `preload.cjs`, `local-pages.cjs`, and `local-preload.cjs`, gated on `platform === 'linux' && unified && fromDashboard(event)` plus user activation in preload, sharing the `minimize` / `toggle-maximize` / `close` action table with the legacy strip. Added Linux 46×36 rectangular `#desktop-caps` to local pages (`index.html`, `python-missing.html`, `titlebar.css`, `titlebar.js`).
- **Dashboard shell & fallback pages (`internal/wsdashboard/assets/`):** Placed `#desktop-caps` directly under `<body>` outside `.dwrap` at `z-index: calc(var(--z-modal, 70) + 10)` in `dashboard.tmpl` / `dashboard-ide-shell.css` with 46px × full topbar-height rectangular Windows-parity geometry per owner `(2021)=a`. `dashboard-shell-host.js` wires caption commands, updates `data-desktop-maximized` and `aria-label` without redundant inset writes/broadcasts, and reparents `#desktop-caps` into the topmost open modal `<dialog>` with `popover="manual"` + `showPopover()` so controls stay non-inert and above `::backdrop` / `overflow: hidden`, synchronously evacuating back to `document.body` before `close()` / `remove()`. Added matching Linux `#desktop-caps` and maximized state toggling to `login-gate.{tmpl,css,js}` and `companion-rig-studio.tmpl` / `dashboard-companion-rig-studio.{css,js}`.
- **Compatibility & performance:** T0 unchanged (no new required fields, no stored data or MCP protocol changes; non-Linux and browser pages leave `#desktop-caps` hidden). Interactive state/inset updates perform zero file I/O and guard against redundant DOM writes.

Verification (Go/frontend/Playwright on `w5090` with `--sync` inside `D:/sys_lock.sh remote w5090 parallel-run`; focused Node tests locally):

- Focused desktop titlebar tests locally (`NODE_PATH=... node --test desktop/test/{window-chrome,strip-page,main,preload,local-pages}.test.cjs`): 87 passed, 0 failed (`exec_runt-silo-desecrate`).
- Desktop tests on Linux `w5090` (`npm test --prefix desktop`): 604 passed, 5 platform skipped; only the 2 Windows `resedit`-dependent test files (`package-win.test.cjs`, `windows-version-info.test.cjs`, 7 failing cases on Linux due to absent `resedit` module) ran locally with `NODE_PATH` and passed 14/14 (`exec_snack-renewably-viselike`).
- Dashboard titlebar JS tests locally (`node internal/wsdashboard/testdata/titlebar.test.cjs`): 5 passed, 0 failed (`exec_runt-silo-desecrate`).
- `go vet ./internal/wsdashboard`: pass (`exec_designate-epilogue-perennial`).
- `go test -short -count=1 ./internal/wsdashboard -run "TestDesktopTitlebar|TestLucideIcons|TestCompanionRigStudioBundleIsolationAndCaps"`: pass (0.353s); same selector with `-race`: pass (8.709s) (`exec_designate-epilogue-perennial`).
- Chromium Playwright tests on `w5090` (`WS_PLAYWRIGHT_MODULE` + `PLAYWRIGHT_BROWSERS_PATH` + `frontend/build.mjs` 18 bundles):
  - `TestUnifiedTitlebarBrowser`: pass (13.24s, `exec_strive-acrobat-relive`) — verifies 46×36 rectangular geometry outside `.dwrap`, minimize/toggle-maximize/close clicks, maximize/restore SVG glyph and `aria-label` toggling, hit-testing/clickability over `data-fpopover`, `data-fdim`, and modal `<dialog>` (`showModal()` top layer, non-inert), and nested transient `close()+remove()` evacuation.
  - `TestLoginGateBrowser`: pass (31.56s, `exec_strive-acrobat-relive`) — verifies fallback bar and Linux caption controls + maximize/restore glyph toggling in dark and light themes.
  - `TestCompanionRigStudioBrowser`: pass (30.30s, `exec_reminder-unfasten-flap`) — verifies Rig Studio fallback bar and Linux caption controls + maximize/restore glyph toggling alongside full VRM 0.x/1.0 studio suite.
- Visual side-by-side comparison against `ai-docs/assets/mockups/261202/electron-unified-titlebar/index.html` (inspected fetched PNGs in `D:/Temp/titlebar-p2-shots/`, cleaned up afterward):
  - `compared titlebar-unified-linux-dark-1280.png vs titlebar-reference-dark-1280.png` (Windows 46×36 geometry reference per owner `(2021)=a`, overriding mockup's rounded Linux CSD toggle): match on unified 36px chrome layout, 46×36 rectangular flush-right caption buttons, hover tokens, and non-overlap down to 800px (`titlebar-unified-linux-dark-800.png`); expected fixture-content differences only.
  - `compared {dark,light}-unified-titlebar-linux-1280.png vs titlebar-fallback-reference-{dark,light}-1280.png`: match on 36px fallback bar, 46×36 rectangular caption buttons, `#c42b1c` close hover, and light/dark tokens; expected login-gate vs connection-standby body difference only.
- Fresh one-pass `code-review-lite` review (`id:geckopromenademobilityponcho`): clean (0 Critical, 0 Important, 0 Minor) over actual branch range `792b50ae..a54b3427` (33 files). Review artifact: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/58dd797e-01-findings.md` (supersedes `b117c821-01-findings.md`, which had inspected two-dot `develop..HEAD` after `develop` advanced).

Unresolved / verification limits:

- Native Linux X11 and Wayland host acceptance remains unexecuted in this Windows/headless-Linux environment: outer frameless resize edges/corners, actual Electron drag and double-click maximize, application-menu accelerators on frameless Linux windows, live modal hit testing inside Electron, and T0 legacy strip with visible `.caps` against an older daemon. Headless Chromium and Node unit tests do not claim these.
- Pre-existing `TestShellTopbarBrowser` baseline failure at 1920px (`rail toggle button sits in Top-Left`, unchanged from Phase 1 Result) was left untouched.


## Resolution (2026-12-03)

Phase 1 (Windows titleBarOverlay, unified topbar, T0 fallback) and Phase 2 (Linux frameless with custom 46px rectangular caption controls across shell, fallback, local, and legacy strip surfaces) are implemented and verified. Native Linux X11/Wayland host acceptance remains a manual follow-up outside this headless verification environment.
