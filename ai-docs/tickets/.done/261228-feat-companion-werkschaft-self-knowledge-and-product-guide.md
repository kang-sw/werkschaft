---
title: "컴패니언 에이전트 및 바닐라 리드 Werkschaft 자체 지식·제품 가이드·VRM 교체 안내 보강"
related:
  261210-feat-wsflow-guide-readonly-agent: prior art
  261227-feat-ws-prepare-progressive-unlock-and-proactive-core: shared manual parts, manifest and harness goldens; whichever lands second rebases and regenerates its baseline
  261201-epic-ws-companion-clip-v2-animation-system: related
  261206-epic-werkschaft-extensibility-and-unified-marketplace: related
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f263c85eb64d6ba5
sage-review-completeness-reviewed: f263c85eb64d6ba5
promoted: 2026-12-28
completed: 2026-12-28
---

# Companion Agent & Vanilla Lead Werkschaft Self-Knowledge and Product Guide

## Background

During live dogfooding on Windows, the Companion Agent (`companion-work`, Companion Brain) failed to answer straightforward user questions about Werkschaft itself — specifically how to replace the VRM avatar model (e.g. via VRoid Studio / VRoid Hub or custom authoring), as well as Werkschaft settings, config tuning, and API capabilities.

Static codebase investigation identified four interlocking causes:
1. **Non-git `vanilla` fallback omits guide lookup:** Companion Brain launches in a dedicated non-git workspace (`agents-plugin-tool/cmd/ws-mcp/companion_runtime.go:401-580`, `companion_workspace.go:26,88`), which selects the plain-folder `vanilla` fallback when no project/repo/global mode override applies and the workspace is outside a checkout (`internal/mcp/workflow_mode.go#L174-L204`, `internal/wsflowmode/registry.go#L102-L128`). `vanillaManualParts` (`agents-plugin-tool/internal/mcp/workflow_manual_mode.go:29-52`) omits `wsflow-lookups-and-artifacts` (which holds the rule to consult `wsflow-guide:small` before claiming a UI/companion/config capability is unsupported).
2. **Brain prompt has no Werkschaft self-knowledge routing:** `agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go:29-65` never names "Werkschaft", never points to `ws/config.list`, `ws/config.get`, `ws/config.tune`, `ws/doc`, `ws/infra.read`, or `wsflow-guide:small`, and tells the Brain only to leave avatar choreography to the stage and use live DOM guide tours (`companion_guide_prompt.go:7-12`).
3. **Shipped `wsflow-guide` has zero product/UI/companion/VRM/API docs:** Although `companion-work` already holds no-approval access to `ws/doc`, `ws/config.list`/`get`, `ws/infra.read`, `ws/convention.read`, and `ws/agent.spawn_playbook` (`internal/mcp/server_inventory.go:141-183`), `agents-plugin-wsflow/rsrc/wsflow-guide-*.md` ships only three workflow topics (`capabilities-and-flows`, `config-tuning`, `worktrees`). Dashboard UI pages, Settings section-to-key mapping, Companion levels/director/VRM upload/Rig Studio, Desktop app, remote/LAN access, Task Manager, and HTTP API families have no shipped reference. Even the already-embedded 14 KiB Companion Pack Authoring Guide (`internal/wsdashboard/companion_pack_guide.go:14-33`) is served only over HTTP (`/api/companion/authoring/*`) and cannot be read via `ws/infra.read` or `ws/convention.read`.
4. **User-facing VRM replacement path is buried:** Direct `.vrm` upload already works in `Settings > Companion > Avatars & Packs` (Global scope, `POST /api/companion/packs/import-vrm`, VRM 0.x & 1.0, 32 MiB limit, auto-wraps into a local pack without `pack.json` or `.zip`), alongside onboarding VRM import and VRoid Hub/Studio discovery links — yet the authoring guide mentions direct upload in only one sentence at the end of the local-zip section, with no user-facing step-by-step guide.

## Decisions

