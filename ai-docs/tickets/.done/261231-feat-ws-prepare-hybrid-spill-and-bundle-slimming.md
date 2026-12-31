---
title: ws/prepare 하이브리드 파일 스필(4 KiB)·번들 슬림화·whiteboard.execute 스키마 정리
parent: 261226-epic-ws-prepare-intent-tool-selector
blocked-by: 261227-feat-ws-prepare-progressive-unlock-and-proactive-core
related:
  261227-feat-ws-prepare-progressive-unlock-and-proactive-core: builds on progressive unlock, prepare ledger, and verbatim part delivery
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b81d70d318ca450e
sage-review-completeness-reviewed: b81d70d318ca450e
promoted: 2026-12-31
completed: 2027-01-01
---

# ws/prepare Hybrid 4 KiB File Spill, Bundle Slimming, and whiteboard.execute Schema Cleanup

## Background

Dogfooding `ws/prepare` in `enforce` mode (`ws-prepare-dogfood-feedback-261230`, panels `p841`–`p842`, `p847`, `p875`) exposed compounding latency, token waste, and contract friction after compaction:

1. **Multi-call serial drain churn:** `prepare_types.go:15-21` caps JSON-encoded `PrepareResponse` bodies at `8,192` bytes and `prepare_parts.go:190-209` pre-splits rules at `5,120` bytes (`PreparePartChunkByteCap`). Simple post-compaction worktree/agenda/whiteboard tasks required up to **5 serial `ws/prepare` calls** before `ws/do`, with each selector-enabled call re-invoking the selector LLM (no-pool calls use deterministic fallback; `prepare_handler.go:179-200`) and risking silent note/rationale drops or clipped-rule ledger commits (`prepare_injector.go:56-73, 297-373`).
2. **Over-bundled read/write catalogs and blind selector prompts:** Mixed bundles in `prepare_catalog.go:12-176` (`file-access`, `command-execution`, `git-and-worktree`, `session-continuity`) and `hint-notes` (`:233`) bundle write/mutation/compaction tools alongside read/inspection tools, while `buildPrepareSelectorPrompt` (`prepare_runner.go:356-371`) hides bundle `RuleIDs` and `UnlockTools` membership from the selector.
3. **Oversized `whiteboard-execute.md` and loose `whiteboard.execute.intents` schema:** `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` is `6,926` raw bytes (`7,149` B as a Go HTML-escaped JSON string), saturating the response budget on its own. Meanwhile `toolsot/08_board_tracker.d.ts:153-154` advertises `intents: object` (`Record<string, unknown>` in `tool_catalog_test.go:471`), even though `whiteboard_execute.go:243-270` already enforces string-only intent values at runtime.

After scrapping an over-engineered spill/cursor-paging/drain draft (`p844`–`p845` -> reset in `p847`) and auditing cross-harness mid-turn ambient/system-prompt append (`p875` — confirmed non-portable across harnesses and standalone MCP), the Owner settled `(10856)=a` (2026-12-31 20:49 KST): adopt a clean hybrid `<=4 KiB` inline / `>4 KiB` scratch-file spill design preserving the Top-level Lead T0 two-tool surface, alongside bundle separation, selector-membership exposure, `whiteboard-execute` slimming, and the `intents` schema fix.

## Decisions

### Confirmed Decisions

