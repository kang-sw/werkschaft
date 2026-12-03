---
title: "MCP 도구 TypeScript SoT · 역방향 코드젠 · 2계층 카탈로그 및 ws/doc"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: consumer (ws/do DSL and code-mode runtime built on this TS SoT, 2-tier catalog, and ws/doc)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 57a4fb53ba19777e
sage-review-design-reviewed: 57a4fb53ba19777e
---

# MCP Tool TypeScript SoT, Reverse Codegen, 2-Tier Catalog, and ws/doc

## Background

The `ws-mcp` server currently defines 151 MCP tools across hand-maintained Go
schema maps (package function `tools()` in `agents-plugin-tool/internal/mcp/server_schemas.go#L13-L369`
and its domain sub-builders), exposing 113 tools on a standard lead surface.
A verified byte audit on `w5090` over `tools()` established that the
lead `tools[]` payload costs **108,651 B** per prompt:

- Top-level `description`: **36,938 B** (34.00%)
- Parameter `description` (excluding `session_key` / `format`): **32,236 B** (29.67%)
- Repeated `session_key` (106 occurrences) + `format` (61 occurrences): **14,371 B** (13.23%)
- JSON structural boilerplate: **25,106 B** (23.11%)
- Prose alone accounts for **63.7%** (**69,174 B**, median **67.5%**).

Lossless JSDoc TypeScript reduces the 113-tool surface by only **-26.94%**
(**79,380 B**). A **2-tier Brief TypeScript catalog** (`@brief` + typed
signatures + return types, omitting repeated `session_key`/`format` and
deferring full parameter prose to on-demand `ws/doc`) shrinks all 113 tools by
**-75.41%** (**26,712 B**), and filtering to the Tier 1 eager whitelist
(~47–49 lead tools; ~28 role-filtered worker tools) brings injected prompt size
down to **~11–12 KB** (~89% reduction; workers **~6–7 KB**).

This ticket (Track A, Ticket 1 of 2; settled in `mcp-code-mode-ws-do`
decisions `(63)=a`, `(64)=c`, `(65)=a`, `(68)=a`, `(70)=ok`) establishes the
single TypeScript Source of Truth (SoT), Go codegen pipeline, 3-tier whitelist
metadata, 2-tier `@brief` catalog API, lossless detail registry, and on-demand
`ws/doc` MCP tool. Ticket 2 (`261203-feat-mcp-ws-do-dsl-and-code-mode`) builds
the `ws/do` JS DSL and code-mode runtime on top of these artifacts. This ticket
also fixes a verified allowlist typo (`project.tree` vs canonical
`project_tree`) in the companion allowlists.

### Verified source baseline

Evidence below was read in this worktree at `develop` `0def3e02892d06f67a4a45b03877f454788bbb32`.
Paths below are relative to `agents-plugin-tool/internal/` unless noted. Line
references are evidence anchors; locate implementation targets by symbol.

- `mcp/server_schemas.go:13-369` (`tools()`) aggregates 151 tool definitions
  from inline declarations plus `compactTool()`, `execFSWebTools()`,
  `studioTools()`, `configTools()`, `gitWorktreeTools()`, `noteTools()`,
  `boardTrackerTools()`, `mailboxCronDashboardTools()`,
  `ticketReviewPathTools()`, `sessionHireTools()`, `userCommandTools()`,
  `companionTools()`, `memoTools()`, `delegationTools()`,
  `daemonControlTools()`, `convTools()`, and `agentToolDefinitions()`.
  `withSessionKeyToolSchemas` (`371-415`) appends `session_key` only to tools
  selected by `toolSchemaRequiresSessionKey`, requiring it except on
  `playbook.render` (`agents-plugin-tool/internal/mcp/server_schemas.go#L371-L413`).
