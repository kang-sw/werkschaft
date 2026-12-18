---
title: "CI 테스트 픽스처(Branch A) 및 Windows 샤드 타임아웃 안정화"
---

# CI Test Fixture (Branch A) and Windows Shard Timeout Stabilization

## Background

During the v0.55.12 CI Run #1 disproof (`ws-mcp-ci.yml`, run `50330986057`, `headSha` `a970200bd49fb10ac8c6099138f7b236341952fd`), a full 3-shard audit separated production/packaging blockers from test-harness and CI-budget issues:

- Already landed on `develop`:
  - **B1 (`ad845df37346`):** `agents-plugin-tool/internal/wsagent/daemon_start.go` now closes `d.virtualGroups` in `cleanupBeforePublish`, addressing the Windows `virtual_groups.sqlite` TempDir cleanup lock seen in Cluster A7.
  - **C1 (`36bf30f52d58`):** `agents-plugin-tool/scripts/ci_retry.py` forces UTF-8 stdout/stderr on Windows cp1252.
- Remaining on `develop` (`1837a25218e6d6c9e5993ef45487ac2eda2352f0`) and targeted by this ticket:
  1. **31 `wsdashboard` Branch A test/fixture failures** (clusters A1–A6, A8–A11) caused by stale inline/shared Node JS extractors omitting transitive helpers (`boardLone`, `topicKey`, `closedSettled`, `wsApplyDisabledHarnessBadgesInUpdates`, `boardChoiceResets`), Windows CRLF/source-boundary extraction bugs (`Unexpected identifier 'bind'`), missing Node globals/stubs, stale asset-contract matchers, and usage-cost test expectation/fixture failures — plus verification of the **2 A7 tests** on `develop` post-B1.
  2. **1 `wscred` Windows JSON path test failure** (`rest-0`: `TestReadPiOpenRouterFingerprintCases/no_command_or_env_expansion`) embedding unescaped Windows backslashes inside raw JSON literals.
  3. **1 `wsagent` PiRPC isolation cleanup race** (`wsagent-0`: `TestPiRPCShardSharedAndDedicatedIsolation`), where CI Run #1 failed despite `0f1fd282ec` already being on `develop` (note that `e130deeecf` exists on `track/0.56` only and is not on `develop`).
  4. **2 zero-failure Windows 840-second shard watchdog timeouts** (`wsagent-3` and `rest-1`) in `.github/workflows/ws-mcp-ci.yml`.

## Decisions

Per the Owner's standing directive for autonomous low-risk CI soak and test-harness stabilization (`pref.low-risk-autonomy-ci-soak-and-sweeps`, 2026-12-16), the following low-risk technical decisions are settled:

- **Strict test/fixture and CI-workflow boundary (no production behavior changes):** Scope changes exclusively to test/fixture files under `agents-plugin-tool/` and shard matrix definitions in `.github/workflows/ws-mcp-ci.yml`. Do not modify production runtime behavior under this ticket. If diagnosis of any cluster — particularly A10 (`usage_cost_ingest_test.go` / `usage_cost_test.go`) or `wsagent-0` (`pirpc_shard_test.go`) — uncovers a genuine production bug rather than a test/fixture/timezone/expectation defect, stop and report `blocked` with `next: revise` so the defect is split and triaged cleanly.
  - *Rejected:* Weakening test assertions to mask failures, or silently patching production behavior inside a test-stabilization chore.
- **Compatibility tier: T0 (transparent):** No MCP tool or argument, `/mcp` hello, SQLite store shape, tracker event, config/rsrc manifest, or runtime wire behavior changes. Test harness corrections and GitHub Actions shard scheduling are invisible to released binaries.
- **Shared-extractor-first fixes for `wsdashboard` Node suites:** Repair shared extraction helpers (`streamClientFuncs`, `dashboardFuncs`, `selectionActualSource`/`runSelectionRuntime`, `whiteboardBridgeFunctions`, and shared Node globals) so dependent tests inherit complete transitive helpers and CRLF-safe extraction rather than duplicating fragile inline stubs across test files.
- **Windows shard matrix headroom while keeping the 840s watchdog strict:** Increase Windows shard counts in `.github/workflows/ws-mcp-ci.yml` from `wsagent: 4 -> 5` and `rest: 2 -> 3`, keeping `WS_SHARD_DEADLINE_SEC=840` unchanged so per-shard work decreases without relaxing hang detection.
  - *Rejected:* Raising `WS_SHARD_DEADLINE_SEC` beyond 840s (masks real hangs and slows failure detection) or immediately doubling Windows runners (`6`/`4` kept only as a future fallback if `5`/`3` still crowds 840s).
- **Target branch isolation (`develop` only):** Land this ticket on `develop` only; do not modify `release/0.55.12` or `track/0.56`.

## Constraints

