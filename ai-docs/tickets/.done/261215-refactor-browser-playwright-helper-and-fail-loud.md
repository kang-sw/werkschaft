---
title: "go test -tags browser 공용 wstestutil Playwright 헬퍼 통합·NODE_PATH 폴백 및 기본 fail-loud 전환"
related:
  261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown: standalone sibling; centralizing Playwright resolution and fail-loud behavior lands independently without blocking on the legacy JS/timeout burn-down
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9f0ea27c9182005d
sage-review-completeness-reviewed: 9f0ea27c9182005d
completed: 2026-12-15
---

# Unify `//go:build browser` Playwright Resolution in `wstestutil` with `NODE_PATH` Fallback and Default Fail-Loud

## Background

Across `agents-plugin-tool`, `//go:build browser` tests currently repeat ad-hoc Playwright environment checks in each test file and shared fixture helper:

- `339` `os.Getenv` sites (zero `os.LookupEnv` sites) across `338` guard blocks inspect Playwright module variables (`WS_PLAYWRIGHT_MODULE`, `CODE_BLOCK_PLAYWRIGHT_MODULE`, `WS_VIEWED_PERF_PLAYWRIGHT`) across `internal/wsdashboard` (`301` sites, plus `1` dynamic `os.Getenv(name)` wrapper loop in `internal/wsdashboard/localhost_cookie_helper_test.go#L69-L70`), `internal/wswhiteboard` (`36` `os.Getenv` calls across `35` guard blocks, as `internal/wswhiteboard/markdown_diff_browser_test.go#L23` checks both `CODE_BLOCK_PLAYWRIGHT_MODULE` and `WS_PLAYWRIGHT_MODULE`), `internal/mcp` (`1` site in `internal/mcp/dashboard_history_waterfall_browser_test.go#L144`), and `cmd/ws-mcp` (`1` site in `cmd/ws-mcp/companion_picker_browser_test.go#L19`).
- `335` of those `338` guard blocks silently call `t.Skip(...)` / `t.Skipf(...)` when the variable is empty (`298` in `internal/wsdashboard`, `35` in `internal/wswhiteboard`, `1` in `internal/mcp`, and `1` `pickerPlaywrightModule == ""` in `cmd/ws-mcp/companion_picker_browser_test.go#L23-L25`), while the remaining `3` sites in `internal/wsdashboard` (`capture_legacy_card_browser_test.go#L32-L34`, `capture_legacy_interrupt_browser_test.go#L28-L30`, `capture_recovery_browser_test.go#L37-L39`) call `t.Fatal` after checking `WS_CAMERA_LEGACY_BUNDLE`.
- None of those Go callers fall back to `NODE_PATH` when `WS_PLAYWRIGHT_MODULE` is unset.

As a result, a manual `go test -tags browser <pkg> -run <test>` invocation without `WS_PLAYWRIGHT_MODULE` (even when `NODE_PATH` already points to a valid `playwright` installation) silently passes as `SKIP`/`ok`, hiding unexecuted Chromium verification.

This ticket is standalone relative to `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown` so that Playwright resolution unification, `NODE_PATH` fallback, default fail-loud behavior, and CI skip opt-in land immediately without blocking on the legacy JS/timeout burn-down.

## Decisions

