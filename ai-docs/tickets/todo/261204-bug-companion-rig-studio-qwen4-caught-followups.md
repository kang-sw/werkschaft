---
title: "컴패니언 Rig Studio 후속 버그 수정 (stdRef readOnly 덮어쓰기 Q1 및 Q2–Q7)"
related:
  261203-feat-companion-rig-studio-4pane-ai-workbench: "originating Rig Studio 4-pane workbench ticket (commit a5a05ccea) where Q1-Q7 were uncovered"
  261204-feat-daemon-review-patrol-two-stage-escalation: "daemon-native two-stage Review Patrol motivated by the blind qwen4 cross-review that discovered Q1-Q7"
---

# Companion Rig Studio Follow-up Bug Fixes (`Q1` `stdRef` `readOnly` Clobber and `Q2`–`Q7`)

## Background

During the 2026-12-04 empirical evaluation of `qwen4-35b-a3b-fp8` (`ai-docs/ref/qwen4-35b-a3b-h200-eval-261204.md`), a blind `code-review-lite` cross-review against Rig Studio commit `a5a05ccea` (`261203-feat-companion-rig-studio-4pane-ai-workbench`) surfaced **7 verified real bugs (`Q1`–`Q7`)** that were missed by the earlier frontier review sweep (`F1`–`F6`, resolved in `38c1bbffc`).

All 7 findings are self-contained frontend CSS/JS/TS fixes with zero wire, store, or manifest schema changes.

## Verified Findings (`Q1`–`Q7`)

*(Coordinates cited at evaluated commit `a5a05ccea`, with shifted `develop` coordinates after `38c1bbffc` / `4e37b5b43f` noted in parentheses where lines moved.)*

1. **Q1 [Important] — `reloadPackCatalogOnly` clobbers `readOnly` on `stdRef` preview items:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:539-541`
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:529-537` (`:530-538` at `4e37b5b43f`)
   - `previewStd` inserts built-in/standard preview items with `readOnly: true` and `stdRef: ref`. When `reloadPackCatalogOnly` runs on an authorable pack, it loops over every entry in `state.items.values()` and unconditionally sets `it.readOnly = !authorable` (`false`), clearing `readOnly` on `stdRef` previews. Subsequent edits then mark the `std:` item dirty and `saveDirtyBatch` (`dashboard-companion-rig-studio.js:353-361`) aborts on `validateActionKey("std:...")`.
2. **Q2 [Minor] — `#btnLoop` `.rs-on` active state has no matching CSS rule:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.css:218` (`:220` at `4e37b5b43f`)
   - `agents-plugin-tool/internal/wsdashboard/assets/companion-rig-studio.tmpl:191`
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js:248`
   - `timeline.js` toggles `.rs-on` on `#btnLoop` (classed `.rs-tbtn.rs-tbtn-icon` inside `.rs-drawer-transport`), but the only `.rs-on` CSS rule in `dashboard-companion-rig-studio.css` is `.rs-seg button.rs-on`, so the loop-enabled state never renders visually.
3. **Q3 [Minor] — Bare `Space` keydown handler hijacks button/link activation and ignores open modals:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:890-893`
   - Whenever `!editing` and `drawerMode` is `timeline-v2` or `timeline-v1`, pressing `Space` calls `ev.preventDefault()` and clicks `#btnPlay`, intercepting native `Space` activation on focused `<button>` / `<a>` controls and firing even when a modal dialog is open.
4. **Q4 [Minor] — `isSentinel` is sticky-true and never cleared when a clip moves to `clips_v2.actions`:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts:107, 119-123`
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:397`
   - Both `pack-sync.ts` (`if (isSentinel) cur.isSentinel = true;` / `if (isSentinel) item.isSentinel = true;`) and `workspace.ts` (`const isSentinel = !!data.isSentinel || !!item?.isSentinel;`) only ever promote `isSentinel` to `true` and never reset it to `false` when a clip is reclassified from `clips_v2.sentinels` to `clips_v2.actions`.
5. **Q5 [Minor] — `createNewV2Clip` uses raw `fetch` instead of `jsonRequest`, dropping conflict reload:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts:198-205` (`:233-247` at `4e37b5b43f`)
   - Unlike sibling pack mutations, `createNewV2Clip` performs a raw `fetch` and throws directly on `!resp.ok`, bypassing `jsonRequest`'s `{ reload: true }` handling on `409`/`412` revision-conflict responses.
6. **Q6 [Minor] — `positionPopover` clamps `left` with hardcoded `280px`, clipping `.rs-popover-wide`:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/drawer.ts:82-89` (`:88-95` at `4e37b5b43f`)
   - `positionPopover` clamps `left` to `innerWidth - 280`, whereas `.rs-popover-wide` (`#v2SourcePop`, `dashboard-companion-rig-studio-author.css:575`) has `width: min(440px, 86vw)`, clipping the right edge of the popover on narrow viewports.
