---
title: "컴팩션 원칙 1·2 정비 및 워커 상태 복원 정합 (무손실 prose · 상세 프롬프트 · agenda.list 조회)"
related:
  261212-bug-unify-hosted-compaction-session-rotation: prior session-rotation unification baseline
  261205-feat-compaction-summary-carryover-and-rolling-dialog: prior summary carryover and rolling dialog baseline
  261213-bug-fs-cache-root-deny-by-default-allowlist: CacheRoot allowlist that closed raw agenda.json fallback
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 420f08b9b140b651
sage-review-design-reviewed: 420f08b9b140b651
completed: 2026-12-13
---

# Compaction Lossless Prose, Detailed Continuity Prompts, and Worker State Readback (Track A)

## Background

A codebase audit of lead vs. worker compaction (`develop @ e142708abf`) confirmed that while hosted session rotation was unified (`261212-bug-unify-hosted-compaction-session-rotation`), continuity prose preservation, compaction prompt instructions, and worker state restoration remain fragmented and defective:

1. **Worker state restoration is broken and points to lead-only tools:** `workflow_manual.go` omits non-`implement` agenda entries past an 8 KiB threshold and directs callers to lead-only `workflow_state` (`server_inventory.go:22,65,91,166`) and unavailable `agenda.clear` (`workflow_manual.go:104`; verified at HEAD d9959f2947, prior anchors `:16,39`/`:99` had drifted). Error and fallback recovery paths (`compaction_restore.go:22,55`, `compaction.go:2443`) likewise hardcode `workflow_state` for workers. `workerWorkflowTools` (`wsagent/builtin.go:68`) exposes only `agenda.set` with no full agenda readback, and the CacheRoot guard (`261213-bug-fs-cache-root-deny-by-default-allowlist`) intentionally blocks reading raw `agenda.json`.
2. **Agent/model-authored continuity and state prose is silently truncated across multiple layers (violating Owner Compaction Principle 1):**
   - External pooled summary normalization clips each field, redistributes aggregate budget in field order (starving later fields such as `next_step` / `residual_details`), and re-clips merged overlays (`wsagent/pooled_compaction.go:292,308,348,389`).
   - Werk still cuts every field to 2 KiB, rejects generated replies above 32 KiB, and cuts prior-summary evidence to 16 KiB (`werk/compaction.go:161,164,209,224,278,290,299,303`).
   - Worker `original`/`latest` parent instructions are clipped to 16 KiB at recording, checkpoint rendering, and combined summarizer input (`wsagent/compaction.go:216,226,248`, `wscompact/checkpoint.go:235`, `wsagent/compaction_evidence.go:135`).
   - Summarizer input agenda/todo JSON is sliced as a raw 16 KiB string, risking broken JSON (`mcp/compaction_summary_state.go:44`, `wsagent/compaction_evidence.go:124`, `wsagent/werk_compaction_summary.go:45`).
   - Restored state truncates todo instruction previews to 60 runes (`mcp/session_state.go:36,313,395`), omits agenda entries past 8 KiB (`mcp/workflow_manual.go:213,223`, `agendaSizeNudgeThreshold = 8192` at `:82`), clips ambient note bodies (`wsnote/ambient_bounds.go:9,18,37,78`), cuts companion handoff residual prose to 2 KiB (`wsagent/runner_companion.go:20,54,74`), and drops structured audit summary metadata above 32 KiB (the cliff is `wscompact.MaxSummaryBytes = 32 << 10` at `wscompact/summary.go:18`, enforced in `EncodeCompactionSummaryMeta` at `wscompact/summary.go:213-222`; `wsauditstore/limits.go` holds only the 1 MiB `BodyBytes` ceiling in `DefaultLimits`, not the 32 KiB cliff).
3. **Compaction prompts still impose brevity/byte caps instead of requesting detailed continuity (violating Owner Compaction Principle 2):** `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:26` limits total JSON to 32,768 bytes, `internal/werk/compaction.go:278` enforces 2,048 bytes per field and 32,768 bytes total, `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:126` instructs tracking agenda state "briefly", and Stage 1 / worker steers (`wsagent/compaction.go:1415,1972,2008`) lack explicit detailed-preservation instructions and list unequal field sets.
4. **Minor audited drift in touched files:** `internal/mcp/toolsot/01_core.d.ts:67` contradicts `wscompact/summary.go:533,561` on omitted summary fields; `canNativeCompact()` (`wsagent/compaction.go:491`) has zero callers; worker restore `<direct-children>` is emitted at `workflow_manual.go:261-263`; the claimed second emission at `wsagent/compaction.go:1548` was not found (no `direct-children` string in non-test `internal/wsagent` sources at HEAD), so the duplicate is unverified.

Per the owner's dual-track shipping directive (2026-12-13 20:35 KST), this ticket fast-tracks pure-T0 Principle 1, Principle 2, and `(2820)=a` worker state readback into the immediate shipping cut, while Principle 3 (zero-arg immediate-cut `ws/compact` lever, Stage 1 removal, universal `<= medium` summarizer planner) and the new continuous cross-compaction transcript search MCP tool execute in parallel on Track B for rolling integration after shipping.

