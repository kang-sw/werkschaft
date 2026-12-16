---
title: "CI 소크 Run 2: stream.js 분할, 진부한 switch-hotfix 테스트 제거 및 Node 스위트 검증 게이트 보강"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: sibling CI soak ticket
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a1370c5deb20a993
sage-review-completeness-reviewed: a1370c5deb20a993
completed: 2026-12-16
---

# CI Soak Run 2: Split `stream.js`, Retire Obsolete `switch-hotfix` Check, and Close Node-Suite Verify Gate

## Background

The lead reported that CI Soak Run 2 (`https://github.com/kang-sw/werkschaft/actions/runs/49694098814` at `988f50ac5a8c86fd51b0934297e0ecf180bcc430`) exposed two frontend regressions on Ubuntu and Windows. Both reproduce locally with Node v25.9.0 at `13c1990b7e` by running `node --test internal/wsdashboard/testdata/{loaf-phase4-assets,switch-hotfix,ticketmap-state}.test.cjs` in Bash from `agents-plugin-tool` (16 passed, 2 failed, 0 skipped).

1. **Cluster A (`TestFrontendLoafPhase4Contracts` / `loaf-phase4-assets.test.cjs`)**: `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` grew from 58,718 B to 59,898 B in commit `a1a40fd7a7`, breaching its strict `< 59,392` B cap (506 B above the cap and 507 B above the largest passing size). The test comment at `loaf-phase4-assets.test.cjs:11-14` already documents splitting the file as the planned follow-up rather than raising the cap again.
2. **Cluster B (`TestSwitchHotfixClient` / `switch-hotfix.test.cjs:25-38`)**: Commit `7be699fbb1` intentionally replaced `var pendingGraph` buffering with abort-on-suspend and refetch-on-activate (`dashboard-ticketmap.js:907-926,1083-1097`), which is already verified in a mounted VM fixture by `ticketmap-state.test.cjs:254-283`. In `switch-hotfix.test.cjs:31`, `s.indexOf('    var pendingGraph')` returns `-1`, producing an empty slice and leaving `c.fetchGraph` undefined.
3. **Systemic gate gap & stale markers**: In addition to typechecking, `npm run verify` runs `frontend/src/**/*.test.ts`, two `wstestutil` suites, and `frontendcontract` Go checks (`agents-plugin-tool/frontend/package.json:7-12`). The two failing Node suites are covered by `//go:build browser` Go wrappers (`board_snap_deck_test.go:1-25`, `frontend_node_suites_test.go:1`, `ticketmap_model_test.go:22-30`), which are excluded from untagged `go test` and skip under `-short` (CI lite). The routine frontend gates in `frontend-authoring.md` §§7–8 therefore do not guarantee execution of either failing suite. The lead's source-slice audit also identified two stale unreferenced suites: `agents-plugin-tool/internal/wsdashboard/frontend-perf-1642.test.js:630` (passes vacuously via `-1 < N` against `overview.js:276`) and `agents-plugin-tool/internal/wsdashboard/testdata/files-explorer.browser.cjs:22,27` (stale marker, only referenced by `agents-plugin-tool/internal/frontendcontract/testdata/jstestwait-baseline.tsv:1016`).

## Decisions