- **Hybrid `<=4 KiB` inline / `>4 KiB` full scratch-file spill (`(10856)=a`):** Keep responses `<=4,096` encoded bytes inline so small, deduped, and repeated calls finish in 1 turn with zero disk or read overhead. When a response exceeds `4,096` bytes, lift the `8,192` B reply cap and `5,120` B single-rule chunk split so the full prepared payload (all selected rules, schemas, notes, and rationale) is written once to a session scratchpad file and `ws/prepare` returns a compact inline manifest (status, unlocks, guidance, file path, size/sections, read instructions) — eliminating multi-call LLM-reclassification drain loops.
- **Preserve Top-level Lead T0 two-tool surface (`(10856)=a`):** Do not expose direct `ws/fs.read` in Top-level Lead `tools/list` (`prepare_listing.go:32-80`, `prepare_eligibility.go:58-62`). Allow Top-level Leads to read own-session `scratch/<id>/prepare/**` artifacts through `ws/do` (`ws.fs_read`) via a narrow path-scoped `enforce` read exemption; workers continue reading via direct `ws/fs.read` or `ws/do` (already permitted for `scratch/<valid-id>/**` under `fs_cache_guard.go:265-282` and `fs_read_confinement.go:301`, and exempt from Lead delegation nudge at `lead_delegation_gate.go:227`).
- **Atomic spill persistence before delivery-ledger commit (`(10856)=a`):** Persist and atomically rename the spill file before committing delivered rule/schema/note hashes and unlocks in `prepare_ledger` (`prepare_ledger.go:37-113`, `prepare_injector.go:56-73`). A file write failure must abort delivery commitment so unread content is never marked delivered.
- **Capability-gate `ws/prepare` on underlying `fs.read` eligibility (`(10856)=a`):** Gate `ws/prepare` exposure using underlying `fs.read` capability (including hosted `ws/do` inner read eligibility at `server_exec_cutover.go:152-155`), never current direct `tools/list` visibility or `enforce` unlock state (so Top-level Leads with locked `fs.read` remain eligible while specialized agents lacking `fs.read` stay excluded).
- **Concurrent `p841` bundle slimming and `whiteboard.execute.intents` schema fix (`(10856)=a`):** Split mixed read/write bundles, expose bundle `RuleIDs` and `UnlockTools` membership in the selector prompt, slim/split `whiteboard-execute.md` while keeping full guidance reachable, and tighten `whiteboard.execute.intents` to `Record<string, string>` to match existing runtime enforcement (`whiteboard_execute.go:243-270`).
- **Standalone / non-hosted / no-scratch gating (`(10858)=a`):** Gate `ws/prepare` unavailable (`effectivePrepareMode` → `off`, omitted from `tools/list`, clear diagnostic refusal on direct invocation) whenever underlying `fs.read` capability OR daemon scratch binding is absent (standalone/unhosted MCP, Rig Studio, web-research-only, or custom profiles excluding `fs.read`). This establishes a single clean hosted invariant with zero legacy 8 KiB chunk/drain fallback maintenance.
- **Compatibility tier T0 transparent (`(10859)=ok`):** Strictly **T0 transparent** against release baseline `v0.57.1` (`60208b08d968`). Both `ws/prepare` (including all existing `PrepareResponse` fields and optional `step` input) and `whiteboard.execute.intents` already existed in `v0.57.1`. Tightening `whiteboard.execute.intents` to `Record<string, string>` documents existing runtime validation (`whiteboard_execute.go:243-270`); `PrepareResponse` preserves all existing fields and optional `step` while adding optional manifest fields (`payload_path`, `payload_bytes`, `payload_lines`, `payload_sections`) and leaving the persisted prepare-ledger on-disk schema unchanged.
- **Readable multiline Markdown spill format, shared atomic scratch writer, and post-`E` `enforce` exemption (`(10860)=ok`):**
  - Write spilled payloads as readable multiline Markdown with ordered `##` sections (`# Prepared Context`, `## Rules`, `## Schemas`, `## Notes`, `## Rationale`) for readable section/line paging. Direct `ws/fs.read` text mode still cuts lines at 512 bytes (`server_fs.go:32-37, 410-424`), so lossless direct reads must use `format: "json"` and follow `next_offset` / `next_byte_offset` exactly; `ws/do` inner reads lift text-line cuts but remain subject to their call budget (`server_fs.go:342-364, 430-450, 503-511`). Preserve verbatim payload bytes rather than reflowing long lines.
  - Factor the atomic `0700`/`0600` temp+rename boundary-checked writer out of `do_spill.go:46-82` into a shared daemon-owned scratch writer serving `do-out/` and `scratch/<root-reply-id>/prepare/` without duplicating boundary/occupancy checks.
  - Insert the narrow own-session `scratch/<root-reply-id>/prepare/**` `fs.read` unlock exemption in `prepare_gate.go:89-124` after `E` admission and before `B/U` so Top-level Lead two-tool projection and filesystem confinement remain intact.
- **Single 2-phase `feat` ticket structure (`(10861)=ok`):** Deliver as one 2-phase `feat` ticket `261231-feat-ws-prepare-hybrid-spill-and-bundle-slimming` (`parent: 261226-epic-ws-prepare-intent-tool-selector`): Phase 1 lands bundle separation, selector membership exposure, `whiteboard-execute` rule split/slimming, and `whiteboard.execute.intents` `Record<string, string>`; Phase 2 builds directly on Phase 1 for the hybrid `<=4 KiB` / scratch-file spill, uncapped single-shot dump, narrow `prepare/` `enforce` read exemption, capability gating, and prose/fixture updates.

