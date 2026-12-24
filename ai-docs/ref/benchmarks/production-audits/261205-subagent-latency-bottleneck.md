# Subagent Latency Bottleneck Audit: LLM Inference/Output vs Shell Execution (2026-12-05)

- **Date**: 2026-12-05 (cutoff `2026-12-05T02:44:00Z` / 11:44 KST; panel posted 2026-12-05T02:49:04Z)
- **Category**: Production Audit
- **Scope / Subjects**: 24 subagents (15 Codex leaf workers + 9 AGY orchestrators/agents) that completed or were in progress on 12/05; 1,027 shell executions; native Codex rollout cross-audit
- **Source**: Whiteboard panel `p328` (entry `e8829`) and summary entry `e8831`, topic `subagent-latency-bottleneck-audit`
- **Status**: Static Empirical Reference

## Conclusion

Of the direct working time of the Codex leaf workers, **73.4% is LLM reasoning and token output** and **25.7% is shell-execution wait**. Time to first token (TTFT) is under 3%. **90.05%** of shell time is consumed by `go test` alone, especially broad or browser-package runs.

| Metric | Value | Detail |
|---|---|---|
| Codex LLM active share | **73.4%** | 8,233s of 11,211s direct active |
| Codex shell wait share | **25.7%** | 2,877s (0.35x the LLM time) |
| `go test` share of shell | **90.05%** | 3,971s of 4,410s total |
| `npm build` + git/search | **1.54%** | build 21.8s, git 46.2s |

Summary entry `e8831`: measurement complete (24 agents, 1,027 execs); Codex direct-active time is LLM **73.4% (8,233s)** vs shell **25.7% (2,877s)**; TTFT is under 3% and `small` reasoning tokens are ~50%; **90.05%** of all shell time is `go test` (`npm build` 0.5%, `git`/search 1.1%).

## 1. Where the time goes: bottleneck map

Breakdown of the direct active time of the 15 Codex agents (11,211s) and shell time (4,410s):

```mermaid
flowchart TD
  A["Codex direct active time<br/>11,211s · 15 agents"] --> B["LLM active remainder<br/>8,233s · 73.4%"]
  A --> C["Shell wait (union)<br/>2,877s · 25.7%"]
  A --> D["Other MCP / file tools<br/>100s · 0.9%"]
  B --> B1["TTFT first-token wait<br/>median 2.2~6.8s · under ~3%"]
  B --> B2["Reasoning + output token streaming<br/>about 97% · small is ~50% reasoning"]
  C --> C1["go test, all (24-agent basis)<br/>3,971s · 90.05% of shell"]
  C --> C2["Windows vet + node<br/>278s · 6.3%"]
  C --> C3["git/search 694 calls + npm build<br/>68s · 1.54%"]
```

- **Primary bottleneck, model reasoning and generation (73%)**: the delay is long reasoning plus generation, not TTFT. Most Codex leaves spend 65~95% inside the model turn (reasoning + output). In particular, for `small` (`gpt-5.6-luna/high`), ~50% of output tokens are reasoning tokens.
- **Secondary bottleneck, broad `go test` (90% of shell)**: a single broad or browser `go test` drags a tail of 134s~628s and dominates shell wait. `npm run build` (0.49%) and `git`/search (1.05%) are not bottlenecks.

## 2. LLM output/reasoning time vs shell execution (Codex)

Excluded: post-session idle time while the parent cleans up the worktree (`remaining`, up to 5,309s). The basis is **direct active time** (LLM active remainder + shell wait + other tools). On that basis, for 14 of the 15 Codex workers, **LLM time was 2~24x longer than shell time**.

