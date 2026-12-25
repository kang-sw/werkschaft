---
title: "화이트보드 사이드카 토픽 분리 지침 복원 및 실행기 사후 경고 강화"
related:
  261225-bug-whiteboard-execute-zero-commit-failure-detection: overlapping edits to whiteboard-execute.md, vanilla-whiteboard-execute.md, whiteboard-executor.md, and rsrc/manifest.json (merge and regenerate manifest serially)
  261225-bug-whiteboard-held-question-leak-and-patch-preservation: overlapping edits to whiteboard-executor.md and rsrc/manifest.json
  261225-bug-whiteboard-executor-playbook-read-split-under-host-cap: overlapping edits to whiteboard-executor.md and rsrc/manifest.json; enforces 9,600 B executor playbook.read("whiteboard") cap
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 44b90421efedea7f
sage-review-completeness-reviewed: 44b90421efedea7f
completed: 2026-12-25
---

# Restore whiteboard topic-splitting rules in sidecar manuals and strengthen executor routing warnings

## Background

The full whiteboard playbook (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:12`) already instructs leads to keep one subject and ongoing workstream per topic, reuse an open topic only when both match, and route any distinct question, proposal, report, or hotfix to a matching topic or new stem rather than reusing the active topic by default ("when unsure, open a new stem").

However, hosted sidecar leads do not render `whiteboard.md`; `agents-plugin-tool/internal/mcp/whiteboard_text.go:73-75` instead loads the compressed lead-manual fragment `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (14 lines) or `vanilla-whiteboard-execute.md` (7 lines). Both compressed fragments dropped the no-default-reuse / default-new-stem rule and reduced routing to "route by topic stem (new topic if needed)" / "Keep one subject per topic". In addition:

1. Neither the sidecar fragments (`whiteboard-execute.md:11`) nor the full playbook (`whiteboard.md:121`) guard `[<topic>]^<note>` comment replies against opening a distinct bug, feature, or root-cause analysis inside an active status/tracking topic.
2. In `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md:45,72`, the executor is forbidden from moving requests across topics and treats routing/split mismatch reporting under `## Editorial Notes` as merely optional ("optional layout, diagram, `<ws:view>` choices, routing/split suggestions, why unwritten"), so topic pile-ups go unflagged.

In dogfooding, this caused unrelated bug RCAs and feature follow-ups to accumulate as panels on an ongoing status topic instead of opening dedicated topics with a brief cross-link.

## Decisions

- **(7525)=a** *(Owner-confirmed policy, quote `"7522,7523,7525=a"`, 2026-12-25 09:03 KST, whiteboard topic `wb-topic-splitting-rules`)*: Restore the no-default-reuse / default-new-stem topic-splitting rule into the sidecar lead workflow manual fragments, add an explicit branching rule so any newly raised bug, feature, or root-cause analysis on an ongoing status/tracking topic or `[<topic>]^<note>` comment opens a dedicated new topic with only a one-sentence cross-link left in the origin topic, and strengthen `whiteboard-executor.md`'s post-hoc `## Editorial Notes` routing/split warning without adding a pre-write commit block.
- **(7790)** *(auto-confirmed compatibility, per `pref.ticket-settlement-autonomy`)*: **Compatibility tier T0 (transparent); no `release-compatibility.md` Scenario Sheet row required.** Changes are strictly shipped `.md` prompt text under `agents-plugin-wsflow/rsrc/` plus regenerated SHA-256 values in `agents-plugin-wsflow/rsrc/manifest.json` (`ai-docs/manuals/release-compatibility.md:2,23-28,60-66`). No MCP tool/argument, `/mcp` hello field, shared store schema, tracker event type, or manifest schema field changes. Playbooks and manifests are daemon-owned and served for every caller namespace; live board executors cleanly detect the updated prompt digest (`agents-plugin-tool/internal/mcp/whiteboard_prompt_digest.go:18`, `boardSidecarPromptResourcePaths`) and respawn.
- **(7791)** *(auto-confirmed technical)*: **Restore operational topic-splitting and comment-branching rules in both sidecar lead fragments (`whiteboard-execute.md` and `vanilla-whiteboard-execute.md`).**
  - In `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`:
    - Restore the core `whiteboard.md:12` rule concisely inside the existing routing/subject bullets (`:5` and/or `:7`, per `(7795)`): keep one subject and ongoing workstream per topic; reuse an open topic only when both match; route any distinct bug, feature, proposal, root-cause analysis, or hotfix to a matching topic or a new stem, never onto an active or ongoing status/tracking topic by default; when unsure, open a new stem.
    - Guard `[<topic>]^<note>` replies inside the existing `:11` bullet (per `(7795)`): answer in that topic when the note stays on its subject; when a note or comment introduces a distinct bug, feature, or root-cause analysis, open a new topic for it and leave at most a one-sentence topic cross-link in the origin topic.
  - In `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`:
    - Add the same compact no-default-reuse, status-topic anti-catch-all, and comment-branching rule (kept concise so rendered vanilla static prose remains strictly `<= 16000` bytes and strictly smaller than the wsflow prose in `TestVanillaWorkflowModeManualAndContext`, `agents-plugin-tool/internal/mcp/workflow_mode_manual_test.go:230,518-520`).
  - Both sidecar lead fragments MUST strictly satisfy `checkSidecarText` (`agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go:18-48`): zero forbidden substrings (`wb:`, `whiteboard.update`, `whiteboard.query`, `whiteboard_update`, `whiteboard_query`, `<ws:view`, `xml recipe`, `# View recipes`, `Whiteboard XML Quick-Card`), and keep the existing 342-byte 6-form citation line byte-identical with **no second line containing `ws:wref`** (describe cross-links in plain prose such as "a one-sentence topic link", never repeating `<ws:wref .../>` on another line).
- **(7792)** *(auto-confirmed technical)*: **Ordinary-lead parity inside existing `<!-- lead-only -->` blocks in `whiteboard.md` with zero executor-visible byte growth.**
  - In `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, place the ongoing status/tracking topic anti-catch-all clarification and the `[<topic>]^<note>` new-subject branching rider strictly inside existing `<!-- lead-only -->` blocks (`:12` within the `:11-20` block, and/or inside the existing `:122-124` `<!-- lead-only -->` block).
  - Leave `:121` and all non-lead-only lines untouched, and preserve the existing `<!-- lead-only -->` block boundaries so `whiteboard_lead_blocks_test.go` remains intact and the executor's `playbook.read("whiteboard")` grows by **0 bytes** (preserving full headroom under `#376`'s 9,600 B cap).
- **(7793)** *(auto-confirmed technical)*: **Strengthen `whiteboard-executor.md` post-hoc `## Editorial Notes` routing/split warning without pre-write blocking.**
  - In `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (`:45` and `:72`), keep all pinned phrases verbatim (`"never move a request across topics"`, `"suspected routing/split mismatches under ## Editorial Notes"`, `"## Editorial Notes"`, `"max 4096 bytes"`).
  - Clarify that while the executor still commits inside the dispatched topic as instructed (never moving requests across topics and never blocking or refusing pre-write), reporting a suspected routing/split mismatch under `## Editorial Notes` is **mandatory** whenever a dispatch piles a distinct bug, feature, proposal, or root-cause analysis onto an ongoing status/tracking or unrelated topic — naming the mismatched subject and suggesting a dedicated topic stem for future turns (general layout/diagram notes remain optional).
  - Leave sibling-owned lines (`:25`, `:53`, `:60`, `:74`) untouched and do not mention `whiteboard.explore` (conflicts with router prompt reuse at `agents-plugin-tool/internal/mcp/whiteboard_router.go:150-153`).
- **(7794)** *(auto-confirmed technical)*: **Manifest digest regeneration, downstream-generic audit, and prompt contract tests.**
  - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`:52`, `:54`, `:91`, `:93`) via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`).
  - Add/extend unit tests in `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go` (and `workflow_mode_manual_test.go` / `whiteboard_lead_blocks_test.go` as applicable) covering restored sidecar + vanilla topic-splitting & comment-branching clauses, vanilla `<= 16000 B` cap, 0-byte executor-visible delta on `whiteboard.md`, strengthened mandatory `## Editorial Notes` mismatch warning without pre-write refusal wording, and banned-substring cleanliness.
