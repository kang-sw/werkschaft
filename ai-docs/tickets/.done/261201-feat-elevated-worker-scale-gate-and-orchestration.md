---
title: "ticket-worker-elevated 오케스트레이션 우선 자세, delegate-implementer 티어 라우팅, 2축(난이도·규모) 워커 선택 게이트"
related:
  261130-feat-ws-agent-spawn-inline-playbook: "coordination: its Phase 2 spawn-guidance sweep edits the same lead-run.md / ticket-worker-elevated.md wording (keeping the elevated delegate-implementer leaf and lead-delegate on playbook.render + agent.spawn); whichever lands second rebases its prose onto the other. Not a prerequisite."
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 20de3c051bf848cb
sage-review-completeness-reviewed: 20de3c051bf848cb
completed: 2026-12-01
---

# Elevated worker scale gate, orchestration-first posture, and routed delegate-implementer leaves

## Background

Three defects in the ticket-run worker surface reinforce each other:

1. **Elevated workers write whole features directly.** `ticket-worker-elevated`
   Implement step 3 (`agents-plugin/rsrc/ticket-worker-elevated/ticket-worker-elevated.md:56-59`)
   ends "hard, high-leverage, or non-decomposable work stays with you (a ticket
   with no clean mechanical leaf runs direct)". That clause is a broad escape
   hatch: elevated workers routinely judge a multi-file feature
   "high-leverage" and implement it in their own context, which defeats the
   mini-lead posture the body's intro (`:18-21`) describes.
2. **Leaves bypass tier routing.** Step 3 (`:48-53`) renders
   `delegate-implementer`, then resolves a model with
   `config.resolve_agent(tier)` and spawns with the resolved model name.
   `delegate-implementer` declares no `tier:` / `tier-role:` / `tier-parent:`
   (`agents-plugin/rsrc/delegate-implementer/delegate-implementer.md`
   frontmatter), so it has no node in `agent.tier_routing` and a project's
   `implement:*` routing never reaches it.
3. **Difficulty and scale share one axis.** `lead-run.md:52-56` maps the
   Risk Rubric tier straight to a worker: `large` risk always picks
   `ticket-worker-elevated`, even for a bounded one-phase change a direct
   worker at `large` handles better, and a low-risk but sprawling multi-phase
   ticket gets the direct `ticket-worker`. The `next: retry` cells
   (`:54-56`, rule `:112-115`) inherit the same conflation.

## Decisions

Owner decisions, recorded verbatim (2026-12-01):

- `(1980)=a` (2026-12-01): Create a ticket fixing `delegate-implementer` tier routing + spawn wording + `ticket-worker-elevated` orchestration posture + 2-axis scale gate.
- `(1981)=a` (2026-12-01): **`ticket-worker-elevated` leans orchestration-first with a strict minimal direct-edit exception.** Multi-file feature implementation, tests, and mechanical slices delegate serially to `delegate-implementer` leaves (sized `small` / `medium` / `large` by leaf difficulty) by default; `ticket-worker-elevated` focuses on decomposition, interface/contract review, leaf coordination, integrated verification, and recording `### Result` / closing the ticket. Direct code edits by `ticket-worker-elevated` are strictly limited to (1) small interface/contract/type spine definitions needed to unblock leaves cleanly, or (2) tiny single-file / integration-glue fixes where spawning a leaf clearly costs more than editing directly. Remove the broad "high-leverage / runs direct" escape hatch that currently causes elevated workers to write whole multi-file features directly.
- `(1982)=a` (2026-12-01): **Wire `delegate-implementer` into `agent.tier_routing` under `implement:*`.** Add `tier: medium`, `tier-role: delegate-implementer`, `tier-parent: implement:*` to `agents-plugin/rsrc/delegate-implementer/delegate-implementer.md` (and `agents-plugin-wsflow/rsrc/` mirror), register `delegate-implementer` in `shippedTierRoleInventory` (`agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`), and update `ticket-worker-elevated.md` (and `/lead-delegate` if needed) so leaves render with `tier_override: small | medium | large` and spawn using the returned `delegate-implementer:<size>` role tier (walking `delegate-implementer:<size> -> implement:<size> -> <size>`) instead of bypassing routing via `config.resolve_agent(tier)` + resolved model name.
- `(1983)=a` (2026-12-01): **Separate difficulty gate (`ticket-worker`, `medium..large`) from scale gate (`ticket-worker-elevated`, `large..xlarge`) via an explicit 2-axis `scale: bounded | large` signal** in `risk-rubric.md`, `ticket-classifier.md`, and `lead-run.md`:
  - Axis 1 (difficulty/risk via `risk-rubric`): `tier: medium | large | xlarge`
  - Axis 2 (scale/decomposability): `scale: bounded | large` (`large` when 2+ remaining phases are to be driven in one cycle, or a single remaining phase spans cross-module/multi-layer surfaces with multiple independently verifiable seams; `bounded` when the work fits cleanly in one direct worker context)
  - Selection mapping:
    - `scale: bounded` + `medium` -> `ticket-worker` (`medium`)
    - `scale: bounded` + `large` -> `ticket-worker` (`tier_override: large`)
    - `scale: large` + `medium | large` -> `ticket-worker-elevated` (`large`)
    - `xlarge` risk (any scale) -> `ticket-worker-elevated` (`tier_override: xlarge`)
