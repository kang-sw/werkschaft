---
title: v0.55.9 CI Run 3 typed-nil 예외 스택 크래시·테스트 대기 버짓·Ubuntu 대시보드 3샤드 수선
related:
  - 261216-bug-v0559-ci-run2-sync-exec-liveness-and-holder-drain-test
  - 261214-refactor-retire-turn-done-report-contract-and-unify-mail
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7d2a9682b74441be
sage-review-completeness-reviewed: 7d2a9682b74441be
completed: 2026-12-16
---

# Fix v0.55.9 CI Run 3 typed-nil Windows crash, test wait/sync defects, and Ubuntu wsdashboard 3-shard balance

## Background

[v0.55.9 CI Run 3](https://github.com/kang-sw/werkschaft/actions/runs/49608493919) on `release/0.55.9` (`3dd96325f8a23d749020fcf10c5c3ff7a4a330c8`) passed both previously failing Run 2 Ubuntu `cmd/ws-mcp` regressions and 27 of 33 executed test/build jobs, failing in 6 test jobs (7 distinct root causes). All affected source, test, workflow, and script files are identical between `release/0.55.9` (`3dd96325f8a2`) and `develop` (`f83054aceed2`), except the frozen `testwait-baseline` filename for `quota_continuation_test.go`:

1. **Windows `rest-1` `wsremote` `0xc0000005` (`152774173257.log`, Go #82978 typed-nil exception-stack corruption):**
   - `agents-plugin-tool/internal/wsremote/cf_deploy.go:59-78` defines `(*DeployStepError).Error()` without a nil-receiver check while `CFDeployStatus.Error` (`*DeployStepError`) is `nil` during running and successful deployments (`cf_deploy.go:310,366-369`, `cf_deploy_shared.go:59`).
   - `agents-plugin-tool/internal/wsremote/cf_deploy_test.go:207-214` (`cfTestFinished`) runs `fmt.Sprint(runner.status)` on every wait poll. Go's `fmt` recursively invokes `(*DeployStepError).Error()` on the typed nil pointer, triggering a hardware access violation (`0xc0000005`) that `fmt` recovers.
   - On GitHub-hosted `windows-2025-vs2026` AMX runners with Go 1.23.12 (`GOAMD64=v1`, `-race` disabled), Windows extended-state exception dispatch exceeds Go's 4 KiB Windows stack guard (Go issues #82978 / #82977), silently corrupting the adjacent goroutine stack immediately below the test goroutine. Both Run 1 (`152656155422.log`, G7069 HTTP server) and Run 3 (`152774173257.log`, G4732 `attachmentJobWorker` faulting in `runtime.sellock` at `addr=0xffffffffffffffff`) exhibit the exact same `0x3fe0` relative stack offset below the test goroutine.
   - A sweep across `agents-plugin-tool/internal/` identified a second routine wait-predicate trigger (`agents-plugin-tool/internal/wsagent/mini_assistant.go:35,48` `*MiniUnavailableError` formatted via `fmt.Sprintf("%+v %v", st, err)` at `mini_assistant_test.go:312`) plus three additional confirmed unguarded pointer-receiver `Error()` methods on nullable error types (`wsremote/transport.go:46` `*APIError`, `wsremote/contracts.go:170` `*Error`, `wsindex/apply.go:72` `*RefusalError`).

2. **Windows `mcp-4` `TestSessionRecordCacheReadMetadataRace/before-read` (`152774172732.log`, `session_record_cache_revalidation_test.go:175`):**
   - The `replace` hook atomically replaces a 14-byte file (`{"root":"old"}`) with an equal-size 14-byte file (`{"root":"new"}`) and restores the identical backdated mtime `now.Add(-time.Minute)` (`session_record_cache_revalidation_test.go:138,147-161`).
   - On Windows, `wsstate/file_identity_windows.go:8-15` uses `CreationTime` as its remaining discriminator (per `fcf912cd6b` and `wsstate/dir_stamp_test.go:32-37`). When both files are created within one Windows system clock tick, `CreationTime` compares equal and `SameFileMetadata(pre, after)` legitimately returns `true`, causing the non-nil metadata assertion at `:175` to fail even though `"new"` bytes were returned.

3. **Ubuntu `lite` `TestNativeDiscardLifecycleRuntimeSubtree/closeCascade` (`152774171450.log`, `native_discard_lifecycle_test.go:515`, 180s timeout):**
   - Production intentionally admits and wakes parent mail before committing child `b`'s terminal settlement (`spawn.go:409-420`, `child_mail.go:56-58,123-126,168-182`).
   - Shared fixture `settledPair` (`agents-plugin-tool/internal/wsagent/agent_tools_test.go:100-118`) immediately calls `ap.reply("a done")` after receiving `b`'s completion mail without waiting for `b`'s terminal checkpoint. When `b`'s checkpoint is still pending, `a`'s `refreshHolding()` observes `b` open, settling `a`'s second turn as `interim` (`settled=2 turnOpen=false lastTurn=<nil> holding=false`), unlike sibling `children_test.go:297-301`.

4. **Windows `wsagent-3` `quota_continuation_test.go:335,536,791` (`152774173016.log`):**
   - All three failures hit `timed out waiting for process Send` on the very first `p.nextSend(t)` under heavy CI batch load (batch 6 ran 206s; concurrent passing tests took 100.70s and 70.72s).
   - `quotaProc.nextSend` (`quota_continuation_test.go:77-85`) and `fireQuotaDuringWork` (`:594-598`) still use legacy hardcoded `time.After(3 * time.Second)` positive waits recorded in the frozen `testwait-baseline`.

5. **Ubuntu `dashboard-0` `TestFileViewKinds` (`152774173036.log`, `file_route_test.go:153`, 0.80s):**
   - `fileView()` (`file_route_test.go:21-29`) calls `testClient().Get()`, inheriting `daemon_test.go:25-27`'s hardcoded 500ms health-probe timeout. Cold embedded-asset template rendering on the first Markdown request routinely takes 633–770ms (already documented in `pages_test.go:120-148`, which omits the 500ms deadline for content GETs).

6. **Ubuntu `dashboard-0` batch 21 840s shard watchdog exhaustion (`152774173036.log`, exit 124):**
   - With 2 Ubuntu `wsdashboard` shards, modulo test selection (`scripts/ci-test-shard.sh:221-248,715-720`) places both expensive asset-rebuild tests on shard 0: `TestAssetIDFollowsAssetContent` (index 204, 130.28s) and `TestDevAssetsIDFollowsEverySourceFragment` (index 1424 on `release/0.55.9` Linux; index 1430 on `develop` Linux / 1431 on `develop` macOS after 6 `TestAuditDisplay*` tests in `audit_display_test.go`, 173.02s) — 303.30s combined. Batch 21 started with only 28s remaining of the 840s shard budget and hit exit 124 during `TestWebSocketStreamsSendWhatSSESends` (~16.8s minimum quiet checks across 24 `collect()` waits at `settle = 700ms` after 19.85s of earlier tests).
   - Splitting Ubuntu `wsdashboard` into 3 shards (`0 3`, `1 3`, `2 3`) separates index 204 (shard 0) and index 1424 / 1430 (shard 2) while preserving the 840s limit and 100% coverage. (4 shards would still place both on shard 0 at `release/0.55.9`'s index 1424.)

7. **Windows `dashboard-2` `TestEnsureElectronPreflightAndFreshHealth/older-minor_daemon_is_replaced_without_an_explicit_request` (`152774173075.log`, `ensure_electron_test.go:239`):**
   - The in-process successor subtest uses legacy `daemon_test.go:294-319,371-373` test-only budgets (`sp.lockWait = 2s`, `opts.StartWait = 3s`, `opts.Log = nil`) instead of the unified positive-wait budget and diagnostic logger (`positiveEnsureOpts` precedent at `daemon_test.go:388-404`), returning `Ensure = unavailable, <nil>, 1 spawns` under Windows CI load (production uses 180s lock / 195s startup budgets).

## Decisions

- **Nil-receiver guards on confirmed pointer-receiver `Error()` methods plus scalar wait-predicate formatting:**
  - Add `if e == nil { return "<nil>" }` to the five confirmed unguarded pointer-receiver `Error()` methods (`wsremote/cf_deploy.go:66` `*DeployStepError`, `wsremote/transport.go:46` `*APIError`, `wsremote/contracts.go:170` `*Error`, `wsagent/mini_assistant.go:35` `*MiniUnavailableError`, `wsindex/apply.go:72` `*RefusalError`), preserving `fmt`'s existing `<nil>` string representation while eliminating hardware nil-dereference faults and Go #82978 Windows exception-stack corruption.
  - Replace routine wait-predicate struct formatting with scalar diagnostics in `wsremote/cf_deploy_test.go:212` (`fmt.Sprintf("state=%s step=%s", runner.status.State, runner.status.Step)`) and `wsagent/mini_assistant_test.go:312` (`fmt.Sprintf("active=%t err=%v", st.Active, err)`).
  - *Rejected:* `GODEBUG=asyncpreemptoff=1`, skipping Windows `wsremote` tests, altering `Bridge.Close` / attachment channels, or upgrading the Go toolchain alone (upstream backports turn silent corruption into an earlier fatal error without removing the recovered nil dereference).
- **Deterministic replacement mtime in `TestSessionRecordCacheReadMetadataRace` (`mcp/session_record_cache_revalidation_test.go:151`):**
  - Backdate the replaced file in `replace` to `now.Add(-2 * time.Minute)` instead of `now.Add(-time.Minute)`, keeping both mtimes outside the 2-second racy window while making atomic replacement of equal-size 14-byte files observable even when Windows creates both files in the same clock tick.
  - *Rejected:* Sleeps, Windows skips, relaxing the metadata assertion, or adding extra Windows handle opens in production (`wsstate/file_identity_windows.go` intentionally avoids extra handle opens per `fcf912cd6b`).
- **Child terminal checkpoint barrier in `settledPair` (`wsagent/agent_tools_test.go:110-111`):**
  - Wait for child `b`'s terminal checkpoint (`h.settledLoop(b)` and `requireChildStamp(t, h.record(b), 1, TurnDone)`) before `ap.reply("a done")`, matching `children_test.go:297-301` and preserving Target #1's deliberate mail-before-checkpoint ordering (`261214-refactor-retire-turn-done-report-contract-and-unify-mail`).
  - *Rejected:* Increasing test timeouts (cannot resolve an already-settled `interim` state) or changing production mail-before-checkpoint ordering.
- **Migrate `quota_continuation_test.go` positive waits to `wstestutil` and remove stale baseline rows:**
  - Replace `time.After(3 * time.Second)` in `quotaProc.nextSend` (`:77-85`) with `wstestutil.WaitContext(t)` and in `fireQuotaDuringWork` (`:594-598`) with `wstestutil.WaitSignal(t, "quota timer fired", done)`, deleting the two corresponding baseline rows from `internal/wstestutil/testdata/testwait-baseline/internal-wsagent-2612-02.tsv` on `develop` (cherry-picking onto `release/0.55.9` adapts that 2-line deletion to `internal-wsagent-2612-01.tsv:102-103`).
  - *Rejected:* Using `ShortTimeout*` (reserved for intentional timeout-error assertions <=2s per `ai-docs/manuals/testing.md`) or raising hardcoded duration literals.
- **Remove 500ms probe timeout from `fileView()` content GET (`wsdashboard/file_route_test.go:21-29`):**
  - Use `wstestutil.WaitContext(t)` + `http.NewRequestWithContext` with `localhostTestHTTPTransport()` (no 500ms probe timeout), closing idle connections and checking `io.ReadAll` errors, matching `pages_test.go:120-148`.
- **Rebalance Ubuntu `wsdashboard` CI from 2 shards to 3 shards:**
  - Update `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, and `ai-docs/manuals/ws-mcp.md` together to `wsdashboard 0 3`, `1 3`, `2 3`, separating both heavy asset-rebuild tests onto distinct shards while keeping the 840s shard limit and full coverage.
  - *Rejected:* 4 shards (places both index 204 and index 1424 back on shard 0 on the `release/0.55.9` Linux test inventory), raising the 840s shard timeout, or skipping asset tests.
- **Unified positive wait budgets and failure diagnostics in `TestEnsureElectronPreflightAndFreshHealth` (`wsdashboard/ensure_electron_test.go:169-192,222-241`):**
  - Derive `sp.lockWait` and `opts.StartWait` from `wstestutil.WaitDeadline(t)`, bound `Ensure` with `wstestutil.WaitContext(t)`, and capture `opts.Log` in a buffer reporting `ensureFailureDetails(sp, logBuf)` on failure across both successful prepared-replacement subtests while preserving `noColdStart`, the admission callback, and the intentional unavailable subtest at `:193-205`.
- **Compatibility Tier — T0 transparent:**
  - Production edits are strictly defensive `if e == nil { return "<nil>" }` guards on five pointer-receiver `Error()` methods (identical output to `fmt`'s existing panic recovery, zero behavior change for non-nil errors). All other changes are test fixtures, CI sharding, contract test, and manual documentation. No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, tracker event, or config/rsrc manifest changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/ and updated directly for Ubuntu shard count)
- Keep edits tightly scoped to the exact files above so the merge commit cherry-picks cleanly onto `release/0.55.9` (`3dd96325f8a2`) with only the documented 2-line `testwait-baseline` TSV filename adaptation (`internal-wsagent-2612-02.tsv` on `develop` vs `internal-wsagent-2612-01.tsv` on `release/0.55.9`).
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or new `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted checks and `exec.locked` for `-race` or multi-package suites).
- Keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. Obtain one clean independent `code-review-lite` pass before reporting `done` and `next: merge`.

## Prior Decisions

- 261216-bug-v0559-ci-run1-dashboard-fixtures-and-windows-tests (2026-12-16, commit): "Separate whole mcp, wsagent and rest Ubuntu jobs give each the existing watchdog budget; preserve joined-selector support, test partitions, coverage and duplicate assertions, Windows, debug and verdict behavior." — bearing: constrains
- 08a862462b (2026-12-16, commit): "Preserve implementation wait helpers and develop mail-hold lifecycle, restore time import, and restrict both baseline shards to existing target rows." — bearing: constrains
- 32ebb59088 (2026-12-15, commit): "In settledPair, ap.nextSent returns before kickInput commits rec.TurnOpen = true, allowing the previous interim TurnDone record to satisfy the un-gated poll" — bearing: supports
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Replaced legacy eventually/waitWSCompact/noSend/time.Sleep/time.After waits with wstestutil.Wait, wstestutil.WaitSignal, and conv.do/requireNoProcSend causal barriers" — bearing: supports
- c0cdb8823a (2026-12-15, commit): "Preserves typed-channel select semantics in rail_history_test.go using AST-sanctioned time.NewTimer(time.Until(wstestutil.WaitDeadline(t))) without adding testwait baseline rows." — bearing: supports
- a4cd8d4a12 (2026-12-13, commit): "Metadata belongs only to read-loaded entries verified by matching pre/post stats. Write-through and discovery installs carry no metadata, preventing an external replacement from being stamped onto stale bytes." — bearing: constrains
- 4170fea5a5 (2026-12-03, commit): "Expose fixed progress messages and typed errors instead of forwarding command diagnostics. HOST_TOKEN travels only through stdin, and secret command output is discarded even when a CLI echoes its input." — bearing: constrains
- 8f59ff63df (2026-11-23, commit): "Wait for real pre-lock initialization before asking the predecessor to drain. Check its identity again before sending shutdown." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/{wsremote,wsagent,wsindex,mcp,wsdashboard,wsrsrc,wstestutil}`, `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`, `ai-docs/manuals/ws-mcp.md` |
| scope.surface | cross-module | fixes pointer-receiver `Error()` methods on exported error types (`wsremote.DeployStepError`, `wsremote.APIError`, `wsremote.Error`, `wsagent.MiniUnavailableError`, `wsindex.RefusalError`) plus test fixtures and CI shard config |
| scope.new_public_symbol | no | adds nil-receiver guards to existing `Error()` methods and unexported/test-only helpers and unit tests |
| scope.new_type_contract | no | T0 transparent: preserves `fmt`'s `<nil>` rendering and non-nil `Error()` output, error types, MCP schemas, `/mcp` hello, and store formats |
| scope.test_surface | existing | updates existing test files across `wsremote`, `wsagent`, `wsindex`, `mcp`, `wsdashboard`, `wsrsrc`, plus `internal-wsagent-2612-02.tsv` |
| complexity.reuse_points | confirmed | `wstestutil.WaitContext`, `wstestutil.WaitSignal`, `wstestutil.WaitDeadline`, `localhostTestHTTPTransport`, `ensureFailureDetails`, `h.settledLoop`, `requireChildStamp`, `onPersistRecord` |
| complexity.side_effect_risk | moderate | touches 5 production `Error()` methods across 3 packages and aligns CI matrix, shard script, `ci_contract_test.go`, and `ws-mcp.md` together |
| risk.correctness | moderate | guards typed-nil `Error()` dereferences, fixes `settledPair` race and Windows `SameFileMetadata` tick edge, and preserves 100% CI shard coverage across 3 Ubuntu `wsdashboard` shards |
| risk.fit | moderate | keeps edits cherry-pickable onto `release/0.55.9`, coordinates `internal-wsagent-2612-02.tsv` vs `internal-wsagent-2612-01.tsv`, and aligns `ws-mcp-ci.yml`, `ci-test-shard.sh`, `ci_contract_test.go`, and `ws-mcp.md` |
| risk.test | high | resolves 6 CI job failures across Windows and Ubuntu, migrates baselined waits in `quota_continuation_test.go`, and updates `settledPair`, `fileView`, and `Ensure` test harnesses under `TestTestwaitRatchet` |
| risk.security_or_contract | low | defensive `if e == nil { return "<nil>" }` guards and test/CI changes only; no auth, MCP, wire, or store schema changes |

## Phases

### Phase 1: Fix typed-nil Error guards, test wait/sync defects, and Ubuntu wsdashboard 3-shard split

1. **Typed-nil `Error()` guards and scalar wait formatters:**
   - Add `if e == nil { return "<nil>" }` at the start of `(*DeployStepError).Error()` (`agents-plugin-tool/internal/wsremote/cf_deploy.go`), `(*APIError).Error()` (`agents-plugin-tool/internal/wsremote/transport.go`), `(*Error).Error()` (`agents-plugin-tool/internal/wsremote/contracts.go`), `(*MiniUnavailableError).Error()` (`agents-plugin-tool/internal/wsagent/mini_assistant.go`), and `(*RefusalError).Error()` (`agents-plugin-tool/internal/wsindex/apply.go`).
   - Update `cfTestFinished` (`agents-plugin-tool/internal/wsremote/cf_deploy_test.go:212`) to return `runner.done == nil, fmt.Sprintf("state=%s step=%s", runner.status.State, runner.status.Step)` and `agents-plugin-tool/internal/wsagent/mini_assistant_test.go:312` to return `err == nil && st.Active, fmt.Sprintf("active=%t err=%v", st.Active, err)`.
   - Add focused regression unit tests in `wsremote/cf_deploy_test.go`, `wsagent/mini_assistant_test.go`, and `wsindex/apply_test.go` verifying `(*T)(nil).Error() == "<nil>"` and `fmt.Sprint(...)` on zero-value parent structs (`CFDeployStatus{}`, `MiniState{}`, etc.) execute without panicking.
2. **Windows `mcp-4` session record cache revalidation test:**
   - Update `agents-plugin-tool/internal/mcp/session_record_cache_revalidation_test.go:151` (`replace` closure only) to backdate the replacement file to `now.Add(-2 * time.Minute)` with an explanatory comment on Windows same-clock-tick `CreationTime` coincidence.
3. **Ubuntu `lite` `settledPair` synchronization and Windows `wsagent-3` quota continuation waits:**
   - In `agents-plugin-tool/internal/wsagent/agent_tools_test.go:110-111`, add `h.settledLoop(b)` and `requireChildStamp(t, h.record(b), 1, TurnDone)` immediately before `ap.reply("a done")`, and add deterministic regression coverage delaying child `b`'s terminal checkpoint via `onPersistRecord` (`runner_conv_state.go:278-286`) before releasing it ahead of `a`'s final reply.
   - In `agents-plugin-tool/internal/wsagent/quota_continuation_test.go`, migrate `quotaProc.nextSend` (`:77-85`) to `wstestutil.WaitContext(t)` and `fireQuotaDuringWork` (`:594-598`) to `wstestutil.WaitSignal(t, "quota timer fired", done)`, removing the two corresponding baseline lines from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-2612-02.tsv`.
4. **Ubuntu `dashboard-0` `fileView` client, 3-shard split, and Windows `dashboard-2` `Ensure` budgets:**
   - Update `fileView()` in `agents-plugin-tool/internal/wsdashboard/file_route_test.go:21-29` to use `wstestutil.WaitContext(t)`, `http.NewRequestWithContext`, `localhostTestHTTPTransport()` without the 500ms timeout, `defer tr.CloseIdleConnections()`, and `io.ReadAll` error checking.
   - Update `TestEnsureElectronPreflightAndFreshHealth` in `agents-plugin-tool/internal/wsdashboard/ensure_electron_test.go:169-192,222-241` to derive `sp.lockWait` and `opts.StartWait` from `wstestutil.WaitDeadline(t)`, bound `Ensure` with `wstestutil.WaitContext(t)`, and capture `opts.Log` into a buffer included via `ensureFailureDetails(sp, logBuf)` on failure, keeping `noColdStart`, prepared admission, and the intentional unavailable subtest at `:193-205` unchanged.
   - Update Ubuntu `wsdashboard` from 2 shards to 3 shards across `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/ci-test-shard.sh`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, and `ai-docs/manuals/ws-mcp.md`.
5. **Verification (from `agents-plugin-tool/`):**
   - Ensure the filters below match every new regression test, including direct calls on all five nil receivers and the delayed `settledPair` checkpoint. Adjust filters to the implemented test names and record the executed tests in the Result.
   - `gofmt -l` on touched Go files; native and `GOOS=windows` `go vet` across `./internal/wsremote/...`, `./internal/wsagent/...`, `./internal/wsindex/...`, `./internal/mcp/...`, `./internal/wsdashboard/...`, `./internal/wsrsrc/...`, `./internal/wstestutil/...`.
   - `go test -race -count=5 -run '^(TestCFSharedStagedSecretRetry|TestBridgeDisconnectVerifyReopen|TestDeployStepErrorNil|Test.*NilError)' ./internal/wsremote` (covering the new nil-error tests and both crashing tests).
   - `go test -race -count=10 -run '^TestSessionRecordCache(MetadataRevalidation|ReplaceAndRacyWindow|ReadMetadataRace|WriteThroughCapturesMetadataOnce)$' ./internal/mcp`.
   - `go test -race -count=5 -run '^(TestNativeDiscardLifecycleRuntimeSubtree|TestQuotaContinuation|TestMiniHarnessPrecedenceSwitchHistoryAndStop|TestMiniUnavailable|TestSettledPair)' ./internal/wsagent`.
   - `go test -race -count=5 -run '^(TestFileViewKinds|TestFileViewLocalPathsAndLANConfinement|TestFileViewRendersHTMLPage|TestFileViewPageFollowsTheLanguage|TestEnsureElectronPreflightAndFreshHealth|TestSuccessorDelayedShutdownAndStartupBudget|TestWaitForSuccessorDelayedShutdownAndStartup)$' ./internal/wsdashboard`.
   - `go test -count=1 -run '^(TestRefusalError|TestAcquireMatrix)' ./internal/wsindex`.
   - `go test -count=1 -run '^(TestCITestShardSelection|TestCIWaitBudgetTimeoutAlignment)' ./internal/wsrsrc` and `bash scripts/ci-test-shard.sh verify`.
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
   - Check backport cleanliness against `release/0.55.9` (`3dd96325f8a2`) via `git merge-tree --write-tree -Xno-renames --merge-base=<base> 3dd96325f8a2 HEAD` (expecting clean merge on all files except the known `testwait-baseline` TSV filename adaptation, which should be documented in `### Result`).
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.

### Result (5454b94781) - 2026-12-16

Five pointer-receiver `Error()` methods now return `<nil>` for nil receivers. The T0 change preserves non-nil output and touches no stored data or wire format. Scalar wait diagnostics avoid formatting nullable status fields. The cache fixture distinguishes equal-size replacements by mtime, and the shared parent fixture checks the child’s persisted terminal stamp before replying. The new regression holds the terminal write through mail delivery and releases it before joining the child loop. Quota, content GET and prepared replacement waits use shared budgets. The Ubuntu dashboard matrix, verifier, contract and manual use three shards. Windows and the 840-second watchdog are unchanged.

Verification on macOS arm64 with Go 1.26.2 completed with zero warnings and zero skipped tests. The Phase 1 selectors ran the following groups.

- `go test -race -count=5` passed for wsremote (TestCFSharedStagedSecretRetry, TestBridgeDisconnectVerifyReopen, TestRemoteNilError), wsagent (all 16 TestQuotaContinuation tests, TestMiniUnavailableAndStateHasZeroFileOperations, TestMiniUnavailableNilError, TestMiniHarnessPrecedenceSwitchHistoryAndStop, TestSettledPairWaitsForChildCheckpoint and TestNativeDiscardLifecycleRuntimeSubtree), and all seven listed wsdashboard tests.
- `go test -race -count=10` passed for all four listed session cache tests. `go test -count=1` passed for TestRefusalErrorNil, TestAcquireMatrix, TestCITestShardSelection, TestCIWaitBudgetTimeoutAlignment, TestTestwaitRatchet and TestWindowsTestStaticGuards.
- `gofmt -l`, `git diff --check`, `bash -n` and native and Windows/amd64 `go vet` passed across the specified files and packages. `bash scripts/ci-test-shard.sh verify` found zero gaps and duplicates in both full and lite inventories (106 packages). Linux heavy/browser source inventories place the asset rebuilds on shards 0 and 2 at indices 204 and 1430 on develop, 204 and 1424 on the release. Hosted CI was not rerun.
- `git merge-tree --write-tree -Xno-renames --merge-base=3467a82555 3dd96325f8a2 5454b94781` returned the expected sole modify/delete conflict for `internal-wsagent-2612-02.tsv`. In a temporary release index, all 18 files applied cleanly after redirecting just that deletion to `internal-wsagent-2612-01.tsv` lines 102–103. The release branch was unchanged.
- Independent `code-review-lite` and `code-review-performance:medium` reviews of `3467a82555..5454b94781` were clean. No unresolved findings.
