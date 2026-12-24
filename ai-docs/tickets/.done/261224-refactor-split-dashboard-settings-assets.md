---
title: "Cluster C 설정 화면 JS 4개 파일 기계적 모듈 분할 및 legacy 크기 가드 해제"
related: [261127-refactor-split-oversized-multi-responsibility-files, 261218-refactor-split-dashboard-locks-view-asset]
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e9d6c867634116a3
sage-review-completeness-reviewed: e9d6c867634116a3
completed: 2026-12-24
---

# Split Cluster C Dashboard Settings JS Assets Below 35 KiB

## Background

Four classic-JS settings assets under `agents-plugin-tool/internal/wsdashboard/assets/` sit between 66,374 B and 79,975 B (total 6,275 lines / 289,027 B on `develop` @ `1546c988ea59`), well above the 40 KiB soft threshold enforced by `agents-plugin-tool/internal/mcp/git_merge_size.go` (`40,960 B` soft / `81,920 B` hard):

| File | Lines | Bytes | Legacy `.gitattributes` |
|---|---:|---:|---|
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js` | 1,570 | 79,975 | none |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js` | 1,702 | 73,732 | none |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js` | 1,393 | 68,946 | `.gitattributes:44` (`ws-size-guard=1300`) |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-extensions.js` | 1,610 | 66,374 | none |

This ticket performs a behavior-preserving, mechanical 3-way split of each file so every resulting asset is strictly `< 35,840 B` (target `<= 30 KiB`, providing headroom below the 40 KiB soft guard) and removes the legacy `.gitattributes:44` (`dashboard-settings.js ws-size-guard=1300`) override.

### Why This Ticket Is Disjoint from `pages.go`

