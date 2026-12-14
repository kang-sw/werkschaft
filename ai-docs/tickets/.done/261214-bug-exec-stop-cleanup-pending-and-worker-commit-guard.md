---
title: "exec.stop 정리 대기 정상 상태 반환 및 워커 하위 에이전트 보고 커밋 실존 검증 가드 추가"
related:
  261214-feat-mcp-schema-diet-foundation-and-cap-fixes: generated-artifact merge overlap (tools_generated.go, golden/return-shape baselines); not a landing prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7ffa99d4b9232058
sage-review-completeness-reviewed: 7ffa99d4b9232058
completed: 2026-12-14
---

# Surface exec.stop cleanup_pending as non-error stopping status and add worker child-commit verification guard

## Background

Live dogfooding during a review-sweep fix worker run surfaced two recurring contract and guard warts:

1. **`exec.stop` returns MCP `isError: true` on expected Windows `cleanup_pending` drain:** `exec.stop` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:72-88`, `case "exec.stop"` at `:81-88`) calls `execjob.Hosted.Stop` (`agents-plugin-tool/internal/execjob/hosted_ops.go:203-212`, via `stop`/`stopHolderOf` at `:35-200`) → `wsholdergo.Service.terminate` (`agents-plugin-tool/internal/wsholdergo/child.go:665-703`, via `stopChild` at `:635-664`). On Windows, `SignalTree("TERM")` is unsupported (`platformSignal` in `agents-plugin-tool/internal/wsholdergo/process_windows.go:211-216`) and falls through (`child.go:681-692`) to `TerminateJobObject` KILL (`process_windows.go:217-227`) with a 2 s post-KILL drain budget (`child.go:699-701`, awaiting `launch` cleanup in `child.go:337-391` and `waitJobEmpty` in `agents-plugin-tool/internal/wsholdergo/process.go:100-123`). Slow process trees or AV inspection exceeding 2 s return `cleanup_pending: owned child has not completed cleanup (cleanup in flight; retry exec.stop or exec.tail — the job ends stopped once the process tree drains)` (`child.go:699-701`). By design, `finishStopAttempt` retains stop authority and transitions the job to `HostedStopped`/`wslock.OutcomeCancelled` once exit arrives (`hosted_ops.go:114-133`; locked by `agents-plugin-tool/internal/execjob/hosted_cleanup_pending_test.go:13-100` and `agents-plugin-tool/internal/wsholdergo/stop_cleanup_pending_test.go:20-66`). Because `server_exec_hosted.go:81-88` surfaces this error via `toolTextResponse(id, "", err)` (`isError: true` via `agents-plugin-tool/internal/mcp/server_util.go:109-129`), callers misread an expected in-flight stop as a failure.
2. **Worker playbooks lack a commit-existence verification guard for delegated child reports:** Worker parents (`ParentConversation`, `agents-plugin-tool/internal/wsagent/agent_tools.go:95-109`) receive child turn-end reports via `deliverLater`/`deliver` (`agents-plugin-tool/internal/wsagent/children.go:436-501`) → `takeReportsWithMail` (`agents-plugin-tool/internal/wsagent/runner_mail_debounce.go:203-235`) → `takeReport`/`takeSteerLive` (`children.go:636-692`) verbatim with no validation of model completion claims (`agents-plugin-tool/internal/wsagent/runner_events.go:743-784`, settlement at `:764-771`; `agents-plugin-tool/internal/wsagent/spawn.go:291-295`). Neither `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md:45-75` nor `agents-plugin-wsflow/rsrc/ticket-worker/ticket-worker.md:27-39` currently instructs workers to verify child-reported commit SHAs or diffs against git state; when a lightweight delegate implementer leaf hallucinates a premature `end_turn` citing a non-existent commit SHA, an elevated worker trusting the report without checking worktree git state risks overlapping edits or acting on phantom commits.

## Decisions

- **(3871)=a** *(owner confirmed 2026-12-14)*: Implement both lightweight improvements together:
  1. Surface `exec.stop`'s `cleanup_pending` at the MCP layer as a non-error `"stopping"` / cleanup-in-progress status (preserving retained stop authority and clear follow-up guidance, and updating the `exec.stop` tool description and tests accordingly) instead of returning `isError: true`.
  2. Add a concise, host-neutral completion-verification guard to the shipped worker playbook(s) instructing workers to verify reported commit SHAs / expected diffs against actual worktree git state before accepting a delegated child implementer's claimed completion or proceeding with dependent steps.
- **Rejected:**
  - Fixing only `exec.stop` while skipping the worker playbook guard (`(3871)` option b).
  - Closing without changes (`(3871)` option c).
- **(3930) [technical, auto-confirmed at promotion; from design review]** Guard placement and wording: add the guard only to `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md`, in Implement step 3, where committing delegate leaves report back and the parent dispositions them. Phrase it as one scoped rule with a cheap default: after a leaf reports done, confirm the cited commit exists on the branch and touches the assigned paths before dispatching the next leaf or writing the Result. On mismatch, re-message the same leaf with the discrepancy, and spawn a fresh leaf if the mismatch persists.
  - Rejected: adding it to `ticket-worker.md`, whose children (explore, prose-writer) never commit, so the rule fails the Scoped and Failure-cited tests of `skill-authoring.md`. Also rejected: broadcasting it to other parents that spawn committing leaves (lead-mockup, ops-runner, ship-handler, delegate-section) without an observed failure there.
- **Compatibility Tier:** **T0 transparent** (cross-version MCP response surface `exec.stop`: inspect exact `server_exec_hosted.go:81-88` response contract, `exec.stop` tool declaration in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:148-166` compiled to `agents-plugin-tool/internal/mcp/tools_generated.go:264-266, 1105`, and any callers during promotion/implementation; converting `cleanup_pending` from `isError: true` text error to a non-error stopping response keeps old callers working safely with zero required request-argument changes; worker playbook text edit is purely additive guidance).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- Preserve holder/execjob stop-authority retention invariants (`finishStopAttempt` keeping stop authority through `cleanup_pending` until exit lands as `HostedStopped`/`Cancelled`; keep `wsholdergo` internal `cleanup_pending` contract and `hosted_cleanup_pending_test.go` / `stop_cleanup_pending_test.go` guarantees intact while updating MCP-layer mapping and tests).
- Shipped playbook wording MUST be strictly downstream-first and host-neutral (per `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/skill-authoring.md`: concise, never naming specific models, this repository, or internal incident IDs; mirror across wsflow packaging if required by `ai-docs/manuals/wsflow-mirroring.md`).
- Verify Go tests on `w5090` (`go test -race ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` plus playbook/wsflow mirroring contract tests).
- The new `exec.stop` stopping/success text is a shipped tool string (`shipped-surface-boundary.md`), so keep it downstream-neutral.
- Generated-artifact overlap: `ready/` `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` also regenerates `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`. Resolve conflicts by re-running `go generate ./internal/mcp`, never by hand-merging.

