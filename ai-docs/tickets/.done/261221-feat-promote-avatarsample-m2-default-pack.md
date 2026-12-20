---
title: "avatarsample_m2 공식 번들 컴패니언 기본 팩 승격 (40클립 · 상태 머신 메모리 · 테스트 갱신)"
blocked-by:
  - 261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage
related:
  261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage: "#102/#103 engine fix already landed on develop"
  261221-feat-companion-sm-ephemeral-memory: ephemeral memory host seam consumed by promoted state-machine.js
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0bb0b8d8ca6a3a4f
sage-review-completeness-reviewed: 0bb0b8d8ca6a3a4f
completed: 2026-12-21
---

# Promote avatarsample_m2 Animation & State Machine Snapshot to Official Bundled Default Pack

## Background

Owner requested (2026-12-21 06:53 KST, relayed via peer `avatarsample_m2` `id:ranchchaperonereformedmud`) promoting the current saved animation edits from read-only source `/Users/kang-sw/.ws/companions/avatarsample_m2` (Studio `pack_rev 9ac709591613d675c622d8ce4bd1a472`) into the official bundled companion default pack at `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/` on `develop`.

An independent read-only SHA-256 and canonical-JSON diff audit (`id:seventyscowlingashespulp`) plus Art/QA Lead static review (`리서치`, `id:worksighingtibiaunheated`) confirmed all 4 claimed source hashes, verified the 40-clip set (14 sentinels + 26 actions: 27 updated common clips + 13 newly authored action clips, 0 removed), verified `#102/#103` engine compatibility on `develop`, and identified the exact `catalog.json` transform and embedded/browser test updates required in the promotion commit.

## Decisions

- `(6347)` [confirmed, Owner request 2026-12-21 06:53 KST]: Promote the pinned read-only snapshot from `/Users/kang-sw/.ws/companions/avatarsample_m2` into `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/` on `develop`, leaving `/Users/kang-sw/.ws/companions/avatarsample_m2` strictly untouched.
  - Verified source SHA-256 baseline (must be re-verified before copying; abort if source changed):
    - `pack.json`: `5a00fbde27a14987e8917b3f6407faf45b557e9e8fa4c663b0ddd5480120e77c`
    - `state-machine.js` (`61,355 B` / `65,536 B` hard cap): `7ca8cc528ed023d304f17350bb139fa5969b06f5ebfba78d098bc376814d4f85`
    - `clips-v2/phone_facedown_merong.clip2.json`: `c1be9dfab270549b9e11e6dd29c3f81e1955661297aaba361b1da9c9f491c9e2`
    - `clips-v2/phone_putdown.clip2.json`: `04c503b80c312ec3dadbf787118492a3faa333319c8396fb8edc27cc378b3a63`
  - Excluded artifacts (NEVER copy into repository): `.ws-install.json`, `model.vrm`, `docs/`, `clips-v2-archive/`, `backup/`.

- `(6348)` [confirmed, Art/QA Lead `리서치`]: **Copy all 40 `clips-v2/*.clip2.json` and `state-machine.js` byte-exact**:
  - Promote all 40 clips (14 sentinels + 26 actions, including all 13 new action clips: `caught_glance`, `chin_rest`, `desk_hello`, `desk_stretch`, `desk_yawn`, `eye_rub`, `listen_tilt`, `look_back`, `phone_peek`, `pillow_rise`, `read_closer`, `shoulder_release`, `slow_blink`, and all 27 updated common clips) and `state-machine.js` (`61,355 B`) byte-exact without reformatting.
  - Preserve `phone_putdown.clip2.json` and `phone_facedown_merong.clip2.json` byte-exact (authored timings, `via` paths, and gaze keys). Static Art/QA verification established that `#102` scales eye convergence on hide (`companion-clip-v2/track.ts:218,286-293,325`) distinctly from the authored head IK/look targets (`phone_putdown.clip2.json:29-55`, `phone_facedown_merong.clip2.json:31-38,56-57,75-76`), and `#103` uses `arm -> prop -> head` ordering (`stage-plan.ts:73-85,147-150,191-195; track.ts:245-251`) rather than the outgoing pin, so removing `via` alters authored acting. Do NOT simplify as incidental cleanup; only if focused runtime verification exposes a visible regression should affected keys be isolated and reported with evidence before altering motion.
  - Rejected: stripping `via`/gaze keys blindly after `#102/#103` landed.

