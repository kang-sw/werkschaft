---
title: "테스트 사이클 Wave 1 즉효 퀵윈 (중복 go build 제거·initGit 캐시 복구·초대형 스트레스 격리·ci-test-shard 캐싱·browser 태그 가드)"
related:
  261212-feat-session-index-hot-archive-buckets-and-lazy-load: "Leave session_archive_evict.go untouched in Wave 1 to avoid merge conflict with Home Main's archive worker fixes; only isolate the 7,515-session scale test fixture."
  261210-epic-test-nondeterminism-elimination: "internal/wsauditstore cannot take blind t.Parallel() because 30/49 files mutate package-level hooks and 25/49 read process-global wsstate.FileIOCounters(); structural parallelization remains deferred to Child 3 of that epic."
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 39cbef6f8db30fa4
completed: 2026-12-14
---

# Test Cycle Wave 1 Quick Wins (Shared Test Binary, initGit Cache Recovery, Heavy Stress Isolation, Shard Verify Caching, and Browser Tag Guards)

## Background

A 3-axis audit on 2026-12-13 across `agents-plugin-tool/` (94 Go packages, 3,774 `*_test.go` files, 925k test LOC, 16,667 `func Test*`) and recent `.done/` `### Result` wall-clock records exposed why single local test/review cycles take 20–60+ minutes:

1. **`cmd/ws-mcp` builds plain `ws-mcp` 80 times sequentially per run** (`cmd/ws-mcp/main_test.go` ×20, `mailbox_test.go` `buildWsMCPMailboxTestBin` ×33 callers, `dashboard_test.go` `buildDashboardTestBin(t, "")` ×27 empty-ldflags callers), plus 2 identical `../../cmd/ws-mcp` builds in `internal/mcp/server_exec_locked_test.go:169,361`, driving `cmd/ws-mcp -race` to 17.7–20.7 min (`1,064s–1,243s`).
2. **`internal/mcp` `initGit` / `testGitEnvKey` template cache misses** (`git_test_fixtures_test.go:201-297`, `server_test.go:33-88,595-623`): `setTrackerGitEnv(t)` (`tracker_host_test.go:31-39`) writes a unique `t.TempDir()` `GIT_CONFIG_GLOBAL` file per test and `hashFile` hashes `label+":path"`, causing 100% cache misses across `setTrackerGitEnv` / `TestGitSearch*` tests; furthermore `TestMain` does not isolate ambient host `~/.gitconfig`, so any machine whose `~/.gitconfig` contains `[include` or `~/` causes `testGitEnvKey` to return `("", false)` and miss all 451 `initGit` calls (falling back to 6 sequential `git` subprocesses each).
3. **Unisolated mega-scale stress tests dominate `-race` wall clock:**
   - `internal/wsdashboard/session_archive_ladder_test.go:155-203` (`TestArchiveMigration7515ResumeAndBoundedRestart`) runs 7,515 sessions through ~220 `evictPass` loops (~14.5 min alone under `-race`, causing 30m timeouts on `internal/wsdashboard`), even though `7515` is an observation rather than a ticket requirement (`261212-feat-session-index-hot-archive-buckets-and-lazy-load.md:17`) and the exact multi-batch (`64`), multi-pass (`32`), and `archiveHotTarget` (`500`) invariants trigger at `n = 700`.
   - `internal/wsauditstore` takes **47.6 min (`2,858.7s`) under `-race`** (`261210-bug-audit-raw-cap-stall-storm-and-ring-thrash.md:172`). Source inspection ruled out blind `t.Parallel()` in Wave 1 (30/49 files mutate unguarded package-level hooks in `fileops.go:15-66`, `read_lines.go`, `ring_index.go`, `event_page.go`, `archive_seal.go`, `archive_freeze.go`; 25/49 assert process-global `wsstate.FileIOCounters()` deltas in `internal/wsstate/file_io_counts.go:17-67`). Its runtime comes from multi-MiB payloads (60 KiB × 150–200, 3–20 MiB, 5,000–20,000 `RecordLoss` bursts) run through 15 package-level regexes (`wsredact.Redact`; `agents-plugin-tool/internal/wsredact/redact.go#L24`, `#L29`, `#L78-L96`) on every append with 0 `//go:build heavy` tags and 0 `testing.Short()` guards (`git grep` over `agents-plugin-tool/internal/wsauditstore` at HEAD returns nothing for either).
4. **Review-sweep script & manual overhead (`ci-test-shard.sh`, `testing.md`, `frontend-authoring.md`):**
   - `scripts/ci-test-shard.sh verify` (`lines 535-555,632-636`) invokes `go test -list .` **42 times** (for 4 unique packages across 2 tag lanes) and `go list` **14 times** (2 lanes).
   - `ai-docs/manuals/testing.md:147-149` runs `generate-package-assets.py` **3 times** per sweep because `CI_TEST_SHARD_PREPARED_ASSETS=1` is not passed to `verify` and `lite all`.
   - `ai-docs/manuals/frontend-authoring.md:210-212` duplicates `TestFrontendSourceContract` after `npm run --prefix frontend verify` already runs it.
