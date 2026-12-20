---
title: "화이트보드 하위 스텝별 패널 세분화 작성 지침 추가"
related:
  261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression: related - established reply-to-panel threshold, conditional lead-only rendering, and whiteboard prompt compression
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: ab741f059f7a4e72
completed: 2026-12-20
---

# Granular Sub-Step Panel Authoring Rule for Whiteboard Playbooks and Executor

## Background

During live whiteboard dogfooding on 2026-12-20, the Owner reported observing that multi-step workstreams repeatedly patched a single panel via `<wb:change>` (accumulating beat 01..09 or 01..12 inside one monolithic `pN`) rather than transitioning to fresh, granular panels as the topic advanced through distinct sub-steps. This live observation was not independently reproduced during fact population.

Source auditing at the landed whiteboard baseline (`8a923b031bb6`), rechecked against this branch HEAD (`4eaabc0a61ae`), confirmed the missing selection guidance and verified that the backend and UI already support granular sub-step panels natively without schema or code changes:

1. **Missing panel-granularity selection rule across three shipped resources:**
   - `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:79` states only the versioning mechanic (`reuse name or id="pN" versions the panel; wb:change patches the latest version`), with no rule saying when to mint a new panel instead of versioning an existing one.
   - `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md:40` permits the executor to `"update/merge/create panels"` without a selection criterion for phase/sub-step transitions.
   - `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md:5-7` assigns the lead presentation hints and the executor within-topic presentation, but does not caution leads against pinning subsequent sub-step intents to an earlier `pN`.
   - Meanwhile `<v:beat>` (`agents-plugin-tool/internal/wsdoc/conventions/ws-view.md:10-15,40-45`) is an editorial beat inside `<v:article>` or a diagram beat inside `<v:mermaid>`, not a board-panel boundary.
