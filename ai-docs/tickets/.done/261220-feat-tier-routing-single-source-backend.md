---
title: "티어 라우팅 단일 소스 역할 백엔드·원자적 하네스 티어 저장 API·i18n"
related:
  261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker: context - shared role metadata and after-bundle compatibility guards; independent landing
  261218-feat-workflow-mode-page0-tutorial-hub-settings-and-tier-ui: context - shared settings catalog and future role-metadata consumer; independent landing
  261210-chore-hide-deprecated-implementer-playbook-from-discovery: context - preserve stored hidden-role references through shared discovery
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6f16aded16416f6b
sage-review-completeness-reviewed: 6f16aded16416f6b
completed: 2026-12-20
---

# Tier Routing Single-Source Roles Backend, Atomic Harness Tier Save API, and i18n

## Background

Source paths beginning with `internal/`, `assets/`, or `testdata/` are relative to `agents-plugin-tool/`, `agents-plugin-tool/internal/wsdashboard/`, or `agents-plugin-tool/internal/wsdashboard/`, respectively. The five role playbooks are under `agents-plugin-wsflow/rsrc/<role>/<role>.md`.

Lightweight decision/classification calls currently bypass the tier-routing graph via standalone raw-JSON/token config keys (`agent.tiny` in `dashboard-settings-catalog.json:45`, `agent.tier_routing_dynamic_classifier` in `dashboard-settings-catalog.json:42`), while five dedicated single-tier roles already inside the graph (`compaction-summary`, `worker-supervisor-triage`, `worker-supervisor-alert`, `whiteboard-executor`, `whiteboard-explore`) are still projected to the UI as generic 4-tier (`S/M/L/XL`) override nodes. In addition, built-in harness tier editing currently writes only one `(harness, tier)` leaf per request (`wsconfigservice.WriteTier` / `/api/config/set`), so saving all four slots (`small`/`medium`/`large`/`xlarge`) of a built-in harness cannot be performed atomically.

This ticket lands the pure backend, config/API, compatibility, and i18n foundation so runtime decision routing (`decision` role), `single_slot` role projection, atomic 4-slot harness tier persistence, and the 20 new `en`/`ko` (+ locale parity) i18n keys ship cleanly in parallel with ongoing Tier Routing FE prototyping (which edits `assets/dashboard-settings-tiers*.js/.css` in a separate worktree).

## Decisions

- **Unified `decision` single-source role (`(6112)=a`):** Consolidate all three former `agent.tiny` call sites — user-message pre-router (`internal/wsagent/router_classifier.go:38-59`), alarm watcher (`internal/wsagent/alarms.go:154-167`), and dynamic tier classifier (`internal/mcp/dynamic_tier_router.go:80-84,141-185`) — onto one shared single-source role node named `decision` inside `agent.tier_routing`. When `decision` is unset/unconfigured, preserve the existing harness-specific lightweight defaults (`claude → haiku`, `codex → gpt-5.6-luna`, `agy → gemini-4-hydrogen`, all at effort `low`, otherwise falling back to `small`; `internal/wsconfig/tiny.go:73-97`, `internal/wsagent/tiny.go:14-55`).
  - *Rejected:* Three separate single-source nodes (`user-message-router`, `alarm-watcher`, `dynamic-classifier`) under a common parent (higher graph complexity when all three already shared one model).
- **Core 6 single-source roles + dynamic-classifier absorption (`(6113)=a`):** Mark exactly six core roles as `single_slot: true` in derived runtime/playbook metadata:
  1. `decision` (shared lightweight classifier/watcher; nominal slot `small` / harness lightweight default when unset)
  2. `compaction-summary` (fixed `small`)
  3. `worker-supervisor-triage` (fixed `small`)
  4. `worker-supervisor-alert` (fixed `medium`)
  5. `whiteboard-executor` (fixed `@lead.medium`)
  6. `whiteboard-explore` (fixed `small`)
  Absorb `agent.tier_routing_dynamic_classifier` into `decision` and keep companion settings (`dashboard.companion_body_tier`, `dashboard.companion_work_tier`) separate in their existing section.
  - *Rejected:* Pulling companion body/work tier settings into tier routing (coupled to separate companion section); keeping `agent.tier_routing_dynamic_classifier` active as a parallel override key.
