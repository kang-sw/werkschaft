---
title: "실패 테스트 자동 5회 재시도(1회 성공 시 통과) CI·테스트 러너 도입"
related:
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: sibling test reliability epic
---

# Automatic 5x Retry-on-Failure for CI and Shard Test Runners

## Background

During `v0.55.9` release verification, six consecutive `ws-mcp-ci.yml` runs failed on isolated transient timing/budget flakes across Ubuntu and Windows shards despite zero underlying production defects in the failing tests. Every current runner (`agents-plugin-tool/scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`, and auxiliary Node/Desktop/Smoke steps) executes each test once and propagates the first failure directly into the CI verdict.

Per Owner directive (`2026-12-16 07:03 KST`), failing tests must automatically retry up to 5 times and treat any test that passes on at least one attempt as a pass ("한 번이라도 성공하면 성공 취급") so isolated flakes stop failing CI and shard runs.

## Decisions

- **Automatic up-to-5 retries with pass-on-any-success semantics (Owner directive 2026-12-16 07:03 KST):** When a test fails, automatically retry it up to 5 times; as soon as any attempt passes, mark it passed and stop retrying that test.
- **Compatibility tier (`T0` / non-cross-version):** Changes are limited to CI workflows, test runner scripts, runner unit/contract tests, and `ai-docs/manuals/testing.md`. No MCP tool, `/mcp` hello, shared store, tracker event, or shipped production runtime binary surface is modified.

## Open Decision Queue

Last ID: (4580)

- (4577) [open] [technical] Retry count semantics, env override, and shared deadline cap
  `1 initial run + up to 5 retries (WS_TEST_MAX_RETRIES=5 default in ci-test-shard.sh and CI steps; 0 disables retries for local flake debugging), strictly bounded by the existing shared shard/job deadline` over `5 total attempts (4 retries) or unbounded per-test retries` - preserves the literal 5-retry instruction while guaranteeing retries never breach the 25-minute Go CI job limit, the 840s/1320s shard watchdog, or the 30-minute per-CI-run wall-clock budget (the shared deadline always wins over remaining retry count).

- (4578) [open] [technical] Go selective top-level retry granularity and non-retryable guards
  `Selective top-level failed/unfinished test retry inside ci-test-shard.sh (reusing the compiled test binary via go tool test2json -p <pkg> with preserved binary exit status in batched mode, and go test -run '^(...)$' in whole-package mode), while failing fast without retry on compilation/build errors, never clearing DATA RACE failures on retry, and requiring an explicit PASS event (never SKIP or [no tests to run]) to count as recovered` over `re-running whole shards blindly or allowing compile/race/skip outputs to pass on retry` - keeps retries fast within the CI wall-clock budget across both ordinary `go test` and compiled-binary shard paths (including macOS Bash 3.2 and Windows Git Bash), recovers both named failures and tests left unfinished by an earlier panic/timeout in a batch, and prevents real compile errors, TSan data races, or accidentally skipped/unmatched retries from masking defects.

- (4579) [open] [technical] Non-Go CI test step coverage without nested retry multiplication
  `Add a lightweight cross-platform command-level retry wrapper (up to WS_TEST_MAX_RETRIES=5 retries, pass on first green, deadline-aware) for non-shard CI test steps (ws-mcp-ci.yml prep npm verify/Python, lite targeted Go -race & Python tests, desktop npm test/Python/cargo test; pages.yml node --test; werkschaft-tauri-build.yml npm test & desktop/scripts/smoke-electron.cjs; ws-mcp-release.yml & ws-canary.yml native Windows smoke), without adding nested retries inside Go-wrapped Node suites` over `Go-only retries in ci-test-shard.sh or nested Go x Node retries` - prevents transient flakes across Node, Python, Rust, Electron smoke, and Windows smoke legs from failing CI while avoiding multiplicative 5x5 retry blowups where Go tests launch nested Node suites.

- (4580) [open] [technical] Flake observability, always-uploaded retry logs, and CI coverage of test_ci_test_shard.py
  `Always print a concise recovered-flake summary (package/step, test name, attempt count, elapsed duration) and upload retry/shard summary artifacts even when a run recovers to PASS, and wire agents-plugin-tool/scripts/test_ci_test_shard.py into ws-mcp-ci.yml lite` over `silent retries with failure-only artifact upload and unexecuted runner unit tests in CI` - keeps CI green on recovered flakes without hiding chronic instability, and closes the current gap where test_ci_test_shard.py is excluded from ws-mcp-ci.yml's Python test globs.

