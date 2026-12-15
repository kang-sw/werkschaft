---
title: "리뷰 워크플로 2단계 개편 — 대응 수준·루트 논의·4종 체크리스트 재분배 및 사전 영수증 기반 통합 스윕"
related:
  261215-feat-review-watermark-lines-default-30000: v0.55.9 raises shipped review.watermark_lines to 30000 while deferring this 2-phase review workflow overhaul to post-v0.55.9
  261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks: sibling post-v0.55.9 ticket retiring the broader Go/Python verbatim prose-pin locks outside Phase 1's 6 implement_todos_test.go assertions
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
- `(4900)=a` (Owner confirmed 2026-12-15): Downstream default `lite` stays fixed one-pass (zero query/escalation). Keep `review_phase` builtin default at `lite` (`agents-plugin-tool/internal/mcp/server_config.go:39`, `agents-plugin-tool/internal/wsconfig/scope.go:108-115,414-417`, `implement_resolver.go:716-723`, value pins `prompt_override_test.go:1249` and `config_manifest_test.go:505`), and gate the worker->lead `review-scope` query strictly to `review_phase == "full"` (`partitioned:` allocation in `implementReviewInstruction`). Under builtin `lite`, workers execute one-pass `lite` directly without querying or escalating to `full`; under `off`, no reviewer runs.
  - `Rejected:` (b) querying on `lite` with `lite` bias (adds an extra worker-pause round-trip to every downstream merge); (c) querying with `full` bias on downstream `lite` default (drifts downstream projects into unexpected 4x `:large` reviews).
- `(4778)=a`: Redesign Phase 2 range sweeps so merges record a lead-approved `Pre-Review:` receipt, and range reviews route code lenses from receipts and clean-forward ancestry (`merge-base M^1 M^2 == M^1`):
  - All units receipted and clean-forward → skip code review (`omitted: clean-forward Pre-Review receipts`).
  - Concurrent receipted merges → run `code-review-integration:large` only (27-line cross-unit merge and semantic-collision reviewer).
  - Any unreceipted unit → fall back to the 4 `:large` lenses on unreceipted units (`+ code-review-integration:large` if concurrent merges exist).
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
- `(4785)=ok`: Confirm Prose v3.1, including retiring the 6 brittle verbatim-prose assertions and substring `"fit"` check in `agents-plugin-tool/internal/mcp/implement_todos_test.go:148,166-172,407-410` during Phase 1 (replacing them with behavioral and structural assertions: review mode branching, exact reviewer role names such as `code-review-fit`, single-pass vs. 2-round policy, and key protocol tokens such as `review-scope`, `unresolved:`, and `blocked / retry`) so `agents-plugin-tool/internal/mcp/session_state.go:503-505` uses the clean, non-redundant compressed clauses from Prose v3.1.
- `(4787)=ok`: Placement & status — standalone 2-phase `feat` ticket `261215-feat-review-scope-envelope-rebalance-and-integration-sweep` in `todo/` for the post-v0.55.9 queue (citing the v0.55.9 cut directive & `(4785)=ok`).
- `(4788)=ok`: Compatibility tier **T0 transparent** across both phases — Phase 1 modifies only bundled playbooks, `session_state.go` review todo text, generated assets/goldens, and Go tests (no wire/MCP/store shape change); Phase 2 adds an optional `pre_review` argument to `ws/git.merge`, an optional `Pre-Review:` Git commit trailer, and the `code-review-integration` playbook (old binaries ignore unknown trailers and omit `pre_review` without error; verify exact writer/reader source lines in `agents-plugin-tool/internal/mcp/git_merge.go` and `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go` during Phase 2 promotion/implementation).
- `(4789)=ok`: Supersede prior 2026-12-09 slimming verbatim pins (`ai-docs/.plans/2026-12/09-1704-playbook-diet-review-audit.md:145,146,148` checklist verbatim freezes) per `(4780)=a`, while explicitly preserving `agents-plugin-wsflow/rsrc/code-review-performance/code-review-performance.md:53-55` startup-hydration/historical-residency Out-of-scope exception verbatim and keeping `code-review-fit` `tier-parent: critique:*` untouched per Owner `(2060)=c` (`1bb17db202`).
- `(4790)=ok`: Keep `agents-plugin-wsflow/rsrc/code-review-lite/code-review-lite.md` checklist labels untouched (including standing `**Security surface**` and merged `**Coverage & unrecorded behavior change**`) while narrowing security to diff-triggered in `code-review-correctness.md` only — `code-review-lite` is a single-pass wrapper for bounded diffs where a standing security check is appropriate, and leaving it untouched avoids colliding with `agents-plugin-tool/internal/mcp/playbook_render_surface_test.go:607-615` before `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks` retires verbatim prose pins.
  - *Rejected:* Mirroring the diff-triggered security wording change into `code-review-lite.md` (loses the standing security check on bounded single-pass diffs and collides with existing verbatim Lite checklist tests prior to Ticket 2).