- **(5100) Wire CI-active Node-only `testdata` suites into `npm run verify`, add fail-loud `between()` helper, and retire obsolete/stale tests** (Owner confirmed option `a`):
  - Add an npm script included in `npm run verify` (`agents-plugin-tool/frontend/package.json`) that executes all **CI-active (Go-wrapped)** Node-only `testdata/*.test.cjs` suites under `internal/wsdashboard/` and `internal/wswhiteboard/` (excluding `*.browser.cjs`), and update `ai-docs/manuals/frontend-authoring.md` to document this gate.
  - Add a shared fail-loud `between(src, start, end)` test helper that throws immediately when a start or end marker is missing (rather than silently returning an empty slice via `indexOf(...) === -1`), and migrate `switch-hotfix.test.cjs` and directly affected sibling marker-slicing tests onto it.
  - Delete obsolete test 2 of `agents-plugin-tool/internal/wsdashboard/testdata/switch-hotfix.test.cjs` (`:25-38`), whose `pendingGraph` behavior was deliberately replaced by `7be699fbb1` and is already covered by `ticketmap-state.test.cjs:254-283`.
  - Delete the two confirmed stale orphaned suites: `agents-plugin-tool/internal/wsdashboard/frontend-perf-1642.test.js` and `agents-plugin-tool/internal/wsdashboard/testdata/files-explorer.browser.cjs` (along with its baseline row at `agents-plugin-tool/internal/frontendcontract/testdata/jstestwait-baseline.tsv:1016`).
  - Rejected: wiring all unverified non-browser Node tests into `npm run verify` before `v0.55.10` (high risk of unverified legacy orphan failures blocking release); deferring the `npm run verify` gate, `between()` helper, and stale orphan cleanup entirely (leaves the systemic gate gap open).
- **(5106) [technical] Select Go-wrapped Node cases by execution mode.** Include pure Node cases in mixed suites such as `composer-usercmd-compact.test.cjs`. Isolate the verifier child from `WS_PLAYWRIGHT_MODULE` so Chromium cases stay disabled even on a browser-equipped developer machine. Exclude browser-only `composer-bang.test.cjs` and `dogfood-browser.test.cjs`. Rejected: skipping a whole mixed suite loses CI-active Node coverage, and executing by suffix alone admits browser-only files.
- **(5101) Split `stream.js` at line 742 (`// Lazy history...`) into `stream-lazy.js` immediately after `"stream.js"` in `pageStreamFiles`, retaining the `59,392` B cap entry for `stream.js`** (Owner confirmed):
  - Move `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` lines 742 through EOF (19,518 B: lazy history fetch, name batching, hydration helpers, image refresh, and tail listeners) into `agents-plugin-tool/internal/wswhiteboard/assets/stream-lazy.js` (`stream.js` drops to 40,380 B).
  - Register `"stream-lazy.js"` immediately after `"stream.js"` in `pageStreamFiles` (`agents-plugin-tool/internal/wswhiteboard/render_assets.go:45-54`), update `asset_source_test.go:89` and `loaf-phase4-assets.test.cjs:8` (default 40,960 B cap for `stream-lazy.js`, retaining the 59,392 B entry for `stream.js`), and verify `jank_sourcemap_test.go:180`.
  - Rejected: cutting earlier at line 710 to restore the 40,960 B cap for `stream.js` — breaks `board-scroll-update-boundary-fixture.cjs:66` (`payload`/`refresh`/`shell` at `:378/:391/:726`).
- **(5102) Compatibility Tier T0 and `stream-navigation.js` out-of-scope boundary** (Owner confirmed):
  - Preserve the SHA-256 of both the assembled stream and frame executable JavaScript. Permit changes only to derived source-map metadata, MapID and resource references for the new fragment. Verify its range in `TestFrameScriptSourceMapSubFiles` (option a, clarified 2026-12-16 11:39 KST).
  - Rejected: coalescing ranges to preserve all response bytes would lose accurate attribution to `stream-lazy.js`.
  - `stream-navigation.js` (48,461 B / 49,152 B cap, 691 B headroom) remains untouched in this ticket and is tracked as a post-`v0.55.10` follow-up.
