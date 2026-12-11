---
title: "delegate-implementer 인라인 스폰(agent.spawn_playbook) 전환 · 워커 검증 템포 규칙 통일 · 스윕 병렬 전체 스위트 훅"
---

# Switch delegate-implementer to inline spawn_playbook, unify worker verification tempo, and add parallel full-suite review sweep hook

## Background

Three sources of avoidable workflow friction slow down day-to-day execution in `wsflow`:

1. **Mandatory `.plans/*.md` brief boilerplate for `delegate-implementer`:** Top-level leads must currently call `ws/playbook.render` with `context: {plan_stem: ...}`, write a tracked file under `ai-docs/.plans/`, spawn via `ws/agent.spawn`, and clean up the file if uncommitted (`agents-plugin-wsflow/rsrc/delegate-section.md:16`–`:17`, `lead-mockup/lead-mockup.md:66`–`:78`). Because `renderPlanStem` auto-reserves a plan even when `plan_stem` is omitted (`agents-plugin-tool/internal/mcp/playbook_tools.go:151`–`:168`), `ws/agent.spawn_playbook` rejects `delegate-implementer` (`agents-plugin-tool/internal/mcp/agent_playbook.go:191`–`:192`). Yet hosted `ws/agent.spawn` already persists the initial prompt in `Record.InitialPrompt` (up to 16 KiB, surviving compaction and daemon restarts at `wsagent/spawn.go:142`, `:164`, `wsagent/runner_create.go:552`, `wscompact/checkpoint.go:21`), making mandatory brief files redundant overhead.
2. **Ambiguous worker verification wording:** `delegate-implementer.md:28` ("Run the project's build and test commands for the code you touched") and `impl-playbook.md:5`–`:9` ("otherwise run affected build and test commands ... broaden when integration risk or failures warrant it") leave room for subjective interpretation—causing cautious workers to re-run entire multi-minute repo suites on every edit iteration or trivial 1-file fix, without stating that new/edited tests must be independently runnable in isolation.
3. **No parallel full-suite hook at review sweeps:** Moving full-repo regression runs out of individual worker handoffs requires a clean integration checkpoint where the full suite runs **concurrently** with the 4 read-only sweep reviewers inside `review-handler` (avoiding serial blocking) while preventing a `pass` ledger stamp if the full suite fails.

## Decisions

- **Inline brief default and 1-call `agent.spawn_playbook` for `delegate-implementer` (hosted and standalone)** (confirmed: `(3037)=a`, `(3038)=a`):
  - Remove the mandatory `.plans/*.md` brief file requirement across both hosted and standalone flows.
  - Hosted top-level leads dispatch `delegate-implementer[:design]:<size>` in one call via `ws/agent.spawn_playbook(playbook: "delegate-implementer[:design]:<size>", authority: "workdir-write", ...)` with the assignment brief inline in `prompt` (passing `worktree` for acquired checkouts).
  - Standalone/native flows render the implementer floor (`ws/playbook.render`) and include the brief inline in the native launch message without requiring a tracked `.plans/*.md` file.
  - Update `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md:66`–`:78` alongside `delegate-section.md` so live prototype delegation uses the same inline launch contract instead of mandating plan files.
  - Rejected: hosted-only conversion keeping mandatory `.plans/*.md` files in standalone mode (`(3037)=b`).
- **Explicit `context.plan_stem` preserved; omitted or blank `plan_stem` reserves no plan** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - In `agents-plugin-tool/internal/mcp/playbook_tools.go:151`–`:168`, `renderPlanStem` allocates a `.plans/*.md` reservation and appends `plan-path:` ONLY when a top-level lead supplies a non-empty, non-whitespace `context.plan_stem` for `delegate-implementer`.
  - When `plan_stem` is omitted or blank (whitespace-only), `renderPlanStem` returns `""` (no file reserved, no `plan-path:` appended).
  - Because `agents-plugin-tool/internal/mcp/agent_playbook.go:191`–`:192` checks `renderPlanStem(name, nil, topLevelLead)` alongside `role: sublead`, returning `""` on omitted `plan_stem` naturally permits `agent.spawn_playbook` for `delegate-implementer[:design]:<size>` while keeping `role: sublead` and `whiteboard.explore` exclusions untouched.
  - `delegate-implementer.md:18`–`:20` keeps conditional plan read/commit instructions so explicit legacy callers passing `plan_stem` and existing `.plans/*.md` artifacts continue to work identically.
  - Rejected: dropping `plan_stem` support completely (breaks T0 compatibility for old callers expecting `plan-path:`); keeping blank `plan_stem` randomized (inconsistent with omitted stem).
