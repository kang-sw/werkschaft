---
title: "explore 플레이북 정식 1급 탐색 워커 승격 및 배치·인라인 호환 개편"
related:
  261130-feat-ws-agent-spawn-inline-playbook: Adds inline selection and tier adoption for the same explore stem.
  261130-feat-ws-agent-spawn-batch-collect: Adds per-item spawning and collection of completed exploration turns.
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 69832b1684d9afc2
sage-review-completeness-reviewed: 69832b1684d9afc2
completed: 2026-12-01
---

# Make the Explore Playbook a First-Class Read-Only Worker

## Background

Hosted leads need a reusable, evidence-citing exploration worker for scoped questions that warrant delegation. The June pivot made host-native exploration the primary dispatch and kept the packaged `explore` prompt as compatibility fallback. The current subagent rules still prescribe native exploration. The lead manual delegates its exploration wording to `ExploreAgent`: MCP-only hosted leads already use read-only `agent.spawn`, and native-first leads prefer a native worker with a hosted option when a specific tier is needed (`agents-plugin-tool/internal/mcp/playbook_terminology.go#L107-L129`, `agents-plugin-tool/internal/mcp/playbook_terminology.go#L177-L197`). The existing playbook ships in both distributions and already owns a configurable exploration route. `ai-docs/tickets/.done/260615-refactor-native-explore-dispatch-skill-guidance.md:119-130,146-162`, `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:82-105`, `agents-plugin/rsrc/subagent-rules.md:7-20`, `agents-plugin/rsrc/manifest.json:13,34,49`, `agents-plugin-wsflow/rsrc/manifest.json:13,34,49`.

## Decisions

1. **(1879)=a.** Promote and modernize `agents-plugin/rsrc/explore/explore.md` as the canonical read-only exploration playbook for hosted `ws/agent.spawn`. This revises the fallback-only posture of `260615-refactor-native-explore-dispatch-skill-guidance` for hosted dispatch and retains host-native exploration where the external harness owns delegation. A separate stem such as `explore-worker` would duplicate the existing `playbook-explore -> explore:*` routing, configuration UI identity, and test coverage. Retain the original stem and route. `agents-plugin/rsrc/explore/explore.md:1-13`, `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go:74-113`, `agents-plugin-tool/internal/wsconfig/tier_routing_test.go:103-126,382`.
2. **(1880)=a.** Ship this resource change independently using today's `playbook.render("explore")` followed by `ws/agent.spawn`. The related tickets add the inline `playbook: "explore"` argument (pending 261130-feat-ws-agent-spawn-inline-playbook) and `ws/agent.spawn_batch` per-item dispatch and collection (pending 261130-feat-ws-agent-spawn-batch-collect) when their respective capabilities are available. Either companion can be absent at the exploration ticket's implementation or release. The batch ticket's own merge order puts inline rendering first (`ai-docs/tickets/ready/261130-feat-ws-agent-spawn-batch-collect.md#L14-L14`, `ai-docs/tickets/ready/261130-feat-ws-agent-spawn-batch-collect.md#L39-L39`). `agents-plugin-tool/internal/mcp/agent_tools.go:219-238,443-459`, `ai-docs/tickets/ready/261130-feat-ws-agent-spawn-inline-playbook.md:16-29`, `ai-docs/tickets/ready/261130-feat-ws-agent-spawn-batch-collect.md:16-40,97-101`.
3. **Frontmatter and rendering.** Set the fields below. The loader recognizes all five fields, and tier registration uses `tier-role`, `tier-parent`, and `tier` independently of any `role:` value. Keep `explore` without a `role:` field (Decision 7). Use a neutral self-description and express the mutation stop and single-turn behavior directly. Remove the three legacy variable declarations from `explore` when their interpolations are removed. Retain the shared `ExploreAgent`, `SpawnIdiom`, and `ContinueIdiom` definitions and their still-live consumers. Update old assertions that pin the fallback prose, preserving cross-harness rendering coverage. The default render needs no caller variables and splices no credential block. Future inline dispatch uses the companion's single child key (pending 261130-feat-ws-agent-spawn-inline-playbook). `agents-plugin/rsrc/explore/explore.md:1-10,13,20-22`, `agents-plugin-tool/internal/wsrsrc/loader.go:160-178,308-350`, `agents-plugin-tool/internal/wsrsrc/tier_roles.go:25-56`, `agents-plugin-tool/internal/mcp/playbook_render.go:199-249`, `agents-plugin-tool/internal/mcp/playbook_terminology_test.go:139-151`.

   ```yaml
   kind: render
   delegates: false
   tier: small
   tier-role: playbook-explore
   tier-parent: explore:*
   ```