- **(10863) [auto-confirmed technical] Lossless-read clarification:** Use the existing exact JSON read/continuation contract for direct reads of long verbatim lines; readable Markdown remains the approved storage format. Rejected: assuming multiline headings remove the direct 512-byte line cut (`server_fs.go:32-37, 342-364, 430-450, 503-511`).
- **(10864) [auto-confirmed announced] Explicit landed prerequisite:** The declared progressive-unlock foundation is a hard prerequisite, now recorded in `blocked-by:`; `261227-feat-ws-prepare-progressive-unlock-and-proactive-core` is `.done/` with both phase Results. Evidence: `ticket-conventions`, Epic Tickets; predecessor `### Result (0275272ff2)` and `### Result (104ca00eb3)`.
- **(10865) [auto-confirmed announced] Superseded delivery limits:** Owner decisions `(10856)=a`, `(10858)=a`, `(10860)=ok` supersede `261226-epic-ws-prepare-intent-tool-selector` Cross-Child Decisions 13 and the bounded-response literal sketch, plus `28a79017c742cc24063a289eb25fe1364cc7c2b1` and `3c038e1ae297fe5358fd8de16c88c475571dee57` where they prescribe 8,192 B clipping, 5,120 B artificial rule chunks, or dropping selected memory for reply space. Reason: one full hybrid spill replaces budget drain/drop behavior. `(10858)=a` also supersedes that epic's explicit standalone no-pool preparation fallback when scratch/read capability is absent; eligible hosted no-selector fallback remains in scope. This ticket does not change the parent's default-on approval gate.
- **(10866) [auto-confirmed technical] Verification-anchor corrections:** Run Go commands from `agents-plugin-tool/`, use the actual worker parity/trigger test names, and refresh only return-shape baseline entries changed by input signatures/prose. Rejected: assuming additive response fields alone change the baseline's JSON/text hashes, which exclude `returns` (`doc_return_shape_test.go:75-88, 99-130`).

- **(10867) [auto-confirmed technical] Scratch-gate render ordering:** Install verified scratch capability before effective-mode evaluation in hosted render/launch/restore/native-auto paths, and use the same capability admission for discovery/catalog/`ws/do`. This is required wiring for `(10858)=a`, including callback fixtures and `cmd/ws-mcp` verification; no new availability policy is introduced. Rejected: deriving an `off` decision from a temporary render server before its trusted exposure is installed (`hosted_render.go:129, 162-173`; `cmd/ws-mcp/dashboard_runner.go:185, 215, 247, 250`).
- **(10868) [auto-confirmed technical] T0 empty arrays and delivery history:** On spill, omit bulk payload content by returning `rules_verbatim: []`, `schemas_verbatim: []`, and `notes: []` as existing required arrays; only optional `rationale` may be absent. Preserve generated return-field requiredness and the inline behavior under `(10859)=ok`. Record actually persisted/delivered rule IDs in selector history independently of these empty transport arrays (`prepare_types.go:201-215`; `prepare_handler.go:222-246`). Rejected: adding `omitempty` to required arrays or deriving spilled delivery history from the empty inline payload.
- **(10869) [auto-confirmed technical] Split-part attachment and sidecar coverage:** Give the approved whiteboard rule split distinct post-pipeline part markers at the actual `playbook_render.go:529-535` attachment and include the filtered split rule IDs and eligible sidecar tools in the whiteboard bundle. Preserve full/off-mode concatenated guidance and update raw-file assertions to validate the rendered or explicitly split resources. This implements the already confirmed reachability/bundle contract. Rejected: a file-only split still attached under one monolithic part (`prepare_catalog.go:129-133`; `whiteboard_sidecar_prompt_test.go:522, 565`).
- **(10870) [auto-confirmed technical] Actionable read and capability diagnostics:** Spill guidance includes the exact `ws.fs_read` argument shape and a literal absolute `payload_path` for Top-level Lead preflight; a non-verifiable dynamic path gets a literal-path/read-preparation instruction. Missing read/scratch capability gets a diagnostic naming that missing prerequisite, distinct from configured-off instructions. Rejected: a generic locked/config.tune loop (`do_tool.go:468-489`; `prepare_handler.go:94`).

### Rejected Alternatives

- **Prior `p844`/`p845` chain (spill + direct `ws/fs.read` unlock + `ws/do` cursor paging + epoch/CAS + `step="drain"` fallback):** Rejected by Owner (`p847`) as over-engineered and breaking the Top-level Lead static two-tool surface.
- **Always-file output (`(10856)` option b):** Rejected because it forces 2 turns and disk I/O even on small or deduped `ws/prepare` calls.
- **Inline-only cap raise without file spill (`(10856)` option c):** Rejected in favor of pairing bundle slimming with hybrid `<=4 KiB` / scratch-file spill.
- **Hosted Claude/Codex/Pi mid-turn `steer` ambient append (`(10856)` option d):** Rejected as primary transport (`p875`) because runtime system-prompt mutation is unsupported across harnesses (and breaks prefix KV caches), AGY ACP `steer` replaces the running prompt while holding notices during in-flight MCP calls (`acp_process.go:349-362`, `exec_seams.go:529-544`), and standalone MCP lacks a common channel.
- **Legacy 8 KiB inline + deferred-queue fallback for standalone/no-scratch sessions (`(10858)` option b):** Rejected to avoid maintaining two parallel delivery/chunking paths when standalone/no-scratch sessions lack underlying `ws/fs.read` and daemon scratch binding.
- **Single-line JSON spill format (`(10860)` rejected alternative):** Rejected because direct `ws/fs.read` text mode truncates lines at 512 bytes (`server_fs.go:28-51`), risking line-cut corruption.
- **Baselining all `fs.read` for Top-level Leads (`(10860)` rejected alternative):** Rejected to preserve Top-level Lead two-tool projection and `enforce` read gating outside own-session `scratch/<root-reply-id>/prepare/**`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Epic `261226-epic-ws-prepare-intent-tool-selector` Invariants:**
  - Strictly **T0 transparent** against `v0.57.1` (no T2/T3 boundary, no persisted prepare-ledger schema break).
  - Verbatim post-pipeline rendered text delivery (zero prose distortion; no rule clipping marked delivered under a full hash).
  - Zero early unlocks on `BLOCK`/`REDIRECT`, zero mode-palette leaks, `off` legacy path unchanged, and `260702`/`260708` regression guards intact.
