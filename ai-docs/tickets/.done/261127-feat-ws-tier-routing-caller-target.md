---
title: "티어 라우팅: 호출자·루트 리드 하네스 직접 매핑 (@caller.* / @lead.*)"
related:
  261119-feat-ws-named-custom-tiers: "tier graph grammar and alias/legacy fallback this ticket extends; aliases keep resolving when the graph fails"
  261122-feat-ws-agy-same-harness-workers: "caller-dependent tier availability; agy -> codex -> agy admission baseline"
  261127-feat-ws-ephemeral-lightweight-harness-pool: "dynamic tier router built on the same grammar; its resolution sites receive lead context"
  261201-feat-ws-compact-pooled-summarizer-and-restore-dedup: "context only, not a prerequisite: adds a compaction-summary role resolution site that must receive lead context once develop merges into track/0.55"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ba0bb7db6a54a76a
sage-review-completeness-reviewed: ba0bb7db6a54a76a
completed: 2026-12-01
---

# Tier Routing: Direct Caller- & Root-Lead-Harness Target Mapping (`@caller.*` / `@lead.*`)

## Goal

Add `@`-sigil dynamic targets to `agent.tier_routing` (`@caller.*`, `@caller.<size>`, `@lead.*`, `@lead.<size>`), propagate zero-I/O root-lead harness context across hosted and external-CLI multi-hop session trees (`claude -> codex -> claude`, `agy -> codex -> agy`), and expose unified caller/root-lead target editing, preview simulation, graph projection, and 11-locale i18n coverage in the Dashboard Settings UI under a single `0.55.0` (`track/0.55`) T3 release boundary.

## Background

Today `agent.tier_routing` (`agents-plugin-tool/internal/wsconfig/tier_routing.go:85-95`) allows pointers to `<node>:<size|*>`, `<harness>.<size|*>`, or a `<bundle>` name; every name position is a `tierSlugPattern` slug (`^[a-z0-9]+(?:-[a-z0-9]+)*$`, `tier_routing.go:61`). Two dynamic self-relative routing patterns are missing from both the config schema and the Dashboard Settings UI:

1. **Immediate-caller targeting (`@caller.*` / `@caller.<size>`):** Routing a tier node (e.g., `role`, `group`, `user`, or project `bare` entry) dynamically to whichever harness the immediate caller runs on — either preserving the requested size (`@caller.*`) or pinning a canonical size (`@caller.<size>`).
2. **Root-lead targeting (`@lead.*` / `@lead.<size>`):** Routing a delegated task back to the session tree's root lead harness (e.g., `claude -> codex -> claude` or `agy -> codex -> agy` when a depth-1 worker on another harness delegates follow-up exploration, verification, or review back to the root lead's harness).

In `agents-plugin-tool/internal/mcp/dashboard_tier_routing.go:268-282`, an unconfigured default pointer (`selector == "*"`) synthesizes an implicit `Kind: "caller"` edge toward the active `harness`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js:37-108` (`pointerRow`) offers only `none:` (primary row, when no packaged default exists) or `inherit:` (per-size exception rows) plus node/harness/bundle targets — the default `*` row renders for every node kind including `role`, and `role` nodes are only excluded from the node-target list (`dashboard-settings-tiers-inspector.js#L46-L51`, `#L120`) — and offers no explicit `Caller harness` (`@caller.*` / `@caller.<size>`) or `Root lead harness` (`@lead.*` / `@lead.<size>`) target selectors in default pointers, `+ exception` rows, or `bare` rows.

## Decisions

*(Settled on whiteboard; scheduled together for `0.55.0` on `track/0.55`)*

