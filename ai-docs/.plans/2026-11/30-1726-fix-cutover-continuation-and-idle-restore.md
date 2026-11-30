# Plan: Fix `exec_cutover` Turn-2 Continuation (Bug A) and Idle Restart-Restore Spurious Turn (Bug B)

## Goal

Fix two dogfood bugs in `agents-plugin-tool/internal/wsagent/` discovered when daemon restarts woke sleeping/reattached `agy` subagents after `WS_MCP_NO_AGENT=0` enabled `ExecCutover`:

1. **Bug A (`exec_cutover` Turn-2 dropped work):** When an `agy` session hits a rejected `run_command` under `ExecCutover`, `agy` returns an empty `end_turn` (`reject_once` conveys no rejection reason to the model), `holdsReport()` holds Turn 1, and `sendCutoverInstruction()` fires Turn 2 with only passive rule prose (`agyExecCutoverInstruction`) and no continuation directive. The model replies `"Understood — waiting for your next instruction"`, `settleTurn` drops the held turn, and the original user/wake-mail task evaporates.
2. **Bug B (`compactIdle` spurious idle restart-restore turn + `LeadMailbox` race):** After a daemon restart, unparked idle sessions with `c.compactNote = restartRestoreMarker` proactively fire a standalone `<ws-restore cause="restart">` prompt from `compactIdle()` when `!c.restartRestoreHasInput()`, wasting a turn (`"Restored session ... no new requests are pending"`). Moreover, `restartRestoreHasInput()` does not inspect unread `LeadMailbox` mail, so if `replayDone` beats `signalMail()`, a spurious empty restore turn fires ahead of pending mail.

**Out of scope:** Bug C (`agy_watchdog` worker `modelWaitLogCheck` disabled + 11m fallback + `wsflow` default `0`) is split into a separate ticket and must NOT be modified here.

## Investigation & Implementation Plan

### 1. Required Manuals
Before editing under `agents-plugin-tool/`, check:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/release-compatibility.md` (verify T0 compatibility)
- `ai-docs/manuals/performance.md` (no extra file I/O on interactive paths)

### 2. Bug A — `exec_cutover` Turn-2 Continuation & Pre-Cutover Resume
Inspect `agents-plugin-tool/internal/wsagent/exec_cutover.go` (around `sendCutoverInstruction`, `agyExecCutoverInstruction`, `rejectCutoverRequest`), `runner_events.go`, `children.go`, `spawn.go`, `agy.go`, and existing `exec_cutover*` / `runner_acp_recovery.go` / `compaction.go` continuation patterns:
- Update `sendCutoverInstruction()` so Turn 2 explicitly instructs the model that its previous turn was interrupted because `run_command` was refused, and that it must NOT stop with a passive acknowledgement — it must immediately continue and finish the interrupted task from the previous turn using `exec_shell` or `exec_run`.
- Check whether resuming a pre-cutover `agy` session (`SessionID != ""` with `ExecCutover` enabled) relies only on `session/resume` `_meta` and whether a one-time cutover notice should also be prepended on the first resumed input (or handled cleanly without duplicating instructions or breaking existing cutover tests).
- Add/update unit tests covering the `reject_once` -> held empty Turn 1 -> Turn-2 continuation prompt flow (verifying the Turn-2 text carries the explicit continuation directive and preserves cutover invariants).

### 3. Bug B — Deferred Restart-Restore on Idle Sessions & `LeadMailbox` Race
Inspect `agents-plugin-tool/internal/wsagent/compaction.go` (around `compactIdle`, `restartRestoreMarker`, `restartRestoreHasInput`, `compactInput`), `runner_conversation.go`, `runner_reattach.go`, and `runner_events.go` (`sleepFinishedChild`), plus all existing restart-restore tests:
- Determine carefully which sessions actually need proactive restart-restore vs. lazy prepend on next real input:
  - Idle sessions (no pending user input, no pending mail, no active unfinished work requiring immediate wakeup) must NOT fire a standalone `<ws-restore cause="restart">` prompt from `compactIdle()`; instead keep `restartRestoreMarker` pending so the next real input (user message, mailbox delivery, or child report) prepends the `<ws-restore cause="restart">` bundle via `compactInput`.
  - Check `restartRestoreHasInput()` (and any sibling guards) so unread `LeadMailbox` messages are accounted for and cannot race against `replayDone` to trigger a standalone empty restore turn.
  - Preserve intended recovery behavior for any genuinely active/in-flight recovery cases if existing tests or contracts require them — verify every existing `restartRestore` test and explain any test updates in the commit `## AI Context`.
- Add targeted unit tests for:
  - An idle reattached session with `restartRestoreMarker` does NOT send a spurious standalone restore turn, and DOES prepend `<ws-restore cause="restart">` when the next real input/mail arrives.
  - Pending `LeadMailbox` mail is treated as pending input (no race with `replayDone`).

## Verification & Delivery

- Run `go vet` and targeted/package `go test` on `w5090` (never local `go test` due to AhnLab V3):
  ```bash
  bash D:/sys_lock.sh remote w5090 run fix-cutover-idle 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go vet ./internal/wsagent/... && go test -count=1 ./internal/wsagent/...'
  ```
- Commit only the changed files plus this plan file unchanged on `impl/develop/fix-cutover-continuation-and-idle-restore`.
- Include `## AI Context` in the commit message (compatibility tier verdict, root cause, any subtle test/contract decisions). Do NOT include any `Co-Authored-By` trailer.
- Do NOT merge into `develop` (held until `v0.54.1` freeze lifts).