- **(10164)=a — Layered shipped product map + live introspection (T0):**
  - Keep Companion Brain's permanent system prompt compact: add a concise Werkschaft identity & live-lookup routing block (directing exact tool schemas to `ws/doc`, exact config keys/values/defaults to `ws/config.list`/`get`, tuning to `ws/config.tune`, UI navigation to `daemon.ui`, and product/UI/companion/VRM/API structure to shipped `wsflow-guide` topics / `ws/infra.read`). Never hand-copy MCP schemas or `config.list` key descriptions into static prose.
  - Ship compact, downstream-safe auto-indexed `wsflow-guide` product-map documentation under `agents-plugin-wsflow/rsrc/` covering non-derivable Werkschaft product structure: Dashboard pages ↔ Settings sections (`companion`, `companion_avatars`, `companion_soul`, `appearance`, `scenery`, etc.) ↔ config key prefixes, Companion levels/Puppeteer director/avatars/VRM/persona/memory/Rig Studio, Desktop app/remote/extensions/Task Manager overview, and high-level HTTP API families.
  - Expose the already-embedded Companion Pack Authoring Guide (`companion_pack_guide.go`) to agent doc-reading tools from its single embedded source (no duplicate file copy).
  - Guard shipped product docs against silent drift with structural drift tests (verifying Settings UI sections, companion key prefixes, auto-index discovery, and single-source exposure — never brittle prose-pin tests).
  - *Rejected:* Option B (prompt/routing only with no shipped product map — leaves Brain blind to Settings UI page mapping, HTTP API overview, Companion director/Rig Studio, and Desktop features); Option C (extending `config.list` wire output with Settings UI section metadata and building a generated HTTP route catalog tool in this pass — deferred due to broader scope and compat surface).

- **(10165)=a — Keep Brain stage choreography tools blocked + dedicated user-facing VRM avatar replacement guide:**
  - Keep `companion.face`, `companion.motion`, and `companion.speak` denied on `companion-work` (`internal/mcp/server_inventory.go:130-134`); do not widen runtime stage-choreography permissions.
  - Include a dedicated, user-facing step-by-step **VRM Avatar Model Replacement & Authoring Guide** inside the shipped product guide covering:
    1. Quickest path: `Settings > Companion > Avatars & Packs` (**Global** scope) → drag/drop or select `.vrm` (`POST /api/companion/packs/import-vrm`, auto-wraps into a local pack with no `pack.json` or `.zip` needed) → keep "Activate right after import" enabled → verify `dashboard.companion_level` is `avatar` (because upload updates `dashboard.companion_pack` only).
    2. Where to get or author `.vrm` models: VRoid Studio export, VRoid Hub download (with license/download-permission reminder), or custom VRM tooling, noting built-in Onboarding "Bring your own `.vrm`" and VRoid discovery links.
    3. Format & runtime compatibility: binary GLB v2 with VRM 1.0 (`VRMC_vrm`) or VRM 0.x (`VRM`, auto-rotated via `@pixiv/three-vrm` 3.6.0, automatic expression detection including VRoid `Fcl_ALL_Surprised` fallback).
    4. Limits & re-upload behavior: 32 MiB max per model, 40 MiB per pack, 128 MiB total / 32 local packs; uploading a file with the same name appends `-2`/`-3` as a new pack rather than overwriting (delete the old pack when replacing).
    5. Escalation paths: official cast (`Hana`, `Suho`), local `.zip` (pack or marketplace), remote HTTPS git/zip sources, manual `pack.json + .vrm` folder, full Pack Authoring Guide, and Rig Studio (clip/motion authoring and forking read-only packs locally; cannot edit mesh/bones).
  - Instruct the Brain prompt on avatar/settings questions to inspect current settings via `ws/config.get`/`list`, consult the shipped guide, explain the exact steps, and offer/open the matching Settings section via `daemon.ui` (`companion_avatars`, `companion`, `companion_soul`, `appearance`, `scenery`).
  - *Rejected:* Option B (unblocking `companion.face`/`companion.motion` on Brain for explicit user requests); Option C (bundling a post-upload `companion_level != avatar` UI auto-prompt in this ticket).

- **(10166)=a — Shared shipped `wsflow-guide` layer + `vanilla` mode lookup restoration + lean Brain prompt:**
  - Place the Werkschaft product/companion/VRM/API map in the shared shipped `wsflow-guide` / `wsdoc` layer so Companion Brain, normal `wsflow` leads, and `vanilla` leads all read one single source of truth.
  - Restore the `wsflow-guide` self-help lookup instruction in `vanilla` mode.
  - Out of scope: `mini-assistant` (`internal/mcp/mini_assistant.go`) and legacy `companion-body` phone-mode tool gating.
  - *Rejected:* Option B (Companion Brain-only copy duplicating knowledge); Option C (adding `mini-assistant` inspection/wiring in this ticket).