## Decisions

- **Owner Compaction Principle 1 (2026-12-13 20:17 KST) & `(2826)=a` — Zero truncation of agent/model-authored continuity & state prose:**
  - Remove all prose cuts on agent/model-authored continuity and state: external pooled summary 7 fields (normalization, sequential redistribution, overlay re-cut, salvage), Werk summary 7 fields (2 KiB/field cut, 32 KiB reply cap, 16 KiB prior-summary cut), worker `original`/`latest` parent instructions (recording, checkpoint render, summarizer input), summarizer input agenda/todo JSON (no raw byte slicing), restored agenda entries, restored todo instruction text, ambient note bodies, companion handoff residual prose, and audit structured summary carryover (settled by `(2826)=a` below: a dedicated meta threshold that fits `MetadataBound`, with a proven-lossless `ev.Out` checkpoint fallback above it).
  - **Explicit boundary (`(2826)=a`):** Preserve bounded excerpts + lossless full-read pointers for **raw tool output, historical dialog tail (16 KiB), ring text (64 KiB), recent-mail excerpts (1 KiB + `mailbox.read(id)`), and reread whole-file inline budgets (40 KiB + path)**. Overflow retry shedding (`wscompact/transcript.go`) sheds ONLY raw tool evidence, never authored continuity/state prose.
  - **Rejected:** `(2826)=b` (unbounded inline dumps of historical dialog/recent mail into restore, risking immediate context overflow on boot) and `(2826)=c` (leaving agenda/todo/note restore truncations intact).
- **Owner Compaction Principle 2 (2026-12-13 20:17 KST) — Remove brevity directives; instruct detailed continuity writing:**
  - Remove all byte-limit / brevity instructions from compaction prompts and state guidance (`compaction-summary.md`, `werk/compaction.go`, `lead-workflow-manual.md`, `wsagent/compaction.go`) and explicitly instruct agents/summarizers to write detailed, thorough continuity prose preserving exact file/symbol anchors, decisions, rationale, constraints, verification status, and remaining work.
- **`(2820)=a` — Worker agenda readback & role-aware restore hints:**
  - Extend `ws/agenda.list` with optional `key?: string` and `full?: boolean` parameters (`internal/mcp/session_state.go`, `internal/mcp/toolsot/01_core.d.ts`): omitting both keeps existing summary behavior unchanged; `key` returns that entry's full JSON value; `full: true` returns full JSON values for all entries.
  - Expose `agenda.list` in `workerWorkflowTools` (`internal/wsagent/builtin.go`).
  - Make restore, size-guidance, error, and fallback recovery hints capability/role-aware (`internal/mcp/workflow_manual.go`, `internal/wsagent/compaction_restore.go`, `internal/wsagent/compaction.go`) so workers are never told to call lead-only `workflow_state` or unavailable `agenda.clear`.
  - Clean up minor audited drift in the same files: deduplicate worker `<direct-children>` emission, correct `01_core.d.ts:67` omitted-field preservation wording, and delete unused `canNativeCompact()`.
  - **Rejected:** `(2820)=b` (adding a separate new `agenda.get` tool when optional `key`/`full` on `agenda.list` is simpler T0) and `(2820)=c` (relaxing `fs_cache_guard.go` to expose raw `agenda.json`).
- **`(2825)=a` + Dual-Track Shipping Split (2026-12-13 20:35 KST):**
  - Fold `(2820)=a` into this fast-track shipping ticket (Track A). Keep Principle 3 (`ws/compact` argument/mechanism overhaul + `<= medium` tier enforcement) and the new continuous cross-compaction transcript search MCP tool strictly out of scope for Track A (handled in parallel on Track B).
- **Compatibility Tier — T0 transparent:**
  - `ws/agenda.list` adds optional backward-compatible arguments (`key`, `full`); omitting them preserves exact existing output.
  - Adding `agenda.list` to `workerWorkflowTools` is additive.
  - Removing Go-side prose truncations, resizing the runtime `Meta["compaction_summary"]` threshold within the existing `wsauditstore.MetadataBound` (64 KiB, unchanged), and updating prompt resources + manifest introduce zero wire-schema, `/mcp` hello, or on-disk store format breaks. Old binaries read/write the same stores without loss.
- **`(2827)` — Werk reply bound decoupled from `MaxSummaryBytes`:** Werk `readCompactProse` (`werk/compaction.go:290`) and the pooled budget derivations (`wsagent/pooled_compaction.go:293,309,348,389-399`) stop referencing `wscompact.MaxSummaryBytes`; the generated reply read is bounded only by the existing `wscompact.MaxLeadSummaryBytes` (1 MiB) memory-DoS ceiling, and `MaxSummaryBytes` remains (renamed/re-documented as needed) solely as the audit structured-meta threshold settled by `(2826)` (about 48 KiB).
  - **Rejected:** leaving the reply read fully unbounded - the Constraints keep the 1 MiB transport/DoS guard class, and 1 MiB is far above any legitimate summary.
