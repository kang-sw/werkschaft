import type { Cue, Effector, Mask, Mode, Reflex, ReflexState, Side } from "./compile.ts";
import type { LegacySample } from "./legacy-sample.ts";
import { add, clamp, IDENTITY, lerp, mirrorRotation, mixVec, multiply, scale, slerp, toVrm0, ZERO } from "./math.ts";
import type { Quat, Vec3 } from "./math.ts";
import type { FrameSource } from "./playback.ts";
import { sampleTrack } from "./track.ts";
import type { CaptureInputs, Channel, EyeTarget, IKTarget, PropTarget, TrackSample } from "./track.ts";
import type { AnchorFrame, ValueInputs } from "./value.ts";

export interface BasePose {
  bones: ReadonlyMap<string, Quat>;
  hips?: Vec3;
  hipsHeightRatio?: number;
}

export interface MixedPose {
  bones: ReadonlyMap<string, Quat>;
  touched: ReadonlySet<string>;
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
  arm?(target: IKTarget, weight: number): void;
  head?(target: IKTarget, weight: number): void;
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
      if (source.mode === "add" && cue.kind !== "bone" && cue.kind !== "hips" && cue.kind !== "expr") continue;
      plan.push({ source, track, name });
    }
  }
  return plan;
}

function ownerKey(item: Planned): string {
  const cue = item.track.cue;
  if (cue.kind === "ik" || cue.kind === "ik_off") return `ik:${item.name}`;
  return `prop:${item.name}`;
}

function anchorOwner(anchor: string): string {
  if (anchor === "palm_l" || anchor === "hand_l" || anchor === "leftHand") return "ik:hand_l";
  if (anchor === "palm_r" || anchor === "hand_r" || anchor === "rightHand") return "ik:hand_r";
  const id = anchor.split("#", 1)[0];
  return id === "head" || id === "neck" ? "ik:head" : `prop:${id}`;
}

interface StageNode {
  key: string;
  items: Planned[];
  required: Set<string>;
  anchors: Set<string>;
  stage: 0 | 1 | 2;
}

function planStages(items: readonly Planned[]): StageNode[] {
  const nodes = new Map<string, StageNode>();
  for (const item of items) {
    const cue = item.track.cue;
    if (cue.kind !== "ik" && cue.kind !== "ik_off" && cue.kind !== "prop") continue;
    const key = ownerKey(item);
    let node = nodes.get(key);
    if (!node) {
      node = { key, items: [], required: new Set(), anchors: new Set(), stage: key === "ik:head" ? 1 : 0 };
      nodes.set(key, node);
    }
    node.items.push(item);
    for (const anchor of cue.anchors) {
      const owner = anchorOwner(anchor);
      node.anchors.add(anchor);
      if (owner !== key) node.required.add(owner);
      if (owner === "ik:head" && key !== "ik:head") node.stage = 2;
    }
  }
  if (nodes.size > 8) throw new Error("clip frame exceeds 8 active IK/prop nodes");
  for (let pass = 0; pass < nodes.size; ++pass) {
    for (const node of nodes.values()) {
      if (node.stage === 0 && [...node.required].some(key => nodes.get(key)?.stage === 2)) node.stage = 2;
    }
  }
  return [...nodes.values()];
}

function withAnchors(item: Planned, lookup: undefined | ((name: string) => AnchorFrame | undefined)): TrackSample {
  const track = item.track;
  if (!lookup) return track;
  const inputs = { ...track.frame.inputs, anchor: lookup };
  return { ...track, frame: { ...track.frame, inputs } };
}