- **(4191)=a — Centralize Playwright resolution in `wstestutil` with `NODE_PATH` fallback and default fail-loud:**
  - Introduce a shared helper in `agents-plugin-tool/internal/wstestutil` (`RequirePlaywright(t testing.TB) string`, plus `RequirePlaywrightEnv(t testing.TB, envNames ...string) string` for tests that honor legacy override env vars such as `CODE_BLOCK_PLAYWRIGHT_MODULE` or `WS_VIEWED_PERF_PLAYWRIGHT` before `WS_PLAYWRIGHT_MODULE`).
  - Resolution order:
    1. Check `WS_PLAYWRIGHT_MODULE` (or `envNames...` in order followed by `WS_PLAYWRIGHT_MODULE` for `RequirePlaywrightEnv`). If non-empty, validate/normalize the path (supporting both package directories and JS wrapper files such as `testdata/localhost-cookie.cjs`); if explicitly set to a missing path, fail loud via `t.Fatalf` rather than silently falling back.
    2. Otherwise, scan `filepath.SplitList(os.Getenv("NODE_PATH"))` (preserving POSIX `:` and Windows `;` parity). For each non-empty directory entry, check `<entry>/playwright` for `package.json` or `index.js` (`os.Stat` regular file). On the first match, resolve to an absolute path and export it via `t.Setenv("WS_PLAYWRIGHT_MODULE", resolved)` (and the primary named env var for `RequirePlaywrightEnv` if empty; superseded in scope by (4383), which exports after step 1 or step 2) so child Node scripts (`process.env.WS_PLAYWRIGHT_MODULE`) and `internal/wsdashboard/localhost_cookie_helper_test.go` receive it automatically.
    3. If neither explicit env nor `NODE_PATH` resolves Playwright:
       - If `os.Getenv("WS_ALLOW_PLAYWRIGHT_SKIP") == "1"` is explicitly set, call `t.Skip("Playwright unavailable (WS_ALLOW_PLAYWRIGHT_SKIP=1): set WS_PLAYWRIGHT_MODULE or include playwright in NODE_PATH")`.
       - Otherwise (default), fail loud via `t.Fatalf(...)` with an actionable message naming both `WS_PLAYWRIGHT_MODULE` and `NODE_PATH` (and noting `WS_ALLOW_PLAYWRIGHT_SKIP=1` for Node-only CI shards).
  - Wire `WS_ALLOW_PLAYWRIGHT_SKIP=1` in `.github/workflows/ws-mcp-ci.yml` (`test`, `lite`, `long-ubuntu`, `long-windows` jobs, where CI runs `-tags=heavy,browser` and `-tags=browser -short` with Node 24 only) and default `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` in `agents-plugin-tool/scripts/ci-test-shard.sh` only when `CI` is truthy (`CI` non-empty and not `"0"`/`"false"`), keeping local runs fail-loud by default.
  - Update `ai-docs/manuals/testing.md` (`## Browser tests`) to document `wstestutil.RequirePlaywright`, `NODE_PATH` fallback, default fail-loud behavior, and `WS_ALLOW_PLAYWRIGHT_SKIP=1`.
  - Add a static AST guard in `internal/wstestutil` (wired into `TestWindowsTestStaticGuards` or a dedicated `TestPlaywrightResolutionGuard` over `*_test.go`) preventing new raw `os.Getenv("WS_PLAYWRIGHT_MODULE")` / `CODE_BLOCK_PLAYWRIGHT_MODULE` / `WS_VIEWED_PERF_PLAYWRIGHT` + `t.Skip*` regressions.
  - *Rejected:*
    - `(4191)` Option B (keep `t.Skip` + docs only): allows manual `go test -tags browser` invocations to continue passing silently as `SKIP`/`ok` when `WS_PLAYWRIGHT_MODULE` is omitted or only `NODE_PATH` is set.
    - `(4191)` Option C (split `//go:build node` vs `//go:build browser` across ~507 files): unnecessary churn across `507` `//go:build` browser-tagged files (`471` in `internal/wsdashboard` [`470` `//go:build browser` + `1` `//go:build browser && timing`], `34` in `internal/wswhiteboard`, `1` in `internal/mcp`, `1` in `cmd/ws-mcp`; `internal/wstestutil` and `internal/frontendcontract` mention `//go:build browser` only in test fixture strings) without fixing `NODE_PATH` discovery or fail-loud safety.
- **(4380) Separate opt-in acceptance gates stay ahead of `RequirePlaywright`:** tests gated by their own opt-in env vars (`WS_CAMERA_LEGACY_BUNDLE`; `WS_VRM0_SAMPLE`/`WS_VRM1_SAMPLE` in `companion_scene_browser_test.go`; absolute `WS_HIRE_CAPTURE_SHOTS` in `session_hire_capture_browser_test.go`; `WS_SHADER_VISUAL_DIR` in `shader_pack_visual_test.go`) keep those opt-in skips before `wstestutil.RequirePlaywright(t)`, so unopted local runs skip the opt-in lane instead of failing loud. Cited: consequence of (4191)=a, which targets missing Playwright for default-lane tests, and of the existing `WS_CAMERA_LEGACY_BUNDLE` ordering constraint.
- **(4381) `WS_VIEWED_PERF_CHROMIUM` is optional; set-but-bad fails loud:** an unset `WS_VIEWED_PERF_CHROMIUM` is no gate: `testdata/viewed-performance.cjs` and `testdata/history-width.cjs` pass `executablePath: process.env.WS_VIEWED_PERF_CHROMIUM`, so `undefined` launches Playwright's default bundled Chromium (a missing browser cache then fails loud at `chromium.launch`). A set but non-absolute or missing path fails via `t.Fatalf` in both `viewed_performance_test.go` and `history_width_browser_test.go` regardless of `WS_ALLOW_PLAYWRIGHT_SKIP` (replacing `history_width_browser_test.go`'s `t.Skipf`), per the (4191)=a rule that an explicitly set bad path is a caller error.
  - *Rejected:* fail loud (or skip under `WS_ALLOW_PLAYWRIGHT_SKIP=1`) on an unset Chromium path - `NODE_PATH` cannot locate a Chromium executable, so it would break the `NODE_PATH`-only Verification goal of (4191)=a; treating unset as an opt-in skip would restore the silent skip (4191)=a rejected.
