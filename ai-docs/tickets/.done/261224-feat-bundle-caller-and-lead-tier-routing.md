---
title: "번들 티어 라우팅 @caller · @lead 번들 우선 해소"
related:
  261127-feat-ws-tier-routing-caller-target: "extends/updates @caller dynamic target semantics when caller originated from a tier bundle"
  261224-feat-new-session-modal-rework-and-native-harness-tiers: "sibling tier-routing catalog ticket (todo) that declares this ticket as related; keep SupportTier launch provenance aligned with bundle identity"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 008bc2ff05446052
sage-review-design-reviewed: 008bc2ff05446052
completed: 2026-12-24
---

# Bundle-First Tier Routing Resolution for `@caller` and `@lead`

## Background

Currently the `@caller.<size|*>` / `@lead.<size|*>` resolver ignores which tier bundle launched the caller. The launching bundle slug is already persisted per agent (`Record.TierBundle` / display-only `Record.TierBundleTier`, `agents-plugin-tool/internal/wsagent/record.go#L294-L296`; stamped at spawn via `resolveTierWithBundle` / `bundleOrigin` in `internal/wsagent/agent_tools_tiers.go` and `agent_spawn.go`, at lead creation in `runner_create_flow.go`, and at Claude import in `claude_import.go`), but it never reaches resolution: `AgentCaller` (`internal/wsagent/agent_tools.go#L55`) carries `Harness` / `RootLeadHarness` and no bundle (nor model/provider/effort), the dashboard `Registration` (`internal/wsdashboard/registry.go`) has no bundle field of its own (it reads `tier_bundle` from the runner record via `agentRecordEnd`), and `TierGraph.resolveDynamic` (`internal/wsconfig/tier_routing_resolve.go#L116`) resolves strictly to `<callerHarness>.<size>` / `<leadHarness>.<size>` without setting or consulting `res.Bundle`. As a result, `@caller.<size|*>` and `@lead.<size|*>` always resolve against the caller's raw harness even when launched from a multi-slot or single-slot tier bundle. Owner requested bundle-first resolution.

This ticket extends and partially updates `261127-feat-ws-tier-routing-caller-target` (`completed: 2026-12-01`, `0.55.0` T3 boundary), which introduced the `@caller.<size|*>` / `@lead.<size|*>` grammar and harness-only terminal resolution (`<callerHarness>.<size>` / `<leadHarness>.<size>`). Inherited contracts from `261127-feat-ws-tier-routing-caller-target` that remain intact here include the `@` sigil grammar (`(131)=a`), explicit `lead_harness` precedence over `session_key` discovery (`(119)`), runtime-only empty-harness errors and implicit-only `CallerFallthrough` (`(121)`), project `bare` bypass for explicit `@caller`/`@lead` terminals (`(122)`), resolve-time refusal of direct `@` tokens and alias targets (`(123)`), and additive `RootLeadHarness` stamping (`(124)`).

## Decisions

- **`(7267)=a` — Bundle-first resolution for BOTH `@caller` and `@lead`:**
  - **Chosen:** When the immediate caller (`@caller`) or root lead (`@lead`) originated from a tier bundle `B`, resolve dynamically in strict precedence order:
    1. For a multi-slot bundle `B`, use `B.Slots[requested_size]` if defined.
    2. For a single-slot bundle `B`, stay on `B` itself (per `(7268)=a`).
    3. If the requested slot is empty or bundle `B` was deleted/renamed from live config, fall back cleanly to the existing harness-based target (`callerHarness.<size>` / `leadHarness.<size>`).
    If a session or agent was started manually (without a bundle) or its harness/model is later manually overridden, clear its bundle binding so `@caller`/`@lead` falls back to harness semantics. Explicitly updates prior `261127-feat-ws-tier-routing-caller-target` harness-only `@caller` (and `@lead`) behavior for bundle-originated callers. Scheduled post-`v0.56.2` as a standalone T0 ticket.
  - **Rejected:**
    - `(7267) b` (`@caller`-only while keeping `@lead` harness-only — asymmetric).
    - `(7267) c` (keep harness-only).

