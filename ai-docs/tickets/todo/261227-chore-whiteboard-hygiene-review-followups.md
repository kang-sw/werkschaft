---
title: "화이트보드: 오래된 토픽 정리 기능의 리뷰 후속 4건"
---

# Small follow-ups from the stale-topic hygiene work

## Background

The stale-topic hygiene feature landed as `d4169fc8cf` (`261226-feat-whiteboard-rotting-topic-hygiene-and-wakeup-ambient`). Its reviews left four small items that did not justify another round:

1. The compact board manual in `internal/mcp/workflow_manual.go` does not mention `wb:snooze`, and neither does the full playbook `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`. A lead learns the command only from the stale-topic notice itself.
2. The comment at `internal/mcp/whiteboard_tools.go:277` says the lead reads no completion from a routed execution. That is wrong for sidecar pre reports, which are forwarded to the lead.
3. When a routed sidecar write moves a topic from `implementing` to `awaiting-confirmation` with no open ask, the reminder about the missing ask is raised nowhere. This was already so before the hygiene work.
4. The execute tool description at `internal/mcp/toolsot/08_board_tracker.d.ts:142` was noted as unclear in its wording.

Paths are under `agents-plugin-tool/` unless they start with another package.

## Open Decision Queue

Last ID: (8594)

- (8593) [open] [technical] Raise the reminder of item 3 on the next lead-visible board write over adding it to the sidecar's own reply - the sidecar cannot act on it, and the stale-topic notice already works this way.
- (8594) [open] [announced] The compact manual and the full `whiteboard` playbook each get one line for `wb:snooze` within their present size budgets. The line gives `<wb:snooze for="72h"/>`, the range 6h to 90d, `pinned`, and `none`.

## Phases

### Phase 1: Close the four review follow-ups

Acceptance:

- The compact manual and `ws/playbook.read(name: "whiteboard")` both name `wb:snooze` and what it does; generated copies are regenerated, not edited by hand.
- The comment matches the current behavior for sidecar pre reports.
- A routed sidecar write that leaves a topic in `awaiting-confirmation` without an open ask leads to exactly one reminder on the next lead-visible write, with a test.
- The execute tool wording is clear and its generated catalog and baseline are up to date.
