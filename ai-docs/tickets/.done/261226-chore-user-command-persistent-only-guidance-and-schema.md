---
title: User Command 영구·재사용 전용 스키마·툴 설명 및 리드 매뉴얼 경계 강화
blocked-by: [261208-feat-call-user-oneshot-command-action]
related:
  261208-feat-call-user-oneshot-command-action: prerequisite
  261210-feat-call-user-command-exec-nudge: related
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 652bfa75fb8a7dde
sage-review-completeness-reviewed: 652bfa75fb8a7dde
promoted: 2026-12-26
completed: 2026-12-26
---

# User Command 영구·재사용 전용 스키마·툴 설명 및 리드 매뉴얼 경계 강화

## Background

Dashboard command cards (`session.register_user_command`) are meant to be a small set of persistent, reusable workflow buttons. Leads currently register situational, one-time commands as cards, which clutters the dashboard. The correct channel for a one-shot command is the `command` argument of `session.call_user` (the user holds Play once; the completion wakes the lead).

Why leads drift today (verified in this worktree):

- `session.register_user_command` (`agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts`) says "Register a reusable dashboard command as a persistent bash card" but never says one-shot commands do not belong there or names the alternative. Brief: "Upsert a hosted lead's command card. Users approve each run."
- `session.call_user` documents `command` ("One inspectable bash command ... The user holds Play for 1s to run it once") but does not say it is the required route for one-shot/situational commands, and does not point away from the card tool.
- The lead workflow manual's `### User commands` section in `agents-plugin-wsflow/rsrc/lead-workflow-manual/alerts-and-peers.md` sits inside a `<!-- ws:full-only:start/end -->` block. `selectPlaybookBlocks` (`playbook_render.go`) drops `ws:full-only` text only when `noAgentMode()` is on (`WS_MCP_NO_AGENT=1`, the standalone agentless wsflow plugin launcher), so the "compact" render in this ticket means the agentless render. The one-shot half (`call_user` paragraph) stays in agentless renders, but the only mention of the card tool, with its "repeatable shell commands" trigger, is invisible there.
- Hosted sessions force `WS_MCP_NO_AGENT=0` (`agents-plugin-tool/internal/wsagent/hosted_plugins.go` `HostedPluginEnvironment`, and `cmd/ws-mcp/agent_mcp.go` worker render env), and the card tools and `call_user.command` are admitted only for open hosted leads (`TestUserCommandToolsAreListedOnlyToAHostedLead`). Leads that can register cards therefore already render the `### User commands` section today. The drift comes from its wording ("or for repeatable shell commands" with no one-shot exclusion), not from hiding the section. Moving it out of `ws:full-only` (9211) keeps the boundary in every render mode. The primary fix is the boundary wording itself (9212).
- `<ws:ucmd-add>` (`agents-plugin-tool/internal/wsinbox/user_command.go`) is a user-initiated request to add a card; it is user intent and is not part of the problem.

## Decisions

Owner decision confirmed 2026-12-26 18:29 KST (WB (7728)=a):

- **Scope: T0 hardening only.** Tighten the `session.register_user_command` and `session.call_user` tool briefs, descriptions, and parameter descriptions to draw an explicit mutual boundary: one-shot/situational commands MUST go through `session.call_user.command`; `session.register_user_command` is strictly for persistent, standing, reusable workflow commands. Keep the lead workflow manual boundary visible in compact manual mode. Add contract tests locking the boundary wording without breaking shipped-surface hygiene.
- **Compatibility Tier: T0 (transparent).** Description, brief, manual, and test updates only. No schema tightening (no new, renamed, or newly required fields; no changed types or enums) and no runtime refusal changes.
  - *Rejected (b):* card-count warnings or an optional `reusable_reason` field.
  - *Rejected (c):* new required schema fields or heuristic runtime one-shot rejection guards (compat and false-positive risk).
- **(9210) Schema diet:** keep the 1450-byte cap in `TestUserCommandListAndSchemaBudget` intact. Trim redundant wording in `session.register_user_command` so the explicit persistent-only / no-one-shot (`session.call_user.command`) boundary fits strictly under 1450 bytes.
  - *Rejected:* raising the 1450-byte schema cap in `TestUserCommandListAndSchemaBudget`.
