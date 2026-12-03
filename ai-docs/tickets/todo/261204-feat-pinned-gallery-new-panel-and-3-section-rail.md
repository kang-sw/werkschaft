---
title: "고정 갤러리 신규 패널 확장 및 3분할 레일(전역 고정 패널)"
related:
  261203-feat-pinned-gallery-inline-split-file-preview: prior pinned-gallery inline split preview
  261204-research-repo-level-whiteboard: sibling research on repo-level whiteboard panel hosting
  261204-feat-unified-card-dashboard-and-gallery-scroll-conversation: sibling unified card dashboard integration
---

# Pinned Gallery New Panel Extensions and 3-Section Rail (Global Pinned Panels)

## Background

The Pinned Gallery left rail (`.gal-rail` in `#bgal`) currently renders a 2-section layout separated by a single `.gal-sep` divider:

1. **Top section (`topNodes`):** narrow-mode Home button, session-scoped user-pinned pages (`gal.pages`), and a dashed `+` launcher button (`WsGalLaunch`, opening `.gal-plus`).
2. **Bottom section (`.gal-group-sys`):** fixed system pages (`G.SYS = ["workpanel", "ticketmap", "git"]`).

Two gaps surfaced from owner usage:
- The `+` launcher currently offers only three tools (`term`, `files`, `web`), with no extensible slot for new panel types (such as a repo-level whiteboard panel, scratchpad/memo, or saved file/URL presets).
- Because all user-pinned pages belong to the active session's `gal.pages` and persist per card identity in browser `localStorage`, users cannot pin **global panels** that remain accessible across sessions and worktrees.

Splitting `.gal-rail` into **3 sections** (adding a dedicated Global Pinned Panels section alongside Session Pinned Pages and System Pages) and expanding the new-panel launcher requires settling rail ordering, launcher surface, persistence scope, and narrow/drag interactions first.

## Grounded Codebase Surface

*(Starting points to verify and expand at `ready/` fact-population.)*

- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery.js:175-190,309-382,533-544`, `gallery.js:113-115`, `dashboard-gallery.css:50-76`: `.gal-rail` currently builds 2 sections separated by `.gal-sep` — `topNodes` (narrow-mode `Home`, session `gal.pages`, dashed `+` `WsGalLaunch`) and bottom `.gal-group-sys` (`G.SYS = ["workpanel", "ticketmap", "git"]`).
- `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js:22-180`: `+` opens `.gal-plus` (`WsGalLaunch`) offering 3 tools (`term`, `files`, `web`), paired with drag-to-`+` pinning in `cards-drag.js:124-134`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js:199-208`, `cards-mount.js:236-237,285-293`: persistence is currently 100% browser `localStorage` (`ws.dashboard.cards.<cardIdentity>`, `ws.dashboard.bgal.sys`, `ws.dashboard.bgal.w`).
- Related context: `261203-feat-pinned-gallery-inline-split-file-preview` (`.done/`), `261204-research-repo-level-whiteboard` (sibling).

## Constraints

- **Visual design first:** Consider proposing `/lead-mockup` to align on 3-section `.gal-rail` spacing, dividers, and new-panel picker visuals before `ready/` promotion.
- **Compatibility:** Purely browser `localStorage` global keys stay **T0**; if daemon-persisted per-clone/machine storage is selected under `(2084)`, verify **T0** additive config/API compatibility per `ai-docs/manuals/release-compatibility.md`.
- **11-locale parity:** Any new UI labels, tooltips, or launcher entries must be localized across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)

## Phases

*(Tentative — pending settlement of `## Open Decision Queue` items `(2082)`–`(2085)` before `ready/` promotion.)*

### Phase 1: 3-Section Pinned Gallery Rail, Global Panel Persistence, and New-Panel Launcher

**Goal:** Split `.gal-rail` into 3 distinct sections (Session, Global, System), support pinning and persisting global panels across sessions, and expand the `+` launcher with settled new panel types.

**Tentative Scope:**
1. Update `.gal-rail` layout and `dashboard-gallery.css` to render 3 sections separated by clear dividers according to `(2082)`, including narrow-mode (`< 1100px`) behavior per `(2085)`.
2. Extend `WsGalLaunch` (`gal-launch.js`) and card/panel registration to support the settled panel catalog and picker UI per `(2083)`.
3. Implement global pinned panel persistence (browser `localStorage` or daemon-backed API/config) per `(2084)`, plus drag/pin lifecycle handling between session and global sections per `(2085)`.

**Verification:**
- Node/Playwright dashboard tests covering 3-section rail rendering, session-vs-global panel switching, reload persistence, drag-to-pin behavior, and `< 1100px` narrow-mode transitions.
- Go asset/i18n/API tests (including any daemon persistence endpoint/config tests if `(2084)` selects daemon storage).

## Open Decision Queue

Last ID: (2085)

- (2082) [open] [policy] Exact 3-section rail structure and vertical ordering in `.gal-rail`.
  - a) **(Recommended)** Top: Session pinned pages + `+` | Middle: Global pinned panels (with optional dedicated `+` or shared `+` target toggle) | Bottom: System pages (`workpanel`, `ticketmap`, `git`).
  - b) Top: Global pinned panels | Middle: Session pinned pages + `+` | Bottom: System pages (`workpanel`, `ticketmap`, `git`).
  - c) Top: Session pinned pages + `+` | Middle: System pages | Bottom: Global pinned panels.
- (2083) [open] [policy] Panel catalog and picker UX for the `+` launcher beyond `term`, `files`, and `web`.
  - a) **(Recommended)** Keep the `.gal-plus` page (`WsGalLaunch`) and add extensible panel presets (e.g., Repo Whiteboard if adopted by `261204-research-repo-level-whiteboard`, Scratchpad/Memo, saved File/URL preset) plus a Session-vs-Global pin target switch.
  - b) Replace the full `.gal-plus` page with a compact inline popover picker triggered by `+` (preserving drag-to-`+` drop behavior).
  - c) Keep `.gal-plus` with only `term`/`files`/`web` initially and expose a generic "pin any existing card or preset as Global" action only.
- (2084) [open] [policy] Persistence scope and backing store for global pinned panels.
  - a) Browser `localStorage` global key (e.g., `ws.dashboard.bgal.global`) — zero backend changes, pure client T0, scoped to browser origin.
  - b) **(Recommended)** Daemon-persisted per-clone/machine config or API endpoint (T0 additive) so global pinned panels survive across browsers, ports, and Electron reloads.
  - c) Hybrid: daemon-persisted panel list with per-browser local UI geometry (`bgal.w`, active tab).
- (2085) [open] [policy] Narrow-mode (`< 1100px`) behavior and drag-and-drop pinning across Session and Global sections.
  - a) **(Recommended)** Keep narrow-mode `Home` at the very top of `.gal-rail`, keep Global panels visible across sessions even in narrow mode, and support dragging cards onto either the Session `+` or Global section drop target (plus context-menu "Promote to Global / Demote to Session").
  - b) Collapse Global panels into a single overflow flyout in narrow mode (`< 1100px`) to preserve rail height.
  - c) Pin to Session via drag-and-drop only; manage Global panels exclusively through a toggle/button on the panel header.
