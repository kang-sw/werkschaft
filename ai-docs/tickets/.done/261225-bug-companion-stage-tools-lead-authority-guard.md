---
title: "companion.speak/face/motion 무키·미등록 세션 키 로컬 호출 권한 가드 추가"
sage-review-design: completed
sage-review-completeness: completed
related:
  261225-bug-config-tune-declared-global-only-lead-authority: sibling lead-authority gap from the same isLeadOnlyTool audit; independent landing
  261127-feat-ws-companion-layered-agents-and-naming: predecessor that introduced the companion-body and companion-work markers
sage-review-design-reviewed: 3c9c37d5d65b91ee
sage-review-completeness-reviewed: 3c9c37d5d65b91ee
completed: 2026-12-25
---

# Enforce Lead and Companion-Body Session-Key Guard on companion.speak, companion.face, and companion.motion

## Background

During the `#417` follow-up audit of all `isLeadOnlyTool` MCP handlers (`id:unselfishexpeditedchubbygift`), every other lead-only tool (`git.merge`, `tickets.index_init`, `tickets.sage_stamp`, `workflow_manual`/`workflow_state`, `agent.*`, `pi.*`, `worktree.remove`/`list`, `session.*`, `curl`, `computer_use`, `daemon.*`, `conv.*`, `ext.chat.*`, `companion.*` memory/act, `memo.*`, `delegation.report`) was verified already safe on blank or unregistered `session_key` calls via `resolveToolRoot`, `requireLeadSessionKey`, `lookupSession`, or connection-bound gates.

The sole remaining exposure is `companion.speak`, `companion.face`, and `companion.motion` in `agents-plugin-tool/internal/mcp/companion_tools.go:445-475`:

- **Defect:** `server_dispatch.go:341-354` (lookup `:346`, `sessionToolAccess` `:350`) runs `sessionToolAccess` / `roleAllowsTool` (`server_inventory.go:39-41,612,755-780`) only when `callerFound` is true. `handleCompanionTool` (`companion_tools.go:327`, dispatched from `server_dispatch.go:777-781`) runs memory/body checks (`companion_tools.go:328-334`), and `companionPostureRefusal` (`companion_tools.go:272-297`, early return `:276-277`) returns `""` when `!callerFound`. Consequently, `companion.speak`, `companion.face`, and `companion.motion` proceed directly to `s.companion.CompanionSpeak("*", ...)`, `CompanionFace("*", ...)`, and `CompanionMotion("*", ...)` (`companion_tools.go:456,464,473`).
- **Exposure:** `agents-plugin-tool/cmd/ws-mcp/proxy.go:851` wires `opts.Companion = d` for every daemon-proxied connection. Any non-hosted local MCP client holding the loopback Bearer token that omits `session_key` or sends an unregistered/unknown key — directly or via `ws/do` inner re-entry (`server_dispatch.go:196-200`) — can drive the companion stage to speak arbitrary text, change expressions, or trigger motions. While zero disk or repo writes occur, this exposes a misleading-display surface on the Owner's companion stage.
- **Runtime caller safety:** Read-only search across `rsrc`, `skills`, `plugins`, `scripts`, Go code, and dashboard web sources confirmed zero non-test runtime callers intentionally invoke these tools keyless on non-hosted connections. Hosted leads omitting `session_key` remain unaffected because `companion.speak`/`face`/`motion` declare `session_key` (`tools_generated.go:580,583,586`, catalog `:1244-1246`), so `hostedSessionKeyRule` (`hosted_key.go:22-52`, schema probe `toolDeclaresSessionKey` `:62-66`; applied at `server_dispatch.go:225`) autofills the connection's own key, and dispatch also falls back to `s.hostedSessionKey()` for a blank `callerKey` (`server_dispatch.go:319-327`).
- **Registered-caller gating already in place:** For registered callers, `sessionToolAccess` → `companionMarkerAllowsTool` (`server_inventory.go:104-136`) already refuses `companion.speak`/`face`/`motion` to `companion-work` (`:129-131`), `rig-studio` (`rigStudioAllowsTool`, `wsagent/rig_studio_permission.go:31-36` excludes `companion.*`), and `mini-assistant` (`miniAssistantAllowsTool`, `mini_assistant.go:14-28` excludes `companion.*`), and `server_inventory.go:612` refuses non-lead scopes on `isLeadOnlyTool` (`isCompanionTool` included at `:39-41`). Only unmarked (`""`) and `companion-body` (`companionBodyBaseAllows`, `:57-78`) leads reach these handlers today, so the new guard changes outcomes only for blank/unregistered callers.
- **Direct handler callers:** `handleCompanionTool` is called only from `server_dispatch.go:781` and `return_shape_bound_hosts_test.go:75`; the latter passes `callerFound=true` for `companion.act`/memory/phone/delegate tools only (`:64-72`), never `speak`/`face`/`motion`.

