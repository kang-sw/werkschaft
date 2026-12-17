---
title: "스윕 4 비-MCP 실패(만료 플래그 경합·파일 I/O·Python 해석) 및 리뷰 S4-08~S4-11 수선"
related:
  - 261214-feat-custom-bundle-per-tier-bg-redesign
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 591834adb9536058
sage-review-design-reviewed: 591834adb9536058
completed: 2026-12-15
---

# Sweep 4 Repair: Expiry Flag Race, Non-MCP Suite Failures, and Review S4-08..S4-11

## Background

Immediate Review Sweep 4 (`060097cb0258025d2750aa339d5319bfb8cd07fc..efb75e34655efaf304c2ec8eb8214ec65b87c5d1`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/f65fc5f3-01-findings.md`) returned `outcome: fix` with 1 Critical (`S4-01`) and 10 Important (`S4-02`..`S4-11`) findings:
- The combined non-MCP `lite` shard failed twice (`S4-01`) across three sites:
  1. `wsagent/pooled_compaction_test.go:230` hardcoded `wsagent/record.go:530:create_temp`, which shifted to line 532 when `f4eb5f859bef` added `TierBundleTier` at `record.go:230-231`.
  2. `wsagent/agent_expiry_test.go:570` (`TestChildWaitingExpiryRetriesAfterFailedClose`) exposed a stuck-flag hazard in `wsagent/agent_delivery.go:216-237` (triggered here by the test fixture; see Decisions): `c.expireIfDue()` sets `c.expiring = true` before invoking `r.expireLater` / `r.expireChecked`, which return early on `r.closing` or `r.convKnown(id) == nil` without clearing `c.expiring`, leaving the flag permanently stuck `true`. The test also uses a 50ms background heartbeat ticker and legacy 15s `eventually` waits instead of deterministic heartbeat triggers and `wstestutil.Wait`.
  3. `wsext/python_resolve_test.go:42` (`TestResolvePythonSkipsOlderPathCandidate`) selected `/opt/homebrew/bin/python3` under shard load because it neither cleared `WS_MCP_HOLDER_PYTHON` nor isolated the test from the 3s `probeTimeout` cold-start fallthrough to macOS host fallback paths.
- Four independent non-bundle test-contract findings (`S4-08`..`S4-11`) require bounded repairs: legacy `eventually` waits and production-constant tautology in `wsagent/compact_failed_text_test.go`, missing distinct staged-close collision test in `mcp/server_stdio_git_test.go`, and index-based `ErrDuplicateSource` stubbing in `wsagent/audit_checkpoint_retry_test.go`.
- Per cross-lead split with Home Sub, custom-bundle findings `S4-02`..`S4-07` are absorbed into `261214-feat-custom-bundle-per-tier-bg-redesign` (`impl/develop/polo-most-boxer`) and are explicitly out of scope here to avoid merge conflicts.

## Decisions

- **Clear `c.expiring` on early abort paths (`S4-01b`, defensive production hardening):** Pass the originating `*conv` from `c.expireIfDue()` into `r.expireLater` / `r.expireChecked` via internal owner-carrying helpers (e.g. `expireLaterFrom(owner, id)` / `expireCheckedFrom(owner, id, checkAge)`); the existing `expire(id)` path and parked-child callers stay owner-less (`nil` owner means no clear). On the synchronous `r.closing` early return (`agents-plugin-tool/internal/wsagent/agent_delivery.go:216-219`) the code already runs on the owner's own loop (`heartbeat` -> `expireIfDue` -> `expireLater`, `runner_conv.go:961-969`, `agent_delivery.go:207`), so clear `owner.expiring = false` directly under `owner.mu` there - never through `owner.do`, which blocks forever on the unbuffered `c.reqs` (`runner_conversation.go:209`, `runner_conv.go:715-724`) when called from the loop itself. On the asynchronous `r.convKnown(id) == nil` early return (`agent_delivery.go:234-237`, inside the `expireLater` goroutine) clear it through `owner.do(...)` (no-op once `owner.done` closes), matching the existing retry-clear pattern at `agent_delivery.go:254-259`. Framing: the observed Sweep 4 failure is a test-fixture artifact (the test deletes `a` from `r.convs` at `agent_expiry_test.go:545-547` while a 50ms background heartbeat re-runs `expireIfDue`, stranding `expiring=true` via the nil-conv branch); in production the stuck flag only survives on a conv that is closing or parked out, so this change is hardening, not a user-visible bug fix. Rejected: test-only synchronization that leaves the stuck-flag path unhandled; clearing via `owner.do` on the synchronous closing branch (deadlocks the conv loop and `Runner.Close`'s `wg` wait).
- **Deterministic heartbeat and unified wait in `TestChildWaitingExpiryRetriesAfterFailedClose` (`S4-01b`, `ai-docs/manuals/testing.md`):** Configure `o.heartbeat = time.Hour` (matching `TestHeartbeatExpiryKeepsAncestorAcrossClosedBridge` and `TestHeartbeatExpiryRechecksTreeAfterCheckoutRelease` in `agents-plugin-tool/internal/wsagent/agent_expiry_test.go:360,404-406,429,442`), drive the initial and retry heartbeats explicitly via `c.do(c.heartbeat)`, and replace all three legacy `eventually(...)` calls (`agent_expiry_test.go:559,570,589`) with `wstestutil.Wait(t, ...)`.
- **Line-shift-resilient `file_io_site` attribution in `TestPooledSummaryActionIODelta` (`S4-01a`, `f65fc5f3-01-findings.md`):** Normalize `file_io_site:<pkg>/<file>:<line>:<op>` entries in the test delta map to `file_io_site:<pkg>/<file>:<op>` (summing per `<pkg>/<file>:<op>`, matching `mcp/dashboard_registration_test.go:30-39` and `wsagent/summary_writer_io_test.go:13-21`) while keeping exact `reflect.DeepEqual` assertions on `file_io_total` (`6`), every `file_io_<op>` count, and every `<pkg>/<file>:<op>` site bucket; apply the same normalization to the Windows-only expected extras (`pooled_compaction_test.go:236-239`, `wsagent/replace_file_windows.go` / `wsstate/replace_file_windows.go` `atomic_replace`) so Windows parity from `261214-bug-v0558-ci-test-parity-and-windows-shards` is preserved. Rejected: only updating `:530:` to `:532:`, which breaks again on any future line edit in `record.go`.
- **Isolate `WS_MCP_HOLDER_PYTHON` and probe scheduling in `wsext` resolution tests (`S4-01c`, `f65fc5f3-01-findings.md`):** Clear `WS_MCP_HOLDER_PYTHON` (`t.Setenv(PythonEnv, "")` or isolated test `getenv`) in `TestResolvePythonSkipsOlderPathCandidate` and `TestLaunchEnvOptionsUsesDefaultPathScan` (`agents-plugin-tool/internal/wsext/python_resolve_test.go`), and inject a deterministic in-process `pythonresolve.Probe` via `resolvePython` (plus an unexported `pythonProbe pythonresolve.Probe` seam on `launchEnvOptions` in `agents-plugin-tool/internal/wsext/launch.go` if needed for `TestLaunchEnvOptionsUsesDefaultPathScan`; `launchEnvOptions.resolvePython` at `launch.go:64-69` currently calls exported `ResolvePython`, which takes no probe, so the seam must route through unexported `resolvePython(..., probe)`) that fails the test if any host fallback path (such as `/opt/homebrew/bin/python3`, `pythonresolve.go:85-90`) is probed. The injected probe must decide by the candidate's reported version (reading the shim's declared version or executing it), not by path, so `TestResolvePythonSkipsOlderPathCandidate` still exercises the version-based skip of the 3.9 shim rather than becoming tautological. Real subprocess probing remains covered by `pythonresolve/pythonresolve_test.go:117-150`.
- **Unified waits and literal fallback assertion in `wsagent/compact_failed_text_test.go` (`S4-08`, `S4-11`, `ai-docs/manuals/testing.md`):** Replace the four legacy `eventually(...)` calls (`compact_failed_text_test.go:160,163,210,213`) with `wstestutil.Wait` and synchronized predicates, and assert the literal string `"compaction failed without a reported reason"` directly at lines `264,310-312` rather than referencing the production constant.
- **Distinct staged-close collision test (`S4-09`, `f65fc5f3-01-findings.md`):** Add a test case in `agents-plugin-tool/internal/mcp/server_stdio_git_test.go` (alongside line 1255, keeping the existing same-stem fixture) staging two distinct `ready/`->`.done/` ticket moves whose stems derive the same branch (`261214-feat-close-18913` and `261214-feat-close-95538` both deriving `dice-flock-putt`) on `impl/base/dice-flock-putt` with no active matches, asserting `ambiguous` and its nudge in both JSON and text outputs.
- **Envelope identity and sequence checks in `wsagent/audit_checkpoint_retry_test.go` (`S4-10`, `f65fc5f3-01-findings.md`):** Update the uncertain-write test double (`audit_checkpoint_retry_test.go:64-75,241`) to verify original `SourceID`, matching envelope identity, and sequence on every retry attempt, returning `ErrDuplicateSource` only for retained matching identity rather than unconditionally by call index.
- **Compatibility tier: T0 (transparent).** Internal goroutine-state cleanup and test hardening only; zero changes to MCP schemas, HTTP endpoints, on-disk formats, or release manifests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Out of scope: Sweep 4 custom-bundle findings `S4-02`..`S4-07` (handled by `261214-feat-custom-bundle-per-tier-bg-redesign`); do not edit custom-bundle files (`dashboard-settings-tiers*`, `bundle-badge.ts`, `pageview_tier_badges.go`, `tier_routing*`, `wsagent/spawn.go`).
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): zero new unbaselined legacy waits; never add baseline rows; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).
- Migrate `eventually` callers only; leave the `eventually` helper (`wsagent/fake_test.go:505-511`) and its baseline row to ready ticket `261214-refactor-hot-package-test-wait-migration`. Expect merge-time overlap with that ticket in wsagent test files, and with `261214-refactor-retire-turn-done-report-contract-and-unify-mail` in `agent_delivery.go` (its `expiryIncarnation`/`lastTurnID` edits at lines 282-328 are disjoint from lines 188-260 edited here).

## Prior Decisions

- c49f587c01 (2026-12-14, commit): "Two-layer guarantee per decisions (3876), (3927), and (3929): preserve specific per-site failure text at emitters and normalize empty/whitespace CompactFailed Text once in conv.applyMode." — bearing: constrains
- a849149fae (2026-12-14, commit): "Preserves wsaudit.ErrDuplicateSource as success without advancing nextSeq so an idempotent retry after an uncertain write succeeds cleanly." — bearing: constrains
- 261214-bug-v0558-ci-test-parity-and-windows-shards (2026-12-14, commit): "TestPooledSummaryActionIODelta expects wsagent/replace_file_windows.go:26:atomic_replace:1 + wsstate/replace_file_windows.go:35:atomic_replace:1 on Windows." — bearing: constrains
- dac444dd92 (2026-12-15, commit): "Compatibility tier: T0 transparent (reuses existing state: closing; no schema or playbook changes)." — bearing: supports
- 261215-fix-lead-compaction-restart-deadlock-and-budget (2026-12-15, Decisions): "All verification commands use host-neutral `ws/exec.shell` and `ws/exec.locked` without hardcoding machine-local `exec.lock_profiles` names." — bearing: supports
- 261213-feat-compaction-medium-lever-and-transcript-search (2026-12-14, commit): "PendingCompaction persisted at retirement with new Stage value 'retired' (enum addition, same JSON shape, no RotatedAfterSends), batched with the holder clear in one record write" — bearing: supports
- 261203-feat-session-retention-180d-bottlenecks-and-bin-gc (2026-12-03, commit): "Expiry retirement replaces immediate directory deletion so the existing closed_at/ended_at retention protocol can reap child history later." — bearing: constrains
- 261117-feat-ws-agent-tools-mailbox-routing (2026-11-18, commit): "Verified non-vacuous by temporarily disabling childAdmission and expireIfDue in agent_tools.go: the refused-wake and expiry tests failed" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{agent_delivery.go,agent_expiry_test.go,pooled_compaction_test.go,compact_failed_text_test.go,audit_checkpoint_retry_test.go}, internal/wsext/{launch.go,python_resolve_test.go}, internal/mcp/server_stdio_git_test.go |
| scope.surface | internal | unexported expireLater/expireChecked helper, unexported launchEnvOptions.pythonProbe test seam, and test-only files; zero exported API or wire changes |
| scope.new_public_symbol | no | none; all production helper changes are unexported |
| scope.new_type_contract | no | none; existing function signatures and test harness types preserved |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/{agent_expiry_test.go,pooled_compaction_test.go,compact_failed_text_test.go,audit_checkpoint_retry_test.go}, internal/wsext/python_resolve_test.go, internal/mcp/server_stdio_git_test.go |
| complexity.reuse_points | confirmed | wstestutil.Wait, conv.do, wsagent/summary_writer_io_test.go and mcp/dashboard_registration_test.go site normalization pattern, pythonresolve.Probe, and implTicketAmbiguousNudge |
| complexity.side_effect_risk | moderate | modifies wsagent expiry flag clearing across goroutines on Runner shutdown/missing-conv paths plus 6 test files across 3 packages |
| risk.correctness | moderate | expiring flag clearance must avoid deadlock on closed conv loops and preserve parked-child expireLater callers without an owner *conv |
| risk.fit | low | uses existing unexported seams, wstestutil.Wait, and file-op site normalization matching sibling tests; zero custom-bundle file edits |
| risk.test | moderate | fixes flaky expiry, file-IO line-shift, and macOS python probe tests while preserving race-safety, Windows vet parity, and TestTestwaitRatchet |
| risk.security_or_contract | low | T0 internal goroutine-flag cleanup and test hardening only; zero schema, credential, or boundary changes |

## Phases

### Phase 1: Fix Expiry Flag Race and Sweep 4 Non-Bundle Findings (S4-01, S4-08..S4-11)

1. **`wsagent` expiry flag race & deterministic test (`S4-01b`):**
   - Update `agents-plugin-tool/internal/wsagent/agent_delivery.go` so `expireIfDue` passes the owning `*conv` through owner-carrying `expireLater` / `expireChecked` helpers and clears `owner.expiring = false` on early exits: directly under `owner.mu` on the synchronous `r.closing` branch (already on the owner loop; `owner.do` would deadlock), and via `owner.do(...)` on the asynchronous `r.convKnown(id) == nil` branch. Owner-less callers (`expire(id)`, parked children) pass `nil` and clear nothing.
   - Update `TestChildWaitingExpiryRetriesAfterFailedClose` in `agents-plugin-tool/internal/wsagent/agent_expiry_test.go` to use `o.heartbeat = time.Hour`, explicit `c.do(c.heartbeat)` triggers, and `wstestutil.Wait`.
   - Add a focused regression test that itself reaches the nil-conv early exit (the rewritten test above no longer does): delete the child from `r.convs`, drive one explicit heartbeat, then `wstestutil.Wait` for `expiring == false`; also cover the `r.closing` branch clearing the flag without hanging the loop.
2. **`wsagent` file I/O line-shift resilience & compaction/retry test hardening (`S4-01a`, `S4-08`, `S4-10`, `S4-11`):**
   - Update `TestPooledSummaryActionIODelta` in `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go` to normalize `file_io_site:<pkg>/<file>:<line>:<op>` to `file_io_site:<pkg>/<file>:<op>` while asserting exact total, per-op, and per-site counts.
   - Update `agents-plugin-tool/internal/wsagent/compact_failed_text_test.go` to replace the four `eventually` calls with `wstestutil.Wait` and assert literal `"compaction failed without a reported reason"`.
   - Update `agents-plugin-tool/internal/wsagent/audit_checkpoint_retry_test.go` to assert original `SourceID`, matching envelope identity, and sequence on retry and return `ErrDuplicateSource` only for retained matching identity.
3. **`wsext` Python resolution isolation (`S4-01c`):**
   - Update `agents-plugin-tool/internal/wsext/python_resolve_test.go` (and `agents-plugin-tool/internal/wsext/launch.go` only if adding an unexported `pythonProbe` test field on `launchEnvOptions`) to clear `WS_MCP_HOLDER_PYTHON` and inject deterministic in-process probes that fail if host fallback paths are probed.
4. **`mcp` distinct staged-close collision test (`S4-09`):**
   - Add the distinct-stem collision test (`261214-feat-close-18913` + `261214-feat-close-95538` -> `dice-flock-putt`) in `agents-plugin-tool/internal/mcp/server_stdio_git_test.go` asserting `ambiguous` and nudge across JSON and text while keeping the existing same-stem fixture.
5. **Verification:**
   - Run `gofmt`, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -race -count=1 ./internal/wsagent/... ./internal/wsext/... ./internal/wstestutil/... ./internal/frontendcontract/...` (including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`), and targeted `go test -race -count=1 ./internal/mcp -run 'Test.*StagedClose|Test.*GitStatus|Test.*Close|TestActiveImplTicketClosing'` (plus race-stress `-count=10` on `TestChildWaitingExpiryRetriesAfterFailedClose`, `TestPooledSummaryActionIODelta`, and `TestResolvePythonSkipsOlderPathCandidate`).

### Result (c3e249f2cf) - 2026-12-15

Landed `80f23ab35b..c3e249f2cf`:
- `e14a68dd7e` S4-01b production hardening: `expireIfDue` calls `expireLaterFrom(c, id)` -> `expireCheckedFrom(owner, id, true)`. The synchronous `r.closing` abort clears `owner.expiring` directly under `owner.mu` (already on the owner loop, where `owner.do` would deadlock). The asynchronous `convKnown(id) == nil` abort clears it via `owner.do`. `expireLater(id)` / `expireChecked(id, checkAge)` / `expire(id)` keep their signatures as nil-owner wrappers, so `sweepParkedExpiry` and `expire` callers are unchanged.
- `b465c4ab69` `TestChildWaitingExpiryRetriesAfterFailedClose` now uses `o.heartbeat = time.Hour`, explicit `c.do(c.heartbeat)` triggers, and `wstestutil.Wait`. New `TestChildWaitingExpiryClearsFlagWhenConvMissing` (nil-conv branch) and `TestChildWaitingExpiryClearsFlagOnRunnerClosing` (`closing = true` under `r.mu` with the loop alive, then a follow-up `c.do` returns true). Both failed with the owner-clear blocks reverted, so they are non-vacuous.
- `a3189babcd` S4-01a: line-stripped `file_io_site` buckets in `TestPooledSummaryActionIODelta`, keeping exact total, per-op, per-site, and Windows `atomic_replace` extras. S4-08/S4-11: `compact_failed_text_test.go` uses `wstestutil.Wait` with synchronized predicates and the literal fallback string. S4-10: the `audit_checkpoint_retry_test.go` sink checks retry SourceID, envelope identity, and Seq against the first write, and returns `ErrDuplicateSource` only on a matching identity. New `TestAuditCheckpointUncertainSinkVerifiesRetryIdentityAndSeq`.
- `463fe7a6cd` S4-01c: unexported `launchEnvOptions.pythonProbe` seam routed through `resolvePython(..., probe)` (nil keeps the production default). The two wsext tests clear `WS_MCP_HOLDER_PYTHON` and inject `shimVersionProbe`, which decides by the shim's declared version and fails on any probe outside the test temp dirs.
- `c3e249f2cf` S4-09: `TestActiveImplTicketClosingAndEdgeCases/ambiguous_distinct_stems_closing_to_done` (`261214-feat-close-18913` + `261214-feat-close-95538` -> `dice-flock-putt`) asserts `ambiguous` and `implTicketAmbiguousNudge` in JSON and text. The same-stem fixture is unchanged.

Verification:
- `go vet ./...` and `GOOS=windows go vet ./...` pass.
- gofmt is clean on every touched file.
- `go test -race -count=1 ./internal/wsext/... ./internal/wstestutil/... ./internal/frontendcontract/...` passes, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- `go test -race -count=1 ./internal/mcp -run 'TestActiveImplTicketClosingAndEdgeCases|Test.*StagedClose|TestServeStdioGitStatusClosingContract'` passes.
- Race stress passes: `-count=10` on the three new/rewritten expiry tests, `TestPooledSummaryActionIODelta`, and `TestResolvePythonSkipsOlderPathCandidate`; `-count=5` on all touched wsagent tests.
- The unfiltered `go test -race ./internal/wsagent/...` failed in three runs on the loaded host, on a different test each time, none in a touched file:
  - Run 1: detail lost to output truncation.
  - Run 2: `TestStartConvBlocksNoOtherConversation` hit a `git rev-parse` deadline, then `TestCompanionCompactionNudgeSuppressed` hung 34m in `os.StartProcess` forking `git` from `wsstate.gitIdentityAt`.
  - Run 3: `TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff` hit an ephemeral pool startup deadline, and `TestWhiteboardOnlyNudgeStagesOnceAndCostsNoTurn` failed.
  - In isolation, all four pass with `-race -count=5` (or `-count=3`), and no goroutine dump showed the expiry code.
- Review (lite): `code-review-lite` and `code-review-performance:medium` both returned clean.

Decisions: kept the `expireLater` / `expireChecked` signatures as nil-owner wrappers (not caller rewrites), so parked-sweep and `expire(id)` callers need no change.