- **(4382) `wstestutil.LookupPlaywright(t testing.TB) (string, bool)` for Go tests that run mixed Node suites without a Go-side gate:** shares resolution steps 1-2 (including the `t.Setenv` export and fail-loud on an explicitly set bad path) but neither skips nor fails when unresolved. `TestUserCommandClientSuites` calls it before `runNodeTestSuite`, so `testdata/composer-usercmd-compact.test.cjs`'s Chromium cases (which decide `pwSkip` from `process.env.WS_PLAYWRIGHT_MODULE`) run whenever Playwright resolves, including `NODE_PATH`-only, while its pure-Node VM tests stay unblocked when it does not.
  - *Rejected:* leave the JS-level `pwSkip` silent and defer to `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown` - a `NODE_PATH`-only run would still silently skip the embedded Chromium cases, the one-level-down form of the no-run (4191)=a targets.
- **(4383) Env export and parallelism contract:** on any successful resolution (explicit env or `NODE_PATH`), the helpers `t.Setenv` `WS_PLAYWRIGHT_MODULE` and `envNames[0]` when currently empty (never overwriting a non-empty value such as the `localhost-cookie.cjs` wrapper), so `.cjs` scripts reading `WS_VIEWED_PERF_PLAYWRIGHT` never `require(undefined)`. Because `t.Setenv` panics under `t.Parallel()`, the helper doc comment and `testing.md` state that `RequirePlaywright*`/`LookupPlaywright` must not be called from parallel tests (relevant to `261214-refactor-mcp-short-test-diet-and-parallelism`, which adds `t.Parallel()` in `internal/mcp`).
- **(4384) Static guard scope:** the AST guard flags any function body (including closures) that both calls `os.Getenv` on `WS_PLAYWRIGHT_MODULE` / `CODE_BLOCK_PLAYWRIGHT_MODULE` / `WS_VIEWED_PERF_PLAYWRIGHT` and calls `t.Skip`/`t.Skipf`/`t.SkipNow`, catching both compound (`testing.Short() || os.Getenv(...) == ""`) and split forms. Same-function-body scope over same-`if`-statement scope - the latter misses split forms. JS-level `skip: !process.env.WS_PLAYWRIGHT_MODULE` gates are outside a Go AST guard's reach; `testing.md` names that limit.
- **Compatibility tier: T0 (transparent):**
  - Test helpers, static guards, CI script/workflow configuration, and `ai-docs/manuals/testing.md` only; zero production runtime, MCP wire, or on-disk store changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Required manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
