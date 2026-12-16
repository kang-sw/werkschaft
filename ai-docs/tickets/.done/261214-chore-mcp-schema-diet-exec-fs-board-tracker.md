---
title: "코드 모드 스키마 다이어트 배치 2: 실행·파일·보드·트래커 (34개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 7664949fec8e0f34
sage-review-design-reviewed: 7664949fec8e0f34
completed: 2026-12-16
---

# MCP Schema Diet Batch 2: Execution, Filesystem, Board, and Tracker (34 Tools)

## Background

This is Child 2 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering the highest-impact byte-cap offenders, empty-parameter tools, and `ReturnShape` bloat across two disjoint schema SoT files (34 tools total):
- `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` (22 tools: 10 Tier 0, 12 Tier 2 — `exec.*`, `fs.*`, `web.*`)
- `agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts` (12 tools: 1 Tier 0, 2 Tier 1, 9 Tier 2 — `whiteboard.*`, `tracker.*`, `wiki.*`, `git.search`)

Key baseline defects in these 2 files:
- **Layer 1:** `exec.shell` (`@brief` 241 B) and `exec.run` (167 B) copy almost all of `Description` into `@brief`; `exec.spawn`/`status`/`result`/`abort`/`raw.*` and `fs.edit`/`fs.write` duplicate `@brief` and `Description`; current wire baselines are `tracker.ui` (1,896 B) and `git.search` (1,816 B), both above `1,450 B`.
- **Layer 2:** Current `tools_golden.json` / `tool_schema_size_test.go:231-236` wire baselines are `fs.read` 2,566 B (2,570 B allowlist), `fs.grep` 2,507 B (2,511 B allowlist, lowered in `a094100401`), and `fs.glob` 2,083 B (2,087 B allowlist); these tools and `fs.list` stuff 441–830 B JSON schema essays into `format`'s parameter description; `whiteboard.explore`, `whiteboard.read_referenced`, `tracker.query`, `wiki.{query,update}` declare `format?: string` (`whiteboard.explore` rejects `"text"` at `whiteboard_explore.go#L68-L73`, `tracker.query` at `tracker_query.go#L43-L49` and `whiteboard.read_referenced` at `whiteboard_read_referenced.go#L276` also accept `""`, `wiki.{query,update}` at `wiki_tools.go#L111,L373` use `wantsJSON` at `server_util.go#L23-L25`, and `do_tool.go#L240-L251` rejects non-enum literals); `tracker.show`, `tracker.ui`, `git.search` (`08_board_tracker.d.ts#L345,L365,L408`) use `"Caller's ws session key."` instead of `"Your ws session key."` (already folded by `docCommonParameter` at `doc_tool.go#L330`).
- **Layer 3:** `tracker.query` carries a 6,329 B single-line `@returnShape` duplicating sub-objects inline (15.5% of total `ReturnShape` across all 175 tools); `fs.{read,grep,glob,list,edit,write}` and `whiteboard.read_referenced` lack `@returnShape`.
- **Layer 4:** `exec.locked` has **21/23** parameters with empty descriptions on wire (**22/23** in `.d.ts` because `session_key` at `02_execution.d.ts:124` is empty in TypeScript and filled on wire by `withSessionKeyToolSchemas`; commit `27813fa8be` added `reason?: string` at `02_execution.d.ts:137-138`); `exec.stop` (`dd243e9d5c`, `02_execution.d.ts:153-155`) is now a prefix duplicate rather than an exact duplicate; `whiteboard.query` has **13/20** empty parameter descriptions plus raw `string` for Go-verified closed enums `status` (`"open" | "answered" | "assumed" | "commented" | "withdrawn" | "superseded"`, exact match via `requiredEnum` at `wswhiteboard/query.go#L554-L583,L644-L654` with no trimming, lowercasing, or alias normalization) and `fields` (`"options" | "recommendation" | "rationale" | "answer" | "answered_at" | "answer_quote" | "links"`, also exact match via `stringList`/`requiredEnum`); `fs.grep` still has 2/14 empty parameters because commit `a094100401` added `context_lines` and intentionally dropped bounds prose from `before` and `after` (`02_execution.d.ts:308-311`), so retain that wire-size consolidation or use brief `@wireOmit` doc-only notes while staying under 1,450 B; `fs.edit.edits` has an empty description, `fs.*` omits warning about `ws/do` returning text by default (`ReturnType: "string"`), and `tracker.{show,ui}` already state `"For a store's support conversation only."` in `Description` (`08_board_tracker.d.ts#L339,L359`) while refusing top-level leads (`tracker_show.go#L29-L31`, `tracker_ui.go#L35-L37`) — only their `@brief` tags (`08_board_tracker.d.ts#L341,L361`) omit support-conversation-only gating.

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only; `fs.*` keeps `ReturnType: "string"` while moving JSON shapes into `@returnShape` (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 0/1, `<= 96 B` for Tier 2 (`(68)`).
- Use `@wireOmit` / `@wireDesc` from `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` so `exec.locked`, `whiteboard.query`, `fs.*`, `tracker.ui`, and `git.search` stay `<= 1,450 B` on `tools/list` while providing full parameter docs in `ws/doc` (`(66)`).
- **Zero opaque Tier 1 tools in Child 2 (`(74)`/`(76)`):** `02_execution.d.ts` (0 Tier 1) and `08_board_tracker.d.ts` (2 non-opaque Tier 1 tools) own **0** of the 29 opaque Tier 1 tools, so Child 2 adds no `@catalogReturn` tags. Count `@brief` savings only in this batch per (4228).
- (4205) Retain `format?: string` on the five Layer 2 tools. None accepts exactly `"text" | "json"` and `do_tool.go:240-251` enforces schema literals before dispatch. Decision (63) protects the existing accepted inputs.
- (4206) Keep the declared `fields` array in `08_board_tracker.d.ts:54` under (63). `wswhiteboard/query.go:127-131,554-583` accepts scalars too, but widening the schema would newly admit a scalar in `ws/do`. Leave direct handler behavior intact.
- (4211) Option A supersedes the funding rule in (74). Publish all 29 Tier 1 projections across Batches 3–5 with disjoint `.d.ts` ownership and readable catalog formatting.
- (4224)/(4226) Preserve the working limits in `tool_catalog_test.go` (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1). Only Batch 7 tightens the cap literals.
- (4225) Require matching accepted inputs in direct Go handlers and `ws/do` preflight before narrowing any type. Keep incompatible types unchanged and document accepted values. Check both the 1,450 B wire limit and all four catalog budgets.
- (4227)/(4228) Plan for net growth of at most 226 / 0 B (each lead fixture / worker Tier 1) against the same base, counting only this batch’s savings. Include the estimated +226 B from `whiteboard.query` input literals. No return projections belong to this batch.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Disjoint file ownership:** Edit ONLY `02_execution.d.ts` and `08_board_tracker.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `server_fs_json_test.go` (`TestFSJSONDocumentationAndDoParity` asserts `ReturnType == "string"`, `!shouldAutoInjectJSONFormat`, and `"Direct MCP: JSON text; ws/do: object."`), `do_tool_test.go` (`TestDoAutoInjectJSONFormatParity` checks `whiteboard.read_referenced` = `string`), `whiteboard_tools_test.go`, and `exec_turn_end_test.go`; for any `@returnShape` additions on `fs.*` / `whiteboard.read_referenced`, update `doc_return_shape_test.go` (`TestDocReturnShapePreservesExistingSurfaces` requires `shaped != 92` at line 141 and `TestDocReturnShapeBindings` requires `explicitTags != 28` at line 206). If Go test files are modified, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
- (4229) Before dispatch, require `git merge-base --is-ancestor 6a1c864123 <base>` to succeed on the actual implementation base. The separate cap change landed in `749314b991`.
- **Testing host rule (3909):** Check `exec.lock_profiles` via `ws/config.get` and `local-machine-context.local.md`. Use the configured remote offload profile with `ws/exec.locked` when available. Otherwise omit `profile` for local `ws/exec.locked` on an approved Go host. Do not run local `go test` on Windows.

## Prior Decisions

- bf736c5a (2026-12-13, commit): "Leave 02_execution.d.ts as supplied by develop; known exec.shell schema-cap issue is outside scope." — bearing: supports
- 261214-feat-exec-locked-reason-and-lock-history-persistence (2026-12-15, commit): "Owner standing decision (3788)=a (auto-merge on develop) and (4021)=a (exec.locked reason + SQLite lock-history persistence)." — bearing: constrains
- 800a3220 (2026-12-10, commit): "Keep filesystem catalog tiers unchanged to preserve eager catalog and schema budgets; doc reports effective direct tiers and supplements discovery from the permission-filtered direct surface..." — bearing: constrains
- a0941004 (2026-12-15, commit): "(4048)=a / (4204)=a: context_lines is parsed with exactIntegerArgument, clamped 0..20 BEFORE being used as the fallback for before/after, so context_lines:-1 + before:2 yields before=2, after=0..." — bearing: constrains
- 13bb44b5 (2026-12-13, commit): "Sweep S1 fix: commit 70b78b5297 pushed exec.locked to 1472 B (ws) / 1476 B (wsflow) against the 1450 B toolSchemaByteCap." — bearing: constrains
- 261209-feat-exec-locked-ga-schema-polish-and-prompt-promotion (2026-12-11, commit): "Phase 1 of 261209-feat-exec-locked-ga-schema-polish-and-prompt-promotion; includes the lead supplied uncommitted schema spine. Graduate discovery while preserving synthetic dev-only gating..." — bearing: constrains
- 153f2cf4 (2026-12-10, commit): "handleWhiteboardQuery renders an item query once via wswhiteboard.FormatQueryOutput and observes only out.PrintedIDs: items outside the page or whose title line the byte cap cut are NOT marked seen..." — bearing: supports
- 261206-feat-ws-doc-go-struct-return-type-codegen (2026-12-06, commit): "Keep ReturnType, brief catalog, overview fields, and ws/do JSON format injection byte-identical; separate additive ReturnShape metadata documents all 87 generic tools." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 02_execution.d.ts, 08_board_tracker.d.ts, tools_generated.go, testdata/tools_golden.json, testdata/return-shapes/baseline.json, tool_ratchet_test.go, tool_schema_size_test.go, doc_return_shape_test.go, server_fs_json_test.go |
| scope.surface | public-interface | MCP tools/list, ws/doc, and tool-catalog schemas for 34 ws/wsflow tools in package mcp |
| scope.new_public_symbol | no | none; updates 34 existing tool schemas and test allowlists/fixtures only |
| scope.new_type_contract | yes | narrows whiteboard.query status/fields to exact closed enums, adds @returnShape on fs.* and whiteboard.read_referenced, and factors tracker.query @returnShape |
| scope.test_surface | existing | tool_ratchet_test.go, tool_schema_size_test.go, doc_return_shape_test.go, server_fs_json_test.go, do_tool_test.go, whiteboard_tools_test.go, exec_turn_end_test.go, return_shape_maps_test.go, tool_catalog_test.go |
| complexity.reuse_points | confirmed | @wireOmit/@wireDesc, docCommonParameter, and returnShapeCoveragePolicy from Child 1 (toolgen/generate.go, doc_tool.go, doc_return_shape_test.go) |
| complexity.side_effect_risk | moderate | edits 34 core execution, filesystem, board, and tracker tool definitions plus shared tools_generated.go, golden, and baseline fixtures |
| risk.correctness | moderate | refactored tracker.query @returnShape and 7 new @returnShape tags must match runtime JSON under TestReturnShapeExplicitContracts and TestFSJSONDocumentationAndDoParity |
| risk.fit | moderate | keeps tools_generated.go, tools_golden.json, baseline.json, and cross-file test pins coherent across ws and wsflow namespaces |
| risk.test | moderate | 1,450 B wire cap, <=80/96 B brief caps, doc_return_shape_test.go counts, TestReturnShapeExplicitContracts, TestToolCatalogTiersAndBudget, and tsc --noEmit in the approved environment |
| risk.security_or_contract | moderate | T0 wire/validation parity on exec.locked and format string/enum enforcement in ws/do, ws/do fs.* text-default parity, and tracker.{show,ui} support-only gating |

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for `02_execution.d.ts` and `08_board_tracker.d.ts`

1. **Layer 1 (`@brief` & `Description`):**
   - Compress all 34 `@brief` strings to `<= 80 B` (Tier 0/1) / `<= 96 B` (Tier 2), focusing on non-inferable behavior and caveats (especially `exec.shell`, `exec.run`, `exec.spawn`, `exec.result`).
   - Remove `Brief`–`Description` duplication and internal implementation clutter; keep `exec.locked` concise on wire via `@wireDesc` where needed.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Document the five `format` contracts from Layer 2 in parameter prose, retaining their string types. Preserve existing `session_key` folding on `tracker.show`, `tracker.ui` and `git.search` under (73).
   - Check `exec.result.timeout_seconds` integer/float semantics (`number` matches `durationFromSeconds` at `server_exec_hosted.go#L385` / `server_util.go#L284-L307`) and eliminate tautological input prose.
3. **Layer 3 (`ReturnShape`):**
   - Move `fs.{read,grep,glob,list,edit,write}` JSON output schemas out of `format` descriptions into `@returnShape` while keeping `ReturnType: "string"` and preserving `"Direct MCP: JSON text; ws/do: object."` (updating `server_fs_json_test.go` only if wording location shifts cleanly).
   - Factor `tracker.query`'s 6,329 B single-line `@returnShape` into readable, deduplicated local named sub-types (`type TrackerSync = ...`, etc., or `@returnsGo` if Go structs exist; `trackerStoreListJSON` at `tracker_query.go#L275-L296` returns `map[string]any`, while `parseReturnShape` at `return_shape_validator_test.go#L187-L227` supports local `type` definitions) without dropping required contract fields. Add `@returnShape` for `whiteboard.read_referenced` for structured JSON under `format: "json"` (returns `boardReferencedText` or image `{ path, mime_type, bytes }` per `whiteboard_read_referenced.go#L315-L318,L327-L329,L341-L350`).
4. **Layer 4 (Missing essentials & `1,450 B` cap):**
   - Restore concise, readable parameter descriptions on all 21 empty `exec.locked` params (including `sync_mode`, `sync_dirs`, `fetch_dest`, `profile`, `job_breakaway`, `mode: "hold"` return/release semantics), all 13 empty `whiteboard.query` params (`since` format, `id`/`ids`, `entry`/`panel`, `depth` differences, `payload`), and `fs.edit.edits`, using `@wireOmit` so `tools/list` stays well under `1,450 B`.
   - Narrow `whiteboard.query.status` (scalar or array) and `fields` (array) to the verified literals above, preserving their existing containers and the `payload` path. Check scalar, array and invalid-value cases through direct MCP and `ws/do`.
   - Document `fs.*` text-default behavior inside `ws/do` (explicit `format: "json"` needed for structured object) and reflect `tracker.{show,ui}` support-conversation-only gating (refusing top-level leads per `tracker_show.go#L29-L31`, `tracker_ui.go#L35-L37`) in their `@brief` tags.
   - Bring `fs.read`, `fs.grep`, `fs.glob`, `tracker.ui`, and `git.search` under `<= 1,450 B` on `tools/list` using `@wireOmit`/`@wireDesc` and prose diet.
5. **Ratchet & baseline updates:**
   - Remove all 34 tools in `02_execution.d.ts` and `08_board_tracker.d.ts` from the Child 1 ratchet allowlists (`@brief` cap, Brief/Desc dedup, and `1,450 B` byte cap).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` from the merged declarations at integration. Review fixture diffs, including `conv-board.txt` if affected, and reconcile shared counts and ratchets against the current base.

**Verification boundary:**
- Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit` available and `TestToolCatalogTiersAndBudget` for all four (4211) working limits. Record before/after bytes and signed deltas for each fixture, including inputs, returns and briefs. Check (4228) against the base and recheck on integration. Verify accepted and rejected enum examples through both direct calls and `ws/do`, and measure the wire schemas in `ws` and `wsflow`.
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass with zero tools from `02_execution.d.ts` or `08_board_tracker.d.ts` left in any ratchet allowlist; if Go test files are modified, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 34 tools (noting 0 opaque Tier 1 tools in this batch).

### Result (876a4753c9) - 2026-12-16

Implemented all 34 declarations in `876a4753c9` and repaired caller guidance in `77b6b89c01`. Regenerated the catalog, golden definitions and return-shape baseline. No batch entries remain in any of the three ratchet allowlists. The largest wire definitions measure 1,439 B in ws and 1,443 B in wsflow.

- Preserved all return types. The six filesystem tools and `whiteboard.read_referenced` still default to text and require explicit JSON for structured output. Seven new explicit shapes bring the catalog to 99 shaped tools (64 Go, 35 explicit). Factoring `tracker.query` reduced its shape from 6,329 to 5,967 B with identical TypeScript types.
- Kept the five open format strings. Only flat `whiteboard.query` status and fields gained exact enum literals. Direct calls still accept scalar fields. Code Mode still requires flat fields arrays and accepts scalar fields within payload. Payload takes precedence over valid flat inputs. As with sibling enums, Code Mode rejects invalid flat literals even when payload is present. The lead confirmed that contradictory invalid arguments are outside the supported T0 contract.
- Kept wiki search, recovery and Git root selection on the wire for support profiles without `ws/doc`. Corrected the outdated seven-day reference to the 180-day registry window. Verified direct grep text defaults to 100 and an explicit limit can return 101 short matches within 4 KiB.

#### Catalog budgets

Bytes against `a7d95a07ad`. Each cell gives before → after (signed change). This batch owns zero opaque Tier 1 tools. No return projections or budget changes. Recheck the combined fixtures during sequential integration.

Fixture | Briefs | Inputs | Returns | Total | Limit
---|---:|---:|---:|---:|---:
Standard lead | 7220→7158 (−62) | 7433→7659 (+226) | 1668→1668 (+0) | 21484→21648 (+164) | 28000
Full lead | 9113→9051 (−62) | 11760→11986 (+226) | 2212→2212 (+0) | 29568→29732 (+164) | 32500
Tier 1 lead | 3734→3722 (−12) | 4095→4321 (+226) | 845→845 (+0) | 11151→11365 (+214) | 14000
Worker Tier 1 | 2473→2473 (+0) | 2135→2135 (+0) | 509→509 (+0) | 6709→6709 (+0) | 8500

#### Per-tool measurements

Before → after in bytes. Wire totals fell from 34,266 to 30,350 in ws and from 34,306 to 30,470 in wsflow. The doc column measures rendered detail. Each isolated `<tool-catalog>` includes its own scaffolding, so those entries cannot be summed to obtain a fixture total.

Tool | ws | wsflow | ws/doc | Isolated catalog
---|---:|---:|---:|---:
exec.spawn | 849→865 | 849→865 | 920→1025 | 347→295
exec.shell | 1418→1418 | 1418→1418 | 1818→1649 | 591→422
exec.run | 1300→1300 | 1300→1300 | 1638→1547 | 479→388
exec.locked | 1446→1392 | 1450→1396 | 2235→3846 | 683→662
exec.stop | 449→449 | 449→449 | 391→459 | 193→188
exec.tail | 1107→1080 | 1107→1080 | 1166→1214 | 309→273
exec.list | 234→275 | 234→275 | 165→261 | 150→149
exec.write | 530→530 | 530→530 | 475→527 | 215→202
fs.read | 2566→1356 | 2570→1372 | 2727→3017 | 264→273
fs.grep | 2507→1431 | 2511→1443 | 2793→3271 | 433→433
fs.glob | 2083→1344 | 2087→1356 | 2182→2360 | 274→259
fs.list | 1251→1082 | 1255→1094 | 1276→1268 | 220→209
fs.edit | 1110→1169 | 1110→1177 | 1244→1484 | 307→294
fs.write | 739→733 | 739→741 | 714→872 | 256→229
web.fetch | 347→347 | 347→347 | 380→405 | 185→210
web.research | 739→739 | 739→739 | 789→759 | 219→189
exec.status | 324→368 | 324→368 | 267→366 | 188→177
exec.result | 549→530 | 549→530 | 508→580 | 284→239
exec.abort | 332→332 | 332→332 | 274→338 | 196→185
exec.raw.tail | 554→554 | 554→554 | 554→618 | 291→273
exec.raw.read | 614→614 | 614→614 | 649→696 | 293→273
exec.raw.grep | 886→886 | 886→886 | 965→1045 | 369→362
whiteboard.update | 372→372 | 376→376 | 405→393 | 202→190
whiteboard.query | 1388→1409 | 1392→1417 | 2061→4419 | 587→813
whiteboard.explore | 1082→1158 | 1086→1166 | 1362→1439 | 259→264
whiteboard.read_referenced | 967→1104 | 967→1112 | 1084→1455 | 233→227
whiteboard.load | 487→487 | 487→487 | 484→510 | 172→198
tracker.update | 448→448 | 452→452 | 502→479 | 223→200
tracker.query | 522→591 | 526→599 | 6987→6660 | 255→223
wiki.query | 1435→1418 | 1435→1422 | 2286→2456 | 429→408
wiki.update | 1442→1439 | 1442→1443 | 1845→1986 | 457→452
tracker.show | 477→473 | 477→473 | 418→504 | 202→206
tracker.ui | 1896→1296 | 1896→1296 | 2058→1696 | 415→406
git.search | 1816→1361 | 1816→1361 | 2025→1950 | 365→358

#### Verification

- `ws-toolgen -check`, `tsc --noEmit --strict` for old/new tracker type equality, all 25 focused MCP tests including both catalog TypeScript tests, byte caps, direct and Code Mode parity, and both wait and Windows guards passed with no skips or warnings.
- Locked `go test -timeout 40m -json ./internal/mcp/... ./cmd/ws-toolgen/...` passed on the repaired head. 6,443 tests and subtests passed, 11 skipped (three Windows, seven opt-in, one compatibility fixture), zero warnings.
- Full correctness, fit, test and performance review covered `a7d95a07ad..876a4753c9` and `876a4753c9..77b6b89c01`. No Critical or Important findings remain. Three Minor test suggestions concern scalar rationale output, optional scan and paging metadata, and checking the board image block alongside JSON metadata.
