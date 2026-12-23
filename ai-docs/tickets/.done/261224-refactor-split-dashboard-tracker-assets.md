---
title: "Tracker 자산 모듈 3종(tracker-mount, tracker-picker, tracker-menu) 분할 리팩터링"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261218-refactor-split-dashboard-locks-view-asset
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 03777f97c1b92099
sage-review-completeness-reviewed: 03777f97c1b92099
completed: 2026-12-24
---

# Split Oversized Tracker Assets (`tracker-mount.js`, `tracker-picker.js`, `tracker-menu.js`)

## Background

Three classic-JS tracker fragments in `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's 40 KiB soft / 80 KiB hard byte size limits (`agents-plugin-tool/internal/mcp/git_merge_size.go`) and bundle distinct UI responsibilities (3,810 lines / 219,893 bytes total):

- `tracker-mount.js`: 1,299 lines / 78,055 B (`pages.go:395`)
- `tracker-picker.js`: 1,539 lines / 77,785 B (`pages.go:390`, carrying legacy line-based `.gitattributes:42` `ws-size-guard=1900`)
- `tracker-menu.js`: 972 lines / 64,053 B (`pages.go:389`)

All three assemble inside the `tracker.js` IIFE via `trackerScriptFiles` (`pages.go:375-396`, joined with `""`; `//go:embed` at `pages.go:29` already includes `assets/tracker-*.js`). This ticket is Wave 1 Batch 2A serial slot 2 (after `261218-refactor-split-dashboard-locks-view-asset` on `pages.go` and `asset_source_test.go`).

## Decisions

- **Decompose all 3 tracker files into 9 cohesive classic-JS fragments (`(6927)=a`, `(6928)=a`, 2026-12-24 04:30 KST):** Split along existing logical sections inside the shared `tracker.js` IIFE using `""` concatenation, bringing every resulting file strictly `< 35,840 B` (35 KiB) with zero standalone IIFE wrappers.
  - Rejected: Raising or adding `.gitattributes` `ws-size-guard` / `ws-size-guard-bytes` overrides, ignoring the size-guard warnings, or leaving `tracker-picker.js` exempted at `.gitattributes:42`.
- **Behavior-preserving internal refactor (`T0 transparent`):** Zero runtime DOM, CSS, i18n, wire, store, API, or manifest changes. The assembled `tracker.js` output must remain byte-for-byte identical to baseline (`TestDashboardAssetSourceAssembly` plus exact byte comparison).
- **Zero `allowlist.tsv` edits:** Keep `installTrackerLeases` (`tracker-mount.js` L137, `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:223` `scroll-listener` `adapter`) in `tracker-mount.js`. `tracker-picker.js` and `tracker-menu.js` have zero `allowlist.tsv` rows.
- **Remove `.gitattributes:41-42` override (`supersedes 104d99a540db`, `supersedes b1455f82baa2`):** Delete the `# Owner (2101)=b` comment at `.gitattributes:41` and `/agents-plugin-tool/internal/wsdashboard/assets/tracker-picker.js ws-size-guard=1900` at `.gitattributes:42` once `tracker-picker.js` is split into three fragments under 35 KiB. Commit `104d99a540db` (`Owner (2101)=b`) originally kept `tracker-picker.js` whole under the legacy line-based limit, and `b1455f82baa2` preserved bare-integer overrides pending the byte-guard transition (now shipped in `git_merge_size.go`, which ignores legacy line limits and enforces 40 KiB / 80 KiB bytes); Owner's confirmed `(6927)=a` and `(6928)=a` (2026-12-24 04:30 KST) supersede both for Wave 1 `>= 60 KiB` Bucket A files and authorize retiring this obsolete override.
- **Preserve `tracker-mount.js` filename & `trackerScriptFiles` closing `})();`:** Keeping Part 1 as `tracker-mount.js` preserves `jank_sourcemap_test.go:183` (`byName["tracker-mount.js"]`). Keeping Part 3 (`L712–1299`, ending with `})();` at L1299) as the **final** entry of `trackerScriptFiles` preserves valid IIFE closure.
- **Leading doc comments stay attached:** Baseline line ranges below reflect verified comment-attached boundaries (`tracker-picker.js` L568 docblock for `pmFilter`; `tracker-menu.js` L352–364 docblock for `asgState`). Ranges are cohesion/size evidence, not mid-statement cuts.
- **Split `listen()` across `""`-joined fragments:** In `tracker-mount.js`, `listen()` opens at L177 and closes at L872 inside the outer IIFE closing at L1299. Because `trackerScriptFiles` joins fragments with `""` into one script before parsing, splitting between complete listener registrations inside `listen()` executes identically at runtime; individual split fragments are not standalone scripts (same contract as `asset_source_test.go:12-13`). Update any test that runs `vm` directly on single files via `testdata/asset-source.cjs:34` `fragments` map or explicit concatenation.

