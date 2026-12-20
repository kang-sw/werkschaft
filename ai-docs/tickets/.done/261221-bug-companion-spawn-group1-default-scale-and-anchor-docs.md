---
title: "컴패니언 Group 1 큐 기본 스케일 0.75 통일 및 스폰 앵커 문서 동기화"
sage-review-design: completed
sage-review-completeness: completed
related:
  - 261207-feat-companion-laptop-bubble-top-left-and-scale
sage-review-design-reviewed: 65371a7e29ff060c
sage-review-completeness-reviewed: 65371a7e29ff060c
completed: 2026-12-21
---

# Align Group 1 Omitted Cue Default Scale (0.75) in Spawn Validator and Sync Anchor Docs

## Background

Commit `3976657bd4` applied `CUE_SCALE = 0.75` at the JavaScript renderer seam
(`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spawn.js:30,40-41,281,315`)
and documented the Group 1 default in
`ai-docs/manuals/companion-spawn-stickers.md:96-99,162-164`. The frontend
validator still unconditionally materializes `scale: 1` when `raw.scale ===
undefined` at `agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.ts:42,61`.

Because `validateSpawns` in `intent.ts:144` and `validateSpawn` in
`mixer-state.ts:306` run before `fromMixer`, `e.scale ?? defaultScale(e.assetId)`
does not fire for script or mixer Group 1 cues (`mail_sent`, `mail_new`,
`agent_spawn`, `agent_done`). They therefore render at `1` instead of `0.75`,
including the default pack's `queueCue` output at
`agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/state-machine.js:888-891`.

The same manual also has a stale generic table row at `:49` that says the
default is unconditionally `1`, and it omits anchors already supported by the
clip rig at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js:221-282`:
`desk#laptop`, `desk#spot`, `desk#surface`, and the `phone#screen` alias for
`smartphone#screen`.

## Decisions

- **Compatibility tier: T1 display-degraded at most (cosmetic only;
  `ai-docs/manuals/companion-spawn-stickers.md:12-13`,
  `ai-docs/manuals/release-compatibility.md:63`).** A newer validator emitting
  `scale: 0.75` is accepted and clamped cleanly by the predecessor renderer
  (`3976657bd4:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spawn.js#L235-L280`)
  and the current HEAD renderer
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spawn.js#L236-L281`).
  The current validator emitting `scale: 1` renders at `1` on both checked
  renderers. This is cosmetic only: no stored data is lost, and explicit
  numeric `scale` remains authoritative on both checked renderers.
- **Align omitted `scale` in the validator (technical).** In
  `agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.ts:26,39-42`,
  resolve `raw["scale"] === undefined` to `0.75` for `kind: "particle"` Group 1 presets
  (`mail_sent`, `mail_new`, `agent_spawn`, `agent_done`, matching `GROUP1` in
  `dashboard-companion-vrm-spawn-atlas.js:10-12` and `CUE_SCALE = 0.75` in
  `dashboard-companion-vrm-spawn.js:30,40-41`) and to `1` for Group 2 and
  custom assets. Keep `scale` materialized as a clamped finite number on
  `CompanionSpawn`, preserving the DTO shape and the renderer's `defaultScale`
  fallback.
- **Reconcile `ai-docs/manuals/companion-spawn-stickers.md` (technical).**
  Update `:49` to reference the Group 1 (`0.75`) versus Group 2/other (`1`)
  default rule at `:96-99`. Document the existing code-supported anchors from
  `dashboard-companion-vrm-clip-rig.js:221-282`: `desk#laptop`, `desk#spot`,
  `desk#surface`, and the `phone#screen` alias alongside
  `smartphone#screen`. Note the validator's `camera`/`camera#*` rejection
  (`agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.ts#L19`)
  without weakening validation; the renderer helper rejects literal `camera`
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spawn.js#L38`).
- (6332) **Keep custom sticker defaults at `1`, including Group 1 ID collisions
  (announced; auto-confirmed from populator decision gap).** Apply `0.75` only
  to validated `kind: "particle"` entries whose `assetId` is a Group 1 preset;
  validated `kind: "sticker"` entries retain `1` even when a catalog sticker
  shares `mail_sent`, `mail_new`, `agent_spawn`, or `agent_done`. This preserves
  this ticket's custom-asset decision and the predecessor's explicit pack-sticker
  exclusion (`261207-feat-companion-laptop-bubble-top-left-and-scale`, Decisions,
  "leaving ... pack stickers ... at 100%"). Asset-ID-only normalization would
  change custom sticker defaults and is rejected. Parity with `pop()` is scoped
  to the built-in preset fixture without a pack override; existing renderer
  behavior for colliding pack IDs remains outside this validator fix.
- **Synthetic fixtures only.** Keep all tests synthetic and pack-neutral; no
  test may depend on a local external pack.
- **Rejected alternatives.** Leaving `scale` `undefined` on validated
  `CompanionSpawn` unnecessarily widens DTO consumer types when materializing
  `0.75` directly keeps all consumers uniform. Changing the renderer and docs
  back to `1` contradicts commit `3976657bd4` and the default pack's
  `queueCue` behavior.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Preserve the contract in `ai-docs/manuals/companion-spawn-stickers.md` while
  correcting its stale scale row and anchor inventory.

## Prior Decisions

