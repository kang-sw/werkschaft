---
title: Wave 2 대시보드 컴포저 코어 프래그먼트 JS 4종 기계적 분할 (delivery·exec·selections·status)
blocked-by:
  - 261224-refactor-split-dashboard-board-core-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-board-core-wave2: prerequisite
  261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract: "unblocked — pre-router already merged (f28decc21e) & closed in .done/ (226a04a92c), clearing dashboard-composer-delivery.js"
  261210-feat-electron-ctrl-r-card-routing: "non-dependency read-only context reference to dashboard-composer-exec.js:1077 (actual isCtrlR at L1206 on HEAD)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f05ca1b7e4d80f18
sage-review-completeness-reviewed: f05ca1b7e4d80f18
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Composer Core Fragments (`delivery`, `exec`, `selections`, `status`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four cohesive oversized no-separator Composer fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:108-117`, joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`55acc5889b`) and are all LF-only (0 CR bytes, trailing LF). All four appear **exclusively** in `dashboardScriptFiles` (**0 hits** in `script_bundles.go` standalone slices, `frame_assets.go`, or `companion_rig_studio.go`), are automatically embedded by `pages.go:29` (`assets/dashboard-*.js`), and are unblocked: `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract` is already merged (`f28decc21e`) and closed in `.done/` (`226a04a92c`), cleanly clearing `dashboard-composer-delivery.js`, and `261210-feat-electron-ctrl-r-card-routing` (`ready/`) only cites `dashboard-composer-exec.js:1077` as read-only background context (`isCtrlR` in `bangHistKey` is at `L1206` on HEAD) without modifying it. All 4 files split verbatim into `9` LF-only `<= 30,720 B` fragments with **zero `allowlist.tsv` edits** (all 10 allowlisted sites stay in their exact original filenames) and **zero `preview_region_asset.go` edits**:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js` (`56,079 B`, `1,095` lines, LF-only, `pages.go:109`; `allowlist.tsv:67` `raf` `outboxAcked` at `L899..953`, `L929,L931`).
   - Verified verbatim seam: **`L468/L469`** (`}` of `function sendMessageNow` / `// --- outbox ---`) placing the new sibling **before** the original file: `dashboard-composer-send.js` (`L1..468`, `28,480 B`) + `dashboard-composer-delivery.js` (`L469..1095`, `27,599 B`) = `56,079 B`.
   - **CRITICAL `preview_region_asset.go:66` & `allowlist.tsv:67` INVARIANTS:** `readWithCaptureSerializationFor` (`preview_region_asset.go:63-79`, tested at `preview_region_asset_test.go:141`) prepends `(function(){\n<capture-serialization.mjs>\n})();\n` (which assigns `window.WsCaptureSerialization = codec`) directly before `"dashboard-composer-delivery.js"`. Because `dashboard-composer-send.js` ends cleanly at a top-level FunctionDeclaration `}` (`L468`) and ALL 7 `window.WsCaptureSerialization` references (`L37,L38` in `returnedCaptureSlots`, `L97,L103` in `composerWindowSendError`, `L115,L136,L137` in `boundedCapture`) execute only inside function calls after bundle load finishes, keeping `"dashboard-composer-delivery.js"` on Part 2 (`L469..1095`) preserves **both** `preview_region_asset.go:66` / `preview_region_asset_test.go:141` (0 edits) **and** `allowlist.tsv:67` (`outboxAcked`, 0 edits)!
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-exec.js` (`56,250 B`, `1,300` lines, LF-only, `pages.go:112`; 0 `allowlist.tsv` rows).
   - Verified verbatim seam: **`L640/L641`** (`}` of `histFetchJobs` / `// --- the owner exec model ---`): `dashboard-composer-exec.js` (`L1..640`, `29,641 B`) + `dashboard-composer-exec-model.js` (`L641..1300`, `26,609 B`) = `56,250 B`.
   - **LoAF Phase 4 guards:** Both halves parse cleanly under standalone `new vm.Script(...)`, so `testdata/loaf-phase4-assets.test.cjs:7,10` adds `'dashboard-composer-exec-model.js'` and removes `'dashboard-composer-exec.js'` from `grandfathered`; `testdata/loaf-phase4-attribution.test.cjs:37` (match 0 `inputJank` at `L194` in Part 1, match 1 `jank` at `L1297` in Part 2) switches to `readAssetSource('wsdashboard', 'dashboard-composer-exec.js')` (or reads each half explicitly).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js` (`43,933 B`, `845` lines, LF-only, `pages.go:108`; 6 `allowlist.tsv` rows spanning `L57` through `L599`: `:241` `endRect` `L57`, `:243` `selectionMentions` `L65`, `:244` `selectionMentions.copySelected2` `L77`, `:242` `placeMention` `L370`, `:70` `raf` `(top)` `L583`, `:193` `scroll-listener` `(top)` `L599`).
   - Verified **3-way verbatim seam** (`L55/L56` and `L601/L602`, over a 2-way `L407/L408` cut which would force relocating `allowlist.tsv:70,:193` because `L1..600 = 30,986 B > 30,720 B`):
     - `dashboard-composer-selections-scope.js` (`L1..55`, `2,922 B`, through `itemIdAt` `}` `L55`, 0 allowlist rows)
     - `dashboard-composer-selections.js` (`L56..601`, `28,068 B`, from `// endRect` `L56` through `if (cchips) { ... }` closing `}` `L601`, keeping ALL 6 `allowlist.tsv` rows `:70,:193,:241-244` untouched!)
     - `dashboard-composer-selections-frames.js` (`L602..845`, `12,943 B`, from `// Sandboxed frames` `L602`, 0 allowlist rows)
     - Sum: `2,922 + 28,068 + 12,943 = 43,933 B` (exact byte parity).
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js` (`46,360 B`, `958` lines, LF-only, `pages.go:117`; 3 `allowlist.tsv` rows all in `L321..389`: `:141` `read-phase-unresolved` `agMeasure`, `:153` `read-phase-write` `agApplyCompact`, `:154` `read-phase-write` `agMeasure`).
   - Verified verbatim seam: **`L451/L452`** (`}` of `agPanelState` / `function agCopy(btn)`): `dashboard-composer-status.js` (`L1..451`, `23,297 B`, keeping all 3 allowlist rows `:141,:153,:154`) + `dashboard-composer-status-actions.js` (`L452..958`, `23,063 B`) = `46,360 B`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all composer delivery/outbox, `!` exec, selections, and status behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split the 4 files verbatim into `9` adjacent LF-only fragments (`2 + 2 + 3 + 2`, each strictly `<= 30,720 B`), registered immediately adjacent in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs`, with **zero `allowlist.tsv` edits** and **zero `preview_region_asset.go` edits**.
