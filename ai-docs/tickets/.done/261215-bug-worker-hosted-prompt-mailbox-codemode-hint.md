---
title: "워커 hosted-session 지침 Code Mode ws.mailbox_send 힌트 일원화"
related:
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: non-overlapping scope; do not touch turn_done contract retirement
  261214-feat-subagent-mail-debounce-and-batch-deprecation: prior wording of child mailbox.send parent-report clause
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 4adaee87c9c0001f
sage-review-design-reviewed: 4adaee87c9c0001f
completed: 2026-12-15
---

# Unify Code Mode `ws.mailbox_send` hint in worker hosted-session instructions

## Background

During overnight dogfooding (`dogfood-worker-mailbox-codemode`), hosted subagent workers—including `ticket-worker-elevated` (`delegates: true`) and `delegates: false` workers—attempted to invoke a non-existent direct `mcp__ws__mailbox_send` tool instead of calling `ws.mailbox_send({...})` through `ws/do`.

Root cause (verified by read-only codebase exploration):
- `composeInstructionsWithBytes` in `agents-plugin-tool/internal/wsagent/runner_instructions.go` emits the mandatory parent-report sentence naming `mailbox.send` twice without any Code Mode `ws/do` / `ws.mailbox_send({...})` hint (dropped during deduplication in `e8cd7472` and not restored when `0dd46dec` made parent reporting mandatory).
- `hostedMailboxSteer` in `agents-plugin-tool/internal/wsagent/hosted_prompt.go` embeds the Code Mode sentence inside `hostedSpawnSteer` framed around continuing *hosted sub-children*.
- Consequently, `delegates: true` workers only see the Code Mode hint buried under sub-child delegation rather than on the parent-report clause, while `delegates: false` workers have `hostedSpawnSteer` stripped entirely and receive **zero** Code Mode `ws.mailbox_send({...})` guidance in `instructions.md`.

Fixing the instruction cleanly and updating the exact-match and constant-based child prompt tests touches 6 files (`agents-plugin-tool/internal/wsagent/runner_instructions.go`, 4 `internal/wsagent` test files: `agent_prompt_test.go`, `hosted_prompt_test.go`, `playbook_mailbox_test.go`, and `tool_catalog_test.go`, plus `agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go`), exceeding the `<= 2` file surgical delegation gate (`(3823)=a`).

## Decisions

- `(4267)=a` (Owner confirmed): Handle as a standalone `ready/` bug ticket (initially scoped as 4 files: `runner_instructions.go` + 3 `wsagent` prompt tests; fact population and design review expanded this to 6 files: `runner_instructions.go` + 4 `internal/wsagent` prompt tests including `tool_catalog_test.go` + `internal/mcp/hosted_worker_prompt_test.go`). Emit the Code Mode `ws/do` / `ws.mailbox_send({...})` guidance **once** on the parent-report / `mailbox.send` clause for every hosted child holding `mailbox.send` (both `delegates: false` and `delegates: true`), and remove the duplicate Code Mode sentence from the appended spawn steer when `rec.Parent != nil` while keeping top-level lead `hostedMailboxSteer` intact.
  - Provenance: `supersedes e8cd74729d: child steer position only; leads unchanged` — moves the Code Mode `ws.mailbox_send({...})` sentence from child `hostedMailboxSteer` to the parent-report clause while leaving lead `hostedMailboxSteer` verbatim.
  - Rejected: `(4267)=b` (defer until or fold into `261214-refactor-retire-turn-done-report-contract-and-unify-mail`) — non-overlapping scope with `(4038)`, and `delegates: false` workers currently lack any Code Mode hint.
  - Rejected: 2-file fallback appending the Code Mode sentence only when `!strings.Contains(steer, ...)` — leaves `delegates: true` workers (`ticket-worker-elevated`) with the misframed sub-child steer instead of a direct hint on parent reporting.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — modifies only hosted child prompt text generated at runtime; zero MCP tool schema, `/mcp` hello, store, or manifest surface changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (emitted prompt text must remain downstream-neutral), `ai-docs/manuals/release-compatibility.md` (T0), and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Do not modify turn-done contract retirement behavior owned by `261214-refactor-retire-turn-done-report-contract-and-unify-mail` (`(4038)`).
- Top-level lead prompt composition (`rec.Parent == nil`) must retain `hostedMailboxSteer` verbatim.
- No worker `instructions.md` may contain duplicate copies of the Code Mode `ws.mailbox_send({...})` sentence.

## Prior Decisions

