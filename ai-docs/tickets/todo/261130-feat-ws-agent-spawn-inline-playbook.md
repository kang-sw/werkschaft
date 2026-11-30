---
title: "ws/agent.spawn 인라인 플레이북 렌더 (0-I/O, 단일 세션 키)"
---
# Inline playbook rendering in agent.spawn

## Background

Reduce playbook-backed child launch from explicit playbook.render then agent.spawn (two to three lead turns) to one composable spawn call. Keep rendering entirely in memory rather than writing and rereading a temporary prompt. The existing path already converts system_prompt_path to a string at `agents-plugin-tool/internal/wsagent/agent_spawn.go:71-80` and passes SystemPrompt to SpawnSpec at line 130.

## Decisions

- Owner confirmations (1851)=a, (1853)=a, (1856)=a: park ws/code in favor of orthogonal primitives without an embedded scripting runtime.
- Add optional `playbook: string` (bare stem) and `playbook_context: object` (frontmatter variable values) to ws/agent.spawn. Existing calls without playbook retain required tier, defaults, authority caps, and session-key semantics.
- Owner e7442 simplification: exclude delegate-implementer and every playbook reserving a plan file. Reject inline requests for these with an actionable error directing callers to ws/playbook.render. lead-delegate retains explicit render -> author reserved ai-docs/.plans/ file -> spawn(system_prompt_path). Do not auto-cache or redact raw prompt into tracked plans or change the empty-plan contract. Evidence: `.gitignore:38` keeps .plans trackable; `agents-plugin/rsrc/lead-delegate/lead-delegate.md:37-50` requires rendering and writing the reserved plan before spawn.
- Inline spawn uses ONE authoritative child session key, minted/bound after destination worktree/cwd resolution. Preserve intended worker-role lead-scope authority and parent restrictions; never splice a second conflicting credential. Evidence: `agents-plugin-tool/internal/mcp/playbook_render.go:199-228` mints/splices a key; `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:543-575` selects mint authority; `agents-plugin-tool/internal/wsagent/runner_create.go:293-315,564` separately mints and supplies sessionSecret. Destination resolution is in `agents-plugin-tool/internal/wsagent/agent_spawn.go:82-105`; worker authority policy is in `agents-plugin-tool/internal/mcp/playbook_vars.go:398-408`.
- With playbook, omitted tier adopts the rendered/recommended tier; explicit tier overrides it. Resolve using the actual destination harness overlay, not caller currentHarness. Preserve dynamic routing with explicit precedence: it must not overwrite an explicit tier or the adopted playbook tier. Evidence: `agents-plugin-tool/internal/mcp/agent_tools.go:84-99,158-181` route both paths; forwarded dynamic routing is at 164-170; `agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:591` currently uses currentHarness.
- Reject ambiguous simultaneous playbook + system_prompt_path. Preserve existing prompt/authority requirements and admission.
- Compatibility: legacy caller -> new daemon is directional T0 when playbook is omitted. New caller -> old daemon is NOT transparent: `agents-plugin-tool/internal/mcp/tool_arguments.go:101-170` rejects unknown arguments and `agents-plugin-tool/internal/mcp/agent_tools.go:443-459` requires tier. Shipped callers must discover schema support and retain explicit render + legacy spawn fallback when playbook is missing/unsupported. No store or event schema changes.

## Constraints

Applicable AGENTS.md Implementation Conventions (read before implementation):

- `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/`: shipped instructions remain downstream-resolvable.
- `ai-docs/manuals/skill-authoring.md` for changed rsrc, skills, and embedded conventions: apply the invariant checklist to changed Invariants/Constraints lines.
- `ai-docs/manuals/wsflow-mirroring.md` for shared playbooks and wsflow: regenerate mirrors and verify product-mode guidance and shims.
- `ai-docs/manuals/ws-mcp.md` for `agents-plugin-tool/internal/mcp/`: preserve dispatch, authorization, schema, and forwarding contracts.
- `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`: verify directional compatibility against the final code.
- `ai-docs/manuals/performance.md` for `agents-plugin-tool/`: interactive state stays in memory; count file operations per action before/after.

Owner verification rule: run Go tests remotely on `w5090`; do not run local `go test` on the Windows V3 PC. Ticket files themselves are Type 5 Git-tracked files; feature state adds no persisted storage type or disk schema.

Additional performance contract: pure in-memory rendering adds zero file touches, including no temporary prompt file write/read, plan reservation, or new credential persistence round-trip beyond existing spawn bookkeeping.

## Phases

### Phase 1: Inline rendering and authoritative child identity

Implement shared inline rendering and spawn integration in mcp and wsagent. Extend local dispatch, worker forwarding payloads, spawn request parsing, and schema together (search agentSpawnRequest and agentTools; evidence at `agents-plugin-tool/internal/mcp/agent_tools.go:218-240,443-459`). Resolve destination, target harness, tier, and authority before launch; bind the same authoritative key to rendered instructions, runner sessionSecret, mailbox identity, and workflow state. Reuse in-memory playbook assets and variable validation without invoking file-producing render machinery. Enforce plan-reserving playbook rejection and conflicting path rejection.

Verification on w5090: unit/integration tests for both dispatch paths, omitted/explicit tier, target harness overlays, dynamic routing precedence, malformed context, unknown/bare-stem validation, plan-reserving rejection without file creation, and legacy calls. Assert one child key at the resolved destination with intended role/parent authority, and zero added file touches for rendering. Test schema-based legacy fallback and unknown-argument old-daemon behavior. Guidance migration waits for Phase 2.

### Phase 2: Shipped call sites and mirrors

Depends on Phase 1. Update eligible non-lead-delegate shipped playbooks and workflow/manual guidance to inline ws/agent.spawn(playbook: ..., playbook_context: ...). Preserve the explicit lead-delegate plan flow and mixed-version fallback. Follow wsflow mirroring rules for shared resources and product-mode names.

Verification on w5090: run affected playbook/render contract and wsflow mirror/package tests, including assertions that delegate-implementer remains explicit, plan files remain author-written, inline guidance has the legacy fallback, and target-harness recommended tiers agree with actual launch. Record before/after lead turns and file-operation counts.
