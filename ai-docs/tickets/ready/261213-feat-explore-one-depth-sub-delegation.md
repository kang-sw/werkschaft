---
title: "탐색(explore) 중형 이상 1단계 하위 explore:small 위임 허용"
related:
  261217-feat-unify-explore-web-research-mailbox-reporting: "landed predecessor; (5579) soft landing-order link, no hard prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f66ff013244790be
sage-review-completeness-reviewed: f66ff013244790be
promoted: 2026-12-26
---

# Allow one-depth sub-delegation for explore investigations

## Background

Broad `explore` investigations can exhaust the caller's context when one agent must inspect every independent branch itself. Allowing bounded helper delegation gives medium-and-larger exploration callers a way to split broad read-only discovery while preserving a strict recursion boundary and the existing runtime safety caps.

## Decisions

- `(3814)=a`: Allow `explore:medium` and higher to spawn 1-depth child `explore:small` helpers to avoid context bloat on broad investigations, while keeping `explore:small` and depth-2 (grandchild) explorers strictly leaf-only (no further delegation / zero recursion). Reuse the existing runtime tier cap (`child <= caller`, `wsagent/agent_spawn.go:243-253`) and authority cap (`read-only`, `wsagent/agent_spawn.go:136-142`).
- `(3815)=b`: Track as a `todo/` backlog ticket first; defer implementation until after the P0 compaction infinite-loop hotfix and chat-panel FE overhaul settle. Owner lifted the backlog hold on 2026-12-26 13:15 KST, so ticket-handler promotion may proceed.
- `(3816)=a [auto-confirmed technical default; per pref.ticket-settlement-autonomy + Owner 2026-12-26 13:15 KST go-ahead]`: Use a T0-safe non-`"true"` frontmatter representation: keep `delegates: false` plus explicit additive depth/tier fields or another non-`"true"` token, so older binaries parsing `s == "true"` never allow unbounded recursion. Reject plain `delegates: true`.
- `(3817)=a [auto-confirmed technical default; per pref.ticket-settlement-autonomy + Owner 2026-12-26 13:15 KST go-ahead]`: `explore:large` delegates only to `explore:small`, matching Owner-confirmed `(3814)=a`. Reject arbitrary lower-tier chains.
- `(8760) [auto-confirmed technical; Sage design 2026-12-26]`: Enforce `(3814)`/`(3817)` with two layers. (1) Profile: a delegating `explore` render (resolved size medium or larger) keeps the legacy `PlaybookNoDelegatesMarker` line and adds a new scoped marker line (e.g. `<!-- ws:playbook delegate-scope=explore:small -->`; exact token left to implementation, never the bare `delegates=true` form). New runners treat the scoped marker as relaxing `playbookProfile` (`agent_playbook.go:159-165`) to keep only `agent.spawn_playbook`, still stripping `agent.spawn` and `agent.spawn_batch`. (2) Admission: next to `checkSpawnTier` (`agent_spawn.go:262-272`), when the caller holder's `Record.Playbook` (`record.go:315`) is `explore`, the target must be playbook stem `explore` whose resolved size is `small`. Resolved size means after the default tier, any config `tierOverride`, and any `:group:` part, not just the ref's size. Any other target fails closed. This is a deny-only exception to the `agent_spawn.go:166` rule that display identity never takes part in admission (inline spawns use the prepared ref). Rejected: profile-only all-or-nothing gating. It would restore raw `agent.spawn`/`agent.spawn_batch` and unrestricted `agent.spawn_playbook`, which allows recursion down to `MaxSpawnDepth`.
- `(8761) [auto-confirmed technical; Sage design 2026-12-26]`: "Depth-2" is relative to the explore chain. Any `explore` spawned while the caller holder's `Record.Playbook == "explore"` is leaf-only whatever its size. The render path forces the plain leaf form (no scoped marker) for such callers, as a second line of defense behind the `(8760)` admission check. Rejected: gating on absolute `Runner.depth` (`children.go:203`). Explorers usually sit at absolute depth 2 (lead 0 -> worker 1 -> explore 2), so that gate would disable the feature for nearly every caller.
- `(8762) [auto-confirmed technical; Sage design 2026-12-26]`: Waiting-turn contract for delegating explorers only. The explorer may end a turn with a short waiting note that is not shaped like a report while its `explore:small` helpers run. The note starts with the leading token `waiting:`, never `done`/`blocked`/`ask-user`, so a parent reading auto-forwarded final output (`runner_instructions.go:77`) cannot mistake it for completion. `done` is reserved for the turn that follows the mailed final report. It sends the single final report only after every helper has returned. Helper failures, refusals and timeouts go in the report as scope/evidence gaps. Leaf explorers keep the current one-turn, no-delegation contract (`explore.md:21-23`). Lifecycle grounding: explore playbook children are ordinary hosted children, not board explorers. The ephemeral close in 9d5af1c2a5 applies to `whiteboard.explore` board explorers (`owned_turn.go:8-19`, `PlaybookBoardExplorerMarker`). An idle non-lead child with open children is `holding`, which suppresses interim TurnDone auto-mail. A finished child does not close, and a child's report resumes a stopped parent (`children.go:33-45`). So the waiting turn relies on existing holding semantics, and no lifecycle change is planned.
- `(8763) [auto-confirmed technical; Sage design 2026-12-26]`: The shared `explore.md` shows delegation wording only through a render-time conditional block. That block is selected only when the resolved explore size is medium or larger, the caller is not an explore holder (`(8761)`), the render is not `selfExecuted`, and the target has ws spawn tools (no vanilla or native-first render). This is a new mechanism: today's `delegationPostureStems` (`workflow_manual_mode.go:179-183`) is for leads only, and the `delegationTip` gate (`playbook_render.go:353`) checks only `Delegates && Mailbox`. Leaf renders (`explore:small`, explore-held callers, vanilla, native-first, `selfExecuted`) keep their current leaf wording and the `PlaybookNoDelegatesMarker` prefix.
- `(8764) [auto-confirmed technical; Sage design 2026-12-26]`: The T0 analysis covers both directions. Older binaries parse `delegates: false` as leaf (`loader.go:353-356`). An older runner reattaching a saved delegating prompt still matches the retained legacy marker line and ignores the scoped one, so it stays leaf-only (fail-safe downgrade). Record both scenarios in a new `ai-docs/manuals/release-compatibility.md` row.
- `(8765) [auto-confirmed technical; Sage design 2026-12-26]`: The admission and render guards fail closed. A refused spawn returns a visible 403 `requestError` that names the allowed `explore:small` target, never a silent drop. The release-compatibility row also documents one consequence: a config tier override for `tier-role: playbook-explore` that raises the default above `small` makes every default `explore` spawn able to delegate. No additional gate is added for it.
- `(8766) [auto-confirmed technical; Sage completeness 2026-12-26]`: The new additive frontmatter field declares the delegation scope: the minimum caller size that may delegate (`medium`) and the only child target (`explore:small`). The render path derives the scoped marker by comparing the resolved size against that field. The field name is left to implementation, and its value must never be the token `true` (`(3816)`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Target compatibility tier: T0. The frontmatter representation must account for existing parsing at `agents-plugin-tool/internal/wsrsrc/loader.go:353-356` (`meta.Delegates = s == "true"` inside `metaFromFrontmatter`, L338); older binaries must remain safely leaf-only.
- Preserve the existing resource model and source-of-truth flow. Relevant anchors are `agents-plugin-wsflow/rsrc/explore/explore.md:4-5,7` (`delegates: false`, `tier: small`, `tier-parent: explore:*`), `agents-plugin-tool/internal/wsrsrc/wsrsrc.go:28-29` (`PlaybookMeta.Delegates`), `agents-plugin-tool/internal/wsrsrc/loader.go:338,353-356`, and `agents-plugin-tool/internal/mcp/playbook_render.go:353-359` (delegation tip gate) and `:415-417` (non-delegating render prepends `PlaybookNoDelegatesMarker`).
- Preserve the existing playbook/profile and child-process enforcement paths at `agents-plugin-tool/internal/wsagent/agent_playbook.go:77-79` (`PlaybookNoDelegatesMarker`) and `:159-165` (`playbookProfile` strips `agent.spawn`, `agent.spawn_playbook`, `agent.spawn_batch`), `agents-plugin-tool/internal/wsagent/runner_process.go:415` (`playbookProfile` applied at child launch), and `agents-plugin-tool/internal/wsagent/children.go:60-62` (`MaxSpawnDepth = 4`), `:200-220` (`Runner.depth`), `:222+` (`tierRank`).
- Preserve the runtime spawn bounds at `agents-plugin-tool/internal/wsagent/agent_spawn.go:61-71` (depth trace and `MaxSpawnDepth` refusal), `:147-153` (authority ceiling), `:262-272` (`checkSpawnTier`, child tier <= holder tier) and the built-in profile wiring at `agents-plugin-tool/internal/wsagent/builtin.go:115-117` (`AgentSpawnPlaybookTool` in the child-safe set; read-only children start only read-only explorers). Decision `(3814)` anchors `agent_spawn.go:243-253` / `:136-142` map to these current lines (`:262-272` / `:147-153`).
- Do not widen authority beyond `read-only`, bypass the caller tier cap, or permit recursion from `explore:small` or depth-2 explorers.

## Prior Decisions

- 261217-feat-unify-explore-web-research-mailbox-reporting (2026-12-17, Decisions): "(5579) Owner-confirmed 2026-12-17: Land this mailbox-only ticket before 261213-feat-explore-one-depth-sub-delegation; keep a soft related link without a hard prerequisite." — bearing: supports
- d6e7b2b549 (2026-12-17, commit): "Removed mailbox: false so Mailbox defaults to enabled while preserving delegates: false, tier metadata, read-only authority (forbidding edits, commits, ticket changes, board mutations, and delegation" — bearing: constrains
- bad79ca75a (2026-12-09, commit): "Persist delegates=false as an additive Markdown comment like mailbox=false; older runners ignore the" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/explore/explore.md; agents-plugin-wsflow/rsrc/manifest.json:19; agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/explore/explore.md; wsrsrc/wsrsrc.go; wsrsrc/loader.go; mcp/playbook_render.go; wsagent/agent_playbook.go; wsagent/agent_spawn.go |
| scope.surface | cross-module | wsrsrc PlaybookMeta parsing, mcp playbook render markers, wsagent spawn/profile gates, shipped wsflow explore resource |
| scope.new_public_symbol | yes | additive exported PlaybookMeta field and/or marker constant per (3816) explicit additive depth/tier fields; exact names left to implementation |
| scope.new_type_contract | yes | new shipped playbook frontmatter key(s) alongside delegates: false; T0 per Constraints; release-compatibility row expected |
| scope.test_surface | existing | mcp/playbook_render_surface_test.go:929 and mcp/playbook_mailbox_test.go:56 pin explore NoDelegates marker; mcp/testdata/harness-wording/{claude,codex,pi}-render-explore.golden; wsagent/playbook_mailbox_test.go:105; wsagent/agent_spawn_test.go; wsrsrc/wsrsrc_test.go:69-76,282-284 |
| complexity.reuse_points | confirmed | checkSpawnTier agent_spawn.go:262-272; agentCeiling agent_spawn.go:147-153; Runner.depth children.go:203; playbookProfile agent_playbook.go:159-165; PlaybookNoDelegatesMarker agent_playbook.go:79 |
| complexity.side_effect_risk | moderate | changes which spawn tools explore children receive (playbookProfile at runner_process.go:415) and the persisted render marker relied on across restarts |
| risk.correctness | moderate | depth-2 and explore:small leaf enforcement plus explore:small-only child restriction must hold on render and spawn paths |
| risk.fit | moderate | explore ships in vanilla and wsflow modes (explore.md:8-10); render marker, profile stripping and frontmatter must stay consistent across both |
| risk.test | moderate | existing tests and three harness goldens assert explore always carries the NoDelegates marker and need size-aware updates |
| risk.security_or_contract | high | relaxes a recursion boundary on agent spawning and adds a shipped frontmatter contract that older binaries must read as leaf-only |

## Phases

### Phase 1: Runtime 1-depth / min-tier delegation gate, explore playbook update, and tests

Implement the resolved frontmatter representation and parsing, the `(8760)` scoped marker plus admission gate, the `(8761)` relative-depth leaf rule, and the `(8763)` size-conditional `explore.md` block carrying the `(8762)` waiting-turn contract. Update `explore.md`, synchronize its manifest and embedded package assets, and add the `(8764)`/`(8765)` release-compatibility row. Verify the changed packages with the applicable type/build checks and isolated tests.

Acceptance (each backed by a focused test):

- Frontmatter compatibility: the shipped `explore.md` still parses `Delegates == false`, and the new additive field parses as intended (`wsrsrc` tests next to `wsrsrc_test.go:69-76,282-284`).
- Leaf renders: `explore:small`, explore-held callers, vanilla, native-first and `selfExecuted` renders carry `PlaybookNoDelegatesMarker`, no scoped marker, and no delegation wording. The existing assertions at `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:929` and `agents-plugin-tool/internal/mcp/playbook_mailbox_test.go:56` and the `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-render-explore.golden` goldens stay green for the default (small) render.
- Delegating render: `explore:medium` and `explore:large` from a non-explore caller carry both the legacy marker and the scoped marker plus the waiting-turn block. `playbookProfile` keeps `agent.spawn_playbook` and strips `agent.spawn` and `agent.spawn_batch`.
- Admission: an explore holder spawning `explore:small` succeeds. Spawning `explore:medium`, any non-explore playbook, a raw `agent.spawn` child, or an `agent.spawn_batch` member is refused with the `(8765)` 403 message. It is refused even when the profile strip is bypassed, because the admission check stands on its own. A grandchild explore is leaf-only and cannot spawn.
- Existing caps: tier cap (`checkSpawnTier`), authority ceiling (read-only), and `MaxSpawnDepth` refusals are unchanged.
- Waiting turn: these are deterministic checks only, never checks on model output. (a) The delegating render contains the `(8762)` waiting-turn instruction, including the `waiting:` leading token. Leaf renders omit it. (b) At runtime, a delegating explorer whose turn ends with open `explore:small` children is `holding`, its parent gets no interim TurnDone auto-mail (`children.go:37-40`), and its final report is delivered after the children report back.
- Downgrade: a test proves that a profile built from a saved delegating prompt by legacy-only marker matching (old-runner semantics) strips all spawn tools.

Grounded sync and test targets: `agents-plugin-wsflow/rsrc/manifest.json:19` (explore hash) and the embedded copy `agents-plugin-tool/internal/wspackage/generated/wsflow/rsrc/explore/explore.md` regenerate via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (`ai-docs/manuals/wsflow-mirroring.md:64-72`).
