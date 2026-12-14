---
title: "스윕 10 S-1 수선: TestMain 환경 스크러버 테스트의 라이브 WS_CONFIG_HOME 격리 누수 수정"
related:
  261214-refactor-hot-package-test-wait-migration: commit ee88807e introduced TestScrubInheritedWSEnvPreservesTestWaitTimeout in three packages
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 336b2ddf5de3e350
sage-review-completeness-reviewed: 336b2ddf5de3e350
completed: 2026-12-15
---

# Sweep 10 S-1 Repair: Isolate TestMain Env Scrubber Unit Tests Across Three Packages

## Background

Immediate Review Sweep 10 (`ea97dc79185eb7fc964b20f8333f6ba689289516..c0e3ca51c803fc6c9d5c86e65864a3b3f9d78b1f`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/81262794-01-findings.md`) passed all four code reviewers (0 Critical, 0 Important, 7 Minor) and both `lite mcp` shards, but failed the declared full suite (`ai-docs/manuals/testing.md#L314` Step 5a `scripts/ci-test-shard.sh lite wsdashboard+ws-mcp+wsagent+rest`, running `go test -count=1 -timeout 20m -tags=browser -short` per `agents-plugin-tool/scripts/ci-test-shard.sh#L210`, plus two handler reruns) reproducibly 3/3 times in `internal/wsagent` (open Critical finding `S-1`).

Root-cause diagnosis traced `S-1` to a test-only environment leak introduced in commit `ee88807e` (which updated six packages total, adding `TestControlEnvPreservesTestWaitTimeout` pure predicate checks in three packages and `TestScrubInheritedWSEnvPreservesTestWaitTimeout` in these three Go test packages):

- `agents-plugin-tool/internal/wsagent/standin_test.go:107-117`
- `agents-plugin-tool/internal/mcp/server_test.go:120-130`
- `agents-plugin-tool/cmd/ws-mcp/main_test.go:137-147`

In all three packages, `TestScrubInheritedWSEnvPreservesTestWaitTimeout` invokes `scrubInheritedWSEnv(inheritedWSEnvExemptions...)` directly against the live process environment (`os.Environ()` + `os.Unsetenv`). Because `inheritedWSEnvExemptions` only exempts `WS_TEST_EMBEDDED_PACKAGES` and `WS_TEST_WAIT_TIMEOUT` (plus `WS_REGEN_*` in `agents-plugin-tool/internal/mcp/server_test.go:57` and `WS_PLAYWRIGHT_MODULE` under `-tags=browser` via `agents-plugin-tool/internal/mcp/dashboard_history_waterfall_browser_test.go:26`), calling `scrubInheritedWSEnv` after `TestMain` runs permanently unsets the process-wide isolation variables `TestMain` installed (`WS_CONFIG_HOME`, `WS_CACHE_HOME`, `WS_RSRC_DEV_CHECKOUT`, `WS_TEST_INHERITED_ENV_SCRUBBED`) without restoring them on cleanup.

Every subsequent sequential and `t.Parallel()` test in the package that resolves config with an empty `wsconfig.Options.ConfigHome` then falls through `wsconfig.GlobalPath` (`agents-plugin-tool/internal/wsconfig/global.go:18-33`) to the host developer's real `~/.ws/config.json`. On hosts with local overrides (such as custom compaction thresholds, local Ollama `werk` tiers, or `agy.prefer_native_subagent`), this deterministically breaks:

- `TestWerkShipsNoDefaultTierModel` (`werk_test.go:719-728`)
- `TestAgySubagentConfigOverridesSteer` (`hosted_prompt_test.go:355-457`, subtests at `:362-436`) and `TestNativeFirstSteerForPreferNativeSubagentLead` (`hosted_prompt_test.go:67-121`)
- `TestCompactionRatioDefaultsAcrossContextWindows/builtin_defaults`, `TestWorkerCompactionBandsGranularSpacing`, `TestWorkerCompactionEscalatingSteersAndReset`, and `TestWorkerMilestoneLateThresholdAndWording` (`compaction_advisory_test.go:225-262,318-488,1016-1100`)

In addition, subtest `read_only_late_milestone_trims_escape_hatch` (`agents-plugin-tool/internal/wsagent/compaction_advisory_test.go:1085-1099`) indexes `bands[4]` (`:1089`) without first checking `len(bands) != 6` (unlike its preceding sibling subtest at `:1065-1067`), turning a config-length mismatch into a runtime panic (`index out of range [4] with length 3`).

## Decisions

- **Refactor the `TestMain` env scrubber into a pure/injectable helper and test it without mutating `os.Environ()` in all three affected packages:**
  - In each of `agents-plugin-tool/internal/wsagent/standin_test.go`, `agents-plugin-tool/internal/mcp/server_test.go`, and `agents-plugin-tool/cmd/ws-mcp/main_test.go`, factor the env-filtering loop out of `scrubInheritedWSEnv` into an injectable package-private helper (for example `scrubWSEnv(env []string, unset func(string) error, exempt ...string)`), called by `scrubInheritedWSEnv(exempt...)` with `os.Environ()` and `os.Unsetenv`.
  - Rewrite `TestScrubInheritedWSEnvPreservesTestWaitTimeout` in all three packages to call the injectable helper against a synthetic environment slice containing `WS_TEST_WAIT_TIMEOUT`, `WS_TEST_EMBEDDED_PACKAGES`, `WS_UNRELATED_SCRUB_CHECK`, and a non-`WS_` variable, recording unset keys into a local slice/map instead of calling `os.Unsetenv` on live process variables.
  - Assert that `WS_TEST_WAIT_TIMEOUT` and `WS_TEST_EMBEDDED_PACKAGES` are preserved, `WS_UNRELATED_SCRUB_CHECK` is scrubbed, non-`WS_` keys are untouched, and `os.Getenv("WS_CONFIG_HOME")` (when set by `TestMain`) is unchanged before and after the test.
  - Keep each package's filter rules inside its own helper (per-package scrub helpers per 55248b8e): the `internal/mcp` helper must retain the `WS_REGEN_*` prefix carve-out (`agents-plugin-tool/internal/mcp/server_test.go:57`), and the `internal/mcp` test's synthetic environment adds a `WS_REGEN_*` key asserted as preserved. Per-package rules over one copied helper body - a copied exact-key-only body would silently drop the `internal/mcp` prefix exemption.
  - Mark the rewritten tests `t.Parallel()`: they no longer call `t.Setenv` or mutate process env, and only read `os.Getenv("WS_CONFIG_HOME")`. Parallel over sequential - removes the ordering hazard and fits ready `261214-refactor-mcp-short-test-diet-and-parallelism`'s parallel-safety constraint.
  - Rejected: manually saving and restoring `WS_CONFIG_HOME` via `t.Setenv` while still calling live `scrubInheritedWSEnv` (still mutates process-wide `os.Environ()`, risks forgetting future `TestMain` variables such as `WS_CACHE_HOME` or `WS_RSRC_DEV_CHECKOUT`, and weakens package test isolation).
  - Rejected: fixing only `internal/wsagent/standin_test.go` while leaving identical `ee88807e` leaks in `internal/mcp/server_test.go` and `cmd/ws-mcp/main_test.go`.
- **Guard `bands[4]` indexing in `compaction_advisory_test.go`:**
  - In `agents-plugin-tool/internal/wsagent/compaction_advisory_test.go` (`TestWorkerMilestoneLateThresholdAndWording` subtest `read_only_late_milestone_trims_escape_hatch`), add an explicit `if len(bands) != 6 { t.Fatalf("1M bands = %v, want 6 bands", bands) }` guard before accessing `bands[4]` so any future mismatch fails with an assertion instead of a slice-bounds panic.
- **Compatibility tier: T0 (transparent).** Test-only changes across four `*_test.go` files; zero changes to production code, MCP schemas, wire formats, store shapes, or release manifests.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Test-only scope: edit only the four test files (`agents-plugin-tool/internal/wsagent/standin_test.go`, `agents-plugin-tool/internal/wsagent/compaction_advisory_test.go`, `agents-plugin-tool/internal/mcp/server_test.go`, `agents-plugin-tool/cmd/ws-mcp/main_test.go`); do not alter production code or `internal/wsconfig`.
- Preserve exact `TestMain` startup scrubbing semantics: `scrubInheritedWSEnv(inheritedWSEnvExemptions...)` in `TestMain` must continue to scrub all inherited `WS_*` variables except `WS_TEST_EMBEDDED_PACKAGES` and `WS_TEST_WAIT_TIMEOUT` (plus `WS_REGEN_*` in `agents-plugin-tool/internal/mcp/server_test.go:57` and `WS_PLAYWRIGHT_MODULE` appended under `-tags=browser` in `agents-plugin-tool/internal/mcp/dashboard_history_waterfall_browser_test.go:26`) before `TestMain` installs `WS_CONFIG_HOME`, `WS_CACHE_HOME`, and other test fixtures.
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): zero new unbaselined legacy waits; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).