- `(1984)=a` (2026-12-01): **`next: retry` escalation stays on the scale axis first** (keeping the 1-retry-per-run cap in `lead-run.md`):
  - `ticket-worker (medium)` retry -> `ticket-worker` (`tier_override: large`), or `ticket-worker-elevated` (`large`) if failure was context/scope overload
  - `ticket-worker (large)` retry -> `ticket-worker-elevated` (`tier_override: xlarge`)
  - `ticket-worker-elevated (large)` retry -> `ticket-worker-elevated` (`tier_override: xlarge`)
- Owner prose-budget directive (2026-12-01): `agents-plugin/rsrc/lead-run/lead-run.md` is carefully prose-optimized; do NOT bloat `lead-run.md` prose. Keep edits to `lead-run.md` ultra-compact (update the existing compact selection/retry table and a minimal phrase only; keep the `scale:` rubric definition in `risk-rubric.md` / `ticket-classifier.md`).

Technical notes (drafting choices that follow from the decisions above):

- **Spawn with the tier and bindings the render returns** over naming
  `delegate-implementer:<size>` literally in shipped text - a fact correction
  that keeps the intent of `(1982)`. For a daemon-agent caller the render
  computes `delegate-implementer:<size>` (`agents-plugin-tool/internal/mcp/playbook_render.go:250-253`,
  `roleRecommendedTier`) and walks it
  `delegate-implementer:<size> -> implement:<size> -> <size>`, then rewrites
  the slot terminal into a form an older binary reads: the bare size on
  fallthrough, `<harness>.<size>` when a mapping moves it, the role form only
  for a bundle terminal or an unusable graph
  (`agents-plugin-tool/internal/mcp/tier_routing.go:206-231`,
  `withRecommendedRenderBindingFor`); a native caller gets the bare size.
  `tier_override` accepts a bare size only; a role-shaped override is refused
  (`agents-plugin-tool/internal/mcp/tier_routing_test.go:116-124`). So the
  elevated body says "render with `tier_override: <size>`, spawn with the
  tier and bindings the render returns", matching the lead manual's rules
  (`agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:101-103,111-112`);
  a native spawn idiom that takes a model reads the render's
  `recommended-model:` / `recommended-reasoning-effort:` lines
  (`agents-plugin-tool/internal/mcp/tier_routing.go:223-229`).
  Rejected: shipping the literal `delegate-implementer:<size>` form - wrong
  for native callers and for remapped graphs.
- **Context/scope overload is judged by the lead from the worker's existing
  `blocker` / `retry_context` report fields** over adding a new stop-protocol
  field - the protocol's retry triggers (non-convergence, unresolved
  Critical; `agents-plugin/rsrc/worker-stop-protocol.md:128-135`) already
  carry the reason, and a new field would widen a contract `(1984)` does not
  ask to change. Rejected: a `retry_reason:` report field.
