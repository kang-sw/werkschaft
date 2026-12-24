---
title: "Dashboard Conv·Drafts·Stream·Motion 자산 모듈 4종 분할 리팩터링"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261224-refactor-split-dashboard-audit-and-jank-assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 56f73b85010ec742
sage-review-completeness-reviewed: 56f73b85010ec742
completed: 2026-12-24
---

# Split Oversized Dashboard Conversation, Drafts, Stream, and Motion Assets

## Background

Four classic-JS dashboard fragments in `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's 40 KiB soft / 80 KiB hard byte size limits (`agents-plugin-tool/internal/mcp/git_merge_size.go`) and bundle distinct subsystems (6,848 lines / 367,061 bytes total):

- `dashboard-drafts.js`: 2,115 lines / 129,690 B (`pages.go:177`) — includes `commitDraft()` at L973–1654 (44,052 B single function)
- `dashboard-conversation.js`: 1,593 lines / 84,321 B (`pages.go:76`)
- `dashboard-stream.js`: 1,587 lines / 81,035 B (`pages.go:132`)
- `dashboard-conv-motion.js`: 1,553 lines / 72,015 B (`pages.go:85`)

All four assemble inside the `dashboard.js` IIFE via `dashboardScriptFiles` (`pages.go:41-204`, joined with `""`; `//go:embed` at `pages.go:29` already includes `assets/dashboard-*.js`). This ticket is Wave 1 Batch 2A serial slot 4 (after `261224-refactor-split-dashboard-audit-and-jank-assets`).

## Decisions

- **Decompose all 4 files into 16 cohesive classic-JS fragments (`(6927)=a`, `(6928)=a`, 2026-12-24 04:30 KST):** Split along existing logical sections inside the shared `dashboard.js` IIFE using `""` concatenation so every resulting file is strictly `< 35,840 B` (35 KiB) with zero new IIFE wrappers.
  - Rejected: Adding `.gitattributes` `ws-size-guard-bytes` overrides, ignoring size-guard warnings, or raw mid-function slicing of `commitDraft()`.
- **Extract `commitDraft()` internal closures into cohesive helpers:** `dashboard-drafts.js` `commitDraft()` (L973–1654) is 44,052 B as a single function. Extract its internal closures (`mergeImages` L1032, `settleTombstones` L1089, `mirrorRegular` L1101, `prepareStore` L1107 — keeping its nested `include` L1243 and `finishCaptureMerge` L1287 inside `prepareStore` — `finishDeliveryMoves` L1348, `finishStore` L1364, `updateRecord` L1433) into cohesive helper functions inside the shared `dashboard.js` IIFE scope (passing an explicit per-commit state object rather than slicing mid-function) so every resulting file contains complete declarations and stays strictly `< 35,840 B`.
- **Behavior-preserving internal refactor (`T0 transparent`):** Zero runtime DOM, CSS, i18n, IndexedDB, wire, store, API, or manifest changes. `dashboard-conversation.js`, `dashboard-stream.js`, and `dashboard-conv-motion.js` split verbatim (byte-for-byte identical when concatenated); `dashboard-drafts.js` preserves exact IndexedDB/lock/delivery/recovery semantics under all draft, selection, and reload tests.
- **Zero `allowlist.tsv` edits:** Keep `bindActiveListeners` (`dashboard-conv-motion.js` L248, `allowlist.tsv:195` `scroll-listener` `WsConvMotion.createEngine.bindActiveListeners`) in `dashboard-conv-motion.js` (Part 1). `dashboard-drafts.js`, `dashboard-conversation.js`, and `dashboard-stream.js` have zero `allowlist.tsv` rows.
- **`conv_date_separator_asset_test.go` & `internal/wsi18n/daemon_reload_test.go` handling:**
  - `conv_date_separator_asset_test.go:75-80,109,117-119` reads `"dashboard-conversation.js"` directly and asserts `bytes.Contains(..., []byte("var WsDateSep ="))` (moves to Part 3 `dashboard-conversation-dates.js`). Keep Part 1 as `dashboard-conversation.js` (matching the other splits and preserving `selection_composer_test.go:281`, `frontend-scroll.test.js:51`, `panel-freeze.test.cjs:526`, and `session-swap-layout.test.cjs:212,214`) and update `conv_date_separator_asset_test.go:75-80,109,117-119` to assert against `"dashboard-conversation-dates.js"`. (Line 54 already checks unbuilt assembled `dashboard.js`.)
  - `internal/wsi18n/daemon_reload_test.go:16` (`TestDaemonReloadToastKeyParity`, default build) reads `../wsdashboard/assets/dashboard-stream.js` directly for `"js.toast.daemon_reloaded"`, `"js.toast.daemon_reloaded_version"`, and `"js.web.reload"` (all in `daemonReloadToast` L775, plus second `js.web.reload` site at L963, all inside Part 3 `dashboard-stream-reload.js`). Update it to read `dashboard-stream-reload.js`.
