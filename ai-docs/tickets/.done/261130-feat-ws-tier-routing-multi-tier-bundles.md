---
title: "티어 라우팅: 멀티티어 전역 번들 확장 및 컴팩트 매트릭스 UI (v0.55.0)"
related:
  261127-feat-ws-tier-routing-caller-target: sibling T3 v0.55.0 tier-routing feature sharing caller-harness sink semantics; same release, independent landing (13)
  261119-feat-ws-named-custom-tiers: prior art introducing single-slot named bundles in agent.tier_routing
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4e30e7073bff75a6
sage-review-completeness-reviewed: 1b5fb2ccf25d9e15
completed: 2026-11-30
---

# Tier Routing: Multi-Tier Global Bundles and Compact Matrix UI (`v0.55.0`)

## Background

Today `agent.tier_routing` (`agents-plugin-tool/internal/wsconfig/tier_routing.go`)
supports named custom bundles only as single-slot definitions
(`{harness, provider?, model, effort?}`), mapping every requested size to the
same concrete model. A stored Project routing value currently replaces the
Global value, including its bundles (`agents-plugin-tool/internal/wsconfig/tier_routing.go#L889-L913`).
Users who want reusable cross-project routing profiles
(for example, a `cost-saver` bundle mapping `small` and `medium` to cheaper
models across different harnesses while leaving `large` / `xlarge` on the
caller's own harness) cannot express per-size slots in a bundle and bind a
project pointer like `implement:* -> cost-saver:*` in one step.

In addition, as model catalogs grow across Claude, Codex, AgY, Werk, and Pi
(`pi-rpc`), the Tier Routing inspector needs a compact matrix overview/editor
and fuzzy-search model selection matching the `agents.tier` matrix editor.

## Decisions

- **Global-only multi-tier bundle schema (`(02)=a`, `(03)=a^` — T3 for `v0.55.0`):**
  - **Chosen:** Extend `agent.tier_routing` bundles — stored exclusively in
    Global config (`~/.ws/config.json`) — so a named bundle supports either:
    1. **Legacy single-slot mode:** `{harness, provider?, model, effort?}`
       (unchanged; every requested size resolves to that single slot).
    2. **Multi-tier mode:** per-size slot map over any non-empty subset of
       `small`, `medium`, `large`, `xlarge`, where each defined slot carries
       `{harness, provider?, model, effort?}` (with `provider` used for
       provider-scoped harnesses such as `werk`).
  - **Pointer syntax:** Route pointers may target `<bundle>` (bare legacy form,
    equivalent to `<bundle>:*`), `<bundle>:*` (size-preserving slot lookup), or
    `<bundle>:<size>` (pinned slot lookup, e.g. `cost-saver:medium`).
  - **Unmapped size sink (`(03)=a^`):** When a multi-tier bundle does not define
    a slot for the resolved size, resolution **always** sinks directly to the
    caller harness's default tier for that size (`caller.<requested-size>` ->
    `<callerHarness>.<requestedSize>` resolved via `agents.tier`). Bundles do
    not carry a separate configurable fallback/default model slot.
  - **Global-only ownership:** Bundles are defined and mutated only in Global
    scope. Project configs may point any role/group/custom/bare
    route at any Global bundle not shadowed by a same-named Project name
    (`(14)`, `(16)`; `agent.tier_routing` has no worktree or repo
    layer: `wsconfig.TierRoutingScope` admits only `project` and `global`, and
    `LoadTierRoutingScoped` never reads the repo file), but persisting a `bundles` definition in
    non-Global scope is rejected by config validation on write (legacy
    Project bundles stored by v0.54 stay readable, see `(10)`). In Project scope, the
    Settings UI displays Global bundles read-only with a one-click jump to
    Global settings.
  - **Rejected:**
    - Adding a configurable per-bundle `default` fallback model slot (owner
      `(03)=a^`: adds schema/UI surface with no value over deterministic
      `caller.<requested-size>` fallback).
    - Allowing project-scoped bundle definitions (causes cross-repo duplication
      and shadowing ambiguity).
    - Storing multi-tier bundles under a separate config key outside
      `agent.tier_routing` (fragments the routing graph and UI).
  - **Compatibility tier — T3 (explicit owner approval `(02)=a` for `v0.55.0`
    minor bump; DO NOT land in `v0.54.x` patch):**
    `0.54.x` binaries run `wsconfig.LoadTierGraph`
    (`agents-plugin-tool/internal/wsconfig/tier_routing.go`), whose `ParseTierRouting` rejects unknown `slots` fields in `TierBundle`.
    `parseTierTarget` treats `<bundle>:*` and `<bundle>:<size>` as node targets:
    node pointers fail unknown-node validation and bare routes reject node
    targets. The graph error blocks routed `agent.spawn` tokens and is reported
    in `agent.tiers` routing metadata (v0.54.0 and v0.54.1-canary.1:
    `agents-plugin-tool/internal/wsconfig/tier_routing.go#L122-L130`,
    `#L192-L206`, `#L227-L244`, `#L423-L435`, `#L652-L688`, `#L983-L992`;
    `agents-plugin-tool/internal/wsagent/agent_tools.go#L537-L545`). Therefore
    this feature must land on the `v0.55.0` minor boundary, the same minor that
    carries `261127-feat-ws-tier-routing-caller-target` (see `(13)`: same
    release, not a landing prerequisite).
