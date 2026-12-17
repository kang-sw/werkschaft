---
title: "워크플로우 매뉴얼 설명 톤 기본값으로 평이한 개념·영향·트레이드오프 풀기 문장 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e385ab2e24f8fa34
sage-review-completeness-reviewed: e385ab2e24f8fa34
completed: 2026-12-15
---

# Add Plain-Language Explanation Default to Lead Workflow Manual

## Background

During discussion of lead explanation style, the owner settled on making plain-language unpacking of concepts, effects, and policy trade-offs the workflow-level default rather than a personal preference alone (`(4093)=a`). To respect the `lead-workflow-manual` prompt budget, the wording was trimmed 78% from an earlier 643B two-file draft down to one exact sentence (`~+140B`, 21 words) appended in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` under `### Explanations and writing`, with zero changes to `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (`(4095)=ok`).

## Decisions

1. **Workflow-default scope in `lead-workflow-manual.md` (`(4093)=a`).**
   - Make plain-language unpacking part of the shipped `lead-workflow-manual` (`### Explanations and writing`) instead of a per-user `UserPreferenceSection` or `preference.<slot>` override.
   - *Rejected:* Personal preference entry only — would not establish a uniform default across sessions and downstream projects.
2. **Exact single-sentence wording and untouched `whiteboard.md` (`(4095)=ok`).**
   - Add the exact approved sentence once as a shared paragraph immediately after `<!-- ws:wsflow-only:end -->` in `### Explanations and writing` of `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (outside both `ws:full-only` and `ws:wsflow-only` markers so both hosted and standalone leads receive the single sentence with zero duplication):
     `Unpack concepts, effects, and policy trade-offs in plain language rather than assuming recalled paths or symbols; cite code only as grounding.`
   - Keep `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` and the existing `<!-- ws:full-only:start -->` / `<!-- ws:wsflow-only:start -->` sentences unchanged to honor the single-sentence prompt-budget decision.
   - *Rejected:* Earlier 643B two-file draft touching both `lead-workflow-manual.md` and `whiteboard.md`; also rejected placing the sentence inside `ws:full-only` alone, which would silently omit standalone `wsflow` leads despite `(4093)=a` covering all leads.
3. **Compatibility tier: T0 transparent.**
   - Purely prompt-prose addition inside `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`; no MCP tool, argument, `/mcp` hello, config/rsrc manifest schema (`"schema_version": 1` in `agents-plugin-wsflow/rsrc/manifest.json`), tracker event, or on-disk store format changes.
   - Old and new binaries read `"schema_version": 1` manifests and hash-verified playbook files identically (`agents-plugin-tool/internal/wsrsrc/validate.go:28-48`, `agents-plugin-tool/internal/wsrsrc/manifest.go:14-48`), and `workflow_manual` / `playbook.read` / `playbook.render` serve plain Markdown text (`agents-plugin-tool/internal/mcp/playbook_render.go:33-74`, `agents-plugin-tool/internal/mcp/workflow_manual_render.go:133`). Updating the SHA-256 entry in `agents-plugin-wsflow/rsrc/manifest.json` and regenerating embedded assets under `agents-plugin-tool/internal/wspackage/generated/` keeps the binary self-consistent with zero cross-version breakage.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Required manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **Downstream neutrality:** Shipped text under `agents-plugin-wsflow/rsrc/` must remain project-neutral and pass `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py`.
- **Untouched surfaces:** Do not modify `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, the existing sentences inside `<!-- ws:full-only:start -->` / `<!-- ws:wsflow-only:start -->`, or unrelated `testdata/harness-wording/*.golden` files (`read-lead-run`, `read-lead-discuss`, `render-explore`, `render-ticket-reviewer-design`).
- **Existing test anchors:** Preserve existing substrings checked by `TestWorkflowManualDefaultViewGuidance` (`agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go:25-33`: `"<ws:view>"`, `"by default"`, `"# Interactive views"`, `"short confirmations plain"`) and `TestPlaybookPrintGoldenLeadWorkflowManual` (`agents-plugin-tool/internal/mcp/playbook_golden_test.go:294-315`).
- **Asset generation order:** Plain `python3 agents-plugin-tool/scripts/generate-package-assets.py` refuses stale `agents-plugin-wsflow/rsrc/manifest.json`; pass `--regen-manifest` first, then confirm with `--check`.