- Special JSON Schema constructs currently used across `tools()` that reverse
  codegen must preserve losslessly:
  - `anyOf`: `note.query` (`layer`, `server_schemas_collab.go:73` via
    `enumStringOrArrayProperty`), `config.tune` (`value`,
    `server_schemas_workspace.go:129` via `stringOrObjectProperty`),
    `mailbox.send` (`to`, `server_schemas_collab.go:274`).
  - `oneOf`: `config.get` top-level mutual exclusion (`key` vs `keys`,
    `server_schemas_workspace.go:149-152`), `tickets.create_empty`
    (`set_assignee`, `server_schemas_tickets.go:98-104`).
  - `additionalProperties`: `true` on `route.resolve_implement`
    (`server_schemas.go:145`), `{"type":"string"}` on `exec.*` `env`
    (`server_schemas_workspace.go:391`) and `daemon.curl` `headers`/`query`
    (`daemon_tools.go:69,75`).
  - Nullable types: `type: ["string", "null"]` (`nullableStringProperty`,
    `server_schemas.go:434-439`, e.g., `todo.add` `instruction`) and
    `nullableEnumStringProperty` (`477-488`).
  - Constraints and nested schemas: `default`, `minimum`, `maximum`, `minItems`,
    `maxItems`, `uniqueItems`, and nested object/array schemas (`todo.reorder`,
    `tickets.query`, `config.get`, `git.merge_plan`, `git.commit`, `wiki.update`,
    `daemon.*`, `compact`, `agent.spawn_batch`).
  - Shared Go enum slices and schema fragments: `wsconfig.ScopeSchemaEnum()`
    (`wsconfig/scope.go:468`), `noteLayerEnumValues`, `wikiQueryOps`,
    `wikiUpdateOps`, `wslive.UIOps`, `wslive.UIScopes`, `wslive.UIViewModes`,
    and `wscompact.LeadSummarySchema()` (`wscompact/summary.go:130-144`,
    derived from `ProseFields()` and `maxRereads` for `compact.summary`).
- Concrete Go types and mutation semantics relied on by post-processing:
  `agentWorkerTool` (`mcp/agent_tools.go:581`) type-asserts `map[string]string`
  on string properties, `appendRequiredString` (`mcp/server_schemas.go:418`)
  type-asserts `[]string`, and `withSessionKeyToolSchemas` mutates returned
  maps in place while `toolInputSchema` (`mcp/tool_arguments.go:58-66`) calls
  `tools()` per request.
- Dynamic Go-side post-processing that MUST stay in Go after reading generated
  base definitions:
  - `mcp/server_inventory.go:341-407` (`filteredToolsFor`): cutover visibility
    (`cutoverListedForRole`), Rig Studio, user commands, daemon control, conv
    tools, `agentListed`, `agentWorkerTool` (`mcp/agent_tools.go:553-592`),
    `compactToolWithoutSummary` (`mcp/compaction.go:150-175`),
    `companionMarkerAllowsTool`, `toolAllowed`, `publicToolDefinition`
    (namespace substitution and `toolAliasTable` advertised aliases), and
    `_meta["antigravity/alwaysLoad"] = true`.
  - `mcp/server_inventory.go:413-489` (`callDiscoveryTools` and
    `sessionToolAccess`): authority-narrowed discovery that defaults to
    `roleLeaf` when no recognized key is supplied, enforcing
    `permissionRefusal`, `sessionToolAccess` (`isLeadOnlyTool`, `roleAllowsTool`,
    note/daemon/whiteboard/tracker gates), `companionPostureRefusal`, and
    `convAccessRefusal`.
  - `mcp/tool_arguments.go:32-53` (`handlerOwnedArguments`: `relogin_session_key`,
    `harness_session`, `harness_cwd`, `sparse_paths`, `spec_stem`, `payload`;
    `handlerGuidedRequired`: `worktree.acquire` `profile`) and
    `precheckToolArguments` (`85-180`: `harvestToolSummary`, `lead_summary`,
    `context`, `tier_override`, `execShellFamily`).
  - `mcp/hosted_key.go:22-66` (`hostedSessionKeyRule` and
    `toolDeclaresSessionKey`, which inspects `toolInputSchema`).
  - `wsagent/agy.go:66-73` (`DirectTools`, 34 tools) and
    `mcp/server_exec_cutover.go:41-43` (`isDirectTool`).
  - `mcp/server.go:176-184` (`bootstrapToolName = "ferrule"`): obscurity
    invariant — never give it a descriptive alias or leak its purpose in
    `tools/list` or `ws/doc`.
  - `mcp/tool_schema_size_test.go:21` (`toolSchemaByteCap = 1450`): every
    listed tool must serialize under 1,450 B (`agy` drops definitions over
    1,500 B including its 39 B prefix).
  - `agents-plugin-wsflow/runtime.json` and
    `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py:71-99`:
    `contract["tools"]` must match `ws-mcp runtime capabilities`
    (`LeadToolNames()` in `mcp/server_inventory.go:304-334`) exactly.
