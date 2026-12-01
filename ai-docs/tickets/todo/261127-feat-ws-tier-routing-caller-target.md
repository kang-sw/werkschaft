---
title: "티어 라우팅: 호출자·루트 리드 하네스 직접 매핑 (caller.* / lead.*)"
---

# Tier Routing: Direct Caller- & Root-Lead-Harness Target Mapping (`caller.*` / `lead.*`)

## Goal

Reserve `caller` and `lead` as first-class target keywords in `agent.tier_routing` (`caller.*`, `caller.<size>`, `lead.*`, `lead.<size>`), propagate zero-I/O root-lead harness context across hosted and external-CLI multi-hop session trees (`claude -> codex -> claude`, `agy -> codex -> agy`), and expose unified caller/root-lead target editing, preview simulation, graph projection, and 11-locale i18n coverage in the Dashboard Settings UI under a single `0.55.0` (`track/0.55`) T3 release boundary.

## Background

Today `agent.tier_routing` (`agents-plugin-tool/internal/wsconfig/tier_routing.go:85-95`) allows pointers to `<node>:<size|*>`, `<harness>.<size|*>`, or a `<bundle>` name. Two dynamic self-relative routing patterns are missing from both the config schema and the Dashboard Settings UI:

1. **Immediate-caller targeting (`caller.*` / `caller.<size>`):** Routing a tier node (e.g., `role`, `group`, `user`, or project `bare` entry) dynamically to whichever harness the immediate caller runs on — either preserving the requested size (`caller.*`) or pinning a canonical size (`caller.<size>`).
2. **Root-lead targeting (`lead.*` / `lead.<size>`):** Routing a delegated task back to the session tree's root lead harness (e.g., `claude -> codex -> claude` or `agy -> codex -> agy` when a depth-1 worker on another harness delegates follow-up exploration, verification, or review back to the root lead's harness).

In `agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:268-282`, an unconfigured default pointer (`selector == "*"`) synthesizes an implicit `Kind: "caller"` edge toward the active `harness`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js:37-108` (`pointerRow`) treats `role` vs non-role primary pointers inconsistently via `none:`/`inherit:` without offering explicit `Caller harness` (`caller.*` / `caller.<size>`) or `Root lead harness` (`lead.*` / `lead.<size>`) target selectors in default pointers, `+ exception` rows, or `bare` rows.

## Decisions

*(Settled on whiteboard; scheduled together for `0.55.0` on `track/0.55`)*

- **Official `caller.*` / `caller.<size>` syntax — settled `(1708)=a` (unified into T3 `0.55.0` per `(115)=a`):**
  - **Chosen:** Reserve `caller` as a first-class target keyword in `agent.tier_routing`, supporting both `caller.*` (keep requested size on the immediate caller's harness) and `caller.<size>` (`small`, `medium`, `large`, `xlarge`) across default (`*`) pointers, `+ exception` (`:<size>`) rows, and project `bare` pointers.
  - **Rejected:** Inferring caller routing solely from an omitted `*` entry (cannot express `caller.<size>` overrides or `+ exception` rows, and cannot override a built-in role/node default back to the caller explicitly).

- **Unified `lead.*` / `lead.<size>` integration — settled `(115)=a` (2026-12-01, T3 `0.55.0` / `track/0.55`):**
  - **Chosen:** Combine `lead.*` / `lead.<size>` (resolve to the session tree's root lead harness — e.g. `claude -> codex -> claude` or `agy -> codex -> agy`) with `caller.*` / `caller.<size>` in this single `0.55.0` (`track/0.55`) T3 ticket so both share one minor-bump boundary, parser, graph resolver, and Settings UI pass. When the caller IS the root lead (depth 0) or no distinct root lead is supplied, `lead` falls back cleanly to `callerHarness`; when neither is known, resolution errors clearly rather than guessing a harness.
  - **Rejected:**
    - Landing `caller.*` and `lead.*` across separate minor bumps (doubles T3 lockout churn and splits parser/UI work across the same surface).
    - Hardcoding static `<harness>.<size>` routes per project/user (breaks portability when the same workflow config is used from different lead harnesses).
  - **Verified admission baseline:** Commit `16c8d8b60` (owner `(1915)=b`, 2026-12-01) already removed `crossHarnessRefusal` from `AgyBackend.registration()` (`agents-plugin-tool/internal/wsagent/agy.go:84-88`, `agents-plugin-tool/internal/wsagent/agy_same_harness_test.go:38-47,71-100`), and commit `b1c39939f` already removed `SupervisorIneligible`; therefore `agy -> codex -> agy` is already admitted by existing registration checks with zero admission-gate changes required (`ManualCompanionOnly: true` at `agents-plugin-tool/internal/wsagent/agy.go:85` remains unchanged).

- **Compatibility Tier — T3 (`0.55.0` minor bump / `track/0.55`; DO NOT land in `0.54.x` patch):**
  - Older `0.54.x` binaries persist/share `~/.ws/config.json` and project `.ws/config.json` with `0.55.0`, and validate `agent.tier_routing` through `ParseTierRouting` + `NewTierGraph` (`validate()` / `validateBare()`):
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:152,198`: `ParseTierRouting` parses node pointers (`Nodes`) and bare pointers (`Bare`) via `parseTierTarget`.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:234-239`: `parseTierTarget` parses any `<slug>.<size|*>` — including `caller.*`/`caller.<size>` and `lead.*`/`lead.<size>` — as `tierTargetHarness` with `name: "caller"` or `"lead"`.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:383-392`: `TierGraph.knownHarness` / `validateStoredHarness` rejects `"caller"` and `"lead"` because neither is a registered backend harness, returning `unknown harness "caller"` or `unknown harness "lead"`.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:436-439,469-472`: `TierGraph.validate()` and `TierGraph.validateBare()` call `validateStoredHarness`, recording `g.invalid` / `g.bareErr`.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:509-511,680-682`: `TierGraph.resolveBare()` fails any re-pointed bare size with `g.bareErr`, and `TierGraph.Resolve()` fails with `g.Err()` — invalidating the **entire** routing graph on `0.54.x` binaries whenever either `caller.*` or `lead.*` is saved.
  - Because `0.54.x` binaries cannot read a graph storing `caller.*`/`caller.<size>` or `lead.*`/`lead.<size>` without failing routed resolution, this change requires a **T3** minor boundary and must be isolated on `track/0.55` for `0.55.0` per `AGENTS.md` Branch Policy and `ai-docs/manuals/release-compatibility.md`.

