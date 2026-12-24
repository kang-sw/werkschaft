---
title: Wave 2 대시보드 보이스·온보딩 IIFE JS 4종 기계적 분할 (voice-ptt·voice·onboarding·onboarding-vrm)
blocked-by:
  - 261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d034e83da9ea114d
sage-review-completeness-reviewed: d034e83da9ea114d
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Voice & Onboarding IIFE JS (`voice-ptt`, `voice`, `onboarding`, `onboarding-vrm`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four oversized first-party standalone-IIFE scripts inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go`, joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`55acc5889b`) and are all LF-only (0 CR bytes, trailing LF). All four appear **exclusively** in `dashboardScriptFiles` (`pages.go:217,218,229,234`, `""`-joined; **0 hits** in `script_bundles.go` standalone slices, `frame_assets.go`, or `companion_rig_studio.go`), and `dashboardScriptFiles` is registered as one assembled unit in `wsdashboard.ScriptBundles()` (`script_bundles.go:58`, parsed assembled by `internal/frontendcontract/checker_test.go:42-66`), so verbatim `""`-joined cuts preserve exact byte parity (`cmp`), zero runtime diff, and **zero `allowlist.tsv` edits**:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js` (`38,053 B`, `742` lines, UTF-8, LF-only, IIFE `L2..742` publishing `window.WsVoicePTT` at `L721`, `pages.go:217`).
   - `allowlist.tsv` rows (3 total, all inside `createSpanController` `L68..342`): `:97` `raf` (`createSpanController.onViewport` `L115`), `:212` `scroll-listener` (`createSpanController.trackViewport` `L121`), `:257` `scroll-listener-read` (`createSpanController.measureCapsule` `L88..111`).
   - Verified verbatim seam: `L1..342` (`16,521 B`, keeping all 3 allowlist sites in `dashboard-voice-ptt.js`) + `L343..742` (`21,532 B`, starting before `function attachSpacebarPTT(opts)` `L344`) = `38,053 B`.
   - Order guard: `frontend-voice-meeting.test.js:303` asserts `"dashboard-voice-ptt.js"` precedes `"dashboard-voice-meeting.js"` in `pages.go`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js` (`40,737 B`, `655` lines, ASCII, LF-only, IIFE `L2..655` publishing `window.WsVoiceInput` at `L637`, `pages.go:218`; 0 `allowlist.tsv` rows).
   - Verified verbatim seam: `L1..342` (`21,456 B`, through `discoverCapabilities` `}`) + `L343..655` (`19,281 B`, starting at `function createController(opts)` `L343`) = `40,737 B`.
   - Order & size/line-count guards: `frontend-voice-shared-inputs.test.js:295` asserts `"dashboard-voice.js"` precedes `"dashboard-voice-field.js"` (`pages.go:219`); `frontend-voice-phase5.test.js:235-236` and `frontend-voice-input-badge.test.js:699-707` assert `dashboard-voice.js` stays `< 40,960 B` and `< 1,019` lines.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-vrm.js` (`39,122 B`, `834` lines, UTF-8, LF-only, IIFE `L20..834` publishing `NS.vrm` at `L830-833`, `pages.go:229`; 0 `allowlist.tsv` rows).
   - Verified verbatim seam: `L1..422` (`21,179 B`) + `L423..834` (`17,943 B`, starting at `// setLevel` comment `L423`) = `39,122 B`.
   - Guards: `companion_config_test.go:244` (`TestHomeCompanionAgentStrings`) scans `"js.[a-z0-9_.]+"` keys via `dashboardTestAsset("dashboard-onboarding-vrm.js")` (which reads a single file via `pages_script_map.go:47` default fallthrough and must read both parts); `testdata/onboarding.test.cjs:747,752,764`, `testdata/onboarding-companion.test.cjs:533`, `testdata/onboarding-weather.test.cjs:105`, and `frontend-vrm-discovery.test.js:44,92` load/audit `dashboard-onboarding-vrm.js`.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js` (`40,698 B`, `901` lines, UTF-8, LF-only, IIFE `L6..901` publishing `NS.*` and calling `boot()` at `L881..900`, `pages.go:234`; 0 `allowlist.tsv` rows).
   - Verified verbatim seam: `L1..443` (`20,523 B`, ending after `P.visibility` `};` at `L443`, correcting the draft's mid-method `L440/L441` cut) + `L444..901` (`20,175 B`, starting before `P.disposePage0` `L445`) = `40,698 B`.
   - Go & Node guards: `config_workflow_mode_test.go:137-151` reads `var CHAPTERS = [...]` (`L21-29`, preserved in Part 1 `dashboard-onboarding.js`); `workflow_mode_ui_asset_test.go:81-86` checks `workflowModeUIModule` precedes `dashboard-onboarding-tiers.js` and `dashboard-onboarding.js` in `dashboardScriptFiles`; `testdata/onboarding.test.cjs:763-764` asserts `tiers`, `harness`, `workflow`, `vrm`, `tour`, `routing`, `advanced` load before `dashboard-onboarding.js` in `pages.go`.

**Order, embed, sourcemap & scan invariants:**
- `pages.go:29` (`//go:embed ... assets/dashboard-*.js ...`) automatically embeds all 4 new `assets/dashboard-*.js` siblings with zero `//go:embed` edits.
- `asset_source_test.go:46` pins exact `dashboardScriptFiles` order; `jank_sourcemap_test.go:24-35` iterates `dashboardScriptFiles` dynamically (`TestScriptLineStartMetadata` compact source map is `478,305 B` at `55acc5889b` against the `500,000 B` cap at `jank_sourcemap_test.go:326`).
- `internal/wswhiteboard/board_popup_composer_test.go:70-71` reads `dashboard-voice-ptt.js` and `dashboard-voice.js` directly from `internal/wsdashboard/assets/` via `readDashboardVoiceAsset`.
- `internal/wsagent/harness_name_scan_test.go:230-235,349-352`: 0 hits — all 4 new filenames (`dashboard-voice-ptt-actions.js`, `dashboard-voice-controller.js`, `dashboard-onboarding-vrm-ui.js`, `dashboard-onboarding-render.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Pure mechanical verbatim intra-bundle JS split; assembled `dashboard.js` bytes and all voice PTT, voice controller, onboarding chapters, and onboarding VRM behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files verbatim into 2 adjacent LF-only fragments (`8` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`), registered immediately adjacent in `pages.go` (`dashboardScriptFiles`), `asset_source_test.go`, and `testdata/asset-source.cjs`.
- **`(7140)` (auto-confirmed technical) Concrete verbatim `""`-joined 2-way seams, zero `allowlist.tsv` churn, and exhaustive Go/Node test reader migration:**
  - **Verbatim `""`-joined cuts (over standalone IIFE rewrites):** Verified all 4 targets belong exclusively to `dashboardScriptFiles` (`pages.go:217,218,229,234`, `""`-joined, `0` hits in `"\n;\n"` bundles), matching established `dashboardScriptFiles` verbatim IIFE splits (`dashboard-jank-core.js`/`dashboard-jank.js`, `dashboard-leads.js`, `dashboard-ticketmap.js`) with byte-exact `cmp` parity and zero closure plumbing risk:
    - `dashboard-voice-ptt.js` (`L1..342`, `16,521 B`) + `dashboard-voice-ptt-actions.js` (`L343..742`, `21,532 B`, before `attachSpacebarPTT` `L344`) — keeps all 3 `allowlist.tsv` rows (`:97,:212,:257` inside `createSpanController`) in `dashboard-voice-ptt.js` (0 `allowlist.tsv` edits) and precedes `dashboard-voice-meeting.js`.
    - `dashboard-voice.js` (`L1..342`, `21,456 B`) + `dashboard-voice-controller.js` (`L343..655`, `19,281 B`, at `createController` `L343`) — both immediately precede `dashboard-voice-field.js` (`pages.go:219`, preserving `frontend-voice-shared-inputs.test.js:295`).
    - `dashboard-onboarding-vrm.js` (`L1..422`, `21,179 B`) + `dashboard-onboarding-vrm-ui.js` (`L423..834`, `17,943 B`, at `// setLevel` `L423`) — both precede `dashboard-onboarding.js` (`onboarding.test.cjs:764`).
    - `dashboard-onboarding.js` (`L1..443`, `20,523 B`, after `P.visibility` `};`, over the draft's invalid mid-method `L440/L441` cut) + `dashboard-onboarding-render.js` (`L444..901`, `20,175 B`, before `P.disposePage0` `L445`) — keeps `CHAPTERS` (`L21-29`) in `dashboard-onboarding.js` (0 edits to `config_workflow_mode_test.go:137-151`) and preserves `workflow_mode_ui_asset_test.go:83` & `onboarding.test.cjs:764`.
  - **Exhaustive reader migration:** Register all 4 logical keys in `testdata/asset-source.cjs:39`; update `companion_config_test.go:244` (`TestHomeCompanionAgentStrings`) to scan both `dashboard-onboarding-vrm.js` and `dashboard-onboarding-vrm-ui.js`; update `internal/wswhiteboard/board_popup_composer_test.go:70-71` to concatenate each voice pair; update `testdata/onboarding-fake-dom.cjs` (`load()` via `readAssetSource` so `ONBOARDING_FILES` and `frontend-vrm-discovery.test.js:44,92` load assembled fragments while keeping per-file byte checks in `onboarding.test.cjs:746-752`, `onboarding-companion.test.cjs:533`, and `onboarding-weather.test.cjs:105` covering both physical parts); migrate all 10 raw Node voice/capsule/desktop-caps readers (`frontend-voice.test.js`, `frontend-voice-phase3.test.js`, `frontend-voice-phase5.test.js`, `frontend-voice-chunked.test.js`, `frontend-voice-input-badge.test.js`, `frontend-voice-meeting.test.js`, `frontend-voice-shared-inputs.test.js`, `frontend-companion-input-wiring.test.js`, `testdata/capsules.test.cjs`, `testdata/desktop-caps.test.cjs`) to `readAssetSource('wsdashboard', ...)` for eval/regex checks while keeping physical per-file size/line guards checking each split file (`< 40,960 B` / `< 1,019` lines).
- **Serialized behind P2 (`standalone-dualaxis-iife-wave2`):** Blocked by `261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2` so `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` serialize cleanly.
- **Rejected:** Cutting `dashboard-onboarding.js` at `L440/L441` (inside `P.visibility`); rewriting single-axis `""`-joined IIFEs with unnecessary wrapper bridges; breaking `CHAPTERS` visibility for `config_workflow_mode_test.go:137-151`; violating `dashboard-voice.js` before `dashboard-voice-field.js` ordering; editing `allowlist.tsv`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): verbatim `""`-concatenated byte parity verified via `cmp` against pre-split originals for all 4 files.
- Every resulting `.js` file (all 8 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (all 3 rows `:97,:212,:257` stay in `dashboard-voice-ptt.js`; verify `go test ./internal/frontendcontract`).
- New filenames (`dashboard-voice-ptt-actions.js`, `dashboard-voice-controller.js`, `dashboard-onboarding-vrm-ui.js`, `dashboard-onboarding-render.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`); verify `TestCommonCodeHasNoHarnessNameBranch` with zero `harness_name_scan_test.go` edits.
- Do not modify `.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, or `config_workflow_mode_test.go`.
- Cited line numbers reflect baseline `55acc5889b`; rebase onto `develop` after `261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2` lands and locate insertion points in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` by filename/symbol.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-ptt.js` (modify) + `dashboard-voice-ptt-actions.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js` (modify) + `dashboard-voice-controller.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-vrm.js` (modify) + `dashboard-onboarding-vrm-ui.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding.js` (modify) + `dashboard-onboarding-render.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles` at `:217,218,229,234`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` order at `:46`)
- `agents-plugin-tool/internal/wsdashboard/companion_config_test.go` (`:244` `TestHomeCompanionAgentStrings` — read both `dashboard-onboarding-vrm.js` and `dashboard-onboarding-vrm-ui.js`)
- `agents-plugin-tool/internal/wswhiteboard/board_popup_composer_test.go` (`:70-71` — concat both parts for `dashboard-voice-ptt` and `dashboard-voice`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:39` `fragments` map for all 4 logical names)
- Direct raw Node test/harness readers (14 files):
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice.test.js` (`:8,9`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` (`:8,9`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase5.test.js` (`:109,110` eval via `readAssetSource`; extend `:235-236` `< 1,019` line guard to cover both `dashboard-voice.js` and `dashboard-voice-controller.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-chunked.test.js` (`:13,14`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-input-badge.test.js` (`:14,15,237` via `readAssetSource`; extend `:699-707` physical-file `< 40,960 B` and `< 1,019` line guards to cover both `dashboard-voice.js` and `dashboard-voice-controller.js`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-meeting.test.js` (`:301`; `:303` order guard preserved)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-shared-inputs.test.js` (`:13,14`; `:295` order guard preserved)
  - `agents-plugin-tool/internal/wsdashboard/frontend-companion-input-wiring.test.js` (`:193,194`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/capsules.test.cjs` (`:464,495`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/desktop-caps.test.cjs` (`:356`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-fake-dom.cjs` (`:14,448,453` — load via `readAssetSource` so `ONBOARDING_FILES` and `frontend-vrm-discovery.test.js:44,92` load assembled pairs cleanly)
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding.test.cjs` (`:746-752` — check both physical parts `< 40,960 B` and i18n/timer scans across all onboarding JS files; `:764` order check preserved)
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-companion.test.cjs` (`:533` — check both `dashboard-onboarding-vrm.js` and `dashboard-onboarding-vrm-ui.js` `< 40,960 B`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/onboarding-weather.test.cjs` (`:105` — check both `dashboard-onboarding-vrm.js` and `dashboard-onboarding-vrm-ui.js` for timers, `ctx.openSettings`, `< 40,960 B`, and 0 CR)
- Verified unchanged (no edits required): `config_workflow_mode_test.go`, `workflow_mode_ui_asset_test.go`, `jank_sourcemap_test.go`, `frontend-vrm-discovery.test.js` (served transparently once `onboarding-fake-dom.cjs` loads assembled fragments), `allowlist.tsv`, `harness_name_scan_test.go`.

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `1eca686f2c02` (2026-12-24, commit): "All fragments `<= 30,720 B`, LF-only, comment-attached at verified logical boundaries, concatenating byte-identically to pre-split HEAD with zero `allowlist.tsv` or `harness_name_scan_test.go` edits." — bearing: supports
- `261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2` (2026-12-24, Decisions): "Standalone IIFEs are required on `\"\\n;\\n\"` multi-axis bundles; `pages.go:29 //go:embed` already covers `assets/dashboard-*.js`." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 voice/onboarding IIFE assets split into 8 files plus pages.go, asset_source_test.go, 2 Go tests, testdata/asset-source.cjs, and 14 Node test/harness files |
| scope.surface | internal | Verbatim intra-bundle fragments inside dashboardScriptFiles; public WsVoicePTT, WsVoiceInput, and WsOnboarding APIs remain byte-for-byte identical |
| scope.new_public_symbol | no | Zero new global or exported symbols; concatenated IIFE bodies are byte-identical to pre-split originals |
| scope.new_type_contract | no | Zero HTTP, MCP, store, i18n, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, companion_config_test.go, board_popup_composer_test.go, testdata/asset-source.cjs, and 14 direct Node test/harness files |
| complexity.reuse_points | confirmed | Reuses established dashboardScriptFiles verbatim fragment split pattern (1eca686f2c02), pages.go#L29 assets/dashboard-*.js glob, and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | Touches shared pages.go dashboardScriptFiles order, asset_source_test.go, testdata/asset-source.cjs, cross-package wswhiteboard test, and 14 Node harnesses |
| risk.correctness | moderate | Preserving exact verbatim byte parity, dashboard-onboarding.js L443/L444 method boundary, CHAPTERS visibility, and pages.go voice/onboarding ordering assertions |
| risk.fit | low | Mechanical Wave 2 Bucket A split following settled dashboardScriptFiles verbatim pattern serialized behind 261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2 |
| risk.test | moderate | High direct Node reader fan-out (14 files) plus companion_config_test.go:244 i18n scan and wswhiteboard/board_popup_composer_test.go:70-71 cross-package asset reader |
| risk.security_or_contract | moderate | Preserves all 3 allowlist.tsv rows (:97,:212,:257) in dashboard-voice-ptt.js with zero allowlist edits, compact sourcemap <= 500,000 B (jank_sourcemap_test.go:326), and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split the 4 Dashboard Voice & Onboarding IIFE JS files into <= 30 KiB files

Before editing any file (after rebasing onto `261224-refactor-split-dashboard-standalone-dualaxis-iife-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for `cmp` byte-parity and untouched-file checks.

1. **Split all 4 JS files verbatim into `8` adjacent LF-only `<= 30,720 B` files per `(7140)`:**
   - `dashboard-voice-ptt.js` (`L1..342`, `16,521 B`) + `dashboard-voice-ptt-actions.js` (`L343..742`, `21,532 B`, before `attachSpacebarPTT` `L344`) — preserves `allowlist.tsv:97,212,257` in `dashboard-voice-ptt.js`.
   - `dashboard-voice.js` (`L1..342`, `21,456 B`) + `dashboard-voice-controller.js` (`L343..655`, `19,281 B`, at `createController` `L343`).
   - `dashboard-onboarding-vrm.js` (`L1..422`, `21,179 B`) + `dashboard-onboarding-vrm-ui.js` (`L423..834`, `17,943 B`, at `// setLevel` `L423`).
   - `dashboard-onboarding.js` (`L1..443`, `20,523 B`, after `P.visibility` `};`, keeping `CHAPTERS` `L21-29`) + `dashboard-onboarding-render.js` (`L444..901`, `20,175 B`, before `P.disposePage0` `L445`).
2. **Register new fragments and update Go tests (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert each Part 2 immediately after its Part 1 in `dashboardScriptFiles` (`dashboard-voice-ptt-actions.js` after `dashboard-voice-ptt.js`, `dashboard-voice-controller.js` after `dashboard-voice.js` and before `dashboard-voice-field.js`, `dashboard-onboarding-vrm-ui.js` after `dashboard-onboarding-vrm.js`, `dashboard-onboarding-render.js` after `dashboard-onboarding.js`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact 4 insertions in `TestDashboardAssetSourceAssembly` (`:46`).
   - `agents-plugin-tool/internal/wsdashboard/companion_config_test.go:244`: read both `dashboard-onboarding-vrm.js` and `dashboard-onboarding-vrm-ui.js` in `TestHomeCompanionAgentStrings`.
   - `agents-plugin-tool/internal/wswhiteboard/board_popup_composer_test.go:70-71`: concatenate `dashboard-voice-ptt.js` + `dashboard-voice-ptt-actions.js` and `dashboard-voice.js` + `dashboard-voice-controller.js`.
3. **Register in `testdata/asset-source.cjs:39` & migrate all 14 direct Node test/harness readers:**
   - Add all 4 logical keys to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-voice-ptt.js": ["dashboard-voice-ptt.js", "dashboard-voice-ptt-actions.js"]`
     - `"dashboard-voice.js": ["dashboard-voice.js", "dashboard-voice-controller.js"]`
     - `"dashboard-onboarding-vrm.js": ["dashboard-onboarding-vrm.js", "dashboard-onboarding-vrm-ui.js"]`
     - `"dashboard-onboarding.js": ["dashboard-onboarding.js", "dashboard-onboarding-render.js"]`
   - Migrate all 14 Node test/harness files listed in `## Affected Files` (`frontend-voice*.test.js`, `frontend-companion-input-wiring.test.js`, `testdata/capsules.test.cjs`, `testdata/desktop-caps.test.cjs`, `testdata/onboarding-fake-dom.cjs`, `testdata/onboarding.test.cjs`, `testdata/onboarding-companion.test.cjs`, `testdata/onboarding-weather.test.cjs`), ensuring eval/regex checks use `readAssetSource('wsdashboard', ...)` while physical-file budget/line/CR checks cover all split files.

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, syntax, and untouched-file guards** against `PRE_SPLIT_SHA`:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 8 `.js` files.
   - Verify exact byte parity (`cmp`) of `cat part1 part2` vs `git show "$PRE_SPLIT_SHA":<original>` for all 4 logical files, and `node --check` on each concatenated pair.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/config_workflow_mode_test.go`.
2. **Go suites** (`ws/exec.locked` for full/multi-package runs per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard ./internal/wswhiteboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSource|TestAssembleDashboardScriptsUTF16SourceMap|TestScriptLineStartMetadata|TestHomeCompanionAgentStrings|TestWorkflowMode|TestConfigWorkflowMode' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 -run TestBoardPopupComposer ./internal/wswhiteboard)`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node suites:**
   - `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-voice.test.js frontend-voice-phase3.test.js frontend-voice-phase5.test.js frontend-voice-chunked.test.js frontend-voice-input-badge.test.js frontend-voice-meeting.test.js frontend-voice-shared-inputs.test.js frontend-companion-input-wiring.test.js frontend-vrm-discovery.test.js testdata/capsules.test.cjs testdata/desktop-caps.test.cjs testdata/onboarding.test.cjs testdata/onboarding-companion.test.cjs testdata/onboarding-weather.test.cjs)`

### Result (4aad93fc3fb2) - 2026-12-24

- Split all 4 voice/onboarding IIFE assets verbatim (`T0`, byte-exact `cmp` parity vs `85496f627cd8a2decae4601760a3ad0d306830f2`, LF-only, 0 CR bytes, all 8 files `<= 30,720 B`):
  - `dashboard-voice-ptt.js` (`L1..342`, `16,521 B`) + `dashboard-voice-ptt-actions.js` (`L343..742`, `21,532 B`)
  - `dashboard-voice.js` (`L1..342`, `21,456 B`) + `dashboard-voice-controller.js` (`L343..655`, `19,281 B`)
  - `dashboard-onboarding-vrm.js` (`L1..422`, `21,179 B`) + `dashboard-onboarding-vrm-ui.js` (`L423..834`, `17,943 B`)
  - `dashboard-onboarding.js` (`L1..443`, `20,523 B`) + `dashboard-onboarding-render.js` (`L444..901`, `20,175 B`)
- Registered all 4 new fragments adjacently in `agents-plugin-tool/internal/wsdashboard/pages.go` (`:219,:220,:232,:237` baseline), `asset_source_test.go`, and `testdata/asset-source.cjs`.
- Migrated Go readers (`companion_config_test.go` `TestHomeCompanionAgentStrings`, `internal/wswhiteboard/board_popup_composer_test.go`) and all 14 Node test/harness files (`frontend-voice*.test.js`, `frontend-companion-input-wiring.test.js`, `testdata/capsules.test.cjs`, `testdata/desktop-caps.test.cjs`, `testdata/onboarding-fake-dom.cjs`, `testdata/onboarding.test.cjs`, `testdata/onboarding-companion.test.cjs`, `testdata/onboarding-weather.test.cjs`), keeping `testdata/onboarding.test.cjs`'s concatenated `js` scan list un-duplicated (`setInterval` count `=== 1`) and preserving raw disk byte-cap and CR checks in `testdata/onboarding-weather.test.cjs`.
- Zero edits to `.gitattributes`, `allowlist.tsv` (live rows `:97,:210,:255` remain inside `dashboard-voice-ptt.js` `L1..342`), `harness_name_scan_test.go`, or `config_workflow_mode_test.go` (`CHAPTERS` stays inside `dashboard-onboarding.js`).
- **Verification:**
  - Byte caps (`<= 30,720 B`), LF-only (0 CR), verbatim `cmp` parity vs `85496f627cd8a2decae4601760a3ad0d306830f2` + `node --check` on all 4 pairs: pass.
  - Untouched-file guard (`git diff --exit-code`): pass.
  - 14 Node test suites: 237/237 pass, 0 fail, 0 skipped (`389ms`).
  - `go vet ./internal/wsdashboard ./internal/wswhiteboard`: pass.
  - Focused Go tests: `wsdashboard` (`ok 6.268s`), `wswhiteboard` `TestBoardPopupComposer` (`ok 0.982s`), `frontendcontract` (`ok 6.357s`), `wsagent` `TestCommonCodeHasNoHarnessNameBranch` (`ok 2.863s`), `wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` (`ok 5.174s`).
  - Full `go test -count=1 -timeout 20m ./internal/wsdashboard`: `ok 906.589s` (prior default 10m run hit timeout at `602.136s` during `TestPlanUsageAgyTimeoutAndOversizeKeepPreviousValue`).
- **Review (`full`, clamped from `:large` to `:medium` matching worker tier):** All 4 read-only lenses (`correctness`, `fit`, `test`, `performance`) returned `clean` receipts over `85496f627cd8a2decae4601760a3ad0d306830f2..4aad93fc3fb25d6431b25b9282e939fc17927384`, zero Critical/Important, zero `escalation:` signals. Physical-glob and per-file JS parser tests (including `confirmation_test.go`, `//go:build browser`, audited statically) confirmed safe. 3 Minor follow-ups noted (`onboarding-fake-dom.cjs` unused `fs`/`path` imports; per-file vs combined size/line ceilings matching ticket instructions; Part 1-only `pages.go` index-order assertions backed by `asset_source_test.go:46`).


## Resolution (2026-12-24)

Split 4 dashboard voice/onboarding IIFE JS files verbatim into 8 LF-only <=30 KiB fragments (T0); migrated 2 Go and 14 Node test/harness readers; verified cmp parity, 237/237 Node tests, focused Go guards, full wsdashboard suite (906.589s), and 4 clean full-review receipts.