- **(10184)=ok — Stem, placement, release target, and T0 compatibility:**
  - Standalone actionable `feat` ticket `261228-feat-companion-werkschaft-self-knowledge-and-product-guide` targeting `v0.57.2` (`ready/` promotion confirmed via `(10188)=a`).
  - Compatibility Tier **T0** (additive shipped guide topics, prompt/manual routing, and `infra.read` alias; zero changes to `*config-manifest.json` or MCP wire schemas; older daemons return an unknown-document error for unavailable `infra.read` stems (`internal/wsdoc/project_tree.go#L68-L75`), and `wsflow-guide/wsflow-guide.md#L46-L50` instructs the agent to fall back to live config/tool discovery; record Compat Ledger **Row 145** at landing for the new MCP-discoverable infra.read stem).

- **(10185)=ok — Expose embedded pack authoring guide via `ws/infra.read`:**
  - Register the single embedded `companion_pack_guide.go` markdown under stem `companion-pack-authoring-guide` in `ws/infra.read` so `wsflow-guide:small`, leads, and Companion Brain read all shipped reference guides through one uniform `infra.read` surface while `/api/companion/authoring/guide.md` serves the exact same embedded bytes with zero duplication.
  - *Rejected:* Exposing via `ws/convention.read` (splits shipped reference guides across two lookup tools).

- **(10186)=ok — Extract a vanilla-safe guide-lookup manual fragment:**
  - Extract or add a clean vanilla-safe lookup fragment (carrying the `wsflow-guide` / `ws/config.list` / `ws/doc` self-help rule) and include it in `vanillaManualParts` without pulling git/ticket-specific pointers (`ws/tickets.query`, `ai-docs/.deps`, `ws/path.generate`) into non-git `vanilla` mode.
  - *Rejected:* Adding full `wsflow-lookups-and-artifacts.md` directly to `vanillaManualParts` (leaks git/ticket workflow rules into non-git workspaces).

- **(10187)=ok — Split shipped product map into two focused auto-indexed guide topics:**
  - Ship two compact auto-indexed topics under `agents-plugin-wsflow/rsrc/`:
    1. `wsflow-guide-werkschaft-product.md`: Dashboard pages ↔ Settings sections ↔ config key prefixes, Desktop app, remote/LAN, Task Manager, extensions, HTTP API families.
    2. `wsflow-guide-companion-and-vrm.md`: Companion levels, Puppeteer director, step-by-step VRM avatar replacement / VRoid Hub & Studio / format & size limits, packs & sources, Rig Studio boundaries, pointers to `companion-pack-authoring-guide` and `ws-companion-anim-clip`.
  - *Rejected:* One monolithic product-guide file (higher token load per on-demand `infra.read`).

- **(10210) [announced, auto-confirmed] — Required compatibility ledger entry:** Record T0 Compat Ledger Row 145 in Phase 1 and verify it at landing. Authority: the promotion request mandates Row 145; (10184) already fixes the T0 release boundary.
- **(10211) [technical, auto-confirmed] — Structural routing tests:** Check stable rule/fragment identifiers, tool names and guide stems rather than full prompt sentences, because the routing contract must coexist with the no-prose-pin constraint. Rejected: verbatim routing-sentence assertions.
- **(10212) [technical, auto-confirmed] — Stem discoverability through required references:** Verify that the shipped companion guide topic and Brain routing name companion-pack-authoring-guide and that infra.read loads it; these references are already required by (10165), (10185), and Phase 1. Rejected: leaving the goal as an unverified choice between an unknown-stem error change and an index change.
- **(10213) [technical, auto-confirmed] — Source-derived companion coverage:** Derive companion key-family coverage from canonical settings manifest/catalog keys in the dashboard.companion namespace rather than a hand-maintained family list, so added families enter the drift check.

- **(10214) [technical, auto-confirmed] — Existing fixture coverage:** Intentionally regenerate affected harness-wording goldens and update existing assembled-byte/include-order fixtures when the approved topics or fragment composition change them; run their exact tests rather than relying on an unspecified targeted subset. Rejected: leaving those existing pins outside Verification.
- **(10215) [announced, auto-confirmed] — Preserve prepare lookup delivery:** The current code-lookup bundle addresses wsflow-lookups-and-artifacts at `agents-plugin-tool/internal/mcp/prepare_catalog.go#L151`, also used by `internal/mcp/testdata/prepare_fidelity/scenarios.json`. Preserve self-help lookup delivery through that bundle after extraction/addition, with matching rule IDs and fidelity coverage.
- **(10216) [announced, auto-confirmed] — Shared-manual landing coordination:** `261227-feat-ws-prepare-progressive-unlock-and-proactive-core` is ready and shares manual parts, resource manifest, and harness goldens. Its Phase 2 byte-parity baseline constrains that ticket's own edits; whichever ticket lands second rebases and regenerates its baseline. Record this as a soft related edge, with no hard prerequisite.
- **(10217) [technical, auto-confirmed] — Define companion coverage families by effective UI destination:** For (10213), group canonical dashboard.companion keys by catalog section plus existing companionSectionByKey/scenery remapping; exclude deprecated and private keys. Keep companion_messenger_theme in appearance. Rejected: per-key prose coverage, which duplicates config.list, or a single dashboard.companion prefix check, which cannot detect a newly mapped destination.