- **Oversized inline briefs (>16 KiB) remain advisory, not hard-rejected** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - `wsagent/agent_playbook.go:42` validates only non-emptiness; `Record.InitialPrompt` retains up to `WorkerTaskBytes = 16 << 10` (`wscompact/checkpoint.go:21`) with UTF-8-safe prefix truncation for compaction/restart recovery (`wsagent/compaction.go:234`–`:248`).
  - Document keeping inline briefs compact (essential scope/constraints first, file paths for lengthy supporting detail) and add a regression test covering >16 KiB prompt launch vs 16 KiB recovery retention.
  - Rejected: adding a hard 16 KiB rejection cap on `agent.spawn_playbook` (unnecessary breaking change).
- **Unify worker verification tempo and test sliceability across `impl-playbook.md` and `delegate-implementer.md`** (confirmed: `(3039)=a`, owner comments on `e23593` and `e23568`):
  - Establish one clear, downstream-neutral 3-part rule in both `agents-plugin-wsflow/rsrc/impl-playbook.md` (included by `ticket-worker`) and `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md`:
    1. **Iterate narrow:** During edit-debug loops, run only the tightest target covering the change (single test/filter, single file, or typecheck).
    2. **Verify touched scope once before handoff:** Right before final commit/handoff, run the build and test suite for each touched package or subsystem once (plus a fast project-wide compile/typecheck when available, and any check explicitly requested by the caller). Leave full-repo regression suites to integration, review sweeps, or CI unless explicitly requested.
    3. **Keep tests independently runnable:** Every new or edited test must run in isolation (via single test/file filter) with self-contained setup and no execution-order or shared-state dependence on other tests or full-suite runs.
  - Preserve `delegate-implementer`'s explicit caller deferment (`omitted:`), result inspection, and docs-only guidance, and align unchanged-passing-evidence reuse / downstream-warning handling with `impl-playbook.md:10`–`:20`.
  - Retain Full and Lite code-reviewer rigor unchanged (explicitly settled in `wsflow-verification-tempo`).
  - Rejected: subjective "shared/public contract" worker escalation (`(3039)=b`); mandatory full-repo suite on every worker handoff (`(3039)=c`).
- **Optional parallel full-suite dispatch in `review-handler` / `lead-review` during range sweeps** (confirmed: `(3039)=a` and owner directive on concurrent sweep dispatch):
  - Add an optional task-block field in `agents-plugin-wsflow/rsrc/review-section.md`: `Full suite: <project-declared command/runner contract> | none.` and an optional `## Full Suite` section in `agents-plugin-wsflow/rsrc/review-config/review-config.md` (sourced from the downstream project's review config or explicit caller input — never hardcoded to this repository's commands).
  - In `agents-plugin-wsflow/rsrc/review-handler/review-handler.md`, when `Full suite:` is not `none`, dispatch an `ops-runner` child (`authority: "workdir-write"`) **concurrently in parallel** with the four read-only reviewers (using `agent.spawn_batch` or parallel `agent.spawn_playbook` launches) so full-suite execution does not serially block reviewer turnaround.
  - Wait for all five terminal results before verdict/stamping: permit `outcome: clear` and a clearing ledger stamp (`pass` / `concern`) ONLY when mandatory reviewer coverage is complete AND the required `Full suite:` passed. If the suite fails, times out, is refused, or is missing, never stamp `pass` — report the suite outcome in the handler report (`suite:` line + failure details; `outcome: fix` on reproducible test failure or `status: blocked` on execution/timeout/missing failure).
  - Rejected: running the full suite serially before or after `review-handler` (adds full wall-clock wait); running it outside `review-handler` (lets `review-handler` stamp `pass` while the suite fails).
