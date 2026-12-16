---
title: "코드 모드 스키마 다이어트 배치 4: Git·워크트리·노트·메일박스 (25개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
related:
  261214-feat-rationale-query-compact-high-signal-output: sibling adding rationale.query cursor and detail inputs
  261215-bug-mailbox-recv-empty-json-array: sibling owning mailbox.recv nullability
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 222868dc15805c54
sage-review-completeness-reviewed: 222868dc15805c54
completed: 2026-12-16
---

# MCP Schema Diet Batch 4: Git, Worktrees, Notes, and Mailbox (25 Tools)

## Background

This is Child 4 of `261214-epic-mcp-schema-diet-and-gap-audit`, covering the highest-concentration Tier 1 core workspace files (25 tools total: 19 Tier 1, 6 Tier 2):
- `agents-plugin-tool/internal/mcp/toolsot/05_git_worktree.d.ts` (13 tools: `git.{status,diff,log,followups,merge_base,merge_plan,merge,commit}`, `worktree.{acquire,release,remove,list}`, `rationale.query`)
- `agents-plugin-tool/internal/mcp/toolsot/07_notes.d.ts` (5 tools: `note.{write,query,erase,mute,unmute}`)
- `agents-plugin-tool/internal/mcp/toolsot/09_mailbox.d.ts` (7 tools: `mailbox.{send,recv,history,read,recipients,lookup_peers,workspace_peers}`)

Key baseline defects in these 3 files:
- **Layer 1:** `worktree.remove` (877 B) and `worktree.list` (731 B) explain internal implementation details (`.trash`, quarantine, async deletion, provisioning lock internals) and re-list return fields already printed in `@returnsGo`; `rationale.query` (1,447 B), `git.commit` (1,443 B), `note.write` (1,448 B), `git.merge` (1,418 B), and `worktree.remove` (1,349 B) sit at the `1,450 B` cliff (2–7 B headroom!); Tier 1 `@brief` strings exceed `80 B`.
- **Layer 2:** `note.{erase,mute,unmute}` and `mailbox.lookup_peers` restate all enum literals already present in their TypeScript union types; 24/25 tools declare raw `format?: string` (and `git.merge_plan.format` has empty description + `"default": "text"`).
- **Layer 3:** `worktree.list` and `worktree.remove` duplicate `@returnsGo` struct fields in `Description`; `note.{erase,mute,unmute}` return `string[]` with `format` and no `@returnShape`.
- **Layer 4:** `git.commit` omits leaf-blocked restriction, `git.merge` omits lead-only restriction, and `note.{write,erase,mute,unmute}` omit top-level-lead-only restriction (`server_inventory.go`).

## Decisions

