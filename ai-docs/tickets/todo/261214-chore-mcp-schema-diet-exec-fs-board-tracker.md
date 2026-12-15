---
title: "코드 모드 스키마 다이어트 배치 2: 실행·파일·보드·트래커 (34개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
---

# MCP Schema Diet Batch 2: Execution, Filesystem, Board, and Tracker (34 Tools)

## Background

This is Child 2 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering the highest-impact byte-cap offenders, empty-parameter tools, and `ReturnShape` bloat across two disjoint schema SoT files (34 tools total):
- `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` (22 tools: 10 Tier 0, 12 Tier 2 — `exec.*`, `fs.*`, `web.*`)
- `agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts` (12 tools: 1 Tier 0, 2 Tier 1, 9 Tier 2 — `whiteboard.*`, `tracker.*`, `wiki.*`, `git.search`)

Key baseline defects in these 2 files:
- **Layer 1:** `exec.shell` (`@brief` 241 B) and `exec.run` (167 B) copy almost all of `Description` into `@brief`; `exec.spawn`/`status`/`result`/`abort`/`raw.*` and `fs.edit`/`fs.write` duplicate `@brief` and `Description`; current wire baselines are `tracker.ui` (1,896 B) and `git.search` (1,816 B), both above `1,450 B`.
- **Layer 2:** Current `tools_golden.json` / `tool_schema_size_test.go:231-236` wire baselines are `fs.read` 2,566 B (2,570 B allowlist), `fs.grep` 2,507 B (2,511 B allowlist, lowered in `a094100401`), and `fs.glob` 2,083 B (2,087 B allowlist); these tools and `fs.list` stuff 441–830 B JSON schema essays into `format`'s parameter description; `whiteboard.explore`, `whiteboard.read_referenced`, `tracker.query`, `wiki.{query,update}` declare `format?: string` instead of canonical `"text" | "json"`; `tracker.show`, `tracker.ui`, `git.search` use non-canonical `session_key` descriptions.
- **Layer 3:** `tracker.query` carries a 6,329 B single-line `@returnShape` duplicating sub-objects inline (15.5% of total `ReturnShape` across all 175 tools); `fs.{read,grep,glob,list,edit,write}` and `whiteboard.read_referenced` lack `@returnShape`.
- **Layer 4:** `exec.locked` has **21/23** parameters with empty descriptions on wire (**22/23** in `.d.ts` because `session_key` at `02_execution.d.ts:124` is empty in TypeScript and filled on wire by `withSessionKeyToolSchemas`; commit `27813fa8be` added `reason?: string` at `02_execution.d.ts:137-138`); `exec.stop` (`dd243e9d5c`, `02_execution.d.ts:153-155`) is now a prefix duplicate rather than an exact duplicate; `whiteboard.query` has **13/20** empty parameter descriptions plus raw `string` for Go-verified closed enums `status` (`"open" | "answered" | "assumed" | "commented" | "withdrawn" | "superseded"`) and `fields` (`"options" | "recommendation" | "rationale" | "answer" | "answered_at" | "answer_quote" | "links"`); `fs.grep` still has 2/14 empty parameters because commit `a094100401` added `context_lines` and intentionally dropped bounds prose from `before` and `after` (`02_execution.d.ts:308-311`), so retain that wire-size consolidation or use brief `@wireOmit` doc-only notes while staying under 1,450 B; `fs.edit.edits` has an empty description, `fs.*` omits warning about `ws/do` returning text by default (`ReturnType: "string"`), and `tracker.{show,ui}` omit top-level-lead/support gating.

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only; `fs.*` keeps `ReturnType: "string"` while moving JSON shapes into `@returnShape` (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 0/1, `<= 96 B` for Tier 2 (`(68)`).
- Use `@wireOmit` / `@wireDesc` from `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` so `exec.locked`, `whiteboard.query`, `fs.*`, `tracker.ui`, and `git.search` stay `<= 1,450 B` on `tools/list` while providing full parameter docs in `ws/doc` (`(66)`).
- **Zero opaque Tier 1 tools in Child 2 (`(74)`/`(76)`):** `02_execution.d.ts` (0 Tier 1) and `08_board_tracker.d.ts` (2 non-opaque Tier 1 tools) own **0** of the 29 opaque Tier 1 tools, so Child 2 adds no `@catalogReturn` tags while its `@brief` trims contribute ambient catalog headroom for Children 3–5 and Child 7's 29/29 lock.

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `02_execution.d.ts` and `08_board_tracker.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `server_fs_json_test.go` (`TestFSJSONDocumentationAndDoParity` asserts `ReturnType == "string"`, `!shouldAutoInjectJSONFormat`, and `"Direct MCP: JSON text; ws/do: object."`), `do_tool_test.go` (`TestDoAutoInjectJSONFormatParity` checks `whiteboard.read_referenced` = `string`), `whiteboard_tools_test.go`, and `exec_turn_end_test.go`; for any `@returnShape` additions on `fs.*` / `whiteboard.read_referenced`, update `doc_return_shape_test.go` (`TestDocReturnShapePreservesExistingSurfaces` requires `shaped != 92` at line 141 and `TestDocReturnShapeBindings` requires `explicitTags != 28` at line 206). If Go test files are modified, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- **Testing host rule:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run local `go test` on Windows.

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for `02_execution.d.ts` and `08_board_tracker.d.ts`

1. **Layer 1 (`@brief` & `Description`):**
   - Compress all 34 `@brief` strings to `<= 80 B` (Tier 0/1) / `<= 96 B` (Tier 2), focusing on non-inferable behavior and caveats (especially `exec.shell`, `exec.run`, `exec.spawn`, `exec.result`).
   - Remove `Brief`–`Description` duplication and internal implementation clutter; keep `exec.locked` concise on wire via `@wireDesc` where needed.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Standardize `format` to canonical `"text" | "json"` where applicable and normalize non-canonical `session_key` boilerplate (`tracker.show`, `tracker.ui`, `git.search`) so `docCommonParameter` folds them cleanly.
   - Check `exec.result.timeout_seconds` integer/float semantics and eliminate tautological input prose.
3. **Layer 3 (`ReturnShape`):**
   - Move `fs.{read,grep,glob,list,edit,write}` JSON output schemas out of `format` descriptions into `@returnShape` while keeping `ReturnType: "string"` and preserving `"Direct MCP: JSON text; ws/do: object."` (updating `server_fs_json_test.go` only if wording location shifts cleanly).
   - Factor `tracker.query`'s 6,329 B single-line `@returnShape` into readable, deduplicated local named sub-types (`type TrackerSync = ...`, etc., or `@returnsGo` if Go structs exist) without dropping required contract fields. Add `@returnShape` for `whiteboard.read_referenced` if it returns structured JSON under `format: "json"`.
4. **Layer 4 (Missing essentials & `1,450 B` cap):**
   - Restore concise, readable parameter descriptions on all 21 empty `exec.locked` params (including `sync_mode`, `sync_dirs`, `fetch_dest`, `profile`, `job_breakaway`, `mode: "hold"` return/release semantics), all 13 empty `whiteboard.query` params (`since` format, `id`/`ids`, `entry`/`panel`, `depth` differences, `payload`), and `fs.edit.edits`, using `@wireOmit` so `tools/list` stays well under `1,450 B`.
   - Narrow `whiteboard.query.status` and `whiteboard.query.fields` to their Go-verified closed literal unions (`wswhiteboard/query.go`, `store.go`).
   - Document `fs.*` text-default behavior inside `ws/do` (explicit `format: "json"` needed for structured object) and `tracker.{show,ui}` top-level-lead/support gates.
   - Bring `fs.read`, `fs.grep`, `fs.glob`, `tracker.ui`, and `git.search` under `<= 1,450 B` on `tools/list` using `@wireOmit`/`@wireDesc` and prose diet.
5. **Ratchet & baseline updates:**
   - Remove all 34 tools in `02_execution.d.ts` and `08_board_tracker.d.ts` from the Child 1 ratchet allowlists (`@brief` cap, Brief/Desc dedup, and `1,450 B` byte cap).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`; verify full `./internal/mcp/... ./cmd/ws-toolgen/...` on `w5090`, including `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) and unchanged catalog byte caps (`12,000 B` Tier 1 / `30,000 B` full lead).

**Verification boundary:**
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass on `w5090` (including `tsc --noEmit` and unchanged `12,000 B`/`30,000 B` catalog caps) with zero tools from `02_execution.d.ts` or `08_board_tracker.d.ts` left in any ratchet allowlist; if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 34 tools (noting 0 opaque Tier 1 tools in this batch).
