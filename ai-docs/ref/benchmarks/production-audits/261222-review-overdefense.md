# Review Over-Defense Audit: Origin of Accumulated Guards (2026-12-22)

- **Date**: 2026-12-22 (panels posted 2026-12-22T14:00Z ~ 14:39Z)
- **Category**: Production Audit
- **Scope / Subjects**: 23 defensive-guard clusters across 8 December `.done/` tickets; cross-check of harness routing vs playbook/workflow evidence; model amplifier (`gpt-6.1-sol`, Muse, DeepSeek) vs asymmetric review rubric; rubric prescriptions (ticket `261222-feat-reviewer-guard-cost-and-silent-failure-rubric`)
- **Source**: Whiteboard topic `review-overdefense-audit`: panels `p201` (entry `e5392`), `p203` (`e5415`), `p207` (`e5464`), `p208` (`e5470`), `p210` (`e5483`)
- **Status**: Static Empirical Reference

## Verdict

**Not just one model (codex).** The model is an amplifier. The asymmetric review rubric and the workflow that auto-confirms guards are the main structural causes.

| Metric | Value | Detail |
|---|---|---|
| Key verdict | Structural cause | model = amplifier, rubric = primary cause |
| `agy` reassignment confirmed | 3 tiers | design, fit, worker |
| Remaining on codex | many | `elevated`, `completeness`, etc. |
| Reverse-direction criteria | 0 | guard cost, false positives, silent failure |

## 1. Live routing measurement (`ws/agent.tiers` current values, panel `p201`)

**Confirmed reassigned to `agy`:**

- `ticket-reviewer-design:large` → `agy.large` (Gemini Neon)
- `code-review-fit:medium/large` → `agy.medium/large`
- `ticket-worker:medium` → `agy.medium`

**Core paths still on codex (`gpt-6.1-sol`) (caveat):**

- `ticket-worker-elevated:large`, `ticket-handler:large`, `ticket-fact-populator:medium`
- `ticket-reviewer-completeness:medium`, `review-handler:large`
- `code-review-correctness / performance / test / integration`

Tickets with more than 2 files, or involving structure, contracts, or concurrency, go to `ticket-worker-elevated:large`. **Most heavy code changes and correctness reviews therefore still run on codex.**

## 2. Cross-evidence from git history and shipped playbooks (`p201`)

### (1) Cross-model recurrence (not a codex-only phenomenon)

The pre-router core and `RejectTools` isolation (`0c25077b36`) were `codex`. However, the **pre-bind sentinel semantics of #313 (`4020a97b0f`, `96bb966fcf`, `3ea75c91a5`) and the `v0.56.0` downgrade floor enforcement (`1479f1a502`) were written on `pi-rpc` (Muse / DeepSeek)**. The `WhiteboardFirst` fix (`32bb94e3df`) was also written on `pi-rpc`.

Swapping models alone may reduce the `codex` edge-case loop, but **the accumulation of over-defensive guards across `agy`/`pi-rpc` does not stop.**

### (2) Asymmetric review rubric (rewards only adding guards)

- `code-review-correctness.md:19-25` encourages exploring every failure mode and edge case.
- `ticket-reviewer-design.md:114-135, 213-217` focuses on finding blocking/non-blocking gaps.
- `code-reviewer.md:40-58` caps synthetic compound scenarios at `Minor`.
- **No shipped review playbook requires verifying guard cost, false-positive blast radius, silent failure, or simplicity.**

The reverse-direction criteria are empty: does a new guard silently block the happy path, and is its complexity cost larger than the real risk?

### (3) Workflow that makes conservative guards sticky

`ticket-handler.md:85-90, 161-169` auto-confirms the reviewer's `autonomous` technical guards without a lead round and writes them into `Constraints`. These accumulated conservative decisions stack up on every later fix, so the system trips over itself.

### Highest-leverage fix direction

