---
title: "컴패니언 Rig Studio 후속 버그 수정 (stdRef readOnly 덮어쓰기 Q1 및 Q2–Q7)"
related:
  261203-feat-companion-rig-studio-4pane-ai-workbench: "originating Rig Studio 4-pane workbench ticket (commit a5a05ccea) where Q1-Q7 were uncovered"
  261204-feat-daemon-review-patrol-two-stage-escalation: "daemon-native two-stage Review Patrol motivated by the blind qwen4 cross-review that discovered Q1-Q7"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c18a5d348812aaa5
sage-review-completeness-reviewed: c18a5d348812aaa5
completed: 2026-12-04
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
   - Whenever `!editing` and `drawerMode` is `timeline-v2` or `timeline-v1`, pressing `Space` calls `ev.preventDefault()` and clicks `#btnPlay`, intercepting native `Space` activation on focused `<button>` controls and hijacking Space while links have focus (agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js#L878-L893) and firing even when a modal dialog is open.
4. **Q4 [Minor] — `isSentinel` is sticky-true and never cleared when a clip moves to `clips_v2.actions`:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts:107, 119-123`
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts:397`
   - Both `pack-sync.ts` (`if (isSentinel) cur.isSentinel = true;` / `if (isSentinel) item.isSentinel = true;`) and `workspace.ts` (`const isSentinel = !!data.isSentinel || !!item?.isSentinel;`) only ever promote `isSentinel` to `true` and never reset it to `false` when a clip is reclassified from `clips_v2.sentinels` to `clips_v2.actions`.
5. **Q5 [Minor] — `createNewV2Clip` uses raw `fetch` instead of `jsonRequest`, dropping conflict reload:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts:198-205` (`:233-247` at `4e37b5b43f`)
   - Unlike sibling pack mutations, `createNewV2Clip` performs a raw `fetch` and throws directly on `!resp.ok`, bypassing `jsonRequest`'s `{ reload: true }` error annotation on `409`/`412` revision-conflict responses; the annotation enables the reload banner rather than automatically reloading, and the helper currently supports GET/POST only, so reuse must preserve this creation endpoint's PUT method (agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts#L6-L22, agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.ts#L233-L247, agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts#L70-L72).
6. **Q6 [Minor] — `positionPopover` clamps `left` with hardcoded `280px`, clipping `.rs-popover-wide`:**
   - `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/drawer.ts:82-89` (`:88-95` at `4e37b5b43f`)
   - `positionPopover` clamps `left` to `innerWidth - 280`, whereas `.rs-popover-wide` (`#v2SourcePop`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.css#L575-L575`) has `width: min(440px, 86vw)`, clipping the right edge of the popover on narrow viewports.
7. **Q7 [Minor] — `vrma` loop toggle mutates `item.loop` outside history and dirty tracking:**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js:826-834`
   - Clicking `#btnLoop` when `item.kind === "vrma"` mutates `item.loop` directly without a `isReadOnlyClip` guard, `history.runTx`, or `syncItemDirty`, making the toggle neither undoable nor persisted; moreover, `dirtyItems()` admits only `clip-v2` and `clip`, so adding history/dirty tracking alone will not persist `vrma` loop changes (agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js#L147-L152, agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js#L826-L834).

## Decisions

- **Compatibility Tier:** `T0` (transparent) — frontend TypeScript/JavaScript/CSS behavior fixes only; no MCP, HTTP wire, manifest, or on-disk store schema changes (`ai-docs/manuals/release-compatibility.md`).
- **(2272) [technical] Extend `jsonRequest` with an optional HTTP method parameter and forward `deck.ts` rejections for Q5 (`createNewV2Clip`):** Extend `jsonRequest` (`pack-sync.ts:6-23`) with an optional `method` parameter (defaulting to `"POST"` when `body !== undefined`, allowing `"PUT"`) and route `createNewV2Clip` through it so `PUT /clips-v2/{key}` preserves its HTTP method while inheriting `{ reload: true }` error annotation on `409`/`412`; also forward rejections in `deck.ts:85-89` to `actions.onError(error)` (in addition to updating the inline form error) so `+ New v2 Clip` conflict errors surface the Studio reload banner via `workspace.ts:70-72` (`(2276)`). Rejected: duplicating raw `fetch` `409`/`412` conflict handling inside `createNewV2Clip` (splits conflict behavior across sibling mutations) or swallowing rejections inside `deck.ts` (prevents the reload banner from showing).
- **(2273) [technical] Guard all `state.items` `readOnly` refresh loops and `dirtyItems()` against `stdRef` items (Q1):** Preserve `readOnly = true` whenever `item.stdRef` is set in both `reloadPackCatalogOnly` (`dashboard-companion-rig-studio.js:539-541`) and `workspace.ts:452` (`pack()`), and exclude `stdRef` items from `dirtyItems()`. Rejected: guarding only `reloadPackCatalogOnly` (leaves the sibling `workspace.ts` loop unguarded).
- **(2274) [announced] Keep verification commands portable across macOS/Linux/Windows dev environments:** Reference `TestCompanionRigStudio4PaneBrowser` (`WS_PLAYWRIGHT_MODULE=... go test ./internal/wsdashboard -run TestCompanionRigStudio4PaneBrowser`), `node --test`, `npm run verify`, and `generate-package-assets --check` without coupling to a specific `w5090` machine (per task context and `companion_rig_studio_4pane_browser_test.go:20-23`).
- **(2275) [policy] Preview-only ephemeral loop toggle for `.vrma` (Q7):** Preserve the `(1934)=a` / `b503baeb` `clip/v2`-only authoring surface (`dashboard-companion-rig-studio-timeline.js:4-6,40-44`); keep `#btnLoop` enabled for loaded `.vrma` clips strictly as transient preview playback state (stored separately from saved catalog `item.loop`, reset on clip switch or pack reload, forwarded to `stage?.setVrmaLoop?.(...)` without mutating `item.loop`, without dirtying the pack, without entering undo/redo history, and without writing `pack.json`). Update the source assertion in `frontend-companion-rig-studio.test.js:262` if the `stage?.setVrmaLoop?.(...)` argument expression changes. Rejected: (b) persisting `.vrma` loop via legacy `PUT /clips/{key}` with `history.runTx`/`syncItemDirty`/`dirtyItems()` (re-opens legacy clip writes from Rig Studio UI, contradicting `(1934)=a` / `b503baeb`); (c) disabling `#btnLoop` for `.vrma` via `isReadOnlyClip` (removes live loop preview).
- **(2277) [announced] Scope Q3 open-modal check to visible `.rs-modal-scrim:not([hidden])` / unhidden dialog ancestors:** Because `companion-rig-studio.tmpl:287-303` places `hidden` on `.rs-modal-scrim` rather than the inner `.rs-modal-card[role="dialog"]`, the `Space` shortcut guard must check `.rs-modal-scrim:not([hidden])` (or require any matched `[role="dialog"]` to have no `[hidden]` ancestor), never a bare `[role="dialog"]` selector.
- **(2278) [technical] Guard omitted `data.isSentinel` and update existing `clip-v2` items in `workspace.ts` `applyEvent` (Q4):** In `workspace.ts:397-411`, update `item.isSentinel` for both new/upgraded and existing `clip-v2` items, overwriting `isSentinel` only when `typeof data.isSentinel === "boolean"` (preserving `!!item?.isSentinel` when an SSE `clip-v2-updated` payload omits `isSentinel`). Rejected: unconditionally coercing `!!data.isSentinel` (would clear `isSentinel` on SSE payloads that omit the field) or skipping existing `clip-v2` items (leaves reclassified clips stale).

## Constraints

- **Re-verify line citations at promotion/implementation time:** Verify each file and line citation (`Q1`–`Q7`) against current `develop` HEAD before implementing or promoting to `ready/`, because commit `38c1bbffc` already touched `pack-sync.ts`, `drawer.ts`, `workspace.ts`, and `dashboard-companion-rig-studio.css` after `a5a05ccea`.
- Follow `ai-docs/manuals/frontend-typescript.md` (edit TypeScript sources under `agents-plugin-tool/frontend/` and rebuild/verify generated bundles; never hand-edit generated assets).
- Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, Dark and Light theme parity for `#btnLoop.rs-on` and `.rs-popover-wide`).
- Follow `ai-docs/manuals/testing.md` (event-driven synchronization, deterministic frontend unit tests and portable Chromium Playwright checks via `WS_PLAYWRIGHT_MODULE`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Decisions

- 261203-feat-companion-rig-studio-4pane-ai-workbench (2026-12-04, commit a5a05cce): "Landed D5 (261203-feat-companion-rig-studio-4pane-ai-workbench, origin/impl/track/v0.55.1/shut-aorta-wolf @ c046b3dafe) onto develop" — bearing: supports
- 652ff88b (2026-12-04, commit): "convertV1Clip and createNewV2Clip capture packId, packURL, generation, and initial rev before awaiting flush" — bearing: constrains
- b503baeb (2026-12-04, commit): "retired v1 editing controls in favor of Mode B read-only playback with inline Convert to clip/v2" — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit e775ea01): "Kept reloadPackCatalogOnly, pointercancel scrub cleanup, and stage?.setVrmaLoop?.(item.loop) in dashboard-companion-rig-studio.js to preserve frontend-companion-rig-studio.test.js source assertions" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio.js, dashboard-companion-rig-studio-timeline.js, dashboard-companion-rig-studio.css; agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/{pack-sync,workspace,drawer,deck}.ts |
| scope.surface | internal | Existing Studio UI and internal frontend exports; no new HTTP or MCP surface planned |
| scope.new_public_symbol | no | Phase 1 changes existing handlers/helpers only |
| scope.new_type_contract | no | Phase 1 specifies state/behavior fixes without a new type contract |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/pack-sync.test.ts; agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-history.test.js; agents-plugin-tool/internal/wsdashboard/testdata/companion-rig-studio-4pane.browser.cjs |
| complexity.reuse_points | confirmed | Read jsonRequest, dirtyItems, previewStd, reconcilePackManifest, positionPopover, and stage.setVrmaLoop |
| complexity.side_effect_risk | moderate | Changes affect save eligibility, revision conflict handling, transient VRMA preview state, and global keyboard input |
| risk.correctness | high | Read-only clobber can admit invalid std keys into saves; VRMA preview loop must remain ephemeral without mutating catalog item.loop or dirty state |
| risk.fit | moderate | Must preserve read-only legacy playback and pack-generation guards while extending shared request handling to PUT |
| risk.test | moderate | Seven distinct paths span Node/TS state tests and browser focus, modal, theme and geometry behavior |
| risk.security_or_contract | moderate | Read-only authorization and If-Match conflict/reload behavior must survive frontend fixes |