- **`(7143)` (auto-confirmed technical) Concrete zero-allowlist-edit verbatim seams (`9` output files), `preview_region_asset.go:66` preservation, LoAF Phase 4 cleanup, and exhaustive 20-reader migration:**
  - **`dashboard-composer-delivery.js` (`56,079 B`) -> `dashboard-composer-send.js` (`L1..468`, `28,480 B`) + `dashboard-composer-delivery.js` (`L469..1095`, `27,599 B`):** Placing `dashboard-composer-send.js` BEFORE `dashboard-composer-delivery.js` preserves `allowlist.tsv:67` (`outboxAcked` `L899..953`) with zero allowlist churn AND keeps `preview_region_asset.go:66` / `preview_region_asset_test.go:141` completely untouched (all 7 `window.WsCaptureSerialization` references in `L1..468` live inside deferred function bodies and `L468` ends a FunctionDeclaration cleanly before the injected `(function(){...})();\n` block).
  - **`dashboard-composer-exec.js` (`56,250 B`) -> `dashboard-composer-exec.js` (`L1..640`, `29,641 B`) + `dashboard-composer-exec-model.js` (`L641..1300`, `26,609 B`):** Both halves parse cleanly under standalone `new vm.Script(...)`; add `'dashboard-composer-exec-model.js'` to `testdata/loaf-phase4-assets.test.cjs:7`, remove `'dashboard-composer-exec.js'` from `grandfathered` at `:10`, and update `testdata/loaf-phase4-attribution.test.cjs:37` to read assembled `dashboard-composer-exec.js` via `readAssetSource`.
  - **`dashboard-composer-selections.js` (`43,933 B`) -> 3-way verbatim split (`L55/L56`, `L601/L602`):** `dashboard-composer-selections-scope.js` (`L1..55`, `2,922 B`) + `dashboard-composer-selections.js` (`L56..601`, `28,068 B`) + `dashboard-composer-selections-frames.js` (`L602..845`, `12,943 B`) — over a 2-way `L407/L408` split (which cannot keep `L57..599` within `30,720 B` since `L1..600 = 30,986 B` and would force editing `allowlist.tsv:70,:193`). Keeps all 6 `allowlist.tsv` rows (`:70,:193,:241-244`) untouched.
  - **`dashboard-composer-status.js` (`46,360 B`) -> `dashboard-composer-status.js` (`L1..451`, `23,297 B`) + `dashboard-composer-status-actions.js` (`L452..958`, `23,063 B`):** Keeps all 3 `allowlist.tsv` rows (`:141,:153,:154`) untouched.
  - **Exhaustive reader migration:** Register all 4 logical keys in `testdata/asset-source.cjs:39` (transparently covering 8 existing `readAssetSource` callers) and migrate all 20 raw-read test/harness files listed in `## Affected Files` (`2` frontend TS + `18` Node/browser/LoAF files).
