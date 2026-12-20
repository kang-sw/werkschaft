import type { Cue, Effector, Mask, Mode, Reflex, ReflexState, Side } from "./compile.ts";
import type { LegacySample } from "./legacy-sample.ts";
import { add, clamp, IDENTITY, lerp, mirrorRotation, mixVec, multiply, scale, slerp, toVrm0, ZERO } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import type { FrameSource } from "./playback.ts";
import { planRuntimeStages, anchorOwner, stageAnchors, handoffKind } from "./stage-plan.ts";
import type { StageNode } from "./stage-plan.ts";
import { samplePreviousProp, sampleTrack } from "./track.ts";
import type { CaptureInputs, Channel, EyeTarget, IKTarget, PropTarget, TrackSample, Transform } from "./track.ts";
import { anchorName } from "./value.ts";
import type { AnchorFrame, ValueInputs } from "./value.ts";

export interface BasePose {
  bones: ReadonlyMap<string, Quat>;
  hips?: Vec3;
  hipsHeightRatio?: number;
}

export interface MixedPose {
  bones: ReadonlyMap<string, Quat>;
  touched: ReadonlySet<string>;
  full: boolean;
  hips?: Vec3;
}

export interface LegacyLayer {
  bones?: ReadonlyMap<string, Quat>;
  expression?: ReadonlyMap<string, number>;
  look?: EyeTarget;
}

export interface MixerHost extends ValueInputs, CaptureInputs {
  vrm0?: boolean;
  base(): BasePose;
  legacy?(sample: LegacySample, weight: number, mode: Mode, base: BasePose): LegacyLayer | undefined;
  pose(pose: MixedPose): void;
  propAnchor?(name: string, anchor: string, transform: Transform): AnchorFrame | undefined;
  arm?(target: IKTarget, weight: number): void;
  head?(target: IKTarget, weight: number): void;
  releaseProp?(name: string): void;
  prop?(target: PropTarget, weight: number, owners: number): void;
  expressions?(amounts: ReadonlyMap<string, number>, reflexes: ReadonlyMap<Reflex, ReflexState>): void;
  spring?(step: { dt: number; reset: boolean; settleTicks: number; state: ReflexState }): void;
  eyes?(look: EyeTarget | undefined, weight: number, saccade: ReflexState): void;
  convergence?(): void;
  eyeSmile?(): void;
}

interface Planned {
  source: FrameSource;
  track: TrackSample;
  name: string;
  cue: Cue;
  previous?: Cue;
  mirrorIK: boolean;
  omitPalm?: boolean;
  fraction: number;
}

const rank: Record<ReflexState, number> = { auto: 0, on: 1, off: 2 };
const handBone = /(?:Hand|Thumb|Index|Middle|Ring|Little)/;
const armBone = /(?:Shoulder|UpperArm|LowerArm|Hand)/;
const headBone = /^(?:neck|head|jaw|leftEye|rightEye)$/;
const lowerBody = /(?:UpperLeg|LowerLeg|Foot|Toes)$/;

function sideName(name: string): Side | undefined {
  if (name.startsWith("left") || name === "hand_l") return "left";
  if (name.startsWith("right") || name === "hand_r") return "right";
  return undefined;
}

function mirrorName(name: string): string {
  if (name === "hand_l") return "hand_r";
  if (name === "hand_r") return "hand_l";
  const side = sideName(name);
  return side ? (side === "left" ? "right" : "left") + name.slice(side.length) : name;
}

function inMask(cue: Cue, mask: Mask): boolean {
  if (mask === "touched" || mask === "full") return true;
  if (Array.isArray(mask)) {
    const key = cue.kind === "bone" ? cue.name : cue.kind === "ik_off" ? "ik" : cue.kind;
    return mask.includes(key) || mask.some(name => maskGroup(cue, name));
  }
  return maskGroup(cue, mask);
}

