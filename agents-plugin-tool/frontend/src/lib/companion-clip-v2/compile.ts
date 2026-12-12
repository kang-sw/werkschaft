import { validateStageTracks } from "./stage-plan.ts";
import { milliseconds } from "./clock.ts";
import type { ClipMarker, Loop } from "./clock.ts";
import type { ClipClosure, ResolvedClip } from "./closure.ts";
import { compileValue } from "./value.ts";
import type { AnchorReference, ValueProgram } from "./value.ts";
import { clipMask, interpretClipStep, type ClipV2Document } from "./validate.ts";
import { inferValueType } from "./validate-value.ts";

export type Mode = "override" | "add";
export type Side = "left" | "right";
export type Mask = NonNullable<ClipV2Document["mask"]>;
export type Effector = "hand_l" | "hand_r" | "head";
export type Solver = "two_bone" | "phone_tap" | "desk_reach" | "desk_lock";
export type Reflex = "blink" | "saccade" | "lipsync" | "spring";
export type ReflexState = "auto" | "on" | "off";
export type Tip = "wrist" | "index";

export type PinTarget = "pin" | { kind: "pin"; anchor: string };
export function isPin(target: ValueProgram | PinTarget): target is PinTarget {
  return target === "pin" || "kind" in target;
}

/** In-memory authoring provenance of a compiled entry. Attached as a non-enumerable
 * `source` property, so it is never serialized, never compared by value, and playback
 * ignores it. Authoring views read it to map compiled state back to AST steps. */
export interface StepSource {
  /** Index of the authored step in the source document's `steps`. */
  readonly step: number;
  /** Authored `at` seconds of that step's timestamp group (0 before the first `at`). */
  readonly atS: number;
}

function withSource<T extends object>(entry: T, source: StepSource): T {
  Object.defineProperty(entry, "source", { value: source, enumerable: false, configurable: true, writable: false });
  return entry;
}

interface CueOptions {
  readonly source?: StepSource;
  prior?: Cue;
  tick: number;
  duration: number;
  ease?: string;
  anchors: readonly AnchorReference[];
  weight?: ValueProgram;
  rotation?: ValueProgram;
  rotOf?: string;
  aim?: ValueProgram;
  arc?: ValueProgram;
  via?: ValueProgram;
  offset?: ValueProgram;
}

export type Placement =
  | { kind: "attach"; socket: string; position?: ValueProgram }
  | { kind: "world"; point: ValueProgram }
  | { kind: "detach" };

export type Look = "camera" | { yaw: ValueProgram; pitch: ValueProgram } | ValueProgram;

export type Cue = CueOptions & (
  | { kind: "bone"; name: string; angles: ValueProgram }
  | { kind: "hips"; position: ValueProgram; relative: boolean }
  | { kind: "ik"; effector: Effector; target: ValueProgram | PinTarget; pole?: ValueProgram; twistRef?: ValueProgram; palmIndex?: ValueProgram; palmLittle?: ValueProgram; palmAnchors?: readonly AnchorReference[]; split?: ValueProgram; tip: Tip; solver: Solver; avoid: boolean }
  | { kind: "ik_off"; effector: Effector }
  | { kind: "prop"; name: string; placement: Placement; authoredTransform?: boolean; show?: boolean }
  | { kind: "look"; target: Look }
  | { kind: "expr"; name: string; amount: ValueProgram }
  | { kind: "reflex"; channel: Reflex; state: ReflexState }
);

interface BlendControl {
  readonly source?: StepSource;
  tick: number;
  duration: number;
  ease?: string;
}

export interface BlendInstance extends BlendControl {
  ref: string;
  id?: string;
  side?: Side;
  mirror: boolean;
  mode: Mode;
  speed: number;
  weight?: ValueProgram;
  loop?: Loop | null;
  stop?: BlendControl;
  overrideSlot?: string;
}

export type CompiledMark = ClipMarker & { readonly source?: StepSource };

