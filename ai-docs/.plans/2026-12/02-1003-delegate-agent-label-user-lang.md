# Plan: User-language guidance for agent labels and user-facing MCP schemas (T0)

## Scope & Settled Decisions
Update MCP schema descriptions, `WorkflowLanguageInstruction`, and adjacent user-facing label docs so agents consistently write display labels in the user's language (`workflow.lang` when set):

1. **MCP `agent.spawn*` `label` schema descriptions**:
   - `agents-plugin-tool/internal/mcp/agent_tools.go:492` (`agent.spawn`)
   - `agents-plugin-tool/internal/mcp/agent_playbook.go:93` (`agent.spawn_playbook`; `agent.spawn_batch` delegates to these two schemas)
   - Update `"Defaults to prompt's first line."` to specify that `label` is a one-line user-facing display description written in the user's language (`workflow.lang` when set), defaulting to the prompt's first line.
2. **Single-source `workflow.lang` instruction**:
   - `agents-plugin-tool/internal/wsagent/ambient.go:21-28` (`WorkflowLanguageInstruction`): update `"Write ticket frontmatter titles in that language."` to `"Write ticket frontmatter titles and user-facing agent labels in that language."` (automatically flows into `lead-workflow-manual` and `ticket-handler` via `{{.WorkflowLang}}`).
   - Sync exact-string test assertions in `agents-plugin-tool/internal/wsagent/ambient_test.go:43` and any other affected tests (e.g. `prompt_override_test.go`).
3. **Adjacent user-facing labels**:
   - `agents-plugin-tool/internal/mcp/user_commands.go:145-146` (`session.register_user_command` `label` and `description`): clarify they are user-facing text written in the user's language (`workflow.lang` when set).
   - `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (`wb:relate` `role`): note `role` is an optional short user-facing role tag in the conversation language (`workflow.lang` when set); keep manifest/mirrors in sync per `ai-docs/manuals/wsflow-mirroring.md`.

## Constraints & Manuals
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, and `ai-docs/manuals/testing.md` before editing matching paths.
- Strictly T0 backwards-compatible (schema descriptions and prompt wording only).
- NEVER run `go test` locally on Windows; run Go tests on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Run `go test ./internal/wsagent/... ./internal/mcp/...` (and wsflow manifest checks) on `w5090`.
- Commit cleanly on `impl/develop/agent-label-user-lang` using `ws/git.commit`.
