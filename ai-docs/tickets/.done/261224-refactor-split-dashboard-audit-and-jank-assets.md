---
title: "Dashboard Audit·Jank 자산 모듈 4종 분할 리팩터링"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261224-refactor-split-dashboard-tracker-assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 347d96c407747341
sage-review-completeness-reviewed: 347d96c407747341
completed: 2026-12-24
---

# Split Oversized Dashboard Audit and Jank Assets (`dashboard-audit-window.js`, `dashboard-audit.js`, `dashboard-audit-rows.js`, `dashboard-jank.js`)

## Background

Four classic-JS dashboard fragments in `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's 40 KiB soft / 80 KiB hard byte size limits (`agents-plugin-tool/internal/mcp/git_merge_size.go`) and bundle distinct subsystems (6,793 lines / 305,541 bytes total):

- `dashboard-audit-window.js`: 1,694 lines / 87,619 B (`pages.go:170`)
- `dashboard-audit.js`: 1,836 lines / 76,043 B (`pages.go:171`)
- `dashboard-audit-rows.js`: 1,417 lines / 62,521 B (`pages.go:173`)
- `dashboard-jank.js`: 1,846 lines / 79,358 B (`pages.go:52`)

All four assemble inside the `dashboard.js` IIFE via `dashboardScriptFiles` (`pages.go:41-204`, joined with `""`; `//go:embed` at `pages.go:29` already includes `assets/dashboard-*.js`). This ticket is Wave 1 Batch 2A serial slot 3 (after `261224-refactor-split-dashboard-tracker-assets`).

## Decisions

- **Decompose all 4 audit/jank files into 13 cohesive classic-JS fragments (`(6927)=a`, `(6928)=a`, 2026-12-24 04:30 KST):** Split along existing logical sections inside the shared `dashboard.js` IIFE using `""` concatenation so every resulting file is strictly `< 35,840 B` (35 KiB) with zero new IIFE wrappers.
  - Rejected: Adding `.gitattributes` `ws-size-guard-bytes` overrides, ignoring size-guard warnings, or rewriting audit/jank logic into TypeScript in the same pass.
- **Behavior-preserving internal refactor (`T0 transparent`):** Zero runtime DOM, CSS, i18n, wire, store, API, or manifest changes. The assembled `dashboard.js` output must remain byte-for-byte identical to baseline (`TestDashboardAssetSourceAssembly` plus exact byte comparison).
- **Zero `allowlist.tsv` edits:**
  - Keep `auQueueMutations` (`dashboard-audit.js` L1769, `allowlist.tsv:44` `raf` `debt`) in `dashboard-audit.js` (Part 3).
  - Keep `auScheduleReconcile` (`dashboard-audit-rows.js` L163, `allowlist.tsv:42` `auScheduleReconcile2`) and `auYield` (`dashboard-audit-rows.js` L181, `allowlist.tsv:43` `auYield2`) in `dashboard-audit-rows.js` (Part 1).
  - `dashboard-audit-window.js` and `dashboard-jank.js` have zero `allowlist.tsv` rows.
- **Preserve `dashboard-jank.js` tail filename:** Keeping Part 3 (`L1210–1846`) named `dashboard-jank.js` preserves `jank_sourcemap_heavy_test.go:18,24` (`editFile` targeting `"THRESHOLD_MS: STALL_THRESHOLD_MS,"` at L1813) with zero test changes.
- **Outer `if` wrapper in `dashboard-audit-rows.js`:** The entire file is wrapped in `if (typeof doc !== "undefined" && typeof window !== "undefined" && $("convo") && window.WsAudit) { ... }` (`L3–L1417`). Under `""` concatenation in `dashboardScriptFiles`, Parts 1 and 2 remain open inside the `if` and Part 3 closes `}` at L1417 — identical runtime AST and semantics. Same applies to `var WsDoInspect = (function () { ... })();` (`dashboard-audit-window.js` L558–1694) and `var WsJank = (function () { ... })();` (`dashboard-jank.js` L3–1843). Update direct `vm` / `vm.Script` / `addScriptTag` / HTTP-injected script readers to load concatenated fragments (or use `testdata/asset-source.cjs`).
- **Leading doc comments stay attached:** Baseline line ranges include leading docblocks (`dashboard-audit-window.js` L554–557 docblock attached to `var WsDoInspect` at L558). Ranges are cohesion/size evidence, not mid-statement cuts.

