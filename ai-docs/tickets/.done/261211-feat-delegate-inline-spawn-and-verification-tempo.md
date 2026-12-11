---
title: "delegate-implementer 인라인 스폰(agent.spawn_playbook) 전환 · 워커 검증 템포 규칙 통일 · 스윕 병렬 전체 스위트 훅"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d3f158ca7f92b5d0
sage-review-completeness-reviewed: d3f158ca7f92b5d0
completed: 2026-12-11
---

# Switch delegate-implementer to inline spawn_playbook, unify worker verification tempo, and add parallel full-suite review sweep hook

## Background

Three sources of avoidable workflow friction slow down day-to-day execution in `wsflow`:

1. **Mandatory `.plans/*.md` brief boilerplate for `delegate-implementer`:** Top-level leads must currently call `ws/playbook.render` with `context: {plan_stem: ...}`, write a tracked file under `ai-docs/.plans/`, spawn via `ws/agent.spawn`, and clean up the file if uncommitted (`agents-plugin-wsflow/rsrc/delegate-section.md:16`–`:17`, `lead-mockup/lead-mockup.md:66`–`:78`). Because `renderPlanStem` auto-reserves a plan even when `plan_stem` is omitted (`agents-plugin-tool/internal/mcp/playbook_tools.go#L151-L172`), `ws/agent.spawn_playbook` rejects `delegate-implementer` (`agents-plugin-tool/internal/mcp/agent_playbook.go:191`–`:192`). Yet hosted `ws/agent.spawn` already persists the initial prompt in `Record.InitialPrompt` (up to 16 KiB, surviving compaction and daemon restarts at `agents-plugin-tool/internal/wsagent/record.go#L195-L198`, `agents-plugin-tool/internal/wsagent/spawn.go#L164`, `wsagent/runner_create.go:552`, `wscompact/checkpoint.go:21`), making mandatory brief files redundant overhead.
2. **Ambiguous worker verification wording:** `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md#L26-L38` ("Run the project's build and test commands for the code you touched") and `impl-playbook.md:5`–`:9` ("otherwise run affected build and test commands ... broaden when integration risk or failures warrant it") leave room for subjective interpretation—causing cautious workers to re-run entire multi-minute repo suites on every edit iteration or trivial 1-file fix, without stating that new/edited tests must be independently runnable in isolation.
3. **No parallel full-suite hook at review sweeps:** Moving full-repo regression runs out of individual worker handoffs requires a clean integration checkpoint where the full suite runs **concurrently** with the 4 read-only sweep reviewers inside `review-handler` (avoiding serial blocking) while preventing a `pass` ledger stamp if the full suite fails.

## Decisions

- **Inline brief default and 1-call `agent.spawn_playbook` for `delegate-implementer` (hosted and standalone)** (confirmed: `(3037)=a`, `(3038)=a`):
  - Remove the mandatory `.plans/*.md` brief file requirement across both hosted and standalone flows.
  - Hosted top-level leads dispatch `delegate-implementer[:design]:<size>` through **Bundled launch** (`lead-workflow-manual.md:82`: one `ws/agent.spawn_playbook` call, `authority: "workdir-write"`, `worktree` for acquired checkouts) with the brief inline in `prompt`. Standalone/native flows render the implementer floor and carry the brief inline in the launch message; the existing capability-miss fallback at `lead-workflow-manual.md:83` already keeps inputs, so that file needs no edit.
  - `lead-mockup.md` `live-prototype` uses the same inline launch contract.
  - Rejected: hosted-only conversion keeping mandatory `.plans/*.md` files in standalone mode (`(3037)=b`).
  - Supersedes `94ec6499c5` (default write-once `.plans` brief as the top-level delegation contract) by `(3037)=a` (`(3044)`, announced; auto-confirmed). Because inline briefs no longer land in the repo, `delegate-implementer`'s Commit section has the implementer record the assignment's governing constraints, why the approach was chosen, and alternatives rejected in `## AI Context`, so range reviewers keep a contract to judge against; `review-handler`'s existing "commits without a plan are judged from their diff and `## AI Context`" rule (`review-handler.md:44`) then covers them unchanged.