- **Unified test wait & parity criteria (`rule.unified-test-wait-criteria`):**
  - All new or modified test files and helpers in `agents-plugin-tool` must pass `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `TestJSTestwaitRatchet` with zero new baseline entries.
  - `NODE_PATH` splitting MUST use `filepath.SplitList` (`;` on Windows, `:` on POSIX) and `filepath.Join`; unit tests MUST construct `NODE_PATH` with `string(os.PathListSeparator)`.
- **`TestMain` env scrubbing allowlists:**
  - `internal/wsdashboard/fixture_env_test.go` (`dashboardTestControlEnv`) already preserves `WS_PLAYWRIGHT_MODULE`, `WS_PLAYWRIGHT_REAL_MODULE`, and `WS_VIEWED_PERF_PLAYWRIGHT`; MUST add `"WS_ALLOW_PLAYWRIGHT_SKIP"`.
  - `cmd/ws-mcp/main_test.go` (`inheritedWSEnvExemptions`) scrubs `WS_*` before tests run (which forced `cmd/ws-mcp/companion_picker_browser_test.go` to capture `pickerPlaywrightModule` at package init); MUST exempt `"WS_PLAYWRIGHT_MODULE"` and `"WS_ALLOW_PLAYWRIGHT_SKIP"` in `inheritedWSEnvExemptions` (and update `TestScrubInheritedWSEnvPreservesTestWaitTimeout`), then call `wstestutil.RequirePlaywright(t)` inside `runPickerMounted`.
  - `internal/mcp/dashboard_history_waterfall_browser_test.go` (already appends `"WS_PLAYWRIGHT_MODULE"` in `init()`) / `internal/mcp/server_test.go` MUST also exempt `"WS_ALLOW_PLAYWRIGHT_SKIP"` in `inheritedWSEnvExemptions`.
- **Cookie wrapper & `HOME` isolation ordering (`internal/wsdashboard`):**
  - `registerLocalhostTestDaemon` (`internal/wsdashboard/localhost_cookie_helper_test.go`) wraps `WS_PLAYWRIGHT_MODULE` and `WS_VIEWED_PERF_PLAYWRIGHT` into `testdata/localhost-cookie.cjs` by saving `WS_PLAYWRIGHT_REAL_MODULE` and overwriting `WS_PLAYWRIGHT_MODULE`. Callers using `startPageFixture`, `startComposerFixture`, `startUserCommandFixture`, etc. MUST call `wstestutil.RequirePlaywright(t)` BEFORE starting the fixture so a `NODE_PATH`-resolved module is exported to `WS_PLAYWRIGHT_MODULE` before `registerLocalhostTestDaemon` wraps it. Conversely, `RequirePlaywright(t)` must NOT overwrite an already-set `WS_PLAYWRIGHT_MODULE` (e.g., `localhost-cookie.cjs`) when non-empty.
  - `internal/wsdashboard/digital_motion_browser_test.go` and `internal/wsdashboard/login_gate_browser_test.go` resolve Playwright and `PLAYWRIGHT_BROWSERS_PATH` BEFORE overwriting `HOME` with `t.TempDir()`. Keep `RequirePlaywright(t)` returning an absolute path and run it before `HOME` isolation.
- **Preserve `-short`, explicit opt-ins, and negative-control tests:**
  - Keep `if testing.Short() { t.Skip(...) }` BEFORE `wstestutil.RequirePlaywright(t)` in every test that currently honors `-short`; split compound `if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == ""` checks into a `-short` skip followed by `wstestutil.RequirePlaywright(t)`. Do not add `-short` skips to tests that do not currently have them.
  - Keep `WS_CAMERA_LEGACY_BUNDLE` opt-in skips before `wstestutil.RequirePlaywright(t)` in `capture_legacy_card_browser_test.go`, `capture_legacy_interrupt_browser_test.go`, and `capture_recovery_browser_test.go`; likewise split and keep the `WS_VRM0_SAMPLE`/`WS_VRM1_SAMPLE`, `WS_HIRE_CAPTURE_SHOTS`, and `WS_SHADER_VISUAL_DIR` opt-in skips before `wstestutil.RequirePlaywright(t)` (4380).
  - Keep `TestDaemonScreenshotTierBCredentialScopingIsolationAndRevocation` (`internal/wsdashboard/daemon_screenshot_browser_test.go`, which sets `t.Setenv("WS_PLAYWRIGHT_MODULE", "/nonexistent/test-only-playwright")` to test Tier B isolation) untouched.
  - Keep `TestUserCommandClientSuites` (`internal/wsdashboard/composer_usercmd_browser_test.go`, running pure-Node VM tests via `runNodeTestSuite` alongside optional Chromium cases in `testdata/composer-usercmd-compact.test.cjs`) running its Node VM suite without failing on missing Playwright: it calls `wstestutil.LookupPlaywright(t)` before `runNodeTestSuite` (4382), while `TestUserCommandBrowser` uses `wstestutil.RequirePlaywright(t)`.
- **CI contract lockstep:**
  - Changes to `agents-plugin-tool/scripts/ci-test-shard.sh` and `.github/workflows/ws-mcp-ci.yml` MUST keep `internal/wsrsrc/ci_contract_test.go` (`TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`, `TestCIPrepWiring`) and `scripts/test_ci_test_shard.py` 100% green.

## Prior Art

- `agents-plugin-tool/internal/wstestutil/wstestutil.go` and `wait.go` (`CanonicalTempDir`, `WaitContext`)
- `agents-plugin-tool/internal/wstestutil/ciparity_guard_test.go` (`TestWindowsTestStaticGuards`)
- `agents-plugin-tool/internal/wsdashboard/browser_tag_guard_test.go`, `internal/wswhiteboard/browser_tag_guard_test.go`, `internal/mcp/browser_tag_guard_test.go` (`TestBrowserTagGuard`)
- `agents-plugin-tool/internal/wsdashboard/localhost_cookie_helper_test.go` (`registerLocalhostTestDaemon`)

## Prior Decisions

- 261215-bug-testmain-scrub-env-isolation-leak (2026-12-15, Decisions): "Keep each package's filter rules inside its own helper... the internal/mcp helper must retain the WS_REGEN_* prefix carve-out" — bearing: constrains
- 261214-feat-js-ts-playwright-unified-test-timeout-and-guard (2026-12-14, Decisions): "Align with (3950), (3961), and (3963)... match Go's CI truthiness (CI unset, \"\", \"0\", or \"false\" case-insensitively -> Local; any other non-empty -> CI)" — bearing: constrains
- 261214-feat-unified-go-test-wait-criteria-and-static-guards (2026-12-14, Decisions): "(3953) Deterministic OS/CI-parity AST guards in TestWindowsTestStaticGuards... across *_test.go... direct node_modules / esbuild binary execution or existence requirements in default-buildable Go tests" — bearing: supports
- 261214-refactor-hot-package-test-wait-migration (2026-12-14, commit): "Slice 1 of 261214-refactor-hot-package-test-wait-migration... preserve WS_TEST_WAIT_TIMEOUT override and invalid-value fail-fast behavior across all six packages whose TestMain scrubs inherited WS_* variables" — bearing: constrains
- 261214-bug-v0558-ci-test-parity-and-windows-shards (2026-12-14, commit): "Prebuilt-bundle loading invariant: clean CI go-test shards download only assets/generated/*.mjs without frontend/node_modules" — bearing: constrains
- 261210-feat-preview-card-longpress-file-tracking (2026-12-11, Result): "All Go commands ran from agents-plugin-tool/ with every WS_*/WERKSCHAFT_* variable stripped (browser runs re-add only WS_PLAYWRIGHT_MODULE and PLAYWRIGHT_BROWSERS_PATH)." — bearing: constrains
- 261202-feat-ws-dashboard-loaf-swap-stream-perf (2026-12-03, Result): "Local Playwright Chromium (WS_PLAYWRIGHT_MODULE, PLAYWRIGHT_BROWSERS_PATH, WS_VIEWED_PERF_PLAYWRIGHT, WS_VIEWED_PERF_CHROMIUM): go test -count=1 -v -run 'TestHistoryItemTextWidthBrowser|TestViewedPerformanceBrowser'" — bearing: constrains
- 261202-refactor-ws-dashboard-board-viewport-controller (2026-12-03, commit): "Browser runners skip without WS_PLAYWRIGHT_MODULE; recorded in Result as not run" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wstestutil/, internal/wsdashboard/, internal/wswhiteboard/, internal/mcp/, cmd/ws-mcp/, internal/wsrsrc/ci_contract_test.go, scripts/ci-test-shard.sh, scripts/test_ci_test_shard.py, .github/workflows/ws-mcp-ci.yml, ai-docs/manuals/testing.md |
| scope.surface | cross-module | exports wstestutil.RequirePlaywright, wstestutil.RequirePlaywrightEnv, and wstestutil.LookupPlaywright for internal/wsdashboard, internal/wswhiteboard, internal/mcp, cmd/ws-mcp, plus CI WS_ALLOW_PLAYWRIGHT_SKIP contract |
| scope.new_public_symbol | yes | wstestutil.RequirePlaywright, wstestutil.RequirePlaywrightEnv, and wstestutil.LookupPlaywright |
| scope.new_type_contract | yes | RequirePlaywright / RequirePlaywrightEnv / LookupPlaywright resolution order, NODE_PATH fallback, t.Setenv export, fail-loud vs WS_ALLOW_PLAYWRIGHT_SKIP=1 contract |
| scope.test_surface | new-files | new internal/wstestutil/playwright.go, playwright_test.go, playwright_guard_test.go plus edits to existing *_test.go, ci_contract_test.go, and test_ci_test_shard.py |
| complexity.reuse_points | confirmed | internal/wstestutil/ciparity_guard_test.go (TestWindowsTestStaticGuards), internal/wsdashboard/localhost_cookie_helper_test.go (registerLocalhostTestDaemon), fixture_env_test.go, cmd/ws-mcp/main_test.go, internal/mcp/server_test.go, internal/wsrsrc/ci_contract_test.go |
| complexity.side_effect_risk | moderate | touches 338 //go:build browser guard sites, TestMain env allowlists in 3 packages, t.Setenv export ordering before cookie wrapper and HOME isolation, and CI workflow/shard scripts |
| risk.correctness | moderate | filepath.SplitList NODE_PATH parsing, t.Setenv before registerLocalhostTestDaemon and HOME isolation, and preserving -short and opt-in env skips before RequirePlaywright |
| risk.fit | moderate | must preserve TestBrowserTagGuard needle rules in internal/mcp and internal/wswhiteboard, TestTestwaitRatchet, TestWindowsTestStaticGuards, TestJSTestwaitRatchet, and ci_contract_test.go |
| risk.test | high | changes default skip vs fail-loud behavior across 338 browser sites, adds module-wide AST guard, and modifies CI shard script and workflow checked by TestCITestShardSelection and TestCIPrepWiring |
| risk.security_or_contract | low | T0 test helpers, static guards, CI configuration, and testing.md only; zero production runtime, MCP wire, or on-disk store changes |

## Phases

### Phase 1: Centralize `wstestutil.RequirePlaywright`, Migrate `//go:build browser` Sites, Wire CI Opt-In, and Add Guard