- **`lead-delegate` passes its difficulty size as `tier_override` when it
  renders `delegate-implementer`** - announced consequence of `(1982)`: once
  the playbook declares `tier: medium`, the manual's rule "a rendered
  playbook → the tier its render recommends, passed as returned"
  (`lead-workflow-manual.md:111-112`) would pin every lead-delegate executor
  to `medium`; `lead-delegate.md:36` ("Tier: the workflow manual's tier
  rule") must instead pick the size by that rule's size anchors
  (`lead-workflow-manual.md:121-130`) and pass it through the render.
  `delegate-report` declares no tier and keeps today's wording.
- **Hard or non-decomposable work goes to a `large` leaf, not to the
  elevated worker** - consequence of `(1981)` (leaves "sized `small` /
  `medium` / `large` by leaf difficulty"; direct edits limited to the two
  exceptions). The body's intro (`ticket-worker-elevated.md:18-21`,
  "keeping the interface and hard core in your context") and step 2
  (`:41-45`, "Own the spine and hard core") change with step 3 so no other
  line reopens the escape hatch.

## Constraints

- **Prose budget (owner directive above).** `lead-run.md` changes are only:
  the worker table (`:52-56`) re-keyed by tier and scale with its retry
  cells, the classifier phrase "Use its `tier:` to pick the worker row"
  (`:47`) gaining `scale:`, and step 4's "plus `tier_override: xlarge` when
  the row pairs it" (`:62-64`) generalized to the row's `tier_override`. No
  new paragraph; the `scale:` definition lives in `risk-rubric.md`, which
  `lead-run.md` and `ticket-classifier.md` include.
- **skill-authoring** (`ai-docs/manuals/skill-authoring.md`): Layer Model
  (`:27`) - rubric text in the shared include, selection in `lead-run`,
  posture in the worker body; Rule Tests (`:70`) - each new line
  non-redundant and resolvable downstream; Fresh-reader audit (`:136`) on
  every changed playbook before it lands; Mirror sweep (`:155`).
- **wsflow-mirroring** (`ai-docs/manuals/wsflow-mirroring.md:282-290`):
  after the canonical `agents-plugin/rsrc/` edits run, in order, from
  `agents-plugin-tool/`:
  `WSRSRC_REGEN=1 go test ./internal/wsrsrc/... -count=1 -run TestGenerateRealManifest`
  then
  `WS_REGEN_WSFLOW_RSRC=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateWsflowRsrcMirror`.
  No `agents-plugin/skills/` file changes, so the skills manifest gate does
  not apply.
- **shipped-surface-boundary** (`ai-docs/manuals/shipped-surface-boundary.md:18-38`):
  shipped playbook text names no repository ticket stem, decision ID, commit
  hash, or this repository's layout; the decision IDs above stay in this
  ticket and in test comments only.