- **(5107) [technical] Regression evidence.** Use the local Node v25.9.0 reproduction (16 passed, 2 failed, 0 skipped). Rejected: treating lead-reported remote CI results as independently verified.
- **(5108) [technical] Scope of `between(src, start, end)`.** Migrate both surviving `switch-hotfix.test.cjs` slices and the shared `SH_SWAP_MS` slice in `session-swap-cancel-fallback.test.cjs:451-454`. Include the start marker, exclude the end marker, and throw a diagnostic for missing or misordered markers. Rejected: broader migration of unrelated slices without a shared affected marker.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Compatibility Tier:** T0 — no wire schema, protocol or store changes. Keep the executable bytes from `render_assets.go` (`pageStreamFiles`), `asset-source.cjs` and dashboard `FrameScriptFile` identical across the split. Use the same build inputs on both sides.
- **Shared IIFE & assembly order:** `stream.js:5` opens an outer IIFE closed at `agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js#L290`. `stream.js:742` (after closing `split` at `:741`, before `function lazy` at `:750`) is an internal declaration boundary inside that shared IIFE. The suffix parses independently under `new vm.Script` but relies on the assembled scope at runtime. `"stream-lazy.js"` MUST be placed immediately after `"stream.js"` in `pageStreamFiles` (`render_assets.go:45-54`) to preserve variable initialization (`fetching`, `nameBatch`, `targets`, `imageStamp`) and top-level listener registration order (`stream.js:1047-1066`), and its filename MUST match `stream-*.js` for `//go:embed` (`render_assets.go:26`) and `asset_source_test.go:47-64`.
- **Source-map attribution (5102):** `agents-plugin-tool/internal/wswhiteboard/render_assets.go#L275-L285` emits a named fragment per file. `agents-plugin-tool/internal/wsdashboard/pages.go#L940-L942` retains those names; `agents-plugin-tool/internal/wsdashboard/pages_script_map.go#L90-L133` emits per-file ranges. Splitting adds a range and changes source-map JSON, MapID, and the served source-map resource identity (`agents-plugin-tool/internal/wsdashboard/frame_assets.go#L133-L171`).
- **Raw `stream.js` consumers preserved:** `stream_script_test.go:209-217` (`readyHeight` at `:430`), `board-scroll-update-boundary-fixture.cjs:66` (`payload`/`refresh`/`shell` at `:378/:391/:726`), and `frontendcontract/testdata/allowlist.tsv:140-141` (`stream.js` + `admitted`/`resume`) MUST continue matching against `stream.js`.
- **Asset list & sourcemap consistency:** Update `asset_source_test.go:89` and `loaf-phase4-assets.test.cjs:8`, keep LF line endings only, and verify `jank_sourcemap_test.go:180`.
- **OS/CI parity & wait-criteria rules:** Never add `exec.Command("node")` in untagged Go test files (`TestBrowserTagGuard`, `ai-docs/manuals/testing.md`); never add new `jstestwait` baseline rows (`ai-docs/manuals/frontend-authoring.md`).
- **Node-suite selection (5100, 5106):** A `*.test.cjs` suffix and Go wrapper do not establish Node-only execution: `agents-plugin-tool/internal/wswhiteboard/testdata/dogfood-browser.test.cjs#L7-L35` launches Chromium, while `agents-plugin-tool/internal/wsdashboard/testdata/composer-usercmd-compact.test.cjs#L733-L767` mixes pure checks with optional Playwright acceptance. Wrapper forms include helper calls, cross-package relative paths (`agents-plugin-tool/internal/wsdashboard/frontend_node_suites_test.go#L120-L124`), glob expansion (`agents-plugin-tool/internal/wsdashboard/ticketmap_model_test.go#L26-L30`), direct Node execution without --test (`agents-plugin-tool/internal/wswhiteboard/pill_layout_test.go#L17`), and name-filtered browser commands (`agents-plugin-tool/internal/wsdashboard/composer_exec_browser_test.go#L34-L45`). Account for those forms, inline `require` invocations (`board_exposure_client_test.go:14`) and filtered Node commands (`topic_header_test.go:331`). A file read only as a fixture, such as `files-workspace-picker.test.cjs` in `files_browser_test.go:58-74`, has no standalone suite to run.
- **Out of scope:** Do not modify `stream-navigation.js` (48,461 / 49,152 B cap). Auditing the remaining unreferenced historical JS test files is deferred to a separate post-`v0.55.10` chore ticket per `(5100)`.

