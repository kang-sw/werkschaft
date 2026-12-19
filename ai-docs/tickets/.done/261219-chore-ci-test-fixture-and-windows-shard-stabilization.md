---
title: "CI 테스트 픽스처(Branch A) 및 Windows 샤드 타임아웃 안정화"
related:
  - 261216-bug-v0559-ci-run3-typed-nil-crash-test-budgets-and-ubuntu-shard
  - 261217-fix-ci-test-hygiene-and-flake-stabilization-batch
  - 261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5865996243efb765
sage-review-completeness-reviewed: 99b7837f6d8074fb
completed: 2026-12-19
---

# CI Test Fixture (Branch A) and Windows Shard Timeout Stabilization

## Background

During the v0.55.12 CI Run #1 disproof (`ws-mcp-ci.yml`, run `50330986057`, `headSha` `a970200bd49fb10ac8c6099138f7b236341952fd`), a full 3-shard audit separated production/packaging blockers from test-harness and CI-budget issues:

- Already landed on `develop`:
  - **B1 (`ad845df37346`):** `agents-plugin-tool/internal/wsdashboard/daemon_start.go` now closes `d.virtualGroups` in `cleanupBeforePublish`, addressing the Windows `virtual_groups.sqlite` TempDir cleanup lock seen in Cluster A7.
  - **C1 (`36bf30f52d58`):** `agents-plugin-tool/scripts/ci_retry.py` replays decoded output through an encoding-safe fallback on Windows cp1252 (`agents-plugin-tool/scripts/ci_retry.py#L88-L100`).
- Remaining on `develop` (`1837a25218e6d6c9e5993ef45487ac2eda2352f0`) and targeted by this ticket:
  1. **31 `wsdashboard` Branch A test/fixture failures** (clusters A1–A6, A8–A11) caused by stale inline/shared Node JS extractors omitting transitive helpers (`boardLone`, `topicKey`, `closedSettled`, `wsApplyDisabledHarnessBadgesInUpdates`, `boardChoiceResets`), Windows CRLF/source-boundary extraction bugs (`Unexpected identifier 'bind'`), missing Node globals/stubs, stale asset-contract matchers, and usage-cost test expectation/fixture failures — plus verification of the **2 A7 tests** on `develop` post-B1.
  2. **1 `wscred` Windows JSON path test failure** (`rest-0`: `TestReadPiOpenRouterFingerprintCases/no_command_or_env_expansion`) embedding unescaped Windows backslashes inside raw JSON literals.
  3. **1 `wsagent` PiRPC isolation cleanup race** (`wsagent-0`: `TestPiRPCShardSharedAndDedicatedIsolation`), where CI Run #1 failed despite `0f1fd282ec` already being on `develop` (note that `e130deeecf` exists on `track/0.56` only and is not on `develop`).
  4. **2 zero-failure Windows 840-second shard watchdog timeouts** (`wsagent-3` and `rest-1`) in `.github/workflows/ws-mcp-ci.yml`.

## Decisions

Per the Owner's standing directive for autonomous low-risk CI soak and test-harness stabilization (`pref.low-risk-autonomy-ci-soak-and-sweeps`, 2026-12-16), the following low-risk technical decisions are settled:

- **(03) [technical] Strict test/fixture and CI scheduling boundary (no production behavior changes; scope correction auto-confirmed by design review):** Scope changes to test/fixture files under `agents-plugin-tool/`, shard matrix definitions in `.github/workflows/ws-mcp-ci.yml`, the matching shard inventory/coverage verifier and measured pin distribution in `agents-plugin-tool/scripts/ci-test-shard.sh`, and the CI inventory paragraph in `ai-docs/manuals/ws-mcp.md`. Do not modify production runtime behavior under this ticket. If diagnosis of any cluster — particularly A10 (`usage_cost_ingest_test.go` / `usage_cost_test.go`) or `wsagent-0` (`pirpc_shard_test.go`) — uncovers a genuine production bug rather than a test/fixture/timezone/expectation defect, stop and report `blocked` with `next: revise` so the defect is split and triaged cleanly.
  - *Rejected:* Weakening test assertions to mask failures, silently patching production behavior inside a test-stabilization chore, or excluding the script verifier/manual while changing its matrix (which leaves required count consumers inconsistent).
- **Compatibility tier: T0 (transparent):** No MCP tool or argument, `/mcp` hello, SQLite store shape, tracker event, config/rsrc manifest, or runtime wire behavior changes. Test harness corrections and GitHub Actions shard scheduling are invisible to released binaries.
- **Shared-extractor-first fixes for `wsdashboard` Node suites:** Repair shared extraction helpers (`streamClientFuncs`, `dashboardFuncs`, `selectionActualSource`/`runSelectionRuntime`, `whiteboardBridgeFunctions`, and shared Node globals) so dependent tests inherit complete transitive helpers and CRLF-safe extraction rather than duplicating fragile inline stubs across test files.
- **Windows shard matrix headroom while keeping the 840s watchdog strict:** Increase Windows shard counts in `.github/workflows/ws-mcp-ci.yml` from `wsagent: 4 -> 5` and `rest: 2 -> 3`, keeping `WS_SHARD_DEADLINE_SEC=840` unchanged so per-shard work decreases without relaxing hang detection.
  - *Rejected:* Raising `WS_SHARD_DEADLINE_SEC` beyond 840s (masks real hangs and slows failure detection) or immediately doubling Windows runners (`6`/`4` kept only as a future fallback if `5`/`3` still crowds 840s).
- **Target branch isolation (`develop` only):** Land this ticket on `develop` only; do not modify `release/0.55.12` or `track/0.56`.

- **(01) [technical] Native Windows acceptance (auto-confirmed, completeness review):** Require a lead-managed native Windows handoff and passing evidence before closure. Rejected: closing from local tests and cross-compilation alone, which cannot prove Windows cleanup and shard-watchdog outcomes.
- **(02) [technical] Discoverable relations (auto-confirmed, completeness review):** Record the three prior-decision tickets as soft `related:` links. Rejected: prose-only references, which ticket relation discovery cannot follow; no outstanding hard prerequisite is asserted.

- **(04) [technical] Measure three-way rest distribution (auto-confirmed, design review):** Compare old/new package membership and observed package runtimes before claiming watchdog relief; rebalance test scheduling pins for the three-way split if measured load requires it. Rejected: assuming an extra shard fixes timeout pressure while all heavy packages remain pinned to buckets 0 and 1.

- **(6107) [announced] A8 mockup lifecycle and search (T0, test-only).** Check `data-fallback-text` as frame metadata in `wsdashboard` and verify search against the mockup entry's fallback in `wswhiteboard`. Test review of `197e1e5d8896..68d10ea128c4` found that the fixture makes an attribute appear as DOM text. The renderer emits an empty placeholder (`wswhiteboard/render.go:351–356`), and `paletteText` reads only the clone's text content (`wsdashboard/assets/dashboard-tracker-palette.js:2–11`). Commit `e5fd4b2c80` removed `paletteBodyText` when board search moved to the daemon.
  - *Rejected:* Substituting `paletteText` for the removed helper or teaching the fake DOM to synthesize text from attributes. Either would leave the actual search path untested. Production assets, rendering and search behavior stay unchanged.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- `ai-docs/manuals/ws-mcp.md` — update the documented Windows shard inventory together with its workflow and verifier.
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