## Constraints

- Every resulting fragment under `agents-plugin-tool/internal/wsdashboard/assets/` must be strictly `< 35,840 B` (35 KiB).
- Do not edit `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`.
- Do not wrap fragments in separate IIFEs; keep 2-space indentation and verbatim `""` concatenation inside the shared `tracker.js` IIFE.
- Maintain exact load order in `agents-plugin-tool/internal/wsdashboard/pages.go:375-396` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:49`.
- Remove `.gitattributes:41-42` (`# Owner (2101)=b` comment and `tracker-picker.js ws-size-guard=1900`) in the same change.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)

## Prior Art

- Multi-fragment `tracker.js` assembly in `agents-plugin-tool/internal/wsdashboard/pages.go:375-396` and `asset_source_test.go:49`.
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:34` `fragments` map already supports transparent concatenation for split classic-JS assets (`tracker-render.js`, `tracker-forms.js`, `dashboard-rail-popovers.js`).

## Prior Decisions

- 104d99a540db (2026-11-22, commit): "Owner (2101)=b: keep both files whole (one cohesive modal), warn again only past 1900 lines; same treatment as cards.js under (2073)." — bearing: contradiction-candidate
- b1455f82baa2 (2026-11-29, commit): "Preserved all existing bare-integer ws-size-guard=<N> overrides in .gitattributes until the follow-up byte-guard transition ticket." — bearing: constrains
- 6d2cdd2470b0 (2026-12-17, commit): "The shared sheet survives transfers and can be borrowed by a page. Only final removal discards its rendered contents and support editors, preserving drafts and scroll state." — bearing: constrains
- ead05b3e3a68 (2026-12-13, commit): "Governing constraint: Decision 3765, one gate per closed surface. gal-launch's ad-hoc awake flag was replaced by the lease rather than kept beside it; awake() now reads lease.isActive()." — bearing: constrains
- 4ec951c17fc7 (2026-11-29, commit): "Contiguous 3-way line-order split (L1-354, L355-691, L692-1043) preserves the original single-IIFE declaration hoisting and initialization order while keeping every fragment under the 40 KiB limit." — bearing: supports
- f1483236016e (2026-11-20, commit): "Moved the picker modal pure logic out of tracker-menu.js (which was over the 1000-line soft limit) into a dedicated tracker-picker.js fragment registered right after tracker-menu.js." — bearing: supports
- 261114-refactor-ws-split-oversized-source-files (2026-11-17, Result): "Embedded and development readers serve the assembled single-IIFE source, preserving the original bytes and asset identity; raw tracker test readers were switched to the assembled source before split." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/tracker-{mount,picker,menu}.js (9 fragments), pages.go, asset_source_test.go, testdata/asset-source.cjs, testdata/tkdrawer-overlay.test.cjs, .gitattributes |
| scope.surface | internal | Internal classic-JS fragments assembled into tracker.js IIFE (pages.go#L375-L396), preserving window.WsTracker (tracker-mount.js#L1293) and existing DOM/API surfaces |
| scope.new_public_symbol | no | Verbatim split preserves all existing symbols including window.WsTracker |
| scope.new_type_contract | no | Behavior-preserving internal split; no wire, store, manifest, or type contract changes (T0 transparent) |
| scope.test_surface | existing | asset_source_test.go#L49, testdata/asset-source.cjs#L34, testdata/tkdrawer-overlay.test.cjs#L11, and existing Go/Node/browser suites in Verification |
| complexity.reuse_points | confirmed | pages.go#L375-L396 (trackerScriptFiles), asset_source_test.go#L49, testdata/asset-source.cjs#L34 (fragments map) |
| complexity.side_effect_risk | moderate | Splits listen() (tracker-mount.js#L177-L872) across ""-joined fragments, removes .gitattributes#L41-L42, and updates asset-source.cjs and tkdrawer-overlay.test.cjs |
| risk.correctness | moderate | Verbatim ""-joined split requires exact load order, final closing })(); in tracker-mount-org.js, attached docblocks, and byte-identical assembled tracker.js |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; follows existing trackerScriptFiles and asset-source.cjs fragments patterns |
| risk.test | moderate | Existing Go, Node, and browser suites verify assembly and readers; suites are not executed during ticket preparation |
| risk.security_or_contract | moderate | Must preserve allowlist.tsv#L223 (installTrackerLeases in tracker-mount.js), jank_sourcemap_test.go#L183, and exact tracker.js runtime semantics |

## Phases

### Phase 1: Split `tracker-mount.js`, `tracker-picker.js`, and `tracker-menu.js` Into 9 Cohesive Fragments

Decompose the 3 tracker assets verbatim into 9 ordered fragments inside `trackerScriptFiles`, remove `.gitattributes:41-42`, and update exact loader/test references.

#### Verified Split Plan (Baseline Cohesion & Byte Evidence on `532b975912a7`)

1. `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js` (1,299 L / 78,055 B; `pages.go:395`):
   - `tracker-mount.js` (Part 1, `L1–404`, **30,365 B** / 29.65 KiB): `SPRITE`, `el`, `buildDom`, drag/drop/imgRetry, `trackerSurfaceOpen` L128, `trackerActivity` L131, `installTrackerLeases` L137 (`allowlist.tsv:223`), `trackerScroll` L157, `trackerScrollRead` L161, `listen()` L177 (`click` handlers L181–404, incl. `oe-roles` L265 and `oe-org-new` L271).
   - `tracker-mount-listeners.js` (Part 2, `L405–711`, **20,576 B** / 20.09 KiB): inside `listen()`: `submit` L405..`keydown` L659, `resize` L660, `drawerObserver` L673–702, route listeners (`// the store page route` L703, `hashchange` L708, `popstate` L709, `ws:drawer-open` L711).
   - `tracker-mount-org.js` (Part 3, `L712–1299`, **27,114 B** / 26.48 KiB): inside `listen()`: admin org-chart editor (`oed` L713–872), closing `}` of `listen()` L872, `storeViews`/`storeView`, `installTrackerWidth`, `queueTrackerRender`, `mount`, `window.WsTracker` L1293, closing `})();` L1299 (final entry in `trackerScriptFiles`).
