---
title: "대시보드 board-virtual·companion-state-machine 에셋 기계적 분할"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261224-refactor-split-dashboard-rail-overview-usage-assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 24c825fc2c56e6ff
sage-review-completeness-reviewed: 24c825fc2c56e6ff
completed: 2026-12-24
---

# Split Dashboard Board Virtualization and Companion State Machine Assets

## Background

Wave 1 Batch 2B's second ticket follows `261224-refactor-split-dashboard-rail-overview-usage-assets` on the shared `pages.go` / `asset_source_test.go` serial axis. At `816616f0c416575ee53026365aa7e8a0870eab40`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` is 1,432 lines / 79,363 B and `dashboard-companion-state-machine.js` is 1,833 lines / 81,709 B (3,265 L / 161,072 B total). Separate their existing sections while preserving exact source bytes.

## Decisions

- Owner `(6927)=a` and `(6928)=a` authorize production-first Wave 1 mechanical splits and the serial asset chain. No new decision IDs are reserved.
- Split board virtualization into three fragments and the companion runtime into four fragments, all strictly `< 35,840 B` (35 KiB), targeting `<= 30,720 B`. Use verbatim `""` concatenation inside existing shared scopes. Reject new wrappers, independent evaluation of IIFE slices, behavioral cleanup, new scheduling, state-machine redesign, and size exemptions.
- **T0 transparent:** retain exported window APIs, DOM, lifecycle/retention, timers, recovery and auto-wake semantics, event/wire/store/manifest formats. Old binaries/clients encounter the same assembled bytes. Embedded reads (`pages.go:758-778`), logical dashboard/companion reads (`pages_script_map.go:18-19,38-39,45-53`), and bundle reads (`script_bundles.go:57-69`) retain the original ordered source; source-map ranges reflect new fragments.
- **Keep the middle board fragment named `dashboard-board-virtual.js`:** `virtualMarkExemptDirty` is declared at **L494**, with calls at L378,385,463,467,468,479 and export at L1426. `internal/frontendcontract/testdata/allowlist.tsv:152` pins `read-phase-write / internal/wsdashboard/assets/dashboard-board-virtual.js / virtualMarkExemptDirty`. Retain the complete declaration in the original filename; **zero allowlist edits**. It is the only row touching either exact target path; companion has no rows.
- Preserve leading comments and section banners. Move the selection block from L449 (comment + `virtualSelectionKeys` L451 + `virtualSelectionChanged` L452) together into Part 2. The scratch L452 boundary separates this cohesive block. Companion Part 3 starts with the dedicated auto-wake banner L1014; do not detach it.
- **Attributes audit:** no path-specific `.gitattributes` entries or size exceptions match either file. `git check-attr --all` reports only global `text: auto` / `eol: lf`. No exception lines or historical exemption commits need removal/supersession under `(6927)=a` / `(6928)=a`. Preserve global L9 normalization.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- All modified tests follow unified waits; do not add sleeps, timeout literals, baseline rows, or allowlist edits.
- Existing `pages.go:29` `assets/dashboard-*.js` embed covers all seven outputs. Preserve Part 1's IIFE opening and Part 4's IIFE close in companion; board fragments remain within the existing dashboard wrapper.
- Locked exclusions: `dashboard-composer-delivery.js`, `backend.go`, `ephemeral_pool.go`, `children.go`, `proxy.go`, `server_dispatch.go`, `ws-mcp-launcher.py`, `holder.py`, `runner_conv.go`, `claude-mod/*`.
- Baseline lines cite `816616f0c416`. Rebase after the predecessor lands, locate by symbol, and repeat size/reader/attribute verification; do not overwrite earlier serial work.

## Prior Art

