---
title: "코드 모드 스키마 다이어트 배치 4: Git·워크트리·노트·메일박스 (25개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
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
- **Per-namespace `CatalogReturn` opt-in (`(70)`, `(74)`, `(76)`):** Child 4 owns **19 opaque Tier 1 tools** (16 `@returnsGo` + 3 `@returnShape`): 12 in `05_git_worktree.d.ts` (`git.{status,diff,log,followups,merge_base,merge_plan,merge,commit}`, `worktree.{acquire,release,remove,list}`), 2 in `07_notes.d.ts` (`note.write`, `note.query`), and 5 in `09_mailbox.d.ts` (`mailbox.{recv,history,read,send,recipients}`). Add `@catalogReturn auto` on the 16 `@returnsGo` tools and explicit `@catalogReturn <TS>` on the 3 `@returnShape` tools (`note.query`, `mailbox.send`, `mailbox.recipients`), funded by this batch's `@brief` trims. (Note: `git.resolve_impl_branch` lives in `01_core.d.ts` and is handled by Child 3.)

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `05_git_worktree.d.ts`, `07_notes.d.ts`, and `09_mailbox.d.ts` among `toolsot/*.d.ts` (plus generated/baseline/ratchet test updates).
- **Test pins:** Check `doc_return_shape_test.go` (`mailboxSendAttachmentDoc`), `git_merge_test.go`, `rationale_query_test.go`, `note_tools_test.go`, `mailbox_fanout_test.go`, `do_tool_test.go` (`TestDoAutoInjectJSONFormatParity`), and `tool_catalog_test.go` (4 catalog byte budgets — trimming these 19 Tier 1 tools directly creates ambient `<tool-catalog>` headroom!).
- **Testing host rule:** Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; never run local `go test` on Windows.

## Phases

### Phase 1: 4-Layer Schema Audit & Cleanup for Git, Worktrees, Notes, and Mailbox

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 19 Tier 1 `@brief` strings to `<= 80 B` and all 6 Tier 2 `@brief` strings to `<= 96 B`.
   - Strip internal implementation prose and `@returnsGo` field re-listings from `worktree.list`, `worktree.remove`, `worktree.acquire`, `git.*`, `note.*`, and `mailbox.*`.
   - Create healthy wire headroom below `1,450 B` on `note.write` (1,448 B), `rationale.query` (1,447 B), `git.commit` (1,443 B), `git.merge` (1,418 B), and `worktree.remove` (1,349 B).
2. **Layer 2 (Inputs & `Common:` folding):**
   - Delete enum-restating parameter prose in `note.{erase,mute,unmute}` (`layer`) and `mailbox.lookup_peers` (`scope`).
   - Standardize canonical `format?: "text" | "json"` across all 24 tools (and resolve `git.merge_plan.format`'s empty desc / `"default": "text"` so it folds cleanly or documents its default intentionally).
3. **Layer 3 (`ReturnShape` & `CatalogReturn`):**
   - Ensure `Description` does not duplicate `ReturnShape` fields; `07_notes.d.ts:59,87,115` declare `ReturnType: "string[]"`, so `returnShapeCoveragePolicy` (`doc_return_shape_test.go:182-190`, line 216) forbids `@returnShape` on `note.{erase,mute,unmute}`. Document `format: "json"` behavior in the `format` parameter or `Description`; if a genuinely different JSON shape requires `@returnShape`, explicitly update `returnShapeCoveragePolicy` and `doc_return_shape_test.go` (`shaped != 92` at line 141, `explicitTags != 28` at line 206). If Go tests change, also check `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` per `ai-docs/manuals/testing.md`.
   - Enable `CatalogReturn` per `(70)`/`(74)`/`(76)` on Child 4's 19 owned opaque Tier 1 tools funded by this batch's `@brief` trims: `@catalogReturn auto` on the 16 `@returnsGo` tools (`git.{status,diff,log,followups,merge_base,merge_plan,merge,commit}`, `worktree.{acquire,release,remove,list}`, `note.write`, `mailbox.{recv,history,read}`) and explicit `@catalogReturn <TS>` on the 3 `@returnShape` tools (`note.query`, `mailbox.send`, `mailbox.recipients`).
4. **Layer 4 (Missing essentials):**
   - Document role restrictions enforced in `server_inventory.go`: `git.commit` (not leaf), `git.merge` (lead-only), `note.{write,erase,mute,unmute}` (top-level lead-only), and `worktree.{acquire,release}` (not leaf/read-only) concisely.
   - Audit all 25 tools for missing defaults, mutual exclusions, or return/error traps.
5. **Ratchet & baseline updates:**
   - Remove all 25 tools in these 3 files from the Child 1 ratchet allowlists.
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json`; verify full `./internal/mcp/... ./cmd/ws-toolgen/...` on `w5090`, including `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) and unchanged catalog byte caps (`12,000 B` Tier 1 / `30,000 B` full lead).

**Verification boundary:**
- `ws-toolgen -check` and `go test ./internal/mcp/... ./cmd/ws-toolgen/...` pass on `w5090` (including `tsc --noEmit` and unchanged `12,000 B`/`30,000 B` catalog caps) with zero tools from these 3 files left in any ratchet allowlist; if Go test files are touched, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` also pass per `ai-docs/manuals/testing.md`.
- `### Result` reports before/after wire bytes, `<tool-catalog>` bytes, and `ws/doc` bytes for these 25 tools (including the 19 enabled Tier 1 `CatalogReturn` projections).