2. `agents-plugin-tool/internal/wsdashboard/assets/tracker-picker.js` (1,539 L / 77,785 B; `pages.go:390`):
   - `tracker-picker.js` (Part 1, `L1–567`, **27,395 B** / 26.75 KiB): `// --- picker modal pure logic` L3, `pmIndex`..`pmRetargetCcEvents`.
   - `tracker-picker-shell.js` (Part 2, `L568–1082`, **25,348 B** / 24.75 KiB): L568–569 docblock + `pmFilter` L570..`pmBuildApplyEvents`, `// --- end picker modal pure logic` L964, picker state/shell (`PM`, `pmMatch`, `openPicker`, `pmClose`, `pmShellHtml`).
   - `tracker-picker-render.js` (Part 3, `L1083–1539`, **25,042 B** / 24.46 KiB): `pmCcEvalCur` L1083, `pmAssignEvalCur`, renderers, toggles, `pmApply`, `pmClick`/`pmInput`/`pmKey`, `// --- end picker modal state & renderer` L1539.
3. `agents-plugin-tool/internal/wsdashboard/assets/tracker-menu.js` (972 L / 64,053 B; `pages.go:389`):
   - `tracker-menu.js` (Part 1, `L1–351`, **25,985 B** / 25.38 KiB): `MN`, `openerMoved` L95, `closeMenu` L104, `openMenu`..`moveList`.
   - `tracker-menu-assign.js` (Part 2, `L352–694`, **21,193 B** / 20.70 KiB): L352–364 docblock (`// The assign popover (530):`) + `asgState` L365..`asgMenuKey`, `menuNote`..`menuKey`.
   - `tracker-menu-range.js` (Part 3, `L695–972`, **16,875 B** / 16.48 KiB): `// --- the date range picker` L695..EOF.

#### Loader, Config, and Test Updates

*Note:* Baseline line citations in shared files (`pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`) are anchored on `532b975912a7` and will shift after blocker `261218-refactor-split-dashboard-locks-view-asset` (currently in `ready/`, not yet `.done/`) lands. Execute after `261218` lands and locate entries by filename/symbol rather than fixed line numbers.