- **Security & Confinement:**
  - Spill root MUST derive strictly from daemon-owned session scratch identity (`wsfs/file_intent.go:73-110`, `wsagent/scratch_root.go:18-55`), never from caller-supplied `session_key` or path inputs.
  - The narrow `prepare/` read exemption is an unlock-policy exception only, never a filesystem-confinement bypass; path normalization, `..` traversal, symlink escape, foreign scratch IDs, and dynamic paths must remain denied.
- **Verification Discipline:**
  - Targeted `-race` runs only for ledger/concurrency changes (`ai-docs/manuals/testing.md:710-725`; no unfiltered mega-package `-race`).
  - Any `internal/wsagent` common-code edit must pass `TestCommonCodeHasNoHarnessNameBranch` (`harness_name_scan_test.go:614`).
  - Update only affected `testdata/return-shapes/baseline.json` entries for prepare (`:126, 319, 512`) / whiteboard.execute (`:181, 374, 567`); no blanket baseline refresh. These pin pre-return JSON/text hashes and ReturnType, not `returns` field content (`doc_return_shape_test.go:75-88, 99-130`).
- Run every relative Go command below from the module root `agents-plugin-tool/`.
- **Out of Scope:**
  - Cross-harness mid-turn `steer` ambient transport.
  - Changing `prepare.mode` default away from `off`.
  - Modifying `Binding Anchor` (`260909`).

## Prior Decisions

- 6f49e12210139441a4e498f9c31415df80e2cd74 (2026-12-30, commit): "Reuse only U, confirmation and errors for preflight+doInner+doCall, keyed by the resolved session identity and bounded to 64 entries" — bearing: constrains
- 261230-feat-wb-rubber-stamp-activation-phrase (2026-12-30, Decisions): "Change the delivered staged-action lines to explicit activation + standing low-risk autonomy wording" — bearing: constrains
- 261230-feat-wb-sidecar-topic-agent-tracking (2026-12-30, Decisions): "Sidecar prompt contract" — bearing: constrains
- 3c038e1ae297fe5358fd8de16c88c475571dee57 (2026-12-27, commit): "Notes and rationale fill the reply only after rules and tools. What does not fit is dropped and left out of the ledger, not queued like rules" — bearing: contradiction-candidate
- 28a79017c742cc24063a289eb25fe1364cc7c2b1 (2026-12-27, commit): "One PrepareRunner is shared by the daemon's per-connection servers" — bearing: constrains
- 261226-epic-ws-prepare-intent-tool-selector (2026-12-27, Cross-Child Decisions 13): "Enforce an `8,192 B` JSON-encoded `ws/prepare` reply cap" — bearing: contradiction-candidate

