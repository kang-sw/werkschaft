---
title: "코드 모드 스키마 다이어트 배치 7: Tier 2 도구 31개 점검, whiteboard.execute 반환 형식 보강 및 최종 린트 잠금"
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
sage-review-design-reviewed: 86388455f865a35b
sage-review-completeness-reviewed: 86388455f865a35b
completed: 2026-12-17
---

# MCP Schema Diet Batch 7: 31 Tier 2 Tools, whiteboard.execute and the Final CI Lock

## Background

This final child of `261214-epic-mcp-schema-diet-and-gap-audit` audits 31 Tier 2 tools in five files, completes the Tier 1 projection for `whiteboard.execute` and removes the temporary ratchet allowlists across all 176 tools. The Tier 2 audit covers the following files.
- `agents-plugin-tool/internal/mcp/toolsot/14_companion.d.ts` (12 tools: `companion.*`)
- `agents-plugin-tool/internal/mcp/toolsot/15_memo.d.ts` (4 tools: `memo.{list,add,edit,delete}`)
- `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts` (12 tools: `conv.*` (7), `ext.chat.*` (5))
- `agents-plugin-tool/internal/mcp/toolsot/20_computer_use.d.ts` (1 tool: `computer_use`)
- `agents-plugin-tool/internal/mcp/toolsot/21_transcript.d.ts` (2 tools: `transcript.{search,read}`)

After promotion (`8640f40d13`), `19f17cbae1` merged `baefa54493` into `develop`, adding `whiteboard.execute` in `agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts:136–158`. At `ee6600cadf95`, `tool_catalog_test.go:161–190` and generated metadata agree on 176 tools (13 direct, 49 core, 114 on demand). Of 30 core tools with generic returns, 29 already project a shape. Only `whiteboard.execute` lacks `@catalogReturn` despite its `@returnsGo mcp.boardExecuteResult` binding (`tools_generated.go:1166`). The existing `doc_return_shape_test.go:143–144,201–213` pins already include that binding.

Key baseline defects in these 5 files:
- **Layer 1:** `memo.*` (all 4), `companion.remember_episode`, `companion.phone_*`, `companion.delegate_work`, and all 5 `ext.chat.*` tools duplicate `@brief` verbatim inside `Description`; `companion.phone_putdown` (167 B), `companion.delegate_work` (162 B), `companion.phone_send` (156 B), `companion.phone_read` (148 B), `companion.remember_soul` (133 B), `memo.edit` (133 B), and `companion.act` (132 B) are among the longest `@brief` strings in the registry; `conv.search` (1,385 B), `conv.read` (1,383 B), `transcript.search` (1,399 B), `transcript.read` (1,370 B), and `companion.act` (1,342 B) sit near `1,450 B` (wire bytes include encoding/json escaping, as in `tool_schema_size_test.go:37-44`).
- **Layer 2:** 26 parameters across the 5 `ext.chat.*` tools have tautological descriptions echoing the parameter name; `ext.chat.propose_message.mentions[]` has an empty description; `companion.phone_putdown` restates union literals in prose; 22 tools declare raw `format?: string`; `memo.add` states the 8000-byte trimmed UTF-8 limit 3 times: twice as `(max 8000 UTF-8 bytes after trimming)` and once as `(1 to 8000 UTF-8 bytes after trimming)` (`agents-plugin-tool/internal/mcp/toolsot/15_memo.d.ts#L25-L33`).
- **Layer 3:** `memo.list` already returns the concrete inline type `{ memos: Record<string, unknown>[]; count: number }` in `15_memo.d.ts`, `tools_generated.go`, and `baseline.json`; `doc_return_shape_test.go`'s `returnShapeCoveragePolicy` actively rejects `@returnShape` on a concrete non-generic return and pins `shaped == 102`, `goTags == 65`, and `explicitTags == 37`, so preserve this concrete inline return without adding `@returnShape` / `@returnsGo`. `ext.chat.{list_conversations,get_messages,search}` return plain `string` and have no `format` parameter, so the same policy disallows `@returnShape`; document their output format in concise prose descriptions instead.
- **Layer 4:** `ext.chat.list_conversations.kind` is raw `string` despite a Go-verified strict 6-value enum (`"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"`, `mcp/ext_chat_tools.go`); `ext.chat.propose_message.mentions` has an empty description and `mentions[].offset` omits unit (UTF-8 bytes vs UTF-16 code units vs Unicode runes) and `text_md` dialect; `ext.chat.*` omits default/max `limit`, `cursor` paging, and `backfill`/`remote` latency/side-effects; `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*` omit lead-only / hosted-only / companion-profile restrictions, including `ext_chat_tools.go` host gating (`ExtChatService` nil check and access-refusal gating); inspect `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` in `wsdashboard/` before deciding whether they are closed enums.