## Prior Art

- `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`)
- `agents-plugin-wsflow/rsrc/manifest.json` (`"lead-workflow-manual/lead-workflow-manual.md"`)
- `agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go` (`TestWorkflowManualDefaultViewGuidance`, `TestWorkflowManualViewGoldens`)
- `agents-plugin-tool/internal/mcp/playbook_harness_golden_test.go` (`TestHarnessWordingGolden`, `WS_REGEN_HARNESS_WORDING_GOLDEN=1`)
- `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden`

## Prior Decisions

- 23cc94898 (2026-12-14, commit): "Regenerated manifest.json via python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest so all 6 modified rsrc files from 78f9f0bd65 pass wsrsrc Validate and --check parity." — bearing: supports
- ae3caab2d (2026-12-09, commit): "Size & verification: 7 resource files now 388 L / 36,490 B (-46.73% vs Stage 1's 1,290 L / 68,500 B; +2,323 B vs 38a3e3c40's 34,167 B)." — bearing: constrains
- 38a3e3c40 (2026-12-09, commit): "Editorial standard (owner directive (2646)=a): replaced all telegraphic slash-soup across the 7 resource files ... with crisp grammatical English targeting ~30-34 KB (landed at 34,167 B / 33.37 KiB)" — bearing: constrains
- ce59e1526 (2026-12-09, commit): "T0: markdown resources and internal rendering/test anchors only; no MCP schemas, wire protocol, shared-store shape, tracker event, config fields, or manifest schema changes." — bearing: supports
- 261203-feat-ws-view-prompt-default-and-whiteboard-injection (2026-12-03, Decisions): "In lead-workflow-manual.md (### Explanations and writing): explicitly connect structured explanations, architecture walkthroughs, comparisons, diagnoses, and trade-offs ... to authoring <ws:view>" — bearing: supports
- 958597db3 (2026-12-03, commit): "T0 prompt-only implementation follows Track B; full embedded convention is injected once for WhiteboardOnly leads without companion roles..." — bearing: supports
- 261117-refactor-playbook-compression (2026-11-18, commit): "261117-refactor-playbook-compression: lead-workflow-manual 1754 -> 1383 words (1631 at ticket start)" — bearing: constrains
- 261007-feat-pi-display-summary (2026-10-07, Decisions): "ws:lead-tune routes a response-language preference to workflow.lang. Its judge: tune-target line currently sends 'language' to the UserPreferenceSection prompt override" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md, agents-plugin-wsflow/rsrc/manifest.json, agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden, optional workflow_manual_reply_split_test.go |
| scope.surface | internal | none (prompt markdown resource, manifest hash, and internal golden/test files only) |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go#L25-L51, playbook_harness_golden_test.go#L74-L97, agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py |
| complexity.reuse_points | confirmed | agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest and WS_REGEN_HARNESS_WORDING_GOLDEN=1 TestHarnessWordingGolden |
| complexity.side_effect_risk | low | appends one sentence outside ws:full-only and ws:wsflow-only markers, affecting only workflow-manual renders while preserving TestWorkflowManualDefaultViewGuidance and unrelated goldens |
| risk.correctness | low | single approved sentence verified by wsrsrc.Validate, TestShippedManifestUpToDate, and TestHarnessWordingGolden |
| risk.fit | low | fits existing ### Explanations and writing section and selectPlaybookBlocks layout (playbook_render.go#L33-L74) with whiteboard.md untouched |
| risk.test | low | existing Go golden/render tests and Python bundle/neutrality tests cover all modified outputs |
| risk.security_or_contract | low | T0 prompt-only addition checked by test_shipped_surfaces_downstream_neutral.py with schema_version 1 and MCP/store contracts unchanged |

## Phases

### Phase 1: Append Plain-Language Default Sentence and Refresh Manifest, Embedded Assets, and Goldens

