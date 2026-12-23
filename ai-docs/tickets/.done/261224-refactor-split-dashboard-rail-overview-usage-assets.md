---
title: "대시보드 rail·overview·usage-werk 에셋 기계적 분할"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261224-refactor-split-dashboard-conv-and-stream-assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 66d8f9fc237ec05b
sage-review-completeness-reviewed: 66d8f9fc237ec05b
completed: 2026-12-24
---

# Split Dashboard Rail, Overview, and Usage Werk Assets

## Background

Wave 1 Batch 2B continues the `pages.go` serial chain after `261224-refactor-split-dashboard-conv-and-stream-assets`. At `816616f0c416575ee53026365aa7e8a0870eab40`, three assets in `agents-plugin-tool/internal/wsdashboard/assets/` total 4,545 lines / 235,025 B: `rail.js` (1,705 L / 80,803 B), `overview.js` (1,520 L / 77,164 B), and `usage-werk.js` (1,320 L / 77,058 B). Split them mechanically without changing served source bytes.

## Decisions

- Owner `(6927)=a` and `(6928)=a` authorize Wave 1 production-first mechanical splits and serialization on `pages.go` / `asset_source_test.go`. No new Owner decision IDs are reserved.
- Split into nine ordered classic-JS fragments, each strictly `< 35,840 B` (35 KiB), preserving declaration comments, wrappers, lexical scope, and execution order. Target `<= 30,720 B` where a cohesive boundary permits; overview's 31,173 B first fragment is below the strict ceiling. Reject reformatting, TypeScript migration, new wrappers, runtime changes, and size-guard exemptions.
- **T0 transparent:** existing binaries and clients see the same assembled scripts, window symbols, DOM/CSS, API/wire/store/manifest formats, and behavior. Embedded reads (`pages.go:758-778`), logical reads (`pages_script_map.go:15-53`), rendering (`pages.go:869-875,957,986,1073,1075,1111`), and bundle assembly (`script_bundles.go:57-80`) must preserve bytes. Raw fragment names and source-map ranges necessarily reflect the split; existing original names remain represented.
- **Overview joiner:** `dashboardOverviewScriptFiles` (`script_bundles.go:22`) currently ends in `"overview.js"` and is joined with `"\n;\n"` in `pages.go:957` and `script_bundles.go:77`. Do not insert raw IIFE slices into that separator-joined list. Assemble a dedicated `overviewScriptFiles` sub-slice with `""`, then append it after the four existing lead modules using exactly the existing `"\n;\n"` boundary. Apply this in both rendering and `ScriptBundles`, following the cards lead/fragments pattern (`script_bundles.go:84-93`, `pages.go:990-1009`). Add logical `overview.js` lookup in `pages_script_map.go` and the CJS declarations map.
- **Zero edits to `internal/frontendcontract/testdata/allowlist.tsv`:** retain original `rail.js` on Part 3 for `hover` L1241 (row 222) and `topWatch.deferFit` L1498 (row 110); original `overview.js` on Part 3 for `bindOverlayScroll` L1130 (row 220) and `mountState` L1437 (row 105); original `usage-werk.js` on Part 1 for `bindWerkChartHover` L344 and nested `window.WsUsage.mount.bindWerkChartHover.schedule` / `window2.WsUsage.mount.bindWerkChartHover.schedule` (rows 117-118). These are all six rows for these exact dashboard paths. Keep `classify` L1206 in `overview.js` for the direct `ticketmap_assets_test.go:157` check.
- **Attributes audit:** `git check-attr --all` reports only `text: auto`, `eol: lf` for all three paths. No path-specific `.gitattributes` entry or size exception exists, so there are no exception lines to remove or prior exemption decisions to supersede under `(6927)=a` / `(6928)=a`. Preserve global `.gitattributes:9` `* text=auto eol=lf`; its Windows byte-parity purpose remains applicable.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- All modified tests obey unified waits; no new wait-budget literals, fixed sleeps, or baseline/allowlist exemptions.
- Keep `rail-sources.js` (15,365 B) after the three rail fragments. Keep new usage fragments immediately after `usage-werk.js`, before `usage-popover-slots.js` / `usage-popover.js` (`usage-slots.test.js:380-381`).
- Locked exclusions: `dashboard-composer-delivery.js`, `backend.go`, `ephemeral_pool.go`, `children.go`, `proxy.go`, `server_dispatch.go`, `ws-mcp-launcher.py`, `holder.py`, `runner_conv.go`, and `claude-mod/*`.
- Line citations below are HEAD grounding, not fixed edit coordinates: blockers will shift shared-file lines. Rebase after the blocker lands; locate by symbol/filename and rerun reader/attribute audits.