- `(6349)` [auto-confirmed technical]: **Intentional `pack.json -> catalog.json` transform**:
  - Transform source `pack.json` into `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/catalog.json` by stripping pack-instance top-level keys (`schema`, `id`, `name`, `model`, `props`) and retaining only `stateMachine: "state-machine.js"` and `clips_v2`.
  - Keep `expose: false` across all 40 entries and preserve all clip marks, loop ranges (`phone_glance` `[1.15, 2.5]`, `sleepy_deep` `[1.5, 5.5]`), prop handoffs, and priority/opt-out metadata.
  - Preserve official Korean descriptions on `laptop_swap`, `laptop_swap_1`, and `laptop_swap_2` from current `develop` `catalog.json` instead of replacing them with shorter/empty source descriptions.

- `(6350)` [confirmed, Art/QA Lead `리서치`]: **Embedded base-integrity, authority, and browser regression verification**:
  - Update the regular-build helper in `agents-plugin-tool/internal/wsdashboard/companion_pack_base_override_test.go:58-72` from `27` to `40` effective catalog keys alongside the browser-tagged integrity test.
  - Update `agents-plugin-tool/internal/wsdashboard/companion_pack_base_override_browser_test.go:14` (`TestCompanionBaseIntegrity`) hard-pinned base clip count from `27` to `40`, keeping catalog sync (`:32`), digest, script validation, and no-local-ID guards intact (do NOT raise the 65,536 B script cap).
  - Update `agents-plugin-tool/internal/wsdashboard/frontend-companion-default-pack-authority.test.js` in the same commit (matching prior promotions `8430116d53` and `e4b04d7dcd`) with deterministic `Math.random` seeding where needed, protecting:
    - deep sleep -> `pillow_rise` pose continuity + `zzz` clear,
    - directional knock (`dirX`/`dirY`) + repeat knock downgrade (`sleepy_startle`/`wakeup_jolt` -> `knock_startle`),
    - coffee `grab@620ms` emitting one anchored steam cue despite duplicate marks and none if interrupted,
    - updated `zzz` spawn shape (`scale`/`anchor` gated by `allowsCue`) and updated idle/fatigue/break boundaries (`35/75/130/210/300s` + fatigue shift).
  - Dogfood `#214` discipline (NO blanket skip): preserve the 65s daytime settled-idle phone-hidden guard (`companion-state-machine-default-pack.browser.cjs:275-280`) and single-error cry + rail-alert bleed (`companion-state-machine-stage.browser.cjs:155-165`). Compare failure signatures on the same base commit and inspect the effective idle clock and phase across the 75s boundary before adjusting any assertion.
  - The `studio.browser.cjs:133-143` failure uses a local script-less pack and does not intersect this embedded-default promotion; do not expand scope to repair it. The default-pack `:279` and stage `:155-167` checks do intersect and require same-base comparison.
  - Validate the packaged candidate explicitly (do not rely solely on source-local `docs/verify-character.mjs`, which reads user files only).

- `(6351)` [auto-confirmed announced, `ai-docs/manuals/release-compatibility.md` & `policy.cosmetic-avatar-max-t1`]: **Compatibility Tier: T0 transparent (at most T1 cosmetic)**:
  - Citation: `policy.cosmetic-avatar-max-t1`, Owner `(2518)`, and `ai-docs/manuals/release-compatibility.md` Rows 41 and 58. Explicitly verify clean cold-start degradation when `ctx.memory` and `ctx.setMemory` are absent.
  - Bundled default-pack assets are embedded in the Go binary via `//go:embed` (`companion_pack_base_override.go:19`). The promoted `state-machine.js` guards `ctx.memory`/`ctx.setMemory` access with a safe legacy-host fallback and keeps its memory payload (~17 flat scalars) well under the host 1,024 B / depth limits. No MCP tool/schema, wire protocol, or shared store format changes.

- `(6365)` [auto-confirmed technical, fact-populator visual-evidence gap]: Use the Owner-approved pinned source motion in `(6347)`–`(6348)` as the visual reference, with source and packaged-candidate captures compared side by side under identical engine, model, camera, input context, random seed, and sample times. This measures promotion fidelity without inventing a new art target. Static Art/QA approval is not a runtime visual pass.
  - Reference paths: [source phone_putdown](/Users/kang-sw/.ws/companions/avatarsample_m2/clips-v2/phone_putdown.clip2.json), [source phone_facedown_merong](/Users/kang-sw/.ws/companions/avatarsample_m2/clips-v2/phone_facedown_merong.clip2.json), and [source state machine](/Users/kang-sw/.ws/companions/avatarsample_m2/state-machine.js); hashes remain those in `(6347)`.
  - Store implementation captures and their comparison index under `ai-docs/tickets/assets/261221-feat-promote-avatarsample-m2-default-pack/`, linking exact source/candidate capture paths and matched conditions from `### Result`. Capture the approved source before promotion and compare against the packaged candidate for the handoff/hide samples and Live/Studio checks in Phase 1.
  - Rejected: treating hash parity or static approval alone as visual regression evidence; using the superseded bundled animation as the approved art target.

