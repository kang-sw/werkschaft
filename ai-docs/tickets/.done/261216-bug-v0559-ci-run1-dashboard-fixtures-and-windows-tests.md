---
title: v0.55.9 CI Run 1 대시보드 픽스처·Windows 테스트·승인 대기 경쟁 조건 수정 및 Ubuntu 작업 분리
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 87c73a6b5c24f6fc
sage-review-completeness-reviewed: 87c73a6b5c24f6fc
completed: 2026-12-16
---

# Repair v0.55.9 CI Run 1 fixtures, Windows tests, bridge timing and Ubuntu sharding

## Background

[Run 1](https://github.com/kang-sw/werkschaft/actions/runs/49575781759) exercised `release/0.55.9` at `1d3974496e516f03f48d056bcd1f1dfa09c79494`. This ticket covers nine failure groups. The first seven are deterministic test-only fixes across Ubuntu and Windows. The final jobs exposed a Windows test race and an Ubuntu shard timeout. The affected code, workflow, and matrix documentation passages match `develop` at `35240b9944`.

### Dashboard JS / sandbox fixture drift (4 files, Ubuntu + Windows; all 4 Go tests carry `//go:build browser` and `testing.Short()` guards)

1. `TestRailDragTrackpadRelease` (`agents-plugin-tool/internal/wsdashboard/rail_drag_trackpad_test.go:1,8-10,16-23`, `//go:build browser`): extracts `rdMove` and `rdEnd` from `assets/dashboard-rail-interactions.js`, where `rdEnd` (`:822`) now calls `rdMigMark(null)` (`:602` definition, `:838` call), causing `ReferenceError: rdMigMark is not defined` because the test stub list at `:23` omits `rdMigMark`.
2. `TestBoardFrameBands` (`agents-plugin-tool/internal/wsdashboard/board_frame_bands_browser_test.go:1,26-28,30-32`, `//go:build browser`): extracts `topicBand` via `dashboardFuncs` (`board_frame_lazy_test.go:11-40`, from assembled `assets/dashboard.js` including `assets/dashboard-frames.js`), where `topicBand` (`:309`) now calls `topicProject(t)` (`:321` call, `:327` definition), causing `ReferenceError: topicProject is not defined` (sibling tests `frontend-viewport-first-switch.test.js:124` and `testdata/panel-freeze.test.cjs:594` already extract `topicProject`).
3. `TestChatStreamQuestionCardsUnit` (`agents-plugin-tool/internal/wsdashboard/question_cards_test.go:1,15-17,19-37`, `//go:build browser` — comment at `:11-12` saying default `go test` is stale): extracts hydration and live resync functions via `whiteboardBridgeFunctions(t, string(mustAsset(t, "dashboard.js")), ...)` (assembled `dashboard.js` including `assets/dashboard-wbupdate-cards.js`, per `asset_source_test.go:14-16,46` and `pageview_band_test.go:48-55`) without extracting `wbUpdateHeld` (`:102` definition, called at `:224`) or `wbUpdateGroupHeld` (`:105` definition, called at `:111` and `:144`), causing `ReferenceError: wbUpdateGroupHeld is not defined` (sibling tests already extract both helpers).
4. `TestCompanionChoiceContracts` (`agents-plugin-tool/internal/wsdashboard/companion_choice_browser_test.go:1,20-28`, `//go:build browser`, running `frontend-companion-choice.test.js`, `frontend-harness-switch.test.js`, and `frontend-settings-companion-agents.test.js`; fixture `agents-plugin-tool/internal/wsdashboard/testdata/harness-switch-env.cjs:159-164,221-224`, shared by `frontend-companion-choice.test.js:11` and `frontend-harness-switch.test.js:13`): evaluates `assets/dashboard-leads.js` (`:334-539`, including `:435` which calls `doc.addEventListener("click", ...)`), causing `TypeError: doc.addEventListener is not a function` because `ctx.doc` omits `addEventListener` while `document` and `window` define it.

### Windows Go test-assumption defects (3 files, Windows shards)

5. `TestFrontendErrorWarmAppendAndClose` (`agents-plugin-tool/internal/wsdashboard/frontend_error_route_test.go:354-359`, Windows job `152656155305` `windows-latest, wsdashboard-4`): asserts `errors.Is(handle.Stat() err, os.ErrClosed)` after closing the logger (`frontend_error_log.go:110-125`). On Windows, `handle.Stat()` failed at `:356` with `handle still open: GetFileType ...: The handle is invalid.` rather than `os.ErrClosed`, causing the test to misreport the closed handle as still open.
6. `TestPackedRefsLockPersistentLinkedWorktree` & `TestPackedRefsLockRealGitDeleteClassification` failed in Windows job `152656155321` (`windows-latest, rest-0`), while `TestPackedRefsLockPersistentNormalRepo` (`:214`) and `TestPackedRefsLockSubmitWritePropagation` (`:462`) passed in Run 1 only because `packedRefsLockRunner` (`:66-70`) injects unquoted `lockPath` into `Stderr` (`agents-plugin-tool/internal/wsindex/packed_refs_lock_test.go:214,241-246,275,278,315-317,462`):
   - `TestPackedRefsLockPersistentLinkedWorktree` failed at `:246` comparing Git's forward-slash `commonDir` output (`client.go:82-86`, `"C:/.../.git"`) byte-for-byte against `filepath.EvalSymlinks` native Windows backslashes (`"C:\\...\\.git"`) at `:245`.
   - `TestPackedRefsLockRealGitDeleteClassification` failed at `:317` searching for raw unescaped `lockPath` (`"C:\\...\\packed-refs.lock"`) inside real-Git + `%q`-formatted diagnostics (`packed_refs_lock.go:84`, `\"C:\\\\...\\\\packed-refs.lock\"`) because real Git emits forward slashes while `%q` escapes backslashes; `:214`, `:275`, and `:462` share this same raw-`lockPath` assertion pattern against `%q` diagnostics, and `:278` performs an unquoted negative per-worktree path check (`filepath.Join(".git", "worktrees")`) that would miss an escaped Windows path.
7. `TestSessionMigrationLeasedWorktreesUncertain/ram=false/admin` (`agents-plugin-tool/internal/mcp/session_migration_stores_test.go:1167-1174`, Windows job `152656155328` `windows-latest, mcp-2`): calls `os.WriteFile(marker, ...)` (`O_CREATE`) at `:1169` to corrupt Git's existing hidden `.git` association file, which failed at `:1170` on Windows with `open ...\gating-evaluator-patience\.git: Access is denied.` during fixture setup before reaching production `LeasedWorktrees`. The repository already documents and solves this exact Windows hidden-`.git` overwrite pattern at `agents-plugin-tool/internal/wsdashboard/rail_worktree_admission_test.go:76-93` using `os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)`.

### Late Run 1 failures

8. Windows `wsdashboard-5` (job `152656155524`, artifact `16898869633`) reported nil `PendingApproval` in `TestDaemonBridgeCompanionPauseEchoAndDeniedMapping` at `agents-plugin-tool/internal/wsdashboard/daemon_bridge_test.go:466`. The in-process curl path (`daemon_curl.go:296`) starts a confirmation. In `daemon_bridge.go:656-670`, pause publication precedes enqueue and cleanup is deferred. The real 500 ms test expiry (`daemon_bridge_test.go:448`, `daemon_bridge.go:685,706`) can clear the state before a slow receiver handles the queued message. The round-trip test at `:407` uses a separate request timer at `daemon_bridge.go:786`.
9. Ubuntu `mcp-wsagent-rest` (job `152656155253`) exited 124 after 2 s discovery and 838 s package tests under one 840 s watchdog. `internal/mcp` reported 454.770 s. Neither `wsagent` nor `rest` reported completion. This establishes a shared budget overrun. Individual runtimes need separate jobs to measure.

## Decisions

- Preserve production semantics. Phase 1 edits only the seven named tests and fixtures. Phase 2 introduces one private timer factory on the existing per-daemon bridge. Phase 3 changes Ubuntu CI partitioning and its contract checks. Keep the changes suitable for backport to `release/0.55.9`.
- **Closed-handle check (`frontend_error_route_test.go:355`):** Replace `handle.Stat()` with `if _, err := handle.Write(nil); !errors.Is(err, os.ErrClosed)` while preserving the late-request `503` and unchanged-log-content assertions (`:358-359`).
  - *Rejected:* Skipping the test on Windows or substring-matching locale-dependent Win32 `GetFileType` text (weakens coverage or breaks on non-English Windows locales).
- **Windows path normalization and `%q` diagnostic assertions (`packed_refs_lock_test.go`):** Normalize compared directories with `filepath.Clean` at `:245`, match `fmt.Sprintf("%q", lockPath)` at `:214`, `:275`, `:315`, and `:462`, and ensure the negative per-worktree path check at `:278` checks the quoted representation (as well as raw) so escaped Windows paths cannot slip past it.
  - *Rejected:* Removing `%q` from `packed_refs_lock.go:84` (alters production error formatting unnecessarily).
- **Hidden `.git` marker corruption without `O_CREATE` (`session_migration_stores_test.go:1169`):** Reuse the established `rail_worktree_admission_test.go:76-93` pattern (`os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)` + write `"broken"` + check write and close errors) without Windows skips or ACL mutations.
- **Complete sandbox stub/extraction parity (`wsdashboard` 4 test files):** Add `rdMigMark` no-op stub in `rail_drag_trackpad_test.go:23`; extract `topicProject` in `board_frame_bands_browser_test.go:30`; extract both `wbUpdateGroupHeld` and `wbUpdateHeld` in `question_cards_test.go:19-37`; add `addEventListener() {}` on `ctx.doc` in `testdata/harness-switch-env.cjs:159-162` (fixing both `frontend-companion-choice.test.js` and `frontend-harness-switch.test.js`).
- For controlled expiry use one unexported factory on `daemonBridge` (`daemon_bridge.go:153`, owned by `Daemon` at `daemon.go:898`) for both timer sites. Use the channel and stop function pattern of `companion_act.go:188-204`. Keep each real timer and its cleanup as the nil default. Reject extending timeouts or changing pause publication order because a delayed observer could still miss the pause. Retain `daemonConfirmTimeout` for the other curl and grant tests.
- Split the joined Ubuntu job into whole `mcp`, `wsagent`, and `rest` selectors. Give each the existing watchdog. Keep `rest` single because Run 1 only establishes an overrun of the combined job. Preserve the Windows split, full/lite coverage, joined selector support and release verdict semantics.
- T0 transparent. The private factory changes only local timer construction at `daemon_bridge.go:685,786`. Both versions keep the same confirmation payload (`:613-630`), request payload and replies (`:749-805`), defaults and cleanup. No new shared data is written or read. Tests and CI partitioning have no runtime compatibility impact.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Read the listed manuals before editing. Restrict edits to the files listed in the three phases. Leave unrelated tests, release configuration and shipped interfaces unchanged.
- Out of scope per lead direction: Windows `rest-1` job `152656155422` failed in `TestCFSharedStagedSecretRetry` with `traceback did not unwind completely`. Leave `wsremote` and that test unchanged. Recheck the failure in Run 2 through the release lead.
- Keep Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), no new raw waits, sleeps or per-test timeout budgets (`rule.unified-test-wait-criteria`), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (no `lane`; split heavy runs; use `exec.shell`/`exec.run` for narrow targeted `-run` checks).
- Follow `pref.lead-cut-codex-edgecase-loops`: run one clean independent `code-review-lite` pass without synthetic R2/R3 loops.