- **(7795)** *(auto-confirmed technical, grounding gap)*: **Fold the restored `whiteboard-execute.md` rules into existing bullets; keep exactly 12 bullets.** Fold over adding new bullets and re-pinning the count. Reason: `TestWhiteboardSidecarLeadPrompts` (`agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go:174`) requires `strings.Count(guide, "\n- ") == 12` in the rendered sidecar guide. Prior tickets (`9fb20434db`, `261220-feat-wb-granular-substep-panel-rule`) preserved this contract by adding clauses inside existing bullets. Folding also keeps sibling `#375`'s edits at `:6` and `:13` a mechanical rebase. `vanilla-whiteboard-execute.md` has no bullet-count pin (`workflow_mode_manual_test.go:691-760`), but it should still prefer clauses inside its existing paragraph and bullets because of the `16000 B` cap.

### Rejected Alternatives

- **Option `(7525)=b` (pre-write commit-blocking executor guard):** Rejected by Owner `(7525)=a`; introduces false-positive round-trip latency and blurs lead-owned topic routing authority.
- **Option `(7525)=c` (record audit only, no prompt changes):** Rejected by Owner `(7525)=a`; leaves sidecar lead fragments missing the `whiteboard.md:12` splitting invariant.
- **Editing non-lead-only lines (e.g., `:121`) in `whiteboard.md`:** Rejected because executor-visible `playbook.read("whiteboard")` shares a tight 9,600 B budget under `261225-bug-whiteboard-executor-playbook-read-split-under-host-cap`, and routing decisions belong strictly to the lead.
- **Adding `<ws:wref .../>`, `wb:reply`, or `whiteboard.query` examples in new bullets of `whiteboard-execute.md` / `vanilla-whiteboard-execute.md`:** Rejected because `checkSidecarText` (`whiteboard_sidecar_prompt_test.go:18-48`) bans `wb:` / `whiteboard.query` and requires at most one line containing `ws:wref` (byte-exact 342 bytes).
- **Naming repository-specific stems (`home-mac-canary`), `devenv`, `ai-docs/`, or decision IDs (`(7525)`) in shipped prompt text:** Rejected under `ai-docs/manuals/shipped-surface-boundary.md:23-38,54`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/) — shipped text must be downstream-generic: no repo-specific topic stems, ticket stems/IDs, `ai-docs/`, commit hashes, or repo layout paths.
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/) — compress before adding, Layer 3 prose only, non-redundant falsifiable rules, fresh-reader audit before landing (`:136`).
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/) — edit `agents-plugin-wsflow/rsrc/` directly and regenerate `rsrc/manifest.json` digests.
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/) — MCP prompt and runtime conventions.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — T0 prompt/digest-only boundary verified (`:2,23-28,60-66`).
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — prompt budget discipline.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified test wait criteria.
- **Exact contract test pins that MUST remain intact:**
  - `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go:18-48` (`checkSidecarText`): banned substrings and single 342-byte 6-form `ws:wref` citation line invariant.
  - `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go:174` (`TestWhiteboardSidecarLeadPrompts`): the rendered sidecar `## Whiteboard` guide must contain exactly 12 `\n- ` bullets plus `/whiteboard.execute` and `/whiteboard.explore`. See `(7795)`.
  - `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go:414-498` (`TestWhiteboardSidecarExecutorPromptContract`): all ~40 pinned executor phrases and ~10 pinned lead phrases, plus banned substrings (`ai-docs/`, `261219`, `(6133)`, `(6134)`).
  - `agents-plugin-tool/internal/mcp/workflow_mode_manual_test.go:230,518-520` (`TestVanillaWorkflowModeManualAndContext`): `len(vanillaProse) <= 16000` and `< len(wsflowProse)`.
  - `agents-plugin-tool/internal/wsrsrc/workflow_manual_fixture_test.go:27` (`TestLegacyWorkflowManualAssembledBytesPinned`): expected unaffected. `whiteboard-execute` and `vanilla-whiteboard-execute` are absent from `lead-workflow-manual.md` frontmatter `includes:` (`:3`, empty search), and only `LoadPartFS` loads them (`whiteboard_text.go:73-77`). Still run it as a regression check, and if it fails, re-pin and record the delta in Result.
  - `agents-plugin-tool/internal/mcp/whiteboard_router.go:150-153`: do not introduce `whiteboard.explore` wording into `whiteboard-executor.md`.
