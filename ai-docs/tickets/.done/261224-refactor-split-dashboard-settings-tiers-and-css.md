---
title: "대시보드 설정 티어 라우팅 JS 3종·기본 CSS 1종 30KiB 이하 기계적 분할"
blocked-by:
  - 261224-refactor-split-dashboard-settings-panels
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2B serialized lane (dashboard-settings tiers JS + base CSS)"
  261224-refactor-split-dashboard-ticketmap-and-tracker-panel: "touches separate lines in internal/wsdashboard/pages.go (:1176 vs :125,421)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c5a2b066405ed3a0
sage-review-completeness-reviewed: c5a2b066405ed3a0
completed: 2026-12-24
---

# Split Wave 2 Oversized Dashboard Settings Tier Routing Scripts and Base CSS (`dashboard-settings-tiers-{graph,inspector,model}.js`, `dashboard-settings.css`) `<= 30 KiB`

## Background

Three dashboard settings tier-routing scripts and the base settings stylesheet under `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js` (`56,634 B`, `1,124` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js` (`43,995 B`, `782` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-model.js` (`43,022 B`, `867` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.css` (`43,007 B`, `1,340` lines)

All three JS files share `dashboardTierRoutingScriptFiles` (`script_bundles.go:25`), `dashboardSettingsScriptFiles` (`script_bundles.go:26`), `TestTierRoutingBundleAssetAssembly` (`settings_test.go:190`), `tier-routing-ui-harness.cjs:847–857`, `config_summary_settings_test.go:40`, and `ai-docs/manuals/config-settings-ui.md:65`. Serialized behind `261224-refactor-split-dashboard-settings-panels` (same `script_bundles.go:26` slice), this ticket splits all 4 files mechanically into 8 files `<= 30 KiB` (`<= 30,720 B`) with zero `allowlist.tsv` edits.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change splits preserving every `window.WsTier*` API, tier-routing graph/inspector/model behavior, and CSS cascade order verbatim.
- **Standalone IIFE per split JS file (`\n;\n` join safety):** Following `dashboard-settings-tiers-bundle-modal-{controls,render}.js` (`script_bundles.go:25–26`), wrap each extracted JS helper in its own `(function () { "use strict"; ... })();` IIFE publishing its internal bundle-private bridge (`window.WsTierGraphLayout`, `window.WsTierInspectorHelpers`, `window.WsTierModelReach`), listed immediately **before** `<base>.js` in both `dashboardTierRoutingScriptFiles` (`script_bundles.go:25`) and `dashboardSettingsScriptFiles` (`script_bundles.go:26`), and mirrored in `settings_test.go:190`.
- **Zero `allowlist.tsv` edits:** `dashboard-settings-tiers-inspector.js` holds the only two allowlist rows across all 4 files (`internal/frontendcontract/testdata/allowlist.tsv:208` `scroll-listener` `floating.open` and `:255` `scroll-listener-read` `floating.position`, both inside `floating` at `L669`). Keeping `floating` (`L402–782`) inside `dashboard-settings-tiers-inspector.js` keeps `allowlist.tsv` completely untouched.
- **Exact 8-file cohesive split layout** (baseline line ranges and UTF-8 byte counts verified on `develop @ d593496c5a29`; every resulting file `<= 30,720 B`):
  1. `dashboard-settings-tiers-graph.js` (`56,634 B`, `1,124 L`) -> 2 files:
     - `dashboard-settings-tiers-graph-layout.js` (`L1–569`, `26,765 B` raw + `L636–684` `harnessNames`/`legacyPiToken`/`bareOptions` bare-size helpers `~1.7 KiB` + IIFE wrapper exposing `window.WsTierGraphLayout`, `<= 30,720 B`, giving both files comfortable headroom below `30,720 B`).
     - `dashboard-settings-tiers-graph.js` (`L570–635` `function nodeCard` + `L685–1124` `bareCard`..`window.WsTierGraph = {` + thin helper wiring `<= 30,720 B`; retains both `function nodeCard` at `L570` and `window.WsTierGraph = {` at `L1123` because `config_summary_settings_test.go:40` patches `strings.Replace(..., "window.WsTierGraph = {", "window.WsTierGraph = { nodeCard: nodeCard,", 1)`).
     - Test/Go readers: `script_bundles.go:25–26`, `settings_test.go:141,190`, `config_summary_settings_test.go:40` (`//go:build browser` `TestCompactionSummarySettingsTranslationsAndRoleTitle`: prepend `dashboard-settings-tiers-model-reach.js` and `dashboard-settings-tiers-graph-layout.js` before `dashboard-settings-tiers-model.js` and `dashboard-settings-tiers-graph.js`), `testdata/tier-routing-ui-harness.cjs:849`, `frontend-choices-refresh.test.js:104`.
  2. `dashboard-settings-tiers-inspector.js` (`43,995 B`, `782 L`) -> 2 files:
     - `dashboard-settings-tiers-inspector-helpers.js` (`L1–401`, `23,854 B` + IIFE wrapper exposing `window.WsTierInspectorHelpers`, `<= 30,720 B`; pure inspector builders/helpers before `// exceptions puts...` `L402`).
     - `dashboard-settings-tiers-inspector.js` (`L402–782`, `20,141 B` + wiring `<= 30,720 B`; **retains `floating` at `L669` so `allowlist.tsv:208,255` stay untouched** and exports `window.WsTierInspector`).
     - Test/Go readers: `script_bundles.go:25–26`, `settings_test.go:190`, `testdata/tier-routing-ui-harness.cjs:857`.
  3. `dashboard-settings-tiers-model.js` (`43,022 B`, `867 L`) -> 2 files:
     - `dashboard-settings-tiers-model-reach.js` (`L469–867` starting at `// ---- drag validity...` -> `function reachPath` `L470`, `19,923 B` + IIFE wrapper exposing `window.WsTierModelReach`, `<= 30,720 B`).
     - `dashboard-settings-tiers-model.js` (`L1–468`, `23,099 B` + wiring `<= 30,720 B`; exports `window.WsTierModel`).
     - Test/Go readers: `script_bundles.go:25–26`, `settings_test.go:190`, `config_summary_settings_test.go:40`, `testdata/tier-routing-ui-harness.cjs:847`, `testdata/tier-routing-model.test.cjs:9`, `testdata/tier-routing-bundle-ops.test.cjs:32`, `frontend-choices-refresh.test.js:104`.
  4. `dashboard-settings.css` (`43,007 B`, `1,340 L`; plain CSS joined with `"\n"` at `pages.go:1176`, no `\n;\n` hazard) -> 2 files preserving exact cascade order:
     - `dashboard-settings.css` (`L1–715`, `24,085 B`): base layout, nav, rows, and form rules.
     - `dashboard-settings-sections.css` (`L716–1340`, `18,922 B`): starts at the 3-line banner comment `L716–718` (`/* ===...===` / `Full-Width Horizontal Layer Inheritance Strip (grid-column: 1 / -1)` / `===...=== */`) through `L1340`.
     - Loader & test readers: insert `get("dashboard-settings-sections.css")` immediately after `get("dashboard-settings.css")` in `SettingsCSS` (`pages.go:1176`, joined with `"\n"`, already covered by `//go:embed assets/dashboard-*.css` at `pages.go:29`), register `"dashboard-settings.css": ["dashboard-settings.css", "dashboard-settings-sections.css"]` in `testdata/asset-source.cjs:38–39`, and update `settings_test.go:53,63,69,79`, `frontend-settings.test.js:1251`, `frontend-settings-nav.test.js:93,115`, `frontend-settings-search.test.js:565,570,572`, and `testdata/settings-multiline-row.test.cjs:14`.
- **Doc sync (`ai-docs/manuals/config-settings-ui.md:65`):** Line 65 currently enumerates `` `dashboard-settings-tiers-{model,graph,tip,drag,inspector,badges,bundle-ops,bundle-matrix,bundle-modal}.js` ``; update it to reflect the split helper filenames so documentation stays synced.
- **Rejected alternatives:**
  - Moving `floating` (`L669`) into a new file was rejected because it would force edits to `internal/frontendcontract/testdata/allowlist.tsv:208,255`.
  - Moving `nodeCard` (`L570`) out of `dashboard-settings-tiers-graph.js` into a `-cards.js` file was rejected because `config_summary_settings_test.go:40` patches `window.WsTierGraph = {` to expose local `nodeCard` directly.

## Constraints

- `T0 transparent`: zero config schema, tier-routing semantics, i18n, CSS cascade, or visual changes.
- Every resulting file (all 8 files: 6 JS + 2 CSS) must measure `<= 30,720 B` (`30 KiB`) and remain LF-only (zero `\r`).
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` or `.gitattributes`.
- New filenames must not introduce harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- `261224-refactor-split-dashboard-settings-assets` (2026-12-24, commit `0dccf319`): "Use standalone IIFE factories with no DOM work at module evaluation; register helpers immediately before parent in dashboardSettingsScriptFiles with zero allowlist.tsv edits." — bearing: supports
- `261224-refactor-split-dashboard-settings-assets` (2026-12-24, commit `04c6e1cd`): "T0 transparent internal refactor following standalone IIFE factory convention; zero allowlist.tsv or .gitattributes edits." — bearing: supports
- `261224-refactor-split-dashboard-rail-overview-usage-assets` (2026-12-24, commit `e57f606b`): "Preserved all allowlist.tsv symbol locations under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a) with zero allowlist churn." — bearing: supports
- `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui` (2026-12-23, commit `f6142154`): "Built classic IIFE entry in dashboardSettingsScriptFiles before settings/tiers." — bearing: constrains
- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Target <= 30 KiB per resulting file; every split is a T0 transparent behavior-preserving mechanical split." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 tier-routing JS files + 1 base CSS file split into 8 files plus `script_bundles.go:25-26`, `pages.go:1176`, `settings_test.go`, `config_summary_settings_test.go:40`, `testdata/asset-source.cjs`, 8 JS test files, and `config-settings-ui.md:65` |
| scope.surface | internal | Internal bundle-private `window.WsTier*` helper IIFEs and concatenated `SettingsCSS`; existing `window.WsTier{Graph,Inspector,Model}` APIs and CSS cascade unchanged |
| scope.new_public_symbol | no | Existing `window.WsTier*` public surfaces unchanged; new helper namespaces are internal tier-routing bundle bridges |
| scope.new_type_contract | no | Zero config schema, tier-routing payload, DOM/CSS contract, or i18n changes |
| scope.test_surface | existing | Updates existing Go/JS test loaders (`settings_test.go`, `config_summary_settings_test.go`, `testdata/asset-source.cjs`, 8 Node test files) and verifies `internal/frontendcontract` + `TestCommonCodeHasNoHarnessNameBranch` |
| complexity.reuse_points | confirmed | Directly follows `dashboard-settings-tiers-bundle-modal-{controls,render}.js` (`script_bundles.go:25-26`) and `testdata/asset-source.cjs` (`L38-39`) fragment map conventions |
| complexity.side_effect_risk | moderate | Touches shared `script_bundles.go:25-26`, `pages.go:1176` (`SettingsCSS`), `settings_test.go`, `config_summary_settings_test.go:40`, and `config-settings-ui.md:65`; serialized after `261224-refactor-split-dashboard-settings-panels` |
| risk.correctness | moderate | Standalone-IIFE helper extraction across 3 tier-routing modules plus CSS cascade order preservation and `nodeCard` fixture parity (`config_summary_settings_test.go:40`) |
| risk.fit | low | Follows established Wave 1 settings-bundle IIFE pattern and `//go:embed assets/dashboard-*.{js,css}` (`pages.go:29`); `pages.go:1176` is disjoint from Slot 1 (`pages.go:125,421`) |
| risk.test | moderate | Requires coordinated updates across Go unit tests, `//go:build browser` `TestCompactionSummarySettingsTranslationsAndRoleTitle`, and 8 Node test files |
| risk.security_or_contract | moderate | Retains `floating` (`L669`) in `dashboard-settings-tiers-inspector.js` so `allowlist.tsv:208,255` stay untouched; preserves `SettingsCSS` cascade and harness-name scan hygiene |

## Phases

### Phase 1: Mechanical split of Tier Routing JS (3) and `dashboard-settings.css` (1)

Out of scope: `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, `dashboard-settings-{rows,appearance,account-harness,voice}.js`, and non-`SettingsCSS` lines of `pages.go`.

1. Split the 3 Tier Routing JS files as standalone IIFEs exposing `window.WsTierGraphLayout` (`dashboard-settings-tiers-graph-layout.js`), `window.WsTierInspectorHelpers` (`dashboard-settings-tiers-inspector-helpers.js`), and `window.WsTierModelReach` (`dashboard-settings-tiers-model-reach.js`), and update `script_bundles.go:25–26`, `settings_test.go:141,190`, `config_summary_settings_test.go:40`, and the JS test harnesses listed in `## Decisions`. Keep `floating` inside `dashboard-settings-tiers-inspector.js` and both `nodeCard` and `window.WsTierGraph = {` inside `dashboard-settings-tiers-graph.js`.
2. Split `dashboard-settings.css` at `L715/L716` into `dashboard-settings.css` + `dashboard-settings-sections.css`, wire `get("dashboard-settings-sections.css")` immediately after `get("dashboard-settings.css")` in `SettingsCSS` (`pages.go:1176`), register the fragment map in `testdata/asset-source.cjs`, update the Go/JS test readers listed in `## Decisions`, and sync `ai-docs/manuals/config-settings-ui.md:65`.
3. Verify from `agents-plugin-tool/`:
   - All 8 resulting files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes (`! grep -l $'\r' internal/wsdashboard/assets/dashboard-settings-tiers-{graph,graph-layout,inspector,inspector-helpers,model,model-reach}.js internal/wsdashboard/assets/dashboard-settings{,-sections}.css`).
   - `git diff -- internal/frontendcontract/testdata/allowlist.tsv ':(top).gitattributes'` is empty.
   - Run `go test -count=1 ./internal/frontendcontract/...`, `go test -count=1 -run 'TestSettings|TestTierRouting' ./internal/wsdashboard`, `go test -tags browser -count=1 -run TestCompactionSummarySettingsTranslationsAndRoleTitle ./internal/wsdashboard`, and `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`.
   - Run `node --test` on `internal/wsdashboard/testdata/tier-routing-model.test.cjs`, `internal/wsdashboard/testdata/tier-routing-bundle-ops.test.cjs`, `internal/wsdashboard/testdata/tier-routing-ui.test.cjs`, `internal/wsdashboard/frontend-choices-refresh.test.js`, `internal/wsdashboard/frontend-settings.test.js`, `internal/wsdashboard/frontend-settings-nav.test.js`, `internal/wsdashboard/frontend-settings-search.test.js`, `internal/wsdashboard/testdata/settings-multiline-row.test.cjs`.

### Result (10e2b47d) - 2026-12-24

- Split the 4 oversized dashboard settings files into 8 LF-only files `<= 30,720 B` (`T0 transparent`, `CR=0`, zero edits to `internal/frontendcontract/testdata/allowlist.tsv` or `.gitattributes`):
  - `dashboard-settings-tiers-graph-layout.js`: `29,526 B` (standalone IIFE exposing `window.WsTierGraphLayout`)
  - `dashboard-settings-tiers-graph.js`: `28,382 B` (retains `nodeCard` and `window.WsTierGraph = {`)
  - `dashboard-settings-tiers-inspector-helpers.js`: `24,335 B` (standalone IIFE exposing `window.WsTierInspectorHelpers` with `setRebuilding`/`beginCollect`/`endCollect`/`disposePanel`)
  - `dashboard-settings-tiers-inspector.js`: `20,719 B` (retains `floating()` for `allowlist.tsv:208,255`)
  - `dashboard-settings-tiers-model-reach.js`: `19,764 B` (standalone IIFE factory `window.WsTierModelReach.create(core)`, zero module-eval dependency on `window.WsTierModel`)
  - `dashboard-settings-tiers-model.js`: `25,329 B`
  - `dashboard-settings.css`: `24,085 B` (`L1–715`)
  - `dashboard-settings-sections.css`: `18,922 B` (`L716–1340`, exact concatenated SHA-256 match with base `dashboard-settings.css`)
- Updated `script_bundles.go:25-26`, `pages.go:1183` (`SettingsCSS` only), `settings_test.go`, `config_summary_settings_test.go:40`, `testdata/asset-source.cjs`, `testdata/tier-routing-ui-harness.cjs`, `testdata/tier-routing-model.test.cjs`, `testdata/tier-routing-bundle-ops.test.cjs`, `frontend-choices-refresh.test.js`, `frontend-settings.test.js:1256,2982`, `frontend-settings-nav.test.js`, `frontend-settings-search.test.js`, and `ai-docs/manuals/config-settings-ui.md:65`.
- Verification on `10e2b47d388766cc27bde0f60369edd2f3006036`:
  - Size/CR/guard checks passed (all 8 files `<= 30,720 B`, `CR=0`, `allowlist.tsv` and `.gitattributes` clean).
  - Node tests: `302/302` passed across all 8 listed suites (including `frontend-settings.test.js` `43/43` after adding `model-reach` and `graph-layout` to the dynamic loader at `L2982`).
  - Go tests (`exec_tartar-stardust-easel`): `./internal/frontendcontract/...` (`ok`, 6.965s), `-run 'TestSettings|TestTierRouting' ./internal/wsdashboard` (`ok`, 10.723s), `-tags browser -run TestCompactionSummarySettingsTranslationsAndRoleTitle ./internal/wsdashboard` (`ok`, 2.648s), `-run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` (`ok`, 3.436s).
- Full 4-lens read-only review (`review_scope: full`, clamped to `:medium`, range `26e501b0057918fceccde96c431a67ae5823814d..10e2b47d388766cc27bde0f60369edd2f3006036`): all 4 lenses (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) returned `clean` with receipts recorded and no escalation signals. 4 minor non-blocking notes recorded in review artifacts (`5563093c-01-findings.md`, `a9a02547-01-findings.md`).


## Resolution (2026-12-24)

Split all 4 oversized dashboard settings tier-routing JS and CSS files into 8 LF-only files <= 30,720 B with T0 transparent parity, all Go/Node/browser tests green, and clean 4-lens read-only review.
