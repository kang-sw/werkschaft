# Plan: T0 Surgical Fixes for `ws/rationale.query` Output Byte Budget and `ws/fs.*` `format:"json"` Documentation

## Context & Goal
Two dogfood surprises were reported during recent work on `develop` (base `35e11f67ede99cf86a8c9776355f4c104a9ba582`):
1. `ws/rationale.query` with `limit: 30` (and thread fan-out duplication) serializes full `Record.Text` with no total byte budget, producing >2 MB responses that get truncated by the host harness.
2. `ws/fs.read` (as well as `fs.grep`, `fs.glob`, `fs.list`) documents `format: "json"` as returning a JSON object string (`ReturnType: "string"`), whereas inside `ws/do`, passing `format: "json"` automatically parses the JSON into a JS object (`do_tool.go:496-543`), causing `JSON.parse(...)` in `ws/do` scripts to fail.

Both fixes must remain **T0 transparent** (no breaking MCP schema changes, no change to `ws/do` auto-injection behavior, existing library callers and small responses preserved).

## Manuals to Read Before Editing
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/shipped-surface-boundary.md` (for tool docs emitted to agents)

## Scope & Implementation Requirements

### Part 1: `ws/rationale.query` MCP Output Byte Budget
Target files:
- `agents-plugin-tool/internal/wsrationale/format.go`
- `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go`
- `agents-plugin-tool/internal/wsrationale/rationale_test.go`
- `agents-plugin-tool/internal/mcp/rationale_query_test.go`

Requirements:
1. Keep existing `FormatText` / `FormatJSON` (or library callers) backward-compatible if used directly without a budget, and add bounded MCP helpers (e.g., `FormatTextBounded(res Result, maxBytes int)` / `FormatJSONBounded(res Result, maxBytes int)` or equivalent idiomatic helpers in `internal/wsrationale/format.go`).
2. Enforce a total MCP response byte budget of **32,768 bytes (32 KiB)** at the MCP dispatch boundary (`server_dispatch_git_worktree.go`) for both text and JSON formats:
   - Never byte-cut already-serialized JSON; construct a bounded `Result` / select and trim records **before** `json.Marshal` so the output is always valid JSON and `<= maxBytes`.
   - Apply a UTF-8-safe per-record text ceiling in JSON mode (e.g., 4,096 bytes with ellipsis/truncation marker if needed) so one massive commit or ticket quote cannot monopolize the entire response.
   - Account for thread fan-out duplication (`rationale.go:388-430`): when threads/records are dropped to fit the byte budget, accurately increment `Result.Omitted` (counting distinct omitted records or clearly reflecting dropped entries consistently with existing `Omitted` semantics) and set `Result.Truncated = true`.
   - In text mode, reserve budget for the `omitted:` footer (`format.go:103-107`) so the footer is never chopped off and total output stays `<= maxBytes`.
   - Small responses that already fit within the budget must remain identical to current behavior.
   - Edge case: if `maxBytes` is very small or even a single record exceeds the remaining budget, emit at least a valid summary/omission shell without panicking or emitting invalid JSON.
3. Add comprehensive unit and MCP tests covering:
   - Small response unchanged (no false truncation).
   - Large multi-record / high-fan-out text response strictly `<= 32768` bytes with intact `omitted:` footer and accurate omission count.
   - Large multi-record / huge-`Text` JSON response strictly `<= 32768` bytes, valid `json.Unmarshal`, `truncated: true`, `omitted > 0`, UTF-8 valid.

### Part 2: `ws/fs.read` / `fs.grep` / `fs.glob` / `fs.list` `format:"json"` Documentation Parity
Target files:
- `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` (and regenerate `tools_generated.go` via the repo's generator — verify the exact generator command and check `git diff` so only intended description changes appear)
- `agents-plugin-tool/internal/mcp/server_fs_json_test.go` (or relevant `tool_catalog` / `do_tool` test)

Requirements:
1. **DO NOT change `ReturnType` away from `"string"`** — changing `ReturnType` would activate automatic `format:"json"` injection in `ws/do` (`do_tool.go:38-68`), breaking default text-mode callers.
2. Clarify the JSDoc / parameter description for `format` (or tool description) on `fs.read`, `fs.grep`, `fs.glob`, and `fs.list` in `toolsot/02_execution.d.ts` (and regenerate `tools_generated.go`) so callers know:
   - Direct MCP calls return a JSON-encoded text string when `format: "json"`.
   - Inside `ws/do`, passing `format: "json"` returns an already-parsed JS object (do not call `JSON.parse`).
3. Ensure `tool_catalog` / `toolsot` budget tests (note recent budget 29,797 B) remain well within any configured catalog size limit! Check any catalog size test in `internal/mcp/`.
4. Retain and extend regression tests verifying both `tools_generated.go` / `ws/doc` wording and runtime `ws/do` vs direct MCP behavior.

## Constraints & Verification
- Work strictly in the acquired worktree `/Users/kang-sw/.ws-worktrees/devenv/appraisal-scallion-print` on branch `impl/develop/fix-dogfood-rationale-cap-and-fs-json-doc`.
- Follow `policy.exec-locked-lane-discipline`: use `ws/exec.locked` with `lane: "lite"` for targeted `-run` tests / codegen checks, and `lane: "default"` for full package tests (`./internal/wsrationale/...`, `./internal/mcp/...`). Never run unfiltered `go test ./internal/wsdashboard`.
- Run:
  - Codegen check (if `go generate` / `toolsot` check exists)
  - `go test -race ./internal/wsrationale/...`
  - Targeted `go test -race ./internal/mcp -run 'TestRationale|TestFS|TestToolCatalog|TestDoTool|TestToolsGenerated|TestDoc'` (or full relevant test sets)
- Commit cleanly via `ws/git.commit` on `impl/develop/fix-dogfood-rationale-cap-and-fs-json-doc` with `## AI Context` explaining the T0 budget choice and why `ReturnType: "string"` was intentionally preserved.
- Report exact commit SHA, changed files, test commands + pass counts, catalog byte budget impact, and any `dogfood_surprises:`.