- **`(2828)` — Ambient notes: no body slicing, aggregate budgets retained:** Delete the body slice in `boundNoteLine` (`wsnote/ambient_bounds.go:19-35`) and its callers' oversized-first-body path (`:48-50`, `:81-83`); the first-ranked note renders whole even when it alone exceeds the section budget. The `leadNotesBytes` 6144 / `workerNotesBytes` 4096 aggregate budgets stay for the remaining notes, which render either whole or degrade to key-only identities with the existing `note.query` pointer - no authored body is ever cut mid-text.
  - **Rejected:** removing the aggregate budgets - would inject every note body in full on each ambient render; whole-or-pointer degradation already satisfies the zero-cut rule. Uncertainty: if the owner reads key-only degradation as omission, the budget question becomes a separate policy item.
- **`(2829)` — `agenda.list` `key`/`full` contract:** A missing `key` returns a tool error `agenda.list: agenda key "<k>" not found` (mirroring `todo.read`'s `todo key %q not found` at `mcp/session_state.go:196`); passing both `key` and `full: true` is an argument error; `full: true` lists every key in sorted order followed by its complete pretty-printed JSON value, with no output size guard (agenda size is already governed at write time). The `agenda.list` `@brief`/description (`01_core.d.ts` near `:262-266`, which currently points at `workflow_state`) is rewritten to describe `key`/`full` readback.
  - **Rejected:** returning an empty success for a missing key - silently masks typos in post-compaction recovery.
- **`(2826)=a` audit clause (owner, 2026-12-13) — Structured-summary meta threshold sized to `MetadataBound`, lossless `Out` fallback above it:** `Meta["compaction_summary"]` lives in record metadata bounded by `wsauditstore.MetadataBound = 64 KiB` (`wsauditstore/limits.go:16`; `boundMetadata`/`boundMeta` at `wsauditstore/prepare.go:132-186,269-312`), not the 1 MiB `BodyBytes` ceiling. Give it a dedicated threshold of `MetadataBound` minus sibling-key headroom (about 48 KiB) in `EncodeCompactionSummaryMeta` (`wscompact/summary.go:211-222`) so `boundMeta` never drops it or its siblings. Summaries above the threshold (up to 1 MiB) carry over through `wscompact.ParseCheckpointSummary(ev.Out)` (`wsagent/compaction_carryover.go:45-49`); that fallback must round-trip all 7 fields losslessly up to 1 MiB at the parser level, and the parser is fixed if it does not (end-to-end store limit per `(2835)`). `MetadataBound`, `BodyBytes`, and the audit store format stay unchanged (pure T0).
  - **Rejected (audit-clause alternatives, distinct from the Principle 1 `(2826)=b`/`c` above):** raising `MetadataBound` to at least 1 MiB - changes `RecordBound` (`limits.go:94`) and record sizing against old binaries sharing the store, endangering T0; moving the structured summary into a body field - new storage location, more code, likely T1.
- **`(2836)` — Worker agenda size note drops the cleanup instruction:** `agendaSizeNote` (`mcp/workflow_manual.go:99-105`, also appended to `agenda.set` replies at `mcp/session_state.go:716,749,860`) is emitted only for callers whose tool set includes `agenda.clear`; callers without it get no size note, because no valid key-deletion path exists for them (`agenda.set` merge with `null` removes fields, not keys).
  - **Rejected:** a worker wording that suggests `agenda.set` overwrites - it cannot delete stale keys, so the nudge would be misleading.
- **`(2837)` — Whiteboard topic summaries stay a bounded excerpt with pointer:** `renderWhiteboardSummaries` (`mcp/session_state_bounds.go:66-75`) keeps its cut inside restored `<session-state>` and joins the bounded-excerpt list beside dialog tail and recent mail, because whiteboard topics are shared board content (top-level leads only) with a lossless `whiteboard.query` pointer, not per-session continuity state. Uncertainty: if the owner counts topic summaries as Principle 1 state prose, this flips to a zero-cut item.
  - **Rejected:** uncapping whiteboard summaries in Track A - widens scope beyond compaction continuity state.
- **`(2835)=a` (owner, 2026-12-13) — End-to-end carryover guarantee above the meta threshold:** Losslessness is guaranteed at the parser level up to 1 MiB. The end-to-end audit-store carryover limit is the configured `BodyBytes` minus checkpoint overhead. When a rendered checkpoint would exceed the configured `BodyBytes` cap, emit a loud diagnostic and mark carryover unavailable, visible at the next restore, instead of losing the summary silently. Pure T0; no store-format or checkpoint-layout change.
  - **Rejected:** `(2835)=b` rendering the summary block first in the checkpoint - changes the model-facing layout near Track B's rendering; `(2835)=c` accepting silent loss above the cap - contradicts Principle 1.
  - Background: `ev.Out` is the whole rendered checkpoint, not just the summary (`cut.Out = checkpoint` at `wsagent/compaction.go:1565`; `ev.Out = l.Text` at `wsagent/audit_werk.go:55`). It also carries worker-task, children, exec-jobs, up to 40 KiB of inlined rereads and the 16 KiB dialog tail, and with this ticket the uncapped worker `original`/`latest` instructions that precede the summary. `prepareBody`/`capBody` (`wsauditstore/prepare.go:49,103-113`) cap it at `BodyBytes` (1 MiB default; operators can lower it to 4 KiB via `dashboard.audit_body_cap_kib`, `limits.go:113-147`) keeping only head and tail halves, so the closing `</lead-summary>`/`</worker-summary>` tag can land in the dropped middle and `ParseCheckpointSummary` (`wscompact/summary.go:302-335`) then silently loses every field. "Lossless up to 1 MiB through `ev.Out`" is therefore provable only as an in-memory parser test, not through the store, while `MetadataBound`/`BodyBytes` stay unchanged.

## Constraints

- **Track A scope fence:** Do NOT change `ws/compact` tool arguments, Stage 1 control flow, summarizer tier routing (`>= large -> medium`), or add a new transcript-search MCP tool in this ticket — those belong to parallel Track B so Track A lands cleanly in the immediate shipping cut.
- **No accidental safety-ceiling removal on raw logs or 1 MiB transport guard:** Keep the 1 MiB manual `summary` argument hard rejection (`wscompact.MaxLeadSummaryBytes = 1 << 20` at `wscompact/summary.go:22`; `mcp/compaction.go:377,385` is draft caching, not the cap), the audit DB 1 MiB body safety ceiling (`wsauditstore/limits.go`), and bounded excerpts/pointers for raw tool output, historical dialog tail, ring text, recent mail, and reread files.
- **Manifest & MCP doc generation gates:** Because this ticket edits `agents-plugin-wsflow/rsrc/*` and `agents-plugin-tool/internal/mcp/toolsot/*`, run `go generate ./internal/mcp`, verify `TestDocReturnShapePreservesExistingSurfaces` (updating its baseline only as required for the optional `agenda.list` params), and run `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` + verify `generate-package-assets.py` exits 0 so `worktree.acquire(profile: "full")` stays green.
- **Do not touch `internal/execjob/*` or `internal/mcp/server_exec_hosted.go`** (hot areas owned by concurrent tracks).
- **Track B merge surface:** Track B removes Stage 1 and reworks `wsagent/compaction.go`; keep Track A's edits in `stage1CompactionPrompt` (`wsagent/compaction.go:1415`) and the worker steers text-only and minimal so the expected conflict in the same functions stays trivial to resolve.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 1c0078ac22 (2026-12-13, commit "fix(mcp): cap hosted restore agenda at 8 KiB"): "Assigned restore-only agenda budget: preserve implement in full, retain alphabetical greedy selection, and leave workflow_state uncapped and pretty as the recovery path." — bearing: intentionally reversed by owner-confirmed Principle 1 (2026-12-13 20:17 KST, which names "restored agenda entries"); `workflow_state` stays the lead recovery path, workers gain `agenda.list` `key`/`full` per `(2820)=a`
- 0672047ad4 (2026-12-13, commit): "Deliver full held mail rather than consuming bounded evidence previews; durable admission journals consumption and non-durable sends consume only on acceptance." — bearing: supports
- 261212-bug-unify-hosted-compaction-session-rotation (done): named baseline in frontmatter; not queried in detail — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | pooled_compaction.go, werk/compaction.go, mcp/workflow_manual.go, mcp/session_state.go, wsagent/builtin.go, compaction-summary.md and more under agents-plugin-tool/internal and agents-plugin-wsflow/rsrc |
| scope.surface | cross-module | ws/agenda.list optional args key and full (toolsot/01_core.d.ts); workerWorkflowTools at wsagent/builtin.go#L68-L70 |
| scope.new_public_symbol | no | optional params on existing agenda.list; no new tool (agenda.get rejected) |
| scope.new_type_contract | yes | agenda.list gains key and full params in toolsot/01_core.d.ts (agenda.list doc near #L267) |
| scope.test_surface | existing | mcp/session_state_test.go, mcp/todo_agenda_tools_test.go, mcp/doc_return_shape_test.go, werk/compaction_test.go, wsagent/compaction_*_test.go; new tests likely also needed |
| complexity.reuse_points | confirmed | agenda.list handler mcp/session_state.go#L1056-L1081, wscompact.BoundedText, MaxSummaryBytes, MaxLeadSummaryBytes |
| complexity.side_effect_risk | high | removing cuts feeds larger prose into restore bundles, summarizer input and audit meta; 1c0078ac22 added the 8 KiB restore cap deliberately |
| risk.correctness | high | about 15 truncation sites across 6 packages; MaxSummaryBytes shared by werk reply cap and audit meta cliff (wscompact/summary.go#L18, #L222) |
| risk.fit | moderate | worker vs lead hints must be role-aware; Track B overlaps in wsagent/compaction.go |
| risk.test | high | wsagent and mcp full race suites have known flaky or hanging tests (0672047ad4, 082e15b2fa rationale) |
| risk.security_or_contract | moderate | T0 per Decisions; keep CacheRoot guard, 1 MiB lead summary guard and bounded raw evidence |

## Phases

### Phase 1: Lossless prose pipeline, detailed compaction prompts, and worker agenda readback parity

Eliminate every verified Principle 1 & Principle 2 violation and close the worker agenda readback / restore-hint gap in one cohesive pure-T0 pass.

Suggested commit order (one phase, reviewable slices): (1) `agenda.list` `key`/`full` + toolsot/doc regen + worker exposure and capability-aware hints; (2) Go-side truncation removals per package (`wsagent`/`werk`/`wscompact` summary pipeline, then `mcp` restore, `wsnote`, companion); (3) audit meta threshold, parser hardening and `StoredTrunc.Out` carryover detection; (4) prompt/resource rewrites + manifest regeneration.

#### Goals

1. **Worker `agenda.list` readback & capability-aware restore (`(2820)=a`):**
   - Extend `ws/agenda.list` (`agents-plugin-tool/internal/mcp/session_state.go`) with optional `key?: string` and `full?: boolean` arguments:
     - Omitting both preserves the existing compact summary listing.
     - `key` returns the full unclipped JSON value for that single key; a missing key is a tool error (`(2829)`).
     - `full: true` returns full unclipped pretty-printed JSON values for all agenda keys in sorted order, with no output size guard; `key` plus `full: true` is an argument error (`(2829)`).
     - Rewrite the `agenda.list` `@brief`/description so it describes `key`/`full` readback instead of pointing at `workflow_state`.
   - Update `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts` (and regenerate MCP tool docs via `go generate ./internal/mcp`), and fix the contradictory `ws/compact` omitted-field description at `01_core.d.ts:67` to accurately match `wscompact/summary.go:533,561`.
   - Expose `agenda.list` in `workerWorkflowTools` (`agents-plugin-tool/internal/wsagent/builtin.go`). `workerWorkflowTools` also drives permission inference (`wsagent/permission.go:199`: any listed tool marks a profile mutable), so exempt the read-only `agenda.list` from that inference (or adjust it) so a profile listing only read tools does not infer `workdir-write`.
   - Make restore, error, and fallback recovery hints role/capability-aware in `internal/mcp/workflow_manual.go`, `internal/wsagent/compaction_restore.go`, and `internal/wsagent/compaction.go`: workers must never be instructed to call lead-only `workflow_state` or unavailable `agenda.clear` (guide workers to `agenda.list`, `todo.list`/`todo.read`, `note.query` as applicable). Build worker hints from the session's actual allowed tool set (`c.workerAllowedTools`, already passed to `WorkerRestoreBundle` at `wsagent/compaction_restore.go:49`), not from role alone, because read-only children (`ChildSafeWSTools`) may lack `agenda.list`. Apply `(2836)` to `agendaSizeNote` on restore and `agenda.set` replies.
   - Deduplicate worker `<direct-children>` emission between dynamic restore (`workflow_manual.go:261`) and any second emission (the `compaction.go:1548` anchor was not found at HEAD; design review identified the likely overlap as the checkpoint's own `<children>` section at `wscompact/checkpoint.go:280`; confirm before deduplicating, and if no true duplicate exists, record that in the Result and skip), and remove dead `canNativeCompact()` (`compaction.go:491`).
2. **Principle 1 — Remove all cuts on agent/model-authored continuity & state prose (`(2826)=a`):**
   - **External pooled summaries (`internal/wsagent/pooled_compaction.go`):** Remove per-field byte cuts, sequential field-order budget redistribution that starves trailing fields, final overlay re-cuts, and salvage truncation on the 7 continuity prose fields.
   - **Werk compaction (`internal/werk/compaction.go`):** Remove the 2 KiB/field consumer cut on pooled/direct/merged summaries, remove the 32 KiB generated reply rejection cap (keeping only the 1 MiB `MaxLeadSummaryBytes` read guard and dropping every `MaxSummaryBytes` reference here and in `pooled_compaction.go`, per `(2827)`), and remove the 16 KiB prior-summary evidence cut.
   - **Worker parent instructions (`internal/wsagent/compaction.go`, `internal/wscompact/checkpoint.go`, `internal/wsagent/compaction_evidence.go`):** Remove the 16 KiB cuts on `original` and `latest` parent task instructions at recording, checkpoint render, and summarizer evidence assembly.
   - **Summarizer state JSON (`internal/mcp/compaction_summary_state.go`, `internal/wsagent/compaction_evidence.go`, `internal/wsagent/werk_compaction_summary.go`):** Remove the 16 KiB raw-string truncation of serialized agenda/todo JSON so intact, valid JSON state is always passed to the summarizer.
   - **Restore-time authored state & carryover (`internal/mcp/workflow_manual.go`, `internal/mcp/session_state.go`, `internal/wsnote/ambient_bounds.go`, `internal/wsagent/runner_companion.go`, `internal/wscompact/summary.go`, `internal/wsagent/compaction_carryover.go`; `internal/wsauditstore` limits stay unchanged):**
     - Stop omitting agenda entries past 8 KiB in `<session-state>` restore; render full stored agenda values without cutting them.
     - Stop truncating todo item instruction previews to 60 runes in restored todo output only. `renderTodos`/`todoInstructionPreview` (`mcp/session_state.go:36,313,395`) is shared with `todo.list` summary mode (`:1348`), the mode-entry reply (`:1126`), and the `git.commit` TODO reminder (`server_dispatch_git_worktree.go:599`); those keep the 60-rune preview.
     - Stop truncating individual ambient note bodies per `(2828)`: delete the `boundNoteLine` body slice, render the first-ranked note whole, and keep the lead 6144 / worker 4096 aggregate budgets with whole-or-key-only (`note.query` pointer) degradation for the remaining notes.
     - Remove the 2 KiB cut on companion handoff `residual` prose in `runner_companion.go`.
     - Per `(2826)=a` audit clause: resize the structured compaction-summary meta threshold (`wscompact.MaxSummaryBytes`, `wscompact/summary.go:18,222`) to `MetadataBound` minus sibling headroom (about 48 KiB), leaving `wsauditstore` limits unchanged, and make `ParseCheckpointSummary(ev.Out)` round-trip all 7 fields losslessly for summaries between the threshold and 1 MiB (fix the parser if it does not). Harden the parser against detailed prose that quotes opening framing tags (`<children>`, `<exec-jobs>`, `<rereads>`, `<dialog>`) or repeats a `### <field heading>` line (`wscompact/summary.go:302-380`); only closing tags are escaped today by `EscapeFramingCloseTags`. Store-path behavior above the body cap follows `(2835)`: detect it on the read side, where `loadPriorCompactionSummary` (`wsagent/compaction_carryover.go:39-49`) checks `ev.StoredTrunc.Out` (set by the store when it keeps only head and tail; `wsaudit/envelope.go:221`, `wsauditstore/prepare.go:55-57`, already consumed at `wsagent/compaction_evidence.go:52`) before falling back to `ParseCheckpointSummary(ev.Out)`, and on truncation emits the diagnostic (a warning-level daemon log line naming the session and audit event, plus a one-line `carryover unavailable: prior checkpoint exceeded the audit body cap` note in the next restore's carried-summary slot) and marks carryover unavailable instead of parsing a partial summary. The checkpoint renderers do not see the configured `BodyBytes`, so a write-time warning is optional on top of this signal.
   - Preserve bounded excerpts + lossless full-read pointers for raw tool output, historical dialog tail, ring text, recent mail, reread files, and whiteboard topic summaries (`(2837)`), and ensure overflow shedding only sheds raw tool output.
3. **Principle 2 — Remove brevity directives and instruct detailed continuity prose:**
   - Update `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`: remove the `<= 32,768 bytes` JSON limit and explicitly instruct thorough, detailed preservation of exact file/symbol anchors, settled decisions, rationale, constraints, verification status, open items, and next steps.
   - Update `agents-plugin-tool/internal/werk/compaction.go` embedded prompt: remove `<= 2,048 bytes`/field and `<= 32,768 bytes` limits and align with the canonical detailed continuity prompt (sharing or mirroring the same detailed guidance).
   - Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:126`: remove "briefly" from agenda guidance while keeping clear usage boundaries between agenda and durable notes.
   - Update compaction prompts/steers in `agents-plugin-tool/internal/wsagent/compaction.go:1415,1972,2008` to explicitly instruct detailed continuity writing and align worker recommended fields with lead's 7 fields.
   - Regenerate shipped resource manifest (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`) and verify clean generation.

#### Verification

- Regenerate MCP tool docs (`go generate ./internal/mcp`) and verify `TestDocReturnShapePreservesExistingSurfaces` passes.
- Regenerate and verify shipped resource manifest: `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` followed by `python3 agents-plugin-tool/scripts/generate-package-assets.py` (exit 0) and `go test -count=1 ./internal/wsrsrc/... ./internal/wsdoc/...`.
- Unit & race tests (`go test -race -count=1`, run from `agents-plugin-tool/`) across `./internal/wsagent/... ./internal/wscompact/... ./internal/werk/... ./internal/wsnote/... ./internal/wsauditstore/... ./internal/mcp/...` (splitting heavy packages per `policy.exec-locked-discipline` when using `ws/exec.locked`; pass `-timeout 40m` for `./internal/mcp/...`) verifying:
  - Long (> 2 KiB, > 16 KiB, > 32 KiB) authored prose survives untouched across external pooled summary normalization/overlay, Werk summary consumer & prior-summary carryover, worker original/latest instructions (record + checkpoint + summarizer evidence), summarizer agenda/todo JSON (parses as valid intact JSON), restored agenda/todo/notes/companion residual (first-ranked ambient note larger than the section budget renders whole), and audit carryover: a summary under the meta threshold carries over via `Meta["compaction_summary"]` without `boundMeta` dropping it or sibling keys, and summaries above it (for example 64 KiB and near 1 MiB) round-trip all 7 fields through `ParseCheckpointSummary` identical to the scrubbed/escaped rendered prose, including adversarial prose that quotes opening framing tags and repeats field headings; per `(2835)=a`, a checkpoint whose rendered size exceeds the configured `BodyBytes` (test with a lowered cap) emits the diagnostic and the next restore shows carryover as unavailable rather than an empty or partial summary.
  - Todo previews: restored `<session-state>` todo output shows full instructions, while `todo.list` summary mode, the mode-entry reply, and the `git.commit` TODO reminder keep the 60-rune preview.
  - Permission inference: adding `agenda.list` to `workerWorkflowTools` does not make a read-only profile infer `workdir-write`; worker hints omit `agenda.list` when the session's allowed tool set lacks it; `agenda.set` replies and restore omit the agenda size note for callers without `agenda.clear`.
  - Regenerated `ws/compact` doc text (`01_core.d.ts:67`) states that omitted fields keep previously carried fields, matching `wscompact/summary.go:533,561`.
  - Werk accepts a generated reply above 32 KiB and still rejects one above the 1 MiB `MaxLeadSummaryBytes` guard.
  - Bounded raw tool evidence / dialog tail / recent mail / reread behavior remains intact; overflow ladder sheds only raw tool evidence.
  - Compaction prompts (`compaction-summary.md`, Werk prompt, `lead-workflow-manual.md`, `wsagent/compaction.go` steers) contain no `2,048` / `32,768` / "briefly" brevity directives and include explicit detailed-preservation instructions.
  - `ws/agenda.list` supports default summary (byte-identical to current output), `key`, and `full: true`; a missing `key` and `key` + `full: true` both return errors; `workerWorkflowTools` includes `agenda.list`; worker restore, error, and fallback hints never mention `workflow_state` or unavailable `agenda.clear`; worker `<direct-children>` is emitted once.
  - `go vet ./...` passes cleanly.

### Result (c4269691e4) - 2026-12-13

Landed in `269344d7a5..c4269691e4`, all pure T0: no store format, `MetadataBound`, `BodyBytes`, or checkpoint layout change.

- **`(2820)=a` / `(2829)` / `(2836)`** (b97804df85, d7d2ad33d8):
  - `agenda.list` gains `key` and `full`. Omitting both gives byte-identical summary output. `key` returns the complete value, pretty-printed with `json.Indent` so numbers keep precision; a missing key errors with `agenda key "<k>" not found`. `full: true` returns every key sorted with no size guard. Passing `key` with `full` is an argument error. The `@brief` is rewritten, and the `compact` summary doc now says an omitted or null field keeps its carried value and `""` clears it.
  - `agenda.list` is in `workerWorkflowTools` and exempt from `legacyWorkerPermission` mutability inference.
  - Worker restore-error and compaction-fallback hints are built from `c.workerAllowedTools` by `workerStateRecoveryHint` (`wsagent/compaction_restore.go`). They name `agenda.list`, `todo.list`/`todo.read`, and `note.query` only when granted, and never name `workflow_state` or `agenda.clear`. The first-turn state-error path is lead-only because only `startLead` queues that marker, so it keeps `workflow_state`.
  - `agendaSizeNote` is gated by `Server.agendaClearCallable(key)` on restore, `workflow_state`/`workflow_manual`, lead start, `agenda.set`, and `compact` `agenda_updates`.
  - Dead `canNativeCompact` and `hasPendingAccountSlot` are deleted.
  - Worker `<direct-children>` dedup was skipped: there is no true duplicate. The restore `<direct-children>` is live `AgentList` state (`mcp/workflow_manual.go`, `renderRestoreChildren`). The checkpoint `<children>` is a cut-time snapshot that includes finished children (`wscompact/checkpoint.go:279-284`, `wsagent/compaction_snapshot.go:18-56`).
- **Restore-time state** (631640e922):
  - Every agenda value renders in full, and the 8 KiB omission and its `workflow_state` note are gone.
  - Restored todo instructions render in full via `renderTodosWith`, which also covers `workflow_state`, `workflow_manual`, and lead start because they share the lead's recovery render. `todo.list` summary and the `git.commit` reminder keep the 60-rune preview. The mode-entry `handleEnter` has zero callers and was left untouched.
- **Principle 1 pipeline** (a617fa79da):
  - Pooled normalization no longer cuts fields, redistributes budgets, re-cuts overlays, or salvage-cuts. A reply over 1 MiB is rejected with reason `oversized`, and the reread cap reports `reread_capped`.
  - Werk drops its 2 KiB per-field cut and 16 KiB prior-summary cut, and bounds replies only by `MaxLeadSummaryBytes`.
  - Worker `original`/`latest` instructions are kept whole at record, checkpoint, and summarizer evidence; `WorkerTaskBytes` is deleted.
  - Summarizer agenda/todo JSON is passed intact.
  - The overflow ladder already shed only tool-record bodies (`wscompact/transcript.go:91-129`), and `TestOverflowLadderShedsOnlyRawToolEvidence` pins this.
  - Werk checkpoint lines near 1 MiB reload intact (`TestCheckpointNearOneMiBReloadsIntact`). `werk/store.go` `readSegment` uses `os.ReadFile` with no line cap; the host stdout scanner and holder output reassembly allow 64 MiB per line, and the holder ring is at least 4 MiB.
- **`(2828)` and companion** (9b1cfb1cf4):
  - `boundNoteLine` is deleted, and the first-ranked note renders whole outside the budget. The remaining notes render whole or degrade to key-only (lead) or `+N more` (worker), with the `note.query` pointer.
  - The companion handoff residual is no longer cut.
- **`(2826)=a` audit clause / `(2827)`** (38a612165b):
  - `MaxSummaryBytes` is renamed `MaxSummaryMetaBytes` = 48 KiB, leaving 16 KiB headroom for sibling meta keys. It is measured on the store's own `json.Marshal` encoding, and `wsauditstore/compaction_summary_meta_test.go` proves `boundMeta` keeps the summary and its siblings.
  - `ParseCheckpointSummary` anchors on the structural `</session>` and `</task>`, ends at the first unescaped summary close tag, and keeps a legacy fallback.
  - Body lines that collide with a known heading get one leading backslash at render time.
  - Round-trips at 64 KiB and near 1 MiB, including adversarial opening tags and repeated headings, pass.
- **`(2835)=a`** (d3db50a807):
  - `loadPriorCompactionSummary` checks `ev.StoredTrunc.Out` before parsing `ev.Out`. On truncation it logs `agent <id>: warning: compaction carryover unavailable: checkpoint audit event <ev.ID> …` and returns a one-shot `carryover unavailable: prior checkpoint exceeded the audit body cap` note.
  - The note is placed as the first line of `residual_details` and stripped by every loader, so it never becomes sticky prose.
- **Principle 2** (c4269691e4):
  - The `32,768`, `2,048`, and "briefly" directives are removed from `compaction-summary.md`, Werk `proseInstructions`, and `lead-workflow-manual.md`.
  - All three, plus Stage 1, now carry an explicit detailed-continuity instruction.
  - The worker steers recommend all 7 fields plus `reread`. The shared wording lives in the new `wsagent/compaction_prompts.go`, so the `compaction.go` edits are one-liners.
  - The manifest and harness-wording goldens are regenerated.

Verification on `c4269691e4`:
- Passed:
  - `go generate ./internal/mcp` (no diff)
  - `TestDocReturnShapePreservesExistingSurfaces`
  - `generate-package-assets.py --check` and the plain run (exit 0)
  - `go test ./internal/wsrsrc/... ./internal/wsdoc/...`
  - `go vet ./...` (exit 0, 0 warnings)
  - gofmt on changed files
  - `go test -race` on wscompact, werk, wsnote, wsauditstore, and wsaudit
  - The leaves' focused selectors
- `go test -race ./internal/wsagent/...` FAILED on two tests unrelated to this diff:
  - `TestCommonCodeHasNoHarnessNameBranch` fails deterministically because of the `wsclaudeimport` import in `mcp/fs_cache_guard.go`, from develop commit 1c5f026982 before this branch's base.
  - `TestAgyLeadSteerHeldWhilePermissionPending` hit a git-repository environment error and passes alone.
- `go test -race -timeout 40m ./internal/mcp/...` FAILED only on `TestImplMergeTolerantWorktree`, alongside a ThreadSanitizer CHECK crash whose exit code 66 is TSan's own. The test passes alone with and without `-race`.

Lite review (code-review-lite and code-review-performance:medium) found no Critical or Important issues. Accepted Minor findings:
- A spurious "carryover unavailable" note when a checkpoint without prose exceeds a lowered body cap.
- The summarizer's fixed prefix (task, state, prior summary) is deliberately never shed by the overflow ladder.
- Uncapped records persist via wsmeta JSON diff patches (`wsagent/runner_meta.go:92-127`), so an unchanged large instruction is not rewritten.
- Note values have no write-side size cap.
- The `MaxSummaryMetaBytes` comment slightly overstates the guarantee under pathological redaction counts.


## Resolution (2026-12-13)

Track A landed in 269344d7a5..c4269691e4: lossless authored continuity prose, detailed compaction prompts, worker agenda.list readback with capability-aware hints.