- 3976657bd4 (2026-12-07, commit): "Applied the 0.75 default at the pop() renderer seam so Group 1 cues inherit proportional float lift, explicit scale remains authoritative, and Group 2 presets stay at 1." — bearing: supports
- 261207-feat-companion-laptop-bubble-top-left-and-scale (2026-12-07, Decisions): "Keep the anchor identifier unchanged rather than introducing a new anchor name" — bearing: constrains
- e2b5368687 (2026-12-07, commit): "Share the entry validator and Violation class across legacy intent and update-mode mixer validation so both paths normalize the same transient cosmetic contract (T1 maximum)" — bearing: constrains
- 49f96714fc (2026-12-07, commit): "documents what shipped (code is the source of truth), no code changes." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names spawn.ts, companion-spawn-stickers.md, spawn.test.ts, and frontend-companion-vrm-spawn.test.js. |
| scope.surface | cross-module | validateSpawn feeds intent.ts#L144 and mixer-state.ts#L306; renderer consumes materialized scale at dashboard-companion-vrm-spawn.js#L281. |
| scope.new_public_symbol | no | Phase 1 adjusts existing validateSpawn; no new export required by the plan. |
| scope.new_type_contract | no | Decisions retain CompanionSpawn shape and numeric scale; spawn.ts#L61 returns the existing DTO. |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.test.ts; agents-plugin-tool/internal/wsdashboard/frontend-companion-vrm-spawn.test.js. |
| complexity.reuse_points | confirmed | SPAWN_PRESET_IDS and SPAWN_DEFAULT_ANCHORS in spawn.ts#L7-L13; GROUP1 in dashboard-companion-vrm-spawn-atlas.js#L10; renderer test harness and existing parity test at frontend-companion-vrm-spawn.test.js#L540-L550. |
| complexity.side_effect_risk | low | Existing transient cosmetic scale normalization changes; Phase 1 preserves explicit scale, clamping, and DTO shape. |
| risk.correctness | moderate | Both intent and mixer paths materialize scale before renderer fallback; validated-to-renderer parity must exercise that boundary. |
| risk.fit | low | Confirmed Decisions align the validator with CUE_SCALE and the existing manual; anchor documentation follows implemented rig branches. |
| risk.test | moderate | Existing renderer parity test passes raw unvalidated input; Phase 1 must bridge the TypeScript validator and JavaScript renderer harness. |
| risk.security_or_contract | moderate | Shared validator contract must retain finite clamping and camera rejection; no schema widening is planned. |

## Phases

### Phase 1: Fix Group 1 omitted cue scale default in spawn validator, sync spawn-sticker anchor docs, and add end-to-end validated-mixer parity tests

Targets are exactly:

- `agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.ts`:
  derive the omitted-scale default from `kind: "particle"` and the Group 1
  preset set, retain `1` for Group 2 and custom stickers (including Group 1
  ID collisions), and continue materializing a finite clamped
  `scale`.
- `ai-docs/manuals/companion-spawn-stickers.md`: update the scale table row and
  document the supported desk anchors and phone-screen alias while retaining
  camera rejection.
- `agents-plugin-tool/frontend/src/lib/companion-state-machine/spawn.test.ts`:
  add isolated synthetic validator coverage for Group 1, Group 2, custom
  stickers (including Group 1 ID collisions), explicit, and clamped scales.
- `agents-plugin-tool/internal/wsdashboard/frontend-companion-vrm-spawn.test.js`:
  add a validated-spawn-to-`fromMixer` parity test using a synthetic pack
  without Group 1 overrides, proving an omitted Group 1 particle scale renders
  at the same `0.75` scale as `pop()`, while explicit scale stays authoritative.

Verification must include `npm run --prefix agents-plugin-tool/frontend verify`,
the focused `spawn.test.ts` and
`frontend-companion-vrm-spawn.test.js` runs (including the validated-mixer
parity test), and `generate-package-assets.py --check`. If Go tests or support
code are touched, also run `TestTestwaitRatchet` and
`TestWindowsTestStaticGuards`; otherwise no Go test changes are in scope.

### Result (6337ac44) - 2026-12-21

- Landed: `validateSpawn` materializes omitted `scale` as `0.75` only for
  `kind: "particle"` Group 1 presets (`mail_sent`, `mail_new`, `agent_spawn`,
  `agent_done`); Group 2, custom stickers, and Group 1 ID-collision stickers
  stay at `1`, explicit scale stays authoritative and clamped `0.25..4`, and
  the `CompanionSpawn` DTO shape is unchanged (T1 cosmetic / T0 DTO).
  `companion-spawn-stickers.md` scale row corrected and anchors
  `desk#laptop`, `desk#spot`, `desk#surface`, `phone#screen` (alias for
  `smartphone#screen`) documented, with validator `camera`/`camera#*`
  rejection noted against the renderer's literal-`camera` rejection.
- Tests: synthetic coverage in `spawn.test.ts` (Group 1 / Group 2 / custom /
  collision / explicit / clamped, intent + mixer paths) and a
  validated-mixer-to-`fromMixer` parity test in
  `frontend-companion-vrm-spawn.test.js` (synthetic pack without Group 1
  overrides; omitted Group 1 renders at `0.75` like `pop()`, explicit `2`
  stays authoritative).
- Verification: `node --test spawn.test.ts` pass 6/6;
  `node --test frontend-companion-vrm-spawn.test.js` pass 23/23;
  `exec.locked` chain `build.mjs --install` + `npm verify` (typecheck, test,
  test:node, contract incl. `TestFrontendSourceContract` /
  `TestJSTestwaitRatchet`) + `generate-package-assets.py --check` +
  `git diff --check` exited 0 (`ALL_OK`).
- Review: lead-approved `lite` scope over
  `e3e60d68a87cea8f054af82de011688da729b90c..6337ac44ffa229a33f70de24a96b355916b3ddab`;
  independent read-only `code-review-lite` clean with receipt recorded for
  exact code HEAD `6337ac44`, plus clean `code-review-performance:medium`;
  no `escalation:` signal in either artifact.
