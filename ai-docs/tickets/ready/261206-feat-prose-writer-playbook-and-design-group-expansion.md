---
title: "prose-writer 작문 플레이북 도입 및 design 그룹 UI 확장(디자인·작문)"
related:
  261126-feat-ws-lead-mockup-and-multifile-panel: precedent; introduced the `mockup-writer` render playbook (the only other `design:*` role) whose frontmatter, tier, and inventory registration this ticket mirrors
  261204-feat-tier-routing-triage-group-split: precedent; last change to the tier-group/role inventory, onboarding routing copy, and compatibility tests this ticket touches again
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 69bdfdd39be9415b
---

# Add the `prose-writer` playbook and widen the `design` group to "Design & writing"

## Background

The shipped workflow has no dedicated role for reader-facing prose. Release
notes, announcements, user guides, and explanatory docs today go to whichever
worker happens to hold the phase: `delegate-implementer` under
`lead-delegate`, the ticket worker itself, or `ship-handler` (a `small`-tier,
non-delegating mechanical runner) for release-note steps in a ship config.
None of those prompts is written for audience, tone, or translation quality,
and none of them routes through a tier group a user can point at a model that
writes well.

The `design` tier group already exists for work judged on how a person
perceives it (today only `mockup-writer`). This ticket adds a `prose-writer`
render playbook under that group, widens the group's user-visible label from
"Design" to "Design & writing" (agents-plugin-tool/internal/wsi18n/tables/en.json#L1975-L1976) without changing its config key, and
teaches the four dispatch boundaries (`lead-workflow-manual`, `lead-delegate`,
`ticket-worker` / `ticket-worker-elevated`, and `lead-ship`) to hand bounded
prose leaves to it while code and mechanical leaves stay with
`delegate-implementer`.

## Decisions

- **(2628) Keep the `design` group key; widen its label (owner-confirmed).**
  The config group key stays `design`; the tier-group count stays at 8. The
  `design` group's onboarding pill and note are relabelled in all 11 locales to
  cover design and writing (English `Design & writing`; Korean `디자인·작문`
  with note wording along the lines of `시각 디자인·문서 작문`).
  `prose-writer` registers with `tier-role: prose-writer` and
  `tier-parent: design:*`. Compatibility is T0 in both directions: no stored
  key changes, and existing `nodes.design` routes apply to the new role
  automatically when no role override replaces that parent (agents-plugin-tool/internal/wsconfig/tier_routing.go#L364-L394).
  Rejected: a ninth `write` group (extra routing surface for one role, plus a
  new group key old readers do not know); renaming or merging `design` (breaks
  stored `nodes.design` overrides).
- **(2629) One phased ticket covering all four dispatch boundaries
  (owner-confirmed).** `lead-workflow-manual`, `lead-delegate`, `ticket-worker`
  plus `ticket-worker-elevated`, and `lead-ship`'s Pre-flight are covered here
  and promoted together.
- **Division of labor (owner-confirmed note on (2629)).** No rule limits a
  phase to one leaf worker: `ticket-worker-elevated` already splits work into
  serial leaves along natural seams, and `ticket-worker` has
  `delegates: true`. Every dispatch boundary this ticket edits says:
  - Never hand `prose-writer` a mixed code-and-prose leaf, and never make it
    the sole executor of a phase that also changes code. Split the work so
    code, tests, and mechanical doc or config edits go to
    `delegate-implementer`, and bounded reader-facing prose leaves (release
    notes, announcements, user guides, explanatory docs) go to
    `prose-writer`.
  - The dispatching ticket worker or lead keeps integration, verification,
    review, commit, and `### Result` ownership.
- **(2639) [technical, auto-confirmed] `prose-writer` frontmatter: a
  non-recursive delegate leaf at default tier `medium`.** Frontmatter:
  - `description` (the exact English string in (2641))
  - `kind: render`
  - `role: implementer`
  - `tier: medium`
  - `tier-role: prose-writer`
  - `tier-parent: design:*`
  - `delegates: false`
  - `includes: [delegate-report]`

  Why:
  - `role: implementer` mints a delegate-scoped key, the same as
    `delegate-implementer`.
  - `delegate-report` gives the `done | blocked | ask-user` block that
    `lead-delegate`, the ticket workers, and `lead-ship` already read.
  - `medium` follows the `mockup-writer` precedent, and callers still pick a
    size per leaf.

  Rejected:
  - `role: worker` with `worker-stop-protocol`, as `mockup-writer` uses. That
    protocol carries ticket-routing and impl-branch lifecycle steps, and
    `prose-writer` never owns a ticket.
  - `delegates: true`. A bounded prose leaf has no subtask to fan out, and
    nested fan-out under an orchestrating worker breaks the serial-leaf model.
  - Default `small`. Audience and translation judgment is not mechanical work.
  - Default `large`. Callers can size up per leaf.
- **(2640) [technical, auto-confirmed] `prose-writer` write and commit
  boundary.**
  - It writes only the prose files its assignment names (create or revise).
  - It reads code, tickets, commits, and docs only as source material.
  - It never edits code, tests, build files, configuration, or generated
    assets. A needed change outside its named files goes into `omitted:`, or
    it reports `blocked` when the prose cannot be right without that change.
  - It runs the verification the assignment names (for example, a locale
    parity test) and reports the output.
  - It commits only when the assignment names a branch and asks for a commit:
    a serial leaf of `ticket-worker-elevated`, or a ship step whose text
    commits. Otherwise it leaves the changes uncommitted and reports the
    changed paths for the dispatcher to commit.

  Rejected:
  - Always commit. An ad-hoc lead writing task needs review before commit.
  - Never commit. That breaks the warm-worktree model, where each leaf
    commits on the shared branch.
- **(2641) [technical, auto-confirmed] Playbook `description` and i18n.**
  - English `description`: `Write or revise bounded reader-facing prose and
    report the result.` The `js.tiers.playbook.prose-writer.description`
    key's `en` value must equal it byte-for-byte.
  - All 11 locales get the key, and the Korean value must be a distinct
    translation (for example, `범위가 정해진 독자용 문서를 작성하거나
    다듬고 결과를 보고합니다.`).
  - Both rules are enforced by the existing `wsi18n` playbook-description
    tests.
- **(2642) [technical, auto-confirmed] `lead-ship` hands release-prose steps
  back to the lead through the task block; `ship-handler.md` stays unedited.**
  The owner's constraint keeps `ship-handler` untouched and `delegates:
  false`, so `lead-ship` alone carries the mechanism:
  1. The handler task block gains `Lead steps: <config step names> | none`.
  2. In a config that calls for reader-facing release prose, the lead lists
     the step that authors that prose. A config that calls for none lists
     `none`, so nothing changes downstream and release notes are never
     mandated.
  3. Excluding a step from the assignment makes the handler stop before it
     and report `blocked`. This comes from the `delegate-report` rule
     `Scope grows beyond the assignment → stop before it; blocked`, which
     `ship-handler` already includes (agents-plugin-wsflow/rsrc/delegate-report.md#L20; agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md#L9-L10).
  4. The lead spawns `prose-writer` in the release checkout (hosted:
     `worktree` set to that checkout, `authority: "workdir-write"`). The
     assignment carries the config step's text verbatim, plus the version,
     the release range, and the step's own verification and commit
     instruction.
  5. The lead checks the result and sends it to the same handler through the
     existing "run that step, send its output to the same agent" channel. The
     handler then resumes the rest of Pre-flight, so the final tests and the
     release-head freeze still cover the authored prose.

  Rejected:
  - A handback bullet in `ship-handler.md`. It contradicts the owner's
    "untouched" constraint.
  - Authoring after the handler returns. That needs a second test run and a
    second release-head freeze.
  - Relying on a config `(lead)` marker or a refused spawn. The shipped
    handler has no rule for the marker. A refusal fires only if the handler
    attempts a spawn, and a config step that just says "author the release
    notes" never makes it attempt one: it writes the prose itself. Whether a
    spawn is refused also depends on the session path. Agent tools are
    lead-only for a delegate-scoped key (`isLeadOnlyTool` in
    `agents-plugin-tool/internal/mcp/server_inventory.go`), but a forwarding
    worker's delegation tools are authorized by its token instead
    (`workerByToken` in `sessionToolAccess`, same file).

  Stated uncertainty: `ship-handler`'s `## Inputs` line does not name the new
  task-block field, so the handback relies on the assignment-scope rule. The
  Phase 2 verification checks it through a contract test on the `lead-ship`
  task block. This project's own config (`ai-docs/ship/ws.md`) stays
  unchanged: its multilingual release-notes step becomes a lead step through
  this generic rule.
- **(2643) [technical, auto-confirmed] Two sequential phases.**
  - Phase 1 ships the role: playbook, manifest, i18n, label widening, and
    inventory tests. It is T0 and usable through
    `playbook.render("prose-writer")` before any dispatcher names it.
  - Phase 2 edits the dispatch prose. Its render and contract tests need the
    Phase 1 resource to exist.

  Rejected: a single phase. It mixes a runtime inventory change with
  shipped-prose routing in one review, and Phase 2's contract tests could not
  render a role that does not exist yet.
- **(2644) [technical, auto-confirmed] What counts as a prose leaf.**
  - A leaf goes to `prose-writer` only when its deliverable is text a person
    reads for meaning: release notes, announcements, user guides, tutorials,
    or explanatory docs.
  - Mechanical doc work stays with `delegate-implementer`: reference-table
    syncs, generated docs, renamed identifiers in docs, config comments, and
    doc edits that follow a code change line-for-line.
  - The existing UI rule is unchanged: UI-dominant leaves keep
    `delegate-implementer:design:<size>`.

  Rejected: routing every doc edit to `prose-writer`. Mechanical doc sync is
  implementer work, and that keeps `lead-delegate`'s current "source, tests,
  docs, or configuration" split for non-prose docs.
- **(2645) [technical, auto-confirmed] Hosted `prose-writer` launches pass
  `authority: "workdir-write"` explicitly.** Bundled launches default to
  read-only, and `prose-writer` writes files. The rule covers both the
  `agent.spawn_playbook` call and its `agent.spawn` fallback, matching the
  existing `ops-runner` wording in `lead-workflow-manual` and
  `lead-delegate`.
- **(2646) [technical, auto-confirmed] Downstream-neutral wording.** All
  shipped text says "reader-facing prose" and names example deliverables. It
  never names this repository's paths, locales, `release_notes/` JSON, or the
  11-locale table. A downstream project's own docs, ship config, or
  assignment supply those specifics (`shipped-surface-boundary.md`).
- **(2647) [technical, auto-confirmed] Compatibility is verified as T0 in
  both directions.**
  - New reader with an old config: a stored `nodes.design` override routes
    `prose-writer` through `prose-writer:<size> -> design:<size> -> …`
    with no edit.
  - A `nodes["prose-writer"]` override routes only `prose-writer`, and
    `mockup-writer` keeps its `design` route.
  - Old reader with a new config: a stored `nodes["prose-writer"]` entry,
    read by a daemon whose bundle lacks the role, must neither fail config
    load nor change any other role's route: an unknown slug in nodes becomes a user node, subject to normal target/cycle/hop validation (agents-plugin-tool/internal/wsconfig/tier_routing.go#L146-L165, agents-plugin-tool/internal/wsconfig/tier_routing.go#L379-L405).
  - Name collisions: groups, roles, and user nodes share slug names; group/role/user are node kinds, not token namespaces. Duplicate packaged names refuse, stored nodes overlay matching built-ins, and same-named bundles require compatibility registration (agents-plugin-tool/internal/wsconfig/tier_routing.go#L364-L394; agents-plugin-tool/internal/wsconfig/tier_routing_compat.go).
    (2648) covers the stored names an older value may already hold.

  Each point gets a test or an existing-test citation in the Phase 1 Result.
- **(2648) [announced, auto-confirmed] Register `prose-writer` in
  `tierRolesAfterBundles`.** Precedent: `ops-runner` and
  `playbook-web-research`. In
  `agents-plugin-tool/internal/wsconfig/tier_routing_compat.go`, the map's
  comment permits legacy bundles beside newly packaged roles and currently
  lists `playbook-web-research` and `ops-runner`; it does not explicitly state
  an every-new-role rule. Registering `prose-writer` follows that mechanism
  to preserve previously valid stored config (agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L22-L24, agents-plugin-tool/internal/wsconfig/tier_routing_compat.go#L37-L53). Two cases:
  - A stored bundle named `prose-writer` keeps loading beside the role.
  - A stored user node named `prose-writer` keeps its unspecified sizes
    falling through to the caller, instead of acquiring the packaged
    `design:*` parent. This is the
    `if builtin && tierRolesAfterBundles[name]` branch in `newTierGraph`
    (`tier_routing.go`).

  This is the only `wsconfig` source edit. Tests mirror the `ops-runner`
  cases: add `prose-writer` to the role loop in `tier_routing_compat_test.go`,
  and add a pre-existing-user-node compatibility test modelled on
  `tier_routing_ops_compat_test.go`.
- **(2649) [announced, auto-confirmed] The label widening covers the
  localized onboarding surface only.**
  - The localized label and description of the `design` group are
    `js.onboarding.routing.sc.design.pill` and
    `js.onboarding.routing.sc.design.note`, and those are what change.
  - The Settings tier graph shows every group by its raw config key
    (`dashboard-settings-tiers-graph.js`). It keeps showing `design`, like
    the other seven groups, which keeps (2628)'s key unchanged on screen.
  - Citation: the lead's touch list for this ticket names only these two
    onboarding keys and states that the Settings graph needs no edit.

  Rejected: adding localized group labels to the Settings graph. That is a
  new UI feature across all 8 groups, beyond this ticket's relabel.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- `ai-docs/manuals/config-settings-ui.md` is consulted for its translation
  rule. No settings catalog or `dashboard-settings*` edit is planned
  ((2649)); a change that turns out to need one must follow that manual.
- No `TierGroups` key edit, no `config_registry.go` edit, and no ninth
  group ((2628)). Role discovery is frontmatter- and manifest-driven. The
  only `wsconfig` source edit is the `tierRolesAfterBundles` registration
  ((2648)).
- `ship-handler.md` is not edited, and `ship-handler` stays
  `delegates: false` ((2642)).
- Release notes are never made mandatory for downstream projects. The
  `lead-ship` rule fires only when the project's ship config calls for
  reader-facing release prose.
- Do not commit gitignored generated assets. Run
  `agents-plugin-tool/scripts/generate-package-assets.py` only to populate
  embedded assets for build and test verification.
- Out of scope:
  - a `prose-writer` skill shim (it is a rendered leaf, not a user-invoked
    skill)
  - changing `dashboard-onboarding-routing.js`'s `design` example request
    (`mockup-writer:medium`)
  - routing `explore` or review roles through `design`

## Prior Decisions

- 9ce62f010 (2026-11-18, commit): "ship-handler is role delegate, tier small, includes delegate-report; a lead-only step stops it as blocked and the lead resumes it" — bearing: supports
- 2bf2f6c03 (2026-11-18, commit): "keeping config order matters because a ship config's lead-only step can sit between delegate steps" — bearing: constrains
- 1bb17db20 (2026-12-03, commit): "a user node named orchestrate/critique/design now overlays the built-in group and is shown as a group." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | New prose-writer resource, manifest, dispatch playbooks, 11 locale tables, Go and Python tests. |
| scope.surface | cross-module | Resource metadata feeds role discovery, tier routing, dashboard descriptions, and dispatcher launches. |
| scope.new_public_symbol | yes | prose-writer is a new public playbook name and tier-role. |
| scope.new_type_contract | yes | New bounded prose assignment and lead-ship Lead steps task-block field. |
| scope.test_surface | existing | internal/wsrsrc/tier_roles_test.go, internal/mcp/playbook_golden_test.go, internal/wsi18n/playbook_test.go, agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py. |
| complexity.reuse_points | confirmed | Read delegate-report.md, ship-handler includes, delegate-implementer frontmatter, graph overlays, and manifest generators at HEAD e47f5ac63. |
| complexity.side_effect_risk | moderate | Four dispatch boundaries change executor and release handback behavior. |
| risk.correctness | high | A new built-in role can invalidate an existing same-named bundle without compatibility registration. |
| risk.fit | moderate | Prose versus mechanical work and release handback must match settled boundaries. |
| risk.test | moderate | Exhaustive counts, render regexes, synthetic fixtures, and all locale keys need coordinated checks. |
| risk.security_or_contract | high | Stored routing readability and delegated write authority cross existing contract boundaries. |

## Phases

### Phase 1: `prose-writer` playbook, manifest, `design` label widening, and inventory tests

Goal: the role exists, renders, routes through `design:*`, and is listed in
every role inventory, and the `design` group reads "Design & writing" in all
11 locales. No dispatcher names the role yet.

1. Add `agents-plugin-wsflow/rsrc/prose-writer/prose-writer.md` with the
   frontmatter in (2639) and a downstream-first body (`skill-authoring.md`
   reader model). The body covers:
   - **Scope.** Bounded reader-facing prose: release notes, announcements,
     user guides, tutorials, explanatory docs. The assignment governs.
   - **Inputs it expects.** Audience, purpose, target paths, source material
     (paths, commits, ranges, tickets), tone or terminology and locale
     constraints, verification, and a commit instruction when one applies.
   - **Research.** Read the cited sources and any project style or
     terminology guide named by the assignment or by the project's
     `AGENTS.md` Implementation Conventions. State facts only from sources.
     A claim it cannot source goes in `omitted:` and is never invented.
   - **Write boundary and commit rule** per (2640).
   - **Verify.** Run the assignment's checks, re-read the text against the
     audience and source facts, and keep identifiers, paths, numbers, and
     version strings verbatim.
   - **Return.** The `delegate-report` block, with `result` listing the files
     written, the verification output, and any commit.
2. Register the resource in `agents-plugin-wsflow/rsrc/manifest.json`
   through the shipped manifest generator (hashes regenerated, not
   hand-edited): from agents-plugin-tool run `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`. No mirror step is required; the two-tree generators are retired (ai-docs/manuals/wsflow-mirroring.md#L58-L79; agents-plugin-tool/internal/wsrsrc/wsrsrc_test.go#L894-L900).
3. i18n, all 11 tables under `agents-plugin-tool/internal/wsi18n/tables/`
   (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`,
   `zh-Hant`):
   - `js.onboarding.routing.sc.design.pill`: English `Design & writing`,
     Korean `디자인·작문`, and equivalent translations elsewhere.
   - `js.onboarding.routing.sc.design.note`: the leading phrase changes from
     "Visual design" to the design-and-writing equivalent (English
     `Visual design and reader-facing writing.`, Korean `시각 디자인과 문서
     작문.`). The fall-through sentence after it stays unchanged.
   - Add `js.tiers.playbook.prose-writer.description` per (2641).
4. Update the role inventories and tests:
   - the exhaustive role table in
     `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`
     (`"prose-writer": {"design:*", "medium"}`)
   - the exhaustive `design` membership and routed count (24 → 25; group count remains 8) in
     `agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go` (agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go#L14-L63)
   - the hardcoded role count in
     `agents-plugin-tool/internal/wsi18n/playbook_test.go` (28 → 29)
   - the other named tables are representative fixtures, not exhaustive inventories: `tier_groups_legacy_bundle_test.go` uses selected group/role pairs; `wsconfig/tier_routing_groups_test.go` has an 11-role fixture; `wsconfig/tier_routing_compat_test.go` uses selected legacy bundle pairs; `wsdashboard/testdata/tier-routing-model.test.cjs` constructs small synthetic graphs. Extend them for the compatibility scenarios in (2647), rather than for inventory parity (agents-plugin-tool/internal/mcp/tier_groups_legacy_bundle_test.go#L36-L44; agents-plugin-tool/internal/wsconfig/tier_routing_groups_test.go#L9-L22; agents-plugin-tool/internal/wsconfig/tier_routing_compat_test.go#L9-L17; agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-model.test.cjs#L185-L198)
   - a render-content contract entry for `prose-writer` in
     `playbook_golden_test.go`, pinning its write-boundary, no-commit-default,
     and source-only-facts phrases, the same way the `mockup-writer` entry
     does (agents-plugin-tool/internal/mcp/playbook_golden_test.go#L903-L910)
5. Add `prose-writer` to `tierRolesAfterBundles` in
   `agents-plugin-tool/internal/wsconfig/tier_routing_compat.go` ((2648)).
6. Compatibility tests per (2647) and (2648):
   - Add `prose-writer` to the legacy-bundle role loop in
     `wsconfig/tier_routing_compat_test.go`.
   - Add a pre-existing-user-node test modelled on
     `wsconfig/tier_routing_ops_compat_test.go`.
   - Otherwise prefer extending the existing
     `tier_groups_legacy_bundle_test.go`, `wsconfig/tier_routing_test.go`,
     and `agent_playbook_test.go` cases over adding new files.

Verification:

- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py &&
  python3 scripts/generate-package-assets.py --check`
- `go test ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wsconfig/...`
- `go test ./internal/mcp/ -run 'TierGroups|TierRole|Playbook|Manifest|AgentPlaybook|PiMCPOnly'`,
  covering `playbook_pi_mcp_only_test.go`; `manifest_shipped_test.go` belongs to wsrsrc and is covered by the package run above (agents-plugin-tool/internal/wsrsrc/manifest_shipped_test.go#L1-L25), and
  `wsi18n/keys_test.go` (run the latter under `./internal/wsi18n/...`)
- From agents-plugin-tool, `node --test internal/wsdashboard/testdata/tier-routing-model.test.cjs` if that file changed (agents-plugin-tool/internal/wsdashboard/testdata/tier-routing-model.test.cjs)
- `playbook.render(name: "prose-writer")` returns `recommended-tier:
  prose-writer:medium`, and `config.resolve_agent(tier:
  "prose-writer:medium")` traces through `design:medium`
- Visual check: the onboarding routing step shows the widened `design` pill without truncation or overflow in `en`, `de`, and `ko`. Settings currently displays the raw group name `design`, not an onboarding translation key (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js#L30-L36). Confirm it still shows `design` with `prose-writer` attached as a role node ((2649)). Record both observations in the Result.

### Phase 2: Dispatch boundaries route bounded prose leaves to `prose-writer`

Depends on Phase 1 (the role must render). Every edit is downstream-neutral
((2646)), states the division-of-labor rule (owner note on (2629)), and uses
the prose-leaf test in (2644).

1. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`,
   `### Spawning helpers`: add a bullet routing a reader-facing prose task to
   `prose-writer[:<size>]` through the existing bundled launch and its
   explicit-render fallback, with `authority: "workdir-write"` on hosted
   launches ((2645)), next to the `ops-runner` and explore bullets.
2. `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md`,
   `## Assignment`:
   - Split the current "hand edits of source, tests, docs, or configuration →
     `delegate-implementer`" bullet. Code, tests, and mechanical doc or
     config edits stay with `delegate-implementer`, and the existing
     `:design:` UI override stays unchanged.
   - Reader-facing prose deliverables go to `prose-writer`, through hosted
     `agent.spawn_playbook(playbook: "prose-writer[:<size>]", …, authority:
     "workdir-write")` with the native or fallback explicit render.
   - A task that needs both is split into two assignments: code first, then
     prose against the landed change.
3. `agents-plugin-wsflow/rsrc/ticket-worker/ticket-worker.md`, `##
   Implement`: when the phase includes a bounded reader-facing prose
   deliverable and the worker can spawn, it may render `prose-writer:<size>`
   and spawn it by `{{.SpawnIdiom}}` for that leaf only. The worker keeps
   the code edits, integration, verification, commit, and `### Result`.
   Otherwise it writes the prose itself.
4. `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md`,
   the leaf-dispatch step (`Run leaves one at a time`): add `prose-writer`
   next to `delegate-implementer` and its `:design:` override. The text
   says:
   - A phase may dispatch code leaves to `delegate-implementer` and prose
     leaves to `prose-writer`, serially on the warm worktree.
   - Each prose leaf gets the ticket path, branch, exact prose files, source
     material, verification, and a commit instruction ((2640)).
   - The orchestrator keeps integration, verification, review, commit
     ordering, and `### Result`.
5. `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`, `## Execute` step 1:
   add the `Lead steps:` task-block line and the handback procedure in
   (2642), placed so that the prose is authored before the config's final
   tests and release-head freeze. Do not edit `ship-handler.md`.
6. Tests and goldens:
   - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`: extend
     the elevated-worker, `lead-delegate`, and hosted/native-fallback
     contracts to assert the `prose-writer` routing. Assert the "never a
     mixed code+prose leaf" rule in both worker playbooks and in
     `lead-delegate`, `workdir-write` on the hosted `prose-writer` launches,
     and the `lead-ship` `Lead steps:` task-block line with its
     resume-after-prose order.
   - Regenerate
     `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden`
     with `WS_REGEN_HARNESS_WORDING_GOLDEN=1`, and review the diff.
   - Update `playbook_golden_test.go` render or wording contracts only where
     the edited playbooks' pinned phrases changed.

Verification:

- `cd agents-plugin-wsflow && python3 -m pytest tests/test_skill_dispatch_contracts.py`
- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py --check &&
  go test ./internal/mcp/ -run 'HarnessWording|PlaybookPrintGolden|PlaybookRenderGolden|MockupBaseContract|SpawnIdiom|PiMCPOnly'`
  The regex uses the actual `TestPlaybookPrintGolden*` and `TestPlaybookRenderGolden*` names; no `PlaybookGolden` test exists (agents-plugin-tool/internal/mcp/playbook_golden_test.go#L268-L368, agents-plugin-tool/internal/mcp/playbook_golden_test.go#L648).
- Render `lead-delegate`, `ticket-worker`, `ticket-worker-elevated`,
  `lead-workflow-manual`, and `lead-ship` for one hosted and one native
  harness. Confirm the hosted-only blocks carry `workdir-write` and the
  rendered text has no repository-specific paths ((2646)).
