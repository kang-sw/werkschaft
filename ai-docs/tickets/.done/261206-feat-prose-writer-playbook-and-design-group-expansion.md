---
title: "prose-writer 작문 플레이북 도입 및 design 그룹 UI 확장(디자인·작문)"
related:
  261126-feat-ws-lead-mockup-and-multifile-panel: precedent; introduced the `mockup-writer` render playbook (the only other `design:*` role) whose frontmatter, tier, and inventory registration this ticket mirrors
  261204-feat-tier-routing-triage-group-split: precedent; last change to the tier-group/role inventory, onboarding routing copy, and compatibility tests this ticket touches again
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 6b87178aa3b0d085
completed: 2026-12-06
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
  `delegates: true`. The rule:
  - Never hand `prose-writer` a mixed code-and-prose leaf, and never make it
    the sole executor of a phase that also changes code. Split the work so
    code, tests, and mechanical doc or config edits go to
    `delegate-implementer`, and bounded reader-facing prose leaves (release
    notes, announcements, user guides, explanatory docs) go to
    `prose-writer`.
  - The dispatching ticket worker or lead keeps integration, verification,
    review, commit, and `### Result` ownership.

  Per (2651), each boundary's shipped wording is its verbatim block in
  `## Binding Prose Contract`, not a restatement of this note:
  - `lead-workflow-manual` carries the short form ("Keep code, tests, and
    mechanical edits on implementation playbooks.").
  - `lead-delegate`, `ticket-worker`, and `ticket-worker-elevated` carry the
    split rule.
  - `ticket-worker` states the ownership it keeps. `ticket-worker-elevated`
    keeps ownership through its existing spine, leaf-hand-off, and Verify
    text.
  - `lead-ship`'s handback covers a prose-only step.
- **(2650) Lock the exact shipped prose before `/lead-run`
  (owner-confirmed, `(2650)=a`).** The `prose-writer.md` file and the
  before/after wording at the four dispatch boundaries are fixed verbatim in
  `## Binding Prose Contract`. Implementation copies them byte-for-byte. Any
  wording change needs a new owner decision. The ticket was on HOLD until
  this amendment.
- **(2651) The compressed v2 contract is approved as written
  (owner-confirmed, `(2651)=ok`).** v2 is about 60% shorter than v1. It
  leaves launch boilerplate to `lead-workflow-manual.md`, so the other
  boundaries refer to the manual's bundled launch instead of repeating
  hosted `agent.spawn_playbook` / fallback blocks. Where an earlier decision
  in this ticket describes shipped text in more detail than the verbatim
  block, the decision records the reasoning and the verbatim block decides
  the shipped wording. The amendments to (2640), (2642), (2645), and the
  division-of-labor note follow from this decision.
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

  The shipped form is the `**Prose boundary.**` and `**Verify & report.**`
  bullets of Contract §1 ((2651)):
  - Generated assets are excluded because only the named prose files may be
    edited.
  - Reporting uncommitted changed paths falls under the `delegate-report`
    `result`.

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

  The shipped text is exactly Contract §5 ((2651)). Items 4 and 5 describe
  how the lead runs it and are not shipped text. The lead's `prose-writer`
  assignment is the usual `lead-delegate` assignment (outcome, inputs,
  verification, return boundary). For this step, that means the step's
  text, the version, the release range, and the step's own verification and
  commit instruction.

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
  Per (2651), the literal value is stated in only two places:
  - `lead-workflow-manual`. Its `prose-writer` bullet says "the same bundled
    launch and write authority", which takes on the `ops-runner` bullet's
    explicit `authority: "workdir-write"` on both spawn forms.
  - `lead-ship`'s handback, which writes `authority: "workdir-write"`.

  `lead-delegate` ("the manual's bundled launch with write authority"),
  `ticket-worker` ("with write access"), and `ticket-worker-elevated` refer
  to that rule instead of repeating hosted-only launch blocks.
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

## Binding Prose Contract

Owner-approved v2 wording ((2650), (2651)). Copy the text exactly:
- §1 is the full file.
- In §2–§5, `+` lines are added and `-` lines are removed. Unmarked lines
  are existing context that must stay unchanged.
- The `... (keep existing ...) ...` line in §3 stands for the unchanged rest
  of the `delegate-implementer` bullet.

Anchors were checked against HEAD `eefb2ffe7`.

### §1. New playbook: `agents-plugin-wsflow/rsrc/prose-writer/prose-writer.md`

~~~markdown
---
description: Write or revise bounded reader-facing prose and report the result.
kind: render
role: implementer
tier: medium
tier-role: prose-writer
tier-parent: design:*
delegates: false
includes:
  - delegate-report
---
# Prose Writer

Follow the assignment's audience, scope, sources, and return boundary.

- **Sources only.** Read cited files, diffs, tickets, and style guides. Keep identifiers, paths, flags, numbers, and versions verbatim; put unverifiable claims in `omitted:`.
- **Reader-first.** Lead with what matters to the audience. Cut hype, filler, and redundant recaps. Match the target file's structure and terminology; localize idiomatically instead of translating word-for-word.
- **Prose boundary.** Edit only the named prose files — never code, tests, build, or config. If accuracy requires a change outside them, report it in `omitted:` or stop `blocked`. Work in the given checkout (no raw `git worktree add`). Commit only if the assignment names a branch and asks to commit.
- **Verify & report.** Run named checks, re-read once against sources, and end with `delegate-report`.
~~~

### §2. Boundary 1: `lead-workflow-manual.md`, `### Spawning helpers`

Insert directly below the `ops-runner` bullet (after its last line, before
the blank line and the explore bullet):

~~~diff
 - Running and reading project commands → `ops-runner[:<size>]` through
   the bundled launch below. Hosted launches pass `authority: "workdir-write"`
   explicitly on both `agent.spawn_playbook` and its `agent.spawn` fallback;
   native subagents use the host's write-capable permissions for the checkout.
+- Reader-facing prose (release notes, guides, announcements, tutorials) →
+  `prose-writer[:<size>]` via the same bundled launch and write authority.
+  Keep code, tests, and mechanical edits on implementation playbooks.
~~~

### §3. Boundary 2: `lead-delegate.md`, `## Assignment`

The rewrapped first two lines of the `delegate-implementer` bullet. The new
bullet goes after the end of that bullet ("Write the reserved plan first as
described below.") and before `- Anything else → delegate-report`:

~~~diff
-- Hand edits of source, tests, docs, or configuration → explicitly render
-  `delegate-implementer` using
+- Hand edits of source, tests, mechanical docs, or configuration → explicitly
+  render `delegate-implementer` using
   ... (keep existing :design: UI override & plan reservation text intact) ...
+- Bounded reader-facing prose → `prose-writer[:<size>]` via the manual's
+  bundled launch with write authority. Split mixed code-and-prose tasks:
+  code first (`delegate-implementer`), then prose against the landed change.
~~~

### §4. Boundary 3: `ticket-worker.md` `## Implement` and `ticket-worker-elevated.md` `## Implement` step 3

`ticket-worker.md` already declares the `SpawnIdiom` variable, and so does
`ticket-worker-elevated.md`.

~~~diff
# ticket-worker.md (## Implement)
 2. Edit and verify using the project's build and test commands (from project
    docs, cited manuals, or build configuration). Resolve every warning your
    change introduces.
+3. For a bounded reader-facing prose deliverable (when you can spawn), render
+   and spawn `prose-writer:<size>` by {{.SpawnIdiom}} with write access; keep
+   code, tests, integration, verification, commit, and `### Result` with you.
+   Never send mixed code-and-prose work to `prose-writer`.
~~~

~~~diff
# ticket-worker-elevated.md (## Implement step 3)
    A leaf whose primary deliverable is UI, visual, or interactive
    behavior (including a mixed leaf where that behavior dominates) renders
    `delegate-implementer:design:<size>`; logic, backend, and data leaves keep
-   the default group. Spawn by {{.SpawnIdiom}} using
+   the default group. Bounded reader-facing prose leaves render
+   `prose-writer:<size>` (split mixed code-and-prose work into separate code
+   and prose leaves; never assign a code phase to `prose-writer`). Spawn by
+   {{.SpawnIdiom}} using
~~~

The existing step 3 text after `using` (the rendered path, tier and
bindings, and "Give each leaf the ticket path, branch name, exact files,
spine, and verification. Each leaf builds, tests, and commits on the shared
branch") stays unchanged. It applies to prose leaves too, which covers
(2640)'s commit instruction for a serial leaf.

### §5. Boundary 4: `lead-ship.md`, `## Execute` step 1 (`ship-handler.md` unchanged)

~~~diff
-   Resolves: <follow-up ids> | none.
+   Resolves: <follow-up ids> | none. Lead steps: <step names> | none.
    ```

    It runs the config's steps in the config's order and returns version,
    tag, and each command's full output. `blocked` on a step that needs a
    capability only you hold, such as a lead-only tool → run that step, send
    its output to the same agent, and it continues from there.
+   List any reader-facing release prose step in `Lead steps:`; when `blocked`
+   there, run `prose-writer` in the release checkout (`authority: "workdir-write"`)
+   and return the result to resume the handler.
~~~

## Phases

### Phase 1: `prose-writer` playbook, manifest, `design` label widening, and inventory tests

Goal: the role exists, renders, routes through `design:*`, and is listed in
every role inventory, and the `design` group reads "Design & writing" in all
11 locales. No dispatcher names the role yet.

1. Add `agents-plugin-wsflow/rsrc/prose-writer/prose-writer.md` with exactly
   the text of Contract §1 ((2650)). It carries (2639)'s frontmatter, (2641)'s
   `description`, and (2640)'s boundary. Do not add, reword, or reflow
   anything. Where a downstream reader needs more (inputs, assignment shape),
   the assignment and the included `delegate-report` supply it.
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
     does. Pin these Contract §1 substrings: `Edit only the named prose
     files`, `never code, tests, build, or config`, `Commit only if the
     assignment names a branch and asks to commit`, and `put unverifiable
     claims in` (agents-plugin-tool/internal/mcp/playbook_golden_test.go#L903-L910)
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
- `agents-plugin-wsflow/rsrc/prose-writer/prose-writer.md` is byte-identical
  to the Contract §1 block, with the fence lines excluded and one trailing
  newline. Record the comparison command in the Result.
- `playbook.render(name: "prose-writer")` returns `recommended-tier:
  prose-writer:medium`, and `config.resolve_agent(tier:
  "prose-writer:medium")` traces through `design:medium`
- Visual check: the onboarding routing step shows the widened `design` pill without truncation or overflow in `en`, `de`, and `ko`. Settings currently displays the raw group name `design`, not an onboarding translation key (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js#L30-L36). Confirm it still shows `design` with `prose-writer` attached as a role node ((2649)). Record both observations in the Result.


### Result (f35540b49) - 2026-12-06

Implemented the exact 1,106-byte Contract §1 resource and generated manifest
registration. The role is a non-delegating implementer, defaults to medium,
includes delegate-report, and inherits design:*. Inventories now account for
29 roles, 25 routed roles, and the same eight groups. All 11 locale tables
carry the widened onboarding pill/note and the localized role description;
the existing fall-through sentence is preserved.

Compatibility remains T0 in both directions. No stored keys, serialized shape,
or resolver algorithms change. At the assigned base and this head,
agents-plugin-tool/internal/wsconfig/tier_routing.go:364-395 builds packaged
roles and treats an unknown stored slug as a user node. Lines 385-390 remove
the packaged parent for a previously stored newly added role. Registering the
slug in tier_routing_compat.go:22-24 also preserves legacy bundle validation
(lines 37-53) and dangling project bundle references (lines 177-202).
TestLegacyBundleNamedAfterNewRole covers both bundle shapes and save
round-trips; TestLegacyProseWriterNodeKeepsUserFallthrough compares old-role
and current-role graphs at every size for Codex/Pi callers;
TestProseWriterOverridesAreIndependentAndOldReaderLoads verifies the older
inventory loads the new user node without moving mockup-writer or ticket-worker.
Unstored roles retain the design parent.

Verification (commands run from agents-plugin-tool/ unless stated):

- WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest:
  PASS.
- python3 scripts/generate-package-assets.py and its --check mode: PASS.
  Generated assets remain ignored.
- env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsrsrc/...
  ./internal/wsi18n/... ./internal/wsconfig/...: PASS.
- env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/mcp -run
  'TierGroups|TierRole|Playbook|Manifest|AgentPlaybook|PiMCPOnly|HarnessWording|MockupBaseContract|SpawnIdiom':
  PASS.
- Additional MCP -race selection
  'PackagedTierGroupOverrides|ConfigTuneKeepsALegacyGroupBundleThroughUnrelatedSaves'
  and wsconfig -race selection 'ProseWriter': PASS.
- TestAgentPlaybookProseWriterRenderAndRouting calls playbook.render and
  config.resolve_agent: strict hosted rendering returns recommended-tier:
  prose-writer:medium; default trace is prose-writer:medium -> design:medium
  -> medium -> codex.medium, and a design override routes through Claude.
  Native rendering retains medium.
- Full Contract §1 byte comparison: PASS at repository root using
  python3 -c 'from pathlib import Path; t=Path("ai-docs/tickets/ready/261206-feat-prose-writer-playbook-and-design-group-expansion.md").read_text(); assert Path("agents-plugin-wsflow/rsrc/prose-writer/prose-writer.md").read_bytes()==t.split("~~~markdown\n",1)[1].split("~~~",1)[0].encode()'.
  This compares the entire fence body, including its single trailing LF.
- node frontend/build.mjs --install: PASS, 33 ignored bundles built.
  npm run --prefix frontend typecheck and
  node --test --test-reporter=dot 'frontend/src/**/*.test.ts': PASS.
- env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...: PASS.
- TestProseWriterRoutingBrowser: PASS against a disposable production daemon
  with cached Chromium. English, German and Korean onboarding pills fit at
  1440 and 1024 pixels without truncation or overflow. Settings retains raw
  design with prose-writer attached. Captures:
  /private/tmp/prose-writer-261206-shots/{en,de,ko}-{1440,1024}.png and
  {en,de,ko}-settings.png. Inspected the three 1024 captures and
  en-settings.png; labels are readable and the role edge is visible.
- LF-only changed files, authored code below 40,960 bytes, zero added
  time.Sleep/time.After, git diff --check, and TestTestwaitRatchet: PASS.
  Largest changed authored code: playbook_golden_test.go, 38,473 bytes.

Decisions: used existing strict hosted recommendation mode to check the role
token. Compatibility recommendation mode and native behavior are unchanged.
Native fixtures clear hosted forwarding credentials. Browser locale contexts
reuse authenticated cookies because the fixture login link is single-use.

Independent code-review-lite over
98f732ff3f155a19a4f6721de0bc4330493d00e3..f35540b49c7b88568806480583a40f97ff22001a:
CLEAN, no Critical or Important findings. Full report:
/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/02f68c26-01-findings.md

Unresolved: none. Omitted: no frontend graph-model fixture edit was needed;
the real Settings renderer and production backend provide acceptance coverage.

### Phase 2: Dispatch boundaries route bounded prose leaves to `prose-writer`

Depends on Phase 1 (the role must render). Steps 1–5 apply the Contract
§2–§5 diffs exactly ((2650)). No hosted-only or native-only launch block
is added for `prose-writer`; launch details come from the manual ((2645),
(2651)). The verbatim text already meets (2644), (2646), and the
division-of-labor note, so do not add wording to restate them.

1. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`,
   `### Spawning helpers`: apply Contract §2.
2. `agents-plugin-wsflow/rsrc/lead-delegate/lead-delegate.md`,
   `## Assignment`: apply Contract §3. The rest of the
   `delegate-implementer` bullet stays as it is: `playbook.render` call,
   `plan_stem` context, `:design:` UI override, `root_override`, launch
   bindings, and reserved plan.
3. `agents-plugin-wsflow/rsrc/ticket-worker/ticket-worker.md`,
   `## Implement`: apply Contract §4 (`ticket-worker.md` block) as a new
   step 3.
4. `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md`,
   `## Implement` step 3 (`Run leaves one at a time`): apply Contract §4
   (`ticket-worker-elevated.md` block).
5. `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`, `## Execute` step 1:
   apply Contract §5 ((2642)). Do not edit `ship-handler.md`.
6. Tests and goldens:
   - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`:
     - Contract §3 rewords the bullet that
       `test_elevated_worker_delegates_implementation_with_routed_render`
       splits on (`- Hand edits of source, tests, docs, or configuration`).
       Change that anchor to `- Hand edits of source, tests, mechanical
       docs, or configuration`, and keep the slice ending at
       `- Anything else`.
     - `test_command_delegation_routes_before_hand_edits_with_write_authority`
       splits on `- Hand edits` and keeps working unchanged.
     - Extend the elevated-worker, `ticket-worker`, `lead-delegate`,
       `lead-workflow-manual`, and `lead-ship` contracts to assert the
       verbatim `prose-writer` lines:
       - the mixed-work rule: `Never send mixed code-and-prose work to
         \`prose-writer\`` (ticket-worker), `split mixed code-and-prose work
         into separate code` (elevated), and `Split mixed code-and-prose
         tasks` (lead-delegate)
       - write authority: `via the same bundled launch and write authority`
         (manual), `bundled launch with write authority` (lead-delegate), and
         `(\`authority: "workdir-write"\`)` (lead-ship)
       - the `lead-ship` task-block line `Lead steps: <step names> | none`
         placed before the handback sentence, which ends `return the result
         to resume the handler`
     - Assert that `ship-handler.md` does not contain `Lead steps`.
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
  harness. Confirm that:
  - every Contract §2–§5 `+` line appears byte-for-byte in both renders,
    with `{{.SpawnIdiom}}` expanded per harness
  - the `ops-runner` bullet that §2 relies on for `workdir-write` is
    unchanged
  - the rendered text has no repository-specific paths ((2646))


### Result (f35540b49) - 2026-12-06

Applied Contract §2-§5 verbatim to the workflow manual, lead-delegate,
ordinary/elevated ticket workers, and lead-ship. Bounded reader-facing prose
uses the new leaf; code and mechanical work retain their existing executor
and mixed work is split. The ship task block carries Lead steps, and the
lead resumes the same handler after writing release prose.
ship-handler.md is byte-unchanged and remains non-delegating.

Verification:

- From agents-plugin-wsflow/, uv run --offline --with pytest python -m pytest
  tests/test_skill_dispatch_contracts.py: PASS, 15 tests. Default Python
  lacks pytest; cached uv supplies it.
- At repository root, python3 -m unittest discover -s agents-plugin-wsflow/tests:
  PASS, 208 tests with three existing skips.
- From agents-plugin-tool/, WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test
  ./internal/mcp -count=1 -run TestHarnessWordingGolden: PASS. Reviewed all
  three golden diffs: only the approved three-line prose dispatch bullet changes.
- The combined MCP -race command recorded in Phase 1 passed all required
  harness wording, print/render goldens, mockup base, spawn idiom and
  Pi MCP-only contracts.
- TestPlaybookProseDispatchRendersHostedAndNative checks all five edited
  playbooks through hosted and native renders, resolves template variables,
  and rejects repository-specific paths. Python contracts pin mixed-work
  boundaries, write authority, task-block ordering, unchanged ship-handler,
  and the return-to-handler sentence.
- Source diff and independent review confirm every added Contract §2-§5 line
  matches exactly and the preceding ops-runner authority bullet is unchanged.
  No additional launch boilerplate was introduced.
- Package-assets --check, LF/code-size/timer checks, and git diff --check:
  PASS, as recorded above.

Independent review: CLEAN, same exact base/head range and full report as
Phase 1. Its fresh-reader audit found the new prose leaf understandable;
assignment-supplied inputs and the compact included report are intentional
under approved decision (2651), with no implementation drift.

Decisions: none beyond the approved contract.
Unresolved: none. Omitted: push, merge, release and worktree release remain
with the lead, as assigned.
