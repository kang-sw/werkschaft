---
title: "ws/prepare 선택적 활성 런타임 · 서버 단계적 해금 게이트 · 역할별 Tier-0 · 프로액티브 코어 프롬프트"
parent: 261226-epic-ws-prepare-intent-tool-selector
blocked-by: 261227-feat-ws-prepare-engine-and-read-time-memory
related:
  261227-feat-ws-prepare-engine-and-read-time-memory: prerequisite (lands Tier-0 ws/prepare tool, mode-scoped palette, post-pipeline part capture, stateful 5-step runner, Go Verbatim Injector, sessions.db PrepareLedger, shadow mode, and Phase 2 read-time # Notes and wsrationale)
  261226-feat-ws-prepare-timeout-and-config-foundation: prerequisite-transitive (lands verified 180s harness timeouts, prepare.mode and prepare.timeout_sec keys, multi-slot PrepareTierRole, and 5-step fallback helpers)
  260909-research-ws-refoundation-evidence-audit: binding-anchor (truth criterion, stop-condition discipline, no pre-digested stale intermediaries, qualitative before/after evidence gate; lettered stops (a)/(d) defined in parent epic seam 9)
  260702-bug-lead-manual-sections-thin: regression-guard (preserve workflow_manual lead-gating, non-empty manual structure, and user-preferences slot on both legacy and active paths)
  260708-research-lead-revive-low-salience: regression-guard (preserve structurally enforced post-compaction restore and lead-revive invariant line on both legacy and active paths)
---

# `ws/prepare` Opt-In Active Runtime — Server Progressive Unlock Gate, Role-Scoped Tier-0 Surface & 500–800w Proactive Core Prompt

## Background

Epic `261226-epic-ws-prepare-intent-tool-selector` replaces ~70 KB of static ambient workflow prose (~6,760 words across 18 `lead-workflow-manual` files), ~70+ ambient workflow tools, and bulk `# Notes` dumps with an intent-driven `ws/prepare` Selector + Go Verbatim Injector paired with a static role-scoped Tier-0 surface and a 500–800 word proactive-invariant core prompt.

Child Ticket 1 (`261226-feat-ws-prepare-timeout-and-config-foundation`) verifies 180s blocking MCP calls across all four harnesses and establishes `prepare.mode`, `prepare.timeout_sec`, multi-slot `PrepareTierRole`, and the 5-step fallback helpers. Child Ticket 2 (`261227-feat-ws-prepare-engine-and-read-time-memory`) builds the complete non-blocking `ws/prepare` engine, mode-scoped palette, `sessions.db` `PrepareLedger`, opt-in `shadow` mode, and read-time `# Notes` / bounded `wsrationale` absorption — while leaving `callToolInternal` enforcement, ambient tool visibility, the full `lead-workflow-manual`, and ambient `# Notes` untouched.

This ticket is **Child Ticket 3 of 4** under `261226-epic-ws-prepare-intent-tool-selector` (**2 sequential phases**, prerequisite: `261227-feat-ws-prepare-engine-and-read-time-memory`, compat: **T0 opt-in**). It turns `ws/prepare` from a `shadow` observer into an opt-in active runtime while keeping `prepare.mode = "off"` as the byte-for-byte untouched default until Owner-gated Ticket 4:

- **Phase 1** adds the server-side progressive-unlock gate in `callToolInternal` (covering direct dispatch, `ws/do` preflight + runtime, and `ws/call`), settles migration grace / `warn` behavior (`(85)=a` opinion), un-hides `"enforce"` (and `"warn"` if confirmed) in user-facing settings discovery/dashboard (replacing Ticket 2 `(117)`'s temporary shadow-only restriction), and narrows initial exposed Tier-0 tools across all three tool-visibility surfaces (`internal/mcp`, `internal/wsagent/builtin.go`, and backend `DirectTools`) without narrowing `WS_MCP_ALLOWED_TOOLS` or mutating `tools/list` mid-session.
- **Phase 2** builds sequentially on Phase 1's active enforcement and Tier-0 surface to deliver the 500–800 word proactive-invariant + query-trigger core prompt, complete daemon event-time injection seams (including `review_watermark_sweep` self-contained triggers), narrow active-mode ambient `# Notes` (with session-scoped Worker Notes wiring), and preserve `off`-mode byte parity and `260702`/`260708` regression guards.

## Decisions

Inherited Owner-confirmed decisions from Epic `261226-epic-ws-prepare-intent-tool-selector` (`(75)`–`(81)`, `(85)`–`(87)`, `(90)`) and Ticket 2 (`(108)`, `(117)`):

1. **500–800w Proactive-Invariant Core + Event-Time Injection + On-Demand Flows — `(75)=a` (confirmed 2026-12-26):**
   - Always-present prompt under active mode is bounded to a 500–800 word proactive-invariant and query-trigger index (prohibitions and lookup triggers that cannot be remembered retroactively).
   - Event-driven rules (compaction restore, review watermark sweeps, mail wakeups, refusal/error hints) are delivered by the daemon only when the triggering event fires.
   - Procedural flows and the ~70+ workflow tool catalog remain behind `ws/prepare`.
2. **Static `tools/list` & `<tool-catalog>` Across Entire Session — `(76)=a`, `(87)=ok` (confirmed 2026-12-26):**
   - `tools/list` and the system-prompt `<tool-catalog>` stay static for the entire session (zero mid-session mutation so prefix prompt caches are never invalidated); newly unlocked tool signatures and verbatim rules continue to arrive strictly inside `ws/prepare` responses.
3. **Role-Scoped Tier-0 Surface Baseline — `(77)=a`, `(80)=a` (confirmed 2026-12-26):**
   - **Lead Tier 0:** `ws/prepare` + `ws/do` (no direct file inspection/editing tools exposed to Lead; exact `exec`/`compact`/`doc` edge handling settled via `(123)`).
   - **Medium+ Worker Tier 0:** `ws/prepare` + `ws/do` + basic file tools (`fs_read`, `fs_edit`, `fs_write`, `fs_grep`, `fs_list`, `fs_glob`, `code_symbols`).
   - All remaining ~70+ workflow/orchestration/exec/Git/ticket/spawn/whiteboard tools are gated behind `ws/prepare` (`small`/read-only/sidecar profile policy settled via `(124)`).
4. **Server-Side Progressive Unlock in `callToolInternal` — `(79)=a` (confirmed 2026-12-26):**
   - Enforce progressive unlock pre-handler in Go inside the unified dispatch gate (`callToolInternal` in `internal/mcp/server_dispatch.go`), covering direct dispatch, `ws/do` preflight + runtime, and `ws/call`.
   - Under hard `enforce`, un-prepared tool calls fail closed pre-handler with zero side effects and an actionable hint instructing the caller to call `ws/prepare`.
   - **Rejected:** Prompt-only compliance without server gating; enforcing via script-writable `ws.local` state.
5. **Opt-In Default `off` & Settings Rollout Handoff from Ticket 2 — `(85)=a`, `(90)=a`, `(108)=a`, `(117)` (confirmed 2026-12-26/27):**
   - `prepare.mode` remains `"off"` by default throughout Ticket 3 (default-on promotion is Owner-gated in Ticket 4 after Binding Anchor before/after evidence).
   - Because Ticket 3 Phase 1 implements real runtime enforcement, Phase 1 promotes `"enforce"` (and `"warn"` if confirmed in `(122)`) into user-facing `config.list` / `config.tune` discovery and dashboard settings choices, removing Ticket 2 `(117)`'s temporary `"not enforced yet; running in shadow mode"` warning.
6. **Compatibility Tier Classification (Baseline `v0.56.2` on `main`):**
   - **Tier: T0 opt-in (transparent while `prepare.mode == "off"`).** Legacy `off` sessions preserve byte-for-byte identical `tools/list`, `<tool-catalog>`, `workflow_manual` output, ambient `# Notes`, and dispatch behavior against `v0.56.2`. Any additive `prepare.mode` enum value (e.g. `"warn"` if confirmed in `(122)`) stays string-serialized inside `Config.Overrides` (T0). Elevating above T0 trips parent epic seam 9 Stop (a). Because Ticket 3 is pure T0 opt-in (never T3), it can land cleanly in any `v0.57.x` patch release without delaying `v0.57.0`.
7. **Ticket 3 Freeze in `todo/` During `v0.57.0` & `shadow` Evaluation Gate — `(131)=b` (confirmed 2026-12-27):**
   - Keep Ticket 3 intentionally frozen/parked in `todo/` (do **not** promote to `ready/` yet) during the `v0.57.0` cycle so `v0.57.0` ships on schedule with Child Tickets 1 and 2 only.
   - Once Tickets 1 and 2 land, run real-world `shadow`-mode performance and accuracy evaluation of `ws/prepare`, then unfreeze `(121)`–`(130)` and coordinate Ticket 3's start timing (eligible for a `v0.57.x` patch release as T0 opt-in).
   - **Rejected:** Promoting Ticket 3 to `ready/` immediately before `shadow`-mode evaluation (`(131)` option a).

## Open Decision Queue

Last ID: (131)

*Status: Held/frozen in `todo/` per Owner `(131)=b` (2026-12-27) pending Tickets 1–2 landing and `shadow`-mode `ws/prepare` performance evaluation.*

- (121) [open] [announced] Ticket 3 placement (`ai-docs/tickets/todo/261227-feat-ws-prepare-progressive-unlock-and-proactive-core.md`, 2-phase `feat`, `parent: 261226-epic-ws-prepare-intent-tool-selector`, `blocked-by: 261227-feat-ws-prepare-engine-and-read-time-memory`, compat T0 opt-in) and parent Epic wire/ledger/`force_redeliver` sketch sync from Ticket 2 (`(116)`–`(120)`). Citation: `(90)=a`, `(85)=a`, `(112)=a`, Epic Child Ticket 3, Ticket 2 `ticket-handler` follow-up.
- (122) [open] [policy] Migration grace & `warn` mode posture for Ticket 3 (`(85)=a` Owner migration note; note `sessions.db` has no `created_at`/`compaction_count` column and external leads have no `wsagent.Record`, so automatic legacy grace requires a positive mint marker inside `prepare_state`).
  - Option (a) (Recommended): Add `"warn"` as a T0-additive 4th `prepare.mode` value (`off | shadow | warn | enforce`, advertising `off | shadow | warn | enforce` in discovery/dashboard) **AND** give `"enforce"` automatic pre-compaction grace for legacy pre-cutover sessions (sessions lacking the positive `prepare_state` mint marker log a non-blocking warning/nudge until first compaction writes `Epoch >= 1` / positive marker and tightens to hard fail-closed `enforce`; newly minted sessions enforce immediately).
  - Option (b): Add `"warn"` as an explicit `prepare.mode` value only — no automatic pre-compaction grace inside `"enforce"` (switching to `"enforce"` hard-blocks immediately even mid-session).
  - Option (c): Keep the 3 values (`off | shadow | enforce`) only — no `"warn"` mode and no automatic pre-compaction grace.
- (123) [open] [policy] Exact Lead Tier-0 direct tool surface under `enforce` when `native-auto` + `exec` cutover is active (`approval_strategy.go:26-31`, `native_auto_tools.go:95`, `server_dispatch.go:297` explicitly refuse indirect `exec.shell`/`exec.run`/`exec.locked`/`exec.write` inside `ws/do`; `isCodeModeTier0Tool` today also exposes `doc`, `compact`, and `whiteboard.update`).
  - Option (a) (Recommended): Keep Lead Tier 0 strictly to **`ws/prepare` + `ws/do`** (dropping `ws/doc`, `ws/compact`, and `ws/whiteboard.update` from Lead `tools/list` — callable via `ws/do` once unlocked, with `ws/compact` unlocked via `prepare` or event trigger), **EXCEPT** retain narrow direct `exec.*` listing ONLY on sessions where `native-auto` + `exec` cutover prohibits indirect `ws/do` execution — while STILL gating those direct `exec.*` calls behind `ws/prepare` unlock in `callToolInternal`.
  - Option (b): Strict 2-tool Lead Tier 0 with zero exceptions — auto-degrade `enforce` to `shadow` (with diagnostic) whenever `native-auto` + `exec` cutover requires direct `exec.*` calls.
  - Option (c): Permanently retain `ws/doc` and `ws/compact` in Lead Tier 0 alongside `ws/prepare` + `ws/do` (4-tool Lead Tier 0 + `native-auto` `exec.*` exception).
- (124) [open] [policy] `small`/`read-only`/`explore` worker Tier-0 scope and internal/sidecar profile exemption under `enforce` (Epic `(77)=a`/`(80)=a` defined Lead and Medium+ Worker Tier 0, leaving `small`/`explore` workers and single-purpose 1–6 tool sidecar helpers unspecified).
  - Option (a) (Recommended): Give `small` / `read-only` / `explore` workers Tier 0 = `ws/prepare` + `ws/do` + **read-only file tools** (`fs_read`, `fs_grep`, `fs_list`, `fs_glob`, `code_symbols`, omitting `fs_edit`/`fs_write` per authority so exploration incurs zero extra `ws/prepare` latency), and **exempt** narrow single-purpose internal/sidecar profiles (`ws/prepare` Selector runner, `whiteboard-executor`, `whiteboard-explorer`, `rig-studio`, `companion`, `mini-assistant`, `tracker-support`, `search-answer`, `ephemeral`/router helpers) from progressive-unlock gating so their narrow hardcoded toolsets stay untouched without recursion or overhead.
  - Option (b): Apply progressive unlock to all workers including internal/sidecar profiles (exempting only the `ws/prepare` Selector runner itself to prevent recursion).
  - Option (c): Restrict `small` / `explore` workers to 2 tools (`ws/prepare` + `ws/do`) as well, requiring `ws/prepare` even before `fs_read`/`fs_grep`.
- (125) [open] [policy] Which `prepare.mode` value(s) switch the Lead manual from the ~6,760w legacy manual to the 500–800w proactive core in Phase 2.
  - Option (a) (Recommended): Switch to the 500–800w proactive core ONLY in **`enforce`** mode (so `off`, `shadow`, and `warn` keep the full manual as a safe observation/migration baseline; fresh and post-compaction `enforce` sessions get the thinned 500–800w core, aligning with `(85)=a` pre-compaction grace tightening at compaction).
  - Option (b): Switch to the 500–800w proactive core in **both `warn` and `enforce`** modes (allowing non-blocking dogfooding of the thinned prompt before hard gating).
- (126) [open] [policy] Ambient `# Notes` retention when the 500–800w proactive core prompt is active (`wsnote` currently pins only `machine`-layer notes and has no separate `critical` flag; Phase 2 of Ticket 2 delivers `repo`/`clone`/`worktree`/`machine` notes on demand via `ws/prepare`).
  - Option (a) (Recommended): Retain **only `machine`-layer pinned/safety notes** (and for workers, `machine`-layer `expose_to_workers: true` notes) in ambient injection so irreversible host/hardware prohibitions stay proactive before any tool call, while routing `repo` / `clone` / `worktree` notes exclusively through `ws/prepare` read-time delivery (still computing `Block.Hidden` overflow warning so overflow visibility is preserved).
  - Option (b): Drop **all** ambient `# Notes` (including `machine`-layer) under active core mode and rely 100% on `ws/prepare` read-time delivery.
  - Option (c): Keep existing ambient `# Notes` injection completely unchanged in Ticket 3 and defer ambient `# Notes` trimming to Ticket 4.
- (127) [open] [policy] Worker prompt scope in Phase 2 (workers today never receive `lead-workflow-manual`; they receive their assigned playbook + `runner_instructions.go` profile/Notes/catalog/Manuals index).
  - Option (a) (Recommended): Scope Phase 2's 500–800w proactive core strictly to the **Lead manual** (`lead-workflow-manual`); for **Workers under `enforce`**, keep their assigned playbook intact and inject only a compact `ws/prepare` usage/unlock trigger block alongside their narrowed Tier-0 tools and active-mode Worker Notes (`(126)`), leaving worker playbook slimming as a future follow-up if Ticket 4 evidence warrants it.
  - Option (b): Rewrite worker playbooks (`ticket-worker`, `delegate-implementer`, etc.) into proactive cores inside Ticket 3 Phase 2 as well.
- (128) [open] [technical] `callToolInternal` gate placement, keyless/unknown-key fail-closed posture, `mcp.code_mode == off` auto-degrade, and native-subagent ledger semantics: place progressive-unlock gate right after `sessionToolAccess` (`server_dispatch.go:432`) and before `dashboardTouch` (`:478`), bypassing `schemaOnly` (`:515`), using pre-strip `callerKey` BEFORE `do_tool.go:751-757` strips `session_key` from `fs.write`/`fs.edit` and across `ws/call` re-entry; on keyless/unknown-key calls under an opted-in enforce connection, resolve connection-bound hosted identity first and fail closed with a `ws/prepare` hint if still unresolved (closing the `:493` fail-open gap); when `mcp.code_mode == "off"`, auto-degrade `enforce`/`warn` to `shadow` with a diagnostic in `situational_note`; keep existing key semantics for host-native subagents (shared parent `session_key` shares that ledger; `ws/agent.spawn` minted keys start with an empty ledger) over failing open on missing keys or inventing a new native-subagent key-minting protocol.
- (129) [open] [technical] Three-surface Tier-0 listing narrowing without narrowing `WS_MCP_ALLOWED_TOOLS` & per-connection mode latch: keep the full role allowlist in `WS_MCP_ALLOWED_TOOLS` (`runner_process.go:546` -> `toolAllowed` at `server_inventory.go:724`) so unlocked inner `ws/do` calls succeed, narrowing **listing only** across Surface 1 (`code_mode.go`, `code_mode_catalog.go`, `server_exec_cutover.go`), Surface 2 (`wsagent/builtin.go` + role/tier plumbing into `sessionEntry` or env/`process_env.go:720` since `sessionEntry` lacks tier/playbook), and Surface 3 (`wsagent/agy.go` `DirectTools`, `claude.go` `workerDirectTools`, `codex.go`, routed through `backend_policy.go` for `TestCommonCodeHasNoHarnessNameBranch`), plus `fs.glob` parity in `CodexReadWSTools` (`exec_cutover.go:27`); latch `prepare.mode` per MCP connection for `tools/list` & `codeCatalogKey` stability (mirroring `codeModeEnabled` at `code_mode.go:26-40`, zero mid-session `tools/list` mutation) while consulting current effective mode in `callToolInternal` over narrowing `WS_MCP_ALLOWED_TOOLS` (which breaks unlocked `ws/do` calls) or mutating `tools/list` mid-session.
- (130) [open] [technical] 500–800w proactive core packaging (`LoadPartsFS` alternate include list), word-budget boundary, event-time injection deltas & regression-guard preservation: package the 500–800w Lead core via `wsrsrc.LoadPartsFS` (`wsrsrc/loader.go:136-146`) using an alternate include list under `agents-plugin-wsflow/rsrc/lead-workflow-manual/` (mirroring `vanilla` at `workflow_manual_mode.go:18-51`, keeping `vanilla`/`plain-folder` on their existing compact/legacy paths unless given core parts, and keeping `playbook.read("lead-workflow-manual")` returning the full canonical manual); measure the 500–800w budget over the rendered core playbook body (matching the 6,760w baseline of the 18 manual files; excluding dynamic runtime overlays like `# Session State`, `# Manuals` index, `<tool-catalog>`, worktree profiles, and active banners) while preserving post-processor anchors (`**Session invariant:**`, `### User preferences` slot for `260702`, `lead-revive` invariant line for `260708`, knob/parallel markers) and exact `workflow_manual`/`workflow_state` suffix identity (`workflow_manual_state_test.go:603`, `workflow_manual_recaps_test.go:158`); update `review_watermark_sweep` diagnostic (`git_merge_watermark.go:46-90`, `review_watermark.go:9-31`) to emit a self-contained action trigger + `ws/prepare` hint instead of assuming an ambient `### Immediate sweep` section; extend the Worker Notes hook (`dashboard_runner.go:60-65,167`, `runner_process.go:699`) to accept session-scoped `prepare.mode` over editing canonical 17 manual includes in place (which would break `off`/`shadow` byte parity and `lead_workflow_manual_support.py`) or counting dynamic runtime state toward the 500–800w manual body budget.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

### Governing Manuals & Anchor
- `ai-docs/tickets/idea/260909-research-ws-refoundation-evidence-audit.md` (Binding Anchor: truth criterion, stop-condition discipline, Addendum stop (f) 1-retry cap; lettered stops (a)/(d) live in parent epic `261226-epic-ws-prepare-intent-tool-selector` seam 9)
- `ai-docs/manuals/release-compatibility.md` (baseline: `v0.56.2` on `main`; T0 opt-in ceiling, `off`-mode byte parity, compat ledger entry for newly advertised `prepare.mode` choices/progressive-unlock surface — verify next free row at implementation time)
- `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md` (downstream-first 500–800w core prompt parts under `agents-plugin-wsflow/rsrc/lead-workflow-manual/`, `generate-package-assets.py --regen-manifest` / `--check` parity)
- `ai-docs/manuals/config-settings-ui.md` (advertising `"enforce"` and `"warn"` if confirmed in `(122)`: keep `config_registry*.go`, `dashboard-settings-catalog.json`, `dashboard_settings_ui_catalog_test.go`, `config_transfer_audit_test.go`, and all 11 `wsi18n/tables/*.json` files in sync)
- `ai-docs/manuals/performance.md` & `ai-docs/manuals/testing.md` (no extra resident `ws-mcp` processes, bounded caches, unified `wstestutil.Wait*`, Windows parity, `exec.locked` discipline)
- **4-root harness-name static guard:** `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go:613`, scanning `internal/wsagent`, `internal/mcp`, `internal/wsdashboard`, `cmd/ws-mcp`) MUST pass with zero new allowlist entries; route any per-harness DirectTools/allowlist differences through `internal/wsagent/backend_policy.go`.

### Explicit Non-Scope
- Do **not** flip `prepare.mode` default away from `"off"` or retire/delete the canonical 17 `lead-workflow-manual` include files (Owner-gated Ticket 4 after Binding Anchor qualitative before/after evidence).
- Do **not** mutate `tools/list` or `<tool-catalog>` dynamically mid-session (`(76)=a`, `(87)=ok`).
- Do **not** narrow `WS_MCP_ALLOWED_TOOLS` to Tier 0 (must keep full role allowlist so unlocked `ws/do` calls pass `toolAllowed`).
- Do **not** change `ws/prepare`'s Selector JSON contract, Go Verbatim Injector, or `sessions.db` `sessionDBSchemaVersion = 1` invariant (landed in Ticket 2).
- Do **not** implement automated memory write paths, session-end note extraction, or background Medium-agent curation (`261204-research-werk-cost-efficient-multitier-memory-architecture`).

### Closed Stop Conditions (Inherited from Parent Epic `261226-epic-ws-prepare-intent-tool-selector` Seam 9, Derived from Binding Anchor `260909-research-ws-refoundation-evidence-audit`)
- **Stop (a):** Any required change elevates compatibility above **T0** (e.g., breaking `off`-mode `v0.56.2` parity or bumping `sessionDBSchemaVersion`).
- **Stop (d):** Non-convergence after 1 retry total across failure stops (at most 1 retry of a failed test/verification/implementation pass for the same root cause; a second failure with the same root cause stops and escalates to the lead, matching Binding Anchor Addendum stop (f)).

## Prior Art

Verified read-only source seams on `develop` (`d8cbfefece` / `30507f4bc3`, 2026-12-27):

- **Dispatch gate & `ws/do` / `ws/call` seams:**
  - `internal/mcp/server_dispatch.go:150` (`callToolInternal`), `:188` (curl audit), `:297` (indirect `exec.*` refusal under `native-auto`), `:326` (piggyback defer), `:340` (harness observation), `:432-435` (`sessionToolAccess` — reused by `callDiscoveryTools:532`, `workflow_manual.go:123`, `code_mode.go:102`, so progressive unlock MUST sit outside `sessionToolAccess`), `:450` (`studio.file_delete` direct-only), `:478` (`dashboardTouch`), `:493` (`!callerFound` fail-open branch), `:515` (`schemaOnly` bypass).
  - `internal/mcp/do_tool.go:468-512` (`preDispatchCheckWithGuard` literal script preflight), `:751-757` (`bc512e0673` strips `session_key` from `fs.write`/`fs.edit` before runtime dispatch — check unlock BEFORE strip), `:824,908` (runtime dynamic call refusal surfaced as catchable JS error); `ws/call` re-enters `callToolInternal` once.
- **Three tool-visibility surfaces & guards:**
  - *Surface 1 (MCP):* `internal/mcp/server.go:603-616` (`filteredTools` -> `filterCodeModeTier0` vs `isDirectTool`), `internal/mcp/code_mode.go:26-40` (per-connection `codeModeEnabled` latch), `:70` (allowlist lacking `do` bypasses code mode), `:76-113` (`isCodeModeTier0Tool`), `internal/mcp/server_exec_cutover.go:42-58` (`isDirectTool`), `:124-144` (`fsReadDirectForRole`), `internal/mcp/code_mode_catalog.go:27-40` (`codeCatalogKey`), `:200-279` (`codeModeVisibleTools`), `internal/mcp/workflow_manual.go:660-680` (`[direct]` markers); tests: `code_mode_test.go:40-84` (pins `whiteboard.update` Tier 0), `tool_catalog_test.go:268`, `tool_ratchet_test.go:60,130`, `tool_schema_size_test.go:123,268`, `code_mode_catalog_test.go:173,344,808`.
  - *Surface 2 (wsagent allowlists):* `internal/wsagent/builtin.go:83-135` (`ChildSafeWSTools`), `:163-173` (`AgentWSTools`, shared across all `agent.spawn` children without tier split; narrowed only by playbook markers `agent_playbook.go:159-180` & workflow mode `runner_process.go:428-445`), `runner_process.go:546` (`WS_MCP_ALLOWED_TOOLS` -> `toolAllowed` at `server_inventory.go:724`), `record.go:83,88,173,302,315` (`CreatedAt`, `CompactionEpoch`, `Tier`, `Playbook`), `session_auth.go:27-33,58-63` (`sessionEntry` lacks tier/playbook; `Identity` JSON drops unknown fields on old-binary rewrite), `process_env.go:720`.
  - *Surface 3 (backend DirectTools / approvals):* `internal/wsagent/agy.go:73-82` (`DirectTools` ~35 names, `ToolsAlwaysLoad:82`, hosted Lead `registration.go:79-80`, pinned `agy_lead_test.go:1345-1372`), `codex.go:507-524` (approvals), `claude.go:538-571,890` (`allowedRules`, `workerDirectTools`; `hosted_render.go:346-371` allowlist ∩ Tier 0), `approval_strategy.go:26-31` & `native_auto_tools.go:95` (native-auto `exec.*` exclusions), `exec_cutover.go:27` (`CodexReadWSTools` omits `fs.glob`), `backend_policy.go`, `harness_name_scan_test.go:266-269,613`.
- **Prompt assembly, event-time seams, Notes & regression guards:**
  - *Assembly:* `internal/mcp/workflow_manual_render.go` (`renderWorkflowManualParts`, `renderManualContext`), `workflow_manual.go:286-326,450-471,483+`, `workflow_manual_mode.go:18-200` (`ManualVariant`, alternate part list `:32-51`, `ws:mode`/`ws:delegation`), `internal/wsrsrc/loader.go:109-187` (`LoadPartsFS:136-146`, manifest sha256 verification), `agents-plugin-tool/scripts/generate-package-assets.py`, `internal/wsagent/runner_instructions.go:32-227` (workers never receive `lead-workflow-manual`; hosted lead wraps manual). Baseline default manual = 18 files (72w body + 17 includes) = 6,760w / 50,897B raw (rendered goldens ~6,481–6,590w; root flow sections = 69% of words).
  - *Event-time seams:* hosted compaction restore (`wsagent/compaction_restore.go:27-100`, `mcp/hosted_render.go:230-274`), external `lead-revive` (`hooks/compact-revive-nudge.py` -> `lead-revive/SKILL.md` -> `workflow_manual`), hosted first turn (`hosted_lead_start.go`, `runner_lead_start.go:572-577`), turn ambient (`wsagent/ambient.go:49-73,90-150`, `ambient_epoch.go:117-170`), review watermark (`git_merge.go:358-361`, `git_merge_watermark.go:46-90`, `review_watermark.go:9-31` — currently assumes ambient `### Immediate sweep`), mail/wake/wb nudges (`passive_steer.go:19`, `lead_wake_notice.go`, `whiteboard_nudges.go:316,367`, `whiteboard_nudges_hygiene.go`), refusal hints (`hosted_key.go:56`, `server_sessions.go:140`, `tool_arguments.go:233`, `split_base.go:410`, `tickets_close_review.go:204`).
  - *Notes wiring:* Lead `computeNotesBlock` (`note_announcement.go:28-36`, 6,144 B; `Block.Hidden` overflow warning), Worker `wsnote.WorkerNotesBlock` (`cache.go:307-366`, 4,096 B) injected via `func(root)` hook (`cmd/ws-mcp/dashboard_runner.go:60-65,167`, `runner_process.go:699`).
  - *Regression guards:* `260702` (`prompt_override_test.go:515-531,617-645` `assertManualStructureIntact`, `workflow_manual_state_test.go:233,683`), `260708` (`workflow_manual_state_test.go:794-1412`, `hosted_manual_parts_test.go:12,109,190`), suffix byte identity (`workflow_manual_state_test.go:603`, `workflow_manual_recaps_test.go:158`), goldens (`playbook_harness_golden_test.go:74`, `workflow_mode_manual*_test.go`, `wsrsrc/workflow_manual_fixture_test.go`, `worker_notes_wiring_test.go:176`, Python `agents-plugin-wsflow/tests/lead_workflow_manual_support.py:38`).

## Phases

### Phase 1: Server-Enforced Progressive Unlock Gate & Role-Scoped Tier-0 Tool Surface

#### 1. Unified Progressive-Unlock Gate in `callToolInternal` (`(79)=a`, pending `(122)`, `(128)`)

- Add a pre-handler progressive-unlock gate inside `callToolInternal` (`internal/mcp/server_dispatch.go`) positioned outside `sessionToolAccess` (immediately after `sessionToolAccess` at `:432-435` and before `dashboardTouch` at `:478`, skipping `schemaOnly` at `:515`) so all three execution paths — direct MCP calls, `ws/do` script preflight (`preDispatchCheckWithGuard` at `do_tool.go:468-512`) + runtime calls (`:824`), and `ws/call` re-entry — obey one authoritative Go gate.
- Capture and check the pre-strip original `callerKey` **before** `do_tool.go:751-757` strips `session_key` from `fs.write`/`fs.edit` (and on `ws/call` envelopes) `[pending (128)]`.
- Resolve keyless / unrecognized-key calls on opted-in enforce connections via connection-bound hosted identity first and fail closed if still unresolved `[pending (128)]`; auto-degrade `enforce`/`warn` to `shadow` with a diagnostic when `mcp.code_mode == "off"` `[pending (128)]`.
- Enforce unlock membership against `PrepareLedger.UnlockedTools` (from Ticket 2 `sessions.db`) plus the caller's always-allowed Tier-0 toolset:
  - Under hard `enforce`: return a zero-side-effect `toolErrorTextResponse` (`isError`) naming the locked tool and instructing the caller to invoke `ws/prepare(intent: ...)` first (preserving `BLOCK`/`REDIRECT` => `unlock_tools=[]`).
  - Migration grace / `warn` mode behavior (explicit `"warn"` enum value and/or automatic pre-compaction grace for legacy sessions lacking a positive `prepare_state` mint marker, tightening at compaction) `[pending (122)]`.
- Un-hide `"enforce"` (and `"warn"` if confirmed in `(122)`) in user-facing `config.list` / `config.tune` discovery and dashboard settings choices (`config_registry*.go`, `dashboard-settings-catalog.json`, `wsi18n/tables/*.json`, `dashboard_settings_ui_catalog_test.go`, `config_transfer_audit_test.go`), removing Ticket 2 `(117)`'s temporary `"not enforced yet; running in shadow mode"` warning, and record the T0 opt-in entry in `ai-docs/manuals/release-compatibility.md`.

#### 2. Role-Scoped Static Tier-0 Tool Surface Across All Three Surfaces (`(76)=a`, `(77)=a`, `(80)=a`, pending `(123)`, `(124)`, `(129)`)

- Latch `prepare.mode` per MCP connection for `tools/list` and `codeCatalogKey` stability (mirroring `codeModeEnabled` at `code_mode.go:26-40`) so `tools/list` and `<tool-catalog>` NEVER mutate mid-session (`(76)=a`) `[pending (129)]`.
- Narrow **listing only** (NEVER narrowing `WS_MCP_ALLOWED_TOOLS` to Tier 0 so unlocked inner `ws/do` calls continue passing `toolAllowed` at `server_inventory.go:724`) across all three visibility surfaces `[pending (129)]`:
  - **Surface 1 (`internal/mcp`):** `filterCodeModeTier0` / `isCodeModeTier0Tool` (`code_mode.go:76-113`), `codeModeVisibleTools` & `codeCatalogKey` (`code_mode_catalog.go:27-40,200-279`), `isDirectTool` / `fsReadDirectForRole` (`server_exec_cutover.go:42-58,124-144`), and `[direct]` markers (`workflow_manual.go:660-680`).
  - **Surface 2 (`internal/wsagent/builtin.go` + role/tier plumbing):** plumb caller role/tier/profile cleanly (since `sessionEntry` at `session_auth.go:27-33` lacks tier/playbook) to distinguish Lead Tier 0 (`ws/prepare` + `ws/do`, plus `native-auto` `exec.*` handling `[pending (123)]`), Medium+ Worker Tier 0 (`ws/prepare` + `ws/do` + `fs_read`/`fs_edit`/`fs_write`/`fs_grep`/`fs_list`/`fs_glob`/`code_symbols`), `small`/`read-only`/`explore` worker Tier 0 `[pending (124)]`, and exempt internal/sidecar profiles `[pending (124)]`.
  - **Surface 3 (backend `DirectTools` / approvals):** route per-harness differences through `internal/wsagent/backend_policy.go` (`agy.go:73-82`, `claude.go:538-571,890`, `codex.go:507-524`, plus `fs.glob` parity in `CodexReadWSTools` at `exec_cutover.go:27`), passing `TestCommonCodeHasNoHarnessNameBranch` with zero new allowlist entries.

#### 3. Phase 1 Verification Gate

1. **Off-mode byte parity & catalog/budget tests:**
   - Dedicated off-mode parity test asserting `tools/list` and `<tool-catalog>` in `prepare.mode == "off"` remain byte-for-byte identical to `v0.56.2`.
   - `go -C agents-plugin-tool test ./internal/mcp -run 'TestCodeMode|TestToolCatalog|TestListedToolSchemasFitByteCap|TestToolBriefByteCapRatchet'`
2. **Progressive-unlock gate & zero-side-effect tests:**
   - Unit and integration tests covering direct calls, `ws/do` literal preflight, `ws/do` dynamic runtime calls, `fs.write`/`fs.edit` pre-strip `callerKey`, `ws/call` re-entry, keyless/unknown-key fail-closed posture, `mcp.code_mode == off` auto-degrade, `BLOCK`/`REDIRECT` => zero unlocks, `ws/prepare` -> subsequent unlock success, and migration grace/`warn` lifecycle (including compaction tightening) per settled `(122)` & `(128)`.
3. **Three-surface role Tier-0, settings discovery, i18n, and static-guard tests:**
   - Tests verifying Lead Tier-0 listing, Medium+ Worker Tier-0 listing, `small`/`explore` and exempt sidecar profile behavior per settled `(123)` & `(124)`, confirming `WS_MCP_ALLOWED_TOOLS` still allows unlocked `ws/do` calls and `tools/list` never mutates mid-session.
   - `go -C agents-plugin-tool test ./internal/mcp ./internal/wspackage -run 'Settings|Manifest|TransferPortabilityInventoryAudit'`
   - `go -C agents-plugin-tool test ./internal/wsi18n`
   - `go -C agents-plugin-tool test ./internal/wsagent -run 'TestCommonCodeHasNoHarnessNameBranch|TestAgyLead'`

---

### Phase 2: 500–800w Proactive Core Prompt, Daemon Event-Time Injection & Active-Mode `# Notes` Narrowing

*Sequentially dependent on Phase 1's landed progressive-unlock gate, active mode switching, and role-scoped Tier-0 surface.*

#### 1. 500–800w Proactive-Invariant Core Prompt Packaging (`(75)=a`, pending `(125)`, `(127)`, `(130)`)

- Author the downstream-neutral 500–800 word proactive-invariant + query-trigger Lead core parts under `agents-plugin-wsflow/rsrc/lead-workflow-manual/` (complying with `shipped-surface-boundary.md`, `skill-authoring.md`, and `wsflow-mirroring.md`) and wire them via `wsrsrc.LoadPartsFS` (`wsrsrc/loader.go:136-146`) using an alternate include list (mirroring `vanilla` at `workflow_manual_mode.go:18-51`), keeping the canonical 17 include files completely untouched so `off` (and `shadow`, plus `warn` if `(125)=a`) render byte-for-byte identically to `v0.56.2` `[pending (125), (130)]`.
- Preserve every required post-processor and regression-guard anchor inside the core: `**Session invariant:**`, `### User preferences` slot (`260702` `assertManualStructureIntact`), `lead-revive` invariant line (`260708`), knob/parallel markers, and exact `workflow_manual`/`workflow_state` suffix byte identity (`workflow_manual_state_test.go:603`, `workflow_manual_recaps_test.go:158`) `[pending (130)]`.
- Keep `playbook.read("lead-workflow-manual")` returning the full canonical manual when explicitly inspected; enforce the 500–800w rendered-body word count via a dedicated automated unit test `[pending (130)]`.
- Apply worker prompt scope per settled `(127)` (Lead core + compact worker `ws/prepare` trigger block in `runner_instructions.go` under `(127)=a`).
- Regenerate embedded package assets and manifest hashes via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` and verify `--check` clean.

#### 2. Daemon Event-Time Injection & Active-Mode `# Notes` Narrowing (`(75)=a`, pending `(126)`, `(130)`)

- Audit and complete daemon event-time injection seams so thinned-prompt sessions never rely on missing ambient procedural sections:
  - Update `review_watermark_sweep` diagnostic (`git_merge_watermark.go:46-90`, `review_watermark.go:9-31`) to emit a self-contained immediate-sweep trigger + `ws/prepare` prompt rather than pointing only to an absent ambient `### Immediate sweep` section `[pending (130)]`.
  - Verify hosted compaction restore (`compaction_restore.go`, `hosted_render.go`), external `lead-revive` (`compact-revive-nudge.py` -> `workflow_manual`), turn ambient (`ambient.go`), mail/wake/whiteboard nudges, and refusal hints remain intact and trigger `ws/prepare` cleanly where procedures are needed.
- Narrow ambient `# Notes` under active core-prompt mode per settled `(126)` (under `(126)=a`, retain `machine`-layer pinned/safety notes + worker `machine`-layer `expose_to_workers: true` notes while routing `repo`/`clone`/`worktree` notes through `ws/prepare`, still computing `Block.Hidden` overflow warning so overflow visibility is preserved) and extend the Worker Notes hook signature (`cmd/ws-mcp/dashboard_runner.go:60-65,167`, `runner_process.go:699`) to accept session-scoped `prepare.mode` `[pending (130)]`.

#### 3. Phase 2 Verification & Regression Gate

1. **Package asset parity & Python manual-assembly tests:**
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - Run `agents-plugin-wsflow/tests/` (preserving `lead_workflow_manual_support.py` canonical assembly).
2. **Word-budget, off-mode byte-parity, and `260702`/`260708` regression tests:**
   - Dedicated `off`-mode byte-parity test proving rendered `workflow_manual`, `workflow_state`, and ambient `# Notes` under `prepare.mode == "off"` (and `"shadow"`) are byte-for-byte identical to baseline.
   - Dedicated active-mode core word-count test asserting the rendered Lead proactive core body sits within `500–800` words and preserves `**Session invariant:**`, `### User preferences`, and `lead-revive` anchors.
   - `go -C agents-plugin-tool test ./internal/mcp ./internal/wsrsrc -run 'WorkflowManual|PromptOverride|HostedManualParts|PlaybookHarnessGolden|WorkflowModeManual'`
3. **Event-time injection, active-mode `# Notes`, and static-guard tests:**
   - Tests verifying `review_watermark_sweep` emits self-contained trigger guidance under active mode, session-scoped Worker Notes hook honors `prepare.mode`, active-mode ambient `# Notes` obeys settled `(126)` (with `Block.Hidden` overflow warning preserved), and `TestCommonCodeHasNoHarnessNameBranch` passes across all 4 roots.
   - `go -C agents-plugin-tool test ./internal/wsagent ./internal/mcp ./cmd/ws-mcp -run 'WorkerNotesWiring|ReviewWatermark|CompactionRestore|TestCommonCodeHasNoHarnessNameBranch'`
