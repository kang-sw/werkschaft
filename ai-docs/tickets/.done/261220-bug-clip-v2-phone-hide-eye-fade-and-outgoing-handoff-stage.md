---
title: "Clip V2 폰 숨김 눈 튐(#102) 및 핸드오프 아웃고잉 의존성 스테이징(#103) 수정"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 30cdcd74eea9e3f1
completed: 2026-12-20
---

# Fix Clip V2 Phone-Hide Eye Convergence Jump (#102) and Outgoing Attachment Handoff Staging (#103)

## Background

During live Rig Studio authoring (`avatarsample_m2`, `phone_putdown`), the Owner reported two Clip V2 runtime discontinuities that affect both Live companion playback and Rig Studio preview/scrubbing (source-audited on `develop` before ticketing; user local packs remain untouched):

1. **#102 — Single-frame eye jump when hiding the phone prop:**
   - At `t=1.08 ["prop","phone",["detach"],{"show":false,"dur":0.22}]`, both irises jump downward ~2px at the exact visibility end (`t=1.300`; shortening `dur` to `0.18` shifts the jump to `1.260`).
   - **Root cause:** `track.ts:283-290` keeps `visible: a.visible || b.visible` across the entire `show: true -> false` transition, then `track.ts:256` (`u === 1`) flips `visible` to `false` in one frame. `mixer.ts:138-154` tracks integer `owners`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js:360,466` exposes a boolean `clipOwnsPhone = owners > 0`, and both Live (`dashboard-companion-vrm.js:405-407`) and Rig Studio (`dashboard-companion-rig-studio-preview.js:168-172`) gate `convergeEyes` (`dashboard-companion-vrm-phone-tap.js:344,352-362`) binarily on `ownsPhone`, causing per-eye phone convergence to drop abruptly to zero on the final frame instead of easing out over `dur`.

2. **#103 — Head snap at outgoing phone handoff (`t=0.800`, `palm_l -> laptop#keyboard`):**
   - When `prop:phone` detaches/hands off from `palm_l` to `laptop#keyboard` (`dur: 0.095`) while the head tracks `phone#screen`, `phone#screen` leaps ~106px left / 93px up at `t=0.800` and drifts back over `0.095s`. Adding a mathematically zero expression `(pos_of palm_l - pos_of palm_l)` to a world target eliminated the snap, proving an evaluation-order dependency bug.
   - **Root cause:** `compile.ts:161-168,270-275` and `stage-plan.ts:23-31,69-72` collect stage dependencies only from the *current* cue's anchors (not `cue.prior` / `previous`). At `t=0.800`, `prop:phone.required` drops `ik:hand_l` (`validate.ts:137-140`), allowing `prop:phone` to stage *before* `ik:hand_l` while arm bones are still pre-IK (`mixer.ts:322`). In scrub mode (`dashboard-companion-rig-studio-preview.js:215`, `playback.ts:171-173`), `track.ts:384-390` reconstructs transition start `memory.from` by evaluating `previous` (`palm_l`) against those pre-IK arm bones. Injecting `(pos_of palm_l - pos_of palm_l)` re-added `ik:hand_l` to `prop:phone.required` via `value.ts:86-87` -> `compile.ts:275`, confirming the mechanism.

Source paths at HEAD: abbreviated Clip V2 TypeScript filenames below resolve under `agents-plugin-tool/frontend/src/lib/companion-clip-v2/`; abbreviated dashboard JavaScript filenames resolve under `agents-plugin-tool/internal/wsdashboard/assets/`. The visibility/ownership chain is confirmed by `agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts#L255-L290` and `agents-plugin-tool/frontend/src/lib/companion-clip-v2/mixer.ts#L134-L154`; outgoing anchor omission is confirmed by `agents-plugin-tool/frontend/src/lib/companion-clip-v2/stage-plan.ts#L21-L31` and `#L69-L72`. Pixel offsets and the local `phone_putdown` reproduction above remain Owner-reported observations, not independently reproduced in this sparse housekeeping checkout.

## Decisions