5. **Missing `//go:build browser` tags outside `wsdashboard`:** 29 dedicated Playwright files (33 `internal/wswhiteboard` test files mention playwright/chromium: 29 dedicated + 3 mixed + `stream_script_test.go`, which is a plain-Node test that only mentions Chromium in a comment; 0 carry `//go:build browser`) + 3 mixed files (`history_range_click_test.go`, `pill_layout_test.go`, `topic_header_hover_test.go`) in `internal/wswhiteboard` and `internal/mcp/dashboard_history_waterfall_browser_test.go` lack `//go:build browser`, allowing Chromium tests to compile/run in untagged `go test` whenever `WS_PLAYWRIGHT_MODULE` (or `CODE_BLOCK_PLAYWRIGHT_MODULE` in `code_blocks_browser_test.go:38`, `WS_VIEWED_PERF_PLAYWRIGHT`/`WS_VIEWED_PERF_CHROMIUM` in `viewed_performance_test.go:19` and `history_width_browser_test.go:20`) is set.

## Decisions

- **(2842)=b (confirmed 2026-12-13):** Execute a single focused Wave 1 quick-wins ticket first and measure real before/after wall-clock savings before scoping Wave 2 (`t.Parallel()` fixture refactors) or Wave 3 (breaking `wsagent -> wsdashboard` prod import / shared Chromium pool).
  - Rejected: Launching Wave 1 + Wave 2 + Wave 3 together before measuring Wave 1 savings (higher merge-conflict and CPU-contention risk during active parallel shipping).
- **(2843)=a (confirmed 2026-12-13):** Move full-scale stress variants (`TestArchiveMigration7515ResumeAndBoundedRestart` at 7,515 sessions in `internal/wsdashboard`; multi-MiB and 3,000–20,000-event stress fixtures in `internal/wsauditstore`) into `*_heavy_test.go` files tagged `//go:build heavy` (which CI `-tags=heavy,browser` and release preflight continue to execute), while keeping fast small-scale behavioral counterparts in default untagged tests (`TestArchiveMigrationResumeAndBoundedRestart` at `n = 700` covering multi-batch `64` classification, `fixture00063` crash/resume cursor, multi-pass `32` eviction, `archiveHotTarget = 500`, zero `registrationReads`, and hydrated reload; plus reduced-payload/cap behavioral twins for every `wsauditstore` invariant moved to `heavy`) so local `-race` exercises 100% of invariants in minutes while CI retains 100% heavy-scale coverage. Leave `session_archive_evict.go` and `session_archive_migrate.go` untouched in Wave 1.
  - Rejected: Deferring `wsauditstore` until `261210-epic-test-nondeterminism-elimination` removes global `FileIOCounters()`/package hooks (leaves the single slowest 47.6m `-race` package untouched); gating only with `testing.Short()` (leaves unfiltered `go test -race` at 15–47m).
- **(2844) (confirmed 2026-12-13):** Share a single `sync.Once`-built plain `ws-mcp` binary (built into a package-level temp directory cleaned up in `TestMain`) across `cmd/ws-mcp` (`main_test.go` ×20, `mailbox_test.go` `buildWsMCPMailboxTestBin` ×33 callers, `dashboard_test.go` `buildDashboardTestBin(t, "")` ×27 empty-ldflags callers, and non-race `holder_test.go`), returning the shared read-only path for non-mutating callers and a fast `t.TempDir()` file copy for `buildDashboardTestBin(t, "")` so `hosted_launcher_lifecycle_test.go:110-119` (`os.Remove`/`os.Rename`), `launcher_proxy_test.go:43` (`bin+".metadata.json"` sidecars), and `dashboard_heavy_test.go:213-218` (`os.Chtimes` back-dates the custom-ldflags `oldBin`, so the empty-ldflags `newBin` copy must carry a fresh mtime) stay isolated. Keep custom `-ldflags` (9 non-Windows call sites; see Phase 1 item 1), `holder_test.go` `-race`, `meta_cutover_bins_heavy_test.go` (already `sync.Once`), and `runtime_dev_only_test.go` (`-overlay`) unchanged. Also share 1 `sync.Once` `../../cmd/ws-mcp` binary across `internal/mcp/server_exec_locked_test.go:169,361` (cleaned up in `runTestMain`).
  - Rejected: Per-test `go build` (80 redundant links); returning an uncopied shared path to `buildDashboardTestBin` (breaks delete/rename/sidecar/`Chtimes` callers).