- **Legacy Project bundles stay readable (`(10)`, announced):**
  - **Chosen:** `v0.54.0` shipped Project-stored `agent.tier_routing`
    (`2916787d`), so existing Project configs may already hold `bundles`. The
    v0.55.0 reader keeps them readable and resolvable; the Global-only rule is
    enforced on **writes**: a Project write may delete a legacy Project bundle
    but may not add or modify one. When a Project stores a routing value, the
    effective bundle set is Global bundles overlaid by any legacy Project
    bundles, a same-named legacy Project bundle shadowing the Global one, so
    every existing Project pointer resolves exactly as in v0.54. The Project
    Settings view lists legacy Project bundles read-only with a legacy marker
    and a delete action.
  - **Shadowing rules (`(14)`, technical):** A name always resolves to the
    loaded Project's legacy bundle when one exists; there is no syntax to
    reach a shadowed Global bundle (deleting the legacy Project bundle
    unshadows it). The Global view's `Refs` counts, delete guard, and rename
    rewrite cover only Project pointers that actually resolve to the Global
    bundle, never pointers resolving to a shadowing legacy Project bundle. A
    Global rename onto a name the loaded Project shadows is refused, so a
    rewritten pointer cannot silently switch to the Project bundle. Resolve
    shadowing by name in the effective set over an explicit `global:` target
    prefix - no new syntax, and existing v0.54 pointers keep their meaning.
  - Citation: `ai-docs/manuals/release-compatibility.md` Release Rules 3
    ("T4 never ships. Add migration in the new reader so old data remains
    readable"); the overlay of Global bundles into a stored Project value is the
    direct consequence of confirmed `(02)=a` Global-only ownership, narrowing
    `2916787d`'s wholesale Project replacement to routes only.
  - **Rejected:** Rejecting stored Project bundles at load (T4 read break);
    Global winning name collisions (silently re-routes existing Project
    pointers).
- **Direct bundle tokens (`(11)`, technical):**
  - **Chosen:** A direct `agent.spawn` / new-session token
    `<bundle>:<size>` resolves that bundle's pinned slot (unset slot → caller
    sink at that size) and ranks at the pinned size. A bare `<bundle>` or
    `<bundle>:*` direct token on a **multi-tier** bundle is refused with an
    error naming the `<bundle>:<size>` forms, because a direct token carries no
    requested size to preserve. A legacy single-slot bundle's bare direct token
    is unchanged (no size, ranks `xlarge`, per `261119-feat-ws-named-custom-tiers`
    Decision 1528). `agent.tiers` and the new-session picker list a multi-tier
    bundle as one `<bundle>:<size>` entry per **defined** slot. Bundle names
    and tier-node names share one namespace (a write rejects a collision
    within one scope; across scopes the Project name shadows, `(16)`), so
    `<name>:<size>` is unambiguous.
  - Pinned-size direct selection over defaulting a bare multi-tier token to
    `xlarge` - a guessed size would silently pick an arbitrary slot and inflate
    admission rank; listing only defined slots over all four - an undefined
    slot is identical to the plain caller tier already listed.
