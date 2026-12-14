---
title: "v0.55.8 CI 실패 6건 보수(테스트 node_modules 의존 제거·Windows 테스트 격리·wsdashboard 샤드 분할·meshSQL 잠금)"
related:
  261213-epic-frontend-structural-perf-and-authoring-contract: prebuilt assets/generated/*.mjs bundles
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ab645604cfef685c
sage-review-completeness-reviewed: ab645604cfef685c
completed: 2026-12-14
---

# Fix Six v0.55.8 CI Run 1 Failures (Test Parity, Windows Isolation, Shard Budget, and meshSQL Lock)

## Background

GHA CI Run 1 (`49232274993`, `ws-mcp-ci.yml`, `long_tests=no`, `release/0.55.8` @ `ead95d303fb594998abb67995e862fa031715b5c`) failed across 8 Go test shards (`ubuntu-latest/wsdashboard-0,1`, `windows-latest/wsdashboard-2,3`, `windows-latest/mcp-4,5`, `windows-latest/wsagent-0`, `windows-latest/rest-1`).

Zero production bugs were found. All 6 underlying causes are deterministic test-only or CI-shard defects, and every target file is byte-identical between `cd2e28340075` (v0.55.8 cut) and current `develop` (`git log cd2e28340075..HEAD` has 0 commits on these files except an unrelated 7-line edit in `code_mode_catalog_test.go`), so landing the minimal fix commit on `develop` will cherry-pick cleanly onto `release/0.55.8` for CI Run 2 (the final allowed run under the 2-Run CI cap):

1. **`wsdashboard` tests require `frontend/node_modules/esbuild` absent in clean CI shards (Ubuntu + Windows):**
   - `agents-plugin-tool/internal/wsdashboard/preview_region_capture_test.go:9-26` and `agents-plugin-tool/internal/wsdashboard/capture_bundles_test.go:71-86` call `require('../../frontend/node_modules/esbuild').buildSync(...)`. GHA go-test shards download only `assets/generated/*.mjs`, throwing `MODULE_NOT_FOUND`.
   - Both bundles already exist under `agents-plugin-tool/internal/wsdashboard/assets/generated/` and expose the exact required symbols: `assets/generated/preview-region-capture.mjs` (zero `import` statements; single `export {` at `preview-region-capture.mjs#L2136`; exports `captureLineageState`, `legacyLineageProjection`, `projectCaptureContext`) and `assets/generated/capture-serialization.mjs` (zero `import`/`export`; sets `window.WsCaptureSerialization`).
   - Repo-wide grep confirmed no other unguarded `node_modules`/`esbuild` references in `agents-plugin-tool/internal/**/*_test.go`.
2. **`mcp` unguarded `0o600` file-mode assertion on Windows:**
   - `agents-plugin-tool/internal/mcp/do_spill_test.go:78-80` (`TestDoSpillLargeReturnToScratch`) asserts `info.Mode().Perm() != 0o600` without `runtime.GOOS != "windows"` (Windows `os.Stat` reports `0o666`). Reproduced locally on Windows.
3. **`wsagent` `FileIOCounters` Unix site hardcoding + unclosed Windows watchers:**
   - `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go:194-237` (`TestPooledSummaryActionIODelta`) omits `wsconfig.CloseWatchers()` (leaving Windows `wsdirwatch/watch_windows.go:256:watch` active after `newWSCompactTestRunnerWith` writes config) and hardcodes Unix `"file_io_site:wsstate/replace_file_unix.go:11:atomic_replace": 2`, whereas Windows emits `"file_io_site:wsagent/replace_file_windows.go:26:atomic_replace": 1` plus `"file_io_site:wsstate/replace_file_windows.go:35:atomic_replace": 1`. Reproduced locally on Windows.
4. **`mcp` `FileIOCounters` missing `wsconfig.CloseWatchers()` on Windows:**
   - `agents-plugin-tool/internal/mcp/lead_delegation_gate_test.go:500-560` (`TestLeadDelegationEpochAtomicityBoundsAndZeroIO`) samples `wsstate.FileIOCounters()["file_io_total"]` without calling `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` first (unlike adjacent `TestLeadDelegationHotPathsAndConfigZeroIO` at `:565-566`). Several sibling `file_io_total` tests in `internal/mcp` also omit `CloseWatchers()` (`mini_assistant_test.go:316-330`, `worktree_occupancy_snapshot_test.go:87-116`, `code_mode_catalog_test.go:195-209`, `server_web_research_test.go:201-214`). These did not fail in CI Run 1 and stay untouched (3880).
5. **Windows `wsdashboard-3` shard deadline exhaustion (`rc=124` at 840s):**
   - `windows-latest/wsdashboard-3` hit the 840s shard deadline in batch 10 (`15s` remaining after 115s discovery + 9s compile + 156s batch 1 + 272s batch 4 + 92s batch 6). Splitting Windows `./internal/wsdashboard` from 4 shards (`0..3 4`) to 6 shards (`0..5 6`) reduces per-shard test volume by ~33% with zero `verdict` job changes.
6. **Test SQLite lock race in `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord` (15s timeout on Windows CI):**
   - `meshSQL` (`agents-plugin-tool/internal/wsremote/mesh_store_test.go:478-483`) executes `DROP TRIGGER pause_discard_fault` on `s.conn` (`SetMaxOpenConns(1)`) without acquiring `s.mu`. When `MeshEngine.run()` concurrently enters `e.refresh()` -> `discardMeshOutbox` -> `s.meshWrite`, `DROP TRIGGER` can interleave inside `s.meshWrite`'s open failing SQLite transaction (`BeginTx` .. `defer tx.Rollback()`), return `nil`, and immediately be undone by `tx.Rollback()` (SQLite transactional DDL), leaving the fault trigger active for the full 15s test budget.

## Decisions

- **(01)** **Test-only and CI-shard fixes with zero production runtime changes (Compatibility tier: T0 transparent).** Preserve all runtime behavior, wire contracts, and shard verification guarantees while fixing all 6 deterministic CI Run 1 failures in one clean, cherry-pickable commit suitable for `release/0.55.8` CI Run 2.
- **(02)** **Split Windows `wsdashboard` CI shards from 4 to 6 (`0..5 6`)** across `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`, and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (reducing per-shard test load by ~33% to clear the 840s budget with margin).
  - *Rejected:* Raising `shard_budget` above 840s without splitting — masks growth and risks hitting the 18-minute step timeout.
  - **(3881)** The same edit also updates the shard prose that would otherwise go stale: `ai-docs/manuals/ws-mcp.md:2838-2839` ("Windows runs `mcp` 6-way, `wsdashboard` and `wsagent` 4-way") and the `.github/workflows/ws-mcp-ci.yml:209-210` matrix comment. Citation: the prior `mcp` 4→6 split (11208a5d, see Prior Decisions) updated `ws-mcp.md` alongside the workflow, script, and contract test.
- **(03)** **Keep `code_mode_catalog_test.go` untouched unless required for clean cherry-pick onto `release/0.55.8`** (if sibling `CloseWatchers()` cleanup touches it, verify cherry-pick cleanliness against `cd2e28340075` or keep unrelated sibling cleanups scoped so cherry-pick has zero conflict).
- **(3880)** **`CloseWatchers()` isolation is added only to `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`** (the Run 1 failure). The four sibling `file_io_total` tests listed in Background (`mini_assistant_test.go`, `worktree_occupancy_snapshot_test.go`, `code_mode_catalog_test.go`, `server_web_research_test.go`) stay untouched.
  - *Rejected:* defensive sibling cleanups. None of the siblings failed in Run 1, and the strict six-item scope plus (03) keeps the cherry-pick surface for the last allowed CI run minimal. If a sibling fails in Run 2, fix it in a follow-up.
- **(3882)** **A targeted Windows run is a hard acceptance gate for Phase 1.** A `GOOS=windows go vet` cross-check alone is not sufficient. If no Windows host (w5090 / Office PC) is reachable, the worker reports the unrun Windows tests under `omitted:`, and the lead must clear that before CI Run 2 is spent. Citation: Constraints → Windows verification ("Before spending CI Run 2 ... verify ... on Windows").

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
- **Overlap with ready ticket `261212-feat-lead-hotfix-mode-and-reconciliation`:** it also edits `internal/mcp/lead_delegation_gate_test.go`. This ticket adds only two lines at the start of one test, so expect at most a trivial textual merge.

## Prior Decisions

- 11208a5d (2026-12-14, commit): "Windows mcp 840s shard_budget rationale: mcp-3 hit rc=124 on 2-vCPU Windows runners, so windows-latest mcp expands from 4 shards (mcp 0..3 4) to 6 shards (mcp 0..5 6) across full_matrix, windows_shard options, ci-test-shard.sh verify (./internal/mcp:6 / mcp/6), ci_contract_test.go, and ai-docs/manuals/ws-mcp.md." — bearing: supports
- 261214-bug-ci-test-harness-races-and-shard-diagnostics (2026-12-14, commit 11208a5de5): "ci-test-shard.sh print_failure_summary (awk, 60-line cap, --- FAIL:/FAIL\t/panic:/fatal error: with 5 context lines after panics" — bearing: supports
- 261214-feat-ci-release-force-publish-workflow-dispatch (2026-12-14, commit 06ecb129): "Zero runtime/MCP/wire/store changes (T0 CI/test/docs only)" — bearing: supports
- 083c158e (2026-12-14, commit): "merge(mcp): allow ws/do spill scratch paths in lead delegation gate" (touches lead_delegation_gate_test.go) — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdashboard, mcp, wsagent, wsremote, wsrsrc test files plus .github/workflows/ws-mcp-ci.yml and agents-plugin-tool/scripts/ci-test-shard.sh |
| scope.surface | internal | test-only and CI-shard changes, no exported symbol |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | edits existing tests (preview_region_capture_test.go, capture_bundles_test.go, do_spill_test.go, pooled_compaction_test.go, lead_delegation_gate_test.go, mesh_store_test.go, ci_contract_test.go) |
| complexity.reuse_points | confirmed | prebuilt wsdashboard/assets/generated/*.mjs; pathToFileURL import in companion_pack_clip_v2_convert_browser_test.go#L28-L30; wsconfig.CloseWatchers (wsconfig/ram_snapshot.go#L227) already used at lead_delegation_gate_test.go#L565-L566 |
| complexity.side_effect_risk | moderate | shard count change must stay consistent across workflow, ci-test-shard.sh verify and ci_contract_test.go; wsdashboard:4 verify spec at ci-test-shard.sh#L601 |
| risk.correctness | moderate | Windows-only paths (watchers, atomic_replace sites, SQLite trigger race) cannot be proven on macOS |
| risk.fit | low | each fix follows an existing in-repo pattern |
| risk.test | moderate | Windows and clean-CI behavior needs Windows or no-node_modules verification |
| risk.security_or_contract | low | T0 test-only changes, no schema or wire change |

## Phases

### Phase 1: Land All Six Deterministic CI Test and Windows Shard Fixes

This is deliberately one phase because (01) requires a single cherry-pickable commit. Items 1-5 are independent, and each has its own done check in item 6. The phase is done only when every item-6 check passes, including the Windows gate (3882). A fix that passes on macOS but fails the Windows gate blocks the phase. Report it; do not land a partial commit.

1. **`wsdashboard` prebuilt asset loading (remove `frontend/node_modules/esbuild` test dependency):**
   - `agents-plugin-tool/internal/wsdashboard/preview_region_capture_test.go`: remove the `esbuild.buildSync` block from `previewRegionCaptureSource`; in `TestPreviewRegionCaptureLineageOutcome`, dynamically import `assets/generated/preview-region-capture.mjs` via `pathToFileURL(path.resolve('assets/generated/preview-region-capture.mjs')).href` (matching `companion_pack_clip_v2_convert_browser_test.go:28-30`).
   - `agents-plugin-tool/internal/wsdashboard/capture_bundles_test.go`: replace the `esbuild.buildSync` block with `var window = {};` + prebuilt `assets/generated/capture-serialization.mjs` (which assigns `window.WsCaptureSerialization`).
2. **Windows `0o600` guard (`mcp`):**
   - `agents-plugin-tool/internal/mcp/do_spill_test.go`: keep `os.Stat(path)` error check unconditionally; guard `info.Mode().Perm() != 0o600` with `runtime.GOOS != "windows"`.
3. **Windows `FileIOCounters` site + watcher isolation (`wsagent` & `mcp`):**
   - `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go`: call `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` before sampling `wsstate.FileIOCounters()`, and expect Windows `atomic_replace` sites (`wsagent/replace_file_windows.go:26:atomic_replace: 1` + `wsstate/replace_file_windows.go:35:atomic_replace: 1`) when `runtime.GOOS == "windows"`. Every other GOOS keeps the existing Unix `wsstate/replace_file_unix.go:11:atomic_replace: 2` expectation (single `if runtime.GOOS == "windows"` branch on the expected map; exact `reflect.DeepEqual` stays). Both Windows sites count every retry attempt, so a briefly held file could inflate counts. Check Windows stability with `-count=5` (item 6).
   - `agents-plugin-tool/internal/mcp/lead_delegation_gate_test.go`: call `wsconfig.CloseWatchers()` + `t.Cleanup(wsconfig.CloseWatchers)` at the start of `TestLeadDelegationEpochAtomicityBoundsAndZeroIO` (matching `:565-566`). Leave the sibling `file_io_total` tests untouched (3880).
4. **Windows `wsdashboard` CI shard split (`4 -> 6`):**
   - Update `.github/workflows/ws-mcp-ci.yml` (`windows_shard.options`, `full_matrix`, comment), `agents-plugin-tool/scripts/ci-test-shard.sh` (`verify_shards`, summary string, header comment), and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`wantMatrix`) from `wsdashboard 0..3 4` to `wsdashboard 0..5 6`. In `verify_shards`, the spec `"./internal/wsdashboard:4"` at `ci-test-shard.sh#L601` becomes `:6` and the summary string `wsdashboard/2+4` becomes `wsdashboard/2+6`. Also update the workflow matrix comment at `ws-mcp-ci.yml:209-210` and `ai-docs/manuals/ws-mcp.md:2838-2839` to say Windows runs `wsdashboard` 6-way and `wsagent` 4-way (3881).