- **Owner-requested bugfix scope (#102 + #103 together, standalone):** Fix both Clip V2 runtime discontinuities in one focused ticket across the shared Live + Rig Studio runtime; keep unrelated companion backlog items (`#92` cue scale drift, `#94` sequence capture `enforceSelectorPropMask`) out of scope.
- **#102 Smooth fractional phone gaze fade weight (in-memory only):**
  - Compute a continuous numeric phone gaze fade weight (`1 - ease(track.fraction)` during a `previous.show && !cue.show` fade-out transition; `1` while shown; `0` when hidden) on the in-memory `PropTarget` / mixer state (`mixer.ts`).
  - Thread numeric `phoneGazeWeight` through `dashboard-companion-vrm-clip-rig.js:360,466` into Live (`dashboard-companion-vrm.js:405-407`, scaling `(1 - dirWeight) * weight`) and Rig Studio (`dashboard-companion-rig-studio-preview.js:168-172` -> `convergeEyes(weight)` in `dashboard-companion-vrm-phone-tap.js:344,352-362`), while preserving boolean `ownsPhone()` from visible ownership (`owners > 0`) independently of numeric gaze attenuation. Keep the convergence callback's existing boolean and time argument positions; pass numeric gaze weight separately.
  - Keep `prop.visible` unchanged during the fade-out window so visual mesh fade/hide timing is not disturbed.
- **(6286) Visible ownership remains independent of gaze attenuation:** `owners > 0` remains the boolean ownership predicate, including when gaze weight is zero during an eased transition. Citation: `mixer.ts:149-154` and `dashboard-companion-vrm-clip-rig.js:350-360,466` already count visible owners; the confirmed preservation scope rules out replacing ownership with a gaze predicate.
- **(6287) Source-weighted additive gaze aggregation:** For each phone prop channel, use `clamp(sum(sample.weight * sample.phoneGazeWeight))` over contributing visible samples after track/source blend and mask weights; hidden samples contribute zero. Combine the `phone` / `smartphone` aliases in the host with the same bounded addition. Clamp each fade factor to `[0, 1]`. This preserves full strength through a complementary source crossfade and gives source fades a continuous influence. Rejected: max aggregation (dips to 0.5 at a 50/50 crossfade) and normalized averaging (a nearly released single source remains full strength).
- **#103 Include `previous`-cue anchors in transitioning stage plans and outgoing cycle-handoff eligibility:**
  - Include `previous`-cue anchors in `stage-plan.ts:23-31,69-72` for transitioning (`duration > 0`) prop/IK cues (mirroring the existing `ik_off` precedent at `stage-plan.ts:25`) so the outgoing attachment anchor (e.g. `ik:hand_l`) stages before evaluating `memory.from` during scrub and live handoff transitions.
  - Extend cycle-handoff eligibility (`stage-plan.ts:88-101`, specifically `:95-97`, currently incoming-only) to cover outgoing attach handoffs reusing the existing `handoffLookup` mechanism (`mixer.ts:170-199`), preventing false cycle rejections or ordering regressions when both outgoing and incoming anchors interact.
- **Compatibility tier: T0 transparent:**
  - Purely in-memory Clip V2 evaluation, stage-plan ordering, and client-side numeric weight handoff. Zero changes to MCP tools, `/mcp` hello, persisted SQLite/tracker/board stores, `.clip2.json` schemas, or pack manifests. Existing clips and user local packs (including `avatarsample_m2`) require no edits or migration.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Reference: `ai-docs/manuals/companion-pet-rigging.md`
- **No user pack edits:** Never modify local companion packs (e.g., `avatarsample_m2`) or require clip-authoring workarounds like `(pos_of palm_l - pos_of palm_l)`.
- **Preserve boolean `ownsPhone()` contract:** Preview/live callers expecting boolean ownership (`ownsPhone()`) must continue receiving `owners > 0`, independently of gaze attenuation, while eye convergence consumes the numeric `phoneGazeWeight` in `[0, 1]`.
- **Frontend build & static guard compliance:** Rebuild generated frontend assets (`agents-plugin-tool/frontend/build.mjs`) and satisfy `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` (no fixed timeouts/sleeps; unified wait criteria).

## Prior Decisions

- 4241381494c (2026-12-12, commit): "Blend solved endpoints for reference-bearing transitions rather than switching the reference abruptly." — bearing: constrains
- 261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter (2026-12-07, Phase 1 / Result): compile-time `validateStageTracks` rejects multi-cue cycles; runtime cycle recovery drops only palm-only references and replans. — bearing: constrains
- 0e5df67c865 (2026-12-03, commit): "stageAnchors() in stage-plan.ts is shared by planStages and mixer handoffLookup" — bearing: supports
- 261213-feat-companion-knock-gaze-and-live-parity (2026-12-13, Decisions): "Post-clip head/neck + eye composition and phone-convergence attenuation" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names track.ts, mixer.ts, stage-plan.ts and Live/preview/clip-rig assets |
| scope.surface | cross-module | PropTarget and MixerHost bridge the shared evaluator to Live and Studio host callbacks |
| scope.new_public_symbol | no | Phase 1 adds an internal numeric gaze handoff; no MCP or external API addition |
| scope.new_type_contract | yes | Phase 1 adds numeric phoneGazeWeight to the in-memory target/mixer-to-host contract |
| scope.test_surface | existing | frontend/src/lib/companion-clip-v2/engine.test.ts and palm-runtime.test.ts; internal/wsdashboard/testdata/companion-directional-gaze.test.cjs under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | stageAnchors and handoffLookup already share anchor planning; convergeEyes already accepts numeric w |
| complexity.side_effect_risk | moderate | stageAnchors also drives compile validation and palm-cycle fallback, beyond phone playback |
| risk.correctness | high | Transition capture ordering, overlapping sources and cycle handoffs affect shared pose evaluation |
| risk.fit | moderate | Must preserve strict cycle rejection and palm omission while extending outgoing dependencies |
| risk.test | high | Numeric unit coverage alone cannot establish Live/Studio eye and scrub continuity |
| risk.security_or_contract | moderate | Boolean ownsPhone and numeric convergence must remain coherent across host callbacks |

## Phases

### Phase 1: Smooth phone-hide eye convergence fade (#102) and outgoing handoff anchor staging (#103)

1. **Phone-hide eye gaze fade weight (#102):**
   - In Clip V2 mixer/target evaluation (`mixer.ts` / `track.ts`), compute numeric `phoneGazeWeight` (`[0, 1]`) so `show: true -> false` transitions ease out smoothly (`1 - ease(track.fraction)`) across `dur` (and handle `show: false -> true` cleanly if applicable without introducing a snap), instead of collapsing in a single frame at `u === 1`.
   - Thread numeric `phoneGazeWeight` through `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js` (`:360,466`), preserving boolean `ownsPhone()` (`owners > 0`) and the existing convergence callback argument positions. Apply the source-weighted aggregation in Decision (6287); carry numeric gaze weight separately through capture/replay save-restore, per-frame reset, and release paths.
   - Update Live (`dashboard-companion-vrm.js:405-407`) and Rig Studio (`dashboard-companion-rig-studio-preview.js:168-172` + `dashboard-companion-vrm-phone-tap.js:344,352-362`) so `convergeEyes` scales smoothly by `phoneGazeWeight` (reaching `0` continuously by `u === 1` with no single-frame iris jump).
2. **Outgoing attachment anchor staging & cycle-handoff (#103):**
   - Update `stage-plan.ts` (`:23-31,69-72`) so transitioning (`duration > 0`) prop/IK cues include `previous`-cue anchors in their stage dependencies (mirroring `ik_off` at `:25`), ensuring `ik:hand_l` (or any outgoing attach source) evaluates before `prop:phone` computes `memory.from` in both live playback and scrub mode.
   - Extend cycle-handoff eligibility (`stage-plan.ts:88-101`, esp. `:95-97`) to handle the outgoing attach handoff case reusing `handoffLookup` (`mixer.ts:170-199`), ensuring valid outgoing/incoming anchor transitions do not trigger spurious cycle errors or fall back to pre-IK bone poses.
3. **Regression tests:**
   - Add Clip V2 unit tests (mirroring existing `palm-runtime.test.ts:125` and `engine.test.ts:261`):
     - **#102 eye-fade continuity:** verify `phoneGazeWeight` decreases monotonically across `show: true -> false` over `dur` (e.g., `0.22` and `0.18`), equals `0` at `u === 1` without a discontinuity between `u = 0.99` and `u = 1.0`, and keeps `ownsPhone()` boolean from visible owners (including a zero-gaze/positive-owner case). Cover complementary source crossfades, source fade-out, hidden contributions, and reset/replay leakage against Decision (6287).
     - **#103 outgoing handoff scrub continuity:** verify scrubbing directly to `t = 0.800` (and across `[0.800, 0.895]`) during a `palm_l -> laptop#keyboard` handoff while head tracks `phone#screen` evaluates `ik:hand_l` before `prop:phone`, producing continuous `phone#screen` / head pose at `t = 0.800` with no snap and no `(pos_of palm_l - pos_of palm_l)` workaround, plus outgoing cycle-handoff coverage.
   - Add/update JS tests covering `dashboard-companion-vrm-clip-rig.js` / `convergeEyes(weight)` numeric weighting using the existing Node/VM harness in `agents-plugin-tool/internal/wsdashboard/testdata/companion-directional-gaze.test.cjs` (`#L163-L165` instruments `convergeEyes`).
4. **Verification:**
   - From `agents-plugin-tool/`, run `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (scripts: `agents-plugin-tool/frontend/package.json#L6-L13`; mandatory gates: `ai-docs/manuals/frontend-authoring.md#L198-L222`). The verify script runs typecheck, unit tests, Node suites and frontend contract/static guards.
   - From repository root, run `python3 agents-plugin-tool/scripts/generate-package-assets.py` for generated package asset parity; run targeted companion Go/VM tests (`go -C agents-plugin-tool test -count=1 -run Companion ./internal/wsdashboard`). Use `ws/exec.locked` for the full dashboard package or other heavy suites; targeted fast checks can run unlocked (`ai-docs/manuals/frontend-authoring.md#L215-L222`).
   - Run `go -C agents-plugin-tool test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`.
   - Complete the live-source visual peek/look gate for both Live companion playback and Studio preview/scrubbing (`ai-docs/manuals/frontend-authoring.md#L221-L222`; `ai-docs/manuals/live-ui-workflow.md`), without editing local user packs.
   - `git diff --check`.

### Result (3b78e33b96) - 2026-12-20

- **#102** Live and Rig Studio now ease phone convergence independently of visible ownership. The mixer sums visible source contributions with mask and blend weights, and the rig clamps the combined phone aliases. Interrupted fades preserve the partial weight during playback, scrubbing and release. The existing numeric `convergeEyes` implementation needed no change.
- **#103** The planner stages outgoing attachments and the IK predecessors sampled during an active transition. Compile validation, runtime ordering, palm omission and grip capture share that rule. Eligible handoffs pin the boundary grip once per entry and refresh on a new loop or capture revision. Permanent cycles still fail.
- **Compatibility** T0. All new state is in memory. No changes to clip files, manifests or user packs.
- **Verification** Built 95 bundles with `node frontend/build.mjs --install` (one unrelated size warning for `remote-chat.mjs`). `npm run --prefix frontend verify` passed with 7,182 passes, six unrelated skips and no failures. The asset generator and `--check`, Go Companion tests, Go wait and Windows static guards, and `git diff --check` passed.
- **Visual check** In isolated Chromium using this branch's live source and a synthetic VRM, the phone screen moved 0.00102 scene units from 0.799 to 0.800 s, down from 0.28379 before the staging fix. Studio gaze weights were 1, 0.5, 0.000003 and 0 at 1.08, 1.19, 1.298 and 1.300 s. Live playback also eased to zero. Inspected both views and recorded no page errors.
- **Full review** Four independent reviewers covered `fc394358cd..5010f288ac`. The repair range `5010f288ac..3b78e33b96` corrected interrupted fades and stale loop grips, unified the solver boundary check and tested the exact capture arguments. Four fresh reviewers recorded clean receipts on the repair.