function maskGroup(cue: Cue, mask: string): boolean {
  if (mask === "face") return cue.kind === "expr" || cue.kind === "look" || cue.kind === "reflex";
  if (cue.kind === "ik" || cue.kind === "ik_off") {
    if (mask === "upper") return true;
    return cue.effector === "head" ? mask === "head" : mask === "arms" || mask === "hands";
  }
  if (cue.kind !== "bone") return mask === "head" && cue.kind === "look";
  if (mask === "head") return headBone.test(cue.name);
  if (mask === "hands") return handBone.test(cue.name);
  if (mask === "arms") return armBone.test(cue.name) || handBone.test(cue.name);
  return mask === "upper" && cue.name !== "hips" && !lowerBody.test(cue.name);
}

function createPlan(sources: readonly FrameSource[]): Planned[] {
  const plan: Planned[] = [];
  for (const source of sources) {
    for (const track of source.tracks) {
      const cue = track.cue;
      if (!inMask(cue, source.mask)) continue;
      const named = cue.kind === "bone" || cue.kind === "prop" ? cue.name
        : cue.kind === "ik" || cue.kind === "ik_off" ? cue.effector : "";
      const filterable = cue.kind === "bone" || cue.kind === "ik" || cue.kind === "ik_off";
      const name = source.mirror && filterable ? mirrorName(named) : named;
      const side = filterable && sideName(name);
      if (source.side && side && source.side !== side) continue;
      if (source.mode === "add" && cue.kind !== "bone" && cue.kind !== "hips" && cue.kind !== "expr" && cue.kind !== "reflex") continue;
      if (track.blendWeight <= 0 || cue.kind === "ik_off" && track.fraction >= 1) continue;
      const mirrorIK = source.mirror && (cue.kind === "ik" || cue.kind === "ik_off");
      plan.push({ source, track, name, cue, previous: track.previous, mirrorIK, fraction: track.fraction });
    }
  }
  return plan;
}

function withAnchors(item: Planned, lookup: undefined | ((name: string) => AnchorFrame | undefined)): TrackSample {
  const track = item.track;
  if (!lookup) return track;
  const inputs = { ...track.frame.inputs, anchor: lookup };
  return { ...track, frame: { ...track.frame, inputs } };
}

function stageChannel(
  node: StageNode<Planned>,
  host: MixerHost,
  lookup: undefined | ((name: string) => AnchorFrame | undefined),
  touched: Set<string>,
): void {
  if (node.key.startsWith("prop:")) {
    let target: PropTarget | undefined;
    let weight = 0;
    let owners = 0;
    let gazeWeight = 0;
    for (const item of node.items) {
      const sample = sampleTrack(withAnchors(item, lookup), host);
      if (sample?.kind !== "prop" || sample.weight <= 0) continue;
      if (!target || sample.visible && !owners) target = sample;
      else if (sample.visible) {
        const u = sample.weight / (weight + sample.weight);
        target = { ...sample, authoredTransform: !!(target.authoredTransform || sample.authoredTransform), transform: {
          position: mixVec(target.transform.position, sample.transform.position, u),
          rotation: slerp(target.transform.rotation, sample.transform.rotation, u),
        } };
      }
      if (sample.visible) {
        ++owners;
        weight += sample.weight;
        gazeWeight += sample.weight * sample.phoneGazeWeight;
      }
    }
    if (target) host.prop?.({ ...target, visible: owners > 0, phoneGazeWeight: clamp(gazeWeight) }, clamp(weight), owners);
    return;
  }
  for (const item of node.items) {
    const sample = sampleTrack(withAnchors(item, lookup), host, item.name as Effector, item.mirrorIK, item.omitPalm);
    if (sample?.kind !== "ik" || sample.weight <= 0) continue;
    if (node.stage === 1) host.head?.(sample, sample.weight);
    else {
      armTouched(item.name, touched);
      host.arm?.(sample, sample.weight);
    }
  }
}

// The cache is keyed by the arm track memory but must also validate the
// exact arm and prop cue objects: a new prop transition under the same arm
// cue must never reuse a pin captured for an earlier prop cue. The same
// cue pair can also re-enter on a later loop cycle, so validity further
// requires the numeric entry times captured at build time (timeline-
// converted cue times, snapshotted as numbers -- pooled track/frame
// objects mutate every frame) and the host capture revision. Entry
// times stay constant across held frames of one entry, so a held
// transition keeps its pin without recapturing.
type HandoffCapture = { cues: readonly Cue[]; entries: readonly number[]; revision: number | undefined; anchors: Map<string, AnchorFrame> };

