---
title: "코드 모드 스키마 다이어트 배치 3: 코어·설정·문서·워크플로 (32개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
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
- **Layer 1:** `convention.read`, `infra.read`, `project_tree` have byte-for-byte identical `@brief` and `Description`; multiple Tier 1/2 tools exceed the tiered `@brief` caps (`80 B` / `96 B`); current `tools_golden.json` / `wsflow` wire baselines are `agenda.set` 1,421 B (1,425 B `wsflow`), `config.tune` 1,432 B (1,444 B `wsflow`, 6 B below cap), and `config.resolve_agent` 1,431 B (1,435 B `wsflow`).
- **Layer 2:** `todo.add` repeats the `before`/`after`/`ref_key` rule 4 times and `agenda.list` repeats `key`/`full` mutual exclusivity 3 times; `doc`, `runtime.read`, `session.children`, `ferrule`, `git.resolve_impl_branch`, `api.list`, and `config.{list,get,resolve_agent}` use raw `format?: string`; boilerplate `session_key` wording drifts on `git.resolve_impl_branch`, `session.children`, `workflow_manual`, `workflow_state`.
- **Layer 3:** `doc`, `ferrule`, and `api.list` carry `format` without `@returnShape`; `config.list` `Description` (469 B) overlaps its `@returnsGo` return shape.
- **Layer 4:** `session.children` omits leaf/delegate exclusion; `ferrule` omits lead-only note (while keeping its required obscure brief/bypass intact!).

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 0/1, `<= 96 B` for Tier 2 (`(68)`).
- Keep genuinely distinct optional `session_key` prose (`doc`, `do`, `call`, `config.{list,get,resolve_agent}`, `playbook.read`) under `Parameters:`, while normalizing pure boilerplate `session_key` variants so `Common:` folds them (`(67)`, `(73)`).
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 3 owns **3 opaque Tier 1 tools** (`compact` and `git.resolve_impl_branch` in `01_core.d.ts`; `config.resolve_agent` in `04_config.d.ts`). Add `@catalogReturn auto` on the 2 `@returnsGo` tools (`compact`, `config.resolve_agent`) and explicit `@catalogReturn <TS>` (1-level inline TS object) on `git.resolve_impl_branch` (`@returnShape`, 1 of the 6 `(70)` tools), funded by this batch's `@brief` trims.

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `00_common.d.ts`, `01_core.d.ts`, `04_config.d.ts`, `06_documents.d.ts`, and `12_workflow_playbook.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Protected pins (DO NOT break):**
  - `ferrule` brief (`"Reserved workflow primitive. See ws:workflow-manual before use."`, 63 B) and bypass (`TestToolCatalogTiersAndBudget`, `TestDocFerruleObscurityAndNamespace`).
  - `do` description substrings `"32 KiB"`, `"32 main tool calls"`, `"blobs"` (`cap_hints_test.go` `TestCodeModeLimitDisclosure`).
  - `compact` zero-arg/hint schema (`TestCompactZeroArgSchemaParity`, `compaction_lead_mode_test.go`).
  - `workflow_manual` `ws/` -> `wsflow/` rewrite check (`TestToolCatalogTiersAndBudget`) and `playbook.{read,render}` checks (`tool_schema_size_test.go`, `playbook_colon_spec_test.go`).
  - `doc_tool_test.go` (`TestDocFerruleObscurityAndNamespace` at line 490, `TestDocTextCompaction` at line 642) and `doc_return_shape_test.go`.
  - `config_tune_value_type_test.go`, `route_resolve_implement_test.go`, `session_children_scope_test.go`, `call_tool_test.go`; if Go tests are touched, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- **Testing host rule:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run local `go test` on Windows.

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Core, Config, Documents, and Workflow

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 32 `@brief` strings within `<= 80 B` (Tier 0/1) / `<= 96 B` (Tier 2) while preserving protected `ferrule`, `do`, `compact`, and `workflow_manual` pins.
   - Eliminate `Brief`–`Description` duplication across `06_documents.d.ts`, `01_core.d.ts`, `04_config.d.ts`, and `12_workflow_playbook.d.ts`.
   - Give headroom under `1,450 B` to `agenda.set` (1,421 B), `config.resolve_agent` (1,411 B), and `config.tune` (1,402 B).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Deduplicate cross-parameter rules in `todo.add` (`position`/`ref_key`) and `agenda.list` (`key`/`full`) so each rule is stated once cleanly.
   - Standardize canonical `format?: "text" | "json"` and boilerplate `session_key` wording (keeping genuinely distinct optional-`session_key` explanations intact).
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Add concise `@returnShape` / `@returnsGo` for `doc` if structured JSON is returned under `format: "json"` (verify `ferrule` bypass stays intact), but do not add `@returnShape` / `@returnsGo` to `api.list`: `01_core.d.ts:507` already declares `ReturnType: "string[]"`, and `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids `@returnShape` on `string[]`; update `doc_return_shape_test.go` `shaped != 92` (line 141) and `explicitTags != 28` (line 206) for `doc`. Trim prose in `config.list` that merely re-lists `ReturnShape` fields.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 3's 3 owned opaque Tier 1 tools funded by this batch's `@brief` trims: `@catalogReturn auto` on `compact` and `config.resolve_agent` (`@returnsGo`), and explicit `@catalogReturn <TS>` on `git.resolve_impl_branch` (`@returnShape`). Keep `tool_catalog_test.go`'s `compact` signature pin coherent.
4. **Layer 4 (Missing essentials):**
   - Document leaf/delegate exclusion on `session.children` (and confirm whether `infra.read`/`convention.read` accept open bundled stem names vs fixed list; keep `string` if extensible).
   - Audit every parameter across all 32 tools for missing defaults, mutual exclusions, or error semantics.
5. **Ratchet & baseline updates:**
   - Remove all 32 tools in these 5 files from the Child 1 ratchet allowlists.
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`; verify full `./internal/mcp/... ./cmd/ws-toolgen/...` on `w5090`, including `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) and unchanged catalog byte caps (`12,000 B` Tier 1 / `30,000 B` full lead).

**Verification boundary:**
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass on `w5090` (including `tsc --noEmit` and unchanged `12,000 B`/`30,000 B` catalog caps) with zero tools from these 5 files left in any ratchet allowlist; if Go test files are touched, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 32 tools (including the 3 enabled Tier 1 `CatalogReturn` projections).