- **Global bundle rename, delete, and cross-Project references (`(12)`, technical):**
  - **Chosen:** The Global view's `Refs` count and delete guard count inbound
    references in Global scope plus the Project scope the dashboard currently
    has loaded (the two scopes its save path rereads, `0a74924b`). Delete stays
    refused while that count is non-zero (current `refused_delete` behavior).
    Rename rewrites references in both of those scopes in the same save.
    References in other Projects cannot be seen; a Project pointer to a missing
    Global bundle fails **only the tokens routed through it**, with an error
    naming the missing bundle, instead of failing the whole Project graph, and
    the Project view flags the dangling pointer.
  - Per-token failure over whole-graph failure - a Global edit would otherwise
    take down every routed spawn in an unrelated Project; over a silent caller
    sink - a missing bundle silently re-routing to the caller's default changes
    model and cost without notice. Uncertainty: the save path's ability to
    rewrite both scopes atomically is unverified; if it cannot, the rename
    rewrites Global and returns the Project references it left, which the
    Project view then flags as dangling. Either path satisfies Phase 1.
  - **Save vs load boundary (`(15)`, technical):** Every write (dashboard save
    and `config.tune`) rejects a new or changed pointer whose target names
    neither a tier node nor a bundle in the effective set. At load, a target
    in a **Project**-stored value that names neither (a node or bundle, since
    the two share one namespace per `(11)`) is a dangling reference: it fails
    only the tokens routed through it, with an error naming the missing
    target, and the rest of the graph stays usable. A Global-stored value
    keeps today's whole-graph validation (its own references are rewritten
    on rename and guarded on delete, so a dangling Global target is a hand
    edit). Treating every unknown Project target as dangling over guessing
    node-vs-bundle intent - the shared namespace makes the two
    indistinguishable once the name is gone. Mechanically: `TierGraph.validate`
    skips dangling targets in a Project-stored value, and `walk`'s bundle
    branch (which today reads `g.bundles[target.name]` unchecked) returns the
    per-token missing-target error.
- **Cross-scope failure isolation (`(16)`, technical):** A Global edit never
  fails an unrelated Project's own routes. A Project user node or legacy
  Project bundle shadows a same-named Global bundle (flagged in the Project
  view) instead of failing validation, because a Global write cannot see
  other Projects' node names. When the Global routing value fails to parse or
  validate, a Project that stores its own value keeps resolving its own
  routes; only tokens routed into Global bundles fail, carrying the Global
  error. A Global-stored hand-edited `bare` stays ignored by such a Project, as
  today (only Global bundles overlay, never Global routes). Shadow-and-flag
  over whole-graph rejection - it applies the `(12)` rationale to the overlay
  `(10)` introduces.
  - **Load error precedence (`(21)`, technical):** While the Global value is
    unreadable, the Global bundle set is unknown, so a Project target that is
    neither a Project node nor a legacy Project bundle reports the Global error
    (naming the target), never the `(15)` missing-target error; only once
    Global loads does an unmatched name count as dangling. An unknown size
    (`cost-saver:huge`) is a syntax error in the stored value, not a dangling
    reference: it keeps today's parse rejection of the whole stored value,
    because no other scope's edit can produce it. Isolation covers only damage
    another scope can cause; a hand-edited syntax error stays loud.
- **Pinned pointer to a legacy bundle (`(17)`, technical):** `<legacy>:<size>`
  is accepted, resolves to the single slot, and ranks at the pinned size (as
  a harness pin sets `Size` in `walk`). The Settings UI still offers only `*`
  for a legacy target (approved mockup disables the size selector). Accept
  over reject - a bundle switched from multi-tier to legacy keeps its pinned
  pointers resolving instead of turning them invalid.
