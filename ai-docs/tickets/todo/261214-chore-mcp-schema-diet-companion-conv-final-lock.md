---
title: "코드 모드 스키마 다이어트 배치 7: 컴패니언·메모·대화·트랜스크립트 및 최종 린트 잠금 (31개 툴)"
parent: 261214-epic-mcp-schema-diet-and-gap-audit
blocked-by:
  - 261214-feat-mcp-schema-diet-foundation-and-cap-fixes
  - 261214-chore-mcp-schema-diet-exec-fs-board-tracker
  - 261214-chore-mcp-schema-diet-core-config-workflow
  - 261214-chore-mcp-schema-diet-git-worktree-notes-mailbox
  - 261214-chore-mcp-schema-diet-tickets-review-agents
  - 261214-chore-mcp-schema-diet-studio-daemon-session
---

# MCP Schema Diet Batch 7: Companion, Memo, Conversations, Computer Use, Transcript, and Final Strict CI Lock (31 Tools)

## Background

This is the final child ticket (Child 7) of `261214-epic-mcp-schema-diet-and-gap-audit`. It audits the remaining 5 disjoint Tier 2 schema SoT files (31 tools total, all Tier 2) and then removes all temporary ratchet allowlists introduced in Child 1 to lock final strict CI enforcement across all 175 tools:
- `agents-plugin-tool/internal/mcp/toolsot/14_companion.d.ts` (12 tools: `companion.*`)
- `agents-plugin-tool/internal/mcp/toolsot/15_memo.d.ts` (4 tools: `memo.{list,add,edit,delete}`)
- `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts` (12 tools: `conv.*` (7), `ext.chat.*` (5))
- `agents-plugin-tool/internal/mcp/toolsot/20_computer_use.d.ts` (1 tool: `computer_use`)
- `agents-plugin-tool/internal/mcp/toolsot/21_transcript.d.ts` (2 tools: `transcript.{search,read}`)

Key baseline defects in these 5 files:
- **Layer 1:** `memo.*` (all 4), `companion.remember_episode`, `companion.phone_*`, `companion.delegate_work`, and all 5 `ext.chat.*` tools duplicate `@brief` verbatim inside `Description`; `companion.phone_putdown` (167 B), `companion.delegate_work` (162 B), `companion.phone_send` (156 B), `companion.phone_read` (148 B), `companion.remember_soul` (133 B), `memo.edit` (133 B), and `companion.act` (132 B) are among the longest `@brief` strings in the registry; `conv.search` (1,385 B), `conv.read` (1,383 B), `transcript.search` (1,389 B), `transcript.read` (1,360 B), and `companion.act` (1,342 B) sit near `1,450 B`.
- **Layer 2:** 15 parameters across the 5 `ext.chat.*` tools have tautological descriptions echoing the parameter name; `companion.phone_putdown` restates union literals in prose; 22 tools declare raw `format?: string`; `memo.add` repeats `(max 8000 UTF-8 bytes after trimming)` 3 times.
- **Layer 3:** `memo.list` uses inline `ReturnType` without `@returnShape`; `ext.chat.{list_conversations,get_messages,search}` return `string` with no output format description or `@returnShape`.
- **Layer 4:** `ext.chat.list_conversations.kind` is raw `string` despite a Go-verified strict 6-value enum (`"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"`, `mcp/ext_chat_tools.go`); `ext.chat.propose_message.mentions` has an empty description and `mentions[].offset` omits unit (UTF-8 bytes vs UTF-16 code units vs Unicode runes) and `text_md` dialect; `ext.chat.*` omits default/max `limit`, `cursor` paging, and `backfill`/`remote` latency/side-effects; `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*` omit lead-only / hosted-only / companion-profile restrictions; inspect `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` in `wsdashboard/` before deciding whether they are closed enums.

## Decisions

