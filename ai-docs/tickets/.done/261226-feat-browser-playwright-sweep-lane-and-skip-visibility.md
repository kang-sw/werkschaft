---
title: 브라우저·Playwright 로컬 스윕 전용 레인 신설, 스킵 가시화 및 GHA CI 단계적 도입
related:
  261228-chore-browser-ci-first-release-overlap-measurement: follow-up; (9929) first real release push overlap timing after Phase 3
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: related only; wait-ratchet and flake burndown, separate from coverage gates
  261213-chore-wire-pure-node-dashboard-tests-into-verify: related only; overlapping test set, may retire Node-only wrappers that carry the browser tag
  261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown: related only; owns browser subprocess timeout literals
  261215-refactor-browser-playwright-helper-and-fail-loud: predecessor (done); introduced RequirePlaywright and WS_ALLOW_PLAYWRIGHT_SKIP
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1b4a6e67aa6307d7
sage-review-completeness-reviewed: 480defb1e62050f5
promoted: 2026-12-26
completed: 2026-12-28
---

# Dedicated local browser/Playwright sweep lane, loud skip visibility, and staged GHA CI adoption

## Background

Before Phase 1, no automatic gate ran Playwright browser tests. A skipped
run looked like a passing run, so a broken browser test could ship. The two
skip paths below describe that baseline.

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
- **(9900)=a — separate hosted browser workflow** (Owner, Office WB
  `7297=a`, 2026-12-28 09:19 KST). This refines (9368) for Phase 3. Adding
  20 Ubuntu Chromium legs to the 29 regular matrix legs put roughly 50 jobs
  behind one verdict. With 20 concurrent runners, the combined run exceeded
  the 30-minute develop CI budget. Move all 20 browser legs out of
  `ws-mcp-ci.yml` and its `verdict.needs`. Run them independently on pushes
  to `main` and `release/*`, nightly, on manual dispatch and on PRs touching
  frontend or browser paths. Land both Ubuntu fixture fixes from `8cb06e45df`
  immediately, ahead of or with the split.
  - Rejected (b) — keep all 20 legs in the main verdict and raise the CI
    budget to 45–50 minutes on every push.
  - Rejected (c) — put 2–4 smoke legs in the main verdict and reserve the
    full 20 for nightly and release runs.
  - Rejected (d) — land only the fixture fixes and drop hosted Chromium,
    relying solely on local and `wsl-build` sweeps.

- **(9914) [technical] First hosted evidence.** Use a qualifying pull request
  to exercise the new workflow before it reaches the default branch. Measure
  regular CI separately because a matching PR can start several workflows.
  - Rejected: relying on early manual dispatch or using a throwaway release
    branch for the browser baseline.
- **(9916) [technical] PR coverage.** Match the frontend, browser suites,
  their CI scripts and the new workflow. Include the workflow file in both
  PR filters so changes to that file alone exercise its contract tests.
  - Rejected: a frontend-only filter that misses fixture and workflow changes.

The Owner confirmed (9917)–(9920) on the Office whiteboard on 2026-12-28
at 09:37 KST.

- **(9917)=a — limit browser concurrency.** Keep all 20 legs and use
  `strategy.max-parallel` to leave capacity for the regular release run.
  Measure the release cycle during overlap and adjust the cap. If no cap
  fits 30 minutes, escalate to the Owner before changing the trigger.
  - Rejected (b) — unrestricted parallelism can queue the release gate.
- **(9918)=a — test one nightly develop revision.** Resolve `develop` once
  in `prep` and use that SHA for the assets and all 20 browser legs.
  - Rejected (b) — retesting `main` nightly misses changes between releases.
- **(9919)=a — share the retry cutoff.** Keep (4590) and (4594) from
  `261216-feat-ci-flaky-test-auto-retry`. Browser retries expire 30 minutes
  after the originating run starts or at an earlier applicable deadline.
  Legs starting after expiry still get their first attempt.
  - Rejected (b) — restarting the retry window per browser leg loses time
    already spent in the queue.
