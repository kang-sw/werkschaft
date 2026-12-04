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

## Decisions

- **(2082) 3-section `.gal-rail` vertical ordering:** Top: Session pinned pages + `+` | Middle: Global pinned panels (accessible across sessions/worktrees) | Bottom: System pages (`workpanel`, `ticketmap`, `git`), separated by clear `.gal-sep` dividers.
  - Rejected: putting Global above Session (disrupts active-session muscle memory), or putting Global below System (hides user-pinned panels below fixed tools).
- **(2083) `+` launcher catalog and picker UX:** Keep the `.gal-plus` page (`WsGalLaunch`) and add extensible panel presets (Scratchpad/Memo, saved File/URL preset, plus an extensible preset slot ready for a Repo Whiteboard panel if adopted by `261204-research-repo-level-whiteboard`) together with a Session-vs-Global pin target switch.
  - Rejected: replacing `.gal-plus` with an inline popover picker; keeping only `term`/`files`/`web` with a generic promote-only action.
- **(2084) Global pinned panel persistence & compatibility tier (T0):** Persist global pinned panels in a daemon-backed additive per-clone/machine store + HTTP API (T0 transparent: older binaries ignore the new store/endpoints and continue functioning normally; no breaking schema change to existing config/store files), so global pinned panels survive across browsers, ports, and Electron reloads.
  - Rejected: browser-only `localStorage` global key (lost across origins/ports/browsers); hybrid split where panel list is daemon-persisted without unified geometry contract (pure local UI geometry like `.gal-rail` resize width `bgal.w` stays in existing client storage).
- **(2085) Narrow-mode (`< 1100px`) & Session↔Global drag-and-drop pinning:** Keep narrow-mode `Home` at the very top of `.gal-rail`, keep Global panels visible across sessions even in narrow mode, and support dragging cards onto either the Session `+` or Global section drop target, plus a context-menu action ("Promote to Global" / "Demote to Session").
  - Rejected: collapsing Global panels into a single overflow flyout on `< 1100px`; restricting drag-and-drop to Session only with header-button-only Global management.

## Constraints

- **Compatibility (T0):** Daemon-persisted global pinned panel storage and API endpoints MUST remain strictly **T0** additive per `ai-docs/manuals/release-compatibility.md` (older binaries ignore them; reopening with the new binary reads/writes cleanly without corrupting existing stores).
- **11-locale parity:** Any new UI labels, tooltips, context-menu actions, or launcher entries must be localized across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
- **File size & performance:** Respect the 40 KiB non-exempt source file guideline (`dashboard-style.md`, `performance.md`, zero interactive-path unnecessary file I/O, bounded/atomic persistence).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)

## Phases

### Phase 1: 3-Section Pinned Gallery Rail, Daemon-Persisted Global Panels, and Extensible Launcher

**Goal:** Split `.gal-rail` into 3 distinct sections (Session + `+`, Global, System), persist global pinned panels via a T0 additive daemon store/API across sessions and browsers, support drag-and-drop and context-menu Session↔Global pinning (including narrow mode `< 1100px`), and extend `WsGalLaunch` with extensible presets and a Session/Global target switch.

**Scope:**
1. Update `.gal-rail` layout and `dashboard-gallery.css` to render 3 sections (Top: narrow-mode `Home` + Session pinned pages + `+`; Middle: Global pinned panels; Bottom: System pages `workpanel`, `ticketmap`, `git`) separated by clear dividers, keeping Global panels visible across sessions in narrow mode (`< 1100px`).
2. Add a T0 additive daemon persistence store and HTTP API for global pinned panels (scoped cleanly per clone/machine, respecting `performance.md` memory-first/held-store rules and `release-compatibility.md`), synced to connected dashboard clients.
3. Extend `WsGalLaunch` (`gal-launch.js`) to keep `.gal-plus` with a Session-vs-Global pin target switch and extensible panel presets (Scratchpad/Memo, saved File/URL preset, and an extensible panel-type registry hook for future panels such as Repo Whiteboard).
4. Support drag-and-drop pinning onto either the Session `+` or Global section drop target (`cards-drag.js`) plus context-menu "Promote to Global" / "Demote to Session" actions, with full 11-locale i18n parity.

**Verification:**
- Node/Playwright dashboard tests covering 3-section rail rendering, Session-vs-Global panel switching, reload/cross-session persistence via the daemon API, drag-to-pin and promote/demote context actions, `.gal-plus` presets + target switch, and `< 1100px` narrow-mode transitions.
- Go `-race` tests for the additive daemon global-panels store/HTTP API, T0 compatibility behavior, and 11-locale `wsi18n` parity.
