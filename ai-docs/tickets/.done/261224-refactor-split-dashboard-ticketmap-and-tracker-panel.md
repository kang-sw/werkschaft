---
title: "대시보드 자산 Wave 2 Slot 1(dashboard-ticketmap·tracker-panel) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A pages.go serial slot 1 (dashboard-ticketmap.js, tracker-panel.js)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d3d70b773664146f
sage-review-completeness-reviewed: d3d70b773664146f
completed: 2026-12-24
---

# Split Oversized Dashboard Assets (`dashboard-ticketmap.js`, `tracker-panel.js`) Into 6 Verbatim Fragments `<= 30 KiB`

## Background

Two clean classic-JS fragments under `agents-plugin-tool/internal/wsdashboard/assets/` sit at the top of the Wave 2 `pages.go` backlog (`35–60 KiB` band, zero `allowlist.tsv` rows, zero `.gitattributes` overrides, and zero overlap with any live `ready/` ticket) on `develop @ 86b6c5b7a072` (byte-identical on current `HEAD c2cf60f4e060`, LF-only):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js` (`61,276 B`, `1,394` lines; `pages.go:125`, `dashboardScriptFiles`, covered by `//go:embed assets/dashboard-*.js` at `pages.go:29`)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-panel.js` (`58,036 B`, `719` lines; `pages.go:421`, `trackerScriptFiles`, covered by `//go:embed assets/tracker-*.js` at `pages.go:29`)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A `pages.go` serial slot 1 splits these 2 files verbatim into 6 ordered classic-JS fragments, each `<= 30 KiB` (`<= 30,720 B`, max `21,541 B` / `21.04 KiB`), with byte-identical assembled `dashboard.js` and `tracker.js` outputs.

## Decisions

- **Verbatim comment-attached classic-JS split (`T0 transparent`):** Split along existing logical boundaries with `""` concatenation inside their enclosing IIFEs (`dashboardScriptFiles` and `trackerScriptFiles`), keeping every leading declaration comment attached to its declaration and producing byte-for-byte identical concatenated outputs vs pre-split `HEAD`. Zero standalone IIFE wrappers, zero runtime DOM/CSS/i18n/API changes, zero `allowlist.tsv` or `.gitattributes` edits.
- **`(6967)` (auto-confirmed technical) Exact 6-fragment split layout** (comment-attached boundaries and exact byte totals verified on `develop @ 86b6c5b7a072` / `HEAD c2cf60f4e060`, all `<= 21.1 KiB`, LF-only):
  1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js` (`61,276 B`, `1,394 L`) -> 3 verbatim fragments in `dashboardScriptFiles` (`pages.go:125`, replacing `"dashboard-ticketmap.js"` in order):
     - `dashboard-ticketmap.js` (`L1–440`, `20,829 B` / `20.34 KiB`): IIFE opener (`L41`), constants, `// tm:pure-begin`..`// tm:pure-end` pure helpers (`tmDefaults`, `tmView`, `tmPrefs`, `tmDerive` at `L42–266`), `S`/`G`/`E` state, dock wiring, DOM builders, selection/hooks (`L439` closes `hooks()`, `L440` blank).
     - `dashboard-ticketmap-ui.js` (`L441–913`, `19,845 B` / `19.38 KiB`): `L441–444` doc comment + `function build()` (`L445`), `buildFull()`, view/bar/filter/search/inspector/sheet/popover/state/notice UI.
     - `dashboard-ticketmap-lifecycle.js` (`L914–1394`, `20,602 B` / `20.12 KiB`): `function cancelLoad()` (`L914`), `fetchGraph()`, `loaded()`, full view, file open, dock lifecycle, `open`/`expand`/`close`/`toggle`, keyboard/focus handlers (`function onKey(e)` `L1271`..`// onDockKey` `L1315`), `return api;`, and closing `})();` (`L1394`).
     - Exact sum: `20,829 + 19,845 + 20,602 = 61,276 B`.
  2. `agents-plugin-tool/internal/wsdashboard/assets/tracker-panel.js` (`58,036 B`, `719 L`) -> 3 verbatim fragments in `trackerScriptFiles` (`pages.go:421`, replacing `"tracker-panel.js"` in order):
     - `tracker-panel.js` (`L1–194`, `15,387 B` / `15.03 KiB`): `NK`, `snippet`, `STATUS_EV`, `assigneeOf`, `statusEv`, `CC_KEY`, `ccNoticeTxt`, `projectedFeedTxt`, `feedEntries`, read map, `cardNotify`, `fmtSize`, `mentionChips`, `attChips`, `panelState`/`scopeList`/`scopeOf`/`panelMode`, `TODAY`/`todayFilter` (`L194` closes `todayFilter`).
     - `tracker-panel-views.js` (`L195–486`, `21,108 B` / `20.61 KiB`): full 10-line search-box docblock (`L195–204`) + `SQ`/`SIDS`/`SERR`/`FILT` (`L205`), `SEARCH_DEBOUNCE` (`L206`), search state/debounce/filter helpers (`matchItem`/`searchState`/`searchFor` `L207–252`), `todayBar`, `filterEmpty`, closed-window helpers (`CLOSED_DAYS`/`CLOSED`/`addClosed` `L306–322`), `ctxTree`/`foldCtl`/`moreRow`/`treeHtml`, `listMine`, `answerTxt`, `listReceived`, `listRelated`.
     - `tracker-panel-lists.js` (`L487–719`, `21,541 B` / `21.04 KiB`): `L487–488` doc comment + `relSecHtml` (`L489`), `listGiven`, `team*`, `listTeam`, `allRows`, `listAll`, `scopeChip`, `LISTS`, `panelBody`, `VIEW_ICON`, `cardPanel`, `panelHtml`, `scopeHasToday`.
     - Exact sum: `15,387 + 21,108 + 21,541 = 58,036 B`.
