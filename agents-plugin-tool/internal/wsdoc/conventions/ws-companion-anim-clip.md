# Companion instruction clip authoring

Author portable VRM animation as UTF-8 JSON in `clips-v2/<key>.clip2.json`
inside the active local companion pack. This guide describes
`ws-companion-clip/v2` (v2.1 grammar). Keep numeric edits inside the existing
instruction AST so live anchors continue retargeting across avatars.

## Sparse inheritance and Studio workflow

VRM packs (`ws-companion-vrm/v1`) inherit base `clips-v2` animations and the
base state machine without storing local copies on disk. Inherited assets play,
preview via `studio.preview`, and resolve as `blend` dependencies without
local files.

1. **Inspect:** call `studio.inspect` for `local_clips_v2`,
   `inherited_clips_v2`, and `state_machine_source` (`local`, `inherited`, or
   `none`).
2. **Materialize only what you edit:** call `studio.materialize` (`clip_key` for
   an inherited clip, or `state_machine: true` for the inherited
   `state-machine.js`) before reading or editing its local file. Use
   `studio.unpack` only to seed new or custom clips from `std:` templates, and
   `reference.js` only when no effective state-machine script exists
   (`state_machine_source: "none"`).
3. **Edit locally:** read with `fs.read` and update `clips-v2/<key>.clip2.json`
   or `state-machine.js` with `fs.edit` / `fs.write`.
4. **Preview and verify:** drive playback with `studio.preview` and capture
   frames with `studio.capture`.

## Envelope and timing

Required fields: `schema: "ws-companion-clip/v2"`, `key`, `steps`.
The key matches the filename stem and `^[a-z][a-z0-9_]{0,31}$`;
Windows device names `con prn aux nul com1..com9 lpt1..lpt9` are reserved.
The only optional header fields are:

| Field | Meaning and default |
|---|---|
| `mask` | Default `"touched"`; also `"full"`, `"upper"`, `"arms"`, `"head"`, `"hands"`, `"face"`, or an array of humanoid bone names and channel/group names `hips ik prop look expr reflex face upper arms hands`. |
| `blend` | `"override"` (default) or `"add"`. Additive clips forbid `ik`, `prop`, `look`, `reflex` cues. |
| `dur` | Positive literal seconds, at most 600. Otherwise duration is the maximum cue time plus its transition duration, or loop end. |
| `fade` | `[inSeconds,outSeconds]` or `[inSeconds,"hold"]`; default `[0.22,0.22]`. |
| `loop` | Default false; true requires positive explicit `dur` and loops `[0,dur)`. A pair `[start,end]` requires start < end. |

`steps` is an array of cue arrays; it may be empty. Time starts at zero.
`at` sets absolute seconds and must be non-decreasing. Other cues do not
advance time. A cue's `dur` is its incoming transition length, default zero.
A non-looping clip with waveforms, clocks, or blends and no positive timed
cue needs explicit `dur`. A loop body is half-open `[start,end)`; intro
plays once and release jumps to the outro at end. Cues inside the loop
cannot transition across its end. Waveforms use elapsed total time across
wraps; cue scheduling uses wrapped time. Marks notify during playback,
with a shared budget of 256 callbacks per evaluation; scrubbing emits none.

## Cue operators (13)

Notation: S = Scalar, V = Vec3, P = Point; quoted names are literal strings.
Each row gives operands after the opcode. An optional trailing options
object is accepted only with the exact keys in that row.

| Opcode | Operands | Options |
|---|---|---|
| `at` | seconds | — |
| `mark` | name | — |
| `bone` | boneName, x:S, y:S, z:S | `dur ease` |
| `pose` | {boneName:[x:S,y:S,z:S], ...} | `dur ease` |
| `hips` | position:P or V, optional rotation:V | `dur ease arc via offset` |
| `ik` | effector, target:P, ["pin"], or ["pin",anchorName] | `dur ease w rot rot_of aim pole twist_ref palm_index palm_little split tip solver avoid arc via offset` |
| `ik_off` | effector | `dur ease` |
| `prop` | propId, placement | `show dur ease pos rot rot_of aim offset w arc via` |
| `look` | "camera", P, or ["dir",yaw:S,pitch:S] | `dur ease w` |
| `expr` | expressionName, amount:S | `dur ease` |
| `reflex` | channel, state | `w` |
| `blend` | reference | `id mode side mirror w speed dur ease loop` |
| `blend_off` | handleOrReference | `id side dur ease` |

