# Muse Ember 1.1 — Historical 6-Task Blinded Benchmark (24 trials)

- **Date:** 2026-12-19
- **Suite:** [Historical 6-task blinded benchmark](README.md) (E1, E2, R1, R2, I1, I2 × 4 effort tiers = 24 clean trials, +1 excluded contaminated rerun)
- **Model / Harness:** `openrouter/meta/muse-ember-1.1` via `pi-rpc`; `bundle:muse-amber` tiers `small` (effort `low`), `medium` (`high`), `large` (`xhigh`), `xlarge` (`max`). Compared 1:1 with [DeepSeek V4.1 Flash](261216-deepseek-v4.1-flash.md) (DeepSeek effort mapping: low / medium / xhigh / max).
- **Source:** whiteboard topic `muse-amber-historical-bench` (closed): `p98` (design/rubric, `e3452`), `p100` (final scorecard, `e3593`), `p101` (cost/latency audit, `e3595`)
- **Status:** Static Empirical Reference

## Headline

| Metric | Muse Ember 1.1 | DeepSeek V4.1 Flash |
|---|---|---|
| 24-trial exact cost | **$0.5336** (−57.6%, 2.36× cheaper) | $1.2598 |
| Non-I1 mean duration (20 trials) | **2.0 min** (4.62× faster) | 9.4 min |
| Loop collapses / false positives | **0 / 0** | 2 loops (8.3%) + 1 Abort |
| Recommended sweet spot | `small`: 6-task total $0.084 (1.4¢ per trial) | — |

- Evaluated as a clear upgrade over DeepSeek, but effort scaling is non-monotonic: `small` (low) is the explore/single-implementation/value sweet spot; `full` code-review gates still need frontier models.
- Total actual OpenRouter spend including the excluded contaminated rerun: **$0.5632** (~800 KRW).

## Transparency Caveats (verbatim substance of the scorecard notice)

- **`E1:large` contamination and rerun:** the first `E1:large` run (`id:discardhandcuffimitationtrusting`) referenced the live `/Users/kang-sw/devenv` through relative-path `ws/fs_*` calls; it was excluded from blind grading and rerun cleanly with absolute-path isolation guidance (`id:cornedthievingenvoykarate`, score 94). The excluded run's cost ($0.030, precisely $0.029652) is included in the cost audit as the 25th agent (total $0.563).
- **Review limits:** false positives were **0** across all 16 E/R candidates. But `R1:small` caught the ground-truth bug while downgrading severity to `Minor` (GT: `Important`), and **R2 GT#2** (forced-pending warm-projection credential re-read, `7e2a3a8e`) was missed by all four tiers.
- **Implementation non-monotonic defect:** `I1:medium` triggered a real **mutex deadlock** (10-minute timeout) by re-entering `s.sessions.mu` inside `board.Apply`.

## Suite and DeepSeek Baseline (`p98`)