- **Leading doc comments stay attached:** Baseline line ranges include leading docblocks (`dashboard-conversation.js` L391 for `callSummary`; `dashboard-stream.js` L429–431 for `TREE_SLOT` and L774 `lastBootId` with `daemonReloadToast`; `dashboard-conv-motion.js` L1129–1133 for `parseSpawnArgs`).

## Constraints

- Every resulting fragment under `agents-plugin-tool/internal/wsdashboard/assets/` must be strictly `< 35,840 B` (35 KiB). Watch `dashboard-drafts-store.js` (baseline 31,877 B, ~3.9 KiB headroom).
- Do not edit `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`.
- Do not add `.gitattributes` overrides for these files or their split fragments.
- Maintain exact load order in `agents-plugin-tool/internal/wsdashboard/pages.go:76,85,132,177` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:46`.
- Keep `"  // --- per-session drafts -"` as the opening prefix of `dashboard-drafts.js` Part 1 (`selection_composer_test.go:552`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)

## Prior Art

- Ordered `dashboardScriptFiles` fragment assembly in `agents-plugin-tool/internal/wsdashboard/pages.go` and `asset_source_test.go:46`.
- Transparent multi-fragment lookup via `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:34` `fragments` map.

## Prior Decisions

- 33911218b375 (2026-12-23, commit): "Implements §3 frontend diagnostics hook and §4 frontend pre-router runtime failure toasts and i18n; T0 transparent: RouterSnapshot.runtime_failure is optional." — bearing: constrains
- 261222-feat-pre-router-observability-and-gate-cleanup (2026-12-23, Result): "Voice messages and structured board replies pass HTTP, classifier and inbox staging with the original fields and exactly one delivery on fallback." — bearing: constrains
- e7df923c62f6 (2026-12-17, commit): "A freed slot can leave earlier instructions and board answers in the draft. Persist just the first deferred ID alongside the draft because applied receipts retire after saving." — bearing: constrains
- 24b51f9f39bb (2026-12-17, commit): "The approved UI keeps Q&A outside the transcript. Keyed slots preserve send order and manual disclosure across out-of-order answers. Prefill through the existing editor protects drafts." — bearing: constrains
- c5562529c5dc (2026-12-02, commit): "Keep client compatibility T0: canonical event baselines and per-event attention/companion observation remain synchronous; only DOM applies coalesce. No server or payload edits." — bearing: constrains
- a10f9dfc9582 (2026-12-01, commit): "Implemented Phase 2 of 261201-feat-composer-large-text-attachment: TypeScript pure parser/name-cleaner/budget-planner module (frontend/src/textfile.ts), dedicated classic fragment." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-{drafts,conversation,stream,conv-motion}.js (16 fragments), pages.go, asset_source_test.go, testdata/asset-source.cjs, 5 updated Go tests, and 40 itemized JS/TS/CJS reader entries (35 direct updates + 5 transparent readAssetSource callers) |
| scope.surface | cross-module | Spans internal/wsdashboard/, internal/wsi18n/daemon_reload_test.go, and frontend/src/{lib,ext-chat,board-json,router-stack}*.test.ts while preserving runtime dashboard.js IIFE surfaces |
| scope.new_public_symbol | no | Preserves all existing window/global symbols; extracted commitDraft() helpers stay private inside shared dashboard.js IIFE |
| scope.new_type_contract | no | Behavior-preserving internal refactor; no wire, IndexedDB, store, manifest, or type contract changes (T0 transparent) |
| scope.test_surface | existing | Updates 5 existing Go tests (wsdashboard + wsi18n) and 35 direct JS/TS/CJS test/harness readers (plus 5 transparent readAssetSource callers and 1 preserved Go test) listed in Phase 1 |
| complexity.reuse_points | confirmed | pages.go#L41-L204 (dashboardScriptFiles), asset_source_test.go#L46, testdata/asset-source.cjs#L34 (fragments map) |
| complexity.side_effect_risk | high | Refactors commitDraft() (dashboard-drafts.js#L973-L1654, 44,052 B) with 30+ shared mutable locals and 17 module-scope draft state mutations into extracted helpers with explicit state plumbing, plus updates 40 direct test/harness readers (5 Go + 35 JS/TS/CJS) across 3 modules |
| risk.correctness | high | Extracting commitDraft() internal closures (incl. mergeImages images swap/restore and prepareStore nested include/finishCaptureMerge) risks subtle IndexedDB/lock/delivery/recovery regressions if shared local aliasing drifts |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; follows established dashboardScriptFiles and asset-source.cjs fragments patterns |
| risk.test | moderate | Existing Go, Vitest/TS, Node, and browser suites cover drafts/conv/stream/motion (incl. session-swap-cancel-fallback.test.cjs); suites are not executed during ticket preparation |
| risk.security_or_contract | moderate | Must preserve allowlist.tsv#L195 (bindActiveListeners in dashboard-conv-motion.js), "  // --- per-session drafts -" prefix (selection_composer_test.go#L552), wsi18n reload-toast parity, and byte-identical concatenation for conversation/stream/motion |

## Phases

### Phase 1: Split `dashboard-drafts.js`, `dashboard-conversation.js`, `dashboard-stream.js`, and `dashboard-conv-motion.js` Into 16 Cohesive Fragments

Extract `commitDraft()`'s internal helpers so `dashboard-drafts.js` splits cleanly into 5 files with complete declarations, split the other 3 files verbatim, and update `asset_source_test.go` plus all Go and JS/TS/CJS direct readers.

#### Verified Split Plan (Baseline Cohesion & Byte Evidence on `532b975912a7`)

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-drafts.js` (2,115 L / 129,690 B; `pages.go:177`) — **5-way split**:
   - `dashboard-drafts.js` (Part 1, `L1–440`, **26,228 B** / 25.61 KiB): starts with `"  // --- per-session drafts -"` (`selection_composer_test.go:552`), draft digest/keys + capture DB/proof/index/versioning/snapshot.
   - `dashboard-drafts-store.js` (Part 2, `L441–972`, **31,877 B** / 31.13 KiB): `captureClearEntry` L441..`captureShowHeld`, draft DB/tx/image/read/save (`readDraft` L912..`saveDraft`).
   - `dashboard-drafts-commit-prep.js` (Part 3, baseline `L973–1347`, **25,961 B** / 25.35 KiB): extracted cohesive helper functions from `commitDraft()` (`mergeImages` L1032, `settleTombstones` L1089, `mirrorRegular` L1101, `prepareStore` L1107 with its nested `include` L1243 and `finishCaptureMerge` L1287) taking an explicit per-commit state object in shared `dashboard.js` IIFE scope (no raw mid-function cut).
   - `dashboard-drafts-commit.js` (Part 4, baseline `L1348–1654`, **18,091 B** / 17.67 KiB): extracted `finishDeliveryMoves` L1348, `finishStore` L1364, `updateRecord` L1433, plus the `commitDraft()` orchestrator.
   - `dashboard-drafts-recovery.js` (Part 5, `L1655–2115`, **27,533 B** / 26.89 KiB): `verifyRecoveryClaim` L1655, `restoreDraftMarkers` L1681, `boardDraft` L1900, `restoreDraft` L1915, `window.wsPrepareSessionLeave` L2081, `window.wsCanCacheSession` L2106.
   - *Note:* Verify final `wc -c` of Parts 3 and 4 after adding helper signatures and state object plumbing remains strictly `< 35,840 B` each.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js` (1,593 L / 84,321 B; `pages.go:76`) — **4-way split**:
   - `dashboard-conversation.js` (Part 1, `L1–390`, **18,267 B** / 17.84 KiB): `entriesBox` L7, `entryKeys` L9, `firstEntryEl` L104..`underFloor` L390.
   - `dashboard-conversation-merge.js` (Part 2, `L391–712`, **17,446 B** / 17.04 KiB): L391 docblock + `callSummary` L392, live call stash/graft/patch, `mergeEntries` L646..`gappedKey`.
   - `dashboard-conversation-dates.js` (Part 3, `L713–1185`, **24,940 B** / 24.36 KiB): `// --- row-owned quiet date separators` L713, `var WsDateSep =` L723, residency spacers/protection/cursor helpers.
   - `dashboard-conversation-residency.js` (Part 4, `L1186–1593`, **23,668 B** / 23.11 KiB): `convoResidencyRead` L1186..`mergeEntriesRegion` L1524..EOF.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js` (1,587 L / 81,035 B; `pages.go:132`) — **4-way split**:
   - `dashboard-stream.js` (Part 1, `L1–428`, **20,099 B** / 19.63 KiB): consent banner, `tlPerms` L159, banners, `routerStack =` L291, `routerOpenSettings` L306, `routerWarn` L323, `openStream` L366, `window.WsOpenStream` L428.
   - `dashboard-stream-patches.js` (Part 2, `L429–773`, **18,972 B** / 18.53 KiB): L429–431 docblock + `var TREE_SLOT` L432, keyed tree/panel row patching, disabled-harness badges, region apply queue/flush, `onSessionReset` L772.
   - `dashboard-stream-reload.js` (Part 3, `L774–1113`, **16,190 B** / 15.81 KiB): `var lastBootId` L774, `daemonReloadToast` L775 (`js.toast.daemon_reloaded`, `js.toast.daemon_reloaded_version`, `js.web.reload`), `ASSETS_TRIED` L782, `mainStream` L981..heartbeat listeners L1112.
   - `dashboard-stream-connect.js` (Part 4, `L1114–1587`, **25,774 B** / 25.17 KiB): `connect(withoutBoard)` L1114, `ev.name === "mode"` L1331, `apScan(` L1474/1483, `onAssets` L1532..EOF.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-motion.js` (1,553 L / 72,015 B; `pages.go:85`) — **3-way split**:
   - `dashboard-conv-motion.js` (Part 1, `L1–499`, **23,432 B** / 22.88 KiB): `var WsConvMotion = (function () {` L16, constants, `createEngine` setup, `bindActiveListeners` L248 (`allowlist.tsv:195`), `applyLoop`, `onPortMessage`, `stopAllMotion`, `wake`.
   - `dashboard-conv-motion-engine.js` (Part 2, `L500–1128`, **28,184 B** / 27.52 KiB): `syncEntries` L500, spawn FX, `readGeometry`, `applyGeometry`, `syncActivityDOM`, `observe`, `syncFromDOM`, setters, `destroy`, `createEngine` return.
   - `dashboard-conv-motion-spawns.js` (Part 3, `L1129–1553`, **20,399 B** / 19.92 KiB): L1129–1133 docblock + `parseSpawnArgs` L1135..`scanSpawns`..`singleton`, `})();`, `convMotionInit` L1514, `convMotionSync` L1527, `convMotionRelayout` L1543.

#### Loader and Test Updates

*Note:* Baseline line citations in shared files (`pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`) are anchored on `532b975912a7` and will shift after blocker `261224-refactor-split-dashboard-audit-and-jank-assets` (and earlier Wave 1 slots) land. Execute after `261224-refactor-split-dashboard-audit-and-jank-assets` lands and locate entries by filename/symbol rather than fixed line numbers.

- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles`, baseline L76,85,132,177) and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`"dashboard.js"`, baseline L46): replace the 4 filenames with their ordered fragment lists (16 files total).
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` map, baseline L34): add `"dashboard-drafts.js"`, `"dashboard-conversation.js"`, `"dashboard-stream.js"`, and `"dashboard-conv-motion.js"` entries so `readAssetSource` callers stay transparent.
- **Go test updates (5 updated + 1 preserved):**
  - `agents-plugin-tool/internal/wsdashboard/conv_date_separator_asset_test.go:75-80,109,117-119`: update `"dashboard-conversation.js"` lookups to `"dashboard-conversation-dates.js"` (where `var WsDateSep =` now resides).
  - `agents-plugin-tool/internal/wsi18n/daemon_reload_test.go:16`: update direct `os.ReadFile("../wsdashboard/assets/dashboard-stream.js")` to read `dashboard-stream-reload.js` (where `daemonReloadToast` and the 3 i18n keys now reside).
  - `agents-plugin-tool/internal/wsdashboard/daemon_reload_browser_test.go:36-40` (`//go:build browser`): update `stream` to concatenate `dashboard-stream-reload.js` (for `var lastBootId`..`var mainStream`) + `dashboard-stream-connect.js` (for `function onAssets`..`// A WebSocket handshake`), and update `drafts` to read `dashboard-drafts-recovery.js` (for `window.wsPrepareSessionLeave`..`window.wsCanCacheSession`).
  - `agents-plugin-tool/internal/wsdashboard/entry_rows_browser_test.go:115` (`//go:build browser`): concatenate all 4 `dashboard-conversation*.js` fragments (instead of `mustAsset(t, "dashboard-conversation.js")`).
  - `agents-plugin-tool/internal/wsdashboard/selection_composer_test.go:281,295,551` (`//go:build browser`): L281 (`entriesBox`/`entryKeys`, Part 1) and L295 (`routerStack =`, Part 1) stay valid; L551 (`selectionDraftSource`) must concatenate all 5 `dashboard-drafts*.js` fragments in order (and Part 1 retains `"  // --- per-session drafts -"`).
  - `agents-plugin-tool/internal/wsdashboard/conv_motion_core_asset_test.go:78,112,120`: preserved unchanged because Part 1 retains `dashboard-conv-motion.js` and `var WsConvMotion =`.