#### Goals
1. Add the exact sentence `Unpack concepts, effects, and policy trade-offs in plain language rather than assuming recalled paths or symbols; cite code only as grounding.` as a shared paragraph right after `<!-- ws:wsflow-only:end -->` in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`, outside both `ws:full-only` and `ws:wsflow-only` markers so both modes share one copy), leaving `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` untouched.
2. Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and the gitignored embedded package tree (`agents-plugin-tool/internal/wspackage/generated/`) using `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`.
3. Regenerate the three affected hosted workflow-manual golden snapshots under `agents-plugin-tool/internal/mcp/testdata/harness-wording/`:
   - `claude-workflow-manual.golden`
   - `codex-workflow-manual.golden`
   - `pi-workflow-manual.golden`
   using `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestHarnessWordingGolden$'`, verifying via `git diff` that no other `testdata/harness-wording/*.golden` files change.
4. Optionally add a targeted substring assertion for the new plain-language sentence in `TestWorkflowManualDefaultViewGuidance` (`agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go`) without introducing any raw timers or violating `ai-docs/manuals/testing.md`.

#### Verification
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exits 0.
- `python3 -m unittest discover agents-plugin-wsflow/tests` passes (including `test_shipped_surfaces_downstream_neutral.py`, `test_skill_dispatch_contracts.py`, and `test_wsflow_skill_bundle.py`).
- From `agents-plugin-tool/`:
  - `go test -count=1 ./internal/wsrsrc/... ./internal/wspackage/...` passes (`TestShippedManifestUpToDate`, `TestValidateRealTree`, embedded package checks).
  - `go test -count=1 ./internal/mcp -run '^(TestWorkflowManualDefaultViewGuidance|TestWorkflowManualViewGoldens|TestHarnessWordingGolden|TestPlaybookPrintGoldenLeadWorkflowManual|TestPlaybookPrintGoldenLeadWorkflowManualRendersExploreAgent|TestPlaybookPrintAgentlessManualKeepsNativeExploration|TestHostedPlaybookCommandRender)$'` passes.
  - `WS_TEST_EMBEDDED_PACKAGES=1 go test -count=1 ./internal/mcp -run '^TestEmbeddedResourcesAcceptOlderSkillShims$'` passes.
- `git diff -- agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` is empty.

### Result (5f9516b11) - 2026-12-15

Implemented in `5f9516b11`:
- Added the exact shared single-sentence plain-language default (`Unpack concepts, effects, and policy trade-offs in plain language rather than assuming recalled paths or symbols; cite code only as grounding.`, `+142B` with paragraph breaks) immediately after `<!-- ws:wsflow-only:end -->` in `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` (`### Explanations and writing`), leaving `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` and existing `ws:full-only` / `ws:wsflow-only` sentences untouched.
- Regenerated `agents-plugin-wsflow/rsrc/manifest.json` and the gitignored embedded package tree under `agents-plugin-tool/internal/wspackage/generated/` via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`.
- Regenerated `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden` via `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestHarnessWordingGolden$'` (all other `testdata/harness-wording/*.golden` files unchanged).
- Added a targeted substring assertion for the new sentence in `TestWorkflowManualDefaultViewGuidance` (`agents-plugin-tool/internal/mcp/workflow_manual_reply_split_test.go`).
- Verification: `generate-package-assets.py --check` exited 0; `python3 -m unittest discover agents-plugin-wsflow/tests` passed (251 tests, 5 skipped); `go test -count=1 ./internal/wsrsrc/... ./internal/wspackage/... ./internal/wstestutil/...`, the targeted `./internal/mcp` tests (`TestWorkflowManualDefaultViewGuidance`, `TestWorkflowManualViewGoldens`, `TestHarnessWordingGolden`, `TestPlaybookPrintGoldenLeadWorkflowManual`, `TestPlaybookPrintGoldenLeadWorkflowManualRendersExploreAgent`, `TestPlaybookPrintAgentlessManualKeepsNativeExploration`, `TestHostedPlaybookCommandRender`), and `WS_TEST_EMBEDDED_PACKAGES=1 go test -count=1 ./internal/mcp -run '^TestEmbeddedResourcesAcceptOlderSkillShims$'` all passed.
- Review: `code-review-lite` (`id:poachgurglingspleencroon`) returned `clean` with no remaining findings.
