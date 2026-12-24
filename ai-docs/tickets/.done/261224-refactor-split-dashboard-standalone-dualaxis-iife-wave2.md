---
title: Wave 2 대시보드 단독·다중축 IIFE JS 4종 기계적 분할 (terminal·memo·dump-collect·voice-native)
blocked-by:
  - 261224-refactor-split-dashboard-css-rem-wave2
  - 261224-refactor-split-companion-vrm-core-js-wave2
  - 261224-refactor-split-dashboard-settings-tiers-and-css
  - 261224-refactor-split-dashboard-mention-cardslead-iife-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-css-rem-wave2: "prerequisite (pages.go serialization)"
  261224-refactor-split-companion-vrm-core-js-wave2: "prerequisite (companion_rig_studio.go serialization for tri-axis dashboard-voice-native.js)"
  261224-refactor-split-dashboard-settings-tiers-and-css: "prerequisite (script_bundles.go:26 dashboardSettingsScriptFiles serialization)"
  261224-refactor-split-dashboard-mention-cardslead-iife-wave2: "prerequisite (pages.go:29 //go:embed & jank_sourcemap_test.go serialization)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e66ffe9684b2a9af
sage-review-completeness-reviewed: e66ffe9684b2a9af
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Standalone & Multi-Axis IIFE JS (`terminal.js`, `memo.js`, `dashboard-frontend-dump-collect.js`, `dashboard-voice-native.js`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four oversized first-party standalone/multi-axis IIFE scripts in `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`6a3d4c70c880`), have **0 `allowlist.tsv` rows**, and are LF-only (0 CR bytes). Isolating these four scripts in one dedicated ticket keeps `"\n;\n"` multi-axis join hazards, standalone `pages.go` / `frame_assets.go` loaders, and explicit `pages.go:29 //go:embed` additions cleanly separated from plain no-separator `dashboardScriptFiles` fragments:

1. `agents-plugin-tool/internal/wsdashboard/assets/terminal.js` (`39,646 B`, `895` lines, 0 CR bytes; single top-level IIFE `L1..895`; standalone script served via `TerminalScript` at `pages.go:1188` and `frame_assets.go:149,165`, inlined at `dashboard.tmpl:119`; 0 `allowlist.tsv` rows).
   - `L1..379` (`16,838 B`) holds constants, DOM/base64/emulator/theme/palette/font/size (`shows`, `fit`, `sendSize`, `later`), socket (`send`, `connect`, `retry`, `frame`, `ended`, `gone`, `status`), folded-line, and `initTermBody`; `L380..895` (`22,808 B`) holds `open`, `activate`, `holdSelection`, `guardViewport`, `start`, `stop`, `closing`, daemon `list`/`reconcile`/`create`, toolbar popover, and `window.WsTerm`.
   - **Embed hazard:** `pages.go:29 //go:embed` lists explicit `assets/terminal.js` (NOT a glob), so `assets/terminal-*.js` MUST be added to `pages.go:29` (same pattern as `(7101)`).
   - **VM slice readers:** `frontend-viewport-first-switch.test.js:17,506-515` (`extractFunc(termSrc, 'shows') + extractFunc(termSrc, 'activate')` with bare globals `emulator`, `start`, `mk`, `wsT`), `frontend-perf-switch-scroll.test.js:24,885-886` (pins 2-space-indented adjacent `var rgbCache = Object.create(null);` + `function rgb(color) { ... }`), `testdata/terminal-lifecycle.test.cjs:6,50`, `testdata/session-cache-frames.test.cjs:47-50` (`cacheSafe`/`create`), `testdata/session-load.test.cjs:7-8,21` (`list`), `testdata/confirmation.test.cjs:90` (`closing`) slice named function bodies out of assembled `terminal.js` source, so both IIFEs must preserve those exact function names, bare helper aliases inside `terminal.js`, and 2-space `rgbCache`/`rgb` adjacency in `terminal-helpers.js`.
2. `agents-plugin-tool/internal/wsdashboard/assets/memo.js` (`38,953 B`, `919` lines, 0 CR bytes; single top-level IIFE `(function (window) { ... })(window);` `L2..919`; standalone script served via `MemoScript` at `pages.go:1146` and `frame_assets.go:243`, inlined at `dashboard.tmpl:111`, tracked in `jank_sourcemap_test.go:184`; 0 `allowlist.tsv` rows).
   - `L1..214` (`7,980 B`) holds pure/top-level helpers (`layout`, `hasWord`, `setClass`, `safeHref`, `stripIndentCols`, `findTaskToken`, `toggleTaskItem`, `isTaskCheckedAt`, `normalizeTaskStates`, `appendFormatted`, `renderInlineTokens`, `KEYS_FULL`, `KEYS_SHORT`) and `L423..592` (`7,092 B`) holds the self-contained markdown renderer (`textLinks`, `applyQuote`, `renderMarkdown`), totaling `~15.1 KiB` raw (`~15.6 KiB` wrapped) vs `~23.9 KiB` remaining (`window.WsMemo` `{ layout, toggleTaskItem, mount }`, pickers, `toggleTask`, `fillMemoText`, `render`, `refit`, `request`/`reload`/`receive`/`change`/`sync`/`position`/`open`).
   - **Embed hazard:** `pages.go:29 //go:embed` lists explicit `assets/memo.js`, so `assets/memo-*.js` MUST be added to `pages.go:29`.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js` (`40,558 B`, `657` lines, 0 CR bytes; `var WsDumpCollect = (function () { ... })();` `L5..657`; **DUAL-AXIS**: registered in `dashboardScriptFiles` at `pages.go:61` with `""` join AND in `recoveryDumpScript` at `pages.go:1117` with **`"\n;\n"` join**; 0 `allowlist.tsv` rows).
   - `L298..570` (`13,505 B` raw) is the completely self-contained Companion diagnostics subsystem (`REDACTED`, `COMPANION_BUDGET_BYTES`, enum whitelists, `unavailable`..`cleanRecovery`, `companionByteSize`, `trimLayers`, `enforceCompanionBudget`, `companionOf(win, ctx)`), cleanly separating from `L1..297` (`20,516 B`: redaction/DOM/perf/assets/storage/health/ring probes) + `L571..657` (`6,537 B`: `ringErrors`, `collectAll`, return/export) = `27,053 B` raw (`~27.6 KiB` wrapped).
   - Note: `testdata/frontend-dump.test.cjs:11-16,60-65` evaluates `dashboard-frontend-dump-collect.js` in a window-less Node `vm` context (`globals = {}`, `window` is `undefined`) with tail `;this.C = WsDumpCollect;`, and `pages.go:1117` wraps `recoveryDumpScript` in an enclosing IIFE. Therefore the extracted sibling MUST be a lexical `var WsDumpCollectCompanion = (function () { ... })();` (matching `WsDumpZip` and `WsDumpCollect`, NOT `window.__WsDumpCollectCompanion`), receiving `{ toJson, attempt }` (since `L555..557` calls `attempt(...)` while `guard` is unused in `L298..570`), loaded immediately before `dashboard-frontend-dump-collect.js`.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-native.js` (`39,132 B`, `1,056` lines, 0 CR bytes; single top-level IIFE `L4..1056`; **TRI-AXIS** verified on HEAD: registered in `dashboardScriptFiles` at `pages.go:218` with `""` join, in `dashboardSettingsScriptFiles` at `script_bundles.go:26` with **`"\n;\n"` join** (`script_bundles.go:155-157`), AND in `companionRigStudioScriptFiles` at **`companion_rig_studio.go:27-30`** with **`"\n;\n"` join** (`companion_rig_studio.go:190-192`, `script_bundles.go:168`); 0 `allowlist.tsv` rows).
   - `L782..1022` (`10,251 B` raw) is the completely self-contained audio-ducking subsystem (`normalizePercent`, `duckToken`, `duckNoop`, `duckCall`, `createAudioDuck`, `createDuckGuard`, `ensureDuck`, `window.WsVoiceAudioDuck`), sharing **zero closure state** with `createNativeAdapter` (`L1..781`, `27,823 B`) + `ensureDefault`/`window.WsVoiceNative` (`L1023..1056`, `1,058 B`) = `28,881 B` raw (`~29.1 KiB` wrapped). **Auto-init invariant (`L1054`):** `L1054` calls `ensureDuck()` inside `if (typeof window !== "undefined" && typeof document !== "undefined" && !window.__wsVoiceNativeNoAuto)`, so that guarded `ensureDuck()` auto-init MUST move into `dashboard-voice-native-duck.js` while `dashboard-voice-native.js` retains only `ensureDefault()`.

**CRITICAL MULTI-AXIS LOADER & EMBED CONTRACTS:**
- Both `dashboard-frontend-dump-collect.js` (2 axes: `""` + `"\n;\n"`) and `dashboard-voice-native.js` (3 axes: `""` + `"\n;\n"` in settings + `"\n;\n"` in Rig Studio!) MUST split into **load-before-parent standalone IIFEs** (syntactically valid individually, joined with `"\n;\n"`, and joined with `""`) sharing internal helpers cleanly without leaking new public globals (`var WsDumpCollectCompanion = ...` for window-less VM / `recoveryDumpScript` IIFE compatibility; private `window.__Ws*` bridges only for browser-only `terminal.js`/`memo.js`).
- `terminal.js` and `memo.js` require explicit `pages.go:29 //go:embed` additions (`assets/terminal-*.js`, `assets/memo-*.js`), multi-part assembly in `pages.go:1146,1188` (`MemoScript`, `TerminalScript`), AND matching `memoParts`/`terminalParts` wiring in `frame_assets.go:165,243` (plus `jank_sourcemap_test.go:184` and `assets_id_heavy_test.go:46,56` parity). Note `internal/wslive/testdata/historical-summary/wsagent.json:121,134` is a historical fixture only and must NOT be modified.
- `internal/wsagent/harness_name_scan_test.go:294-318`: 0 hits — all 4 new filenames (`terminal-helpers.js`, `memo-markdown.js`, `dashboard-frontend-dump-collect-companion.js`, `dashboard-voice-native-duck.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Pure mechanical decomposition of standalone/multi-axis IIFE assets; served terminal, memo, recovery/dump collector, and native voice/audio-duck behavior and public window APIs (`window.WsTerm`, `window.WsMemo`, `WsDumpCollect`, `window.WsVoiceNative`, `window.WsVoiceAudioDuck`) remain identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files into 2 standalone IIFE files (`8` output `.js` files total), each strictly `<= 30,720 B` (`30 KiB`), LF-only, and syntactically valid individually, joined with `"\n;\n"`, and joined with `""`.
- **`(7133)` (auto-confirmed technical) Concrete standalone IIFE seams, tri-axis `dashboard-voice-native.js` registration, `pages.go:29` `//go:embed`, and `pages.go`/`frame_assets.go` parity:**
  - **`terminal.js` (`39,646 B`) -> `terminal-helpers.js` (`~17.3 KiB`) + `terminal.js` (`~23.3 KiB`):** Load-before-parent standalone IIFE `terminal-helpers.js` exposing `window.__WsTermHelpers` (constants, DOM/base64/emulator/theme/palette/font/size/socket/folded-line/body helpers `L1..379` wired to live state via explicit context/bridge, preserving 2-space indentation and adjacency of `var rgbCache = Object.create(null);` + `function rgb(color)` for `frontend-perf-switch-scroll.test.js:885`) ahead of `terminal.js` (`open`, `activate`, `holdSelection`, `guardViewport`, `start`, `stop`, `closing`, daemon `list`/`reconcile`/`create`, toolbar popover, `window.WsTerm`), binding bare local aliases (`var mk = H.mk, emulator = H.emulator, shows = H.shows, ...`) inside `terminal.js` so VM function-slice callers (`shows`, `activate`, `rgb`, `closing`, `list`, `cacheSafe`, `create`) keep working verbatim.
  - **`memo.js` (`38,953 B`) -> `memo-markdown.js` (`~15.6 KiB`) + `memo.js` (`~24.0 KiB`):** Load-before-parent standalone IIFE `memo-markdown.js` exposing `window.__WsMemoMarkdown` (`L1..214` pure/task/inline helpers + `L423..592` `textLinks`/`applyQuote`/`renderMarkdown`) ahead of `memo.js` (`window.WsMemo` `{ layout, toggleTaskItem, mount }`, pickers, `toggleTask`, `fillMemoText`, `render`, `refit`, `request`/`reload`/`receive`/`change`/`sync`/`position`/`open`).
  - **`dashboard-frontend-dump-collect.js` (`40,558 B`) -> `dashboard-frontend-dump-collect-companion.js` (`~14.0 KiB`) + `dashboard-frontend-dump-collect.js` (`~27.6 KiB`):** Load-before-parent standalone IIFE declaring `var WsDumpCollectCompanion = (function () { ... })();` (matching `WsDumpZip`/`WsDumpCollect` so window-less Node `vm` tests in `testdata/frontend-dump.test.cjs:13,60` and the `recoveryDumpScript` IIFE wrapper work with zero `window` dependency or leakage), extracting the self-contained Companion diagnostics block `L298..570` (`REDACTED`..`companionOf(win, ctx)`) receiving `{ toJson, attempt }` via call deps (over the draft's `L316/L317` cut, which split `REDACTED`/whitelists away from `unavailable`..`companionOf`), ahead of `dashboard-frontend-dump-collect.js` (`L1..297` + `L571..657`, `var WsDumpCollect = ...`).
  - **`dashboard-voice-native.js` (`39,132 B`) -> `dashboard-voice-native-duck.js` (`~10.8 KiB`) + `dashboard-voice-native.js` (`~29.1 KiB`):** Load-before-parent standalone IIFE extracting the completely state-disjoint audio-ducking subsystem `L782..1022` (`normalizePercent`..`createAudioDuck`..`createDuckGuard`..`ensureDuck`..`window.WsVoiceAudioDuck`) PLUS the guarded `if (typeof window !== "undefined" && typeof document !== "undefined" && !window.__wsVoiceNativeNoAuto) ensureDuck();` auto-init block from `L1054` (over the draft's `L396/L397` cut inside `createNativeAdapter`'s closure!), registered on ALL 3 axes: `pages.go:218` (`dashboardScriptFiles`), `script_bundles.go:26` (`dashboardSettingsScriptFiles`), and **`companion_rig_studio.go:27-30`** (`companionRigStudioScriptFiles`), while `dashboard-voice-native.js` retains only `ensureDefault()` in its auto-init block and `companion_rig_studio_test.go:339-350` (`TestCompanionRigStudioAudioDuckRelay`) verifies both `dashboard-voice-native-duck.js` and `dashboard-voice-native.js` are inlined.
  - **Embed & `pages.go` + `frame_assets.go` parity:** Add `assets/terminal-*.js` and `assets/memo-*.js` to `pages.go:29 //go:embed` (`assets/dashboard-*.js` already covers `dashboard-frontend-dump-collect-companion.js` and `dashboard-voice-native-duck.js`). Assemble `MemoScript` (`pages.go:1146`) and `TerminalScript` (`pages.go:1188`) with `"\n;\n"` join and wire matching `memoParts` (`frame_assets.go:243`) and `terminalParts` (`frame_assets.go:165`) so `d.FrameScriptFile`, `d.FrameTermFile`, `sm.FrameFiles`, and `sm.ResourceFiles` stay in exact sync. Add `261224-refactor-split-companion-vrm-core-js-wave2` to `blocked-by:` to explicitly serialize `companion_rig_studio.go`.
  - *Rejected:* Cutting `dashboard-voice-native.js` mid-closure at `L396/L397` or `dashboard-frontend-dump-collect.js` between constants (`L298..315`) and `unavailable` (`L317`); omitting `companion_rig_studio.go` for `dashboard-voice-native-duck.js`; leaving `frame_assets.go:165,243` single-part while splitting `pages.go:1146,1188`.
- **Rejected:** Raw mid-IIFE slicing on multi-axis `"\n;\n"` files; modifying `internal/wslive/testdata/historical-summary/wsagent.json`, `allowlist.tsv`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): mechanical split only — zero terminal, memo, recovery-dump, or voice-native/audio-duck behavior changes.
- Every modified and newly created `.js` file (all 8 files) must be strictly `<= 30,720 B` (`30 KiB`), LF-only (0 CR bytes), end with a terminating `;` + LF, and pass `node --check` individually, joined with `"\n;\n"`, and joined with `""`.
- New filenames (`terminal-helpers.js`, `memo-markdown.js`, `dashboard-frontend-dump-collect-companion.js`, `dashboard-voice-native-duck.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Preserve `testdata/frontend-dump.test.cjs:13,60-65` window-less VM and `;this.C = WsDumpCollect;` eval semantics, `testdata/jank-recorder.test.cjs:810,815` `terminal.js` resource-map entry, `ws_input_test.go:53-54` `MemoScript` check, and `companion_rig_studio_test.go:339-350` `TestCompanionRigStudioAudioDuckRelay` inlining check across both `dashboard-voice-native-duck.js` and `dashboard-voice-native.js`.
- Do not modify `allowlist.tsv`, `internal/wslive/testdata/historical-summary/wsagent.json`, or `.gitattributes`.
- Cited line numbers reflect baseline `6a3d4c70c880`; rebase onto `develop` after all 4 `blocked-by:` prerequisites land and locate insertion points in `pages.go`, `script_bundles.go`, `companion_rig_studio.go`, `frame_assets.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, and `testdata/asset-source.cjs` by filename/symbol rather than fixed line numbers.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/terminal-helpers.js` (add) + `terminal.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/memo-markdown.js` (add) + `memo.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect-companion.js` (add) + `dashboard-frontend-dump-collect.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice-native-duck.js` (add) + `dashboard-voice-native.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`:29` `//go:embed` for `assets/terminal-*.js` and `assets/memo-*.js`; `dashboardScriptFiles` `:61,218`; `recoveryDumpScript` `:1117`; `MemoScript` `:1146`; `TerminalScript` `:1188`; `memoParts` / `terminalParts` on `dashboardAssets`)
- `agents-plugin-tool/internal/wsdashboard/frame_assets.go` (`:165` `sm.ResourceFiles[d.FrameTermFile]` via `a.terminalParts` and `:243` `frameScriptGroups` via `a.memoParts`)
- `agents-plugin-tool/internal/wsdashboard/script_bundles.go` (`dashboardSettingsScriptFiles` at `:26` for `dashboard-voice-native-duck.js`)
- `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go` (`companionRigStudioScriptFiles` at `:27-30` for `dashboard-voice-native-duck.js`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` at `:46`)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (`:184` `TestFrameScriptSourceMapSubFiles` add `"memo-markdown.js"` before `"memo.js"`)
- Direct Go & browser-Go test readers (6 files):
  - `agents-plugin-tool/internal/wsdashboard/board_toolbar_browser_test.go` (`:119,168`)
  - `agents-plugin-tool/internal/wsdashboard/terminal_page_test.go` (`:44-60,87-97`)
  - `agents-plugin-tool/internal/wsdashboard/terminal_routes_test.go` (`:214-215` — check `terminal-helpers.js` + `terminal.js` for `WsNerdSymbols`)
  - `agents-plugin-tool/internal/wsdashboard/cards_test.go` (`:10-36` — include `terminal-helpers.js` in icon scan)
  - `agents-plugin-tool/internal/wsdashboard/assets_id_heavy_test.go` (`:46-56` — include `memo-markdown.js` in asset-identity inputs)
  - `agents-plugin-tool/internal/wsdashboard/companion_rig_studio_test.go` (`:339-350` — assert both `dashboard-voice-native-duck.js` and `dashboard-voice-native.js` are inlined in `TestCompanionRigStudioAudioDuckRelay`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` entries at `:39` for all 4 logical filenames)
- Direct raw Node test readers (11 files to migrate to `readAssetSource("wsdashboard", ...)`):
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice.test.js` (`:10,243`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` (`:10,352`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-shared-inputs.test.js` (`:12,288-290`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-companion-default-conductor.test.js` (`:415`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/terminal-lifecycle.test.cjs` (`:6,50`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/memo_test.cjs` (`:106`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/ws-input.test.cjs` (`:750,810`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/desktop-caps.test.cjs` (`:14,16,145,161,197,229,364`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/frontend-dump.test.cjs` (`:11-16,62-65`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs` (`:346` — whole-file negative `WsGalLaunch` check)
  - `agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs` (`:794,1014`)
  - (Verified already using `readAssetSource` — served transparently once `asset-source.cjs:39` is updated: `frontend-viewport-first-switch.test.js:17`, `frontend-perf-switch-scroll.test.js:24`, `testdata/session-cache.browser.cjs:59`, `testdata/session-cache-frames.test.cjs:47-50`, `testdata/session-load.test.cjs:7-8,21`, `testdata/confirmation.test.cjs:90`.)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-mention-cardslead-iife-wave2` (2026-12-24, Decisions): "`(7100)` Load-before-parent standalone IIFEs safe under `"\n;\n"` and `""` joins; `(7101)` explicit `pages.go:29 //go:embed` glob expansion for non-`dashboard-*` asset prefixes." — bearing: supports
- `2cb6a6f78922` (2026-12-23, commit): "Mirror state machine's closed diagnostic sets in `dashboard-frontend-dump-collect.js` with 16-entry history cap and closed-code redaction (T1 additive under `werkschaft.frontend-dump.v1`)." — bearing: constrains
- `261224-refactor-split-dashboard-settings-tiers-and-css` (2026-12-24, Decisions): "Standalone IIFE per split JS file (`\n;\n` join safety) listed immediately before parent in `script_bundles.go`." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 standalone/multi-axis IIFE assets split into 8 files plus pages.go, frame_assets.go, script_bundles.go, companion_rig_studio.go, 8 Go tests, testdata/asset-source.cjs, and 11 raw Node tests |
| scope.surface | internal | Internal bundle-private standalone IIFE helper bridges; public WsTerm, WsMemo, WsDumpCollect, WsVoiceNative, and WsVoiceAudioDuck APIs remain unchanged |
| scope.new_public_symbol | no | All public window APIs remain identical; new siblings expose private window.__Ws* bridges or lexical var WsDumpCollectCompanion only |
| scope.new_type_contract | no | Zero HTTP, MCP, store, frontend-dump.v1 schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, jank_sourcemap_test.go, 6 Go asset/studio tests, testdata/asset-source.cjs, and 11 direct Node test readers |
| complexity.reuse_points | confirmed | Reuses (7100)/(7101) standalone IIFE + pages.go#L29 //go:embed glob pattern, frame_assets.go#L166,L241 multi-part wiring, and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | Touches 4 Go loader files (pages.go, frame_assets.go, script_bundles.go, companion_rig_studio.go) across "" and "\n;\n" joins plus 11 raw Node test harnesses |
| risk.correctness | moderate | Preserving shared terminal/memo state across standalone IIFE bridges, tri-axis "\n;\n" safety for voice-native, recoveryDumpScript wrapper, and VM function-slice compatibility |
| risk.fit | low | Follows established Wave 2 standalone IIFE and //go:embed patterns serialized behind all 4 prerequisite tickets |
| risk.test | moderate | 6 Go direct asset/studio readers, 11 raw Node VM/regex readers, and 6 readAssetSource VM function-slice readers require exact function-name and eval-tail preservation |
| risk.security_or_contract | moderate | Preserves closed-code redaction in dump-collect (2cb6a6f78922), explicit //go:embed coverage, frame/resource sourcemap entries, zero allowlist.tsv edits, and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split terminal.js, memo.js, dashboard-frontend-dump-collect.js, and dashboard-voice-native.js into <= 30 KiB standalone IIFEs

Before editing any file (after rebasing onto all 4 `blocked-by:` prerequisites), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for untouched-path checks in `## Verification`.

1. **Split all 4 files into `8` `<= 30,720 B` LF-only standalone IIFE files per `(7133)` (safe individually, under `"\n;\n"`, and under `""`):**
   - **`terminal-helpers.js` (`~17.3 KiB`, loaded before parent) + `terminal.js` (`~23.3 KiB`):** Extract `L1..379` (constants, DOM/base64/emulator/theme/palette/font/size/socket/folded-line/`initTermBody`) into standalone IIFE `terminal-helpers.js` publishing `window.__WsTermHelpers` (preserving 2-space indentation and adjacency of `var rgbCache = Object.create(null);` + `function rgb(color)` for `frontend-perf-switch-scroll.test.js:885`), wired via live state bridge to `terminal.js` (`L380..895`: `open`, `activate`, `holdSelection`, `guardViewport`, `start`, `stop`, `closing`, daemon `list`/`reconcile`/`create`, toolbar popover, `window.WsTerm`). Bind bare local aliases (`var mk = H.mk, emulator = H.emulator, shows = H.shows, ...`) in `terminal.js` and preserve exact function signatures (`shows`, `activate`, `rgb`, `closing`, `list`, `cacheSafe`, `create`) for VM slice readers.
   - **`memo-markdown.js` (`~15.6 KiB`, loaded before parent) + `memo.js` (`~24.0 KiB`):** Extract `L1..214` (pure/task/inline helpers + `KEYS_FULL`/`KEYS_SHORT`) and `L423..592` (`textLinks`, `applyQuote`, `renderMarkdown`) into standalone IIFE `memo-markdown.js` publishing `window.__WsMemoMarkdown`, wired into `memo.js` (`window.WsMemo` `{ layout, toggleTaskItem, mount }`, pickers, `toggleTask`, `fillMemoText`, `render`, `refit`, `request`/`reload`/`receive`/`change`/`sync`/`position`/`open`).
   - **`dashboard-frontend-dump-collect-companion.js` (`~14.0 KiB`, loaded before parent) + `dashboard-frontend-dump-collect.js` (`~27.6 KiB`):** Extract the self-contained Companion diagnostics block `L298..570` (`REDACTED`..`companionOf(win, ctx)`) into standalone IIFE `var WsDumpCollectCompanion = (function () { ... })();` (no `window` dependency, matching `WsDumpZip`/`WsDumpCollect`, receiving `{ toJson, attempt }` via call deps), loaded ahead of `dashboard-frontend-dump-collect.js` (`L1..297` + `L571..657`, `var WsDumpCollect = ...`).
   - **`dashboard-voice-native-duck.js` (`~10.8 KiB`, loaded before parent) + `dashboard-voice-native.js` (`~29.1 KiB`):** Extract the state-disjoint audio-ducking subsystem `L782..1022` (`normalizePercent`, `duckToken`, `duckNoop`, `duckCall`, `createAudioDuck`, `createDuckGuard`, `ensureDuck`, `window.WsVoiceAudioDuck`) PLUS the guarded `if (typeof window !== "undefined" && typeof document !== "undefined" && !window.__wsVoiceNativeNoAuto) ensureDuck();` auto-init block from `L1054` into standalone IIFE `dashboard-voice-native-duck.js`, ahead of `dashboard-voice-native.js` (`L1..781` + `L1023..1056`, retaining only `ensureDefault()` in its auto-init block, `createNativeAdapter`, `window.WsVoiceNative`).
2. **Update Go embed, all 4 bundle loaders, and Go tests (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`:
     - `:29 //go:embed`: add `assets/terminal-*.js` and `assets/memo-*.js` (preserve any concurrent `//go:embed` additions).
     - `dashboardScriptFiles`: insert `"dashboard-frontend-dump-collect-companion.js"` before `"dashboard-frontend-dump-collect.js"` (`:61`) and `"dashboard-voice-native-duck.js"` before `"dashboard-voice-native.js"` (`:218`).
     - `recoveryDumpScript` (`:1117`): insert `"dashboard-frontend-dump-collect-companion.js"` immediately before `"dashboard-frontend-dump-collect.js"`.
     - `MemoScript` (`:1146`) and `TerminalScript` (`:1188`): assemble from `["memo-markdown.js", "memo.js"]` and `["terminal-helpers.js", "terminal.js"]` joined with `"\n;\n"`, and store `memoParts` / `terminalParts` on `dashboardAssets` (matching `mentionParts` / `webParts`).
   - `agents-plugin-tool/internal/wsdashboard/frame_assets.go`: replace `{{file: "terminal.js", content: string(d.TerminalScript)}}` (`:165`) with `a.terminalParts` and `{{file: "memo.js", content: string(d.MemoScript)}}` (`:243`) with `a.memoParts` (and clear both slice fields on cleanup at `:215-225`).
   - `agents-plugin-tool/internal/wsdashboard/script_bundles.go`: insert `"dashboard-voice-native-duck.js"` before `"dashboard-voice-native.js"` in `dashboardSettingsScriptFiles` (`:26`).
   - `agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go`: insert `"dashboard-voice-native-duck.js"` before `"dashboard-voice-native.js"` in `companionRigStudioScriptFiles` (`:27-30`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the 2 `dashboardScriptFiles` insertions (`:46`).
   - `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go`: add `"memo-markdown.js"` immediately before `"memo.js"` in `TestFrameScriptSourceMapSubFiles` (`:184`).
   - Update direct Go asset/studio test readers: `board_toolbar_browser_test.go:119,168` (`terminal-helpers.js` + `terminal.js`), `terminal_page_test.go:44-60,87-97`, `terminal_routes_test.go:214-215` (check `terminal-helpers.js` + `terminal.js`), `cards_test.go:10-36` (include `terminal-helpers.js` in icon scan), `assets_id_heavy_test.go:46-56` (include `memo-markdown.js`), and `companion_rig_studio_test.go:339-350` (`TestCompanionRigStudioAudioDuckRelay` asserting both `dashboard-voice-native-duck.js` and `dashboard-voice-native.js` are inlined).
3. **Register in `testdata/asset-source.cjs:39` & migrate all 11 raw Node test readers:**
   - Add 4 ordered `[sibling, parent]` entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"terminal.js": ["terminal-helpers.js", "terminal.js"]`
     - `"memo.js": ["memo-markdown.js", "memo.js"]`
     - `"dashboard-frontend-dump-collect.js": ["dashboard-frontend-dump-collect-companion.js", "dashboard-frontend-dump-collect.js"]`
     - `"dashboard-voice-native.js": ["dashboard-voice-native-duck.js", "dashboard-voice-native.js"]`
   - Migrate all 11 raw Node test readers listed in `## Affected Files` (`frontend-voice.test.js`, `frontend-voice-phase3.test.js`, `frontend-voice-shared-inputs.test.js`, `frontend-companion-default-conductor.test.js`, `testdata/{terminal-lifecycle,memo_test,ws-input,desktop-caps,frontend-dump,gallery-launch,jank-recorder}.test.cjs`) to `readAssetSource("wsdashboard", ...)` (preserving `;this.C = WsDumpCollect;` eval tail in `frontend-dump.test.cjs:62-65`).

## Verification

1. **Byte-size, LF-only EOL, syntax, and untouched-file guards** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)`:
   - Confirm `wc -c <= 30720`, 0 CR bytes (`! grep -l $'\r' ...`), and `node --check` pass on all 8 `.js` files individually, joined with `"\n;\n"`, and joined with `""`.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wslive/testdata/historical-summary/wsagent.json`.
2. **Go suites** (`ws/exec.locked` for full/multi-package suites per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSource|TestAssembleDashboardScriptsUTF16SourceMap|TestFrameScriptSourceMapSubFiles|TestScriptBundles|TestCompanionRigStudio|TestTerminal|TestMemo|TestAssets|TestCards|TestWsInput|TestWorkflowModeUI' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node & opt-in browser tests:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-voice.test.js frontend-voice-phase3.test.js frontend-voice-shared-inputs.test.js frontend-companion-default-conductor.test.js frontend-viewport-first-switch.test.js testdata/terminal-lifecycle.test.cjs testdata/memo_test.cjs testdata/ws-input.test.cjs testdata/desktop-caps.test.cjs testdata/frontend-dump.test.cjs testdata/gallery-launch.test.cjs testdata/jank-recorder.test.cjs testdata/confirmation.test.cjs testdata/session-load.test.cjs testdata/session-cache-frames.test.cjs)` (plus zero new regressions vs pre-split HEAD on `frontend-perf-switch-scroll.test.js`).
   - Opt-in Playwright browser tests (`board_toolbar_browser_test.go`, `testdata/session-cache.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.

### Result (0364dc107b) - 2026-12-24

Mechanically split all 4 oversized standalone/multi-axis IIFE scripts into 8 LF-only standalone IIFE files (`<= 30,720 B` each, ending with `;\n`, syntactically valid individually, joined with `"\n;\n"`, and joined with `""`) with zero behavioral changes (T0 transparent) per Owner decisions `(6927)=a`, `(6928)=a`, and `(7133)`:

- `terminal-helpers.js` (`17,524 B`) + `terminal.js` (`23,914 B`) via `window.__WsTermHelpers`, preserving 2-space-indented adjacent `var rgbCache = Object.create(null);` + `function rgb(color)` and binding bare local aliases (including `retry`/`frame` for `testdata/terminal-lifecycle.test.cjs:153`).
- `memo-markdown.js` (`15,253 B`) + `memo.js` (`24,403 B`) via `window.__WsMemoMarkdown`.
- `dashboard-frontend-dump-collect-companion.js` (`14,422 B`) + `dashboard-frontend-dump-collect.js` (`26,568 B`) via lexical `var WsDumpCollectCompanion` (no `window` dependency, safe for window-less Node VM tests and `recoveryDumpScript` IIFE wrapper).
- `dashboard-voice-native-duck.js` (`10,515 B`) + `dashboard-voice-native.js` (`28,863 B`), moving the guarded `ensureDuck()` auto-init into `dashboard-voice-native-duck.js` while retaining `ensureDefault()` in `dashboard-voice-native.js`; registered on all 3 axes (`pages.go` `dashboardScriptFiles`, `script_bundles.go` `dashboardSettingsScriptFiles`, `companion_rig_studio.go` `companionRigStudioScriptFiles`).
- Added `assets/memo-*.js` and `assets/terminal-*.js` to `pages.go` `//go:embed`, wired `memoParts`/`terminalParts` in `pages.go` and `frame_assets.go`, registered all 4 logical filenames in `testdata/asset-source.cjs`, updated 9 Go test files, and migrated all 11 raw Node test readers (plus `testdata/frontend-dump.test.cjs:667` `read(m)`).
- Untouched-file guards passed: `.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, and `internal/wslive/testdata/historical-summary/wsagent.json` unchanged vs `0b53337e2f7ab966d9aa992345efafdb0e8dbb7d`.

#### Verification
- Byte/LF/ending/syntax checks on all 8 `.js` files (individual, `"\n;\n"`, `""`): PASS
- `go vet ./internal/wsdashboard`: PASS
- `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: PASS
- `go test -count=1 ./internal/frontendcontract`: PASS (`13.988s`)
- `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent`: PASS (`4.420s`)
- `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`: PASS (`5.309s`)
- `go test -count=1 -timeout 90s -run 'TestDashboardAssetSource|TestAssembleDashboardScriptsUTF16SourceMap|TestFrameScriptSourceMapSubFiles|TestScriptBundles|TestCompanionRigStudio|TestTerminal|TestMemo|TestAssets|TestCards|TestWsInput|TestWorkflowModeUI' ./internal/wsdashboard`: PASS (`37.065s`)
- `go test -count=1 -timeout 120s -run 'Test.*Dump|Test.*Voice|Test.*Frame|Test.*Recovery|Test.*Duck' ./internal/wsdashboard`: PASS (`31.301s`)
- Pure-Node tests: 348/350 PASS across 16 suites (including 41/41 on fixed `testdata/frontend-dump.test.cjs` + `testdata/terminal-lifecycle.test.cjs`). Verified 2 pre-existing failures on base `0b53337e2f7ab966d9aa992345efafdb0e8dbb7d`: `frontend-perf-switch-scroll.test.js:1055` (`railRootKey = null` in base `dashboard-rail.js:72`) and `testdata/session-cache-frames.test.cjs:46` (`missingSeq` already in base `terminal.js:839`).
- Omitted: unfiltered `go test -count=1 ./internal/wsdashboard` exceeded 10m `exec.locked` wall timeout (`-short -timeout 180s` reached `TestLocksWithoutHistoryPersistsColdCompletions` with 0 `--- FAIL` lines); opt-in Playwright browser tests not run.

#### Review (`full`, clamped `:large` -> `:medium`)
- Range: `0b53337e2f7ab966d9aa992345efafdb0e8dbb7d..0364dc107bc41a0f02d962389a7b8a7031dc6cdf`
- `code-review-correctness:medium`: clean (1 Minor: `scripts/board-headless.mjs:338-347` separator mismatch pre-existing on `cards.js`/`overview.js`); emitted `escalation:` (`escalated_lenses: correctness`) for lead uncapped `:large` clearance before merge.
- `code-review-fit:medium`: clean (2 Minor: indentation in `dashboard-frontend-dump-collect-companion.js:6-286`; inline slice literals in `pages.go:1126,1130` and `script_bundles_test.go:202`).
- `code-review-test:medium`: clean (2 Minor: `testdata/frontend-dump.test.cjs:783` size check list omits `dashboard-frontend-dump-collect-companion.js`; `jank_sourcemap_test.go:424-427` lacks explicit `sm.ResourceFiles[sm.TermFile]` 2-part assertion).
- `code-review-performance:medium`: clean (0 remaining).



## Resolution (2026-12-24)

completed
