---
title: "Track 3: .werkschaft/mcp/ 데몬 전면 프록시 · ws/doc·ws/do 통합 · 플레이북 권한 제어"
parent: 261206-epic-werkschaft-extensibility-and-unified-marketplace
blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust
related:
  261206-feat-werkschaft-custom-agents-and-cross-harness-skills: consumes custom playbook frontmatter mcp/grants opt-in declarations
  261206-feat-code-mode-shared-fs-and-raw-blobs: shares ws/do code-mode execution and blob/FS interchange
---

# Track 3: `.werkschaft/mcp/` Daemon-Proxied External MCP Federation into `ws/doc`, `ws/do`, and Playbook Grants

## Background

Custom MCP servers currently exist only as raw profile objects in `agent.profile.*` (`wsagent/profile.go:78-115`), with no registry, lifecycle management, secret store, or hash-bound trust consent. Even worse, harness support is fragmented: Claude and Codex inject MCP differently, AGY receives session `mcpServers`, and Pi/Werk lack arbitrary external MCP wiring (`wsagent/{claude,codex,agy,pirpc_process}.go`). Meanwhile, injecting multiple external MCP servers directly into every harness session dumps tens of thousands of tokens of tool schemas into `tools/list` on every turn and bypasses Werkschaft's playbook and subagent authority boundaries.

This ticket makes the Werkschaft daemon the single MCP federation proxy for `.werkschaft/mcp/` servers, exposing them exclusively through `ws/doc` + `ws/do` (Tier 2 on-demand) under explicit playbook and `ws/agent.grant` access controls.

## Decisions

- **Full Daemon `ws` MCP Proxying `(2569)=c`:** External MCP servers declared under `.werkschaft/mcp/<id>.json` (user or repo scope) are spawned/connected, secret-injected, health-monitored, and proxied exclusively by the Werkschaft daemon behind the single `ws` MCP surface. All five harnesses (Claude, Codex, AGY, Pi, Werk) gain identical access to external MCP tools with zero per-harness MCP config drift.
  - *Rejected:* Hybrid native harness injection + proxy (`(2569)=a`); native harness injection only (`(2569)=b`).
- **Tier-2 On-Demand Surface (`ws/doc` + `ws/do`) Only `(2570)=a`:** Proxied external MCP tools are NEVER eagerly added to `tools/list`. Agents discover server tool signatures on demand via `ws/doc` (under a reserved external namespace isolated from core `ws` tools) and invoke/compose them inside `ws/do` scripts alongside shared Code Mode FS/blobs.
  - *Rejected:* Registering external MCP tools directly in `tools/list` (`(2570)=b`); per-server `eager: true` `tools/list` toggle (`(2570)=c`).
- **Lead Default-Allowed + Worker/Playbook Opt-In `(2571)=a`:**
  - Consented, enabled external MCP servers are accessible to top-level leads by default.
  - Child subagents/workers receive NO external MCP access by default; they gain scoped server access ONLY via explicit opt-in through custom playbook frontmatter declarations (Track 2 `.werkschaft/agents/<stem>.md`) or lead-issued `ws/agent.grant`, mirroring the existing `ext_chat_access` and `ws/agent.grant` least-privilege architecture.
  - *Rejected:* Unconditional access for all leads and workers (`(2571)=b`); blocking leads by default (`(2571)=c`).
- **Tier C Fail-Closed Executable Consent `(2567)=a`, `(2568)=a`:** Every `.werkschaft/mcp/<id>.json` server (especially repo-committed definitions) is Tier C (Executable) and MUST pass Track 1's hash-bound trust receipt before the daemon starts or connects to it. Modifying command, args, URL, or env/secret bindings invalidates consent immediately.
- **Compatibility Tier (`T0` Transparent):** Purely additive daemon MCP client-proxy and `ws/doc`/`ws/do` namespace; existing core `ws` tools, `ws/do` catalog, and `agent.profile.*` behavior remain untouched.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (lazy/on-demand connection & schema caching; zero startup/turn I/O when no external MCP is consented or invoked)
  - `ai-docs/manuals/testing.md`
- The reserved `ws` server name MUST remain rejected (`mcp/agent_profile.go:8-58`). External MCP tool namespaces MUST be cleanly isolated from built-in `ws` tool namespaces so an external server cannot shadow or spoof built-in `ws` tools.
- Secret values (API tokens, headers, env vars) MUST stay daemon-side and MUST NOT leak into `ws/doc` output, session prompts, or logs.
- Exact `.werkschaft/mcp/<id>.json` schema (stdio + Streamable HTTP/SSE transports), exact `ws/doc`/`ws/do` namespace prefix, and handling of advanced MCP callbacks (Sampling/Elicitation) will be finalized at `ready/` promotion.

## Phases

### Phase 1: Daemon External MCP Manager, Trust Gate, and `ws/doc` · `ws/do` Proxy with Playbook/Grant Scoping

1. **External MCP Registry & Lifecycle Manager:**
   - Load `.werkschaft/mcp/<id>.json` declarations from Track 1's resolver (`repo` > `user`), enforcing Track 1's Tier C fail-closed hash-bound trust consent before launch/connection.
   - Manage stdio subprocesses and remote HTTP MCP connections with daemon-side secret injection, idle/crash supervision, graceful shutdown, and cached tool schemas.
2. **Code Mode (`ws/doc` + `ws/do`) Federation:**
   - Expose consented external MCP server tools solely as Tier 2 catalog entries discoverable through `ws/doc` (filtered by caller visibility/authority) and callable inside `ws/do` scripts without bloating `tools/list`.
   - Enforce namespace isolation so external tools cannot collide with or override built-in `ws` tools.
3. **Session / Playbook / Grant Authority Enforcement:**
   - Allow leads to access consented, enabled external MCP servers by default.
   - Deny external MCP visibility and execution to child workers by default unless explicitly granted via playbook frontmatter opt-in (Track 2) or `ws/agent.grant` (checked at both `ws/doc` discovery and `ws/do` invocation time).
4. **Verification:**
   - Mock external MCP server (stdio + HTTP) integration tests verifying: repo-committed server blocked until hash consent; consent invalidated on command/URL edit; `tools/list` unchanged (zero bloat); `ws/doc` + `ws/do` discovery and execution succeed for leads; workers denied by default and permitted only when explicitly granted; secret values redacted from tool errors/logs; clean process teardown on daemon shutdown.