## Prior Decisions

- 0f1fd282ec (2026-12-16, commit): "The Pi SDK cutover needs Go-only regression coverage of shared leads and workers alongside dedicated custom leads, without a live CLI, production cache or daemon." — bearing: constrains
- d0e5e248bbc1 (2026-12-16, commit): "Rejected 4-way split (would place both heavy asset-rebuild tests back on shard 0 on release/0.55.9) and raising the 840s shard timeout." — bearing: supports
- 11208a5de528 (2026-12-14, commit): "Windows mcp 840s shard_budget rationale: mcp-3 hit rc=124 on 2-vCPU Windows runners" — bearing: supports
- b82b9cf5f2f9 (2026-12-17, commit): "The native fallback is selected by the fixture overlay hash." — bearing: constrains
- 0e3630ff461c (2026-12-16, commit): "WaitContext owns the unified deadline and joined breadcrumb loop. Existing WaitSignal consumers and the AST ratchet are unchanged." — bearing: constrains
- e5fd4b2c80 (2026-12-16, commit) limits local palette rows to rail sessions and unsent drafts. The daemon scans board entries, including panel fallback text (`wswhiteboard/board_search_reader.go:182–207`). — bearing: constrains A8

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsdashboard, wswhiteboard (board_search_test.go), wscred, wsagent and wsrsrc test files, .github/workflows/ws-mcp-ci.yml, scripts/ci-test-shard.sh, and ai-docs/manuals/ws-mcp.md. |
| scope.surface | internal | Test fixtures and CI scheduling only; Decisions exclude runtime changes. |
| scope.new_public_symbol | no | No production symbols authorized. |
| scope.new_type_contract | no | No production type or wire changes authorized; T0. |
| scope.test_surface | existing | Regression coverage extends named *_test.go files. A8 adds a mockup case to the existing wswhiteboard/board_search_test.go suite. |
| complexity.reuse_points | confirmed | streamClientFuncs at stream_page_browser_test.go:66, dashboardFuncs at board_frame_lazy_test.go:11, selectionActualSource at selection_composer_test.go:40, and boardSearchRun at wswhiteboard/board_search_test.go:151–162. |
| complexity.side_effect_risk | moderate | Shared extractors affect multiple suites; workflow, script verifier, contract test and manual must agree on Windows scheduling. |
| risk.correctness | moderate | Extraction and JSON escaping must preserve assertions and actual source behavior. |
| risk.fit | moderate | Usage-cost and PiRPC causes require diagnosis; production bugs require revision. |
| risk.test | high | Windows races and watchdog failures require native validation beyond cross-compilation. |
| risk.security_or_contract | moderate | Credential no-expansion assertions and holder isolation must remain intact. |

## Phases

### Phase 1: Repair Branch A Test Fixtures, Verify A7 & PiRPC Isolation, and Split Windows CI Shards

Resolve all remaining CI Run #1 Branch A test/fixture failures, verify the A7 post-B1 cleanup seam, stabilize the `wscred` and `wsagent` test failures, and add one Windows shard each to the `wsagent` and `rest` CI matrices.

#### 1. `wsdashboard` shared JS/Node fixture extractors (A1–A6, A9, A11 — 27 tests)

Locate each helper and test by symbol name under `agents-plugin-tool/internal/wsdashboard/`:

- **A3 (5) + A9 (1) — shared stream client extraction:** Update `streamClientFuncs` (in `stream_page_browser_test.go`) and/or `dashboardFuncs` (in `board_frame_lazy_test.go#L11-L29`) to include the missing transitive helpers `wsApplyDisabledHarnessBadgesInUpdates` and `boardChoiceResets`.
  - Tests: `TestBoardTopicsClientHiddenAndRecovery`, `TestEntryRowsClientRecovery`, `TestPanelRowsClientRecovery`, `TestRailRowsClientRecovery`, `TestTreeRowsClientRecovery`, `TestStreamKeyedRegionSingleParse`.
- **A4 (11) — platform-neutral selection source extraction:** Fix `selectionActualSource` / `runSelectionRuntime` (in `selection_composer_test.go`) so JS extraction normalizes CRLF to LF and extracts complete function/statement boundaries across both LF and CRLF inputs, preventing `SyntaxError: Unexpected identifier 'bind'` in Windows Node VM. Add a focused regression test feeding CRLF-normalized source through the extractor so macOS/Linux test runs guard Windows CRLF parity directly.
  - Tests: `TestComposerShowsTopicNoteChips`, `TestComposerSendCommitsPopupBeforeReadingTopics`, `TestComposerPanelNotesSendWithoutProse`, `TestComposerHashPSuffixTopicStaysSeparateFromPanel`, `TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel`, `TestSelectionAutoTagFollowsMemoInput`, `TestSelectionSessionSendChords`, `TestSelectionComposerPopupImagesAndOwnership`, `TestSelectionComposerPopupLifecycle`, `TestSelectionComposerSendSnapshotsAndCancel`, `TestSelectionComposerDraftTextOnlyAndLostBytes`.
- **A2 (2) + A11 (1) — whiteboard bridge and LoAF Node fixtures:** Update `whiteboardBridgeFunctions` (in `whiteboard_bridge_test.go`) and the history fixture (`history_images_script_test.go`) to include transitive `topicKey` and `closedSettled`; repair the test fixture/source boundary for `TestFrontendLoafPhase1Contracts` (in `frontend_node_suites_test.go`).
  - Tests: `TestBoardHistoryHooksSurroundSSESwap`, `TestFrontendLoafPhase1Contracts`, `TestClosedHistoryRetriesAcrossImageStampChangesUnderNode`.
- **A1 (3) — inline `boardLone` morph fixtures:** Update the inline morph test fixtures (or route through a shared test helper) to include the current `boardLone` morph helper.
  - Tests: `TestBoardKeepsATopicByItsHash` (`board_topic_hash_test.go`), `TestBoardClosingTopicFolds` (`board_close_fold_test.go`), `TestBoardPinnedClosedPagesCount` (`cards_contracts_3_test.go`).
- **A5 (2) — Node suite browser/backend globals:** Initialize the minimal required browser/backend globals in the shared Node test harness (or route both tests through the common Node fixture).
  - Tests: `TestFrontendRailLayoutContracts` (`frontend_node_suites_test.go`), `TestFrontendSettingsSectionNodeSuite` (`macos_word_nav_browser_test.go`).
- **A6 (2) — outbox inline Node fixture stubs:** Add minimal `window` and `WsCapsules.skipAttachment` stubs to the inline `dashboard.js` outbox test fixture.
  - Tests: `TestOutboxBubbleHydratesUserCommandCard`, `TestOutboxParsesUserCommandAddBlock` (`user_command_view_browser_test.go`).

#### 2. `wsdashboard` asset/usage contracts, A7 verification and `wswhiteboard` search (A7, A8, A10 — 6 original tests plus 1 regression)