4. **Worker contract.** Read and search within the caller's question. Cite downstream-resolvable `path:line` evidence for factual claims. Corroborate ambiguous, partial, or conflicting matches and stop once the evidence supports an answer or the remaining gaps are known. Stop immediately on a mutation request and return the reason in the final report before taking any requested action. The worker performs no file edits, commits, ticket changes, mailbox writes, or child delegation. Complete the task in one turn. If scope or evidence is incomplete, record assumptions, gaps, and possible follow-ups in the final answer. A collected worker never sends a mid-turn question or waits for a reply. Return the report as final output for the existing completion path, including on a mutation stop. The generic parent-address instruction currently mentions `mailbox.send`, and read-only authority permits that tool. The playbook must explicitly direct this worker to use final output as its sole report. Collection can hold intermediate mail until the turn is terminal (pending 261130-feat-ws-agent-spawn-batch-collect). `agents-plugin/rsrc/explore/explore.md:15-37`, `agents-plugin-tool/internal/wsagent/runner_instructions.go:15-36`, `agents-plugin-tool/internal/mcp/agent_tools_test.go:596-625`, `ai-docs/tickets/ready/261130-feat-ws-agent-spawn-batch-collect.md:28-34`.

   Every report is concise English Markdown with these headings in this order. Use a short explicit empty value when there is nothing to report under a heading. Follow-ups identify useful further investigation for the caller.

   ```markdown
   ## Answer
   ## Evidence
   ## Assumptions / Gaps
   ## Omitted / Deferred
   ## Follow-ups
   ```

5. **Caller guidance.** Update the lead manual's `Spawning helpers` and `Choosing a tier` and the subagent rules' `Exploration Helper`. Keep direct search for a known target and the external harness's native exploration route where applicable. Whenever routing exploration through hosted `agent.spawn`, give the child the packaged `explore` instructions and `authority: "read-only"`. Supply an English scoped question and the relevant checkout or boundaries in the task prompt. On the render path, pass the returned prompt path and tier, using the existing render/worktree binding. Default to the configured exploration route at small. For a broader question, render with `tier_override: "medium"` and pass the resulting role tier through. An explicit spawn tier such as `explore:medium` selects the broader exploration route when the caller intends to override the recommendation. Preserve harness-specific selection, including native-first policy, and use runtime namespace wording in shipped guidance. `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md:82-110`, `agents-plugin/rsrc/subagent-rules.md:7-20`, `agents-plugin-tool/internal/mcp/playbook_terminology.go:118-167,178-202`.

   Tool shapes for the two single-spawn paths, with the caller's session key and any supported checkout arguments supplied normally:

   ```text
   ws/playbook.render(name: "explore")
   ws/agent.spawn(prompt: "<scoped question>", system_prompt_path: "<returned path>", tier: "<returned tier>", authority: "read-only")

   ws/agent.spawn(prompt: "<scoped question>", playbook: "explore", authority: "read-only")
   ```

   Use the inline form only when the advertised spawn schema supports it. With inline selection, omitted tier adopts the playbook recommendation. When batch collection is available, use the same applicable spawn arguments per item. Use individual spawns when the batch tool is absent. Keep the rendered-path form available when inline selection is absent, including for batch items if that is the supported call shape.

   Guidance boundaries:
   - The lead manual has no product-mode markers, and the wsflow tree ships byte-identical to agentless leads that have no `agent.spawn`. Make new hosted-route text conditional on the `{{.ExploreAgent}}` expansion being an `agent.spawn` subagent, or wrap it in `<!-- ws:full-only:start -->` / `<!-- ws:full-only:end -->` blocks (`agents-plugin-tool/internal/mcp/playbook_render.go:17-28`). Check the rendered manual under each expansion: MCP-only, native-first, spawn-only, external-native, and agentless.
   - `agents-plugin/rsrc/subagent-rules.md` has no frontmatter or template variables. Meet "runtime namespace wording" there with generic tool phrasing (for example "the workflow `playbook.render` tool"), as its `Branches` section already does; add no namespace variable to that file.
   - Other `{{.ExploreAgent}}` consumers (`ticket-worker`, `ticket-worker-elevated`, `lead-discuss`, `lead-mockup`, `mockup-writer`, `lead-coauthor-paged-document`) stay unchanged in this ticket, and the shared Go `ExploreAgent` term keeps its current expansion. Routing those call sites through the packaged `explore` prompt is out of scope here and is not covered by the inline companion's Phase 2 sweep, which targets existing render-then-spawn sites only; record it as a follow-up in the Result.