## Phases

### Phase 1: Fix `stdRef` `readOnly` clobber (`Q1`) and Rig Studio UI/state follow-ups (`Q2`–`Q7`)

**Goal:** Resolve all 7 verified Rig Studio issues (`Q1`–`Q7`) cleanly across the legacy JS studio shell, TypeScript authoring modules, and CSS rules without regressing existing `clip/v2` or `vrma` workflows.

**Scope:**
1. **Q1 (`stdRef` `readOnly` preservation):** Preserve `it.readOnly = true` in `reloadPackCatalogOnly` (`dashboard-companion-rig-studio.js`) and `workspace.ts` (`pack()`) whenever `it.stdRef` applies, and keep `std:` preview items excluded from `dirtyItems()` / non-editable.
2. **Q2 (`#btnLoop` active styling):** Add `.rs-tbtn.rs-on` (or scoped `#btnLoop.rs-on`) styling in `dashboard-companion-rig-studio.css` consistent with Material tonal active tokens across Dark and Light themes.
3. **Q3 (`Space` keydown scoping):** Guard the `Space` play/pause shortcut in `dashboard-companion-rig-studio.js` so it does not fire when focus is on interactive controls (`<button>`, `<a>`, `<summary>`, `[role="button"]`, `[role="tab"]`, etc.) or when any modal overlay is actually open — specifically checking `.rs-modal-scrim:not([hidden])` (or requiring any matched `[role="dialog"]` to have no `[hidden]` ancestor, since `companion-rig-studio.tmpl:287-303` puts `hidden` on `.rs-modal-scrim`, not the inner `[role="dialog"]`).
4. **Q4 (`isSentinel` bidirectional sync):** Update `pack-sync.ts` and `workspace.ts` so `item.isSentinel` reflects the current manifest classification (`false` when reclassified from `clips_v2.sentinels` to `clips_v2.actions`). In `workspace.ts:397-411` (`applyEvent`), assign `item.isSentinel` for existing `clip-v2` items as well as new/upgraded items, and only overwrite `isSentinel` when `typeof data.isSentinel === "boolean"` (preserving `!!item?.isSentinel` if an SSE `clip-v2-updated` payload omits `isSentinel`).
5. **Q5 (`createNewV2Clip` conflict handling):** Extend `jsonRequest` in `pack-sync.ts` with an optional HTTP `method` parameter (defaulting to `"POST"` for body requests, allowing `"PUT"`), route `createNewV2Clip` through it so `PUT /clips-v2/{key}` preserves its method while surfacing `{ reload: true }` on `409`/`412` conflict responses, and forward `actions.createNewV2(key)` rejections in `deck.ts:85-89` to `actions.onError(error)` (in addition to showing the inline form error) so the `+ New v2 Clip` UI flow actually displays the Studio reload banner via `workspace.ts:70-72`.
6. **Q6 (`positionPopover` dynamic width clamp):** Compute the right-edge clamp in `drawer.ts` using the popover's rendered/measured width (e.g. `pop.offsetWidth` / `getBoundingClientRect().width` with a class-aware fallback) instead of hardcoded `280px`.
7. **Q7 (`.vrma` preview-only ephemeral loop toggle, `(2275)`):** Keep `#btnLoop` enabled for loaded `.vrma` clips strictly as transient preview playback state (separate from saved catalog `item.loop`, initialized from `!!item.loop` on clip select and reset on clip switch / pack reload) in `dashboard-companion-rig-studio.js` and `dashboard-companion-rig-studio-timeline.js` — forwarding to `stage?.setVrmaLoop?.(...)` and syncing `#btnLoop.rs-on` without mutating `item.loop`, dirtying the pack, or entering undo/redo history. Update the source assertion at `frontend-companion-rig-studio.test.js:262` if the `stage?.setVrmaLoop?.(...)` argument expression changes.

