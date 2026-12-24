# Review Tier A/B: `agy.large` vs `codex.medium` (2026-11-28/29)

- **Date**: 2026-11-28 (panel posted 2026-11-28T21:17:18Z; A/B run the previous night, 2026-11-28/29)
- **Category**: Production Audit
- **Scope / Subjects**: Blinded parallel code-review A/B, `agy.large` vs `codex.medium`, identical prompt, 2 real branches (`voice-ptt-shared-inputs` @ `cf91f1160`, `#2 wake-driven stat invalidation` @ `4bb0d064f`)
- **Source**: Whiteboard panel `p83` (entry `e1619`, topic `review-tier-ab-261129`); original policy panels `p79`, `p80`
- **Status**: Static Empirical Reference

## Conclusion

**`agy.large` won decisively; `agy.large` stays the primary code reviewer.**

The same prompt was given to `agy.large` and `codex.medium` in parallel on 2 real branches. `agy.large` caught **3/3 (100%) of the production Critical findings**. `codex.medium` caught **0/3 (0%)**, which falls short of the bar for core code review.

## Results

| Subject | `agy.large` | `codex.medium` | Decisive difference |
|---|---|---|---|
| **1/2 `voice-ptt-shared-inputs`** (`cf91f1160`, 12 JS/CSS/DOM files) | **Critical 2** · Important 5 · Minor 2 | Critical **0** · Important 1 · Minor 2 | `codex.medium` missed 2 fatal bugs and 3 important bugs. The blind spot is especially clear when the same model reviews code that `codex.medium` wrote. |
| **2/2 `#2 wake-driven stat invalidation`** (`4bb0d064f`, Go concurrency/cache) | **Critical 1** · Important 1 · Minor 3 | Critical **0** · Important 2 (ticket metadata) · Minor 1 | `codex.medium` misjudged it as **"No runtime correctness finding"**. Only `agy.large` caught the production stale-snapshot Critical and the no-op lock test. |

## The 3 Critical findings `codex.medium` missed (caught only by `agy.large`)

1. **`voice-ptt` C1**: `onEscape` lacks an `e.key === "Escape"` check, so key repeat on Space or ordinary typing rollover releases PTT immediately.
2. **`voice-ptt` C2**: `[data-voice-locked="1"]` applies `pointer-events: none` to the whole `#composer`, so the `#cvox` stop button cannot be clicked.
3. **`#2` C1**: `Daemon.snapshots` is not invalidated on `/nudge` or `sessionChanged`, so SSE/rail serve a stale snapshot for 5 seconds. Manual `Invalidate` calls in 3 test fixtures masked the bug.

## Where `codex.medium` did well

- Local, static items: missing ticket metadata/checklist entries (the `Result` commit hash, the missing 60-second measurement), a Minor race (`touchMu`), and capsule repositioning on scroll/resize.

## Adopted autonomous review routing policy (original panels `p79`, `p80`)

- **Complex or core code review** (concurrency, cache, runtime, UI DOM/state, multi-file) and **ticket design review**: keep **`agy.large`**.
  - Cross-model pairing: `claude.medium` implements, `agy.large` reviews.
  - If the `agy` quota is exhausted, substitute `claude.large`.
- **Simple, single-scope, CI/script review**: `codex.medium` is permitted.

## Follow-up sweep verification

In the later overnight review sweep, `agy.large` adversarial re-review caught real defects on every track: Round 2 and 3 `wsauditstore` C#2, `pi-rpc` C#1 + I#3~6, and `Werk v3` #2~#5. The final review sweep completed as `PASS` (`4b6efd08a`).
