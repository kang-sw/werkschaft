---
title: Werk 전용 web.research(prompt) 도구 및 playbook-web-research 위임 검색 추가
related:
  261122-feat-ws-web-tools: existing provider web_search and Werk web.fetch foundation
  261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks: ephemeral helper pool pattern extended with search-only capability
  261204-feat-tier-routing-triage-group-split: recent precedent for specialized playbook tier-role routing
---

# Add Werk-Only `web.research(prompt)` MCP Tool and Dual-Exposed `playbook-web-research`

## Background

Werk workers running against OpenRouter or OpenAI-SIWC already receive provider-side native web search (`internal/werk/responses.go:355-369`), and all trusted Werk workers receive `ws/web.fetch` (`internal/mcp/server_web.go:12-55`, `internal/wsagent/werk.go:61-86`). However, Werk workers running on local OpenAI-compatible endpoints (such as vLLM / Qwen / Ollama, where `cfg.Dialect = "local"` in `internal/wsagent/werk_loop.go:294-308`) have **no web search capability** at all.

Because `explore` (`agents-plugin-wsflow/rsrc/explore/explore.md`) is shared for both local codebase inspection and external documentation lookup, routing `explore` to a local Werk model breaks external documentation lookup, while routing all `explore` calls to cloud harnesses wastes local capacity. Additionally, if a lead wants pure external web research without touching the local checkout, forcing it through a local Werk `explore` worker would introduce an unnecessary 2-hop chain.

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

5. **Strict sandbox, anti-recursion, and ephemeral UX:**
   - Both the Werk MCP helper and direct lead `agent.spawn_playbook(playbook: "web-research", ...)` enforce a hard capability ceiling: `read-only`, no local filesystem tools, no shell/exec tools, no child spawning — web search / web reading only. Frontmatter alone is insufficient because `internal/wsagent/agent_playbook.go:38-45` allows callers to request higher authority.
   - Reject routing targets that resolve to a searchless local Werk endpoint (preventing infinite self-recursion or silent no-search failure), returning an actionable error naming the misconfigured `playbook-web-research` route.
   - Werk MCP helper runs as an ephemeral internal helper (not polluting the main session rail or `#agpop`), while keeping existing compaction helpers (`internal/wsagent/werk_loop.go:294-308`, `werk_compaction_summary.go`) strictly search-disabled.

6. **Compatibility tier — T0 transparent:**
   - Additive MCP tool (`toolsot/02_execution.d.ts` -> `tools_generated.go`), additive bundled playbook (`rsrc/web-research/web-research.md`), additive config keys inside existing config/manifest schemas, and additive tier-role node inside `tier_routing` (`internal/wsconfig/tier_routing.go:95-109`).
   - No new config-manifest schema fields are introduced (strict manifest parsing warning in `ai-docs/manuals/config-settings-ui.md:63`), and no new routing-schema JSON fields (`tier_routing.go:133-145`).
   - Old servers reject unknown tool calls (`internal/mcp/server_dispatch.go:59,266,585`), so callers rely on live capability/discovery gating (`server_inventory.go:415-458`) rather than blind invocation.

## Constraints