- **Dashboard Settings UI integration — settled `(1709)=ok` (extended for `lead.*` per `(115)=a`):**
  - **Chosen:** Expose both `Caller harness` (`caller.*` / `caller.<size>`) and `Root lead harness` (`lead.*` / `lead.<size>`) options in `dashboard-settings-tiers-inspector.js` (`pointerRow`) for **both** `Default pointer` (enabled for all node types including `role`) and `+ exception` rows, paired with the size selector (`*` or fixed `small`/`medium`/`large`/`xlarge`), and support simulating a distinct Root Lead harness in the preview toolbar (`dashboard-settings-tiers.js`, `dashboard_tier_routing.go`, `wsdashboard/config_routes.go`) so `lead.*` traces and edges are inspectable independently of `caller.*`.

- **Backlog scheduling — superseded `(1714)=a` -> `(115)=a`:**
  - Initially scheduled for `0.54.0`; re-targeted to `0.55.0` (`track/0.55`) alongside `lead.*` integration per owner `(115)=a`.

## Constraints

- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - T3 minor-bump boundary (`0.55.0` on `track/0.55` only; strictly forbidden in `0.54.x` patches). Additive persisted fields (`Record.RootLeadHarness`) remain T0 additive top-level JSON members (`omitempty`) preserved by writers/replays; config schemas using `caller.*`/`lead.*` stay gated to `0.55.0`.
- **Performance & file-touch budget (`ai-docs/manuals/performance.md`):**
  - Zero filesystem I/O during live root-lead harness lookup: `wsagent.Runner` discovers the root lead via an $O(\text{depth})$ in-memory walk over `rec.Parent` (`Runner.recordOf`) across active (`r.convs`) and closed/parked (`r.closed` populated by `loadParked`) records plus stamped `Record.RootLeadHarness` / in-memory session index lookup — never reading session JSON files from disk per tier resolution or spawn.
- **Dashboard settings catalog & i18n (`ai-docs/manuals/config-settings-ui.md`):**
  - Update `js.settings.tier_routing.*` strings across **all 11 locale files** in `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`), run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and pass `go -C agents-plugin-tool test ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest'`.
- **Visual design (`ai-docs/manuals/dashboard-style.md`):**
  - Keep caller / root-lead terminal cards, preview toolbar controls, edge styling, and exception selector rows consistent with Werkschaft's borderless Material tonal surface tokens and existing tier-routing graph styling.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - Keep shipped `tier_routing` guidance, error messages, and UI strings downstream-generic with zero devenv-only references.

