---
title: 세션 모드 패널 화이트보드 사이드카 토글 시 LLM 우선 압축 전환(기계 압축 폴백 전용)
related:
  261214-feat-trim-compaction-mechanical-context: preserved recovery/handoff mechanical checkpoints (deferred Part 2 review)
  261216-feat-whiteboard-sidecar-agent: introduced per-session whiteboard sidecar toggle and executor handoff
design-review: pending
completeness-review: pending
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0b3f763147752af5
sage-review-completeness-reviewed: 0b3f763147752af5
promoted: 2026-12-30
completed: 2026-12-30
---

# Switch Session Mode Panel Whiteboard Sidecar Toggle to LLM-First Compaction (Mechanical Fallback Only)

## Background

On 2026-12-30 (07:54 KST), the Owner observed that toggling the whiteboard sidecar ON/OFF in the Session Mode panel triggered mechanical compaction instead of LLM compaction, and directed that all compaction-triggering controls in the Session Mode panel must immediately run LLM compaction first (with mechanical compaction strictly as fallback), while deferring all remaining non-panel mechanical-priority paths for separate Owner review.

An exhaustive read-only audit on `develop` (`e63e6e360d`) confirmed:

1. Across every control in the shared Session Mode panel (`agents-plugin-tool/frontend/src/lib/session-controls-panel.ts`) **only** the whiteboard sidecar ON/OFF toggle (`POST /agents/<id>/settings` -> `Runner.SetWhiteboardSidecar` -> `switchHarnessTarget` with `target.boardMode = &enabled`) bypasses pooled LLM summarization. Workflow mode toggles/resets (`wsflow`/`vanilla`/reset) already use the normal pooled path when new context requires a summary; the separate harness switch command (`/agents/<id>/harness`) also enters that shared path, and all other controls in the panel (whiteboard-only, pre-router, posture, permission grants, hiring, stop) do not trigger compaction.
2. The exact bypass is in `agents-plugin-tool/internal/wsagent/compaction_rotate.go` (`rotateExternalSession`, line 136):
   `if req.target == nil || (req.target.boardMode == nil && req.target.sidecar == nil) {`
   Because `target.boardMode != nil` skips `startPooledRotation`, a whiteboard sidecar toggle with new post-cut activity commits the synchronously prepared mechanical `rotationFallback` without ever attempting pooled LLM inference.
3. Historical `git log` confirmed this was a deliberate Dec 17 local-checkpoint shortcut (`69335af0d78b` for `boardMode`, later extended in `219d5c75d447` to executor route handoffs `target.sidecar != nil`, and split verbatim in `0017765561b8`).
4. The server sets only a 10s ReadHeaderTimeout, with no WriteTimeout/ReadTimeout. Panel settings fetch uses an owner lifetime AbortSignal without a timer; the separate harness POST has no signal or timer. This is not a 10–60s latency guarantee: pooled attempts allow 30s response start plus 600s inference, with up to eight fold passes. SetWhiteboardSidecar holds its reservation through off-actor awaitRotation. On this target-bearing path the old holder remains live during inference; CompactStart is emitted at rotation commit, not while summarizing.

## Decisions

