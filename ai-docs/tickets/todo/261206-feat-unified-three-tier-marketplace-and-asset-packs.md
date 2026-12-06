---
title: "Track 4: 3등급 통합 마켓플레이스 UI · avatar/shader 에셋 팩 규격 수렴"
parent: 261206-epic-werkschaft-extensibility-and-unified-marketplace
blocked-by: 261206-feat-werkschaft-root-manifest-and-three-tier-trust
related:
  261206-feat-werkschaft-custom-agents-and-cross-harness-skills: installs and updates declarative skills/agents packs via unified marketplace
  261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants: installs, consents, and manages external MCP servers via unified marketplace
---

# Track 4: Unified 3-Tier Marketplace Catalog, Settings UI, and First-Class `avatar`/`shader` Asset Packs

## Background

Werkschaft currently exposes separate, incompatible marketplaces and registries:

- `ws-extension-marketplace/v1` for `wsext` executable extensions (`wsdashboard/extension_pack_schema.go:37-60`, `extension_routes.go:18-82`).
- `ws-companion-marketplace/v1` for companion VRM packs (`wsdashboard/companion_pack_source_routes.go:15-123`).
- No marketplace distribution or packaging contract for `skills`, `agents`, `mcp`, or `shader`/backdrop packs (dashboard themes/shaders are currently bundled frontend files only).

Building on Track 1's common package manifest, `.werkschaft/` installation roots, and 3-tier trust receipt engine, this ticket unifies the marketplace catalog and Settings UI under one top-level distribution layer that clearly distinguishes Asset Packs (`avatars`/`shaders`), Declarative Packs (`skills`/`agents`), and Executable Plugins (`mcp`/`extensions`).

## Decisions

- **Unified Top-Level Marketplace with 3 Trust Badges `(2567)=a`:** Converge `wsext` and `companion` marketplace concepts into one unified catalog schema and Settings UI surface where every package clearly displays its contribution kinds (`avatars`, `shaders`, `skills`, `agents`, `mcp`, `extensions`) and effective risk tier:
  - **Tier A — Asset Pack** (`avatars`, `shaders`): 1-click install/update with SHA-256 archive integrity and zero executable-code consent friction.
  - **Tier B — Declarative Pack** (`skills`, `agents`): clear provenance and install scope (`user` `~/.werkschaft/` or `project` `<repo>/.werkschaft/`), no executable-code consent.
  - **Tier C — Executable Plugin** (`mcp`, `extensions`, or composite bundles containing either): explicit fail-closed consent review displaying exact executable identity (runtime/command/URL/secrets) before activation.
  - *Rejected:* Maintaining permanently split marketplaces (`(2567)=b`) or forcing executable consent dialogs onto pure `avatar`/`shader` packs (`(2567)=c`).
- **`.werkschaft/` Install & Local-Dev Integration `(2568)=a`:** Marketplace installs target `~/.werkschaft/` (user scope) or `<repo>/.werkschaft/` (project scope where appropriate), while continuing to read and display legacy `<config-home>/extensions/`, `<config-home>/companions/`, and `extensions-local.json` entries seamlessly (`T0`).
- **First-Class `shader` Asset Pack Contract:** Formalize a non-executable `shaders/<id>/` pack contract alongside existing `avatars/<id>/` VRM packs so companion/terrace backdrop shaders (coordinated with the companion/art shader format) can be authored, installed, and updated through the same Tier A marketplace flow.
- **Compatibility Tier (`T0` Transparent):** Existing `ws-extension-marketplace/v1` and `ws-companion-marketplace/v1` source feeds remain readable via adapters in the unified catalog; older binaries ignore new unified catalog fields and `.werkschaft/` directories.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/companion-pet-rigging.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Visual Mockup Gate before `ready/` Promotion:** Per workflow discussion rules, produce and confirm a `/lead-mockup` for the unified 3-tier Marketplace Settings UI (catalog cards, tier badges, composite bundle consent drawer, local-dev & repo-consent status) before promoting this ticket to `ready/`.
- All new Settings UI strings MUST be localized across all 11 `wsi18n` locale tables (`TestEveryUsedKeyIsInTheEnglishTable` / `TestEveryEnglishKeyIsUsed`).
- `shader` packs MUST stay strictly non-executable (declarative GLSL/WGSL/JSON parameters and static textures only; no arbitrary host JS/binary execution) to qualify for Tier A 1-click install.

## Phases

### Phase 1: Unified Marketplace Catalog Backend, First-Class `shader` Pack Loader, and 3-Tier Settings UI

1. **Unified Catalog Schema & Legacy Feed Adapters:**
   - Define the unified marketplace catalog format supporting `avatars`, `shaders`, `skills`, `agents`, `mcp`, `extensions`, and composite bundles (Git/ZIP/HTTPS/local-dev sources with SHA-256 verification and provenance).
   - Adapt existing `ws-extension-marketplace/v1` and `ws-companion-marketplace/v1` feeds (including the embedded official companion catalog) so existing sources appear seamlessly in the unified marketplace without breaking older clients.
2. **First-Class `shader` Asset Pack Contract:**
   - Implement safe archive/directory validation and loading for `.werkschaft/shaders/<id>/` (strict allowlisted non-executable shader/asset file types, size/file caps, no symlinks/dot-paths), exposing installed shader packs to the dashboard/companion rendering layer.
3. **Unified 3-Tier Marketplace Settings UI:**
   - Implement the unified Marketplace UI (per the approved `/lead-mockup` linked at `ready/` promotion) supporting category filtering (`All`, `Assets`, `Skills & Agents`, `MCP & Extensions`), distinct trust tier badges, 1-click install/update for Tier A/B, explicit hash-bound consent approval & revocation for Tier C (including repo-discovered `.werkschaft/mcp` and `.werkschaft/extensions`), and 11-locale `wsi18n` coverage.
4. **Verification:**
   - Backend tests covering unified catalog parsing, legacy `wsext`/`companion` feed adaptation, `shader` pack allowlist/sandbox validation, install/update/uninstall into `.werkschaft/`, and Tier C consent gating.
   - Frontend TypeScript unit tests, `wsi18n` 11-locale completeness checks, and Chromium browser E2E verifying 3-tier catalog rendering, Tier A 1-click install, and Tier C consent flow against the approved mockup.