- **(9920)=a — review-sweep lead owns follow-up.** The lead checks independent
  browser runs, including nightly runs, and files or updates tracking tickets
  for unresolved failures. The release gate stays unchanged.
  - Rejected (b) — individual run initiators alone leave nightly failures
    without an assigned reviewer.
- **(9925) [technical] Calibrate on the qualifying PR.** Use the regular
  verdict time while the browser matrix runs to size the cap before landing.
  The review-sweep lead records the first real release overlap after landing.
  - Rejected: holding this ticket and dependent work open until a release.
- **(9926) [technical] Cancel superseded browser runs.** Group PR runs and
  `release/*` pushes by browser workflow, event and ref. The matrix cap
  applies to each run separately.
  - Rejected: letting multiple revisions of the same PR or release branch
    consume separate runner allocations simultaneously.
- **(9927) [technical] Nightly diagnosis.** Document both the workflow
  revision from `main` and the tested revision from `develop`.
  - Rejected: attributing a failure to the tested code alone when workflow
    and script versions can differ.
- **(9928) [technical] Shared helper coverage.** Include
  `agents-plugin-tool/internal/wstestutil/**` in the browser PR filter.
  - Rejected: matching only callers, which misses changes to
    `playwright.go` and its resolution helpers.
- **(9929) [technical] Record release timing in a linked follow-up ticket.**
  This gives the review-sweep lead a place to record (9925) after closure.
  - Rejected: reopening the completed browser lane ticket for measurements.
- **Home Main Option A closure exception (`2026-12-28T08:17Z`).** Finish Phase 3
  ready-to-merge at `ce37e463da` with three newly authorized allow-list
  entries (`9f3fbaa9b4`, `(9369)`, `69 -> 72`) and zero new hosted rerun.
  Literal `20/20` green on final browser run `52236719526` and standalone
  `<= 30m` regular CI criteria were not met; accepted disposition keeps
  `max-parallel: 2` provisional and defers real 2-way release overlap
  calibration (`(9925)`/`(9929)`) to
  `261228-chore-browser-ci-first-release-overlap-measurement` (not a release
  blocker). Compatibility: `T0` vs `v0.56.2`/`v0.57.0`.

## Constraints

- **Lockstep contract.** `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`
  pins lane flags (`TestCITestShardSelection`), the lite job's `lite all` and
  race step, `shard_budget=840` with `-timeout 8m`
  (`TestCIWaitBudgetTimeoutAlignment`), and `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` in
  the `test`, `lite`, `long-ubuntu` and `long-windows` jobs
  (`TestCIPlaywrightSkipWiring`). Keep these checks in sync with the shard
  script, both CI workflows and `ai-docs/manuals/testing.md`.
- **Skip resolution.** `agents-plugin-tool/internal/wstestutil/playwright.go`
  resolves `WS_PLAYWRIGHT_MODULE`, then `NODE_PATH`. `RequirePlaywright` skips
  when `WS_ALLOW_PLAYWRIGHT_SKIP=1` and otherwise calls `t.Fatal`.
  `LookupPlaywright` returns `("", false)` with neither, so "unset the skip
  variable" alone does not make every caller fail loud.
- **CI default re-enables skipping.** `ci-test-shard.sh` runs
  `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` when `CI` is
  truthy, so an unset *or empty* value becomes `1` there.
- **Skip evidence.** The runner filters successful test output. Use the
  (9361) summaries from retained logs. Neither `unknown` nor a partial count
  establishes zero Playwright skips.
- **Retries.** Ordinary shards default to five retries. The browser lane
  allows one retry for unlisted tests and runs each listed test once.
  `agents-plugin-tool/scripts/ci_retry.py` computes the cutoff from the run
  start, any earlier input and the job budget. The shard deadline can
  shorten it further (9919).