- **(9211) Compact manual boundary:** promote a concise `### User commands` boundary (1-2 lines) out of `ws:full-only` in `alerts-and-peers.md`. It explicitly forbids one-shot/situational cards, routes them to `call_user.command`, and keeps `unregister_user_command` visible, so compact lead manuals always retain the persistent-only rule without duplicating it across two paragraphs.
  - *Rejected:* keeping the boundary hidden inside `ws:full-only`; duplicating it into the alerts-and-alarms paragraph while dropping User commands in compact mode.
- **(9212) Premise correction for (9211), auto-confirmed (technical):** keep the (9211) move even though hosted leads, the only callers that can register cards, already render `ws:full-only` text (`WS_MCP_NO_AGENT=0` forced for hosted sessions). The move is cheap and keeps the rule in agentless renders as well. The rewritten boundary sentence is the change that actually fixes the drift for hosted leads, so tests must assert it in the hosted/full render and in the agentless render.
  - *Rejected:* dropping (9211) and keeping `### User commands` inside `ws:full-only`. It saves nothing, and agentless renders would still lose the one place that names the card tool's limits.

## Constraints

- **Shipped surface (`ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`):** tool text and the lead manual ship downstream. They must be project-neutral, stem-free, and must not cite devenv-only paths, tickets, or commits. Re-read every changed sentence as a downstream reader.
- **Forbidden substrings:** `TestUserCommandToolDescriptionsAreShippedText` (`user_commands_test.go`) rejects `ws/`, `wsflow`, `ws:`, `agents-plugin`, `ai-docs`, `ticket`, `devenv`, `scripts/install-claude-plugin.sh`, and the regex `\b26\d{4}-|\b[0-9a-f]{7,40}\b` in `register_user_command` and `unregister_user_command` descriptions. Refer to the sibling tool as `session.call_user` (no `ws/` prefix) and avoid the word "ticket". `call_user` text is not covered by that test, so keep it equally clean and add the same guard for it (Phase 1).
- **Schema byte budget:** `TestUserCommandListAndSchemaBudget` caps each user-command tool schema at 1450 bytes. `session.register_user_command` measures **1400 bytes** now (list 633, unregister 614), leaving ~50 bytes. Added boundary wording must be offset by trimming existing text; the cap is not raised (9210). The global cap `toolSchemaByteCap = 1450` (`tool_schema_size_test.go#L21`, `TestListedToolSchemasFitByteCap`, `TestAllToolSchemasFitByteCapRatchet`) also binds `session.call_user`, which is about 1304 bytes now (estimated from `tools_generated.go#L564`), so the boundary wording added to its description and `command` property has roughly 145 bytes of headroom.
- **Compact tool-catalog budget (`tool_catalog_test.go` `TestToolCatalogTiersAndBudget`, `do_budget_readers_test.go`, `code_mode_tier2_test.go`):** keep `Brief` one short sentence; tool counts (183 defs, 49 core, 13 direct) and tiers (both tools stay Tier 2) are unchanged. `session_call_user_test.go` `TestSessionCallUserSchemaAndHostOptions` pins required `[session_key, message]`, exactly 8 properties, types, and the `urgency`/`format` enums; none may change.
- **Mirroring (`ai-docs/manuals/wsflow-mirroring.md`):** edit `agents-plugin-wsflow/rsrc/lead-workflow-manual/alerts-and-peers.md` directly (no mirror tree); regenerate the shipped resource manifest after the edit. Keep `{{.McpNamespace}}` templating in the manual. Marker semantics are in `playbook_render.go` (`ws:full-only`); vanilla renders must stay free of marker residue (`vanillaManualResidueMarkers` in `workflow_mode_manual_test.go`).
- **Compatibility (`ai-docs/manuals/release-compatibility.md`):** T0 only. `runtime.json` tool-version ranges stay unchanged because no tool is added or removed.
- **Performance (`ai-docs/manuals/performance.md`):** no runtime-path change; nothing to measure beyond not growing the tool-list payload materially.
- **Testing (`ai-docs/manuals/testing.md`):** new tests assert contract facts (the boundary is stated, the sibling tool is named, the manual keeps the boundary in compact mode), not whole-sentence prose pins, and use no sleeps or timers.
- **`policy.worker-race-test-scope`:** text, schema-description, and test-only change with no concurrency; `-race` is not required.
- **Untouched:** `wsinbox/user_command.go`, `<ws:ucmd-add>` emitters, dashboard view code, and runtime handlers (`user_commands.go`, `session_call_user.go`) stay unchanged.
- **Golden and baseline fixtures pin this text:** `testdata/tools_golden.json` holds full descriptions (`TestToolsGoldenParity`, regenerate with `WS_REGEN_TOOLS_GOLDEN=1`). `testdata/return-shapes/baseline.json` hashes the brief catalog and per-tool detail JSON/text (`TestDocReturnShapePreservesExistingSurfaces`, regenerate with `WS_REGEN_RETURN_SHAPE_BASELINE=1`). `testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden` each contain the `### User commands` line (`TestHarnessWordingGolden`, regenerate with `WS_REGEN_HARNESS_WORDING_GOLDEN=1`). Regenerate them only after reviewing the intended diff. `agents-plugin-tool/internal/wspackage/generated/` is untracked except `PLACEHOLDER`, so only `agents-plugin-wsflow/rsrc/manifest.json` (entry `lead-workflow-manual/alerts-and-peers.md`) changes on manifest regen.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261208-feat-call-user-oneshot-command-action (2026-12-08, Decisions): "Open hosted leads only & session_key identity match: Bundled command on ws/session.call_user is admitted only for authenticated open hosted leads, mirroring register_user_command" — bearing: constrains
- 261210-feat-call-user-command-exec-nudge (2026-12-10, Background): "Standing session.register_user_command cards must retain their existing no-wake passive receipt behavior." — bearing: supports
- 261208-feat-user-command-locked-steps-and-pipeline-runner (2026-12-08, Decisions): "Extend both session.register_user_command (plus the dashboard user-command CRUD HTTP routes) and the session.call_user one-shot command" — bearing: supports
- 69768ac58e (2026-12-10, commit): "Keep self-contained lock guidance within serialized schema limits: register 1369 bytes, list 448 bytes (1450-byte cap)." — bearing: constrains
- e8c255fc86 (2026-12-16, commit): "The generated input schemas, signatures and briefs are unchanged, with the largest wire definition still at 1,440 B." — bearing: constrains
- 38bf59da1b (2026-12-22, commit): "Assignment constraints: legacy wsflow bytes, catalog budgets, and agentless denials preserved; no new substantive prose, no new workflow markers in legacy text" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | toolsot/13_session.d.ts, tools_generated.go, alerts-and-peers.md, rsrc/manifest.json, tools_golden.json, return-shapes/baseline.json, three harness-wording workflow-manual goldens, user_commands_test.go, session_call_user_test.go, a manual render test |
| scope.surface | public-interface | session.register_user_command and session.call_user descriptions and briefs plus the shipped lead workflow manual; description-only |
| scope.new_public_symbol | no | none; no tool, parameter, or exported Go symbol added |
| scope.new_type_contract | no | schema shape pinned unchanged by TestSessionCallUserSchemaAndHostOptions 8-property and required pin |
| scope.test_surface | existing | user_commands_test.go TestUserCommandToolDescriptionsAreShippedText; session_call_user_test.go; playbook_render_test.go agentless printPlaybook pattern; workflow_mode_manual_test.go |
| complexity.reuse_points | confirmed | forbidden-substring loop user_commands_test.go#L250-L264; agentless render playbook_render_test.go#L120-L127; vanillaManualResidueMarkers workflow_mode_manual_test.go#L189 |
| complexity.side_effect_risk | low | text and fixture regeneration only; no runtime handler or schema-shape change |
| risk.correctness | low | no behavior change; only wording guides lead routing |
| risk.fit | moderate | register_user_command schema is 1400 of 1450 bytes, so boundary wording must displace existing lock guidance text; downstream shipped-text hygiene applies |
| risk.test | moderate | three regen-gated fixtures (tools golden, return-shape baseline, harness-wording goldens) plus new contract assertions must avoid prose pins |
| risk.security_or_contract | low | T0 description-only; tool counts, tiers, and schema shapes unchanged |