| Agent (role/model) | LLM active remainder | Shell wait (union) | LLM share (of direct active) | Output tokens (reasoning share) | Turn TTFT median | Effective output proxy* |
|---|---:|---:|---:|---:|---:|---:|
| `rockyendowment` (small, Code Mode) | 395.6s | 17.0s | **95.3%** | 18,745 (40.1%) | 6.06s | 47.4 tok/s |
| `extentcrier` (small, fix) | 417.3s | 6.9s | **94.1%** | 18,510 (45.2%) | 3.21s | 44.4 tok/s |
| `earpiecehurdle` (small, mockup deadlock) | 539.9s | 66.5s | **88.6%** | 24,234 (**51.7%**) | 6.35s | 44.9 tok/s |
| `contentsfoyer` (large) | 915.3s | 154.1s | **85.2%** | 33,748 (21.9%) | 3.07s | 36.9 tok/s |
| `latitudeshawl` (large, chat window/badge) | 1,196.5s | 279.4s | **80.8%** | 42,228 (20.1%) | 2.69s | 35.3 tok/s |
| `recitecondense` (small, glass) | 429.2s | 103.7s | **80.4%** | 21,439 (**51.4%**) | 6.76s | 49.9 tok/s |
| `cementgrid` (small, sweep 19) | 644.1s | 238.7s | **72.7%** | 31,947 (**50.6%**) | 6.19s | 49.6 tok/s |
| `evenscantplatypus` (large) | 783.4s | 367.7s | **67.9%** | 30,945 (23.0%) | 2.98s | 39.5 tok/s |
| `stoppingchariot` (high, gallery dock) | 754.5s | 395.8s | **65.5%** | 33,191 (17.7%) | 3.34s | 44.0 tok/s |
| `fretfuldingo` (small, max_bytes) | 231.0s | 130.4s | **63.1%** | 10,502 (39.7%) | 4.00s | 45.5 tok/s |
| `delusionstellar` (medium, exception) | 450.1s | **764.7s** | 36.0% (**shell 61.1%**) | 18,560 (10.3%) | 2.16s | 41.2 tok/s |

\* Proxy caveat: `output tokens / active-remainder seconds` is an **effective proxy** that includes prompt processing and host wait. It is not pure decoding tok/s.

Observed model-characteristic differences (small vs large):

- **TTFT is not the bottleneck**: for `latitudeshawl`, the 11-turn TTFT sum is `36.5s` vs total LLM active remainder `1,196.5s` (**3.0%**). Most of the delay is real reasoning + output streaming accumulated across many turns, not first-token wait.
- **High reasoning share on `small` (`gpt-5.6-luna/high`)**: **40~52%** of output tokens are reasoning tokens, and median TTFT is in the `6s` range. That is 2x longer than `large` (`gpt-6.1-sol/high`: reasoning **18~23%**, TTFT `2.7~3.3s`). As a result `small` still spends 400~640 seconds of LLM time.

## 3. The 1,027 shell executions in detail

Reconstructed shell-execution total across all 24 agents: **4,409.9s** (parallel-deduplicated union **4,214.7s**).

| Command category | Runs | Total time | Share | Median | p90 | Notes |
|---|---:|---:|---:|---:|---:|---|
| `go test` (general, mixed packages) | 72 | **2,336.5s** | **53.0%** | 10.2s | 61.1s | Package-level runs may implicitly include browser tests |
| `go test` (Playwright browser specified) | 53 | **1,634.6s** | **37.1%** | 20.0s | 90.9s | Chromium launch + multi-viewport/locale matrix |
| `GOOS=windows go vet` | 12 | 175.5s | 4.0% | 17.6s | 30.0s | Cross-OS static check |
| `node --test` | 48 | 102.3s | 2.3% | 0.2s | 0.6s | Pure frontend unit tests (very fast) |
| Other commands | 137 | 93.1s | 2.1% | 0.0s | 0.6s | Compound shell lines, etc. |
| `git` · search · file reads | **694** | 46.2s | **1.05%** | 0.0s | 0.1s | 46 seconds across 694 calls, so no optimization payoff |
| `npm run build` | 11 | 21.8s | **0.49%** | 1.0s | 4.6s | ~1 second for 29 bundle builds, so no optimization payoff |

### Worst tail shell runs (Top 5)