`pages.go:41-204` `dashboardScriptFiles` and L206 onward `companionScriptFiles` concatenate with `""` (`pages_script_map.go:45-53`, `script_bundles.go:57-69,155,170`). `testdata/asset-source.cjs:34` already maps logical fragments to ordered raw files without separators.

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a production-first Wave 1 (>= 60 KiB Bucket A); (6928)=a umbrella tracker with disjoint child tickets serialized on pages.go / asset_source_test.go." — bearing: constrains
- 2a473ed58cff (2026-12-23, commit): "The permanent primary latch must invalidate an existing wake even when fallbackSandbox returns early for an already-present fallback run." — bearing: constrains
- d4e990d93f6d (2026-12-23, commit): "single-charge accounting and (6760) takeover: scheduleRecovery success cancels any pending wake so ordinary recovery owns the restart exclusively." — bearing: constrains
- 261223-feat-companion-recovery-policy-relaxation-and-subreasons (2026-12-23, Decisions): "(6750)=a and (6751)=a settle 4-axis companion recovery policy relaxation, auto-wake, and closed diagnostic subreason codes." — bearing: constrains
- 7e8b2eae379d (2026-12-17, commit): "Phase 1 of 261216-feat-whiteboard-realtime-inplace-update-and-motion keeps wire and stores unchanged (T0) and protects live selections and external drafts." — bearing: constrains
- c152fc9a3d04 (2026-12-16, commit): "virtualSelectionLive (dashboard-board-virtual.js) caches whether a non-collapsed Selection may exist." — bearing: constrains
- 3c28a9688c75 (2026-11-29, commit): "Split dashboard-board-anchor.js into four cohesive single-IIFE fragments under 40 KiB preserving indentation and leading newlines for regex extractors." — bearing: supports
- 74e1ac5b45ac (2026-07-24, commit): "global * text=auto eol=lf normalization in .gitattributes:9 preserves byte-exact shipped text on Windows (retained; no path-specific size exception)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 2 assets become 7 fragments plus loaders and direct readers |
| scope.surface | cross-module | internal/wsdashboard, frontend/src/lib/companion-state-machine, internal/wswhiteboard/panel_header_rows_browser_test.go |
| scope.new_public_symbol | no | Same WsBoardVirtual and companion stateMachine exports |
| scope.new_type_contract | no | T0; existing event/store/manifest shapes preserved |
| scope.test_surface | existing | Existing Go, Node, TS and Playwright readers below |
| complexity.reuse_points | confirmed | pages.go#L67,L217; asset_source_test.go#L46,L53; testdata/asset-source.cjs#L34 |
| complexity.side_effect_risk | moderate | Seven fragments must be joined before parsing/evaluation |
| risk.correctness | moderate | Recovery/ticker lifecycle and virtualization must remain byte-identical |
| risk.fit | low | Owner (6927)=a and (6928)=a |
| risk.test | moderate | Raw VM readers and cross-package browser reader require explicit migration |
| risk.security_or_contract | moderate | virtualMarkExemptDirty L494 stays in allowlist-pinned filename |

## Phases

### Phase 1: Split Both Assets and Repair Raw Readers

#### Verified Split Plan

Remeasured at `816616f0c416`; temporary raw slices were joined and compared using concrete `cmp` against each `git show HEAD:<asset>`. Both comparisons exited 0. Proposed new filenames do not exist at this HEAD.

| Original | Output in assembly order | Baseline lines | Bytes | Responsibility |
|---|---|---|---:|---|
| dashboard-board-virtual.js | dashboard-board-virtual-state.js | 1-448 | 22,580 | Anchor/growth state, row change log, history/topic counts, lease synchronization |
| dashboard-board-virtual.js | dashboard-board-virtual.js | 449-938 | 28,442 | Selection comment/state, exemptions including virtualMarkExemptDirty, store/reclaim, stubs/collapse, pending frame, stash |
| dashboard-board-virtual.js | dashboard-board-virtual-reconcile.js | 939-1432 | 28,341 | Collapsed take/drop, pause/hydrate/admit/prune, reconcile/reset and WsBoardVirtual |
| dashboard-companion-state-machine.js | dashboard-companion-state-machine.js | 1-511 | 21,430 | IIFE open, constants, watermark/phase, stage signals, library/runner wrapper through report |
| dashboard-companion-state-machine.js | dashboard-companion-state-machine-recovery.js | 512-1013 | 22,423 | alive, history/conductor snapshots, quiet/fallback/recovery through scheduleRecovery |
| dashboard-companion-state-machine.js | dashboard-companion-state-machine-lifecycle.js | 1014-1453 | 20,314 | Dedicated auto-wake banner/timer, stop/disposeHost/getCtx/startTicker |
| dashboard-companion-state-machine.js | dashboard-companion-state-machine-host.js | 1454-1833 | 17,542 | createPrimary, attach/activate/retry/channel/diagnostics, stateMachine export and IIFE close |

#### Assembly and Direct Reader Updates