5. **Fix `meshSQL` transaction lock race (`wsremote`):**
   - `agents-plugin-tool/internal/wsremote/mesh_store_test.go`: acquire `s.mu.Lock(); defer s.mu.Unlock()` inside `meshSQL` so `CREATE TRIGGER` / `DROP TRIGGER` serialize cleanly with `s.meshWrite` transactions and cannot be undone by a concurrent `tx.Rollback()`.
6. **Verification:**
   - Run `bash agents-plugin-tool/scripts/ci-test-shard.sh verify` and expect its `OK:` line to report `wsdashboard/2+6` with zero gaps and zero duplicates. Then run `go test ./internal/wsrsrc -run TestCI` (or full `./internal/wsrsrc`) and expect a pass against the 6-shard Windows `wantMatrix`.
   - Run `go vet ./internal/wsdashboard ./internal/mcp ./internal/wsagent ./internal/wsremote ./internal/wsrsrc`.
   - Run targeted tests across all affected packages (`TestPreviewRegionCapture|TestCaptureClientDeliveryAndReturn` verified without `frontend/node_modules`, `TestDoSpillLargeReturnToScratch`, `TestPooledSummaryActionIODelta`, `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`, `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord -race -count=10`), plus cross-OS `GOOS=windows go vet` check.
   - **Windows gate (3882):** on a Windows host, run `TestDoSpillLargeReturnToScratch`, `TestPooledSummaryActionIODelta` (`-count=5`), `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`, `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord` (`-race -count=10`), and the `wsdashboard` capture tests (`-tags browser -run 'TestPreviewRegionCapture|TestCaptureClientDeliveryAndReturn'`).
   - Confirm clean cherry-pickability against `cd2e28340075` (`release/0.55.8`). For example, use a `git merge-tree`-based dry run of the landed commit onto `origin/release/0.55.8`, with no scratch checkout.