Add **Guard Cost**, **False-Positive Blast Radius**, and **Silent-Failure** checks explicitly to the shipped review playbooks (`ticket-reviewer-design.md`, `code-review-correctness.md`, `code-reviewer.md`). Guards that change user-visible `fail-open` / `fail-closed` behavior should not be auto-confirmed as `autonomous`; escalate them as `missing`/`policy`. (Reference: question `6622`.)

## 3. Rubric ticket T0 scoping (`p203`)

Ticket `261222-feat-reviewer-guard-cost-and-silent-failure-rubric`: shipped-resource prose edit, no MCP/store schema change.

| Metric | Value | Detail |
|---|---|---|
| Compatibility tier | T0 | transparent (daemon rebuild only) |
| Target files | 3 | canonical `rsrc/`, no duplicates |
| `ticket-handler` | unchanged | uses existing `missing` routing |
| Scope checks | 3 | policy 1, tech 1, ann 1 |

Canonical target files (no duplicates under `skills/`):

| File path | Lines | Role |
| --- | --- | --- |
| `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md` | 217 | Severity table and `autonomous` vs `missing` verdict semantics |
| `agents-plugin-wsflow/rsrc/code-reviewer.md` | 97 | Shared base (Gate 1/2 and severity calibration) |
| `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md` | 31 | Correctness partition only |

The manifest input is `agents-plugin-wsflow/rsrc/manifest.json`. Compatibility is **T0 transparent** (daemon rebuild only) per `wsrsrc.go:10-14`.

- **`ticket-handler.md` scope boundary (recommended unchanged)**: `agents-plugin-wsflow/rsrc/ticket-handler/ticket-handler.md` (236 lines) already escalates every `resolution: missing` item the reviewer emits and auto-confirms only `autonomous` (`ticket-handler.md:85-94, 158-165`). It needs no change unless `ticket-handler` itself should override the reviewer's `autonomous` label.
- **Compliance manuals and verification plan**:
  - `skill-authoring.md`: 7 rule tests, no duplication, no heavy path when uncertain.
  - `shipped-surface-boundary.md`: only wording interpretable by downstream projects, zero repository-specific references.
  - `wsflow-mirroring.md`: `generate-package-assets.py --regen-manifest/--check/--inventory`, `unittest`, `TestShippedManifestUpToDate`, targeted `internal/mcp` golden/render tests.

## 4. Origin archaeology: 8 December `.done/` tickets, 23 guard clusters (`p207`)

**95% of real code guards passed the code-review gate** (initial implementation 65% + review ping-pong 30%). Many recent tickets passed with `sage-review-design: skipped`.

| Metric | Value | Detail |
|---|---|---|
| Initial worker implementation | 15/23 | 65% (self-expansion of broad wording) |
| Code-review ping-pong | 7/23 | 30% (+1 ambiguous, 4%) |
| First made concrete at promotion | 8/23 | 35% (auto-confirmed) |
| `(6624)` recommendation | option b | changed from a to b |

### 4.1 Point of entry into code (23 clusters)

**Initial worker implementation (broad ticket wording self-expanded into 5~9 conditions): 15/23 (65%)**

- Pre-router `router_classifier.go` (`d610b5b2`)
- `router_silent.go` 9-condition (`a498af46`)
- `dashboard-composer-input.js:76` 5-condition (`24b51f9f`)

**Code review / repair ping-pong (`code-review-*` R1/R2): 7/23 (30%)**

- **Representative**: the **`isolatedLaunchSupport` `RejectTools` gate** that had blocked `agy` (`backend_policy.go:697-705`, `0c25077b`, Important fit repair).
- `router_silent.go` R1 repair (`810ea92b`), Sweep-25 `whiteboard_panel_source` (`29767485`).
- `telemetry` R1 (`59a3a4db`), `holderhub` `ErrDetached` (`4cf1469e`), `exec.locked` R1 (`e5e0a9cb`).
- Includes 1 ambiguous case (`4%`). Counterexamples were also observed: review relaxed the `mockup.go` zip over-rejection (`180629fe`), and review rejected a 3rd artificial edge-case repair.

