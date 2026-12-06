---
title: ".werkschaft 확장 아키텍처 · 3등급 통합 마켓플레이스 · 외부 MCP ws 프록시 에픽"
sage-review-design: completed
related:
  261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3: defines the ShaderPack v1 format and store that the `shaders/` kind reuses; its Settings-marketplace scope moves to Track 4 (2575)
sage-review-design-reviewed: d01ac7d62ce8eb70
---

# Werkschaft Extensibility Architecture, Unified 3-Tier Marketplace, and External MCP Proxy

## Scope

Unify Werkschaft's currently fragmented extensibility surfaces (`wsext` executable extensions, `companion` VRM asset packs, bundled/harness-specific skills, profile-only custom MCP servers, bundled-only playbooks/agents, and ShaderPack v1 scenery packs whose install root and marketplace sit outside any shared root) under one layered architecture:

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
  mcp/<id>.json         # external MCP server declaration (Tier C: every scope requires 1-time hash-bound trust consent)
  avatars/<id>/         # VRM/VRMA companion asset packs
  shaders/<id>/         # ShaderPack v1 scenery packs (format owned by 261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3)
  extensions/<id>/      # wsext executable extensions (Tier C: every scope requires 1-time hash-bound trust consent)
```

`skills/`, `agents/`, and `mcp/` resolve per session root; `avatars/`, `shaders/`, and `extensions/` are daemon-wide, so in `<repo>/.werkschaft/` they are offered for explicit import rather than loaded in place (`(2576)=a`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (Track 3 changes agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3 (2026-12-06, Decisions): "Installed user pack (`<global config dir>/scenery-packs/<id>/`, scanned now, populated by Ticket 2)" — bearing: constrains (reconciled by `(2575)=a`)
- 261206-feat-werkschaft-custom-agents-and-cross-harness-skills (2026-12-06, Decisions): "Additive discovery only; bundled `wsflow` playbooks, existing `playbook_overrides.go` markers, and legacy `.claude/skills` / `.agents/skills` remain intact." — bearing: supports
- 261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants (2026-12-06, Decisions): "Consented, enabled external MCP servers are accessible to top-level leads by default." — bearing: supports
- 2a9ea112 (2026-11-22, commit): "Owner 2026-11-22: (110)=a user-added sources only, no central third-party registry curated by Werkschaft" — bearing: constrains
- 7c2df9c6 (2026-11-23, commit): "Older daemons reject whole tier graphs and profile lists containing an unknown werk backend." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | profile.go, extension_marketplace_policy.go, extension_pack_schema.go, companion_pack_store.go under agents-plugin-tool/internal/; four child tracks |
| scope.surface | cross-module | Discovery, daemon MCP governance, harness delivery, and dashboard marketplace converge across four tracks |
| scope.new_public_symbol | unknown | Epic defers concrete API names to child designs |
| scope.new_type_contract | yes | Common package manifest, three-tier trust receipts, external MCP declarations and declarative grants |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/capability_grant_test.go, agents-plugin-tool/internal/wsdashboard/extension_pack_install_test.go; child tracks also require new coverage |
| complexity.reuse_points | confirmed | Read CheckProfileScope, marketplacePolicyForKind, CompanionPackStore.scanLocal, renderAgentPlaybook, and discoverWerkSkills |
| complexity.side_effect_risk | high | External process lifecycle, secret injection, installation and trust persistence |
| risk.correctness | high | Precedence and hash invalidation must agree across loaders and four child tracks |
| risk.fit | high | ShaderPack installation roots and marketplace ownership overlap a separately approved design; ownership settled by (2575)=a, Track 4 text still to align at its promotion |
| risk.test | high | Cross-harness delivery, legacy coexistence and consent need integration acceptance beyond this design-only epic |
| risk.security_or_contract | high | Executable repo content, prompt grants, secrets and external namespace isolation cross authority boundaries |

## Non-Scope

- Removing or forcibly migrating existing `.ws-workflow/config.json`, `.claude/`, `.agents/`, `<config-home>/extensions/`, `<config-home>/companions/`, or `extensions-local.json` (all remain readable under `T0` backward compatibility).
- Exposing external MCP server schemas directly in every session's `tools/list` by default (explicitly rejected in `(2570)=a`).
- Silently auto-executing repository-committed `mcp/` or `extensions/` definitions on `git clone` without explicit user hash-bound consent.
- ShaderPack v1 format, runtime, Dev registry, gallery packs, gallery scene selector, and creator params UI (owned by `261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3` and its Ticket 2, `(2575)=a`).
- Hosted cloud registry service / remote package hosting infrastructure (marketplace sources continue to support configured catalogs, Git/ZIP archives, and local-dev directories).

## Child Tickets

- `261206-feat-werkschaft-root-manifest-and-three-tier-trust` - Track 1 (Foundation, `todo/`): common package manifest, `<repo>/.werkschaft` + `~/.werkschaft` discovery root & precedence, and 3-tier trust receipt engine (`T0`). Prerequisite for Tracks 2–4.
- `261206-feat-werkschaft-custom-agents-and-cross-harness-skills` - Track 2 (Declarative Packs, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): `.werkschaft/agents/` custom playbooks in `ws/playbook.*` / `ws/agent.spawn_playbook` and `.werkschaft/skills/` cross-harness discovery/delivery across Claude, Codex, AGY, Pi, and Werk.
- `261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants` - Track 3 (Executable MCP Federation, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): `.werkschaft/mcp/` daemon-managed external MCP proxy exposed solely through `ws/doc` + `ws/do` (Tier 2 on-demand) with Lead default-allowed + worker/playbook opt-in access control.
- `261206-feat-unified-three-tier-marketplace-and-asset-packs` - Track 4 (Marketplace & Assets, `todo/`, `blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust`): unified 3-tier Marketplace catalog & Settings UI converging `wsext` and `companion` marketplaces and distributing ShaderPack v1 `shaders/` packs (absorbing ShaderPack Ticket 2's Settings-marketplace scope, `(2575)=a`).

## Cross-Child Decisions

- **Unified Marketplace with 3 Trust Tiers `(2567)=a`:** Marketplace is the top-level distribution/update/consent layer; packages classify into Asset (`avatars`/`shaders`), Declarative (`skills`/`agents`), and Executable (`mcp`/`extensions`). Composite bundles inherit the highest contained risk tier's consent policy.
  - *Rejected:* Maintaining two separate marketplaces (`companion` vs `wsext`) while bolting skills/agents/MCP onto `wsext` (`(2567)=b`); flattening every asset and executable into one uniform "plugin" consent flow (`(2567)=c`).
- **Official `.werkschaft/` Project & User Roots with Legacy Compatibility `(2568)=a`:** Introduce `<repo>/.werkschaft/{skills,agents,mcp,avatars,shaders,extensions}` and `~/.werkschaft/...` with deterministic precedence (`repo/.werkschaft` > `~/.werkschaft` > legacy `.ws-workflow`/`.claude`/`.agents`/`<config-home>` > bundled `wsflow`) for session-bound kinds, daemon-wide kinds per the `(2576)=a` sub-bullet below, preserving `T0` backward-compatible reads of all existing paths. Repo-committed executable `mcp/` MUST require one-time explicit hash-bound trust consent before execution, and repo-provided `extensions/` before import (preserving the security boundary established in `agents-plugin-tool/internal/wsagent/profile.go#L342-L370` and `agents-plugin-tool/internal/wsdashboard/extension_marketplace_policy.go#L19-L55`).
  - **Repo scope applies only to session-bound kinds `(2576)=a`:** `<repo>/.werkschaft/{skills,agents,mcp}` resolves directly against the session's own root (`repo` > `user` > legacy > bundled per session). Daemon-wide kinds (`avatars`, `shaders`, `extensions`) read only `~/.werkschaft` > legacy > bundled. A project's `<repo>/.werkschaft/{avatars,shaders,extensions}` appears in the Marketplace as "provided by project <root>" and enters the user store only by explicit user import; importing a Tier C entry still requires consent. Repo-scope external MCP processes are isolated per root (keyed by root + consent hash); user-scope MCP processes are shared daemon-wide.
    - Child alignment: at their `ready/` promotion, Track 1 adopts `(2576)=a` in its resolver, the consent-route ownership below, and the `scenery-packs/` legacy adapter; Track 3 keys repo-scope MCP processes per root and documents that user-scope servers run with one shared working directory; Track 4 limits `<repo>/.werkschaft/` installs to session-bound kinds and offers daemon-wide kinds as project-provided imports. Each child's review checks against these lines.
    - *Rejected:* The active session's root deciding what the global dashboard shows (`(2576)=b`: view flips with session focus); a union of all known project roots with an inter-root order (`(2576)=c`: contents depend on which repos are open).
  - The precedence chain binds Werkschaft-resolved inventories only (daemon playbooks, the daemon skill index and its Werk/AGY/Pi bridge, external MCP, marketplace stores). Claude and Codex load `.claude/skills`, `.agents/skills`, and plugin caches natively, where the daemon cannot enforce it; Track 2 owns same-name behavior on those native loaders.
  - Profile `agent.profile.*` `mcp_servers` (project/global scope) stay outside the resolver and keep their native per-harness injection unchanged (`T0`). A profile server and a `.werkschaft/mcp/<id>` with the same name never collide: the latter lives only under Track 3's reserved external `ws/doc` namespace, and both stay listed with their own provenance.
  - **Repo-scope Tier C consent covers repo-resident code:** Today's `ExtensionTrustConsent` re-asks only on runtime/entrypoint/command change (`agents-plugin-tool/internal/wsdashboard/extension_pack_install.go#L41-L49`), which is safe only because content changes through user-run installs. For repo-scope `mcp/`, which runs in place from the session root (`(2576)=a`), a `git pull` can change launched code without user action, so the consent hash MUST also cover the full executable tree and every repo-resident file the declaration launches; alternatively Track 1 may refuse repo-relative executables outright. Track 1 picks one; either way a `git pull` never runs unconsented repo code. Repo-provided `extensions/` never run in place: an explicit import copies them into the user store, and consent binds to that imported copy.
  - **Consent ownership:** Track 1 owns, beside the receipt engine, a minimal user-only consent grant/revoke route (`TrustedWrite`, following the existing extension `trust_consent` pattern) so Track 3 can launch servers before Track 4 lands; Track 4 owns the Marketplace consent UI on top of that route. No agent, at any authority, can grant or revoke consent on its own behalf.
  - *Rejected:* Restricting `.werkschaft/` to project authoring only while isolating marketplace installs exclusively in OS `<config-home>` (`(2568)=b`); forcing a `T3` migration of `.ws-workflow/` into `.werkschaft/` (`(2568)=c`).