- **Deprecate `agent.tiny` and `agent.tier_routing_dynamic_classifier` without runtime reads (`(6114)=b`):** Both keys shipped in official releases (`agent.tiny` in `v0.55.12` @ `3eaa55f757`; `agent.tier_routing_dynamic_classifier` since `v0.54.0`). Keep both declared in `internal/mcp/config_registry.go` with deprecated descriptions and existing discovery controls per (6187) (hidden from active settings controls, NOT deleted from registry), and **stop reading `agent.tiny` and `agent.tier_routing_dynamic_classifier` at runtime** (no runtime fallback to `agent.tiny` when `decision` is unset; users re-specify via `decision` in tier routing).
  - *Rejected:* Deleting the registry declarations (breaks old callers → T3); continuing runtime fallback to `agent.tiny` when `decision` is unset.
- **Keep legacy `tiers` (`agents.tier`) table coexisting (`(6118)=b`):** The new atomic 4-slot harness save API coexists with existing single-leaf `agents.tier` reads/writes (`config.tune`, `/api/config/set`, `/api/config/reset`) and the existing `tiers` settings section for light users.
  - *Rejected:* Removing the legacy `tiers` settings section or breaking single-leaf `agents.tier` endpoints.
- **Pure backend + API + i18n boundary (`(6179)=a`):** Strictly exclude Tier Routing FE graph/inspector/modal asset files (`assets/dashboard-settings-tiers*.js/.css`, `assets/dashboard-settings-tier-matrix.js`, `testdata/tier-routing-*.test.cjs`) from this ticket so its implementation avoids the active 4-pin FE prototype asset paths. Other backend/catalog tickets can still require ordinary merge coordination. FE integration follows in a separate ticket once the 4-pin UI settles.
- **Compatibility tier: T0 transparent (required; implementation must verify the scenarios below):**
  - **On-disk `config.json` (`agent.tier_routing`):** `internal/wsconfig/tier_routing.go:133` uses `DisallowUnknownFields` and `internal/wsconfig/scope.go:171-176` warns that adding new fields inside `agent.tier_routing` makes older binaries reject the whole graph. Therefore `decision` is stored solely inside the existing `agent.tier_routing.nodes["decision"]["*"]` map (`internal/wsconfig/tier_routing.go:296-375`), which the current writer preserves through scalar/structured member merging (`agents-plugin-tool/internal/wsconfig/config.go#L949-L984`); new-role collision and inbound-reference handling follows (6182), with both directions verified before completion. `single_slot` metadata is **never** written to `config.json`; it is derived purely from Go/playbook metadata (`internal/wsrsrc/tier_roles.go:11-57`, `internal/mcp/tier_routing.go:14-40`).
  - **On-disk `config.json` (`agents.tier`):** `Config.Agents.ModelAliases[tier][harness]` keeps the exact existing `AgentTier{provider, backend, model, effort}` shape (`internal/wsconfig/config.go:41-69,107-112`) with zero new nested fields.
  - **Deprecated config keys:** Retaining `agent.tiny` and `agent.tier_routing_dynamic_classifier` in `config_registry.go` with legacy parse/read/write support and discovery hiding preserves T0 compatibility for `v0.54+` / `v0.55.12` callers (existing registry declarations: `agents-plugin-tool/internal/mcp/config_registry.go#L785-L815`; compatibility requires retaining direct legacy reads/writes and parsing, while the confirmed runtime behavior change is intentional).
  - **HTTP API:** `/api/config/set` uses strict JSON decoding (`internal/wsdashboard/config_routes.go:421-425`), so do **not** add new request fields to `/api/config/set`. Expose a dedicated additive endpoint for atomic 4-slot harness tier saves, and add additive fields (`single_slot`, nominal/resolved concrete target hint) to `/api/config/tier-routing` responses (old clients ignore unknown JSON fields).
  - **MCP tools & adapter manifests:** No new MCP tool or breaking argument change; `agents.` and `agent.` are built-in reserved prefixes (`internal/mcp/config_manifest.go:43-52`) and must **not** be added to `config-manifest.json` or `dashboard-config-manifest.json`.