- **Sibling overlap coordination:** `261225-bug-whiteboard-execute-zero-commit-failure-detection` (#375), `261225-bug-whiteboard-held-question-leak-and-patch-preservation`, and `261225-bug-whiteboard-executor-playbook-read-split-under-host-cap` (#376) also touch `whiteboard-executor.md` and `rsrc/manifest.json` (and #375 touches `whiteboard-execute.md:6,13` and `vanilla-whiteboard-execute.md:5`). Keep edits localized and minimal so rebase and manifest regeneration stay mechanical. Whichever of these tickets merges last must regenerate the `manifest.json` digests after the merge.

## Prior Decisions

- 6260108b8a (2026-12-12, commit): "Require matching subject and ongoing workstream for reuse, with a new stem when unsure, to prevent active-topic reuse from absorbing distinct reports or hotfixes." — bearing: supports
- 17a5544459 (2026-11-28, commit): "Rule added under Rules: one subject per topic; a different subject goes to a matching topic or a new wb:topic stem; unsure means new stem." — bearing: supports
- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-19, Decisions): "Topic-splitting and topic-routing authority remains on the lead (now informed by board_index)." — bearing: constrains
- 9fb20434db (2026-12-20, commit): "Preserved the 12-bullet structure, exact 342-byte raw <ws:wref> citation line, and zero XML/wb:/whiteboard.update/whiteboard.query/<ws:view> leak invariants in whiteboard-execute.md." — bearing: constrains
- 3dce2cca9b (2026-12-24, commit): "Lead whiteboard-execute.md clause appended as a separate sentence after the 'presentation hints; the executor owns within-topic presentation.' sentence because the sidecar test asserts that sentence" — bearing: constrains
- 261225-bug-whiteboard-execute-zero-commit-failure-detection (2026-12-25, Decisions): "Update the lead playbooks whiteboard-execute.md (:6, :13) and vanilla-whiteboard-execute.md (:5)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | whiteboard-execute.md, vanilla-whiteboard-execute.md, whiteboard.md, whiteboard-executor.md, rsrc/manifest.json, whiteboard_sidecar_prompt_test.go |
| scope.surface | public-interface | shipped downstream prompt text served by the daemon to every caller namespace via whiteboard_text.go:73-77 and boardSidecarPromptResourcePaths whiteboard_prompt_digest.go:18 |
| scope.new_public_symbol | no | prose and test-only additions, no new Go or MCP symbol |
| scope.new_type_contract | no | no schema change, T0 per decision 7790 |
| scope.test_surface | existing | whiteboard_sidecar_prompt_test.go:65,174,414; workflow_mode_manual_test.go:230,691; whiteboard_lead_blocks_test.go:97,150,196 |
| complexity.reuse_points | confirmed | checkSidecarText whiteboard_sidecar_prompt_test.go:18; wsrsrc.PackageResources at :415; lead-only selector tests whiteboard_lead_blocks_test.go:97 |
| complexity.side_effect_risk | moderate | prompt digest change respawns live board executors; manifest.json lines 52,54,91,93 also regenerated by three ready siblings |
| risk.correctness | moderate | 12-bullet pin :174, 342-byte citation line, vanilla 16000 B cap with baseline headroom unmeasured at promotion, 0-byte executor-visible delta on whiteboard.md |
| risk.fit | moderate | must stay downstream-generic per shipped-surface-boundary.md and keep lead-owned routing authority per 261219 decision 05 |
| risk.test | low | deterministic in-process string and byte-length assertions over embedded resources, no waits |
| risk.security_or_contract | low | T0 prompt and digest-only change per release-compatibility.md:23-28, no tool schema or store change |