## Prior Decisions

- `5c08b09853` (2026-12-13, commit): "Keep production stop timers and RPC contracts unchanged. Wait only for cleanup_pending survivors through the synchronized existing exit-event sink with CI-scaled, deadline-clamped WaitFor..." — bearing: constrains
- `e73c0b5872` (2026-12-12, commit): "Routine leaves compile/typecheck and run focused or short tests; broad non-short package race checks require a recorded reason." — bearing: constrains
- `218c0d741d` (2026-12-10, commit): "Only suppress inner failures when the surviving parent is complete or contains their diagnostic; preserve existing complete-parent deduplication." — bearing: supports
- `65751dee0c` (2026-11-22, commit): "Ownership (Decision 13): ServerOptions.Conversation (from the token route's ProxyHello.Conversation) is the only owner; session_key only resolves the root/cwd grant." — bearing: constrains
- `e1622883fc` (2026-12-03, commit): "Curate all 156 pre-existing MCP tools (151 baseline + 5 ext.chat.* tools from 2820c321) under internal/mcp/toolsot/*.d.ts with explicit @tier..." — bearing: constrains
- `261122-feat-ws-exec-job-hud` (2026-11-22, Decisions): "Stopped-by-user marker. An in-memory user-stop intent field on the hosted job (alongside stopping, hosted_types.go / hosted.go:88). The user stop passes the intent into stop()..." — bearing: constrains
- `261202-feat-ws-holder-pipe-consumers-go-core-cutover` (2026-12-02, Decisions): "The adapter's StopAllFenced therefore does the following: 1. Sets its own Core launch fence together with the legacy manager's fence, so a Core LaunchWith returns the same stopping error." — bearing: constrains
- `04593eed5f` (2026-12-14, commit): "Bug A: execjob/hosted.go & hosted_ops.go invoke deliver/noticeStopped before runningChanged, and wsagent tracks in-memory pending <ws:exec> notices (heldExec) plus restart startup wake..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/mcp/server_exec_hosted.go`, `toolsot/02_execution.d.ts`, `tools_generated.go`, `server_exec_hosted_test.go`, `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md` (guard per (3930)), regenerated manifest/embedded assets |
| scope.surface | public-interface | MCP tool `exec.stop` (`server_exec_hosted.go#L81-L88`, `toolsot/02_execution.d.ts#L148-L166`) and shipped worker playbooks (`agents-plugin-wsflow/rsrc/`) |
| scope.new_public_symbol | no | updates existing `exec.stop` MCP handler, schema description, and existing worker playbooks |
| scope.new_type_contract | no | preserves `execjob.Hosted.Stop`, `wsholdergo` `cleanup_pending` error, and `exec.stop` request arguments (`T0`) |
| scope.test_surface | existing | `agents-plugin-tool/internal/mcp/server_exec_hosted_test.go`, `tool_catalog_test.go`, `execjob/hosted_cleanup_pending_test.go`, `wsholdergo/stop_cleanup_pending_test.go`, `internal/wsrsrc/`, `agents-plugin-wsflow/tests/` |
| complexity.reuse_points | confirmed | `execjob.Hosted.Stop` (`hosted_ops.go#L203-L212`), `formatHostedView` (`server_exec_hosted.go#L575-L615`), `wsholdergo.Error`, `ws-toolgen`, `generate-package-assets.py` |
| complexity.side_effect_risk | moderate | changes MCP `exec.stop` `isError`/status output, `tools_generated.go`/golden metadata, and shipped `wsflow` playbook text |
| risk.correctness | moderate | must preserve `finishStopAttempt` stop-authority retention and keep genuine or joined stop errors returning `isError: true` |
| risk.fit | moderate | `exec.stop` wording and worker guard must match `ws-mcp.md`, `shipped-surface-boundary.md`, and `skill-authoring.md` |
| risk.test | moderate | requires deterministic MCP `cleanup_pending` unit test plus `ws-toolgen` and `wsflow` contract checks on `w5090` |
| risk.security_or_contract | moderate | T0 compatibility on `exec.stop` MCP response surface and downstream-neutrality invariant on shipped playbooks |