- **A8 (2 original tests plus 1 regression) — confirmation, mockup frame lifecycle and daemon search**
  - `TestDashboardConfirmation` (`confirmation_test.go`): diagnose the actual matched source before changing the no-native-confirm check. The current matcher requires an opening parenthesis (`confirmation_test.go#L19`); the comment `zero window.confirm` (`assets/dashboard-settings-companion-packs.js#L406`) contains none and does not match. Preserve rejection of actual native confirmation calls.
  - Keep `TestMockupFrameMountUnmountReuseAndSearch` (`mockup_frames_test.go`) in the original CI selector. Remove the fake `El.prototype.textContent` getter, the `paletteText` extraction and calls, and any now-unused palette-only fixture code. Update the test comment. Assert the exact `getAttribute("data-fallback-text")` value on the initial placeholder, mounted iframe, reused iframe and restored placeholder. Preserve the existing checks for source and sandbox attributes, `wbFirst`, same-key/SHA reuse without reload, changed-SHA replacement, and bulk unmount including class-only frames.
  - Add `TestBoardSearchMockupFallbackText` in `agents-plugin-tool/internal/wswhiteboard/board_search_test.go`. Existing tests cover mockup rendering (`TestMockupPanelRenderingAndFallback`) and ordinary panel search separately. Use one temporary board with a single `EntryPanel` carrying `Mockup` metadata and a distinctive token only in its Markdown fallback (`Entry.Text`, as generated in `entries.go:379–401`). Query that token through `boardSearchRun` in `board` mode (`ScanBoardSearch` and `Results`). Require a `board-entry` hit for the expected topic, entry and panel with the token in its title. An unrelated query must miss. Keep the fixture local and bounded, close the board on cleanup, and avoid live services or loading iframe content.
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
- Keep shard indices, matrix totals, and job naming consistent across the workflow file, including adding `wsagent-4` and `rest-2` to `workflow_dispatch.inputs.windows_shard.options` (`.github/workflows/ws-mcp-ci.yml#L70-L81`) and updating the 4-way/2-way split comment (`.github/workflows/ws-mcp-ci.yml#L276-L279`).

- Update the fixed Windows inventory in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`TestCIWaitBudgetTimeoutAlignment`, locate the Windows shard list), the `verify` path and count comments/output in `agents-plugin-tool/scripts/ci-test-shard.sh`, and the Windows inventory paragraph in `ai-docs/manuals/ws-mcp.md` (locate `Windows splits`). Replace obsolete `wsagent/4` and `rest/2` verification assumptions for the new matrix rather than leaving parallel, inconsistent inventories.
- Measure old/new `rest` package membership and available package runtimes. Current `rest_pinned_bucket` assigns heavy packages only to buckets 0 and 1; the new bucket 2 otherwise receives only unpinned packages. Rebalance three-way pins if the measured distribution requires it, preserve valid existing selectors and assertion strength, and record membership/runtime evidence plus any remaining uncertainty. The unchanged 840s native Windows gate decides actual timeout relief.

#### Verification

- Run focused and repeated `-race` verification (`go test -tags=heavy,browser -race -count=1`) covering all 35 named tests across `./internal/wsdashboard`, `./internal/wscred`, and `./internal/wsagent` (using `ws/exec.locked` for multi-package/heavy `-race` runs and `ws/exec.shell` for narrow `-run` loops).
- **A8 after revision (6107).** From `agents-plugin-tool/`, rerun the corrected dashboard case and the additional daemon regression with `go test -tags=heavy,browser -race -count=1 -v ./internal/wsdashboard ./internal/wswhiteboard -run '^(TestMockupFrameMountUnmountReuseAndSearch|TestBoardSearchMockupFallbackText)$'` under `ws/exec.locked`. Require both named tests to execute and pass without skips. The checkpoint below predates this correction. Its 38-test selector still covers the original dashboard case and omits the new daemon regression.
- Run `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` and confirm zero new violations and zero new ratchet baseline rows.
- Verify Windows cross-compilation of affected test binaries: `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -tags=heavy,browser -c ./internal/wsdashboard ./internal/wscred ./internal/wsagent ./internal/wswhiteboard` (removing temporary `.test.exe` outputs).
- Validate `.github/workflows/ws-mcp-ci.yml` YAML syntax and confirm every Windows `wsagent` (`0..4` of `5`) and `rest` (`0..2` of `3`) matrix entry aligns with its shard total and `WS_SHARD_DEADLINE_SEC=840`.
- **Required lead-managed Windows acceptance before closure:** The worker hands off the implementation SHA, exact target test selectors/build tags, local results, and unresolved Windows checks to the lead. The lead records native Windows results on the revised implementation for the checkpoint selector (all 35 original tests including A7 cleanup and PiRPC isolation, plus three regressions) and the additional `./internal/wswhiteboard -run '^TestBoardSearchMockupFallbackText$'` case with the same tags and race settings. Also require a full Windows `wsagent` (5 shards) / `rest` (3 shards) execution with zero failures and every shard finishing within the unchanged 840s watchdog. Record the run/artifact references and durations in the Result; until this evidence exists, implementation may be reviewable but the ticket must remain open. The worker does not trigger live Actions runs.
- From `agents-plugin-tool/`, run `go test -count=1 ./internal/wsrsrc -run '^(TestCITestShardSelection|TestCIWaitBudgetTimeoutAlignment)$'`, `bash scripts/ci-test-shard.sh verify`, and the shard-script Python tests (`python3 scripts/test_ci_test_shard.py`). Verify both full and lite inventories with zero gaps or duplicates for `wsagent/5` and `rest/3`; retain coverage for supported selectors. Check `bash -n scripts/ci-test-shard.sh` and ensure workflow, dispatch options, contract expectations, verifier output, and manual all describe the same counts and strict watchdog.


#### Local implementation checkpoint - 2026-12-19 (native Windows acceptance pending)

This is a reviewable local checkpoint, not a completed Phase 1 Result. Decision (01) still requires lead-managed native Windows acceptance before closure. The ticket remains in `ready/`; no runtime behavior, live daemon, Actions run, or multiplexer setting was changed.

Implemented checkpoints: `cc7716378a` (shared Node fixtures and CRLF extraction), `91cb047a58` (confirmation matcher, mockup marker and canonical usage-cost fixture roots), `d971ba7729` (JSON escaping and Windows empty owner-lock scanner policy), `51c636fbc6` (comment/string matcher fixture), `196701746fa6` (Windows matrix and measured rest pins), and `4a0a765b0e2f` (manual inventory).

Diagnosis and contract preservation:

- A8's regex matched legitimate lexical `confirm` functions and class methods in assembled assets. The test now uses esbuild lexical resolution to identify free native confirmation calls; focused regressions preserve detection of actual global calls.
- A10's Windows failures had correct totals but expected slash paths instead of the canonical backslash project roots returned by production. Fixtures and expected maps now use `normalizeUsageProjectRoot`; both cases also passed locally with `TZ=UTC`.
- PiRPC's privacy walker tried to read a live zero-byte `*.owner.lock` sentinel on Windows, where `LockFileEx` denies that read. The test skips only Windows zero-byte owner-lock sentinels; all other file/read failures and secret checks remain strict. A policy regression covers nonempty owner locks, other files, and POSIX behavior. This is a test observer issue, not a production RPC defect.
- `piAuthJSON` marshals fixture maps; a backslash-path regression preserves the no-command/environment-expansion assertions.
- A7 needed no additional changes: both rollback/cleanup tests passed, including three race repetitions.