## Constraints

- **Implementation Conventions (binding manuals):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: shipped text must depend on nothing a downstream project lacks — no repo-only paths (`ai-docs/manuals/*`), no ticket stems, no commit hashes.
  - `ai-docs/manuals/skill-authoring.md`: never duplicate MCP tool schemas or `config.list` key descriptions in static prose; compress before adding; document non-derivable product map and decision guidance only; no brittle prose-pin tests.
  - `ai-docs/manuals/wsflow-mirroring.md`: regenerate embedded package assets via `agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` after modifying `agents-plugin-wsflow/rsrc/`.
  - `ai-docs/manuals/release-compatibility.md`: T0 transparent; NEVER add unknown fields to `*config-manifest.json` (`DisallowUnknownFields` is a T3 breaking change).
  - `ai-docs/manuals/config-settings-ui.md`: settings registry/manifests remain canonical; `dashboard-settings-catalog.json` owns catalog section IDs, while navigation and derived UI subpages are mapped by `dashboard-settings-nav.js`, `dashboard-settings-sections.js`, and `dashboard-settings-search.js`.
  - `ai-docs/manuals/testing.md` & `ai-docs/manuals/performance.md`: structural drift tests only (no prose pins, no raw sleeps); keep Brain system prompt token addition minimal.
- **Unchanged boundaries:** `companion.face`, `companion.motion`, and `companion.speak` remain denied to `companion-work`; `mini-assistant` and legacy `companion-body` phone-mode gating are untouched.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Art

- `agents-plugin-tool/internal/wsrsrc/guide_index.go:16-43`: root-level `agents-plugin-wsflow/rsrc/wsflow-guide-<topic>.md` files with `guide_summary` frontmatter are auto-indexed into `{{.GuideTopics}}` / `{{.GuideIndex}}`.
- `agents-plugin-tool/internal/wsdashboard/companion_pack_guide.go#L14-L55`: embeds and serves `assets/companion/authoring/guide.md` (13,968 bytes). `companion_pack_guide_test.go#L764-L795` checks the authoring kit's standalone boundary; `#L809-L923` checks guide limits; `#L925-L944` compares pack.schema.json property names, rather than guide prose, with `ai-docs/manuals/companion-pet-rigging.md`.
- `agents-plugin-tool/internal/mcp/dashboard_settings_ui_catalog_test.go#L17-L73`: two-way structural drift guard between manifests and `dashboard-settings-catalog.json`.

- Integration anchors: `internal/mcp/server_dispatch.go#L792-L795` dispatches `infra.read` to `wsdoc.ReadInfraForPackage`; `internal/wsdoc/project_tree.go#L55-L77` reads package resources. The authoring guide's existing `companionAuthoringFS` is private to wsdashboard (`internal/wsdashboard/companion_pack_guide.go#L14-L15`); wsdashboard already imports wsdoc (`internal/wsdashboard/manuals.go#L9`), and MCP imports both (`internal/mcp/server_dispatch.go#L11-L13`). No authoring-guide accessor exists today.
- Lookup extraction anchor: `internal/mcp/prepare_catalog.go#L151` also names rule ID `wsflow-lookups-and-artifacts`; the existing rule contains git/ticket lookups at `agents-plugin-wsflow/rsrc/lead-workflow-manual/wsflow-lookups-and-artifacts.md#L5-L10`. Guide discovery uses manifest-listed root Markdown files with nonempty `guide_summary` (`internal/wsrsrc/guide_index.go#L16-L53`); the dashboard-embedded guide is outside that index.
- Permission anchors: `internal/mcp/server_inventory.go#L130-L182` denies Brain stage tools, admits doc/config reads and spawning, and leaves `config.tune` subject to approval (`#L271-L295`). Existing `mini-assistant` / `companion-body` infra.read access (`internal/mcp/mini_assistant.go#L20`, `server_inventory.go#L72`) already reads any available stem; this ticket does not change those roles' wiring.
- VRM import anchors: `internal/wsdashboard/companion_pack_install_stage.go#L404-L436` returns 409 for an explicit occupied ID; the Settings UI's automatic filename-derived slug instead receives `-2` / `-3` suffixes on collision. Settings activation writes only the pack (`assets/dashboard-settings-companion-packs.js#L96-L98`); onboarding activation also selects avatar level (`assets/dashboard-onboarding-vrm.js#L405-L421`). Paths in this bullet are relative to `agents-plugin-tool/` or its `internal/wsdashboard/` subtree as indicated.
- Existing verification anchors: `internal/wsrsrc/guide_index_test.go#L11-L66` (`TestGuideTopics`, `TestGuideDocumentLoadWithoutVars`); `internal/mcp/guide_render_test.go#L15-L74` (`TestGuideRenderContracts`); `internal/mcp/workflow_manual_mode_test.go#L16-L89` (`TestVanillaWorkflowManualSmoke`); `internal/mcp/daemon_ui_sections_test.go#L12-L28` (`TestDaemonUIOpenSettingsEnumMatchesAllowlist`); `internal/wsagent/companion_lead_instructions_test.go#L14` (`TestCompanionWorkBrainLeadInstructionsAndCompaction`). Internal paths in these integration/verification anchors are relative to `agents-plugin-tool/`.