6. **Compatibility tier for this ticket is T0 transparent, additive rsrc.** The generators write hashes for the revised resources under the same keys and schema version 1. Old and new resource readers accept the same manifest shape, parse the existing metadata keys, and verify each matched resource/manifest pair. Installed binaries use their build-owned assets by default. An older binary reading the regenerated checkout resources still uses the same loader contract and render entry point. Reopening with the new binary reads its own bundled pair or the configured checkout pair without migration. Runtime reads do not rewrite the resources. No persisted workflow state or spawn schema is changed here. Inline and batch protocol compatibility remain graded in the related tickets. `agents-plugin-tool/internal/wsrsrc/manifest.go:22-38,46-85`, `agents-plugin-tool/internal/wsrsrc/wsrsrc.go:8-11,72-76`, `agents-plugin-tool/internal/wsrsrc/loader.go:126-153,284-305,308-350`, `agents-plugin-tool/internal/wspackage/package.go:57-81`, `agents-plugin/rsrc/manifest.json:1-3,13,34,49`, `agents-plugin-wsflow/rsrc/manifest.json:1-3,13,34,49`.
7. **(1904) Single credential: `explore` declares no `role:`.** Role-less over `role: delegate` - `role:` drives only render-time key minting (`agents-plugin-tool/internal/mcp/playbook_render.go:199-231`, `agents-plugin-tool/internal/mcp/playbook_vars.go:409-420`). A delegate (or leaf) role makes a lead render splice a second key whose block says "Use this key in all ws tool calls", while hosted spawn's runner instructions name the spawn key for every call (`agents-plugin-tool/internal/wsagent/runner_instructions.go:18-40`); only `role: worker` gets disambiguating two-key wording. Without a role, the standalone render-plus-spawn worker holds exactly the spawn key, read-only authority is enforced per process regardless of key scope (`agents-plugin-tool/internal/mcp/permission_gate.go:24-42`), and the companion's inline path likewise yields one key. Rejected: `role: delegate` with prose ranking the two keys - conflicting credential instructions in one prompt and an unused minted key per render; extending the worker-role two-key wording to delegate renders - a render-code change that also alters `reference-discovery` and leaves this T0 rsrc-only scope. Native-first and external harnesses keep host-native exploration (Decision 5), so no in-scope route needs a render-minted key.

## Constraints