- **Official caller-target syntax — settled `(1708)=a` (unified into T3 `0.55.0` per `(115)=a`; spelled `@caller` per `(131)=a`):**
  - **Chosen:** A first-class caller target in `agent.tier_routing`, supporting both `@caller.*` (keep requested size on the immediate caller's harness) and `@caller.<size>` (`small`, `medium`, `large`, `xlarge`) across default (`*`) pointers, `+ exception` (`:<size>`) rows, and project `bare` pointers.
  - **Rejected:** Inferring caller routing solely from an omitted `*` entry (cannot express `@caller.<size>` overrides or `+ exception` rows, and cannot override a built-in role/node default back to the caller explicitly).

- **`@` sigil for dynamic targets — owner `(131)=a` (2026-12-01; supersedes the bare-keyword reservation scope `(118)=a`):**
  - **Chosen:** Dynamic targets carry an `@` sigil: `@caller.<size|*>` and `@lead.<size|*>`. `@` is outside `tierSlugPattern`, so the `@` namespace can never collide with an existing or future user node name, bundle name, or backend slug, and no name reservation is needed anywhere: `TierGraph.reserved()`, backend registration, and the UI `RESERVED_TIERS` list are unchanged, and a bare `caller.*` / `lead.*` stays an ordinary `<harness>.<size|*>` target (validated as an unknown harness unless such a backend exists, exactly as today). The `@` namespace is reserved for virtual targets: in `0.55.0` only `@caller` and `@lead` are defined, and any other `@<word>` target, an `@` target in `<node>:<size>` shape, or an `@` value in a bundle's `harness` field is a parse error.
  - **Rejected:**
    - Bare `caller.*` / `lead.*` keywords with harness-namespace-only reservation (`(118)=a`, superseded) — the keyword shares the backend slug namespace, so it needed a backend-registration guard and a UI `RESERVED_TIERS` entry, and `caller.*` would have changed meaning for any config that already named such a harness.
    - A `$` sigil (`$caller.*`) — `$` triggers variable expansion inside double-quoted Bash/zsh/PowerShell strings, so CLI and scripted config writes would silently mangle it; `@` does not.

- **Unified `@lead.*` / `@lead.<size>` integration — settled `(115)=a` (2026-12-01, T3 `0.55.0` / `track/0.55`):**
  - **Chosen:** Combine `@lead.*` / `@lead.<size>` (resolve to the session tree's root lead harness — e.g. `claude -> codex -> claude` or `agy -> codex -> agy`) with `@caller.*` / `@caller.<size>` in this single `0.55.0` (`track/0.55`) T3 ticket so both share one minor-bump boundary, parser, graph resolver, and Settings UI pass. When the caller IS the root lead (depth 0) or no distinct root lead is supplied, `@lead` falls back cleanly to `callerHarness`; when neither is known, resolution errors clearly rather than guessing a harness.
  - **Rejected:**
    - Landing `@caller` and `@lead` across separate minor bumps (doubles T3 lockout churn and splits parser/UI work across the same surface).
    - Hardcoding static `<harness>.<size>` routes per project/user (breaks portability when the same workflow config is used from different lead harnesses).
  - **Verified admission baseline:** Commit `16c8d8b60` (owner `(1915)=b`, 2026-12-01) already removed `crossHarnessRefusal` from `AgyBackend.registration()` (`agents-plugin-tool/internal/wsagent/agy.go:84-88`, `agents-plugin-tool/internal/wsagent/agy_same_harness_test.go:38-47,71-100`), and commit `b1c39939f` already dropped agy's `SupervisorIneligible` opt-out (the generic field and guard remain at `agents-plugin-tool/internal/wsagent/backend_policy.go:162-175`); therefore `agy -> codex -> agy` is already admitted by existing registration checks with zero admission-gate changes required (`ManualCompanionOnly: true` at `agents-plugin-tool/internal/wsagent/agy.go:85` remains unchanged).

- **Compatibility Tier — T3 (`0.55.0` minor bump / `track/0.55`; DO NOT land in `0.54.x` patch):**
  - Older `0.54.x` binaries persist/share `~/.ws/config.json` and project `.ws/config.json` with `0.55.0`. Their exact failure path for a stored `@caller.*` / `@lead.*` pointer (node pointer or project `bare` value):
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:152,198`: `ParseTierRouting` runs `parseTierTarget` on every node pointer and every `bare` value.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:234-237`: `@caller.*` has no `:` and contains `.`, so it takes the `<harness>.<size|*>` branch; `@caller` fails `tierSlugPattern` and the parse returns `target "@caller.*" must be <harness>.<size|*> ...` — a hard parse error for the **whole** `agent.tier_routing` value, not a per-pointer validation error.
    - `agents-plugin-tool/internal/wsconfig/tier_routing.go:889-913,983-993`: `LoadTierRoutingScoped` returns that error for the scope that stores the value (the project value when present, else the global one), and `LoadTierGraph` builds `newTierGraphParseError` (`tier_routing.go:353-357`) — a graph with an **empty** `TierRouting` whose `Err()` is the parse error.
    - Consequences on `0.54.x`: every `<node>:<size>` role token and bundle token fails with that error (`tier_routing.go:680-682`); legacy aliases and explicit `<harness>.<size>` tokens keep resolving (`7b4b8101`); and because the parse-error graph carries no `Bare` map, every project `bare` re-point is dropped **silently** — bare sizes resolve to the caller's own harness (`tier_routing.go:666-672`) instead of failing — for the whole affected scope, not only the `@` entries. `0.54.x` config writes that pre-parse the value (`mcp/config_tier_routing.go:112`, `mcp/dashboard_settings_config.go:102`) refuse an `@` value outright.
  - Prior T0 scoping is consistent, not reversed: commit `1e084c6f` (2026-11-30, a patch-line Settings UI fix) kept `agent.tier_routing` strictly T0 by NOT introducing a caller pointer syntax there; this ticket is the T3 home for that syntax, and its empty-`{}` group and client-side `RESERVED_TIERS` behavior stays intact alongside the new targets. `track/0.55` exists locally and on `origin`.
  - Because `0.54.x` binaries cannot read a graph storing `@caller.*` / `@lead.*` without losing routed resolution (and project `bare` routing), this change requires a **T3** minor boundary and must be isolated on `track/0.55` for `0.55.0` per `AGENTS.md` Branch Policy and `ai-docs/manuals/release-compatibility.md`. Stored graphs written by `0.54.x` contain no `@` and keep loading unchanged on `0.55.0`.

- **Dashboard Settings UI integration — settled `(1709)=ok` (extended for `@lead` per `(115)=a`):**
  - **Chosen:** Expose both `Caller harness` (`@caller.*` / `@caller.<size>`) and `Root lead harness` (`@lead.*` / `@lead.<size>`) options in `dashboard-settings-tiers-inspector.js` (`pointerRow`) for **both** `Default pointer` (enabled for all node types including `role`) and `+ exception` rows, paired with the size selector (`*` or fixed `small`/`medium`/`large`/`xlarge`), and support simulating a distinct Root Lead harness in the preview toolbar (`dashboard-settings-tiers.js`, `dashboard_tier_routing.go`, `wsdashboard/config_routes.go`) so `@lead` traces and edges are inspectable independently of `@caller`.

- **Backlog scheduling — superseded `(1714)=a` -> `(115)=a`:**
  - Initially scheduled for `0.54.0`; re-targeted to `0.55.0` (`track/0.55`) alongside `@lead` integration per owner `(115)=a`.

- **`config.resolve_agent` lead-context precedence — `(119)` (technical, Sage completeness review):**
  - **Chosen:** An explicit `lead_harness` argument overrides the root lead discovered from `session_key`; with neither, the lead harness defaults to the resolved caller harness.
  - **Rejected:** `session_key` discovery overriding an explicit `lead_harness` — an explicit argument is the caller's stated simulation intent, and silently discarding it would make the argument useless whenever a key is also passed.

- **Drag-to-caller writes an explicit `@caller.*` — `(120)` (announced, Sage design/completeness review):**
  - **Chosen:** In `dashboard-settings-tiers-drag.js` / `evalDrop`, dropping a built-in node with a packaged default `*` onto the caller terminal writes an explicit `@caller.*` pointer instead of being refused with `default_was`, so the drag UI and the `Caller harness` dropdown produce the same stored pointer. Citation: decision `(1708)=a` rejects implicit-only caller routing precisely because it "cannot override a built-in role/node default back to the caller explicitly"; the refusal recorded in `2916787d` was a backend limitation that this ticket removes. Dropping a node without a packaged default onto the caller keeps clearing the pointer (implicit fallthrough).

- **Drop onto the root-lead terminal writes `@lead.*` — `(132)` (technical, Sage completeness review):**
  - **Chosen:** Dropping any node (or a `+ exception` / `bare` row drag) onto the new root-lead terminal card writes `@lead.*` for the dragged selector, mirroring the `Root lead harness` dropdown.
  - **Rejected:** Making the root-lead card a display-only drop target — the caller card accepts drops (`(120)`), so a lead card that ignores them would make the two terminals behave inconsistently in the same graph.

- **Empty-harness error scope and fallthrough flag — `(121)` (technical, Sage design review):**
  - **Chosen:** The "clear error when the target harness is empty/unknown" for `@caller`/`@lead` terminals fires only during runtime resolution with a concrete request. Validation walks (`TierGraph.validate()` walks with `callerHarness == ""`), the `"<caller>"` placeholder in `Server.resolveAgentTier`, and `namedTiers` (resolves with `""`) keep a symbolic `@caller.<size>` / `@lead.<size>` terminal and never fail on it. `TierResolution.CallerFallthrough` stays reserved for implicit fallthrough (its documented meaning, and the `routed = !CallerFallthrough` result of `Runner.routeBare` at `agent_tools.go:701`); explicit `@caller`/`@lead` terminals resolve as explicit `<harness>.<size>` terminals, attributed by a `TierHop.Via` value distinct from the implicit `caller` fallthrough hop.
  - **Rejected:** Setting `CallerFallthrough` on explicit `@caller` terminals — `Runner.routeBare` would then report a bare pointer to `@caller.<size>` as unrouted and drop its size change, and the v0.51 bare-size compat path in `renderTierBindingCompat` / `resolveAgentTier` (`mcp/tier_routing.go:109,269`) would rewrite an explicit route as a bare size.

- **Explicit `@caller` / `@lead` bypass project `bare` — `(122)` (announced, Sage design review):**
  - **Chosen:** An explicit `@caller.*` / `@caller.<size>` (and `@lead.*` / `@lead.<size>`) terminal resolves directly to `<harness>.<size>` without consulting the project `bare` map, whereas implicit fallthrough (cleared pointer) still goes through `bare` first (`tier_routing.go:737-754`). Citation: Phase 1's resolution rule (`@caller.*` resolves to `<callerHarness>.<requestedSize>`), and project `bare` pointers may themselves target `@caller.*`, so routing an explicit `@caller` terminal back through `bare` would loop. The Settings UI states this difference wherever `Caller harness` and a cleared pointer are both offered.

- **Direct `@caller.<size>` / `@lead.<size>` tokens outside the graph — `(123)` (technical, Sage design review):**
  - **Chosen:** A direct spawn/render token (`agent.spawn tier: "@lead.large"`, `config.resolve_agent tier`) or a legacy `agent.tier_aliases` target naming `@caller.<size>` / `@lead.<size>` is refused with a clear message that `@` targets are valid only as `agent.tier_routing` pointer targets, instead of the generic unregistered-harness error. The alias refusal happens when that alias is resolved, not in `ParseTierAliases` (`wsconfig/config.go:614-633`, which accepts any harness spelling today), so every other alias keeps resolving per `7b4b8101`. The check lives in one shared helper applied at every site that splits a dotted token or reads an alias target before or outside the graph — `TierGraph.Resolve` / `walk` alias branches, `Runner.resolveTier` (`wsagent/agent_tools.go:616-617` dotted split, `:636-660` alias targets), the companion tier path (`wsagent/companion_tier.go:170-178,193-199`), and `Server.resolveAgentTier`'s dotted check (`mcp/tier_routing.go:246`) — so none of them passes `@lead` on as a harness name.
  - **Rejected:** Accepting them as direct tokens — widens the `agent.spawn` / alias contract (and a persisted alias form) beyond the confirmed `(1708)` / `(115)` scope of routing-graph pointers.

- **`RootLeadHarness` stamped on every descendant — `(124)` (technical, Sage design review):**
  - **Chosen:** Every child `Record` created at spawn copies its parent's resolved root-lead harness into `RootLeadHarness` (depth-1 children take it from the external CLI caller / session index or the hosted root lead's `Backend`), so `@lead` resolution reads the caller's own record and the `rec.Parent` walk is only a fallback for records written before `0.55.0`.
  - **Rejected:** Stamping depth-1 only and walking `Parent` for deeper nodes — an expired intermediate record outside `r.convs` / `r.closed` would silently degrade `@lead` to the caller harness; copying at spawn is equally zero-I/O.

## Constraints

- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - T3 minor-bump boundary (`0.55.0` on `track/0.55` only; strictly forbidden in `0.54.x` patches). Additive persisted fields (`Record.RootLeadHarness`) remain T0 additive top-level JSON members (`omitempty`) preserved by writers/replays; config values using `@caller.*`/`@lead.*` stay gated to `0.55.0`.
- **Performance & file-touch budget (`ai-docs/manuals/performance.md`):**
  - Zero filesystem I/O during live root-lead harness lookup: `wsagent.Runner` reads the caller record's stamped `Record.RootLeadHarness` first (`(124)`), and otherwise discovers the root lead via an $O(\text{depth})$ in-memory walk over `rec.Parent` (`Runner.recordOf`) across active (`r.convs`) and closed/parked (`r.closed` populated by `loadParked`) records plus stamped `Record.RootLeadHarness` / in-memory session index lookup — never reading session JSON files from disk per tier resolution or spawn.
- **Dashboard settings catalog & i18n (`ai-docs/manuals/config-settings-ui.md`):**
  - Update `js.settings.tier_routing.*` strings across **all 11 locale files** in `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`), run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and pass `go -C agents-plugin-tool test ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest'`.