// Boundary anchor for an outgoing handoff: the arm reads its prop where it
// held it at the transition boundary. Sampling the previous attachment here
// would read the arm before IK, so hosts that can replay the boundary
// (clip-rig capturePin solves the outgoing IK there) supply the anchor
// directly, with the same timeline conversion pinPoint uses. Generic hosts
// without a replay fall back to the sampled previous attachment, bound
// through propAnchor like an incoming handoff.
function outgoingPin(
  arm: Planned,
  prop: Planned,
  name: string,
  host: MixerHost,
  previousProp: () => PropTarget | undefined,
): AnchorFrame | undefined {
  const frame = arm.mirrorIK ? { ...prop.track.frame, mirrorIK: true } : prop.track.frame;
  let tipCue: Cue | undefined = arm.previous;
  while (tipCue && tipCue.kind !== "ik") tipCue = tipCue.prior;
  if (!tipCue && arm.cue.kind === "ik") tipCue = arm.cue;
  const cueTime = (frame.timelineOffset ?? 0) + prop.track.totalAtCue / (frame.timelineRate ?? 1);
  const entry = host.capturePin?.(arm.name as Effector, cueTime, name, tipCue?.kind === "ik" ? tipCue.tip : "wrist", frame);
  if (entry?.anchor) return entry.anchor;
  const previous = previousProp();
  return previous ? host.propAnchor?.(previous.name, name, previous.transform) ?? previous.transform : undefined;
}

function handoffLookup(
  node: StageNode<Planned>,
  handoffs: readonly StageNode<Planned>[],
  host: MixerHost,
  captures: WeakMap<TrackSample["memory"], HandoffCapture>,
): ((name: string) => AnchorFrame | undefined) | undefined {
  if (!handoffs.length) return undefined;
  const track = node.items[0]!.track;
  const items = [...node.items, ...handoffs.flatMap(prop => prop.items)];
  const cues = items.map(item => item.cue);
  const entries = items.map(item => {
    const frame = item.track.frame;
    return (frame.timelineOffset ?? 0) + item.track.totalAtCue / (frame.timelineRate ?? 1);
  });
  const revision = host.captureRevision?.();
  let pin = captures.get(track.memory);
  if (!pin || pin.cues.length !== cues.length || pin.cues.some((cue, index) => cue !== cues[index])
    || pin.entries.length !== entries.length || pin.entries.some((entry, index) => entry !== entries[index])
    || pin.revision !== revision) {
    const anchors = new Map<string, AnchorFrame>();
    const allIkOff = node.items.every(item => item.cue.kind === "ik_off");
    for (const prop of handoffs) {
      for (const item of prop.items) {
        const kind = handoffKind(item, node.key, allIkOff, node.items);
        // Ineligible blended siblings pin nothing: falling back to the
        // previous placement would invent a handoff the plan rejected.
        if (!kind) continue;
        let tried = false;
        let previous: PropTarget | undefined;
        const previousProp = () => {
          if (!tried) { tried = true; previous = samplePreviousProp(item.track, host); }
          return previous;
        };
        // Eligibility (stage dependencies) and the anchors actually pinned
        // are separate: only references owned by an eligible blocked prop are
        // pinned, honoring each arm item's mirroring and palm omission.
        for (const arm of node.items) {
          for (const reference of stageAnchors(arm)) {
            const name = anchorName(reference, arm.mirrorIK);
            if (anchorOwner(name) !== prop.key || anchors.has(name)) continue;
            if (kind === "outgoing") {
              const anchor = outgoingPin(arm, item, name, host, previousProp);
              if (anchor) anchors.set(name, anchor);
            } else {
              const prior = previousProp();
              if (!prior) continue;
              anchors.set(name, host.propAnchor?.(prior.name, name, prior.transform) ?? prior.transform);
            }
          }
        }
      }
    }
    pin = { cues, entries, revision, anchors };
    captures.set(track.memory, pin);
  }
  return name => pin!.anchors.get(name) ?? (
    handoffs.some(prop => prop.key === anchorOwner(name)) ? undefined : host.anchor(name)
  );
}

