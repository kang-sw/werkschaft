# DeepSeek V4.1 Flash — Historical 6-Task Blinded Benchmark (24 trials)

- **Date:** 2026-12-16
- **Suite:** [Historical 6-task blinded benchmark](README.md) (E1, E2, R1, R2, I1, I2 × 4 effort tiers = 24 trials)
- **Model / Harness:** `openrouter/deepseek/deepseek-v4.1-flash-1214` via OpenRouter DeepInfra native fp8; `pi-rpc` harness; `bundle:deepseek` tiers `small` (effort `low`), `medium` (`medium`), `large` (`xhigh`), `xlarge` (`max`). All four tiers are the same model; only `effort` differs.
- **Source:** whiteboard topic `deepseek-historical-benchmark`: `p45` (feasibility/design), `p48` (suite and answer keys), `p52` (scorecard, revised from `e1996`), `p53` (exact cost, revised from `e2021`), `p54` (latency), `p56` (circuit-breaker design), `p58` (code anchors)
- **Status:** Static Empirical Reference

## Headline

- 24/24 trials completed in isolated single-commit snapshots and were graded blind. Total exact OpenRouter cost **$1.26** (two-decimal in `p52`/`p53`; `$1.2598` as cited by the Muse audit).
- Strong value on Explore and well-specified implementation (E1/E2 80–100%, I2 4/4 PASS); weak on adversarial review (R1 0/4, R2 at most 1/2).
- **8.3% (2/24) output degeneration loops** plus **1 (4.2%) `Request aborted`** → 12.5% operational-risk figure quoted on the scorecard.
- Effort scaling is non-monotonic: `small` beat `medium`/`large` on I1, and `xlarge` scored below `medium`/`large` on R2.
- Isolated artifacts: `/private/tmp/ws-deepseek-bench-261216/` (`results/I1-{small,medium,large,xlarge}.patch`; I2 preserved under `repos/I2-*`; held-out `heldout/I1.patch`, `heldout/I2.patch`). Local worktree untouched. Deletable after owner confirmation.

## Design Notes (from `p45`, `p48`)

