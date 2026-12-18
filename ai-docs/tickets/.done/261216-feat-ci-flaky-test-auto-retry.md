---
title: "실패 테스트 자동 5회 재시도(1회 성공 시 통과) CI·테스트 러너 도입"
related:
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: sibling test reliability epic
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: coordinates ci-test-shard.sh, ws-mcp-ci.yml, and ci_contract_test.go edits
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 45ce4f41a9bfb080
sage-review-completeness-reviewed: 45ce4f41a9bfb080
completed: 2026-12-16
---

# Automatic 5x Retry-on-Failure for CI and Shard Test Runners

## Background

The `v0.55.9` release report described six consecutive `ws-mcp-ci.yml` failures involving suspected timing or budget flakes on Ubuntu and Windows. Recovery on retry alone cannot rule out a production defect. Every current runner (`agents-plugin-tool/scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`, and auxiliary Node/Desktop/Smoke steps) invokes each selected test command without an automatic retry layer and propagates its failure into the CI verdict (agents-plugin-tool/scripts/ci-test-shard.sh#L745-L758, #L837-L869; .github/workflows/ws-mcp-ci.yml#L267-L278, #L368-L384).

Per Owner directive (`2026-12-16 07:03 KST`), failing tests must automatically retry up to 5 times and treat any test that passes on at least one attempt as a pass ("한 번이라도 성공하면 성공 취급") so isolated flakes stop failing CI and shard runs.

## Decisions

- **Automatic up-to-5 retries with pass-on-any-success semantics (Owner directive 2026-12-16 07:03 KST):** When a test fails, automatically retry it up to 5 times; as soon as any attempt passes, mark it passed and stop retrying that test.
- **Compatibility tier (`T0` / non-cross-version):** Changes are limited to CI workflows, test runner scripts, runner unit/contract tests, `ai-docs/manuals/testing.md` and the corresponding dispatch command in `ai-docs/ship/ws.md`. No MCP tool, `/mcp` hello, shared store, tracker event, or shipped production runtime binary surface is modified.
- **(4577)=ok [technical] — Retry count semantics, env override, and shared deadline cap:** 1 initial run + up to 5 retries (`WS_TEST_MAX_RETRIES=5` default in `ci-test-shard.sh` and CI steps; `0` disables retries for local flake debugging), strictly bounded by the existing shared shard/job deadline (the shared deadline always wins over remaining retry count so retries never breach the 25-minute Go CI job limit, the 840s/1320s shard watchdog, or the 30-minute per-CI-run wall-clock budget). *Rejected:* 5 total attempts (4 retries) or unbounded per-test retries.
- **(4578)=ok [technical] — Go selective top-level retry granularity and non-retryable guards:** Selective top-level failed/unfinished test retry inside `ci-test-shard.sh` (reusing the compiled test binary via `go tool test2json -p <pkg>` with preserved binary exit status in batched mode, and `go test -run '^(...)$'` in whole-package mode), while failing fast without retry on compilation/build errors, never clearing `DATA RACE` failures on retry, and requiring an explicit `PASS` event (never `SKIP` or `[no tests to run]`) to count as recovered. *Rejected:* re-running whole shards blindly or allowing compile/race/skip outputs to pass on retry.
- **(4579)=ok [technical] — Non-Go CI test step coverage without nested retry multiplication:** Add a lightweight cross-platform command-level retry wrapper (up to `WS_TEST_MAX_RETRIES=5` retries, pass on first green, deadline-aware) for non-shard CI test steps (`ws-mcp-ci.yml` prep `npm verify`/Python, lite targeted Go `-race` & Python tests, desktop `npm test`/Python/`cargo test`; `pages.yml` `node --test`; `werkschaft-tauri-build.yml` `npm test` & `desktop/scripts/smoke-electron.cjs`; `ws-mcp-release.yml` & `ws-canary.yml` native Windows smoke), without adding nested retries inside Go-wrapped Node suites. *Rejected:* Go-only retries in `ci-test-shard.sh` or nested Go x Node retries.
- **(4580)=ok [technical] — Flake observability, always-uploaded retry logs, and CI coverage of `test_ci_test_shard.py`:** Always print a concise recovered-flake summary (package/step, test name, attempt count, elapsed duration) and upload retry/shard summary artifacts even when a run recovers to `PASS`, and wire `agents-plugin-tool/scripts/test_ci_test_shard.py` into `ws-mcp-ci.yml` lite. *Rejected:* silent retries with failure-only artifact upload and unexecuted runner unit tests in CI.

- **(4590) [announced] Apply the earliest deadline to retries.** Under (4577) and (4579), all covered CI test retries share the remaining 30-minute run budget, including Desktop steps. The 40-minute desktop job and 50-minute Tauri build job retain their existing outer timeouts. Neither extends the retry window. A shorter step, job or shard deadline wins. The release procedure also counts targeted preflight and push toward its cycle (`ai-docs/ship/ws.md` § Pre-Final-Gate CI). Local review keeps its separate shard budget. *Rejected:* restarting the clock per command or exempting Desktop retries.
- **(4591) [announced] Keep unattributed Go shard failures red.** Under (4578), a failing package with no identifiable failed or unfinished top-level test (for example, a failing `TestMain` after all tests passed) has no selective retry target. Preserve that failure even if another package recovers. *Rejected:* replaying the package or accepting an unrelated PASS.

- **(4594) [technical] Propagate an absolute deadline.** Release preflight and push consume part of (4590) before dispatch. Pass the cycle deadline through manual dispatch and reusable workflow inputs. For other triggers derive one deadline from the originating run start. *Rejected:* a fresh budget at dispatch, job start or entry to a reusable workflow, which loses elapsed time.
- **(4595) [technical] Account for interrupted Go selections.** After an interruption, include selected tests that never started among the unfinished tests under (4578). Require evidence of full selection coverage before recovery. *Rejected:* relying only on observed RUN events, which misses tests after an early panic.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Shell portability:** `agents-plugin-tool/scripts/ci-test-shard.sh` and any shared shell retry helper must remain strictly compatible with macOS `/bin/bash` 3.2 (no associative arrays `declare -A`, no `mapfile`/`readarray`, no `${v,,}`, no `wait -n`), Ubuntu Bash, and Windows Git Bash.
- **Wall-clock budget parity:** Preserve existing GHA job limits (`ws-mcp-ci.yml`: 15m `prep`, 25m `test`/`lite`/`long-*`, 18m matrix `test` step, 40m `desktop`, plus the 50m build job in `werkschaft-tauri-build.yml`) and keep CI budgets distinct from local review's 2,400s `ci-test-shard.sh` budget (`ai-docs/manuals/testing.md`).
- **Contract lockstep:** Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `agents-plugin-tool/scripts/test_ci_test_shard.py`, and `ai-docs/manuals/testing.md` in lockstep with workflow and script changes; preserve `-race`, build tags, working directory, and `-count=1` on every Go retry attempt (never use `-count=5`, which requires all runs to pass).
- **Test hygiene guards:** Any new or modified Go/JS/Python test must comply with `ai-docs/manuals/testing.md` unified wait criteria (no new `time.Sleep`, raw timers, or `TestTestwaitRatchet` baseline rows; no new arbitrary JS timeout literals) and `TestWindowsTestStaticGuards`.
- Coordinate shared edits with `261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics` (4585) in either landing order. Preserve its matrix `WS_SHARD_DEADLINE_SEC=840`, `GOTRACEBACK=all`, timeout slack/clamp and `always()` coverage of `ci-shard-logs/*.log` when present. Keep the local unset default, 8m batch timeout and lite 7m race timeout (`ai-docs/manuals/testing.md` § CI test timeouts).

## Prior Art

Verified by read-only repository survey (`id:subfloorherringentityelongated`, 2026-12-16):

- `agents-plugin-tool/scripts/ci-test-shard.sh`: executes Go tests through two paths — whole-package / single-small-regex `go test` and compiled-binary batched execution (`go test -c` with translated `-test.*` flags, currently rejecting `-json`), with 840s (normal) / 1,320s (long) shared deadlines, 8m batch timeout, and exit-124 watchdog cleanup (agents-plugin-tool/scripts/ci-test-shard.sh#L47-L54, #L780-L869).
- `.github/workflows/ws-mcp-ci.yml`: runs `prep` (`npm ... verify`, `test_generate_package_assets.py`), 27 heavy `test` shards (7 Ubuntu + 20 Windows), `lite` (`ci-test-shard.sh lite all`, Python tests, targeted 4-package `-race`), `desktop` (`npm test`, Python, `cargo test`), optional `long-ubuntu`/`long-windows`, and `verdict`. Failure upload currently collects only `batch-*.log` on failure/cancellation (.github/workflows/ws-mcp-ci.yml#L98-L125, #L267-L278, #L322-L330, #L368-L384, #L450-L597).
- Auxiliary CI workflows: `.github/workflows/pages.yml` (`node --test`), `.github/workflows/werkschaft-tauri-build.yml` (`npm test`, `agents-plugin-tool/desktop/scripts/smoke-electron.cjs`), `.github/workflows/ws-mcp-release.yml` and `.github/workflows/ws-canary.yml` (native Windows smoke; .github/workflows/pages.yml#L98, .github/workflows/werkschaft-tauri-build.yml#L192, #L251-L280, .github/workflows/ws-mcp-release.yml#L355-L362, .github/workflows/ws-canary.yml#L321-L328).
- Existing test suites constraining runner and workflow edits: `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `agents-plugin-tool/internal/wsrsrc/packaging_contract_test.go`, and `agents-plugin-tool/scripts/test_ci_test_shard.py` (currently not matched by `ws-mcp-ci.yml`'s Python test globs; .github/workflows/ws-mcp-ci.yml#L370-L377; the runner fixture is ShardBoundaryTest in agents-plugin-tool/scripts/test_ci_test_shard.py#L14-L67).

## Prior Decisions

- 261216-bug-v0559-ci-run1-dashboard-fixtures-and-windows-tests (2026-12-16, commit): "Separate whole mcp, wsagent and rest Ubuntu jobs give each the existing watchdog budget" — bearing: constrains
- 261214-refactor-mcp-short-test-diet-and-parallelism (2026-12-16, Resolution): "internal/mcp -short 1062s->436s via t.Parallel()/per-server env + hotspot diet" — bearing: supports
- d3f4c4091d (2026-12-15, commit): "run_go_phase() previously dumped packages.log and exited without print_failure_summary" — bearing: constrains
- 261215-refactor-browser-playwright-helper-and-fail-loud (2026-12-15, commit): "Wire the four Go jobs and default the skip only for truthy CI, preserving nonempty overrides and matching wait mode under Bash 3.2." — bearing: constrains
- d79161afe9 (2026-12-14, commit): "Windows wsdashboard-1 batch 3 hit the 6m per-batch watchdog timeout after 355s of prior batch tests" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes ci-test-shard.sh, five CI workflows, runner tests, testing.md and the release dispatch example in ai-docs/ship/ws.md. |
| scope.surface | cross-module | Shell runner, Python runner fixtures, Go wsrsrc contracts and GitHub Actions share retry/deadline behavior. |
| scope.new_public_symbol | no | No exported production symbol is proposed; the new command helper is test infrastructure. |
| scope.new_type_contract | yes | Decision 4577 introduces WS_TEST_MAX_RETRIES with default 5 and disable value 0; decisions 4579 and 4594 add a command wrapper and deadline inputs. |
| scope.test_surface | existing | agents-plugin-tool/scripts/test_ci_test_shard.py and agents-plugin-tool/internal/wsrsrc/ci_contract_test.go; packaging_contract_test.go also named. |
| complexity.reuse_points | confirmed | ci-test-shard.sh#L745-L778 run_go_phase, #L780-L872 run_test_batches, pkg_go_timeout and supervise already bound execution and retain logs. |
| complexity.side_effect_risk | high | Repeated test commands can repeat fixture/process side effects and consume the shared deadline. |
| risk.correctness | high | Selective recovery must preserve binary exit status, race failures and explicit PASS attribution. |
| risk.fit | moderate | The soak ticket shares runner and workflow contracts. The Desktop jobs outlast the retry window under (4590). |
| risk.test | high | Verification spans Bash 3.2, Linux and Git Bash plus PowerShell native smoke and multiple test output formats. |
| risk.security_or_contract | moderate | Retry changes CI acceptance semantics and must never clear DATA RACE or compilation failures. |

## Phases

### Phase 1: Automatic 5x retry-on-failure across CI and shard test runners

Implement automatic retry-on-failure (up to 5 retries, pass on any single passing attempt) across `agents-plugin-tool/scripts/ci-test-shard.sh` and the CI test workflows so isolated transient flakes stop breaking CI and shard runs, enforcing all settled `(4577)`–`(4580)` contracts (retry count and shared deadline cap, selective top-level Go retry with compile/`DATA RACE`/non-`PASS` guards, non-Go command retry wrapper without nested multiplication, and always-uploaded recovered-flake summaries plus `test_ci_test_shard.py` CI wiring).

Apply (4590) to the shard runner and command wrapper. Carry the remaining deadline across attempts, stop in-flight retries at expiry and preserve failure on exhaustion. Keep each package's original result until all its failed or unfinished top-level tests have explicit passing results and no independent failure remains (4591).

For (4594), update the release dispatch example in `ai-docs/ship/ws.md` § Pre-Final-Gate CI and its matching `ws-mcp-ci.yml` input to carry the deadline established at the start of targeted preflight. Preserve the existing exclusions for editing and review, exact-SHA gate and full-run rerun rules. Share the deadline across jobs and pass it down both reusable workflow paths (`ws-canary.yml` to CI and Tauri, `ws-mcp-release.yml` to Tauri). A supplied deadline can only shorten the run's retry window.

For (4595), reconcile test events with the selected inventory in both shard modes. Keep the failure if interrupted execution leaves coverage unprovable. Preserve the original shard selection on retries.

#### Verification
- Automated unit/contract tests in `agents-plugin-tool/scripts/test_ci_test_shard.py` and `agents-plugin-tool/internal/wsrsrc/` (`ci_contract_test.go`, `packaging_contract_test.go`) proving initial pass (no retry), transient failure recovery within 5 retries (exit 0), persistent failure exhaustion (non-zero exit), macOS Bash 3.2 compatibility, and all settled `(4577)`–`(4580)` invariants.
- Exercise zero retries, expiry before and during a retry, shorter job/shard bounds and the 30-minute retry limit in a longer Desktop job. Cover an unattributed `TestMain` failure alongside another package's successful retry, compile and race failures, SKIP and empty matches. Check that successful retries still publish summaries without losing the original diagnostics.
- Simulate delayed job starts and partially spent release budgets through dispatch and reusable calls. Verify the same absolute cutoff at every retry entry point. Simulate an early Go panic before a second selected test starts. Recovery requires that test to run and pass as well. Missing coverage evidence must keep the result red.
- Update `ai-docs/manuals/testing.md` with retry semantics, deadlines, the disable switch and log locations.

### Result (3f739983d8) - 2026-12-16

- Shard retries reuse the compiled binary or rerun one top-level test with Go. They require explicit passes for the entire outstanding selection. Package failures without a test target, races, failed builds and uncertain coverage stay red. The five workflows apply the same retry count and earliest cutoff to the other test commands and upload attempt logs on recovery. Release preflight records the dispatch deadline.
- Initial attempts retain their original outer limits. The run-wide cutoff governs retries. Indexed shards keep the original selection. Other top-level filters use Go's regexp engine for inventory. Ambiguous hierarchical, rewritten, alias or environment-based selections keep the failure. Command output is replayed after each attempt so console backpressure cannot keep a retry alive.
- Full independent review covered `e55e012d87..3f739983d8`. Repairs in `3f739983d8..2279c110ff` addressed artifact replacement on job reruns, supervision of growing logs and POSIX character classes in Go selections. Fresh correctness, fit, test and performance reviewers closed all three Important findings in Round 2 with no Critical findings. Nine Minor fit notes remain on console formatting, logging and artifact names, helper and fixture duplication, an unreachable branch, documentation, verbose flag handling and Git Bash diagnostics.
- Integrated Linux verification at `2279c110ff` passed 26 focused resource and packaging contracts, six wait and platform checks including the wait ratchet and Windows static guards, 45 shard fixtures and 15 wrapper tests. Both suites ran through the wrapper with retries disabled for the outer command. No skips or warnings. All five workflows passed actionlint v1.7.9. Go formatting, Bash syntax, the Bash 3.2 static contract and Bash 5.2 with BASH_COMPAT=3.2 passed. Earlier Windows smoke verified cmd paths with spaces and PowerShell exit handling before the log replay repair.
- Native macOS Bash 3.2, hosted Actions and full release runs were not executed. The Windows-only smoke was not repeated after the replay change.