- **Keep the `browser` build tags.** `TestWindowsTestStaticGuards` flags Node
  tooling in a default-buildable test that has neither the tag nor a skip for a
  missing tool.
- **More lockstep pins.** `scripts/test_ci_test_shard.py` and
  `TestCITestShardSelection` both require `verify` to print exactly two lines
  (`OK: full:`, `OK: lite:`), and `test_playwright_skip_ci_opt_in` pins the CI
  skip default. The Go contract test drops only output lines that start with
  `[ci-test-shard]`, and `-list` / `verify` stdout must carry no such line.
- **Selector coverage.** The browser lane uses the `wswhiteboard` selector
  added in Phase 1. Ordinary `rest` still includes `internal/wswhiteboard`
  and `internal/wspiruntime`.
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
- **Hosted CI boundary (9900).** The release workflow checks the
  `ws-mcp CI verdict` in `ws-mcp-ci.yml`. Its `needs` must still cover every
  other job in that file. The separate browser workflow supplies its own
  assets and retry deadline. A browser failure does not block publication.
  The local review-sweep browser lane remains blocking.
- **Timing.** (9900) preserves the 30-minute develop CI cap.
  `ai-docs/ship/ws.md` also limits the release cycle to 30 minutes including
  targeted preflight, push and hosted CI. The release branch push precedes
  the regular CI dispatch or reuse of a successful exact-SHA run. Both
  workflows share runner capacity even with independent verdicts (9917).