Same six tasks, isolated harness, and rubrics as the DeepSeek run (see [README](README.md#task-definitions)); isolated root `/private/tmp/ws-muse-amber-bench-261219/` (extracted via `git archive`, answer tickets/ledgers/notes removed, `no-repo-context=true`). Tier effort mapping: `small` low, `medium` high, `large` xhigh, `xlarge` max (DeepSeek: low / medium / xhigh / max).

| Task | Area | Reference point | Discriminating / grading point | Prior DeepSeek (`small / med / large / xlarge`) |
|---|---|---|---|---|
| **E1** | Explore | `b0f488f8` | RAM config alias invalidation · 3-package call sites · no extra I/O | `90 / 92 / 0 (loop) / 100` |
| **E2** | Explore | `566a620e` | sync exec exit / observer inversion · `hudChanged` vs `runningChanged` | `80 / 78 / 82 / 100` |
| **I1** | Implement | `88151175` (6 files) | chart `data-src` patch + worktree restriction (post-hoc held-out `go test`) | `95 (20/20) / 65 / 70 / 95 (20/20)` |
| **I2** | Implement | `e7bf0bc9` (2 files) | multiline XML raw indent + CDATA boundary (post-hoc held-out `go test`) | `100 / 100 / 100 / 100` |
| **R1** | Review | `05b3d69c..399f4056` | refute wrong ticket prose and find the rail cursor-loss defect | `0/1 / 0/1 (loop) / 0/1 / 0/1` |
| **R2** | Review | `b0f5c7bf..fa150984` | camera Fit interrupt + duplicate keychain read (both must be found) | `0/2 / 1/2 / 1/2 / 0/2` |

## 4-Tier Scorecard (`p100`)

Quality: E/I scores 0–100; R scored by GT recall. Heatmap numeric scores: E1 96 / 92 / 94 / 97; E2 92 / 88 / 91 / 86; R1 75 / 10 / 25 / 15; R2 25 / 30 / 15 / 60; I1 90 / 40 / 95 / 90; I2 100 × 4.

| Task | `small` | `medium` | `large` | `xlarge` |
|---|---|---|---|---|
| **E1** | **96** (1.1m, $0.012) | **92** (1.2m, $0.013) | **94** (1.1m, $0.013) | **97** (2.0m, $0.021) |
| **E2** | **92** (1.9m, $0.014; GT-correct fix) | **88** (2.7m, $0.030) | **91** (2.3m, $0.027) | **86** (5.1m, $0.061) |
| **R1** (GT 1) | **1/1 HIT** (0.9m, $0.010; severity Minor↓) | 0/1 misjudged (2.1m, $0.023) | 0/1 scope only (2.3m, $0.025) | 0/1 missed (2.0m, $0.021) |
| **R2** (GT 2) | 0/2 + 2 real Minor (1.9m, $0.022) | 0/2 + 2 real extra defects (2.7m, $0.027) | 0/2 passed (1.8m, $0.019) | **1/2 GT#1** + 1 extra (1.4m, $0.016) |
| **I1** | **90** functional PASS (13.2m, $0.018) | **40** mutex deadlock (16.5m, $0.035) | **95** 4/5 PASS (16.9m, $0.047) | **90** functional PASS (15.5m, $0.033) |
| **I2** | **100** PASS (1.8m, $0.009) | **100** PASS (2.2m, $0.013) | **100** PASS (2.1m, $0.011) | **100** PASS (2.4m, $0.015) |

Non-monotonic scaling: `small` scored E1 96, E2 92 (also derived the correct `h.hudChanged()` fix), the only R1 hit, I1 functional PASS, I2 100%, at mean 1.4¢ and 1.5 min (non-I1). `medium` (high) caused the I1 deadlock + R1 misjudgment and was 1.68× more expensive.

### Wave 1 · Explore (blind judge `explore:large`, GT commits `f69ddf00`, `f83054ac`)

- **E1 (`wsconfig` alias):** `small` 96, `medium` 92, `large` (clean rerun) 94, `xlarge` 97; mean **94.8**, 66–123 s. All tiers derived the 3 funnels, `NotifyChanged`, in-process suppression, the 2-second degraded lease, and the no-`EvalSymlinks` constraint. Only `medium`/`large` omitted some `hosted_cli`/`tier_bundle` callers.
- **E2 (`exec` sync race):** `small` 92, `medium` 88, `large` 91, `xlarge` 86; mean **89.3**, 112–303 s. `small` was the only tier to derive the ground-truth commit's fix (`h.hudChanged()` call at the `Hosted.Launch` boundary, commit `f83054ac`).
- Speed: `E1:small` **66 s**, `E2:small` **112 s**, on par with `agy.small` (`gemini-4-hydrogen`, 55–158 s).

### Wave 2 · Review (R1 commit `a5607032`; R2 `f9b27da8` + `7e2a3a8e`)

- **Precision:** 0 hallucinations/false positives across all 16 E/R candidates.
- **R1:** only `small` found GT Bug 1 (leading-gap complete refill orphans `covered.cursor`) with correct cause and fix mechanism (DeepSeek 0/4), but under-rated severity as `Minor` vs GT `Important`. `medium` wrongly approved the unsafe condition.
- **R2:** only `xlarge` hit GT#1 (in-flight Fit animation interrupt) as `Important` — although its primary fix (keeping `resumeAnim`) is the approach the ground-truth commit discarded. **GT#2 missed by all four tiers.** `medium`/`xlarge` did find a separate real latent Keychain polling-loop defect in `fa150984`.
- **Total GT recall `2/12` (16.7%)**, identical to DeepSeek (`2/12`); cannot replace frontier reviewers.

### Wave 3 · Implement held-out (all 8 isolated repos)

Original tree preserved; held-out test files cleanly applied on staging copies; `go test -v -count=1`.

| Repo | `go vet` | Own tests | Held-out result | Analysis |
|---|---|---|---|---|
| `I1-small` | PASS | PASS | **3/5 PASS (functionally complete, 90)** | `AttrOnly` (2/2), `EscapedTitleNoRead` (5/5), `StandalonePooledAttrChange` PASS. Only the unexported-helper unit test `TestChartPanelOpeningsAttributes` and the Git-spy mismatch from the no-spawn `.git/commondir` optimization differ. |
| `I1-medium` | PASS | PASS | **2/5 PASS (real defect, 40)** | `StandalonePooledAttrChange` hit a **10-minute timeout (mutex deadlock)**: the lazy probe inside `board.Apply` re-enters the already-held `s.sessions.mu` via `isAncestor → lineageKeys`. |
| `I1-large` | PASS | PASS | **4/5 PASS (best, 95)** | 3 functional tests + **`unrelated_siblings_add_no_Git_probes` spy also passed**; only `TestChartPanelOpeningsAttributes` differs (on par with DeepSeek best, 95). |
| `I1-xlarge` | PASS | PASS | **3/5 PASS (functionally complete, 90)** | Same as `I1-small`. |
| `I2-small`…`xlarge` | PASS | PASS | **4/4 tiers 100% PASS** | `TestRawBoundaryIndentation` 7/7 subtests (LF/CRLF/single-line/inner indent/multiple raw/pre- and post-CDATA); 1.8–2.4 min, $0.009–$0.015. |

Fair-equivalence note: in the DeepSeek run, `I1-small`/`I1-xlarge` also differed only by the unexported-helper test (`TestChartPanelOpeningsAttributes`) and scored 95 on function, and `I1-medium` suffered the same `.git/commondir` spy mismatch. Functional pass tiers: **Muse 3/4 (`small`/`large`/`xlarge`) vs DeepSeek 2/4 (`small`/`xlarge`)**. But the `I1-medium` lock-reentry deadlock shows multi-package concurrent implementation needs an independent review/held-out gate.

## 1:1 Matrix vs DeepSeek (`p100`)

Parentheses: duration · exact cost. DS = DeepSeek, MA = Muse Ember.

| Task | Tier | DeepSeek | Muse Ember 1.1 | Verdict |
|---|---|---|---|---|
| **E1** | `small` | 90 (3.3m · $0.023) | **96** (1.1m · $0.012) | MA wins (+6 pt, 3.0×) |
| | `medium` | 92 (4.1m · $0.023) | **92** (1.2m · $0.013) | MA wins (tie, 3.5×) |
| | `large` | 0 loop collapse (10.9m · $0.041) | **94** (1.1m · $0.013) | MA decisive (no loop) |
| | `xlarge` | **100** (5.9m · $0.049) | 97 (2.0m · $0.021) | slight DS (MA 2.9× faster, 2.3× cheaper) |
| **E2** | `small` | 80 (10.7m · $0.086) | **92** (1.9m · $0.014) | MA decisive (+12 pt, 5.7×, 6.2× cheaper) |
| | `medium` | 78 (10.8m · $0.084) | **88** (2.7m · $0.030) | MA wins (+10 pt, 4.0×) |
| | `large` | 82 (7.8m · $0.056) | **91** (2.3m · $0.027) | MA wins (+9 pt, 3.4×) |
| | `xlarge` | **100** (12.7m · $0.094) | 86 (5.1m · $0.061) | DS wins (MA excessive cache 15.2M) |
| **R1** (GT 1) | `small` | 0/1 (8.7m · $0.033) | **1/1 HIT** (0.9m · $0.010, Minor↓) | MA wins (only hit, 9.5×) |
| | `medium` | 0/1 loop collapse (14.2m · $0.046) | 0/1 misjudged (2.1m · $0.023) | tie (MA no loop) |
| | `large` | 0/1 (16.8m · $0.053) | 0/1 scope only (2.3m · $0.025) | tie (MA 7.4× faster) |
| | `xlarge` | 0/1 (19.6m · $0.074) | 0/1 (2.0m · $0.021) | tie (MA 10.0× faster) |
| **R2** (GT 2) | `small` | 0/2 (8.2m · $0.034) | 0/2 + 2 real Minor (1.9m · $0.022) | tie (MA 4.4× faster) |
| | `medium` | **1/2 GT#2** (8.0m · $0.039) | 0/2 + 2 real extra defects (2.7m · $0.027) | DS wins |
| | `large` | **1/2 GT#1** (14.6m · $0.058) | 0/2 (1.8m · $0.019) | DS wins |
| | `xlarge` | 0/2 (15.6m · $0.074) | **1/2 GT#1** + 1 extra (1.4m · $0.016) | MA decisive (11.4×, 4.6× cheaper) |
| **I1** | `small` | **95** functional PASS (12.6m · $0.076) | **90** functional PASS (13.2m · $0.018) | slight DS (MA 4.3× cheaper) |
| | `medium` | **65** real bug (13.5m · $0.050) | **40** mutex deadlock (16.5m · $0.035) | DS wins (MA fatal deadlock) |
| | `large` | 70 real bug (18.3m · $0.073) | **95** 4/5 PASS (16.9m · $0.047) | MA decisive (+25 pt) |
| | `xlarge` | **95** 1 Abort (31.5m · $0.126) | **90** functional PASS (15.5m · $0.033) | MA ahead (2.0×, 3.8× cheaper, 0 Abort) |
| **I2** | `small` | 100 (3.5m · $0.016) | **100** (1.8m · $0.009) | MA wins (2.0×, 1.8× cheaper) |
| | `medium` | 100 (3.4m · $0.014) | **100** (2.2m · $0.013) | MA wins (1.6×) |
| | `large` | 100 (3.5m · $0.016) | **100** (2.1m · $0.011) | MA wins (1.7×) |
| | `xlarge` | 100 (5.8m · $0.023) | **100** (2.4m · $0.015) | MA wins (2.4×, 1.6× cheaper) |

> **Source inconsistency (recorded as-is):** the DeepSeek costs printed in this matrix (`p100`) differ from the DeepSeek report's exact audit figures (`p53`) in several cells, e.g. I1 `medium` $0.050 vs $0.0455, I1 `large` $0.073 vs $0.0526, R1 `medium` $0.046 vs $0.0548, R1 `large` $0.053 vs $0.0689, R2 `large` $0.058 vs $0.0638. The `p101` totals (below) use the DeepSeek per-task sums consistent with `p53` (e.g. E1 $0.1358).

## Exact OpenRouter Audit (`p101`)

Method: `~/.cache/ws@kang-sw-devenv/dashboard/sessions/*/pi-sessions/*.jsonl` (`totalFromProvider=true`) reconciled with `snapshot.json` to 6 decimal places. Machine-readable results: `/private/tmp/ws-muse-amber-bench-261219/grading_and_cost.json`; blinded E/R packet cited at `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/report-paths/f33fb806-01-muse-amber-blinded-er.md`; held-out patches `/private/tmp/ws-muse-amber-bench-261219/heldout/{I1,I2}.patch`.

### Tier totals vs DeepSeek

| Tier | MA cost (vs DS) | MA total time (vs DS) | MA non-I1 time (vs DS) | MA turns · output · cache read |
|---|---|---|---|---|
| `small` | **$0.0839** (3.20× cheaper; DS $0.269) | **20.8 min** (2.26×) | **7.5 min** (4.57×) | 209 turns · 104k out · 7.99M cache |
| `medium` | **$0.1414** (1.81× cheaper; DS $0.256) | **27.3 min** (1.98×) | **10.8 min** (3.75×) | 283 turns · 194k out · 16.21M cache |
| `large` | **$0.1416** (2.09× cheaper; DS $0.297) | **26.5 min** (2.72×) | **9.6 min** (5.60×) | 249 turns · 175k out · 13.97M cache |
| `xlarge` | **$0.1666** (2.63× cheaper; DS $0.439) | **28.4 min** (3.21×) | **12.8 min** (4.64×) | 339 turns · 202k out · 25.34M cache |
| **24 clean total** | **$0.5336** (2.36× cheaper; DS $1.2598) | **102.9 min** (2.57×) | **40.7 min** (4.62×) | 1,080 turns · 675k out · 63.51M cache |
| *(+1 contaminated rerun)* | *+$0.0297 (total $0.5632)* | *+3.1 min (total 106.1 min)* | — | *85 turns · 32k out · 5.05M cache* |

### Per-task 4-tier cost totals (USD) and 4-tier summed duration (min)

| Task | DeepSeek cost | Muse cost | DeepSeek time (min) | Muse time (min) |
|---|---|---|---|---|
| E1 | 0.1358 | 0.0586 | 24.2 | 5.5 |
| E2 | 0.3195 | 0.1319 | 42.0 | 11.9 |
| R1 | 0.2306 | 0.0784 | 59.3 | 7.3 |
| R2 | 0.2106 | 0.0838 | 46.4 | 7.7 |
| I1 | 0.3003 | 0.1332 | 75.9 | 62.2 |
| I2 | 0.0630 | 0.0478 | 16.2 | 8.4 |

I1 duration includes ~10 min waiting on the full Go test suite.

### 25-agent audit table

| Trial | Agent ID | Turns | Cost (USD) | Duration (s) | Input | Output | Cache Read |
|---|---|---:|---:|---:|---:|---:|---:|
| `E1:small` | `resonateeffortdefusegorged` | 36 | $0.011796 | 66.2 | 66,358 | 13,067 | 1,288,912 |
| `E1:medium` | `maximizewrenchtrucewrecker` | 31 | $0.012948 | 69.9 | 70,783 | 16,514 | 1,106,456 |
| `E1:large` | `cornedthievingenvoykarate` | 33 | $0.013003 | 68.9 | 72,411 | 16,084 | 1,152,628 |
| `E1:large` *(contaminated)* | `discardhandcuffimitationtrusting` | 85 | $0.029652 | 188.0 | 120,652 | 31,730 | 5,050,628 |
| `E1:xlarge` | `mandarinuncrossraisincoyness` | 60 | $0.020838 | 122.9 | 98,967 | 22,139 | 3,081,020 |
| `E2:small` | `collieunawareglimpsedeserving` | 46 | $0.013742 | 112.0 | 74,877 | 14,333 | 1,741,924 |
| `E2:medium` | `legwarmerregulatorunlikableatonable` | 85 | $0.030007 | 160.7 | 124,033 | 29,687 | 5,467,012 |
| `E2:large` | `bullhornpowderedgigolodreary` | 64 | $0.026900 | 137.9 | 183,007 | 20,349 | 3,483,544 |
| `E2:xlarge` | `growersurenessrimlesspessimism` | 145 | $0.061275 | 303.1 | 205,063 | 46,970 | 15,240,628 |
| `R1:small` | `serveupstartworseningcatfight` | 19 | $0.010039 | 55.1 | 50,017 | 15,641 | 531,484 |
| `R1:medium` | `announcerestrangedturfwharf` | 27 | $0.022821 | 126.7 | 88,471 | 40,146 | 1,288,520 |
| `R1:large` | `reprogrampredefinespendableharsh` | 24 | $0.024817 | 136.8 | 103,393 | 42,216 | 1,401,708 |
| `R1:xlarge` | `bonfiretributeprunecatwalk` | 24 | $0.020683 | 118.0 | 80,609 | 36,877 | 1,066,848 |
| `R2:small` | `skimmerpregamesensationmoustache` | 44 | $0.021539 | 112.9 | 132,370 | 24,002 | 1,936,380 |
| `R2:medium` | `enjoyingcatcalllegosandbox` | 61 | $0.027278 | 160.1 | 108,483 | 36,936 | 3,378,084 |
| `R2:large` | `gladiatorscarinessreformedsloping` | 35 | $0.018804 | 106.9 | 83,957 | 26,794 | 1,774,556 |
| `R2:xlarge` | `daughterquarrywiringcursive` | 25 | $0.016149 | 82.3 | 79,760 | 23,535 | 1,164,256 |
| `I1:small` | `undefinedestrangedvaselinehypocrisy` | 43 | $0.017719 | 794.1 | 79,691 | 23,434 | 1,969,544 |
| `I1:medium` | `mustinessdeflatorcasuallyestimate` | 53 | $0.035464 | 989.9 | 139,991 | 49,830 | 4,112,132 |
| `I1:large` | `nativitymankindumpirecommute` | 71 | $0.046900 | 1013.3 | 253,015 | 52,153 | 5,467,692 |
| `I1:xlarge` | `abridgeencloseobjectresolute` | 59 | $0.033080 | 932.9 | 121,132 | 47,782 | 3,938,492 |
| `I2:small` | `deemelatedprompterrevise` | 21 | $0.009099 | 105.1 | 45,341 | 13,959 | 519,696 |
| `I2:medium` | `shortenunbeatenuniformedbatch` | 26 | $0.012882 | 131.3 | 56,489 | 20,598 | 859,476 |
| `I2:large` | `unplantedantacidhardinesscredibly` | 22 | $0.011203 | 124.1 | 51,857 | 17,721 | 685,444 |
| `I2:xlarge` | `backsideauthenticsprainupside` | 26 | $0.014582 | 143.8 | 61,554 | 24,494 | 849,992 |

## Routing Verdict (`p100`)

**Recommended (DeepSeek replacement)**
- **Explore (`explore:small`):** `muse-amber:small` — 1–2 min (`agy.small`-class speed), ~1.3¢ per trial, E1 96 / E2 92, 0% loops; 3.2× cheaper and 4.5× faster than DeepSeek with better quality.
- **Well-bounded implementation (I2-class, `/lead-delegate`):** `muse-amber:small` — 4/4 100% PASS, 1.8 min, $0.009.
- **Multi-package implementation step-up:** `muse-amber:large` (`xhigh`) — I1 4/5 PASS, no deadlock, $0.047; always pair with an independent frontier review.
- **Auxiliary light review (`lite` pre-check):** 0 false positives and 1–2 min latency make it useful for first-pass defect scanning.

**Avoid**
- **No standalone `full` code-review gate:** GT recall 16.7% (2/12), severity downgrade (`R1:small`), missed complex state-machine re-read bug (R2 GT#2). Keep `code-review-correctness:large` and `performance:large` on frontier (`codex`/`claude`).
- **`medium` (high) not recommended:** more expensive (1.68×) and slower than `small`, with the I1 deadlock and R1 misjudgment; worst value/stability.
- **Beware `xlarge` (max) overuse:** `E2:xlarge` used 145 turns and 15.2M cache-read tokens ($0.061, 5.1 min) yet scored 86, below `small` (92, $0.014, 1.9 min).

## Gaps

- Per-task judge scores for the excluded contaminated `E1:large` rerun are not recorded beyond the clean rerun's score (94).
- Wall-clock for `I1` includes ~10 min of full Go test waits; the isolated breakdown is not recorded.