interface Contribution<T> {
  value: T;
  weight: number;
  group?: object;
}

function combine<T>(
  items: readonly Contribution<T>[],
  interpolate: (a: T, b: T, weight: number) => T,
): Contribution<T>[] {
  const groups = new Map<object, Contribution<T>>();
  const ordered: Contribution<T>[] = [];
  for (const item of items) {
    const prior = item.group && groups.get(item.group);
    if (!prior) {
      const first = { ...item };
      ordered.push(first);
      if (item.group) groups.set(item.group, first);
    } else {
      const total = prior.weight + item.weight;
      prior.value = interpolate(prior.value, item.value, item.weight / total);
      prior.weight = total;
    }
  }
  return ordered;
}

function mixChannels<T>(
  base: T,
  items: readonly Contribution<T>[],
  interpolate: (a: T, b: T, weight: number) => T,
): T {
  for (const item of combine(items, interpolate)) base = interpolate(base, item.value, clamp(item.weight));
  return base;
}

function addContribution<T>(channels: Map<string, Contribution<T>[]>, key: string, item: Contribution<T>): void {
  let items = channels.get(key);
  if (!items) channels.set(key, items = []);
  items.push(item);
}

function armTouched(name: string, touched: Set<string>): void {
  const side = sideName(name);
  if (!side) return;
  for (const bone of ["Shoulder", "UpperArm", "LowerArm", "Hand"]) touched.add(side + bone);
}