## Phases

### Phase 1: `wsconfig`, `wsagent`, & `mcp` Parser, Root-Lead Context, Resolver, and Graph Projection

1. **Keyword reservation, target parsing, & graph resolution (`agents-plugin-tool/internal/wsconfig/tier_routing.go`):**
   - Reserve `"caller"` and `"lead"` in `TierGraph.reserved(name)` (`tier_routing.go:371-381`) so user nodes and bundles cannot take either keyword.
   - Recognize `"caller"` and `"lead"` as first-class target keywords in `parseTierTarget` (`tier_routing.go:227-244`), `TierGraph.validate()` (`tier_routing.go:426-445`), and `TierGraph.validateBare()` (`tier_routing.go:462-482`) across `*` default pointers, `:<size>` exception pointers, and project `bare` pointers.
   - Extend graph resolution (`Resolve` / `walk` / `resolveBare` at `tier_routing.go:500-529,652-793`) to carry both caller harness and root-lead harness context:
     - `caller.*` resolves to `<callerHarness>.<requestedSize>`; `caller.<size>` resolves to `<callerHarness>.<size>`.
     - `lead.*` resolves to `<leadHarness>.<requestedSize>`; `lead.<size>` resolves to `<leadHarness>.<size>`, falling back cleanly to `callerHarness` when the caller IS the root lead (depth 0) or no distinct root lead is supplied, and returning a clear error when the target harness is empty/unknown.
     - Preserve hop-limit accounting (`TierRoutingMaxHops`), cycle detection, and explicit `TierHop.Via` / trace attribution so callers and UI can distinguish explicit `caller`/`lead` targets from implicit fallthrough.

2. **Zero-I/O $O(\text{depth})$ root-lead discovery & external CLI lead propagation (`agents-plugin-tool/internal/wsagent/`, `cmd/ws-mcp/dashboard.go`):**
   - **Additive `RootLeadHarness` stamp (`wsagent/record.go`, `wsagent/spawn.go:74-126`, `wsagent/agent_spawn.go:117-135`):** Propagate external CLI leads' (stdio `ws-mcp` without a hosted `wsagent.Record`) root harness to multi-hop children by stamping an additive top-level `RootLeadHarness` field (`root_lead_harness`, `omitempty`) on depth-1 `Record` creation from `AgentCaller` (`LeadCaller.Harness`) and/or an in-memory parent-harness index lookup (`d.Index().Session(replyID)` already wired at `cmd/ws-mcp/dashboard.go:233-240`).
   - **In-memory ancestor walk (`wsagent/children.go:183-214`, `wsagent/runner_park.go:89-135`, `wsagent/agent_tools.go:55-111`):** Walk `rec.Parent` upward purely in memory via `Runner.recordOf(id)` (which covers active `r.convs` plus closed and `r.parked` records loaded by `Runner.loadParked(rec)` at `wsagent/runner_startup.go:249`). Verify parked idle intermediate workers never break the ancestor walk across daemon restarts:
     - At a hosted root lead (`Parent == nil` / `rec.Lead`), read `rec.Backend`.
     - At a `ParentLead` boundary (external CLI lead), read `rec.RootLeadHarness` / caller harness / in-memory session index callback.

3. **Thread root-lead harness context across every tier-resolution entry point:**
   - `wsagent/agent_tools.go`: `AgentCaller` / `LeadCaller` / `holderCaller` (`:55-104`), `Runner.agentRouting` (`:536-591`), `Runner.resolveTier` (`:609-681`), and `Runner.routeBare` (`:688-702`).
   - `wsagent/companion_tier.go`: `routeBare` / graph resolution (`:182,201`).
   - `wsagent/supervisor.go` (`supervisorTarget` at `:438-473`) and `wsagent/support.go` (`namedTiers` at `:650-686`).
   - `mcp/tier_routing.go`: `Server.renderTierBindingCompat` (`:95`), `Server.routedBinding` (`:168`), `Server.withRecommendedRenderBindingFor` (`:206`), and `Server.resolveAgentTier` (`:242`).
   - `mcp/server_dispatch_config.go` (`handleConfigResolveAgent` at `:318-348`) & `mcp/server_schemas_workspace.go` (`config.resolve_agent` at `:156-167`): honor `session_key` (if provided to locate root-lead context) or an additive optional `lead_harness` argument (defaulting to the resolved caller harness when omitted).
   - `mcp/dynamic_tier_router.go` (`resolveDynamicClassifier` at `:119`, `validateDynamicTierChoice` at `:162`) and `mcp/config_tier_routing.go` (`:180,210`).
   - `mcp/dashboard_tier_routing.go`: emit explicit `caller` and `lead` edge descriptors and routes (`dashboardTierEdge` / `dashboardTierView`), accept an optional simulation `leadHarness` (defaulting to view `harness` when omitted/same), and compute `lead.*` traces accurately.