- **Loader, contract-test, and direct-reader updates:**
  - `agents-plugin-tool/internal/wsdashboard/pages.go`: replace `"dashboard-ticketmap.js"` (`L125`) and `"tracker-panel.js"` (`L421`) with their ordered 3-fragment slices (`//go:embed` at `pages.go:29` already covers `assets/dashboard-*.js` and `assets/tracker-*.js`).
  - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:46,50`: update expected assembled lists for `"dashboard.js"` and `"tracker.js"`.
  - `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go:12-75,199-219` (`(6970)` auto-confirmed technical):
    - Update `TestTicketMapAssetPositions` (`L29-45`) expected consecutive sequence after `dashboard-drawer.js` to: `dashboard-ticketmap.js`, `dashboard-ticketmap-ui.js`, `dashboard-ticketmap-lifecycle.js`, `dashboard-ticketmap-viewb.js`, `dashboard-ticketmap-geom.js`, `dashboard-ticketmap-date.js`, `dashboard-ticketmap-graph.js`.
    - Update `TestTicketMapScriptScope` (`L47-75`) to validate the concatenation of the 3 base fragments (`dashboard-ticketmap.js` + `dashboard-ticketmap-ui.js` + `dashboard-ticketmap-lifecycle.js`) as one base IIFE (`opener` + `"  })();"` + no top-level function), while retaining the existing single-file checks for `-viewb`, `-geom`, `-date`, and `-graph`.
    - Update `TestTicketMapSourcesNameNoRepositoryTickets` (`L199-219`, specifically `L203-207`) to add `"assets/dashboard-ticketmap-ui.js"` and `"assets/dashboard-ticketmap-lifecycle.js"` alongside `"assets/dashboard-ticketmap.js"` so the shipped-surface repository-ticket guard covers all 3 split fragments.
  - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38`: register `"dashboard-ticketmap.js"` (3 fragments) and `"tracker-panel.js"` (3 fragments) in `fragments`.
  - Direct raw `fs.readFileSync` test readers (update to read assembled/concatenated source via `readAssetSource` or explicit fragment list):
    - `agents-plugin-tool/frontend/src/lib/command-shortcut.test.ts:64-70`: slices `"    function onKey(e) {"` .. `"    // onDockKey"` (`L1271..1315`, now in `dashboard-ticketmap-lifecycle.js`) -> read `dashboard-ticketmap-lifecycle.js` (or concatenated 3 fragments).
    - `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-voice-ticketmap-overlays.test.cjs:9-10,153-154,233,285`: switch `asset('dashboard-ticketmap.js')` (or `asset()`) to use `readAssetSource('wsdashboard', name)` so the complete 3-fragment base IIFE is loaded.
    - `agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-state.test.cjs:15-22`: reads `// tm:pure-begin`..`// tm:pure-end` (`L42-266`, all inside Part 1 `dashboard-ticketmap.js`); verify green (or route through `readAssetSource`).
    - `agents-plugin-tool/internal/wsdashboard/tracker_projection_adapter.test.js:254`: switch raw `fs.readFileSync` of `tracker-panel.js` to `readAssetSource('wsdashboard', 'tracker-panel.js')`.
    - `agents-plugin-tool/internal/wsdashboard/tracker_projection_render.test.js:7`: switch raw `fs.readFileSync` of `tracker-panel.js` to `readAssetSource('wsdashboard', 'tracker-panel.js')`.
  - `ai-docs/ref/tracker-mockup/index.html:88`: update `var files` to replace `'tracker-panel.js'` with `'tracker-panel.js'`, `'tracker-panel-views.js'`, `'tracker-panel-lists.js'` in order so the reference mockup stays loadable.