### Result (74f112d76e) - 2026-12-14

All six items are in one commit, `74f112d76e` (10 files, +52/-34, test/CI/docs only, T0):

- wsdashboard capture tests load only the prebuilt `assets/generated/preview-region-capture.mjs` (dynamic `import()` via `pathToFileURL`) and `assets/generated/capture-serialization.mjs` (an IIFE, so its locals do not clobber `dashboard.js` globals). The CI prep job uploads the whole generated dir to every go-test shard.
- `do_spill_test.go`: the `os.Stat` check stays unconditional, and the `0o600` assertion is skipped on Windows.
- `pooled_compaction_test.go`: added `CloseWatchers` and Windows `atomic_replace` sites (`wsagent/replace_file_windows.go:26` and `wsstate/replace_file_windows.go:35`, 1 each). Unix keeps `wsstate/replace_file_unix.go:11` at 2. `lead_delegation_gate_test.go`: added `CloseWatchers` to `TestLeadDelegationEpochAtomicityBoundsAndZeroIO` only (3880).
- Windows wsdashboard shards go from 4 to 6 in `ws-mcp-ci.yml`, `ci-test-shard.sh`, `ci_contract_test.go` and `ws-mcp.md` (3881).
- `meshSQL` takes `s.mu`. No `meshSQL` caller holds `s.mu`; all 25 call sites were checked.

