---
title: "대화창 고정 갤러리 스크롤 도입 및 드래그 가능 카드 UI 대시보드 통합"
related:
  261204-feat-pinned-gallery-new-panel-and-3-section-rail: 3-section rail and global panel extensions
  261204-feat-convo-left-edge-subagent-activity-badges: left-edge subagent activity badges on conversation panel
---

# Unified Draggable Card Dashboard and Gallery-Scroll Conversation View

## Background

In the current dashboard layout (`dashboard.tmpl`, `dashboard-layout.css`, `dashboard-board-mount.js`), the session workspace is split into fixed CSS grid regions:
- `#convo` occupies a static grid area (`grid-area: convo`) with `#ctabs` switching between `#convo`, `#files`, and `#d-tpanes` — offering no drag-and-drop, docking, or split capability.
- `#bcol` (main whiteboard) and `#bgal` (Pinned Gallery) already run on `WsCards` + `WsGallery` (`cards.js`, `cards-drag.js`, `cards-gallery.js`, `cards-gallery-nav.js`, `gallery.js`), supporting draggable/splittable cards (`explorer`, `terminal`, `preview`, `web`, `panel`, `section.topic`) and wheel-tension page-flip navigation.

The owner wants to bring the Pinned Gallery scroll/page model to the conversation pane and unify the session dashboard into a draggable card UI, while ensuring one **main conversation panel always remains pinned**. Key open questions include navigation rail placement for the conversation gallery (top vs left), whether the dashboard becomes a single unified card workspace or two cross-draggable zones, wheel-flip ergonomics inside a long scrollable conversation, and `localStorage` layout migration.

## Grounded Codebase Surface

*(Starting points to verify and expand at `ready/` fact-population.)*

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:1-78,85-150`, `dashboard-layout.css:90-157`: `#convo` is a fixed grid area (`grid-area: convo`) with `#ctabs` toggling `#convo`, `#files`, `#d-tpanes` — zero drag, dock, or split support.
- `agents-plugin-tool/internal/wsdashboard/assets/cards.js:73-97`, `cards-drag.js:52-140`, `cards-gallery.js:433-441`, `cards-gallery-nav.js:39-172`, `gallery.js:15-36`: `WsCards` + `WsGallery` manage draggable/splittable cards (`explorer`, `terminal`, `preview`, `web`, `panel`, whiteboard `section.topic`) with wheel-tension page-flip (`gateWheelInput`, `SNAP = 320`, `LOCK_MS = 420`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js:173-269`: current 1-col (`< 1100px`), 2/3-col (`1100–1599px`), and 4-col (`>= 1600px`) responsive grid splits `#convo`, `#bcol`, and `#bgal`.
- Related: `261204-feat-pinned-gallery-new-panel-and-3-section-rail`.

## Constraints

- **Visual design first:** Propose `/lead-mockup` before `ready/` promotion so navigation rail placement, main-conversation pin chrome, and unified card split zones are visually aligned.
- **Main conversation availability:** The main conversation panel (`#convo` + `#composer` / `#agisland` controls) must never be closable or lost when flipping gallery pages or rearranging cards.
- **Conversation scroll integrity:** Long scrollable conversation history (including prepend-on-scroll-up and auto-follow-bottom during streaming) must not accidentally trigger `WsGallery` wheel-tension page flips.
- **Compatibility:** Client-only dashboard layout changes remain **T0**; any schema bump from `ws.dashboard.cards.<rid>` `v: 1` must migrate existing saved browser layouts non-destructively.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)

## Phases

*(Tentative — pending settlement of `## Open Decision Queue` items `(2091)`–`(2095)` before `ready/` promotion.)*

### Phase 1: Card-Based Conversation Container & Unified Gallery Workspace

**Goal:** Wrap the main conversation surface as a permanently pinned, non-closable card/gallery host and enable cross-zone or unified card dragging, splitting, and gallery-scroll navigation across the session dashboard.

