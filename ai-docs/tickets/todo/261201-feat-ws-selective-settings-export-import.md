---
title: "설정 선택 내보내기/들여오기 (ZIP + 티어 라우팅 Sugar)"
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
- **Allowed categories.** `tier_routing`: `agent.tier_routing`, `agent.tier_routing_expose`, `agent.tier_routing_guidance`, `agent.tier_routing_dynamic`, `agent.tier_routing_dynamic_classifier`, global-only `agent.tier_aliases`. Preserve 0.55 `@caller`/`@lead` targets losslessly. `fixed_tiers`: `agents.tier`, `agents.model_aliases`. `workflow`, `agents`, `compaction`, `prompts`: portable workflow/review-watermark/language/supervisor/web-search/compaction/merge-size and `prompt.*` settings. `adapters`, `companion`: portable Claude/AGY preferences, dashboard audit/voice model/language, companion level/mode/pack/soul/tier settings. Category membership alone never bypasses the exclusions.
- **Hard exclusions.** Never export, and reject or strip on import: API keys, credential slots and endpoint definitions (including `agent.werk_endpoints`, `dashboard.voice_openrouter_shared_key`); machine-local paths/host bindings (`agent.git_search_roots`, `worktree_pool`, `dashboard.port`, `dashboard.lan_enabled`, `dashboard.onboarding_completed`, `dashboard.companion_sources`, `dashboard.companion_soul_dir`); arbitrary executable profiles (`agent.profile.*`, `worktree.profile.*`). Absolute machine paths inside an otherwise portable record are not made portable by its category.
- **Bundle contract.** `ws-settings-bundle/v1` is a ZIP containing `manifest.json`, raw per-scope records, and skip/warning diagnostics. Preserve stored string encodings, structured JSON, tier selectors and raw model-alias records; no effective-value flattening or rewriting relative routing targets. Manifest identifies the format/version and scope record membership. Pin the concrete JSON schema and member names with round-trip fixtures in Phase 1; do not extend existing config.json or MCP schemas.
- **Security and I/O.** Stream ZIP downloads from memory with **zero bundle temp files**. Validate uploads in memory: at most **32 files**, at most **2 MiB total actual uncompressed bytes** (enforce during decompression, not just ZIP headers); reject zip-slip/absolute paths, duplicate entries, encrypted entries, invalid or unsupported manifests and malformed records. Revalidate the selected subset on apply. Reuse wsconfig locked atomic persistence and a `revision` conflict guard covering the complete target state, checked under the write lock. Reject per-key write loops because they permit partial apply. Existing config atomic-replacement temp files remain the persistence mechanism; the zero-temp requirement concerns bundle processing.
- **Frontend.** New independent dialog/tree logic is strict TypeScript ESM in `agents-plugin-tool/frontend/src/`, compiled into `internal/wsdashboard/assets/generated/`; existing JS receives minimal mount hooks. Reject a new classic-script implementation or broad migration of existing JS. All user-visible strings have all 11 locale translations.
- **Compatibility: T0 transparent, owner-settled.** Add dashboard HTTP endpoints/UI only; existing config.json shape, values, MCP tools/arguments, and hello contract remain unchanged. Existing clients continue to work and older daemons ignore the new UI capability by serving their own older page. The ZIP is an external interchange artifact, not a replacement persistence format. No new-version-only settings are synthesized by import.

## Constraints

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
- `agents-plugin-tool/internal/wsconfig/config.go:39` defines raw `Overrides` strings and `StructuredOverrides` JSON; `:50` defines typed agent tiers/model aliases; `:860` starts `updateConfigFile`, whose locked mutation preserves unknown members through `preserveConfigMembers`. `preserve.go` retains unknown top-level/agent members during writes.
- `wsconfig/structured.go` (under the same internal directory): `SetStructuredIf` checks preconditions within the config lock and preserves Global-before-Project lock ordering. This is a single-key helper, not an atomic multi-key import API. Reuse/extend the transaction boundary for one validated batch.
- `agents-plugin-tool/internal/wsdashboard/config_routes.go:464` requires a revision for tier-routing mutations, then installs `TierRoutingAt` under the locked writer. Import needs a guard for the entire selected target snapshot; using only a routing hash would miss concurrent scalar edits. Preserve global-bundle/project-reference validation already in these routes.
- `wsconfig/snapshot.go`, `global.go`, `resolver.go`, `tier_routing.go`, `tier_routing_scope.go`, `override_compat.go` supply raw scope access, validation and compatibility behavior; search `TierRoutingRevision`, `ValidateTierRoutingScope`, `@caller`, `@lead`.
- Settings header: `dashboard.tmpl` search `shd-top`; tier toolbar: `dashboard-settings-tiers.js` search `toolBar`/scope state. Existing split graph modules remain intact.
- T0 evidence at baseline: old and new writers keep the same Config fields via `config.go:39-52`, `updateConfigFile` and `preserve.go:14`; no bundle reader is added to normal config load. Existing MCP readers/writers retain their contract in `config_registry.go`. Implementation verification must cite final source lines proving no new schema/field or mandatory connection surface was introduced; reopening requires no recovery migration.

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