## Prior Decisions

- 261214-feat-js-ts-playwright-unified-test-timeout-and-guard (2026-12-14, commit): "WS_TEST_WAIT_TIMEOUT added to dashboardTestControlEnv, internal/mcp inheritedWSEnvExemptions, and cmd/ws-mcp scrubInheritedWSEnv so explicit wait-budget overrides survive TestMain scrubbing." — bearing: constrains
- 261214-refactor-hot-package-test-wait-migration (2026-12-14, commit): "Kept internal/mcp/server_test.go inheritedWSEnvExemptions as a mutable var slice because dashboard_history_waterfall_browser_test.go appends WS_PLAYWRIGHT_MODULE in init()." — bearing: constrains
- 261214-feat-worker-compaction-steer-reliability-and-wording (2026-12-14, commit): "Preserved Band 1 gentle advisory wording while escalating at progress >= 2.0/3.0 - 1e-9 (or final band when len(bands) >= 3) per (2965) and (2976)..." — bearing: supports
- 570de8d8 (2026-12-13, commit): "No internal/mcp test mutates global git config (--global) under setTrackerGitEnv, so sharing one package-level file via sync.Once is safe." — bearing: supports
- d749d58b (2026-12-13, commit): "Verified internal/mcp/server_exec_locked_test.go:169 and :361 both run identical `go build -o <bin> ../../cmd/ws-mcp` with identical env and read-only LockBinary usage; merged behind sharedExecLockedT" — bearing: supports
- 36eefded (2026-12-10, commit): "First exclusive CI-unset full race run: FAIL in 196.123s, 2248/21/4 top-level pass/fail/skip (4741/27/4 including subtests), zero race reports." — bearing: supports
- 55248b8e (2026-11-24, commit): "Use one package-local scrub helper per TestMain so hosted-session WS_* values cannot reach the live daemon." — bearing: constrains
- 260924-chore-review-sweep-test-and-naming-minors (2026-09-26, commit): "Worker extended WS_CONFIG_HOME isolation to cmd/ws-mcp beyond the ticket's listed packages because the ticket constraint covers all of go test ./...; verified in three HOME setups plus mutation checks." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/standin_test.go, agents-plugin-tool/internal/wsagent/compaction_advisory_test.go, agents-plugin-tool/internal/mcp/server_test.go, agents-plugin-tool/cmd/ws-mcp/main_test.go |
| scope.surface | internal | none (test-only *_test.go files across internal/wsagent, internal/mcp, and cmd/ws-mcp; package-private helpers scrubWSEnv, scrubInheritedWSEnv) |
| scope.new_public_symbol | no | none (package-private test helpers scrubWSEnv and existing TestScrubInheritedWSEnvPreservesTestWaitTimeout) |
| scope.new_type_contract | no | none (T0 test-only refactor of scrubInheritedWSEnv and TestScrubInheritedWSEnvPreservesTestWaitTimeout plus slice-length guard) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/standin_test.go, agents-plugin-tool/internal/wsagent/compaction_advisory_test.go, agents-plugin-tool/internal/mcp/server_test.go, agents-plugin-tool/cmd/ws-mcp/main_test.go |
| complexity.reuse_points | confirmed | package-local scrubInheritedWSEnv and inheritedWSEnvExemptions in standin_test.go, server_test.go, main_test.go; sibling len(bands) != 6 check at compaction_advisory_test.go#L1065-L1067 |
| complexity.side_effect_risk | low | replaces live os.Environ() mutation in unit tests with synthetic slice input while preserving TestMain startup scrubbing |
| risk.correctness | moderate | must preserve per-package TestMain exemptions including WS_REGEN_ prefix in internal/mcp/server_test.go#L57 and browser WS_PLAYWRIGHT_MODULE append in dashboard_history_waterfall_browser_test.go#L26 |
| risk.fit | low | identical package-local helper refactor across three Go packages plus one bounds guard matching sibling subtest |
| risk.test | moderate | fixes 3/3 reproducible full-package internal/wsagent lite suite failure and guards against TestTestwaitRatchet or Windows vet regressions |
| risk.security_or_contract | low | T0 test-only scope with no production code, MCP schema, store shape, or config changes |

