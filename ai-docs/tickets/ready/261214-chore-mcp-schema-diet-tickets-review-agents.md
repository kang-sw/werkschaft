---
title: "코드 모드 스키마 다이어트 배치 5: 티켓·리뷰·경로·에이전트 (26개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
related:
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: sibling retiring agent.list last_report
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f01caa93da0e3f2b
sage-review-completeness-reviewed: f01caa93da0e3f2b
---

# MCP Schema Diet Batch 5: Tickets, Review, Path, and Agents (26 Tools)

## Background

This is Child 5 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering 3 disjoint schema SoT files (26 tools total: 14 Tier 1, 12 Tier 2):
- `agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts` (16 tools: `tickets.*` (12), `review.{marker,stamp}`, `path.{generate,write}`)
- `agents-plugin-tool/internal/mcp/toolsot/16_delegation.d.ts` (1 tool: `delegation.report`, deprecated T0 alias)
- `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts` (9 tools: `agent.{spawn,spawn_playbook,interrupt,list,tiers,grant,revoke,spawn_batch,collection_release}`)

Key baseline defects in these 3 files:
- **Layer 1:** `review.marker` has a 952 B `Description` (950 UTF-16 chars due to em-dash; `11_tickets_review_path.d.ts#L109`), `review.stamp` (648 B), `tickets.release` (611 B), `tickets.sage_gate` (594 B), `tickets.move` (587 B), and `tickets.close` (534 B) carry verbose descriptions; current `testdata/tools_golden.json` Go-escaped wire baselines for the 9 tools above 1,200 B are `tickets.close` 1,433 B, `review.marker` 1,427 B, `tickets.query` 1,421 B, `review.stamp` 1,410 B, `agent.spawn` 1,397 B, `tickets.acquire` 1,394 B, `tickets.move` 1,391 B, `path.generate` 1,277 B, and `tickets.sage_gate` 1,206 B; `delegation.report` has identical 146 B `@brief` and `Description`.
- **Layer 2:** `tickets.close` and `tickets.move` copy-paste identical 258 B descriptions for `dangerously_override_lease_status` duplicating their tool descriptions; 14 tools declare raw `format?: string` (handlers use `wantsJSON` in `agents-plugin-tool/internal/mcp/server_util.go#L23-L26`, which trims/case-folds `"json"` and accepts non-`"json"` strings as text, whereas narrowing to `"text" | "json"` causes `doSchemaValueError` in `agents-plugin-tool/internal/mcp/do_tool.go#L240-L251` to reject non-exact values in `ws/do`); `agent.list` `format` prose contradicts `ws/do`'s automatic `full: false` injection (`do_tool.go#L123-L127`).
- **Layer 3:** `review.marker` `Description` re-lists all 8 fields of `@returnsGo mcp.reviewMarkerJSON` (`agents-plugin-tool/internal/mcp/server_git.go`); `tickets.query` (2,033 B, `11_tickets_review_path.d.ts#L6`) and `agent.list` (1,498 B, `19_agent.d.ts#L129`) duplicate their full 24-field / 17-field item structs twice inside `T[] | T` inline `@returnShape` strings.
- **Layer 4:** **8 Go-verified enum candidates** are currently typed as strings or arrays of strings:
  - `tickets.close.status`: `"done" | "dropped"` after `strings.TrimSpace` (`wsdoc/tickets_mutate.go#L107-L118`; rejects `""`, no aliases)
  - `tickets.move.to`: `"idea" | "todo" | "ready"` after `strings.TrimSpace` (`wsdoc/tickets_mutate.go#L207-L212`; rejects `""`, no aliases)
  - `tickets.create_empty.initial_state`: `"idea" | "todo" | "ready"` after `strings.TrimSpace` (`wsdoc/ticket_create.go#L84,L95-L99`; rejects `""`, no aliases)
  - `tickets.template.type`: `"feat" | "bug" | "refactor" | "chore" | "research" | "epic"` exact match (`wsdoc/tickets_template.go#L123-L134`)
  - `tickets.checklist.type`: `"feat" | "bug" | "refactor" | "chore" | "research" | "epic"` exact match (`wsdoc/tickets_checklist.go#L8-L11,L41-L44`)
  - `tickets.query.fields`: 24-value exact allowlist (`mcp/tickets_query_projection.go#L10-L57`; empty `[]` keeps all, rejects `""` elements) — retain `Array<string>` per (4228)
  - `review.stamp.verdict`: `"pass" | "concern" | "block" | "routed" | "bootstrap" | "claimed"` exact match (`wsreview/ledger.go#L274-L278`)
  - `agent.grant.authority`: `"workdir-write" | "full"` when non-empty (`wsagent/capability_grant.go#L303-L306`; `authority: ""` is treated as unset when `extra_paths`/`extra_commands` is provided)
  Plus: `agent.grant` (2/7) and `agent.revoke` (4/5) have empty parameter descriptions and omit additive-vs-overwrite / `revoked`-on-`all` semantics; `agent.spawn_batch.agents` (`19_agent.d.ts#L184-L188`) has an empty top-level parameter description (`1/5` empty in `testdata/tools_golden.json`, with only `@minItems 1` and `@itemDescription`); 9/9 `agent.*` tools and `delegation.report` omit lead-only / forwarding-worker gating (`agents-plugin-tool/internal/mcp/server_inventory.go#L39,L413-L422,L511`; `delegation.report` and `agent.{spawn_batch,collection_release}` are already hidden from discovery by Child 1 via `isDeprecatedHiddenTool` in `agents-plugin-tool/internal/mcp/agent_batch.go#L22-L25`).

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only; narrow ONLY Go-verified closed enums (`tickets.query.statuses` normalizes `"wip"` and dot-forms in `wsdoc/tickets.go` without rejecting unknown values, so verify compatibility carefully before narrowing `statuses`) (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 1 (14 tools), `<= 96 B` for Tier 2 (12 tools) (`(68)`).
- Keep `agent.list`'s `format` caveat explicit and accurately document `ws/do`'s `full: false` default (`(67)`).
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 5 owns **7 opaque Tier 1 tools** (5 `@returnsGo` + 2 `@returnShape`): 3 in `11_tickets_review_path.d.ts` (`review.marker`, `tickets.verify`, `tickets.query`) and 4 in `19_agent.d.ts` (`agent.{spawn,spawn_playbook,interrupt,list}`). Add `@catalogReturn auto` on the 5 `@returnsGo` tools and explicit `@catalogReturn <TS>` on the 2 `@returnShape` tools (`tickets.query`, `agent.list`) under (4211).
- (4212) Preserve the 14 `format?: string` inputs per (63). `wantsJSON` (`server_util.go:23-26`) accepts normalized and fallback values rejected by enum checks in `do_tool.go:240-251`.
- (4213) Keep `agent.grant.authority` a string and document the two nonempty choices and empty-as-unset behavior. `wsagent/capability_grant.go:303-306` accepts `""` with extra paths or commands, so the two-value enum violates (63).
- (4214) Keep `tickets.close.status`, `tickets.move.to` and `tickets.create_empty.initial_state` strings under (63). The handlers trim before validation (`wsdoc/tickets_mutate.go:107,207`, `ticket_create.go:84`), whereas `ws/do` validates literals before handler normalization.
- (4211) Option A supersedes the funding rule in (74). Publish all 29 Tier 1 projections across Batches 3–5 with disjoint `.d.ts` ownership and readable catalog formatting.
- (4224)/(4226) Preserve the working limits in `tool_catalog_test.go` (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1). Only Batch 7 tightens the cap literals.
- (4225) Require matching accepted inputs in direct Go handlers and `ws/do` preflight before narrowing any type. Keep incompatible types unchanged and document accepted values. Check both the 1,450 B wire limit and all four catalog budgets.
- (4227)/(4228) Plan for net growth of at most 499 / 306 B (each lead fixture / worker Tier 1) against the same base, counting only this batch’s savings. Auto projections add an estimated 273 / 210 B. Allocate +96 B on both sides for `tickets.query` and +130 B on lead only for `agent.list`. Offset the estimated 112 B input growth from `review.stamp.verdict` and `tickets.template.type`, plus about 53 B for Tier 2 `tickets.checklist.type` in standard and full lead (about 165 B total there), with this batch’s brief trims or shorter selected-key projections. Keep `tickets.query.fields` as `Array<string>` because the 355 B union would exceed the Tier 1 allocation. Omit retiring `last_report` from the `agent.list` projection per `261214-refactor-retire-turn-done-report-contract-and-unify-mail`. Preserve the actual full detail shape at integration. For explicit projections select caller-essential top-level keys with accurate optionality and array/union branches. Keep complete shapes in `ws/doc`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Disjoint file ownership:** Edit ONLY `11_tickets_review_path.d.ts`, `16_delegation.d.ts`, and `19_agent.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `agent_tool_size_test.go` (`TestAgentToolDefinitionSize` checks `<= 1,450 B` across ws-lead, wsflow-lead, forwarding-worker), `agent_tools_test.go`, `agent_batch_deprecation_test.go`, `code_mode_catalog_test.go` (pins `agent.spawn_playbook` param descriptions), `tool_catalog_test.go` (`TestTicketsQueryCatalogSignature`, `TestGeneratedToolsMutationIsolation`), and `do_tool_test.go`.
- (4229) Before dispatch, require `git merge-base --is-ancestor 6a1c864123 <base>` to succeed on the actual implementation base. The separate cap change landed in `749314b991`.
- **Testing host rule (3909):** Check `exec.lock_profiles` via `ws/config.get` and `local-machine-context.local.md`. Use the configured remote offload profile with `ws/exec.locked` when available. Otherwise omit `profile` for local `ws/exec.locked` on an approved Go host. Do not run local `go test` on Windows.
- **Go-test static guards:** If Go test files are modified, check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.

## Prior Decisions

- 261214-feat-mcp-schema-diet-foundation-and-cap-fixes (2026-12-14, Result (db66e508)): "CatalogReturn enabled count: 0 (no @catalogReturn tags added to toolsot/*.d.ts, per (74)/(76)); the engine is covered by toolgen fixtures and a tagged-fixture RenderBriefCatalog test." — bearing: constrains
- `261214-epic-mcp-schema-diet-and-gap-audit` (63)/(4225) requires handler and preflight parity with no fixed number of narrowed inputs — bearing: constrains
- 0d6e161f (2026-12-15, commit): "Preserved all settled decisions, ticket structure, and opaque_t1_split_29 allocations (Batch 2=0, Batch 3=3, Batch 4=19, Batch 5=7, Batch 6=0)." — bearing: supports
- 261214-feat-ws-do-internal-ceiling-and-outer-scratch-spill (2026-12-14, commit): "wsdo.CallBudget presence on ctx is the sole inDo signal for handlers; absence means direct MCP and existing caps must stay untouched." — bearing: supports
- 3ec352b8 (2026-12-13, commit): "agent_list.go:122-137 keeps direct format=json with omitted full on the legacy full-array branch, while explicit full=false selects the compact summary" — bearing: constrains
- af25cfcb (2026-12-13, commit): "The Go AgentChild wire shape already emits active_exec_jobs as an additive omitempty field; the TypeScript contract and generated catalog were stale." — bearing: supports
- 7a499fe0 (2026-12-13, commit): "Detailed tickets.query ReturnShape already described array-or-object; correct its ReturnType so brief catalog callers see discovery arrays." — bearing: constrains
- 261206-feat-ws-doc-go-struct-return-type-codegen (2026-12-06, commit): "Keep ReturnType, brief catalog, overview fields, and ws/do JSON format injection byte-identical; separate additive ReturnShape metadata documents all 87 generic tools." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts, 16_delegation.d.ts, 19_agent.d.ts, tool_ratchet_test.go, tool_catalog_test.go, tools_generated.go, testdata/tools_golden.json, testdata/return-shapes/baseline.json |
| scope.surface | public-interface | 26 MCP tool schemas/descriptions/enums across tools/list, ws/doc, and 7 Tier 1 CatalogReturn projections in tool-catalog |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | yes | strict literal-union parameter enums, refactored @returnShape local types, and 7 Tier 1 @catalogReturn signatures |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/tool_ratchet_test.go, tool_catalog_test.go, agent_tool_size_test.go, code_mode_catalog_test.go, tool_schema_size_test.go, do_tool_test.go |
| complexity.reuse_points | confirmed | Child 1 @catalogReturn/@wireOmit/@wireDesc tags and shrinking allowlists in tool_ratchet_test.go |
| complexity.side_effect_risk | moderate | shared generated artifacts and working caps under (4211) of 28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1 |
| risk.correctness | moderate | closed-enum narrowing must match Go validators, tickets.query/agent.list @returnShape factoring must preserve all fields, and ws/do full:false docs must stay accurate |
| risk.fit | moderate | must preserve code_mode_catalog_test.go agent.spawn_playbook worker-adaptation pins, TestTicketsQueryCatalogSignature, and Child 1 ratchet invariants |
| risk.test | moderate | tight 1,450 B per-tool wire cap checked by TestAgentToolDefinitionSize/TestAllToolSchemasFitByteCapRatchet, four (4211) working budgets measured by TestToolCatalogTiersAndBudget, and generated TS syntax checked by TestToolCatalogTypeScriptSyntax (tsc --noEmit) |
| risk.security_or_contract | moderate | T0 patch-safe wire compatibility, accurate lead-only and forwarding-worker gating docs on agent.*/delegation.report, and unchanged shouldAutoInjectJSONFormat parity |

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Tickets, Review, Path, and Agents

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 14 Tier 1 `@brief` strings to `<= 80 B` and all 12 Tier 2 `@brief` strings to `<= 96 B`.
   - Remove redundant field re-listings from `review.marker` and deduplicate lease-override prose in `tickets.close` and `tickets.move`.
   - Keep `agent.*` well within `1,450 B` across ws-lead, wsflow-lead, and forwarding-worker surfaces (`TestAgentToolDefinitionSize`).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Standardize only `format` prose on the 14 string inputs. Distinguish omitted or blank `format` (auto-injected JSON and `full: false` when `full` is absent for `agent.list`) from explicit JSON and direct MCP.
   - Remove enum-restating prose once closed-enum literal unions are in place.
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Factor `tickets.query` (2,033 B) and `agent.list` (1,498 B) inline `@returnShape` strings using named local sub-types (e.g., `TicketSummary[] | TicketSummary\n\ntype TicketSummary = { ... }` and `AgentChild[] | { active: AgentChild[]; ... }\n\ntype AgentChild = { ... }`) or `@returnsGo`, halving duplication with zero field loss.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 5's 7 owned opaque Tier 1 tools under (4211): `@catalogReturn auto` on the 5 `@returnsGo` tools (`review.marker`, `tickets.verify`, `agent.spawn`, `agent.spawn_playbook`, `agent.interrupt`) and explicit `@catalogReturn <TS>` on the 2 `@returnShape` tools (`tickets.query`, `agent.list`, updating `TestTicketsQueryCatalogSignature` if its rendered signature changes).
4. **Layer 4 (Missing essentials & strict enums):**
   - Narrow `tickets.template.type`, `tickets.checklist.type` and `review.stamp.verdict` only after checking the exact literals through the full dispatch path. Keep `tickets.query.fields` as `Array<string>` and list its 24 allowed keys in `ws/doc`. `@wireOmit` removes prose only. Retain `Array<string>` for `tickets.query.statuses` and preserve `"wip"` and dot forms. Verify direct and `ws/do` compatibility for noncanonical formats, padded status/state values and blank grant authority with paths.
   - Fill the top-level `agent.spawn_batch.agents` description and empty parameter descriptions on `agent.grant` (`session_key`, `format`) and `agent.revoke` (`session_key`, `address`, `all`, `format`) and clarify additive-vs-overwrite grant behavior and `all` revoke return shape.
   - Document lead-only / forwarding-worker restrictions on `agent.*` and `delegation.report`, without exposing hidden aliases or changing dispatch.
5. **Ratchet & baseline updates:**
   - Remove all allowlisted tools from these 3 files (8 in `briefByteCapAllowlist`, 5 in `briefDescDuplicationAllowlist`; 0 in `allToolSchemaByteCapAllowlist`) from the Child 1 ratchet allowlists (`agents-plugin-tool/internal/mcp/tool_ratchet_test.go`).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` from the merged declarations at integration. Review fixture diffs, including `conv-board.txt` if affected, and reconcile shared counts and ratchets against the current base.

**Verification boundary:**
- Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit` available and `TestToolCatalogTiersAndBudget` for all four (4211) working limits. Record before/after bytes and signed deltas for each fixture, including inputs, returns and briefs. Check (4228) against the base and recheck on integration. Verify accepted and rejected enum examples through both direct calls and `ws/do`, and measure the wire schemas in `ws` and `wsflow`.
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass with zero tools from these 3 files left in any ratchet allowlist; if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 26 tools (including the 7 enabled Tier 1 `CatalogReturn` projections).