**Tentative Scope:**
1. Register/adapt the main conversation card (`convo`) in `WsCards` / `WsGallery`, binding `#composer` and `#agisland` according to `(2093)` and enforcing its pinned, non-closable invariant.
2. Implement the settled zone topology (`(2092)`) and conversation gallery navigation bar/rail placement (`(2091)`), integrating `#ctabs` (`#files`, `#d-tpanes`) into card/gallery pages.
3. Tune `gateWheelInput` / scroll-boundary guards (`(2094)`) so scrolling older conversation history or streaming output does not misfire page-flip tension.
4. Implement responsive breakpoints (`< 1100px`, `1100–1599px`, `>= 1600px`) and `ws.dashboard.cards.<rid>` `v: 1` migration (`(2095)`).

**Verification:**
- Node/Playwright tests covering main-conversation permanent pin invariant, card drag/split/flip across zones, scroll-boundary vs wheel-tension disambiguation, responsive breakpoints, and `v: 1` `localStorage` layout migration.
- Manual/automated verification that `#composer` submit, `/slash` commands, and `#agisland` updates work cleanly after card moves/splits.

## Open Decision Queue

Last ID: (2095)

- (2091) [open] [policy] Navigation rail placement for the conversation gallery.
  - a) **(Recommended)** Top horizontal tab/page strip replacing/evolving `#ctabs` (keeps horizontal width free for conversation text and avoids colliding with `#rail` or left-edge badges).
  - b) Left vertical icon rail matching `#bgal` `.gal-rail` (uniform visual language across both galleries, requires careful nesting next to `#rail`).
  - c) User-toggleable preference (default top horizontal, optional left rail).
- (2092) [open] [policy] Unified dashboard topology: single workspace vs two cross-draggable zones.
  - a) **(Recommended)** Keep two primary columns/zones on wide screens (Conversation Gallery on the left + Board/Pinned Gallery on the right) and enable cross-zone card dragging/docking between them, so main conversation and board stay visible side-by-side by default.
  - b) Collapse `#convo`, `#bcol`, and `#bgal` into one unified `WsGallery` workspace where the main conversation card is permanently anchored alongside user-arranged cards.
  - c) Unified card canvas with free grid/split presets (e.g., 1-pane, 2-col, 3-col).
- (2093) [open] [policy] Main conversation card pin contract and `#composer` / `#agisland` attachment.
  - a) **(Recommended)** Main conversation card is permanently pinned to Page 0 (non-closable, non-demotable) and remains docked/visible whenever flipping auxiliary tabs/cards in the conversation zone; `#composer` and `#agisland` stay anchored inside the main conversation card shell.
  - b) Main conversation card is pinned as Page 0 inside the gallery and *can* be flipped away from temporarily (with a sticky Home/Convo button to return), while `#composer` stays fixed at the bottom of the column.
  - c) Main conversation card can be split side-by-side with another card inside the conversation zone, keeping `#composer` attached to the main conversation pane only.
- (2094) [open] [policy] Wheel-tension page-flip ergonomics inside a long scrollable conversation (`gateWheelInput`, `SNAP = 320`, `LOCK_MS = 420`).
  - a) **(Recommended)** Disable vertical wheel-tension page-flipping on the main conversation scroll container (relying on nav clicks, keyboard shortcuts, or horizontal/overscroll trackpad gesture at rail header) so scrolling up to load history or hitting bottom during streaming never triggers accidental flips.
  - b) Enable vertical wheel-tension page-flipping only after an explicit idle pause at the exact top/bottom boundary (e.g., higher `SNAP` threshold + cooldown after scroll/prepend).
  - c) Keep standard `WsGallery` wheel-tension behavior unchanged across all conversation pages.
- (2095) [open] [policy] Narrow-screen (`< 1100px`) responsive layout and `localStorage` layout migration from `ws.dashboard.cards.<rid>` `v: 1`.
  - a) **(Recommended)** On `< 1100px`, collapse into a single column with the main conversation card as Home/Page 0 and all docked/board/gallery pages accessible via the unified rail/switcher; auto-migrate `v: 1` `localStorage` blobs in place while preserving existing `#bgal` pages and splits.
  - b) Keep `< 1100px` using the current top-level mode switcher (`convo` vs `board` vs `gallery`) and only unify `>= 1100px`.
  - c) Reset incompatible `v: 1` card layouts to a clean default layout on upgrade (with a one-time notice).
