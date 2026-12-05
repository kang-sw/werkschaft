---
title: "동반자 전신 모션 전면 Clip V2 이관: 센티널 훅 확장, 절차적 IK 충돌 억제, std:motion 기본 클립"
parent: 261201-epic-ws-companion-clip-v2-animation-system
related:
  261205-feat-two-bone-ik-continuity-and-deterministic-hysteresis: related
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9606e502d57101c3
sage-review-completeness-reviewed: 9606e502d57101c3
completed: 2026-12-06
---

# Companion Full-Body Motions → Clip V2: Sentinel Hooks, Procedural IK Suppression, std:motion Defaults

## Background

Owner decision `(2424)=a`: every remaining full-body companion motion runs on Clip V2 by default. Only the laptop swap transition and additive micro/ambient/FX layers stay procedural.

Today Clip V2 reaches the avatar through "sentinels": CoLead reports `activeSentinel` (`dashboard-companion-vrm-colead-frame.js`, search `const activeSentinel`), the avatar passes it to the clip runtime (`dashboard-companion-vrm-avatar.js`, search `clipRt?.sync`), and `selection()` in `dashboard-companion-clip-v2.js` resolves a pack `clips_v2.sentinels` entry. Only 7 sentinels exist (`idle`, `laptop_work`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`), duplicated in these lists: `SENTINEL_KEYS`/`SENTINEL_LOOP_DEFAULT` in `dashboard-companion-vrm-clip.js`, `SENTINEL_KEYS`/`SENTINEL_DEFAULTS`/`SENTINEL_STD_SEED` in `dashboard-companion-rig-studio-model.js`, and Go `companionSentinelKeys` in `companion_pack_clips.go`. Of these, only `laptop_work` has a built-in `std:motion` fallback (`selection()`); the other six are procedural unless a pack overrides them.

Full-body beats that are still procedural-only, because CoLead reports no sentinel for them: sleepy, reaction, the dizzy sway/shake/recover sequence, annoyed tap, phone browse, and phone facedown-merong. Fixed-pose CoLead computation (`computeCoLeadTargets`) and the avatar's procedural arm layers can also fight an authored clip pose.

## Decisions

- **Owner `(2424)=a` (settled):** Migrate all non-swap full-body motion to Clip V2; keep procedural only: `swap-out`/`swap-in`/`swap-settle`, and additive micro/ambient/FX layers (`phone-buzz` vibration/ring FX, `bleed`/`roam` breakout lean, breathing, sway, blinking, gaze/eye tracking, `drawDizzyFx`, `drawActionFx`, prop accent colors, glance-up, thinking eye roll, yawn).
- (2426) Announced: New sentinel keys are `sleepy`, `reaction`, `dizzy`, `dizzy_shake`, `dizzy_recover`, `annoyed_tap`, `phone_browse`, `phone_facedown_merong` (15 total). `reaction` is included because CoLead has a full-body `reaction` beat (`wantReaction`, `activeMode: "reaction"`), so `(2424)=a` covers it. Glance-up and thinking are head/gaze layers and stay procedural. `phone_buzz` stays procedural FX per `(2424)=a`. `phone_facedown_merong` follows the owner-provided name; the gesture ID `phone_merong_facedown` is unchanged.
- (2427) Announced: Selection precedence per sentinel is pack `clips_v2.sentinels` entry → pack legacy v1/vrma entry → built-in `std:motion/<key>` → procedural. A pack `clips-v2/<key>.clip2.json` overrides `std:motion/<key>`. Procedural runs only when the clip is absent, fails to load, or the clip runtime is not warm. This extends the existing `laptop_work` path in `selection()`. Cited from `(2424)=a`. Bundled defaults are subject to (2433).
- (2428) Technical: One shared sentinel registry (key list, loop default, prop, beat label) feeds JS runtime, Rig Studio model, and tests; Go keeps its own `companionSentinelKeys` list covered by a parity test against the JS registry. Rejected: independent per-file lists (the current drift hazard).
- (2429) Technical: Loop defaults — looping: `sleepy`, `reaction`, `dizzy`, `phone_browse`; one-shot: `dizzy_shake`, `dizzy_recover`, `annoyed_tap`, `phone_facedown_merong`. They follow when CoLead holds each beat (`dizzy` sway, browse and sleepy persist until the state changes; shake/recover/annoyed/merong are timed).
- (2430) Technical: The CoLead state machine remains the timing authority. Std clips for timed beats are authored to the CoLead durations (`KNOCK_ANNOYED_DURATION` 1.85s, `PHONE_MERONG_DURATION` 1.75s, `DIZZY_RECOVER_DURATION` 0.75s split 0.48/0.52 into shake/recover, existing knock/putdown values). `setSentinelDurations` is extended to the one-shot keys `annoyed_tap` and `phone_facedown_merong` (precedent: `knock_startle`, `wakeup_jolt`, `phone_putdown`); `dizzy_shake`/`dizzy_recover` durations stay fixed by the 0.48 split. Rejected: clip-duration-driven dizzy recover (it would move the shake/recover split and `dizzy` FX timing).
- (2431) Technical: Procedural arm/hand overrides yield by bone ownership (bones touched by the active clip sample), not by sentinel key. Reuses the `allowArm`/`leftOwned`/`rightOwned` mechanism already in `afterPose` of `dashboard-companion-vrm-avatar.js`. Rejected: per-sentinel hard-coded suppression tables (they drift from authored clips and break packs that author only one arm).
- (2432) Technical: Old binaries and old packs are T0. Go already drops unknown `clips_v2.sentinels` keys with a warning (`companion_pack_clip_v2_catalog.go`, search `not a sentinel key; dropped`), and JS `catalog()` skips keys outside `SENTINEL_KEYS`. A pack authored with the new keys loads on an old build with those entries ignored and procedural motion running. Verify that old-build pack writes preserve the unknown entries (`companionClipV2Object` opens `clips_v2`, then `companionSetEntry` uses `companionSentinelObject` on that object; agents-plugin-tool/internal/wsdashboard/companion_pack_clip_v2_routes.go#L139-L156; agents-plugin-tool/internal/wsdashboard/companion_pack_clip_routes.go#L286-L295; agents-plugin-tool/internal/wsdashboard/companion_pack_clip_routes.go#L333-L341) as part of Phase 1.
- **(2433) Owner-confirmed `=a`:** Every bundled `std:motion/<key>` sentinel default uses overlay semantics: it yields to the pack's existing pose/gesture VRMA animations (extends the `laptop_work` precedent at `dashboard-companion-clip-v2.js` `selection()`/`sync`, `selected?.overlay && hasLegacyAnimation ? null`). Packs without legacy pose/gesture animations get the full Clip V2 default; existing VRMA packs keep their authored look until they opt in with a pack `clips_v2.sentinels` entry (which is not overlay and wins per (2427)). Rejected: bundled defaults replacing pack animations (changes shipped VRMA packs' look).

- **Forward T0 clarification (continuation):** Only the original seven sentinel names are reserved action names. Existing declarations for the eight added anchors retain their legacy/v2 action namespace through catalog reads, Studio edits, imports, conversion, unpack, synchronization and deletion; an undeclared anchor routes to sentinels. Ambiguous action/sentinel declarations refuse writes without changing bytes or revision. Source evidence: exact-base `companion_pack_clips.go:47,269-282` and `companion_pack_clip_v2_catalog.go:131-143` accept those old actions; current `companion_pack_clips.go:66-73,285-291`, `companion_pack_clip_v2_catalog.go:135`, `companion_pack_clip_routes.go:327-393`, and `companion_pack_clip_v2_convert.go:107-117` preserve them. Raw manifests and file formats are unchanged; reopening reads the retained declarations directly, with no reconstruction or migration.

## Constraints

- **Compatibility Tier: T0** (`ai-docs/manuals/release-compatibility.md`). No schema bump; `ws-companion-clip/v2` and `clips_v2.sentinels` keep their shape. Only the accepted key set grows. Phase 1 pins the old-build behavior with source-line evidence and a test.
- Out of scope: laptop swap (`swap-out`/`swap-in`/`swap-settle`), additive layers listed in the owner decision, the two-bone IK solver internals (`261205-feat-two-bone-ik-continuity-and-deterministic-hysteresis`, related only; not a hard blocker), whiteboard/Rig Studio visual redesign.
- Every modified or new file stays under 40,960 bytes with LF line endings. Split new JS helpers into a new file when a file nears the limit (`dashboard-companion-vrm-colead-frame.js` ≈ 20.6 KB, `dashboard-companion-vrm-avatar.js` ≈ 35.3 KB is close: new avatar logic goes in a helper module).
- No per-frame allocation in the new gating paths (`ai-docs/manuals/performance.md`); no new file I/O in interactive paths. Std clips are served by the existing embedded `std` route and cached by ref.
- Frontend TypeScript changes follow `ai-docs/manuals/frontend-typescript.md` (author in `frontend/src`, regenerate assets, never edit generated output). Tests follow `ai-docs/manuals/testing.md` (event-driven waits, no sleeps).
- Every new `std:motion` clip is a valid `ws-companion-clip/v2` document that compiles through `frontend/src/lib/companion-clip-v2` and passes the existing std library tests.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

## Prior Decisions

- 18a98e016 (2026-12-05, commit): "Keep serialized channel names intact and gate restoration by physical object staging, including explicit hidden channels. Phone ownership aggregates across aliases." — bearing: constrains
- 1e671dc71 (2026-12-05, commit): "Use the existing classic history manager for Key, Auto-Key gestures, all timeline mutations, and lock restoration." — bearing: constrains
- 7ae5be46d (2026-12-01, commit): "Keep raw AST and the revision captured for the whole closure. A declared v2 failure retains v2 precedence." — bearing: constrains
- 8c1ac5433 (2026-12-01, commit): "Pose and gesture VRMA entries remain exclusive when the only competing clip is the bundled laptop-work overlay." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-{vrm-colead-frame,vrm-avatar,clip-v2,vrm-clip,rig-studio-model}.js; companion_pack_clips.go; frontend/src/lib/companion-rig-studio-author/{pack-sync,workspace,deck}.ts; ai-docs/manuals/companion-pet-rigging.md |
| scope.surface | cross-module | live avatar, Rig Studio, Go pack catalog and bundled std clips share sentinel keys |
| scope.new_public_symbol | yes | eight new pack-facing clips_v2.sentinels keys in Decision (2426) |
| scope.new_type_contract | yes | shared registry key/loop/prop/beat contract in Decision (2428); accepted manifest sentinel set grows |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/companion_pack_clip_v2_assets_test.go; frontend-companion-clip-v2-runtime.test.js; frontend-companion-rig-studio.test.js; proposed new test filenames unspecified |
| complexity.reuse_points | confirmed | selection/catalog read in agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-clip-v2.js#L25-L96; afterPose ownership read in dashboard-companion-vrm-avatar.js#L604-L629; embedded std loader in companion_pack_clip_v2_load.go#L18-L44 |
| complexity.side_effect_risk | high | replaces default full-body motion and arbitrates procedural arm and prop writes during transitions |
| risk.correctness | high | priority, timed beats, bone ownership and clip failure must preserve procedural fallthrough |
| risk.fit | moderate | shared registry must bridge classic JS, TypeScript authoring and Go parity without duplicating ownership rules |
| risk.test | high | requires priority/parity/fallback coverage, full state walk and live visual comparison across four beats |
| risk.security_or_contract | moderate | additive pack-facing accepted key set requires old-reader rejection and old-writer preservation proof |


## Execution history

Implementation began in `8a54c87e4`, with the comparison harness in
`744497667`, from exact fork base
`25bec9327ea333358f767b38d9e2929519fd5698`.
The first worker recorded its checkpoint in `3c4059f28` and stopped after
two procedural reference-page stalls at three rendered frames. The initial
Lite report `1f8fc8b3-01-findings.md` also identified the forward action-name
compatibility regression.

The explicitly authorized continuation fixed context lifetime in `f8f0a3cdb`
and declaration-aware compatibility in `67ea37230`. The completed verification,
visual evidence, and clean exact-base independent review are recorded below.
The six owner-directed clip assets still match the local adopted sources;
their existing std references, `avoid:false`, and 2.15-second wakeup duration
remain intact.

## Phases

### Phase 1: Sentinel registry, CoLead hooks, validators, Rig Studio

Add the eight new sentinel keys end to end, with no change to default visible motion yet (a pack clip drives them; otherwise procedural).

- Registry: extend `SENTINEL_KEYS`, `SENTINEL_LOOP_DEFAULT` (`dashboard-companion-vrm-clip.js`), `SENTINEL_KEYS`/`SENTINEL_DEFAULTS` (`dashboard-companion-rig-studio-model.js`), and Go `companionSentinelKeys`; apply (2428) and (2429). Any other consumer that enumerates sentinels (search `SENTINEL_KEYS` and `companionSentinelKeys`, the Rig Studio sentinel selector `dashboard-companion-rig-studio-sentinel.js`, and `frontend/src/lib/companion-rig-studio-author/{pack-sync,workspace,deck}.ts`) takes the new keys, with localized labels for any new UI string.
- CoLead `activeSentinel` priority in `dashboard-companion-vrm-colead-frame.js`, highest first and mutually exclusive with swap: dizzy sway → `dizzy`; dizzy shake → `dizzy_shake`; dizzy recover → `dizzy_recover`; knock kinds (`knock_startle`, `wakeup_jolt`, `annoyed_tap`); phone stages (`facedown-merong` → `phone_facedown_merong`, `typing`, `putdown`, `pickup` → `phone_hold`, `browse` → `phone_browse`); swap → none (procedural); `sleepy`; `reaction`; `laptop_work`; `idle`. Preserve current behavior of the existing seven keys. `phone_buzz` stage and swap stages still report no sentinel.
- Durations: extend `setSentinelDurations` handling per (2430).
- Compatibility proof (T0, (2432)): a test loading a manifest with new keys through the Go catalog parser and the JS `catalog()` with the OLD key set, asserting drop-with-warning and procedural fallthrough, plus preservation across a pack write.
- Verification: unit tests for priority order (each beat, forced override beats too), registry parity (Go list equals JS list), Rig Studio selector lists all 15 keys with correct loop/prop/beat defaults; existing sentinel tests still pass.

### Result (67ea37230) - 2026-12-06

The shared JS registry supplies all 15 keys, loop defaults, prop/beat metadata
and matching std seeds to runtime and Studio. Go parity and forced/automatic
CoLead state walks cover the full priority chain, duration propagation, swap
and buzz fallthrough. Original seven action-name reservations remain fixed.

The initial Important compatibility finding is resolved. All eight old action
names load from disk-authored legacy and v2 manifests, remain exposed and
playable, and retain their namespace during HTTP edits, Studio selection,
unpack, filesystem synchronization, VRMA import, conversion and deletion.
Conversion explicitly carries the source namespace into an empty v2 catalog.
Duplicate namespace mutations return 409 with unchanged manifest, clip bytes
and revision. Focused tests also pin old seven-key reader warnings, unknown
sentinel metadata preservation through legacy/v2 writes, and new-version reopen.

The resolver reads existing snapshot bytes and adds no filesystem operations.
Measured action-write parity for conventional versus all eight added names:
legacy `close:2 create:2 fsync:2 open:4 read:1 rename:2 write:2`;
v2 `chmod:1 close:1 create:1 fsync:1 open:4 read:2 rename:1 write:1`.
The retained pack manifest and clip blobs remain storage type 5.

### Phase 2: Procedural arm/hand/phone suppression under an active sentinel clip

Audit and fix everything in the live avatar path that overwrites or fights an authored Clip V2 sentinel pose, keeping additive layers.

- Audit (record findings in the Result): in `dashboard-companion-vrm-avatar.js` `updatePoseAndLook`/`afterPose` — `keyboardReach.apply` gating (`deskAvailable = !steppedClip && !pose?.full && ...`), the rail-alert `deskArmLock`, `S.coLead.applyArmIK` (phone-tap IK on the right arm, runs while `phoneTypingWeight` > 0 or the arm exists), the per-gesture handlers, and CoLead's phone prop placement (`syncPhoneToHand`) and laptop prop logic versus the clip `prop` opcodes (`attach`, `show`), for each of `phone_typing`, `phone_hold`, `phone_browse`, `phone_facedown_merong`, `laptop_work`, `dizzy*`, `sleepy`, `annoyed_tap`, `reaction`.
- Fix per (2431): procedural arm/hand IK/FK yields on bones the active clip owns; gaze, blink, breathing, sway, FX, prop visibility and accent color stay active. Prop ownership: when the clip drives a prop through a `prop` opcode CoLead does not also reposition it; when the clip has no `prop` step CoLead behavior is unchanged. Keep new avatar logic in a helper module (file-size constraint).
- Tests: regression that a clip-owned arm is not rewritten by `applyArmIK`/keyboard reach/desk lock, that an unowned arm still receives procedural IK, and that additive layers still apply with a sentinel clip active.
- Dependency: builds on Phase 1's sentinel signals. Does not alter `vrm-clip-solvers.js` internals (owned by the related IK ticket).

### Result (8a54c87e4) - 2026-12-06

The audit found phone-tap right-arm IK and gesture bone setters could overwrite
clip poses after mixing; keyboard reach and desk lock needed completed IK
ownership before their guards ran. The reusable TypeScript ownership helper
now gates these writes by touched bones/full ownership, leaves an unowned arm
available, and runs after validated IK staging but before spring updates.
Replay omits this presentation hook. Tests cover one-arm/full ownership,
release/reset, invalid IK staging and additive layers.

Phone hand synchronization, held-phone offsets, rest visibility, calibration
and laptop transforms could overwrite prop opcodes. Physical prop ownership
now blocks those transforms through explicit hidden channels and phone aliases
until release/disposal restores the baseline. Without prop steps, procedural
placement remains active. Gaze, blink, breathing, sway, FX and accent updates
continue. Solver internals are unchanged.

### Phase 3: std:motion defaults for every non-swap sentinel

Author and wire built-in fallbacks so every non-swap full-body motion runs on Clip V2 by default.

- Assets: add valid `std:motion/<key>.clip2.json` for `idle`, `phone_hold`, `phone_typing`, `phone_putdown`, `knock_startle`, `wakeup_jolt`, `sleepy`, `reaction`, `dizzy`, `dizzy_shake`, `dizzy_recover`, `annoyed_tap`, `phone_browse`, `phone_facedown_merong` (`laptop_work` and `idle`'s existing `std:pose/idle-relaxed` seed already exist; `idle` gets a motion clip so the fallback is uniform). Authored to match the current procedural pose and durations (2430), use `phone_check`/`laptop_work` as structural references (prop opcodes, fade, loop marks), and reuse `std:fx`/`std:hand` blends.
- Wiring: `selection()` in `dashboard-companion-clip-v2.js` returns the built-in ref for every sentinel after the pack and legacy lookups per (2427); update `SENTINEL_STD_SEED` so Rig Studio seeds sentinel overrides from the matching std clip. Every bundled default is returned with `overlay: true` per (2433), generalizing `laptop_work`'s existing overlay/legacy-animation rule. A clip load failure or a not-yet-warm runtime falls through to procedural without visible error.
- Verification: each std clip compiles and loads through the std route; a full-state-walk test (idle → working → phone pickup/typing/browse/putdown/merong → knock/annoyed/wakeup → sleepy → dizzy sequence → reaction → swap) asserts the correct sentinel and std ref are selected and swap stays procedural; fallback test when a clip fails to load; yield-precedence test (2433): for each bundled default, a pack with a pose/gesture VRMA animation keeps it (no std clip selected), a pack with no legacy animation selects the std clip, and a pack `clips_v2.sentinels` entry wins over both; Rig Studio sentinel tests updated for the seed map; visual check in the live companion for at least `phone_typing`, `dizzy`, `sleepy`, and `annoyed_tap` side by side against the procedural motion (capture a result image per beat). Update `ai-docs/manuals/companion-pet-rigging.md` with the 15-key sentinel list and the precedence chain (2427).
- Dependency: requires Phase 1 (hooks) and Phase 2 (suppression), so default clips never ship against conflicting procedural overrides.

### Result (67ea37230) - 2026-12-06

All 15 sentinel defaults load, compile and sample nonempty finite poses.
Explicit pack v2 entries precede legacy sentinel clips, then std defaults,
then procedural fallback. Every bundled default yields to pack pose/gesture
VRMA animations. Tests cover each seed, precedence, load failure/cold fallback,
timed beats and the full state walk. The rigging manual documents the registry
and precedence; historical 2D guidance moved intact into linked references.

The browser stall came from overlapping software-rendered VRM sessions.
Closing the first context before starting the reference removes the stall
without weakening readiness: each side still needs rendered-frame progress,
real geometry, the requested sentinel, and the correct clip/ref or procedural
fallback. Two sequential runs passed (55.86s, then 48.40s on `67ea37230`).
All four final comparison pairs were visually inspected; sleepy and
annoyed-tap closely match their procedural poses, dizzy keeps its spiral/star
FX, and phone typing uses the owner-adopted authored phone/hand placement,
which visibly differs from procedural. This is qualitative acceptance, not
pixel or animation equivalence.

The eight original PNGs and compact, hash-linked
[evidence.json](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/evidence.json)
are retained with the ticket. The full raw capture state is at
`/tmp/companion-sentinel-qa/evidence.json`; the summary preserves the sentinel,
ref, active clip, error, geometry, frame and visible-pixel evidence, and image
hashes. The [browser log](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/browser-output.txt)
records the final passing run.

| Beat | Clip V2 std | Procedural reference |
|---|---|---|
| Phone typing | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/phone_typing-std.png) | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/phone_typing-procedural.png) |
| Dizzy | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/dizzy-std.png) | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/dizzy-procedural.png) |
| Sleepy | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/sleepy-std.png) | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/sleepy-procedural.png) |
| Annoyed tap | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/annoyed_tap-std.png) | [Image](../assets/261205-feat-companion-full-body-sentinel-clip-v2-hooks/annoyed_tap-procedural.png) |

Verification on the repaired candidate:

- `npm run verify`: 1,173 passes, two existing skips, zero failures.
- Affected classic clip/phone/prop/Studio/sentinel suites: 112 passes.
- `go test ./internal/wsdashboard -run 'TestCompanion(ClipV2|Sentinel|FormerSentinel|NewSentinels|Studio|AuthoringSchema|RigStudio|ClipPut|ClipImport)' -skip '^TestCompanionSentinelComparisonBrowser$' -count=1`: passed (6.218s). The heavy browser test passed separately with the real VRM and generated bundles.
- `go test ./internal/wsi18n -count=1`: passed.
- `GOOS=windows go vet ./...`: passed.
- LF-only text, every touched authored file below 40,960 bytes, zero added
  Go sleep calls, unchanged `go 1.23.0`, and `git diff --check`: passed.
- Independent `code-review-lite` over exact
  `25bec9327ea333358f767b38d9e2929519fd5698..67ea37230dd4d254eed1bb2bd196408a78ff8253`:
  clean, no remaining findings. Full report read:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/cc8cd5ea-01-findings.md`.

Limits: the prior broad classic sweep recorded six baseline stage/messenger
failures in unchanged tests. An optional timer-ratchet check found three unused
legacy baseline entries in `wsawake` (`backend_darwin_test.go` readWhenWritten/
waitLogged and `core_test.go` settle); this change adds no timer debt.
The requested affected verification is green. No worktree push, merge or release
was performed.



## Resolution (2026-12-06)

Completed all three phases. Fixed forward T0 declaration-aware action preservation and sequential software-WebGL comparison. Full affected frontend/Go/i18n/Windows vet checks and four real-VRM comparison pairs passed; independent exact-base code-review-lite clean (cc8cd5ea-01-findings.md).