- **Implementation Conventions (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/` — regenerate resource manifests, package assets, and contract checks)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — 0 unnecessary file I/O on interactive paths, memory-first job state)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — event-driven sync, no wall-clock sleeps in Go tests; injectable clock/window for 90s promotion tests)
  - `ai-docs/manuals/config-settings-ui.md` (`config_registry.go`, manifests, `dashboard-settings-catalog.json`, all 11 `wsi18n/tables/*.json` locales)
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

## Phases

### Phase 1: Bundled `web-research` playbook, search-only ephemeral runtime, and configuration

Deliver the standalone `web-research` playbook, tier-role routing, strict search-only sandbox/anti-recursion enforcement, and Settings/i18n wiring so leads can invoke `agent.spawn_playbook(playbook: "web-research", ...)` directly and Phase 2 can build the Werk MCP sugar on top of it.

- **Bundled playbook & packaging:**
  - Add `agents-plugin-wsflow/rsrc/web-research/web-research.md` with `tier-role: playbook-web-research`, declared default size (`small`), concise instructions to perform web research, verify versions/dates, and return a structured cited answer (URLs + exact versioned facts; never attempt local file/shell actions).
  - Regenerate wsflow resource manifests and embedded package assets per `wsflow-mirroring.md`.
- **Capability ceiling & anti-recursion guard:**
  - Enforce search-only sandbox (`read-only`, no local FS/exec/spawn tools) for both direct `agent.spawn_playbook(playbook: "web-research", ...)` (clamping any higher requested authority in `internal/wsagent/agent_playbook.go`) and the new ephemeral research runner.
  - Validate the resolved `playbook-web-research` target harness/endpoint: accept web-search-capable harnesses (Claude, Codex, AGY) or Werk endpoints with native provider web search enabled (OpenRouter / OpenAI-SIWC); reject searchless local Werk targets with a clear diagnostic error to prevent self-recursion.
  - Add an explicit search-only ephemeral option in `internal/wsagent/ephemeral_pool.go` / `werk_loop.go` so ephemeral research sessions on OpenRouter/OpenAI-SIWC Werk can enable native web search while keeping WS tools disabled — without enabling search for compaction, summarizer, or Rig Studio ephemeral sessions.
- **Configuration, Settings UI & i18n:**
  - Add T0 config keys (following `internal/mcp/werk_web_search_config.go` & `internal/wsconfig/werk_web_search.go`): activation mode (`auto` | `off` | `always`, default `auto`), per-turn invocation limit (default `2`), and sync promotion window seconds (default `90`, primarily for tuning/testing).
  - Register in `config_registry.go`, existing config manifests (no new schema fields), `dashboard-settings-catalog.json`, and all 11 `wsi18n/tables/*.json` locale tables.
- **Verification:**
  - Unit tests for `TierRoles` discovery of `web-research`, wsflow package/mirror contract tests, `wsi18n` table completeness tests, direct-lead sandbox ceiling clamping, anti-recursion rejection of local searchless Werk routes, and isolation confirming compaction ephemeral sessions remain search-disabled.

### Phase 2: Werk-only `web.research(prompt)` MCP tool, invocation budget, and 90s sync-to-async promotion

Expose `ws/web.research(prompt)` to eligible Werk workers backed by Phase 1's ephemeral `web-research` runtime, with per-turn invocation caps and `exec.shell`-grade sync-to-async promotion and leaf liveness.

- **MCP surface & caller-aware admission:**
  - Add `web.research({ prompt: string })` to `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` with a clear self-contained-brief description and regenerate `tools_generated.go`.
  - Wire `web.research` into `server_schemas_workspace.go`, `server_web.go`, `server_exec_cutover.go`, `server_dispatch.go`, `server_inventory.go` (both normal and Code Mode discovery), and `WerkBackend` (`internal/wsagent/werk.go`).
  - Gate listing AND invocation on eligible Werk sessions: `auto` exposes `web.research` only when the Werk session lacks native provider web search (`!providerSearchEligible`); `always` exposes on all Werk sessions; `off` hides and refuses it. Never expose to non-Werk harnesses (Claude/Codex/AGY already have native web search and call `playbook-web-research` directly if needed).
- **Per-turn invocation budget:**
  - Enforce a dedicated per-turn counter charged **1 per invocation** at call admission (under lock, before spawning) — covering completed, failed, and in-flight async calls. Refuse calls beyond the configured limit (default `2`) cleanly, including concurrent 3rd calls.
- **90s sync-to-async promotion, leaf liveness & cancellation:**
  - Launch the ephemeral `web-research` helper under a **parent-lifetime context** (distinct from the MCP call context) wired to parent session close and interrupt cancellation.
  - Wait synchronously up to the promotion window (default `90s`, injectable for fast deterministic tests).
  - If completed before the window expires, return the cited answer inline.
  - On window expiry, promote without stopping the helper: lock and publish the job ID *before* releasing any racing completion notice (mirroring `Hosted.convert` in `internal/execjob/hosted_launch.go:368-409`), returning `{ status: "running", id: "<id>" }` with explicit end-turn / no-poll guidance.
  - Integrate running async research jobs with leaf report holding / sleep prevention (`internal/wsagent/exec_lifecycle.go` pattern) and generation-checked `Runner.AdmitCompletion` wake-up delivery (`exec_seams.go:358-443`) so even `read-only` leaf Werk workers stay alive until completion and receive results automatically without polluting the session rail or `#agpop`.
- **Verification:**
  - Event-driven Go tests (using injectable windows/fake backends, zero wall-clock sleeps per `testing.md`):
    - Visibility & dispatch gating (`auto` on local Werk vs OpenRouter/OpenAI Werk vs non-Werk harnesses; `off` / `always`).
    - Invocation-time budget charging (failed call counts; concurrent 3rd call refused; reset on next turn).
    - Sync completion (<window) returns inline cited result.
    - Sync-to-async promotion race (completion racing with window expiry preserves strict ID-before-completion ordering).
    - Leaf worker report holding & wake-up delivery after promotion; parent interrupt/close cancels in-flight helper cleanly.
    - Ephemeral helper remains hidden from rail/agent popup listings.
    - `go test` across touched packages (`mcp`, `wsagent`, `werk`, `wsconfig`, `wsrsrc`, `wsi18n`, `wspackage`), `GOOS=windows go vet`, and `git diff --check`.