- **`(7268)=a` — Single-tier bundle stays on itself regardless of explicit size:**
  - **Chosen:** For a single-slot (legacy/single-tier) bundle, ANY `@caller.*`, `@caller.<size>`, `@lead.*`, or `@lead.<size>` request stays on that bundle's own terminal harness/provider/model/effort rather than falling back to the raw harness for mismatched sizes (preserving the user's intent to stay consistently on the chosen single-tier bundle; accepted cost/capability trade-off).
  - **Rejected:**
    - `(7268) b` (only `@caller.*` stays on self while explicit sizes fall back to caller harness).

- **`(7269)=ok` — Ticket placement, post-`v0.56.2` scheduling, and T0 compatibility posture:**
  - **Chosen:** Standalone `todo/` ticket `261224-feat-bundle-caller-and-lead-tier-routing`, T0 additive (no config grammar change; optional persisted bundle field), scheduled post-`v0.56.2` with no impact on the locked `v0.56.2` 4-fix cut (`(7200)=a` / `(7260)=a`); commit on `ticket/261224-bundle-caller-tier-routing` and send `linear_docs` RTM to Home Mac `origin/develop`.

- **`(7330)` (technical, auto-confirmed at promotion grounding) — Reuse the persisted `Record.TierBundle` slug as the caller's bundle identity:**
  - **Chosen:** Bundle-first resolution reads the existing `tier_bundle` slug (`record.go#L294`) that spawn, lead creation, and Claude import already stamp, and carries it on `AgentCaller`; any additional persisted field stays additive/`omitempty` and is governed by `(7333)`. `TierBundleTier` remains display-only and never feeds spawn authority (`Tier`).
  - **Rejected:** Minting a second per-agent bundle-slug field duplicating `tier_bundle` — the existing field is already stamped on every bundle-launched record and preserved by the `Record` unknown-member codec.

- **`(7331)` (technical, auto-confirmed at promotion grounding) — Scenario-sheet row lands with Phase 1:**
  - **Chosen:** Unknown-field preservation was verified at promotion (see Constraints); the required `ai-docs/manuals/release-compatibility.md` scenario-sheet row is written by the Phase 1 implementation, because promotion edits only ticket files.
  - **Rejected:** Editing `release-compatibility.md` during `ready/` promotion.

- **`(7332)` (technical, auto-confirmed from design review) — Every `@lead`/`@caller` entry point applies the same bundle-first rule:**
  - **Chosen:** Besides `TierGraph.resolveDynamic`, the direct `@lead.<size>` spawn branch `case directLead:` in `resolveTierClassified` (`internal/wsagent/agent_tools_tiers.go#L435-L439`), which today uses `r.RootLeadHarness(caller)` without the graph, applies the identical bundle-first precedence, so `agent.spawn`, `agent.spawn_playbook`, `agent.tiers`, `config.resolve_agent`, and `playbook.render` agree for the same caller and token.
  - **Rejected:** Changing only `resolveDynamic` — previews would report the bundle slot while a direct `@lead.<size>` spawn stays on the harness.

- **`(7333)` (technical, auto-confirmed from design review) — Root-lead bundle is read live from the root lead's own record:**
  - **Chosen:** `@lead` bundle identity is read from the root lead's current `TierBundle` through the existing ancestry walk (the `Runner.rootRecordHarness` pattern, `internal/wsagent/root_lead_harness.go#L26`), so clearing the root lead's binding (`(7267)`) immediately reaches every descendant. A stamped root-lead bundle copy on descendants is used only when the ancestry is detached (no live/parked root record), mirroring how `RootLeadHarness` serves external CLI roots.
  - **Rejected:** Resolving `@lead` from a descendant-stamped copy first — workers holding a stale copy would keep resolving through a bundle the root lead has cleared.

- **`(7334)` (technical, auto-confirmed from design review) — Explicit simulation context means harness-only:**
  - **Chosen:** In `config.resolve_agent` and `playbook.render`, a bundle is used only when it was discovered from the same source as its paired harness (session/connection discovery). An explicitly passed `harness` / `lead_harness` (which already wins over discovery per `(119)`, `internal/mcp/tier_lead_context.go`) resolves harness-only for that side. No new MCP argument is added (T0).
  - **Rejected:** Combining a session-discovered bundle with a different explicit harness — returns a bundle slot for a harness the caller did not ask about.

