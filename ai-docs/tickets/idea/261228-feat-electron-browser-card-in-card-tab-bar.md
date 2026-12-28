---
title: Electron 내장 브라우저 카드 인카드 탭 바
related:
  261228-feat-electron-browser-card-compositing-zoom-and-ux: prerequisite (establishes browser.v2 capability, opaque view-scoped keys, RAM-only navigationHistory restore, per-card isolated zoom, and context-menu foundation); owner decision (10090)=a
---
# Electron Embedded Browser Card In-Card Tab Bar

## Background

Users want a file-explorer-like tab strip inside a single Electron embedded browser card so that actions such as "Open in New Tab" or popup links resolve inside one card instead of spawning additional pinned browser cards.

This exploratory follow-up ticket was authorized by Owner decision (10090)=a to keep `261228-feat-electron-browser-card-compositing-zoom-and-ux` (v0.57.2) focused while capturing the verified architectural seams and open design questions for layering in-card tabs cleanly afterward.

## Prior Art & Verified Seams

- **File-explorer tab strip precedent** (`files.js`, `files-dom.js`, `dashboard-layout-explorer.css`):
  - Implements an explorer-specific `.ftabs` strip supporting add (`+`), click-to-switch, close, multi-row wrapping on narrow widths (`flex-wrap: wrap`), folder-row middle-click (`auxclick` button 1) to open a background tab, and compact per-tab UI state persistence (`{active, tabs}`).
  - Exposed via `window.WsFiles` rather than a generic shared tab component; currently has no tab-strip middle-click close, tab pinning, or horizontal overflow scroller.
- **Browser-card bridge and controller seams** (`browser-cards.cjs`, `browser-msg.cjs`, `browser-batch.cjs`, `preload.cjs`, `dashboard-native-browser.js`, `webcard-native.js`, `webcard.js`):
  - Bridge operations are already keyed by opaque bounded string `id`, and the top-frame relay namespaces per-frame IDs (`f<frame>-<id>`), so multiple logical tabs per card require no rewrite of existing request operations.
  - `webcard-native.js` currently manages one `.wc-native-slot` and a single controller (`v.c`); layering in-card tabs adds a logical `tabs[]` / active-tab manager over the same single slot, switching which tab owns the active native view.
  - `setWindowOpenHandler` in `browser-cards.cjs` currently redirects allowed popups into `_navigate(child.id, url)`; an additive `new-tab` event (source ID + URL) plus a browser-card context-menu "Open in New Tab" action can open a tab inside the same card without changing existing request ops.
  - `MAX_LIVE=3` in `browser-batch.cjs` is global across all browser cards, not per card; keeping four or more tabs simultaneously live triggers LRU eviction.
  - `261228-feat-electron-browser-card-compositing-zoom-and-ux` establishes the prerequisite building blocks: `browser.v2` capability gate, stable opaque per-view keys, per-card isolated zoom, RAM-only `navigationHistory` restore on reopen, and context-menu foundations.

## Constraints

- Must preserve T0 compatibility between older dashboards and newer desktop shells (and vice versa); any new bridge event (such as `new-tab`) or capability must remain strictly additive.
- Every newly opened or restored tab URL must pass `browser-guard` validation; per-tab navigation history must stay RAM-only and never persist to disk.
- Do not start implementation or promote to `ready/` until `261228-feat-electron-browser-card-compositing-zoom-and-ux` lands and the Open Questions below (including any visual mockup) are settled with the Owner.

## Open Questions

1. **Global `MAX_LIVE=3` and sleeping-tab lifecycle:** Should only the active tab per card own a live native view (parking inactive tabs automatically and waking them on click via saved URL, per-tab zoom, and RAM-only history), or should multiple tabs remain live up to the global cap with sleeping-tab wake on LRU eviction?
2. **Tab-strip interaction and overflow:** Should narrow cards wrap tabs onto multiple rows (matching the file explorer) or use horizontal scrolling? Should tab chips support middle-click close, tab pinning, drag-reorder, and link Ctrl/Cmd+click or middle-click background opening?
3. **Persistence scope across reloads:** Which lightweight per-tab fields (tab list, active index, URL/title, optional per-tab zoom) persist in the web-card record across dashboard reloads versus staying RAM-only?
4. **Popup routing policy:** Should all allowed `window.open` / `target="_blank"` navigations open an in-card tab automatically (active vs. background), or should some remain in-place navigation?
5. **Visual layout and mockup:** Placement of the tab strip relative to `.wc-bar`, lone-tab hiding behavior (matching file explorer vs. always visible), per-tab loading/error indicators, and visual review via `/lead-mockup`.

## Phases

### Phase 1: Design and implement in-card browser tab bar

Exploratory placeholder pending completion of `261228-feat-electron-browser-card-compositing-zoom-and-ux` and settlement of the Open Questions above.

Expected scope once settled:
- Logical `tabs[]` / active-tab state and sleeping-tab controller switching over the shared `.wc-native-slot`.
- Additive `new-tab` event from `setWindowOpenHandler` plus link context-menu "Open in New Tab" routing into the same browser card.
- Dedicated browser-card tab strip UI following the dashboard tonal style (`ai-docs/manuals/dashboard-style.md`).
- Automated unit/contract tests and native acceptance verification.
