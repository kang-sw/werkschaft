# Plan: Surface `nudge` field in `git.status` JSON output

## Objective
Fix the `dogfood_surprise` reported by the Playbook lead where `ws/do` calls to `ws.git_status()` (which auto-inject `format: "json"`) return `impl_ticket` (`state: "missing"|"ambiguous"`) **without** the prescriptive `nudge:` guidance that `format: "text"` appends (`agents-plugin-tool/internal/mcp/server_git.go:81,83`).

## Required Fix (T0 Transparent)
1. **Add `Nudge string \`json:"nudge,omitempty"\`` to `gitStatusResult`** (`agents-plugin-tool/internal/mcp/server_git.go:17-23`):
   - Extract the two nudge text strings currently inline in `formatGitStatusWithImplTicket` (`server_git.go:81` for `missing` and `:83` for `ambiguous`) into two shared constants/helpers (without the `"nudge: "` prefix for JSON, or keep exact consistent text — check `formatGitStatusWithImplTicket` so the text output remains **byte-identical**!).
   - Populate `result.Nudge` in `handleGitStatus` (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:19-45`) whenever `impl_ticket` is `"missing"` or `"ambiguous"`, and leave it empty (`omitempty`) when `"active"` or absent.
2. **Regenerate `tools_generated.go` and return-shape baseline (`baseline.json`) on `w5090`**:
   - Because `05_git_worktree.d.ts` binds `git.status` via `@returnsGo mcp.gitStatusResult`, running `go generate ./internal/mcp` updates `git.status`'s `ReturnShape` to include `nudge?: string`.
   - Regenerate the return-shape baseline (`WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run TestDocReturnShapePreservesExistingSurfaces`) and fetch back `tools_generated.go` and `baseline.json` via `ws/exec.locked` (`fetch_paths`). Verify the baseline delta is limited ONLY to `git.status`'s hash (and `brief_sha256` MUST remain unchanged — verify `TestToolCatalogTiersAndBudget` still passes with 0 byte growth!).
3. **Tests**:
   - Extend `agents-plugin-tool/internal/mcp/server_stdio_git_test.go` (around `:86-92`) to pin:
     - `git.status` JSON when `impl_ticket.state == "active"`: `nudge` omitted.
     - `git.status` JSON when `impl_ticket.state == "missing"`: `nudge` populated with the shared constant.
     - `git.status` JSON when `impl_ticket.state == "ambiguous"`: `nudge` populated with the shared constant.
     - Existing text output remains byte-identical.

## Target Files
- `agents-plugin-tool/internal/mcp/server_git.go`
- `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
- `agents-plugin-tool/internal/mcp/tools_generated.go` (regenerated)
- `agents-plugin-tool/internal/mcp/testdata/return_shape_baseline.json` (or exact baseline path used by `doc_return_shape_test.go`, regenerated)
- `agents-plugin-tool/internal/mcp/server_stdio_git_test.go`

## Constraints
- Read `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/release-compatibility.md` before editing.
- T0 transparent: additive optional JSON response field (`omitempty`), wire input schema untouched, text output byte-identical.
- Do NOT run local `go test` (Windows V3 rule). Run `go generate`, baseline regen, and Go tests on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with PATH/LD_LIBRARY_PATH exported per `remote-build-w5090`:
  `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
- Delete this temporary plan file (`ai-docs/.plans/2026-12/10-1537-fix-git-status-json-nudge.md`) before committing.
- Commit on branch `impl/develop/fix-git-status-json-nudge` using `ws/git.commit` with `## AI Context` explaining the T0 rationale and baseline delta. Carry NO `Co-Authored-By` trailer (non-Claude worker).

## Verification (on `w5090`, `lane: "lite"`)
1. `gofmt -l ./internal/mcp` (must be empty)
2. `go vet ./internal/mcp/...` and `GOOS=windows go vet ./internal/mcp/...`
3. `go test -race -count=1 ./internal/mcp -run "TestToolCatalogTiersAndBudget|TestToolsGeneratedFreshness|TestToolsGoldenParity|TestDocReturnShape|TestGitStatus|TestStdioGit"`
4. Confirm clean `git status` after deleting the plan file and committing.