- **Implementation conventions (required reading before editing):**
  - `ai-docs/manuals/testing.md` — unified 1m/3m wait criteria (`wstestutil.Wait`/`WaitSignal`/`WaitContext`), zero new `time.Sleep`/raw timers/unbaselined waits, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green with zero new baseline rows, and OS/CI parity (no POSIX-only permissions/path assumptions; no `node`/`npm` outside allowed browser/Node-harness patterns).
  - `ai-docs/manuals/frontend-authoring.md` — no new per-test timeout literals or fixed sleeps in JS/Node test fixtures.
  - `ai-docs/manuals/release-compatibility.md` — strictly T0; zero cross-version surface changes.
  - `ai-docs/manuals/performance.md` — no leaked handles, temp dirs, or child processes in tests.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped plugin/MCP surfaces untouched.
- **Out of scope:**
  - Production code changes (if proven necessary for A10 or `wsagent-0`, escalate via `blocked` / `next: revise`).
  - `release/0.55.12` and `track/0.56` branches.
  - `.github/workflows/werkschaft-tauri-build.yml` and `scripts/ci_retry.py` (already handled by C1 `36bf30f52d58`).
  - Triggering live GitHub Actions runs (worker verifies locally and via cross-compilation; Windows ThinkPad native execution and CI runs are lead-managed).

## Phases

### Phase 1: Repair Branch A Test Fixtures, Verify A7 & PiRPC Isolation, and Split Windows CI Shards

Resolve all remaining CI Run #1 Branch A test/fixture failures, verify the A7 post-B1 cleanup seam, stabilize the `wscred` and `wsagent` test failures, and add one Windows shard each to the `wsagent` and `rest` CI matrices.

#### 1. `wsdashboard` shared JS/Node fixture extractors (A1–A6, A9, A11 — 27 tests)

Locate each helper and test by symbol name under `agents-plugin-tool/internal/wsdashboard/`:

- **A3 (5) + A9 (1) — shared stream client extraction:** Update `streamClientFuncs` (in `stream_page_browser_test.go`) and/or `dashboardFuncs` (in `tracker_store_registry_fixtures_test.go`) to include the missing transitive helpers `wsApplyDisabledHarnessBadgesInUpdates` and `boardChoiceResets`.
  - Tests: `TestBoardTopicsClientHiddenAndRecovery`, `TestEntryRowsClientRecovery`, `TestPanelRowsClientRecovery`, `TestRailRowsClientRecovery`, `TestTreeRowsClientRecovery`, `TestStreamKeyedRegionSingleParse`.
- **A4 (11) — platform-neutral selection source extraction:** Fix `selectionActualSource` / `runSelectionRuntime` (in `selection_composer_test.go`) so JS extraction normalizes `\r\n` to `\n` and extracts complete function/statement boundaries across both LF and CRLF inputs, preventing `SyntaxError: Unexpected identifier 'bind'` in Windows Node VM. Add a focused regression test feeding CRLF-normalized source through the extractor so macOS/Linux test runs guard Windows CRLF parity directly.
  - Tests: `TestComposerShowsTopicNoteChips`, `TestComposerSendCommitsPopupBeforeReadingTopics`, `TestComposerPanelNotesSendWithoutProse`, `TestComposerHashPSuffixTopicStaysSeparateFromPanel`, `TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel`, `TestSelectionAutoTagFollowsMemoInput`, `TestSelectionSessionSendChords`, `TestSelectionComposerPopupImagesAndOwnership`, `TestSelectionComposerPopupLifecycle`, `TestSelectionComposerSendSnapshotsAndCancel`, `TestSelectionComposerDraftTextOnlyAndLostBytes`.
- **A2 (2) + A11 (1) — whiteboard bridge and LoAF Node fixtures:** Update `whiteboardBridgeFunctions` (in `whiteboard_bridge_test.go`) and the history fixture (`history_images_script_test.go`) to include transitive `topicKey` and `closedSettled`; repair the test fixture/source boundary for `TestFrontendLoafPhase1Contracts` (in `frontend_node_suites_test.go`).
  - Tests: `TestBoardHistoryHooksSurroundSSESwap`, `TestFrontendLoafPhase1Contracts`, `TestClosedHistoryRetriesAcrossImageStampChangesUnderNode`.
- **A1 (3) — inline `boardLone` morph fixtures:** Update the inline morph test fixtures (or route through a shared test helper) to include the current `boardLone` morph helper.
  - Tests: `TestBoardKeepsATopicByItsHash` (`board_topic_hash_test.go`), `TestBoardClosingTopicFolds` (`board_close_fold_test.go`), `TestBoardPinnedClosedPagesCount` (`cards_contracts_3_test.go`).
- **A5 (2) — Node suite browser/backend globals:** Initialize the minimal required browser/backend globals in the shared Node test harness (or route both tests through the common Node fixture).
  - Tests: `TestFrontendRailLayoutContracts` (`frontend_node_suites_test.go`), `TestFrontendSettingsSectionNodeSuite` (`macos_word_nav_browser_test.go`).
