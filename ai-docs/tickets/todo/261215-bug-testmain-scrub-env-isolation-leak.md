---
title: "스윕 10 S-1 수선: TestMain 환경 스크러버 테스트의 라이브 WS_CONFIG_HOME 격리 누수 수정"
related:
  261214-feat-unified-go-test-wait-criteria-and-static-guards: commit ee88807e introduced TestScrubInheritedWSEnvPreservesTestWaitTimeout in three packages
---

# Sweep 10 S-1 Repair: Isolate TestMain Env Scrubber Unit Tests Across Three Packages

## Background

Immediate Review Sweep 10 (`ea97dc79185eb7fc964b20f8333f6ba689289516..c0e3ca51c803fc6c9d5c86e65864a3b3f9d78b1f`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/81262794-01-findings.md`) passed all four code reviewers (0 Critical, 0 Important, 7 Minor) and both `lite mcp` shards, but failed the declared full suite (`ai-docs/manuals/testing.md` Step 5a `go test -count=1 -timeout 20m -tags=browser -short`) reproducibly 3/3 times in `internal/wsagent` (open Critical finding `S-1`).

Root-cause diagnosis traced `S-1` to a test-only environment leak introduced in commit `ee88807e` across three Go test packages:

- `agents-plugin-tool/internal/wsagent/standin_test.go:107-117`
- `agents-plugin-tool/internal/mcp/server_test.go:120-130`
- `agents-plugin-tool/cmd/ws-mcp/main_test.go:137-147`

In all three packages, `TestScrubInheritedWSEnvPreservesTestWaitTimeout` invokes `scrubInheritedWSEnv(inheritedWSEnvExemptions...)` directly against the live process environment (`os.Environ()` + `os.Unsetenv`). Because `inheritedWSEnvExemptions` only exempts `WS_TEST_EMBEDDED_PACKAGES` and `WS_TEST_WAIT_TIMEOUT`, calling `scrubInheritedWSEnv` after `TestMain` runs permanently unsets the process-wide isolation variables `TestMain` installed (`WS_CONFIG_HOME`, `WS_CACHE_HOME`, `WS_RSRC_DEV_CHECKOUT`, `WS_TEST_INHERITED_ENV_SCRUBBED`) without restoring them on cleanup.

Every subsequent sequential and `t.Parallel()` test in the package that resolves config with an empty `wsconfig.Options.ConfigHome` then falls through `wsconfig.GlobalPath` (`internal/wsconfig/global.go:18-33`) to the host developer's real `~/.ws/config.json`. On hosts with local overrides (such as custom compaction thresholds, local Ollama `werk` tiers, or `agy.prefer_native_subagent`), this deterministically breaks:

- `TestWerkShipsNoDefaultTierModel` (`werk_test.go:719-728`)
- `TestAgySubagentConfigOverridesSteer` (`hosted_prompt_test.go:355-436`) and `TestNativeFirstSteerForPreferNativeSubagentLead` (`hosted_prompt_test.go:67-120`)
- `TestCompactionRatioDefaultsAcrossContextWindows/builtin_defaults`, `TestWorkerCompactionBandsGranularSpacing`, `TestWorkerCompactionEscalatingSteersAndReset`, and `TestWorkerMilestoneLateThresholdAndWording` (`compaction_advisory_test.go:248-430,1016-1100`)

In addition, subtest `read_only_late_milestone_trims_escape_hatch` (`agents-plugin-tool/internal/wsagent/compaction_advisory_test.go:1085-1090`) indexes `bands[4]` without first checking `len(bands) != 6` (unlike its preceding sibling subtest at `:1065-1067`), turning a config-length mismatch into a runtime panic (`index out of range [4] with length 3`).

## Decisions

- **Refactor the `TestMain` env scrubber into a pure/injectable helper and test it without mutating `os.Environ()` in all three affected packages:**
  - In each of `agents-plugin-tool/internal/wsagent/standin_test.go`, `agents-plugin-tool/internal/mcp/server_test.go`, and `agents-plugin-tool/cmd/ws-mcp/main_test.go`, factor the env-filtering loop out of `scrubInheritedWSEnv` into an injectable package-private helper (for example `scrubWSEnv(env []string, unset func(string) error, exempt ...string)`), called by `scrubInheritedWSEnv(exempt...)` with `os.Environ()` and `os.Unsetenv`.
  - Rewrite `TestScrubInheritedWSEnvPreservesTestWaitTimeout` in all three packages to call the injectable helper against a synthetic environment slice containing `WS_TEST_WAIT_TIMEOUT`, `WS_TEST_EMBEDDED_PACKAGES`, `WS_UNRELATED_SCRUB_CHECK`, and a non-`WS_` variable, recording unset keys into a local slice/map instead of calling `os.Unsetenv` on live process variables.
  - Assert that `WS_TEST_WAIT_TIMEOUT` and `WS_TEST_EMBEDDED_PACKAGES` are preserved, `WS_UNRELATED_SCRUB_CHECK` is scrubbed, non-`WS_` keys are untouched, and `os.Getenv("WS_CONFIG_HOME")` (when set by `TestMain`) is unchanged before and after the test.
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
- Preserve exact `TestMain` startup scrubbing semantics: `scrubInheritedWSEnv(inheritedWSEnvExemptions...)` in `TestMain` must continue to scrub all inherited `WS_*` variables except `WS_TEST_EMBEDDED_PACKAGES` and `WS_TEST_WAIT_TIMEOUT` before `TestMain` installs `WS_CONFIG_HOME`, `WS_CACHE_HOME`, and other test fixtures.
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): zero new unbaselined legacy waits; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).

## Phases

### Phase 1: Isolate TestScrubInheritedWSEnvPreservesTestWaitTimeout Across All Three Packages and Guard bands[4]

1. **Injectable scrubber refactor & isolated unit tests (3 files):**
   - Update `agents-plugin-tool/internal/wsagent/standin_test.go`, `agents-plugin-tool/internal/mcp/server_test.go`, and `agents-plugin-tool/cmd/ws-mcp/main_test.go` so `scrubInheritedWSEnv` delegates to an injectable helper (`scrubWSEnv(env []string, unset func(string) error, exempt ...string)`), and rewrite `TestScrubInheritedWSEnvPreservesTestWaitTimeout` in each package to test the helper on synthetic inputs without mutating live `os.Environ()`.
   - Verify `TestMain` startup scrubbing remains identical and `WS_CONFIG_HOME` stays untouched across `TestScrubInheritedWSEnvPreservesTestWaitTimeout`.
2. **Precondition guard in `compaction_advisory_test.go` (1 file):**
   - Add `if len(bands) != 6 { t.Fatalf(...) }` before indexing `bands[4]` in `agents-plugin-tool/internal/wsagent/compaction_advisory_test.go` (`read_only_late_milestone_trims_escape_hatch`).
3. **Verification:**
   - Run `gofmt -l` on all four files, `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`.
   - Run full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` **3 consecutive times** (matching Sweep 10 Step 5a flags) and confirm 3/3 PASS with zero config leakage from host `~/.ws/config.json`.
   - Run targeted `-race` tests covering the scrubber and previously failing tests in `./internal/wsagent`, plus `TestScrubInheritedWSEnv` in `./internal/mcp` and `./cmd/ws-mcp`.