Follows cross-child decisions `(60)`–`(74)` and `(76)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tiered `@brief` byte caps: `<= 80 B` for Tier 1 (19 tools here), `<= 96 B` for Tier 2 (6 tools) (`(68)`).
- Keep `mailbox.send`'s `mailboxSendAttachmentDoc` / attachment guidance coherent with `doc_return_shape_test.go` (or update the test pin intentionally if text is tightened cleanly without losing contract info).
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 4 owns **19 opaque Tier 1 tools** (16 `@returnsGo` + 3 `@returnShape`): 12 in `05_git_worktree.d.ts` (`git.{status,diff,log,followups,merge_base,merge_plan,merge,commit}`, `worktree.{acquire,release,remove,list}`), 2 in `07_notes.d.ts` (`note.write`, `note.query`), and 5 in `09_mailbox.d.ts` (`mailbox.{recv,history,read,send,recipients}`). Add `@catalogReturn auto` on the 16 `@returnsGo` tools and explicit `@catalogReturn <TS>` on the 3 `@returnShape` tools (`note.query`, `mailbox.send`, `mailbox.recipients`) under (4211). (Note: `git.resolve_impl_branch` lives in `01_core.d.ts` and is handled by Child 3.)
- (4210) Keep all 24 `wantsJSON` inputs as `format?: string` per (63). `server_util.go:23-25` accepts case and whitespace variants and other strings as text, while `do_tool.go:174-176,240-253` would reject nonliteral values before dispatch.
- (4211) Option A supersedes the funding rule in (74). Publish all 29 Tier 1 projections across Batches 3–5 with disjoint `.d.ts` ownership and readable catalog formatting. Rejected: whitespace compression in `RenderBriefCatalog` and serializing batches to borrow headroom.
- (4224)/(4226) Preserve the working limits in `tool_catalog_test.go` (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1). Only Batch 7 tightens the cap literals.
- (4225) Require matching accepted inputs in direct Go handlers and `ws/do` preflight before narrowing any type. Keep incompatible types unchanged and document accepted values. Check both the 1,450 B wire limit and all four catalog budgets.
- (4227)/(4228) Plan for net growth of at most 2,000 / 1,211 B (each lead fixture / worker Tier 1) against the same base, counting only this batch’s savings. Auto projections add an estimated 1,740 / 887 B. Allocate +324 B on both sides for `note.query` (+107), `mailbox.send` (+146) and `mailbox.recipients` (+71). Trim at least 64 B from this batch’s lead briefs to offset the projected excess. For explicit projections select caller-essential top-level keys with accurate optionality and array/union branches. Keep complete shapes in `ws/doc`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Disjoint file ownership:** Edit ONLY `05_git_worktree.d.ts`, `07_notes.d.ts`, and `09_mailbox.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `doc_return_shape_test.go` (`mailboxSendAttachmentDoc`), `git_merge_test.go`, `rationale_query_test.go`, `note_tools_test.go`, `mailbox_fanout_test.go`, `do_tool_test.go` (`TestDoAutoInjectJSONFormatParity`), and `tool_catalog_test.go` (four working budgets under (4211)).
- (4229) Before dispatch, require `git merge-base --is-ancestor 6a1c864123 <base>` to succeed on the actual implementation base. The separate cap change landed in `749314b991`.
- **Testing host rule (3909):** Check `exec.lock_profiles` via `ws/config.get` and `local-machine-context.local.md`. Use the configured remote offload profile with `ws/exec.locked` when available. Otherwise omit `profile` for local `ws/exec.locked` on an approved Go host. Do not run local `go test` on Windows.

## Prior Decisions