Both contradiction-candidates are explicitly superseded by `(10865)` under the Owner's settled hybrid-spill decisions. Preserve the rubber-stamp activation wording and topic-agent handoff guidance when splitting whiteboard rules. Rationale lookup was bounded to six calls; broad paths/title pages were byte-trimmed, and exact injector/gate site queries supplied the quoted commit anchors.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names prepare_catalog.go, prepare_runner.go, toolsot/08_board_tracker.d.ts and wsflow resources; Phase 2 names injector, ledger, gate, mode and worker prompt files. |
| scope.surface | cross-module | agents-plugin-tool/internal/mcp/, internal/wsagent/, internal/wsfs/, cmd/ws-mcp/ and agents-plugin-wsflow/rsrc/; direct prepare and whiteboard.execute schemas. |
| scope.new_public_symbol | yes | Phase 2 adds optional PrepareResponse payload_path, payload_bytes, payload_lines and payload_sections fields at prepare_types.go#L200-L215. |
| scope.new_type_contract | yes | Phase 1 changes whiteboard.execute intents to Record<string, string>; Phase 2 adds optional manifest shape, preserving the ledger schema. |
| scope.test_surface | existing | prepare_engine_test.go, prepare_ledger_test.go, prepare_gate_test.go, do_spill_test.go, fs_read_confinement_files_test.go#L217 wsagent/prepare_worker_parity_test.go#L14 and cmd/ws-mcp/prepare_launch_catalog_test.go#L16 exist. |
| complexity.reuse_points | confirmed | do_spill.go#L46-L82 atomic writer; prepare_ledger.go#L37-L47 callback; server_fs.go#L430-L450 JSON read continuation; prepare_palette.go#L75-L82 bundle filtering. |
| complexity.side_effect_risk | high | Phase 2 writes scratch artifacts and commits delivered hashes/unlocks in an immediate SQLite transaction; prepare_ledger.go#L81-L118. |
| risk.correctness | high | Phase 2 replaces clipping/deferred delivery while requiring write failure rollback and full hash fidelity; prepare_injector.go#L37-L74 and #L340-L370. |
| risk.fit | moderate | Two sequential phases span bundle IDs, selector membership, rule reachability, wire metadata and capability projection; Phase 2 explicitly builds on Phase 1. |
| risk.test | high | Verification covers inline/spill thresholds, failure rollback, direct and ws/do preflight/runtime, roles, modes and legacy-byte parity. |
| risk.security_or_contract | high | Phase 2 adds a path-scoped unlock exemption and gates discovery/effective mode/dispatch; prepare_gate.go#L89-L124, server_dispatch.go#L392-L400 and wsfs/file_intent.go#L73-L110. |

## Phases

### Phase 1: Bundle Separation, Selector Membership, and Whiteboard Schema/Rule Slimming

**Goal:** Eliminate unnecessary write-tool over-bundling, make bundle membership visible to the selector, slim/split `whiteboard-execute.md`, and tighten `whiteboard.execute.intents` schema to match runtime validation.

**Scope:**
1. **Read/write bundle & hint separation (`agents-plugin-tool/internal/mcp/prepare_catalog.go:12-274`):**
   - Split mixed read+write bundles (`file-access`, `command-execution`, `git-and-worktree`, `session-continuity`) into distinct read/inspect vs write/mutate/compact bundles, and split `hint-notes` (`:233`) so read/query intents do not pull write, git-mutation, `todo.add`, `note.write`, or `compact` tools and unrelated rules.
   - Update keyword hints and prohibition rules in `prepare_catalog.go:213-274` in lockstep with the split bundle IDs.
2. **Expose selector bundle membership (`prepare_runner.go:356-371`):**
   - Update `buildPrepareSelectorPrompt` so each rendered bundle entry lists its filtered `RuleIDs` and `UnlockTools` (from `PrepareStepBundle` in `prepare_types.go:246` filtered through `prepare_palette.go:75-82`), rather than ID + Description alone.
3. **Slim/split `whiteboard-execute.md` (`agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`):**
   - Split the `6,926` B monolithic `whiteboard-execute.md` along its natural operational seams (core routing/invocation/lifecycle vs recovery/rubber-stamp/reference details). Wire distinct post-pipeline `parts.append` markers at the canonical/palette attachment in `playbook_render.go:529-535`, not only separate source files under one `whiteboard-execute` marker. Preserve the full concatenated guidance at `playbook_render.go:317` and on legacy/off-mode renders, plus full reachability via `whiteboard_text.go:76-90` and `agents-plugin-wsflow/rsrc/manifest.json:35-66` (update manifest hashes and mirroring checks). `workflow_manual_core.go:10-12` supplies only the compact core trigger; it is not the full-rule attachment.
   - Update `prepare_catalog.go:129-133` whiteboard bundle membership to include the split execute rule IDs and `whiteboard.execute` / `whiteboard.explore` when eligible, retaining `prepare_palette.go:75-82` filtering for raw-board vs sidecar modes. Update `whiteboard_sidecar_prompt_test.go:522, 565` assertions against the actual split/rendered guidance so topic splitting and ready parking remain covered without requiring all clauses in the old raw file.
4. **Tighten `whiteboard.execute.intents` schema (`toolsot/08_board_tracker.d.ts:153-154`):**
   - Change `intents` from loose `object` to `Record<string, string>` (matching `whiteboard_execute.go:243-270`), regenerate via `go generate ./internal/mcp` (`server_schemas.go:8`), assert `additionalProperties.type == "string"` in generated JSON schema, and update `tool_catalog_test.go:471` and relevant return-shape/catalog parity assertions.

