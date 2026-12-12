---
title: "하네스 공통 인터페이스 상단 커스텀 스킬(Agent Skills) 및 임의 MCP 플러그인 계층 설계 연구"
related:
  261116-research-ws-hosted-session-first-tier: hosted session first-tier baseline and capability alignment
  261118-research-ws-agy-custom-agent-prompt: Antigravity custom prompt/harness constraints
  261119-feat-ws-config-git-sync: git-synced config security and secret separation requirements
  261130-refactor-drop-ws-plugin-unify-wsflow: single-package distribution convergence for plugins and rsrc
dropped: 2026-12-12
---

# Custom Agent Skills and Arbitrary MCP Plugin Layer Above the Hosted Harness Common Interface

## Background

Werkschaft currently runs five hosted agent backends (`claude`, `codex`, `agy`, `pi-rpc`, `werk`) behind a shared lifecycle and session-key abstraction (`Backend.Start(ctx, StartSpec)` in `agents-plugin-tool/internal/wsagent/`). Today, however, custom skills and external MCP server support vary widely across harnesses:

- **Leads vs. workers diverge:** `agent.profile.<name>` (`internal/wsagent/profile.go:316-317`) forbids `tools`, `ws_tools`, `mcp_servers`, `plugins`, `skills`, `instructions`, and `list_in_index` when `lead: true`, while `agent.spawn` uses fixed internal `agent-worker-<backend>` profiles rather than exposing user-installed skills or MCP plugins uniformly.
- **Per-harness fragmentation:** Claude and Codex read user/project config from different files and flags, `agy` silently drops large tool schemas and failed MCP servers, `pi-rpc` strips extensions/skills (`-ne -ns -np --no-themes`), and `werk` has a working skills discovery prototype (`werk_skills.go` + `load_skill`) but only a single internal HTTP MCP client.

Per owner direction (`(110)=b`, 2026-12-01), this research investigates layering a **unified Skills + MCP plugin system** above Werkschaft's hosted harness common interface so users can bring custom skills and arbitrary MCP servers without per-harness lock-in:
- **Skills convention:** Adopt the **Agent Skills open standard (`agentskills.io`)** — project `.agents/skills/<name>/SKILL.md` and user-global `~/.agents/skills/<name>/SKILL.md` (with optional fallback scanning of `.claude/skills/`), preserving its 3-stage Progressive Disclosure (`name`/`description` index -> `SKILL.md` body -> optional `scripts/`/`references/`/`assets/`).
- **MCP & plugin convention:** Target **Claude / Codex compatibility** centered on the de facto **`.mcp.json`** (`mcpServers` JSON schema: `command`/`args`/`env` and `url`/`headers`/`type`) plus `.claude-plugin/plugin.json` / `.codex-plugin/plugin.json` (`"skills": "./skills/"`, `"mcpServers": "./.mcp.json"`).

## Verified 5-Backend Baseline (`internal/wsagent/`)

Across all five built-in hosted backends (`claude`, `codex`, `agy`, `pi-rpc`, `werk`, registered in `registration.go`; legacy `pi` retired), session launch runs through `Backend.Start(ctx, StartSpec)` (`backend.go`), `runner_lead_start.go`, and `runner_process.go`. None of the five harnesses support native hot-reload of MCP servers or plugins mid-session without session launch/open.

| Backend | Native Skills / Plugins | Native MCP Injection & Quirks | Worker Authority / Bypass Gaps |
|---|---|---|---|
| `claude` | Lead keeps user/project MCPs & skills, disabling only `ws`/`wsflow` (`claude_lead_plugins.go`); worker isolates via `--strict-mcp-config`, `--setting-sources ""`, `--plugin-dir`, `--disallowedTools Skill` (`claude.go`). | Strongest native MCP & plugin support (`--mcp-config`, `--plugin-dir`). | `claudeArgs` adds `mcp__<name>` to `--allowedTools` under `dontAsk` (read-only confinement gap for arbitrary external MCPs). |
| `codex` | Non-ephemeral leads/workers inherit `$CODEX_HOME/config.toml`, `.agents/skills`, and plugins (`codex.go`); `PlaybookCommands` is off; no `--plugin-dir` CLI flag. | Native MCP via `thread/start`/`resume` `params.config.mcp_servers`; `enabled:false` without transport fails validation; bearer tokens use `bearer_token_env_var`. | External MCPs run outside Codex filesystem sandbox (`catalog.go`). |
| `agy` | No `--plugin-dir`; `PlaybookCommands` handles built-in playbooks. | ACP `session/new`/`resume` `mcpServers` HTTP verified (`acp_process.go`), stdio unverified in fixtures; silently drops direct tool schemas >1,500B (`registration.go`) and silently drops failed MCP servers (`agy.go`). | `WorkerAutoApprove: true` (`agy.go`). |
| `pi-rpc` | Fully stripped (`-ne -ns -np --no-themes`, `pirpc_process.go`); skill list/injection marked `GradeUnsupported` (`pirpc.go`). | Registers `ws` via `pirpc_bridge.mjs` calling `pi.registerMcpServer` (`wspiruntime/pirpc_bridge.mjs`); ignores `Profile.MCPServers` / `Plugins`. | `WorkerAutoApprove: true` (`pirpc.go`). |
| `werk` | Working skills prototype: `discoverWerkSkills` (`werk_skills.go`) + `load_skill` tool (`werk/skills.go`). | Single in-process HTTP `werk.MCP` client (`werk/mcpclient.go`); no external stdio or multi-HTTP MCP client. | Tool access gated in-process via `ws-mcp`. |

