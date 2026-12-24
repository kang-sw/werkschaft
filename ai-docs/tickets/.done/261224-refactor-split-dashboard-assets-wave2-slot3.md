---
title: Wave 2 대시보드 에셋 Slot 3 기계적 분할 (tracker-writes·usage-token-view-d·tracker-item-rows·tracker-dialogs)
blocked-by:
  - 261224-refactor-split-dashboard-assets-wave2-slot2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-assets-wave2-slot2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d889b223cdb6aa4d
sage-review-completeness-reviewed: d889b223cdb6aa4d
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard Assets Slot 3 (`tracker-writes`, `usage-token-view-d`, `tracker-item-rows`, `tracker-dialogs`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four clean, zero-`allowlist.tsv`, zero-`\n;\n`-hazard raw no-separator fragments under `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `dcd8c839c1` and are serialized behind `pages.go` Slot 2 (`261224-refactor-split-dashboard-assets-wave2-slot2`):

1. `agents-plugin-tool/internal/wsdashboard/assets/tracker-writes.js` (`51,397 B`, `846` lines, LF-only via `git ls-files --eol` `i/lf w/lf attr/text=auto eol=lf` and 0 CR bytes, `pages.go:439` `trackerScriptFiles`, 0 `allowlist.tsv` rows) — cut at `L396/L397` (`L396` closes `insOpen`; `L397-406` begins `// The move drag: ...`): `25,054 B` (`L1..396`, retains `insHide` at `L373-380`) + `26,343 B` (`L397..846`, carries `startEdit` at `L724` .. `endEdit` at `L742`) = `51,397 B`. Direct test readers: `testdata/tracker-scroll.browser.cjs:14` (`insHide`, stays in Part 1) and `tracker_projection_render.test.js:102` (`startEdit..endEdit`, moves to Part 2). Also loaded directly by `ai-docs/ref/tracker-mockup/index.html:88`.
2. `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js` (`45,763 B`, `910` lines, LF-only, `pages.go:464` `usageScriptFiles`, 0 `allowlist.tsv` rows) — cut at `L403/L404` (`L402` closes `tokenViewDKit`; `L403` blank; `L404` starts `var TM_D_RETENTION`): `20,663 B` (`L1..403`) + `25,100 B` (`L404..910`, terminal IIFE close at `L910`) = `45,763 B`. Direct test readers: 0 (only `asset_source_test.go:57` and `jank_sourcemap_test.go:184` in `TestFrameScriptSourceMapSubFiles`; comments only in `frontend/src/session-usage-modal.ts:6` and `assets/dashboard-session-usage.css:4`).
3. `agents-plugin-tool/internal/wsdashboard/assets/tracker-item-rows.js` (`38,138 B`, `499` lines, LF-only, `pages.go:422` `trackerScriptFiles`, 0 `allowlist.tsv` rows) — cut at `L260/L261` (`L256-260` `wrapAuth`; `L261-265` leading comment `// The status choices on the viewer's own live assignment...` + `L266-274` `ownStatusOpts`): `19,583 B` (`L1..260`) + `18,555 B` (`L261..499`) = `38,138 B`. Direct test readers: 0 (`asset_source_test.go:50` and `ai-docs/ref/tracker-mockup/index.html:88`).
4. `agents-plugin-tool/internal/wsdashboard/assets/tracker-dialogs.js` (`36,899 B`, `583` lines, LF-only, `pages.go:431` `trackerScriptFiles`, 0 `allowlist.tsv` rows) — cut at `L266/L267` (`L266` closes prior function; `L267-268` leading comment `// A store with no remote holds its only copy here...` + `L269-275` `unregT`): `18,754 B` (`L1..266`) + `18,145 B` (`L267..583`) = `36,899 B`. Direct test readers: 0 (`asset_source_test.go:50`, `testdata/asset-source.cjs:38` `tracker-forms.js` fragment list, and `ai-docs/ref/tracker-mockup/index.html:88`).

All four files belong to zero-separator concatenated script slices (`trackerScriptFiles` at `pages.go:417-446` and `usageScriptFiles` at `pages.go:454-466`; `pages_script_map.go:15-57,175-200` joins with `""`), and `pages.go:29` `//go:embed` already covers `assets/tracker-*.js` and `assets/usage-*.js`. Splitting each file into two adjacent fragments preserves exact runtime byte concatenation with zero IIFE-boundary rewrite and zero `allowlist.tsv`, `pages_script_map.go`, or `harness_name_scan_test.go` churn.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal no-separator asset fragment splits only; assembled `tracker.js` and `usage.js` bytes, DOM behavior, and public APIs remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 files verbatim into 2 adjacent `<= 30,720 B` LF-only fragments (`8` output `.js` files total), concatenated with `""` in `trackerScriptFiles` and `usageScriptFiles` (`pages.go`), preserving exact pre-split assembled bytes:
  - `tracker-writes.js` (`L1..396`, `25,054 B`) + `tracker-writes-edit.js` (`L397..846`, `26,343 B`)
  - `usage-token-view-d.js` (`L1..403`, `20,663 B`) + `usage-token-view-d-render.js` (`L404..910`, `25,100 B`)
  - `tracker-item-rows.js` (`L1..260`, `19,583 B`) + `tracker-item-rows-actions.js` (`L261..499`, `18,555 B`)
  - `tracker-dialogs.js` (`L1..266`, `18,754 B`) + `tracker-dialogs-unregister.js` (`L267..583`, `18,145 B`)
- **`(7070)` (auto-confirmed technical) Concrete seam for `tracker-dialogs.js` and `asset-source.cjs` reader migration for `tracker-writes.js`:**
  - Cut `tracker-dialogs.js` at `L266/L267` (`18,754 B` + `18,145 B`, keeping the entire unregister-store section `unregT`..end intact in `tracker-dialogs-unregister.js`) over `L279/L280` (which splits `unregT`/`unregReady` from `submitUnregister`).
  - Register `"tracker-writes.js": ["tracker-writes.js", "tracker-writes-edit.js"]` in `testdata/asset-source.cjs:38` and switch `tracker_projection_render.test.js:102` from raw `fs.readFileSync` to `readAssetSource('wsdashboard', 'tracker-writes.js')` (matching Wave 1/Slot 2 convention), while leaving `testdata/tracker-scroll.browser.cjs:14` (`insHide` at `L373`, retained in Part 1) untouched.
  - *Rejected:* splitting `tracker-dialogs.js` mid-section at `L279/L280`; hard-coding `assets/tracker-writes-edit.js` inside `tracker_projection_render.test.js:102`.
- **Tracker mockup loader synchronization:** Update `ai-docs/ref/tracker-mockup/index.html:88` `var files = [...]` to insert `"tracker-item-rows-actions.js"`, `"tracker-dialogs-unregister.js"`, and `"tracker-writes-edit.js"` immediately after their parents (matching Slot 2's `tracker-wiki-card.js` precedent; preserving Slot 2's addition when rebased).
- **Serialized behind `pages.go` Slot 2:** Blocked by `261224-refactor-split-dashboard-assets-wave2-slot2` so `pages.go`, `asset_source_test.go`, `testdata/asset-source.cjs`, and `ai-docs/ref/tracker-mockup/index.html` edits land serially without merge conflicts.
- **Rejected:** Mixing standalone IIFE or `cards-gallery-global.js` edits into this slot; introducing any harness token (`werk`, `codex`, `claude`, `agy`, `pi`) in new fragment filenames; editing `pages_script_map.go`, `allowlist.tsv`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict behavioral equivalence: zero-separator (`""`) concatenation of each pair must reproduce pre-split source bytes verbatim (`cmp` against pre-split commit).
- Every split output `.js` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Keep every leading comment attached to the declaration it documents.
- New fragment filenames (`tracker-writes-edit.js`, `usage-token-view-d-render.js`, `tracker-item-rows-actions.js`, `tracker-dialogs-unregister.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) so `TestCommonCodeHasNoHarnessNameBranch` passes with zero `harness_name_scan_test.go` edits.
- Do not modify `allowlist.tsv`, `pages_script_map.go`, `cards-gallery-global.js`, `dashboard-settings*`, `harness_name_scan_test.go`, or `.gitattributes`.
- Cited line numbers (`pages.go`, `asset_source_test.go`, `ai-docs/ref/tracker-mockup/index.html`, etc.) are baseline `dcd8c839c1` evidence; rebase onto `develop` after `261224-refactor-split-dashboard-assets-wave2-slot2` lands and locate insertion points by filename/symbol rather than fixed line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/tracker-writes.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/tracker-writes-edit.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d-render.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-item-rows.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/tracker-item-rows-actions.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-dialogs.js` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/tracker-dialogs-unregister.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (modify `trackerScriptFiles` and `usageScriptFiles`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (modify expected `tracker.js` and `usage.js` lists)
- `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go` (add `"usage-token-view-d-render.js"` in `TestFrameScriptSourceMapSubFiles`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (insert `"tracker-dialogs-unregister.js"` in `tracker-forms.js` list; register `"tracker-writes.js"` fragment list)
- `agents-plugin-tool/internal/wsdashboard/tracker_projection_render.test.js` (migrate `:102` to `readAssetSource('wsdashboard', 'tracker-writes.js')`)
- `ai-docs/ref/tracker-mockup/index.html` (insert the 3 new tracker Part 2 filenames in `var files = [...]`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-assets-wave2-slot2` (2026-12-24, Constraints): "Keep `ai-docs/ref/tracker-mockup/index.html:88` synchronized in exact fragment order and keep new fragment filenames free of harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`)." — bearing: constrains
- `eb13cdf2` (2026-12-24, commit): "Verbatim byte-for-byte split of tracker-mount.js, tracker-picker.js, and tracker-menu.js into 9 fragments all < 35,840 B (max 30,365 B), preserving pages.go/script_bundles.go assembly order." — bearing: supports
- `2f1c1a0f` (2026-11-21, commit): "Cut original tracker.js by responsibility into adjacent no-separator fragments in trackerScriptFiles." — bearing: supports
- `c37678bc` (2026-11-22, commit): "Matches the existing guards: canStatus (tracker-item-rows.js:323, !it.hidden) and dropOn guard (tracker-writes.js); keep hidden-item guards verbatim." — bearing: constrains
- `261221-feat-telemetry-reset-dropdown-7d-and-noise-cleanup` (2026-12-22, Result): "Landed additive resetWindows in usage-token-view-d.js and plan usage projections; preserve exact token-view-d runtime behavior." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 JS assets split into 8 fragments plus `pages.go`, `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, `tracker_projection_render.test.js`, and `ai-docs/ref/tracker-mockup/index.html` |
| scope.surface | internal | Verbatim `""`-concatenated classic-JS fragments inside existing `tracker.js` and `usage.js` bundles |
| scope.new_public_symbol | no | Assembled runtime script bytes and global symbols are identical to pre-split `HEAD` |
| scope.new_type_contract | no | Zero DOM, CSS, i18n, HTTP, store, or JS API contract changes |
| scope.test_surface | existing | Updates existing Go/Node contract tests (`asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, `tracker_projection_render.test.js`) |
| complexity.reuse_points | confirmed | Follows Wave 1 (`eb13cdf2`) and Slot 2 (`261224-refactor-split-dashboard-assets-wave2-slot2`) `pages.go` + `testdata/asset-source.cjs` + `ai-docs/ref/tracker-mockup/index.html` fragment pattern |
| complexity.side_effect_risk | moderate | Edits shared `pages.go` (`trackerScriptFiles`, `usageScriptFiles`), `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs`, and `ai-docs/ref/tracker-mockup/index.html` |
| risk.correctness | moderate | Exact verbatim `""` concatenation, cut seams (`tracker-writes.js:396/397`, `usage-token-view-d.js:403/404`, `tracker-item-rows.js:260/261`, `tracker-dialogs.js:266/267`), and UTF-16 frame source-map ordering in `TestFrameScriptSourceMapSubFiles` |
| risk.fit | low | Mechanical Wave 2 split serialized cleanly behind Slot 2; existing `//go:embed` globs (`assets/tracker-*.js`, `assets/usage-*.js` at `pages.go:29`) already match |
| risk.test | moderate | Direct raw reader `tracker_projection_render.test.js:102` (`startEdit..endEdit` moves to Part 2), `testdata/asset-source.cjs:38` `tracker-forms.js` list, and `jank_sourcemap_test.go:184` expected list must update atomically |
| risk.security_or_contract | moderate | Preserves byte-identical `tracker.js`/`usage.js` assembly, `TestCommonCodeHasNoHarnessNameBranch` token rules, and zero `allowlist.tsv` / `pages_script_map.go` / `.gitattributes` churn |

## Phases

### Phase 1: Mechanically split tracker-writes, usage-token-view-d, tracker-item-rows, and tracker-dialogs into <= 30 KiB fragments

1. **Split the 4 JS fragments verbatim (LF-only, `<= 30,720 B` each):**
   - `tracker-writes.js` (`51,397 B`, `846` L): retain `L1..396` (`25,054 B`, keeps `insHide` at `L373-380`) in `tracker-writes.js`; move `L397..846` (`26,343 B`, `// The move drag:...` through `startEdit..endEdit` at `L724..742`) into `tracker-writes-edit.js`.
   - `usage-token-view-d.js` (`45,763 B`, `910` L): retain `L1..403` (`20,663 B`, through `tokenViewDKit` close at `L402` + blank `L403`) in `usage-token-view-d.js`; move `L404..910` (`25,100 B`, `var TM_D_RETENTION` through terminal IIFE close at `L910`) into `usage-token-view-d-render.js`.
   - `tracker-item-rows.js` (`38,138 B`, `499` L): retain `L1..260` (`19,583 B`, through `wrapAuth` close at `L260`) in `tracker-item-rows.js`; move `L261..499` (`18,555 B`, `// The status choices...` + `ownStatusOpts`) into `tracker-item-rows-actions.js`.
   - `tracker-dialogs.js` (`36,899 B`, `583` L): per `(7070)`, retain `L1..266` (`18,754 B`) in `tracker-dialogs.js`; move `L267..583` (`18,145 B`, `// A store with no remote...` + `unregT`..end) into `tracker-dialogs-unregister.js`.
2. **Update loader, mockup, and Go tests (locate by filename after Slot 2 rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert `"tracker-item-rows-actions.js"` after `"tracker-item-rows.js"` (`:422`), `"tracker-dialogs-unregister.js"` after `"tracker-dialogs.js"` (`:431`), `"tracker-writes-edit.js"` after `"tracker-writes.js"` (`:439`) in `trackerScriptFiles`; insert `"usage-token-view-d-render.js"` after `"usage-token-view-d.js"` (`:464`) in `usageScriptFiles`. Verify `//go:embed` at `:29` already matches `assets/tracker-*.js` and `assets/usage-*.js`.
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact same 4 insertions in `TestDashboardAssetSourceAssembly` (`"tracker.js"` at `:50`, `"usage.js"` at `:57`).
   - `agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go`: insert `"usage-token-view-d-render.js"` immediately after `"usage-token-view-d.js"` in `TestFrameScriptSourceMapSubFiles` (`:184`).
   - `ai-docs/ref/tracker-mockup/index.html`: insert `"tracker-item-rows-actions.js"`, `"tracker-dialogs-unregister.js"`, and `"tracker-writes-edit.js"` immediately after their parents in `var files = [...]` (`:88`, preserving Slot 2's `"tracker-wiki-card.js"`).
3. **Update `testdata/asset-source.cjs` & direct test reader:**
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:38` `fragments` map): insert `"tracker-dialogs-unregister.js"` right after `"tracker-dialogs.js"` inside `"tracker-forms.js"` (`["tracker-forms.js", "tracker-dialogs.js", "tracker-dialogs-unregister.js", "tracker-org-dialog.js"]`), and add `"tracker-writes.js": ["tracker-writes.js", "tracker-writes-edit.js"]`.
   - `agents-plugin-tool/internal/wsdashboard/tracker_projection_render.test.js` (`:102`): per `(7070)`, switch `fs.readFileSync(path.join(__dirname, 'assets/tracker-writes.js'), 'utf8')` to `readAssetSource('wsdashboard', 'tracker-writes.js')` so `startEdit..endEdit` resolves seamlessly. Leave `testdata/tracker-scroll.browser.cjs:14` (`insHide` stays in Part 1) untouched.

### Result (3ee91385) - 2026-12-24

- Mechanically split the 4 Wave 2 `pages.go` serial Slot 3 classic-JS assets verbatim into 8 LF-only fragments `<= 30,720 B` each (`cmp` and SHA-256 byte-identical on zero-separator `""` concatenation against base `303fa1575f05dcaba1a92ca0743c0996a51fa03b`):
  - `tracker-writes.js` (`25,054 B`, `LF=396`, `CR=0`) + `tracker-writes-edit.js` (`26,343 B`, `LF=450`, `CR=0`) = `51,397 B` (SHA-256 `6c5f8f9a477b6b580502d1e6c7d450201e9ba64f01c111ddf7badcc00aa8d66b`)
  - `usage-token-view-d.js` (`20,663 B`, `LF=403`, `CR=0`) + `usage-token-view-d-render.js` (`25,100 B`, `LF=507`, `CR=0`) = `45,763 B` (SHA-256 `cfb62eb55ec15336264078a6c6ede1f04808c93740cbff50c6e70db20ec470b2`)
  - `tracker-item-rows.js` (`19,583 B`, `LF=260`, `CR=0`) + `tracker-item-rows-actions.js` (`18,555 B`, `LF=239`, `CR=0`) = `38,138 B` (SHA-256 `359ce59c36b1aeaf13e578aae958cb22ec5175caae2a4fece48188c63a0b4ac2`)
  - `tracker-dialogs.js` (`18,754 B`, `LF=266`, `CR=0`) + `tracker-dialogs-unregister.js` (`18,145 B`, `LF=317`, `CR=0`) = `36,899 B` (SHA-256 `e4028bb6f5076d18738282682d785b52a266aa508c4e93d955d3ac6e1794e396`)
- Updated `pages.go` (`trackerScriptFiles`, `usageScriptFiles`), `asset_source_test.go`, `jank_sourcemap_test.go`, `testdata/asset-source.cjs` (added `"tracker-dialogs-unregister.js"` in `"tracker-forms.js"` and registered `"tracker-writes.js"` fragment list), `tracker_projection_render.test.js:102` (migrated to `readAssetSource('wsdashboard', 'tracker-writes.js')` per `(7070)`), and `ai-docs/ref/tracker-mockup/index.html:88` (preserving Slot 2's `"tracker-wiki-card.js"`). Left `testdata/tracker-scroll.browser.cjs:14` untouched because `insHide` remains in Part 1 `tracker-writes.js`.
- Forbidden paths diff (`.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, `pages_script_map.go`) is empty.
- Verification: `gofmt` & `go vet ./internal/wsdashboard` PASS; focused `wsdashboard` tests (`3.952s`) PASS; `-short` `TestDashboard|TestTracker|TestUsage|TestFrame|TestAssemble|TestPages|TestScript|TestFrontend` (`6.744s`) PASS; `frontendcontract` (`7.437s`, `ws/exec.locked`) PASS; `wsagent` `TestCommonCodeHasNoHarnessNameBranch` (`8.997s`) PASS; `wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` (`16.089s`) PASS; 126/126 Node unit tests PASS; Playwright `tracker-scroll.browser.cjs` PASS. Unfiltered `go test -timeout 9m ./internal/wsdashboard` timed out at `TestImageRouteCachesByVersion` (with 2 load-sensitive 100ms live-asset failures `TestReadWithWordNavServesHUDCard` & `TestReadWithWordNavServesHUDExecBadges`); all 3 passed individually in `4.470s` (`1.04s`, `1.04s`, `0.21s`).
- Review (`full`, clamped from `:large` to `:medium` to match parent worker tier; 4 fresh read-only lenses): `correctness`, `fit`, `test`, and `performance` all returned `clean` with zero `escalation:` signals and recorded clean review receipts over `303fa1575f05dcaba1a92ca0743c0996a51fa03b..3ee9138528cc444058fa77087ac3361e7a45076a`.

## Verification

1. **Byte-size, LF-only EOL, and verbatim `""`-concatenation parity** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and zero CR bytes (`! grep -l $'\r' ...`) on all 8 modified/added `.js` files (`tracker-writes.js`, `tracker-writes-edit.js`, `usage-token-view-d.js`, `usage-token-view-d-render.js`, `tracker-item-rows.js`, `tracker-item-rows-actions.js`, `tracker-dialogs.js`, `tracker-dialogs-unregister.js`).
   - Verify `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for all 4 logical assets, plus `gofmt -l` and `go vet ./internal/wsdashboard`.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go`.
2. **Go suites** (use `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestFrameScriptSourceMapSubFiles|TestScriptLineStartMetadata|TestScriptResourceLineMetadata|TestReadNamedScriptPartsSkipsEmptyOptionalPart|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
3. **Node unit tests** covering updated/assembled tracker & usage readers:
   - `(cd agents-plugin-tool/internal/wsdashboard && node --test tracker_projection_render.test.js tracker_registration_frontend.test.js tracker_unhide.test.js tracker_picker.test.js tracker_org_editor.test.js tracker_org_entity.test.js tracker_draft.test.js tracker_org_tree.test.js tracker_thread_runs.test.js usage-axis.test.js usage-trend.test.js testdata/confirmation.test.cjs testdata/tracker-scroll.test.cjs testdata/search-palette.test.cjs)`
   - Note: `testdata/tracker-scroll.browser.cjs:14` is an opt-in Playwright browser test (`insHide` stays in Part 1 `tracker-writes.js`); verify if Playwright is configured or record opt-in browser status explicitly.


## Resolution (2026-12-24)

Split 4 Wave 2 Slot 3 dashboard JS assets into 8 LF-only fragments <= 30,720 B with exact cmp/SHA-256 parity; all 4 full review lenses clean.