- **(2845) (confirmed 2026-12-13):** Recover `internal/mcp` `initGit` / `testGitEnvKey` template cache hits by (1) reusing a single package-level temp `gitconfig` file in `setTrackerGitEnv(t)` (`tracker_host_test.go:31-39`, cleaned up in `runTestMain`) instead of a unique per-test `t.TempDir()` file, and (2) isolating ambient host `~/.gitconfig` in `TestMain` (`server_test.go:33-88`, setting `GIT_CONFIG_NOSYSTEM=1` and a clean package-level `GIT_CONFIG_GLOBAL` inheriting only detected `init.defaultBranch` once at startup if present) so host `[include`/`~/` directives never bust all 451 `initGit` lookups. Keep `TestGitFixtureTemplateCopyIsolation/sparse-checkout-and-temp-config-path-cache-key` (`git_test_fixtures_test.go:433-458`) passing unchanged.
  - Rejected: Removing path hashing globally from `testGitEnvKey` (would break the explicit `TestGitFixtureTemplateCopyIsolation` contract).
- **(2846) (confirmed 2026-12-13):**
  1. In `agents-plugin-tool/scripts/ci-test-shard.sh`, cache `go test -list .` once per `(lane_tag, pkg)` pair (`42 -> 8` calls) and `go list` once per `lane_tag` (`14 -> 2` calls) using macOS `/bin/bash 3.2`-compatible temp files under `$phase_tmp/`, preserving every `TestCITestShardSelection` assertion (`internal/wsrsrc/ci_contract_test.go:142-153,428-430`).
  2. In `ai-docs/manuals/testing.md:147-149`, run `python3 scripts/generate-package-assets.py` (plus `--check` if needed) once in step 3 and pass `CI_TEST_SHARD_PREPARED_ASSETS=1` to `verify` and `lite all` (`3 -> 1` runs, preserving `ci_contract_test.go` behavior when unset); in `ai-docs/manuals/frontend-authoring.md:210-212`, clarify that `npm run --prefix frontend verify` already runs `TestFrontendSourceContract` so authors avoid running it twice.
  3. Add `//go:build browser` to all 29 dedicated Playwright files in `internal/wswhiteboard`, split the 3 mixed files (`history_range_click_test.go`, `pill_layout_test.go`, `topic_header_hover_test.go`) so `*Browser` tests move to `*_browser_test.go` with `//go:build browser` while fast Go/Node unit tests stay untagged, add `//go:build browser` to `internal/mcp/dashboard_history_waterfall_browser_test.go`, and add Playwright-targeted `TestBrowserTagGuard` in both `internal/wswhiteboard` (preserving the 27 fast plain-Node JS unit files untagged) and `internal/mcp`.
  - Rejected: Copying `wsdashboard`'s blanket `exec.LookPath("node")` ban into `wswhiteboard` (would drop 27 fast plain-Node unit tests from untagged `go test ./internal/wswhiteboard`); skipping `generate-package-assets.py` unconditionally inside `ci-test-shard.sh verify` when `CI_TEST_SHARD_PREPARED_ASSETS` is unset (breaks `ci_contract_test.go:132-135,428`).
- **(2847) (confirmed 2026-12-13):** Pure T0/n/a test, script, and manual scope with zero production, wire, MCP tool, store, or manifest changes (`AGENTS.md` `### Compatibility Tiers`). Record empirical before/after wall-clock timings for `cmd/ws-mcp`, `internal/mcp`, `internal/wsdashboard`, `internal/wsauditstore`, and `ci-test-shard.sh verify` in `### Result`.
- **(2848) (auto-confirmed technical, completeness review 2026-12-13):** Keep one phase, but give each of its four numbered workstreams its own completion checkpoint (the per-workstream checks under `#### Verification Expectations`), and land each workstream as its own commit so an interrupted run stops at a checkpoint.
  - Rejected: Splitting into five phases. (2842)=b chose one focused Wave 1 ticket, and the timings are measured across the whole wave.
- **(2849) (auto-confirmed technical, completeness review 2026-12-13):** Capture the "before" wall-clock baseline on the unmodified base commit before the first edit. Use the same machine and command lines that will produce the "after" numbers, and record both in `### Result`. The historical figures in `## Background` are context only, not a baseline.
  - Rejected: Reusing the Background figures as the baseline. They come from other runs, machines, and load conditions.
- **(2850) (auto-confirmed technical, completeness review 2026-12-13):** Define the Playwright-targeted `TestBrowserTagGuard` (in `internal/wswhiteboard` and `internal/mcp`) by the `wsdashboard/browser_tag_guard_test.go` pattern. It parses each `*_test.go` build constraint, requires the `browser` tag on every `*_browser_test.go`, and fails any default-buildable test file that references Playwright (`WS_PLAYWRIGHT_MODULE`, `CODE_BLOCK_PLAYWRIGHT_MODULE`, `WS_VIEWED_PERF_PLAYWRIGHT`, `WS_VIEWED_PERF_CHROMIUM`, or `chromium.launch`). Plain `exec.LookPath("node")` stays allowed. The `wsauditstore` speed target is a measured outcome, recorded against the (2849) baseline. Its only hard bar: default `go test -race -count=1 ./internal/wsauditstore` passes with no `-timeout` override, that is, within Go's 10m default.
  - Rejected: Copying `wsdashboard`'s node-process ban (already rejected under (2846)); a tighter fixed numeric `wsauditstore` threshold (depends on the machine, and an exact number would be arbitrary).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Zero production behavior or wire-contract changes (T0/n/a):** Wave 1 edits test files, `agents-plugin-tool/scripts/ci-test-shard.sh`, and repo-local manuals (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`) only. Do NOT edit `session_archive_evict.go`, `session_archive_migrate.go`, or `wsredact.Redact`.