**Verification:**
- `go generate ./internal/mcp` produces clean diff with expected `whiteboard.execute.intents` `additionalProperties.type == "string"`.
- Targeted `go test ./internal/mcp -run '^(TestPrepare.*|TestWhiteboardExecute.*|TestBoardIntent.*|TestDocReturnShape.*|TestSessionKeyPostprocessorCatalogParity)$'` and `go test ./internal/mcp/toolgen ./internal/wsdoc`.
- Confirm `agents-plugin-wsflow/rsrc/manifest.json` hashes and `prepare_core_prompt_test.go` / `prepare_core_reachability_test.go` pass, and read-only intents no longer pull write/mutation/compact tools.
- Verify sidecar and raw-board bundle coverage after filtering, distinct split-part IDs in the prepare palette, preservation of full/off-mode concatenated guidance, and the updated topic-splitting/ready-parking assertions (`go test ./internal/mcp -run '^(TestWhiteboardSidecar.*|TestWhiteboardTopicSplittingRules|TestWhiteboardStateTicketHygieneRules|TestPrepareCatalog.*|TestPreparePalette.*)$'`).

### Result (29c00a7e2f) - 2026-12-31

- Split inspection, mutation, note, agenda and compaction bundles. The selector sees eligible rule IDs and tools per bundle. Fallback distinguishes assertions from inspection and negation, including the ordinary verb `compact`.
- Preserved the full ordered whiteboard guide with three independently rendered wsflow parts. Filtered raw and sidecar bundles retain their eligible tools. The generated `whiteboard.execute.intents` schema documents existing string-only values (T0). The `fs.pipe` baseline is unchanged.
- Ran `go generate ./internal/mcp`, the Phase 1 MCP selectors including the catalog, TypeScript, sidecar and prepare checks, and the full toolgen and wsdoc package tests. The integrated run passed 699 top-level tests with zero warnings. One wsdoc fallback test skipped because the installed Git supports sparse-checkout check-rules (`tickets_scope_test.go:383`). The independent `TestFSPipeSurfaceLiveMatrix` also passed. The extended package timeout accommodated background execution. Asset verification, legacy guide byte comparison, `go vet ./internal/mcp` and diff checks passed.
- Full independent review of `c3573090f1..29c00a7e2f` found no Critical or Important issues. Fit noted minor maintenance concerns about the action hint ID prefix, its documentation and the compact rule lookup.

### Phase 2: Hybrid 4 KiB Scratch-File Spill, Narrow Enforce Read Exemption, and Capability Gating

**Goal:** Deliver `<=4 KiB` `ws/prepare` responses inline and dump `>4 KiB` responses uncapped as a single atomic multiline Markdown scratch file with a compact T0 inline manifest, preserving Top-level Lead two-tool surface, delivery-ledger atomicity, and strict underlying `fs.read` + scratch capability gating.

**Scope:**
1. **Shared atomic scratch-file writer & hybrid 4 KiB threshold (`prepare_types.go`, `prepare_injector.go`, `prepare_parts.go`, `prepare_handler.go`, `do_spill.go`):**
   - Factor the reusable atomic `0700`/`0600` temp+rename boundary-checked writer out of `do_spill.go:46-82` so `do-out/` and `prepare/` share one hardened implementation without coupling `prepare/` to `do-out/` naming.
   - Assemble the full post-pipeline prepared payload before any `8,192` B `makeRoom` clipping or `5,120` B artificial rule chunking (`prepare_parts.go:190-209`, `prepare_injector.go:37-79, 340-373`).
   - If the encoded inline `PrepareResponse` is `<=4,096` bytes, return it inline unchanged (1 turn, no disk write).
   - If it exceeds `4,096` bytes, write the full uncapped payload as readable multiline Markdown with ordered `##` sections (`# Prepared Context`, `## Rules`, `## Schemas`, `## Notes`, `## Rationale`) to daemon-owned `scratch/<root-reply-id>/prepare/...` (`.md`) and return the compact inline manifest preserving all `v0.57.1` response fields plus additive T0 optional manifest fields:
     ```ts
     // Additive optional fields on PrepareResponse (T0):
     payload_path?: string;       // absolute path inside own-session scratch/<root-reply-id>/prepare/
     payload_bytes?: number;      // exact UTF-8 byte size of written file
     payload_lines?: number;      // total line count of written file
     payload_sections?: string[]; // ordered section headings present in the file
     ```
     On spill: keep `intent_status`, `unlocked_tools`, `active_unlocked_tools`, `flow_overview`, `situational_note` (including exact read instructions for Lead `ws/do` `ws.fs_read` vs worker `ws/fs.read`; direct lossless reads use `format: "json"` and exact `next_offset` / `next_byte_offset` continuation without reflowing verbatim text), `epoch`, and `fallback_mode` inline; omit their bulk payload content inline by retaining required `rules_verbatim: []`, `schemas_verbatim: []`, and `notes: []` arrays, omitting only optional `rationale`; do not add `omitempty` to existing required fields or change their generated return-schema requiredness; set `truncated: false` and `deferred_rule_ids`/`deferred_tools` empty.
   - Preserve optional `step` parameter in `toolsot/01_core.d.ts:61-62` for T0 compatibility while eliminating multi-call deferred-queue drain churn on the spill path.
