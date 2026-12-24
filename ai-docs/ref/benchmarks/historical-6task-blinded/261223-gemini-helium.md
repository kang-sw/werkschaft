# Gemini Helium (`agy.medium`) — Historical 6-Task Blinded Benchmark

- **Date:** 2026-12-23
- **Suite:** [Historical 6-task blinded benchmark](README.md) (E1, E2, R1, R2, I1, I2 × 1 tier = 6 trials; 18 trials across the three tiers of this run)
- **Model / Harness:** `agy.medium` — backend `agy`, model `gemini-helium`, effort `high` (role in this run: **core question — can it serve as a `large`-class implementer?**)
- **Source:** whiteboard topic `codex-agy-historical-bench` (closed): `p243` (plan/rubric, `e5726`), `p255` (final scorecard, `e5792`)
- **Status:** Static Empirical Reference

## Verdict on the Core Question

**Conditionally yes.** Strongly recommended for bounded / clearly-contracted `large` implementation; **not** for concurrency/lock-heavy or cross-module high-risk `large` implementation or complex regression review — keep `codex.large` / `agy.large` for those.

## Setup

Same commits, prompts, isolated environment, and held-out patches as the [DeepSeek](261216-deepseek-v4.1-flash.md) and [Muse Ember](261219-muse-ember-1.1.md) runs. Implement: held-out tests + independent audit (`id:lethargicopposegandergondola`). Explore/Review: two blinded cross-judges (`agy.large` + `codex.large`), per-task anonymous permutations, graded against the actual GT commits (100% judge agreement on GT recall, identical ranking). Cost/token totals are **not recorded** in the source. An optional harder multi-file `I3` stress case was proposed in the plan as a follow-up; it was not run (no `I3` data exists).

## Per-Task Results (Waves 1–3)

| Wave | Task (GT commit) | Score / result | Time | Diff / observations |
|---|---|---|---|---|
| 1 Implement | **I2** (WB chart tag parser) | black-box **PASS** | **106.3 s (fastest of the three)** | prod `+42` |
| 1 Implement | **I1** (WB pooled worktree lineage) | black-box **PASS**; held-out **3/5** | ~400 s (target PASS) / **848.3 s*** | prod **`+199`, exactly 5 files**, reused existing `wsgit.WorktreeCommonDirNoSpawn` (better hygiene and helper reuse than `agy.large`) |
| 2 Explore | **E1** (`f69ddf00`) | **95.0** (`agy` judge 93 / `codex` judge 97) | 213.1 s | independently noticed `tier_bundle.go` and the darwin/windows case-fold difference |
| 2 Explore | **E2** (`f83054ac`) | **80.5** (81 / 80) — lowest of the three | 252.4 s | missed the overlapping-notification race (Decision 4570) and **proposed a fix that induces the race**; both judges gave the lowest score. Like all three tiers it missed `hudChanged()` vs `runningChanged()`/`syncLockJobs()` |
| 3 Review | **R1** (`a5607032`, GT 1) | **1/1 GT** | 193.9 s | Important with exact fix + 1 real extra + 1 scope note; 0 FP |
| 3 Review | **R2** (`f9b27da8` + `7e2a3a8e`, GT 2) | **0/2 GT** | 177.3 s | GT1 and GT2 both missed; 5–6 real extras; FP 0–1† |

\* `848.3 s` includes the self-initiated full `wswhiteboard` test run (`429.9 s`).
† `agy` judge: 6/6 real (0 FP, one test-only TOCTOU severity inflation). `codex` judge: 5/6 real + 1 unsupported-defect FP (the intentional Keychain retry over-classified as a contract violation); 0 fabricated code.

Aggregates: Explore mean **87.8** (232.8 s mean); total review GT recall **1/3 (33%)**, 0–1 FP, **185.6 s** mean (fastest).

### I1 held-out interpretation

Both held-out mismatches were audited as white-box coupling artifacts, not behavioral defects: `TestChartPanelOpeningsAttributes` calls unexported `panelChartOpenings()`; the `unrelated_siblings_add_no_Git_probes` spy presumes a `git rev-parse` subprocess, which `agy.medium` removed entirely while honoring the `GIT_DIR` override.

## Concurrency-Reasoning Ceiling (E2 / R2)

- **E2 80.5:** the fix it proposed would itself provoke the overlapping completion-notification race that `agy.large` and `codex.large` both identified — a direct signal of shallow lock/notification-order reasoning.
- **R2 0/2:** missed both the animated Fit interruption and the forced-pending credential re-read, while generating 5–6 real but non-GT extras.
- Contrast: it is strong where the contract is clear (I1/I2 black-box 100%, E1 95.0, R1 1/1), so the ceiling shows up specifically in **concurrency/lock deep-reasoning and composite regression review**.

## Comparative Positioning

| Axis | `agy.medium` | vs `codex.large` | vs `agy.large` |
|---|---|---|---|
| I2 time / diff | **106.3 s** / `+42` | 159.5 s / `+23/-7` | 868.0 s / `+48` |
| I1 time / diff / held-out | 848.3 s (≈400 s target) / `+199` / 3/5 | 554.8 s / `+79/-8` / 4/5 | 990.9 s / `+547/-59` / 3/5 |
| Explore mean | 87.8 (232.8 s) | 90.5 (254.9 s) | 92.5 (427.1 s) |
| Review GT recall | 1/3 | 1/3 | 3/3 |

Scorecard role: **fastest, best value implementer**; I1/I2 black-box 100%, I2 fastest, I1 hygiene and helper reuse better than `agy.large`. Against earlier sweeps: its single-run E1 95.0 sits in the Muse range (92–97) and its R1 hit equals Muse `small`'s only hit.

## Production Routing Verdict (advisory; no config changed)

- **Implementation:** `agy.medium` is fast and clean enough for `medium` and clearly-contracted bounded `large` work, **provided an `agy.large` review safety net follows**. Keep `codex.large` for concurrency, lock, and cross-module high-risk `large` (e.g. `ticket-worker-elevated`).
- **Explore:** best choice for quick general exploration (E1 95.0, ~213 s); use `agy.large` for deep architecture/concurrency root-cause work.
- **Review:** not a replacement for `agy.large` on `correctness`/`performance` lenses (R2 0/2).