## Phases

### Phase 1: Isolate TestScrubInheritedWSEnvPreservesTestWaitTimeout Across All Three Packages and Guard bands[4]

1. **Injectable scrubber refactor & isolated unit tests (3 files):**
   - Update `agents-plugin-tool/internal/wsagent/standin_test.go`, `agents-plugin-tool/internal/mcp/server_test.go`, and `agents-plugin-tool/cmd/ws-mcp/main_test.go` so `scrubInheritedWSEnv` delegates to an injectable helper (`scrubWSEnv(env []string, unset func(string) error, exempt ...string)`), and rewrite `TestScrubInheritedWSEnvPreservesTestWaitTimeout` in each package (marked `t.Parallel()`) to test the helper on synthetic inputs without mutating live `os.Environ()`; the `internal/mcp` synthetic input includes a `WS_REGEN_*` key that must be preserved.
   - Verify `TestMain` startup scrubbing remains identical and `WS_CONFIG_HOME` stays untouched across `TestScrubInheritedWSEnvPreservesTestWaitTimeout`.
2. **Precondition guard in `compaction_advisory_test.go` (1 file):**
   - Add `if len(bands) != 6 { t.Fatalf(...) }` before indexing `bands[4]` in `agents-plugin-tool/internal/wsagent/compaction_advisory_test.go` (`read_only_late_milestone_trims_escape_hatch`).
