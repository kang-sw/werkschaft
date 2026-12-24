---
title: Wave 2 대시보드 프레임·대화스크롤·내비게이션·ViewB JS 4종 기계적 분할
blocked-by:
  - 261224-refactor-split-dashboard-rail-leads-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-rail-leads-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b21e19c7c75c6dde
sage-review-completeness-reviewed: b21e19c7c75c6dde
completed: 2026-12-25
---

# Wave 2 Mechanical Split: Dashboard Frames, Convo Scroll, Navigation & Ticketmap ViewB (`frames`, `convo-scroll`, `conv-navigation`, `ticketmap-viewb`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four oversized no-separator fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:53,86,128,137`, joined with `""`) exceed `35 KiB` (`35,840 B`) and are all verified LF-only (`0 CR`) on HEAD `cd4cd4c11206`:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js` (`57,668 B`, `1,053` lines, LF-only, SHA-256 `98e17d0b7c40...`, `pages.go:137`; `allowlist.tsv:76-79` `raf` `(top)`/`cvRO`/`queueFrameHeight`/`scheduleMockupSync`, `:160-161` `read-phase-write` `mountFrame`/`unmountFrame`). Verified after-parent seam: `L551/L552` (before `// docFrame resolves...` + `var frameWins = new WeakMap();`) -> `dashboard-frames.js` (`L1..551`, `28,646 B`) + `dashboard-frames-nav.js` (`L552..1053`, `29,022 B`; `min_margin = 1,698 B`).
   - **Mathematically unavoidable 1-row `allowlist.tsv` filename-only relocation:** `scheduleMockupSync` (`L55`, byte `2,815`) through `queueFrameHeight` (`L796`, byte `43,312`) spans `40,497 B > 30,720 B`, so no contiguous `<= 30,720 B` verbatim fragment can hold all 6 rows. After-parent ordering keeps 5 of 6 rows (`L76 (top)`, `L77 cvRO`, `L79 scheduleMockupSync`, `L160 mountFrame`, `L161 unmountFrame`) untouched on `dashboard-frames.js` and relocates ONLY `L78` (`raf` `queueFrameHeight`) `file` column to `internal/wsdashboard/assets/dashboard-frames-nav.js` (zero net row additions; `frontendcontract/checker.go:397-401`, `allowlist.go:16,73-81`).
   - Note: `boardJump` (`L574`)..`captureBoardHistory` (`L679`) land in Part 2, so `frontend/src/lib/board-jump.test.ts:30,61,80,94,117` (which directly `readFileSync`s `dashboard-frames.js`) must read via `readAssetSource` or concatenate both fragments.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (`40,453 B`, `889` lines, LF-only, SHA-256 `01fddafd8e35...`, `pages.go:53`; `allowlist.tsv:197` `scroll-listener` `createConvoScroll` at `L863`). Verified **before-parent** seam: `L437/L438` (before `function compensate() {`) -> `dashboard-convo-scroll-core.js` (`L1..437`, `20,301 B`) + `dashboard-convo-scroll.js` (`L438..889`, `20,152 B`; `min_margin = 10,419 B`), keeping `allowlist.tsv:197` (`L863`) inside `dashboard-convo-scroll.js` with zero `allowlist.tsv` edits. Note: `selection_composer_test.go:294` (`read("dashboard-convo-scroll.js")` extracting `createConvoScroll`), `conversation_follow_test.go:35`, `testdata/convo-scroll-harness.cjs:14`, and `testdata/composite-budget.browser.cjs:91` (`SCROLL_SITES`) must cover both fragments.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js` (`37,858 B`, `731` lines, LF-only, SHA-256 `78104e2ded95...`, `pages.go:86`; `allowlist.tsv:155` `read-phase-write` `ensureUserJump` at `L659`, `:196` `scroll-listener` `(top)` at `L508,L714`). Verified **before-parent** seam: `L339/L340` (before `// --- chat block actions`) -> `dashboard-conv-navigation-history.js` (`L1..339`, `19,179 B`) + `dashboard-conv-navigation.js` (`L340..731`, `18,679 B`; `min_margin = 11,541 B`), keeping both `allowlist.tsv` sites (`L508,659,714`) inside `dashboard-conv-navigation.js` with zero `allowlist.tsv` edits. Verified on HEAD via `node -e "new vm.Script(...)"`: BOTH halves are individually valid standalone JS for `testdata/loaf-phase4-assets.test.cjs:5,15` (add `dashboard-conv-navigation-history.js` to `assets.wsdashboard` at `:5` without adding to the skip list at `:15`).
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-viewb.js` (`44,112 B`, `943` lines, LF-only, SHA-256 `d127947ff173...`, `pages.go:128`; `allowlist.tsv:96` `raf` `ticketMap.viewB.schedule` at `L566-568`, `tm:hier-begin..end` at `L17-49`, `ticketMap.viewB = (function () {` opener at `L1`). Verified after-parent seam: `L569/L570` (before `// layout is layoutHier...` + `function layout() {`) -> `dashboard-ticketmap-viewb.js` (`L1..569`, `25,734 B`) + `dashboard-ticketmap-viewb-layout.js` (`L570..943`, `18,378 B`; `min_margin = 4,986 B` vs draft `L298/L299` `707 B`), keeping the `ticketMap.viewB` opener (`ticketmap_assets_test.go:14`), `tm:hier-begin..end` (`testdata/ticketmap-hier.test.cjs:17`), AND `schedule()` (`allowlist.tsv:96`) all inside `dashboard-ticketmap-viewb.js` with zero `allowlist.tsv` edits! Update `ticketmap_assets_test.go` at `L36` (`TestTicketMapAssetPositions`), `L61-77` (`TestTicketMapScriptScope` multi-fragment assembly matching existing `dashboard-ticketmap-graph.js` pattern), and `L224` (`TestTicketMapNoRepoTicketRefs`).

Loader exclusivity verified on HEAD `cd4cd4c11206`: all 4 files appear exclusively in `dashboardScriptFiles` (`pages.go:53,86,128,137`), with 0 hits in `script_bundles.go`, `frame_assets.go`, or `companion_rig_studio.go`, and all `dashboard-*.js` files are automatically embedded by `pages.go:29`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all frame/board-jump, conversation scroll, conversation navigation, and Ticketmap View B behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files verbatim into 2 adjacent LF-only fragments (`8` output `.js` files total, each strictly `<= 30,720 B`), registered in `dashboardScriptFiles` (`pages.go`), `asset_source_test.go:46`, and `testdata/asset-source.cjs:39` `fragments`.
- **`(7152)` Concrete seams, before/after ordering, and `ticketmap-viewb` balanced cut (technical, auto-confirmed):** Use `dashboard-frames.js` + `dashboard-frames-nav.js` (`L551/L552`, `min_margin = 1,698 B`), `dashboard-convo-scroll-core.js` + `dashboard-convo-scroll.js` (`L437/L438`, before-parent keeping `allowlist.tsv:197` untouched), `dashboard-conv-navigation-history.js` + `dashboard-conv-navigation.js` (`L339/L340`, before-parent keeping `allowlist.tsv:155,196` untouched and both halves standalone `new vm.Script`-valid), and `dashboard-ticketmap-viewb.js` + `dashboard-ticketmap-viewb-layout.js` (`L569/L570`, `min_margin = 4,986 B`, over draft `L298/L299` `707 B` margin which also relocated `allowlist.tsv:96`).
- **`(7153)` Unavoidable 1-row filename-only `allowlist.tsv` relocation for `dashboard-frames.js` `queueFrameHeight` (technical, auto-confirmed):** Relocate ONLY the `file` column of `allowlist.tsv:78` (`raf` `queueFrameHeight`) to `internal/wsdashboard/assets/dashboard-frames-nav.js` (zero net row additions; 5 of 6 rows stay on `dashboard-frames.js`) over non-verbatim function reordering, because `scheduleMockupSync` (`L55`, byte `2,815`) through `queueFrameHeight` (`L796`, byte `43,312`) spans `40,497 B > 30,720 B` (`frontendcontract/checker.go:397-401`, `allowlist.go:16,73-81`; matches Wave 2 precedent `f7e2ed0061`, `261224-refactor-split-dashboard-files-preview-wave2`, `261224-refactor-split-wswhiteboard-pill-js-slot4`).
- **Serialized behind prerequisite:** Blocked by `261224-refactor-split-dashboard-rail-leads-wave2`.
- **Rejected:** Reordering functions inside `dashboard-frames.js` (breaks byte-for-byte verbatim split); adding new `allowlist.tsv` rows or editing `.gitattributes`; using any harness token in new fragment filenames.

## Constraints

- Every output `.js` file MUST be strictly `<= 30,720 B`, LF-only (`0 CR` bytes), and preserve exact byte-for-byte `""`-concatenation parity for assembled `dashboard.js`.
- Zero net `allowlist.tsv` row additions: relocate ONLY the `file` column on `L78` (`raf` `queueFrameHeight` -> `internal/wsdashboard/assets/dashboard-frames-nav.js`); all other 9 allowlist rows (`L76-77,79,96,155,160-161,196-197`) remain untouched on their original filenames; verified by `go test ./internal/frontendcontract/...`.
- Zero edits to `.gitattributes` and zero harness tokens in all new filenames (verified by `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`).
- Keep `pages.go` `dashboardScriptFiles` as an explicit multi-line string literal list with trailing commas and no interior comments.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js` (split `L1..551`) & new `dashboard-frames-nav.js` (`L552..1053`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (split `L438..889`) & new `dashboard-convo-scroll-core.js` (`L1..437`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js` (split `L340..731`) & new `dashboard-conv-navigation-history.js` (`L1..339`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-viewb.js` (split `L1..569`) & new `dashboard-ticketmap-viewb-layout.js` (`L570..943`)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:53,86,128,137`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments:39` — add all 4 parent->2-fragment mappings)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (relocate ONLY `file` column on `L78` `raf` `queueFrameHeight` -> `internal/wsdashboard/assets/dashboard-frames-nav.js`; zero net row additions)
- Go test readers:
  - `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go` (`L36,61-77,224` — position, multi-fragment `TestTicketMapScriptScope` assembly, and no-repo-ticket-stem scan for `dashboard-ticketmap-viewb-layout.js`)
  - `agents-plugin-tool/internal/wsdashboard/selection_composer_test.go` (`L294` — concatenate `read("dashboard-convo-scroll-core.js")+read("dashboard-convo-scroll.js")`)
  - `agents-plugin-tool/internal/wsdashboard/conversation_follow_test.go` (`L35` — concatenate `mustAsset("dashboard-convo-scroll-core.js")+mustAsset("dashboard-convo-scroll.js")`)
  - `agents-plugin-tool/internal/wsdashboard/conversation_reply_pair_test.go` (`L230` — concatenate `dashboard-conv-navigation-history.js` + `dashboard-conv-navigation.js`)
- Direct TS/Node/CJS/browser raw readers migrated to `readAssetSource('wsdashboard', ...)` or paired fragment lists:
  - `agents-plugin-tool/frontend/src/lib/board-jump.test.ts` (`L30,61,80,94,117` — read both `dashboard-frames.js` + `dashboard-frames-nav.js` or via `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-mockup-idle.test.js` (`L7,121`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-user-jump.test.js` (`L7`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-scroll.test.js` (`L53`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js` (`L367`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-loaf-phase1.test.js` (`L322`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (`L5` — add `dashboard-conv-navigation-history.js`; both halves pass standalone `new vm.Script`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs` (`L91` — cover both `wsdashboard/assets/dashboard-convo-scroll-core.js` and `wsdashboard/assets/dashboard-convo-scroll.js`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-scroll-harness.cjs` (`L14`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/companion-shortcut.test.cjs` (`L6,78,192`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs` (`L1708`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs` (`L34,228,239`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p3.browser.cjs` (`L36,218`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs` (`L45,243`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` (`L28,238`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-ownership.test.cjs` (`L274`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/dashboard-conv-actions.test.cjs` (`L7,69`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/panel-freeze.test.cjs` (`L592,594`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/panelcard.test.cjs` (`L12`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/frontend-dump.test.cjs` (`L11,878`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/dogfood-bridges.test.cjs` (`L6,9`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-closed-batch.test.cjs` (`L111`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-live-harness.cjs` (`L16`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conversation-date-separator.test.cjs` (`L11,151`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conversation-residency.test.cjs` (`L11,107`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-slicing.test.cjs` (`L7,167`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs` (`L10,218`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/conv-turn-auto-collapse.test.cjs` (`L20`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-hier.test.cjs` (`L17` — switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-ticketmap-viewb.js')`)
- Verified `readAssetSource`-only consumers (auto-covered once `testdata/asset-source.cjs:39` is updated; run in verification): `frontend-viewport-first-switch.test.js:14`, `frontend-perf-switch-scroll.test.js:20`, `testdata/global-shortcuts.test.cjs:11,396` (reads assembled `dashboard.js` via `readAssetSource`), `testdata/board-anchor.test.cjs:27`, `testdata/board-scroll-controller.test.cjs:471`, `testdata/board-scroll-update-harness.cjs:173`, `testdata/board-snap-deck-feel.browser.cjs:39`, `testdata/frame-cap.test.cjs:7`, `testdata/frame-inline.test.cjs:100`, `testdata/html-preview-zoom-dom.cjs:11`, `testdata/board-cv-asks.test.cjs:9`, `testdata/session-cache-frames.test.cjs:32`, `testdata/session-reentry-burst.test.cjs:442`, `testdata/gallery-frame-wheel.test.cjs:11`, `testdata/session-reset-retention.test.cjs:153`, `testdata/composer-pending-nav.test.cjs:63`, `testdata/badge-navigation.test.cjs:28`, `testdata/conv-reveal.test.cjs:193`, `testdata/board-free-canvas-harness.cjs:19`, `testdata/wbupdate-virtualstore-perf.test.cjs:672`, `testdata/lead-popover.test.cjs:1131`, `testdata/session-swap-voice-ticketmap-overlays.test.cjs:286`.

## Prior Decisions

- `f7e2ed00` (2026-12-24, commit): "Relocated only the 9 moved allowlist.tsv rows... (267 -> 267 lines, zero net additions); updated jank_sourcemap_test.go... composite-budget.browser.cjs SCROLL_SITES paths, loaf-phase4-assets.test.cjs fragment list..." — bearing: supports
- `261224-refactor-split-dashboard-files-preview-wave2` (2026-12-24, Decisions): "Strict allowlist.tsv filename-only relocation (2 rows moved, net delta = 0, total rows unchanged)." — bearing: supports
- `261224-refactor-split-wswhiteboard-pill-js-slot4` (2026-12-24, Decisions): "Zero net new allowlist.tsv rows — relocate file column only on moved sites, verified by go test ./internal/frontendcontract/..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 split JS files -> 8 fragments plus pages.go, asset_source_test.go, asset-source.cjs, allowlist.tsv (1 row), 4 Go tests, 1 TS test, and 24+ Node/CJS/browser readers. |
| scope.surface | cross-module | Touches internal/wsdashboard, internal/frontendcontract/testdata/allowlist.tsv, and frontend/src/lib/board-jump.test.ts. |
| scope.new_public_symbol | no | Pure intra-IIFE verbatim classic-JS fragment splits; no exported Go, TS, or global JS symbols added. |
| scope.new_type_contract | no | No Go struct/interface, wire schema, or config manifest changes. |
| scope.test_surface | existing | Updates existing Go, Node/CJS, browser, and TS test readers; no new test files required. |
| complexity.reuse_points | confirmed | Reuses testdata/asset-source.cjs:39 fragments map, ticketmap_assets_test.go:69-77 multi-fragment assembly pattern, and pages.go:29 //go:embed. |
| complexity.side_effect_risk | low | Pure mechanical verbatim cut with zero-separator concatenation; assembled dashboard.js SHA-256 is byte-for-byte identical. |
| risk.correctness | low | Exact byte-for-byte concatenation parity verified against pre-split SHA-256; zero runtime logic edits. |
| risk.fit | low | Matches established Wave 2 dashboardScriptFiles, ticketmap_assets_test.go, and filename-only allowlist.tsv relocation precedents. |
| risk.test | high | Largest direct-reader surface in the batch (4 Go tests including ticketmap_assets_test.go/selection_composer_test.go, board-jump.test.ts, loaf-phase4-assets.test.cjs standalone vm.Script, composite-budget.browser.cjs, and 20+ Node/CJS harnesses). |
| risk.security_or_contract | moderate | Must preserve assembled dashboard.js SHA-256 parity, zero net allowlist.tsv growth (1 filename-only relocation on L78), ticketMap single-IIFE scope, standalone vm.Script validity on both conv-navigation halves, and zero harness tokens. |

## Phases

### Phase 1: Mechanical verbatim split of 4 Frames, Convo-Scroll, Navigation & ViewB fragments and test-reader updates

1. **Record pre-split baseline SHA-256** of assembled `dashboard.js` and each of the 4 target `.js` files, plus baseline `allowlist.tsv` line count.
2. **Split all 4 JS files verbatim** into `8` adjacent LF-only fragments (`<= 30,720 B` each, `0 CR`, byte-for-byte `part1 + part2 == original`):
   - `dashboard-frames.js` (`L1..551`, `28,646 B`) + `dashboard-frames-nav.js` (`L552..1053`, `29,022 B`)
   - `dashboard-convo-scroll-core.js` (`L1..437`, `20,301 B`) + `dashboard-convo-scroll.js` (`L438..889`, `20,152 B`) (before-parent)
   - `dashboard-conv-navigation-history.js` (`L1..339`, `19,179 B`) + `dashboard-conv-navigation.js` (`L340..731`, `18,679 B`) (before-parent)
   - `dashboard-ticketmap-viewb.js` (`L1..569`, `25,734 B`) + `dashboard-ticketmap-viewb-layout.js` (`L570..943`, `18,378 B`)
3. **Update loader, allowlist, and source registries:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:53,86,128,137`): insert all 4 new sibling filenames in exact before/after adjacency (multi-line literal, trailing commas, no interior comments).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L46`): mirror exact `dashboardScriptFiles` order.
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L39` `fragments`): register all 4 parent->2-fragment mappings in exact loader order.
   - `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`: relocate ONLY the `file` column on `L78` (`raf` `queueFrameHeight`) from `internal/wsdashboard/assets/dashboard-frames.js` to `internal/wsdashboard/assets/dashboard-frames-nav.js` (zero net row growth; verify line count unchanged).
4. **Update Go, TS, Node/CJS, and browser test readers:**
   - `ticketmap_assets_test.go`: add `dashboard-ticketmap-viewb-layout.js` at `L36` (`TestTicketMapAssetPositions`), assemble both fragments in `TestTicketMapScriptScope` (`L61-77`), and add `assets/dashboard-ticketmap-viewb-layout.js` at `L224` (`TestTicketMapNoRepoTicketRefs`).
   - `selection_composer_test.go:294`, `conversation_follow_test.go:35`, `conversation_reply_pair_test.go:230`: concatenate the paired fragments.
   - `frontend/src/lib/board-jump.test.ts:30,61,80,94,117`: concatenate both `dashboard-frames.js` + `dashboard-frames-nav.js` (or load via `readAssetSource`).
   - `testdata/loaf-phase4-assets.test.cjs:5`: add `'dashboard-conv-navigation-history.js'` to `assets.wsdashboard` (both halves pass standalone `new vm.Script`).
   - `testdata/composite-budget.browser.cjs:91`: include both `wsdashboard/assets/dashboard-convo-scroll-core.js` and `wsdashboard/assets/dashboard-convo-scroll.js`.
   - Migrate all remaining direct `fs.readFileSync` readers listed in `## Affected Files` to `readAssetSource('wsdashboard', ...)`.
5. **Verify exact byte-for-byte parity, size/LF caps, `allowlist.tsv` zero net growth, and all Go/Node/TS/browser tests.**

## Verification

- Exact byte parity & LF/size verification script: confirm all 8 output files are `<= 30,720 B`, `0 CR` bytes, each pair's `""` concatenation AND assembled `dashboard.js` match their pre-split SHA-256 baselines, `allowlist.tsv` has identical line count with only 1 filename-only relocation (`queueFrameHeight`), and `git diff -- .gitattributes` is empty.
- `cd agents-plugin-tool && go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestTicketMap|TestSelectionComposer|TestConversationFollow|TestConversationReplyPair|TestJankSourceMap|TestDashboardAssets'`
- `cd agents-plugin-tool && go test ./internal/frontendcontract/...`
- `cd agents-plugin-tool && go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
- `cd agents-plugin-tool && node --test internal/wsdashboard/frontend-mockup-idle.test.js internal/wsdashboard/frontend-user-jump.test.js internal/wsdashboard/frontend-scroll.test.js internal/wsdashboard/frontend-interaction.test.js internal/wsdashboard/frontend-loaf-phase1.test.js internal/wsdashboard/frontend-viewport-first-switch.test.js internal/wsdashboard/frontend-perf-switch-scroll.test.js internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs internal/wsdashboard/testdata/companion-shortcut.test.cjs internal/wsdashboard/testdata/locks-helpers.test.cjs internal/wsdashboard/testdata/board-anchor.test.cjs internal/wsdashboard/testdata/board-cv-asks.test.cjs internal/wsdashboard/testdata/board-scroll-controller.test.cjs internal/wsdashboard/testdata/board-scroll-ownership.test.cjs internal/wsdashboard/testdata/frame-cap.test.cjs internal/wsdashboard/testdata/frame-inline.test.cjs internal/wsdashboard/testdata/dashboard-conv-actions.test.cjs internal/wsdashboard/testdata/panel-freeze.test.cjs internal/wsdashboard/testdata/panelcard.test.cjs internal/wsdashboard/testdata/frontend-dump.test.cjs internal/wsdashboard/testdata/dogfood-bridges.test.cjs internal/wsdashboard/testdata/conv-closed-batch.test.cjs internal/wsdashboard/testdata/conversation-date-separator.test.cjs internal/wsdashboard/testdata/conversation-residency.test.cjs internal/wsdashboard/testdata/session-swap-slicing.test.cjs internal/wsdashboard/testdata/session-swap-layout.test.cjs internal/wsdashboard/testdata/conv-turn-auto-collapse.test.cjs internal/wsdashboard/testdata/ticketmap-hier.test.cjs internal/wsdashboard/testdata/global-shortcuts.test.cjs internal/wsdashboard/testdata/composer-pending-nav.test.cjs internal/wsdashboard/testdata/badge-navigation.test.cjs internal/wsdashboard/testdata/conv-reveal.test.cjs internal/wsdashboard/testdata/gallery-frame-wheel.test.cjs internal/wsdashboard/testdata/session-cache-frames.test.cjs internal/wsdashboard/testdata/session-reentry-burst.test.cjs internal/wsdashboard/testdata/session-reset-retention.test.cjs internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs internal/wsdashboard/testdata/lead-popover.test.cjs internal/wsdashboard/testdata/session-swap-voice-ticketmap-overlays.test.cjs`
- `cd agents-plugin-tool && for f in internal/wsdashboard/testdata/composite-budget.browser.cjs internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs internal/wsdashboard/testdata/board-snap-deck-p3.browser.cjs internal/wsdashboard/testdata/board-snap-deck-p4.browser.cjs internal/wsdashboard/testdata/board-snap-deck-feel.browser.cjs; do node --check "$f" || exit 1; done` (and opt-in Playwright lane when available: `go test -tags browser ./internal/wsdashboard -run 'TestBoardSnapDeck|TestCompositeBudget'`)
- `cd agents-plugin-tool/frontend && node --test "src/lib/board-jump.test.ts"`

### Result (3609aeb423) - 2026-12-25

Landed on `impl/develop/debit-dweeb-eagle` over base `b9de681ab4`: `186d725cdf` (verbatim split + loader/registry + allowlist) and `3609aeb423` (31 test-only direct-reader migrations).

- **Post-baseline growth, 3-way frames split (lead-approved):** `7b64a12d35` (mockup remount hooks, after this ticket's `cd4cd4c11206` baseline) grew `dashboard-frames.js` to `60,469 B` / `1,115` lines. The planned `L551/L552` seam would leave part 2 at `31,823 B > 30,720 B`, and every 2-way cut under the cap lands inside `boardJump` or between its doc comment and body. So frames is split 3-way: `dashboard-frames.js` (`L1..551`, `28,646 B`) + `dashboard-frames-nav.js` (`L552..1031`, `28,080 B`) + `dashboard-frames-remount.js` (`L1032..1115`, `3,743 B`: `frameHeights`, `setFrameHeights`, `mockupReloadUrl`, `reloadFrameInPlace`, `remountMockupFrame`; no allowlist sites). That makes **9** output fragments instead of 8. The planned seam and the single `queueFrameHeight` allowlist relocation are unchanged.
- The other three splits land as planned: `dashboard-convo-scroll-core.js` (`20,301 B`) + `dashboard-convo-scroll.js` (`20,152 B`); `dashboard-conv-navigation-history.js` (`19,179 B`) + `dashboard-conv-navigation.js` (`18,679 B`); `dashboard-ticketmap-viewb.js` (`25,734 B`) + `dashboard-ticketmap-viewb-layout.js` (`18,378 B`). Their source files were unchanged since the baseline (SHA prefixes `01fddafd8e35`, `78104e2ded95`, `d127947ff173`).
- Registered in `pages.go` `dashboardScriptFiles`, `asset_source_test.go`, and `testdata/asset-source.cjs` (new `fragments` block) in loader order. `allowlist.tsv`: only the `raf`/`queueFrameHeight` file column moved to `dashboard-frames-nav.js` (`265 -> 265` lines). `.gitattributes` untouched.
- Readers: a complete repo-wide `git grep` turned up every direct reader. Go tests concatenate fragments (`ticketmap_assets_test.go` positions/scope/no-repo-refs, `selection_composer_test.go`, `conversation_follow_test.go`, `conversation_reply_pair_test.go`). `board-jump.test.ts` joins all three frames fragments. Node, CJS, and browser readers use `readAssetSource`, and `convo-scroll-harness.cjs` keeps the `CONVO_SCROLL_SRC` override. `composite-budget.browser.cjs` lists both convo-scroll fragments under `convoScrollForced`. `loaf-phase4-assets.test.cjs` adds `dashboard-conv-navigation-history.js` (standalone-valid; not skip-listed).

Verification:
- Parity script: each parent's fragment concat matches its pre-split SHA-256. Assembled `dashboard.js` SHA-256 `be75ca7af35071b263a3c1b6d34e25c09b75eece196911d4c04afa9bd055d77e` matches pre/post. All 9 fragments are `<= 30,720 B` with `0 CR`.
- `go test ./internal/frontendcontract/...` ok. `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch` ok. `go test -short -count=1 ./internal/wsdashboard` ok (434.6s). The ticket's focused `-run` set passes.
- `node --test` over 44 files: 697/713 pass. The 16 failures reproduce identically on base `b9de681ab4` (frontend-interaction x4, frontend-perf-switch-scroll x1 hyg#51, frontend-scroll x1, panelcard x9, session-cache-frames x1). `board-jump.test.ts` passes 7/7. `node --check` passes on all edited browser and harness `.cjs` files.
- `-tags browser`: TestCompositeClassifierCases and TestCompositeRetentionBrowser pass. The TestBoardSnapDeck* failures are identical at HEAD and base (`desktopShell is not defined` at bootstrap; feel 4/2). TestCompositeAccumulationBudgetBrowser hits the test-deadline SIGTERM at both HEAD and base.
- Review: lite (`code-review-lite` + `code-review-performance:medium`) over `b9de681ab4..3609aeb423`. Both are clean, with no escalation.