- **Rejected alternatives:**
  - Including `capsules.js` (`61,087 B`, explicit `//go:embed`, `script_bundles.go:21` `"\n"` join caveat, `allowlist.tsv:30`, 20 readers) or `dashboard-frames.js` (`57,668 B`, `allowlist.tsv:78`, 31 readers) in Slot 1 was deferred to dedicated Slot 2+ tickets so Slot 1 lands quickly with zero `allowlist.tsv` or `script_bundles.go` friction.
  - Cutting `dashboard-ticketmap.js` at `L444/445` or `tracker-panel.js` at `L197/198`, `L204/205`, or `L488/489` was rejected because those cuts split or detach leading docblocks (`dashboard-ticketmap.js:441-444`, `tracker-panel.js:195-204`, `tracker-panel.js:487-488`) from their declarations.
  - Fragment filenames contain zero harness tokens (`claude`, `codex`, `agy`, `antigravity`, `pi`, `pi-rpc`, `werk` per `harness_name_scan_test.go:292-294`), avoiding `harness_name_scan_test.go` churn.

## Constraints

- `T0 transparent`: zero runtime behavior, DOM, CSS, i18n, or bundle contract changes.
- Every resulting fragment (`dashboard-ticketmap.js`, `dashboard-ticketmap-ui.js`, `dashboard-ticketmap-lifecycle.js`, `tracker-panel.js`, `tracker-panel-views.js`, `tracker-panel-lists.js`) must measure `<= 30,720 B` (`30 KiB`) with LF line endings and concatenate byte-for-byte identically to pre-split `HEAD`.
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv`, `.gitattributes`, `internal/wsdashboard/assets/generated/`, or `internal/wsagent/harness_name_scan_test.go`.
- Verify `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go:614-662`) stays green (Wave 1 range-sweep guardrail for `pages.go` fragment filename additions).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)

## Prior Decisions

- `e57f606b` (2026-12-24, commit): "T0 transparent verbatim mechanical split under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a): all nine fragments are < 35,840 B, LF-only, and concatenate byte-identically to pre-split HEAD." — bearing: supports
- `55b09690` (2026-12-18, commit): "The selector moved out of dim into the shell's cached overlay discovery. Check both the inactive owner and visible dim selector, with hidden/show behavior covered by shell-post-layout.test.cjs." — bearing: constrains
- `6d2cdd24` (2026-12-17, commit): "Hidden tabs must stop search, row, wiki and stream work while the thread and unread delivery stay current. Managed wiki frames release their browsing context when hidden." — bearing: constrains
- `fa150984` (2026-12-16, commit): "Decision 5201 requires T0 client-only camera preservation without changing the graph payload, public API or stores." — bearing: constrains
- `7be699fb` (2026-12-16, commit): "Phase 2 of 261215-feat-dashboard-swap-timeout-ticketmap-usage-and-git-marks requires deterministic, cancellable main-thread work, one cache entry per mounted map and publication on completion." — bearing: constrains
- `892bc5d9` (2026-11-29, commit): "Updated dashboardScriptFiles in pages.go, asset_source_test.go, ticketmap_assets_test.go, and all 14 Node test loaders that directly referenced dashboard-lifecycle.js." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 2 classic-JS assets split into 6 fragments plus `pages.go`, `asset_source_test.go`, `ticketmap_assets_test.go`, `testdata/asset-source.cjs`, 4-5 direct test readers, and `ai-docs/ref/tracker-mockup/index.html` |
| scope.surface | internal | Verbatim `""`-concatenated classic-JS fragment split inside existing `dashboard.js` and `tracker.js` IIFEs |
| scope.new_public_symbol | no | Concatenated runtime scripts are byte-for-byte identical to pre-split `HEAD` |
| scope.new_type_contract | no | Zero DOM, CSS, i18n, HTTP, or JS runtime API contract changes |
| scope.test_surface | existing | Updates existing contract/reader tests (`asset_source_test.go`, `ticketmap_assets_test.go`, `testdata/asset-source.cjs`, 4-5 direct Node/TS test readers) and runs `TestCommonCodeHasNoHarnessNameBranch` |
| complexity.reuse_points | confirmed | Directly follows Wave 1 `pages.go` + `testdata/asset-source.cjs` (`L38-39`) verbatim fragment convention (`261224-refactor-split-dashboard-tracker-assets`, `e57f606b`) |
| complexity.side_effect_risk | moderate | Touches shared `pages.go` script lists and 5 direct raw-file test readers; zero `allowlist.tsv`, `.gitattributes`, or generated bundle edits |
| risk.correctness | moderate | Exact verbatim `""` concatenation, comment-attached cut points (`dashboard-ticketmap.js:440/441,913/914`, `tracker-panel.js:194/195,486/487`), and IIFE scope validation in `ticketmap_assets_test.go` |
| risk.fit | low | Follows established Wave 1 `pages.go` serial-slot pattern and `//go:embed assets/dashboard-*.js` / `assets/tracker-*.js` (`pages.go:29`) |
| risk.test | moderate | Direct `fs.readFileSync` test readers and `TestTicketMapAssetPositions`/`TestTicketMapScriptScope` must be updated atomically with the split |
| risk.security_or_contract | moderate | Preserves byte-identical `dashboard.js`/`tracker.js` IIFE scope, `TestCommonCodeHasNoHarnessNameBranch` token rules (`harness_name_scan_test.go:292-294`), and zero `allowlist.tsv` churn |