## Constraints

- **Shell portability:** `agents-plugin-tool/scripts/ci-test-shard.sh` and any shared shell retry helper must remain strictly compatible with macOS `/bin/bash` 3.2 (no associative arrays `declare -A`, no `mapfile`/`readarray`, no `${v,,}`, no `wait -n`), Ubuntu Bash, and Windows Git Bash.
- **Wall-clock budget parity:** Preserve existing GHA job limits (`ws-mcp-ci.yml`: 15m `prep`, 25m `test`/`lite`/`long-*` with 18m shard step, 40m `desktop`) and keep CI budgets distinct from local review's 2,400s `ci-test-shard.sh` budget (`ai-docs/manuals/testing.md`).
- **Contract lockstep:** Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `agents-plugin-tool/scripts/test_ci_test_shard.py`, and `ai-docs/manuals/testing.md` in lockstep with workflow and script changes; preserve `-race`, build tags, working directory, and `-count=1` on every Go retry attempt (never use `-count=5`, which requires all runs to pass).
- **Test hygiene guards:** Any new or modified Go/JS/Python test must comply with `ai-docs/manuals/testing.md` unified wait criteria (no new `time.Sleep`, raw timers, or `TestTestwaitRatchet` baseline rows; no new arbitrary JS timeout literals) and `TestWindowsTestStaticGuards`.
- **Applicable manuals (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/release-compatibility.md`

## Prior Art

Verified by read-only repository survey (`id:subfloorherringentityelongated`, 2026-12-16):

- `agents-plugin-tool/scripts/ci-test-shard.sh`: executes Go tests through two paths — whole-package / single-small-regex `go test` and compiled-binary batched execution (`go test -c` with translated `-test.*` flags, currently rejecting `-json`), with 840s (normal) / 1,320s (long) shared deadlines, 8m batch timeout, and exit-124 watchdog cleanup.
- `.github/workflows/ws-mcp-ci.yml`: runs `prep` (`npm ... verify`, `test_generate_package_assets.py`), 27 heavy `test` shards (7 Ubuntu + 20 Windows), `lite` (`ci-test-shard.sh lite all`, Python tests, targeted 4-package `-race`), `desktop` (`npm test`, Python, `cargo test`), optional `long-ubuntu`/`long-windows`, and `verdict`. Failure upload currently collects only `batch-*.log` on failure/cancellation.
- Auxiliary CI workflows: `.github/workflows/pages.yml` (`node --test`), `.github/workflows/werkschaft-tauri-build.yml` (`npm test`, `agents-plugin-tool/desktop/scripts/smoke-electron.cjs`), `.github/workflows/ws-mcp-release.yml` and `.github/workflows/ws-canary.yml` (native Windows smoke).
- Existing test suites constraining runner and workflow edits: `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `agents-plugin-tool/internal/wsrsrc/packaging_contract_test.go`, and `agents-plugin-tool/scripts/test_ci_test_shard.py` (currently not matched by `ws-mcp-ci.yml`'s Python test globs).

## Phases

### Phase 1: Automatic 5x retry-on-failure across CI and shard test runners

Implement automatic retry-on-failure (up to 5 retries, pass on any single passing attempt) across `agents-plugin-tool/scripts/ci-test-shard.sh` and the CI test workflows so isolated transient flakes stop breaking CI and shard runs. Exact retry-count semantics, Go selective retry and non-retryable boundaries, non-Go step coverage, and recovered-flake observability/CI wiring settle from Open Decision Queue items `(4577)`–`(4580)` before `ready/` promotion.

**Verification boundary:**
- Automated unit/contract tests in `agents-plugin-tool/scripts/test_ci_test_shard.py` and `agents-plugin-tool/internal/wsrsrc/` (`ci_contract_test.go`, `packaging_contract_test.go`) proving initial pass (no retry), transient failure recovery within 5 retries (exit 0), persistent failure exhaustion (non-zero exit), macOS Bash 3.2 compatibility, and all settled `(4577)`–`(4580)` invariants.
- Updated documentation in `ai-docs/manuals/testing.md`.
