---
title: 브라우저·Playwright 로컬 스윕 전용 레인 신설, 스킵 가시화 및 GHA CI 단계적 도입
related:
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: related only; wait-ratchet and flake burndown, separate from coverage gates
  261213-chore-wire-pure-node-dashboard-tests-into-verify: related only; overlapping test set, may retire Node-only wrappers that carry the browser tag
  261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown: related only; owns browser subprocess timeout literals
  261215-refactor-browser-playwright-helper-and-fail-loud: predecessor (done); introduced RequirePlaywright and WS_ALLOW_PLAYWRIGHT_SKIP
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 480defb1e62050f5
sage-review-completeness-reviewed: 480defb1e62050f5
promoted: 2026-12-26
---

# Dedicated local browser/Playwright sweep lane, loud skip visibility, and staged GHA CI adoption

## Background

Playwright browser tests run in no automatic gate today. A skipped run looks
like a passing run, so a broken browser test can ship.

Two independent skips cause this:

1. **Local `full-suite:`.** `AGENTS.md` (`full-suite: ai-docs/manuals/testing.md`)
   points at the manual's `## Commands and lanes`, which runs only `lite`
   shards. `agents-plugin-tool/scripts/ci-test-shard.sh` maps `lite` to
   `-tags=browser -short`, and the manual's commands also set
   `WS_ALLOW_PLAYWRIGHT_SKIP=1`. Every `testing.Short()`-guarded browser test
   is skipped.
2. **Hosted GHA CI.** The matrix `test` job in
   `.github/workflows/ws-mcp-ci.yml` runs full selectors (no `-short`) but sets
   `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` and installs no Playwright or Chromium. The
   `lite` job runs `lite all`.

Inventory at `c49ad8b8a1` (grep over `agents-plugin-tool/`):

| Package | `browser`-tagged test files | `testing.Short()` sites in those files |
|---|---|---|
| `internal/wsdashboard` | 505 | 659 |
| `internal/wswhiteboard` | 36 | 35 |
| `cmd/ws-mcp` | 3 | 2 |
| `internal/wsagent` | 2 | 0 |
| `internal/mcp` | 1 | 1 |
| `internal/wspiruntime` | 1 | 0 |
| Total | 548 (545 `browser`, 3 `browser && timing`) | 697 |

Those files hold 370 `RequirePlaywright` / `RequirePlaywrightEnv` /
`LookupPlaywright` call sites.

CI log evidence: GHA run `51557965751` (2026-12-24T09:41:58Z,
`release/0.56.2`, `c2be2aeadc`, 29 full Go matrix jobs). Seven of the nine
`wsdashboard` shards, on both `ubuntu-latest` and `windows-latest`, logged
`Playwright unavailable (WS_ALLOW_PLAYWRIGHT_SKIP=1): set WS_PLAYWRIGHT_MODULE
or include playwright in NODE_PATH` with `--- SKIP: Test...Browser (0.00s)`
(45 such skips; examples: jobs `159348674621`, `159348674627`, `159348674810`,
`159348674859`). Those seven shards failed. The two that passed
(`159348674693`, `159348674785`) show no skip line, which fits the runner
filtering `---` lines from successful output (see Constraints) and does not
show that their browser tests ran.

