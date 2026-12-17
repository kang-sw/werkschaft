---
title: AGY 해시 별칭(mcp_ws_<8hex>_*) 툴 이름 표시·페어링·분류 및 트래커 매처 정규화
related:
  261214-feat-agy-acp-single-process-multiplexer: surfaced-during-live-rollout
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c7af0612d78f2faa
sage-review-completeness-reviewed: c7af0612d78f2faa
completed: 2026-12-17
---

# Normalize AGY Hashed-Alias ws MCP Tool Names Across Dashboard Surfaces and Backend Matcher

## Background

The daemon always registers the attached `ws` MCP server under the literal server name `ws` (`ReservedMCPServer = "ws"` in `agents-plugin-tool/internal/wsagent/profile.go:54-56`, wired in `acp_process.go:265-274`) for both 1:1 and multiplexed shard sessions. However, AGY 1.5.30 has been observed reporting an internal per-session alias `ws_<8 lowercase hex>` in permission metadata despite both sessions registering `ws`; the multiplexer live-gate test permits that precise alias only for the synthetic empty-argument `identify` call (`agents-plugin-tool/internal/acpshard/lead_live_test.go:126-142, 156-187`; `261214-feat-agy-acp-single-process-multiplexer` Phase 2 Result). Hashed-alias tool names such as `mcp_ws_<8hex>_do` and `mcp_ws_<8hex>_tracker_update` are the forms this ticket normalizes.

Current normalization has five pre-existing gaps:
1. Dashboard tool display `toolName()` (`agents-plugin-tool/internal/wsdashboard/page_format.go:218-228`) only strips Claude-style double-underscore `mcp__<server>__` prefixes, leaving AGY single-underscore `mcp_ws_*` and `mcp_ws_<8hex>_*` names raw in `.au-tool` rows.
2. Conversation summary/category helpers (`callSumi`, `toolFamilyCategory` in `agents-plugin-tool/internal/wsdashboard/conversation_flat.go:12-14, 58-77, 208-249`) miss AGY single-underscore and hashed-alias forms, breaking category dots and short labels.
3. Frontend call-result pairing (`pairedToolKind` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:217-235`) strips single-underscore `mcp_ws_` without tolerating an optional `_[0-9a-f]{8}` alias, breaking whiteboard/mail pairing for aliased AGY rows.
4. Frontend motion classification (`classifyTool` in `agents-plugin-tool/frontend/src/conv-motion/core.ts:80-98`) similarly omits optional `_[0-9a-f]{8}` alias tolerance.
5. Backend matcher `agyMCPToolNameMatches` (`agents-plugin-tool/internal/wsagent/agy_dialect.go:303-307`) matches only literal `mcp_<server>_<tool>`, causing tracker-write completion detection (`acp_mapper_turn.go:322`) to miss `mcp_ws_<8hex>_tracker_update`.

## Decisions

- **(5484) (auto-confirmed, announced; design autonomous):** Validate alias spelling on the original tool name before any case folding; keep existing case folding for subsequent tool classification. Citation: the exact lowercase-only alias grammar in Constraints excludes uppercase hashes even when classification is case-insensitive.
- **(5485) (auto-confirmed, announced; design autonomous):** Malformed alias segments must survive normalization and must never collapse to a recognized bare tool or activate alias-specific matching; retain existing legacy dotted tracker matching. Citation: the exact alias grammar, Phase 1 optional-prefix regex, and T0 behavior-preservation boundary; existing dotted-name coverage is `TestAgyMapperTrackerWrite` in `agents-plugin-tool/internal/wsagent/agy_test.go:530-551`.

- **(5477) (auto-confirmed, announced; completeness autonomous):** Add an explicit template/render assertion that an aliased tool row keeps the complete raw tool name in its HTML `title` while displaying its normalized `ShortName`. Citation: (5468)=a already requires raw hover-tooltip preservation; helper-only verification does not verify template binding.

- **(5468)=a (Owner 2026-12-17):** Fix all five surfaces (display `toolName`, flat summary/category `callSumi` + `toolFamilyCategory`, frontend `pairedToolKind`, frontend `classifyTool`, and backend `agyMCPToolNameMatches`) together in one bounded bug ticket, while keeping raw tool names untouched in persisted data and HTML `title` hover tooltips.
  - **Rejected:** Deferring to a later dogfood batch (`(5468)=b`); rewriting raw tool names on ingestion (would destroy raw audit identity and hover tooltips).

## Constraints

- **No ingestion/storage mutation:** Persist `u.Name` verbatim in `acp_mapper_turn.go` / `wslive.ToolBatch` and keep `Name: c.Name` in the HTML `title="{{.Name}}"` tooltip (`dashboard.tmpl:518`). Normalize only at display, pairing, classification, and matcher boundaries.
- **Exact alias grammar:** Accept an optional `_[0-9a-f]{8}` (exactly 8 lowercase hexadecimal characters) immediately after the server prefix (`ws` / `wsflow` in dashboard/frontend helpers; `<server>` in `agyMCPToolNameMatches`), matching `isAllowedLeadMCPServerName` (`agents-plugin-tool/internal/acpshard/lead_live_test.go:126-142`). Reject malformed lengths, uppercase hex, or arbitrary underscore segments as aliases. Literal `mcp_ws_` / `mcp_wsflow_` prefix removal may leave such a segment as part of the literal tool suffix (e.g. `mcp_ws_nothex99_do` becomes `nothex99_do`), but must never strip that segment to produce `do` or classify/match it as the aliased `do` tool. Validate alias spelling before any case folding; retain existing case folding only for subsequent classification.
- **Compatibility tier:** T0 transparent (pure display/classification/matcher fix; zero MCP, wire, config, or persisted-store format changes).
- **Out of scope:** `ReservedMCPServer` registration (`"ws"` remains literal), `wslive.NativeAgyPrefix` native-row rendering, and companion-messenger surfaces.
- **Manuals & verification gates:** Follow `ai-docs/manuals/frontend-authoring.md` (rebuild `frontend/build.mjs` and regenerate package assets via `scripts/generate-package-assets.py`), `ai-docs/manuals/testing.md`, and `ai-docs/manuals/performance.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, Phase 2 Result): "AGY sometimes reported ws_<8 lowercase hex> in permission metadata despite both sessions registering ws. The live test permits this precise alias only for the synthetic identify call with empty arguments." — bearing: supports
- 261118-feat-ws-agy-tool-names-and-worker-role (2026-11-18, commit): "agy already namespaces a forwarded MCP tool as mcp_ws_<name>." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/page_format.go, conversation_flat.go, assets/dashboard-conversation.js, frontend/src/conv-motion/core.ts, internal/wsagent/agy_dialect.go |
| scope.surface | cross-module | wsdashboard Go and assets, frontend conv-motion, wsagent matcher |
| scope.new_public_symbol | no | existing toolName, callSumi, toolFamilyCategory, pairedToolKind, classifyTool, agyMCPToolNameMatches |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | internal/wsdashboard and internal/wsagent unit tests, frontend verify |
| complexity.reuse_points | confirmed | existing normalization helpers and isDoName alias tolerance pattern |
| complexity.side_effect_risk | moderate | backend tracker-write completion matcher plus shared display and pairing regexes |
| risk.correctness | moderate | alias grammar must stay exact across five matching sites |
| risk.fit | low | five named existing functions; T0 display/classification/matcher-only change |
| risk.test | moderate | cross-language Go/JS/TS coverage plus regenerated frontend package assets |
| risk.security_or_contract | low | T0 transparent; no MCP, wire, config, or persisted-store format change |