export interface CompiledClip {
  key: string;
  reactive: boolean;
  duration: number;
  loop: Loop | null;
  mask: Mask;
  mode: Mode;
  fade: readonly [number, number | "hold"];
  tracks: ReadonlyMap<string, readonly Cue[]>;
  marks: readonly CompiledMark[];
  blends: readonly BlendInstance[];
}

export interface Program {
  closure: ClipClosure;
  reactive: boolean;
  clips: ReadonlyMap<string, CompiledClip>;
  expandedInstances: number;
}

type Options = Record<string, unknown>;

function reactiveCue(cue: Cue): boolean {
  const values = [cue.weight, cue.rotation, cue.aim, cue.arc, cue.via, cue.offset];
  switch (cue.kind) {
    case "bone": values.push(cue.angles); break;
    case "hips": values.push(cue.position); break;
    case "ik":
      values.push(isPin(cue.target) ? undefined : cue.target, cue.pole, cue.twistRef, cue.split, cue.palmIndex, cue.palmLittle);
      break;
    case "prop":
      if (cue.placement.kind === "attach") values.push(cue.placement.position);
      else if (cue.placement.kind === "world") values.push(cue.placement.point);
      break;
    case "look":
      if (cue.target !== "camera") {
        if ("yaw" in cue.target) values.push(cue.target.yaw, cue.target.pitch);
        else values.push(cue.target);
      }
      break;
    case "expr": values.push(cue.amount); break;
  }
  return values.some(value => value?.dynamic);
}

function optionValue(options: Options, name: string): ValueProgram | undefined {
  return Object.hasOwn(options, name) ? compileValue(options[name]) : undefined;
}

function compileOptions(options: Options, tick: number): CueOptions {
  const rotation = optionValue(options, "rot");
  const aim = optionValue(options, "aim");
  const arc = optionValue(options, "arc");
  const via = optionValue(options, "via");
  const offset = optionValue(options, "offset");
  const rotOf = options.rot_of as string | undefined;
  const weight = optionValue(options, "w");
  const anchors = [weight, rotation, aim, arc, via, offset].flatMap(node => node?.anchors ?? []);
  if (rotOf) anchors.push({ name: rotOf });
  return {
    tick, duration: milliseconds((options.dur as number | undefined) ?? 0),
    ease: options.ease as string | undefined,
    weight, rotation, rotOf, aim, arc, via, offset, anchors,
  };
}

function uses(options: CueOptions, ...nodes: (ValueProgram | string | undefined)[]): CueOptions {
  const anchors = [...options.anchors];
  for (const node of nodes) {
    if (typeof node === "string") anchors.push({ name: node });
    else if (node) anchors.push(...node.anchors);
  }
  return { ...options, anchors };
}

function bounds(loop: ClipV2Document["loop"], duration: number): Loop | null {
  if (Array.isArray(loop)) return [milliseconds(loop[0]), milliseconds(loop[1])];
  return loop && duration > 0 ? [0, duration] : null;
}

function fade(document: ClipV2Document): CompiledClip["fade"] {
  if (!document.fade) return [220, 220];
  const [enter, exit] = document.fade;
  return [milliseconds(enter), exit === "hold" ? exit : milliseconds(exit)];
}

function targetMask(asset: ResolvedClip): string {
  if (asset.source === "v1") return "touched";
  const mask = clipMask(asset.document.mask);
  return Array.isArray(mask) ? JSON.stringify([...mask].sort()) : mask;
}