- **Bare-bundle-name consumers (`(18)`, technical):** Every surface that lists
  or resolves bundles by bare name follows `(11)`: `Support.namedTiers`
  (`wsagent/support.go`, feeding the new-session picker's choice list),
  `Runner.agentRouting` (`wsagent/agent_tools.go`, feeding `agent.tiers`), and
  the companion tier selector (`wsagent/companion_tier.go`) offer one
  `<bundle>:<size>` option per defined slot of a multi-tier bundle and the
  bare name only for a legacy bundle. A stored companion value naming a bundle
  that became multi-tier fails resolution with the `(11)` error, the same path
  a deleted bundle takes today. `allowedDynamicTierCandidates`
  (`mcp/dynamic_tier_router.go`) inherits from `agent.tiers` and needs only a
  test. Per-slot options over excluding multi-tier bundles - excluding would
  make them silently vanish from the companion selector.
- **Write-side Global-only guard location (`(19)`, technical):** The
  add/modify-vs-delete guard on Project `bundles` compares the incoming value
  with the stored Project value inside the shared `wsconfig` structured write
  path (the locked read-modify-write every writer uses), so both config
  writers inherit it: MCP `config.tune` (dispatched in
  `mcp/server_dispatch.go`) and dashboard `POST /api/config/set`
  (`handleConfigMutation`, routed in `wsdashboard/daemon_http.go`, handled via
  `wsdashboard/config_routes.go`). There is no MCP `config.set` tool, and no
  new writer API is introduced. Dashboard `POST /api/config/propose`
  (`wsdashboard/config_proposals.go`) is not a writer: it validates every
  operation against `repo` scope and mails the proposal to the lead without
  writing config, so its contract here is only that a repo-scope
  `agent.tier_routing` operation is refused at that validation, before
  delivery (`agent.tier_routing` has no repo layer). One chokepoint over
  per-writer checks - `ValidateTierRoutingScope` has no prior value, and a
  per-writer copy would drift.
- **Mockup fidelity scope (`(20)`, technical):** The legacy-Project-bundle
  listing, shadow flag, and dangling-pointer flag have no state in the approved
  mockup; they follow `ai-docs/manuals/dashboard-style.md` tokens and existing
  tier-routing styling and are excluded from the side-by-side fidelity
  comparison, which covers the mockup's states only.
- **Caller sink without the caller-target keyword (`(13)`, technical):**
  - **Chosen:** The unmapped-size sink uses the resolver's existing
    caller-harness fallthrough (`TierGraph.Resolve` / `walk` already take
    `callerHarness` and emit a `caller` hop with `CallerFallthrough`), so this
    ticket does not require `261127-feat-ws-tier-routing-caller-target` to land
    first. Both ship in `v0.55.0`; whichever lands second reconciles the
    `caller_sink` trace step and the `caller.<size>` display text with the
    other's caller terminal card and edges.
  - Independent landing over a hard prerequisite - the sink needs only the
    caller harness, which the resolver already has; gating would idle this
    ticket behind an unrelated parser change.
- **Compact Matrix UI and Fuzzy-Search Model Combobox (`(09)=ok`):**
  - **Chosen:** Implement the Tier Routing UI following the approved interactive
    mockup at
    `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`
    (with sibling `styles.css`, `app.js`, `mock-api.js`):
    - Compact DAG with 1-line terminal palette rows (`claude`, `codex`, `agy`,
      `werk`, `pi-rpc`, and global bundles).
    - Scannable 6-column **Global Bundles Matrix** table (`Bundle | S | M | L | XL | Refs`)
      directly below the DAG showing harness chips (`Cl`, `Cx`, `Ag`, `Wk`, `Pi`),
      amber `· caller` sink cells for unset slots, and a 4-column spanning badge
      for legacy single-slot bundles.
    - Dense 4-row inline matrix editor (`Tier | Harness | Model (inline Werk provider) | Effort | Action`)
      where active rows fit on one line with `×` reset-to-caller, and unset rows
      span columns 2–4 with `→ Caller default (caller.<size>)` + `+ Assign`.
    - Compact 4-column (`S | M | L | XL`) Live Resolution Preview strip.
    - **Selector controls (`(09)` owner directive):** Harness, tier/size, and
      effort controls stay standard dropdowns, while **model selection MUST use
      the existing fuzzy-search combobox (`dashboard-settings-combobox.js`,
      matching the `agents.tier` matrix editor)** to stay ergonomic as model
      counts grow across all harnesses.
  - **Rejected:**
    - Stacked per-slot form cards (v1 mockup rejected by owner as too tall and
      visually noisy compared to a compact matrix).
    - Plain `<select>` dropdown for model selection (owner `(09)` directive:
      unusable as per-harness model lists grow).

## Constraints

- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - T3 minor-bump boundary (`v0.55.0` only; never cherry-pick or merge into
    `v0.54.x` patch releases).
- **Dashboard settings catalog & i18n (`ai-docs/manuals/config-settings-ui.md`):**
  - Add all new `js.settings.tier_routing.*` strings across every locale table
    under `agents-plugin-tool/internal/wsi18n/tables/` (`en.json`, `ko.json`,
    etc.), keep manifest/catalog parity, and pass
    `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
- **Visual design & mockup fidelity (`ai-docs/manuals/dashboard-style.md`):**
  - Follow Werkschaft's borderless Material tonal surface tokens and existing
    `dashboard-settings-tiers*.css` structure.
  - Approved visual reference:
    `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`.
    Phase 2 verification MUST capture rendered Chromium screenshots and compare
    them side-by-side against the approved mockup.
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - Keep all validation error messages, trace descriptions, and UI strings
    downstream-generic with zero devenv-only references.
- **Performance & Frontend (`ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-typescript.md`):**
  - Keep interactive preview and graph projection off unnecessary file I/O, keep
    DOM updates minimal, and follow TypeScript build rules if touching TS
    modules.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin/config-manifest.json, agents-plugin/agy-config-manifest.json, agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 2916787d (2026-11-29, commit): "agent.tier_routing may now be stored in the project layer (wsconfig.TierRoutingScope, Rule.ProjectStored); a project value replaces the global one wholesale and packaged defaults overlay both." — bearing: narrowed by `(10)` (wholesale replacement now covers routes; Global bundles overlay a stored Project value, legacy Project bundles shadow)
- 12af1fbf (2026-11-29, commit): "T0 hide retired legacy pi in agent.tier_routing UI while preserving existing stored pi -> werk routes and bundles without corruption" — bearing: constrains
- 0a74924b (2026-11-29, commit): "save() rereads both scopes (own fresh, other non-fresh) so the inheriting Project view and the Global override note never show a stale base" — bearing: constrains
- 261119-feat-ws-named-custom-tiers (2026-11-22, 7b4b8101): "Rank(): resolved size after pinning; a bare bundle name has no size and ranks xlarge (Decision 1528)." — bearing: constrains
- 261127-feat-ws-tier-routing-caller-target (2026-11-27, Decisions): "Capture in `todo/` now for the `0.54.0` cycle after `v0.53.2` ships." — bearing: superseded in practice (it did not land in `0.54.x`; both tickets target `v0.55.0`, independent landing per `(13)`)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Tier graph, binding, dashboard API, Settings assets and locale tables |
| scope.surface | public-interface | Shared agent.tier_routing config, routed agent tools, and dashboard GET and preview responses |
| scope.new_public_symbol | unknown | The phase extends TierBundle and the wire fields but specifies no Go name for a slot type |
| scope.new_type_contract | yes | TierBundle gains the slots payload and routing gains bundle-target syntax and caller_sink trace |
| scope.test_surface | existing | wsconfig/tier_routing_test.go, wsagent/agent_tier_routing_test.go, mcp/dashboard_tier_routing_test.go, wsdashboard/config_tier_routing_test.go and TestTierRoutingUIBrowser |
| complexity.reuse_points | confirmed | TierGraph.Resolve and walk, TierBindingResolver.Routed, dashboardTierRoutingScopedView, and WsSettingsCombobox used by dashboard-settings-tier-matrix.js |
| complexity.side_effect_risk | high | Global writes can invalidate Project references and existing Project configs can contain bundles |
| risk.correctness | high | Size pinning, caller fallback and legacy bundle resolution must agree across spawn and preview |
| risk.fit | high | Global bundle inheritance changes current Project replacement and requires consistent scope validation across writers and readers |
| risk.test | high | Existing tests cover the previous contract; cross-scope data, five caller harnesses and real-browser interactions need coverage |
| risk.security_or_contract | high | Persisted slots and new targets break old graph readers, and routed sizes are used for worker authority checks |

## Phases

### Phase 1: Backend Schema, Validation, Resolver & Graph API (`wsconfig`, `wsagent`, `mcp`)

1. **Multi-tier bundle schema & parser (`internal/wsconfig/tier_routing.go`):**
   - Extend `TierBundle` JSON/config decoding and validation to accept both
     legacy single-slot bundles (`{harness, provider?, model, effort?}`) and
     multi-tier per-size bundles (`slots` mapping any non-empty subset of
     `small`, `medium`, `large`, `xlarge` to `{harness, provider?, model, effort?}`),
     rejecting mixed/ambiguous shapes or unknown size keys cleanly.
   - Extend `parseTierTarget` and `TierGraph.validate` to support `<bundle>`,
     `<bundle>:*`, and `<bundle>:<size>` pointer targets. Every write rejects a
     new or changed target naming neither a node nor a bundle in the effective
     set, or an unknown size; at load, an unknown target **name** in a
     Project-stored value is a dangling reference (per-token failure, below),
     while a Global-stored value keeps whole-graph validation (`(15)`). An
     unknown **size** stays a parse error rejecting the whole stored value, and
     while Global is unreadable an unmatched Project target reports the Global
     error (`(21)`). `ParseTierRouting` cannot tell
     a node from a bundle (a Project's bundles live in Global), so move the
     node-kind refusal for `bare` targets out of `ParseTierRouting` into graph
     validation (`validateBare` / `resolveBare`). Accept `<legacy>:<size>`
     (single slot, ranks at the pinned size, `(17)`).
   - Enforce global-only bundle ownership on writes (`(10)`): a non-Global
     config write may delete a legacy Project bundle but not add or modify
     one, while Project pointers may reference Global bundles. Implement the
     guard once in the shared `wsconfig` structured write path, comparing
     against the stored Project value, so both writers - MCP `config.tune` and
     dashboard `POST /api/config/set` - inherit it; `POST /api/config/propose`
     writes nothing and refuses a repo-scope `agent.tier_routing` operation at
     validation, before delivery (`(19)`). Loading keeps
     legacy Project bundles readable: the effective bundle set of a stored
     Project value is Global bundles overlaid by legacy Project bundles
     (Project shadows a same-named Global bundle, with no syntax reaching the
     shadowed Global bundle, `(14)`).
   - Bundle and tier-node names share one namespace; a write rejects a
     collision within one scope so `<name>:<size>` is unambiguous (`(11)`).
     Across scopes, a Project node or legacy Project bundle shadows a
     same-named Global bundle and is flagged, not rejected; a Global value
     that fails to parse or validate fails only a Project's bundle-routed
     tokens, never its own routes (`(16)`).
2. **Resolution & caller-harness sink (`wsconfig` / `wsagent` / `mcp`):**
   - Resolve `<bundle>` and `<bundle>:*` against the requested size's slot (or
     the single slot for legacy bundles), and `<bundle>:<size>` against the
     pinned slot.
   - When the looked-up slot is unset in a multi-tier bundle, sink to
     `<callerHarness>.<requestedSize>` (or `<callerHarness>.<pinnedSize>` if
     pinned) via the caller harness's `agents.tier` resolution chain, recording
     an explicit `caller_sink` trace step so `config.resolve_agent` and
     dashboard preview make the fallback transparent. Build the sink on the
     existing `callerHarness` fallthrough in `TierGraph.Resolve` / `walk`
     (`(13)`), not on `caller.*` target syntax.
   - Direct tokens (`(11)`): `agent.spawn` / new-session `<bundle>:<size>`
     resolves the pinned slot (or its caller sink) and ranks at that size; a
     bare `<bundle>` or `<bundle>:*` direct token on a multi-tier bundle is
     refused with an error naming the `<bundle>:<size>` forms; a legacy
     bundle's bare token is unchanged (no size, ranks `xlarge`). `agent.tiers`
     and the new-session picker's choice list (served to
     `wsdashboard/assets/dashboard-new-session.js`) list a multi-tier bundle as
     one `<bundle>:<size>` entry per defined slot and never offer its bare name;
     so does the companion tier selector (`wsagent/companion_tier.go`), where a
     stored bare name of a now-multi-tier bundle fails resolution like a
     deleted bundle (`(18)`).
   - A Project-stored target naming a node or bundle that no longer exists
     (typically a deleted or renamed Global bundle) fails only the tokens
     routed through it, with an error naming the missing target; the rest of
     the Project graph stays usable (`(12)`, `(15)`).
   - Preserve cycle detection and hop-limit checks. Add reference-updating bundle
     renames across both legacy and multi-tier bundle pointers, rewriting
     references in Global scope and in the Project scope the dashboard has
     loaded in the same save, or, if the save path cannot write both scopes,
     rewriting Global and returning the Project references it left (`(12)`).
     References that resolve to a shadowing legacy Project bundle are neither
     counted nor rewritten, and a rename onto a name the loaded Project shadows
     is refused (`(14)`; the current inspector adds, edits, and
     deletes bundles in
     `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-inspector.js#L281-L289`
     and refuses delete while inbound references exist).