- `(4791)=ok`: Carry Phase 2's pre-merge review receipt as a standard Git commit trailer (`Pre-Review: full|lite|skip`, emitted by `ws/git.merge` when `pre_review` is supplied) — pure T0 (zero new on-disk store shape), automatically travels with commits across forks/worktrees/cherry-picks, and `review-handler` inspects it directly via `git log --first-parent`.
  - *Rejected:* Storing pre-merge review receipts in a separate sidecar store or a new review-ledger column (introduces new on-disk store shape and requires cross-worktree/fork synchronization instead of traveling natively on commits).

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
- **Downstream default stays `lite` (`(4900)=a`):** Neither phase changes the `review_phase` builtin default (`lite` — `agents-plugin-tool/internal/mcp/server_config.go:39`, doc `agents-plugin-tool/internal/wsconfig/scope.go:108-115`), its project-scope registration (`scope.go:414-417`), the unset->`lite` fallback (`implement_resolver.go:716-723`), or the value/scope test pins (`prompt_override_test.go:1249`, `config_manifest_test.go:505`). Phase 1's `review-scope` query fires ONLY when `review_phase` is `full` (`partitioned:` allocation, unless the task pins scope); under builtin `lite`, workers run one-pass `lite` directly without querying or escalating to `full`. Phase 2's `Pre-Review:` trailer is an optional per-merge receipt preserving existing behavior when omitted.
- **Exact regeneration order after modifying `agents-plugin-wsflow/rsrc/` or rendered lead/manual wording:**
  1. `WS_REGEN_MANIFEST=1 go -C agents-plugin-tool test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest` (or `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`)
  2. `python3 agents-plugin-tool/scripts/generate-package-assets.py`
  3. `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go -C agents-plugin-tool test ./internal/mcp -count=1 -run TestHarnessWordingGolden` (whenever rendered lead/workflow-manual wording changes)
- **Go test discipline (`ai-docs/manuals/testing.md`):** Any new or edited Go test must comply with `wstestutil` unified wait criteria and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` with zero new baseline entries.
- **Host-neutral verification execution (`(3909)=a`):** Never hardcode machine-specific remote profile names in commands or notes. Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md`; use `ws/exec.locked` with a configured remote offload profile when present, or omit `profile` for local `ws/exec.locked` when none is configured.

## Phases

### Phase 1: Prose v3.1 playbook and routing-todo overhaul, 4-lens checklist rebalance, and brittle test replacement