## Prior Decisions

- 42f81fd86e (2026-12-13, commit): "Pure T0 test-only change; adheres to testing.md browser-tag guard so untagged go test spawns no Node processes." — bearing: constrains
- 212c5ce579 (2026-12-13, commit): "T0 compatibility: frontend JS assets and tests only; zero file overlap with Hotfix A." — bearing: supports
- 184af59975 (2026-12-14, commit): "Root causes are harness drift after production changes" — bearing: supports
- 7be699fbb1 (2026-12-16, commit): "Owner cancellation and generation checks discard obsolete fetches and work without retaining per-session scheduler keys." — bearing: supports
- 1e32875ed6 (2026-12-13, commit): "Reused the existing dashboard and whiteboard serving lists and extracted shared frame, viewer, document-frame, answer, and settings assembly helpers to prevent manifest drift." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes stream fragments, assembly, Node suites, frontend/package.json and frontend-authoring.md. |
| scope.surface | cross-module | Shared stream assembly and dashboard/whiteboard Node verification gate. |
| scope.new_public_symbol | no | No new production API; between is a test helper. |
| scope.new_type_contract | no | Existing production signatures preserved; between is test-only. |
| scope.test_surface | existing | loaf-phase4-assets.test.cjs, switch-hotfix.test.cjs, asset_source_test.go and existing Go wrappers. |
| complexity.reuse_points | confirmed | pageStreamFiles and asset-source.cjs already concatenate ordered fragments without separators. |
| complexity.side_effect_risk | moderate | File order controls shared-IIFE initialization and listeners. |
| risk.correctness | moderate | Preserve assembled SHA-256 and raw stream.js marker consumers. |
| risk.fit | moderate | New npm gate must select Go-wrapped Node suites without browser dependencies. |
| risk.test | high | Source-slice marker drift and newly enabled suites can expose previously hidden failures. |
| risk.security_or_contract | moderate | Keep executable hashes stable while preserving source-map attribution and untagged Go test isolation. |

## Phases

### Phase 1: Split `stream.js`, retire obsolete `switch-hotfix` check, and close Node-suite verify gate

- **Cluster A (`stream.js` split):**
  - Split `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` at line 742 (`// Lazy history...`) into `agents-plugin-tool/internal/wswhiteboard/assets/stream-lazy.js` (LF line endings).
  - Register `"stream-lazy.js"` immediately after `"stream.js"` in `pageStreamFiles` (`agents-plugin-tool/internal/wswhiteboard/render_assets.go:45-54`).
  - Update `agents-plugin-tool/internal/wswhiteboard/asset_source_test.go:89` and `agents-plugin-tool/internal/wsdashboard/testdata/loaf-phase4-assets.test.cjs:8` (default 40,960 B cap for `stream-lazy.js`; retain 59,392 B cap for `stream.js`). The existing `new vm.Script` checks at `loaf-phase4-assets.test.cjs:19-23` cover both the new fragment and the assembled stream.
  - Prove stream and frame executable SHA-256 equality. Extend `TestFrameScriptSourceMapSubFiles` (`wsdashboard/jank_sourcemap_test.go:180`) to verify the unique `stream-lazy.js` range immediately follows `stream.js` and maps to the new fragment's source. Verify `TestPageSource*`, `TestHistoryReadyHeightAcceptsZeroHeightRows`, board-scroll-boundary tests, and `frontendcontract`.