- **Compatibility tier: T0 transparent (bounded to v0.55.6 baseline)** (technical verdict; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - **Old caller → new binary:** `playbook.render` continues accepting explicit non-blank `context.plan_stem`, allocating `.plans/*.md` (`playbook_tools.go:112`), and returning `plan-path:` (`server_dispatch_tickets_playbook.go:634`); `delegate-implementer.md:18`–`:20` keeps conditional plan handling. Existing `review-handler` callers omitting `Full suite:` default cleanly to `none`.
  - **New caller → old binary (`v0.55.6`):** `v0.55.6` rejects top-level `agent.spawn_playbook` for `delegate-implementer` at `agent_playbook.go:191`. Playbooks are daemon-owned (`ai-docs/manuals/release-compatibility.md:24`), and `lead-workflow-manual.md:83` / `delegate-section.md` adds a narrow fallback instruction: if `agent.spawn_playbook` returns the legacy plan-reservation refusal, fall back to `ws/playbook.render` + `ws/agent.spawn`. Older `review-handler` sessions ignore the optional `Full suite:` prompt line cleanly.
  - **Stored artifacts:** Existing `.plans/*.md` files remain readable and untouched; no persisted store or config schema changes.

## Constraints

- **Downstream-first shipped boundary (`AGENTS.md` Rules 4 & 5):** No shipped file under `agents-plugin-wsflow/` or non-test Go string literal may hardcode this repository's commands, paths, or `devenv`/`werkschaft` specifics. `Full suite:` must be sourced solely through the generic review-config / caller hook (`ai-docs/manuals/shipped-surface-boundary.md:42`–`:48`). `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` must pass cleanly.
- **Preserved `agent.spawn_playbook` exclusions:** Do NOT weaken the `role: sublead` exclusion (`agent_playbook.go:192`), the `whiteboard.explore` exclusion (`agent_playbook.go:179`), or the required-size check (`agent_playbook.go:117`).
- **Reviewer rigor preserved:** Keep all four sweep reviewers (`correctness`, `fit`, `test`, `performance`) read-only and unchanged in depth; the parallel `ops-runner` suite supplements coverage rather than weakening review checks.
- **Schema, golden, and manifest regeneration:** Update `toolsot/12_workflow_playbook.d.ts`, `toolsot/19_agent.d.ts`, regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/harness-wording/*.golden`, `agents-plugin-wsflow/rsrc/manifest.json`, and embedded assets per `ai-docs/manuals/wsflow-mirroring.md`.
- **Conventions:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)

## Phases

### Phase 1: Inline delegate-implementer spawn, unified worker verification rules, and parallel sweep suite hook

Implement the `renderPlanStem` default change in Go, update canonical `wsflow` playbooks and tool docs, regenerate manifests/goldens, and update/add Go and Python test coverage.

1. **Go `playbook.render` & `agent.spawn_playbook` (`agents-plugin-tool/internal/mcp/`):**
   - Update `renderPlanStem` (`agents-plugin-tool/internal/mcp/playbook_tools.go:151`–`:168`) so top-level `delegate-implementer` (default and `:design`) reserves a `.plans/*.md` file and emits `plan-path:` ONLY when `context.plan_stem` is explicitly provided and non-blank (after trimming). Omitted or whitespace-only `plan_stem` returns `""` (no plan reserved).
   - Verify `agent_playbook.go:191`–`:192` now allows `ws/agent.spawn_playbook(playbook: "delegate-implementer[:design]:<size>", ...)` for both top-level leads and delegating workers while continuing to reject `role: sublead`, `whiteboard.explore`, and size-less requests.
   - Update authoritative tool docstrings in `agents-plugin-tool/internal/mcp/toolsot/12_workflow_playbook.d.ts` and `19_agent.d.ts` to reflect optional legacy `plan_stem` and `delegate-implementer` support in `agent.spawn_playbook`, then regenerate `tools_generated.go` and `testdata/tools_golden.json`.
2. **Shipped delegation & verification playbooks (`agents-plugin-wsflow/rsrc/`):**
   - `delegate-section.md`, `lead-workflow-manual/lead-workflow-manual.md`, `lead-mockup/lead-mockup.md`: switch default hosted `delegate-implementer[:design]:<size>` dispatch to 1-call `ws/agent.spawn_playbook` with inline `prompt` (keep `worktree` for acquired checkouts, advise compact briefs with file pointers for lengthy detail, and note the narrow legacy-daemon fallback to `playbook.render` + `agent.spawn` if an older daemon returns the plan-reservation refusal). Remove mandatory `.plans/*.md` write-before-spawn/cleanup boilerplate for both hosted and standalone flows (keep conditional note only if an explicit legacy `plan_stem` is used).
   - `delegate-implementer/delegate-implementer.md` & `impl-playbook.md`: unify verification wording to the 3-part rule (iterate narrow during edits → verify touched package/subsystem suite + fast compile/typecheck once before handoff → keep new/edited tests independently runnable in isolation; leave full-repo regression suites to integration/review sweeps/CI unless explicitly requested). Preserve `delegate-implementer`'s conditional legacy plan handling (`:18`–`:20`, `:76`), explicit deferment (`omitted:`), and result inspection, and align unchanged-passing-evidence reuse / downstream-warning guidance with `impl-playbook.md:10`–`:20`.
   - `ticket-worker-elevated/ticket-worker-elevated.md`: ensure elevated worker leaf implementer wording stays consistent with the updated inline default.
3. **Parallel full-suite review sweep hook (`agents-plugin-wsflow/rsrc/`):**
   - `review-config/review-config.md`: document an optional `## Full Suite` section for downstream projects to declare their sweep full-suite command/runner contract.
   - `review-section.md`: add optional `Full suite: <project-declared command/runner contract> | none.` to the `review-handler` task block (sourced from review config or explicit caller request, defaulting to `none`).
   - `review-handler/review-handler.md`: when `Full suite:` is not `none`, launch an `ops-runner` child (`authority: "workdir-write"`) concurrently alongside the four read-only reviewers (via `agent.spawn_batch` or parallel `agent.spawn_playbook`), wait for all five terminal results, include `suite:` status in the handler report, and forbid stamping `pass` / `concern` unless both mandatory reviewer coverage and the required full suite succeed (`outcome: fix` on test failure; `status: blocked` on execution failure/timeout/missing).
4. **Manifest regeneration, goldens, and tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json`, embedded assets, `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/harness-wording/*.golden` per `ai-docs/manuals/wsflow-mirroring.md`.
   - Update existing tests pinned to mandatory plan reservation:
     - `agents-plugin-tool/internal/mcp/playbook_render_plan_test.go` (omitted & blank `plan_stem` reserve no plan; explicit `plan_stem` still allocates plan, emits `plan-path:`, and cleans up on render error)
     - `agents-plugin-tool/internal/mcp/playbook_colon_spec_test.go` (`delegate-implementer:design:<size>` omitted vs explicit `plan_stem`, inline spawn)
     - `agents-plugin-tool/internal/mcp/agent_playbook_test.go` (`delegate-implementer[:design]:<size>` succeeds via `agent.spawn_playbook` in default and acquired worktrees; `role: sublead` and `whiteboard.explore` remain rejected; legacy-daemon refusal path preserved)
     - `agents-plugin-tool/internal/mcp/playbook_golden_test.go`, `playbook_render_surface_test.go`, `playbook_audit_rules_test.go`, `playbook_pi_mcp_only_test.go`, `playbook_hosted_worker_test.go`
     - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py` & `agents-plugin-wsflow/tests/fixtures/lead_delegate_contract.json` (allow inline `delegate-implementer` `agent.spawn_playbook`, verify `Full suite:` hook and parallel `ops-runner` contract)
     - `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` (confirm zero repo-specific leaks).
   - Add regression test coverage for oversized (>16 KiB) inline prompt launch vs 16 KiB `Record.InitialPrompt` recovery retention (`agents-plugin-tool/internal/wsagent/`).
   - Verification:
     - `pytest agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` passes.
     - `go test -race ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsi18n/...` passes (iterate narrow during edits, run touched packages once before handoff).
     - `ws/tickets.verify` and `ai-docs/manuals/wsflow-mirroring.md` manifest/asset checks pass cleanly.