Apply the confirmed Prose v3.1 updates across worker, delegate, review, and lead playbooks plus `session_state.go`, regenerate manifests/assets/goldens in the required order, and replace the 6 brittle verbatim assertions in `implement_todos_test.go`:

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
Only when the assignment requires review (else skip). If scope isn't pinned and `review_phase` is `full`, after verification pass send the lead a `review-scope` query (summary, `<base>..<head>`, `diff --stat`, verification, `proposed: skip|lite|full` + reason) and pause for its reply; under builtin `lite`, run one-pass `lite` directly without querying, and under `off`, skip review:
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
- Apply the same stated-spec or surrounding-code resilience bar when promoting an observable defect to Important, and honor lead-accepted deferrals supplied on `Retry:`. Surface a genuine envelope boundary call (whether the product spec or surrounding codebase's resilience level requires handling this load or edge case) under `judgment` with surrounding-code context for lead discussion rather than forcing a repair loop.
````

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

   - The leading `review-scope` query sentence in `implementReviewInstruction` is prepended ONLY on the `"partitioned:"` (`review_phase == "full"`) branch, NOT on the `"lite"` branch; the `"lite"` branch stays direct one-pass `lite` with the updated `Lite:` envelope-boundary / `unresolved:` clause and zero `review-scope` query.

```text
When `review_phase` is `full` (unless the task pins scope), query the lead after verification for `skip | lite | full` (summary, `<base>..<head>`, `diff --stat`, verification, `proposed` + reason): `skip` records reason under `omitted:`; `lite` runs one-pass lite; `full` runs the full allocation. Under builtin `lite`, run one-pass `lite` directly without querying or escalating to `full`; under `off`, no reviewer runs.
```

```text
Fix: Verify each Critical/Important finding against code and stated contract first. Fix valid in-envelope findings yourself (elevated orchestrators may assign bounded repair leaves; no relay-only wrapper), decline factually false premises under `unresolved:` with `file:line` evidence, and escalate spec/surrounding-code resilience boundary calls to the lead with surrounding-code context. Note Minor in summary only.

Rounds: At most two rounds. Round 2 uses a fresh reviewer with Round 1's findings path, declined/deferred items, and repair range <prior-sha>..<head>, locked strictly to prior finding closure, lead-accepted deferrals, and Critical or in-envelope regressions introduced by the repair diff. Escalate spec/surrounding-code resilience boundary calls to the lead. An unresolved valid Critical after Round 2 stops the run (`blocked / retry`).

Lite: One pass, no re-review: fix valid in-envelope Critical/Important findings once; an unfixable valid Critical stops (`blocked / retry`). Record unfixed Important, factually false premises (`file:line` evidence), or lead-accepted deferrals under `unresolved:`; escalate spec/surrounding-code resilience boundary calls to the lead rather than widening scope.
```

6. **Retire the 6 brittle verbatim-prose assertions and substring `"fit"` check in `agents-plugin-tool/internal/mcp/implement_todos_test.go:148,166-172,407-410`:**
   - Replace verbatim prose strings in `implementReviewRoundWants()` and the lite review test with behavioral and structural assertions covering review mode branching (`partitioned:`, `lite`, `single`, `none`), exact unselected/selected reviewer role names (such as `code-review-fit` rather than substring `"fit"`), single-pass vs. two-round policy, and key protocol tokens (`review-scope`, `unresolved:`, `blocked / retry`). Explicitly test that `review-scope` is emitted on `"partitioned:"` (`review_phase == "full"`) and absent on `"lite"` and `"none"` (`review_phase == "off"`).

7. **Regeneration and Phase 1 verification:**
   - Regenerate in order:
     1. `WS_REGEN_MANIFEST=1 go -C agents-plugin-tool test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`
     2. `python3 agents-plugin-tool/scripts/generate-package-assets.py`
     3. `WS_REGEN_HARNESS_WORDING_GOLDEN=1 go -C agents-plugin-tool test ./internal/mcp -count=1 -run TestHarnessWordingGolden`
   - Verify via host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `go -C agents-plugin-tool test -race ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/mcp/...` (including `TestPlaybookRenderPreEditAuditAndReviewGates`, `TestHarnessWordingGolden`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`)
     - `go -C agents-plugin-tool vet ./...`

### Phase 2: Pre-Review receipt trailer, `code-review-integration` reviewer, and clean-forward range-sweep routing

Builds on Phase 1's landed Result per `(4788)=ok` and `(4791)=ok`:

1. **New `code-review-integration` playbook (Prose 3 — 27 lines):**
   - Add `agents-plugin-wsflow/rsrc/code-review-integration/code-review-integration.md` with frontmatter (`kind: render`, `delegates: true`, `role: reviewer`, `tier: large`, `tier-role: code-review-integration`, `tier-parent: review:*`, `includes: [code-reviewer]`, `variables: [RoleModel]`, `description: ...`) and body:

````markdown
# Code Review — Integration Partition

Assigned partition: **Integration** (general reviewer contract below; Gates 1 and 2 apply in full across concurrent units). Review integrated `<base>..<head>` strictly for cross-unit merge and semantic collisions; do **not** re-review isolated single-branch code already carrying a `Pre-Review:` receipt.

## Inputs
1. **Overlapping files:** From `git log --first-parent <base>..<head>`, diff files touched by 2+ units.
2. **Concurrent manifest:** Scan unit commit titles, `## AI Context`, `## Ticket Updates`, and `--stat` to spot disjoint-path interactions.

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
   - Add optional `pre_review` enum (`full | lite | skip`) to `ws/git.merge` schema and handler (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go` and tool definition), passing `Pre-Review: <val>` via `wsgit.CommitOptions.Trailers` (`agents-plugin-tool/internal/wsgit/git_commit.go:324-347`) into `mergeImplBranch` (`agents-plugin-tool/internal/mcp/git_merge.go:447,450`).
   - Validate enum values (`full`, `lite`, `skip`) when supplied; preserve existing behavior when omitted (T0 transparent).
   - Add focused tests in `agents-plugin-tool/internal/mcp/git_merge_test.go` covering `pre_review` emission, omission, and invalid-value rejection.

3. **Range-sweep code-lens routing and suite decoupling (Prose 4):**
   - Update `agents-plugin-wsflow/rsrc/run-section.md` (or merge-caller guidance):

```markdown
call `{{.McpNamespace}}/git.merge` with `pre_review: full | lite | skip` from the worker's review decision
```

     `Pre-Review: lite` records a direct one-pass `lite` merge and does not change the downstream `review_phase` default.

   - Update `agents-plugin-wsflow/rsrc/review-handler/review-handler.md`:

````markdown
- Single-branch (`Scenario: branch`, `Mode: full`): 4 `:large` lenses (`correctness`, `fit`, `test`, `performance`) in parallel.
- Range (`Scenario: range`, sweeps & release gate): always launch `## Range suite` (`ops-runner`) when `full-suite:` is declared; route code reviewers from `Pre-Review:` receipts and clean-forward ancestry (`merge-base M^1 M^2 == M^1`):
  - All units receipted & clean-forward → skip code review (`omitted: clean-forward Pre-Review receipts`).
  - All units receipted, with concurrent merges → `code-review-integration:large` only.
  - Any unreceipted unit → 4 `:large` lenses on unreceipted units (`+ code-review-integration:large` if concurrent merges exist).
````

   - Update `agents-plugin-wsflow/rsrc/review-section.md` / `lead-review` summary lines:

```markdown
Range reviews route code lenses from `Pre-Review:` receipts and clean-forward ancestry (`merge-base == target`), while declared `full-suite:` runs independently.
```

```markdown
`Pre-Review:` receipts may skip or narrow code review to integration, but declared `full-suite:` remains mandatory.
```

4. **Phase 2 pin checklist (P-1..P-7):**
   - **P-1 (`auditReviewers`):** Add `"code-review-integration"` to `auditReviewers` in `agents-plugin-tool/internal/mcp/playbook_audit_rules_test.go:15` and verify Gate 1–2 and read-only checks pass.
   - **P-2 (`playbook_render_surface_test.go:536,574`):** Include `"code-review-integration"` in `TestRenderGoldenShippedPhase4Delegates` (`:536`) and `TestRenderGoldenShippedReviewPartitionIncludesBase` (`:574`).
   - **P-3 (`tier_roles_test.go`):** Add `"code-review-integration"` (`{"review:*", "large"}`) to `shippedTierRoleInventory` and `review-handler` children in `agents-plugin-tool/internal/wsrsrc/tier_roles_test.go`.
   - **P-4 (`tier_groups_packaged_test.go:50`):** Add `"code-review-integration"` to the `"review"` group in `packagedTierGroupMapping` (`agents-plugin-tool/internal/mcp/tier_groups_packaged_test.go:19`) and update expected `routed` count `28 -> 29` (`:50-51`).
   - **P-5 (`wsi18n/tables/*.json` and `playbook_test.go:16-18`):** Add `"js.tiers.playbook.code-review-integration.description"` across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) and update `agents-plugin-tool/internal/wsi18n/playbook_test.go:16-17` role count `32 -> 33`.
   - **P-6 (`code-review-integration` `tier-role`):** Verify `tier-role: code-review-integration` and `tier-parent: review:*` resolve cleanly in `wsrsrc.TierRoles` and `config.list` tier routing.
   - **P-7 (`test_skill_dispatch_contracts.py:373`):** Update `agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py:373` (`"Launch ops-runner concurrently with the four read-only reviewers"`) and adjacent range-routing assertions (`:363-443`) if still present prior to `261215-refactor-forbid-verbatim-prose-pin-tests-and-retire-locks`.

5. **Regeneration and Phase 2 verification:**
   - Re-run the exact Phase 1 regeneration sequence (`WS_REGEN_MANIFEST=1`, `generate-package-assets.py`, `WS_REGEN_HARNESS_WORDING_GOLDEN=1` if lead wording changed).
   - Verify via host-neutral `ws/exec.locked` (checking `ws/config.get` for `exec.lock_profiles` first; omit `profile` locally when unconfigured):
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`
     - `go -C agents-plugin-tool test -race ./internal/wsgit/... ./internal/wsrsrc/... ./internal/wsi18n/... ./internal/wspackage/... ./internal/mcp/...`
     - `go -C agents-plugin-tool vet ./...`