2. **Backend and UI already support granular panels natively (`T0`):**
   - Panel creation increments the panel counter and appends an entry without a per-topic panel-count check (`agents-plugin-tool/internal/wswhiteboard/entries.go#L363-L401`; the payload has a separate 2 MiB limit). Distinct `pN` panels render as chronological collapsible cards (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl#L48-L56,L86-L91`; `agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl#L1-L5`).
   - `agents-plugin-tool/internal/wswhiteboard/stream_view.go#L348-L362` defaults the latest 3 current panel cards open only while the topic is open; older cards default folded. History projection keeps a bounded entry tail plus every current named panel and required comparison/pair entries (`agents-plugin-tool/internal/wswhiteboard/projection.go#L21-L47,L60-L73`), so this is not a total panel-residency bound. History loads lazily; per-`pN` `localStorage` fold state has its own 200-record budget per fold class (`agents-plugin-tool/internal/wswhiteboard/assets/stream-panels.js#L4-L23`).
   - Because each `<wb:change>` stores a new immutable full-body row in SQLite `panels` (`agents-plugin-tool/internal/wswhiteboard/entries.go#L290-L315,L390-L401`; `agents-plugin-tool/internal/wswhiteboard/board_db_write.go#L387-L397`; schema: `agents-plugin-tool/internal/wswhiteboard/board_db.go#L179-L189`), opening fresh small panels per sub-step avoids both monolithic UI cards and repeated duplication of ever-growing panel bodies. Reduced sidecar context churn when patching is an unmeasured rationale, not a verified outcome.

## Decisions

- **(6269)=a Policy, Owner-confirmed (whiteboard topic `wb-sidecar-reply-panel-rule`) — Keep one outer topic per workstream and codify granular sub-step panel creation across the three shipped whiteboard resources:**
  - Open a **new named `<wb:panel>`** (with a distinct sub-step `name` and concise `recap`) whenever a topic advances to a new independently reviewable sub-step or milestone (for example: investigation/audit → design/proposal → ticket draft → implementation/RTM → merge/verification check), rather than appending beats onto an earlier panel.
  - Reserve reusing an existing `name` / `id="pN"` and `<wb:change>` strictly for **revising/correcting the same artifact** (for example: refining a draft or mockup) or **updating a single live status board** (for example: a recurring canary/run state panel).
  - Clarify that `<v:beat>` structures sections inside one panel's `<ws:view>` and is not a substitute for opening a new board panel on a sub-step transition.
  - Apply the rule across all three shipped resources:
    1. `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` — add the granularity rule in the shared (non-`<!-- lead-only -->`) panel section adjacent to line 79 so both direct leads and authenticated public/private-router sidecars receive it.
    2. `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` — add the selection criterion beside `"update/merge/create panels"` (`:40`) so the executor defaults to creating a fresh named panel when a dispatch advances to a new sub-step/milestone, reserving in-place updates for revisions of the same artifact or an explicit single live state board.
    3. `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` — add a concise plain-language clause inside an existing bullet (preserving the exact 12-bullet contract, raw citation line, and zero literal `wb:` tokens per `(6194)` / `whiteboard_sidecar_prompt_test.go#L20-L42,L169-L170`) so sidecar leads do not pin new sub-step intents to an old panel and instead let or hint the executor to open a fresh panel per sub-step.
  - Keep all wording strictly downstream-neutral (`ai-docs/manuals/shipped-surface-boundary.md` — no devenv-specific ticket stems, paths, or local workflow terms).
  - *Rejected:*
    - `(b)` Bundling the reserved follow-up (non-sidecar full-lead `whiteboard.md` prose tightening deferred under `(6195)`) into this ticket (Owner selected `(a)` to keep this rule change isolated and crisp).
    - `(c)` Splitting outer board `topic` containers per sub-step instead of opening granular panels inside the workstream topic (causes sidebar topic proliferation and fragments `<wb:answers>` decision context).
- **Compatibility tier: T0 transparent:**
  - Touches only shipped prompt Markdown under `agents-plugin-wsflow/rsrc/`, regenerated `agents-plugin-wsflow/rsrc/manifest.json`, and prompt regression tests under `agents-plugin-tool/internal/mcp/`.
  - Zero changes to Go runtime logic, MCP tool names/arguments/schemas, `/mcp` hello, SQLite/folder board persistence (`board_db.go`, `entries.go`), UI templates/CSS/JS, or `runtime.json`. Old and new binaries read and write identical board state.

- **(6270) [technical], auto-confirmed from fact-populator gap:** Require the new shared panel-granularity guidance in authenticated public-sidecar and private-router reads, plus direct-lead reads, using the existing prompt-test fixtures. Both sidecar bindings select shared whiteboard guidance, so source-only or public-only assertions could miss a caller-specific omission. Rejected: covering only the public sidecar and direct lead (leaves the second supported authenticated binding unverified).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Preserved prompt & test invariants:**
  - Preserve the exact 12-bullet structure, exact raw citation line, and zero literal `wb:` tokens in `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (`agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go#L20-L42,L169-L170`).
  - Preserve the router-sliced phrase `'Reuse remembered board context across dispatches, and confirm'` in `whiteboard-executor.md` (`whiteboard_router.go:147`; `whiteboard_router_test.go:226`).
  - Preserve balanced standalone `<!-- lead-only -->` / `<!-- /lead-only -->` blocks in `whiteboard.md` and keep the new panel-granularity rule **outside** those blocks so authenticated sidecars receive it.
  - Keep edits concise and telegraphic per `skill-authoring.md` without deleting any existing shared authoring guard.
  - Do **not** edit `internal/wsdoc/`, `internal/wswhiteboard/`, `whiteboard_text.go`, `runtime.json`, or any non-test Go runtime code.
- **Out of scope (deferred per `(6269)=a`):** Non-sidecar full-lead `whiteboard.md` prose tightening (retained as a separate future follow-up) and outer-topic splitting.
- **Fresh-reader audit required:** Per `ai-docs/manuals/skill-authoring.md#L136-L153`, run one independent fresh-reader audit per edited Markdown playbook (3 audits total) before landing and record findings/dispositions in `### Result`.

## Prior Decisions

- 261220-feat-wb-sidecar-reply-panel-rule-and-prompt-compression (2026-12-20, commit): "All 4 independent :large lenses cleared 54bf7529ebef..974465f4b827 on Round 1 with 0 repairs and 0 escalations" — bearing: supports
- b9959ca27b (2026-12-20, commit): "Restored the explicit executor tool allowlist with own session_key only" — bearing: constrains
- ad2775c363 (2026-12-20, commit): "restore exact shared XML semantics, policy value class wording and re-ask flow, panel versioning, view placement" — bearing: constrains
- 261209-feat-wb-reply-panel-pairing (2026-12-09, commit): "Host-neutral wording with {{.McpNamespace}} placeholder; no ticket stems, commit hashes, or repo-internal paths in shipped text." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three named Markdown resources, rsrc/manifest.json and internal/mcp/whiteboard_sidecar_prompt_test.go |
| scope.surface | public-interface | Shipped lead and executor instructions change; MCP schemas remain unchanged under 6269 |
| scope.new_public_symbol | no | Phase 1 adds prose and regression assertions only |
| scope.new_type_contract | no | Existing resource format, manifest hashes and board commands retained |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go |
| complexity.reuse_points | confirmed | Existing panel creation/versioning and authenticated playbook.read selection |
| complexity.side_effect_risk | moderate | Prompt selection changes which immutable panels an executor writes |
| risk.correctness | moderate | Fresh sub-step names must remain distinct from revisions and live status updates |
| risk.fit | moderate | All three resources must agree while preserving shared authoring guards and lead-only blocks |
| risk.test | moderate | Source and authenticated caller outputs need guidance assertions with existing citation and bullet locks |
| risk.security_or_contract | moderate | Shipped prompts must retain authority, immutable reply and exact-quote constraints |

## Phases

### Phase 1: Codify granular sub-step panel authoring rule across whiteboard resources and lock with prompt tests

1. **Update `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`:**
   - In the shared (non-`<!-- lead-only -->`) panel rules section beside panel versioning (`:79`), add a concise, downstream-neutral rule stating: open a new named `<wb:panel>` (distinct `name` and `recap`) when advancing to a new sub-step or milestone; reuse an existing `name`/`id="pN"` or `<wb:change>` only to revise the same artifact or update a single live state panel; treat `<v:beat>` as an internal view block inside a panel, not a panel split.
   - Keep all existing `<!-- lead-only -->` blocks balanced and untouched.
2. **Update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`:**
   - Beside the `"update/merge/create panels"` presentation rule (`:40`), add a concise selection criterion: default to creating a new named panel when a dispatch advances to a new sub-step/milestone rather than patching beats onto an older panel, reserving same-panel updates for revising the same artifact or updating an explicit single live state board.
   - Preserve `'Reuse remembered board context across dispatches, and confirm'` and all existing authority/immutability/advisory invariants.
3. **Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`:**
   - Within an existing bullet (preserving the exact 12-bullet count and exact raw citation line), add a brief plain-language clause (zero literal `wb:` tokens) directing sidecar leads to let or hint the executor to open a fresh panel per sub-step/milestone instead of pinning new steps to an earlier panel, reserving in-place updates for artifact revisions or a single state board.
4. **Regenerate manifest and add prompt regression tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (confirming only the 3 edited resource hashes change and `runtime.json` is unchanged).
   - Add concise regression assertions in `agents-plugin-tool/internal/mcp/whiteboard_sidecar_prompt_test.go` verifying the new sub-step panel-granularity guidance is present in `whiteboard-executor.md`, `whiteboard-execute.md`, and authenticated public-sidecar + private-router + direct-lead `playbook.read("whiteboard")` outputs (6270), while preserving all existing sidecar/lead/router/manifest tests.
5. **Verification & fresh-reader audits:**
   - Run 3 independent fresh-reader audits (one per edited Markdown resource, each receiving only its target file) and record findings/dispositions in `### Result`.
   - Run:
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `go -C agents-plugin-tool test -count=1 ./internal/wsrsrc/...`
     - `go -C agents-plugin-tool test -count=1 -run 'TestWhiteboard|TestProductModeBlockSelection|TestPreferDiagram' ./internal/mcp`
     - `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`
     - `git diff --check`

### Result (521f1070) - 2026-12-20

Phase 1 landed at `521f10701716587d612dddbcf7f2ae56a4243fa1` (T0 prompt/manifest/prompt-test only; zero Go runtime, schema, UI, or DB changes):

- `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`: new shared `Panel granularity` bullet after panel versioning, outside all lead-only blocks — new named panel per independently reviewable sub-step/milestone, `name`/`id="pN"`/`wb:change` reuse only for same-artifact revision or a single live state panel, `<v:beat>` defined as a `<ws:view>` section inside one panel.
- `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`: selection criterion beside `update/merge/create panels` — fresh named panel on sub-step/milestone advance; Dispatch/End anchors and the router-sliced remembered-context phrase preserved.
- `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`: plain-language clause inside the existing presentation bullet only; exact 12 bullets, exact 342-byte citation line, and zero `wb:` tokens preserved.
- `agents-plugin-wsflow/rsrc/manifest.json`: regenerated; exactly the 3 edited resource hashes change, `runtime.json` unchanged.
- Tests: `whiteboardSharedGuardSamples` gains the whiteboard.md granularity literals, consumed by the existing authenticated public-sidecar (`whiteboard_sidecar_test.go:210`), private-router (`whiteboard_router_test.go:439`), and direct-lead (`whiteboard_lead_blocks_test.go` shipped/direct calls) assertions — satisfying (6270) without duplicating fixtures; `whiteboard_sidecar_prompt_test.go` pins the executor and lead clauses.

Verification (all exit 0, on final wording): `generate-package-assets.py --regen-manifest/--check/--inventory` ok; `python3 -m unittest discover agents-plugin-wsflow/tests` 271 OK (skipped=5); `go test ./internal/wsrsrc/...` ok; `go test -run 'TestWhiteboard|TestProductModeBlockSelection|TestPreferDiagram' ./internal/mcp` ok; `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil` ok; `git diff --check` ok. No warnings in command tails (python launcher stderr lines are expected test fixtures).

Fresh-reader audits (3 independent, one per edited Markdown, target file only): all three converged on one in-scope important finding — panel-boundary ambiguity between sub-step advance and same-artifact revision — fixed with a consistent checkpoint/detail tie-breaker (more detail inside the current checkpoint stays in its panel; a checkpoint needing its own citation/review decision opens a new panel) plus a brief `<v:beat>` definition. All other findings classified out-of-scope: pre-existing prose tightened only under the deferred follow-up rejected by (6269)=b; no restructuring bundled into this isolated T0 change.

Review: lead-approved `lite` scope over `83ce5bc6c472b5b54e6f20faeaceb2bcc816d8d7..521f10701716587d612dddbcf7f2ae56a4243fa1`; fresh read-only `code-review-lite` (Reviewer tier: medium) returned clean with no Critical/Important/Minor findings and no `escalation:` signal in its findings artifact.
