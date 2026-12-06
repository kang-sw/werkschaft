---
title: ".werkschaft 확장 아키텍처 · 3등급 통합 마켓플레이스 · 외부 MCP ws 프록시 에픽"
sage-review-design: required
---

# Werkschaft Extensibility Architecture, Unified 3-Tier Marketplace, and External MCP Proxy

## Scope

Unify Werkschaft's currently fragmented extensibility surfaces (`wsext` executable extensions, `companion` VRM asset packs, bundled/harness-specific skills, profile-only custom MCP servers, bundled-only playbooks/agents, and unpackaged shaders) under one layered architecture:

1. **Layer 1 — Unified Marketplace (Distribution, Install, Update, Consent):** One top-level marketplace catalog and consent surface distributing packages across three risk tiers rather than treating non-executable assets as executable plugins.
2. **Layer 2 — 3-Tier Package & Trust Taxonomy:**
   - **Tier A — Asset Packs** (`avatars`, `shaders`, backdrops): non-executable resources with lightweight 1-click install and no executable-code consent.
   - **Tier B — Declarative Packs** (`skills`, `agents`/playbooks): prompt/workflow layer with no arbitrary code execution.
   - **Tier C — Executable Plugins** (`mcp`, `extensions`/`wsext`): code-bearing packages gated by fail-closed explicit consent bound to manifest/command hashes. Composite bundles declaring multiple contribution kinds inherit the consent gate of their highest risk tier.
3. **Layer 3 — `.werkschaft/` Discovery Roots & Daemon-Unified Delivery:** Official project (`<repo>/.werkschaft/`) and user (`~/.werkschaft/`) discovery roots with backwards-compatible reads of legacy paths, plus full daemon-side proxying of external MCP servers behind the single `ws` MCP surface (`ws/doc` + `ws/do` Tier 2 on-demand, governed by playbooks and `ws/agent.grant`).

```text
$(pos)/.werkschaft/
  package.json          # optional: unified marketplace / composite bundle manifest
  skills/<name>/SKILL.md
  agents/<stem>.md      # custom playbooks (with frontmatter mcp/grants declarations)
  mcp/<id>.json         # external MCP server declaration (repo-scope requires 1-time hash-bound trust consent)
  avatars/<id>/         # VRM/VRMA companion asset packs
  shaders/<id>/         # backdrop/terrace shader packs
  extensions/<id>/      # wsext executable extensions (requires 1-time hash-bound trust consent)
```

## Non-Scope

- Removing or forcibly migrating existing `.ws-workflow/config.json`, `.claude/`, `.agents/`, `<config-home>/extensions/`, `<config-home>/companions/`, or `extensions-local.json` (all remain readable under `T0` backward compatibility).
- Exposing external MCP server schemas directly in every session's `tools/list` by default (explicitly rejected in `(2570)=a`).
- Silently auto-executing repository-committed `mcp/` or `extensions/` definitions on `git clone` without explicit user hash-bound consent.
- Hosted cloud registry service / remote package hosting infrastructure (marketplace sources continue to support configured catalogs, Git/ZIP archives, and local-dev directories).

## Child Tickets

- `261206-feat-werkschaft-root-manifest-and-three-tier-trust` - Track 1 (Foundation, `todo/`): common package manifest, `<repo>/.werkschaft` + `~/.werkschaft` discovery root & precedence, and 3-tier trust receipt engine (`T0`). Prerequisite for Tracks 2–4.
- `261206-feat-werkschaft-custom-agents-and-cross-harness-skills` - Track 2 (Declarative Packs, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): `.werkschaft/agents/` custom playbooks in `ws/playbook.*` / `ws/agent.spawn_playbook` and `.werkschaft/skills/` cross-harness discovery/delivery across Claude, Codex, AGY, Pi, and Werk.
- `261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants` - Track 3 (Executable MCP Federation, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): `.werkschaft/mcp/` daemon-managed external MCP proxy exposed solely through `ws/doc` + `ws/do` (Tier 2 on-demand) with Lead default-allowed + worker/playbook opt-in access control.
- `261206-feat-unified-three-tier-marketplace-and-asset-packs` - Track 4 (Marketplace & Assets, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): unified 3-tier Marketplace catalog & Settings UI converging `wsext` and `companion` marketplaces and adding first-class `shader` asset pack distribution.

## Cross-Child Decisions

