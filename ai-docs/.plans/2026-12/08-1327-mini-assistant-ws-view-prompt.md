# Delegate Implementation Plan: Mini-Assistant `<ws:view>` Preference Prompt

- **Branch:** `impl/develop/feat-mini-assistant-ws-view-prompt`
- **Worktree:** `D:\Workspace\Repos\.ws-worktrees\devenv\faction-cathouse-helpline`
- **Owner Directive:** Add a default preference for `<ws:view>` in the `Ctrl+Space` mini-assistant system prompt (`2026-12-08`).

## Required Manuals
Read before editing:
1. `ai-docs/manuals/shipped-surface-boundary.md` (mandatory for any prompt string emitted by `agents-plugin-tool/`)
2. `ai-docs/manuals/skill-authoring.md` (state when the rule applies and its cheap default so the model does not over-comply)

## Specific Requirements

1. **Update `miniSystemPrompt` (`agents-plugin-tool/internal/wsagent/mini_assistant.go:273-275`)**
   - Inspect `agents-plugin-tool/internal/wsagent/mini_assistant.go`, `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go:43`, and `agents-plugin-tool/internal/wsagent/runner_instructions.go:131-145, 172-186` to match the existing tone and conventions.
   - Add a concise 2–3 sentence `<ws:view>` guidance block (~40–65 tokens) to `miniSystemPrompt(leadReplyID)` that:
     - Prefers compact `<ws:view>` blocks (e.g., `<v:article>`, `<v:beat>`, `<v:card>`, `<v:kv>`, `<v:callout>`, `<v:compare>`, `<v:mermaid>`, `<v:deep>`) by default for structured explanations, comparisons, summaries, status breakdowns, and diagrams in the `Ctrl+Space` modal pane, while keeping brief 1–2 line answers or acknowledgements plain text (cheap default, prevents over-complying).
     - States the key inline formatting rules: start `<ws:view>` at column 0 outside code fences, no `<script>` or `<iframe>`, keep layouts readable in a compact modal pane.
     - Points to `ws/convention.read(name: "ws-view")` when full tag/state syntax is needed.
     - Strictly obeys `shipped-surface-boundary.md` (zero repo-internal paths, ticket stems, or commit hashes).

2. **Existing Persisted Mini-Assistant Sessions Refresh Check**
   - Inspect `mini_assistant.go` and `runner_instructions.go` (`composeCompanionInstructions`) to see how existing persisted mini sessions get their prompt on startup/ensure.
   - If `MiniManager` or `composeCompanionInstructions` can cleanly refresh/derive `miniSystemPrompt(leadReplyID)` (or sync `rec.CompanionSystemPrompt` when `rec.CompanionRole == CompanionRoleMiniAssistant` on `Ensure` / lead start) without breaking any existing session state or test invariants, do so cleanly so existing mini sessions also receive the updated prompt on restart/next turn (otherwise note clearly in your report if `/reset` is required). Keep the change minimal and strictly scoped.

3. **Tests & Verification**
   - Update/add focused unit tests in `agents-plugin-tool/internal/wsagent/mini_assistant_test.go` asserting that `miniSystemPrompt` includes the `<ws:view>` preference, column-0 / no-script constraints, cheap plain-text default, and `ws/convention.read(name: "ws-view")` reference (plus refresh behavior if implemented).
   - **Do NOT run `go test` locally on Windows (AhnLab V3 rule).**
   - Run targeted Go tests and Windows vet on `w5090`:
     `bash D:/sys_lock.sh remote w5090 parallel-run mini-ws-view 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\faction-cathouse-helpline' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test -race ./internal/wsagent -run "TestMini|TestCompanionLeadInstructions" && GOOS=windows GOARCH=amd64 go vet ./internal/wsagent'`
   - Check if `TestShippedSurfaceBoundary` (or any prompt/golden test across `internal/wsagent` or `internal/mcp`) exists and run it on `w5090` if applicable.

## Boundaries
- Commit cleanly on `impl/develop/feat-mini-assistant-ws-view-prompt` via `ws/git.commit` (with `## AI Context`; NO `Co-Authored-By` trailer for non-Claude workers!).
- Do **NOT** push or merge to `develop`.
- Return a concise `delegate-report` block with commit SHA, changed files, exact verification commands/outputs, and caveats.
