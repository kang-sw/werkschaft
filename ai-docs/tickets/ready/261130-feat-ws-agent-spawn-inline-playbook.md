---
title: "ws/agent.spawn 인라인 플레이북 렌더 (0-I/O, 단일 세션 키)"
related:
  261130-feat-ws-agent-spawn-batch-collect: Independent companion; batch items reuse this ticket's spawn spec parsing when it lands first
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 79d1c2d4dd6a0439
sage-review-completeness-reviewed: 79d1c2d4dd6a0439
---
# Inline playbook rendering in agent.spawn

## Background

Reduce playbook-backed child launch from explicit playbook.render then agent.spawn (two to three lead turns) to one composable spawn call. Keep rendering entirely in memory rather than writing and rereading a temporary prompt. The existing path already converts system_prompt_path to a string at `agents-plugin-tool/internal/wsagent/agent_spawn.go:71-80` and passes SystemPrompt to SpawnSpec at line 130.

## Decisions

- Owner confirmations (1851)=a, (1853)=a, (1856)=a: park ws/code in favor of orthogonal primitives without an embedded scripting runtime.
- Supersedes, by those owner confirmations, the earlier "spawn is playbook-unaware" decisions (261117-feat-ws-agent-tools-mailbox-routing owner 18:56 and its "(53)=a no agent.spawn presets" line; 261117-feat-ws-hosted-prompt-assembly Result: "playbook.render remains the only rendering owner"). The supersession is narrow: `playbook` names a shipped playbook asset, not a stored preset of spawn arguments, and explicit spawn arguments still win over playbook-derived values; playbook.render stays the only file-producing renderer and the only path for plan-reserving playbooks.
- Add optional `playbook: string` (bare stem) and `playbook_context: object` (frontmatter variable values) to ws/agent.spawn. Existing calls without playbook retain required tier, defaults, authority caps, and session-key semantics.
- Owner e7442 simplification: exclude delegate-implementer and every playbook reserving a plan file. Reject inline requests for these with an actionable error directing callers to ws/playbook.render. lead-delegate retains explicit render -> author reserved ai-docs/.plans/ file -> spawn(system_prompt_path). Do not auto-cache or redact raw prompt into tracked plans or change the empty-plan contract. Evidence: `.gitignore:38` keeps .plans trackable; `agents-plugin/rsrc/lead-delegate/lead-delegate.md:37-50` requires rendering and writing the reserved plan before spawn.
- Inline spawn uses ONE authoritative child session key, minted/bound after destination worktree/cwd resolution. Preserve intended worker-role lead-scope authority and parent restrictions; never splice a second conflicting credential. Concretely: today a daemon-spawned worker-role child holds two keys, a delegate-scoped spawn key plus a render-minted lead-scoped key reserved for lead-only tools such as `tickets.sage_stamp` (261122 (8a)). The inline child holds one key that carries the authority the render-minted key would have had for the playbook's role: lead scope only for a worker role under a lead-scoped caller, and always with `Parent` set so `isTopLevelLead` stays false (no top-level plan reservation, orchestration profile selection, or whiteboard writes). A non-lead caller never yields a lead-scoped child, and read-only authority stays enforced per process (`agents-plugin-tool/internal/mcp/permission_gate.go:36`), independent of key scope. Spawn children otherwise keep lineage in `policy_parent.json` (`agents-plugin-tool/internal/mcp/agent_keys.go:54-56`); the inline key must satisfy both lineage lookups. Evidence: `agents-plugin-tool/internal/mcp/playbook_render.go:199-228` mints/splices a key; `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:543-575` selects mint authority; `agents-plugin-tool/internal/wsagent/runner_create.go:293-315,564` separately mints and supplies sessionSecret. Destination resolution is in `agents-plugin-tool/internal/wsagent/agent_spawn.go:82-105`; worker authority policy is in `agents-plugin-tool/internal/mcp/playbook_vars.go:398-408`.
- With playbook, omitted tier adopts the rendered/recommended tier; explicit tier overrides it. Resolve using the actual destination harness overlay, not caller currentHarness. Preserve dynamic routing with explicit precedence: it must not overwrite an explicit tier or the adopted playbook tier. Evidence: `agents-plugin-tool/internal/mcp/agent_tools.go:84-99,158-181` route both paths; forwarded dynamic routing is at 164-170; `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:591` currently uses currentHarness.
- Reject ambiguous simultaneous playbook + system_prompt_path. Preserve existing prompt/authority requirements and admission.
- Compatibility: legacy caller -> new daemon is directional T0 when playbook is omitted. New caller -> old daemon is NOT transparent: `agents-plugin-tool/internal/mcp/tool_arguments.go:101-170` rejects unknown arguments and `agents-plugin-tool/internal/mcp/agent_tools.go:443-459` requires tier. Shipped callers must discover schema support and retain explicit render + legacy spawn fallback when playbook is missing/unsupported. No store or event schema changes.
- Schema discovery: shipped guidance tells callers to use inline spawn only when the advertised ws/agent.spawn input schema lists a `playbook` property, and otherwise to render then spawn with `system_prompt_path`; an unknown-argument refusal from an old daemon or forwarding target triggers the same fallback. Schema inspection over error-driven retry - inspection costs no failed call or extra lead turn, while the refusal path stays as a safety net for a stale tool listing.
- Renderer reuse: parameterize the existing in-memory `renderPlaybookBodyForCaller` (`agents-plugin-tool/internal/mcp/playbook_render.go:110-249`) with the pre-resolved authoritative key and the destination harness instead of writing a second renderer. The inline body must equal the playbook.render body for the same caller, harness, and context, except for the credential block. Rejected: a separate inline renderer - it would drift from playbook.render's profile selection, override markers, product-mode stripping, and delegation tip.
- Schema budget: `TestListedToolSchemasFitByteCap` caps each listed tool schema at `toolSchemaByteCap = 1450` B (`agents-plugin-tool/internal/mcp/tool_schema_size_test.go:21,91`), and agent.spawn measured 1447 B (b82e7301). Adding `playbook` and `playbook_context` requires trimming existing agent.spawn descriptions to fit; raising the cap is out of scope. This ticket owns the agent.spawn trim because it merges first (1858); the companion 261130-feat-ws-agent-spawn-batch-collect budgets its own new schemas against the same cap.
- Owner (1862)=a: reject inline spawn of a `role: sublead` playbook with an actionable error directing callers to ws/playbook.render, mirroring the e7442 plan-reserving exclusion; inline spawn stays unconditionally zero-file-touch. A sublead render mints a parented lead key and writes a `sublead.json` marker (`agents-plugin-tool/internal/mcp/playbook_render.go:199-210` -> `agents-plugin-tool/internal/mcp/session_sublead.go:50-73`) that the whiteboard status path requires (261116-feat-orchestration-profile-foundation Decision (51)); an inline sublead child would hold an unmarked key. Rejected: (b) allow inline sublead and name the marker write as an exception to the zero-I/O rule - no shipped playbook is `role: sublead` yet, so it can be revisited when one ships.