- **release-compatibility: T0 transparent** (`ai-docs/manuals/release-compatibility.md:62`):
  - Playbooks are daemon-owned: the daemon serves its own embedded
    playbooks and includes (`release-compatibility.md:24-29`), so an older
    daemon keeps serving its older, tier-unaware text and an older plugin's
    skills meet the new daemon's text unchanged. The only rsrc-shape
    addition is three frontmatter fields of an existing kind.
  - A routing node named `delegate-implementer` stored for the new daemon
    reads on an older daemon as a user node, not an error: a node that is not
    a packaged role becomes a `TierNodeUser`
    (`agents-plugin-tool/internal/wsconfig/tier_routing.go:329-338`),
    `validate` refuses only reserved names (`:398-405`), and
    `DisallowUnknownFields` applies to top-level members, not node names
    (`:122-133`); storage is unchanged (scenario row 20,
    `release-compatibility.md:126`).
  - Residual: a role-form recommended tier (bundle terminal only) carried
    across a mid-session daemon downgrade names a node the older graph lacks
    and is refused before spawn (`wsconfig/tier_routing.go:683-686`) - the
    existing residual pinned by `TestRenderedTierSurvivesDaemonRollbackBeforeSpawn`
    (`agents-plugin-tool/internal/mcp/tier_routing_test.go:422-444`), no
    write, no new behavior.
  - No MCP tool, argument, or stored shape changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin/rsrc/`, `agents-plugin-wsflow/rsrc/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin/rsrc/`, `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- 260911-refactor-lead-run-ticket-only-delegate-implementer (2026-09-11, Decisions): "New `delegate-implementer` playbook: a tier-unaware minimum floor." (pinned by `test_delegate_implementer_is_tier_unaware`; the ticket's `(1982)` states it supersedes this) — bearing: superseded by `(1982)`; the pin inverts in Phase 1
- 260911-refactor-lead-delegate-executor-tier-resolution (2026-09-11, Decisions): "Tier resolution is mandatory, not advisory (D1). The delegate must resolve its executor model through `config.resolve_agent(tier)` rather than naming a model directly." — bearing: constrains; mechanism superseded by `(1982)`, intent kept: the executor still spawns by a tier, never a named model, and the tier now comes through the routed render (`tier_override` → returned tier), which is the manual's rule for rendered playbooks (`lead-workflow-manual.md:111-112`); D1's cost control is preserved because the lead still chooses the size
- 261113-fix-ws-playbook-spawn-idiom-and-delegate-resolve-agent (2026-11-13, ticket): "`ticket-worker-elevated` tells the worker to call `config.resolve_agent`" (origin of the elevated leaf-model step that `(1982)` replaces with routing) — bearing: superseded by `(1982)` for the elevated leaf
- 260910-refactor-risk-route-worker-tier-medium-large and 260915-refactor-lead-run-dispatch-time-tier-judgment (.done): the lead grades risk at dispatch time with the Risk Rubric, directly or via `ticket-classifier` — bearing: supports; `(1983)` adds the scale axis beside the tier
- 260919-feat-mini-lead-intra-ticket-orchestration (2026-09-20, d0c4e53b): "collapsed the byte-identical ticket-worker trio into two divergent bodies (direct ticket-worker + orchestrating elevated mini-lead)" — bearing: supports
- 261130-feat-ws-agent-spawn-inline-playbook (2026-11-30, Decisions): "exclude delegate-implementer and all plan-reserving playbooks from inline spawning; retain explicit lead-delegate render, author reserved plan, then spawn path." — bearing: constrains
- 222ab04b (2026-11-19, commit): "Compressed risk-rubric.md (441 -> 191 words) as a single source included by both lead-run and ticket-classifier; rendered lead-run dropped from 1,783 to 1,254 words." — bearing: constrains
- 261117-refactor-playbook-compression (2026-11-18, 6a285f28): "lead-run.md: 1786 -> 1342 words; worker-stop-protocol.md: 1123 -> 1134 words." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin/rsrc/{delegate-implementer,ticket-worker-elevated,lead-run,lead-delegate,ticket-classifier}, risk-rubric.md, wsrsrc/tier_roles_test.go, mcp tests and harness goldens, agents-plugin/tests, wsflow mirror |
| scope.surface | cross-module | shipped rsrc playbooks, agents-plugin-tool Go tests and goldens, python contract tests, and the wsflow mirror change together |
| scope.new_public_symbol | yes | new tier role node delegate-implementer addressable in agent.tier_routing and as delegate-implementer:size; no new exported Go symbol |
| scope.new_type_contract | yes | ticket-classifier Output block gains scale: bounded or large, which lead-run reads; playbook frontmatter gains tier-role and tier-parent |
| scope.test_surface | existing | tier_roles_test.go, playbook_render_plan_test.go, playbook_golden_test.go, playbook_pi_mcp_only_test.go, test_skill_dispatch_contracts.py, harness-wording goldens; no new test files named |
| complexity.reuse_points | confirmed | existing tier-role frontmatter and TierRoles loader as used by ticket-worker and ticket-classifier; roleRecommendedTier in mcp/tier_routing.go |
| complexity.side_effect_risk | moderate | declaring a tier makes every delegate-implementer render emit recommended lines, shifting output shape for lead-delegate and the plan-path tests |
| risk.correctness | moderate | the selection and retry table must map every tier and scale case to exactly one row; leaf spawn must follow the render's returned tier |
| risk.fit | moderate | owner prose budget on lead-run.md, wording overlap with 261130-feat-ws-agent-spawn-inline-playbook Phase 2, and an inverted existing tier-unaware pin |
| risk.test | moderate | posture change is prose verified by pins, goldens, and a fresh-reader audit; no runtime test of orchestration behavior |
| risk.security_or_contract | moderate | adds a routing node name and render output lines that downstream callers and older daemons read; ticket records T0 transparent |

## Phases

### Phase 1: Scale gate, orchestration-first elevated body, routed delegate-implementer

Edits (canonical tree; the wsflow mirror follows by regeneration):

1. `agents-plugin/rsrc/delegate-implementer/delegate-implementer.md`:
   add `tier: medium`, `tier-role: delegate-implementer`,
   `tier-parent: implement:*` to the frontmatter. Body unchanged.
2. `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go:85-111`: add
   `"delegate-implementer": {"implement:*", "medium"}` to
   `shippedTierRoleInventory` (role equals the playbook name, satisfying
   `:125`).
3. `agents-plugin/rsrc/risk-rubric.md`: after the Tier anchors (`:21-26`),
   add the scale axis per `(1983)` - `large` / `bounded` definitions as
   recorded there, stated as independent of tier - and extend the closing
   line (`:28`) to record the scale too. Phrase the multi-phase trigger as
   something a grader reading the ticket can observe, without changing
   `(1983)`: 2+ remaining phases (no `### Result`) that should land together
   in one cycle rather than one phase per cycle (`ticket-worker` owns only
   the earliest phase, `ticket-worker.md:23`; `ticket-worker-elevated` owns
   them all). Reproduce the owner's seam wording faithfully; a short anchor
   example is optional and only if the prose budget allows.
4. `agents-plugin/rsrc/ticket-classifier/ticket-classifier.md`: Procedure
   step 2 (`:31-33`) also picks `scale` from the included rubric; the Output
   block (`:42-49`) gains `scale: bounded | large` after `tier:`, and
   `driving_axes:` covers it.
5. `agents-plugin/rsrc/lead-run/lead-run.md` (prose budget applies):
   - Replace the table at `:52-56` with the `(1983)` selection and `(1984)`
     retry mapping, one row per selection case, e.g. columns
     `Tier · scale | Worker playbook | Retry on next: retry`, rows
     `medium · bounded`, `large · bounded`, `medium/large · large`,
     `xlarge · any`; the `medium · bounded` retry cell names the
     overload alternative (judged from the report's `blocker` /
     `retry_context`); the `xlarge · any` retry cell stays
     "none (goes to user)" as today (`lead-run.md:56`).
   - `:47`: "Use its `tier:` and `scale:` to pick the worker row".
   - `:62-64`: "plus the row's `tier_override`".
   - Retry rule `:112-115` keeps the one-retry-per-run cap; change wording
     only if the new cells require it.
6. `agents-plugin/rsrc/ticket-worker-elevated/ticket-worker-elevated.md`
   per `(1981)` / `(1982)`:
   - Intro (`:18-21`) and step 2 (`:41-45`): the worker holds the spine and
     contracts as planning and review; direct code edits are limited to the
     two `(1981)` exceptions.
   - Step 3 (`:46-59`): leaves remain serial on the single worktree; render
     `delegate-implementer` with `tier_override: small | medium | large`
     chosen by leaf difficulty and spawn with the tier and bindings the
     render returns (`recommended-tier:` passed as returned, plus
     `recommended-model:` / `recommended-reasoning-effort:` where the spawn
     idiom takes a model - the lead manual's wording at
     `lead-workflow-manual.md:101-103`); drop the `config.resolve_agent(tier)` call and the
     "hard, high-leverage, or non-decomposable work stays with you (... runs
     direct)" clause; multi-file implementation, tests, and mechanical
     slices are delegated by default, a hard part to a `large` leaf.
   - Step 4 (`:60-62`) keeps integrated verification.