2. **Atomic write before ledger commit (`prepare_ledger.go:37-113`, `prepare_injector.go:56-73`):**
   - Resolve trusted daemon-owned scratch root before entering `mutatePrepareLedger` (never call session store inside the DB lock).
   - Write and atomically rename the spill file before the callback returns success; on any I/O error, return error so the SQLite immediate transaction rolls back and zero rules/schemas/notes are marked delivered.
   - Eliminate the clipping fidelity bug where a truncated rule was recorded under its full palette hash (`prepare_injector.go:63-65, 365-370`).
   - Carry the actually persisted/delivered rule IDs independently of the compact inline response into `prepareHistoryEntry` / `turn.record` (`prepare_handler.go:222-246`), so a spill's empty `rules_verbatim` array does not erase selector turn history. Record delivery history only after successful persistence and ledger commit.
3. **Narrow path-scoped `enforce` read exemption (`prepare_gate.go:89-124`, `server_dispatch.go:98-103, 392-400, 480, 563`):**
   - Insert a narrow exemption in `prepare_gate.go:89-124` after `E` admission and before `B/U` allowing canonical `fs.read` (direct or inside `ws/do`) when targeting a verified canonical descendant of the caller's own daemon-owned `scratch/<root-reply-id>/prepare/` directory, without adding `ws/fs.read` to Top-level Lead `tools/list` (`prepare_listing.go:32-80`) or weakening `E` confinement.
   - Verify rejection of `..` traversal, symlink escapes, foreign scratch IDs, and non-`prepare/` paths across both `ws/do` static preflight and runtime dispatch.
   - Include a complete Top-level Lead read example in `situational_note`, e.g. `return ws.fs_read({path:"<literal absolute payload_path>",format:"json"});`, with the actual emitted absolute path substituted as a string literal; explain exact JSON continuation when present. Since static preflight treats dynamic paths as `doUnknown{}` (`do_tool.go:468-489`), unverifiable dynamic paths fail closed with an instruction to use the literal manifest path or prepare a broader eligible read, rather than an opaque `prepare_locked` loop.
4. **Capability gating & standalone/no-scratch handling (`prepare_eligibility.go:105-229`, `prepare_mode.go:29-49`, `prepare_handler.go:68-108`, `hosted_render.go:129, 162-173`, `cmd/ws-mcp/dashboard_runner.go:185, 215, 247, 250`):**
   - Gate `ws/prepare` consistently across discovery/listing, effective mode, and direct invocation using underlying `fs.read` eligibility (direct or hosted inner `ws/do`, never direct listing or `enforce` unlock state) and daemon scratch availability: whenever underlying `fs.read` capability OR daemon scratch binding is absent (standalone/unhosted MCP, Rig Studio, web-research-only, or custom profiles excluding `fs.read`), force `effectivePrepareMode` → `off`, omit `ws/prepare` from `tools/list`, and return a diagnostic refusal naming the missing read capability and/or scratch binding (removing the legacy 8 KiB chunk/drain fallback). Do not reuse configured-off `prepareDisabledText` / `config.tune` advice for missing capabilities (`prepare_handler.go:94`).
   - In `hostedRenderServer`, install trusted `PrepareExposure` / `FileWrites.Scratch` facts before evaluating effective mode; preserve existing legacy render/cutover parity while avoiding the current conditional that evaluates mode before assigning `exposure.FileWrites` (`hosted_render.go:162-173`). Populate the verified scratch binding on `LeadManualWithExposure`, worker/lead restore exposure paths and `LeadNativeAutoAllowedToolsWithMode` in `cmd/ws-mcp/dashboard_runner.go`; derive it from daemon-owned binding/ancestry, never synthetic availability or user path input. Update `cmd/ws-mcp/prepare_launch_catalog_test.go:45` fixtures to supply real valid scratch bindings for hosted-capable cases and deliberately absent bindings for unavailable cases.
   - Unify the discovery/catalog/`ws/do` admission consumers (`server_inventory.go:411, 530, 543`, `code_mode_catalog.go:147`, `do_tool.go:444`) on the same capability decision rather than checking only `prepareEnabled` / `prepareListed`; avoid recursive mode/eligibility evaluation. Assert capable hosted enforce launches/restores/native-auto projections stay active, while unavailable sessions consistently resolve off, omit prepare, and refuse its direct invocation.