1. `delusion` (`628.1s`): `go test -count=1 ./internal/wsdashboard -run 'CSS|Companion|Scenery|EdgeBadge|Whiteboard'`. The broad regex matched unrelated browser suites and ran them in bulk.
2. `evenscant` (`315.9s`): `go test ./internal/wswhiteboard -count=1`. The whole package, including fsync and browser tests.
3. `clever` (`269.8s`): `go test ./internal/wsi18n ./internal/wstestutil ./internal/wsinbox ./internal/wswhiteboard`. It hung in the Playwright environment and the parent aborted it manually.
4. `stopping` (`161.5s`): `go test -race ... ./internal/wsdashboard -run GalleryLaunch|...`. `-race` plus multiple browser tests.
5. `stopping` (`134.0s`): `go test -race ... -run ^(TestGalleryLaunchBrowser|TestWeatherBrowser)$`.

## 4. Orchestrator concurrency and measurement limits (honest disclosure)

### AGY orchestrator pattern and concurrency (3.4x ~ 4.3x)

- Across all 13 orchestrators, summed child-agent lifetime is `117,967s` vs per-parent union `34,666s`, an **average of 3.40x concurrency**. `cleverracism` reaches `39,839s / 9,230s` = **4.32x concurrency**.
- AGY's own shell execution is very small apart from `clever` (1,010.8s), which ran integration verification directly (`cleavers 26.3s`, `deuce 130.1s`, `swiftly 1.0s`). AGY spends most of its time **waiting on parallel leaf execution**.

### Telemetry gaps (areas not estimated)

- **AGY pure LLM time cannot be separated**: AGY audit logs have no `turn/started` / `turn/completed` boundaries like Codex. In the native `transcript.jsonl`, `PLANNER_RESPONSE` has no end timestamp or duration, and the ACP sessionID does not map consistently to brain directories. AGY pure model time therefore cannot be computed (it is mixed into `idle-child-overlap` and `remaining`).
- **`exec-jobs.db` retention limit**: of 1,027 runs across 24 agents, only the most recent 27 remain in the DB. The earlier 1,000 were reconstructed from the audit-log `tool_result` `elapsed` field, which is rounded to 100ms.
- **Session-end delay distortion**: `ended_at` in `registration.json` records the parent's worktree-cleanup time, not work completion. Post-completion idle time (`contents 5,309s`, `evenscant 5,232s`, `sprung 1,415s`) is therefore mixed into wall-clock time.

## 5. Top 3 highest-leverage improvements

1. **Review the cost of high reasoning on Codex `small` (primary LLM bottleneck)**: for `implement:small` (`gpt-5.6-luna/high`), ~50% of output tokens are reasoning tokens and median TTFT is in the 6-second range, so even simple bug fixes take 400~640 seconds of model time. Lowering to `effort: medium` for mechanical or small fixes, or reducing the turn count (batched reads/edits per turn), is the biggest perceptible speedup.
2. **Avoid broad / whole-package `go test` (secondary shell bottleneck, 90% of shell)**: `npm build` (0.5%) and `git`/search (1.0%) are already near zero. Avoiding broad `-run` regexes or whole-package + `-race` browser runs in `wsdashboard`/`wswhiteboard`, and targeting only the exactly affected tests, immediately removes the 200~600 second tail delays.
3. **Improve observability (for an accurate bottleneck dashboard)**: an accurate 5-way split is currently blocked by short `exec-jobs.db` retention, missing AGY turn boundaries, and the conflation of work completion with registration end. Recording append-only exec-end events, AGY model request start/first-token/end, and a separate work-completion timestamp would enable a real-time bottleneck dashboard.

## Raw data: all 24 subagents and audit sources

**Single-snapshot basis**: `exec_ocelot-cautious-equity` (`2026-12-05T02:44:00Z` / `11:44 KST` cutoff). Total agent-seconds `64,338s` (15 Codex `33,195s` + 9 AGY `31,143s`; the sum of session lifetimes, not team elapsed time).

