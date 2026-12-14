---
title: "ws/do 감사 창 렌더링(BLOB 낙관적 마크다운·JS 포매팅) 및 펄럭이는 네온 나비 스폰 모션"
related:
  261212-feat-chat-panel-chronological-stream-and-sumi-rework: baseline Sumi arrival motion
  261213-epic-frontend-structural-perf-and-authoring-contract: frontend authoring contract and static gate compliance
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4bb951408da8106d
sage-review-design-reviewed: 4bb951408da8106d
completed: 2026-12-14
---

# ws/do Audit Inspector Rendering (BLOB Optimistic Markdown & JS Formatting) and Fluttering Neon Butterfly Spawn Motion

## Background

An unmerged frontend preview branch `origin/impl/develop/fe-ws-do-ui-preview` (tip `19ddd128dac6e41ae7f961ac1181ebb7112d9bdb`, merge-base `8a5e1b5ef9b5ad7c8d93984c2296c681b0cfb4db`) introduces a rich `ws/do` Audit Inspector (`dashboard-audit-window.js`, `dashboard-audit-rows.js`, `dashboard-audit.js`, `dashboard-audit.css`), subagent spawn motion and `#i-agents` robot badges (`dashboard-conv-motion.js`, `dashboard-conv-motion.css`, `dashboard-board.js`), and VM unit tests (`frontend-wsdo-preview.test.js`).

Inspection of the preview branch against current `develop` identified five gaps that must be resolved before shipping:

1. **Merge conflicts and silent helper loss against `develop`:** `develop` retired legacy cross-pane turn-token flight machinery (`4b9693e76b`) and deleted `mixRgb`, creating three textual conflicts in `dashboard-conv-motion.js` (state initialization, `isHighFpsNeeded`, debug state snapshot) and a missing `mixRgb` dependency used by spawn butterfly rendering.
2. **Missing BLOB prose optimistic Markdown:** `formatBlob` currently pretty-prints JSON and renders every other BLOB as plain escaped numbered lines, leaving prose Markdown unrendered.
3. **Missing JS code formatting:** `renderIn` highlights JS tokens and interactive `ws.blob("KEY")` references, but passes one-line/minified JS directly without display formatting.
4. **Spawn visual refinement:** The owner requested an unmistakable **fluttering neon butterfly silhouette** (distinct forewing/hindwing silhouette with organic flapping and legible neon accents in both dark and light themes) on spawn only, while preserving existing Sumi ink arrival for subagent report arrivals.
5. **Frontend contract violations and ungated dev switcher:** On `origin/impl/develop/fe-ws-do-ui-preview` (`19ddd128dac6e41ae7f961ac1181ebb7112d9bdb`), `dashboard-conv-motion.js` animates non-compositor properties (`boxShadow`, `backgroundColor` in `oneShot`), omits WAAPI/timer disposal (`oneShot`, `robotPreviewTimer`) on hide/reset, and performs synchronous `getBoundingClientRect` in `latestDoGroup`; `dashboard-audit-window.js` animates non-compositor `outlineColor` and omits `prefers-reduced-motion` checks in `focusCard`, leaves hover/copy timers (`copy`, `st.showTimer`/`st.hideTimer`) without window-close cleanup, and shares one popover scheduler owner/key (`au-wd-pop`) across windows; and `dashboard-audit-rows.js` mounts `WsDoPreviewDev` unconditionally in production.

## Decisions

- **`(3832)=a` (confirmed 2026-12-14):** Pull and reconcile `origin/impl/develop/fe-ws-do-ui-preview` (`19ddd128dac6e41ae7f961ac1181ebb7112d9bdb`) onto current `develop`. Resolve the three conflict regions in `dashboard-conv-motion.js`, reintroduce/preserve the `mixRgb` helper needed by butterfly rendering, and strictly preserve `develop`'s `4b9693e76b` retirement of legacy turn-token flights (`pulseAnchor`, `turnToolRows` suppression, deleted `state.flights` and turn-token flash/shake CSS selectors).
- **`(3837)=a` (confirmed 2026-12-14):** Deliver in two sequential phases so the owner can inspect the three layout presets (`A: Quiet Ink`, `B: Signal Flow`, `C: Split Inspector`) and butterfly motion in a live-source preview before locking the final shipped UI:
  - Phase 1 keeps the A/B/C preset switcher active strictly on the preview branch for live-source review (never merged to `develop` ungated).
  - Phase 2 removes the dev-only preset switcher (`WsDoPreviewDev`) and locks in the single owner-selected preset before merging to `develop`.