- **A6 (2) — outbox inline Node fixture stubs:** Add minimal `window` and `WsCapsules.skipAttachment` stubs to the inline `dashboard.js` outbox test fixture.
  - Tests: `TestOutboxBubbleHydratesUserCommandCard`, `TestOutboxParsesUserCommandAddBlock` (`user_command_view_browser_test.go`).

#### 2. `wsdashboard` asset/usage contracts and A7 verification (A7, A8, A10 — 6 tests)

- **A8 (2) — asset-contract matchers:**
  - `TestDashboardConfirmation` (`confirmation_test.go`): refine the no-native-`confirm()` check so comment text such as `"zero window.confirm"` in `dashboard-settings-companion-packs.js` does not trigger a false positive, while still rejecting real `confirm(` / `window.confirm(` calls.
  - `TestMockupFrameMountUnmountReuseAndSearch` (`mockup_frames_test.go`): update the stale `paletteBodyText` asset marker expectation to the current `paletteText` contract.
- **A10 (2) — usage-cost test diagnosis & fixture repair:**
  - Inspect `TestUsageCostIngestDeferredLookupFaultRetryAndReplay` (`usage_cost_ingest_test.go`) and `TestUsageCostProjectionMixedSourcesPartialCatalogAndJSON` (`usage_cost_test.go`) against the current deferred-lookup/replay and mixed-source usage-cost implementation (checking for timezone/date-boundary or fixture-shape drift).
  - Fix the test fixtures/expectations only if verified test-only; if a genuine production defect in usage-cost ingest or projection is found, stop and report `blocked` with `next: revise`.
- **A7 (2 — post-B1 verification):**
  - Verify `TestIndexRegistrationFailedStartupUninstallsListener` (`index_registration_test.go`) and `TestPublicationFailureRunsBeforeUnlockAfterAgentsStop` (`daemon_replace_startup_test.go`) pass cleanly on `develop` (where B1 `ad845df37346` already closes `d.virtualGroups` on rollback). Only add test cleanup barriers if an independent test-owned handle leak is observed.

#### 3. Non-`wsdashboard` CI Run #1 failures (`rest-0`, `wsagent-0` — 2 tests)

- **`rest-0` (`wscred` Windows JSON backslash path):** Fix `TestReadPiOpenRouterFingerprintCases/no_command_or_env_expansion` in `agents-plugin-tool/internal/wscred/pi_openrouter_test.go` to construct JSON via `json.Marshal` (or normalize paths with `filepath.ToSlash`) instead of interpolating raw Windows paths into JSON string literals. Add an explicit subtest/check with backslash-containing paths (`\t`, `\U`) so POSIX runs guard the Windows escaping invariant.
- **`wsagent-0` (PiRPC isolation cleanup race):** Inspect `TestPiRPCShardSharedAndDedicatedIsolation` (`agents-plugin-tool/internal/wsagent/pirpc_shard_test.go`) and `pirpc_shard_fixture_test.go` on `develop` (which already includes `0f1fd282ec` but NOT `track/0.56`-only `e130deeecf`). Identify why CI Run #1 still hit a cleanup/owner-lock race around `StopAllFenced` and stabilize the test fixture's lock-release / teardown synchronization with `wstestutil.Wait` per `ai-docs/manuals/testing.md`. Escalate `blocked` (`next: revise`) if diagnosis proves a production RPC defect rather than a fixture cleanup race.

#### 4. Windows CI shard matrix split (`.github/workflows/ws-mcp-ci.yml`)

- Increase Windows shard counts in `.github/workflows/ws-mcp-ci.yml`:
  - `wsagent` Windows matrix: `4 -> 5` shards (indices `0..4`, shard total `5`).
  - `rest` Windows matrix: `2 -> 3` shards (indices `0..2`, shard total `3`).
- Keep `WS_SHARD_DEADLINE_SEC=840` unchanged across both jobs.
- Keep shard indices, matrix totals, and job naming consistent across the workflow file.

#### Verification

- Run focused and repeated `-race` verification (`go test -race -count=1`) covering all 35 named tests across `./internal/wsdashboard`, `./internal/wscred`, and `./internal/wsagent` (using `ws/exec.locked` for multi-package/heavy `-race` runs and `ws/exec.shell` for narrow `-run` loops).
- Run `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` and confirm zero new violations and zero new ratchet baseline rows.
- Verify Windows cross-compilation of affected test binaries: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c ./internal/wsdashboard ./internal/wscred ./internal/wsagent` (removing temporary `.test.exe` outputs).
- Validate `.github/workflows/ws-mcp-ci.yml` YAML syntax and confirm every Windows `wsagent` (`0..4` of `5`) and `rest` (`0..2` of `3`) matrix entry aligns with its shard total and `WS_SHARD_DEADLINE_SEC=840`.