- **Verified access boundaries:** Lead-key gating includes companion, memo, conv and ext.chat, but not transcript (`agents-plugin-tool/internal/mcp/server_inventory.go#L38-L40`). Companion memory and memo require companion-work; phone/act/delegate_work require companion-body; phone tools and delegate_work return deprecated no-op/redirect alias responses before their former host actions (`agents-plugin-tool/internal/mcp/companion_tools.go#L126-L162`, #L327-L341; `agents-plugin-tool/internal/mcp/memo_tools.go#L44-L51`). Profile/posture checks also apply (`agents-plugin-tool/internal/mcp/server_inventory.go#L104-L135`; `agents-plugin-tool/internal/mcp/companion_tools.go#L268-L297`). conv.history requires a hosted binding and host, with history opt-in except for open top-level companion-work and mini-assistant guests reading listed sessions; preserve the mini-assistant profile's narrower tool allowlist (`agents-plugin-tool/internal/mcp/mini_assistant.go#L14-L29` and `#L54-L60`, `agents-plugin-tool/internal/mcp/mini_assistant_test.go#L27-L50`) (`agents-plugin-tool/internal/mcp/conv_tools.go#L54-L107`). ext.chat requires a hosted open top-level lead, host, session access, service availability and conversation opt-in (`agents-plugin-tool/internal/mcp/ext_chat_tools.go#L34-L67`, #L148-L162; `agents-plugin-tool/internal/mcp/ext_chat_proposal.go#L16-L36`). Transcript requires a hosted binding and host, limits targets to caller/descendants, and has no conv_history_access gate (`agents-plugin-tool/internal/mcp/transcript_tools.go#L19-L83`).
- **Verified enum candidates:** remember_soul.kind is trimmed/stored, defaulting empty to note, without a closed vocabulary (`agents-plugin-tool/internal/wsdashboard/companion_soul.go#L592-L635`). The former phone-send host trims/stores tone and its expression mapper falls back to no expression for unknown strings; current MCP phone_send returns a deprecated alias response before using tone (`agents-plugin-tool/internal/wsdashboard/companion_phone_actions.go#L115-L141`, #L501-L527). conv.search/history kinds become parameterized SQL filters (`agents-plugin-tool/internal/wsdashboard/conv_host.go#L992-L1002`, #L1062-L1070; `agents-plugin-tool/internal/wsconvidx/query.go#L133-L139`; `agents-plugin-tool/internal/wsconvidx/range.go#L83-L98`). transcript.search kinds are trimmed/deduplicated and passed to ring filters; unknown audit kinds skip audit results rather than reject the call (`agents-plugin-tool/internal/wsdashboard/transcript_search.go#L83-L89`, #L114-L115, #L145-L152). These paths do not establish strict closed-enum validation for those four candidates.
- **Verified mention-offset gap:** The optional integer offset is checked only as nonnegative (`agents-plugin-tool/internal/wschat/records.go#L133-L137`; `agents-plugin-tool/internal/wschat/schema.go#L453-L478`, #L535-L550). MCP JSON-decodes mentions into proposals; send/edit preserve them for adapter RPC and JSON storage (`agents-plugin-tool/internal/mcp/ext_chat_proposal.go#L54-L70`; `agents-plugin-tool/internal/wschat/service.go#L108-L118`, #L181-L200; `agents-plugin-tool/internal/wschat/mutations.go#L29-L51`). Bounded Offset/offset searches in internal/wschat, frontend/src/ext-chat and sdk/ws-ext-python found only the field and validator in production source, with no offset-based text indexing or conversion. No UTF-8 byte, UTF-16 code-unit or rune contract follows from these paths; do not invent one.
- **Verified text_md rendering:** The daemon uses Goldmark's default parser for safe-link/image sanitation and parses bounded wsext tags into a display projection (`agents-plugin-tool/internal/wschat/wsext_markup.go#L107-L150`, #L325-L344). The UI renders a bounded Markdown subset (links, emphasis, inline/fenced code, headings, lists and quotes), displays raw HTML as text, and renders wsext mention nodes by user/label without offsets (`agents-plugin-tool/frontend/src/ext-chat/wsext-render.ts#L15-L76`). The Python template validates nonblank text and its UTF-8 byte limit, then echoes it without dialect conversion (`agents-plugin-tool/sdk/ws-ext-python/template-chat-adapter/adapter.py#L22-L41`). Document this implemented subset and wsext behavior; these paths do not promise a complete named Markdown dialect.

## Decisions

Follows cross-child decisions `(60)`–`(76)` and owner-confirmed amendment `(4211)` recorded in `261214-epic-mcp-schema-diet-and-gap-audit`:
- T0 patch-safe compatibility only (`(63)`).
- Tiered `@brief` byte caps (`<= 80 B` Tier 0/1, `<= 96 B` Tier 2) locked with **zero exceptions** across all 176 tools (`(68)`).
- All 3 ratchet allowlists from Child 1 (`@brief` cap, `Brief`/`Description` non-duplication, and `<= 1,450 B` wire cap across all listed surfaces) are deleted and turned into strict zero-exception CI assertions.
- **(5535) Batch 7 ownership and coverage after `baefa54493`.** With Batches 1–6 complete, the lead confirmed a single exception to the disjoint split in `(62)`/`(64)`. Batch 7 owns only `whiteboard.execute` in the former Batch 2 file. Apply `(70)`, `(74)` and `(76)` to the expanded inventory and lock **30/30 Tier 1 `CatalogReturn` projections** (24 `@returnsGo` with `@catalogReturn auto` and 6 `@returnShape` with explicit `@catalogReturn <TS>`). No generic Tier 1 result may remain opaque in the brief catalog.
- **(5536) Preserve the `companion.act` input contract under `(63)`.** Correct its brief without exposing `cosmetic_only`. The handler reads this key (`companion_tools.go:356`), but the declaration omits it (`toolsot/14_companion.d.ts:209–248`) and both direct calls and `ws/do` reject undeclared arguments (`tool_arguments.go:126–156,180–186`, `do_tool.go:160–168`). Adding it would change accepted calls.
- **Readable projections under `(4211)`.** Preserve the comment style and spacing of `RenderBriefCatalog` for all 30 projections. Apply the `14,000 B` Tier 1 lead working cap to the opted-in lead with the full five-field projection as well as the existing lead fixture. If either exceeds the cap, seek Owner confirmation before adjusting the ceiling. Preserve all meaning under `(4233)=a`.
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
- **Disjoint file ownership:** The Tier 2 audit owns `14_companion.d.ts`, `15_memo.d.ts`, `18_conversations.d.ts`, `20_computer_use.d.ts`, and `21_transcript.d.ts` among `toolsot/*.d.ts`. Under `(5535)`, edits to `08_board_tracker.d.ts` are limited to `whiteboard.execute` for its projection and any required ratchet fixes. Other permitted edits cover the ratchet-lock tests in `tool_catalog_test.go` / `tool_schema_size_test.go` / `tool_ratchet_test.go`, any stale substring test-pin files named in **Test pins** (`doc_return_shape_test.go`, `companion_act_catalog_test.go`, `companion_tools_test.go`, and `agents-plugin-wsflow/tests/`), and generated/baseline fixtures.
- **Test pins:** Check `doc_return_shape_test.go` (`TestDocBoardReturnShapeFlattening` / `testdata/return-shapes/conv-board.txt` — regenerate intentionally if `conv.board` brief/desc/Common changes), `companion_act_catalog_test.go`, `companion_tools_test.go`, and `agents-plugin-wsflow/tests/` for any stale substring pins across all 176 tools.
- **Final ratchet-lock checklist:** The Batch 7 test path must inspect and then remove the production entries from both current brief allowlists in `agents-plugin-tool/internal/mcp/tool_ratchet_test.go`: `briefByteCapAllowlist` has 14 remaining entries at lines `17-32`, all in Batch 7 namespaces, and `briefDescDuplicationAllowlist` has 18 remaining entries at lines `36-55`, all in Batch 7 namespaces. `tool_schema_size_test.go`'s `allToolSchemaByteCapAllowlist` at line `227` is already empty (`0` entries) after Batch 6. The final lock removes the production allowlist maps, leaving only synthetic unit-test fixtures for the evaluator in `tool_ratchet_test.go`, alongside the wire-cap allowlist removal and the 30/30 `CatalogReturn` and four-cap checks.
- **Budget and ancestry checks.** `6a1c864123` is an ancestor of `ee6600cadf95` under `(4229)`. The `(4211)` working caps remain in `tool_catalog_test.go:300–307`. The earlier `377e189c19cb` measurements (23,430 / 31,140 / 13,444 / 7,887 B for standard lead, full lead, Tier 1 lead and worker Tier 1) predate `whiteboard.execute`. Remeasure all four on the implementation base and after regeneration, including net input, return and brief changes under `(4228)`. The historical 556 B margin cannot establish opted-in lead headroom.
- **Workflow hygiene:** Keep execution guidance host-neutral by referring to resolved `exec.lock_profiles` and omitting `profile` when no remote offload is configured; do not hardcode a machine-specific remote profile name. Decisions (4234) and (4235) record technical resolutions of fact-population gaps; no open decisions remain.
- **Testing host rule:** Run Go tests in the approved Go verification environment selected through resolved `exec.lock_profiles`; never run local `go test` on Windows.

## Prior Decisions

- 261214-epic-mcp-schema-diet-and-gap-audit (date unrecorded, Cross-Child Decisions): "Final headroom belongs to Batch 7" — bearing: constrains
- 6a1c864123 (2026-12-15, commit): "Implemented settled owner policy decision (4211)=a (amending (74)) for realistic catalog test caps." — bearing: supports
- 7aa79d3bde (2026-12-16, commit): "Catalog bytes before and after: standard lead 23381 to 23430, full lead 31445 to 31140, Tier 1 lead unchanged at 13444 of 14000, worker Tier 1 unchanged at 7887." — bearing: supports
- `baefa54493` (2026-12-16, `261216-feat-whiteboard-sidecar-agent`) keeps executor discovery behind hosted lead opt-in and derives its detailed response from Go. Preserve those boundaries when projecting the brief return under `(5535)`.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Five Tier 2 declaration files, one declaration in `08_board_tracker.d.ts`, ratchet/catalog tests, generated fixtures and plugin tests. |
| scope.surface | public-interface | MCP input schemas and RenderBriefCatalog output. |
| scope.new_public_symbol | no | All 31 Tier 2 tools and `whiteboard.execute` already exist. |
| scope.new_type_contract | yes | Phase 1 projects the executor result in brief signatures and narrows ext.chat.list_conversations.kind after parity verification. |
| scope.test_surface | existing | internal/mcp/tool_catalog_test.go, tool_schema_size_test.go, tool_ratchet_test.go and agents-plugin-wsflow/tests/. |
| complexity.reuse_points | confirmed | Existing returnShapeCoveragePolicy, RenderBriefCatalog and ratchet evaluators. |
| complexity.side_effect_risk | moderate | Generated schemas and final shared CI budgets affect all 176 tools. |
| risk.correctness | moderate | Enum parity and return projections must preserve accepted calls. |
| risk.fit | moderate | All four budgets must preserve readability, including Tier 1 lead with the executor visible. |
| risk.test | moderate | Allowlist removal spans generated fixtures, substring pins and TypeScript checks. |
| risk.security_or_contract | moderate | Gating descriptions and narrowing touch caller-visible contracts. |

## Phases

### Phase 1: Audit 31 Tier 2 Tools, Project whiteboard.execute and Lock CI

1. **Layer 1 (`@brief` & `Description`):**
   - Trim all 31 `@brief` strings to `<= 96 B` and remove verbatim `Brief`–`Description` duplication across `14_companion.d.ts`, `15_memo.d.ts`, and `18_conversations.d.ts`.
   - Remove the `cosmetic_only` recommendation from `companion.act` under `(5536)`. Preserve its visual and speech options, pacing defaults and interruption conditions. Verify the regenerated brief against the unchanged input properties.
   - Give healthy headroom below `1,450 B` to `conv.search`, `conv.read`, `transcript.search`, `transcript.read`, and `companion.act`.
   - Check `whiteboard.execute` against the Tier 1 `80 B` expanded brief cap, exact/prefix duplication against `DocDescription` (it uses `@wireDesc`) and `1,450 B` maximum wire size across `ws` and `wsflow`. Run `TestWhiteboardExecutorCatalog` and the global ratchets. Fix violations in this declaration under `(4233)=a` without exceptions or loss of calling guidance.
2. **Layer 2 (Inputs & `Common:` folding):**
   - Delete the 26 tautological parameter descriptions across `ext.chat.*` (or replace with real constraints/defaults), fill the empty `ext.chat.propose_message.mentions[]` description, and remove prose that repeats the `companion.phone_putdown` enum. State once that `memo.add` text must occupy 1 to 8,000 UTF-8 bytes after trimming.
   - Preserve `format?: string` for every input backed by `wantsJSON`; do not narrow those inputs to a closed enum. Keep this aligned with `(63)`, `(4225)`, and the Batches 2–6 treatment.
3. **Layer 3 (`ReturnShape`):**
   - Preserve `memo.list`'s concrete inline return type `{ memos: Record<string, unknown>[]; count: number }` already present in `15_memo.d.ts`, `tools_generated.go`, and `baseline.json`; do not add `@returnShape` / `@returnsGo`, because `doc_return_shape_test.go`'s `returnShapeCoveragePolicy` rejects `@returnShape` on a concrete non-generic return and pins `shaped == 102`, `goTags == 65`, and `explicitTags == 37`. The plain-`string` `ext.chat.{list_conversations,get_messages,search}` tools have no `format` parameter, so the policy also disallows `@returnShape`; document their output format in concise prose descriptions instead.
   - In `toolsot/08_board_tracker.d.ts`, add `* @catalogReturn auto` beside `@returnsGo mcp.boardExecuteResult` on `whiteboard.execute`. Check the rendered fields against `whiteboard_execute_result.go:18–24`. Require `status` and `request_id`. Keep `agent_id`, `results` and `error` optional. The shallow `results` map projects as `Record<string, unknown>` under `toolgen/return_shape.go:519–597`. Test opacity at the top level so nested maps remain valid. Keep `ReturnType: Record<string, unknown>`, the detailed `ws/doc` shape, inputs, JSON injection and runtime access unchanged. Only brief signatures use `CatalogReturn` (`tool_catalog.go:357–361`). The existing 102/65/37 counts stay fixed.
4. **Layer 4 (Missing essentials & strict enums):**
   - Under `(4225)`, narrow `ext.chat.list_conversations.kind` to `"channel_public" | "channel_private" | "dm" | "mpim" | "mail_folder" | "feed"` only after exact parity with the handler check at `agents-plugin-tool/internal/mcp/ext_chat_tools.go:134-135` and the schema site at `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts:335-339`, plus wire and all-four-catalog-budget verification. Inspect `wsdashboard/` validators for `companion.remember_soul.kind`, `companion.phone_send.tone`, `conv.*.kinds`, and `transcript.search.kinds` and narrow ONLY if strictly closed-enum validated.
   - Document `ext.chat.propose_message.mentions`, the nonnegative pass-through `mentions[].offset` with unspecified text unit under (4234), the implemented `text_md` Markdown subset and wsext behavior under (4235), `ext.chat.*` default/max `limit`, `cursor` paging, and `backfill`/`remote` behavior (verified from Go handlers).
   - Document lead-only / hosted-only / companion-profile gating on `companion.*`, `memo.*`, `conv.history`, `ext.chat.*`, and `transcript.*`, including `ext_chat_tools.go` host gating (`ExtChatService` nil check and access-refusal gating). For `conv.history`, include both companion-work and mini-assistant guest exceptions to history opt-in while preserving the mini-assistant profile's narrower tool allowlist.
5. **Final Epic-Wide Strict CI Lock & Before/After Accounting:**
   - Remove the three temporary ratchet allowlists introduced in Child 1 (the wire map at `tool_schema_size_test.go:227` and both brief maps at `tool_ratchet_test.go:17–32` and `:36–55`), enforcing strict zero-exception CI assertions across all 176 tools. The current brief maps have 14 and 18 remaining Batch 7 entries respectively; `tool_schema_size_test.go:227` already has an empty (`0`-entry) wire-cap map. The final lock removes the production allowlist maps, leaving only synthetic unit-test fixtures for the evaluator in `tool_ratchet_test.go`:
     - `@brief` `<= 80 B` (Tier 0/1) and `<= 96 B` (Tier 2);
     - Zero `Brief`–`Description` exact/prefix duplication;
     - `<= 1,450 B` wire cap across all listed surfaces (`ordinary`, `cutover`, `daemon.*`, `studio.*`, `git.search`, `tracker.ui`, `fs.*`, `agent.*`).
   - Add the global **30/30 Tier 1 `CatalogReturn` assertion** in `tool_catalog_test.go` and update its historical 29-projection budget comment. Enumerate all 49 core entries independently of discovery and select the generic object, array and union return types in `doc_return_shape_test.go:213`. Require all 30 (24 automatic and 6 explicit) to render concrete top-level shapes via `RenderBriefCatalog`. Fail on any missing or opaque projection. Exclude string returns such as `whiteboard.read_referenced` even when they have `@returnShape`. Run `TestToolCatalogTypeScriptSyntax` with `tsc --noEmit`.
   - In `TestToolCatalogTiersAndBudget`, keep the four working caps (28,000 B standard lead, 32,500 B full lead, 14,000 B Tier 1 lead, 8,500 B worker Tier 1). Also render Tier 1 for an opted-in hosted lead using live discovery as in `TestWhiteboardExecuteHostedCatalog` (`whiteboard_sidecar_test.go:33–57`). Before measuring, assert that the `whiteboard.execute` signature contains all five projected fields and that `whiteboard.query` is hidden (`server_inventory.go:475–485,515–520`, `whiteboard_sidecar.go:260–292`). Record bytes and headroom for both Tier 1 lead variants. If either exceeds 14,000 B, escalate with measurements for Owner cap confirmation under `(4233)=a`. Never omit keys, trim meaning or compress formatting to fit. After all checks pass, tighten each ceiling to measured usage plus modest headroom, covering both lead variants under the same Tier 1 ceiling.
   - Audit `agents-plugin-wsflow/` playbooks/tests for any stale schema-pin breaks (`pytest` plus the approved full Go package suite).
   - Regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, and `testdata/return-shapes/conv-board.txt` (if changed); record full epic before-vs-after byte savings in `### Result` (pre-load `<tool-catalog>` standard/full/Tier1/worker, Tier 0 `tools/list`, full `tools_golden.json`, and aggregate `ws/doc` across all 176 tools).

**Verification boundary:**
- `ws-toolgen -check` passes cleanly.
- `go test ./internal/mcp/... ./cmd/ws-toolgen/...` passes in the approved Go verification environment with zero ratchet allowlist entries remaining, 30/30 Tier 1 `CatalogReturn` coverage locked (24 automatic, 6 explicit, zero opaque), `tsc --noEmit` passing, all 4 `(4211)` working caps verified (`28,000 B`/`32,500 B`/`14,000 B`/`8,500 B`), the opted-in lead projection verified within the Tier 1 lead cap, and the final post-diet ceilings tightened with modest headroom.
- `agents-plugin-wsflow` contract tests (`pytest`) pass cleanly.
- `### Result` records final epic-wide before/after byte measurements against the 2026-12-14 baseline (`tools_golden.json` 162,674 B, `<tool-catalog>` T1 11,112 B / T2 13,442 B, `ws/doc` 229,127 B), plus the measured post-diet catalog ceilings. Distinguish the historical 175-tool baseline from the 176-tool inventory. Include the opted-in Tier 1 lead measurement, signed change and remaining headroom with `whiteboard.execute` projected.

### Result (63184736cd33) - 2026-12-17

`63184736cd33` audited all 31 Tier 2 tools, regenerated the catalog and fixtures, and removed all three production exception lists. The 176 tools (13 direct, 49 core, 114 on demand) meet the 80/96 B brief limits, the exact/prefix duplication check and the 1,450 B wire limit across the tested surfaces. `22552202702b7795199274ec2267ef3804f32151` restored the conversation ring scope of `conv.history` and the display text used for byte paging in `conv.read` under (4233)=a. Their briefs measure 93 and 96 B and their wire definitions measure 1,283 and 1,322 B.

All 30 generic core returns now have concrete top-level projections (24 automatic and 6 explicit). In opted-in hosted discovery, `whiteboard.execute` shows required `status` and `request_id` plus optional `agent_id`, `results` and `error`. Discovery hides `whiteboard.query`. The detailed return inventory stayed at 102 shapes (65 Go and 37 explicit). `memo.list` kept its inline type.

**T0 compatibility.** Both versions accept an omitted `ext.chat.list_conversations.kind` or one of the same six exact literals. The old and new handler checks at `internal/mcp/ext_chat_tools.go:119–136` reject blank, padded and unknown values. The new schema lets Code Mode reject invalid literals earlier (`do_tool.go:160–176,240–251`). Valid calls work in both directions. Open filters and `format` remain strings. The direct and Code Mode prechecks still reject the undeclared `companion.act.cosmetic_only` argument (`tool_arguments.go:126–156,180–186`, `do_tool.go:160–168`). Neither version changes stored data or needs recovery. The chat guidance covers bounded Markdown and wsext rendering and describes mention offsets as nonnegative pass-through integers with no established text unit.

#### Epic accounting

All values are bytes. The 2026-12-14 audit covered 175 tools. The Batch 7 base `953ddb80de56` and final `22552202702b` both include the executor and cover 176 tools. `git merge-base --is-ancestor 6a1c864123 953ddb80de56` passed.

| Catalog | Epic start | Batch 7 base | Final | Epic change | Batch 7 change | Final cap | Spare |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Standard lead | 21,399 | 23,425 | 23,392 | +1,993 | −33 | 24,000 | 608 |
| Full lead | 29,483 | 31,135 | 31,310 | +1,827 | +175 | 32,000 | 690 |
| Tier 1 lead | 11,112 | 13,444 | 13,444 | +2,332 | 0 | 13,800 | 356 |
| Tier 1 worker | 6,709 | 7,887 | 7,887 | +1,178 | 0 | 8,100 | 213 |
| Opted-in hosted Tier 1 lead | — | 12,735 | 12,820 | — | +85 | 13,800 | 980 |

The two Tier 1 lead fixtures leave 556 and 1,180 B under the Owner's 14,000 B ceiling. The tightened caps preserve the existing layout and all five executor fields. Across all definitions, Batch 7 changed signature inputs by +71 B, returns by +85 B and briefs by −663 B. Discovery selects different subsets for each catalog.

| Surface | Epic start | Final | Change |
| --- | ---: | ---: | ---: |
| Tier 0 tools/list, 13 direct definitions, compact UTF-8 | 11,311 | 11,454 | +143 |
| Tier 2 index excluding two leading newlines | 13,442 | 11,089 | −2,353 |
| Aggregate ws/doc (`formatDocDetail`) | 229,127 | 226,584 | −2,543 |
| Compact UTF-8 golden against the recorded audit | 162,674 | 148,409 | −14,265 |
| Compact UTF-8 golden against `f8a8213b7c` | 162,921 | 148,409 | −14,512 |
| Indented golden file against `f8a8213b7c` | 227,511 | 212,788 | −14,723 |

The raw Tier 2 index measures 11,091 B. The direct-tool comparison uses `f8a8213b7c`. Compact measurements use unescaped UTF-8 and no separator spaces. The historical audit and the checked-in snapshot have different starting sizes. At the Batch 7 base, the trimmed index measured 11,752 B, aggregate detail 222,800 B and compact golden 147,261 B.

#### Verification and review

- Locked `go test -count=1 -timeout 40m -json ./internal/mcp/... ./cmd/ws-toolgen/...` passed all three packages with 6,692 pass events including package results and 11 skips. Both catalog syntax checks ran with `tsc --noEmit` 7.0.2.
- `TestJSTestwaitRatchet`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, native and `GOOS=windows` vet on both Go trees, `ws-toolgen -check`, `generate-package-assets.py --check` and `git diff --check` passed.
- `uvx --offline pytest -q -rs agents-plugin-wsflow/tests` passed 251 tests and 368 subtests with five environment skips. Verification emitted zero warnings.
- The lead's independent full review covered correctness, fit, tests and performance over `953ddb80de56..22552202702b`. Round 1 (`ecafcc49-01-findings.md`) identified B7-01. Round 2 (`bce07911-01-findings.md`) verified the repair and cleared all four lenses with no open findings. The lead accepted deferral of pre-existing Minor B7-F1 at `toolsot/18_conversations.d.ts:224`. A follow-up should distinguish direct `conv.read.max_bytes` limits from the Code Mode inner call budget.