- **Direct JS/TS/CJS readers to update (35 entries — concatenate ordered fragments or call `readAssetSource`):**
  - `dashboard-drafts.js` (7): `frontend/src/lib/capture-recovery.test.ts:155`, `wsdashboard/frontend-voice-input-badge.test.js:469,690-694` (L469 `vm.runInContext` must load all 5 fragments; L690-694 `fs.statSync` size guard checks `dashboard-drafts.js <= 136810` per `(4329)` — update to check all 5 fragments `< 40960` each and combined sum `<= 136810`), `testdata/session-swap-cancel-fallback.test.cjs:199` (stem-only `'dashboard-drafts'` via `source` helper at L10 + `vm.runInContext` at L202 — load all 5 fragments or switch to `readAssetSource`), `testdata/draft-swap.test.cjs:13`, `testdata/draft-merge.test.cjs:12`, `testdata/textfiles-harness.cjs:519` (`vm.runInContext` full drafts), `testdata/conv-turn-auto-collapse.test.cjs:18`.
  - `dashboard-conversation.js` (9): `wsdashboard/frontend-scroll.test.js:51`, `testdata/conv-live-call-graft.browser.cjs:14`, `testdata/conv-live-harness.cjs:13`, `testdata/steer-outbox.test.cjs:80`, `testdata/conversation-date-separator.test.cjs:149` (`vm.runInContext` full conv), `testdata/conversation-residency.test.cjs:105` (`vm.runInContext` full conv), `testdata/conversation-continuation.browser.cjs:55`, `testdata/session-swap-layout.test.cjs:212,214` (`firstEntryEl`, Part 1), `testdata/conv-turn-summary.test.cjs:11`.
  - `dashboard-stream.js` (16): `frontend/src/ext-chat/mail-draft-handoff.test.ts:8`, `frontend/src/board-json/board-json.test.ts:420`, `frontend/src/router-stack.test.ts:894,897` (`routerOpenSettings`/`routerWarn`, Part 1), `wsdashboard/frontend-companion-reflex-quip.test.js:232`, `frontend-companion-unread-pop.test.js:204`, `frontend-loaf-phase1.test.js:85,127,128,243,274`, `frontend-workpanel.test.js:68`, `frontend-harness-switch.test.js:9`, `frontend-compact-composer.test.js:841`, `frontend-companion-brain-phase.test.js:943`, `frontend-idle.test.js:374`, `testdata/locks-helpers.test.cjs:13`, `testdata/daemon-guide.test.cjs:52`, `testdata/daemon-guide-intro.test.cjs:254`, `testdata/stream-region-tasks.test.cjs:14,65`, `testdata/notifications.test.cjs:69`.
  - `dashboard-conv-motion.js` (3): `wsdashboard/frontend-wsdo-preview.test.js:8,1546`, `testdata/session-reentry-burst.test.cjs:337`, `testdata/conv-extra-motion.test.cjs:9`.