4. **Verification (Phase 1):**
   - Remote `w5090` tests in `wsconfig/tier_routing_test.go`, `wsagent/agent_tier_routing_test.go`, `wsagent/supervisor_routing_test.go`, `mcp/tier_routing_test.go`, `mcp/dynamic_tier_router_test.go`, `mcp/server_stdio_config_test.go`, and `mcp/dashboard_tier_routing_test.go` covering:
     - `caller.*`, `caller.<size>`, `lead.*`, `lead.<size>`, `+ exception` overrides, and project `bare` pointers,
     - reserved-keyword collisions for `"caller"` and `"lead"`,
     - multi-hop root-lead resolution (`claude -> codex -> claude`, `agy -> codex -> agy` verifying zero `ManualCompanionOnly` / cross-harness admission regressions, external CLI lead via `RootLeadHarness` / index callback, and parked intermediary restart recovery with zero extra file I/O),
     - `config.resolve_agent` (`session_key` and `lead_harness`), `playbook.render`, `dynamic_tier_router`, `supervisorTarget`, and `dashboard_tier_routing` projection.

### Phase 2: Dashboard Settings UI Dropdowns, Graph Edges, Preview Toolbar, and 11-Locale i18n

*Depends on Phase 1 backend/graph projection.*

1. **Tier editor model & inspector controls (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-model.js`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-drag.js`):**
   - Add `"caller"` and `"lead"` to `RESERVED_TIERS` (`dashboard-settings-tiers-model.js:19`) so client-side node/bundle creation rejects both keywords.
   - Update `M.decode`, `M.encode`, edge classes, and drag evaluation (`dashboard-settings-tiers-model.js:36-48,103-115,169-195`, `dashboard-settings-tiers-drag.js`) to represent explicit `caller.*` / `caller.<size>` and `lead.*` / `lead.<size>` targets distinctly from implicit `*` fallthrough.
   - Update `pointerRow` (`dashboard-settings-tiers-inspector.js:37-108`) to offer both `Caller harness` (`caller`) and `Root lead harness` (`lead`) as selectable targets in **both** `Default pointer` (enabled for all node types including `role`) and `+ exception` rows, paired with the size selector (`*` or fixed `small`/`medium`/`large`/`xlarge`), plus project `bare` dropdowns (`dashboard-settings-tiers-graph.js:128-150`).

2. **Preview toolbar & graph rendering (`agents-plugin-tool/internal/wsdashboard/config_routes.go:496-566`, `dashboard-settings-tiers.js:419-434`, `dashboard-settings-tiers-graph.js`):**
   - Extend `tierRoutingRequest` (`wsdashboard/config_routes.go:496-500`) and `ConfigBackend.TierRouting` (`config_routes.go:39`) to carry optional simulation `lead_harness` (`?lead_harness=` on GET, JSON body on POST `/preview`).
   - Update the preview toolbar (`dashboard-settings-tiers.js:419-426`) so users can simulate a distinct Root Lead harness alongside Caller harness (with clear `caller` vs `lead` distinction in terminal cards, wires, non-`*` exception chips, node preview summaries like `· caller` / `· lead`, and live trace chips).

3. **Translations across all 11 locale files (`agents-plugin-tool/internal/wsi18n/tables/`):**
   - Add/update `js.settings.tier_routing.*` entries across all 11 locale files (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) for `Caller harness` / `Root lead harness` options, Root Lead preview simulator controls/hints, reserved keyword hints, and graph card/trace labels.

4. **Verification (Phase 2):**
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (after regenerating embedded assets if JS/CSS/i18n changed).
   - Run browser/UI, model, catalog, i18n, and package parity tests (`wsdashboard/config_tier_routing_test.go`, `wsdashboard/config_tier_routing_project_test.go`, `wsdashboard/tier_routing_browser_test.go`, `wsdashboard/testdata/tier-routing-model.test.cjs`, `wsdashboard/testdata/tier-routing-ui.test.cjs`, `./internal/mcp`, `./internal/wsi18n`, `./internal/wspackage`) on remote `w5090` / Node test harness.