## Phases

### Phase 1: Split `dashboard-ticketmap.js` and `tracker-panel.js` Into 6 Verbatim Fragments `<= 30 KiB`

Split both files along the verified comment-attached boundaries in `## Decisions`, update `pages.go`, `asset_source_test.go`, `ticketmap_assets_test.go`, `testdata/asset-source.cjs`, the 4–5 direct test readers, and `ai-docs/ref/tracker-mockup/index.html`, and verify exact byte-for-byte assembly parity plus full regression suites.

Out of scope: `capsules.js`, `dashboard-frames.js`, `companion/default-pack/state-machine.js`, `dashboard-ticketmap-{viewb,geom,date,graph}.js`, `tracker-wiki.js`, `allowlist.tsv`, and `.gitattributes`.

Verification:
1. Byte-size, LF-only EOL, and exact-assembly parity against pre-split base commit (`PRE_SPLIT_SHA`, i.e. `HEAD` before committing the split or the pre-split parent commit post-commit):
   - Confirm `wc -c <= 30,720` and LF-only EOL (`! grep -l $'\r' agents-plugin-tool/internal/wsdashboard/assets/{dashboard-ticketmap,dashboard-ticketmap-ui,dashboard-ticketmap-lifecycle,tracker-panel,tracker-panel-views,tracker-panel-lists}.js`) on all 6 fragments.
   - `cmp <(git show "${PRE_SPLIT_SHA:-HEAD}:agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-ui.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-lifecycle.js)`
   - `cmp <(git show "${PRE_SPLIT_SHA:-HEAD}:agents-plugin-tool/internal/wsdashboard/assets/tracker-panel.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/tracker-panel.js agents-plugin-tool/internal/wsdashboard/assets/tracker-panel-views.js agents-plugin-tool/internal/wsdashboard/assets/tracker-panel-lists.js)`
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestTicketMapAssetPositions|TestTicketMapScriptScope|TestTicketMapSourcesNameNoRepositoryTickets|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard)`
3. `(cd agents-plugin-tool && go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent)`
4. `node --test agents-plugin-tool/internal/wsdashboard/testdata/session-swap-voice-ticketmap-overlays.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-state.test.cjs agents-plugin-tool/internal/wsdashboard/tracker_projection_adapter.test.js agents-plugin-tool/internal/wsdashboard/tracker_projection_render.test.js` (and `agents-plugin-tool/frontend/src/lib/command-shortcut.test.ts` via Verification 5's `npm run test:node` / `npm test`)
5. `npm run --prefix agents-plugin-tool/frontend contract` and `npm run --prefix agents-plugin-tool/frontend test:node` (run via `ws/exec.locked`)
6. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
7. Confirm `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes agents-plugin-tool/internal/wsdashboard/assets/generated/ agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` is empty.

### Result (1eca686f) - 2026-12-24

Split `dashboard-ticketmap.js` (`61,276 B`, `1,394 L`) and `tracker-panel.js` (`58,036 B`, `719 L`) verbatim into 6 LF-only fragments (`<= 21,541 B` each, exact byte-for-byte parity vs `d593496c5a299abf4e2ef8cb02ce155fc6025019`):
- `dashboard-ticketmap.js` (`20,829 B`, `440 L`), `dashboard-ticketmap-ui.js` (`19,845 B`, `473 L`), `dashboard-ticketmap-lifecycle.js` (`20,602 B`, `481 L`)
- `tracker-panel.js` (`15,387 B`, `194 L`), `tracker-panel-views.js` (`21,108 B`, `292 L`), `tracker-panel-lists.js` (`21,541 B`, `233 L`)

Updated `pages.go`, `asset_source_test.go`, `ticketmap_assets_test.go` (`TestTicketMapAssetPositions`, `TestTicketMapScriptScope`, and `TestTicketMapSourcesNameNoRepositoryTickets`), `testdata/asset-source.cjs`, 4 direct test readers (`command-shortcut.test.ts`, `session-swap-voice-ticketmap-overlays.test.cjs`, `tracker_projection_adapter.test.js`, `tracker_projection_render.test.js`), and `ai-docs/ref/tracker-mockup/index.html`. Left `ticketmap-state.test.cjs` unchanged (`// tm:pure-begin`..`// tm:pure-end` remains in `dashboard-ticketmap.js`). Zero edits to `allowlist.tsv`, `.gitattributes`, `assets/generated/`, or `harness_name_scan_test.go`.

