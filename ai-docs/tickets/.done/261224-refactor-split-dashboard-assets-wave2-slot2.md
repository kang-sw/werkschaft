---
title: "대시보드 자산 Wave 2 Slot 2 3종(dashboard-ticketmap-graph·dashboard-leads·tracker-wiki) 30KiB 이하 기계적 분할"
blocked-by:
  - 261224-refactor-split-dashboard-ticketmap-and-tracker-panel
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 pages.go serial slot 2 (3 low-fan-out dashboard/tracker assets)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 52339682281b92f7
sage-review-completeness-reviewed: 52339682281b92f7
completed: 2026-12-24
---

# Split Wave 2 `pages.go` Serial Slot 2 Dashboard Assets (`dashboard-ticketmap-graph.js`, `dashboard-leads.js`, `tracker-wiki.js`) `<= 30 KiB`

## Background

Three clean production classic-script JS files under `agents-plugin-tool/internal/wsdashboard/assets/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero `allowlist.tsv` rows and low direct-reader fan-out (1–4 raw `fs.readFileSync` readers each) on `develop @ d593496c5a29` (verified byte-identical and LF-only on branch `HEAD 6d6a02aaaf0f`):

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-graph.js` (`57,450 B`, `1,235` lines; `pages.go:129`, `dashboardScriptFiles`, covered by `//go:embed assets/dashboard-*.js` at `pages.go:29`)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-leads.js` (`57,379 B`, `1,162` lines; `pages.go:178`, `dashboardScriptFiles`, covered by `//go:embed assets/dashboard-*.js` at `pages.go:29`)
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-wiki.js` (`56,910 B`, `756` lines; `pages.go:422`, `trackerScriptFiles`, covered by `//go:embed assets/tracker-*.js` at `pages.go:29`)