- Read `ai-docs/manuals/skill-authoring.md` before changing shipped prompt text. Apply its seven rule tests to each changed constraint and keep process and output instructions in their respective sections. `ai-docs/manuals/skill-authoring.md:55-83,115-133`.
- Follow `ai-docs/manuals/shipped-surface-boundary.md` for all shipped text and fixtures that pin it. Keep this ticket's repository-specific evidence, history, and build instructions in this ticket. `ai-docs/manuals/shipped-surface-boundary.md:7-47`.
- Follow `ai-docs/manuals/wsflow-mirroring.md`. Edit canonical resources first, generate the canonical manifest, regenerate the byte-identical wsflow rsrc tree including its manifest, then regenerate embedded assets. `ai-docs/manuals/wsflow-mirroring.md:263-291`, `agents-plugin-tool/scripts/generate-package-assets.py:74-122`.
- Read `ai-docs/manuals/ws-mcp.md` before changing MCP render fixtures, adapter text, or tests. Exercise the hosted entry point through the daemon route described there. `ai-docs/manuals/ws-mcp.md:2228-2238`.
- Follow `ai-docs/manuals/release-compatibility.md` for the directional T0 verdict and `ai-docs/manuals/performance.md` for tooling changes. Reuse existing render, spawn, and report I/O. The worker contract adds no files or writes to interactive exploration. `ai-docs/manuals/release-compatibility.md:53-68,149-153`, `ai-docs/manuals/performance.md:12-44`.
- Keep the feature to the existing playbook, caller guidance, generated artifacts, and focused verification. Inline spawn parsing, batch collection internals, global runner instructions, and external harness policy remain outside this phase.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin/rsrc/`, `agents-plugin/skills/`, `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin/rsrc/`, `agents-plugin/skills/`, `agents-plugin/hooks/`, `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- 00a158429 (2026-11-22, commit): "nativeFirstManualRewrites matches rendered manual prose verbatim; a manual wording change silently disables the agy rewrite" — bearing: constrains
- 261122-feat-ws-harness-native-subagent-preference (2026-11-22, commit): "only the agy-lead print path (workflow_manual and playbook.read with the native preference) changes" — bearing: constrains
- 5016be289 (2026-11-22, commit): "Role names are the playbook stem; explore uses playbook-explore (1534) so the explore group node stays distinct." — bearing: supports
- 6ceff7e97 (2026-11-21, commit): "Phase 4 keeps agent.spawn playbook-unaware: playbook.render owns the file and recommendation, while agent.spawn only delivers the selected path." — bearing: supports
- 261117-feat-ws-hosted-prompt-assembly (2026-11-17, Decisions): "**(1903) Set the renderable `explore` brief's recommended bare tier to `small`.** Owner (1903)=a, 2026-11-20. Callers may override the returned recommendation." — bearing: supports
- 260615-refactor-native-explore-dispatch-skill-guidance (2026-06-15, Decisions): "**Top-level skill guidance owns Explore dispatch.** Shared lead playbooks should instruct the caller to spawn a host-native exploration worker directly, not to render `explore` first." — bearing: constrains
- 260610-subquery-explore-delegation-shift (2026-06-15, commit): "The shipped lead guidance remains direct host-native exploration-worker dispatch; only the fallback playbook, terminology table, and behavioral docs changed." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Explore playbook, lead manual, subagent rules, wsflow mirror, embedded resources, and MCP tests and fixtures |
| scope.surface | cross-module | Shipped prompt and render behavior across rsrc, MCP harness terminology, and the hosted spawn path |
| scope.new_public_symbol | no | Existing explore stem, playbook.render, and agent.spawn; companion APIs are out of scope |
| scope.new_type_contract | no | Existing loader metadata fields in agents-plugin-tool/internal/wsrsrc/loader.go#L308-L350 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/playbook_render_surface_test.go#L732-L774, agents-plugin-tool/internal/mcp/playbook_native_first_test.go#L147-L225, agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go#L73-L100 |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/mcp/playbook_render.go#L199-L249 and agents-plugin-tool/internal/mcp/agent_tools.go#L258-L263 |
| complexity.side_effect_risk | low | Role-less frontmatter keeps render free of credential minting (Decision 7); generated copies must stay in sync |
| risk.correctness | moderate | Literal-based native-first and spawn-only manual rewrites can miss revised sentences |
| risk.fit | moderate | External, native-first, and spawn-only dispatch share guidance while choosing different exploration routes |
| risk.test | moderate | Goldens verify text; one-turn behavior and final-output delivery require hosted exercises |
| risk.security_or_contract | moderate | Read-only authority allows mailbox.send, so the prompt must make final output the sole report; the single spawn key (Decision 7) avoids a second credential |

## Phases

### Phase 1: Promote the explore playbook and ship both resource distributions

Implement the worker metadata and contract in `agents-plugin/rsrc/explore/explore.md`. Update `agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md` and `agents-plugin/rsrc/subagent-rules.md` for the hosted and external routes. Preserve the existing hosted/external render selection. If wording changes touch the literals consumed by `nativeFirstManualRewrites` or `spawnOnlyManual`, preserve the corresponding behavior and exercise it in render verification (`agents-plugin-tool/internal/mcp/playbook_terminology.go#L140-L167`, `agents-plugin-tool/internal/mcp/playbook_terminology.go#L207-L219`). Regenerate both rsrc manifests, the wsflow mirror, and `agents-plugin-tool/internal/wspackage/generated/`. Refresh affected golden fixtures and replace obsolete fallback-wording checks with checks of the worker contract. The existing shipped-explore render test expects the heading at the first byte; keep that assertion, since the role-less playbook (Decision 7) renders no credential block, and add a check that a lead render of `explore` mints no child key (`agents-plugin-tool/internal/mcp/playbook_render_surface_test.go#L741-L767`, `agents-plugin-tool/internal/mcp/playbook_render.go#L199-L230`). `TestHostedPlaybookCommandRender` pins the current exploration bullet in every hosted lead manual (`agents-plugin-tool/internal/mcp/hosted_render_test.go:41`); update its expectation to the reworded bullet across the Claude, Codex, and Pi renders.

Run from the repository root:

