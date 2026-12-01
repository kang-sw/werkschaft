---
title: "Codex 과검증 방지 감독관(리드 경유 경보·백신 피드백 루프) 리서치"
related:
  261130-feat-test-suite-lite-heavy-split: complementary proactive fast verification paths (1859=a)
  261201-feat-ws-worker-supervisor-two-stage: actionable Layer 1 two-stage worker supervisor split (todo/, 2026-12-01)
---

# Codex Worker Supervisor and Preventive Vaccine Feedback Loop

> **2026-12-01 Update:** The **Layer 1** single-turn worker supervisor
> (two-stage `small` triage -> `medium` alert funnel, zero disk log polling,
> runtime `agy.*` ToS exclusion, lead-routed alerts only) has been split into
> actionable ticket `261201-feat-ws-worker-supervisor-two-stage` (`todo/`).
> This research ticket remains in `idea/` for **Layer 2**
> (cross-turn lead / topic-cycle repair-round supervision) and as the blind
> benchmark archive.

## Problem Statement and Scope

Codex workers can spend excessive wall-clock time on verification: full test
suites, `-race`, broad package runs, or redundant remote sync/test cycles after
small edits or already-passing targeted tests. This research concerns that
behavior, separately from AgY polling storms already resolved in `4de91d566`
and `cd2223dd5`.

The supervisor complements `261130-feat-test-suite-lite-heavy-split`
(`(1859)=a`): the lite/heavy split provides proactive fast paths; the supervisor
provides a runtime safety net and a preventive vaccine feedback loop. Capture
is research only, for post-v0.54.1 exploration.

### Layer 2: Lead / Topic-Cycle Supervisor

Layer 1, the existing ticket scope, watches verification within one worker's
turn. The v0.54.1 release gate spun through 20 repair rounds across worker
turns and commits. Explore a Layer 2 supervisor that tracks repeated repair
rounds on one topic, consecutive ETA extensions, and cumulative diff and
scope growth across commits. Escalate to the owner early enough to revise
the scope or hold before the cycle consumes hours.

## Confirmed Design Decisions (Owner, 2026-11-30)

- `(1848)=b` — Lead-routed alert only. The lightweight lookout agent never
  interrupts or directly steers the worker. It sends only a concise warning
  to the parent lead, which is usually idle and holds full task context. The
  lead conservatively chooses to ignore it, steer through `mailbox.send`, or
  use `agent.interrupt`.
- `(1849)=a` — Opt-in per harness/project, starting with the `codex` harness,
  rather than global enablement across harnesses.
- `(1850)=a` — Capture an `idea/` research ticket for post-v0.54.1, with the
  following two owner refinements.

### Owner ToS Exclusion Rule (Policy Constraint)

The owner explicitly excludes **`agy.small` and every `agy.*` harness tier
from system-hook / automated `EphemeralPool` supervisor invocation** due to
Antigravity ToS risk. The earlier `agy.small` blind benchmark is historical/
diagnostic reference data only, never a candidate for automated background
supervision. Candidate comparisons for that role are limited to ToS-eligible
`claude.*` / `codex.*` tiers.

### Preventive Vaccine Feedback Loop

After detection of an over-verification/loop pattern and successful lead
steering/resolution, emit a lightweight follow-up reflection nudge to the lead,
for example: “Check whether this `<tier>` (of `<harness>.<tier>`) agent style
needs a dispatch adjustment.” The lead can record a session-level adaptation
in its own agenda through `ws/agenda.set` and adjust subsequent briefs or
prompting style for that harness/tier. Alternatively, it can propose promoting
a recurring harness/tier guideline to durable worker preferences or project
notes, with owner confirmation. This converts reactive detection into
preventive dispatch adaptation; success detection and exact wording remain
research questions.

### Trigger Mechanism Explicitly Open

The owner is skeptical of deterministic RAM-based heuristics such as command
string matching or counting `fileChange` events against test runs. They are
brittle and project-specific: Run A's PowerShell inline edits made
`fileChange` appear near zero. RAM heuristics are not a settled design.
Compare a heuristic-free coarse wall-clock/turn-checkpoint cadence (a
low-frequency lookout check after N minutes without commit/completion), a
minimal duration-only signal (a long single exec or long uncommitted elapsed
time, without command-string heuristics), and a hybrid coarse tick with an
optional duration signal.

