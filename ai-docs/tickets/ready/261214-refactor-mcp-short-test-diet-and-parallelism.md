---
title: "internal/mcp -short 테스트 다이어트·t.Parallel() 병렬화·Server 누수 정리 및 ci-test-shard.sh 타임아웃 정합성"
related:
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: sibling test-criteria epic (preserve TestTestwaitRatchet and TestWindowsTestStaticGuards)
  261214-refactor-legacy-go-testwait-baseline-burndown: also edits internal/mcp/*_test.go; coordinate testwait-baseline rows
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d5bcfe6a40aa54c5
sage-review-completeness-reviewed: d5bcfe6a40aa54c5
---

# internal/mcp `-short` Test Diet, `t.Parallel()` Adoption, Test `Server` Leak Cleanup, and `ci-test-shard.sh` Timeout Alignment

## Background

During immediate review sweeps `0127767c..79dcc04f` and `79dcc04f..6b5c068d`, `ci-test-shard.sh lite all` failed on `github.com/kang-sw/devenv/internal/mcp` hitting Go's hardcoded `-timeout 20m` (1200s) inside `TestWhiteboard*`. Forensic diagnosis (`p588`) and full `-json` test-by-test profiling (`id:buckedanglesreattachoxymoron`, `go test -count=1 -timeout 20m -tags=browser -short -json ./internal/mcp`) proved there was **zero hang, zero deadlock, and zero assertion failure**:

- **Total package shape (`internal/mcp`):** 525 `*_test.go` files, 2,842 `Test*` declarations in current tree (`2,838` at time of 2026-12-14 profile prior to `6d3489e81f`), 91 `testing.Short()` guards (`89` at profile time; `+2` in `8a067925371c`; ~97% of tests run without `-short` skips), 0 `//go:build heavy` files, and 98 `t.Parallel()` calls across 6 files.
- **Empirical `-short` profile (local macOS, 2026-12-14):**
  - Wall time: `1202.593s` (`FAIL github.com/kang-sw/devenv/internal/mcp 1202.603s`, `panic: test timed out after 20m0s` mid-subtest at `TestWhiteboardNudgeTerminalPositiveProcessGate/wrong-root` which had only run `0.48s`).
  - Finished top-level tests: `2,380` (`2,300 pass`, `80 skip`, `0 fail`), sum of sequential top-level `Elapsed = 1197.90s`.
  - Unfinished at `20m0s`: `48` `t.Parallel()` top-level tests still paused (`cont=0`), `1` active sequential test, and `409` `Test*` declarations never started (`whiteboard_nudges_test.go` .. `worktree_*_test.go`, plus OS/tag-gated tests).
  - Finished subtests: `2,590` (`2,573 pass`, `17 skip`, `0 fail`, sum `360.45s`).
- **Top file-level bottlenecks (finished sequential elapsed; top 20 files consume >710s / >11.8m alone):**
  - `tracker_commands_test.go`: `120.92s` (`n=5`; `TestTrackerUpdateWritesEveryEventCommand` `59.26s`, `TestTrackerUpdateAssigneeEditsBodyWithBase` `29.43s`, `TestTrackerUpdateWritesStructureAttributes` `22.52s`)
  - `ticket_index_test.go`: `96.46s` (`n=28`), `ticket_index_view_test.go`: `71.62s` (`n=18`), `tickets_move_occupied_root_test.go`: `17.13s` (`n=5`), `ticket_index_staleness_test.go`: `11.20s` (`n=2`) — combined `196.41s`
  - `git_merge_plan_test.go`: `55.56s` (`n=6`), `git_merge_lease_release_test.go`: `30.84s` (`n=10`), `git_merge_linear_docs_test.go`: `22.34s` (`n=8`), `commit_provenance_test.go`: `14.56s` (`n=9`), `git_commit_merge_test.go`: `12.47s` (`n=4`), `git_merge_test.go`: `11.13s` (`n=5` sequential; 27 `Test*` total, 22 already `t.Parallel()`) — combined `146.90s`
  - `review_watermark_sweep_flow_test.go`: `35.63s` (`n=5`), `review_watermark_checkpoint_test.go`: `32.21s` (`n=15`), `review_stamp_order_test.go`: `24.59s` (`n=1`) — combined `92.43s`
  - `tracker_update_test.go`: `40.21s` (`n=9`), `tracker_host_test.go`: `30.04s` (`n=5`), `tracker_support_test.go`: `16.83s` (`n=4`) — combined `87.08s` (`TestTracker*` prefix total `247.80s` across 51 tests)
  - `live_admission_test.go`: `37.08s` (`n=16`; `TestLiveAdmissionSummaryRecoveryRetainsCandidate` `30.24s`)
  - `lead_mail_test.go`: `13.29s` (`n=10`), `whiteboard_cache_migration_test.go`: `12.60s` (`n=12`)
- **CI headroom pressure & script mismatch:**
  - Ubuntu CI `lite` shard already spends `442s / 840s` on `internal/mcp` and grows steadily with each new feature test.
  - In `agents-plugin-tool/scripts/ci-test-shard.sh`, setting `WS_SHARD_DEADLINE_SEC=2400` only extends the outer bash watchdog (`shard_budget` at `ci-test-shard.sh#L41-L45`) while `run_packages()` (`ci-test-shard.sh#L203-L211`, and single-batch `run_pkg_shard()` at `ci-test-shard.sh#L855`) hardcodes `go test -count=1 -timeout 20m`, so callers raising `WS_SHARD_DEADLINE_SEC` still hit the 20m Go package timeout.
- **Immediate mitigations already landed on `develop`:**
  - `8a067925371c`: skipped 2 dead `go build ../../cmd/ws-mcp` builds that executed before `testing.Short()` in `do_budget_capped_readers_test.go` and `server_exec_locked_test.go`.
  - `f8f3641bc370`: switched `ai-docs/manuals/testing.md` Step 5 local review-sweep lane to the existing gap-free 3-shard `lite` invocation (`lite wsdashboard+ws-mcp+wsagent+rest`, `lite mcp 0 2`, `lite mcp 1 2`) per Owner `(3917)=a`.

## Decisions

- **Owner `(3917)=a` (2026-12-14) — Durable root-cause diet ticket paired with immediate 3-shard unblock:**
  - Address the root cause of `internal/mcp` `-short` runtime bloat through four workstreams driven by the empirical profile above:
    1. `internal/mcp` `-short` test diet (targeting local `internal/mcp -short < 180s` and Ubuntu CI `< 90s`),
    2. `t.Parallel()` adoption across isolated `internal/mcp` test files and helpers,
    3. Test `Server` lifecycle / resource leak cleanup in `internal/mcp` test fixtures so parallel and sequential tests do not leak goroutines, file handles, or temp state, and
    4. `agents-plugin-tool/scripts/ci-test-shard.sh` `run_packages()` timeout alignment with `WS_SHARD_DEADLINE_SEC` so the inner `go test -timeout` never silently contradicts an outer `WS_SHARD_DEADLINE_SEC` override.
  - *Rejected (`(3917)=b`):* Blocking pending review sweeps on this full refactor while keeping unsharded `lite all`.
  - *Rejected (`(3917)=c`):* Modifying `ci-test-shard.sh`, `ci_contract_test.go`, and `ws-mcp-ci.yml` up front before unblocking the two stalled review sweeps.
- **Owner `(4250)=a` (2026-12-14) — Parallelize & share read-only fixtures first, gating only exhaustive multi-repo stress paths behind `!testing.Short()`:**
  - Keep fast representative smoke coverage in `-short` across tracker, ticket-index, git-merge, review-watermark, and live-admission so every `lite` sweep retains regression detection, while parallelizing isolated tests with `t.Parallel()`, reusing shared read-only template repositories/fixtures where safe, and moving exhaustive multi-commit / multi-remote matrix cases to full (non-`-short`) runs.
  - Target wall-clock budget: local `internal/mcp -short < 180s` and Ubuntu CI `< 90s` (down from `> 1200s` local and `442s / 840s` Ubuntu CI).
  - *Rejected (`(4250)=b`):* Parallelize/fixture-optimize only with 100% of current tests kept in `-short` (higher wall-clock floor on 2-vCPU CI runners).
  - *Rejected (`(4250)=c`):* Aggressively skip all multi-repo real-Git integration suites in `-short` (drops local/PR `-short` regression coverage across core git/tracker/review flows).
- **Owner `(4251)=a` (2026-12-14) — Keep 3-shard `lite` invocation in `ai-docs/manuals/testing.md` Step 5 permanently:**
  - Retain the gap-free 3-shard `lite` local review-sweep invocation (`lite wsdashboard+ws-mcp+wsagent+rest`, `lite mcp 0 2`, `lite mcp 1 2`) in `ai-docs/manuals/testing.md` Step 5 even after `internal/mcp -short` drops under `< 180s`, avoiding cross-package CPU/Git contention and preserving fast per-shard `-timeout 8m` feedback while also verifying single-command `lite all` passes cleanly under `< 5m`.
  - *Rejected (`(4251)=b`):* Reverting `testing.md` Step 5 back to single `ci-test-shard.sh lite all`.
- **Compatibility tier & placement (`(4252)=ok`):** T0 (transparent) — tracked at `ai-docs/tickets/todo/261214-refactor-mcp-short-test-diet-and-parallelism.md`, linked via `related:` to `261214-epic-unified-ci-test-criteria-and-wait-ratchet` and `261214-refactor-legacy-go-testwait-baseline-burndown`. Scope is limited to `agents-plugin-tool/internal/mcp/*_test.go`, `agents-plugin-tool/scripts/ci-test-shard.sh`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (if updated), and test manuals (`ai-docs/manuals/testing.md`). Zero changes to MCP tool schemas, `/mcp` hello, on-disk stores, tracker event shapes, or shipped plugin manifests.
- **`(4254)` [technical, auto-confirmed] — Go `-timeout` derivation rule in `ci-test-shard.sh`:** Introduce one shared whole-package Go timeout value used by both `run_packages()` (`ci-test-shard.sh#L210`) and the single-batch `run_pkg_shard()` call (`ci-test-shard.sh#L855`). When `WS_SHARD_DEADLINE_SEC` is unset, it stays `20m` (unchanged default). When `WS_SHARD_DEADLINE_SEC` is set, it derives at invocation time from the time remaining on `shard_deadline` (`ci-test-shard.sh#L46`) minus a fixed `60s` slack, clamped to a positive minimum (at least `60s`). Using the remaining time keeps the inner bound in place despite earlier discovery and compile time. The clamp matters because Go treats `-timeout <= 0` as no timeout, and the goal is for Go to panic with stack traces before the outer watchdog kills the process. The batched `run_test_batches` `8m` default and its watchdog are untouched. Add a `ci_contract_test.go` case covering the override path. Keep the existing literal-`20m` assertions, which stay hermetic because `shardEnv()` strips `WS_SHARD_*` (`ci_contract_test.go#L39-L40`).
  - *Rejected:* Deriving the default from `shard_budget` (`840s`) when the variable is unset. That would silently shorten long-job Go timeouts (`shard_budget=1320`, comment at `ci-test-shard.sh#L40`) and would break the literal `-timeout 20m` assertions in `TestCITestShardSelection` (`internal/wsrsrc/ci_contract_test.go#L194-L284`) for no behavioural gain. A single shared value also stops `run_packages()` and `run_pkg_shard()` from drifting apart again.
- **`(4255)` [announced, auto-confirmed] — Baseline-bearing tests touched by this ticket are migrated in the same change:** If this ticket modifies a test function that holds a row in `internal-mcp-01.tsv` or `internal-mcp-2612-01.tsv`, its raw waits move to `wstestutil` primitives and the row is removed in the same commit. Record each removed row in `### Result` so `261214-refactor-legacy-go-testwait-baseline-burndown` can skip those rows. Citation: `rule.unified-test-wait-criteria` (every new or modified test must use the unified wait criteria) and `ai-docs/manuals/testing.md#L211-L215` (baseline edits may only remove rows; unused entries fail `TestTestwaitRatchet`).
- **`(4256)` [technical, auto-confirmed] — The implementer selects which tests to gate behind `testing.Short()`, under the `(4250)=a` criteria:** The implementer picks the specific multi-commit / multi-remote matrix cases from fresh `-json` profiling. Gate a test only after `t.Parallel()` and shared-fixture reuse fail to bring it near budget. Each subsystem (tracker, ticket-index, git-merge, review-watermark, live-admission) keeps at least one named `-short` smoke test that exercises the same code path. `### Result` lists every newly gated test with its profiled time and the smoke test that still covers it.
  - *Rejected:* Fixing the gate list in the ticket now. The per-test elapsed times will change once parallelism and fixture sharing land, so a list chosen today would gate tests that no longer need it.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Required manuals (from `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/testing.md` — mandatory `rule.unified-test-wait-criteria` on every modified test (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; zero new `time.Sleep`, `time.After`, raw timers, `time.Now().Add` loops, non-browser `context.WithTimeout`, or new `testwait-baseline` rows; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with zero violations or stale baseline rows).
  - `ai-docs/manuals/performance.md` — test cleanup and fixture refactoring must not degrade runtime storage/cache/I/O behavior.
  - `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility (no wire/store/manifest breakage).
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local test runner assumptions leaked into shipped `agents-plugin-wsflow/` surfaces.
- **Toolchain & platform parity:** Maintain Go `1.23.0` module compatibility (`agents-plugin-tool/go.mod#L3`; no Go 1.24+ APIs such as `t.Context()`), Windows + macOS + Linux test parity (`GOOS=windows go vet ./internal/mcp`), and no `exec.Command("node")` in untagged Go tests.
- **CI shard contract:** Preserve `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` zero-gap shard invariants (`TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`) and the `<= 30m` per-CI-run wall-clock budget in `ai-docs/ship/ws.md#L188-L197`.
- **Parallel safety:** Only mark tests `t.Parallel()` after auditing process-global state (`os.Chdir`, `t.Setenv`, package-level globals, shared temp/cache roots, `Server` shutdown hooks). Never call `t.Parallel()` in a test that mutates process-wide state (`t.Setenv` panics under `t.Parallel()`).
- **`t.Setenv` versus parallelism:** `internal/mcp` has about 1,203 `t.Setenv` calls across 234 test files, including per-test `WS_CACHE_HOME` / `WS_CONFIG_HOME` / `GIT_CONFIG_*` in bottleneck files (`review_watermark_checkpoint_test.go`, `review_watermark_sweep_flow_test.go#L24-L25`, `ticket_index_test.go#L127-L130`, `git_merge_plan_test.go#L28-L29,L314-L315`). Scope is test-only (`(4252)`), so no production env-injection seam may be added. A test may be parallelized only by dropping its per-test env in favour of the package-wide roots `TestMain` already sets (`server_test.go#L35-L80`), and only where the state is keyed by project path. Otherwise it stays sequential and relies on fixture reuse or `(4256)` gating. The `< 180s` figure is a target. If this scope cannot reach it, `### Result` reports the shortfall; do not gate beyond `(4250)=a`'s exhaustive multi-commit / multi-remote criterion to close the gap.
- **Baseline coordination:** Coordinate any modified legacy baseline sites in `internal/mcp/*_test.go` with `261214-refactor-legacy-go-testwait-baseline-burndown` so no stale rows remain in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-mcp-01.tsv` or `internal-mcp-2612-01.tsv`.

## Prior Decisions

- f8f3641bc3 (2026-12-14, commit): "Owner Decision (3917)=a immediate unblock for sweeps 0127767c..79dcc04f and 79dcc04f..6b5c068d." — bearing: supports
- 40693eb6e2 (2026-12-14, commit): "run_test_batches default timeout and the batched shard caller move 6m -> 8m (Decision 3950): two serial 3m CI waits fit, and the watchdog (timeout_s + 60 = 540s) stays inside shard_budget=840." — bearing: constrains
- 261214-epic-unified-ci-test-criteria-and-wait-ratchet (2026-12-14, Cross-Child Decisions): "(3950) Separate Local vs Remote(CI) global positive-wait timeout (1m local / 3m CI)... keeping the 14m shard budget and <= 30m per-CI-run wall-clock budget intact." — bearing: constrains
- 261214-bug-ci-test-harness-races-and-shard-diagnostics (2026-12-14, commit a0af45859c): "Fact population added Prior Decisions, Route Facts, convention lines, and the windows_shard dispatch input options to the 4->6 mcp shard expansion..." — bearing: constrains
- 11208a5de5 (2026-12-14, commit): "Summary-before-tail rationale (dogfood-ci-shard-log-truncation): -test.v output can push earlier --- FAIL:, FAIL\t, panic:, and fatal error: lines past tail -n 120..." — bearing: constrains
- 6ace277003 (2026-12-13, commit): "Workstream 4 (2846.2): review sweep used to run generate-package-assets.py 3x (step 3 + inside ci-test-shard.sh verify + lite all). Step 3 now runs generate + --check once..." — bearing: supports
- 96aa9e7d82 (2026-12-10, commit): "Run joined whole-package selectors through one shared runner to preserve package parallelism, lane flags, timeout, and pass-through arguments without duplicating execution code." — bearing: constrains
- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Decisions): "Preserve package and top-level test-index sharding, batching for Windows command-line limits, and the script's existing 30-minute test timeout." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/*_test.go, agents-plugin-tool/scripts/ci-test-shard.sh, agents-plugin-tool/internal/wsrsrc/ci_contract_test.go, ai-docs/manuals/testing.md |
| scope.surface | internal | test helpers/fixtures and CI shard script only; no production MCP tools or exported Go APIs outside internal/mcp tests |
| scope.new_public_symbol | no | adds unexported test helpers, t.Parallel(), testing.Short() guards, and script timeout wiring only |
| scope.new_type_contract | no | T0 test/CI scope with zero new Go types or wire/store schemas; optional script timeout knob only |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/*_test.go, agents-plugin-tool/internal/wsrsrc/ci_contract_test.go, agents-plugin-tool/internal/wstestutil/testwait_guard_test.go, wstestutil_test.go |
| complexity.reuse_points | confirmed | Server.Close() (process_env.go#L745), cachedTestFixture/testGitEnvKey/copyTestTree (git_test_fixtures_test.go#L82-L201), registerDashboardServerCleanup (dashboard_sessions_test.go#L61-L70) |
| complexity.side_effect_risk | moderate | adding t.Parallel() across internal/mcp/*_test.go risks t.Setenv/os.Chdir panics and testwait-baseline drift; ci-test-shard.sh interacts with ci_contract_test.go |
| risk.correctness | moderate | parallelizing tests over unisolated globals or incomplete Server teardown can introduce intermittent races and goroutine/store leaks |
| risk.fit | moderate | changing run_packages() / run_pkg_shard() timeout handling in ci-test-shard.sh must align with TestCITestShardSelection and TestCIWaitBudgetTimeoutAlignment in internal/wsrsrc/ci_contract_test.go |
| risk.test | high | directly modifies testing.Short() skips, t.Parallel() scheduling across bottleneck suites, Server cleanup, and TestTestwaitRatchet sites (internal-mcp-01.tsv, internal-mcp-2612-01.tsv) |
| risk.security_or_contract | low | T0 test-only and CI-script scope per (4252)=ok; no MCP schema, auth, wire, store, or shipped wsflow runtime edits |

## Phases

### Phase 1: Parallelize and diet `internal/mcp -short`, clean up test `Server` leaks, and align `ci-test-shard.sh` timeouts

1. **Audit and clean up test `Server` lifecycle leaks in `internal/mcp`:**
   - Ensure test helpers constructing MCP `Server` instances register deterministic `t.Cleanup` teardown (closing background loops, stores, and handles) and isolate per-test state in `t.TempDir()` without leaking process-global env/cwd mutations.
2. **Adopt `t.Parallel()`, share read-only fixtures, and gate exhaustive multi-repo stress paths (`(4250)=a`):**
   - Prioritize the profiled top files (`tracker_commands_test.go`, `tracker_update_test.go`, `tracker_host_test.go`, `tracker_support_test.go`, `ticket_index_test.go`, `ticket_index_view_test.go`, `tickets_move_occupied_root_test.go`, `ticket_index_staleness_test.go`, `git_merge_plan_test.go`, `git_merge_lease_release_test.go`, `git_merge_linear_docs_test.go`, `commit_provenance_test.go`, `git_commit_merge_test.go`, `git_merge_test.go`, `review_watermark_sweep_flow_test.go`, `review_watermark_checkpoint_test.go`, `review_stamp_order_test.go`, `live_admission_test.go`, `lead_mail_test.go`, `whiteboard_cache_migration_test.go`).
   - Add `t.Parallel()` across verified-isolated tests and extract shared read-only template repo fixtures to eliminate repeated per-test `git init`/`commit`/`clone` churn.
   - Gate only exhaustive multi-commit / multi-remote matrix stress cases behind `if testing.Short() { t.Skip(...) }`, retaining fast representative smoke coverage in `-short` for every subsystem (tracker, ticket-index, git-merge, review-watermark, live-admission). Choose the gated set by the `(4256)` rule and record it in `### Result`.
   - Any modified test that carries a testwait baseline row is migrated and de-baselined in the same change per `(4255)`.
3. **Align `ci-test-shard.sh` `run_packages()` Go `-timeout` with `WS_SHARD_DEADLINE_SEC`:**
   - Apply `(4254)`: one shared Go timeout for `run_packages()` and the `run_pkg_shard()` single-batch call. It defaults to `20m`. When the override is set, it derives from the remaining `shard_deadline` time minus `60s`, clamped to at least `60s`. Preserve the `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` invariants and the `<= 30m` per-CI-run budget, and add a contract case for the override path.
   - Keep `ai-docs/manuals/testing.md` Step 5 on the gap-free 3-shard `lite` invocation per `(4251)=a`. Restate its rationale (`testing.md#L330-L331`, which currently says the split "avoids the `WS_SHARD_DEADLINE_SEC` vs Go `-timeout 20m` mismatch") around `(4251)=a`'s reasons: cross-package contention and fast `8m` per-shard feedback. That mismatch no longer exists once `(4254)` lands. Document the `(4254)` override behaviour there.
4. **Verification:**
   - Budget target (same measurement as the `(4250)=a` baseline profile and the `lite` lane, no `-race`): `go test -count=1 -timeout 20m -tags=browser -short -json ./internal/mcp` completes below `< 180s` local wall-clock. A miss is reported as a shortfall under the `t.Setenv` versus parallelism constraint; it is not closed by gating beyond `(4250)=a`. Record before/after elapsed time, passed/skipped counts, and the representative smoke coverage. Record the Ubuntu CI `< 90s` target in `### Result` as observed CI shard evidence, or mark it unverified.
   - Race pass/fail check (no time budget): `go test -race -count=1 -short -timeout 40m ./internal/mcp` passes under `ws/exec.locked`.
   - `scripts/ci-test-shard.sh lite mcp 0 2` and `scripts/ci-test-shard.sh lite mcp 1 2` pass with balanced wall times; `scripts/ci-test-shard.sh lite all` completes cleanly under `< 5m` without hitting `20m`.
   - `go test -count=1 -run '^(TestCITestShardSelection|TestCIWaitBudgetTimeoutAlignment)$' ./internal/wsrsrc` (and full `go test -count=1 ./internal/wsrsrc` covering `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`) passes.
   - `env -u WS_MCP_NAMESPACE go test -count=1 -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` passes with zero violations and zero stale baseline rows.
   - `GOOS=windows go vet ./internal/mcp` passes with zero warnings.