- `(6366)` [auto-confirmed technical, autonomous design-review fixture finding]: Use a temporary source-pack fixture and explicitly select the same real VRM for both source and packaged-candidate capture runs via `WS_VRM1_SAMPLE`. Existing browser fixtures otherwise silently select a synthetic model. Record model path/digest and fixture configuration with the captures; keep temporary fixtures outside the tracked deliverable and keep the source read-only.
  - Align existing authority-test fixtures with the promoted script's sleep cadence, cue caps/deduplication, nonempty queue invariant, `coffeeWait`, and fatigue handling alongside `(6350)`. The production update enforces a nonempty queue; repair the internal empty-queue fixture rather than changing the byte-exact script or weakening user-visible assertions.
  - Rejected: allowing unmatched synthetic/real models to stand as promotion-fidelity evidence; changing runtime behavior to preserve obsolete internal test fixtures.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

- Source read-only invariant: executing lead must grant the worker read-only path access to `/Users/kang-sw/.ws/companions/avatarsample_m2`; worker must NEVER write to or modify anything in that directory.
- Script size cap: `default-pack/state-machine.js` is an existing single-file sandboxed runtime asset (`45,957 B` -> `61,355 B`, under the `65,536 B` Go cap at `companion_state_machine.go:21,49-50`); copy byte-exact without reformatting or changing the cap.
- Unified test wait criteria (`testing.md`, `frontend-authoring.md`): no new raw sleeps or timeout literals in modified tests.
- Size guards: do not add a `.gitattributes` exemption for `default-pack/state-machine.js`. Its tracked base is already `45,957 B` (above 40 KiB); the `61,355 B` candidate stays below both its 65,536 B runtime cap and the 80 KiB hard guard without a new 40 KiB crossing. Confirm every promoted `.clip2.json` stays below 40 KiB, and watch `frontend-companion-default-pack-authority.test.js` (`35,991 B` at drafting) against the 40 KiB soft limit.
- Integration handoff: require `pre_review: "full"`, meaning complete four-lens clearance over the exact implementation `<base>..<head>` range before RTM to Main; report the exact cleared range.

## Prior Decisions

- af29c8744d (2026-12-13, commit): "Owner-approved cosmetic companion promotion (max T1 per policy.cosmetic-avatar-max-t1) from Rig Studio avatarsample_m2" — bearing: supports
- 261213-feat-companion-knock-gaze-and-live-parity (2026-12-13, commit): "Reconciled cleanly onto develop@6ee02949f7 preserving all 13 promoted state-machine.js bugfixes (exact +9/-3 knock-gaze delta over af29c8744d)." — bearing: constrains
- 7c4f35ff3d (2026-12-10, commit): "TestBrowserTagGuard parses full test ASTs, requires browser on browser-named files, and rejects direct Node spawns in default-buildable files." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 40 clips plus state-machine.js and catalog.json under agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/; three existing test files |
| scope.surface | internal | Embedded default-pack assets consumed by the existing companion runtime; no exported symbol added |
| scope.new_public_symbol | no | Phase 1 copies assets and updates existing tests; none |
| scope.new_type_contract | no | Existing catalog and optional memory context contracts reused; no type/signature change planned |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/companion_pack_base_override_test.go; agents-plugin-tool/internal/wsdashboard/companion_pack_base_override_browser_test.go; agents-plugin-tool/internal/wsdashboard/frontend-companion-default-pack-authority.test.js |
| complexity.reuse_points | confirmed | companionBase and TestCompanionBaseIntegrity; existing Clip V2 evaluator and browser harnesses |
| complexity.side_effect_risk | moderate | Changes bundled motion and idle scheduling for every companion inheriting the base pack |
| risk.correctness | high | Forty changed/new clips and a larger state machine require handoff, gaze, timing and memory regression verification |
| risk.fit | moderate | Byte-exact source promotion must coexist with catalog-only description preservation and the script cap |
| risk.test | high | Existing idle and stage assertions can cross the new fatigue boundaries; packaged visual verification still required |
| risk.security_or_contract | moderate | Sandboxed script consumes optional bounded host memory; existing limits and legacy-host guards must remain effective |