- All four target files belong **only** to `dashboardTierRoutingScriptFiles` (13 entries, `agents-plugin-tool/internal/wsdashboard/script_bundles.go:25`) and `dashboardSettingsScriptFiles` (55 entries, `agents-plugin-tool/internal/wsdashboard/script_bundles.go:26`). None appear in `pages.go` script arrays or in `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:40-57`.
- `agents-plugin-tool/internal/wsdashboard/pages.go:29` `//go:embed` already matches `assets/dashboard-*.js`, so newly extracted `dashboard-settings-*.js` modules are embedded automatically with **zero edits to `pages.go`**.
- The assembled settings bundle is served only in the settings view (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:807`).
- Because it does not touch `pages.go` or `allowlist.tsv`, this ticket has zero `blocked-by:` prerequisites and runs safely in parallel with `261218-refactor-split-dashboard-locks-view-asset` and the `pages.go` serial chain.

## Decisions

- **Split Cluster C Settings 4 files below 35 KiB and remove `.gitattributes:44` (Owner `(6927)=a`, `(6928)=a`, 2026-12-24 04:30 KST; `(6940)` confirmed):** Decompose all four files into 3-way standalone helper modules under `agents-plugin-tool/internal/wsdashboard/assets/` so every output file is strictly `< 35,840 B` (target `<= 30 KiB`), then remove `/agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js ws-size-guard=1300` from `.gitattributes:44` (updating `.gitattributes:43` to drop the settings-script clause while keeping the unrelated lead runner test and settings v3 mockup clauses accurate).
  - **supersedes `277e060d`:** Owner `(6927)=a`, `(6928)=a` (2026-12-24 04:30 KST) explicitly supersede `277e060d` (Owner `(2115)=b`, 2026-11-22), which kept `dashboard-settings.js` whole via `.gitattributes:43-44` when it was 1,046 lines; `dashboard-settings.js` has since grown to 1,393 lines / 68,946 B (exceeding even its legacy 1,300-line override), and the Owner confirmed Wave 1 `>= 60 KiB` Bucket A mechanical splits and removal of obsolete `.gitattributes` size overrides. Removing `.gitattributes:44` (and updating `.gitattributes:43`) also supersedes `b1455f82`'s temporary preservation of that bare-integer override row while leaving all other `.gitattributes` entries intact.
  - Rejected: Preserving `277e060d` / `.gitattributes:44` and leaving `dashboard-settings.js` whole (splitting only the other 3 Cluster C files), or adding byte-guard overrides to `.gitattributes` for files that naturally decompose into cohesive submodules.
- **Standalone IIFE factory modules preserving the `"\n;\n"` joiner contract (`script_bundles.go:147-148`, `pages.go:1056,1109`):** Extract each split part as a standalone IIFE factory module (`(function () { "use strict"; ... window.Ws<Sub> = { ... }; })();`) that receives shared context/state objects, matching existing siblings (`dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-drag.js`, `dashboard-settings-tiers-tip.js`, `dashboard-settings-account-shared.js`). Keep the `"\n;\n"` bundle separator unchanged.
  - Rejected: Switching the `"\n;\n"` joiner to `""` (breaks ASI protection across the 55 files in `dashboardSettingsScriptFiles` and 13 files in `dashboardTierRoutingScriptFiles`).
  - Rejected: Raw mid-IIFE fragments that cannot evaluate independently (breaks `frontend-settings-bundle.test.js:65-95`, which executes each file individually via `vm.runInContext(src + "\n;\n", ctx)`, and violates `script_bundles_test.go:15-50`, which requires every `ScriptPart.File` to match raw authored bytes on disk).
- **Zero-edit preservation of `internal/frontendcontract/testdata/allowlist.tsv:94,95,209`:** Keep `renderBody` (baseline L1286) and the window scroll listener (baseline L1447) inside `function render(ctx)` in `dashboard-settings-tiers.js` so the three allowlist symbol paths remain unchanged (`allowlist.tsv` requires zero edits and stays disjoint from concurrent tickets).
- **Compatibility tier — `T0 transparent`:** Internal client-side bundle helper extraction only. No MCP tool/argument, `/mcp` hello, shared store shape, tracker event type, HTTP endpoint, config key, DOM contract, CSS class, or `window.Ws*` external API changes. Old and new daemons serve functionally identical settings pages with no migration or cross-version impact.

## Constraints

- **Size target:** Every resulting `.js` file from the four split targets MUST be strictly `< 35,840 B` (target `<= 30 KiB`). Do not add any `.gitattributes` `ws-size-guard` or `ws-size-guard-bytes` override for these files or their new helpers.
- **`"\n;\n"` joiner invariant:** Never change `"\n;\n"` in `agents-plugin-tool/internal/wsdashboard/script_bundles.go:147-148` or `agents-plugin-tool/internal/wsdashboard/pages.go:1056,1109`. Every new `dashboard-settings-*.js` module must be valid standalone JS evaluated with trailing `"\n;\n"` (`frontend-settings-bundle.test.js:91`) and must define any `window.Ws*` global before any later module reads it at load time (`frontend-settings-bundle.test.js:52-63`).
- **Bundle duplication invariant:** Every tier-routing module (`dashboard-settings-tiers-bundle-modal.js`, `dashboard-settings-tiers.js`, and all newly extracted helpers from both) MUST be listed in **both** `dashboardTierRoutingScriptFiles` (`script_bundles.go:25`) and `dashboardSettingsScriptFiles` (`script_bundles.go:26`) in identical load order, and in `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui-harness.cjs:845-859`.
- **Glob & `pages.go` invariant:** Do not edit `pages.go`. `pages.go:29` embeds `assets/dashboard-*.js`, and `frontend-settings-bundle.test.js:26-34` requires every `assets/dashboard-settings-*.js` file to appear in `dashboardSettingsScriptFiles` (checked via `testdata/pages-source.cjs:22-26`).
- **Prerequisite load order before `dashboard-settings.js`:** Place new helper modules extracted from `dashboard-settings.js` **before** `"dashboard-settings.js"` in `dashboardSettingsScriptFiles` (preserving existing order assertions in `workflow_mode_ui_asset_test.go:88-93`, `frontend-settings-nav.test.js:103-107`, `frontend-settings-search.test.js:565-573`, `frontend-settings-extensions.test.js:188-196`, and `frontend-settings-account-rework.test.js:785-793`).
- **`allowlist.tsv` preservation invariant (`agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`):** Do not edit `allowlist.tsv`. All three rows belong to `dashboard-settings-tiers.js` and must stay under identical symbol paths:
  - L94: `raf` | `internal/wsdashboard/assets/dashboard-settings-tiers.js` | `render.renderBody` (`renderBody` at baseline L1286; rAF at baseline L1325)
  - L95: `raf` | `internal/wsdashboard/assets/dashboard-settings-tiers.js` | `render.renderBody.observer` (observer rAF at baseline L1327 inside `renderBody` L1286)
  - L209: `scroll-listener` | `internal/wsdashboard/assets/dashboard-settings-tiers.js` | `render` (scroll listener at baseline L1447)
- **Statement-boundary rule:** Baseline line ranges below are strictly cohesion/size evidence measured at `1546c988ea59` (verified unchanged on branch `HEAD` `4ffdf775373c`). Keep leading doc comments, variable declarations, and helper closures attached to their owning statements; never slice mid-statement or mid-function.
- **Zero unrelated changes:** Do not modify `261127-refactor-split-oversized-multi-responsibility-files`, `pages.go`, `allowlist.tsv`, CSS files, or unrelated settings modules.
- **Unified test wait criteria:** Any modified test must comply with `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (no new fixed sleeps or timeout literals).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Art

Existing standalone IIFE factory siblings in `agents-plugin-tool/internal/wsdashboard/assets/`:
- `dashboard-settings-tiers-inspector.js` — exports `window.WsTierInspector = { render: render, slug: slug, floating: floating };`
- `dashboard-settings-tiers-drag.js` — exports `window.WsTierDrag = { attach: attach, THRESHOLD: THRESHOLD, HOTZONE: HOTZONE, MAX_PAN_STEP: MAX_PAN_STEP, panPlan: panPlan };`
- `dashboard-settings-tiers-tip.js` — exports `window.WsTierTip = { create: create };`
- `dashboard-settings-account-shared.js` — exports `window.WsSettingsAccountShared = {endpointKey, pending, accountRequest, createHelpers};`

## Prior Decisions

- 4ac56656 (2026-12-23, commit): "ScriptBundles no longer copies dashboardAssets or rebuilds groups from retained parts; it rehydrates inspection parts by slicing the retained frame body." — bearing: supports
- f6142154 (2026-12-23, commit): "Built workflow-mode-ui-classic.mjs as a single classic IIFE entry exposing window.WsWorkflowModeUI in both dashboardScriptFiles and dashboardSettingsScriptFiles." — bearing: constrains
- f6752f3f (2026-12-23, commit): "Defaulted the active filter from workflowSnapshot (ctx.getEffectiveWorkflowSnapshot() in Settings for plain-folder fallback, keeping ordinary ctx.snapshot for harness tier entries)." — bearing: constrains
- e264644c (2026-12-20, commit): "Authoritative order is now dashboardSettingsScriptFiles in script_bundles.go; slicing from dashboardSettingsScriptFiles instead of whole-file search keeps the checks bounded." — bearing: constrains
- 22485ca2 (2026-12-20, commit): "Ported approved prototype FE assets mechanically, preserving existing shared globals (WsTier*/WsSettingsTierMatrix/WsSettingsTierRouting)." — bearing: constrains
- c2ed31f4 (2026-12-04, commit): "The existing literal settings choice-label map owns the six preset label IDs. Appearance is an explicit exception in both companion catalog checks." — bearing: constrains
- b1455f82 (2026-11-29, commit): "Preserved all existing bare-integer ws-size-guard=<N> overrides in .gitattributes until the follow-up byte-guard transition ticket." — bearing: constrains
- 277e060d (2026-11-22, commit): "Owner answered (2114)=b and (2115)=b on the whiteboard: neither file is split now (7 and 46 lines past the 1000-line advisory); the mockup is a reference artifact, not source." — bearing: contradiction-candidate

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 target JS assets split into 12 files under internal/wsdashboard/assets/, script_bundles.go, .gitattributes, and ~15 Go/JS/CJS test and harness files |
| scope.surface | internal | internal/wsdashboard classic-JS bundle helpers and tests only; preserves existing window.WsSettingsTierRouting, window.WsTierBundleModal, window.WsSettingsExtensions, wsSettingsChoiceLabels, and HTTP/MCP/DOM contracts |
| scope.new_public_symbol | no | no new exported Go symbols or external MCP/HTTP APIs; new window.Ws* sub-module factories are internal to the classic-JS settings/tier-routing bundles |
| scope.new_type_contract | no | no new Go/TS types, wire schemas, config keys, or persistent store formats |
| scope.test_surface | existing | existing Go tests (settings_test.go, script_bundles_test.go, workflow_mode_ui_asset_test.go, model_picker_asset_test.go, asset_source_test.go, checker_test.go) and 19 existing Node/CJS test suites/harnesses |
| complexity.reuse_points | confirmed | matches 4 verified standalone IIFE factory siblings in assets/ (dashboard-settings-tiers-inspector.js, -drag.js, -tip.js, dashboard-settings-account-shared.js) |
| complexity.side_effect_risk | moderate | splitting 4 closures (6,275 lines) across 12 standalone IIFE files plus removing .gitattributes:44 and updating ~15 regex/VM harnesses can regress runtime wiring or bundle load order if state/callbacks are misbound |
| risk.correctness | moderate | every proposed split range crosses an active lexical closure (render(ctx), create(host), settings IIFE, create(ctx)) with bidirectional calls requiring explicit shared state and callback injection |
| risk.fit | moderate | must preserve script_bundles.go "\n;\n" joiner, identical load order in both dashboardTierRoutingScriptFiles and dashboardSettingsScriptFiles, pre-dashboard-settings.js ordering, zero pages.go edits, and zero allowlist.tsv edits |
| risk.test | moderate | 15+ Node/CJS tests slice or regex-match internal functions in dashboard-settings.js, tiers-bundle-modal.js, and extensions.js, plus hardcoded VM load lists in tier-routing-ui-harness.cjs and 3 frontend-settings-*.test.js files |
| risk.security_or_contract | low | T0 transparent internal refactor; preserves existing trust-consent dialogs verbatim with zero auth, schema, endpoint, or cross-version persistence changes |

## Phases

### Phase 1: Split the 4 Cluster C Settings Assets and Remove `.gitattributes:44`

#### Split Plan (Baseline Line Ranges as Cohesion/Size Evidence Only)

All byte figures are measured on `develop` @ `1546c988ea59` (verified identical on branch `HEAD` `4ffdf775373c`) before adding the thin IIFE wrapper boilerplate (each resulting file must remain strictly `< 35,840 B` after wrapping, target `<= 30 KiB`). Because every proposed split range below lies inside an existing lexical closure (`render(ctx)` in tiers, `create(host)` in bundle modal, the outer IIFE in settings, and `create(ctx)` in extensions) with bidirectional calls across parts, each extracted standalone IIFE factory module must receive shared state and callback/API handles explicitly from its entry orchestrator (never raw mid-closure file slicing).

1. **`dashboard-settings-tiers.js` (1,570 L / 79,975 B)** — keep `dashboard-settings-tiers.js` as the entry module exporting `window.WsSettingsTierRouting` and owning `function render(ctx)` with `renderBody` and the scroll listener:
   - New helper 1 (e.g., `dashboard-settings-tiers-state.js` — baseline L1–586, `28,781 B`): leaf/scope/origin helpers (`transportMessage`..`failText`, baseline L1–177) plus `render(ctx)` state, policy, tip, draft, and data-flow helpers (`wfUI`..`projectLabel`, baseline L178–585).
   - New helper 2 (e.g., `dashboard-settings-tiers-actions.js` — baseline L587–1107, `26,550 B`): selection, hover, drop, `host` (L618), `bundleModal` (L636; must keep calling `window.WsTierBundleModal.create(host)` dynamically with `host.S` so `testdata/tier-routing-ui-harness.cjs:862-863` hook continues capturing `state`), `normalizeHarnessSlots` (L702), `adaptHarnessEntries` (L716), `refreshAuthoritativeAfterAmbiguous` (L815), `floating` (L1027), and pan handlers (L1034–1106).
   - Retained `dashboard-settings-tiers.js` (baseline L1108–1570, `24,644 B`): rendering (`reconcileModeSelection` L1109, `renderAll`, `renderHeader`, `renderBody` L1286 with `requestAnimationFrame` at L1325/L1327, `renderDock`), input (L1420) with `window.addEventListener("scroll", hideTip, true)` at L1447, `onKey`, `dispose`, and `window.WsSettingsTierRouting = { render: render }`.
   - Register both new helpers ahead of `dashboard-settings-tiers.js` in **both** `dashboardTierRoutingScriptFiles` (`script_bundles.go:25`) and `dashboardSettingsScriptFiles` (`script_bundles.go:26`), and in `testdata/tier-routing-ui-harness.cjs:845-859`.

2. **`dashboard-settings-tiers-bundle-modal.js` (1,702 L / 73,732 B)** — keep `dashboard-settings-tiers-bundle-modal.js` as the entry module exporting `window.WsTierBundleModal`:
   - New helper 1 (e.g., `dashboard-settings-tiers-bundle-modal-controls.js` — baseline L1–660, `27,521 B`): helpers (`option`..`copyTierLeaf`), `buildSlotControls` (L91), and `create(host)` state, validation, drag, and row actions (L301–659).
   - New helper 2 (e.g., `dashboard-settings-tiers-bundle-modal-render.js` — baseline L661–1260, `27,811 B`): `handleEscapeStep` (L661), `ensureDialog`, `renderSinglePreviewBar`, `updateLiveFeedback`, `renderHeader`, `handleModeSwitch`, `renderModeConfirmBanner`, and `renderBody`.
   - Retained `dashboard-settings-tiers-bundle-modal.js` (baseline L1261–1702, `18,400 B`): `performDelete` (L1261), `applyHarnessAuthoritative`, `applyHarnessSave`, `renderFooter`, `renderModal`, `openEdit`..`dispose`, and `window.WsTierBundleModal = { create: create, buildSlotControls: buildSlotControls }`.
   - Register both new helpers ahead of `dashboard-settings-tiers-bundle-modal.js` in **both** `dashboardTierRoutingScriptFiles` (`script_bundles.go:25`) and `dashboardSettingsScriptFiles` (`script_bundles.go:26`), and in `testdata/tier-routing-ui-harness.cjs:845-859`.
   - Zero `allowlist.tsv` rows.

3. **`dashboard-settings.js` (1,393 L / 68,946 B)** — keep `dashboard-settings.js` as the entry orchestrator carrying `var wsSettingsChoiceLabels` (L1–19) and IIFE boot (L21+):
   - Retained `dashboard-settings.js` (baseline L1–518, `26,071 B`): `var wsSettingsChoiceLabels` (L1–19), IIFE startup (L21), init/module creation, DOM/messaging helpers (`el`/`button`/`append`/`send`/`navigate`), daemon bridge (`dcSettingsGen`/`dcSettingsRefs`/`wsDaemonGuideRef` L204–206, `handleSettingsDaemonBridgeReq` L250), `WsAppearanceTheme`, `message` listener, `WsCommandShortcut`, and workspace/workflow helpers (`hasPrimaryWorkspaceContext` L431, `refreshWorkflowModeSnapshot` L506).
   - New helper 1 (e.g., `dashboard-settings-sections.js` — baseline L519–924, `19,363 B`): `scopeHref` (L519), `scopeName`, `renderHeader`, `specFor`..`shownValue`, `request`, `sectionVisible`, `moduleCtx`/rows/tierMatrix/searchUI wiring, `selectSection`..`renderSections`, legacy notice, and harness instructions.
   - New helper 2 (e.g., `dashboard-settings-render.js` — baseline L925–1393, `23,512 B`): `renderContent` (L925), transfer state/hooks (`transferDraftSelector` L1183, `refreshAfterTransfer` L1188, `openTransfer` L1240), `syncCompanion`, and `load`.
   - Register both new helpers **before** `"dashboard-settings.js"` in `dashboardSettingsScriptFiles` (`script_bundles.go:26`) only (not in `dashboardTierRoutingScriptFiles`).
   - Remove `.gitattributes:44` (`/agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js ws-size-guard=1300`) and update the `.gitattributes:43` comment to drop the settings-script clause while preserving the lead runner tests and settings v3 mockup clauses.
   - Zero `allowlist.tsv` rows.

4. **`dashboard-settings-extensions.js` (1,610 L / 66,374 B)** — keep `dashboard-settings-extensions.js` as the entry module exporting `window.WsSettingsExtensions`:
   - New helper 1 (e.g., `dashboard-settings-extensions-state.js` — baseline L1–556, `21,762 B`): `clampPanelHeight`, `create(ctx)` state/helpers, and panel bridge (`onPanelMessage`, `renderUIPanelsBlock`, `statusMeta`).
   - New helper 2 (e.g., `dashboard-settings-extensions-cards.js` — baseline L557–1259, `30,130 B`): `renderSourcesCard` (L557), `renderListing`, `renderTrustConsentDialog`, `renderLocalTrustConsentDialog`, `renderLocalDevCard`, and `renderExtensionCard` (baseline sits 590 B below `<= 30 KiB` before wrapper boilerplate; the implementer may rebalance a helper such as `renderSourcesCard` into Part 1 at `21,762 B` so every output stays comfortably `<= 30 KiB` and strictly `< 35,840 B`).
   - Retained `dashboard-settings-extensions.js` (baseline L1260–1610, `14,482 B`): `renderReauthBox` (L1260), `renderConfigSchemaForm`, `renderIngressBlock`, `render`, `return { ... }`, and `window.WsSettingsExtensions = {create: create}`.
   - Register both new helpers ahead of `dashboard-settings-extensions.js` in `dashboardSettingsScriptFiles` (`script_bundles.go:26`) only (not in `dashboardTierRoutingScriptFiles`).
   - Zero `allowlist.tsv` rows.

#### Direct Test Files & Harnesses to Preserve or Update

Every file below was verified directly on `develop` @ `1546c988ea59` to read, slice, or assert ordering on one or more of the four target files:

**Go tests:**
- `agents-plugin-tool/internal/wsdashboard/settings_test.go`:
  - `TestTierRoutingBundleAssetAssembly` (L184; script order list at L190, `tierRoutingCSS`/`SettingsCSS`/`tierRoutingScript`/`SettingsScript` at L196–199, `mustAsset` loop at L204) — insert new tier/bundle-modal split helpers in matching load order.
- `agents-plugin-tool/internal/wsdashboard/script_bundles_test.go`:
  - `TestScriptBundlesExposeServingParts` (L15) — asserts every `ScriptPart.File` in `ScriptBundles()` matches raw authored bytes on disk.
  - `TestScriptBundlesPreserveOptionalSettingsExtras` (L70) — guards optional `dashboard-settings-extras.js`.
- `agents-plugin-tool/internal/wsdashboard/workflow_mode_ui_asset_test.go`:
  - `TestWorkflowModeUIScriptOrderAndBundleMembership` (L76; `slices.Index(dashboardSettingsScriptFiles, "dashboard-settings.js")` at L90, `dashboardTierRoutingScriptFiles` check at L95).
  - `TestWorkflowModeUIShipsAheadOfConsumers` (L118).
- `agents-plugin-tool/internal/wsdashboard/model_picker_asset_test.go`:
  - `TestModelPickerShipsInMentionAndSettingsBundles` (L122).
- `agents-plugin-tool/internal/frontendcontract/checker_test.go`:
  - `TestFrontendSourceContract` (L38) and `TestFrontendSourceContractAllowlist` (L134) — must pass with **zero** edits to `allowlist.tsv`.
- Disjointness note: `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly` L40) does **not** list any of the four target files.

