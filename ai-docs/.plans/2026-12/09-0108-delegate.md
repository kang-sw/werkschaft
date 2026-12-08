# Companion Clip V2 Overlapping IK Cue Dynamic Anchor Fix (T0)

- **Branch:** `impl/develop/companion-ik-overlap-fix`
- **Base commit:** `83124bf89a77d717755415f747271aecee5976aa` (`develop`)
- **Compatibility tier:** T0 (surgical runtime evaluator/mixer fix + generated bundle rebuild; preserves existing clip formats, no breaking changes)

## Symptom (Reproduced by `avatarsample_m2`)

In both `assets/companion/default-pack/clips-v2/coffee_sip.clip2.json` and `assets/companion/clip-std/motion/coffee.clip2.json`:
- `ik:hand_r` cue 1 starts at `0.14s` with `dur: 0.6` (ends `0.74s`), targeting `["add", ["pos_of", "coffee#grip"], [-0.015, 0, -0.045]]`.
- `prop coffee` lifts from desk to mouth starting at `0.62s` (`dur: 2.4`).
- `ik:hand_r` cue 2 starts at `0.62s` with `dur: 2.4`, targeting `["add", ["pos_of", "coffee#grip"], [-0.015, -0.006, -0.043]]`.
- Because `0.62 < 0.74`, cue 2 interrupts cue 1 in flight (`0.12s` overlap).
- **Observed bug:** During `0.62s -> 2.85s`, `hand_r` detaches from the rising mug, stays down near desk height at `1.20s -> 1.55s`, lags far below the mug at `2.09s`, and only catches up near `3.02s`. By contrast, `putdown` (`at 4.15`, `dur: 1.75`, starting after `3.02s` with zero overlap) stays glued to `coffee#grip`, AND changing cue 1 `dur` from `0.6` to `0.48` (ending at `0.62s`, zero overlap) completely eliminates the detachment.

## Investigation & Fix Plan

1. **Pre-edit manuals:** Read `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/release-compatibility.md`.
2. **Trace exact root cause in TypeScript source:**
   - Inspect `agents-plugin-tool/frontend/src/lib/companion-clip-v2/evaluator.ts`, `mixer.ts` (`150-220`), `value.ts`, and existing tests under `agents-plugin-tool/frontend/src/lib/companion-clip-v2/` (and `frontend/tests/`).
   - Verify BOTH hypotheses directly in code:
     - (A) In `evaluator.ts` (around IK cue transition / `memory.from`), when cue 2 interrupts in-flight cue 1 (`0.62 < 0.74`), does `memory.from` snapshot a static world point at `0.62` (desk height) and then lerp `lerp(FROZEN_DESK_POS, live_target(t), ease(u))` across `dur: 2.4`, whereas when cue 1 finished before `0.62`, cue 1's steady-state expression continues to be evaluated live as `from`?
     - (B) In `mixer.ts:157-200`, does `handoffLookup` feed a frozen previous prop transform into active IK target evaluation?
   - **Write a failing Vitest/Node unit test FIRST** reproducing the exact `coffee_sip.clip2.json` sequence (sampling `coffee#grip` vs `hand_r` IK target at `t = 0.62, 1.20, 1.55, 2.09, 2.85, 3.02`) and confirming the exact detachment distance before fixing!
3. **Apply minimal structural fix:**
   - Ensure that when an IK cue interrupts an in-flight IK cue whose target depends on a dynamic expression (like `pos_of("coffee#grip")`), the transition blends smoothly from the interrupted cue's **live-evaluated** position (or tracks dynamic anchors properly) rather than freezing a stale desk-height world snapshot for `2.4s`!
   - Also check `mixer.ts` handoff anchor behavior so live post-prop anchors are used for active IK evaluation without breaking cross-clip handoffs or existing IK / 4-point palm tests.
   - Keep `coffee_sip.clip2.json` and `clip-std/motion/coffee.clip2.json` **unchanged** unless there is a compelling reason otherwise, so the real clip remains a live regression guard (explain if either file needs anything).
4. **Rebuild generated assets & verify:**
   - Rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/companion-clip-v2.mjs` using the project's TypeScript build pipeline (`ai-docs/manuals/frontend-typescript.md`).
   - Run full frontend unit test suite (`npm test` under `agents-plugin-tool/frontend`) + verify `coffee_sip` overlap test PASSES (asserting `hand_r` stays within tiny offset of `coffee#grip` across the entire `0.62s -> 3.02s` lift AND `4.15s -> 5.90s` putdown, plus testing non-dynamic interrupted IK transitions still interpolate smoothly without snapping!).
   - Strip ALL `WS_*` env vars and run targeted `internal/wsdashboard` companion clip/embed/generated-asset tests with `-race` using dedicated lock lane `ikfix`, plus `GOOS=windows GOARCH=amd64 go vet ./...` and `git diff --check`.
   - Verify LF-only line endings and file sizes (`<= 40,960` B for new/edited TS files if applicable; check generated bundle rules).
5. **Commit cleanly** via `ws/git.commit` on `impl/develop/companion-ik-overlap-fix` with detailed `## AI Context` explaining the exact root cause (A vs B), before/after `coffee_sip` `hand_r`-vs-`coffee#grip` distance numbers, and all verification results.