function stageChannel(
  node: StageNode,
  host: MixerHost,
  lookup: undefined | ((name: string) => AnchorFrame | undefined),
): void {
  if (node.key.startsWith("prop:")) {
    let target: PropTarget | undefined;
    let weight = 0;
    let owners = 0;
    for (const item of node.items) {
      const sample = sampleTrack(withAnchors(item, lookup), host);
      if (sample?.kind !== "prop" || sample.weight <= 0) continue;
      if (!target || sample.visible && !owners) target = sample;
      else if (sample.visible) {
        const u = sample.weight / (weight + sample.weight);
        target = { ...sample, transform: {
          position: mixVec(target.transform.position, sample.transform.position, u),
          rotation: slerp(target.transform.rotation, sample.transform.rotation, u),
        } };
      }
      if (sample.visible) {
        ++owners;
        weight += sample.weight;
      }
    }
    if (target) host.prop?.({ ...target, visible: owners > 0 }, clamp(weight), owners);
    return;
  }
  for (const item of node.items) {
    const sample = sampleTrack(withAnchors(item, lookup), host);
    if (sample?.kind !== "ik" || sample.weight <= 0) continue;
    if (node.stage === 1) host.head?.(sample, sample.weight);
    else host.arm?.({ ...sample, effector: item.name as Effector }, sample.weight);
  }
}

function stageOrder(
  nodes: readonly StageNode[],
  host: MixerHost,
  snapshots: Map<string, AnchorFrame>,
  captured: WeakMap<TrackSample["memory"], { cue: Cue; anchors: Map<string, AnchorFrame> }>,
): void {
  const pending = new Set(nodes.map(node => node.key));
  for (const stage of [0, 1, 2]) {
    const tasks = nodes.filter(node => node.stage === stage);
    while (tasks.length) {
      let index = tasks.findIndex(node => [...node.required].every(key => !pending.has(key)));
      let lookup: undefined | ((name: string) => AnchorFrame | undefined);
      if (index < 0) {
        // Capture the incoming hand's grip target at the handoff boundary.
        // The prop then follows the live socket after that arm is solved.
        index = tasks.findIndex(node => node.key.startsWith("ik:") && [...node.required].some(key =>
          tasks.some(task => task.key === key && task.items.some(({ track }) =>
            track.cue.kind === "prop" && track.cue.placement.kind === "attach" && track.cue.duration > 0
            && track.previous?.kind === "prop"))));
        if (index < 0) throw new Error(`cyclic IK/prop anchors at ${tasks[0]!.key}`);
        const node = tasks[index]!;
        const track = node.items[0]!.track;
        let pin = captured.get(track.memory);
        if (!pin || pin.cue !== track.cue) {
          const anchors = new Map<string, AnchorFrame>();
          for (const anchor of node.anchors) {
            if (!pending.has(anchorOwner(anchor))) continue;
            const frame = snapshots.get(anchor) ?? host.anchor(anchor);
            if (!frame) throw new Error(`missing handoff capture for ${anchor}`);
            anchors.set(anchor, frame);
          }
          pin = { cue: track.cue, anchors };
          captured.set(track.memory, pin);
        }
        const anchors = pin.anchors;
        lookup = name => anchors.get(name) ?? host.anchor(name);
      }
      const [node] = tasks.splice(index, 1);
      stageChannel(node!, host, lookup);
      pending.delete(node!.key);
    }
  }
}

function armTouched(name: string, touched: Set<string>): void {
  const side = sideName(name);
  if (!side) return;
  for (const bone of ["Shoulder", "UpperArm", "LowerArm", "Hand"]) touched.add(side + bone);
}

