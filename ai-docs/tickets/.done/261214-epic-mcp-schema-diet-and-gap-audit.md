---
title: "코드 모드 MCP 툴 스키마 다이어트 및 4층위 공백 보강 에픽"
sage-review-design: completed
sage-review-design-reviewed: 366128534e4f8caf
completed: 2026-12-17
---

# Code Mode MCP Tool Schema Diet and 4-Layer Gap Audit

## Scope

Reduce redundant MCP schema and documentation text on pre-load and full-load surfaces while fixing missing caller-essential contracts across all 175 tools in `agents-plugin-tool/internal/mcp/toolsot/*.d.ts` (22 source files: 13 Tier 0 direct, 48 Tier 1 core, 114 Tier 2 on-demand) and their rendering/codegen pipeline (`toolgen/`, `doc_tool.go`, `tool_catalog.go`, `code_mode_catalog.go`, `server_inventory.go`).

Measurement history (compare like surfaces and encodings):
- The 2026-12-14 audit used 162,674 B for compact `tools_golden.json`, 229,127 B for aggregate compact `ws/doc`, and 11,112 B / 13,442 B for Tier 1 declarations / the Tier 2 index. These are the historical comparison figures in Child 7. Across `tools_generated.go` at `f8a8213b7c`, the longest Tier 2 `@brief` is 229 B (`studio.inspect`), while `exec.shell` (241 B) is Tier 0.
- Full direct `tools/list` (`agents-plugin-tool/internal/mcp/testdata/tools_golden.json`, 175 tools at `f8a8213b7c`): 162,921 B compact JSON, of which 92,923 B (57.0%) is prose (`description` 48,207 B + parameter `description` 44,716 B). Nine tools in `allToolSchemaByteCapAllowlist` (`agents-plugin-tool/internal/mcp/tool_schema_size_test.go#L227-L237`) currently exceed `toolSchemaByteCap = 1,450 B`.
- Full `ws/doc` compact text across 175 tools: 229,140 B pre-Child-1 (`formatDocDetail` over `tools()`), reduced by Child 1 (`db66e508`, `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` Result) to 221,261 B (−7,879 B) via `formatDocDetail` dedup (56 tools: 29 exact, 27 prefix) and `docCommonParameter` folding (`format` 81/97, `session_key` 134/153).
- Layer 4 gaps at `f8a8213b7c`: 29/48 Tier 1 tools and 92/175 total tools have fully opaque generic return types (`doc_return_shape_test.go:206–210`, 64 `@returnsGo` + 28 `@returnShape`). The partially typed `cron` and `memo.list` returns are outside this count. Nine tools have empty wire parameter descriptions in `testdata/tools_golden.json` (`exec.locked` 21/23, `whiteboard.query` 13/20, `agent.revoke` 4/5, `agent.grant` 2/7, `fs.grep` 2/14, `fs.edit` 1/4, `git.merge_plan` 1/5, `ext.chat.propose_message` 1/10, `agent.spawn_batch` 1/5). Multiple role and hosted gates are undocumented.
- Closed-enum candidates include `whiteboard.query.{status,fields}`, `tickets.{template,checklist}.type`, `review.stamp.verdict` and `ext.chat.list_conversations.kind`. Under `(4225)`, verify handler and preflight parity, wire size and all four catalog budgets. `tickets.query.fields` stays `Array<string>` under `(4228)`.

All work addresses four audit layers together:
1. **Layer 1 (Verbose tool descriptions):** Compress `@brief` to non-inferable essentials (`<= 80 B` for Tier 0/1, `<= 96 B` for Tier 2), eliminate `Brief`–`Description` duplication, and strip internal implementation details and field re-listings from `Description`.
2. **Layer 2 (Verbose input descriptions):** Fold canonical `format`/`session_key` into `Common:`, delete name/enum tautologies, and state cross-parameter rules once.
3. **Layer 3 (Verbose output descriptions):** Factor duplicated inline `@returnShape` blocks (`tracker.query`, `tickets.query`, `agent.list`), move `fs.*` JSON shape prose out of `format` into `@returnShape`, and stop restating `ReturnShape` fields in prose.
4. **Layer 4 (Missing essential descriptions):** Expose concise top-level return keys for opaque Tier 1 tools in `<tool-catalog>`, restore missing parameter docs without breaching the `1,450 B` wire cap via `@wireOmit`/`@wireDesc`, narrow Go-verified closed enums to TS literal unions, document hidden `ws/do` JSON auto-injection quirks (`fs.*`, `agent.list`), and document role/hosted gates.

