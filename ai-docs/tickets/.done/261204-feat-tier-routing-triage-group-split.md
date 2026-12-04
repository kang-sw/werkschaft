---
title: "깊이 1 역할 그룹 triage 신설 및 explore 내 판단·분류 롤 분리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 392f3b1cc557e4fd
sage-review-completeness-reviewed: 392f3b1cc557e4fd
completed: 2026-12-04
---

# Split the Judgment/Triage Roles out of `explore` into a New `triage` Tier Group

## Background

`agent.tier_routing` routes every packaged playbook role through one of six
Depth-1 built-in groups (`wsconfig.TierGroups`,
`agents-plugin-tool/internal/wsconfig/tier_routing.go:51`). The `explore` group
currently holds five roles of two different kinds
(`agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`,
`shippedTierRoleInventory`):

- cheap, fast fact-finding: `playbook-explore` (small), `reference-discovery`
  (small);
- mid-tier judgment and triage: `ticket-selector` (small),
  `ticket-batch-selector` (medium), `ticket-classifier` (medium).

Because they share one group, a user who points `explore` at a cheap, fast
model also moves the judgment roles that pick and classify tickets, and cannot
route those separately from heavy `L` orchestration (`orchestrate`). The owner
decided to split the three judgment/triage roles into a new seventh built-in
group named `triage`.

The previous split (three groups to six, owner `(2060)=c`, landed without a
ticket in commits `1bb17db20`, `58adedf24`, `084da0b36`, and `d02ab7bf1`,
merged `e8f9e2006`) is the template.
It touched `TierGroups`, the playbook `tier-parent:` frontmatter, the
regenerated `rsrc/manifest.json`, the `config.list` description, and the
inventory pins (`1bb17db20`). It then added two compatibility guards in
`agents-plugin-tool/internal/wsconfig/tier_routing_compat.go`: a heal for
packaged parent edges that break cycle or hop-limit validation on legacy
chains (`58adedf24`), and a load path for stored bundles that already carry a
new group's name (`084da0b36`). This ticket adds one group through the same
machinery. It also fixes two surfaces the earlier split left stale: the
release-compatibility scenario sheet has no row for group additions, and the
onboarding routing tutorial still shows the original three groups.

## Decisions

- **(2126)=a: split the judgment/triage roles into their own Depth-1 group.**
  `ticket-selector`, `ticket-batch-selector`, and `ticket-classifier` leave
  `explore` for a new seventh built-in group, so cheap fact-finding
  (`explore`: `playbook-explore`, `reference-discovery`), mid-tier
  judgment/triage, and heavy `L` orchestration (`orchestrate`) route
  independently. Rejected: keeping the five roles in `explore` (the coupling
  this ticket exists to remove).
