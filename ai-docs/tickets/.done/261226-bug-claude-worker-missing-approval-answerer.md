---
title: "호스티드 Claude 워커 승인 응답기 누락(errNoApprovalAnswer) 수정"
related:
  261226-bug-claude-rejoin-live-auto-init-refusal: follow-up (rejoined native-auto workers now pass init and reach fold/deny, hitting this nil approval answerer)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ccba170cab09e83b
sage-review-completeness-reviewed: ccba170cab09e83b
promoted: 2026-12-26
completed: 2026-12-26
---

# Fix Missing Approval Answerer on Hosted Claude Workers

## Background

- `agents-plugin-tool/internal/wsagent/claude_process.go:41-43` sets `c.approval, c.mode = p, p` only when `p.lead` is true (the comment assumes worker launches use `dontAsk` with no in-stream permission prompts).
- Since `020c08e2b7` (2026-12-09, native-auto child approval folding), hosted Claude native-auto workers launch with `--permission-mode auto --permission-prompt-tool stdio` (`claude.go:499-502`), and since `adab021520` (`261226-bug-claude-rejoin-live-auto-init-refusal`), reattached held native-auto Claude workers also survive reload and enter `runner_events_approvals.go:74-83`.
- On any live `can_use_tool` prompt (classifier escalation, root/adapter unavailable denial, or post-root-answer fold settle), `runner_approval_fold.go:68-71` (`denyChildApproval`) and `runner_approval_fold.go:123-128` (fold settle) read `controlsFor(c.proc).approval`, get nil, call `approvalFailed(errNoApprovalAnswer)` (`runner_events_approvals.go:310-313`), and terminate the worker via `c.stopProcess("")`.
- Sibling harnesses (`acp_process.go:62`, `codex.go:286`) already expose `c.approval` for non-lead workers; Claude's lead-only gate is the outlier. Note: `0054270fcc` only split `c.mcp` out for workers; the lead-only `c.approval` gate dates to `0f387ac417`/`9112dd777a` and broke when `020c08e2b7` added native-auto worker folding.
- Replay path: `runner_events_approvals.go:16-25` (`addApproval`) routes replayed native-auto/auto/classifier worker prompts into `reattachPendingDeny`, which `runner_reattach.go:517` drains through `denyReattachedApprovals` (`runner_approval_fold.go:181-203`) into the same nil-answerer `denyChildApproval`, so a rejoin with a pending prompt also kills the worker.
- Existing tests masked the bug because `rootFoldProc` (`runner_approval_fold_test.go:27-47`, `rootFoldHarness:79-93`, `approval_fold_recovery_test.go:43-50`, `claude_child_native_auto_rejoin_test.go:273-275`) wraps `child.proc` with a mock `AnswerApproval` and builds the inner process as a lead claudeProcess.

## Constraints

