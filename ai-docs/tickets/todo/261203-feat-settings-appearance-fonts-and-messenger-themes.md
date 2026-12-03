---
title: "설정 Appearance 탭: 시스템 폰트(5개 영역) 및 컴패니언 메신저 테마 프리셋"
related:
  261203-feat-settings-workflow-ia-reorg-and-search: prerequisite settings nav & IA reorganization
---

# Settings Appearance Tab: System Fonts (5 Surfaces) & Companion Messenger Theme Presets

## Compatibility

- **Expected tier: T0 (additive)** — verify concretely before `ready/` promotion once storage scope `(75)` and config/route deltas settle.
- Adding UI custom properties (`--ws-font-*`, `--ws-cm-*`, `--ws-compact-*`), `data-cm-theme` CSS rules, optional `appearance` nav section/enum values in `daemon_dom_ui.go` (`open_settings`), and optional new `dashboard.*` keys (if global config is chosen in `(75)`) does not break older readers/binaries as long as existing `dashboard.css`, `page.css`, `ws-view.css`, and legacy `?section=` routes preserve current defaults when new preferences are unset.
- If `(75)` introduces global `dashboard.*` keys in `agents-plugin-wsflow/dashboard-config-manifest.json`, verify `config_registry.go` / `wsconfig` unknown-key handling and 11-locale catalog parity per `ai-docs/manuals/release-compatibility.md` and `ai-docs/manuals/config-settings-ui.md` before promotion.

## Problem / Motivation

The dashboard currently shares only two font stacks (`--wb-sans` and `--wb-mono`) across chrome, conversation streams, code/document previews, terminal, and the Companion Messenger. Users cannot tailor typography per reading surface (for example, choosing a distinct proportional chat font vs a readable monospace code font vs a preferred Nerd-Font-compatible terminal font), nor can they choose a familiar chat skin for the Companion Messenger (`default`, `kakaotalk`, `telegram`, `slack`, `line`, `whatsapp`) across both light and dark modes.

Building on the `/settings` IA reorganization (`261203-feat-settings-workflow-ia-reorg-and-search`), adding a dedicated Appearance surface gives users centralized, live-previewed control over:
1. Local system font discovery (`window.queryLocalFonts()` where available, with curated presets and free-text CSS `font-family` fallback everywhere else) across 5 independent UI surfaces.
2. Selectable Companion Messenger theme presets synchronized across both the host DOM popup and the Brain iframe, with paired light/dark palettes so dark mode never clashes with light-mode bubble backgrounds.

Because this is a user-facing visual design and multi-surface styling feature, propose `/lead-mockup` to align on the Appearance controls and Messenger theme palettes before moving this ticket to `ready/` or implementing.

## Grounded Codebase Surface