## Decisions

- `(7830)` **[technical, auto-confirmed]** Add a handler-level caller check inside the `companion.speak`/`companion.face`/`companion.motion` branch of `handleCompanionTool` (`agents-plugin-tool/internal/mcp/companion_tools.go:445-475`) requiring a registered caller with `scope == roleLead` and allowed `companionRole` (`""` standard lead or companion-body lead), matching the `session_hire.go:28-31` lookup pattern rather than adding a broad dispatch-level guard across all `isLeadOnlyTool` tools.
  - `Rejected:` calling `requireLeadSessionKey` directly without verifying companion-body compatibility — companion-body leads legitimately invoke `companion.speak`/`face`/`motion` (`companion_tools_test.go:290-298`) and must remain allowed.
  - `Rejected:` adding a global dispatch-level key gate for all `isLeadOnlyTool` tools — would require exemptions for `ferrule`, `FRESH` `workflow_manual`, connection-bound `daemon.*`/`curl`/`conv.*`, and forwarding-worker `agent.*`/`pi.*` paths.
- `(7831)` **[technical, auto-confirmed]** Place the new session-key guard **after** the `s.companion == nil` availability check (`companion_tools.go:445-447`) so keyless calls in standalone builds with no companion host continue returning the existing `"companion host is not available"` error unchanged.
- `(7832)` **[announced, auto-confirmed]** Compatibility tier is **T0** (`ai-docs/manuals/release-compatibility.md:88`: role-authority refusal with tool, arguments, schema, and stored data unchanged and zero writes; standalone no-companion error preserved; no Compatibility Scenario Sheet row required).
- `(7833)` **[announced, auto-confirmed]** Ticket placement & priority: `261225-bug-companion-stage-tools-lead-authority-guard` promoted to `ready/` on `ticket/develop/261225-bug-companion-stage-tools-lead-authority-guard` for `linear_docs` landing onto `develop` and **low-priority** `/lead-run` dispatch (after `compaction-english-body-prompt-hardening` and `stop-tree`).

- `(7834)` **[technical, auto-confirmed]** Refusal shape: return `errorResponse(id, -32601, "tool not available in current <ns> MCP profile: <name>")` (the exact text and code the same handler's memory/body-only refusals use at `companion_tools.go:328-334` and dispatch marker refusals use at `server_inventory.go:612-613`) over a `session_hire.go:29`-style `toolTextResponse` error — reason: one refusal shape per handler and identical output to what a registered non-lead caller already receives. New tests assert this shape.
- `(7835)` **[technical, auto-confirmed]** The guard evaluates `callerFound && caller.scope == roleLead && (caller.companionRole == "" || caller.companionRole == CompanionRoleBody)` on the `caller`/`callerFound` already resolved by dispatch (`server_dispatch.go:341-347`, including the blank-key hosted fallback at `:325-327`) over a second `lookupSession(args["session_key"])` as `session_hire.go:28-31` does — reason: avoids a redundant key read (`performance.md`) and stays consistent with the dispatch-level identity. `(7830)`'s reference to `session_hire.go:28-31` names the lead-scope predicate, not a re-lookup.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **No schema, tool-list, or posture changes:** `tools/list`, declared `session_key` schema (`tools_generated.go:580,583`), hosted-lead autofill (`hosted_key.go:22-66`), and `companionPostureRefusal` behavior for registered sessions remain unchanged.
- **Companion-body compatibility:** Registered companion-body leads (`companion_tools_test.go:290-298`) and standard leads (`companion_tools_test.go:449`) must both continue succeeding on `companion.speak`, `companion.face`, and `companion.motion`.
- **Standalone error preservation:** When `s.companion == nil`, return the existing `"companion host is not available"` error before enforcing session-key authority.
- **Testing & static guards:** Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).

