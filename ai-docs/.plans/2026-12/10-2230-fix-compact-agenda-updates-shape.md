# Plan: Fix `ws/compact` `agenda_updates` Plain-Value vs Catalog-Type Mismatch (Dogfood Surprise)

## Context
During Review Sweep #122 dogfooding, callers using `ws/do` saw the TypeScript catalog signature:
`function compact(args?: { agenda_updates?: Record<string, unknown>; resume?: boolean; target?: string }): Record<string, unknown>;`
and passed plain values in `agenda_updates` (e.g., `{ my_key: { status: "done" } }` or `{ my_key: "text" }`), only for the handler in `agents-plugin-tool/internal/mcp/compaction.go:264-267` to reject them unless wrapped in `{ value, merge? }`.

## Required Manuals
Read before editing:
- `ai-docs/manuals/ws-mcp.md` (covers `agents-plugin-tool/internal/mcp/`)
- `ai-docs/manuals/testing.md` (covers Go tests)
- `ai-docs/manuals/release-compatibility.md` (cross-version MCP surface — keep strictly T0)

## Authorized Scope & Changes
1. Read `agents-plugin-tool/internal/mcp/compaction.go` (around lines 240-380), `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` (around lines 50-70), `agents-plugin-tool/internal/mcp/tool_catalog.go` (around lines 240-260), and all existing `agenda_updates` tests in `agents-plugin-tool/internal/mcp/`.
2. Check what `agenda.set` and the agenda store accept for entry values (object vs arbitrary JSON), and inspect any existing tests asserting `agenda_updates` validation errors.
3. Make `ws/compact` `agenda_updates` ergonomic and consistent (strictly T0):
   - Preserve `null` (clear key) and `{ value, merge? }` (explicit wrapper with optional `merge: boolean`) behavior 100% unchanged.
   - For a non-null entry that is NOT an explicit `{ value, merge? }` wrapper:
     - Accept plain objects (e.g. `{ foo: "bar" }`, without `"value"`/`"merge"` wrapper shape) — and plain scalars if the underlying agenda store accepts them, or wrap/coerce cleanly per the store's contract — as replacement (`merge: false`) updates instead of failing with a wrapper error.
     - Keep explicit invalid wrapper forms (e.g., `{ value: ..., merge: "not-a-bool" }` or `{ merge: true }` without `value`) failing cleanly with clear diagnostics.
   - Update `toolsot/01_core.d.ts` comment/type if needed so the `ws/do` catalog accurately reflects accepted shapes, and if `.d.ts` is edited, regenerate via `ws-toolgen` and verify `TestToolsGeneratedFreshness` and `TestToolsGoldenParity` pass cleanly (do not change existing callers' wire shape).
4. Add/update unit tests in `agents-plugin-tool/internal/mcp/` covering:
   - `null` clear
   - `{ value: ..., merge: true/false }` wrapper
   - plain object value (and scalar if supported) accepted as replacement
   - malformed wrapper (e.g. non-boolean `merge`) still rejected

## Constraints
- Work ONLY in worktree `/Users/kang-sw/.ws-worktrees/devenv/blatantly-ceramics-stimulate` on branch `impl/develop/fix-compact-agenda-updates-shape`.
- Compatibility tier: T0 (backward-compatible widening of `agenda_updates` input handling).
- `ws/exec.locked` has NO `lane` parameter — omit `lane`. Use `ws/exec.shell` for fast targeted `go test -race -run ...` and `go vet`; strip `WS_*` and `WERKSCHAFT_*` on Go tests.
- Commit cleanly on `impl/develop/fix-compact-agenda-updates-shape` with `ws/git.commit` and a clear `## AI Context`. Do NOT commit the plan file, do NOT merge into `develop`, and do NOT release the worktree.

## Verification
- Targeted `go test -race -v ./internal/mcp -run 'TestCompact|TestAgenda|TestToolsGeneratedFreshness|TestToolsGoldenParity|TestToolCatalog'` and `go vet ./internal/mcp/...` (with `WS_*`/`WERKSCHAFT_*` stripped).
- Report commit SHA, changed files, and exact test results.