7. `agents-plugin/rsrc/lead-delegate/lead-delegate.md:36-41`: the tier rule
   picks the size; `delegate-implementer` is rendered with that size as
   `tier_override` and the executor spawns with the tier and bindings the
   render returns (same wording as item 6). `delegate-report` unchanged.

Test knock-ons:

- `agents-plugin/tests/test_skill_dispatch_contracts.py:66-71`: invert
  `test_delegate_implementer_is_tier_unaware` into a check that both trees
  declare `tier: medium`, `tier-role: delegate-implementer`,
  `tier-parent: implement:*` (keep the no-skill-directory assertion). In
  the same file add a contract assertion that `ticket-classifier.md`'s
  Output block carries `scale: bounded | large` and `lead-run.md`'s worker
  table is keyed by scale, both trees.
- `agents-plugin-tool/internal/mcp/playbook_render_plan_test.go`
  (`:63`, `:100`, `:115`, `:134`): once item 1 lands, the
  delegate-implementer render emits `recommended-*` lines after the path
  (`agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:590-595`).
  Lead-key cases (`:63`, `:100`, `:115`): locate `plan-path:` as the last
  line instead of asserting a fixed line count / index. Worker-key case
  (`:134`, `TestPlaybookRenderDelegateImplementerWorkerKeyGetsNoPlan`): it
  has no `plan-path:` line; take the path from `lines[0]` and assert no line
  carries `plan-path:` instead of `len(lines) != 1`.