### 4.2 Role of ticket authoring, `ticket-reviewer-design`, and `ticket-handler` promotion

**First made concrete at promotion: 8/23 (35%).** Broad directional wording (`'fail-open'`, `'strictly read-only'`, etc.) existed in `~18/23`. The cases where a concrete guard spec was first fixed at promotion or `ticket-handler` `auto-confirmed` were **`8/23 (35%)`**: pre-router `343eba1b`, `fs_cache_guard` `(2803)-(2812)` `b96172c7`, `mockup.go` 3+3 rounds `aa0ea230`, `holderhub` `(6469)` `b539bb41`.

**Important blind spot, ticket review skipped.** Many recent 12/22 bug and small tickets (`holderhub`, `loop-race`, `whiteboard-first`, `telemetry`) passed with **`sage-review-design: skipped`**. A rubric placed only in ticket review does not run at all on real bug and small-ticket paths.

### 4.3 Data-driven `(6624)` conclusion and recommendation change (a → b)

**Recommended: `(6624)` option b. Put the rubric in code review; ticket review gets only a thin checklist.**

Because **95% (initial implementation 65% + code-review ping-pong 30%)** of real code guards pass the code-review gate, the main placement of the rubric (guard cost, false-positive radius, no silent failure) belongs in **`code-reviewer.md` + `code-review-correctness.md`**.

`ticket-reviewer-design.md` gets no new `resolution: missing` promotion rule (it would increase owner rounds). It gets only a **thin 4~6-line checklist** confirming that each guard states `fail-open/closed`, an observability signal, and its false-positive radius (`(6624)` **option `b`**; `ticket-handler.md` unchanged).

## 5. Verbatim rubric draft v1 (`p208`; basis `(6624)=b`, `(6625)=ok`)

### File 1: `agents-plugin-wsflow/rsrc/code-reviewer.md` (shared base, 2 insertions)

**Insertion A**: in `### Review Gates`, immediately after the line-38 `Cross-OS semantics` bullet; Gate 1~3 numbering kept.

```markdown
- **Added or tightened guards:** [Correctness] when the diff introduces or tightens a guard, validation, rejection, or fallback, accept it by default if it stays within the stated spec and surrounding boundary. Raise an Important finding (Critical on data loss, compatibility break, or security breach) if it silently drops, skips, or fails closed on valid work outside an intended no-op or cancellation path without a visible error or diagnostic signal, or if its false-positive blast radius blocks valid surrounding paths—preventing opaque happy-path regressions from defensive overreach. Skip when the diff adds or tightens no guard, and keep Gate 2 accounting for removed guards.
```

**Insertion B**: in `### Severity`, a new paragraph immediately after the line-50 `Cap at Minor...`.

```markdown
Before proposing a new or tightened guard, check, or fallback as a blocking finding, verify that it prevents a concrete defect rather than speculative insurance, keeps failures visible (never silently dropping or skipping valid work), and keeps false-positive blast radius and added complexity proportionate to the risk; otherwise omit it or cap it at Minor (unless it guards a Critical security or data-loss invariant) to avoid compounding defensive complexity. Where fixing a concrete defect would alter user-visible fail-open or fail-closed behavior beyond the stated authority, state the behavior trade-off in the finding rather than prescribing a silent skip or unrequested block.
```

### File 2: `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md` (partition pointer, replace lines 22 and 25)

**Item 2 (line 22), Before:**

```markdown
2. Error paths: all failure modes handled and errors propagated; resource retention on error paths -> Performance partition.
```

**After:**

```markdown
2. Error paths and silent failures: concrete failure modes handled with visible errors or diagnostics rather than silent drops or unlogged skips (outside intended no-op or cancellation paths); apply the shared **Added or tightened guards** gate and **Severity** guard-cost calibration when flagging missing checks or reviewing new guards; resource retention on error paths -> Performance partition.
```

**Item 5 (line 25), Before:**