## Constraints

Applicable AGENTS.md Implementation Conventions (read before implementation):

- `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/`: shipped instructions remain downstream-resolvable.
- `ai-docs/manuals/skill-authoring.md` for changed rsrc, skills, and embedded conventions: apply the invariant checklist to changed Invariants/Constraints lines.
- `ai-docs/manuals/wsflow-mirroring.md` for shared playbooks and wsflow: regenerate mirrors and verify product-mode guidance and shims.
- `ai-docs/manuals/ws-mcp.md` for `agents-plugin-tool/internal/mcp/`: preserve dispatch, authorization, schema, and forwarding contracts.
- `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`: verify directional compatibility against the final code.
- `ai-docs/manuals/performance.md` for `agents-plugin-tool/`: interactive state stays in memory; count file operations per action before/after.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/rsrc/lead-delegate/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsagent/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

Owner verification rule: run Go tests remotely on `w5090`; do not run local `go test` on the Windows V3 PC. Ticket files themselves are Type 5 Git-tracked files; feature state adds no persisted storage type or disk schema.

Additional performance contract: pure in-memory rendering adds zero file touches, including no temporary prompt file write/read, plan reservation, or new credential persistence round-trip beyond existing spawn bookkeeping.

## Prior Decisions

- 261117-feat-ws-agent-tools-mailbox-routing (2026-11-17, Decisions): "Spawn is playbook-unaware (owner 18:56): `playbook." (also "No `agent.spawn` presets ((53)=a): `agent.spawn` takes explicit arguments only") — bearing: contradiction-candidate
- 261117-feat-ws-hosted-prompt-assembly (2026-11-21, Result): "`playbook.render` remains the only rendering owner ... `agent.spawn` remains playbook-unaware: the test passes the rendered file as `system_prompt_path`" — bearing: contradiction-candidate
- 661d3709 (2026-11-30, commit): "Owner settled (1851)=a, (1852)=a, (1853)=a, (1854)=a, (1856)=a, plus e7442 simplification excluding delegate-implementer from inline agent.spawn(playbook)" — bearing: supports
- 68e08d40 (2026-11-30, commit): "Owner e7442 simplification: exclude delegate-implementer and all plan-reserving playbooks from inline spawning; retain explicit lead-delegate render, author reserved plan, then spawn path." — bearing: supports
- 261122-fix-ws-dogfood-surprises-batch (2026-11-22, Decisions): "(8a) Two keys, two non-overlapping jobs, one instruction. When the caller delegates through daemon `agent.spawn` ... and the playbook's role is `worker`, the spliced block's wording changes" — bearing: constrains
- 260609-refactor-ws-spawn-runtime-deletion-session-auth (2026-06-11, Result): "Render-minted child keys — `playbook.render(session_key, name, context?, root_override?)` mints a fresh child session key when the caller key is lead-scoped AND the playbook frontmatter `role` is delegate-eligible" — bearing: constrains
- dfe58734 (2026-11-28, commit): "Added opt-in dynamic tier routing on agent.spawn via PureOneShot EphemeralPool calls gated behind agent.tier_routing_dynamic (default false)" — bearing: constrains
- 260611-refactor-ws-tier-taxonomy-delegate-tier-routing (2026-06-12, commit 379e7bda): "Mercenary spawn = render-param forwarding (user decision 2026-06-12): the spawn tool takes playbook.render params and renders internally so frontmatter tier reaches RegisterOptions.Tier in one handler" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/agent_tools.go, agents-plugin-tool/internal/wsagent/agent_spawn.go, agents-plugin-tool/internal/wsagent/agent_tools.go, agents-plugin-tool/internal/mcp/playbook_render.go, shipped playbooks under agents-plugin/rsrc/ |
| scope.surface | cross-module | ws/agent.spawn schema and args (mcp#agentToolDefinitions), wsagent.AgentSpawnRequest, and worker forwarding payload change together |
| scope.new_public_symbol | yes | optional playbook and playbook_context arguments on ws/agent.spawn, plus matching AgentSpawnRequest fields |
| scope.new_type_contract | yes | wsagent.AgentSpawnRequest (agents-plugin-tool/internal/wsagent/agent_tools.go#L114-L123) gains playbook fields; agent.spawn input schema (agents-plugin-tool/internal/mcp/agent_tools.go#L443-L459) |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/agent_tools_test.go, agents-plugin-tool/internal/wsagent/agent_spawn_test.go, agents-plugin-tool/internal/mcp/playbook_render_plan_test.go |
| complexity.reuse_points | confirmed | renderPlaybookBodyForCaller (agents-plugin-tool/internal/mcp/playbook_render.go#L110-L232) renders in memory (LoadFS, resolveEffectiveTier, buildPlaybookVars, substitutePlaybookVars) and splices a minted key only when mintRoot is non-empty; it resolves harness from s.currentHarness(), which the target-harness decision must parameterize; renderPlaybookWithPlan (playbook_tools.go#L83) is the file-writing wrapper to avoid |
| complexity.side_effect_risk | high | mints a child session key and binds worker authority at the resolved destination; touches both local and worker-forwarded dispatch paths |
| risk.correctness | high | single authoritative key across prompt, runner sessionSecret and mailbox identity, plus harness-overlay tier resolution and dynamic-routing precedence |
| risk.fit | moderate | reverses earlier playbook-unaware spawn decisions by owner confirmation (1851)=a, (1853)=a, (1856)=a; mirrors render-minted key conventions |
| risk.test | moderate | existing spawn and render tests cover the area, but two dispatch paths, harness overlays and old-daemon schema fallback need new cases run only on w5090 |
| risk.security_or_contract | high | credential minting, authority and parent restrictions, plus new-caller to old-daemon rejection at tool_arguments.go#L138-L155 |

## Phases

### Phase 1: Inline rendering and authoritative child identity

Implement shared inline rendering and spawn integration in mcp and wsagent. Extend local dispatch, worker forwarding payloads, spawn request parsing, and schema together (search agentSpawnRequest and agentToolDefinitions; evidence at `agents-plugin-tool/internal/mcp/agent_tools.go:218-240,443-459`). Resolve destination, target harness, tier, and authority before launch; bind the same authoritative key to rendered instructions, runner sessionSecret, mailbox identity, and workflow state. Reuse in-memory playbook assets and variable validation without invoking file-producing render machinery. Enforce plan-reserving playbook rejection, `role: sublead` rejection, and conflicting path rejection.

Verification on w5090: unit/integration tests for both dispatch paths, omitted/explicit tier, target harness overlays, dynamic routing precedence, malformed context, unknown/bare-stem validation, plan-reserving and `role: sublead` rejection without key minting, marker, or file creation, and legacy calls. Assert one child key at the resolved destination with intended role/parent authority, and zero added file touches for rendering. Cover the key matrix: lead and non-lead callers × playbook role (worker, delegate, none) × `Parent`/policy-parent lineage and `isTopLevelLead` false × read-only authority. Expected scope follows `childRoleForPlaybookRole` (`agents-plugin-tool/internal/mcp/playbook_vars.go:409-420`) under a lead caller: worker -> lead scope; implementer/reviewer/delegate -> delegate scope; leaf -> leaf scope; no role -> the ordinary agent.spawn child key. A non-lead caller gets the ordinary agent.spawn child key for every role. Assert inline-vs-playbook.render body parity apart from the credential block, and that the agent.spawn schema stays within the listed-tool byte cap. Test schema-based legacy fallback and unknown-argument old-daemon behavior. Guidance migration waits for Phase 2.

### Phase 2: Shipped call sites and mirrors

Depends on Phase 1. Update eligible non-lead-delegate shipped playbooks and workflow/manual guidance to inline ws/agent.spawn(playbook: ..., playbook_context: ...). Find the call sites by searching shipped rsrc, wsflow mirrors, and manuals for a `playbook.render` step followed by an agent.spawn with `system_prompt_path`; a site is eligible unless its playbook reserves a plan (`renderPlanStem`) or is otherwise excluded by the Decisions above. Preserve the explicit lead-delegate plan flow and mixed-version fallback. Follow wsflow mirroring rules for shared resources and product-mode names.

Verification on w5090: run affected playbook/render contract and wsflow mirror/package tests, including assertions that delegate-implementer remains explicit, plan files remain author-written, inline guidance has the legacy fallback, and target-harness recommended tiers agree with actual launch. Record before/after lead turns and file-operation counts; acceptance: an eligible playbook-backed launch takes one lead tool call instead of two to three, and rendering adds zero file operations (today it writes and rereads one prompt file).