Paths below are relative to `agents-plugin-tool/`. Both full filenames and bare stems were searched across this package, `frontend/test/**`, and root `scripts/`; no additional stem-only asset reader was found. Actual TS tests reside under `frontend/src/`.

- Replace `internal/wsdashboard/pages.go:67` with state/original/reconcile and L217 with original/recovery/lifecycle/host in that exact order. Update explicit expected lists in `internal/wsdashboard/asset_source_test.go:46,53`.
- Add both original names to `internal/wsdashboard/testdata/asset-source.cjs:34`'s fragment map so logical helper readers receive full source. Do not wrap any individual fragment or use separator-inserting joins within a split original.
- **Cross-package Go direct reader:** `internal/wswhiteboard/panel_header_rows_browser_test.go:118` directly `os.ReadFile`s `../wsdashboard/assets/dashboard-board-virtual.js` for its `/virtual.js` fixture, wrapped at L128. Concatenate all three dashboard fragments in order before applying that existing wrapper; keep test coverage and HTTP behavior intact. This reader was absent from the older scratch evidence.

**Virtualization raw JS readers that require explicit assembly (7 files):**

- `internal/wsdashboard/testdata/board-stub-harness.cjs:7-13`
- `internal/wsdashboard/testdata/board-virtualize-harness.cjs:9-14`
- `internal/wsdashboard/testdata/board-snap-deck-0512.test.cjs:9-14`
- `internal/wsdashboard/testdata/session-swap-layout.test.cjs:622` (`asset` uses raw `readFileSync`)
- `internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs:87-88` (`read` supports source overlay; exercised by `board-scroll-update-boundary.browser.cjs` and sibling callers `board-viewport-nav-bounce.browser.cjs`, `board-reading-restore.browser.cjs`, `board-center-anchor.browser.cjs`, `board-idle-panel.browser.cjs`)
- `internal/wsdashboard/testdata/board-scroll-stability.browser.cjs:46`
- `internal/wsdashboard/testdata/board-viewport-live-blank.browser.cjs:73`

Switch these to logical `readAssetSource` or explicitly join all three fragments; preserve source-overlay behavior in the boundary fixture. Importing the helper elsewhere in a file does not make these raw reads assembled.

**Virtualization helper readers (transparent once the map is added):**

- `internal/wsdashboard/frontend-perf-switch-scroll.test.js:9,11`, `internal/wsdashboard/frontend-viewport-first-switch.test.js:16`, `internal/wsdashboard/frontend-loaf-phase2-contracts-1.cjs:282-287`.
- `internal/wsdashboard/testdata/board-scroll-update-harness.cjs:170,173` uses `source` alias of `readAssetSource`; `internal/wsdashboard/testdata/board-scroll-stability.test.cjs:12`, `internal/wsdashboard/testdata/board-anchor.test.cjs:13`, `internal/wsdashboard/testdata/board-dial-and-preview.test.cjs:13`, `internal/wsdashboard/testdata/board-snap-deck-feel.browser.cjs:31`, `internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs:18,912`, `internal/wsdashboard/testdata/title-click-scroll-top.test.cjs:14`, `internal/wsdashboard/testdata/board-free-canvas-harness.cjs:10`.
- `internal/wsdashboard/testdata/panel-freeze-harness.cjs:19,21,23,27,41`: `read` aliases the logical helper, so `virtualIsItemExempt`, `VIRTUAL_ASK_SEL`, `virtualHasAskItem`, and writer extraction continue against full original source. Do not classify it as raw fs merely because its call is named `read`.
- `internal/wsdashboard/testdata/composite-budget.browser.cjs:1062` is a comment, not a source reader.

**Companion raw readers (6 files):**

- `frontend/src/lib/companion-state-machine/stage-integration.test.ts:20` directly `readFileSync`s the original; `frontend/src/lib/companion-state-machine/stage-update-integration.test.ts:65,140` uses a raw `source` reader. Assemble all four fragments before running the companion script.
- `internal/wsdashboard/frontend-companion-input-wiring.test.js:251`, `internal/wsdashboard/frontend-companion-brain-watermark.test.js:158`, and `internal/wsdashboard/frontend-companion-brain-phase.test.js:91,454,656,941` use raw fs helpers. Preserve the latter's `new vm.Script(..., { importModuleDynamically })` semantics when switching to assembled source.
- `internal/wsdashboard/testdata/frontend-dump.test.cjs:327` directly asserts `RECOVERY_DELAYS_MS`; it remains in original Part 1, so this assertion can stay on the raw file. Verify rather than weakening it.
- No separate companion `readAssetSource` caller of this exact filename was found at baseline. `internal/wsdashboard/asset_source_test.go:53` covers the complete companion bundle.

