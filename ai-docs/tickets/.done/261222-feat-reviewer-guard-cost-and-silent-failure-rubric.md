---
title: 리뷰어 플레이북 가드 비용·오탐 반경·침묵 실패 방지 루브릭 추가
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 28da4858fc6ec43f
sage-review-design-reviewed: 28da4858fc6ec43f
completed: 2026-12-23
---
# Reviewer Guard-Cost, False-Positive Radius, and Silent-Failure Rubric

## Background

An empirical audit of 23 over-defensive guard clusters across 8 recent completed tickets showed that defensive bloat and silent-failure regressions accumulate structurally across models rather than from a single model family: 15/23 (65%) originated in initial worker implementation, 7/23 (30%) arose during code-review ping-pong, and 8/23 (35%) solidified during ticket promotion/auto-confirmation, while many smaller tickets skipped design review (`sage-review-design: skipped`).

The current shipped reviewer playbooks (`agents-plugin-wsflow/rsrc/code-reviewer.md`, `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md`, and `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md`) already bound blocking findings to concrete defects and cap speculative scenarios at Minor (code-reviewer.md#L45-L50), while the Correctness checklist broadly requests failure-mode and edge-case checks (code-review-correctness/code-review-correctness.md#L21-L25). They lack an explicit **guard cost**, **false-positive blast radius**, or **silent failures** rubric for newly added or tightened guards (code-reviewer.md#L24-L50; ticket-reviewer-design/ticket-reviewer-design.md#L112-L138). Adding a concise, downstream-neutral reverse rubric closes both directions: catching silent happy-path breakage introduced by new/tightened guards in diffs, and preventing reviewers from demanding speculative guard layers whose complexity or false-positive risk outweighs the defect.

Audit provenance (lead-reported, WB panel p207): the read-only audit used develop at `3227906012`, sampling 8 December-2026 ticket stories plus 3 clean controls. Its 23-cluster totals classify code entry as 15 initial-implementation, 7 strong review/repair, and 1 ambiguous fix; the 8 promotion/handler concretizations are a separate, overlapping attribution, not additional clusters. Grouping uses functions/conjunctions rather than lines and is judgment-dependent, with reported ±2-cluster sensitivity. Representative anchors independently checked here: `cea8f7528a` adds nil-runner guards in `agents-plugin-tool/internal/wsagent/router_silent.go`; `0c25077b36` records the native-tool-isolation repair; promotion `343eba1b43` adds admission rechecks and recoverable forwarding obligations, while `aa0ea23095` records review-driven bundle-cache identity refinement. Skipped design-review markers are independently present in completed tickets `261222-bug-holderhub-spawn-retiring-generation-errstopping-gap`#L5, `261222-bug-wsagent-loop-closed-hidden-race`#L3, `261222-bug-whiteboard-first-pre-router-explore-admission`#L5, and `261221-feat-telemetry-reset-dropdown-7d-and-noise-cleanup`#L3. These spot checks establish concrete examples; they do not independently reproduce the aggregate counts or causal classifications.

## Decisions

- **(6622)=a — Rubric-focused fix with current harness routing preserved:** Add the counter-balancing guard-cost, false-positive blast radius, and silent-failure rubric to the shipped reviewer playbooks while keeping current harness routing unchanged to observe impact cleanly.
  - *Rejected:* Bundling harness routing adjustments into this ticket (`(6622)` option `b`), or deferring playbook changes while observing routing alone (`(6622)` option `c`).
- **(6624)=b — Substantive code-review rubric + thin advisory design-review checklist, zero new `resolution: missing` rounds:** Place the substantive guard-cost and silent-failure rubric in `code-reviewer.md` and `code-review-correctness.md`; add only a thin 4–6 line advisory checklist item (`Checklist 8`) in `ticket-reviewer-design.md` checking that newly proposed guards state fail-open/fail-closed behavior, visible error/diagnostic signal, and false-positive blast radius at most as advisory `minor` (`resolution: autonomous`), with zero new `resolution: missing` triggers and zero extra lead/owner rounds. Leave `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md` completely untouched.
  - *Rejected:* Escalating user-visible fail-open/fail-closed changes to `resolution: missing` in `ticket-reviewer-design.md` (`(6624)` option `a` — rejected after empirical audit showed 65% of guards appear in initial implementation and 30% in code review while many smaller tickets skip design review), and modifying `ticket-handler.md` to block `autonomous` auto-confirmation (`(6624)` option `c`).
- **(6625)=ok — Single placement in shared base, partition pointers only:** Place the shared code-review rubric once in `agents-plugin-wsflow/rsrc/code-reviewer.md` and add only Correctness-partition trigger pointers in `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md`, avoiding duplication across sibling partitions (`fit`, `performance`, `test`, `integration`, `lite`) per `ai-docs/manuals/skill-authoring.md`.
- **(6626)=ok — Single T0 transparent ticket and verification scope:** Deliver all three playbook edits, manifest/asset regeneration, harness-wording golden updates, and contract/downstream-neutral test verification in one ticket (`261222-feat-reviewer-guard-cost-and-silent-failure-rubric`).
  - **Compatibility Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md:62`). Source evidence: `agents-plugin-tool/internal/wsrsrc/wsrsrc.go:12-15,107-111` (`SupportedSchemaVersion = 1` changes only on manifest schema shape, not content-only edits; `Manifest` is `{SchemaVersion, Files}`), `agents-plugin-tool/internal/wsrsrc/manifest.go:34-35`, `agents-plugin-tool/internal/wsrsrc/loader.go:136-180` (body-only prose with unchanged frontmatter and no new `{{.Var}}` renders as a plain `Body string`), and `agents-plugin-tool/internal/wspackage/package.go:25-26` (`//go:embed all:generated` — daemon rebuild only; zero MCP tool/argument, wire, or store schema changes).
- **(6640)=ok — Approved verbatim English code-review prose (v2):** Use the exact short-sentence English prose approved by the owner for `code-reviewer.md` and `code-review-correctness.md` verbatim as recorded in Phase 1 below.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — every edited line in `agents-plugin-wsflow/rsrc/` must be strictly downstream-neutral (zero repository-local ticket stems, dates, commit hashes, `agents-plugin-*` layout names, harness names, or migration terms; enforced line-by-line by `test_shipped_surfaces_downstream_neutral.py` with no allowlist).
  - `ai-docs/manuals/skill-authoring.md` — every rule states its scope trigger, cheap default, escalation condition, and one-clause named failure; avoid over-negation, duplication, and new `## Doctrine` sections; perform a single fresh-reader audit before landing.
  - `ai-docs/manuals/wsflow-mirroring.md` — edit canonical files directly under `agents-plugin-wsflow/rsrc/`; regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded assets explicitly and verify with `--check`.
  - `ai-docs/manuals/release-compatibility.md` — maintain T0 transparency (do NOT modify frontmatter `tier`, `tier-role`, `tier-parent`, `kind`, `variables`, `includes`, or manifest `schema_version`).
  - `ai-docs/manuals/testing.md`.
- **Untouched scope:**
  - Do NOT edit `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md`, `agents-plugin-wsflow/rsrc/review-handler/review-handler.md`, or sibling code-review partitions (`code-review-fit`, `code-review-performance`, `code-review-test`, `code-review-integration`, `code-review-lite`).
  - Do NOT change any frontmatter block or introduce any new `{{.Var}}` template placeholder.
  - Do NOT weaken `Gate 2 — deleted-invariant accounting` (`code-reviewer.md`) or diverge from the shared Minor-cap exception (`Critical security or data-loss invariants` mirrored in `review-handler.md`).
  - Preserve Checklist items 1–7 numbering in `ticket-reviewer-design.md` (its batch review section explicitly references `Checklist 7 only`).
  - Preserve all existing contract pins in `test_review_escalation_contracts.py` (no `SIGNAL`, `## Escalation signal`, or `clearance before merge` in `code-reviewer.md`), `test_review_watermark_contracts.py` (keep `### Re-review Scope` intact; no `cleared-prefix` or `bisect`), and `test_skill_dispatch_contracts.py` (`ws:hosted-only` block intact).

## Prior Decisions

- dfe72eb8ba (2026-12-18, commit): "Keep review-handler out of receipt issuance, passing ticket stem and pinned range only on ticket-scoped Authority reviews and never using Block ticket stems." — bearing: constrains
- 261218-feat-wsflow-selective-medium-escalation (2026-12-18, commit): "Ticket 261218-feat-wsflow-selective-medium-escalation decisions 5994/6006-6008/6019 keep escalation medium-only with static include delivery and preserve selected lens provenance across retries." — bearing: constrains
- 6c2082551c (2026-12-18, commit): "Fresh-reader audit new-text items 6 and 9: define the cheap default by absence of shape/behavior changes and explain uncapped as large reviewers unconstrained by worker tier." — bearing: supports
- 261215-feat-review-scope-envelope-rebalance-and-integration-sweep (2026-12-16, commit): "Enforced uniform finding disposition and decline handling across both pre-merge (impl-playbook, delegate-implementer, worker-stop-protocol) and merge-sweep (review-handler) flows" — bearing: constrains
- cb2e16615e (2026-12-10, commit): "Keep the formatting correction surgical and regenerate only the three ticket-reviewer-design harness snapshots plus the three affected resource hashes" — bearing: supports
- fd28daccf0 (2026-12-09, commit): "Add actual spawned-auditor assertions for both defaults, substituted explicit context, no unresolved placeholders, and no delegation steer/tools." — bearing: constrains
- be1756865d (2026-12-01, commit): "Focus retries on closure and repair regressions to prevent a new baseline sweep on each round. Return the eligible cut to ship before another repair dispatch can widen scope." — bearing: constrains
- 260910-chore-design-review-ready-inventory-contradiction-anchor (2026-09-10, commit): "Reviewer role maps to delegate scope and roleAllowsTool permits tickets.query, so the reviewer enumerates ready directly instead of requiring a lead-authored digest." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names three canonical reviewer files, manifest.json, embedded assets, and three harness-wording goldens. |
| scope.surface | cross-module | Shared code-reviewer include feeds correctness and sibling partitions; ticket-reviewer-design has separate advisory output. |
| scope.new_public_symbol | no | Body prose edits only; Phase 1 preserves frontmatter and template variables. |
| scope.new_type_contract | no | No signature, schema, wire, or store change; wsrsrc/wsrsrc.go#L85-L90 and #L108-L111. |
| scope.test_surface | existing | agents-plugin-wsflow/tests/; agents-plugin-tool/scripts/test_generate_package_assets.py; internal/mcp/playbook_harness_golden_test.go#L74. |
| complexity.reuse_points | confirmed | code-review-correctness/code-review-correctness.md#L9-L11 includes shared code-reviewer; generate-package-assets.py supplies regeneration. |
| complexity.side_effect_risk | moderate | Shared base prose changes review judgments across partitions; regeneration changes embedded package content. |
| risk.correctness | moderate | New guard gate and severity rule can change blocking findings; existing gates and Critical exceptions must remain intact. |
| risk.fit | moderate | Shared-base placement and thin partition pointers must avoid duplicate rules and downstream-local dependencies. |
| risk.test | moderate | Existing contract and golden suites pin wording and rendering, but do not measure reviewer judgment quality. |
| risk.security_or_contract | moderate | Severity changes affect security and data-loss findings; approved Critical exception and unchanged output contracts constrain them. |

## Phases

### Phase 1: Add Guard-Cost and Silent-Failure Rubric to Shipped Reviewer Playbooks

#### 1. `agents-plugin-wsflow/rsrc/code-reviewer.md` (shared base, verbatim per `(6640)=ok`)

- **Insertion A — under `### Review Gates`**, immediately after the `Cross-OS semantics` bullet (preserving `Gate 1`, `Gate 2`, and `Gate 3` numbering):

```markdown
- **Added or tightened guards:** [Correctness] accept new or stricter guards by default. Flag one as Important if it silently drops or skips valid work (outside intended no-ops or cancellation), or if false positives break valid callers—preventing silent happy-path regressions. Skip if no guard was added or tightened; Gate 2 still covers removed guards.
```

- **Insertion B — under `### Severity`**, as a new paragraph immediately after the `Cap at Minor, unless it guards a Critical security or data-loss invariant: ...` paragraph:

```markdown
Only block to demand a new guard when it fixes a concrete defect, keeps failures visible, and is cheaper in complexity and false-positive risk than the bug. Otherwise omit it or cap it at Minor (except Critical security or data-loss invariants) to prevent defensive bloat. If a fix alters user-visible fail-open/fail-closed behavior beyond the spec, state the trade-off instead of prescribing a silent skip or new block.
```

#### 2. `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md` (partition pointer only per `(6625)=ok` & `(6640)=ok`)

Replace Checklist item 2 and item 5 with the following verbatim text (leaving frontmatter, items 1/3/4, and `## Out of scope` unchanged):

```markdown
2. Error paths: real failures produce visible errors or diagnostics instead of silent drops or skips (apply the shared **Added or tightened guards** gate and **Severity** guard-cost rule); resource retention -> Performance partition.
```

```markdown
5. Edge cases: empty, zero, max, unexpected inputs, and concurrency bugs (deadlock, lost update, torn read) reachable under the spec or surrounding bar; lock hold time, contention, and throughput -> Performance partition.
```

#### 3. `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md` (thin advisory checklist per `(6624)=b`)

Append **Checklist item 8** immediately after Checklist item 7 (`Unacknowledged reversal`) and before `## Heuristics` (preserving items 1–7 numbering and leaving frontmatter and `## Heuristics`/`## Output` untouched):

```markdown
8. **Guard cost and silent failure (advisory):** when the ticket adds or
   tightens a guard, check, or fallback, check that it names its fail-open vs.
   fail-closed behavior, visible error or diagnostic signal (not a silent drop
   or skip), and false-positive blast radius. Emit at most advisory `minor`
   (`resolution: autonomous`) — never raises the verdict and never triggers
   `resolution: missing` on its own. Skip when the ticket adds no guard.
```

#### 4. Derived Assets and Golden Regeneration

- Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded package assets:
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- Regenerate the three `ticket-reviewer-design` harness-wording goldens (`agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-render-ticket-reviewer-design.golden`) and inspect the diff to verify only the new Checklist item 8 text changed:
  - `(cd agents-plugin-tool && WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test ./internal/mcp -count=1 -run TestHarnessWordingGolden)`
- Perform one fresh-reader audit of all three edited files against `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md` before finishing.

#### Verification

Run and confirm passing with zero warnings or drift:

1. Asset & manifest integrity:
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `python3 -m unittest discover -s agents-plugin-tool/scripts -p test_generate_package_assets.py -v`
2. Shipped wsflow contract & downstream-neutrality suites:
   - `python3 -m unittest discover -s agents-plugin-wsflow/tests -v`
3. Go manifest, resource, render, and golden tests (from `agents-plugin-tool/`):
   - `go test ./internal/wsrsrc -count=1`
   - `go test ./internal/mcp -count=1 -run 'TestHarnessWordingGolden|TestTicketDesignReviewExplorationBindings|TestBatchPromotionRenderedContract|TestRenderGoldenShippedPhase4Delegates|TestRenderReturnsFrontmatterRecommendedTier|TestNativeFirstLeavesPlaybookRenderUnchanged'`
4. Confirm `git diff --check` is clean and `ticket-handler.md` / sibling partitions / frontmatter blocks have zero diff.

### Result (a8c9848032) - 2026-12-23

- **Implemented:**
  - `agents-plugin-wsflow/rsrc/code-reviewer.md`: added verbatim `Added or tightened guards` bullet under `### Review Gates` and guard-cost third paragraph under `### Severity` per `(6640)=ok` (preserving `Gate 1`–`Gate 3`, `Gate 2`, and the `Critical security or data-loss invariants` exception).
  - `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md`: replaced Checklist items 2 and 5 verbatim with partition pointers per `(6625)=ok` and `(6640)=ok`.
  - `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md`: appended thin advisory Checklist item 8 (`minor` / `resolution: autonomous`) per `(6624)=b` (preserving items 1–7 numbering).
  - Regenerated `agents-plugin-wsflow/rsrc/manifest.json` (only the three changed resource hashes; `schema_version: 1` unchanged) and the three `ticket-reviewer-design` harness-wording goldens (`claude`, `codex`, `pi`).
  - Left `ticket-handler.md`, `review-handler.md`, sibling code-review partitions, frontmatter blocks, and template variables untouched.
- **Verification:**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest && generate-package-assets.py && --check`: pass.
  - `git diff --check`: clean.
  - `python3 -m unittest discover -s agents-plugin-tool/scripts -p test_generate_package_assets.py -v`: 18 tests OK.
  - `python3 -m unittest discover -s agents-plugin-wsflow/tests -v`: 272 tests OK (skipped=5).
  - `go test ./internal/wsrsrc ./internal/wsi18n/... -count=1` (non-exclusive `exec.locked`): pass (`wsrsrc` 39.353s, `wsi18n` 9.773s).
  - `go test ./internal/mcp -count=1 -run 'TestHarnessWordingGolden|TestTicketDesignReviewExplorationBindings|TestBatchPromotionRenderedContract|TestRenderGoldenShippedPhase4Delegates|TestRenderReturnsFrontmatterRecommendedTier|TestNativeFirstLeavesPlaybookRenderUnchanged'` (non-exclusive `exec.locked`): pass (3.363s).
  - `go test ./internal/wstestutil -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (non-exclusive `exec.locked`): pass (4.487s).
- **Fresh-reader audit (`id:lunchtimecannedaviatorcherub`, `review:medium`):** zero downstream-neutrality leaks; zero actionable issues on `code-reviewer.md` insertions and `code-review-correctness.md` items 2/5; 6 pre-existing findings out of scope; 1 minor finding on Checklist 8 (no intended-no-op/cancellation exception) classified `risk accepted` per lead confirmation to keep ticket-specified prose verbatim.
- **Code review (`full`, clamped from `large` to worker tier `medium`, range `b37c6af347ab7c0be0f254ee1d30a0ce97d3c7c8..a8c98480328713cb1afe41a4490f0d516048cbcb`):** all four lenses returned `clean` with zero `escalation:` lines and authenticated pinned clean `review.receipt`s recorded (`correctness: aca9f28c-01-findings.md`, `fit: 9d6b4625-01-findings.md`, `test: 5fb8ffc9-01-findings.md`, `performance: 7066529e-01-findings.md`).
- **Compatibility:** T0 transparent confirmed (`schema_version: 1`, unchanged frontmatter/template variables, zero wire/store changes).