- **macOS `/bin/bash 3.2` compatibility:** `scripts/ci-test-shard.sh` must not use `declare -A`, `${v,,}`, `mapfile`, or `wait -n` (per machine note `gotcha.macos-bash32-assoc-array` and `ci-test-shard.sh:76-77`).
- **Preserve existing contract guards:**
  - `TestCITestShardSelection` (`internal/wsrsrc/ci_contract_test.go:116-161,428-430`) must remain green (caching `verify` still emits 1 `go test -tags=... -list .` per unique package/lane and 1 `go list -tags=... ./...` per lane, and `verify` still runs `generate-package-assets.py` + `--check` when `CI_TEST_SHARD_PREPARED_ASSETS` is unset).
  - `TestGitFixtureTemplateCopyIsolation/sparse-checkout-and-temp-config-path-cache-key` (`internal/mcp/git_test_fixtures_test.go:433-458`) must remain green unchanged.
  - `TestTestwaitRatchet` (`internal/wstestutil`) must remain green without adding new `time.Sleep` or baseline rows.
- **No CI coverage regression:** Every test moved behind `//go:build heavy` or `//go:build browser` must still compile and pass under `ci-test-shard.sh` (`-tags=heavy,browser` / `-tags=browser`). Every invariant moved to `heavy` in `wsdashboard` or `wsauditstore` must retain a fast small-scale untagged behavioral counterpart that executes in default `go test -race`.
- **No Wave 2 / Wave 3 scope creep:** Do not perform package-wide `t.Parallel()` fixture refactors in `wsdashboard`/`mcp`, do not add blind `t.Parallel()` to `wsauditstore`, do not break `wsagent -> wsdashboard` prod imports, and do not introduce a shared Playwright browser pool in this ticket.

## Prior Decisions

- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Result): "Selective build-tag isolation follows Phase 1; do not bulk rewrite the module's 1,724 test files. Mixed unit/integration files require extracting heavy entries rather than hiding their fast tests behind a tag" — bearing: constrains
- 261201-chore-ci-timing-reform (2026-12-02, section): "Keep synchronization, mock-clock logic and operation-count contracts in default/heavy coverage while making real elapsed-time measurements opt-in." — bearing: supports
- 260924-chore-review-sweep-test-and-naming-minors (2026-09-25, Result): "Config isolation. internal/mcp runTestMain, a new internal/wsconfig/main_test.go TestMain, and cmd/ws-mcp TestMain set WS_CONFIG_HOME to an empty temp dir" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | cmd/ws-mcp, internal/mcp, internal/wsdashboard, internal/wsauditstore, internal/wswhiteboard, scripts/ci-test-shard.sh, ai-docs/manuals/testing.md |
| scope.surface | cross-module | test files in 5 Go packages plus a shell script and 2 manuals; no exported production symbol |
| scope.new_public_symbol | no | none; only test helpers and TestBrowserTagGuard |
| scope.new_type_contract | no | none |
| scope.test_surface | new-files | new *_heavy_test.go, *_browser_test.go, browser_tag_guard_test.go in wswhiteboard and mcp |
| complexity.reuse_points | confirmed | internal/wsdashboard/browser_tag_guard_test.go TestBrowserTagGuard; cmd/ws-mcp/meta_cutover_bins_heavy_test.go sync.Once pattern; wsdashboard archiveMigrationFixture |
| complexity.side_effect_risk | moderate | shared once-built binary and package-level gitconfig can leak state across tests; ci-test-shard.sh must stay bash 3.2 safe |
| risk.correctness | moderate | splitting wsauditstore and mixed whiteboard tests must keep every invariant under default and heavy/browser tags |
| risk.fit | moderate | wsauditstore has 0 heavy tags today and 49 test files; twins need reduced-parameter design |
| risk.test | high | -race runs of 15-47 min per package must be re-measured; CI heavy/browser lanes must still compile |
| risk.security_or_contract | low | T0 test, script, manual scope only; session_archive_evict.go, session_archive_migrate.go and wsredact untouched |

## Phases

### Phase 1: Land Wave 1 test-cycle quick wins and record empirical before/after timings

Deliver all settled Wave 1 optimizations across `cmd/ws-mcp`, `internal/mcp`, `internal/wsdashboard`, `internal/wsauditstore`, `internal/wswhiteboard`, `scripts/ci-test-shard.sh`, and `ai-docs/manuals/{testing,frontend-authoring}.md`:

