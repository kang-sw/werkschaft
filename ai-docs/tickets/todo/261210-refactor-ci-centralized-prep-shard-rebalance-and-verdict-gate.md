---
title: "GitHub Actions CI 29~31잡 중복 제거 · 샤드 재균형 · 단일 Verdict 게이트 개편"
related:
  261210-refactor-wsagent-race-timeout-and-acp-recovery-stability: prerequisite before considering any future full wsagent -race CI leg per (3261)=a
  261210-epic-test-nondeterminism-elimination: sibling reliability track
---

# Redesign GitHub Actions CI: Centralize Prep Artifacts, Rebalance Shards, and Introduce Single Verdict Gate

## Background

Static workflow analysis (`develop @ 397cfaca0f`) combined with measurements from three recent full GitHub Actions CI runs (`#48451371524`, `#48437235033`, `#48418568229`) and release run `#48455800426` exposed five structural inefficiencies totaling **`221–247` runner-minutes per full run** across `29–31` jobs:

1. **24x duplicated frontend install/build (`~28` runner-minutes/run):** 23 heavy Go shards plus `lite` (and 2 `long` jobs) each reinstall/build TypeScript frontend assets independently without artifact sharing (`ws-mcp-ci.yml:179–182, 224–227`, costing `66–88s` x 15 on Windows and `47s` x 9 on Linux).
2. **Duplicated Python asset-generator tests & double execution per shard:** every heavy shard re-runs the identical Python asset-generator tests, and both the workflow and `agents-plugin-tool/scripts/ci-test-shard.sh` (`:37–47`) run generator checks twice inside each shard.
3. **Severe shard imbalance (`windows-latest, rest-2` hitting 30-minute timeout):** in `#48451371524`, `windows-latest, rest-2` was cancelled at `30.00m` (`Setup 64s + Frontend 66s + Go test ~1667s`) while `rest-0` took `3.37m` and `rest-1` took `5.30m`; `wsdashboard-1` took `14.40m`, `mcp-3` `13.50m`, and `ws-mcp-1` `13.23m`.
4. **Hardcoded shard-name coupling in release gate & contract tests:** `.github/workflows/ws-mcp-release.yml` (`:101–119`) and `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`:297–505`) hardcode the entire shard matrix name list, turning any shard rebalance into a coupled multi-file release-gate risk.
5. **Release `windows-smoke` wastes 95s rebuilding and does not gate `publish`:** `windows-smoke` ignores the already-built release artifact, spends `95s` rebuilding the Go binary for a `1.0s` smoke test (`0.6%` useful time out of `155s`), and `publish` does not depend on `windows-smoke` completing.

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

## Open Decision Queue

Last ID: (3290)

- (3289) [open] [technical] Single Phase 1 refactor (`T0 transparent`, CI/release workflow + `ci-test-shard.sh` + `ci_contract_test.go`) targeting `<= 26` jobs with zero coverage loss
  - Single atomic Phase 1 because `ws-mcp-ci.yml`, `ws-mcp-release.yml`, `ci-test-shard.sh`, and `ci_contract_test.go` enforce one coupled CI/release contract that must update together; `T0 transparent` because no runtime binary, MCP protocol, or on-disk user data shape changes.
- (3290) [open] [announced] Ticket placement at `ai-docs/tickets/todo/261210-refactor-ci-centralized-prep-shard-rebalance-and-verdict-gate.md` (`related: 261210-refactor-wsagent-race-timeout-and-acp-recovery-stability`, `261210-epic-test-nondeterminism-elimination`)
  - Citation: Owner decisions `(3260)=a` and `(3261)=a` (2026-12-10).

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — contract test determinism and verification discipline.
  - `ai-docs/manuals/ws-mcp.md` — release workflow and packaging invariants.
  - `ai-docs/manuals/release-compatibility.md` — `T0 transparent`; do not weaken release asset assembly, signing, or checksum verification steps.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep repo-local workflow assumptions out of shipped plugin surfaces.
- **Zero coverage loss:** Every Go package, Python generator/asset check, frontend build/typecheck, and OS leg currently exercised by `ws-mcp-ci.yml` and `ws-mcp-release.yml` must still execute on every full run — only duplicated execution and unnecessary rebuilds are removed.
- **Aggregate verdict semantics:** The CI verdict job must fail if ANY required upstream job fails, is cancelled, or is unexpectedly skipped (`if: always()` with explicit result checks across all required `needs:` jobs, never passing silently on cancelled/skipped dependencies).
- **Release `windows-smoke` fidelity:** `windows-smoke` must execute the actual staged Windows release binary artifact produced by `build` (proving the exact shipped binary starts and passes smoke checks) and must gate `publish`.
- **No Playwright / full `-race` additions:** Keep `lite`'s existing targeted `-race` checks intact and do not add `WS_PLAYWRIGHT_MODULE` or full `wsagent -race` jobs in this ticket per `(3261)=a`.

## Phases

### Phase 1: Centralize Prep Artifact, Rebalance Shards, Add Verdict Job, and Gate Release `windows-smoke`

1. **Centralized prep job (`ws-mcp-ci.yml` & `ci-test-shard.sh`):**
   - Introduce a single upstream prep job in `.github/workflows/ws-mcp-ci.yml` that builds frontend assets (`node frontend/build.mjs --install`), runs Python asset-generator generation + verification tests once, and uploads the generated assets/manifests as an artifact.
   - Update downstream Go test shards (`lite`, heavy Linux/Windows shards, `long`) to download the prepared artifact instead of reinstalling Node/npm and rerunning Python generator checks 24 times.
   - Remove the redundant generator/asset execution from `agents-plugin-tool/scripts/ci-test-shard.sh` (keeping local standalone invocation safe via an explicit opt-in or clean flag if needed by local scripts).
2. **Measured shard rebalancing:**
   - Inspect current shard package assignment in `ci-test-shard.sh` and `ws-mcp-ci.yml` against measured Windows/Linux timings (`rest-2` 30m timeout vs `rest-0` 3.37m / `rest-1` 5.30m; `wsdashboard-1` 14.40m; `mcp-3` 13.50m; `ws-mcp-1` 13.23m) and rebalance package groups so no shard approaches the 30-minute timeout while total full-run job count lands around `24–26` jobs with 100% package/OS coverage preserved.
3. **Single CI verdict job & decoupled release/contract gates:**
   - Add an aggregate verdict job (e.g., `ci-verdict`) to `.github/workflows/ws-mcp-ci.yml` with `if: always()` that strictly verifies every required upstream job succeeded (failing on `failure`, `cancelled`, or unexpected `skipped`).
   - Update `.github/workflows/ws-mcp-release.yml` to check the single CI verdict job instead of a hardcoded list of per-shard job names.
   - Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` to validate the new structural invariants (100% package coverage across shards, prep artifact wiring, strict verdict job checking all required jobs, release verdict gate, and `windows-smoke` -> `publish` dependency) without brittle hardcoded shard-name duplication.
4. **Release `windows-smoke` artifact verification & `publish` gate:**
   - Update `windows-smoke` in `.github/workflows/ws-mcp-release.yml` to download and smoke-test the built Windows binary artifact from `build` rather than rebuilding Go from source.
   - Add `windows-smoke` to `publish`'s `needs:` list so a failed Windows smoke test blocks release publication.
5. **Verification (`w5090` + workflow checks):**
   - Validate YAML syntax and workflow structure (`python3` / `yaml.safe_load` on `.github/workflows/ws-mcp-ci.yml` and `.github/workflows/ws-mcp-release.yml`, `bash -n agents-plugin-tool/scripts/ci-test-shard.sh`).
   - Run `go vet ./internal/wsrsrc` (Linux and `GOOS=windows`) and `go test -race -count=1 ./internal/wsrsrc` on `w5090` — all CI/release contract tests PASS.
   - Verify package-coverage accounting proves zero packages dropped across all Linux and Windows shards before and after rebalancing.