- **Compatibility Tier: T0.** Transparent runtime summary-selection change only; HTTP `/agents/<id>/settings` API, `whiteboard_sidecar` payload, audit cut schema, and persisted session/store shapes remain unchanged.
- **Allow `target.boardMode != nil` into pooled LLM compaction (Owner directive 2026-12-30 07:54 KST):** Update `agents-plugin-tool/internal/wsagent/compaction_rotate.go` (`rotateExternalSession`, line 136) from `if req.target == nil || (req.target.boardMode == nil && req.target.sidecar == nil)` to `if req.target == nil || req.target.sidecar == nil`, updating the adjacent comment to explain only the retained executor route exception. This supersedes 69335af0d78b: the Owner now requires LLM-first summary selection for panel toggles instead of the former local-checkpoint shortcut. For a new context delta, pooled LLM summarization runs first; deterministic `rotationFallback` executes strictly as fallback when the pool is unavailable, refused by policy, or the summary fold fails/rejects/exhausts.
- **Preserve `target.sidecar != nil` exclusion for deferred Part 2:** Keep executor route/tier/harness handoffs (`board_sidecar_route.go`, `target.sidecar != nil`) excluded from `startPooledRotation` in this ticket. Executor admission precedes the async response and the inline timer; waiting for inference would consume time before the normal 60s inline wait begins, and `agents-plugin-tool/internal/mcp/whiteboard_execute_recovery_test.go` (`TestWhiteboardExecuteRecoveryRotation`) explicitly asserts zero additional pool calls during executor route admission. Non-panel mechanical paths (executor handoff, native/ACP recovery, Companion handoff) are tracked separately on whiteboard topic `llm-compaction-fallback-audit-261230` (`(10511)`).
- **Rejected: Removing both `boardMode` and `sidecar` exclusions together.** Rejected because the Owner explicitly restricted immediate work to Session Mode panel triggers and asked to review remaining mechanical-priority paths separately, and removing `target.sidecar` would conflict with `TestWhiteboardExecuteRecoveryRotation` and the admission-before-timer executor contract.
- **Rejected: Frontend changes or a client-sent LLM/mechanical flag.** Rejected because the frontend already sends no summary-mode flag, already marks busy state without a short fetch timeout, while the separate harness POST also has no short timer.
- **Preserve no-op and no-context behavior:** Identical `whiteboard_sidecar` settings and never-launched/no-context sessions (`board_sidecar_settings.go`) continue adopting the setting without compaction.
- **(10521) Preserve shared zero-delta reuse:** After a completed checkpoint with no new activity, reuse its summary without another pool call, as startPooledRotation already does. Rejected: forcing an inference for unchanged context; it would alter shared compaction semantics beyond removing the boardMode bypass.
- **(10522) Preserve shared target-rotation cancellation:** Interrupt, holder/turn supersession, and actual runner quit/loop termination abort an in-flight toggle without committing a mechanical checkpoint or the new sidecar flag. Rejected: treating cancellation as summarizer failure and committing fallback; the existing target rotation abort contract applies.

## Constraints

- **Bounded 2-file code/test scope:** Restrict changes to `agents-plugin-tool/internal/wsagent/compaction_rotate.go` and `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go` unless verification reveals an existing test that requires adjustment. Do not modify frontend files, `wsflow` resources, HTTP routes, or executor `target.sidecar` handling.
- **Concurrency and reservation invariants:**
  - The executor reservation acquired in `SetWhiteboardSidecar` must remain held across off-actor `awaitRotation` for the full duration of the pooled LLM summary and rotation commit/rollback, preventing concurrent duplicate toggles or conflicting executor transitions while inference is in flight.
  - Rollback on launch/commit failure must restore prior sidecar state and release the reservation cleanly.
  - Actual runner quit/loop termination or explicit summary abort must unblock `awaitRotation`, leave the prior flag authoritative, and release the deferred reservation with zero leak. BeginShutdown alone sets stopping and does not itself cancel this summary.