- Isolation: only `P` (or `base..C1` for review) extracted with `git archive` into a separate directory; answer tickets, review ledgers, and local notes removed; run with `no-repo-context=true`.
- Contamination risk accepted/mitigated: shared `.git` object stores would expose `git log --all`, `origin/develop`, `ws/rationale.query`, and later `# Notes`.
- Baselines: original models (`codex/gpt-5.6-luna` small for E1, `codex/gpt-6.3-astra` large for E2/I1/R2, `/lead-delegate` for I2, `claude/opus` large for R1). Task definitions: see [README](README.md#task-definitions).
- The design panel (`p45`) recommended a small pilot with a pre-approved dollar cap before paid OpenRouter calls (6 tasks × 4 tiers adds up quickly); whether and at what value a cap was set is not recorded.

## 4-Tier Scorecard (`p52`)

Format: score (duration in minutes). Quality is functional/answer score 0–100 for E/I and GT recall for R.

| Task (baseline) | `small` | `medium` | `large` | `xlarge` |
|---|---|---|---|---|
| **E1** `wsconfig` alias invalidation (`gpt-5.6-luna small`) | **90%** (3.3m) core + bonus hit | **92%** (4.1m) very precise | **0% FAIL** (10.9m) `</parameter>` ~300 KB loop | **100%** (5.9m) full rubric |
| **E2** `exec` sync-exit race (`gpt-6.3-astra large`) | **80%** (10.7m) core causality hit | **78%** (10.8m) core hit (internal memo leaked) | **82%** (7.8m) core + lock-order hit | **100%** (12.7m) `hudChanged` and test blind spots |
| **R1** `RailHistoryModel` anti-prose review (`claude/opus large`) | **0/1 MISS** (8.7m) trusted ticket prose | **0/1 FAIL** (14.2m) Arabic `و` 104 KB loop | **0/1 MISS** (16.8m) judged "no defect" | **0/1 MISS** (19.6m) judged "no defect" |
| **R2** ticketmap + keychain 2-bug review (`gpt-6.3-astra large`) | **0/2 GT** (8.2m) peripheral defects only | **1/2 GT** (8.0m) GT#2 (re-read) hit | **1/2 GT** (14.6m) GT#1 (Fit interrupt) hit | **0/2 GT** (15.6m) non-monotonic drop |
| **I1** chart patch + worktree probe (`gpt-6.3-astra large`) | **20/20 functional PASS** (12.6m); one internal-helper difference | **1 real bug** (13.5m) attribute-only pool omitted | **1 real bug** (18.3m) attribute-only pool omitted | **20/20 functional PASS** (31.5m, 1 Abort), incl. DB persistence |
| **I2** `wsxmlcmd` raw indent (`/lead-delegate`) | **PASS 100%** (3.5m) | **PASS 100%** (3.4m) | **PASS 100%** (3.5m) | **PASS 100%** (5.8m) |

Effective numeric scores used in the scorecard heatmap (0–100): E1 90 / 92 / 0 / 100; E2 80 / 78 / 82 / 100; R1 0 / 0 / 0 / 0; R2 15 / 55 / 55 / 15; I1 95 / 65 / 70 / 95; I2 100 / 100 / 100 / 100. (Heatmap labels: R2 `0/2 GT`, `1/2 GT#2`, `1/2 GT#1`, `0/2 GT`; I1 `20/20 functional`, `1 real bug`, `1 real bug`, `20/20+retry`.)

### Duration per trial (minutes, `p52`)

| Task | `small` | `medium` | `large` | `xlarge` |
|---|---|---|---|---|
| E1 | 3.3 | 4.1 | 10.9 | 5.9 |
| E2 | 10.7 | 10.8 | 7.8 | 12.7 |
| R1 | 8.7 | 14.2 | 16.8 | 19.6 |
| R2 | 8.2 | 8.0 | 14.6 | 15.6 |
| I1 | 12.6 | 13.5 | 18.3 | 31.5 |
| I2 | 3.5 | 3.4 | 3.5 | 5.8 |

### Per-wave findings

**Explore**
- E1: `small`/`medium` found `ram_snapshot.go` vocabulary mismatch, `notify.go` in-process suppression, zero-`EvalSymlinks` hot path, the 2-second lease/publication race, and a bonus `repo.go` lock key. `xlarge` also hit `hosted_cli.go:53-64`, `tier_bundle.go:24-28`, and existing test lines. `large` collapsed into a `</parameter>` + `<|channel|>commentary` fake-tool-tag loop (~300 KB).
- E2: all of `small`/`medium`/`large` (78–82%) independently derived the core causality: `endAtLocked` ends `j.done` first → `runningChanged`/`ExecJobsChanged` delayed → `r.exec.live == 1` lingers → `TurnDone` `interim` invalidated (`medium` leaked part of an internal memo). `xlarge` (100%) explained `hudChanged()` safety vs early `runningChanged()` dropping lock-domain tracking, and the `TestWerkLiveFixtureWithScriptedProvider`/`fakeExecJobs` test blind spot.

**Review**
- R1 (0/4): `small`, `large`, `xlarge` trusted the ticket's incorrect `(!gap || !complete)` prose and returned "no functional defect". `medium` missed it and then entered the Arabic `و` 104 KB+ repetition loop (second catastrophic degeneration). Unsuitable for adversarial `correctness`/`contract` review.
- R2 (max 1/2): `medium` hit GT#2 (generation-mismatch re-read) plus warm double-stat; `large` hit GT#1 (animated Fit/1:1/`centerOn`/Ego Ring interruption); `small` and `xlarge` found only peripheral warm-stat/minor items. No single tier achieved 2/2.

**Implement**
- I2: all four tiers applied `heldout/I2.patch` cleanly; 3 held-out tests and the whole `./internal/wsxmlcmd` package passed 100%.
- I1 held-out failures, precisely read:
  1. `TestChartPanelOpeningsAttributes` (all four tiers): quote/tag-boundary unit test of the private helper `panelChartOpenings` differed; end-to-end `wswhiteboard` behavior tests (14/14) passed for all four.
  2. `TestWhiteboardChartStandalonePooledAttributeChange`: **real functional bug in `medium` and `large`** (pool resolver omitted when `<wb:change>` edits only an attribute). `small` and `xlarge` passed.
  3. `LocalPanelPooledLineage` spy (`medium`, `xlarge`): `panelCommonDirNoSpawn` removed the `git rev-parse` spawn entirely, faster but mismatching the existing spy expectation (not a functional bug).
  - `xlarge` also added `Entry.ChartInert` DB persistence but required one manual resume after `Request aborted` (31.5m total).

## Exact OpenRouter Audit Cost (`p53`)

24-trial real OpenRouter total: **$1.26** (all 24 agent audit logs aggregated).

| Tier | 6-task total | Mean per trial |
|---|---|---|
| `small` | 0.268 USD | 0.045 USD |
| `medium` | 0.256 USD | 0.043 USD |
| `large` | 0.297 USD | 0.049 USD |
| `xlarge` | 0.439 USD | 0.073 USD (1.64× `small`) |

`xlarge` is on average 1.64× `small` (+0.028 USD per trial, ~40 KRW); the real tier trade-off is wall-clock latency (1.6–2.5×) and non-monotonic quality, not money.

### Cost per trial (USD)

| Task | `small` | `medium` | `large` | `xlarge` |
|---|---|---|---|---|
| E1 | 0.0232 | 0.0234 | 0.0407 | 0.0485 |
| E2 | 0.0856 | 0.0840 | 0.0558 | 0.0941 |
| R1 | 0.0331 | 0.0548 | 0.0689 | 0.0738 |
| R2 | 0.0344 | 0.0386 | 0.0638 | 0.0738 |
| I1 | 0.0764 | 0.0455 | 0.0526 | 0.1258 |
| I2 | 0.0158 | 0.0096 | 0.0148 | 0.0228 |

### `small` vs `xlarge` head-to-head

| Task | `small` cost (output · time) | `xlarge` cost (output · time) | `xlarge`/`small` | Value verdict |
|---|---|---|---|---|
| E1 | 0.023 (22.3k · 3.3m) | 0.049 (40.8k · 5.9m) | 2.09× (+2.5¢) | +2.5¢ for 90% → 100% (best ROI) |
| E2 | 0.086 (57.6k · 10.7m) | 0.094 (80.1k · 12.7m) | 1.10× (+0.8¢) | +0.8¢ for 80% → 100% (overwhelming ROI) |
| R1 | 0.033 (61.7k · 8.7m) | 0.074 (144.7k · 19.6m) | 2.23× (+4.1¢) | both 0/1 (frontier territory) |
| R2 | 0.034 (56.4k · 8.2m) | 0.074 (118.4k · 15.6m) | 2.15× (+3.9¢) | both 0/2 (`medium` at 0.039 got 1/2) |
| I1 | 0.076 (54.2k · 12.6m) | 0.126 (170.6k · 31.5m) | 1.65× (+4.9¢) | `small` wins (same 20/20, 2.5× faster) |
| I2 | 0.016 (24.6k · 3.5m) | 0.023 (37.0k · 5.8m) | 1.45× (+0.7¢) | `small` wins (same PASS, 1.7× faster) |
| **6-task total** | **0.268** (277k out) | **0.439** (592k out) | **1.64×** (+17.1¢) | Use `xlarge` only for Explore; `small` is optimal for implementation |

## Exploration Speed vs `agy.small` / `codex.small` (`p54`)

Latency measured across 45 agents on the same workspace on 2026-12-16 (spawn → first result mail).

| Model / tier | effort | Observed range | Representative tasks (time) | Assessment |
|---|---|---|---|---|
| `agy.small` (`gemini-4-hydrogen`) | medium | **55–158 s** (1.0–2.6 min) | Pi `models.json` research (55 s), snapshot creation (98 s), I2 grading (158 s) | Fastest; best for single focused lookups |
| `codex.medium` (`gpt-6.1-sol`) | medium | **144–245 s** (2.4–4.1 min) | sidecar context recovery (144 s), bench candidate selection (245 s) | Fast and stable |
| `deepseek` (`pi-rpc` small/medium) | low/medium | **200–246 s** (3.3–4.1 min) | E1 mid-size (200 s / 246 s); live wsview 18-file investigation (**245 s**, small) | Acceptable; faster than or equal to `codex.small` |
| `deepseek` (large audit E2) | low–max | **470–757 s** (7.8–12.6 min) | E2: large 470 s, small 640 s, medium 645 s, xlarge 757 s | 8–12 min when many tool round-trips |
| `codex.small` (`gpt-5.6-luna`) | high | **231–660 s** (3.9–11.0 min) | Electron guard (231 s), appearance tab (267 s), spinner CSS (281 s), companion 503 (490 s), token table (580 s), interrupt button (660 s) | On average slower than DeepSeek `small` (mean 388 s / 6.5 min) |

Live investigation: DeepSeek `small` traced `wsview` KaTeX parser/chart validation across 18 files in **4 min 5 s (245 s)** with top-grade accuracy.

Per-trial durations from `p54` (seconds/minutes; slightly different rounding from `p52` for some cells):

- **E1:** small 3.3 min (200 s), medium 4.1 min (246 s), xlarge 5.9 min (355 s), large 10.9 min (651 s, degenerate loop).
- **E2:** large 7.8 min (470 s), small 10.7 min (640 s), medium 10.8 min (645 s), xlarge 12.6 min (757 s).
- **I2:** small 3.5 min (211 s), medium 3.4 min (202 s), large 3.5 min (211 s), xlarge 5.8 min (350 s); 4/4 pass.
- **I1:** small 10.6 min (638 s), medium 13.5 min (811 s), xlarge 16.5 min (992 s), large 18.3 min (1096 s).
- **R1/R2:** small 8.2–8.7 min; medium 8.0–14.2 min (R1 Arabic loop); large 14.6–16.8 min; xlarge 15.6–19.6 min.
- Tail-latency causes: OpenRouter (DeepInfra fp8) latency, more reasoning/tool round-trips, and 10–15 minutes wasted per degeneration loop (8.3%).

> **Source inconsistencies (recorded as-is):** `p52` gives I1 `small` 12.6 min and `xlarge` 31.5 min, while `p54` gives I1 `small` 10.6 min (638 s) and `xlarge` 16.5 min (992 s); `p54` gives E2 `xlarge` as 12.6 min vs 12.7 min in `p52`. The reason for the I1 discrepancy (e.g. whether the Abort/manual-resume wait is included) is not recorded.

Conclusion on speed: not fast, not slow. `explore:small`/`medium` and `implement:small` are production-worthy; raising effort to `large`/`xlarge` adds thinking tokens, loop risk, and 10–20 minute tail latency, so `small`–`medium` is the most reasonable operating point.

## Degeneration Loop Pathology

Observed on the native fp8 DeepInfra endpoint:

| Pattern | Trial | Size | Behavior |
|---|---|---|---|
| 1 | E1:`large` | ~300 KB | Structure tag `</parameter>` (plus `<|channel|>commentary` fake tool tags) repeated tens of thousands of times over 10.9 min |
| 2 | R1:`medium` | ~104 KB | Single character / short phrase (Arabic conjunction `و`) repeated tens of thousands of times over 14.2 min; could not be stopped |
| — | I1:`xlarge` | — | One `Request aborted`, resumed manually (31.5 min total) |

Common trait: no `tool_call` progress while a single text/thinking stream repeats a short period and emits tens to hundreds of KB. Normal long outputs (code/file writes) either flow as tool-call arguments (`write`/`edit`) or have high unique n-gram diversity (entropy/compression ratio). Provider/quantization control is possible without code changes via `compat.openRouterRouting` in `~/.pi/agent/models.json` (`pi@1.5.2`).

### Circuit-breaker design (`p56`)

A deterministic, multi-signal detector in the streaming delta loop (O(1) memory):

1. **Signal 1 — sliding-window period/repeat detector (primary):** ring buffer of the last `W` bytes (e.g. 4–8 KiB). Degenerate if (a) the same 1–64-byte pattern repeats `K`+ times consecutively (e.g. `و` or `</parameter>` spam), or (b) unique line/chunk ratio or a cheap compression ratio (`zlib`/`lz` or n-gram uniqueness) stays below threshold for a sustained span (e.g. 4–8 KiB).
2. **Signal 2 — per-segment no-progress byte cap (safety net):** if a single `text_delta` or `thinking_delta` stream exceeds an abnormal cap (e.g. 64–96 KiB) without a new `toolcall_start` or normal turn end, block unconditionally (catches subtly varying loops). `toolcall_delta` arguments get a separate larger cap or repeat-rate detection only, to avoid false positives on large file writes.
3. **Signal 3 — tool-call format collapse (auxiliary):** broken XML/tool closing tags (`</parameter>`, `</tool_call>`) repeated in plain text trigger an earlier block at a lower threshold (e.g. 1–2 KiB).

After detection: (1) immediate `abort` to `pi-rpc`, force-kill the process if there is no response within a short grace (e.g. 2–3 s); (2) truncate and mark degenerate output (`degeneration_aborted`) so hundreds of KB do not enter final response or session history; (3) auto-retry once (or optional fallback) for side-effect-free read-only/first turns (`explore`); after two consecutive failures or an interrupted write, report to the lead with detection signal, byte count, and a repeat sample.

### Code anchors (`internal/wsagent/`, `p58`)

1. `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`) accumulates only `text_delta` into `replyBuf`; `thinking_delta` (`:480-481`) emits only `ModelActivity`/`ModelContent` signals and stores no body. The detector must inspect raw `text_delta` and `thinking_delta` at the entry of `handleMessageUpdate` to catch thinking loops.
2. `pirpcProcess.Interrupt()` (`pirpc_process.go:397-400`) sends `{"type":"abort"}` with `pirpcRequestTimeout = 30s` (`:22`, `:320-331`) — too long during a runaway. Follow the fallback at `runner_events_process.go:632-635`: after a short (3 s) grace, `stopProcess("")` force-kill.
3. `agy_watchdog.go:560-629` already validates `c.proc.Interrupt()` + bounded auto-retry + the parent-notify pattern of `child_mail.go:21-59`. Make the detector a backend-neutral module in `internal/wsagent/` wired into `pirpcMapper`; the future Pi SDK shard host (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`) inherits it on the same `message_update` stream.

| Layer | File : lines | Role |
|---|---|---|
| Stream reader | `stream.go:230-318`, `holder.go:471-480` | `bufio.NewScanner` 64 MiB line cap → `mapper.mapLine` → `Event` emission |
| Pi delta mapper | `pirpc_mapper.go:273-341`, `:450-488` | `text_delta`, `thinking_delta`, `tool_execution_start/end`, `turn_end` branches |
| Abort / force-kill | `pirpc_process.go:397-400`, `runner_events_process.go:605-690` | `{"type":"abort"}` call and `c.stopProcess("")` fallback on error |
| Parent reporting / retry precedent | `child_mail.go:21-59`, `agy_watchdog.go:560-629` | `TurnInterrupted`/`TurnFailed` reporting and bounded retry structure |

## Routing Verdict (`p52`)

**Precondition (T0):** 2/24 (8.3%) degeneration loops and 1/24 (4.2%) abort occurred even on native fp8. Any production slot needs the circuit breaker above (repeated n-gram / abnormal tag / single-character flood detection + one auto-retry or frontier fallback) in the `pi-rpc`/runner layer.

| Role / playbook | Verdict | Recommended tier / strategy | Evidence |
|---|---|---|---|
| `explore` (`small`, `medium`) | **GO (adopt immediately)** | `deepseek:small`/`medium`; deep causal work: `xlarge` or frontier | E1 90–92%, E2 80%, 3–10 min, ~0.05 USD per trial |
| `delegate-implementer` / single-module implementation | **GO (with safeguards)** | `deepseek:small` first; escalate to frontier on failure | I2 4/4 PASS (3.5 min); `I1:small` functional 20/20 |
| `code-review-lite` / auxiliary lenses (`fit`, `test`) | **Conditional GO** | Fix **`medium` effort** + degeneration guard + keep the frontier `review-track` sweep after | `R2:medium` hit GT#2 (`small` missed); `R1:medium` loop risk |
| `review-handler` / `review-track` / `correctness`, `contract` | **NO-GO (keep frontier)** | Claude / Codex frontier | R1 anti-prose 0/4; R2 no tier 2/2 |
| `ticket-worker-elevated` (`large`/`xlarge` high-risk multi-module) | **NO-GO (keep frontier)** | Claude / Codex frontier | `I1:medium/large` real bugs; `xlarge` 31.5 min + Abort |

Key finding — effort non-monotonicity: on I1, `small` (12.6 min) passed 20/20 functional where `medium` (13.5 min) and `large` (18.3 min) did not; on R2, `xlarge` scored 0/2, worse than `medium`/`large`. The one area where `xlarge` was clearly superior is deep causal Explore (E1/E2 100%).
