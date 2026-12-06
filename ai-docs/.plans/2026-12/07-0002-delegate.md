# Delegate Plan: `ws/do` Omit Trace on Clean Success + Optional `trace?: boolean` (T0)

## Context & Goal
Owner approved `(2677)=a` on topic `ws-doc-output-redundancy-and-returns` (T0 backward-compatible optimization):
Currently `ws/do` unconditionally appends a `--- trace (...) ---` block (up to ~512B preview per tool call) even on clean successful scripts that explicitly `return` a value, duplicating payload tokens on every call.

Change `ws/do` output formatting and input schema so that:
1. **Omit `--- trace ---` on clean success**: when a `ws/do` script succeeds cleanly (no error, no cleanup/teardown notices or warnings, and an explicit non-`undefined` return value) AND `trace` is not requested (`false` / omitted), omit the `--- trace ---` section completely.
2. **Preserve `--- trace ---` in all diagnostic cases**: always emit the full `--- trace ---` block when ANY of the following holds:
   - `trace: true` is explicitly passed by the caller, OR
   - an error occurred (validation, runtime, tool call error, timeout, etc.), OR
   - cleanup / teardown / warning / diagnostic metadata is present (inspect `internal/wsdo/format.go` and `internal/mcp/do_tool.go` for every signal that carries diagnostic value), OR
   - the script's result is `undefined` (no `return` statement or `return undefined`). Note: explicit falsy JSON values (`null`, `false`, `0`, `""`, `[]`, `{}`) ARE returned values, not `undefined` — verify how `wsdo` represents `HasValue`/`Undefined` vs `nil` so `return null` does NOT falsely trigger `undefined`!
3. **Add optional `trace?: boolean` parameter (T0)**:
   - Update `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` (and any other SoT / description for `ws/do`) to declare optional `trace?: boolean`.
   - Run the repository's exact codegen (`go generate` / toolsot generator) to update `tools_generated.go` (and any generated artifacts) cleanly with zero manual edits to generated files.
   - Verify `ws/doc` and MCP `tools/list` schema expose `trace?: boolean` accurately and remain T0 compatible (old callers omitting `trace` continue working identically; new callers passing `trace: true` receive the trace).

## Mandatory Pre-Edit Reading
Read before editing any files:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`
- `agents-plugin-tool/internal/wsdo/format.go` (and adjacent `internal/wsdo/*.go` files to understand `Result`, `Undefined`, `Cleanup`, `Error`, `Trace`)
- `agents-plugin-tool/internal/mcp/do_tool.go`
- `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` and the toolsot generator / test files.

## Boundaries & Constraints
- Branch: `impl/develop/ws-do-omit-trace-on-success` (based on `develop @ bd96ee846`).
- Do NOT touch unrelated files, do NOT merge, do NOT push.
- Commit cleanly via `ws/git.commit` with `## AI Context` (and leave the working tree clean).
- Do NOT break existing `ws/do` error formatting, cleanup formatting, or return-value serialization.
- Ensure any `ws/do` tool description / catalog text updates stay concise, accurate, and compliant with `shipped-surface-boundary.md`.

## Verification Checklist
1. `cd agents-plugin-tool && go test -race ./internal/wsdo/... ./internal/mcp/...` (check every test in `wsdo` and `mcp` — update tests that previously asserted trace on clean non-`undefined` success, and add dedicated tests for all 5 cases: clean non-`undefined` return incl. `null`/`false`/`0`/`""`, `trace: true`, `undefined`/no-return, error path, cleanup/warning path, plus schema/codegen sync tests).
2. Verify codegen cleanliness (re-running generator produces zero diff; `toolsot` tests pass).
3. `cd agents-plugin-tool && GOOS=windows go vet ./internal/wsdo/... ./internal/mcp/...`
4. `git diff --check` and clean `git status` after committing via `ws/git.commit`.