## Prior Decisions

- 261127-feat-ws-companion-layered-agents-and-naming (2026-11-28, Result (d7bc48ad)): "Capability markers & live-defect scoping (`5c2f05c3`): Added additive `companion-body` and `companion-work` markers" — bearing: supports
- 5c2f05c382 (2026-11-28, commit): "Defined companion-body and companion-work capability markers in sessionKeyRecord (T0 additive) and bound separate additive predicates beside isLeadOnlyTool/roleAllowsTool in server_inventory.go." — bearing: constrains
- 7fa3da7364 (2026-11-28, commit): "Seven companion.* MCP tools (speak, face, motion, phone_pickup, phone_read, phone_send, phone_putdown) enforce server-side laptop|phone posture lock in both Server.callTool and Server.callDiscoveryTools" — bearing: constrains
- 2cd80ba4e9 (2026-11-29, commit): "Retained legacy 2-tier phone and delegation MCP tools ... as T0-safe no-op/redirect aliases returning structured { deprecated }" — bearing: supports
- 261214-chore-mcp-schema-diet-companion-conv-final-lock (2026-12-17, Result (63184736cd33)): "audited all 31 Tier 2 tools, regenerated the catalog and fixtures, and removed all three production exception lists." — bearing: supports
- d428916cf1 (2026-12-22, commit): "test-only repairs under agents-plugin-tool/internal/mcp/ in lead-assigned files; preserve legacy wsflow bytes" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/companion_tools.go and companion_tools_test.go |
| scope.surface | public-interface | MCP tools companion.speak, companion.face, companion.motion gain a role-authority refusal for blank or unregistered callers; schema unchanged |
| scope.new_public_symbol | no | guard lives inside handleCompanionTool companion_tools.go:445-475; no new tool or exported symbol |
| scope.new_type_contract | no | reuses sessionEntry scope and companionRole fields; tools_generated.go:580,583,586 unchanged |
| scope.test_surface | existing | companion_tools_test.go:290-298 and :449 plus invokeCompanionTestTool and testCompanionHost helpers |
| complexity.reuse_points | confirmed | caller and callerFound args already passed at server_dispatch.go:781; roleLead server.go:254; CompanionRoleBody server_inventory.go:47; session_hire.go:28-31 lead check |
| complexity.side_effect_risk | moderate | refuses every keyless non-hosted call; hosted autofill hosted_key.go:22-52 and blank-key hosted fallback server_dispatch.go:325-327 must keep hosted leads working |
| risk.correctness | moderate | guard order after s.companion nil check :445-447 and ws/do inner key carry server_dispatch.go:189-200 must both hold |
| risk.fit | low | matches existing handler-level lead checks session_hire.go:28-31 and marker gating companionMarkerAllowsTool server_inventory.go:104-136 |
| risk.test | low | synchronous handler tests through existing companion test helpers; no waits needed under testing.md |
| risk.security_or_contract | moderate | authority gate on an MCP tool surface; T0 per release-compatibility.md:88 with schema and stored data unchanged |

## Phases

### Phase 1: Enforce lead/companion-body session-key guard in handleCompanionTool and add regression tests

