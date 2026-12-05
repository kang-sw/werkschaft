---
title: "운영·단순작업 전용 8번째 Role Group(ops) 및 ops-runner 번들 플레이북 추가"
related:
  261204-feat-tier-routing-triage-group-split: "template for a built-in group addition (row 36 rule, compat maps, onboarding pills)"
  261204-feat-werk-web-research-tool-and-playbook: "template for a newly packaged role's legacy-bundle guard (tierRolesAfterBundles)"
  261116-feat-orchestration-profile-foundation: "edit overlap: its Phase 2 splits lead-workflow-manual.md into core and sub-lead includes; sequencing note only, not a prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e49470e201f1830f
sage-review-completeness-reviewed: e49470e201f1830f
completed: 2026-12-06
---

# Add an 8th Built-in Role Group `ops` and the Bundled `ops-runner` Playbook

## Background

Leads hand operational and chore work (running builds, tests, linters,
regenerating generated assets, restarting a service or daemon, checking git
status, a non-force `git push`) to a child today through one of two routes,
neither of which fits:

- `delegate-implementer` (group `implement`, default `medium`): its floor is a
  code-change contract (plan file, repo-wide caller mapping, edit rules), and
  it routes with source-editing work, so a user who points `implement` at a
  strong model pays that model's price for `make test`.
- `delegate-report` (`role: delegate`, no `tier-role`), or a raw tier on
  `agent.spawn`: the lead hardcodes a size or harness, which bypasses
  `agent.tier_routing`, and nothing in the prompt bounds what a command runner
  may change.