## Prior Decisions

- 261215-feat-frontend-whitescreen-crash-detection-and-recovery (2026-12-15, commit 48e24be7ce): "Phase 2 of 261215-feat-frontend-whitescreen-crash-detection-and-recovery requires tests only and isolated fixtures. A temporary loopback daemon proves the actual cookie guard and shutdown path." — bearing: constrains
- 261215-bug-sweep15-cross-workspace-move-hardening (2026-12-15, commit b040522f37): "Distinguish confirmed absence/reassignment from unreadable or incomplete ownership in both RAM validation and restart scanning; preserve uncertain registry entries." — bearing: constrains
- 261211-feat-session-rail-cross-workspace-move (2026-12-15, Resolution (2026-12-15)): "Session rail cross-workspace/worktree Move and Clone landed: backend migration engine with durable retirement tombstones, mailbox redirect, ambient identity notice, and the rail DnD/menu/modal UI." — bearing: constrains
- bb6cbdd346 (2026-12-14, commit): "Linked-worktree test resolves symlinks on .git via filepath.EvalSymlinks so macOS /var -> /private/var matches git rev-parse --path-format=absolute --git-common-dir." — bearing: constrains
- 261214-bug-v0558-ci-test-parity-and-windows-shards (2026-12-14, commit): "Decision (01) single T0 cherry-pickable commit scoped strictly to the 6 CI Run 1 items for release/0.55.8." — bearing: supports
- 11208a5de5 (2026-12-14, commit): "Summary-before-tail rationale (dogfood-ci-shard-log-truncation): -test.v output can push earlier --- FAIL:, FAIL\t, panic:, and fatal error: lines past tail -n 120, so print_failure_summary..." — bearing: constrains
- 261210-refactor-ci-centralized-prep-shard-rebalance-and-verdict-gate (2026-12-10, Result (58953a0f0) - 2026-12-10): "Rebalance (18 shards, 26 jobs incl. prep + verdict): Ubuntu mcp+wsagent+rest (new joined selector), ws-mcp, wsdashboard 2-way; Windows mcp/wsdashboard 4-way, ws-mcp/wsagent/rest 2-way..." — bearing: constrains
- 6c21b32772 (2026-12-04, commit): "Fixed a production ordering race in RequestDaemonConfirmation (daemon_bridge.go): BeginApprovalPause is now published before tab.enqueue(DaemonConfirmRequestEvent) (and rolled back if enqueue fails)..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 7 Phase 1 test/fixture files (internal/wsdashboard, internal/wsindex, internal/mcp), Phase 2 daemon_bridge.go, daemon_bridge_test.go, internal-wsdashboard-01.tsv, internal-wsdashboard-2612-01.tsv, and Phase 3 .github/workflows/ws-mcp-ci.yml, internal/wsrsrc/ci_contract_test.go, scripts/ci-test-shard.sh, ai-docs/manuals/ws-mcp.md |
| scope.surface | internal | none; only production edit is an unexported timer factory on unexported daemonBridge (daemon_bridge.go:153), plus test fixtures, testwait-baseline TSVs, CI matrix/script, and ws-mcp.md |
| scope.new_public_symbol | no | none; adds only an unexported per-daemon bridge timer factory, unexported test stubs, and CI workflow/doc edits |
| scope.new_type_contract | no | none; T0 change preserving RequestDaemonConfirmation and SendDaemonBridgeRequest payloads, defaults, and ci-test-shard.sh selector interface |
| scope.test_surface | existing | rail_drag_trackpad_test.go, board_frame_bands_browser_test.go, question_cards_test.go, testdata/harness-switch-env.cjs, frontend_error_route_test.go, packed_refs_lock_test.go, session_migration_stores_test.go, daemon_bridge_test.go, internal-wsdashboard-01.tsv, internal-wsdashboard-2612-01.tsv, ci_contract_test.go |
| complexity.reuse_points | confirmed | companionActHub.startTimer (companion_act.go:188-204), rewriteAdmissionMarker (rail_worktree_admission_test.go:79-93), topicProject (frontend-viewport-first-switch.test.js:124, testdata/panel-freeze.test.cjs:594), wbUpdateHeld/wbUpdateGroupHeld (testdata/panel-freeze.test.cjs:523), wstestutil.Wait/WaitSignal/WaitContext |
| complexity.side_effect_risk | moderate | introduces a shared unexported timer factory on both live daemonBridge expiry paths (daemon_bridge.go:685,786), deletes 4 testwait-baseline rows, and splits Ubuntu CI matrix in ws-mcp-ci.yml while keeping ci_contract_test.go and ci-test-shard.sh verify aligned |
| risk.correctness | moderate | daemonBridge timer factory must preserve nil-default real timers, deferred stop functions, and non-blocking registration signals across cancel, disconnect, and expiry branches in daemon_bridge.go:656-805 |
| risk.fit | moderate | Phase 2 baseline deletions (internal-wsdashboard-01.tsv:68, internal-wsdashboard-2612-01.tsv:103-105) must satisfy TestTestwaitRatchet, and Phase 3 ws-mcp-ci.yml split must stay synchronized with ci-test-shard.sh, TestCITestShardSelection, and ws-mcp.md:2955 |
| risk.test | high | four Phase 1 tests require -tags browser, Phase 1 Windows fixes and Phase 2 bridge race behavior need Windows verification unavailable on macOS, Phase 2 rewrites WaitSignal/WaitContext sync and deletes testwait-baseline rows, and Phase 3 modifies CI shard contracts |
| risk.security_or_contract | low | T0 internal-only change with zero MCP schema, wire payload, store format, or shipped wsflow surface edits, preserving ws-mcp CI verdict gate and release compatibility |

