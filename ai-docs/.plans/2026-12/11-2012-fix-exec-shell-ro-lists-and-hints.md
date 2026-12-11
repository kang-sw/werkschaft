# Plan: Fix `ws/exec.shell` read-only list syntax & refusal diagnostics ((3045)=a)

## Outcome
Improve `ws/exec.shell` read-only policy in `agents-plugin-tool/internal/execjob/` per Owner decision `(3045)=a` (T0 compatible):
1. **Allow `;` and POSIX command newlines (`\n`) as read-only command-list separators** using the exact same per-segment parse/allowlist/executable-resolution/quoted-argv reconstruction pipeline already used for `|`, `&&`, and `||` (see `49bfe610628`).
2. **Replace misleading write-tone refusal framing** for read-only syntax/grammar refusals (such as unquoted globs `*`, `?`, `[` or unsupported control operators/redirections) so diagnostics accurately name the unsupported read-only syntax and suggest concrete fixes (quote tool-native patterns like `rg -g '*.go'`, or split into separate calls) instead of implying the caller requested a write/mutation.

## Invariants & Security Boundaries (MUST PRESERVE)
- **Checked argv == launched argv:** NEVER launch unchecked original shell text; every segment must be parsed, allowlisted, executable-resolved, and reconstructed with quoted arguments.
- **Unquoted globs (`*`, `?`, `[`) MUST remain refused.** Do NOT expand globs or silently convert unquoted globs to literal strings.
- **Keep existing rejections intact:** background `&`, `|&`, empty/dangling segments (e.g., leading/trailing `;`, `;;`, empty newline-only lists, `; &&`, etc.), unsupported redirections (only `2>&1`, `>/dev/null`, `2>/dev/null` remain allowed), and Windows MSYS control-character refusal (`readonly_policy.go` Windows path).
- **Trailing/leading whitespace & comment handling:** preserve existing trim behavior; ensure trailing `;` or trailing/multiple newlines either follow standard shell safety cleanly (no empty/malformed segment bypass) and verify edge cases in tests.
- **Cross-version / shipped-surface safety:** T0 transparent change. Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md` before editing.

## Target Files
- `agents-plugin-tool/internal/execjob/readonly_policy.go`
- `agents-plugin-tool/internal/execjob/readonly_policy_test.go` (and any sibling test in `agents-plugin-tool/internal/execjob/` or `agents-plugin-tool/internal/mcp/` that asserts exact read-only refusal strings)

## Verification
- Run `go vet ./internal/execjob/... ./internal/mcp/...` (fast check).
- Run `go test -race ./internal/execjob/...` via `ws/exec.locked` (without `lane`; prepend `export PATH=/opt/homebrew/bin:$PATH` if `go` is not on default PATH) and targeted `go test ./internal/mcp/... -run <relevant>` if any MCP tests assert refusal strings.
- Ensure cross-OS build cleanliness (`GOOS=windows go vet ./internal/execjob/...`).
- Commit cleanly on `impl/develop/fix-exec-shell-ro-lists-and-hints` (including this plan file unchanged) and report commit SHA, changed files, test output, and any `dogfood_surprises:`.