Raw non-catalog record: `agents.model_aliases` belongs to `fixed_tiers`; preserve its stored map rather than synthesizing it from resolved tiers. Registry-only and unknown records remain fail-closed until the explicit portability audit classifies them. Credential slots/API-key fields are hard-excluded regardless of their location.


## Phases

### Phase 1: Server-enforced selective ZIP export, preview, and atomic apply

Deliver the allowlist/denylist registry and additive dashboard HTTP export/preview/apply handlers. Keep route naming internal to this implementation and document the exact request/response schema in endpoint tests. Reuse dashboard access guards and resolved target identity; bundle input cannot select arbitrary filesystem paths or confer authority.

Export takes a checked scope/key/selector subset and emits the v1 ZIP from raw stored records. Preview validates the upload and produces the selectable tree, source/target diff, skip/warning diagnostics and target revision without mutating config. Apply accepts the checked subset and preview revision, reruns security/type/scope/reference validation and commits all eligible checked changes once. Strip hard-excluded input with diagnostics or reject it, but never persist it; unknown keys are skips. Invalid selected portable values and stale revisions abort the entire batch. A source absent value does not silently reset the target; unchecked/absent keys remain unchanged. Source-scope records stay distinct in preview; selecting conflicting source values for one target key must not silently choose a winner.

Cover raw agent tiers/model aliases alongside scalar and structured overrides, exact harness/tier selectors, global-only restrictions, existing alias reconciliation, @caller/@lead, multi-tier bundle references and project-only bare stripping on project-to-global transfer. Atomic batch validation must not weaken current graph cross-scope lock ordering or reference protections. No UI work is required in this phase.

Verification boundary:

- Go unit/HTTP tests for raw round trips in global/project scope, inherited values absent from export, selected-only apply, unknown-key skips, excluded-value non-disclosure and forged client selections. Assert every catalog/registry entry is classified, including raw model aliases, generated prompt registrations and manifest keys; future additions fail the audit test until classified.
- Security fixtures for traversal with both separator forms, absolute/drive paths, duplicate names, encrypted ZIPs, excess file counts, deceptive decompressed lengths/ZIP bombs, malformed manifest/JSON, unsupported format versions and nested sensitive values. All rejection cases leave config bytes unchanged.
- Concurrent/stale target writes, validation failure late in a multi-key batch, file-write failure and no-op import prove no partial persistence or unrelated-key loss. Include general-scalar races as well as tier-routing races. Confirm bare-only stripping warning and @caller/@lead preservation.
- Compatibility fixtures show unchanged schema, existing MCP config operations and old-format config reads/writes; confirm reopening through the same Config reader requires no migration. Record final source citations for the T0 verdict.
- Run focused tests in internal/wsconfig, internal/wsconfigservice and internal/wsdashboard from agents-plugin-tool, including race-enabled mutation tests where supported. Record exact commands/results and export/preview/apply file-operation counts; distinguish bundle I/O from existing Type 5 config persistence.

### Phase 2: Shared TypeScript checkbox-tree dialog and both entry points

Depends on Phase 1's landed Result and tested wire contract. Implement the selective export/import dialog as a new TypeScript ESM entry under frontend/src/. Connect only minimal mount/loader hooks to existing settings scripts, Settings .shd-top buttons and the tier-routing toolbar shortcut.

Render categories with individual key/selector choices, expandable tree, parent mixed selection, clear active source/target scopes, export/download, import/upload, preview diff/warnings/skips and explicit Apply. The general path makes selection visible before export/apply; the sugar path pre-checks tier_routing + fixed_tiers and otherwise uses the identical dialog. Keep unknown/excluded/skipped items non-applicable. Empty valid selection cannot mutate. Changing selection or target invalidates the previous preview; stale-revision errors retain selection for renewed preview, never blind retry. After apply refresh both scope snapshots in general settings and routing views, including inherited and shadowed states. Do not silently overwrite an outstanding editor draft during refresh; make the conflict visible.

Use all 11 locales, existing tonal tokens, accessible keyboard tree/checkbox interactions, focus return and bounded dialog layout. Lazy loading and generatedAsset delivery follow frontend-typescript.md, including guarded asset delivery and a tracked Go test using a temporary dev root.

Verification boundary:

- TypeScript node:test tests for checkbox propagation/mixed state, sugar defaults, unknown-key disabled rows, preview invalidation, stale-conflict flow and callback refresh for both scopes.
- Run npm run verify and node build.mjs --check in frontend; build assets before browser/Go embed smoke verification. Generated outputs stay untracked.
- Browser exercise both header buttons and toolbar sugar for global and project: selective download/upload round trip, preview/diff, deselected preservation, bare-stripping warning, excluded/unknown records, stale revision and successful refresh of both general/routing scopes. Exercise @caller/@lead and fixed tier/model alias records.
- Verify all locale keys (11 tables), keyboard/focus behavior, dark/light appearance, narrow header layout and guarded module loading. Capture the resulting dialog/header/toolbar for review against the ticket's Visual Studio tree contract. No separate owner-approved mockup exists.
- Count DOM mutations/layout reads for checkbox changes and confirm idle dialog schedules no recurring frames. Record browser/unit/Go checks and material limitations in the Result.