## Phases

### Phase 1: Repair 4 wsdashboard JS/sandbox fixtures and 3 Windows Go test assumptions

1. **Dashboard JS/sandbox fixtures (`agents-plugin-tool/internal/wsdashboard/`):**
   - `rail_drag_trackpad_test.go`: add `rdMigMark` no-op stub at the stub declaration list (`:23`).
   - `board_frame_bands_browser_test.go`: include `topicProject` in the extracted function list (`:30`).
   - `question_cards_test.go`: include both `wbUpdateGroupHeld` and `wbUpdateHeld` in the extracted helper list (`:19-37`).
   - `testdata/harness-switch-env.cjs`: add `addEventListener() {}` on `ctx.doc` (`:159-162`), covering both `frontend-companion-choice.test.js` and `frontend-harness-switch.test.js`.
2. **Windows Go test assumptions:**
   - `agents-plugin-tool/internal/wsdashboard/frontend_error_route_test.go`: replace `handle.Stat()` closed-handle check (`:355`) with `handle.Write(nil)` checking `errors.Is(err, os.ErrClosed)` while preserving `:358-359`.
   - `agents-plugin-tool/internal/wsindex/packed_refs_lock_test.go`: compare `filepath.Clean` paths at `:245`, match `fmt.Sprintf("%q", lockPath)` at `:214`, `:275`, `:315`, `:462`, and ensure `:278` checks both raw and escaped `.git/worktrees` path fragments. Exclude the surrounding quote delimiters when searching inside a quoted absolute path.
   - `agents-plugin-tool/internal/mcp/session_migration_stores_test.go`: replace `os.WriteFile` on the existing `.git` file (`:1169`) with `os.OpenFile(marker, os.O_WRONLY|os.O_TRUNC, 0)` + `"broken"` write + write/close error checks matching `rail_worktree_admission_test.go:76-93`.