Escaped regression: `TestGalleryLaunchBrowser`
(`agents-plugin-tool/internal/wsdashboard/gallery_browser_test.go`, lines
210-231) has a fixture defect (missing `DaemonOptions.Config`), attributed to
`2e39ade7f3` (2026-12-18); the live daemon is unaffected. That commit is
contained in `v0.55.12`, `v0.56.0` through `v0.56.2`, and `v0.57.0-canary.1`,
all of which shipped without the failure being seen. The fixture fix is
`3106e0130b`, merged to `develop` in `3acd7868d8` (after this branch's base); it
measured that one test at 293.85s under `exec.locked`, and the test times out
unlocked under heavy host load.

## Decisions

- **(7748)=a — staged adoption, local sweep lane first.** Owner-confirmed on WB
  `browser-playwright-coverage-gap-261226` (2026-12-26 11:43Z). Add a dedicated
  local sweep browser lane (`-tags=heavy,browser`, no `-short`, Playwright
  required without `WS_ALLOW_PLAYWRIGHT_SKIP=1`, sharded, scoped to UI/MCP
  packages). Measure real wall-clock runtime and burn down or ticket latent
  reds in a report-only baseline first, then promote it to a blocking local
  sweep step, then adopt Chromium in GHA CI as a subsequent phase.
  - Rejected (b): GHA CI / release gate only — feedback is delayed until PR or
    release.
  - Rejected (c): curated smoke subset only — regressions outside the smoke set
    wait until release.
  - Rejected (d): visibility only, with no automatic Chromium execution.
- **Report-only baseline before blocking** (lead coordination guardrail). The
  first run is headless Chromium on the Home Mac under `exec.locked`, measuring
  wall-clock time and identifying latent reds and flakes, so that landing the
  lane does not block every merge claim at the next sweep.
- **Loud skip visibility in all lanes**, including `lite` and CI: whenever
  `-short` or `WS_ALLOW_PLAYWRIGHT_SKIP=1` skips browser tests, the shard
  runner or sweep report states how many were skipped. No silent zero-run.
- **Two known tests are exercised, not repaired, here.** `TestGalleryLaunchBrowser`
  was fixed separately by Home Main (`3106e0130b`, on `develop`), and
  `TestSceneryPortalBrowser` is owned by Art. The lane runs and reports both.
- **(9360) Lane selector.** Add `browser` as a leading modifier like `lite`
  (`ci-test-shard.sh browser <package> [I N]`), accepting only the lane's packages,
  and add a `wswhiteboard` selector. It reuses package selection, `I N` and
  batching.
  - Rejected: a standalone `browser-sweep` mode.
- **(9361) Skip counting.** Count top-level `--- SKIP` results from the retained
  shard logs (`packages.log`, `batch-*.log`), attribute each to a browser-tagged
  file by its `<file>_test.go:<line>:` site, and print
  `[ci-test-shard] browser skips: total=N short=N playwright=N other=N` on stderr
  for pass and fail. `playwright` matches the helper's `Playwright unavailable`
  message. `short` applies only in a `-short` lane, when the logged site sits under a
  guard that calls `testing.Short()`, even if that guard also tests something else;
  guard messages do not mention short mode, so text matching is not enough.
  Everything else is `other`. When no per-test record exists (whole-package run with
  retries off), print `unknown`, never `0`.
  - Rejected: parsing console output, which drops skips on success, or a static
    count, which cannot see runtime skips.
- **(9362) Lane content.** Run only browser-tagged tests, selected as the
  `heavy,browser` test inventory minus the `heavy` inventory, in the five
  packages listed in Phase 1. `internal/wspiruntime` stays out: its six tests need
  only Node. The three `browser && timing` files also stay out, because the lane does
  not set the `timing` tag.
  - Rejected: running whole packages, which repeats non-browser tests CI already
    runs.
- **(9363) Baseline shape.** `wsdashboard` split 4 ways and one shard for each other
  package, run one at a time with `WS_SHARD_DEADLINE_SEC=2400` and
  `-timeout 30m`. The split is an estimate from the documented 45-60 minutes;
  Phase 2 recalibrates it.
  - Rejected: the 8m/840s defaults, because several tests allow 8 minutes or more
    each.
- **(9364) Fail-loud preflight.** The lane forces `WS_ALLOW_PLAYWRIGHT_SKIP=0` and
  `WS_REQUIRE_FRONTEND_BUILD=1`. Before any test it resolves Playwright
  (`WS_PLAYWRIGHT_MODULE`, then `NODE_PATH`), launches headless Chromium once and
  exits nonzero on failure. The `preview-pdf.browser.cjs` launch gets explicit
  mock-keychain flags before it runs on the Home Mac.
  - Rejected: relying on each test's helper; `LookupPlaywright` callers and
    `node not installed` skips stay silent.
- **(9366) Baseline retries.** Run the baseline with `WS_TEST_MAX_RETRIES=1` and list
  recovered flakes. One retry separates a flake from a reproducible red.
  - Rejected: `0`, which cannot separate them, and the default `5`, which can
    repeat a multi-minute red six times.
- **(9367) Composite gate excluded.** The lane leaves out
  `TestCompositeAccumulationBudgetBrowser` and names the exclusion in its output.
  - Rejected: running it in the lane; the manual reserves it for exclusive
    25-minute runs, and its frame budget is load-sensitive.
- **(9368) Phase 3 runners** (Owner WB (7749)=a, 2026-12-26). A dedicated
  Ubuntu-only sharded browser job runs Chromium. The existing Ubuntu and Windows
  matrix jobs keep skipping, with a visible count. Windows-only browser bugs stay
  unseen in CI.
  - Rejected (b): installing Chromium in the existing Ubuntu and Windows matrix
    jobs; the 840s shards would need resizing on both systems.
- **(9369) Phase 2 allow-list** (Owner WB (7750)=a, 2026-12-26). It may excuse any
  baseline red that has an open tracking ticket. Listed tests still run and are
  reported, each entry names a ticket stem, and an entry whose ticket is closed
  fails the lane.
  - Rejected (b): allowing only tests waiting on Art or a third party; blocking
    might start much later.

## Constraints

- **Lockstep contract.** `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`
  pins lane flags (`TestCITestShardSelection`), the lite job's `lite all` and
  race step, `shard_budget=840` with `-timeout 8m`
  (`TestCIWaitBudgetTimeoutAlignment`), and `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` in
  the `test`, `lite`, `long-ubuntu` and `long-windows` jobs
  (`TestCIPlaywrightSkipWiring`). Change it together with `ci-test-shard.sh`,
  `ws-mcp-ci.yml` and `ai-docs/manuals/testing.md`.
- **Skip resolution.** `agents-plugin-tool/internal/wstestutil/playwright.go`
  resolves `WS_PLAYWRIGHT_MODULE`, then `NODE_PATH`. `RequirePlaywright` skips
  when `WS_ALLOW_PLAYWRIGHT_SKIP=1` and otherwise calls `t.Fatal`.
  `LookupPlaywright` returns `("", false)` with neither, so "unset the skip
  variable" alone does not make every caller fail loud.
- **CI default re-enables skipping.** `ci-test-shard.sh` runs
  `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` when `CI` is
  truthy, so an unset *or empty* value becomes `1` there.
- **Skips are not visible in runner output today.** With retries enabled, a
  successful phase strips `---` and indented lines before printing; with
  `WS_TEST_MAX_RETRIES=0`, non-verbose `go test` prints no `--- SKIP` lines.
  Counting cannot rely on console output of the current invocation.
- **Retries.** `WS_TEST_MAX_RETRIES` defaults to `5`, which turns a flake that
  passes on retry into a green shard with a "recovered flake" line.
- **Keep the `browser` build tags.** `TestWindowsTestStaticGuards` flags Node
  tooling in a default-buildable test that has neither the tag nor a skip for a
  missing tool.
- **More lockstep pins.** `scripts/test_ci_test_shard.py` and
  `TestCITestShardSelection` both require `verify` to print exactly two lines
  (`OK: full:`, `OK: lite:`), and `test_playwright_skip_ci_opt_in` pins the CI
  skip default. The Go contract test drops only output lines that start with
  `[ci-test-shard]`, and `-list` / `verify` stdout must carry no such line.
- **Selector gap.** `internal/wswhiteboard` and `internal/wspiruntime` have no
  selector of their own; both run inside `rest`.
- **Existing budgets are too small for some browser tests.** Batches use
  `-timeout 8m` in an `840s` shard. Many browser tests allow their subprocess 8
  minutes or more: `board_json_metrics_browser_test.go` 35m,
  `composite_budget_browser_test.go` 20m, `companion_scene_browser_test.go` 12m,
  `panel_header_rows_browser_test.go` 10m. A caller's later `-timeout` overrides
  the default. `ai-docs/manuals/testing.md` puts an unfiltered browser run at
  45-60 minutes with known environment-broken tests.
- **Composite gate.** `TestCompositeAccumulationBudgetBrowser` is documented as
  run only for tickets verifying that budget, with `exclusive: true` and
  `-timeout 25m`. It has no opt-in guard, so a lane without `-short` starts it.
- **Full Chromium.** `testdata/preview-pdf.browser.cjs` launches
  `channel: 'chromium'` headless and never falls back to
  `chrome-headless-shell`, so a headless-shell-only install fails that test.
- **Hosted CI pins for Phase 3.** `TestCIPrepWiring` fixes the job set that runs
  `ci-test-shard.sh` and rejects `cache:`, `run: npm ` and frontend builds in
  those jobs. `verdict` must list every job in `needs`. `ai-docs/ship/ws.md`
  limits a CI cycle to 30 minutes.
- **(9365) Out of scope:** counting non-browser `heavy` and `-short` skips. CI's full
  matrix already runs those tests without `-short`.
- **Per-ticket rule stays.** `ai-docs/manuals/testing.md` forbids unfiltered
  browser runs per ticket. The lane is a sweep step, not worker verification.
- **Keep routine `lite all` fast:** do not drop `-short` from `lite` and do not
  delete the `testing.Short()` guards.
- **Opt-ins stay opt-in:** windowed Electron (`WS_ELECTRON_ACCEPTANCE`) and
  external-asset or capture variables (`WS_VRM0_SAMPLE`, `WS_VRM1_SAMPLE`,
  `WS_SHADER_VISUAL_DIR`, `WS_HIRE_CAPTURE_SHOTS`, and similar). Never open a
  windowed Electron or headful browser on the Home Mac.
- **Headless environment:** `NODE_PATH`, `WS_PLAYWRIGHT_MODULE`,
  `PLAYWRIGHT_BROWSERS_PATH` and `WS_REQUIRE_FRONTEND_BUILD=1`. Prefer
  `chrome-headless-shell`; never launch headful Chrome without mock-keychain
  flags.
- **Compatibility: T0** against v0.56.2 — CI, test harness and manual only; no
  runtime protocol or store change.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Art

- `ci-test-shard.sh` full selectors already use `-tags=heavy,browser` without
  `-short`, with per-test sharding (`wsdashboard`, `ws-mcp`, `mcp`, `wsagent`)
  and `verify` partition checks.
- `scripts/ci_go_retry.py` already runs `go test -json` when retries are
  enabled and writes decoded output to `packages.log`.
- Batched shards always add `-test.v`, so `batch-*.log` keeps `--- SKIP` lines and
  the skip's `<file>_test.go:<line>:` site even with retries off.

## Prior Decisions

- b21797e78c (2026-11-30, commit): "Guard real builds, browser and subprocess fixtures before setup while retaining pure units, in-memory routes and serialization coverage." — bearing: constrains
- 4ba13181ab (2026-12-10, commit): "Full selectors use heavy,browser and lite uses browser with -short for discovery, execution, batched compilation and verify." — bearing: supports
- aadf857d73 (2026-12-11, commit): "Every clearing stamp requires complete reviewer coverage and a passing suite at its end SHA." — bearing: constrains
- f8f3641bc3 (2026-12-14, commit): "Update ai-docs/manuals/testing.md step 5 to run the verified gap-free sharded lite selectors" — bearing: constrains
- 261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown (2026-12-14, Constraints): "never via unfiltered all-browser sweeps in one lock" — bearing: constrains
- 261215-refactor-browser-playwright-helper-and-fail-loud (2026-12-15, commit 76e02bd9c5): "Wire the four Go jobs and default the skip only for truthy CI, preserving nonempty overrides" — bearing: constrains
- 261216-feat-ci-flaky-test-auto-retry (2026-12-16, commit d78776f52b): "zero retries preserves direct execution" — bearing: constrains
- 261226-bug-ws-exec-gotmpdir-inside-protected-cache (2026-12-26, commit bba06548eb): "Sweep-only: scripts/ci-test-shard.sh and CI unchanged" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | ci-test-shard.sh, test_ci_test_shard.py, ci_contract_test.go, testing.md, ws-mcp-ci.yml |
| scope.surface | cross-module | shard script selector consumed by CI workflow, contract tests and the review sweep |
| scope.new_public_symbol | no | no exported Go symbol; one new shard-script selector |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | internal/wsrsrc/ci_contract_test.go, scripts/test_ci_test_shard.py |
| complexity.reuse_points | confirmed | lite modifier, run_test_batches, list_pkg_tests, ci_go_retry.py decoded logs |
| complexity.side_effect_risk | moderate | Phase 2 makes the lane block every review-sweep clearing stamp |
| risk.correctness | moderate | skip classification and fail-loud preflight must not report a false zero |
| risk.fit | moderate | argv, verify output and workflow text are pinned by two test suites |
| risk.test | high | 45-60 minute browser set, load-sensitive tests, known environment-broken reds |
| risk.security_or_contract | moderate | Phase 3 edits the workflow whose verdict job gates releases |

## Phases

### Phase 1: Loud skip reporting and report-only local browser sweep lane with baseline

- Add the skipped-browser-test summary line (9361) to every `ci-test-shard.sh`
  test-running lane, including `lite` and CI, on pass and fail.
  The composite gate's short-mode skips are logged outside their `testing.Short()`
  guard and count as `other`; the total stays correct.
- Add the `browser` modifier and the `wswhiteboard` selector (9360):
  `-tags=heavy,browser`, no `-short`, scoped to the browser-tagged tests (9362) of
  `internal/wsdashboard`, `internal/wswhiteboard`, `cmd/ws-mcp`, `internal/mcp` and
  `internal/wsagent`, minus the composite gate (9367).
- Add the fail-loud preflight and the `preview-pdf.browser.cjs` mock-keychain flags
  (9364).
- Document the lane in `ai-docs/manuals/testing.md` as **report-only**, outside the
  ordered review-sweep full-suite block, because a sweep runs every step in that
  block. A red is recorded and does not block a clearing stamp. Update `ci_contract_test.go` and
  `scripts/test_ci_test_shard.py` in lockstep.
- Run the measured headless baseline on the Home Mac under `exec.locked`, one lock
  per shard, with the (9363) shape and (9366) retries. Record exact wall-clock
  runtime per shard and enumerate every latent red and recovered flake. If a shard hits
  a test timeout or its deadline, split it further or raise its limits and rerun until
  every selected test has a result; a test that never finishes is listed as a red, and
  tests that did not run are listed separately from reds. File or
  hand off a ticket for each red outside this ticket, including
  `TestSceneryPortalBrowser` if it still fails.

Verification:

- `lite` output states a skipped-browser-test count, on a passing run as well
  as a failing one; a run without per-test records prints `unknown`.
- With Playwright unresolvable, or Chromium unable to launch, the browser lane
  exits nonzero before running any test.
- The lane's shards for a package cover the (9362) selection exactly once, except the
  named composite exclusion.
- `TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`,
  `TestCIPlaywrightSkipWiring` and `scripts/test_ci_test_shard.py` pass.
- The Result section holds per-shard wall-clock times and the red/flake list
  with ticket stems, and no selected test is left without a result.

### Result (b6490014ee) - 2026-12-27

Commits `d622b30971`, `cf757b1c57`, `f04d49a7de`, `a05b23ceec`, `b6490014ee`.

- Every test-running lane of `ci-test-shard.sh` ends with
  `[ci-test-shard] browser skips: total=N short=N playwright=N other=N`, on pass and on fail, and
  prints `unknown` without per-test records.
- `ci-test-shard.sh browser <selector>` runs the browser-tagged tests of the five packages, minus
  the composite gate. Its preflight stops the lane before any test when Playwright cannot be
  resolved or Chromium cannot start.
- `preview-pdf.browser.cjs` starts Chromium with the mock-keychain flags.

Baseline on the Home Mac: 861 tests, 169 red (167 in `wsdashboard`, one each in `wswhiteboard`
and `mcp`). Two of the 167 passed on their repeat. Every selected test has a result. The names are
in `ai-docs/ref/261227-browser-lane-baseline.md`, the causes in
`ai-docs/ref/261227-browser-red-diagnosis-shard0.md` to `-shard3.md`.

| Shard | Tests | Red | Sum of single test runs |
|---|---|---|---|
| `wsdashboard 0 4` | 205 | 40 | not complete: 105 tests ran only on the Linux build host |
| `wsdashboard 1 4` | 204 | 36 | 1979 s |
| `wsdashboard 2 4` | 204 | 46 | 1766 s |
| `wsdashboard 3 4` | 204 | 45 | 1763 s |

Difference from the plan: the baseline ran each test alone, not one lane run per shard. With this
many reds, each repeated, a shard did not fit its deadline on the Linux host. Real wall-clock times
per shard are in the Phase 2 Result.

### Phase 2: Blocking local `full-suite:` activation

Depends on Phase 1's measured data.

- Calibrate shard count and timeout budgets from the baseline and pin them in
  `ci_contract_test.go`, together with the lane's `WS_TEST_MAX_RETRIES`: `1` unless the
  baseline shows a need for another value. The lane never inherits the default `5`.
- Add the allow-list (9369): one entry per test, naming its tracking ticket stem. Run
  each listed test in its own invocation, separate from the unlisted tests, so that
  any baseline red can be listed, including one that hangs or panics. A listed
  test's failure, panic or timeout is reported and excused. Pin a per-listed-test
  timeout with the Phase 2 budgets, and give the listed tests a deadline separate from
  the unlisted shards and long enough for every entry to reach its own timeout on
  every retry attempt.
- In the unlisted run, a failure, panic, timeout, deadline exit or test that never
  started fails the lane with a visible message. A build failure, a deadline exit
  in either run, or a listed test that never started always fails it.
- Promote the browser lane in `ai-docs/manuals/testing.md` from report-only to
  a declared blocking `full-suite:` step once every baseline red is fixed or
  allow-listed with an open ticket.

Verification:

- A full sweep following the manual runs the browser lane within the pinned
  budgets.
- A browser test outside the allow-list that fails, hangs or panics fails the lane.
- A listed test that fails, hangs or panics is reported and does not fail the lane,
  and every unlisted test still has a result.
- An entry whose ticket is in `.done/` or `.dropped/`, or does not exist, fails the
  lane.

### Result (aa4d78bc61) - 2026-12-27

Commits `c2ff6917ff` (mechanism), `51ee4b4dc8` (manuals), `543fab0e59` and `aa4d78bc61` (entries),
`0af157f866` (blocking step). Repairs from develop came in through the merges up to `d414de6f69`.

- `scripts/browser-allow-list.txt` holds 77 entries, each with an open ticket. A closed or missing
  ticket, or an unknown test name, fails the lane before any test.
- Budgets, pinned in `ci_contract_test.go`: one retry, `-timeout 30m` and a 2400 s shard deadline for
  unlisted tests; one run each with `-timeout 10m` for listed tests.
- `testing.md` names the lane as blocking step 7 of the review sweep.

Lane runs on the Home Mac, one at a time. All eight exit 0:

| Shard | Head | Time | Unlisted tests | Listed, all red | Skipped |
|---|---|---|---|---|---|
| `wsdashboard 0 4` | `0af157f866` | 1956 s | 192 | 15 | 3 |
| `wsdashboard 1 4` | `0af157f866` | 1984 s | 195 | 12 | 3 |
| `wsdashboard 2 4` | `aa4d78bc61` | 1487 s | 184 | 23 | 4 |
| `wsdashboard 3 4` | `aa4d78bc61` | 1878 s | 182 | 25 | 1 |
| `wswhiteboard` | `0af157f866` | 644 s | 37 | 1 | 1 |
| `ws-mcp` | `aa4d78bc61` | 64 s | 2 | 0 | 0 |
| `mcp` | `aa4d78bc61` | 71 s | 0 | 1 | 0 |
| `wsagent` | `aa4d78bc61` | 20 s | 3 | 0 | 1 |

No skip was for a missing Playwright. `aa4d78bc61` only adds three entries for shards 2 and 3, so
the earlier runs of the other shards still count.

- The first runs of shards 2 and 3 failed on `TestSettingsSideChatBrowser`,
  `TestUnifiedTitlebarBrowser` and `TestOverlayBrokerPairedBrowser`. Alone, each failed 6 of 6 runs.
  They are now listed under `261227-research-browser-red-leftovers`.
- Failed once, then passed on the lane's retry, not listed: `TestHUDOrgChartBrowser`,
  `TestArticleEscapeRestoreBrowser`, `TestPreviewTrackBrowser`,
  `TestCompanionStateMachineDefaultPackAuthorityBrowser`, and `TestRailHoverUpdatesBrowser` (in both
  runs of shard 3). `TestTierRoutingUIBrowser` did the same in a run alone.
- `e319db5172` gives the shard script tests their own empty allow-list; they had copied the real one and
  failed once it had entries.
- Checks after the lane runs: `scripts/test_ci_test_shard.py` (89 tests), the `TestCI*` contract
  tests in `internal/wsrsrc`, `TestJSTestwaitRatchet` and `ci-test-shard.sh verify` pass.
- Not run: steps 1 to 6 of the review sweep. Only the browser step was measured.

#### Edition (364e9a6775) - 2026-12-27

Full review (correctness, fit, test, performance) of d414de6f69..70df92aa0a,
then a second round on the repair a59653ac41.

- **Fixed, Important:** a listed test that panicked or hit its Go timeout left
  its child processes (node, Chromium) running. Listed tests now run once
  through `ci_go_retry.py`, which kills the process group after every run. The
  new fixture check fails with the old script.
- **Fixed, minor:** the browser lane rejects `-args` and `-exec`, which skipped
  the preflight and the allow-list; a ticket stem with both an open and a closed
  file is a bad entry; the manuals name the lane's one retry and the frontend
  build. The round 2 minor (log file order) is fixed in 364e9a6775, which had no
  review of its own.
- **Checks on 364e9a6775:** `test_ci_test_shard.py` 90 of 90, `TestCI*` in
  `internal/wsrsrc`, `ci-test-shard.sh verify`, `TestJSTestwaitRatchet`, and the
  real `browser mcp` lane (exit 0, 72 s). The other seven lane shards were not
  repeated after the repair.
- **Open, minor:** `test_ci_test_shard.py` takes about 6 minutes on the Mac and
  also runs in the hosted `lite` job (25-minute cap); its hosted time is not
  measured. `ci_contract_test.go` compares a budget constant with itself. Some
  fixtures use short real-time limits. No fixture covers a missing verdict in
  retry mode.

#### Edition (b091626045) - 2026-12-27

- `scripts/browser-allow-list.txt` now holds 74 entries under 14 open tickets.
  Removed, because their tickets closed on develop: `TestBoardStateFilterBrowser`
  (0d3f816069), `TestCaptureHeldBrowser` (92b79a5211) and `TestSelectionNoteBrowser`
  (2ce918fba4). Those fixes are not on this branch, so the lane shows the three as
  unlisted reds here until the merge.
- The lead asked for one more review from a59653ac41 to the final head, which also
  covers 364e9a6775. Its outcome is in the report to the lead.

#### Edition (569cebe371) - 2026-12-27

- Corrects the entry above: the allow-list holds 75 entries under 14 open tickets.
  `TestSelectionNoteBrowser` is back, now under `261227-research-browser-red-leftovers`.
  Its closed ticket fixed only the lost text. The test still failed at
  `selection-note.browser.cjs:133` in 5 of 10 runs on 5aef9ea095, so it can be red after
  the merge too.

#### Edition (9a1ed3c267) - 2026-12-27

- `ci_go_retry.py` could turn a passing run red on macOS: `killpg` answers EPERM when only
  zombies are left in the process group, and the driver crashed on it. One run of
  `test_ci_test_shard.py` failed that way on f264f207c4. The driver now ignores that
  error, and a new test covers it. The fault is older than this branch.
- `ci_retry.py` calls `killpg` in the same way and is unchanged. The browser lane does not
  use it.

### Phase 3: Hosted GHA CI Playwright/Chromium adoption

Depends on the lane and budgets from Phases 1 and 2.

- Add a dedicated Ubuntu-only sharded browser job (9368) to
  `.github/workflows/ws-mcp-ci.yml` that runs the `browser` lane with the Phase 2
  allow-list. It consumes the `prep` assets like the other shard jobs and is listed
  in the `verdict` job's `needs`.
- Install and cache Playwright with full headless Chromium in that job;
  `chrome-headless-shell` alone is not enough (see Constraints).
- Treat the job's first hosted run, on the implementation branch, as the Ubuntu
  baseline. Fix each Ubuntu-only red or allow-list it with an open ticket (9369)
  before this phase lands, because `verdict` gates releases on the new job.
- Keep `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` in the existing `test`, `lite`,
  `long-ubuntu` and `long-windows` jobs, whose skip counts stay visible. The new
  job does not set it.
- Update `TestCIPrepWiring`, `TestCIPlaywrightSkipWiring` and `TestCIVerdict` in
  lockstep, and the CI boundary text in `ai-docs/manuals/testing.md`.

Verification: a hosted run shows green sharded browser execution in the new job,
with zero Playwright-unavailable skips there, the matrix jobs' skip counts
printed, and the CI cycle within its 30-minute limit.