## Prior Decisions

- 606b59fe6b (2026-12-22, commit): "Remove SW guidance from the shared spawning-helpers adaptation entirely" — bearing: constrains
- 261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context (2026-12-22, commit 86b8166bec): "wsrsrc gains LoadPartsFS (explicit ordered parts + per-part transform before join) reusing LoadFS machinery" — bearing: supports
- 261214-feat-remote-chat-pwa-readability-and-ws-view (2026-12-14, commit 4f7decc18e): "Changing the prompt head changes the Brain prompt fingerprint, so running Brains report drift and re-prime once; that is the intended update path." — bearing: constrains
- 5a6c953008 (2026-12-10, commit): "infra.read remains substitution-free, so guide documents must use bare tool names." — bearing: constrains
- 261210-feat-wsflow-guide-readonly-agent (2026-12-10, Decisions): "use a single-source-of-truth auto-generated topic index driven by `guide_summary:` frontmatter on shipped `rsrc/*.md` guide docs" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names two rsrc guides, a manual fragment, workflow_manual_mode.go, companion_brain_prompt.go, infra.read integration and tests across five packages. |
| scope.surface | cross-module | agents-plugin-tool/internal/mcp/server_dispatch.go#L792-L795; internal/wsdoc/project_tree.go#L55-L77; internal/wsdashboard/companion_pack_guide.go#L14-L55; agents-plugin-wsflow/rsrc/. |
| scope.new_public_symbol | yes | Decision 10185 adds MCP-discoverable infra.read stem companion-pack-authoring-guide; existing handler at agents-plugin-tool/internal/mcp/server_dispatch.go#L792-L795. |
| scope.new_type_contract | no | Decisions 10164 and 10184 preserve MCP wire schemas and config manifests; the new stem serves the existing embedded Markdown through existing infra.read. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrsrc/guide_index_test.go; internal/mcp/guide_render_test.go, workflow_manual_mode_test.go, dashboard_settings_ui_catalog_test.go; internal/wsdashboard/companion_pack_guide_test.go; internal/wsagent/companion_lead_instructions_test.go. |
| complexity.reuse_points | confirmed | GuideTopics/GuideVars at agents-plugin-tool/internal/wsrsrc/guide_index.go#L16-L53; LoadPartsFS composition at internal/mcp/workflow_manual_mode.go#L32-L84; companionAuthoringFS at internal/wsdashboard/companion_pack_guide.go#L14-L55. |
| complexity.side_effect_risk | moderate | Brain prompt-head edits change its fingerprint and trigger refresh in agents-plugin-tool/internal/wsagent/companion_prompt_source.go#L74-L77; manual fragment composition is shared by wsflow and vanilla. |
| risk.correctness | moderate | Catalog section IDs differ from navigation subpages; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-search.js#L50-L58 and daemon_dom_ui.go#L134-L138; Settings and onboarding activation also differ. |
| risk.fit | moderate | Existing authoring embed belongs to wsdashboard, which imports wsdoc at agents-plugin-tool/internal/wsdashboard/manuals.go#L9; MCP dispatch already imports both packages at internal/mcp/server_dispatch.go#L11-L13. |
| risk.test | moderate | Phase 1 crosses wsrsrc, wsdoc, mcp, wsdashboard and wsagent; existing guide-render checks cover wsflow but do not assert the new vanilla lookup behavior. |
| risk.security_or_contract | moderate | Brain config.tune remains approval-gated and companion stage tools remain denied at agents-plugin-tool/internal/mcp/server_inventory.go#L130-L182 and #L271-L295; new docs span shared callers through infra.read. |

