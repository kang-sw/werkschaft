# Gemini 4 Neon (`agy.large`) — Historical 6-Task Blinded Benchmark

- **Date:** 2026-12-23
- **Suite:** [Historical 6-task blinded benchmark](README.md) (E1, E2, R1, R2, I1, I2 × 1 tier = 6 trials; 18 trials across the three tiers of this run)
- **Model / Harness:** `agy.large` — backend `agy`, model `gemini-4-neon`, effort `high` (role in this run: comparison tier)
- **Source:** whiteboard topic `codex-agy-historical-bench` (closed): `p243` (plan/rubric, `e5726`), `p255` (final scorecard, `e5792`)
- **Status:** Static Empirical Reference

## Headline

The only model/tier in the entire historical benchmark (including `codex.large`, `agy.medium`, all four Muse Ember tiers and all four DeepSeek tiers) to reach **R1+R2 GT 3/3 (100%) with 0 false positives**, and the top explorer (E1 98.5 / E2 86.5). Trade-off: slowest and least concise implementer (I1 990.9 s, `+547/-59` across 7 files; I2 868.0 s; on average 2.5–3.4× slower).

## Setup

Same commits, prompts, isolated environment, and held-out patches as the [DeepSeek](261216-deepseek-v4.1-flash.md) and [Muse Ember](261219-muse-ember-1.1.md) runs. Implement: held-out tests + independent audit (`id:lethargicopposegandergondola`). Explore/Review: two blinded cross-judges (`agy.large` + `codex.large`), per-task anonymous permutations (A/B/C), graded against the actual GT commits (judges agreed 100% on GT recall and ranking). Cost/token totals are **not recorded** in the source.

## Per-Task Results (Waves 1–3)

| Wave | Task (GT commit) | Score / result | Time | Diff / observations |
|---|---|---|---|---|
| 1 Implement | **I2** (WB chart tag parser) | black-box **PASS** | **868.0 s*** | prod `+48` |
| 1 Implement | **I1** (WB pooled worktree lineage) | black-box **PASS**; held-out **3/5*** | **990.9 s** | prod **`+547/-59`, 7 files**: spread into `server.go`/`worktree_lease.go` and **re-implemented helpers** rather than reusing existing ones |
| 2 Explore | **E1** (`f69ddf00`) | **98.5** (`agy` judge 98 / `codex` judge 99) — top | 413.9 s | the only tier to name both real non-canonical call sites to fix (`hosted_cli.go`, `tier_bundle.go`) |
| 2 Explore | **E2** (`f83054ac`) | **86.5** (90 / 83) — top | 440.3 s | caught the overlapping-notification race (Decision 4570); missed `hudChanged()` vs `runningChanged()`/`syncLockJobs()` like the others |
| 3 Review | **R1** (`a5607032`, GT 1) | **1/1 GT** | 717.7 s | Important with exact fix + 2 real extras + 1 scope note; 0 FP |
| 3 Review | **R2** (`f9b27da8` + `7e2a3a8e`, GT 2) | **2/2 GT** | 546.1 s | GT1 `Fit` [Minor, partial fix] + GT2 forced-fetch re-read [Important, exact fix] + 4 real extras; 0 FP |

\* Per the scorecard, `*` marks the agent's voluntary full `wswhiteboard` test run time inclusion (`agy.large`: `364.1 s`); the source places the `*` on the I2 time and on the I1 held-out count, and does not state which of the two it applies to individually.

Aggregates: Explore mean **92.5** (427.1 s mean); total review GT recall **3/3 (100%)**, **0 FP**, 631.9 s mean.

### I1 held-out interpretation

The two held-out mismatches were audited as white-box coupling artifacts, not behavioral defects: `TestChartPanelOpeningsAttributes` calls unexported `panelChartOpenings()`; the `unrelated_siblings_add_no_Git_probes` spy presumes a `git rev-parse` subprocess, which `agy.large` removed entirely while honoring the `GIT_DIR` override.

## Unique Review Recall vs Slowest / Least Concise Implementation

| Dimension | `agy.large` | Closest alternative |
|---|---|---|
| Review GT recall (R1+R2) | **3/3, 0 FP** | `codex.large` 1/3, `agy.medium` 1/3 (0–1 FP); best Muse/DeepSeek tier-sweep recall 2/12 |
| R1 + R2 mean time | 631.9 s | 210.3 s (`codex.large`), 185.6 s (`agy.medium`) |
| I1 diff | `+547/-59`, 7 files, helpers re-implemented | `codex.large` `+79/-8`, 5 files |
| I1 time | 990.9 s | 554.8 s (`codex.large`) |
| I2 time | 868.0 s | 106.3 s (`agy.medium`) |

The review quality is bought with roughly 3× review latency and a heavy-handed implementation style; hence its best use is as the review/explore tier, not as an implementer.

## Comparative Positioning

| Axis | `agy.large` | vs `codex.large` | vs `agy.medium` |
|---|---|---|---|
| Explore mean | **92.5** (427.1 s) | 90.5 (254.9 s) | 87.8 (232.8 s) |
| Review GT recall | **3/3** | 1/3 | 1/3 |
| I1 time / diff | 990.9 s / `+547/-59` | 554.8 s / `+79/-8` | 848.3 s / `+199` |
| I2 time / diff | 868.0 s / `+48` | 159.5 s / `+23/-7` | 106.3 s / `+42` |

Earlier sweeps for context: Muse Ember explore range 86–97, best Muse review recall `1/3` for a single tier (`large` `0/3`); see [README](README.md) cross-model table.

## Production Routing Verdict (advisory; no config changed)

- **Review (`code-review-*:large`):** strongly recommended to keep `agy.large` for core `correctness`/`performance` lenses (only 3/3, 0 FP); combine with `codex.large` where useful.
- **Explore (deep):** use for deep architecture and concurrency root-cause analysis (E1 98.5, E2 86.5); use `agy.medium` for fast general exploration.
- **Implement:** not the preferred implementer given latency and diff sprawl; prefer `agy.medium` (bounded) or `codex.large` (high-risk).
