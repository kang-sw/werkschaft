---
title: "코드 모드 스키마 다이어트 배치 3: 코어·설정·문서·워크플로 (32개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 47d4dd9be8aa7858
sage-review-completeness-reviewed: 47d4dd9be8aa7858
---

# MCP Schema Diet Batch 3: Core, Config, Documents, and Workflow (32 Tools)

## Background

This is Child 3 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering 5 disjoint schema SoT files (32 tools total: 2 Tier 0, 13 Tier 1, 17 Tier 2):
- `agents-plugin-tool/internal/mcp/toolsot/00_common.d.ts` (0 tools — shared `int` alias)
- `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` (21 tools: `do`, `doc`, `call`, `compact`, `agenda.*`, `todo.*`, `runtime.*`, `session.children`, `ferrule`, `git.resolve_impl_branch`, `api.list`, `route.resolve_implement`)
- `agents-plugin-tool/internal/mcp/toolsot/04_config.d.ts` (4 tools: `config.{list,get,tune,resolve_agent}`)
- `agents-plugin-tool/internal/mcp/toolsot/06_documents.d.ts` (3 tools: `convention.read`, `infra.read`, `project_tree`)
- `agents-plugin-tool/internal/mcp/toolsot/12_workflow_playbook.d.ts` (4 tools: `workflow_manual`, `workflow_state`, `playbook.{read,render}`)

