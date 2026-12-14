---
title: "internal/mcp -short 테스트 다이어트·t.Parallel() 병렬화·Server 누수 정리 및 ci-test-shard.sh 타임아웃 정합성"
related:
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: sibling test-criteria epic (preserve TestTestwaitRatchet and TestWindowsTestStaticGuards)
  261214-refactor-legacy-go-testwait-baseline-burndown: also edits internal/mcp/*_test.go; coordinate testwait-baseline rows
---

# internal/mcp `-short` Test Diet, `t.Parallel()` Adoption, Test `Server` Leak Cleanup, and `ci-test-shard.sh` Timeout Alignment

## Background

During immediate review sweeps `0127767c..79dcc04f` and `79dcc04f..6b5c068d`, `ci-test-shard.sh lite all` failed on `github.com/kang-sw/devenv/internal/mcp` hitting Go's hardcoded `-timeout 20m` (1200s) inside `TestWhiteboard*`. Forensic diagnosis (`p588`) and full `-json` test-by-test profiling (`id:buckedanglesreattachoxymoron`, `go test -count=1 -timeout 20m -tags=browser -short -json ./internal/mcp`) proved there was **zero hang, zero deadlock, and zero assertion failure**:

- **Total package shape (`internal/mcp`):** 525 `*_test.go` files, 2,838 `Test*` declarations, only 89 `testing.Short()` guards (~96% of tests run in `-short`), 0 `//go:build heavy` files, and only 98 `t.Parallel()` calls across 6 files.
- **Empirical `-short` profile (local macOS, 2026-12-14):**
  - Wall time: `1202.593s` (`FAIL github.com/kang-sw/devenv/internal/mcp 1202.603s`, `panic: test timed out after 20m0s` mid-subtest at `TestWhiteboardNudgeTerminalPositiveProcessGate/wrong-root` which had only run `0.48s`).
  - Finished top-level tests: `2,380` (`2,300 pass`, `80 skip`, `0 fail`), sum of sequential top-level `Elapsed = 1197.90s`.
  - Unfinished at `20m0s`: `48` `t.Parallel()` top-level tests still paused (`cont=0`), `1` active sequential test, and `409` `Test*` declarations never started (`whiteboard_nudges_test.go` .. `worktree_*_test.go`, plus OS/tag-gated tests).
  - Finished subtests: `2,590` (`2,573 pass`, `17 skip`, `0 fail`, sum `360.45s`).
- **Top file-level bottlenecks (finished sequential elapsed; top 20 files consume >710s / >11.8m alone):**
  - `tracker_commands_test.go`: `120.92s` (`n=5`; `TestTrackerUpdateWritesEveryEventCommand` `59.26s`, `TestTrackerUpdateAssigneeEditsBodyWithBase` `29.43s`, `TestTrackerUpdateWritesStructureAttributes` `22.52s`)
  - `ticket_index_test.go`: `96.46s` (`n=28`), `ticket_index_view_test.go`: `71.62s` (`n=18`), `tickets_move_occupied_root_test.go`: `17.13s` (`n=5`), `ticket_index_staleness_test.go`: `11.20s` (`n=2`) — combined `196.41s`
  - `git_merge_plan_test.go`: `55.56s` (`n=6`), `git_merge_lease_release_test.go`: `30.84s` (`n=10`), `git_merge_linear_docs_test.go`: `22.34s` (`n=8`), `commit_provenance_test.go`: `14.56s` (`n=9`), `git_commit_merge_test.go`: `12.47s` (`n=4`), `git_merge_test.go`: `11.13s` (`n=5`) — combined `146.90s`
  - `review_watermark_sweep_flow_test.go`: `35.63s` (`n=5`), `review_watermark_checkpoint_test.go`: `32.21s` (`n=15`), `review_stamp_order_test.go`: `24.59s` (`n=1`) — combined `92.43s`
  - `tracker_update_test.go`: `40.21s` (`n=9`), `tracker_host_test.go`: `30.04s` (`n=5`), `tracker_support_test.go`: `16.83s` (`n=4`) — combined `87.08s` (`TestTracker*` prefix total `247.80s` across 51 tests)
  - `live_admission_test.go`: `37.08s` (`n=16`; `TestLiveAdmissionSummaryRecoveryRetainsCandidate` `30.24s`)
  - `lead_mail_test.go`: `13.29s` (`n=10`), `whiteboard_cache_migration_test.go`: `12.60s` (`n=12`)
- **CI headroom pressure & script mismatch:**
  - Ubuntu CI `lite` shard already spends `442s / 840s` on `internal/mcp` and grows steadily with each new feature test.
  - In `agents-plugin-tool/scripts/ci-test-shard.sh`, setting `WS_SHARD_DEADLINE_SEC=2400` only extends the outer bash watchdog while `run_packages()` hardcodes `go test -timeout 20m`, so callers raising `WS_SHARD_DEADLINE_SEC` still hit the 20m Go package timeout.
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
- **Compatibility tier: T0 (transparent).**
  - Scope is limited to `agents-plugin-tool/internal/mcp/*_test.go`, `agents-plugin-tool/scripts/ci-test-shard.sh`, `agents-plugin-tool/internal/mcp/ci_contract_test.go` (if updated), and test manuals (`ai-docs/manuals/testing.md`). Zero changes to MCP tool schemas, `/mcp` hello, on-disk stores, tracker event shapes, or shipped plugin manifests.

## Constraints

- **Required manuals (from `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/testing.md` — mandatory `rule.unified-test-wait-criteria` on every modified test (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; zero new `time.Sleep`, `time.After`, raw timers, `time.Now().Add` loops, non-browser `context.WithTimeout`, or new `testwait-baseline` rows; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with zero violations or stale baseline rows).
  - `ai-docs/manuals/performance.md` — test cleanup and fixture refactoring must not degrade runtime storage/cache/I/O behavior.
  - `ai-docs/manuals/release-compatibility.md` — preserve T0 compatibility (no wire/store/manifest breakage).
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local test runner assumptions leaked into shipped `agents-plugin-wsflow/` surfaces.
- **Toolchain & platform parity:** Maintain Go `1.23.0` module compatibility (no Go 1.24+ APIs such as `t.Context()`), Windows + macOS + Linux test parity (`GOOS=windows go vet ./internal/mcp`), and no `exec.Command("node")` in untagged Go tests.
- **CI shard contract:** Preserve `ci_contract_test.go` zero-gap shard invariants and the `<= 30m` per-CI-run wall-clock budget in `ai-docs/ship/ws.md`.
- **Parallel safety:** Only mark tests `t.Parallel()` after auditing process-global state (`os.Chdir`, `t.Setenv`, package-level globals, shared temp/cache roots, `Server` shutdown hooks). Never call `t.Parallel()` in a test that mutates process-wide state (`t.Setenv` panics under `t.Parallel()`).
- **Baseline coordination:** Coordinate any modified legacy baseline sites in `internal/mcp/*_test.go` with `261214-refactor-legacy-go-testwait-baseline-burndown` so no stale rows remain in `testdata/testwait-baseline/*.tsv`.

## Open Decision Queue

Last ID: (4252)

- (4250) [open] [policy] Choose the `-short` diet balance between parallelization/fixture reuse vs `!testing.Short()` / `//go:build heavy` gating for the top real-Git integration files (`tracker_*`, `ticket_index*`, `git_merge*`, `review_watermark*`, `live_admission_test.go`)
  - Context: The top 20 files in `internal/mcp` account for `>710s` of sequential runtime (`247.8s` in `TestTracker*`, `196.4s` in `ticket_index*`, `146.9s` in `git_merge*`/`commit_provenance`, `92.4s` in `review_*`, `37.1s` in `live_admission_test.go`), primarily from repeated real `git init`/`commit`/`clone`/`push` setup executed serially without `t.Parallel()`.
  - Options:
    - a) Parallelize & share read-only template fixtures first, gating only multi-repo exhaustive/matrix stress cases behind `!testing.Short()` (keeps fast representative smoke tests for every subsystem in `-short` while targeting local `< 180s` and Ubuntu CI `< 90s`).
    - b) Parallelize and optimize fixtures only, keeping 100% of current tests active in `-short` (zero `-short` coverage reduction, but higher wall-clock floor on 2-vCPU CI runners).
    - c) Aggressively skip all multi-repo real-Git integration suites in `-short`, relying on full (non-`-short`) CI/release lanes for real-Git coverage (fastest `lite` `< 60s`, reduced local/PR `-short` regression catch).
  - Recommendation: a: Preserves fast regression detection across tracker, ticket-index, git-merge, and review-watermark in every `lite` sweep while eliminating the serial multi-repo multiplication that pushes `internal/mcp` past 20m.
- (4251) [open] [policy] Decide `ai-docs/manuals/testing.md` Step 5 local review-sweep command disposition after `internal/mcp -short` drops below `< 180s`
  - Context: Commit `f8f3641bc370` switched `testing.md` Step 5 from single `ci-test-shard.sh lite all` to the 3-shard invocation (`lite wsdashboard+ws-mcp+wsagent+rest`, `lite mcp 0 2`, `lite mcp 1 2`).
  - Options:
    - a) Keep the 3-shard `lite` invocation in `testing.md` Step 5 permanently (avoids cross-package CPU/git contention and keeps per-shard `-timeout 8m` feedback fast, while ensuring `lite all` also passes cleanly under `< 5m`).
    - b) Revert `testing.md` Step 5 back to single `ci-test-shard.sh lite all` once local `internal/mcp -short < 180s` and full `lite all < 5m` are verified.
  - Recommendation: a: Keeps local review-sweep behavior aligned with CI sharding and resilient against future test growth without adding meaningful complexity.
- (4252) [open] [announced] Ticket placement and compatibility tier
  - Citation: Owner `(3917)=a` and `AGENTS.md` `### Compatibility Tiers` — tracked as `ai-docs/tickets/todo/261214-refactor-mcp-short-test-diet-and-parallelism.md`, linked via `related:` to `261214-epic-unified-ci-test-criteria-and-wait-ratchet` and `261214-refactor-legacy-go-testwait-baseline-burndown`, compatibility tier T0.

## Phases

### Phase 1: Parallelize and diet `internal/mcp -short`, clean up test `Server` leaks, and align `ci-test-shard.sh` timeouts

1. **Audit and clean up test `Server` lifecycle leaks in `internal/mcp`:**
   - Ensure test helpers constructing MCP `Server` instances register deterministic `t.Cleanup` teardown (closing background loops, stores, and handles) and isolate per-test state in `t.TempDir()` without leaking process-global env/cwd mutations.
2. **Adopt `t.Parallel()` and optimize high-cost fixtures across top bottleneck files:**
   - Prioritize the profiled top files (`tracker_commands_test.go`, `tracker_update_test.go`, `tracker_host_test.go`, `tracker_support_test.go`, `ticket_index_test.go`, `ticket_index_view_test.go`, `tickets_move_occupied_root_test.go`, `ticket_index_staleness_test.go`, `git_merge_plan_test.go`, `git_merge_lease_release_test.go`, `git_merge_linear_docs_test.go`, `commit_provenance_test.go`, `git_commit_merge_test.go`, `git_merge_test.go`, `review_watermark_sweep_flow_test.go`, `review_watermark_checkpoint_test.go`, `review_stamp_order_test.go`, `live_admission_test.go`, `lead_mail_test.go`, `whiteboard_cache_migration_test.go`).
   - Apply the settled `(4250)` balance between `t.Parallel()` / shared read-only fixture templates vs `!testing.Short()` gating (do not implement unconfirmed gating before `(4250)` is settled at `ready/` promotion).
3. **Align `ci-test-shard.sh` `run_packages()` Go `-timeout` with `WS_SHARD_DEADLINE_SEC`:**
   - Derive or cap `run_packages()`'s `go test -timeout` consistently from `WS_SHARD_DEADLINE_SEC` (or a documented explicit knob) while preserving `ci_contract_test.go` invariants and the `<= 30m` per-CI-run budget.
   - Apply the settled `(4251)` disposition for `ai-docs/manuals/testing.md` Step 5.
4. **Verification:**
   - `go test -race -count=1 -short ./internal/mcp` completes well below target (`< 180s` local wall-clock; record before/after elapsed time and test count).
   - `scripts/ci-test-shard.sh lite mcp 0 2` and `scripts/ci-test-shard.sh lite mcp 1 2` pass with balanced wall times; `scripts/ci-test-shard.sh lite all` completes cleanly without hitting `20m`.
   - `go test -count=1 -run 'TestCIContract' ./internal/mcp` (or full `ci_contract_test.go` suite) passes.
   - `env -u WS_MCP_NAMESPACE go test -count=1 -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` passes with zero violations and zero stale baseline rows.
   - `GOOS=windows go vet ./internal/mcp` passes with zero warnings.