## Constraints

- Every resulting fragment under `agents-plugin-tool/internal/wsdashboard/assets/` must be strictly `< 35,840 B` (35 KiB).
- Do not edit `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`.
- Do not add `.gitattributes` overrides for these files or their split fragments.
- Maintain exact load order in `agents-plugin-tool/internal/wsdashboard/pages.go:52,170-173` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:46`.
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

- 69652b9cdc62 (2026-12-14, commit): "Binding: ticket Decisions 3846/3882/3884 and Scope 4 - fetch only on modal open, explicit Refresh, and Server-tab Clear (DELETE then GET); zero polling/timers/SSE while closed; STALL_CAP stays 10." — bearing: constrains
- 0dd6f5f0025a (2026-12-14, commit): "Scoped popover layout scheduler jobs (wsReadPhase/wsWritePhase) to per-window owner 'au-wd-pop-' + win.id instead of shared 'au-wd-pop', and tracked copy feedback timers, hover showTimer/hideTimer." — bearing: constrains
- 82d11b4d1c73 (2026-12-14, commit): "auTime gained an optional class argument instead of changing its default, so .au-sysrow (auBuildSessionStart) keeps its bare time.row-time." — bearing: constrains
- b77453b55a2b (2026-12-14, commit): "Owner decision (3867): Preset A Quiet Ink is the only production style; it is now unconditional (no :root[data-wsdp-preset]/[data-wsdp-motion] attribute exists)." — bearing: constrains
- 0b5ac84481d6 (2026-12-06, commit): "A closed UI Stall Recorder left its inner aria-modal element visible to :not([hidden]) selectors inside a hidden scrim, permanently yielding scenery." — bearing: constrains
- 92082a4d191e (2026-11-23, commit): "Split Phase 3 search UI/state into standalone dashboard-audit-search.js (878 lines) and dashboard-audit-search.css (355 lines) with minimal hooks in dashboard-audit.js." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-{audit-window,audit,audit-rows,jank}.js (13 fragments), pages.go, asset_source_test.go, testdata/asset-source.cjs, and 18 JS/CJS readers (17 direct + 1 readAssetSource) |
| scope.surface | internal | Internal classic-JS fragments assembled into dashboard.js IIFE (pages.go#L41-L204), preserving window.WsAudit, window.WsAuditRows, window.WsJank, and WsDoInspect |
| scope.new_public_symbol | no | Verbatim split preserves all existing symbols and window globals |
| scope.new_type_contract | no | Behavior-preserving internal split; no wire, store, manifest, or type contract changes (T0 transparent) |
| scope.test_surface | existing | asset_source_test.go#L46, testdata/asset-source.cjs#L34, testdata/loaf-phase4-assets.test.cjs, and 17 direct JS/CJS test/harness readers (plus 1 transparent readAssetSource caller) in Phase 1 |
| complexity.reuse_points | confirmed | pages.go#L41-L204 (dashboardScriptFiles), asset_source_test.go#L46, testdata/asset-source.cjs#L34 (fragments map) |
| complexity.side_effect_risk | moderate | Splits open if block (dashboard-audit-rows.js#L3-L1417) and IIFEs (WsDoInspect, WsJank) across ""-joined fragments and updates 17 direct JS/CJS test/harness readers |
| risk.correctness | moderate | Verbatim ""-joined split requires exact load order across 13 fragments, attached docblocks, and updating every vm/addScriptTag/HTTP-injected reader to concatenate fragments |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; follows established dashboardScriptFiles and asset-source.cjs fragments patterns |
| risk.test | moderate | Existing Go, Node, and browser suites cover audit/jank readers; suites are not executed during ticket preparation |
| risk.security_or_contract | moderate | Must preserve allowlist.tsv#L42-L44, jank_sourcemap_heavy_test.go#L18-L24, loaf-phase4-assets.test.cjs budgets, and byte-identical assembled dashboard.js |

## Phases

### Phase 1: Split `dashboard-audit-window.js`, `dashboard-audit.js`, `dashboard-audit-rows.js`, and `dashboard-jank.js` Into 13 Cohesive Fragments

Decompose the 4 files verbatim into 13 ordered fragments inside `dashboardScriptFiles` and update `asset_source_test.go` plus all direct single-file JS/CJS readers.

#### Verified Split Plan (Baseline Cohesion & Byte Evidence on `532b975912a7`)

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js` (1,694 L / 87,619 B; `pages.go:170`):
   - `dashboard-audit-window.js` (Part 1, `L1–553`, **28,894 B** / 28.22 KiB): floating audit window renderer & body/meta/raw/events formatting (`auEsc`..`auBuildWindowDOM` L513).
   - `dashboard-audit-window-do.js` (Part 2, `L554–927`, **19,847 B** / 19.38 KiB): L554–557 docblock + `var WsDoInspect = (function () {` L558, highlight, BLOB classification, safe Markdown DOM.
   - `dashboard-audit-window-format.js` (Part 3, `L928–1286`, **20,460 B** / 19.98 KiB): `// --- display-only JS formatter` L928..`render()`.
   - `dashboard-audit-window-interact.js` (Part 4, `L1287–1694`, **18,418 B** / 17.99 KiB): `// --- interactions:` L1287..closing `})();`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit.js` (1,836 L / 76,043 B; `pages.go:171`):
   - `dashboard-audit-fetch.js` (Part 1, `L1–641`, **26,180 B** / 25.57 KiB): constants/state, `auSessionHarness` L56, `AU_SPANS_DEBOUNCE_MS` L310, `auRenderWindowBody` L443, `auFetchSession`..`auFetchResultEnvelope`.
   - `dashboard-audit-window-events.js` (Part 2, `L642–1355`, **30,314 B** / 29.60 KiB): `auFetchCallEnvelopes` L642..`auLoadMorePart`..`auAttachWindowEvents`..`auIsExternalAuditTrigger`.
   - `dashboard-audit.js` (Part 3, `L1356–1836`, **19,549 B** / 19.09 KiB): `// --- Lazy post-render hydration` L1356, `#convo` delegation, `resize`, `MutationObserver` L1758/1778 + `auQueueMutations` L1769 (`allowlist.tsv:44`), `window.WsAudit` L1814.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js` (1,417 L / 62,521 B; `pages.go:173`):
   - `dashboard-audit-rows.js` (Part 1, `L1–493`, **22,324 B** / 21.80 KiB): outer `if` open L3, state, DOM/row builders, `auScheduleReconcile` L163 (`allowlist.tsv:42`), `auYield` L181 (`allowlist.tsv:43`), `auReconcileRows`..`auEnqueue`.
   - `dashboard-audit-rows-sync.js` (Part 2, `L494–989`, **21,134 B** / 20.64 KiB): `auInitialSync` L494..`auBootRows` L616, preview loader, `auOpenAuditRow`..`auPopKindForDetails`.
   - `dashboard-audit-rows-pop.js` (Part 3, `L990–1417`, **19,063 B** / 18.62 KiB): `auBuildPopOpts` L990..compaction helpers, `auBootRows()` call L1403, `window.WsAuditRows` L1404, outer `}` L1417.
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank.js` (1,846 L / 79,358 B; `pages.go:52`):
   - `dashboard-jank-core.js` (Part 1, `L1–649`, **27,154 B** / 26.52 KiB): `var WsJank = (function () {`, constants/state, sourcemap resolver, crumbs/spans/staging/mergeStalls, `extractScripts`.
   - `dashboard-jank-ingest.js` (Part 2, `L650–1209`, **23,966 B** / 23.40 KiB): `recordLoafEntry` L650..`formatCrumbSummary`.
   - `dashboard-jank.js` (Part 3, `L1210–1846`, **28,238 B** / 27.58 KiB): `bundleIdentity` L1210, modal UI, `THRESHOLD_MS: STALL_THRESHOLD_MS,` L1813 (preserves `jank_sourcemap_heavy_test.go:18,24`), `})();`, `window.WsJank` L1844, `WsJank.start()` L1846.

#### Loader and Test Updates

*Note:* Baseline line citations in shared files (`pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`) are anchored on `532b975912a7` and will shift after blocker `261224-refactor-split-dashboard-tracker-assets` (and earlier Wave 1 slot 1) land. Execute after `261224-refactor-split-dashboard-tracker-assets` lands and locate entries by filename/symbol rather than fixed line numbers.

- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles`, baseline L52,170-173) and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`"dashboard.js"`, baseline L46): replace the 4 filenames with their ordered fragment lists (13 files total).
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` map, baseline L34): add `"dashboard-audit-window.js"`, `"dashboard-audit.js"`, `"dashboard-audit-rows.js"`, and `"dashboard-jank.js"` entries so `readAssetSource` callers stay transparent.
- **Direct JS/CJS readers to update (concatenate ordered fragments or route through `readAssetSource`):**
  - `dashboard-audit-window.js`: `frontend-audit.test.js:6`, `frontend-wsdo-preview.test.js:6,1546`, `frontend-audit-spans.test.js:11`, `testdata/session-swap-audit-bootstrap-composer.test.cjs:8,88` (stem-only `source('dashboard-audit-window')` via `fs.readFileSync` + VM; update `source()` to route split stems through `readAssetSource`).
  - `dashboard-audit.js`: `frontend-audit.test.js:7`, `frontend-wsdo-preview.test.js:7,1546`, `frontend-audit-rows.test.js:293,1459,1645`, `frontend-audit-spans.test.js:138,192` (`AU_SPANS_DEBOUNCE_MS`..`auRenderWindowBody` in Part 1), `testdata/conv-live-harness.cjs:17`, `frontend-harness-switch.test.js:601` (`auSessionHarness` in Part 1), `testdata/session-swap-audit-bootstrap-composer.test.cjs:8,88` (stem-only `source('dashboard-audit')`).
  - `dashboard-audit-rows.js`: `frontend-audit-rows.test.js:7`, `frontend-reentry-pacing.test.js:12`, `frontend-loaf-phase1.test.js:155` (`auBootRows` in Part 2), `frontend-idle.test.js:409`, `frontend-wsdo-preview.test.js:1546`, `testdata/conv-live-call-graft.browser.cjs:15`, `testdata/conv-live-harness.cjs:14`, `testdata/session-reentry-burst.test.cjs:40`, `testdata/conv-turn-summary.test.cjs:12`, `testdata/session-swap-audit-bootstrap-composer.test.cjs:8,189` (stem-only `source('dashboard-audit-rows')`).
  - `dashboard-jank.js`:
    - `testdata/jank-recorder.test.cjs:8,159` (`vm.runInNewContext` executes full script — must load all 3 fragments concatenated).
    - `testdata/jank-inline.browser.cjs:14,26` (injects full recorder into HTTP-served script — must load all 3 fragments concatenated) and `testdata/jank-modal.browser.cjs:6,24` (`page.addScriptTag` executes full script — must load all 3 fragments concatenated).
    - `frontend-loaf-phase1.test.js:574,601` (`vm.runInContext` executes full script — must load all 3 fragments concatenated; preserve its `WS_LOAF_BASE` `git show` fallback at L10-11 when reading fragments).
    - `testdata/loaf-phase4-assets.test.cjs:7,10,19`: remove `'dashboard-jank.js'` from `grandfathered` (L10; all 3 fragments `< 35,840 B < 40,960 B`), list all 3 fragments in `assets.wsdashboard` (L7), and add them to the non-standalone `vm.Script` skip list at L19 (L22-23 already validates assembled `wswhiteboard/stream.js` and `wsdashboard/dashboard.js` syntax via `readAssetSource`).
- **Already transparent via `readAssetSource` (verify green after `asset-source.cjs` update; no file edit expected):**
  - `testdata/wbupdate-virtualstore-perf.test.cjs:16` (already calls `readAssetSource`; `MutationObserver` rAF in `dashboard-audit.js` Part 3).
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_heavy_test.go:18,24`: preserved unchanged via Part 3 = `dashboard-jank.js`.