**Verification:**
- Frontend TypeScript typecheck/tests (`npm run verify`) and `generate-package-assets --check` (`frontend-typescript.md`).
- Targeted JS/TS unit tests (`node --test` over `pack-sync.test.ts`, `frontend-companion-rig-studio.test.js`, `frontend-companion-rig-studio-history.test.js`) and portable Playwright Rig Studio browser suite (`WS_PLAYWRIGHT_MODULE=... go test ./internal/wsdashboard -run TestCompanionRigStudio4PaneBrowser` on macOS/Linux/Windows) covering `stdRef` preview read-only preservation across catalog reload, `#btnLoop.rs-on` visual state (Dark & Light), `Space` key focus and visible-modal guards (verifying `Space` still toggles playback when modals remain closed), sentinel-to-action reclassification (and preserving `isSentinel` on `applyEvent` payloads omitting the field), `createNewV2Clip` `PUT` `409`/`412` `{ reload: true }` reload-banner propagation from `+ New v2 Clip` (`deck.ts`), narrow-viewport `.rs-popover-wide` clamping, and ephemeral `.vrma` preview loop toggling (updates `stage.setVrmaLoop` and `#btnLoop.rs-on` without mutating catalog `item.loop`, `dirtyCount`, or undo/redo history, and resets cleanly on clip switch / pack reload).

