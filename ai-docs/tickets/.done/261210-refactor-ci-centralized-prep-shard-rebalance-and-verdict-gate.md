---
title: "GitHub Actions CI 29~31잡 중복 제거 · 샤드 재균형 · 단일 Verdict 게이트 개편"
related:
  261210-refactor-wsagent-race-timeout-and-acp-recovery-stability: prerequisite before considering any future full wsagent -race CI leg per (3261)=a
  261210-epic-test-nondeterminism-elimination: sibling reliability track
  261209-refactor-go-test-throughput-browser-and-git-split: shares ci-test-shard.sh and ws-mcp-ci.yml; second lander rebases and re-measures
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 73f5b323b650819c
sage-review-completeness-reviewed: 73f5b323b650819c
completed: 2026-12-10
---

# Redesign GitHub Actions CI: Centralize Prep Artifacts, Rebalance Shards, and Introduce Single Verdict Gate

## Background

Static workflow analysis (`develop @ 397cfaca0f`) combined with measurements from three recent full GitHub Actions CI runs (`#48451371524`, `#48437235033`, `#48418568229`) and release run `#48455800426` exposed five structural inefficiencies totaling **`221–247` runner-minutes per full run** across `29–31` jobs:

1. **24 frontend install/build invocations (26 with opt-in long legs; reported `~28` runner-minutes/run):** 23 heavy Go shards (8 Linux, 15 Windows) plus `lite` (and 2 opt-in `long` jobs) each invoke frontend install/build and verification independently without artifact sharing; `--install` installs only when its stamp is stale (.github/workflows/ws-mcp-ci.yml#L81-L104, .github/workflows/ws-mcp-ci.yml#L172-L190, agents-plugin-tool/frontend/build.mjs#L36-L50) (`ws-mcp-ci.yml:179–182, 224–227`, costing `66–88s` x 15 on Windows and `47s` x 9 on Linux).
2. **Duplicated Python asset-generator tests & double execution per shard:** every heavy shard re-runs the identical Python asset-generator unit tests once in the workflow; generation and `--check` each run once in the workflow and again in `agents-plugin-tool/scripts/ci-test-shard.sh`, which does not run the Python unit tests (.github/workflows/ws-mcp-ci.yml#L186-L196, agents-plugin-tool/scripts/ci-test-shard.sh#L37-L47).
3. **Severe reported shard imbalance (`windows-latest, rest-2` hitting 30 minutes in the cited run; current job cap is 25 minutes and script Go timeout is 20 minutes, .github/workflows/ws-mcp-ci.yml#L142, agents-plugin-tool/scripts/ci-test-shard.sh#L274-L280):** in `#48451371524`, `windows-latest, rest-2` was cancelled at `30.00m` (`Setup 64s + Frontend 66s + Go test ~1667s`) while `rest-0` took `3.37m` and `rest-1` took `5.30m`; `wsdashboard-1` took `14.40m`, `mcp-3` `13.50m`, and `ws-mcp-1` `13.23m`.
4. **Hardcoded shard-name coupling in release gate & contract tests:** `.github/workflows/ws-mcp-release.yml` (`:101–119`) and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`:297–505`) hardcode the entire shard matrix name list, turning any shard rebalance into a coupled multi-file release-gate risk.
5. **Release `windows-smoke` reportedly spends 95s rebuilding and does not gate publication:** `windows-smoke` ignores the already-built release artifact, spends `95s` rebuilding the Go binary for a `1.0s` smoke test (`0.6%` useful time out of `155s`), and there is no `publish` job: `build` publishes native assets in a step and `tauri-desktop` depends only on `build` (.github/workflows/ws-mcp-release.yml#L176-L189, .github/workflows/ws-mcp-release.yml#L191-L268, .github/workflows/ws-mcp-release.yml#L270-L274).

## Decisions

- **(3260)=a (confirmed 2026-12-10):** Preserve 100% existing OS and package test coverage (~24–26 jobs) while implementing five structural improvements together:
  1. Centralize frontend build and Python asset-generator verification into a single upstream prep job that uploads built generated assets as an artifact consumed by downstream Go test shards (24 builds -> 1 build, saving ~28 runner-minutes and ~1.5 min on every Windows critical-path shard).
  2. Remove the duplicate generator check inside `agents-plugin-tool/scripts/ci-test-shard.sh` so shard runners test Go packages against the prepared artifact without redundant Python/frontend reruns.
  3. Rebalance Go test shards using measured per-package/per-shard durations to eliminate the `windows-latest, rest-2` 30-minute timeout skew (`rest-0`/`rest-1`/`rest-2` and Windows heavy shards balanced cleanly under timeout).
  4. Introduce a single aggregate **CI verdict job** in `.github/workflows/ws-mcp-ci.yml` and decouple `.github/workflows/ws-mcp-release.yml` and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` from hardcoded per-shard job-name lists.
  5. Update Release `windows-smoke` in `.github/workflows/ws-mcp-release.yml` to verify the actual built release artifact from `build` (instead of rebuilding Go for 95s) and wire `windows-smoke` into `publish`'s `needs:` gate.
  - Rejected: tiered PR Windows reduction (Option B, ~19 PR jobs — risks late detection of Windows-only regressions on non-core packages until release gate); minimal patch without shard rebalancing or single verdict job (Option C — leaves `rest-2` 30m timeouts and hardcoded release-predicate coupling intact).
- **(3261)=a (confirmed 2026-12-10):** Focus this redesign strictly on preserving existing coverage, eliminating duplication, and improving speed/reliability; defer adding new Playwright browser (`WS_PLAYWRIGHT_MODULE`) or full-package `-race` CI jobs until after `261210-refactor-wsagent-race-timeout-and-acp-recovery-stability` lands.
  - Rejected: adding Playwright and/or full `-race` jobs inside this redesign (would confound CI cost/stability baselines before `wsagent -race` fits under Go's default timeout).
- **(3289)=ok (confirmed 2026-12-10):** Single atomic Phase 1 refactor (`T0 transparent`, updating `ws-mcp-ci.yml`, `ws-mcp-release.yml`, `ci-test-shard.sh`, and `ci_contract_test.go` together) targeting `<= 26` jobs with zero coverage loss.
- **(3290)=ok (confirmed 2026-12-10):** Ticket placement at `ai-docs/tickets/todo/261210-refactor-ci-centralized-prep-shard-rebalance-and-verdict-gate.md` (`related: 261210-refactor-wsagent-race-timeout-and-acp-recovery-stability`, `261210-epic-test-nondeterminism-elimination`).
- **(3291) (auto-confirmed 2026-12-10, announced):** Publication gate shape: move the `Publish GitHub release assets` step out of `build` into a new `publish` job with `needs: [build, windows-smoke]` that downloads the `ws-mcp-assets` artifact and keeps the step's existing tag/route `if:` condition (exporting the needed `route` outputs from `build`), and add `windows-smoke` to `tauri-desktop`'s `needs:` so the Electron publisher is gated too.
  - Citation: (3260) item 5 requires `windows-smoke` to gate publication; `windows-smoke` consumes `build`'s artifact, so `build` cannot wait on it and publication must move into downstream jobs; both current publishers (the `build` step and `tauri-desktop`) publish release assets (.github/workflows/ws-mcp-release.yml#L176-L189, .github/workflows/ws-mcp-release.yml#L270-L274).
- **(3292) (auto-confirmed 2026-12-10, announced):** Frontend build/typecheck and Python asset-generator tests/generation/`--check` run once, in the single Linux prep job; Windows Go shards and release `windows-smoke` consume the prepared/built artifacts and no longer run a Windows frontend or Python generator leg. The "OS leg" preservation in `## Constraints` applies to Go package test legs.
  - Citation: (3260) item 1 specifies "a single upstream prep job" and "24 builds -> 1 build"; keeping a per-OS frontend leg would reverse that confirmed decision.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — contract test determinism and verification discipline.
  - `ai-docs/manuals/ws-mcp.md` — release workflow and packaging invariants.
  - `ai-docs/manuals/release-compatibility.md` — `T0 transparent`; do not weaken release asset assembly, signing, or checksum verification steps.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep repo-local workflow assumptions out of shipped plugin surfaces.
- **Zero coverage loss:** Every Go package (on each OS it runs on today), Python generator/asset check, and frontend build/typecheck currently exercised by `ws-mcp-ci.yml` and `ws-mcp-release.yml` must still execute on every full run — only duplicated execution and unnecessary rebuilds are removed; frontend and Python generator checks run once on Linux per (3292).
- **Aggregate verdict semantics:** The CI verdict job must fail if ANY required upstream job fails, is cancelled, or is unexpectedly skipped (`if: always()` with explicit result checks across all required `needs:` jobs, never passing silently on cancelled/skipped dependencies).
- **Partial runs never authorize release:** A `workflow_dispatch` with `windows_shard` other than `all` yields a one-entry matrix whose `needs.<job>.result` is still `success`; the verdict job must additionally prove full matrix selection (e.g., `test-matrix` exports a `full` output the verdict requires), so a partial debug run fails the verdict and therefore the release gate, preserving the behaviour kept by 09dc6a7b7c.
- **Standalone shard refresh stays on by default:** `ci-test-shard.sh`'s generator refresh exists for reused synced checkouts with stale gitignored assets and the macOS ship pre-flight (2760d16910); keep it the default for standalone runs and let CI skip it through an explicit env flag set only by workflow shards that consumed the prep artifact.
- **No silent skip-driven coverage loss:** Go tests that `t.Skip` when `node` is absent or a generated module is missing (e.g., agents-plugin-tool/internal/wsdashboard/audit_rows_client_test.go:13-16, agents-plugin-tool/internal/wsdashboard/generated_assets_test.go:151) must keep running: shards keep `actions/setup-node` (Node 24, without npm install/build), and the prep artifact must carry every generated path the shards previously produced (frontend `assets/generated/*` and Python-generated embedded packages/manifests).
- **Priority order:** Zero coverage loss and timeout headroom are hard constraints; the `<= 26` job count from (3289) is a target. If both cannot be met, stop and report through the worker's revise path rather than trading coverage or headroom for job count.
- **Coordination with `261209-refactor-go-test-throughput-browser-and-git-split` (ready):** it also edits `ci-test-shard.sh` selectors and `ws-mcp-ci.yml` (opt-in browser tag) and changes `internal/mcp` timings; whichever lands second rebases onto the other's selector/tag changes and takes shard measurements on that base.
- **Release `windows-smoke` fidelity:** `windows-smoke` must execute the actual staged Windows release binary artifact produced by `build` (proving the exact shipped binary starts and passes smoke checks) and must gate publication (currently a step inside `build`, plus the `tauri-desktop` publisher; .github/workflows/ws-mcp-release.yml#L176-L189, .github/workflows/ws-mcp-release.yml#L270-L274).
- **No Playwright / full `-race` additions:** Keep `lite`'s existing targeted `-race` checks intact and do not add `WS_PLAYWRIGHT_MODULE` or full `wsagent -race` jobs in this ticket per `(3261)=a`.

## Prior Decisions

- 048fda2dd5 (2026-12-10, commit): "Owner decision (3010)=a approved the runner switch after consecutive macOS arm64 capacity cancellations." — bearing: constrains
- ba3073cb88 (2026-12-01, commit): "Lower the shard timeout from 30 minutes to 20 minutes so GitHub Actions' 25-minute job cap leaves room for Go timeout diagnostics." — bearing: constrains
- 09dc6a7b7c (2026-11-27, commit): "skipped desktop-changes/desktop/long-* on single-shard debug runs so ws-mcp-release.yml continues rejecting partial runs." — bearing: constrains
- 23adb364b8 (2026-11-30, commit): "Honor PYTHON_BIN and prefer python3 with python fallback, matching the CI workflow's available interpreter convention." — bearing: constrains
- 2760d16910 (2026-11-30, commit): "Refresh at the shard entry point rather than changing canonical manifests or the version bump helper." — bearing: supports
- 32ddba94f1 (2026-11-29, commit): "Shard batching chosen over shrinking shards: structurally bounded regardless of test count; contract test exercises batch split with CI_TEST_SHARD_MAX_RUN_BYTES=20." — bearing: constrains
- edbdfa7c1d (2026-11-25, commit): "future package auto-assignment, verify mode, and ws-mcp-ci.yml matrix entries. Compatible with ws-mcp-release.yml CI gate. T0." — bearing: supports
- d9982cd383 (2026-09-30, commit): "go test does not track inputs such as git subprocesses, so a cached pass is weak evidence for the release gate." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | .github/workflows/ws-mcp-ci.yml, .github/workflows/ws-mcp-release.yml, agents-plugin-tool/scripts/ci-test-shard.sh, agents-plugin-tool/internal/wsrsrc/ci_contract_test.go, ai-docs/manuals/ws-mcp.md, ai-docs/ship/ws.md |
| scope.surface | cross-module | CI shard selection, release publication and wsrsrc workflow contracts change together |
| scope.new_public_symbol | no | No exported Go symbol planned |
| scope.new_type_contract | no | No Go type or signature change planned |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrsrc/ci_contract_test.go |
| complexity.reuse_points | confirmed | Read full_matrix, select_pkg_list, rest_pinned_bucket, verify_shards, release predicate and ws-mcp-assets upload |
| complexity.side_effect_risk | high | Publication ordering and generated inputs consumed across OS jobs change |
| risk.correctness | high | A partial debug run or skipped required leg must never authorize release |
| risk.fit | moderate | Must retain standalone shard regeneration, bounded argv batches and optional desktop/long semantics |
| risk.test | high | Contract fixtures need revision and historical durations lack tracked raw measurement evidence |
| risk.security_or_contract | high | Verdict controls publication of signed/checksummed release artifacts |

## Phases

### Phase 1: Centralize Prep Artifact, Rebalance Shards, Add Verdict Job, and Gate Release `windows-smoke`

1. **Centralized prep job (`ws-mcp-ci.yml` & `ci-test-shard.sh`):**
   - Introduce a single upstream prep job in `.github/workflows/ws-mcp-ci.yml` that builds frontend assets (`node frontend/build.mjs --install`), runs Python asset-generator generation + verification tests once, and uploads the generated assets/manifests as an artifact.
   - Update downstream Go test shards (`lite`, heavy Linux/Windows shards, `long`) to download the prepared artifact instead of reinstalling Node/npm and rerunning Python generator checks 24 times.
   - Remove the redundant generator/asset execution from CI shard runs of `agents-plugin-tool/scripts/ci-test-shard.sh` via an explicit skip env flag set by the workflow; standalone invocation keeps refreshing by default (see `## Constraints`, 2760d16910).
   - Keep `actions/setup-node` (Node 24) in shards that run Node-client Go tests; drop only the npm install/frontend build.
   - Update the `workflow_dispatch` `windows_shard` `options:` list (.github/workflows/ws-mcp-ci.yml#L44-L62) to the new shard names.
2. **Measured shard rebalancing:**
   - Inspect current shard package assignment in `ci-test-shard.sh` and `ws-mcp-ci.yml` against measured Windows/Linux timings (`rest-2` 30m timeout vs `rest-0` 3.37m / `rest-1` 5.30m; `wsdashboard-1` 14.40m; `mcp-3` 13.50m; `ws-mcp-1` 13.23m) and rebalance package groups so no shard approaches the current 20-minute script Go timeout or 25-minute job cap (.github/workflows/ws-mcp-ci.yml#L142, agents-plugin-tool/scripts/ci-test-shard.sh#L274-L280; keep both limits per ba3073cb88) while total full-run job count lands around `24–26` jobs with 100% package/OS coverage preserved.
   - Take per-package and per-test timings from current `go test` output on the rebased branch rather than only the historical run figures. If one package dominates a bucket (e.g., `rest_pinned_bucket` bucket 2), split it at test level with a `run_pkg_shard`-style selector plus a matching `verify_shards` spec instead of only moving packages between buckets.
   - Count jobs including the new prep and verdict jobs; per the `## Constraints` priority order, coverage and timeout headroom win over the job-count target.
3. **Single CI verdict job & decoupled release/contract gates:**
   - Add an aggregate verdict job (e.g., `ci-verdict`) to `.github/workflows/ws-mcp-ci.yml` with `if: always()` that strictly verifies every required upstream job succeeded (failing on `failure`, `cancelled`, or unexpected `skipped`) and that the run selected the full matrix (a partial `windows_shard` dispatch fails the verdict).
   - Update `.github/workflows/ws-mcp-release.yml` to check the single CI verdict job instead of a hardcoded list of per-shard job names.
   - Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` to validate the new structural invariants (100% package coverage across shards, prep artifact wiring, strict verdict job checking all required jobs, release verdict gate, and `windows-smoke` gating both `publish` and `tauri-desktop` per (3291)) without brittle hardcoded shard-name duplication.
   - Contract tests include a partial-dispatch case that must fail both the verdict and the release gate, and a check that CI shards set the generator-skip flag while the script default still refreshes.
4. **Release `windows-smoke` artifact verification & `publish` gate:**
   - Update `windows-smoke` in `.github/workflows/ws-mcp-release.yml` to download and smoke-test the built Windows binary artifact from `build` rather than rebuilding Go from source.
   - Gate publication on `windows-smoke` per (3291): extract the `Publish GitHub release assets` step from `build` into a new `publish` job (`needs: [build, windows-smoke]`, downloads `ws-mcp-assets`, same tag/route `if:`), and add `windows-smoke` to `tauri-desktop`'s `needs:`, so a failed Windows smoke test blocks every release publication path (.github/workflows/ws-mcp-release.yml#L176-L191, .github/workflows/ws-mcp-release.yml#L270-L274).
5. **Docs in the same change:** Update `ai-docs/manuals/ws-mcp.md` (release gate description around L2701-L2744: "requires the full matrix ...", job names, and `windows-smoke` building natively) and `ai-docs/ship/ws.md:108` (build/publish and `windows-smoke`) to describe the verdict-job gate, the `publish` job, and artifact-based `windows-smoke`.
6. **Verification (`w5090` + workflow checks):**
   - Validate YAML syntax and workflow structure (`python3` / `yaml.safe_load` on `.github/workflows/ws-mcp-ci.yml` and `.github/workflows/ws-mcp-release.yml`, `bash -n agents-plugin-tool/scripts/ci-test-shard.sh`).
   - Run `go vet ./internal/wsrsrc` (Linux and `GOOS=windows`) and `go test -race -count=1 ./internal/wsrsrc` on `w5090` — all CI/release contract tests PASS.
   - Verify package-coverage accounting proves zero packages dropped across all Linux and Windows shards before and after rebalancing.
   - Verify the prep artifact's file list matches prep's generated output, and compare `go test -v` skip counts before and after on at least one Linux and one Windows shard (e.g., via a `workflow_dispatch` run on the branch) to prove no new skips.

### Result (58953a0f0) - 2026-12-10

Landed on `impl/develop/sedan-diner-claim` (`fd4dac40b..58953a0f0`):

- **Prep artifact:** `ws-mcp-ci.yml` gains a Linux `prep` job (frontend build + `npm run --prefix frontend verify`, generator + `--check` + `test_generate_package_assets.py`) uploading `ws-mcp-ci-generated-assets` (both generated trees, hidden files included). `test`, `lite`, and both long jobs need `prep`, download the artifact, keep setup-node 24 without npm, and set `CI_TEST_SHARD_PREPARED_ASSETS=1`; `ci-test-shard.sh` skips its refresh only under that flag (fails if prepared assets are missing) and standalone runs still regenerate and check.
- **Rebalance (18 shards, 26 jobs incl. prep + verdict):** Ubuntu `mcp+wsagent+rest` (new joined selector), `ws-mcp`, `wsdashboard` 2-way; Windows `mcp`/`wsdashboard` 4-way, `ws-mcp`/`wsagent`/`rest` 2-way with re-pinned rest heavies. `windows_shard` options updated. Both limits kept.
- **Verdict:** `ws-mcp CI verdict` (`if: always()`, needs every job) fails on failure, cancellation, unexpected skips, or a non-full matrix (`test-matrix` output `full`); jq reads strip CR so the script is portable. The release gate checks only the verdict.
- **Release:** `windows-smoke` downloads `ws-mcp-assets`, verifies `SHA256SUMS`, and smoke-runs the built exe (no rebuild); new `publish` job (`needs: [build, windows-smoke]`, route `if:` kept); `tauri-desktop` needs `windows-smoke`.
- **Tests/docs:** `ci_contract_test.go` covers matrix/coverage, prep wiring, flag vs default refresh, verdict combinations incl. partial dispatch, release predicate, publish/smoke/feed contracts; stale contracts updated in `packaging_contract_test.go`, `desktop/scripts/release-version.test.cjs`, `scripts/test_bump_ws_version.py`. Docs: `ai-docs/manuals/ws-mcp.md`, `ai-docs/ship/ws.md`.

Verification:
- `yaml.safe_load` both workflows OK; `bash -n` OK; `go vet ./internal/wsrsrc` (linux + `GOOS=windows`) OK; `go test -race -count=1 ./internal/wsrsrc` PASS on w5090; after the CR fix `go test ./internal/wsrsrc` PASS and `TestCIVerdict|TestCIRelease` PASS under a CRLF jq shim; `test_*version.py` 24 OK (with jq + marketplace synced); desktop `release-version.test.cjs` 2/2.
- Coverage: `ci-test-shard.sh verify` 97 total / 95 default / 2 long before and after (full and lite); rest 2-way 46/45, no gaps or duplicates; joined selector lists 87 packages.
- Artifact: simulated prep list = baseline generated set (145 files incl. `wsflow/.claude-plugin/plugin.json`); live prep uploaded 1.3 MB incl. `inventory.json` and the hidden plugin manifest.
- Skips (Linux `wsdashboard 0 2 -v`, w5090): old per-shard build vs fresh tree with only the artifact + flag → identical PASS/SKIP/FAIL sets (3558/173/1; the 1 is pre-existing `TestTrackerRegistrationFrontend`).
- Live `workflow_dispatch` run 48495123756 (branch pushed temporarily, then deleted): prep 94 s; Go-step maxima Ubuntu joined 756 s, Windows `mcp-3` 648 s (all Windows ≤ 648 s, rest 358/512 s); wall ≈ 14.7 min. Windows shards consumed the artifact and passed `WS_REQUIRE_FRONTEND_BUILD=1` dashboard tests. The verdict correctly failed and itemized the failed jobs, accepting long-job skips as not requested. Failures it surfaced were the stale release-version contracts (fixed in `07a2e1c25`), the Windows CRLF jq issue (fixed in `58953a0f0`), and pre-existing `TestToolCatalogTiersAndBudget` (catalog 30025 > 30000 bytes; also fails at the base commit, out of scope).

Decisions: no test-level split for `wsauditstore` (live rest buckets 358/512 s); Windows `mcp`/`wsdashboard` stay 4-way; per-test Windows skip counts are not observable in non-verbose CI logs, so Windows skip parity rests on the identical mechanism (asset presence under `WS_REQUIRE_FRONTEND_BUILD=1`, no Go test needs frontend `node_modules` except a Playwright-gated test CI never runs) plus green Windows dashboard shards.