3. **Dashboard Tier Routing API projection (`internal/mcp/dashboard_tier_routing.go`, `internal/wsdashboard/config_routes.go`):**
   - Project multi-tier bundle mode, per-size slot payloads, inbound reference
     counts (Global scope plus the loaded Project scope, `(12)`), legacy
     Project bundles with a legacy marker (`(10)`), dangling Project pointers
     to missing Global bundles, global-only scope metadata (read-only indicator in Project scope),
     and 4-size (`small..xlarge`) preview resolution results (including
     `caller_sink` state and resolved harness/provider/model/effort) via
     `/api/config/tier-routing` and `/api/config/tier-routing/preview`.
4. **Verification:**
   - Unit tests in `internal/wsconfig/`, `internal/wsagent/`, `internal/mcp/`,
     and `internal/wsdashboard/` covering legacy single-slot round-trip parity,
     partial multi-tier bundles, `<bundle>:*` vs `<bundle>:<size>`,
     `caller.<size>` sink across all 5 harnesses (`claude`, `codex`, `agy`,
     `werk`, `pi-rpc`), project-scope bundle write rejection, a v0.54-shaped
     Project config with legacy bundles loading and resolving unchanged
     (including a name shadowing a Global bundle), direct `<bundle>:<size>`
     tokens and their rank, refusal of a bare multi-tier direct token,
     `agent.tiers` and new-session choice listings (one entry per defined slot,
     no bare multi-tier name), bundle/node name collision rejection, write-time
     rejection of an unknown target, a dangling Project target failing only its
     own tokens while a Global-stored unknown target still fails the graph,
     rename reference rewriting across Global and the loaded Project scope (or,
     on the fallback path, the returned list of Project references left),
     shadowed references excluded from Refs/rename and a rename onto a shadowed
     name refused, a Project node shadowing a same-named Global bundle without
     failing, a broken Global value leaving a Project's own routes resolvable
     while an unmatched Project target reports the Global error, a Project
     `<bundle>:<unknown-size>` target rejecting the stored value at parse,
     a `bare` route pointing at `<bundle>:*`, `<legacy>:<size>` resolution and
     rank, companion tier options and a stored bare multi-tier companion value,
     `allowedDynamicTierCandidates` admitting `<bundle>:<size>`, the Project
     bundle write guard (add/modify refused, delete allowed) through MCP
     `config.tune` and through dashboard `POST /api/config/set`,
     `POST /api/config/propose` rejecting a repo-scope `agent.tier_routing`
     operation before delivery (no proposal mailed),
     cycle/hop-limit safety, and API preview payloads.