- **Full Daemon `ws` Proxying of External MCP Servers `(2569)=c`:** The daemon owns external MCP server lifecycle, consent, secrets, and connection management, federating external MCP tools behind the single `ws` MCP endpoint so Claude, Codex, AGY, Pi, and Werk share identical capability and governance without per-harness MCP config fragmentation.
  - *Rejected:* Hybrid native harness injection + proxy (`(2569)=a`); native harness injection only with gaps on Pi/Werk (`(2569)=b`).
- **Tier-2 On-Demand Surface (`ws/doc` + `ws/do`) Only `(2570)=a`:** Proxied external MCP tools are discovered on demand via `ws/doc` and invoked via `ws/do` (zero default `tools/list` schema bloat across turns).
  - `mcp.code_mode` is on by default but can be turned off per harness (`agents-plugin-tool/internal/mcp/code_mode.go#L42`); on a harness with it off, external MCP is unavailable. Track 3 adds no `tools/list` fallback, so (2569)=c's "identical capability" holds across harnesses with code mode on.
  - *Rejected:* Eagerly injecting external MCP tools into every session's `tools/list` (`(2570)=b`); per-server `eager: true` toggle (`(2570)=c`).
- **Lead Default-Allowed + Worker/Playbook Opt-In Access Control `(2571)=a`:** Consented, enabled external MCP servers are available to leads by default; subagents/workers and custom playbooks receive external MCP access only through explicit opt-in (`agents/*.md` frontmatter declarations or `ws/agent.grant`), matching the existing `ext_chat_access` and `ws/agent.grant` least-privilege pattern.
  - "Lead" means a top-level lead with no parent. Sub-leads, whiteboard agent-card subordinates, and hired lead-profile children count as children (the `ext_chat_access` precedent treats a lead with a parent as a child). Restricted roles (companion, Rig Studio, whiteboard-only) keep their own allowlists and get no external MCP by default.
  - Default and granted access both stay under the caller's permission ceiling: read-only callers, lead or granted worker, get no external MCP execution, matching the read-only `ChildSafeWSTools` parity of `261206-feat-code-mode-shared-fs-and-raw-blobs`.
  - *Rejected:* Exposing enabled external MCP servers to all leads and workers unconditionally (`(2571)=b`); blocking leads by default until explicitly enabled per session (`(2571)=c`).