export function createMixer(host: MixerHost) {
  const snapshots = new Map<string, AnchorFrame>();
  const handoffs = new WeakMap<TrackSample["memory"], { cue: Cue; anchors: Map<string, AnchorFrame> }>();
  const activeProps = new Map<string, PropTarget>();
  let priorScrub: number | undefined;

  return {
    frame(sources: readonly FrameSource[], time: { total: number; dt: number; scrub?: boolean }): void {
      const base = host.base();
      const bones = new Map(base.bones);
      const touched = new Set<string>();
      let hips = base.hips;
      const plan = createPlan(sources);
      const legacyExpressions = new Map<string, number>();
      let look: EyeTarget | undefined;
      let lookWeight = 0;

      for (const source of sources) {
        if (!source.legacy || source.weight <= 0) continue;
        const mixed = host.legacy?.(source.legacy, source.weight, source.mode, { ...base, bones });
        for (const [name, rotation] of mixed?.bones ?? []) {
          bones.set(name, rotation);
          touched.add(name);
        }
        for (const [id, weight] of mixed?.expression ?? []) legacyExpressions.set(id, weight);
        if (mixed?.look) {
          look = mixed.look;
          lookWeight = source.weight;
        }
      }

      for (const mode of ["override", "add"]) {
        for (const item of plan) {
          const { track, name, source } = item;
          if (source.mode !== mode) continue;
          if (track.cue.kind === "ik" || track.cue.kind === "ik_off") {
            if (track.maskWeight > 0 && track.blendWeight > 0) armTouched(name, touched);
            continue;
          }
          if (track.cue.kind !== "bone" && track.cue.kind !== "hips") continue;
          const sample = sampleTrack(track, host);
          if (!sample || sample.weight <= 0) continue;
          if (sample.kind === "bone") {
            const start = bones.get(name) ?? IDENTITY;
            const rotation = source.mirror ? mirrorRotation(sample.rotation) : sample.rotation;
            bones.set(name, mode === "add" ? multiply(start, slerp(IDENTITY, rotation, sample.weight))
              : slerp(start, rotation, sample.weight));
            touched.add(name);
          } else if (sample.kind === "hips") {
            const position = sample.relative ? add(base.hips ?? ZERO, scale(sample.position, base.hipsHeightRatio ?? 1)) : sample.position;
            hips = mode === "add" ? add(hips ?? ZERO, scale(sample.relative ? scale(sample.position, base.hipsHeightRatio ?? 1) : position, sample.weight))
              : mixVec(hips ?? ZERO, position, sample.weight);
            if (sample.rotation) {
              const start = bones.get("hips") ?? IDENTITY;
              bones.set("hips", mode === "add" ? multiply(start, slerp(IDENTITY, sample.rotation, sample.weight))
                : slerp(start, sample.rotation, sample.weight));
            }
            touched.add("hips");
          }
        }
      }
      if (host.vrm0) {
        for (const [bone, rotation] of bones) bones.set(bone, toVrm0(rotation));
      }
      host.pose({ bones, hips, touched });

      const stages = planStages(plan);
      const props = new Set<string>();
      const stageHost: MixerHost = {
        ...host,
        prop(target, weight, owners) {
          activeProps.set(target.name, target);
          props.add(target.name);
          host.prop?.(target, weight, owners);
        },
      };
      stageOrder(stages, stageHost, time.scrub ? new Map() : snapshots, handoffs);
      for (const [name, target] of activeProps) {
        if (props.has(name)) continue;
        host.prop?.({ ...target, visible: false }, 0, 0);
        activeProps.delete(name);
      }
      if (!time.scrub) for (const node of stages) {
        for (const anchor of node.anchors) {
          const current = host.anchor(anchor);
          if (current) snapshots.set(anchor, current);
        }
      }

      const amounts = legacyExpressions;
      const reflexes = new Map<Reflex, ReflexState>();
      const reflexWeights = new Map<Reflex, number>();
      for (const item of plan) {
        const kind = item.track.cue.kind;
        if (kind !== "expr" && kind !== "look" && kind !== "reflex") continue;
        const sample = sampleTrack(item.track, host);
        if (!sample || sample.weight <= 0) continue;
        if (sample.kind === "expr") {
          const prior = amounts.get(sample.name) ?? 0;
          amounts.set(sample.name, item.source.mode === "add" ? clamp(prior + sample.amount * sample.weight)
            : lerp(prior, sample.amount, sample.weight));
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
      host.expressions?.(amounts, reflexes);
      const reset = time.scrub === true && (priorScrub === undefined || time.total < priorScrub || time.total - priorScrub > 0.1);
      priorScrub = time.scrub ? time.total : undefined;
      host.spring?.({ dt: time.dt, reset, settleTicks: reset ? 10 : 0, state: reflexes.get("spring") ?? "auto" });
      host.eyes?.(look, lookWeight, reflexes.get("saccade") ?? "auto");
      host.convergence?.();
      host.eyeSmile?.();
    },
  };
}