Verification on macOS: `ci-test-shard.sh verify` OK (`mcp/6, wsdashboard/2+6, ws-mcp/2, wsagent/4`, no gaps or dups). `go test ./internal/wsrsrc -run TestCI` passed. Host and `GOOS=windows` `go vet` (including `-tags browser`) were clean. The wsdashboard capture tests passed with `frontend/node_modules` present and with it removed. The targeted mcp tests passed, `TestPooledSummaryActionIODelta -count=5` passed, and `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord -race -count=10` passed. The cherry-pick dry run (`git merge-tree --merge-base=74f112d76e^ origin/release/0.55.8 74f112d76e`) had no conflicts. `code-review-lite` found no Critical or Important issues. One Minor issue remains: Windows retry loops could inflate the exact `atomic_replace` counts.

**Pending (Decision 3882 Windows gate, lead-run on Office PC):** `TestDoSpillLargeReturnToScratch`, `TestPooledSummaryActionIODelta -count=5`, `TestLeadDelegationEpochAtomicityBoundsAndZeroIO`, `TestMeshEnginePauseCheckpointFailureRetriesDurableRecord -race -count=10`, and `-tags browser -run 'TestPreviewRegionCapture|TestCaptureClientDeliveryAndReturn'` in `./internal/wsdashboard`. The ticket stays in `ready/` until this gate passes.