Verification:
- `wc -c <= 30,720`, LF-only EOL, and `cmp` parity vs `d593496c5a299abf4e2ef8cb02ce155fc6025019`: PASS (SHA-256 `642868289c410725cbbe32c8fc730c62963c2c5d458b2aef55e03aae0e103b21` and `13cefa3019e8599713005c3210ef0c1a2a611832931a7ee0c4a214c15bfedae2`)
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS
- `node --test` (4 direct reader suites): 57 pass / 0 fail
- `go vet ./internal/wsdashboard ./internal/wsagent`: PASS (`ws/exec.locked`)
- `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestTicketMapAssetPositions|TestTicketMapScriptScope|TestTicketMapSourcesNameNoRepositoryTickets|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard`: ok `5.475s`
- `go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent`: ok `3.956s`
- `go test -short -count=1 ./internal/wsdashboard`: ok `276.700s`
- `npm run --prefix agents-plugin-tool/frontend contract`: ok (`internal/frontendcontract` `6.570s`)
- `npm run --prefix agents-plugin-tool/frontend test:node`: 2500 pass / 0 fail / 3 skipped (`+57/57`, `+1/1`)
- Forbidden-file diff check: empty

Review (`full`, clamped `:large` -> `:medium` at worker tier ceiling; covered `d593496c5a299abf4e2ef8cb02ce155fc6025019..1eca686f2c02960d950958ea3aea7bde0534a58d`; 4 independent `read-only` receipts recorded, zero `escalation:` lines):
- `correctness`: `clean` (`bc3fee85-01-findings.md`)
- `fit`: `clean` (`74f3d5b4-01-findings.md`)
- `test`: `clean` (`a3c5d5f0-01-findings.md`)
- `performance`: `clean` (`c30a52bc-01-findings.md`)


## Resolution (2026-12-24)

Split dashboard-ticketmap.js and tracker-panel.js verbatim into 6 LF-only fragments <= 21,541 B with exact byte parity, updated loaders/tests/mockup, passed full verification, and passed 4-lens read-only review (clamped :medium) with 4 clean receipts.