Local verification (all passing execution commands emitted zero warnings; ticket metadata validation emitted one advisory warning, described below):

- `go test -tags=heavy,browser -race -count=1 -json ./internal/wsdashboard ./internal/wscred ./internal/wsagent -run "$WS_CI_STAB_TESTS"`: 38 top-level passes, zero failures/skips, covering all 35 ticket tests plus `TestSelectionSourceExtractionCRLFParity`, `TestDashboardConfirmationNativeCallMatcher`, and `TestPiRPCShardCheckFilesLockPolicy`. JSON evidence: `/tmp/ws-ci-stab-integrated-race.jsonl` (exec `exec_gloating-unsnap-outlook`). After correcting a literal newline in the matcher regression, `go test -tags=browser -race -count=1 ./internal/wsdashboard -run '^TestDashboardConfirmationNativeCallMatcher$'` also passed.
- `go test -tags=heavy,browser -race -count=3 -json ./internal/wsagent ./internal/wsdashboard -run '^(TestPiRPCShardSharedAndDedicatedIsolation|TestPiRPCShardCheckFilesLockPolicy|TestIndexRegistrationFailedStartupUninstallsListener|TestPublicationFailureRunsBeforeUnlockAfterAgentsStop)$'`: 12 top-level passes, zero failures/skips (`/tmp/ws-ci-stab-repeat-race.jsonl`).
- `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: passed after scheduling changes; no new ratchet baseline rows.
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -tags=heavy,browser -c -o /tmp/ws-ci-stab-windows-<package>.test.exe ./internal/<package>` for `wsdashboard`, `wscred`, and `wsagent`: all compiled; dashboard compile refreshed after the matcher fixture correction. Generated binaries removed.
- `go test -count=1 ./internal/wsrsrc -run '^(TestCITestShardSelection|TestCIWaitBudgetTimeoutAlignment)$'`: passed (36.631s).
- `bash scripts/ci-test-shard.sh verify`: full and lite passed; 108 total packages, 106 default plus two long; `rest/3` has 34/34/34 packages, with zero gaps/duplicates. Legacy `rest/2` and supported arbitrary-count selector semantics remain covered.
- `bash -n scripts/ci-test-shard.sh`: passed. Ruby `YAML.load_file` parsed `.github/workflows/ws-mcp-ci.yml` successfully (PyYAML unavailable). Contract tests verify `wsagent` indices 0..4 of 5, `rest` indices 0..2 of 3, dispatch options, and unchanged `WS_SHARD_DEADLINE_SEC=840`.
- Focused Python shard tests passed; `python3 scripts/test_ci_test_shard.py`: all 46 tests passed (157.916s), zero skips/warnings.
- `git diff --check`: passed. `tickets.verify`: OK with zero findings and one `sage-review-freshness` warning after adding this implementation evidence. The phase plan and Decisions are unchanged, so no design/completeness rerun was needed; full candidate code review follows. Only test/fixture, CI scheduling, and documentation paths changed.

Exact selector for local reproduction and lead-managed native Windows acceptance (run from `agents-plugin-tool/`, build tags `heavy,browser`, including the three extra regression tests):

```bash
WS_CI_STAB_TESTS='^(TestBoardClosingTopicFolds|TestBoardHistoryHooksSurroundSSESwap|TestBoardKeepsATopicByItsHash|TestBoardPinnedClosedPagesCount|TestBoardTopicsClientHiddenAndRecovery|TestClosedHistoryRetriesAcrossImageStampChangesUnderNode|TestComposerHashPSuffixTopicStaysSeparateFromPanel|TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel|TestComposerPanelNotesSendWithoutProse|TestComposerSendCommitsPopupBeforeReadingTopics|TestComposerShowsTopicNoteChips|TestDashboardConfirmation|TestDashboardConfirmationNativeCallMatcher|TestEntryRowsClientRecovery|TestFrontendLoafPhase1Contracts|TestFrontendRailLayoutContracts|TestFrontendSettingsSectionNodeSuite|TestIndexRegistrationFailedStartupUninstallsListener|TestMockupFrameMountUnmountReuseAndSearch|TestOutboxBubbleHydratesUserCommandCard|TestOutboxParsesUserCommandAddBlock|TestPanelRowsClientRecovery|TestPiRPCShardCheckFilesLockPolicy|TestPiRPCShardSharedAndDedicatedIsolation|TestPublicationFailureRunsBeforeUnlockAfterAgentsStop|TestRailRowsClientRecovery|TestReadPiOpenRouterFingerprintCases|TestSelectionAutoTagFollowsMemoInput|TestSelectionComposerDraftTextOnlyAndLostBytes|TestSelectionComposerPopupImagesAndOwnership|TestSelectionComposerPopupLifecycle|TestSelectionComposerSendSnapshotsAndCancel|TestSelectionSessionSendChords|TestSelectionSourceExtractionCRLFParity|TestStreamKeyedRegionSingleParse|TestTreeRowsClientRecovery|TestUsageCostIngestDeferredLookupFaultRetryAndReplay|TestUsageCostProjectionMixedSourcesPartialCatalogAndJSON)$'
go test -tags=heavy,browser -race -count=1 ./internal/wsdashboard ./internal/wscred ./internal/wsagent -run "$WS_CI_STAB_TESTS"
```

Broader verification limitation (`omitted:`): an expanded dashboard race sweep passed 70 of 72 top-level tests, with no skips or warnings, but failed two out-of-scope browser cases: `TestEntryRowsMissingBaselineBrowser` (`testdata/entry-rows-first-full.browser.cjs:34`, stale same-key first-full replacement) and `TestPanelRowsBrowser` (`testdata/panel-rows.browser.cjs:149`, null `isConnected`). Both failed identically with all modified dashboard Go test files restored from base `197e1e5d8896` via `go test -overlay /var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/ws-ci-stab-base-zaw3o3cl/overlay.json -tags=heavy,browser -race -count=1 -run '^(TestEntryRowsMissingBaselineBrowser|TestPanelRowsBrowser)$' ./internal/wsdashboard` (exec `exec_lanky-visibly-disk`, exit 1, retained transcript completion 2026-12-18T22:51:22Z). Production sources and the two failing browser test scripts were unchanged by this ticket. Expanded log: `/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/ws-ci-stab-dashboard-4i9ewwt4/race.jsonl`. These are verified base failures, not a passing broad sweep.

Remaining acceptance: the lead must run the exact test selector natively on Windows (including A7 cleanup and PiRPC isolation), then all five Windows `wsagent` shards and all three Windows `rest` shards with zero failures and each finishing within the unchanged 840-second watchdog. Record native run/artifact references and per-shard durations before appending the Phase 1 Result and closing. Local cross-compilation and scheduling weights do not establish this outcome.

Measured rest scheduling evidence follows. The old and new memberships are included so the distribution remains reviewable after temporary source logs expire.

##### Windows rest shard measurement evidence (`196701746fa6`)