- **`(3838)=a` + owner visual directive (confirmed 2026-12-14):** Trigger butterfly motion **only on subagent spawn**; keep existing Sumi ink arrival for subagent report arrivals (no reverse return butterfly). Render a recognizable **fluttering neon butterfly silhouette** (`펄럭이는 네온 나비`) — distinct forewing and hindwing silhouette with organic wing-flap cadence and luminous neon edge/wing accents readable in both dark and light themes along the curved flight trajectory toward `#sbadge`.
- **`(3841)=ok` (confirmed 2026-12-14):**
  1. Standalone two-phase `feat` ticket (`261214-feat-wsdo-audit-inspector-and-subagent-butterfly-motion`), implemented by `ticket-worker-elevated:design` under the surgical-only Delegation Gate (`(3823)=a`).
  2. **BLOB prose optimistic Markdown:** Keep valid JSON pretty-printed via existing `auPrettyJSON` and keep XML/HTML/code payloads highlighted/escaped as code. Optimistically render prose BLOBs using the dashboard's existing safe Markdown parsing/rendering pipeline (`WsMdParser.parse` from `md-parser.js` + safe DOM rendering matching `memo.js` `renderMarkdown`, strictly no raw HTML execution), and provide a per-BLOB raw-view toggle so escaped numbered source lines stay inspectable while Copy always copies the original raw BLOB text.
  3. **Code body display-only JS formatting:** Add a lightweight tokenizer-based JS formatter for display of one-line/minified `ws/do` code bodies that preserves string literals, template literals, comments, regex literals, and interactive `ws.blob("KEY")` references, bounded by a size guard that falls back cleanly to plain escaped lines. Copy always preserves the original raw source code.
  4. **Live-source preview handoff:** After Phase 1 builds (`node frontend/build.mjs --install`) and passes fast verification gates in its pooled `full` worktree, retain the branch/worktree for live-source preview via `scripts/dev.py live-source swap` per `ai-docs/manuals/live-ui-workflow.md` (`(2870)=c`).
- **Owner live-preview selection (confirmed 2026-12-14):**
  - Audit inspector approved as-is. **Preset A (Quiet Ink)** is the only production style; Presets B and C are dropped.
  - The subagent robot badge sits in the far-left gutter of the `mcp_ws_do` row, left of the `✓` and aligned with the mail rows' `→` column. It is a bare `#i-agents` icon with no outline or pill; a count of 2 or more adds a session-rail-style bottom-right subscript.
  - **`(3867)=^` — keep all four butterfly trajectories** (M1 Flutter Rise, M2 Silk Glide, M3 Spiral Lift, M4 Breeze Hop) and pick them with a 4-item Fisher-Yates bag shuffle. Refills avoid the last played trajectory, and the butterflies of one multi-spawn draw sequentially from the bag, so they always fly distinct paths. `prefers-reduced-motion: reduce` still blocks the effect.