## Prior Art

`railScriptFiles` (`pages.go:36-39`) and `usageScriptFiles` (`pages.go:404-414`) already concatenate with `""`; `pages_script_map.go:28-31,45-53` implements their logical source reads. `testdata/asset-source.cjs:21,27,34-49` parses explicit Go string lists or fragment maps; its declaration parser requires literal entries with trailing commas.

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a production-first Wave 1 (>= 60 KiB Bucket A); (6928)=a umbrella tracker with disjoint child tickets serialized on pages.go / asset_source_test.go." — bearing: constrains
- 7c7d3f443cfb (2026-12-23, commit): "spans are built once internally by captureFramePartSpans over the retained frame body; served and source-map bytes stay unchanged." — bearing: constrains
- 4ac566566242 (2026-12-23, commit): "Governing constraints: ticket 261223-refactor-wsdashboard-devassets-heap-floor phase 1 frame script memory slice; T0 only, served and source-map bytes unchanged." — bearing: constrains
- f61421544cc7 (2026-12-23, commit): "Built workflow-mode-ui-classic.mjs as a single classic IIFE entry exposing window.WsWorkflowModeUI in both dashboardScriptFiles and dashboardSettingsScriptFiles." — bearing: constrains
- 7b2f4e3e8821 (2026-12-11, commit): "Replace detached DOM retention with owner-scoped string records and keyed fold slots in rail." — bearing: constrains
- e18128f52331 (2026-12-10, commit): "Update the CSS asset manifest, embed/integrity lists, browser fixtures, idle asset bundle, and the rail size-cap test for the new fragment." — bearing: supports
- da89cddbae7f (2026-12-03, commit): "preserve Werk chart and heatmap metric coverage while replacing retired group tabs and variable widths with unified-frame assertions." — bearing: constrains
- 74e1ac5b45ac (2026-07-24, commit): "global * text=auto eol=lf normalization in .gitattributes:9 preserves byte-exact shipped text on Windows (retained; no path-specific size exception)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 assets become 9 fragments; pages.go, pages_script_map.go, script_bundles.go, asset_source_test.go, CJS helper, existing direct readers |
| scope.surface | cross-module | internal/wsdashboard, frontend/src/lib, internal/wswhiteboard/testdata/pill-hold.test.cjs |
| scope.new_public_symbol | no | Existing window exports and assembled scripts retained |
| scope.new_type_contract | no | T0; no schema/store/manifest/API changes |
| scope.test_surface | existing | Direct and helper readers below; Go, Node, TS, browser commands |
| complexity.reuse_points | confirmed | pages.go#L36, pages_script_map.go#L15, script_bundles.go#L84, testdata/asset-source.cjs#L19 |
| complexity.side_effect_risk | moderate | Overview sub-slice must avoid separator injection inside its IIFE |
| risk.correctness | moderate | Exact ordering, comments, wrappers, and overview lead separator must survive |
| risk.fit | low | Owner (6927)=a and (6928)=a |
| risk.test | moderate | Raw fragment readers must switch to assembled source; suites run during implementation |
| risk.security_or_contract | moderate | All six allowlist rows and classify filename pinned; no exemptions |

## Phases

### Phase 1: Split the Three Assets and Preserve Both Assembly Paths

#### Verified Split Plan

Ranges and byte counts below were remeasured on `816616f0c416`. Temporary verbatim fragments were concatenated and compared by concrete `cmp` against `git show HEAD:<asset>`: all three comparisons passed. Proposed new names are collision-free at this HEAD.