##### Source evidence
- `/private/tmp/ws-v05512-ci-run1/extracted/ci-shard-logs-windows-latest-rest-0/packages.events.log`
- `/private/tmp/ws-v05512-ci-run1/extracted/ci-shard-logs-windows-latest-rest-1/packages.events.log`
- Parsed package-level events only (`Test` absent), action in start/pass/fail/skip; `wswhiteboard` started but never completed in rest-1 (unfinished before watchdog; historical script note 284-349s).
- Per-package `Elapsed` durations overlap in the concurrent `go test` invocation; sums are scheduling weights only, never wall-clock predictions.

##### OLD 2-way membership (Run 1 actual events)
- rest-0: 51/51 complete packages, elapsed sum 1085.445s
- rest-1: 51 started packages, 50/51 complete, known elapsed sum 1824.279s, `internal/wswhiteboard` unfinished
- Legacy 2-way script selection on current inventory reproduces exactly 51/51 package membership and known sums 1085.445s / 1824.279s.

###### Old rest-0 (51)
cmd/ws-ext-mock-chat, cmd/ws-toolgen, internal/acpshard, internal/claudeagents, internal/cpubudget, internal/frontendcontract, internal/holderhub, internal/mcpframe, internal/pythonresolve, internal/werk, internal/wsalerthistory, internal/wsaudit, internal/wsauditstore, internal/wsblob, internal/wsbufio, internal/wschat, internal/wsclaudeimport, internal/wscomputeruse, internal/wsconfigservice, internal/wscred, internal/wsdevassets, internal/wsdo, internal/wsdoc/wsdoctest, internal/wsexec, internal/wsext, internal/wsgit, internal/wsharnessenv, internal/wsholdertest, internal/wsinbox, internal/wsindex, internal/wskey, internal/wslive, internal/wslockhistory, internal/wslockview, internal/wsmeeting, internal/wsnetguard, internal/wsostelemetry, internal/wspathenv, internal/wspricing, internal/wsproctree, internal/wsrationale, internal/wsredact, internal/wsremoterelay, internal/wsruntimeupdate, internal/wssplash, internal/wsstate, internal/wssyntax, internal/wstracker, internal/wstrackertest, internal/wswake, internal/wsweb

###### Old rest-1 (51; wswhiteboard unfinished)
cmd/ws-remote-relay, deploy/cf-remote-relay, internal/childenv, internal/codexshard, internal/execjob, internal/gitbatch, internal/mcp/toolgen, internal/pishard, internal/textreader, internal/wsalarm, internal/wsattach, internal/wsawake, internal/wsbootstrap, internal/wscatalog, internal/wschat/mockadapter, internal/wscompact, internal/wsconfig, internal/wsconvidx, internal/wscron, internal/wsdirwatch, internal/wsdoc, internal/wsdostate, internal/wsexecidentity, internal/wsfs, internal/wsholder, internal/wsholdergo, internal/wsi18n, internal/wsinsights, internal/wslock, internal/wslockremote, internal/wsmailbox, internal/wsmeta, internal/wsnote, internal/wspackage, internal/wspiruntime, internal/wspricingcache, internal/wsprovenance, internal/wsrationalecache, internal/wsremote, internal/wsremoteaccount, internal/wsreview, internal/wsrsrc, internal/wssensitive, internal/wssqlite, internal/wsstore, internal/wstestutil, internal/wstrackerhook, internal/wsusercmd, internal/wsweather, internal/wswhiteboard, internal/wsxmlcmd

##### NEW 3-way pin map (count == 3 only; legacy map retained for rest/2 and arbitrary counts)
- bucket 0 pins: holderhub, wsholdergo, wsi18n, wsmeta, wsrationalecache, wswhiteboard
- bucket 1 pins: wsdoc, wsgit, wslock, wslockhistory, wsrationale, wsremote, wsreview
- bucket 2 pins: execjob, wsauditstore, wsext, wsindex, wsremoterelay, wsrsrc, wstracker
- Unpinned packages: LC_ALL=C sorted round-robin i % 3.
- Pins cover the 19 heaviest measured packages (>=52.8s) plus wswhiteboard (unfinished, historical 284-349s).

##### NEW 3-way membership (actual script selection on current 108-package module, 102 rest packages)
- bucket 0: 34 packages, known weight sum 737.679s + wswhiteboard UNKNOWN
- bucket 1: 34 packages, known weight sum 1085.881s
- bucket 2: 34 packages, known weight sum 1086.164s
- Whiteboard uncertainty: wb=300s -> [1037.679, 1085.881, 1086.164], max 1086.164; wb=320s -> [1057.679, 1085.881, 1086.164], max 1086.164; wb=349s -> [1086.679, 1085.881, 1086.164], max 1086.679. Worst-case max <=~1086.7s; spread at lower estimate is 48.5s, at upper estimate 0.8s.

###### New bucket 0 (34)
cmd/ws-ext-mock-chat, deploy/cf-remote-relay, internal/claudeagents, internal/frontendcontract, internal/holderhub, internal/mcpframe, internal/textreader, internal/wsalerthistory, internal/wsawake, internal/wsbufio, internal/wschat/mockadapter, internal/wscomputeruse, internal/wsconvidx, internal/wsdevassets, internal/wsdoc/wsdoctest, internal/wsexecidentity, internal/wsholder, internal/wsholdergo, internal/wsi18n, internal/wsinsights, internal/wslockremote, internal/wsmeeting, internal/wsmeta, internal/wsostelemetry, internal/wspiruntime, internal/wsproctree, internal/wsrationalecache, internal/wsremoteaccount, internal/wssplash, internal/wsstore, internal/wstrackerhook, internal/wswake, internal/wswhiteboard, internal/wsxmlcmd

###### New bucket 1 (34)
cmd/ws-remote-relay, internal/acpshard, internal/codexshard, internal/gitbatch, internal/pishard, internal/werk, internal/wsattach, internal/wsblob, internal/wscatalog, internal/wsclaudeimport, internal/wsconfig, internal/wscred, internal/wsdirwatch, internal/wsdoc, internal/wsdostate, internal/wsfs, internal/wsgit, internal/wsholdertest, internal/wskey, internal/wslock, internal/wslockhistory, internal/wslockview, internal/wsnetguard, internal/wspackage, internal/wspricing, internal/wsprovenance, internal/wsrationale, internal/wsremote, internal/wsreview, internal/wsruntimeupdate, internal/wssqlite, internal/wssyntax, internal/wstrackertest, internal/wsweather

###### New bucket 2 (34)
cmd/ws-toolgen, internal/childenv, internal/cpubudget, internal/execjob, internal/mcp/toolgen, internal/pythonresolve, internal/wsalarm, internal/wsaudit, internal/wsauditstore, internal/wsbootstrap, internal/wschat, internal/wscompact, internal/wsconfigservice, internal/wscron, internal/wsdo, internal/wsexec, internal/wsext, internal/wsharnessenv, internal/wsinbox, internal/wsindex, internal/wslive, internal/wsmailbox, internal/wsnote, internal/wspathenv, internal/wspricingcache, internal/wsredact, internal/wsremoterelay, internal/wsrsrc, internal/wssensitive, internal/wsstate, internal/wstestutil, internal/wstracker, internal/wsusercmd, internal/wsweb