7. **Q7 [Minor] — `vrma` loop toggle mutates `item.loop` outside history and dirty tracking:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:826-834`
   - Clicking `#btnLoop` when `item.kind === "vrma"` mutates `item.loop` directly without a `isReadOnlyClip` guard, `history.runTx`, or `syncItemDirty`, making the toggle neither undoable nor persisted.

## Decisions

- **Compatibility Tier:** `T0` (transparent) — frontend TypeScript/JavaScript/CSS behavior fixes only; no MCP, HTTP wire, manifest, or on-disk store schema changes (`ai-docs/manuals/release-compatibility.md`).

## Constraints

- **Re-verify line citations at promotion/implementation time:** Verify each file and line citation (`Q1`–`Q7`) against current `develop` HEAD before implementing or promoting to `ready/`, because commit `38c1bbffc` already touched `pack-sync.ts`, `drawer.ts`, `workspace.ts`, and `dashboard-companion-rig-studio.css` after `a5a05ccea`.
- Follow `ai-docs/manuals/frontend-typescript.md` (edit TypeScript sources under `agents-plugin-tool/frontend/` and rebuild/verify generated bundles; never hand-edit generated assets).
- Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, Dark and Light theme parity for `#btnLoop.rs-on` and `.rs-popover-wide`).
- Follow `ai-docs/manuals/testing.md` (event-driven synchronization, deterministic frontend unit tests and Chromium Playwright checks on `w5090`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)

## Phases

### Phase 1: Fix `stdRef` `readOnly` clobber (`Q1`) and Rig Studio UI/state follow-ups (`Q2`–`Q7`)

**Goal:** Resolve all 7 verified Rig Studio issues (`Q1`–`Q7`) cleanly across the legacy JS studio shell, TypeScript authoring modules, and CSS rules without regressing existing `clip/v2` or `vrma` workflows.

**Scope:**
1. **Q1 (`stdRef` `readOnly` preservation):** Preserve `it.readOnly = true` in `reloadPackCatalogOnly` (`dashboard-companion-rig-studio.js`) whenever `it.stdRef` (or read-only standard ref status) applies, and keep `std:` preview items non-editable / non-dirtyable.
2. **Q2 (`#btnLoop` active styling):** Add `.rs-tbtn.rs-on` (or scoped `#btnLoop.rs-on`) styling in `dashboard-companion-rig-studio.css` consistent with Material tonal active tokens across Dark and Light themes.
3. **Q3 (`Space` keydown scoping):** Guard the `Space` play/pause shortcut in `dashboard-companion-rig-studio.js` so it does not fire when focus is on interactive controls (`<button>`, `<a>`, `[role="button"]`, etc.) or when any modal/dialog overlay is open.
4. **Q4 (`isSentinel` bidirectional sync):** Update `pack-sync.ts` and `workspace.ts` so `item.isSentinel` reflects the current manifest classification (`false` when reclassified from `clips_v2.sentinels` to `clips_v2.actions`).
5. **Q5 (`createNewV2Clip` conflict handling):** Route `createNewV2Clip` in `pack-sync.ts` through `jsonRequest` (matching sibling endpoints) so `409`/`412` `{ reload: true }` responses trigger pack reload/reconciliation cleanly.
6. **Q6 (`positionPopover` dynamic width clamp):** Compute the right-edge clamp in `drawer.ts` using the popover's rendered/measured width (e.g. `pop.offsetWidth` / `getBoundingClientRect().width` with a safe fallback) instead of hardcoded `280px`.
7. **Q7 (`vrma` loop history & guard):** Guard `vrma` loop toggling in `dashboard-companion-rig-studio.js` with `isReadOnlyClip(item)` and wrap the `item.loop` mutation in `history.runTx` + `syncItemDirty` (matching editable clip mutations).

**Verification:**
- Frontend TypeScript typecheck/tests and `generate-package-assets --check` (`frontend-typescript.md`).
- Targeted JS/TS unit tests and Playwright Rig Studio browser suite on `w5090` covering `stdRef` preview read-only preservation across catalog reload, `#btnLoop.rs-on` visual state, `Space` key focus/modal guards, sentinel-to-action reclassification, `createNewV2Clip` `409`/`412` reload, narrow-viewport `.rs-popover-wide` clamping, and `vrma` loop undo/redo/dirty persistence.

## Open Decision Queue

*(Empty — no open policy decisions; pure bug fixes ready for promotion fact-population and Sage review.)*