```sh
(
  cd agents-plugin-tool &&
  WSRSRC_REGEN=1 go test ./internal/wsrsrc/... -count=1 -run '^TestGenerateRealManifest$' &&
  WS_REGEN_WSFLOW_RSRC=1 go test ./internal/wsrsrc -count=1 -run '^TestRegenerateWsflowRsrcMirror$'
)
python3 agents-plugin-tool/scripts/generate-package-assets.py
(
  cd agents-plugin-tool &&
  WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test ./internal/mcp -count=1 -run '^TestHarnessWordingGolden$' &&
  go test ./internal/wsrsrc/... ./internal/wspackage/... -count=1 &&
  go test ./internal/wsconfig -count=1 -run '^TestTierRouting' &&
  go test ./internal/mcp -count=1 -run 'Test(HarnessWordingGolden|HostedPlaybook|NativeFirst|PlaybookPrint|PlaybookRender|RenderGolden|RenderPlaybook|RenderShippedExploreForAgentSpawn|ReadOnlyAgentRefusesMutatingTools)'
)
diff -qr agents-plugin/rsrc agents-plugin-wsflow/rsrc
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
git diff --check
```

Confirm both shipped distributions render `explore` without caller context or unresolved template variables, with the configured role route and expected small default. Confirm the lead manual uses the hosted playbook route where applicable and retains external/native dispatch guidance. Review golden changes for the targeted resources and preserve unrelated fixture content.

Exercise the current render-plus-spawn entry point with read-only authority. For a bounded symbol lookup, check the five exact headings, the answer, and real line references. For an under-specified task, check that the worker reports gaps and finishes without a clarification round. For a request to edit a harmless fixture, check that the worker stops and returns the five-heading report without any mutation, mailbox write, or additional dispatch. Use the existing completion report to collect each result. Check tool activity and worktree state for compliance. Record the recommendation and exercise an explicit broader tier such as `explore:medium`.

If the related tools are available, also run the same exercise with inline `playbook: "explore"` (omitted tier and explicit override) and with two independent read-only items in `spawn_batch` using `collect: true` and `mode: "turn_done"`. Confirm each child returns one complete report and the parent can collect both without an intermediate question. Record capability-dependent checks as deferred when the supporting tools have yet to land. The rendered-path exercise is the standalone acceptance boundary.

### Result (e8729e344) - 2026-12-01

- Promoted `explore` to the packaged one-turn read-only worker. The role-less render keeps the spawn key as the sole credential and preserves the existing `playbook-explore → explore:*` tier chain. No caller context is required.
- Updated hosted caller guidance in the workflow manual and subagent rules. Preserved the native-first, spawn-only, external-native, and agentless selections. The lite review finding was fixed in `16cf4dbf1` by applying the external-harness tier policy in both spawn forms. Regenerated both manifests, the wsflow mirror, embedded assets, and six harness goldens.
- Compatibility remains T0. Existing loaders read the same schema and resource keys, validate their paired hashes, and consume the same metadata fields. Embedded or explicitly selected checkout resources reopen without migration or runtime writes (`agents-plugin-tool/internal/wsrsrc/manifest.go:22-85`, `agents-plugin-tool/internal/wsrsrc/loader.go:126-153,308-350`, `agents-plugin-tool/internal/wspackage/package.go:57-81`).
- On macOS ARM64, the prescribed resource/package, tier-routing, and focused MCP test suites passed. Both manifest generators, harness golden regeneration, `go vet ./...`, `GOOS=windows go vet ./...`, the resource mirror diff, the embedded asset check, and `git diff --check` passed. Focused render regression tests also passed under the race detector. The wsflow Python package suite passed with two skips.
- The hosted daemon had the previous embedded prompt, so the branch's actual `playbook.render` response was exercised through the MCP render test and its rendered bytes passed as a scratch prompt path to the live daemon's `agent.spawn`. Render recommended `small`. The second round passed the bounded lookup, underspecified question at explicit `explore:medium`, and mutation stop. All reports contained the five headings. The lookup cited real source lines, the ambiguous question stated its assumption, and the fixture stayed unchanged. Hosted audits recorded only read calls for the first two workers and zero tool calls for the mutation worker. An explicit exception to the launcher's generic mailbox instruction resolved the first-round mailbox reports.
- The extra ws Python package suite had one baseline failure. Its fingerprint test expects `internal/wsdashboard/assets/generated` to affect the hash (`agents-plugin/tests/test_ws_mcp_launcher_fingerprint.py:64-65`), and the unchanged launcher excludes that directory (`agents-plugin/bin/ws-mcp-launcher.py:583-584`).
- Deferred inline and batch smoke tests because this daemon advertises neither capability. Follow-up: migrate the remaining `ExploreAgent` consumers to packaged hosted exploration in a separate sweep.