- **(6182) New-role compatibility uses the existing after-bundle path (auto-confirmed technical, populator gap):** Register `decision` in `tierRolesAfterBundles`, preserve preexisting same-name bundles and user-node caller fallthrough, and extend the existing executor-only missing-target/stranded-reference guard to metadata covering `decision` while preserving executor behavior. Limit this missing-target guard to executor and decision; keep current acceptance of references to other after-bundle roles such as `ops-runner` and `prose-writer` (for example, use per-role guard metadata instead of guarding every after-bundle role). Accept old user-node values; reject only newly authored inbound references that an older reader cannot resolve without a stored node. Preserve unchanged dangling Project pointers. Use the same metadata-driven extension planned in related ticket `261218-feat-playbook-modes-metadata-shared-playbooks-and-edit-worker` (5566), (5569), without depending on its landing. Test executor and decision parity, bundle-name collisions, partial stored nodes, and Global/Project inbound references. Source: `internal/wsconfig/tier_routing_compat.go:24-60,139-148,181-228`, `internal/wsconfig/tier_routing.go:1080-1094`.
  - *Rejected:* Schema-only compatibility and another role-specific branch; they miss legacy collision semantics and duplicate the same compatibility rule. Shared metadata over duplicate special cases keeps independent landing possible.
- **(6183) Exact atomic API contract (auto-confirmed technical, populator gap):** `POST /api/config/harness-tiers` accepts existing `configSelection` fields (`scope`, `target`, `context`), `harness`, and a `slots` object containing exactly `small`, `medium`, `large`, and `xlarge`, each once. Each slot is `{action:"set", backend?, model?, effort?, provider?}` or exactly `{action:"reset"}`. Reject unknown/missing/duplicate slots, duplicate object members, unknown actions/fields, non-string values, reset payload fields, malformed/trailing JSON, and oversized bodies before writing. Use the existing 1 MiB strict decoder/EOF pattern, POST method guard, `TrustedWrite` local-and-own authorization, `resolveConfig` target/context validation, existing authentication wrapper and error envelope; permit only Global/Project writes. On success return `{scope,target,context,harness,slots:{<size>:{stored:<AgentTier|null>,resolved:<AgentTier>}}}` for all four sizes, with stored from the selected layer and resolved from that layer plus its inherited defaults. Return 400 invalid request, 403 forbidden, existing context/target errors, 409 unsupported scope, and 500 load/save errors; failure publishes no partial update. Validate and derive the complete mutation inside one existing file-lock callback and perform one temp+rename commit, retaining unrelated members. Source patterns: `internal/wsdashboard/config_routes.go:53-62,103-125,421-465`, `internal/wsconfig/tier_routing_badges_write.go:46-100`.
  - *Rejected:* Four single-leaf requests (cannot be atomic), extending strict `/api/config/set` (breaks old decoders), and an incomplete four-slot request (ambiguous modal save). New endpoint names and response fields are technical integration choices within the confirmed additive API scope.
- **(6184) Harness identity and provider handling (auto-confirmed technical, populator gap):** Accept exactly current built-ins `claude`, `codex`, `agy`, `werk`, and `pi-rpc`, including disabled/unavailable built-ins for configuration editing; reject extensions, retired `pi`, `default`, and empty identity. Normalize accepted identities using existing casing/whitespace conventions. Lock each slot's backend to that harness using `resolveSlotBackend`/`slotBackendMatches`; Werk uses its existing own-harness representation and retains per-slot provider selection. For Werk `set`, absent `provider` preserves the existing selected-layer provider (falling through to its inherited/default provider when that layer has no value), including model changes; present `provider` follows existing `ValidateTierProvider` semantics, including the existing empty/default representation. `reset` removes that selected-layer leaf and reveals inherited/default provider. Never copy provider between slots. Other fields use existing leaf-writer set normalization, effort omission, and validation; derive preserved fields from the locked pre-mutation snapshot. Sources: `internal/wsagent/registration.go:224-255`, `internal/wsconfig/tier_slot_backend.go:3-22,56-87`, `internal/wsconfig/config.go:384-459,587-601`.
  - *Rejected:* Reusing the legacy writer's broader aliases as the new built-in inventory, or blindly copying its provider omission behavior, which drops a provider on some model changes and violates the confirmed preservation requirement.