export function createMixer(host: MixerHost) {
  const captures = new WeakMap<TrackSample["memory"], HandoffCapture>();
  const activeProps = new Map<string, PropTarget>();
  let priorScrub: number | undefined;

  return {
    frame(sources: readonly FrameSource[], time: { total: number; dt: number; scrub?: boolean }): MixedPose {
      const base = host.base();
      const bones = new Map(base.bones);
      const touched = new Set<string>();
      let hips = base.hips;
      const plan = createPlan(sources);
      const stages = planRuntimeStages(plan);
      const legacyExpressions = new Map<string, number>();
      let look: EyeTarget | undefined;
      let lookWeight = 0;

      for (const source of sources) {
        if (!source.legacy || source.weight <= 0) continue;
        const mixed = host.legacy?.(source.legacy, source.weight, source.mode, { ...base, bones });
        for (const [name, rotation] of mixed?.bones ?? []) {
          bones.set(name, rotation);
          if (source.mode !== "add") touched.add(name);
        }
        for (const [id, weight] of mixed?.expression ?? []) legacyExpressions.set(id, weight);
        if (mixed?.look) {
          look = mixed.look;
          lookWeight = source.weight;
        }
      }

      const overrides = new Map<string, Contribution<Quat>[]>();
      const additives = new Map<string, Contribution<Quat>[]>();
      const hipOverrides: Contribution<Vec3>[] = [];
      const hipAdditives: Contribution<Vec3>[] = [];
      for (const { track, name, source } of plan) {
        if (track.cue.kind !== "bone" && track.cue.kind !== "hips") continue;
        const sample = sampleTrack(track, host);
        if (!sample || sample.weight <= 0) continue;
        const additive = source.mode === "add";
        const rotations = additive ? additives : overrides;
        const group = source.overrideGroup;
        const weight = sample.weight;
        if (sample.kind === "bone") {
          const value = source.mirror ? mirrorRotation(sample.rotation) : sample.rotation;
          addContribution(rotations, name, { value, weight, group });
          if (!additive) touched.add(name);
        } else if (sample.kind === "hips") {
          const offset = sample.relative ? scale(sample.position, base.hipsHeightRatio ?? 1) : sample.position;
          const value = sample.relative && !additive ? add(base.hips ?? ZERO, offset) : offset;
          (additive ? hipAdditives : hipOverrides).push({ value, weight, group });
          if (sample.rotation) {
            const value = source.mirror ? mirrorRotation(sample.rotation) : sample.rotation;
            addContribution(rotations, "hips", { value, weight, group });
          }
          if (!additive) touched.add("hips");
        }
      }
      for (const [name, items] of overrides) bones.set(name, mixChannels(bones.get(name) ?? IDENTITY, items, slerp));
      for (const [name, items] of additives) {
        let rotation = bones.get(name) ?? IDENTITY;
        for (const item of items) rotation = multiply(rotation, slerp(IDENTITY, item.value, item.weight));
        bones.set(name, rotation);
      }
      if (hipOverrides.length) hips = mixChannels(hips ?? ZERO, hipOverrides, mixVec);
      for (const item of hipAdditives) hips = add(hips ?? ZERO, scale(item.value, item.weight));
      if (host.vrm0) {
        for (const [bone, rotation] of bones) bones.set(bone, toVrm0(rotation));
      }
      const full = sources.some(source => source.mode === "override" && source.mask === "full" && source.weight > 0);
      const pose = { bones, hips, touched, full };
      host.pose(pose);
      const props = new Set<string>();
      const stageHost: MixerHost = {
        ...host,
        prop(target, weight, owners) {
          activeProps.set(target.name, target);
          props.add(target.name);
          host.prop?.(target, weight, owners);
        },
      };
      for (const { node, handoffs } of stages) {
        stageChannel(node, stageHost, handoffLookup(node, handoffs, stageHost, captures), touched);
      }
      for (const [name, target] of activeProps) {
        if (props.has(name)) continue;
        if (host.releaseProp) host.releaseProp(name);
        else host.prop?.({ ...target, authoredTransform: false, visible: false, phoneGazeWeight: 0 }, 0, 0);
        activeProps.delete(name);
      }
      const amounts = legacyExpressions;
      const expressionOverrides = new Map<string, Contribution<number>[]>();
      const expressionAdditives = new Map<string, Contribution<number>[]>();
      const reflexes = new Map<Reflex, ReflexState>();
      const reflexWeights = new Map<Reflex, number>();
      for (const item of plan) {
        const kind = item.track.cue.kind;
        if (kind !== "expr" && kind !== "look" && kind !== "reflex") continue;
        const sample = sampleTrack(item.track, host);
        if (!sample || sample.weight <= 0) continue;
        if (sample.kind === "expr") {
          const channels = item.source.mode === "add" ? expressionAdditives : expressionOverrides;
          addContribution(channels, sample.name, { value: sample.amount, weight: sample.weight, group: item.source.overrideGroup });
        } else if (sample.kind === "reflex" && sample.weight > 0.5) {
          const current = reflexes.get(sample.channel) ?? "auto";
          const weight = reflexWeights.get(sample.channel) ?? 0;
          if (sample.weight > weight || sample.weight === weight && rank[sample.state] > rank[current]) {
            reflexes.set(sample.channel, sample.state);
            reflexWeights.set(sample.channel, sample.weight);
          }
        } else if (sample.kind === "look") {
          look = sample;
          lookWeight = sample.weight;
        }
      }
      for (const [name, items] of expressionOverrides) amounts.set(name, mixChannels(amounts.get(name) ?? 0, items, lerp));
      for (const [name, items] of expressionAdditives) {
        let amount = amounts.get(name) ?? 0;
        for (const item of items) amount = clamp(amount + item.value * item.weight);
        amounts.set(name, amount);
      }
      host.expressions?.(amounts, reflexes);
      // Static scrub and inspector evaluations (dt 0) always rebuild spring state from rest so direction and step size never matter.
      const reset = time.scrub === true && (time.dt === 0 || priorScrub === undefined || time.total < priorScrub || time.total - priorScrub > 0.1);
      priorScrub = time.scrub ? time.total : undefined;
      host.spring?.({ dt: time.dt, reset, settleTicks: reset ? 10 : 0, state: reflexes.get("spring") ?? "auto" });
      host.eyes?.(look, lookWeight, reflexes.get("saccade") ?? "auto");
      host.convergence?.();
      host.eyeSmile?.();
      return pose;
    },
  };
}