- **Latest-only, compact shipped prose; no legacy-daemon fallback** (confirmed: `(3048)=a`):
  - Playbooks and their includes are daemon-owned (`ai-docs/manuals/release-compatibility.md:24`; `delegate-section.md` is included by `lead-delegate` and `lead-workflow-manual`), so shipped prose always matches the running daemon. The previous `(3045)` legacy-daemon fallback (refusal-text trigger in `lead-workflow-manual.md:83`, brief written to a returned `plan-path:`) and the `(3042)` caller-side `suite:` guard in `review-section.md` are dropped.
  - Exact `delegate-section.md` replacement for lines 16–17 (one bullet): `- **Code, tests, mechanical docs, or config:** **Bundled launch** `delegate-implementer[:design]:<size>` (use `:design` when UI or interactive behavior dominates; keep logic, backend, and data on default), `authority: "workdir-write"` (pass `worktree` for acquired checkouts), with the brief inline in `prompt` (keep briefs compact; cite file paths for lengthy detail).`
  - Exact `lead-mockup.md` replacement for lines 66–78: `- **For `live-prototype` (`delegate-implementer:design[:<size>]`):** Acquire an isolated checkout via `{{.McpNamespace}}/worktree.acquire` if none is already acquired, then **Bundled launch** `delegate-implementer:design[:<size>]` (`authority: "workdir-write"`, `worktree: <same acquired path>`) with the settled prototype brief inline in `prompt` (target surface, `Base: existing | greenfield`, prototype goals/options, and any project live-UI manual from `AGENTS.md`).` (wrapped to the file's existing indentation).
  - Rejected: `(3045)` legacy fallback prose and the `(3042)` caller guard (`(3048)=a`).
- **Explicit `context.plan_stem` preserved; omitted or blank `plan_stem` reserves no plan** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - In `agents-plugin-tool/internal/mcp/playbook_tools.go#L151-L172`, `renderPlanStem` will select the stem; renderPlaybookWithPlanGrouped will allocate the `.plans/*.md` reservation and append `plan-path:` (playbook_tools.go#L112-L118) ONLY when a top-level lead supplies a non-empty, non-whitespace `context.plan_stem` for `delegate-implementer`.
  - When `plan_stem` is omitted or blank (whitespace-only), `renderPlanStem` will return an empty plan stem in its second return value (no file reserved, no `plan-path:` appended).
  - Because `agents-plugin-tool/internal/mcp/agent_playbook.go:191`–`:192` checks `renderPlanStem(name, nil, topLevelLead)` alongside `role: sublead`, returning `""` on omitted `plan_stem` naturally permits `agent.spawn_playbook` for `delegate-implementer[:design]:<size>` while keeping `role: sublead` and `whiteboard.explore` exclusions untouched.
  - `delegate-implementer/delegate-implementer.md#L18-L24` keeps conditional plan read/commit instructions so explicit callers passing `plan_stem` and existing `.plans/*.md` artifacts continue to work identically.
  - Rejected: dropping `plan_stem` support completely (breaks T0 compatibility for old callers expecting `plan-path:`); keeping blank `plan_stem` randomized (inconsistent with omitted stem).
  - Supersedes the absent/blank random-stem default from `5f91ff5501` (`(3043)`, announced; auto-confirmed): that default existed only because every top-level render reserved a plan; with `(3037)=a` removing mandatory reservation, absent/blank stems reserve nothing, so the same-minute collision concern no longer applies. Explicit stems stay verbatim as `5f91ff5501` decided.
- **Oversized inline briefs (>16 KiB) remain advisory, not hard-rejected** (technical decision; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - `agents-plugin-tool/internal/wsagent/agent_playbook.go#L32-L50` validates playbook syntax, prompt non-emptiness and authority, without a prompt byte cap; `Record.InitialPrompt` retains up to `WorkerTaskBytes = 16 << 10` (`wscompact/checkpoint.go:21`) with UTF-8-safe prefix truncation for compaction/restart recovery (`agents-plugin-tool/internal/wsagent/compaction.go#L234-L248`).
  - The shipped bullet's "keep briefs compact; cite file paths for lengthy detail" is the guidance; add a regression test covering >16 KiB prompt launch vs 16 KiB recovery retention.
  - Rejected: adding a hard 16 KiB rejection cap on `agent.spawn_playbook` (unnecessary breaking change).
- **Unify worker verification tempo and test sliceability across `impl-playbook.md` and `delegate-implementer.md`** (confirmed: `(3039)=a`, owner comments on `e23593` and `e23568`; wording confirmed `(3048)=a`):
  - Both `agents-plugin-wsflow/rsrc/impl-playbook.md` (included by `ticket-worker`) and `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` carry this exact downstream-neutral 3-rule wording:
    - **Iterate narrow:** During edit-debug loops, run only the tightest target covering the change (single test/filter, single file, or typecheck).
    - **Verify touched scope once before handoff:** Before final commit/handoff, run the build and test suite for each touched package or subsystem once (plus a fast project-wide compile/typecheck when available, and any caller-requested check). Leave full-repo regression suites to integration, review sweeps, or CI unless explicitly requested.
    - **Keep tests independently runnable:** Every new or edited test must run in isolation (single test/file filter) with self-contained setup and no order or shared-state dependence.
  - Retain the existing sentences for caller deferment (`omitted:`), exit-status/summary confirmation, docs-only handling, unchanged-evidence reuse, and warning reporting; `impl-playbook.md` keeps its project test-strategy/plan-annotation precedence.
  - Retain Full and Lite code-reviewer rigor unchanged (explicitly settled in `wsflow-verification-tempo`).
  - Rejected: subjective "shared/public contract" worker escalation (`(3039)=b`); mandatory full-repo suite on every worker handoff (`(3039)=c`).
- **Parallel full-suite dispatch in `review-handler` range sweeps, declared by `AGENTS.md` `### Review Policy` `full-suite:`** (confirmed: `(3039)=a`, owner directive on concurrent sweep dispatch, `(3048)=a` for the config home):
  - Config home: an optional one-line `full-suite: <command or manual path | none>` key in the project's `AGENTS.md` `### Review Policy` (beside `review-track`, `release-boundary`, `rendezvous-backend`); absent → `none`. `ai-docs/_review.local.md` is not used: it is written once before a project's first branch review and gitignored (`review-config.md:7`, `lead-bootstrap.md:40`), so a new section there would not reach existing downstream repos, is unshared across machines and teammates, and is absent in range-sweep-only repos; `AGENTS.md` `### Review Policy` is the tracked per-project policy home (`agents-plugin-tool/internal/wsreview/agents_config.go#L38-L41`). `review-config.md` stays untouched.
  - **Handler reads the key itself** (`(3049)`, technical; auto-confirmed): for a range, `review-handler` reads `full-suite:` from `### Review Policy` in `git show <pinned head>:AGENTS.md`; that one declaration governs every SHA tested in the review (head and any bisection `<cut>`). There is no `Full suite:` task-block field and no caller override. When the value is a manual path, the runner assignment says to run the full suite that manual declares (including its prep steps), not every command it lists. Over a caller-filled task-block field - one source read at the reviewed tree, with nothing for a caller to omit and no caller/handler wording to keep in sync.
  - When the key is present and not `none`, the handler launches an `ops-runner` child (`authority: "workdir-write"`) **concurrently** with the four read-only reviewers (parallel **Bundled launch**es) so the suite does not serially block reviewer turnaround; absent or `none` → no runner, `suite: none`, review proceeds unchanged.
  - Wait for all five terminal results before verdict/stamping: `outcome: clear` and a clearing stamp (`pass` / `concern`) require complete mandatory reviewer coverage AND a passing suite at the stamp's end SHA.
  - **Suite evidence binds to one exact SHA, tested in place without checkout mutation** (`(3040)`, technical; auto-confirmed): the `ops-runner` assignment names the pinned SHA; the runner runs the declared contract only when the checkout it runs in has `git rev-parse HEAD` equal to that SHA and no tracked modifications, re-checks both after the run, and reports the tested SHA. A mismatch before or after → suite `not-run`. The runner never checks out, resets, or commits; cleanup of command outputs follows the project's declared contract. A project whose declared contract itself targets an arbitrary SHA (for example a remote runner) satisfies the rule by proving the tested SHA in its output. In-place over acquiring a pooled worktree or detaching the current checkout - pooled acquisition needs a project profile the shipped surface cannot assume, and detaching mutates the lead's checkout.
  - **One-line key, runner-side proof** (`(3050)`, technical; auto-confirmed): the `(3046)` `targets: head-only | any-sha` key is dropped with the `_review.local.md` section; the handler always passes the pinned SHA to the runner, and the runner's `(3040)` proof decides `passed`/`failed` vs `not-run`. Over a second policy key - the owner-confirmed format is one line, and the `(3040)` proof rule already distinguishes in-place-only from SHA-targeting contracts.
  - **Every clearing stamp needs a passing suite at its own end SHA** (`(3041)`, technical; auto-confirmed): a retry with an extended head runs the suite again at the new head; a prior suite pass is reused only when the pinned head SHA is identical. Cleared-prefix bisection launches a suite run at `<cut>` in parallel with the fresh prefix reviewers; if that run fails or is `not-run`, the prefix does not clear (`eligible cut: none`, only the full range is stamped `block`). Over stamping a prefix on the head's suite result - a head pass does not prove the earlier tree passes. With an in-place contract the cut run is `not-run` by design.
  - **Dispatch precondition and grading** (`(3046)`, technical; auto-confirmed; review-raised; source/`targets:` parts superseded by `(3049)`/`(3050)`):
    - Caller side (`review-section.md`): when `AGENTS.md` declares a non-`none` `full-suite:`, the lead commits or finishes tracked edits before dispatching a range review, sets the range head to the review-track checkout's `git rev-parse HEAD` (an older explicit head would always prove `not-run`), and makes no review-track commit until the handler reports.
    - A reproducible suite failure is graded as a Critical finding with its own finding ID (no path), so the existing `fix` → `block` stamp, block-ticket `ref` check, and bisection rules apply unchanged (a pathless finding yields no prefix). A failing suite at a stamp's end SHA is never demoted as baseline-only, since that SHA's tree is what the stamp clears.
    - Flakes: when the runner's single labelled rerun (ops-runner floor) fails then passes, the suite counts as `passed` and the handler adds a `minor` follow-up naming the flaky test; failing both runs is a reproducible failure.
    - For the head suite only: execution failure, timeout, refusal, or `not-run` → `status: blocked` with no clearing stamp; when the full range already earns a valid non-clearing `block` (from reviewer Critical/Important findings with a block-ticket `ref`), that `block` stamp is still written.
  - Report: `suite: passed <sha> | failed <sha> <summary> | not-run <sha> <reason> | none`, one line per SHA tested or skipped (head, and `<cut>` when bisection ran); the lead relays it with the findings.
  - Rejected: running the full suite serially before or after `review-handler` (adds full wall-clock wait); running it outside `review-handler` (lets `review-handler` stamp `pass` while the suite fails); a `## Full Suite` section in `ai-docs/_review.local.md` (`(3048)=a`, reasons above).
- **Bootstrap template carries the optional key** (`(3051)`, technical; auto-confirmed):
  - `agents-plugin-wsflow/skills/lead-bootstrap/AGENTS.template.md` gains an optional, comment-only `### Review Policy` section under `## Workflow`, right after `### Binding Anchor`, in that section's shape: an HTML comment naming this section's single `text` fence as the one home for every review-policy key (`review-track`, `release-boundary`, `rendezvous-backend`, `full-suite`; a second `### Review Policy` section would be shadowed by the first, `agents_config.go:27`), with an indented example `full-suite: <command or manual path | none>` out of column 0, saying the range review sweep runs it in parallel with its reviewers and clears a range only when it passes, absent or `none` runs no suite, and the section body stays empty until the project declares a value.
  - Bump the tag to `<!-- Template Version: v0053 -->` with migration item `v0053`: add the optional `### Review Policy` comment section when absent; when the project already has a `### Review Policy` section, keep its values and add only the `full-suite:` comment; never fill in a value. Over an unversioned template edit - existing downstream projects pick up new template sections only through the upgrade checklist, matching the bump convention of `cb7e889f91` (v0051) and `90aea84b8e` (v0052).
  - Apply `v0053` to this repo's `AGENTS.md` in the same change (tag `v0052` → `v0053`), as `cb7e889f91` and `90aea84b8e` did.
  - No Go parser change (`(3053)`, technical; auto-confirmed): `wsreview.ParseAgentsReviewPolicy` (`agents_config.go#L80`) keeps its three fields; `full-suite:` is read only by `review-handler`. Over adding a Go field - no Go consumer exists, and a field with no reader is dead surface. A template test pins that the scaffold declares no column-0 `full-suite:` (same reason as `TestBootstrapTemplateDeclaresNoBindingAnchor`).
- **This repo declares `full-suite: ai-docs/manuals/testing.md`** (`(3052)`, technical; auto-confirmed): add the line to `AGENTS.md` `### Review Policy`'s `text` fence with one prose sentence that sweeps run that manual's full suite in parallel with reviewers, and add one sentence to `testing.md` `## Commands and lanes` naming the review-sweep full suite: the two prep steps, then `env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify` from `agents-plugin-tool/` (timing lanes and the Windows vet stay opt-in). Over omitting it - this repo's workers are the ones moving full-repo runs out of handoffs (Background 3), so the sweep checkpoint must exist here; CI (`.github/workflows/ws-mcp-ci.yml`) stays the cross-OS gate. The value is repo-local dogfood text and never enters shipped files.
- **Compatibility tier: T0 transparent** (technical verdict; auto-confirmed under `pref.ticket-settlement-autonomy`):
  - **Old caller → new binary:** `playbook.render` continues accepting explicit non-blank `context.plan_stem`, allocating `.plans/*.md` (`playbook_tools.go:112`), and returning `plan-path:` (`server_dispatch_tickets_playbook.go:634`); `delegate-implementer/delegate-implementer.md#L18-L24` keeps conditional plan handling.
  - **Skill/playbook skew:** none for the changed prose - every edited file under `agents-plugin-wsflow/rsrc/` is daemon-served (`release-compatibility.md:24`), so text and binary ship together (`(3048)=a`).
  - **Downstream config:** `full-suite:` is optional and defaults to `none`, so projects without it review exactly as before; the `v0053` bump only surfaces the normal stale-template upgrade prompt.
  - **Stored artifacts:** Existing `.plans/*.md` files remain readable and untouched; no persisted store or Go-parsed config schema changes.

## Constraints

- **Downstream-first shipped boundary (`AGENTS.md` Rules 4 & 5):** No shipped file under `agents-plugin-wsflow/` or non-test Go string literal may hardcode this repository's commands, paths, or `devenv`/`werkschaft` specifics. The full suite is sourced solely from the project's `AGENTS.md` `### Review Policy` `full-suite:` key (`ai-docs/manuals/shipped-surface-boundary.md:42`–`:48`). `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` must pass cleanly.
- **Untouched files:** `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md` and `agents-plugin-wsflow/rsrc/review-config/review-config.md` receive no edits.
- **Preserved `agent.spawn_playbook` exclusions:** Do NOT weaken the `role: sublead` exclusion (`agent_playbook.go:192`), the `whiteboard.explore` exclusion (`agent_playbook.go:179`), or the size check when neither request nor frontmatter supplies a size (`agents-plugin-tool/internal/mcp/agent_playbook.go#L115-L125`, `#L195-L202`).
- **Shared files with `261211-feat-generic-ship-sublead-and-repo-ship-split` (`ready/`):** both edit `test_skill_dispatch_contracts.py` and `playbook_render_plan_test.go` (that ticket pins no plan reservation for `ship-handler`). Contracts do not conflict; whichever lands second reconciles those files and regenerates the manifest and goldens.
- **Reviewer rigor preserved:** Keep all four sweep reviewers (`correctness`, `fit`, `test`, `performance`) read-only and unchanged in depth; the parallel `ops-runner` suite supplements coverage rather than weakening review checks.
- **Compact prose:** shipped text states the latest contract only; no legacy-daemon or version-skew branches (`(3048)=a`).
- **Schema, golden, and manifest regeneration:** Update `toolsot/12_workflow_playbook.d.ts`, `toolsot/19_agent.d.ts`, regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/harness-wording/*.golden`, `agents-plugin-wsflow/rsrc/manifest.json`, and embedded assets per `ai-docs/manuals/wsflow-mirroring.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 5f91ff5501 (2026-12-09, commit): "Use three crypto/rand bytes as six lowercase hex characters for absent or blank stems; preserve explicit stems verbatim." — bearing: constrains (explicit stems); absent/blank random default superseded by `(3037)=a`, see `(3043)`
- 55ed0ff34d (2026-12-09, commit): "Leave both worker-supervisor playbooks untouched." — bearing: context (commit-scoped; `worker-supervisor-alert`/`-triage` are outside this ticket)
- 261211-feat-generic-ship-sublead-and-repo-ship-split (2026-12-11, commit): "Owner confirmed (3038)=a to split wsflow-verification-tempo into two independent actionable tickets." — bearing: supports
- 94ec6499c5 (2026-10-28, commit): "Plan allocation happens after renderPlaybookBody succeeds and the plan is removed if the prompt cannot be allocated or written" — bearing: constrains (explicit `plan_stem` path); default write-once plan brief superseded by `(3037)=a`, see `(3044)`
- 7b19c4d275 (2026-09-10, commit): "Both optional sections now ship as a comment only ... An unfilled section therefore parses as undeclared" — bearing: constrains (`(3051)` template scaffold shape)
- cb7e889f91, 90aea84b8e (commits): template-semantic changes bump the Template Version with a migration item and migrate this repo's `AGENTS.md` in the same change — bearing: constrains (`(3051)`)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names Go render/spawn code, shipped playbooks, bootstrap template, repo AGENTS.md, manifests, goldens and tests. |
| scope.surface | cross-module | MCP render/spawn behavior, shipped delegation/review orchestration and the bootstrap template interact. |
| scope.new_public_symbol | no | Existing renderPlanStem and agent.spawn_playbook change; no new exported symbol is planned. |
| scope.new_type_contract | yes | AGENTS.md `full-suite:` policy key, template v0053 migration item and handler `suite:` report line define an orchestration contract. |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/playbook_render_plan_test.go, agent_playbook_test.go and bootstrap_template_anchor_test.go; agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py. |
| complexity.reuse_points | confirmed | playbook_tools.go#L151-L172; agent_playbook.go#L191-L202; wsagent/compaction.go#L234-L248; review-handler parallel reviewers; bootstrap_template_anchor_test.go scaffold check. |
| complexity.side_effect_risk | high | Review gains a write-authorized runner and gates ledger clearing on command results. |
| risk.correctness | high | Suite evidence must cover the pinned reviewed head and any clearing prefix. |
| risk.fit | high | Hosted and native launches, explicit plan_stem callers and an optional AGENTS.md suite key must coexist. |
| risk.test | high | Plan defaults, prompt retention, template scaffold parsing and concurrent suite failures require coverage. |
| risk.security_or_contract | high | Write-authorized test execution and clearing ledger authority cross existing reviewer boundaries. |

## Phases

### Phase 1: Inline delegate-implementer spawn, unified worker verification rules, and parallel sweep suite hook

Implement the `renderPlanStem` default change in Go, update canonical `wsflow` playbooks, the bootstrap template and tool docs, regenerate manifests/goldens, and update/add Go and Python test coverage.

1. **Go `playbook.render` & `agent.spawn_playbook` (`agents-plugin-tool/internal/mcp/`):**
   - Update `renderPlanStem` (`agents-plugin-tool/internal/mcp/playbook_tools.go#L151-L172`) so top-level `delegate-implementer` (default and `:design`) reserves a `.plans/*.md` file and emits `plan-path:` ONLY when `context.plan_stem` is explicitly provided and non-blank (after trimming). Omitted or whitespace-only `plan_stem` returns `""` (no plan reserved); update its doc comment (`#L145-L150`) to match.
   - Verify `agent_playbook.go:191`–`:192` now allows `ws/agent.spawn_playbook(playbook: "delegate-implementer[:design]:<size>", ...)` for both top-level leads and delegating workers while continuing to reject `role: sublead`, `whiteboard.explore`, and requests lacking both an explicit size and a frontmatter default (agent_playbook.go#L195-L202; delegate-implementer declares tier: medium).
   - Update authoritative tool docstrings in `agents-plugin-tool/internal/mcp/toolsot/12_workflow_playbook.d.ts` and `19_agent.d.ts` to reflect optional `plan_stem` and `delegate-implementer` support in `agent.spawn_playbook`, then regenerate `tools_generated.go` and `testdata/tools_golden.json`.
2. **Shipped delegation & verification playbooks (`agents-plugin-wsflow/rsrc/`):**
   - `delegate-section.md`: replace lines 16–17 with the single bullet quoted under the `(3048)=a` decision.
   - `lead-mockup/lead-mockup.md`: replace the `live-prototype` bullet (lines 66–78) with the text quoted under the `(3048)=a` decision.
   - `delegate-implementer/delegate-implementer.md` & `impl-playbook.md`: replace the verification run instruction with the three quoted rules (`Iterate narrow`, `Verify touched scope once before handoff`, `Keep tests independently runnable`), keeping the retained sentences listed in that decision. In `delegate-implementer.md` `## Commit`, record the assignment's governing constraints, why the approach was chosen, and alternatives rejected in `## AI Context`; `## Plan` stays gated on an explicit `plan-path:` line.
   - `ticket-worker-elevated/ticket-worker-elevated.md`: ensure elevated worker leaf implementer wording (`:49`–`:52`) stays consistent with the inline default.
3. **Parallel full-suite review sweep hook (`agents-plugin-wsflow/rsrc/`):**
   - `review-handler/review-handler.md`: for a range, read `full-suite:` from `### Review Policy` in `git show <pinned head>:AGENTS.md` (`(3049)`); when present and not `none`, launch an `ops-runner` child (`authority: "workdir-write"`) concurrently with the four read-only reviewers, passing the pinned SHA and the `(3040)` in-place proof rule; when absent or `none`, launch nothing and report `suite: none`. The runner at `<cut>` uses the head's declaration. Wait for all five terminal results; forbid `outcome: clear` and `pass` / `concern` stamps unless mandatory reviewer coverage is complete and the suite passed at that stamp's end SHA; grade a reproducible failure as a pathless Critical finding (never demoted as baseline-only; fail-then-pass rerun → `passed` plus a `minor` flake follow-up) and execution failure/timeout/refusal/`not-run` at head as `status: blocked` (still writing an earned `block`) per `(3046)`; apply `(3041)` to retries and to cleared-prefix bisection (runner at `<cut>` alongside the fresh prefix reviewers). Add the `suite:` line to `## Report`.
   - `review-section.md`: add the `(3046)` caller precondition (non-`none` `full-suite:` → commit tracked edits before dispatching a range review; range head = checked-out review-track HEAD; no review-track commit until the handler reports) and relay the handler's `suite:` line. No task-block field and no clearing-stamp guard.
4. **Bootstrap template and repo policy:**
   - `agents-plugin-wsflow/skills/lead-bootstrap/AGENTS.template.md`: add the comment-only `### Review Policy` section after `### Binding Anchor`, the `v0053` migration item, and bump the tag to `v0053` (`(3051)`).
   - Repo `AGENTS.md`: bump `<!-- Template Version: v0052 -->` to `v0053`, and add `full-suite: ai-docs/manuals/testing.md` to the `### Review Policy` fence with its one-sentence explanation; add the full-suite sentence to `ai-docs/manuals/testing.md` `## Commands and lanes` (`(3052)`).
5. **Manifest regeneration, goldens, and tests:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json`, embedded assets, `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/harness-wording/*.golden` per `ai-docs/manuals/wsflow-mirroring.md`.
   - Update existing tests pinned to mandatory plan reservation:
     - `agents-plugin-tool/internal/mcp/playbook_render_plan_test.go` (omitted & blank `plan_stem` reserve no plan; explicit `plan_stem` still allocates plan, emits `plan-path:`, and cleans up on render error)
     - `agents-plugin-tool/internal/mcp/playbook_colon_spec_test.go` (`delegate-implementer:design:<size>` omitted vs explicit `plan_stem`, inline spawn)
     - `agents-plugin-tool/internal/mcp/agent_playbook_test.go` (`delegate-implementer[:design]:<size>` succeeds via `agent.spawn_playbook` in default and acquired worktrees; `role: sublead` and `whiteboard.explore` remain rejected)
     - `agents-plugin-tool/internal/mcp/playbook_golden_test.go`, `playbook_render_surface_test.go`, `playbook_audit_rules_test.go`, `playbook_pi_mcp_only_test.go`, `playbook_hosted_worker_test.go`
     - `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py` & `agents-plugin-wsflow/tests/fixtures/lead_delegate_contract.json` (allow inline `delegate-implementer` Bundled launch; verify the `AGENTS.md` `full-suite:` read at the pinned head, parallel `ops-runner` contract, pinned-SHA in-place rule, per-SHA prefix/retry rule, suite-failure grading, the `suite:` report line, the caller precondition, the three verification rules in both playbooks, and the implementer `## AI Context` constraint record; assert `review-config.md` carries no full-suite text)
     - `agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` (confirm zero repo-specific leaks, including the template's `### Review Policy` comment).
   - Add to `agents-plugin-tool/internal/mcp/bootstrap_template_anchor_test.go`: the shipped template (as shipped and fresh-mode stripped) has no column-0 `full-suite:` line, and `wsreview.ParseAgentsReviewPolicy` on it returns the defaults.
   - Add regression test coverage for oversized (>16 KiB) inline prompt launch vs 16 KiB `Record.InitialPrompt` recovery retention (`agents-plugin-tool/internal/wsagent/`).
   - Verification:
     - `pytest agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py agents-plugin-wsflow/tests/test_shipped_surfaces_downstream_neutral.py` passes.
     - `go test -race ./internal/wsrsrc/... ./internal/wspackage/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsi18n/... ./internal/wsbootstrap/...` passes (iterate narrow during edits, run touched packages once before handoff).
     - `ws/tickets.verify` and `ai-docs/manuals/wsflow-mirroring.md` manifest/asset checks pass cleanly.

### Result (11d1135f55) - 2026-12-11

Landed `f88735b4de..11d1135f55` (`64b2198f1e`, `88721d6eaf`, `e44ede94bb`, `aadf857d73`, `11d1135f55`).

- **Go:** `renderPlanStem` reserves a plan and emits `plan-path:` only for a top-level lead with an explicit non-blank `context.plan_stem` (verbatim); the random default stem (`randomPlanSuffix`, `defaultPlanStem`) is removed. `agent.spawn_playbook` drops the now-dead plan check and refuses only `role: sublead` (message `is a sublead; use playbook.render then agent.spawn`); the `whiteboard.explore` and size refusals are unchanged. `toolsot` render/spawn_playbook docs, `tools_generated.go`, `tools_golden.json`, and `testdata/return-shapes/baseline.json` were regenerated.
- **Shipped prose:** `delegate-section.md` and `lead-mockup.md` use the exact inline **Bundled launch** bullets. `delegate-implementer.md` and `impl-playbook.md` carry the three verification rules. The implementer's `## AI Context` records governing constraints, why the approach was chosen, and rejected alternatives. `ticket-worker-elevated.md` needed no edit.
- **Range suite hook:** `review-handler.md` reads `full-suite:` at the pinned head and launches a concurrent `workdir-write` `ops-runner`. The runner proves the pinned SHA in place, and every clearing stamp requires a passing suite at its own end SHA (retry and `<cut>`). A reproducible failure is graded as a pathless Critical, a flake gets a `minor` follow-up, and a head `not-run` is `blocked`. `## Report` gains the `suite:` line. `review-section.md` adds the caller precondition and relays `suite:`.
- **Template and repo policy:** `AGENTS.template.md` v0053 gains the comment-only `### Review Policy` section and its migration item. The repo `AGENTS.md` (v0053) declares `full-suite: ai-docs/manuals/testing.md`, and `testing.md` names the review-sweep suite.
- **Tests:** plan-stem tests cover omitted, blank, and explicit stems; inline `delegate-implementer[:design]` launches are tested for leads and workers. `TestWorkerOversizedInlinePromptPreservedAtLaunch` checks that the full >16 KiB launch goes through while `InitialPrompt` keeps a UTF-8-safe prefix. The bootstrap scaffold test checks for no column-0 `full-suite:` and default `ParseAgentsReviewPolicy`. The Python dispatch contracts cover every new rule and confirm `review-config.md` has no suite text.

Verification:

- `python3 -m unittest discover agents-plugin-wsflow/tests`: 225 OK, 3 skipped.
- `generate-package-assets.py --check`: OK.
- `go build ./...` and `go vet` (`mcp`, `wsagent`, `wsreview`): OK.
- `go test -race`:
  - `wsrsrc`, `wspackage`, `wsi18n`, `wsbootstrap`, `wsreview`: OK.
  - `wsagent` (standalone rerun): OK.
  - `mcp/toolgen`: OK.
  - `internal/mcp` (`-timeout 40m`): FAIL, only on three pre-existing, environment-dependent tests outside this diff (`TestScopedFileToolsLeaveExternalHardLinkUnchanged` and `TestModelFileToolsKeepDaemonStateReadOnly`, which pass with an empty `HOME`, and `TestWerkReadOnlyWorkerResolvesGitFromHelloEnv/hello_env_without_PATH`). No data races; 0 warnings.
- Lite review (`code-review-lite` plus `code-review-performance:medium`): clean.

Decisions:

- `tests/fixtures/lead_delegate_contract.json` is read by no test, so it was left untouched.
- `review-section.md` keeps "ranges need no branch checkout" beside the suite precondition.
- The dead `renderPlanStem(nil)` call in `agent_playbook.go` was removed rather than kept as a defensive check.