Bone and pose rotations are Euler XYZ degrees, in normalized VRM 1.0 space.
Writing the same bone twice at the same timestamp, including via `pose`,
is invalid. A later cue on the same track replaces the earlier target.
`hips` V is a rest-relative displacement scaled by hips rest height;
P is an absolute world position. Its optional second operand is rotation.

`palm_index` and `palm_little` are paired Point targets for the index and
little finger proximal joints, defining the palm frame with the wrist target.
They require a hand effector, `tip:"wrist"` and `solver:"two_bone"` (both
are defaults), and cannot accompany a pin target. Neither Point may reference
an anchor owned by the same IK effector.

Effectors are `hand_l`, `hand_r`, `head`; `foot_l` and `foot_r` are reserved.
`["pin"]` captures the effector relative to hips at cue entry; `["pin",anchorName]`
captures the solved effector's position and rotation in `anchorName`'s local
frame at cue entry, accounting for that anchor's uniform scale, and follows
that anchor. Hand captures use `tip`: `wrist` by default, or `index`.
Changing `solver` or `tip` on an active arm crossfades the solved bone rotations
over `dur` with `ease`. A zero duration switches immediately; the same solver
and tip retain numeric target interpolation.
Placement is `["attach",socket]`, `["world",P]`, or `["detach"]`.
Attach tracks the socket, world uses a world target, and detach retains
the previous/captured transform. `show` is an authored visibility state
carried forward (initially false). Expression names depend on the avatar.
Reflex channels are `blink saccade lipsync spring`; states are `auto on off`.

### Options and blends

| Option | Type / allowed values |
|---|---|
| `dur` | Literal seconds on the millisecond grid. |
| `ease` | `linear ease_in ease_out ease_in_out ease_out_back spring step`. |
| `w split` | S; runtime clamps to 0..1. Default weight 1, split 0.5. |
| `rot arc offset pos` | V. Rot is Euler XYZ degrees; arc is a world displacement added as 4u(1-u) times arc. |
| `twist_ref` | V. Absolute cue-world Euler XYZ degrees used as the reference for conditioned forearm twist allocation. |
| `aim pole via` | P. Via is a quadratic control point; pole is an elbow world point. |
| `rot_of id` | Non-empty literal string (anchor or blend handle). |
| `tip` | `wrist index` (default wrist). |
| `solver` | `two_bone phone_tap desk_reach desk_lock` (default two_bone). |
| `mode` | `override add` (default override). |
| `side` | `left right`. |
| `show avoid mirror` | Literal boolean. |
| `speed` | Positive finite literal number (default 1). |
| `loop` | Boolean or [start,end] literal seconds; overrides child loop. |

`arc` and `via` are mutually exclusive, as are `rot_of` and `aim`.
`side` cannot accompany `mirror: true`. Rotation composes onto the
anchor/aim basis. `pos` offsets an attached prop in socket space.
`offset` is separate from the target expression: IK uses the first target
anchor's rotation (or pin basis; for `["pin",anchorName]`, `offset` and `rot`
nudge in the captured grip basis), props use placement rotation, hips use hips
anchor rotation. Without a basis IK uses world axes. Preserve those
expressions when changing an offset. `look` has no offset option, and
`pole` is a Point value with no dedicated offset option.
`twist_ref` is coupled to `rot`: first-touch wrist/palm authoring writes the
absolute cue-world reference alongside the full-precision `rot`, so update or
drop both when editing or removing that rotation. During solving, the
reference's conditioned twist allocation is subtracted from forearm twist;
omitting `twist_ref` retains absolute sharing. It is independent of `rot_of`
and `aim`.

Blend references are local clip keys or
`std:<group>/<name>` (each segment matches `[a-z][a-z0-9_-]*`).
Bundled groups include `motion`, `pose`, `hand`, `fx`.
A local dependency resolves to v2 first, falling back to v1 only when absent.
All dependencies preload; cycles, missing assets, more than four dependency
edges, or more than 32 expanded child instances fail the closure.
Repeated references count repeatedly. Explicit `id` selects a replacement
slot; otherwise override blends replace by mask plus side. Additive blends
without an ID coexist. `blend_off` first resolves an explicit handle,
otherwise matching reference and side, with optional exit transition.
Mirror swaps bone/IK sides and reflects rotations; IK bone/hand/palm/shoulder
anchors follow the effective side. Prop, surface, and world anchors retain
their authored names.