1. **Shared once-built `ws-mcp` test binary (`cmd/ws-mcp` & `internal/mcp`):**
   - Add a `sync.Once`-cached plain `ws-mcp` binary builder in `cmd/ws-mcp` (cleaned up in `TestMain`).
   - Route `main_test.go` (20 callers), `mailbox_test.go` (`buildWsMCPMailboxTestBin`, 33 callers), and `holder_test.go` `TestHolderCLIGrammarBeforeEffectsAndStandaloneService` when `holderCLIRace` is false (`holder_test.go:44-46`; `holder_norace_test.go:5` / `holder_race_test.go:5`) to the shared read-only binary path. Keep the existing `testing.Short()` skip in every routed helper.
   - Route `dashboard_test.go` `buildDashboardTestBin(t, "")` (27 callers with empty `ldflags`; `dashboard_test.go:98-107` delegates to `buildDashboardTestBinLD(t, "")`) to a fast `t.TempDir()` copy of the shared binary so `os.Remove`/`os.Rename` (`hosted_launcher_lifecycle_test.go:110-119`) and `.metadata.json` sidecar writes (`launcher_proxy_test.go:43`) remain isolated; the copy must not preserve the shared binary's mtime, because `TestServeReplacesOlderSameVersionBuildWithoutPingPong` (`dashboard_heavy_test.go:213-218`) back-dates only the custom-ldflags `oldBin` and relies on the empty-ldflags `newBin` being newer. Keep custom version/`-ldflags` builds untouched: 9 `buildDashboardTestBin(t, "<version>")` call sites (`daemon_start_serve_test.go:173,294,415`, `daemon_start_serve_windows_test.go:41`, `dashboard_heavy_test.go:166`, `holder_core_cutover_test.go:63`, `holder_lock_inprocess_test.go:432`, `holder_pty_generation_test.go:26`, `hosted_launcher_lifecycle_test.go:98`) plus `buildDashboardTestBinLD(t, "-X main.sourceCommit=older-build")` at `dashboard_heavy_test.go:213`. Also keep `-race` `holder_test.go`, `meta_cutover_bins_heavy_test.go`, and `runtime_dev_only_test.go` untouched.
   - Share a single `sync.Once`-built `../../cmd/ws-mcp` binary across `internal/mcp/server_exec_locked_test.go:169,361` (cleaned up in `runTestMain`).

2. **`internal/mcp` `initGit` / `testGitEnvKey` template cache recovery:**
   - Replace per-test `t.TempDir()` gitconfig creation in `setTrackerGitEnv(t)` (`tracker_host_test.go:31-39`) with a single package-level temp `gitconfig` file cleaned up in `runTestMain`.
   - In `TestMain` (`server_test.go:33-88`), set `GIT_CONFIG_NOSYSTEM=1` and a clean package-level `GIT_CONFIG_GLOBAL` (inheriting only detected `init.defaultBranch` once at startup if present) so host `~/.gitconfig` `[include`/`~/` entries never invalidate all 451 `initGit` template lookups. Keep `TestGitFixtureTemplateCopyIsolation` passing unchanged.

3. **Heavy mega-scale stress isolation (`internal/wsdashboard` & `internal/wsauditstore`):**
   - **`internal/wsdashboard`:** Move `TestArchiveMigration7515ResumeAndBoundedRestart` (`session_archive_ladder_test.go:155-203`) into `session_archive_ladder_heavy_test.go` with `//go:build heavy`, and keep a fast untagged `TestArchiveMigrationResumeAndBoundedRestart` (`n = 700` sessions) asserting the exact same contract (batch `64` classification crash/resume at `fixture00063`, multi-pass `32` eviction, `hotCount() == 500`, `registrationReads == 0`, hydrated `Load` returning `500` index rows and `0` records). Leave `session_archive_evict.go` and `session_archive_migrate.go` untouched.
   - **`internal/wsauditstore`:** Move the multi-MiB / 3,000–20,000-event stress fixtures (`retention_test.go`, `store_test.go`, `prepare_test.go`, `idle_unload_test.go`, `archive_buffer_test.go`, `offset_batch_test.go`, `retention_stall_candidate_test.go`, `view_test.go`, `window_read_test.go`) into `*_heavy_test.go` files tagged `//go:build heavy`, while retaining fast small-scale untagged behavioral twins covering every single contract/invariant (cap drops, LRU/active-ring eviction, bounded header/control folding, sparse losses, NUL/redaction meta sizing, cold reload protection during unload flush, incompressible gzip buffering, pinned recovery, stall candidates, window reads) with reduced payload/cap parameters so default `go test -race ./internal/wsauditstore` completes in minutes while `-tags=heavy` preserves full scale stress coverage. Do NOT add `t.Parallel()` to `wsauditstore`.