#### Goals

1. **Add `wstestutil.RequirePlaywright` and `RequirePlaywrightEnv` (`internal/wstestutil/playwright.go` + `playwright_test.go`):**
   - Implement `RequirePlaywright(t testing.TB) string` and `RequirePlaywrightEnv(t testing.TB, envNames ...string) string` in `package wstestutil` (no build tag so both `browser`-tagged and unit tests compile against it).
   - Resolution order:
     1. Inspect `envNames...` (if any) then `WS_PLAYWRIGHT_MODULE`. When an env var is non-empty, verify it resolves on disk (`os.Stat` after `filepath.Abs` if relative) and return the normalized absolute path; if explicitly set to a nonexistent path, fail loud with `t.Fatalf` regardless of `WS_ALLOW_PLAYWRIGHT_SKIP` (an explicit bad path is a caller error; the skip opt-in applies only in step 3).
     2. Otherwise, scan `filepath.SplitList(os.Getenv("NODE_PATH"))` for `<dir>/playwright` containing `package.json` or `index.js`. On match, convert to absolute path and return `resolved`.
     - Export (4383): after step 1 or step 2 succeeds, `t.Setenv` `WS_PLAYWRIGHT_MODULE` and `envNames[0]` (if provided) to `resolved` only when each is currently empty.
     3. If still unresolved: if `strings.TrimSpace(os.Getenv("WS_ALLOW_PLAYWRIGHT_SKIP")) == "1"`, call `t.Skip("Playwright unavailable (WS_ALLOW_PLAYWRIGHT_SKIP=1): set WS_PLAYWRIGHT_MODULE or include playwright in NODE_PATH")`; otherwise call `t.Fatalf(...)` naming `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, and `WS_ALLOW_PLAYWRIGHT_SKIP=1`.
   - Add `LookupPlaywright(t testing.TB) (string, bool)` (4382) sharing steps 1-2 and the export; it returns `("", false)` instead of skipping or failing when unresolved. Document on all three helpers that they must not run under `t.Parallel()` (4383).
   - Add thorough unit tests in `internal/wstestutil/playwright_test.go` (testing `LookupPlaywright` non-failing miss, `envNames[0]` export when resolved from `WS_PLAYWRIGHT_MODULE`,  `WS_PLAYWRIGHT_MODULE` precedence, bad explicit path failure, `NODE_PATH` resolution across `os.PathListSeparator` lists with invalid/empty entries skipped, `t.Setenv("WS_PLAYWRIGHT_MODULE", ...)` export, `RequirePlaywrightEnv` custom override e.g. `CODE_BLOCK_PLAYWRIGHT_MODULE`, `WS_ALLOW_PLAYWRIGHT_SKIP=1` skip, and default `t.Fatalf` fail-loud).

2. **Migrate all `//go:build browser` Playwright sites and `TestMain` exemptions:**
   - `internal/wsdashboard`:
     - Update `fixture_env_test.go` (`dashboardTestControlEnv`) to preserve `"WS_ALLOW_PLAYWRIGHT_SKIP"`.
     - Update shared helpers `runSnapDeckBrowserSuite` (`board_snap_deck_browser_test.go`), `startTicketMapBrowser` (`ticketmap_browser_test.go`), and `startCompanionVrmBrowserFixture` (`companion_vrm_studio_browser_test.go`).
     - Replace all remaining direct `os.Getenv("WS_PLAYWRIGHT_MODULE")` + `t.Skip` checks (and `WS_CAMERA_LEGACY_BUNDLE` follow-up checks in `capture_legacy_card_browser_test.go`, `capture_legacy_interrupt_browser_test.go`, `capture_recovery_browser_test.go`, plus `digital_motion_browser_test.go` and `login_gate_browser_test.go`) with `wstestutil.RequirePlaywright(t)` (splitting compound `testing.Short() || ...` conditions and keeping `RequirePlaywright(t)` before `startPageFixture`/`startComposerFixture`/`HOME` isolation).
     - Update `TestUserCommandClientSuites` to call `wstestutil.LookupPlaywright(t)` before its `runNodeTestSuite` calls (4382).
     - Leave `daemon_screenshot_browser_test.go`'s negative-control `t.Setenv("WS_PLAYWRIGHT_MODULE", "/nonexistent/test-only-playwright")` untouched.
   - `internal/wswhiteboard`:
     - Replace all `31` `WS_PLAYWRIGHT_MODULE`-only + `t.Skip` sites across `29` files (including `dogfood_browser_test.go`; `topic_header_hover_browser_test.go#L17,#L50` and `reply_pair_browser_test.go#L50,#L216` have `2` sites each) with `wstestutil.RequirePlaywright(t)`.
     - Update `code_blocks_browser_test.go` and `markdown_diff_browser_test.go` to call `wstestutil.RequirePlaywrightEnv(t, "CODE_BLOCK_PLAYWRIGHT_MODULE")` (preserving `CODE_BLOCK_PLAYWRIGHT_MODULE` override while adding `WS_PLAYWRIGHT_MODULE` + `NODE_PATH` fallback and fail-loud).
     - Update `viewed_performance_test.go` and `history_width_browser_test.go` to resolve `WS_VIEWED_PERF_PLAYWRIGHT` via `wstestutil.RequirePlaywrightEnv(t, "WS_VIEWED_PERF_PLAYWRIGHT")` (exporting `WS_VIEWED_PERF_PLAYWRIGHT` via `t.Setenv` for their `.cjs` scripts) and make `WS_VIEWED_PERF_CHROMIUM` optional per (4381): unset passes through so the `.cjs` uses Playwright's default Chromium; set but non-absolute or missing fails via `t.Fatalf` in both files (replacing `history_width_browser_test.go`'s `t.Skipf`). Update the `viewed_performance_test.go` doc comment ("Opt in with cached, explicit paths") to match.
   - `cmd/ws-mcp`:
     - Add `"WS_PLAYWRIGHT_MODULE"` and `"WS_ALLOW_PLAYWRIGHT_SKIP"` to `inheritedWSEnvExemptions` in `cmd/ws-mcp/main_test.go` (updating `TestScrubInheritedWSEnvPreservesTestWaitTimeout`).
     - Update `cmd/ws-mcp/companion_picker_browser_test.go` (`runPickerMounted`) to call `wstestutil.RequirePlaywright(t)` directly instead of package-init `pickerPlaywrightModule`.
   - `internal/mcp`:
     - Exempt `"WS_ALLOW_PLAYWRIGHT_SKIP"` in `inheritedWSEnvExemptions` (`internal/mcp/server_test.go` or `dashboard_history_waterfall_browser_test.go`) and replace `os.Getenv("WS_PLAYWRIGHT_MODULE")` + `t.Skip` in `dashboard_history_waterfall_browser_test.go` with `wstestutil.RequirePlaywright(t)`.