- `agents-plugin-tool/internal/wsdashboard/pages.go` (`trackerScriptFiles`, baseline L389-395) and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`"tracker.js"`, baseline L49): replace each original filename with its ordered 3-fragment slice.
- `.gitattributes:41-42`: remove the `# Owner (2101)=b` comment at L41 and `/agents-plugin-tool/internal/wsdashboard/assets/tracker-picker.js ws-size-guard=1900` at L42.
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:34`: add `"tracker-mount.js"`, `"tracker-picker.js"`, and `"tracker-menu.js"` entries to the `fragments` map so `readAssetSource` returns the concatenated fragments transparently.
- `agents-plugin-tool/internal/wsdashboard/drawer_height_test.go:37,80-81,98` (`//go:build browser`): already loads `tracker-mount.js` via `readAssetSource` and expects both `installTrackerLeases` (Part 1) and `var drawerObserver = null`..`// the store page route` (Part 2); verify green once `asset-source.cjs` maps `"tracker-mount.js"`.
- `agents-plugin-tool/internal/wsdashboard/tracker_org_entity.test.js:7,17` and `agents-plugin-tool/internal/wsdashboard/tracker_picker.test.js:7,17`: both use `readAssetSource('wsdashboard', 'tracker-picker.js')` and slice between `'  // --- picker modal pure logic'` (Part 1 L3) and `'  // --- end picker modal pure logic'` (Part 2 L964); verify green once `asset-source.cjs` maps `"tracker-picker.js"`.
- Direct `fs.readFileSync` readers (do not use `asset-source.cjs` today):
  - `agents-plugin-tool/internal/wsdashboard/testdata/tkdrawer-overlay.test.cjs:11`: switch to `readAssetSource('wsdashboard', 'tracker-mount.js')` (already imports `readAssetSource` at L7); required because L219 extracts `listen`..`function mount(` across Parts 1–3 and L583 extracts `queueTrackerRender` from Part 3.
  - `agents-plugin-tool/internal/wsdashboard/testdata/tracker-scroll.test.cjs:49`, `agents-plugin-tool/internal/wsdashboard/testdata/tracker-scroll.browser.cjs:10,12`, and `agents-plugin-tool/internal/wsdashboard/testdata/confirmation.test.cjs:205` (`oe-roles` L265 / `oe-org-new` L271): all target symbols live in Part 1; verify green (no `vm.Script` on fragments).
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go:183`: checks `"tracker-mount.js"` in `sm.FrameFiles` — preserved without edits because Part 1 retains filename `tracker-mount.js`.

#### Out of Scope

- Splitting other `tracker-*.js` files, changing tracker UI/CSS/copy, migrating tracker scripts to TypeScript, or touching `allowlist.tsv`.

#### Verification

1. Byte-size & exact-assembly check against pre-split `HEAD`:
   - Confirm `wc -c agents-plugin-tool/internal/wsdashboard/assets/tracker-{mount,mount-listeners,mount-org,picker,picker-shell,picker-render,menu,menu-assign,menu-range}.js` reports every file strictly `< 35,840`.
   - Confirm concatenated byte streams match pre-split `HEAD` verbatim (`cmp <(git show HEAD:agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js) <(cat agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js agents-plugin-tool/internal/wsdashboard/assets/tracker-mount-listeners.js agents-plugin-tool/internal/wsdashboard/assets/tracker-mount-org.js)`, and the equivalent `cmp` for `tracker-picker` and `tracker-menu`).
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles' ./internal/wsdashboard)`
3. `(cd agents-plugin-tool/internal/wsdashboard && node --test tracker_org_entity.test.js tracker_picker.test.js testdata/tracker-scroll.test.cjs testdata/tkdrawer-overlay.test.cjs testdata/confirmation.test.cjs)`
4. `npm run --prefix agents-plugin-tool/frontend contract`
5. `npm run --prefix agents-plugin-tool/frontend test:node`
6. Optional browser lane when Playwright env is set: `(cd agents-plugin-tool && go test -tags browser -count=1 -run 'TestDrawersUseFixedMaximum|TestTrackerScrollSchedulerVM|TestTrackerScrollSchedulerBrowser|TestTrackerPickerPressKeepsFocus' ./internal/wsdashboard)`
7. Confirm `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty and `.gitattributes:41-42` is removed.

### Result (0eca324bd6a6) - 2026-12-24

- **What landed (`0eca324bd6a6`):**
  - Verbatim 9-fragment classic-JS split inside the shared `tracker.js` IIFE (`219,893 B` total; zero standalone IIFE wrappers, zero whitespace/code/comment changes, every fragment strictly `< 35,840 B`):
    - `tracker-mount.js` (`30,365 B`, `L1–404`; preserves `installTrackerLeases` at `L137` and filename for `jank_sourcemap_test.go:183`), `tracker-mount-listeners.js` (`20,576 B`, `L405–711`), `tracker-mount-org.js` (`27,114 B`, `L712–1299`; final entry in `trackerScriptFiles`, ends with `})();`).
    - `tracker-picker.js` (`27,395 B`, `L1–567`), `tracker-picker-shell.js` (`25,348 B`, `L568–1082`; retains `L568–569` `pmFilter` docblock), `tracker-picker-render.js` (`25,042 B`, `L1083–1539`).
    - `tracker-menu.js` (`25,985 B`, `L1–351`), `tracker-menu-assign.js` (`21,193 B`, `L352–694`; retains `L352–364` docblock), `tracker-menu-range.js` (`16,875 B`, `L695–972`).
  - Updated `trackerScriptFiles` in `agents-plugin-tool/internal/wsdashboard/pages.go` (`L391–403`) and the matching `"tracker.js"` entry in `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L49`).
  - Added `"tracker-mount.js"`, `"tracker-picker.js"`, and `"tracker-menu.js"` entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L34`) and switched `agents-plugin-tool/internal/wsdashboard/testdata/tkdrawer-overlay.test.cjs` (`L11`) from raw `fs.readFileSync` to `readAssetSource('wsdashboard', 'tracker-mount.js')`.
  - Synced `var files` in `ai-docs/ref/tracker-mockup/index.html` (`L88`) to match `trackerScriptFiles` so the reference mockup stays loadable (following prior tracker split `f148323601`).
  - Removed `.gitattributes:41-42` (`# Owner (2101)=b` comment and `tracker-picker.js ws-size-guard=1900`, superseding `104d99a540db` and `b1455f82baa2`).
  - Preserved `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:223` and `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go:183` untouched.