### Result (b7cd1cb4) - 2026-12-04

Resolved all 7 Rig Studio follow-up defects (`Q1`–`Q7`) under the settled `T0` compatibility contract and Mode B read-only legacy playback posture:

- **Q1 (`(2273)`):** Preserved `readOnly = true` for `stdRef` previews in `reloadPackCatalogOnly`, `loadPackAndBoot`, and `workspace.ts` `pack()`, and excluded `stdRef` items from both `dirtyItems()` and `workspace.ts` `flushQueue`'s dirty predicate.
- **Q2:** Added borderless Material tonal active rules `.rs-tbtn.rs-on` and `.rs-tbtn.rs-on:hover:not(:disabled)` in `dashboard-companion-rig-studio.css` using `color-mix(in srgb, var(--rs-accent) 14%/20%, var(--wb-card))` and `var(--rs-accent)` for Dark and Light theme parity.
- **Q3 (`(2277)`):** Scoped the bare `Space` keydown handler in `dashboard-companion-rig-studio.js` to ignore interactive controls (via both `active` and `ev.target` `.closest(...)`) and visible modals via `.rs-modal-scrim:not([hidden])`.
- **Q4 (`(2278)`):** Updated `reconcilePackManifest` (`pack-sync.ts`) to sync `isSentinel` bidirectionally and trigger refresh on `!!item.isSentinel !== isSentinel`, and updated `applyEvent` (`workspace.ts`) to update existing/new/upgraded `clip-v2` items only when `typeof data.isSentinel === "boolean"`.
- **Q5 (`(2272)`):** Added optional `method` parameter to `jsonRequest` (`pack-sync.ts`), routed `createNewV2Clip` through `jsonRequest(..., "PUT")` to preserve `PUT` + `If-Match` while annotating `409`/`412` with `{ reload: true }`, and forwarded `deck.ts` rejections to `actions.onError(error)` so `#studioBannerReload` renders.
- **Q6:** Replaced hardcoded `280px` clamp in `drawer.ts` `positionPopover` with rendered `pop.offsetWidth` and a class-aware fallback (`440` for `.rs-popover-wide`, `280` otherwise, capped at `86%` viewport width) with `12px` edge margins.
- **Q7 (`(2275)`):** Kept `.vrma` `#btnLoop` toggling strictly ephemeral via `state.vrmaPreviewLoop` (initialized from `!!item.loop` on select and reset on clip switch, undo/redo selection, and pack/catalog reload) without mutating catalog `item.loop`, `dirtyCount`, or undo/redo history; updated the source assertion in `frontend-companion-rig-studio.test.js`.

