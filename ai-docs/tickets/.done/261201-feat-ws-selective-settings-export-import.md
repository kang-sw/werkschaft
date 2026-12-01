---
title: "설정 선택 내보내기/들여오기 (ZIP + 티어 라우팅 Sugar)"
related:
  261127-feat-ws-tier-routing-caller-target: "non-blocking context: adds @caller/@lead routing syntax; export/import preserves raw payloads through the active wsconfig parser and runs @caller/@lead fixtures if landed"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 018b09d478283d2f
sage-review-design-reviewed: 018b09d478283d2f
completed: 2026-12-02
---

# Selective Settings Export/Import and Tier Routing Toolbar Sugar

## Background

Users need to move selected portable settings between machines and projects without copying credentials, host bindings, or executable profiles. Deliver the Visual Studio category/key checkbox-tree pattern in the general Settings header, with a Tier Routing shortcut into the same dialog.

Source baseline: develop `16f133f0f`; ticket branch `impl/develop/ticket-settings-export-import`. This ticket captures owner-settled policy and is prepared for promotion review; it remains in todo until the normal populated-facts design/completeness promotion review. No ticket-handler execution is part of authoring.

## Decisions

- **Product shape — owner (37)=a, (38)=a.** Add **Export Settings / Import Settings** actions to Settings' `.shd-top` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`. Each opens the shared category/key checkbox-tree dialog. Export is selective by default; import defaults to selection with preview, diff, and warnings before Apply. Reject whole-config copy and silent immediate import because users must control the transferred subset.
- **Tier Routing sugar.** Add a shortcut button to the graph toolbar built in `dashboard-settings-tiers.js`. It opens exactly that general dialog with `tier_routing` and `fixed_tiers` pre-checked; it does not fork the dialog, format, endpoints, or policy. Other categories remain available. Reject a tier-only transfer subsystem because it duplicates the general capability.
- **Scope and mutation.** Export raw stored records separately by source scope; never export merged effective/default/inherited values. Import only checked records into the active `global` or `project` target, in one locked atomic transaction. Preview identifies source and target, changed/unchanged values, skips, and warnings. Preserve unchecked destination values. On project-to-global import automatically exclude only the routing `bare` section and warn; retain other valid selected routing content. Enforce existing key scope restrictions (including global-only keys), selector validation, graph/bundle reference rules, and companion alias reconciliation. Unknown keys remain skip diagnostics, never writable arbitrary fields. Refresh general settings and tier-routing snapshots for **both scopes** after a successful apply; a stale preview fails without writes and requires a fresh preview.
- **Server security boundary.** A positive portable-key allowlist and higher-priority hard exclusions govern export, preview, and apply. Client category/checkbox lists confer no authority. Reject prefix-wide adapter export, client-only filtering, and whole raw config serialization: present and future sensitive members must not leak. Validate nested payloads and selectors as well as root key names; diagnostics must not echo excluded secret values.
- **Allowed categories.** `tier_routing`: `agent.tier_routing`, `agent.tier_routing_expose`, `agent.tier_routing_guidance`, `agent.tier_routing_dynamic`, `agent.tier_routing_dynamic_classifier`, global-only `agent.tier_aliases`. Preserve raw routing targets losslessly without rewriting relative targets (including 0.55 `@caller`/`@lead` once `261127-feat-ws-tier-routing-caller-target` lands). `fixed_tiers`: `agents.tier`, `agents.model_aliases`. `workflow`, `agents`, `compaction`, `prompts`: portable workflow/review-watermark/language/supervisor/web-search/compaction/merge-size and `prompt.*` settings. `adapters`, `companion`: portable Claude/AGY preferences, dashboard audit/voice model/language, companion level/mode/pack/soul/tier settings. Category membership alone never bypasses the exclusions.
- **Hard exclusions.** Never export, and reject or strip on import: API keys, credential slots and endpoint definitions (including `agent.werk_endpoints`, `dashboard.voice_openrouter_shared_key`); machine-local paths/host bindings (`agent.git_search_roots`, `worktree_pool`, `dashboard.port`, `dashboard.lan_enabled`, `dashboard.onboarding_completed`, `dashboard.companion_sources`, `dashboard.companion_soul_dir`); arbitrary executable profiles (`agent.profile.*`, `worktree.profile.*`). Absolute machine paths inside an otherwise portable record are not made portable by its category.
- **Bundle contract.** `ws-settings-bundle/v1` is a ZIP containing `manifest.json`, raw per-scope records, and skip/warning diagnostics. Preserve stored string encodings, structured JSON, tier selectors and raw model-alias records; no effective-value flattening or rewriting relative routing targets. Manifest identifies the format/version and scope record membership. Pin the concrete JSON schema and member names with round-trip fixtures in Phase 1; do not extend existing config.json or MCP schemas.
- **Security and I/O.** Stream ZIP downloads from memory with **zero bundle temp files**. Validate uploads in memory: at most **32 files**, at most **2 MiB total actual uncompressed bytes** (enforce during decompression, not just ZIP headers); reject zip-slip/absolute paths, duplicate entries, encrypted entries, invalid or unsupported manifests and malformed records. Revalidate the selected subset on apply. Reuse wsconfig locked atomic persistence and a `revision` conflict guard covering the complete target state, checked under the write lock. Reject per-key write loops because they permit partial apply. Existing config atomic-replacement temp files remain the persistence mechanism; the zero-temp requirement concerns bundle processing.
- **Frontend.** New independent dialog/tree logic is strict TypeScript ESM in `agents-plugin-tool/frontend/src/`, compiled into `internal/wsdashboard/assets/generated/`; existing JS receives minimal mount hooks. Reject a new classic-script implementation or broad migration of existing JS. All user-visible strings have all 11 locale translations.
- **Compatibility: T0 transparent, owner-settled.** Add dashboard HTTP endpoints/UI only; existing config.json shape, values, MCP tools/arguments, and hello contract remain unchanged. Existing clients continue to work and older daemons ignore the new UI capability by serving their own older page. The ZIP is an external interchange artifact, not a replacement persistence format. No new-version-only settings are synthesized by import.
- **Landing order and `@caller`/`@lead` coverage — settled (39), Option A.** Keep this ticket independent of `261127-feat-ws-tier-routing-caller-target` (`related:` context only, no `blocked-by:`). Preserve raw stored `agent.tier_routing` payloads without rewriting relative targets and validate through whichever grammar `wsconfig.ParseTierRouting` accepts at implementation time; run `@caller`/`@lead` unit and browser fixtures automatically if `261127-feat-ws-tier-routing-caller-target` has landed first, otherwise defer only those `@caller`/`@lead` fixtures until it lands. Rejected: hard `blocked-by:` prerequisite on `261127-feat-ws-tier-routing-caller-target`, which would serialize an independent T0 feature behind an unlanded T3 ticket.
- **Preview blocking for project-scope bundle violations — (40) (technical, Sage design review).** Preview runs `SetStructuredIf` scope and bundle-reference rules (`agents-plugin-tool/internal/wsconfig/structured.go:180-186`) — no new or modified bundles on a `project` target, and every referenced bundle must exist in the target's Global scope — and marks violating `agent.tier_routing` rows as non-applicable/blocking with an actionable diagnostic (e.g., directing Global import first when referenced bundles are absent) while Apply enforces the same check under the write lock. Rejected: deferring bundle/scope validation until Apply, which lets users check an unapplicable row only to hit a late apply failure.
- **Stateless apply payload transport — (41) (technical, Sage design review).** Apply is stateless: the client re-submits the bundle ZIP (already held in browser memory within the 2 MiB cap) together with the checked selection, target scope, and preview `revision`, and the server re-parses and revalidates the ZIP in memory before acquiring the write lock. Rejected: server-held preview tokens (adds stateful memory lifecycle, TTL/eviction rules, and restart fragility) or trusting client-echoed parsed values (duplicates wire schema without removing full server validation).
- **Global-only keys on a project target — (42) (technical, Sage design review).** Preview marks global-only records (`agent.tier_aliases` and global-only `dashboard.*` keys) as non-applicable skip rows with a scope diagnostic when the target is `project` (matching unknown-key UI treatment so they cannot be checked); if a forged apply request explicitly selects one for a `project` target, Apply aborts the batch without writes. Rejected: leaving global-only keys selectable in project preview and failing only at Apply.
- **Dangling local-endpoint `provider` references in `fixed_tiers` — (43) (technical, Sage design review).** Preserve `AgentTier.Provider` (`agents-plugin-tool/internal/wsconfig/config.go:80-85`) as a portable provider ID (never exporting endpoint definitions or credentials) and emit a non-blocking preview warning only when an imported `agents.tier` or `agents.model_aliases` record references a local-endpoint provider (`wsconfig.IsLocalWerkProvider`, `agents-plugin-tool/internal/wsconfig/werk_endpoints.go:22-25`) whose endpoint name is absent from the destination's `agent.werk_endpoints` (keep built-in credential provider IDs resolved via `wscred.Lookup` silent, and never echo secret values). Rejected: warning on built-in provider IDs (false positives on ordinary bindings), importing missing local endpoints silently, or stripping `provider` and breaking portable bindings across machines sharing endpoint IDs.
- **Initial dialog mode and in-dialog mode switch — (44) (technical, Sage completeness review).** The shared dialog includes an in-dialog `Export` / `Import` mode switch. The Settings header's **Export Settings** opens in `Export` mode and **Import Settings** opens in `Import` mode; the Tier Routing toolbar shortcut opens the identical dialog in `Export` mode with `tier_routing` and `fixed_tiers` pre-checked, and switching to `Import` inside the dialog retains that `tier_routing` + `fixed_tiers` initial category filter for the uploaded bundle preview. Rejected: adding two buttons to the compact graph toolbar or locking the shortcut to export-only.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- Read applicable manuals before implementation: `ai-docs/manuals/shipped-surface-boundary.md`, `performance.md`, `release-compatibility.md`, `config-settings-ui.md`, `dashboard-style.md`, and `frontend-typescript.md` under `ai-docs/manuals/`. Apply `ws-mcp.md` if touching MCP internals and `skill-authoring.md` if editing conventions/prompts. Implementation adds no MCP tool.
- Storage classification is **Type 5** for existing externally readable config files; bundle bytes and preview data are transient memory. Keep existing config persistence discipline rather than introducing a transfer store. Measure file operations per export/preview/apply, including existing config reads/locks/replacement; zero bundle temp writes and no extra per-key persistence. Record latency/counts and the test platform; Windows with antivirus is the target baseline.
- Follow Frontend Minimal Updates: patch changed keyed rows, batch writes before layout reads, no settled idle frame loop. Use existing borderless tonal surfaces and tokens, keyboard focus/checkbox mixed state, accessible labels, dismissal and focus return. Render imported labels/values as text.
- Generated frontend output is git-ignored; track TypeScript sources and asset delivery tests, not built .mjs files. Serve the compiled module via the existing guarded content-hashed generatedAsset pattern.
- Full locales: `de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`, in `agents-plugin-tool/internal/wsi18n/tables/`.
- No profile execution, credential migration, repo/builtin/session writes, automatic Git sync, or change to canonical settings resolution is included.