| Agent ID (first 12 chars) | Harness | Status | Wall(s) | LLM remainder(s) | Shell union(s) | Exec count | Child overlap*(s) | Other tools(s) | Remaining/idle(s) | Output / Reasoning tok |
|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `cleverracism` | agy | ended | 9,303 | N/A | 1,010.8 | 77 | 8,189.0 | 39.9 | 63.4 | N/A |
| `cleaversilve` | agy | open | 5,224 | N/A | 26.3 | 28 | 4,942.5 | 15.9 | 239.3 | N/A |
| `doublingmoun` | agy | ended | 4,601 | N/A | 78.9 | 23 | 4,007.3 | 18.8 | 495.9 | N/A |
| `deuceherbalc` | agy | open | 3,229 | N/A | 130.1 | 41 | 2,258.9 | 5.3 | 834.8 | N/A |
| `showroomexpo` | agy | ended | 3,041 | N/A | 89.3 | 13 | 2,879.3 | 15.5 | 57.0 | N/A |
| `extrudingkis` | agy | open | 1,977 | N/A | 0.0 | 4 | 1,885.9 | 0.5 | 90.6 | N/A |
| `capsizevenus` | agy | open | 1,329 | N/A | 0.5 | 5 | 0.0 | 1.1 | 1,327.4 | N/A |
| `succulentcon` | agy | open | 1,230 | N/A | 0.6 | 4 | 0.0 | 1.2 | 1,228.2 | N/A |
| `swiftlygurgl` | agy | open | 1,209 | N/A | 1.0 | 33 | 1,116.3 | 3.0 | 88.7 | N/A |
| `evenscantpla` | codex | ended | 6,385 | 783.4 | 367.7 | 67 | 0.0 | 2.1 | 5,231.9 | 30,945 / 7,130 |
| `contentsfoye` | codex | ended | 6,383 | 915.3 | 154.1 | 97 | 0.0 | 4.7 | 5,308.9 | 33,748 / 7,389 |
| `delusionstel` | codex | ended | 2,564 | 450.1 | 764.0 | 41 | 1,312.0 | 37.0 | 1.0 | 18,560 / 1,914 |
| `latitudeshaw` | codex | open | 2,548 | 1,196.5 | 279.4 | 96 | 1,067.0 | 4.2 | 1.0 | 42,228 / 8,499 |
| `scoringzonin` | codex | ended | 1,985 | 719.3 | 110.4 | 18 | 667.4 | 11.9 | 476.1 | 34,264 / 14,725 |
| `sciencestron` | codex | ended | 1,876 | 244.7 | 66.9 | 38 | 0.0 | 1.7 | 1,562.8 | 8,561 / 692 |
| `rockyendowme` | codex | open | 1,866 | 395.6 | 17.0 | 117 | 0.0 | 2.3 | 1,451.0 | 18,745 / 7,512 |
| `reciteconden` | codex | open | 1,641 | 429.2 | 103.7 | 44 | 0.0 | 0.9 | 1,107.3 | 21,439 / 11,012 |
| `sprungstifli` | codex | ended | 1,504 | 88.1 | 0.0 | 22 | 0.0 | 0.5 | 1,415.4 | 3,182 / 425 |
| `cementgridmu` | codex | ended | 1,461 | 644.1 | 238.7 | 68 | 0.0 | 3.2 | 575.0 | 31,947 / 16,157 |
| `earpiecehurd` | codex | open | 1,196 | 539.9 | 66.5 | 33 | 519.6 | 2.9 | 67.1 | 24,234 / 12,520 |
| `stoppingchar` | codex | open | 1,153 | 754.5 | 395.8 | 54 | 0.1 | 1.9 | 0.7 | 33,191 / 5,882 |
| `fretfuldingo` | codex | open | 1,035 | 231.0 | 130.4 | 9 | 0.0 | 4.8 | 668.9 | 10,502 / 4,167 |
| `dividingimpl` | codex | ended | 994 | 424.1 | 175.8 | 56 | 366.6 | 3.3 | 24.2 | 18,781 / 9,383 |
| `extentcrierc` | codex | ended | 604 | 417.3 | 6.9 | 39 | 0.0 | 19.3 | 160.6 | 18,510 / 8,360 |

**Sources**: `~/.cache/ws@kang-sw-devenv/dashboard/{sessions,audit,exec-jobs.db}` (`wsaudit/envelope.go:206,211`, `execjob/hosted_store.go:26-70`, `wsagent/runner_state.go:165-173`) and `~/.codex/sessions/2026/12/05/rollout-*.jsonl` (`task_complete`, `token_usage_record`).

\* Child overlap is the overlap between the parent's idle interval and the children's registered lifetime intervals (candidate wait time). For AGY, model work is mixed in because turn boundaries are absent.