- 261215-bug-mailbox-recv-empty-json-array (2026-12-15, Decisions): "Empty `mailbox.recv` JSON becomes `[]` and the `| null` `@returnsGo` branch is removed." — bearing: constrains
- `6a1c864123` (2026-12-15) established the four working caps under (4211) in `tool_catalog_test.go:288-295` — bearing: constrains
- 261214-epic-mcp-schema-diet-and-gap-audit (2026-12-14, Cross-Child Decisions): "`@catalogReturn auto` opts a `@returnsGo` tool into `renderShallowShape`, and `@catalogReturn <TS>` gives an explicit 1-level inline TS shape, which is the only path for `@returnShape` tools." — bearing: supports
- db66e508 (2026-12-14, commit): "ticket brief cap is defined after namespace expansion; namespaceText(brief, \"wsflow\") adds 4 B per ws reference, so the ratchet now measures max(raw, wsflow-expanded)." — bearing: constrains
- 6d3489e8 (2026-12-14, commit): "each allowlist records exact current measured ceilings/offenders from the tree; entries may only be lowered or removed as Children 2-7 of 261214-epic-mcp-schema-diet-and-gap-audit slim tools." — bearing: constrains
- 611f204b (2026-12-12, commit): "Independent review found the initial clarity fix dropped ownerless-work and ID-order guidance. Restore both alongside explicit worker omission/report-to-lead instruction." — bearing: constrains
- b791d811 (2026-12-09, commit): "T0 wording-only change preserves parameter names, types, enums, required flags and every brief; temporary structural comparison and brief hash check passed." — bearing: supports
- 84a1d7ea (2026-12-08, commit): "Compatibility T0: attachment JSON fields and features are additive; legacy reply text remains placeholders and raw outbox payloads remain intact." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/mcp/toolsot/{05_git_worktree,07_notes,09_mailbox}.d.ts`, `tools_generated.go`, `tool_ratchet_test.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json` |
| scope.surface | public-interface | 25 MCP tool schemas, briefs, and 19 Tier 1 `CatalogReturn` types across `tools/list`, `ws/doc`, and `<tool-catalog>` |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | yes | 19 Tier 1 shallow CatalogReturn types, including three explicit TS shapes |
| scope.test_surface | existing | `agents-plugin-tool/internal/mcp/{tool_ratchet_test,tool_catalog_test,tool_schema_size_test,doc_return_shape_test,do_tool_test,git_merge_test,rationale_query_test,note_tools_test,mailbox_fanout_test}.go` |
| complexity.reuse_points | confirmed | `renderShallowShape` (`toolgen/return_shape.go`), `@catalogReturn` (`toolgen/generate.go`), `docCommonParameter` (`doc_tool.go#L320-L352`), shrinking allowlists (`tool_ratchet_test.go#L17-L142`) |
| complexity.side_effect_risk | moderate | shared generated artifacts and working caps under (4211) of 28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead and 8,500 B worker Tier 1 |
| risk.correctness | moderate | 2 union (`note.query`, `mailbox.send`) and 1 single-object (`mailbox.recipients`) explicit `@catalogReturn` plus 16 auto projections must compile cleanly under `tsc --noEmit` while keeping role gates and defaults accurate |
| risk.fit | moderate | aligns 25 tools with 4-layer schema diet and 1,450 B wire cap without duplicating `ReturnShape` or breaking `docCommonParameter` folding |
| risk.test | moderate | updates `briefByteCapAllowlist` (12 entries) and `briefDescDuplicationAllowlist` (4 entries), regenerates `tools_golden.json` and `baseline.json`, and keeps `doc_return_shape_test.go` pins coherent |
| risk.security_or_contract | moderate | preserves T0 wire compatibility, `shouldAutoInjectJSONFormat` parity, `mailboxSendAttachmentDoc` pin, and role restrictions from `server_inventory.go` |

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Git, Worktrees, Notes, and Mailbox

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 19 Tier 1 `@brief` strings to `<= 80 B` and all 6 Tier 2 `@brief` strings to `<= 96 B`.
   - Strip internal implementation prose and `@returnsGo` field re-listings from `worktree.list`, `worktree.remove`, `worktree.acquire`, `git.*`, `note.*`, and `mailbox.*`.
   - Create healthy wire headroom below `1,450 B` on `note.write` (1,448 B), `rationale.query` (1,447 B), `git.commit` (1,443 B), `git.merge` (1,418 B), and `worktree.remove` (1,349 B).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Delete enum-restating parameter prose in `note.{erase,mute,unmute}` (`layer`) and `mailbox.lookup_peers` (`scope`).
   - Standardize only `format` prose on the 24 raw-string inputs. Preserve `git.merge_plan`’s enum and explicit text default under `Parameters:` per (67). Test noncanonical values such as `"JSON"` and `""` through `ws/do`.
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Ensure `Description` does not duplicate `ReturnShape` fields; `07_notes.d.ts:59,87,115` declare `ReturnType: "string[]"`, so `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids `@returnShape` on `note.{erase,mute,unmute}`. Document `format: "json"` behavior in the `format` parameter or `Description`; if a genuinely different JSON shape requires `@returnShape`, explicitly update `returnShapeCoveragePolicy` and `doc_return_shape_test.go` (`shaped != 92` at line 141, `explicitTags != 28` at line 206). If Go tests change, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 4's 19 owned opaque Tier 1 tools under (4211): `@catalogReturn auto` on the 16 `@returnsGo` tools (`git.{status,diff,log,followups,merge_base,merge_plan,merge,commit}`, `worktree.{acquire,release,remove,list}`, `note.write`, `mailbox.{recv,history,read}`) and explicit `@catalogReturn <TS>` on the 3 `@returnShape` tools (`note.query`, `mailbox.send`, `mailbox.recipients`).
4. **Layer 4 (Missing essentials):**
   - Document role restrictions enforced in `server_inventory.go`: `git.commit` (not leaf), `git.merge`, `worktree.remove` and `worktree.list` (lead-only), `note.{write,erase,mute,unmute}` (top-level lead-only), and `worktree.{acquire,release}` (not leaf/read-only) concisely.
   - Audit all 25 tools for missing defaults, mutual exclusions, or return/error traps.
5. **Ratchet & baseline updates:**
   - Reconcile `rationale.query` in `05_git_worktree.d.ts` with `261214-feat-rationale-query-compact-high-signal-output` (4156) in either landing order. Preserve the sibling’s `before` and `detail: "compact" | "full"` inputs and docs when present. Recheck both wire namespaces against 1,450 B, reconcile ratchets and regenerate from the merged declaration. Budget about 47 B of additional standard/full lead input growth if absent from the comparison base. Offset it locally and avoid double counting at integration.
   - Preserve `mailbox.recv`’s current `@returnsGo` nullability at integration. `261215-bug-mailbox-recv-empty-json-array` owns the runtime fix and removal of `| null`. Regenerate from the merged declaration in either landing order.
   - Remove all allowlist entries for these 25 tools from the Child 1 ratchet allowlists (`tool_ratchet_test.go#L17-L142`: 12 entries in `briefByteCapAllowlist`, 4 entries in `briefDescDuplicationAllowlist`; 0 entries in `tool_schema_size_test.go#L227-L237` `allToolSchemaByteCapAllowlist`).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json` from the merged declarations at integration. Review fixture diffs, including `conv-board.txt` if affected, and reconcile shared counts and ratchets against the current base.

