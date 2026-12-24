---
title: Wave 2 대시보드 코어 셸·시너리 JS 3종 기계적 분할 (dashboard·scenery-manager·shell-bridge)
blocked-by:
  - 261224-refactor-split-dashboard-voice-onboarding-iife-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-voice-onboarding-iife-wave2: prerequisite
  261210-feat-electron-ctrl-r-card-routing: "excludes dashboard-shell-host.js until 261210 lands/rebases (per 261127:79)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9d0076907148c487
sage-review-completeness-reviewed: 9d0076907148c487
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Core Shell & Scenery JS (`dashboard.js`, `dashboard-scenery-manager.js`, `dashboard-shell-bridge.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three high-fan-out/core-shell oversized scripts inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go`, joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`55acc5889b`) and are all LF-only (0 CR bytes, trailing LF). All three appear **exclusively** in `dashboardScriptFiles` (`pages.go:45,59,212`; **0 hits** in `script_bundles.go` standalone slices, `frame_assets.go`, or `companion_rig_studio.go`), and all three can be split 2-way with every resulting file `<= 30,720 B` and **zero `allowlist.tsv` edits** (all 11 allowlisted sites stay in their exact original filenames):

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js` (`52,999 B`, `968` lines, LF-only, outer IIFE head `L1: (function () {` closed at `dashboard-lifecycle.js` tail `pages.go:215`; `pages.go:45`).
   - `allowlist.tsv` rows (5 total, ALL in `L1..548`): `:98` `raf` `(top)` `L13`, `:99` `raf` `queueVisibilityRecheck` `L153`, `:100` `raf` `restoreScroll` `L535`, `:101` `raf` `scrollState` `L526`, `:214` `scroll-listener` `(top)` `L503`.
   - Verified verbatim seam: **`L548/L549`** (replacing draft `L451/L452`, which would relocate `:100,:101,:214`): `dashboard.js` `L1..548` (`30,672 B`, 48 B headroom, retaining `(function` head for `devassets_heavy_test.go:51` & `assets_id_heavy_test.go:284` and all 5 allowlist rows) + `dashboard-layout-answers.js` `L549..968` (`22,327 B`, starting at `// #convo's scroll position` `L549`, including `live = cvLive()` `L556`) = `52,999 B`.
   - **CRITICAL ORDER & READER INVARIANTS:**
     - `convo_gallery_shell_test.go:93-95` asserts `slices.Index(dashboardScriptFiles, "dashboard-convo-glue.js") == slices.Index(dashboardScriptFiles, "dashboard.js") + 1` — must be updated to assert contiguous `dashboard.js` -> `dashboard-layout-answers.js` -> `dashboard-convo-glue.js` (`d`, `d+1`, `d+2`), preserving `dashboard-convo-glue.js:6-8` hoisting order (`live = cvLive()` still runs before `dashboard-convo-glue.js`).
     - **`testdata/asset-source.cjs:22,39-46` declaration-precedence trap:** `fragments` is checked BEFORE `declarations`, and `'wsdashboard/dashboard.js'` is in `declarations` (`L22`, assembling all of `dashboardScriptFiles`). Therefore `'dashboard.js'` MUST **NOT** be added to `fragments` (that would break ~55 callers expecting the full assembled dashboard bundle); instead, raw direct readers of the head `assets/dashboard.js` file read `dashboard.js` + `dashboard-layout-answers.js` (or switch to `readAssetSource('wsdashboard', 'dashboard.js')` where full bundle source is intended).
     - Historical fixture `agents-plugin-tool/internal/wslive/testdata/historical-summary/wsagent.json:78` MUST NOT be modified.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-manager.js` (`36,643 B`, `648` lines, LF-only, standalone IIFE `L2: ;(function () {` .. `L648: })();` with CJS `module.exports = api` at `L647`, `pages.go:59`; `allowlist.tsv:90` `raf` `create.afterPaint` at `L359,361`).
   - Verified standalone IIFE seam: **`L181/L182`** (after `bindShell` closing `}` at `L181`, before `function create(env)` at `L182`; replacing draft `L305/L306` which cut inside `create()`'s closure!):
     - `dashboard-scenery-shell.js` (`L3..181` raw `8,912 B` + ~300 B IIFE/CJS/browser wrapper ≈ `~9.2 KiB`, loaded before parent): standalone IIFE declaring `var WsSceneryShell = (function () { ... })();` returning `{ bindShell: bindShell, ensureOverlaySignal: ensureOverlaySignal }` (required because `dashboard-scenery-manager.js` calls and re-exports `ensureOverlaySignal` as `overlayYieldFor` at `L184, L606, L608, L611`), also publishing `window.__WsSceneryShell` guarded by `if (typeof window !== "undefined")` and `module.exports` guarded by `if (typeof module !== "undefined" && module.exports)`, with zero module-top-level `document`/`window` capture.
     - `dashboard-scenery-manager.js` (`L1..2` + `L182..648` raw `27,731 B` + ~400 B bridge ≈ `~28.1 KiB`, keeping `allowlist.tsv:90` `create.afterPaint` untouched): resolves shell helper via `(typeof WsSceneryShell !== "undefined" ? WsSceneryShell : null) || (typeof window !== "undefined" && window.__WsSceneryShell) || (typeof require === "function" ? require("./dashboard-scenery-shell.js") : null)` and destructures/binds `bindShell` and `ensureOverlaySignal`.
   - **CRITICAL CJS `require()` & REQUIRE-LESS VM CONTRACT:** Directly `require()`d by `testdata/scenery-manager-pack.test.cjs:4`, `frontend/src/scenery/scenery-worker-fallback.test.ts:231`, `testdata/scenery-manager.test.cjs:6,284,306,371,510`, `testdata/gallery-launch.test.cjs:733`, and `assets/gal-launch.js:76`. **AND** `testdata/scenery-manager.test.cjs:126` runs `vm.runInNewContext` with `{module:mod, MutationObserver:...}` (NO `window`, NO `require`!) and `:431` runs with `{window, document}` (NO `module`, NO `require`!) — the lexical `var WsSceneryShell` + `typeof require === "function"` guard + migrating `:126,:431` to `readAssetSource('wsdashboard', 'dashboard-scenery-manager.js')` keeps every browser, CJS `require()`, and isolated VM caller working seamlessly!
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js` (`50,388 B`, `970` lines, LF-only, no-sep fragment inside outer IIFE at **`pages.go:212`** — correcting draft's `pages.go:210`, which is excluded `dashboard-shell-host.js`).
   - `allowlist.tsv` rows (5 total, ALL inside `shFrameInit` `L422..898`): `:144` `read-phase-unresolved` `shFrameInit.dim` `L600-603`, `:145` `read-phase-unresolved` `shFrameInit.post2` `L653-675`, `:170` `read-phase-write` `shFrameInit.inline`, `:210` `scroll-listener` `shFrameInit` `L721`, `:256` `scroll-listener-read` `shFrameInit` `L721`.
   - Verified verbatim seam: **`L418/L419`** (after compact CSS var block ending `L417` + blank `L418`, before `// shFrameInit wires` doc comment `L419`, keeping all 5 allowlist rows in `dashboard-shell-bridge.js`): `dashboard-shell-shortcuts.js` `L1..418` (`20,969 B`) + `dashboard-shell-bridge.js` `L419..970` (`29,419 B`) = `50,388 B`.

**Explicit exclusion (per `261127:79`):**
- `dashboard-shell-host.js` (`40,922 B`, `840` lines, `pages.go:210`) is explicitly excluded from this ticket and deferred behind live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing` (`ai-docs/tickets/ready/261210-feat-electron-ctrl-r-card-routing.md:105-106`, remote owner `impl/develop/pecan-snide-oval`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Pure mechanical intra-bundle JS split; outer dashboard closure, scenery manager (browser, Node CJS `require()`, and VM sandboxes), and shell bridge behavior remain identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 files into 2 files (`6` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`) and LF-only, with **zero `allowlist.tsv` edits**.
- **`(7141)` (auto-confirmed technical) Concrete zero-allowlist-edit 2-way seams, `convo_gallery_shell_test.go:93` update, `scenery-manager` CJS/VM bridge, and `asset-source.cjs` declaration precedence:**
  - **`dashboard.js` (`52,999 B`) -> verbatim `L548/L549`:** `dashboard.js` (`L1..548`, `30,672 B`) + `dashboard-layout-answers.js` (`L549..968`, `22,327 B`), over draft `L451/L452` (which relocated `allowlist.tsv:100,101,214`). Update `convo_gallery_shell_test.go:93-95` to verify contiguous `dashboard.js` -> `dashboard-layout-answers.js` -> `dashboard-convo-glue.js`. Keep `'wsdashboard/dashboard.js'` in `testdata/asset-source.cjs:22` `declarations` ONLY (do NOT add `'dashboard.js'` to `fragments` at `:39`, which takes precedence over `declarations`).
  - **`dashboard-scenery-manager.js` (`36,643 B`) -> load-before-parent standalone IIFE at `L181/L182`:** `dashboard-scenery-shell.js` (`L3..181`, `8,912 B` raw / `~9.2 KiB` wrapped, lexical `var WsSceneryShell` exporting `{ bindShell, ensureOverlaySignal }`, guarded `if (typeof window !== "undefined") window.__WsSceneryShell = ...` and `if (typeof module !== "undefined" && module.exports) module.exports = ...`, zero module-top-level `document`/`window` capture) loaded before `dashboard-scenery-manager.js` (`L1..2` + `L182..648`, `27,731 B` raw / `~28.1 KiB` wrapped, keeping `allowlist.tsv:90` `create.afterPaint` and resolving `(typeof WsSceneryShell !== "undefined" ? WsSceneryShell : null) || (typeof window !== "undefined" && window.__WsSceneryShell) || (typeof require === "function" ? require("./dashboard-scenery-shell.js") : null)` for both `bindShell` and `ensureOverlaySignal`), over draft `L305/L306` (which cut inside `create()`'s closure). Register `'dashboard-scenery-manager.js': ['dashboard-scenery-shell.js', 'dashboard-scenery-manager.js']` in `testdata/asset-source.cjs:39` and migrate `testdata/scenery-manager.test.cjs:126,431` VM sandboxes to `readAssetSource`.
  - **`dashboard-shell-bridge.js` (`50,388 B`, `pages.go:212`) -> verbatim `L418/L419`:** `dashboard-shell-shortcuts.js` (`L1..418`, `20,969 B`) loaded before `dashboard-shell-bridge.js` (`L419..970`, `29,419 B`, keeping `// shFrameInit wires` doc comment and all 5 `allowlist.tsv` rows `:144,:145,:170,:210,:256` untouched). Register `'dashboard-shell-bridge.js': ['dashboard-shell-shortcuts.js', 'dashboard-shell-bridge.js']` in `testdata/asset-source.cjs:39` and migrate all raw Node/Go readers listed in `## Affected Files`.
- **Exclusion of `dashboard-shell-host.js` (`261127:79`):** Defer `dashboard-shell-host.js` behind live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing`.
- **Serialized on `pages.go` axis:** Blocked by `261224-refactor-split-dashboard-voice-onboarding-iife-wave2`.
- **Rejected:** Adding `'dashboard.js'` to `testdata/asset-source.cjs:39` `fragments` (breaks full-bundle `declarations` callers); cutting `dashboard-scenery-manager.js` inside `create()` at `L305/L306` or calling bare `require()` without `typeof require === "function"` guard; splitting `dashboard-shell-host.js` ahead of `261210`; editing `allowlist.tsv`, `harness_name_scan_test.go`, `wsagent.json:78`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): verbatim `""`-concatenated `cmp` byte parity for `dashboard.js` and `dashboard-shell-bridge.js`; exact browser, Node CJS `require()`, and VM parity for `dashboard-scenery-manager.js`.
- Every resulting `.js` file (all 6 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (all 11 rows `:90,:98-101,:144-145,:170,:210,:214,:256` remain in their original filenames; verify `go test ./internal/frontendcontract`).
- New filenames (`dashboard-layout-answers.js`, `dashboard-scenery-shell.js`, `dashboard-shell-shortcuts.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`); verify `TestCommonCodeHasNoHarnessNameBranch` with zero `harness_name_scan_test.go` edits.
- Do not modify `dashboard-shell-host.js`, `internal/wslive/testdata/historical-summary/wsagent.json`, `allowlist.tsv`, `harness_name_scan_test.go`, or `.gitattributes`.
- Cited line numbers reflect baseline `55acc5889b`; rebase onto `develop` after `261224-refactor-split-dashboard-voice-onboarding-iife-wave2` lands and locate insertion points in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` by filename/symbol.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js` (modify) + `dashboard-layout-answers.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-scenery-shell.js` (add) + `dashboard-scenery-manager.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-shortcuts.js` (add) + `dashboard-shell-bridge.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles` at `:45,:59,:212`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` order at `:46`)
- `agents-plugin-tool/internal/wsdashboard/convo_gallery_shell_test.go` (`:93-95` contiguous `dashboard.js` -> `dashboard-layout-answers.js` -> `dashboard-convo-glue.js` check)
- `agents-plugin-tool/internal/wsdashboard/cards_test.go` (`:11` — include `assets/dashboard-layout-answers.js` in Lucide icon scan alongside `assets/dashboard.js`)
- `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go` (`:226` — scan both `assets/dashboard-shell-shortcuts.js` and `assets/dashboard-shell-bridge.js` for ticket-stem references)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:39` `fragments` map: add `'dashboard-scenery-manager.js'` and `'dashboard-shell-bridge.js'` ONLY; keep `'wsdashboard/dashboard.js'` in `declarations` at `:22`)
- Direct raw Node/browser test readers for `dashboard-scenery-manager.js` (1 file; CJS `require()` callers `scenery-manager-pack.test.cjs:4`, `frontend/src/scenery/scenery-worker-fallback.test.ts:231`, `gallery-launch.test.cjs:733`, and `gal-launch.js:76` work transparently):
  - `agents-plugin-tool/internal/wsdashboard/testdata/scenery-manager.test.cjs` (`:126,:431` VM sandboxes -> `readAssetSource('wsdashboard', 'dashboard-scenery-manager.js')`)
- Direct raw Node test readers for `dashboard-shell-bridge.js` (9 files -> `readAssetSource('wsdashboard', 'dashboard-shell-bridge.js')`):
  - `agents-plugin-tool/internal/wsdashboard/frontend-companion-messenger.test.js` (`:1447,:1605,:1623`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-compact-delivery.test.js` (`:25`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-geometry.test.js` (`:8,:25`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/companion-shortcut.test.cjs` (`:7`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/remote-chat-shortcut.test.cjs` (`:8,:60,:61,:98,:103`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/shell-post-layout.test.cjs` (`:6`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/titlebar.test.cjs` (`:107`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-scroll-lock.test.cjs` (`:590`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/webcard-native.test.cjs` (`:650`)
- Direct raw Node/browser test readers of head `assets/dashboard.js` (15 files -> read `dashboard.js` + `dashboard-layout-answers.js` or `readAssetSource('wsdashboard', 'dashboard.js')` where appropriate):
  - `agents-plugin-tool/internal/wsdashboard/frontend-scroll.test.js` (`:6`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js` (`:76,:113,:185,:297`)
  - `agents-plugin-tool/internal/wsdashboard/stage-fill.test.js` (`:101`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-live-harness.cjs` (`:19`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-live-call-graft.browser.cjs` (`:17`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/rail-header-menu.test.cjs` (`:116`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-scroll-lock.test.cjs` (`:10`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-turn-summary.test.cjs` (`:11`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-extra-motion.test.cjs` (`:13`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/gallery-view-state.test.cjs` (`:117`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs` (`:73,:647`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`:52,:207-209` — add `DASHBOARD_JS_HEAD_PARTS = ['dashboard.js', 'dashboard-layout-answers.js']` with `WS_BOARD_NAV_ASSETS` overlay fallback matching `DASHBOARD_CORE_PARTS` at `:23-40` so `shipped(WSD, 'dashboard.js', ...)` resolves `boardCanonicalItem`, `boardChoiceResets`, and `boardRead`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs` (`:247`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs` (`:253`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/jank-modal.browser.cjs` (`:16`)
- Verified unchanged (no edits required): `devassets_heavy_test.go:51`, `assets_id_heavy_test.go:284`, `titlebar_test.go:114` (`WsDesktopTitlebarInset.set(` at `L854` stays in `dashboard-shell-bridge.js`), `jank_sourcemap_test.go`, `frontend-loaf-phase1.test.js:98` (uses `readAssetSource`), `testdata/scenery-manager-pack.test.cjs`, `frontend/src/scenery/scenery-worker-fallback.test.ts`, `testdata/gallery-launch.test.cjs`, `allowlist.tsv`, `dashboard-shell-host.js`, `internal/wslive/testdata/historical-summary/wsagent.json`.

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots; `dashboard-shell-host.js` deferred behind `261210`." — bearing: constrains
- `261224-refactor-split-dashboard-mention-cardslead-iife-wave2` (2026-12-24, Decisions): "`(7100)` Load-before-parent standalone IIFE + CJS `module.exports`/`require()` bridge with zero module-top-level `document`/`window` capture." — bearing: supports
- `261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2` (2026-12-24, Decisions): "`(7133)` Lexical `var` helper IIFE works in window-less and require-less Node `vm` contexts as well as browser bundles." — bearing: supports
- `da16adf6b02e` (2026-11-29, commit): "Wave 1 M4-C split `dashboard-lifecycle.js` into contiguous no-separator modules in `dashboardScriptFiles` with byte-identical `cmp -s` concatenation." — bearing: supports
- `83b9825c11e7` (2026-12-05, commit): "`convo_gallery_shell_test.go` enforces `dashboard-convo-glue.js` load order immediately after `dashboard.js`." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 core-shell/scenery assets split into 6 files plus pages.go, 4 Go tests, testdata/asset-source.cjs, and 24 direct Node/browser test files |
| scope.surface | internal | Verbatim intra-bundle fragments for dashboard.js and shell-bridge plus private WsSceneryShell helper bridge for scenery-manager; public WsShellBridgeScenery and CJS exports unchanged |
| scope.new_public_symbol | no | All public window and CJS module.exports APIs remain identical; WsSceneryShell is bundle-private |
| scope.new_type_contract | no | Zero HTTP, MCP, store, DOM/CSS, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, convo_gallery_shell_test.go, cards_test.go, ticketmap_assets_test.go, testdata/asset-source.cjs, and 24 direct Node/browser test files |
| complexity.reuse_points | confirmed | Reuses (7100)/(7133) CJS + lexical-var standalone IIFE helper pattern, verbatim dashboardScriptFiles fragment pattern (da16adf6b02e), and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | Touches outer dashboard.js IIFE head, shared pages.go/asset_source_test.go, convo_gallery_shell_test.go adjacency guard, CJS require() + VM scenery loader, and 24 direct test readers |
| risk.correctness | moderate | Preserving dashboard.js 48 B headroom at L548/L549, convo-glue hoisting order, require-less/window-less VM sandboxes at scenery-manager.test.cjs:126,431, and asset-source.cjs declaration precedence |
| risk.fit | low | Follows settled Wave 2 verbatim and CJS-safe standalone IIFE patterns serialized behind 261224-refactor-split-dashboard-voice-onboarding-iife-wave2 |
| risk.test | moderate | High direct-reader fan-out across Go, Node, TypeScript (scenery-worker-fallback.test.ts), and 4 .browser.cjs harnesses |
| risk.security_or_contract | moderate | Retains all 11 allowlist.tsv rows (:90,:98-101,:144-145,:170,:210,:214,:256) in original filenames with zero allowlist edits, preserves wsagent.json:78 and dashboard-shell-host.js untouched, and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split dashboard.js, dashboard-scenery-manager.js, and dashboard-shell-bridge.js into <= 30 KiB files

Before editing any file (after rebasing onto `261224-refactor-split-dashboard-voice-onboarding-iife-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for `cmp` parity and untouched-file checks.

1. **Split all 3 JS files into `6` `<= 30,720 B` LF-only files per `(7141)`:**
   - **`dashboard.js` (`52,999 B`) verbatim at `L548/L549`:** keep `L1..548` (`30,672 B`, preserving `(function` head and all 5 `allowlist.tsv` rows `:98-101,:214`) in `dashboard.js` and move `L549..968` (`22,327 B`, from `// #convo's scroll position` `L549`) to `dashboard-layout-answers.js`.
   - **`dashboard-scenery-manager.js` (`36,643 B`) standalone load-before-parent IIFE at `L181/L182`:** extract `L3..181` (`ensureOverlaySignal` + `bindShell` helpers, `8,912 B` raw) into `dashboard-scenery-shell.js` (`~9.2 KiB`, standalone IIFE declaring `var WsSceneryShell = (function () { ... return { bindShell: bindShell, ensureOverlaySignal: ensureOverlaySignal }; })();`, guarded with `if (typeof window !== "undefined") window.__WsSceneryShell = WsSceneryShell;` and `if (typeof module !== "undefined" && module.exports) module.exports = WsSceneryShell;`, zero module-top-level `document`/`window` capture); retain `L1..2` + `L182..648` (`create(env)` including `allowlist.tsv:90` `create.afterPaint` and `api` exports, `27,731 B` raw / `~28.1 KiB` wrapped) in `dashboard-scenery-manager.js` resolving `(typeof WsSceneryShell !== "undefined" ? WsSceneryShell : null) || (typeof window !== "undefined" && window.__WsSceneryShell) || (typeof require === "function" ? require("./dashboard-scenery-shell.js") : null)` for both `bindShell` and `ensureOverlaySignal`.
   - **`dashboard-shell-bridge.js` (`50,388 B`) verbatim at `L418/L419`:** move `L1..418` (`20,969 B`) to `dashboard-shell-shortcuts.js` and keep `L419..970` (`29,419 B`, from `// shFrameInit wires` `L419`, retaining all 5 `allowlist.tsv` rows `:144,:145,:170,:210,:256`) in `dashboard-shell-bridge.js`.
2. **Register new fragments and update Go tests (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert `"dashboard-layout-answers.js"` immediately after `"dashboard.js"` (`:45`), `"dashboard-scenery-shell.js"` immediately before `"dashboard-scenery-manager.js"` (`:59`), and `"dashboard-shell-shortcuts.js"` immediately before `"dashboard-shell-bridge.js"` (`:212`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror all 3 insertions in `TestDashboardAssetSourceAssembly` (`:46`).
   - `agents-plugin-tool/internal/wsdashboard/convo_gallery_shell_test.go:93-95`: update adjacency check to verify contiguous `dashboard.js` -> `dashboard-layout-answers.js` -> `dashboard-convo-glue.js`.
   - `agents-plugin-tool/internal/wsdashboard/cards_test.go:11`: add `"assets/dashboard-layout-answers.js"` alongside `"assets/dashboard.js"`.
   - `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go:226`: scan `"assets/dashboard-shell-shortcuts.js"` alongside `"assets/dashboard-shell-bridge.js"`.
3. **Register in `testdata/asset-source.cjs:39` & migrate all direct Node/browser readers:**
   - Add ONLY `'dashboard-scenery-manager.js': ['dashboard-scenery-shell.js', 'dashboard-scenery-manager.js']` and `'dashboard-shell-bridge.js': ['dashboard-shell-shortcuts.js', 'dashboard-shell-bridge.js']` to `fragments` at `testdata/asset-source.cjs:39` (do NOT add `'dashboard.js'` to `fragments`; `'wsdashboard/dashboard.js'` remains in `declarations` at `:22`).
   - Migrate `testdata/scenery-manager.test.cjs:126,431` VM sandboxes to `readAssetSource('wsdashboard', 'dashboard-scenery-manager.js')`.
   - Migrate all 9 raw `dashboard-shell-bridge.js` readers and all 15 raw head-`dashboard.js` readers listed in `## Affected Files` (`dashboard.js` readers concatenate `dashboard.js` + `dashboard-layout-answers.js` or use `readAssetSource('wsdashboard', 'dashboard.js')` where full bundle source is expected; `testdata/board-scroll-update-boundary-fixture.cjs` adds `DASHBOARD_JS_HEAD_PARTS` matching `DASHBOARD_CORE_PARTS` with `WS_BOARD_NAV_ASSETS` fallback).

### Result (9ac94cb916) - 2026-12-24

- **Landed (base `1f8ce6bbfd`, `PRE_SPLIT_SHA`):** six LF-only split files, all `<= 30,720 B` with 0 CR bytes and a trailing LF:
  - `dashboard.js`: `30,672 B`, L1..548.
  - `dashboard-layout-answers.js`: `22,327 B`, L549..968.
  - `dashboard-scenery-shell.js`: `9,451 B`.
  - `dashboard-scenery-manager.js`: `28,207 B`.
  - `dashboard-shell-shortcuts.js`: `22,773 B`, L1..456.
  - `dashboard-shell-bridge.js`: `30,651 B`, L457..1024.
- **Registrations:** the three new files are registered in `pages.go` and in the `asset_source_test.go` mirror. Both fragments are added to `testdata/asset-source.cjs` in a new `Object.assign` block; `'dashboard.js'` stays only in `declarations`.
- **Go test updates:**
  - `convo_gallery_shell_test.go`: now pins the `d`/`d+1`/`d+2` order.
  - `cards_test.go`: the Lucide icon scan includes `dashboard-layout-answers.js`.
  - `ticketmap_assets_test.go`: the ticket-stem scan includes `dashboard-shell-shortcuts.js`.
- **Test readers:** the raw `dashboard.js` head readers now concatenate both halves; `board-scroll-update-boundary-fixture.cjs` does this through `DASHBOARD_JS_HEAD_PARTS`. The shell-bridge readers and the two `scenery-manager.test.cjs` VM sandboxes now use `readAssetSource`. `webcard-native.test.cjs` and `frontend-card-ctrl-r.test.js` already used it, so they were not changed.
- **Decisions and drift:**
  - Seams moved with develop drift: shell-bridge splits at `L456/L457` (was `L418/L419`), and the scenery seam is `L182/L183` (`create(env)` is now at L183).
  - `auth_refresh_ui_test.go` was missing from the ticket. Its Goja harness runs raw single assets, so it now loads `dashboard-shell-shortcuts.js` before `dashboard-shell-bridge.js`; `shShellInit` needs `shCommandFallback` from the shortcuts half.
- **Verification:**
  - `cmp` parity: both verbatim pairs match `1f8ce6bbfd`.
  - Scenery: the helper and manager bodies are verbatim line ranges of the original. `node --check` passes on both files and on their `""` and `"\n;\n"` concatenations.
  - The untouched-file guard is clean, and all 12 `allowlist.tsv` rows keep their original filenames.
  - `go test ./internal/wsdashboard` (`-timeout 40m`): ok in 899.9s. The default 10m timeout panics on this package.
  - `frontendcontract`, `TestCommonCodeHasNoHarnessNameBranch` and `TestTestwaitRatchet|TestWindowsTestStaticGuards`: ok.
  - Node, 30 files: 580 pass, 7 fail. All 7 failures are identical on the base tree.
  - `scenery-worker-fallback.test.ts`: 19/19.
  - Playwright: `jank-modal` PASS and `board-scroll-update-boundary` 60/0. `conv-live-call-graft`, `board-snap-deck-0512` and `board-snap-deck-p4` fail identically on base.
  - `go vet` fails only at the pre-existing `voice_routes_test.go:884` (go1.24 `testing.Context`).
- **Review:** full, 4 lenses at large tier over `1f8ce6bbfd..9ac94cb916`. Round 1 was clean (correctness, fit, test, performance), with 3 Minor items and no escalation.

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, syntax, and untouched-file guards** against `PRE_SPLIT_SHA`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 6 `.js` files.
   - Verify exact `cmp` parity of `dashboard.js` + `dashboard-layout-answers.js` and `dashboard-shell-shortcuts.js` + `dashboard-shell-bridge.js` vs `git show "$PRE_SPLIT_SHA":<original>`; verify `node --check` on `dashboard-scenery-shell.js`, `dashboard-scenery-manager.js`, and their `""` and `"\n;\n"` concatenations.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js agents-plugin-tool/internal/wslive/testdata/historical-summary/wsagent.json`.
2. **Go suites** (`ws/exec.locked` for full/multi-package runs per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSource|TestConvoGalleryShell|TestAssembleDashboardScriptsUTF16SourceMap|TestScriptLineStartMetadata|TestCards|TestTicketMap|TestTitlebar|TestDevAssets|TestAssetsID' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node, TypeScript & opt-in browser suites:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/scenery-manager-pack.test.cjs testdata/scenery-manager.test.cjs testdata/gallery-launch.test.cjs frontend-companion-messenger.test.js frontend-compact-delivery.test.js frontend-geometry.test.js frontend-scroll.test.js frontend-interaction.test.js stage-fill.test.js testdata/companion-shortcut.test.cjs testdata/remote-chat-shortcut.test.cjs testdata/shell-post-layout.test.cjs testdata/titlebar.test.cjs testdata/convo-scroll-lock.test.cjs testdata/webcard-native.test.cjs testdata/rail-header-menu.test.cjs testdata/conv-turn-summary.test.cjs testdata/conv-extra-motion.test.cjs testdata/gallery-view-state.test.cjs testdata/session-swap-layout.test.cjs)`
   - Frontend TS test (`agents-plugin-tool/frontend/package.json:8`): `(cd agents-plugin-tool/frontend && node --test src/scenery/scenery-worker-fallback.test.ts)`
   - Opt-in Playwright browser tests (run under `ws/exec.locked` with `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH` if configured, or record explicit opt-in omission): `(cd agents-plugin-tool/internal/wsdashboard && node testdata/conv-live-call-graft.browser.cjs && node testdata/board-snap-deck-0512.browser.cjs && node testdata/board-snap-deck-p4.browser.cjs && node testdata/jank-modal.browser.cjs && node --test testdata/board-scroll-update-boundary.test.cjs)`
