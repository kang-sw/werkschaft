# Tier 2 `<tool-catalog>` Compact Brief Index Hotfix (v0.55.4)

- **Branch:** `impl/develop/tier2-catalog-brief-hotfix`
- **Base commit:** `6c3dab43a617beedaa3b275b0c9a6050fd6a9077` (`develop`)
- **Cherry-pick target:** `release/0.55.4 @ 2d4955ea77` (Main Lead reserved slot)
- **Compatibility tier:** T0 (prompt-only `<tool-catalog>` discoverability addition; no MCP wire, argument, or store-format change)

## Problem

`<tool-catalog>` in `agents-plugin-tool/internal/mcp/code_mode_catalog.go` currently renders only Tier 1 (`ToolTierCore`) TypeScript signatures and prints `"Use ws/doc for Tier 2 tools and full parameter docs; use ws/do to execute scripts."` without listing ANY visible Tier 2 tool names or briefs. As a result, lazy-loaded Tier 2 tools (such as `session.call_user`, `session.register_user_command`, `path.generate`, `api.list`, `rationale.query`, `whiteboard.load`, `cron`, `companion.*`, `config.get/list/tune`) are completely invisible to agents unless hardcoded by name in a playbook.

## Scope & Design Constraints

1. **Keep the commit self-contained and surgical (T0)** so it merges cleanly to `develop` AND cherry-picks cleanly onto frozen `release/0.55.4 @ 2d4955ea77`:
   - Inspect `git diff 2d4955ea77..HEAD -- agents-plugin-tool/internal/mcp/code_mode_catalog.go agents-plugin-tool/internal/mcp/tool_catalog.go` before editing.
   - Do **NOT** modify `tools_generated.go` or `tools_golden.json` (Main Lead's Track 1 is touching `tools_golden.json`).
2. **Pre-edit manuals:** Read `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
3. **Render a compact, deterministic Tier 2 brief index inside `<tool-catalog>`:**
   - Keep the existing Tier 1 TypeScript `declare namespace ws { ... }` block and Rig Studio / explicit Tier 1 exceptions untouched.
   - Immediately after the Tier 1 TypeScript block (before `</tool-catalog>`), emit a compact Tier 2 (`ToolTierOnDemand`) index covering ONLY `visible` Tier 2 tools that were **not** already emitted in the Tier 1 TypeScript block.
   - Format: compact, human- and model-scannable, sorted deterministically, showing each tool's name and its existing `@brief` (no full parameter signatures — full parameter docs remain on-demand via `ws/doc({ tool: "..." })`). Use the exact naming convention consistent with `code_mode_catalog.go` / `ws/doc` so an agent can immediately inspect via `ws/doc` and call via `ws.*`.
   - Omit the Tier 2 section cleanly when a session has zero remaining visible Tier 2 tools.
   - Ensure `surface_hash` behavior remains deterministic and reflects visible Tier 2 changes cleanly (check existing `surface_hash` tests).
   - Check if any existing prompt-budget / size tests in `internal/mcp` or `internal/wsagent` need adjustment or have ceilings; report exact byte additions for both a lead session (~52 visible Tier 2 tools) and a restricted worker session.
4. **Add focused unit tests:**
   - Lead session `<tool-catalog>` includes visible Tier 2 tool names and briefs (e.g., `session_call_user` / `path_generate` / `api_list` / `whiteboard_load` / `rationale_query`) WITHOUT full parameter signatures.
   - Restricted/read-only worker `<tool-catalog>` includes ONLY its visible Tier 2 tools and does NOT leak lead-only or write-only Tier 2 tools.
   - No duplicate entries for tools already promoted into the Tier 1 TypeScript block (e.g., `whiteboard_update` or Rig Studio promoted tools).
   - Zero visible Tier 2 tools omits the Tier 2 section cleanly.

## Verification Requirements (Main Lead Checklist)

1. Strip ALL `WS_*` environment variables before running Go tests (`env -i` or stripping every `WS_*` var while keeping `PATH`/`HOME`/`GOPATH`/`GOCACHE`/`TMPDIR`).
2. Run affected `internal/mcp` and `internal/wsagent` catalog/doc/golden/prompt tests with `-race` using dedicated lock lane `tier2` (do not block `default` or `stage2`).
3. Run `GOOS=windows GOARCH=amd64 go vet ./...`.
4. Verify:
   - LF-only line endings on touched files,
   - every touched file `<= 40,960` bytes (or report if a pre-existing file already exceeds it and avoid growing it past thresholds),
   - zero new `time.Sleep` / `time.After`,
   - `git diff --check` clean.
5. Dry-verify clean applicability onto `release/0.55.4 @ 2d4955ea77` (read-only check via `git merge-tree` or `git show` / temp patch check — NEVER run raw `git worktree add`).
6. Commit cleanly via `ws/git.commit` on `impl/develop/tier2-catalog-brief-hotfix` with thorough `## AI Context`, and report commit SHA, base SHA, measured lead/worker byte deltas, and full verification results.