- 0dd46dece8 (2026-12-14, commit): "The first final-output line feeds reportSummary (agent_delivery.go:22-34) -> AgentChild.LastReport / compaction snapshot / agent.list, so the one-line confirmation must start with the status." — bearing: constrains
- 261214-feat-subagent-mail-debounce-and-batch-deprecation (2026-12-14, Result): "`runner_instructions.go`: the child `mailbox.send` guidance (same `rec.Parent != nil && mailbox.send` guard) now reads: \"Unless your playbook defines its own final-output contract...\"" — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-14, Decisions): "Raise `subagentMailDebounce` (`runner_mail_debounce.go:15`) from `5s` to `30s` so a worker's `mailbox.send` waits for its own `!holding` `TurnDone`..." — bearing: constrains
- e8cd74729d (2026-12-13, commit): "Removed the generic-key copy and kept hostedMailboxSteer unchanged so the guidance remains once in its established steer position; updated the sibling exact-prompt expectation that had encoded the..." — bearing: constrains
- 4122475618 (2026-12-13, commit): "Use a worker-specific discovery projection instead of hard-coding mailbox removal: preserves directly exposed do/doc/compact and cutover tools while excluding all unexposed Tier-1 names." — bearing: supports
- 4c605ac998 (2026-12-13, commit): "Manual and native-auto Claude allowlists exclude unexposed Tier-1 tools in Code Mode while preserving non-Code-Mode behavior; quota_hop and supervisor newline formatting fixed and regression-tested." — bearing: supports
- 081ebb2b03 (2026-12-09, commit): "WorkerToolCatalog threads mayHoldToken as a capability boolean through HostedRender and code-mode connection state." — bearing: constrains
- 261108-feat-ws-daemon-agent-runner (2026-11-08, Decisions): "Instructions through `--append-system-prompt-file`, never `--bare` (board (311) ok, superseding (309)): the claude backend keeps Claude Code's default system prompt and appends the profile's..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{runner_instructions.go,agent_prompt_test.go,hosted_prompt_test.go,playbook_mailbox_test.go,tool_catalog_test.go} and agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go |
| scope.surface | internal | unexported composeInstructionsWithBytes in agents-plugin-tool/internal/wsagent/runner_instructions.go; no exported API or wire symbols changed |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/{agent_prompt_test.go,hosted_prompt_test.go,playbook_mailbox_test.go,tool_catalog_test.go}, agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go |
| complexity.reuse_points | confirmed | existing composeInstructionsWithBytes parent-report clause and hostedMailboxSteer in agents-plugin-tool/internal/wsagent/{runner_instructions.go,hosted_prompt.go} |
| complexity.side_effect_risk | moderate | changes runtime instructions.md text for hosted children with mailbox.send and removes duplicate Code Mode sentence from child steer while preserving lead steer |
| risk.correctness | moderate | must preserve lead hostedMailboxSteer verbatim, avoid duplicating Code Mode guidance on delegates:true children, and handle delegates:true with mailbox:false cleanly |
| risk.fit | low | localized to composeInstructionsWithBytes and existing prompt tests, aligned with 261214-refactor-retire-turn-done-report-contract-and-unify-mail |
| risk.test | moderate | exact-match and constant-based child prompt assertions across 4 wsagent test files plus mcp/hosted_worker_prompt_test.go must stay aligned without breaking lead tests |
| risk.security_or_contract | low | T0 runtime prompt wording only; no MCP schema, hello, store, or permission-gating changes |

## Phases

### Phase 1: Unify worker hosted-session Code Mode `mailbox.send` hint