- **`(7335)` (technical, auto-confirmed from design review) — Resolution result shape and wildcard size:**
  - **Chosen:** A bundle-first hit sets `res.Bundle` (so `routedBundle` stamps the child's `TierBundle=B` and reports `resolved_from:"bundle"`); a harness fallback leaves it empty. Implicit `CallerSink` / `CallerFallthrough` stay harness-only as inherited from `(121)`. `@caller.*` / `@lead.*` reach the dynamic terminal with the incoming requested size (existing `*` pointer semantics), so a multi-slot lookup uses `B.Slots[<requested size>]`. Bundle slots are terminal `TierSlot`s, so bundle-first adds one hop and the visited-bundle guard is defensive.
  - **Rejected:** Leaving `res.Bundle` unset on a hit — bundle identity would stop propagating to children.

## Constraints

- **T0 compatibility:** No change to `tier_routing` pointer grammar (`@caller.<size|*>`, `@lead.<size|*>`). Persisted bundle identity field on `wsagent.Record` and dashboard session state must be additive/optional so existing sessions/records without a bundle field behave identically to harness-only and older `0.56.x` binaries safely ignore unknown fields. Verified at promotion: `Record` keeps unknown top-level members across read-modify-write (`internal/wsagent/record_codec.go` custom `UnmarshalJSON`/`MarshalJSON` over `Record.unknown`; tests in `record_test.go` and `record_import_validate_test.go`), `tier_bundle` / `tier_bundle_tier` are already `omitempty` record fields, and `wsdashboard.Registration` is a plain struct whose readers ignore unknown fields (`registry.go` comment above `Registration`). No existing `release-compatibility.md` scenario row covers bundle-first `@caller`/`@lead` (last row is 79); add one in Phase 1 per `(7331)`.
- **Live bundle config & deleted-bundle safety:** Look up bundle `B` by name against current resolved config so live edits to `B`'s tier map take effect without session restart, and missing/deleted bundles gracefully fall back to harness without erroring.
- **Cycle / re-entry safety:** Add an explicit visited-bundle guard on bundle-first resolution so future bundle pointer extensions or re-entry paths cannot loop. A global hop cap already exists (`wsconfig.TierRoutingMaxHops = 8`, `internal/wsconfig/tier_routing.go#L36`, enforced by `TierResolution.addHop`); bundle-first hops must stay under it. No visited set exists in runtime resolution today (the visiting/visited state machine in `tier_routing_compat.go` validates saved routing only).
- **Dashboard Settings Tier Graph UI parity:** Update the Settings -> Tier Routing preview/inspector (`internal/mcp/dashboard_tier_routing.go`, `internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-inspector-helpers.js`, `dashboard-settings-tiers-graph-layout.js`) so `@caller`/`@lead` labels and preview context reflect bundle-origin resolution and fallback edges instead of only the "Caller harness" label. That label is the `en` value of i18n key `js.settings.tier_routing.dynamic.caller` (used at `dashboard-settings-tiers-inspector-helpers.js#L201` and `dashboard-settings-tiers-graph-layout.js#L591`), not a JS literal; the backend `dashboardTierView` simulates one caller harness and has no bundle-origin field.
- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- 261127-feat-ws-tier-routing-caller-target (2026-12-01, Decisions): "Explicit `@caller` / `@lead` bypass project `bare` — `(122)` (announced, Sage design review)" — bearing: constrains
- 261127-feat-ws-tier-routing-caller-target (2026-12-01, Decisions): "`RootLeadHarness` stamped on every descendant — `(124)` (technical, Sage design review)" — bearing: supports
- 261127-feat-ws-tier-routing-caller-target (2026-12-01, Decisions): "`config.resolve_agent` lead-context precedence — `(119)` (technical, Sage completeness review)" — bearing: constrains
- f4eb5f859b (2026-12-14, commit): "Keep TierBundle a bare slug. A display-only tier_bundle_tier travels alongside it and leaves the spawn limit in Tier untouched. Optional fields let existing clients omit the hint." — bearing: constrains
- 3ce1bf78b2 (2026-12-02, commit): "Regression tests cover large/medium implement -> codex.* routing and model/effort across five active worker backends, agy lead parity, @caller/@lead/bundle/fallthrough bindings, descriptor fallback" — bearing: supports
- 82ac938284 (2026-12-01, commit): "T3 analysis recorded from code: 0.54.x parseTierTarget fails @caller on the slug check, ParseTierRouting fails the whole value, LoadTierGraph yields newTierGraphParseError with empty routing" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsconfig/tier_routing_resolve.go, internal/wsagent/agent_tools.go, agent_tools_tiers.go, harness_switch.go, root_lead_harness.go, record.go, internal/mcp/tier_routing_resolve.go, server_dispatch_config.go, tier_lead_context.go, dashboard_tier_routing.go, internal/wsdashboard/assets/dashboard-settings-tiers-*.js, internal/wsi18n/tables/*.json, ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | wsconfig TierGraph.Resolve/resolveDynamic, wsagent AgentCaller/AgentTiers/resolveTierWithBundle, mcp resolveAgentTier/playbook render binding, dashboard tier view and Settings JS |
| scope.new_public_symbol | yes | new exported bundle-identity field on wsagent.AgentCaller and bundle input to TierGraph.Resolve or a sibling resolver entry; exact names unspecified |
| scope.new_type_contract | yes | optional additive detached-ancestry root-lead bundle stamp per (7333) and bundle-origin fields on TierResolution/dashboardTierView; Record.TierBundle itself already exists at record.go#L294 |
| scope.test_surface | existing | wsconfig/tier_routing_dynamic_test.go, tier_routing_single_slot_test.go, mcp/tier_lead_context_test.go, tier_routing_test.go, dashboard_tier_routing_test.go, wsagent/tier_bundle_test.go, root_lead_harness_test.go |
| complexity.reuse_points | confirmed | Record.TierBundle stamp sites, bundleOrigin/routedBundle in agent_tools_tiers.go, TierBundle.slot in tier_routing.go#L79-L85, Runner.rootRecordHarness ancestry walk, TierRoutingMaxHops/addHop, existing clears in harnessTarget.applyTier and runner_events_state.go |
| complexity.side_effect_risk | moderate | changes model/provider/effort chosen for every bundle-originated @caller/@lead request across spawn, spawn_playbook, playbook.render, agent.tiers, config.resolve_agent, including the graph-bypassing directLead spawn branch |
| risk.correctness | moderate | precedence slot then single-slot self then harness fallback, deleted-bundle fallback, live lookup, nested @lead propagation, and existing CallerSink/CallerFallthrough semantics must compose |
| risk.fit | moderate | TierBundleTier documented display-only at record.go#L295; resolveDynamic currently harness-only; Registration has no bundle field and dashboardTierView simulates one caller harness |
| risk.test | moderate | many resolution entry points and dashboard browser preview need coverage; no bundle-origin @caller/@lead test exists |
| risk.security_or_contract | moderate | persisted Record shape and cross-version T0 posture need a new release-compatibility row per (7331); resolution choice affects cost/capability of spawned workers |

## Phases

### Phase 1: Bundle-First `@caller` and `@lead` Resolution, Persistence, and Tier Graph UI

- Persist and propagate caller and root-lead bundle identity (reusing `Record.TierBundle` per `(7330)`, root-lead read live per `(7333)`, explicit simulation context per `(7334)`) across dashboard sessions (`agentRecordEnd`), `AgentCaller` (`internal/wsagent/agent_tools.go`), `wsagent.Record`, `config.resolve_agent` (`handleConfigResolveAgent` -> `Server.resolveAgentTier` in `internal/mcp/tier_routing_resolve.go#L21`, which today receives only harness strings plus `session_key`), `playbook.render` (`withRecommendedRenderBindingFor` + `tierLeadHarnessForKey` in `internal/mcp/server_dispatch_tickets_playbook.go` / `tier_lead_context.go`), `agent.tiers` (`Runner.AgentTiers` in `agent_tools_tiers.go`, calling `graph.Resolve(token, caller.Harness, r.RootLeadHarness(caller))`), and `agent.spawn_playbook` (`AgentSpawnPlaybook` -> `resolveTierWithBundle`), plus the direct `@lead.<size>` branch `case directLead:` in `resolveTierClassified` (`agent_tools_tiers.go#L435-L439`) per `(7332)`. Root-lead lookup follows the existing `Runner.RootLeadHarness` precedent (`internal/wsagent/root_lead_harness.go`).
- Implement bundle-first `@caller`/`@lead` resolution following `(7267)=a` and `(7268)=a`:
  - multi-slot bundle `B` -> `B.Slots[requested_size]` when defined (`*` carries the incoming requested size per `(7335)`; a hit sets `res.Bundle`, a fallback does not);
  - single-tier bundle `B` -> stay on `B`'s own terminal harness/provider/model/effort for both wildcard (`*`) and explicit `<size>` requests;
  - empty slot or deleted/renamed bundle -> clean fallback to existing harness-based target (`callerHarness.<size>` / `leadHarness.<size>`);
  - live config lookup by bundle name (no session restart required);
  - clear bundle binding on manual start (without a bundle) or subsequent manual harness/model override — already done on the dashboard switch path (`conv.applySwitchSettings` -> `harnessTarget.applyTier`, `internal/wsagent/harness_switch.go#L506`, `board_sidecar_route.go#L36-L42`) and on model/effort changes (`runner_events_state.go#L72-L80`); keep the rollback restore (`harness_switch.go#L543`) and add regression tests, extending clearing only to any remaining manual path found;
  - explicit visited-bundle cycle guard, bounded by the existing `TierRoutingMaxHops` cap.
- Update the Settings -> Tier Routing preview/inspector UI (`dashboard_tier_routing.go`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-graph-layout.js`) so `@caller`/`@lead` labels and preview context reflect bundle-origin resolution and fallback edges rather than only the `js.settings.tier_routing.dynamic.caller` ("Caller harness") label; also touches `dashboard-settings-tiers-inspector-helpers.js`. How the preview obtains a simulated caller bundle (bundle selector vs per-bundle edge annotation on `dashboardTierView`) is an implementation choice within this surface. (If `js.settings.tier_routing.*` strings change, update all 11 locale tables under `internal/wsi18n/tables/` and run package asset checks per `ai-docs/manuals/config-settings-ui.md`.)
- Add unit and integration tests covering:
  - multi-slot bundle hit;
  - multi-slot empty-slot fallback to harness;
  - single-tier explicit and wildcard stay-on-self;
  - deleted/renamed bundle fallback to harness;
  - manual override clearing the bundle binding;
  - `@lead` bundle propagation from nested workers, including a root-lead clear reaching descendants (`(7333)`);
  - direct `@lead.<size>` spawn agreeing with `config.resolve_agent` / `agent.tiers` preview (`(7332)`);
  - explicit `harness` / `lead_harness` resolving harness-only (`(7334)`);
  - backward compatibility with legacy records/sessions lacking bundle identity.
  (Existing suites to extend: `internal/wsconfig/tier_routing_dynamic_test.go`, `tier_routing_single_slot_test.go`, `internal/mcp/tier_lead_context_test.go`, `tier_routing_test.go` (`TestConfigResolveAgentMultiBundleCallerSink`), `dashboard_tier_routing_test.go`, `internal/wsagent/tier_bundle_test.go`, `root_lead_harness_test.go`; no bundle-origin `@caller`/`@lead` test exists today.)
- Add the `ai-docs/manuals/release-compatibility.md` scenario-sheet row for bundle-first `@caller`/`@lead` and any new persisted field per `(7331)`.

*Done when:* every listed test passes in the affected packages (from `agents-plugin-tool/`: `go test ./internal/wsconfig ./internal/wsagent ./internal/mcp`, heavy runs via `ws/exec.locked`), the dashboard tier-routing browser suites (`TestTierRoutingUIBrowser` in `internal/wsdashboard/tier_routing_browser_test.go` driving `testdata/tier-routing.browser.cjs` and siblings, `//go:build browser` lane per `ai-docs/manuals/testing.md`) and, when Settings JS or locale strings change, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` from the repository root pass, and the scenario-sheet row is written. Dashboard session exposure may read the bundle from the runner record via `agentRecordEnd` or add an optional `Registration` field (implementation choice under the T0 constraint).

*Promotion gates:* `## Route Facts` populated and unknown-field preservation verified at `ready/` promotion (2026-12-24); the scenario-sheet row lands with this phase per `(7331)`.

### Result (297d9e6db9) - 2026-12-24

Landed on `impl/develop/clock-saga-acre`, range `c9a1200325..297d9e6db9` (base `develop` T0):

- `f9a9d3b6f2`, `28b845b915` wsconfig: `TierContext` spine (`CallerHarness`/`CallerBundle`/`LeadHarness`/`LeadBundle`); `ResolveIn` / `ResolveNodeIn` / `ResolveDecisionIn`; bundle-first `resolveDynamic` with stay-on-self for single-tier bundles, an empty-slot or deleted-bundle fallback to the harness (`BundleFallback` in traces), and a visited-bundle guard. Pre-existing `Resolve*` entry points delegate with a harness-only context.
- `dc9a2c7389`, `297d9e6db9` wsagent: `AgentCaller.TierBundle` / `RootLeadTierBundle`; optional `Record.RootLeadTierBundle` (`omitempty`, T0 additive); `Runner.RootLeadTierBundle` reads the root lead's live record first (`(7333)`); `LaunchTierBundle` pairs a bundle only with its own launch harness; direct `@lead.<size>` spawn goes through the same resolver as the preview (`(7332)`); a same-backend `SwitchMiniBackend` model/effort override clears the bundle binding. The supervisor stages, pooled compaction summaries and Claude import summaries resolve bundle-first through `TierContext` (`supervisorTierContext`, `summaryTargetResolver`).
- `0bf7cae80a`, `161e99bb38` mcp: session `tierContext` discovery is used by `config.resolve_agent`, `playbook.render`, `config.tune`/`config.list` traces, `agent.tier_routing`, `buildTuningCatalogIn` and `decisionBinding`. An explicit `harness` drops the caller bundle and an explicit `lead_harness` drops the lead bundle; an explicit empty `lead_harness` means the caller harness without a bundle (`(7334)`). The exported `TierBundleSlug`, `TierGraph.ResolveDynamicIn` and `TierGraph.ContextBundleKeeps` back the dashboard preview.
- `67b6c892c0` shipped descriptions updated for `config.resolve_agent` / `agent.tier_routing`; tools golden and return-shape baselines regenerated (description text only).
- `a4091db638` dashboard Settings → Tier Routing: `bundles[].dynamic` preview, `caller_bundle` / `lead_bundle` route params, a bundle-first inspector section and `.tr-dyn-*` styles, with strings in all 11 wsi18n locales.
- `bb93d21693` `ai-docs/manuals/release-compatibility.md` **Row 80** (bundle-first `@caller`/`@lead`, `Record.RootLeadTierBundle`), plus a `config-settings-ui.md` note.

Verification on `297d9e6db9` (from `agents-plugin-tool/`, `ws/exec.locked`):

- `go build ./...` ok.
- `go vet` on wsconfig/wsagent/mcp/wsi18n ok.
- `go test` passed for wsconfig (33.9s), wsi18n, wstestutil (wait ratchet) and frontendcontract.
- Full `./internal/wsagent` ok (416.8s). The first run under parallel load failed `TestWerkCronSteeringRespectsPlanConsent/plan_consent_off`; it then passed 10/10 in isolation (`-count=10`) and on the full rerun, and the branch touches no cron or steering files.
- Full `./internal/mcp -timeout 40m` ok (1561.6s).
- Browser lane `-tags browser ./internal/wsdashboard -run TestTierRouting` PASS (`TestTierRoutingUIBrowser` 55.8s) with the durable Playwright env.
- `generate-package-assets.py --check` ok.
- Full `./internal/wsdashboard` ok on `bb93d21693`; the repair changed no wsdashboard Go or JS code.

Review: full, 4 lenses at large, read-only.

- Round 1 on `c9a1200325..bb93d21693`: performance and correctness clean; test 1 Important (no test for the mini-backend clear) and fit 1 Important (supervisor and compaction resolution still harness-only). Both were fixed in `161e99bb38` / `297d9e6db9`.
- Round 2 on `c9a1200325..297d9e6db9`: correctness, fit and test all clean, with Minor items only; clean receipts were recorded. No `escalation:` signal.
- Remaining Minor items (non-blocking):
  - A keyless `config.resolve_agent` pairs the connection's caller bundle with the lead side (pre-existing `(119)` lead=caller).
  - The pooled compaction summary cache is not invalidated when a same-backend switch clears the bundle (`pooled_compaction.go:57,75`).
  - The compaction pairing rule is written inline instead of through `pairedTierBundle` (`pooled_compaction.go:878-881`).
  - There are no executable tests for the `RootLeadTierBundle` stamp sites or for bundle-aware tiny/whiteboard/decisionBinding entry points.