- Companion allowlist mismatch: canonical tool name is `project_tree`
  (`mcp/server_schemas.go:271,403`, `mcp/server_dispatch.go:393`,
  `wsagent/builtin.go:103`), whereas `companionBodyBaseAllows`
  (`mcp/server_inventory.go:67`) and `companionWorkAllowsWithoutApproval`
  (`mcp/server_inventory.go:162`) spell it `"project.tree"`. Because
  `toolAliasTable` (`mcp/tool_aliases.go#L52-L62`) maps advertised aliases back
  to registered canonical names and no `project.tree` canonical tool exists,
  `"project.tree"` never matches `project_tree`.

## Decisions

- **TypeScript `.d.ts` SoT + Go codegen (`(64)=c`, `(65)=a`, `(68)=a`):**
  Curate all MCP tool declarations in tracked TypeScript declaration files
  under `agents-plugin-tool/internal/mcp/` (e.g., `toolsot/*.d.ts`) holding per
  tool:
  - `@brief` (1–2 line core behavioral constraints)
  - Full JSDoc tool description and per-parameter descriptions
  - Typed parameter/input shapes and return types (preserving JSON Schema
    metadata such as `required`, `enum`, `nullable`, `anyOf`, `oneOf`,
    `additionalProperties`, numeric/array bounds, defaults, and shared enum
    references where needed)
  - Whitelist tier annotation (`@tier 0 | 1 | 2`).

  A deterministic Go codegen command (`go generate` / generator under
  `agents-plugin-tool/`) reads the TS SoT and emits checked-in Go source inside
  `internal/mcp` producing three runtime artifacts with zero Node/TS runtime
  dependency:
  1. **Reverse-generated MCP `tools/list` JSON definitions** replacing the
     hand-coded schema literals in `tools()` (preserving full descriptions and
     exact JSON Schema structure for code-mode-off and native-tool-search
     harnesses such as Claude Code). Must pass a **100% golden parity test**
     against a snapshot of the pre-migration `tools()` output (all 151
     pre-existing tools).
  2. **2-tier `@brief` TS catalog** (signatures + `@brief` + return types,
     omitting repeated `session_key` and `format` parameters) exposed through a
     Go rendering/filtering API in `internal/mcp` for code-mode prompt
     injection in Ticket 2 (`261203-feat-mcp-ws-do-dsl-and-code-mode`),
     respecting caller visibility, role, namespace, and alias rules.
  3. **Lossless detail registry** backing `ws/doc`, stored in compiled memory
     with zero per-call disk I/O.

  *Rejected:* maintaining separate hand-written Go schemas and TS catalog files
  (drift risk); lossless JSDoc TS injection (-26.94% only, insufficient budget
  savings); runtime TypeScript parsing or Node subprocess invocation inside
  `ws-mcp` (violates `ai-docs/manuals/performance.md` Rule 6).