## Phases

### Phase 1: Normalize AGY single-underscore and hashed-alias ws MCP tool names across dashboard surfaces and backend matcher

Update the five normalization/matching sites so both unaliased AGY (`mcp_ws_<tool>`, `mcp_wsflow_<tool>`) and 8-hex aliased AGY (`mcp_ws_<8hex>_<tool>`, `mcp_wsflow_<8hex>_<tool>`) names behave identically to Claude `mcp__ws__<tool>` rows:

1. **Dashboard display (`agents-plugin-tool/internal/wsdashboard/page_format.go`):** Extend `toolName()` to strip `^mcp_ws(?:flow)?(?:_[0-9a-f]{8})?_` in addition to existing `mcp__<server>__` handling, keeping `Name` raw for `title` hover tooltips.
2. **Flat summary & category (`agents-plugin-tool/internal/wsdashboard/conversation_flat.go`):** Update `callSumi` and `toolFamilyCategory` prefix handling so AGY literal and 8-hex aliased `ws`/`wsflow` tool names resolve to the same stripped names and category dots as Claude/Codex rows.
3. **Frontend call-result pairing (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`):** Update `pairedToolKind` to tolerate an optional `_[0-9a-f]{8}` segment after `mcp_ws` / `mcp_wsflow`.
4. **Frontend motion classification (`agents-plugin-tool/frontend/src/conv-motion/core.ts`):** Update `classifyTool` to tolerate an optional `_[0-9a-f]{8}` segment after `mcp_ws` / `mcp_wsflow`, and rebuild committed frontend/package assets (`node frontend/build.mjs`, `scripts/generate-package-assets.py`).
5. **Backend AGY matcher (`agents-plugin-tool/internal/wsagent/agy_dialect.go`):** Update `agyMCPToolNameMatches(actual, server, tool)` to accept both `mcp_<server>_<sanitized>` and `mcp_<server>_<8 lowercase hex>_<sanitized>` so `acp_mapper_turn.go:322` (and any other callers) recognize aliased tracker-write calls such as `mcp_ws_<8hex>_tracker_update`.

Preserve existing legacy dotted tracker-tool matching (`TestAgyMapperTrackerWrite` in `agents-plugin-tool/internal/wsagent/agy_test.go:530-551`) alongside both AGY forms. In `callSumi` / `toolFamilyCategory`, `pairedToolKind`, and `classifyTool`, validate alias grammar against the original name before case folding.

Note: `isDoName` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-window.js:566-570`) already tolerates `mcp_<srv>_do` including aliases; leave logic unchanged unless tests uncover a gap.