| Original | Output in assembly order | Baseline lines | Bytes | Responsibility |
|---|---|---|---:|---|
| rail.js | rail-layout.js | 1-586 | 29,292 | IIFE opening, drafts/sets/imports, layout and moves |
| rail.js | rail-attention.js | 587-1077 | 23,948 | Leading find comment, row lookup/keyMove, swapGate, attention, wtRollup, folds |
| rail.js | rail.js | 1078-1705 | 27,563 | REVIVE_MOVES banner, revive/leave/modals, hover, topWatch, WsRail and IIFE close |
| overview.js | overview-cards.js | 1-599 | 31,173 | IIFE opening, state, preview helpers, card DOM/data |
| overview.js | overview-refresh.js | 600-1102 | 24,939 | Overlay cards, positioning, reveal/rove, refresh planning/application |
| overview.js | overview.js | 1103-1520 | 21,052 | Preview scheduling, bindOverlayScroll, classify, mountState, exports and IIFE close |
| usage-werk.js | usage-werk.js | 1-450 | 24,576 | Constants/formatters, tooltip/axis/hover, segments and donut |
| usage-werk.js | usage-werk-details.js | 451-854 | 25,756 | computeWerkRightAxis through patchWerkDetails |
| usage-werk.js | usage-werk-table.js | 855-1320 | 26,726 | buildWerkTable through drawWerkCharts |

The scratch ranges 589/1080 for rail cut leading comments off their declarations; use 587/1078 as above. No implementation logic extraction is needed.

#### Loaders and Reader Inventory

All relative paths in this subsection are under `agents-plugin-tool/` unless stated otherwise. Search both full filenames and bare stems with `rg -n -F -e '<filename>' -e "'<stem>'" -e '"<stem>"' agents-plugin-tool scripts`, inspect helper definitions and distinguish comments/string labels from I/O. No source-reader hits were found under `frontend/test/**`; actual TS readers are in `frontend/src/`.

- `internal/wsdashboard/pages.go:29`: rail and overview currently have explicit embeds; add `assets/rail-layout.js`, `assets/rail-attention.js`, `assets/overview-cards.js`, `assets/overview-refresh.js` (or suitable restricted globs). Existing `assets/usage-*.js` covers usage outputs. Replace `railScriptFiles` L37 and `usageScriptFiles` L407 entries in place; preserve original surrounding order.
- Update `asset_source_test.go:56` rail list; add a logical `usage.js` assembly case (none exists in this table at baseline), plus coverage of logical `overview.js` through the new raw sub-slice. Update `script_bundles_test.go`'s overview expected assembly as well as `script_bundles.go`; retain source-map filenames checked by `jank_sourcemap_test.go:184,186`.
- `testdata/asset-source.cjs`: rail declaration already follows `railScriptFiles`, and `usage.js` already follows `usageScriptFiles` (`:27`, matching `pages_script_map.go:30-31`); add `overview.js` -> `overviewScriptFiles`. A separate `usage-werk.js` -> three-fragment entry is only needed if introducing direct per-file fragment lookups. Do not make a logical overview read include the four lead modules.

**Direct dashboard rail readers requiring assembled source (not automatically repaired by helper map changes):**

- Go `internal/wsdashboard/railscript_test.go:688,753,888` calls `dashboardFS.ReadFile`; switch to logical `dashboardTestAsset`. Embedded Node snippets in `selection_composer_test.go:354` and `note_images_test.go:53` use `readFileSync`; load assembled rail before VM/eval.
- `frontend/src/lib/rail-label-feedback.test.ts:50,354`, `rail-session-migrate-handlers.test.ts:15` (compiles `new Script`): concatenate before compiling/extracting.
- `internal/wsdashboard/frontend-rail-layout.test.js:196,220,246` (raw helper `asset`/function extraction), `frontend-voice-input-badge.test.js:499`, `usage-werk.test.js:9` (reads raw `assets/rail.js`, not `usage-werk.js`).
- `internal/wsdashboard/testdata/{draft-swap.test.cjs:22,draft-merge.test.cjs:21,notifications.test.cjs:12,rail-attention.test.cjs:7,rail-worktree-fold.test.cjs:6,textrefs.test.cjs:423,textfiles-harness.cjs:500}`. The latter's `readAssetFile` is a raw fs reader, not `readAssetSource`.
- Direct but preserved: `testdata/loaf-hotfix.test.cjs:52` extracts `popPlace`, retained in original Part 3; `testdata/composite-budget.browser.cjs:66` scans original rail's source lines and pins `botOver` metadata alongside `composite-classify.cjs:44` / `composite-classify.test.cjs:96`. Keep these filename/function contracts and verify green.

