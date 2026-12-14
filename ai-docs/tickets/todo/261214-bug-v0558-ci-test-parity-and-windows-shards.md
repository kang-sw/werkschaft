---
title: "v0.55.8 CI 실패 6건 보수(테스트 node_modules 의존 제거·Windows 테스트 격리·wsdashboard 샤드 분할·meshSQL 잠금)"
related:
  261213-epic-frontend-structural-perf-and-authoring-contract: prebuilt assets/generated/*.mjs bundles
---

# Fix Six v0.55.8 CI Run 1 Failures (Test Parity, Windows Isolation, Shard Budget, and meshSQL Lock)

## Background

GHA CI Run 1 (`49232274993`, `ws-mcp-ci.yml`, `long_tests=no`, `release/0.55.8` @ `ead95d303fb594998abb67995e862fa031715b5c`) failed across 8 Go test shards (`ubuntu-latest/wsdashboard-0,1`, `windows-latest/wsdashboard-2,3`, `windows-latest/mcp-4,5`, `windows-latest/wsagent-0`, `windows-latest/rest-1`).

Zero production bugs were found. All 6 underlying causes are deterministic test-only or CI-shard defects, and every target file is byte-identical between `cd2e28340075` (v0.55.8 cut) and current `develop` (`git log cd2e28340075..HEAD` has 0 commits on these files except an unrelated 7-line edit in `code_mode_catalog_test.go`), so landing the minimal fix commit on `develop` will cherry-pick cleanly onto `release/0.55.8` for CI Run 2 (the final allowed run under the 2-Run CI cap):

1. **`wsdashboard` tests require `frontend/node_modules/esbuild` absent in clean CI shards (Ubuntu + Windows):**
   - `agents-plugin-tool/internal/wsdashboard/preview_region_capture_test.go:9-26` and `agents-plugin-tool/internal/wsdashboard/capture_bundles_test.go:71-86` call `require('../../frontend/node_modules/esbuild').buildSync(...)`. GHA go-test shards download only `assets/generated/*.mjs`, throwing `MODULE_NOT_FOUND`.
   - Both bundles already exist and expose the exact required symbols: `assets/generated/preview-region-capture.mjs` (zero `import` statements; exports `captureLineageState`, `legacyLineageProjection`, `projectCaptureContext`) and `assets/generated/capture-serialization.mjs` (zero `import`/`export`; sets `window.WsCaptureSerialization`).
   - Repo-wide grep confirmed no other unguarded `node_modules`/`esbuild` references in `agents-plugin-tool/internal/**/*_test.go`.
2. **`mcp` unguarded `0o600` file-mode assertion on Windows:**
   - `agents-plugin-tool/internal/mcp/do_spill_test.go:78-80` (`TestDoSpillLargeReturnToScratch`) asserts `info.Mode().Perm() != 0o600` without `runtime.GOOS != "windows"` (Windows `os.Stat` reports `0o666`). Reproduced locally on Windows.
3. **`wsagent` `FileIOCounters` Unix site hardcoding + unclosed Windows watchers:**
   - `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go:194-237` (`TestPooledSummaryActionIODelta`) omits `wsconfig.CloseWatchers()` (leaving Windows `wsdirwatch/watch_windows.go:256:watch` active after `newWSCompactTestRunnerWith` writes config) and hardcodes Unix `"file_io_site:wsstate/replace_file_unix.go:11:atomic_replace": 2`, whereas Windows emits `"file_io_site:wsagent/replace_file_windows.go:26:atomic_replace": 1` plus `"file_io_site:wsstate/replace_file_windows.go:35:atomic_replace": 1`. Reproduced locally on Windows.
4. **`mcp` `FileIOCounters` missing `wsconfig.CloseWatchers()` on Windows:**
   - `agents-plugin-tool/internal/mcp/lead_delegation_gate_test.go:500-560` (`TestLeadDelegationEpochAtomicityBoundsAndZeroIO`) samples `wsstate.FileIOCounters()["file_io_total"]` without calling `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` first (unlike adjacent `TestLeadDelegationHotPathsAndConfigZeroIO` at `:565-566`). Several sibling `file_io_total` tests in `internal/mcp` also omit `CloseWatchers()` (`mini_assistant_test.go:316-330`, `worktree_occupancy_snapshot_test.go:87-116`, `code_mode_catalog_test.go:195-209`, `server_web_research_test.go:201-214`).
5. **Windows `wsdashboard-3` shard deadline exhaustion (`rc=124` at 840s):**
   - `windows-latest/wsdashboard-3` hit the 840s shard deadline in batch 10 (`15s` remaining after 115s discovery + 9s compile + 156s batch 1 + 272s batch 4 + 92s batch 6). Splitting Windows `./internal/wsdashboard` from 4 shards (`0..3 4`) to 6 shards (`0..5 6`) reduces per-shard test volume by ~33% with zero `verdict` job changes.
6. **Test SQLite lock race in `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord` (15s timeout on Windows CI):**
   - `meshSQL` (`agents-plugin-tool/internal/wsremote/mesh_store_test.go:478-483`) executes `DROP TRIGGER pause_discard_fault` on `s.conn` (`SetMaxOpenConns(1)`) without acquiring `s.mu`. When `MeshEngine.run()` concurrently enters `e.refresh()` -> `discardMeshOutbox` -> `s.meshWrite`, `DROP TRIGGER` can interleave inside `s.meshWrite`'s open failing SQLite transaction (`BeginTx` .. `defer tx.Rollback()`), return `nil`, and immediately be undone by `tx.Rollback()` (SQLite transactional DDL), leaving the fault trigger active for the full 15s test budget.

## Decisions

- **(01)** **Test-only and CI-shard fixes with zero production runtime changes (Compatibility tier: T0 transparent).** Preserve all runtime behavior, wire contracts, and shard verification guarantees while fixing all 6 deterministic CI Run 1 failures in one clean, cherry-pickable commit suitable for `release/0.55.8` CI Run 2.
- **(02)** **Split Windows `wsdashboard` CI shards from 4 to 6 (`0..5 6`)** across `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`, and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (reducing per-shard test load by ~33% to clear the 840s budget with margin).
  - *Rejected:* Raising `shard_budget` above 840s without splitting — masks growth and risks hitting the 18-minute step timeout.
- **(03)** **Keep `code_mode_catalog_test.go` untouched unless required for clean cherry-pick onto `release/0.55.8`** (if sibling `CloseWatchers()` cleanup touches it, verify cherry-pick cleanliness against `cd2e28340075` or keep unrelated sibling cleanups scoped so cherry-pick has zero conflict).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Compatibility tier: T0 transparent.** Zero changes to MCP schemas, `/mcp` hello, on-disk store shapes, tracker events, config manifests, or production runtime behavior.
- **Cherry-pick cleanliness against `cd2e28340075` (`release/0.55.8`):** Keep changes strictly scoped to the 6 CI Run 1 items so the landed commit(s) cherry-pick onto `release/0.55.8` with zero conflicts.
- **Clean-CI parity verification:** Verify `TestPreviewRegionCaptureClassify`, `TestPreviewRegionCaptureLineageOutcome`, and `TestCaptureClientDeliveryAndReturn` pass **without** `frontend/node_modules` accessible (matching clean GHA go-test shards).
- **Windows verification:** Before spending CI Run 2 on `release/0.55.8`, verify `TestDoSpillLargeReturnToScratch`, `TestPooledSummaryActionIODelta`, `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`, `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord` (`-count=10`), and the `wsdashboard` capture tests on Windows (or Office PC targeted Windows check).

## Phases

### Phase 1: Land All Six Deterministic CI Test and Windows Shard Fixes

1. **`wsdashboard` prebuilt asset loading (remove `frontend/node_modules/esbuild` test dependency):**
   - `agents-plugin-tool/internal/wsdashboard/preview_region_capture_test.go`: remove the `esbuild.buildSync` block from `previewRegionCaptureSource`; in `TestPreviewRegionCaptureLineageOutcome`, dynamically import `assets/generated/preview-region-capture.mjs` via `pathToFileURL(path.resolve('assets/generated/preview-region-capture.mjs')).href` (matching `companion_pack_clip_v2_convert_browser_test.go:28-30`).
   - `agents-plugin-tool/internal/wsdashboard/capture_bundles_test.go`: replace the `esbuild.buildSync` block with `var window = {};` + prebuilt `assets/generated/capture-serialization.mjs` (which assigns `window.WsCaptureSerialization`).
2. **Windows `0o600` guard (`mcp`):**
   - `agents-plugin-tool/internal/mcp/do_spill_test.go`: keep `os.Stat(path)` error check unconditionally; guard `info.Mode().Perm() != 0o600` with `runtime.GOOS != "windows"`.
3. **Windows `FileIOCounters` site + watcher isolation (`wsagent` & `mcp`):**
   - `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go`: call `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` before sampling `wsstate.FileIOCounters()`, and expect Windows `atomic_replace` sites (`wsagent/replace_file_windows.go:26:atomic_replace: 1` + `wsstate/replace_file_windows.go:35:atomic_replace: 1`) when `runtime.GOOS == "windows"` (keeping Unix `wsstate/replace_file_unix.go:11:atomic_replace: 2` on non-Windows).
   - `agents-plugin-tool/internal/mcp/lead_delegation_gate_test.go`: call `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` at the start of `TestLeadDelegationEpochAtomicityBoundsAndZeroIO` (and defensively in sibling `internal/mcp` `file_io_total` tests where config/watchers are active beforehand, keeping `cd2e28340075` cherry-pick conflict-free).
4. **Windows `wsdashboard` CI shard split (`4 -> 6`):**
   - Update `.github/workflows/ws-mcp-ci.yml` (`windows_shard.options`, `full_matrix`, comment), `agents-plugin-tool/scripts/ci-test-shard.sh` (`verify_shards`, summary string, header comment), and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`wantMatrix`) from `wsdashboard 0..3 4` to `wsdashboard 0..5 6`.
5. **Fix `meshSQL` transaction lock race (`wsremote`):**
   - `agents-plugin-tool/internal/wsremote/mesh_store_test.go`: acquire `s.mu.Lock(); defer s.mu.Unlock()` inside `meshSQL` so `CREATE TRIGGER` / `DROP TRIGGER` serialize cleanly with `s.meshWrite` transactions and cannot be undone by a concurrent `tx.Rollback()`.
6. **Verification:**
   - Run `bash agents-plugin-tool/scripts/ci-test-shard.sh verify` and `go test ./internal/wsrsrc -run TestCI` (or full `./internal/wsrsrc`).
   - Run `go vet ./internal/wsdashboard ./internal/mcp ./internal/wsagent ./internal/wsremote ./internal/wsrsrc`.
   - Run targeted tests across all affected packages (`TestPreviewRegionCapture|TestCaptureClientDeliveryAndReturn` verified without `frontend/node_modules`, `TestDoSpillLargeReturnToScratch`, `TestPooledSummaryActionIODelta`, `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`, `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord -race -count=10`), plus cross-OS `GOOS=windows go vet` check.
   - Confirm clean cherry-pickability against `cd2e28340075` (`release/0.55.8`).