- **3-tier whitelist metadata (owner-confirmed `(70)=ok`):**
  Every tool in the TS SoT declares an explicit tier (`0`, `1`, or `2`),
  enforced by codegen and tests:
  - **Tier 0 (direct MCP `tools/list` even in code mode):** `ws/do` (reserved
    for Ticket 2 when registered), `ws/doc`, `ws/whiteboard.update` (avoids JS
    double-escaping of large XML/`<ws:view>` payloads), plus cutover `exec.*` /
    `fs.*` on cutover-enabled harnesses (`cutoverListedForRole`).
  - **Tier 1 (eager-injected TS catalog, 49 lead tools — excluding Tier 0
    direct `whiteboard.update`; role-filtered for workers to ~28):**
    - Git (9): `git.status`, `git.diff`, `git.log`, `git.commit`,
      `git.merge`(L), `git.merge_plan`, `git.merge_base`,
      `git.resolve_impl_branch`, `git.followups`
    - Worktree (4): `worktree.acquire`, `worktree.release`,
      `worktree.list`(L), `worktree.remove`(L)
    - Tickets (8): `tickets.query`, `tickets.move`, `tickets.close`,
      `tickets.create_empty`, `tickets.template`, `tickets.verify`,
      `tickets.sage_gate`, `tickets.sage_stamp`(L)
    - Agent & Playbook (8): `agent.spawn`(L), `agent.spawn_playbook`(L),
      `agent.spawn_batch`(L), `agent.collection_release`(L),
      `agent.interrupt`(L), `agent.list`(L), `playbook.read`, `playbook.render`
    - Mailbox & Board (6 Tier 1 + 1 Tier 0 direct): `mailbox.send`,
      `mailbox.recv`, `mailbox.history`, `mailbox.read`, `mailbox.recipients`,
      `whiteboard.query`(L) (Tier 1); `whiteboard.update`(L) is marked `@tier 0`
      direct MCP so large `<ws:view>` XML payloads avoid JS double-escaping in
      code mode and is excluded from the Tier 1 assertion count.
    - State & Memory (8): `agenda.set`, `agenda.list`, `agenda.clear`,
      `todo.list`, `todo.check`, `todo.add`, `note.query`, `note.write`
    - Core & Review (6): `workflow_manual`(L), `workflow_state`(L),
      `config.resolve_agent`, `compact`, `review.marker`, `review.stamp`
  - **Tier 2 (on-demand via `ws/doc`, ~100 tools):** domain/opt-in tools
    (`daemon.*`, `companion.*`, `memo.*`, `conv.*`, `tracker.*`, `wiki.*`,
    `studio.*`, `delegation.report`, `web.fetch`, `git.search`,
    `session.register_user_command`, `session.unregister_user_command`,
    `session.request_hire`, `session.roster`, `dashboard.intake`,
    `dashboard.inbox_drain`, plus any concurrent domain/opt-in tools landed
    before this ticket such as `ext.chat.*` or `worker.bootstrap`) and
    low-frequency management/lookup tools
    (`session.children`, `ferrule`, `call`, `agent.tiers`,
    `route.resolve_implement`, `config.get`, `config.list`, `config.tune`,
    `mailbox.lookup_peers`, `mailbox.workspace_peers`, `note.erase`,
    `note.mute`, `note.unmute`, `todo.erase`, `todo.clear`, `todo.read`,
    `todo.reorder`, `tickets.checklist`, `tickets.acquire`, `tickets.release`,
    `tickets.index_init`, `whiteboard.load`, `rationale.query`, `api.list`,
    `project_tree`, `infra.read`, `convention.read`, `path.generate`,
    `path.write`, `cron`, `runtime.read`, `runtime.debug_events`, and hidden
    legacy `exec.*` tools).
  - Note on `web.fetch`: although `web.fetch` shares `permanentlyHiddenTool`
    (`mcp/server_inventory.go:625-627`) with cutover `exec.*`/`fs.*` (Tier 0),
    it deliberately stays `@tier 2` (on-demand) per the owner-confirmed
    `(70)=ok` whitelist; pin that intentional asymmetry in the tier test.