## Phases

### Phase 1: Restore topic-splitting rules, strengthen executor routing warnings, regenerate manifest, and add contract tests

#### Scope

- `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`
- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (strictly inside existing `<!-- lead-only -->` blocks)
- `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (lines `:45` and `:72` only)
- `agents-plugin-wsflow/rsrc/manifest.json` (regenerated SHA-256 digests)
- `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go` (and `workflow_mode_manual_test.go` / `whiteboard_lead_blocks_test.go` / `wsrsrc/workflow_manual_fixture_test.go` if affected)

#### Non-Goals

- No pre-write commit-blocking or refusal behavior in the whiteboard executor or daemon (`(7525)=b` rejected).
- No changes to `whiteboard.execute` tool schema, daemon routing logic, or board database schema.
- No edits to `whiteboard.md` outside existing `<!-- lead-only -->` blocks.
- No edits to `whiteboard-executor.md` lines owned by sibling tickets (`:25`, `:53`, `:60`, `:74`).

#### Implementation Requirements

1. **Measure baseline sizes first:** run `go test ./internal/mcp -count=1 -run '^TestVanillaWorkflowModeManualAndContext$' -v` and record current `vanillaProse` vs `wsflowProse` byte headroom, and record the rendered executor-visible byte length of `whiteboard.md` (lead-only stripped) before editing.
2. **Edit `whiteboard-execute.md`:** inside existing bullets only (exactly 12 bullets, `(7795)`), restore the `whiteboard.md:12` no-default-reuse / default-new-stem topic-splitting rule (explicitly naming ongoing status/tracking topics as non-catch-all) and guard `[<topic>]^<note>` comment replies so distinct bugs, features, or root-cause analyses open a new topic with at most a one-sentence cross-link in the origin topic. Keep all pinned phrases and the 342-byte citation line untouched, with zero forbidden `checkSidecarText` tokens and no second `ws:wref` line.
3. **Edit `vanilla-whiteboard-execute.md`:** add the matching concise topic-splitting and `[<topic>]^<note>` branching guidance while respecting `checkSidecarText` and the `<= 16000 B` / `< wsflowProse` cap. If the step 1 headroom is tight, compress existing vanilla text instead of dropping the rule.
4. **Edit `whiteboard.md` (lead-only blocks only):** add the ongoing status/tracking topic anti-catch-all clarification and `[<topic>]^<note>` new-subject branching rider strictly inside existing `<!-- lead-only -->` blocks (`:11-20` and/or `:122-124`), verifying 0-byte change to the executor-visible (lead-only stripped) rendered `whiteboard` playbook.
5. **Edit `whiteboard-executor.md` (`:45`, `:72`):** keep all pinned phrases verbatim and strengthen `## Editorial Notes` so flagging suspected routing/split mismatches (naming the mismatched subject and suggesting a dedicated topic stem when a distinct bug, feature, proposal, or RCA is routed onto an ongoing status/tracking or unrelated topic) is mandatory post-hoc while never moving requests across topics or blocking pre-write.
6. **Regenerate manifest:** run `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`) and verify `--check`.
7. **Fresh-reader & boundary audit:** re-read every modified prompt file as a downstream project lead unfamiliar with this repository (`shipped-surface-boundary.md:54`, `skill-authoring.md:136`).
8. **Add/update contract tests:** assert the restored topic-splitting and comment-branching guidance in both `whiteboard-execute.md` and `vanilla-whiteboard-execute.md`, ordinary-lead parity vs 0-byte executor-visible delta in `whiteboard.md`, mandatory post-hoc `## Editorial Notes` mismatch warning (without pre-write refusal wording) in `whiteboard-executor.md`, and downstream-generic / banned-substring cleanliness.