3. **Verification** (run from `agents-plugin-tool/` with Node on `PATH`, without `-short`, and confirm each named test ran with `-v`):
   - `gofmt -l` on the six touched Go files, `go vet ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...`, `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...`, `go vet -tags browser ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...`, and `GOOS=windows go vet -tags browser ./internal/wsdashboard/... ./internal/wsindex/... ./internal/mcp/...` (`-tags browser` includes the three edited Go fixtures and the Go wrapper for the shared Node fixture).
   - Local macOS Go + Node targeted tests:
     - `go test -v -count=1 -run '^(TestFrontendErrorWarmAppendAndClose|TestBrowserTagGuard)$' ./internal/wsdashboard`
     - `go test -v -tags browser -count=1 -run '^(TestRailDragTrackpadRelease|TestChatStreamQuestionCardsUnit|TestBoardFrameBands|TestCompanionChoiceContracts)$' ./internal/wsdashboard` (all four carry `//go:build browser` + `testing.Short()` guards and execute under `node` with no Playwright requirement; `TestCompanionChoiceContracts` runs `frontend-companion-choice.test.js`, `frontend-harness-switch.test.js`, and `frontend-settings-companion-agents.test.js`)
     - `node --test internal/wsdashboard/frontend-companion-choice.test.js internal/wsdashboard/frontend-harness-switch.test.js`
     - `go test -v -count=1 -run '^TestPackedRefsLock' ./internal/wsindex`
     - `go test -v -count=1 -run '^TestSessionMigrationLeasedWorktreesUncertain$' ./internal/mcp`
     - `go test -v -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
   - Remote Windows verification via `exec.locked` on a configured Windows profile if reachable: run the three Windows Go tests (`TestFrontendErrorWarmAppendAndClose`, `TestPackedRefsLock.*`, `TestSessionMigrationLeasedWorktreesUncertain`) and `-tags browser` for `TestRailDragTrackpadRelease|TestChatStreamQuestionCardsUnit|TestBoardFrameBands|TestCompanionChoiceContracts`.
   - Confirm that the Phase 1 implementation diff stays within the seven named files.

### Result (91e7ce27b4) - 2026-12-16

Repaired the four dashboard sandboxes and three Windows assumptions in exactly seven fixture files. Updated the question-card comment to reflect the browser tag. No production paths changed.

All Phase 1 local checks passed with zero warnings or skips. The six Go files were gofmt-clean. Both native and Windows vet passed with and without the browser tag. Verbose runs confirmed both dashboard defaults, all four tagged cases with Node 25.9.0, 45 standalone Node cases, eight packed-refs tests, ten migration subtests and both static guards (1,082 legacy waits). The packed-refs selector also passed with Go 1.23.0. No remote Windows profile was configured, so native Windows results remain for Run 2. Independent review covers the combined change in Phase 3.

### Phase 2: Control daemon bridge expiry in tests

Independent of Phase 1. Edit `agents-plugin-tool/internal/wsdashboard/daemon_bridge.go`, `daemon_bridge_test.go` in that package and only the two wait baseline files below.

1. Route both confirmation and generic bridge expiry through the per-daemon factory. Install the test factory before starting requests. Return a fresh controllable timer per call, signal registration without blocking the producer and always defer its stop function. Preserve all production durations, select cases, cancellation, disconnect, and pending cleanup. Keep the default path covered by existing callers without a hook.
2. Replace fixed timeout overrides and unbounded result waits in these tests. Observe the matching event via `waitForWSEvent` and timer registration via `wstestutil.WaitSignal` for each request before asserting state. Fire only the intended timeout channels. Use `wstestutil.WaitContext` for typed results and cancellation. Register cleanup before waiting and join test goroutines on failure.
   - `TestDaemonBridgeCompanionPauseEchoAndDeniedMapping` must see the matching pending companion request while expiry is held, then `denied` with reason `timeout` and a cleared pause after expiry. Check that the regular lead has no pause and receives `timeout` on explicit expiry. Hold expiry through the config confirmation disconnect and check `tab_gone` and pause removal.
   - `TestDaemonBridgeNoActiveTabTimeoutAndDisconnect` must return `no_active_tab` without registering a timer (replace the elapsed-time assertion with this causal check). Drive expiry for the connected timeout, retain the clear event and late HTTP 409 assertions, and withhold expiry through disconnect to verify `tab_gone`.
   - `TestDaemonBridgeRequestRoundTrip` must keep the generic request timer withheld through the valid reply. Preserve tab, HTTP 200 and payload assertions.
3. Replace `waitForDaemonTabs` polling and `waitForWSEvent` timer with `wstestutil.Wait` and `WaitContext` respectively. Preserve event filtering and closed-stream failure. Delete only the four obsolete rows in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/` for the migrated calls (`internal-wsdashboard-01.tsv:68`, `internal-wsdashboard-2612-01.tsv:103-105`). The ratchet rejects unused entries. Add none.
4. Verify from `agents-plugin-tool/` with gofmt, native and Windows vet as in Phase 1, `go test -race -count=3 -run '^TestDaemonBridge(NoActiveTabTimeoutAndDisconnect|RequestRoundTrip|CompanionPauseEchoAndDeniedMapping)$' ./internal/wsdashboard`, `go test -count=1 -run '^(TestDaemonBridge|TestDaemonCurlImmediateReadsAndGatedWrites)' ./internal/wsdashboard`, and both Phase 1 static guards. Repeat the three affected bridge tests on Windows when available. Report any missing platform evidence.