**Operational asset callers of preserved globals (must stay unbroken without edits):**
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-routing.js:154-155,167-168` (`window.WsSettingsTierRouting`; tested by `testdata/onboarding.test.cjs:533,560`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tier-matrix.js:617` (`window.WsSettingsTierRouting.render`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js:151,369` (`window.WsTierBundleModal`).

**JS/CJS tests and harnesses:**
- `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-ui-harness.cjs:845-859` — hardcoded script load list containing `dashboard-settings-tiers-bundle-modal.js` (L852) and `dashboard-settings-tiers.js` (L856), plus `:862-863` wrapping `window.WsTierBundleModal.create(host)` to capture `host.S`; add the new tier/bundle-modal split helpers in identical load order.
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-bundle.test.js`:
  - L26–34: glob invariant requiring every `assets/dashboard-settings-*.js` file to appear in `dashboardSettingsScriptFiles` (via `testdata/pages-source.cjs:22-26`).
  - L52–63: checks every top-level `window.Ws*` alias read at load time is defined by an earlier module.
  - L65–95: evaluates every module in `SettingsScript` except `dashboard-settings.js` (L66) individually via `vm.runInContext(src + "\n;\n", ctx, { filename: name })` (L91).
- `agents-plugin-tool/internal/wsdashboard/frontend-settings.test.js` (references at L132, L195, L284, L327, L590, L1290, L1389, L1588–1589, L1775, L1797, L1888, L2009, L2424, L2973–2978):
  - L132–135: runs `vm.runInNewContext(read("dashboard-settings.js"), ...)` expecting `wsSettingsChoiceLabels` (preserved in `dashboard-settings.js` L1–19).
  - L195, L284, L1290, L1797: regex-extract `sectionEntries`, `request`, `extract(fn)`, and `var sections = [...]` from `dashboard-settings.js`; update to read the owning helper or concatenated settings source if moved.
  - L1588–1589: slices `read("dashboard-settings.js").split("  function scopeName(name)")[0]` and regex-matches `  function sectionVisible(name) {[\s\S]*?\n  }`; update when `scopeName`/`sectionVisible` move to the helper module.
  - L1775: regex-checks `tr-bundle-provider` and `providerOptions("werk")` in `dashboard-settings-tiers-bundle-modal.js`; update to read the new Part 1 helper (or concatenated bundle-modal sources).
  - L2973–2978: VM load loop `for (const name of ["model", "graph", "bundle-ops", "bundle-modal"])` invoking `win.WsTierBundleModal.buildSlotControls`; load the new `dashboard-settings-tiers-bundle-modal` Part 1 helper ahead of `bundle-modal` when `buildSlotControls` moves out.
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-extensions.test.js`:
  - L80: runs `vm.runInNewContext(read("dashboard-settings-extensions.js"), ctx)` expecting `window.WsSettingsExtensions`; update harness to load the new extensions helper modules into `ctx` before `dashboard-settings-extensions.js`.
  - L188–196: asserts `dashboard-settings-extensions.js` precedes `dashboard-settings.js` in `script_bundles.go` `dashboardSettingsScriptFiles` (L191–192).
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-section.test.js`:
  - L75: hardcoded VM load list ending in `dashboard-settings.js` — add new `dashboard-settings` helper modules before `dashboard-settings.js`.
  - L191–192: slices `read("dashboard-settings.js").split("  function scopeName(name)")[0]` and regex-matches `sectionVisible` — update when moved.
  - L231, L278: regex-extracts `showTierRouting`, `selectSection`, and `showTiers` from `dashboard-settings.js` — update if moved.
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-nav.test.js`:
  - L59, L77, L121: regex-checks `var sections = [...]`, `el("h2", "", sectionName(activeSection))`, and `profiles` -> `execution` redirect in `dashboard-settings.js` — update if moved.
  - L103–107: asserts `dashboard-settings-nav.js` loads before `dashboard-settings.js` via `testdata/pages-source.cjs`.
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-search.test.js`:
  - L523: hardcoded VM load list ending in `dashboard-settings.js` — add new `dashboard-settings` helper modules before `dashboard-settings.js`.
  - L565–573: asserts `dashboard-settings-search.js` loads before `dashboard-settings.js` via `testdata/pages-source.cjs` (L568).
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js`:
  - L789: checks account modules and voice load before `dashboard-settings.js` in `script_bundles.go`.
  - L796: regex-checks voice section registration in `dashboard-settings.js`.
- `agents-plugin-tool/internal/wsdashboard/frontend-settings-voice.test.js:866` — slices `dashboardSettingsScriptFiles` in `script_bundles.go` to check voice module load order.
- `agents-plugin-tool/internal/wsdashboard/frontend-choices-refresh.test.js:380` — regex-checks `onAccountChanged` wrapper in `dashboard-settings.js`.
- `agents-plugin-tool/internal/wsdashboard/testdata/settings-transfer-hooks.test.cjs:10-19` — slices `dashboard-settings.js` using exact markers `hasPrimaryWorkspaceContext`, `refreshWorkflowModeSnapshot`, `transferDraftSelector`, `refreshAfterTransfer`, `openTransfer`; update to read the helper plus `dashboard-settings.js`.
- `agents-plugin-tool/internal/wsdashboard/testdata/settings-multiline-row.test.cjs:13,221,231` — loads and executes `dashboard-settings.js` in VM (and mocks `WsSettingsTierRouting` at L221); update if helpers move out.
- `agents-plugin-tool/internal/wsdashboard/testdata/settings-workflow-mode.test.cjs:19` — reads `dashboard-settings.js` alongside nav/search/rows/tier-matrix sources; update to include new helpers if needed.
- `agents-plugin-tool/internal/wsdashboard/testdata/companion-shortcut.test.cjs:56` — slices `dashboard-settings.js` keydown handler (`document.addEventListener("keydown", function (e)` .. `if (modal) document.addEventListener`); update if moved.
- `agents-plugin-tool/internal/wsdashboard/testdata/daemon-guide.test.cjs:106` — slices `window.wsDaemonGuideRef = function` from `dashboard-settings.js` (remains in Part 1).
- `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs:1673` — slices backtick handler from `dashboard-settings.js`; update if moved.

#### Verification Boundary

1. **Byte-size check:** Confirm every resulting file from the 4 splits is strictly `< 35,840 B` (target `<= 30 KiB`) and `.gitattributes:44` is removed (`git diff .gitattributes`).
2. **Disjointness check:** Confirm `git diff --name-only` does not include `agents-plugin-tool/internal/wsdashboard/pages.go` or `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`, and confirms `"\n;\n"` joiners at `script_bundles.go:147-148` and `pages.go:1056,1109` are untouched.
3. **Go verification** (from `agents-plugin-tool/`):
   - `go test -count=1 ./internal/wsdashboard -run '^(TestTierRoutingBundleAssetAssembly|TestScriptBundlesExposeServingParts|TestScriptBundlesPreserveOptionalSettingsExtras|TestWorkflowModeUIScriptOrderAndBundleMembership|TestWorkflowModeUIShipsAheadOfConsumers|TestModelPickerShipsInMentionAndSettingsBundles|TestDashboardAssetSourceAssembly)$'`
   - `go test -count=1 ./internal/frontendcontract -run '^(TestFrontendSourceContract|TestFrontendSourceContractAllowlist)$'`
4. **Node test verification** (from `agents-plugin-tool/internal/wsdashboard/`):
   - `node --test frontend-settings-bundle.test.js frontend-settings.test.js frontend-settings-extensions.test.js frontend-settings-section.test.js frontend-settings-nav.test.js frontend-settings-search.test.js frontend-settings-account-rework.test.js frontend-settings-voice.test.js frontend-choices-refresh.test.js testdata/settings-transfer-hooks.test.cjs testdata/settings-multiline-row.test.cjs testdata/settings-workflow-mode.test.cjs testdata/companion-shortcut.test.cjs testdata/daemon-guide.test.cjs testdata/locks-helpers.test.cjs`
   - `node --test testdata/tier-routing-model.test.cjs testdata/tier-routing-scope-ui.test.cjs testdata/tier-routing-ui.test.cjs testdata/tier-routing-badges-ui.test.cjs` (all four callers of `testdata/tier-routing-ui-harness.cjs`; note Go client/browser wrappers `settings_bundle_client_browser_test.go`, `macos_word_nav_browser_test.go`, `tier_routing_badges_ui_test.go`, `shell_frame_browser_test.go`, `overview_shortcut_test.go`, `daemon_guide_client_test.go`, and `locks_timeline_browser_test.go` execute these same Node suites).
5. Confirm all checks pass with zero skipped assertions on modified bundles and zero unrequested behavior changes.

### Result (0dccf31967b7) - 2026-12-24

- **Landed (4 commits on `impl/develop/crate-late-blade`, `faabae2a3253..0dccf31967b7`):**
  - `9ac678f89037` — Split `dashboard-settings-tiers-bundle-modal.js` (73,732 B) into `dashboard-settings-tiers-bundle-modal-controls.js` (19,489 B, `window.WsTierBundleModalControls`), `dashboard-settings-tiers-bundle-modal-render.js` (30,068 B, `window.WsTierBundleModalRender`), and entry `dashboard-settings-tiers-bundle-modal.js` (30,390 B, preserving `window.WsTierBundleModal = { create, buildSlotControls }`). Registered ahead of entry in both `dashboardTierRoutingScriptFiles` and `dashboardSettingsScriptFiles` (`script_bundles.go`), `settings_test.go`, `testdata/tier-routing-ui-harness.cjs`, and `frontend-settings.test.js`. Retained `buildSlotControls` and its `option..viewDisabled` helpers in the entry module with lazy sibling resolution inside `create(host)` so `frontend-choices-refresh.test.js:103` continues passing untouched.
  - `74c6b0516788` — Split `dashboard-settings-tiers.js` (79,975 B) into `dashboard-settings-tiers-state.js` (27,102 B, `window.WsSettingsTierRoutingState`), `dashboard-settings-tiers-actions.js` (28,446 B, `window.WsSettingsTierRoutingActions`), and entry `dashboard-settings-tiers.js` (30,167 B, preserving `window.WsSettingsTierRouting = { render }`). Preserved all three `allowlist.tsv:94,95,209` symbol paths (`render.renderBody`, `render.renderBody.observer`, `render`) inside `function render(ctx)` with zero edits to `allowlist.tsv`, and kept dynamic `window.WsTierBundleModal.create(host)` with live `host.S`.
  - `04c6e1cd5b0e` — Split `dashboard-settings-extensions.js` (66,374 B) into `dashboard-settings-extensions-state.js` (21,303 B, `window.WsSettingsExtensionsState`), `dashboard-settings-extensions-cards.js` (17,487 B, `window.WsSettingsExtensionsCards`), and entry `dashboard-settings-extensions.js` (30,111 B, preserving `window.WsSettingsExtensions = { create }`). Rebalanced `renderExtensionCard` into the entry module so all three files stay comfortably `<= 30 KiB` while keeping source/listing/consent helpers cohesive in `-cards.js`. Registered in `dashboardSettingsScriptFiles` only and updated `frontend-settings-extensions.test.js`.
  - `0dccf31967b7` — Split `dashboard-settings.js` (68,946 B) into `dashboard-settings-sections.js` (22,190 B, `window.WsSettingsSections`), `dashboard-settings-render.js` (26,225 B, `window.WsSettingsRender`), and entry `dashboard-settings.js` (30,118 B, keeping `var wsSettingsChoiceLabels`, boot, daemon bridge, and keyboard handlers). Registered both helpers immediately before `"dashboard-settings.js"` in `dashboardSettingsScriptFiles` only; removed legacy `.gitattributes:44` (`dashboard-settings.js ws-size-guard=1300`) and dropped the settings-script clause from `.gitattributes:43` without touching `.gitattributes:45` (`mockup.html`); updated 9 affected JS/CJS test files while leaving `companion-shortcut.test.cjs`, `daemon-guide.test.cjs`, and `locks-helpers.test.cjs` untouched.
- **Invariants & disjointness verified:**
  - All 12 resulting JS files are strictly `<= 30 KiB` (`30,720 B`) and `< 35,840 B` (range `17,487 B`–`30,390 B`).
  - Zero edits to `pages.go`, `allowlist.tsv`, `dashboard-locks-view*`, warm-branch overlap files, CSS files, or `.gitattributes:45`; `"\n;\n"` joiners in `script_bundles.go` unchanged.
  - Compatibility tier: `T0 transparent`.
- **Verification:**
  - Integrated 15-file settings Node suite (`node --test ...`): 260/260 pass, 0 fail, 0 skipped.
  - Integrated 5-file tier-routing & onboarding Node suite (`node --test ...`): 284/284 pass, 0 fail, 0 skipped.
  - `node frontend/build.mjs --install && npm run --prefix frontend verify && python3 scripts/generate-package-assets.py --check`: exit 0 (including `typecheck`, `test`, `test:node`, `TestFrontendSourceContract*`, and `TestJSTestwaitRatchet`).
  - Go verification (`agents-plugin-tool`): targeted `internal/wsdashboard` bundle/order/assembly tests pass (`2.848s`), full `internal/frontendcontract/...` passes (`6.330s`), `internal/mcp` / `internal/wsi18n` / `internal/wspackage` `-run 'Settings|Manifest'` pass, and `go test -count=1 -short ./internal/wsdashboard` passes (`257.853s`).
- **Review (`review-scope: full`, 4 uncapped `:large` read-only lenses over `faabae2a3253..0dccf31967b7`):**
  - `code-review-correctness:large`: clean (0 Critical/Important; receipt recorded).
  - `code-review-fit:large`: clean with 5 minor notes (0 Critical/Important; receipt recorded).
  - `code-review-test:large`: clean (0 Critical/Important; receipt recorded).
  - `code-review-performance:large`: clean (0 Critical/Important; receipt recorded).
