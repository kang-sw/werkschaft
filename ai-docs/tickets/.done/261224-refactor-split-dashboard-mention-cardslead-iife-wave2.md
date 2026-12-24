---
title: Wave 2 대시보드 멘션·카드 리드 IIFE 3종 기계적 분할 (capsules, ws-input, gal-launch)
blocked-by:
  - 261224-refactor-split-dashboard-settings-tiers-and-css
  - 261224-refactor-split-dashboard-assets-wave2-slot3
  - 261224-refactor-split-dashboard-css-conv-trace-composer-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-settings-tiers-and-css: prerequisite (script_bundles.go)
  261224-refactor-split-dashboard-assets-wave2-slot3: prerequisite (jank_sourcemap_test.go, pages.go)
  261224-refactor-split-dashboard-css-conv-trace-composer-wave2: prerequisite (pages.go:29 //go:embed serialization)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 711ff664da73eb60
sage-review-completeness-reviewed: 711ff664da73eb60
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Mention & Cards-Lead Standalone IIFEs (`capsules`, `ws-input`, `gal-launch`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three standalone IIFE assets registered in `agents-plugin-tool/internal/wsdashboard/script_bundles.go` exceed `35 KiB` (`35,840 B`) on branch `HEAD` (`f5bc6b18fd39`, all verified UTF-8 and LF-only with 0 CR bytes):

1. `agents-plugin-tool/internal/wsdashboard/assets/capsules.js` (`61,087 B`, `1,087` lines, 0 CR bytes; `script_bundles.go:21` `dashboardMentionScriptFiles`, joined with `"\n"` at `pages.go:1011`; `allowlist.tsv:30` `raf` `attach.revealCaret` at `L663..687`; `testdata/loaf-phase4-attribution.test.cjs:35` `window.WsJank` at `L708..722`; `frontend-voice-phase3.test.js:636-637` `data-voice-span` guards at `L442,455`). A 2-way split is mathematically infeasible (`61,087 B` vs `2 × 30,720 B = 61,440 B` leaves only `353 B` total across both files; nearest raw line cut `L1..561` `30,408 B` + `L562..1087` `30,679 B` leaves `41 B` in Part 2 before IIFE/namespace plumbing), so a 3-way standalone IIFE split is required.
2. `agents-plugin-tool/internal/wsdashboard/assets/ws-input.js` (`36,663 B`, `872` lines, 0 CR bytes; `script_bundles.go:21` `dashboardMentionScriptFiles`, joined with `"\n"` at `pages.go:1011`; `allowlist.tsv:120-121` `raf` `attach.syncGrow` at `L467..479` and `attach.syncMarkdown` at `L434..447`; `testdata/loaf-phase4-attribution.test.cjs:36` `window.WsJank` at `L572`). Clean 2-way function boundary at `L303/L304` (`13,426 B` shared pure/list/command/voice/clipboard helpers before `function attach(target, options)` at `L304`, + `23,237 B` core `attach`/exports).
3. `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` (`44,199 B`, `791` lines, 0 CR bytes; `script_bundles.go:24` `dashboardCardsLeadScriptFiles`, joined with **`"\n;\n"`** at `pages.go:1062` — critical join hazard; `allowlist.tsv:217` `scroll-listener` `attachSc.watch` at `L203..250` inside `attachSc` `L7..274`; CJS export `module.exports = api` / `window.WsGalLaunch = api` at `L788..790`). Keeping `attachSc` (`L7..274`, `17,296 B`) and tool registry (`L306..407`, `~4.8 KiB`) in `gal-launch.js` while moving pure DOM/URL/error helpers (`L275..305`) and the `attach(o)` launcher controller (`L409..786`) into `gal-launch-helpers.js` yields two balanced standalone IIFEs (`~22.2 KiB` and `~22.8 KiB`) with zero `allowlist.tsv` churn.

**Verified `//go:embed` coverage (`pages.go:29`):** `agents-plugin-tool/internal/wsdashboard/pages.go:29` embeds exact filenames `assets/capsules.js`, `assets/ws-input.js`, and `assets/gal-launch.js assets/gal-launch-weather.js` with no `assets/*.js` or prefix globs. Adding `assets/capsules-*.js assets/ws-input-*.js assets/gal-launch-*.js` on `pages.go:29` (replacing `assets/gal-launch-weather.js` with `assets/gal-launch-*.js`) is required for embedded builds; zero `pages.go` script-array slices are touched, and `261224-refactor-split-dashboard-css-conv-trace-composer-wave2` is added to `blocked-by:` to serialize `pages.go` cleanly.

Because `dashboardMentionScriptFiles` joins with `"\n"` and `dashboardCardsLeadScriptFiles` joins with `"\n;\n"` (which causes a `SyntaxError` on any raw mid-IIFE cut), every split fragment must be a syntactically valid standalone IIFE exchanging internal helpers via a bundle-private namespace (and CJS `module.exports` / `require` bridge for `gal-launch.js`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal mechanical split of standalone browser IIFE assets; runtime bundle APIs (`window.WsCapsules`, `window.WsInput`, `window.WsGalLaunch`), DOM behavior, and CJS `require('../assets/gal-launch.js')` exports remain unchanged.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split the 3 files into 7 standalone `<= 30,720 B` LF-only IIFE files registered adjacently in `script_bundles.go:21,24` and embedded via `pages.go:29`, preserving exact runtime initialization order, all 4 `allowlist.tsv` sites (`:30`, `:120-121`, `:217`), both `loaf-phase4-attribution.test.cjs` `window.WsJank` sites (`:35-36`), and CJS `require('../assets/gal-launch.js')` semantics.
- **`(7100)` (auto-confirmed technical) Concrete 3-way/2-way standalone IIFE seams, zero-allowlist-churn layout, and CJS reload hygiene:**
  - **`capsules.js` (`61,087 B`) -> 3 standalone IIFEs** (over a 2-way split, which has only `353 B` combined margin across `2 × 30,720 B` and `41 B` in Part 2 at `L561/L562`):
    1. `capsules-helpers.js` (`~19.5 KiB`, raw `L1..389` minus mutable state `L4,82,221` = `~18.6 KiB` + IIFE wrapper exposing `window.__WsCapsulesHelpers`): pure/top-level utilities (`kinds`, navigation, mailbox tag scanning/formatting, `token`/`rank`/`valid`/`shifted`/`stripMarkers`, focus/field/caret/raw-paste chord helpers). Keep mutable registries/flags (`topicPickers`, `rawPasteArmed`, `rawPasteActive`, `rawPasteBypass`, `sweep` at `L4,82,221`) owned by `capsules.js` (or bridged via live accessors) rather than duplicating mutable locals across IIFEs.
    2. `capsules-render.js` (`~18.5 KiB`, raw `L442..609` `10,577 B` + `L777..892` `~7.0 KiB` = `~17.6 KiB` + IIFE factory exposing `window.__WsCapsulesRender`): DOM read/render/selection (`isMeaningful`, `read`, `render`, `select`, `offsets`, pin sync) and clipboard/edit (`paste`, `drop`, `copy`, `insertGeneric`) factory accepting an explicit per-instance state/context object owned by `attach` (zero shared mutable globals across instances; keep `rememberPin` at `L775..776` owned by `attach()` in `capsules.js` so `detach()` at `L902` removes the exact listener reference).
    3. `capsules.js` (`~25.5 KiB`, raw `L390..441` + `L610..776` + `L893..1087` + retained mutable state `L4,82,221` = `~24.8 KiB` + helper/render wiring): retains `attach(field)`, `attach.revealCaret` (`L663..687`, keeping `allowlist.tsv:30` untouched), `listen("input", ...)` with `window.WsJank` (`L708..722`, keeping `testdata/loaf-phase4-attribution.test.cjs:35` untouched), `rememberPin`/`detach()`, topic picker, and `window.WsCapsules` (`L1078..1086`).
  - **`ws-input.js` (`36,663 B`) -> 2 standalone IIFEs at `L303/L304`** (over the draft's `L421/L422`, which cut inside `attach()`'s closure):
    1. `ws-input-helpers.js` (`~14.0 KiB`, raw `L1..303` = `13,426 B` + IIFE wrapper exposing `window.__WsInputHelpers`): shared pure editing/list/command/voice/clipboard helpers (`wsT`, `indentLines`, `canonicalListEdit`, `listIndentEdit`, `listContinuation`, `listContinuationDraft`, `formatCommandRows`, `renderCommandRow`, `defaultSlashToken`, `DEFAULTS`, `instances`, `voiceQueue`, `attachVoice`, `flushVoice`, `mergeFeatures`, `clipboardImageFiles`), avoiding stale module-load `document` capture.
    2. `ws-input.js` (`~23.8 KiB`, raw `L304..872` = `23,237 B` + helper wiring): retains `attach(target, options)` (including `attach.syncMarkdown` `L434..447`, `attach.syncGrow` `L467..479` keeping `allowlist.tsv:120-121` untouched, and `window.WsJank` `L572` keeping `testdata/loaf-phase4-attribution.test.cjs:36` untouched), `get`, `sweep`, `stripMentions`, and `window.WsInput` (`L857..871`).
  - **`gal-launch.js` (`44,199 B`) -> 2 standalone IIFEs keeping `attachSc` in `gal-launch.js`** (over moving `attachSc` into `gal-launch-helpers.js`, which would force editing `allowlist.tsv:217`):
    1. `gal-launch-helpers.js` (`~22.2 KiB`, raw `L275..305` `~1.4 KiB` + `L409..786` `~20.4 KiB` + IIFE wrapper exposing both `window.__WsGalLaunchHelpers` and CJS `module.exports`): pure DOM/URL/error builders (`mk(doc, ...)`, `mkBtn(doc, ...)`, `mkInput(doc, ...)`, `isAbsPath`, `parseGlobalUrl`, `errText`) and `attachLauncher(deps, o)` receiving `{ doc, W, win, attachSc, BUILTIN_TOOLS, snapshotTools, isGlobalEnabled, instances }` per call. **Critical CJS hygiene:** `gal-launch-helpers.js` must NOT cache `document` or `window` at module top level, because `testdata/gallery-launch.test.cjs:32-52` replaces `global.document`/`global.window` on every test and evicts only `gal-launch.js` from `require.cache`.
    2. `gal-launch.js` (`~22.8 KiB`, raw `L1..274` `17,296 B` + `L306..407` `~4.85 KiB` + delegation/export `~0.65 KiB`): resolves the helper bridge `(W && W.__WsGalLaunchHelpers) || (typeof module !== "undefined" && module.exports ? require("./gal-launch-helpers.js") : null)` before `attachSc` (`L14`) calls `mk`/`mkBtn` with `doc`, retains `attachSc` (`L7..274`, including `attachSc.watch` `L203..250` keeping `allowlist.tsv:217` untouched), tool registry (`TOOLS`, `SCRATCHPAD`, `BUILTIN_TOOLS`, `normalizeDef`, `register`, `unregister`, `snapshotTools`, `tools`, `isGlobalEnabled`), `attach(o)` delegation, and `api = { attach, register, unregister, tools, TOOLS }; module.exports = api; W.WsGalLaunch = api`.
  - *Rejected:* 2-way `capsules.js` split (violates `<= 30,720 B` with wrapper overhead); cutting `ws-input.js` inside `attach()` at `L421/L422`; moving `attachSc.watch` into `gal-launch-helpers.js` (causes `allowlist.tsv:217` churn); caching `document`/`window` at module top level in `gal-launch-helpers.js` (breaks repeated CJS test reloads in `testdata/gallery-launch.test.cjs:32-52`).
- **`(7101)` (auto-confirmed announced) `pages.go:29` `//go:embed` glob expansion and `pages.go` serialization:**
  - Expand `agents-plugin-tool/internal/wsdashboard/pages.go:29` `//go:embed` to include `assets/capsules-*.js`, `assets/ws-input-*.js`, and `assets/gal-launch-*.js` (superseding the explicit `assets/gal-launch-weather.js` entry, matching existing `assets/{dashboard,tracker,usage,cards,preview,files}-*.js` globs on `:29`), leaving all script/style slice definitions in `pages.go` untouched.
  - Add `261224-refactor-split-dashboard-css-conv-trace-composer-wave2` to `blocked-by:` alongside `261224-refactor-split-dashboard-settings-tiers-and-css` (`script_bundles.go`) and `261224-refactor-split-dashboard-assets-wave2-slot3` (`jank_sourcemap_test.go`, `pages.go`) so this ticket lands cleanly after all three serialized prerequisites.
- **Rejected:** Raw mid-closure splitting across `"\n"` or `"\n;\n"` joins (causes `SyntaxError`); editing any `pages.go` script/style slices or `asset_source_test.go` (verified `asset_source_test.go` does not enumerate `mention` or `cards-lead` bundles); introducing any harness token (`werk`, `codex`, `claude`, `agy`, `pi`) in new fragment filenames; editing `allowlist.tsv`, `harness_name_scan_test.go`, `.gitattributes`, or Office `ext-chat` files (`cards-gallery-global.js`, `cards-unit.js`).

## Constraints

- Strict behavioral equivalence across browser bundle execution (`dashboardMentionScriptFiles` joined with `"\n"`, `dashboardCardsLeadScriptFiles` joined with `"\n;\n"`), Node CJS `require('../assets/gal-launch.js')`, and direct Go/Node/Playwright test harnesses.
- Every modified and added `.js` file (all 7 files) must be strictly `<= 30,720 B` (`30 KiB`), LF-only (0 CR bytes), end with `})();\n` (ensuring `""`, `"\n"`, and `"\n;\n"` joins are all syntactically valid), and pass `node --check`.
- New fragment filenames (`capsules-helpers.js`, `capsules-render.js`, `ws-input-helpers.js`, `gal-launch-helpers.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`, `antigravity`, `pi-rpc`) verified against `harness_name_scan_test.go:292-295`, so `TestCommonCodeHasNoHarnessNameBranch` passes with zero `harness_name_scan_test.go` edits.
- Keep `pages.go` edits restricted solely to `//go:embed` (`pages.go:29`); do not touch any script/style slices in `pages.go` or `asset_source_test.go`.
- Do not modify `internal/frontendcontract/testdata/allowlist.tsv`, `internal/wsagent/harness_name_scan_test.go`, `cards-gallery-global.js`, `cards-unit.js`, `ext-chat-drawer*.css`, `dashboard-settings*`, or `.gitattributes`.
- Cited line numbers (`pages.go`, `script_bundles.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, etc.) are baseline `f5bc6b18fd39` evidence; rebase onto `develop` after all 3 `blocked-by:` prerequisites land and locate insertion points by symbol/filename rather than fixed line numbers. Note also a routine single-line `pages.go:29` `//go:embed` rebase touchpoint if concurrent `ready/` ticket `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (adding `assets/ext-chat-drawer-room.css`) lands first.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/capsules.js` (modify) + `capsules-helpers.js` (add) + `capsules-render.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/ws-input.js` (modify) + `ws-input-helpers.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` (modify) + `gal-launch-helpers.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (modify `:29` `//go:embed` only)
- `agents-plugin-tool/internal/wsdashboard/script_bundles.go` (modify `:21` `dashboardMentionScriptFiles` and `:24` `dashboardCardsLeadScriptFiles`)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (update `:183` `TestFrameScriptSourceMapSubFiles`)
- `agents-plugin-tool/internal/wsdashboard/note_images_test.go` (`:55`), `agents-plugin-tool/internal/wsdashboard/selection_composer_test.go` (`:354`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:38` `fragments` map)
- Direct raw Node unit test readers (13 files):
  - `agents-plugin-tool/internal/wsdashboard/testdata/capsules.test.cjs` (`:76`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/ws-input.test.cjs` (`:10,13`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/textrefs.test.cjs` (`:423`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/textfiles-harness.cjs` (`:10`, serving `:506,508`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-md-ime-undo.test.cjs` (`:8`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-md-render.test.cjs` (`:8`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-scroll-follow.test.cjs` (`:163`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs` (`:6-10`)
  - `agents-plugin-tool/internal/wsdashboard/mailbox-badge.test.js` (`:159`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-phase3.test.js` (`:11`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-input-badge.test.js` (`:304`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-voice-shared-inputs.test.js` (`:738`)
  - `agents-plugin-tool/internal/wsdashboard/frontend-compact-composer.test.js` (`:668`)
- Direct raw Playwright browser test readers (7 files: 6 `.browser.cjs` + 1 Playwright-backed `node --test` file):
  - `agents-plugin-tool/internal/wsdashboard/testdata/gal-launch-scroll.browser.cjs` (`:30,50`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/capsules.browser.cjs` (`:18,56,78,104`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-inline.browser.cjs` (`:22`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/note-typing.browser.cjs` (`:31`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-controls-and-meter.browser.cjs` (`:79,207`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/compact-composer.browser.cjs` (`:211`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-bang.test.cjs` (`:101,115,829,834`; `node --test` skipped unless `WS_PLAYWRIGHT_MODULE` is set)
- Verified unchanged (no edits required): `asset_source_test.go`, `script_bundles_test.go`, `testdata/gallery-launch.test.cjs`, `testdata/loaf-phase4-attribution.test.cjs`, plus 7 readers already using `readAssetSource` (`testdata/composer-usercmd-v2.test.cjs:432`, `testdata/composer-pending-nav.test.cjs:273,378`, `testdata/composer-indent-highlight.test.cjs:113`, `testdata/codex-resets.browser.cjs:22`, `testdata/usage-footer.browser.cjs:21`, `testdata/usage-popover.browser.cjs:29`, `testdata/usage-agy.browser.cjs:18`).

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-settings-tiers-and-css` (2026-12-24, Decisions): "Standalone IIFE per split JS file (`\n;\n` join safety): wrap each extracted helper in its own IIFE publishing an internal bundle-private bridge, listed immediately before parent in `script_bundles.go`." — bearing: supports
- `0dccf319` (2026-12-24, commit): "Use standalone IIFE factories with no DOM work at module evaluation, explicit live state bindings, and zero `allowlist.tsv` edits." — bearing: supports
- `e57f606b` (2026-12-24, commit): "Preserved all `allowlist.tsv` symbol locations under Wave 1 Batch 2B (`(6927)=a`, `(6928)=a`) with zero allowlist churn." — bearing: supports
- `4811751c` (2026-12-24, commit): "Owner-authorized Wave 1 Batch 2B mechanical refactor with T0 transparent behavior parity and `testdata/asset-source.cjs` fragment registration." — bearing: supports
- `033c88cf` (2026-12-17, commit): "Route binary drops in composer/capsules while keeping transport, draft persistence, outbox, and restore behavior unchanged." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 standalone IIFE assets split into 7 files plus `pages.go:29`, `script_bundles.go:21,24`, 3 Go tests, `testdata/asset-source.cjs:38`, 13 pure-Node unit tests, and 7 Playwright-backed browser tests |
| scope.surface | internal | Internal bundle-private standalone IIFE helper namespaces (`__WsCapsulesHelpers`, `__WsCapsulesRender`, `__WsInputHelpers`, `__WsGalLaunchHelpers`); public `window.WsCapsules`, `window.WsInput`, `window.WsGalLaunch`, and CJS `module.exports` unchanged |
| scope.new_public_symbol | no | Public `window.WsCapsules`, `window.WsInput`, `window.WsGalLaunch`, and `gal-launch.js` CJS `api` remain unchanged; helper bridges are internal bundle-private symbols |
| scope.new_type_contract | no | Zero HTTP, MCP, store, DOM/CSS, i18n, or CJS export contract changes |
| scope.test_surface | existing | Updates existing Go/Node/Playwright test loaders (`jank_sourcemap_test.go`, `note_images_test.go`, `selection_composer_test.go`, `testdata/asset-source.cjs`, `loaf-phase4-assets.test.cjs`, and direct JS/browser readers) |
| complexity.reuse_points | confirmed | Reuses standalone IIFE helper-before-parent convention (`0dccf319`, `261224-refactor-split-dashboard-settings-tiers-and-css`) and `testdata/asset-source.cjs:38` `fragments` map |
| complexity.side_effect_risk | moderate | Touches shared `pages.go:29` `//go:embed`, `script_bundles.go:21,24`, `jank_sourcemap_test.go:183`, `testdata/asset-source.cjs:38`, and 20 direct JS/browser test files; serialized behind all 3 `blocked-by:` tickets |
| risk.correctness | moderate | Noncontiguous `capsules.js` 3-way closure-to-context extraction (`capsules-render.js`), `"\n;\n"` join safety for `gal-launch*.js`, and CJS per-test `global.document`/`global.window` reload hygiene for `testdata/gallery-launch.test.cjs:32-52` |
| risk.fit | low | Mechanical Wave 2 Bucket A split following settled standalone IIFE and `//go:embed assets/<prefix>-*.js` patterns (`pages.go:29`) |
| risk.test | moderate | High direct-reader fan-out (2 Go eval/VM tests, 13 pure-Node test readers, 7 Playwright-backed browser tests) plus `loaf-phase4-attribution.test.cjs:35-36` regex pinning `window.WsJank` in `capsules.js` and `ws-input.js` |
| risk.security_or_contract | moderate | Retains all 4 `allowlist.tsv` sites (`:30`, `:120-121`, `:217`) in their original filenames with zero `allowlist.tsv` edits, preserves `TestCommonCodeHasNoHarnessNameBranch` zero-token hygiene, and preserves CJS `require('../assets/gal-launch.js')` |

## Phases

### Phase 1: Split capsules.js, ws-input.js, and gal-launch.js into <= 30 KiB standalone IIFEs

Before editing any file (after rebasing onto all 3 `blocked-by:` prerequisites), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for the untouched-path verification checks.

1. **Split `capsules.js` (`61,087 B`, `1,087` L) into 3 standalone IIFEs `<= 30,720 B` per `(7100)`:**
   - Extract `L1..389` pure/top-level helpers (excluding mutable state `topicPickers`, `rawPasteArmed`, `rawPasteActive`, `rawPasteBypass`, `sweep` at `L4,82,221`) into `capsules-helpers.js` (`<= 30,720 B`, standalone IIFE exposing `window.__WsCapsulesHelpers`).
   - Extract `L442..609` (`10,577 B` raw: `isMeaningful`, `read`, `render`, `select`, `offsets`, pin sync) + `L777..892` (`~7.0 KiB` raw: `paste`, `drop`, `copy`, `insertGeneric`) into `capsules-render.js` (`<= 30,720 B`, standalone IIFE factory exposing `window.__WsCapsulesRender` taking an explicit per-instance context object from `attach`).
   - Retain `attach(field)` skeleton (`L390..441`), mutable state (`L4,82,221`), `attach.revealCaret` (`L663..687`, `allowlist.tsv:30`), `listen("input", ...)` with `window.WsJank` (`L708..722`, `loaf-phase4-attribution.test.cjs:35`), `rememberPin` (`L775..776`, cleaned up by `detach()` at `L902`), keyboard/selection/topicPop/public `window.WsCapsules` (`L610..776`, `L893..1087`) in `capsules.js` (`<= 30,720 B`).
2. **Split `ws-input.js` (`36,663 B`, `872` L) into 2 standalone IIFEs `<= 30,720 B` per `(7100)`:**
   - Extract `L1..303` (`13,426 B` raw) into `ws-input-helpers.js` (`<= 30,720 B`, standalone IIFE exposing `window.__WsInputHelpers`).
   - Retain `L304..872` (`23,237 B` raw: `attach(target, options)` including `attach.syncMarkdown` `L434..447`, `attach.syncGrow` `L467..479` for `allowlist.tsv:120-121`, `window.WsJank` `L572` for `loaf-phase4-attribution.test.cjs:36`, `get`, `sweep`, `stripMentions`, and `window.WsInput`) in `ws-input.js` (`<= 30,720 B`).
3. **Split `gal-launch.js` (`44,199 B`, `791` L) into 2 standalone IIFEs `<= 30,720 B` safe under `"\n;\n"` per `(7100)`:**
   - Extract `L275..305` (`mk(doc, ...)`, `mkBtn(doc, ...)`, `mkInput(doc, ...)`, `isAbsPath`, `parseGlobalUrl`, `errText`) + `L409..786` (`attachLauncher(deps, o)`) into `gal-launch-helpers.js` (`<= 30,720 B`, standalone IIFE exposing `window.__WsGalLaunchHelpers` and CJS `module.exports`, with zero module-top-level `document`/`window` capture).
   - Retain helper bridge resolution `(W && W.__WsGalLaunchHelpers) || (typeof module !== "undefined" && module.exports ? require("./gal-launch-helpers.js") : null)` ahead of `attachSc` (so `attachSc` at `L14` invokes `helpers.mk(doc, ...)`/`helpers.mkBtn(doc, ...)` with live `doc`), `attachSc` (`L7..274`, `17,296 B`, keeping `attachSc.watch` `L203..250` for `allowlist.tsv:217`) + tool registry (`L306..407`: `TOOLS`, `SCRATCHPAD`, `BUILTIN_TOOLS`, `normalizeDef`, `register`, `unregister`, `snapshotTools`, `tools`, `isGlobalEnabled`) + `attach(o)` delegation + `api` / `module.exports` / `W.WsGalLaunch` (`L788..790`) in `gal-launch.js` (`<= 30,720 B`).
4. **Update Go embed, bundle lists, and Go tests:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go:29` per `(7101)`: add `assets/capsules-*.js assets/ws-input-*.js assets/gal-launch-*.js` (replacing `assets/gal-launch-weather.js` with `assets/gal-launch-*.js`; preserve any `assets/ext-chat-drawer-room.css` addition if `261224-feat-ext-chat-ui-polish-and-mail-docked-header` landed first). Do not edit any script/style slices in `pages.go`.
   - `agents-plugin-tool/internal/wsdashboard/script_bundles.go`: insert `"capsules-helpers.js", "capsules-render.js"` before `"capsules.js"` and `"ws-input-helpers.js"` before `"ws-input.js"` in `dashboardMentionScriptFiles` (`:21`); insert `"gal-launch-helpers.js"` before `"gal-launch.js"` in `dashboardCardsLeadScriptFiles` (`:24`).
   - `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go:183`: add `"capsules-helpers.js", "capsules-render.js", "capsules.js"`, `"ws-input-helpers.js"` (before `"ws-input.js"`), and `"gal-launch-helpers.js", "gal-launch.js"` in `TestFrameScriptSourceMapSubFiles` (leave `:413-425` synthetic map untouched).
   - `agents-plugin-tool/internal/wsdashboard/note_images_test.go:55`: switch `assets/capsules.js` eval to `require(require("node:path").resolve("testdata/asset-source.cjs")).readAssetSource("wsdashboard", "capsules.js")` (matching `:53`).
   - `agents-plugin-tool/internal/wsdashboard/selection_composer_test.go:354`: switch `'capsules.js'` and `'ws-input.js'` (or all 4 entries) to `require(path.resolve('testdata/asset-source.cjs')).readAssetSource('wsdashboard', n)` (matching `:355-356`).
5. **Update `testdata/asset-source.cjs` and all direct Node / Playwright readers:**
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38`: add `"capsules.js": ["capsules-helpers.js", "capsules-render.js", "capsules.js"]`, `"ws-input.js": ["ws-input-helpers.js", "ws-input.js"]`, and `"gal-launch.js": ["gal-launch-helpers.js", "gal-launch.js"]` to `fragments` (automatically covering the 7 existing `readAssetSource` callers).
   - Migrate the 12 raw pure-Node unit test readers to `readAssetSource('wsdashboard', ...)`: `testdata/capsules.test.cjs:76`, `testdata/ws-input.test.cjs:10,13`, `testdata/textrefs.test.cjs:423`, `testdata/textfiles-harness.cjs:10` (`assets/ws-input.js`, `assets/capsules.js`), `testdata/composer-md-ime-undo.test.cjs:8`, `testdata/composer-md-render.test.cjs:8`, `testdata/composer-scroll-follow.test.cjs:163`, `mailbox-badge.test.js:159`, `frontend-voice-phase3.test.js:11`, `frontend-voice-input-badge.test.js:304`, `frontend-voice-shared-inputs.test.js:738`, and `frontend-compact-composer.test.js:668`.
   - Update `testdata/loaf-phase4-assets.test.cjs:6-10`: add `'capsules-helpers.js'`, `'capsules-render.js'`, `'ws-input-helpers.js'` to `assets.wsdashboard` and remove `'capsules.js'` from `grandfathered` (omit `gal-launch-helpers.js` because `loaf-phase4-assets.test.cjs` tracks only Phase-4 LoAF composer/dashboard assets and does not list `gal-launch.js`).
   - Update the 7 raw Playwright browser test readers:
     - `testdata/gal-launch-scroll.browser.cjs:30,50`: inject `../assets/gal-launch-helpers.js` before `../assets/gal-launch.js` and match both files in the `:50` forced-layout stack check.
     - Migrate `testdata/capsules.browser.cjs:18,56,78,104`, `testdata/composer-inline.browser.cjs:22`, `testdata/note-typing.browser.cjs:31`, `testdata/composer-controls-and-meter.browser.cjs:79,207`, `testdata/compact-composer.browser.cjs:211`, and `testdata/composer-bang.test.cjs:101,115,829,834` (Playwright-backed `node --test`) to `readAssetSource('wsdashboard', ...)`.

### Result (5b9057b1) - 2026-12-24

- **Landed (`5b9057b13c7674e70e1cc4301daa95b47b438c2b`):**
  - Split `capsules.js` (61,087 B) -> `capsules-helpers.js` (19,716 B, `window.__WsCapsulesHelpers`), `capsules-render.js` (19,230 B, `window.__WsCapsulesRender` per-instance context factory), and `capsules.js` (27,187 B, retaining `attach`, `attach.revealCaret`, `window.WsJank`, mutable state, and `window.WsCapsules`).
  - Split `ws-input.js` (36,663 B) -> `ws-input-helpers.js` (13,775 B, `window.__WsInputHelpers`) and `ws-input.js` (24,187 B, retaining `attach`, `attach.syncMarkdown`, `attach.syncGrow`, `window.WsJank`, and `window.WsInput`).
  - Split `gal-launch.js` (44,199 B) -> `gal-launch-helpers.js` (22,709 B, `window.__WsGalLaunchHelpers` + CJS `module.exports`, zero top-level `document`/`window` capture) and `gal-launch.js` (22,924 B, retaining `attachSc`, `attachSc.watch`, tool registry, `attach` delegation, and `module.exports`/`window.WsGalLaunch`).
  - Updated `pages.go:29` (`//go:embed` only), `script_bundles.go:21,24`, `jank_sourcemap_test.go:183`, `note_images_test.go:55`, `selection_composer_test.go:354`, `testdata/asset-source.cjs:38`, `testdata/loaf-phase4-assets.test.cjs:6-10`, 12 pure-Node unit readers, and 7 Playwright browser readers. All guarded paths (`pages.go` slices, `allowlist.tsv`, `asset_source_test.go`, `script_bundles_test.go`, `harness_name_scan_test.go`, `.gitattributes`, `gallery-launch.test.cjs`, `loaf-phase4-attribution.test.cjs`, `cards-gallery-global.js`, `cards-unit.js`, `ext-chat-drawer*.css`, `dashboard-settings*`) untouched.
- **Verification:**
  - All 7 JS files verified `<= 30,720 B`, LF-only (`CR=0`), `node --check` pass, ending with `})();\n`; `gofmt -l`, `go vet ./internal/wsdashboard`, and untouched-path `git diff --exit-code` pass.
  - Go suites: focused `internal/wsdashboard` bundle/sourcemap/asset tests pass; full `go test -timeout 20m ./internal/wsdashboard` pass (`915.989s`); `go test ./internal/frontendcontract` pass; `TestCommonCodeHasNoHarnessNameBranch` pass; `TestTestwaitRatchet|TestWindowsTestStaticGuards` pass; `go test -tags browser -c -o /dev/null ./internal/wsdashboard` pass.
  - Node pure-unit suites: 17/18 pass (269/270 tests; 1 failure in untouched `testdata/composer-indent-highlight.test.cjs:276` verified pre-existing on `843551a3`, with all 3 `ws-input` tests passing).
  - Opt-in Playwright suites: `gal-launch-scroll.browser.cjs`, `capsules.browser.cjs`, `composer-inline.browser.cjs`, `composer-controls-and-meter.browser.cjs`, and `codex-resets.browser.cjs` pass; pre-existing harness failures in `note-typing.browser.cjs` (`topicNoteEntries`), `compact-composer.browser.cjs` (`wsWritePhase`, all `WsInput` assertions pass), `usage-footer.browser.cjs`, `usage-popover.browser.cjs`, `usage-agy.browser.cjs`, and 6/18 `composer-bang.test.cjs` cases verified pre-existing on base `843551a3`.
- **Review (`full`, 4 uncapped `:large` read-only lenses over `843551a3..5b9057b1`):**
  - `code-review-correctness` (`unmannedprowessprowlingmotivate`): clean (2026-12-24T05:04:00Z).
  - `code-review-fit` (`banisterhurlertrickilytrout`): clean (2026-12-24T04:57:48Z).
  - `code-review-test` (`abridgehazelnutoutscorecase`): clean with 1 optional minor (`loaf-phase4-assets.test.cjs:7` inherits 40,960 B ceiling; all current outputs `<= 30,720 B`) (2026-12-24T05:00:39Z).
  - `code-review-performance` (`auditiondrivablemassesscandal`): clean (2026-12-24T05:04:27Z).

## Verification

1. **Size, LF-only EOL, syntax, and untouched-file checks:**
   - Confirm `wc -c <= 30720`, 0 CR bytes (`! grep -l $'\r' ...`), and `node --check` pass on all 7 modified/added `.js` files (`capsules-helpers.js`, `capsules-render.js`, `capsules.js`, `ws-input-helpers.js`, `ws-input.js`, `gal-launch-helpers.js`, `gal-launch.js`).
   - Verify `gofmt -l` and `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`.
   - Verify `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsdashboard/asset_source_test.go agents-plugin-tool/internal/wsdashboard/testdata/gallery-launch.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-attribution.test.cjs agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js 'agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer*.css' 'agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*'`.
2. **Go suites** (use `ws/exec.locked` for full-package runs per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestScriptBundles|TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata|TestReadNamedScriptPartsSkipsEmptyOptionalPart|TestNoteImages|TestSelectionComposer|TestDashboardAssetSourceAssembly' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node unit & browser-contract tests:**
   - Pure-Node suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/gallery-launch.test.cjs testdata/capsules.test.cjs testdata/ws-input.test.cjs testdata/textrefs.test.cjs testdata/textfiles.test.cjs testdata/composer-md-ime-undo.test.cjs testdata/composer-md-render.test.cjs testdata/composer-scroll-follow.test.cjs testdata/composer-usercmd-v2.test.cjs testdata/composer-pending-nav.test.cjs testdata/composer-indent-highlight.test.cjs testdata/loaf-phase4-assets.test.cjs testdata/loaf-phase4-attribution.test.cjs mailbox-badge.test.js frontend-voice-phase3.test.js frontend-voice-input-badge.test.js frontend-voice-shared-inputs.test.js frontend-compact-composer.test.js)`
   - Opt-in Playwright browser tests (`testdata/gal-launch-scroll.browser.cjs`, `testdata/capsules.browser.cjs`, `testdata/composer-inline.browser.cjs`, `testdata/note-typing.browser.cjs`, `testdata/composer-controls-and-meter.browser.cjs`, `testdata/compact-composer.browser.cjs`, `testdata/composer-bang.test.cjs`, `testdata/codex-resets.browser.cjs`, `testdata/usage-footer.browser.cjs`, `testdata/usage-popover.browser.cjs`, `testdata/usage-agy.browser.cjs`): run under `ws/exec.locked` with `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH` if configured, or record explicit opt-in omission.
