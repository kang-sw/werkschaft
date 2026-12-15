---
title: "코드 모드 스키마 다이어트 배치 5: 티켓·리뷰·경로·에이전트 (26개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
---

# MCP Schema Diet Batch 5: Tickets, Review, Path, and Agents (26 Tools)

## Background

This is Child 5 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering 3 disjoint schema SoT files (26 tools total: 14 Tier 1, 12 Tier 2):
- `agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts` (16 tools: `tickets.*` (12), `review.{marker,stamp}`, `path.{generate,write}`)
- `agents-plugin-tool/internal/mcp/toolsot/16_delegation.d.ts` (1 tool: `delegation.report`, deprecated T0 alias)
- `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts` (9 tools: `agent.{spawn,spawn_playbook,interrupt,list,tiers,grant,revoke,spawn_batch,collection_release}`)

Key baseline defects in these 3 files:
- **Layer 1:** `review.marker` has a 950 B `Description` (down from 952 B), `review.stamp` (648 B), `tickets.release` (611 B), `tickets.sage_gate` (594 B), `tickets.move` (587 B), and `tickets.close` (534 B) carry verbose descriptions; current `tools_golden.json` wire baselines for the 8 tools above 1,200 B include `tickets.close` 1,433 B, `tickets.query` 1,421 B, `review.marker` 1,425 B, and `agent.spawn` 1,397 B; `delegation.report` has identical 146 B `@brief` and `Description`.
- **Layer 2:** `tickets.close` and `tickets.move` copy-paste identical 258 B descriptions for `dangerously_override_lease_status` duplicating their tool descriptions; 14 tools declare raw `format?: string`; `agent.list` `format` prose contradicts `ws/do`'s automatic `full: false` injection (`do_tool.go:123-127`).
- **Layer 3:** `review.marker` `Description` re-lists all 7 fields of `@returnsGo mcp.reviewMarkerJSON`; `tickets.query` (2,033 B) and `agent.list` (1,498 B) duplicate their full 21-field / 15-field item structs twice inside `T[] | T` inline `@returnShape` strings.
- **Layer 4:** **8 Go-verified strict closed enums** are currently typed as raw `string`:
  - `tickets.close.status`: `"done" | "dropped"` (`wsdoc/tickets_mutate.go`)
  - `tickets.move.to`: `"idea" | "todo" | "ready"` (`wsdoc/tickets_mutate.go`)
  - `tickets.create_empty.initial_state`: `"idea" | "todo" | "ready"` (`wsdoc/ticket_create.go`)
  - `tickets.template.type`: `"feat" | "bug" | "refactor" | "chore" | "research" | "epic"` (`wsdoc/tickets_template.go`)
  - `tickets.checklist.type`: `"feat" | "bug" | "refactor" | "chore" | "research" | "epic"` (`wsdoc/tickets_checklist.go`)
  - `tickets.query.fields`: 24-value allowlist (`mcp/tickets_query_projection.go`) — keep `Array<string>` ONLY if 24-literal JSON schema pushes `tickets.query` over `1,450 B`, otherwise narrow or pair with `@wireOmit`
  - `review.stamp.verdict`: `"pass" | "concern" | "block" | "routed" | "bootstrap" | "claimed"` (`wsreview/ledger.go`)
  - `agent.grant.authority`: `"workdir-write" | "full"` (`wsagent/capability_grant.go`)
  Plus: `agent.grant` (2/7) and `agent.revoke` (4/5) have empty parameter descriptions and omit additive-vs-overwrite / `revoked`-on-`all` semantics; `agent.spawn_batch.agents` (`19_agent.d.ts:184-188`) has an empty top-level parameter description (`1/5` empty in `tools_golden.json`, with only `@minItems 1` and `@itemDescription`); 7/9 `agent.*` tools and `delegation.report` omit lead-only / forwarding-worker gating (`server_inventory.go`).

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only; narrow ONLY Go-verified closed enums (`tickets.query.statuses` normalizes `"wip"` and dot-forms in `wsdoc/tickets.go` without rejecting unknown values, so verify compatibility carefully before narrowing `statuses`) (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 1 (14 tools), `<= 96 B` for Tier 2 (12 tools) (`(68)`).
- Keep `agent.list`'s `format` caveat explicit and accurately document `ws/do`'s `full: false` default (`(67)`).
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 5 owns **7 opaque Tier 1 tools** (5 `@returnsGo` + 2 `@returnShape`): 3 in `11_tickets_review_path.d.ts` (`review.marker`, `tickets.verify`, `tickets.query`) and 4 in `19_agent.d.ts` (`agent.{spawn,spawn_playbook,interrupt,list}`). Add `@catalogReturn auto` on the 5 `@returnsGo` tools and explicit `@catalogReturn <TS>` on the 2 `@returnShape` tools (`tickets.query`, `agent.list`), funded by this batch's `@brief` trims.

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `11_tickets_review_path.d.ts`, `16_delegation.d.ts`, and `19_agent.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `agent_tool_size_test.go` (`TestAgentToolDefinitionSize` checks `<= 1,450 B` across ws-lead, wsflow-lead, forwarding-worker), `agent_tools_test.go`, `agent_batch_deprecation_test.go`, `code_mode_catalog_test.go` (pins `agent.spawn_playbook` param descriptions), `tool_catalog_test.go` (`TestTicketsQueryCatalogSignature`, `TestGeneratedToolsMutationIsolation`), and `do_tool_test.go`.
- **Testing host rule:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run local `go test` on Windows.
- **Go-test static guards:** If Go test files are modified, check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Tickets, Review, Path, and Agents

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 14 Tier 1 `@brief` strings to `<= 80 B` and all 12 Tier 2 `@brief` strings to `<= 96 B`.
   - Remove redundant field re-listings from `review.marker` and deduplicate lease-override prose in `tickets.close` and `tickets.move`.
   - Keep `agent.*` well within `1,450 B` across ws-lead, wsflow-lead, and forwarding-worker surfaces (`TestAgentToolDefinitionSize`).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Standardize canonical `format?: "text" | "json"` across applicable tools (keeping `agent.list`'s `format` caveat accurate for both direct MCP and `ws/do`).
   - Remove enum-restating prose once closed-enum literal unions are in place.
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Factor `tickets.query` (2,033 B) and `agent.list` (1,498 B) inline `@returnShape` strings using named local sub-types (e.g., `TicketSummary[] | TicketSummary\n\ntype TicketSummary = { ... }` and `AgentChild[] | { active: AgentChild[]; ... }\n\ntype AgentChild = { ... }`) or `@returnsGo`, halving duplication with zero field loss.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 5's 7 owned opaque Tier 1 tools funded by this batch's `@brief` trims: `@catalogReturn auto` on the 5 `@returnsGo` tools (`review.marker`, `tickets.verify`, `agent.spawn`, `agent.spawn_playbook`, `agent.interrupt`) and explicit `@catalogReturn <TS>` on the 2 `@returnShape` tools (`tickets.query`, `agent.list`, updating `TestTicketsQueryCatalogSignature` if its rendered signature changes).
4. **Layer 4 (Missing essentials & strict enums):**
   - Narrow the Go-verified strict closed enums (`tickets.close.status`, `tickets.move.to`, `tickets.create_empty.initial_state`, `tickets.template.type`, `tickets.checklist.type`, `review.stamp.verdict`, `agent.grant.authority`, plus `tickets.query.fields` if wire size fits `<= 1,450 B`). Verify `tickets.query.statuses` preserves `"wip"`/dot-forms or stays `Array<string>`.
   - Fill empty parameter descriptions on `agent.grant` (`session_key`, `format`) and `agent.revoke` (`session_key`, `address`, `all`, `format`) and clarify additive-vs-overwrite grant behavior and `all` revoke return shape.
   - Document lead-only / forwarding-worker restrictions on `agent.*` and `delegation.report`, and accurately document `agent.list`'s `ws/do` `full: false` auto-injection.
5. **Ratchet & baseline updates:**
   - Remove all 26 tools in these 3 files from the Child 1 ratchet allowlists.
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`; verify full `./internal/mcp/... ./cmd/ws-toolgen/...` on `w5090`, including `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) and unchanged catalog byte caps (`12,000 B` Tier 1 / `30,000 B` full lead).

**Verification boundary:**
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass on `w5090` (including `tsc --noEmit` and unchanged `12,000 B`/`30,000 B` catalog caps) with zero tools from these 3 files left in any ratchet allowlist; if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 26 tools (including the 7 enabled Tier 1 `CatalogReturn` projections).