#### Edition (c44aa65da0) - 2026-12-14

The first Office PC Windows gate failed 1/5 on `TestPooledSummaryActionIODelta`. The failure was `pooled_compaction_test.go:202: timed out waiting for initial send` in fixture setup, before the test's own code ran. The follow-up repair `c44aa65da0fe2ed191d29f48df54d2caf5f0bc12` touches two test files only:

- The `pooledTestRunnerWith` setup waits ("initial send" and "initial idle") now use CI-aware `wstestutil.Wait` (5s, or 15s when CI is set) instead of the raw 5s Sleep poll, and report the last observed state on failure.
- `TestPooledSummaryActionIODelta` now registers `t.Cleanup(wsconfig.CloseWatchers)` in the `configure` hook. LIFO teardown is therefore `runner.Close` -> `CloseWatchers` -> TempDir removal. Before, `CloseWatchers` ran before `runner.Close`, so the live runner could re-arm config watchers.
- The ~18s host stall seen in the failing run was not root-caused. It did not recur in either rerun below.

Cherry-pick set for `release/0.55.8`, in order: `74f112d76e`, then `c44aa65da0`. The sequential `git merge-tree` dry run onto `origin/release/0.55.8` (`ead95d303f`) is clean. `code-review-lite` on `c44aa65da0` found 0 Critical issues. Its one Important finding was that the budget does not change off-CI; it is dispositioned by the off-CI rerun below.

Native Windows gate (Decision 3882) on Office PC, all passing:

1. `go test ./internal/mcp -run 'TestDoSpillLargeReturnToScratch|TestLeadDelegationEpochAtomicityBoundsAndZeroIO' -count=1 -v` (`577bbcb519`): PASS 2/2.
2. `go test ./internal/wsremote -run TestMeshEnginePauseCheckpointFailureRetriesDurableRecord -count=10 -v` (`577bbcb519`): PASS 10/10. This ran without `-race` because the host has no cgo; macOS `-race -count=10` passed.
3. `go test -tags browser ./internal/wsdashboard -run 'TestPreviewRegionCapture|TestCaptureClientDeliveryAndReturn' -count=1 -v` (`577bbcb519`, after `node frontend/build.mjs --install`): PASS 3/3.
4. `CI=1 go test ./internal/wsagent -run TestPooledSummaryActionIODelta -count=10 -v` (`c44aa65da0`): PASS 10/10, 1.53s to 2.23s per run.
5. `go test ./internal/wsagent -run TestPooledSummaryActionIODelta -count=10 -v` (`c44aa65da0`, off-CI 5s budget): PASS 10/10, 1.54s to 1.65s per run.
