---
title: "코드 모드 스키마 다이어트 배치 3: 코어·설정·문서·워크플로 (32개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 47d4dd9be8aa7858
sage-review-completeness-reviewed: 47d4dd9be8aa7858
completed: 2026-12-16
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

### Result (ccf614f4cc) - 2026-12-16

Audited 32 declarations and revised the four tool-bearing files. The shared
`int` alias in `00_common.d.ts` needed no change. Removed 11 brief exceptions
and six duplication exceptions. Regenerated Go metadata, wire fixtures and
return-shape hashes. The `doc` JSON union covers search, detail and the
reserved ferrule response. Coverage rose to 93 shapes and 29 explicit tags.
The compact, branch resolution and agent resolution projections add 32, 36
and 85 bytes respectively to return annotations when visible.

Repair `c726bd16b5` restored discovery terms and first-sentence guidance,
clarified agenda, workflow, prompt cache and typed config results, and
extended discovery, format and return-shape tests.

#### Compatibility and verification

- T0. Against `a7d95a07ad`, all 175 wire definitions matched after removing
  description strings and all 175 baseline return types matched exactly.
  Old callers send the same arguments. New catalog consumers see projections
  only in brief signatures (`tool_catalog.go:353-361`). No stored data changes.
  Exact ferrule lookup still exposes only its public sentence. Search can
  match the lead restriction without exposing private fields
  (`doc_tool.go:100-118,183-190,206-222`).
- Kept all nine format inputs as strings. Direct handlers normalize values,
  while `ws/do` injects JSON for eligible blanks and compares enum literals
  exactly (`do_tool.go:118-123,239-251`). Direct and nested calls cover
  padded mixed-case JSON across all nine, blank and invalid examples,
  including branch resolution rejection. Bundled document stems remain
  open strings. Optional and role-specific session guidance stays visible.
- `ws-toolgen -check`, both static guards (`TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards`), and `git diff --check` passed.
  `go test -parallel 6 -count=1 -timeout 40m -v ./internal/mcp/... ./cmd/ws-toolgen/...`
  passed all three packages including catalog syntax (`tsc --noEmit`),
  ratchets and fixture checks. 2,960 top-level passes, 11 platform or
  opt-in skips including one subtest, zero warnings. At default parallelism
  `TestTicketsAcquireOfflineCloneOverride` unexpectedly accepted the offline
  lease once. It passed in isolation and in the full rerun without changes
  to the test, ticket index or timeouts.
- Full review covered `a7d95a07ad..ccf614f4cc` and repair
  `ccf614f4cc..c726bd16b5` across correctness, fit, tests and performance.
  No Critical or Important findings remained. Follow-up `65b52a54ff`
  addressed all three minor observations after the two review rounds.
  It restores the exact search term “summary”, describes writing a fresh
  prompt file to the worktree cache, and checks populated API domains and
  identifiable JSON fields directly and through `ws/do`.

#### UTF-8 byte measurements

Each cell gives base → repaired bytes (signed change). A temporary Go test
overlay measured the four existing catalog fixtures. Inputs count argument
text inside parentheses, returns count type text and briefs count prose.
Totals include formatting. All four fixtures shrank within (4228) and the
caps of 28,000 / 32,500 / 14,000 / 8,500 bytes. Recheck after integrating
parallel batches and regenerating shared artifacts.

| Catalog fixture | Total | Inputs | Returns | Briefs |
|---|---:|---:|---:|---:|
| standard lead | 21484 → 21370 (-114) | 7433 → 7433 (0) | 1668 → 1821 (+153) | 7220 → 6953 (-267) |
| full lead | 29568 → 29434 (-134) | 11760 → 11760 (0) | 2212 → 2365 (+153) | 9113 → 8826 (-287) |
| Tier 1 lead | 11151 → 11139 (-12) | 4095 → 4095 (0) | 845 → 998 (+153) | 3734 → 3569 (-165) |
| worker Tier 1 | 6709 → 6671 (-38) | 2135 → 2135 (0) | 509 → 577 (+68) | 2473 → 2367 (-106) |

For the 32 owned tools, wire counts sum compact JSON from
`publicToolDefinition`. Detail counts sum `formatDocDetail` output with
the reserved ferrule bypass. Catalog counts use `RenderBriefCatalog`
on the owned definitions with matching namespace and root identifier.
The largest final wire schema in both namespaces is `config.tune` at
1,364 bytes, 86 below the limit.

| Namespace | Wire | Doc detail | Catalog |
|---|---:|---:|---:|
| ws | 23103 → 21093 (-2010) | 27012 → 25535 (-1477) | 6244 → 6110 (-134) |
| wsflow | 23135 → 21133 (-2002) | 27176 → 25707 (-1469) | 6268 → 6130 (-138) |

