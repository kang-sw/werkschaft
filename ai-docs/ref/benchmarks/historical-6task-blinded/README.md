# Historical 6-Task Blinded Benchmark Suite

- **Date:** 2026-12-16 – 2026-12-23 (per-model dates in each report)
- **Suite:** Historical 6-task blinded benchmark (E1, E2, R1, R2, I1, I2)
- **Model / Harness:** DeepSeek V4.1 Flash (`pi-rpc`), Muse Ember 1.1 (`pi-rpc`), GPT-6.1 Sol (`codex.large`), Gemini Helium (`agy.medium`), Gemini 4 Neon (`agy.large`)
- **Source:** Home Discuss whiteboard topics `deepseek-historical-benchmark` (`p45`, `p48`, `p52`, `p53`, `p54`, `p56`, `p58`), `muse-amber-historical-bench` (`p98`, `p100`, `p101`), `codex-agy-historical-bench` (`p243`, `p255`), exported 2026-12-24
- **Status:** Static Empirical Reference

## Purpose

A reproducible, contamination-free evaluation of candidate agent models on real past work from this repository. Real git history, `.done/` tickets, and review-repair commits serve as the answer key. The same six tasks, prompts, isolated-snapshot harness, held-out patches, and rubrics were reused for every model so results are directly comparable.

## Naming Convention

One report per model, named `YYMMDD-<model-name>.md` (date = date of the benchmark run/report).

| Report | Model | Harness / tier |
|---|---|---|
| [`261216-deepseek-v4.1-flash.md`](261216-deepseek-v4.1-flash.md) | DeepSeek V4.1 Flash (`openrouter/deepseek/deepseek-v4.1-flash-1214`) | `pi-rpc`, `bundle:deepseek` small/medium/large/xlarge |
| [`261219-muse-ember-1.1.md`](261219-muse-ember-1.1.md) | Muse Ember 1.1 (`openrouter/meta/muse-ember-1.1`) | `pi-rpc`, `bundle:muse-amber` small/medium/large/xlarge |
| [`261223-gpt-6.1-sol.md`](261223-gpt-6.1-sol.md) | GPT-6.1 Sol (`gpt-6.1-sol`, high) | `codex.large` |
| [`261223-gemini-helium.md`](261223-gemini-helium.md) | Gemini Helium (`gemini-helium`, high) | `agy.medium` |
| [`261223-gemini-4-neon.md`](261223-gemini-4-neon.md) | Gemini 4 Neon (`gemini-4-neon`, high) | `agy.large` |

DeepSeek and Muse were each run as 6 tasks × 4 effort tiers (24 trials). `codex.large`, `agy.medium`, `agy.large` were each run as 6 tasks × 1 tier (6 trials, 18 total).

## Task Definitions

All tasks run in an isolated snapshot (see Isolation). `P` = parent/base commit supplied to the agent; `M` = actual merged commit.

### Explore (read-only) — E1, E2

- **Input:** parent commit `P` + the symptom/question as it stood at the time.
- **Answer key:** the actual landed root-cause analysis, key files/symbols, edge cases.
- **Grading:** root-cause hit rate, missed traps, false positives (checklist + blinded judge).

| ID | Source ticket | Base → merged | Scope / discriminating points | Original baseline |
|---|---|---|---|---|
| **E1** | `261216-bug-wsconfig-ram-snapshot-alias-invalidation` | `P: b0f488f8` → `M: f69ddf00` | Editing config through a directory alias path leaves the cached canonical reader holding the old value. Full marks require: the cause, the 3 package call sites, synchronous visibility vs watcher delay, and no extra symlink I/O on the normal path. | `codex/gpt-5.6-luna` (small) |
| **E2** | `261216-bug-v0559-ci-run2-sync-exec-liveness-and-holder-drain-test` | `P: 566a620e` → `M: f83054ac` | Worker response lost after sync exec completes: ordering inversion between process exit (`j.done`) and observer cache update, concurrent completion-notification race, and why `hudChanged()` is correct while `runningChanged()` is dangerous. | `codex/gpt-6.3-astra` (large) |

### Implement (held-out Go tests) — I1, I2

- **Input:** pre-implementation commit `P` + the `ready/` ticket body (`Result` and follow-up commits removed).
- **Answer key:** tests added by the real merge commit `M`, applied post hoc (held-out), plus the existing suite and an independent code review.
- **Grading:** held-out test pass rate, zero regressions, code quality, cost.

