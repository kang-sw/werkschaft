---
title: "Track 1: .werkschaft/ 루트 · 공통 매니페스트 · 3등급 신뢰 영수증 엔진"
parent: 261206-epic-werkschaft-extensibility-and-unified-marketplace
---

# Track 1: `.werkschaft/` Discovery Root, Common Package Manifest, and 3-Tier Trust Engine

## Background

Werkschaft currently splits extensibility across four independent storage and trust mechanisms with no shared discovery root or package identity:

- `wsext` executable extensions live under `<config-home>/extensions/` + `extensions-local.json` with `ws-extension.json` (`wsdashboard/extension_pack_schema.go:13-106`, `extension_pack_install.go:25-64`, `extension_local_registry.go:24-208`).
- Companion VRM asset packs live under `<config-home>/companions/<id>/pack.json` (`wsdashboard/companion_pack_store.go:146-210`).
- Skills are scattered across bundled `wsrsrc`, `.claude/skills`, `.agents/skills`, and Claude/Codex plugin caches (`wsrsrc/loader.go:12-78`, `wsagent/werk_skills.go:54-630`).
- Custom MCP servers exist only as raw profile objects in `agent.profile.*`, with repo-scoped executable commands blocked for security (`wsagent/profile.go:342-370`, `mcp/agent_profile.go:8-58`).

This ticket builds the shared foundation required by Tracks 2, 3, and 4: one `.werkschaft/` discovery convention (project + user), one optional common package/bundle manifest (`package.json`), deterministic precedence over legacy locations, and one generalized 3-tier trust receipt engine.

## Decisions

- **3-Tier Package & Trust Taxonomy `(2567)=a`:** Classify package contributions into three trust tiers:
  - **Tier A — Asset** (`avatars`, `shaders`): non-executable resources; no executable-code consent required.
  - **Tier B — Declarative** (`skills`, `agents`): prompt/playbook layer; no arbitrary code execution.
  - **Tier C — Executable** (`mcp`, `extensions`): code-bearing definitions; fail-closed explicit trust consent bound to a deterministic content/command hash.
  - Composite bundles declaring multiple kinds inherit the consent requirement of their highest risk tier.
  - *Rejected:* Keeping separate unrelated trust models per subsystem (`(2567)=b`) or forcing executable-consent prompts on pure asset packs (`(2567)=c`).
- **Official `.werkschaft/` Project & User Roots `(2568)=a`:** Discover extensions and packs from both `<repo>/.werkschaft/` and `~/.werkschaft/` using the canonical layout:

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

  - Precedence order: `<repo>/.werkschaft` > `~/.werkschaft` > legacy roots (`.ws-workflow`, `.claude`, `.agents`, `<config-home>/extensions`, `<config-home>/companions`, `extensions-local.json`) > bundled `wsflow` resources.
  - Repo-committed executable entries (`mcp/`, `extensions/`) MUST NOT auto-execute on workspace open / `git clone`; they remain blocked until one-time explicit user approval records a hash-bound trust receipt (extending `wsdashboard/extension_marketplace_policy.go:19-55` and preserving `wsagent/profile.go:342-370`).
  - *Rejected:* Limiting `.werkschaft/` to project authoring only (`(2568)=b`) or forcibly migrating `.ws-workflow/` (`(2568)=c`).
- **Compatibility Tier (`T0` Transparent):** Purely additive discovery and trust storage. Older `ws-mcp` binaries ignore `.werkschaft/` and continue reading legacy `.ws-workflow/config.json`, `<config-home>/extensions/`, and `<config-home>/companions/` unchanged.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (File Access priority #1 on Windows AV: avoid per-turn recursive directory scans; use cached/event-driven discovery with bounded I/O)
  - `ai-docs/manuals/testing.md`
- Symlink traversal and path escape outside allowed roots MUST be rejected (matching `extension_local_registry.go:149-208`).
- Detailed manifest JSON field names, trust store file path/SQLite schema, and cache invalidation mechanics will be finalized against the codebase during `ready/` promotion (Sage design + completeness review).

## Phases

### Phase 1: `.werkschaft/` Root Discovery, Common Manifest Schema, and 3-Tier Trust Receipt Engine

Deliver the shared Go package(s) providing:

1. **Discovery & Precedence Resolver:** Scan `<repo>/.werkschaft/` (resolved from worktree/repo root) and `~/.werkschaft/` alongside legacy source adapters, returning a normalized, precedence-resolved inventory partitioned by contribution kind (`skills`, `agents`, `mcp`, `avatars`, `shaders`, `extensions`) with provenance (`repo`, `user`, `legacy`, `bundled`) and conflict visibility.
2. **Common Package Manifest (`package.json`):** Schema and validator supporting both standalone kind folders (zero-boilerplate drop-in files under `.werkschaft/<kind>/`) and multi-contribution composite bundles declaring identity, version, provenance, and declared contribution kinds, with computed effective trust tier (`asset` < `declarative` < `executable`).
3. **Generalized 3-Tier Trust Receipt Engine:** Fail-closed consent verification for Tier C (`mcp` and `extensions`) bound to deterministic SHA-256 hashes of executable identity fields (command, args, entrypoint, runtime, env/secret declarations), reusing/generalizing the receipt semantics in `wsdashboard/extension_pack_install.go:25-64` and `extension_marketplace_policy.go:19-55`. Any change to executable identity invalidates prior consent and blocks launch until re-approved.
4. **Performance & Verification:**
   - Memory-first cached discovery snapshot so interactive/turn paths incur zero repeated directory walks (`ai-docs/manuals/performance.md`).
   - Unit and integration tests covering precedence (`repo` > `user` > `legacy` > `bundled`), symlink/path-escape rejection, composite-bundle highest-tier escalation, hash-change consent invalidation, repo-scope executable fail-closed default, and `T0` coexistence with existing `extensions/` and `companions/` stores.