- **Compatibility tier:** **T0 (transparent)** — pure frontend dashboard assets and JS tests; zero changes to Go backend handlers, template structs, MCP tool schemas, `/mcp` hello, ring/store on-disk formats, or config manifests.
- **Review-settled implementation choices (design & completeness review, auto-confirmed):**
  - **`(3842)` [technical]:** Gate display-only JS auto-formatting in `dashboard-audit-window.js` to single-line/minified `ws/do` code bodies (preserving already multi-line scripts 1:1) rather than unconditionally reformatting all code bodies — keeps `renderOut`'s `L<line>` trace rows aligned 1:1 with raw `obj.code` line indices, while preserving `${...}` inside template literals and interactive `ws.blob("KEY")` spans.
  - **`(3843)` [announced]:** Implement the safe DOM Markdown renderer audit-locally in `dashboard-audit-window.js` using global `window.WsMdParser.parse` (`md-parser.js#L826`, loaded before `dashboard-audit-window.js` per `script_bundles.go:19`, `dashboard.tmpl:71,91,107`) with audit-scoped `.au-wd-md-*` styles in `dashboard-audit.css`, mount/toggle DOM nodes in `WsDoInspect.bind`/`show` (preserving `render`'s HTML-string contract for `panel.innerHTML`), and load `md-parser.js` in `frontend-wsdo-preview.test.js`'s `loadInspector()` VM harness — because `memo.js`'s `renderMarkdown` (`memo.js#L440`) is IIFE-private (`memo.js:215` exports only `WsMemo`), emits memo-paper `.memo-md-*` classes (`memo.css:54-75`), and `memo.js` is outside the 8-file scope.
  - **`(3844)` [announced]:** Wire per-window `WsDoInspect` disposal callbacks on `win` in `dashboard-audit.js` (invoked in `auRenderWindowBody` before overwriting `panel.innerHTML` and on early returns, in `auCloseWindow` at `dashboard-audit.js:820`, and on `visibilitychange`/`ws-page-visibility` pause) canceling `copy`/`showTimer`/`hideTimer`, `focusCard` WAAPI animations, and `wsLayoutScheduler.cancelOwner("au-wd-pop-" + win.id)`; compute `state.anchorX`/`anchorY`/`anchorVisible` before `measureSpawnFx(baseRect)` in `dashboard-conv-motion.js`'s `measureGeometry` (keeping `canvas.width`/`height` writes after all reads); and update `WsDoPreviewDev.replay()` (`dashboard-audit-rows.js:1493-1498`) to consume scheduled `wsReadPhase` measurement from `previewSpawnFX`.
  - **`(3845)` [announced]:** Split local Windows-V3-safe checks (`node build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend typecheck`, `npm run --prefix agents-plugin-tool/frontend test`, `node --test agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`) from `w5090` `ws/exec.locked` Go/contract checks (`./internal/frontendcontract/...` — also run by `npm run verify` per `frontend/package.json:11-12` — and targeted untagged `./internal/wsdashboard` asset/audit tests) per `ai-docs/manuals/live-ui-workflow.md:108` and `no-local-go-test-v3-20261116`. Dashboard asset parity is verified by those untagged `wsdashboard` asset tests, because `agents-plugin-tool/scripts/generate-package-assets.py` checks only `agents-plugin-wsflow/` (`rsrc`/`skills`).
- **Rejected:**
  - Shipping the ungated `WsDoPreviewDev` A/B/C switcher to `develop` or choosing a preset without live visual comparison (`(3837)` option b).
  - Reverse butterfly motion on subagent report arrivals (`(3838)` option b) — excessive visual churn during parallel subagent work.
  - Restoring retired legacy turn-token flight machinery or turn-token flash/shake CSS selectors from pre-`4b9693e76b` history.
  - Executing raw HTML inside BLOB prose Markdown previews (XSS and layout-isolation risk).
  - Mutating copied code when formatting `ws/do` JS for display (Copy must always emit original raw source).
  - Unconditionally reformatting already multi-line `ws/do` scripts (`(3842)` — shifts line numbers and breaks `renderOut` `L<line>` trace correspondence).
  - Exporting `memo.js` `renderMarkdown` or reusing `.memo-md-*` paper-colored CSS classes inside the audit window (`(3843)`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Frontend authoring contract compliance (`ai-docs/manuals/frontend-authoring.md`):**
  - Replace non-compositor WAAPI `boxShadow` and `backgroundColor` animations in `dashboard-conv-motion.js` (`oneShot` badge/group animations) and `outlineColor` in `dashboard-audit-window.js` (`focusCard`) with compositor-only `transform` / `opacity` animations.
  - Retain and cancel all new WAAPI animations (`oneShot`) and clear all timers (`robotPreviewTimer`, inspector hover/copy timers) on visibility hide, conversation switch, disposal, `resetSpawns`, and activity-lease pause.
  - Remove synchronous `getBoundingClientRect` inside `latestDoGroup` and schedule measurements through the shared layout scheduler (`wsReadPhase`).
  - Guard inspector `focusCard` against `prefers-reduced-motion` alongside `data-animation-paused` (skip smooth scrolling and outline/focus animations when reduced-motion is active).
  - Scope inspector popover scheduler owner/key per window (`"au-wd-pop-" + win.id`) rather than sharing a global key across windows, and register a per-window `WsDoInspect` cleanup callback in `dashboard-audit.js` to cancel timers, `focusCard` WAAPI animations, and `wsLayoutScheduler.cancelOwner("au-wd-pop-" + win.id)` on body re-render, close, and visibility pause.
  - Pass `internal/frontendcontract` cleanly with **zero new allowlist debt** in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`.
- **Verification posture (`frontend-fast-verify-policy-20261213`, `no-local-go-test-v3-20261116`):**
  - Run local JS/TS fast gates (no local `go test` on Windows V3): `node build.mjs --install` (in `agents-plugin-tool/frontend/`, or `node frontend/build.mjs --install` in `agents-plugin-tool/`), `npm run --prefix agents-plugin-tool/frontend typecheck`, `npm run --prefix agents-plugin-tool/frontend test`, and `node --test agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`.
  - Run Go/contract gates on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: [...])`: `go test -count=1 ./internal/frontendcontract/...` (note `npm run --prefix agents-plugin-tool/frontend verify` invokes `go test` internally and must run on `w5090`, not locally on Windows) and targeted untagged `./internal/wsdashboard` asset/audit checks (`-run 'TestDashboardAssetSourceAssembly|TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestPagesAndStreamsCarryTheAssetID|TestAudit'`), which verify dashboard asset parity (`generate-package-assets.py` checks only `agents-plugin-wsflow/`).
  - Never run unfiltered `go test -tags browser ./internal/wsdashboard` sweeps.
- **Live-source safety:** Do not merge Phase 1 to `develop` while the dev-only A/B/C preset switcher is mounted. Keep `develop` clean until Phase 2 removes the switcher and locks the chosen preset.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/md-parser.js` (`window.WsMdParser.parse`, loaded before `dashboard-audit-window.js`) and `agents-plugin-tool/internal/wsdashboard/assets/memo.js` (IIFE-private `renderMarkdown` pattern mirrored locally with audit-scoped `.au-wd-md-*` CSS, zero raw HTML execution).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js` (`auPrettyJSON`, custom JS tokenizer/highlighter, interactive `ws.blob("KEY")` pills).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js` (`pulseAnchor`, `turnToolRows`, Sumi arrival engine, `wsReadPhase` / layout scheduler integration).

## Prior Decisions

- 261212-feat-chat-panel-chronological-stream-and-sumi-rework (2026-12-13, Result): "WsConvMotion v2 animates live arrivals only. Arrivals are capped at 12, and the idle, hidden, reduced-motion, disabled, and reading gates apply." — bearing: constrains
- 0a5f572fb9 (2026-12-14, commit): "Replaced launchFlight export with pulseAnchor; getState drops flights/targetX/targetY; browser test updated." — bearing: constrains
- 22b25aff73 (2026-12-14, commit): "measureGeometry early return now clears anchorVisible so pulseAnchor never uses a stale anchor." — bearing: constrains
- 91974f2201 (2026-12-13, commit): "Reuse the verified prototype canvas choreography while retiring its LiveTurnSummary targets and frontend grouping." — bearing: constrains
- c510df7482 (2026-12-13, commit): "Inspector DoID remains shared while motion keys use immutable data-do-frag. Re-rendered growing heads and observed live calls must never replay." — bearing: constrains
- ffde9707e3 (2026-11-23, commit): "Resolve the search test deletion by moving develop's capped Raw inspector regression into the retained audit spans suite. The merged renderer still forwards the capped flag to the inspector count." — bearing: supports
- 261206-feat-code-mode-shared-fs-and-raw-blobs (2026-12-06, Result): "optional `blobs` on `ws/do` and a read-only `ws.blob(key)`. Bounds are checked before step 1: ≤262144 bytes per blob, ≤1 MiB total, ≤64 entries, key ≤256 bytes." — bearing: supports
- 28e766e6cc (2026-12-05, commit): "Preserve existing visibility and reduced-motion gates; cancel both timer and animation-frame stages." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Reconciles and modifies 8 files (`dashboard-audit-window.js`, `dashboard-audit-rows.js`, `dashboard-audit.js`, `dashboard-audit.css`, `dashboard-conv-motion.js`, `dashboard-conv-motion.css`, `dashboard-board.js`, `frontend-wsdo-preview.test.js`). |
| scope.surface | internal | Browser-local dashboard asset fragments and VM unit tests; zero Go backend, MCP schema, or store changes. |
| scope.new_public_symbol | yes | Adds `WsDoInspect` (`dashboard-audit-window.js`), Phase 1 `WsDoPreviewDev` (`dashboard-audit-rows.js`, removed in Phase 2), and `WsConvMotion` spawn exports (`spawnPresetOf`, `previewSpawnFX`, `resetSpawns`, `butterflyTime`, `butterflyFlight`, `butterflyGap`, `flutterPoint`, `butterflyPath`, `butterflyPoint`). |
| scope.new_type_contract | no | Classic dashboard JS/CSS and VM test only; no new TypeScript interfaces, Go structs, or wire contracts. |
| scope.test_surface | new-files | Introduces and extends `agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js` alongside existing `frontendcontract` and `wsdashboard` tests. |
| complexity.reuse_points | confirmed | Reuses global `window.WsMdParser.parse` (`agents-plugin-tool/internal/wsdashboard/assets/md-parser.js#L826`), mirrors IIFE-private `renderMarkdown` DOM construction (`memo.js#L440`) audit-locally, and reuses `auPrettyJSON` (`dashboard-audit-window.js#L276`) and `wsReadPhase`/`wsWritePhase`. |
| complexity.side_effect_risk | moderate | Modifies live SSE motion engine (`dashboard-conv-motion.js`), shared audit window interactions (`dashboard-audit-window.js`), and `frontendcontract` scheduler/WAAPI/timer rules. |
| risk.correctness | moderate | 3-way merge resolution against `4b9693e76b`, display-only JS formatting preserving raw Copy, and safe BLOB Markdown DOM rendering without HTML execution. |
| risk.fit | moderate | Must preserve `develop` turn-token retirement (`pulseAnchor`, `turnToolRows`) and dark/light Sumi parity across the two-phase preview and lock-in flow. |
| risk.test | moderate | `frontend-wsdo-preview.test.js` requires explicit `node --test` (not yet in `npm run verify`), and Phase 1 -> Phase 2 requires live-source visual inspection. |
| risk.security_or_contract | moderate | Prose BLOB Markdown must strictly prohibit raw HTML execution (XSS), and all edits must pass `TestFrontendSourceContract` with zero new `allowlist.tsv` debt. |

## Phases

### Phase 1: Reconcile v3 Preview Branch, Implement BLOB Markdown, JS Formatter, Contract Fixes, and Fluttering Neon Butterfly for Live Preview

**Goal:** Produce a clean, contract-compliant, fast-verified `impl/develop/*` branch in a pooled `full` worktree ready for live-source preview of presets A/B/C and the fluttering neon butterfly spawn motion against the running daemon.

**Scope:**
1. **Reconcile `origin/impl/develop/fe-ws-do-ui-preview` (`19ddd128dac6e41ae7f961ac1181ebb7112d9bdb`) onto current `develop`:**
   - Bring in the 8 preview files cleanly without reverting `develop`'s `4b9693e76b` token-flight retirement (`pulseAnchor`, `turnToolRows`, deleted `state.flights`, removed turn-token flash/shake CSS).
   - Resolve the three conflict regions in `dashboard-conv-motion.js` (state initialization, `isHighFpsNeeded`, debug state snapshot) and restore/preserve `mixRgb` for spawn butterfly rendering.
2. **Fluttering neon butterfly spawn motion (spawn-only):**
   - Upgrade spawn butterfly rendering in `dashboard-conv-motion.js` / `dashboard-conv-motion.css` so each spawned butterfly draws a recognizable **fluttering neon butterfly silhouette** (distinct upper forewings + lower hindwings, body/antennae accent, organic flapping modulation, crisp neon luminescence legible in both dark and light themes) flying along the curved trajectory from the spawn row to `#sbadge`.
   - Keep spawn-only triggering (no report-arrival butterfly; preserve Sumi ink arrival for reports) and keep existing reduced-motion, hidden-tab, paused, and max-active caps intact.
3. **`ws/do` Audit Inspector — BLOB prose optimistic Markdown:**
   - Enhance `formatBlob` (and popover previews where appropriate) in `dashboard-audit-window.js` + `dashboard-audit.css` to classify each BLOB cleanly: valid JSON -> `auPrettyJSON`; XML/HTML/code payloads -> highlighted/escaped numbered code lines; prose text -> optimistic safe Markdown rendering reusing global `window.WsMdParser.parse` with an audit-local safe DOM renderer (mirroring `memo.js` `renderMarkdown` without exporting `memo.js`, styled via audit-scoped `.au-wd-md-*` classes in `dashboard-audit.css`, zero raw HTML execution, bounded size guard with plain-text fallback). Mount and toggle the rendered Markdown DOM nodes inside `WsDoInspect.bind`/`show` so `render` preserves its HTML-string contract for `panel.innerHTML`.
   - Provide a per-BLOB Raw/Rendered toggle so users can inspect escaped numbered source lines at any time; Copy always copies the original raw BLOB string.
4. **`ws/do` Audit Inspector — display-only JS code formatting:**
   - Add a lightweight tokenizer-based JS formatter in `dashboard-audit-window.js` gated to single-line/minified `ws/do` code bodies (breaking statements/blocks and indenting cleanly while leaving already multi-line scripts 1:1 so `renderOut`'s `L<line>` trace rows remain aligned with raw `obj.code`), preserving string literals, template literals including `${...}` interpolations, single/multi-line comments, regex literals, and interactive `ws.blob("KEY")` spans, with a bounded size guard falling back cleanly to plain escaped lines.
   - Ensure Copy always copies the original unmodified raw source code.
5. **`frontend-authoring.md` contract fixes:**
   - Replace `boxShadow`/`backgroundColor` WAAPI animations in `dashboard-conv-motion.js` (`oneShot`) and `outlineColor` in `dashboard-audit-window.js` (`focusCard`) with compositor-only `transform`/`opacity`.
   - Track and cancel all new WAAPI animations (`oneShot`, `focusCard`) and clear all timers (`robotPreviewTimer` in `dashboard-conv-motion.js`; `copy`, `st.showTimer`, `st.hideTimer` in `dashboard-audit-window.js`) on hide, conversation switch, `resetSpawns`, window close/disposal, and activity-lease pause. In `dashboard-audit.js`, register a per-window `WsDoInspect` cleanup callback on `win` and invoke it in `auRenderWindowBody` (before overwriting `panel.innerHTML` and on early returns), in `auCloseWindow`, and on `visibilitychange`/`ws-page-visibility` pause, canceling timers, `focusCard` WAAPI animations, and `wsLayoutScheduler.cancelOwner("au-wd-pop-" + win.id)`.
   - In `dashboard-conv-motion.js`, replace synchronous `getBoundingClientRect` in `latestDoGroup` with scheduled `wsReadPhase` reads, and in `measureGeometry` compute `state.anchorX`/`anchorY`/`anchorVisible` from `anchorRect` and measured `h` before calling `measureSpawnFx(baseRect)` while keeping `canvas.width`/`height` writes after all reads.
   - Guard `focusCard` (`dashboard-audit-window.js`) with `prefers-reduced-motion` alongside `data-animation-paused`.
   - Scope inspector popover scheduler owner/key per window (`"au-wd-pop-" + win.id`) in `dashboard-audit-window.js`.
6. **Keep A/B/C preset switcher strictly for Phase 1 live preview:**
   - Keep `WsDoPreviewDev` (A: Quiet Ink, B: Signal Flow, C: Split Inspector + Replay / ×3 / Sample controls) functional on this branch for owner live-source inspection, updating `WsDoPreviewDev.replay()` (`dashboard-audit-rows.js`) to handle scheduled `wsReadPhase` measurement from `previewSpawnFX`, with clear Phase 2 removal markers; do NOT merge Phase 1 to `develop`.
7. **Tests & Verification:**
   - Extend `agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js` (loading `md-parser.js` inside `loadInspector()`'s VM harness) to cover: prose vs JSON/XML/code BLOB classification, safe audit-local Markdown rendering (no raw HTML execution, `.au-wd-md-*` DOM mount via `bind`/`show`) + raw toggle + raw Copy, JS display formatting gated to single-line/minified inputs (multi-line scripts preserved 1:1 for `renderOut` `L<line>` mapping) preserving strings/templates/`${...}`/comments/regex/`ws.blob` refs + raw Copy, reduced-motion guard in `focusCard`, WAAPI/timer/disposer lifecycle cleanup, and neon butterfly silhouette draw/geometry bounds.
   - Local (Windows-V3-safe, no local `go test`):
     - Run `node build.mjs --install` in `agents-plugin-tool/frontend/` (or `node frontend/build.mjs --install` in `agents-plugin-tool/`).
     - Run `npm run --prefix agents-plugin-tool/frontend typecheck` and `npm run --prefix agents-plugin-tool/frontend test`.
     - Run `node --test agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`.
   - Remote (`w5090` via `ws/exec.locked` with explicit `sync_dirs`):
     - Run `go test -count=1 ./internal/frontendcontract/...` (or `npm run --prefix agents-plugin-tool/frontend verify`, which invokes `TestFrontendSourceContract`) and targeted untagged `./internal/wsdashboard` asset/audit checks (`-run 'TestDashboardAssetSourceAssembly|TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestPagesAndStreamsCarryTheAssetID|TestAudit'`) from `agents-plugin-tool/` (dashboard asset parity is covered by these untagged `wsdashboard` asset tests; `generate-package-assets.py` checks only `agents-plugin-wsflow/`).
   - Record `### Result` on the branch and report `next: keep-branch` so the lead can hand off live-source preview to the owner and proceed to Phase 2 once the owner picks the final preset.

### Result (bd4c256c27) - 2026-12-14

Phase 1 landed on `impl/develop/folk-slip-avid` (`6f0aef97c1..bd4c256c27`). The worktree is built and ready for the lead's live-source preview swap. The `WsDoPreviewDev` A/B/C switcher stays mounted, with `PHASE 2` removal markers. Do not merge this phase to `develop`.

- **Reconcile (`dcf547e539`):** Merge commit of `19ddd128da`, so the preview history is preserved. The three `dashboard-conv-motion.js` conflicts are resolved by keeping `spawnFx` and dropping the preview's `lastOkKind`/`lastFailKind`, `state.flights`, and `targetX`/`targetY`. `mixRgb` is back. The `4b9693e76b` retirement is intact: `pulseAnchor`/`turnToolRows` remain, and no flash/shake CSS returned.
- **Neon butterfly (`b1d137bda4`):** Precomputed bezier forewing and hindwing pairs, plus body, antennae and thorax. The flap is eased and asymmetric: a fast 34% downstroke, a 5.4–7.4 Hz rate chosen per flight, and hindwings that lag the forewings. It draws in layers (halo stroke, fill, then two neon edge tones per theme; the light theme uses dark, saturated edges). Each butterfly is oriented along the flight tangent and clamped inside the canvas. It fires on spawn only; Sumi report arrivals are unchanged. The caps and the reduced-motion/hidden/paused gates still apply.
- **Motion contract fixes (`b1d137bda4`, `bd4c256c27`):**
  - `oneShot` keyframes are now transform/opacity only.
  - Animations are retained in a Set and cancelled on hide, pause, reset (`cancelSpawnFx`) and destroy. `robotPreviewTimer` is cleared on the same paths.
  - `latestDoGroup` reads in `wsReadPhase` (owner `conv-motion-preview`) and applies in `wsWritePhase`.
  - `measureGeometry` computes the anchor before `measureSpawnFx` and writes the canvas size last.
  - `previewSpawnFX(preset, opts, done)` invokes its callback exactly once, and `WsDoPreviewDev.replay` waits on it.
  - `scanSpawns` groups in a single pass with a constant number of `querySelectorAll` calls, and skips re-parsing finished flat rows.
  - The engine now also suspends under `:root[data-animation-paused]`.
- **Inspector lifecycle (`0dd6f5f002`, `f35d38631d`, `bd4c256c27`):**
  - `focusCard` uses transform/opacity only. Under reduced motion or pause it skips the animation and smooth scrolling.
  - Popover scheduler owner is `au-wd-pop-<win.id>`. The read callback only measures; any timer fallback runs outside the read phase, which clears the `read-phase-unresolved` contract finding.
  - New `WsDoInspect.dispose(win)` and `WsDoInspect.onDispose(win, fn)`; `bind` returns the disposer and stores it as `win.wsDoDispose`. Disposal is idempotent: it clears the copy/show/hide/place timers, restores pending Copy labels, cancels focus animations, and calls `cancelOwner`.
  - `dashboard-audit.js` disposes in `auRenderWindowBody` (before overwriting and on early returns), in `auCloseWindow`, and on `visibilitychange`/`ws-page-visibility` hide.
- **BLOB Markdown (`34d44fc1cf`):**
  - `classifyBlob` checks in this order:
    1. Larger than 64 KiB or 4000 lines → plain numbered lines.
    2. Valid JSON → `auPrettyJSON`.
    3. Markup or diff → code lines.
    4. Otherwise a heuristic picks code or prose: more Markdown-signal lines than code lines → prose; at least 40% code lines or more than 8% code punctuation → code; anything else → prose.
  - Prose gets a placeholder in `render`. `bind`/`show` mount an audit-local renderer built on `WsMdParser` (createElement/textContent only, raw HTML kept as text, links only for http(s)/mailto) with `.au-wd-md-*` styles.
  - Each prose BLOB has a Raw/Rendered toggle. Copy always copies the raw BLOB. If `WsMdParser` is missing, the BLOB falls back to raw lines.
- **JS display formatter (`34d44fc1cf`, `bd4c256c27`):**
  - Gate: code ≤ 64 KiB, some line longer than 160 chars, and either ≤ 2 lines or an average line length over 400. Multi-line scripts pass 1:1, so `L<line>` trace rows stay aligned.
  - The lexer keeps strings, templates with nested `${}`, comments and regex verbatim, and the output feeds the existing highlighter, so `ws.blob` chips still work.
  - `braceMode` stops early, indentation is capped at 16 levels, and output is capped at `min(256 KiB, max(4 KiB, 4×input))`. Lex failure, unbalanced braces or exceeding the cap fall back to raw lines. Copy always copies the raw `obj.code`.
- **Verification:**
  - Local: `node frontend/build.mjs --install` built 74 bundles with exit 0; `npm run --prefix frontend typecheck` exited 0; `npm run --prefix frontend test` ran 3864 tests (3861 passed, 0 failed, 3 skipped); `node --test` over `frontend-wsdo-preview`, `frontend-audit`, `frontend-audit-spans` and `testdata/conv-extra-motion.test.cjs` passed 106/106.
  - w5090: `go test -count=1 ./internal/frontendcontract/...` ok, with no `allowlist.tsv` changes. The targeted untagged `./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestPagesAndStreamsCarryTheAssetID|TestAudit'` run was ok (46 PASS, 0 FAIL/SKIP).
  - No browser-tag sweep was run.
- **Review (lite):**
  - `code-review-lite`: clean, with one Minor (Copy label stuck after a visibility pause), fixed in `bd4c256c27`.
  - `code-review-performance:medium`: two Important findings, both fixed in `bd4c256c27`: the formatter's `braceMode` O(N²) scan and the O(H·S) query sweep in `scanSpawns`. Open Minor: `focusCard`/Preset C `scrollIntoView` runs synchronously after DOM writes on click.
- **Pending:** No live visual check yet of the butterfly in both themes, the Markdown view, or the formatted code. That waits for the owner's A/B/C live-source preview.

### Phase 2: Lock Owner-Selected Preset, Remove Dev Switcher, and Finalize for Merge

**Depends on:** Phase 1 `### Result` and owner selection of the final preset (`A: Quiet Ink`, `B: Signal Flow`, or `C: Split Inspector`) plus any visual polish notes from live-source preview.

**Goal:** Remove the dev-only preset switcher, bake in the owner's single chosen preset, verify all fast frontend gates, and make the branch ready for independent `code-review-lite` and merge to `develop`.

**Scope:**
1. Remove `WsDoPreviewDev` switcher DOM, styles, and sessionStorage switching logic so no dev-only controls ship in production.
2. Lock in the single owner-selected preset (and apply any owner visual feedback from live preview) cleanly, deleting dead styles/branches for the two unchosen presets.
3. Update `frontend-wsdo-preview.test.js` for the locked single-preset contract and assert no dev-only switcher mounts.
4. Run the full fast verification gates:
   - Local (Windows-V3-safe): `node build.mjs --install` in `agents-plugin-tool/frontend/` (or `node frontend/build.mjs --install` in `agents-plugin-tool/`), `npm run --prefix agents-plugin-tool/frontend typecheck`, `npm run --prefix agents-plugin-tool/frontend test`, and `node --test agents-plugin-tool/internal/wsdashboard/frontend-wsdo-preview.test.js`.
   - Remote (`w5090` via `ws/exec.locked` with explicit `sync_dirs`): `go test -count=1 ./internal/frontendcontract/...` (or `npm run --prefix agents-plugin-tool/frontend verify`) and targeted untagged `./internal/wsdashboard` asset/audit checks (`-run 'TestDashboardAssetSourceAssembly|TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestPagesAndStreamsCarryTheAssetID|TestAudit'`) from `agents-plugin-tool/`.
5. Record `### Result` for Phase 2 and report `next: merge` for lead-owned `code-review-lite`, live-source revert verification, and Ready-to-Merge handoff to Office Main.

### Result (b77453b55a) - 2026-12-14

Phase 2 landed on `impl/develop/folk-slip-avid` (`6ee569d106..b77453b55a`). It applies the owner's live-preview selection recorded under Decisions: Preset A, the left-gutter robot badge, and the M1–M4 bag shuffle. The live-source mount was reverted before teardown: `python scripts/dev.py live-source revert`, then `status` reported `active: False` (generation 20).

- **Live-preview iteration (`320183b45b`):**
  - Gutter robot badge: a bare `#i-agents` icon placed as the head's first child and absolutely positioned left of the `✓`, plus a `.d-wsdp-robot-sub` subscript for counts of 2 or more. `pulseSpawnGroup` keyframes keep `translateY(-50%)`.
  - Four trajectories (`motionCtrl`/`motionFlight`): M1 Flutter Rise, M2 Silk Glide, M3 Spiral Lift, M4 Breeze Hop. M4 lasts 0.48–0.55s with exactly two wingbeats and a four-ray arrival sparkle. Flocks launch on a 75–90ms stagger with fanned lateral offsets.
- **Lock and shuffle (`b77453b55a`):**
  - `SPAWN_MOTIONS` is a frozen `[m1, m2, m3, m4]`. New pure export `shuffleMotionBag(rng, avoid)` runs Fisher-Yates and moves avoided items behind the others.
  - Each engine keeps a private `motionBag`/`lastMotion`. `drawSpawnMotion(flockUsed)` refills only when the bag is empty, avoiding `[lastMotion, ...flockUsed]`, so a 3- or 4-butterfly flock that straddles a bag boundary still flies distinct motions.
  - `spawnFX(target, info)` no longer takes a preset. A spawn blocked by a gate (motion off, reduced motion, hidden, paused, `:root[data-animation-paused]`) returns before drawing, so the bag does not advance.
  - `butterflyFlight` always returns a motion flight; the organic loop flight and loop path are deleted.
- **Removed:**
  - Engine and preview: `WsDoPreviewDev` (`dashboard-audit-rows.js` is byte-identical to its pre-Phase-1 version), the `.d-wsdp-dev*` toolbar and its `ws.wsdoPreview.*` sessionStorage keys, `SPAWN_PRESETS`/`spawnPresetOf`/`spawnMotionOf`/`previewSpawnFX`/`latestDoGroup`/`previewRobots`/`robotPreviewTimer`, `fx.preset`/`fx.preview`, and the B/C branches in `pulseSpawnBadge`, `pulseSpawnGroup`, `swoopTone` and the draw path.
  - Under Preset A: the C-only `.d-wsdp-cards` DOM and CSS, and the label and `+N` chips (only the playbook chip is created).
  - CSS: every `:root[data-wsdp-preset]` selector. The A rules are now unconditional, including the collapsed-by-default blob list in `dashboard-audit.css`; blob toggles render `aria-expanded="false"`.
- **Verification:**
  - Local: `node frontend/build.mjs --install` exited 0 (74 bundles, 0 warnings). `npm run --prefix frontend typecheck` exited 0. `npm run --prefix frontend test` exited 0: 3864 tests, 3861 pass, 0 fail, 3 skipped, 0 warnings. `node --test` on `frontend-wsdo-preview.test.js`, `frontend-audit.test.js`, `frontend-audit-spans.test.js` and `testdata/conv-extra-motion.test.cjs`: 110/110.
  - `python agents-plugin-tool/scripts/generate-package-assets.py --check` first failed: the gitignored `wspackage/generated` was stale for wsflow files this branch does not touch. After regenerating, it exits 0.
  - w5090: `go test -count=1 -p 2 -parallel 4 ./internal/frontendcontract/...` ok. The targeted `./internal/wsdashboard` `-run 'TestDashboardAssetSourceAssembly|TestGeneratedAssetEmbedSmoke|TestGeneratedAssetDevRoot|TestPagesAndStreamsCarryTheAssetID|TestAudit|CSS|Template'` run is ok.
- **Review:**
  - `code-review-lite`: clean, one Minor open — no test asserts the default blob `aria-expanded="false"` or the `[data-au-wd-toggle]`/`[data-au-wd-all]` click toggles.
  - `code-review-performance:medium`: clean, one Minor open — `drawSwoop` calls `spawnColors()` per swoop instead of reusing `drawSpawnFx`'s `colors`.
  - Still open from Phase 1 (Minor): `focusCard` calls `scrollIntoView` synchronously after DOM writes.
- **Not done:** no worker-side live visual capture of the final build; the owner's live-preview review of `320183b45b` stands in for it.


## Resolution (2026-12-14)

Preset A + left-gutter robot badge + M1-M4 bag shuffle shipped; dev preview switcher removed.