**Verification (post-final edit `b7cd1cb4`):**
- `npm --prefix agents-plugin-tool/frontend run verify`: PASS (both TS configs + 775/775 unit tests).
- `node agents-plugin-tool/frontend/build.mjs --install && node agents-plugin-tool/frontend/build.mjs --check`: PASS (25 bundles built and checked).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS.
- `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-history.test.js`: PASS (14/14).
- `GOOS=windows go vet ./...` (in `agents-plugin-tool`): PASS.
- `WS_PLAYWRIGHT_MODULE=... WS_STUDIO_CAPTURE_DIR=/tmp/rig-studio-followups-captures go test -count=1 -v ./internal/wsdashboard -run '^TestCompanionRigStudio4PaneBrowser$' -timeout 5m`: PASS (37.64s, zero `console.error`/`pageerror`; verified Q1/Q2/Q3/Q5/Q6/Q7 plus full 4-pane acceptance).
- `git diff --check 4b9ad5027`: PASS.
- Independent static `code-review-lite` (`agy.medium`) over `4b9ad5027..72adfc24` (`31ad8c3d-01-findings.md`): 0 Critical, 0 Important, 1 Minor (`workspace.ts` `flushQueue` `!item.stdRef` guard), which was fixed and re-verified in `b7cd1cb4`.


## Resolution (2026-12-04)

All 7 Rig Studio follow-up issues (Q1-Q7) fixed under T0 compatibility and Mode B read-only legacy playback, verified by frontend TS verify (775/775), studio JS unit tests (14/14), Playwright 4-pane browser suite (TestCompanionRigStudio4PaneBrowser), Windows go vet, package asset checks, and an independent agy.medium code-review-lite (0 Critical, 0 Important; 1 Minor defense-in-depth finding fixed in b7cd1cb4).