## Non-Scope

- Renaming MCP tools, renaming parameters, changing runtime argument validation semantics, or breaking wire compatibility (no T3 minor-bump changes).
- Changing `ws/do` runtime JSON auto-injection behavior (`shouldAutoInjectJSONFormat`) for `fs.*` or existing `string`-returning tools.
- Deleting deprecated T0 compatibility aliases from dispatch (`agent.spawn_batch`, `agent.collection_release`, `companion.phone_*`, `companion.delegate_work`, `delegation.report`).
- Rewriting playbooks under `agents-plugin-wsflow/` beyond verifying and updating any stale substring pin or contract test broken by schema cleanup.

## Child Tickets

| Child | Status | Landing commit | Outcome |
|---|---|---|---|
| `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` | `.done/` | `cc98c1a168a7783ff55ad79c05554a6d65e34a7d` | Child 1 foundation: structural generator/renderer/lint engine (`formatDocDetail` dedup, `docCommonParameter` folding, `CatalogReturn` engine with 0 tools enabled in Child 1, `@wireOmit`/`@wireDesc`, `@returnShape` string allowance, adapter/deprecated visibility cleanup, ratchet CI lints); reduced aggregate `ws/doc` by 7,879 B. |
| `261214-chore-mcp-schema-diet-exec-fs-board-tracker` | `.done/` | `521dce3afc299bcf888d2a0b6ad153c99c5c3aa6` | Child 2: audited 34 tools (`exec.*`, `fs.*`, `whiteboard.*`, `tracker.*`, `wiki.*`, `git.search`), 0 opaque Tier 1, reduced owned wire totals, added 7 explicit return shapes (to 99 shapes: 64 Go + 35 explicit), removed all owned ratchet exceptions; max wire 1,439 B ws / 1,443 B wsflow. |
| `261214-chore-mcp-schema-diet-core-config-workflow` | `.done/` | `d0c04d60dea235cecb5b0ca722096fa77dce610d` | Child 3: audited 32 declarations across `00_common`, `01_core`, `04_config`, `06_documents`, `12_workflow_playbook`; enabled 3 Tier 1 projections (agenda/workflow/branch), removed 11 brief and 6 duplication exceptions, reached 93 shapes and 29 explicit tags with T0 wire parity. |
| `261214-chore-mcp-schema-diet-git-worktree-notes-mailbox` | `.done/` | `115fc30197ffef98ce461daaefb1b9756d904cb4` | Child 4: audited 25 tools across `05_git_worktree`, `07_notes`, `09_mailbox`; published 16 automatic and 3 explicit Tier 1 projections (including `note.query`, `mailbox.send`, `mailbox.recipients`), removed 12 brief and 3 duplication exceptions, added optional redirect metadata to full send receipt. |
| `261214-chore-mcp-schema-diet-tickets-review-agents` | `.done/` | `c55dcee3a6fb86889582dfc8b91b7d0f616373d0` | Child 5: audited 26 tools across `11_tickets_review_path`, `16_delegation`, `19_agent`; published 7 Tier 1 projections (5 Go + 2 explicit), removed 8 brief and 5 duplication exceptions, narrowed ticket/review enums under handler/ws-do parity, kept T0 compatibility. |
| `261214-chore-mcp-schema-diet-studio-daemon-session` | `.done/` | `377e189c19cbe1fd2aa53469e3e35a3d218261a7` | Child 6: audited 27 Tier 2 tools across `03_studio`, `17_daemon`, `10_dashboard`, `13_session`; all met wire limits, largest brief 83 B, largest schema `daemon.highlight` 1,440 B in wsflow, removed all Batch 6 ratchet exceptions, kept dashboard adapters hidden. |
| `261214-chore-mcp-schema-diet-companion-conv-final-lock` | `.done/` | `cb4103571c7d88039ebc3d590b7cff14f88aabb3` | Child 7: audited 31 Tier 2 tools, removed all production exception lists, locked 30/30 Tier 1 projections (24 auto + 6 explicit, 0 opaque) and 102-shape inventory (65 Go + 37 explicit), tightened final catalog caps to 24,000/32,000/13,800/8,100 B, and live self-verified the daemon catalog. |