#### Verification

Capture `split_base=$(git rev-parse HEAD)` before implementation edits after the blocker lands. From repository root in Bash:

```bash
asset_dir=agents-plugin-tool/internal/wsdashboard/assets
cmp <(git show "$split_base:$asset_dir/dashboard-board-virtual.js") <(cat "$asset_dir/dashboard-board-virtual-state.js" "$asset_dir/dashboard-board-virtual.js" "$asset_dir/dashboard-board-virtual-reconcile.js")
cmp <(git show "$split_base:$asset_dir/dashboard-companion-state-machine.js") <(cat "$asset_dir/dashboard-companion-state-machine.js" "$asset_dir/dashboard-companion-state-machine-recovery.js" "$asset_dir/dashboard-companion-state-machine-lifecycle.js" "$asset_dir/dashboard-companion-state-machine-host.js")
for f in dashboard-board-virtual-state.js dashboard-board-virtual.js dashboard-board-virtual-reconcile.js dashboard-companion-state-machine.js dashboard-companion-state-machine-recovery.js dashboard-companion-state-machine-lifecycle.js dashboard-companion-state-machine-host.js; do
  test "$(wc -c < "$asset_dir/$f")" -lt 35840 || exit 1
done
git diff --exit-code "$split_base" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv
```

Require both `cmp` exits 0 and unchanged full dashboard/companion assembled bytes in existing parity tests.

- Go: `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestScriptBundlesFrameMatchesPriorAssembly|TestFrameScriptSourceMapSubFiles' ./internal/wsdashboard)`.
- Node: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-perf-switch-scroll.test.js frontend-viewport-first-switch.test.js frontend-loaf-phase2.test.js frontend-companion-input-wiring.test.js frontend-companion-brain-watermark.test.js frontend-companion-brain-phase.test.js testdata/board-anchor.test.cjs testdata/board-stub.test.cjs testdata/board-virtualize.test.cjs testdata/board-snap-deck-0512.test.cjs testdata/session-swap-layout.test.cjs testdata/wbupdate-virtualstore-perf.test.cjs testdata/board-scroll-stability.test.cjs testdata/board-dial-and-preview.test.cjs testdata/title-click-scroll-top.test.cjs testdata/panel-freeze.test.cjs testdata/frontend-dump.test.cjs)`.
- TS: `(cd agents-plugin-tool/frontend && node --test src/lib/companion-state-machine/stage-integration.test.ts src/lib/companion-state-machine/stage-update-integration.test.ts)`.
- Contracts/broad readers: `npm run --prefix agents-plugin-tool/frontend contract` and `npm run --prefix agents-plugin-tool/frontend test:node`.
- Playwright environment on verified Home Mac: `NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules`, `WS_PLAYWRIGHT_MODULE=$NODE_PATH/playwright`, `PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright`, `WS_REQUIRE_FRONTEND_BUILD=1` (export all; otherwise use installed host equivalents).
- Build `npm run --prefix agents-plugin-tool/frontend build`; run the missed cross-package lane `(cd agents-plugin-tool && go test -tags browser -count=1 -run '^TestPanelHeaderRowsBrowser$' ./internal/wswhiteboard)` and raw-reader lanes `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/board-scroll-stability.browser.cjs testdata/board-viewport-live-blank.browser.cjs testdata/board-snap-deck-feel.browser.cjs testdata/board-scroll-update-boundary.browser.cjs)` (the latter exercises `board-scroll-update-boundary-fixture.cjs` and its source-overlay path).
- Use `ws/exec.locked` for heavy builds, browser, race, and multi-package suites; unlocked exec for narrow checks. Report missing browser prerequisites as omissions rather than passes.

Both refactor content and intent checklists were applied during drafting. Source sizes, attached boundaries, allowlist path, reader classification, and temporary `cmp` were verified; implementation suites remain the implementer's responsibility. No visual design or open Owner decision is introduced.

### Result (35ba0ded44be) - 2026-12-24

- **Landed (`35ba0ded44be`):**
  - Split `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (1,432 L / 79,363 B) verbatim into 3 LF-only fragments strictly `< 35,840 B`: `dashboard-board-virtual-state.js` (22,580 B), `dashboard-board-virtual.js` (28,442 B, retaining `virtualMarkExemptDirty` at line 46 for `allowlist.tsv:152` and the selection block at line 1), and `dashboard-board-virtual-reconcile.js` (28,341 B).
  - Split `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js` (1,833 L / 81,709 B) verbatim into 4 LF-only fragments strictly `< 35,840 B`: `dashboard-companion-state-machine.js` (21,430 B, IIFE open), `dashboard-companion-state-machine-recovery.js` (22,423 B), `dashboard-companion-state-machine-lifecycle.js` (20,314 B, auto-wake banner), and `dashboard-companion-state-machine-host.js` (17,542 B, IIFE close).
  - Updated `internal/wsdashboard/pages.go`, `internal/wsdashboard/asset_source_test.go`, `internal/wsdashboard/testdata/asset-source.cjs`, cross-package `internal/wswhiteboard/panel_header_rows_browser_test.go`, all ticket-listed virtualization and companion raw JS/TS/browser readers (preserving `vm.Script` `importModuleDynamically` in `frontend-companion-brain-phase.test.js`, source-overlay handling in `board-scroll-update-boundary-fixture.cjs`, older-tree `existsSync` filtering in `board-scroll-stability.browser.cjs`, and raw `RECOVERY_DELAYS_MS` assertion in `testdata/frontend-dump.test.cjs`), plus 10 additional dynamic-stem raw readers discovered during repo-wide audit (`stage-spawn-integration.test.ts`, `stage-cue-integration.test.ts`, `frontend-companion-default-conductor.test.js`, `frontend-companion-host-authority.test.js`, `frontend-companion-vrm-cadence.test.js`, `board-snap-deck-{p2,p3,p4,0512}.browser.cjs`, `board-scroll-p1-fixes.browser.cjs`).
  - Zero edits to `.gitattributes`, `internal/frontendcontract/testdata/allowlist.tsv`, or locked warm-branch overlap files.