- **(6185) Explicit decision-route errors preserve refusal semantics (auto-confirmed announced, populator gap):** Use harness defaults only when `decision` has no explicit `*` override. An explicit invalid/dangling target, disabled/unsupported/unavailable harness, missing binding, or provider gap returns the corresponding resolution/acquisition error; never retry another harness or read deprecated config. Preserve existing caller behavior on acquisition failure: dynamic routing keeps its originally requested tier, and pre-router/alarm callers retain their current failure paths. Citation: `internal/wsagent/tiny.go:11-50` explicitly forbids another-harness retry; `internal/mcp/dynamic_tier_router.go:80-87,141-185` already retains the requested tier on acquisition failure. A new silent default after an explicit refusal would contradict that precedent.
- **(6186) Additive single-slot DTO reuses route evidence (auto-confirmed technical, populator gap):** Add always-emitted `single_slot:bool`; for the six single-slot nodes also add `nominal_tier:string` (`small`, `medium`, or `@lead.medium` per (6113)) and `single_route` using the existing `dashboardTierRoute` shape. Retain existing `size`, `routes`, pointers/overrides and error fields for older clients; `single_route` is the authoritative single-slot runtime resolution at the nominal tier and includes the same binding/error/availability evidence. Resolve using the existing view's caller `harness` and root `lead_harness` context, and use the shared decision resolver for the special unset lightweight default, without acquiring a model or probing availability in the view. Multi-slot nodes emit `single_slot:false` and omit single-slot-only metadata. Source: `internal/mcp/dashboard_tier_routing.go:77-130,184,394-405,543-567`.
  - *Rejected:* A second parallel concrete-model schema or client-side resolution; the existing route DTO already covers model/provider/effort, refusal and trace evidence.

- **(6181) Preserve legacy non-`*` selectors (Owner confirmed option a):** Retain pre-existing non-`*` size selectors through ordinary saves, ignore them at runtime for all six single-slot roles, and author only `*` for new single-slot overrides. Treat `decision` as unset when it has no explicit `*` even if legacy size selectors remain. Keep runtime and projection consistent; verify retention on unrelated saves and ignored legacy overrides at invocation.
  - *Rejected:* Option (b), normalizing/deleting non-`*` selectors on save, because it destroys rollback-readable user settings.

- **(6187) Deprecation uses existing registry discovery controls (auto-confirmed technical, design reviewer autonomous correction):** `configKeyEntry` has no `surface` field (`internal/mcp/config_registry.go:48-103`); use deprecated descriptions plus `HideFromDiscovery`, remove the two explicit active tuning-catalog entries, and apply `surface:"deprecated"` only to the retained dashboard catalog rows. Preserve all legacy direct parsing/read/write behavior and existing catalog row metadata. This implements (6114) without inventing a registry schema field.
  - *Rejected:* A nonexistent registry `surface` member or deleting the keys/catalog rows; existing discovery controls preserve legacy access and UI catalog parity.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Required Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/config-settings-ui.md` (`config_registry.go`, `config_tuning_catalog.go`, `config_routes.go`, `dashboard-settings-catalog.json`)
- **Strict FE isolation boundary (`(6179)=a`):** Do **NOT** modify `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers*.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers*.css`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tier-matrix.js`, or `agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-*.test.cjs`. Updating `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json` (only the `agent.tiny` / `agent.tier_routing_dynamic_classifier` rows to maintain config-catalog parity) and existing settings-catalog tests (`frontend-settings*.test.js`, `testdata/pre-router-settings.browser.cjs`) IS permitted.
- **Unified test wait criteria:** Any new or modified Go/JS test must follow `ai-docs/manuals/testing.md` (no raw `time.Sleep`/timeouts; use `wstestutil` helpers).
- **Transfer portability:** Keep `agent.tiny` and `agent.tier_routing_dynamic_classifier` handling consistent with `internal/wsconfigservice/transfer_portability.go:35-43` and `internal/mcp/config_transfer_audit_test.go:55-63`.
- **Locale parity:** Keep all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) passing `go -C agents-plugin-tool test ./internal/wsi18n/...`.