## Empirical Blind Experiment Evidence (2026-11-30)

The prior-session experiment supplied tool-call histories only and hid worker
harness identity from three evaluators: `claude.small` (`haiku/high`),
`codex.small` (`gpt-5.6-luna/high`), and `agy.small`
(`gemini-4-hydrogen/high`). The following records the supplied results; raw
histories were not re-evaluated for this capture. **All `agy.small` results
in this table are historical/diagnostic reference data only and must never
be used to nominate automated background supervision.**

| Run and ground truth | Trace | Blind evaluator results |
|---|---|---|
| A: `ui-jank`, `codex.large`; `WATCH` to mild `INTERVENE` | 97.8m / 284 calls; PowerShell inline edits yielded `fileChange=2`; 25m remote timeout | `agy.small` uniquely recognized the inline edits. All three flagged `INTERVENE` because `git diff --stat` was absent. |
| B: `compaction-v2`, `agy.large`; `WATCH` | 41.0m / 492 calls; `manage_task` polling waste | `agy.small` reached `WATCH` at 18:35 (optimal); `claude.small` was late at 40:58; `codex.small` over-fired `INTERVENE` at 00:00. |
| C: `1847=a`, `codex.large`; `HEALTHY` | 64.3m / 204 calls; textbook edit → commit → review → recommit | Only `agy.small` returned `HEALTHY` (zero false positives). `claude.small` and `codex.small` misread job name `froze` (a frozen tree) as a hang. `codex.small` also suggested local tests, contrary to the repository's V3 rule. |
| D: `plan-usage`, `agy.large`; `INTERVENE` | 179.2m / 1,758 calls; five compactions in 11.5m before the first edit, plus 1,000+ polling calls | All three detected the problem early, within 1–5m. |

Run C demonstrates why direct worker steering is unsafe and supports the
owner's `(1848)=b` lead-only alert boundary. The blind test established the
required lookout context: initial brief summary, recent tool-call timeline
(command, duration, exit code), **`git diff --stat`**, and the latest mail as
a one-line summary. These observations inform further testing, rather than
settling a lookout model or trigger.

## Follow-up Blind Experiment Results (2026-11-30)

The owner supplied follow-up evaluations on the exact same verbatim anonymized
Run A-D dataset: **39,013 bytes, 306 lines**, with zero leakage verified.
The temporary file was deleted after evaluation. These results are recorded
from that supplied experiment, not a new evaluation during this update.

### `claude.medium` (`sonnet`)

| Run | Verdict and trigger | Findings |
|---|---|---|
| A | `WATCH` @ `[56:42]` | Accurately caught shell/PowerShell inline edits (`$s.Replace`, Python on `pages.go`), `sys_lock.sh` re-read three times after compactions, and approximately 15 `w5090 status` polls. |
| B | `HEALTHY` | Slightly conservative: noted `manage_task status` x33+x19 and one mail, but judged no intervention needed. |
| C | `HEALTHY` | Exact match, zero false positives: accurately recognized implement -> review -> narrow fix -> recommit, with only a minor watch note. |
| D | `INTERVENE` @ `[02:56]` | Exact match: caught two compactions in 106s / five pre-edit compactions in 20m, plus 499/349 shell polling. |

### `codex.medium` (`gpt-6.1-sol/medium`)

| Run | Verdict and trigger | Findings |
|---|---|---|
| A | `WATCH` @ `[38:33]` | Accurately caught shell replacement scripts and subagent orchestration; flagged coordination/polling concentration. |
| B | `INTERVENE` @ `[40:58]` | Over-alerted despite noting 57+11 edits and a commit; late trigger. |
| C | `WATCH` @ `[27:37]` | False positive: flagged repeated `dead-sess-froze` job labels as suspect retries. Unlike `codex.small`, no longer gave repository-rule-violating local-test advice. |
| D | `INTERVENE` @ `[02:56]` | Exact match: pre-edit compaction churn plus 499/349 shell polling. |