- **Common-code harness guard:** Must pass `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`.
- **Preserve executor-handoff and sidecar-compaction contracts:** Existing tests `TestWhiteboardExecuteRecoveryRotation` (`internal/mcp`) and `TestBoardSidecarLeadRotation` (`internal/wsagent`) must continue passing without relaxing their assertions.
- **Unified test wait rules:** Any new Go tests must obey `ai-docs/manuals/testing.md` (use `wstestutil.Wait*` / causal barriers; no raw `time.Sleep` or unanchored `-run` patterns).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/internal/wsagent/compaction_rotate.go`, `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/wsagent/compaction_rotate.go`, `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/internal/wsagent/compaction_rotate.go`, `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/internal/wsagent/compaction_rotate.go`, `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`)

## Grounding Evidence

Verified on `1162a14dd8` on 2026-12-30; `e63e6e360d` is an ancestor. These are static source observations, not passing test results.

- Panel controls and hold confirmation: `agents-plugin-tool/frontend/src/lib/session-controls-panel.ts#L298-L308`, `#L416-L430`; settings fetch and lifetime signal: `agents-plugin-tool/frontend/src/lib/session-controls-live.ts#L133-L145`, `#L668-L690`. Harness switching is outside this panel: `agents-plugin-tool/frontend/src/lib/command-modal-adapters.ts#L804-L816`, `#L885`.
- HTTP settings caller: `agents-plugin-tool/internal/wsagent/http.go#L758`; board-mode target, reservation and lazy adoption: `agents-plugin-tool/internal/wsagent/board_sidecar_settings.go#L25-L75`; off-actor wait: `agents-plugin-tool/internal/wsagent/runner_operations_control.go#L662-L688`, `agents-plugin-tool/internal/wsagent/pooled_compaction.go#L270-L292`.
- Delta selection and existing bypass: `agents-plugin-tool/internal/wsagent/compaction_rotate.go#L54-L56`, `#L103-L141`; pool admission and fallback/abort: `agents-plugin-tool/internal/wsagent/pooled_compaction.go#L492-L501`, `#L635-L705`. Board-mode rotations do not retire first: `agents-plugin-tool/internal/wsagent/compaction.go#L711-L714`. BeginShutdown alone does not cancel summaries; quit/loop termination does: `agents-plugin-tool/internal/wsagent/runner_conversation.go#L19-L27`, `#L62`, `agents-plugin-tool/internal/wsagent/pooled_compaction.go#L561-L569`.
- Reuse test fixtures: `agents-plugin-tool/internal/wsagent/pooled_summary_fixture_test.go#L22-L99` controlledSummaryPool with called/release/canceled channels, `#L101-L163` setPooledSummaryMode/noFoldBackoff/pooledTestRunnerWith/awaitSummaryRequest; `agents-plugin-tool/internal/wsagent/harness_switch_test.go#L120-L275` switch environment/createLead/sendAndSettle/diskRecord. Existing settings tests have no summary-pool wiring.
- Executor admission reservation: `agents-plugin-tool/internal/mcp/whiteboard_execute.go#L77-L107`; unchanged executor pool-call assertions: `agents-plugin-tool/internal/mcp/whiteboard_execute_recovery_test.go#L583-L635`; existing lead rotation test: `agents-plugin-tool/internal/wsagent/board_sidecar_recovery_test.go#L249-L289`.
- Server timeout fields: `agents-plugin-tool/internal/wsdashboard/startup_http.go#L423-L429`. Summary budgets: `agents-plugin-tool/internal/wsagent/pooled_compaction.go#L21-L22`, `agents-plugin-tool/internal/wsagent/compaction_fold.go#L19`. The HTTP request has no cancellation context passed into SetWhiteboardSidecar.
- Concurrent whiteboard-only changes are admitted by `agents-plugin-tool/internal/wsagent/runner_operations_control.go#L487-L506` and `agents-plugin-tool/internal/wsagent/whiteboard_only.go#L118-L141`; the initial enable prerequisite is checked at `agents-plugin-tool/internal/wsagent/board_sidecar_settings.go#L52-L54`. No repeated prerequisite check occurs at pooled completion.
- Relations: `261214-feat-trim-compaction-mechanical-context` and `261216-feat-whiteboard-sidecar-agent` resolve to `.done/`; both are contextual, with no unlanded prerequisite. Inventory queried in pages of 100 and 29; overlapping backlog concerns cover badge/recovery and audit-window memory, not the boardMode summary-selection change.

## Prior Decisions

- 0017765561b8 (2026-12-24, commit): "Preserved declarations, comments, signatures, JSON tags, and wire/store behavior by slicing the original source ranges programmatically." — bearing: supports
- cff817a04dff (2026-12-27, commit): "Record.PendingRestoreID names one compaction handoff." — bearing: constrains
- 261216-feat-whiteboard-sidecar-agent (2026-12-17, commit 25abbcde2ad9): "Compare the same lead before activation and after disabling it so generated session keys and temporary paths cannot mask regressions or invalidate fixed snapshots." — bearing: constrains
- 5b62a0e1075c (2026-12-18, commit): "Ticket verification boundary for 3b6e078cab: backend tests only in assigned wsagent test files plus the owned MCP detached-toggle fixture; no production edits." — bearing: supports
- 69335af0d78b (2026-12-17, commit): "A local checkpoint keeps the transition on the lead loop without external inference." — bearing: constrains
- 219d5c75d447 (2026-12-17, commit): "Executor admission precedes the async response and the inline timer." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction_rotate.go and board_sidecar_settings_test.go |
| scope.surface | internal | Existing rotateExternalSession branch; HTTP settings payload and SetWhiteboardSidecar signature unchanged |
| scope.new_public_symbol | no | Phase 1 changes an existing guard and existing test file; no exported API addition |
| scope.new_type_contract | no | Existing harnessTarget.boardMode and compactRequest reused; no wire/store/type shape change |
| scope.test_surface | existing | board_sidecar_settings_test.go; existing pooled fixture and executor recovery assertions |
| complexity.reuse_points | confirmed | startPooledRotation; controlledSummaryPool; newSwitchTestEnv; finishExternalSessionRotation |
| complexity.side_effect_risk | high | Reservation now spans an off-actor inference window; rollback, quit and concurrent settings can interleave |
| risk.correctness | high | Shared completion must preserve commit/rollback, prior state, and reservation release on asynchronous outcomes |
| risk.fit | moderate | Same-module existing pool path; target.sidecar exception and no-frontend scope constrain the fix |
| risk.test | high | Channel-controlled ON/OFF, zero-delta, fallback, duplicate admission, failure and cancellation tests needed |
| risk.security_or_contract | moderate | Existing board authority and persisted flag must remain aligned; T0 with no API/store shape change |