## Cross-Child Decisions

- **(60) Combined structural engine + 4-layer `.d.ts` audit:** Combine generator/renderer/lint waste removal (`ws/doc` dedup, `Common:` collapsing, `1,450 B` cap separation, `ReturnShape` bloat cleanup) with the full 4-layer audit across all 175 tools.
  - Rejected: Pre-load list diet only (leaves `ws/doc` structural waste and Layer 4 missing docs unaddressed); `.d.ts` prose-only edits without renderer/generator changes (leaves ~15.7 KB of structural duplication intact and cannot resolve `1,450 B` cap-starved tools like `exec.locked`).
- **(61) Tier 1 top-level return keys:** Publish concise return keys in `<tool-catalog>` for all 29 opaque Tier 1 tools to reduce `ws/do` guesswork and `ws/doc` round-trips. Under `(4211)`, the four working caps govern catalog size while Children 3–5 add projections. Brief trimming remains required under `(68)` independently of projection funding.
  - Rejected: Keeping all Tier 1 returns opaque `Record<string, unknown>` permanently; deferring return-key exposure until after a separate post-diet phase.
- **(62), (64) Phased epic + 7 disjoint child tickets:** Land Child 1 (pure structural foundation) first, followed by 6 disjoint `.d.ts` namespace-audit child tickets covering all 22 `toolsot/*.d.ts` files (175 tools, 0% `.d.ts` overlap; Children 2–6 parallel-authorable after Child 1; Child 7 lands last to remove ratchet allowlists and lock final strict CI caps).
  - Rejected: Writing a full 175-tool manual spreadsheet before ticketing; stopping after only the top 15–20 heaviest tools.