## Phases

### Phase 1: Map exec.stop cleanup_pending to non-error stopping response and add worker playbook commit-existence guard

1. **Map `cleanup_pending` to a non-error stopping response in MCP `exec.stop` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:81-88`):**
   - Inspect the exact `server_exec_hosted.go:81-88` response contract, `exec.stop` tool schema/description in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:148-166` (regenerated into `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp`, alongside `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` if needed by `tool_catalog_test.go:140-152`), and existing callers/tests.
   - When `execjob.Hosted.Stop` reports `cleanup_pending`, return a non-error (`isError: false`) `"stopping"` / cleanup-in-progress response with retained stop authority and clear follow-up guidance (e.g., polling `exec.list`/`exec.tail` until stopped), while continuing to return `isError: true` for genuine stop errors. `stop()` returns `errors.Join(stopHolderOf(...), fenceStoppedLockHUD(...))` (`hosted_ops.go:91-93`), and `errors.Join(err, nil)` still yields a join error. Classification therefore walks the full `Unwrap() []error` tree and returns non-error only when every leaf is the `wsholdergo` `cleanup_pending` error. Any joined fence or other failure keeps `isError: true`.
   - The stopping response's status header (`formatHostedView`, `server_exec_hosted.go:540-615`) must say `stopping`, not the raw `hostedStatus(v)` `running` (`HostedView` has no `Stopping` field, `execjob/hosted.go:1474-1480`).
   - Check whether the legacy (non-hosted) `exec.stop` path (`callLegacyExec`) can surface `cleanup_pending`. If it can, apply the same mapping. If it cannot, leave it unchanged and say so in the Result.
   - Update the `exec.stop` tool description and MCP-layer tests without altering `wsholdergo`'s internal `cleanup_pending` contract or `finishStopAttempt` stop-authority retention (`hosted_cleanup_pending_test.go`, `stop_cleanup_pending_test.go`).