- **(2127)=a: everything else in the group layout stays as is, plus two
  companion updates.** The other five groups (`implement`, `orchestrate`,
  `review`, `critique`, `design`) and their members are unchanged. So are the
  three unparented internal roles (`compaction-summary`,
  `worker-supervisor-triage`, `worker-supervisor-alert`), which keep caller
  fallthrough with no `tier-parent:`. This ticket includes two companion
  updates:
  1. a scenario row in `ai-docs/manuals/release-compatibility.md` for
     tier-role, tier-parent, and Depth-1 group additions or reparenting;
  2. an accurate seven-group rewrite of the stale onboarding routing tutorial
     (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-routing.js`,
     `SCENARIOS`). It currently shows only `explore`, `implement`, and
     `review`, with a nonexistent `explore -> @lead` default.
  Rejected: a broader regrouping of the other groups.
- **(2128)=a: the new group's slug is `triage`.** It is a single word like the
  other six. It collides with none of the reserved tier spellings
  (`legacyTierSpellings`, `tier_routing.go:58`) and with no packaged role
  name. `worker-supervisor-triage` is a different, hyphenated slug, and node
  names match exactly.
- **(2129)=a: default sizes are unchanged.** `ticket-selector` stays
  `tier: small`; `ticket-batch-selector` and `ticket-classifier` stay
  `tier: medium`. Only `tier-parent:` changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Single source of truth.** `wsconfig.TierGroups` is the one group list.
  `ParsePlaybookSpec` (`agents-plugin-tool/internal/wsagent/playbook_spec.go:41,56`),
  graph seeding (`tier_routing.go:372`), the dashboard graph
  (`dashboard-settings-tiers-graph.js`, `-model.js`, which are data-driven over
  node `kind`), and the `mcp/tier_groups_packaged_test.go` loop all read it.
  Order: `explore, triage, implement, orchestrate, review, critique, design`
  (cheap to heavy, with `triage` next to its source group). No second list may
  be introduced. The only hand-maintained copies are the prose lists named in
  Phase 1.
- **Compatibility, release-compatibility tiers.** The target verdict is T1,
  as in the six-group split (`1bb17db20` AI Context):
  - A stored value that overrides `explore` no longer moves the three triage
    roles: they fall through to the caller's bare size unless `triage` is
    overridden. This is the per-group independence decision (2126) asks for,
    the same verdict the predecessor recorded (`d02ab7bf1`: "the per-group
    independence the decision specifies, not a regression to repair in
    code"). No stored value is rewritten or migrated.
  - A stored user node named `triage` now overlays the built-in group
    (`newTierGraph`, `tier_routing.go:387-397`: a stored entry whose name is a
    built-in node overlays it instead of defining a user node), and the
    dashboard shows it as a group.
  - A stored **bundle** named `triage` must keep loading (T4 guard). Without
    registration, `reserved("triage")` (`tier_routing.go:432-439`) reports "a
    built-in node", `validateBundleName` refuses, and the whole graph turns
    invalid for role and bundle tokens. That is a new binary refusing valid
    old stored config, which is T4. `triage` therefore joins
    `tierGroupsAfterBundles` (`tier_routing_compat.go:18`). Packaged parent
    edges keep selecting the group node, and stored pointers keep selecting
    the bundle (`targetsBundle`, `tier_routing_compat.go:117-126`).
  - A stored user node named `triage` whose chain cycles through, or overruns
    the 8-hop limit (`TierRoutingMaxHops`, `tier_routing.go:44`) once, the new
    packaged `ticket-selector`/`ticket-batch-selector`/`ticket-classifier ->
    triage:*` edges are added must keep loading. `legacyTierGroupParent`
    (`tier_routing_compat.go:41`) gains `triage: "explore"`, and
    `healLegacyGroupParents` (`tier_routing_compat.go:79-102`) then rewrites
    only an unoverridden packaged edge that breaks validation: to `explore:*`
    when that holds, else to caller fallthrough. A stored `"*"` on the role
    stays authored and keeps refusing.
  - The map stays keyed by group: all three roles had the same pre-split
    parent (`explore`). A per-role map would change nothing for this split.
    The group-keyed shape already covers the edge cases (`legacy == name`
    guard, a legacy parent that also breaks, a user `explore` node). It needs
    no structural change, only new tests.
  - An older binary reading a value written by the new binary treats a stored
    `triage` node as a user node. Its own packaged triage roles still route
    through `explore`, so it shows the value and keeps it intact on save
    (T1). A new caller passing `<stem>:triage[:<size>]` to an older daemon is
    refused by that daemon's `ParsePlaybookSpec`. No shipped playbook or skill
    passes an explicit `:triage` group (verified: no
    `ticket-(selector|batch-selector|classifier):<group>` spec exists outside
    tests).
  - A stored legacy `agent.tier_aliases` entry named after the new group
    changes meaning, but it does not break loading. The walk applies an
    alias named `<node>:<size>` at that node
    (`Collisions`, `tier_routing.go:974-990`; walk order per
    261119-feat-ws-named-custom-tiers). So an alias `triage:small`, which
    used to be only a token, now takes precedence when the built-in `triage`
    group resolves at that size, and the three triage roles route through
    it. A plain alias `triage` now reports the
    `shares node triage's name` collision warning. Both behaviors are
    warnings only: aliases keep exact-name precedence by design, so there is
    no code change, and the case is recorded as part of the forward T1
    verdict and in row 36.
- **No auto-migration of `explore` overrides into `triage`.** This matches
  the predecessor, which migrated no `implement` or `review` override into
  the new groups. A user who wants the old coupling sets `triage` to
  `explore:*`.
- **File size.** `wsconfig/tier_routing.go` is already 43,390 B, over the
  40,960 B cap (`.gitattributes` size guard). The predecessor shortened the
  `TierGroups` comment so the file shrank (`1bb17db20` AI Context). This
  change must also leave the file no larger than it is now: put new
  explanatory text in `tier_routing_compat.go`, not `tier_routing.go`.
  Every other touched Go, JS, CSS, and test file stays under 40,960 B.
- **Shipped surface** (`ai-docs/manuals/shipped-surface-boundary.md`).
  Several changed strings ship downstream: the three playbook frontmatters,
  the MCP tool descriptions (`toolsot/*.d.ts` to `tools_generated.go`), and
  the `config.list` description. They must stay project-neutral, with no
  devenv-internal names, ticket stems, or decision IDs.
- **wsflow mirroring** (`ai-docs/manuals/wsflow-mirroring.md`). The
  playbooks are canonical under `agents-plugin-wsflow/rsrc/`, and
  `rsrc/manifest.json` must be regenerated in the same commit
  (`wsrsrc/manifest_shipped_test.go`: `TestShippedManifestUpToDate`;
  regenerate with `WS_REGEN_MANIFEST=1` on `TestRegenerateShippedManifest`).
- **MCP schema SOT** (`ai-docs/manuals/ws-mcp.md:21-26`). Group lists in tool
  argument descriptions live in `agents-plugin-tool/internal/mcp/toolsot/*.d.ts`.
  `tools_generated.go` is compiled from them by `agents-plugin-tool/cmd/ws-toolgen`
  (`-in`/`-out`, `-check` for freshness) and must not be hand-edited.
  `internal/mcp/testdata/tools_golden.json` is the hand-maintained wire golden
  (`TestToolsGoldenParity`, tool count 159 unchanged).
- **Frontend** (`ai-docs/manuals/frontend-typescript.md:14-17`).
  `dashboard-onboarding-routing.js` is an existing classic `.js` asset: edit
  it in place, do not convert it to TypeScript. Follow
  `ai-docs/manuals/dashboard-style.md` for any styling. The existing
  `.wob-rt-scenarios` row already wraps (`dashboard-onboarding-hub.css:76`),
  so no CSS change is expected.
- **i18n.** Each new or changed `js.onboarding.routing.sc.*` key is written
  in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
  Translations are real, not English copies, and each table keeps its key
  order and has no duplicate keys (`TestLocaleTablesHaveNoDuplicateKeys`).
- **Testing** (`ai-docs/manuals/testing.md`, `performance.md`). New tests are
  deterministic graph and parse assertions with no timers or sleeps. No
  storage, I/O, or process behavior changes, so `performance.md` has no
  measurement obligation.
- **Out of scope.** The trace-highlight misclassification recorded in
  `084da0b36` was fixed in `6ede3c1a2`: `decode()` uses the source node's
  described edge to distinguish a group from a same-named legacy bundle,
  and `litFor()` supplies that edge
  (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-model.js#L35-L47,
  agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-model.js#L309-L328).
  No further trace-highlight change is planned here.

## Prior Decisions

- 6ede3c1a2 (2026-12-03, commit): "decode() takes the source node's described edge so a group:size hop is a node unless that edge selects the same-named legacy bundle; litFor passes it." — bearing: constrains
- 261127-feat-ws-tier-routing-caller-target (2026-12-01, commit): "Keep implicit caller fallthrough separate from explicit @caller and @lead terminal IDs, wires, chips and route hops." — bearing: constrains
- 261119-feat-ws-named-custom-tiers (2026-11-22, commit): "At each walked node: alias named <node>:<size>, then the exact-size pointer, then '*', else implicit fallthrough to the bare size then the caller slot." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsconfig, wsagent, wsrsrc, mcp, dashboard assets/tests, 11 locale tables, three packaged playbooks, manifest.json, and release-compatibility.md. |
| scope.surface | cross-module | TierGroups feeds ParsePlaybookSpec and packaged graph construction; MCP descriptions and dashboard tutorial expose the group vocabulary. |
| scope.new_public_symbol | no | Existing TierGroups gains a value; no new exported Go symbol or MCP tool is planned. |
| scope.new_type_contract | yes | Accepted playbook spec group vocabulary gains triage in ParsePlaybookSpec; packaged tier-parent declarations gain triage:*. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/tier_routing_groups_test.go, tier_routing_compat_test.go; internal/mcp/tier_groups_packaged_test.go; internal/wsdashboard/testdata/onboarding.test.cjs and onboarding.browser.cjs. |
| complexity.reuse_points | confirmed | Read TierGroups seeding, ParsePlaybookSpec, tierGroupsAfterBundles, legacyTierGroupParent, healLegacyGroupParents, targetsBundle, and onboarding SCENARIOS. |
| complexity.side_effect_risk | moderate | Reparenting changes effective harness/model selection for three roles when explore is overridden. |
| risk.correctness | high | New built-in names can invalidate legacy bundle, cycle, or eight-hop configurations unless both compatibility registrations and packaged-edge precedence hold. |
| risk.fit | moderate | Seven-group tutorial and all 11 translations must describe caller fallthrough consistently with the graph and settled split. |
| risk.test | moderate | Existing fixtures pin six groups and explore traces; legacy collision, cycle, hop-limit and browser scenarios need coordinated updates. |
| risk.security_or_contract | high | Stored routing readability and older-daemon spec refusal cross version boundaries; Constraints require T1 and guards against T4. |

## Phases

### Phase 1: `triage` group, reparented roles, compat registration, prose lists, onboarding tutorial, and compatibility row

Single phase: the group list, the frontmatter, the compat maps, and the pins
must land together or the packaged-inventory tests fail.

1. **Group and compat (Go, `agents-plugin-tool/internal/wsconfig/`).**
   - `tier_routing.go`: `TierGroups = []string{"explore", "triage", "implement", "orchestrate", "review", "critique", "design"}`.
     No net growth of the file (see Constraints). The new entry adds about
     10 B. Offset it by trimming the two-line `TierGroups` doc comment
     (`tier_routing.go:49-50`), as the predecessor did, or another nearby
     comment, without losing the fact that every group falls through to the
     caller.
   - `tier_routing_compat.go`: add `"triage": true` to
     `tierGroupsAfterBundles` and `"triage": "explore"` to
     `legacyTierGroupParent`. Update the `tierGroupsAfterBundles` doc comment:
     it lists the groups whose bundles keep loading
     (orchestrate/critique/design/triage) and the original groups that keep
     refusing (explore/implement/review). Update the
     `legacyTierGroupParent` comment if it names groups.
2. **Playbook frontmatter (`agents-plugin-wsflow/rsrc/`).** Change
   `tier-parent: explore:*` to `tier-parent: triage:*` in
   `ticket-selector/ticket-selector.md` (keep `tier: small`),
   `ticket-batch-selector/ticket-batch-selector.md` (keep `tier: medium`), and
   `ticket-classifier/ticket-classifier.md` (keep `tier: medium`). Then
   regenerate `agents-plugin-wsflow/rsrc/manifest.json`.
3. **Prose group lists.** Insert `triage` after `explore` in every
   hand-written group enumeration:
   - `agents-plugin-tool/internal/mcp/toolsot/12_workflow_playbook.d.ts`
     (`playbook.render` `name`) and `toolsot/19_agent.d.ts`
     (`agent.spawn_playbook` `playbook`):
     `group explore|triage|implement|orchestrate|review|critique|design`.
     Regenerate `mcp/tools_generated.go` with `cmd/ws-toolgen`, and update the
     same two descriptions in `mcp/testdata/tools_golden.json`.
   - `agents-plugin-tool/internal/mcp/config_tier_routing.go:286`
     (`config.list` `agent.tier_routing` description):
     `(explore, triage, implement, orchestrate, review, critique, or design)`.
   - Before finishing, re-run the enumeration search (for example
     `git grep -nE "explore[,|] ?implement|implement[,|] ?orchestrate"`
     outside `ai-docs/tickets`) and update any further hit.
     `config-manifest.json`, `dashboard-config-manifest.json`,
     `agy-config-manifest.json`, the skills, and the lead workflow manual
     currently carry no group list (verified at authoring).
4. **Onboarding routing tutorial
   (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding-routing.js`).**
   Replace the three `SCENARIOS` with seven, one per built-in group, in
   `TierGroups` order. Each shows the packaged default accurately and keeps
   the existing three-stage diagram (request, routing rule, base tier):
   `id` is the group name (keeps `data-wob-scenario="review"` stable);
   `req` is a representative packaged role at its packaged size; `rule` is
   `<role> -> <group>:*` (the role's packaged `tier-parent`); `tier` is that
   size, the bare size the group falls through to on the caller's harness.
   Representatives:

   | group | req | rule | tier |
   |---|---|---|---|
   | explore | `playbook-explore:small` | `playbook-explore -> explore:*` | small |
   | triage | `ticket-selector:small` | `ticket-selector -> triage:*` | small |
   | implement | `ticket-worker:medium` | `ticket-worker -> implement:*` | medium |
   | orchestrate | `ticket-handler:large` | `ticket-handler -> orchestrate:*` | large |
   | review | `reviewer:large` | `reviewer -> review:*` | large |
   | critique | `ticket-reviewer-design:large` | `ticket-reviewer-design -> critique:*` | large |
   | design | `mockup-writer:medium` | `mockup-writer -> design:*` | medium |

   No `@lead` default appears anywhere. Each scenario's note
   (`js.onboarding.routing.sc.<group>.note`) says which kind of work the
   group carries and that, by default, it falls through to the caller
   harness's base tier for that size, which the user may re-point (for
   example, `review` to another harness for a second opinion). Pills use
   `js.onboarding.routing.sc.<group>.pill`, with the group's plain name. Add
   the `triage`, `orchestrate`, `critique`, and `design` pill and note keys,
   rewrite the three existing notes and the `review` pill
   ("Cross-harness review" describes an override, not the default), and do
   all of this in all 11 locale tables.
5. **Release-compatibility row
   (`ai-docs/manuals/release-compatibility.md`, Scenario Sheet).** Append
   row 36: "A built-in tier group is added, or a packaged playbook role's
   `tier-role`/`tier-parent` moves to another group". It records:
   - Forward (old stored value, new binary): an override of the old group no
     longer moves the moved roles. A user node of the new group's name
     overlays the group. A bundle of that name keeps loading through
     `tierGroupsAfterBundles`, without which the graph refusal would be T4. A
     packaged edge that breaks cycle or hop validation heals through
     `legacyTierGroupParent`/`healLegacyGroupParents` to the pre-split group,
     else to the caller. A legacy `agent.tier_aliases` entry named
     `<new-group>:<size>` now takes precedence at the new group node for that
     size. One named `<new-group>` reports a `shares node` collision. Both
     are warnings only (`Collisions`).
   - Backward (new value, old binary): the new group's node reads as a user
     node; old packaged parents apply. An explicit `<stem>:<new-group>` spec
     is refused by the older `ParsePlaybookSpec`.
   - Verdict: T1, with the rule that every group addition must register in
     both compat maps in the same change.
   - Source citations: `wsconfig/tier_routing.go` (`TierGroups`, `reserved`,
     `newTierGraph`), `wsconfig/tier_routing_compat.go`
     (`tierGroupsAfterBundles`, `validateBundleName`, `legacyTierGroupParent`,
     `healLegacyGroupParents`, `targetsBundle`), `wsagent/playbook_spec.go`
     (`ParsePlaybookSpec`), and the tests below. Write paths relative to
     `agents-plugin-tool/internal/` as the manual requires, with line ranges
     taken from the implementation commit.
6. **Tests.**
   - `wsconfig/tier_routing_groups_test.go`: rename and update
     `TestTierGroupsAreTheSixBuiltInGroups` to seven groups (slice order
     above, sorted node list
     `critique design explore implement orchestrate review triage`). Add
     `ticket-selector:small -> triage:small -> small -> codex.small` (and the
     bare `triage:<size>` fallthrough) to
     `TestNewTierGroupsFallThroughToTheCallerHarness`. Extend
     `TestTierGroupOverridesAreIndependent`: re-pointing `explore` leaves the
     triage roles on the caller, and re-pointing `triage` leaves
     `playbook-explore`/`reference-discovery` on the caller. Extend the
     legacy cycle and hop tests (`TestLegacyGroupNodeCyclesLoadAndKeepLegacyParent`,
     `TestLegacyGroupEightHopChainsKeepLoading`,
     `TestLegacyGroupEightHopChainsBothParentsFallToCaller`,
     `TestLegacyGroupAuthoredOverlongChainsStillRefuse`, or table rows in
     them) with a stored user node `triage`. Cover a `triage` node pointing
     back at `ticket-selector:*` (cycle healed to `explore:*`), the same plus
     an `explore` node that also cycles (healed to the caller), an 8-hop
     chain through `triage`, and an authored `"*"` on `ticket-classifier`
     that still refuses.
   - `wsconfig/tier_routing_compat_test.go`: a stored bundle named `triage`
     loads (`Err() == nil`), packaged `ticket-selector` still resolves
     through the `triage` group node, and a stored pointer naming `triage`
     selects the bundle (extend `TestLegacyBundleNamedAfterANewGroupKeepsLoading`
     and `TestGlobalLegacyGroupBundleInheritedByProject`). A stored `triage`
     node override beside that bundle refuses
     (`TestStoredGroupOverrideBesideItsLegacyBundleRefuses`). `explore`,
     `implement`, and `review` bundles keep refusing.
   - `wsconfig/tier_routing_test.go`: update any pinned group count or list
     (the predecessor touched it).
   - `mcp/tier_groups_packaged_test.go`: `packagedTierGroupMapping` gets
     `"triage": {"ticket-selector", "ticket-batch-selector", "ticket-classifier"}`
     and `explore` keeps `playbook-explore`, `reference-discovery`. The
     length check is now 7 groups, `routed` stays 23, and the 3 unparented
     roles are unchanged. Add a `{"nodes":{"triage":{"*":"codex.*"}}}` row to
     the moved-override table.
   - `mcp/tier_groups_legacy_bundle_test.go`: include `triage` in the legacy
     bundle cases that `config.tune` and dashboard saves keep.
   - `wsrsrc/tier_roles_test.go`: `shippedTierRoleInventory` changes the
     three roles to `{"triage:*", <size>}` with sizes unchanged.
   - `wsagent/playbook_spec_test.go`: accept `ticket-selector:triage`,
     `ticket-selector:triage:small` (`Group: "triage"`), and refuse
     `x:triage:explore`, `x:small:triage`.
   - `mcp/tier_routing_test.go` and `mcp/dashboard_tier_routing_test.go`:
     update any assertion that pins a triage role's trace through `explore`
     (e.g. the `ticket-selector:small` case near
     `dashboard_tier_routing_test.go:360`).
   - Onboarding: `wsdashboard/testdata/onboarding.test.cjs` (around line
     587) and `onboarding.browser.cjs` (around lines 393-395) assert seven
     `[data-wob-scenario]` pills in `TierGroups` order. Clicking `triage`
     shows `ticket-selector:small` and `triage:*`. Change the `review`
     assertion from `/review:medium/` to the new `reviewer:large` and
     `review:*` text. Assert that no scenario rule contains `@lead`.

### Result (62de8813b) - 2026-12-04

Landed in three commits on `impl/develop/path-slush-crept` (52bded5ec..62de8813b):

- `a7304db14` — `TierGroups` gains `triage` (order explore, triage, implement,
  orchestrate, review, critique, design); `tier_routing.go` 43,390 -> 43,380 B
  (doc comment tightened). `triage` registered in `tierGroupsAfterBundles` and
  `legacyTierGroupParent` (`triage: "explore"`), with the "every new group joins
  both maps" rule in the compat comment. `ticket-selector`,
  `ticket-batch-selector`, `ticket-classifier` -> `tier-parent: triage:*`
  (sizes unchanged); `manifest.json` regenerated (`WS_REGEN_MANIFEST=1`) and
  `tools_generated.go` regenerated by `ws-toolgen` from the two `toolsot`
  descriptions; `tools_golden.json` and the `config.list` description updated.
  Tests per step 6 (seven-group pins, triage fallthrough and independence,
  legacy cycle/both-parents/eight-hop/authored-refusal cases with a `triage`
  node, legacy `triage` bundle load/selection/override refusal, packaged
  mapping incl. moved-override row, legacy-bundle save paths, inventory,
  `ParsePlaybookSpec` accept/refuse, dashboard trace).
- `d8f2681b5` — `release-compatibility.md` row 36 (T1; line ranges cite
  `a7304db14`).
- `62de8813b` — onboarding `SCENARIOS` rewritten to the seven-group table (no
  `@lead`), 14 `js.onboarding.routing.sc.*` keys translated in all 11 locale
  tables, unit and browser assertions updated.

Decisions: `onboarding.browser.cjs` was already 46,179 B at base, so its
existing helpers moved verbatim into `testdata/onboarding-browser-helpers.cjs`
(browser test 40,650 B, helpers 6,090 B); the Go harness runs the source in
place, so no harness change. `tools_generated.go` (304,094 B) and
`tools_golden.json` (194,811 B) were already over the cap as generated/JSON
artifacts. The enumeration search finds only seven-group lists plus the
accurate original-three-group history comment in `tier_routing_compat.go`.

Verification (w5090): `go test ./internal/... -short` — all packages ok
except `internal/mcp`, whose only failure is the pre-existing
`TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance`
(`lead-workflow-manual.md:251` `<ws:alarm-check>`, from `5966b2c1a2`,
untouched here); `go test -race -short` on wsconfig/wsagent/wsrsrc ok, mcp
same single baseline failure; `TestShippedManifestUpToDate`,
`TestShippedPlaybooksDeclareTierRoles`, `TestShippedPackagesTierRolesScan`
ok; `ws-toolgen -check` ok; `go test ./internal/wsi18n/` ok;
`TestHomeOnboardingContracts` + `TestOnboardingWizardBrowser` (Chromium) +
`TestDashboardTier*` ok; `GOOS=windows go vet ./...` ok. Lite review:
clean, no findings.

## Verification Plan

- **Routine Go runs go to remote `w5090`, never local Windows `go test`**
  (V3 AV policy; worker note `w5090-worker-verification-policy-20261202`).
  Use `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' --
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
  Iterate with targeted packages
  (`go test ./internal/wsconfig/ ./internal/wsagent/ ./internal/wsrsrc/ ./internal/mcp/ -run 'Tier|PlaybookSpec|ToolsGolden|Manifest|Locale'`),
  then run one final broader gate (`go test ./internal/... -short`, `-race`
  on the four packages, `GOOS=windows go vet ./...`).
- Codegen freshness:
  `go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out internal/mcp/tools_generated.go -check`
  passes after regeneration, and `TestToolsGoldenParity` passes.
- Manifest freshness: `TestShippedManifestUpToDate`
  (`internal/wsrsrc/manifest_shipped_test.go`) passes, and the
  `TestShippedPlaybooksDeclareTierRoles` and
  `TestShippedPackagesTierRolesScan` scans pass.
- Onboarding: run `onboarding.test.cjs` on w5090 Node. Run
  `onboarding.browser.cjs` with the w5090 Playwright environment (worker note
  `w5090-devenv-playwright-20261203`). Locally only tiny 1-3 s Node unit
  tests are allowed.
- i18n: the `wsi18n` tests pass, and each of the 11 tables carries the 14
  `js.onboarding.routing.sc.<group>.{pill,note}` keys.
- Enumeration search (Phase 1 step 3) returns no six-group list.
- `tier_routing.go` byte size is at most 43,390 B, and every other touched
  source file is under 40,960 B.
- Manual dogfood (optional, Werkschaft-Dev only per worker note
  `electron-dev-separate-dir-20261204`): the Settings tier-routing graph
  shows seven group nodes with the three triage roles under `triage`, and
  onboarding Chapter 4 shows seven pills.