## Phases

### Phase 1: Tighten MCP tool schema descriptions, compact-safe lead manual boundary, and contract tests

Goal: leads in any manual mode see an explicit mutual boundary between the two tools; behavior is unchanged.

Edits:

1. `agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts` (source of truth; do not hand-edit `tools_generated.go`):
   - `register_user_command`: JSDoc description and `@brief` state it is only for persistent, standing, reusable workflow commands and that one-shot or situational commands go through `session.call_user` `command`. The `id` parameter note reinforces a stable, long-lived id. Keep the existing `$WS_MCP_BIN` lock guidance if the byte budget allows, otherwise shorten it so the schema stays strictly under 1450 bytes (9210). Any shortening must keep the `"$WS_MCP_BIN" lock ... -- <cmd>` form and the rule that the `--` separator is required (no test pins this text; prior commit 69768ac58e requires self-contained lock guidance). Trim elsewhere first, for example the `Inspect with session.list_user_commands.` sentence or the cwd clause.
   - `call_user`: description and the `command` parameter note state that this is the route for one-shot/situational commands (user holds Play once, completion wakes the lead) and that standing reusable commands belong to `session.register_user_command`. Do not add, rename, or retype any parameter.
   - `unregister_user_command`: no change unless a one-clause pointer fits the 1450 cap.