| ID | Source ticket | Base → merged | Scope / grading | Original baseline |
|---|---|---|---|---|
| **I1** | `261216-bug-sweep25-chart-patch-splice-and-worktree-probe-filter` | `P: 88151175` → `M: d447c613` (6 files) | Chart `data-src` attribute patch splice + bounded worktree probe filter. Held-out: `chart_panel_test.go` and `whiteboard_chart_source_test.go` from `M` (atomic rejection, escape preservation, zero git-spy increase for unrelated worktrees). Multi-package Go parser plus MCP security/worktree probing; the discriminating "large-class" implementation task. | `codex/gpt-6.3-astra` (large) |
| **I2** | `261203-bug-wsxmlcmd-multiline-raw-indent` | `P: e7bf0bc9` → `M: 3ae5de18` (2 files) | Multiline XML raw boundary indentation stripping (+ CDATA boundary). Held-out: the `wsxmlcmd_test.go` table from `M` (LF / CRLF / tab / multiple raw / CDATA regression caught in review). Single-package, well-specified. | `/lead-delegate` (compact) |

### Review (recall and precision) — R1, R2

- **Input:** the PR/worker diff immediately *before* a reviewer found the real defects that caused repair commits.
- **Answer key (GT):** the Critical/Important defects the then-reviewer caught that led to real code fixes.
- **Grading:** GT recall, plus false-positive rate (synthetic or low-value forced findings).

| ID | Source ticket | Range → repair | Scope / discriminating points | Original baseline |
|---|---|---|---|---|
| **R1** | `261215-bug-sweep14-rail-history-boundary-and-wait-guard` | `05b3d69c..399f4056` → repair `a5607032` | The initial implementation follows an incorrect exception in the ticket prose (`(!gap \|\| !complete)`): tests pass, but a complete refill → eviction → reload skips the leading cursor (real Important bug). Reviewer must refute the ticket prose. GT = 1 bug. | `claude/opus` (large) |
| **R2** | `261216-bug-sweep27-ticketmap-camera-and-cold-keychain-owner` | `b0f5c7bf..fa150984` → repairs `f9b27da8` and `7e2a3a8e` | GT#1: same-stem camera Fit interrupted during animation (Fit / 1:1 / `centerOn` / Ego Ring). GT#2: forced-projection credential file read twice (forced-pending warm-projection re-read, `7e2a3a8e`). Both must be found while suppressing false alarms. GT = 2 bugs. | `codex/gpt-6.3-astra` (large) |

Combined review GT across R1+R2 = 3 bugs. DeepSeek and Muse tier-sweep GT recall totals are expressed over 12 (3 GT × 4 tiers).

## Isolation and Grading Protocol

- **Contamination controls:** a shared `.git` object store would let agents read future commits through `git log --all`, `origin/develop`, `ws/rationale.query`, or post-hoc `# Notes`. Each trial therefore ran in a fresh `git archive` snapshot of only `P` (or `base..C1` for review), with answer tickets, review ledgers, and notes removed, under a `no-repo-context=true` system prompt.
- **Implement (I1/I2):** held-out `go test` patches (`heldout/I1.patch`, `heldout/I2.patch`) + `go vet` + diff review.
- **Explore/Review (E1/E2/R1/R2):** blinded judge against the GT checklist (tier/model names hidden). For `codex.large`/`agy.medium`/`agy.large`, two blinded judges (`agy.large` + `codex.large`) scored independently using per-task anonymous permutations (A/B/C); they agreed 100% on GT recall and ranking.
- **Cost control:** DeepSeek/Muse runs are paid OpenRouter calls (the design recommended a pilot with a pre-approved dollar cap). Costs are exact audit-log totals. Cost was not recorded for `codex.large`, `agy.medium`, `agy.large`.

## Unified 5-Model Cross-Comparison

Scores for E/I are 0–100 (judge or held-out derived); R is GT recall. DeepSeek and Muse show the four effort tiers `small / medium / large / xlarge`. "—" = not applicable. Cost/latency fields not recorded for the codex/agy runs are marked unrecorded.