- `agents-plugin-tool/internal/mcp/playbook_golden_test.go:683-685` and
  `agents-plugin-tool/internal/mcp/playbook_pi_mcp_only_test.go:139`
  (`assertDaemonAgentBody`, used by `playbook_subagent_removed_test.go:25,32`; the elevated renders at `:41,51` assert only the Claude `SpawnIdiom` and absence of `agent.spawn`, not `config.resolve_agent`):
  replace the `config.resolve_agent(` pins on the elevated body with a pin
  on the new routed-render wording (`tier_override` on the
  `delegate-implementer` render, spawn with the tier and bindings the render
  returns) and an absence check for `config.resolve_agent`.
- `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-read-lead-run.golden`:
  regenerate with `WS_REGEN_HARNESS_WORDING_GOLDEN=1`
  (`playbook_harness_golden_test.go:20,74`) and review the diff for only the
  intended table, phrase, and rubric changes.
- `agents-plugin-tool/internal/wsagent/agent_tier_routing_test.go:350-420`
  iterates every declared role and covers the new role automatically; if
  it hits a spawn-width cap, raise the cap in the test rather than skip the
  role.

Verification (implementer, from `agents-plugin-tool/` unless noted):

- The two mirror regeneration commands in Constraints, then
  `go test ./internal/wsrsrc/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsconfig/... -count=1`
  (includes `TestWsflowRsrcMirrorUpToDate`, `TestShippedPlaybooksDeclareTierRoles`,
  `TestShippedPlaybookFrontmatterRecommendations`).