#### Out of Scope

- Splitting `dashboard-audit-plan.js`, modifying audit/jank runtime behavior or CSS, or editing `allowlist.tsv`.

#### Verification

1. Byte-size & exact-assembly check against pre-split `HEAD` (after blocker lands):
   - Confirm `wc -c` of all 13 output files under `agents-plugin-tool/internal/wsdashboard/assets/` is strictly `< 35,840`.
   - Confirm each concatenated group matches pre-split `HEAD` verbatim (`cmp <(git show HEAD:agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js) <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window-do.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window-format.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window-interact.js)`, and the equivalent `cmp` for `dashboard-audit`, `dashboard-audit-rows`, and `dashboard-jank`).
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestAuditCSSUsesAuPrefix' ./internal/wsdashboard)`
3. `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-audit.test.js frontend-audit-spans.test.js frontend-audit-rows.test.js frontend-reentry-pacing.test.js frontend-wsdo-preview.test.js frontend-loaf-phase1.test.js frontend-harness-switch.test.js frontend-idle.test.js testdata/jank-recorder.test.cjs testdata/loaf-phase4-assets.test.cjs testdata/session-reentry-burst.test.cjs testdata/session-swap-audit-bootstrap-composer.test.cjs testdata/conv-turn-summary.test.cjs testdata/wbupdate-virtualstore-perf.test.cjs)`
4. `npm run --prefix agents-plugin-tool/frontend contract`
5. `npm run --prefix agents-plugin-tool/frontend test:node` (also covers `session-swap-audit-bootstrap-composer`, `conv-live-call-graft`, and all standalone `testdata/*.test.cjs` suites)
6. Optional browser/heavy lanes when available (if Playwright is unavailable, run `(cd agents-plugin-tool/internal/wsdashboard && for f in testdata/conv-live-call-graft.browser.cjs testdata/jank-inline.browser.cjs testdata/jank-modal.browser.cjs; do node --check "$f" || exit 1; done)` as a syntax fallback and explicitly report the skipped browser lane in the phase result):
   - `(cd agents-plugin-tool && go test -tags heavy -count=1 -run 'TestDevAssetsRecomputesSourceMap' ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -tags browser -count=1 -run 'TestAuditViewBrowser|TestAuditViewPhase2Browser|TestAuditViewPhase3Browser|TestAuditRowsBoundBrowser|TestAuditRowsClient|TestConversationLiveCallGraftBrowser|TestJankRecorderContracts|TestJankModalBrowser|TestFrontendLoafPhase1Contracts|TestFrontendLoafPhase4Contracts|TestFrontendWsdoPreviewContracts' ./internal/wsdashboard)`