2. Regenerate: from `agents-plugin-tool/internal/mcp/` run `go generate ./...` (the directive in `server_schemas.go` runs `go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go`). Expect changes in `tools_generated.go` near the `session.register_user_command` / `session.call_user` entries (about lines 564-585, 990-1005, and the catalog entries around 1250-1253). After reviewing that diff, regenerate `testdata/tools_golden.json` (`WS_REGEN_TOOLS_GOLDEN=1`, `TestToolsGoldenParity`) and `testdata/return-shapes/baseline.json` (`WS_REGEN_RETURN_SHAPE_BASELINE=1`, `TestDocReturnShapePreservesExistingSurfaces`). Only the entries for the edited tools and the brief-catalog hash may change.
3. `agents-plugin-wsflow/rsrc/lead-workflow-manual/alerts-and-peers.md`: per (9211), move a concise 1-2 line `### User commands` boundary out of `ws:full-only`: it forbids one-shot/situational cards, routes them to `call_user.command`, and keeps `unregister_user_command` visible, without duplicating the rule in the alerts paragraph. Keep `{{.McpNamespace}}/session.call_user` and `{{.McpNamespace}}/session.register_user_command` forms and balanced `ws:full-only` markers (drop the now-empty marker pair if nothing remains inside it). Then run `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` from the repo root, and regenerate `testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden` (`WS_REGEN_HARNESS_WORDING_GOLDEN=1`, `TestHarnessWordingGolden`) after reviewing the diff.
4. Tests (contract-level, no prose pins):
   - `user_commands_test.go`: extend `TestUserCommandToolDescriptionsAreShippedText`'s style with a boundary test asserting the `register_user_command` description mentions `session.call_user` and a persistent/reusable marker word, and keep the 1450 cap unchanged.
   - `session_call_user_test.go`: add an assertion that the `call_user` description or `command` property description names `session.register_user_command`, plus the same forbidden-substring and ticket-stem/commit checks. Leave the 8-property pin intact.
   - Manual render test (in `workflow_mode_manual_test.go` or next to `TestPlaybookPrintAgentlessManualKeepsNativeExploration` in `playbook_render_test.go#L120-L127`): assert that the agentless (`WS_MCP_NO_AGENT=1`) lead manual includes the persistent-only / `call_user.command` boundary (naming `register_user_command`, `unregister_user_command`, and `call_user.command`), that the hosted/full render keeps it, and that neither has residue markers. Name new tests so the Verification `-run` filter selects them.

Out of scope: schema changes, runtime refusal or warning logic, card-count limits, `reusable_reason`, dashboard or `<ws:ucmd-add>` changes.

Verification (from `agents-plugin-tool/` unless noted; no `-race`):

```bash
go generate ./internal/mcp/...
git diff --stat   # only toolsot/13_session.d.ts, tools_generated.go, the manual, rsrc/manifest.json, tools_golden.json, return-shapes/baseline.json, harness-wording *-workflow-manual.golden, tests
go test ./internal/mcp -count=1 -run '^(TestUserCommand|TestSessionCallUser|TestToolCatalog|TestDoUserCommandList|TestWorkflowMode|TestWorkflowManual|TestToolsGoldenParity|TestDocReturnShape|TestHarnessWordingGolden|TestPlaybookPrintAgentless|TestVanilla|TestListedToolSchemasFitByteCap|TestAllToolSchemasFitByteCapRatchet)'
go test ./internal/wsrsrc -count=1
cd .. && python3 agents-plugin-tool/scripts/generate-package-assets.py --check
python3 -m unittest discover agents-plugin-wsflow/tests
```