### Result (e8ed3356f) - 2026-11-30

- Implemented the v0.55.0 T3 bundle schema, legacy round trips, sized
  pointers and direct tokens, and explicit `caller_sink` traces. Project
  routes can use Global bundles and keep resolving their own names when
  Global routing is invalid. Unmatched Project names fail per token.
- The shared structured writer guards legacy Project bundles. Both
  `config.tune` and dashboard `POST /api/config/set` reject additions and
  changes and allow deletion. The registered proposal endpoint,
  `POST /api/config/proposal`, rejects the repo-scope operation before
  mailbox delivery.
- Dashboard GET and preview expose `global_bundles`, read-only and shadow
  metadata, dangling edges, reference counts, and four resolved sizes per
  bundle. For a Global rename, send `bundle_rename: {from, to}` with the
  revision and draft still keyed by `from` to `POST /api/config/set`. The
  save rewrites Global references and reports surviving references in
  `project_references_left`. Global set and reset guard deletions against
  loaded Project references. Project routing saves hold the Global lock
  through publication so these checks cannot race a Project write.
- Verification passed: targeted Go tests for routing, bundle consumers,
  companion and dynamic tiers, config resolution and proposals across
  `wsconfig`, `wsconfigservice`, `wsagent`, `mcp`, and `wsdashboard`;
  `GOOS=windows go vet` for those packages and `wsi18n`; package asset
  parity; and `git diff --check`. Lite review found two Critical and one
  Important issue. The reset guard, lock ordering, and production
  dashboard validation coverage were fixed and verified in `e8ed3356f`.