Additionally, `agent.profile.<name>` (`profile.go:281-368`) enforces `CheckProfileScope` to block untrusted repo-scoped `mcp_servers`, `plugins`, and `lead` definitions, and reserves `ReservedMCPServer` (`"ws"`) for the daemon's own MCP attachment.

## Research Tracks & Open Questions

### Track A — Unified Agent Skills Layer (`.agents/skills/` + Plugin `skills/`)
- **Common baseline across all 5 harnesses:** Generalize `werk_skills.go` + `werk/skills.go` (`skill.read` / `load_skill` + `<skills>` progressive-disclosure index) alongside `hosted_prompt.go` (`PlaybookCommands` dashboard `/` autocomplete) so every backend — including `pi-rpc` and `agy` — gets uniform 3-stage Progressive Disclosure (`name`/`description` index -> full `SKILL.md` body -> referenced files).
- **Optional native projection:** Evaluate whether Claude `--plugin-dir` or isolated slot projection adds value for Claude native subagents/hooks without dirtying git worktrees or mutating `~/.codex` / `~/.gemini`.
- **Open questions:**
  - Define strict precedence and conflict resolution across `~/.agents/skills/` (user-global), `.agents/skills/` (project), `.claude/skills/` (fallback), installed plugins (`"skills"` manifest field), and built-in `ws` playbooks.
  - Determine how skills opt in/out for spawned workers (`agent.spawn`) vs. leads without overflowing context budgets when many skills are installed.

### Track B — External MCP Projection (`ws-mcp` Proxy/Aggregator vs. Native Injection vs. Hybrid)
- **Pure `ws-mcp` proxy/aggregator behind `/mcp/session`:**
  - Uniformly exposes external stdio and HTTP MCP servers to **all 5 harnesses** (unblocking `werk`, `pi-rpc`, and `agy`).
  - Solves AgY's >1,500B direct tool schema drop via compact `ws/call` dispatch or summarized descriptors.
  - Centralizes `permission_gate.go` approval enforcement, audit logging, and dynamic `tools/list_changed` hot-reload without restarting harness sessions.
- **Hybrid native pass-through:**
  - Keeps trusted native MCP injection on Claude/Codex leads for servers requiring interactive client OAuth UI or harness-native features, while projecting portable stdio/bearer HTTP servers through `ws-mcp`.
- **Probes required:**
  - Probe live `agy acp` stdio `mcpServers` support and `available_commands_update` behavior.
  - Probe Pi v1.5.2 `builtin:mcp` stdio server support in `pirpc_bridge.mjs`.

### Track C — Security, Trust & Authority Boundaries
- **Untrusted repository protection:** Preserve and extend `CheckProfileScope` (`profile.go:339-368`) so stdio commands, lifecycle hooks, or plugins declared in repo-committed `.ws-workflow/config.json`, `.mcp.json`, or repo plugin manifests are **never** auto-executed without explicit machine-local trust/approval.
- **Worker privilege confinement (`PermissionReadOnly` / `workdir-write`):** Default external MCPs to lead sessions (or explicitly opted-in workers with per-tool read-only allowlists), closing the existing `claude.go` `--allowedTools mcp__...` / `dontAsk` bypass and `WorkerAutoApprove` gaps on `agy`/`pi-rpc`.
- **Secrets & `261119-feat-ws-config-git-sync`:** Keep credentials out of plaintext `wsconfig` JSON and repo-synced files by supporting `${ENV_VAR}` expansion or `wscred` credential references.