- **`ws/doc` MCP tool contract:**
  - Canonical tool name: `doc` (rendered as `ws/doc` / `wsflow/doc` via
    namespace substitution; Tier 0).
  - Input schema (must stay well within `toolSchemaByteCap = 1450 B`):
    ```ts
    /**
     * @tier 0
     * @brief Search visible ws tools or fetch lossless full documentation and TypeScript signature for one tool.
     */
    function doc(args: {
      /** Exact tool name (canonical or advertised alias) to inspect in full. */
      tool?: string;
      /** Case-insensitive keyword search across visible tool names, briefs, and descriptions. */
      query?: string;
      /** Filter visible tools by namespace prefix (e.g. "git", "tickets", "daemon", "conv"). */
      namespace?: string;
      /** Optional catalog tier filter: 0 (direct), 1 (core catalog), or 2 (on-demand). */
      tier?: 0 | 1 | 2;
      /** Caller ws session key for visibility and authority filtering. */
      session_key?: string;
      /** "json" for structured output; compact text by default. */
      format?: string;
    }): string;
    ```
  - Behavior:
    - Single-tool lookup (`tool` set): resolves canonical or advertised alias
      within the caller's visible set (`callDiscoveryTools`) and derives the
      displayed description, namespace-adapted TypeScript signature, and
      parameter rules/types/enums/bounds/required flags directly from that
      visible transformed definition (so per-connection rewrites such as
      `compactToolWithoutSummary` and `agentWorkerTool` are reflected
      accurately without leaking stripped `summary` or lead-only wording),
      consulting the static registry only for metadata absent from the MCP
      schema (`@tier`, `@brief`, return type) — compact text by default;
      structured JSON when `format: "json"`.
    - Discovery/search (`tool` omitted): filters the caller's visible set by
      optional `namespace`, `query`, and `tier`, returning compact grouped
      entries (name, tier, `@brief`) in deterministic sorted order (or JSON
      when `format: "json"`).
    - Strict visibility enforcement: computes visible tools through the same
      authority pipeline as `callDiscoveryTools` (`filteredToolsFor` +
      `permissionRefusal` + `sessionToolAccess` + `companionPostureRefusal` +
      `convAccessRefusal`, defaulting to `roleLeaf` when no recognized key is
      supplied, and preserving `agentWorkerTool` / `compactToolWithoutSummary`
      transformations). Hidden, opt-in-off, or unauthorized tools MUST NEVER be
      listed, matched by `query`, or returned by `tool`; requesting an
      unauthorized or nonexistent tool returns the same non-leaking refusal.
      The `ferrule` obscurity invariant (`mcp/server.go:176-184`) remains
      intact: `ws/doc` exposes no descriptive secret beyond its existing
      `tools/list` text.
    - Wiring: read-only (`readOnlyRefusedTool("doc") == false`), allowed in
      `noAgentMode`, included in `ChildSafeWSTools` / `AgentWSTools`
      (`wsagent/builtin.go`), `companionBodyBaseAllows`,
      `companionBodyPhonePostureAllows`, `companionWorkAllowsWithoutApproval`
      (`mcp/server_inventory.go`), `AgyBackend.DirectTools` (`wsagent/agy.go`)
      and `isDirectTool` (`mcp/server_exec_cutover.go`), and added to
      `agents-plugin-wsflow/runtime.json` with regenerated embedded package
      assets (`scripts/generate-package-assets.py`).

- **Preserve all Go-side dynamic post-processing:**
  `filteredToolsFor`, `publicToolDefinition` (namespace substitution &
  `toolAliasTable` aliases), `agentWorkerTool`, `compactToolWithoutSummary`,
  `handlerOwnedArguments` (`spec_stem`, `sparse_paths`, `payload`, adapter
  relogin fields), `hostedSessionKeyRule` (`toolDeclaresSessionKey`),
  `_meta["antigravity/alwaysLoad"]`, and `AgyBackend.DirectTools` stay in Go
  and are preserved unchanged in behavior.

- **Companion allowlist gap fix (`project_tree`):**
  Change `"project.tree"` to `"project_tree"` in `companionBodyBaseAllows`
  (`mcp/server_inventory.go:67`) and `companionWorkAllowsWithoutApproval`
  (`mcp/server_inventory.go:162`), and add a unit test asserting every named
  tool in companion allowlists resolves to a canonical registered tool in
  `tools()`.

- **Compatibility tier: T0 (transparent, patch-safe):**
  Under `ai-docs/manuals/release-compatibility.md`:
  - **Forward (old caller / old skill text -> new daemon):** All 151
    pre-existing tools keep identical names, schemas, `required` lists, enums,
    `additionalProperties`, `handlerOwnedArguments`, and `hostedSessionKeyRule`
    auto-fill behavior (verified by 100% golden parity test against pre-migration
    `tools()`; dispatch and precheck remain in `mcp/server_dispatch.go:14-519`,
    `mcp/tool_arguments.go:32-180`, `mcp/hosted_key.go:22-66`,
    `mcp/server_inventory.go:341-436`). `doc` is strictly additive. Fixing
    `project.tree` -> `project_tree` (`mcp/server_inventory.go:67,162`) enables
    an already-canonical read-only tool (`mcp/server_schemas.go:271`) for
    companion sessions with no removal or schema break.
  - **Backward (new caller -> old daemon):** This ticket does not switch
    prompts or harnesses into code mode (that is Ticket 2); existing sessions
    and playbooks continue using existing tools unchanged. An explicit call to
    `doc` against an older daemon receives the standard unknown-tool refusal
    with zero state writes (`agents-plugin-tool/internal/mcp/server_dispatch.go#L517-L519`).
  - **Stores / hello / manifests:** Zero changes to SQLite schemas, ring files,
    `/mcp` hello protocol, or config manifests. `agents-plugin-wsflow/runtime.json`
    receives only the additive `"doc"` entry matching `LeadToolNames()`
    (`mcp/server_inventory.go:304-334`).
  Reconfirm this T0 verdict against the final implemented diff.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