### Phase 2: Compact Matrix Settings UI, Fuzzy-Search Model Combobox & Translations (`wsdashboard`, `wsi18n`)

*Depends on Phase 1 backend schema and `/api/config/tier-routing` API contract.*

1. **Global Bundles Matrix & Compact DAG (`dashboard-settings-tiers*.js`, `dashboard-settings-tiers*.css`):**
   - Render the 6-column Global Bundles Matrix (`Bundle | S | M | L | XL | Refs`)
     below the DAG with harness chips (`Cl`, `Cx`, `Ag`, `Wk`, `Pi`), amber
     `· caller` sink cells, and 4-column spanning badges for legacy single-slot
     bundles.
   - In Project scope, render the Global Bundles Matrix read-only with a
     one-click `Edit in Global ↗` navigation action while allowing Project
     pointers to target any global bundle not shadowed by a same-named Project
     name (`*` or pinned `<size>`; a shadowed name resolves to the Project
     entry, `(14)`, `(16)`). List any
     legacy Project bundles read-only with a legacy marker and a delete action
     (`(10)`), flag Project names shadowing a Global bundle (`(14)`, `(16)`),
     and flag Project pointers to missing Global bundles (`(12)`). These
     states follow dashboard-style tokens (`(20)`).
   - Keep DAG terminal palette rows compact (1-line) with `pi-rpc` always
     visible alongside `claude`, `codex`, `agy`, `werk`, and global bundles.