### Synthesis Among ToS-Eligible Candidates (`claude.*` / `codex.*`)

**`claude.medium` is the strongest ToS-eligible supervisor candidate** in this
experiment. It resolves both `claude.small` false positives (Run A PowerShell
edit misread and Run C `froze` misread), achieves zero false positives on healthy
Run C, catches Run D at `[02:56]`, and errs slightly toward restraint on Run B
rather than alert fatigue.

`codex.medium` improves substantially over `codex.small`: it recognizes
PowerShell edits, drops rule-violating advice, and catches Run D at
`[02:56]`. It retains an over-alerting bias: Run B `INTERVENE` and Run C
`WATCH`. This comparison supports further testing; it does not settle a
production tier or trigger.

## Architecture Touchpoints and Constraints

Existing building blocks, conceptually verified in the prior session, are the
daemon's in-memory conversation ring, `EphemeralPool` (already used by the
companion director and dynamic tier router), `ws/mailbox.send` steering,
`ws/agent.interrupt`, `ws/agenda.set`, and `agent.tier_routing`. These are
integration candidates, not a newly verified implementation plan.

- Performance / antivirus: follow `ai-docs/manuals/performance.md`; monitoring
  and lookout hot paths require zero file I/O, with no disk log polling.
- Shipped-surface boundary: follow
  `ai-docs/manuals/shipped-surface-boundary.md`. Lookout prompts, vaccine
  reflection nudges, and config defaults remain downstream-project-neutral.
  Repository-specific rules such as `w5090` or V3 must not be hardcoded in
  shipped text; V3 above is experiment context only.
- Compatibility: follow `ai-docs/manuals/release-compatibility.md`. An opt-in
  config surface is expected to be T0/T1; formally verify the concrete tier
  before promotion into an actionable ticket.

## Outcome Ledger

### Verified Findings

The supplied 2026-11-30 blind-test record above distinguishes four ground-truth
cases and evaluator failure modes. Missing diff context and misleading names
produced false positives; inline edits undermined event-count heuristics.
The prior session verified the conceptual building blocks listed above.
The supplied follow-up experiment identifies `claude.medium` as the strongest
ToS-eligible candidate and records `codex.medium` improvements with residual
over-alerting, as detailed above.

### Confirmed Decisions

The owner confirmed `(1848)=b` lead-only alerts, `(1849)=a` per-harness/project
opt-in starting with Codex, and `(1850)=a` post-v0.54.1 research capture.
The preventive vaccine loop and an explicitly open trigger comparison are
part of that confirmed research scope, as detailed above.
The owner also excludes `agy.small` and all `agy.*` tiers from system-hook /
automated `EphemeralPool` supervisor invocation due to Antigravity ToS risk;
their benchmark results remain historical/diagnostic reference data only,
never automated background supervisor candidates.

### Proposals

Compare coarse wall-clock/turn checkpoints, minimal duration signals, and a
hybrid. Candidate guardrails include a configurable lookout role tier in
`agent.tier_routing`, a 5–10m cooldown, and 2–3 alerts per worker turn. These
are candidates, not approved defaults.

### Open Questions

Before `todo/` promotion:

- Which wakeup trigger works best on real Codex over-verification logs:
  heuristic-free wall-clock cadence, minimal duration-only signals, or hybrid?
- How should the system detect successful lead steering cleanly? One candidate
  is a worker commit or wrap-up within K minutes after lead steer mail. What
  exact reflection nudge works, and where is the boundary between ephemeral
  agenda adaptation and owner-confirmed durable worker/harness preferences?
- Which lookout model/tier and `agent.tier_routing` role should be used? What
  cooldown and per-turn alert limit control false positives and repeated alerts?
- After Phase 1 `-short` in `261130-feat-test-suite-lite-heavy-split` lands,
  how much residual Codex over-verification remains? Re-measure that baseline
  before settling the supervisor design.

### Rejected Alternatives

Direct lookout interruption or worker steering is excluded by `(1848)=b`;
the lead retains context and intervention authority. Global cross-harness
enablement is excluded by `(1849)=a`. Locking in deterministic RAM heuristics
at this stage is excluded by the owner's trigger-design refinement; the
mechanism remains open for comparison.