| Tool (ws) | Wire | Doc detail | Brief | Catalog return |
|---|---:|---:|---:|---:|
| doc | 974 → 1104 (+130) | 1036 → 1674 (+638) | 92 → 74 (-18) | 6 → 6 (0) |
| do | 894 → 894 (0) | 960 → 978 (+18) | 54 → 72 (+18) | 6 → 6 (0) |
| compact | 416 → 394 (-22) | 563 → 541 (-22) | 69 → 69 (0) | 23 → 55 (+32) |
| call | 469 → 529 (+60) | 610 → 650 (+40) | 103 → 83 (-20) | 6 → 6 (0) |
| runtime.read | 218 → 268 (+50) | 252 → 355 (+103) | 56 → 51 (-5) | 23 → 23 (0) |
| runtime.debug_events | 255 → 299 (+44) | 280 → 377 (+97) | 51 → 51 (0) | 6 → 6 (0) |
| session.children | 937 → 1039 (+102) | 1256 → 1331 (+75) | 88 → 67 (-21) | 23 → 23 (0) |
| ferrule | 710 → 710 (0) | 63 → 63 (0) | 63 → 63 (0) | 6 → 6 (0) |
| agenda.set | 1421 → 1047 (-374) | 1485 → 1102 (-383) | 82 → 73 (-9) | 6 → 6 (0) |
| agenda.clear | 549 → 434 (-115) | 581 → 466 (-115) | 74 → 74 (0) | 6 → 6 (0) |
| agenda.list | 839 → 560 (-279) | 869 → 592 (-277) | 72 → 74 (+2) | 6 → 6 (0) |
| git.resolve_impl_branch | 909 → 903 (-6) | 1058 → 1022 (-36) | 88 → 75 (-13) | 23 → 59 (+36) |
| route.resolve_implement | 776 → 624 (-152) | 861 → 702 (-159) | 88 → 81 (-7) | 6 → 6 (0) |
| todo.add | 1292 → 856 (-436) | 1392 → 952 (-440) | 98 → 80 (-18) | 6 → 6 (0) |
| todo.check | 695 → 602 (-93) | 750 → 627 (-123) | 94 → 64 (-30) | 6 → 6 (0) |
| todo.erase | 339 → 339 (0) | 311 → 311 (0) | 28 → 28 (0) | 6 → 6 (0) |
| todo.clear | 419 → 419 (0) | 445 → 436 (-9) | 68 → 59 (-9) | 6 → 6 (0) |
| todo.list | 602 → 513 (-89) | 638 → 537 (-101) | 87 → 75 (-12) | 6 → 6 (0) |
| todo.read | 349 → 349 (0) | 506 → 499 (-7) | 70 → 63 (-7) | 23 → 23 (0) |
| todo.reorder | 918 → 918 (0) | 1129 → 1102 (-27) | 94 → 67 (-27) | 6 → 6 (0) |
| api.list | 331 → 438 (+107) | 298 → 405 (+107) | 64 → 64 (0) | 8 → 8 (0) |
| config.list | 954 → 714 (-240) | 2496 → 2241 (-255) | 85 → 70 (-15) | 23 → 23 (0) |
| config.tune | 1432 → 1364 (-68) | 2057 → 1988 (-69) | 82 → 79 (-3) | 23 → 23 (0) |
| config.get | 1212 → 1017 (-195) | 1497 → 1294 (-203) | 83 → 75 (-8) | 23 → 23 (0) |
| config.resolve_agent | 1435 → 1159 (-276) | 1684 → 1400 (-284) | 74 → 66 (-8) | 23 → 108 (+85) |
| project_tree | 246 → 316 (+70) | 180 → 315 (+135) | 63 → 63 (0) | 6 → 6 (0) |
| infra.read | 264 → 323 (+59) | 228 → 347 (+119) | 58 → 58 (0) | 6 → 6 (0) |
| convention.read | 284 → 346 (+62) | 253 → 380 (+127) | 63 → 63 (0) | 6 → 6 (0) |
| workflow_manual | 608 → 588 (-20) | 691 → 636 (-55) | 107 → 72 (-35) | 6 → 6 (0) |
| workflow_state | 608 → 452 (-156) | 663 → 491 (-172) | 85 → 69 (-16) | 6 → 6 (0) |
| playbook.read | 572 → 488 (-84) | 635 → 541 (-94) | 82 → 72 (-10) | 6 → 6 (0) |
| playbook.render | 1176 → 1087 (-89) | 1285 → 1180 (-105) | 93 → 77 (-16) | 6 → 6 (0) |
| Sum | 23103 → 21093 (-2010) | 27012 → 25535 (-1477) | 2458 → 2171 (-287) | 347 → 500 (+153) |