**Verification:**
- Go unit tests in `internal/wsdashboard` covering `toolName`, `callSumi`, and `toolFamilyCategory` across `mcp__ws__do`, `mcp_ws_do`, `mcp_ws_e9b3c778_do`, `mcp_wsflow_e9b3c778_whiteboard_update`, negative non-hex/wrong-length/other-server cases (`mcp_ws_nothex99_do`, `mcp_ws_e9b3c77_do`, `mcp_ws_E9B3C778_do`, `mcp_other_e9b3c778_do`), and asserting raw `Name` preservation vs stripped `ShortName`.
- Across Go/JS/TS normalization and classification tests, malformed hash segments remain present after literal-prefix handling and never become recognized bare tools; test uppercase hashes on the original spelling before case folding. Retain regression coverage for legacy dotted tracker-tool names.
- Template/render regression coverage for an aliased tool row: assert the HTML `title` contains the complete raw `mcp_ws_e9b3c778_do` name while visible tool text uses its normalized `ShortName`.
- Go unit tests in `internal/wsagent` covering `agyMCPToolNameMatches` and `acp_mapper_turn` tracker-write detection for literal `mcp_ws_tracker_update`, aliased `mcp_ws_e9b3c778_tracker_update`, and negative 7-hex / 9-hex / uppercase-hex / wrong-server inputs.
- Frontend verification (`node frontend/build.mjs`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `go test ./internal/frontendcontract ./internal/wsdashboard ./internal/wsagent` in the remote build environment) covering `classifyTool` and `pairedToolKind` with literal, aliased, and negative cases.

### Result (2e186a3f77) - 2026-12-17

Landed all five normalization sites: shared `agyMCPToolSuffix`/`agyLowerHex8` validation in `page_format.go` for `toolName`, `callSumi`, and `toolFamilyCategory`; optional exact 8-lowercase-hex alias handling before case folding in `pairedToolKind` and `classifyTool`; and alias-aware `agyMCPToolNameMatches` preserving sanitized and legacy dotted matching. Raw `Name` remains in persisted rows and HTML `title`; `ShortName` uses `toolName()`. Added Go/JS/TS positive, negative, legacy-dotted, mapper-transition, and template-title coverage. Rebuilt git-ignored frontend generated assets and package assets.

Verification:
- `node frontend/build.mjs && python3 agents-plugin-tool/scripts/generate-package-assets.py`: pass.
- `npm run --prefix frontend verify` (typecheck, unit, node suites, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`): pass.
- `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: pass.
- `go test -race -count=1 -run 'TestToolNameAndShortID|TestFlatDoRowsAndSumi|TestToolFamilyCategoryAGYAliases|TestAuditToolRowKeepsRawAliasedNameInTitle|TestTreeRowsAreDense' ./internal/wsdashboard`: pass.
- `go test -race -count=1 -run 'Agy|Dialect|Tracker' ./internal/wsagent`: pass.
- `go vet ./internal/wsdashboard ./internal/wsagent`: pass.
- Pre-existing baseline failures observed outside this diff: full-package `go test -race ./internal/wsdashboard/...` timed out in `TestExtChatAPIDrawersAndRuntimeMetadata`, and `TestBoardJSONGoldenParity` reports a stale golden at base HEAD (reproduced on archived clean HEAD).

Decisions:
- Alias validation happens on the original spelling before case folding; malformed segments survive literal prefix removal and never match aliased behavior.
- Full review scope completed over `e33dc61e87f2536589c284fdd9b0815fe9c28fcd..2e186a3f77e6289cf88a20238618b65838927baf` (correctness, fit, test, performance partitions): all clean, no findings.


## Resolution (2026-12-17)

Normalized AGY hashed ws MCP tool names across all five surfaces; full review clean.