## Phases

### Phase 1: Promote default-pack assets and verify packaged candidate

1. **Asset promotion (`agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/`)**:
   - Re-verify the 4 source SHA-256 hashes in `/Users/kang-sw/.ws/companions/avatarsample_m2` before copying.
   - Copy all 40 `clips-v2/*.clip2.json` files and `state-machine.js` byte-exact (confirming parity with source SHA-256 and `61,355 B <= 65,536 B`).
   - Transform `pack.json` -> `catalog.json` per `(6349)` (strip `schema/id/name/model/props`, keep `stateMachine: "state-machine.js"`, keep all 40 entries with `expose: false`, preserve official `laptop_swap/_1/_2` Korean descriptions).
   - Confirm excluded artifacts (`.ws-install.json`, `model.vrm`, `docs/`, `clips-v2-archive/`, `backup/`) are absent from the git diff and `/Users/kang-sw/.ws/companions/avatarsample_m2` is untouched.
2. **Test alignment (`internal/wsdashboard/`)**:
   - Update the regular-build `companion_pack_base_override_test.go:58-72` effective-key count from `27` to `40`, preserving duplicate-key and effective-catalog guards.
   - Update `companion_pack_base_override_browser_test.go:14` (`TestCompanionBaseIntegrity`) expected clip count from `27` to `40`.
   - Align authority-test fixtures per `(6366)` (sleep cadence, cue cap/deduplication, nonempty queue, `coffeeWait`, fatigue) without altering promoted assets or weakening behavior checks.
   - Update `frontend-companion-default-pack-authority.test.js` per `(6350)` (preserving deep sleep -> `pillow_rise` + `zzz` clear, directional knock + repeat downgrade, coffee `grab@620ms` single anchored steam / interrupt guard, `zzz` spawn shape, and idle/fatigue boundaries).
3. **Verification**:
   - Run Go base-override unit and browser-tagged tests: `companion_pack_base_override_test.go`, `companion_pack_base_override_browser_test.go` (`TestCompanionBaseIntegrity`).
   - Run Clip V2 / gaze / authority suites: `agents-plugin-tool/frontend/src/lib/companion-clip-v2/engine.test.ts`, `agents-plugin-tool/frontend/src/lib/companion-clip-v2/palm-runtime.test.ts`, `agents-plugin-tool/internal/wsdashboard/testdata/companion-directional-gaze.test.cjs`, and `frontend-companion-default-pack-authority.test.js` (`frontend_node_suites_test.go`).
   - Focused `#102/#103` regression verification on the actual promoted `phone_putdown.clip2.json` and `phone_facedown_merong.clip2.json` clips: compare isolated cold scrub vs sequential sampling at handoff start/mid/end and just before/at hide completion (no hand/phone/head pop, phone remains until hide end, isolated `phoneGazeWeight` smoothly reaches zero; check live neutral directional input vs Studio preview). If any visible regression occurs, stop and report isolated keys/evidence rather than silently editing clip motion.
   - Prepare the temporary source fixture and matching real-model selection per `(6366)`. Capture and inspect source-reference versus packaged-candidate results side by side per `(6365)`; record exact artifact paths and matched conditions in `### Result`. Source files stay read-only.
   - Run Playwright browser suites (`companion-state-machine-default-pack.browser.cjs`, `companion-state-machine-memory.browser.cjs`, `companion-state-machine-stage.browser.cjs`), comparing any `#214` failure against the same base commit without blanket skips.
   - Check size guards per Constraints, including all 40 clip files and the authority test; add no state-machine `.gitattributes` exemption. Verify that the promoted script runs without `ctx.memory`/`ctx.setMemory` on a legacy-host context and degrades cleanly to cold start.
   - Obtain full four-lens review clearance over the exact implementation `<base>..<head>` range before RTM (`pre_review: "full"`).
   - Report verified SHA-256 parity (candidate vs source), test outputs, and any discrepancies/blockers in `### Result`.

### Result (2443ac54f9) - 2026-12-21