- **Settings IA & Navigation (building on `261203-feat-settings-workflow-ia-reorg-and-search`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-nav.js:7-15` — section and nav-group definitions.
  - `agents-plugin-wsflow/dashboard-config-manifest.json` — global `dashboard.*` config schema.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` — `/settings` key-to-section catalog and surface annotations.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js:624-630` — Settings section rendering & mount points.
  - `agents-plugin-tool/internal/wsdashboard/daemon_dom_ui.go:134-138` — `open_settings` section allowlist / DOM routing.
  - `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go:106-112,178` — catalog/manifest/i18n parity & section assertions.
- **Desktop Capabilities & Local Theme Storage Precedent:**
  - `agents-plugin-tool/desktop/electron/preload.cjs` — `__wsDesktopCaps` bridge (candidate for optional Electron IPC font enumeration if evaluated).
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js:778-796` — per-device theme storage pattern (`ws_dashboard_theme`).
- **Existing 2-Token Font System & Surface Targets:**
  - `agents-plugin-tool/internal/wswhiteboard/assets/page.css:38-39,128-129` — `--wb-sans` / `--wb-mono` declarations.
  - `agents-plugin-tool/internal/wswhiteboard/assets/ws-view.css:21-22,216-234` — `--wb-sans` / `--wb-mono` and `.wsv-code` typography.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css:255,259` — board `--wb-sans` / `--wb-mono` usage.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css:339-340` — `#convo` / `.convo` conversation stream typography.
  - `agents-plugin-tool/internal/wsdashboard/assets/terminal.js:482-486` — xterm initialization & `fontFamily` options.
  - `agents-plugin-tool/internal/wsdashboard/assets/nerdfont/WsNerdSymbols-Regular.woff2` — bundled Nerd Font fallback that must remain preserved in the terminal stack.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc-pty.js:341-347` — currently hardcodes `fontFamily` for PTY preview/terminal and must align with `--ws-font-term`.
- **Dual-Surface Companion Messenger & Synchronization:**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger.css:7-48,63` — host/legacy DOM mode `--ws-cm-*` tokens and `.ws-cm-popup`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger.js:478-522` — host DOM message rendering (`.ws-cm-msg.{ai,user}`).
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact.css:8-33,130-135,148-196` — Brain iframe mode (`?frame=1&compact=1`), `:root[data-compact="1"]`, `--ws-compact-*` tokens, and `.msg.user` / `.msg.fromlead` / `.bub`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js:220-261` — `postToBrainFrame` synchronization alongside `{ wsShell: "theme", theme }`.

## Proposed Scope & Phases

> Phasing below assumes keeping Appearance + Fonts and Companion Messenger Themes in one ticket pending `(76)`. Update before `ready/` promotion if `(76)` splits them.

### Phase 1: `/settings` Appearance Surface, Local Font Discovery & 5 Per-Surface Font Tokens

**Goal:** Introduce the Appearance tab/section in `/settings` and decouple the shared `--wb-sans` / `--wb-mono` tokens into 5 independently configurable surface font custom properties with live application.

**Planned Changes:**
1. **Appearance Section & Persistence:** Register the `appearance` surface in `dashboard-settings-nav.js`, `dashboard-settings.js`, `daemon_dom_ui.go`, and (per `(75)`) `dashboard-config-manifest.json` / `dashboard-settings-catalog.json` + 11-locale `internal/wsi18n/tables/*.json` or per-device storage.
2. **Local Font Discovery & Fallback:** Query `window.queryLocalFonts()` when running in Chromium/Electron (with graceful capability gating and optional `__wsDesktopCaps` IPC evaluation via `desktop/electron/preload.cjs`), and provide curated presets plus a free-text CSS `font-family` input for Safari, Firefox, and plain HTTP LAN access (`dashboard.lan_enabled: true`).
3. **5 Per-Surface CSS Custom Properties (defaulting to `--wb-sans` / `--wb-mono`):**
   - `--ws-font-ui` — body and dashboard chrome.
   - `--ws-font-chat` — `#convo` / `.convo` conversation stream (`dashboard.css:339-340`).
   - `--ws-font-code` — `code`, `pre`, `.pv-txt`, `.wsv-code`, `.ws-cm-md-code`.
   - `--ws-font-term` — `terminal.js:482-486` and `dashboard-settings-account-pirpc-pty.js:341-347`, always appending the bundled `WsNerdSymbols-Regular.woff2` fallback and applying live `term.options.fontFamily` + refit/texture atlas clear on change.
   - `--ws-font-messenger` — applied to both host `.ws-cm-popup` (`dashboard-companion-messenger.css:63`) and Brain iframe `:root[data-compact="1"]` (`dashboard-compact.css:130-135`).

**Verification:**
- Unit/Go catalog tests (`dashboard_settings_ui_catalog_test.go`, `wsi18n` locale coverage) if global config keys are added.
- Browser verification confirming live font updates across all 5 surfaces, Nerd Font fallback preservation in xterm, and graceful preset/free-text fallback when `queryLocalFonts` is unavailable.

### Phase 2: Companion Messenger Chat Theme Presets (`data-cm-theme`) Across Dual Renderers

**Goal:** Add selectable Companion Messenger chat theme presets with paired light and dark palettes synchronized across both host DOM mode and Brain iframe mode without FOUC.

**Planned Changes:**
1. **CSS Preset System (`data-cm-theme`):** Define extensible preset rules (`default`, `kakaotalk`, `telegram`, `slack`, `line`, `whatsapp`, subject to `(77)`) overriding `--ws-cm-*` tokens in `dashboard-companion-messenger.css` (`.ws-cm-popup`, `.ws-cm-msg.{ai,user}`) and `--ws-compact-*` tokens in `dashboard-compact.css` (`:root[data-compact="1"]`, `.msg.user`, `.msg.fromlead`, `.bub`).
2. **Paired Light & Dark Palettes:** Every preset must declare explicit `[data-theme="light"]` and `[data-theme="dark"]` token palettes so dark mode never inherits bright light-mode bubble or canvas colors.
3. **FOUC-Free Sync:** Emit initial `data-cm-theme` and font attributes on server-rendered Brain iframe HTML, and broadcast live updates via `postToBrainFrame` (`dashboard-companion-messenger-control.js:220-261`) alongside `{ wsShell: "theme", theme }`.

**Verification:**
- Browser/Playwright checks covering every preset in both `[data-theme="light"]` and `[data-theme="dark"]` across both host DOM popup and Brain iframe (`?frame=1&compact=1`) modes, plus FOUC-free initial iframe render and live `postToBrainFrame` switching.

## Constraints

- **Visual design first:** Propose `/lead-mockup` before moving this ticket to `ready/` or starting implementation.
- **No FOUC / dual-surface parity:** Both host DOM mode and Brain iframe (`?frame=1&compact=1`) must render matching typography (`--ws-font-messenger`) and paired light/dark theme palettes (`data-cm-theme`).
- **Terminal glyph integrity:** `--ws-font-term` must always preserve `WsNerdSymbols-Regular.woff2` fallback and trigger live xterm atlas clearing + refit; `dashboard-settings-account-pirpc-pty.js:341-347` must not stay hardcoded.
- **Browser & LAN compatibility:** Do not assume `window.queryLocalFonts()` exists (blocked or absent in Safari, Firefox, and non-secure HTTP LAN contexts); curated presets + free-text CSS `font-family` input must remain first-class.
- **11-locale & catalog parity:** Any global `dashboard.*` keys or UI strings added under `/settings` must satisfy all 11 locales in `agents-plugin-tool/internal/wsi18n/tables/*.json` and pass `dashboard_settings_ui_catalog_test.go`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Open Decision Queue

Last ID: (77)

- (75) [open] [policy] Storage scope for font and messenger theme settings: global `dashboard.*` keys vs per-device browser storage vs hybrid.
  - a) Global `dashboard.*` keys in `dashboard-config-manifest.json` (synced across sessions/devices; requires 11-locale i18n and `dashboard_settings_ui_catalog_test.go` updates).
  - b) Per-device browser storage/cookie only (parallel to `ws_dashboard_theme` at `dashboard.js:778-796`, keeping OS-specific font names local).
  - c) Hybrid: global `dashboard.*` key for Companion Messenger theme preset, per-device browser storage for OS-specific local font stacks.
- (76) [open] [policy] Scope, phasing, and navigation placement: single ticket vs split, and top-level nav group vs existing group for `appearance` in `dashboard-settings-nav.js`.
  - a) Keep Appearance Tab + 5-surface Fonts (Phase 1) and Companion Messenger Themes (Phase 2) in this single ticket; place `appearance` in an existing nav group vs new top-level group (specify nav preference).
  - b) Split Companion Messenger Themes into a separate follow-up ticket after Appearance Tab + Fonts lands.
- (77) [open] [policy] Initial Companion Messenger theme preset roster and customization depth (`default`, `kakaotalk`, `telegram`, `slack`, `line`, `whatsapp`).
  - a) Ship the 6 named presets (`default`, `kakaotalk`, `telegram`, `slack`, `line`, `whatsapp`) overriding CSS tokens/radii/alignment only (extensible CSS preset structure).
  - b) Ship a subset/superset of presets or additionally allow user-supplied custom CSS snippets (specify roster and custom-CSS preference).