- **Unblocked status of `dashboard-composer-delivery.js`:** `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract` is already merged (`f28decc21e`) and `.done/` (`226a04a92c`), lifting its prior `261127:76` deferral cleanly.
- **Serialized on `pages.go` axis:** Blocked by `261224-refactor-split-dashboard-board-core-wave2`.
- **Rejected:** 2-way splits of `delivery` (Part 1 original) or `selections` (`L407/L408`) that force `allowlist.tsv` edits; breaking `preview_region_asset.go:66` interception; editing `allowlist.tsv`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): verbatim `""`-concatenated byte parity verified via `cmp` against pre-split originals for all 4 files (including 3-part concatenation for `selections`).
- Every resulting `.js` file (all 9 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Preserve `preview_region_asset.go:66` & `preview_region_asset_test.go:141` contract for `dashboard-composer-delivery.js` with zero edits to either file.
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (all 10 rows `:67,:70,:141,:153-154,:193,:241-244` remain in their exact original filenames; verify `go test ./internal/frontendcontract`).
- New filenames (`dashboard-composer-send.js`, `dashboard-composer-exec-model.js`, `dashboard-composer-selections-scope.js`, `dashboard-composer-selections-frames.js`, `dashboard-composer-status-actions.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`); verify `TestCommonCodeHasNoHarnessNameBranch` with zero `harness_name_scan_test.go` edits.
- Do not modify `.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, `preview_region_asset.go`, or `preview_region_asset_test.go`.
- Cited line numbers reflect baseline `55acc5889b`; rebase onto `develop` after `261224-refactor-split-dashboard-board-core-wave2` lands and locate insertion points in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` by filename/symbol.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-send.js` (add) + `dashboard-composer-delivery.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-exec.js` (modify) + `dashboard-composer-exec-model.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections-scope.js` (add) + `dashboard-composer-selections.js` (modify) + `dashboard-composer-selections-frames.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-status.js` (modify) + `dashboard-composer-status-actions.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles` at `:108,:109,:112,:117`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` order at `:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:39` `fragments` map for all 4 logical names)
- Direct raw TypeScript test readers (2 files -> `createRequire(import.meta.url)` to `testdata/asset-source.cjs`):
  - `agents-plugin-tool/frontend/src/computer-use.test.ts` (`:200` `delivery`)
  - `agents-plugin-tool/frontend/src/lib/session-controls-pre-router.test.ts` (`:482` `delivery`)
