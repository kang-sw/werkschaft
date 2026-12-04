---
title: "ws:view 프롬프트 기본값 전환 · 화이트보드 전용 ws-view.md 자동 주입 및 채팅 인라인 뼈대"
related:
  261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup: splits out prompt-cleanup & WhiteboardOnly ws-view.md injection so prompt adoption lands immediately ahead of 3-tier diagram card UI
completed: 2026-12-03
---

# Default `<ws:view>` Prompt Guidance, `WhiteboardOnly` Convention Injection, and Inline Chat Cheat-Sheet

## Background

Audit on `develop` (`f8ab405e` / `a2b9387`) shows that lead agents continue falling back to plain Markdown instead of `<ws:view>` for structured explanations and diagrams because of four compounding prompt and instruction gaps:

1. `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup` (`(09)=a`) is still in `ready/` unimplemented, so its `WhiteboardOnly` `ws-view.md` injection and `whiteboard.md` prompt cleanup have not landed.
2. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26) uses weak conditional opt-in phrasing, and `workflow.prefer_diagram` defaults to `off` (`agents-plugin-tool/internal/mcp/server_config.go:23`).
3. Both `whiteboard.md:23` and `agents-plugin-tool/internal/wsagent/runner_instructions.go:118` impose a `convention.read(name: "ws-view")` tool-call gate (non-direct via `ws/call` on `agy`) without providing an inline syntax cheat-sheet in `instructions.md`.
4. `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118) never mentions `<ws:view>`.

## Decisions

- **Compatibility tier: T0 transparent.** Shipped prompt text and hosted `instructions.md` assembly only; no MCP tool, wire protocol, persisted store, or config schema change.
- **D1 — Track B split (`(82)=b`, building on `(09)=a`):** Ship prompt adoption fixes immediately as a small standalone Track B change without modifying `261203-feat-ws-view-3tier-diagram-cards-and-prompt-cleanup`'s reviewed body. When the 3-tier card ticket later executes, its `WhiteboardOnly` injection and `whiteboard.md` rewrite are already satisfied, leaving only `depth-lock` doc cleanup in `ws-view.md` alongside the 3-tier card UI.
- **D2 — Default-on `<ws:view>` guidance for structured explanations (`lead-workflow-manual.md` + `whiteboard.md`):**
  - In `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118): explicitly connect structured explanations, architecture walkthroughs, comparisons, diagnoses, and trade-offs (in dashboard chat or whiteboard panels; skip short 1–2 line confirmations) to authoring `<ws:view>` (`<v:article>`, `<v:beat>`, `<v:compare>`, `<v:deep>`, and `<v:mermaid>` for diagrams) as the default presentation rather than plain Markdown walls/bullets.
  - In `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26): make `<ws:view>` the default for structured explanation, comparison, architecture, and diagram panels (keeping brief status notes plain), and avoid requiring an extra `convention.read` call when the convention is already injected in instructions.
- **D3 — Zero-tool-call syntax access (`agents-plugin-tool/internal/wsagent/runner_instructions.go`, lines 116–118):**
  - When `rec.WhiteboardOnly && rec.CompanionRole == ""`: append the full embedded `ws-view.md` convention once into `instructions.md` (per `(09)=a`), eliminating the `convention.read` tool-call tax completely for whiteboard-only leads.
  - For non-`WhiteboardOnly` hosted leads (`rec.CompanionRole != companionRoleWork`): replace the bare `convention.read` gate line with a compact 3–4 line inline `<ws:view>` cheat-sheet (column-0 `<ws:view>` start, `<wb:raw>` wrapping inside panels, core tags `<v:article>` / `<v:beat num title>` / `<v:lead>` / `<v:compare>` / `<v:deep>` / `<v:mermaid>`, Markdown enabled inside `<v:article>`), noting `ws/convention.read(name: "ws-view")` only for advanced tags or state expressions.

## Constraints

- **Downstream-neutral wording:** All shipped prompt text and `instructions.md` additions must remain strictly downstream-neutral (no devenv-only ticket stems, paths, or internal references).
- **Resource & package asset sync:** Regenerate `agents-plugin-tool/internal/wsrsrc/manifest.json` (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and verify `generate-package-assets.py --check`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Phases

### Phase 1: Default `<ws:view>` prompt guidance, `WhiteboardOnly` convention injection, and inline chat cheat-sheet

Update `lead-workflow-manual.md`, `whiteboard.md`, and `runner_instructions.go` so hosted leads default to `<ws:view>` for structured explanations without paying a `convention.read` round-trip, regenerate `wsrsrc/manifest.json`, and verify with targeted Go and package-asset checks.

**Deliverables:**

- `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, lines 107–118): default-on `<ws:view>` authoring guidance for structured explanations, walkthroughs, comparisons, diagnoses, and trade-offs (skipping 1–2 line confirmations).
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (lines 20–26): default `<ws:view>` guidance for structured panels without mandating `convention.read` when already injected.
- `agents-plugin-tool/internal/wsagent/runner_instructions.go` (lines 116–118): full embedded `ws-view.md` append for `rec.WhiteboardOnly && rec.CompanionRole == ""`, and compact 3–4 line inline `<ws:view>` cheat-sheet for non-`WhiteboardOnly` hosted leads (`rec.CompanionRole != companionRoleWork`).
- `agents-plugin-tool/internal/wsrsrc/manifest.json`: regenerated via `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`.
- Tests:
  - `agents-plugin-tool/internal/mcp/whiteboard_playbook_test.go`
  - `agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go`
  - `agents-plugin-tool/internal/wsagent/companion_lead_instructions_test.go` (or dedicated `runner_instructions` test) verifying both `WhiteboardOnly` full `ws-view.md` injection and non-`WhiteboardOnly` compact inline cheat-sheet output.