Key baseline defects in these 5 files:
- **Layer 1:** `convention.read`, `infra.read`, `project_tree` (`06_documents.d.ts`) and `runtime.read`, `runtime.debug_events`, `ferrule` (`01_core.d.ts`) have byte-for-byte identical `@brief` and `Description` (6 tools in `briefDescDuplicationAllowlist`); 11 tools in this batch (`doc` 96 B Tier 0; `agenda.set` 82 B, `git.resolve_impl_branch` 88 B, `playbook.read` 82 B, `playbook.render` 93 B, `todo.add` 98 B, `todo.check` 94 B, `todo.list` 87 B, `workflow_manual` 111 B, `workflow_state` 85 B Tier 1; `call` 103 B Tier 2) exceed the tiered `@brief` caps (`80 B` / `96 B`); current `testdata/tools_golden.json` UTF-8 wire baselines (unchanged under `publicToolDefinition` `wsflow` expansion per `server_inventory.go:309,664-675`) are `agenda.set` 1,421 B, `config.tune` 1,432 B, and `config.resolve_agent` 1,435 B (`1,431` UTF-16 chars).
- **Layer 2:** `todo.add` repeats the `before`/`after`/`ref_key` rule 4 times and `agenda.list` repeats `key`/`full` mutual exclusivity 3 times; `doc`, `runtime.read`, `session.children`, `ferrule`, `git.resolve_impl_branch`, `api.list`, and `config.{list,get,resolve_agent}` use raw `format?: string`; `git.resolve_impl_branch` uses `"Caller's ws session key."` (`01_core.d.ts:268`, folded by `docCommonParameter`) rather than `"Your ws session key."`, while lead-only `session.children`, `workflow_manual`, and `workflow_state` intentionally carry lead-scoped `session_key` wording excluded from folding per `(73)` (`doc_tool.go:329-334`, `doc_tool_test.go:1131-1132`).
- **Layer 3:** `doc`, `ferrule`, and `api.list` carry `format` without `@returnShape`; `config.list` `Description` (469 B) overlaps its `@returnsGo` return shape.
- **Layer 4:** `session.children` omits leaf/delegate exclusion; `ferrule` omits lead-only note (while keeping its required obscure brief/bypass intact!).

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 0/1, `<= 96 B` for Tier 2 (`(68)`).
- Keep genuinely distinct optional `session_key` prose (`doc`, `do`, `call`, `config.{list,get,resolve_agent}`, `playbook.read`) under `Parameters:`, while normalizing pure boilerplate `session_key` variants so `Common:` folds them (`(67)`, `(73)`).
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 3 owns **3 opaque Tier 1 tools** (`compact` and `git.resolve_impl_branch` in `01_core.d.ts`; `config.resolve_agent` in `04_config.d.ts`). Add `@catalogReturn auto` on the 2 `@returnsGo` tools (`compact`, `config.resolve_agent`) and explicit `@catalogReturn <TS>` (1-level inline TS object) on `git.resolve_impl_branch` (`@returnShape`, 1 of the 6 `(70)` tools) under (4211).
- (4207) Give `ferrule` the reserved sentence verbatim as both `@brief` and `@wireDesc`, with a distinct lead-only `Description` containing no private details. `doc_tool.go:100-108,183-190` returns the wire sentence for exact lookup and searches the description. The duplication ratchet compares the enriched description. Rejected: retaining an exception would break the final zero-exception requirement.
- (4208) Keep all nine raw `format` types per (63). `server_util.go:23-25` accepts noncanonical values, and even `parseRouteFormat` (`route_facts.go:15-31`) accepts blank and normalized values that `do_tool.go:240-251` would reject as enum literals.
- (4209) Update the `compact` catalog return pin only. Decisions (74)/(76) require the auto projection, and `TestCompactZeroArgSchemaParity` protects the optional input.
- (4211) Option A supersedes the funding rule in (74). Publish all 29 Tier 1 projections across Batches 3–5 with disjoint `.d.ts` ownership and readable catalog formatting.
- (4224)/(4226) Preserve the working limits in `tool_catalog_test.go` (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1). Only Batch 7 tightens the cap literals.
- (4225) Require matching accepted inputs in direct Go handlers and `ws/do` preflight before narrowing any type. Keep incompatible types unchanged and document accepted values. Check both the 1,450 B wire limit and all four catalog budgets.
- (4227)/(4228) Plan for net growth of at most 153 / 68 B (each lead fixture / worker Tier 1) against the same base, counting only this batch’s savings. Auto projections add an estimated 117 / 32 B. Allocate +36 B on both sides for `git.resolve_impl_branch`. For explicit projections select caller-essential top-level keys with accurate optionality and array/union branches. Keep complete shapes in `ws/doc`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Disjoint file ownership:** Edit ONLY `00_common.d.ts`, `01_core.d.ts`, `04_config.d.ts`, `06_documents.d.ts`, and `12_workflow_playbook.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Protected pins (DO NOT break):**
  - `ferrule` brief (`"Reserved workflow primitive. See ws:workflow-manual before use."`, 63 B) and bypass (`TestToolCatalogTiersAndBudget`, `TestDocFerruleObscurityAndNamespace`).
  - `do` description substrings `"32 KiB"`, `"32 main tool calls"`, `"blobs"` (`cap_hints_test.go` `TestCodeModeLimitDisclosure`).
  - `compact` zero-arg/hint schema (`TestCompactZeroArgSchemaParity`, `compaction_lead_mode_test.go`).
  - `workflow_manual` `ws/` -> `wsflow/` rewrite check (`TestToolCatalogTiersAndBudget`) and `playbook.{read,render}` checks (`tool_schema_size_test.go`, `playbook_colon_spec_test.go`).
  - `doc_tool_test.go` (`TestDocFerruleObscurityAndNamespace` at line 490, `TestDocTextCompaction` at line 642) and `doc_return_shape_test.go`.
  - `config_tune_value_type_test.go`, `route_resolve_implement_test.go`, `session_children_scope_test.go`, `call_tool_test.go`; if Go tests are touched, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- (4229) Before dispatch, require `git merge-base --is-ancestor 6a1c864123 <base>` to succeed on the actual implementation base. The separate cap change landed in `749314b991`.
- **Testing host rule (3909):** Check `exec.lock_profiles` via `ws/config.get` and `local-machine-context.local.md`. Use the configured remote offload profile with `ws/exec.locked` when available. Otherwise omit `profile` for local `ws/exec.locked` on an approved Go host. Do not run local `go test` on Windows.

## Prior Decisions

- `6a1c864123` (2026-12-15) established the four working caps under (4211) in `tool_catalog_test.go:288-295` — bearing: constrains
- 261214-epic-mcp-schema-diet-and-gap-audit (2026-12-14, Cross-Child Decisions): "(76) Opt-in is declared in the owning .d.ts: @catalogReturn auto opts a @returnsGo tool into renderShallowShape, and @catalogReturn <TS> gives an explicit 1-level inline TS shape" — bearing: supports
- 70221eb6 (2026-12-14, commit): "Governing contract: ticket D5 + leaf L4b.1 scope; ... optional ws/compact hint rendered outside the delta in every pass and checkpoint" — bearing: constrains
- ec404728 (2026-12-13, commit): "ws/compact is now advertised as a zero-argument immediate compaction lever (T0 compatibility) while hidden aliases continue working for old callers and ws/do." — bearing: constrains
- 7eba35de (2026-12-06, commit): "Keep ReturnType, brief catalog, overview fields, and ws/do JSON format injection byte-identical; separate additive ReturnShape metadata documents all 87 generic tools." — bearing: constrains
- e1622883 (2026-12-03, commit): "Curate all 156 pre-existing MCP tools ... under internal/mcp/toolsot/*.d.ts with explicit @tier (exact 49 Tier 1 tools, ... ferrule obscurity p[inned])" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 00_common.d.ts, 01_core.d.ts, 04_config.d.ts, 06_documents.d.ts, 12_workflow_playbook.d.ts, tools_generated.go, tools_golden.json, baseline.json, test files |
| scope.surface | public-interface | MCP tools/list schemas, tool-catalog brief/CatalogReturn, and ws/doc output for 32 tools |
| scope.new_public_symbol | no | edits existing 32 tools, ratchet allowlists, and test pins without adding tools or exported Go symbols |
| scope.new_type_contract | yes | three Tier 1 catalog signatures and a structured doc return shape using the existing generator |
| scope.test_surface | existing | tool_ratchet_test.go, doc_return_shape_test.go, tool_catalog_test.go, tool_schema_size_test.go, doc_tool_test.go, tool_golden_test.go |
| complexity.reuse_points | confirmed | @catalogReturn engine in toolgen/, docCommonParameter and formatDocDetail in doc_tool.go, ratchet helpers in tool_ratchet_test.go |
| complexity.side_effect_risk | moderate | shared generated artifacts and working caps under (4211) of 28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1 |
| risk.correctness | moderate | 3 CatalogReturn projections, doc @returnShape, tsc --noEmit, and wantsJSON vs parseRouteFormat enum semantics |
| risk.fit | moderate | updates Child 1 ratchet allowlists, doc_return_shape_test.go counts (92/28), and tool_catalog_test.go compact signature pin |
| risk.test | moderate | requires tsc --noEmit and full internal/mcp + cmd/ws-toolgen suite in the approved environment plus testing.md static guards |
| risk.security_or_contract | moderate | ferrule obscurity bypass, lead-only session_key signals in docCommonParameter, T0 wire compatibility |

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Core, Config, Documents, and Workflow

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 32 `@brief` strings within `<= 80 B` (Tier 0/1) / `<= 96 B` (Tier 2) while preserving protected `ferrule`, `do`, `compact`, and `workflow_manual` pins.
   - Eliminate `Brief`–`Description` duplication across `06_documents.d.ts`, `01_core.d.ts`, `04_config.d.ts`, and `12_workflow_playbook.d.ts`.
   - Give headroom under `1,450 B` to `agenda.set` (1,421 B), `config.resolve_agent` (1,435 B in `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`), and `config.tune` (1,432 B in `agents-plugin-tool/internal/mcp/testdata/tools_golden.json`).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Deduplicate cross-parameter rules in `todo.add` (`position`/`ref_key`) and `agenda.list` (`key`/`full`) so each rule is stated once cleanly.
   - Normalize `format` prose only on the nine raw-string inputs. Exercise whitespace, empty, case-variant and invalid values against existing semantics. Keep role-bearing and optional `session_key` descriptions distinct.
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Add concise `@returnShape` / `@returnsGo` for `doc` if structured JSON is returned under `format: "json"` (leave `ferrule` without a return-shape tag because its reserved-sentence bypass in `doc_tool.go:100-108` must stay intact), but do not add `@returnShape` / `@returnsGo` to `api.list`: `01_core.d.ts:507` already declares `ReturnType: "string[]"`, and `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids `@returnShape` on `string[]`; update `doc_return_shape_test.go` `shaped != 92` (line 141) and `explicitTags != 28` (line 206) for `doc`. Trim prose in `config.list` that merely re-lists `ReturnShape` fields.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 3's 3 owned opaque Tier 1 tools under (4211): `@catalogReturn auto` on `compact` and `config.resolve_agent` (`@returnsGo`), and explicit `@catalogReturn <TS>` on `git.resolve_impl_branch` (`@returnShape`). Update `tool_catalog_test.go:215` to expect `function compact(args?: { hint?: string }): { status: string; reason: string; warnings?: string[] };` while keeping zero-argument calls valid.
4. **Layer 4 (Missing essentials):**
   - Document leaf/delegate exclusion on `session.children` (and confirm whether `infra.read`/`convention.read` accept open bundled stem names vs fixed list; keep `string` if extensible).
   - Audit every parameter across all 32 tools for missing defaults, mutual exclusions, or error semantics.
5. **Ratchet & baseline updates:**
   - Remove the 11 brief and 6 duplication entries for these files from Child 1 ratchets. For `ferrule`, assert exact reserved text on the wire and both `ws/doc` detail formats, including namespace expansion, and verify private parameters remain unsearchable.
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` from the merged declarations at integration. Review fixture diffs, including `conv-board.txt` if affected, and reconcile shared counts and ratchets against the current base.

**Verification boundary:**
- Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit` available and `TestToolCatalogTiersAndBudget` for all four (4211) working limits. Record before/after bytes and signed deltas for each fixture, including inputs, returns and briefs. Check (4228) against the base and recheck on integration. Verify accepted and rejected enum examples through both direct calls and `ws/do`, and measure the wire schemas in `ws` and `wsflow`.
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass with zero tools from these 5 files left in any ratchet allowlist; if Go test files are touched, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 32 tools (including the 3 enabled Tier 1 `CatalogReturn` projections).