## Prior Art and Source Evidence

Paths below are relative to the repository; searches identify implementation sites rather than frozen edit coordinates.

- `agents-plugin-tool/internal/mcp/config_registry.go`: search `configRegistry`, `Key:`, `agents.tier`, `prompt.`; registry includes generated prompt points and scalar registrations. Compare the complete registry, scalar keys and embedded adapter manifests with the explicit catalog, not just visible tree rows.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`: all existing catalog rows are accounted for in the inventory below. It lacks a separate `agents.model_aliases` row; transfer must cover `Config.Agents.ModelAliases` explicitly.
- `agents-plugin-tool/internal/wsconfig/config.go:40` defines raw `Overrides` strings and `:47` defines `StructuredOverrides` JSON; `:50-52` defines typed agent tiers/model aliases; `:860` starts `updateConfigFile`, whose locked mutation preserves unknown members through `preserveConfigMembers` (`agents-plugin-tool/internal/wsconfig/preserve.go:11-26`).
- `agents-plugin-tool/internal/wsconfig/structured.go:129-193` defines `SetStructuredIf`, which checks preconditions within the config lock and preserves Global-before-Project lock ordering. This is a single-key helper, not an atomic multi-key import API. Reuse/extend the transaction boundary for one validated batch.
- `agents-plugin-tool/internal/wsdashboard/config_routes.go:464-471` requires a revision for tier-routing mutations, then installs `TierRoutingAt` under the locked writer. Import needs a guard for the entire selected target snapshot; using only a routing hash would miss concurrent scalar edits. Preserve global-bundle/project-reference validation already in these routes.
- `agents-plugin-tool/internal/wsconfig/snapshot.go`, `agents-plugin-tool/internal/wsconfig/global.go`, `agents-plugin-tool/internal/wsconfig/resolver.go`, `agents-plugin-tool/internal/wsconfig/tier_routing.go`, `agents-plugin-tool/internal/wsconfig/tier_routing_scope.go`, and `agents-plugin-tool/internal/wsconfig/override_compat.go` supply raw scope access, validation and compatibility behavior; search `TierRoutingRevision`, `ValidateTierRoutingScope` (plus `@caller`, `@lead` once `261127-feat-ws-tier-routing-caller-target` lands).
- Settings header: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` search `shd-top`; tier toolbar: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js` search `toolBar`/scope state. Existing split graph modules remain intact.
- T0 evidence at baseline: the existing writer keeps the same Config fields via `agents-plugin-tool/internal/wsconfig/config.go:34-52`, `updateConfigFile` (`:852-877`) and `preserve.go:11-26`; no bundle reader is added to normal config load. Existing MCP readers/writers retain their contract in `agents-plugin-tool/internal/mcp/config_registry.go`. Implementation verification must cite final source lines proving no new schema/field or mandatory connection surface was introduced; reopening requires no recovery migration.

## Key Inventory Boundary

This inventory reviews every catalog row at the stated baseline. It is a portability audit, not permission to blindly include future members of any wildcard. Explicit server registrations and tests must account for all registry-only and raw-config members too. A newly discovered key defaults to skip until explicitly classified portable. Hard exclusions override every row below.


| Catalog key | Transfer category / treatment |
|---|---|
| review.watermark_mode | workflow (portable values only) |
| review.watermark_merges | workflow (portable values only) |
| review.watermark_lines | workflow (portable values only) |
| agent.werk_endpoints | Hard-excluded |
| workflow.lang | workflow (portable values only) |
| workflow.profile | workflow (portable values only) |
| workflow.prefer_subagent | workflow (portable values only) |
| workflow.prefer_diagram | workflow (portable values only) |
| workflow.whiteboard_enabled | workflow (portable values only) |
| workflow.tracker_enabled | workflow (portable values only) |
| hosted.plugin_package | workflow (portable values only) |
| bootstrap_alarm | workflow (portable values only) |
| sage_review | workflow (portable values only) |
| sage_review_design | workflow (portable values only) |
| ticket_review_auto_ack | workflow (portable values only) |
| review_phase | workflow (portable values only) |
| agents.tier | fixed_tiers (harness/tier selectors) |
| agent.tier_routing_expose | tier_routing (global-only for agent.tier_aliases) |
| agent.tier_routing_guidance | tier_routing (global-only for agent.tier_aliases) |
| agent.tier_routing_dynamic | tier_routing (global-only for agent.tier_aliases) |
| agent.tier_routing_dynamic_classifier | tier_routing (global-only for agent.tier_aliases) |
| agent.tier_routing | tier_routing (global-only for agent.tier_aliases) |
| agent.tier_aliases | tier_routing (global-only for agent.tier_aliases) |
| agent.child_waiting_days | agents (portable values only) |
| agent.keep_awake_during_turns | agents (portable values only) |
| agent.quota_continuation | agents (portable values only) |
| agent.git_search_roots | Hard-excluded |
| exec.native_tool_removal | agents (portable values only) |
| agent.worker_supervisor | agents (portable values only) |
| agent.worker_supervisor_cooldown_minutes | agents (portable values only) |
| agent.worker_supervisor_alert_cap | agents (portable values only) |
| agent.werk_web_search | agents (portable values only) |
| agent.werk_web_search_max_uses | agents (portable values only) |
| agent.werk_web_search_max_results | agents (portable values only) |
| agent.werk_web_search_engine | agents (portable values only) |
| agent.werk_web_search_siwc | agents (portable values only) |
| compaction.lead_mode | compaction (portable values only) |
| compaction.summary_mode | compaction (portable values only) |
| compaction.worker_mode | compaction (portable values only) |
| compaction.lead_advisory | compaction (portable values only) |
| compaction.lead_hard | compaction (portable values only) |
| compaction.worker_advisory | compaction (portable values only) |
| compaction.worker_hard | compaction (portable values only) |
| worktree.nudge_stale_days | compaction (portable values only) |
| worktree.nudge_preserved_gb | compaction (portable values only) |
| worktree_pool | Hard-excluded |
| git.merge_size_soft_bytes | compaction (portable values only) |
| git.merge_size_hard_bytes | compaction (portable values only) |
| git.merge_size_extensions | compaction (portable values only) |
| git.merge_size_soft_lines | compaction (portable values only) |
| git.merge_size_hard_lines | compaction (portable values only) |
| claude.compaction_advisory_enabled | adapters (explicit portable key) |
| claude.compaction_advisory_percent | adapters (explicit portable key) |
| claude.manual_injection_enabled | adapters (explicit portable key) |
| claude.mailbox_drain | adapters (explicit portable key) |
| claude.display_summary_enabled | adapters (explicit portable key) |
| claude.status_band_enabled | adapters (explicit portable key) |
| claude.dashboard_enabled | adapters (explicit portable key) |
| claude.display_summary_model | adapters (explicit portable key) |
| claude.display_summary_style | adapters (explicit portable key) |
| claude.display_summary_context_tokens | adapters (explicit portable key) |
| claude.mcp_watchdog_enabled | adapters (explicit portable key) |
| claude.mcp_watchdog_interval_minutes | adapters (explicit portable key) |
| claude.exec_cutover_enabled | adapters (explicit portable key) |
| agy.model_wait_timeout_seconds | adapters (explicit portable key) |
| agy.model_wait_retries | adapters (explicit portable key) |
| agy.stall_log_check | adapters (explicit portable key) |
| agy.http2_frame_trace | adapters (explicit portable key) |
| agy.prefer_native_subagent | adapters (explicit portable key) |
| agy.avoid_agy_subagent | adapters (explicit portable key) |
| dashboard.enabled | Skip: outside the selected portable audit/model/language subset |
| dashboard.port | Hard-excluded |
| dashboard.lan_enabled | Hard-excluded |
| dashboard.mailbox_undelivered_minutes | Skip: outside the selected portable audit/model/language subset |
| dashboard.audit_session_cap_mib | adapters |
| dashboard.audit_total_cap_mib | adapters |
| dashboard.audit_body_cap_kib | adapters |
| dashboard.audit_retention_days | adapters |
| dashboard.onboarding_completed | Hard-excluded |
| dashboard.voice_backend | Skip: outside the selected portable audit/model/language subset |
| dashboard.voice_backend_order | Skip: outside the selected portable audit/model/language subset |
| dashboard.voice_openrouter_shared_key | Hard-excluded |
| dashboard.voice_model | adapters |
| dashboard.voice_openrouter_model | adapters |
| dashboard.voice_language | adapters |
| dashboard.companion_level | companion (portable values only; no absolute paths) |
| dashboard.companion_enabled | companion (portable values only; no absolute paths) |
| dashboard.companion_mode | companion (portable values only; no absolute paths) |
| dashboard.companion_director | companion (portable values only; no absolute paths) |
| dashboard.companion_stage_scene | companion (portable values only; no absolute paths) |
| dashboard.companion_pack | companion (portable values only; no absolute paths) |
| dashboard.companion_preset | companion (portable values only; no absolute paths) |
| dashboard.companion_outfit | companion (portable values only; no absolute paths) |
| dashboard.companion_hair | companion (portable values only; no absolute paths) |
| dashboard.companion_eyes | companion (portable values only; no absolute paths) |
| dashboard.companion_attachments | companion (portable values only; no absolute paths) |
| dashboard.companion_palette | companion (portable values only; no absolute paths) |
| dashboard.companion_agent_cooldown_seconds | companion (portable values only; no absolute paths) |
| dashboard.companion_agent_hourly_cap | companion (portable values only; no absolute paths) |
| dashboard.companion_sources | Hard-excluded |
| dashboard.companion_soul | companion (portable values only; no absolute paths) |
| dashboard.companion_soul_dir | Hard-excluded |
| dashboard.companion_body_tier | companion (portable values only; no absolute paths) |
| dashboard.companion_work_tier | companion (portable values only; no absolute paths) |
| worktree.profile.* | Hard-excluded |
| agent.profile.* | Hard-excluded |
| preference.* | prompts (portable values only) |
| prompt.* | prompts (portable values only) |

Raw non-catalog record: `agents.model_aliases` belongs to `fixed_tiers`; preserve its stored map rather than synthesizing it from resolved tiers. Registry-only and unknown records remain fail-closed until the explicit portability audit classifies them. Credential slots/API-key fields and machine-local source lists (including future `dashboard.extension_sources` if `261127-feat-ws-plugin-marketplace-python-ipc` lands) are hard-excluded regardless of their location.


## Prior Decisions

- 0a6a7f99 (2026-11-30, commit): "T3 for v0.55.0. Older graph readers reject the slots member and interpret sized bundle pointers as node pointers." — bearing: constrains
- dd6c14ac (2026-11-22, commit): "The revision hashes the compacted stored bytes from the global file layer that handleConfigMutation already reads ... The check adds no file read to the write path." — bearing: constrains
- 2916787d (2026-11-29, commit): "Tests rewritten or added: tier-routing.browser.cjs and tier-routing-model.test.cjs; settings-combobox.browser.cjs was adapted to the inspector bundle editor." — bearing: supports
- f4bef1cb (2026-11-26, commit): "Merged Phase 1 Tier Routing Settings page split, agent.tier_routing_expose toggle, agent.tier_routing_guidance prose key ... and agent.tier_aliases deprecation clear banner." — bearing: supports
- 1cdd2f6f (2026-10-20, commit): "The repo writer edits a raw member map instead of round-tripping Config ... and keeps members a newer ws wrote." — bearing: constrains
- 6b3ea800 (2026-06-19, commit): "flock primitive: github.com/gofrs/flock per Lead Decision 1 (cross-platform, auto-release, no stale-lock-file)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig/, agents-plugin-tool/internal/wsconfigservice/, agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/frontend/src/, agents-plugin-tool/internal/wsi18n/tables/ |
| scope.surface | cross-module | planned dashboard HTTP handlers plus wsconfig, wsconfigservice, wsdashboard assets, frontend TypeScript, and i18n |
| scope.new_public_symbol | no | no exported Go symbol is named; route naming is explicitly internal in Phase 1 |
| scope.new_type_contract | yes | ws-settings-bundle/v1 and export/preview/apply request/response schemas |
| scope.test_surface | new-files | new Go export/preview/apply tests, TypeScript node:test dialog tests, and generatedAsset dev-root test; existing suites include agents-plugin-tool/internal/wsconfig/*_test.go, agents-plugin-tool/internal/wsdashboard/config_routes_test.go, config_tier_routing_test.go, config_tier_routing_project_test.go, config_settings_browser_test.go, generated_assets_test.go, and agents-plugin-tool/frontend/src/*.test.ts |
| complexity.reuse_points | confirmed | reuses updateConfigFile, SetStructuredIf, dashboard access guards, existing tier-routing revision routes, and generatedAsset delivery |
| complexity.side_effect_risk | high | Atomic multi-key writes span raw tiers, scalar and structured records in two target scopes |
| risk.correctness | high | Full-state revision and cross-scope references must remain valid under concurrent writers |
| risk.fit | moderate | Shared dialog bridges classic JS settings and strict TypeScript ESM with two entry points |
| risk.test | high | ZIP rejection, late validation, write failures, concurrency and both-scope refresh require distinct fixtures |
| risk.security_or_contract | high | Untrusted ZIP and nested records must not expose credentials or bypass server allowlists |

## Phases

### Phase 1: Server-enforced selective ZIP export, preview, and atomic apply

Deliver the allowlist/denylist registry and additive dashboard HTTP export/preview/apply handlers. Keep route naming internal to this implementation and document the exact request/response schema in endpoint tests. Reuse dashboard access guards and resolved target identity; bundle input cannot select arbitrary filesystem paths or confer authority.

Export takes a checked scope/key/selector subset and emits the v1 ZIP from raw stored records. Preview validates the upload and produces the selectable tree, source/target diff, skip/warning diagnostics and target revision without mutating config. Per `(40)`, `(42)`, and `(43)`, preview marks project-scope `agent.tier_routing` bundle/reference violations and global-only keys on a `project` target as non-applicable/blocking rows with actionable diagnostics, and emits non-blocking warnings when `agents.tier`/`agents.model_aliases` reference a local-endpoint `provider` (`wsconfig.IsLocalWerkProvider`) absent from the destination's `agent.werk_endpoints` (keeping built-in providers silent). Apply is stateless per `(41)`: it receives the re-submitted bundle ZIP with the checked subset, target scope, and preview revision, reruns security/type/scope/reference validation under the same memory bounds, and commits all eligible checked changes once. Strip hard-excluded input with diagnostics or reject it, but never persist it; unknown keys are skips. Invalid selected portable values, forged selection of non-applicable global-only/project-bundle rows, and stale revisions abort the entire batch. A source absent value does not silently reset the target; unchecked/absent keys remain unchanged. Source-scope records stay distinct in preview; selecting conflicting source values for one target key must not silently choose a winner.

Cover raw agent tiers/model aliases alongside scalar and structured overrides, exact harness/tier selectors, global-only restrictions, existing alias reconciliation, lossless raw relative-target preservation (validated through the active `wsconfig` parser, covering `@caller`/`@lead` once `261127-feat-ws-tier-routing-caller-target` lands), multi-tier bundle references and project-only bare stripping on project-to-global transfer. Atomic batch validation must not weaken current graph cross-scope lock ordering or reference protections. No UI work is required in this phase.

Verification boundary:

- Go unit/HTTP tests for raw round trips in global/project scope, inherited values absent from export, selected-only apply, stateless ZIP re-submit on apply, unknown-key skips, global-only-on-project preview skips vs forged-apply aborts, project-target bundle/missing-global-bundle preview blocking, dangling local-endpoint `provider` (`wsconfig.IsLocalWerkProvider`) warnings without secret disclosure (and built-in providers remaining silent), excluded-value non-disclosure and forged client selections. Assert every catalog/registry entry is classified, including raw model aliases, generated prompt registrations and manifest keys; future additions fail the audit test until classified.
- Security fixtures for traversal with both separator forms, absolute/drive paths, duplicate names, encrypted ZIPs, excess file counts, deceptive decompressed lengths/ZIP bombs, malformed manifest/JSON, unsupported format versions and nested sensitive values. All rejection cases leave config bytes unchanged.
- Concurrent/stale target writes, validation failure late in a multi-key batch, file-write failure and no-op import prove no partial persistence or unrelated-key loss. Include general-scalar races as well as tier-routing races. Confirm bare-only stripping warning and lossless raw target preservation (run `@caller`/`@lead` fixtures automatically if `261127-feat-ws-tier-routing-caller-target` has landed; otherwise defer only those fixtures until it lands).
- Compatibility fixtures show unchanged schema, existing MCP config operations and old-format config reads/writes; confirm reopening through the same Config reader requires no migration. Record final source citations for the T0 verdict.
- Run focused tests in internal/wsconfig, internal/wsconfigservice and internal/wsdashboard from agents-plugin-tool, including race-enabled mutation tests where supported. Record exact commands/results and export/preview/apply file-operation counts; distinguish bundle I/O from existing Type 5 config persistence.

### Result (de8edcfb9) - 2026-12-01

Landed the server contract in de8edcfb9 with codec/audit b00a5a2f4, safety/measurement eff741f04, endpoint/production-catalog contracts 08f7e7ad7, stricter legacy Project reference checks 71a19dc33 and review corrections 74ec39e50. Raw source extraction bypasses effective defaults and companion reconciliation; legacy tiers and model aliases remain independent selector records. One locked batch preserves unchecked values and unknown config members, validates the complete target revision under the writer lock, and skips replacement for no-ops.

The pinned ZIP contains manifest.json ({format: "ws-settings-bundle/v1", scopes}), diagnostics.json and declared records/global.json / records/project.json arrays. Record IDs identify source scope, key and selectors, independently of value. The bounded in-memory decoder enforces actual expanded bytes and structural/path/member constraints. Uploaded diagnostics are validated then discarded; preview regenerates safe codes and redacts unsafe values. Catalog inventory audits cover concrete registrations, generated prompts, adapter manifests and raw model aliases.

HTTP catalog/export/preview/apply routes reuse local same-origin settings authorization and target identity resolution. Apply resubmits the ZIP, checked IDs and revision. Project bundle/global-only constraints are non-applicable preview rows and locked apply checks; Project-to-Global strips only routing bare. Missing local providers warn without stripping provider IDs. Ordinary settings mutation semantics remain intact.

Verification:
- go test -short -race ./internal/wsconfig ./internal/wsconfigservice ./internal/wsdashboard ./internal/mcp -run 'Transfer|Config|Settings|GeneratedAsset' -count=1 -timeout 5m: PASS (4.786s / 6.565s / 10.204s / 61.348s).
- go test -short -race ./internal/wsconfig ./internal/wsconfigservice -count=1 -timeout 5m: PASS before the final reference/review corrections; focused TestTransfer race rerun after review corrections: PASS (1.870s / 2.237s).
- Production HTTP/catalog TestConfigTransfer verbose race suite: PASS; includes graph/scalar writer races, global deletion references, unchanged legacy Project bundle references, raw scopes/tiers/aliases, exclusions and authorization.
- GOOS=windows go vet ./...: PASS, no output. This is cross-compilation validation, not Windows runtime measurement.
- Independent lite review artifact: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c28b770d/review-paths/84189949-01-findings.md. One Important nested credential-name exclusion gap and two Minor consistency findings fixed in 74ec39e50; no Critical findings. Added normalized access/private-key and compound-token tests, diagnostics array assertion and empty-file transaction regression. Lite policy calls for no re-review.

Storage/I/O evidence (macOS fixture, wsstate operation counters, single samples): export 4 operations / 211.167 us; preview Global 4 / 125.417 us and Project 4 / 49.625 us; changed apply Global 11 / 353.75 us and Project 14 / 297.25 us; no-op Global 5 / 50.083 us and Project 8 / 57.166 us. Counts include config reads/stat, lock/unlock/mkdir attempts and one existing Type 5 replacement on changed apply. Underlying flock implementation syscalls are outside this counter convention. Bundle processing creates zero temp files; no-op creates no replacement temp. A Windows antivirus host was unavailable, so Windows latency and syscall totals remain unmeasured.

T0 final evidence: Config fields and schemaVersion=1 remain at agents-plugin-tool/internal/wsconfig/config.go:17,34-52; unchanged normal loader at :112 and MCP registry resolver at internal/mcp/config_registry.go:919 consume the same format. New batch writes retain schemaVersion at internal/wsconfig/transfer.go:105 and unknown members through preserve.go:14. Reopen regression uses the existing loader without migration. No MCP tool/argument or hello change was introduced.

Only @caller/@lead fixtures defer: the active ParseTierRouting grammar does not support them yet. Raw supported relative targets are covered. No Phase 2 UI work is included in this Result.

### Phase 2: Shared TypeScript checkbox-tree dialog and both entry points

Depends on Phase 1's landed Result and tested wire contract. Implement the selective export/import dialog as a new TypeScript ESM entry under frontend/src/. Connect only minimal mount/loader hooks to existing settings scripts, Settings .shd-top buttons and the tier-routing toolbar shortcut.

Render categories with individual key/selector choices, expandable tree, parent mixed selection, clear active source/target scopes, an in-dialog `Export` / `Import` mode switch (`(44)`), export/download, import/upload, preview diff/warnings/skips and explicit Apply (re-submitting the in-memory bundle ZIP per `(41)`). The general path makes selection visible before export/apply (header buttons open directly in `Export` or `Import` mode); the sugar path opens in `Export` mode with `tier_routing` + `fixed_tiers` pre-checked, keeps that initial category filter when switching to `Import`, and otherwise uses the identical dialog. Keep unknown/excluded/skipped/global-only-on-project/project-bundle-violation items non-applicable (`(40)`, `(42)`) and surface dangling `provider` warnings (`(43)`). Empty valid selection cannot mutate. Changing selection or target invalidates the previous preview; stale-revision errors retain selection for renewed preview, never blind retry. After apply refresh both scope snapshots in general settings and routing views, including inherited and shadowed states. Do not silently overwrite an outstanding editor draft during refresh; make the conflict visible.

Use all 11 locales, existing tonal tokens, accessible keyboard tree/checkbox interactions, focus return and bounded dialog layout. Lazy loading and generatedAsset delivery follow frontend-typescript.md, including guarded asset delivery and a tracked Go test using a temporary dev root.

Verification boundary:

- TypeScript node:test tests for checkbox propagation/mixed state, sugar defaults and mode-switch filter retention (`(44)`), non-applicable disabled rows (unknown, global-only on project, project-bundle violation), dangling-provider warning display, preview invalidation, stale-conflict flow and callback refresh for both scopes.
- Run npm run verify and node build.mjs --check in frontend; build assets before browser/Go embed smoke verification. Generated outputs stay untracked.
- Browser exercise both header buttons and toolbar sugar (both Export and in-dialog Import switch) for global and project: selective download/upload round trip, preview/diff, deselected preservation, bare-stripping warning, excluded/unknown/non-applicable records, stale revision and successful refresh of both general/routing scopes. Exercise fixed tier/model alias records and raw relative routing targets (including `@caller`/`@lead` if `261127-feat-ws-tier-routing-caller-target` has landed; otherwise defer only those fixtures until it lands).
- Verify all locale keys (11 tables), keyboard/focus behavior, dark/light appearance, narrow header layout and guarded module loading. Capture the resulting dialog/header/toolbar for review against the ticket's Visual Studio tree contract. No separate owner-approved mockup exists.
- Count DOM mutations/layout reads for checkbox changes and confirm idle dialog schedules no recurring frames. Record browser/unit/Go checks and material limitations in the Result.

### Result (2b45e480c) - 2026-12-02

Landed the shared strict TypeScript ESM dialog/model in 2b45e480c with guarded lazy module delivery and minimal settings hooks in a5a2cd316. Both header actions open the requested mode; the routing toolbar opens the same dialog with tier_routing/fixed_tiers selected and retains that initial filter when switching to Import. The checkbox tree includes individual source-scope/selector records, mixed parent state, keyboard navigation, disabled skip rows, current/incoming values, warnings and explicit Apply. Imported content is rendered as text. No generated bundles are tracked.

Selection and target changes invalidate the preview revision. Stale responses retain the in-memory ZIP and checked IDs for an explicit new preview; Apply never blindly retries. The model captures the submitted intent, locks editing during the request and clears its revision before invoking the parent's both-scope refresh once. A failed refresh reports that settings were applied without resubmitting the mutation. Global and Project general/routing views refresh after success, including inheritance and shadowing. Outstanding graph edits and unfinished inspector inputs remain connected and retain their original revision with a visible conflict notice.

Integration corrections aa2d67638, ca554d5ba, dee037e7d and e85747a9c preserve unfinished inputs across transfer entry clicks, restore focus after toolbar remounts, and let native Escape close the transfer dialog even when Chromium moves focus to the document body after Apply. Literal translation IDs are discoverable by the existing inventory test; all 66 new labels are translated in all 11 locale tables. The fallback category ID uses category.misc to avoid the existing plural suffix convention; its displayed “Other” label is unchanged.

Verification (integrated run at 947fa5820, followed by the affected checks below on review correction 4ea13da85):

- WS_REQUIRE_FRONTEND_BUILD=1 go test -short -race ./internal/wsconfig ./internal/wsconfigservice ./internal/wsdashboard ./internal/wsi18n -count=1 -timeout 5m: PASS (21.797s / 2.587s / 131.295s / 58.276s).
- WS_REQUIRE_FRONTEND_BUILD=1 go test -short -race ./internal/mcp -run 'Transfer|Config|Settings|GeneratedAsset' -count=1 -timeout 5m: PASS (24.351s), exercising the production config catalog.
- GOOS=windows go vet ./...: PASS, no output; the final post-review rerun also passed (15.6s). This validates Windows compilation, not Windows runtime or antivirus latency.
- npm run verify in frontend: PASS, both TypeScript configurations and 177 node:test cases. node build.mjs --check and node build.mjs: PASS, seven bundles; generated output remains ignored.
- node --test internal/wsdashboard/testdata/tier-routing-ui.test.cjs internal/wsdashboard/testdata/settings-transfer-hooks.test.cjs: PASS, 46 cases covering mount/refresh and draft/inspector guards.
- WS_PLAYWRIGHT_MODULE=/private/tmp/ice-pw/node_modules/playwright go test -v ./internal/wsdashboard -run '^TestSettingsTransferUIBrowser$' -count=1 -timeout 6m: PASS after review corrections, ten browser scenarios (9.39s; package 11.111s). Coverage includes both header modes and toolbar sugar, selective real ZIP round trips, raw tiers/model aliases/relative targets, preserved unchecked values, current/incoming diff, policy skips and local-provider warnings, bare-only stripping, real stale scalar write/409/fresh preview/single apply, both scope refreshes, inherited/shadowed routing, dirty graph and unfinished inspector preservation, rejected replacement ZIP tree clearing, unsaved toggle/segmented-choice preservation, keyboard/Escape/focus, themes and narrow layout.
- The actual hashed module /s/settings-transfer-a48f00207f6549a64dbd21d6.mjs returned JavaScript with HTTP 200; Go asset tests cover unauthorized delivery and fresh/missing modules from a temporary dev root.
- Post-review reruns on unchanged 4ea13da85 inputs: WS_REQUIRE_FRONTEND_BUILD=1 go test -short -race ./internal/wsdashboard ./internal/wsi18n -count=1 -timeout 5m: PASS (155.244s / 62.914s); the production MCP Transfer|Config|Settings|GeneratedAsset race command above also passed again (32.343s). npm verify (177 cases), node integration tests (46), build/check, the ten-case Chromium acceptance run and Windows vet all passed after the corrections.
- Independent Phase 2 lite review: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c28b770d/review-paths/9c761504-01-findings.md. No Critical or Important findings. Both Minor UI-state findings were corrected in 4ea13da85: installing a replacement ZIP clears the previous tree before preview (including rejection), and synthetic input from toggle buttons/segmented choices is included in draft detection. Added two unit cases and three production browser scenarios. Lite policy requires no re-review.

Actual captures are tracked in ai-docs/tickets/assets/261201-feat-ws-selective-settings-export-import/: dialog-light.png (760x718), dialog-dark.png (760x718), dialog-narrow.png (362x820) and header-toolbar.png (1214x946). The implementer and browser leaf inspected them against the ticket's category/key checkbox-tree contract: mixed checkboxes, scope labels, bounded scrolling, tonal surfaces and visible actions match. No owner-approved mockup exists, so no separate reference comparison applies.

Browser measurement on darwin/arm64, Node 25.9.0 and Chromium 148.0.7778.96: one checkbox change caused two tree attribute mutations, zero added/removed tree nodes and retained all tree node identities. Across the dialog there were seven mutations, with two status-text nodes added/removed; zero explicit layout reads. The settled dialog scheduled zero target-frame requestAnimationFrame calls over 650ms after a 1200ms startup settle. Bundle processing remains transient memory with zero bundle temp files; Phase 1's existing Type 5 persistence counts still apply.

An additional broad WS_REQUIRE_FRONTEND_BUILD=1 go test -short ./... -timeout 10m run did not pass. Introduced translation-inventory findings were fixed in e85747a9c and the full affected wsi18n suite passed afterward. Per the lead's instruction, unrelated failures were left untouched after verifying no diff in internal/wsawake, internal/wsdoc, internal/mcp/live_snapshot_test.go or internal/mcp/ticket_index_test.go:

- internal/mcp TestIntakeStopsWithinRecheckOfARemovedKey: TempDir cleanup reported “directory not empty”. The package also exhausted its overall 600s timeout while TestInitOnUnpushedOriginRegistersNothing had been running for one second; this is not evidence that the individual test hung. The lead identified the broad MCP duration as a known baseline limitation.
- internal/wsawake TestCaffeinateReleaseAfterHelperLost: helper PID not written within five seconds.
- internal/wsdoc TestTicketsMoveUpwardToReadyWarnsOnUnresolvedSageReviewPosture (legacy-pending-ask, legacy-pending-auto, design-recommended, design-required, design-blocked, design-terminal-completeness-recommended, design-terminal-completeness-blocked, design-recommended-completeness-completed and absent-auto), TestTicketsMoveUpwardToReadyFromIdeaWarnsOnUnresolvedSageReviewPosture and TestTicketsMoveUpwardToReadyLegacyBlockedWarnsDistinctly: expected ws/tickets.sage_gate or sage_stamp while output used wsflow/*.

Only @caller/@lead fixtures defer because the active parser still rejects that syntax, as allowed by the ticket. Supported raw relative targets are covered. Windows runtime/antivirus measurements remain unavailable. The additive dashboard-only T0 boundary recorded in Phase 1 is unchanged.