Under Owner decisions `(6927)=a` (Bucket A production-first 2-wave split, expanding to `35–60 KiB` in Wave 2) and `(6928)=a` (3–5 file parallel tickets with serialized `internal/wsdashboard/pages.go` slots under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket owns `pages.go` serial **Slot 2** (`blocked-by: 261224-refactor-split-dashboard-ticketmap-and-tracker-panel`, Slot 1, now merged `.done/` on `develop @ 15ae21eaba74`) and splits these 3 assets verbatim into 6 cohesive classic-script fragments each `<= 30 KiB` (`<= 30,720 B`), concatenated with `""` (zero separators, preserving exact pre-split served bytes) and zero behavior change.

`cards-gallery-global.js` (`56,665 B`) is deferred out of Slot 2 due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header`. High-fan-out `pages.go` assets (`capsules.js` with 16 raw readers + `allowlist.tsv:30`, `dashboard-frames.js` with 13 raw readers + 6 `allowlist.tsv` rows) are deferred to Slot 3/4; `dashboard-settings*.{js,css}` are deferred to their dedicated Settings loader lane; `companion/default-pack/state-machine.js` (`61,355 B`) is a single-file sandbox ES module contract and is intentionally excluded from mechanical splitting.

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file child tickets and serialize `internal/wsdashboard/pages.go` slots so only one worker edits `pages.go` at a time.
- **Compatibility tier: T0 (transparent).** Served concatenated dashboard and tracker script bytes (`readNamedScriptParts(..., "")` in `pages_script_map.go:175-200`, `pages.go:1003`) remain byte-for-byte identical; internal source fragment assembly and test-harness reader alignment only.
- **Exclusion — `cards-gallery-global.js` deferred out of Slot 2 (lead directive, 2026-12-24):** `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js` is explicitly excluded from Slot 2 due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (which edits `cards-gallery-global.js`, `cards-unit.js`, and `ext-chat-drawer*.css`); do not touch `cardsScriptFiles`, `cards_test.go`, `jank_sourcemap_test.go`, or `testdata/auxiliary-deferral.test.cjs` in this ticket.
- **`(7090)` (auto-confirmed technical) Keep production `pages_script_map.go` unchanged; update Go test readers directly:** `readDashboardSource` (`pages_script_map.go:15-57`) maps only served logical bundles (`dashboard.js`, `tracker.js`, `cards.js`, etc.), not sub-fragments (matching all 15 Wave 1 splits). Update `auth_refresh_ui_test.go:255` and `workflow_mode_banner_test.go:288` to load `"dashboard-leads.js"` followed by `"dashboard-leads-quota.js"` sequentially via `runDashboardAssetInGoja` (matching `auth_refresh_ui_test.go:858-860,980-981`; `dashboard-leads.js` `L1..577` registers only two passive event listeners at `L134` and `L444` whose callbacks reference Part 1 symbols only, with zero synchronous load-time calls to Part 2, while `L1160-1161` boot sync moves to Part 2).
  - *Rejected:* adding a test-only `"dashboard-leads.js"` case to production `readDashboardSource` in `pages_script_map.go`.

## Constraints

- Pure mechanical verbatim classic-script fragment splits only (`""` concatenation, byte-for-byte identical served output) — zero runtime, DOM, styling, or behavioral changes.
- Every modified and newly created JS asset file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents.
- **Wave 2 forward rule (zero harness-scan churn):** none of the new fragment filenames (`dashboard-ticketmap-graph-render.js`, `dashboard-leads-quota.js`, `tracker-wiki-card.js`) may contain harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch` passes with zero `harness_name_scan_test.go` edits.
- Keep `"dashboard-leads.js"` first before `"dashboard-leads-quota.js"` in `dashboardScriptFiles` so `slices.Index(dashboardScriptFiles, "dashboard-leads.js")` checks in `auth_refresh_ui_test.go:86` and `workflow_mode_banner_test.go:82` continue to pass.
- Do not modify `cards-gallery-global.js`, `cardsScriptFiles`, `cards_test.go`, `jank_sourcemap_test.go`, `internal/frontendcontract/testdata/allowlist.tsv`, `internal/wsagent/harness_name_scan_test.go`, `internal/wsdashboard/pages_script_map.go`, or `.gitattributes` (including the legacy line-count entry for `dashboard-ticketmap-graph.js` at `.gitattributes:38`, which is superseded by the byte guard).
- Keep `ai-docs/ref/tracker-mockup/index.html:88` synchronized in exact fragment order for `tracker-wiki.js` + `tracker-wiki-card.js` (preserving Slot 1's `tracker-panel-{views,lists}.js` additions).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap-graph.js` -> `dashboard-ticketmap-graph.js` + `dashboard-ticketmap-graph-render.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-leads.js` -> `dashboard-leads.js` + `dashboard-leads-quota.js`
- `agents-plugin-tool/internal/wsdashboard/assets/tracker-wiki.js` -> `tracker-wiki.js` + `tracker-wiki-card.js`
- `agents-plugin-tool/internal/wsdashboard/pages.go`
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`
- `agents-plugin-tool/internal/wsdashboard/ticketmap_assets_test.go`
- `agents-plugin-tool/internal/wsdashboard/auth_refresh_ui_test.go`
- `agents-plugin-tool/internal/wsdashboard/workflow_mode_banner_test.go`
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-date.test.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/harness-switch-env.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/tracker-scroll.test.cjs`
- `agents-plugin-tool/internal/wsdashboard/frontend-compact-agent-state.test.js`
- `agents-plugin-tool/internal/wsdashboard/frontend-companion-choice.test.js`
- `agents-plugin-tool/internal/wsdashboard/frontend-approval.test.js`
- `ai-docs/ref/tracker-mockup/index.html`

## Prior Decisions

- `4811751c` (2026-12-24, commit): "Owner-authorized Wave 1 Batch 2B mechanical refactor ((6927)=a, (6928)=a) with T0 transparent served-byte parity verified against base 71d846e8999f6eb66927f81ce6f61c031ef17558." — bearing: supports
- `35ba0ded` (2026-12-24, commit): "Owner (6927)=a and (6928)=a Wave 1 serial asset split (T0 transparent); both assembled scripts verified byte-identical via cmp against 4171b6fdebec." — bearing: supports
- `e57f606b` (2026-12-24, commit): "T0 transparent verbatim mechanical split under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a): all nine fragments are < 35,840 B, LF-only, and concatenate byte-identically to pre-split HEAD 274dde68." — bearing: supports
- `eb13cdf2` (2026-12-24, commit): "Verbatim byte-for-byte split of tracker-mount.js, tracker-picker.js, and tracker-menu.js into 9 fragments all < 35,840 B (max 30,365 B), preserving pages.go/script_bundles.go assembly order." — bearing: supports
- `2faede81` (2026-12-24, commit): "Leaf 1 of 261224-refactor-split-dashboard-audit-and-jank-assets: verbatim line-slice split with zero runtime/byte change on '' concatenation, preserving LF endings and attached docblocks." — bearing: supports
- `acdf04cd` (2026-12-23, commit): "Follows the auth-refresh-classic.mjs classic-bundle pattern ahead of dashboard-leads.js so hosted lead pages render a compact tonal .bpcard with zero polling timers." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 classic-JS assets split into 6 fragments plus `pages.go`, 4 Go tests, `testdata/asset-source.cjs`, 6 JS/CJS test readers, and `ai-docs/ref/tracker-mockup/index.html` |
| scope.surface | internal | Verbatim `""`-concatenated classic-JS fragment split inside existing `dashboard.js` and `tracker.js` IIFEs |
| scope.new_public_symbol | no | Concatenated runtime scripts are byte-for-byte identical to pre-split `HEAD` |
| scope.new_type_contract | no | Zero DOM, CSS, i18n, HTTP, or JS runtime API contract changes |
| scope.test_surface | existing | Updates existing Go/Node contract and raw-reader tests (`asset_source_test.go`, `ticketmap_assets_test.go`, `auth_refresh_ui_test.go`, `workflow_mode_banner_test.go`, `testdata/asset-source.cjs`, and 6 JS/CJS readers) |
| complexity.reuse_points | confirmed | Extends Wave 1 & Slot 1 (`261224-refactor-split-dashboard-ticketmap-and-tracker-panel`, `e57f606b`, `eb13cdf2`) `pages.go` + `testdata/asset-source.cjs` (`L38-39`) verbatim fragment convention |
| complexity.side_effect_risk | moderate | Touches shared `pages.go` script lists (`dashboardScriptFiles`, `trackerScriptFiles`), 4 Go tests, 6 raw JS/CJS readers, and `ai-docs/ref/tracker-mockup/index.html`; zero `cardsScriptFiles`, `allowlist.tsv`, `.gitattributes`, or `pages_script_map.go` edits |
| risk.correctness | moderate | Exact verbatim `""` concatenation, comment-attached cut points (`dashboard-ticketmap-graph.js:613/614`, `dashboard-leads.js:577/578`, `tracker-wiki.js:366/367`), and IIFE scope validation in `ticketmap_assets_test.go` |
| risk.fit | low | Follows established Wave 1 & Slot 1 `pages.go` serial-slot pattern and existing `//go:embed` globs (`assets/dashboard-*.js`, `assets/tracker-*.js` at `pages.go:29`) |
| risk.test | moderate | Direct `fs.readFileSync` test readers, Goja asset loads (`auth_refresh_ui_test.go:255`, `workflow_mode_banner_test.go:288`), and `ticketmap_assets_test.go` must update atomically with the split |
| risk.security_or_contract | moderate | Preserves byte-identical `dashboard.js`/`tracker.js` IIFE scope, `dashboard-leads.js` ordering after `auth-refresh-classic.mjs` and `workflow-mode-banner-classic.mjs`, `TestCommonCodeHasNoHarnessNameBranch` token rules, and zero `allowlist.tsv` churn |

## Phases

### Phase 1: Mechanically split the 3 Slot 2 dashboard JS assets `<= 30 KiB` and align manifests & test readers

1. **`dashboard-ticketmap-graph.js` (`57,450 B`, `1,235` lines — inside `ticketMap.graph = (function () { ... })();` at `L18..1235`):**
   - Split before `L614` (`// Snapshot the viewport, label obstacles and font before applying` + `L616 function resize()`): retain `L1..613` (`29,161 B`) in `dashboard-ticketmap-graph.js`, move `L614..1235` (`28,289 B`) into `dashboard-ticketmap-graph-render.js` (exact sum `57,450 B`).
   - Register `"dashboard-ticketmap-graph-render.js"` immediately after `"dashboard-ticketmap-graph.js"` in `pages.go` (`dashboardScriptFiles`, currently `L129`), `asset_source_test.go` (`L46`), and `testdata/asset-source.cjs` (`fragments`, `L38`).
   - Update `ticketmap_assets_test.go` (run Slot 2 from `develop >= 15ae21eaba74`, where Slot 1 `261224-refactor-split-dashboard-ticketmap-and-tracker-panel` is merged `.done/` with its `pages.go`, `asset_source_test.go`, `ticketmap_assets_test.go`, `testdata/asset-source.cjs`, and `ai-docs/ref/tracker-mockup/index.html` edits): append `"dashboard-ticketmap-graph-render.js"` immediately after `"dashboard-ticketmap-graph.js"` in `TestTicketMapAssetPositions` (`:36`), validate the concatenation of `dashboard-ticketmap-graph.js` + `dashboard-ticketmap-graph-render.js` as one graph IIFE (`ticketMap.graph = (function () {` .. `  })();` with no top-level function) in `TestTicketMapScriptScope` (`:59-76`), and add `"assets/dashboard-ticketmap-graph-render.js"` to `TestTicketMapSourcesNameNoRepositoryTickets` (`:205`).
   - Update `testdata/ticketmap-date.test.cjs:16,78` to load the assembled `dashboard-ticketmap-graph.js` fragments via `readAssetSource('wsdashboard', 'dashboard-ticketmap-' + f + '.js')` (or concatenating `dashboard-ticketmap-graph.js` + `dashboard-ticketmap-graph-render.js`).
2. **`dashboard-leads.js` (`57,379 B`, `1,162` lines — top-level declarations inside `dashboard.js` IIFE):**
   - Split before `L578` (`function quotaDraw(st) {`, immediately after `L577 }` closing `modelMetadataWarningDraw`; no leading docblock above `L578`): retain `L1..577` (`27,987 B`) in `dashboard-leads.js`, move `L578..1162` (`29,392 B`) into `dashboard-leads-quota.js` (exact sum `57,379 B`).
   - Register `"dashboard-leads-quota.js"` immediately after `"dashboard-leads.js"` in `pages.go` (`dashboardScriptFiles`, currently `L178`), `asset_source_test.go` (`L46`), and `testdata/asset-source.cjs` (`fragments`, `L38`, automatically updating all 6 `readAssetSource` callers: 4 pure-Node suites `auto-permission-controls.test.cjs`, `bundle-badge-surfaces.test.cjs`, `lead-popover.test.cjs`, `session-switch-stale-hud.test.cjs` plus 2 opt-in Playwright browser fixture/suite files `composer-meter-fixture.cjs` and `model-catalog-refresh.browser.cjs`).
   - Migrate the 4 raw `fs.readFileSync` readers (`testdata/harness-switch-env.cjs:12`, `frontend-compact-agent-state.test.js:51`, `frontend-companion-choice.test.js:13`, `frontend-approval.test.js:6`) to `readAssetSource('wsdashboard', 'dashboard-leads.js')` (or load both fragments).
   - Update `auth_refresh_ui_test.go:255` and `workflow_mode_banner_test.go:288` to load `"dashboard-leads.js"` followed by `"dashboard-leads-quota.js"` via `runDashboardAssetInGoja` (per `(7090)`, leaving production `pages_script_map.go` unchanged).
3. **`tracker-wiki.js` (`56,910 B`, `756` lines — top-level declarations inside `tracker.js` IIFE):**
   - Split before `L367` (`// The wiki as the Items panel's card spec...` + `L368 function cardWiki(v, narrow)`): retain `L1..366` (`28,371 B`) in `tracker-wiki.js`, move `L367..756` (`28,539 B`) into `tracker-wiki-card.js` (exact sum `56,910 B`).
   - Register `"tracker-wiki-card.js"` immediately after `"tracker-wiki.js"` in `pages.go` (`trackerScriptFiles`, currently `L422`), `asset_source_test.go` (`L50`), `testdata/asset-source.cjs` (`fragments`, `L38`), and `ai-docs/ref/tracker-mockup/index.html:88`.
   - Update `testdata/tracker-scroll.test.cjs:6-11,156,158` (`wkClips` at `L452`, `wkFramePlace` at `L455`, `wkFrameRead` at `L459` all move to Part 2) so both `L156` and `fn()` read via `readAssetSource('wsdashboard', file)` (or read `tracker-wiki-card.js`).

Out of scope: `cards-gallery-global.js` (deferred behind active `261224-feat-ext-chat-ui-polish-and-mail-docked-header`), `capsules.js`, `dashboard-frames.js`, `dashboard-settings*.{js,css}`, `companion/default-pack/state-machine.js`, `allowlist.tsv`, `harness_name_scan_test.go`, `pages_script_map.go`, and `.gitattributes`.

### Result (4738a59c) - 2026-12-24

- Mechanically split the 3 Wave 2 `pages.go` serial Slot 2 classic-JS assets verbatim into 6 LF-only fragments `<= 30,720 B` each (`cmp` and SHA-256 byte-identical on `""` concatenation against base `c15bd6672ceb7c967e6d1db4fbcdc6e0167ba6d3`):
  - `dashboard-ticketmap-graph.js` (`29,161 B`, `LF=613`, `CR=0`) + `dashboard-ticketmap-graph-render.js` (`28,289 B`, `LF=622`, `CR=0`) = `57,450 B` (SHA-256 `089aa213bcfe9ea7462cec9bd8913231fc50b361e6d8f82ccaafbd92bd5a5694`)
  - `dashboard-leads.js` (`27,987 B`, `LF=577`, `CR=0`) + `dashboard-leads-quota.js` (`29,392 B`, `LF=585`, `CR=0`) = `57,379 B` (SHA-256 `1c48d9f69f2656965448b745a1ff11759ab3e10d3d39d4d23a20ed75da62e5ef`)
  - `tracker-wiki.js` (`28,371 B`, `LF=366`, `CR=0`) + `tracker-wiki-card.js` (`28,539 B`, `LF=390`, `CR=0`) = `56,910 B` (SHA-256 `c23e47f745ef171da83b0b3b6a492de18ceac2b4a718ee0691ecd71511325355`)
- Aligned `pages.go` (`dashboardScriptFiles`, `trackerScriptFiles`), `asset_source_test.go`, `ticketmap_assets_test.go`, `auth_refresh_ui_test.go:255-256` and `workflow_mode_banner_test.go:288-289` (sequential Goja loading per `(7090)`, leaving `pages_script_map.go` unchanged), `testdata/asset-source.cjs`, `testdata/ticketmap-date.test.cjs`, `testdata/harness-switch-env.cjs` (with `readAssetSource` hoisted ahead of line 12), `testdata/tracker-scroll.test.cjs`, `frontend-compact-agent-state.test.js`, `frontend-companion-choice.test.js`, `frontend-approval.test.js`, and `ai-docs/ref/tracker-mockup/index.html:88`.
- Forbidden paths diff (`cards-gallery-global.js`, `cards_test.go`, `jank_sourcemap_test.go`, `allowlist.tsv`, `harness_name_scan_test.go`, `pages_script_map.go`, `.gitattributes`) is empty.
- Verification: `gofmt` & `go vet ./internal/wsdashboard` OK; targeted `wsdashboard` (`7.119s`), `-short` `TestDashboard|TestTracker|TestLead|TestTicketMap|TestAuthRefresh|TestWorkflowModeBanner|TestAssemble|TestPages|TestScript|TestFrontend` (`31.983s`), `frontendcontract` (`10.832s`), `wsagent` `TestCommonCodeHasNoHarnessNameBranch` (`3.769s`), `wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` (`5.277s`), and 9 pure-Node test suites (incl. 47/47 `frontend-companion-choice` + `frontend-harness-switch`) passed. Pre-existing `frontend-approval.test.js:123` (`ReferenceError: authRefreshDraw is not defined`; 5 pass / 1 fail) reproduced identically on base `c15bd6672ceb7c967e6d1db4fbcdc6e0167ba6d3` and left untouched. Unfiltered `go test ./internal/wsdashboard` hit lock/240s timeouts (stopped at `TestCompanionStudioSyncAutoCatalogAndRejections/v1_catalog`, which passes alone in `0.20s`).
- Review (`full`, clamped to `medium` tier; 4 fresh read-only lenses): `correctness`, `fit` (2 minor comment-only notes), `test`, and `performance` all returned `clean` with zero `escalation:` signals and recorded clean review receipts over `c15bd6672ceb7c967e6d1db4fbcdc6e0167ba6d3..4738a59cf43f97a0f0eac959bc65142335ac0cb1`.

## Verification

1. Byte-size, LF-only EOL, and verbatim `""`-concatenation byte-parity check against pre-split base commit (`PRE_SPLIT_SHA`):
   - Confirm `wc -c <= 30,720` and zero CRLF bytes (`! grep -l $'\r' ...`) on all 6 modified/created JS asset files (`dashboard-ticketmap-graph.js`, `dashboard-ticketmap-graph-render.js`, `dashboard-leads.js`, `dashboard-leads-quota.js`, `tracker-wiki.js`, `tracker-wiki-card.js`).
   - Verify `cmp` byte-equality of `cat <part1> <part2>` vs `git show "${PRE_SPLIT_SHA:-HEAD}:..."` for all 3 logical assets, plus `gofmt -l` and `go vet ./internal/wsdashboard`.
2. Run Go verification suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestTicketMap|TestAuthRefresh|TestWorkflowModeBanner|TestAssembleDashboardScripts|TestTrackerMockupI18nIsCurrent' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
3. Run targeted Node unit suites covering all updated pure-Node JS/CJS readers (including `frontend-harness-switch.test.js` via `harness-switch-env.cjs`; the remaining 2 `dashboard-leads.js` `readAssetSource` consumers, `composer-meter-fixture.cjs` and `model-catalog-refresh.browser.cjs`, are opt-in Playwright browser harness files covered by the shared `testdata/asset-source.cjs` `fragments` map and verified in Go/Node via `readAssetSource('wsdashboard', 'dashboard-leads.js')`):
   - `node --test agents-plugin-tool/internal/wsdashboard/testdata/ticketmap-date.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/tracker-scroll.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/session-switch-stale-hud.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/bundle-badge-surfaces.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/auto-permission-controls.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/lead-popover.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-compact-agent-state.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-choice.test.js agents-plugin-tool/internal/wsdashboard/frontend-harness-switch.test.js agents-plugin-tool/internal/wsdashboard/frontend-approval.test.js`
4. Confirm `git diff -- agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js agents-plugin-tool/internal/wsdashboard/cards_test.go agents-plugin-tool/internal/wsdashboard/jank_sourcemap_test.go agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go .gitattributes` is empty.