**Implementation:**
1. In `agents-plugin-tool/internal/mcp/companion_tools.go:445-475` (`handleCompanionTool`), immediately **after** the `s.companion == nil` check (`:445-447`, before `switch name` `:450`) for `companion.speak`, `companion.face`, and `companion.motion`, require `session_key` to resolve to a registered session with lead authority (`roleLead`) whose companion role is either standard lead (`""`) or companion-body lead (refusing blank, unknown/unregistered, non-lead `delegate`/`leaf`, and disallowed companion sub-roles (`companion-work`, `rig-studio`, `mini-assistant`) with the `(7834)` refusal shape, gating on dispatch's `caller`/`callerFound` per `(7835)`, before invoking `s.companion.CompanionSpeak`/`CompanionFace`/`CompanionMotion`).
2. Confirm `ws/do` inner calls (`ws.companion.speak`, `ws.companion.face`, `ws.companion.motion`; catalog `TSPath` at `tools_generated.go:1244-1246`; outer-key carry at `server_dispatch.go:189`, re-entry `:196-200`) re-enter `handleCompanionTool` and inherit both the refusal (for blank/unknown non-hosted callers) and hosted/outer key autofill (for valid lead/body callers).
3. Add focused unit tests in `agents-plugin-tool/internal/mcp/companion_tools_test.go`:
   - Blank/omitted `session_key` and unknown/unregistered `session_key` on `companion.speak`, `companion.face`, and `companion.motion` (direct + `ws/do` inner) are refused with zero calls recorded on the fake companion host.
   - Registered non-lead (`delegate`/`leaf`) and disallowed companion-role callers (`companion-work`, `rig-studio`, `mini-assistant`; via dispatch these are already refused at `server_inventory.go:104-136`/`:612`, so cover the handler guard with direct `handleCompanionTool` calls passing `callerFound=true`) are refused with zero stage calls.
   - Every refusal asserts the `(7834)` `-32601` "tool not available in current <ns> MCP profile" shape.
   - Registered standard `lead` key, registered `companion-body` lead key, and hosted-lead omitted `session_key` (via `hostedSessionKeyRule`) all succeed.
   - `s.companion == nil` with blank/unknown `session_key` still returns `"companion host is not available"`.

**Verification:**
- Run `go test -race ./internal/mcp -run 'TestCompanion'` and full `go test -race ./internal/mcp/...` via `exec.locked` in `agents-plugin-tool/`.
- Run `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` via `exec.shell` in `agents-plugin-tool/`.

### Result (074318d959) - 2026-12-25

- **Landed:** `companionStageCallerAllowed(caller, callerFound)` in `agents-plugin-tool/internal/mcp/companion_tools.go`. `handleCompanionTool` checks it right after the `s.companion == nil` check and refuses `companion.speak`/`face`/`motion` unless the dispatch-resolved caller is a registered `roleLead` whose `companionRole` is `""` or `CompanionRoleBody`. The refusal is `errorResponse(id, -32601, "tool not available in current <ns> MCP profile: <name>")` (`(7834)`, `(7835)`). Commit: `eb764a7796`.
- **Tests (`074318d959`):** `TestCompanionStage*` in `companion_tools_test.go`. They cover:
  - Refusals: blank or unknown key through dispatch and through `ws/do` inner calls (-32601 shape, zero stage calls on the host). Direct `handleCompanionTool` calls for delegate, leaf, `companion-work`, `rig-studio`, `mini-assistant` and not-found callers.
  - Successes: standard lead, companion-body lead, hosted lead with the key omitted, and a valid `ws/do` inner call.
  - Standalone: with `s.companion == nil`, blank and unknown keys still get "companion host is not available".
- **Verification (local exec.shell):**
  - `go vet ./internal/mcp/`: ok.
  - `go test ./internal/mcp -run '^(TestCompanion.*|TestToolCatalogJSONReturnContracts|TestDocCompanionVisibilityAndPhonePiggyback|TestDeprecatedCompanionAliasesHiddenFromDiscoveryButStillCallable|TestDoImageCompanionPhoneDecorator|TestDoStateAuthorityMatrix|TestDoStateCompanionBodyReadsExistingDBZeroWrites|TestDoCompanionBurstAndPhonePiggyback|TestDoCompanionSecurityParity|TestReturnShapeBoundHandlers)$'`: ok.
  - `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: ok.
  - The lead withdrew the full-package `-race` run under Owner policy (7569)=a, since the change has no concurrency surface.
- **Review:** full review with four `:large` lenses (correctness, fit, test, performance) over `cdb516b296..074318d959`. All four came back clean, with no Critical or Important findings. The Minors are deferred:
  - The `s.hostedKey = ""` assignment in the blank/unknown refusal test does nothing because `hostedOnce` is not pinned first.
  - The args-copy loop is repeated three times; `maps.Clone` would replace it.
  - The `074318d959` commit message says the non-lead role cases go through dispatch; they actually call the handler directly.
- **Compatibility:** T0 (`(7832)`). Schema, tool list and stored data are unchanged, and the call makes zero writes.


## Resolution (2026-12-25)

Handler-level lead/companion-body caller guard on companion.speak/face/motion; T0.