- **Verification:**
  - Byte parity `cmp` against base `4171b6fdebec` exited 0 for both assets (79,363 B / SHA-256 `7fa00d8c...`; 81,709 B / SHA-256 `464a56b2...`), all 7 fragments `< 35,840 B` and LF-only, `git diff --exit-code` clean on `.gitattributes` and `allowlist.tsv`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` PASS.
  - Go: `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestScriptBundlesFrameMatchesPriorAssembly|TestFrameScriptSourceMapSubFiles|TestScriptBundlesExposeServingParts' ./internal/wsdashboard` PASS; `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil` PASS.
  - Frontend/TS: `npm run --prefix agents-plugin-tool/frontend build && npm run --prefix agents-plugin-tool/frontend verify` (typecheck, `npm test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`) PASS; all 4 `companion-state-machine/stage-*-integration.test.ts` suites 19/19 PASS.
  - Node: 22 targeted `internal/wsdashboard` suites 483/484 PASS (sole failure is source-disjoint pre-existing drift at `frontend-perf-switch-scroll.test.js:1055` against untouched `dashboard-rail.js:72` `railRootKey = null`).
  - Playwright browser lanes: `go test -tags browser -count=1 -run '^TestPanelHeaderRowsBrowser$' ./internal/wswhiteboard` PASS (10/10 viewports); `board-scroll-stability.browser.cjs`, `board-viewport-live-blank.browser.cjs`, and `board-scroll-update-boundary.browser.cjs` (29/29) PASS; `board-snap-deck-feel.browser.cjs` 4/6 PASS (2 source-disjoint failures at `:333` and `:452` verified receiving byte-identical 79,363 B `readAssetSource` output on an untouched fixture).
  - Full four-lens `:large` review (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`) over `4171b6fdebec..35ba0ded44be`: all 4 clean (2 Minor items in `fit` noted only; zero escalations; 4 independent clean receipts recorded).
- **Decisions:**
  - Migrated 10 additional dynamic-stem raw readers discovered beyond the ticket's literal list so no executable JS/TS/browser test loads a truncated fragment.
  - Retained `testdata/frontend-dump.test.cjs:327` on the raw Part 1 file because it intentionally checks only `RECOVERY_DELAYS_MS`, which remains at line 11 of `dashboard-companion-state-machine.js`.