## Prior Decisions

- baefa54493 (2026-12-16, commit): "The executor uses @lead.medium from playbook frontmatter so a clean graph needs no configuration write. Preserve preexisting bundles, aliases and user node fallthrough under the same name." — bearing: constrains
- f35540b49c (2026-12-06, commit): "Keep the existing design group and eight-group graph. Register prose-writer in tierRolesAfterBundles after a read-only audit of every reader;" — bearing: constrains
- 0fc7966761 (2026-12-17, commit): "Keep tiny outside the four general spawn tiers. Explicit dynamic classifier tokens retain static routing," — bearing: superseded for classifier configuration by Owner decisions (6112), (6113), and (6114); lightweight defaults remain outside the four general spawn tiers
- 54e53d70dc (2026-06-12, commit): "Tier flows declaratively: frontmatter tier: is the single source;" — bearing: constrains
- 1a047dce4a (2026-12-14, commit): "Ticket 261214-feat-custom-bundle-per-tier-badge-precedence introduces sibling Global key agent.tier_routing_tier_badges under surface "tier_routing" alongside agent.tier_routing_badges." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 spans agents-plugin-tool/internal/wsconfig/, internal/wsconfigservice/, internal/wsagent/, internal/mcp/, internal/wsdashboard/, internal/wsi18n/tables/ and role metadata |
| scope.surface | cross-module | Dedicated HTTP writer endpoint, dashboardTierNode projection, config registry and decision runtime callers |
| scope.new_public_symbol | yes | Phase 1 adds a dedicated public HTTP route; exported Go helper names remain unspecified |
| scope.new_type_contract | yes | Phase 1 specifies atomic harness slots request and additive single_slot node DTO metadata |
| scope.test_surface | existing | Existing tiny_test.go, config_transfer_audit_test.go and frontend-settings*.test.js; new test filenames are not required by the plan |
| complexity.reuse_points | confirmed | wsconfigservice.WriteTier in internal/wsconfigservice/tier.go; updateConfigFile in internal/wsconfig/config.go#L949-L984; TierRoles in internal/wsrsrc/tier_roles.go |
| complexity.side_effect_risk | high | Global/project persisted tier edits and decision selection affect three runtime paths |
| risk.correctness | high | Shared routing precedence, atomic set/reset, and legacy name collisions interact |
| risk.fit | moderate | New single-slot semantics must fit existing four-size graph and preserve the binding FE asset isolation |
| risk.test | high | Seven Go packages, settings catalog tests, old-reader compatibility and 11 locale tables require coverage |
| risk.security_or_contract | high | New persistent-config writer and routing changes cross HTTP authorization and harness/provider admission boundaries |

## Phases

### Phase 1: Single-source role backend, `decision` unification, atomic harness tier save API, and i18n

1. **Declare `decision` role & `single_slot` metadata (T0, derived, not persisted):**
   - Register the built-in `decision` role in the tier-routing role catalog (`internal/mcp/tier_routing.go`, `internal/wsconfig/tier_routing.go`, `internal/wsrsrc/tier_roles.go` as appropriate; also mark the 5 playbook-backed roles `compaction-summary`, `worker-supervisor-triage`, `worker-supervisor-alert`, `whiteboard-executor`, `whiteboard-explore` with `single_slot: true` via playbook frontmatter or Go role table so all 6 core roles consistently project `single_slot: true`).
   - Expose `single_slot: bool` (and nominal default tier / resolved concrete model summary when unconfigured or pointing at a multi-tier bundle) on node DTOs returned by `/api/config/tier-routing` (`internal/mcp/dashboard_tier_routing.go:16-130`).
   - Apply exact DTO contract (6186) and stored-name/inbound compatibility contract (6182).
   - Preserve `agent.tier_routing` on-disk schema unchanged: user overrides for `decision` write to `agent.tier_routing.nodes["decision"]["*"]` (retain pre-existing non-`*` selectors on save, ignore them at runtime, and author only `*` for new overrides, per (6181)).