### Track D — Performance & Compatibility (`performance.md`, `release-compatibility.md`)
- **Zero per-turn disk I/O:** Scan/parse `.agents/skills/`, `.mcp.json`, and plugin manifests at daemon startup, workspace registration, or explicit refresh, serving the live index strictly from daemon memory (`ai-docs/manuals/performance.md`).
- **T0–T1 compatibility:** Keep new config keys, `.mcp.json` discovery, and optional skill metadata additive under `wsconfig.Config.Overrides` / non-breaking manifest fields (`ai-docs/manuals/release-compatibility.md`) so older binaries continue operating cleanly without schema breakage.

### Track E — Phased Rollout Split
- Evaluate splitting future actionable work into two sequential deliverables:
  1. **Ticket 1 — Common Agent Skills Layer:** Progressive-disclosure skill indexing + `skill.read` across all 5 backends (low risk, zero external process security surface, immediate cross-harness value).
  2. **Ticket 2 — External MCP Proxy / Hybrid Injection:** `.mcp.json` & plugin MCP discovery, trust gate, `ws-mcp` proxy/hybrid routing, and worker allowlists after Track B probes and Track C security contracts settle.

## Outcome Ledger

### Verified Findings
- All 5 active hosted backends (`claude`, `codex`, `agy`, `pi-rpc`, `werk`) share `Backend.Start(ctx, StartSpec)`, `runner_lead_start.go`, and `runner_process.go`, and none natively hot-reload MCPs/plugins mid-session.
- `profile.go:316-317` rejects `mcp_servers`, `plugins`, and `skills` on `lead: true` profiles, and `CheckProfileScope` (`profile.go:339-368`) isolates repo-scoped execution surfaces.
- `werk` already implements skill discovery and progressive loading (`werk_skills.go`, `werk/skills.go`), while `claude`, `codex`, `agy`, and `pi-rpc` have divergent native MCP/skill capabilities and security quirks (`claude.go` `--allowedTools`, `codex.go` sandbox/validation rules, `agy.go` >1,500B drop and silent MCP failure, `pirpc_process.go` stripped flags).

### Confirmed Decisions
- **Owner `(110)=b` (2026-12-01):** Target the **Agent Skills open standard (`agentskills.io`)** (`.agents/skills/<name>/SKILL.md`, `~/.agents/skills/<name>/SKILL.md`, optional `.claude/skills/` fallback) for skills, and **Claude/Codex-compatible `.mcp.json` (`mcpServers`) + `.claude-plugin/plugin.json` / `.codex-plugin/plugin.json`** for external MCP and plugin packaging above the hosted harness common interface.

### Proposals
- Track A: Generalize `werk_skills.go` + `hosted_prompt.go` into a 5-harness in-memory skill index and `skill.read` path, keeping native `--plugin-dir` projection optional.
- Track B: Route portable external MCPs through a `ws-mcp` proxy/aggregator behind `/mcp/session` (or hybrid native pass-through for trusted Claude/Codex OAuth servers).
- Track C: Enforce explicit machine-local trust approval before executing repo-declared stdio MCPs/plugins, and confine worker access via explicit tool allowlists + `${ENV_VAR}` / `wscred` secret resolution.
- Track E: Ship the Common Agent Skills Layer first as Ticket 1, followed by External MCP Proxy/Hybrid Injection as Ticket 2.

### Open Questions
1. Exact skill precedence and override semantics across `~/.agents/skills/`, `.agents/skills/`, `.claude/skills/`, plugin `skills/`, and built-in `ws` playbooks, plus worker skill opt-in rules.
2. Live `agy acp` stdio `mcpServers` + `available_commands_update` behavior and Pi v1.5.2 `builtin:mcp` stdio capabilities (probe required).
3. Pure `ws-mcp` proxy vs. hybrid native injection boundary for Claude/Codex OAuth MCP servers, and exact schema for `ws/call` vs. flattened proxy tool exposure.
4. Machine-local trust UX and storage format for repo-committed `.mcp.json` / plugin executables, plus closing the `claude.go` `--allowedTools` and `WorkerAutoApprove` worker confinement gaps.

### Rejected Alternatives
- Per-harness ad-hoc skill/MCP configuration formats causing user lock-in to a single agent backend (rejected in favor of `agentskills.io` + `.mcp.json`/Claude-Codex plugin standards per `(110)=b`).


## Resolution (2026-12-12)

Superseded by 261206-epic-werkschaft-extensibility-and-unified-marketplace and Tracks 1–3, decisions (2568)=a/(2569)=c daemon-only proxy.
