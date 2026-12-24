---
title: "대시보드 설정 패널 JS 4종(rows·appearance·account-harness·voice) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2B parallel lane (dashboard-settings panels JS; zero pages.go edits)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1099a9f8fb5bd768
sage-review-completeness-reviewed: 1099a9f8fb5bd768
completed: 2026-12-24
---

# Split Wave 2 Oversized Dashboard Settings Panel Scripts (`dashboard-settings-{rows,appearance,account-harness,voice}.js`) `<= 30 KiB`

## Background

Four production dashboard settings panel scripts under `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only, zero `allowlist.tsv` rows):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-rows.js` (`45,124 B`, `971` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-appearance.js` (`42,829 B`, `1,117` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js` (`40,214 B`, `857` lines)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-voice.js` (`40,129 B`, `998` lines)

All four files live exclusively in `dashboardSettingsScriptFiles` (`agents-plugin-tool/internal/wsdashboard/script_bundles.go:26`) and are embedded via the existing glob `assets/dashboard-*.js` (`pages.go:29`) with **zero `pages.go` edits**, **zero Go `mustAsset` references**, and **zero `allowlist.tsv` entries**. Under Owner decisions `(6927)=a` and `(6928)=a`, this ticket splits them into 8 standalone-IIFE scripts `<= 30 KiB` (`<= 30,720 B`) so this lane runs fully in parallel with `pages.go` asset slots.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change splits preserving every `window.WsSettings*` public API, DOM rendering, event handling, and settings-row behavior verbatim.
- **Standalone IIFE per split file (`\n;\n` join safety):** `script_bundles.go:156` / `pages.go:1177` joins `dashboardSettingsScriptFiles` with `"\n;\n"`. A naive mid-IIFE slice breaks syntax and closure scope. Follow the existing repository convention established by `dashboard-settings-tiers-bundle-modal-{controls,render}.js` (`script_bundles.go:25–26`):
  - Name each extracted helper `<base>-<role>.js` and list it immediately **before** `<base>.js` in `dashboardSettingsScriptFiles` (`script_bundles.go:26`).
  - Wrap every split file in its own `(function () { "use strict"; ... })();` IIFE publishing its helper surface on `window.<ParentNS><Role>` (e.g., `window.WsSettingsRowsControls`, `window.WsSettingsAppearanceControls`, `window.WsSettingsAccountHarnessRender`, `window.WsSettingsVoiceModal`), consumed by `<base>.js`.
  - Keep original filenames on the coordinator/entry parts (retaining each file's `create()` return block and `window.WsSettings*` export footer: `rows.js:925–971`, `appearance.js:1085–1117`, `account-harness.js:830–857`, `voice.js:965–998`) so existing public namespaces (`window.WsSettingsRows`, `window.WsSettingsAppearance`, `window.WsSettingsAccountHarness`, `window.WsSettingsVoice`), standalone test entrypoints (`computeEffectiveVoiceConfig` defined at `voice.js:41` and exported at `L993–996`, loaded by `frontend-settings-voice.test.js:429,721,927`), and `< 40960` B / LF file guards (`frontend-settings-account-rework.test.js:1810` size check; `frontend-harness-binary-picker.test.js:474,486,493–494` size + no-`\r\n` check) stay intact.
- **Exact 8-file cohesive split layout** (baseline line ranges and UTF-8 byte counts verified on `develop @ d593496c5a29`; every resulting file `<= 30,720 B` including its IIFE wrapper and export wiring):
  1. `dashboard-settings-rows.js` (`45,124 B`, `971 L`) -> 2 files:
     - `dashboard-settings-rows-controls.js` (`L496–924` `function scalarControl` and row control helpers extracted out of `L496–971` `21,329 B` + IIFE wrapper `<= 30,720 B`, keeping `create()` return, `sessionHarness`, and `window.WsSettingsRows` `L925–971` in `dashboard-settings-rows.js`; loaded immediately before `dashboard-settings-rows.js` in `script_bundles.go:26`).
     - `dashboard-settings-rows.js` (`L1–495` `23,795 B` + `L925–971` coordinator footer/wiring `<= 30,720 B`).
     - Direct JS test readers to update to load `dashboard-settings-rows-controls.js` immediately before `dashboard-settings-rows.js` (in `vm.runInNewContext` harnesses): `frontend-settings.test.js:159,330,593,1296,1392,1890,2011,2426`, `frontend-settings-search.test.js:518`, `frontend-settings-section.test.js:80`, `frontend-compaction-widget.test.js:773`, `testdata/settings-session-harness.test.cjs:8,57`, `testdata/tier-routing-ui.test.cjs:55,93,134,286,5848`, `testdata/settings-workflow-mode.test.cjs:15`, `testdata/settings-multiline-row.test.cjs:11,227` (note: `testdata/computer-use.browser.cjs:152` is comment-only and exercises `/settings` over HTTP).
  2. `dashboard-settings-appearance.js` (`42,829 B`, `1,117 L`) -> 2 files:
     - `dashboard-settings-appearance-controls.js` (`L548–1084` starting at `function renderDropdown` extracted from `L548–1117` `21,878 B` + IIFE wrapper `<= 30,720 B`; keeping `destroy()`/`return`/`window.WsSettingsAppearance` `L1085–1117` in `dashboard-settings-appearance.js`).
     - `dashboard-settings-appearance.js` (`L1–547` `20,951 B` + `L1085–1117` coordinator footer/wiring `<= 30,720 B`; keeps `window.WsSettingsAppearance`).
     - Direct JS test reader: `frontend-settings-search.test.js:517`.
  3. `dashboard-settings-account-harness.js` (`40,214 B`, `857 L`) -> 2 files:
     - `dashboard-settings-account-harness-render.js` (`L531–829` starting at `// authItem: probed provider...` -> `function renderHarnessBlock` `L532`, extracted from `L531–857` `17,904 B` + IIFE wrapper `<= 30,720 B`; keeping `return`/`window.WsSettingsAccountHarness` `L830–857` in `dashboard-settings-account-harness.js`).
     - `dashboard-settings-account-harness.js` (`L1–530` `22,310 B` + `L830–857` coordinator footer/wiring `<= 30,720 B`; keeps `window.WsSettingsAccountHarness` and satisfies `< 40960` B check in `frontend-settings-account-rework.test.js:1810` and `< 40960` B + no-`\r\n` check in `frontend-harness-binary-picker.test.js:474,486,493–494`).
     - Direct JS test readers: `frontend-settings-account-rework.test.js:364,769,784,1810`, `frontend-harness-binary-picker.test.js:222,470–476,483–495` (switch the `:470–475` bundle-order lookup from `pages.go` to `script_bundles.go` or `testdata/pages-source.cjs` so it verifies `dashboard-settings-account-harness-render.js` precedes `dashboard-settings-account-harness.js`, keep `:476` `const harnessBinaryPickerModule` check on `pages.go`, and add `dashboard-settings-account-harness-render.js` to the `:483–495` `< 40960` B / LF loop), `frontend-choices-refresh.test.js:293`.
  4. `dashboard-settings-voice.js` (`40,129 B`, `998 L`) -> 2 files:
     - `dashboard-settings-voice-modal.js` (`L637–964` starting at `// --- OpenRouter (Voice) modal ---` -> `function closeOpenRouterModal` `L638`, extracted from `L637–998` `14,716 B` + IIFE wrapper `<= 30,720 B`; keeping `return`/`window.WsSettingsVoice` `L965–998` in `dashboard-settings-voice.js`).
     - `dashboard-settings-voice.js` (`L1–636` `25,413 B` + `L965–998` coordinator footer/wiring `<= 30,720 B`; keeps `window.WsSettingsVoice` and `computeEffectiveVoiceConfig` `L41,993–996` so standalone runs in `frontend-settings-voice.test.js:429,721,927` need zero extra modal loading unless exercised).
     - Direct JS test readers: `frontend-settings-voice.test.js:306,429,721,868,927`, `frontend-settings-account-rework.test.js:372,776,787,792`.
- **Rejected alternatives:**
  - Changing `dashboardJoinedScript` separator semantics in `pages.go` / `script_bundles.go` to join raw mid-IIFE fragments without `"\n;\n"` was rejected because it complicates bundle assembly and breaks standalone `vm.runInNewContext` test harnesses.
  - Bundling the 3 Tier Routing JS files and `dashboard-settings.css` into this ticket was deferred to `261224-refactor-split-dashboard-settings-tiers-and-css` so this 4-file lane avoids `pages.go` and `settings_test.go` completely.

## Constraints

- `T0 transparent`: zero settings catalog, config key, i18n, UI layout, or runtime behavior changes.
- Every resulting JS file (all 8 files) must measure `<= 30,720 B` (`30 KiB`) and remain LF-only (zero `\r`).
- Zero edits to `agents-plugin-tool/internal/wsdashboard/pages.go`, `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, or config manifests.
- Only `agents-plugin-tool/internal/wsdashboard/script_bundles.go:26` (`dashboardSettingsScriptFiles`) is edited on the Go side.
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

- `261224-refactor-split-dashboard-settings-assets` (2026-12-24, commit `0dccf319`): "Use standalone WsSettingsSections and WsSettingsRender factories with no DOM work at module evaluation; register both helpers immediately before dashboard-settings.js only in dashboardSettingsScriptFiles." — bearing: supports
- `261224-refactor-split-dashboard-settings-assets` (2026-12-24, commit `04c6e1cd`): "T0 transparent internal refactor; zero edits to pages.go, allowlist.tsv, .gitattributes, dashboard-settings-tiers*.js, dashboard-settings.js, or CSS files." — bearing: supports
- `261224-refactor-split-dashboard-rail-overview-usage-assets` (2026-12-24, commit `e57f606b`): "T0 transparent verbatim mechanical split under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a) with zero allowlist.tsv edits." — bearing: supports
- `261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui` (2026-12-23, commit `f6142154`): "Built workflow-mode-ui-classic.mjs as a single classic IIFE entry exposing window.WsWorkflowModeUI in dashboardSettingsScriptFiles before settings/tiers." — bearing: constrains
- `c8db1e12` (2026-12-18, commit): "Relocated agent.disabled_harnesses controls from Account to the top of the virtual adapters section while retaining catalog metadata under Account." — bearing: constrains
- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Target <= 30 KiB per resulting file; every split is a T0 transparent behavior-preserving mechanical split." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 settings panel JS assets split into 8 standalone-IIFE files plus `script_bundles.go:26` and up to 12 direct JS test readers |
| scope.surface | internal | Internal bundle-private `window.WsSettings*` helper IIFEs joined via `dashboardSettingsScriptFiles`; existing public `window.WsSettings{Rows,Appearance,AccountHarness,Voice}` APIs unchanged |
| scope.new_public_symbol | no | Public `window.WsSettings*` entrypoints and `computeEffectiveVoiceConfig` remain unchanged; extracted helpers are internal settings-bundle bridges |
| scope.new_type_contract | no | Zero config key, settings catalog, DOM/CSS, i18n, or HTTP API contract changes |
| scope.test_surface | existing | Updates existing direct JS test readers (12 files) and runs existing `internal/frontendcontract`, `internal/wsdashboard`, and `internal/wsagent` Go tests |
| complexity.reuse_points | confirmed | Directly follows `dashboard-settings-tiers-bundle-modal-{controls,render}.js` (`script_bundles.go:25-26`) and Wave 1 `261224-refactor-split-dashboard-settings-assets` standalone-IIFE factory pattern |
| complexity.side_effect_risk | moderate | Touches shared `script_bundles.go:26` and splits 4 closure-scoped panel scripts across standalone IIFEs plus 12 JS test harnesses; zero `pages.go` or `allowlist.tsv` edits |
| risk.correctness | moderate | Standalone-IIFE extraction must preserve closure state, callbacks, and coordinator export footers (`rows.js:925-971`, `appearance.js:1085-1117`, `account-harness.js:830-857`, `voice.js:965-998`) |
| risk.fit | low | Matches established Wave 1 settings-bundle IIFE factory convention and `//go:embed assets/dashboard-*.js` (`pages.go:29`) |
| risk.test | moderate | 12 direct `vm.runInNewContext`/`fs.readFileSync` JS test harnesses must load extracted helpers before parent scripts while keeping `voice.js` standalone runs working |
| risk.security_or_contract | low | T0 transparent internal split; zero `pages.go`, `allowlist.tsv`, `.gitattributes`, config manifest, or harness-name scan changes |

## Phases

### Phase 1: Mechanical standalone-IIFE split of 4 dashboard settings panel scripts

Out of scope: `dashboard-settings-tiers-*.js`, `dashboard-settings.css`, `pages.go`, `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, and config manifests.

1. Split each of the 4 files in `agents-plugin-tool/internal/wsdashboard/assets/` into two standalone IIFEs using the `window.<ParentNS><Role>` pattern from `dashboard-settings-tiers-bundle-modal-{controls,render}.js`, register each new `<base>-<role>.js` immediately before `<base>.js` in `dashboardSettingsScriptFiles` (`internal/wsdashboard/script_bundles.go:26`), and update the affected JS test harnesses listed in `## Decisions` so every test loads the helper before its parent script.
2. Verify from `agents-plugin-tool/`:
   - All 8 resulting `dashboard-settings-{rows,appearance,account-harness,voice}*.js` files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes (`! grep -l $'\r' internal/wsdashboard/assets/dashboard-settings-{rows,appearance,account-harness,voice}*.js`).
   - `git diff -- internal/wsdashboard/pages.go internal/frontendcontract/testdata/allowlist.tsv ':(top).gitattributes'` is empty.
   - Run `node --test` on all affected JS tests (`internal/wsdashboard/frontend-settings.test.js`, `internal/wsdashboard/frontend-settings-search.test.js`, `internal/wsdashboard/frontend-settings-section.test.js`, `internal/wsdashboard/frontend-compaction-widget.test.js`, `internal/wsdashboard/frontend-settings-account-rework.test.js`, `internal/wsdashboard/frontend-harness-binary-picker.test.js`, `internal/wsdashboard/frontend-choices-refresh.test.js`, `internal/wsdashboard/frontend-settings-voice.test.js`, `internal/wsdashboard/testdata/settings-session-harness.test.cjs`, `internal/wsdashboard/testdata/tier-routing-ui.test.cjs`, `internal/wsdashboard/testdata/settings-workflow-mode.test.cjs`, `internal/wsdashboard/testdata/settings-multiline-row.test.cjs`).
   - Run `go test -count=1 ./internal/frontendcontract/...` and `go test -count=1 -run 'TestSettings|TestTierRouting' ./internal/wsdashboard`.
   - Run `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`.

### Result (d34d3c9b) - 2026-12-24

- **Landed (`537fb76137376b773907bafe0f1262ee0c246d38..d34d3c9b2f5fad79bd9d6297be35eb6f4d694b01`):**
  - Mechanically split all 4 oversized dashboard settings panel scripts into 8 standalone-IIFE files (`<= 30,720 B`, LF-only `CR=0`), keeping original filenames and `window.WsSettings*` public export footers (including `computeEffectiveVoiceConfig` in `dashboard-settings-voice.js`):
    - `dashboard-settings-rows-controls.js` (`21,326 B`, `482 L`, `CR=0`) + `dashboard-settings-rows.js` (`26,733 B`, `577 L`, `CR=0`) via `window.WsSettingsRowsControls`
    - `dashboard-settings-appearance-controls.js` (`23,221 B`, `590 L`, `CR=0`) + `dashboard-settings-appearance.js` (`22,788 B`, `606 L`, `CR=0`) via `window.WsSettingsAppearanceControls`
    - `dashboard-settings-account-harness-render.js` (`17,061 B`, `300 L`, `CR=0`) + `dashboard-settings-account-harness.js` (`25,484 B`, `588 L`, `CR=0`) via `window.WsSettingsAccountHarnessRender`
    - `dashboard-settings-voice-modal.js` (`13,516 B`, `331 L`, `CR=0`) + `dashboard-settings-voice.js` (`29,378 B`, `751 L`, `CR=0`) via `window.WsSettingsVoiceModal`
  - Registered each extracted helper immediately before its coordinator in `dashboardSettingsScriptFiles` (`agents-plugin-tool/internal/wsdashboard/script_bundles.go:26`), with zero edits to `pages.go`, `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, or config manifests.
  - Updated all 12 direct JS test harnesses (`frontend-settings.test.js` including `mountCompanionLevel`, `frontend-settings-search.test.js`, `frontend-settings-section.test.js`, `frontend-compaction-widget.test.js`, `frontend-settings-account-rework.test.js`, `frontend-harness-binary-picker.test.js`, `frontend-choices-refresh.test.js`, `frontend-settings-voice.test.js`, `testdata/settings-session-harness.test.cjs`, `testdata/tier-routing-ui.test.cjs`, `testdata/settings-workflow-mode.test.cjs`, `testdata/settings-multiline-row.test.cjs`).
- **Verification:**
  - Byte-size (`<= 30,720 B`), LF-only (`CR=0`), `node --check`, and untouched-file diff checks (`pages.go`, `allowlist.tsv`, `.gitattributes`): pass.
  - `node --test` on all 12 affected JS tests + `frontend-settings-bundle.test.js`: 334/334 pass (0 fail, 0 skipped).
  - `node --test` on 9 additional settings JS tests: 84/84 pass (0 fail, 0 skipped).
  - `go test -count=1 ./internal/frontendcontract/...`: pass (`9.746s`).
  - `go test -count=1 -run 'TestSettings|TestTierRouting' ./internal/wsdashboard`: pass (`18.252s`).
  - `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: pass (`3.403s`).
  - Full 4-lens `:large` review (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) over `537fb76137376b773907bafe0f1262ee0c246d38..d34d3c9b2f5fad79bd9d6297be35eb6f4d694b01`: all 4 clean (`Remaining: none`), zero escalations.
- **Decisions:**
  - Confirmed `T0 transparent` pure mechanical standalone-IIFE split with zero behavior, catalog, i18n, CSS, or `pages.go` changes; also updated `mountCompanionLevel` in `frontend-settings.test.js` (dynamic `dashboard-${name}.js` loader) to load `settings-rows-controls` before `settings-rows`.



## Resolution (2026-12-24)

All 4 oversized dashboard settings panel scripts split into 8 standalone-IIFE files <= 30 KiB (LF-only), verified with Node/Go tests and full 4-lens large review.