export function compileClip(document: ClipV2Document, assets: ReadonlyMap<string, ResolvedClip>): CompiledClip {
  const tracks = new Map<string, Cue[]>();
  const marks: CompiledMark[] = [];
  const blends: BlendInstance[] = [];
  const slots = new Map<string, BlendInstance>();
  const current = new Set<BlendInstance>();
  let tick = 0;
  let last = 0;
  let atS = 0;
  let source: StepSource = { step: -1, atS: 0 };

  function insert(name: string, cue: Cue): void {
    let track = tracks.get(name);
    if (!track) tracks.set(name, track = []);
    cue.prior = track.at(-1);
    track.push(withSource(cue, source));
  }

  function endBlend(instance: BlendInstance, control: BlendControl): void {
    instance.stop = control;
    current.delete(instance);
  }

  for (const [index, raw] of document.steps.entries()) {
    const step = interpretClipStep(raw);
    if (!step) continue;
    const { op, args, options } = step;
    if (op === "at") {
      atS = args[0] as number;
      tick = milliseconds(atS);
      continue;
    }
    source = Object.freeze({ step: index, atS });
    if (op === "mark") {
      marks.push(withSource({ tick, name: args[0] as string }, source));
      last = Math.max(last, tick);
      continue;
    }
    const cue = compileOptions(options, tick);
    const name = args[0] as string;
    last = Math.max(last, tick + cue.duration);
    switch (op) {
      case "bone":
        insert(`bone:${name}`, { ...cue, kind: "bone", name, angles: compileValue(args.slice(1)) });
        break;
      case "pose":
        for (const [bone, angles] of Object.entries(args[0] as Options)) {
          insert(`bone:${bone}`, { ...cue, kind: "bone", name: bone, angles: compileValue(angles) });
        }
        break;
      case "hips": {
        const position = compileValue(args[0]);
        const rot = args.length > 1 ? compileValue(args[1]) : undefined;
        insert("hips", {
          ...uses(cue, position, rot), kind: "hips", position, rotation: rot, relative: inferValueType(args[0]) === "Vec3",
        });
        break;
      }
      case "ik": {
        const effector = name as Effector;
        const raw = args[1] as unknown[];
        const target = raw[0] === "pin" ? (raw.length === 1 ? "pin" : { kind: "pin" as const, anchor: raw[1] as string }) : compileValue(raw);
        const pole = optionValue(options, "pole");
        const split = optionValue(options, "split");
        const twistRef = optionValue(options, "twist_ref");
        const palmIndex = optionValue(options, "palm_index");
        const palmLittle = optionValue(options, "palm_little");
        const palmAnchors = [palmIndex, palmLittle].flatMap(node => node?.anchors ?? []);
        insert(`ik:${name}`, {
          ...uses(cue, isPin(target) ? (target === "pin" ? undefined : target.anchor) : target, pole, split, twistRef, palmIndex, palmLittle), kind: "ik", effector, target, pole,
          palmIndex, palmLittle, palmAnchors, twistRef,
          split, tip: (options.tip as Tip | undefined) ?? "wrist",
          solver: (options.solver as Solver | undefined) ?? "two_bone", avoid: options.avoid !== false,
        });
        break;
      }
      case "ik_off":
        insert(`ik:${name}`, { ...cue, kind: "ik_off", effector: name as Effector });
        break;
      case "prop": {
        const [form, arg] = args[1] as unknown[];
        let placement: Placement = { kind: "detach" };
        let anchors = cue;
        if (form === "attach") {
          placement = { kind: "attach", socket: arg as string, position: optionValue(options, "pos") };
          anchors = uses(cue, placement.socket, placement.position);
        } else if (form === "world") {
          placement = { kind: "world", point: compileValue(arg) };
          anchors = uses(cue, placement.point);
        }
        insert(`prop:${name}`, {
          ...anchors, kind: "prop", name, placement,
          authoredTransform: form === "attach" && ["pos", "rot", "rot_of", "offset", "aim", "arc", "via"].some(key => Object.hasOwn(options, key)),
          show: options.show as boolean | undefined,
        });
        break;
      }
      case "look": {
        let target: Look;
        if (args[0] === "camera") target = "camera";
        else if ((args[0] as unknown[])[0] === "dir") {
          const [, yaw, pitch] = args[0] as unknown[];
          target = { yaw: compileValue(yaw), pitch: compileValue(pitch) };
        } else target = compileValue(args[0]);
        insert("look", { ...cue, kind: "look", target });
        break;
      }
      case "expr":
        insert(`expr:${name}`, { ...cue, kind: "expr", name, amount: compileValue(args[1]) });
        break;
      case "reflex":
        insert(`reflex:${name}`, { ...cue, kind: "reflex", channel: name as Reflex, state: args[1] as ReflexState });
        break;
      case "blend": {
        const asset = assets.get(name);
        if (!asset) throw new Error(`missing preloaded clip ${name}`);
        const id = options.id as string | undefined;
        const side = options.side as Side | undefined;
        const mode = (options.mode as Mode | undefined) ?? "override";
        const slot = id ? `id:${id}` : mode === "override" ? `mask:${targetMask(asset)}:${side ?? ""}` : undefined;
        const control = withSource({ tick, duration: cue.duration, ease: cue.ease }, source);
        if (slot) {
          const prior = slots.get(slot);
          if (prior && current.has(prior)) endBlend(prior, control);
        }
        const loop = options.loop as ClipV2Document["loop"];
        const targetDuration = asset.source === "v1" ? milliseconds(asset.document.duration_s) : directDuration(asset.document);
        const instance: BlendInstance = {
          ...control, ref: name, id, side, mode, mirror: options.mirror === true, weight: cue.weight,
          overrideSlot: mode === "override" ? slot : undefined,
          speed: (options.speed as number | undefined) ?? 1,
          loop: loop === undefined ? undefined : bounds(loop, targetDuration),
        };
        blends.push(withSource(instance, source));
        current.add(instance);
        if (slot) slots.set(slot, instance);
        break;
      }
      case "blend_off": {
        const id = options.id as string | undefined;
        const side = options.side as Side | undefined;
        const explicit = slots.get(`id:${id ?? name}`);
        const control = withSource({ tick, duration: cue.duration, ease: cue.ease }, source);
        if (explicit && current.has(explicit)) endBlend(explicit, control);
        else if (!id) {
          for (const instance of current) {
            if (instance.ref === name && instance.side === side) endBlend(instance, control);
          }
        }
        break;
      }
    }
  }
  const duration = document.dur === undefined ? Math.max(last, Array.isArray(document.loop) ? milliseconds(document.loop[1]) : 0) : milliseconds(document.dur);
  validateStageTracks(tracks);
  // Visibility is an authored state, independent of render history or seek order.
  for (const track of tracks.values()) {
    let visible = false;
    for (const cue of track) {
      if (cue.kind !== "prop") continue;
      visible = cue.show ?? visible;
      cue.show = visible;
    }
  }
  return {
    key: document.key, duration, loop: bounds(document.loop, duration), mask: clipMask(document.mask),
    reactive: [...tracks.values()].some(track => track.some(reactiveCue)) || blends.some(blend => blend.weight?.dynamic),
    mode: document.blend ?? "override", fade: fade(document), tracks, marks, blends,
  };
}

function directDuration(document: ClipV2Document): number {
  if (document.dur !== undefined) return milliseconds(document.dur);
  let tick = 0;
  let duration = Array.isArray(document.loop) ? milliseconds(document.loop[1]) : 0;
  for (const raw of document.steps) {
    const step = interpretClipStep(raw);
    if (!step) continue;
    if (step.op === "at") tick = milliseconds(step.args[0] as number);
    else {
      const dur = step.options.dur;
      duration = Math.max(duration, tick + (typeof dur === "number" ? milliseconds(dur) : 0));
    }
  }
  return duration;
}

export function compileClosure(closure: ClipClosure): Program {
  const clips = new Map<string, CompiledClip>();
  for (const [ref, asset] of closure.clips) {
    if (asset.source !== "v1") clips.set(ref, compileClip(asset.document, closure.clips));
  }
  function count(ref: string): number {
    const children = clips.get(ref)?.blends ?? [];
    return children.reduce((sum, child) => sum + 1 + count(child.ref), 0);
  }
  return { closure, clips, reactive: [...clips.values()].some(clip => clip.reactive), expandedInstances: count(closure.root) };
}