**Verification boundary:**
- Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit` available and `TestToolCatalogTiersAndBudget` for all four (4211) working limits. Record before/after bytes and signed deltas for each fixture, including inputs, returns and briefs. Check (4228) against the base and recheck on integration. Verify accepted and rejected enum examples through both direct calls and `ws/do`, and measure the wire schemas in `ws` and `wsflow`.
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass with zero tools from these 3 files left in any ratchet allowlist; if Go test files are touched, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 25 tools (including the 19 enabled Tier 1 `CatalogReturn` projections).

### Result (5d17b4f29b) - 2026-12-16

Published 16 automatic and three explicit Tier 1 catalog projections across 25 tools. Kept both array branches for `note.query`, both receipt branches for `mailbox.send`, and the public audience for `mailbox.recipients`. Added optional redirect metadata to the full send receipt. Kept the pinned attachment guidance, `rationale.query` cursor and detail options, and non-null `mailbox.recv`. Removed 12 brief-size and three remaining duplication exemptions. The base already cleared the fourth (`rationale.query`). No owned exceptions remain.

T0. The 175 wire schemas compare equal after removing description strings. Old and new callers use the same argument checks and JSON injection (`server_util.go:23–25`, `do_tool.go:60–70,113–126,240–253`, `git_merge_plan.go:108–119`). Catalog projections only replace brief signatures (`tool_catalog.go:358–361`). No handler, stored data or reopen behavior changed in this branch. The lead landed the separate empty tagged-note array fix on develop in `ac6b0fd6fa` (`note_tools.go:581`) before integration.

Measured against `521dce3afc` with a temporary Go test overlay using the budget fixtures and renderers. All values are bytes. Input, return and brief columns show signed changes. The 25-tool catalog alone grew from 6,096 to 7,659 (+1,563).

| Fixture | Before | After | Net | Inputs | Returns | Briefs | Cap |
|---|---:|---:|---:|---:|---:|---:|---:|
| Standard lead | 21,648 | 23,211 | +1,563 | 0 | +2,031 | −468 | 28,000 |
| Full lead | 29,732 | 31,295 | +1,563 | 0 | +2,031 | −468 | 32,500 |
| Tier 1 lead | 11,365 | 13,061 | +1,696 | 0 | +2,031 | −335 | 14,000 |
| Worker Tier 1 | 6,709 | 7,672 | +963 | 0 | +1,178 | −215 | 8,500 |

Wire bytes use `marshalToolDefinitionSize` in ws/wsflow order (one value if identical). Docs use `formatDocDetail` over `tools()`. Combined wire totals fell from 24,712/24,716 to 21,777/21,789. Compact docs fell from 37,136 to 34,997.

| Tool | Wire before → after | ws/doc before → after |
|---|---:|---:|
| `git.status` | 369 → 359 | 1242 → 1202 |
| `git.diff` | 660 → 764/768 | 903 → 1004 |
| `git.log` | 717 → 693 | 1333 → 1254 |
| `git.followups` | 1107 → 767 | 1439 → 1089 |
| `rationale.query` | 1436 → 1318/1322 | 2982 → 2952 |
| `git.merge_base` | 502 → 445 | 610 → 538 |
| `git.merge_plan` | 780 → 844 | 2078 → 2110 |
| `git.merge` | 1445 → 1368 | 2392 → 2870 |
| `git.commit` | 1443 → 1382 | 2313 → 2420 |
| `worktree.acquire` | 1231 → 1193 | 1908 → 1847 |
| `worktree.release` | 1296 → 1297 | 1635 → 1610 |
| `worktree.remove` | 1349 → 911 | 1671 → 1232 |
| `worktree.list` | 990 → 700 | 2317 → 2006 |
| `note.write` | 1448 → 1233 | 1738 → 1516 |
| `note.erase` | 621 → 592 | 590 → 618 |
| `note.mute` | 911 → 678 | 975 → 745 |
| `note.unmute` | 786 → 656 | 841 → 693 |
| `note.query` | 1281 → 1115 | 1786 → 1622 |
| `mailbox.send` | 1255/1259 → 1413/1417 | 1963 → 2160 |
| `mailbox.recv` | 793 → 593 | 958 → 741 |
| `mailbox.lookup_peers` | 915 → 687 | 1298 → 1158 |
| `mailbox.workspace_peers` | 747 → 648 | 851 → 821 |
| `mailbox.history` | 1175 → 1043 | 1481 → 1354 |
| `mailbox.read` | 558 → 455 | 753 → 646 |
| `mailbox.recipients` | 897 → 623 | 1079 → 789 |

Verification passed with `ws-toolgen -check`, TypeScript source and rendered catalog checks (`tsc --noEmit`), the four catalog fixtures, wire and brief ratchets, golden and return-shape parity, visible transformations, and JSON injection parity. Direct and Code Mode tests covered text, json, uppercase, padded and empty formats. Regeneration left `conv-board.txt` unchanged. Only the 25 owned tools changed in the two detail hash maps, and all return types stayed identical.

The full review of `521dce3afc..a684b9614a` found missing search terms and fallback index guidance, an overly narrow commit scope and an ambiguous custom profile example. The repair in `15a851e68f` restores capability terms and first-sentence guidance, documents ticket moves and verified incoming merge paths, and shows how to pass a short profile name. Round 2 covered `a684b9614a..15a851e68f` and confirmed the original findings closed. A final response to the second review restored literal `nonblocking`, `read-only` and `body` searches. All 21 namespace and keyword checks and the fallback index test passed. The final locked `go test -timeout 40m -json ./internal/mcp/... ./cmd/ws-toolgen/...` run passed with 6,472 passing tests and subtests, 11 skips and zero warnings. Both `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed.