**Logical rail readers (no call-site rewrite solely for splitting):**

- Go `pageview_hover_browser_test.go:14`, `ide_shell_browser_test.go:21,136,414`, `shell_browser_test.go:145`, `shell_test.go:40` use `mustAsset` -> `dashboardTestAsset`; L136 already invokes CJS `readAssetSource`. `assets_id_heavy_test.go:56` checks raw IDs, not a standalone rail program; verify it stays valid.
- `frontend-perf-switch-scroll.test.js:27`, `frontend-rail-row-signals.test.js:13` (`source` aliases `readAssetSource`); testdata `relago.test.cjs:109`, `worktree-detached.test.cjs:28`, `subagent-close.test.cjs:395`, `lead-popover.test.cjs:119`, `rail-hold-dot.test.cjs:9`, `permission-controls-fixture.cjs:35`, `hold-confirm.test.cjs:766`, `row-resume-client.cjs:179`, `composer-meter-fixture.cjs:83`, `session-reset-retention.test.cjs:153-154`, `codex-resets.browser.cjs:22`, and `usage-{agy,footer,popover}.browser.cjs:18,21,29` use `readAssetSource`.
- Exclude false positives: `frontend-loaf-phase1.test.js:390,401` passes `whiteboard=true`; `frontend-interaction.test.js:36`, `css_collision_test.go:234`, board browser `rail.js` readers, and `internal/wswhiteboard/rail_layout_test.go:16` refer to whiteboard rail, not this asset. Other `dashboard-rail.js` rows are a different file.

**Overview direct readers:**

- `internal/wsdashboard/ticketmap_assets_test.go:157,206` reads original bytes directly; preserve `classify` in Part 3 and check both assertions. `overview_test.go:72`, `overview_focus_test.go:9`, `overview_browser_test.go:18,69,118,216`, `overview_focus_browser_test.go:18` use `mustAsset`; new logical lookup makes them assembled.
- `internal/wswhiteboard/testdata/pill-hold.test.cjs:527` is a cross-package raw `readFileSync` and needs assembled overview.
- `internal/wsdashboard/testdata/board-snap-deck-{0512,p3,p4}.browser.cjs:223,216,240` use raw `readAsset(WSD,...)`; switch to assembled overview.
- Helper callers stay transparent after adding the overview map: `testdata/board-free-canvas-harness.cjs:18`, `board-hold-all.test.cjs:13`, `board-navigation.test.cjs:443,479`, `board-stub.test.cjs:428,480`, `overview-preview-shape.test.cjs:8`, `overview-translucent-overlay.browser.cjs:96`, `board-snap-deck-feel.browser.cjs:28`, `overview-related-agents.browser.cjs:87` (`asset` aliases `readAssetSource`); `board-free-canvas-contracts-0.cjs:170` consumes harness source.
- Root `scripts/board-headless.mjs:488` reads current live source via `readAssetSource`; historical baselines at `scripts/board-headless.mjs:489,943-946` and `scripts/board-headless/overview-focus.mjs:150-165` intentionally use `git show ref:<original>` (not `readAssetSource`). Preserve historic reference bytes; current logical lookup must return all raw overview fragments, so byte-coverage checks remain meaningful.

**Usage:** no JS raw reader of `usage-werk.js` was found. Preserve ordering assertion `usage-slots.test.js:380-381`, `jank_sourcemap_test.go:184`, and the declarative `internal/wsagent/harness_name_scan_test.go:198` reference. Bare-stem searches found no additional dashboard asset I/O.

#### Verification