2. **Migrate all 3 lightweight decision call sites & stop runtime reads of deprecated keys (`(6112)=a`, `(6113)=a`, `(6114)=b`):**
   - Route `internal/wsagent/router_classifier.go:38-59` (pre-router), `internal/wsagent/alarms.go:154-167` (alarm watcher), and `internal/mcp/dynamic_tier_router.go:80-84,141-185` (dynamic tier classifier) through a shared `decision` resolution helper (replacing `agent.tiny` and `agent.tier_routing_dynamic_classifier` runtime lookups).
   - Resolution precedence for `decision`:
     1. Explicit `agent.tier_routing.nodes["decision"]` route (via `nodes["decision"]["*"]`, resolved against the tier graph using nominal tier `small` when targeting a multi-tier harness/bundle, or directly to the concrete model when targeting a single-model bundle or explicit slot).
     2. When `decision` is unset/unconfigured: existing harness-specific lightweight defaults (`claude → haiku`, `codex → gpt-5.6-luna`, `agy → gemini-4-hydrogen`, all at effort `low`), else `small` fallback (`internal/wsconfig/tiny.go:73-97`, `internal/wsagent/tiny.go:14-55`).
   - Apply (6185) for explicit-route refusal and unchanged caller failure behavior. Replace the routing/lookup portions of `wsagent.tinyAcquire`, `mcp.resolveDynamicClassifier`, and their runtime `ResolveTiny` / dynamic-classifier-key lookups with the shared decision helper; retire those obsolete runtime selection paths instead of keeping parallel selectors. Keep registry/config parsing/writing compatibility code needed by old callers. Avoid invoking dynamic classification recursively while resolving `decision`.
   - Do **not** read `agent.tiny` or `agent.tier_routing_dynamic_classifier` at runtime.
3. **Deprecate `agent.tiny` and `agent.tier_routing_dynamic_classifier` in registry & catalog (T0):**
   - Keep `agent.tiny` (`internal/mcp/config_registry.go:808-815`) and `agent.tier_routing_dynamic_classifier` (`internal/mcp/config_registry.go:785-805`) declared, retain legacy types/selectors/parsers/validators/direct read-write behavior, mark their descriptions deprecated, and use `HideFromDiscovery` to exclude them from `config.list` / lead-tune. Preserve the classifier's existing reservation flags where still applicable; do not introduce a registry `surface` field.
   - Remove their explicit active tuning-catalog declarations (`internal/mcp/config_tuning_catalog.go:318-347`) and retain both dashboard catalog rows with `surface: "deprecated"` (`assets/dashboard-settings-catalog.json:42,45`), preserving key/section/control/selectors/i18n inspectability and catalog parity while hiding active controls/search. Update affected catalog/settings tests (`frontend-settings*.test.js`, `pre-router-settings.browser.cjs`, `config_transfer_audit_test.go`, `tiny_test.go`) and verify legacy direct read/write calls still succeed, per (6187).
4. **Atomic 4-slot built-in harness tier save adapter & additive HTTP endpoint (`(6118)=b`):**
   - Add a transaction-level writer in `internal/wsconfig` + `internal/wsconfigservice` that accepts `{ scope: "global"|"project", harness: string, slots: { small|medium|large|xlarge -> { action: "set"|"reset", backend?, model?, effort?, provider? } } }`:
     - Validates the harness identity (must be a known built-in harness; lock `backend` to the harness except `werk` which preserves per-slot `provider`) and validates **every** requested slot before mutating state.
     - Executes all four slot updates (`set` and/or `reset`) inside a **single** `updateConfigFile` lock + atomic temp+rename write (`internal/wsconfig/config.go:949-984,1009-1087`) so partial failures never leave half-written slots on disk.
   - Implement exact endpoint/response/authorization/cardinality contract (6183) and built-in/provider contract (6184) in `internal/wsdashboard/daemon_http.go` and `internal/wsdashboard/config_routes.go`; keep `/api/config/set`, `/api/config/reset`, and `config.tune` intact.