- **Cluster B (obsolete `switch-hotfix` & stale orphan cleanup):**
  - Delete obsolete test 2 of `agents-plugin-tool/internal/wsdashboard/testdata/switch-hotfix.test.cjs` (`:25-38`).
  - Delete `agents-plugin-tool/internal/wsdashboard/frontend-perf-1642.test.js` and `agents-plugin-tool/internal/wsdashboard/testdata/files-explorer.browser.cjs`, removing the corresponding entry from `agents-plugin-tool/internal/frontendcontract/testdata/jstestwait-baseline.tsv:1016`.
  - Add the shared `between(src, start, end)` helper per (5108). Replace both remaining `switch-hotfix.test.cjs` slices and the `SH_SWAP_MS` slice in `session-swap-cancel-fallback.test.cjs:451-454`. Test exact start-inclusive, end-exclusive output, absent start, absent end and misordered markers.
- **Systemic `npm run verify` Node-suite gate:**
  - Wire all CI-active (Go-wrapped) Node-only `testdata/*.test.cjs` suites under `internal/wsdashboard/` and `internal/wswhiteboard/` (excluding `*.browser.cjs`) into `agents-plugin-tool/frontend/package.json` `verify` script so every frontend verification run catches asset-budget and source-slice regressions before merge.
  - Verify that eligible Node cases execute with and without `WS_PLAYWRIGHT_MODULE` in the parent environment, without launching Chromium. Preserve existing wrapper filters and ensure suite failures propagate through `verify`.
  - Update `ai-docs/manuals/frontend-authoring.md` to document the new Node-only suite inclusion in `npm run verify`.
- **Verification boundary:**
  - From `agents-plugin-tool`, run `node frontend/build.mjs --install`, `npm run --prefix frontend verify` and `python3 scripts/generate-package-assets.py` per `frontend-authoring.md` §7. Check that both formerly failing suites and the mixed suite's pure Node cases execute. Record the selected suites and verify a missing marker causes the gate to fail before restoring the valid input.
  - `go test -tags browser -run 'TestFrontendLoafPhase4Contracts|TestSwitchHotfixClient|TestTicketMapModel|TestSessionSwapCancelFallback|TestBoardScrollUpdateBoundaryContracts' ./internal/wsdashboard` passes.
  - Untagged `go test ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract ./internal/wstestutil` passes, including `TestPageSource*`, `TestHistoryReadyHeightAcceptsZeroHeightRows`, `wsdashboard/jank_sourcemap_test.go`, `TestTestwaitRatchet` (`agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`), and `TestBrowserTagGuard`.
  - Record pre-split and post-split SHA-256 values for the assembled stream and the actual frame executable body (`a.files[a.data.FrameScriptFile].body`, `jank_sourcemap_test.go:155`) in `### Result`. Verify equality for each pair separately and confirm the new map range. At `13c1990b7e`, `readAssetSource('wswhiteboard', 'stream.js')` returns 233,354 UTF-8 bytes with SHA-256 `217e4befbc3ba6176a6a9374731a3181cd3ff72dcea427c192d70582e6fe22e9`. Compare against the implementation base if it has advanced.

### Result (2184553feb) - 2026-12-16

- Split the shared stream at line 742 into 40,380 B and 19,518 B LF fragments. The original cap stays at 59,392 B and the new file uses the default 40,960 B cap. The raw `payload`, `refresh` and `shell` slices still match the base. `stream-navigation.js` is unchanged.
- Retired the obsolete buffered ticket-map test and both stale orphans, including the single frozen wait entry. The existing mounted ticket-map tests cover cancellation and reactivation. The three migrated slices use `between` with four isolated boundary and diagnostic checks.
- `npm run verify` now includes an explicit manifest in `frontend/test-node-suites.mjs`. An independent comparison of executable Go references, cross-package calls and the ticket-map glob against `npm run test:node -- --list` matched all 177 paths (171 dashboard and six whiteboard). The manifest records the complete selection. Keep it aligned with wrapper changes as documented in `frontend-authoring.md`. The runner preserves the topic status filter, removes the Playwright module variable from children and excludes the two browser-only suites and picker fixture.

#### Executable and map parity