- From the repository root: `python -m pytest agents-plugin/tests -q`.
- `playbook.render(name: "delegate-implementer", tier_override: "large")`
  returns `recommended-*` lines for the `large` size; without
  `tier_override` it recommends `medium`. Under a top-level lead key the
  output also ends with a `plan-path:` line; under a worker key (the
  elevated worker's leaf render) it carries no `plan-path:` line
  (`server_dispatch_tickets_playbook.go:562-578`).
- Fresh-reader audit of the changed `ticket-worker-elevated`, `lead-run`,
  `risk-rubric`, `ticket-classifier`, and `lead-delegate` text: a reader
  finds no remaining clause that lets the elevated worker implement a
  multi-file feature directly, and can map every `(1983)` / `(1984)` case
  to exactly one table row.

### Result (392baff4c) - 2026-12-01

Implemented the independent tier/scale gate and retry table, the elevated
worker's two direct-edit exceptions and serial routed leaves, and the
delegate-implementer role under `implement:*`. Lead and worker renders now
have explicit coverage for default/overridden sizes, group/role mappings,
returned bindings, and lead-only plan reservation. The delegate body is unchanged.

Decisions and adaptations:

- Applied the lead's 2026-12-01 path update to the single canonical
  `agents-plugin-wsflow/` package. The old mirror generators and dual-tree
  assertions are retired; used the current resource manifest generator,
  package asset generator, and canonical Python unittest suite.
- Kept `lead-run` changes to its compact table, override phrases, and retry
  clarification. The classifier grades the remaining scope included in the
  cycle. Returned tiers are used as returned, including compatible slot forms.
- T0 remains unchanged: no MCP argument, parser, writer, or stored-shape
  changes. Existing routing maps accept arbitrary node names
  (`wsconfig/tier_routing.go:138-160,379-387,449-455`), and recommendation
  compatibility forms remain at `mcp/tier_routing.go:206-230`.
  Runtime interactive file operations added: zero. Source/generated files
  remain storage type 5.
- The ticket's raw Go command uses the default ten-minute package timeout;
  current CI uses `-short` for lite mode and an explicit 30-minute budget
  (`scripts/ci-test-shard.sh:282,371-377`). MCP exhausted the default budget
  with no assertion failure; the active golden test had run for 0 seconds.
  This is suite/environment budget evidence, not a passing full MCP run.

Verification (from `agents-plugin-tool/` unless noted):

- Resource manifest and harness-golden regeneration passed; reviewed all
  three lead-run golden diffs for the intended policy/rubric changes.
- `python3 scripts/generate-package-assets.py` and `--check`: passed.
- Full `go test ./internal/wsrsrc/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsconfig/... ./internal/wspackage/... -count=1`:
  wsrsrc, wsagent, wsconfig, and wspackage passed; MCP timed out at 601 seconds.
- `go test -short ./internal/mcp -count=1 -timeout 20m`: passed (924.341 seconds).
- Focused `go test -short -race ./internal/mcp -count=1 -run 'TestPlaybookRenderDelegateImplementer|TestPlaybookRenderGoldenTicketWorker|TestPlaybookRenderSubagentRemovedClaudeCallerUsesAgentIdioms|TestHarnessWordingGolden'`:
  passed (7.276 seconds).
- `GOOS=windows go vet ./...` and `go build -o /private/tmp/ws-mcp-elevated-worker-scale-gate ./cmd/ws-mcp`: passed.
- Root `python3 -m unittest discover -s agents-plugin-wsflow/tests`: passed,
  205 tests, three skips. Expected negative-fixture launcher diagnostics only.
- `git diff --check`, LF-only and file-size guards: passed; no changed
  source exceeds 40,960 bytes.
- Independent lite review of `16f133f0f..392baff4c`: clean, zero findings.
  Complete report read at
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/56e07e89-01-findings.md`.

Fresh-reader audit: all six changed resource files were read independently.
Fixed classifier scope and failed-xlarge retry ambiguity. Retained the settled
scale triggers as judgment guidance (intentional difference). Build batching,
blocked-queue verdicts, overlapping tier anchors, and the delegate entry gate
were inherited/out of scope; changing them would expand this ticket or change
existing policy. The audit confirmed the strict direct-edit exceptions and
returned-binding instructions. No in-scope review findings remain.

Execution note: concurrent ws exec dispatch briefly lost its local
`/mcp/session` transport; service recovered and the missing checks were run
sequentially. An initial Go run was stopped after audit edits invalidated its
inputs; its output is not counted as final verification.

omitted: full unshortened MCP completion after its package-budget timeout;
retired mirror checks superseded by canonical package checks; visual comparison
(no approved visual reference linked).