Acceptance:

- `register_user_command` and `call_user` text each name the other tool and state the one-shot vs persistent rule; `tools_generated.go` matches the regenerated output with no hand edits.
- `TestUserCommandToolDescriptionsAreShippedText`, the 1450-byte budget (cap not raised; `register_user_command` strictly under 1450), the global 1450-byte cap for `call_user` (`TestListedToolSchemasFitByteCap`, `TestAllToolSchemasFitByteCapRatchet`), the 8-property pin, and tool-count/tier assertions pass unchanged.
- Agentless (`WS_MCP_NO_AGENT=1`) and hosted/full manual renders both contain the boundary; vanilla, agentless, and full renders have no marker residue.
- Regenerated fixtures (tools golden, return-shape baseline, harness-wording goldens) change only for the edited tools and the manual line.
- `generate-package-assets.py --check` and the wsflow unit suite pass; no runtime handler or schema-shape change appears in the diff.

### Result (75801b5a23) - 2026-12-26

Landed (b47814f72d..75801b5a23):

- `1c28d8a8f7`: `toolsot/13_session.d.ts` wording plus regenerated `tools_generated.go`.
  - `session.register_user_command`: the description now says the tool is only for standing, reusable workflow commands and sends one-shot or situational commands to `session.call_user` `command`. The brief is now "Upsert a persistent command card; one-shots use call_user." The `id` parameter note now says "Long-lived".
  - Trimmed from `register_user_command`: "Inspect with session.list_user_commands." and the "in the worktree or cwd" clause. The `"$WS_MCP_BIN" lock ... -- <cmd>` form and the `--` separator rule are unchanged.
  - `session.call_user`: the description names `session.register_user_command` for standing, reusable commands, and the `command` note says "one-shot".
  - `alerts-and-peers.md`: `### User commands` moved out of `ws:full-only` (the empty marker pair was removed). It now forbids one-shot/situational cards and routes them to `call_user.command`; `unregister_user_command` stays named.
- `042c8f999f`: token-level tests and regenerated fixtures.
  - New tests: `TestUserCommandRegisterDescriptionNamesOneShotRoute`; `TestSessionCallUserDescriptionNamesPersistentRoute`, which shares the shipped-text leak guard via `assertShippedToolDescription` and covers every `call_user` property description; and `TestPlaybookPrintAgentlessManualKeepsUserCommandBoundary` (agentless and hosted subtests, residue markers).
  - Regenerated fixtures: `tools_golden.json`, `return-shapes/baseline.json`, the three harness-wording goldens, and `rsrc/manifest.json`.
- `75801b5a23`: `TestLegacyWorkflowManualAssembledBytesPinned` repinned. Each harness assembly grows by +69 B.

Byte evidence (vs base b47814f72d):

- Schema bytes: `register_user_command` 1400 -> 1418, `call_user` 1304 -> 1430 (1450 cap unchanged), `unregister` 614 unchanged.
- Brief catalog: standard lead 23743 -> 23743, full lead 31982 -> 31980. `register_user_command` brief 60 -> 58 B; the `call_user` brief is unchanged.

Verification:

- Focused `go test ./internal/mcp -run '^(TestUserCommand|TestSessionCallUser|TestToolCatalog|TestDoUserCommandList|TestWorkflowMode|TestWorkflowManual|TestToolsGoldenParity|TestDocReturnShape|TestHarnessWordingGolden|TestPlaybookPrintAgentless|TestVanilla|TestListedToolSchemasFitByteCap|TestAllToolSchemasFitByteCapRatchet)'`: PASS.
- `go vet ./internal/mcp`: PASS.
- `go test ./internal/wsrsrc`: PASS.
- `generate-package-assets.py --check`: exit 0.
- wsflow unittest: 271 tests with 1 failure, the pre-existing `test_go_string_literals_downstream_neutral` (grammarpack `runtime.go`, not touched); 5 skipped.

Review: lite (lead-selected), clean. One Minor: the hosted subtest also passed before the move, which (9212) allows.