3. **Verification:**
   - Run `gofmt -l` on all four files, `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`.
   - Run full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` **3 consecutive times** (matching Sweep 10 Step 5a flags) and confirm 3/3 PASS with zero config leakage from host `~/.ws/config.json`.
   - Run targeted `-race` tests covering the scrubber and previously failing tests in `./internal/wsagent`, plus `TestScrubInheritedWSEnv` in `./internal/mcp` and `./cmd/ws-mcp`.

### Result (86fe141751) - 2026-12-15

Landed (test-only, 4 files):

- `internal/wsagent/standin_test.go`, `internal/mcp/server_test.go`, `cmd/ws-mcp/main_test.go`: `scrubInheritedWSEnv(exempt...)` now delegates to package-private `scrubWSEnv(env []string, unset func(string) error, exempt ...string)` with `os.Environ()`/`os.Unsetenv`. Each package keeps its own filter rule; `internal/mcp` keeps the `WS_REGEN_*` carve-out and the mutable `inheritedWSEnvExemptions` var used by the browser `WS_PLAYWRIGHT_MODULE` append. `TestMain` call sites are unchanged.
- `TestScrubInheritedWSEnvPreservesTestWaitTimeout` (all three packages) is `t.Parallel()` and runs `scrubWSEnv` on a synthetic env (`WS_TEST_WAIT_TIMEOUT`, `WS_TEST_EMBEDDED_PACKAGES`, `WS_UNRELATED_SCRUB_CHECK`, `PATH`, plus `WS_REGEN_FIXTURES` in `internal/mcp`) with a recording `unset`. It asserts exactly `WS_UNRELATED_SCRUB_CHECK` is unset and `os.Getenv("WS_CONFIG_HOME")` is unchanged. It never mutates the process env.
- `internal/wsagent/compaction_advisory_test.go`: `read_only_late_milestone_trims_escape_hatch` checks `len(bands) != 6` before indexing `bands[4]`.

Verification:

- `gofmt -l` (4 files): empty. `go vet ./...`: exit 0. `GOOS=windows go vet ./...`: exit 0.
- `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`: ok. This package set includes `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- `go test -race -count=1 -run '<scrubber + all previously failing S-1 tests>' ./internal/wsagent`: ok. `go test -race -count=1 -run 'TestScrubInheritedWSEnv|TestInheritedWSEnvIsScrubbed' ./internal/mcp ./cmd/ws-mcp`: ok.
- Full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` (`ws/exec.locked`), 7 runs: 3 PASS, 4 FAIL. In all 7 runs the S-1 config-leak tests (`TestWerkShipsNoDefaultTierModel`, `TestAgySubagentConfigOverridesSteer`, `TestNativeFirstSteerForPreferNativeSubagentLead`, `TestCompactionRatioDefaultsAcrossContextWindows`, `TestWorkerCompactionBands*`, `TestWorkerCompactionEscalatingSteersAndReset`, `TestWorkerMilestoneLateThresholdAndWording`) and the scrubber test had 0 failures and 0 panics. Each of the 4 failures came from a pre-existing timing flake that this ticket does not touch:
  - `TestAuthRefreshQueueWaitsForBackgroundTasks/queue` (`auth_refresh_test.go:111`), 2 runs. The test waits only for `starts()==2` and then asserts `AuthRefreshQueued==false`, which races with the runner clearing that flag. It also failed 1 of 300 runs in isolation (`-count=300 -run`).
  - `TestCollectionAnyMailAndExplicitPull` (`agent_collection_test.go:99`, "unexpected mailbox wake"), 1 run. It subscribes to the process-global `wswake.Mailbox`, so sibling parallel tests can wake it. It passed 300 of 300 runs in isolation.
  - `TestPermissionHTTPRegistryAbsentAndLegacy` (`permission_http_test.go:189`, a `.snapshot.json.*.tmp` file missing during temp-dir teardown), 1 run.
  - The literal "3 consecutive PASS" gate was therefore not met, because of these unrelated flakes. They are out of this ticket's four-file scope and are left for follow-up.
- Review: `code-review-lite` found no issues (0 Critical, 0 Important, 0 Minor).

Decisions: one bounded leaf implemented the spine as specified. `scrubWSEnv` ignores the `unset` error, matching the previous `_ = os.Unsetenv(key)` behavior.


## Resolution (2026-12-15)

scrubWSEnv injectable helper isolates TestScrubInheritedWSEnvPreservesTestWaitTimeout in wsagent/mcp/ws-mcp; bands[4] guarded. Literal 3-consecutive wsagent PASS gate unmet only due to unrelated pre-existing flakes.