##### Exact measurement commands
1. Package inventory: `cd agents-plugin-tool && go list ./... | grep -vE '/(internal/mcp|internal/wsdashboard|cmd/ws-mcp|internal/wsagent|internal/wsledger|internal/wstrackerhost)$' | sed 's|github.com/kang-sw/devenv/||' | LC_ALL=C sort`
2. Parse Run 1 package events (ignore events with `Test` key; action pass/fail/skip) from both `packages.events.log` files.
3. Run actual script selection with a temporary fake `go` (`list` prints current package inventory; `test` prints args) and `CI_TEST_SHARD_PREPARED_ASSETS=1 PYTHON_BIN=/usr/bin/true bash scripts/ci-test-shard.sh rest {0,1,2} 3 -list .`, joining selected packages with Run 1 elapsed weights.
4. Legacy check: same harness with `rest {0,1} 2 -list .`.


#### Revised A8 local checkpoint - 2026-12-19 (Decision 6107)

This checkpoint supersedes the original A8 fixture acceptance above. The earlier 38-pass run was not sufficient for search coverage: full four-lens large review of `197e1e5d8896..68d10ea128c4` found one Important Test issue (the invented DOM `textContent` getter), with no Critical/Minor or other-lens findings. The lead revised the contract in `dd3e9cee56f2`, following xlarge design PASS `5865996243efb765`. Production behavior remains unchanged.

Repair evidence:

- `105cd7aafbef` removes the fake getter, palette extraction/calls, clone support and palette-only selector. `7ce22abcefec` removes the remaining unused palette variable. The original `TestMockupFrameMountUnmountReuseAndSearch` name remains, with exact `data-fallback-text` attribute checks on the initial placeholder, mounted iframe, reused iframe and restored placeholder. Reuse checks retain the original three-space fallback string even when the incoming placeholder uses one space. Source, sandbox, `wbFirst`, no-reload reuse, changed-SHA replacement, bulk and class-only unmount checks remain.
- `467d783ffa96` adds `TestBoardSearchMockupFallbackText` in the existing `wswhiteboard/board_search_test.go`. One temporary board contains a single mockup panel with the token only in its Markdown `Entry.Text`. The test uses real `boardSearchRun` / `ScanBoardSearch` / `Results`, checks the `board-entry` topic/entry/panel/kind and token-bearing title, permits the legitimate `board-panel` companion hit, and rejects an unrelated query. `createDisplayDB` closes its writer and `openTestBoardDB` registers board closure with `t.Cleanup`; no iframe or service is loaded.

Revised verification, all execution commands passing with zero warnings and no named-test skips:

- `go test -tags=heavy,browser -race -count=1 -v ./internal/wsdashboard ./internal/wswhiteboard -run '^(TestMockupFrameMountUnmountReuseAndSearch|TestBoardSearchMockupFallbackText)$'`: both named tests executed and passed (`exec_amusement-snub-corny`).
- `go test -tags=heavy,browser -race -count=1 ./internal/wswhiteboard -run '^(TestBoardSearchMockupFallbackText|TestBoardSearchRankingContracts|TestMockupPanelRenderingAndFallback)$'`: passed, including independently runnable new regression.
- `go test -tags=heavy,browser -race -count=1 -json ./internal/wsdashboard ./internal/wscred ./internal/wsagent ./internal/wswhiteboard -run "$WS_CI_STAB_FINAL_TESTS"`: 39 top-level passes, zero failures/skips/warnings (`exec_resisting-overlabor-traitor`; `/tmp/ws-ci-stab-final39-race.jsonl`, empty stderr). This covers all 35 original selectors and four regression tests, including the corrected A8 fixture.
- `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: passed after both repair leaves and cleanup (`exec_repulsive-dandruff-cubical`); no new ratchet baseline rows.
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -tags=heavy,browser -c -o <temporary-output-directory>/ ./internal/wsdashboard ./internal/wscred ./internal/wsagent ./internal/wswhiteboard`: all four test binaries compiled (`exec_pampers-lint-gaming`); generated binaries and directory removed.
- `git diff --check`: passed. Reuse the prior repeated PiRPC/A7 race evidence, wsrsrc contract tests, full/lite verifier, all 46 Python shard tests, Bash syntax, YAML parse and manual count checks: their covered inputs and package inventory are unchanged by the two test-only repairs and ticket revision.

Final exact selector for native Windows acceptance (35 original plus four regressions), from `agents-plugin-tool/`:

```bash
WS_CI_STAB_FINAL_TESTS='^(TestBoardClosingTopicFolds|TestBoardHistoryHooksSurroundSSESwap|TestBoardKeepsATopicByItsHash|TestBoardPinnedClosedPagesCount|TestBoardTopicsClientHiddenAndRecovery|TestClosedHistoryRetriesAcrossImageStampChangesUnderNode|TestComposerHashPSuffixTopicStaysSeparateFromPanel|TestComposerInlineHashPSuffixTopicStaysSeparateFromPanel|TestComposerPanelNotesSendWithoutProse|TestComposerSendCommitsPopupBeforeReadingTopics|TestComposerShowsTopicNoteChips|TestDashboardConfirmation|TestDashboardConfirmationNativeCallMatcher|TestEntryRowsClientRecovery|TestFrontendLoafPhase1Contracts|TestFrontendRailLayoutContracts|TestFrontendSettingsSectionNodeSuite|TestIndexRegistrationFailedStartupUninstallsListener|TestMockupFrameMountUnmountReuseAndSearch|TestOutboxBubbleHydratesUserCommandCard|TestOutboxParsesUserCommandAddBlock|TestPanelRowsClientRecovery|TestPiRPCShardCheckFilesLockPolicy|TestPiRPCShardSharedAndDedicatedIsolation|TestPublicationFailureRunsBeforeUnlockAfterAgentsStop|TestRailRowsClientRecovery|TestReadPiOpenRouterFingerprintCases|TestSelectionAutoTagFollowsMemoInput|TestSelectionComposerDraftTextOnlyAndLostBytes|TestSelectionComposerPopupImagesAndOwnership|TestSelectionComposerPopupLifecycle|TestSelectionComposerSendSnapshotsAndCancel|TestSelectionSessionSendChords|TestSelectionSourceExtractionCRLFParity|TestStreamKeyedRegionSingleParse|TestTreeRowsClientRecovery|TestUsageCostIngestDeferredLookupFaultRetryAndReplay|TestUsageCostProjectionMixedSourcesPartialCatalogAndJSON|TestBoardSearchMockupFallbackText)$'
go test -tags=heavy,browser -race -count=1 ./internal/wsdashboard ./internal/wscred ./internal/wsagent ./internal/wswhiteboard -run "$WS_CI_STAB_FINAL_TESTS"
```

Ticket metadata validation after this evidence-only append returned OK, zero findings and one `sage-review-freshness` warning. Decision (6107) and the revised phase plan remain unchanged; no additional design/completeness revision was required.

The four-lens large final review must clear the updated candidate before handoff. Native Windows acceptance is still pending: execute this selector (including A7, PiRPC and real mockup fallback search) and every Windows `wsagent` leg (0..4 of 5) and `rest` leg (0..2 of 3), with zero failures/leaks and each leg within `WS_SHARD_DEADLINE_SEC=840`. The original expanded-browser base failures remain the documented broader-suite limitation. No Phase 1 Result or ticket closure is recorded here; the ticket stays `ready/` until the lead records native evidence.