- **Already transparent via `readAssetSource` (5 entries — verify green after `asset-source.cjs` update; no file edit expected):**
  - `testdata/session-swap-gate.test.cjs:78` (`dashboard-drafts.js`), `testdata/panel-freeze.test.cjs:526` (`dashboard-conversation.js` via `panel-freeze-harness.cjs:3-4`), `wsdashboard/frontend-rail-row-signals.test.js:19` (`dashboard-stream.js` via `:5`), `wsdashboard/frontend-loaf-phase2-contracts-2.cjs:158` (`dashboard-stream.js`), `testdata/agents-island.test.cjs:631` (`dashboard-stream.js`).

#### Out of Scope

- Changing draft IndexedDB schemas, recovery rules, SSE event framing, date-separator math (`conv-date-separator.ts`), motion core (`conv-motion/core.ts`), or editing `allowlist.tsv`.

#### Verification

1. Byte-size, exact-assembly, and `commitDraft()` parity checks (against pre-split `HEAD` after blocker lands):
   - Confirm `wc -c` of all 16 output files under `agents-plugin-tool/internal/wsdashboard/assets/` is strictly `< 35,840`.
   - Confirm verbatim concatenated byte identity for `dashboard-conversation`, `dashboard-stream`, and `dashboard-conv-motion` via `cmp <(git show HEAD:agents-plugin-tool/internal/wsdashboard/assets/<file>) <(cat agents-plugin-tool/internal/wsdashboard/assets/<fragments...>)`.
   - Verify extracted `commitDraft()` paths (`mergeImages` image swap/restore, `prepareStore` with nested `include`/`finishCaptureMerge`, `finishDeliveryMoves`, `finishStore`, `updateRecord`) via `testdata/draft-swap.test.cjs`, `testdata/draft-merge.test.cjs`, `testdata/session-swap-cancel-fallback.test.cjs`, `testdata/session-swap-gate.test.cjs`, `testdata/textfiles.test.cjs`, `testdata/binfiles.test.cjs`, `frontend/src/lib/capture-recovery.test.ts`, `frontend-voice-input-badge.test.js` (steps 3 and 6), plus `TestSelectionComposer*` in the browser lane (step 7).
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestConvDateSeparator|TestConvMotionCore|TestFrameScriptSourceMapSubFiles' ./internal/wsdashboard && go test -count=1 -run 'TestDaemonReloadToastKeyParity' ./internal/wsi18n)`
3. `npm run --prefix agents-plugin-tool/frontend test`
4. `npm run --prefix agents-plugin-tool/frontend test:node` (executes the `test-node-suites.mjs` batch covering all standalone `testdata/*.test.cjs` suites)
5. `npm run --prefix agents-plugin-tool/frontend contract`
6. `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-scroll.test.js frontend-voice-input-badge.test.js frontend-rail-row-signals.test.js frontend-companion-reflex-quip.test.js frontend-companion-unread-pop.test.js frontend-loaf-phase1.test.js frontend-loaf-phase2.test.js frontend-workpanel.test.js frontend-harness-switch.test.js frontend-compact-composer.test.js frontend-companion-brain-phase.test.js frontend-idle.test.js frontend-wsdo-preview.test.js testdata/draft-swap.test.cjs testdata/draft-merge.test.cjs testdata/session-swap-gate.test.cjs testdata/session-swap-cancel-fallback.test.cjs testdata/conv-turn-auto-collapse.test.cjs testdata/conv-live-call-graft.test.cjs testdata/conv-turn-summary.test.cjs testdata/textfiles.test.cjs testdata/binfiles.test.cjs testdata/panel-freeze.test.cjs testdata/session-swap-layout.test.cjs testdata/session-reentry-burst.test.cjs testdata/conv-extra-motion.test.cjs testdata/conversation-date-separator.test.cjs testdata/conversation-residency.test.cjs testdata/steer-outbox.test.cjs testdata/stream-region-tasks.test.cjs testdata/daemon-guide.test.cjs testdata/daemon-guide-intro.test.cjs testdata/locks-helpers.test.cjs testdata/notifications.test.cjs testdata/agents-island.test.cjs)`
7. Optional browser lane when Playwright env is set (if Playwright is unavailable, run `(cd agents-plugin-tool/internal/wsdashboard && for f in testdata/conv-live-call-graft.browser.cjs testdata/conversation-continuation.browser.cjs; do node --check "$f" || exit 1; done)` as a syntax fallback and explicitly report the skipped browser lane in the phase result): `(cd agents-plugin-tool && go test -tags browser -count=1 -run 'TestDaemonReloadToastBrowser|TestDaemonReloadShellBannerAndSkewGuardBrowser|TestEntryRowsBrowser|TestEntryRowsMissingBaselineBrowser|TestSelectionComposer|TestSelectionSourceExtractionCRLFParity|TestConversationResidency|TestConversationScrollBrowser|TestConversationLiveCallGraftBrowser|TestConversationWhiteboardContinuationBrowser' ./internal/wsdashboard)`
8. Confirm `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty and `.gitattributes` is untouched.

### Result (eb75271b4e) - 2026-12-24

- **What landed (`329e1fff6d69..eb75271b4eef`, 4 commits on `impl/develop/poet-mom-perm`):**
  - `5f26ad91f3`: Split `dashboard-drafts.js` into 5 ordered classic-JS fragments inside the shared `dashboard.js` IIFE (`dashboard-drafts.js` 26,228 B, `dashboard-drafts-store.js` 31,877 B, `dashboard-drafts-commit-prep.js` 21,325 B, `dashboard-drafts-commit.js` 23,450 B, `dashboard-drafts-recovery.js` 27,533 B; combined 130,413 B `<= 136,810 B`), extracting `commitDraft()`'s 7 internal closures (`draftCommitMergeImages`, `draftCommitSettleTombstones`, `draftCommitMirrorRegular`, `draftCommitPrepareStore` with nested `include`/`finishCaptureMerge`, `draftCommitFinishDeliveryMoves`, `draftCommitFinishStore`, `draftCommitUpdateRecord`) sharing explicit per-commit state `s`. Updated loader (`pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`), 2 Go tests (`selection_composer_test.go`, `daemon_reload_browser_test.go`), and 7 JS/TS/CJS draft readers (including the `(4329)` per-fragment + combined size guard in `frontend-voice-input-badge.test.js`).
  - `4aed32d8e4`: Verbatim-split `dashboard-conversation.js` (4 fragments: 18,267 B, 17,446 B, 24,940 B, 23,668 B), `dashboard-stream.js` (4 fragments: 20,099 B, 18,972 B, 16,190 B, 25,774 B), and `dashboard-conv-motion.js` (3 fragments: 23,432 B, 28,184 B, 20,399 B) — all 16 fragments LF-only and strictly `< 35,840 B` (max 31,877 B). Updated `pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`, `conv_date_separator_asset_test.go`, `wsi18n/daemon_reload_test.go`, `daemon_reload_browser_test.go`, and `entry_rows_browser_test.go`. Preserved `allowlist.tsv`, `.gitattributes`, `conv_motion_core_asset_test.go`, `"  // --- per-session drafts -"` opening prefix, and leading doc comments.
  - `b0f6c2927e`: Updated 27 of the 28 remaining direct JS/TS/CJS readers to read full ordered fragments (`testdata/session-reentry-burst.test.cjs` already routed through `readAssetSource`).
  - `eb75271b4e`: Routed 2 indirect TypeScript asset helpers discovered by `npm test` (`frontend/src/conversation-sumi.test.ts`, `frontend/src/frontend-recovery/reporter.test.ts`) through `testdata/asset-source.cjs` `readAssetSource`.
- **Verification:**
  - Byte sizes & assembly: all 16 fragments strictly `< 35,840 B`; `cmp` byte-identical to `329e1fff6d69` for `dashboard-conversation`, `dashboard-stream`, and `dashboard-conv-motion`; non-draft assembled `dashboard.js` (4,169,269 B) bit-for-bit identical to base; full assembled `dashboard.js` (4,619,875 chars) parses cleanly in `vm.Script`; `allowlist.tsv`, `.gitattributes`, `conv_motion_core_asset_test.go`, and warm-branch overlap files untouched.
  - `npm run --prefix agents-plugin-tool/frontend verify`: PASS (`typecheck`, `test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`).
  - `node agents-plugin-tool/frontend/build.mjs && python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS.
  - `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestConvDateSeparator|TestConvMotionCore|TestFrameScriptSourceMapSubFiles' ./internal/wsdashboard && go test -count=1 -run 'TestDaemonReloadToastKeyParity' ./internal/wsi18n`: PASS.
  - `wsdashboard` Node suites: 33/35 suites PASS (677/677) plus affected subtests in `frontend-idle.test.js` (1/1) and `frontend-scroll.test.js` (2/2) PASS; 4 disjoint pre-existing failures verified unchanged by review (`frontend-idle.test.js` 3 CSS checks; `frontend-scroll.test.js` missing `sessionCurrent` stub for untouched `dashboard-conv-navigation.js`).
  - Playwright browser lane (`-tags browser`): 9/13 PASS (`TestConversationWhiteboardContinuationBrowser`, `TestConversationResidency`, `TestConversationScrollBrowser`, `TestDaemonReloadToastBrowser`, `TestDaemonReloadShellBannerAndSkewGuardBrowser`, `TestSelectionComposerPopupImagesAndOwnership`, `TestSelectionComposerPopupLifecycle`, `TestSelectionComposerDraftTextOnlyAndLostBytes`, `TestSelectionSourceExtractionCRLFParity`); 4 disjoint pre-existing failures verified unchanged by review (`TestConversationLiveCallGraftBrowser` pre-existing slice omitting `entriesBox`; `TestSelectionComposerSendSnapshotsAndCancel` missing `assetsSkewed` for untouched `dashboard-composer-input.js`; `TestEntryRowsBrowser` & `TestEntryRowsMissingBaselineBrowser` running bit-for-bit identical non-draft `dashboard.js`).
  - Code review: `full` four-lens (`:large`) Round 1 review (`correctness`, `fit`, `test`, `performance`) over `329e1fff6d691a629f6142e652c85c940f005189..eb75271b4eef3e735f72b4f83c7e67a00e1d3c19` — all 4 clean with authenticated read-only receipts recorded (2 optional Minor polish notes in `fit`, 0 Critical/Important, no escalation).
- **Decisions:**
  - `draftCommitMergeImages` uses a local `allImages = s.images.concat(s.savedTFiles)` array instead of mutating/restoring `s.images`, preserving exact synchronous merge semantics while eliminating temporary state mutation.
  - `s.sourceDraft` and `s.ownSnapshot` share the initial `structuredClone(d)` reference so early `captureTransfer` mutations apply to both while later `s.ownSnapshot` reassignment leaves `s.sourceDraft` intact; delivery-loop `previous` remains local.
  - Added 2 indirect TS test readers (`conversation-sumi.test.ts`, `frontend-recovery/reporter.test.ts`) beyond the ticket's literal-grep inventory after `npm test` surfaced their `asset()` prefix helpers.