`agent.tier_routing` routes the 23 parented packaged playbook roles through one of seven
Depth-1 built-in groups (`wsconfig.TierGroups`,
`agents-plugin-tool/internal/wsconfig/tier_routing.go:49-51`). Four other packaged roles are unparented, including playbook-web-research
(agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go#L11-L63). The owner
decided to add an eighth group, `ops`, and a bundled playbook, `ops-runner`,
that routes through it, so leads send operational work through a role the
user can point at a cheap, fast model independently of every other group.

The `triage` split (261204-feat-tier-routing-triage-group-split) is the
template for the group addition. The `playbook-web-research` role
(261204-feat-werk-web-research-tool-and-playbook) is the template for a newly
packaged role's legacy-bundle guard.

## Decisions

- **(2482)=a: add `ops` as the 8th built-in Depth-1 group.** It follows the
  pointerless built-in default rule exactly: unconfigured, `ops:<size>` ->
  `<size>` -> `<caller-harness>.<size>`, the same chain every other group
  takes (`tier_routing_groups_test.go:32-75`). No packaged role other than
  `ops-runner` is reparented into it. Target compatibility: T0, no minor
  bump (verdict detail in Constraints; the one residual is Decision 2492).
- **(2483)=a: bundled playbook `ops-runner`** — `tier-role: ops-runner`,
  `tier-parent: ops:*`, default `tier: small`, default spawn authority
  `workdir-write` (realized by the lead passing `authority:
  "workdir-write"` explicitly in every hosted launch form, Decision 2490; no
  frontmatter field or spawn-path default, since `agent.spawn_playbook`
  defaults every playbook to read-only,
  `agents-plugin-tool/internal/wsagent/agent_playbook.go:41-42`). Scope: operational, verification, and chore execution
  (builds, tests, linters, generated-asset regeneration, environment,
  service, or daemon restarts, git status checks, non-force `git push`).
  It forbids source-logic or design edits (those go to
  `delegate-implementer`) and destructive git actions (`--force` push,
  `reset --hard`, tag deletion, publishing a release or package) unless the
  assignment explicitly instructs that exact action. Leads route this work
  through `agent.spawn_playbook(playbook: "ops-runner[:<size>]",
  authority: "workdir-write", ...)` instead of a raw tier.
- **(2486) technical: `ops` is appended last in `TierGroups`.**
  `TierGroups = {explore, triage, implement, orchestrate, review, critique, design, ops}`
  over inserting it next to `explore` - `ops` is not split out of any
  group (no source group to sit beside, unlike `triage`), the owner named it
  the 8th group, and appending keeps every existing order pin (onboarding
  pills, dashboard group order) stable apart from the new trailing entry.
- **(2487) technical: compatibility registration in all three maps
  (`tier_routing_compat.go`).**
  - `ops` joins `tierGroupsAfterBundles`: a stored bundle named `ops` keeps
    loading (row 36's rule; otherwise `reserved` refuses the whole graph,
    T4).
  - `ops` joins `legacyTierGroupParent` with the empty value `""`:
    `ops-runner` had no pre-split parent, so an unoverridden packaged
    `ops-runner -> ops:*` edge that breaks cycle or hop validation (a stored
    user node `ops` whose chain was 8 hops, or a Project-scope `ops` node that
    pointed at the then-dangling `ops-runner:*`; Project loading allows this, though changed-pointer saves reject an absent target: agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L198-L201, agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L253-L272) heals straight to caller
    fallthrough: `healLegacyGroupParents` already deletes the pointer when
    `g.nodes[legacy] == nil` (agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L102-L123; the empty legacy name is absent, so short-circuit deletion precedes parsing the temporary `":*"` pointer). Rejected:
    leaving `ops` out of the map (no heal, so those stored values would
    stop loading: T4) and a separate "no legacy parent" set (a second list
    for what one empty value already expresses).
  - `ops-runner` joins `tierRolesAfterBundles`, mirroring
    `playbook-web-research`: a stored bundle named `ops-runner` keeps
    loading.
  - The map comments state that `""` means "no pre-split parent; heal to the
    caller", and keep the "every group added joins both group maps" rule.
- **(2488) technical: `ops-runner` frontmatter.** `kind: render`,
  `role: delegate`, `delegates: false`, `tier: small`,
  `tier-role: ops-runner`, `tier-parent: ops:*`,
  `includes: [delegate-report]`, plus a one-line `description:` (it feeds the
  playbook index and the `js.tiers.playbook.ops-runner.description` key).
  `role: delegate` over `role: implementer` - both map to roleDelegate at render/spawn time (agents-plugin-tool/internal/mcp/playbook_vars.go#L388-L421); the code-change floor belongs to the delegate-implementer body and plan reservation is keyed to its stem, not its role (agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md; agents-plugin-tool/internal/mcp/playbook_tools.go#L135-L165). `delegate` matches `delegate-report`,
  whose report block `lead-delegate`'s `## Return` already consumes. Root includes resolve after local candidates (agents-plugin-tool/internal/wsrsrc/loader.go#L364-L409; agents-plugin-wsflow/rsrc/delegate-report.md). Explicit workdir-write authority is independent of this role and subject to parent authority admission (agents-plugin-tool/internal/wsagent/agent_playbook.go#L28-L46; agents-plugin-tool/internal/wsagent/codex.go#L664-L673).
  `delegates: false` - a command runner has no reason to fan out, and
  forbidding it keeps the cheap route cheap.
- **(2489) technical: what `ops-runner` may write.** It may let commands write
  their own outputs in the checkout (build artifacts, regenerated generated
  assets, lockfile updates a command produces). It never hand-edits source,
  tests, docs, or configuration; a failure that needs such an edit is
  reported (`status: blocked` with the diagnosis), not fixed. It commits or
  pushes only when the assignment says so, and then only command-produced
  changes; otherwise it reports the changed paths. Over: committing every
  regeneration by default - the lead owns the commit boundary for delegated
  work, and `lead-delegate`'s assignment already names the return boundary.
- **(2490) technical: lead routing text.** `lead-delegate`'s `## Assignment`
  gains an ops branch placed before the repository-mutation branch, and that
  branch is narrowed so it no longer captures command work:
  - The existing "Repository mutation → `delegate-implementer`" bullet
    (`agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md:38`) is
    reworded to hand edits of source, tests, docs, or configuration.
  - The new bullet: command execution → `ops-runner`, including committing or
    non-force pushing command-produced output (regenerated assets, lockfiles)
    when the assignment asks. Hosted form `agent.spawn_playbook(playbook:
    "ops-runner[:<size>]", authority: "workdir-write", ...)` inside the
    existing `ws:hosted-only` markers; native or fallback form
    `playbook.render(name: "ops-runner[:<size>]")` plus the manual's explicit
    render launch path. On the hosted `agent.spawn` fallback,
    `authority: "workdir-write"` is stated explicitly (the manual's fallback
    passes `read-only` when authority is omitted,
    `lead-workflow-manual.md:160-161`, and a read-only `ops-runner` can only
    report `blocked` on a build that writes outputs). A native host subagent
    has no authority argument; the text tells the lead to launch it with the
    host's write-capable permissions for the checkout and suggests no
    nonexistent parameter.
  - Rejected: keeping the mutation bullet's wording with the ops bullet after
    it - read top to bottom, a commit, push, or regeneration is literally a
    repository mutation and would route to `delegate-implementer` (plan
    file, code-change floor, `implement`/medium), the cost this ticket
    removes.
  `lead-workflow-manual`'s `### Spawning helpers` gains
  one bullet naming `ops-runner` as the route for running and reading
  commands, and `### Choosing a tier` keeps its size rules (the `small`
  bullet already lists "running and reading commands"). Over: a separate
  `lead-ops` skill - the gate and continuity rules of `lead-delegate` already
  apply to command delegation; a second skill would duplicate them.
- **(2491) technical: release-compatibility record.** Append a new Scenario
  Sheet row (39) for a pure group addition with one newly packaged role and
  no moved roles, citing row 36's rule, rather than rewriting row 36 - row 36
  records the `triage` split's T1 verdict, whose driver (an override of the
  old group no longer moves the moved roles) does not apply here.
- **(2492)=a: ship at patch (`v0.55.2`) with the unstored-target downgrade
  residual recorded as an owner exception.** The one backward path that is
  not T0: if a value saved by the new binary in Global scope has another node
  pointing at `ops:<sel>` or `ops-runner:<sel>` while `nodes.ops` /
  `nodes.ops-runner` is not itself stored, an older binary's
  `validateTarget` returns `missingTarget`
  (`agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L174-L203`;
  Global scope has no dangling exemption) and `validate` fails, so that
  binary refuses every role and bundle token (legacy tokens still resolve)
  until the pointer is removed or the newer daemon runs again. No data is
  lost or rewritten. Per the manual's "How Versions Meet" (one daemon per
  cache root, SemVer winner), older binaries meet new config on a downgrade
  or while an older launcher's daemon runs before a newer starter replaces
  it; launcher lifecycle paths were not exhaustively audited, so this is the
  expected, not proven, window. The same residual already shipped,
  unrecorded, for the `triage` group (row 36) and the
  `playbook-web-research` role. Row 39 records it as an owner exception
  (precedent: row 17's `(2125)=a`), and row 36 gains the same residual note.
  Rejected: (b) materializing empty `nodes.ops: {}` / `nodes.ops-runner: {}`
  entries on save to lower it to T1 (a save-path rewrite and a visible
  "overridden" group state for a transient case); (c) treating it as T3 and
  moving `ops` to the next minor.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Single source of truth.** `wsconfig.TierGroups` stays the one group list;
  `ParsePlaybookSpec`, graph seeding, the dashboard graph (data-driven over
  node `kind`), and the packaged-mapping test loop read it. The prose group enumerations are named in Phase 1. Dashboard role-title aliases cover only three internal helpers, with other names displayed literally (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js#L30-L37); no new js.settings.tier_routing.role.* alias is required for ops-runner.
- **Compatibility (release-compatibility tiers).** Target T0, patch-shipped:
  - Forward (old stored value, new binary): no packaged role moves, so no
    override of an existing group changes meaning. A stored user node `ops`
    overlays the built-in group (`newTierGraph`, `tier_routing.go:387-397`); absent exact-size and default pointers fall through identically for user and group nodes (agents-plugin-tool/internal/wsconfig/tier_routing.go#L874-L903)
    and now also carries `ops-runner`; a stored user node `ops-runner`
    overlays the new role. A stored bundle named `ops` or `ops-runner` keeps
    loading (Decision 2487). A stored `ops` chain that the new packaged edge
    would cycle through or push past 8 hops heals to caller fallthrough
    (Decision 2487). A legacy alias `ops:<size>` now applies to `ops-runner`
    at that size, and one named `ops` reports the `shares node ops's name`
    collision: `Collisions` warnings only, as row 36 records.
  - Backward (new value, older binary): stored `nodes.ops` /
    `nodes.ops-runner` read as `TierNodeUser` and survive a save
    (`tier_routing.go:151-172, 387-392`). An explicit
    `<stem>:ops[:<size>]` spec is refused by an older `ParsePlaybookSpec`;
    no shipped playbook or skill passes one. The remaining Global
    dangling-pointer path is the owner-accepted residual of Decision 2492.
- **File size.** `wsconfig/tier_routing.go` is 43,702 B, over the 40,960 B
  cap; the change must not grow it (offset the `"ops"` entry by tightening a
  nearby comment; put new explanation in `tier_routing_compat.go`).
  `wsdashboard/testdata/onboarding.test.cjs` is 40,941 B, 19 B under the
  cap: move existing helpers verbatim into a sibling helper module (as the
  predecessor did for `onboarding.browser.cjs`) before adding assertions.
  Every other touched Go, JS, and test file stays under 40,960 B
  (`tools_generated.go` and `tools_golden.json` are pre-existing generated
  or JSON exceptions).
- **Shipped surface.** `ops-runner.md`, `lead-delegate.md`,
  `lead-workflow-manual.md`, the `toolsot` descriptions, the `config.list`
  description, and all locale strings ship downstream: project-neutral, no
  devenv script names (no `dev.py`), no desktop-app paths, no ticket stems or
  decision IDs. Command examples stay generic ("the project's build and test
  commands, as its root instructions or manuals name them").
- **Skill authoring.** `ops-runner.md` follows the reader model and layout of
  `ai-docs/manuals/skill-authoring.md`: governing contract first (the lead's
  assignment), then the floor; each rule states its trigger and the
  forbidden action plainly; no rule restates `delegate-report`.
- **wsflow mirroring.** The playbook is canonical under
  `agents-plugin-wsflow/rsrc/ops-runner/ops-runner.md`;
  `rsrc/manifest.json` is regenerated in the same commit
  (`WS_REGEN_MANIFEST=1` on `TestRegenerateShippedManifest`;
  `TestShippedManifestUpToDate`). `skills/lead-delegate/SKILL.md` and
  `skills/lead-workflow-manual/SKILL.md` are preload shims and need no change.
- **MCP schema SOT.** Group enumerations in tool descriptions live in
  `internal/mcp/toolsot/*.d.ts`; regenerate `tools_generated.go` with
  `cmd/ws-toolgen` and update `testdata/tools_golden.json` by hand (tool
  count unchanged).
- **Frontend.** `dashboard-onboarding-routing.js` is a classic `.js` asset:
  edit in place, no TypeScript conversion, no CSS change expected (the
  scenario row already wraps).
- **i18n.** New keys `js.onboarding.routing.sc.ops.pill`,
  `js.onboarding.routing.sc.ops.note`, and
  `js.tiers.playbook.ops-runner.description` go into all 11 tables under
  `internal/wsi18n/tables/` with real translations, table key order kept, no
  duplicates.
- **Testing.** Deterministic graph, parse, and DOM assertions; no timers or
  sleeps. No storage, I/O, or process behavior changes, so `performance.md`
  carries no measurement obligation.
- **Sequencing with 261116-feat-orchestration-profile-foundation.** Its
  Phase 2 (ready, not landed) splits `lead-workflow-manual.md` into core and
  sub-lead includes and checks that the `direct` output is byte-identical to
  a capture taken just before the split. Whichever change lands second
  places the new `### Spawning helpers` bullet in the lead core (or that
  ticket re-takes its pre-split capture after this one lands). Not a
  prerequisite in either direction.
- **Out of scope.** Dynamic parent-to-child capability grants
  (`agent.grant`, discussed separately as child-capability-grant); any change
  to `delegate-implementer`, `delegate-report`, or the other seven groups'
  membership; any `authority` enforcement change in the spawn path (the
  playbook text and the lead's authority argument bound `ops-runner`).

## Prior Decisions

- a7304db14 (2026-12-04, commit): "Compatibility remains T1: explore overrides intentionally stop moving triage roles. Do not auto-migrate or couple the groups." — bearing: constrains
- 7b4b81018 (2026-11-22, commit): "At each walked node: alias named <node>:<size>, then the exact-size pointer, then '*', else implicit fallthrough to the bare size then the caller slot." — bearing: supports
- 03fd4f982 (2026-12-05, commit): "Split client implementation into dashboard-edge-badges.js and dashboard-edge-badges-pop.js so every dashboard asset module remains well under the 40 KiB cap, with 11-locale wsi18n parity." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsconfig, mcp, wsrsrc, wsi18n, dashboard assets and wsflow rsrc paths named in Phase 1 |
| scope.surface | cross-module | TierGroups and packaged ops-runner connect routing, MCP, packaging and dashboard |
| scope.new_public_symbol | yes | ops group and ops-runner packaged playbook and tier-role |
| scope.new_type_contract | no | Existing TierRouting shape and playbook metadata reused |
| scope.test_surface | existing | tier_routing_groups_test.go, tier_groups_packaged_test.go, tier_roles_test.go, onboarding.test.cjs |
| complexity.reuse_points | confirmed | Read newTierGraph, healLegacyGroupParents, childRoleForPlaybookRole and root include loader |
| complexity.side_effect_risk | moderate | New packaged edge may invalidate existing cycles or hop limits unless healed |
| risk.correctness | high | Global backward missing-target refusal is an accepted residual (2492); legacy cycle/hop heals must hold |
| risk.fit | moderate | Group inventory, lead dispatch and locale descriptions must remain aligned |
| risk.test | moderate | Compatibility collision, cycle and hop cases plus onboarding inventory pins span packages |
| risk.security_or_contract | high | Patch-shipped owner exception (2492) on a cross-version surface, and workdir-write permits command mutations under a textual floor |

## Phases

### Phase 1: `ops` group, `ops-runner` playbook, compat registration, lead routing, onboarding, and compatibility row

Single phase: the group list, the new role's frontmatter, the compat maps, and
the inventory pins must land together or the packaged-inventory tests fail.

1. **Group and compat (Go, `agents-plugin-tool/internal/wsconfig/`).**
   - `tier_routing.go`: append `"ops"` to `TierGroups` (Decision 2486) with
     no net file growth.
   - `tier_routing_compat.go`: Decision 2487 — `"ops": true` in
     `tierGroupsAfterBundles`, `"ops": ""` in `legacyTierGroupParent`,
     `"ops-runner": true` in `tierRolesAfterBundles`; update the three
     comments (bundle list now names `ops`; `""` means no pre-split parent).
2. **Playbook (`agents-plugin-wsflow/rsrc/ops-runner/ops-runner.md`).**
   Frontmatter per Decision 2488. Body:
   - The lead's assignment is the governing contract; this is the floor.
   - In scope: run and read the project's build, test, lint, and
     code-generation commands; restart a project service, daemon, or
     environment the assignment names; inspect git state; non-force push when
     the assignment asks. Read the full output before reporting a pass.
   - Writes: Decision 2489 (command outputs only; no hand edits; commit or
     push only on instruction).
   - Forbidden unless the assignment names that exact action: force push,
     `reset --hard`, history rewrite, branch or tag deletion, publishing a
     release or package. Never widen to a source or design fix; report it.
   - Failure: diagnose from output and report the cause and the smallest
     next step; no retry loops beyond one re-run for a suspected flake,
     stated as such.
   - Report through the included `delegate-report` block.
   Regenerate `rsrc/manifest.json`.
3. **Lead routing text (Decision 2490).** Edit
   `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md` (`## Assignment`)
   and `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`
   (`### Spawning helpers`), keeping hosted-only, full-only, and
   wsflow-only markers balanced and the text project-neutral. The narrowed
   mutation bullet and the ops bullet land together; the hosted
   `agent.spawn_playbook` form and the hosted `agent.spawn` fallback both pass
   `authority: "workdir-write"` explicitly, and the native path asks for the
   host's write-capable permissions instead.
4. **Prose group enumerations.** Append `ops` to:
   - `internal/mcp/toolsot/12_workflow_playbook.d.ts` (`playbook.render`
     `name`) and `toolsot/19_agent.d.ts` (`agent.spawn_playbook`
     `playbook`): `group explore|triage|implement|orchestrate|review|critique|design|ops`;
     regenerate `tools_generated.go`; update both descriptions in
     `testdata/tools_golden.json`.
   - `internal/mcp/config_tier_routing.go` (`config.list`
     `agent.tier_routing` description):
     `(explore, triage, implement, orchestrate, review, critique, design, or ops)`.
   - Re-run the enumeration search
     (`git grep -nE "critique[,|] ?design|critique, or design"` outside
     `ai-docs/tickets`) and update any further hit.
5. **Onboarding (`internal/wsdashboard/assets/dashboard-onboarding-routing.js`).**
   Append an eighth `SCENARIOS` entry: `id: "ops"`, `req:
   "ops-runner:small"`, `rule: "ops-runner -> ops:*"`, `tier: "small"`,
   pill and note keys `js.onboarding.routing.sc.ops.{pill,note}`. The note
   follows the existing pattern: "Builds, tests, and other command runs. By
   default, this group falls through to the caller harness's base tier for
   that size; you can redirect it." Translate it, the pill ("Ops"), and the
   `ops-runner` role description into all 11 tables.
6. **Release-compatibility rows** (`ai-docs/manuals/release-compatibility.md`,
   Decisions 2491 and 2492):
   - New row 39: forward and backward paths from Constraints; verdict T0,
     patch-shipped (`v0.55.2`), except the unstored-target downgrade residual
     of Decision 2492, recorded as an owner exception `(2492)=a` citing row
     17's `(2125)=a`; evidence with line ranges from the implementation
     commit, paths relative to `agents-plugin-tool/internal/`.
   - Row 36: append the same residual note for `triage` (a Global pointer at
     an unstored `triage` node makes a pre-`triage` binary refuse the graph's
     role and bundle tokens), keeping its T1 verdict otherwise unchanged.
7. **Tests.**
   - `wsconfig/tier_routing_groups_test.go`: rename
     `TestTierGroupsAreTheSevenBuiltInGroups` to eight groups (slice order
     per Decision 2486; sorted node list
     `critique design explore implement ops orchestrate review triage`). Add
     `ops-runner:small -> ops:small -> small -> codex.small` and bare
     `ops:<size>` fallthrough to
     `TestNewTierGroupsFallThroughToTheCallerHarness`. Extend
     `TestTierGroupOverridesAreIndependent`: re-pointing `ops` moves only
     `ops-runner`; re-pointing `implement` leaves `ops-runner` on the
     caller. Legacy heal: a stored user node `ops` with an 8-hop chain loads
     and `ops-runner` falls to the caller; a Project-scope `ops` node
     pointing at `ops-runner:*` loads (cycle healed to the caller); an
     authored `"*"` on `ops-runner` that cycles still refuses.
   - `wsconfig/tier_routing_compat_test.go`: stored bundles named `ops` and
     `ops-runner` load (`Err() == nil`), packaged `ops-runner` still resolves
     through the `ops` group node, a stored pointer naming `ops` selects the
     bundle, and a stored `ops` node override beside an `ops` bundle refuses.
   - `mcp/tier_groups_packaged_test.go`: `packagedTierGroupMapping` gains
     `"ops": {"ops-runner"}`; length check 8 groups, `routed` 24; rename
     the test from `Seven`; add a `{"nodes":{"ops":{"*":"codex.*"}}}`
     moved-override row.
   - `mcp/tier_groups_legacy_bundle_test.go`: include `ops` in the legacy
     bundle save cases.
   - `wsrsrc/tier_roles_test.go`: `shippedTierRoleInventory` gains
     `"ops-runner": {"ops:*", "small"}`.
   - `wsagent/playbook_spec_test.go`: accept `ops-runner:ops`,
     `ops-runner:ops:small` (`Group: "ops"`); refuse `x:ops:explore`,
     `x:small:ops`.
   - `mcp/tier_routing_test.go`, `mcp/dashboard_tier_routing_test.go`: any
     pinned group count or list.
   - `wsi18n` tests pass with the role description key (dynamic in
     `keys_test.go:164-171`).
   - Onboarding: `onboarding.test.cjs` (after the helper split) and
     `onboarding.browser.cjs` assert eight pills in `TierGroups` order;
     clicking `ops` shows `ops-runner:small` and `ops:*`.

### Result (b1b44fa6ae) - 2026-12-06

Implemented in `05bf682401`, `9b965530a7`, and `b1b44fa6ae`.

- Added the eighth group, `ops`, and the small, non-delegating
  `ops-runner` playbook. Its assignment permits command-produced outputs,
  requires explicit commit/push instruction, and routes hand-edit fixes back
  to the lead. Both hosted launch forms explicitly request
  `workdir-write`; the native form requests host write permissions.
- Registered the group and role in all compatibility maps. Tests cover
  independent overrides, concrete traces, legacy same-name bundles and saves,
  caller healing for cycles/eight-hop chains, and authored invalid edges.
- Updated MCP descriptions, manifest, render/inventory assertions, onboarding
  pills and interactions, and all three new keys in all 11 locales.
- Recorded row 39 and the row 36 residual under owner exception `(2492)=a`.
  No save rewrite, resolver algorithm change, or runtime authority change.
- Extracted listing methods unchanged into `tier_routing_listing.go` after
  the read-only caller audit; `tier_routing.go` is 40,691 bytes.
  Moved onboarding test helpers unchanged into a sibling module. Adapted the
  existing Python text fixture and three hosted manual snapshots to the
  changed dispatch/guidance.

Verification:

- `go test -count=1 -short ./internal/wsi18n/... ./internal/wsconfig/...
  ./internal/wsrsrc/... ./internal/wsagent/...`: pass.
- `go test -count=1 -race -short -timeout 25m ./internal/wsconfig/...
  ./internal/wsagent/... ./internal/wsrsrc/... ./internal/wsi18n/...`: pass.
- `go test -count=1 -race -short -timeout 15m ./internal/mcp/...
  -run 'Tier|PlaybookSpec|HarnessWording|Manifest|Locale|Keys'
  -skip '^TestToolsGoldenParity$'`: pass.
- `GOOS=windows go vet ./...`: pass.
- `go test ./internal/wsdashboard
  -run '^(TestHomeOnboardingContracts|TestOnboardingWizardBrowser)$'
  -count=1 -v` with cached Playwright/Chromium: pass, including eight
  pills and the Ops request/group detail.
- `node --test internal/wsdashboard/testdata/onboarding.test.cjs`:
  26 passing. `NODE_OPTIONS=--test-reporter=dot npm run --prefix frontend
  verify`: pass. `python3 -m unittest discover agents-plugin-wsflow/tests`:
  207 tests, three skips, pass.
- Manifest regeneration/up-to-date checks, ws-toolgen `-check`, and
  `python3 scripts/generate-package-assets.py --check` (tool module
  directory): pass. Shipped-surface scan has no matches; enumeration search
  contains the updated ops vocabulary. Changed source satisfies byte/LF
  limits, adds no Go test sleeps, and leaves `go.mod` at `go 1.23.0`.
- Removed temporary frontend dependencies and all 30 untracked generated
  `.mjs` files after verification.

Broader verification limits (kept outside this ticket's fixes):

- The initial focused run exposed pre-existing
  `TestToolsGoldenParity` inventory mismatch (162 golden versus 163
  current; `studio.capture`). The parent explicitly required leaving that
  entry unchanged. Only the two ops description edits landed in that golden.
- Selecting only i18n tests with `-run` skipped package loader setup and
  exposed the pre-existing nil-table panic. The parent required a full-package
  run instead of changing the unrelated test; the full and race runs pass.
- `go test -count=1 -short -skip '^TestToolsGoldenParity$'
  ./internal/...` fails on untouched dashboard icon/gesture/blink pins
  (`TestLucideIconsAreVendoredWithTheirLicense`,
  `TestCompanionClickOnlyGesturesNeverDirected`,
  `TestCompanionPackForRendererAndPersona`, `TestRailHarnessIcon`),
  `wstestutil` debt/static guards (`TestTestwaitRatchet`,
  `TestWindowsTestStaticGuards`), and the whiteboard
  `TestPageSourceAssembly` viewer.css pin. MCP also reached its overall
  ten-minute timeout while `TestLiveCloseLeavesLeaseAcquiredAfterGuardRead`
  was running. The affected test/source paths are unchanged from the base.
  Our stale hosted manual snapshots from that run were regenerated and
  validated by the passing targeted race run. No broad-suite pass is claimed.

Independent `code-review-lite` read the complete
`e1c29bbb72c5273e2f626272de082426f0fbfdcf..b1b44fa6ae1bbee15b7aff36ffd114941351a240`
diff and returned clean, with no Critical or Important findings. Complete
artifact:
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/39cccb0d-01-findings.md`.
The earlier fresh-read documentation audit's touched-scope trims were applied;
unrelated existing prose suggestions were left outside this change.

omitted: no linked visual reference to compare; no live child launch or push
(the contract is covered by parser/render/Python assertions); the reviewer
could not independently execute tests under its read-only harness and did not
perform the separate Fit partition. No requested Lite source area was omitted.
Branch and worktree retained; no push, merge, release, or worktree release.

## Verification Plan

- Targeted Go:
  `go test ./internal/wsconfig/ ./internal/wsagent/ ./internal/wsrsrc/ ./internal/mcp/ ./internal/wsi18n/ -run 'Tier|PlaybookSpec|ToolsGolden|Manifest|Locale|Keys'`,
  then `go test ./internal/... -short`, `-race -short` on those packages, and
  `GOOS=windows go vet ./...`.
- Codegen: `go run ./cmd/ws-toolgen -in internal/mcp/toolsot -out
  internal/mcp/tools_generated.go -check` passes; `TestToolsGoldenParity`
  passes.
- Manifest and inventory: `TestShippedManifestUpToDate`,
  `TestShippedPlaybooksDeclareTierRoles`, `TestShippedPackagesTierRolesScan`.
- Rendering: `playbook.render(name: "ops-runner")` returns tier `small` and
  `ops-runner:large` returns `large`; with
  `agent.tier_routing = {"nodes":{"ops":{"*":"<harness>.*"}}}` the render's
  recommended tier resolves to that harness while `delegate-implementer`
  stays on the caller.
- Onboarding: `TestHomeOnboardingContracts` and `TestOnboardingWizardBrowser`
  pass; eight pills.
- Shipped-surface scan: `git grep -nE "dev\.py|Electron|\.app/" --
  agents-plugin-wsflow/rsrc/ops-runner agents-plugin-wsflow/rsrc/lead-delegate
  agents-plugin-wsflow/rsrc/lead-workflow-manual` returns nothing.
- Sizes: `tier_routing.go` at most 43,702 B; `onboarding.test.cjs` and every
  other touched non-generated file under 40,960 B.