2. **Add host-neutral child-commit verification guard to shipped worker playbook(s):**
   - Per (3930), add one concise, host-neutral guard to `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md` Implement step 3. After a leaf reports done, the worker confirms that the cited commit exists on the branch and touches the assigned paths before the next leaf or the Result. On mismatch, it re-messages the same leaf, then spawns a fresh leaf if the mismatch persists. Do not edit `ticket-worker.md`.
   - Keep wording downstream-first, edit `agents-plugin-wsflow/rsrc/` directly, and regenerate resource manifest/embedded assets per `ai-docs/manuals/wsflow-mirroring.md` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` and `python3 agents-plugin-tool/scripts/generate-package-assets.py`; two-tree mirror generators are retired).
3. **Verification (on `w5090`):**
   - Add/update MCP unit tests verifying `exec.stop` maps a sole `cleanup_pending` to a non-error stopping response (header `stopping`), while genuine stop failures and `cleanup_pending` joined with a fence/other error still return `isError: true`, and keeping `hosted_cleanup_pending_test.go` / `stop_cleanup_pending_test.go` green.
   - Run `go vet ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` and `go test -race ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/... ./internal/wsrsrc/...` on `w5090`, plus `python3 -m unittest discover agents-plugin-wsflow/tests`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory`.

### Result (1b74c24d6a) - 2026-12-14

- **exec.stop** (`dd243e9d5c`): `stopCleanupPendingOnly` in `agents-plugin-tool/internal/mcp/server_exec_hosted.go` walks the full error tree (`Unwrap() []error` and `Unwrap() error`). It passes only when every leaf is a `*wsholdergo.Error` with code `cleanup_pending`; nil, empty joins, joined fence errors and other failures stay `isError: true`. On a pass, `exec.stop` answers non-error with the job view. Its status line reads `status: stopping` plus a draining-guidance header while the view is non-terminal, and the real status with no header once it is terminal. `formatHostedViewWithStatus`/`writeHostedMetaWithStatus` keep every other reply's output unchanged. Only the `exec.stop` description was extended (`@brief` unchanged; full-lead catalog 29,483 B <= 30,000 B). `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` were regenerated, not hand-edited. `internal/execjob` and `internal/wsholdergo` are untouched.
- **Legacy path:** unchanged. `callExec` always routes `exec.stop` to `callHostedExec` (`server_exec_hosted.go:54-55`), so `callLegacyExec` cannot surface `cleanup_pending`.
- **Worker guard** (`1b74c24d6a`): `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md` Implement step 3 now has the worker confirm that each leaf-cited commit exists on the branch and touches the assigned paths (`git show --stat <sha>`) before the next leaf or the Result. On a mismatch it re-messages the same leaf, then spawns a fresh leaf. `manifest.json` was regenerated. `ticket-worker.md` was not edited.
- **Tests:** `TestStopCleanupPendingOnly` (9 cases), `TestFormatHostedStopPendingView`, and `TestHostedExecStopCleanupPending` (end-to-end via a holders wrapper: cleanup_pending gives a non-error stopping reply, a genuine error stays `isError`, and a normal stop follows).
- **Verification** (Home Mac, local `exec.locked`, standing in for `w5090`): `go vet ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` passed. `go test -race -count=1 -timeout 40m ./internal/mcp/...` passed (ok mcp 1897.6s, toolgen 3.6s). `go test -race -count=1 ./internal/execjob/... ./internal/wsholdergo/...` passed. `go test -count=1 ./internal/wsrsrc/` passed. `python3 -m unittest discover agents-plugin-wsflow/tests` gave 251 OK (5 skipped). `generate-package-assets.py` (default, `--check`, `--inventory`) passed.
- **Review (lite):** code-review-lite was clean with 2 Minor findings (the header says "draining" for the launch-pending `cleanup_pending` variant too; record the legacy-path conclusion, done above). code-review-performance:medium was clean.
