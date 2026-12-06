---
title: "Track 2: .werkschaft/agents/ 커스텀 플레이북 및 전 하네스 skills/ 브리지"
parent: 261206-epic-werkschaft-extensibility-and-unified-marketplace
blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust
---

# Track 2: `.werkschaft/agents/` Custom Playbooks and Cross-Harness `.werkschaft/skills/` Bridge

## Background

Today, playbooks and skills behave inconsistently across Werkschaft's five hosted harnesses (Claude, Codex, AGY, Pi, Werk):

- Playbooks (`ws/playbook.read`, `ws/playbook.render`, `ws/agent.spawn_playbook`) only resolve packaged `wsrsrc` stems plus marker-based prompt overrides (`mcp/agent_playbook.go:122-205`, `playbook_overrides.go:12-29`, `wsagent/agent_playbook.go:8-49`); arbitrary repository or user `agents/` files are never discovered.
- Skills have rich multi-root discovery only inside Werk (`wsagent/werk_skills.go:54-630`), while Claude and Codex rely on native plugin paths and AGY/Pi have no shared bridge to consume user or repository custom skills (`wsagent/catalog.go:386-526`, `wsagent/pirpc_oneshot.go:17-20`).

Building on Track 1's `.werkschaft/` discovery root and precedence model, this ticket makes custom `agents/` playbooks and custom `skills/` first-class, Tier B declarative packs usable uniformly across all five harnesses.

## Decisions

- **Tier B Declarative Trust Posture `(2567)=a`, `(2568)=a`:** `.werkschaft/agents/<stem>.md` and `.werkschaft/skills/<name>/SKILL.md` load as Tier B (Declarative) packs from `<repo>/.werkschaft` > `~/.werkschaft` > legacy roots (`.claude/skills`, `.agents/skills`, plugin caches) > bundled `wsflow`, without requiring executable-code consent.
- **Playbook Frontmatter Capability Declarations `(2571)=a`:** Custom playbooks in `.werkschaft/agents/<stem>.md` support structured frontmatter declaring optional external MCP / capability opt-ins (consumed by Track 3's grant enforcement) alongside standard role/tier metadata, so spawning a custom playbook via `ws/agent.spawn_playbook` enforces least-privilege permissions consistently across all harnesses.
- **Cross-Harness Delivery `(2569)=c`:** Playbooks are rendered and spawned by the daemon (`ws/playbook.*`, `ws/agent.spawn_playbook`) across Claude, Codex, AGY, Pi, and Werk; custom skills are indexed by the daemon and bridged consistently across all five harnesses so users author once under `.werkschaft/skills/` regardless of which harness runs a session.
- **Compatibility Tier (`T0` Transparent):** Additive discovery only; bundled `wsflow` playbooks, existing `playbook_overrides.go` markers, and legacy `.claude/skills` / `.agents/skills` remain intact.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/skill-authoring.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- Custom `.werkschaft/agents/<stem>.md` MUST preserve strict stem validation and MUST NOT silently shadow or corrupt security-critical bundled playbooks without explicit, documented precedence/override rules (exact shadowing policy and `ws/playbook.*` discovery API to be settled at `ready/` promotion).
- Repo-originated prompt/playbook files remain subject to existing workspace trust boundaries and must not escalate execution authority beyond the caller's authority ceiling.

## Phases

### Phase 1: Custom Playbook Discovery (`.werkschaft/agents/`) & Unified Cross-Harness Skill Bridge (`.werkschaft/skills/`)

1. **Custom Playbook Integration (`agents/<stem>.md`):**
   - Extend the shared playbook resolver (`wsrsrc` + `mcp/agent_playbook.go` + `wsagent/agent_playbook.go`) to discover custom playbooks from Track 1's `.werkschaft/agents/` inventory (project and user scope).
   - Parse frontmatter metadata (description, default tier/authority ceiling, optional `mcp` / `grants` opt-in declarations ready for Track 3).
   - Support `ws/playbook.read`, `ws/playbook.render`, and `ws/agent.spawn_playbook` for discovered custom stems, with clear provenance metadata.
2. **Cross-Harness Skill Index & Delivery (`skills/<name>/SKILL.md`):**
   - Unify skill indexing on top of Track 1's resolver (`repo/.werkschaft/skills` > `~/.werkschaft/skills` > legacy `.claude/skills`, `.agents/skills`, installed plugin caches > bundled `wsflow/skills`), generalizing the discovery engine proven in `wsagent/werk_skills.go:54-630`.
   - Deliver discovered `.werkschaft/skills` across all five hosted harnesses (Werk `load_skill`, daemon skill catalog/prompt bridge for AGY and Pi, and clean coexistence without duplication on Claude and Codex).
3. **Verification:**
   - Unit and integration tests covering precedence (`repo` > `user` > `legacy` > `bundled`), invalid stem/path rejection, frontmatter parsing (`mcp`/`grants` metadata), `ws/agent.spawn_playbook` custom-playbook rendering, and cross-harness skill visibility across Claude, Codex, AGY, Pi, and Werk.