#### Assertion-reporting closure checkpoint - 2026-12-19

The four-lens large Round 2 review covered the cumulative `197e1e5d8896..aeb7e033f735` range, clearing the prior Important finding with no Critical/Important findings. Test review retained one Minor: `frameDOM` accumulates `check()` failures in `bad`, but this inline fixture never reported them to `runNode`. Lead authorization on 2026-12-18T23:51:39Z permits the one-line harness correction and one final closure-only four-lens large pass; no further round for low-impact synthetic Minor issues is requested.

`91b2668d5eef` adds `if (bad.length) console.log(bad.join("\n"));` at the end of the mockup inline script. It changes no production behavior or shared helper. Only `mockup_frames_test.go` and this checkpoint changed after `aeb7e033f735`.

Final harness verification:

- Ephemeral negative injection used a Go `-overlay` mapping of only `mockup_frames_test.go`, replacing the initial fallback metadata comparison with `false`. `go test -overlay <temporary-overlay> -tags=heavy,browser -race -count=1 ./internal/wsdashboard -run '^TestMockupFrameMountUnmountReuseAndSearch$'` returned the expected exit 1 and reported `initial placeholder preserves exact fallback metadata`. The verification wrapper passed (`exec_spew-undead-gruffly`); `/tmp/ws-ci-stab-negative-injection.log` contains the expected failure. The repository file remained byte-identical during injection, and the temporary overlay/fault was removed before committing.
- `go test -tags=heavy,browser -race -count=1 -v ./internal/wsdashboard ./internal/wswhiteboard -run '^(TestMockupFrameMountUnmountReuseAndSearch|TestBoardSearchMockupFallbackText)$'`: both named tests executed and passed with zero skips/warnings (`exec_handgrip-idiom-obtrusive`). The metadata/lifecycle assertions now report failures, unlike the earlier passing harness.
- `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: passed, zero warnings/new violations (`exec_item-skeleton-shopping`).
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -tags=heavy,browser -c -o <temporary-output>/wsdashboard.test.exe ./internal/wsdashboard`: passed, zero warnings (`exec_cathouse-swimmer-paramount`), generated binary removed. An earlier local Python wrapper typo (`else0`) failed before compilation; it was corrected and this successful rerun supersedes it.
- `git diff --check`: passed. Reuse unchanged-input evidence for the other 37 tests in `WS_CI_STAB_FINAL_TESTS`, the other three Windows binaries, repeated PiRPC/A7 checks, shard contracts/full+lite verifier, all 46 Python tests, Bash syntax and YAML/manual inventory checks. The final accepted test coverage remains the exact 39-test (35+4) selector above, with the two A8 tests refreshed after the flush.

The single closure-only review will clear the final cumulative candidate range. Native ThinkPad Windows 11 acceptance remains the lead's next step: the exact 39-test selector and all five `wsagent`/three `rest` legs must pass with zero failures/leaks and every leg within 840 seconds. The ticket stays `ready/`, without a Phase 1 Result, closure, or worker merge.


### Result (fbb4ce81755b) - 2026-12-19

Completed under Main Lead's explicit 2026-12-19T01:35:36Z acceptance and closure authorization, exercising the Owner's standing `pref.low-risk-autonomy-ci-soak-and-sweeps` directive. This Result records the qualification precisely: all ticket-targeted native Windows checks, all eight shard timing budgets and the zero-leak audit passed; the raw full-shard zero-failure bar did not pass on ThinkPad. The lead accepted the separately fixed base defect and host-environment exceptions below. No code, test, script or workflow changes accompany this Result/closure.

**Implementation and review.** Reviewed candidate: `fbb4ce81755b36b47fdba4e8409d42c5c8dba98a`, on `impl/develop/drum-exert-stoop`. Shared Node/CRLF fixtures, confirmation matching, canonical usage-cost fixture identities, credential JSON escaping, the Windows zero-byte owner-lock observer policy, and Windows `wsagent/5` / `rest/3` scheduling landed within the T0 test/fixture/CI boundary. Decision (6107) replaced the invalid mockup DOM search shim with exact fallback-attribute lifecycle checks plus `TestBoardSearchMockupFallbackText` through the real daemon search seam. The final reporter fix and ephemeral expected-negative check prove metadata assertion failures reach Go; normal focused A8 race tests pass.

Completed review scope: **full**, all four independent read-only **large** lenses, with exact cumulative coverage `197e1e5d8896a9ffdcacf17a9e37433c72c769fc..fbb4ce81755b36b47fdba4e8409d42c5c8dba98a` across all implementation stages; zero unresolved Critical, Important or Minor findings. The final closure-only pass followed the lead's explicit one-round exception. Authenticated clean receipts reference these findings artifacts:

- Correctness: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/3f99ee49-01-findings.md`.
- Fit: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/98202941-01-findings.md`.
- Test: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/012d89c4-01-findings.md`.
- Performance: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/eb95d339-01-findings.md`.

Local macOS race, static, Windows cross-compilation, full/lite shard verifier and 46 Python shard-test evidence is retained in the checkpoints above. The two expanded-browser failures reproduced on base remain disclosed there; no all-green broad-suite claim is made.

**Native Windows evidence and provenance.** Lead-managed operator: `id:glutinousspinalplayoffreversing`. Read evidence: `/private/tmp/ws-win-fbb4ce8175-ci-stab/EVIDENCE.md`, with raw artifacts beneath `/private/tmp/ws-win-fbb4ce8175-ci-stab/remote-logs/`. Its raw overall verdict is **FAIL against the strict zero-failure full-shard bar**, and **PASS for ticket-targeted fixtures and timing budgets**. This Result does not relabel that raw verdict.

- Host: ThinkPad `ki608@192.168.33.6`, Windows 11 Pro `10.0.26300` (64-bit), Ryzen 7 PRO 5850U (8 cores / 16 logical processors), approximately 27.8 GiB RAM.
- Toolchain: `go1.26.2 windows/amd64`, Node `v24.15.0`, npm `11.12.1`, Python `3.12.10`, Git `2.38.1.windows.1`, Git Bash `5.1.16`. Git Bash paths were prepended ahead of the default WSL `bash` stub.
- `gcc` was absent. Native runs used `CGO_ENABLED=0` and **did not use `-race`**; this matches the workflow's Windows shard execution. Local macOS race evidence supplies separate race coverage, not a native Windows race result.
- An isolated git-bundle clone used `core.autocrlf=false` and `core.eol=lf`; it verified exact candidate HEAD, clean status and `BLOB_PROOF=15629` (all tracked blobs). Private HOME/profile/XDG/Go/cache/temp paths and stripped inherited provider/WS variables isolated the run; modules were copied for offline use, with fresh GOCACHE and local toolchain.
- CI settings included `CI=true`, `WS_SHARD_DEADLINE_SEC=840`, `GOTRACEBACK=all`, embedded-package/frontend-build requirements and prepared assets. Defender real-time scanning was left enabled on ThinkPad; the CI workflow disables it best-effort.

