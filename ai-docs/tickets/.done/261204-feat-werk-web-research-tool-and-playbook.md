---
title: Werk 전용 web.research(prompt) 도구 및 playbook-web-research 위임 검색 추가
related:
  261122-feat-ws-web-tools: existing provider web_search and Werk web.fetch foundation
  261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks: ephemeral helper pool pattern extended with search-only capability
  261204-feat-tier-routing-triage-group-split: recent precedent for specialized playbook tier-role routing
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c411a5ce1504c33e
sage-review-completeness-reviewed: c411a5ce1504c33e
completed: 2026-12-05
---

# Add Werk-Only `web.research(prompt)` MCP Tool and Dual-Exposed `playbook-web-research`

## Background

Werk workers running against OpenRouter or OpenAI-SIWC can receive provider-side native web search when enabled and budget remains; OpenRouter defaults on, while OpenAI-SIWC requires explicit opt-in (agents-plugin-tool/internal/werk/responses.go#L355-L369; agents-plugin-tool/internal/wsconfig/werk_web_search.go#L20-L27; agents-plugin-tool/internal/werk/web_search.go#L33-L90), and trusted hosted Werk conversations can list and invoke `ws/web.fetch` subject to current authority and tool filtering (agents-plugin-tool/internal/mcp/server_web.go#L14-L31; agents-plugin-tool/internal/wsagent/werk.go#L61-L86; agents-plugin-tool/internal/mcp/server_inventory.go#L419-L458). However, Werk workers running on local OpenAI-compatible endpoints (such as vLLM / Qwen / Ollama, where `cfg.Dialect = "local"` in `internal/wsagent/werk_loop.go:294-308`) have **no web search capability** at all.

The bundled `explore` playbook is scoped to evidence from the supplied checkout and requests checkout-relative citations; it does not declare an external documentation lookup contract (agents-plugin-wsflow/rsrc/explore/explore.md). Using a local Werk model for external documentation lookup leaves that task without native provider search, while routing all checkout investigation to cloud harnesses wastes local capacity. Additionally, if a lead wants pure external web research without touching the local checkout, forcing it through a local Werk `explore` worker would introduce an unnecessary 2-hop chain.

This ticket adds a dedicated web-research playbook (`agents-plugin-wsflow/rsrc/web-research/web-research.md`, role `playbook-web-research`) backed by a search-only sandboxed helper, exposed both directly to leads (`agent.spawn_playbook(playbook: "web-research", ...)`) and transparently to searchless local Werk workers as the `ws/web.research(prompt)` MCP tool (model spelling `web_research`) with `exec.shell`-style 90-second sync-to-async promotion.

## Decisions

1. **Werk-only MCP sugar delegating to a web-capable lightweight agent (`(2295)=c`):**
   - Local Werk workers invoke a daemon-mediated MCP tool that spawns an ephemeral helper on a web-search-capable harness (Claude, Codex, AGY, or OpenRouter/OpenAI-SIWC Werk) rather than requiring external search API keys (Brave/Tavily/SearXNG).
   - Preserves zero-config usability using existing subscriptions, works for `read-only` leaf Werk workers without `agent.spawn` permission, and keeps raw SERP/HTML out of the local model's context window by returning a concise cited synthesis.
   - Rejected: requiring external search API keys as the primary path; hard-splitting `explore` without giving local Werk workers mid-task web lookup.

2. **Dual exposure — Werk MCP sugar AND direct lead playbook (`(2296)=a`):**
   - Bundle `agents-plugin-wsflow/rsrc/web-research/web-research.md` with `tier-role: playbook-web-research`.
   - Local Werk workers call `web.research(prompt)` transparently via MCP; leads performing pure external web research call `agent.spawn_playbook(playbook: "web-research", ...)` directly to avoid a 2-hop local-Werk -> web-helper chain.
   - Rejected: hiding `web-research` exclusively inside Werk MCP (would keep 2-hop latency for pure web research); making search APIs primary with agent delegation as fallback.

3. **Tool & parameter naming — `web.research(prompt)` + `playbook-web-research` (`(2298)=a`):**
   - Canonical MCP tool name: `web.research` (provider spelling `web_research` via `ToolNameSchemeSanitize`, `internal/wsagent/werk.go:76-78`).
   - Single required parameter: `prompt: string` (self-contained research brief including versions, constraints, and desired citations).
   - Tool description explicitly guides the caller to send one self-contained brief (helper has no access to local files/shell) rather than firing rapid-fire keyword fragments.
   - Keeps `web.search(query)` cleanly reserved for fast, cheap, single-shot provider/API SERP lookups, avoiding semantic collision and LLM keyword-spam reflexes.
   - Rejected: `web.search(query)` / `web.search(prompt)` (triggers cheap single-shot SERP reflex and collides with OpenRouter/OpenAI/future API search); `web.research(question)` (weaker delegation framing than `prompt`).

4. **Activation, budget, and 90s sync-to-async promotion (`(2297)=a` modified):**
   - **Activation (`auto` default):** Automatically expose `web.research` ONLY on Werk sessions whose endpoint lacks native provider web search (e.g., `cfg.Dialect != ""` / local endpoints, or when provider search is disabled/unavailable). Support explicit config mode (`auto` | `off` | `always`, default `auto`) via dedicated config keys following `internal/mcp/werk_web_search_config.go`.
   - **Turn budget:** Default max `2` invocations per turn (configurable, matching `werk_web_search_max_uses`). Charge **1 use at invocation time** (including failed attempts and in-flight async calls); refuse a 3rd concurrent or sequential invocation in the same turn with a clear budget error. Do NOT reuse the provider search reserve-all-and-refund algorithm (`internal/werk/web_search.go:80-110`).
   - **Sync-to-async promotion (no 90s hard kill):** Wait up to **90 seconds** synchronously for completion. If the helper finishes within 90s, return the synthesized cited result inline. If still running at 90s, promote to async without killing the helper — mirroring `exec.shell` (`internal/execjob/hosted_launch.go:341-409`) — returning `{ status: "running", id: "<id>", ... }` plus explicit no-poll/end-turn guidance, and automatically waking/delivering completion to the caller (including read-only leaf Werk workers) when done.
   - **Lifecycle & cancellation:** Async research jobs must hold worker reports / prevent premature sleep (matching `internal/wsagent/exec_lifecycle.go:68-73`) and run under a parent-lifetime context distinct from the MCP call context so parent session close/interrupt cascades cancellation to in-flight helpers.
   - Rejected: hard-killing helpers at 90s (wastes already-spent remote tokens); opt-in `off` default; exposing on OpenRouter/OpenAI endpoints by default when provider search is already active.

5. **Tiered web-only sandbox, anti-recursion, zero-config routing, and ephemeral UX (`(2303)=a`, `(2304)=a`):**
   - **Tiered sandbox across all 4 harnesses (`(2303)=a`):** Keep all four web-capable harnesses (`claude`, `codex`, `agy`, OpenRouter/OpenAI-SIWC `werk`) with tiered enforcement applied to BOTH the Werk MCP helper and direct `agent.spawn_playbook(playbook: "web-research", ...)`:
     - *Shared floor (all 4 harnesses, ephemeral & direct):* Hard `read-only` authority ceiling (clamping any higher requested authority in `internal/wsagent/agent_playbook.go:38-45`), working directory (`cwd`) bound unconditionally to an **empty daemon-owned scratch directory** (never the caller's repo checkout; reject/ignore caller `cwd`/`worktree`), and **zero WS/MCP/shell/spawn tools** (stripping all `ChildSafeWSTools` / `fs.*` / `git.*` / `tickets.*` / `exec.*` / `agent.spawn*` / `mailbox.*` and user MCP servers; direct `agent.spawn_playbook` children report via turn completion without WS tools, exempting `WebResearchOnly` direct spawns from `MCPSession == nil` guards at `runner_process.go:343`, `codex.go:147`, `agy.go:268`, and nil-guarding `werk_loop.go:279` (`(2308)`, announced)).
     - *Hard web-only tool allowlist:* **Claude** (`internal/wsagent/claude.go:300-405`) passes `--tools WebSearch,WebFetch`, `--allowedTools WebSearch WebFetch`, `--strict-mcp-config`, `--permission-mode dontAsk`, `--disallowedTools Skill`; **OpenRouter/OpenAI-SIWC Werk** (`internal/wsagent/werk_loop.go`) enables native provider web search via an explicit `WebResearchOnly` option with zero WS tools attached.
     - *Codex & AGY enforcement + documented residual:* **Codex** (`internal/wsagent/codex.go:147,161-172,405-429`) sets `sandbox: read-only`, `web_search: "live"`, `features.shell_tool: false`, `agents.enabled: false`, `features.apps: false`, `features.plugins: false`, disables all MCP servers (relaxing the `codex.go:147` `MCPSession` requirement for `WebResearchOnly` direct spawns so zero ws-mcp attaches), and runs in the empty scratch `cwd`. **AGY** (`internal/wsagent/acp_process.go:121-125,220-223`, `acp_mapper.go:497-520`) runs in cutover/read-only mode with `mcpServers: []`, empty scratch `cwd`, and a narrow `acpMapper` web-research permission allowlist that auto-approves ONLY web-search/web-read tool permission requests while auto-denying (`reject_once`) all other permission requests. **Known residual:** Codex and AGY have no CLI/ACP mechanism to strip built-in read-only file tools from the model's tool list; mitigation relies on empty scratch `cwd` + `read-only` + zero shell/spawn/MCP + playbook prompt.
     - Rejected: restricting accepted harnesses strictly to Claude and OpenRouter/SIWC Werk (would exclude Codex-only and AGY-only users).
   - **Zero-config default routing & anti-recursion (`(2304)=a`):** Keep `playbook-web-research` unparented (no `tier-parent:`, decoupled from `explore`, no new `TierGroups` entry). Validate the resolved target on EVERY path — both `web.research` and direct `agent.spawn_playbook` including explicit `<group>` overrides (`internal/mcp/agent_playbook.go:101-107`):
     - If an **explicit** user override (`agent.tier_routing` node override or explicit `<group>` on `agent.spawn_playbook`) resolves to a searchless local Werk endpoint, **fail fast** with an actionable anti-recursion diagnostic error naming the misconfigured route.
     - If **unconfigured** and default `@caller.small` fallthrough lands on a searchless local Werk endpoint, deterministically auto-select a web-capable `small` target: (1) parent/root lead session's harness if web-search-capable and available -> else (2) first available/authenticated web-capable harness in deterministic precedence (`claude` -> `codex` -> `agy` -> OpenRouter/OpenAI-SIWC `werk`) -> else fail with an actionable config error instructing the user to configure `agent.tier_routing` for `playbook-web-research`. (In `auto` mode, `tools/list` still gates purely on `!providerSearchEligible` without live auth probes per `performance.md`; missing fallback surfaces on invocation.)
     - Rejected: lead-harness-only fallback (breaks zero-config when the lead itself runs on local Werk); requiring explicit `agent.tier_routing` before activation.
   - **Ephemeral UX & compaction isolation:** Werk MCP helper runs as an ephemeral internal helper (not polluting the main session rail or `#agpop`), while keeping existing compaction/summarizer/Rig Studio ephemeral helpers (`internal/wsagent/werk_loop.go:294-308`, `werk_compaction_summary.go`) strictly search-disabled.

6. **Compatibility tier — T0 transparent:**
   - **Forward (older config/callers -> new daemon):** Additive MCP tool (`toolsot/02_execution.d.ts` -> `tools_generated.go`), additive bundled playbook (`rsrc/web-research/web-research.md`), additive config keys inside `Config.Overrides` (`agents-plugin-tool/internal/wsconfig/config.go#L47`), and additive tier-role node inside `tier_routing` (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L95-L109,376-386`). No new `TierGroups` entry, no new `TierRouting` JSON fields (`ParseTierRouting` uses `DisallowUnknownFields`, `agents-plugin-tool/internal/wsconfig/tier_routing.go#L137-L146`), and no new config-manifest schema fields (strict manifest parsing in `ai-docs/manuals/config-settings-ui.md:63`, `agents-plugin-tool/internal/mcp/config_manifest.go#L172-L185`).
   - **Backward (new config -> older binary):** New config keys are ordinary `Overrides` map entries ignored by older readers and preserved across older rewrites (`agents-plugin-tool/internal/wsconfig/config.go#L47`, `agents-plugin-tool/internal/wsconfig/resolver.go#L339-L358`, matching `release-compatibility.md` row 26). A stored `nodes["playbook-web-research"]` override in `agent.tier_routing` decodes as a `TierNodeUser` on older binaries and is preserved intact on save (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L387-L397`). Old servers reject unknown tool calls (`agents-plugin-tool/internal/mcp/server_dispatch.go#L59,266,585`), so callers rely on live capability/discovery gating (`agents-plugin-tool/internal/mcp/server_inventory.go#L415-L458`) rather than blind invocation.
   - **Legacy bundle collision guard (`(2306)`, announced):** Extend `agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L20-L39` (`validateBundleName` and `targetsBundle`) with a post-bundle packaged-role compatibility map (`tierRolesAfterBundles` including `"playbook-web-research"`) mirroring `tierGroupsAfterBundles`, so any pre-existing stored `agent.tier_routing` defining a bundle named `"playbook-web-research"` keeps loading without failing `TierGraph.validate()` (preventing a T4 regression on upgrade).

7. **Concurrent ephemeral research runner with post-promotion safety timeout (`(2305)`, technical):**
   - Do NOT reuse `EphemeralPool`'s single daemon-wide `fifoLock` slot (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L39-L40,154-162,547-560`) or its `DefaultEphemeralTimeout` (30s). Launch independent ephemeral research helper instances per concurrent invocation (bounded by per-turn budget / concurrency cap) with an explicit post-promotion lifetime safety ceiling (default `5m`, injectable for tests) separate from the `90s` sync promotion window, and add `web_research` to `parallelMCP` (`agents-plugin-tool/internal/werk/agent.go#L174-L183`) so concurrent calls run side by side against the atomic turn budget without head-of-line blocking.
   - Rejected: reusing `EphemeralPool.Execute` directly (serializes all sibling workers and parallel calls on one `ephemeralSlotKey` lock and hard-kills helpers at 30s before the 90s sync window expires).

8. **Built-in Go config registration, per-turn Werk tool refresh, and `BgExecCounts` integration (`(2307)`, announced):**
   - Register the new `agent.*` config keys as built-in Go keys (`werk_web_research_config.go`, `config_registry.go`, `dashboard_settings_config.go`, `dashboard-settings-catalog.json`, and all 11 `wsi18n/tables/*.json` locales) — never in JSON config manifests, because `agents-plugin-tool/internal/mcp/config_manifest.go#L199-L203` reserves `"agent."` for built-in keys and rejects `"agent."` in JSON manifests.
   - Refresh Werk's cached tool list per turn (or on config/search-eligibility generation change) in `werk.Agent.loop` / `loadTools` (`agents-plugin-tool/internal/werk/agent.go#L816-L822,1140-1186`) so live config toggles of `web.research` activation or provider search flags take effect without waiting for an authority change.
   - Aggregate running async research jobs into `Runner.BgExecCounts` (`agents-plugin-tool/internal/wsagent/exec_lifecycle.go#L390-L409`) so session rail `data-busy="1"` and full-idle notifications remain accurate while async research is in flight.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- **Bundled resource path:** Must live at `agents-plugin-wsflow/rsrc/web-research/web-research.md` (`TierRoles` in `internal/wsrsrc/tier_roles.go:22-56` discovers `<name>/<name>.md` only).
- **Do not hand-edit generated schemas:** Edit `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` and regenerate `tools_generated.go` via `go generate`.
- **Keep compaction helpers unchanged:** Enabling native search for the new search-only ephemeral capability must NOT enable native web search on compaction/summarizer/Rig Studio ephemeral sessions (`internal/wsagent/werk_loop.go:294-308`).
- **No host-specific leakage:** Shipped playbook text and MCP guidance must remain downstream-first (`shipped-surface-boundary.md`).

## Prior Art

- MCP TS SoT & generation: `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:356-370`, `server_schemas.go:6`, `server_schemas_workspace.go:4`, `tool_catalog.go:95-118`.
- Trusted Werk web tool admission & inventory: `agents-plugin-tool/internal/mcp/server_web.go:12-55`, `server_exec_cutover.go:142-143`, `server_dispatch.go:162-177,424`, `server_inventory.go:415-475`, `internal/wsagent/werk.go:61-99`.
- Provider search detection & config: `agents-plugin-tool/internal/werk/web_search.go:33-110`, `internal/werk/responses.go:91-119,355-369`, `internal/wsagent/werk_loop.go:268-338`, `internal/wsconfig/werk_web_search.go:12-95`, `internal/mcp/werk_web_search_config.go:9-63`.
- Hosted sync-to-async promotion, completion & leaf liveness: `agents-plugin-tool/internal/mcp/server_exec_hosted.go:48-61,181-186`, `internal/execjob/hosted_launch.go:341-409`, `hosted_notice.go:10-39`, `hosted_types.go:262`, `cmd/ws-mcp/exec_hosted.go:134-147`, `internal/wsagent/exec_seams.go:358-443`, `exec_notice.go:1-54`, `exec_lifecycle.go:1-3,68-73`.
- Ephemeral pool & playbook loading: `agents-plugin-tool/internal/wsagent/werk_compaction_summary.go:14-61`, `ephemeral_pool.go:824-848,1004-1038`, `internal/wsrsrc/tier_roles.go:22-56`, `internal/mcp/agent_playbook.go:121-199`, `internal/wsagent/agent_playbook.go:38-45,100-118`, `playbook_spec.go:24-59`.

## Prior Decisions

- 58624d023 (2026-12-02, commit): "Durable Rig Studio leads (werk) retain PermissionWorkdirWrite across runner_lead_start and bindDurableMCP so fs.edit/fs.write work under workspace-write mode with skills and web search disabled" — bearing: constrains
- bef91e62c (2026-12-02, commit): "Use same resource scan rather than adding reads to hover paths (zero hover file operations)." — bearing: constrains
- 780e3931b (2026-12-01, commit): "Keep the plain agent.spawn schema, wire request, admission order, and dynamic tier behavior intact." — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit): "Passed pool lifetime context (p.ctx) to backend.Start while honoring per-call Timeout cancellation so in-process backends like werkLoop survive across warm turns." — bearing: supports
- c9c26e506 (2026-11-25, commit): "Attach OpenRouter openrouter:web_search (default on, engine exa, max_uses 2, max_results 5) and opt-in OpenAI SIWC web_search (default off, no max_tool_calls) per provider/dialect" — bearing: constrains
- 261122-feat-ws-web-tools (2026-11-25, Decisions): "Search is the provider's server tool; fetch is a ws MCP tool" — bearing: supports
- df4f9d9a7 (2026-11-25, commit): "Explicitly disable server-side web search in startWerkLoop when spec.sessionConfig is nil (private fixed-profile runners) instead of falling back to DefaultWebSearchPolicy" — bearing: constrains
- 2eb404138 (2026-11-23, commit): "Notice admission is serialized per job by noticeMu then h.mu (never the reverse); it waits out a converting job's id publication" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases name agents-plugin-wsflow/rsrc/web-research/web-research.md and agents-plugin-tool/internal/mcp/, wsagent/, wsconfig/, wsi18n/ files. |
| scope.surface | cross-module | New web.research MCP surface crosses MCP admission, wsagent runtime, provider search, packaging and settings. |
| scope.new_public_symbol | yes | web.research(prompt), playbook-web-research and config keys are new caller-visible names. |
| scope.new_type_contract | yes | Phase 2 defines prompt: string and running result with status and id; Phase 1 adds a search-only ephemeral option. |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_web_test.go; internal/wsagent/werk_web_search_test.go; internal/werk/web_search_test.go; internal/wsrsrc/tier_roles_test.go. |
| complexity.reuse_points | confirmed | Read EphemeralPool.startSlot/deriveCallContext, werk compaction pool adapter, (*Hosted).convert and Runner.AdmitCompletion at the Prior Art paths. |
| complexity.side_effect_risk | high | Shared ephemeral runtime and parent cancellation changes can affect compaction and worker liveness. |
| risk.correctness | high | Concurrent invocation admission and ID-before-completion promotion must preserve turn budgets and delivery ordering. |
| risk.fit | moderate | New playbook routing must fit existing role discovery, provider eligibility and shared spawn admission. |
| risk.test | high | Requires deterministic race, cancellation, budget reset and cross-harness isolation coverage across packages. |
| risk.security_or_contract | high | Tiered web-only sandbox must isolate cwd to an empty scratch dir, strip WS/MCP/shell/spawn tools, and enforce hard allowlists on Claude/Werk plus narrow AGY/Codex controls across ephemeral and direct spawns. |

## Phases

### Phase 1: Bundled `web-research` playbook, search-only ephemeral runtime, and configuration

Deliver the standalone `web-research` playbook, tier-role routing, strict search-only sandbox/anti-recursion enforcement, and Settings/i18n wiring so leads can invoke `agent.spawn_playbook(playbook: "web-research", ...)` directly and Phase 2 can build the Werk MCP sugar on top of it.

- **Bundled playbook & packaging:**
  - Add `agents-plugin-wsflow/rsrc/web-research/web-research.md` with `tier-role: playbook-web-research`, declared default size (`small`), **no `tier-parent:`** (unparented so it stays decoupled from `explore`), concise instructions to perform web research, verify versions/dates, and return a structured cited answer (URLs + exact versioned facts; never attempt local file/shell actions).
  - Regenerate wsflow resource manifests and embedded package assets per `wsflow-mirroring.md`.
- **Tiered sandbox ceiling, zero-config routing fallback & anti-recursion guard:**
  - Enforce the Decision 5 (`(2303)=a`) tiered web-only sandbox for BOTH direct `agent.spawn_playbook(playbook: "web-research", ...)` and the new concurrent ephemeral research runner:
    - Clamp authority to `read-only`, bind `cwd` unconditionally to an empty daemon-owned scratch directory (ignoring/rejecting caller repo `cwd`/`worktree`), strip all WS/MCP/shell/spawn tools (including `ChildSafeWSTools` / `fs.*` / `git.*` / `tickets.*` / `exec.*` / `agent.spawn*` / `mailbox.*` and user MCP servers), and exempt `WebResearchOnly` direct spawns from the non-ephemeral `MCPSession == nil` guards at `runner_process.go:343`, `codex.go:147`, `agy.go:268`, and `werk_loop.go:279` (leaving `cfg.WS == nil`).
    - **Claude (`claude.go`):** pass `--tools WebSearch,WebFetch`, `--allowedTools WebSearch WebFetch`, `--strict-mcp-config`, `--permission-mode dontAsk`, `--disallowedTools Skill`.
    - **Werk (`werk_loop.go`):** add an explicit `WebResearchOnly` option so OpenRouter/OpenAI-SIWC research sessions enable native provider web search with zero WS tools — without enabling search for compaction, summarizer, or Rig Studio ephemeral sessions.
    - **Codex (`codex.go`):** set `sandbox: read-only`, `web_search: "live"`, `features.shell_tool: false`, `agents.enabled: false`, `features.apps: false`, `features.plugins: false`, disable all MCP servers (allowing `WebResearchOnly` direct spawns without `MCPSession` at `codex.go:147`), and run in the empty scratch `cwd`.
    - **AGY (`acp_process.go`, `acp_mapper.go`):** run in cutover/read-only mode with `mcpServers: []`, empty scratch `cwd`, and a narrow web-research permission allowlist in `acpMapper` that auto-approves ONLY web-search/web-read tool calls while auto-denying (`reject_once`) all other permission requests.
  - Implement Decision 5 (`(2304)=a`) target resolution & anti-recursion guard across BOTH `web.research` and direct `agent.spawn_playbook` (including explicit `<group>` overrides at `internal/mcp/agent_playbook.go:101-107`):
    - If an explicit override resolves to a searchless local Werk target -> fail fast with an actionable anti-recursion diagnostic error.
    - If `playbook-web-research` is unconfigured and `@caller.small` fallthrough resolves to a searchless local Werk target -> auto-select deterministically: (1) parent/root lead harness at `small` if web-search-capable and available -> else (2) first available/authenticated web-capable harness (`claude` -> `codex` -> `agy` -> OpenRouter/SIWC `werk`) at `small` -> else actionable config error.
  - Add a dedicated concurrent ephemeral research runner (separate from `EphemeralPool`'s single-slot `fifoLock` and 30s `DefaultEphemeralTimeout`) supporting concurrent isolated helper instances up to a safety cap with an explicit post-promotion lifetime ceiling (default `5m`, injectable for tests).
  - Extend `agents-plugin-tool/internal/wsconfig/tier_routing_compat.go` (`tierRolesAfterBundles` in `validateBundleName` and `targetsBundle`) so pre-existing stored bundles named `"playbook-web-research"` keep loading without T4 validation failure.
- **Configuration, Settings UI & i18n:**
  - Add T0 built-in Go config keys (following `internal/mcp/werk_web_search_config.go` & `internal/wsconfig/werk_web_search.go`; do NOT add `"agent."` keys to JSON config manifests, where `"agent."` is reserved by `internal/mcp/config_manifest.go#L199-L203`): activation mode (`auto` | `off` | `always`, default `auto`), per-turn invocation limit (default `2`), and sync promotion window seconds (default `90`, primarily for tuning/testing).
  - Register in `config_registry.go`, `dashboard_settings_config.go`, `dashboard-settings-catalog.json`, and all 11 `wsi18n/tables/*.json` locale tables.
- **Verification:**
  - Unit tests for `TierRoles` discovery of `web-research` (unparented, `small`), `tier_routing_compat_test.go` legacy bundle collision guard for `"playbook-web-research"`, wsflow package/mirror contract tests, `wsi18n` table completeness tests, tiered sandbox args/config across all 4 harnesses (Claude `--tools`/`--allowedTools`, Codex `web_search: "live"` + no MCP + scratch `cwd`, AGY narrow web-search permission allowlist + scratch `cwd`, Werk `WebResearchOnly`), direct `agent.spawn_playbook` authority clamping + WS-tool stripping + scratch `cwd`, zero-config fallback precedence (lead -> `claude` -> `codex` -> `agy` -> OpenRouter/SIWC `werk`) vs fail-fast on explicit local-Werk overrides (including `<group>` overrides), and isolation confirming compaction ephemeral sessions remain search-disabled.

### Result (bb472be) - 2026-12-05

- **Landed commits:** `85fc1d1` (bundled `rsrc/web-research/web-research.md`, regenerated manifest/embedded assets, `tier_routing_compat.go` legacy bundle collision guard, built-in Go `agent.werk_web_research*` config keys, Settings UI catalog, all 11 `wsi18n` locales), `5d25a6e` (tiered 4-harness web-only sandbox across Claude/Codex/AGY/Werk, direct `agent.spawn_playbook` clamping/WS-tool stripping/scratch `cwd`, T0 `Record.WebResearchOnly` + `PlaybookWebResearchOnlyMarker`, shared `ResolveWebResearchTarget` zero-config fallback & anti-recursion guard), `868fa65` (concurrent ephemeral `web_research_runner.go` with atomic per-turn budgets, sync-to-async promotion, 5m post-promotion ceiling, leaf liveness/`BgExecCounts`/`AdmitCompletion`/parent cancellation), plus `d87b6e5` (3 missing `agent.werk_web_research*` entries in `wsconfigservice/transfer_portability.go`) and `bb472be` (lite-review fixes: `DeferPublication`/`ReleasePublication` runner hook and atomic `turnGen` interrupt admission fence).
- **Decisions & deviations:**
  - Unconfigured `werk` fallback checks the configured `werk` size slot before sorted configured bundles and never invents a cloud model or repurposes a local model ID.
  - Added an additive T0 `web_research_only` field plus system-prompt marker so newer runners recover the sandbox across unknown-field-stripping writers without a store-version bump.
  - Because `agents-plugin-wsflow/rsrc/web-research/web-research.md` does not declare a `WorkflowLang` template placeholder, the caller appends canonical `wsagent.WorkflowLanguageInstruction` when absent.
  - AGY native web tool permission names are covered by deterministic synthetic ACP permission-gate tests because no real AGY web permission transcript fixture exists in the repo.
- **Verification:**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` -> pass (re-verified on `bb472be`).
  - `python3 -m unittest discover agents-plugin-wsflow/tests` -> pass (206 tests, 3 skipped; unchanged since `d87b6e5`).
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsi18n ./internal/wsconfigservice` -> pass (`4.707s`, `0.777s`; unchanged since `d87b6e5`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsrsrc ./internal/wsconfig ./internal/wspackage` -> pass (`5.683s`, `30.036s`, `3.188s`; unchanged since `d87b6e5`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsagent -run 'Test.*(WebResearch|Interrupt|CloseConversation|ExecLifecycle|BgExec|AdmitCompletion|Playbook|Werk|Claude|Codex|Agy|ACP)' -skip '^TestOrphanNativeCodexAgeAndSuffixProtection$'` -> pass (`128.947s` on `bb472be`; excluded test is a confirmed pre-existing baseline failure on `3bd59d9`).
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil` -> pass (`2.481s` on `bb472be`; zero `time.Sleep` added).
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` -> pass (exit 0 on `bb472be`).
  - `TestCommonCodeHasNoHarnessNameBranch` carries the exact 5 pre-existing baseline violations in unchanged `wsagent/backend.go` and `wsdashboard/account_slot_signin.go` (0 new violations).
- **Unresolved / deferred:** None.

### Phase 2: Werk-only `web.research(prompt)` MCP tool, invocation budget, and 90s sync-to-async promotion

Expose `ws/web.research(prompt)` to eligible Werk workers backed by Phase 1's ephemeral `web-research` runtime, with per-turn invocation caps and `exec.shell`-grade sync-to-async promotion and leaf liveness.

- **MCP surface & caller-aware admission:**
  - Add `web.research({ prompt: string })` to `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` with a clear self-contained-brief description and regenerate `tools_generated.go`.
  - Wire `web.research` into `server_schemas_workspace.go`, `server_web.go`, `server_exec_cutover.go`, `server_dispatch.go`, `server_inventory.go` (both normal and Code Mode discovery), and `WerkBackend` (`internal/wsagent/werk.go`).
  - Gate listing AND invocation on eligible Werk sessions: `auto` exposes `web.research` only when the Werk session lacks native provider web search (`!providerSearchEligible`); `always` exposes on all Werk sessions; `off` hides and refuses it. Never expose to non-Werk harnesses (Claude/Codex/AGY already have native web search and call `playbook-web-research` directly if needed).
  - Refresh Werk's cached tool list per turn (or on config/search-eligibility change) in `werk.Agent.loop` / `loadTools` (`agents-plugin-tool/internal/werk/agent.go#L816-L822,1140-1186`) so live config toggles of `web.research` activation or provider search flags take effect immediately, and add `web_research` to `parallelMCP` (`agents-plugin-tool/internal/werk/agent.go#L174-L183`).
- **Per-turn invocation budget:**
  - Enforce a dedicated per-turn counter charged **1 per invocation** at call admission (under lock, before spawning) — covering completed, failed, and in-flight async calls. Refuse calls beyond the configured limit (default `2`) cleanly, including concurrent 3rd calls.
- **90s sync-to-async promotion, leaf liveness & cancellation:**
  - Launch each ephemeral `web-research` helper as an independent concurrent instance (not serialized through `EphemeralPool`'s single-slot `fifoLock`) under a **parent-lifetime context** (distinct from the MCP call context) wired to parent session close and interrupt cancellation, bounded by an explicit post-promotion lifetime ceiling (default `5m`, injectable for tests; never `DefaultEphemeralTimeout = 30s`).
  - Wait synchronously up to the promotion window (default `90s`, injectable for fast deterministic tests).
  - If completed before the window expires, return the cited answer inline.
  - On window expiry, promote without stopping the helper: lock and publish the job ID *before* releasing any racing completion notice (mirroring `(*Hosted).convert` in agents-plugin-tool/internal/execjob/hosted_launch.go#L368-L409), returning `{ status: "running", id: "<id>" }` with explicit end-turn / no-poll guidance.
  - Integrate running async research jobs with leaf report holding / sleep prevention (`internal/wsagent/exec_lifecycle.go` pattern), `Runner.BgExecCounts` (`agents-plugin-tool/internal/wsagent/exec_lifecycle.go#L390-L409`) so rail `data-busy="1"` and full-idle notifications stay accurate, and generation-checked `Runner.AdmitCompletion` wake-up delivery (`exec_seams.go:358-443`) so even `read-only` leaf Werk workers stay alive until completion and receive results automatically without polluting the session rail or `#agpop`.
- **Verification:**
  - Event-driven Go tests (using injectable windows/fake backends, zero wall-clock sleeps per `testing.md`):
    - Visibility & dispatch gating (`auto` on local Werk vs OpenRouter/OpenAI Werk vs non-Werk harnesses; `off` / `always`).
    - Invocation-time budget charging (failed call counts; concurrent 3rd call refused; reset on next turn).
    - Sync completion (<window) returns inline cited result.
    - Sync-to-async promotion race (completion racing with window expiry preserves strict ID-before-completion ordering).
    - Leaf worker report holding & wake-up delivery after promotion; parent interrupt/close cancels in-flight helper cleanly.
    - Ephemeral helper remains hidden from rail/agent popup listings.
    - `go test` across touched packages (`mcp`, `wsagent`, `werk`, `wsconfig`, `wsrsrc`, `wsi18n`, `wspackage`), `GOOS=windows go vet`, and `git diff --check`.

### Result (bb472be) - 2026-12-05

- **Landed commits:** `d87b6e5` (`@tier 0` `web.research(prompt)` in `toolsot/02_execution.d.ts` + byte-idempotent `go generate` for `tools_generated.go`/`tools_golden.json`, `LifecyclePolicy.WebResearchTool` + Werk `WSTools` while leaving `ChildSafeWSTools` untouched, `server_web_research.go` caller-aware admission & zero-I/O atomic Code Mode snapshot & worker config inheritance via `connectionSessionKey`/`rec.WSKey`, `werk.Agent` `parallelMCP` + per-turn `loadTools` refresh, `cmd/ws-mcp` lead/worker proxy and merged dashboard rail counts) and `bb472be` (lite-review fixes).
- **Review & fixes (`code-review-lite`, 1 pass):**
  - Reviewed `3bd59d9..d87b6e5`: 0 Critical, 2 Important, 0 Minor.
  - Fixed both Important findings in `bb472be`: (1) wired `ServeStdio` request-scoped `postWriteHooks` + `DeferPublication`/`ReleasePublication` so promoted completion notices wait until transport response bytes finish writing (covered by deterministic `TestWebResearchRunnerTransportPublicationBeforeCompletion`), and (2) fenced concurrent `RunWebResearch` admission atomically against `Interrupt`'s turn generation with pre-fence, in-actor monotonic re-fence, and post-actor `stopWebResearchUpTo` join (covered by deterministic `TestWebResearchInterruptAdmissionFence` and `TestWebResearchInterruptUnknownOwnerCleansFence`).
- **Decisions & deviations:**
  - Kept native `ChildSafeWSTools` unchanged and granted a registration-scoped allowlist for eligible Werk read-only workers so Code Mode (`ws/do`) and direct discovery stay aligned without exposing `web.research` to non-Werk or search-capable default sessions.
  - Resolved worker config/policy/budget/language identity through `connectionSessionKey` falling back to `rec.WSKey`, letting spawned Werk workers inherit parent session-scoped settings without elevating authority.
- **Verification:**
  - `env -u WS_MCP_NAMESPACE go generate ./internal/mcp/... && git diff --exit-code` -> pass (byte-idempotent; unchanged since `d87b6e5`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/werk` -> pass (`9.159s`; unchanged since `d87b6e5`).
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/mcp -run 'Test.*(Web|Playbook|Settings|Config|Manifest|TransferPortability|TierRouting|CodeMode|ToolCatalog|ToolGolden|ToolsGolden|Inventory|Schema|RigStudio)|TestPackagedTier' -skip '^TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance$'` -> pass (`59.777s` on `d87b6e5`; excluded test is a confirmed pre-existing baseline failure on `3bd59d9`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/mcp -run 'TestWebResearch|TestCodeModeCatalog|TestServeStdio|TestTransferPortability'` -> pass (`50.838s` on `bb472be`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./cmd/ws-mcp -run 'Test.*(Proxy|WebResearch|Exec)'` -> pass (`40.681s` on `bb472be`).
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsagent -run 'Test.*(WebResearch|Interrupt|CloseConversation|ExecLifecycle|BgExec|AdmitCompletion|Playbook|Werk|Claude|Codex|Agy|ACP)' -skip '^TestOrphanNativeCodexAgeAndSuffixProtection$'` -> pass (`128.947s` on `bb472be`).
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil` -> pass (`2.481s` on `bb472be`).
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` -> pass (exit 0 on `bb472be`).
  - `git diff --check 3bd59d9afb6b6452f494767b00ecef6cc46a31e8..HEAD` -> pass (clean on `bb472be`).
- **Unresolved / deferred:** None.


## Resolution (2026-12-05)

Completed Phases 1 and 2 on impl/develop/gout-send-coma: bundled web-research playbook, tiered 4-harness web-only sandbox, zero-config fallback and anti-recursion routing, built-in config/Settings/i18n/portability registration, concurrent ephemeral research runner with sync-to-async promotion and atomic turn budgets, and Werk-only web.research(prompt) MCP tool plus daemon wiring. Independent lite review completed and both Important findings fixed and verified in bb472be.
