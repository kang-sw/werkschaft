---
title: "리뷰 워크플로 2단계 개편 — 대응 수준·루트 논의·4종 체크리스트 재분배 및 사전 영수증 기반 통합 스윕"
related:
  261212-feat-lead-hotfix-mode-and-reconciliation: preserve mandatory hotfix exit code-review coverage; no landing prerequisite
  261214-chore-mcp-schema-diet-git-worktree-notes-mailbox: reconcile additive merge schema within existing byte caps in either landing order
  261215-feat-review-watermark-lines-default-30000: v0.55.9 raises shipped review.watermark_lines to 30000 while deferring this 2-phase review workflow overhaul to post-v0.55.9
  261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks: sibling post-v0.55.9 ticket retiring the broader Go/Python verbatim prose-pin locks outside Phase 1's 11 implement_todos_test.go assertions plus two range/tier pins
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ccc74f37ae4dba4b
sage-review-completeness-reviewed: ccc74f37ae4dba4b
completed: 2026-12-16
---

# Overhaul Review Workflow in Two Phases: Worker-Lead Scope and Envelope Escalation, 4-Lens Checklist Rebalance, and Pre-Review Receipt Integration Sweeps

## Background

Four recurring friction points surfaced across pre-merge and post-merge reviews:

1. **Multi-round synthetic edge-case repair loops (observed 2026-12-15):** Workers treated theoretical or stacked multi-precondition findings far beyond the surrounding codebase's resilience bar as mandatory fixes, lacked a clean path to decline factually false premises without triggering `[won't fix]` or Round 2 re-opening, and had no uniform worker-to-lead escalation path for spec/resilience boundary calls across pre-merge and merge-sweep flows.
2. **Unscoped pre-merge review allocation:** Workers did not consistently query the lead with compact diff/verification context to select `skip`, `lite`, or `full` review scope before spawning reviewers.
3. **4-lens checklist drift and missing gate partition tags:** `agents-plugin-wsflow/rsrc/code-reviewer.md:33-35` lacked explicit partition ownership tags on Gates 1–3, `code-review-correctness.md` carried unrecorded behavior changes and error-path resource retention while sweeping security broadly instead of diff-triggered, concurrency correctness vs. cost boundaries were split implicitly, and `code-review-fit.md` lacked post-change call-site consistency checks.
4. **Redundant post-merge range sweeps:** Range reviews re-ran all four `:large` lenses over clean-forward commits that had already passed lead-approved pre-merge review, instead of routing code lenses from pre-merge receipts and clean-forward ancestry while isolating cross-unit collisions to a dedicated integration reviewer and keeping declared `full-suite:` runs independent and mandatory.

The v0.55.9 release cut separately raises `review.watermark_lines` from `5000` to `30000` (`261215-feat-review-watermark-lines-default-30000`) and defers this two-phase overhaul to the post-v0.55.9 backlog.

## Decisions

- `(4739)=a`: Overhaul the pre-merge and post-merge review workflow in the post-v0.55.9 backlog (kept separate from v0.55.9's `261215-feat-review-watermark-lines-default-30000`).
- `(4774)=a`: Workers verify Critical and Important findings against the code and stated contract before fixing; decline factually false premises under `unresolved:` with `file:line` evidence (never `[won't fix]`), and pass declined items to Round 2 so it verifies rather than re-opens them.
- `(4777)=a` (refined by `(4900)=a`): Adopt the worker-to-lead `review-scope` query (`skip|lite|full`, compact summary + `<base>..<head>` + `diff --stat` + verification + `proposed` + 1-line reason) when `review_phase == "full"` (unless the task pins scope); the lead decides without asking the user, biasing `full` on risk/contract/ambiguity and `skip` only on verified trivial/doc edits. The builtin default `lite` runs fixed one-pass `lite` directly.
- `(4900)=a` (Owner confirmed 2026-12-15): Downstream default `lite` stays fixed one-pass (zero query/escalation). Keep `review_phase` builtin default at `lite` (`agents-plugin-tool/internal/mcp/server_config.go:39`, `agents-plugin-tool/internal/wsconfig/scope.go:108-115,414-417`, `implement_resolver.go:716-723`, value pins `prompt_override_test.go:1249` and `config_manifest_test.go:505`), and gate the worker->lead `review-scope` query strictly to `review_phase == "full"` (automatic full with no pinned override; partitioned allocation alone does not establish eligibility). Under builtin `lite`, workers execute one-pass `lite` directly without querying or escalating to `full`; under `off`, no reviewer runs.
  - `Rejected:` (b) querying on `lite` with `lite` bias (adds an extra worker-pause round-trip to every downstream merge); (c) querying with `full` bias on downstream `lite` default (drifts downstream projects into unexpected 4x `:large` reviews).
- `(4778)=a` (refined by (4907)/(4908); the routing cases below apply only after mandatory coverage and internal-document exclusion checks): Redesign Phase 2 range sweeps so merges record a lead-approved `Pre-Review:` receipt, and range reviews route code lenses from receipts and clean-forward ancestry (`merge-base M^1 M^2 == M^1`):
  - All units receipted and clean-forward → skip code review (`omitted: clean-forward Pre-Review receipts`).
  - Concurrent receipted merges → run `code-review-integration:large` only (27-line cross-unit merge and semantic-collision reviewer).
  - Any remaining unreceipted code-bearing unit → fall back to the 4 `:large` lenses on unreceipted units (`+ code-review-integration:large` if concurrent merges exist).
  - Declared `full-suite:` remains independent and mandatory.
- `(4779)=ok`: Adopt the compressed telegraphic playbook prose style (~50% reduction vs v1, minimal lead manual footprint).
- `(4780)=a`: Rebalance the 4-reviewer checklists and add shared Gate 1–3 partition tagging (no 5th reviewer in Phase 1, no tier changes):
  - Append partition tags AFTER byte-identical Gate 1–3 headings in `agents-plugin-wsflow/rsrc/code-reviewer.md:33-35` (`[Correctness; Performance when the change alters lifecycle or export]`, `[Correctness]`, `[Test; Correctness when the unverified behavior is a stateful transition]`), keeping `assigned partition` at `:26` and Gate 1 count `== 1`.
  - Move correctness #6 (unrecorded behavior change) → `code-review-test.md` #4.
  - Move error-path resource retention from correctness #2 → `code-review-performance.md` #4 with an explicit carve-out in `code-review-performance.md:51` (preserving the `:53-55` startup-hydration/historical-residency Out-of-scope exception verbatim).
  - Split concurrency explicitly between `code-review-correctness.md` #5 (deadlock, lost update, torn read) and `code-review-performance.md` #5 (lock hold time, contention, throughput).
  - Add post-change call-site surface/pattern/naming consistency as item #5 in `code-review-fit.md` (keeping `tier-parent: critique:*` untouched per `(2060)=c`, `1bb17db202`).
  - Narrow `code-review-correctness.md` #4 security surface to diff-triggered only (`introduced or worsened by this diff`).
- `(4781)=a`: Enforce a product-spec / surrounding-code resilience envelope and uniform pre-merge + merge-sweep worker↔lead boundary escalation:
  - Keep `Critical` untouched (never downgrade demonstrated data loss, crash, compatibility break, or security breach).
  - Calibrate `Important` in `agents-plugin-wsflow/rsrc/code-reviewer.md:37-45` against the stated spec or the surrounding codebase's demonstrated resilience bar (state assumed scale and preconditions; cap stacked synthetic preconditions far beyond surrounding code, unmeasured theoretical scale bounds, and zero-bug test-only coverage gaps at `Minor` unless guarding a Critical security or data-loss invariant).
  - Lock `Retry:` Round 2+ in `agents-plugin-wsflow/rsrc/code-reviewer.md:47-52` (preserving the 2-mode `78f9f0bd65` structure and `git merge-base --is-ancestor` check) strictly to prior finding closure, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff.
  - Apply uniform worker/handler finding disposition across BOTH pre-merge (`impl-playbook.md`, `delegate-implementer.md`, `worker-stop-protocol.md`, `session_state.go`) AND merge-sweep (`review-handler.md` `## Grading`): fix clear in-envelope findings, decline factually false premises with `file:line`, and escalate `"should this product handle this load or edge case?"` boundary calls to the lead with surrounding-code context (**ZERO new Q&A rules added to the lead/root manual**).
  - Soften ONLY the 1 existing autonomous-repair compulsion sentence in `agents-plugin-wsflow/rsrc/review-section.md:36,44` to bounded in-envelope repairs capped at 1 autonomous round (record/escalate remainder instead of looping).
- `(4785)=ok`: Confirm Prose v3.1, including retiring the 11 brittle verbatim-prose assertions and substring `"fit"` check in `agents-plugin-tool/internal/mcp/implement_todos_test.go:148,166-172,407-410` during Phase 1 (replacing them with behavioral and structural assertions: review mode branching, exact reviewer role names such as `code-review-fit`, single-pass vs. 2-round policy, and key protocol tokens such as `review-scope`, `unresolved:`, and `blocked / retry`) so `agents-plugin-tool/internal/mcp/session_state.go:503-505` uses the clean, non-redundant compressed clauses from Prose v3.1.
- `(4787)=ok`: Placement & status — standalone 2-phase `feat` ticket `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` in `todo/` for the post-v0.55.9 queue (citing the v0.55.9 cut directive & `(4785)=ok`).
- `(4788)=ok`: Compatibility tier **T0 transparent** across both phases — Phase 1 modifies only bundled playbooks, `session_state.go` review todo text, generated assets/goldens, and Go tests (no wire/MCP/store shape change); Phase 2 adds an optional `pre_review` argument to `ws/git.merge`, an optional `Pre-Review:` Git commit trailer, and the `code-review-integration` playbook (old binaries ignore unknown trailers and omit `pre_review` without error; verify exact writer/reader source lines in `agents-plugin-tool/internal/mcp/git_merge.go` and `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go` during Phase 2 promotion/implementation).
- `(4789)=ok`: Supersede prior 2026-12-09 slimming verbatim pins (`ai-docs/.plans/2026-12/09-1704-playbook-diet-review-audit.md:145,146,148` checklist verbatim freezes) per `(4780)=a`, while explicitly preserving `agents-plugin-wsflow/rsrc/code-review-performance/code-review-performance.md:53-55` startup-hydration/historical-residency Out-of-scope exception verbatim and keeping `code-review-fit` `tier-parent: critique:*` untouched per Owner `(2060)=c` (`1bb17db202`).
- `(4790)=ok`: Keep `agents-plugin-wsflow/rsrc/code-review-lite/code-review-lite.md` checklist labels untouched (including standing `**Security surface**` and merged `**Coverage & unrecorded behavior change**`) while narrowing security to diff-triggered in `code-review-correctness.md` only — `code-review-lite` is a single-pass wrapper for bounded diffs where a standing security check is appropriate, and leaving it untouched avoids colliding with `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-615` before `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks` retires verbatim prose pins.
  - *Rejected:* Mirroring the diff-triggered security wording change into `code-review-lite.md` (loses the standing security check on bounded single-pass diffs and collides with existing verbatim Lite checklist tests prior to Ticket 2).
- `(4791)=ok`: Carry Phase 2's pre-merge review receipt as a standard Git commit trailer (`Pre-Review: full|lite|skip`, emitted by `ws/git.merge` when `pre_review` is supplied) — pure T0 (zero new on-disk store shape), automatically travels with commits across forks/worktrees/cherry-picks, and `review-handler` inspects it directly via `git log --first-parent`.
  - *Rejected:* Storing pre-merge review receipts in a separate sidecar store or a new review-ledger column (introduces new on-disk store shape and requires cross-worktree/fork synchronization instead of traveling natively on commits).


- (4902) Auto-confirmed technical (populator gap): Migrate the two affected prose pins in test_review_watermark_contracts.py:73,94 alongside Phase 1 item 2, preserving watermark claim/repair/stamp behavior assertions. Rejected: retain obsolete wording merely to satisfy prose substrings; it would undermine the confirmed in-envelope, one-round repair contract (4781).
- (4903) Auto-confirmed technical (populator gap): For delegate-implementer, honor explicit assignment review scope first; otherwise resolve effective project review_phase through config.get before review dispatch (builtin lite when unset). Rejected: infer full or require route.resolve_implement; delegates do not run that route and must preserve (4900)'s direct one-pass lite default. Config lookup is not a review-scope query to the lead.
- (4904) Auto-confirmed announced (populator gap): Correct the historical count of prose pins from 6 to 11 (7 at implement_todos_test.go:166-172 and 4 at :407-410), plus the two affected range/tier pins at :442,:448, without changing (4785)'s approved replacement behavior. Citation: (4785)=ok authorizes retiring brittle prose assertions touched by Prose v3.1; current source contains those 11 strings and two further affected pins.
- (4905) Auto-confirmed technical (populator gap): Append Pre-Review after any existing Provenance trailer, preserving both; validate a supplied pre_review enum before acquiring the Git transaction lock or starting merge work. Rejected: replace Trailers or validate after transaction acquisition; additive composition preserves provenance and fail-fast validation avoids needless Git work.

- (4906)=b (Owner confirmed 2026-12-15): Emit Pre-Review: full|lite|skip receipts for lead-run, lead-delegate, and lead-review immediate-sweep repair merges whenever the review outcome is known. Otherwise omit the receipt and retain conservative fallback. Rejected: (a) lead-run only, which needlessly re-reviews other known outcomes.


- (4909) Auto-confirmed technical (design autonomous): Carry effective review_phase and explicit override/query eligibility into todo generation; query only automatic full without pinned scope. Rejected: infer full from partitioned allocation, which can arise under explicit overrides even with lite/off (implement_resolver.go:725-744). On the lead's reply, selected skip/lite replaces unconditional full dispatch and two-round instructions. Test auto full, pinned overrides, direct lite, and off separately; preserve (4900)/(4903).
- (4910) Auto-confirmed technical (design autonomous): Wait for terminal results from every actually dispatched reviewer plus the declared suite runner. Authorized receipt omissions are non-blocking. Rejected: fixed five-result barrier, which is invalid under variable routing. Preserve pinned-head suite verification and clearing-stamp gates; migrate both Python assertions at test_skill_dispatch_contracts.py:373,377.
- (4911) Auto-confirmed technical (design autonomous): For concurrent merge collision context derive both parent sides from their merge base, even when target-side changes predate the sweep base; findings and ledger coverage stay scoped to the pinned range. Rejected: enumerate only first-parent units inside that range, which misses concurrent target-side interactions.
- (4912) Auto-confirmed technical (design autonomous): Accepted dispositions remains the authoritative channel for lead-accepted deferrals, passed alongside Retry evidence to reviewers. Rejected: a second deferral authority embedded in Retry.
- (4913) Auto-confirmed technical (design autonomous): Fund the optional merge enum through schema-prose reductions preserving existing roles and accepted inputs, within current wire/catalog caps in both namespaces and either sibling landing order. Rejected: cap growth or dropping input/role contracts. Related schema-diet ticket records git.merge at 1418/1450 bytes.


- (4907) Owner confirmed 2026-12-16: Explicit mandatory full-coverage review requests ALWAYS supersede Pre-Review receipt-based skipping or narrowing, including emergency hotfix exit reconciliation. Preserve all requested hotfix-commit and integration-change coverage. Citation: 261212-feat-lead-hotfix-mode-and-reconciliation Decisions 3/5 and Phase 2. Rejected: weakening that mandatory coverage through receipt shortcuts.
- (4908) Owner confirmed revised option a, 2026-12-16: Pure internal-document commits touching ONLY ai-docs/ and project review/watermark exclude paths are auto-excluded from code review without requiring a Pre-Review receipt. This includes one-parent linear_docs, ticket housekeeping, and review-ledger commits. This refinement supersedes the proposed four-lens fallback for doc-only linear_docs. Atypical one-parent, unsupported-ancestry, or exceptional commits touching actual non-excluded code or shipped surfaces instead retain conservative four-lens review, plus integration for concurrent merges. Shipped skills, playbooks, templates, tooling and runtime files are code-bearing surfaces, never pure internal docs for this rule. Rationale: git_merge_linear_docs.go restricts linear_docs to ai-docs/; checkpoint.go already excludes ai-docs/ and configured paths from watermark accounting. Rejected: requiring receipts for pure internal-document/excluded-document units, or four-lens fallback on doc-only linear_docs. Explicit requested mandatory coverage remains authoritative (4907).

## Constraints

- **Implementation Conventions (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **Downstream-first & harness-neutral shipped prose (Architecture Rule 4):** All shipped playbook prose (`agents-plugin-wsflow/rsrc/`) and Go-emitted todo strings (`agents-plugin-tool/internal/mcp/session_state.go`) MUST stay strictly downstream-first and harness-neutral (never mention specific harnesses, repository release versions, repository ticket stems, commit hashes, or repo-specific incidents).
- **Zero new Q&A rules in the lead/root manual:** Add no new Q&A rules to lead/root manuals for `(4781)=a`; Phase 1 softens only the existing autonomous-repair compulsion sentence in `agents-plugin-wsflow/rsrc/review-section.md:36,44`.
- **Preserved contracts (`(4789)=ok` and `(4790)=ok`):** Preserve `code-review-performance.md:53-55` startup-hydration/historical-residency Out-of-scope exception verbatim, keep `code-review-fit` `tier-parent: critique:*` untouched, and keep `code-review-lite.md` unchanged.
- **Range routing precedence (4907/4908):** Preserve explicit mandatory full coverage first. Otherwise classify pure internal-document/excluded-document units before receipt or ancestry checks; never classify shipped surfaces as internal docs. Unsupported ancestry involving actual code conservatively uses all four lenses. Declared full-suite is independent even when all code reviewers are omitted. Record authorized internal-document exclusions and receipt omissions distinctly.

- **Delegate configuration (4903):** Explicit assignment review scope wins; otherwise read effective project review_phase via config.get before dispatch, retaining builtin lite when unset. This does not invoke route.resolve_implement or add a lead query for lite.
- **Downstream default stays `lite` (`(4900)=a`):** Neither phase changes the `review_phase` builtin default (`lite` — `agents-plugin-tool/internal/mcp/server_config.go:39`, doc `agents-plugin-tool/internal/wsconfig/scope.go:108-115`), its project-scope registration (`scope.go:414-417`), the unset->`lite` fallback (`implement_resolver.go:716-723`), or the value/scope test pins (`prompt_override_test.go:1249`, `config_manifest_test.go:505`). Phase 1's `review-scope` query fires ONLY when `review_phase` is `full` (automatic full without a pinned override; partitioned allocation alone is insufficient); under builtin `lite`, workers run one-pass `lite` directly without querying or escalating to `full`. Phase 2's `Pre-Review:` trailer is an optional per-merge receipt preserving existing behavior when omitted.
- **Exact regeneration order after modifying `agents-plugin-wsflow/rsrc/` or rendered lead/manual wording:**
  1. `WS_REGEN_MANIFEST=1 go -C agents-plugin-tool test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest` (or `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`)
  2. `python3 agents-plugin-tool/scripts/generate-package-assets.py`
  3. `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go -C agents-plugin-tool test ./internal/mcp -count=1 -run TestHarnessWordingGolden` (whenever rendered lead/workflow-manual wording changes)
- **Go test discipline (`ai-docs/manuals/testing.md`):** Any new or edited Go test must comply with `wstestutil` unified wait criteria and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` with zero new baseline entries.
- **Host-neutral verification execution (`(3909)=a`):** Never hardcode machine-specific remote profile names in commands or notes. Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use `ws/exec.locked` with a configured remote offload profile when present, or omit `profile` for local `ws/exec.locked` when none is configured.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261214-feat-review-workflow-two-cursor-and-cleanup (2026-12-14, commit): "Only immediate sweeps stamp claimed; ordinary and release-gate reviews stamp clearing verdicts only, and lead-ship waits for or resolves open_claims before its gate review." — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Aligned delegate-report.md and worker-stop-protocol.md with the unified mailbox reporting contract (261214-refactor-retire-turn-done-report-contract-and-unify-mail Decision 4038)" — bearing: constrains
- acc414e6cd (2026-12-14, commit): "Extracted a shared implementReviewNoStampClause appended to all four non-stop branches in implementReviewInstruction rather than duplicating the sentence or modifying implementReviewFixClause." — bearing: constrains
- 261211-feat-delegate-inline-spawn-and-verification-tempo (2026-12-11, commit): "the handler reads full-suite only from Review Policy in git show <pinned head>:AGENTS.md." — bearing: constrains
- 7a7f4695e3 (2026-12-13, commit): "Owner (3808)=a and (3811)=a replace procedural immediate-sweep bureaucracy with intent, invariants and consequences; bounded repairs are lead-owned through Delegate without a new approval/ticket ritual" — bearing: constrains
- 261001-feat-review-phase-lite-default (2026-10-01, commit): "code-review-lite copies the correctness and test checklist items verbatim; correctness item 6's trailing pointer to the Test partition was dropped because test integrity is in the same scope here." — bearing: supports
- 261114-bug-ws-delegate-reviewer-render-lacks-trusted-provenance (2026-11-14, Decisions): "When an assignment requires independent review, render reviewer for a single full-scope reviewer, or code-review-correctness, code-review-fit, and code-review-test for the selected partitions." — bearing: supports
- 261215-feat-review-watermark-lines-default-30000 (2026-12-15, Decisions): "Changing review.watermark_merges away from 10 or shipping a broader review-scope / merge-conflict-only sweep redesign inside v0.55.9 — explicitly deferred to post-v0.55.9 by the Owner." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-wsflow/rsrc/*.md (11 existing playbooks plus new code-review-integration), agents-plugin-tool/internal/mcp/{session_state.go,implement_todos_test.go,git_merge.go,server_dispatch_git_worktree.go,toolsot/05_git_worktree.d.ts,tools_generated.go}, wsi18n/tables/*.json, manifest/golden/test files |
| scope.surface | cross-module | agents-plugin-wsflow/rsrc/ shipped playbooks and review dispatch contract, ws/git.merge MCP schema (pre_review), Pre-Review Git trailer, and internal/mcp + internal/wsrsrc + internal/wsi18n |
| scope.new_public_symbol | no | none (Pre-Review is a Git commit trailer, pre_review is an optional argument on existing ws/git.merge, and code-review-integration is a playbook role) |
| scope.new_type_contract | yes | optional pre_review enum ("full", "lite", "skip") on ws/git.merge in toolsot/05_git_worktree.d.ts and Pre-Review Git commit trailer format |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/{implement_todos_test.go,git_merge_test.go,playbook_audit_rules_test.go,playbook_render_surface_test.go,tier_groups_packaged_test.go,tool_golden_test.go}, internal/wsrsrc/tier_roles_test.go, internal/wsi18n/playbook_test.go, agents-plugin-wsflow/tests/{test_skill_dispatch_contracts.py,test_review_watermark_contracts.py} |
| complexity.reuse_points | confirmed | wsgit.CommitOptions.Trailers (internal/wsgit/git_commit.go#L343-L345), code-reviewer.md shared include, and implementReviewInstruction clauses (internal/mcp/session_state.go#L500-L522) |
| complexity.side_effect_risk | moderate | updates 11+ shipped playbooks, routing todo clauses, ws/git.merge schema/goldens, 11 i18n locale tables, and manifest/package assets across two phases under T0 compatibility |
| risk.correctness | high | review-scope gating (review_phase == "full" only), Round 2+ lock semantics, Pre-Review trailer emission across --no-ff and linear_docs merge paths, and clean-forward merge-base M^1 M^2 == M^1 routing |
| risk.fit | moderate | preserves code-review-fit tier-parent critique:*, code-review-performance out-of-scope exception, code-review-lite untouched, and zero new Q&A rules in lead/root manuals |
| risk.test | moderate | 11 verbatim-prose assertions plus #L442,#L448 in implement_todos_test.go, test_review_watermark_contracts.py#L73,#L94, test_skill_dispatch_contracts.py#L363-L443, P-1..P-5 inventory counts, and manifest/tools/harness-wording goldens |
| risk.security_or_contract | moderate | T0 wire/trailer compatibility on ws/git.merge, downstream-neutral shipped prose (Architecture Rule 4), and keeping declared full-suite mandatory when Pre-Review skips code lenses |

## Phases

### Phase 1: Prose v3.1 playbook and routing-todo overhaul, 4-lens checklist rebalance, and brittle test replacement

Apply the confirmed Prose v3.1 updates across worker, delegate, review, and lead playbooks plus `session_state.go`, regenerate manifests/assets/goldens in the required order, and replace the 11 brittle verbatim assertions in `implement_todos_test.go`:

1. **Worker, delegate, stop-protocol, and review-handler finding disposition & `review-scope` query (Prose 1 + Prose 2):**
   - `agents-plugin-wsflow/rsrc/impl-playbook.md` — add a new `## Review` section (the file currently has only `## Verification` and `## Failure Diagnosis & Escalation`) with the two Prose 1 bullets and four-line Prose 2 `review-scope` query:

````markdown
- **Verify before fixing:** Check each Critical/Important finding against the code and stated contract first. Fix valid in-envelope findings; leave factually false premises untouched under `unresolved:` with `file:line` evidence, and pass them to Round 2 so it verifies rather than re-opens.
- **Envelope boundary:** Fix findings clearly warranted by the stated spec or surrounding codebase's resilience bar. When a technically valid finding raises "should this product handle this load or edge case?" beyond what surrounding code clearly settles, escalate it to the lead with surrounding-code context and apply or defer per the lead's answer (record lead-accepted deferrals under `unresolved:`).
````

````markdown
- **Review-scope query:** When `review_phase` is `full` (unless the task pins scope), after edits and verification pass, send the lead a compact `review-scope` query (summary, `branch`, `<base>..<head>`, `diff --stat`, verification, `proposed: skip|lite|full` + 1-line reason; never ask the user) and pause for its reply. Under builtin `lite`, run one-pass `lite` directly without querying; under `off`, skip review:
  - `skip`: no reviewers; log `review skipped by lead (<reason>)` under `omitted:`.
  - `lite`: `code-review-lite` (+ `code-review-performance:medium` on runtime/asset diffs).
  - `full`: `code-review-correctness:large`, `code-review-fit:large`, `code-review-test:large`, `code-review-performance:large` in parallel.
````

   - `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` (`## Review dispatch`) — replace opening line with Prose 2 query/skip guidance and add Prose 1 `Envelope boundary` bullet:

````markdown
Only when the assignment requires review (else skip). Honor explicit assignment review scope first; otherwise read effective project `review_phase` via `config.get` (unset means builtin `lite`). This lookup does not require `route.resolve_implement` or a lead scope query under `lite`. If scope isn't pinned and `review_phase` is `full`, after verification pass send the lead a `review-scope` query (summary, `<base>..<head>`, `diff --stat`, verification, `proposed: skip|lite|full` + reason) and pause for its reply; under builtin `lite`, run one-pass `lite` directly without querying, and under `off`, skip review:
- **Skip:** no reviewers; record `review skipped by lead (<reason>)` under `omitted:`.
````

````markdown
- **Envelope boundary:** Fix valid in-envelope findings; decline factually false premises under `unresolved:` with `file:line` evidence; escalate spec/surrounding-code resilience boundary calls to the lead with surrounding-code context instead of speculating or silently widening scope.
````

   - `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` — add Prose 1 three-line `Envelope boundary` rule and `unresolved:` report shape line:

````markdown
   Envelope boundary: decline factually false premises under `unresolved:` with
   `file:line` evidence; escalate spec/surrounding-code resilience boundary calls
   to the lead with surrounding-code context instead of speculating or widening scope.
````

```text
unresolved: <finding, severity> — <file:line evidence, lead-accepted deferral, or reason>   # when any
```

   - `agents-plugin-wsflow/rsrc/review-handler/review-handler.md` (`## Grading`) — add Prose 1 bullet:

````markdown
- Apply the same stated-spec or surrounding-code resilience bar when promoting an observable defect to Important, and honor lead-accepted deferrals supplied through `Accepted dispositions` (pass them alongside the `Retry:` evidence to reviewers). Surface a genuine envelope boundary call (whether the product spec or surrounding codebase's resilience level requires handling this load or edge case) under `judgment` with surrounding-code context for lead discussion rather than forcing a repair loop.
````

   - Migrate test_review_watermark_contracts.py:73,94 prose pins to structural/behavioral checks for unchanged watermark claim/repair/stamp invariants while accepting the approved in-envelope one-round wording (4902).

2. **Lead `review-scope` decision lines and existing sweep autonomous-repair softening (Prose 2 + Beat 06):**
   - `agents-plugin-wsflow/rsrc/run-section.md`:

````markdown
- **`review-scope`:** Decide `skip`, `lite`, or `full` yourself from context and `diff --stat` without asking the user, and resume the worker (bias `full` on any risk, contract, or ambiguity; `skip` only for verified trivial/doc edits).
````

   - `agents-plugin-wsflow/rsrc/delegate-section.md`:

````markdown
- On `review-scope`, decide `skip`, `lite`, or `full` yourself (bias `full` on risk/ambiguity; `skip` only for verified trivial edits) and reply to the same agent.
````

   - `agents-plugin-wsflow/rsrc/review-section.md` (`:36` `### Immediate sweep` item 3 and `:44` `### Outcome` `*Immediate sweep:*` — zero new lines, soften only the autonomous-repair compulsion sentence):

````markdown
3. **Repair and close:** on findings, own bounded in-envelope repairs autonomously without asking first, capped at one autonomous round (record any deferred out-of-envelope items as followups rather than looping): repair on a normal `impl/<track>/*` branch, run targeted repair-diff re-review over `<repair-base>..<fix-head>` with the prior findings artifact, merge repair commit `M` onto the review track, and close the slice on the review track — stamp `<base>..<M>: pass` if `M`'s first parent is `<orig>` (no intervening review-track commits), else `<base>..<orig>: pass` with `ref: "fix:<M>"` (full 40-hex SHA). Close a blocked slice the same way after its repair merges rather than re-claiming. Escalate design/policy calls, large changes, out-of-envelope spec/resilience calls, or hard failures to the user.
````

````markdown
  - *Immediate sweep:* own bounded in-envelope repairs autonomously per `### Immediate sweep` without asking, capped at one autonomous round; escalate design/policy calls, large changes, out-of-envelope spec/resilience calls, or hard failures.
````

3. **Shared reviewer gate tags, severity envelope calibration, and R2+ scope lock (`agents-plugin-wsflow/rsrc/code-reviewer.md`, Prose 5):**
   - Preserve `assigned partition` at `:26` and keep Gate 1–3 headings byte-identical before each appended partition tag (`:33-35`):

````markdown
- **Gate 1 — contract and shape-change sweep** [Correctness; Performance when the change alters lifecycle or export]: when the diff changes a symbol's signature, type (value ↔ function), lifecycle, or export, verify every repo-wide caller, alias, and non-call property or field read (truthiness and existence checks included). An unchecked reader is a missed regression.
- **Gate 2 — deleted-invariant accounting** [Correctness]: for every removed guard, check, or fallback, name the replacement that preserves its invariant, or confirm the retirement is intentional and regresses nothing. An unaccounted deletion is a finding.
- **Gate 3 — non-vacuous verification** [Test; Correctness when the unverified behavior is a stateful transition]: for stateful or interactive behavior changes, confirm the tests drive real chained transitions and assert non-empty observations; a test that passes on an empty array or a no-op does not cover the change.
````

   - Update `### Severity` (`:37-45`) keeping `Critical` unchanged:

````markdown
| Critical | Material harm such as demonstrated data loss, a compatibility break, or a security breach | Must fix |
| Important | A concrete contract failure or regression risk requiring resolution, measured against the stated spec or the surrounding codebase's demonstrated resilience bar | Must resolve or reject with evidence before clean status |
| Minor | Style, naming, small improvements | Optional |

Each blocking finding names the affected contract, a concrete trigger and consequence, and the candidate change that introduces or worsens it. Report baseline-only defects as follow-ups.

Calibrate Important against the stated spec or the surrounding codebase's actual resilience bar, and state the assumed scale and preconditions. Cap at Minor, unless it guards a Critical security or data-loss invariant: stacked multi-precondition synthetic scenarios far beyond surrounding code, unmeasured theoretical scale bounds, and test-only coverage gaps with no observed runtime defect.
````

   - Update `### Re-review Scope` (`:47-52`), preserving the 2-mode structure and `git merge-base --is-ancestor` check and adding the `Round 2+ lock:` bullet:

````markdown
- **Round 2+ lock:** from the second review onward, restrict to closure of the prior findings, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff. Do not open fresh out-of-envelope or theoretical Important findings on pre-existing code; list them under `Omitted:` instead.
````

4. **4-lens checklist rebalance (Prose 6):**
   - `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md`:

````markdown
## Checklist

1. Logic errors: off-by-one, incorrect conditionals, nil dereference, integer overflow, wrong operator precedence.
2. Error paths: all failure modes handled and errors propagated; resource retention on error paths -> Performance partition.
3. Contract compliance: changed functions satisfy documented invariants and coupling rules.
4. Security surface: injection, XSS, authentication bypass, insecure deserialization, or exposed secrets **introduced or worsened by this diff**; do not run a standing sweep for hardening the surrounding code never had.
5. Edge cases: empty, zero, max, unexpected input shapes, and correctness under concurrency (deadlock, lost update, torn read); lock hold time, contention, and throughput -> Performance partition.

## Out of scope

- Runtime performance, idle burn, scaling regressions, and resource retention on error paths -> Performance partition.
- Conventions, naming, reuse, patterns, and post-change call-site pattern/naming consistency -> Fit partition.
- Assertion validity, test coverage, unrecorded behavior change, and mock integrity -> Test partition.
````

   - `agents-plugin-wsflow/rsrc/code-review-fit/code-review-fit.md` (append #5; keep `tier-parent: critique:*` untouched):

````markdown
5. Post-change surface consistency: once a symbol's signature, type, lifecycle, or export changes, check that renamed or updated call sites follow local naming and pattern conventions.
````

   - `agents-plugin-wsflow/rsrc/code-review-test/code-review-test.md` (replace #4):

````markdown
4. **Coverage** — for a blocking finding, identify the changed contract
   or behavior left unverified, including an unrecorded behavior change
   (the contract changed and no executable record came with it), or the
   specific candidate regression the existing tests would miss.
````

   - `agents-plugin-wsflow/rsrc/code-review-performance/code-review-performance.md` (update #4, #5, and the Correctness exclusion bullet; preserve `:53-55` startup-hydration/historical-residency Out-of-scope exception verbatim):

````markdown
4. **Algorithmic scaling & memory bounds** — `O(N²)` loops, N+1 RPC/queries,
   unbounded caches, arrays, DOM lists, attribute payload duplication, or
   unreleased listeners, timers, handles, and offscreen buffers, including
   resources not released on error or early-return paths; eager startup
   hydration of cold/inactive/historical data, caches that scale with retained
   history rather than the active working set, and missing idle eviction.
5. **I/O, filesystem & concurrency hot paths** — synchronous disk/network I/O
   on interactive paths, per-event or periodic file touches and full-file
   rewrites where delta appends or bounded hot/active working-set caches belong,
   unbounded directory scans, `fsync`/stat storms, and mutexes held across I/O. Distinguish
   redundant hot-path reads from intentional bounded lazy reads on explicit
   historical access or revive. Report concurrency *cost* (lock hold time,
   contention, throughput); concurrency *correctness* (deadlock, lost update,
   torn read) -> Correctness partition.
````

````markdown
- Functional/logic bugs, or security without performance impact -> Correctness
  partition; error-path resource retention and concurrency cost stay here.
````

   - `agents-plugin-wsflow/rsrc/code-review-lite/code-review-lite.md`: leave untouched per `(4790)=ok`.

5. **Routing todo clauses (`agents-plugin-tool/internal/mcp/session_state.go:503-505` + `implementReviewInstruction` leading `review-scope` sentence):**

   - Carry effective review_phase, explicit override state, and query eligibility through the resolver/todo pipeline; do not equate partitioned allocation with full phase. Prepend the query only for automatic full without pinned scope. Explicit overrides win even under lite/off, with no query. Direct lite remains one-pass; unoverridden off dispatches none. After the lead reply, replace the unconditional allocation and round policy with selected skip/lite/full dispatch (4909).

```text
When `review_phase` is `full` (unless the task pins scope), query the lead after verification for `skip | lite | full` (summary, `<base>..<head>`, `diff --stat`, verification, `proposed` + reason): `skip` records reason under `omitted:`; `lite` runs one-pass lite; `full` runs the full allocation. Under builtin `lite`, run one-pass `lite` directly without querying or escalating to `full`; under `off`, no reviewer runs.
```

```text
Fix: Verify each Critical/Important finding against code and stated contract first. Fix valid in-envelope findings yourself (elevated orchestrators may assign bounded repair leaves; no relay-only wrapper), decline factually false premises under `unresolved:` with `file:line` evidence, and escalate spec/surrounding-code resilience boundary calls to the lead with surrounding-code context. Note Minor in summary only.

Rounds: At most two rounds. Round 2 uses a fresh reviewer with Round 1's findings path, declined/deferred items, and repair range <prior-sha>..<head>, locked strictly to prior finding closure, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff. Escalate spec/surrounding-code resilience boundary calls to the lead. An unresolved valid Critical after Round 2 stops the run (`blocked / retry`).

Lite: One pass, no re-review: fix valid in-envelope Critical/Important findings once; an unfixable valid Critical stops (`blocked / retry`). Record unfixed Important, factually false premises (`file:line` evidence), or lead-accepted deferrals under `unresolved:`; escalate spec/surrounding-code resilience boundary calls to the lead rather than widening scope.
```

6. **Retire the 11 verbatim-prose assertions, range/tier verbatim pins, and substring `"fit"` check in `agents-plugin-tool/internal/mcp/implement_todos_test.go#L148,#L166-L172,#L407-L410,#L442,#L448`:**
   - Replace verbatim prose strings in `implementReviewRoundWants()` (`#L166-L172`, 7 strings), the lite review test (`#L407-L410`, 4 strings), and `TestImplementReviewCarriesRangeAndTierCeiling` (`#L442` `"an elevated orchestrator may assign bounded repair leaves"` and `#L448` `"Round 1 findings artifact path"`) with behavioral and structural assertions covering review mode branching (`partitioned:`, `lite`, `single`, `none`), exact unselected/selected reviewer role names (such as `code-review-fit` rather than substring `"fit"` at `#L148`), single-pass vs. two-round policy, and key protocol tokens (`review-scope`, `unresolved:`, `blocked / retry`). Explicitly test automatic full queries, explicit pinned overrides under full/lite/off never query, direct lite is one-pass, and unoverridden off runs no reviewer. Test that returned skip/lite replaces full dispatch and two-round instructions (4909).

7. **Regeneration and Phase 1 verification:**
   - Regenerate in order:
     1. `WS_REGEN_MANIFEST=1 go -C agents-plugin-tool test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`
     2. `python3 agents-plugin-tool/scripts/generate-package-assets.py`
     3. `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go -C agents-plugin-tool test ./internal/mcp -count=1 -run TestHarnessWordingGolden`
   - Verify via host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `go -C agents-plugin-tool test -race ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/mcp/... ./internal/wstestutil/...` (including `TestPlaybookRenderPreEditAuditAndReviewGates` and `TestHarnessWordingGolden` in `./internal/mcp`, plus `TestTestwaitRatchet` at `internal/wstestutil/testwait_guard_test.go#L98` and `TestWindowsTestStaticGuards` at `internal/wstestutil/wstestutil_test.go#L206`)
     - `go -C agents-plugin-tool vet ./...`

### Result (522d2097f8) - 2026-12-16

- Preserved the builtin one-pass lite default. Only automatic full review asks the lead for scope. Normalized policy stays internal to the resolver and installed todo, with mutually exclusive reply options. Updated worker, delegate, lead and four partition instructions, decline evidence, retry limits and immediate-sweep closure checks. Preserved lite, Fit's tier parent and the historical residency exception.
- Migrated route and watermark checks to exercise installed choices and ordering. The existing resolver matrix and route-summary assertions also needed updating to cover the new handoff. A fresh-reader audit prompted clarifications on committed ranges, shared Gate 3, unresolved findings and exact-SHA suite proof.
- Regenerated manifest, package assets and harness wording in order. Local locked asset check and inventory (96 files), Python discovery (251 tests, 5 skipped), Go vet ./... and Go 1.23.12 race tests passed for wsrsrc, wsi18n, wspackage, mcp/... and wstestutil including static guards. The first race run timed out in TestRationaleQueryDoBudgetCancelsLongScan. It passed alone and the complete suite passed with -parallel 4 -timeout 40m. No warnings or race reports.
- Independent Lite and Performance reviews of 85f6432698..522d2097f8 were clean. T0 verified at implement_resolver.go:96-103 and session_state.go:1280-1297. No new wire or store fields.

### Phase 2: Pre-Review receipt trailer, `code-review-integration` reviewer, and clean-forward range-sweep routing

Builds on Phase 1's landed Result per `(4788)=ok` and `(4791)=ok`:

1. **New `code-review-integration` playbook (Prose 3 — 27 lines):**
   - Add `agents-plugin-wsflow/rsrc/code-review-integration/code-review-integration.md` with frontmatter (`kind: render`, `delegates: true`, `role: reviewer`, `tier: large`, `tier-role: code-review-integration`, `tier-parent: review:*`, `includes: [code-reviewer]`, `variables: [RoleModel]`, `description: ...`) and body:

````markdown
# Code Review — Integration Partition

Assigned partition: **Integration** (general reviewer contract below; Gates 1 and 2 apply in full across concurrent units). Review integrated `<base>..<head>` strictly for cross-unit merge and semantic collisions; do **not** re-review isolated single-branch code already carrying a `Pre-Review:` receipt.

## Inputs
1. **Overlapping files:** Enumerate merge units in the pinned first-parent range. For each concurrent merge M, derive both sides from B = merge-base M^1 M^2 and compare B..M^1 with B..M^2, including target-side changes before the sweep base.
2. **Concurrent manifest:** Scan both parent-side histories from B (titles, `## AI Context`, `## Ticket Updates`, and `--stat`) to spot disjoint-path interactions. Parent-side history is collision context only; findings and ledger coverage remain scoped to the pinned <base>..<head>.

## Checklist
1. **Overlapping hunks** — silent overwrites, inverted order, duplicate registrations, or broken per-branch invariants.
2. **Disjoint-path collisions** — mismatched callers/callees, diverged schemas, message/config/route contracts across concurrent units (Gate 1 across range).
3. **Duplicate abstractions** — parallel helpers, workers, types, or endpoints added independently for the same job.
4. **Dropped cross-unit invariants** — a guard or fallback removed by one unit that a concurrent unit relies on (Gate 2 across units).
5. **Doc/ticket collisions** — duplicate tickets across status dirs, conflicting closures, or contradictory manifest edits.

## Out of scope
- Isolated single-branch logic/style covered by a `Pre-Review:` receipt; unrelated baseline defects.
````

2. **`ws/git.merge` optional `pre_review` argument and `Pre-Review:` Git commit trailer (Prose 4, per `(4788)=ok` and `(4791)=ok`):**
   - Add optional `pre_review` enum (`full | lite | skip`) to `ws/git.merge` schema (`agents-plugin-tool/internal/mcp/toolsot/05_git_worktree.d.ts#L271-L328`, regenerated into `agents-plugin-tool/internal/mcp/tools_generated.go` via `go -C agents-plugin-tool generate ./internal/mcp` and `testdata/tools_golden.json` via `WS_REGEN_TOOLS_GOLDEN=1`) and handler (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go#L235-L305`), passing `Pre-Review: <val>` via `wsgit.CommitOptions.Trailers` (`agents-plugin-tool/internal/wsgit/git_commit.go#L324-L347`) into `mergeImplBranch` (`agents-plugin-tool/internal/mcp/git_merge.go#L447,L450`).
   - Reconcile toolsot schema size with 261214-chore-mcp-schema-diet-git-worktree-notes-mailbox in either landing order: trim existing prose while preserving role restrictions and accepted-input contracts. Verify ws and wsflow namespace expansion against the existing 1450-byte wire ratchet and catalog budgets; do not raise caps (4913).
   - Validate enum values (`full`, `lite`, `skip`) when supplied before Git transaction acquisition or merge work; preserve existing behavior when omitted (T0 transparent). Append Pre-Review after existing Provenance trailers without overwriting either (4905).
   - Add focused tests in `agents-plugin-tool/internal/mcp/git_merge_test.go` covering `pre_review` emission, omission, and invalid-value rejection.

3. **Range-sweep code-lens routing and suite decoupling (Prose 4):**
   - Update merge-caller guidance in run-section.md, delegate-section.md, and review-section.md for lead-run, lead-delegate, and lead-review immediate-sweep repair merges (4906). Emit the known review outcome; omit when unknown so conservative fallback applies:

```markdown
For lead-run and lead-delegate merges, call `{{.McpNamespace}}/git.merge` with `pre_review: full | lite | skip` from the known worker review outcome. For immediate-sweep repair merges, use the known repair re-review outcome. Omit `pre_review` when the outcome is unknown; retain conservative fallback.
```

     `Pre-Review: lite` records a direct one-pass `lite` merge and does not change the downstream `review_phase` default.

   - Update `agents-plugin-wsflow/rsrc/review-handler/review-handler.md`:

````markdown
- Single-branch (`Scenario: branch`, `Mode: full`): 4 `:large` lenses (`correctness`, `fit`, `test`, `performance`) in parallel.
- Range (`Scenario: range`, sweeps & release gate): always launch `## Range suite` (`ops-runner`) when `full-suite:` is declared. Apply code-review routing in this order:
  - An explicit mandatory full-coverage request overrides receipt shortcuts; review every requested hotfix commit and integration change with full coverage (4907).
  - Otherwise auto-exclude pure internal-document commits touching only `ai-docs/` and project review/watermark exclude document paths, without requiring receipts (4908). Include one-parent `linear_docs`, ticket housekeeping, and ledger units. Shipped skills/playbooks/templates/tooling/runtime remain code-bearing. Record `omitted: internal-document exclusions`.
  - For remaining code-bearing units, classify supported two-parent merges using `merge-base M^1 M^2 == M^1`. All receipted and clean-forward -> omit code review (`omitted: clean-forward Pre-Review receipts`); all receipted with concurrent merges -> `code-review-integration:large` only.
  - Remaining unreceipted code-bearing units and atypical one-parent/unsupported-ancestry code-bearing units -> four `:large` lenses on those units, plus `code-review-integration:large` when concurrent merges exist. Never apply a two-parent predicate to a one-parent commit or silently omit unsupported code ancestry.
  - No remaining code-bearing units -> no code reviewers; a declared suite still runs. Mixed ranges classify each unit before dispatch.

````

   - Replace the fixed five-terminal-result barrier with terminal results from every actually dispatched reviewer plus the declared ops-runner (4910). Treat authorized receipt omissions as non-blocking, preserving pinned-head suite and clearing-stamp gates. Update both test_skill_dispatch_contracts.py:373,377 pins. Verify zero/one/four/five reviewer routing with and without a declared suite; no runner is omitted when full-suite is declared.
   - Update `agents-plugin-wsflow/rsrc/review-section.md` / `lead-review` summary lines:

```markdown
Range reviews honor explicit mandatory full coverage first; otherwise auto-exclude pure internal-document units, then route remaining code lenses from receipts and supported ancestry. Declared `full-suite:` runs independently.
```

```markdown
Explicit mandatory full coverage overrides receipt shortcuts. Otherwise pure internal-document units need no receipt; eligible receipts may skip or narrow remaining code review to integration. Code-bearing unsupported ancestry falls back to four lenses. Declared `full-suite:` remains mandatory.
```

4. **Phase 2 pin checklist (P-1..P-7):**
   - **P-1 (`auditReviewers`):** Add `"code-review-integration"` to `auditReviewers` in `agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:15` and verify Gate 1–2 and read-only checks pass.
   - **P-2 (`playbook_render_surface_test.go:536,574`):** Include `"code-review-integration"` in `TestRenderGoldenShippedPhase4Delegates` (`:536`) and `TestRenderGoldenShippedReviewPartitionIncludesBase` (`:574`).
   - **P-3 (`tier_roles_test.go`):** Add `"code-review-integration"` (`{"review:*", "large"}`) to `shippedTierRoleInventory` and `review-handler` children in `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`.
   - **P-4 (`tier_groups_packaged_test.go:50`):** Add `"code-review-integration"` to the `"review"` group in `packagedTierGroupMapping` (`agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go:19`) and update expected `routed` count `28 -> 29` (`:50-51`).
   - **P-5 (`wsi18n/tables/*.json` and `playbook_test.go:16-18`):** Add `"js.tiers.playbook.code-review-integration.description"` across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) and update `agents-plugin-tool/internal/wsi18n/playbook_test.go:16-17` role count `32 -> 33`.
   - **P-6 (`code-review-integration` `tier-role`):** Verify `tier-role: code-review-integration` and `tier-parent: review:*` resolve cleanly in `wsrsrc.TierRoles` and `config.list` tier routing.
   - **P-7 (`test_skill_dispatch_contracts.py:373`):** Update `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py#L373` (``"Launch `ops-runner` concurrently with the four read-only reviewers"``) and adjacent range-routing assertions (`#L363-L443`) if still present prior to `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks`.

   - **Routing regression matrix (4907/4908):** Cover receipt-free doc-only linear_docs, ticket-housekeeping and review-ledger commits, configured excluded document paths, and mixed doc/code ranges. Verify no code reviewer is required for pure internal docs; shipped playbooks/skills/templates and tooling/runtime never take that exclusion. Verify four-lens fallback for exceptional one-parent/unsupported code commits (with and without receipts), concurrent integration coverage, and mandatory full hotfix coverage despite receipts. Assert independent declared-suite dispatch and terminal barriers for every routing case.

5. **Regeneration and Phase 2 verification:**
   - Re-run `go -C agents-plugin-tool generate ./internal/mcp`, `WS_REGEN_TOOLS_GOLDEN=1 go -C agents-plugin-tool test ./internal/mcp -count=1 -run '^TestToolsGoldenParity$'`, and the Phase 1 asset/manifest regeneration sequence (`WS_REGEN_MANIFEST=1`, `generate-package-assets.py`, `WS_REGEN_HARNESS_WORDING_GOLDEN=1` if lead wording changed).
   - Verify via host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `go -C agents-plugin-tool test -race ./internal/wsgit/... ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/mcp/...`
     - `go -C agents-plugin-tool vet ./...`

### Result (a62c36e40e) - 2026-12-16

- Added optional `git.merge.pre_review` and the Integration reviewer with 11 localized descriptions. Range reviews honor mandatory coverage first, classify internal documents, receipts and ancestry per unit, and wait for dispatched reviewers plus any declared suite at the pinned SHA. Ambiguous ancestry and uncovered merge edits retain conservative coverage. The routing matrix checks the shipped instructions for 0, 1, 4 and 5 reviewers with and without a suite. It does not simulate agent execution.
- T0 verified. Existing callers omit the field. The new handler validates before locking and appends the receipt after provenance (server_dispatch_git_worktree.go:262-280,318-332). Both strategies persist ordinary Git trailers (git_merge.go:447-453, wsgit/git_commit.go:324-347). Older servers reject undeclared inputs (tool_arguments.go:79-85,126-137), so callers check discovery and omit unsupported or unknown outcomes (run-section.md:29, delegate-section.md:28, review-section.md:38). Old readers leave Git history intact. New readers use retained trailers and conservatively review missing receipts (review-handler.md:50-66).
- Real Git tests covered both strategies, all values, omission, invalid inputs and provenance. Regenerated the MCP schema and tools golden, refreshed three documentation hashes, then regenerated manifest, assets and harness wording in order. Schema, return-shape and catalog checks passed. The ws and wsflow schemas measure 1,445 and 1,449 bytes against the unchanged 1,450-byte limit. Replaced a single-role test fixture with the embedded package to verify config.list routing.
- Locked asset checks passed with 97 inventory entries. Python discovery ran 256 tests with 5 skips and no failures. Focused role, render and static checks, Go vet ./... and Go 1.23.12 race tests (-parallel 4 -timeout 40m) passed for the required scope including `wsgit`, `wsrsrc`, `wsi18n`, `wspackage` and `mcp/...`. No warnings or race reports.
- Independent Lite and Performance reviews of 1660072665..a62c36e40e were clean. No outstanding findings.
