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
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 00a96151a5e8fc84
sage-review-completeness-reviewed: 00a96151a5e8fc84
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
- **Layer 1:** `memo.*` (all 4), `companion.remember_episode`, `companion.phone_*`, `companion.delegate_work`, and all 5 `ext.chat.*` tools duplicate `@brief` verbatim inside `Description`; `companion.phone_putdown` (167 B), `companion.delegate_work` (162 B), `companion.phone_send` (156 B), `companion.phone_read` (148 B), `companion.remember_soul` (133 B), `memo.edit` (133 B), and `companion.act` (132 B) are among the longest `@brief` strings in the registry; `conv.search` (1,385 B), `conv.read` (1,383 B), `transcript.search` (1,399 B), `transcript.read` (1,370 B), and `companion.act` (1,342 B) sit near `1,450 B` (wire bytes include encoding/json escaping, as in `tool_schema_size_test.go:37-44`).
- **Layer 2:** 26 parameters across the 5 `ext.chat.*` tools have tautological descriptions echoing the parameter name; `ext.chat.propose_message.mentions[]` has an empty description; `companion.phone_putdown` restates union literals in prose; 22 tools declare raw `format?: string`; `memo.add` states the 8000-byte trimmed UTF-8 limit 3 times: twice as `(max 8000 UTF-8 bytes after trimming)` and once as `(1 to 8000 UTF-8 bytes after trimming)` (`agents-plugin-tool/internal/mcp/toolsot/15_memo.d.ts#L25-L33`).
- **Layer 3:** `memo.list` already returns the concrete inline type `{ memos: Record<string, unknown>[]; count: number }` in `15_memo.d.ts`, `tools_generated.go`, and `baseline.json`; `doc_return_shape_test.go`'s `returnShapeCoveragePolicy` actively rejects `@returnShape` on a concrete non-generic return and pins `shaped == 101`, `goTags == 64`, and `explicitTags == 37`, so preserve this concrete inline return without adding `@returnShape` / `@returnsGo`. `ext.chat.{list_conversations,get_messages,search}` return plain `string` and have no `format` parameter, so the same policy disallows `@returnShape`; document their output format in concise prose descriptions instead.
- **Layer 4:** `ext.chat.list_conversations.kind` is raw `string` despite a Go-verified strict 6-value enum (`"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"`, `mcp/ext_chat_tools.go`); `ext.chat.propose_message.mentions` has an empty description and `mentions[].offset` omits unit (UTF-8 bytes vs UTF-16 code units vs Unicode runes) and `text_md` dialect; `ext.chat.*` omits default/max `limit`, `cursor` paging, and `backfill`/`remote` latency/side-effects; `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*` omit lead-only / hosted-only / companion-profile restrictions, including `ext_chat_tools.go` host gating (`ExtChatService` nil check and access-refusal gating); inspect `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` in `wsdashboard/` before deciding whether they are closed enums.