## Phases

### Phase 1: Enable pooled LLM-first compaction for whiteboard sidecar ON/OFF toggles with concurrency and fallback tests

1. **Remove `boardMode` exclusion from `rotateExternalSession`:**
   - In `agents-plugin-tool/internal/wsagent/compaction_rotate.go` (around lines 133–141), change the pooled-rotation guard to `if req.target == nil || req.target.sidecar == nil` so `target.boardMode != nil` (`triggerPath = whiteboard_sidecar`) enters `startPooledRotation`, preserving its zero-delta reuse and cancellation rules, and falls back to the prepared mechanical `rotationFallback` only when pooled summarization is unavailable, policy-refused, or fails/exhausts.
   - Update the comment immediately above line 136 so it documents only the retained `target.sidecar` executor-route exception.
2. **Add pool-spy, fallback, and concurrency regression tests in `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`:**
   - Verify both enabling (ON) and disabling (OFF) `whiteboard_sidecar` on a session with new activity since the last checkpoint invoke the summary pool and commit the LLM-authored prose instead of the mechanical fallback summary.
   - Verify a second toggle with no new post-cut activity reuses the prior summary with zero additional pool calls; add new activity before the OFF success case.
   - Verify that when the summary pool fails/errors or is unavailable, the toggle cleanly falls back to the deterministic mechanical checkpoint and completes the transition.
   - Verify that while pooled LLM summarization is paused/in-flight (using a causal barrier/channel in the pool spy, never raw sleep):
     - the executor reservation remains held and a concurrent/duplicate `SetWhiteboardSidecar` or busy admission attempt is rejected;
     - rollback on launch/commit failure restores the prior state and releases the reservation;
     - explicit cancellation and actual runner quit/close abort the in-flight summary, leave the old flag committed, and release the reservation without hanging; do not use BeginShutdown alone as the cancellation trigger.
3. **Verification:**
   - Run from `agents-plugin-tool/`: `env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wsagent -run '^(TestBoardSidecar.*|TestPooledSummary.*)$'`. This covers the settings/reservation cases, TestBoardSidecarLeadRotation, pooled summary tests across files, and TestPooledSummaryHarnessSwitchDestinationAndSourceCeiling. Keep heavy checks on exec.locked; do not run an unfiltered wsagent race suite.
   - Run `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`.
   - Run `go test ./internal/mcp -run '^(TestWhiteboardExecuteRecoveryRotation|TestWhiteboardSidecarCompaction.*)$'` to verify executor route handoff still skips the pool and sidecar compaction contracts remain intact.

### Result (a5132563ae) - 2026-12-30

- `9dc7afef9c` admits both panel toggle directions to pooled summarization when there is new activity. Executor route changes retain their local checkpoint so admission adds no inference. This T0 change leaves the settings API, audit metadata and persisted record format unchanged.
- `a5132563ae` checks authored prose in the committed audit cut and persisted checkpoint, prior-cut reuse without another call, no-op and initial settings, and mechanical fallback for unavailable or failed inference. A paused pool and an actor barrier exercise the reservation, duplicate rejection, launch and audit rollback, and cancellation by interrupt, runner close or turn supersession. Cancellation leaves the old flag and commits no checkpoint.
- The targeted short race run for `TestBoardSidecar.*` and `TestPooledSummary.*` passed 127 top-level tests (307 including subtests). Five two-CPU race runs of `TestBoardSidecarPooled.*` passed 75 cases including subtests. Both race checks had zero skips and zero warnings. A temporary Go overlay of the original guard from `86ce7126df` made both authored-checkpoint directions fail as expected.
- `TestCommonCodeHasNoHarnessNameBranch`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestWhiteboardExecuteRecoveryRotation`, `TestWhiteboardSidecarCompaction.*`, `TestWhiteboardSidecarLeadPrompts` and `TestWhiteboardSidecarDetachedToggle` passed. No baseline changes or new raw waits.
- Four independent read-only reviewers at large tier recorded clean correctness, fit, test and performance receipts for `86ce7126df..a5132563ae`. No findings remained. The per-session reservation and old holder stay live while the toggle awaits inference. The whiteboard-only prerequisite still applies at admission.