- **Visual design (`ai-docs/manuals/dashboard-style.md`):**
  - Keep caller / root-lead terminal cards, preview toolbar controls, edge styling, and exception selector rows consistent with Werkschaft's borderless Material tonal surface tokens and existing tier-routing graph styling.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - Keep shipped `tier_routing` guidance, error messages, and UI strings downstream-generic with zero devenv-only references.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 1e084c6f (2026-11-30, commit): "Strict T0 compatibility: preserve existing agent.tier_routing schema ... rather than introducing caller.* or empty-string pointer syntax." — bearing: constrains
- 2916787d (2026-11-29, commit): "A built-in node with a packaged default '*' cannot be dropped on the caller (backend limitation, rejected in evalDrop with default_was)." — bearing: constrains
- 261119-feat-ws-named-custom-tiers (2026-11-22, commit 7b4b8101): "Aliases and legacy tokens resolve even when the graph fails to parse or validate; only role/bundle tokens refuse with the graph error." — bearing: constrains
- 261122-feat-ws-agy-same-harness-workers (2026-11-22, Decisions): "agent.tiers and tier-route resolution are caller-dependent: for an agy caller, agy tiers are spawnable; for any other caller, agy is listed under Unavailable" — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-27, Decisions): "Dynamic tier router contract — settled (1754): Built on the existing tier grammar: agent.tier_routing_dynamic ... agent.tier_routing_dynamic_classifier" — bearing: constrains
- 16c8d8b6 (2026-12-01, commit): "Preserve conservative automatic companion tier selection through ManualCompanionOnly independently of cross-harness admission." — bearing: supports
- b1c39939 (2026-12-01, commit): "Parent harness lookup uses runner records and the daemon session index, adding no filesystem operations to supervisor checks." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsconfig/tier_routing.go, wsagent/agent_tools.go, wsagent/record.go, wsagent/spawn.go, mcp/tier_routing.go, mcp/dashboard_tier_routing.go, wsdashboard/config_routes.go, wsdashboard/assets/dashboard-settings-tiers*.js, wsi18n/tables/*.json |
| scope.surface | cross-module | persisted agent.tier_routing grammar with @caller and @lead targets, config.resolve_agent lead_harness argument, dashboard preview request, Record JSON field |
| scope.new_public_symbol | yes | Record.RootLeadHarness (root_lead_harness), lead_harness argument; none exists yet (grep of agents-plugin-tool found no RootLeadHarness/root_lead_harness/lead_harness/leadHarness in non-test sources) |
| scope.new_type_contract | yes | TierGraph.Resolve(token, callerHarness) gains lead harness context at wsconfig/tier_routing.go#L652; parseTierTarget gains a dynamic target kind; tierRoutingRequest and ConfigBackend.TierRouting gain lead_harness |
| scope.test_surface | existing | wsconfig/tier_routing_test.go, wsagent/agent_tier_routing_test.go, wsagent/supervisor_routing_test.go, mcp/tier_routing_test.go, mcp/dashboard_tier_routing_test.go, wsdashboard/testdata/tier-routing-model.test.cjs |
| complexity.reuse_points | confirmed | TierGraph.walk and resolveBare, Runner.recordOf (children.go#L183-L192), pointerRow (dashboard-settings-tiers-inspector.js#L37-L108), d.Index().Session (cmd/ws-mcp/dashboard.go#L235) all read |
| complexity.side_effect_risk | high | Resolve is called from agent_tools.go, companion_tier.go, supervisor.go, mcp/tier_routing.go, mcp/config_tier_routing.go, and dynamic_tier_router.go, so a signature change touches every tier-resolution entry point |
| risk.correctness | high | root-lead discovery across parked, closed, and external-CLI parents with fallback and error rules, plus hop and cycle accounting |
| risk.fit | moderate | extends existing TierGraph and editor structure, but spans five Go packages and the JS editor modules |
| risk.test | moderate | existing suites cover the graph and view, but multi-hop and parked-restart cases need new fixtures and the Go and Node tests run only on remote w5090 |
| risk.security_or_contract | high | T3 persisted-config boundary: 0.54.x ParseTierRouting rejects any @ target and drops the whole stored graph including project bare routing, plus a new MCP argument |

## Phases

### Phase 1: `wsconfig`, `wsagent`, & `mcp` Parser, Root-Lead Context, Resolver, and Graph Projection

1. **`@` target parsing, validation, & graph resolution (`agents-plugin-tool/internal/wsconfig/tier_routing.go`):**
   - Per `(131)=a`, add a dynamic target kind to `parseTierTarget` (`tier_routing.go:227-244`), checked before the `:` / `.` splits: `@caller.<size|*>` and `@lead.<size|*>` parse as dynamic targets; any other `@`-prefixed target (unknown word, `@x:<size>` node shape, missing or bad size) is a parse error naming the defined `@` targets. Node names, bundle names, and bundle `harness` fields keep their `tierSlugPattern` checks unchanged (an `@` bundle harness is already refused at `tier_routing.go:173`); `TierGraph.reserved()`, `knownHarness` / `validateStoredHarness`, and backend registration are not changed for this.
   - Accept dynamic targets in `ParseTierRouting` node pointers and `bare` values (`tier_routing.go:152,198`; the `bare` "not a node" check at `:202` stays), and in `TierGraph.validate()` (`tier_routing.go:426-445`) and `TierGraph.validateBare()` (`tier_routing.go:462-482`) on the pointer-target branches only, without routing them through `validateStoredHarness`, across `*` default pointers, `:<size>` exception pointers, and project `bare` pointers.
   - Extend graph resolution (`Resolve` / `walk` / `resolveBare` at `tier_routing.go:500-529,652-793`) to carry both caller harness and root-lead harness context:
     - `@caller.*` resolves to `<callerHarness>.<requestedSize>`; `@caller.<size>` resolves to `<callerHarness>.<size>`.
     - `@lead.*` resolves to `<leadHarness>.<requestedSize>`; `@lead.<size>` resolves to `<leadHarness>.<size>`, falling back cleanly to `callerHarness` when the caller IS the root lead (depth 0) or no distinct root lead is supplied, and returning a clear error when the target harness is empty/unknown.
     - Preserve hop-limit accounting (`TierRoutingMaxHops`), cycle detection, and explicit `TierHop.Via` / trace attribution so callers and UI can distinguish explicit `@caller`/`@lead` targets from implicit fallthrough.
     - Apply decisions `(121)` (empty-harness error only at runtime resolution; validation and placeholder walks stay non-fatal; `CallerFallthrough` stays implicit-only), `(122)` (explicit `@caller`/`@lead` terminals skip the project `bare` map), and `(123)` (direct `@caller.<size>` / `@lead.<size>` tokens and alias targets get a clear refusal at resolve time, through one shared helper also called from the pre-graph dotted/alias paths in `Runner.resolveTier`, `companion_tier.go`, and `Server.resolveAgentTier` listed in step 3).

2. **Zero-I/O $O(\text{depth})$ root-lead discovery & external CLI lead propagation (`agents-plugin-tool/internal/wsagent/`, `cmd/ws-mcp/dashboard.go`):**
   - **Additive `RootLeadHarness` stamp (`wsagent/record.go`, `wsagent/spawn.go:74-126`, `wsagent/agent_spawn.go:117-135`):** Propagate external CLI leads' (stdio `ws-mcp` without a hosted `wsagent.Record`) root harness to multi-hop children by stamping an additive top-level `RootLeadHarness` field (`root_lead_harness`, `omitempty`) on every child `Record` creation (`(124)`): depth-1 children take it from `AgentCaller` (`LeadCaller.Harness`) and/or an in-memory parent-harness index lookup (`d.Index().Session(replyID)` already wired at `cmd/ws-mcp/dashboard.go:233-240`), or from a hosted root lead's `Backend`; deeper children copy their parent's stamped value.
   - **In-memory ancestor walk — fallback for records without a stamp (`wsagent/children.go:183-214`, `wsagent/runner_park.go:89-135`, `wsagent/agent_tools.go:55-111`):** Walk `rec.Parent` upward purely in memory via `Runner.recordOf(id)` (which covers active `r.convs` plus closed and `r.parked` records loaded by `Runner.loadParked(rec)` at `wsagent/runner_startup.go:249`). Verify parked idle intermediate workers never break the ancestor walk across daemon restarts:
     - At a hosted root lead (`Parent == nil` / `rec.Lead`), read `rec.Backend`.
     - At a `ParentLead` boundary (external CLI lead), read `rec.RootLeadHarness` / caller harness / in-memory session index callback.

3. **Thread root-lead harness context across every tier-resolution entry point:**
   - `wsagent/agent_tools.go`: `AgentCaller` / `LeadCaller` / `holderCaller` (`:55-104`), `Runner.agentRouting` (`:536-591`), `Runner.resolveTier` (`:609-681`), and `Runner.routeBare` (`:688-702`).
   - `wsagent/companion_tier.go`: `routeBare` / graph resolution (`:182,205`; `graph.Resolve` is at `companion_tier.go#L205`, `:201` is the `tierGraph` call).
   - `wsagent/supervisor.go` (`supervisorTarget` at `:438-473`) and `wsagent/support.go` (`namedTiers` at `:650-686`).
   - `mcp/tier_routing.go`: `Server.renderTierBindingCompat` (`:95`), `Server.routedBinding` (`:168`), `Server.withRecommendedRenderBindingFor` (`:206`), and `Server.resolveAgentTier` (`:242`).
   - `mcp/server_dispatch_config.go` (`handleConfigResolveAgent` at `:318-348`) & `mcp/server_schemas_workspace.go` (`config.resolve_agent` at `:156-167`): honor `session_key` (if provided to locate root-lead context) or an additive optional `lead_harness` argument (defaulting to the resolved caller harness when omitted; an explicit `lead_harness` wins over `session_key` discovery per `(119)`).
   - `mcp/dynamic_tier_router.go` (`resolveDynamicClassifier` at `:119`, `validateDynamicTierChoice` at `:162`) and `mcp/config_tier_routing.go` (`:180,210`).
   - `mcp/dashboard_tier_routing.go`: emit explicit `@caller` and `@lead` edge descriptors and routes (`dashboardTierEdge` / `dashboardTierView`) distinct from the implicit `Kind: "caller"` fallthrough edge, accept an optional simulation `leadHarness` (defaulting to view `harness` when omitted/same), and compute `@lead` traces accurately.
   - Any further `TierGraph.Resolve` call site present on `track/0.55` after develop merges in (e.g. the `compaction-summary` pooled resolution site added by `261201-feat-ws-compact-pooled-summarizer-and-restore-dedup`) receives the same lead context; locate them with a search for `.Resolve(` on `TierGraph` values rather than this list alone.

4. **Verification (Phase 1):**
   - Remote `w5090` tests in `wsconfig/tier_routing_test.go`, `wsagent/agent_tier_routing_test.go`, `wsagent/supervisor_routing_test.go`, `mcp/tier_routing_test.go`, `mcp/dynamic_tier_router_test.go`, `mcp/server_stdio_config_test.go`, and `mcp/dashboard_tier_routing_test.go` covering:
     - `@caller.*`, `@caller.<size>`, `@lead.*`, `@lead.<size>`, `+ exception` overrides, and project `bare` pointers,
     - `@` grammar and namespace isolation (`(131)=a`),
     - multi-hop root-lead resolution (`claude -> codex -> claude`, `agy -> codex -> agy` verifying zero `ManualCompanionOnly` / cross-harness admission regressions, external CLI lead via `RootLeadHarness` / index callback, and parked intermediary restart recovery with zero extra file I/O),
     - `config.resolve_agent` (`session_key` and `lead_harness`), `playbook.render`, `dynamic_tier_router`, `supervisorTarget`, and `dashboard_tier_routing` projection.
   - Pass criteria (each an assertion, not just coverage):
     - `@caller.*` from requested size `S` on caller harness `H` resolves to `H.S`; `@caller.<size>` to `H.<size>`; `@lead.*` / `@lead.<size>` resolve on the root-lead harness, and to the caller harness at depth 0 or with no distinct root lead.
     - `ParseTierRouting` rejects `@foo.*`, `@caller:large`, `@caller.huge`, and a bundle with `harness: "@lead"`; a stored graph with a user node or bundle named `caller` or `lead` validates and resolves as before (`g.Err() == nil`), and a pointer to `@caller.*` in that graph never resolves through the node or bundle named `caller`; a bare `caller.large` pointer is still validated as an ordinary `<harness>.<size>` target, failing with `unknown harness "caller"` exactly as on `0.54.x`.
     - With neither caller nor lead harness known at runtime resolution, resolution returns an error naming the `@caller`/`@lead` target and the missing harness context; the same graph still validates (`NewTierGraph` succeeds, `g.Err() == nil`) and placeholder resolution (`"<caller>"`, `namedTiers`) returns a symbolic terminal without error (`(121)`).
     - Explicit `@caller`/`@lead` hops carry a `TierHop.Via` distinct from the implicit `caller` fallthrough hop, and `CallerFallthrough` is false for them; a project `bare` re-point is not applied to an explicit `@caller.*` terminal (`(122)`).
     - A direct `@caller.<size>` / `@lead.<size>` token returns the `@`-specific refusal from each entry point (`agent.spawn` via `Runner.resolveTier`, companion tier selection, `config.resolve_agent`), never the generic unregistered-harness error; an `agent.tier_aliases` entry targeting `@lead.large` still parses, refuses only when that alias is resolved, and every other alias keeps resolving (`(123)`).
     - In a `claude -> codex -> claude` tree, the depth-2 child's `RootLeadHarness` equals the root's harness and `@lead.*` from the depth-1 codex worker resolves to `claude.<size>`; the same holds after the intermediate record is parked and the daemon restarts, with no session-file reads during resolution (`(124)`).
     - With both `session_key` and `lead_harness`, `config.resolve_agent` uses `lead_harness` (`(119)`).

### Result (1ca5342d2) - 2026-12-01

Implemented dynamic pointer parsing, validation, runtime and symbolic resolution,
explicit hop attribution, project-bare bypass, and shared direct-token/alias
refusal. Ordinary caller/lead node and bundle names retain their existing meaning.
Every descendant carries RootLeadHarness; legacy and parked records use the
cycle-guarded in-memory ancestor walk and daemon session index. Runner, companion,
supervisor, pooled compaction, MCP render/classifier/catalog, and dashboard
projection receive the same root context.

The regression contract covers both claude -> codex -> claude and
agy -> codex -> agy trees, authenticated caller lookup, explicit lead_harness
precedence over session-key discovery, no-key caller fallback, symbolic previews,
and 100 repeated root lookups with zero incremental counted filesystem operations
after recovery files are removed. Existing admission policy remains intact.

Verification: the full lite run passed wsconfig, wsagent, mcp, and cmd/ws-mcp.
The four-package focused race suite passed; daemon build and Windows amd64 vet
passed. Fresh independent lite review of 16f133f0f..87a1a9412 found no findings.
Complete commands and the broader-run environment/cleanup qualification are
recorded under Completion Verification below.

Decisions: retain the approved T3 grammar on the 0.55 line already promoted at
16f133f0f; RootLeadHarness uses the existing Type 2 record persistence path with
zero additional resolution file operations. config.resolve_agent session-key
discovery stays opt-in; explicit simulation wins. Omitted: office-only w5090
execution was replaced by the lead-approved local macOS and Windows-vet checks.

### Phase 2: Dashboard Settings UI Dropdowns, Graph Edges, Preview Toolbar, and 11-Locale i18n

*Depends on Phase 1 backend/graph projection.*

1. **Tier editor model & inspector controls (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-model.js`, `dashboard-settings-tiers-inspector.js`, `dashboard-settings-tiers-drag.js`):**
   - Leave `RESERVED_TIERS` and the `SLUG` check (`dashboard-settings-tiers-model.js:19-20`) unchanged: `SLUG` already refuses `@` in node and bundle names (`(131)=a`).
   - Update `M.decode` / `M.encode` (`dashboard-settings-tiers-model.js:36-48`; `decode` today splits on `:` then `.`, so it must detect the `@` prefix first and yield a distinct `caller` / `lead` target kind), edge classes, and drag evaluation (`dashboard-settings-tiers-model.js:103-115,169-195`, `dashboard-settings-tiers-drag.js`) to represent explicit `@caller.*` / `@caller.<size>` and `@lead.*` / `@lead.<size>` targets distinctly from implicit `*` fallthrough; per `(120)`, dropping a built-in node with a packaged default `*` onto the caller writes `@caller.*` instead of the `evalDrop` `default_was` refusal, and per `(132)` a drop onto the root-lead terminal writes `@lead.*`.
   - Update `pointerRow` (`dashboard-settings-tiers-inspector.js:37-108`) to offer both `Caller harness` (`@caller`) and `Root lead harness` (`@lead`) as selectable targets in **both** `Default pointer` (enabled for all node types including `role`) and `+ exception` rows, paired with the size selector (`*` or fixed `small`/`medium`/`large`/`xlarge`), plus project `bare` dropdowns (`dashboard-settings-tiers-graph.js:128-150`). Where `Caller harness` and a cleared pointer are both offered, show the `(122)` hint that an explicit caller/lead target skips the project `bare` re-points while a cleared pointer follows them.

2. **Preview toolbar & graph rendering (`agents-plugin-tool/internal/wsdashboard/config_routes.go:496-566`, `dashboard-settings-tiers.js:419-434`, `dashboard-settings-tiers-graph.js`):**
   - Extend `tierRoutingRequest` (`wsdashboard/config_routes.go:496-500`) and `ConfigBackend.TierRouting` (`config_routes.go:39`) to carry optional simulation `lead_harness` (`?lead_harness=` on GET, JSON body on POST `/preview`).
   - Update the preview toolbar (`dashboard-settings-tiers.js:419-426`) so users can simulate a distinct Root Lead harness alongside Caller harness (with clear `@caller` vs `@lead` distinction in terminal cards, wires, non-`*` exception chips, node preview summaries like `· caller` / `· lead`, and live trace chips).

3. **Translations across all 11 locale files (`agents-plugin-tool/internal/wsi18n/tables/`):**
   - Add/update `js.settings.tier_routing.*` entries across all 11 locale files (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) for `Caller harness` / `Root lead harness` options, Root Lead preview simulator controls/hints, the `(122)` explicit-target-vs-`bare` hint, and graph card/trace labels.

4. **Verification (Phase 2):**
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (after regenerating embedded assets if JS/CSS/i18n changed).
   - Run browser/UI, model, catalog, i18n, and package parity tests (`wsdashboard/config_tier_routing_test.go`, `wsdashboard/config_tier_routing_project_test.go`, `wsdashboard/tier_routing_browser_test.go`, `wsdashboard/testdata/tier-routing-model.test.cjs`, `wsdashboard/testdata/tier-routing-ui.test.cjs`, `./internal/mcp`, `./internal/wsi18n`, `./internal/wspackage`) on remote `w5090` / Node test harness.
   - Pass criteria (each an assertion):
     - `M.decode("@caller.*")` / `M.decode("@lead.large")` yield the caller / lead target kinds with sizes `*` / `large`, `M.encode` round-trips them byte-for-byte, and `M.decode("caller.large")` stays an ordinary harness target.
     - `pointerRow` offers `Caller harness` and `Root lead harness` in the default row of every node kind (including `role`), in `+ exception` rows, and in project `bare` dropdowns; choosing one writes `@caller.<size|*>` / `@lead.<size|*>`.
     - Dropping a built-in node with a packaged default `*` onto the caller card writes `@caller.*` (no `default_was` refusal) (`(120)`); dropping onto the root-lead card writes `@lead.*` (`(132)`).
     - A stored graph with a node or bundle named `caller` / `lead` loads, renders, and saves unchanged; the create form still refuses names that fail `SLUG` (including any `@` name).
     - Setting a distinct Root Lead harness in the preview toolbar round-trips `lead_harness` through GET and POST `/preview`, and `@lead` terminal cards, wires, and trace chips show that harness while `@caller` ones show the Caller harness.
     - The `(122)` hint renders where both `Caller harness` and a cleared pointer are offered, and every new `js.settings.tier_routing.*` key exists in all 11 locale files (i18n parity test).


### Result (87a1a9412) - 2026-12-01

Implemented caller/root-lead target dropdowns for every node kind, exceptions,
and project bare rows; distinct terminal cards, wires, chips and attributed
traces; selector-preserving drag drops; independent caller/root-lead simulation
through GET and preview POST; and all new strings across eleven locale tables.
The explicit-target hint explains project-bare bypass. Ordinary caller/lead
groups and bundles survive real saves.

Full Chromium acceptance passed (49.66s; package 50.399s), including dynamic
project node/bare saves, role and exception drops, namespace preservation,
stale revisions, popup geometry/lifetime, and concrete bundle-picker launches.
Node model/UI tests passed 57/57. The full lite run passed wsdashboard, wsi18n,
and wspackage; focused race, asset parity, daemon build and Windows vet passed.
Fresh independent lite review of the whole implementation was clean.

The retry fixed only the browser fixture: 05c91e315 supplies max in the initial
cached catalog, removes the unused replacement catalog, and restores a fixed
Sonnet suggestion assertion; 87a1a9412 asserts Discard's outside dismissal and
reopens the inspector before renaming, retaining both stale-revision refusals.
Production caching and dismissal behavior are unchanged.

Omitted: office-only execution was replaced as approved. No approved visual
reference is linked; no reference comparison applies. Captures are retained at
/tmp/tier-caller-lead-shots, and the dark graph capture was inspected.

## Execution Checkpoint (13967551b) - 2026-12-01

Implementation is committed on `impl/develop/yoga-dance-tidal` from base
`16f133f0f`. Neither phase has a Result: complete integrated verification,
the allocated independent lite review, and closure remain pending.

- `473abc157`: dynamic pointer grammar, symbolic/runtime resolution, shared
  direct-token refusal, root record/caller contracts and in-memory ancestry.
- `3e2bffdb5`: MCP root context, optional `config.resolve_agent` arguments,
  render/classifier/catalog context, and distinct dashboard edge projection.
- `a7eb47405`: every-descendant stamps, authenticated root lookup, daemon
  index callback, worker/companion/supervisor/pooled routing and regressions.
- `1ca5342d2`: no-key `config.resolve_agent` caller precedence and symbolic
  no-harness preview fallback regressions.
- `13967551b`: dashboard controls, simulation, graph/drag/trace behavior,
  endpoint plumbing, 11-locale strings, Node and Chromium assertions.

### Verification Evidence

The worker read passing output for `go -C agents-plugin-tool test
./internal/wsconfig -run TierRouting -count=1`, the targeted MCP tier-routing,
render, classifier and alias suites, and the latest
`go -C agents-plugin-tool test ./internal/mcp -run ResolveAgentTierDynamic
-count=1` (1.217s).

The implementation leaves read full passing outputs for:

- wsagent routing/root/supervisor/companion/admission tests (4.477s), the
  broader focused short race suite (19.609s), daemon compile/build, and
  Windows amd64 vet for wsagent and cmd/ws-mcp.
- Both Node tier model/UI test files: 57 passed, none failed or skipped.
- Dashboard short TierRouting tests (1.070s) and short race tests (2.258s).
- MCP/i18n/package `Settings|Manifest` tests and the complete i18n suite.
- Package asset generation/check, daemon build, and Windows amd64 vet for
  dashboard, MCP, i18n and package modules.

Chromium reached the new dynamic assertions: separate caller/root GET and
preview POST, defaulted-role caller drop, explicit default/exception targets,
both wire kinds, actual project node/bare saves, attributed traces, and
exception-chip-to-lead drag preserving its selector. Complete acceptance
did not pass.

### Retry Boundary

Status: blocked; next: retry. The browser fixture twice expected later
`support/choices` data after its first response had been cached. The first
failure expected the later model spelling; after that assertion was corrected,
the next run timed out selecting effort `max` at
`agents-plugin-tool/internal/wsdashboard/testdata/tier-routing.browser.cjs:547`.
The initial fixture at lines 113-114 offers only low/medium/high, while the
later replacement at lines 437-440 adds max. This second failure with the same
root cause triggers the Worker Protocol non-convergence stop. No further
fixture fix or browser rerun was attempted at this tier.

Failing command, cwd `agents-plugin-tool`:

```text
WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright WS_TIER_ROUTING_SHOTS=/tmp/tier-caller-lead-shots /opt/homebrew/bin/go test ./internal/wsdashboard -run '^TestTierRoutingUIBrowser$' -count=1 -v
```

The last browser exec was `exec_emcee-confess-dazzling` (exit 1):
`locator.selectOption: Timeout 8000ms exceeded`; the effort select did not
contain the requested option. Screenshots are under
`/tmp/tier-caller-lead-shots`. A higher-tier continuation should align the
initial fixture choices with later acceptance expectations, finish the entire
browser suite, run integrated Level 1 lite/smoke and appropriate race/vet
checks, then perform a fresh independent lite review before phase Results and
ticket closure.

Decisions: explicit session-key discovery remains opt-in for
`config.resolve_agent`; no-harness adapter previews retain symbolic dynamic
traces and use the existing default model bucket. Existing `caller`/`lead`
names and backend admission remain unchanged. The assigned develop branch
already includes the 0.55 promotion at the base, preserving the approved minor
boundary.

Omitted: office-only `w5090` execution was unavailable on this Mac; the parent
approved local Go/Node and Windows vet substitution on 2026-12-01. Complete
Chromium acceptance, final integrated verification, independent review, phase
Results and closure are deferred to the required higher-tier retry. No
approved visual reference is linked, so no reference comparison applies.

## Completion Verification (87a1a9412) - 2026-12-01

This completed run supersedes the historical retry boundary above. Full command
outputs and the independent review artifact were read before recording Results.

- From agents-plugin-tool: WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/705bc6b22212b352/node_modules/playwright WS_TIER_ROUTING_SHOTS=/tmp/tier-caller-lead-shots /opt/homebrew/bin/go test ./internal/wsdashboard -run '^TestTierRoutingUIBrowser$' -count=1 -v: PASS, 49.66s (package 50.399s).
- node --test internal/wsdashboard/testdata/tier-routing-model.test.cjs internal/wsdashboard/testdata/tier-routing-ui.test.cjs: PASS, 57 tests, zero failures/skips.
- /opt/homebrew/bin/go test -short -race -count=1 -timeout 5m ./internal/wsconfig ./internal/wsagent ./internal/mcp ./internal/wsdashboard -run 'TierRouting|Tier.*Rout|RootLeadHarness|ResolveAgentTier|DynamicTier|Role.*Render|Recommended.*Render|Companion.*Tier|Supervisor.*Rout|Pooled.*(Summary|Compaction)|SupportChoicesListNamedTiers|MultiBundleTierConsumers': PASS in all four packages.
- bash scripts/ci-test-shard.sh lite all: completed in 20m26.8s; all packages except wsdoc and wsholder passed, including mcp (1207.237s), wsagent (366.433s), wsconfig (13.622s), wsdashboard (81.877s), wsi18n and wspackage. wsdoc inherited WS_MCP_NAMESPACE=wsflow while its assertions expect ws; wsholder's TestCaptureNoteWritesThroughTheHolderCapture passed its behavior assertions but encountered a TempDir directory-not-empty cleanup failure. Neither package differs from 16f133f0f.
- WS_MCP_NAMESPACE=ws WS_MCP_ALLOWED_TOOLS= WS_MCP_SETUP_TOOL=ferrule WS_MCP_NO_AGENT=0 /opt/homebrew/bin/go test -short -count=1 -timeout 5m ./internal/wsdoc ./internal/wsholder: PASS in both complete packages (12.940s / 19.938s). This isolated follow-up covers the initial run's two failing packages; the original broad command itself is not claimed as passing. The holder cleanup failure did not recur.
- bash scripts/smoke-ws-mcp.sh .. with PATH including /opt/homebrew/bin and isolated WS_MCP_ALLOWED_TOOLS=, WS_MCP_SETUP_TOOL=ferrule, WS_MCP_NO_AGENT=0, WS_MCP_NO_DASHBOARD=1: PASS. The first attempt inherited the worker tool allowlist and refused ferrule; the isolated test profile resolved that environment issue.
- From the repository root: python3 agents-plugin-tool/scripts/generate-package-assets.py --check: PASS.
- From agents-plugin-tool: /opt/homebrew/bin/go build -o /tmp/ws-tier-caller-lead-daemon ./cmd/ws-mcp: PASS.
- GOOS=windows GOARCH=amd64 /opt/homebrew/bin/go vet ./internal/wsconfig ./internal/wsagent ./internal/mcp ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage ./cmd/ws-mcp: PASS.
- git diff --check 16f133f0f..HEAD: PASS.
- Independent code-review-lite: CLEAN over 16f133f0fa6ebabef1f741f4e8c0eea729899e4c..87a1a9412b49a807ff83904b217aeddc83b133d0; Critical, Important, Minor and omitted: none. Artifact: /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f565b575/review-paths/a44b2bc9-01-findings.md.

The local verification substitution for office-only w5090 was approved by the
lead. No production workaround, additional checkout, merge, or push was needed.
