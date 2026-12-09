# Plan: Document `path.generate` Return Shape & Add `path.write` Token-Preservation Regression Tests

## Goal
Close two concrete T0 ergonomics/test gaps surfaced by the Sweep 103 `fit` `ws/path.generate` + `ws/path.write` dogfood surprise:
1. Clarify the exact return shape in `path.generate`'s tool schema prose (`agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts:433-435`) so callers know whether it returns a bare path string (or newline-separated strings for `count > 1`) instead of guessing an object wrapper, while keeping `path.generate` strictly within the `1,450 B` schema cap (`TestListedToolSchemasFitByteCap`).
2. Add focused regression tests in `agents-plugin-tool/internal/mcp/generated_path_write_test.go` pinning token preservation on unmatched-path rejection and single-use/cap semantics in `generated_path_write.go:207-211`.

## Compatibility Tier
- **T0 (transparent):** Description-only schema clarification + regenerated `tools_generated.go` / `tools_golden.json` / `baseline.json` (only `path.generate` entry) + unit tests. Zero wire, parameter, or runtime behavior changes.

## Required Pre-Edit Manuals
Read before editing:
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`

## Implementation Steps
1. **Verify actual `path.generate` return format & `path.write` token consumption code:**
   - Read `agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts` around lines 420-470, `agents-plugin-tool/internal/mcp/generated_path_write.go` (including lines 180-240), and the `path.generate` handler implementation.
2. **Tighten `path.generate` prose in `11_tickets_review_path.d.ts`:**
   - Concisely document the exact return format (e.g., bare path string / newline-delimited paths, matching actual handler output) without changing `@brief`, parameter names, types, or constraints.
   - Ensure `path.generate` serialized JSON schema stays strictly `<= 1,450 B` (`TestListedToolSchemasFitByteCap`).
   - Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `ws-toolgen` and refresh ONLY `path.generate`'s entries in `tools_golden.json` and `baseline.json` (verify `git diff` touches no other tools!).
3. **Add 2 focused regression tests in `agents-plugin-tool/internal/mcp/generated_path_write_test.go`:**
   - **Test A (Unmatched path does NOT consume token):** Generate a valid path token, call `path.write` with a wrong/mismatched path (asserting rejection), then call `path.write` with the exact generated path and assert it SUCCEEDS and writes the expected file contents.
   - **Test B (Single-use consumption / token cap or second-write rejection):** Verify that once a matching `path.write` attempt consumes the token, a second `path.write` to the same path is rejected, AND/OR verify the 64-grant eviction boundary (`maxGeneratedPathGrants` or equivalent constant in `generated_path_write.go`) if not already covered by an existing test (inspect existing tests in `generated_path_write_test.go` first so both new tests add genuinely missing coverage!).

## Verification (Remote `w5090` `lite` lane ONLY — NEVER run `go test` locally!)
Use `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
```bash
export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"
export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
```
Final gate (zero file edits afterward):
1. `go vet ./...` (Linux, in `agents-plugin-tool`)
2. `GOOS=windows go vet ./...` (in `agents-plugin-tool`)
3. `go run ./cmd/ws-toolgen -check -in internal/mcp/toolsot -out internal/mcp/tools_generated.go` (using the repo's exact `-in`/`-out` flags)
4. `go test -race -count=1 -run 'TestGeneratedPath|TestPathGenerate|TestPathWrite|TestListedToolSchemasFitByteCap|TestToolCatalog|TestToolGolden|TestToolSurface|TestDoc' ./internal/mcp`

## Commit & Reporting Rules
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment` on branch `impl/develop/fix-path-generate-prose-and-write-token-tests`.
- Commit the unchanged plan file (`ai-docs/.plans/2026-12/09-2121-delegate.md`) and your changes with `## AI Context` and **NO `Co-Authored-By` trailer**.
- Keep working tree clean; zero file edits after the final gate.
- Report exact commit SHA, `path.generate` byte count, summary of the 2 added regression tests, verbatim final gate output, and any `dogfood_surprises:`.