- **100% golden parity on pre-existing tools:** Reverse-generated `tools/list`
  JSON definitions for all tools present at the implementation base commit (151
  at `develop` `0def3e02`; include any concurrent domain/opt-in tools such as
  `ext.chat.*` or `worker.bootstrap` under Tier 2 if they land first) must
  match the captured pre-migration `tools()` output with zero semantic or
  structural drift (including `required`, `enum`, `type`, `nullable`, `anyOf`,
  `oneOf`, `additionalProperties`, bounds, `default`, and descriptions).
- **Concrete Go types and per-call freshness:** Generated `tools()` definitions
  must either emit fresh values per call preserving the concrete Go types
  (`map[string]string` for string properties, `[]string` for `required`) or
  update `agentWorkerTool` (`mcp/agent_tools.go:581`) and
  `appendRequiredString` (`mcp/server_schemas.go:418`) to be type-tolerant
  while still returning isolated non-shared maps so in-place post-processing
  (`withSessionKeyToolSchemas`, `agentWorkerTool`) never silently skips
  rewrites or mutates shared state across calls.
- **No secondary drift on `compact.summary`:** Wire `wscompact.LeadSummarySchema()`
  (`wscompact/summary.go:130-144`) via the shared-fragment reference hook (or
  enforce equality with `wscompact.LeadSummarySchema()` in a unit test) so
  `compact.summary` never drifts from `ProseFields()` / `maxRereads`.
- **Schema byte cap:** Every listed tool — including `ws/doc` — must fit under
  `toolSchemaByteCap = 1450` B (`TestListedToolSchemasFitByteCap`, both `ws`
  and `wsflow` namespaces, lead and forwarding worker, cutover and non-cutover).
- **Zero runtime TS/Node or disk I/O:** Generated Go tables compile directly
  into `ws-mcp`; `tools/list`, `@brief` catalog rendering, and `ws/doc` execute
  purely in memory with zero per-call file I/O and zero subprocesses
  (`ai-docs/manuals/performance.md`).
- **Strict non-leaking `ws/doc`:** `ws/doc` must never reveal tool names,
  descriptions, or schemas hidden by role, permission level, companion posture,
  opt-in flags (`daemon.*`, `conv.*`), cutover flags, or agentless mode.
- **Downstream-neutral shipped text:** Every `@brief`, JSDoc description, and
  `ws/doc` message is shipped text and must satisfy
  `ai-docs/manuals/shipped-surface-boundary.md` (no devenv-only ticket stems,
  commit hashes, or repo-internal paths).
- **Out of scope (deferred to Ticket 2 `261203-feat-mcp-ws-do-dsl-and-code-mode`):**
  The `ws/do` JS sandbox/DSL tool, code-mode toggle/config knob, prompt
  injection cutover, and `tools/list` code-mode slimming belong exclusively to
  Ticket 2. Do not alter existing `tools/list` filtering behavior when code
  mode is off (beyond adding `ws/doc` as a new tool).
- **Do not reopen settled decisions:** `(63)=a`, `(64)=c`, `(65)=a`, `(68)=a`,
  and `(70)=ok` are owner-confirmed.

## Prior Decisions