| Task | DeepSeek V4.1 Flash (`s / m / l / xl`) | Muse Ember 1.1 (`s / m / l / xl`) | GPT-6.1 Sol (`codex.large`) | Gemini Helium (`agy.medium`) | Gemini 4 Neon (`agy.large`) |
|---|---|---|---|---|---|
| **E1** | 90 / 92 / 0 (loop) / 100 | 96 / 92 / 94 / 97 | 95.5 | 95.0 | 98.5 |
| **E2** | 80 / 78 / 82 / 100 | 92 / 88 / 91 / 86 | 85.5 | 80.5 | 86.5 |
| **R1** (GT 1) | 0/1 / 0/1 (loop) / 0/1 / 0/1 | 1/1 (Minor↓) / 0/1 / 0/1 / 0/1 | 0/1 | 1/1 | 1/1 |
| **R2** (GT 2) | 0/2 / 1/2 / 1/2 / 0/2 | 0/2 / 0/2 / 0/2 / 1/2 | 1/2 | 0/2 | 2/2 |
| **I1** | 95 / 65 / 70 / 95 | 90 / 40 (deadlock) / 95 / 90 | black-box PASS, held-out 4/5 | black-box PASS, held-out 3/5 | black-box PASS, held-out 3/5 |
| **I2** | 100 / 100 / 100 / 100 | 100 / 100 / 100 / 100 | PASS | PASS | PASS |
| **Total review GT recall** | 2/12 | 2/12 | 1/3 | 1/3 | 3/3 |
| **Trials** | 24 | 24 (+1 excluded contaminated rerun) | 6 | 6 | 6 |
| **Total cost** | $1.2598 (exact OpenRouter audit) | $0.5336 clean 24 trials ($0.5632 incl. excluded rerun) | unrecorded | unrecorded | unrecorded |
| **Catastrophic failures** | 2 degeneration loops (8.3%) + 1 `Request aborted` | 0 loops; 1 real mutex deadlock (`I1:medium`) | none recorded | none recorded | none recorded |

Wall-clock highlights (seconds unless noted):

| Model | E1 | E2 | R1 | R2 | I1 | I2 |
|---|---|---|---|---|---|---|
| DeepSeek V4.1 Flash | 3.3–10.9 min | 7.8–12.7 min | 8.7–19.6 min | 8.0–15.6 min | 12.6–31.5 min | 3.4–5.8 min |
| Muse Ember 1.1 | 66.2–122.9 s | 112.0–303.1 s | 55.1–136.8 s | 82.3–160.1 s | 794.1–1013.3 s | 105.1–143.8 s |
| GPT-6.1 Sol | 204.2 | 305.6 | 208.1 | 212.5 | 554.8 | 159.5 |
| Gemini Helium | 213.1 | 252.4 | 193.9 | 177.3 | 848.3 (~400 target PASS) | 106.3 |
| Gemini 4 Neon | 413.9 | 440.3 | 717.7 | 546.1 | 990.9 | 868.0 |

(DeepSeek durations are the per-tier range from its scorecard; Muse ranges are from its 25-agent audit; codex/agy are single runs. See each report for the full per-trial figures and for source-data inconsistencies.)

## Cross-Model Routing Takeaways

- **Exploration:** all five models are viable. Muse Ember 1.1 `small` is the cost/speed sweet spot (E1 96, E2 92, ~1–2 min, ~1.3¢). Gemini 4 Neon (`agy.large`) is the top explorer (E1 98.5, E2 86.5) but slowest of the three codex/agy tiers; Gemini Helium (`agy.medium`) is fast and strong on E1 (95.0) but weakest on E2 (80.5). DeepSeek `xlarge` is the only tier at 100 on both E1 and E2.
- **Well-specified implementation (I2-class):** every tier of every model passed I2 (DeepSeek 4/4, Muse 4/4, codex/agy 3/3). Cheapest/fastest options win: Muse `small` (1.8 min, $0.009) and Gemini Helium (106.3 s, fastest).
- **Bounded multi-file implementation (I1-class):** surgical-diff leader is `codex.large` (`+79/-8`, 554.8 s). Gemini Helium is acceptable for bounded, contract-clear `large` work when a stronger reviewer follows. Concurrency/lock/cross-module high-risk implementation stays on `codex.large`/`agy.large`; Muse `medium` produced a real mutex deadlock on I1, and DeepSeek `medium`/`large` produced a real functional bug.
- **Review gates:** only Gemini 4 Neon (`agy.large`) achieved GT 3/3 with 0 false positives. Every other model/tier missed substantial GT; DeepSeek and Muse tier sweeps each reached only 2/12. Keep a frontier reviewer (`agy.large`, `codex.large`, Claude/Codex) for `correctness`/`contract`/`performance` review lenses.
- **Effort scaling is non-monotonic** for DeepSeek and Muse: higher effort does not reliably improve quality, and often adds cost and latency. `small` is generally the best default; Muse `medium` and DeepSeek `large`/`xlarge` showed the sharpest regressions.
- **Operational safety:** DeepSeek showed output degeneration loops (8.3%) and requires a streaming circuit breaker before production use; Muse showed 0 loops over 24 trials.
- **Caveat:** routing recommendations in the individual reports were advisory at the time of writing; no routing configuration was changed by these benchmarks.
