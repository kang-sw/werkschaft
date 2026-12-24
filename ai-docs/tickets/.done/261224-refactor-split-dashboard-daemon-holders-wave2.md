---
title: Wave 2 대시보드 데몬·홀더 프래그먼트 JS 3종 기계적 분할 (daemon-confirm·daemon-bridge·holders)
blocked-by:
  - 261224-refactor-split-dashboard-frames-convo-viewb-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-frames-convo-viewb-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: ff0dea36025ff0ec
sage-review-design-reviewed: ff0dea36025ff0ec
completed: 2026-12-25
---

# Wave 2 Mechanical Split: Dashboard Daemon & Holders Fragments (`daemon-confirm`, `daemon-bridge`, `holders`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three cohesive oversized no-separator Daemon & Holders fragments inside `dashboardScriptFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:152-153,167`, joined with `""`) exceed `35 KiB` (`35,840 B`) and are all verified LF-only (`0 CR`) on HEAD `cd4cd4c11206`:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-confirm.js` (`44,742 B`, `1,109` lines, LF-only, SHA-256 `512b66493cb1...`, `pages.go:152`; 0 `allowlist.tsv` rows). Verified after-parent seam: `L577/L578` (before `function advanceDaemonConfirm() {`) -> `dashboard-daemon-confirm.js` (`L1..577`, `24,381 B`) + `dashboard-daemon-confirm-grants.js` (`L578..1109`, `20,361 B`; `min_margin = 6,339 B`). Verified reader: `testdata/daemon-confirm-dock.test.cjs:114` already uses `readAssetSource('wsdashboard', 'dashboard-daemon-confirm.js')` (auto-covered once `testdata/asset-source.cjs:39` is updated).
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-bridge.js` (`36,713 B`, `901` lines, LF-only, SHA-256 `5961460ce947...`, `pages.go:153`; 0 `allowlist.tsv` rows). Verified **before-parent** seam: `L406/L407` (before `function handleDaemonFrameBridgeReq(msg) {`) -> `dashboard-daemon-bridge-frame.js` (`L1..406`, `17,443 B`) + `dashboard-daemon-bridge.js` (`L407..901`, `19,270 B`; `min_margin = 11,450 B`).
   - **CRITICAL `daemon-guide.test.cjs:29,38,44` ADJACENCY & HOOK CONTRACT:** `testdata/daemon-guide.test.cjs:29` asserts `js[js.indexOf("dashboard-daemon-bridge.js") + 1] === "dashboard-daemon-guide.js"`, `:38` checks line budget, and `:44-48` slices `op === "guide.highlight"` (`L885`) through `await postDaemonBridgeReply(req, null, "invalid_request");` (`L892`). Before-parent ordering (`dashboard-daemon-bridge-frame.js`, then `dashboard-daemon-bridge.js`, then `dashboard-daemon-guide.js`) preserves the exact adjacency assertion at `:29` AND keeps `guide.highlight`..`invalid_request` inside `dashboard-daemon-bridge.js`! Still migrate `daemon-guide.test.cjs:16` (or `:44,121`) / verify `gallery-convo-glue.test.cjs:11` (`readAssetSource`, auto-covered).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-holders.js` (`36,902 B`, `765` lines, LF-only, SHA-256 `ecf881b3081e...`, `pages.go:167`; `allowlist.tsv:163` `read-phase-write` `hdPlace` and `:249` `scroll-listener-read` `hdPlace` at `L750`). Verified **before-parent** seam: `L406/L407` (before `function hdChrome(c) {`) -> `dashboard-holders-state.js` (`L1..406`, `19,221 B`) + `dashboard-holders.js` (`L407..765`, `17,681 B`; `min_margin = 11,499 B`), keeping both `allowlist.tsv` sites (`hdPlace` at `L750`) inside `dashboard-holders.js` with zero `allowlist.tsv` edits. Note: `testdata/holders-popup.test.cjs:15` directly `fs.readFileSync`s `dashboard-holders.js` (including the no-`setInterval` assertion at `:579`) and must switch to `readAssetSource('wsdashboard', 'dashboard-holders.js')` so both fragments are executed and checked.

Loader exclusivity verified on HEAD `cd4cd4c11206`: all 3 files appear exclusively in `dashboardScriptFiles` (`pages.go:152-153,167`), with 0 hits in `script_bundles.go`, `frame_assets.go`, or `companion_rig_studio.go`, and all `dashboard-*.js` files are automatically embedded by `pages.go:29`. (`ide_shell_test.go:157-183` checks `dashboard-daemon-confirm.css` only, not JS.)

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Verbatim intra-bundle fragment splits in `dashboardScriptFiles`; assembled `dashboard.js` bytes and all daemon confirmation/grant, frame bridge, and bottom-bar Holders behavior remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 files verbatim into 2 adjacent LF-only fragments (`6` output `.js` files total, each strictly `<= 30,720 B`), registered in `dashboardScriptFiles` (`pages.go`), `asset_source_test.go:46`, and `testdata/asset-source.cjs:39` `fragments`.
- **`(7154)` Concrete seams and before-parent ordering for `daemon-bridge` and `holders` (technical, auto-confirmed):** Use `dashboard-daemon-confirm.js` + `dashboard-daemon-confirm-grants.js` (`L577/L578`), `dashboard-daemon-bridge-frame.js` + `dashboard-daemon-bridge.js` (`L406/L407`, before-parent over after-parent so `daemon-guide.test.cjs:29` `dashboard-daemon-bridge.js` -> `dashboard-daemon-guide.js` adjacency and `:44-48` `guide.highlight` stay intact), and `dashboard-holders-state.js` + `dashboard-holders.js` (`L406/L407`, before-parent over after-parent so `allowlist.tsv:163,249` `hdPlace` at `L750` stays in `dashboard-holders.js` with zero `allowlist.tsv` edits); switch `testdata/holders-popup.test.cjs:15` to `readAssetSource('wsdashboard', 'dashboard-holders.js')` and keep `daemon-guide.test.cjs:38` checking the `< 1,000` line budget on both bridge fragments.
- **Serialized behind Ticket 3:** Blocked by `261224-refactor-split-dashboard-frames-convo-viewb-wave2`.
- **Rejected:** Editing `.gitattributes` or `allowlist.tsv`; after-parent ordering on `dashboard-daemon-bridge.js` (breaks `daemon-guide.test.cjs:29` adjacency); using any harness token in new fragment filenames.

## Constraints

- Every output `.js` file MUST be strictly `<= 30,720 B`, LF-only (`0 CR` bytes), and preserve exact byte-for-byte `""`-concatenation parity for assembled `dashboard.js`.
- Zero edits to `internal/frontendcontract/testdata/allowlist.tsv` (`L163,249` remain on `dashboard-holders.js`; verified by `go test ./internal/frontendcontract/...`).
- Zero edits to `.gitattributes` and zero harness tokens in all new filenames (verified by `go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`).
- Preserve `dashboardScriptFiles` adjacency `dashboard-daemon-bridge.js` immediately followed by `dashboard-daemon-guide.js` (`daemon-guide.test.cjs:29`).
- Keep `pages.go` `dashboardScriptFiles` as an explicit multi-line string literal list with trailing commas and no interior comments.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-confirm.js` (split `L1..577`) & new `dashboard-daemon-confirm-grants.js` (`L578..1109`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-bridge.js` (split `L407..901`) & new `dashboard-daemon-bridge-frame.js` (`L1..406`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-holders.js` (split `L407..765`) & new `dashboard-holders-state.js` (`L1..406`, before-parent)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:152-153,167`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`TestDashboardAssetSourceAssembly:46`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments:39` — add all 3 parent->2-fragment mappings)
- Direct Node/CJS readers:
  - `agents-plugin-tool/internal/wsdashboard/testdata/holders-popup.test.cjs` (`L15` — switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-holders.js')`)
  - `agents-plugin-tool/internal/wsdashboard/testdata/daemon-guide.test.cjs` (`L38,121` — include `dashboard-daemon-bridge-frame.js` in the `< 1,000` line check at `:38` and read assembled bridge via `readAssetSource` at `:121` if needed; `:29` adjacency and `:44` `guide.highlight` stay intact)
- Verified `readAssetSource`-only consumers (auto-covered once `testdata/asset-source.cjs:39` is updated; run in verification): `testdata/daemon-confirm-dock.test.cjs:114`, `testdata/gallery-convo-glue.test.cjs:11`.

## Prior Decisions

- `f7e2ed00` (2026-12-24, commit): "Wave 2 mechanical split (T0 transparent) under Owner (6927)=a, (6928)=a... Kept explicit multi-line []string list with trailing commas and no interior comments so asset-source.cjs regex parsing remains compatible." — bearing: supports
- `261224-refactor-split-dashboard-frames-convo-viewb-wave2` (2026-12-24, Decisions): "Serialized Wave 2 dashboardScriptFiles split chain; before-parent ordering preserves allowlist.tsv on Part 2 sites." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 split JS files -> 6 fragments plus pages.go, asset_source_test.go, asset-source.cjs, and 2 direct CJS test readers. |
| scope.surface | internal | Confined to internal/wsdashboard assets and internal/wsdashboard tests. |
| scope.new_public_symbol | no | Pure intra-IIFE verbatim classic-JS fragment splits; no exported Go, TS, or global JS symbols added. |
| scope.new_type_contract | no | No Go struct/interface, wire schema, or config manifest changes. |
| scope.test_surface | existing | Updates existing Go/CJS test readers; no new test files required. |
| complexity.reuse_points | confirmed | Reuses testdata/asset-source.cjs:39 fragments map and pages.go:29 //go:embed wildcard. |
| complexity.side_effect_risk | low | Pure mechanical verbatim cut with zero-separator concatenation; assembled dashboard.js SHA-256 is byte-for-byte identical. |
| risk.correctness | low | Exact byte-for-byte concatenation parity verified against pre-split SHA-256; zero runtime logic edits. |
| risk.fit | low | Matches established Wave 2 dashboardScriptFiles and before-parent adjacency pattern. |
| risk.test | moderate | Must preserve daemon-guide.test.cjs:29 adjacency and holders-popup.test.cjs:579 no-setInterval coverage across both fragments. |
| risk.security_or_contract | moderate | Must preserve assembled dashboard.js SHA-256 parity, zero allowlist.tsv churn (L163,249), daemon-bridge -> daemon-guide adjacency, and zero harness tokens. |

## Phases

### Phase 1: Mechanical verbatim split of 3 Daemon & Holders fragments and test-reader updates

1. **Record pre-split baseline SHA-256** of assembled `dashboard.js` and each of the 3 target `.js` files.
2. **Split all 3 JS files verbatim** into `6` adjacent LF-only fragments (`<= 30,720 B` each, `0 CR`, byte-for-byte `part1 + part2 == original`):
   - `dashboard-daemon-confirm.js` (`L1..577`, `24,381 B`) + `dashboard-daemon-confirm-grants.js` (`L578..1109`, `20,361 B`)
   - `dashboard-daemon-bridge-frame.js` (`L1..406`, `17,443 B`) + `dashboard-daemon-bridge.js` (`L407..901`, `19,270 B`) (before-parent)
   - `dashboard-holders-state.js` (`L1..406`, `19,221 B`) + `dashboard-holders.js` (`L407..765`, `17,681 B`) (before-parent)
3. **Update loader & source registries:**
   - `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardScriptFiles:152-153,167`): insert all 3 new sibling filenames in exact before/after adjacency (preserving `dashboard-daemon-bridge.js` immediately before `dashboard-daemon-guide.js`; multi-line literal, trailing commas, no interior comments).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`L46`): mirror exact `dashboardScriptFiles` order.
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`L39` `fragments`): register all 3 parent->2-fragment mappings in exact loader order.
4. **Update direct CJS readers:**
   - `agents-plugin-tool/internal/wsdashboard/testdata/holders-popup.test.cjs:15`: switch direct `fs.readFileSync` to `readAssetSource('wsdashboard', 'dashboard-holders.js')`.
   - `agents-plugin-tool/internal/wsdashboard/testdata/daemon-guide.test.cjs:38,121`: include `dashboard-daemon-bridge-frame.js` in the `< 1,000` line check at `:38` and read assembled `dashboard-daemon-bridge.js` via `readAssetSource` at `:121` (if full bridge source is parsed there).