Run after the blocker lands; capture its pre-split baseline with `split_base=$(git rev-parse HEAD)` before editing (do not compare against post-split HEAD). From repository root in Bash:

```bash
asset_dir=agents-plugin-tool/internal/wsdashboard/assets
cmp <(git show "$split_base:$asset_dir/rail.js") <(cat "$asset_dir/rail-layout.js" "$asset_dir/rail-attention.js" "$asset_dir/rail.js")
cmp <(git show "$split_base:$asset_dir/overview.js") <(cat "$asset_dir/overview-cards.js" "$asset_dir/overview-refresh.js" "$asset_dir/overview.js")
cmp <(git show "$split_base:$asset_dir/usage-werk.js") <(cat "$asset_dir/usage-werk.js" "$asset_dir/usage-werk-details.js" "$asset_dir/usage-werk-table.js")
for f in rail-layout.js rail-attention.js rail.js overview-cards.js overview-refresh.js overview.js usage-werk.js usage-werk-details.js usage-werk-table.js; do
  test "$(wc -c < "$asset_dir/$f")" -lt 35840 || exit 1
done
git diff --exit-code "$split_base" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv
```

Require all comparisons to exit 0. Also compare full rail/usage/overview logical rendering and ScriptBundles outputs against the pre-split equivalents in existing assembly/parity tests, including the unchanged overview lead separators.