3. **Wire CI opt-in, contract tests, static regression guard, and `testing.md`:**
   - `.github/workflows/ws-mcp-ci.yml`: add `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` to `test`, `lite`, `long-ubuntu`, and `long-windows`.
   - `agents-plugin-tool/scripts/ci-test-shard.sh`: when `CI` is truthy (`[[ -n "${CI:-}" && "${CI}" != "0" && "${CI}" != "false" ]]`), export `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` so CI shards skip gracefully while local non-CI runs fail loud unless explicitly opted in.
   - `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (and `scripts/test_ci_test_shard.py`): assert `WS_ALLOW_PLAYWRIGHT_SKIP` CI contract in `ws-mcp-ci.yml` and `ci-test-shard.sh`, keeping `TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`, and `TestCIPrepWiring` green.
   - `agents-plugin-tool/internal/wstestutil`: add a static AST guard (in `ciparity_guard_test.go` under `TestWindowsTestStaticGuards` or `playwright_guard_test.go` `TestPlaywrightResolutionGuard`) rejecting raw `os.Getenv("WS_PLAYWRIGHT_MODULE")` / `CODE_BLOCK_PLAYWRIGHT_MODULE` / `WS_VIEWED_PERF_PLAYWRIGHT` combined with `t.Skip*` in the same function body (4384) across all `*_test.go` files (exempting only `wstestutil`, `browser_tag_guard_test.go`, and `localhost_cookie_helper_test.go`), with positive/negative AST fixture tests.
   - `ai-docs/manuals/testing.md` (`## Browser tests`): replace the outdated note that an unset `WS_PLAYWRIGHT_MODULE` silently skips; document `wstestutil.RequirePlaywright(t)`, `WS_PLAYWRIGHT_MODULE` -> `NODE_PATH` resolution, default fail-loud behavior, `WS_ALLOW_PLAYWRIGHT_SKIP=1` CI opt-in, `LookupPlaywright` for mixed Node suites, the no-`t.Parallel()` rule (4383), and the guard's Go-only reach (4384).