- 58624d02 (2026-12-02, commit): "Rig Studio fs.* schemas do not declare session_key; callFS/callFSWrite fall back to hostedSessionKey when isRigStudioConnection() is true" — bearing: constrains
- de0e77b2 (2026-12-02, commit): "studio.* tools are hidden from the shipped runtime.json capabilities inventory, the same way fs.* is hidden." — bearing: constrains
- 9a1334e2 (2026-11-30, commit): "Unified ws/compact advertised schema to summary only (removing lead_summary from tools/list), while silently accepting legacy lead_summary" — bearing: constrains
- 5768a021 (2026-11-29, commit): "Listing is gated per tool by convToolListedFor, applied in filteredToolsFor and isDirectTool" — bearing: constrains
- f171bd22 (2026-06-25, commit): "Kept wsflow behavior mode-aware by advertising config.tuning but omitting full-ws-only knobs from the no-agent catalog." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/server_schemas*.go, agents-plugin-tool/internal/wsagent/builtin.go, agents-plugin-tool/internal/wsagent/agy.go, agents-plugin-wsflow/runtime.json |
| scope.surface | public-interface | New doc MCP tool and generated tools/list schemas; catalog API consumed by Ticket 2 |
| scope.new_public_symbol | yes | doc MCP tool; handleDoc is internal |
| scope.new_type_contract | yes | doc input schema and generated TypeScript input/output declarations; Phase 1 catalog API |
| scope.test_surface | new-files | New golden snapshot, codegen freshness, catalog and doc tests planned; existing agents-plugin-tool/internal/mcp/tool_schema_size_test.go and agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py |
| complexity.reuse_points | confirmed | Read callDiscoveryTools and filteredToolsFor in agents-plugin-tool/internal/mcp/server_inventory.go#L341-L436; alias mapping and hostedSessionKeyRule also read |
| complexity.side_effect_risk | moderate | Generated definitions feed precheck and hosted key filling for existing mutating tools, despite doc being read-only |
| risk.correctness | high | Lossless migration must preserve required fields, unions, enums and dynamic role transformations across the entire schema inventory |
| risk.fit | high | New TypeScript source format, Go generator, catalog API and consumer boundary span multiple modules |
| risk.test | high | Golden parity, drift detection and broad authority matrix must distinguish static schema parity from dynamic visibility |
| risk.security_or_contract | high | Documentation must not disclose hidden tools or weaken role, permission, companion and opt-in gates |

## Phases

### Phase 1: TypeScript SoT, Go codegen, 100% golden parity, and 2-tier catalog/detail registry

Capture a golden snapshot of the current `tools()` output at the
implementation base commit (151 tools at `develop` `0def3e02`, including
dynamic enum/fragment resolution and `withSessionKeyToolSchemas`; absorb any
concurrently landed Tier 2 domain/opt-in tools if rebased onto a newer base)
before migrating schemas. Author the TypeScript `.d.ts` SoT covering all
existing tools (with `@tier`, `@brief`, full JSDoc/parameter docs, input/output
types, and JSON Schema metadata tags where needed for `anyOf`/`oneOf`/bounds/
defaults/`additionalProperties`/shared Go enums and schema fragments such as
`wscompact.LeadSummarySchema()`) and build the Go codegen tool that generates:

1. The reverse-generated MCP `tools/list` Go definitions consumed by `tools()`
   (retiring the hand-coded schema map literals across `server_schemas*.go` and
   tool-definition builders while preserving per-call map isolation, concrete
   type compatibility, and dynamic Go post-processing in `filteredToolsFor`,
   `agentWorkerTool`, `compactToolWithoutSummary`,
   `withSessionKeyToolSchemas`, `handlerOwnedArguments`, and
   `hostedSessionKeyRule`).
2. The compiled 2-tier `@brief` TS catalog + Go filtering/rendering API
   (omitting repeated `session_key`/`format`, accepting caller visibility sets,
   namespace rewriting, and alias mapping) ready for Ticket 2.
3. The compiled lossless detail registry (full descriptions, parameter metadata,
   return types, TS signatures, and tier annotations) ready for Phase 2's
   `ws/doc`.

Verify:
- **100% golden parity test** proving reverse-generated `tools()` matches the
  captured pre-migration JSON output identically (deep equality across all
  properties, `required`, `enum`, `type`, `anyOf`, `oneOf`,
  `additionalProperties`, bounds, and descriptions), plus a parity check
  against `wscompact.LeadSummarySchema()` and a mutation-isolation /
  forwarding-worker check (`agent_tools_test.go`) confirming `agentWorkerTool`
  and `withSessionKeyToolSchemas` behave identically across repeated calls.
- **Codegen freshness / drift test** inside `go test ./internal/mcp` confirming
  the checked-in generated Go output matches the `.d.ts` SoT without stale
  edits, plus TypeScript syntax validation (`tsc --noEmit` on the `.d.ts` SoT
  in verification).