- **Verification:**
  - `wc -c` across all 9 fragments: `30365` / `20576` / `27114` / `27395` / `25348` / `25042` / `25985` / `21193` / `16875` (`219893` total; all strictly `< 35,840 B`).
  - `cmp` of each 3-fragment concatenation against `7083498d020e`: PASS (`tracker-mount.js`, `tracker-picker.js`, `tracker-menu.js` byte-for-byte identical).
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -v -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard)`: PASS.
  - `(cd agents-plugin-tool/internal/wsdashboard && node --test tracker_org_entity.test.js tracker_picker.test.js testdata/tracker-scroll.test.cjs testdata/tkdrawer-overlay.test.cjs testdata/confirmation.test.cjs)`: PASS (`55/55`, `0 fail`, `0 skipped`).
  - `npm run --prefix agents-plugin-tool/frontend contract`: PASS (`ok github.com/kang-sw/devenv/internal/frontendcontract 6.060s`, 0 warnings).
  - `npm run --prefix agents-plugin-tool/frontend test:node`: PASS (`176` wsdashboard suites: `2500/2503` pass, `0 fail`, `3 skipped`; `5` wswhiteboard suites: `57/57` pass; `1` filtered wswhiteboard suite: `1/1` pass).
  - Targeted `-tags browser` lane (`TestDrawersUseFixedMaximum|TestTrackerScrollSchedulerVM|TestTrackerScrollSchedulerBrowser|TestTrackerPickerPressKeepsFocus` with local Playwright env): PASS (`4/4` incl. `13/13` VM + Playwright browser).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
  - Protected files diff (`allowlist.tsv`, `jank_sourcemap_test.go`): empty; `.gitattributes` diff removes only `L41–42`.
- **Review:** Full 4-lens uncapped `:large` read-only review over `7083498d020e4a0bb64c30524e9345a8a252d653..0eca324bd6a607ef710c6cc1199c83db321d111e` (`correctness`, `fit`, `test`, `performance`) unanimously returned `clean` with authenticated receipts recorded and zero escalations.