Promoted Studio revision `9ac709591613d675c622d8ce4bd1a472` in `50828df9c8`. All 43 source hashes matched before and after. All 40 clips and the 61,355-byte script matched their source SHA-256 digests byte for byte, including both phone motions and their authored gaze and `via` paths. The SHA-256 of the 41 sorted `sha256sum` rows (relative paths) is `3749a825899ca8fbae583595dc93033db0d1b15697ba9d179234e868d008bb73`. The catalog matched (6349) exactly, including 14 sentinels, 26 actions, all 40 entries hidden and three official Korean descriptions. No excluded files or size exemptions entered the diff. The largest clip was 13,447 B and the authority test was 40,302 B. T0 as scoped in (6351). The legacy-host fixture cold-started without either memory API and the current-host payload fit 1,024 B. An additional Node smoke test imported fresh copies of the promoted script. Each 223–224 B save restored `idle_relaxed`, `sleepy` or `sleepy_deep` after 2 s, returned to `idle` at the 30-minute expiry and let current work choose `phone_browse`.

**Packaged motion.** [Comparison index](../assets/261221-feat-promote-avatarsample-m2-default-pack/comparison.json) · [Live source](../assets/261221-feat-promote-avatarsample-m2-default-pack/source-live.webp) / [Live candidate](../assets/261221-feat-promote-avatarsample-m2-default-pack/candidate-live.webp) · [Studio source](../assets/261221-feat-promote-avatarsample-m2-default-pack/source-studio.webp) / [Studio candidate](../assets/261221-feat-promote-avatarsample-m2-default-pack/candidate-studio.webp).

- Captured the temporary source pack before promotion. Repeated with the original base assets in a Go overlay for the seeded pair. The candidate used only a model and minimal manifest, inheriting the embedded default pack. Both selected `WS_VRM1_SAMPLE=/Users/kang-sw/.ws/companions/avatarsample_m2/model.vrm` (SHA-256 `a197ea00e9c8267c8c5a06874960bfa25a01f76a15124e794b8ee9630b42f0fa`). Same Clip V2 build, Chromium SwiftShader, 1680×960 dark viewport, matched cameras per view, V8 seed 6365, Live neutral 1/60 s steps plus residual and Studio cold scrubs. The real model and temporary capture fixtures stayed outside Git.
- #102/#103 matched side by side across 32 frame pairs, 108/108 comparison checks. Handoff samples were 0.8/0.8475/0.895 s for `phone_putdown` and 0.7/0.743/0.786 s for `phone_facedown_merong`. No hand, phone or head pop was visible. The phone stayed visible through 1.299/1.239 s. Gaze faded monotonically to zero and ownership cleared exactly at 1.30/1.24 s. Live and Studio gaze weights agreed. Maximum cold vs sequential sample deltas were under 0.00000120 and 0.000352 respectively on both packs. Source vs candidate engine deltas were zero. Minor pixel differences are recorded in the index.

**Regression checks.** #214 reproduced on `db4f0eef33` and the promoted pack. The 65 s jump reached roughly 77 s of effective idle, passing the daytime pause threshold. Both runs saw an unbound lock service (503) and a post-reset stage timeout when the cry ended before the bleed envelope reached 0.2. The fixtures now measure elapsed idle from the jump, select daylight via the browser timezone, bind isolated locks and close the settings tab after all cross-tab checks. The integrated run observed 65.77 s at local hour 12 with the phone hidden on settled `idle_relaxed`. A single error produced cry and rail bleed together, including after reset. The separate script-less Studio scenario remains outside (6350).

Both Go catalog guards now expect 40 clips. The seeded authority suite covers the daytime and fatigue thresholds, deep sleep wake via `pillow_rise`, gated `zzz` cues, direction-preserving repeated knock downgrade and single steam emission at the authored 620 ms coffee grab, including duplicate and interrupted marks.

The first frontend run caught a Studio test reading steps 8 and 19 of the changing bundled `sleepy_deep`. The test now uses the byte-exact historical clip from `db4f0eef33` to retain the original `desk_reach` transition into a hand with no authored rotation. All original edit and reload assertions remain.

- `npm run --prefix frontend verify` passed typecheck, 4,770 unit tests, 2,537 Node tests and both contract gates. The Node runner excludes three unrelated Chromium composer checks. Asset generation `--check` and `git diff --check` passed.
- Clip V2 engine 36/36, palm 16/16, directional gaze 8/8, authority 50/50, historical replay 4/4. Untagged Go base and static guard tests, browser-tagged base integrity, authority, gaze, stage, memory and default-pack suites, and Go vet passed. No targeted skips or warnings.

**Review.** Four independent large reviewers recorded clean receipts for correctness, fit, tests and performance over `db4f0eef33266cd2ac2925480e6f63b8defe2af2..2443ac54f94cd56bd9e9f18a63a13d0d7aa9515d`. No Critical or Important findings and no escalation. The test review noted one optional improvement to automate the promoted-script memory round trip exercised manually above.