2. **Dense 4-Row Inline Bundle Editor & Fuzzy Model Combobox:**
   - Implement the 4-row inline matrix editor (`Tier | Harness | Model | Effort | Action`)
     with inline Werk provider selector, `×` reset-to-caller on active rows, and
     spanned `→ Caller default (caller.<size>)` + `+ Assign` on unset rows, plus
     a mode switch between multi-tier and legacy single-slot bundles.
   - Wire every bundle slot's **Model** input to the existing fuzzy-search
     combobox (`dashboard-settings-combobox.js`, populated from the selected
     harness's model catalog), while keeping Harness, Tier/Size, and Effort as
     standard dropdowns.
   - Render the compact 4-column (`S | M | L | XL`) Live Resolution Preview
     strip in the inspector.
3. **Translations (`internal/wsi18n/tables/`):**
   - Add all new `js.settings.tier_routing.*` keys to `en.json`, `ko.json`, and
     any other locale tables, verifying parity with `wsi18n` and `wspackage`
     tests and `generate-package-assets.py --check`.
4. **Verification:**
   - JS unit/model tests (`TestTierRoutingModel`, `TestTierRoutingUI`, and
     `wsdashboard/new-session.test.js` asserting the picker offers each defined
     `<bundle>:<size>` slot and no bare multi-tier bundle name),
     real Chromium Playwright tests (`TestTierRoutingUIBrowser`) verifying the
     Global Bundles Matrix, 4-row inline editor, fuzzy-search model combobox
     filtering/selection, `caller.<size>` sink preview, project-scope read-only
     guard, legacy Project bundle listing, shadow and dangling-pointer flags,
     and side-by-side visual capture comparison of the mockup's states against
     `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`
     (the legacy-listing and flag states are outside the mockup and excluded
     from the comparison, `(20)`),
     plus `GOOS=windows go vet ./internal/wsconfig/... ./internal/wsagent/... ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsi18n/...`.

### Result (09411be3c) - 2026-11-30

- Added the Global Bundles matrix and compact terminal palette. Project
  pointers use the effective namespace, with a read-only Global matrix, a
  Global edit jump, a removable legacy Project listing, and shadow and
  dangling-target indicators.
- Added the four-row editor, legacy mode, inline Werk provider, and
  four-size preview. Editable Model fields use the shared fuzzy combobox.
  The new-bundle draft starts with all four slots unset and requires at
  least one assignment. Added 22 strings across all 11 locales.
- Global rename submits the revision and source-keyed draft with
  `bundle_rename`, and reports any Project references left. The lite review
  identified a stale-revision overwrite risk, a legacy persistence coverage
  gap, and missing visual evidence. Fixed the first two in `75c55eab7`.
  The Chromium test retries a stale rename twice and verifies the other
  writer's edit survives, then renames after discarding the stale draft.
- Tier Routing and Settings combobox Chromium, model and UI tests, all 19
  new-session picker tests, `wsi18n`, `wspackage`, Windows cross-vet, asset
  parity, and `git diff --check` passed. The full dashboard Node run had
  the same 20 failures as `3e51fa36e` and no new failures. The full Go
  Settings run reproduced the baseline failures in
  `TestSettingsAndEmptyRootBrowser` and `TestSettingsProductionBrowser`.
- Compared five Chromium captures in
  `/tmp/ws-tier-routing-implementation/comparison.html` against the approved
  `ai-docs/assets/mockups/261130/tier-routing-multi-tier-bundles/index.html`.
  Matrix, multi-tier, legacy, new-bundle, and Project read-only states
  have the requested layouts. Exact visual comparison differs: the live
  Settings frame is narrower and its real graph has more nodes, it uses
  the shared fuzzy control, and the mockup preassigns Small in new bundles.
  The legacy Project listing and shadow and dangling flags follow the
  dashboard styling and are excluded from mockup comparison under (20).
