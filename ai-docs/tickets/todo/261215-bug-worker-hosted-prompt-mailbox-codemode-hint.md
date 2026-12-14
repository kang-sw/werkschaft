---
title: "워커 hosted-session 지침 Code Mode ws.mailbox_send 힌트 일원화"
---

# Unify Code Mode `ws.mailbox_send` hint in worker hosted-session instructions

## Background

During overnight dogfooding (`dogfood-worker-mailbox-codemode`), hosted subagent workers—including `ticket-worker-elevated` (`delegates: true`) and `delegates: false` workers—attempted to invoke a non-existent direct `mcp__ws__mailbox_send` tool instead of calling `ws.mailbox_send({...})` through `ws/do`.

Root cause (verified by read-only codebase exploration):
- `composeInstructionsWithBytes` in `agents-plugin-tool/internal/wsagent/runner_instructions.go` emits the mandatory parent-report sentence naming `mailbox.send` twice without any Code Mode `ws/do` / `ws.mailbox_send({...})` hint (dropped during deduplication in `e8cd7472` and not restored when `0dd46dec` made parent reporting mandatory).
- `hostedMailboxSteer` in `agents-plugin-tool/internal/wsagent/hosted_prompt.go` embeds the Code Mode sentence inside `hostedSpawnSteer` framed around continuing *hosted sub-children*.
- Consequently, `delegates: true` workers only see the Code Mode hint buried under sub-child delegation rather than on the parent-report clause, while `delegates: false` workers have `hostedSpawnSteer` stripped entirely and receive **zero** Code Mode `ws.mailbox_send({...})` guidance in `instructions.md`.

Fixing the instruction cleanly and updating the exact-match prompt tests touches 4 files (`runner_instructions.go` plus 3 `internal/wsagent` test files), exceeding the `<= 2` file surgical delegation gate (`(3823)=a`).

## Decisions

- `(4267)=a` (Owner confirmed): Handle as a standalone `ready/` bug ticket (4 files: `runner_instructions.go` + 3 `wsagent` prompt tests). Emit the Code Mode `ws/do` / `ws.mailbox_send({...})` guidance **once** on the parent-report / `mailbox.send` clause for every hosted child holding `mailbox.send` (both `delegates: false` and `delegates: true`), and remove the duplicate Code Mode sentence from the appended spawn steer when `rec.Parent != nil` while keeping top-level lead `hostedMailboxSteer` intact.
  - Rejected: `(4267)=b` (defer until or fold into `261214-refactor-retire-turn-done-report-contract-and-unify-mail`) — non-overlapping scope with `(4038)`, and `delegates: false` workers currently lack any Code Mode hint.
  - Rejected: 2-file fallback appending the Code Mode sentence only when `!strings.Contains(steer, ...)` — leaves `delegates: true` workers (`ticket-worker-elevated`) with the misframed sub-child steer instead of a direct hint on parent reporting.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — modifies only hosted child prompt text generated at runtime; zero MCP tool schema, `/mcp` hello, store, or manifest surface changes.

## Constraints

- Follow `ai-docs/manuals/shipped-surface-boundary.md` (emitted prompt text must remain downstream-neutral), `ai-docs/manuals/release-compatibility.md` (T0), and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Do not modify turn-done contract retirement behavior owned by `261214-refactor-retire-turn-done-report-contract-and-unify-mail` (`(4038)`).
- Top-level lead prompt composition (`rec.Parent == nil`) must retain `hostedMailboxSteer` verbatim.
- No worker `instructions.md` may contain duplicate copies of the Code Mode `ws.mailbox_send({...})` sentence.

## Phases

### Phase 1: Unify worker hosted-session Code Mode `mailbox.send` hint

1. In `agents-plugin-tool/internal/wsagent/runner_instructions.go` (locate `composeInstructionsWithBytes` and `hostedMailboxSteer`), include the Code Mode `ws/do` / `ws.mailbox_send({...})` guidance (`In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.`) once on the parent-report / `mailbox.send` block whenever a child session has `mailbox.send` (`delegates: false` and `delegates: true`), and strip the duplicate Code Mode sentence from `steer` when `rec.Parent != nil` (preserving `Continue a hosted child with ws \`mailbox.send\`.` when sub-child delegation is active, and leaving top-level leads unchanged).
2. Update the exact-match prompt test expectations across the 3 `internal/wsagent` test files:
   - `agents-plugin-tool/internal/wsagent/agent_prompt_test.go` (`TestAgentChildPromptCarriesNoLeadManual`)
   - `agents-plugin-tool/internal/wsagent/hosted_prompt_test.go` (`TestAgentChildPromptCarriesTheSteer`)
   - `agents-plugin-tool/internal/wsagent/playbook_mailbox_test.go` (`TestComposeInstructionsSpawnSteerByPermissionLevel`)
3. Add explicit assertions covering:
   - `delegates: false` child with `mailbox.send` receives the Code Mode hint exactly once;
   - `delegates: true` child with `mailbox.send` receives the Code Mode hint exactly once (on the parent-report block, not duplicated in spawn steer);
   - child without `mailbox.send` receives neither parent-report nor Code Mode `mailbox.send` guidance;
   - top-level lead (`rec.Parent == nil`) retains existing `hostedMailboxSteer` behavior verbatim.
   - Verify `agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go` (`TestHostedWorkerPlaybookPromptHasOneCredentialAndSpawnSteer`) passes (and optionally extend for `delegates: false && mailbox`).
4. Verification:
   - `gofmt -l` clean on modified files; `go vet ./...` and `GOOS=windows go vet ./...` clean.
   - `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - `go test -race -count=1 ./internal/wsagent/...` and targeted `go test -race -count=1 -run TestHostedWorkerPlaybookPrompt ./internal/mcp/...` (using `ws/exec.locked` for full-package `-race`).
   - Independent `code-review-lite`.