- Manuals: `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`.
- Compatibility tier: T0 transparent (no MCP tool/arg, `/mcp` hello, persisted store, tracker event, or manifest change).
- Keep `c.mode` (`SetPermissionMode`) strictly lead-only; keep ephemeral and web-research-only Claude processes without `c.approval`.
- Do not enable `WorkerAutoApprove`, `CutoverSupport`, or `SilentRouterAllow` for Claude workers.
- Verification follows (7569)=a: targeted `go test` + targeted `-race` on touched wsagent tests only (no unfiltered mega-package `go test -race ./internal/wsagent`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Decisions

- (9000) Expose `c.approval = p` in `claudeProcess.processControls` for non-ephemeral, non-research Claude processes (same predicate as `supportsMCPRecovery()`, `claude_process.go:54-64`; parity with `acp_process.go:62` / `codex.go:286`); keep `c.mode` strictly gated on `p.lead`.
  - Rejected: a launch-time nativeAuto boolean on `claudeProcess` - reattached held native-auto workers construct `claudeProcess` via `claude.go:864` with `spec.ApprovalStrategy=Manual` (`runner_process.go:481-485`), so a launch-strategy field would still break rejoin.
- (9001) Audit of every `controlsFor(...).approval` reader (populate-facts 2026-12-26) found no unintended auto-approve or new unsafe user-answer path; keep ACP/Codex worker parity. Evidence per reader:
  - `backend.go:423-431` fallback: unreachable for `claudeProcess` (implements `processControlProvider`, `claude_process.go:37`).
  - `Backends[BackendClaude]` (`claude.go:65-67`): no `WorkerAutoApprove`, `ExecCutover` is `{Since: "2.1.330"}` only (no `RejectTools`/`AutoApprove`/`LaunchMode`/`SilentRouterAllow`), so `runner_events_approvals.go:116` worker auto-allow, `agy_bypass.go:293-298` (`workerAuto`/`cutoverAuto` false; `agyBypass()` is `rec.Lead && BackendAgy`, `agy_bypass.go:20-22`), `exec_cutover.go:491-506` (`cutoverRejects` false), and `router_silent.go:580-589` (`SilentRouterAllow == nil`) never answer for Claude workers.
  - `dontAsk` launches: Manual workers run `--permission-mode dontAsk` without `--permission-prompt-tool stdio` (`claude.go:497-502`, checked at `claude.go:775-781`), so they emit no `can_use_tool` and the answerer stays dormant.
  - `companion_permission.go:114`: companion sessions are leads (`mini_assistant.go:322` `CreateLead`, `runner_create_flow.go:205` `Lead: true`), so their answerer is unchanged.
  - `answerApproval:259` (user path via `runner_operations_control.go:43`): live non-replay (`quiet=false`, i.e. `ev.Replay=false`, `runner_events.go:44`) native-auto worker prompts fold before `c.approvals` (`runner_events_approvals.go:74-83`) and replayed ones go to `reattachPendingDeny` (`runner_events_approvals.go:16-25`), so neither reaches the page; any other worker prompt in `c.approvals` gets the same user-answer path ACP/Codex workers already have, with `cutoverRejects` still forcing deny (`runner_events_approvals.go:264-268`).
- (9002) Update `controls_test.go:21` "claude worker" expectation from [`"mcp"`, `"steer"`] to [`"approval"`, `"mcp"`, `"steer"`] while keeping "claude ephemeral", "claude research" at [`"steer"`] and "claude lead" unchanged.
- (9003) Add real non-lead claudeProcess regression tests (without `rootFoldProc` wrapper) verifying `denyChildApproval` and fold-settle emit real `control_response` lines on child stdin (including reattached native-auto path), while retaining `rootFoldProc` for isolated fold state-machine unit tests. The tests also assert a real worker deny `control_response` line, an `AnswerApproval` write failure stopping the worker via `approvalFailed` (fail-closed), and that a Manual (dontAsk, no stdio) worker exposes an answerer that is never called.
- (9007) During implementation, check whether an approval event with `ev.Replay=true` (`quiet`, `stream.go:394`) can reach `addApproval` after `replayDone` clears `c.replaying` (`runner_reattach.go:516`) on a native-auto worker; if it can, route it to `reattachPendingDeny`/`denyChildApproval` instead of appending to `c.approvals` and add a regression test; if it cannot, record the ordering evidence in the Result. Rationale: such a prompt would skip the `runner_events_approvals.go:74` fold and become user-answerable once the answerer exists.
- (9004) Compatibility tier T0 transparent - no cross-version schema, hello, store, tracker event, or manifest change (baseline `v0.56.2`).
- (9005) Verification uses targeted `go test` (and targeted `-race` only on touched wsagent fold/controls/rejoin tests) plus `go vet ./internal/wsagent` per (7569)=a.
- (9006) This fix narrows `0054270fcc`'s "Keep permission ... levers lead-only" rationale to `c.mode` only: worker `c.approval` is required by the owner-confirmed native-auto fold design (`261209-feat-werkschaft-native-auto-permission-mode` (3058)=a: child `can_use_tool` folds to root and is answered on the child) and was recorded as the out-of-scope follow-up in `261226-bug-claude-rejoin-live-auto-init-refusal` Result (744306b3f9).

## Prior Decisions

- 0054270fcc (2026-12-10, commit): "Keep permission, spawn and compaction levers lead-only and exclude ephemeral and web-research-only launches from MCP controls." — bearing: contradiction-candidate
- 261226-bug-claude-rejoin-live-auto-init-refusal (2026-12-26, Result 744306b3f9): "Follow-up (out of scope): claudeProcess.processControls (claude_process.go:41-43) gives hosted workers no approval answerer. As a result, denyChildApproval and fold settle ..." — bearing: supports
- 39c80c1c9a (2026-12-26, commit): "D4 wraps c.proc in rootFoldProc because claudeProcess.processControls exposes approval only for leads (claude_process.go:41-43): real Claude worker processes have no approval answerer" — bearing: supports
- 261209-feat-werkschaft-native-auto-permission-mode (2026-12-09, Decisions): "Separate authority ceiling from approval strategy and expose 1st-class Auto mode ((3058)=a, owner 2026-12-09)" — bearing: supports
- 9112dd777a (2026-11-28, commit): "Extended StartSpec with Ephemeral ... plus optional conversationResetter wired through processControls/controlsFor" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | claude_process.go, controls_test.go, runner_approval_fold_test.go, claude_child_native_auto_rejoin_test.go under agents-plugin-tool/internal/wsagent |
| scope.surface | internal | claudeProcess.processControls claude_process.go:37-51; no exported symbol touched |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | processControls struct unchanged backend.go; only field population changes |
| scope.test_surface | existing | controls_test.go:21 TestProcessControlsMatchTheLaunchedProcess; runner_approval_fold_test.go; claude_child_native_auto_rejoin_test.go |
| complexity.reuse_points | confirmed | claudeProcess.AnswerApproval claude_process.go:205-207 and claudeApprovalResponse claude_process.go:210-222 already exist; supportsMCPRecovery predicate claude_process.go:54-64 |
| complexity.side_effect_risk | moderate | widens c.approval to every approval reader for Claude workers; audit (9001) shows each gated by backend hooks absent for Claude |
| risk.correctness | low | one-line control exposure mirroring acp_process.go:62 and codex.go:286 |
| risk.fit | low | matches sibling harness parity and existing supportsMCPRecovery predicate |
| risk.test | moderate | existing fold tests masked the bug via rootFoldProc; new tests must drive real claudeProcess stdin including reattach-pending deny path |
| risk.security_or_contract | moderate | permission answer surface on workers; no auto-approve hook for BackendClaude claude.go:65-67 and c.mode stays lead-only |

## Phases

### Phase 1: Expose approval answerer on non-ephemeral non-research Claude workers and add unmasked regression tests

- Touch `agents-plugin-tool/internal/wsagent/claude_process.go` (processControls + update stale dontAsk comment), `agents-plugin-tool/internal/wsagent/controls_test.go`, and real-process fold/rejoin regression tests in `runner_approval_fold_test.go` / `claude_child_native_auto_rejoin_test.go` (without `rootFoldProc` masking).
- Resolve (9007) (quiet-after-replay native-auto prompt routing) before landing.
- Confirm `Backends[BackendClaude]` has no `WorkerAutoApprove`/`CutoverSupport`/`SilentRouterAllow` hooks and document how `answerApproval:259` behaves for folded vs non-folded worker prompts.
- Verification: targeted `go test -race -run '^<touched-tests>' ./internal/wsagent` && `go vet ./internal/wsagent`.

### Result (2fc07dd055) - 2026-12-26

- Landed (63db33044e, 2fc07dd055):
  - `claudeProcess.processControls` sets `c.approval` for non-ephemeral, non-WebResearchOnly processes (the `supportsMCPRecovery` predicate). `c.mode` stays lead-only. The stale dontAsk comment is replaced.
  - `addApproval` denies a `quiet && !replaying` native-auto/auto/classifier worker prompt on the worker's input ("Approval denied automatically after daemon restart."), so it is never published.
  - The `catalog.go` ItemApproval Source text now matches. This is text only; grades are unchanged (T0).
- (9007) resolution: yes, it can happen. `holderChild.event` calls `h.seen(ev.Seq)` (`holder.go:579`) before `feed` takes `feedMu` (`holder.go:592`). `replayUntil` → `checkReplayed` runs on the Status goroutine (`runner_reattach.go:404-411`). So `ReplayDone` can overtake the record at seq == target ≤ skipTo. Per (9007), the fix routes such a prompt to `denyChildApproval` at the consumer. The holder ordering, which every backend shares, is left unchanged.
- Builtin `Backends[BackendClaude]` was confirmed to have no `WorkerAutoApprove`, no ExecCutover `AutoApprove`/`SilentRouterAllow`/`RejectTools`/`LaunchMode`, and no agy bypass. `TestClaudeRegistrationDeclaresNoWorkerAutoAnswer` now pins this.
- `answerApproval:259` behaviour:
  - Folded worker prompts (live native-auto) and parked or late-replayed ones never reach `c.approvals`, so the page never shows them.
  - Manual dontAsk workers map no `control_request` (`claude_events.go:46-48`).
  - Any other worker prompt in `c.approvals` gets the same user-answer path ACP and Codex workers already have.
- Tests:
  - Real-process tests assert `control_response` lines on fake-holder stdin, with no `rootFoldProc` wrapper (`rootFoldProc` stays for the fold state-machine unit tests):
    - fold-settle allow, root-unavailable deny, and write failure that stops the worker (`TestRootEscalationRunnerRealWorkerAnswersOnChildInput`)
    - live deny, then reattached replay deny, then a live turn (`TestClaudeChildNativeAutoRealWorkerDeniesOnItsInput`)
    - pending-at-reload deny (`TestClaudeChildNativeAutoPendingAtReloadDenied`)
    - late replayed prompt after `ReplayDone` (`TestClaudeChildNativeAutoLateReplayedApprovalDenied`)
    - deny write failure stops the worker (`TestClaudeChildNativeAutoRealWorkerDenyWriteFailureStops`)
    - Manual worker under the production registration with stray prompts (`TestClaudeManualWorkerAnswererStaysUnused`)
  - Unmasked: `TestApprovalStrategyHeldBindingIneligibleDeniesApprovals`.
  - Updated: the `controls_test.go` claude worker row is now `[approval mcp steer]`.
- Verification:
  - `go vet ./internal/wsagent` OK.
  - Targeted `go test -run '^(TestProcessControls.*|TestClaudeRegistrationDeclaresNoWorkerAutoAnswer|TestClaudeEphemeralMCPUnsupported|TestRootEscalation.*|TestClaudeChildNativeAuto.*|TestApprovalStrategy.*|TestClaudeManualWorkerAnswererStaysUnused|Test.*Catalog.*|Test.*Shipped.*|TestFileEditor.*)$'` OK.
  - Targeted `-race` on the touched fold, controls and rejoin tests OK.
  - Red checks: the 7 tests from round 1 fail with the pre-fix `claude_process.go`, and the late-replay test fails without the `addApproval` guard.
- Review: full, `d5caa3e3b2..2fc07dd055`.
  - Round 1: correctness, fit, test and performance at large. Fixed the test Important plus the correctness and fit Minors.
  - Round 2: correctness and test, both clean. One test Minor was declined: the pending-at-reload prompt is written after the runner closed, so seq > skipTo = rec.HolderSeq (`holder.go:259`). It arrives as `Replay=false`, so the live-fold deny is a real outcome if `ReplayDone` overtakes it.
- Follow-up: `holderChild.event` could advance `h.last` only after `feed`, so `ReplayDone` never overtakes a replayed record for any backend. Fixed here at the approval consumer only.