4. **Shard verify caching, asset-prep deduplication, and Playwright `//go:build browser` guards:**
   - **`agents-plugin-tool/scripts/ci-test-shard.sh`:** Cache `go test -list .` once per `(lane_tag, pkg)` (`42 -> 8` calls) and `go list` once per `lane_tag` (`14 -> 2` calls) using bash 3.2-safe files under `$phase_tmp/`. Keep `TestCITestShardSelection` green.
   - **`ai-docs/manuals/testing.md` & `ai-docs/manuals/frontend-authoring.md`:** In `testing.md:147-149`, run `generate-package-assets.py` (with `--check`) once and pass `CI_TEST_SHARD_PREPARED_ASSETS=1` to `verify` and `lite all`; in `frontend-authoring.md:210-212`, clarify that `npm run --prefix frontend verify` already covers `TestFrontendSourceContract` so authors only run remaining `frontendcontract` tests when needed.
   - **`internal/wswhiteboard` & `internal/mcp`:** Add `//go:build browser` to all 29 dedicated Playwright files in `internal/wswhiteboard` (includes `viewed_performance_test.go` and `wref_appearance_test.go`, whose names lack `_browser_`; excludes plain-Node `stream_script_test.go`), split the 3 mixed files (`history_range_click_test.go`, `pill_layout_test.go`, `topic_header_hover_test.go`) so `*Browser` tests live in `*_browser_test.go` (`//go:build browser`) while fast unit tests remain untagged, add `//go:build browser` to `internal/mcp/dashboard_history_waterfall_browser_test.go`, and add Playwright-targeted `TestBrowserTagGuard` in both `internal/wswhiteboard` (preserving the 27 fast plain-Node JS unit files untagged) and `internal/mcp`.

#### Verification Expectations

- Baseline first (2849): before editing, record untagged `-race` wall clock for `./cmd/ws-mcp`, `./internal/mcp`, `./internal/wsdashboard` (suite and `TestArchiveMigration7515ResumeAndBoundedRestart`), `./internal/wsauditstore`, and the `ci-test-shard.sh verify` wall clock plus its `go test -list` and `go list` invocation counts, all on the unmodified base commit.
- Workstream checkpoints (2848): item 1 is done when `./cmd/ws-mcp` and `TestExecLocked*` pass. Item 2 is done when `TestGitFixtureTemplateCopyIsolation` passes and `./internal/mcp` passes. Item 3 is done when the `heavy`-tag runs below and the untagged `-race` runs of `./internal/wsdashboard` and `./internal/wsauditstore` pass. Item 4 is done when `TestCITestShardSelection` passes, both `TestBrowserTagGuard`s pass, and the `-tags=browser` compile passes.
- `go test -count=1 ./internal/wsrsrc -run TestCITestShardSelection` passes.
- `go test -count=1 ./internal/mcp -run 'TestGitFixtureTemplateCopyIsolation|TestBrowserTagGuard|TestExecLocked'` passes.
- `go test -count=1 ./internal/wswhiteboard -run TestBrowserTagGuard` and `go test -tags=browser -run '^$' ./internal/wswhiteboard ./internal/mcp` pass.
- `go test -tags=heavy -run 'TestArchiveMigration7515ResumeAndBoundedRestart' ./internal/wsdashboard` and `go test -tags=heavy -run '^$' ./internal/wsauditstore` (plus focused heavy runs in `wsauditstore`) compile and pass.
- Untagged `go test -race -count=1` passes on `./internal/wsauditstore`, `./cmd/ws-mcp`, `./internal/wswhiteboard`, `./internal/wsdashboard` (or targeted `TestArchiveMigrationResumeAndBoundedRestart` + full suite), and `./internal/mcp`.
- `go test -count=1 ./internal/wstestutil -run TestTestwaitRatchet`, `go vet ./...`, and `GOOS=windows go vet ./...` pass.
- Record concrete empirical before/after wall-clock measurements in `### Result` for `cmd/ws-mcp`, `internal/mcp`, `internal/wsdashboard` (`TestArchiveMigration*` and suite), `internal/wsauditstore`, and `ci-test-shard.sh verify`.

### Result (2deea865cd) - 2026-12-14

All four workstreams landed on `impl/develop/grill-nappy-pagan` (`a97fd9c60f..2deea865cd`). Only test files, `scripts/ci-test-shard.sh`, and two repo-local manuals changed (T0/n/a). Production code is unchanged, including `session_archive_evict.go`, `session_archive_migrate.go`, and `wsredact`.

**Workstream commits (2848):**
- **WS1 — `d749d58b3a` + `94c9dfb044`.** A shared plain `ws-mcp` binary, built once via `sync.Once` and removed in `runTestMain`, now serves 83 call sites:
  - 20 in `main_test.go`, 33 via `buildWsMCPMailboxTestBin`, and 1 in the non-race holder grammar test.
  - 27 empty-ldflags calls to `buildDashboardTestBin(t, "")`. These receive a fresh-mtime `t.TempDir()` copy with mode 0755.
  - 2 identical `../../cmd/ws-mcp` builds in `internal/mcp/server_exec_locked_test.go`.
  - Custom-ldflags builds, the `-race` holder build, `meta_cutover_bins_heavy_test.go`, and `runtime_dev_only_test.go` are unchanged.
  - `94c9dfb044` reverts a `testing.Short()` skip that the leaf had added to `TestExecLockedLegacyLaneTolerance`. The skip would have changed lite-lane coverage.