## Value operators (22) and static types (3)

A number is Scalar. `[S,S,S]` is Vec3; `["vec",S,S,S]` is equivalent.
Point denotes a world position and must come from a point-producing
expression. A bare numeric triple is never a Point.

| Opcode | Operands → result |
|---|---|
| `vec` | S,S,S → Vec3 |
| `pos_of` | anchorName → Point (anchor origin) |
| `uv_of` | surfaceName,u:S,v:S,optional depth:S → Point |
| `rel` | anchorName,x:S,y:S,z:S → Point |
| `local` | anchorName,x:S,y:S,z:S → Vec3 |
| `x` | V or P → Scalar |
| `y` | V or P → Scalar |
| `z` | V or P → Scalar |
| `add` | S+S→S; V+V→V; P+V or V+P→P |
| `sub` | S−S→S; V−V→V; P−P→V; P−V→P |
| `mul` | S×S→S; S×V or V×S→V |
| `lerp` | same-type a,b, S fraction → same type (fraction is not clamped) |
| `clamp` | S value, S min, S max → Scalar |
| `abs` | S → Scalar |
| `min` | S,S → Scalar |
| `max` | S,S → Scalar |
| `remap` | S value,inMin,inMax,outMin,outMax → Scalar; input fraction clamped to 0..1 |
| `osc` | S amplitude,hz,optional phaseCycles → Scalar; sine |
| `pulse` | S amplitude,hz,optional duty,optional phaseCycles → Scalar; amplitude or zero |
| `noise` | S amplitude,hz,optional seed → Scalar; deterministic stepped noise |
| `clock` | clockName,optional speed:S,optional phase:S → Scalar |
| `sig` | signalName → Scalar |

All unannotated numeric operands above are Scalar expressions. Named
operands are non-empty literal strings. Clock names: `typing breath idle`;
clock result is host clock × speed (default 1) + phase (default 0).
Signals: `mood.energy speech.amp speech.env rail.vel rail.vel.smooth working.weight`;
unavailable signals evaluate to zero. Oscillator phase is in cycles, 0..1.
Pulse duty is strictly between 0 and 1 (default 0.5), phase 0..1 (default 0).
Noise defaults seed to zero. Waveform frequency may itself be dynamic.
Oscillators integrate live frequency; deterministic scrubbing evaluates
elapsed time × current frequency.

`rel` adds a rotated local offset to the anchor origin, using its relative
scale/basis when provided. `local` rotates a vector only, with no origin or
relative scale. UV coordinates are centered at (0.5,0.5), increasing toward
local +X/+Y; depth is local +Z in world units (default zero). UV requires a
surface with dimensions. Arithmetic is typed: Point+Point, Point scaling,
Vec3×Vec3, and Scalar/Vec3 mixing in lerp are invalid.

## Hard limits and validation pitfalls

- File: at most 256 KiB (262144 bytes) UTF-8 JSON, finite numbers only.
  Duplicate object keys and unknown header/option keys fail validation.
- Time literals: 0..600 seconds on the integer-millisecond grid; cue end
  must also be at most 600 seconds. Header duration must be positive.
- Each ValueExpr allows at most 64 nodes, counting operators and numeric
  leaves; literal names are not expression children. JSON nesting is capped
  at depth 72 (root depth zero) by the reader's depth check.
- A compiled frame allows at most 8 active IK/prop dependency nodes.
  Cyclic dependencies fail; a timed prop-to-hand handoff can capture its old
  placement to break the supported mutual dependency.
- Constant-folded non-finite arithmetic fails validation (including remap
  of an input equal to both input endpoints). Missing anchors or non-finite live results
  retain the last finite channel sample; a fresh scrub has no prior sample.
- Weight, expression amount, and split clamp at runtime; coordinates and
  rotations are not limited by the schema. Validate and preview reachability.
- Use `hand_r`, not `r_hand`. Use a Point-producing expression for IK,
  look, pole, aim, via, or world placement. Preserve marks and loop ranges
  while editing numeric literals.

