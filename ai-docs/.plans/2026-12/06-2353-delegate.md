# Plan: T0 Surgical Fix — Idle Panel `board-hold-nudge` Motion, `.tophead` 1-Frame Flicker, and ResizeObserver `settle()` Scroll Jump

## Context & Approved Scope (`(2691)=a`, T0)
Owner reported an idle whiteboard panel showing "보드 업데이트", sudden scroll jumps, and 1-frame topic card header flicker. Live dump (`/tmp/fe-dump-234554/`, `summary.json` / `dom/frame-0-retreadsnortangrilyrevisable.html` / `console.json`) + source audit confirmed 3 concrete mechanisms unchanged on `develop`:
1. **`board-hold-nudge` vertical card translation (`dashboard-board.css:11-12`, `dashboard-board-staging.js:585-597`)**:
   - Every new held revision removes/reapplies `.board-hold-nudge` across 2 rAFs, translating the **entire topic card** (including its sticky `.tophead.wb-stuck`) vertically by `-3px` (`transform: translateY(-3px)`). That shifts visible panels AND disturbs sticky positioning on an idle card!
2. **1-frame `.tophead` sticky flicker on admitted topic updates (`dashboard-board.js:480-508`, `dashboard-board-staging.js:159-171`, `wswhiteboard/assets/rail.js:240-292`)**:
   - When an admitted topic update or frame-grafting runs, replacing non-frame-path children destroys the existing `.tophead` DOM node (losing `.wb-stuck` and `--wb-rail-top: 56px`) for 1 paint frame until `rail.js` re-publishes sticky state on the next pass.
3. **21× `ResizeObserver loop completed with undelivered notifications.` & synchronous `settle()` scroll writes (`dashboard-board-gesture.js:231-242, 372`, `dashboard-board-scroll.js:103-105`)**:
   - Card `ResizeObserver` callbacks synchronously call `settle()`, which can write `scrollTop` (`writeTop`) and trigger layout feedback loops inside ResizeObserver delivery (21 loop errors recorded in `console.json:49-277`).

## Strict File Boundary (Zero Overlap with Concurrent Tracks)
- **Allowed production files:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css`, `dashboard-board-staging.js`, `dashboard-board.js`, `dashboard-board-gesture.js`, `dashboard-board-scroll.js`, `agents-plugin-tool/internal/wswhiteboard/assets/rail.js`, plus corresponding test files under `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/`.
- **DO NOT EDIT:** `wswhiteboard/assets/page-sticky.css`, `wswhiteboard/assets/page*.tmpl`, `wswhiteboard/assets/viewer.css`, `wswhiteboard/assets/viewer.js` (owned by concurrent Main Lead tracks `trout-tulip-arson` and `fling-curse-dress`).
- Read `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/testing.md` before editing.

## Implementation Steps
1. **Replace `board-hold-nudge` geometry motion with a paint-only cue (`dashboard-board.css`, `dashboard-board-staging.js`):**
   - Remove `transform: translateY(-3px)` (or any layout/transform shift) from `.board-hold-nudge` on the topic card.
   - Retain the held/update badge and replace the card motion with a subtle, paint-only tonal/box-shadow/outline highlight pulse (respecting `dashboard-style.md` — no harsh 1px borders or geometry shifts, zero `transform` on sticky-containing ancestors, honoring `prefers-reduced-motion`).
2. **Preserve `.tophead` identity & sticky state across admitted topic updates (`dashboard-board.js`, `dashboard-board-staging.js`, `wswhiteboard/assets/rail.js`):**
   - When morphing/grafting a topic that already exists in the DOM, preserve the live `.tophead` element in place (updating its changed attributes/children cleanly, OR immediately copying/preserving `.wb-stuck`, `--wb-rail-top`, and sticky geometry before paint) instead of tearing down and recreating `.tophead` so there is ZERO 1-frame sticky loss.
   - Ensure `rail.js` synchronous sticky reconciliation runs before paint whenever an admitted update touches a topic header, and verify unchanged headers retain DOM identity (`===`) and `.wb-stuck` / `--wb-rail-top` across every animation frame.
3. **Eliminate ResizeObserver loop errors & spurious scroll jumps (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`):**
   - Inspect why `ResizeObserver` triggers 21 loop errors (`dashboard-board-gesture.js:231-242` and any sibling observers in `dashboard-board*.js` / `rail.js`).
   - Avoid synchronous layout-mutating `settle()` / `writeTop` feedback inside ResizeObserver delivery (e.g., coalesce via microtask/rAF or re-entrancy guard and skip zero-delta / sub-pixel / no-op `writeTop` writes when the anchor has not meaningfully moved, while preserving intentional center-anchor preservation during real height changes above the viewport!).
   - Keep existing `dashboard-board` scroll-anchor tests passing!
4. **Regression Tests (Go + `_npx` Playwright Browser Acceptance):**
   - Use `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright` (and pass explicit `PLAYWRIGHT_BROWSERS_PATH` if any test overrides `HOME`).
   - Add automated Playwright/unit assertions proving:
     a. Triggering a held update (`board-hold-nudge`) causes **0px** bounding-rect shift on the topic card and its sticky `.tophead` (no `transform` applied).
     b. Admitted topic update (e.g. new log line / metadata change while scrolled into a topic with `.tophead.wb-stuck`) preserves `.tophead` DOM identity (or zero-frame loss of `wb-stuck` & `--wb-rail-top`) and **0px** unexpected scroll jump.
     c. Rapid resize/card height changes produce **0** `ResizeObserver loop completed with undelivered notifications.` console/window errors while preserving genuine anchor stability.

## Verification
- Run targeted `wsdashboard` & `wswhiteboard` Go + `_npx` Playwright browser tests covering board staging, scroll anchor, sticky rail, and the new regression tests.
- Run `node --check` on every edited JS file and `GOOS=windows go vet ./internal/wsdashboard ./internal/wswhiteboard`.
- Commit cleanly on `impl/develop/wb-idle-panel-nudge-flicker-fix` (do NOT merge or push). Report commit SHA and exact verification outputs.
