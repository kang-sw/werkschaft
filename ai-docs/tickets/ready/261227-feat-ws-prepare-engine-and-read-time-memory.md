---
title: "ws/prepare 코어 엔진 · 모드 스코프 팔레트 · DB 원장 · 읽기 메모리 흡수"
parent: 261226-epic-ws-prepare-intent-tool-selector
blocked-by: 261226-feat-ws-prepare-timeout-and-config-foundation
related:
  261226-feat-ws-prepare-timeout-and-config-foundation: prerequisite (lands verified 180s harness timeout wiring, hostedCallLinger >= 195s, prepare.mode and prepare.timeout_sec core-registry keys, multi-slot PrepareTierRole, 5-step ResolvePrepareChain, and RunPrepareFallback)
  261227-bug-rationale-query-spikes-daemon-heap: soft-overlap and memory-guard (landed in .done/ 2026-12-27; Phase 2 wsrationale.Query integration must reuse Server's CorpusCache, never run speculatively, and bound pathspec/query churn)
  260909-research-ws-refoundation-evidence-audit: binding-anchor (truth criterion, stop-condition discipline, no pre-digested stale intermediaries; lettered stops (a)/(c)/(d) defined in parent epic seam 9)
  261204-research-werk-cost-efficient-multitier-memory-architecture: narrowed-overlap (Phase 2 absorbs read-time # Notes and rationale selection; automated write paths and background curation remain out of scope)
  260702-bug-lead-manual-sections-thin: regression-guard (preserve workflow_manual lead-gating and non-empty default sections on legacy path)
  260708-research-lead-revive-low-salience: regression-guard (preserve structurally enforced post-compaction restore)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5f38d7cd1463396a
sage-review-completeness-reviewed: 5f38d7cd1463396a
promoted: 2026-12-27
---

# `ws/prepare` Core Engine, Mode-Scoped Palette, `sessions.db` Ledger, Shadow Mode & Read-Time Memory

## Background

Epic `261226-epic-ws-prepare-intent-tool-selector` replaces static ~70 KB ambient workflow prose, ~70+ tool catalog dumps, and bulk `# Notes` injection with a stateful small-model Selector (`ws/prepare`) paired with a Go Verbatim Injector and server-owned delivery ledger.

Child Ticket 1 (`261226-feat-ws-prepare-timeout-and-config-foundation`) establishes the prerequisite foundation: verified >180s blocking MCP tool-call timeouts across Codex, Claude Code, AGY, and Pi-RPC, `hostedCallLinger >= 195s` daemon reload survival, reusable per-key `AllowedScopes`, `prepare.mode`/`prepare.timeout_sec` core-registry keys, multi-slot `PrepareTierRole` (`prepare:small`, `prepare:medium`), and the fixed 5-step evaluation-time-deduplicated `ResolvePrepareChain` + `RunPrepareFallback` helpers.

This ticket is **Child Ticket 2 of 4** under `261226-epic-ws-prepare-intent-tool-selector` (**2 sequential phases**, prerequisite: `261226-feat-ws-prepare-timeout-and-config-foundation`, compat: **T0**). It builds the complete non-blocking `ws/prepare` engine and `shadow` mode (Phase 1) and then layers read-time `# Notes` and bounded `ws/rationale.query` absorption onto that landed engine (Phase 2), while keeping `prepare.mode = "off"` as the untouched default and leaving `callToolInternal` `enforce` gating and the 500–800w core prompt cutover to Ticket 3:

- **Phase 1** registers direct Tier-0 `ws/prepare` (capability-gated out of `tools/list` when `off` and un-hiding `prepare.mode`/`prepare.timeout_sec`), builds post-pipeline rendered part capture and session-mode-scoped palette filtering, implements the dedicated `(session_key, compaction_epoch)` stateful Selector runner on top of Ticket 1's 5-step `ResolvePrepareChain`/`RunPrepareFallback` + dual deterministic fallback, implements the deterministic Go Verbatim Injector (`BLOCK`/`REDIRECT` => `unlock_tools=[]`, step-delta deduplication, read-only high-risk keyword pre-tagger), persists `PrepareLedger` in a T0 nullable `sessions.db` `prepare_state` column without bumping `sessionDBSchemaVersion`, wires multi-hook compaction resets, enables opt-in `shadow` mode, and passes the automated V2 Selector fidelity gate.
- **Phase 2** builds sequentially on Phase 1's landed Selector JSON contract, keyword pre-tagger, and Go Verbatim Injector to absorb read-time `# Notes` (`wsnote`) and bounded commit/ticket rationale (`wsrationale.Query`) into `ws/prepare` responses without mutating persisted `wsnote` records or regressing daemon heap budgets.

## Decisions

Inherited Owner-confirmed decisions from Epic `261226-epic-ws-prepare-intent-tool-selector` (`(75)`–`(82)`, `(84)`–`(90)`), Ticket 1 (`(91)`–`(96)`, auto-confirmed `(100)`–`(106)` reconciled with `(113)=a`), and Ticket 2 Owner-confirmed decisions (`(107)`–`(113)`):

1. **Direct Tier-0 `ws/prepare` & Static `<tool-catalog>` (`~0 B` Catalog Delta) — `(76)=a`, `(87)=ok` (confirmed 2026-12-26):**
   - `ws/prepare` is registered as a direct Tier-0 MCP tool (`ToolTierDirect`, `tool_catalog_types.go:7-9`), called prior to `ws/do`.
   - **Tier-0 Rationale:** Placing `ws/prepare` at Tier 0 avoids both `ws/do`'s 110s soft / 120s hard script budget (`internal/wsdo/types.go:46`) and `do_tool.go:468-512`'s upfront preflight check over newly unlocked tools, and guarantees Lead sessions in Ticket 3's 2-tool surface (`ws/prepare` + `ws/do`) always have `ws/prepare` directly callable without mid-session `tools/list` mutation (preserving prefix prompt caches).
   - **Wire Schema & Catalog Budget Accounting:** Because code-mode `<tool-catalog>` filters to Tier 1 plus includes (`code_mode_catalog.go:376-386,478`), adding Tier-0 `ws/prepare` adds `0 B` to the code-mode T1 budgets (`13,800 B` T1 lead / `8,100 B` worker T1). The unfiltered `24,000 B` std / `32,000 B` full catalog tests (`tool_catalog_test.go:405-410` -> `tool_catalog.go:380,434-447`) render all visible tools without a tier filter via `callDiscoveryTools`/`filteredToolsFor`, so off-mode gating (`(108)=a`) keeps std/full delta at `0 B` while `prepare.mode == "off"`, and active modes must remain within the std/full caps (and `doc_return_shape_test.go:74` hashes the unfiltered brief catalog). `ws/prepare`'s `tools/list` wire definition (`name + description + inputSchema`) MUST stay within `toolSchemaByteCap = 1,450 B` (`tool_schema_size_test.go:21`, `code_mode_test.go:62,242`) and its brief within `80 B` (`tool_ratchet_test.go:10-13`).
   - **Rejected:** Invoking `prepare` inside the same `ws/do` script as newly unlocked tools; mutating `tools/list` or `<tool-catalog>` mid-session (`(76)=a`, `(87)=ok`).
2. **Model-Agnostic Structured JSON Selector + Go Verbatim Injector + Deterministic Server Gates — `(81)=a` (confirmed 2026-12-26):**
   - The small model acts strictly as a structured JSON Selector and never rewrites normative workflow prose from memory.
   - Go resolves selected `rule_ids` against **post-pipeline rendered** manual/playbook part texts (preserving `{{vars}}`, harness variants, `vanilla` alternates, knob replacements, and user overrides) and emits verbatim TypeScript signatures strictly inside `ws/prepare` responses only for tools/parts not yet recorded in the session's `PrepareLedger` for the current epoch.
   - When `intent_status` is `BLOCK` or `REDIRECT`, Go deterministically overrides `unlock_tools = []` before updating the ledger.
   - Go pre-tags high-risk operational keywords in the caller's intent using a read-only rule/key-derived index and supplies candidate rule/note hints to the Selector input.
   - **Rejected:** Free-prose rule summarization by the small model; model-self-tracked unlock/delivery ledgers; hardcoding a single vendor model.
3. **Session-Mode-Scoped Prepare Palette — `(86)=a` (confirmed 2026-12-26):**
   - Selectable rule parts, step bundles, and unlockable tools exposed to the Selector MUST vary dynamically with the calling session's mode (`wsflow` vs `vanilla`), role (Lead vs Worker), authority (`read-only` / `workdir-write` / `full`), host shape (hosted vs standalone), and enabled modules (whiteboard, tracker, wiki, etc.) so the Selector never recommends unavailable rules or tools.
4. **Dedicated `(session_key, compaction_epoch)` Stateful Runner Consuming Ticket 1 Helpers — `(87)=ok`, `(94)=a`, `(104)`, `(113)=a` (confirmed 2026-12-26/27):**
   - Run the Selector via a dedicated `(session_key, compaction_epoch)` stateful runner (retaining its own input/output history within a compaction epoch and resetting cleanly on epoch advance), consuming Ticket 1's 5-step `ResolvePrepareChain` and `RunPrepareFallback` (`180s` default total chain budget, default `15s` connect/startup cap with `markStarted()`, retryable error classification, caller `context.Canceled` propagation, and `hostedCallLinger >= 195s` reload survival without opting into `drainContext()`).
   - **Rejected:** Sharing `EphemeralPool`'s `BoundedRotation` slots across sessions (`internal/wsagent/ephemeral_pool.go:184-210`).
5. **Server-Owned `sessions.db` T0 Nullable Column `prepare_state` Ledger — `(88)=ok` (confirmed 2026-12-26):**
   - Persist `PrepareLedger` in a nullable `ADD COLUMN prepare_state` on `sessions` in `sessions.db` **without bumping `sessionDBSchemaVersion`** (keeping `sessionDBSchemaVersion = 1`; old binaries use explicit column lists and ignore unknown columns; whole-row GC cleans up automatically).
   - **Rejected:** Script-writable `ws.local` state (insecure), in-memory-only map (lost on daemon reload), or a separate SQLite table (orphaned rows under old-binary GC).
6. **Phase 2 Read-Time Memory Absorption & Manual-Write Boundary — `(78)=a`, `(82)=a`, `(88)=ok` (confirmed 2026-12-26):**
   - Phase 2 integrates read-time `# Notes` selection (honoring `visible` and worker `expose_to_workers` filters) and bounded `ws/rationale.query` history into `ws/prepare`.
   - Zero mutations to persisted `wsnote` record formats; manual `ws/note.write` remains unchanged.
   - **Rejected:** Persisting keyword fields onto `wsnote` records; adding automated session-end note extraction or 4-layer blackboard curation in Ticket 2.
7. **Compatibility Tier Classification (Baseline `v0.56.2` on `main`):**
   - **Tier: T0 (transparent).** Additive MCP tool (`ws/prepare`, capability-gated out of `tools/list` when `off`) + nullable `sessions.db` `prepare_state` column without `sessionDBSchemaVersion` bump + opt-in `shadow` mode (`prepare.mode = "off"` default leaves legacy sessions byte-for-byte unchanged). Elevating above T0 trips parent epic seam 9 Stop (a).
8. **Ticket 2 Placement, Dependency & Immediate `ready/` Promotion — `(107)=ok`, `(112)=a` (confirmed 2026-12-27):**
   - Ticket 2 (`261227-feat-ws-prepare-engine-and-read-time-memory`, 2-phase `feat`, `parent: 261226-epic-ws-prepare-intent-tool-selector`, `blocked-by: 261226-feat-ws-prepare-timeout-and-config-foundation`) promotes to `ready/` immediately via `ticket-handler` (`blocked-by` holds execution until Ticket 1 lands in `.done/`).
   - Record the T0 additive entry in `ai-docs/manuals/release-compatibility.md` at the next free row at implementation time (row `122` as of `develop` `4e8af78ace`).
   - **Rejected:** Holding Ticket 2 in `todo/` until Ticket 1 empirical 180s probes finish (`(112)` option b).
9. **Off-Mode `ws/prepare` Visibility & Un-Hiding `prepare.*` Settings — `(108)=a` (confirmed 2026-12-27):**
   - Capability-gate `ws/prepare` **out of `tools/list`** when `prepare.mode == "off"` (zero wire-schema overhead and zero accidental calls for `off` sessions); direct calls while `off` return a clean `prepare_disabled` error with zero side effects; toggling `prepare.mode` at `session` scope mid-session from `off` to `shadow` takes effect in `tools/list` on the next session/reconnect (or via `ws/call`).
   - Flip `prepare.mode` and `prepare.timeout_sec` from `Unimplemented: true` (`surface: "unimplemented"`) to normal user-discoverable settings in Ticket 2 Phase 1 (updating `config_registry*.go`, `dashboard-settings-catalog.json`, `dashboard_settings_ui_catalog_test.go`, `wsi18n`, and `config_transfer_audit_test.go` per `ai-docs/manuals/config-settings-ui.md`) so dogfooders can toggle `shadow` via `config.tune` / dashboard settings.
   - **Rejected:** Always listing `ws/prepare` in `tools/list` while `off` (`(108)` option b); keeping `prepare.*` keys `Unimplemented: true` until Ticket 3 (`(108)` option c).
10. **Fixed 5-Step LLM Fallback Chain with Evaluation-Time Deduplication & Dual Deterministic Fallback — `(109)=a`, `(113)=a` + Owner voice refinement (confirmed 2026-12-27):**
    - Ticket 2's Selector runner supplies the calling session's `wsconfig.TierContext` and optional `callerSelf` (`(backend, provider, model, effort)` read from the hosted `wsagent.Record`, or nil for external non-hosted sessions without model metadata) to Ticket 1's `ResolvePrepareChain`, evaluating the fixed 5-step chain: `prepare:small` → `prepare:medium` → `@caller.small` → `@caller.medium` → `caller self` with evaluation-time exact `(backend, provider, model, effort)` deduplication (no `prepare.fallback_tiers` key), and executes it via Ticket 1's `RunPrepareFallback`.
    - Use Go's deterministic keyword/rule fallback for **both** standalone no-pool (`s.ephemeralPool == nil`, `fallback_mode: "deterministic-no-pool"`) **AND** exhausted LLM chain / budget (`fallback_mode: "deterministic-exhausted"`): Go runs the deterministic high-risk keyword pre-tagger + intent token matcher against the caller's mode-scoped palette to return matching verbatim rule parts, matching notes, and a conservative bounded tool subset (empty `unlock_tools` on deterministic `BLOCK` keyword match), keeping `ws/prepare` resilient offline and during provider outages.
    - **Rejected:** Keeping `prepare.fallback_tiers` (`(113)` option b); stopping auto-fallback at `@caller.small` (`(113)` option c); returning `prepare_unavailable` on exhausted chain (`(109)` option b) or failing closed in both standalone and exhausted cases (`(109)` option c).
11. **`sessions.db` Clone Omission, Atomic RMW Transactions, `v0.56.2` Backward-Compat Writer Test & Corrected Compaction Reset Hooks — `(110)=ok` (confirmed 2026-12-27):**
    - Leave `prepare_state = NULL` on `PublishCloneStores` (`session_migration_clone.go:62`) so cloned conversations never suppress rules they have not seen.
    - Store `PrepareLedger` in nullable `prepare_state` (mirroring `board_sidecar` on both open paths at `session_db_open.go:148,197-250,413,426`, checking column existence before `BEGIN IMMEDIATE` so current v1 read-opens never take a write lock per `d2e375e23b`) and execute load/update/epoch-bump/reset inside a single SQLite `BeginTx` under `db.mu` (never single-column overwrite `writeMarker` at `session_db_keys.go:456-458`, which is not read-modify-write). Add a dedicated `v0.56.2` 15-column backward-compat writer test alongside the forward-upgrade test.
    - Wire compaction resets across: `RenderHostedRestoreBundle` (`hosted_render.go:230-273`) gated strictly on `cause == "compaction"` with retry deduplication via the pending restore identity/marker (never wiping on `cause == "restart"`); `handleCompact` (`compaction.go:272-343`) resolving and resetting the **target** session key (not the caller's) on `queued`/`pending`; and external `lead-revive` (`handleWorkflowManual` at `workflow_manual.go:631-633` and `handleWorkflowState` at `:576-623`). Explicit `ws/prepare(force_redeliver: true)` clears `DeliveredSections`/`DeliveredSchemas`/`DeliveredNotes` without bumping `Epoch`, clearing `UnlockedTools`, or resetting runner history (`(120)`).
    - **Rejected:** Copying `prepare_state` on clone; single-column overwrite `writeMarker`; resetting on `cause == "restart"`; hooking `handleWorkflowState` alone without `workflow_manual`.
12. **Post-Pipeline Part-Boundary Capture, `codeModeDiscoveryTools` Tool Palette & Bounded Phase 2 `wsnote`/`wsrationale` Controls — `(111)=ok` (confirmed 2026-12-27):**
    - Capture post-pipeline rendered verbatim text per part ID across the load/render pipeline (all 17 `lead-workflow-manual/lead-workflow-manual.md` includes + separately appended `command-syntax` / tracker / whiteboard / vanilla / tier-routing blocks + workflow playbooks), preserving `{{vars}}`, `applyKnobVariants`, vanilla transforms, and override markers without altering legacy `workflow_manual` output byte-for-byte.
    - Derive the mode-scoped tool palette from `codeModeDiscoveryTools` (`server_inventory.go:557-561`) via a non-mutating inspection path that computes capability flags equivalently without unintended `ensureCodeModeAuthority` (`code_mode_catalog.go:82-121,281-291`) side effects on unprepared keys.
    - Phase 2 `wsnote`: read via `wsnote.ReadPaths` + fresh mtime-checked/forced read (never unfiltered `note.query`, which returns muted notes; guarding against nil `*wsnote.Cache` panic and non-repo stale cache), strictly enforcing `Visible == true` (plus `ExposeToWorkers == true` for non-lead workers), ranked via `wsnote.CompareRecords`, capped at lead `6,144 B` / worker `4,096 B`.
    - Phase 2 `wsrationale`: reuse `Server`'s shared `rationaleGitRunner()`, `rationaleCommitSource`, and `rationaleCorpusCache` (`mcp/rationale_cache.go:44-73`), execute **only** when Selector emits `rationale_queries` (never speculatively), enforce `paths`/`site`/`pickaxe` mutual exclusivity before dispatch, cap at `<= 2` queries/turn, compact output `<= 4,096 B` total, and apply an `8s` sub-deadline inside the 180s budget (degrading gracefully with omitted rationale + diagnostic note on timeout).
    - **Rejected:** Re-parsing raw `.md` files; deriving the tool palette from `sessionToolAccess` alone; reusing unfiltered `note.query`; speculative or unbounded `wsrationale.Query` scans.

Auto-confirmed decisions from Batch Design & Completeness review (`(116)`–`(120)`):

- **(116) [technical, auto-confirmed]** Enforce a conservative `ws/prepare` response byte budget (`8,192 B` default total **JSON-encoded** reply body, safely below ~10 KB host MCP tool-result truncation documented at `internal/mcp/playbook_tools.go`):
  - Split large workflow playbooks into section-level addressable part IDs (`<playbook>#<section-slug>`), and recursively split ANY rendered part (playbook or non-playbook section) exceeding the per-part chunk budget (`<= 5,120 B`, leaving `>= 3,072 B` for reply envelope, schemas, notes, and rationale inside `8,192 B`) at paragraph or list-item boundaries into ordered verbatim chunks (`<part-id>.1`, `<part-id>.2`, ...) whose concatenation reproduces the rendered section byte-for-byte. When the Selector, a step bundle, or a keyword rule selects a chunked parent `<part-id>`, Go expands it deterministically to all its ordered chunks `.1`, `.2`, ... (and `TestPrepareCatalogPartIDsMatchRenderedParts` accepts such chunked parent IDs).
  - Emit within the `8,192 B` JSON-encoded budget in strict priority order: (1) fixed reply envelope, (2) reserve room for at least one rule chunk whenever rules are selected or pending so large schema sets cannot starve governing rules (deferring extra tool unlocks+schemas into `deferred_tools?: string[]` / `PendingTools` rather than unlocking a tool without its signature), (3) `schemas_verbatim` paired 1:1 with `unlocked_tools`, (4) `rules_verbatim` (draining `PendingRuleIDs` and exact deferred part IDs matched from `intent`/`step` first, then newly selected parts; recording ONLY actually emitted parts in `DeliveredSections` and returning unemitted IDs in `deferred_rule_ids?: string[]`), (5) `notes` (Phase 2, bounded by `min(remaining_budget, 6144/4096 B)`), (6) `rationale` (Phase 2, bounded by `min(remaining_budget, 4096 B)`). Set `truncated: true` whenever `deferred_rule_ids` or `deferred_tools` is non-empty.
  - Persist `PendingRuleIDs` and `PendingTools` in `PrepareLedger` (T0 additive, cleared on emission, compaction reset, or `force_redeliver`) and let Go directly match exact deferred part IDs in `intent`/`step`, so follow-up calls reliably deliver deferred items without depending on the Selector re-selecting them. On any `BLOCK` or `REDIRECT` turn, `PendingTools` MUST NOT be drained (guaranteeing `unlocked_tools = []`), and whenever `PendingTools` is drained on a later `ALLOW` turn it MUST be re-intersected against the caller's current mode-scoped palette.
  - **Rejected:** Emitting unbounded monolithic playbook replies or unchunked >8 KB sections (`ticket-handler.md` `## Procedure` ~9.7 KB, `review-handler.md` `## Reviewers` ~12.1 KB) that can never fit the reply cap; unlocking tools whose schemas were truncated; draining `PendingTools` on `BLOCK`/`REDIRECT` turns.
- **(117) [announced, auto-confirmed]** Harmonizing `(95)=ok` (no inert user-visible controls) and `(108)=a` (un-hiding `prepare.*` so dogfooders can toggle `shadow`), expose ONLY `"off"` and `"shadow"` as selectable choices in `config.list` / `config.tune` discovery and dashboard settings choices during Ticket 2 (withholding `"enforce"` from advertised choices until Ticket 3 lands `callToolInternal` gating). Direct `config.tune` / `config.set` writes of `"enforce"` remain accepted (matching Ticket 1's stored enum `off|shadow|enforce`) with a visible `"prepare.mode=enforce is not enforced yet; running in shadow mode"` warning; when `"enforce"` is stored, the dashboard renders it as a read-only/legacy stored value with a `"not enforced yet (runs as shadow)"` hint, and `ws/prepare` executes with `shadow` behavior plus that diagnostic in `situational_note`.
  - **Rejected:** Listing inert `"enforce"` as a normal selectable choice before Ticket 3 exists, or breaking Ticket 1's stored enum validation on pre-stored `"enforce"`.
- **(118) [technical, auto-confirmed]** Make Epic seam 9 Stop (c) (V2 Selector fidelity gate) reproducible from the repository: commit a versioned 32-turn scenario fixture suite, fixed 40-point rubric (`rubric.json` covering rule recall, tool accuracy, `BLOCK`/`REDIRECT` refusal compliance, and verbatim fidelity), and exact V1 baseline free-prose prompt template (`v1_prompt.txt`) under `agents-plugin-tool/internal/mcp/testdata/prepare_fidelity/` (importing original V1 scenarios if available in local cache at implementation time, or running **both** the committed `v1_prompt.txt` free-prose shape and V2 JSON Selector + Go Verbatim Injector on that identical committed 32-turn fixture set for apples-to-apples comparison). Define offline deterministic command `go -C agents-plugin-tool test ./internal/mcp -run '^TestPrepareFidelityDeterministic$'` and live evaluation command `go -C agents-plugin-tool test -tags=live_prepare_fidelity ./internal/mcp -run '^TestPrepareFidelityLive$'` (`N = 3` trials per available model among `agy.small`/`claude.small`/`codex.small`, requiring 0% prose distortion, 0 early unlocks on `BLOCK`/`REDIRECT`, 0 mode-palette leaks, and V2 median score `>=` V1 median score on every evaluated model; record unavailable models as unverified and require `>= 2` reachable models or escalate to lead).
  - **Rejected:** Relying on untracked `bench-scorecard-v1.json`, an ad-hoc unreviewed V1 prompt, or a single-trial live check.
- **(119) [technical, auto-confirmed]** Author a committed, strictly downstream-neutral Go registry (`agents-plugin-tool/internal/mcp/prepare_catalog.go`, complying with `shipped-surface-boundary.md` with zero repo-specific policies) holding both: (1) `PrepareStepBundle` definitions mapping `step_bundle_id` -> ordered rendered `rule_ids`, step-scoped `unlock_tools`, and optional `flow_overview` (expanded deterministically by Go Verbatim Injector into `rules_verbatim`/`schemas_verbatim` and tracked in `DeliveredSections`/`DeliveredSchemas` with no separate bundle ledger field), and (2) `PrepareKeywordRule` entries separating hint-only `ALLOW` rules (bounded to `<= 8` palette-filtered tools in deterministic fallback) from a small, explicit deterministic `BLOCK` subset restricted strictly to unambiguous shipped-workflow prohibited actions (e.g. mutating `.done/`/`.dropped/` tickets, bypassing required review/sage gates, or native subagent bypasses — never repo-specific branch policies or broad verbs like `"merge"`/`"close"` alone). A deterministic `BLOCK` rule may fire ONLY when its cited `rule_id` is present in the caller's mode-scoped rendered palette and the intent is not negated (e.g. `"do not modify .done tickets"`), naming the matched keyword/rule in `situational_note` (no deterministic `REDIRECT`). Validate all part IDs with `TestPrepareCatalogPartIDsMatchRenderedParts`.
  - **Rejected:** Leaving step bundles/keyword metadata undefined (none exist in `agents-plugin-wsflow/rsrc/` frontmatter), encoding repo-only branch rules in shipped code, or firing `BLOCK` rules outside the caller's palette or on negated intents.
- **(120) [technical, auto-confirmed]** Add additive `DeliveredNotes map[string]string` (`json:"delivered_notes,omitempty"`, keyed `"<layer>:<key>"` -> content hash) plus `PendingRuleIDs` / `PendingTools` to `PrepareLedger` (T0), return an empty `notes: []` array in Phase 1 (including deterministic fallback) so no muted or lead-only notes can leak before Phase 2 builds visibility/freshness/cap logic, define `force_redeliver: true` strictly as clearing `DeliveredSections`/`DeliveredSchemas`/`DeliveredNotes` (and pending queues) without bumping `Epoch`, clearing `UnlockedTools`, or resetting runner history, and keep existing ambient `# Notes` injection byte-for-byte unchanged in `off` and `shadow` modes throughout Ticket 2.
  - **Rejected:** Returning unguarded notes in Phase 1 fallback or conflating `force_redeliver` with full compaction epoch reset.

### Agreed Wire & State Contracts (Ticket 2 Authoritative Sketches; Refines Epic with Additive T0 Fields)

*Note: These sketches are authoritative for Ticket 2 and refine the parent epic `261226-epic-ws-prepare-intent-tool-selector` sketches with T0-additive response/ledger fields (`deferred_rule_ids`, `deferred_tools`, `truncated`, `delivered_notes`, `pending_rule_ids`, `pending_tools`) and `(120)`'s dedup-only `force_redeliver` semantics (parent epic sync tracked as follow-up).*

```json
// Selector structured JSON output (internal small-model -> Go Verbatim Injector)
{
  "intent_status": "ALLOW | BLOCK | REDIRECT",
  "flow_overview": "optional 2-4 line overview on first step of a multi-step flow",
  "current_step": "optional step identifier",
  "rule_ids": ["include-stem-or-part-id"],
  "step_bundle_ids": ["optional-step-bundle-id"],
  "unlock_tools": ["git.merge", "review.marker"],
  "note_keys": ["pref.local-daemon-prompt-reload"],
  "rationale_queries": [{ "query": "...", "paths": ["..."] }],
  "situational_note": "1-3 line intent-specific guidance or block/redirect reason"
}
```

```ts
// Caller-facing ws/prepare MCP tool input/output contract (Tier 0)
declare namespace ws {
  function prepare(args: {
    intent: string;
    step?: string;
    force_redeliver?: boolean;
  }): {
    intent_status: "ALLOW" | "BLOCK" | "REDIRECT";
    unlocked_tools: string[];          // newly unlocked in this turn (empty on BLOCK/REDIRECT)
    active_unlocked_tools: string[];   // cumulative unlocked set in current epoch
    flow_overview?: string;
    situational_note: string;
    rules_verbatim: Array<{ id: string; text: string }>;      // post-pipeline rendered delta only (bounded by 8,192 B response budget)
    schemas_verbatim: Array<{ tool: string; dts: string }>;   // newly unlocked TS signatures delta only (1:1 with unlocked_tools)
    deferred_rule_ids?: string[];                             // selected part/chunk IDs deferred by response byte budget (not marked delivered)
    deferred_tools?: string[];                                // selected tools whose unlock+schema were deferred by response byte budget
    truncated?: boolean;                                      // true when deferred_rule_ids or deferred_tools is non-empty
    notes: Array<{ key: string; layer: string; value: string }>; // empty [] in Phase 1; populated in Phase 2
    rationale?: Array<{ commit: string; summary: string }>;
    epoch: number;
    fallback_mode?: "none" | "deterministic-no-pool" | "deterministic-exhausted";
  };
}
```

```go
// Server-owned per-session ledger shape (authoritative in Go; never script-writable)
type PrepareLedger struct {
    Epoch             int64             `json:"epoch"`
    UpdatedAt         string            `json:"updated_at"`
    UnlockedTools     []string          `json:"unlocked_tools"`
    DeliveredSections map[string]string `json:"delivered_sections"` // part_id -> content_hash
    DeliveredSchemas  map[string]string `json:"delivered_schemas"`  // tool_name -> schema_hash
    DeliveredNotes    map[string]string `json:"delivered_notes,omitempty"`  // "<layer>:<key>" -> content_hash (T0 additive)
    PendingRuleIDs    []string          `json:"pending_rule_ids,omitempty"` // deferred rule/chunk IDs queued for next turn (T0 additive)
    PendingTools      []string          `json:"pending_tools,omitempty"`    // deferred tool unlocks+schemas queued for next turn (T0 additive)
}
```

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

### Governing Manuals & Anchor
- `ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md` (Binding Anchor: truth criterion, stop-condition discipline, Addendum stop (f) 1-retry cap, no pre-digested stale intermediaries; lettered stops (a)/(c)/(d) live in parent epic `261226-epic-ws-prepare-intent-tool-selector` seam 9)
- `ai-docs/manuals/release-compatibility.md` (baseline: `v0.56.2` on `main`; T0 additive tool & nullable `sessions.db` column without schema-version bump; add compat ledger row — verify latest free row at implementation time)
- `ai-docs/manuals/shipped-surface-boundary.md` & `ai-docs/manuals/wsflow-mirroring.md` (downstream-first Selector instructions/tool descriptions, package asset sync)
- `ai-docs/manuals/skill-authoring.md` (no breaking changes to canonical manual/playbook include contracts)
- `ai-docs/manuals/config-settings-ui.md` (un-hiding `prepare.mode` and `prepare.timeout_sec` from `Unimplemented: true` per `(108)=a`: keep `config_registry*.go`, `dashboard-settings-catalog.json`, `dashboard_settings_ui_catalog_test.go`, `config_transfer_audit_test.go`, and `wsi18n` in sync)
- `ai-docs/manuals/performance.md` (bounded caches, no extra resident `ws-mcp` processes beyond 3, bounded `wsrationale` heap & sub-deadline, bounded runner concurrency/eviction)
- `ai-docs/manuals/testing.md` (unified `wstestutil.Wait*`, fake clock / `ShortTimeout*`, no raw sleeps, Windows parity, `exec.locked` heavy-suite discipline)
- **4-root harness-name static guard:** `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go:613`) scans non-test Go across `internal/wsagent`, `internal/mcp`, `internal/wsdashboard`, and `cmd/ws-mcp`. All Ticket 2 code in those four roots MUST stay harness-name-free and route any backend differences through `internal/wsagent/backend_policy.go`.

### Explicit Non-Scope
- Do **not** add progressive-unlock gating to `callToolInternal` (`server_dispatch.go`), shrink Lead/Worker Tier-0 tool visibility, replace the ambient `lead-workflow-manual` with the 500–800w core prompt, or alter existing ambient `# Notes` injection in `off`/`shadow` modes (Ticket 3).
- Do **not** flip `prepare.mode` default away from `"off"` (Ticket 4, Owner-gated), and do **not** advertise `"enforce"` in user-facing `config.list` / `config.tune` / dashboard settings choices before Ticket 3 (`(117)`).
- Do **not** mutate persisted `wsnote` record schemas, add automated session-end note extraction, or implement background Medium-agent curation (`261204-research-werk-cost-efficient-multitier-memory-architecture`).
- Do **not** bump `sessionDBSchemaVersion` (must remain `1`).
- Do **not** opt `ws/prepare` into `drainContext()` in a way that alters existing `drainContext()` waiters (`execjob.go:417-419`, `companion_tools_test.go:1089-1136`).

### Closed Stop Conditions (Inherited from Parent Epic `261226-epic-ws-prepare-intent-tool-selector` Seam 9, Derived from Binding Anchor `260909-research-ws-refoundation-evidence-audit`)
- **Stop (a):** Any required change elevates compatibility above **T0** (e.g. bumping `sessionDBSchemaVersion` or mutating `wsnote` persisted schemas).
- **Stop (c):** V2 Selector fidelity gate fails (any normative prose distortion `> 0%`, any early unlock on `BLOCK`/`REDIRECT`, any mode-palette leak, or median V2 score below paired V1 median baseline per `(118)`).
- **Stop (d):** Non-convergence after 1 retry total across failure stops (at most 1 retry of a failed test/verification/implementation pass for the same root cause; a second failure with the same root cause stops and escalates to the lead, matching the Binding Anchor Addendum stop (f) rule).

## Prior Art

Verified seams on `develop` (`182ffd47e3` / `4e8af78ace`, 2026-12-27):
- **Ticket 1 foundation (`261226-feat-ws-prepare-timeout-and-config-foundation`):** `prepare.mode` (`off|shadow|enforce`), `prepare.timeout_sec` (`30..600`, default `180`), multi-slot `wsconfig.PrepareTierRole = "prepare"`, fixed 5-step `ResolvePrepareChain` (`[prepare:small, prepare:medium, @caller.small, @caller.medium, callerSelf]` with evaluation-time dedup), `RunPrepareFallback` (total chain deadline + `15s` connect/startup cap + `markStarted()` + injectable clock + retry classification), `hostedCallLinger >= 195s` (pending `261226-feat-ws-prepare-timeout-and-config-foundation`).
- **Direct Tier-0 tool registration & budgets:** `internal/mcp/toolsot/*.d.ts` -> `tools_generated.go` (`server_schemas.go:8`, `tools_generated.go:1138`); `tool_catalog_types.go:7-9` (`ToolTierDirect`); `isCodeModeTier0Tool` (`code_mode.go:76-109`); `isDirectTool` (`server_exec_cutover.go:42-59`, active when code mode is off at `server.go:609-617`); `wsagent/builtin.go` (`SupportWSTools:32`, `workerWorkflowTools:68-75`, `ChildSafeWSTools:83`, `AgentWSTools:163-174` appending `ChildSafeWSTools` at `:168`); `internal/mcp/permission_gate.go:74-85`; `code_mode_catalog.go:155-173` (cache key), `:200-279` (`codeModeVisibleTools` iterates `readOnlyTools()`, not `filteredToolsFor`), `:376-386,478` (T1 catalog filtering); `do_tool.go:468-513,652-676` (`StaticCheck`, `preDispatchCheckWithGuard`, `toolCatalog` JS binding); budgets & caps in `tool_catalog_test.go:165,271,297,300-305,405-410` (currently 185 tools: T0=13, T1=49, T2=123), `tool_schema_size_test.go:21` (`1,450 B`), `code_mode_test.go:62,242`, `tool_ratchet_test.go:10-13` (`80 B` T0/T1 brief), `tool_golden_test.go:11-17` (`WS_REGEN_TOOLS_GOLDEN`), `doc_return_shape_test.go:17,51,74` (`WS_REGEN_RETURN_SHAPE_BASELINE`).
- **Manual/playbook render pipeline & visibility predicates:** `internal/wsrsrc/loader.go:480-522` (17 includes in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:4-20` + `command-syntax` at `mcp/command_syntax.go:17-34` appended at `whiteboard_text.go:182-194`, plus tracker/whiteboard/vanilla appends at `whiteboard_text.go:198-250` and tier routing block at `playbook_tools.go:39-49`); `mcp/playbook_render.go:193-489`; `mcp/workflow_manual_render.go:133-225`; `mcp/whiteboard_text.go:149-233` (`applyKnobVariants`); `mcp/playbook_overrides.go:194,277`; `mcp/workflow_manual_mode.go:32-59`; `mcp/hosted_render.go:172,189,300`; `mcp/server_inventory.go:381-752` (`filteredToolsFor:381-508`, `callDiscoveryTools:514-553`, `codeModeDiscoveryTools:557-561`, `sessionToolAccess:566-662`, `whiteboardToolAccess:667-699`, `toolAllowed:724-752`; note `codeModeDiscoveryTools` calls `ensureCodeModeAuthority` at `code_mode_catalog.go:82-121,281-291`).
- **Stateful runner, caller record & backend policy:** `internal/wsagent/ephemeral_pool.go:21-42,102,134,184-210,348-350`; `internal/wsagent/record.go:70-77` (`Record.Backend`, `Model`, `Provider`, `Effort`, read via `RecordByReplyID` at `mcp/meta_client.go:23`, standalone `emptyRecordReader` at `mcp/hosted_render.go:68`); `cmd/ws-mcp/dashboard.go:380,398`; `internal/mcp/dynamic_tier_router.go:50-52,143-165` (`s.ephemeralPool == nil` fallback precedent); `internal/wsagent/backend_policy.go:14-19,257-300`; `internal/wsagent/harness_name_scan_test.go:23-24,613`.
- **`sessions.db` T0 column & compaction hooks:** `sessionDBSchemaVersion = 1` (`mcp/session_db_open.go:22`), DDL (`session_db.go:78-94`, 15 cols ending with `board_sidecar BLOB`), `ensureSessionSidecarColumn` (`session_db_open.go:148,197-250,413,426`), explicit column lists (`session_db_import.go:15-18`, `session_db_keys.go:456-458` `writeMarker`, `session_db_parts.go:315,466`), clone staging (`session_migration_clone.go:62`), tests (`session_db_sidecar_test.go:436-637`, `session_db_open_test.go:196-203`); compaction hooks (`hosted_render.go:230-273`, `wsagent/compaction_restore.go:27-31`, `cmd/ws-mcp/dashboard_runner.go:219,225`, `cmd/ws-mcp/agent_mcp.go:272,281`, `compaction.go:272-343`, `wsagent/compaction.go:452-455`, `workflow_manual.go:576-633`, `agents-plugin-wsflow/skills/lead-revive/SKILL.md:8-11`).
- **Read-time memory (`wsnote` & `wsrationale`):** `wsnote/store.go:18-26,175`, `record.go:37-38`, `repo_store.go:35`, `cache.go:24-42,251-254,266-317` (`ReadPaths`, `WorkerNotesBlock`), `search.go:86-94` (`CompareRecords`), `ambient_bounds.go:8-9` (`6144`/`4096`); `wsrationale/rationale.go:25-26,50-85,192,264-295`, `commits.go:16-22,63-161`, `corpus_cache.go:20-24`, `mcp/server_dispatch_git_worktree.go:144-214`, `mcp/process_env.go:591-596` (`rationaleGitRunner`), `mcp/rationale_cache.go:44-69` (`rationaleCorpusCache`, `rationaleCommitSource`).

## Prior Decisions

- a0a5da4fc9 (2026-12-27, commit): "Fixes the Round 1 Performance Important finding on 261227-bug-rationale-query-spikes-daemon-heap: (8687) keeps ticket reads outside buildSlot, but a build walked the whole board again under it." — bearing: constrains
- 2bc743860c (2026-12-27, commit): "Known red at this commit: TestToolCatalogTiersAndBudget 'full lead' is 209 bytes over 32000. The byte budget is settled after develop 76aefd3609 is merged" — bearing: constrains
- 261226-bug-ws-mcp-pi-token-hardening-and-allowlist (2026-12-27, Result): "The shared ws/do sanitizer masks errors, previews, traces and spill diagnostics. Explicit JavaScript return values and their spill files stay exact (9557)." — bearing: constrains
- 261226-epic-ws-prepare-intent-tool-selector (2026-12-26, Cross-Child Decisions): "Store PrepareLedger in a nullable ADD COLUMN prepare_state on sessions in sessions.db without bumping sessionDBSchemaVersion (T0 against v0.56.2; omitted on PublishCloneStores)" — bearing: supports
- d2e375e23b (2026-12-18, commit): "upgradeSessionSidecarColumn previously began an immediate transaction on every current v1 open even when board_sidecar already existed, turning a read-open into a write-lock acquisition." — bearing: constrains
- f687cd7a38 (2026-12-17, commit): "A fresh unpredictable intent UUID prevents user prose from predicting delimiters." — bearing: supports
- b4891a53c7 (2026-12-17, commit): "Phase 1 permits only the directly owning Lead through the current runner binding. Worker keys must match the token-bound conversation. Display labels and persisted markers cannot grant access." — bearing: constrains
- f039e29e0c (2026-11-20, commit): "Kept Phase 2 runtime-only by reusing existing session, child, and compaction delivery state instead of proposing a new persisted shape." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Touches internal/mcp (toolsot, tools_generated.go, code_mode.go, code_mode_catalog.go, server_exec_cutover.go, server_inventory.go, do_tool.go, config_registry*.go, session_db*.go, session_migration_clone.go, hosted_render.go, compaction.go, workflow_manual*.go, playbook_render.go, whiteboard_text.go, rationale_cache.go, new prepare engine/runner/injector files), internal/wsrsrc/loader.go, internal/wsagent (builtin.go, compaction_restore.go, record.go), internal/wsnote, internal/wsrationale, internal/wsdashboard/assets/dashboard-settings-catalog.json, internal/wsi18n/tables/*.json, cmd/ws-mcp (dashboard_runner.go, agent_mcp.go), and ai-docs/manuals/release-compatibility.md. |
| scope.surface | cross-module | Spans mcp, wsrsrc, wsagent, wsnote, wsrationale, wsdashboard, wsi18n, and cmd/ws-mcp packages plus direct Tier-0 MCP tool surface ws/prepare. |
| scope.new_public_symbol | yes | Adds direct Tier-0 MCP tool ws/prepare, PrepareLedger persisted state type, post-pipeline part capture and mode-scoped palette APIs, and stateful prepare runner/injector entry points. |
| scope.new_type_contract | yes | Introduces ws/prepare MCP wire schema (<=1450 B, brief <=80 B), Selector structured JSON schema, PrepareLedger JSON payload in nullable sessions.db prepare_state column (T0, sessionDBSchemaVersion=1), and deterministic fallback_mode contract. |
| scope.test_surface | new-files | Extends tool_catalog_test.go, tool_schema_size_test.go, tool_golden_test.go, doc_return_shape_test.go, dashboard_settings_ui_catalog_test.go, config_transfer_audit_test.go, session_db_open_test.go, and adds new tests for ws/prepare off-gating, v0.56.2 15-column backward-compat writer, atomic RMW and compaction resets, mode-palette isolation, verbatim injector, dual deterministic fallback, V2 fidelity gate, wsnote freshness/caps, and wsrationale bounds. |
| complexity.reuse_points | confirmed | Reuses Ticket 1 ResolvePrepareChain/RunPrepareFallback/PrepareTierRole (pending 261226-feat-ws-prepare-timeout-and-config-foundation), toolsot codegen, board_sidecar v1 nullable column migration pattern (session_db_open.go:197-250), wsrsrc loader and workflow_manual render pipeline, wsagent.Record (record.go:70-77), wsnote ReadPaths/CompareRecords/ambient bounds, and Server shared rationaleGitRunner/rationaleCommitSource/rationaleCorpusCache. |
| complexity.side_effect_risk | moderate | Modifies shared tools/list and codeModeVisibleTools filtering, sessions.db schema/open/clone paths, compaction reset hooks (hosted restore, handleCompact, workflow_manual), manual/playbook render plumbing, and settings catalog visibility for prepare.*. |
| risk.correctness | high | Must keep legacy off-mode sessions and workflow_manual output byte-for-byte unchanged, gate ws/prepare across filteredToolsFor, codeModeVisibleTools, catalog cache key, and ws/do bindings, avoid read-open write locks on sessions.db v1 open (d2e375e23b), enforce atomic RMW and exact compaction-only resets, guarantee 0% normative prose distortion and 0 early unlocks on BLOCK/REDIRECT, and enforce wsnote freshness/visibility and wsrationale exclusivity/timeout bounds. |
| risk.fit | moderate | Must respect TestCommonCodeHasNoHarnessNameBranch across all 4 roots, code_mode_catalog cache key and ensureCodeModeAuthority semantics, config-settings-ui.md sync surfaces, and T0/T1/T2 tool catalog and schema byte budgets. |
| risk.test | high | Requires updating exact tool-count/golden/return-shape/settings-catalog tests, adding v0.56.2 backward-compat DB writer and concurrent RMW/compaction tests, mode-palette isolation tests, fake-clock/ShortTimeout* rationale timeout tests, and automated V2 Selector fidelity gate against small models. |
| risk.security_or_contract | high | T0 compatibility ceiling against v0.56.2 (sessionDBSchemaVersion stays 1, zero wsnote schema mutations), strict BLOCK/REDIRECT unlock_tools=[] server gate, worker ExposeToWorkers and muted-note isolation, and parent epic seam 9 Stops (a) and (c). |

## Phases

### Phase 1: Direct Tier-0 `ws/prepare` Tool, Mode-Scoped Palette, Verbatim Injector, Stateful Runner, `sessions.db` Ledger & Shadow Mode

#### 1. Direct Tier-0 `ws/prepare` Registration, Off-Mode Gating & Un-Hiding `prepare.*` (`(108)=a`)

- Add `ws/prepare` schema in `internal/mcp/toolsot/` matching the exact caller-facing contract in `## Decisions` (`intent`, optional `step`, optional `force_redeliver`), keeping wire schema `<= 1,450 B` and brief `<= 80 B`, and regenerate `tools_generated.go`, `tools_golden.json`, and the return-shape baseline.
- Wire `ws/prepare` through:
  - `isCodeModeTier0Tool` (`internal/mcp/code_mode.go:76-109`, explicit case required)
  - `isDirectTool` (`internal/mcp/server_exec_cutover.go:42-59`, active when code mode is off at `server.go:609-617`)
  - `wsagent/builtin.go` (`ChildSafeWSTools`, `AgentWSTools`, `workerWorkflowTools`) so read-only and write agents can invoke `ws/prepare` without hitting `internal/mcp/permission_gate.go:74-85`.
  - Capability-gate `ws/prepare` out of `tools/list` (`filteredToolsFor`), `codeModeVisibleTools` (`code_mode_catalog.go:200-279`, updating the catalog cache key at `:155-173` to reflect `prepare.mode`), and `ws/do` script binding (`do_tool.go:652-676`) when `prepare.mode == "off"`, and return a clean zero-side-effect `prepare_disabled` error if invoked directly while `off` (`(108)=a`).
- Flip `prepare.mode` and `prepare.timeout_sec` from `Unimplemented: true` (`surface: "unimplemented"`) to normal user-discoverable settings (`config_registry*.go`, `dashboard-settings-catalog.json`, `dashboard_settings_ui_catalog_test.go`, `config_transfer_audit_test.go`, `wsi18n` per `config-settings-ui.md`; pending `261226-feat-ws-prepare-timeout-and-config-foundation`), exposing **only `"off"` and `"shadow"`** in user-facing discovery and dashboard selectable choices during Ticket 2 (`(117)`). Direct `config.tune` / `config.set` writes of `"enforce"` stay accepted with a visible `"prepare.mode=enforce is not enforced yet; running in shadow mode"` warning; when `"enforce"` is stored, the dashboard renders the stored value as read-only/legacy with that hint, and `ws/prepare` runs as `shadow` with the diagnostic in `situational_note`.
- Update `TestToolCatalogTiersAndBudget` (`tool_catalog_test.go:271,297,300-305`) for the new T0 direct tool while asserting code-mode T1 catalog budgets (`13,800 B` / `8,100 B`) remain `0 B` delta and unfiltered std/full budgets (`24,000 B` / `32,000 B`) remain `0 B` delta while `off` and within cap when active; record the T0 additive tool entry in `ai-docs/manuals/release-compatibility.md` (next free row at implementation time; row `122` as of `4e8af78ace`).

#### 2. Post-Pipeline Part Capture, Chunking, Step-Bundle / Keyword Catalog & Session-Mode-Scoped Palette (`(111)=ok`, `(116)`, `(119)`)

- Extend the manual/playbook load & render pipeline (`internal/wsrsrc/loader.go`, `mcp/playbook_render.go`, `mcp/workflow_manual_render.go`, `mcp/workflow_manual_mode.go`, `mcp/whiteboard_text.go`, `mcp/playbook_overrides.go`, `mcp/playbook_tools.go`) to capture post-pipeline rendered verbatim text per part ID (all 17 `lead-workflow-manual/lead-workflow-manual.md` includes + `command-syntax`/tracker/whiteboard/vanilla appends at `whiteboard_text.go:182-250` + tier routing block at `playbook_tools.go:39-49` + workflow playbooks, respecting vanilla's own part list at `workflow_manual_mode.go:32`) without altering legacy `workflow_manual` output byte-for-byte. Split large playbooks into section-level addressable part IDs (`<playbook>#<section-slug>`), and recursively split **any** rendered part (playbook section or non-playbook part) exceeding `<= 5,120 B` at paragraph or list-item boundaries into ordered verbatim chunks (`<part-id>.1`, `<part-id>.2`, ...) so every individual rendered chunk fits inside the `8,192 B` reply budget with room for the envelope and schemas (`(116)`).
- Author a committed, strictly downstream-neutral Go registry at `agents-plugin-tool/internal/mcp/prepare_catalog.go` (`(119)`, zero repo-specific policies per `shipped-surface-boundary.md`) holding:
  - `PrepareStepBundle` entries mapping `step_bundle_id` -> ordered rendered `rule_ids` (or chunk IDs), step-scoped `unlock_tools`, and optional `flow_overview`.
  - `PrepareKeywordRule` entries mapping explicit operational keywords/patterns -> candidate `rule_ids`/`step_bundle_ids` (hint-only `ALLOW` rules) plus a small, explicit deterministic `BLOCK` subset restricted strictly to unambiguous shipped-workflow prohibited actions (e.g. mutating `.done/`/`.dropped/` tickets, bypassing required review/sage gates, native subagent bypasses — never repo-specific branch policies or broad verbs like `"merge"`/`"close"` alone), gated on the cited `rule_id` being present in the caller's rendered palette and guarded against negated intents.
  - Verify all catalog part IDs against actual post-pipeline rendered part IDs in `TestPrepareCatalogPartIDsMatchRenderedParts`, and assert every rendered part/chunk across every mode fits `<= 5,120 B` in `TestPrepareAllRenderedPartsFitBudget`.
- Build a session-mode-scoped palette builder that computes:
  - **Rule palette:** strictly the part IDs and step bundles whose constituent parts actually rendered for the calling session's mode (`wsflow` vs `vanilla`), host shape, knobs, and overrides.
  - **Tool palette:** derived from `codeModeDiscoveryTools` (`server_inventory.go:557-561`) via a non-mutating inspection path that evaluates the same capability flags (`codeModeCapabilityKeys`) without unintended `ensureCodeModeAuthority` (`code_mode_catalog.go:82-121,281-291`) side effects on unprepared keys, paired with exact verbatim TypeScript declarations from the server's tool catalog.
- Ensure a `vanilla` or `read-only` or chat-only session's Selector prompt contains **zero** rules or tools outside its resolved palette (verified by mode-palette isolation tests).

#### 3. Dedicated `(session_key, compaction_epoch)` Stateful Runner, 5-Step Fallback & Go Verbatim Injector (`(109)=a`, `(113)=a`, `(116)`, `(119)`, `(120)`)

- Implement a dedicated bounded stateful Selector runner keyed by `(session_key, compaction_epoch)` (with bounded LRU/idle eviction per `performance.md`, never sharing `EphemeralPool` `BoundedRotation` slots across sessions).
- Pass the calling session's `wsconfig.TierContext` and optional `callerSelf` (`(backend, provider, model, effort)` from hosted `wsagent.Record`, or nil for external non-hosted sessions) to Ticket 1's `ResolvePrepareChain` (fixed 5-step `[prepare:small, prepare:medium, @caller.small, @caller.medium, callerSelf]` with evaluation-time dedup) and invoke Ticket 1's `RunPrepareFallback` (`180s` default total chain budget, `15s` connect/startup cap + `markStarted()` on first turn-activity/prompt-accepted event, caller `context.Canceled` propagation, no `drainContext()` opt-in so `hostedCallLinger >= 195s` preserves in-flight reload survival).
- Implement deterministic high-risk keyword pre-tagging driven by `prepare_catalog.go` (`(119)`, zero `wsnote` persistence changes) supplying candidate `rule_ids` / `step_bundle_ids` hints to the Selector input.
- Implement strict JSON parsing + single local schema-repair retry on malformed Selector output before triggering `RunPrepareFallback` retry classification.
- Implement the Go Verbatim Injector:
  - Expand Selector `step_bundle_ids` via `prepare_catalog.go` into constituent `rule_ids` and step-scoped `unlock_tools` (and optional `flow_overview`).
  - Enforce deterministic server gate: if `intent_status == "BLOCK"` or `"REDIRECT"`, force `unlock_tools = []` before touching the ledger.
  - Intersect expanded `rule_ids` and `unlock_tools` against the session's resolved palette (rejecting/stripping any out-of-palette hallucination).
  - Deduplicate against `PrepareLedger.DeliveredSections` (content hash) and `PrepareLedger.DeliveredSchemas` (schema hash) so only unseen or changed deltas are emitted in `rules_verbatim` and `schemas_verbatim`. When `force_redeliver: true`, clear `DeliveredSections`, `DeliveredSchemas`, `DeliveredNotes`, `PendingRuleIDs`, and `PendingTools` prior to emission **without** bumping `Epoch`, clearing `UnlockedTools`, or resetting runner history (`(120)`).
  - **Response byte budget, priority order & deferred follow-up (`(116)`):** cap total **JSON-encoded** `ws/prepare` reply body at `8,192 B` (safely below ~10 KB host truncation at `playbook_tools.go`). Expand any selected chunked parent `<part-id>` to all its ordered chunks `.1`, `.2`, .... Emit in strict priority order: (1) fixed reply envelope, (2) reserve room for at least one rule chunk whenever rules are selected or pending so large schema sets cannot starve governing rules, (3) `schemas_verbatim` paired 1:1 with `unlocked_tools` (deferring extra/over-budget tool unlocks+schemas together into `deferred_tools` / `PrepareLedger.PendingTools`; **never** draining `PendingTools` on `BLOCK`/`REDIRECT` turns, and re-intersecting `PendingTools` against the caller's current palette before draining on a later `ALLOW` turn), (4) `rules_verbatim` (draining `PrepareLedger.PendingRuleIDs` and exact deferred part IDs matched from `intent`/`step` first, then newly selected parts; recording ONLY actually emitted parts in `DeliveredSections` and queuing unemitted IDs in `deferred_rule_ids` / `PrepareLedger.PendingRuleIDs`), (5) `notes` (Phase 2), (6) `rationale` (Phase 2). Set `truncated: true` whenever `deferred_rule_ids` or `deferred_tools` is non-empty.
  - **Phase 1 `notes` boundary (`(120)`):** return an empty `notes: []` array in Phase 1 (both Selector and deterministic fallback paths) so muted or lead-only notes cannot leak before Phase 2 wires visibility, freshness, and byte caps.
  - **Dual deterministic fallback (`(109)=a`, `(119)`):** when `s.ephemeralPool == nil` (`fallback_mode: "deterministic-no-pool"`) OR when `RunPrepareFallback` exhausts all resolved LLM candidates / chain budget (`fallback_mode: "deterministic-exhausted"`), run `prepare_catalog.go`'s keyword pre-tagger + intent token matcher against the caller's mode-scoped palette:
    - Explicit deterministic `BLOCK` keyword match (small shipped-workflow prohibited-action subset only, firing ONLY when its cited `rule_id` is in the caller's rendered palette and the intent is not negated) -> `intent_status: "BLOCK"`, `unlock_tools: []`, naming the matched keyword and rule ID in `situational_note`.
    - Otherwise -> `intent_status: "ALLOW"` (deterministic fallback never emits `REDIRECT`), returning matching verbatim rule parts (within the `8,192 B` response cap) and a conservative palette-filtered tool subset capped at `<= 8` tools (and `notes: []` in Phase 1; visible matching notes added in Phase 2).
- In `shadow` mode (`prepare.mode == "shadow"`, or pre-stored `"enforce"` with visible `"not enforced yet"` diagnostic per `(117)`), run the full `ws/prepare` pipeline, persist `PrepareLedger`, and return the complete response contract while leaving `callToolInternal` enforcement and existing ambient manual/`# Notes` injection untouched.

#### 4. `sessions.db` T0 `prepare_state` Column & Multi-Hook Compaction Reset (`(110)=ok`)

- Add nullable `prepare_state BLOB` (or `TEXT`) column to `sessions` in `sessions.db` **without bumping `sessionDBSchemaVersion`** (`1`), mirroring `board_sidecar` (`session_db_open.go:148,197-250,413,426`, fresh DDL `session_db.go:78-94`, `session_db_import.go:15-18`, explicit column lists in `session_db_parts.go:315,466`) and checking column existence before `BEGIN IMMEDIATE` so current v1 read-opens do not acquire write locks (`d2e375e23b`).
- Implement atomic read-modify-write `PrepareLedger` load/update/reset transactions under `db.mu` (`BeginTx`), ensuring concurrent calls cannot race `Epoch` increments or map updates.
- Wire clone & compaction reset semantics (`(110)=ok`):
  - Omit `prepare_state` on `PublishCloneStores` (`session_migration_clone.go:62`) so cloned conversations start with a fresh ledger (`NULL`).
  - Reset on `RenderHostedRestoreBundle` (`hosted_render.go:230-273`; invoked by lead and worker hooks at `cmd/ws-mcp/dashboard_runner.go:219,225`, `cmd/ws-mcp/agent_mcp.go:272,281`) gated on `cause == "compaction"` and deduplicated across send retries by plumbing the pending restore identity/marker from `conv.compactNote` (`wsagent/compaction_restore.go:27-31`) (never wiping on `cause == "restart"`).
  - Reset resolved **target** session key on `handleCompact` (`compaction.go:272-343`) when `out.Status` is `"queued"` or `"pending"` (adding/returning resolved target session key since `wsagent.CompactResult` at `wsagent/compaction.go:452-455` currently carries only `Status` and `Reason`).
  - Reset on external lead-revive (`handleWorkflowManual` at `workflow_manual.go:631-633` / `handleWorkflowState` at `:576-623`). (Note: `ws/prepare(force_redeliver: true)` clears `DeliveredSections`/`DeliveredSchemas`/`DeliveredNotes` without bumping `Epoch`, clearing `UnlockedTools`, or resetting runner history per `(120)`.)

#### 5. Phase 1 Verification & Automated V2 Selector Fidelity Gate

1. **Tool schema, catalog budget, golden, settings-UI un-hide, and static guards:**
   - `go -C agents-plugin-tool test ./internal/mcp -run 'TestToolCatalogTiersAndBudget|TestListedToolSchemasFitByteCap|TestAllToolSchemasFitByteCapRatchet|TestToolBriefByteCapRatchet|TestToolsGolden|TestDocReturnShape'`
   - `go -C agents-plugin-tool test ./internal/mcp ./internal/wspackage -run 'Settings|Manifest|TransferPortabilityInventoryAudit|UnimplementedConfigKeysHiddenFromDiscoveryButWritable'`
   - `go -C agents-plugin-tool test ./internal/wsi18n`
   - `go -C agents-plugin-tool test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`
   - Off-mode visibility & `enforce` guard tests proving: `ws/prepare` is absent from `tools/list`, `codeModeVisibleTools`, and `ws/do` bindings when `prepare.mode == "off"`; direct calls while `off` return `prepare_disabled` with zero side effects; discovery/dashboard settings list only `off`/`shadow`; direct `config.tune` write of `enforce` is accepted with the `"not enforced yet"` warning; dashboard renders pre-stored `enforce` as read-only/legacy with that hint; and `ws/prepare` runs as `shadow` with the diagnostic (`(117)`).
2. **`sessions.db` T0 forward & backward compatibility + compaction reset tests:**
   - Forward upgrade test (mirroring `TestSessionDBSidecarUpgradePreColumnV1` at `session_db_sidecar_test.go:436-637`) + updated fresh-schema column count tests (`session_db_open_test.go:196-203`), plus read-open lock-avoidance test (`d2e375e23b`).
   - **New backward-compat writer & open-classifier test:** open a DB containing `prepare_state` through `v0.56.2`'s open-time schema classifier AND execute frozen `v0.56.2` 15-column INSERT/UPDATE/SELECT statements, proving zero errors and untouched `prepare_state` preservation.
   - Atomic concurrent RMW transaction tests, clone-omission test, `cause == "compaction"` vs `"restart"` & retry-dedupe tests, `handleCompact` descendant-target test, `workflow_manual` revive reset test, and `force_redeliver: true` dedup-bypass test (proving `Epoch`, `UnlockedTools`, and runner history stay intact while `Delivered*` maps clear).
3. **Mode-scoped palette, step-bundle catalog, response-budgeting, verbatim injector, 5-step runner, and deterministic fallback tests:**
   - Byte-for-byte identity test proving legacy `workflow_manual` output is unchanged by part-capture plumbing.
   - `TestPrepareCatalogPartIDsMatchRenderedParts` asserting every `rule_id` in `prepare_catalog.go` resolves to an actual rendered part ID or chunked parent ID (`(119)`, `(116)`), and `TestPrepareAllRenderedPartsFitBudget` asserting every rendered part/chunk across every mode (`wsflow`/`vanilla`, Lead/Worker) fits `<= 5,120 B` inside the `8,192 B` JSON-encoded reply budget (`(116)`).
   - Mode-palette isolation tests (`wsflow` vs `vanilla`, Lead vs Worker, `read-only` vs `workdir-write`, whiteboard off vs on) proving out-of-palette tools/rules are never exposed or unlocked.
   - Over-budget selection & deferred-drain tests (`(116)`) proving: a multi-part/large-playbook selection stays within the `8,192 B` JSON-encoded cap while reserving room for at least one rule chunk, parent `<part-id>` selection expands to ordered chunks `.1`/`.2`, unemitted tools+schemas defer together in `deferred_tools`/`PendingTools` and unemitted parts in `deferred_rule_ids`/`PendingRuleIDs` (marking only emitted items delivered), `truncated: true` is set, deferred items drain reliably on a follow-up `ALLOW` turn (re-checked against current palette), and a `BLOCK`/`REDIRECT` turn following a deferred-tool turn NEVER drains `PendingTools` (`unlocked_tools: []`).
   - Verbatim injector & runner unit tests proving `BLOCK`/`REDIRECT` => `unlock_tools=[]`, step-delta deduplication across turns, hash-change redelivery, Phase 1 `notes: []` invariant (`(120)`), hosted `callerSelf` propagation into the 5-step chain (and nil-safe omission for external sessions), and both `deterministic-no-pool` and `deterministic-exhausted` fallbacks (including narrow palette-gated `BLOCK` keyword naming, negated-intent non-blocking tests like `"do not modify .done tickets"`, and hint-only `ALLOW` `<= 8` tools, per `(109)=a`, `(119)`).
4. **Automated V2 Selector fidelity gate (Epic seam 9 Stop Condition (c), `(118)`):**
   - Commit the reproducible 32-turn scenario fixture suite, fixed 40-point rubric (`rubric.json`), and exact V1 baseline free-prose prompt template (`v1_prompt.txt`) under `agents-plugin-tool/internal/mcp/testdata/prepare_fidelity/` (importing original V1 scenarios if available in local cache at implementation time, or running paired `v1_prompt.txt` vs V2 JSON Selector prompt shapes on the same committed fixture set).
   - Offline deterministic gate: `go -C agents-plugin-tool test ./internal/mcp -run '^TestPrepareFidelityDeterministic$'` verifying **0% normative prose distortion**, **0 early unlocks** on `BLOCK`/`REDIRECT`, **0 mode-palette leaks**, and accurate step-delta delivery.
   - Live small-model gate: `go -C agents-plugin-tool test -tags=live_prepare_fidelity ./internal/mcp -run '^TestPrepareFidelityLive$'` running `N = 3` trials per available model (`agy.small`, `claude.small`, `codex.small`), verifying 0% prose distortion, 0 early unlocks, 0 palette leaks, and V2 median score `>=` paired V1 median score for every evaluated model (recording unavailable models as unverified; requiring `>= 2` reachable models or escalating to lead).

---

### Phase 2: Read-Time `# Notes` & Bounded `ws/rationale.query` Absorption

*Sequentially dependent on Phase 1's landed Selector JSON contract, keyword pre-tagger, Go Verbatim Injector, and `ws/prepare` handler.*

#### 1. Read-Time `# Notes` Selection (`wsnote`) (`(111)=ok`, `(120)`)

- Supply compact visible note index metadata (key, layer, priority, short summary/tags — strictly filtered by `Visible == true` and, for non-lead workers, `ExposeToWorkers == true`) plus keyword pre-tagger matches to the Selector input (and wire authorized visible note matching into the deterministic fallback path as well).
- Read notes cleanly across `machine`, `worktree`, `repo`, and `clone` layers via `wsnote.ReadPaths` + fresh load/mtime check (never unfiltered `note.query`, which returns muted notes; guarding against `wsnote.Cache` nil panic and non-repo stale cache).
- When the Selector (or deterministic fallback) selects `note_keys`, resolve only authorized visible records in Go, rank via `wsnote.CompareRecords` (priority desc, written_at desc, key asc; machine layer prioritized matching ambient rules), enforce lead `6,144 B` / worker `4,096 B` byte caps (and respect the overall `ws/prepare` response cap), deduplicate already-delivered unchanged notes within the current epoch via `PrepareLedger.DeliveredNotes` (`"<layer>:<key>"` -> content hash, cleared on `force_redeliver: true` or compaction reset per `(120)`), and return them verbatim in `notes`.
- Make zero mutations to persisted `wsnote` record formats, keep manual `ws/note.write` unchanged (`(82)=a`, `(88)=ok`), and keep existing ambient `# Notes` injection byte-for-byte unchanged in `off` and `shadow` modes throughout Ticket 2 (`(120)`).

#### 2. Bounded `ws/rationale.query` Delegation (`wsrationale`) (`(111)=ok`)

- Execute `wsrationale.Query` **only** when the Selector explicitly emits non-empty `rationale_queries` (never speculatively on every `ws/prepare` call, honoring `261227-bug-rationale-query-spikes-daemon-heap`).
- Reuse `Server`'s shared `rationaleGitRunner()`, `rationaleCommitSource`, and `rationaleCorpusCache` (`mcp/process_env.go:591-596`, `mcp/rationale_cache.go:44-69`, handling nil `rationaleCorpusCache()` cleanly on daemon-hosted servers without an injected cache and matching `server_dispatch_git_worktree.go:197-204` non-`site`/`pickaxe` cache attachment) — never constructing ad-hoc per-call `CorpusCache` instances.
- Validate and sanitize each Selector `rationale_queries` entry before dispatch:
  - Enforce mutual exclusivity of `paths`, `site`, and `pickaxe` (`wsrationale/rationale.go:265-277`), dropping/sanitizing conflicting fields rather than failing the whole `ws/prepare` turn.
  - Cap at `<= 2` queries per turn, clamp thread limit (`<= 6` per query), cap combined `rationale` response payload at `<= 4,096 B` compact summaries.
  - Wrap each rationale query in a bounded sub-context deadline (`8s` default, bounded by remaining 180s chain budget) so cold corpus-cache builds or lock waits degrade gracefully (omitting rationale with a diagnostic note rather than failing `ws/prepare`).

#### 3. Phase 2 Verification Gate

1. **`wsnote` visibility, worker-isolation, freshness, and byte-cap tests:**
   - Verify muted notes (`Visible: false`) are NEVER exposed to Selector input or returned in `notes`.
   - Verify non-lead workers NEVER receive notes with `ExposeToWorkers: false`.
   - Verify out-of-process note edits are observed fresh (no stale `wsnote.Cache` miss, no nil-`*Cache` panic), `CompareRecords` ordering & byte caps (`6,144 B` / `4,096 B`) hold, and persisted `wsnote` files remain byte-for-byte unchanged (`ws/note.write` untouched).
2. **`wsrationale` bounds, cache reuse, mutual-exclusivity, and timeout tests:**
   - Verify `wsrationale.Query` is NOT called when `rationale_queries` is empty.
   - Verify `Server`'s shared `rationaleCorpusCache` is reused (no ad-hoc cache allocation), invalid/conflicting `paths`+`site`+`pickaxe` queries are sanitized cleanly, query count (`<= 2`) and response bytes (`<= 4,096 B`) are enforced, and an `8s` (fake-clock / `ShortTimeout*`) rationale timeout degrades gracefully without failing `ws/prepare`.
3. **Full package & static-guard regression pass:**
   - `go -C agents-plugin-tool test ./internal/mcp ./internal/wsnote ./internal/wsrationale -run 'Prepare|Note|Rationale'`
   - `go -C agents-plugin-tool test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`
