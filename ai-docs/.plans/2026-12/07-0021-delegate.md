# Delegate Plan: Decouple Hosted Claude from Legacy `claude.compaction_advisory_*` Keys (Use Unified `compaction.lead_advisory`, T0)

## Context & Goal
Owner approved `(2700)=a` on topic `claude-hosted-compaction-advisory`:
Currently, among all 5 hosted harnesses (Claude, Codex, Agy, Werk, Pi RPC), **only** `ClaudeCatalog` (`agents-plugin-tool/internal/wsagent/catalog.go:396-397`) binds two legacy Claude-mod adapter keys:
- `LegacyAdvisory: "claude.compaction_advisory_percent"`
- `AdvisoryEnabled: "claude.compaction_advisory_enabled"` (whose manifest default is `false`)

This causes two unwanted effects in hosted Claude sessions:
1. Any explicitly stored `claude.compaction_advisory_percent` (e.g. in `global` or `project`) overrides lower-layer/default unified `compaction.lead_advisory` and surfaces `claude.compaction_advisory_percent` as the provenance badge.
2. `claude.compaction_advisory_enabled` (default `false`) gates hosted Claude lead advisories and milestones, silently disabling them unless explicitly flipped on — whereas Codex, Agy, Werk, and Pi RPC all use `compaction.lead_advisory` (`70%|200k` / `.claude` override) directly without any legacy enable gate.

## Required Changes (T0 Surgical Fix)
1. **Decouple hosted Claude descriptor (`agents-plugin-tool/internal/wsagent/catalog.go:396-397`):**
   - Clear `LegacyAdvisory` and `AdvisoryEnabled` on `ClaudeCatalog` (matching Codex, Agy, Werk, and Pi RPC).
   - Check ALL callers/consumers of `LegacyAdvisory` and `AdvisoryEnabled` across `agents-plugin-tool/internal/wsagent/`, `internal/mcp/`, `internal/wsconfigservice/`, `internal/wsconfig/`, and `internal/wsdashboard/` to verify:
     - Hosted Claude runner (`wsagent/compaction.go:660,669`), MCP config resolution (`mcp/compaction.go:137,145`), and Dashboard Settings provenance (`mcp/dashboard_settings_config.go:62`, `wsconfigservice/snapshot.go:274`) all cleanly resolve unified `compaction.lead_advisory` (and `compaction.lead_advisory.claude` when set) with zero legacy `claude.compaction_advisory_percent` fallback or `claude.compaction_advisory_enabled` gate!
     - Check whether `mcp/compaction.go:34,44` (legacy-key tune invalidation) or any other place has dead/contradictory assumptions and clean up safely if appropriate without breaking standalone Claude key storage or tune API.
2. **Strictly preserve standalone Claude Code hooks (T0):**
   - Do **NOT** delete, rename, or alter the `claude.compaction_advisory_percent` / `claude.compaction_advisory_enabled` declarations in `agents-plugin-wsflow/config-manifest.json` (or packaged mirror) or standalone hook readers in `agents-plugin-wsflow/hooks/claude-mod/`!
   - Do **NOT** migrate, overwrite, or delete user config bytes (keeps strict T0 compatibility per `ai-docs/manuals/release-compatibility.md`).
3. **Update existing tests & add focused regression tests:**
   - Update any existing tests in `internal/wsagent/`, `internal/mcp/`, `internal/wsconfigservice/`, or `internal/wsdashboard/` that previously asserted hosted Claude falling back to `claude.compaction_advisory_percent` or being gated by `claude.compaction_advisory_enabled`.
   - Add dedicated regression tests proving:
     1. An explicitly stored `claude.compaction_advisory_percent` (at `global` or `project` layer) does **NOT** override unified `compaction.lead_advisory` (builtin or explicit) for hosted Claude in runner (`wsagent`), MCP resolution (`mcp`), and dashboard settings provenance (`wsconfigservice` / `mcp`).
     2. Hosted Claude lead advisories/milestones are **enabled** even when `claude.compaction_advisory_enabled` is `false` or unset (matching Codex/Agy/Werk/Pi).
     3. `compaction.lead_advisory.claude` still overrides `compaction.lead_advisory` normally across layers (`session > project > repo > global > builtin`).
     4. Standalone `claude-mod` hook readers/tests (if present in repo tests) remain intact and passing.

## Mandatory Pre-Edit Reading
Read before editing:
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/ws-mcp.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`
- `agents-plugin-tool/internal/wsagent/catalog.go`, `agents-plugin-tool/internal/wsagent/compaction.go`, `agents-plugin-tool/internal/mcp/compaction.go`, `agents-plugin-tool/internal/mcp/dashboard_settings_config.go`, `agents-plugin-tool/internal/wsconfigservice/snapshot.go`.

## Verification Checklist
1. `cd agents-plugin-tool && go test -race ./internal/wsagent/... ./internal/wsconfig/... ./internal/wsconfigservice/...`
2. `cd agents-plugin-tool && go test -race -run "Test.*Compact|Test.*Advisory|Test.*Config|Test.*Settings" ./internal/mcp/... ./internal/wsdashboard/...`
3. `cd agents-plugin-tool && GOOS=windows go vet ./internal/wsagent/... ./internal/wsconfig/... ./internal/wsconfigservice/... ./internal/mcp/... ./internal/wsdashboard/...`
4. `git diff --check` and clean `git status` after committing via `ws/git.commit` on `impl/develop/claude-hosted-unified-lead-advisory` (do NOT merge or push).
