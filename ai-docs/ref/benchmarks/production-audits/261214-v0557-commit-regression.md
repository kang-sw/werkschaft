# v0.55.7 Cycle Commit Provenance and Self-Regression Audit (2026-12-14)

- **Date**: 2026-12-14 (panel posted 2026-12-14T00:41:09Z); cycle 12-10 17:55 ~ 12-14 09:33 KST (87.6h)
- **Category**: Production Audit
- **Scope / Subjects**: Git provenance and regression audit of the v0.55.7 cycle. Range `583be53642..a128ef321d` (develop) ∪ `583be53642..42a42e571a` (release/0.55.7), 1,556 commits (1,221 non-merge, 335 merge), by playbook, tier, harness, and model
- **Source**: Whiteboard panel `p583` (entry `e29437`, topic `v0557-agent-regression-stats`)
- **Status**: Static Empirical Reference

## 1. Key conclusion: were agents idle? Is it the lead's fault or the subagents'?

Agents were **not delayed by idling**. Of the 87.6 hours, idle gaps longer than 30 minutes total only **7.3h** once the 7.2h of overnight sleep is excluded.

**Both are responsible.** The git data points to these causes:

- **Primary cause**: the high self-regression rate (cycle-origin 64.7%) of large `delegate-implementer` commits and no-playbook commits that had no ticket gate.
- **Secondary cause**: a structure that packed 202 `feat` commits into a single release and spent 47% of Saturday, Sunday, and Monday commits cleaning up their own regressions.

| Metric | Value | Detail |
|---|---|---|
| Total Fix/Rework | **544** | 44.6% of non-merge |
| Self-regression this cycle | **64.7%** | 352 (255 unique commits) |
| Pre-existing debt (<= v0.55.6) | **29.0%** | 158 (141 unique commits) |
| Daytime idle gaps (>30m) | **7.3h** | 9 gaps, excluding 7.2h overnight |

## 2. Self-regression rate by playbook and tier (lead / process factors)

The starkest gap came from **whether the path (gate) was followed**. The formal `ticket-worker-elevated` had a regression rate of only **5.9%**, while `delegate-implementer/large` was **4.5x (26.9%)** and commits with no playbook or a missing trailer were **9x (54.5%)**.

Self-regression rate per code commit, by playbook and tier:

| Playbook | Tier | Code commits | Regression-causing commits | Self-regression rate | Derived fixes |
|---|---|---:|---:|---:|---:|
| `(none)` / `(missing)` total | - | 121 | 66 | **54.5%** | 108 |
| `delegate-implementer` | `large` | 424 | 114 | **26.9%** | **159** |
| `delegate-implementer` | `medium` | 244 | 55 | **22.5%** | 63 |
| `delegate-implementer` | `small` | 79 | 8 | **10.1%** | 9 |
| `ticket-worker` | `large` | 10 | 1 | **10.0%** | 1 |
| `ticket-worker-elevated` | `xlarge` | 77 | 5 | **6.5%** | 5 |
| `ticket-worker-elevated` | `large` | 8 | 0 | **0.0%** | 0 |

## 3. Self-regression rate by harness and model (subagent performance spread)

`gemini-4-neon` (52.6%) is the worst by ratio. `gpt-6.1-sol` combines a 26.6% regression rate with 51.5% of all code, so it **alone caused half of the cycle's self-regressions (49.4%, 174/352)**. `opus` (14.0%), `gemini-4-hydrogen` (14.0%), and `gpt-5.6-luna` (11.0%) are at half or less.

| Harness | Model | Code commits | Regression-causing commits | Self-regression rate | Derived fixes |
|---|---|---:|---:|---:|---:|
| `(missing)` | `(missing)` | 54 | 43 | **79.6%** | 70 |
| `agy` | `gemini-4-neon` | 38 | 20 | **52.6%** | 33 |
| `claude` | `sonnet` | 20 | 6 | **30.0%** | 7 |
| `codex` | `gpt-6.3-astra` | 18 | 5 | **27.8%** | 8 |
| `codex` | `gpt-6.1-sol` | 512 | 136 | **26.6%** | **174** |
| `werk` | `qwen4-35b-a3b-fp8` | 4 | 1 | 25.0% | 1 |
| `claude` | `opus` | 186 | 26 | **14.0%** | 36 |
| `agy` | `gemini-4-hydrogen` | 57 | 8 | **14.0%** | 8 |
| `codex` | `gpt-5.6-luna` | 82 | 9 | **11.0%** | 13 |
| `claude` | `haiku` | 1 | 0 | 0.0% | 0 |

**Interpretation caveat (objectivity)**: the `(missing)` 54 commits (79.6%) mix commits and cherry-picks whose `WS-Agent:` trailer is missing. They therefore reflect the risk of the **missing-trailer / missing-gate path**, not a single model. The 14.0% for `opus` also includes the effect of a high `ticket-worker-elevated` share (85 commits, 5.9%).