## Phases

### Phase 1: Shipped Werkschaft product & VRM guides, vanilla lookup restoration, Brain routing, and structural drift tests

**Goals:**
1. **Shipped product & companion/VRM guide topics (`agents-plugin-wsflow/rsrc/`):**
   - Author two downstream-safe, concise, auto-indexed `wsflow-guide-*.md` topic files with `guide_summary` frontmatter:
     - `wsflow-guide-werkschaft-product.md`: Dashboard surfaces, Settings pages/sections ↔ config key prefixes (delegating exact schemas/values/defaults to `ws/config.list`/`get` and `ws/doc`), Desktop app, remote/LAN access, Task Manager, extensions, and high-level HTTP API families.
     - `wsflow-guide-companion-and-vrm.md`: Companion levels (`off`/`messenger`/`avatar`), Puppeteer director (`dashboard.companion_director`), full user-facing step-by-step VRM avatar model replacement guide (`Settings > Companion > Avatars & Packs` Global `.vrm` direct upload, VRoid Studio/Hub + license reminder, VRM 0.x/1.0 & 32/40/128 MiB / 32-pack limits, checking `dashboard.companion_level=avatar`, `-2`/`-3` duplicate re-upload & deleting old packs, official cast `Hana`/`Suho`, `.zip`/remote sources, manual pack folder, Rig Studio clip/motion authoring vs mesh/bone boundary), and pointers to `companion-pack-authoring-guide` (`ws/infra.read`) and `ws-companion-anim-clip` (`ws/convention.read`).
   - Regenerate embedded package assets (`agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`).
2. **Single-source exposure of embedded Companion Pack Authoring Guide via `ws/infra.read`:**
   - Wire the already-embedded `companion_pack_guide.go` markdown under `ws/infra.read` stem `companion-pack-authoring-guide` (sharing the exact embedded bytes with `/api/companion/authoring/guide.md` so no second copy can drift) and verify that the shipped companion guide topic and Brain routing name this exact readable stem.
3. **`vanilla` mode guide-lookup restoration (`agents-plugin-tool/internal/mcp/workflow_manual_mode.go` & `agents-plugin-wsflow/rsrc/lead-workflow-manual/`):**
   - Extract or add a vanilla-safe guide-lookup fragment carrying the `wsflow-guide` / `ws/config.list` / `ws/doc` self-help rule and wire it into `vanillaManualParts` (and `wsflow` composition without duplication) so `vanilla`-mode leads (including Companion Brain) receive the lookup rule without leaking git/ticket workflow rules into non-git workspaces. Preserve the self-help rule in the existing `code-lookup` prepare bundle: reconcile its rule IDs in `internal/mcp/prepare_catalog.go#L151` and `internal/mcp/testdata/prepare_fidelity/scenarios.json` with any fragment extraction, then verify delivery through the bundle.