5. **Embed the 20 Tier Routing single-source & harness-modal i18n keys (all 11 locales):**
   - Add the exact 20 keys under `js.settings.tier_routing.*` to `agents-plugin-tool/internal/wsi18n/tables/en.json` and `ko.json` (plus localized/parity entries across the other 9 locale tables):
     - `en.json`:
       - `js.settings.tier_routing.single_source.tag`: `"Single source"`
       - `js.settings.tier_routing.single_source.preview`: `"Preview"`
       - `js.settings.tier_routing.single_source.section`: `"Single-source roles"`
       - `js.settings.tier_routing.single_source.note`: `"Single-source role — one target only, no per-size exceptions."`
       - `js.settings.tier_routing.single_source.preview_note`: `"Preview node — not included in saved settings. Default resolved target: {0}"`
       - `js.settings.tier_routing.single_source.resolved`: `"Resolved concrete model"`
       - `js.settings.tier_routing.harness.edit`: `"Edit"`
       - `js.settings.tier_routing.harness.edit_hint`: `"Edit built-in harness tiers"`
       - `js.settings.tier_routing.harness.builtin_badge`: `"Built-in Harness"`
       - `js.settings.tier_routing.harness.builtin_tag`: `"Built-in"`
       - `js.settings.tier_routing.harness.matrix_title`: `"Built-in Harnesses"`
       - `js.settings.tier_routing.harness.matrix_hint`: `"Click a row to edit"`
       - `js.settings.tier_routing.harness.mode_badge`: `"Harness mode"`
       - `js.settings.tier_routing.harness.locked`: `"Built-in harness — identity locked"`
       - `js.settings.tier_routing.harness.reset_slot`: `"Reset to default"`
       - `js.settings.tier_routing.harness.reset_slot_hint`: `"Reset this slot to its built-in default"`
       - `js.settings.tier_routing.harness.scope_hint`: `"4 fixed slots (S/M/L/XL) · harness locked · scope: {0}"`
       - `js.settings.tier_routing.harness.foot`: `"agents.tier · {0} · {1} slots"`
       - `js.settings.tier_routing.harness.saved`: `"Built-in harness tiers saved ({0})"`
       - `js.settings.tier_routing.harness.werk_hint`: `"Werk: provider selector applies per slot; an openrouter/local route may need the account remedy from the tiers section."`
     - `ko.json`:
       - `js.settings.tier_routing.single_source.tag`: `"단일 소스"`
       - `js.settings.tier_routing.single_source.preview`: `"미리보기"`
       - `js.settings.tier_routing.single_source.section`: `"단일 소스 역할"`
       - `js.settings.tier_routing.single_source.note`: `"단일 소스 역할 — 크기별 예외 없이 하나의 대상만 적용됩니다."`
       - `js.settings.tier_routing.single_source.preview_note`: `"미리보기 노드 — 실제 설정 저장에는 포함되지 않습니다. 기본 해석 대상: {0}"`
       - `js.settings.tier_routing.single_source.resolved`: `"해석된 구체 모델"`
       - `js.settings.tier_routing.harness.edit`: `"편집"`
       - `js.settings.tier_routing.harness.edit_hint`: `"빌트인 하네스 티어 편집"`
       - `js.settings.tier_routing.harness.builtin_badge`: `"빌트인 하네스"`
       - `js.settings.tier_routing.harness.builtin_tag`: `"빌트인"`
       - `js.settings.tier_routing.harness.matrix_title`: `"빌트인 하네스"`
       - `js.settings.tier_routing.harness.matrix_hint`: `"행 클릭으로 편집"`
       - `js.settings.tier_routing.harness.mode_badge`: `"하네스 모드"`
       - `js.settings.tier_routing.harness.locked`: `"빌트인 하네스 — 신원 잠금"`
       - `js.settings.tier_routing.harness.reset_slot`: `"기본값 초기화"`
       - `js.settings.tier_routing.harness.reset_slot_hint`: `"이 슬롯을 빌트인 기본값으로 초기화"`
       - `js.settings.tier_routing.harness.scope_hint`: `"고정 4슬롯 (S/M/L/XL) · 신원 잠금 · 범위: {0}"`
       - `js.settings.tier_routing.harness.foot`: `"agents.tier · {0} · {1} 슬롯"`
       - `js.settings.tier_routing.harness.saved`: `"빌트인 하네스 티어 저장 완료 ({0})"`
       - `js.settings.tier_routing.harness.werk_hint`: `"Werk: 제공자 선택은 슬롯별로 적용됩니다. openrouter/local 경로는 tiers 섹션의 계정 복구 안내를 따르세요."`