1. In `agents-plugin-tool/internal/wsagent/runner_instructions.go` (`composeInstructionsWithBytes` at `agents-plugin-tool/internal/wsagent/runner_instructions.go#L31-L86`, referencing `hostedMailboxSteer` at `agents-plugin-tool/internal/wsagent/hosted_prompt.go#L98`), include the Code Mode `ws/do` / `ws.mailbox_send({...})` guidance (`In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.`) once on the parent-report / `mailbox.send` block whenever a child session has `mailbox.send` (`delegates: false` and `delegates: true`), and strip the duplicate Code Mode sentence from `steer` when `rec.Parent != nil` (preserving `Continue a hosted child with ws \`mailbox.send\`.` when sub-child delegation is active, and leaving top-level leads unchanged). Keep the `rec.Parent != nil`-guarded replacement vs `!slices.Contains(p.WSTools, "mailbox.send")` full `hostedMailboxSteer` strip ordering clean (for example, strip full `hostedMailboxSteer` when `!mailbox.send` before stripping only the Code Mode sentence when `rec.Parent != nil`) so neither leaves a dangling fragment.
2. Update the exact-match and constant-based child prompt test expectations across the 4 `internal/wsagent` test files:
   - `agents-plugin-tool/internal/wsagent/agent_prompt_test.go` (`TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps` at `agents-plugin-tool/internal/wsagent/agent_prompt_test.go#L18-L59` and `TestAgentChildPromptCarriesNoLeadManual` at `agents-plugin-tool/internal/wsagent/agent_prompt_test.go#L65-L85`)
   - `agents-plugin-tool/internal/wsagent/hosted_prompt_test.go` (`TestAgentChildPromptCarriesTheSteer` at `agents-plugin-tool/internal/wsagent/hosted_prompt_test.go#L302-L323`, keeping lead assertions on `wantHostedSpawnSteer` / `wantHostedReadOnlySpawnSteer` intact)
   - `agents-plugin-tool/internal/wsagent/playbook_mailbox_test.go` (`TestComposeInstructionsSpawnSteerByPermissionLevel` at `agents-plugin-tool/internal/wsagent/playbook_mailbox_test.go#L134-L236`)
   - `agents-plugin-tool/internal/wsagent/tool_catalog_test.go` (`TestWorkerToolCatalogThreadsMayHoldTokenAndReadOnlySteer` at `agents-plugin-tool/internal/wsagent/tool_catalog_test.go#L234,L246`, which checks `wantHostedReadOnlySpawnSteer` / `wantHostedSpawnSteer` on spawned child workers)
3. Add explicit assertions covering:
   - `delegates: false` child with `mailbox.send` receives the Code Mode hint exactly once;
   - `delegates: true` child with `mailbox.send` receives the Code Mode hint exactly once (on the parent-report block, not duplicated in spawn steer);
   - child without `mailbox.send` receives neither parent-report nor Code Mode `mailbox.send` guidance;
   - top-level lead (`rec.Parent == nil`) retains existing `hostedMailboxSteer` behavior verbatim.
   - Extend `agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go` (`TestHostedWorkerPlaybookPromptHasOneCredentialAndSpawnSteer` at `agents-plugin-tool/internal/mcp/hosted_worker_prompt_test.go#L104-L113`) to assert Code Mode sentence count == 1 whenever `mailbox` is true (including `delegates: false, mailbox: true` — the exact `ops-runner` dogfood case) and == 0 otherwise, while keeping `Continue a hosted child with ws \`mailbox.send\`.` gated on `mailbox && scenario.delegates`.
4. Verification:
   - `gofmt -l` clean on modified files; `go vet ./...` and `GOOS=windows go vet ./...` clean.
   - `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - `go test -race -count=1 ./internal/wsagent/...` and targeted `go test -race -count=1 -run TestHostedWorkerPlaybookPrompt ./internal/mcp/...` (using `ws/exec.locked` for full-package `-race`).
   - Independent `code-review-lite`.

### Result (5f601bc088) - 2026-12-15

Hosted children with `mailbox.send` now get one Code Mode hint immediately after the parent-report instructions, including workers that cannot delegate. The continuation sentence still requires both delegation and mailbox access. Children without mailbox access get neither guidance block. Lead prompts remain byte-identical.

- Extracted the sentence in `internal/wsagent/hosted_prompt.go:98–100` so both prompt locations share one literal. This adds one file to the six planned paths. The worker composer removes the full mailbox guidance for disabled mailboxes before handling child-only deduplication.
- T0 remains unchanged. Each launch generates the prompt from that binary's instructions (`internal/wsagent/runner_process.go:442–462`, `runner_instructions.go:63–88`). No persistent schema, tool access, reporting protocol or playbook resource changed.
- Exact worker prompts, parentless read-only guidance, permission variants and all 16 hosted backend/scenario combinations passed. `gofmt -l`, `git diff --check`, native and Windows `go vet ./...`, `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` and `go test -race -count=1 -run TestHostedWorkerPlaybookPrompt ./internal/mcp/...` passed. The MCP toolgen subpackage had no matching tests.
- The initial full worker race run timed out during Git fixture setup after a Git deadline and a subprocess segmentation fault. It logged 33 compaction fixture warning lines and no data race. All five affected tests passed twice in isolation. After an owner-requested pause, `go test -race -count=1 -parallel 2 -timeout 25m ./internal/wsagent/...` passed in 430.332s. Successful checks emitted zero warnings.
- Independent `code-review-lite:medium` and `code-review-performance:medium` found no issues in `a3adf2a114..5f601bc088`. The merge preview against `develop` at `44023a4f18e4` was clean.