#### Verification

- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `go test ./internal/wsrsrc -count=1 -run 'TestShippedManifestUpToDate|TestLegacyWorkflowManualAssembledBytesPinned'`
- `go test ./internal/mcp -count=1 -run 'TestWhiteboardSidecarExecutorPromptContract|TestWhiteboardSidecarLeadPrompts|TestWhiteboardSidecarPlaybooks|TestVanillaWorkflowModeManualAndContext|TestVanillaWorkflowModeWhiteboardSidecarManual|TestBoardSidecarPrompt|TestWhiteboardLeadBlocks'` (plus any existing `whiteboard_lead_blocks_test.go` / `whiteboard_router_test.go` tests)
- `python3 -m pytest agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py` (or repo's standard Python test runner for `agents-plugin-wsflow/tests/`)

### Result (b9935e39fa) - 2026-12-25

- Restored no-default-reuse / new-stem topic-splitting and `[<topic>]^<note>` branching rules in `whiteboard-execute.md` (folded into existing bullets, still 12) and `vanilla-whiteboard-execute.md`; added lead-only parity lines in `whiteboard.md` (zero executor-visible growth); made the `## Editorial Notes` routing mismatch report mandatory post-hoc in `whiteboard-executor.md` (never pre-write refusal); regenerated `manifest.json`; added `TestWhiteboardTopicSplittingRules`.
- Verification: `generate-package-assets.py --check` ok; wsrsrc manifest/legacy-manual tests ok; mcp whiteboard sidecar/vanilla/lead-blocks/router tests ok; new test ok.
- Review: lite (clean receipt) over 7fd815851c..b9935e39fa.