- **Unified Marketplace with 3 Trust Tiers `(2567)=a`:** Marketplace is the top-level distribution/update/consent layer; packages classify into Asset (`avatars`/`shaders`), Declarative (`skills`/`agents`), and Executable (`mcp`/`extensions`). Composite bundles inherit the highest contained risk tier's consent policy.
  - *Rejected:* Maintaining two separate marketplaces (`companion` vs `wsext`) while bolting skills/agents/MCP onto `wsext` (`(2567)=b`); flattening every asset and executable into one uniform "plugin" consent flow (`(2567)=c`).
- **Official `.werkschaft/` Project & User Roots with Legacy Compatibility `(2568)=a`:** Introduce `<repo>/.werkschaft/{skills,agents,mcp,avatars,shaders,extensions}` and `~/.werkschaft/...` with deterministic precedence (`repo/.werkschaft` > `~/.werkschaft` > legacy `.ws-workflow`/`.claude`/`.agents`/`<config-home>` > bundled `wsflow`), preserving `T0` backward-compatible reads of all existing paths. Repo-committed executable `mcp/` and `extensions/` MUST require one-time explicit hash-bound trust consent before execution (preserving the security boundary established in `wsagent/profile.go:342-370` and `wsdashboard/extension_marketplace_policy.go:19-55`).
  - *Rejected:* Restricting `.werkschaft/` to project authoring only while isolating marketplace installs exclusively in OS `<config-home>` (`(2568)=b`); forcing a `T3` migration of `.ws-workflow/` into `.werkschaft/` (`(2568)=c`).
- **Full Daemon `ws` Proxying of External MCP Servers `(2569)=c`:** The daemon owns external MCP server lifecycle, consent, secrets, and connection management, federating external MCP tools behind the single `ws` MCP endpoint so Claude, Codex, AGY, Pi, and Werk share identical capability and governance without per-harness MCP config fragmentation.
  - *Rejected:* Hybrid native harness injection + proxy (`(2569)=a`); native harness injection only with gaps on Pi/Werk (`(2569)=b`).
- **Tier-2 On-Demand Surface (`ws/doc` + `ws/do`) Only `(2570)=a`:** Proxied external MCP tools are discovered on demand via `ws/doc` and invoked via `ws/do` (zero default `tools/list` schema bloat across turns).
  - *Rejected:* Eagerly injecting external MCP tools into every session's `tools/list` (`(2570)=b`); per-server `eager: true` toggle (`(2570)=c`).
- **Lead Default-Allowed + Worker/Playbook Opt-In Access Control `(2571)=a`:** Consented, enabled external MCP servers are available to leads by default; subagents/workers and custom playbooks receive external MCP access only through explicit opt-in (`agents/*.md` frontmatter declarations or `ws/agent.grant`), matching the existing `ext_chat_access` and `ws/agent.grant` least-privilege pattern.
  - *Rejected:* Exposing enabled external MCP servers to all leads and workers unconditionally (`(2571)=b`); blocking leads by default until explicitly enabled per session (`(2571)=c`).
- **Execution Ordering `(2572)=a`:** Capture as 1 epic + 4 track child tickets, landing Track 1 (foundation) before Tracks 2, 3, and 4 so loaders, manifests, and trust receipts are shared rather than duplicated.
  - *Rejected:* Building an ad-hoc Track 3 MCP proxy MVP before the shared `.werkschaft/` foundation (`(2572)=b`); blocking epic ticketing on Marketplace UI mockups first (`(2572)=c`).
- **Compatibility Tier (`T0` Transparent):** All four tracks are strictly additive. Existing `ws-mcp` binaries ignore `.werkschaft/` directories, continue reading `.ws-workflow/config.json`, `<config-home>/extensions/`, `<config-home>/companions/`, and legacy `ws-extension-marketplace/v1` / `ws-companion-marketplace/v1` manifests without data loss or protocol breaks (`wsdashboard/extension_pack_schema.go:13-106`, `wsdashboard/companion_pack_store.go:146-210`).

## Completion Criteria

- Done: All four child tickets (`261206-feat-werkschaft-root-manifest-and-three-tier-trust`, `261206-feat-werkschaft-custom-agents-and-cross-harness-skills`, `261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants`, `261206-feat-unified-three-tier-marketplace-and-asset-packs`) are closed in `.done/` and verified across the supported harnesses and dashboard surfaces.
- Dropped: Superseded by a different extensibility architecture explicitly approved by the owner.
- Deferred: Detailed Marketplace UI mockups (`/lead-mockup`) are deferred until Track 4 promotion; advanced MCP server-to-client callbacks (Sampling/Elicitation) and remote hosted registry infrastructure are deferred to follow-up tickets unless pulled into Track 3/4 during `ready/` promotion.