A temporary package-local Go test overlay read the actual `a.files[a.data.FrameScriptFile].body`. Node read `readAssetSource('wswhiteboard', 'stream.js')`. The two raw fragments also concatenate byte for byte to the file at `c849aa92d7`.

| Executable | Bytes | SHA-256 before | SHA-256 after |
| --- | ---: | --- | --- |
| Assembled stream | 233354 | `217e4befbc3ba6176a6a9374731a3181cd3ff72dcea427c192d70582e6fe22e9` | `217e4befbc3ba6176a6a9374731a3181cd3ff72dcea427c192d70582e6fe22e9` |
| Served frame | 3284422 | `bb8b46e92b52c59b4c3b99760e7b7437fb73b2d88e52af6f00fbebbd06b5db05` | `bb8b46e92b52c59b4c3b99760e7b7437fb73b2d88e52af6f00fbebbd06b5db05` |

Frame ranges 12 and 13 cover UTF-16 offsets [303901, 344281) and [344281, 363799), lines 7667–8407 and 8408–8748. Both slices matched their sources. MapID changed from `e651da52c0d3e4263ed0cf53` to `5862348c2927e4ca6281fe96` and the map resource from `dashboard-b94f031f2b7c40f099af69b2.js` to `dashboard-e54797b655564eee82b2ba62.js`. Rejoining the adjacent ranges and their line deltas and omitting MapID yielded the same SHA-256 on both sides, `e651da52c0d3e4263ed0cf530328026419c59db190c2bc4f946408199513796d`. T0 holds because the ordered fragments reassemble without separators and the dashboard derives its own map for each build (`wswhiteboard/render_assets.go:45–54,276–286`, `wsdashboard/frame_assets.go:133–171`). No shared store or protocol changed.

#### Verification

- Node v25.9.0 reproduced the two original failures (16 passed, two failed). `node frontend/build.mjs --install` built 82 bundles with one pre-existing size warning per build for `remote-chat.mjs`. `python3 scripts/generate-package-assets.py` passed without a tracked delta.
- `npm run --prefix frontend verify` passed typechecking, 4,270 existing tests, 2,211 Node checks and the Go contracts with Playwright configured. With the module and NODE_PATH unset, `npm run --prefix frontend test:node` produced the same Node result. Only the three optional Chromium cases skipped in each run. A temporary missing `SH_SWAP_MS_ABSENT` marker made verify exit 1 with the expected diagnostic. The original file was restored byte for byte.
- The exact five browser-tagged Go checks in the plan passed with zero skips after restoration. `go test -count=1 -timeout 20m -v ./internal/wswhiteboard ./internal/wsdashboard ./internal/frontendcontract ./internal/wstestutil` passed (4,737 top-level passes, 31 unrelated skips), including page assembly, zero-height history rows, frame ranges and line starts, wait ratchets and browser-tag guards. No test warnings.
- Additional Playwright coverage used the local Playwright 1.65.2 and Chromium 1255 installation. Panel navigation, the mixed composer suite and standalone latest-log checks passed. The additional tagged run passed 12 of 15 wrappers and skipped none.

#### Unresolved

The lead accepted three extra Chromium fixture failures as outside this ticket. Base stream and assembly inputs from `c849aa92d7` reproduced them in this worktree. `TestBoardScrollUpdateBoundaryBrowser` lacks `trackRolling` at bootstrap (28 failures, plus 22 in the separately run bounce script). `TestBoardSnapDeck0512Browser` had the same eight failures including detached search and navigation expectations. `TestHistoryRangeStickyFocusBrowser` lacks `window.wsReadPhase`. No runtime workaround was added.

#### Review

Full review of `c849aa92d7..2184553feb` covered all 15 implementation, test and manual files. Correctness, fit, test and performance reviewers reported no Critical or Important findings. One minor test observation remains. The static manifest requires manual updates for newly wrapped suites and ticket-map glob additions. The independent audit verified the current selection, and the manual documents future maintenance.