- **(63) Compatibility Tier T0, strict handler-verified enum narrowing, `fs.*` text-default preservation, intentional baseline regen:** Every change preserves wire tool names, parameter names, runtime validation, and `ws/do` JSON auto-injection (T0 transparent, patch-safe on `develop`). Literal-union narrowing is restricted exclusively to parameters whose Go handlers already enforce that exact closed enum without preflight mismatch (`do_tool.go:240–251` checks literal membership before handler normalization, so open or preflight-incompatible strings remain `string`). `fs.*` keeps `ReturnType: "string"` so existing `ws/do` scripts continue receiving text by default while JSON shapes move into `@returnShape`. `tools_golden.json`, `testdata/return-shapes/baseline.json`, and `conv-board.txt` are regenerated intentionally with diff review.
- **(65) Dedicated `CatalogReturn` field for Tier 1 shallow return keys (`RenderBriefCatalog` only):** Add `CatalogReturn` on `ToolCatalogEntry` (auto-derived 1-level anonymous inline TS object/array type from `@returnsGo`, plus `@catalogReturn` override for the raw-TS `@returnShape` Tier 1 tools — expanded from 4 to all 6 under `(70)`, and per-tool opt-in under `(74)`/`(76)`) rendered only in `<tool-catalog>`.
  - Rejected: Mutating `ReturnType` directly (alters `ws/doc(format:"json")` `return_type`, risks `tsc` named-type shadowing on `note.write`'s `type Record`, and breaks `TestDocReturnShapeBindings`).
- **(66) Wire-vs-doc separation (`@wireOmit` / `@wireDesc`) + ratchet CI lints:** Support optional parameter-level `@wireOmit` and tool-level `@wireDesc` in `toolgen` + `tool_catalog.go` so `tools/list` fits `<= 1,450 B` while `ws/doc` reads full parameter prose from `ToolCatalogEntry` (updating `TestToolCatalogVisibleDetailsAreLossless` to allow doc enrichment while asserting schema-constraint identity), paired with shrinking ratchet allowlists in Child 1 tightened to 0 exceptions in Child 7.
  - Rejected: Prose-only trimming (physically cannot fit `exec.locked` 23 wire params, `whiteboard.query` 20 params, or `daemon.highlight` 5,437 B after namespace expansion under `1,450 B` while preserving readable `ws/doc` docs).
- **(67) `ws/doc` compact-text dedup + `docCommonParameter` canonical folding:** In `formatDocDetail` (compact text only; `ws/doc(format:"json")` stays lossless T0), suppress `Description` when equal to `Brief` and strip a leading `Brief + " "` prefix; widen `docCommonParameter` to fold canonical `format` boilerplate (`""`, `"Output format."`, `"Output format: text or json."`, `"\"json\" for structured output."`, `"json for structured output; compact text otherwise."`) on both `string` and `"text" | "json"` enum params while preserving tool-specific `format` caveats (`agent.list`, `fs.*`, explicit `"default": "text"`) and distinct `session_key` semantics (`cron`, optional `config.*`/`playbook.read`/`doc`/`do`/`call`, `dashboard.*`).
  - Rejected: Rewriting all 175 descriptions without fixing the renderer (leaves ~15.7 KB of structural duplication).
- **(68) Tiered `@brief` byte cap (`<= 80 B` Tier 0/1, `<= 96 B` Tier 2):** Enforce `<= 80 B` on always-injected Tier 0/1 briefs and `<= 96 B` on on-demand Tier 2 briefs (after namespace expansion where applicable; `ferrule` at 63 B fits naturally).
  - Rejected: Uniform 80 B max across all tiers (too tight for multi-caveat Tier 2 tools); uniform 96 B max across all tiers (leaves unnecessary ambient weight in Tier 0/1).
- **(69) Hide 2 adapter-only `dashboard.*` tools and 6 deprecated companion/delegation aliases from agent discovery:** Hide `dashboard.intake` and `dashboard.inbox_drain` from agent `<tool-catalog>` and `ws/doc` (keeping dispatch and adapter-tested `tools/list` paths intact), and hide the 6 deprecated companion/delegation T0 aliases (`companion.phone_{pickup,read,send,putdown}`, `companion.delegate_work`, `delegation.report`) from discovery while keeping dispatch callable for T0.
  - Rejected: Hiding only the 2 adapter-only tools; keeping discovery visibility for both groups.
- **(70) Explicit `@catalogReturn` on all 6 `@returnShape` Tier 1 tools:** Of the 29 opaque Tier 1 tools, 23 carry `@returnsGo` (auto-derived by `renderShallowShape`) and 6 carry raw-TS `@returnShape` (unions `note.query`, `tickets.query`, `agent.list`, `mailbox.send`; single objects `git.resolve_impl_branch`, `mailbox.recipients`). All 6 get an explicit `@catalogReturn` tag so `(65)`'s "all 29 project a shape" holds. Under `(74)`, those tags are added by the Children 3–5 that own each `.d.ts` file, not by Child 1.
  - Rejected: Auto-projecting `@returnShape` into `CatalogReturn` (`@returnShape` is an opaque raw-TS string, so shallow projection would need a TS type parser in `toolgen`, and explicit tags keep each shape's bytes under author control for the Tier 1 budget).
- **(71) `session_key` reconciliation keeps the `withSessionKeyToolSchemas` postprocessor and adds a CI parity test:** The test asserts that every tool selected by `toolSchemaRequiresSessionKey` (including `configKeyEntryForTool` lead-authority tools) declares `session_key` in `toolsot/*.d.ts`, with the same presence, type, and required-ness (`playbook.render` optional) in `ToolCatalogEntry.Params` as in the postprocessed wire `inputSchema`. It does not compare descriptions: the postprocessor overwrites wire wording with `"Your ws session key."`, and wording cleanup belongs to Children 2–7.
  - Rejected: Deleting the hardcoded list and relying on `.d.ts` alone (the `configKeyEntryForTool` branch is runtime-derived, risking a silent T0 wire change); deleting `.d.ts` declarations (`ToolCatalogEntry.Params`/`ws/doc` would lose `session_key`).
- **(72) Adapter-only `dashboard.*` tools stay in `filteredToolsFor` `tools/list`:** Hiding for `(69)` applies only to `codeModeVisibleTools` (`<tool-catalog>`) and `ws/doc` (`handleDoc` lookup/search). `filteredToolsFor` and `tools()` keep returning `dashboard.intake`/`dashboard.inbox_drain` unchanged, and the work adds no separate adapter-vs-agent `tools/list` path.
- **(73) `session_key` folding set:** `docCommonParameter` folds `session_key` when its TS type is `string`, its residual schema is empty, and its description is `""`, `"Your ws session key."`, `"Caller's ws session key."`, or `"Session key."`. Every other variant stays under `Parameters:`.
  - Rejected: Folding lead-scoped variants too (`Common:` would erase the lead-authority requirement that callers cannot infer).
- **(74) Per-tool `CatalogReturn` opt-in, amended by `(4211)`:** Child 1 shipped the engine with zero projections enabled. Children 3, 4 and 5 enable 3, 19 and 7 projections respectively in their own `.d.ts` files. Children 2 and 6 own none. Child 7 locks 29/29 coverage. `(4211)` supersedes the original requirement to fund projections from each namespace’s brief trims.
  - Rejected: Child 1 trimming Tier 1/Tier 2 briefs and enabling all 29 (breaks the disjoint `.d.ts` split confirmed in `(62)`/`(64)`); moving shared cap ownership into the parallel Batches 2–6 work.
- **(4211) Owner-confirmed policy `a`, amending `(74)` (2026-12-15):** Publish all 29 Tier 1 opaque return projections without changing comment style or compressing whitespace in `RenderBriefCatalog`. The estimates below cover return projections alone, before brief trims or input changes. The lead projections cover all 29 tools and the worker projections cover 17.

  | Catalog fixture | Baseline at `f8a8213b7c` | Estimated increase | Estimated total | Previous cap | Working cap |
  |---|---:|---:|---:|---:|---:|
  | Standard lead (96 tools) | 21,399 B | 2,716 B | 24,115 B | 28,000 B | 28,000 B |
  | Full lead (120 tools) | 29,483 B | 2,716 B | 32,199 B | 30,000 B | 32,500 B |
  | Tier 1 lead (48 tools) | 11,112 B | 2,716 B | 13,828 B | 12,000 B | 14,000 B |
  | Worker Tier 1 (31 tools) | 6,709 B | 1,585 B | 8,294 B | 7,000 B | 8,500 B |

  The one-file change `6a1c864123` updates the cap literals in `agents-plugin-tool/internal/mcp/tool_catalog_test.go:288–295`. See the dispatch check in `(4229)`.
  - Rejected: `(b)` Compressing `RenderBriefCatalog` formatting (`/** @brief */ -> //` plus whitespace/indent stripping), which still falls 296 B short on worker Tier 1 (998 B maximum recovery versus a 1,294 B deficit) and degrades readability.
  - Rejected: `(c)` Keeping `7,000 B` / `12,000 B` / `30,000 B` unchanged, which leaves only 291 B before trims for worker Tier 1, omits most frequently used worker Tier 1 return projections, and relaxes Batch 7's 29/29 lock.
- **(76) Opt-in is declared in the owning `.d.ts` (renumbered from `(75)` due to whiteboard collision):** `@catalogReturn auto` opts a `@returnsGo` tool into `renderShallowShape`, and `@catalogReturn <TS>` gives an explicit 1-level inline TS shape, which is the only path for `@returnShape` tools. A Tier 1 opaque tool without the tag keeps today's opaque return type in `<tool-catalog>`.
  - Rejected: A central enablement list in Go test or generator code (Children 2–6 run in parallel and would conflict on a shared central list, whereas `.d.ts`-local tags keep each child inside its own files).

- **(4224) Final headroom belongs to Batch 7:** Per `(4211)` and `261214-chore-mcp-schema-diet-companion-conv-final-lock`, verify all four working caps after integrating Batches 2–6 and completing the final audit. Tighten each ceiling to its measured post-diet size plus modest headroom. Record the sizes and final ceilings in the Batch 7 Result. The estimates above cannot determine final margins.
- **(4225) Enum verification belongs to the owning batches:** Under `(63)`, `(66)` and `(4211)`, every narrowed input must preserve accepted calls and fit both the 1,450 B wire cap and all four catalog budgets. See `(4228)` for `tickets.query.fields`. Batches 6 and 7 verify their remaining candidates against handlers and `ws/do` before narrowing. No fixed count of narrowed parameters is required.
- **(4226) Shared budget ownership:** Per `(4211)`, the four working caps supersede older child budget references. Batches 2–6 leave those literals untouched. Only Batch 7 tightens them.
- **(4227) Budget the six explicit projections by batch:** Per `(65)` and `(70)`, show selected caller-essential top-level keys with accurate optionality and array/union branches. Keep the full shapes in `ws/doc`. Copying the complete `@returnShape` text into the catalog would exceed `(4211)`. Measure net bytes over the existing opaque signatures. The 23 automatic projections account for +2,130 B lead and +1,129 B worker, leaving +586 B and +456 B respectively within the projection estimate.

  | Batch | Auto lead / worker | Explicit lead / worker | Explicit allocation (net bytes) |
  |---|---:|---:|---|
  | 3 | 117 / 32 | 36 / 36 | `git.resolve_impl_branch` 36 |
  | 4 | 1,740 / 887 | 324 / 324 | `note.query` 107, `mailbox.send` 146, `mailbox.recipients` 71 |
  | 5 | 273 / 210 | 226 / 96 | `tickets.query` 96, `agent.list` 130 (lead only) |

- **(4228) Include input growth in each batch’s budget:** Measure the net change in each fixture from `TestToolCatalogTiersAndBudget` including inputs, returns and briefs. Keep `tickets.query.fields` as `Array<string>` and document the 24 allowed keys in `ws/doc`. The literal union adds 355 B (`tickets_query_projection.go:10–16`), exceeding the 172 B Tier 1 lead and 206 B worker margin after the planned projections. `@wireOmit` cannot reduce the rendered signature.
  - To preserve any merge order, reserve each batch’s positive net growth against the same base. Count savings only within that batch. For Batches 2/3/4/5/6 respectively, plan for up to 226/153/2,000/499/0 B in each lead fixture and 0/68/1,211/306/0 B in worker Tier 1. The totals (+2,878 B lead, +1,585 B worker) fit all four working caps. Tier 1 lead reaches 13,990 B with just 10 B to spare. Aim below each allocation where possible to accommodate unrelated changes on `develop`. Batch 2 includes `whiteboard.query` status and field literals. Batch 4 offsets 64 B with its own brief trims. Batch 5 covers `review.stamp.verdict` and `tickets.template.type` (about 112 B) through its own trims or shorter selected-key projections. Recheck actual deltas against the integrated fixtures.
  - Rejected: Checking only the wire ceiling or relying on savings from a later batch, either of which can leave an intermediate catalog over budget.
- **(4229) Check the dispatch base:** The lead confirmed that `6a1c864123` landed on `develop` in `749314b991`. Before dispatching Batches 2–6, verify that the actual implementation base contains `6a1c864123` (`git merge-base --is-ancestor 6a1c864123 <base>`). The Child 1 dependency alone cannot establish this prerequisite because the cap change was a separate commit.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Testing host rule:** Run heavy Go test suites in the approved Go verification environment; never run local `go test` on Windows.
- **Generated artifact merge serialization:** Every `.d.ts` batch regenerates three global artifacts (`tools_generated.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`). Disjoint `.d.ts` branches may be authored in parallel, but generated/baseline files must be regenerated cleanly upon sequential integration onto `develop`. Merge per-tool allowlist reductions in `tool_ratchet_test.go` and `tool_schema_size_test.go` and reconcile shared return-shape counts in `doc_return_shape_test.go:141,206` against the integrated tree. Disjoint ownership applies to the 22 `.d.ts` files.
- **Protected invariant pins:** Preserve `ferrule`'s obscure brief/bypass (`doc_tool_test.go`), `ws/do`'s 32 KiB / 32 calls / blobs disclosure (`cap_hints_test.go`), `compact`'s zero-arg/hint schema (`tool_catalog_test.go`), `tsc --noEmit` over generated catalog (`tool_catalog_test.go`), `shouldAutoInjectJSONFormat` parity (`do_tool_test.go`), and all 4 rendered catalog byte budgets under `(4211)` (`standard lead <= 28,000 B`, `full lead <= 32,500 B`, `Tier 1 lead <= 14,000 B`, `worker Tier 1 <= 8,500 B`) until Batch 7 tightens the final post-diet ceilings.

## Prior Decisions

- `261214-feat-exec-locked-reason-and-lock-history-persistence` and `261214-feat-fs-grep-context-lines-arg` added `exec.locked.reason` and `fs.grep.context_lines`. The `f8a8213b7c` wire snapshot includes both. Preserve these arguments.
- `261214-feat-mcp-schema-diet-foundation-and-cap-fixes` (Result `db66e508`) shipped the opt-in engine with zero projections. Its 517 B full-lead margin describes the old budget, superseded by `(4211)`.
- bc6268d7 (2026-12-14, commit): "Enrichment precedence (Decision 66): toolCatalogDetailWith restores entry.DocDescription only when entry.WireDesc != \"\" and the visible description equals entry.WireDesc or namespaceText(entry.WireDesc, ns)" — bearing: constrains
- 69768ac5 (2026-12-10, commit): "T0 additive: reuse the daemon's existing userCommands.Commands merged registry with the same hosted-lead gate; retain existing calls and storage." — bearing: constrains
- 261205-feat-agent-dynamic-capability-grant (2026-12-05, commit): "Leaf C of 261205-feat-agent-dynamic-capability-grant uses the landed runner contract; grant and revoke are tier 2 additions (T0 for existing calls)" — bearing: constrains
- 261203-feat-mcp-ts-sot-codegen-and-ws-doc (2026-12-03, commit): "Derive details and signatures from the visible definition; static metadata contributes only tier, brief and return type. Preserve ferrule's public reserved sentence alone in exact documentation." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 22 files in agents-plugin-tool/internal/mcp/toolsot/*.d.ts, toolgen/, doc_tool.go, tool_catalog.go, code_mode_catalog.go, server_inventory.go, and test/fixture files across 7 child tickets |
| scope.surface | public-interface | tools/list, ws/doc, and tool-catalog MCP surfaces across all 175 tools (Child 1 structural engine already in .done/) |
| scope.new_public_symbol | yes | CatalogReturn, WireDesc, DocDescription, and WireOmit added in Child 1 (.done/); remaining Children 2-7 add no new public symbols |
| scope.new_type_contract | yes | 29 Tier 1 CatalogReturn projections, Go-verified closed-enum literal unions, and @returnShape additions across Children 2-7 |
| scope.test_surface | existing | tool_catalog_test.go, tool_ratchet_test.go, tool_schema_size_test.go, doc_return_shape_test.go, doc_tool_test.go, do_tool_test.go, cap_hints_test.go, and child-specific test files |
| complexity.reuse_points | confirmed | formatDocDetail, docCommonParameter, renderShallowShape, RenderBriefCatalog, ToolCatalogDetailForTool, isAdapterOnlyTool, and isDeprecatedHiddenTool in the post-Child-1 tree |
| complexity.side_effect_risk | moderate | shared generated artifacts (tools_generated.go, tools_golden.json, baseline.json) and separate pre-batch cap change in 6a1c864123 |
| risk.correctness | moderate | handler-verified closed-enum parity under ws/do preflight, @returnShape factoring, and 29 Tier 1 CatalogReturn projections |
| risk.fit | moderate | disjoint 22 .d.ts batch split across Children 2-7 with shared ratchet allowlists and doc_return_shape_test.go pins |
| risk.test | moderate | 1,450 B wire cap, 80/96 B brief caps, tsc --noEmit, and raised working catalog caps under (4211) |
| risk.security_or_contract | moderate | T0 wire/validation compatibility, shouldAutoInjectJSONFormat parity, ferrule obscurity bypass, and role/hosted gating accuracy |

## Completion Criteria

- Done: All 7 child tickets covering the structural foundation and all 22 `toolsot/*.d.ts` files (175 tools) are in `.done/`, final strict CI lints (zero ratchet exceptions: `<= 1,450 B` wire cap across all listed surfaces, `<= 80 B` Tier 0/1 & `<= 96 B` Tier 2 `@brief` caps, zero `Brief`–`Description` duplication, 29/29 Tier 1 `CatalogReturn` coverage under the tightened post-diet ceilings derived from `(4211)`'s `28,000 B` / `32,500 B` / `14,000 B` / `8,500 B` working caps, `tsc --noEmit`, golden/baseline parity) pass in the approved Go verification environment, and measured before/after byte counts and signed deltas are recorded across all four `<tool-catalog>` fixtures, `tools/list`, and `ws/doc`.
- Dropped: Owner cancels the schema diet effort before foundation work lands.
- Deferred: Deeper runtime/wire protocol changes (e.g., removing T0 deprecated aliases in a future minor release, changing `fs.*` default output mode in `ws/do`) belong to a separate T3 minor-bump track.


### Result (8370cf7b2d43) - 2026-12-17

All 7/7 child tickets landed on `origin/develop` and the final catalog/golden locks were verified; Batch 7 was live self-verified. Closed per Owner `(5539)=a`, leaving Minor `B7-F1` deferred.

**Consistent baseline.** All epic-wide "before" numbers use the epic's recorded 2026-12-14 audit baseline (175 tools; wire golden snapshot commit `f8a8213b7c`), with compact unescaped UTF-8 JSON and no separator spaces. The inventory is 176 tools at the final lock (13 direct, 49 core, 114 on demand); the executor was already present at `f8a8213b7c`. Batch 1 recorded `ws/doc` 229,140 B pre-Child-1 while the 2026-12-14 audit recorded 229,127 B (a 13 B measurement drift); this closure and Batch 7 use the epic-recorded 229,127 B baseline consistently.

#### Final `<tool-catalog>` fixtures

| Catalog | Epic baseline | Final | Change | Final cap | Spare |
|---|---:|---:|---:|---:|---:|
| Standard lead | 21,399 | 23,392 | +1,993 | 24,000 | 608 |
| Full lead | 29,483 | 31,310 | +1,827 | 32,000 | 690 |
| Tier 1 lead | 11,112 | 13,444 | +2,332 | 13,800 | 356 |
| Tier 1 worker | 6,709 | 7,887 | +1,178 | 8,100 | 213 |
| Opted-in hosted Tier 1 lead | — | 12,820 | — | 13,800 | 980 |

The Tier 1 lead fixtures remain 556 B and 1,180 B under the Owner's unchanged 14,000 B ceiling. Final caps were tightened from the `(4211)` working caps (28,000/32,500/14,000/8,500 B) to 24,000/32,000/13,800/8,100 B per `(4224)`.

#### Final `tools/list`, `ws/doc`, and index surfaces

| Surface | Epic baseline | Final | Change |
|---|---:|---:|---:|
| Tier 0 `tools/list` (13 direct definitions, compact UTF-8) | 11,311 | 11,454 | +143 |
| Tier 2 index (excluding two leading newlines) | 13,442 | 11,089 | −2,353 |
| Aggregate `ws/doc` (`formatDocDetail`, 176 tools) | 229,127 | 226,584 | −2,543 |
| `tools_golden.json` compact UTF-8 (2026-12-14 audit baseline) | 162,674 | 148,409 | −14,265 |
| `tools_golden.json` compact UTF-8 (`f8a8213b7c` snapshot) | 162,921 | 148,409 | −14,512 |
| `tools_golden.json` indented (`f8a8213b7c` snapshot) | 227,511 | 212,788 | −14,723 |

The raw Tier 2 index measures 11,091 B (11,089 B excluding the two leading newlines).

#### Final structural lock metrics

- **176 tools** (13 direct, 49 core, 114 on demand), with **0 production exceptions** across the brief, duplication, and wire-size ratchet allowlists (**0 ratchet allowlist entries** total; `ws-toolgen -check` clean, `tsc --noEmit` passes).
- **30/30 Tier 1 return projections** (24 automatic + 6 explicit, **0 opaque**).
- **102 detailed return shapes** pinned (65 Go `@returnsGo` + 37 explicit `@returnShape`).
- Exact/prefix `Brief`–`Description` duplication check clean; `<= 1,450 B` wire cap and `<= 80 B` Tier 0/1, `<= 96 B` Tier 2 `@brief` caps satisfied across the tested surfaces.

#### Batch 7 live self-verification (2026-12-17)

- Daemon commit `06738c296e480e6c1a80983b6c332c07e2854dc6`, version `0.55.12-dev`, live `<tool-catalog hash="31bed9813a1f">`.
- Checked visible companion/transcript/whiteboard tools and confirmed role-gated tools remain hidden.

#### Deferred follow-up

- Minor `B7-F1`: `agents-plugin-tool/internal/mcp/toolsot/18_conversations.d.ts:224` — `conv.read` `max_bytes` JSDoc omits the `ws/do` call-budget ceiling override. Explicitly deferred per Owner `(5539)=a`.


## Resolution (2026-12-17)

All 7/7 child tickets landed on origin/develop with final catalog/golden locks verified and Batch 7 live self-verified; Minor B7-F1 deferred per (5539)=a.