- **Tier completeness and byte-budget test** confirming every tool has an
  explicit tier (`0`, `1`, or `2`), Tier 1 contains the exact 49 confirmed
  tools (excluding Tier 0 direct `whiteboard.update`), `web.fetch` is pinned
  as deliberate Tier 2, and measuring the rendered 2-tier `@brief` TS catalog
  byte size (full lead surface ~26–28 KB; Tier 1 lead ~11–12 KB; worker
  role-filtered Tier 1 ~6–7 KB).
- Existing `internal/mcp` schema, alias, argument-precheck, agent worker
  rewrite, byte-cap (`TestListedToolSchemasFitByteCap`), and `internal/wsagent`
  tests remain green on `w5090`.

### Phase 2: `ws/doc` MCP tool, strict visibility gating, runtime wiring, and `project_tree` fix

Depends on Phase 1's landed TS SoT, generated tier metadata, and lossless
detail registry.

1. Declare `doc` (`@tier 0`) in the TS SoT and regenerate the compiled Go
   artifacts.
2. Implement `handleDoc` in `internal/mcp` and wire dispatch in
   `server_dispatch.go`:
   - Support single-tool lossless lookup (`tool`, accepting canonical name or
     advertised alias), keyword search (`query`), namespace filter
     (`namespace`), tier filter (`tier`), and default grouped overview. Build
     the rendered description, TypeScript parameter signature, and parameter
     list from the caller's visible transformed definition returned by
     `callDiscoveryTools`, consulting the static registry only for `@tier`,
     `@brief`, and return type.
   - Default to compact readable text; emit structured JSON on `format: "json"`.
   - Enforce strict visibility via `callDiscoveryTools` (reusing the exact
     role, permission, companion marker/posture, opt-in `daemon.*`/`conv.*`,
     cutover `exec.*`/`fs.*`, Rig Studio, `agentWorkerTool`,
     `compactToolWithoutSummary`, and `noAgentMode` gates; unkeyed callers
     resolve as `roleLeaf`). Never leak hidden or unauthorized tools; preserve
     `ferrule` obscurity.
   - Preserve `hostedSessionKeyRule` auto-fill and mailbox piggyback behavior.
   - Serve purely from compiled in-memory data (zero per-call file I/O).
3. Wire `doc` into:
   - `wsagent/builtin.go` (`ChildSafeWSTools`, hence `AgentWSTools`),
   - `mcp/server_inventory.go` (`companionBodyBaseAllows`,
     `companionBodyPhonePostureAllows`, `companionWorkAllowsWithoutApproval`),
   - `wsagent/agy.go` (`DirectTools`) and `mcp/server_exec_cutover.go`
     (`isDirectTool`),
   - `agents-plugin-wsflow/runtime.json` and regenerated embedded package
     assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py`).
4. Fix the companion allowlist mismatch: replace `"project.tree"` with
   `"project_tree"` in `companionBodyBaseAllows` (`mcp/server_inventory.go:67`)
   and `companionWorkAllowsWithoutApproval` (`mcp/server_inventory.go:162`),
   and add a regression test pinning that every literal tool name in companion
   allowlists exists in `tools()`.

Verify:
- Unit and stdio/dispatch tests for `ws/doc`:
  - Single-tool lookup (canonical and sanitized alias), keyword search,
    namespace filter, tier filter, default overview, text vs `format: "json"`.
  - Strict visibility matrix: lead vs delegate vs leaf vs unkeyed caller,
    read-only worker, `noAgentMode`, companion-body (normal and phone posture),
    companion-work, Rig Studio, `daemon.*`/`conv.*` opt-in off vs on, cutover
    off vs on, forwarding worker (`agentWorkerTool` wording), and
    `compactAdvertisesSummary` on vs off — asserting unauthorized/hidden tools
    never appear in search/list results and return a non-leaking refusal on
    exact lookup.
  - `TestListedToolSchemasFitByteCap` passes including `doc` under both `ws`
    and `wsflow` namespaces.
  - Companion allowlist regression test covering `project_tree` (allowed for
    companion-body and approval-free for companion-work) and validating all
    allowlist tool names against `tools()`.
  - `python3 -m unittest discover agents-plugin-wsflow/tests` (including
    `test_wsflow_runtime_contract.py`), `generate-package-assets.py --check`,
    and final broader `-race` Go test gate on `w5090`; record commands and
    output in `### Result`.