#### Verification

- **All browser-tagged packages compile:**
  - `cd agents-plugin-tool && go test -tags=heavy,browser -run '^$' ./...` exits `0`.
- **Unit, CI contract, and static guards pass:**
  - `cd agents-plugin-tool && go test -count=1 ./internal/wstestutil/... ./internal/wsrsrc/... ./internal/frontendcontract/...` passes (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestPlaywrightResolutionGuard`, `TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`, `TestCIPrepWiring`, `TestJSTestwaitRatchet`).
  - `python3 -m unittest discover -s agents-plugin-tool/scripts -p 'test_ci_test_shard.py' -v` passes.
- **Default fail-loud vs `WS_ALLOW_PLAYWRIGHT_SKIP=1` vs `NODE_PATH` fallback:**
  - With `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, and `WS_ALLOW_PLAYWRIGHT_SKIP` unset: `go test -tags browser ./internal/wsdashboard -run '^TestTicketMapGraphBrowser$'` fails non-zero with a message naming both `WS_PLAYWRIGHT_MODULE` and `NODE_PATH`.
  - With `WS_ALLOW_PLAYWRIGHT_SKIP=1` and no Playwright: `go test -tags browser ./internal/wsdashboard -run '^TestTicketMapGraphBrowser$'` skips (`SKIP`, exit `0`), and `go test -tags=browser -short ./internal/wsdashboard ./internal/wswhiteboard ./internal/mcp ./cmd/ws-mcp` passes.
  - With `WS_PLAYWRIGHT_MODULE` unset and `NODE_PATH` set to a local Playwright `node_modules` directory (plus cached Chromium): targeted runs across each migrated package (`internal/wsdashboard`, `internal/wswhiteboard`, `internal/mcp`, `cmd/ws-mcp`) execute and pass without `SKIP`, including `TestViewedPerformanceBrowser` and `TestHistoryItemTextWidthBrowser` with `WS_VIEWED_PERF_*` unset, and `TestUserCommandClientSuites` with its Chromium cases executing (`go test -v` / node:test output shows no `pwSkip` skips).

### Result (555f30eae7df) - 2026-12-15

Centralized Playwright discovery in `wstestutil.RequirePlaywright`, `RequirePlaywrightEnv` and `LookupPlaywright`. Migrated 338 guards across 301 files and the mixed Node suite. Explicit overrides take precedence over `NODE_PATH`. Resolution preserves wrappers and exports missing names before fixture setup. Independent opt-ins and short gates keep their ordering. Only a missing module permits `WS_ALLOW_PLAYWRIGHT_SKIP=1`. Invalid paths, failed imports and required Chromium launch failures remain fatal. Node-only CI jobs opt in explicitly. The Go AST guard covers same-function environment reads and skips on any receiver. Updated the testing manual. Compatibility remains T0 with no production changes.

Base controls at `a3adf2a1146d` reproduced four browser fixture failures. The five-file delta `24c8bf8ecc4c..555f30eae7df` selects and verifies actual shell themes, checks scrim composition, binds the ticket map's shell services, excludes only the main frame's exact pill telemetry GET from graph traffic, selects All before revealing closed topics, and loads the production layout scheduler before the instrumented stream. Lead reviews `35c5d25a` at `24c8bf8ecc4c` and `1a7077ee` at `555f30eae7df` were clean after repairs.

#### Verification and follow-up

- `go test -tags=heavy,browser -run '^$' ./...`, the full wstestutil, wsrsrc and frontendcontract package tests, focused browser-tagged short race tests across six packages, and `GOOS=windows go vet ./...` passed. The final fixture delta passed `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestPlaywrightResolutionGuard`, `TestJSTestwaitRatchet` and `git diff --check`. No baseline additions. CI contracts passed and all 27 Python shard tests passed on rerun after one watchdog timeout. Zero verification warnings.
- `TestTicketMapGraphBrowser` failed with both discovery names when the module was absent and skipped only with explicit opt-in. Invalid overrides still failed with opt-in and a valid fallback. Both viewed tests rejected relative or missing explicit Chromium paths. Without a module the mixed suite ran its Node cases and skipped three Chromium cases.
- With only `NODE_PATH` for discovery and cached Chromium, `TestTicketMapGraphBrowser`, `TestShellVanishBrowser` (dark and light), `TestUserCommandClientSuites` (zero Node skips), `TestHistoryItemTextWidthBrowser`, `TestCodeBlocksBrowser`, `TestDashboardHistoryWaterfallBrowser` (five closed topics returned with `tail=50`), `TestCompanionPickerMountedSelection` and `TestCompanionPickerMountedAcceptedOutcomes` passed across all four packages. Optional WebKit was unavailable. All seven `TestPlaywrightSubprocessFailure` cases passed with both direct discovery and an explicit cookie wrapper.
- With `WS_ALLOW_PLAYWRIGHT_SKIP=1` and `-tags=browser -short`, cmd/ws-mcp passed. Three packages hit Go's default 10-minute limit. With `-timeout 40m`, wswhiteboard and mcp passed. The dashboard suite had one failure under load in the unchanged `TestLockRoutesFallbackFenceAndQueuedCancel` at `lock_routes_test.go:548` (409 after fencing, expected 503). It passed in isolation and again 5/5. The lead retained the suspected ordering race for follow-up and stopped a redundant full rerun.
- `TestViewedPerformanceBrowser` still fails. The base script omitted the scheduler and failed before measurement. With that dependency supplied, both the base probe and the retained test recorded three initial captures against a limit of two and one settled panel resize frame against zero. The lead approved separate performance investigation. Both budgets remain enforced.
