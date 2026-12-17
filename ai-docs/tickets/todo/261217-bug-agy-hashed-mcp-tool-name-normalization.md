---
title: AGY 해시 별칭(mcp_ws_<8hex>_*) 툴 이름 표시·페어링·분류 및 트래커 매처 정규화
related:
  261214-feat-agy-acp-single-process-multiplexer: surfaced-during-live-rollout
---

# Normalize AGY Hashed-Alias ws MCP Tool Names Across Dashboard Surfaces and Backend Matcher

## Background

The daemon always registers the attached `ws` MCP server under the literal server name `ws` (`ReservedMCPServer = "ws"` in `agents-plugin-tool/internal/wsagent/profile.go:54-56`, wired in `acp_process.go:265-274`) for both 1:1 and multiplexed shard sessions. However, `agy` 1.5.30+ emits an internal per-session alias `ws_<8 lowercase hex>` (e.g. `mcp_ws_e9b3c778_do`, `mcp_ws_e9b3c778_tracker_update`) for lazy MCP tool calls — previously observed and accepted in the multiplexer live-gate test (`agents-plugin-tool/internal/acpshard/lead_live_test.go:126-142` and `261214-feat-agy-acp-single-process-multiplexer` Phase 2 Result).

Current normalization has five pre-existing gaps:
1. Dashboard tool display `toolName()` (`agents-plugin-tool/internal/wsdashboard/page_format.go:218-228`) only strips Claude-style double-underscore `mcp__<server>__` prefixes, leaving AGY single-underscore `mcp_ws_*` and `mcp_ws_<8hex>_*` names raw in `.au-tool` rows.
2. Conversation summary/category helpers (`callSumi`, `toolFamilyCategory` in `agents-plugin-tool/internal/wsdashboard/conversation_flat.go:12-15, 58-77, 205-216`) miss AGY single-underscore and hashed-alias forms, breaking category dots and short labels.
3. Frontend call-result pairing (`pairedToolKind` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:217-235`) strips single-underscore `mcp_ws_` without tolerating an optional `_[0-9a-f]{8}` alias, breaking whiteboard/mail pairing for aliased AGY rows.
4. Frontend motion classification (`classifyTool` in `agents-plugin-tool/frontend/src/conv-motion/core.ts:80-98`) similarly omits optional `_[0-9a-f]{8}` alias tolerance.
5. Backend matcher `agyMCPToolNameMatches` (`agents-plugin-tool/internal/wsagent/agy_dialect.go:303-307`) matches only literal `mcp_<server>_<tool>`, causing tracker-write completion detection (`acp_mapper_turn.go:322`) to miss `mcp_ws_<8hex>_tracker_update`.

## Decisions

- **(5468)=a (Owner 2026-12-17):** Fix all five surfaces (display `toolName`, flat summary/category `callSumi` + `toolFamilyCategory`, frontend `pairedToolKind`, frontend `classifyTool`, and backend `agyMCPToolNameMatches`) together in one bounded bug ticket, while keeping raw tool names untouched in persisted data and HTML `title` hover tooltips.
  - **Rejected:** Deferring to a later dogfood batch (`(5468)=b`); rewriting raw tool names on ingestion (would destroy raw audit identity and hover tooltips).

## Constraints

- **No ingestion/storage mutation:** Persist `u.Name` verbatim in `acp_mapper_turn.go` / `wslive.ToolBatch` and keep `Name: c.Name` in the HTML `title="{{.Name}}"` tooltip (`dashboard.tmpl:518`). Normalize only at display, pairing, classification, and matcher boundaries.
- **Exact alias grammar:** Accept an optional `_[0-9a-f]{8}` (exactly 8 lowercase hexadecimal characters) immediately after the server prefix (`ws` / `wsflow` in dashboard/frontend helpers; `<server>` in `agyMCPToolNameMatches`), matching `isAllowedLeadMCPServerName` (`agents-plugin-tool/internal/acpshard/lead_live_test.go:126-142`). Reject malformed lengths, uppercase hex, or arbitrary underscore segments so unrelated tool names are never stripped.
- **Compatibility tier:** T0 transparent (pure display/classification/matcher fix; zero MCP, wire, config, or persisted-store format changes).
- **Out of scope:** `ReservedMCPServer` registration (`"ws"` remains literal), `wslive.NativeAgyPrefix` native-row rendering, and companion-messenger surfaces.
- **Manuals & verification gates:** Follow `ai-docs/manuals/frontend-authoring.md` (rebuild `frontend/build.mjs` and regenerate package assets via `scripts/generate-package-assets.py`), `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md`.

## Phases

### Phase 1: Normalize AGY single-underscore and hashed-alias ws MCP tool names across dashboard surfaces and backend matcher

Update the five normalization/matching sites so both unaliased AGY (`mcp_ws_<tool>`, `mcp_wsflow_<tool>`) and 8-hex aliased AGY (`mcp_ws_<8hex>_<tool>`, `mcp_wsflow_<8hex>_<tool>`) names behave identically to Claude `mcp__ws__<tool>` rows:

1. **Dashboard display (`agents-plugin-tool/internal/wsdashboard/page_format.go`):** Extend `toolName()` to strip `^mcp_ws(?:flow)?(?:_[0-9a-f]{8})?_` in addition to existing `mcp__<server>__` handling, keeping `Name` raw for `title` hover tooltips.
2. **Flat summary & category (`agents-plugin-tool/internal/wsdashboard/conversation_flat.go`):** Update `callSumi` and `toolFamilyCategory` prefix handling so AGY literal and 8-hex aliased `ws`/`wsflow` tool names resolve to the same stripped names and category dots as Claude/Codex rows.
3. **Frontend call-result pairing (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`):** Update `pairedToolKind` to tolerate an optional `_[0-9a-f]{8}` segment after `mcp_ws` / `mcp_wsflow`.
4. **Frontend motion classification (`agents-plugin-tool/frontend/src/conv-motion/core.ts`):** Update `classifyTool` to tolerate an optional `_[0-9a-f]{8}` segment after `mcp_ws` / `mcp_wsflow`, and rebuild committed frontend/package assets (`node frontend/build.mjs`, `scripts/generate-package-assets.py`).
5. **Backend AGY matcher (`agents-plugin-tool/internal/wsagent/agy_dialect.go`):** Update `agyMCPToolNameMatches(actual, server, tool)` to accept both `mcp_<server>_<sanitized>` and `mcp_<server>_<8 lowercase hex>_<sanitized>` so `acp_mapper_turn.go:322` (and any other callers) recognize aliased tracker-write calls such as `mcp_ws_<8hex>_tracker_update`.

Note: `isDoName` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js:566-570`) already tolerates `mcp_<srv>_do` including aliases; leave logic unchanged unless tests uncover a gap.

**Verification:**
- Go unit tests in `internal/wsdashboard` covering `toolName`, `callSumi`, and `toolFamilyCategory` across `mcp__ws__do`, `mcp_ws_do`, `mcp_ws_e9b3c778_do`, `mcp_wsflow_e9b3c778_whiteboard_update`, negative non-hex/wrong-length/other-server cases (`mcp_ws_nothex99_do`, `mcp_ws_e9b3c77_do`, `mcp_ws_E9B3C778_do`, `mcp_other_e9b3c778_do`), and asserting raw `Name` preservation vs stripped `ShortName`.
- Go unit tests in `internal/wsagent` covering `agyMCPToolNameMatches` and `acp_mapper_turn` tracker-write detection for literal `mcp_ws_tracker_update`, aliased `mcp_ws_e9b3c778_tracker_update`, and negative 7-hex / 9-hex / uppercase-hex / wrong-server inputs.
- Frontend verification (`node frontend/build.mjs`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract ./internal/wsdashboard ./internal/wsagent` via remote `w5090`) covering `classifyTool` and `pairedToolKind` with literal, aliased, and negative cases.