- **First run.** `origin/HEAD` points to `main`. GitHub requires the workflow
  file on the default branch for [scheduled runs](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule)
  and [manual dispatch](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#workflow_dispatch).
  Changes under `agents-plugin-tool/**` also match the PR filters in
  `ws-mcp-ci.yml` and `ws-mcp-release.yml`.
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
| scope.span | multi-file | .github/workflows/ws-mcp-ci.yml, .github/workflows/ws-mcp-browser-ci.yml, ci_contract_test.go, testing.md and the two wsdashboard fixtures in 8cb06e45df |
| scope.surface | cross-module | both workflows consume ci-test-shard.sh and are checked by internal/wsrsrc |
| scope.new_public_symbol | no | no exported Go symbol |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | internal/wsrsrc/ci_contract_test.go, TestDaemonReloadToastBrowser and TestAutoPermissionUIBrowser |
| complexity.reuse_points | confirmed | existing 20-leg Ubuntu matrix, prepared assets, browser selector and scripts/browser-allow-list.txt |
| complexity.side_effect_risk | moderate | moving the matrix changes which jobs feed the release verdict and when Chromium runs |
| risk.correctness | moderate | a moving develop ref can mix assets and test revisions across queued legs |
| risk.fit | moderate | ci_contract_test.go pins prep, retry deadlines, skip flags and verdict dependencies |
| risk.test | high | hosted evidence covers 20 browser legs, an isolated regular run and overlap during a release cycle |
| risk.security_or_contract | moderate | ws-mcp-release.yml reads the regular CI verdict on the tagged commit |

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

### Phase 3: Run hosted Chromium in a separate GitHub Actions workflow

Depends on the browser lane and allow-list from Phases 1 and 2. Apply (9368)
as refined by (9900).

- Preserve both Ubuntu fixture repairs from `8cb06e45df` in
  `agents-plugin-tool/internal/wsdashboard/daemon_reload_browser_test.go` and
  `agents-plugin-tool/internal/wsdashboard/testdata/auto-permission-ui.browser.cjs`.
  Land them ahead of or with the split. Keep both tests off the allow-list.
- Move the entire `browser` job from `.github/workflows/ws-mcp-ci.yml` to
  `.github/workflows/ws-mcp-browser-ci.yml` and remove it from `verdict.needs`.
  Keep `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` and visible skip summaries in `test`,
  `lite`, `long-ubuntu` and `long-windows`. Leave the regular verdict and
  release checks independent of the browser run.
- Trigger the new workflow on pushes to `main` and `release/*`, a nightly
  `schedule`, `workflow_dispatch` and `pull_request` filtered to frontend or
  browser changes. Exclude ordinary `develop` pushes.
- For (9916), include `.github/workflows/ws-mcp-browser-ci.yml` in both
  workflows' PR paths. In the browser workflow also cover the following
  paths under `agents-plugin-tool/`.
  - `frontend/**`, `internal/wsdashboard/**`, `internal/wswhiteboard/**`
    and `internal/wstestutil/**` (9928).
  - Browser tests and fixtures in `cmd/ws-mcp`, `internal/mcp` and
    `internal/wsagent`.
  - `scripts/ci-test-shard.sh`, `scripts/ci_retry.py`, `scripts/ci_go_retry.py`,
    `scripts/ci_browser_*` and `scripts/browser-allow-list.txt`.
- In the browser workflow's `prep`, check out `develop` for scheduled runs
  and the triggering revision otherwise. Export the checked-out commit SHA,
  build the frontend and embedded package assets once, and give every leg
  those assets and that exact checkout SHA (9918). Retain the full history
  checkout for `ws-mcp` and the dashboard legs' `esbuild` dependencies.
- Use a browser workflow `concurrency` group keyed by workflow, event and
  ref for PRs and `release/*` pushes. Cancel superseded runs in the same
  group (9926). Give other events distinct run keys so a manual, nightly
  or `main` run cannot cancel another run.
- Set `strategy.max-parallel` on the browser matrix (9917). Pass the browser
  run's original start time and absolute retry cutoff to all legs (9919),
  independently of the regular workflow's `test-matrix` and `prep`. Preserve
  the hosted timeouts and per-leg retry and shard logs.
- Keep all 20 Ubuntu-only legs, with 15 for `wsdashboard`, two for
  `wswhiteboard` and one each for `ws-mcp`, `mcp` and `wsagent`. Install and
  cache Playwright and full headless Chromium (`install --with-deps chromium`)
  for `preview-pdf.browser.cjs`. Run `scripts/ci-test-shard.sh browser` with
  each leg's arguments, `WS_ALLOW_PLAYWRIGHT_SKIP: "0"`,
  `WS_REQUIRE_FRONTEND_BUILD: "1"` and the Phase 2
  `scripts/browser-allow-list.txt`. Fix other Ubuntu failures or track them
  under (9369) before landing.
- Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` and
  `ai-docs/manuals/testing.md` together. In `TestCIPrepWiring`,
  `TestCIPlaywrightSkipWiring` and `TestCIVerdict`, pin the four regular
  shard consumers, their skip opt-ins and the complete regular verdict
  without a browser dependency. Move the browser assertions in
  `TestCIBrowserJob` and `TestCIRetryDeadlinePropagationAndLogs` to the new
  workflow. Check its triggers and PR filters, concurrency groups and
  cancellation scope, shared checkout SHA and assets, exact matrix and
  parallelism cap, installation and cache, required Playwright, retry cutoff,
  timeouts and logs.
- Document the independent hosted check, blocking local sweep and skip
  behavior in the manual. Update its retry deadline input list and log
  artifact table. Name the review-sweep lead as responsible for checking
  each browser run, including nightly runs, and filing or updating tracking
  tickets for unresolved failures (9920). Explain that nightly runs use
  workflow steps, matrix and Playwright version from `main` against the
  pinned `develop` code. Check both revisions for drift when diagnosing
  failures (9927). Include the post-landing timing check below (9925).

**Verification**

- Record the separate workflow's first hosted run on a matching PR (9914).
  All 20 Ubuntu legs must pass, each with a complete skip summary showing
  `playwright=0`. Confirm that `TestDaemonReloadToastBrowser` and
  `TestAutoPermissionUIBrowser` both ran and passed without an allowance.
- On that PR, record the browser cap, overlap with regular CI and time to
  the regular verdict. Use these measurements to calibrate the cap before
  landing (9925), allowing time for release preflight and push.
- Time a separate full regular CI dispatch for the develop change with
  no concurrent browser run. Record a successful `ws-mcp CI verdict` within
  30 minutes. Check that no browser leg feeds that verdict and that
  `test`, `lite` and both long jobs print browser skip counts when run.
- The `TestCI*` contract tests in `agents-plugin-tool/internal/wsrsrc` pass.
  The browser workflow assertions cover a PR changing only the Playwright
  helper (9928) and cancellation of superseded browser runs only on the same
  PR or `release/*` ref (9926). They catch nightly legs resolving `develop`
  again after prep or a queued leg restarting its retry clock. A leg that
  starts past the cutoff gets only its first attempt.

**Post-landing check (9917, 9925)**

At closure, link a follow-up ticket for the first real `release/*` push with
overlapping browser and regular CI runs (9929). The review-sweep lead records
both run IDs, the release SHA, the cap and elapsed time from targeted preflight
through the regular verdict in that ticket. Check the 30-minute cycle. Land
any cap adjustment on `develop` for the next release, keeping the current
release branch unchanged (`ai-docs/ship/ws.md`, Pre-Final-Gate CI). If no
cap fits, escalate to the Owner before changing the trigger. This check
does not hold ticket closure or add a release gate.

### Result (ce37e463da) - 2026-12-28

- **Disposition & compatibility:** Home Main (`2026-12-28T08:17Z`) approved
  Option A to finish Phase 3 ready-to-merge with three authorized allow-list
  additions and zero new hosted rerun. The literal final `20/20` browser green
  and standalone `<= 30m` regular CI verification items were **not** met; the
  accepted disposition keeps `strategy.max-parallel: 2` provisional and defers
  real 2-way release overlap calibration (`(9925)`/`(9929)`) to
  `ai-docs/tickets/todo/261228-chore-browser-ci-first-release-overlap-measurement.md`.
  Future calibration is not a release blocker. Compatibility: `T0` vs
  `v0.56.2`/`v0.57.0`.
- **Code head & upstream merge:** `ce37e463da2cfc277e45f092f93f0904fea08940`
  after forward-merging pinned `develop`
  `fe5b547f3e3fffa8292cd1100e2aa2c4921d1e0e` (commit `4e964e5cdc`). Relative to
  `fe5b547f3e`, `.github/workflows/ws-mcp-ci.yml` adds only `+4` non-execution
  lines (three comment lines and the `.github/workflows/ws-mcp-browser-ci.yml`
  `pull_request` path) and retains `develop`'s `wsdev-test` `-json` change.
- **Hosted CI evidence:**
  - Standalone regular run `52207779806`
    (`0692c38cd9119bfb8658e1efa697211722b71833`, `long_tests=true`, no
    browser): overall RED `33m59s` (`2039s`), both long jobs PASS with
    `total=0 short=0 playwright=0 other=0`, Ubuntu `internal/wsrsrc` `30`
    unique top-level `TestCI*` PASS `0` FAIL `0` SKIP.
  - Interim browser run `52213081960`
    (`b5292ebe6899564c9548183b9109e0e78955ad62`, cap `2`): attempt 1 had `17`
    browser legs green + `3` red (`wsdashboard 6 15`, `7 15`, `9 15`; `18/21`
    jobs incl. `prep` green); retrying only those `3` legs yielded `20/20`
    browser legs (`21/21` jobs) green (`04:52:45Z`–`05:12:54Z`).
  - Final regular run `52236719524`
    (`bd9ecd9b5f8614c7fdb69708fa12b55c6e205a0a`, tested merge `88ac46cd0bd1`):
    FAIL `43m02s` (`2582s` to verdict, `long` jobs skipped), Ubuntu
    `internal/wsrsrc` `31` `TestCI*` PASS `0` SKIP, under 3-way overlap with
    release `52238584451` (`06:20:34Z`–`07:09:52Z`, `2958s` browser overlap)
    and browser `52236719526`. Explicit Windows `rc124` deadlines occurred in
    `ws-mcp-2` and `wsdashboard-4`; this result claims neither a `<= 30m` pass
    nor zero Windows deadlines. Upstream items `#1` curl, `#2` `wsdev` `-json`,
    `#3` golden, and `#4` `HiddenFrame` are fixed on `develop`
    (`0e7e45eaac979c050f324759783a46415eae2241` for `HiddenFrame`); `#5` Ubuntu
    `mcp` `840s` deadline and `#6` Windows `DaemonServeLifecycle` opt-in
    `false` `3m` wait remain reported upstream follow-ups.
  - Final browser run `52236719526`
    (`bd9ecd9b5f8614c7fdb69708fa12b55c6e205a0a`, cap `2`,
    `2026-12-28T06:06:30Z`–`08:09:55Z`, `7405s` / `2h03m25s`): `16/20` green,
    `4` fail (`legs 3, 5, 6, 10`); all `20` skip summaries valid
    (`playwright=0`, `partial=false`, `missing=0`). Active `69` allow-list
    observations: `12` passed, `57` excused red, `0` skipped (not all green).
  - Required unlisted tests in `52236719526`: `TestTrackerDockingBrowser`
    `32.13s` PASS unlisted (leg 4), `TestAutoPermissionUIBrowser` `20.72s` PASS
    unlisted (leg 3), `TestDaemonReloadToastBrowser` `1.29s` PASS unlisted
    (leg 9); `TestSceneryPortalBrowser` failed `240.46s` SwiftShader kill (leg
    5, after `3abe5e78e0`) and was then allow-listed.
- **Allow-list & cleanup:** Commit `9f3fbaa9b4d996da128d88adad469f68c69c335e`
  added three Home Main Option A (`(9369)`) entries (`69 -> 72` active, no
  hosted rerun after additions): `TestSceneryPortalBrowser` and
  `TestSessionUsageModalBrowser` (`261228-bug-hosted-ubuntu-browser-slow-hang-reds`),
  and `TestBgExecMonitorBrowser`
  (`261228-bug-hosted-ubuntu-browser-state-lifecycle-reds`).
  `TestHiddenFrameHoldsItsUpdatesUntilShown` (leg 3) stayed unlisted (fixed on
  `develop` by `0e7e45eaac97`). PR #13 closed `2026-12-28T08:18:41Z`; temp
  remote branch deletion verified.
- **Local verification (`17:21`–`17:28` KST, non-exclusive `exec.locked`, all
  PASS, `0` warnings, `jq` present):** `TestCI*` (`50.151s`), static guards
  (`4.995s`), `go vet` on `internal/wsrsrc` (Darwin/Linux/Windows), Python
  retry (`16` tests), shard fixtures (`90` non-watchdog + `1` watchdog, no
  hang). `ws/tickets.verify` passed across 5 paths with 1 existing primary-ticket
  `sage-completeness` freshness warning.
- **Independent 4-lens fresh `:large` review** over
  `0692c38cd9119bfb8658e1efa697211722b71833..ce37e463da2cfc277e45f092f93f0904fea08940`:
  ALL CLEAN (`0` Critical / `0` Important; escalation: `none`; optional minors
  deferred per lead preference). Findings under
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@872a58ea/review-paths/`:
  correctness `b7e5f24e-01-findings.md`, fit `25a94c0b-01-findings.md`, test
  `2676f272-01-findings.md`, performance `8c98011c-01-findings.md`.
- **Follow-up:** `261228-chore-browser-ci-first-release-overlap-measurement`
  (`max-parallel: 2` provisional; real 2-way release overlap calibration
  deferred `(9925)`/`(9929)`, non-blocking).