**Verification:**

- On `w5090`: `go test ./internal/wsagent ./internal/mcp ./internal/wsrsrc -count=1` (targeted tests covering instructions composition, whiteboard playbook, workflow manual reply split, and rsrc manifest).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (958597db3) - 2026-12-03

Implemented T0 prompt adoption in `958597db3726d75ab5940b7dc2156362674a54cc`;
completed mode-specific fixture verification in
`4226fbdcdf52ad1151b2f4f3590a9f7bce1e30c2`.

- Structured explanations default to ws:view in the lead manual and whiteboard
  guidance. Brief confirmations/status notes remain plain.
- WhiteboardOnly leads without companion roles receive the full embedded
  ws-view convention once; eligible regular hosted leads receive a four-line
  syntax guide with column-0, wb:raw, article Markdown, and core tag guidance.
- Updated exact launch fixtures, three manual goldens, and resource manifest.
  The generator writes `agents-plugin-wsflow/rsrc/manifest.json`, rather than
  the ticket's originally cited tooling path. Embedded artifacts are gitignored
  and were regenerated both locally and remotely; package drift checks passed.
- The Claude resume failure was a fixture mismatch, not a production resume bug.
  New leads default to WhiteboardOnly; plain Send inputs intentionally clear the
  sticky mode through `foldWhiteboardOnly`, and resume uses the persisted mode.
  The test now explicitly asserts initial true and persisted/resumed false, with
  exact full-convention and compact-guide expectations respectively.
- Removed the unused empty reserved plan. The related diagram-card ticket was
  not edited. No push, merge, worktree release, or daemon/Electron reload.

Verification ran on w5090 through `sys_lock remote w5090 parallel-run` with
`--sync` inside the slot; no local Go tests ran. Resource regeneration passed:

```text
WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest
ok   github.com/kang-sw/devenv/internal/wsrsrc 0.008s
```

Final targeted Go commands (from `agents-plugin-tool`, after regenerating
embedded assets remotely):

```bash
go test -race -count=1 ./internal/wsagent ./internal/mcp ./internal/wsrsrc ./internal/wspackage ./internal/wsdoc -run "Test(LeadViewSyntaxInstructions|CompanionWorkBrainLeadInstructionsAndCompaction|ComposeLeadInstructionsPutsBrainPersonaBeforeManual|ReplySplitGuidanceExcludedFromEmptyBrainAndSubagent|AgyLeadPromptCarriesTheWorkflowManual|HostedLeadPlaybookCommands|ClaudeLeadPromptCarriesTheWorkflowManual|LeadPromptWithoutAManualKeepsTheKeySentence|WhiteboardPlaybookStreamGuidanceProductModes|WorkflowManualOmitsReplySplitGuidance|WorkflowManualDefaultViewGuidance|WorkflowManualViewGoldens|WhiteboardWorkflowTextFollowsKnob|ReadConventionWsView|ManifestAssetsStandalone|ManifestFileHashStability|ValidateManifestHashDrift|WhiteboardSelectionGuidance)$"
go vet ./internal/wsagent ./internal/mcp ./internal/wsrsrc ./internal/wspackage ./internal/wsdoc
```