### Result (005a975664) - 2026-12-16

The private timer factory in 6c447a9804 uses real timers and deferred Stop by default. Each tested request now waits for its WebSocket event and timer registration before inspection or explicit expiry. Completion establishes the no-tab check. Buffered results and cleanup cancel and join outstanding operations on failure.

The three cases passed with Go 1.23.0 and in three race-enabled repetitions on macOS. The broader bridge and gated curl selector, both static guards, gofmt and all four native and Windows vet variants passed with zero warnings. Exactly four obsolete wait exceptions were removed, taking the count from 1,082 to 1,078. The Windows runtime check remains unavailable without a configured remote profile. Independent review covers the complete change in Phase 3.

### Phase 3: Give Ubuntu package groups independent CI budgets

Independent of Phases 1 and 2. Keep the existing selector interface.

1. In `.github/workflows/ws-mcp-ci.yml`, replace the joined Ubuntu entry at `:96` with three entries in order, using `mcp`, `wsagent`, `rest` as both shard and args. Keep whole `ws-mcp` and both `wsdashboard` shards. Update the strategy comment at `:204-212`. Keep the 20 Windows entries, debug filter, lite/long jobs, watchdog limits and aggregate verdict unchanged.
2. Align the exact Ubuntu expectations of `TestCITestShardSelection` in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:463` and retain its per-OS coverage and no-duplicates assertions. Preserve the separate joined-selector tests. Update `agents-plugin-tool/scripts/ci-test-shard.sh:22,926-935` to describe and verify the Linux partition with the separate selectors. Retain the existing selector execution paths. Correct the matrix description in `ai-docs/manuals/ws-mcp.md:2955`.
3. Verify from `agents-plugin-tool/` using `bash -n scripts/ci-test-shard.sh`, `bash scripts/ci-test-shard.sh verify`, `python3 scripts/test_ci_test_shard.py`, and `go test -count=1 -v -run '^TestCI(TestShardSelection|WaitBudgetTimeoutAlignment|PrepWiring|Verdict|SelectorVerdictReleaseGate)$' ./internal/wsrsrc`. Confirm six Ubuntu and twenty Windows entries, full coverage exactly once per OS, and rejection of partial runs. Leave Run 2 execution to the release lead to assess separate job times.
4. Obtain independent `code-review-lite` on the complete change before reporting `done` and `next: merge`.

### Result (2f00f4011d) - 2026-12-16

Ubuntu now gives mcp, wsagent and rest independent jobs with the existing watchdog. The matrix and selector contract landed in 02fda1674a. The runbook matches the resulting six Ubuntu jobs and twenty Windows jobs. Comparing against deba3a439b confirmed unchanged Windows entries and executable workflow logic outside the matrix.

Bash syntax and full/lite verification passed for 104 default and two long packages with zero gaps or duplicates. All 27 Python tests, all five Go CI contract tests including rejection of partial dispatches, and both static guards passed without skips or warnings. The isolated Go 1.23.0 shard selector test passed in 165.49s after raising the external command limit from 120s to 600s. The CI time limits are unchanged.

Independent code-review-lite and performance reviews of deba3a439b..2f00f4011d found no issues. Run 2 timing, native Windows results and the separate wsremote retry failure remain with the release lead.