7. Confirm `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty and `.gitattributes` is untouched.

### Result (d0102a3d0e) - 2026-12-24

- **Landed commits (`eb13cdf2a44d..d0102a3d0e`):**
  - `2faede8138`: Split `dashboard-audit-window.js`, `dashboard-audit.js`, `dashboard-audit-rows.js`, and `dashboard-jank.js` verbatim into 13 ordered classic-JS fragments (all `< 35,840 B`, max `30,314 B`, total `305,541 B`) and updated `pages.go` (`dashboardScriptFiles`), `asset_source_test.go`, and `testdata/asset-source.cjs` (`fragments`).
  - `067e987ff4`: Updated all 17 listed direct JS/CJS test and harness readers to load concatenated fragments via `readAssetSource` (preserving `WS_LOAF_BASE` pre-split/post-split fallback in `frontend-loaf-phase1.test.js` and updating `testdata/loaf-phase4-assets.test.cjs` to drop `dashboard-jank.js` from `grandfathered` and list all 3 jank fragments).
  - `d0102a3d0e`: Routed the additional dynamic asset reader `testdata/conv-sumi-behavior.test.cjs:8` (`dashboard-<name>.js`) through `readAssetSource` after `npm run test:node` surfaced 3 `auOpenDoGroup` failures.
- **Per-fragment byte sizes (`wc -c`, all strictly `< 35,840 B`):**
  - `dashboard-audit-window.js`: `28,894 B`; `dashboard-audit-window-do.js`: `19,847 B`; `dashboard-audit-window-format.js`: `20,460 B`; `dashboard-audit-window-interact.js`: `18,418 B`.
  - `dashboard-audit-fetch.js`: `26,180 B`; `dashboard-audit-window-events.js`: `30,314 B`; `dashboard-audit.js`: `19,549 B`.
  - `dashboard-audit-rows.js`: `22,324 B`; `dashboard-audit-rows-sync.js`: `21,134 B`; `dashboard-audit-rows-pop.js`: `19,063 B`.
  - `dashboard-jank-core.js`: `27,154 B`; `dashboard-jank-ingest.js`: `23,966 B`; `dashboard-jank.js`: `28,238 B`.
- **Verification:**
  - `cmp` of each concatenated group against base `eb13cdf2a44d`: 0-diff for all 4 groups; full assembled `dashboard.js` SHA-256 `07470b9be1d7bc083e964292cbae42833da04018f46b1cf9d5585b93dadf5276` (`4,619,805 B`) bit-for-bit identical to base.
  - `git diff eb13cdf2a44d -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes '*.css'`: empty.
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestAuditCSSUsesAuPrefix' ./internal/wsdashboard)`: PASS (`2.479s`).
  - `npm run --prefix agents-plugin-tool/frontend contract`: PASS (`6.043s`; `TestFrontendSourceContract*` and `TestJSTestwaitRatchet` green).
  - `npm run --prefix agents-plugin-tool/frontend test:node`: PASS (exit 0 across all standalone `testdata/*.test.cjs` suites, including `conv-sumi-behavior.test.cjs` 15/15).
  - Targeted Node tests (14 suites): 310/310 PASS; `frontend-idle.test.js` targeted L409 test (`--test-name-pattern='controls flip|audit boundary'`) 1/1 PASS (3 pre-existing untouched-CSS failures in `frontend-idle.test.js` kept out of scope per lead).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS; `node --check` on 3 `.browser.cjs` files: OK.
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -tags heavy -count=1 -run 'TestDevAssetsRecomputesSourceMap' ./internal/wsdashboard)`: PASS (`3.853s`).
  - Targeted `-tags browser` (11 tests): 9/11 PASS (`TestAuditViewBrowser`, `TestAuditViewPhase2Browser`, `TestAuditViewPhase3Browser`, `TestAuditRowsClient`, `TestFrontendLoafPhase1Contracts`, `TestFrontendLoafPhase4Contracts`, `TestFrontendWsdoPreviewContracts`, `TestJankModalBrowser`, `TestJankRecorderContracts`); 2 pre-existing unrelated failures (`TestAuditRowsBoundBrowser` 224!=225 against SHA-256-identical embedded `dashboard.js`, `TestConversationLiveCallGraftBrowser` `ReferenceError: entriesBox` in untouched `dashboard-conversation.js:695`) kept out of scope per lead.
- **Review:** `full` (4/4 uncapped `:large` read-only lenses — `correctness`, `fit`, `test`, `performance` — unanimously clean over `eb13cdf2a44d..d0102a3d0e`, 3 minor notes in `fit`, zero escalations, clean receipts recorded).