- Direct raw Node/browser/LoAF test readers (18 files -> `readAssetSource('wsdashboard', ...)` or list update):
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice.test.js` (`:11,:778` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-composer-send-entry.test.js` (`:8` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-companion-rig-studio-composer.test.js` (`:6` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-compact-agent-state.test.js` (`:52` `status`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-reuse.test.js` (`:71` `exec`)
  - `agents-plugin-tool/internal/wsdashboard/exec-hud-strip.test.js` (`:19` `exec`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-shared-inputs.test.js` (`:290,:449` `selections`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/steer-outbox.test.cjs` (`:10` `delivery` & `status` — switch raw `read()` to `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/convo-steer-all.test.cjs` (`:10,:19,:186` `status` & `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/draft-swap.test.cjs` (`:19` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/draft-merge.test.cjs` (`:18` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-only.test.cjs` (`:16` `delivery`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-snap-deck-0512.browser.cjs` (`:241` `status`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/selection-capture.browser.cjs` (`:6` `selections`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-bang.test.cjs` (`:110,:833` `exec`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/textfiles-harness.cjs` (`:9-12,:515,:519` — route `delivery` & `exec` through `readAssetSource`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (`:7,:10` — add `'dashboard-composer-exec-model.js'`, drop `'dashboard-composer-exec.js'` from `grandfathered`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-attribution.test.cjs` (`:37,:41` — read `dashboard-composer-exec.js` via `readAssetSource`)
- Verified unchanged (no edits required): `preview_region_asset.go`, `preview_region_asset_test.go`, `jank_sourcemap_test.go`, `allowlist.tsv`, `harness_name_scan_test.go`, plus 8 existing `readAssetSource` callers (`frontend-voice-input-badge.test.js:390,493,518,638,757`, `testdata/composer-usercmd-v2.test.cjs:384`, `testdata/textrefs.test.cjs:438`, `testdata/composer-outbox-resilience.test.cjs:6`, `testdata/wbupdate-virtualstore-perf.test.cjs:15,1330`, `testdata/session-switch-stale-hud.test.cjs:20`, `testdata/session-commands.test.cjs:12`, `testdata/board-free-canvas-harness.cjs:17`).

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract` (2026-12-24, Result): "Merged (`f28decc21e`) and closed `.done/` (`226a04a92c`) after 5/5 Windows acceptance, unblocking `dashboard-composer-delivery.js`." — bearing: supports
- `453ea93396ef` (2026-12-23, commit): "Removed harness-only `typeof` fallbacks from `outboxPump()` so production code relies directly on sibling fragments (`preRouterEligible`)." — bearing: constrains
- `56f11ef1b8f1` (2026-12-12, commit): "`preview_region_asset.go:66` injects `window.WsCaptureSerialization` ahead of `dashboard-composer-delivery.js` for bounded window capture capsules." — bearing: constrains
- `1eca686f2c02` (2026-12-24, commit): "All Wave 2 verbatim fragments `<= 30,720 B`, LF-only, byte-identical concatenation, zero `allowlist.tsv` or `harness_name_scan_test.go` edits." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 composer core fragments split into 9 files plus pages.go, asset_source_test.go, testdata/asset-source.cjs, 2 frontend TS tests, and 18 direct Node/browser/LoAF test files |
| scope.surface | internal | Verbatim no-separator fragments inside dashboardScriptFiles; assembled dashboard.js bytes and composer delivery, exec, selection, and status contracts remain byte-identical |
| scope.new_public_symbol | no | Zero new public or global symbols; verbatim split of existing outer-IIFE fragments |
| scope.new_type_contract | no | Zero HTTP, MCP, store, pre-router, capture-serialization, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, testdata/asset-source.cjs, 2 frontend TS tests, and 18 direct Node/browser/LoAF test files |
| complexity.reuse_points | confirmed | Reuses established dashboardScriptFiles verbatim fragment split pattern (1eca686f2c02), pages.go#L29 assets/dashboard-*.js glob, and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | Touches pages.go dashboardScriptFiles order around preview_region_asset.go:66 capture-serialization injection, asset_source_test.go, testdata/asset-source.cjs, and 20 direct test readers |
| risk.correctness | moderate | Preserving preview_region_asset.go:66 injection safety ahead of dashboard-composer-delivery.js Part 2, 3-way verbatim concatenation of selections, and LoAF Phase 4 attribution/parse checks |
| risk.fit | low | Follows settled Wave 2 dashboardScriptFiles verbatim fragment split pattern serialized behind 261224-refactor-split-dashboard-board-core-wave2 |
| risk.test | moderate | 20 direct raw test/harness readers (18 Node/browser/LoAF + 2 frontend TS) plus 8 indirect readAssetSource callers |
| risk.security_or_contract | moderate | Retains all 10 allowlist.tsv rows (:67,:70,:141,:153-154,:193,:241-244) in original filenames with zero allowlist edits, preserves preview_region_asset.go:66 untouched, compact sourcemap <= 500,000 B (jank_sourcemap_test.go:326), and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split the 4 Dashboard Composer Core JS fragments into <= 30 KiB files

Before editing any file (after rebasing onto `261224-refactor-split-dashboard-board-core-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for `cmp` parity and untouched-file checks.

1. **Split all 4 JS files verbatim into `9` adjacent LF-only `<= 30,720 B` fragments per `(7143)`:**
   - `dashboard-composer-send.js` (`L1..468`, `28,480 B`, through `}` of `sendMessageNow`) + `dashboard-composer-delivery.js` (`L469..1095`, `27,599 B`, from `// --- outbox ---` `L469`, keeping `allowlist.tsv:67` and `preview_region_asset.go:66` untouched).
   - `dashboard-composer-exec.js` (`L1..640`, `29,641 B`) + `dashboard-composer-exec-model.js` (`L641..1300`, `26,609 B`, from `// --- the owner exec model ---` `L641`).
   - `dashboard-composer-selections-scope.js` (`L1..55`, `2,922 B`) + `dashboard-composer-selections.js` (`L56..601`, `28,068 B`, keeping all 6 `allowlist.tsv` rows `:70,:193,:241-244`) + `dashboard-composer-selections-frames.js` (`L602..845`, `12,943 B`).
   - `dashboard-composer-status.js` (`L1..451`, `23,297 B`, keeping all 3 `allowlist.tsv` rows `:141,:153-154`) + `dashboard-composer-status-actions.js` (`L452..958`, `23,063 B`, from `function agCopy` `L452`).
2. **Register new fragments in Go (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert each sibling at its exact adjacent position in `dashboardScriptFiles` (`dashboard-composer-selections-scope.js` BEFORE and `dashboard-composer-selections-frames.js` AFTER `dashboard-composer-selections.js`; `dashboard-composer-send.js` BEFORE `dashboard-composer-delivery.js`; `dashboard-composer-exec-model.js` AFTER `dashboard-composer-exec.js`; `dashboard-composer-status-actions.js` AFTER `dashboard-composer-status.js`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror all 5 insertions in `TestDashboardAssetSourceAssembly` (`:46`).
3. **Register in `testdata/asset-source.cjs:39` & migrate all 20 direct Node/TS/LoAF readers:**
   - Add all 4 ordered entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-composer-delivery.js": ["dashboard-composer-send.js", "dashboard-composer-delivery.js"]`
     - `"dashboard-composer-exec.js": ["dashboard-composer-exec.js", "dashboard-composer-exec-model.js"]`
     - `"dashboard-composer-selections.js": ["dashboard-composer-selections-scope.js", "dashboard-composer-selections.js", "dashboard-composer-selections-frames.js"]`
     - `"dashboard-composer-status.js": ["dashboard-composer-status.js", "dashboard-composer-status-actions.js"]`
   - Migrate the 2 frontend TS tests (`frontend/src/computer-use.test.ts:200`, `frontend/src/lib/session-controls-pre-router.test.ts:482`) via `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", "dashboard-composer-delivery.js")`.
   - Migrate all 18 direct Node/browser/LoAF readers listed in `## Affected Files` (`frontend-voice.test.js`, `frontend-composer-send-entry.test.js`, `frontend-companion-rig-studio-composer.test.js`, `frontend-compact-agent-state.test.js`, `exec-hud-{reuse,strip}.test.js`, `frontend-voice-shared-inputs.test.js`, `testdata/{steer-outbox,convo-steer-all,draft-swap,draft-merge,whiteboard-only,composer-bang,textfiles-harness,loaf-phase4-assets,loaf-phase4-attribution}.*`, `testdata/{board-snap-deck-0512,selection-capture}.browser.cjs`).

### Result (6ba046300d) - 2026-12-24

- **Landed:** the 4 composer core fragments were split verbatim at base `806e952fb9` into 9 LF-only files, each `<= 30,720 B`:
  - delivery: `send` 28,480 B + `delivery` 27,599 B
  - exec: `exec` 29,641 B + `exec-model` 26,609 B
  - selections: `selections-scope` 2,922 B + `selections` 28,068 B + `selections-frames` 12,943 B
  - status: `status` 26,539 B + `status-actions` 23,515 B
- **Registrations:** the new files are listed adjacently in `pages.go` `dashboardScriptFiles` and `asset_source_test.go`, and 4 logical keys were added to `testdata/asset-source.cjs`.
- **Status seam:** the split uses the `L527/L528` seam found at HEAD, not this ticket's `L451/L452`. Commit `1ef77e4405` grew `dashboard-composer-status.js` to 1,044 lines / 50,054 B before this work started.
- **Readers:** all 20 listed raw readers were migrated to `readAssetSource`. Two extensionless readers missing from `## Affected Files` were also migrated:
  - `testdata/session-swap-cancel-fallback.test.cjs` reads `hasWindowCapture`, now in `send.js`, and `interruptTurn`, now in `status-actions.js`.
  - `testdata/auxiliary-deferral.test.cjs` reads `dashboard-composer-exec`.
- **Imports:** unused `fs`/`path` imports were removed from `frontend-composer-send-entry.test.js` and `frontend-companion-rig-studio-composer.test.js`.
- **Verification:**
  - `cmp` parity is exact for all 4 concatenations against `806e952fb9`.
  - The guard diff over `.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go` and `preview_region_asset{,_test}.go` is empty.
  - Focused Go tests passed: `TestDashboardAssetSource`, `TestAssembleDashboardScriptsUTF16SourceMap`, `TestScriptLineStartMetadata` and `TestReadWithCaptureSerialization`.
  - `./internal/frontendcontract`, `TestCommonCodeHasNoHarnessNameBranch`, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed.
  - Full `go test -timeout 40m ./internal/wsdashboard` passed in 970s (4263 PASS, 8 SKIP). The default 600s timeout is too short for this package on the Home Mac.
  - `node --test` over 26 files: 358 pass, 0 fail, 19 skip. Frontend TS: 21/21.
  - Browser tests `TestSelectionCaptureBrowser`, `TestComposerExecBrowser`, `TestComposerExecHistoryBoundaryBrowser` and `TestComposerExecHistoryFallbackBrowser` passed.
  - `TestBoardSnapDeck0512Browser` (`desktopShell is not defined`), `TestComposerExecJobsRetryBrowser` and `TestComposerExecSharedModelHistoryBrowser` (`TimeoutError`) fail the same way on base `806e952fb9`, so they predate this change.
- **Review:** the lead chose `lite`. `code-review-lite` and `code-review-performance:medium` were both clean over `806e952fb9..6ba046300d`, with no escalation.

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, syntax, and untouched-file guards** against `PRE_SPLIT_SHA`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 9 `.js` files.
   - Verify exact byte parity (`cmp`) of concatenated fragments (`2` parts for `delivery`, `exec`, `status`; `3` parts for `selections`) vs `git show "$PRE_SPLIT_SHA":<original>`, and syntax check on assembled `dashboard.js` bundle (`testdata/loaf-phase4-assets.test.cjs` verifies standalone parse of `dashboard-composer-exec.js` + `dashboard-composer-exec-model.js` AND full assembled `dashboard.js`).
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/preview_region_asset.go agents-plugin-tool/internal/wsdashboard/preview_region_asset_test.go`.
2. **Go suites** (`ws/exec.locked` for full/multi-package runs per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSource|TestAssembleDashboardScriptsUTF16SourceMap|TestScriptLineStartMetadata|TestReadWithCaptureSerialization' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node, TypeScript & opt-in browser suites:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-voice.test.js frontend-voice-input-badge.test.js frontend-voice-shared-inputs.test.js frontend-composer-send-entry.test.js frontend-companion-rig-studio-composer.test.js frontend-compact-agent-state.test.js exec-hud-reuse.test.js exec-hud-strip.test.js testdata/steer-outbox.test.cjs testdata/convo-steer-all.test.cjs testdata/draft-swap.test.cjs testdata/draft-merge.test.cjs testdata/whiteboard-only.test.cjs testdata/textfiles.test.cjs testdata/textrefs.test.cjs testdata/composer-usercmd-v2.test.cjs testdata/composer-outbox-resilience.test.cjs testdata/session-switch-stale-hud.test.cjs testdata/session-commands.test.cjs testdata/wbupdate-virtualstore-perf.test.cjs testdata/loaf-phase4-assets.test.cjs testdata/loaf-phase4-attribution.test.cjs)`
   - Frontend TS tests (`agents-plugin-tool/frontend/package.json:8`): `(cd agents-plugin-tool/frontend && node --test src/computer-use.test.ts src/lib/session-controls-pre-router.test.ts)`
   - Opt-in Playwright browser tests (`testdata/board-snap-deck-0512.browser.cjs`, `testdata/selection-capture.browser.cjs`, `testdata/composer-bang.test.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit opt-in omission.


## Resolution (2026-12-24)

9 verbatim <=30 KiB fragments landed (6ba046300d); lite review clean