Native ticket-targeted checks (pass/fail/skip counts are top-level unless identified as events):

| Check | Result | Duration | Evidence |
|---|---|---:|---|
| Exact `WS_CI_STAB_FINAL_TESTS` selector above: 35 originals plus four regressions, all four packages, `-tags=heavy,browser -count=1`, `CGO_ENABLED=0`, no `-race` | PASS 39 / 0 / 0; events 83 / 0 / 0 | 27.45s | `remote-logs/check-39.jsonl` |
| `./internal/wstestutil -run 'TestTestwaitRatchet\|TestWindowsTestStaticGuards'` | PASS 4 / 0 / 0 | 24.69s | `remote-logs/check-wstestutil.jsonl` |
| `./internal/wsrsrc -run '^(TestCITestShardSelection\|TestCIWaitBudgetTimeoutAlignment)$'` | PASS 2 / 0 / 0; events 14 / 0 / 0 | 137.17s | `remote-logs/check-wsrsrc.jsonl` |
| `bash scripts/ci-test-shard.sh verify` | PASS full and lite; 108 packages, 106 default plus two long, `rest[34,34,34]` | 322.38s | `remote-logs/check-shard-verify.log` |

All eight native shard legs completed below the unchanged **840s** watchdog; maximum elapsed time was **591.08s**. Six legs passed and two exited nonzero as disclosed below. Skip counts and retries are preserved rather than represented as zero:

| Windows shard | Exit / outcome | Duration | Top-level pass / fail / skip | Retries |
|---|---|---:|---|---:|
| `wsagent 0/5` | 0 / PASS | 591.08s | 662 / 0 / 8 | 0 |
| `wsagent 1/5` | 0 / PASS | 465.52s | 667 / 0 / 3 | 0 |
| `wsagent 2/5` | 1 / FAIL: pre-existing static callback violation | 520.45s | 665 / 1 / 4 | 5 |
| `wsagent 3/5` | 0 / PASS | 524.88s | 667 / 0 / 2 | 0 |
| `wsagent 4/5` | 0 / PASS | 495.69s | 665 / 0 / 4 | 0 |
| `rest 0/3` (34 packages) | 0 / PASS | 325.89s | 2233 / 0 / 56 | 0 |
| `rest 1/3` (34 packages) | 1 / FAIL: ThinkPad Defender/OpenSSH environment | 396.52s | 2288 / 9 / 19 | 45 |
| `rest 2/3` (34 packages) | 0 / PASS | 262.94s | 2554 / 0 / 27 | 0 |

Each leg's raw artifacts are in `remote-logs/wsagent-<index>-of-5/` or `remote-logs/rest-<index>-of-3/`; the evidence table also records subtest/event counts. Rest package outcomes were 31 pass / 3 skip for bucket 0, 31 pass / 2 fail / 1 skip for bucket 1, and 32 pass / 2 skip for bucket 2.

**Accepted limitations and disjointness evidence (`omitted:`).**

- `wsagent 2/5`: the sole failing top-level test was `TestDoCallbacksNeverExitTheLoopGoroutine`, at `conv_do_scan_test.go:124`, flagging `session_migration_snapshot_test.go:390:4` calling `Fatalf` inside `conv.do`. The violation was introduced in `171cd0c6575c43b3ef4908441339251b78c88237` and is present in base `197e1e5d8896`; `git diff 197e1e5d8896..fbb4ce81755b -- agents-plugin-tool/internal/wsagent/session_migration_snapshot_test.go` is empty. The sibling fix is separately landed on `develop` as `71acb0033d6d59292d5f44397da0d9e4b8f10f07` (implementation `eea05fed809e`), moving the assertion out of the callback. Main Lead reports focused `-race -v`, static guards, Windows cross-compilation and independent `code-review-lite` passed for that sibling. It is not part of this reviewed candidate, and no green native rerun of this leg is claimed here. Raw failure: `remote-logs/wsagent-2-of-5/batch-wsagent-3.events.log` and retries.
- `rest 1/3`: seven `internal/wsgit` tests failed at TempDir cleanup with `testing.go:1464: unlinkat ...\\git.exe: Access is denied.` They are `TestExecRunnerRunGitDeadline`, `TestExecRunnerRunGitFailurePreservesFormat`, `TestExecRunnerRunGitMidRunCancel`, `TestExecRunnerStreamGitCancelAndDeadline` (cancel/deadline subtests), `TestExecRunnerStreamGitEarlyStop`, `TestExecRunnerStreamGitNormal`, and `TestExecRunnerStreamGitOversizedStderrCapped`. The evidence attributes cleanup locking to active Defender scanning of their temporary helper executables; CI disables real-time monitoring best-effort, while ThinkPad did not. These test files were untouched by this ticket.
- The other two `rest 1/3` failures were `internal/wslock/TestDefaultRootIgnoresXDG` (`gc_test.go:109`) and `TestWindowsDefaultRootAndBootAndMonotonic` (`domain_windows_test.go:428`), reporting `wslock: resolve LocalAppData known folder: The system cannot find the path specified.` The existing Windows implementation resolves `FOLDERID_LocalAppData` via `SHGetKnownFolderPath`, ignoring environment overrides; it failed in the non-interactive OpenSSH/profile environment. Those tests/runtime files were untouched. Rest bucket 1 had nine top-level and two subtest failures (11 failed events); its full ThinkPad run is **not green**. Raw failures: `remote-logs/rest-1-of-3/packages.events.log`.
- The exploratory native `test_ci_test_shard.py` attempt exited 1 after 0.63s (one passed case, one failure, 64 errors): `/bin/bash` is hardcoded and `os.killpg` is POSIX-only. The workflow runs this script on Ubuntu `lite`, not Windows. Its 46/46 local macOS result remains recorded; no native Windows Python-suite pass is claimed. Raw evidence: `remote-logs/check-py-shard.log`.
- Native `-race` execution was unavailable because ThinkPad lacked gcc; `CGO_ENABLED=0` caveat is explicit above.

**Zero-leak audit: PASS.** The isolated remote workspace and local git bundle were removed: `WORKSPACE_ABSENT=True`, `POST_CLEANUP_OWNED_PROCESSES=0`, `LOCAL_BUNDLE_ABSENT=True`; the post-cleanup target was absent and temp-entry count dropped from 1140 to 1139. The sole post-cleanup interesting process was the audit's own Python process. Raw evidence: `remote-logs/cleanup.log` and `preflight.json`. The source checkout and implementation worktree remained untouched during native execution.

**Disposition.** Main Lead explicitly accepts the ticket-targeted checks, measured timing relief and zero-leak audit with these precise non-ticket/ThinkPad caveats, authorizing Phase 1 completion and ticket closure under the standing low-risk CI-stabilization directive. The original strict all-shard-zero-failure result remains honestly qualified; the unrelated base defect has its own sibling fix. This closure changes only the ticket and leaves every non-ticket file byte-identical to `fbb4ce81755b36b47fdba4e8409d42c5c8dba98a`, whose existing exact-range four-lens full clearance remains the code review authority. No live Home Mac daemon operation, Actions trigger, multiplexer activation, worker merge or push was performed.