5. **Prompt prose & baseline updates:**
   - Update multi-call drain wording to single-shot hybrid manifest + file-read instructions in `toolsot/01_core.d.ts:52`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/core-calling.md:6-7`, and `agents-plugin-tool/internal/wsagent/prepare_worker.go:16`.
   - Update only affected prepare entries in `testdata/return-shapes/baseline.json` (`:126, 319, 512`) for changed input/prose projections; additive `PrepareResponse` fields are checked by the generated return shape, while baseline JSON/text hashes intentionally exclude `returns` (`doc_return_shape_test.go:75-88, 99-130`).

**Verification:**
- `go generate ./internal/mcp` clean.
- Targeted unit/integration suites: `go test ./internal/mcp -run '^(TestPrepare.*|TestDoSpill.*|TestFSReadConfinementSpilledArtifact|TestDocReturnShape.*|TestSessionKeyPostprocessorCatalogParity)$'` and `go test ./internal/wsfs ./internal/wsdoc`.
- Targeted race verification on ledger/spill/gate tests: `go test -race ./internal/mcp -run '^(TestPrepare.*|TestDoSpill.*)$'`.
- Hosted launch/restore/native-auto callback gate: `go test ./cmd/ws-mcp -run '^TestPrepareLaunchCatalog.*$'`; extend this coverage for valid vs absent scratch bindings, pre-exposure ordering, and legacy render parity. Include the same capable/unavailable matrix across inventory/catalog/`ws/do` admission.
- Worker/prompt/harness guards: `go test ./internal/wsagent -run '^(TestPrepareWorkerLegacyByteParity|TestPrepareWorkerTrigger.*|TestCommonCodeHasNoHarnessNameBranch)$'` (plus `prepare_core_prompt_test.go` / `prepare_core_reachability_test.go` equivalents).
- Explicit tests covering: preservation of required empty arrays and generated return shape on spill; selector history retaining actually delivered rule IDs after spill and recording none on persistence failure; distinct missing-capability diagnostics and literal-vs-dynamic read preflight instructions; exact payload reconstruction through direct `format: "json"` line/byte continuation, including verbatim lines over 512 bytes; `<=4 KiB` inline 1-turn path; `>4 KiB` single-shot full dump with 0 deferred/truncated items; Top-level Lead reading own `scratch/<id>/prepare/*.md` via `ws/do` `ws.fs_read` under `enforce` while Lead `tools/list` still omits `ws/fs.read`; read-only worker reading own `prepare/*.md` without extra grants; rejection of traversal/symlink/foreign-scratch/non-prepare paths in preflight and runtime; spill write failure leaving ledger uncommitted; standalone/no-scratch sessions gating `ws/prepare` off (`effectivePrepareMode` → `off`, omitted from `tools/list`, clear diagnostic refusal on direct call) whenever underlying `fs.read` or daemon scratch binding is absent.

### Result (8b2fc28e65) - 2027-01-01

- Complete encoded replies through 4,096 bytes stay inline. Larger replies publish one Markdown file through the shared scratch writer before the ledger commits. The manifest preserves required arrays, and successful selector history keeps the delivered IDs. The independent role limits on notes and rationale remain. The reply size no longer clips rules or drops selected content.
- Hosted discovery, rendering, restore, native-auto launch and dispatch require eligible reads and verified daemon scratch. The Lead retains its two-tool surface. A literal own-session prepare path works through `ws/do` after eligibility checks and is rechecked at runtime. Worker reads use lossless JSON continuation. Row 160 records T0 compatibility with `v0.57.1`, optional `step`, unchanged `prepare_state` storage and the default `off` mode.
- `go generate ./internal/mcp` left a clean tree. Package assets, diff checks and `go vet ./internal/mcp ./internal/wsagent ./cmd/ws-mcp` passed. Both phases' integrated MCP selectors, full toolgen/wsfs/wsdoc tests, hosted callbacks, worker parity, harness, testwait and Windows guards passed 832 top-level tests. Two environment checks skipped because the Unix group fixture requires root and this Git supports sparse-checkout check-rules. No ratchet rows changed. The targeted `go test -race ./internal/mcp -run '^(TestPrepare.*|TestDoSpill.*)$'` passed all 196 tests. Zero warnings across final checks.
- Tests cover 4,095/4,096/4,097 encoded bytes, full Markdown and Unicode pagination, actual history and rollback, denial of foreign, dynamic, linked and noncanonical paths, and unchanged `fs.pipe` admission. The scripted and no-selector V2 runs each covered 32 turns with zero distortions, early unlocks or leaks.
- Independent full review of `c3573090f1..8b2fc28e65` covered both phases and Row 160. All four large reviewers recorded clean receipts. Fit noted three minor items involving the visibility memo test helper, a stale temporary-file prefix in an unhosted test, and the repeated prepare directory name. The shared writer removes temporary files only after failure.
