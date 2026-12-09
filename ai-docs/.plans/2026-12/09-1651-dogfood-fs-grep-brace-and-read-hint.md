# Delegate Plan: Fix `fs.grep`/`fs.list` Brace Glob & Add `fs.read` 512B Cut Remedy Hint (T0)

## Goal & Compatibility Tier
Implement two small, additive **T0** dogfood improvements in `agents-plugin-tool/internal/mcp/` on branch `impl/develop/dogfood-fs-grep-brace-and-read-hint` (owner decision `(35)=a`):

1. **Unify `fs.grep` and `fs.list` basename glob matching with brace-aware `fsPathPattern(pattern, true)`** so single-level brace alternation globs like `{a.go,b.go}` actually match files (matching `fs.glob`) and malformed glob patterns return an explicit validation error instead of silently returning `no matches.` / `no entries.`.
2. **Add a 1-line `format: "json"` remedy hint in `fsRead` text mode when any line is truncated at `fsLineBytes = 512`**, keeping `fsLineBytes = 512`, `fsResultBudget = 4096`, and the pinned `…[line cut at %d of %d bytes]` marker completely unchanged.

Compatibility tier: **T0 transparent** (additive glob syntax matching existing `fs.glob` brace contract; additive text-mode hint line; no breaking schema/wire changes).

## Required Manuals (Read Before Editing)
Per `AGENTS.md` `### Implementation Conventions` for `agents-plugin-tool/internal/mcp/`:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`
- `ai-docs/manuals/testing.md`

## Detailed Requirements

### 1. Brace-Aware Basename Glob Matching (`agents-plugin-tool/internal/mcp/server_fs.go` & `fs_gitignore.go`)
- Inspect `server_fs.go:110-115` (pre-flight glob validation), `server_fs.go:536-543` (`fsGlobMatch`), `server_fs.go:664,855,936,1289` (grep/list filter call sites), and `fs_gitignore.go:15-136` (`fsPathPattern`).
- Currently `fsGlobMatch` uses `filepath.Match` and discards errors, so `{a.go,b.go}` treats `{`, `,`, `}` as literal characters and silently filters out every file.
- Compile and validate `glob` for `fs.grep` and `fs.list` using `fsPathPattern(pattern, true)` (or a shared compiled basename-glob helper built on `fsPathPattern(pattern, true)`).
  - **Performance (`performance.md`):** Compile the glob pattern **once** before walking directories rather than recompiling per file entry.
  - **Basename semantics:** Keep existing basename-only semantics (preserve valid `*`, `?`, `[...]`, escapes; check whether `filepath.Match` vs `fsPathPattern` has any basename edge case like `\` or `/` and preserve existing `server_fs_test.go:192-218` and `:256-259` expectations).
  - **Malformed patterns:** Invalid brace patterns (e.g. `{one}`, `{a,{b,c}}`, unclosed `{`) or invalid character classes (`[`) MUST fail pre-flight validation with a clear error message instead of silently matching zero files.
  - Ensure both legacy and advanced `fs.grep` paths as well as `fs.list` use the unified matcher.

### 2. Schema Description & Generated Assets (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`)
- Update `fs.grep`'s `glob` parameter description (`toolsot/02_execution.d.ts:308-309`) and `fs.list`'s `glob` parameter description (`:375`) concisely to note single-level `{a,b}` brace alternation support (matching `fs.glob` `:340`), keeping descriptions terse so `code_mode_test.go` schema byte caps stay well under budget.
- Regenerate `agents-plugin-tool/internal/mcp/tools_generated.go` via `go generate ./internal/mcp` and update `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` (only if hashes/golden tests require it; verify with `tool_golden_test.go`, `doc_return_shape_test.go`, and `code_mode_test.go`).

### 3. `fs.read` Text-Mode 512B Cut Remedy Hint (`agents-plugin-tool/internal/mcp/server_fs.go`)
- Do **NOT** change `fsLineBytes = 512`, `fsResultBudget = 4096`, `fsCutLine`'s `…[line cut at %d of %d bytes]` marker, or `internal/wsdashboard/composer_exec.go`.
- In `fsRead` (text mode, around `server_fs.go:512`), track whether any returned line was actually truncated by `fsCutLine` (or exceeded `fsLineBytes`).
- When at least one line was truncated, append a concise 1-line remedy note at the end of the text response mirroring the existing remedy style (`server_fs.go:1403`), telling the caller that `format: "json"` (with `max_bytes`) returns full lines without the 512-byte cut.
- When NO line was truncated, output MUST remain unchanged (no hint added).

### 4. Tests
Add focused regression tests in `agents-plugin-tool/internal/mcp/server_fs_test.go` (and `server_fs_search_test.go` if applicable):
- `fs.grep` (default and advanced paths) and `fs.list` with `{a.go,b.go}` brace alternation matching multiple named files.
- `fs.grep` and `fs.list` rejecting malformed brace globs (`{one}`, `{a,{b,c}}`, unclosed `{`) with an explicit error (not `no matches.` / `no entries.`).
- `fs.read` text mode including the `format: "json"` remedy hint when a line > 512 bytes is cut, and omitting it when all lines fit within 512 bytes.
- Existing `server_fs_test.go:157-161` (`512` marker), `tool_golden_test.go`, `doc_return_shape_test.go`, `code_mode_test.go`, and `fs_gitignore_test.go` all pass.

## Verification Rules (MANDATORY)
- **NEVER run `go test` locally** (Windows V3 antivirus rule). Run all Go generation, `go vet`, and `go test` on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite" | "parallel", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", ...)`.
  - Prepend `export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH` inside `cmd`.
  - When running `go generate ./internal/mcp` or golden regeneration on `w5090`, pass `fetch_paths` for modified generated/testdata files so they are fetched cleanly back into this worktree, then verify `git status` and re-run tests after syncing.
- Run targeted verification first on `lane: "lite"` (`go test ./internal/mcp -run "TestFS|TestServerFS|TestGitignore|TestToolGolden|TestDocReturnShape|TestCodeMode"`), then run broader final gate (`go test -short -race ./internal/mcp -run "TestFS|TestServerFS|TestGitignore|TestToolGolden|TestDocReturnShape|TestCodeMode"` and `GOOS=windows go vet ./internal/mcp`).
- Commit cleanly on `impl/develop/dogfood-fs-grep-brace-and-read-hint` via `ws/git.commit` with `expected_branch: "impl/develop/dogfood-fs-grep-brace-and-read-hint"` and `## AI Context` explaining the T0 compatibility rationale and verification results.
- **No `Co-Authored-By` trailer** on non-Claude commits. Keep unrelated/untracked files out of the commit.

## Return Boundary
Return a structured `delegate-report` (`status`, `result`, `commit`, `verification`, `omitted`, `dogfood_surprises`). Do NOT merge to `develop` or release the worktree — the lead handles review, integration, and worktree release.