Exact passing package output (exec `exec_sharpie-zips-sweat`):

```text
ok  	github.com/kang-sw/devenv/internal/wsagent	1.519s
ok  	github.com/kang-sw/devenv/internal/mcp	1.445s
ok  	github.com/kang-sw/devenv/internal/wsrsrc	1.030s
ok  	github.com/kang-sw/devenv/internal/wspackage	2.025s
ok  	github.com/kang-sw/devenv/internal/wsdoc	1.024s
```

`go vet` passed silently (the subsequent Python command was reached through
`&&`). The enclosing job subsequently failed only on the unrelated Python
skill-inventory assertion listed below, so that job is not claimed green.

Final Python/package commands from the repository root on w5090
(exec `exec_opt-panorama-tiling`, exit 0):

```bash
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
PYTHONPATH=agents-plugin-wsflow/tests python3 -m unittest test_wsflow_skill_bundle.WsflowSkillBundleTest.test_skill_inventory_has_canonical_playbooks_or_declared_exceptions test_wsflow_skill_bundle.WsflowSkillBundleTest.test_skill_files_do_not_reference_full_ws_agent_surface test_skill_dispatch_contracts.SkillDispatchContractsTest.test_hosted_playbook_dispatch_is_discovery_guarded test_skill_dispatch_contracts.SkillDispatchContractsTest.test_every_explore_hosted_block_is_discovery_guarded test_skill_dispatch_contracts.SkillDispatchContractsTest.test_retired_skill_names_are_gone_from_shipped_surfaces test_skill_dispatch_contracts.SkillDispatchContractsTest.test_placed_lead_bodies_carry_no_unresolved_review_marker
python3 -m unittest discover -s agents-plugin-tool/scripts -p test_generate_package_assets.py
```

```text
......
----------------------------------------------------------------------
Ran 6 tests in 0.075s

OK
............
----------------------------------------------------------------------
Ran 12 tests in 0.514s

OK
```

LF verification and `git diff --check` passed.

Broader-suite limitations, retained outside this ticket's scope:
the initial requested race sweep was executed and failed, rather than skipped.
It exposed missing `lead-discuss/lead-discuss.md` in TestValidateRealTree;
whiteboard history-image/lazy-target failures and a Korean title mismatch;
unrelated read-lead-run harness goldens, wsflow namespace and tier-group
expectations; translation keys `gear.theme.auto`, `gear.theme.auto.sub`,
`chip.bulk.ack`, `chip.bulk.policy`, and `chip.open`; and the cmd/ws-mcp
worker initialize 401 in TestHostedLeadsFirstToolListWaitsForTheUserCommandsAlone.
Its package/settings failures caused by stale remote gitignored embedded inputs
were addressed by regenerating those inputs; the package asset contract then
passed. The Python skill-bundle inventory assertion separately rejects the
unchanged `lead-discuss` skill (13 tests, one failure). Full suites are not
claimed passing. Per the lead's continuation instruction, closure is based on
the scoped passing race tests, vet, resource and package contracts above.


## Resolution (2026-12-03)

Implemented in 958597db3726d75ab5940b7dc2156362674a54cc and verified with fixture correction 4226fbdcdf52ad1151b2f4f3590a9f7bce1e30c2. w5090 targeted race tests PASS: wsagent 1.519s, mcp 1.445s, wsrsrc 1.030s, wspackage 2.025s, wsdoc 1.024s; go vet passed on those five packages. Selected workflow/resource Python contracts: 6 tests OK; package generation: 12 tests OK; resource regeneration, embedded asset drift, LF, and git diff checks passed. Exact commands and output are recorded in Phase 1 Result. Claude resume was a mode-specific fixture mismatch, not a production resume bug. Broader-suite failures remain outside scope: missing lead-discuss resource, whiteboard image/lazy/Korean-title tests, unrelated playbook/tier goldens, translation-key inventory, worker initialize 401, and unchanged lead-discuss Python skill inventory. The lead explicitly authorized closure on passing Track B targeted tests and vet with these limitations disclosed. No push, merge, release, or reload.