Follows cross-child decisions `(60)`–`(76)` and owner-confirmed amendment `(4211)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tiered `@brief` byte caps (`<= 80 B` Tier 0/1, `<= 96 B` Tier 2) locked with **zero exceptions** across all 175 tools (`(68)`).
- All 3 ratchet allowlists from Child 1 (`@brief` cap, `Brief`/`Description` non-duplication, and `<= 1,450 B` wire cap across all listed surfaces) are deleted and turned into strict zero-exception CI assertions.
- **29/29 Tier 1 `CatalogReturn` completion lock (`(70)`, `(74)`, `(76)`, `(4211)`):** Child 7's 5 `.d.ts` files contain **0** opaque Tier 1 tools (all 31 tools are Tier 2). After Batches 2–6 land, Child 7 verifies all 29 projections under the `(4211)` working caps — standard lead `28,000 B`, full lead `32,500 B`, Tier 1 lead `14,000 B`, worker Tier 1 `8,500 B` — and locks final ceilings to the measured post-diet byte counts with modest headroom. The final **29/29 Tier 1 `CatalogReturn` coverage** is `23 @returnsGo` with `@catalogReturn auto` plus `6 @returnShape` with explicit `@catalogReturn <TS>`.
- **(4211) readable projection policy:** All 29 Tier 1 opaque return projections are published with unchanged readable TypeScript catalog formatting; `RenderBriefCatalog` does not change comment style or compress whitespace. The shared cap literals are updated in the pre-batch one-file surgical change before Batches 2–6, leaving those batches parallel and merge-order-independent; Child 7 owns only the final measured-ceiling tightening after they land.
- **Reviewed decision sync:** `(4224)` assigns Batch 7 the final post-diet ceiling measurements and modest headroom under `(4211)`; `(4225)` requires enum parity plus wire and catalog-size verification; `(4226)` makes the shared working caps `28,000 B` / `32,500 B` / `14,000 B` / `8,500 B` authoritative, with only Batch 7 tightening final caps; `(4228)` requires in-batch accounting; and `(4229)` requires the dispatch-base ancestry check for `6a1c864123`.
- **`ext.chat.list_conversations.kind` parity gate (`(4225)`):** Before narrowing the schema, compare the exact six-value handler check at `agents-plugin-tool/internal/mcp/ext_chat_tools.go:134-135` with the declaration at `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts:335-339`; accept the narrowing only when handler/preflight parity, the `1,450 B` wire cap, and all four catalog budgets remain verified.
- **`format` compatibility (`(63)`, `(4225)`):** Any Batch 7 `format` input consumed by `wantsJSON` remains `string`, not a closed enum, mirroring Batches 2–6 and preserving the existing T0 call surface.

## Constraints

- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `14_companion.d.ts`, `15_memo.d.ts`, `18_conversations.d.ts`, `20_computer_use.d.ts`, and `21_transcript.d.ts` among `toolsot/*.d.ts`, plus the ratchet-lock tests in `tool_catalog_test.go` / `tool_schema_size_test.go` and generated/baseline fixtures.
- **Test pins:** Check `doc_return_shape_test.go` (`TestDocBoardReturnShapeFlattening` / `testdata/return-shapes/conv-board.txt` — regenerate intentionally if `conv.board` brief/desc/Common changes), `companion_act_catalog_test.go`, `companion_tools_test.go`, and `agents-plugin-wsflow/tests/` for any stale substring pins across all 175 tools.
- **Final ratchet-lock checklist:** The Batch 7 test path must inspect and then remove entries from both current brief allowlists in `agents-plugin-tool/internal/mcp/tool_ratchet_test.go`: `briefByteCapAllowlist` at lines `17-81` and `briefDescDuplicationAllowlist` at lines `85-142`. The final lock requires both maps to be empty, alongside the wire-cap allowlist removal and the 29/29 `CatalogReturn` and four-cap checks.
- **Budget and ancestry checks:** Count each batch's net input, return, and brief growth under `(4228)` against the shared `(4211)` working caps; before dispatching Batches 2–6, verify `git merge-base --is-ancestor 6a1c864123 <base>` as required by `(4229)`, because Child 1 alone does not establish that prerequisite.
- **Workflow hygiene:** Keep execution guidance host-neutral by referring to resolved `exec.lock_profiles` and omitting `profile` when no remote offload is configured; do not hardcode a machine-specific remote profile name. This sync has no open decision queue and introduces no new or colliding decision IDs.
- **Testing host rule:** Run Go tests in the approved Go verification environment; never run local `go test` on Windows.

## Phases

### Phase 1: 4-Layer Schema Audit for Final 5 `.d.ts` Files & Epic-Wide Strict CI Lock

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 31 `@brief` strings to `<= 96 B` and remove verbatim `Brief`–`Description` duplication across `14_companion.d.ts`, `15_memo.d.ts`, and `18_conversations.d.ts`.
   - Give healthy headroom below `1,450 B` to `conv.search`, `conv.read`, `transcript.search`, `transcript.read`, and `companion.act`.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Delete the 15 tautological parameter descriptions across `ext.chat.*` (or replace with real constraints/defaults) and enum-restating prose on `companion.phone_putdown` and `memo.add`.
   - Preserve `format?: string` for every input backed by `wantsJSON`; do not narrow those inputs to a closed enum. Keep this aligned with `(63)`, `(4225)`, and the Batches 2–6 treatment.
3. **Layer 3 (`ReturnShape`):**
   - Add concise `@returnShape` / `@returnsGo` for `memo.list` and describe output format for `ext.chat.{list_conversations,get_messages,search}`.
4. **Layer 4 (Missing essentials & strict enums):**
   - Under `(4225)`, narrow `ext.chat.list_conversations.kind` to `"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"` only after exact parity with the handler check at `agents-plugin-tool/internal/mcp/ext_chat_tools.go:134-135` and the schema site at `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts:335-339`, plus wire and all-four-catalog-budget verification. Inspect `wsdashboard/` validators for `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` and narrow ONLY if strictly closed-enum validated.
   - Document `ext.chat.propose_message.mentions`, `mentions[].offset` unit, `text_md` dialect, `ext.chat.*` default/max `limit`, `cursor` paging, and `backfill`/`remote` behavior (verified from Go handlers).
   - Document lead-only / hosted-only / companion-profile gating on `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*`.
5. **Final Epic-Wide Strict CI Lock & Before/After Accounting:**
   - Remove ALL temporary ratchet allowlists introduced in Child 1 (`tool_catalog_test.go`, `tool_schema_size_test.go`, and both brief maps at `tool_ratchet_test.go:17-81` and `:85-142`), enforcing strict zero-exception CI assertions across all 175 tools:
     - `@brief` `<= 80 B` (Tier 0/1) and `<= 96 B` (Tier 2);
     - Zero `Brief`–`Description` exact/prefix duplication;
     - `<= 1,450 B` wire cap across all listed surfaces (`ordinary`, `cutover`, `daemon.*`, `studio.*`, `git.search`, `tracker.ui`, `fs.*`, `agent.*`).
   - Lock **29/29 Tier 1 `CatalogReturn` coverage** per `(4211)`: assert all 29 opaque Tier 1 tools (`23 @returnsGo` + `6 @returnShape`) render non-opaque shapes in `RenderBriefCatalog`, `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) passes, and all 4 working catalog caps (`14,000 B` Tier 1 lead / `32,500 B` full lead / `28,000 B` standard lead / `8,500 B` worker Tier 1) remain unbroken before tightening each to its measured post-diet ceiling with modest headroom.
   - Audit `agents-plugin-wsflow/` playbooks/tests for any stale schema-pin breaks (`pytest` plus the approved full Go package suite).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `testdata/return-shapes/conv-board.txt` (if changed); record full epic before-vs-after byte savings in `### Result` (pre-load `<tool-catalog>` standard/full/Tier1/worker, Tier 0 `tools/list`, full `tools_golden.json`, and aggregate `ws/doc` across all 175 tools).

**Verification boundary:**
- `ws-toolgen -check` passes cleanly.
- `go test ./internal/mcp/... ./cmd/ws-toolgen/...` passes in the approved Go verification environment with zero ratchet allowlist entries remaining, 29/29 Tier 1 `CatalogReturn` coverage locked, `tsc --noEmit` passing, all 4 `(4211)` working caps verified (`28,000 B`/`32,500 B`/`14,000 B`/`8,500 B`), and the final post-diet ceilings tightened with modest headroom.
- `agents-plugin-wsflow` contract tests (`pytest`) pass cleanly.
- `### Result` records final epic-wide before/after byte measurements against the 2026-12-14 baseline (`tools_golden.json` 162,674 B, `<tool-catalog>` T1 11,112 B / T2 13,442 B, `ws/doc` 229,127 B), plus the measured post-diet catalog ceilings.