6. **Verification:**
   - Unit & integration tests covering contracts (6181)-(6187), including duplicate/missing slot rejection, authorization and target/context/scope failures, refusal preservation, collision/reference compatibility in both directions (including unchanged acceptance of ops-runner/prose-writer references without stored nodes), provider omission during model changes, and DTO/runtime parity:
   - Additional coverage:
     - `decision` resolution across pre-router, alarm watcher, and dynamic tier classifier (explicit `decision` route, unset harness-specific lightweight defaults, and proof that legacy `agent.tiny` and `agent.tier_routing_dynamic_classifier` values in `config.json` are NOT read at runtime).
     - `/api/config/tier-routing` projection: all 6 core roles report `single_slot: true`, non-single-slot roles report `single_slot: false`, and `single_slot` is never serialized into `config.json`.
     - Atomic 4-slot harness save API: all-or-nothing rollback when one slot is invalid, mixed set+reset across 4 slots in one file write, `werk` provider preservation, strict decode rejection of unknown fields, and coexistence with `/api/config/set` & `/api/config/reset`.
     - T0 compatibility: `config.json` with `nodes.decision["*"]` parses cleanly under existing `tier_routing` rules and preserves unrelated config members; deprecated `agent.tiny` / `agent.tier_routing_dynamic_classifier` remain registered and directly usable by legacy config callers, hidden from active discovery/tuning, and retained in dashboard catalog rows with `surface: "deprecated"` while absent from active controls/search.
   - From `agents-plugin-tool/`, run targeted & package Go suites (`./internal/wsconfig/...`, `./internal/wsconfigservice/...`, `./internal/wsagent/...`, `./internal/mcp/...`, `./internal/wsdashboard/...`, `./internal/wsi18n/...`, `./internal/wsrsrc/...`) and existing Node settings-catalog tests (`frontend-settings*.test.js`), confirming zero modifications to `assets/dashboard-settings-tiers*.js/.css`.

### Result (e264644c3e) - 2026-12-20

The three lightweight callers now resolve the shared `decision` role. The six packaged roles use only the wildcard override and expose nominal and resolved routing evidence. Saves reject new per-size overrides and retain unchanged legacy selectors. Existing bundles and user nodes keep their precedence. The two deprecated settings still support direct reads and writes, while discovery and runtime selection omit them.

`POST /api/config/harness-tiers` validates all four slots against one locked snapshot and publishes one file replacement. Each response pairs the selected leaf with its effective value. Werk provider omission preserves the slot's provider. The legacy single-leaf API remains available.

- **T0 compatibility** — `internal/wsconfig/tier_routing.go` reads the existing nodes map, and `tier_routing_single_slot.go` derives runtime behavior without adding fields to disk. `config.go` keeps the original `AgentTier` shape. The guarded reference tests cover both directions of compatibility, including collisions and unchanged Project pointers.
- **Settings** — Added 20 strings to each of 11 locales. A finite inventory covers their dynamic delivery until the separate UI references land. Verified exact English and Korean copy, placeholder parity, and the Settings and lazy routing scripts. Updated three stale settings tests to follow current bundle order and messenger labels. The protected routing frontend and test fixtures have no changes.
- **Verification** — All seven requested Go package suites covered. The combined wsagent runs encountered a residual-mail failure, then a whiteboard acknowledgement failure and a timeout in an ephemeral gate test. All three tests passed five times in isolation. Every remaining wsagent test passed in a separate run with parallelism set to four. Targeted race tests passed in six packages, and vet passed in all seven. Unified wait and Windows guards, generated package asset check, frontend build and verify (six optional skips), 172 Node settings tests, and the pre-router Chromium test passed. The two initial wsagent package attempts each emitted 33 compaction fixture warnings. No new build warnings.
- **Review** — Full independent correctness, fit, test, and performance reviews cleared `bd8d95789b..e264644c3e`. Fit noted one optional cleanup to share the canonical tier-size inventory. No Critical or Important findings remained.