- **WS2 — `570de8d8ec`.** `setTrackerGitEnv` now points every test at one package-level gitconfig, so its path stays stable for the `testGitEnvKey` cache.
  - `runTestMain` sets `GIT_CONFIG_NOSYSTEM=1` and a clean global gitconfig that inherits only the host's `init.defaultBranch`.
  - New `TestSetTrackerGitEnvSharesCacheKey` pins `ok=true` and an identical key across tests.
  - `TestGitFixtureTemplateCopyIsolation` is untouched.
- **WS3 — `155fde2daf`.**
  - **wsdashboard.** `TestArchiveMigration7515ResumeAndBoundedRestart` moved to `session_archive_ladder_heavy_test.go` (`//go:build heavy`). New untagged `TestArchiveMigrationResumeAndBoundedRestart` runs at n=700.
    - Both tests share `runArchiveMigrationResumeAndBoundedRestart(t, n)`.
    - It checks: batch 64 with crash/resume at `fixture00063`, ceil(n/64) batches, pass cap 32 (move steps ≥ ceil((n−500)/32)), `hotCount()==500`, `registrationReads==0`, and `Load` returning 500 rows and 0 records.
  - **wsauditstore.** The 31 highest-cost stress tests (chosen by measured `-race` cost, not by the ticket's file list) each became a shared body `test<Name>(t, stressScale)`.
    - `<Name>` (in a `*_heavy_test.go`, `//go:build heavy`, name unchanged) runs it at full scale. The untagged `<Name>Small` runs it at quarter-scale caps, bodies, and payloads.
    - `openUnclamped` installs the scaled limits through the existing unexported `Options.scanBefore` seam.
    - Two tests whose `time.Sleep` sites are pinned in the testwait baseline (`TestControlOnlyRingsAreEvictableAndTombstonesGoLast`, `TestInfoColdReloadProtectsRetainedEventsFromEvictDuringUnloadFlush`) keep their name and file. They run at `defaultStress` (quarter scale untagged, full scale under `-tags heavy`).
    - Not reduced, because production constants with no test seam pin their scale: `TestPrepareRedactionStageSizesTheExactMetaMarker`, the two `TestArchiveWriteBuffer*` multi-chunk tests, and `StoreLostSetFolds` n=3000 (`lostBudget`).
    - No `t.Parallel()` was added.
- **WS4.**
  - `6ace277003` (manuals): `testing.md` now generates and checks assets once, then passes `CI_TEST_SHARD_PREPARED_ASSETS=1` to `verify` and `lite all` (3 asset runs → 1). `frontend-authoring.md` notes that `npm run verify` already runs `TestFrontendSourceContract*`.
  - `2e1e29e7e8` (script): `ci-test-shard.sh` caches `go list` per lane and `go test -list .` per (lane, pkg) under `$phase_tmp/cache`. It publishes each entry atomically (tmp file + mv), propagates errors, and stays `/bin/bash` 3.2 safe.
  - `9c28a3e1fc` (browser tags):
    - `//go:build browser` on 30 dedicated `internal/wswhiteboard` files: the 29 in the ticket plus `commented_status_browser_test.go`, which TestBrowserTagGuard requires because of its `_browser_test.go` suffix. It is an env-gated capture fixture that skips by default.
    - The 3 mixed files were split into `*_browser_test.go` files, and `internal/mcp/dashboard_history_waterfall_browser_test.go` is tagged.
    - Its `WS_PLAYWRIGHT_MODULE` env-scrub exemption moved into a browser-tagged `init()`.
    - Untagged `TestBrowserTagGuard` was added in both packages.
    - Untagged `wswhiteboard` test count went from 999 to 964 (36 tests moved behind the tag, offset by the new guard).
  - `2deea865cd`: review fix, described under Review below.

**Before/after wall clock (2849).**
- Machine: the same Mac with 16 cores.
- Command lines: identical on both sides, `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT go test -race -count=1 [-v] <pkg>` under `ws/exec.locked`.
- "Before" checkout: a pooled checkout of unmodified `a97fd9c60f`.
- Concurrent load: sibling shipping tracks kept the 1-minute load average between about 8 and 58 throughout (mostly 13–25). Before and after runs often overlapped each other and other tracks' jobs. Treat deltas under about 10% as noise.

| Target | Before | After | Load (start→end) |
|---|---|---|---|
| `./cmd/ws-mcp` | 1,493s (pass) | 1,213s (pass), −19% | 13→21 / 18→10 |
| `./internal/mcp` | 2,089s (pass, 3rd attempt) | 2,029s (pass), ≈3% | 21→58 / 19→36 |
| `./internal/wsdashboard` suite | 2,272s | 1,890s, −17% | 23→9 / 9→9 |
| `TestArchiveMigration*` (wsdashboard, `-race`) | 7515 variant 489.7s | n=700 twin 6.0s; 7515 under `-tags heavy` (non-race) 29.7s | — |
| `./internal/wsauditstore` | 817s (over Go's 10m default) | 347s (pass with no `-timeout`), −58% | 18→20 / 21→23 |
| `ci-test-shard.sh verify` | 205s; 42 `go test -list`, 14 `go list` | 35s; 8 `go test -list`, 2 `go list` | 19→17 / — |

Notes on the `internal/mcp` rows:
- Two before attempts failed for reasons that predate this change:
  - Run 1 hung and hit the 60m timeout (3,985s wall). Several `git_merge` subtests were blocked on stuck git subprocesses for 28 minutes.
  - Run 2 hit the 40m timeout (2,644s). It had the same hang, preceded by `ThreadSanitizer: CHECK failed: tsan_rtl.cpp:94` in a race-instrumented child, which exited with code 66.
- After run 1 (2,029s) failed once from the same TSan runtime CHECK, in `TestMergeSizeWarningEdgeCases/pure-rename-silent`. That subtest passed `-race -count=3` in isolation, and after run 2 passed cleanly.
- The roughly 3% `internal/mcp` gain is within noise. This host's global gitconfig has no `[include` or `~/` entries, so the host-isolation half of (2845) has no slowdown to remove on this machine. Its benefit applies to hosts whose gitconfig does have them.
- The leaf measured the targeted `-run 'TestGitSearch|Tracker'` selection at 93.9s before and 91.8s after (non-race).

**Checkpoint verification.** All commands ran under `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT`. All passed unless stated otherwise.
- **WS1:**
  - `-race ./cmd/ws-mcp`: pass.
  - `go test ./internal/mcp -run TestExecLocked`: pass.
  - `-short -run TestExecLockedLegacyLaneTolerance`: pass.
  - `-tags heavy TestServeReplacesOlderSameVersionBuildWithoutPingPong`: pass.
- **WS2:** `TestGitFixtureTemplateCopyIsolation|TestSetTrackerGitEnvSharesCacheKey|TestGitSearch|Tracker*` and `-race ./internal/mcp`: pass.
- **WS3:**
  - `-race -run TestArchiveMigration ./internal/wsdashboard`: pass.
  - `-tags heavy -run TestArchiveMigration7515ResumeAndBoundedRestart`: pass.
  - `-tags heavy -run '^$' ./internal/wsauditstore`, plus a focused heavy run of all 31 full-scale tests and `TestRetentionPolicy.*`: pass.
  - Every Small twin, `-count=10`: pass.
  - Untagged `-race ./internal/wsauditstore`: pass.
  - Untagged `-race ./internal/wsdashboard`: everything passed except `TestCompanionBuiltinsShared`, which predates this change (see Pre-existing failures).
- **WS4:**
  - `TestCITestShardSelection`: pass.
  - Both `TestBrowserTagGuard`s, untagged and `-tags=browser`: pass.
  - `go test -tags=browser -run '^$' ./internal/wswhiteboard ./internal/mcp`: pass.
  - Untagged `-race ./internal/wswhiteboard`: pass, 507s.
  - `TestPillGrowBrowser` and `TestTopicHeaderHoverBrowser` with Playwright: pass.
  - `/bin/bash -n scripts/ci-test-shard.sh`: pass.
- **Module-wide:**
  - `go vet ./...`: pass.
  - `GOOS=windows go vet ./...`: pass.
  - `go test ./internal/wstestutil -run TestTestwaitRatchet` at `2deea865cd`: pass, with no new baseline rows.
  - `go vet -tags=heavy,browser` on every touched package: pass.

**Pre-existing failures.** All reproduced on unmodified `a97fd9c60f`, and none involves a file this ticket touched:
- `wsdashboard` `TestCompanionBuiltinsShared` fails every time, on base and after (wrong companion bundle order).
- The base run also failed `TestCompanionBrainActivityRailSSEInitialHydrationLiveAndHandoffClear` (data race) and `TestInsightsPageTouchesNoFiles`. Neither recurred in the after run.
- `go vet -tags=heavy,browser ./...` fails at `internal/wsdashboard/lock_pool_bootstrap_browser_test.go:48`: `testing.Context` requires go1.24, but the file builds as go1.23.
- The `internal/mcp` git_merge hang and the TSan CHECK crash described above.

**Review.**
- `code-review-performance:medium`: clean, with 4 Minor findings.
- `code-review-lite` found one Important: `TestReplyPairLazyTargetFragment`, a pure-Go test, was hidden behind `browser`. `2deea865cd` fixed it by moving the test and its fixture helpers into untagged `reply_pair_lazy_target_test.go`, verified untagged, with `-tags=browser`, and under `-race`.
- A fresh confirmation `code-review-lite` over `9c28a3e1fc..2deea865cd` returned **CLEAR**. It confirmed the move is verbatim and that no other non-Playwright test is hidden behind the tag. `TestCommentedStatusCaptureFixture` is a manual env-gated capture helper, and the reviewer judged its exclusion from untagged runs acceptable.
- Minor findings left as-is:
  - `TestSetTrackerGitEnvSharesCacheKey` gives a misleading message when `GIT_DIR` is exported.
  - The n=700 twin hard-codes the production 64/32 constants.
  - The Small twins run below the production clamp floors; only the heavy tests cover the clamped configuration.
  - The browser-guard needles are literal strings.
  - `copyExecutableFile` has an ETXTBSY window on Linux if the tests ever run in parallel.