4. **Lean Companion Brain self-knowledge routing (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go`):**
   - Add a compact Werkschaft self-knowledge & lookup routing block to the Brain prompt head: identify Werkschaft clearly, direct product/UI/companion/VRM/API questions to `wsflow-guide:small` / `ws/infra.read` (`wsflow-guide-werkschaft-product`, `wsflow-guide-companion-and-vrm`, `companion-pack-authoring-guide`) / `ws/config.list` / `ws/doc`, direct live config checks/changes to `ws/config.get`/`list`/`tune`, and direct UI navigation to `daemon.ui` (`companion_avatars`, `companion`, `companion_soul`, `appearance`, `scenery`), while keeping stage choreography delegated to stage rules/Puppeteer (`companion.face`/`motion`/`speak` remain denied).
5. **Structural drift & behavior tests:**
   - Auto-index test confirming `wsflow-guide-werkschaft-product` and `wsflow-guide-companion-and-vrm` appear in `{{.GuideTopics}}` / `{{.GuideIndex}}` and load cleanly via `ws/infra.read`.
   - Structural coverage drift test ensuring the Settings catalog section IDs, their actual navigation/subpage mapping, and key companion prefix families stay represented in the shipped product map (structural checks, no brittle prose pins). Derive the companion key-family set from canonical settings manifests and catalog keys in the `dashboard.companion` namespace, grouping by effective UI destination (catalog section plus `companionSectionByKey` / scenery overrides). Exclude deprecated and private keys using the existing catalog/search filters (`dashboard-settings-search.js#L48-L58`, `#L209-L225`); `dashboard.companion_messenger_theme` belongs to appearance. Compare destination groups with structural product-map coverage instead of requiring prose for each key or checking only a single common prefix. Catalog section IDs come from `dashboard-settings-catalog.json`; UI navigation and derived `companion_avatars` / `companion_soul` / `scenery` subpages come from `dashboard-settings-nav.js#L7-L16`, `dashboard-settings-sections.js#L239-L246`, and `dashboard-settings-search.js#L50-L58`; these three are not catalog section IDs. `daemon_dom_ui.go#L134-L138` is the separate `daemon.ui` allowlist.
   - Single-source parity test verifying `ws/infra.read("companion-pack-authoring-guide")` returns the exact embedded Companion Pack Authoring Guide served by `/api/companion/authoring/guide.md`.
   - `vanilla` workflow manual composition test verifying `vanilla` leads receive the `wsflow-guide` lookup rule and do NOT receive git/ticket-only instructions (`ws/tickets.query`, `ai-docs/.deps`, etc.).
   - Companion Brain prompt & inventory tests verifying the self-knowledge routing cues are present while `companion.face`/`motion`/`speak` remain denied on `companion-work`. Routing and vanilla lookup tests assert stable rule/fragment identifiers, tool names, and guide stems rather than full prompt sentences.
   - Intentionally refresh affected claude/codex/pi fixtures under `internal/mcp/testdata/harness-wording/` (`TestHarnessWordingGolden`); preserve or intentionally update the existing `TestLegacyWorkflowManualAssembledBytesPinned` length/hash fixtures and Python include-order assertion in `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py#L99-L110`. These are existing assembly/ordering checks, not new sentence-level routing pins.
6. **Compatibility ledger:** Record the additive `companion-pack-authoring-guide` infra.read stem and shipped routing/docs as T0 transparent in `ai-docs/manuals/release-compatibility.md`, Compat Ledger Row 145, per (10184) and (10210).

**Verification:**
- Confirm Compat Ledger Row 145 records the new infra.read stem as T0 and agrees with (10184)/(10210).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (or `--regen-manifest` + clean diff check)
- Targeted & package Go tests under `agents-plugin-tool/`:
  - `./internal/wsrsrc/...`
  - `./internal/wsdoc/...`
  - `./internal/wsdashboard/...` (targeted companion/guide/settings tests)
  - `./internal/mcp/...` (targeted workflow manual mode, `infra.read`, `server_inventory`, `wsflow-guide` tests)
  - `./internal/wsagent/...` (companion lead instructions test)
- Explicit existing-fixture checks from `agents-plugin-tool/`: `go test ./internal/mcp -run '^TestHarnessWordingGolden$'`; `go test ./internal/wsrsrc -run '^TestLegacyWorkflowManualAssembledBytesPinned$'`. Regenerate the former with `WS_REGEN_HARNESS_WORDING_GOLDEN=1` when required, inspect the changed fixtures, then rerun without regeneration.
- From the repository root: `python3 -m unittest discover -s agents-plugin-wsflow/tests -p test_skill_dispatch_contracts.py`.
- Verify the prepare code-lookup bundle still delivers the self-help lookup rule and its fidelity scenario references remain valid after fragment changes.
- At landing, reconcile the shared manual/manifest/golden baseline with `261227-feat-ws-prepare-progressive-unlock-and-proactive-core` if it landed first.
- Verify downstream shipped-surface boundary (zero `ai-docs/manuals/` paths, ticket stems, or repo-only references in shipped `rsrc/` or Brain prompt).


### Result (972956b646) - 2026-12-28

- Landed two auto-indexed shipped guides for the Werkschaft product map and Companion/VRM replacement, with live config/tool discovery as the source of exact schemas and defaults. The product map covers canonical catalog sections, actual navigation destinations, and source-derived Companion destination groups.
- Exposed `companion-pack-authoring-guide` (optional `.md`) through MCP `infra.read` using the existing dashboard embed, byte-identical to the HTTP authoring route. Generic infra loading and malformed-name rejection remain intact.
- Shared `guide-lookups` now reaches wsflow and vanilla leads once, and the prepare `code-lookup` bundle still delivers it. Compact Brain routing names the shipped guides, live lookups, and matching Settings sections; stage choreography remains denied and config writes remain approval-gated.
- Added ten independently runnable behavior/structural tests, including actual Settings JavaScript execution and negative drift cases. Intentionally refreshed manifest hashes, three harness-wording goldens, assembled-byte pins, and the Python include-order fixture. Review repairs corrected navigation facts and made the tested authoring stem independent of the production constant.

verification:
- Final code HEAD: `972956b646dd30805f7c2a60efa95e6e1bb4541d`; complete code range: `d54d3c45fac2af567d94d5b556f0bb69bb9f491d..972956b646dd30805f7c2a60efa95e6e1bb4541d`.
- Final focused Go verification compiled and exercised `internal/mcp`, `internal/wsdashboard`, `internal/wsrsrc`, `internal/wsdoc`, `internal/wsagent`, and `internal/wstestutil`: 87 passing test events, zero failures/skips/warnings. This includes all ten new tests, `TestHarnessWordingGolden`, `TestLegacyWorkflowManualAssembledBytesPinned`, prepare fidelity, permission boundaries, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestCommonCodeHasNoHarnessNameBranch`, and `TestConvRecStaticGuard`.
- Python dispatch contracts: 27 passed; downstream shipped-boundary contracts: 11 passed. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `git diff --check`: exit 0, zero warnings. `ws/tickets.verify`: passed.
- Exact commands, exit statuses, and counts are retained in `.verification.local/companion-final-972956b646.log`; raw Go JSON is in `.verification.local/companion-final-972956b646-go-contracts.log`. Earlier full `wsrsrc` and `wsdoc` package runs also passed; changed-input guide/manifest contracts were rerun at the final code HEAD.
- Compatibility: T0, Compat Ledger Row 145; Rows 139–144 remain byte-identical to the base and next row is 146. No schema, config-manifest, hello, or durable-store change; zero new ratchet baseline rows.

review:
- Completed scope: full, all four independent read-only `:large` lenses. Round 1 reviewed the full base..`f1c32c6bcb` range; fresh round 2 reviewed all repairs through the exact final code HEAD. Final counts: zero Critical, zero Important, one optional fit Minor; no emitted escalation in any of the eight artifacts.
- All findings artifacts are under clone-local `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@91a1a227/review-paths/`:
  - Round 1 correctness: `bf3ee86d-01-findings.md`; fit: `a89b1492-01-findings.md`; test: `70cca077-01-findings.md`; performance: `f9c7fc6d-01-findings.md`.
  - Round 2 correctness: `5857c146-01-findings.md`; fit: `945806c5-01-findings.md`; test: `7c4f8030-01-findings.md`; performance: `e9cdb99c-01-findings.md`.
- Four same-daemon clean read-only large receipts cover the exact final code HEAD and complete code range. The receipt API returns no separate ID; identities are `reviewer_reply_id` plus `created_at`:
  - correctness: `bondingcursiveoctanezestfully`, `2026-12-28T13:35:18Z`.
  - fit: `scorpionfootericyunstaffed`, `2026-12-28T13:35:08Z`.
  - test: `enzymemyselfthumbmortician`, `2026-12-28T13:35:13Z`.
  - performance: `lushnessexaltedporridgelyricist`, `2026-12-28T13:34:50Z`.

decisions:
- Kept the existing dependency join at MCP dispatch instead of introducing an import cycle, registry, or duplicate authoring document.
- Retained the optional duplicate Companion destination table: both maps are structurally checked; consolidation would expand this repair into a test-contract refactor. This is the one remaining Minor and has no behavior defect.
- The final commit is ticket-only after the reviewed code HEAD. The implementation branch and worktree are retained for the lead; no merge, push, or explicit lease release was performed.

dogfood_surprises:
- Parent `exec.tail` could not read a completed child-reported exec ID (`exec job not found`). Retained shared verification logs and explicit parent final verification supplied inspectable evidence instead; reported to the lead.

known_limits:
- Structural drift tests cover Settings topology, Companion destination families, discovery, single-source parity, lookup delivery, and permissions; they do not prove every descriptive guide sentence against future UI changes.
- One optional duplicate-table Minor remains. No live UI/GUI or native Windows/Linux acceptance was performed for this nonvisual documentation/prompt/read-accessor change.

omitted:
- Unfiltered mega-package, race, browser, and release suites were not run: the affected surface changes no concurrency, scheduling, storage, or rendered UI. Focused affected-package contracts and the small document/resource packages cover the change.