## Humanoid bones (55)

These are normalized humanoid names; optional bones can be absent on an avatar.

```text
hips spine chest upperChest neck head leftEye rightEye jaw
leftUpperLeg leftLowerLeg leftFoot leftToes
rightUpperLeg rightLowerLeg rightFoot rightToes
leftShoulder leftUpperArm leftLowerArm leftHand
rightShoulder rightUpperArm rightLowerArm rightHand
leftThumbMetacarpal leftThumbProximal leftThumbDistal
leftIndexProximal leftIndexIntermediate leftIndexDistal
leftMiddleProximal leftMiddleIntermediate leftMiddleDistal
leftRingProximal leftRingIntermediate leftRingDistal
leftLittleProximal leftLittleIntermediate leftLittleDistal
rightThumbMetacarpal rightThumbProximal rightThumbDistal
rightIndexProximal rightIndexIntermediate rightIndexDistal
rightMiddleProximal rightMiddleIntermediate rightMiddleDistal
rightRingProximal rightRingIntermediate rightRingDistal
rightLittleProximal rightLittleIntermediate rightLittleDistal
```

## Anchors, sockets, and VRM coordinates

Anchor names resolve at playback, not during grammar validation. Use a
normalized bone name directly, without a `bone:` prefix. Runtime aliases:
`hand_l hand_r palm_l palm_r shoulder_l shoulder_r`; hand means wrist,
palm uses finger geometry when available, and shoulder originates at upper
arm. Shoulder `rel` uses chest orientation and arm-chain length to retarget
normalized offsets across proportions.

Additional anchors: `camera`, `head#chin`, `head#cheek`, `desk#spot`, `desk#surface`, `desk#laptop`,
`phone` / `smartphone`, `phone#screen` / `smartphone#screen`,
`coffee`, `coffee#grip`, `laptop`, `laptop#keyboard`.
The phone screen supplies UV dimensions. `desk#laptop` is the canonical laptop rest
position and rotation, independent of clip placement; use it with `attach` or
`pos_of` without a prop cycle. `desk#surface` shares `desk#spot`'s
position with a canonical horizontal identity rotation. Coffee grip is offset
from the cup origin; laptop keyboard uses the host's contact point.
Prop/socket availability depends on the loaded stage and avatar.
An attach socket is an anchor string such as `palm_l`; arbitrary non-empty
strings pass the grammar but may fail to resolve. The host does not require
a `prop:` prefix.

World points and anchor frames are Three.js world coordinates, in model
world units. Local rotation values are Euler XYZ degrees authored in
normalized VRM 1.0 coordinates (+Y up, +Z forward). The host rotates VRM 0.x models by pi and
corrects bone anchor bases; final VRM 0.x quaternion conversion negates X
and Z while preserving Y and W. VRM 1.0 uses the authored quaternion.
Author one clip for both versions; avoid manually flipping VRM 0.x targets.
Palm geometry and physical prop frames remain host-resolved.

## Concise authoring recipes

This complete clip combines a reusable hand pose, a retargeted reach,
an animated look direction, a marker, and a release outro:

```json
{
  "schema": "ws-companion-clip/v2",
  "key": "reach_demo",
  "dur": 2,
  "loop": [0.4, 1.4],
  "steps": [
    ["blend", "std:hand/open", {"id":"hand_pose","side":"right"}],
    ["ik", "hand_r", ["rel","shoulder_r",-0.3,-0.5,0.4], {"dur":0.4}],
    ["at",0.4],
    ["mark","ready"],
    ["look",["dir",["osc",4,0.5],0]],
    ["at",1.4],
    ["ik_off","hand_r",{"dur":0.3}],
    ["blend_off","hand_pose",{"dur":0.3}]
  ]
}
```

For a prop contact, use `["prop","phone",["attach","palm_l"],{"show":true}]`
then reach with
`["ik","hand_r",["uv_of","phone#screen",0.5,0.6,0.01],{"tip":"index","solver":"phone_tap"}]`.
For a small additive nod, select header `blend:"add"`, `mask:"head"`,
`dur:1`, and a `bone` head cue whose X angle is `["osc",3,1]`.
For a local adjustment to an anchor target, patch its existing `offset`
Vec3 on `ik`, `prop`, or `hips`; keep `pos_of` and `uv_of` intact.