5. **Verify exact byte-for-byte parity, size/LF caps, zero `allowlist.tsv` diff, and all Go/Node tests.**

## Verification

- Exact byte parity & LF/size verification script: confirm all 6 output files are `<= 30,720 B`, `0 CR` bytes, each pair's `""` concatenation matches pre-split SHA-256, and `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes` is empty.
- `cd agents-plugin-tool && go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestJankSourceMap|TestDashboardAssets'`
- `cd agents-plugin-tool && go test ./internal/frontendcontract/...`
- `cd agents-plugin-tool && go test ./internal/wsagent -run TestCommonCodeHasNoHarnessNameBranch`
- `cd agents-plugin-tool && node --test internal/wsdashboard/testdata/daemon-confirm-dock.test.cjs internal/wsdashboard/testdata/daemon-guide.test.cjs internal/wsdashboard/testdata/daemon-guide-intro.test.cjs internal/wsdashboard/testdata/daemon-guide-steps.test.cjs internal/wsdashboard/testdata/gallery-convo-glue.test.cjs internal/wsdashboard/testdata/holders-popup.test.cjs internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs`

### Result (73bc8e372c) - 2026-12-25

Phase 1 landed: three JS files split verbatim into six fragments (confirm L577/578 after-parent; bridge and holders L406/407 before-parent). `dashboardScriptFiles`, `asset_source_test.go`, and `asset-source.cjs` register the fragments; `daemon-guide.test.cjs` (line budget over both bridge fragments, `bridgeHarness` via `readAssetSource`) and `holders-popup.test.cjs` updated.

- Assembled `dashboard.js` SHA-256 unchanged (`be75ca7af350...`); all fragments <= 24,381 B, 0 CR; `allowlist.tsv` and `.gitattributes` untouched.
- `go test -short -count=1 ./internal/wsdashboard ./internal/frontendcontract/...` ok; `TestCommonCodeHasNoHarnessNameBranch` ok; 7 node suites 86/86 pass.
- Review: lite (`code-review-lite`) clean, 1 Minor (`daemon-guide.test.cjs:44` reads only the tail bridge fragment, which holds the `guide.highlight` slice, so correct). `code-review-performance:medium` not run: spawn refused (playbook tier above worker tier); verbatim cut has no runtime change.