- **Execution Ordering `(2572)=a`:** Capture as 1 epic + 4 track child tickets, landing Track 1 (foundation) before Tracks 2, 3, and 4 so loaders, manifests, and trust receipts are shared rather than duplicated.
  - *Rejected:* Building an ad-hoc Track 3 MCP proxy MVP before the shared `.werkschaft/` foundation (`(2572)=b`); blocking epic ticketing on Marketplace UI mockups first (`(2572)=c`).
- **`shaders/` Is ShaderPack v1; Track 4 Owns Only Its Settings Marketplace `(2575)=a`:** The `shaders/<id>/` kind adopts the data-only ShaderPack v1 format and store of `261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3` (`(2465)=a`, `(2486)`); no second shader pack format is defined. `~/.werkschaft/shaders/` joins ShaderPack's Installed layer through Track 1's resolver (ShaderPack's Local Dev layer stays above it and the Official `go:embed` bundle below); `<repo>/.werkschaft/shaders/` reaches it only by explicit Marketplace import (`(2576)=a`), and `<global config dir>/scenery-packs/<id>/` stays readable as a legacy Installed root (`T0`). Track 4 absorbs only ShaderPack Ticket 2's Settings-marketplace scope (remote catalog, ZIP install, export); ShaderPack Ticket 2 keeps gallery packs, the gallery scene selector, and the creator params UI. ShaderPack Ticket 1 lands unchanged. Track 4's shader decision and Phase 1 item 2 (currently a new allowlisted shader loader) are rewritten at its `ready/` promotion to install into and read from the ShaderPack v1 store instead.
  - Wiring: Track 1's legacy-adapter list includes `<global config dir>/scenery-packs/`; Track 4 wires the `~/.werkschaft/shaders` Installed root into ShaderPack's store and takes ShaderPack's Dev-folder Settings row that `(2472)` assigned to Ticket 2's marketplace section. Track 4's shader scope and that wiring block-depend on `261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3` Phase 1. Dev-folder registration also excludes the `~/.werkschaft/shaders` Installed root, as it already excludes `scenery-packs/`, so one pack is never served from two layers.
  - *Rejected:* Revising the `ready/` ShaderPack Ticket 1 so its Installed root is `~/.werkschaft/shaders/` from the start (`(2575)=b`: couples a ready ticket to Track 1 or duplicates root logic); keeping `scenery-packs/` as the only shader root with ShaderPack Ticket 2 owning shader marketplace (`(2575)=c`: narrows `(2567)=a`/`(2568)=a`).
- **Compatibility Tier (`T0` Transparent):** All four tracks are strictly additive. Existing `ws-mcp` binaries ignore `.werkschaft/` directories, continue reading `.ws-workflow/config.json`, `<config-home>/extensions/`, `<config-home>/companions/`, and legacy `ws-extension-marketplace/v1` / `ws-companion-marketplace/v1` manifests without data loss or protocol breaks (`agents-plugin-tool/internal/wsdashboard/extension_pack_schema.go#L13-L106`, `agents-plugin-tool/internal/wsdashboard/companion_pack_store.go#L146-L210`, `agents-plugin-tool/internal/wsdashboard/companion_pack_zip.go#L24-L27`). Unified marketplace sources go in new config keys or files, never as unknown kinds inside legacy lists such as `dashboard.companion_sources`, which older daemons may validate as a whole (`7c2df9c6`). Git-link sources keep the lead-settled "no git clone" rule of `2a9ea112` (fetched as archives through the allow-listed pipeline) unless Track 4 explicitly revisits it with the owner.

## Completion Criteria

- Done: All four child tickets (`261206-feat-werkschaft-root-manifest-and-three-tier-trust`, `261206-feat-werkschaft-custom-agents-and-cross-harness-skills`, `261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants`, `261206-feat-unified-three-tier-marketplace-and-asset-packs`) are closed in `.done/` and verified across the supported harnesses and dashboard surfaces.
- Dropped: Superseded by a different extensibility architecture explicitly approved by the owner.
- Deferred: Detailed Marketplace UI mockups (`/lead-mockup`) are deferred until Track 4 promotion; advanced MCP server-to-client callbacks (Sampling/Elicitation) and remote hosted registry infrastructure are deferred to follow-up tickets unless pulled into Track 3/4 during `ready/` promotion.