- Go: `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestScriptBundlesFrameMatchesPriorAssembly|TestFrameScriptSourceMapSubFiles|TestAssetIDFollowsAssetContent|TestDevAssetsIDFollowsEverySourceFragment|TestRailScript|TestRailDraftRestore|TestRailRowMenuSquadPromotionScript|TestOverviewPageIntegration|TestOverviewDismissDoesNotTouchBoardScroll|TestTicketMapPageIntegration' ./internal/wsdashboard)`.
- Node: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-rail-layout.test.js frontend-rail-row-signals.test.js frontend-voice-input-badge.test.js usage-werk.test.js usage-slots.test.js testdata/draft-swap.test.cjs testdata/draft-merge.test.cjs testdata/notifications.test.cjs testdata/rail-attention.test.cjs testdata/rail-worktree-fold.test.cjs testdata/textrefs.test.cjs testdata/textfiles.test.cjs testdata/loaf-hotfix.test.cjs testdata/composite-classify.test.cjs testdata/overview-preview-shape.test.cjs testdata/board-navigation.test.cjs)` and `(cd agents-plugin-tool/internal/wswhiteboard && node --test testdata/pill-hold.test.cjs)`.
- TS: `(cd agents-plugin-tool/frontend && node --test src/lib/rail-label-feedback.test.ts src/lib/rail-session-migrate-handlers.test.ts)`.
- Contracts/broad readers: `npm run --prefix agents-plugin-tool/frontend contract`, `npm run --prefix agents-plugin-tool/frontend test:node`.
- Playwright Go lane: export `NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules`, `WS_PLAYWRIGHT_MODULE=$NODE_PATH/playwright`, `PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright`, `WS_REQUIRE_FRONTEND_BUILD=1` on the verified Home Mac (else use the host's installed Playwright). Build via `npm run --prefix agents-plugin-tool/frontend build`; run `(cd agents-plugin-tool && go test -tags browser -count=1 -run 'TestOverviewPureContracts|TestOverviewFilterContracts|TestOverviewStateFilterLifecycle|TestOverviewHoverDwellCancel|TestOverviewKeyboardExposedViewport|TestBoardOverviewTranslucentOverlayBrowser|TestOverviewRelatedAgentsBrowser|TestSelectionComposer|TestBoardNoteImages|TestRestoreHeldKeepsTheNewestSendsAnswer|TestRailMarks' ./internal/wsdashboard)`.
- Raw browser readers: `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/board-snap-deck-0512.browser.cjs testdata/board-snap-deck-p3.browser.cjs testdata/board-snap-deck-p4.browser.cjs testdata/composite-budget.browser.cjs)`.
- Heavy builds, multi-package/race tests, and browser suites use `ws/exec.locked`; narrow checks use unlocked exec. A missing browser environment is a reported verification omission, never a claimed pass.

Ticket preparation checked content and intent against both refactor checklists. Evidence gathering and dry-run `cmp` passed; implementation suites above remain to be run by the implementer. No visual mockup or unresolved design decision exists.

### Result (e57f606b) - 2026-12-24

- **Landed (`e57f606b`):**
  - Split `agents-plugin-tool/internal/wsdashboard/assets/rail.js` (80,803 B), `overview.js` (77,164 B), and `usage-werk.js` (77,058 B) verbatim into nine LF-only classic-JS fragments strictly `< 35,840 B` each: `rail-layout.js` (29,292 B), `rail-attention.js` (23,948 B), `rail.js` (27,563 B); `overview-cards.js` (31,173 B), `overview-refresh.js` (24,939 B), `overview.js` (21,052 B); `usage-werk.js` (24,576 B), `usage-werk-details.js` (25,756 B), `usage-werk-table.js` (26,726 B).
  - Updated `pages.go`, `pages_script_map.go`, `script_bundles.go`, `asset_source_test.go`, `script_bundles_test.go`, and `testdata/asset-source.cjs`: `overviewScriptFiles` is joined with `""` and appended after `dashboardOverviewLeadScriptFiles` using `"\n;\n"` in both `pages.go` rendering and `ScriptBundles` (mirroring `cards`); `rail-sources.js` remains after the rail fragments and usage fragments stay before `usage-popover-slots.js` / `usage-popover.js`.
  - Updated direct and bare-stem readers across `internal/wsdashboard` (including `testdata/session-swap-cancel-fallback.test.cjs`), `frontend/src/lib/`, and `internal/wswhiteboard/testdata/pill-hold.test.cjs` to consume assembled sources while preserving `classify` in `overview.js` and `popPlace` in `rail.js`. Zero edits to `.gitattributes`, `allowlist.tsv`, or locked warm-branch overlap files.
- **Verification:**
  - `cmp` vs `git show 274dde68` (all 3 assets byte-identical), `< 35,840 B` fragment cap, LF-only check, and `git diff --exit-code` on `.gitattributes` and `allowlist.tsv`: pass.
  - `go test -count=1 ./internal/wsdashboard` (targeted assembly, bundle, overview, rail, ticketmap, and HUD tests) + `go test -tags heavy -count=1 -run 'TestAssetIDFollowsAssetContent|TestDevAssetsIDFollowsEverySourceFragment' ./internal/wsdashboard`: pass.
  - `npm run --prefix agents-plugin-tool/frontend build && verify` (`typecheck`, `test`, `test:node`, `contract` including `TestFrontendSourceContract` and `TestJSTestwaitRatchet`): pass.
  - Targeted Node (`15` `wsdashboard` suites + `usage-slots` ordering) and TS (`rail-label-feedback.test.ts`, `rail-session-migrate-handlers.test.ts`, 29/29): pass.
  - `go test -tags browser` (`10/11` targeted Playwright suites: `Overview*`, `RailMarks`, `BoardNoteImages`, `RestoreHeld`, `SelectionComposerPopup*`): pass.
  - Pre-existing base-HEAD (`274dde68`) failures (unrelated, reproduced/verified disjoint): `usage-slots.test.js:565` (`:has()` in untouched `usage-*.css`), `wswhiteboard/testdata/pill-hold.test.cjs` (2/16 cases), `TestSelectionComposerSendSnapshotsAndCancel` (`assetsSkewed` ReferenceError in `dashboard-composer-input.js:110` from `33911218b3`), `testdata/board-snap-deck-{0512,p3,p4}.browser.cjs` (`boardJsonActive`/`boardChoiceResets` ReferenceError), and `testdata/composite-budget.browser.cjs` (requires Go harness URL).
- **Review:** Full four-lens `:large` read-only review (`correctness`, `fit`, `test`, `performance`) over `274dde680046a3545df90742a4d895c0e1e6da5e..e57f606b7a4abe140e06f5006a26ec6fe219761e` returned clean across all four lenses with authenticated `review.receipt` records and no findings or escalations.