- **Verified access boundaries:** Lead-key gating includes companion, memo, conv and ext.chat, but not transcript (`agents-plugin-tool/internal/mcp/server_inventory.go#L38-L40`). Companion memory and memo require companion-work; phone/act/delegate_work require companion-body; phone tools and delegate_work return deprecated no-op/redirect alias responses before their former host actions (`agents-plugin-tool/internal/mcp/companion_tools.go#L126-L162`, #L327-L341; `agents-plugin-tool/internal/mcp/memo_tools.go#L44-L51`). Profile/posture checks also apply (`agents-plugin-tool/internal/mcp/server_inventory.go#L104-L135`; `agents-plugin-tool/internal/mcp/companion_tools.go#L268-L297`). conv.history requires a hosted binding and host, with history opt-in except for open top-level companion-work and mini-assistant guests reading listed sessions; preserve the mini-assistant profile's narrower tool allowlist (`agents-plugin-tool/internal/mcp/mini_assistant.go#L54-L64`; `agents-plugin-tool/internal/mcp/mini_assistant_test.go#L164-L184`) (`agents-plugin-tool/internal/mcp/conv_tools.go#L54-L107`). ext.chat requires a hosted open top-level lead, host, session access, service availability and conversation opt-in (`agents-plugin-tool/internal/mcp/ext_chat_tools.go#L34-L67`, #L148-L162; `agents-plugin-tool/internal/mcp/ext_chat_proposal.go#L16-L36`). Transcript requires a hosted binding and host, limits targets to caller/descendants, and has no conv_history_access gate (`agents-plugin-tool/internal/mcp/transcript_tools.go#L19-L83`).
- **Verified enum candidates:** remember_soul.kind is trimmed/stored, defaulting empty to note, without a closed vocabulary (`agents-plugin-tool/internal/wsdashboard/companion_soul.go#L592-L635`). The former phone-send host trims/stores tone and its expression mapper falls back to no expression for unknown strings; current MCP phone_send returns a deprecated alias response before using tone (`agents-plugin-tool/internal/wsdashboard/companion_phone_actions.go#L115-L141`, #L501-L527). conv.search/history kinds become parameterized SQL filters (`agents-plugin-tool/internal/wsdashboard/conv_host.go#L992-L1002`, #L1062-L1070; `agents-plugin-tool/internal/wsconvidx/query.go#L133-L139`; `agents-plugin-tool/internal/wsconvidx/range.go#L83-L98`). transcript.search kinds are trimmed/deduplicated and passed to ring filters; unknown audit kinds skip audit results rather than reject the call (`agents-plugin-tool/internal/wsdashboard/transcript_search.go#L83-L89`, #L114-L115, #L145-L152). These paths do not establish strict closed-enum validation for those four candidates.
- **Verified mention-offset gap:** The optional integer offset is checked only as nonnegative (`agents-plugin-tool/internal/wschat/records.go#L133-L137`; `agents-plugin-tool/internal/wschat/schema.go#L453-L478`, #L535-L550). MCP JSON-decodes mentions into proposals; send/edit preserve them for adapter RPC and JSON storage (`agents-plugin-tool/internal/mcp/ext_chat_proposal.go#L54-L70`; `agents-plugin-tool/internal/wschat/service.go#L108-L118`, #L181-L200; `agents-plugin-tool/internal/wschat/mutations.go#L29-L51`). Bounded Offset/offset searches in internal/wschat, frontend/src/ext-chat and sdk/ws-ext-python found only the field and validator in production source, with no offset-based text indexing or conversion. No UTF-8 byte, UTF-16 code-unit or rune contract follows from these paths; do not invent one.
- **Verified text_md rendering:** The daemon uses Goldmark's default parser for safe-link/image sanitation and parses bounded wsext tags into a display projection (`agents-plugin-tool/internal/wschat/wsext_markup.go#L107-L150`, #L325-L344). The UI renders a bounded Markdown subset (links, emphasis, inline/fenced code, headings, lists and quotes), displays raw HTML as text, and renders wsext mention nodes by user/label without offsets (`agents-plugin-tool/frontend/src/ext-chat/wsext-render.ts#L15-L76`). The Python template validates nonblank text and its UTF-8 byte limit, then echoes it without dialect conversion (`agents-plugin-tool/sdk/ws-ext-python/template-chat-adapter/adapter.py#L22-L41`). Document this implemented subset and wsext behavior; these paths do not promise a complete named Markdown dialect.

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
- **Owner-confirmed guardrail `(4233)=a`:** zero meaning loss and zero usability degradation — never silently strip useful nuance, operational caveats, or calling constraints just to hit byte caps; escalate rather than degrading clarity if any cap feels tight.

- **(4234) Technical — document the existing mention-offset boundary:** Describe optional `mentions[].offset` as a nonnegative integer passed through/stored without an established text unit, over assigning UTF-8, UTF-16 or rune semantics. The record, validator and consumers cited above establish no unit; assigning one would invent a runtime contract outside T0 schema-only scope. Rejected: guessing a unit or changing runtime interpretation in this batch.
- **(4235) Technical — describe implemented Markdown rendering:** Document the bounded Markdown subset and wsext behavior cited above, over promising a complete named dialect. The custom UI renderer and daemon sanitation establish observable behavior but no full-dialect guarantee. Rejected: naming a complete dialect unsupported by the renderer.

## Constraints

- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation Conventions manuals:** Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- **Disjoint file ownership:** Edit ONLY `14_companion.d.ts`, `15_memo.d.ts`, `18_conversations.d.ts`, `20_computer_use.d.ts`, and `21_transcript.d.ts` among `toolsot/*.d.ts`, plus the ratchet-lock tests in `tool_catalog_test.go` / `tool_schema_size_test.go` / `tool_ratchet_test.go`, any stale substring test-pin files named in **Test pins** (`doc_return_shape_test.go`, `companion_act_catalog_test.go`, `companion_tools_test.go`, and `agents-plugin-wsflow/tests/`), and generated/baseline fixtures.
- **Test pins:** Check `doc_return_shape_test.go` (`TestDocBoardReturnShapeFlattening` / `testdata/return-shapes/conv-board.txt` — regenerate intentionally if `conv.board` brief/desc/Common changes), `companion_act_catalog_test.go`, `companion_tools_test.go`, and `agents-plugin-wsflow/tests/` for any stale substring pins across all 175 tools.
- **Final ratchet-lock checklist:** The Batch 7 test path must inspect and then remove the production entries from both current brief allowlists in `agents-plugin-tool/internal/mcp/tool_ratchet_test.go`: `briefByteCapAllowlist` has 14 remaining entries at lines `17-32`, all in Batch 7 namespaces, and `briefDescDuplicationAllowlist` has 18 remaining entries at lines `36-55`, all in Batch 7 namespaces. `tool_schema_size_test.go`'s `allToolSchemaByteCapAllowlist` at line `227` is already empty (`0` entries) after Batch 6. The final lock removes the production allowlist maps, leaving only synthetic unit-test fixtures for the evaluator in `tool_ratchet_test.go`, alongside the wire-cap allowlist removal and the 29/29 `CatalogReturn` and four-cap checks.
- **Budget and ancestry checks:** Count each batch's net input, return, and brief growth under `(4228)` against the shared `(4211)` working caps; Batches 2–6 have all landed on `origin/develop` (`377e189c19cb`, integrated measurements: `standard_lead` `23,430 B`, `full_lead` `31,140 B`, `tier1_lead` `13,444 B` with `556 B` headroom under `14,000 B`, `worker_tier1` `7,887 B`), and `6a1c864123`'s `(4211)` cap literals are present at `tool_catalog_test.go:300-307` (satisfying `(4229)`).
- **Workflow hygiene:** Keep execution guidance host-neutral by referring to resolved `exec.lock_profiles` and omitting `profile` when no remote offload is configured; do not hardcode a machine-specific remote profile name. Decisions (4234) and (4235) record technical resolutions of fact-population gaps; no open decisions remain.
- **Testing host rule:** Run Go tests in the approved Go verification environment selected through resolved `exec.lock_profiles`; never run local `go test` on Windows.

## Prior Decisions

- 261214-epic-mcp-schema-diet-and-gap-audit (date unrecorded, Cross-Child Decisions): "Final headroom belongs to Batch 7" — bearing: constrains
- 6a1c864123 (2026-12-15, commit): "Implemented settled owner policy decision (4211)=a (amending (74)) for realistic catalog test caps." — bearing: supports
- 7aa79d3bde (2026-12-16, commit): "Catalog bytes before and after: standard lead 23381 to 23430, full lead 31445 to 31140, Tier 1 lead unchanged at 13444 of 14000, worker Tier 1 unchanged at 7887." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Five toolsot declarations, ratchet/catalog tests, generated fixtures, and plugin tests named in Phase 1. |
| scope.surface | public-interface | MCP input schemas and RenderBriefCatalog output. |
| scope.new_public_symbol | no | Existing 31 tools; no tool addition planned. |
| scope.new_type_contract | yes | Phase 1 narrows ext.chat.list_conversations.kind after parity verification. |
| scope.test_surface | existing | internal/mcp/tool_catalog_test.go, tool_schema_size_test.go, tool_ratchet_test.go and agents-plugin-wsflow/tests/. |
| complexity.reuse_points | confirmed | Existing returnShapeCoveragePolicy, RenderBriefCatalog and ratchet evaluators. |
| complexity.side_effect_risk | moderate | Generated schemas and final shared CI budgets affect all 175 tools. |
| risk.correctness | moderate | Enum parity and return projections must preserve accepted calls. |
| risk.fit | moderate | All four measured catalogs must retain readability under shared caps. |
| risk.test | moderate | Allowlist removal spans generated fixtures, substring pins and TypeScript checks. |
| risk.security_or_contract | moderate | Gating descriptions and narrowing touch caller-visible contracts. |

## Phases

### Phase 1: 4-Layer Schema Audit for Final 5 `.d.ts` Files & Epic-Wide Strict CI Lock

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 31 `@brief` strings to `<= 96 B` and remove verbatim `Brief`–`Description` duplication across `14_companion.d.ts`, `15_memo.d.ts`, and `18_conversations.d.ts`.
   - Give healthy headroom below `1,450 B` to `conv.search`, `conv.read`, `transcript.search`, `transcript.read`, and `companion.act`.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Delete the 26 tautological parameter descriptions across `ext.chat.*` (or replace with real constraints/defaults), fill the empty `ext.chat.propose_message.mentions[]` description, and remove enum-restating prose on `companion.phone_putdown` and `memo.add`.
   - Preserve `format?: string` for every input backed by `wantsJSON`; do not narrow those inputs to a closed enum. Keep this aligned with `(63)`, `(4225)`, and the Batches 2–6 treatment.
3. **Layer 3 (`ReturnShape`):**
   - Preserve `memo.list`'s concrete inline return type `{ memos: Record<string, unknown>[]; count: number }` already present in `15_memo.d.ts`, `tools_generated.go`, and `baseline.json`; do not add `@returnShape` / `@returnsGo`, because `doc_return_shape_test.go`'s `returnShapeCoveragePolicy` rejects `@returnShape` on a concrete non-generic return and pins `shaped == 101`, `goTags == 64`, and `explicitTags == 37`. The plain-`string` `ext.chat.{list_conversations,get_messages,search}` tools have no `format` parameter, so the policy also disallows `@returnShape`; document their output format in concise prose descriptions instead.
4. **Layer 4 (Missing essentials & strict enums):**
   - Under `(4225)`, narrow `ext.chat.list_conversations.kind` to `"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"` only after exact parity with the handler check at `agents-plugin-tool/internal/mcp/ext_chat_tools.go:134-135` and the schema site at `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts:335-339`, plus wire and all-four-catalog-budget verification. Inspect `wsdashboard/` validators for `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` and narrow ONLY if strictly closed-enum validated.
   - Document `ext.chat.propose_message.mentions`, the nonnegative pass-through `mentions[].offset` with unspecified text unit under (4234), the implemented `text_md` Markdown subset and wsext behavior under (4235), `ext.chat.*` default/max `limit`, `cursor` paging, and `backfill`/`remote` behavior (verified from Go handlers).
   - Document lead-only / hosted-only / companion-profile gating on `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*`, including `ext_chat_tools.go` host gating (`ExtChatService` nil check and access-refusal gating). For `conv.history`, include both companion-work and mini-assistant guest exceptions to history opt-in while preserving the mini-assistant profile's narrower tool allowlist.
5. **Final Epic-Wide Strict CI Lock & Before/After Accounting:**
   - Remove ALL temporary ratchet allowlists introduced in Child 1 (`tool_catalog_test.go`, `tool_schema_size_test.go`, and both brief maps at `tool_ratchet_test.go:17-32` and `:36-55`), enforcing strict zero-exception CI assertions across all 175 tools. The current brief maps have 14 and 18 remaining Batch 7 entries respectively; `tool_schema_size_test.go:227` already has an empty (`0`-entry) wire-cap map. The final lock removes the production allowlist maps, leaving only synthetic unit-test fixtures for the evaluator in `tool_ratchet_test.go`:
     - `@brief` `<= 80 B` (Tier 0/1) and `<= 96 B` (Tier 2);
     - Zero `Brief`–`Description` exact/prefix duplication;
     - `<= 1,450 B` wire cap across all listed surfaces (`ordinary`, `cutover`, `daemon.*`, `studio.*`, `git.search`, `tracker.ui`, `fs.*`, `agent.*`).
   - Lock **29/29 Tier 1 `CatalogReturn` coverage** per `(4211)`: no global 29/29 `CatalogReturn` assertion test currently exists in `tool_catalog_test.go` (only fixture/generator unit tests exist), so Batch 7 adds the global 29/29 assertion test there before tightening the 4 catalog ceilings post-measurement. Assert all 29 opaque Tier 1 tools (`23 @returnsGo` + `6 @returnShape`) render non-opaque shapes in `RenderBriefCatalog`, `TestToolCatalogTypeScriptSyntax` (`tsc --noEmit`) passes, and all 4 working catalog caps (`14,000 B` Tier 1 lead / `32,500 B` full lead / `28,000 B` standard lead / `8,500 B` worker Tier 1) remain unbroken before tightening each to its measured post-diet ceiling with modest headroom.
   - Audit `agents-plugin-wsflow/` playbooks/tests for any stale schema-pin breaks (`pytest` plus the approved full Go package suite).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `testdata/return-shapes/conv-board.txt` (if changed); record full epic before-vs-after byte savings in `### Result` (pre-load `<tool-catalog>` standard/full/Tier1/worker, Tier 0 `tools/list`, full `tools_golden.json`, and aggregate `ws/doc` across all 175 tools).

**Verification boundary:**
- `ws-toolgen -check` passes cleanly.
- `go test ./internal/mcp/... ./cmd/ws-toolgen/...` passes in the approved Go verification environment with zero ratchet allowlist entries remaining, 29/29 Tier 1 `CatalogReturn` coverage locked, `tsc --noEmit` passing, all 4 `(4211)` working caps verified (`28,000 B`/`32,500 B`/`14,000 B`/`8,500 B`), and the final post-diet ceilings tightened with modest headroom.
- `agents-plugin-wsflow` contract tests (`pytest`) pass cleanly.
- `### Result` records final epic-wide before/after byte measurements against the 2026-12-14 baseline (`tools_golden.json` 162,674 B, `<tool-catalog>` T1 11,112 B / T2 13,442 B, `ws/doc` 229,127 B), plus the measured post-diet catalog ceilings.