## 4. Attribution map: major v0.55.7 blockers and regressions

Notation: `harness/model/playbook`.

- **Windows `execjob.KillTree` 0xEF BSOD**
  - Path related to `(missing)` `d552e4928d`.
  - First fix: `claude/opus/delegate-implementer` `29a20d3ce0`.
  - Its own re-bug led `claude/opus/delegate-implementer` to re-fix twice: `6e4e3b7b19` and `33deb4b8f1`.
- **Core holder / `TestWave2dWindowsCPU` (exit 93)**
  - After `2d12fb0e4d` (`claude/opus/ticket-worker-elevated`), `codex/gpt-6.1-sol/delegate-implementer` `a3f2b906f8` introduced a nested `subJob` mismatch.
  - Cleaned up by `0a32dda7e3` (`gpt-6.1-sol`), then `e68c952a7a` and `eff3fbf787` (`claude/opus/delegate-implementer`).
- **`TestTopicReplyBarContract` (`topic-reply-bar.test.cjs`)**
  - `agy/gemini-4-neon/delegate-implementer` `7bfac5282e` plus the pre-existing `8d924837cd`.
  - Then `f3e370d3b4` (`gemini-4-neon`) → `b18bf6b6b6` (`gpt-6.1-sol`) → `05c8fd283b` (`opus`) → `8e9fb1d21e` (`gpt-6.1-sol`): a **chain of fixes across 3 models**.
- **`ci-test-shard.sh`**
  - `gpt-5.6-luna` `91a4b0651a` → re-fixed by `gpt-6.1-sol` `eab0fb6a5b`.
  - `gpt-6.1-sol` `793a3e8085` → `8cf0e7678e` → `47c517e090`: three consecutive re-cleanups.
- **`frontendcontract` / dead CSS**
  - The direct no-playbook commit `bbf92f80ad` (`codex/gpt-5.6-luna/(none)`) triggered 4 consecutive follow-up fixes: `d97760ed9d`, `07f0729a09`, `121b8d9db6`, `0b85910505`.
- **`compaction.go` size limit**
  - While modifying existing code, `4f934f23f3` (`gpt-6.1-sol`) broke it again, requiring rework in `082e15b2fa` (`gpt-6.1-sol`).
- **`runtime.json` contract drift**
  - `(missing)` `8a3350b6ed` → fixed by `c332f85887` (`agy/gemini-4-hydrogen/delegate-implementer`).
- **`wscred` `private_file_windows.go` UAF**
  - **0 matching commits** in this range (100% pre-existing debt at `<= 583be53642`, confirmed).
- **`ws-mcp-release.yml` CI gate**
  - The pre-existing hard gate blocked tag `2812e7f2c8`; it was bypassed with a one-line exception commit `42a42e571a` (`ship-handler`).

## 5. Daily consumption breakdown of the 87.6 hours (12-10 17:55 ~ 12-14 09:33 KST)

Daily commits and rework (Fix/Rework) share:

| KST date | Total | Non-merge | Merge | `feat` | `fix/rework` | **Rework share** | `tickets/docs` |
|---|---:|---:|---:|---:|---:|---:|---:|
| `12-10 Thu` (17:55~) | 31 | 31 | 0 | 6 | 8 | 25.8% | 3 |
| `12-11 Fri` | 338 | 248 | 90 | 50 | 92 | 37.1% | 52 |
| `12-12 Sat` | 412 | 364 | 48 | 50 | 175 | **48.1%** | 53 |
| `12-13 Sun` | 641 | 478 | 163 | 82 | 222 | **46.4%** | 78 |
| `12-14 Mon` (~09:33) | 134 | 100 | 34 | 14 | 47 | **47.0%** | 27 |

## 6. Root-cause summary and immediate prescriptions

### Why it took 72+ hours (4-axis summary)

1. **Overloading**: 202 `feat` commits and 335 `merge` commits packed into a single release (641 commits in one Sunday).
2. **Self-regression loop**: **47%** of Saturday, Sunday, and Monday commits cleaned up bugs they had introduced themselves (`64.7%` cycle-origin).
3. **Pre-existing debt**: **29.0%** (158) were prior Windows/test/CI defects.
4. **Post-cut cleanup**: **22** standalone `release/0.55.7` patches plus 3-OS preflight and GHA gates.

### Data-driven immediate prescriptions (v0.55.8 onward)

1. **Restrain `delegate-implementer/large`**: strictly use `ticket-worker-elevated` (5.9% regression rate) for structural and multi-file work.
2. **Block no-playbook and untagged commits**: close the `(none)`/`(missing)` path, which has a 54.5% regression rate.
3. **Review implementation-model routing**: reconsider the assignment share of `gemini-4-neon` (52.6%) and `gpt-6.1-sol` (49.4% of derived fixes).
4. **Small batches, frequent cuts**: no more 200-`feat` bundle releases.