```markdown
5. Edge cases: empty, zero, max, unexpected input shapes, and correctness under concurrency (deadlock, lost update, torn read); lock hold time, contention, and throughput -> Performance partition.
```

**After:**

```markdown
5. Edge cases: empty, zero, max, unexpected input shapes, and correctness under concurrency (deadlock, lost update, torn read) reachable under the stated spec or surrounding resilience bar rather than speculative guard layers; lock hold time, contention, and throughput -> Performance partition.
```

**Compliance notes**

- `skill-authoring.md`: every new rule states a scope trigger, a low-cost default (accept proportionate guards; omit speculative suggestions or cap at Minor), an escalation condition, and a one-clause failure rationale, and duplicate placement was removed.
- `shipped-surface-boundary.md` and existing test pins: zero repository-specific names or tokens; consistent with the existing `Gate 2` (accounting for removed guards) and the `review-handler.md:106` Minor-cap exception clause.
- Note: the 4~6-line thin checklist for `ticket-reviewer-design.md` under `(6624)=b` was excluded from this panel on request and is to be included when the ticket body is written.

## 6. Shortened rubric draft v2 (`p210`)

About 30~40% shorter than v1 (`p208`).

**Improvements**

- Long nested subordinate clauses, semicolons, and parenthetical exceptions were split into 10~25-word sentences so both people (English and non-English speakers) and LLM reviewers can read them at a glance.
- Scope trigger, low-cost default, escalation condition, failure rationale, `Gate 2` preservation, and `shipped-surface-boundary` compliance are all kept.

### File 1: `agents-plugin-wsflow/rsrc/code-reviewer.md` (shared base, 2 additions)

**Addition A, `### Review Gates`** (below line-38 `Cross-OS semantics`; 77 words → **46 words**):

```markdown
- **Added or tightened guards:** [Correctness] accept new or stricter guards by default. Flag one as Important if it silently drops or skips valid work (outside intended no-ops or cancellation), or if false positives break valid callers—preventing silent happy-path regressions. Skip if no guard was added or tightened; Gate 2 still covers removed guards.
```

**Addition B, `### Severity`** (immediately below line-50 `Cap at Minor...`; 92 words → **67 words**):

```markdown
Only block to demand a new guard when it fixes a concrete defect, keeps failures visible, and is cheaper in complexity and false-positive risk than the bug. Otherwise omit it or cap it at Minor (except Critical security or data-loss invariants) to prevent defensive bloat. If a fix alters user-visible fail-open/fail-closed behavior beyond the spec, state the trade-off instead of prescribing a silent skip or new block.
```

### File 2: `agents-plugin-wsflow/rsrc/code-review-correctness/code-review-correctness.md` (correctness partition pointer, replace lines 22 and 25)

**Item 2 (line 22, 48 words → 29 words):**

```markdown
2. Error paths: real failures produce visible errors or diagnostics instead of silent drops or skips (apply the shared **Added or tightened guards** gate and **Severity** guard-cost rule); resource retention -> Performance partition.
```

**Item 5 (line 25, 37 words → 29 words):**

```markdown
5. Edge cases: empty, zero, max, unexpected inputs, and concurrency bugs (deadlock, lost update, torn read) reachable under the spec or surrounding bar; lock hold time, contention, and throughput -> Performance partition.
```

## Operational prescriptions (summary)

1. Place the guard-cost / false-positive / silent-failure rubric primarily in `code-reviewer.md` + `code-review-correctness.md` (95% of guards pass the code-review gate).
2. Keep `ticket-reviewer-design.md` to a thin 4~6-line checklist (`fail-open/closed`, observability signal, false-positive radius); add no new `resolution: missing` promotion rule.
3. Do not auto-confirm guards that change user-visible `fail-open` / `fail-closed` behavior as `autonomous`; escalate as `missing`/`policy`.
4. Leave `ticket-handler.md` unchanged.
5. Do not rely on ticket review alone: recent bug and small tickets skip it (`sage-review-design: skipped`).
